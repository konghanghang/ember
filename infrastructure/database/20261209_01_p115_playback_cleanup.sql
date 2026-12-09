-- 115 playback 容量清理：按账号容量上限删除 Ember 转存的最久未访问文件。
-- 改动：
--   p115_accounts 新增 cleanup_capacity_gb（可空，非空时 >= 200）、last_cleanup_at、last_cleanup_deleted_count；
--   playback_transfer_tasks 新增 cleaned_at、清理候选部分索引与管理端列表 started_at 索引。
-- 存量行保持 NULL（未设置上限、未清理），无需回填，可重复执行。

ALTER TABLE p115_accounts
    ADD COLUMN IF NOT EXISTS cleanup_capacity_gb integer,
    ADD COLUMN IF NOT EXISTS last_cleanup_at timestamptz,
    ADD COLUMN IF NOT EXISTS last_cleanup_deleted_count integer;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'ck_p115_accounts_cleanup_capacity_gb'
          AND conrelid = 'p115_accounts'::regclass
    ) THEN
        ALTER TABLE p115_accounts
            ADD CONSTRAINT ck_p115_accounts_cleanup_capacity_gb
            CHECK (cleanup_capacity_gb IS NULL OR cleanup_capacity_gb >= 200);
    END IF;
END $$;

ALTER TABLE playback_transfer_tasks
    ADD COLUMN IF NOT EXISTS cleaned_at timestamptz;

-- 清理统计与候选只看未清理的成功转存
CREATE INDEX IF NOT EXISTS idx_playback_transfer_tasks_cleanup
    ON playback_transfer_tasks (playback_account_id, target_parent_id)
    WHERE status = 'succeeded' AND cleaned_at IS NULL AND target_file_id IS NOT NULL;

-- 转存任务管理端列表按 started_at 倒序分页与日期筛选
CREATE INDEX IF NOT EXISTS idx_playback_transfer_tasks_started_at
    ON playback_transfer_tasks (started_at DESC, id DESC);
