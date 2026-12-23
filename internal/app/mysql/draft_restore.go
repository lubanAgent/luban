package mysql

import (
	"bytes"
	"gorm.io/gorm"
)

type SkillRecovery struct {
	DraftVersion
	ID       uint64 `json:"id"`
	HeadNo   uint64 `json:"head_no"`
	Revision uint64 `json:"revision"`
}

// Matching is based on the actual content (including attachment paths and
// digests), so a saved copy can be reused even if its object keys differ.
func PreviewSkillRecovery(db *gorm.DB, m Member, doc TrialSkill) (SkillRecovery, error) {
	r, err := get(db, catalog["skills"], m, doc.SkillID)
	if err != nil {
		return SkillRecovery{}, err
	}
	if r.Deleted || !r.Enabled || r.ResourceKey != doc.Key || r.OwnerID != doc.OwnerID {
		return SkillRecovery{}, Missing
	}
	result := SkillRecovery{ID: r.ID, HeadNo: r.HeadNo, DraftVersion: DraftVersion{r.DraftID, r.DraftVersion}}
	var revisions []revision
	q := db.Table("tblLubanSkillRevision").Select("id,revision_no").Where("skill_id=? AND name=? AND COALESCE(description,'')=? AND instructions=?", r.ID, doc.Name, doc.Description, doc.Instructions)
	if err = q.Order("revision_no DESC").Find(&revisions).Error; err != nil {
		return result, err
	}
	expected := revisionDigest(Definition{}, doc.Files)
	for _, rev := range revisions {
		var files []File
		if err = db.Table("tblLubanSkillFile").Where("skill_revision_id=?", rev.ID).Find(&files).Error; err != nil {
			return result, err
		}
		if bytes.Equal(expected, revisionDigest(Definition{}, files)) {
			result.Revision = rev.RevisionNo
			break
		}
	}
	return result, nil
}

// The TrialSkill and private object references are thawed server-side. The
// browser may only confirm a preview for this precise draft generation.
func RestoreSkill(db *gorm.DB, m Member, doc TrialSkill, expected SkillRecovery) (Draft, error) {
	k := catalog["skills"]
	var out Draft
	err := withDraftTx(db, func(tx *gorm.DB) error {
		r, err := editable(tx, k, m, doc.SkillID)
		if err != nil {
			return err
		}
		if !r.Enabled || r.OwnerID != doc.OwnerID || r.ResourceKey != doc.Key || expected.ID != doc.SkillID || expected.HeadNo != r.HeadNo || expected.Revision != 0 {
			return Conflict
		}
		current, err := get(tx, k, m, r.ID)
		if err != nil {
			return err
		}
		if current.DraftID != expected.DraftID || current.DraftVersion != expected.LockVersion {
			return Conflict
		}
		def := Definition{Key: doc.Key, Base: r.HeadNo, Name: doc.Name, Description: doc.Description, Instructions: doc.Instructions}
		if expected.DraftID != "" {
			prior, e := ReadDraft(tx, k, m, r.ID)
			if e != nil {
				return e
			}
			def.Base = prior.BaseRevision
			err = replaceDraft(tx, k, prior, m, def, doc.Files)
		} else {
			err = insertDraft(tx, k, m, r.ID, r.HeadNo, def, doc.Files)
		}
		if err != nil {
			return err
		}
		out, err = ReadDraft(tx, k, m, r.ID)
		return err
	})
	return out, err
}
