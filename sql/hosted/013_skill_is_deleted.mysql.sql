ALTER TABLE tblLubanSkill
  ADD COLUMN is_deleted TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'Skill 删除标记：保留被已删除智能体引用的历史修订';
