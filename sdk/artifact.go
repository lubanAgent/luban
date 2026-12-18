package luban

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/runworkspace"
)

// ArtifactStore saves a private file using the deterministic execution and file
// identity. Put must permit retrying the same identity without duplication.
type ArtifactStore interface {
	PutArtifact(context.Context, Artifact, []byte) (bucket, key string, err error)
}

// ArtifactRemover lets the framework roll back files when delivery fails.
type ArtifactRemover interface {
	DeleteArtifact(context.Context, Artifact) error
}

type Artifact struct {
	RunID  string `json:"run_id"`
	Path   string `json:"path"`
	Name   string `json:"name"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
}

const artifactsGinKey = "__luban_artifacts_v1"

// Artifacts returns the persisted references from the most recent Run on ctx.
func Artifacts(ctx *gin.Context) []Artifact {
	if ctx == nil {
		return nil
	}
	value, _ := ctx.Get(artifactsGinKey)
	refs, _ := value.([]Artifact)
	return slices.Clone(refs)
}

func deliverArtifacts(ctx context.Context, workspace *runworkspace.Workspace, id string, store ArtifactStore, declared []string) ([]Artifact, error) {
	var refs []Artifact
	err := workspace.Use(id, func(dir string, _ *os.File) error {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		names := slices.Clone(declared)
		markers, err := fs.ReadDir(root.FS(), ".artifacts")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, marker := range markers {
			name, err := root.ReadFile(".artifacts/" + marker.Name())
			if err != nil {
				return err
			}
			names = append(names, string(name))
		}
		slices.Sort(names)
		names = slices.Compact(names)
		if len(names) == 0 {
			return nil
		}
		if store == nil {
			return errors.New("未配置产物存储")
		}
		if len(names) > 32 {
			return errors.New("产物最多 32 份")
		}
		payloads := make([][]byte, 0, len(names))
		for _, name := range names {
			data, err := runworkspace.ReadOutput(root, name)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			refs = append(refs, Artifact{RunID: id, Path: name, Name: path.Base(name), Size: len(data), SHA256: hex.EncodeToString(sum[:])})
			payloads = append(payloads, data)
		}
		for i := range refs {
			refs[i].Bucket, refs[i].Key, err = store.PutArtifact(ctx, refs[i], payloads[i])
			if err != nil {
				return err
			}
			if refs[i].Key == "" {
				return errors.New("产物存储未返回对象标识")
			}
		}
		return nil
	})
	if err != nil {
		if remover, ok := store.(ArtifactRemover); ok {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			for _, ref := range refs {
				if ref.Key != "" {
					err = errors.Join(err, remover.DeleteArtifact(cleanup, ref))
				}
			}
		}
		return nil, err
	}
	return refs, nil
}

// ArtifactObjectKey derives the stable private object name for an execution file.
func ArtifactObjectKey(ref Artifact) string {
	sum := sha256.Sum256([]byte(ref.Path + "\x00" + ref.SHA256))
	return "luban/artifacts/" + ref.RunID + "/" + hex.EncodeToString(sum[:])
}
