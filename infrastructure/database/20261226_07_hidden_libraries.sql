-- 隐藏库定价、按用户限时授权及兑换回执。新增表和可空列，可重复执行，无需回填旧流水。
CREATE TABLE IF NOT EXISTS hidden_library_configs (
    library_id text PRIMARY KEY,
    library_name text NOT NULL,
    library_type text NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    unavailable boolean NOT NULL DEFAULT false,
    points_per_month bigint NOT NULL CHECK (points_per_month > 0),
    description text NOT NULL DEFAULT '',
    sort_order integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS user_hidden_library_grants (
    id varchar(25) PRIMARY KEY,
    user_id varchar(25) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    library_id text NOT NULL REFERENCES hidden_library_configs(library_id) ON DELETE RESTRICT,
    status text NOT NULL CHECK (status IN ('active','expired','revoked')),
    version bigint NOT NULL CHECK (version > 0),
    expires_at timestamptz NOT NULL,
    last_redeemed_at timestamptz NOT NULL,
    expiry_notified_for timestamptz,
    revoked_at timestamptz,
    revoke_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_hidden_grant_user_library ON user_hidden_library_grants (user_id,library_id);
CREATE INDEX IF NOT EXISTS idx_hidden_grant_expiry ON user_hidden_library_grants(status,expires_at);
ALTER TABLE point_ledger ADD COLUMN IF NOT EXISTS redemption jsonb;
