# Telegram 公开群入群前验证实现方案

> 状态：本地实现完成，待部署与真实群验收
>
> 负责人：Ember
>
> 开发基线：`c51158c3`，python-telegram-bot 22.8
>
> 更新时间：2026-12-27

## 进度摘要

| 阶段 | 进度 |
| --- | --- |
| 方案 | 保留公开地址，按 Telegram 事件自动区分申请和直接入群，不增加 Ember 模式开关 |
| 前置 | 已核对公开群设置、普通申请协议和现有代码。人工审批及异常处理规则已确认 |
| 开发 | Bot、API、数据迁移、验证页和管理端记录均已实现 |
| 验证 | 已通过离线测试与隔离 PostgreSQL 验证。未操作真实申请，测试群端到端效果未证实 |

## 背景、目标与非目标

目前用户先成为群成员，Telegram 可能立即显示「XXX joined the group」，随后 Ember 才禁言并发送人机验证。目标是让申请人在私聊验证通过后才正式加入，减少群内验证消息和无效入群事件。

保留原有 `t.me/<群用户名>` 和公开群属性，复用 Turnstile、Premium 免验证、验证时长、验证记录和欢迎语。直接加入的成员仍走原有保护。公开群内容的可见性不变。Telegram 自行决定是否显示入群系统消息，Ember 不删除、伪造或延迟这条消息，也不保证系统消息与欢迎语的显示顺序。

## 公开群设置与协议边界

1. **先部署并验证 Ember，再开启审批。** 在 Telegram 群信息 → 编辑 → 群组类型 → 谁可以发送消息中选择「仅限成员」，再开启「批准新成员」。不同客户端名称可能有差异，参见 [Telegram 公开群申请说明](https://telegram.org/blog/700-million-and-premium#join-requests-for-public-groups)。
2. 通过公开地址或搜索直接加入时，由群级 [`join_by_request`](https://core.telegram.org/bots/api#chatfullinfo) 控制。额外创建的邀请链接可独立配置 [`creates_join_request`](https://core.telegram.org/bots/api#createchatinvitelink)。上线前逐条核对仍在使用的链接，不能假设所有入口都要求审批。
3. Bot 必须是群管理员并具备 `can_invite_users` 才能接收和处理申请。直接入群的禁言、封禁和消息清理仍需原有管理权限。Ember 不自动变更 Telegram 群设置。
4. 普通 [ChatJoinRequest](https://core.telegram.org/bots/api#chatjoinrequest) 的 `chat.id` 是群，`from.id` 是申请人，`user_chat_id` 仅用于联系申请人。按 64 位整数处理。申请仍待处理且其他管理员未联系申请人时，Bot 可在申请发出后 5 分钟内用该私聊 ID 发消息。收到事件后尽快发送，不依赖用户之前启动过 Bot，也不把 5 分钟当作审批截止时间。
5. 本期只接普通管理员 Bot 的申请事件。专门指派处理申请的 Bot 可能收到 `query_id`，须在 10 秒内调用 [sendChatJoinRequestWebApp](https://core.telegram.org/bots/api#sendchatjoinrequestwebapp) 或 [answerChatJoinRequestQuery](https://core.telegram.org/bots/api#answerchatjoinrequestquery)。当前锁定的 22.8 未提供后者及对应显式字段。首期不启用该模式，若发现此类事件应告警并隔离，不能当普通申请处理。

## 开发前基线

- [Bot 注册入口](../../../services/bot/app/server.py) 的 polling 和 webhook 原先仅订阅 `message`、`callback_query`、`chat_member`，本次已增加普通入群申请处理器。
- [群管处理器](../../../services/bot/app/handlers/group_moderation_handler.py) 识别已入群成员，执行免验证或禁言、建单、群内发提示。私聊 `/start verify_<token>` 核对本人后打开网页。[普通欢迎处理器](../../../services/bot/app/handlers/telegram_handler.py) 在目标群开启验证时跳过欢迎，避免重复。
- [验证服务](../../../services/api/internal/services/telegram/group_moderation.go) 和 [验证单模型](../../../services/api/internal/models/telegram_group_verification.go) 原先面向已入群成员。通过回调会解禁，超时任务会移出或封禁。现有超时配置为 30–600 秒，默认 120 秒。上述成员操作不能用于尚未入群的申请人。
- 现行行为见 [Bot 架构](../../reference/bot-architecture-reference.md) 和 [群管原方案](../../archive/plan/bot-telegram/telegram-group-moderation.md)。

## 方案设计

### 1. 用户路径

```mermaid
flowchart TD
    A[用户打开原公开群地址或邀请链接] --> B{Telegram 是否要求审批}
    B -->|是| C[收到入群申请]
    C --> D{符合已开启的 Premium 免验证规则}
    D -->|是| G[请求 Telegram 批准]
    D -->|否| E[Bot 私聊发送人机验证]
    E -->|本人验证通过| G
    E -->|送达后超时| F[拒绝本次申请]
    E -->|无法送达| M[留待人工处理]
    G --> H[确认已成为成员]
    H --> I[跳过群内重复验证并按配置欢迎一次]
    B -->|否| J[收到直接入群事件]
    J --> K[沿用现有群内验证或免验证流程]
```

仅处理配置的目标群。关闭 Ember 入群验证时，不接管新的审批请求，Telegram 已开启的审批仍需管理员处理。开关关闭或群 ID 变更时，未决申请暂停自动处置，旧令牌不能作用于新群。

正常申请流程不在公开群发送提示。申请人私聊只展示本人验证入口，页面提示「验证通过后将自动审批入群申请」及审批结果。未完成审批前不能显示「已解除禁言」。直接入群继续使用第一行「人机验证」、第二行「放行 / 封禁」的提示，保留现有权限、二次确认和审计规则。

### 2. Bot、API 与数据

| 范围 | 已实现内容 |
| --- | --- |
| Bot 收件 | 两种更新模式的 `allowed_updates` 都增加 `chat_join_request`，注册 `ChatJoinRequestHandler`。按群、申请人、申请时间和更新 ID 识别同次投递。通过已有 Internal API 鉴权建单，私聊送达或失败后回写结果 |
| API 与数据库 | 扩展 `telegram_group_verifications`，持久化验证来源、申请事件标识、投递状态和审批进度，区分验证通过、批准中、已入群、拒绝、失效、待核对。历史数据默认直接入群。见[幂等迁移](../../../infrastructure/database/20261227_01_telegram_join_requests.sql)和[申请服务](../../../services/api/internal/services/telegram/join_request.go) |
| 验证页面 | 复用 [GroupVerifyView](../../../services/web/src/views/GroupVerifyView.vue)。验证令牌绑定群、申请人和申请批次，仅保存哈希。校验 Turnstile、令牌有效期及本人身份。Mini App 校验签名及用户 ID，普通网页若缺少可信身份，须回到原 Bot 私聊点击「确认入群」后再批准 |
| 审批动作 | Go 按验证单决定目标，内部回调 Bot 调用 [approveChatJoinRequest](https://core.telegram.org/bots/api#approvechatjoinrequest) 或 [declineChatJoinRequest](https://core.telegram.org/bots/api#declinechatjoinrequest)，使用群 ID 和申请人 ID。申请超时只拒绝本次申请，不沿用已入群的踢出或封禁动作 |
| 管理端 | 验证记录区分申请和直接入群，显示投递及审批状态。沿用 [角色权限与审计](../../reference/role-permissions-and-audit.md) 的读取、脱敏和目标限制。公开页面、验证记录及提示遵守 [Ember 前端设计基线](../../reference/web-design-guide.md) |

### 3. 并发、重入与失败处理

- 建单、重复申请替换、超时扫描和管理员操作都按来源隔离。申请使用独立的 `join_*` 状态。直接入群专用的消息回填、私聊查询、人工放行及封禁入口只接受 `direct` 记录。申请私聊消息不能按群消息删除。
- 以持久化条件更新争取本次处置权，验证通过与超时拒绝只能有一方生效。批准前写入批准中，兼容成员事件早于审批响应。以[成员变更](https://core.telegram.org/bots/api#chatmemberupdated)确认正式入群。消费本次授权后只发送一次欢迎，不能因历史通过记录永久免验。`via_join_request` 只覆盖部分路径，不能作为唯一依据。
- 收到重新申请或离群事件后旧令牌、任务及按钮失效。仅撤回而没有收到后续事件时，Ember 无法立即得知。Telegram 的普通批准和拒绝接口仅接受群和用户，没有本地批次号。外呼前通过 `join-request/check` 复核当前批次，无法消除最后一次回查与 Telegram 执行之间的时间差。结果不明或已被人工处理时先核对，无法判明则转人工，禁止盲目重试旧审批。
- 私聊发送失败、失去权限或未能建单时不自动批准。未送达交人工核对，不按用户验证超时拒绝。已送达后按现有配置计时，不依赖第 5 分钟后还能私聊。审核结果、人工操作及异常记录验证单 ID、状态与脱敏原因，不记录令牌、完整私聊链接或 Telegram 原始响应。

### 4. 已确认的产品细节

1. 人工批准和拒绝由 Telegram 原生申请列表承接。Ember 仅展示记录，不新增人工审批入口、运营审批权限或申请阶段永久封禁。
2. 通过公开群审批或审批链接明确加入时跳过重复验证。本 Bot 处于本次批准窗口且为加入操作人时也可识别。来源不明时沿用群内验证。私聊失败交人工核对，普通网页验证后由申请人在原私聊消息上确认。
3. 申请与成员事件使用 Telegram 事件时间排序，同秒再按更新 ID 排序。新申请和明确获批的成员事件收口更早的直接入群待验证单。重复事件不重复投递或触发欢迎语，欢迎语发送失败不自动补发。

## 实施顺序与部署

1. 先升级 API 并确认迁移成功，再同步更新 Web、Bot。核对两种更新模式的事件订阅、内部密钥及双向回调。旧 Bot 不具备审批能力，混合版本期间不要开启自动审批。
2. 按[部署后验收](../../runbooks/deployment-troubleshooting.md#telegram-公开群入群前验证)核对测试群，再对目标群开启审批。真实操作需单独授权。
3. 回退前先停新申请入口并核对未决申请，再回退服务。保留新增列与审计记录，旧版本不得接管申请单。关闭 Ember 验证不会关闭 Telegram 的审批要求。

## 验证方式

- [x] 离线模拟 Telegram、Turnstile 和 Internal API，覆盖申请、Premium、非目标群、私聊本人确认、重复事件、过期、重新申请、人工抢先处理、服务重建及回执丢失。
- [x] 隔离 PostgreSQL 验证历史记录兼容、迁移重复执行、并发确认与超时隔离、旧任务不操作新申请。回归原有放行、封禁、超时移出和欢迎语。验证运营记录脱敏及内部接口拒绝未认证请求。
- [x] 按[测试手册](../../runbooks/testing.md)运行 Go 测试、竞态检测、Vet 和构建，Web 测试和构建，Bot 编译和 pytest。离线检查 polling 与 webhook 订阅设置及 PTB 事件解析。
- [ ] 单独授权后在真实测试群分别使用公开地址、需要审批的邀请链接、可直接入群的链接。核对申请待处理期间群内无验证提示，批准后只欢迎一次，超时拒绝后未入群，直接加入仍验证。记录手机端私聊与系统消息实际表现。

## 落地后文档处理

实现时同步[系统架构](../../system-architecture.md)、Bot 架构、[接口目录](../../reference/api-endpoint-catalog.md)、权限文档和[部署排障手册](../../runbooks/deployment-troubleshooting.md)。实现、迁移和离线验证完成，真实验收通过或剩余项明确转入运行手册后，按[归档规范](../../reference/archive-governance.md)移至 `docs/archive/plan/bot-telegram/`，同步索引与引用。
