-- 兑换码签发审计只保存权益和内部 ID。旧记录无需回填，可重复执行。
ALTER TABLE admin_operation_logs ADD COLUMN IF NOT EXISTS issue_details jsonb;
