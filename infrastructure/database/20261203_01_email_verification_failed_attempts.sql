-- 邮箱验证码错误次数：累计失败达到上限后该验证码作废。
-- 改动：email_verifications 新增 failed_attempts 列。
-- 历史行由默认值 0 覆盖，无需回填，可重复执行。

ALTER TABLE email_verifications
    ADD COLUMN IF NOT EXISTS failed_attempts integer NOT NULL DEFAULT 0;
