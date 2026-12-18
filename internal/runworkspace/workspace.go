// Package runworkspace owns execution directories and their process leases.
package runworkspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sys/unix"
)

var runID = regexp.MustCompile("^run_[0-9a-f]{32}$")

const retention = 24 * time.Hour

var ErrMismatch = errors.New("workspace_mismatch")

const ginKey = "__luban_execution_workspace_v1"

type Workspace struct {
	mu      sync.Mutex
	id, dir string
	lease   *os.File
	keep    bool
}

func Bind(ctx *gin.Context, w *Workspace) {
	ctx.Set(ginKey, w)
}

func From(ctx *gin.Context) *Workspace {
	raw, _ := ctx.Get(ginKey)
	w, _ := raw.(*Workspace)
	return w
}

func Open(base, id string) (*Workspace, error) {
	if !runID.MatchString(id) {
		return nil, ErrMismatch
	}
	base, root, err := lockRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	reap(base)
	dir := filepath.Join(base, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	lease, err := os.Open(dir)
	if err == nil {
		err = unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	}
	if err != nil {
		if lease != nil {
			lease.Close()
		}
		_ = os.Remove(dir)
		return nil, err
	}
	return &Workspace{id: id, dir: dir, lease: lease}, nil
}

// Reap removes expired directories whose execution no longer holds its lease.
func Reap(base string) error {
	base, root, err := lockRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	reap(base)
	return nil
}

func lockRoot(base string) (string, *os.File, error) {
	if base == "" {
		base = filepath.Join(os.TempDir(), fmt.Sprintf("luban-%d", os.Getuid()), "workspace")
	}
	base, err := filepath.Abs(base)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(base)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return "", nil, errors.New("workspace root must be a private directory")
	}
	root, err := os.Open(base)
	if err != nil {
		return "", nil, err
	}
	if err := unix.Flock(int(root.Fd()), unix.LOCK_EX); err != nil {
		root.Close()
		return "", nil, err
	}
	return base, root, nil
}

func reap(base string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !runID.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < retention {
			continue
		}
		dir := filepath.Join(base, e.Name())
		f, err := os.Open(dir)
		if err != nil {
			continue
		}
		if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil {
			_ = os.RemoveAll(dir)
		}
		f.Close()
	}
}

func (w *Workspace) Use(id string, f func(string, *os.File) error) error {
	if w == nil {
		return ErrMismatch
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.id != id || w.lease == nil {
		return ErrMismatch
	}
	prior, err := w.lease.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(w.dir)
	if err != nil || !os.SameFile(prior, current) {
		return ErrMismatch
	}
	return f(w.dir, w.lease)
}

func (w *Workspace) Keep() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.keep = true
}

func (w *Workspace) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lease == nil {
		return nil
	}
	defer func() { w.lease = nil }()
	prior, err := w.lease.Stat()
	if err != nil {
		return errors.Join(err, w.lease.Close())
	}
	current, err := os.Lstat(w.dir)
	if err != nil || !os.SameFile(prior, current) {
		return errors.Join(ErrMismatch, err, w.lease.Close())
	}
	if w.keep {
		entries, readErr := os.ReadDir(w.dir)
		err = errors.Join(err, readErr)
		for _, entry := range entries {
			if entry.Name() != "output" && entry.Name() != ".artifacts" {
				err = errors.Join(err, os.RemoveAll(filepath.Join(w.dir, entry.Name())))
			}
		}
		now := time.Now()
		err = errors.Join(err, os.Chtimes(w.dir, now, now))
	} else {
		err = os.RemoveAll(w.dir)
	}
	return errors.Join(err, w.lease.Close())
}
