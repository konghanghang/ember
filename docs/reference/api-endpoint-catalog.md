# Ember API 端点目录

> 本文档承接 Ember 当前 HTTP / Internal API 的完整端点目录，用于协作、排查和调用面盘点。
> 返回格式与字段命名约定以 [API 响应规范](./api-response-standard.md) 为准。

## 1. 公开路由（无需认证）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/login` | 登录（失败过多返回 429 + `Retry-After`） |
| POST | `/api/v1/login/telegram` | Telegram Login Widget 一键登录（校验 HMAC-SHA256 签名与 `auth_date` 有效期，仅允许已绑定账号登录，不自动注册） |
| POST | `/api/v1/login/telegram-webapp` | Telegram Mini App `initData` 静默登录（按 `HMAC-SHA256("WebAppData", bot_token)` 验签；未绑定返回 `401` + `code=telegram_not_bound` 供前端平滑回落登录页） |
| GET | `/api/v1/login/protection-config` | 登录页公开保护配置（Turnstile 开关 / Site Key / Hostname，以及 `telegramLoginEnabled` / `telegramBotUsername`） |
| POST | `/api/v1/user/register` | 注册（code/emailCode 可选）；同 IP 每小时成功注册超过 3 次返回 `429` + `Retry-After` |
| POST | `/api/v1/register/send-code` | 发送邮箱验证码 |
| POST | `/api/v1/forgot-password/send-code` | 发送密码重置验证码 |
| POST | `/api/v1/forgot-password/reset` | 通过验证码重置密码（验证码错误过多返回 429 + `Retry-After`） |
| GET | `/api/v1/register/mode` | 获取注册模式（响应字段：`mode`、`defaultTrialDays`、`emailVerification`、`allowedEmailDomains: string[]`；空数组表示不限制注册邮箱域名）|
| GET | `/api/v1/register/code/:code/validate` | 验证注册场景兑换码（会校验绑定的 `registrationPlanGroup` 仍存在）；响应只含 `validityType`、`defaultDays`、`registrationPlanGroupName` |
| GET | `/api/v1/telegram/group-verify/:token` | 按一次性链接查询 `data.source`（`direct` 或 `join_request`）、`status`、`displayName`、`expiresAt`、`turnstileSiteKey`、`requireInitData`。无效链接返回 404 |
| POST | `/api/v1/telegram/group-verify/:token/submit` | 提交 `turnstileToken` 和按需提供的 `initData`。`data.status` 返回实际结果，直接入群成功为 `passed`，申请验证转入审批或 `join_confirm`。状态冲突 409，过期 410，审批回执不明 502 |
| POST | `/api/v1/webhooks/stripe` | Stripe Webhook 回调 |
| POST | `/api/v1/webhooks/emby?token=` | Emby 入库 Webhook（追剧日历） |

## 2. 统一认证路由（admin + user 共享，需 JWT）

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/subscriptions` | 我的订阅；普通用户的 `mpError` 固定为“下发异常，请联系管理员”，原文只返回给管理员 |
| POST | `/api/v1/subscriptions/check-existing` | 创建前检测库内是否已存在资源 |
| POST | `/api/v1/subscriptions` | 创建订阅（支持可选 `season`，`0` 表示整剧；命中套餐分组当日额度时会直接自动通过） |
| POST | `/api/v1/subscriptions/:id/resubmit` | 基于自己的 `REJECTED` 订阅重新发起，必须提交本次 `note`；命中套餐分组当日额度时会直接自动通过 |
| DELETE | `/api/v1/subscriptions/:id` | 原子取消本人 PENDING 订阅；本人已审核返回 409，不存在/非本人返回 404 |
| GET | `/api/v1/tmdb/search?query=&type=` | TMDB 搜索（需 JWT，服务端缓存；响应 `{data,total}`） |
| GET | `/api/v1/tmdb/tv/:id/seasons` | TMDB 剧集季列表（需 JWT，服务端缓存） |
| GET | `/api/v1/profile` | 个人信息，与登录响应的 `user` 一样返回 `role`、`isOperator` 及非空时的 `permissions` |
| GET | `/api/v1/profile/analytics` | 当前登录用户画像（支持 `range` 或 `startDate/endDate`） |
| GET | `/api/v1/profile/now-playing` | 当前登录用户自己的正在播放会话（`{data}`，按最近活跃倒序；未绑定 Emby 返回空列表，Emby 不可用返回 503） |
| GET | `/api/v1/profile/playback-history` | 当前登录用户播放历史（`keyword/startDate/endDate/page/pageSize`，忽略 `userId/username`；响应 `{data,total,page,pageSize}`） |
| PUT | `/api/v1/password` | 修改密码 |
| POST | `/api/v1/email/send-code` | 发送邮箱变更验证码到新邮箱（请求体 `{newEmail}`，必填合法邮箱；与 `PUT /api/v1/email` 共用 `change_email` 限流） |
| PUT | `/api/v1/email` | 修改邮箱（请求体 `{newEmail, code}`，`code` 必填 6 位） |
| POST | `/api/v1/redeem` | 通用兑换续期 |
| GET | `/api/v1/redeem/:code/validate` | 续期兑换码可用性预验证；实际兑换只续 `registrationPlanGroup` 指定组，拒绝迁移失效码；响应只含 `validityType`、`defaultDays`、`registrationPlanGroupName` |
| GET | `/api/v1/redemptions` | 当前登录账号的兑换历史 |
| POST | `/api/v1/telegram/bindcode` | 生成 Telegram 绑定验证码（配置了合法 `TELEGRAM_BOT_USERNAME` 时额外返回 `botUsername` 与 `deepLink`） |
| POST | `/api/v1/telegram/bind-webapp` | Telegram Mini App 登录后复用 `initData` 直接绑定当前用户 Telegram 账号（已绑定同账号幂等成功，冲突返回 `409`；`initData` 无效或过期返回 `400` + `code=telegram_auth_invalid`，不使用 `401`） |
| DELETE | `/api/v1/telegram/unbind` | 解除 Telegram 绑定 |
| GET | `/api/v1/emby/config` | Emby 配置 |
| GET | `/api/v1/media/stats` | 媒体统计（`data` 字段使用 `movieCount/seriesCount/episodeCount`） |
| GET | `/api/v1/media/latest` | 最新入库 |
| GET | `/api/v1/media/posters/:itemId` | 最近入库封面代理（需登录） |
| GET | `/api/v1/user/media-libraries` | 当前用户可选库与偏好，`inGroupTemplate` 区分套餐内和仅个人授权的库 |
| PUT | `/api/v1/user/media-libraries` | 保存偏好。`enabledLibraryIds` 为已启用项，可选 `availableLibraryIds` 为加载时全部可选库 ID（含关闭项）。集合变化返回 409 `library_scope_changed`，刷新后重新确认。省略该字段时按当前可用范围整体保存 |
| DELETE | `/api/v1/user/media-libraries/preferences` | 清除当前登录用户媒体库偏好，按当前套餐和有效个人授权恢复默认 |
| GET | `/api/v1/user/media-libraries/order` | 当前登录用户首页媒体库顺序（按 Emby `Views` 实时返回，`id` 为媒体库 `Guid`；Emby 不可用返回 `503`） |
| PUT | `/api/v1/user/media-libraries/order` | 保存首页媒体库顺序到 Emby `OrderedViews`（请求体 `{libraryIds}` 为媒体库 `Guid`，须与当前可见库一一对应，否则 `400`） |
| GET | `/api/v1/rankings/latest` | 最新已生成的整期排行（`period`）；当前周期生成后立即可读，空榜也有批次 |
| GET | `/api/v1/rankings/history` | 按日期查询整期历史排行（`period` + `date`） |
| GET | `/api/v1/plans` | 当前登录用户可购方案列表（认证兼容别名，按用户有效套餐分组过滤） |
| GET | `/api/v1/payments/plans` | 当前登录用户可购方案列表（按用户有效套餐分组过滤） |
| POST | `/api/v1/payments/checkout` | Stripe 结账 |
| GET | `/api/v1/payments` | 我的支付记录；不返回人工处理原因 / 备注 / 处理人、Stripe 会话与支付标识、支付链接 |
| GET | `/api/v1/tv-calendar/global` | 全局追剧周历 |
| GET | `/api/v1/tv-calendar/following` | 我的关注周历 |
| GET | `/api/v1/tv-calendar` | 追剧日历 |
| GET | `/api/v1/tv-calendar/subscriptions` | 我的关注列表 |
| POST | `/api/v1/tv-calendar/subscriptions` | 关注剧集 |
| DELETE | `/api/v1/tv-calendar/subscriptions/:tmdbId` | 取消关注剧集 |

排行榜响应保留 `movies/episodes` 与原字段名；`periodStart/periodEnd` 展示实际覆盖日期，零点排他上界折算为前一天。`snapshotAt` 是业务时区下带 offset 的 RFC3339 生成时间；`cutoffAt` 兼容字段现在表示生成时分。数据库查询周期未因此改变，详细边界见 [Playback Reporting 合同](./playback-reporting-api-contract.md#61-ember-快照存储与展示合同)。

## 3. 用户路由（需认证 + role=user）

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/user/profile` | 个人信息 |
| PUT | `/api/v1/user/password` | 修改密码 |
| POST | `/api/v1/user/email/send-code` | 发送邮箱变更验证码到新邮箱（请求体 `{newEmail}`，必填合法邮箱） |
| PUT | `/api/v1/user/email` | 修改邮箱（请求体 `{newEmail, code}`，`code` 必填 6 位） |
| POST | `/api/v1/user/redeem` | 兑换续期 |
| GET | `/api/v1/user/redeem/:code/validate` | 续期兑换码可用性预验证；实际兑换只续 `registrationPlanGroup` 指定组，拒绝迁移失效码；响应只含 `validityType`、`defaultDays`、`registrationPlanGroupName` |
| GET | `/api/v1/user/redemptions` | 我的兑换历史 |
| GET | `/api/v1/user/p115-account` | 当前用户个人 115 playback 安全摘要，`directoryVerified` 仅在路径及已核实的目录 ID 均存在时为 true；不返回 Cookie、内部目录 ID、Provider User-Agent 或 owner |
| GET | `/api/v1/user/p115-account/qr/devices` | 获取扫码设备及默认选项，沿用扫码入口权限，不发起 115 请求 |
| POST | `/api/v1/user/p115-account/qr/start` | 本人 JWT 发起或刷新扫码 |
| POST | `/api/v1/user/p115-account/qr/step` | 同一 JWT 查询、确认换号或取消 |
| POST | `/api/v1/user/p115-account/directory/create` | 确认创建播放目录，另行保存配置 |
| POST | `/api/v1/user/p115-account` | 个人账号提交 `{cookie}`，后端派生客户端类型。候选凭证先验证再保存 |
| PUT | `/api/v1/user/p115-account/cookie` | 先验证新 Cookie，换号需二次提交 `confirmation` |
| POST | `/api/v1/user/p115-account/validate` | 显式验证已保存凭证，成功后按启用意愿和当前条件尝试恢复 |
| PUT | `/api/v1/user/p115-account/directory` | 提交已有目录路径，由后端解析并原子保存 path/内部 ID |
| PUT | `/api/v1/user/p115-account/concurrency` | 设置账号总容量 `1..100`。调低时至少为在车人数加一，套餐上限只限制本人使用 |
| PUT | `/api/v1/user/p115-account/cleanup-capacity` | 设置当前用户个人 playback 账号容量上限，请求与校验同管理端 `cleanup-capacity`；个人账号概要另含 `cleanupCapacityGb`、`transferUsageBytes`、`lastCleanupAt`、`lastCleanupDeletedCount` |
| PUT | `/api/v1/user/p115-account/enabled` | 启停个人账号；启用时验证账号配置和当前套餐，不按套餐截断总容量 |
| DELETE | `/api/v1/user/p115-account` | 幂等解绑并写入无凭证 `revoked` tombstone；保留 transfer provenance |
| GET | `/api/v1/user/p115-usage` | 本人播放归因、pending 与小时/自然日转存用量；Redis 故障时计数为 `null` |
| GET | `/api/v1/user/p115-seats/host` | 当前分组车主资格 `hostEnabled`、本人车队、开启版本 `sharingVersion`、容量、乘客、有效邀请摘要及操作状态 |
| PUT | `/api/v1/user/p115-seats/host` | `sharingEnabled` 必填，开启须 `riskAcknowledged=true` 且车主分组已授权。关闭须提交当前 `sharingVersion`，解散全队并撤销未用邀请 |
| POST | `/api/v1/user/p115-seats/host/invites` | 返回 `id`、`inviteCode`、`expiresAt`，仅此次可见明文，24 小时有效，不预扣名额。每车主滚动一小时最多 100 张，超出返回 429 |
| DELETE | `/api/v1/user/p115-seats/host/invites/:inviteId` | 撤销本队未用邀请码 |
| DELETE | `/api/v1/user/p115-seats/host/passengers/:seatId` | 车主移除本队乘客 |
| GET | `/api/v1/user/p115-seat` | 本人乘客身份、完整 `seatId`、`seatNumber` 尾号、车队摘要、可用性和原因 |
| POST | `/api/v1/user/p115-seat/join` | `inviteCode`，成功上车后核销。无效码 400、身份或容量冲突 409、尝试过多 429 |
| DELETE | `/api/v1/user/p115-seat` | 本人退出车队，必填查询参数 `seatId`，使用完整车位 ID |
| GET | `/api/v1/user/emby/config` | Emby 服务器地址 |
| GET | `/api/v1/user/media/stats` | 媒体库统计 |
| GET | `/api/v1/user/points` | 当前会员的积分余额与分页流水，不接受指定其他账号 |
| GET | `/api/v1/user/hidden-libraries` | 会员本人可兑换包和未到期授权，含余额、资格和同步状态 |
| POST | `/api/v1/user/hidden-libraries/:libraryId/redeem` | 按 `pointsPerMonth`、`durationDays`、`version`、`configVersion`、`idempotencyKey` 兑换或续期整包一个周期 |
| GET | `/api/v1/user/resource-submissions` | 本人分页记录及 `remaining`、`dailyLimit`、`basePoints`、`enabled`，与 Bot 共用额度 |
| POST | `/api/v1/user/resource-submissions` | 提交 `shareText`、`title`、`mediaType`（`movie`、`tv` 或 `other`）及确认的 `basePoints`，可附 `password`、正整数 `tmdbId` 和 `note`。分享重复拒绝，基础分变更须重新确认 |
| GET | `/api/v1/user/subscriptions` | 我的订阅 |
| POST | `/api/v1/user/subscriptions` | 创建订阅（命中套餐分组当日额度时会直接自动通过） |
| POST | `/api/v1/user/subscriptions/:id/resubmit` | 基于自己的 `REJECTED` 订阅重新发起，必须提交本次 `note`；命中套餐分组当日额度时会直接自动通过 |
| DELETE | `/api/v1/user/subscriptions/:id` | 同统一入口：原子取消本人 PENDING，已审核 409，不存在/非本人 404 |

## 4. 管理路由与运营授权

管理端按[路由注册](../../services/api/internal/app/routes.go)鉴权。默认 `AdminOnly` 接受超级管理员 JWT 或全局 Admin API Key。运营管理员保留 `role=user`，仅可凭本人 JWT 访问挂载 `RequirePermission` 且命中[动作白名单](../../services/api/internal/services/permission/policy.go)的接口。撤权后旧会话下一次管理请求即受限，功能失权返回 `403 permission_denied`。

车主当前分组未授权时，开启共享和生成邀请码返回 403。兑换该车队未过期的有效邀请返回 409，保留原有效期。撤销邀请、移除乘客、退出和关闭不要求分组继续授权。

`sharingVersion` 是车队本次开启的版本标识，读取后原样提交。退车或关闭缺少目标标识返回 400，旧车位或旧版本返回 409，需刷新并重新确认。车队、乘客及新建邀请响应携带 `businessTimezone`，对应 `CRON_TIMEZONE`。车队后台三个入口均排除 Admin API Key。运营的车位查询和单人处置不授予 115 账号配置、转存任务或整队关闭权限。管理写入与越权拒绝进入操作审计。

全局 Admin API Key 没有个人身份，不能访问统一认证路由、用户路由或 Internal API。运营任免、审计查询、`external-api-key`、`p115-accounts` 及 `p115/transfer-tasks` 只允许超级管理员 JWT，使用 API Key 返回 `403`。

### 运营数据与动作边界

- 用户查询按相同规则脱敏，搜索仅匹配用户名。账号管理只允许操作普通用户，不能操作本人或其他管理人员。设备下线和群管按关联目标核验，策略同步仅允许重试已有失败任务。
- 付费方案和套餐分组只读。运营不得查询管理端实时会话、用户画像或播放历史，指定用户也返回 `403`。运营可查看明文兑换码、单张和批量发码、分页查询全部兑换历史，不能修改或删除码、查看管理端支付记录或处理订单。发码审计字段及权限见[角色权限与操作审计](role-permissions-and-audit.md)。
- 可查看全部订阅，不能自审或通过重试、手动下发、标记入库改变本人订阅状态。手动下发只采用服务端按候选 ID 核验的资源，订阅重新搜索，缺集读取工单快照。
- 媒体质量报告仅允许读取有效缓存。缺集允许查询、单剧扫描、搜索、下发、忽略及单条恢复，禁止全库扫描、存量专用重试、批量操作和删除。Telegram 群管开放关键词维护、验证与封禁列表、解封，接入和入群配置仍限超级管理员管理。

### 管理接口清单

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/admin/current` | 当前管理员信息 |
| GET | `/api/v1/admin/emby-users` | Emby 用户候选列表（查询参数 `query` 必填且至少 2 个字符，`limit` 可选；返回 `data`） |
| PUT | `/api/v1/admin/current/emby-binding` | 管理员自助绑定 Emby 账号（请求体 `{embyId}`，404/409/502 错误语义见 `docs/system-architecture.md` §5.1） |
| DELETE | `/api/v1/admin/current/emby-binding` | 管理员解除 Emby 关联（仅清本地 `emby_id`，不动 Emby 用户） |
| GET | `/api/v1/admin/users` | 用户列表，`role=admin/operator/user` 按展示身份筛选。支持按有效 `planGroup` 过滤，历史空分组兼容归入默认分组 |
| PUT | `/api/v1/admin/users/:id/operator` | 超级管理员本人任免运营。必传布尔值 `isOperator`，按目标状态设置，返回 `{message,isOperator}`。仅可修改 `role=user`，目标受保护返回 `403 TARGET_PROTECTED` |
| GET | `/api/v1/admin/operation-logs` | 超级管理员本人查询[管理审计](./data-model-reference.md#211-adminoperationlog)。支持 `operator/target/action/result`、`from/to`（按 `CRON_TIMEZONE` 的自然日，含首尾日）和 `page/pageSize`（默认 1/20，单页上限 100），返回 `{data,total}` |
| POST | `/api/v1/admin/users` | 后台创建普通用户（显式指定 `planGroup` 与 `expiresAt` / `neverExpire`） |
| GET | `/api/v1/admin/users/:id` | 用户详情 |
| GET | `/api/v1/admin/users/:id/profile` | 用户画像（支持 `range` 或 `startDate/endDate`） |
| PUT | `/api/v1/admin/users/:id` | 更新用户 |
| PUT | `/api/v1/admin/users/:id/extend` | 延长有效期 |
| PUT | `/api/v1/admin/users/:id/toggle` | 切换激活状态，运营须提交非空 `reason` |
| PUT | `/api/v1/admin/users/:id/reset-password` | 重置密码 |
| DELETE | `/api/v1/admin/users/:id` | 删除用户 |
| DELETE | `/api/v1/admin/users/:id/media-libraries/preferences` | 清除单个用户媒体库偏好 |
| POST | `/api/v1/admin/users/:id/media-libraries/sync` | 从 Emby 当前 Policy 同步为用户偏好 |
| POST | `/api/v1/admin/users/:id/emby-policy-sync/retry` | 管理员重试单个用户当前有效 Emby Policy 同步 |
| PUT | `/api/v1/admin/users/:id/emby-access` | 禁用或恢复 Emby 访问，提交 `disabled`，运营还须提交非空 `reason`。不改变 `isActive`，解除人工限制仍受会员权益约束 |
| GET | `/api/v1/admin/redemption-codes` | 兑换码列表（支持 `code` / `status` / `registrationPlanGroup` / `showAll` 过滤） |
| POST | `/api/v1/admin/redemption-codes` | 创建兑换码（必须提交 `registrationPlanGroup`） |
| POST | `/api/v1/admin/redemption-codes/batch` | 批量创建兑换码（必须提交 `registrationPlanGroup`） |
| PUT | `/api/v1/admin/redemption-codes/:id` | 更新兑换码（必须提交 `registrationPlanGroup`） |
| DELETE | `/api/v1/admin/redemption-codes/:id` | 删除兑换码 |
| GET | `/api/v1/admin/configs` | 按凭证返回配置定义、值和来源。共享 Key 不含投稿配置 |
| PATCH | `/api/v1/admin/configs/:key` | 更新单项配置。投稿设置只接受超级管理员本人 JWT |
| POST | `/api/v1/admin/configs/:group/test` | 测试指定配置组 |
| GET | `/api/v1/admin/external-api-key` | 查询全局 Admin API Key 是否已启用（只返回 `configured`） |
| POST | `/api/v1/admin/external-api-key` | 生成或轮换全局 Admin API Key；响应只在本次返回 `apiKey` 明文 |
| DELETE | `/api/v1/admin/external-api-key` | 禁用全局 Admin API Key，清空 `external_api_key_hash` |
| GET | `/api/v1/admin/redemptions` | 全部兑换历史（支持 `username` / `userId` / `code` 过滤） |
| GET | `/api/v1/admin/resource-submissions` | 本人 JWT 与 `submission.review`。按 `status` 和 `keyword`（标题或用户名）分页，`canReview` 标记可审核范围 |
| GET | `/api/v1/admin/resource-submissions/:id` | 仅有权审核的详情返回 `shareUrl`、`password`、`items` 和尝试范围。运营不能读取本人审核详情 |
| POST | `/api/v1/admin/resource-submissions/:id/transfer` | `itemIds` 为首次选中的顶层条目 ID 或重试时的全部 `failedIds`。只允许服务端配置的接收目标 |
| POST | `/api/v1/admin/resource-submissions/:id/reconcile` | 按当前 `attemptId` 提交互斥且完整覆盖本次尝试的 `receivedIds`、`failedIds` 和核对依据 `evidence`，只记录结果 |
| POST | `/api/v1/admin/resource-submissions/:id/approve` | 仅 `awaiting_import`，提交 `expectedStatus`、`expectedAttemptId`、非负整数 `bonusPoints` 和可选 `reviewNote`。返回 `id/status/basePoints/awardedPoints`，仅追加时含 `bonusPoints`。个人投稿记录不展示通过备注 |
| GET | `/api/v1/admin/users/:id/points` | 本人 JWT 与 `submission.review`，查询其他会员的余额与流水 |
| POST | `/api/v1/admin/users/:id/points/adjust` | 仅超级管理员本人 JWT，提交 `delta`、`reason` 与 `idempotencyKey`，返回该笔流水 |
| GET | `/api/v1/admin/hidden-libraries` | 兑换包、成员、有效授权人数和周期 |
| POST | `/api/v1/admin/hidden-libraries` | 新建兑换包，`configVersion` 传 0，由服务端分配包 ID |
| PUT | `/api/v1/admin/hidden-libraries/:libraryId` | 更新指定包，提交当前 `configVersion`，变更成员还需 `confirmedActiveCount` |
| GET | `/api/v1/admin/hidden-library-grants` | 按 `username`、`libraryId`、`status` 筛选授权，支持 `page`、`pageSize` |
| POST | `/api/v1/admin/hidden-library-grants/:id/revoke` | 提交授权 `version` 和 `reason` 提前撤销 |
| POST | `/api/v1/admin/resource-submissions/:id/reject` | `reviewNote` 必填。允许驳回待审核、明确失败及待确认入库的记录，不删除已接收文件 |
| GET | `/api/v1/admin/p115-seats` | 本人 JWT，允许 `p115Seat.read`。`keyword` 搜索车主或乘客，返回 `data/total/page/pageSize`，含空车队和暂停中的车队 |
| POST | `/api/v1/admin/p115-seats/:id/end` | 按车位 ID 强制下车，允许 `p115Seat.end`。运营必填 `reason`，禁止自涉及受保护目标 |
| POST | `/api/v1/admin/p115-seats/hosts/:id/close` | 仅超级管理员本人 JWT，按车主用户 ID 解散车队，请求体必须携带列表返回的 `sharingVersion` |
| GET | `/api/v1/admin/p115-accounts` | 管理员全局 115 账号概要列表（返回 `data`，排除个人/revoked；管理员 playback 同时返回 Redis 用量可用性与计数，以及绑定它的套餐分组 `boundPlanGroups: [{key,name}]`，未被绑定时为空数组） |
| GET | `/api/v1/admin/p115-accounts/qr/devices` | 获取扫码设备及默认选项，沿用扫码入口权限，不发起 115 请求 |
| POST | `/api/v1/admin/p115-accounts/qr/start` | 本人 JWT 发起或刷新扫码 |
| POST | `/api/v1/admin/p115-accounts/qr/step` | 同一 JWT 查询、确认换号或取消 |
| POST | `/api/v1/admin/p115-accounts/:id/directory/create` | 确认创建播放目录，另行保存配置 |
| POST | `/api/v1/admin/p115-accounts` | 系统账号提交角色和 Cookie 等创建参数，source 可稍后补齐映射。候选凭证先验证再保存 |
| GET | `/api/v1/admin/p115-accounts/:id` | 查询单个 115 账号概要，不返回 Cookie（仅管理员 JWT） |
| PUT | `/api/v1/admin/p115-accounts/:id/cookie` | 先验证新 Cookie，换号需二次提交 `confirmation` |
| POST | `/api/v1/admin/p115-accounts/:id/validate` | 显式验证已保存凭证，成功后按启用意愿和当前条件尝试恢复 |
| PUT | `/api/v1/admin/p115-accounts/:id/enabled` | 设置启用状态；启用要求账号已验证为 `active`；playback 可同时启用多个，source 仍只能启用一个，冲突返回 `409`；停用仍被分组绑定的账号不受限（仅管理员 JWT） |
| PUT | `/api/v1/admin/p115-accounts/:id/source-location` | 更新 source 账号的 `embyPathPrefix/sourceRootId`；playback 调用返回 400（仅管理员 JWT） |
| PUT | `/api/v1/admin/p115-accounts/:id/playback-config` | 为已验证共享 playback 完整提交 `{targetParentPath,maxConcurrentStreams}`；路径解析与版本条件成立后原子保存（仅管理员 JWT） |
| PUT | `/api/v1/admin/p115-accounts/:id/cleanup-capacity` | 设置系统 playback 账号容量上限：请求必须为 `{cleanupCapacityGb: number \| null}`，`null` 清除，非空须为 `200..1000000` 的整数；source 账号返回 400（仅管理员 JWT）。账号概要另含 `cleanupCapacityGb`、`transferUsageBytes`、`lastCleanupAt`、`lastCleanupDeletedCount` |
| GET | `/api/v1/admin/p115/transfer-tasks` | 转存任务只读分页（`username/status/playbackAccountId/sourceAccountId/startDate/endDate/page/pageSize`，`username` 去首尾空白后按当前用户名做不区分大小写的字面包含匹配，任务项可含发起人 `userId` 与 `username`，已删除用户只返回 ID，历史无归属时两者均省略，日期为 `CRON_TIMEZONE` 自然日，结束日含当天；响应 `{data,total,page,pageSize}`，不返回 SHA1、目标文件 ID 与目录 ID；仅管理员 JWT） |
| GET | `/api/v1/admin/p115/transfer-tasks/failure-summary` | 同筛选范围内失败任务按 `lastErrorCode` 计数（无错误码归入 `unknown`，忽略 `status`），响应 `{data:[{code,count}]}`（仅管理员 JWT） |
| GET | `/api/v1/admin/subscriptions` | 全部订阅 |
| PUT | `/api/v1/admin/subscriptions/:id/approve` | 审批通过 |
| PUT | `/api/v1/admin/subscriptions/:id/reject` | 审批拒绝（请求体必须携带 `reason`） |
| PUT | `/api/v1/admin/subscriptions/:id/ingest` | 校验 Emby 已入库后收口（仅 `APPROVED` 可用） |
| PUT | `/api/v1/admin/subscriptions/:id/redispatch` | 重试 MoviePilot 自动订阅创建（仅 `APPROVED + mpError` 可用） |
| POST | `/api/v1/admin/subscriptions/:id/manual-search` | 手动补偿下载候选搜索；整剧订阅必须提交 `season` |
| POST | `/api/v1/admin/subscriptions/:id/manual-dispatch` | 下发管理员选定的 MoviePilot 候选资源；整剧订阅必须提交搜索时使用的 `season`，订阅继续等待入库 webhook 收口 |
| DELETE | `/api/v1/admin/subscriptions/:id` | 删除订阅 |
| GET / POST | `/api/v1/admin/telegram/keyword-rules` | 查询或新增关键词规则 |
| PUT / DELETE | `/api/v1/admin/telegram/keyword-rules/:id` | 修改或删除关键词规则 |
| GET | `/api/v1/admin/telegram/verifications` | 查询入群验证记录，按 `source` 区分直接入群和申请，运营视图脱敏。申请审批在 Telegram 原生列表操作 |
| GET | `/api/v1/admin/telegram/group-bans` | 查询群封禁名单 |
| POST | `/api/v1/admin/telegram/group-bans/:id/unban` | 按封禁记录解封群成员 |
| GET | `/api/v1/admin/sessions` | 活跃会话（与用户端正在播放共用 5 秒 Emby 会话缓存） |
| GET | `/api/v1/admin/playback-history` | 播放历史查询 |
| GET | `/api/v1/admin/playback-profiles` | 用户画像总览（支持 `range` 或 `startDate/endDate`，以及 `keyword/sortBy/sortOrder/page/pageSize`） |
| GET | `/api/v1/admin/media-quality/libraries` | 媒体库列表（质量盘点）；过滤系统生成的 `boxsets` 合集入口 |
| GET | `/api/v1/admin/media-quality/libraries/:libraryId` | 媒体库质量报告（支持 `force/page/pageSize`） |
| POST | `/api/v1/admin/media-quality/libraries/:libraryId/scan` | 触发媒体库质量扫描 |
| GET | `/api/v1/admin/media-quality/libraries/:libraryId/groups/:groupId/details` | 低画质汇总项下钻明细（支持 `force/page/pageSize`） |
| GET | `/api/v1/admin/media-quality/posters/:itemId` | 媒体质量封面代理 |
| GET | `/api/v1/admin/devices` | 设备列表 |
| GET | `/api/v1/admin/devices/stats` | 设备统计 |
| GET | `/api/v1/admin/devices/actions` | 设备操作日志 |
| GET | `/api/v1/admin/devices/blacklist` | 黑名单列表 |
| POST | `/api/v1/admin/devices/blacklist` | 添加黑名单 |
| DELETE | `/api/v1/admin/devices/blacklist/:clientName` | 移除黑名单 |
| POST | `/api/v1/admin/devices/logout/:deviceId` | 强制注销设备 |
| POST | `/api/v1/admin/devices/blacklist/logout-all` | 批量注销黑名单设备 |
| GET | `/api/v1/admin/media-libraries` | Emby 当前媒体库列表，用于配置分组模板；过滤系统生成的 `boxsets` 合集入口 |
| GET | `/api/v1/admin/media-libraries/default-order` | 全局默认媒体库顺序（`{configured, libraries}`，已保存顺序在前，未列入的库追加） |
| PUT | `/api/v1/admin/media-libraries/default-order` | 保存默认顺序（请求体 `{libraryIds}` 须为当前全部媒体库的完整排列，否则 `400`）；只影响之后的新用户 |
| GET | `/api/v1/admin/media-libraries/default-order/apply-preview` | 批量应用影响人数（`role=user` 且已绑定 Emby） |
| POST | `/api/v1/admin/media-libraries/default-order/apply` | 启动后台批量应用到现有用户；未配置 `400`，运行中 `409` |
| GET | `/api/v1/admin/media-libraries/default-order/apply-status` | 最近一次批量状态（`status/total/completed/failed/failures`，`completed` 含失败；进程内存，重启后为 `idle`） |
| POST | `/api/v1/admin/media-libraries/default-order/apply-retry-failed` | 仅重试最近一次失败用户；无失败 `400`，运行中 `409` |
| GET | `/api/v1/admin/plan-groups` | 用户分组 / 权益模板列表（含车主资格 `p115SeatHostEnabled`、订阅额度、`personal` / `system` 115 路由、`system` 分组绑定的 `p115PlaybackAccountId` / `p115PlaybackAccountAlias` 和小时/每日转存额度） |
| POST | `/api/v1/admin/plan-groups` | 创建用户分组与默认 Emby 权益模板。`p115SeatHostEnabled` 默认 false，仅超级管理员 JWT 可显式传入。115 策略缺省为 `personal / 5 / 10`；`system` 必须提供 `p115PlaybackAccountId`（已启用、未 revoked 的管理员 playback），否则 `400` |
| PUT | `/api/v1/admin/plan-groups/:key` | 更新用户分组、默认分组、订阅额度和 115 路由/转存额度。`p115SeatHostEnabled` 省略时保持原值，显式传入须超级管理员 JWT；`system` 必须有绑定账号（保存前已是未绑定的 `system` 分组可保持未绑定），绑定变化时才校验目标账号，切回 `personal` 清空绑定 |
| DELETE | `/api/v1/admin/plan-groups/:key` | 删除用户分组；无业务引用时同步清理从属模板和同步记录 |
| GET | `/api/v1/admin/plan-groups/:key/media-libraries` | 查询分组媒体库模板 |
| PUT | `/api/v1/admin/plan-groups/:key/media-libraries` | 保存分组媒体库模板并同步该分组用户 Policy |
| POST | `/api/v1/admin/plan-groups/:key/media-libraries/sync-preview` | 历史用户媒体库权限预览 |
| POST | `/api/v1/admin/plan-groups/:key/media-libraries/sync-apply` | 应用历史用户媒体库权限同步结果 |
| GET | `/api/v1/admin/plan-groups/:key/emby-policy-template` | 查询分组 Emby 权益模板 |
| PUT | `/api/v1/admin/plan-groups/:key/emby-policy-template` | 保存分组 Emby 权益模板并同步该分组用户 Policy |
| GET | `/api/v1/admin/emby-policy-sync-batches/:id` | 查询 Emby Policy 同步批次进度 |
| POST | `/api/v1/admin/emby-policy-sync-batches/:id/retry-failed` | 重试某个同步批次中的失败任务 |
| GET | `/api/v1/admin/plans` | 方案列表（支持 `planGroup` 过滤） |
| POST | `/api/v1/admin/plans` | 创建方案 |
| PUT | `/api/v1/admin/plans/:id` | 更新方案 |
| DELETE | `/api/v1/admin/plans/:id` | 下架方案（软删除） |
| GET | `/api/v1/admin/payments` | 全部支付记录 |
| GET | `/api/v1/admin/system/info` | 系统统计 |
| POST | `/api/v1/admin/system/test-emby` | 测试 Emby 连接 |
| GET | `/api/v1/admin/media-gaps` | 工单明细；`status=OPEN` 为未收口，`ALL` 或省略为全部，支持指定工单状态 |
| GET | `/api/v1/admin/media-gaps/grouped` | 聚合列表省略状态默认 `OPEN`。通过 `ALL` 或指定终态查询历史。按筛选后的剧集分页，超界页码回退 |
| GET | `/api/v1/admin/media-gaps/scan-status` | 当前进程最近任务状态：`idle/running/succeeded/partial/failed`；`failures` 含 `tmdbId/seriesName/season?/reason/stockOnly?`，原因脱敏。定向查询完整但无匹配时返回 `succeeded`、`seriesNotFound=true` 与未找到提示 |
| POST | `/api/v1/admin/media-gaps/scan` | 受理返回 202，扫描锁冲突返回 409。省略 `tmdbId` 触发全库扫描。指定单剧时传正整数十进制字符串（最大 int64），去除首尾空白和前导零，显式空值或格式非法返回 400。Web 单剧扫描传 `force=true`。运营须有 `mediaGap.scanSeries`，服务端强制刷新，禁止全库及 `stockOnly=true`（403）。管理员重试存量失败时按原条目传 `tmdbId` 和 `stockOnly=true`，只复核库存 |
| POST | `/api/v1/admin/media-gaps/:id/review` | 按工单定位同剧同季同类的未收口记录，确认疑似分类或恢复待补 |
| POST | `/api/v1/admin/media-gaps/:id/search` | 搜索缺集候选资源；回写遇到并发状态变化返回 409，前端清候选并刷新 |
| POST | `/api/v1/admin/media-gaps/:id/dispatch` | 工单级跨副本互斥下发；REQUESTED 重发需 `retry=true` 与当前 `expectedUpdatedAt`（RFC3339）；争锁/版本/状态冲突返回 409，不表示撤回远端请求。结果未知保持 REQUESTED，明确业务拒绝为 DISPATCH_FAILED |
| POST | `/api/v1/admin/media-gaps/:id/ignore` | 手动忽略缺集工单 |
| DELETE | `/api/v1/admin/media-gaps/:id` | 仅删除已入库/已忽略工单；缺失 404、未收口/状态冲突 409；成功 `data.deletedCount` |
| POST | `/api/v1/admin/media-gaps/batch-delete` | `{ "ids": [...] }`，1–100 个非空 ID，去重后事务删除；任一缺失/未收口则整批回滚，参数非法 400；成功 `data.deletedCount` |
| POST | `/api/v1/admin/tv-calendar/sync` | 手动同步追剧日历 |
| POST | `/api/v1/admin/tv-calendar/refresh` | 手动刷新追剧日历 |
| POST | `/api/v1/admin/cron/check-expired` | 手动执行过期检查 |
| POST | `/api/v1/admin/cron/generate-ranking` | 手动生成排行 |
| POST | `/api/v1/admin/rankings/preview` | 排行预览 |
| GET | `/api/v1/admin/rankings/library-allowlist` | 读取排行榜媒体库 allowlist 与当前 Emby 媒体库列表 |
| PUT | `/api/v1/admin/rankings/library-allowlist` | 保存排行榜媒体库 allowlist（请求体 `{libraryIds}`；空数组表示统计全部媒体库） |

手动生成排行榜的 `type` 默认为 `daily`，支持 `daily/weekly`；可选 `start/end` 必须同时提供，格式为 `YYYY-MM-DD` 且包含首尾日期。API 按 `CRON_TIMEZONE` 转为 `[开始日零点,结束日次日零点)`，例如 `start=2026-09-29&end=2026-09-29` 完整统计 29 日，不包含 30 日零点；未提供日期时继续生成当前自然日 / 周。快照展示仍返回用户覆盖的结束日期，历史快照不重算。

排行榜媒体库配置 GET 只读返回有效 `libraryIds` 与 `invalidLibraryIds`；非空原配置全部失效时仍为 `allowAll: false`，不会自动清空。生成 / 预览只统计有效选择，全部失效产生空榜；正式生成继续保存并推送空榜。PUT 先验证全部 ID，只有合法全选才规范化为全库。新生成榜单的总时长统一只计电影 / 剧集，低于 60 秒和未入 Top 10 的有效条目也计入；旧快照不重算。

追剧日历同步接口说明：

- `POST /api/v1/admin/tv-calendar/sync`：请求体可选，默认同步 `[0,1]`（当前周 + 下周）
- `tmdbId` 可选，传入时只同步单剧
- `weekOffsets` 可选，仅支持 `-1/0/1`
- `force=true` 时跳过轻量活跃剧筛选，并强制刷新 TMDB 缓存
- `POST /api/v1/admin/tv-calendar/refresh` 仍保留，内部复用同步逻辑，作为兼容入口
- Emby 入库 webhook 在保留 TV Calendar 点亮逻辑的同时，额外回写 `subscriptions`：电影按 `tmdbId` 命中 `APPROVED` 电影订阅；剧集优先按 webhook 自带 `tmdbId + season` 命中指定季订阅，若 webhook 未携带剧集主 TMDB ID，则回退用 `seriesId` 向 Emby 查询主剧 `ProviderIds`，优先走 `Items?Ids=`，未命中时再尝试 `/Items/{id}`，同时允许 `season=0` 的整剧订阅在任意季首个真实剧集入库时转为 `INGESTED`

### 115 账号绑定

个人入口限会员本人，系统入口限超级管理员本人 JWT。绑定响应禁止缓存。完成后重读账号摘要，`enableRequested` 表示启用意愿，实际可用性还需核对 `enabled`、`status` 和配置。详见[扫码兼容合同](./p115-qrcode-binding-contract.md)。

- `qr/devices` 返回 `data: [{value,label}]` 和 `defaultDevice`。`qr/start` 传所选项的 `value` 作为 `device`，替换时传 `accountId`。系统新建还需 `role`（`source` 或 `playback`）和 `alias`，可带 `userAgent` 及源账号的 `embyPathPrefix`、`sourceRootId`。个人请求不携带系统配置。返回 `sessionId/status/expiresAt` 和 Base64 编码的 `png`。
- `qr/step` 传 `sessionId` 和 `action`。`poll` 推进 `waiting/scanned/verifying`，首次绑定或同号可直接提交。`confirm_change` 显示脱敏的 `previous/next`，用户选择 `confirm` 或 `cancel`。`committing` 表示已开始提交，此时不能取消。终态为 `completed`（带 `accountId`）、`cancelled`、`expired` 或 `failed`。检查响应状态，HTTP 200 不保证绑定成功。
- 本地会话失效返回 410，限流或忙返回 429，扫码服务不可用返回 503，上游扫码失败可返回 502。个人账号重新发起会替换本人的旧二维码，不同 JWT 不可接手。管理端按登录会话隔离。已提交但结果不明时先查账号摘要。
- 手动 PUT 换号返回 409，`code=account_change_required`，携带脱敏的 `previous/next` 与 `confirmation`。确认后在两分钟内使用同一 JWT 重提凭证及确认值。服务端重新验证身份并检查目标账号、配置版本及归属。手动确认无需 Redis。
- `directory/create` 传 `accountId/configVersion/targetParentPath` 和 `confirmed=true`，管理端账号 ID 必须与路径一致。仅已验证的播放账号可用。`created=true` 表示目录已创建或确认存在，不修改本地账号。再用个人 `directory` 或系统 `playback-config` 保存。个人目录、后台播放配置及源位置保存同时携带 `accountId` 与 `configVersion`。两者均省略时兼容旧客户端，部分缺失或版本不匹配时返回 409。远端操作后版本冲突不自动删除目录。

### 资源投稿

- 投稿及积分管理均排除共享 API Key，按[审核权限](./role-permissions-and-audit.md)校验操作者与投稿归属。列表返回 `data/total/page/pageSize/totalPages/businessTimezone`，不含分享链接、提取码、文件清单或网盘凭证。
- 转存、确认入库和驳回请求均须携带当前详情的 `expectedStatus` 和 `expectedAttemptId`，待审核且无尝试时后者传空字符串。核对使用 `attemptId`。状态或尝试不匹配返回 409，应重新加载并确认。转存、核对、驳回只返回 `id`、`status` 及适用的 `attemptId`、`receivedIds`、`failedIds`、`transferError`，不附带分享凭据。
- 同一类型与 TMDB ID 的其他未驳回投稿或已入库求片只产生 `duplicateTmdb` 提示，不触发 Emby 查询。管理写入后按返回的 `status` 判断进度，不能只看 HTTP 200。`needs_review` 禁止直接重试，核对时只提交本次尝试的条目。详见[状态与恢复](./data-model-reference.md#223-资源投稿与转存尝试)。
- 请求体上限 64 KiB，未知字段拒绝。`400` 参数或分享验证失败，`403` 绑定变化、无权或未开放，`409` 重复投稿、基础分或尝试状态变化，`429` 额度耗尽或限流，`503` 接收账号或配置不可用。提交超时先查询记录，禁止盲目重放。

### 积分查询与入账

- 本人、管理和 Telegram 积分查询共用 `page`、`pageSize`，返回 `userId`、`balance`、`data`、`total`、`page`、`pageSize`、`totalPages` 和 `businessTimezone`。每次请求的余额、总数和本页明细从同一数据库快照读取。无流水时余额为 0，`data` 为空数组。流水中的 `delta` 是本笔合计，`balanceAfter` 是当时余额，`bonusPoints` 不再另外加算。
- 审核详情的 `bonusLimit` 是可追加上限，基础分取受理时的快照。确认时重验权限、尝试及状态，重复确认返回 409，不重复发分。管理写入与审计规则见[运营权限](./role-permissions-and-audit.md#审计与排查)。
- 调账须给出原因和非零整数 `delta`，绝对值最多 1000000。`idempotencyKey` 长 8–100 位，限英文字母、数字、下划线和短横线。同一操作者原样重试返回原流水，同键变更目标、金额或原因返回 409。新调账使用新键。余额不能为负。调账业务校验拒绝返回 400 `invalid_adjustment`，余额越界返回 409 `point_balance_out_of_range`。Web 仅依据这两个 `code` 解锁待核对输入并刷新余额，超时重试使用原键。

### 隐藏库兑换与授权

- 路径及顶层 `libraryId`、`libraryName` 表示包 ID 和包名。目录中 `members` 逐项列出实际 Emby 库，`ownedLibraryIds` 标记其中本人已拥有的库，`projectedExpiresAt` 为本次交易预计到期时间。包的 `configVersion` 从 1 起，每次保存递增，独立于个人授权 `version`。
- 个人目录返回 `data/balance/enabled/eligible/durationDays/businessTimezone/syncStatus`。授权时间已到、回收尚未入队时，个人目录和管理端授权记录的 `syncStatus` 为 `awaiting_expiry`。`included` 表示基础套餐覆盖全包，禁止兑换和续期。套餐仅覆盖部分或其他包已覆盖时仍可原价兑换。`version` 随授权变化，首次兑换传 0。续期按未到期的原期限顺延，过期或撤销后从当前时间起算。
- 会员无资格或全局关闭返回 `403`。价格、周期、配置版本、授权版本变化或余额不足返回 `409`，刷新后重新确认。超时重试沿用原请求标识与参数，`idempotencyKey` 由 8–100 位英文字母、数字、下划线或短横线组成。新兑换回执含授权 ID、包 ID、授权版本、到期时间、`members`、`configVersion`、`pointsPerMonth`、`balanceAfter` 与 `syncStatus`。入账后同步失败只重试 Policy。
- 隐藏库管理接口仅接受超级管理员本人 JWT。新建及更新提交 `libraryName`（1–200 字）、`libraryIds`（非空、不重复，排除系统合集库）、`enabled`、`pointsPerMonth`（1–1000000）、`sortOrder`（0–1000000）、`description`（最多 500 字）及 `configVersion`。更新成员时 `confirmedActiveCount` 必须与有效持有人数一致，含 0 人，人数或版本冲突返回 `409`。停售保留未到期授权。历史用户导入分组模板时，预览返回 `excludedLibraryIds`，应用时重新排除个人解锁库。
- 兼容未携带配置版本的旧客户端。原格式 PUT 仅允许首次配置旧单库或更新版本 1 的原单库。旧格式兑换仅允许版本 1 的原单库。新建的包即使只有一个成员也需携带版本。已完成的旧交易按原参数与幂等键重放，返回原交易快照。

### 缺集分类与复核

- 明细和聚合列表省略 `category` 时不限制分类。指定分类时只查未收口工单。`ACTIONABLE` 为 Web 默认待补范围，包含 `MIDDLE`（中间）、`TAIL`（末尾）和 `UNKNOWN`（未分类）。也可分别筛选这三类或选择 `COMPILATION`（疑似合集）、`NUMBERING`（疑似编号异常）、`REVIEW`（待复核）。`sort=priority` 将中间缺集排在前面，聚合列表按剧排序。
- 两种列表顶层的 `categoryCounts` 先应用状态、关键词和播出日期等条件，再统计未收口工单，不受当前分类或分页限制。`ACTIONABLE` 是合计项，不能与组成项重复累加。列表 `data` 和总数按所选分类返回。
- 工单包含 `category`、`categoryReason`、`reviewDecision` 和库存信息 `inventoryCount`、`maxEpisode`、`airedThrough`、`runtimeMinutes`。[字段语义](./data-model-reference.md#2181-mediagap缺集工单)区分收录数量、最大集号和已播进度。
- `POST /api/v1/admin/media-gaps/:id/review` 传入 `decision` 和所选工单的 `expectedUpdatedAt`（RFC3339）。`CONFIRM` 确认疑似合集或编号异常，`RESTORE` 按最大收录集号恢复为中间或末尾缺集，缺少最大集号时恢复为未分类。操作仅涉及同 TMDB ID、同季、同类的未收口工单，范围不限于页面上可见的集数，不改变搜索和下发状态。
- 运营仅可对当前工单执行 `RESTORE`，不联动同季其他工单。复核成功返回 `data.updatedCount`。分类或复核参数无效返回 400，工单不存在返回 404，状态或版本冲突返回 409，刷新后再复核。

## 5. 内部服务路由（InternalAuth 中间件，Bot 调用）

内置 `ember-web` nginx 对 `/api/v1/internal/` 返回 404，这组路由只在容器内网由 Bot 直连 `ember-api` 访问。

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/internal/telegram/join-request/create` | Bot 提交 `chatId`、`telegramUserId`、`telegramUsername`、`telegramDisplayName`、`updateId`、`requestedAt`（Unix 秒）、`isPremium`。仅新的待投递申请返回一次性 `token`、`timeoutSeconds` 与 `requireInitData`，重复事件不重发 |
| POST | `/api/v1/internal/telegram/join-request/delivery` | 传 `id`、`telegramUserId`、`delivered`，成功时传 `privateMessageId`。仅成功投递后开始验证倒计时，失败留待人工核对 |
| POST | `/api/v1/internal/telegram/join-request/confirm` | 普通网页验证后凭 `id`、实际点击者 `telegramUserId` 和原私聊 `privateMessageId` 确认申请，返回 `data.status` |
| POST | `/api/v1/internal/telegram/join-request/member` | 传 `chatId`、`telegramUserId`、`updateId`、`eventAt`（Unix 秒）、`joined`、`viaJoinRequest`、`actorTelegramId`、`actorIsBot`。按 `data.skipVerification` 和 `data.welcome` 决定是否跳过群内验证及发送欢迎 |
| POST | `/api/v1/internal/telegram/join-request/check` | Bot 执行审批前回查 `verificationId`、`chatId`、`telegramUserId`、`action`（`approve` 或 `decline`）。仅 `data.allowed=true` 才能操作 Telegram，见[申请流程](./bot-architecture-reference.md#入群申请与直接入群) |
| POST | `/api/v1/internal/telegram/group-verify/create` | 创建直接入群验证单。Bot 同步 `eventAt`（Unix 秒）和 `updateId`，区分同秒内乱序到达的旧申请与新成员事件，兼容旧客户端省略两项 |
| POST | `/api/v1/internal/telegram/group-verify/resolve` | 按钮放行携带 `id`、`chatId`、`promptMessageId`、`status=manual_passed` 与操作者身份。仅更新匹配且未到期的待验证单，失效返回 409。自动清理与退群沿用原合同 |
| POST | `/api/v1/internal/telegram/group-verify/ban` | 二次确认后提交 `verificationId`、`chatId`、`promptMessageId`、`adminTelegramId`、`operatorOnly`、`operatorName`。目标取自验证单。成功返回 `data.updated=true`，无权 403，验证单失效或不匹配 409，未确认 Bot 封禁成功 502 |
| GET | `/api/v1/internal/telegram/points` | 按 `telegramId` 当前绑定查询本人余额与分页流水 |
| GET | `/api/v1/internal/telegram/resource-submissions` | `telegramId` 按当前绑定查会员投稿、额度及 `userId`，支持 `page`、`pageSize` |
| POST | `/api/v1/internal/telegram/resource-submissions` | 携带实际发送者 `telegramId` 与草稿绑定的 `userId`，按同一投稿服务确认分享与基础分。标题可由分享补齐，类型默认 `other` |
| GET | `/api/v1/internal/admin/permissions` | 按 `adminTelegramId` 查询当前授权，可传 `targetTelegramId` 预检群管目标，见 [Bot 管理合同](./bot-architecture-reference.md) |
| GET | `/api/v1/internal/admin/approval-recipients` | 合并独立审批名单与有效运营绑定，去重后返回 `data` |
| POST | `/api/v1/internal/admin/action-denied` | 上报 Bot 本地拒绝的管理操作 |
| POST | `/api/v1/internal/admin/group-action-failure` | 上报群管外部调用失败，不触发重试 |
| PUT | `/api/v1/internal/subscriptions/:id/approve` | 审批通过，查询参数 `adminTelegramId` 指定实际操作者 |
| PUT | `/api/v1/internal/subscriptions/:id/reject` | 审批拒绝，查询参数 `adminTelegramId` 指定实际操作者，请求体必须携带 `reason` |
| GET | `/api/v1/internal/settings/:key` | 仅允许读取已注册、允许内部访问的非敏感配置。七项投稿及隐藏库配置返回 403，未知 key 返回 404 |
| GET | `/api/v1/internal/media/stats` | 读取内部媒体统计（Bot 复用；`data` 字段使用 `movieCount/seriesCount/episodeCount`） |
| GET | `/api/v1/internal/tmdb/search?query=&type=` | Bot 使用的 TMDB 搜索代理（InternalAuth，服务端缓存；响应 `{data,total}`） |
| GET | `/api/v1/internal/tmdb/tv/:id/seasons` | Bot 使用的 TMDB 剧集季列表代理（InternalAuth，服务端缓存） |
| POST | `/api/v1/internal/telegram/bind` | Bot 校验并绑定账号；同一 `telegramId` 15 分钟内失败 5 次后返回 `429` + `Retry-After` |
| POST | `/api/v1/internal/telegram/info` | Bot 查询账号信息 |
| POST | `/api/v1/internal/telegram/redeem` | Bot 兑换续期码 |
| POST | `/api/v1/internal/telegram/reset-password` | Bot 重置账号密码 |
| POST | `/api/v1/internal/telegram/subscribe` | Bot 创建求片订阅 |
| POST | `/api/v1/internal/telegram/subscriptions` | Bot 查询绑定用户的求片订阅分页列表 |
| DELETE | `/api/v1/internal/telegram/subscriptions/:id` | Bot 原子取消绑定用户本人的 PENDING 订阅 |
| POST | `/api/v1/internal/telegram/subscriptions/:id/resubmit` | Bot 为绑定用户本人的 REJECTED 订阅补备注重提 |
| POST | `/api/v1/internal/telegram/media/latest` | Bot 查询最近入库条目（校验已绑定，支持 Movie/Series） |
| POST | `/api/v1/internal/telegram/profile/analytics` | Bot 查询绑定用户近 7d/30d 观看画像 |
| POST | `/api/v1/internal/telegram/rankings/latest` | Bot 主动查询最新一期日榜/周榜 |
| POST | `/api/v1/internal/telegram/payments/plans` | Bot 查询绑定用户当前分组可购方案列表 |
| POST | `/api/v1/internal/telegram/payments/checkout` | Bot 为绑定用户生成 Stripe Checkout 支付链接 |
| POST | `/api/v1/internal/telegram/server-info` | Bot 查询 Emby 地址、用户名及个人 115 只读脱敏摘要 |
| POST | `/api/v1/internal/telegram/media-libraries` | Bot 查询绑定用户媒体库偏好 |
| PUT | `/api/v1/internal/telegram/media-libraries/:libraryId/toggle` | Bot 切换单个媒体库显示状态 |
| DELETE | `/api/v1/internal/telegram/media-libraries/preferences` | Bot 按当前套餐和有效个人授权恢复媒体库默认偏好 |
| POST | `/api/v1/internal/telegram/media-libraries/order` | Bot 按 `telegramId` 读取用户首页媒体库顺序 |
| PUT | `/api/v1/internal/telegram/media-libraries/order` | Bot 按 `telegramId` 保存完整顺序（`{telegramId, libraryIds}`，集合不一致 `400`，Emby 不可用 `503`） |
| POST | `/api/v1/internal/telegram/reject-request/enqueue` | Bot 入队拒绝待确认记录（请求体必须携带 `chatId`、`adminUserId`、`subscriptionId`） |
| POST | `/api/v1/internal/telegram/reject-request/peek` | 非破坏读取同一 `chatId + adminUserId` 最近点击的未过期记录，直接返回现有记录字段；无记录 404 |
| POST | `/api/v1/internal/telegram/reject-request/complete` | 提交 `pendingRequestId/chatId/adminUserId/reason`，事务内完成拒绝；返回 `subscriptionId/status/changed/rejectReason`，终态重放不重复通知 |
| POST | `/api/v1/internal/telegram/reject-request/pop` | 旧 Bot 升级过渡入口，仍弹出并删除记录；所有旧 Bot 退出且无需回滚后移除，新 Bot 禁止调用 |
| GET | `/api/v1/internal/admin/sessions` | Bot 管理员查询当前 Emby 实时播放会话（校验 `adminTelegramId`） |
| GET | `/api/v1/internal/admin/status` | Bot 管理员查询系统概览、待审核订阅与 Emby 连通性（校验 `adminTelegramId`） |
| POST | `/api/v1/internal/admin/users/search` | Bot 管理员或获授权的运营查询用户脱敏摘要（最多 5 条），运营只按用户名搜索 |
| POST | `/api/v1/internal/admin/users/:id/extend` | Bot 管理员延长指定用户有效期并记录审计日志 |
| PUT | `/api/v1/internal/admin/users/:id/emby-access` | Bot 管理员或获授权的运营禁用或恢复普通用户 Emby 访问，运营须提交 `reason` |
| POST | `/api/v1/internal/admin/users/:id/reset-password` | Bot 管理员重置普通用户密码并返回一次性临时密码（禁止重置管理员） |
| GET | `/api/v1/internal/admin/plan-groups` | Bot 管理员查询可选套餐分组列表（供 `/gencode` 使用） |
| POST | `/api/v1/internal/admin/redemption-codes` | Bot 管理员生成单张兑换码（`maxUses=1`） |
| POST | `/api/v1/internal/admin/devices/logout/:deviceId` | Bot 管理员强制注销设备并写入 `device_actions` 审计（已离线按幂等成功返回） |

## 6. API 响应格式约定

- **列表**：`{data: [], total, page, pageSize, totalPages}`
- **单个对象**：直接返回对象或 `{user: object}`
- **成功操作**：`{message: "xxx"}`
- **错误**：`{error: "xxx"}`（400/401/404/500）
- **字段命名**：camelCase

## 分组权益合同补充（2026-10-04）

`GET /api/v1/admin/users` 支持两个独立分组条件：`planGroup` 保持按已应用当前组过滤（NULL 归入默认组）；`entitlementGroup` 查询持有权益，只有 `permanent` 且无到期时间，或 `duration` 且到期时间严格晚于检查时刻才匹配。到期、已撤销权益不匹配，非当前组的有效权益可匹配。空值不限制，两个条件同时提供时取交集；分组 key 统一去空格、转大写，格式非法返回 400，不存在的 key 返回空列表。仍返回 `data/total/page/pageSize/totalPages`，不会因多条权益重复用户或计数，不会触发到期回退和外部同步。

| 方法 | 路径 | 权限与合同 |
| --- | --- | --- |
| GET | `/api/v1/user/entitlements` | 普通用户本人；返回 `{data,businessTimezone}`，逐项 `userId/planGroup/planGroupName/validityType/expiresAt`，包括仍保留的过期项 |
| GET | `/api/v1/admin/users/:id/entitlements` | 管理员查看指定用户权益，同一列表结构 |
| POST | `/api/v1/admin/users/:id/entitlements` | `operationId`（重试复用）、`planGroup`、`action=set\|extend\|revoke`；extend 提交正整数 `days`，set 提交 `validityType` 与限时 `expiresAt`；永久不填期限 |
| PUT | `/api/v1/admin/plan-groups/ranks` | `{ranks:{分组key:等级}}`，完整唯一非负整数映射；校验通过后保存并重算用户，不校验分组间媒体库包含关系 |
| POST | `/api/v1/admin/payments/:id/resolve` | `{resolution:external_refund\|compensation,note,benefits?}`；退款只记录外部结果，补偿原子发放，已收口重复请求不重发 |

套餐接口使用唯一 `planGroup`、显式 `validityType` 和 `days`；`duration` 的天数为正整数，`permanent` 天数规范化为 0。创建必填分组和类型；编辑按合并后的字段校验。商品查询响应的 `planGroupName` 为当前分组名称，不修改订单快照。用户套餐列表仍使用 `data`，同一目录/价格附 `purchasable/purchaseReason`，不按当前组过滤。Profile 增加 `resourceAccessGranted`；`isExpired` 表示本地重算后的无权益状态，不是前端实时到期计算。

管理员权益设置的无偏移时间 `YYYY-MM-DD HH:mm:ss` 按 `CRON_TIMEZONE` 解析，也接受带偏移 RFC3339；权益列表的 `businessTimezone` 用于输入标签及显示，不使用浏览器时区猜测。支付记录增加权益快照、`paidAt`、人工原因和处理结果；新状态 `paid_review/resolved` 与 `completed` 一样阻止重复付款发放。

商品创建/编辑明确拒绝旧 `benefits` 参数（包括空数组与 null）；支付历史及人工补偿仍使用多项快照。用户编辑接口仅提交 `planGroup` 时表示将当前组权益迁到目标组，保留原期限和状态；目标已持有返回 409，原组无权益返回 400，用户持有多条权益而换组后存在未配置权益等级的分组时返回 400，同组重试不重复迁移。仍需新增、延长或撤销权益时使用权益接口。编辑当前组期限可提交 `expiresAt`（RFC3339 或按 `CRON_TIMEZONE` 解释的 `YYYY-MM-DD HH:mm:ss`），设永久提交 `clearExpiresAt=true`；两者不能同时提交。用户中心将换组与改期限分开保存，继续保留单独换组的期限迁移语义。

### 兑换码权益有效期合同（2026-10-05）

创建、批量创建、编辑兑换码均接收 `validityType`（`duration` / `permanent`）。兼容未传类型的旧请求，按 `duration` 处理；限时要求 `defaultDays > 0`，永久要求 `defaultDays=0`，非法组合返回 400。`registrationPlanGroup` 继续表示新老用户统一获得的权益分组，`expiresAt` 仅表示码本身的截止时间。

兑换码列表与校验响应、兑换历史增加 `validityType`。用户兑换及 Telegram Internal 兑换成功响应同样携带 `validityType`：永久返回 `days=0/expiresAt=null` 和永久权益提示；限时仍返回所兑换组的新期限。列表仍使用 `data`。历史记录保存实际兑换时的类型，编辑或删除码不改变已授予权益和历史显示；旧历史迁移为 `duration`，不从当前码反推。


### 编辑用户合并延期（2026-10-05）

`PUT /api/v1/admin/users/:id` 增加可选 `extendDays`（正整数）与 `operationId`（延期时必填，最多 64 字符）。延期与邮箱/账号状态编辑在同一用户行锁事务内提交，复用权益审计键保证同一用户同一操作号不重复累加。不得同时提交 `planGroup`、`expiresAt` 或 `clearExpiresAt=true`；不传期限字段即保持原权益。原独立延期 API 保留兼容，仅移除用户列表上的独立按钮。永久已拥有或分组配置不可用沿用权益服务的拒绝规则，返回 400，失败不部分保存资料。

## 观看保号接口补充

- 既有分组创建/更新与列表 DTO 增加 `watchRetentionEnabled/watchRetentionDays/watchRetentionMinMinutes`；更新省略字段保留原值，重复保存不重置周期，非法组合返回 400。
- 既有用户权益列表保持 `{data,businessTimezone}`，各项新增 `isCurrent`、可选 `watchRetentionStartedAt/watchRetentionInvalidatedAt`；开启保号时返回 `watchRetention: {days,minMinutes,state,firstCheckAt?}`。`state` 为 `waiting/grace/checking/invalidated/expired/suspended`，不由前端推算资格。
- Internal API 权益摘要增加可选 `watchRetentionInvalidatedAt`，Bot 不再把失效的永久权益展示为永久可用。未新增 Bot 命令或通知。
