-- 首次升级只为仍启用的账号保留启用意愿，无法判断原因的旧停用记录需手动启用。
-- 空值仅存在于迁移期间，重复执行不会覆盖之后的人工启停或失效等待恢复状态。
ALTER TABLE p115_accounts ADD COLUMN IF NOT EXISTS enable_requested boolean;
UPDATE p115_accounts SET enable_requested = enabled AND status <> 'revoked'
WHERE enable_requested IS NULL;
ALTER TABLE p115_accounts
    ALTER COLUMN enable_requested SET DEFAULT false,
    ALTER COLUMN enable_requested SET NOT NULL;

-- 换号后允许保留未核实的路径。启用仍受 ck_p115_accounts_enabled_complete 约束。
ALTER TABLE p115_accounts DROP CONSTRAINT IF EXISTS ck_p115_accounts_location_state;
ALTER TABLE p115_accounts ADD CONSTRAINT ck_p115_accounts_location_state CHECK (
    (role = 'source'
        AND target_parent_id IS NULL AND target_parent_path IS NULL AND max_concurrent_streams IS NULL
        AND (
            (emby_path_prefix IS NULL AND source_root_id IS NULL)
            OR (emby_path_prefix IS NOT NULL AND left(emby_path_prefix, 1) = '/'
                AND right(emby_path_prefix, 1) <> '/'
                AND ((NOT enabled AND source_root_id IS NULL)
                     OR (source_root_id IS NOT NULL AND source_root_id ~ '^(0|[1-9][0-9]*)$')))
        ))
    OR (role = 'playback' AND emby_path_prefix IS NULL AND source_root_id IS NULL
        AND (owner_user_id IS NULL
            OR (target_parent_id IS NULL AND target_parent_path IS NULL)
            OR (target_parent_path IS NOT NULL AND btrim(target_parent_path) <> ''
                AND ((NOT enabled AND target_parent_id IS NULL)
                     OR (target_parent_id IS NOT NULL AND btrim(target_parent_id) <> '')))))
);
