ALTER TABLE tblLubanTaskRun
  ADD COLUMN progress_json JSON NULL COMMENT '最近一次执行的步骤进度和动作摘要';
