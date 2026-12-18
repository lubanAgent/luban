ALTER TABLE tblLubanMCPConnection
  ADD COLUMN request_config MEDIUMBLOB NULL COMMENT '加密保存的 MCP 请求头模板和连接变量，NULL 使用历史连接配置';
