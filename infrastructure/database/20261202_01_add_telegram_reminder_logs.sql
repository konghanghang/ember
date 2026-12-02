-- Bot 主动预警去重审计表：记录限时权益到期预警与观看保号临检提醒的发送结果与幂等去重键。
-- 改动：新增 telegram_reminder_logs 表及唯一索引 uq_telegram_reminder_logs_type_dedupe、用户查询索引 idx_telegram_reminder_logs_user_created。
-- 无需历史数据回填，可重复执行。

CREATE TABLE IF NOT EXISTS telegram_reminder_logs (
    id varchar(64) PRIMARY KEY,
    user_id varchar(25) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    entitlement_id varchar(120) NOT NULL,
    reminder_type varchar(50) NOT NULL,
    dedupe_key varchar(200) NOT NULL,
    status varchar(20) NOT NULL,
    error_code varchar(80),
    sent_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_telegram_reminder_logs_type_dedupe
    ON telegram_reminder_logs (reminder_type, dedupe_key);

CREATE INDEX IF NOT EXISTS idx_telegram_reminder_logs_user_created
    ON telegram_reminder_logs (user_id, created_at DESC);
