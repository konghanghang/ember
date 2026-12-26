-- 运营身份与管理操作审计。历史用户默认无运营权限，无需历史审计回填，可重复执行。
ALTER TABLE users ADD COLUMN IF NOT EXISTS is_operator boolean NOT NULL DEFAULT false;
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'users'::regclass
                   AND conname = 'chk_users_operator_role') THEN
        ALTER TABLE users ADD CONSTRAINT chk_users_operator_role CHECK (NOT is_operator OR role = 'user');
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS admin_operation_logs (
    id bigserial PRIMARY KEY,
    operator_id text NOT NULL,
    operator_name text NOT NULL,
    operator_role text NOT NULL,
    source text NOT NULL,
    action text NOT NULL,
    target_type text NOT NULL,
    target_id text NOT NULL,
    target_name text NOT NULL,
    before_data jsonb,
    after_data jsonb,
    reason text NOT NULL,
    result text NOT NULL,
    error_message text NOT NULL,
    trace_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_admin_operation_logs_created ON admin_operation_logs (created_at DESC, id DESC);
