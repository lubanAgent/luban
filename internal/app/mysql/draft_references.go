package mysql

import (
	"gorm.io/gorm"
	"slices"
	"strings"
)

var draftReferenced = Problem{409, "此资源仍被 Agent 草稿引用，请先解除绑定"}

// Lock the union of old and new references in one deterministic order.
// The old binding may be disabled, so usability is checked only for new ones.
func lockReferences(tx *gorm.DB, m Member, d, old Definition, allowUnknown bool) error {
	var modelSteps []FlowStep
	for _, step := range d.Steps() {
		step.Model = strings.TrimSpace(step.Model)
		if step.Model != "" {
			modelSteps = append(modelSteps, step)
		}
	}
	if err := lockModels(tx, modelSteps, allowUnknown); err != nil {
		return err
	}
	for _, kind := range []string{"function", "mcp", "tool", "skill"} {
		var ids []uint64
		selected := map[uint64]bool{}
		for i, def := range []Definition{d, old} {
			add := func(id uint64) {
				if id > 0 {
					ids = append(ids, id)
					if i == 0 {
						selected[id] = true
					}
				}
			}
			switch kind {
			case "function":
				for _, s := range def.Flow {
					add(s.FunctionID)
				}
			case "mcp":
				for _, id := range def.MCPConnections {
					add(id)
				}
			case "tool":
				for _, id := range def.Tools {
					add(id)
				}
			case "skill":
				for _, s := range def.Skills {
					add(s.ID)
				}
			}
		}
		slices.Sort(ids)
		for _, id := range slices.Compact(ids) {
			if kind == "function" || kind == "mcp" {
				table := functionTable
				if kind == "mcp" {
					if !m.Admin() {
						return Forbidden
					}
					table = connectionTable
				}
				var row struct{ ID uint64 }
				if err := lockedCapability(tx, table, id, m, &row); err != nil {
					return err
				}
			} else {
				k := catalog[kind+"s"]
				r, err := lockedResource(tx, k, id)
				if err != nil {
					return err
				}
				if !selected[id] {
					continue
				}
				if r.Deleted {
					return Invalid("引用的资源已删除")
				}
				if !m.Admin() && r.OwnerID != m.ID && !(kind == "tool" && isSystemKey(r.ResourceKey)) {
					return Forbidden
				}
			}
		}
	}
	for _, b := range d.Skills {
		var count int64
		var q *gorm.DB
		if b.DraftID != "" {
			q = draftScope(tx, catalog["skills"], b.ID).Where("draft_id=?", b.DraftID)
		} else {
			q = tx.Table("tblLubanSkillRevision").Where("skill_id=? AND revision_no=?", b.ID, b.Revision)
		}
		if err := q.Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return Conflict
		}
	}
	return nil
}

// The caller holds the target resource lock. Other saves must take the same
// lock before adding or removing a binding. Keep the scan bounded even under
// concurrent unrelated draft creation.
func visitAgentDrafts(tx *gorm.DB, visit func(Draft) error) error {
	query := func() *gorm.DB { return tx.Table(draftTable).Where("resource_kind='agent'") }
	var maxID, after uint64
	if err := query().Select("COALESCE(MAX(resource_id),0)").Scan(&maxID).Error; err != nil {
		return err
	}
	for after < maxID {
		var rows []draftRow
		if err := query().Where("resource_id>? AND resource_id<=?", after, maxID).Order("resource_id").Limit(200).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			d, err := unpackDraft(row, Resource{ID: row.ResourceID})
			if err != nil {
				return err
			}
			if err = visit(d); err != nil {
				return err
			}
			after = row.ResourceID
		}
	}
	return nil
}

func protectDraft(tx *gorm.DB, kind string, id uint64, key string) error {
	return visitAgentDrafts(tx, func(d Draft) error {
		for _, s := range d.Definition.Flow {
			used := false
			switch kind {
			case "skill":
				used = slices.ContainsFunc(s.Skills, func(b SkillBinding) bool { return b.ID == id && (key == "" || b.DraftID == key) })
			case "function":
				used = s.FunctionID == id
			case "mcp":
				used = slices.Contains(s.MCPConnections, id)
			case "tool":
				used = slices.Contains(s.Tools, id)
			case "model":
				used = strings.TrimSpace(s.Model) == key
			}
			if used {
				return draftReferenced
			}
		}
		return nil
	})
}
