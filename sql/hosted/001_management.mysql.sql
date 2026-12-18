CREATE TABLE tblLubanSchemaMigration (
  version_no INT UNSIGNED NOT NULL COMMENT '已完成的迁移版本号',
  checksum VARCHAR(64) NOT NULL COMMENT '迁移脚本的 SHA-256 校验值，64 位小写十六进制',
  applied_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '迁移完成时间，UTC，微秒精度',
  PRIMARY KEY (version_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='已完成的数据库迁移';

CREATE TABLE tblLubanMember (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  login_name VARCHAR(96) NOT NULL COMMENT '实例内唯一的登录名',
  role_code VARCHAR(16) NOT NULL COMMENT '成员角色，由创建成员的管理员指定',
  token_digest VARCHAR(64) NOT NULL COMMENT '试用凭证 SHA-256 摘要，64 位小写十六进制',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_member_login_name (login_name),
  UNIQUE KEY uk_member_token_digest (token_digest)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='平台成员和登录身份';

CREATE TABLE tblLubanAgent (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  agent_key VARCHAR(96) NOT NULL COMMENT '实例内唯一且稳定的 Agent 标识',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '资源维护人的成员 ID',
  head_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最后保存的修订号，0 表示尚无修订',
  trial_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '执行阶段供同事试用的 Agent 修订 ID，0 表示未选择',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_agent_key (agent_key),
  KEY idx_agent_owner_updated (owner_id, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='可配置的托管 Agent';

CREATE TABLE tblLubanAgentRevision (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  agent_id BIGINT UNSIGNED NOT NULL COMMENT '所属 Agent 的主记录 ID',
  revision_no INT UNSIGNED NOT NULL COMMENT '对象内递增的修订号，从 1 开始',
  name VARCHAR(160) NOT NULL COMMENT '供页面展示的名称',
  description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明',
  input_schema JSON NULL DEFAULT NULL COMMENT '输入参数的 JSON Schema',
  output_schema JSON NULL DEFAULT NULL COMMENT '输出结果的 JSON Schema',
  agent_config JSON NULL DEFAULT NULL COMMENT '本版 Agent 配置，包括提示词和可选模型别名',
  created_by BIGINT UNSIGNED NOT NULL COMMENT '创建该修订的成员 ID',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_agent_revision_no (agent_id, revision_no),
  UNIQUE KEY uk_agent_revision_id (agent_id, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 不可变配置修订';

CREATE TABLE tblLubanSkill (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  skill_key VARCHAR(96) NOT NULL COMMENT '实例内唯一且稳定的 Skill 标识',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '资源维护人的成员 ID',
  head_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最后保存的修订号，0 表示尚无修订',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_skill_key (skill_key),
  KEY idx_skill_owner_updated (owner_id, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='可共享的 Skill 规则';

CREATE TABLE tblLubanSkillRevision (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  skill_id BIGINT UNSIGNED NOT NULL COMMENT '所属 Skill 的主记录 ID',
  revision_no INT UNSIGNED NOT NULL COMMENT '对象内递增的修订号，从 1 开始',
  name VARCHAR(160) NOT NULL COMMENT '供页面展示的名称',
  description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明',
  instructions MEDIUMTEXT NULL DEFAULT NULL COMMENT '该修订保存的完整规则正文',
  created_by BIGINT UNSIGNED NOT NULL COMMENT '创建该修订的成员 ID',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_skill_revision_no (skill_id, revision_no),
  UNIQUE KEY uk_skill_revision_id (skill_id, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Skill 不可变正文修订';

CREATE TABLE tblLubanTool (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  tool_key VARCHAR(96) NOT NULL COMMENT '实例内唯一且稳定的共享工具标识',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '资源维护人的成员 ID',
  name VARCHAR(160) NOT NULL COMMENT '供页面展示的名称',
  description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明',
  kind VARCHAR(16) NOT NULL COMMENT '工具实现类型',
  impl_ref VARCHAR(255) NOT NULL COMMENT '被登记的工具实现标识',
  input_schema JSON NULL DEFAULT NULL COMMENT '输入参数的 JSON Schema',
  output_schema JSON NULL DEFAULT NULL COMMENT '输出结果的 JSON Schema',
  access_mode VARCHAR(16) NOT NULL COMMENT '工具读写属性，由维护人显式声明',
  connection_ref VARCHAR(128) NOT NULL DEFAULT '' COMMENT '部署侧的连接别名，空字符串表示未指定',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_tool_key (tool_key),
  KEY idx_tool_owner_updated (owner_id, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='实例内共享工具登记';

CREATE TABLE tblLubanSkillFile (
  skill_revision_id BIGINT UNSIGNED NOT NULL COMMENT '所选 Skill 不可变修订的 ID',
  relative_path VARCHAR(255) NOT NULL COMMENT '文件在本版 Skill 中的相对路径',
  media_type VARCHAR(96) NOT NULL COMMENT '附件的 MIME 类型',
  bucket VARCHAR(128) NOT NULL COMMENT '私有 COS 存储桶名称',
  object_key VARCHAR(512) NOT NULL COMMENT '本版附件不可覆盖的 COS 对象键',
  size_bytes BIGINT UNSIGNED NOT NULL COMMENT '附件实测字节数',
  sha256 VARCHAR(64) NOT NULL COMMENT '附件内容的 SHA-256 摘要，64 位小写十六进制',
  PRIMARY KEY (skill_revision_id, relative_path)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Skill 修订所附的私有 COS 文件';

CREATE TABLE tblLubanAgentRevisionSkill (
  agent_revision_id BIGINT UNSIGNED NOT NULL COMMENT '固定的 Agent 修订 ID',
  skill_id BIGINT UNSIGNED NOT NULL COMMENT '所属 Skill 的主记录 ID',
  skill_revision_id BIGINT UNSIGNED NOT NULL COMMENT '所选 Skill 不可变修订的 ID',
  PRIMARY KEY (agent_revision_id, skill_id),
  KEY idx_agent_revision_skill_revision (skill_revision_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 修订绑定的 Skill 及具体修订';

CREATE TABLE tblLubanAgentRevisionTool (
  agent_revision_id BIGINT UNSIGNED NOT NULL COMMENT '固定的 Agent 修订 ID',
  tool_id BIGINT UNSIGNED NOT NULL COMMENT '共享 Tool 登记 ID',
  PRIMARY KEY (agent_revision_id, tool_id),
  KEY idx_agent_revision_tool (tool_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 修订绑定的共享工具';

CREATE TABLE tblLubanGrant (
  member_id BIGINT UNSIGNED NOT NULL COMMENT '获授权的成员 ID',
  resource_type VARCHAR(16) NOT NULL COMMENT '授权资源类型，如 agent、skill、tool',
  resource_id BIGINT UNSIGNED NOT NULL COMMENT '对应资源类型的主记录 ID',
  action_code VARCHAR(24) NOT NULL COMMENT '获准执行的动作，如 use、bind、invoke',
  scope_json JSON NULL DEFAULT NULL COMMENT '该动作的范围限制；受限数据调用必须显式授权',
  granted_by BIGINT UNSIGNED NOT NULL COMMENT '执行授权的管理员成员 ID',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (member_id, resource_type, resource_id, action_code),
  KEY idx_grant_resource_action (resource_type, resource_id, action_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='成员在资源上的授权及可用范围';
