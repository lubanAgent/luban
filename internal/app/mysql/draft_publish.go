package mysql

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

// A ticket freezes the participant set, exact draft generations and current
// heads. The web layer authenticates the ticket including its expiry.
type VersionTarget struct {
	DraftVersion
	ID           uint64 `json:"id"`
	Name         string `json:"name"`
	BaseRevision uint64 `json:"base_revision"`
	HeadNo       uint64 `json:"head_no"`
	Revision     uint64 `json:"revision"`
	Unchanged    bool   `json:"unchanged"`
}
type VersionPlan struct {
	VersionTarget
	Skills []VersionTarget `json:"skills"`
}

func revisionDigest(d Definition, files []File) []byte {
	// Compare effective data only; base_no, object keys and projection fields
	// differ even when the editable content is unchanged.
	type attachment struct{ Path, Sum string }
	var manifest []attachment
	for _, f := range files {
		manifest = append(manifest, attachment{f.RelativePath, f.SHA256})
	}
	slices.SortFunc(manifest, func(a, b attachment) int { return strings.Compare(a.Path, b.Path) })
	data, _ := json.Marshal([]any{d.Name, d.Description, d.Instructions, d.Flow, d.BaseURL, d.ModelKeyCipher, d.ProjectKey, d.SourceAppKey, d.Artifacts, d.InputSchema, d.OutputSchema, manifest})
	hash := sha256.Sum256([]byte(normalizedJSON(string(data))))
	return hash[:]
}

func previewTarget(db *gorm.DB, k Catalog, m Member, d Draft, def Definition) (VersionTarget, error) {
	out := VersionTarget{DraftVersion: DraftVersion{d.DraftID, d.LockVersion}, ID: d.ID, Name: def.Name, HeadNo: d.HeadNo, BaseRevision: d.BaseRevision, Revision: d.HeadNo + 1}
	if !d.Enabled || d.Deleted {
		return out, Invalid("资源已停用或删除")
	}
	if d.HeadNo == 0 {
		return out, nil
	}
	head, err := Get(db, k, m, d.ID, d.HeadNo)
	if err != nil {
		return out, err
	}
	out.Unchanged = bytes.Equal(revisionDigest(head.Definition, head.Attachments), revisionDigest(def, d.Attachments))
	if out.Unchanged {
		out.Revision = d.HeadNo
	}
	return out, nil
}

func pinSkills(d *Definition, targets map[uint64]VersionTarget) bool {
	changed := false
	pin := func(refs []SkillBinding) {
		for i, b := range refs {
			if v, ok := targets[b.ID]; ok && b.DraftID != "" && b.DraftID == v.DraftID {
				refs[i] = SkillBinding{ID: b.ID, Revision: v.Revision}
				changed = true
			}
		}
	}
	pin(d.Skills)
	for _, n := range d.Flow {
		pin(n.Skills)
	}
	return changed
}

func buildPlan(db *gorm.DB, k Catalog, m Member, d Draft) (VersionPlan, map[uint64]Draft, error) {
	var plan VersionPlan
	var err error
	skills := map[uint64]Draft{}
	def := d.Definition
	if k.Singular == "agent" {
		def.Skills = slices.Clone(def.Skills)
		def.Flow = slices.Clone(def.Flow)
		for i := range def.Flow {
			def.Flow[i].Skills = slices.Clone(def.Flow[i].Skills)
		}
		targets := map[uint64]VersionTarget{}
		for _, binding := range def.Skills {
			if binding.DraftID == "" {
				continue
			}
			sk := catalog["skills"]
			child, e := ReadDraft(db, sk, m, binding.ID)
			if e != nil {
				return plan, nil, e
			}
			if child.DraftID != binding.DraftID {
				return plan, nil, Conflict
			}
			if e = child.Definition.validate("skills"); e != nil {
				return plan, nil, e
			}
			target, e := previewTarget(db, sk, m, child, child.Definition)
			if e != nil {
				return plan, nil, e
			}
			plan.Skills = append(plan.Skills, target)
			targets[binding.ID] = target
			skills[binding.ID] = child
		}
		pinSkills(&def, targets)
	}
	if err = def.validate(k.Singular + "s"); err != nil {
		return plan, nil, err
	}
	plan.VersionTarget, err = previewTarget(db, k, m, d, def)
	return plan, skills, err
}

func PreviewVersion(db *gorm.DB, k Catalog, m Member, id uint64, v DraftVersion) (VersionPlan, error) {
	d, err := ReadDraft(db, k, m, id)
	if err != nil {
		return VersionPlan{}, err
	}
	if !v.matches(d) {
		return VersionPlan{}, Conflict
	}
	plan, _, err := buildPlan(db, k, m, d)
	if err == nil && k.Singular == "agent" {
		err = lockAgentModels(db, d.Definition.Flow)
	}
	return plan, err
}

func savedVersion(db *gorm.DB, k Catalog, m Member, id uint64, draftID string, hash []byte) (bool, error) {
	var receipt struct {
		CreatedBy uint64
		SaveHash  []byte
	}
	err := db.Table(k.Table+"Revision").Select("created_by, save_hash").Where(k.Singular+"_id=? AND source_draft_id=?", id, draftID).Take(&receipt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if receipt.CreatedBy != m.ID || !bytes.Equal(hash, receipt.SaveHash) {
		return false, Conflict
	}
	return true, nil
}

func samePlan(a, b VersionPlan) bool {
	return a.VersionTarget == b.VersionTarget && slices.Equal(a.Skills, b.Skills)
}

// CommitVersion atomically consumes a draft generation. A consumed draft can
// be looked up even if a later version has already superseded the saved one.
func CommitVersion(db *gorm.DB, k Catalog, m Member, plan VersionPlan, note string, expired bool) error {
	if utf8.RuneCountInString(note) > 512 {
		return Invalid("版本说明请控制在 512 字以内")
	}
	if plan.Unchanged {
		return Invalid("与已有版本一致，无需重复保存")
	}
	request, _ := json.Marshal([]any{m.ID, k.Singular, plan, note})
	sum := sha256.Sum256(request)
	id := plan.ID
	r, err := get(db, k, m, id)
	if err != nil {
		return err
	}
	if r.Deleted {
		return Missing
	}
	if ok, e := savedVersion(db, k, m, id, plan.DraftID, sum[:]); e != nil || ok {
		return e
	}
	if expired {
		return Conflict
	}
	return withDraftTx(db, func(tx *gorm.DB) error {
		if k.Singular == "agent" {
			original, e := ReadDraft(tx, k, m, id)
			if e != nil || !plan.DraftVersion.matches(original) {
				if ok, err := savedVersion(tx, k, m, id, plan.DraftID, sum[:]); ok || err != nil {
					return err
				}
				return Conflict
			}
			if e = lockReferences(tx, m, original.Definition, Definition{}, false); e != nil {
				if ok, err := savedVersion(tx, k, m, id, plan.DraftID, sum[:]); ok || err != nil {
					return err
				}
				return e
			}
		}
		if _, err := editable(tx, k, m, id); err != nil {
			return err
		}
		if ok, e := savedVersion(tx, k, m, id, plan.DraftID, sum[:]); e != nil || ok {
			return e
		}
		d, e := ReadDraft(tx, k, m, id)
		if e != nil {
			return e
		}
		if !plan.DraftVersion.matches(d) {
			return Conflict
		}
		fresh, skills, e := buildPlan(tx, k, m, d)
		if e != nil {
			return e
		}
		if !samePlan(fresh, plan) {
			return Conflict
		}
		save := func(kind Catalog, draft Draft) error {
			def := draft.Definition
			if err := def.validate(kind.Singular + "s"); err != nil {
				return err
			}
			meta := revisionMetadata{draft.DraftID, note, draft.BaseRevisionID, sum[:], revisionDigest(def, draft.Attachments)}
			if err := writeRevision(tx, kind, m, draft.ID, draft.HeadNo, def, draft.Attachments, &meta); err != nil {
				return err
			}
			return removeDraft(tx, kind, draft.ID)
		}
		// Pin only after all child revisions have been reserved under their locks.
		targets := map[uint64]VersionTarget{}
		if k.Singular == "skill" {
			targets[id] = plan.VersionTarget
		}
		for _, target := range plan.Skills {
			child := skills[target.ID]
			if !target.Unchanged {
				if err := save(catalog["skills"], child); err != nil {
					return err
				}
			} else if err := removeDraft(tx, catalog["skills"], target.ID); err != nil {
				return err
			}
			targets[target.ID] = target
		}
		pinSkills(&d.Definition, targets)
		if err := save(k, d); err != nil {
			return err
		}
		if len(targets) == 0 {
			return nil
		}
		return visitAgentDrafts(tx, func(other Draft) error {
			if !pinSkills(&other.Definition, targets) {
				return nil
			}
			return replaceDraft(tx, catalog["agents"], other, m, other.Definition, nil)
		})
	})
}
