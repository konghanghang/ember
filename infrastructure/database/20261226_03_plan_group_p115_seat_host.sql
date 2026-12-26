-- 按生效套餐分组控制 115 车主资格。新旧分组均默认关闭，无需手工回填。
-- 可重复执行，不覆盖管理员已设置的车主资格。
ALTER TABLE plan_groups
    ADD COLUMN IF NOT EXISTS p115_seat_host_enabled boolean NOT NULL DEFAULT false;
