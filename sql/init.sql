-- Luban platform · MySQL 5.7+ · utf8mb4
-- Select an empty database, then run "luban platform migrate" for bootstrap.
-- Management

CREATE TABLE IF NOT EXISTS tblLubanSchemaMigration (
  version_no INT UNSIGNED NOT NULL COMMENT '已完成的迁移版本号',
  checksum VARCHAR(64) NOT NULL COMMENT '迁移脚本的 SHA-256 校验值，64 位小写十六进制',
  applied_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '迁移完成时间，UTC，微秒精度',
  PRIMARY KEY (version_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='已完成的数据库迁移';

CREATE TABLE IF NOT EXISTS tblLubanMember (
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

CREATE TABLE IF NOT EXISTS tblLubanAgent (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  agent_key VARCHAR(96) NOT NULL COMMENT '实例内唯一且稳定的 Agent 标识',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '资源维护人的成员 ID',
  head_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最后保存的修订号，0 表示尚无修订',
  trial_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '执行阶段供同事试用的 Agent 修订 ID，0 表示未选择',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  is_deleted TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '智能体删除标记：0未删除，1已删除',
  execution_epoch BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '执行指针每次切换自增，防止切出又切回导致旧确认有效',
  PRIMARY KEY (id),
  UNIQUE KEY uk_agent_key (agent_key),
  KEY idx_agent_owner_updated (owner_id, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='可配置的托管 Agent';

CREATE TABLE IF NOT EXISTS tblLubanAgentRevision (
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
  change_note VARCHAR(512) NOT NULL DEFAULT '',
  base_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  content_hash BINARY(32) NULL,
  source_draft_id CHAR(36) NULL COMMENT '生成本修订的草稿 UUID',
  save_hash BINARY(32) NULL COMMENT '规范化提交请求摘要',
  PRIMARY KEY (id),
  UNIQUE KEY uk_agent_revision_no (agent_id, revision_no),
  UNIQUE KEY uk_agent_revision_id (agent_id, id),
  UNIQUE KEY uk_agent_source_draft (source_draft_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 不可变配置修订';

CREATE TABLE IF NOT EXISTS tblLubanSkill (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  skill_key VARCHAR(96) NOT NULL COMMENT '实例内唯一且稳定的 Skill 标识',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '资源维护人的成员 ID',
  head_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最后保存的修订号，0 表示尚无修订',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  is_deleted TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'Skill 删除标记：保留被已删除智能体引用的历史修订',
  PRIMARY KEY (id),
  UNIQUE KEY uk_skill_key (skill_key),
  KEY idx_skill_owner_updated (owner_id, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='可共享的 Skill 规则';

CREATE TABLE IF NOT EXISTS tblLubanSkillRevision (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  skill_id BIGINT UNSIGNED NOT NULL COMMENT '所属 Skill 的主记录 ID',
  revision_no INT UNSIGNED NOT NULL COMMENT '对象内递增的修订号，从 1 开始',
  name VARCHAR(160) NOT NULL COMMENT '供页面展示的名称',
  description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明',
  instructions MEDIUMTEXT NULL DEFAULT NULL COMMENT '该修订保存的完整规则正文',
  created_by BIGINT UNSIGNED NOT NULL COMMENT '创建该修订的成员 ID',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  change_note VARCHAR(512) NOT NULL DEFAULT '',
  base_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  content_hash BINARY(32) NULL,
  source_draft_id CHAR(36) NULL COMMENT '生成本修订的草稿 UUID',
  save_hash BINARY(32) NULL COMMENT '规范化提交请求摘要',
  PRIMARY KEY (id),
  UNIQUE KEY uk_skill_revision_no (skill_id, revision_no),
  UNIQUE KEY uk_skill_revision_id (skill_id, id),
  UNIQUE KEY uk_skill_source_draft (source_draft_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Skill 不可变正文修订';

CREATE TABLE IF NOT EXISTS tblLubanTool (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  tool_key VARCHAR(96) NOT NULL COMMENT '实例内唯一且稳定的共享工具标识',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '资源维护人的成员 ID',
  name VARCHAR(160) NOT NULL COMMENT '供页面展示的名称',
  description TEXT NULL DEFAULT NULL COMMENT '用途及使用说明',
  kind VARCHAR(16) NOT NULL COMMENT '工具实现类型',
  impl_ref VARCHAR(255) NOT NULL COMMENT '被登记的工具实现标识',
  input_schema JSON NULL DEFAULT NULL COMMENT '输入参数的 JSON Schema',
  access_mode VARCHAR(16) NOT NULL COMMENT '工具读写属性，由维护人显式声明',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_tool_key (tool_key),
  KEY idx_tool_owner_updated (owner_id, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='实例内共享工具登记';

CREATE TABLE IF NOT EXISTS tblLubanSkillFile (
  skill_revision_id BIGINT UNSIGNED NOT NULL COMMENT '所选 Skill 不可变修订的 ID',
  relative_path VARCHAR(255) NOT NULL COMMENT '文件在本版 Skill 中的相对路径',
  media_type VARCHAR(96) NOT NULL COMMENT '附件的 MIME 类型',
  bucket VARCHAR(128) NOT NULL COMMENT '私有 COS 存储桶名称',
  object_key VARCHAR(512) NOT NULL COMMENT '本版附件不可覆盖的 COS 对象键',
  size_bytes BIGINT UNSIGNED NOT NULL COMMENT '附件实测字节数',
  sha256 VARCHAR(64) NOT NULL COMMENT '附件内容的 SHA-256 摘要，64 位小写十六进制',
  PRIMARY KEY (skill_revision_id, relative_path)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Skill 修订所附的私有 COS 文件';

CREATE TABLE IF NOT EXISTS tblLubanAgentRevisionSkill (
  agent_revision_id BIGINT UNSIGNED NOT NULL COMMENT '固定的 Agent 修订 ID',
  skill_id BIGINT UNSIGNED NOT NULL COMMENT '所属 Skill 的主记录 ID',
  skill_revision_id BIGINT UNSIGNED NOT NULL COMMENT '所选 Skill 不可变修订的 ID',
  PRIMARY KEY (agent_revision_id, skill_id),
  KEY idx_skill_agent (skill_id, agent_revision_id),
  KEY idx_agent_revision_skill_revision (skill_revision_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 修订绑定的 Skill 及具体修订';

CREATE TABLE IF NOT EXISTS tblLubanAgentRevisionTool (
  agent_revision_id BIGINT UNSIGNED NOT NULL COMMENT '固定的 Agent 修订 ID',
  tool_id BIGINT UNSIGNED NOT NULL COMMENT '共享 Tool 登记 ID',
  PRIMARY KEY (agent_revision_id, tool_id),
  KEY idx_agent_revision_tool (tool_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 修订绑定的共享工具';

CREATE TABLE IF NOT EXISTS tblLubanModel (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  model_name VARCHAR(191) NOT NULL COMMENT '模型名，区分大小写',
  model_type VARCHAR(16) NOT NULL DEFAULT 'openai' COMMENT '模型调用协议，openai 或 anthropic',
  created_by BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '登记成员 ID，0 表示部署配置迁入',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  PRIMARY KEY (id),
  UNIQUE KEY uk_model_name (model_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='工作台共享模型名录';

CREATE TABLE IF NOT EXISTS tblLubanMCPConnection (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
  connection_key VARCHAR(96) NOT NULL COMMENT '连接别名，平台内唯一',
  endpoint VARCHAR(1024) NOT NULL COMMENT 'MCP 服务的 HTTP 或 HTTPS 端点',
  owner_id BIGINT UNSIGNED NOT NULL COMMENT '连接维护人的成员 ID',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，1 启用，0 停用',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '创建时间，UTC，微秒精度',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '最后修改时间，UTC，微秒精度',
  request_config MEDIUMBLOB NULL COMMENT '加密保存的 MCP 请求头模板和连接变量，NULL 使用历史连接配置',
  PRIMARY KEY (id),
  UNIQUE KEY uk_mcp_connection_key (connection_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='MCP 连接登记与请求配置';

CREATE TABLE IF NOT EXISTS tblLubanWorkflowFunction (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '内部自增主键',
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
  UNIQUE KEY uk_workflow_function_key (function_key),
  KEY idx_workflow_function_owner (owner_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Workflow 函数登记';

CREATE TABLE IF NOT EXISTS tblLubanAgentRevisionFunction (
  agent_revision_id BIGINT UNSIGNED NOT NULL COMMENT '所属的 Agent 修订 ID',
  step_no INT UNSIGNED NOT NULL COMMENT '函数节点在本修订中的顺序，从 1 开始',
  function_id BIGINT UNSIGNED NOT NULL COMMENT '绑定的 Workflow 函数登记 ID',
  PRIMARY KEY (agent_revision_id, step_no),
  KEY idx_agent_revision_function (function_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='Agent 修订的函数节点绑定';

CREATE TABLE IF NOT EXISTS tblLubanTaskRun (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务主键',
  run_id VARCHAR(64) NOT NULL DEFAULT '' COMMENT '用户可见的稳定 Run ID',
  agent_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '智能体 ID',
  revision_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '运行固定的智能体修订号',
  member_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '提交成员 ID',
  status VARCHAR(24) NOT NULL DEFAULT 'queued' COMMENT '任务状态',
  turn_no INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '等待补充的版本，用于并发控制',
  input_cipher MEDIUMBLOB NULL COMMENT '加密的输入与补充历史',
  input_preview VARCHAR(241) NOT NULL DEFAULT '' COMMENT '脱敏的输入摘要',
  result_json MEDIUMBLOB NULL COMMENT '执行结果',
  error_msg TEXT NULL COMMENT '执行错误摘要',
  request_json JSON NULL COMMENT '等待补充的字段或问题',
  trace_ids JSON NULL COMMENT '各次执行的 SDK Trace Run ID',
  trace_warning VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'Trace 写入告警',
  lease_token VARCHAR(36) NOT NULL DEFAULT '' COMMENT '当前 Worker 领取标识',
  lease_until DATETIME(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '工作租约截止时间',
  duration_ns BIGINT NOT NULL DEFAULT 0 COMMENT '累积执行耗时，纳秒',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) COMMENT '提交时间',
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6) COMMENT '更新时间',
  progress_json JSON NULL COMMENT '最近一次执行的步骤进度和动作摘要',
  channel VARCHAR(12) NOT NULL DEFAULT 'execute',
  has_snapshot TINYINT UNSIGNED NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  UNIQUE KEY uk_task_run_id (run_id),
  KEY idx_task_claim (status, id),
  KEY idx_task_expiry (status, lease_until),
  KEY idx_task_member (member_id, created_at, id),
  KEY idx_task_channel (agent_id,member_id,channel,created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='异步执行与等待补充的托管任务';

CREATE TABLE IF NOT EXISTS tblLubanAgentRevisionMCP (
  agent_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '所属的智能体修订 ID',
  connection_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '绑定的 MCP 连接 ID',
  PRIMARY KEY (agent_revision_id, connection_id),
  KEY idx_agent_revision_mcp_connection (connection_id, agent_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='智能体修订与 MCP 连接的绑定';

CREATE TABLE IF NOT EXISTS tblLubanWorkspaceDraft (
  resource_kind VARCHAR(8) NOT NULL COMMENT 'agent 或 skill',
  resource_id BIGINT UNSIGNED NOT NULL,
  draft_id CHAR(36) NOT NULL COMMENT '每次新建草稿分配新 UUID',
  base_revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本资源修订主键，新建为 0',
  base_head_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '开始编辑时最新修订号',
  lock_version BIGINT UNSIGNED NOT NULL DEFAULT 1,
  name VARCHAR(160) NOT NULL DEFAULT '',
  body JSON NOT NULL COMMENT '版本化编辑内容，不含明文凭证与附件字节',
  secret_cipher MEDIUMBLOB NULL COMMENT '仅存需要随草稿维护的密文',
  content_hash BINARY(32) NOT NULL,
  created_by BIGINT UNSIGNED NOT NULL,
  updated_by BIGINT UNSIGNED NOT NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (resource_kind,resource_id),
  UNIQUE KEY uk_draft_id (draft_id),
  KEY idx_draft_recent (updated_by,updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS tblLubanRunSnapshot (
  run_id VARCHAR(64) NOT NULL COMMENT '逻辑任务或同步运行 ID',
  agent_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  skill_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '仅独立 Skill 试用时使用',
  member_id BIGINT UNSIGNED NOT NULL,
  channel VARCHAR(12) NOT NULL COMMENT 'execute/debug/skill',
  config_source VARCHAR(12) NOT NULL COMMENT 'revision/draft/snapshot',
  revision_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '正式版本主键，草稿时为基线',
  draft_id CHAR(36) NOT NULL DEFAULT '',
  draft_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
  scope VARCHAR(12) NOT NULL COMMENT 'full/single/suffix/prefix',
  node_uid CHAR(36) NOT NULL DEFAULT '',
  config_hash BINARY(32) NOT NULL,
  input_hash BINARY(32) NOT NULL,
  source_run_id VARCHAR(64) NOT NULL DEFAULT '',
  source_trace_id VARCHAR(64) NOT NULL DEFAULT '',
  source_node_uid CHAR(36) NOT NULL DEFAULT '',
  case_id CHAR(36) NOT NULL DEFAULT '',
  case_version INT UNSIGNED NOT NULL DEFAULT 0,
  batch_id CHAR(36) NULL,
  request_id CHAR(36) NULL COMMENT '调试提交必填，每条用例单独派生',
  request_hash BINARY(32) NOT NULL,
  manifest JSON NOT NULL COMMENT '格式版、起止节点、依赖摘要、文件引用、输入来源和对照信息',
  config_cipher MEDIUMBLOB NULL COMMENT '完整运行配置密文，过期清空',
  input_cipher MEDIUMBLOB NULL COMMENT '同步运行原始材料，异步复用 TaskRun',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  expires_at DATETIME(6) NOT NULL,
  PRIMARY KEY (run_id),
  UNIQUE KEY uk_snapshot_request (member_id,request_id),
  KEY idx_snapshot_recent (agent_id,member_id,channel,created_at),
  KEY idx_snapshot_batch (member_id,batch_id,created_at),
  KEY idx_snapshot_expiry (expires_at,run_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS tblLubanNodeCheckpoint (
  trace_run_id VARCHAR(64) NOT NULL COMMENT '当次 SDK 尝试 ID',
  node_uid CHAR(36) NOT NULL,
  visit_no INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '可见节点访问序号，模型内部循环不递增',
  run_id VARCHAR(64) NOT NULL,
  agent_id BIGINT UNSIGNED NOT NULL,
  member_id BIGINT UNSIGNED NOT NULL,
  step_no INT UNSIGNED NOT NULL,
  span_id VARCHAR(64) NOT NULL DEFAULT '',
  node_state VARCHAR(16) NOT NULL COMMENT 'entered/success/error/skipped/stopped/interrupted/prepared',
  replay_state VARCHAR(16) NOT NULL COMMENT 'ready/missing/unsupported/expired',
  reason_code VARCHAR(48) NOT NULL DEFAULT '',
  codec_version INT UNSIGNED NOT NULL,
  contract_hash BINARY(32) NOT NULL,
  upstream_hash BINARY(32) NOT NULL,
  input_hash BINARY(32) NULL,
  payload_cipher MEDIUMBLOB NULL COMMENT '入口、声明的上下文和私有文件引用',
  output_cipher MEDIUMBLOB NULL COMMENT '确需保留的完整比较结果',
  output_hash BINARY(32) NULL,
  meta JSON NULL COMMENT '脱敏的类型、大小、模拟标志及耗时等',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  expires_at DATETIME(6) NOT NULL,
  PRIMARY KEY (trace_run_id,node_uid,visit_no),
  KEY idx_checkpoint_run (run_id,trace_run_id,step_no),
  KEY idx_checkpoint_recent (agent_id,member_id,node_uid,contract_hash,replay_state,created_at),
  KEY idx_checkpoint_expiry (expires_at,trace_run_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS tblLubanTrialCase (
  id CHAR(36) NOT NULL DEFAULT '' COMMENT '用例 UUID',
  agent_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '所属智能体',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '用例名称',
  revision_no INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '上次保存时校验的版本',
  version INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '并发编辑版本',
  material MEDIUMBLOB NULL COMMENT '加密的上下文与输入',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  node_uid CHAR(36) NOT NULL DEFAULT '',
  contract_hash BINARY(32) NULL,
  owner_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0 代表原资源可见范围，正值仅本人',
  source_run_id VARCHAR(64) NOT NULL DEFAULT '',
  PRIMARY KEY (id),
  KEY idx_agent_case_order (agent_id, created_at),
  UNIQUE KEY uk_case_scope_name (agent_id,owner_id,node_uid,name),
  KEY idx_case_scope (agent_id,owner_id,node_uid,created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='智能体调试预设用例';

-- Trace
-- Span shard = CRC32 IEEE of the complete run ID modulo 20.
CREATE TABLE IF NOT EXISTS tblLubanTraceRun (
    id            bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    service       varchar(128) NOT NULL DEFAULT '' COMMENT '服务名称',
    agent_key     varchar(255) NOT NULL DEFAULT '' COMMENT 'Agent标识',
    business_type varchar(64) NOT NULL DEFAULT '' COMMENT '业务类型',
    business_id   varchar(255) NOT NULL DEFAULT '' COMMENT '业务标识',
    request_id    varchar(255) NOT NULL DEFAULT '' COMMENT '请求标识',
    status        varchar(32) NOT NULL DEFAULT '' COMMENT '运行状态',
    started_at    datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns   bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    error_msg     longtext COMMENT '错误信息',
    create_time   bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time   bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted       tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_run_run_id (run_id),
    KEY idx_trace_run_agent_time (service, agent_key, started_at, run_id),
    KEY idx_trace_run_business (service, business_type, business_id, started_at),
    KEY idx_trace_run_time (started_at, run_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace运行摘要';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan0 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity0 (run_id, span_id),
    KEY idx_trace_span_time0 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表0';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan1 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity1 (run_id, span_id),
    KEY idx_trace_span_time1 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表1';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan2 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity2 (run_id, span_id),
    KEY idx_trace_span_time2 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表2';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan3 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity3 (run_id, span_id),
    KEY idx_trace_span_time3 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表3';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan4 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity4 (run_id, span_id),
    KEY idx_trace_span_time4 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表4';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan5 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity5 (run_id, span_id),
    KEY idx_trace_span_time5 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表5';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan6 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity6 (run_id, span_id),
    KEY idx_trace_span_time6 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表6';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan7 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity7 (run_id, span_id),
    KEY idx_trace_span_time7 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表7';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan8 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity8 (run_id, span_id),
    KEY idx_trace_span_time8 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表8';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan9 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity9 (run_id, span_id),
    KEY idx_trace_span_time9 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表9';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan10 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity10 (run_id, span_id),
    KEY idx_trace_span_time10 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表10';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan11 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity11 (run_id, span_id),
    KEY idx_trace_span_time11 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表11';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan12 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity12 (run_id, span_id),
    KEY idx_trace_span_time12 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表12';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan13 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity13 (run_id, span_id),
    KEY idx_trace_span_time13 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表13';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan14 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity14 (run_id, span_id),
    KEY idx_trace_span_time14 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表14';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan15 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity15 (run_id, span_id),
    KEY idx_trace_span_time15 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表15';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan16 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity16 (run_id, span_id),
    KEY idx_trace_span_time16 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表16';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan17 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity17 (run_id, span_id),
    KEY idx_trace_span_time17 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表17';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan18 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity18 (run_id, span_id),
    KEY idx_trace_span_time18 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表18';

CREATE TABLE IF NOT EXISTS tblLubanTraceSpan19 (
    id             bigint(20) unsigned NOT NULL AUTO_INCREMENT COMMENT '主键ID',
    run_id         varchar(64) NOT NULL DEFAULT '' COMMENT 'Run唯一标识',
    span_id        varchar(64) NOT NULL DEFAULT '' COMMENT 'Span唯一标识',
    parent_span_id varchar(64) NOT NULL DEFAULT '' COMMENT '父Span唯一标识',
    kind           varchar(64) NOT NULL DEFAULT '' COMMENT 'Span类型',
    status         varchar(32) NOT NULL DEFAULT '' COMMENT 'Span状态',
    started_at     datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00.000000' COMMENT '开始时间，UTC',
    duration_ns    bigint(20) NOT NULL DEFAULT 0 COMMENT '执行耗时，纳秒',
    event_json     longtext COMMENT '完整Trace事件JSON',
    create_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '创建时间，Unix秒',
    update_time    bigint(20) NOT NULL DEFAULT 0 COMMENT '更新时间，Unix秒',
    deleted        tinyint(3) unsigned NOT NULL DEFAULT 0 COMMENT '删除标记，0未删除',
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_span_identity19 (run_id, span_id),
    KEY idx_trace_span_time19 (started_at, run_id, span_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Luban Trace Span分表19';
