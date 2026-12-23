package mysql

import "gorm.io/gorm"

// DeleteSkill retains material when deleted Agents still reference the Skill.
func DeleteSkill(db *gorm.DB, actor Member, id uint64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		skills := catalog["skills"]
		if _, err := editable(tx, skills, actor, id); err != nil {
			return err
		}
		if err := protectDraft(tx, "skill", id, ""); err != nil {
			return err
		}
		if err := removeDraft(tx, skills, id); err != nil {
			return err
		}
		var refs struct {
			Total    int64
			Blocking int64
		}
		err := tx.Table("tblLubanAgentRevisionSkill b").
			Joins("LEFT JOIN tblLubanAgentRevision v ON v.id=b.agent_revision_id").
			Joins("LEFT JOIN tblLubanAgent a ON a.id=v.agent_id").
			Select("COUNT(*) AS total, COUNT(CASE WHEN COALESCE(a.is_deleted,0)=0 THEN 1 END) AS blocking").
			Where("b.skill_id=?", id).Scan(&refs).Error
		if err != nil {
			return err
		}
		if refs.Blocking != 0 {
			return Problem{Status: 409, Message: "仍被未删除智能体的当前或历史版本引用，无法删除"}
		}
		if refs.Total != 0 {
			return tx.Table(skills.Table).Where("id=?", id).Updates(map[string]any{"enabled": false, "is_deleted": true}).Error
		}
		revisions := tx.Table("tblLubanSkillRevision").Select("id").Where("skill_id = ?", id)
		if err := tx.Exec("DELETE FROM tblLubanSkillFile WHERE skill_revision_id IN (?)", revisions).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM tblLubanSkillRevision WHERE skill_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Exec("DELETE FROM tblLubanSkill WHERE id = ?", id).Error
	})
}
