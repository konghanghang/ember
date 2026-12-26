-- 115 私家车队、成员历史、一次性邀请、兑换限流和通知去重。
-- 可重复执行，已有用户默认未参队，无需回填或改动套餐。
CREATE TABLE IF NOT EXISTS p115_seat_hosts (
    host_user_id varchar(25) PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    sharing_enabled boolean NOT NULL DEFAULT false,
    risk_acknowledged_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- 暂停服务不释放名额。删除用户前须先结束成员关系，结束记录允许外键置空。
CREATE TABLE IF NOT EXISTS p115_seats (
    id varchar(25) PRIMARY KEY,
    host_user_id varchar(25) REFERENCES users(id) ON DELETE SET NULL,
    passenger_user_id varchar(25) REFERENCES users(id) ON DELETE SET NULL,
    status varchar(10) NOT NULL,
    joined_at timestamptz NOT NULL DEFAULT now(),
    ended_at timestamptz,
    end_reason text NOT NULL DEFAULT '',
    CONSTRAINT ck_p115_seats_distinct_users CHECK (host_user_id <> passenger_user_id),
    CONSTRAINT ck_p115_seats_status CHECK (
        (status = 'active' AND host_user_id IS NOT NULL AND passenger_user_id IS NOT NULL
            AND ended_at IS NULL AND end_reason = '')
        OR (status = 'ended' AND ended_at IS NOT NULL)
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_p115_seats_active_passenger
    ON p115_seats (passenger_user_id) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_p115_seats_host_status ON p115_seats (host_user_id, status);

CREATE TABLE IF NOT EXISTS p115_seat_invites (
    id varchar(25) PRIMARY KEY,
    host_user_id varchar(25) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash varchar(64) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    used_by_user_id varchar(25) REFERENCES users(id) ON DELETE SET NULL,
    revoked_at timestamptz,
    CONSTRAINT ck_p115_seat_invites_terminal CHECK (
        (used_at IS NULL AND used_by_user_id IS NULL)
        OR (used_at IS NOT NULL AND revoked_at IS NULL)
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_p115_seat_invites_code_hash ON p115_seat_invites (code_hash);
CREATE INDEX IF NOT EXISTS idx_p115_seat_invites_host ON p115_seat_invites (host_user_id);

CREATE TABLE IF NOT EXISTS p115_seat_join_attempts (
    user_id varchar(25) PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    window_started_at timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    consecutive_failures integer NOT NULL DEFAULT 0 CHECK (consecutive_failures >= 0),
    locked_until timestamptz
);

CREATE TABLE IF NOT EXISTS p115_seat_notifications (
    dedupe_key varchar(255) PRIMARY KEY,
    sent_at timestamptz NOT NULL DEFAULT now()
);

-- 复用和清理按物理目标同序锁行。已清理记录仍用于阻止等待中的请求签发失效直链。
CREATE INDEX IF NOT EXISTS idx_playback_transfer_tasks_physical
    ON playback_transfer_tasks (playback_account_id, target_parent_id, target_file_id, id)
    WHERE target_file_id IS NOT NULL;
