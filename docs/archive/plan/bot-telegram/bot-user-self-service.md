# Bot 用户自助查询、求片闭环与快捷续费实现方案

> 状态：已归档（随 `v2.5.2` 发布）
> 负责人：Ember
> 更新时间：2026-12-02

## 背景

这个问题为什么现在要解决：

- 目前用户在 Bot 中只能发起求片（`/search`）、看基础账号信息（`/info`）和兑换码续期（`/redeem`），查不到自己提交的求片进度、无法取消或重提被拒求片。
- 后端已经具备最近入库、个人观看画像、播放排行榜查询、Stripe 结账、Emby 服务器配置和个人 115 用量摘要等完整能力，但用户每次都要切回 Web 控制台登录查看。
- 将高频只读查询与轻交互闭环接到 Bot 私聊，可以显著提升日常使用频率，同时完全复用现有 Service 逻辑，不重复造轮子。

## 目标

本方案要实现：

1. **我的求片闭环（`/mysubs`）**：查看本人求片列表与状态；支持取消 `PENDING` 订阅，以及对 `REJECTED` 订阅补充备注后重新提交。
2. **内容与数据查询（`/latest`、`/stats`、`/rank`）**：支持查询媒体库最近入库、本人近 7/30 天观看画像、主动拉取最新一期日榜/周榜。
3. **快捷续费与连接入口（`/buy`、`/server`）**：查看当前分组可购方案并生成 Stripe Checkout 链接；查看 Emby 服务器地址与个人 115 播放账号/配额摘要（若已配置）。
4. 全部业务鉴权、套餐分组过滤与数据统计留在 Go API，Bot 仅做身份转发、交互编排与脱敏展示。

## 非目标

本次明确不做：

- 不在 Bot 中做追剧日历展示或追剧关注管理。
- 不在 Bot 中收集或修改用户个人 115 Cookie（凭证类敏感操作仍留在 Web 账号中心）。
- 不支持在 Bot 中直接处理信用卡输入或自建支付页，续费统一跳转既有 Stripe Checkout 页面。
- 不开放未绑定 Telegram 的用户查询个人数据（`/latest` 与 `/rank` 亦要求已绑定用户私聊查询，避免成为公开匿名爬虫入口）。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：
  - `docs/system-architecture.md`
  - `docs/reference/bot-architecture-reference.md`
  - `docs/reference/api-endpoint-catalog.md`
  - `docs/reference/playback-reporting-api-contract.md`
- 相关服务/模型：
  - `services/api/internal/services/subscription.go`（我的订阅、取消 PENDING、被拒重提）
  - `services/api/internal/services/media.go`（最近入库）
  - `services/api/internal/services/playback/profile.go`、`ranking.go`（个人画像、最新排行）
  - `services/api/internal/services/payment/service.go`（按分组过滤可购方案、创建 Stripe Checkout Session）
  - `services/api/internal/services/p115account/`、`p115quota/`（个人 115 安全摘要与用量）
  - `services/api/internal/handlers/telegram.go`（Bot Internal API 入口）
  - `services/bot/app/clients/api_client.py`、`services/bot/app/handlers/telegram_handler.py`
- 当前行为：
  - 上述业务 Service 均已在 JWT 路由下稳定运行，但未暴露对应 Internal API 给 Bot 调用。
  - Internal API 路由已统一使用 `InternalAuth`（`X-Internal-Secret`），并按 `telegramId` 解析绑定用户。
- 现有限制：
  - Bot 端无法列出用户订阅、取消/重提订阅、查询个人画像或发起 Stripe 结账。

## 方案设计

### 1. 用户可见行为

- 新增私聊命令与交互（并挂载至 `bot-onboarding-and-menu.md` 的主菜单面板）：
  - `/mysubs`：分页展示本人最近求片记录（默认最近 10 条，按时间倒序），显示片名、季数、状态（待审核/已通过/已拒绝/已入库）与拒绝原因。
    - `PENDING` 条目提供“取消求片”按钮（点击后二次确认或直接原子取消）。
    - `REJECTED` 条目提供“补充备注重提”按钮，点击后引导用户发送一条文本备注（带超时上下文，类似管理员拒绝原因录入，但作用域隔离为普通用户本人），提交后触发既有重提链路（命中分组自动通过额度时同样生效）。
  - `/latest`：展示媒体库最近入库条目（默认最多 10 条，区分电影/剧集与年份），复用现有缓存。
  - `/stats`：展示本人观看画像摘要（默认近 30 天，提供“近 7 天 / 近 30 天”切换按钮），包含总观看时长、观看次数、电影/剧集占比及最常看条目 Top 3。
  - `/rank`：展示最新一期日榜（提供“日榜 / 周榜”切换按钮），格式复用现有排行榜推送文案与 `CRON_TIMEZONE` 口径，空榜同样正常展示“暂无播放数据”。
  - `/buy`：列出当前用户可购付费方案（按有效分组过滤，包含价格、周期/永久、权益说明）；点击方案按钮后生成 Stripe Checkout 链接，以 URL 按钮形式返回用户点击支付。未配置 Stripe 或无可用方案时给出清晰提示。
  - `/server`：展示 Emby 服务器连接地址与用户名；若用户已配置个人 115 播放账号，附带只读安全摘要（账号状态、启用状态、小时/当日转存已用与限额，绝不返回 Cookie 或内部目录 ID）。
- 哪些现有行为必须保持不变：
  - `/search`、`/info`、`/redeem`、`/libraries`、`/resetpw`、`/count` 行为不变。
  - 管理员审批拒绝原因文本捕获逻辑与普通用户重提备注文本捕获必须严格按上下文隔离，互不抢占消息。

### 2. 数据与模型

> 本次不涉及核心业务表结构变更；若重提备注上下文复用内存或轻量持久化机制，需与既有 `pending_reject` 隔离。

- 说明：用户重提备注属于短时交互（TTL 5 分钟），若支持多副本部署（webhook 模式）需复用 API 侧短 TTL 持久化记录（类似 `reject-request`），或在设计实施阶段决定是否新增 `telegram_pending_resubmits` 轻量表及幂等 SQL migration；不得把未完成的重提状态写死为单机不可恢复逻辑而不说明限制。

### 3. 接口与边界

- 新增 Internal API（统一 `InternalAuth` 鉴权，请求携带 `telegramId`，响应 camelCase）：
  - `POST /api/v1/internal/telegram/subscriptions`：查询绑定用户的求片列表（支持 `page`、`pageSize`）。
  - `DELETE /api/v1/internal/telegram/subscriptions/:id`：原子取消本人 `PENDING` 订阅；已审核返回 409，非本人/不存在返回 404。
  - `POST /api/v1/internal/telegram/subscriptions/:id/resubmit`：提交 `{ telegramId, note }` 重新发起本人 `REJECTED` 订阅。
  - `POST /api/v1/internal/telegram/media/latest`：读取最近入库列表（校验 `telegramId` 已绑定，支持 `limit`）。
  - `POST /api/v1/internal/telegram/profile/analytics`：读取绑定用户画像（支持 `range`: `7d` / `30d`）。
  - `POST /api/v1/internal/telegram/rankings/latest`：读取最新整期排行（支持 `period`: `daily` / `weekly`）。
  - `POST /api/v1/internal/telegram/payments/plans`：读取绑定用户当前分组可购方案列表。
  - `POST /api/v1/internal/telegram/payments/checkout`：提交 `{ telegramId, planId }`，返回 `{ checkoutUrl, sessionId? }`（不返回敏感密钥）。
  - `POST /api/v1/internal/telegram/server-info`：返回 `{ embyUrl, username, p115Summary? }`，其中 `p115Summary` 严格沿用 `/api/v1/user/p115-account` 与 `/api/v1/user/p115-usage` 的安全脱敏摘要字段。
- 新增 Bot 回调前缀：
  - `mysub:`（分页、取消、重提入口）
  - `stats:`（切换 7d / 30d）
  - `rank:`（切换 daily / weekly）
  - `buy:`（选择方案生成支付链接）

### 4. 关键流程

1. 用户在私聊触发命令或点击主菜单按钮，Bot 校验当前为私聊上下文后，向对应 Internal API 发送 `telegramId` 与参数。
2. Go API 统一通过 `telegramId` 查出绑定用户，直接调用现有领域 Service（订阅、媒体、画像、排行、支付、115 摘要），不复制业务规则。
3. 对于 `/mysubs` 重提流程：用户点击某条被拒记录的“重提”按钮 → Bot 提示输入补充说明（5 分钟有效）→ 用户回复文本 → Bot 提交 `resubmit` API → 返回最新状态（待审批或自动通过）。
4. 对于 `/buy` 流程：Bot 拉取可购方案列表展示按钮 → 用户点击方案 → API 创建 Stripe Checkout Session 返回支付 URL → Bot 回复带跳转按钮的消息，后续支付成功通知沿用既有 webhook 推送链路。

### 5. 失败路径与边界条件

- 未绑定 Telegram：API 保持反账号枚举口径或返回统一未绑定引导，Bot 提示用户先绑定账号。
- 取消订阅并发冲突（管理员恰好先审核通过/拒绝）：API 返回 409，Bot 提示状态已变更并引导刷新列表。
- `/buy` 触发 Stripe 未配置、套餐已下架、用户已拥有该分组永久权益：透传后端明确业务错误提示，不生成无效支付链接。
- `/stats` 或 `/rank` 无播放记录、Emby 暂时不可达、Redis 不可用（115 用量计数为 `null`）：展示友好空态或“暂不可用”提示，不得将未知显示为 0 或崩溃。
- 消息超长：统一走 `message_formatter.py` 现有 HTML 安全截断逻辑，保证标签完整且不超过 Telegram 4096 字符限制。
- 群聊触发上述个人隐私命令（`/mysubs`、`/stats`、`/buy`、`/server`）：拒绝在群内输出个人数据，提示转私聊。

## 影响范围

涉及的子系统：

- API：`services/api/internal/handlers/telegram.go`、`services/api/internal/services/telegram/`、`services/api/internal/app/routes.go` 及对应单测。
- Web：无。
- Bot：`services/bot/app/server.py`、`services/bot/app/clients/api_client.py`、`services/bot/app/handlers/telegram_handler.py`、`services/bot/app/formatters/message_formatter.py` 及 `services/bot/tests/`。
- 配置/部署：无新增环境变量；所有配置复用现有 Emby / Stripe / `CRON_TIMEZONE` 配置。
- 文档：同步更新 `docs/reference/bot-architecture-reference.md`、`docs/reference/api-endpoint-catalog.md`。

## 验证方式

### 编译/测试

- `services/api`：`go test ./...`、`go vet ./...`、`go build ./...`
- `services/bot`：`python -m py_compile main.py`、`python -m pytest tests`

### 手工验证

- `/mysubs`：验证列表展示、取消 `PENDING`、对 `REJECTED` 补备注重提，以及并发已审核返回 409 的提示。
- `/latest`、`/stats`、`/rank`：验证正常数据、空数据、时间区间/榜单周期按钮切换与群聊拦截。
- `/buy`、`/server`：验证分组方案过滤、Stripe 链接生成、115 安全摘要不泄露 Cookie。

## 状态与推进清单

- 已完成项：
  - API 新增 `TelegramSelfServiceHandler` 及 9 个 `/api/v1/internal/telegram/*` 内部路由，复用现有订阅、媒体、画像、排行、支付与 115 摘要 Service，补齐全链路单测。
  - Bot 新增 `self_service_handler.py`、对应 `api_client` 方法与格式化模板，接入 `/mysubs`、`/latest`、`/stats`、`/rank`、`/buy`、`/server` 命令、回调与主菜单快捷入口，补齐 pytest 单测。
  - 参考文档（`bot-architecture-reference.md`、`api-endpoint-catalog.md`）已同步更新。
- 剩余项：无（已合入 `master` 并随 `v2.5.2` 发布）。
- 归档说明：稳定命令、回调与内部路由契约已沉淀至 `docs/reference/bot-architecture-reference.md` 与 `docs/reference/api-endpoint-catalog.md`，本文件仅保留历史追溯价值，已移入 `docs/archive/plan/bot-telegram/bot-user-self-service.md`。

## 落地后文档处理

落地后应同步处理：

- 在 `docs/reference/bot-architecture-reference.md` 更新命令列表与回调前缀说明。
- 在 `docs/reference/api-endpoint-catalog.md` 补充新增的 `/api/v1/internal/telegram/*` 路由表。
- 满足归档条件后，将本文件移入 `docs/archive/plan/bot-telegram/bot-user-self-service.md` 并更新 `docs/plan/README.md`。
