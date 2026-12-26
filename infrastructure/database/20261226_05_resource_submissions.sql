-- 资源投稿与 115 接收尝试。新增表及索引，不回填，可重复执行。
CREATE TABLE IF NOT EXISTS resource_submissions (
    id varchar(25) PRIMARY KEY,
    user_id varchar(25) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    source text NOT NULL CHECK (source IN ('web','telegram')),
    share_id_hash varchar(64) NOT NULL,
    share_ciphertext text NOT NULL,
    title text NOT NULL,
    media_type text NOT NULL CHECK (media_type IN ('movie','tv','other')),
    tmdb_id bigint CHECK (tmdb_id > 0),
    note text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('pending','transferring','transfer_failed','needs_review','awaiting_import','rejected','approved')),
    base_points integer NOT NULL CHECK (base_points > 0),
    items jsonb NOT NULL,
    attempt_id text NOT NULL DEFAULT '',
    selected_ids jsonb,
    received_ids jsonb,
    failed_ids jsonb,
    transfer_error text NOT NULL DEFAULT '',
    reviewer_id text NOT NULL DEFAULT '',
    review_note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_submission_active_share ON resource_submissions (share_id_hash) WHERE status <> 'rejected';
CREATE INDEX IF NOT EXISTS idx_submission_owner ON resource_submissions (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_submission_queue ON resource_submissions (status, updated_at);
CREATE INDEX IF NOT EXISTS idx_submission_tmdb ON resource_submissions (media_type, tmdb_id);

CREATE TABLE IF NOT EXISTS resource_transfer_attempts (
    id varchar(25) PRIMARY KEY,
    submission_id varchar(25) NOT NULL REFERENCES resource_submissions(id) ON DELETE CASCADE,
    actor_id text NOT NULL,
    account_id text NOT NULL,
    directory text NOT NULL,
    status text NOT NULL,
    item_ids jsonb NOT NULL,
    received_ids jsonb,
    failed_ids jsonb,
    error_message text NOT NULL DEFAULT '',
    evidence text NOT NULL DEFAULT '',
    reconciled_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_transfer_attempt_account ON resource_transfer_attempts (account_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_transfer_attempt_submission ON resource_transfer_attempts (submission_id, created_at DESC);
