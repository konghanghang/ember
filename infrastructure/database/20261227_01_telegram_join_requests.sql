-- Telegram 入群申请与直接入群使用同一验证表，历史记录自动归入 direct，无需手工回填。
-- 申请和成员事件标识仅用于内部去重，私聊消息与群内提示分别存储。可重复执行。
ALTER TABLE telegram_group_verifications
    ADD COLUMN IF NOT EXISTS source varchar(16) NOT NULL DEFAULT 'direct',
    ADD COLUMN IF NOT EXISTS request_update_id bigint,
    ADD COLUMN IF NOT EXISTS requested_at timestamptz,
    ADD COLUMN IF NOT EXISTS private_message_id bigint,
    ADD COLUMN IF NOT EXISTS member_update_id bigint,
    ADD COLUMN IF NOT EXISTS member_event_at timestamptz;

CREATE UNIQUE INDEX IF NOT EXISTS uq_telegram_group_verifications_request_update
    ON telegram_group_verifications (chat_id, telegram_user_id, request_update_id)
    WHERE request_update_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_telegram_group_verifications_source_request
    ON telegram_group_verifications (source, chat_id, telegram_user_id, requested_at DESC, request_update_id DESC);
