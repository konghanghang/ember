# Bot 入口引导、Deep-Link 一键绑定与快捷菜单面板实现方案

> 状态：已归档（随 `v2.5.2` 发布）
> 负责人：Ember
> 更新时间：2026-12-02

## 背景

这个问题为什么现在要解决：

- 当前 Bot 仅注册了 `/search`、`/bind`、`/count`、`/info`、`/libraries`、`/redeem`、`/resetpw` 等零散命令，没有 `/start` 和 `/help` 入口，新用户点开私聊后看不到任何引导。
- 账号绑定目前只能让用户在 Web 账号中心生成 6 位验证码后，手动复制并私聊发送 `/bind <code>`，移动端操作链路偏长。
- 随着后续用户自助查询和运维命令增加，纯文本命令记忆成本会越来越高，需要一个可复用的私聊主菜单面板作为统一交互入口。

## 目标

本方案要实现：

1. 新增私聊 `/start` 与 `/help` 命令，提供简洁的使用说明和 Inline Keyboard 快捷主菜单面板。
2. 支持 Telegram Deep-Link 一键绑定（`https://t.me/<botUsername>?start=bind_<code>`），兼容现有手动 `/bind <code>` 链路。
3. 在设置中心新增可选配置 `TELEGRAM_BOT_USERNAME`，并在 Web 账号中心生成绑定码时提供“打开 Telegram 一键绑定”入口。
4. 统一私聊主菜单的回调路由约定，为后续新增用户自助功能提供可扩展的按钮挂点。

## 非目标

本次明确不做：

- 不改变群聊菜单策略：群聊默认仍不写入命令菜单，`/start` 与主菜单面板仅面向私聊。
- 不替换或废弃现有 `/bind <code>` 手动绑定命令。
- 不在 API 启动期主动调用 Telegram `getMe` 拉取 Bot 用户名，避免后端新增对 Telegram 外网 API 的强依赖。
- 不引入 Telegram Mini App 或复杂多级对话状态机。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：
  - `docs/system-architecture.md`
  - `docs/reference/bot-architecture-reference.md`
  - `docs/reference/api-endpoint-catalog.md`
  - `docs/reference/web-design-guide.md`
- 相关服务/页面/模型：
  - `services/bot/app/server.py`
  - `services/bot/app/handlers/telegram_handler.py`
  - `services/bot/app/formatters/message_formatter.py`
  - `services/api/internal/handlers/telegram.go`
  - `services/api/internal/services/telegram/service.go`
  - `services/api/internal/config/config.go`
  - `services/web/src/views/console/AccountCenterView.vue`
  - `services/web/src/types/api.ts`
- 当前行为：
  - `POST /api/v1/telegram/bindcode` 仅返回 `{ code, expiresAt }`。
  - `POST /api/v1/internal/telegram/bind` 负责校验 `telegramId + code` 并完成绑定，失败统一返回反枚举错误文案。
  - Bot 未注册 `/start` 和 `/help`，私聊命令菜单当前有 7 项。
  - 配置中心尚未定义 `TELEGRAM_BOT_USERNAME`。
- 现有限制：
  - 新用户私聊点击 Telegram 默认的“Start”按钮后无任何响应。
  - Web 端无法直接构造跳转 Bot 的 Deep-Link。

## 方案设计

### 1. 用户可见行为

- 新增能力：
  - 私聊发送 `/start`（无参数）时，Bot 回复欢迎引导并附带快捷主菜单按钮（如：账号信息、媒体库偏好、我的求片、最近入库、排行榜、帮助说明；未落地的功能按钮按模块上线节奏接入，不展示不可用死按钮）。
  - 私聊通过 Deep-Link 触发 `/start bind_<code>` 时，Bot 自动提取 `<code>` 并调用既有绑定校验接口，直接返回绑定成功或统一失败提示；绑定成功后顺带展示主菜单入口。
  - 私聊发送 `/help` 时，按角色区分展示可用命令说明（普通用户仅见用户命令；配置管理员额外可见管理员命令概要）。
  - Web 账号中心生成绑定码后，若后端返回 `deepLink`，在现有验证码展示区直接提供“在 Telegram 中一键绑定”跳转按钮，同时保留复制 `/bind <code>` 的传统方式。
- 修改现有行为：
  - 私聊命令菜单新增 `start`（打开主菜单）与 `help`（查看帮助）。
- 哪些现有行为必须保持不变：
  - `/bind <code>` 手动绑定、反账号枚举错误语义、绑定码有效期和单次使用约束保持不变。
  - 群聊中收到 `/start` 或 `/help` 不弹出私聊主菜单，仅提示或忽略，避免群内刷屏；群菜单自动清理策略保持不变。
- 前端约束：
  - 前端实现必须遵守 Ember 风格；设计与交互基线以 `docs/reference/web-design-guide.md` 为准。
  - 一键绑定入口复用 `AccountCenterView.vue` 既有 Telegram 绑定卡片与按钮样式，不新增独立弹窗或冗余说明文案；无偏离规范的特例。

### 2. 数据与模型

> 本次不涉及数据库表结构变更，不需要 SQL migration。

- 新增运行期配置项（写入 `services/api/internal/config/config.go` 配置定义，归入现有 Telegram 配置组）：
  - `TELEGRAM_BOT_USERNAME`：可选，非敏感，无需重启生效；保存时自动去除前导 `@` 与首尾空白，校验仅允许字母、数字和下划线。

### 3. 接口与边界

- 修改现有 API：
  - `POST /api/v1/telegram/bindcode`
    - 响应保持向后兼容：`{ code, expiresAt, botUsername?, deepLink? }`
    - 当 `TELEGRAM_BOT_USERNAME` 非空时，`deepLink` 为 `https://t.me/<botUsername>?start=bind_<code>`；未配置时省略或返回空字符串，前端自动隐藏一键跳转按钮。
- 新增 Bot 命令与回调：
  - `CommandHandler("start", ...)`：区分无参引导与 `bind_<code>` Deep-Link 参数。
  - `CommandHandler("help", ...)`：按私聊身份渲染帮助文本。
  - `CallbackQueryHandler(..., pattern=r"^menu:")`：承接主菜单面板回调（如 `menu:home`、`menu:info`、`menu:libraries`、`menu:help` 等），后续用户自助命令直接复用该前缀扩展。
- 哪些调用方会受影响：
  - `services/web/src/types/api.ts` 中的 `TelegramBindCodeResponse` 增加可选字段 `botUsername?: string`、`deepLink?: string`。
  - `services/web/src/views/console/AccountCenterView.vue` 根据 `deepLink` 条件渲染一键跳转按钮。
  - `services/web/src/views/admin/SettingsView.vue` 通过既有动态配置列表自动展示 `TELEGRAM_BOT_USERNAME`（无需定制新页面）。

### 4. 关键流程

1. 管理员在设置中心填写 `TELEGRAM_BOT_USERNAME`（不含 `@`）。
2. 用户在 Web 账号中心点击“生成绑定码”，API 生成绑定码并拼装 `deepLink` 返回。
3. 用户点击“在 Telegram 中一键绑定”，Telegram 客户端打开与 Bot 的私聊并发送 `/start bind_<code>`。
4. Bot 仅在私聊场景下解析 `bind_` 前缀参数，复用 `api_client.bind_account(telegram_id, code)` 调用 `POST /api/v1/internal/telegram/bind`。
5. 绑定成功后回复成功消息并附带主菜单 Inline Keyboard；用户点击面板按钮时通过 `menu:*` 回调直接触发对应查询或编辑当前面板消息。

### 5. 失败路径与边界条件

- `TELEGRAM_BOT_USERNAME` 未配置或含非法字符：API 不返回 `deepLink`，Web 保持现有复制 `/bind <code>` 体验；配置保存阶段拒绝非法用户名格式。
- Deep-Link 参数格式非法（非 `bind_` 前缀或 `code` 为空/超长）：不透传给后端绑定接口，直接按普通 `/start` 引导处理并提示重新在网页获取绑定码。
- 绑定码过期、已使用或账号已绑定：沿用后端统一反枚举 400 错误，Bot 展示既有通用失败提示，不泄露账号归属。
- 群聊触发 `/start bind_<code>`：拒绝在群内执行绑定并提示前往私聊，防止验证码在群聊上下文中暴露。
- 主菜单回调对应的原消息过旧无法编辑：优雅降级为发送新消息或弹窗 toast 提示，不抛出未捕获异常。

## 影响范围

涉及的子系统：

- API：`services/api/internal/config/config.go`、`services/api/internal/handlers/telegram.go` 及对应单测。
- Web：`services/web/src/types/api.ts`、`services/web/src/views/console/AccountCenterView.vue`。
- Bot：`services/bot/app/server.py`、`services/bot/app/handlers/telegram_handler.py`、`services/bot/app/formatters/message_formatter.py` 及 `services/bot/tests/`。
- 配置/部署：新增可选配置项 `TELEGRAM_BOT_USERNAME`，无需改 Docker Compose 或强制补环境变量。
- 文档：同步更新 `docs/reference/bot-architecture-reference.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/configuration-reference.md`。

## 验证方式

### 编译/测试

- `services/api`：`go test ./...`、`go vet ./...`、`go build ./...`
- `services/web`：`npm run test`、`npm run build`
- `services/bot`：`python -m py_compile main.py`、`python -m pytest tests`

### 手工验证

- 配置 `TELEGRAM_BOT_USERNAME` 后，在 Web 账号中心生成绑定码，确认出现一键绑定按钮且链接格式正确；清空该配置后按钮自动隐藏。
- 私聊点击 Deep-Link 触发 `/start bind_<code>`，确认自动完成绑定并展示主菜单；使用过期码触发时返回统一错误提示。
- 私聊直接发送 `/start`、`/help` 与点击主菜单按钮，确认界面清晰、无死按钮；群聊发送 `/start` 不刷出私聊面板。

## 状态与推进清单

- 已完成项：
  - API 新增 `TELEGRAM_BOT_USERNAME` 配置项与校验，扩展 `POST /api/v1/telegram/bindcode` 按需返回 `botUsername` 与 `deepLink`，并补齐单测。
  - Web `AccountCenterView.vue` 在返回 `deepLink` 时展示 Ember 风格“在 Telegram 中一键绑定”按钮，并补齐 Vitest 单测。
  - Bot 新增私聊 `/start`（含 `bind_<code>` Deep-Link 一键绑定）、`/help`（按角色分级）与 `menu:*` 主菜单面板回调，同步命令菜单并补齐 pytest 单测。
  - 参考文档（`bot-architecture-reference.md`、`api-endpoint-catalog.md`、`configuration-reference.md`）已同步更新。
- 剩余项：无（已合入 `master` 并随 `v2.5.2` 发布）。
- 归档说明：稳定契约已沉淀至 `docs/reference/bot-architecture-reference.md`、`docs/reference/api-endpoint-catalog.md` 与 `docs/reference/configuration-reference.md`，本文件仅保留历史追溯价值，已移入 `docs/archive/plan/bot-telegram/bot-onboarding-and-menu.md`。

## 落地后文档处理

落地后应同步处理：

- 将 `/start`、`/help`、Deep-Link 绑定与 `menu:*` 回调契约沉淀到 `docs/reference/bot-architecture-reference.md`。
- 在 `docs/reference/configuration-reference.md` 补充 `TELEGRAM_BOT_USERNAME` 说明，在 `docs/reference/api-endpoint-catalog.md` 补充 `bindcode` 响应字段。
- 满足归档条件后，将本文件移入 `docs/archive/plan/bot-telegram/bot-onboarding-and-menu.md` 并更新 `docs/plan/README.md`。
