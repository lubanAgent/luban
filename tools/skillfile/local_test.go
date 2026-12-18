package skillfile

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/runcontext"
)

type observedFS struct {
	fs.FS
	opened int
}

func (o *observedFS) Open(name string) (fs.File, error) {
	if name == "guide/references/nested/a.md" {
		o.opened++
	}
	return o.FS.Open(name)
}

func TestLocalReadsOnlyRequestedAttachment(t *testing.T) {
	assets := &observedFS{FS: fstest.MapFS{
		"guide/SKILL.md":               {Data: []byte("root")},
		"guide/.env":                   {Data: []byte("private")},
		"guide/.git/config":            {Data: []byte("private")},
		"guide/references/nested/a.md": {Data: []byte("附件")},
		"other/b.md":                   {Data: []byte("other")},
	}}
	local, err := NewLocal(assets, "guide")
	if err != nil || local == nil || assets.opened != 0 {
		t.Fatalf("index %v opened=%d", err, assets.opened)
	}
	tool := LocalTool(map[string]*Local{"guide": local})
	get := func(skill, path string) (any, error) {
		return tool.Invoke(&gin.Context{}, Request{Skill: skill, Path: path})
	}
	for _, name := range []string{"", "/etc/passwd", "../other/b.md", "references/../SKILL.md", "SKILL.md", "C:/temp", "a\\b", "a\x00b", "."} {
		if _, err := get("guide", name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if _, err := get("other", "b.md"); err == nil {
		t.Fatal("unbound Skill")
	}
	const name = "references/nested/a.md"
	for _, missing := range []string{"missing.md", ".env", ".git/config"} {
		reply, err := get("guide", missing)
		if err != nil || !reflect.DeepEqual(reply.(map[string]any)["paths"], []string{name}) {
			t.Fatalf("invalid paths: %v %v", reply, err)
		}
	}
	if assets.opened != 0 {
		t.Fatal("unexpected content read")
	}
	if got, err := get("guide", name); err != nil || got != "附件" {
		t.Fatalf("read %v %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &gin.Context{}
	if err := runcontext.BindContext(c, ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Invoke(c, Request{"guide", name}); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestLocalRejectsLinksAndNonText(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "guide")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("secret", []byte("private"))
	write("guide/SKILL.md", []byte("instructions"))
	if local, err := NewLocal(os.DirFS(root), "guide"); err != nil || local != nil {
		t.Fatalf("no attachments expected %v %v", local, err)
	}
	write("guide/large", bytes.Repeat([]byte{'a'}, MaxBytes+1))
	write("guide/binary", []byte{0xff})
	write("guide/nul", []byte("a\x00b"))
	write("guide/file", []byte("ok"))
	if err := os.Symlink("..", filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	local, err := NewLocal(os.DirFS(root), "guide")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../secret", filepath.Join(dir, "file")); err != nil {
		t.Fatal(err)
	}
	tool := LocalTool(map[string]*Local{"guide": local})
	for _, name := range []string{"large", "binary", "nul", "file", "escape/secret"} {
		if got, err := tool.Read(context.Background(), Request{"guide", name}); err == nil || got != "" {
			t.Errorf("read %s", name)
		}
	}
}
