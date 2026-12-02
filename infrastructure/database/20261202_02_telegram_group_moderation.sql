-- Telegram 群管能力（网页入群验证、关键词回复与封禁管理）核心表。
-- 改动：新增 telegram_group_verifications、telegram_keyword_rules、telegram_group_bans 表及查询/唯一索引。
-- 无需历史数据回填，可重复执行。

CREATE TABLE IF NOT EXISTS telegram_group_verifications (
    id varchar(32) PRIMARY KEY,
    chat_id bigint NOT NULL,
    telegram_user_id bigint NOT NULL,
    telegram_username varchar(64) NOT NULL DEFAULT '',
    telegram_display_name varchar(128) NOT NULL DEFAULT '',
    token_hash varchar(64) NOT NULL,
    prompt_message_id bigint,
    status varchar(24) NOT NULL,
    resolved_by_telegram_id bigint,
    expires_at timestamptz NOT NULL,
    resolved_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT NOW(),
    updated_at timestamptz NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_telegram_group_verifications_token_hash
    ON telegram_group_verifications (token_hash);

CREATE INDEX IF NOT EXISTS idx_telegram_group_verifications_chat_user_status
    ON telegram_group_verifications (chat_id, telegram_user_id, status);

CREATE INDEX IF NOT EXISTS idx_telegram_group_verifications_status_expires
    ON telegram_group_verifications (status, expires_at);

CREATE TABLE IF NOT EXISTS telegram_keyword_rules (
    id varchar(32) PRIMARY KEY,
    name varchar(100) NOT NULL,
    match_type varchar(16) NOT NULL,
    pattern text NOT NULL,
    reply_text text NOT NULL,
    reply_buttons jsonb NOT NULL DEFAULT '[]'::jsonb,
    cooldown_seconds integer NOT NULL DEFAULT 10,
    delete_after_seconds integer NOT NULL DEFAULT 0,
    priority integer NOT NULL DEFAULT 100,
    enabled boolean NOT NULL DEFAULT TRUE,
    created_at timestamptz NOT NULL DEFAULT NOW(),
    updated_at timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_telegram_keyword_rules_enabled_priority
    ON telegram_keyword_rules (enabled, priority);

CREATE TABLE IF NOT EXISTS telegram_group_bans (
    id varchar(32) PRIMARY KEY,
    chat_id bigint NOT NULL,
    telegram_user_id bigint NOT NULL,
    telegram_username varchar(64) NOT NULL DEFAULT '',
    telegram_display_name varchar(128) NOT NULL DEFAULT '',
    source varchar(24) NOT NULL,
    reason varchar(255) NOT NULL DEFAULT '',
    operator_telegram_id bigint,
    operator_name varchar(128) NOT NULL DEFAULT '',
    expires_at timestamptz,
    status varchar(16) NOT NULL,
    unbanned_at timestamptz,
    unbanned_by varchar(128) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT NOW(),
    updated_at timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_telegram_group_bans_chat_user_status
    ON telegram_group_bans (chat_id, telegram_user_id, status);

CREATE INDEX IF NOT EXISTS idx_telegram_group_bans_status_created
    ON telegram_group_bans (status, created_at DESC);
