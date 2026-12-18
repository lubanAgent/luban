CREATE TABLE tblLubanMCPConnection (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  connection_key VARCHAR(96) NOT NULL COMMENT '连接别名，同一环境内唯一',
  environment VARCHAR(48) NOT NULL COMMENT '连接所在的部署环境标识',
  endpoint VARCHAR(1024) NOT NULL COMMENT 'MCP 服务的 HTTP 或 HTTPS 端点',
  credential_ref VARCHAR(128) NOT NULL DEFAULT '' COMMENT '凭据环境变量名，留空表示未配置凭据引用',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '连接维护人的成员 ID',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_mcp_environment_connection (environment, connection_key),
  KEY idx_mcp_connection_key (connection_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='MCP 连接登记与凭据引用';

CREATE TABLE tblLubanWorkflowFunction (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  project_key VARCHAR(96) NOT NULL DEFAULT '' COMMENT '函数所属的来源项目标识',
  app_key VARCHAR(96) NOT NULL COMMENT '来源项目中的原 Agent 标识',
  function_key VARCHAR(96) NOT NULL COMMENT '来源 Workflow 中的函数标识',
  name VARCHAR(160) NOT NULL COMMENT '函数在平台上的显示名称',
  description TEXT NULL COMMENT '函数用途与适用场景',
  impl_ref VARCHAR(255) NOT NULL COMMENT '运行端登记的函数实现标识',
  signature VARCHAR(512) NOT NULL DEFAULT '' COMMENT '供维护者核对的输入与返回类型说明',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '函数登记维护人的成员 ID',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_workflow_function_source (project_key, app_key, function_key),
  KEY idx_workflow_function_owner (owner_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Workflow 函数登记';

CREATE TABLE tblLubanAgentRevisionFunction (
  agent_revision_id BIGINT UNSIGNED NOT NULL COMMENT '所属的 Agent 修订 ID',
  step_no INT UNSIGNED NOT NULL COMMENT '函数节点在本修订中的顺序，从 1 开始',
  function_id BIGINT UNSIGNED NOT NULL COMMENT '绑定的 Workflow 函数登记 ID',
  PRIMARY KEY (agent_revision_id, step_no),
  KEY idx_agent_revision_function (function_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 修订的函数节点绑定';
