# Ember Bot 架构参考

> 本文档承接 Ember Telegram Bot 当前的运行模式、通信边界、端点、命令处理器和环境变量语义。
> Bot 与 API 之间的服务边界、错误语义和链路约束仍应结合 `docs/system-architecture.md` 的高层说明一起理解。

## 1. 技术栈

- Python 3.11 + python-telegram-bot（支持 `webhook` / `polling` 双模式，默认 `webhook`）
- FastAPI 作为 HTTP 服务器（接收 API 通知；`webhook` 模式下同时接收 Telegram Webhook）
- 与 Go API 通过 `X-Internal-Secret` 双向通信

## 2. 通信模式

```
用户操作 → Go API → BotNotifier（火忘式 POST）→ Bot FastAPI → Telegram Bot → 发送消息
Telegram 用户操作 → Telegram → Bot Webhook → Bot 处理 → 调用 Go Internal API → 返回结果
```

`polling` 模式下第二条链路改为：

```
Telegram 用户操作 → Telegram → Bot Polling → Bot 处理 → 调用 Go Internal API → 返回结果
```

### 2.1 日志链路 traceId

Bot 的每条日志行末带 `traceId=<id>`，没有链路时为 `traceId=-`（启动期、polling 租约续租、webhook 注册重试）。同一个值经 `X-Request-Id` 在 API 与 Bot 之间传递，两端日志可以用它串联。

- **Telegram update**：`polling` 模式下每个 update 生成一个 traceId；`webhook` 模式下沿用该次 HTTP 请求的 traceId，访问日志与 update 处理日志相同
- **HTTP 请求**：只有带正确 `X-Internal-Secret` 的 `/notify/*`、`/internal/*` 请求才采用 API 传入的 `X-Request-Id`（需匹配 `^[A-Za-z0-9._-]{1,64}$`）；其余请求（含 `/telegram/webhook`）一律生成 16 位小写十六进制值
- **调用 Internal API**：`api_client` 把当前 traceId 放进 `X-Request-Id`；当前没有 traceId 时不发送，由 API 生成
- **API 发起通知**：请求派生的审批、注册等异步通知继承请求 traceId，定时提醒沿用当轮任务标识。`requestId=bot-notify-N` 仅用于区分发送次数
- **派生任务**：update 处理中用 `asyncio.create_task` 派生的任务（延迟删除消息、群菜单同步）继承该 update 的 traceId

## 3. Bot 端点

| 端点 | 用途 |
|------|------|
| `GET /health` | 健康检查 |
| `POST /telegram/webhook` | Telegram Webhook 入口 |
| `POST /notify/subscription` | 接收新订阅通知 |
| `POST /notify/registration` | 接收新注册通知 |
| `POST /notify/user-disabled` | 接收用户自动禁用通知（观看保号失效 / 权益到期，发往管理员目的地） |
| `POST /notify/payment` | 接收支付成功通知 |
| `POST /notify/ranking` | 接收排行榜通知 |
| `POST /notify/expiry-reminder` | 接收限时权益到期预警私聊通知（返回 `{ok, sent, errorCode?}`） |
| `POST /notify/resource-submission` | 私聊投稿人，告知审核结果和到账积分或驳回原因 |
| `POST /notify/hidden-library-expiry` | 私聊提醒本人隐藏库授权即将到期 |
| `POST /notify/retention-reminder` | 接收观看保号临检预警私聊通知（返回 `{ok, sent, errorCode?}`） |
| `POST /notify/media-gap-summary` | 接收缺集扫描新增摘要并推送管理员（零新增静默） |
| `POST /notify/device-risk` | 接收设备异常告警并向管理员推送带短 token 一键注销按钮卡片 |
| `POST /notify/p115-account-alert` | 接收 Gateway 发出的 115 账号状态告警：`recipient=admin` 发管理员 Chat，`recipient=owner` 只私聊 `ownerTelegramId`；未知 `event`/`recipient` 或 owner 缺少合法 ID 返回 400，发送失败返回 200 并带 `errorCode` |
| `POST /notify/emby-compensation-alert` | 接收 API 发出的 Emby 补偿任务重试超限告警并发到管理员 Chat；消息含动作、Emby 账号 ID、用户名、已重试次数与入队时间，不含外部错误原文；管理员 Chat 未配置时跳过，发送失败只记日志 |
| `POST /internal/group-verify/join-request` | 用 `verificationId`、`chatId`、`telegramUserId`、`action` 核对并执行申请审批。要求内部密钥和反向回查，成功返回 `ok=true` |
| `POST /internal/group-verify/ban` | 内部密钥认证，按 `chatId` 和 `telegramUserId` 核验当前群与成员身份，单次永久封禁，成功返回 `ok=true` |
| `POST /internal/group-verify/pass` / `expire` | 执行入群验证通过解禁或超时处置 |
| `POST /internal/group-bans/unban` | 后台解除指定成员群封禁 |
| `POST /internal/keyword-rules/refresh` | 刷新群聊关键词自动回复内存缓存 |

排行榜载荷的 `snapshotAt` 为 API 按 `CRON_TIMEZONE` 输出的带 offset RFC3339，Bot 按该时区分量显示“生成于”，不再次套用进程本地时区。日期范围已由 API 转成实际覆盖日期；旧载荷兼容与清理条件见 [Playback Reporting 合同](./playback-reporting-api-contract.md#61-ember-快照存储与展示合同)。可选 `batchId` 用于关联 API / Bot 日志，旧 API 缺失该字段仍可发送。

`POST /notify/ranking` 沿用 Internal Secret 鉴权，群组优先、未配置群组时回退管理员，只尝试发送一次：

| 情况 | HTTP | 返回 |
| --- | --- | --- |
| Telegram 发送调用成功 | 200 | `{ "ok": true, "sent": true }` |
| 群组与管理员均未配置 | 200 | `{ "ok": true, "sent": false, "reason": "chat_not_configured" }` |
| 发送调用报错或超时 | 502 | `{ "ok": false, "error": "ranking_send_failed" }` |

`ok` 表示请求已正常处理，是否发送必须读取 `sent`。失败日志只记录批次、周期和错误类型，不输出敏感异常原文。日榜和周榜由 Go API 在原异步任务内重试。Bot 返回 HTTP 5xx（504 除外）时，每次等待 10 秒，最多重试两次。网络异常、请求超时、504、认证失败、未配置目标及缺少 `sent` 的旧响应均不重试。

每次尝试记录 `attempt`，通过同一 `batchId` 和 `traceId` 关联。Bot 对 Telegram 发送异常和超时统一返回 502，重试可能重复送达。Bot 自身不追加请求，API 不持久化重试任务，进程退出后不续投。投递结果不影响已保存的排行榜快照。

第三步之后的新榜单 `totalDuration` 由 API 统一提供所选范围内电影 / 剧集总时长，包含不足 60 秒及未入 Top 10 的有效条目。所选媒体库全部失效时仍推送已有的“暂无播放数据”空榜文案；Bot 不重算总量、不增加统计不完整标签，旧快照也不追溯重算。

## 4. 命令与处理器

### 入群申请与直接入群

Webhook 和 polling 都订阅 `chat_join_request` 与 `chat_member`。复用 `telegram_group_verify_enabled` 和 `TELEGRAM_GROUP_CHAT_ID`，按事件分流。公开群可保留原地址，在 Telegram 开启「批准新成员」。其他邀请链接的审批设置独立。Bot 需要 `can_invite_users`。这里只支持普通管理员 Bot 的 [ChatJoinRequest](https://core.telegram.org/bots/api#chatjoinrequest)，带 `query_id` 的专用审批事件隔离并告警。

1. **创建与投递**。Bot 通过[入群申请接口](./api-endpoint-catalog.md#5-内部服务路由internalauth-中间件bot-调用)建单。API 按群、申请人、事件时间和更新 ID 判定申请批次。重复事件不重发私聊，重新申请使旧令牌失效。启用 Premium 免验证时由 API 判断并申请批准。其余申请处于 `join_delivering`，Bot 使用 `user_chat_id` 私聊，审批使用申请人 ID。Telegram 只允许在申请尚未处理且其他管理员尚未联系申请人时使用这个临时私聊入口，时限为申请发出后 5 分钟。
2. **本人验证**。投递成功进入 `join_pending`，按配置开始倒计时。Mini App 必须核验 `initData` 签名与本人身份。普通网页完成 Turnstile 后进入 `join_confirm`，申请人还须在原私聊消息上点击「确认入群」。不能通过转发链接或使用其他人的私聊按钮代为批准。
3. **批准或拒绝**。验证成功和已送达后超时分别竞争 `join_approving` 和 `join_declining`，后者只拒绝本次申请。API 单次回调 Bot，不跟随重定向，等待上限 12 秒。Bot 核对当前群与开关，并在调用 Telegram 前通过 `join-request/check` 检查目标、最新批次、审批动作与状态。处置权自进入审批状态起有效 1 分钟，只有 `data.allowed=true` 才能执行。批准回执对应 `join_approved`，拒绝对应 `join_declined`。私聊失败、审批结果不明时转 `join_review`，由管理员在 Telegram 原生列表核对，禁止盲目重试。关闭验证或切换群时暂停未决申请（`join_paused`）。
4. **正式入群**。由成员事件确认 `join_joined`。明确通过申请加入（`via_join_request` 或审批链接）时尊重人工决定。缺少此标识时，只有实际操作者为本 Bot（`actorIsBot`）且本次申请处于批准中或已批准、成员事件落在对应状态更新时间起 1 分钟内，才能免重复验证。事件先于批准回执到达时也按该规则处理。按 `member_event_at` 和 `member_update_id` 去重，欢迎只由正式入群事件触发一次。离群终止本次授权（`join_left`），无法确认审批来源时旧申请失效（`join_superseded`），继续群内验证。

### 群内处理与其他命令

- **CallbackQuery**：订阅审批按钮（approve/reject → 调用 Internal API）；reject 上下文持久化在 API，Bot 先按 `chatId + adminUserId` peek 最近点击记录，再以固定记录 ID complete；两步间不删除记录，失败可重试，终态只回放不重复触发通知。普通文本只对应最近一次点击，处理其他订阅需重新点击；完成记录保留到现有五分钟 TTL，不能过滤终态后误消费旧请求。私聊主菜单按钮统一使用 `menu:` 前缀，用户自助交互使用 `mysub:`（分页/取消/重提）、`latest:`（电影/剧集切换）、`stats:`（7d/30d 切换）、`rank:`（日榜/周榜切换）、`buy:`（生成 Stripe 支付链接），管理员移动端运维使用 `adm_user:`（用户候选与二次确认写操作）、`adm_gc:`（快捷发码）、`adm_dev:`（设备风控短 token 一键注销），编辑失败时降级为发送新消息
- **NewChatMembers**：群组欢迎消息（读取 `notify_group_link` 与 `telegram_welcome_message_template` 配置）
- **直接入群验证**：`chat_member` 监听目标群新成员；入群验证开启时，群管理员 / Bot 管理员直接跳过，开启 `telegram_group_verify_skip_premium` 后 Premium 用户直接放行并发送欢迎语（仅记 Bot 日志，不建验证记录），其余成员禁言并下发网页验证引导。建单失败或验证提示发送失败时 Bot 恢复该成员发言权限并记告警日志，后者同时把验证单结束为无操作人的 `manual_passed`。网页提交仅在 Mini App 可用（开关开启、HTTPS 地址有效且已配置 Bot Token）时强制要求 initData，与 Bot 下发 `web_app` 按钮的条件一致。网页验证通过后回调 Bot 解禁失败时，记录从 `passed` 退回 `pending`（截止时间不变），用户可在到期前重新提交。超时处置由 API 每 30 秒扫描：回调 Bot 失败时记录退回 `pending`，在到期后 10 分钟内随扫描重试，超过窗口保留超时终态并记日志；动作为 `ban` 时封禁名单在 Bot 处置成功后才写入。目标群每次 `chat_member` 变更记录一条 `群成员状态变更` 日志（新旧状态与 `is_member`）
- **直接入群提示**。第一行单独显示「人机验证」，第二行并排显示「放行」和「封禁」。无法取得 Bot 深链时仅显示管理按钮行。放行单击生效。首次点击封禁只向操作者提示，Bot 进程内按操作者、群、消息和验证单记录 10 秒确认窗口。相同回调重投不算确认，超时或重启需重新确认。每次点击重新鉴权。
- **永久封禁**。API 在事务中按验证单、群、提示消息、待处理状态与有效期竞争更新，只有成功者能调用 Bot。目标由验证单确定，运营身份与目标在 API 复核。Bot 只对仍在群内的普通或受限成员执行永久封禁，无法确认身份时拒绝。回调成功后提交 `manual_banned` 与 `verify_manual` 名单，Bot 清理入群提示。失败回滚，响应丢失时先核对 Telegram 实际状态。网页验证、放行、超时处置共用待处理条件，旧按钮不能重复处理。
- **已有封禁保护**。超时处置前先查群成员。若已被封禁，Bot 返回 `alreadyBanned=true`，跳过重复操作和名单改写。超时移出使用短暂封禁后立即解封，解封请求失败时临时限制约一分钟后失效。
- **匿名群管命令**。仅在配置的目标群内，`/ban` 和 `/unban` 同时核对 `from_user.id` 为 Telegram 的 `ChatID.ANONYMOUS_ADMIN` 且 `sender_chat.id` 等于当前群 ID。其他群或频道代发、缺少发送群的匿名身份均拒绝，不回退到个人权限。普通个人消息按群管理员、Bot 管理员或运营目标权限判断。封禁仍保护群主、管理员和 Bot 自身。
- **封禁回执快捷解封**：按钮只携带封禁记录 ID。Bot 先调用 `POST /api/v1/internal/telegram/group-bans/lookup`（请求体 `banId`，只读，不改变记录状态）取得目标成员，再调用 Telegram 解封，成功后才通过 `group-bans/unban` 回写为已解封；Telegram 解封失败时记录保持生效中，可再次点击或从后台一键解封。
- **群关键词回复**：仅目标群普通文本消息按优先级匹配，只回复首条命中规则；`cooldownSeconds` 按「群 × 用户 × 规则」计时，冷却中的用户本条消息不回复、也不再尝试低优先级规则，其他用户不受影响；`deleteAfterSeconds` 大于 0 时，到期同时删除用户触发消息与 Bot 回复（需 Bot 在群内具备删除消息权限，删除失败静默忽略）
- **Commands**：`/start`（私聊欢迎引导、主菜单面板，并支持 `/start bind_<code>` Deep-Link 一键绑定；启用 `TELEGRAM_MINI_APP_ENABLED` 且配置合法 HTTPS `TELEGRAM_MINI_APP_URL` 时，主菜单顶部与提醒卡片挂载 `web_app` 按钮，启动同步菜单时同步切换左下角按钮为 `MenuButtonWebApp`，关闭时恢复 `MenuButtonCommands`）、`/help`（按角色展示命令说明，仅配置管理员可见管理员命令）、`/search`（搜索影视并订阅；电影直接确认，电视剧先选季再确认）、`/mysubs`（查看我的求片、取消待审核、被拒补备注重提）、`/latest`（最近入库）、`/stats`（个人观看画像）、`/rank`（主动查榜）、`/buy`（快捷续费）、`/server`（Emby 地址与个人 115 配额摘要）、`/bind`（绑定账号）、`/count`（媒体库统计）、`/info`（查看账号信息）、`/libraries`（媒体库显示偏好；「调整顺序」面板逐项上移/下移，回调 `lib:order*` 携带位置与顺序指纹，顺序已变化时只刷新不写入）、`/redeem`（兑换续期码）、`/resetpw`（重置密码）、管理员私聊专属 `/sessions`（实时播放）、`/status`（系统与 Emby 连通状态）、`/user`（用户查询与二次确认处置）、`/gencode`（快捷生成单张兑换码），以及群聊管理员 `/refresh_menu`（强制刷新当前群菜单）
- **群菜单策略**：仅私聊作用域写入命令菜单；default/group scope 保持为空，群聊默认不展示命令菜单，首次收到群消息时按群清理旧作用域菜单，并在当前 Bot 进程内缓存已同步群；`/refresh_menu` 强刷会额外重试清理 default / all-group 作用域。唯一例外是配置的目标群（`TELEGRAM_GROUP_CHAT_ID`）：启动同步和每次按群清理后都会向该群的管理员作用域写回 `/ban`、`/unban`，仅群管理员可见，写回失败时不缓存、下次群消息重试
- **Bot 管理员判定**。通用管理继续使用 `app.bot_admin.is_bot_admin`，当前群 `/refresh_menu` 允许群管理员。业务授权通过 Internal API 校验，运营身份不授予 Telegram 群管理员或 Bot 全局管理权限。
- **通知格式化**：`message_formatter.py` 统一格式化 Telegram 消息（HTML 模式）；`format_payment_message` 不再渲染 `email` / `stripeSessionId`，admin 通知载荷已在 API 侧脱敏（详见 `docs/system-architecture.md` §5.14）
- **长度与重试**：HTML 标签和实体保持完整，按解析后文本长度分别限制 caption/text，审批状态优先保留；搜索文本降级重新使用 text 预算。读取审批上下文失败时，仅对明确回复本 Bot 审批提示的消息反馈错误，无法确认意图的普通聊天只记日志；已读取上下文后的提交失败明确提示重试

### 资源投稿

- 已绑定会员可在私聊发送或转发单条 115 分享文本或媒体说明，通过「资源投稿」「我的投稿」查看引导和本人记录。草稿在 Bot 进程内保留 5 分钟，`submit:` 回调只带短标识。允许补充名称、类型、TMDB ID、备注和提取码。只有本人确认才验证分享和占用额度。
- 在驳回、重提和访问限制原因处理前识别私聊分享。存在待办或待办查询失败时保留原操作，拒绝把分享写入原因。群聊不响应投稿。
- [Internal API](./api-endpoint-catalog.md#5-内部服务路由internalauth-中间件bot-调用)按发送者及实际绑定确定归属，转发来源不参与授权。查询和提交与 Web 共用同一会员额度。确认超时先查「我的投稿」，不自动重发。审核、转存、确认入库及调账均在 Web 管理端完成，Bot 不持有 115 凭证。
- 「我的积分」通过 `GET /api/v1/internal/telegram/points` 查询本人余额和流水。`submit:points:<页码>` 每次按点击者重新核对绑定，每页 5 条，按 `businessTimezone` 展示时间。已通过的「我的投稿」显示到账总额，仅实际追加时显示其中的额外奖励。
- 「我的积分」在 Mini App 入口可用时提供「兑换包 · 兑换与续期」，打开 `/console/resource-submissions?tab=libraries`。若不可用，提示前往 Web 积分中心。Bot 不接收兑换参数或代扣积分，Web 重新校验会员身份并提交本次确认。

API 仅为已启用且有效绑定的用户发送以下通知，均携带当前 `telegramId`，不附带分享链接或提取码。Bot 校验 `X-Internal-Secret` 后按指定 ID 私聊。鉴权失败返回 401，载荷无效返回 400，发送失败返回 502。API 仅在 HTTP 成功并收到 `ok=true` 和 `sent=true` 时确认已发送。

- `POST /notify/resource-submission` 传 `submissionId`、`title` 与 `status`。`approved` 展示 `awardedPoints` 和入账后 `balance`，仅在 `bonusPoints`（缺省 0）大于 0 时说明其中的额外奖励。`rejected` 通过 `reviewNote` 说明驳回原因。审核提交后异步发送，失败不回滚。
- `POST /notify/hidden-library-expiry` 传 `grantId`、包名 `libraryName` 与 RFC3339 格式的 `expiresAt`。API 复核临期授权和用户绑定，按到期时间认领后单次尝试。每个包独立提醒，续期后可按新到期时间提醒。`/libraries` 仍按资料库开关显示。Bot 保留传入时间的业务时区偏移，提供与「我的积分」相同的 Mini App 入口或 Web 提示。

### 拒绝审批 Internal API 升级边界

- 先部署支持 `reject-request/peek`、`reject-request/complete` 的 API，再部署新 Bot；旧 `pop` 保留原语义，新 Bot 不调用它。
- complete 通过记录 ID、chat/admin 归属及有效期校验；返回 `subscriptionId/status/changed/rejectReason`。已拒绝重试保留原原因，已通过/入库返回权威终态，只有真实变更提交后才发通知。
- 所有旧 Bot 实例退出且不再需要回滚旧版本后，删除旧 pop 客户端和路由；该清理是部署后的明确后续项，不新增数据库结构。
- 本轮 fake 测试证明状态转换、回滚、重放与通知触发次数；fire-and-forget 仍不保证任意崩溃下消息恰好送达一次。

## 5. 配置与运行期边界

Bot 的环境变量清单、敏感性和回退规则统一维护在 [配置参考](./configuration-reference.md)。

这里仅保留 Bot 架构本身必须知道的运行期边界：

- Bot 在运行期通过 Internal API 读取 `TELEGRAM_ADMIN_CHAT_ID`、`TELEGRAM_GROUP_CHAT_ID`、`notify_group_link` 和 `telegram_welcome_message_template`，并做短 TTL 缓存；字段缺失或刷新失败时保留最近缓存，初始缓存来自本地环境配置
- 成功读取到 `TELEGRAM_GROUP_CHAT_ID: ""` 表示明确清除群目的地，必须覆盖旧群缓存，排行榜回退管理员；后续缺失/失败也不能重新恢复旧环境群值。管理员 Chat ID 保持现有不可清空规则
- `polling` 模式下可移除 Telegram 使用的公网域名和 HTTPS 回调入口，但 Bot 仍需保留内网 HTTP 地址供 API 访问 `/notify/*`
- `polling` 模式启动前会通过 Internal API 申请 `bot_runtime_locks(name='telegram_polling')` 租约锁，并每 30 秒续租一次；拿不到锁的实例直接拒绝启动，续租请求因网络或 API 5xx 暂时失败时在 90 秒租约内继续重试；API 明确答复锁已丢失或租约耗尽时，实例停止 polling 并退出进程，由容器重启策略拉起后重新申请锁，避免多副本重复消费更新
- Telegram 更新并发处理，同时处理的更新数上限固定为 8（`TELEGRAM_CONCURRENT_UPDATES`）；`polling` 模式下不同用户的更新不再互相排队，同一用户的连续操作不保证按顺序处理完。项目未使用依赖串行处理的 `ConversationHandler`。
- 处理函数未捕获的异常由全局错误处理函数兜底：记录更新类型、用户 ID 与异常类型；按钮回调弹出固定提示并结束加载态，私聊消息回复固定文案，群内消息不回复。提示不包含错误细节。
- `webhook` 模式下注册采用有限重试策略；达到最大重试次数仍失败时，Bot 停止继续重试，`GET /health` 返回 `degraded` 并附带最近错误与重试次数，便于部署侧探活与告警

## 分组权益展示（2026-10-04）

Internal 账号信息增加 `entitlements/currentPlanGroup/resourceAccessGranted/businessTimezone`。Bot 按 API 已重算状态展示当前访问与各组期限，明确区分无权益和永久，不自行到期切组；期限按 API 的 `CRON_TIMEZONE` 展示。兑换沿用 API 统一发放，只向码指定组授予限时或永久权益，永久已拥有时不消耗次数。Internal 兑换结果透传 `validityType`，Bot 永久兑换显示“权益有效期：永久”，不将 `days=0/expiresAt=null` 显示成零天或未知到期时间。支付通知携带订单 benefits 与业务时区，组合或永久权益逐项展示，不输出“延长 0 天”。

## 运营授权与审计

以下路径以前缀 `/api/v1/internal` 和服务认证为前提。API 与 Bot 必须同步升级。

| 接口 | 合同 |
|---|---|
| `GET /admin/permissions` | 按实际发送者 `adminTelegramId` 查询 `isOperator` 和 `data` 权限列表。群管预检可传 `targetTelegramId` 核对目标 |
| `GET /admin/approval-recipients` | `data` 合并独立审批名单和已绑定、启用且无需强制改密的运营。仅当显式名单为空时先回退到配置管理员 |
| `PUT /subscriptions/:id/approve`、`reject` | 传 `adminTelegramId`。拒绝原因交互各步按 `adminUserId` 核对真实操作者，最终按当前权限和订阅归属执行 |
| `POST /admin/action-denied` | Bot 本地拒绝使用 `adminTelegramId`、`action` 和可选 `targetId` 上报，已由 API 拒绝的动作不重复上报 |
| `POST /admin/group-action-failure` | 群管外部调用失败时上报 `adminTelegramId`、`targetTelegramId` 和 `action`（`ban`、`unban`、`verify`），不触发重试 |

运营在私聊查询用户时使用脱敏数据，修改 Emby 访问需回复指定原因提示。提示有效期 10 分钟，进程重启或超时后重新发起。关键词在 Web 维护。群管手动操作传 `adminTelegramId`，依赖运营身份时传 `operatorOnly` 供 API 重验资格，自动任务不冒用管理员身份。

撤销运营、解绑或禁用账号后，旧按钮及未完成的原因回复均需重新鉴权。显式配置的独立审批资格继续有效。故障排查时分别检查通知接收、审批授权及消息同步，通知失败不会撤销已提交的审批。
