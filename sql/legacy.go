package schema

import (
	"fmt"

	"gorm.io/gorm"
)

// Checksums accepted by the original incremental installer.
const (
	preReviewChecksum    = "ac63350c59607716befb8c266e2393bbf6775b6a01ba35a0b43d5bc055a5a5e7"
	firstReviewChecksum  = "1b5f097351c4eab5b20cd05deeec0c11e7d2346cb3feaf51eb9ee53ea369777a"
	previewCaseChecksum  = "b24965ba8517e8f034b8685e493fc7beec7aa5feb294544246dceeea5e6816c1"
	previewTaskChecksum  = "c5534cebfb10123749b5eef902796d93d2ba74a8062c3a25526e13c489126fbd"
	secondReviewChecksum = "6d69dbde1d01165b75d55ba91b73e12dd13fa21b3801101254196149539ee756"
)

var legacyChecksums = map[int]string{
	17: "e4c8d9b0b7d39fbe49b747d2b86765c7e65e31f4a707c459bca5b661d1ca793e",
	2:  firstReviewChecksum, 3: secondReviewChecksum,
	1:  "02aa2cad82bd04bd5ca36fec8e3ea805bfe211076cd99d30019a4d9ad4baaf1e",
	4:  "02aa2cad82bd04bd5ca36fec8e3ea805bfe211076cd99d30019a4d9ad4baaf1e",
	5:  "660adc4d8230c31d51b7797797290826e18c92f994fe74fc5cb8d25e5811b7b2",
	6:  "d186d6bc7eb326516c6d45626e694b980896997f9e0d7664c1ff0dc32f9d1911",
	7:  "72b01c6f1a30f5506e7736c02b52644f95f357f9c8e6bb288f74f4236263cbbb",
	8:  "b633b9bef1ae74167e922156b430f40f7e92a312218ee2cd744177489d63e965",
	9:  "4b0e37f191b3eaa159fe816a0bf2961af8cf4c04cc137e679f66847d9320c5d7",
	10: "e02f0253575b2a5b11bbe79a26731e87f14e33a6e5c5836eedd83c20186f4828",
	11: "bb3ef3c82c3b306a0a371bea1fc7cec1590c7773fa150b73d5ee1414b497abee",
	12: "b5fb3a3ecd48403e367db143a8096d2dd2dd2d89180ca9440d07a5060b35cf9e",
	13: "7c30da71fc342c2ac2b79dfadda1d20a50b5b49d65d793d529fbb54ed5bd541d",
	14: "3d138ee64caa1c87db76e2b85328cc46fa3f8fcc2ecf30b51dbc19954bea1b8f",
	15: "32ccd354bcceadb1cc829b231ea9f66acf8dc6a0cb926205ec4c86a9723f7c0b",
	16: "1f0008ff32c2fc0288f4d1d5e34785729fcb377a5f80e6c88a5eebc44715abc3",
}

func knownLegacy(version int, checksum string) bool {
	if expected, ok := legacyChecksums[version]; ok && checksum == expected {
		return true
	}
	switch version {
	case 1:
		return checksum == preReviewChecksum || checksum == firstReviewChecksum || checksum == secondReviewChecksum
	case 11:
		return checksum == previewTaskChecksum
	case 15:
		return checksum == previewCaseChecksum
	}
	return false
}

// Older databases may be partway through an upgrade. MySQL commits each
// ALTER separately, so each step checks for its own completed state.
func upgradeLegacy(db *gorm.DB, version int) error {
	if version < 4 {
		needed, err := schemaNeedsReview(db)
		if err != nil {
			return err
		}
		if needed {
			if err := upgradeReviewedSchema(db); err != nil {
				return err
			}
		}
	}
	m := db.Migrator()
	if version < 6 && !m.HasColumn("tblLubanModel", "model_type") {
		if err := db.Exec(`ALTER TABLE tblLubanModel
  ADD COLUMN model_type VARCHAR(16) NOT NULL DEFAULT 'openai' COMMENT '模型调用协议，openai 或 anthropic' AFTER model_name`).Error; err != nil {
			return err
		}
	}
	if version < 8 && !m.HasColumn("tblLubanMCPConnection", "request_config") {
		if err := db.Exec(`ALTER TABLE tblLubanMCPConnection
  ADD COLUMN request_config MEDIUMBLOB NULL COMMENT '加密保存的 MCP 请求头模板和连接变量，NULL 使用历史连接配置'`).Error; err != nil {
			return err
		}
	}
	if version < 9 && !m.HasIndex("tblLubanMCPConnection", "uk_mcp_connection_key") {
		if err := db.Exec(`ALTER TABLE tblLubanMCPConnection
  ADD UNIQUE KEY uk_mcp_connection_key (connection_key),
  DROP INDEX uk_mcp_environment_connection,
  DROP INDEX idx_mcp_connection_key,
  CHANGE COLUMN environment credential_context VARCHAR(48) NOT NULL DEFAULT '' COMMENT '旧版凭据的加密上下文，新配置留空'`).Error; err != nil {
			return err
		}
	}
	if version < 10 && !m.HasColumn("tblLubanAgent", "is_deleted") {
		if err := db.Exec(`ALTER TABLE tblLubanAgent
  ADD COLUMN is_deleted TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '智能体删除标记：0未删除，1已删除'`).Error; err != nil {
			return err
		}
	}
	if version < 12 && !m.HasColumn("tblLubanTaskRun", "progress_json") {
		if err := db.Exec(`ALTER TABLE tblLubanTaskRun
  ADD COLUMN progress_json JSON NULL COMMENT '最近一次执行的步骤进度和动作摘要'`).Error; err != nil {
			return err
		}
	}
	if version < 13 && !m.HasColumn("tblLubanSkill", "is_deleted") {
		if err := db.Exec(`ALTER TABLE tblLubanSkill
  ADD COLUMN is_deleted TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'Skill 删除标记：保留被已删除智能体引用的历史修订'`).Error; err != nil {
			return err
		}
	}

	// Check every affected table before discarding legacy columns.
	type change struct {
		done             bool
		name, check, ddl string
	}
	changes := []change{
		{
			done: m.HasIndex("tblLubanWorkflowFunction", "uk_workflow_function_key") && !m.HasColumn("tblLubanWorkflowFunction", "project_key"),
			name: "duplicate_function_keys",
			check: `SELECT COUNT(*)
FROM (SELECT function_key FROM tblLubanWorkflowFunction GROUP BY function_key HAVING COUNT(*) > 1) AS duplicate_functions`,
			ddl: `ALTER TABLE tblLubanWorkflowFunction
  ADD UNIQUE KEY uk_workflow_function_key (function_key),
  DROP INDEX uk_workflow_function_source,
  DROP COLUMN project_key,
  DROP COLUMN app_key`,
		},
		{
			done: !m.HasColumn("tblLubanMCPConnection", "credential_ref") && !m.HasColumn("tblLubanMCPConnection", "credential_context"),
			name: "legacy_mcp_credentials",
			check: `SELECT COUNT(*)
FROM tblLubanMCPConnection WHERE credential_ref <> '' OR credential_context <> ''`,
			ddl: `ALTER TABLE tblLubanMCPConnection
  DROP COLUMN credential_ref,
  DROP COLUMN credential_context`,
		},
		{
			done: !m.HasColumn("tblLubanTool", "connection_ref") && !m.HasColumn("tblLubanTool", "output_schema"),
			name: "legacy_tool_bindings",
			check: `SELECT COUNT(*)
FROM tblLubanTool WHERE kind = 'mcp' OR connection_ref <> ''`,
			ddl: `ALTER TABLE tblLubanTool
  DROP COLUMN connection_ref,
  DROP COLUMN output_schema`,
		},
		{
			done: !m.HasColumn("tblLubanTaskRun", "last_trace_id"),
			name: "trace_pointer_mismatch",
			check: `SELECT COUNT(*)
FROM tblLubanTaskRun
WHERE last_trace_id <> COALESCE(
  JSON_UNQUOTE(JSON_EXTRACT(trace_ids, CONCAT('$[', GREATEST(COALESCE(JSON_LENGTH(trace_ids), 0) - 1, 0), ']'))), '')`,
			ddl: `ALTER TABLE tblLubanTaskRun
  DROP COLUMN last_trace_id`,
		},
	}
	for _, c := range changes {
		if c.done {
			continue
		}
		var count int64
		if err := db.Raw(c.check).Scan(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("legacy migration blocked: %s (%d rows)", c.name, count)
		}
	}
	for _, c := range changes {
		if !c.done {
			if err := db.Exec(c.ddl).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
