# 角色权限与操作审计

查某个菜单能否使用，先看角色和入口，再按权限点核对接口、数据范围及目标。本文记录仓库当前合同。排查旧版本时先核对部署版本与文末变更记录。

## 角色和入口

| 身份 | Web 个人入口 | Web 管理入口 |
| --- | --- | --- |
| 普通会员 `role=user` | 概览、账号中心、我的画像、订阅管理、积分中心、追剧日历、播放排行榜、播放记录、续费中心 | 无 |
| 运营管理员 `role=user` 且 `isOperator=true` | 与普通会员相同，个人求片仍消耗本人额度，续费中心仍可查询本人支付、兑换记录 | 仅下表所列管理动作 |
| 超级管理员 `role=admin` | 共用个人入口，续费中心与积分中心只向会员展示 | 可使用全部管理模块，仍须满足具体业务条件 |

套餐、分组、有效期和观影权益不授予管理权限。超级管理员本人登录后在用户中心任免运营，调用 `PUT /api/v1/admin/users/:id/operator` 指定布尔值 `isOperator`，目标须是会员。任免不改套餐、额度和有效期。

登录和 `GET /api/v1/profile` 返回身份信息。API 每次校验 JWT 时重读账号状态与 `users.is_operator`，撤权后旧会话的下一次管理请求即受限，符合登录条件的会员仍可自助。Web 通过 `authStore.can()` 检查权限点，菜单、快捷搜索、路由、Tab、按钮和请求必须一致。

## 运营权限点与管理接口

下表路径统一省略 `/api/v1/admin`。普通会员无权直调，超级管理员可以访问。运营须同时通过 [RequirePermission](../../services/api/internal/middleware/permission.go)、[动作白名单](../../services/api/internal/services/permission/policy.go)和具体业务校验。未列出的管理动作默认不开放给运营。完整管理接口见 [API 端点目录](./api-endpoint-catalog.md)与[路由注册](../../services/api/internal/app/routes.go)。

| 菜单或功能 | 权限点 | 方法与路径 | 运营可用范围 |
| --- | --- | --- | --- |
| 用户中心 | `user.read` | `GET /users`、`GET /users/:id`、`GET /users/:id/entitlements` | 按用户名搜索，查看脱敏资料与权益 |
| 用户中心 | `user.toggle` | `PUT /users/:id/toggle` | 启停普通会员，必填原因 |
| 用户中心 | `user.embyAccess` | `PUT /users/:id/emby-access` | 禁用或恢复普通会员 Emby 访问，必填原因。可解除他人设置的人工限制，最终访问仍受权益约束 |
| 用户中心 | `user.syncRetry` | `POST /users/:id/emby-policy-sync/retry` | 仅重试普通会员已有的失败同步 |
| 计费中心 · 付费方案 | `billing.plan.read` | `GET /plans` | 只读 |
| 计费中心 · 套餐分组 | `billing.group.read` | `GET /plan-groups` | 只读，隐藏 115 播放账号 ID 和别名 |
| 计费中心 · 兑换码 | `billing.code.read` | `GET /redemption-codes` | 查看、复制明文兑换码，Bot 默认备注中的 Telegram ID 脱敏 |
| 计费中心 · 兑换码 | `billing.code.create` | `POST /redemption-codes`、`POST /redemption-codes/batch` | 单张与批量发码，允许永久权益和全部可选分组，遵守通用发码校验 |
| 计费中心 · 兑换记录 | `billing.redemption.lookup` | `GET /redemptions` | 无筛选时分页查看全部记录，支持用户名模糊查询、兑换码精确查询，显示明文码 |
| 投稿管理 | `submission.review` | `GET /resource-submissions`、`GET /resource-submissions/:id` | 仅本人 JWT。列表不含分享凭据，运营不可读取自己的审核详情 |
| 投稿管理 | `submission.review` | `POST /resource-submissions/:id/transfer`、`POST /resource-submissions/:id/reconcile`、`POST /resource-submissions/:id/reject` | 仅他人投稿，可勾选顶层条目、重试明确失败项、核对接收结果及驳回 |
| 投稿管理 · 入库确认 | `submission.review` | `POST /resource-submissions/:id/approve` | 确认他人投稿已入库，按快照发放基础分，可在限额内追加奖励 |
| 投稿管理 · 积分管理 | `submission.review` | `GET /users/:id/points` | 只读其他会员的余额和流水，查本人走个人入口 |
| 订阅管理 | `subscription.read` | `GET /subscriptions` | 查看全部订阅 |
| 订阅管理 | `subscription.approve` | `PUT /subscriptions/:id/approve`、`PUT /subscriptions/:id/reject` | 审批他人求片 |
| 订阅管理 | `subscription.dispatch` | `PUT /subscriptions/:id/redispatch`、`POST /subscriptions/:id/manual-search`、`POST /subscriptions/:id/manual-dispatch` | 重试、搜索与手动下发，服务端按当前搜索结果核验候选 ID |
| 订阅管理 | `subscription.ingest` | `PUT /subscriptions/:id/ingest` | 标记他人订阅已入库 |
| 媒体质量 | `mediaQuality.read` | `GET /media-quality/libraries`、`GET /media-quality/libraries/:libraryId`、`GET /media-quality/libraries/:libraryId/groups/:groupId/details`、`GET /media-quality/posters/:itemId` | 读取已有报告、明细和海报，不触发扫描 |
| 缺集管理 | `mediaGap.read` | `GET /media-gaps`、`GET /media-gaps/grouped`、`GET /media-gaps/scan-status` | 查工单、分组及扫描状态 |
| 缺集管理 | `mediaGap.scanSeries` | `POST /media-gaps/scan` | 指定单个正整数 TMDB ID 扫描或重扫已收录季，包括完结剧。运营不能触发全库或 `stockOnly` 扫描 |
| 缺集管理 | `mediaGap.dispatch` | `POST /media-gaps/:id/search`、`POST /media-gaps/:id/dispatch` | 搜索和下发，按工单快照核验候选 ID |
| 缺集管理 | `mediaGap.review` | `POST /media-gaps/:id/ignore`、`POST /media-gaps/:id/review` | 忽略或恢复单条工单 |
| 设备管理 | `device.read` | `GET /devices`、`GET /devices/stats`、`GET /devices/actions`、`GET /devices/blacklist` | 查看 IP 脱敏的列表、统计、操作记录和黑名单，隐藏 Bot 操作者身份信息 |
| 设备管理 | `device.logout` | `POST /devices/logout/:deviceId` | 按实际关联账号校验后注销单台设备 |
| 115 车位 | `p115Seat.read` | `GET /p115-seats` | 本人登录查询车位 |
| 115 车位 | `p115Seat.end` | `POST /p115-seats/:id/end` | 本人登录，填写原因，限本人未参与车队中的普通乘客 |
| Telegram 群管 | `telegram.keyword.manage` | `GET /telegram/keyword-rules`、`POST /telegram/keyword-rules`、`PUT /telegram/keyword-rules/:id`、`DELETE /telegram/keyword-rules/:id` | 维护关键词回复 |
| Telegram 群管 | `telegram.verification.read` | `GET /telegram/verifications` | 查看直接入群和入群申请的脱敏记录、来源和状态，不授予申请审批权 |
| Telegram 群管 | `telegram.ban.manage` | `GET /telegram/group-bans`、`POST /telegram/group-bans/:id/unban` | 查看封禁名单，核验目标后解封 |

## 运营不能执行的管理动作

- **账号与权益**。禁止管理自己、其他运营和超级管理员。用户列表与详情对各类账号统一隐藏完整邮箱及 Telegram ID。设备、车位、群管和同步重试按实际关联目标检查。不可新建、编辑、删除账号，重置密码，延期，手工调整权益，任免运营，套用当前策略或处理批量同步。
- **计费**。支付记录、订单处理、方案和分组写入、媒体库授权与策略模板管理均不开放。即使知道用户或订单 ID，也不能查管理端支付记录。禁止编辑或删除兑换码。明文码可用于兑换，不得写入日志、排障截图、审计摘要和文档示例。
- **订阅与媒体**。禁止自审、通过手动下发或重试绕过自审限制、给本人订阅标记入库、后台删除订阅。禁止查看后台用户画像、发起媒体质量扫描、缺集全库扫描或存量专用重试、整季复核、批量处置或删除缺集工单。
- **播放中心**。运营无权访问实时会话、用户画像总览与详情、播放历史。`GET /sessions`、`GET /playback-profiles`、`GET /users/:id/profile` 和 `GET /playback-history` 均要求 `AdminOnly`。个人播放记录、我的画像和独立设备管理权限不变。
- **系统管理**。禁止维护设备黑名单、批量注销、整队关闭共享、管理 115 账号或播放转存任务。无操作审计、系统设置、Telegram 接入和入群配置、全局媒体库设置、日历强制同步、排行榜管理及手动定时任务权限。

## API Key 与 Telegram

**Admin API Key** 用于管理接口，不能代替个人登录或 Internal API 服务认证。`AdminOnly` 接受超级管理员 JWT 和全局 Admin API Key，后者仍可查询管理端支付记录、处理订单和管理兑换码。需要本人登录时额外校验 `AdminSessionOnly` 或处理器内等价检查。

- 任免运营、查看操作审计、管理 API Key、115 账号、播放转存任务和关闭整队仅允许超级管理员本人登录。创建或修改套餐分组时，只要指定 `p115SeatHostEnabled`，也须超级管理员本人登录。
- 会员及运营只能绑定本人播放账号。系统源账号和公共播放账号仅限超级管理员本人操作，拒绝共享 Key。扫码按个人或管理身份、用户和同一 JWT 隔离。管理端发起、确认、取消、完成或失败的轮询及创建目录接入审计。成功的中间轮询不记写审计，越权拒绝仍记录。不得记录二维码、会话标识、确认值或凭证。
- 投稿审核、积分查询及调账拒绝共享 Key。`POST /api/v1/admin/users/:id/points/adjust` 只允许超级管理员本人操作。运营不能调账或覆盖投稿基础分。资源投稿配置仅超级管理员本人可见、可写。运营不能选择接收账号、修改目录或浏览源盘。
- 会员（含运营）可在个人积分中心查看兑换包目录、兑换新包或续期已购包。投稿管理的「兑换包管理」与「兑换包授权」只接受超级管理员本人 JWT。`GET /api/v1/admin/hidden-libraries`、`POST /api/v1/admin/hidden-libraries`、`PUT /api/v1/admin/hidden-libraries/:libraryId`、`GET /api/v1/admin/hidden-library-grants` 和 `POST /api/v1/admin/hidden-library-grants/:id/revoke` 均不向运营和 API Key 开放。
- 车位查询和单人退车同时要求 JWT 和对应权限点，允许运营本人登录，排除 API Key。`AdminSessionOnly` 单独使用只检查凭证类型。

**Telegram** 通过 [Internal API](./bot-architecture-reference.md#运营授权与审计) 按实际发送者校验。服务认证、Telegram 群管理员、Bot 全局管理员、独立审批人和 Ember 运营分别判定。

- **入群申请**。申请人只能通过本人 Mini App 验证，或通过普通网页验证后在本人原私聊消息上确认。申请阶段不在群内展示放行、封禁按钮，也不提供 Ember 审批接口给登录用户或 Admin API Key。人工批准或拒绝使用 Telegram 原生权限。运营身份、超级管理员身份和订阅审批资格均不授予 Telegram 审批权。Bot 的申请事件及审批前回查只接受内部服务认证。排查自动审批时按验证单状态、事件时间和脱敏日志核对，不把自动动作记为人工管理操作。
- 直接入群提示的放行和封禁按钮按实际点击者校验，仅配置群的群主、群管理员、Bot 配置管理员或具备 `telegram.ban.manage` 的有效运营可操作。运营不能处理本人、其他运营或超级管理员。封禁需同一人在同一消息上 10 秒内二次确认。API 以验证单为审计目标，成功后验证记录为 `manual_banned`，封禁名单来源为 `verify_manual`，可从名单手动解封。
- 配置群内的匿名管理员可以群身份执行 `/ban` 和 `/unban`。封禁、解封记录和操作审计显示「群匿名管理员」。审计保留 `telegram` 角色和脱敏占位 ID，无法区分具体管理员。此授权不延伸至回调按钮或其他管理命令。
- 私聊投稿及积分查询按发送人当前绑定处理，与 Web 共用本人投稿额度、余额与积分流水。运营的投稿审核权限仅适用于 Web 管理接口。
- 已绑定且账号启用、无需强制改密的运营可在 Bot 查询脱敏用户信息、填写原因后调整 Emby 访问、审批订阅及执行授权群管动作。关键词在 Web 维护。旧按钮和多步回复在执行时重验，群管检查关联目标。
- 审批名单为空时回退至配置管理员，再合并合格运营。撤销运营不撤销独立审批资格。审批人兼任运营时仍不能自审。
- Bot 的系统状态、会话、用户延期、密码重置、快捷发码及设备注销等管理操作由 [Internal Admin](../../services/api/internal/handlers/internal_admin.go) 核验 `TELEGRAM_ADMIN_CHAT_ID`。仅有 Web 运营发码权限不能通过 Bot 发码。

## 审计与排查

缺集扫描以 `ScanMediaGaps` 记录启动请求，已受理为 `accepted`。`MediaGapScanResult` 记录后台终态，部分或全部失败均记 `failed`，完整查询未找到该剧仍为 `success`。按操作者、目标和 `traceId` 关联两条记录。目标为 TMDB ID 或全库标识 `all`。

超级管理员本人从「操作审计」进入 `GET /api/v1/admin/operation-logs`，按操作人、动作、目标、结果和业务日期筛选。业务日期使用 `CRON_TIMEZONE`。记录保存在 `admin_operation_logs`，无手动删除和自动清理入口。

- [审计中间件](../../services/api/internal/middleware/operation_audit.go)覆盖管理写入与已认证的越权拒绝，来源区分 `web`、`api_key`、`bot`。日常查询、查看或复制兑换码、个人自助和自动任务不记管理写审计。前端仅隐藏入口并未请求 API 时也不会产生服务端拒绝记录。
- [审计结果](../../services/api/internal/services/audit/service.go)区分 `success`、`accepted`、`failed`、`denied`。受理后仍需核对执行结果。审批与 MoviePilot 下发、本地访问状态与 Emby 策略同步分别看，必要时用 `traceId` 关联排障日志。
- 任免运营、管理端单张和批量发码、获授权的 Bot 发码、投稿入库发分及人工调账，成功记录与业务写入同事务。审计写入失败时相应业务回滚。其他已执行的外部动作遇到审计写入失败，只记录排障日志，不自动重放。
- 转存、核对及驳回分别查 `TransferResourceSubmission`、`ReconcileResourceSubmission`、`RejectResourceSubmission`。按投稿 ID 关联转存尝试及结果，分享链接和提取码不得进入审计。核对成功不代表已入库。
- 确认入库发分查 `ApproveResourceSubmission`，人工调账查 `AdjustUserPoints`。按 `pointDetails.ledgerId` 对照积分流水，核对目标用户、变动额、变动后余额。发分同时记录基础分与额外奖励，包含零奖励。调账原样重放复用原成功审计。
- 新建兑换包、编辑配置和提前撤销授权分别查 `CreateHiddenLibrary`、`SaveHiddenLibrary` 和 `RevokeHiddenLibraryGrant`。运营查询他人流水可核对扣分，响应省略兑换详情 `redemption`。本人兑换与续期查积分流水，到期回收查授权状态与 Policy 同步任务。
- 发码审计的可选 `issueDetails` 包含数量 `count`、分组 `registrationPlanGroup`、权益类型 `validityType`、天数 `defaultDays`、使用次数上限 `maxUses`、兑换截止时间 `expiresAt` 和内部 ID 列表 `codeIds`。批量发码可用任一内部 ID 筛选整批记录。失败仅写可确认的参数和安全错误摘要，禁止记录明文码、备注和原始错误。

| 现象 | 核对顺序 |
| --- | --- |
| 菜单或 Tab 缺失 | 对照 `/profile` 的 `role`、`isOperator`、`permissions` 与[导航和快捷搜索](../../services/web/src/constants/consoleNavigation.ts)，检查 API 与 Web 版本是否一致 |
| 页面能打开但请求失败 | 401 检查会话，403 `permission_denied` 检查权限和凭证类型并刷新身份，目标受保护时检查关联账号、车队参与关系或订阅归属 |
| 兑换记录为空 | 清空筛选回到第一页，确认请求为管理端 `/redemptions`。核对用户名模糊、兑换码精确匹配和实际返回的 `data`。旧版本可能仍要求指定用户 |
| 撤权后 Bot 仍可操作 | 核对实际发送者、账号状态、Telegram 绑定和独立授权。确认旧按钮执行时经过当前 API 鉴权 |
| 找不到发码记录 | 超级管理员从兑换码列表复制码下方的内部 ID，粘贴到操作审计的「操作对象」。选择单张或批量生成时分别精确匹配，输入动作片段可模糊搜索。核对业务时区、来源与结果。旧批次仅记录首张 ID，查看或复制没有审计记录。继续查[部署排障手册](../runbooks/deployment-troubleshooting.md#运营管理员与操作审计) |

## 变更记录

| 基线 | 权限变化 |
| --- | --- |
| `2f8a3264` | 引入运营动作白名单、任免、目标保护与操作审计。初始计费权限包括限定范围查询支付和兑换记录 |
| `3390d3c7`、`35614c46` | 增加车位查询、单人退车与套餐分组车主资格控制，隔离整队关闭和账号管理 |
| 计费权限调整 | 新增明文查码、单张和批量发码，放开全量兑换记录，移除运营管理端支付查询。发码支持按内部 ID 追溯 |
| 播放权限调整 | 收回运营的实时会话和播放历史查询，整个播放中心仅超级管理员可进入 |
| 投稿与转存 | 增加会员投稿、运营审核他人投稿以及本人 JWT 限制。源账号配置仍仅超级管理员本人可写 |
| 入库与积分 | 运营可确认他人投稿入库并发分、查其他会员积分，调账仅超级管理员本人可用。Bot 仅查询本人积分 |
| 隐藏库 | 会员可兑换与续期。Bot 只打开个人 Mini App。配置、授权查询和提前撤销限超级管理员本人 |
| 隐藏资料库兑换包 | 新建、修改成员与查看持有人限超级管理员本人。运营的投稿审核权限不包含兑换包管理 |
| 115 账号绑定 | [扫码与目录创建](./api-endpoint-catalog.md#115-账号绑定)沿用本人及系统账号权限，运营的车位管理权限不授予代绑能力 |
| Telegram 入群申请 | 沿用 `telegram.verification.read` 查看脱敏申请状态，不新增运营权限。`telegram.ban.manage` 不允许代申请人确认或处理申请 |

后续变更同步维护上表及涉及的菜单、接口、目标、字段、凭证类型与审计规则。验收覆盖普通会员直调、运营允许与拒绝、撤权后旧会话和旧按钮、超级管理员与 API Key 的差异。架构背景见[运营管理员与操作审计](../system-architecture.md#运营管理员与操作审计)。
