# Ember Bot

Telegram Bot 服务，负责两类能力：

1. 接收 Go API 通知并推送到 Telegram
2. 接收 Telegram 用户命令并调用 Go API Internal API

## 本地验证

```bash
cd services/bot
python3.11 -m venv .venv
source .venv/bin/activate
pip install -r requirements-dev.txt
python -m py_compile main.py
python -m pytest tests
```

也可以从仓库根目录直接跑：

```bash
services/bot/.venv/bin/python -m pytest services/bot/tests
```

约定：

- Bot 的本地运行和测试默认都使用 `services/bot/.venv`
- 如果 `.venv` 不存在，先执行 `python3.11 -m venv .venv`
- 仓库根的 `make setup`、`make test-bot`、`make test-bot-report` 也依赖这个虚拟环境路径

本地运行：

```bash
python main.py
```

## 目录骨架

```text
services/bot/
├── main.py
├── app/config.py              # 启动期配置
├── app/runtime_settings.py    # 运行期设置读取与缓存
├── app/server.py              # FastAPI + Telegram Application
├── app/clients/api_client.py  # Go API 内部客户端
├── app/handlers/              # Telegram 命令与回调处理
├── app/menu_sync.py           # 命令菜单同步
└── app/formatters/            # 消息格式化
```

## 核心环境变量

本地开发可从 [`.env.example`](./.env.example) 起步：

```bash
cp .env.example .env.local
```

`.env.example` 只保留 Bot 启动时必须依赖环境变量的项。

默认必填：

- `TELEGRAM_BOT_TOKEN`
- `INTERNAL_API_SECRET`

按模式必填：

- `TELEGRAM_UPDATE_MODE`，默认 `webhook`
- `TELEGRAM_WEBHOOK_SECRET`，仅 `webhook` 模式必填
- `WEBHOOK_URL`，仅 `webhook` 模式必填

仍支持环境变量回退，但不再放进 `.env.example` 的项：

- `TELEGRAM_ADMIN_CHAT_ID`、`TELEGRAM_GROUP_CHAT_ID`
- `API_URL`，默认 `http://localhost:8080`
- `BOT_PORT`，默认 `8000`

其中 `TELEGRAM_ADMIN_CHAT_ID`、`TELEGRAM_GROUP_CHAT_ID` 在运行期优先从 Go API 设置中心读取，env 只作为兜底。

配置边界见 [配置参考](/Users/konghang/data/me/github/ember/docs/reference/configuration-reference.md)。

## 当前职责

### 通知入口

- `POST /notify/subscription`
- `POST /notify/registration`
- `POST /notify/user-disabled`
- `POST /notify/payment`
- `POST /notify/ranking`
- `POST /notify/resource-submission`（私聊投稿人，告知到账积分与余额或驳回原因）
- `POST /notify/hidden-library-expiry`（私聊提醒绑定会员兑换包即将到期。沿用 `libraryName` 字段传递包名，按包授权分别提醒，同一授权的同一到期时间仅尝试一次）
- `POST /notify/p115-account-alert`（由 Gateway 调用，推送 115 账号状态告警）
- `POST /notify/p115-seat`（仅内部鉴权，按 `telegramId` 私聊车主或乘客。固定模板覆盖上车、退出、移除、解散、暂停和恢复，无管理按钮）
- `POST /internal/group-verify/join-request`（批准或拒绝前通过 `POST /api/v1/internal/telegram/join-request/check` 核验当前批次，未获明确许可不执行。Telegram 操作只调用一次，回调本身不发送欢迎语）

以上入口都要求 `X-Internal-Secret`。

### Telegram 更新入口

- `POST /telegram/webhook`
- `GET /health`

### 用户命令

- `/bind`
- `/info`
- `/libraries`（含「调整顺序」面板）
- `/redeem`
- `/resetpw`
- `/search`（电影直接确认订阅，电视剧先选季再确认）
- `/refresh_menu`

## 运行期设置

Bot 启动期配置来自环境变量；运行期设置优先从 Go API Internal API 读取，并带短 TTL 缓存。当前重点依赖：

- `TELEGRAM_ADMIN_CHAT_ID`
- `TELEGRAM_GROUP_CHAT_ID`
- `notify_group_link`

## 更新模式

- `webhook`：默认模式，需要公网 HTTPS 地址供 Telegram 回调
- `polling`：Bot 主动从 Telegram 拉取更新，不再需要 Telegram 使用的公网域名
- 无论哪种模式，Bot 都会继续保留 `/notify/*` HTTP 入口，供 Ember API 通过服务名或内网地址推送通知
- `polling` 只适合单实例部署。当前实现会在启动前通过 API Internal 路由申请数据库租约锁；拿不到锁的实例直接拒绝启动；续租暂时失败会在租约内重试，确认丢锁后停止 polling 并退出进程，依赖容器重启策略恢复

## 菜单与群行为

- 私聊命令菜单由 Bot 启动时主动同步
- 绑定会员可在私聊主菜单打开「资源投稿」或「我的投稿」，也可直接发送或转发含 115 分享的文本或媒体说明。确认前只在进程内保留本人最近一份草稿，有效期 5 分钟，Bot 重启后需重新发送。点击「补充信息」后回复指定提示可补充名称、类型、TMDB ID、备注或提取码。
- 私聊「我的积分」按当前绑定查询本人余额和流水，时间使用 API 返回的业务时区。「我的投稿」按实际到账总分展示已通过记录，仅在额外奖励大于 0 时说明其中的额外分。
- 在「我的积分」或临期提醒中点击「兑换包 · 兑换与续期」，通过 Mini App 打开 `/console/resource-submissions?tab=libraries`，由 Web 页面和 API 验证身份并确认交易。Mini App 未启用或地址不可用时提示前往 Web，聊天中不扣分。单库包与多库包均按包续期，`/libraries` 仍逐库开关显示，同一资料库只显示一次。
- 投稿只在点击确认时提交。Web 与 Bot 共用每日额度，后台按当前绑定和基础分复核。提交超时后先查询「我的投稿」。待输入求片驳回原因、重提备注或访问限制原因时，请先完成原操作或等待过期，避免误消费分享。群聊不接收投稿。
- 群聊默认不展示命令菜单；配置的目标群仅对群管理员展示 `/ban`、`/unban`
- 开启入群验证后，polling 和 webhook 均监听目标群的普通入群申请。Telegram 公开群开启「批准新成员」后可继续使用原公开群地址。Bot 须具备 `can_invite_users`。本功能不支持携带 `query_id` 的专用审批模式。
- 收到申请后，API 判定 Premium 免验证或签发私聊验证。Bot 在 Telegram 允许的 5 分钟窗口内向临时私聊发送验证入口，送达后才开始验证倒计时。普通网页验证后需返回原私聊点击「确认入群」，Mini App 由 API 核验身份。超时拒绝申请，无法私聊或审批结果不明时请在 Telegram 核对。收到正式入群事件后，API 决定是否跳过重复验证和发送一次欢迎语。
- 入群验证消息第一行单独显示「人机验证」，第二行并排显示「放行」和「封禁」。同一管理员或获授权的运营须在 10 秒内再次点击同一消息的「封禁」才可永久封禁。确认保存在 Bot 进程内，重启后需重新确认。API 核验验证单和目标权限后通过 `/internal/group-verify/ban` 回调 Bot，成功后清理提示消息。
- 提示消息回填失败仅重试一次，仍失败时保留网页验证。超时处置会先核对成员状态，已有封禁仅清理提示，不重复封禁或解封。超时移出采用临时封禁后立即解封，即使解封失败，临时限制也会在约一分钟后自行失效。
- `/refresh_menu` 用于管理员强制刷新当前群菜单状态
- 新成员欢迎消息依赖 `notify_group_link`

更细的菜单历史和设计背景已经归档，不再放在服务入口文档里。

## 依赖的 Internal API

拒绝审批使用 `reject-request/peek` 和 `reject-request/complete`，部署时先升级 API、再升级 Bot。新 Bot 不调用破坏性 `pop`；旧入口保留到所有旧 Bot 退出且无需回滚后清理。完整重试和有效期合同见 [Bot 架构参考](../../docs/reference/bot-architecture-reference.md)。

- `GET /api/v1/internal/telegram/resource-submissions`（按真实发送者的 Telegram ID 查询本人记录、额度和基础分）
- `GET /api/v1/internal/telegram/points`（当前会员的可用余额及分页积分流水）
- `POST /api/v1/internal/telegram/resource-submissions`（提交本人确认的草稿，分享凭据不写日志，Bot 不接触 115 源账号凭据）
- `POST /api/v1/internal/telegram/bind`
- `POST /api/v1/internal/telegram/info`
- `POST /api/v1/internal/telegram/media-libraries`
- `PUT /api/v1/internal/telegram/media-libraries/:libraryId/toggle`
- `DELETE /api/v1/internal/telegram/media-libraries/preferences`
- `POST /api/v1/internal/telegram/redeem`
- `POST /api/v1/internal/telegram/reset-password`
- `POST /api/v1/internal/telegram/subscribe`
- `GET /api/v1/internal/tmdb/search`
- `GET /api/v1/internal/tmdb/tv/:id/seasons`
- `PUT /api/v1/internal/subscriptions/:id/approve`
- `PUT /api/v1/internal/subscriptions/:id/reject`

## 相关文档

- [系统架构](/Users/konghang/data/me/github/ember/docs/system-architecture.md)
- [服务入口 README](/Users/konghang/data/me/github/ember/services/api/README.md)
- [Cloudflared 本地联调](/Users/konghang/data/me/github/ember/docs/runbooks/cloudflared-local-testing.md)
- [部署指南](/Users/konghang/data/me/github/ember/docs/runbooks/deployment.md)
