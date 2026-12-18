CREATE TABLE tblLubanTrialCase (
  id CHAR(36) NOT NULL DEFAULT '' COMMENT '用例 UUID',
  agent_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '所属智能体',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '用例名称',
  revision_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '上次保存时校验的版本',
  version INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '并发编辑版本',
  material MEDIUMBLOB NULL COMMENT '加密的上下文与输入',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uk_agent_case_name (agent_id, name),
  KEY idx_agent_case_order (agent_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='智能体调试预设用例';
