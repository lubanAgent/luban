package mysql

import (
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// FrozenFile is private storage metadata, never a browser DTO.
type FrozenFile struct {
	RelativePath, ObjectKey, Bucket, MediaType, SHA256 string
	SizeBytes                                          int
}

func FreezeFiles(files []File) []FrozenFile {
	out := make([]FrozenFile, len(files))
	for i, f := range files {
		out[i] = FrozenFile{f.RelativePath, f.ObjectKey, f.Bucket, f.MediaType, f.SHA256, f.SizeBytes}
	}
	return out
}
func ThawFiles(files []FrozenFile) []File {
	out := make([]File, len(files))
	for i, f := range files {
		out[i] = File{RelativePath: f.RelativePath, ObjectKey: f.ObjectKey, Bucket: f.Bucket, MediaType: f.MediaType, SHA256: f.SHA256, SizeBytes: f.SizeBytes}
	}
	return out
}

func setLegacyIDs(flow []FlowStep, agentID, revisionID uint64) {
	for i := range flow {
		if flow[i].NodeUID == "" {
			flow[i].NodeUID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("luban/%d/%d/%d", agentID, revisionID, i))).String()
		}
	}
}

// VisitSkillObjects is called inside one consistent DB snapshot. Fail closed
// on any unknown manifest, including a future schema version.
func VisitSkillObjects(tx *gorm.DB, mark func(string, string)) error {
	rows, err := tx.Table("tblLubanSkillFile").Select("bucket, object_key").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var bucket, key string
		if err = rows.Scan(&bucket, &key); err != nil {
			return err
		}
		mark(bucket, key)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	drafts, err := tx.Table(draftTable).Select("body").Where("resource_kind='skill'").Rows()
	if err != nil {
		return err
	}
	defer drafts.Close()
	for drafts.Next() {
		var body []byte
		if err = drafts.Scan(&body); err != nil {
			return err
		}
		var d draftBody
		if err = json.Unmarshal(body, &d); err != nil || d.Format != 1 || d.Manifest == nil {
			return Invalid("Skill 文件清单不可读")
		}
		for _, f := range d.Manifest {
			mark(f.Bucket, f.ObjectKey)
		}
	}
	return drafts.Err()
}
