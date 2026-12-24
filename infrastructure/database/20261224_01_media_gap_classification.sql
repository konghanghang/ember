-- 缺集分类、库存摘要与人工决定。旧工单保留空分类，扫描时逐步更新，无需离线回填，可重复执行。
ALTER TABLE media_gaps
    ADD COLUMN IF NOT EXISTS review_evidence text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS category varchar(20) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS category_reason text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS inventory_count integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_episode integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS aired_through integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS runtime_minutes integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS review_decision varchar(12) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS aired_count integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS episode_tmdb_id bigint NOT NULL DEFAULT 0;
