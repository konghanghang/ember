-- 记录实际触发新增转存的 Ember 用户。用户删除后保留原 ID，不建立外键。
-- 历史任务无法从播放账号推断发起人，保持 NULL，无需回填，可重复执行。
ALTER TABLE playback_transfer_tasks
    ADD COLUMN IF NOT EXISTS user_id varchar(25);

CREATE INDEX IF NOT EXISTS idx_playback_transfer_tasks_user_id
    ON playback_transfer_tasks (user_id) WHERE user_id IS NOT NULL;
