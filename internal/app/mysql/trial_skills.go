package mysql

import (
	"strings"

	"gorm.io/gorm"
)

// TrialSkill is the root document of a Skill revision pinned by an Agent.
type TrialSkill struct {
	DraftID                              string `gorm:"-"`
	DraftVersion                         uint64 `gorm:"-"`
	Files                                []File `gorm:"-"`
	SkillID, Revision                    uint64
	Key, Name, Description, Instructions string
	OwnerID                              uint64
	Enabled, HasAttachments              bool
}

// TrialSkills reads pinned Skill documents after the caller authorizes the
// Agent. Each binding must still be enabled and usable by the submitter.
func TrialSkills(db *gorm.DB, actor Member, agent Detail) ([]TrialSkill, error) {
	if len(agent.Definition.Skills) == 0 {
		return nil, nil
	}
	var rows []TrialSkill
	err := db.Table("tblLubanAgentRevision AS a").
		Joins("JOIN tblLubanAgentRevisionSkill b ON b.agent_revision_id=a.id").
		Joins("JOIN tblLubanSkill s ON s.id=b.skill_id").
		Joins("JOIN tblLubanSkillRevision r ON r.id=b.skill_revision_id AND r.skill_id=s.id").
		Select("s.id AS skill_id, r.revision_no AS revision, s.skill_key AS `key`, r.name, r.description, r.instructions, s.owner_id, s.enabled, "+
			"EXISTS (SELECT 1 FROM tblLubanSkillFile f WHERE f.skill_revision_id=r.id) AS has_attachments").
		Where("a.agent_id=? AND a.revision_no=?", agent.ID, agent.Revision).
		Order("s.skill_key").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) != len(agent.Definition.Skills) {
		return nil, Invalid("绑定的 Skill 修订已不可用")
	}
	for _, row := range rows {
		if !actor.Admin() && actor.ID != row.OwnerID {
			return nil, Forbidden
		}
		if !row.Enabled {
			return nil, Invalid("绑定的 Skill 已停用：" + row.Name)
		}
		if strings.TrimSpace(row.Instructions) == "" {
			return nil, Invalid("绑定的 Skill 正文为空：" + row.Name)
		}
	}
	return rows, nil
}
