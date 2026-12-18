ALTER TABLE tblLubanModel
  ADD COLUMN model_type VARCHAR(16) NOT NULL DEFAULT 'openai' COMMENT '模型调用协议，openai 或 anthropic' AFTER model_name;
