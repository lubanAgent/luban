-- Require all four counts in 014_simplify_capabilities.preflight.sql to be zero.
-- Stop writers and back up the affected tables before running this migration.
CREATE TABLE IF NOT EXISTS tblLubanAgentRevisionMCP (
  agent_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '所属的智能体修订 ID',
  connection_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '绑定的 MCP 连接 ID',
  PRIMARY KEY (agent_revision_id, connection_id),
  KEY idx_agent_revision_mcp_connection (connection_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='智能体修订与 MCP 连接的绑定';

ALTER TABLE tblLubanWorkflowFunction
  ADD UNIQUE KEY uk_workflow_function_key (function_key),
  DROP INDEX uk_workflow_function_source,
  DROP COLUMN project_key,
  DROP COLUMN app_key;

ALTER TABLE tblLubanMCPConnection
  DROP COLUMN credential_ref,
  DROP COLUMN credential_context;

ALTER TABLE tblLubanTool
  DROP COLUMN connection_ref,
  DROP COLUMN output_schema;

ALTER TABLE tblLubanTaskRun
  DROP COLUMN last_trace_id;
