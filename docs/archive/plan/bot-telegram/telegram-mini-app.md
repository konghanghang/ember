# Telegram Mini App（全站复用）实现方案

> 状态：已完成（已归档）
> 负责人：Ember
> 更新时间：2026-12-08（收口并归档，代码与单测已随 v2.6.0 发布）

## 背景

这个问题为什么现在要解决：

- 当前 Telegram Bot 已具备引导菜单、用户自助查询、主动预警和管理员快捷运维，但聊天流交互天然受限于纯文本展示与 `callback_data ≤ 64B`，不适合承载追剧日历海报墙、求片选季、媒体库勾选、个人观看画像图表、套餐对比续费及后台用户/设备管理等富交互场景。
- 当前外部浏览器的 Telegram Login Widget 仍需要跳转外部浏览器并完成一次授权确认，移动端体验存在割裂；而在 Telegram 内置 WebView 打开 Mini App 可通过官方 `initData` 实现已绑定用户点开即静默登录。
- Ember 已有完整的 Vue 3 Web 端（用户控制台 + 管理员后台）与统一 JWT 鉴权体系，直接全站复用现有 `services/web` 接入 Mini App，可以最低维护成本提供移动端原生级入口，同时完整保留现有所有 Bot 命令与推送能力。

## 目标

本方案要实现：

1. **后端 Mini App `initData` 验签登录与顺手绑定**：
   - 新增 `POST /api/v1/login/telegram-webapp`，严格按 Telegram WebApp 官方规范校验 `initData` 的 HMAC-SHA256 签名与 `auth_date` 时效，为已绑定用户静默签发统一 JWT。
   - 新增 `POST /api/v1/telegram/bind-webapp`（需登录 JWT），允许未绑定用户在 Mini App 内使用账号密码登录（或注册）后，直接复用当前 `initData` 一键完成 Telegram 绑定，无需复制 6 位绑定码。
2. **全站复用与平滑未绑定体验**：
   - `services/web` 在入口加载 Telegram WebApp SDK（按环境检测，普通浏览器零侵入）；检测到有效 `initData` 时自动静默登录并进入目标页面。
   - 未绑定用户静默登录返回未绑定状态时，自动回落到现有登录页，顶部展示温和提示，支持账号密码登录/注册，并可勾选「登录后自动绑定当前 Telegram」（或在账号中心一键绑定）。
   - 适配 Telegram Mini App 视口（安全区、`BackButton`、主题/滚动边界），优先保证用户端全部页面及管理员高频运维页在手机窄屏下可用顺手；复杂后台页保持可访问不删除。
3. **Bot 侧 Mini App 入口挂载（不破坏现有命令）**：
   - 在 `/start` 主菜单面板与主动提醒消息（到期预警、保号临检等）中，当启用 Mini App 时提供 `web_app` 按钮直接拉起对应页面（如首页或续费页）。
   - 启用 Mini App 时同步将私聊左下角菜单按钮设为 `MenuButtonWebApp`（输入框打 `/` 仍可使用全部现有命令）；关闭时自动恢复为默认 `MenuButtonCommands`，确保开关完全可逆。

## 非目标

本次明确不做：

- 不新建独立的 Mini App 前端工程或重做一套简化版 Web UI；完全复用现有 `services/web`。
- 不自动注册新账号（未绑定 Telegram 用户必须走现有登录或注册流程，遵守现有注册模式与邮箱白名单门控）。
- 不下线、删减或改变任何现有 Bot 聊天命令、内联回调或通知推送行为。
- 不接入 Telegram Stars 支付；支付继续沿用现有兑换码与 Stripe 链路（注意 Stripe 外部结账页在 Mini App 内使用 `openLink` 打开）。
- 不为手机小屏重写「系统设置」等重配置后台页面，仅保证不崩坏、可应急浏览。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：`docs/system-architecture.md`、`docs/reference/bot-architecture-reference.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/configuration-reference.md`、`docs/reference/web-design-guide.md`。
- 相关实现：
  - API：已具备 Telegram Login Widget 验签登录（`services/api/internal/services/auth/telegram_login.go`、`POST /api/v1/login/telegram`）与 6 位绑定码链路（`services/api/internal/handlers/telegram.go`）。
  - Web：已具备统一控制台与管理后台（`services/web/src/views/LoginView.vue`、`services/web/src/store/auth.ts`、`services/web/src/router/index.ts`）。
  - Bot：已具备启动期命令菜单同步（`services/bot/app/handlers/telegram_handler.py`）、主菜单面板与主动提醒端点（`services/bot/app/server.py`）。
- 现有限制：
  - 当前 `TELEGRAM_BOT_TOKEN` 仅用于 Bot 与 Login Widget（`SHA256(bot_token)`），尚未实现 Telegram WebApp `initData` 的 `HMAC-SHA256("WebAppData", bot_token)` 验签。
  - 当前配置中心尚无公开 Web/Mini App URL 配置项。

## 方案设计

### 1. 用户可见行为

- **已绑定用户**：从 Bot 主菜单按钮、提醒消息按钮或左下角 Mini App 入口点开后，直接进入 Ember 对应页面（普通用户进控制台，管理员可切换至后台），无需输入密码或跳转外部浏览器。
- **未绑定用户**：点开 Mini App 后，前端静默验签识别为未绑定，自动停留在现有登录页并显示一条克制提示：「当前 Telegram 账号尚未绑定 Ember 账号，请登录或注册」；登录表单内额外展示「登录后自动绑定当前 Telegram」复选框（默认勾选），登录成功后自动完成绑定，下次点开即静默登录。
- **普通浏览器用户**：完全无感知，不触发 `initData` 登录，登录页、密码登录、Turnstile 与 Telegram Login Widget 均保持原行为不变。
- **Bot 命令与通知**：现有 15 条私聊命令、审批回调、管理员快捷运维与主动提醒全部保持不变；仅在启用 Mini App 时，主菜单与提醒卡片增加直达 `web_app` 按钮。

### 2. 数据与模型

> 本次不涉及数据库表结构变更，无需新增 SQL migration。

新增 2 项运行期配置（归入设置中心 Telegram 分组，支持热更新）：

- `TELEGRAM_MINI_APP_ENABLED`（bool，默认 `false`）：总开关；关闭时 API 拒绝 Mini App 鉴权/绑定接口，Bot 不渲染 `web_app` 按钮并恢复默认 `/` 命令菜单按钮。
- `TELEGRAM_MINI_APP_URL`（string，默认空）：Ember Web 公开 HTTPS 根地址（如 `https://ember.example.com`，禁止末尾 `/` 或非 HTTPS URL，保存时校验规范化）。

### 3. 接口与边界

#### 3.1 API 新增接口

1. **`POST /api/v1/login/telegram-webapp`**（公开认证入口，受登录限流保护）
   - 请求体：`{ "initData": "<raw window.Telegram.WebApp.initData>" }`
   - 验签规则（严格遵守 Telegram WebApp 官方规范）：
     - 解析 URL query 形式的 `initData`，提取 `hash` 并从待签名集合中移除；
     - 其余非空键值对按 key 字典序以 `\n` 拼接为 `data_check_string`；
     - 计算 `secret_key = HMAC-SHA256(key="WebAppData", msg=bot_token)`；
     - 计算 `expected_hash = HMAC-SHA256(key=secret_key, msg=data_check_string)`，使用常量时间 `hmac.Equal` 比对；
     - 校验 `auth_date` 时效窗口（默认 5 分钟内，允许 60 秒时钟偏移）并解析 `user.id`（正整数）。
   - 响应语义：
     - `200 OK`：返回与密码登录 / Login Widget 完全一致的 `LoginResponse`（`token`、`user`、`passwordResetRequired` 等）；
     - `403 Forbidden`：功能未开启或未配置 `TELEGRAM_BOT_TOKEN`（`code: "telegram_mini_app_disabled"`）；
     - `401 Unauthorized`：签名无效/过期（`code: "telegram_auth_invalid"`）、账号已禁用（`code: "account_disabled"`）、或未绑定账号（`code: "telegram_not_bound"`，供前端精确区分「回落登录页提示绑定」与「签名异常报错」）。

2. **`POST /api/v1/telegram/bind-webapp`**（需已登录 JWT）
   - 请求体：`{ "initData": "<raw initData>" }`
   - 行为：按上述同一套 WebApp 验签逻辑校验 `initData` 与 `auth_date`，将解析出的 `telegram_id` 绑定到当前登录用户（复用现有绑定冲突校验：若该 `telegram_id` 已被其他用户绑定返回 `409 Conflict`；已绑定本人则幂等返回成功）。
   - 响应：`200 OK` `{ "bound": true, "telegramId": "..." }`。

3. **Bot 运行期配置下发扩展**
   - 现有 `GET /api/v1/internal/settings/runtime`（或 Bot 运行期配置拉取接口）补充 `telegramMiniAppEnabled`、`telegramMiniAppUrl`，供 Bot 动态决定是否渲染 `web_app` 按钮与是否将左下角菜单按钮切换为 `MenuButtonWebApp`。

#### 3.2 Web 前端接入边界

- **SDK 加载与运行态探测**：在 `services/web/index.html` 引入官方 `telegram-web-app.js`（或按需检测 `window.Telegram?.WebApp`）；封装独立组合模块 `services/web/src/utils/telegram-webapp.ts`，负责：
  - 判断是否运行于 Mini App 环境及提取原始 `initData`；
  - 调用 `WebApp.ready()`、`WebApp.expand()`；
  - 桥接 Vue Router 与 Telegram `BackButton`（非根路由显示返回按钮，点击触发 `router.back()`）；
  - 外部链接（如 Stripe Checkout）在 Mini App 内优先使用 `WebApp.openLink(...)` 打开，避免内置 WebView 支付跳转异常。
- **静默登录与未绑定回落**：
  - 路由守卫 / 应用初始化阶段：若处于 Mini App 且本地无有效 JWT，先尝试 `authStore.loginWithTelegramWebApp(initData)`；
  - 返回 `telegram_not_bound` 时，在 `authStore` 中标记待绑定状态并进入 `LoginView`，展示未绑定轻提示与「登录后自动绑定当前 Telegram」复选框；
  - 登录/注册成功后若勾选了自动绑定，调用 `POST /api/v1/telegram/bind-webapp`；绑定失败不阻断已成功的登录，仅提示用户可前往账号中心重试。
- **前端设计与交互基线**：
  - 前端实现必须遵守 Ember 风格；设计与交互基线以 [docs/reference/web-design-guide.md](../../../reference/web-design-guide.md) 为准。
  - 若 Mini App 视口安全区（`env(safe-area-inset-*)`）或顶部导航隐藏存在局部偏离桌面端基线的特例，必须仅限定在 `isTelegramMiniApp` 运行态容器类名下，不影响普通桌面/移动浏览器展示。

#### 3.3 Bot 侧入口

- 当 `telegramMiniAppEnabled && telegramMiniAppUrl` 有效时：
  - `/start` 私聊主菜单顶部增加「📱 打开 Ember」`web_app` 按钮（指向 `TELEGRAM_MINI_APP_URL`）；
  - 到期预警与保号临检提醒卡片的续费按钮优先使用 `web_app` 打开 `${TELEGRAM_MINI_APP_URL}/console/renewal`（未开启 Mini App 时保持现有文本/普通按钮行为不变）；
  - Bot 启动期与 `/refresh_menu` 调用 `set_chat_menu_button(menu_button=MenuButtonWebApp(...))` 将左下角按钮设为「打开 Ember」。
- 当开关关闭或 URL 为空时，Bot 启动期与 `/refresh_menu` 显式恢复 `MenuButtonCommands()`，确保开关可逆。

### 4. 关键流程

1. **已绑定用户打开 Mini App**：点击 Bot 按钮 → TG 打开 WebView 并注入 `initData` → Web 启动检测 `initData` 并调用 `POST /api/v1/login/telegram-webapp` → API HMAC 验签并查 `users.telegram_id` → 签发 JWT → Web 直接进入目标页面。
2. **未绑定用户打开 Mini App**：点击 Bot 按钮 → 静默登录返回 `401 (telegram_not_bound)` → Web 进入登录页并提示未绑定 → 用户输入账号密码（默认勾选「登录后自动绑定当前 Telegram」）或注册新账号 → 登录成功后 Web 自动调用 `POST /api/v1/telegram/bind-webapp` 完成绑定 → 进入控制台，后续打开直接静默登录。
3. **管理员打开 Mini App**：同流程 1，凭 `role=admin` 的 JWT 直接使用后台页面（正在播放、求片审批、用户管理、缺集等）。

### 5. 失败路径与边界条件

- **普通浏览器打开**：无 `initData`，跳过全部 Mini App 逻辑，不请求 `telegram-webapp` 接口，不影响既有体验。
- **`initData` 过期或被篡改**：返回 `401 (telegram_auth_invalid)`，前端不死循环重试，回落到登录页并提示「Telegram 授权已过期，请重新打开小程序或使用账号密码登录」。
- **用户已在小程序内切换 TG 账号**：若本地 `localStorage` 残留另一账号 JWT，Web 在初始化时比对 `initDataUnsafe.user.id` 与当前缓存用户的 `telegramId`；不一致时先清空本地会话再以当前 `initData` 重新静默登录，避免串号。
- **账号已禁用 / 需强制改密**：禁用账号拒绝签发 JWT；`passwordResetRequired=true` 的账号登录后同样重定向至账号中心强制改密，与现有登录语义完全一致。
- **Telegram `initData` 日志脱敏**：后端禁止在日志中打印原始 `initData`、`hash` 或 `TELEGRAM_BOT_TOKEN`，仅记录 `telegramId`、`outcome` 与 `reason`。
- **Stripe 结账外链**：Mini App 内发起 Stripe 结账时调用 `WebApp.openLink(checkoutUrl)` 跳系统浏览器完成支付，避免内置 WebView 拦截 Apple Pay / 银行 3DS 验证。

## 影响范围

涉及的子系统：

- API：`internal/config/config.go`（新增 2 项配置及校验）、`internal/services/auth/telegram_webapp.go`（`initData` 验签与登录）、`internal/handlers/auth.go`、`internal/handlers/telegram.go`（`bind-webapp`）、`internal/app/routes.go`、Bot 运行期配置接口。
- Web：`index.html`、`src/utils/telegram-webapp.ts`、`src/api/auth.ts`、`src/store/auth.ts`、`src/router/index.ts`、`src/views/LoginView.vue`、`src/views/console/RenewalCenterView.vue`（外链兼容）及窄屏安全区样式适配。
- Bot：`app/handlers/telegram_handler.py`（主菜单 `web_app` 按钮与 `MenuButtonWebApp` 同步）、`app/formatters/message_formatter.py`（提醒卡片 `web_app` 按钮）、运行期配置字段透传。
- 配置/部署：无需新增环境变量或数据库迁移；需确保站点为有效 HTTPS（Telegram Mini App 强制要求）。
- 文档：同步更新 `docs/reference/api-endpoint-catalog.md`、`docs/reference/bot-architecture-reference.md`、`docs/reference/configuration-reference.md`、`docs/runbooks/deployment.md`、`docs/system-architecture.md`。

## 验证方式

### 编译/测试

- API：`go test ./internal/config ./internal/services/auth ./internal/handlers`、`go vet ./...`、`go build ./...`
- Web：`npm run test`、`npm run build`
- Bot：`.venv/bin/python -m py_compile main.py`、`.venv/bin/python -m pytest tests`

### 关键单测覆盖

- API：官方向量 `HMAC-SHA256("WebAppData", bot_token)` 验签通过/篡改失败/`auth_date` 过期拒绝、未开启返回 403、未绑定返回 `telegram_not_bound`、禁用账号拒绝、已绑定正常签发 JWT、`bind-webapp` 正常绑定/幂等/冲突 409。
- Web：Mini App 静默登录成功、未绑定回落登录页并展示提示、登录后自动绑定调用、多 TG 账号防串号清理、普通浏览器零触发。
- Bot：开关关闭时不生成 `web_app` 按钮且恢复 `MenuButtonCommands`；开关开启时主菜单与提醒卡片正确生成 `web_app` 按钮并按开关同步左下角按钮。

### 手工验证

- 在 HTTPS 环境配置 `TELEGRAM_MINI_APP_ENABLED=true` 与 `TELEGRAM_MINI_APP_URL`，在 Telegram 客户端验证：
  - 已绑定普通用户与管理员分别打开 Mini App 自动静默登录；
  - 未绑定用户打开回落登录页、账号密码登录后自动绑定，二次打开免登录；
  - 手机端验证追剧日历、求片订阅、账号中心、管理员正在播放/求片审批的窄屏可用性及返回键行为；
  - 验证 `/` 所有既有 Bot 命令仍可正常使用。

## 状态与推进清单

- 已完成项：
  - API 新增 `TELEGRAM_MINI_APP_ENABLED`、`TELEGRAM_MINI_APP_URL` 运行期配置与校验，新增 `POST /api/v1/login/telegram-webapp`（`HMAC-SHA256("WebAppData", bot_token)` 验签）与 `POST /api/v1/telegram/bind-webapp`（登录后顺手绑定）及全链路单测。
  - Web 新增 `telegram-webapp.ts`（按需无阻塞加载 SDK、URL hash/sessionStorage 兜底、`BackButton` 与 `openLink` 桥接）、路由守卫静默登录与防串号清理、登录页未绑定轻提示与自动绑定复选框、设置中心分组挂载与底部安全区适配及单测。
  - Bot 扩展运行期配置读取、主菜单与到期/保号提醒 `web_app` 按钮、以及启动期与运行期左下角 `MenuButtonWebApp` / `MenuButtonCommands` 可逆热同步及 pytest 单测（提交 `ba47cfdb`、`c1255de5`，已随 `v2.6.0` / `v2.6.1` 发布）。
  - 现行参考与部署文档已同步：`docs/reference/api-endpoint-catalog.md`、`docs/reference/configuration-reference.md`、`docs/reference/bot-architecture-reference.md` 与 `docs/runbooks/deployment.md`。
- 验收边界：上述结论覆盖 API / Web / Bot 代码与自动化单测；Telegram 客户端真机手工验测未在本归档中记为已完成，后续按现行部署与参考文档按需核验。
- 归档状态：已于 2026-12-08 迁入 `docs/archive/plan/bot-telegram/telegram-mini-app.md`，仅保留历史追溯价值。

## 落地后文档处理

- 已在 `docs/reference/api-endpoint-catalog.md` 补充 `POST /api/v1/login/telegram-webapp` 与 `POST /api/v1/telegram/bind-webapp`。
- 已在 `docs/reference/configuration-reference.md` 补充 2 项 `TELEGRAM_MINI_APP_*` 配置说明，在 `docs/reference/bot-architecture-reference.md` 补充 `web_app` 按钮与 `MenuButtonWebApp` 行为说明。
- 已在 `docs/runbooks/deployment.md` 补充 Mini App 启用与 HTTPS 前置条件说明。
- 已迁入 `docs/archive/plan/bot-telegram/telegram-mini-app.md` 并同步更新 `docs/plan/README.md`、`docs/archive/README.md`、`docs/proposals/plan-inventory.md` 与 `docs/proposals/README.md`。
