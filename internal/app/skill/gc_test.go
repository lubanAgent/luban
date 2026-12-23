package skill

import (
	"context"
	"strings"
	"testing"
	"time"
)

type gcStorage struct{ deleted []string }

func (g *gcStorage) Delete(_ context.Context, key string) error {
	g.deleted = append(g.deleted, key)
	return nil
}
func (*gcStorage) Upload(context.Context, string, []byte) error                  { return nil }
func (*gcStorage) Read(context.Context, string) ([]byte, error)                  { return nil, nil }
func (*gcStorage) GetURL(context.Context, string, time.Duration) (string, error) { return "", nil }

func TestSkillGCOnlyOwnGeneratedObjects(t *testing.T) {
	ctx := context.Background()
	storage := new(gcStorage)
	archive := NewArchive("test", storage)
	gc, ok := any(archive).(interface {
		DeleteSkillObject(context.Context, string, string) error
	})
	if !ok {
		t.Fatal("missing scoped Skill cleanup")
	}
	bucket, key, _, _, err := archive.Put(ctx, []byte("text"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"luban/skills/file", "luban/skills/../file", strings.Replace(key, "skills", "artifacts", 1), key + "/extra", key[:len(key)-1]} {
		if gc.DeleteSkillObject(ctx, bucket, bad) == nil {
			t.Fatal("accepted malformed key")
		}
	}
	if gc.DeleteSkillObject(ctx, "other", key) == nil {
		t.Fatal("wrong bucket")
	}
	if err = gc.DeleteSkillObject(ctx, bucket, key); err != nil || len(storage.deleted) != 1 || storage.deleted[0] != key {
		t.Fatalf("unexpected delete %v %+v", err, storage.deleted)
	}
}
