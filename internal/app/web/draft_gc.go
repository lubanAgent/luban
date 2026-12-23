package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/skill"
	"github.com/lubanAgent/luban/internal/logging"
	"gorm.io/gorm"
)

// Only uploads performed here can become candidates. Register after the save
// finishes (including rollbacks); a crashed upload can leak, never race a save.
type skillCandidate struct{ Bucket, Key string }
type trackedUpload struct {
	skill.Objects
	objects []skillCandidate
}

func (t *trackedUpload) Put(ctx context.Context, data []byte) (string, string, string, []byte, error) {
	b, k, media, sum, err := t.Objects.Put(ctx, data)
	if err == nil {
		t.objects = append(t.objects, skillCandidate{b, k})
	}
	return b, k, media, sum, err
}
func (p *Platform) trackSkillUploads(db *gorm.DB) (skill.Objects, func()) {
	if _, ok := p.Objects.(*skill.Archive); !ok || p.WorkspaceRoot == "" {
		return p.Objects, func() {}
	}
	list := &trackedUpload{Objects: p.Objects}
	return list, func() {
		if len(list.objects) > 0 {
			if err := p.noteSkillUploads(db, list.objects); err != nil {
				logging.Error("skill.retention.record_failed")
			}
		}
	}
}

func (p *Platform) candidateDir() string { return filepath.Join(p.WorkspaceRoot, ".skill-uploads") }
func privateDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("invalid Skill journal directory")
	}
	return nil
}

func journalScope(db *gorm.DB) (string, error) {
	var catalog string
	err := db.Raw("SELECT CONCAT(@@server_uuid, '/', DATABASE())").Scan(&catalog).Error
	if err != nil || catalog == "" {
		return "", errors.New("cannot identify upload catalog")
	}
	return "skill-upload:" + catalog + ":", nil
}
func (p *Platform) noteSkillUploads(db *gorm.DB, objects []skillCandidate) error {
	dir := p.candidateDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := privateDirectory(p.WorkspaceRoot); err != nil {
		return err
	}
	if err := privateDirectory(dir); err != nil {
		return err
	}
	scope, err := journalScope(db)
	if err != nil {
		return err
	}
	for _, obj := range objects {
		name := uuid.NewString()
		plain, err := json.Marshal(obj)
		if err != nil {
			return err
		}
		sealed, err := p.sealMaterial(scope+name, plain, true)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, name), sealed, 0600); err != nil {
			return err
		}
	}
	return nil
}

func (p *Platform) markSkillFiles(tx *gorm.DB, mark func(string, string)) error {
	if err := store.VisitSkillObjects(tx, mark); err != nil {
		return err
	}
	// Cases contain only user input and expectations. A frozen run, including
	// one still awaiting clarification, owns its own private Skill manifests.
	rows, err := tx.Table(snapshotTable).Where("config_cipher IS NOT NULL").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r snapshotRow
		if err = tx.ScanRows(rows, &r); err != nil {
			return err
		}
		var manifest struct{ Format int }
		if json.Unmarshal(r.Manifest, &manifest) != nil || manifest.Format != 1 {
			return errors.New("unrecognized run manifest")
		}
		var cfg frozenConfig
		if err = p.openMaterial(r.aad(), r.ConfigCipher, &cfg); err != nil {
			return err
		}
		for _, doc := range cfg.Skills {
			if doc.HasAttachments && len(cfg.Files[doc.SkillID]) == 0 {
				return errors.New("missing snapshot manifest")
			}
		}
		for _, files := range cfg.Files {
			for _, f := range files {
				mark(f.Bucket, f.ObjectKey)
			}
		}
	}
	return rows.Err()
}

// Require two unreferenced observations at least a day apart. The mark uses
// repeatable read so moving a reference from a draft to a revision cannot
// make it disappear between queries. Fresh uploads have distinct UUID keys.
func (p *Platform) sweepSkillFiles(db *gorm.DB) error {
	archive, ok := p.Objects.(*skill.Archive)
	if !ok || p.WorkspaceRoot == "" {
		return nil
	}
	dir := p.candidateDir()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	const suffix = ".unused"
	var files []string
	for _, entry := range entries {
		stat, e := entry.Info()
		if e != nil {
			return e
		}
		if !stat.Mode().IsRegular() || time.Since(stat.ModTime()) < 24*time.Hour {
			continue
		}
		files = append(files, entry.Name())
	}
	if len(files) == 0 {
		return nil
	}
	if err := privateDirectory(p.WorkspaceRoot); err != nil {
		return err
	}
	if err := privateDirectory(dir); err != nil {
		return err
	}
	scope, err := journalScope(db)
	if err != nil {
		return err
	}
	live := map[skillCandidate]bool{}
	err = db.Transaction(func(tx *gorm.DB) error {
		return p.markSkillFiles(tx, func(b, k string) { live[skillCandidate{b, k}] = true })
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	for _, name := range files {
		id := strings.TrimSuffix(name, suffix)
		if uuid.Validate(id) != nil {
			continue
		}
		path := filepath.Join(dir, name)
		sealed, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		var obj skillCandidate
		if e = p.openMaterial(scope+id, sealed, &obj); e != nil {
			return e
		}
		if !live[obj] && name != id {
			if e = archive.DeleteSkillObject(db.Statement.Context, obj.Bucket, obj.Key); e != nil {
				return e
			}
			if e = os.Remove(path); e != nil {
				return e
			}
			continue
		}
		now := time.Now()
		if e = os.Chtimes(path, now, now); e != nil {
			return e
		}
		target := id
		if !live[obj] {
			target += suffix
		}
		if name != target {
			if e = os.Rename(path, filepath.Join(dir, target)); e != nil {
				return e
			}
		}
	}
	return nil
}
