package hosted

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

func upgradeToolConnectionRef(conn *gorm.DB) error {
	var nullable int
	if err := conn.Raw(`SELECT COUNT(*) FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'tblLubanTool'
  AND COLUMN_NAME = 'connection_ref' AND IS_NULLABLE = 'YES'`).Scan(&nullable).Error; err != nil || nullable == 0 {
		return err
	}
	if err := conn.Exec("UPDATE tblLubanTool SET connection_ref = '', updated_at = updated_at WHERE connection_ref IS NULL").Error; err != nil {
		return err
	}
	return conn.Exec("ALTER TABLE tblLubanTool MODIFY connection_ref VARCHAR(128) NOT NULL DEFAULT '' COMMENT '部署侧的连接别名，空字符串表示未指定'").Error
}

// upgradeReviewedSchema can resume after a MySQL DDL auto-commit.
func upgradeReviewedSchema(conn *gorm.DB) error {
	if err := removeManagementForeignKeys(conn); err != nil {
		return err
	}
	for _, statement := range []string{
		"UPDATE tblLubanAgent SET trial_revision_id = 0, updated_at = updated_at WHERE trial_revision_id IS NULL",
		"ALTER TABLE tblLubanAgent MODIFY trial_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '执行阶段供同事试用的 Agent 修订 ID，0 表示未选择'",
		"ALTER TABLE tblLubanAgentRevision MODIFY description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明', MODIFY input_schema JSON NULL DEFAULT NULL COMMENT '输入参数的 JSON Schema', MODIFY agent_config JSON NULL DEFAULT NULL COMMENT '本版 Agent 配置，包括提示词和可选模型别名'",
		"ALTER TABLE tblLubanSkillRevision MODIFY description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明', MODIFY instructions MEDIUMTEXT NULL DEFAULT NULL COMMENT '该修订保存的完整规则正文'",
		"ALTER TABLE tblLubanTool MODIFY description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明', MODIFY input_schema JSON NULL DEFAULT NULL COMMENT '输入参数的 JSON Schema', MODIFY output_schema JSON NULL DEFAULT NULL COMMENT '输出结果的 JSON Schema'",
	} {
		if err := conn.Exec(statement).Error; err != nil {
			return err
		}
	}
	for _, index := range reviewedIndexes {
		// The original script omitted index names. MySQL chose the leading
		// column name, with a numeric suffix for repeated leading columns.
		var exists int
		err := conn.Raw(`SELECT COUNT(*) FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?`,
			index.table, index.old).Scan(&exists).Error
		if err != nil {
			return err
		}
		if exists > 0 {
			if err := conn.Exec(fmt.Sprintf("ALTER TABLE %s RENAME INDEX %s TO %s", index.table, index.old, index.name)).Error; err != nil {
				return err
			}
		}
	}
	for _, digest := range reviewedDigests {
		if err := upgradeDigest(conn, digest.table, digest.column, digest.comment); err != nil {
			return err
		}
	}
	return nil
}

var managementTables = []string{
	"tblLubanAgent", "tblLubanAgentRevision", "tblLubanSkill", "tblLubanSkillRevision", "tblLubanTool",
	"tblLubanSkillFile", "tblLubanAgentRevisionSkill", "tblLubanAgentRevisionTool", "tblLubanGrant",
}

func removeManagementForeignKeys(conn *gorm.DB) error {
	var keys []struct {
		TableName      string
		ConstraintName string
	}
	err := conn.Raw(`SELECT TABLE_NAME AS table_name, CONSTRAINT_NAME AS constraint_name
FROM information_schema.TABLE_CONSTRAINTS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME IN ? AND CONSTRAINT_TYPE = 'FOREIGN KEY'`, managementTables).Scan(&keys).Error
	if err != nil {
		return err
	}
	for _, key := range keys {
		name := strings.ReplaceAll(key.ConstraintName, "`", "``")
		if err := conn.Exec(fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY `%s`", key.TableName, name)).Error; err != nil {
			return err
		}
	}
	return nil
}

func schemaNeedsReview(conn *gorm.DB) (bool, error) {
	var count int
	err := conn.Raw(`SELECT COUNT(*) FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND (
  (TABLE_NAME = 'tblLubanAgentRevision' AND COLUMN_NAME = 'input_schema' AND IS_NULLABLE = 'NO')
  OR (((TABLE_NAME = 'tblLubanMember' AND COLUMN_NAME = 'token_digest')
    OR (TABLE_NAME = 'tblLubanSkillFile' AND COLUMN_NAME = 'sha256')
    OR (TABLE_NAME = 'tblLubanSchemaMigration' AND COLUMN_NAME = 'checksum'))
    AND COALESCE(COLLATION_NAME, '') <> 'utf8mb4_bin')
)`).Scan(&count).Error
	return count > 0, err
}

func columnType(conn *gorm.DB, table, column string) (string, error) {
	var kind string
	err := conn.Raw(`SELECT DATA_TYPE FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?`, table, column).Scan(&kind).Error
	return kind, err
}

func upgradeDigest(conn *gorm.DB, table, column, comment string) error {
	kind, err := columnType(conn, table, column)
	if err != nil {
		return err
	}
	switch kind {
	case "varchar":
		// The first reviewed schema stored hex with ASCII collation.
	case "binary":
		// Widen before encoding so arbitrary digest bytes are never interpreted
		// as text and the existing unique index stays in place.
		if err := conn.Exec(fmt.Sprintf("ALTER TABLE %s MODIFY %s VARBINARY(64) NOT NULL", table, column)).Error; err != nil {
			return err
		}
	case "varbinary":
		// A previous startup may have widened the column before being interrupted.
	default:
		return fmt.Errorf("unsupported digest type for %s.%s: %s", table, column, kind)
	}
	if kind != "varchar" {
		encode := fmt.Sprintf("UPDATE %s SET %s = LOWER(HEX(%s)) WHERE OCTET_LENGTH(%s) = 32", table, column, column, column)
		if err := conn.Exec(encode).Error; err != nil {
			return err
		}
	}
	return conn.Exec(fmt.Sprintf("ALTER TABLE %s MODIFY %s VARCHAR(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL COMMENT '%s'", table, column, comment)).Error
}

var reviewedDigests = []struct{ table, column, comment string }{
	{"tblLubanMember", "token_digest", "试用凭证 SHA-256 摘要，64 位小写十六进制"},
	{"tblLubanSkillFile", "sha256", "附件内容的 SHA-256 摘要，64 位小写十六进制"},
	{"tblLubanSchemaMigration", "checksum", "迁移脚本的 SHA-256 校验值，64 位小写十六进制"},
}

var reviewedIndexes = []struct{ table, old, name string }{
	{"tblLubanMember", "login_name", "uk_member_login_name"},
	{"tblLubanMember", "token_digest", "uk_member_token_digest"},
	{"tblLubanAgent", "agent_key", "uk_agent_key"},
	{"tblLubanAgent", "owner_id", "idx_agent_owner_updated"},
	{"tblLubanAgentRevision", "agent_id", "uk_agent_revision_no"},
	{"tblLubanAgentRevision", "agent_id_2", "uk_agent_revision_id"},
	{"tblLubanSkill", "skill_key", "uk_skill_key"},
	{"tblLubanSkill", "owner_id", "idx_skill_owner_updated"},
	{"tblLubanSkillRevision", "skill_id", "uk_skill_revision_no"},
	{"tblLubanSkillRevision", "skill_id_2", "uk_skill_revision_id"},
	{"tblLubanTool", "tool_key", "uk_tool_key"},
	{"tblLubanTool", "owner_id", "idx_tool_owner_updated"},
	{"tblLubanAgentRevisionSkill", "skill_revision_id", "idx_agent_revision_skill_revision"},
	{"tblLubanAgentRevisionTool", "tool_id", "idx_agent_revision_tool"},
	{"tblLubanGrant", "resource_type", "idx_grant_resource_action"},
}
