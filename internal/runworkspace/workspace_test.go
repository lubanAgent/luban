package runworkspace

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkspaceLeaseAndRetention(t *testing.T) {
	base := filepath.Join(t.TempDir(), "workspace")
	firstID := "run_11111111111111111111111111111111"
	secondID := "run_22222222222222222222222222222222"
	staleID := "run_33333333333333333333333333333333"
	first, err := Open(base, firstID)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	old := time.Now().Add(-2 * retention)
	for _, id := range []string{firstID, staleID} {
		dir := filepath.Join(base, id)
		if id == staleID {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	second, err := Open(base, secondID)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Use(firstID, func(string, *os.File) error {
		t.Fatal("incorrect Run ID reached callback")
		return nil
	}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong Run ID: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, staleID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale directory still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, firstID)); err != nil {
		t.Fatalf("active workspace was removed: %v", err)
	}
	second.Keep()
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(base, secondID)); err != nil || time.Since(info.ModTime()) >= retention {
		t.Fatalf("failed delivery was not retained: %v", err)
	}
}

func TestReapAfterProcessStops(t *testing.T) {
	const env = "LUBAN_TEST_DEAD_WORKSPACE_ROOT"
	const id = "run_44444444444444444444444444444444"
	if base := os.Getenv(env); base != "" {
		workspace, err := Open(base, id)
		if err != nil {
			t.Fatal(err)
		}
		defer workspace.Close()
		fmt.Println("ready")
		for {
			time.Sleep(time.Minute)
		}
	}

	base := filepath.Join(t.TempDir(), "workspace")
	cmd := exec.Command(os.Args[0], "-test.run=^TestReapAfterProcessStops$")
	cmd.Env = append(os.Environ(), env+"="+base)
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(output).ReadString('\n')
		ready <- line
	}()
	select {
	case line := <-ready:
		if line != "ready\n" {
			t.Fatalf("could not create a child execution: %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out starting the child execution")
	}
	prior := time.Now().Add(-2 * retention)
	dir := filepath.Join(base, id)
	if err := os.Chtimes(dir, prior, prior); err != nil {
		t.Fatal(err)
	}
	if err := Reap(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("live child execution was removed: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := Reap(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned workspace was not removed: %v", err)
	}
}
