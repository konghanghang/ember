# Ember 数据模型参考

> 本文档承接 Ember 当前系统的完整数据模型字典、字段语义和关系说明。
> 数据库 schema 的 SQL 真相仍以 `infrastructure/database/` 顶层 migration 为准；本文件用于协作、排查和接口语义理解。

## 1. 核心说明

- 表名、列名、索引名统一使用 `snake_case`
- Go / GORM 字段继续使用 `CamelCase`，通过显式 `gorm:"column:..."` 映射到数据库列
- API / 前端 JSON 字段继续使用 `camelCase`
- 线上长期以 `AUTO_MIGRATE=false` 运行，不依赖 GORM 自动迁移

## 2. 数据模型

### 2.1 User

**表名**: `users` | **文件**: `models/user.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID 主键 |
| Username | string(50) | username | 大小写不敏感唯一；SQL 层由 `uq_users_username_lower` 维护 |
| Role | string(10) | role | `admin` 为超级管理员，`user` 包含普通用户和运营管理员 |
| IsOperator | bool | is_operator | 非空，默认 false。`chk_users_operator_role` 只允许 `role=user` 被任命为运营 |
| ResourceAccessGranted | bool | resource_access_granted | 当前会员资源访问授权，独立于运营身份 |
| Password | string | password | bcrypt hash（JSON 隐藏） |
| Email | string(255) | email | 非空邮箱大小写不敏感唯一；SQL 层由 `uq_users_email_lower` 维护 |
| EmbyID | string(50) | embyId | Emby 用户 ID |
| EmbyDisabled | bool | embyDisabled | Emby 端 `Policy.IsDisabled` 同步缓存；只在有效 Policy 同步成功后更新 |
| EmbyAccessDisabled | bool | embyAccessDisabled | 管理员显式禁用 Emby 访问的业务意图；不影响 Ember Web 登录 |
| TelegramID | *int64 | telegramId | Telegram 绑定 ID（唯一，可空） |
| PlanGroup | *string | planGroup | 当前生效分组投影；由权益发放、管理员调整及定时到期任务计算，不能表示全部持有权益 |
| ExpiresAt | *time.Time | expiresAt | 当前生效项期限；nil 必须结合 resourceAccessGranted 判断，不能单独认定永久|
| IsActive | bool | isActive | 管理员手动开关 |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**方法**：
- `SetPassword(pwd)` / `CheckPassword(pwd)` — bcrypt
- `IsExpired()` — `ExpiresAt != nil && ExpiresAt < now`
- `IsAdmin()` — `Role == "admin"`

**设计要点**：
- `IsActive` 是 Ember Web 登录账号开关，不参与 Emby `Policy.IsDisabled` 计算
- 会员的 `IsAccessExpired()` 取 `!ResourceAccessGranted`，Emby `Policy.IsDisabled` 取 `!ResourceAccessGranted || EmbyAccessDisabled`
- `EmbyDisabled` 是同步缓存，不是业务意图字段
- `User.Permissions` 是服务端计算的权限点列表，GORM 忽略该字段，空列表在 JSON 中省略。`planGroupName`、`effectivePlanGroup` 等展示字段由查询 DTO 提供。
- `Username` / `Email` 的唯一性以 `infrastructure/database/` SQL 为准；GORM tag 不表达 `lower(...)` 函数唯一索引，避免误导 AutoMigrate 语义

### 2.1.1 AdminOperationLog

[`admin_operation_logs` 表与运营身份迁移](../../infrastructure/database/20261226_01_operator_permissions.sql)无需回填历史审计。[审计模型](../../services/api/internal/models/admin_operation_log.go)按 `created_at DESC, id DESC` 分页，`id` 为自增主键。

- `operator_id / operator_name / operator_role` 保存操作者快照，`source` 区分 `web / bot / api_key`。通过 API Key 执行的操作不归到个人账号。
- `action` 记录动作，`target_type / target_id / target_name` 标识目标。`before_data / after_data` 保存脱敏的 JSONB 变更摘要，可为空。
- [`issue_details`](../../infrastructure/database/20261226_04_redemption_issue_audit.sql) 为可空 JSONB，保存发码参数和整批内部 ID。禁止写入兑换码明文与备注，历史记录无需回填。字段见[权限与审计规范](role-permissions-and-audit.md)。
- `reason / error_message / trace_id` 用于追溯。`result` 为 `success / failed / denied / accepted`，受理异步任务后仍需另查执行结果。
- [`point_details`](../../infrastructure/database/20261226_06_resource_points.sql) 保存投稿发分或人工调账的积分变动快照，账务明细见[积分余额与流水](#224-积分余额与流水)。

记录管理写操作与越权拒绝，正常查询、个人自助和定时任务不记入此表。运营任免、兑换码签发、投稿发分和人工调账与成功审计在同一事务提交，其他操作写审计失败时记录错误日志。详见[运营管理员与操作审计](../system-architecture.md#运营管理员与操作审计)。

### 2.2 RedemptionCode

**表名**: `redemption_codes` | **文件**: `models/redemption_code.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| Code | string(20) | code | 唯一，16 字符 hex |
| MaxUses | int | maxUses | 最大使用次数（默认 1）|
| UsedCount | int | usedCount | 已使用次数（默认 0）|
| ExpiresAt | *time.Time | expiresAt | 码本身的过期时间 |
| ValidityType | string(20) | validity_type | 权益类型：duration / permanent，历史数据默认 duration |
| DefaultDays | int | defaultDays | 限时权益天数须大于 0，永久须为 0；管理表单默认 30 天 |
| RegistrationPlanGroup | string(50) | registrationPlanGroup | 兑换目标权益分组 key（注册及续期均使用；保留旧字段名以兼容调用方） |
| Notes | string(500) | notes | 备注（可选，用于记录用途或来源） |
| CreatedAt | time.Time | createdAt | 自动 |

**方法**：`IsValid()` — `UsedCount < MaxUses && (ExpiresAt == nil || ExpiresAt > now)`

**双重角色**：
- `registration_mode = "invite"` 时：注册门控（必须提供码才能注册）
- 新老用户统一按码向 `registrationPlanGroup` 发放限时或永久权益；码本身的截止时间不决定权益期限。永久已拥有、重复兑换等限制仍由现有权益及兑换规则判断。

### 2.3 Redemption（兑换历史）

**表名**: `redemptions` | **文件**: `models/redemption.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| UserID | string(25) | userId | 用户 ID（有索引）|
| Code | string(20) | code | 使用的兑换码 |
| ValidityType | string(20) | validity_type | 兑换时的权益类型快照，不随码编辑变化 |
| Days | int | days | 兑换天数；永久为 0 |
| CreatedAt | time.Time | createdAt | 自动 |

### 2.4 Setting（系统配置）

**表名**: `settings` | **文件**: `models/setting.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| Key | string(100) | key | 主键 |
| Value | text | value | 值或密文 |
| IsEncrypted | bool | isEncrypted | 是否为加密存储 |
| UpdatedByUserID | *string(25) | updatedByUserId | 最后修改人（可空） |
| UpdatedAt | time.Time | updatedAt | 自动 |

**设计要点**：
- `settings` 已扩展为设置中心的运行期存储层
- 配置解析优先级固定为：数据库覆盖值 > 环境变量 > 代码默认值
- 敏感配置可加密落库，不通过 API 明文回显
- 配置定义显式声明“空值语义”：关闭功能 / 回退到上游配置 / 跟随外部服务默认行为，不再靠模糊文案猜
- 只读部署边界项同时声明“只读原因”和“缺失影响”，前端直接展示，不再让管理员自己猜为什么不能改

**当前已托管或接入统一解析的配置项**：
- 业务配置：`registration_mode`、`default_trial_days`、`notify_group_link`、`telegram_welcome_message_template`、`email_verification`、`registration_allowed_email_domains`、`stripe_allowed_payment_methods`
- 媒体集成：`EMBY_URL`、`EMBY_API_KEY`、`NEXT_PUBLIC_EMBY_URL`（历史键名，数据库配置项）、`TMDB_API_KEY`、`MOVIEPILOT_URL`、`MOVIEPILOT_API_KEY`
- 邮件服务：`SMTP_HOST`、`SMTP_PORT`、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_FROM`、`EMAIL_CODE_EXPIRY_MINUTES`、`EMAIL_CODE_DAILY_LIMIT`、`EMAIL_CODE_IP_DAILY_LIMIT`
- 通知：`BOT_NOTIFY_URL`、`TELEGRAM_ADMIN_CHAT_ID`、`telegram_approval_admin_ids`、`TELEGRAM_GROUP_CHAT_ID`
- 只读展示：`DATABASE_URL`、`JWT_SECRET`、`INTERNAL_API_SECRET`、`ADMIN_USERNAME`、`ADMIN_PASSWORD`、`TELEGRAM_BOT_TOKEN`、`TELEGRAM_WEBHOOK_SECRET`、`WEBHOOK_URL`、`PORT` 等

### 2.5 Subscription（订阅求片）

**表名**: `subscriptions` | **文件**: `models/subscription.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| UserID | string(25) | userId | 用户 ID |
| Type | MediaType | type | `"MOVIE"` 或 `"TV"` |
| Name | string(255) | name | 媒体名称 |
| TmdbID | string | tmdbId | TMDB ID |
| Season | int | season | 季号，`0` 表示整剧 |
| PosterPath | *string(500) | posterPath | 海报 URL |
| Status | SubscriptionStatus | status | `PENDING`/`APPROVED`/`REJECTED`/`INGESTED` |
| Note | *string | note | 用户备注 |
| RetryFromID | *string(25) | retryFromId | 拒绝后重新发起时指向上一条 `REJECTED` 订阅，可空 |
| MpError | *string(500) | mpError | MoviePilot 同步错误 |
| RejectReason | *string | rejectReason | 管理员拒绝原因 |
| ReviewSource | *SubscriptionReviewSource | reviewSource | 审核通过来源：`MANUAL` / `AUTO_QUOTA`；待审核或已拒绝时为空 |
| ReviewedAt | *time.Time | reviewedAt | 审核时间（通过/拒绝） |
| IngestedAt | *time.Time | ingestedAt | 真实入库时间（由 Emby webhook 或管理员校验命中后收口写入） |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**状态流转**：
- 用户提交前必须满足：`embyId` 非空且 `embyDisabled=false`
- 用户创建后默认进入 `PENDING`；若命中所属 `PlanGroup.subscriptionAutoApproveDailyLimit` 的当日额度，则可直接进入 `APPROVED`
- 管理员审核通过后转 `APPROVED`，并记录 `reviewedAt`
- 管理员拒绝后转 `REJECTED`，必须写入 `rejectReason` 与 `reviewedAt`
- 用户可基于自己的 `REJECTED` 记录重新发起一条新的 `PENDING` 订阅，新记录写入 `retryFromId`，原拒绝记录保持历史不改写
- Emby 真实入库事件命中已通过订阅后转 `INGESTED`，并写入 `ingestedAt`
- 对历史漏回写记录，管理员可主动触发 Emby 校验；只有命中真实资源时，`APPROVED` 才能收口为 `INGESTED`

**审核来源语义**：
- `MANUAL`：管理员显式审批通过
- `AUTO_QUOTA`：系统按套餐分组的每日自动通过额度直接批准
- `REJECTED` / `PENDING` 记录不保留通过来源

**唯一约束**：
- `subscriptions` 不再使用全局唯一索引 `uk_subscription_media`
- 活跃状态唯一索引 `uq_subscriptions_active_media` 只约束 `status IN ('PENDING','APPROVED','INGESTED')` 的 `(type, tmdbId, season)`
- `REJECTED` 历史记录不占用唯一位，允许同一作品在被拒绝后重新提交，但任意时刻同一作品仍只能存在一条活跃订阅

### 2.6 SubscriptionAdminNotification（订阅管理员通知）

**表名**: `subscription_admin_notifications` | **文件**: `models/subscription_admin_notification.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| SubscriptionID | string(25) | subscriptionId | 关联订阅 ID |
| AdminTelegramID | int64 | adminTelegramId | 接收审批消息的 Telegram user_id |
| ChatID | int64 | chatId | Telegram 消息所在 chat ID |
| MessageID | *int64 | messageId | Telegram 消息 ID；发送失败时可为空 |
| HasPhoto | bool | hasPhoto | 原消息是否为 photo caption，用于选择编辑 caption 还是 text |
| DeliveryStatus | string(20) | deliveryStatus | `sent`/`send_failed`/`edit_failed`/`deleted` |
| FailureReason | *string(500) | failureReason | 最近一次发送或编辑失败摘要 |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**设计要点**：
- 一条订阅可对应多条管理员 Telegram 审批消息。
- Bot 发送订阅审批私聊后把每条消息引用返回 API，API 写入本表。
- Web 后台或 Telegram 任一端审批成功后，API 按 `subscriptionId` 查询本表并调用 Bot 批量编辑消息为最终状态。
- 编辑失败只更新 `deliveryStatus`，不回滚 `subscriptions` 的审批状态。

### 2.7 EmailVerification（邮箱验证码）

**表名**: `email_verifications` | **文件**: `models/email_verification.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| Email | string(255) | email | 索引 |
| Code | string(6) | code | 6 位验证码（JSON 隐藏）|
| Type | string(20) | type | 验证码类型：`register`/`reset`/`change_email`（索引）|
| IP | string(45) | ip | 请求 IP（索引，JSON 隐藏）|
| ExpiresAt | time.Time | expiresAt | 过期时间 |
| FailedAttempts | int | failed_attempts | 累计输错次数，默认 0；达到 5 次该验证码作废（JSON 隐藏）。迁移 `20261203_01_email_verification_failed_attempts.sql` |
| CreatedAt | time.Time | createdAt | 自动 |

### 2.8 Plan（付费方案）

**表名**: `plans` | **文件**: `models/plan.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| Name | string(100) | name | 方案名称 |
| Description | string(500) | description | 描述 |
| Days | int | days | 天数 |
| Price | int64 | price | 价格（分）|
| Currency | string(3) | currency | 币种（当前支持 `"usd"` / `"hkd"` / `"cny"`）|
| PlanGroup | string(50) | planGroup | 旧单组摘要；实际交付使用 benefits，不据此筛选购买资格|
| IsActive | bool | isActive | 是否启用（默认 true，DELETE 接口仅置为 false 作为软删除）|
| SortOrder | int | sortOrder | 排序（默认 0）|
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**设计要点**：
- `Plan` 只承载 `plans` 表真实列；`planGroupName` 这类 join 后的展示字段由 `services/payment` 查询 DTO 承载，避免普通 `First/Find` 误查不存在列

### 2.8.1 PlanGroup

**表名**: `plan_groups` | **文件**: `models/plan_group.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| Key | string(50) | key | 分组稳定标识，主键 |
| Name | string(100) | name | 分组展示名称 |
| Description | string(500) | description | 分组说明 |
| IsDefault | bool | isDefault | 是否默认分组（全局唯一） |
| SortOrder | int | sortOrder | 排序 |
| SubscriptionAutoApproveDailyLimit | int | subscriptionAutoApproveDailyLimit | 每个用户每天可自动通过的订阅数；`0` 表示全部走人工审核 |
| P115SeatHostEnabled | bool | p115_seat_host_enabled | [分组车主资格](../../infrastructure/database/20261226_03_plan_group_p115_seat_host.sql)，非空，默认 false。仅控制车主共享，独立于播放模式、转存额度及乘客资格 |
| P115PlaybackMode | enum | p115PlaybackMode | `personal` / `system`；历史和新建分组默认 `personal` |
| P115PlaybackAccountID | *string | p115PlaybackAccountId | `system` 分组绑定的管理员 playback 账号（外键 `p115_accounts.id`，`ON DELETE RESTRICT`）；`personal` 必须为空，`system` 为空表示未绑定、播放回退 Emby |
| P115TransferHourlyLimit | int | p115TransferHourlyLimit | 每用户滚动小时成功转存额度，`1..100`，默认 `5` |
| P115TransferDailyLimit | int | p115TransferDailyLimit | 每用户 `CRON_TIMEZONE` 自然日成功转存额度，`1..1000`，默认 `10` |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

### 2.8.2 PlanGroupMediaLibrary

**表名**: `plan_group_media_libraries` | **文件**: `models/media_library_policy.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID 主键 |
| PlanGroupKey | string(50) | planGroupKey | 对应 `plan_groups.key`，服务层维护逻辑关联 |
| LibraryID | string(100) | libraryId | Emby 媒体库 ID |
| LibraryName | string(255) | libraryName | 媒体库名称快照；展示时可被 Emby 最新名称覆盖 |
| LibraryType | string(50) | libraryType | Emby 媒体库类型快照 |
| SortOrder | int | sortOrder | 模板内排序 |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**约束**：
- `uq_plan_group_media_libraries_group_library` 保证 `(plan_group_key, library_id)` 唯一
- 不创建数据库外键；删除分组时由服务层在同一事务清理从属记录
- Emby 系统生成的 `boxsets` 合集入口不属于管理员主动配置的媒体库；服务层读取和同步时会过滤该类型

### 2.8.3 PlanGroupEmbyPolicyTemplate

**表名**: `plan_group_emby_policy_templates` | **文件**: `models/media_library_policy.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| PlanGroupKey | string(50) | planGroupKey | 主键，对应 `plan_groups.key` |
| SimultaneousStreamLimit | int | simultaneousStreamLimit | 同时播放限制；写 Emby 时兼容 `SimultaneousStreamLimit` / `MaxActiveSessions` |
| EnableContentDownloading | bool | enableContentDownloading | 是否允许下载 |
| EnableLiveTvAccess | bool | enableLiveTvAccess | 是否允许 Live TV |
| EnableSyncTranscoding | bool | enableSyncTranscoding | 是否允许同步转码 |
| EnableAudioPlaybackTranscoding | bool | enableAudioPlaybackTranscoding | 是否允许音频转码 |
| EnableVideoPlaybackTranscoding | bool | enableVideoPlaybackTranscoding | 是否允许视频转码 |
| EnablePlaybackRemuxing | bool | enablePlaybackRemuxing | 是否允许 remux |
| EnableRemoteAccess | bool | enableRemoteAccess | 是否允许远程访问 |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**设计要点**：
- 每个 `planGroup` 必须有且只有一条模板
- 系统强制 `IsAdministrator=false`、`EnableContentDeletion=false`，不进入模板配置
- 新建分组时服务层同步创建默认权益模板

### 2.8.4 UserMediaLibraryPreference

**表名**: `user_media_library_preferences` | **文件**: `models/media_library_policy.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID 主键 |
| UserID | string(25) | userId | 用户 ID |
| LibraryID | string(100) | libraryId | Emby 媒体库 ID |
| Enabled | bool | enabled | 用户是否启用该库 |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**设计要点**：
- 不含个人兑换的会员沿用原模板偏好规则。当前可选范围为套餐模板和有效个人授权的并集。同一库仅展示一次，`inGroupTemplate` 表示是否属于套餐模板。
- 保留用户显式关闭的选择，新增的有效兑换库缺少偏好时默认开启。套餐模板为空也要计算有效个人授权。关闭全部库会写入全 false 快照。
- 反向导入套餐模板时隔离个人授权，详见[隐藏库配置与授权](#225-隐藏库配置与授权)。

### 2.8.5 EmbyPolicySyncBatch / EmbyPolicySyncTask

**表名**: `emby_policy_sync_batches`、`emby_policy_sync_tasks` | **文件**: `models/media_library_policy.go`

`emby_policy_sync_batches` 记录一次分组模板变更的同步批次，包含 `planGroupKey`、`reason`、`status`、总数 / 待处理 / 处理中 / 成功 / 失败计数、创建人和完成时间。

`emby_policy_sync_tasks` 记录单个用户的同步任务，包含 `batchId`、`userId`、`embyId`、`planGroupKey`、`reason`、`status`、`attempts`、`lastError`、`nextRetryAt`。

**约束**：
- `uq_emby_policy_sync_tasks_user_active` 是 partial unique index：`UNIQUE (user_id) WHERE status IN ('pending', 'processing')`
- 现有 worker 领取 pending 任务并回收超时 processing；单用户 failed 供后台手动重试。完整 Policy 执行通过用户级 advisory lock 串行并在获锁后重读当前权益，继续使用本表原有字段，不新增同步 revision。worker 取消时用独立短窗口记录失败，未收尾的 processing 仍走既有回收逻辑

### 2.9 Payment（支付记录）

**表名**: `payments` | **文件**: `models/payment.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| UserID | string(25) | userId | 用户 ID（索引）|
| PlanID | string(25) | planId | 方案 ID（索引）|
| StripeSessionID | string | stripeSessionId | Stripe 会话（唯一）|
| StripePaymentIntentID | string | stripePaymentIntentId | Stripe 支付意向 |
| CheckoutURL | string | checkoutUrl | 待支付订单复用的 Stripe Checkout 链接 |
| Amount | int64 | amount | 金额（分）|
| Currency | string | currency | 支付币种快照 |
| Days | int | days | 购买天数 |
| Status | PaymentStatus | status | `pending`/`completed`/`expired`/`failed`/`paid_review`/`resolved` |
| ExpiresAt | *time.Time | expiresAt | 本地待支付订单过期时间（默认 30 分钟） |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

### 2.10 PlaybackRankingBatch / PlaybackRanking（播放排行快照）

**批次表**: `playback_ranking_batches` | **文件**: `models/playback_ranking_batch.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(32) | id | 新批次为 26 位 ULID；旧空批次 ID 回填为 `legacy_` 加原锚点行 ID |
| Period | RankingPeriod | period | `daily` / `weekly` |
| PeriodStart | time.Time | period_start | 统计周期开始 |
| PeriodEnd | time.Time | period_end | 原始查询结束边界；与 Period / PeriodStart 构成周期唯一键 |
| SnapshotAt | time.Time | snapshot_at | 实际生成时间 |
| TotalDuration | *int64 | total_duration | 当前新批次为所选范围电影 / 剧集总时长，含不足 60 秒与未入 Top 10 的有效条目；旧值不重算，迁移前未知值保留 NULL |
| CreatedAt | time.Time | created_at | 创建时间 |

批次与全部明细在一个事务中提交；空榜也保留批次。历史回填只保存已有信息，不能据残存 Top 条目推算完整总量。

**表名**: `playback_rankings` | **文件**: `models/playback_ranking.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| BatchID | string(32) | batch_id | 引用批次 ID；外键删除级联，不再允许省略批次身份 |
| Period | RankingPeriod | period | `"daily"` 或 `"weekly"` |
| Category | RankingCategory | category | `"media_movie"` 或 `"media_episode"` |
| Rank | int | rank | 排名 |
| ItemKey | string(128) | item_key | 条目身份（电影 `ItemId`；剧集回查得到的 `SeriesId`） |
| ItemSourceType | string(32) | item_source_type | 条目来源（如 `movie_item` / `series` / `episode_item`） |
| ItemName | string(500) | item_name | 媒体名称 |
| PlayCount | int | play_count | 播放次数 |
| Duration | int64 | duration | 总时长（秒）|
| SnapshotAt | time.Time | snapshot_at | 快照时间；新记录与批次一致 |
| PeriodStart | time.Time | period_start | 周期开始；新记录与批次一致 |
| PeriodEnd | time.Time | period_end | 周期结束；新记录与批次一致 |
| CreatedAt | time.Time | created_at | 自动 |

明细唯一键为 `batch_id / category / rank`，允许同一期保存完整电影榜和剧集榜；原错误的明细周期唯一索引已由前向 migration 删除。整期查询以批次元数据为准，不用第一条明细判定是否有快照。

### 2.11 ClientBlacklist（客户端黑名单）

**表名**: `client_blacklists` | **文件**: `models/client_blacklist.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| ClientName | string(100) | clientName | 客户端名称 |
| NormalizedClientName | string(100) | normalizedClientName | 归一化名称（唯一索引） |
| Reason | string(255) | reason | 黑名单原因 |
| CreatedAt | time.Time | createdAt | 自动 |

### 2.12 DeviceAction（设备操作日志）

**表名**: `device_actions` | **文件**: `models/device_action.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| DeviceID | string(100) | deviceId | 设备 ID（索引） |
| UserID | string(25) | userId | 用户 ID（索引） |
| OperatorID | *string(25) | operatorId | 操作者用户 ID（可空，用于后台审计） |
| ClientName | string(100) | clientName | 客户端名 |
| Action | string(50) | action | 操作类型（blacklist/unblacklist/logout） |
| Note | string(255) | note | 备注 |
| CreatedAt | time.Time | createdAt | 自动 |

### 2.13 TelegramBindCode（Telegram 绑定验证码）

**表名**: `telegram_bind_codes` | **文件**: `models/telegram_bind_code.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| UserID | string(25) | userId | 用户 ID（索引） |
| Code | string(6) | code | 6 位绑定验证码 |
| ExpiresAt | time.Time | expiresAt | 过期时间（默认 5 分钟） |
| CreatedAt | time.Time | createdAt | 自动 |

### 2.13.1 TelegramReminderLog（Telegram 主动预警去重审计）

**表名**: `telegram_reminder_logs` | **文件**: `models/telegram_reminder_log.go` | **迁移**: `infrastructure/database/20261202_01_add_telegram_reminder_logs.sql`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(64) | id | 主键 |
| UserID | string(25) | user_id | 用户 ID（外键级联删除，联合时间索引） |
| EntitlementID | string(120) | entitlement_id | 关联权益标识（`<userId>:<planGroup>`） |
| ReminderType | string(50) | reminder_type | `entitlement_expiring_soon` / `watch_retention_warning` |
| DedupeKey | string(200) | dedupe_key | 幂等去重键（与 `reminder_type` 组成唯一索引 `uq_telegram_reminder_logs_type_dedupe`）；只有 `sent` 记录阻止再次发送，`failed` 记录在下一轮重试并被新结果覆盖 |
| Status | string(20) | status | `sent` / `failed` / `skipped` |
| ErrorCode | *string(80) | error_code | 脱敏错误码（可选） |
| SentAt | *time.Time | sent_at | 成功发送时间（可选） |
| CreatedAt | time.Time | created_at | 创建时间 |

### 2.14 TVCalendar（追剧日历）

**表名**: `tv_calendar_sources` | **文件**: `models/tv_calendar.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| TmdbID | string(50) | tmdbId | TMDB 剧集 ID（唯一） |
| SeriesID | string(50) | seriesId | Emby SeriesId |
| ShowName | string(255) | showName | 剧名 |
| PosterURL | string(500) | posterUrl | 海报地址 |
| Overview | text | overview | 剧集简介 |
| EmbyStatus | string(20) | embyStatus | Emby 识别状态，当前主要使用 `continuing` |
| LastEpisodeIngestedAt | *time.Time | lastEpisodeIngestedAt | 最近一次新剧集入库时间（用于轻量同步活跃剧） |
| LastSyncedAt | *time.Time | lastSyncedAt | 最近周历同步时间 |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**表名**: `tv_calendar_items` | **文件**: `models/tv_calendar.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| TmdbID | string(50) | tmdbId | TMDB 剧集 ID（联合唯一索引） |
| SeriesID | string(50) | seriesId | Emby SeriesId（可空） |
| Season | int | season | 季号（联合唯一索引） |
| Episode | int | episode | 集号（联合唯一索引） |
| AirDate | time.Time | airDate | 播出日期（UTC 00:00:00） |
| EpisodeName | string(255) | episodeName | 集标题 |
| Overview | text | overview | 单集简介 |
| Status | string(20) | status | `ready/missing/upcoming/today` |
| EmbyItemID | string(50) | embyItemId | Emby 集条目 ID（可空） |
| LastChecked | time.Time | lastChecked | 最近同步时间 |
| CreatedAt | time.Time | createdAt | 自动 |
| UpdatedAt | time.Time | updatedAt | 自动 |

**表名**: `tv_calendar_subscriptions` | **文件**: `models/tv_calendar.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| UserID | string(25) | userId | 用户 ID（联合唯一索引） |
| TmdbID | string(50) | tmdbId | TMDB 剧集 ID（联合唯一索引） |
| ShowName | string(255) | showName | 剧名 |
| PosterURL | string(500) | posterUrl | 海报地址 |
| CreatedAt | time.Time | createdAt | 自动 |

**表名**: `tmdb_cache` | **文件**: `models/tv_calendar.go`

| 字段 | 类型 | 列名 | 说明 |
|------|------|------|------|
| ID | string(25) | id | CUID |
| CacheKey | string(255) | cacheKey | 缓存键（唯一） |
| CacheValue | text | cacheValue | TMDB JSON 响应 |
| ExpiresAt | time.Time | expiresAt | 过期时间 |
| CreatedAt | time.Time | createdAt | 自动 |

### 2.15 数据关系

```
User (1) ──→ (N) Redemption     （兑换历史）
User (1) ──→ (N) Subscription   （求片记录）
Subscription (1) ──→ (N) SubscriptionAdminNotification（Telegram 管理员审批消息）
User (1) ──→ (N) Payment        （支付记录）
User (1) ──→ (N) TelegramBindCode（临时绑定验证码）
User (1) ──→ (1) Emby User      （外部 Emby 账号，通过 EmbyID 关联）
User (1) ──→ (N) EmbyAccessToken（Emby 登录摘要映射；用户删除后保留已撤销审计）

Plan (1) ──→ (N) Payment        （方案关联）
PlanGroup (1) ──→ (N) RedemptionCode（注册套餐分组引用）
RedemptionCode ──→ Redemption   （码被使用时生成记录）
Setting                         （全局 KV 配置，无外键）
User (1) ──→ (0..1) P115Account（当前非 revoked 的个人 playback；owner 外键 ON DELETE RESTRICT）
P115Account                     （管理员全局 source/playback 的 owner 为空；revoked tombstone 也清空 owner）
PlanGroup (N) ──→ (0..1) P115Account（`system` 分组绑定的管理员 playback；一个账号可被多个分组绑定）
EmailVerification               （独立验证码，无外键）
PlaybackRankingBatch (1) ──→ (N) PlaybackRanking（空榜为 0 条明细，批次外键 ON DELETE CASCADE）
ClientBlacklist ──→ DeviceAction（按 clientName 审计）
User (1) ──→ (N) TVCalendarSubscription（用户追剧订阅）
TVCalendarSource (1) ──→ (N) TVCalendarItem（按 tmdbId 关联）
TVCalendarSubscription (N) ──→ (1) TVCalendarSource（按 tmdbId 关联）
TMDBCache（独立缓存表）

FailedEmbyAsyncOp               （Emby 写操作补偿队列，cron 重试，无外键）
StripeWebhookEvent              （Stripe webhook event.id 去重表，无外键）
MediaGap                        （按 TMDB 剧集 ID、季号和集号唯一的缺集工单）
MediaGapScan                    （缺集扫描持久化记录，advisory lock 配套，无外键）
```

### 2.16 FailedEmbyAsyncOp（Emby 写操作补偿队列）

| 字段 | 类型 | 列名 | 备注 |
|---|---|---|---|
| ID | string | id | cuid |
| Origin | enum | origin | `payment_unban` / `redemption_unban` / `register_cleanup` |
| OriginRefID | string | originRefId | 业务侧引用 ID（paymentId / redemptionId / embyUserId） |
| EmbyUserID | string | embyUserId | 待操作的 Emby 账号 |
| Action | enum | action | `unban` / `delete` |
| Payload | *string | payload | 可选 JSON 文本（保留扩展字段，本批未使用） |
| Retries | int | retries | 已重试次数 |
| NextAttemptAt | time.Time | nextAttemptAt | 下次重试时间，cron 按 `<= now()` 拉取 |
| LastError | *string | lastError | 最近一次失败的脱敏错误（最多 500 字符） |

**契约**：
- 业务侧（`payment.fulfillPayment` / `redemption.RedeemCode` / `auth.register`）在事务外异步调 Emby 失败时，通过 `services/account/EmbyCompensation.EnsureUnbanned` / `EnsureDeleted` 入队
- cron `emby-async-compensation @every 10m` 每轮拉取上限 50 条，按 `(origin, action)` 路由到 emby service；成功删除该行
- 失败按指数退避 30s/2m/10m/1h/6h/24h，retries > 6 时仍保留行并写 ERROR 日志告警，需运维介入

### 2.17 StripeWebhookEvent（Stripe webhook 去重表）

| 字段 | 类型 | 列名 | 备注 |
|---|---|---|---|
| EventID | string | eventId | Stripe `event.id`（`evt_xxx`），主键 |
| EventType | string | eventType | Stripe `event.type` |
| Livemode | bool | livemode | Stripe `event.livemode` |
| ReceivedAt | time.Time | receivedAt | 首次收到时间 |
| ProcessedAt | *time.Time | processedAt | 业务分发完成时间 |
| Status | enum | status | `received` / `processed` / `skipped` / `failed` |
| Error | *string | errorMessage | 业务分发失败时的脱敏错误 |

**契约**：
- `HandleWebhook` 在签名验证后、业务分发前 `INSERT ... ON CONFLICT (eventId) DO NOTHING`；`RowsAffected=0` 表示重复事件，直接 200 不再分发
- 业务分发完成后单事务回写 `processedAt / status / errorMessage`
- 处理 `checkout.session.completed` / `async_payment_succeeded` / `async_payment_failed` / `checkout.session.expired` 标记为 `processed`，其余事件类型标记 `skipped`

### 2.18 MediaGapScan（缺集扫描持久化记录）

| 字段 | 类型 | 列名 | 备注 |
|---|---|---|---|
| ID | string | id | cuid |
| Status | enum | status | `running` / `success` / `failed` |
| NodeID | string | nodeId | 承担本次扫描的节点（`hostname/pid`） |
| StartedAt | time.Time | startedAt | 扫描开始时间 |
| FinishedAt | *time.Time | finishedAt | 扫描结束时间 |
| ErrorMessage | *string | errorMessage | 失败时的脱敏错误（最多 500 字符） |

**契约**：
- 扫描入口 `mediaGapScanManager.Start` 先尝试 `pg_try_advisory_lock(scanLockKey)`；锁被占返回 `ErrMediaGapScanInProgress` → handler 映射 409
- 拿到锁后写一条 `running` 记录，正常结束、取消或 panic 都在 `defer` 中以独立上下文写终态并释放 advisory lock；解锁失败销毁物理连接。
- 单季元数据失败使该剧扫描失败；部分失败的 API 状态为 `partial`，数据库仍写 `failed` 并保存失败摘要；全部剧集失败不能记为 `success`。失败对象清单仅属于当前进程最近任务响应，不新增持久化字段。
- advisory lock 绑定在持有连接的 PG session 上：进程 crash 时 PG 端会回收锁；`running` 记录留到 cron 清理时仍保留以便排查孤儿
- cron `media-gap-scans-cleanup @weekly` 删除 7 天之前的 `success / failed` 记录

### 2.18.1 MediaGap（缺集工单）

`media_gaps` 对应 `models/media_gap.go`。`uk_media_gap_episode` 约束 `(tmdb_id, season, episode)` 唯一。重新关联 Emby 剧集时沿用原工单。分类和处理状态分别保存，已入库和已忽略工单不计入待补。

| JSON 字段 | 数据库列 | 语义 |
|---|---|---|
| `category` | `category` | 中间 `MIDDLE`、末尾 `TAIL`、疑似合集 `COMPILATION`、疑似编号异常 `NUMBERING`、待复核 `REVIEW`。空值归入未分类 `UNKNOWN` |
| `categoryReason` | `category_reason` | 分类依据 |
| `inventoryCount` | `inventory_count` | 本季库存覆盖的不同集号数量，多集文件按覆盖集号计 |
| `maxEpisode` | `max_episode` | 本季已收录的最大集号 |
| `airedThrough` | `aired_through` | 已知已播最大集号，不能按库存和工单数相加推断 |
| `runtimeMinutes` | `runtime_minutes` | 判断合集时参考的视频时长（分钟） |
| `reviewDecision` | `review_decision` | 空值表示无人工决定，`CONFIRM` 确认疑似分类，`RESTORE` 恢复待补 |
| 不对外返回 | `review_evidence` | 用于匹配人工决定的异常证据，记录合集时长或编号冲突的单集 ID 与位置 |
| 不对外返回 | `aired_count` | 本季已播集数，用于判断合集。集号不连续时与 `aired_through` 不同 |
| 不对外返回 | `episode_tmdb_id` | TMDB 单集 ID，用于核对编号冲突。与整剧的 `tmdb_id` 区分 |

`ACTIONABLE` 是查询条件，不写入分类列。迁移不推断历史工单分类，首次成功复核前未分类工单仍可见。数字字段默认值为 0，缺少已播进度或时长证据时页面不展示对应数值。

### 2.19 BotRuntimeLock（Bot polling 单实例租约锁）

**表名**: `bot_runtime_locks` | **文件**: `models/bot_runtime_lock.go`

| 字段 | 类型 | 列名 | 说明 |
|---|---|---|---|
| Name | string | name | 锁名主键，当前固定为 `telegram_polling` |
| OwnerID | string | ownerId | 持锁 Bot 实例标识（hostname + pid + uuid） |
| ExpiresAt | time.Time | expiresAt | 租约到期时间；续租失败或实例 crash 后允许其他实例接管 |
| CreatedAt | time.Time | createdAt | 创建时间 |
| UpdatedAt | time.Time | updatedAt | 最近续租时间 |

### 2.20 P115Account（管理员全局账号与用户个人 playback）

**表名**: `p115_accounts` | **文件**: `models/p115_account.go`

| 字段 | 类型 | 列名 | 说明 |
|---|---|---|---|
| ID | string(25) | id | CUID 主键 |
| Role | enum | role | `source` / `playback` |
| Alias | string(100) | alias | 管理员账号为可识别别名；个人账号使用后端固定值 |
| AuthMode | enum | authMode | 当前固定 `legacy_cookie` |
| OwnerUserID | *string(25) | ownerUserId | 个人 playback 的 Ember 用户；管理员账号与 revoked tombstone 为空，外键 `ON DELETE RESTRICT` |
| ProviderUserID | *string(64) | providerUserId | 验证后写入的 115 用户标识，可空 |
| ConfigVersion | int64 | configVersion | 配置和凭证版本，默认 1，控制面修改递增，健康回写不递增，摘要用于创建目录时校验 |
| EnableRequested | bool | enableRequested | `enable_requested` 记录启用意愿，实际启用另看 `enabled` |
| CookieCiphertext | *text | cookie_ciphertext | `CONFIG_ENCRYPTION_KEY` 加密密文；仅 revoked 可空，JSON 永不序列化 |
| AppType | *string(32) | appType | Cookie `UID.ssoent` 派生的客户端类型；个人未知编码固定 `unknown`，revoked 清空 |
| UserAgent | *string(512) | userAgent | Provider 请求 User-Agent；个人固定 `Mozilla/5.0`，管理员保留显式值，revoked 清空 |
| EmbyPathPrefix | *string(4096) | embyPathPrefix | source 账号对应的 Emby 绝对挂载前缀；playback 必须为空 |
| SourceRootID | *string(64) | sourceRootId | source 账号的 115 根目录 ID；playback 必须为空 |
| TargetParentID | *string(64) | targetParentId | playback 目标目录运行时真相；source/revoked 必须为空 |
| TargetParentPath | *string(4096) | targetParentPath | playback 目标目录规范化路径快照；停用时可仅保留路径待复核。个人摘要的 `directoryVerified` 由路径与 ID 是否均存在派生 |
| MaxConcurrentStreams | *int | maxConcurrentStreams | playback 账号并发配置；source/revoked 必须为空，enabled playback 必须为正数 |
| CleanupCapacityGB | *int | cleanupCapacityGb | playback 容量清理上限（GB，1024 进制）；NULL 表示不清理，数据库 CHECK 非空时 `>= 200`。只写本列不改 `updated_at` / `config_version`。迁移 `20261209_01_p115_playback_cleanup.sql` |
| LastCleanupAt | *time.Time | lastCleanupAt | 最近一次容量清理检查完成时间（含未超上限的检查） |
| LastCleanupDeletedCount | *int | lastCleanupDeletedCount | 最近一次清理实际调用 `DeleteFile` 成功的文件数 |
| Status | enum | status | `pending` / `active` / `expired` / `error` / `cooling_down` / `revoked` |
| Enabled | bool | enabled | 是否允许进入播放链路；创建和 Cookie 轮换后固定为 false |
| LastValidatedAt | *time.Time | lastValidatedAt | 最近凭证验证时间 |
| LastSucceededAt | *time.Time | lastSucceededAt | 最近显式验证或实际账号成功观察时间；source 路径及文件身份解析成功可独立结算，playback 需要新下载接口成功；缓存命中不伪造成功。持续健康成功按 1 分钟采样，首次/恢复立即写入 |
| CooldownUntil | *time.Time | cooldownUntil | 账号共享冷却或半开探测租约截止时间。冷却时长按错误类型与配置：`provider_unavailable` 默认 1 分钟；`provider_rate_limited` / `provider_risk_control` 默认 15 秒 / 30 秒，可由 `P115_RATE_LIMIT_COOLDOWN` / `P115_RISK_CONTROL_COOLDOWN` 覆盖。冷却到期后半开探测另将本字段延长 1 分钟租约 |
| LastErrorCode | *string(100) | lastErrorCode | 最近脱敏错误码 |
| LastErrorMessage | *string(500) | lastErrorMessage | 最近脱敏错误信息 |
| CreatedAt | time.Time | createdAt | 创建时间 |
| UpdatedAt | time.Time | updatedAt | 更新时间 |

**约束**：

- Cookie 只能通过 `services/p115account` 使用 `p115-cookie` purpose 派生密钥加密写入；安全摘要不包含明文或密文字段
- 管理员 source 至多一条启用记录，管理员 playback 可启用多条；每个 owner 至多一条非 revoked 个人 playback
- 同一个非空 `provider_user_id` 不能出现在两个非 revoked 账号中；个人账号与管理员 source 不能复用同一 Provider UID
- `source` 必须保持 playback 目录/并发为空；个人 playback 停用时可保留路径并清空未核实的 ID，任何 enabled playback 必须具备完整目录和正整数并发
- 启用 `source` 必须同时设置 `emby_path_prefix + source_root_id`；两者属于账号的一对一运行配置，不另建路径映射表
- 历史 source 账号不自动猜路径或回填；字段允许成对为空，但运行期加载和重新启用会失败关闭，直到管理员显式补齐
- `emby_path_prefix` 必须是非根目录的绝对 Unix 路径，不执行 `path.Clean`；`source_root_id` 必须是规范十进制 ID
- [启用意愿迁移](../../infrastructure/database/20261226_09_p115_enable_requested.sql)只对空值回填 `enabled AND status <> 'revoked'`，重放保留后续意愿。停用的源账号可保留前缀而清空未核实的根 ID。
- 新绑定默认请求启用。凭证轮换先验证后保存，重置冷却与错误并保留启用意愿。失效只关闭实际启用，主动停用取消自动恢复。
- 启用前必须同时满足 `active`、非空 `provider_user_id` 和非空 `last_validated_at`；检查与更新在事务行锁内完成
- 验证回写必须匹配发起请求时的 Cookie 密文，防止并发轮换后旧验证结果覆盖新凭证状态
- DirectPlay 运行期回写同时匹配加载凭证时的 Cookie 密文、`config_version` 和 `updated_at`；旧请求不能覆盖 Cookie 轮换、显式验证、手工启停或更新后的健康结果
- `credential_rejected` 进入 `expired + disabled`；Cookie API HTTP `429` 或业务码 `590075` 默认冷却 15 秒，验证拦截 `911` 默认冷却 30 秒，均可配置。普通不可用和未知业务拒绝不写账号故障，探测无结论时仅更新 `cooldown_until` 和 `updated_at` 归还租约
- 只有账号级 `provider_protocol` 回写才进入 `error`；`ErrFileUnavailable`、过期/空/负并发下载候选、秒传业务结果拒绝与目标/challenge 文件校验不写故障。source 路径和源 preID/challenge 的业务/协议失败也隔离。fallback 的 `provider_protocol` 原因不等于已写 `last_error_code`；完整区分见 [Cookie 运行期失败分类](./p115-cookie-playback-contract.md#102-运行期失败分类)
- 本地排队超限、源读取预算耗尽、请求取消不回写故障；真实成功观察可恢复并清除冷却/错误，持续健康观察按 1 分钟采样；已有凭证代际条件与状态恢复边界保持
- 未到期冷却不读取运行期 Cookie；冷却到期后在 PostgreSQL 行锁内延长 1 分钟租约并只放行一个半开探测，成功立即恢复，失败重新开始冷却
- 个人账号解绑不物理删除：事务内写入不可复活 `revoked + disabled`，清空 owner、凭证、Provider、目录、并发和健康字段，保留 ID/role/alias/authMode/时间供 transfer provenance 引用；只有提交成功后才以该事务旧 Provider UID 通知本进程限流器。失败/回滚/重复解绑不误清理，未回满余额与等待队列保留至自然回收，不删除 Redis 租约，也不新增数据库字段
- 个人 `maxConcurrentStreams` 为账号容量（1–100）。车主预留乘客路数后再应用本人套餐上限，未参队用户沿用原选路和有效上限。

### 2.20.1 私家车队

[增量迁移](../../infrastructure/database/20261226_02_p115_shared_seats.sql)无需回填，车队绑定 Ember 用户，不引用具体的 115 凭证记录。状态变化以服务事务为准。

| 表 | 关键约束 |
| --- | --- |
| `p115_seat_hosts` | `host_user_id` 主键，保存共享开关和风险确认时间。本次开启的确认时间与车主共同标识 `sharingVersion`，重复开启不改变版本。没有乘客时仍可保持车主身份 |
| `p115_seats` | 关联车主和乘客用户。`active` 按乘客部分唯一，暂停仍占座。`ended` 留存结束原因和时间，删除用户前先结束关系 |
| `p115_seat_invites` | 唯一摘要、有效期、核销与撤销时间。发码或关队时清理过期未核销记录。已用标记不会因使用者删除而消失 |
| `p115_seat_join_attempts` | 按用户记录一小时窗口、尝试次数、连续失败与锁定截止，失败也提交计数 |
| `p115_seat_notifications` | 按 `dedupe_key` 登记派发或观察状态，不能据此推断 Telegram 已送达 |

### 2.21 PlaybackTransferTask（115 播放秒传任务）

**表名**: `playback_transfer_tasks` | **文件**: `models/playback_transfer_task.go`

| 字段 | 类型 | 列名 | 说明 |
|---|---|---|---|
| ID | string(25) | id | CUID 主键 |
| UserID | string(25) 可空 | user_id | 发起转存的用户 ID（JSON `userId`），历史任务允许为空，复用文件不改变归属 |
| SourceAccountID | string(25) | sourceAccountId | 本次解析和 Range 使用的 source 账号 |
| PlaybackAccountID | string(25) | playbackAccountId | 接收文件并签发直链的 playback 账号 |
| SHA1 | string(40) | sha1 | 大写内容 SHA1；模型 JSON 永不序列化 |
| Size | int64 | size | 内容字节数，必须大于 0 |
| FileName | string(1024) | fileName | 秒传使用的文件名，不保存 source 完整路径 |
| TargetParentID | string(64) | targetParentId | playback 账号的稳定目标目录 ID |
| Status | enum | status | `pending` / `initializing` / `challenging` / `verifying` / `succeeded` / `failed` |
| TargetFileID | *string(64) | targetFileId | 成功后的目标文件 ID；模型 JSON 永不序列化 |
| TargetPickCode | *string(128) | targetPickCode | 成功后的目标 pickCode；模型 JSON 永不序列化 |
| AttemptCount | int | attemptCount | 上传初始化调用次数；一次 challenge 重试后为 2 |
| LastErrorCode | *string(100) | lastErrorCode | Ember 生成的脱敏错误码 |
| LastErrorMessage | *string(500) | lastErrorMessage | Ember 生成的固定错误说明，不保存 Provider 原文 |
| StartedAt | time.Time | startedAt | 本次任务开始时间 |
| CompletedAt | *time.Time | completedAt | `succeeded` / `failed` 终态时间 |
| LastAccessedAt | *time.Time | lastAccessedAt | 成功创建或复用采样时间，按账号、目录、文件 ID 定位全部关联记录（`idx_playback_transfer_tasks_physical`），每行每分钟至多刷新一次，不回退，不更新已清理行 |
| CleanedAt | *time.Time | cleanedAt | 容量清理删除该文件或确认其已不在目标目录的时间；非空后不计入转存占用。迁移 `20261209_01_p115_playback_cleanup.sql`，部分索引 `idx_playback_transfer_tasks_cleanup`；管理端列表另有 `idx_playback_transfer_tasks_started_at`（同一迁移） |
| CreatedAt | time.Time | createdAt | 创建时间 |
| UpdatedAt | time.Time | updatedAt | 更新时间 |

**约束**：

- 活动状态按 `playback_account_id + sha1 + size` 建立 partial unique index；历史终态不阻止管理员手工删除后的重新秒传
- source 与 playback 账号必须不同，且都通过 `ON DELETE RESTRICT` 外键引用 `p115_accounts`；个人账号解绑保留 revoked tombstone，因此既有任务历史继续引用原账号 ID
- `succeeded` 必须具备目标 fileId、pickCode、完成时间和 `last_accessed_at`；`failed` 必须具备完成时间和脱敏错误码
- 完整 SHA1、目标 fileId/pickCode 和任何签名 URL 都不进入普通 JSON；表中从不保存 Cookie、source 完整路径或下载 URL
- session advisory lock 不存入本表；Service 使用相同内容键持有 PostgreSQL 物理连接，拿锁后再次查重，再创建活动任务

### 2.22 EmbyAccessToken（Emby 登录摘要映射）

**表名**: `emby_access_tokens` | **文件**: `models/emby_access_token.go`

| 字段 | 类型 | 列名 | 说明 |
|---|---|---|---|
| ID | string(25) | id | CUID 主键 |
| ServerID | string(64) | serverId | 签发 Token 的固定 Emby Server ID |
| TokenHash | bytea(32) | tokenHash | purpose 隔离 HMAC-SHA256 摘要；JSON 永不序列化 |
| EmbyUserID | string(50) | embyUserId | 认证结果中的 Emby 用户 ID |
| UserID | *string(25) | userId | Ember 用户外键；用户删除后置空，活动映射禁止为空 |
| DeviceID | string(256) | deviceId | 非权威设备归组元数据 |
| ClientName | string(128) | clientName | 非权威客户端审计元数据 |
| LastSeenAt | time.Time | lastSeenAt | 最近一次成功解析时间；Service 至少按 5 分钟限频写入 |
| RevokedAt | *time.Time | revokedAt | Ember 本地撤销时间 |
| RevokedReason | *string(100) | revokedReason | 固定枚举撤销原因：含设备/用户手工退出、硬禁用、解绑、删除和安全清理 |
| RevokedBy | *string(64) | revokedBy | 发起撤销的主体标识 |
| CreatedAt | time.Time | createdAt | 创建时间 |
| UpdatedAt | time.Time | updatedAt | 更新时间 |

**约束**：

- 映射唯一键是 `server_id + token_hash`；摘要由 `CONFIG_ENCRYPTION_KEY` 按 `emby-access-token` purpose 派生密钥计算，数据库、JSON、日志和错误均不保存或输出 AccessToken 明文
- 活动行必须关联 Ember 用户且三个撤销字段全部为空；撤销行必须同时具备 `revoked_at + revoked_reason + revoked_by`
- 同一摘要的并发认证使用数据库唯一索引和行锁幂等收口；活动摘要不能移动到其他 Emby/Ember 身份，已撤销的同一身份只有在新的成功认证后才可重新激活
- 单 Token、单设备和用户全部撤销均为软撤销；用户删除使用 `ON DELETE SET NULL` 保留已撤销审计记录
- `services/embytoken.ControlPlaneRevoker` 已接入设备退出、用户停用/恢复、Emby 访问禁用/恢复、绑定前清理、解绑、删除和过期封禁；控制面只依赖 PostgreSQL，不持有明文 Token 或 HMAC 密钥
- 用户删除前先软撤销，删除后依赖 `ON DELETE SET NULL` 保留审计行；恢复状态不会清除历史撤销，必须重新认证
- 认证代理和独立 Gateway 进程已接入 Token 门控，但公开部署与 Infuse 实机仍未完成

### 2.23 资源投稿与转存尝试

[投稿迁移](../../infrastructure/database/20261226_05_resource_submissions.sql)新增两张表，无需回填。投稿人被物理删除时级联删除其投稿和关联尝试。

- `resource_submissions` 保存会员、来源（`web` 或 `telegram`）、媒体信息、受理时的 `base_points` 及顶层 `items` 快照。`share_ciphertext` 加密保存分享凭据，`share_id_hash` 对所有非驳回记录唯一，跨渠道查重。`(media_type, tmdb_id)` 是普通索引。`base_points` 不代表已入账积分。
- `resource_transfer_attempts` 按 `submission_id` 关联每次发起人、源账号、目录、选择范围、结果与核对依据。投稿以 `attempt_id` 指向当前尝试，`selected_ids`、`received_ids`、`failed_ids` 记录本次投稿的选择及处理范围。旧尝试不得覆盖当前结论。
- `pending` 可转存或驳回。`transferring` 结束后进入 `awaiting_import`、`transfer_failed` 或 `needs_review`。待核对时不能直接重发。已接收条目不参加重试。审核人确认实际入库后才能把 `awaiting_import` 更新为 `approved`，写入 `reviewed_at`、`bonus_points` 和含基础分的 `awarded_points`。

### 2.24 积分余额与流水

[积分迁移](../../infrastructure/database/20261226_06_resource_points.sql)扩展投稿和管理审计，新增[余额与流水模型](../../services/api/internal/models/resource_points.go)。已有投稿不补发积分。

- `user_point_balances` 以 `user_id` 为主键。`balance` 不得为负，用户删除时级联删除余额。
- `point_ledger` 保存非零变动 `delta`、变动后余额 `balance_after`、`reason_type` 和 `ref_id`。`submission_approved` 为单次投稿发分，`admin_adjust` 为人工调账。基础分及额外奖励记在同一笔流水中，`hidden_library_redeem` 为隐藏库兑换或续期扣分。
- `idempotency_key` 唯一，结合 `request_hash` 识别重复交易。流水不写分享凭据或自由文本，用户删除时通过 `ON DELETE SET NULL` 解除用户关联，保留交易记录。

### 2.25 隐藏库配置与授权

先执行[隐藏库迁移](../../infrastructure/database/20261226_07_hidden_libraries.sql)，再执行[兑换包迁移](../../infrastructure/database/20261226_08_hidden_library_packages.sql)。[配置与授权模型](../../services/api/internal/models/hidden_library.go)沿用 `library_id` 作为包 ID。升级时仅为 `config_version IS NULL` 的配置按原库 ID 补一条成员记录，并用原有单库授权回填个人库历史（含过期和撤销记录），再初始化版本为 1。重跑不会恢复已移除成员，也不改写旧授权、提醒标记、偏好或积分流水。

- `hidden_library_configs` 保存包名、说明、排序、每期价格 `points_per_month` 和配置版本 `config_version`。`hidden_library_members` 以 `(package_id, library_id)` 为主键，保存成员库的实际 ID、名称和类型。同一库可加入多个包。
- 停售（`enabled=false`）阻止兑换与续期，存量授权继续按当前成员生效。清单缺少成员时禁止整包兑换，允许原样停售。缺失单库的包停售时持久化 `unavailable=true`，多库包不会因缺少成员而整包收回。清单查询失败不改配置。
- `user_hidden_library_grants` 按用户和包 `(user_id, library_id)` 唯一，续期原地更新。仅 `status=active` 且 `expires_at` 在未来的授权可以叠加。`version` 隔离旧的撤销操作与过期扫描，`expired` 和 `revoked` 保留历史归属。用户删除时级联清除授权，已有授权引用的配置不能直接删除。
- `expiry_notified_for` 记录已认领提醒的到期时间。标记先于发送写入，不能据此判断私聊送达。续期或重新兑换时清空，同一到期时间失败不补发。
- `point_ledger.redemption` 为可空 JSONB，保存授权 ID、包 ID、包名、授权版本、兑换天数及原、新到期时间。新交易另存交易时的成员、配置版本及整包价格。与 `delta`、`balance_after` 一起重放原交易结果，避免拿后续续期结果代替原收据。
- `user_hidden_library_history(user_id, library_id)` 记录用户实际获得过的库。兑换和成员变更时只记录当时有效持有人的实际成员，移除后保留历史。已过期或撤销的持有人不会因包后来新增成员而产生该库的历史记录。
- `user_hidden_library_access` 视图仅从未到期的活动授权及未标记不可用的包展开当前成员，与上述历史合并后按用户和实际库去重。有效来源优先，单独的历史记录只用于反向导入隔离。
- [个人授权与模板隔离](../../services/api/internal/services/policy/hidden_library.go)在分组反向导入时排除模板以外的个人兑换库，覆盖已过期、已撤销但远端仍可能残留的库。管理员主动配置的套餐库不因同一用户曾兑换而剔除。

## 分组权益改版（2026-10-04）

- `plans.plan_group/validity_type/days`：商品唯一权益分组、显式 `duration/permanent` 和天数；限时必须正数，永久规范化为 0，由 `ck_plans_validity` 约束。商品 `benefits` 已删除。`payments.benefits` 保存订单不可变数组快照，新订单恰好一项，历史组合订单保留多项；老订单为空不根据现售套餐补造。
- `plan_groups.entitlement_rank`：可空的独立整数等级及唯一索引；空表示尚未配置，禁止新购。管理员保存全量等级映射，只校验完整且互不重复；不要求各组媒体库逐级包含。
- `user_entitlements`：用户/分组复合主键，类型为 `duration` 时必须有 `expires_at`，`permanent` 时必须无期限；SQL 外键阻止删除被持有的组。
- `entitlement_events`：`source_key` 幂等主键、用户、操作人、原因、前后 JSONB 状态和时间，不记录支付原始响应或敏感凭据。
- `users.resource_access_granted`：最近一次业务重算的本地访问结果，与 `plan_group/expires_at` 共同形成投影；普通用户自然到期由现有定时任务更新，人工封禁字段独立保留。
- `redemption_codes.legacy_invalidated`：切换前旧码统一为 true，新码默认 false；保留历史记录与已发放权益。
- 支付补充 `paid_at/manual_review_reason/resolution/resolution_note/resolved_by/resolved_at`。`paid_review` 保留已付款事实并等待人工；`resolved` 表示人工已收口，不等于自动退款。
- 旧 `Plan.days/planGroup` 与 `Payment.days` 保留摘要及历史读取兼容，不再是权益真相；组合消费方必须读取 `benefits`。旧单组请求仍可创建限时权益，但禁止用旧摘要字段覆写组合配置。移除条件为外部调用方完成 benefits 迁移并发布明确的接口破坏性变更版本；本次不直接删除数据库历史列。

## 观看保号数据补充

`plan_groups` 新增 `watch_retention_enabled`（默认 false）、`watch_retention_days`（默认 30）、`watch_retention_min_minutes`（默认 0，开启须正数）三项配置；`20261018_01_remove_watch_retention_reset.sql` 已删除内部 `watch_retention_reset_at`，分组配置变化不再覆盖权益起点。`user_entitlements` 增加 `watch_retention_started_at` 与 `watch_retention_invalidated_at`，分别记录本轮实际接替及失效；永久期限不再等于无条件有效。`watch_retention_checks` 保存窗口、门槛、累计秒数和判定，用户删除时级联删除，不依赖当前分组仍存在。

最初迁移为 `20261008_01_watch_retention.sql`，后续前向删除重开列并替换分组约束；旧 SQL 不改写，删除迁移可重复执行且不改用户权益和历史考核记录。起点缺失保持为空、跳过考核并记录原因；完整流转见[运行手册](../runbooks/watch-retention.md)。

`20261011_01_watch_retention_scan_progress.sql` 新增 `watch_retention_scan_states`：`user_id` 为主键并关联用户删除级联，`last_attempt_at` 为最近扫描尝试时间。每用户最多一条，独立于权益和考核审计；失败或中断也更新进度，使下轮优先覆盖尚未触达用户。无历史回填，重复迁移不清空进度。

保号导致访问投影变化时，在同一事务复用 `emby_policy_sync_tasks` 保存 pending 任务，不新增同步任务表或字段。已有 pending/processing 任务被替换为新 ID，保留原 `batch_id`；旧 worker 按旧 ID 完成或回收时不能覆盖新意图。
