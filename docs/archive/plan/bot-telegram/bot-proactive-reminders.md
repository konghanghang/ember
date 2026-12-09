# Bot 用户到期预警与保号临检提醒实现方案

> 状态：已归档（随 `v2.5.2` 发布）
> 负责人：Ember
> 更新时间：2026-12-02

## 背景

这个问题为什么现在要解决：

- 目前 `check-expired` 与观看保号定时任务仅在到期或考核失败时执行权益失效与 Emby 访问降级/禁用，事前没有主动提醒渠道。
- 已绑定 Telegram 的用户经常在“突然无法播放”后才到群里或私聊询问原因，既影响续费体验，也增加了管理员人工答疑成本。
- 在权益自然到期前或保号检查临近前发送一次精准、可去重的私聊预警，可以直接引导用户续费或完成保号条件。

## 目标

本方案要实现：

1. **限时权益到期预警**：对当前生效的限时权益（排除永久权益与已封禁用户），在到期前配置的提前天数窗口内，向已绑定 Telegram 的用户发送私聊提醒。
2. **保号临检预警**：对开启保号规则且当前生效的分组权益，在首次检查日或周期考核窗口临近且当前尚未达标时，向已绑定 Telegram 的用户发送私聊提醒。
3. **严格幂等与防刷屏**：同一用户、同一权益、同一提醒周期/档位仅发送一次，定时任务重复执行或服务重启不重复推送。
4. **预留静音规则接入点**：定义稳定事件类型，后续可直接接入 `docs/plan/bot-telegram/notification-mute-rules.md` 的个人通知偏好开关（该计划已于 2026-12-09 取消并删除）。

## 非目标

本次明确不做：

- 不在群聊中公开点名提醒个人到期或保号未达标情况（所有提醒仅发个人私聊）。
- 不新增邮件、短信或 Web Push 提醒渠道；首版仅覆盖 Telegram。
- 不改变现有 `check-expired` 与观看保号 worker 的失效判定规则与执行时间。
- 不为每次提醒绕过 Emby 统计缓存做高频全量实时请求；Emby 统计失败时跳过提醒而非误报未达标。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：
  - `docs/system-architecture.md`
  - `docs/reference/bot-architecture-reference.md`
  - `docs/reference/playback-reporting-api-contract.md`
  - `docs/plan/bot-telegram/group-checkin-retention.md`
  - `docs/plan/bot-telegram/notification-mute-rules.md`（该计划已于 2026-12-09 取消并删除）
- 相关服务/模型：
  - `services/api/internal/app/cron.go`
  - `services/api/internal/services/system/expiry.go`
  - `services/api/internal/services/entitlement/watch_retention_worker.go`
  - `services/api/internal/integrations/notifier/notifier.go`
  - `services/bot/app/server.py`、`services/bot/app/handlers/telegram_handler.py`、`services/bot/app/formatters/message_formatter.py`
- 当前行为：
  - 定时任务统一使用 `CRON_TIMEZONE` 调度。
  - `BotNotifier` 已支持火忘式及带响应结果的 POST 通知（如 `/notify/subscription-result`、`/notify/ranking`）。
  - 尚无提醒去重记录表、预警定时任务和对应的 Bot 通知端点。
- 现有限制：
  - 用户无法在失效前获知即将到期或保号进度落后。

## 方案设计

### 1. 用户可见行为

- 新增能力：
  - **到期预警私聊消息**：展示当前生效分组名称、到期时间（按 `CRON_TIMEZONE` 格式化）、剩余天数，并附带快捷按钮（如引导 `/buy` 续费或 `/redeem` 兑换码续期）。
  - **保号临检私聊消息**：展示当前分组保号规则（周期天数、最低观看分钟数；若 `group-checkin-retention.md` 已落地则同步展示签到门槛与当前进度）、当前已统计观看时长及统计截止时间、距离下次检查的提示。
- 哪些现有行为必须保持不变：
  - 未绑定 Telegram、账号已禁用（`isActive=false` 或人工限制）、仅持有永久权益、或已失效的权益不触发提醒。
  - 提醒发送失败不影响到期检查、保号 worker 主流程，也不回滚或修改任何用户权益状态。
- 前端约束：
  - 本方案新增的开关与提前天数配置复用 `SettingsView.vue` 既有动态配置项渲染；若涉及任何前端页面或控件改动，前端实现必须遵守 Ember 风格，设计与交互基线以 `docs/reference/web-design-guide.md` 为准，无偏离规范的特例。

### 2. 数据与模型

- 新增去重审计表 `telegram_reminder_logs`（须提供幂等 SQL migration，放入 `infrastructure/database/YYYYMMDD_NN_add_telegram_reminder_logs.sql`，GORM 模型显式指定 `gorm:"column:..."`）：
  - `id`（主键）
  - `user_id`（用户 ID）
  - `entitlement_id`（关联权益 ID，或分组标识）
  - `reminder_type`（`entitlement_expiring_soon` / `watch_retention_warning`）
  - `dedupe_key`（幂等去重键：到期提醒按 `entitlementId + 目标到期日期 + 档位天数`；保号提醒按 `entitlementId + 目标检查日期/周期键`）
  - `status`（`sent` / `failed` / `skipped`）
  - `sent_at`（发送时间）
  - `created_at`
  - 唯一约束：`UNIQUE (reminder_type, dedupe_key)`，防止多副本或重复触发导致的重复推送。
- 新增运行期配置项（写入 `services/api/internal/config/config.go`）：
  - `TELEGRAM_EXPIRY_REMINDER_ENABLED`（布尔，默认 `false`，避免升级后未经确认突然群发）
  - `TELEGRAM_EXPIRY_REMINDER_DAYS`（逗号分隔正整数，默认 `3,1`，表示到期前 3 天、1 天各提醒一次）
  - `TELEGRAM_RETENTION_REMINDER_ENABLED`（布尔，默认 `false`）
  - `TELEGRAM_RETENTION_REMINDER_LEAD_DAYS`（正整数，默认 `3`，表示距离首次/下次保号检查前 N 天触发检查与提醒）

### 3. 接口与边界

- 新增 Bot HTTP 端点（`X-Internal-Secret` 鉴权）：
  - `POST /notify/expiry-reminder`
    - 请求载荷：`{ telegramId, username, planGroupName, expiresAt, remainingDays, businessTimezone }`
    - 响应：`{ ok: true, sent: true }` 或 `{ ok: false, error: "..." }`
  - `POST /notify/retention-reminder`
    - 请求载荷：`{ telegramId, username, planGroupName, checkAt, periodDays, requiredWatchMinutes, watchedMinutes, watchMeasuredAt, requiredCheckinDays?, checkinDays?, businessTimezone }`
    - 响应：`{ ok: true, sent: true }` 或 `{ ok: false, error: "..." }`
- 定时任务入口：
  - 在 `services/api/internal/app/cron.go` 注册提醒扫描任务（按 `CRON_TIMEZONE` 每日固定时段执行，避开凌晨 0 点边界与保号正式扣减时段，例如业务时区上午时段），并支持管理员在后台/测试中按需触发。
- 与其他计划的边界：
  - 事件名固定为 `entitlement_expiring_soon` 与 `watch_retention_warning`，未来 `notification-mute-rules.md` 落地后，Bot 在上述两个端点发送前直接查个人静音规则即可无缝兼容。（静音规则计划已于 2026-12-09 取消并删除，事件名约定仍保留）
  - 若 `group-checkin-retention.md` 已落地，保号预警同时判断观看与签到任一已达标即跳过提醒；未落地前仅判断观看门槛。

### 4. 关键流程

1. 定时任务按 `CRON_TIMEZONE` 触发，先检查对应功能开关是否启用，关闭则直接退出并记简短日志。
2. 到期预警：查询当前生效、非永久、已绑定 `telegram_id` 且处于 `expiresAt` 命中提前天数窗口的用户权益；按 `dedupe_key` 过滤已发送记录。
3. 保号临检预警：筛选当前生效组开启保号、已绑定 `telegram_id` 且处于检查前 `LEAD_DAYS` 窗口的权益；复用既有保号统计逻辑核对是否已达标，已达标跳过，未达标且未发过同周期预警的进入推送。
4. API 通过 `BotNotifier` 逐条调用 Bot 提醒端点（做轻量速率控制，避免触碰 Telegram 限流），根据返回结果落库 `telegram_reminder_logs` 并记录批次汇总日志（扫描数、跳过数、成功数、失败数）。

### 5. 失败路径与边界条件

- 用户在预警后完成续费导致 `expiresAt` 后移：由于 `dedupe_key` 包含目标到期日期，新到期周期临近时仍会正常提醒，不会被旧周期去重键误挡。
- 用户封禁 Bot 或私聊不可达（Telegram 返回 403/400）：记录 `status=failed` 与脱敏错误类型，不中断同批次其他用户推送，不在单次任务内无限重试。
- Emby / Playback Reporting 临时异常导致观看时长未知：保号临检直接跳过该用户并记 warning 日志，严禁把未知当成 0 分钟发送误报警。
- 多实例部署：依赖数据库唯一约束与 advisory lock（沿用项目既有 PostgreSQL advisory lock 习惯）保证同一批次不并发重复发信。
- 时区一致性：所有自然日窗口与展示时间严格使用 `CRON_TIMEZONE`，禁止使用 UTC 或进程本地时区计算“提前 N 天”。

## 影响范围

涉及的子系统：

- API：`services/api/internal/models/`（新增模型）、`infrastructure/database/`（新增幂等 SQL migration）、`services/api/internal/services/`（提醒服务）、`services/api/internal/app/cron.go`、`services/api/internal/config/config.go`、`services/api/internal/integrations/notifier/notifier.go`。
- Web：`SettingsView.vue` 通过动态配置自动展示新增配置项，无需新建页面。
- Bot：`services/bot/app/server.py`、`services/bot/app/handlers/telegram_handler.py`、`services/bot/app/formatters/message_formatter.py` 及 `services/bot/tests/`。
- 配置/部署：新增 4 个可选运行期配置项，默认关闭，兼容存量部署。
- 文档：同步更新 `docs/system-architecture.md`、`docs/reference/bot-architecture-reference.md`、`docs/reference/configuration-reference.md`、`docs/reference/data-model-reference.md`。

## 验证方式

### 编译/测试

- `services/api`：`go test ./...`、`go vet ./...`、`go build ./...`
- `services/bot`：`python -m py_compile main.py`、`python -m pytest tests`

### 关键单测与手工验证

- 必须补测试覆盖：限时/永久权益过滤、跨日与 `CRON_TIMEZONE` 窗口边界、重复执行幂等不重发、续费后新周期重新触发、Emby 查询失败不误报、Bot 403 失败不阻断批次。
- 迁移验证：在本地 PostgreSQL 验证 SQL migration 可重复执行且字段/约束与 GORM 模型一致。

## 状态与推进清单

- 已完成项：
  - 新增幂等 SQL migration `infrastructure/database/20261202_01_add_telegram_reminder_logs.sql`、`TelegramReminderLog` 模型与 `VerifySchema` 注册。
  - 新增 5 项运行期配置开关/天数/调度参数（`TELEGRAM_EXPIRY_REMINDER_ENABLED`、`TELEGRAM_EXPIRY_REMINDER_DAYS`、`TELEGRAM_RETENTION_REMINDER_ENABLED`、`TELEGRAM_RETENTION_REMINDER_LEAD_DAYS`、`TELEGRAM_REMINDER_SCHEDULE`，默认关闭且默认调度 `30 19 * * *`）及校验规范化函数。
  - API 新增 `ProactiveReminderWorker`、`BotNotifier` 预警方法与 `cron.go` 可配置 `CRON_TIMEZONE` 定时任务，支持 advisory lock、自然日窗口、幂等去重与 Emby 失败跳过；补齐配置、迁移契约与 Worker 单元测试。
  - Bot 新增 `POST /notify/expiry-reminder`、`POST /notify/retention-reminder` 端点、私聊模板、快捷按钮与脱敏错误码归类，补齐 pytest 单元测试。
  - 已同步更新 `bot-architecture-reference.md`、`configuration-reference.md` 与 `data-model-reference.md`。
- 剩余项：无（已合入 `master`、完成目标 PostgreSQL 迁移记账并随 `v2.5.2` 发布）。
- 归档说明：数据表、配置项与内部通知端点已沉淀至 `docs/reference/data-model-reference.md`、`docs/reference/configuration-reference.md` 与 `docs/reference/bot-architecture-reference.md`，本文件仅保留历史追溯价值，已移入 `docs/archive/plan/bot-telegram/bot-proactive-reminders.md`。

## 落地后文档处理

落地后应同步处理：

- 更新 `docs/reference/bot-architecture-reference.md`（新增 `/notify/expiry-reminder`、`/notify/retention-reminder` 端点契约）。
- 更新 `docs/reference/configuration-reference.md` 与 `docs/reference/data-model-reference.md`。
- 满足归档条件后，将本文件移入 `docs/archive/plan/bot-telegram/bot-proactive-reminders.md` 并更新 `docs/plan/README.md`。
