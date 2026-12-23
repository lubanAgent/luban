package web

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/skill"
	driver "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type tempStore struct{ deleted []string }

func (t *tempStore) Delete(_ context.Context, k string) error {
	t.deleted = append(t.deleted, k)
	return nil
}
func (*tempStore) Upload(context.Context, string, []byte) error                  { return nil }
func (*tempStore) Read(context.Context, string) ([]byte, error)                  { return nil, nil }
func (*tempStore) GetURL(context.Context, string, time.Duration) (string, error) { return "", nil }

func TestSkillObjectRetention(t *testing.T) {
	dsn := os.Getenv("LUBAN_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set LUBAN_TEST_MYSQL_DSN")
	}
	db, err := gorm.Open(driver.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := db.Begin()
	defer tx.Rollback()
	storage := &tempStore{}
	p := Platform{Objects: skill.NewArchive("test", storage), ModelMasterKey: make([]byte, 32), WorkspaceRoot: t.TempDir()}
	if err = os.Chmod(p.WorkspaceRoot, 0700); err != nil {
		t.Fatal(err)
	}
	objects, done := p.trackSkillUploads(tx)
	var m store.Member
	if err = tx.Table("tblLubanMember").Where("role_code='admin'").Take(&m).Error; err != nil {
		t.Fatal(err)
	}
	data := []byte("doc")
	k, _ := store.Kind("skills")
	d, err := store.SaveDraft(tx, objects, k, m, 0, store.Definition{Key: uuid.NewString(), Name: "retention", Instructions: "summary", Files: []store.FileInput{{Path: "profile.md", Content: &data}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	done()
	tick := func() {
		t.Helper()
		list, e := os.ReadDir(p.candidateDir())
		if e != nil || len(list) != 1 {
			t.Fatalf("candidate missing %v", e)
		}
		stamp := time.Now().Add(-25 * time.Hour)
		if e = os.Chtimes(filepath.Join(p.candidateDir(), list[0].Name()), stamp, stamp); e != nil {
			t.Fatal(e)
		}
		if e = p.sweepSkillFiles(tx); e != nil {
			t.Fatal(e)
		}
	}
	tick()
	tick()
	if len(storage.deleted) > 0 {
		t.Fatal("a live draft was collected")
	}
	r := runPlan{Row: snapshotRow{RunID: uuid.NewString(), AgentID: 33, MemberID: m.ID, Channel: "debug", ConfigSource: "draft", Scope: "full", ConfigHash: make([]byte, 32)}, Config: frozenConfig{Files: map[uint64][]store.FrozenFile{d.ID: store.FreezeFiles(d.Attachments)}}}
	if err = r.freeze(&p, taskMaterial{}, false); err != nil {
		t.Fatal(err)
	}
	if err = tx.Table(snapshotTable).Create(&r.Row).Error; err != nil {
		t.Fatal(err)
	}
	if err = store.DiscardDraft(tx, k, m, d.ID, store.DraftVersion{DraftID: d.DraftID, LockVersion: d.LockVersion}); err != nil {
		t.Fatal(err)
	}
	tick()
	tick()
	if len(storage.deleted) > 0 {
		t.Fatal("a live snapshot was collected")
	}
	if err = tx.Table(snapshotTable).Where("run_id=?", r.Row.RunID).Update("config_cipher", nil).Error; err != nil {
		t.Fatal(err)
	}
	tick()
	if len(storage.deleted) > 0 {
		t.Fatal("missing second observation")
	}
	tick()
	if len(storage.deleted) != 1 || storage.deleted[0] != d.Attachments[0].ObjectKey {
		t.Fatal("unreferenced private object was not collected")
	}
}
