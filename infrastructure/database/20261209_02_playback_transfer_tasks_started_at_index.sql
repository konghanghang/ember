-- 转存任务管理端列表按 started_at 倒序分页与日期筛选。
-- 改动：playback_transfer_tasks 新增索引 idx_playback_transfer_tasks_started_at。
-- 无数据变更，无需回填，可重复执行。

CREATE INDEX IF NOT EXISTS idx_playback_transfer_tasks_started_at
    ON playback_transfer_tasks (started_at DESC, id DESC);
