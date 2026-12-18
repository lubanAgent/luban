ALTER TABLE tblLubanMCPConnection
  ADD UNIQUE KEY uk_mcp_connection_key (connection_key),
  DROP INDEX uk_mcp_environment_connection,
  DROP INDEX idx_mcp_connection_key,
  CHANGE COLUMN environment credential_context VARCHAR(48) NOT NULL DEFAULT '' COMMENT '旧版凭据的加密上下文，新配置留空';
