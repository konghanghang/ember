# Telegram 群管能力（网页入群验证、关键词回复与封禁管理）实现方案

> 状态：已完成（已归档）
> 负责人：Ember
> 更新时间：2026-12-08（收口并归档，代码、迁移与单测已随 v2.6.0 发布）

## 背景

当前 Ember 群组依赖第三方群管机器人（如 nmBot）提供入群验证、关键词自动回复和群内封禁管理，存在以下问题：

- 第三方 Bot 与 Ember 后台割裂，入群欢迎消息、群管规则、封禁名单分散在两处维护。
- 仅靠欢迎消息或简单算术按钮对自动化广告号拦截效果有限，需要复用 Ember 现有的 Cloudflare Turnstile 实现网页人机验证。
- 管理员在群内封禁违规账号后，Telegram Bot API 无法拉取全量黑名单，缺少统一的验证历史与封禁名单查看、误伤一键解封入口。

## 目标

本方案在 Ember 现有 `Go API + PostgreSQL + Web 后台 + Python Bot` 架构上新增轻量群管模块，实现：

1. **网页入群验证（Cloudflare Turnstile）**：新成员加入目标群后先禁言，经私聊引导打开 Ember 网页完成 Turnstile 人机验证；通过后解禁、删验证消息并顺延发送原有欢迎消息；支持验证消息内「管理员快捷放行」按钮，以及可配置的超时动作（仅移出或封禁）。
2. **关键词自动回复**：在 Web 后台维护群内关键词回复规则（精确 / 包含 / 正则匹配、HTML 回复、可选跳转按钮、冷却防刷屏、自动撤回、优先级与启停），Bot 运行期缓存热刷新生效。
3. **`/ban` 与 `/unban` 命令及后台封禁管理**：支持管理员在群内回复消息或按 `user_id` 封禁 / 解封群成员，封禁提示附「解除封禁」快捷按钮；同时记录验证日志与封禁名单，在 Web 后台提供「Telegram 群管」页面支持回看与一键解封。

## 非目标

本次明确不做：

- 多群独立配置与多群规则隔离（仅针对已配置的 `TELEGRAM_GROUP_CHAT_ID` 生效）。
- 强制关注频道验证、贴纸验证、算术题验证或 Telegram Premium 自动放行策略。
- 跨群共享反垃圾黑名单（如 CAS / AdBye 联防）与消息内容智能反骚扰风控。
- `/ban` / `/unban` 联动封禁或解封 Ember / Emby 业务账号。
- 修改现有 Web 登录页 Turnstile 开关与校验行为（入群验证使用独立开关，仅共享密钥与站点配置）。

## 当前事实

以当前代码与现行文档为准：

- 相关文档：[docs/system-architecture.md](../../../system-architecture.md)、[docs/reference/api-response-standard.md](../../../reference/api-response-standard.md)、[docs/reference/web-design-guide.md](../../../reference/web-design-guide.md)
- **Bot 群事件与运行期配置**：
  - [services/bot/app/server.py](../../../../services/bot/app/server.py) 当前通过 `MessageHandler(filters.StatusUpdate.NEW_CHAT_MEMBERS, handle_new_member)` 监听入群，且 `set_webhook` / `start_polling` 未显式传 `allowed_updates`（默认不含 `chat_member` 更新）。
  - [services/bot/app/handlers/telegram_handler.py](../../../../services/bot/app/handlers/telegram_handler.py) 的 `handle_new_member` 会在入群时直接按 `telegram_welcome_message_template` 发欢迎消息并在 30 秒后自动删除。
  - [services/bot/app/runtime_settings.py](../../../../services/bot/app/runtime_settings.py) 已提供 30 秒 TTL 的运行期配置缓存，拉取 `TELEGRAM_GROUP_CHAT_ID`、`TELEGRAM_ADMIN_CHAT_ID`、`telegram_approval_admin_ids`、`notify_group_link`、`telegram_welcome_message_template`、`TELEGRAM_MINI_APP_ENABLED`、`TELEGRAM_MINI_APP_URL`。
  - [services/bot/app/server.py](../../../../services/bot/app/server.py) 的 `sync_bot_commands` 已支持按 `BotCommandScopeChatAdministrators` 单独同步群管理员命令。
- **Cloudflare Turnstile 既有能力**：
  - Go 后端 [services/api/internal/services/auth/turnstile.go](../../../../services/api/internal/services/auth/turnstile.go) 已有 `CloudflareTurnstileVerifier`，支持环境变量 `TURNSTILE_SECRET_KEY`、设置项 `turnstile_site_key`、`turnstile_expected_hostname` 以及按 `ExpectedAction` 区分校验场景。
  - Web 前端已有 [services/web/src/components/TurnstileWidget.vue](../../../../services/web/src/components/TurnstileWidget.vue)。
- **Telegram Mini App 既有能力**：
  - Go 后端 [services/api/internal/services/auth/telegram_webapp.go](../../../../services/api/internal/services/auth/telegram_webapp.go) 已有 `VerifyTelegramWebAppInitData`。
  - Web 前端已有 [services/web/src/utils/telegram-webapp.ts](../../../../services/web/src/utils/telegram-webapp.ts)。
- **API → Bot 回调链路**：
  - Go 后端 [services/api/internal/integrations/notifier/notifier.go](../../../../services/api/internal/integrations/notifier/notifier.go) 通过 `X-Internal-Secret` 调用 Bot FastAPI 端点。
- **现有限制**：
  - Telegram 群聊 InlineKeyboard 不支持直接放 `web_app` 按钮，需通过 `t.me/<bot>?start=verify_<token>` 跳转私聊后再发 `web_app`（或私聊一次性 URL）按钮，从而同时防止群内他人代点。
  - Telegram Bot API 不提供拉取群全量黑名单的接口，需由系统自行持久化封禁记录并通过 `chat_member` 事件保持增量同步。

## 方案设计

### 1. 用户可见行为

- **新增能力**：
  - 开启入群验证后，新成员进群被临时禁言，群内出现带「去验证」与「管理员放行」按钮的提示消息；本人点按钮跳私聊完成网页 Turnstile 验证后自动解禁并收到欢迎消息。
  - 群内普通消息命中已启用关键词规则时，Bot 按规则自动回复（支持冷却与自动撤回）。
  - 群管理员 / Bot 管理员可在群内使用 `/ban`、`/unban` 管理违规成员；封禁结果消息附「解除封禁」快捷按钮。
  - Web 管理后台新增「Telegram 群管」页面，包含 3 个 Tab：**关键词回复**、**验证记录**、**封禁名单（支持一键解封）**；设置中心 Telegram 区块新增入群验证配置项。
  - Web 公开路由新增 `/verify-group` 验证页，展示倒计时、验证状态与 Turnstile 组件。
- **修改现有行为**：
  - 当 `telegram_group_verify_enabled=true` 时，新成员入群不再立即发送欢迎消息，改为验证通过（或管理员放行）后顺延触发原有欢迎消息逻辑。
- **保持不变的行为**：
  - `telegram_group_verify_enabled=false`（默认关闭）时，入群欢迎消息、命令菜单、通知链路与现有行为完全一致。
  - 现有登录 Turnstile 开关（`turnstile_login_enabled`）与登录校验逻辑不变。
  - `/ban`、`/unban` 不影响 Ember 用户表与 Emby 账号状态。
- **前端设计与交互规范**：
  - 前端实现必须遵守 Ember 风格；设计与交互基线以 [docs/reference/web-design-guide.md](../../../reference/web-design-guide.md) 为准（复用到位的 `EmberPageHeaderCard`、`EmberFilterPanel`、`EmberTableCard`、`EmberFormDialog`、`EmberEmptyStateCard` 等基础组件，遵循文案克制规则）。
  - 本方案不存在偏离规范的特例；`/verify-group` 作为轻量公开校验页，沿用 `LoginView` 的暖白底色、居中卡片与 `TurnstileWidget` 外观基线。

### 2. 数据与模型

所有新增数据库对象遵循 `snake_case` 表/列/索引名、GORM 显式 `gorm:"column:xxx"`、JSON `camelCase`，并提供幂等 SQL migration（`infrastructure/database/YYYYMMDD_NN_telegram_group_moderation.sql`，可重复执行，无需历史数据回填）。

#### 2.1 新增系统配置项（`settings` 表 + `internal/config/config.go`）

| Key | 类型 | 默认值 | 说明 |
|-----|------|--------|------|
| `telegram_group_verify_enabled` | bool | `false` | 是否开启群入群网页验证（开启时需已配置 `TELEGRAM_GROUP_CHAT_ID` 与 Turnstile） |
| `telegram_group_verify_timeout_seconds` | int | `120` | 验证超时时长（秒，允许范围 30–600） |
| `telegram_group_verify_timeout_action` | string | `kick` | 超时动作：`kick`（移出不拉黑，允许重进）或 `ban`（封禁） |
| `telegram_group_verify_ban_seconds` | int | `0` | 仅当 `timeout_action=ban` 时生效；`0` 表示永久封禁，正整数表示限时封禁秒数 |

#### 2.2 `telegram_group_verifications`（入群验证记录表）

| 列名 | 类型 | 约束 / 索引 | 说明 |
|------|------|-------------|------|
| `id` | `VARCHAR(32)` | PK | CUID |
| `chat_id` | `BIGINT` | `NOT NULL`, 联合索引 `(chat_id, telegram_user_id, status)` | 群 Chat ID |
| `telegram_user_id` | `BIGINT` | `NOT NULL` | 待验证用户 Telegram ID |
| `telegram_username` | `VARCHAR(64)` | `NOT NULL DEFAULT ''` | 用户名快照 |
| `telegram_display_name` | `VARCHAR(128)` | `NOT NULL DEFAULT ''` | 昵称快照 |
| `token_hash` | `VARCHAR(64)` | `UNIQUE NOT NULL` | 一次性验证 token 的 SHA-256 摘要 |
| `prompt_message_id` | `BIGINT` | `NULL` | 群内验证提示消息 ID（用于清理） |
| `status` | `VARCHAR(24)` | `NOT NULL`, 索引 `(status, expires_at)` | `pending` / `passed` / `manual_passed` / `expired_kicked` / `expired_banned` / `left` |
| `resolved_by_telegram_id` | `BIGINT` | `NULL` | 管理员快捷放行时的操作者 ID |
| `expires_at` | `TIMESTAMPTZ` | `NOT NULL` | 过期时间 |
| `resolved_at` | `TIMESTAMPTZ` | `NULL` | 完成或清理时间 |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | `NOT NULL` | 审计时间 |

#### 2.3 `telegram_keyword_rules`（关键词回复规则表）

| 列名 | 类型 | 约束 / 索引 | 说明 |
|------|------|-------------|------|
| `id` | `VARCHAR(32)` | PK | CUID |
| `name` | `VARCHAR(100)` | `NOT NULL` | 规则名称 |
| `match_type` | `VARCHAR(16)` | `NOT NULL` | `exact` / `contains` / `regex` |
| `pattern` | `TEXT` | `NOT NULL` | 匹配表达式（`exact`/`contains` 支持换行分隔多个关键词；`regex` 为单条正则，保存时用 Go `regexp.Compile` 校验且限制长度） |
| `reply_text` | `TEXT` | `NOT NULL` | 回复文案（支持 Telegram HTML 子集） |
| `reply_buttons` | `JSONB` | `NOT NULL DEFAULT '[]'` | 可选按钮数组 `[{"text":"...","url":"https://..."}]` |
| `cooldown_seconds` | `INT` | `NOT NULL DEFAULT 10` | 单群同规则冷却秒数（`0` 不限制） |
| `delete_after_seconds` | `INT` | `NOT NULL DEFAULT 0` | 自动撤回秒数（`0` 不撤回） |
| `priority` | `INT` | `NOT NULL DEFAULT 100` | 优先级（数字越小越先匹配，命中首条即止） |
| `enabled` | `BOOLEAN` | `NOT NULL DEFAULT TRUE`, 索引 `(enabled, priority)` | 启停状态 |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | `NOT NULL` | 审计时间 |

#### 2.4 `telegram_group_bans`（群封禁名单表）

| 列名 | 类型 | 约束 / 索引 | 说明 |
|------|------|-------------|------|
| `id` | `VARCHAR(32)` | PK | CUID |
| `chat_id` | `BIGINT` | `NOT NULL`, 联合索引 `(chat_id, telegram_user_id, status)` | 群 Chat ID |
| `telegram_user_id` | `BIGINT` | `NOT NULL` | 被封用户 Telegram ID |
| `telegram_username` | `VARCHAR(64)` | `NOT NULL DEFAULT ''` | 用户名快照 |
| `telegram_display_name` | `VARCHAR(128)` | `NOT NULL DEFAULT ''` | 昵称快照 |
| `source` | `VARCHAR(24)` | `NOT NULL` | `command`（`/ban`） / `verify_timeout`（验证超时封禁） / `telegram_native`（Telegram 客户端手动封禁同步） |
| `reason` | `VARCHAR(255)` | `NOT NULL DEFAULT ''` | 封禁原因 |
| `operator_telegram_id` | `BIGINT` | `NULL` | 操作管理员 Telegram ID |
| `operator_name` | `VARCHAR(128)` | `NOT NULL DEFAULT ''` | 操作者名称（Telegram 管理员或后台管理员） |
| `expires_at` | `TIMESTAMPTZ` | `NULL` | `NULL` 表示永久封禁 |
| `status` | `VARCHAR(16)` | `NOT NULL`, 索引 `(status, created_at)` | `active` / `unbanned` / `expired` |
| `unbanned_at` | `TIMESTAMPTZ` | `NULL` | 解封时间 |
| `unbanned_by` | `VARCHAR(128)` | `NOT NULL DEFAULT ''` | 解封操作者 |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | `NOT NULL` | 审计时间 |

### 3. 接口与边界

所有列表接口遵循 [api-response-standard.md](../../../reference/api-response-standard.md)，统一返回 `{ data, total, page, pageSize }` 与 `camelCase` 字段。

#### 3.1 公开验证页 API（无需登录，受一次性 `token` 与 Turnstile 保护）

- `GET /api/v1/telegram/group-verify/:token`
  - 返回验证单摘要：`{ status, displayName, expiresAt, turnstileSiteKey, requireInitData }`（不暴露敏感内部字段）。
- `POST /api/v1/telegram/group-verify/:token/submit`
  - 请求：`{ turnstileToken, initData? }`
  - 校验顺序：验证单存在且为 `pending` 未过期 → 若传入或要求 `initData` 则调用 `VerifyTelegramWebAppInitData` 核对 `user.id == telegram_user_id` → 调用 `CloudflareTurnstileVerifier`（`ExpectedAction: "telegram_group_verify"`）校验 `turnstileToken` → 原子更新状态为 `passed` → 同步调用 Bot 内部接口执行解禁与清理。

#### 3.2 管理后台 API（管理员鉴权）

- 关键词规则：
  - `GET /api/v1/admin/telegram/keyword-rules`
  - `POST /api/v1/admin/telegram/keyword-rules`
  - `PUT /api/v1/admin/telegram/keyword-rules/:id`
  - `DELETE /api/v1/admin/telegram/keyword-rules/:id`
- 验证记录：
  - `GET /api/v1/admin/telegram/verifications`（支持按 `status`、`keyword` 筛选与分页）
- 封禁名单：
  - `GET /api/v1/admin/telegram/group-bans`（支持按 `status`、`keyword` 筛选与分页）
  - `POST /api/v1/admin/telegram/group-bans/:id/unban`（调用 Bot 执行 `unban_chat_member(only_if_banned=True)` 并更新记录为 `unbanned`）

#### 3.3 Bot Internal API（`X-Internal-Secret` 鉴权）

- `POST /api/v1/internal/telegram/group-verify/create`：Bot 收到新成员入群后创建 `pending` 记录并返回一次性明文 `token` 与 `expiresAt`。
- `POST /api/v1/internal/telegram/group-verify/attach-message`：回填群内验证提示 `promptMessageId`。
- `POST /api/v1/internal/telegram/group-verify/resolve`：Bot 管理员点击快捷放行、用户提前退群或超时清理后回写终态。
- `GET /api/v1/internal/telegram/keyword-rules`：Bot 拉取已启用规则列表（带 30 秒 TTL 缓存，后台增删改后可主动触发 Bot 刷新）。
- `POST /api/v1/internal/telegram/group-bans/record`：Bot 执行 `/ban`、超时封禁或捕获 Telegram 原生封禁事件时记录/更新封禁单。
- `POST /api/v1/internal/telegram/group-bans/unban`：Bot 执行 `/unban`、封禁消息快捷解封或捕获原生解封事件时更新记录状态。

#### 3.4 API → Bot FastAPI 内部回调端点（`X-Internal-Secret` 鉴权）

- `POST /internal/group-verify/pass`：网页验证成功后，由 Go API 调用 Bot 恢复群发言权限、删除群内验证提示消息并顺延发送欢迎消息。
- `POST /internal/group-verify/expire`：Go 定时任务扫描到过期 `pending` 记录后，调用 Bot 执行移出或封禁并删除验证消息。
- `POST /internal/group-bans/unban`：Web 后台点击「一键解封」时，Go API 调用 Bot 执行 `unban_chat_member(only_if_banned=True)`。
- `POST /internal/keyword-rules/refresh`：后台修改关键词规则后通知 Bot 失效本地规则缓存（fire-and-forget，失败不影响 30 秒 TTL 兜底）。

#### 3.5 Bot 群内命令与交互

- `/ban [时长] [原因]`（回复消息触发，或 `/ban <user_id> [时长] [原因]`）：时长支持 `10m` / `2h` / `7d`，省略为永久；仅群管理员或 Bot 管理员可用；菜单仅注册到 `BotCommandScopeChatAdministrators`。
- `/unban`（回复消息或 `/unban <user_id>`）：调用 `unban_chat_member(only_if_banned=True)`；权限与菜单作用域同 `/ban`。
- Callback 按钮：
  - `gv:approve:<verificationId>`：验证提示消息上的「管理员放行」，仅群管理员/Bot 管理员有效。
  - `gb:unban:<banId>`：封禁提示消息上的「解除封禁」，仅群管理员/Bot 管理员有效。

### 4. 关键流程

#### 4.1 入群网页验证主链路

1. 用户加入已配置的 `TELEGRAM_GROUP_CHAT_ID`，Bot 通过 `chat_member` 更新捕获状态由非成员变为 `member`（忽略 Bot 自身、其他 Bot 与群管理员）。
2. Bot 读取运行期配置：若 `telegram_group_verify_enabled=false`，走原有欢迎消息逻辑；若为 `true`，先调用 `restrict_chat_member` 禁言，再调 API `group-verify/create` 获取一次性 `token` 与 `expiresAt`。
3. Bot 在群内发送验证提示消息（@用户、倒计时提示、按钮 1「前往人机验证」指向 `https://t.me/<bot_username>?start=verify_<token>`、按钮 2「管理员放行」），并回填 `promptMessageId`。
4. 用户点按钮进入 Bot 私聊触发 `/start verify_<token>`：Bot 校验 `from_user.id` 与记录所属用户一致后，下发「打开验证页」按钮（开启 Mini App 时用 `WebAppInfo(url=<mini_app_url>/verify-group?token=<token>)`，否则发私聊一次性 URL）。
5. 用户在 `/verify-group` 完成 Turnstile 校验并提交 → Go API 验签与校验 Turnstile → 原子标记 `passed` → 调用 Bot `/internal/group-verify/pass` → Bot 恢复群内默认权限、删除验证消息并顺延发送欢迎消息。

#### 4.2 超时清理与提前退群

1. Go `cron` 每 30 秒扫描 `status='pending' AND expires_at <= now` 的记录（统一使用 `CRON_TIMEZONE` 配置，数据库存 `TIMESTAMPTZ`）。
2. 对每条到期记录调用 Bot `/internal/group-verify/expire`：
   - `timeout_action=kick`：`ban_chat_member` 后立即 `unban_chat_member`，标记 `expired_kicked`。
   - `timeout_action=ban`：按 `ban_seconds` 执行限时或永久 `ban_chat_member`，标记 `expired_banned` 并写入 `telegram_group_bans`（`source='verify_timeout'`）。
   - 删除群内验证提示消息。
3. 若用户在 `pending` 期间主动退群，Bot 在 `chat_member` 更新中将其标记为 `left` 并删除验证提示消息。

#### 4.3 关键词回复匹配

1. Bot 监听目标群非命令、非 Bot 发出的普通文本消息。
2. 从本地 TTL 缓存读取启用规则，按 `priority` 升序匹配：
   - `exact`：去除首尾空白后大小写不敏感全等；
   - `contains`：大小写不敏感子串命中；
   - `regex`：使用安全正则匹配（单条匹配受控，避免复杂回溯）。
3. 命中首条规则后检查内存冷却 Map（key 为 `(chat_id, rule_id)`）：未冷却则回复 `reply_text` 与可选 URL 按钮，并按 `delete_after_seconds` 异步撤回。

#### 4.4 `/ban`、`/unban` 与黑名单同步

1. 管理员执行 `/ban`：校验操作者为群管理员或 Bot 管理员 → 校验目标不是群主、管理员或 Bot 自身 → 解析可选时长与原因 → 调用 `ban_chat_member`（若为回复触发则尝试删除原违规消息）→ 写入 `telegram_group_bans` → 群内发简短封禁回执（附「解除封禁」按钮，可配置短时自动清理）。
2. 管理员执行 `/unban` 或点击「解除封禁」按钮（或 Web 后台点击「一键解封」）：调用 `unban_chat_member(only_if_banned=True)` → 更新对应活跃记录为 `unbanned`。
3. Bot 通过 `chat_member` 更新捕获管理员在 Telegram 原生客户端手动封禁 / 解封的变更，幂等同步到 `telegram_group_bans`（`source='telegram_native'`）。

### 5. 失败路径与边界条件

- **Turnstile 未配置完整**：后台保存 `telegram_group_verify_enabled=true` 时，Go 校验 `TURNSTILE_SECRET_KEY`、`turnstile_site_key` 与 `TELEGRAM_GROUP_CHAT_ID` 均已就绪，否则拒绝开启并返回明确提示。
- **Bot 缺少群管理员权限**：调用 `restrict_chat_member` / `ban_chat_member` / `delete_message` 返回 `Forbidden` / `BadRequest` 时，记录带 `chatId`、`userId` 的结构化告警日志，不崩溃进程；`/ban` / `/unban` 向管理员返回明确缺权提示。
- **解禁后 Bot 回调短暂失败**：网页验证通过后若 `/internal/group-verify/pass` 失败，保留错误日志并向前端返回“验证已通过但解禁同步延迟，请联系管理员”或支持幂等重试，避免重复消耗 Turnstile token 后无法恢复。
- **重复进群 / 并发回调**：同一用户在 `pending` 期间重进群时，旧记录自动作废并删除旧提示消息；`passed` / `manual_passed` / `expired_*` 状态转换使用数据库条件更新（`WHERE status = 'pending'`）保证幂等。
- **Webhook 与 Polling `allowed_updates` 兼容**：在 [services/bot/app/server.py](../../../../services/bot/app/server.py) 的 `set_webhook` 与 `start_polling` 显式传入包含 `message`、`callback_query`、`chat_member` 的 `allowed_updates`，不影响既有命令与审批回调。
- **正则安全性**：Go 后端保存 `regex` 规则时校验 `regexp.Compile` 合法性与最大长度（如 256 字符），Python 侧捕获编译/匹配异常并跳过异常规则，避免单条规则阻塞群消息处理。
- **安全与权限边界**：`token` 仅在数据库保存 SHA-256 摘要，不打印明文 `token` 或 `turnstileToken`；`/ban` 严格拒绝封禁群主、群管理员与 Bot 自身。

## 影响范围

涉及的子系统：

- **API（`services/api`）**：
  - 新增 3 张表模型及幂等 SQL migration（`infrastructure/database/`）。
  - 扩展 `internal/config/config.go` 新增 4 个入群验证配置项。
  - 新增 `internal/services/telegram/` 群管服务（验证单、关键词规则、封禁名单）、`internal/handlers/` 对应公开/管理/内部路由、扩展 `internal/integrations/notifier/` 与 `internal/app/cron.go` 超时清理任务。
  - 复用 `CloudflareTurnstileVerifier`（支持通用 action 入参）与 `VerifyTelegramWebAppInitData`。
- **Web（`services/web`）**：
  - 公开路由新增 `/verify-group` 页面（复用 `TurnstileWidget.vue` 与 `telegram-webapp.ts`）。
  - 设置中心 Telegram 区块新增入群验证开关、超时秒数、超时动作与封禁时长配置。
  - 管理后台新增「Telegram 群管」页面（关键词回复、验证记录、封禁名单 3 个 Tab）及对应 API/类型定义（`src/types/api.ts`）。
- **Bot（`services/bot`）**：
  - [server.py](../../../../services/bot/app/server.py) 显式声明 `allowed_updates`（加入 `chat_member`），注册群管 Handler、`/ban` & `/unban` 管理员命令与 4 个 FastAPI 内部回调端点。
  - 新增群管 handler 模块（入群验证、关键词匹配与冷却、`/ban` & `/unban`、快捷按钮回调、`chat_member` 黑名单同步），扩展 `api_client.py` 与 `runtime_settings.py`。
- **配置/部署**：
  - 复用已有 `TURNSTILE_SECRET_KEY`、`turnstile_site_key`、`turnstile_expected_hostname`、`TELEGRAM_GROUP_CHAT_ID`、`TELEGRAM_MINI_APP_URL`，无新增必填环境变量。
  - 部署前需确认 Bot 在目标群具备管理员权限（限制成员、删除消息）。
- **文档**：
  - 落地后已同步更新 [docs/system-architecture.md](../../../system-architecture.md) 与 [docs/reference/configuration-reference.md](../../../reference/configuration-reference.md)。

## 实施状态与收口条件

- **已完成项**：
  1. 需求澄清、方案定稿与幂等 SQL migration（`infrastructure/database/20261202_02_telegram_group_moderation.sql`）及 `VerifySchema` 注册。
  2. Go API 数据模型、4 项运行期配置与前置校验、`GroupModerationService`、`TelegramModerationHandler`、`BotNotifier` 回调、30 秒超时清理 Cron 及单元测试。
  3. Python Bot `group_moderation_handler.py`、`allowed_updates` 显式启用 `chat_member`、`/ban` & `/unban` 群管理员命令、4 个 FastAPI 内部回调端点及全量 `pytest` 通过。
  4. Web 公开验证页 `/verify-group`、设置中心入群验证配置区、管理后台「Telegram 群管」3 Tab 页面（关键词回复、验证记录、封禁名单与一键解封）、Vitest 单测与生产构建通过（提交 `75033d32`、`abba6747`、`bb857591`，已随 `v2.6.0` / `v2.6.1` 发布）。
  5. `docs/system-architecture.md` 与 `docs/reference/configuration-reference.md` 同步完成。
- **验收边界**：上述结论覆盖 API / Web / Bot 代码、数据库迁移与自动化单测；测试群端到端手工联调未在本归档中记为已完成，按用户确认保留该验收边界并归档。
- **归档状态**：已于 2026-12-08 迁入 `docs/archive/plan/bot-telegram/telegram-group-moderation.md`，仅保留历史追溯价值。

## 验证方式

### 编译/测试

所有测试必须 mock Telegram Bot API、Cloudflare Turnstile 与内部 HTTP 调用，不得触发真实外部请求：

- API（`workdir: services/api`）：`go test ./...`、`go vet ./...`、`go build ./...`
  - 覆盖：Turnstile action 校验、`pending` 状态并发幂等、超时扫描分支（`kick` vs `ban`）、正则规则校验、封禁/解封状态流转。
- Web（`workdir: services/web`）：`npm run test`、`npm run build`
  - 覆盖：`/verify-group` 提交与错误态、群管后台 3 个 Tab 的表单校验与解封交互。
- Bot（`workdir: services/bot`）：`python -m py_compile main.py`、`python -m pytest tests`
  - 覆盖：入群禁言与欢迎消息顺延、私聊 `/start verify_<token>` 本人校验、管理员放行回调、关键词三类匹配与冷却、`/ban` & `/unban` 权限与防误封校验、`chat_member` 同步。

### 手工验证（测试群）

- 开启入群验证后，用测试号进群 → 验证被禁言、私聊打开网页通过 Turnstile 后自动解禁并收到欢迎消息。
- 测试号进群不操作等待超时 → 验证按配置被移出（允许重进）或封禁，且验证消息被清理。
- 管理员点击验证消息上的「管理员放行」与封禁消息上的「解除封禁」按钮 → 验证生效且普通群员点击无效。
- 群内触发精确/包含/正则关键词 → 验证回复、冷却与自动撤回生效；后台修改规则后生效。
- 群内执行 `/ban`、`/unban`，并在 Web 后台查看验证记录与封禁名单、执行一键解封。

## 落地后文档处理

- 已将新增数据表、API 边界、Bot 群管职责与配置项提炼同步到 [docs/system-architecture.md](../../../system-architecture.md) 与 [docs/reference/configuration-reference.md](../../../reference/configuration-reference.md)。
- 已迁入 `docs/archive/plan/bot-telegram/telegram-group-moderation.md` 并同步更新 [docs/plan/README.md](../../../plan/README.md)、[docs/archive/README.md](../../README.md)、[docs/proposals/plan-inventory.md](../../../proposals/plan-inventory.md) 与 [docs/proposals/README.md](../../../proposals/README.md)。
