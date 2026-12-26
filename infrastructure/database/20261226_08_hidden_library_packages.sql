-- 隐藏资料库兑换包。原 library_id 沿用为包 ID，授权、提醒、偏好及历史回执无需改写。
-- 首次升级自动回填旧单库。重复执行时已有版本的配置不再补成员，避免恢复曾移除的库。
ALTER TABLE hidden_library_configs ADD COLUMN IF NOT EXISTS config_version bigint;

CREATE TABLE IF NOT EXISTS hidden_library_members (
    package_id text NOT NULL REFERENCES hidden_library_configs(library_id) ON DELETE CASCADE,
    library_id text NOT NULL,
    library_name text NOT NULL,
    library_type text NOT NULL,
    PRIMARY KEY (package_id, library_id)
);

CREATE TABLE IF NOT EXISTS user_hidden_library_history (
    user_id varchar(25) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    library_id text NOT NULL,
    PRIMARY KEY (user_id, library_id)
);

INSERT INTO hidden_library_members (package_id, library_id, library_name, library_type)
SELECT library_id, library_id, library_name, library_type
FROM hidden_library_configs
WHERE config_version IS NULL
ON CONFLICT (package_id, library_id) DO NOTHING;

-- 仅旧单库授权能确定历史来源，不能把后续加入包的库追溯给已失效的持有人。
INSERT INTO user_hidden_library_history (user_id, library_id)
SELECT g.user_id, g.library_id
FROM user_hidden_library_grants g
JOIN hidden_library_configs c ON c.library_id = g.library_id
WHERE c.config_version IS NULL
ON CONFLICT (user_id, library_id) DO NOTHING;

UPDATE hidden_library_configs SET config_version = 1 WHERE config_version IS NULL;
ALTER TABLE hidden_library_configs
    ALTER COLUMN config_version SET DEFAULT 1,
    ALTER COLUMN config_version SET NOT NULL;

-- 仅有效授权引用包的当前成员，失效来源只取已记录的用户历史。
CREATE OR REPLACE VIEW user_hidden_library_access AS
SELECT DISTINCT ON (user_id, library_id)
    user_id, library_id, library_name, library_type, active
FROM (
    SELECT g.user_id, m.library_id, m.library_name, m.library_type, m.package_id, true AS active
    FROM user_hidden_library_grants g
    JOIN hidden_library_members m ON m.package_id = g.library_id
    JOIN hidden_library_configs c ON c.library_id = m.package_id
    WHERE g.status = 'active' AND g.expires_at > statement_timestamp() AND NOT c.unavailable
    UNION ALL
    SELECT user_id, library_id, '', '', NULL, false
    FROM user_hidden_library_history
) AS sources
ORDER BY user_id, library_id, active DESC, package_id NULLS LAST;
