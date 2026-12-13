-- 管理员多播放账号与套餐分组绑定。
-- 改动：
--   plan_groups 新增 p115_playback_account_id（可空，外键 p115_accounts.id，ON DELETE RESTRICT）与普通索引；
--   新增约束：personal 模式下绑定必须为空，system 模式允许为空（未绑定）；
--   管理员账号启用唯一约束由“每个角色一个”收窄为“仅源账号一个”，播放账号可同时启用多个。
-- 回填：仅当恰好存在一个已启用的管理员播放账号时，把未绑定的 system 分组绑定到它；否则保持为空。
-- 回填在调整唯一索引之前执行；可重复执行，不覆盖已有绑定。

ALTER TABLE plan_groups
    ADD COLUMN IF NOT EXISTS p115_playback_account_id VARCHAR(25);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'fk_plan_groups_p115_playback_account'
          AND conrelid = 'plan_groups'::regclass
    ) THEN
        ALTER TABLE plan_groups
            ADD CONSTRAINT fk_plan_groups_p115_playback_account
            FOREIGN KEY (p115_playback_account_id) REFERENCES p115_accounts(id) ON DELETE RESTRICT;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'ck_plan_groups_p115_playback_account_mode'
          AND conrelid = 'plan_groups'::regclass
    ) THEN
        ALTER TABLE plan_groups
            ADD CONSTRAINT ck_plan_groups_p115_playback_account_mode
            CHECK (p115_playback_mode <> 'personal' OR p115_playback_account_id IS NULL);
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_plan_groups_p115_playback_account
    ON plan_groups (p115_playback_account_id);

UPDATE plan_groups
SET p115_playback_account_id = (
        SELECT id FROM p115_accounts
        WHERE owner_user_id IS NULL
          AND role = 'playback'
          AND enabled = true
          AND status <> 'revoked'
    )
WHERE p115_playback_mode = 'system'
  AND p115_playback_account_id IS NULL
  AND (
        SELECT count(*) FROM p115_accounts
        WHERE owner_user_id IS NULL
          AND role = 'playback'
          AND enabled = true
          AND status <> 'revoked'
    ) = 1;

DROP INDEX IF EXISTS uq_p115_accounts_enabled_shared_role;

CREATE UNIQUE INDEX IF NOT EXISTS uq_p115_accounts_enabled_shared_source
    ON p115_accounts (role)
    WHERE enabled = true
      AND owner_user_id IS NULL
      AND status <> 'revoked'
      AND role = 'source';
