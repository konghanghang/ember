-- 投稿确认、余额、脱敏流水和事务审计。可重复执行，旧投稿保持未发分，无需回填。
ALTER TABLE resource_submissions
    ADD COLUMN IF NOT EXISTS bonus_points integer NOT NULL DEFAULT 0 CHECK (bonus_points >= 0),
    ADD COLUMN IF NOT EXISTS awarded_points integer NOT NULL DEFAULT 0 CHECK (awarded_points >= 0),
    ADD COLUMN IF NOT EXISTS reviewed_at timestamptz;
ALTER TABLE admin_operation_logs ADD COLUMN IF NOT EXISTS point_details jsonb;

CREATE TABLE IF NOT EXISTS user_point_balances (
    user_id varchar(25) PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    balance bigint NOT NULL DEFAULT 0 CHECK (balance >= 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS point_ledger (
    id varchar(25) PRIMARY KEY,
    user_id varchar(25) REFERENCES users(id) ON DELETE SET NULL,
    reason_type text NOT NULL CHECK (reason_type IN ('submission_approved','admin_adjust','hidden_library_redeem')),
    ref_id text NOT NULL,
    delta bigint NOT NULL CHECK (delta <> 0),
    balance_after bigint NOT NULL CHECK (balance_after >= 0),
    base_points integer NOT NULL DEFAULT 0,
    bonus_points integer NOT NULL DEFAULT 0,
    idempotency_key text NOT NULL,
    request_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_point_ledger_request ON point_ledger(idempotency_key);
CREATE INDEX IF NOT EXISTS idx_point_ledger_user ON point_ledger(user_id, created_at DESC, id DESC);
