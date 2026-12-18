package luban

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/runworkspace"
)

type testArtifactStore struct {
	data []byte
	err  error
}

func (s *testArtifactStore) PutArtifact(_ context.Context, ref Artifact, data []byte) (string, string, error) {
	s.data = append([]byte(nil), data...)
	return "private", ArtifactObjectKey(ref), s.err
}

func TestRunFromDeliversDeclaredArtifactAndKeepsBusinessOutput(t *testing.T) {
	base := filepath.Join(t.TempDir(), "workspace")
	store := &testArtifactStore{}
	rt, err := NewIsolated(Options{
		WorkspaceRoot: base,
		ArtifactStore: store,
		Config: Config{Agents: map[string]AgentConfig{"report": {
			Artifacts: []string{"output/report.md"},
			Flow:      []NodeConfig{{Func: "write"}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	write := func(ctx *gin.Context, input string) (map[string]string, error) {
		err := runworkspace.From(ctx).Use(RunID(ctx), func(dir string, _ *os.File) error {
			if err := os.Mkdir(filepath.Join(dir, "output"), 0700); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "output", "report.md"), []byte(input), 0600)
		})
		return map[string]string{"report": input}, err
	}
	if err := rt.Register(map[string]any{"write": write}, nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx := &gin.Context{}
	result, err := rt.RunFrom(ctx, "report", "write", "markdown")
	if err != nil {
		t.Fatal(err)
	}
	first := RunID(ctx)
	refs := Artifacts(ctx)
	if output, ok := result.(map[string]string); !ok || output["report"] != "markdown" || string(store.data) != "markdown" ||
		len(refs) != 1 || refs[0].RunID != first || refs[0].Size != 8 || refs[0].SHA256 == "" {
		t.Fatalf("unexpected output or references: %v %v", result, refs)
	}
	if _, err := os.Stat(filepath.Join(base, first)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("successful workspace still exists: %v", err)
	}
	store.err = errors.New("delivery unavailable")
	if _, err := rt.Run(ctx, "report", "retry"); !errors.Is(err, store.err) {
		t.Fatalf("upload failure was lost: %v", err)
	}
	second := RunID(ctx)
	if second == first || len(Artifacts(ctx)) != 0 {
		t.Fatalf("execution reused first run or stale artifact references")
	}
	if _, err := os.Stat(filepath.Join(base, second, "output", "report.md")); err != nil {
		t.Fatalf("failed artifact was not retained: %v", err)
	}
}

func TestWorkspaceRemovedAfterCanceledRun(t *testing.T) {
	base := filepath.Join(t.TempDir(), "workspace")
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &gin.Context{}
	if err := BindContext(ctx, parent); err != nil {
		t.Fatal(err)
	}
	rt, err := NewIsolated(Options{WorkspaceRoot: base, Config: Config{Agents: map[string]AgentConfig{"report": {Flow: []NodeConfig{{Func: "cancel"}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Register(map[string]any{"cancel": func(*gin.Context) { cancel() }}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Run(ctx, "report", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, RunID(ctx))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled workspace still exists: %v", err)
	}
}

func TestConcurrentRunsOwnDifferentWorkspaces(t *testing.T) {
	base := filepath.Join(t.TempDir(), "workspace")
	rt, err := NewIsolated(Options{WorkspaceRoot: base, Config: Config{Agents: map[string]AgentConfig{
		"test": {Flow: []NodeConfig{{Func: "work"}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	type execution struct {
		id   string
		gate chan struct{}
	}
	started := make(chan execution, 2)
	work := func(c *gin.Context, gate chan struct{}) error {
		id := RunID(c)
		err := runworkspace.From(c).Use(id, func(dir string, _ *os.File) error {
			return os.WriteFile(filepath.Join(dir, "same.txt"), []byte(id), 0600)
		})
		started <- execution{id, gate}
		<-gate
		return err
	}
	if err := rt.Register(map[string]any{"work": work}, nil, nil); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := rt.Run(&gin.Context{}, "test", make(chan struct{}))
			finished <- err
		}()
	}
	first, second := <-started, <-started
	close(first.gate)
	err = <-finished
	secondData, readErr := os.ReadFile(filepath.Join(base, second.id, "same.txt"))
	_, firstErr := os.Stat(filepath.Join(base, first.id))
	close(second.gate)
	secondErr := <-finished
	if err != nil || secondErr != nil || first.id == second.id || !errors.Is(firstErr, os.ErrNotExist) || readErr != nil || string(secondData) != second.id {
		t.Fatalf("execution isolation failed: runs %v %v, first cleanup %v, second read %v", err, secondErr, firstErr, readErr)
	}
}
