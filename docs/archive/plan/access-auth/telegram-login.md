# Telegram Login Widget 一键登录实现方案

> 状态：已归档（随 `v2.5.2` 发布）
> 负责人：Ember
> 更新时间：2026-12-02

## 背景

这个问题为什么现在要解决：

- 目前 Ember Web 端仅支持「用户名/邮箱 + 密码」登录，已绑定 Telegram 的用户在移动端或新设备上仍需记忆并输入密码。
- 系统已经具备完整的 Telegram 账号绑定关系（`users.telegram_id`）与统一配置中心，可以直接引入官方 Telegram Login Widget，让已绑定用户一键完成登录。

## 目标

本方案要实现：

1. 在 Web 登录页（`LoginView.vue`）接入官方 Telegram Login Widget，作为密码登录之外的可选快捷登录方式。
2. 在 Go API 新增 `POST /api/v1/login/telegram` 接口，严格按 Telegram 官方规范校验 HMAC-SHA256 签名与 `auth_date` 有效期，为已绑定用户签发与密码登录完全一致的 JWT。
3. 通过配置开关控制是否启用 Telegram 登录，未启用或未配齐前置条件时自动隐藏登录按钮，不影响既有账号密码登录体验。
4. 守住注册门控与账号状态边界：仅允许已绑定 Telegram 的现有账号登录，不自动创建新账号。

## 非目标

本次明确不做：

- 不通过 Telegram 登录自动注册新账号（避免绕过开放注册/兑换码注册门控与 Emby 创建流程）。
- 不替代或移除现有用户名/邮箱 + 密码登录，也不在 Telegram Widget 脚本加载失败时阻塞密码登录。
- 不要求 Bot 服务参与此次 Web 登录链路（Go API 直接使用既有 `TELEGRAM_BOT_TOKEN` 验签）。
- 不在本方案中实现 Deep-Link 轮询登录；如未来需要无域名模式，另行扩展。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：
  - `docs/system-architecture.md`
  - `docs/reference/api-endpoint-catalog.md`
  - `docs/reference/configuration-reference.md`
  - `docs/reference/web-design-guide.md`
  - `docs/archive/plan/bot-telegram/bot-onboarding-and-menu.md`（共享 `TELEGRAM_BOT_USERNAME` 配置项）
- 相关服务/页面/模型：
  - `services/api/internal/handlers/auth.go`
  - `services/api/internal/services/auth/login.go`
  - `services/api/internal/config/config.go`（已有 `TELEGRAM_BOT_TOKEN`）
  - `services/api/internal/models/user.go`（已有 `TelegramID` 唯一绑定字段）
  - `services/web/src/views/LoginView.vue`
  - `services/web/src/api/auth.ts`
  - `services/web/src/types/api.ts`
- 当前行为：
  - `GET /api/v1/login/protection-config` 在登录页初始化时拉取登录保护配置（如 Turnstile 开关与 siteKey）。
  - `POST /api/v1/login` 校验凭据并调用 `common.GenerateToken` 签发 JWT（携带 `ComputePasswordSignature`）。
- 现有限制：
  - 尚无 Telegram 登录开关、Widget 签名校验逻辑与前端按钮挂载。

## 方案设计

### 1. 用户可见行为

- 新增能力：
  - 当后端启用 Telegram 登录且已配置 `TELEGRAM_BOT_USERNAME` 与 `TELEGRAM_BOT_TOKEN` 时，`LoginView.vue` 在密码登录表单下方以分割线展示官方 Telegram Login Widget 按钮。
  - 用户点击授权并确认后，前端将 Telegram 返回的授权数据提交至 `POST /api/v1/login/telegram`，登录成功后按现有登录跳转逻辑进入控制台（支持安全 `redirect` 参数）。
- 修改现有行为：
  - `GET /api/v1/login/protection-config` 增加 Telegram 登录可见性字段，仅暴露非敏感的 `telegramLoginEnabled` 与 `telegramBotUsername`。
- 哪些现有行为必须保持不变：
  - 密码登录、Turnstile 校验、忘记密码、注册跳转和强制改密路由拦截完全保持不变。
  - 未绑定 Telegram 的用户点击授权后，返回明确提示（引导先用账号密码登录后在账号中心绑定），不创建账号、不泄露其他账号是否存在。
- 前端约束：
  - 前端实现必须遵守 Ember 风格；设计与交互基线以 `docs/reference/web-design-guide.md` 为准。
  - 官方 Telegram Login Widget 渲染为 iframe 按钮，属于第三方嵌入组件特例：仅限定在登录卡片底部的快捷登录区域内居中放置，外层分割线、提示文案和错误反馈沿用 Ember 样式与文案克制规范；脚本加载失败时静默降级为提示或隐藏，严禁影响密码表单提交。

### 2. 数据与模型

> 本次不涉及数据库表结构变更，不需要 SQL migration（直接复用 `users.telegram_id`）。

- 新增运行期配置项（写入 `services/api/internal/config/config.go`，归入现有 Telegram 配置组）：
  - `TELEGRAM_LOGIN_ENABLED`：布尔，默认 `false`，无需重启生效；需管理员已在 `@BotFather` 执行 `/setdomain` 绑定站点 HTTPS 域名后手动开启。
  - `TELEGRAM_BOT_USERNAME`：复用 `bot-onboarding-and-menu.md` 定义的可选非敏感配置（无前导 `@`）；未配置时即使开关为 `true` 也不对外暴露 Telegram 登录入口。

### 3. 接口与边界

- 扩展公开接口：
  - `GET /api/v1/login/protection-config`
    - 响应新增字段：`telegramLoginEnabled: boolean`、`telegramBotUsername?: string`（仅当 `telegramLoginEnabled=true` 时返回）。
- 新增公开接口：
  - `POST /api/v1/login/telegram`
    - 请求体（camelCase / 对齐 Telegram Widget 字段映射，明确 JSON 字段契约）：
      - `id`（int64，必填，Telegram 用户 ID）
      - `firstName`（string，可选）
      - `lastName`（string，可选）
      - `username`（string，可选）
      - `photoUrl`（string，可选）
      - `authDate`（int64，必填，Unix 秒级时间戳）
      - `hash`（string，必填，Telegram 下发的 hex 签名）
    - 说明：后端在拼装 `data_check_string` 验签时，必须严格使用 Telegram 官方原始字段名（`auth_date`、`first_name`、`id`、`last_name`、`photo_url`、`username`），仅纳入实际存在的非空字段并按 key 字典序以 `\n` 拼接；或者在接口契约中直接接收原始字段映射并做好严格白名单过滤，避免字段名转换导致验签失败或未知字段绕过。实施时二选一并在 API 合同与单测中锁定。
    - 成功响应：复用 `auth.LoginResponse`（`{ token, user, isExpired, passwordResetRequired? }`）。
    - 错误响应：
      - 未开启功能：403 / 400（功能未启用）
      - 签名无效、参数缺失或 `auth_date` 过期：401（认证失败，请重新授权）
      - Telegram 未绑定任何 Ember 账号：401（该 Telegram 账号尚未绑定 Ember 账号）
      - 账号已禁用（`isActive=false`）：401（沿用现有禁用账号错误语义）
- 限流边界：
  - `POST /api/v1/login/telegram` 接入与 `POST /api/v1/login` 同等级的 IP 限流保护。

### 4. 关键流程

1. 用户打开登录页，前端拉取 `GET /api/v1/login/protection-config`。
2. 若 `telegramLoginEnabled=true` 且 `telegramBotUsername` 非空，前端挂载官方 `https://telegram.org/js/telegram-widget.js`（`data-onauth` 回调模式，不依赖服务端 HTML 回调跳转）。
3. 用户在弹窗中完成 Telegram 授权，前端收到回调对象后调用 `POST /api/v1/login/telegram`。
4. Go API 校验功能开关与 `TELEGRAM_BOT_TOKEN` 已配置 → 校验 `auth_date` 时效（例如允许过去 5 分钟内、未来不超过 60 秒时钟偏移）→ 计算 `secretKey = SHA256(botToken)` 与 `HMAC-SHA256(data_check_string, secretKey)` 并用常量时间比对 `hash`。
5. 验签通过后按 `telegram_id` 查询 `users` 表 → 校验账号存在且处于可登录状态（与 `authenticateLoginUser` 的状态检查保持一致）→ 调用 `common.GenerateToken` 签发 JWT 并返回 `LoginResponse`。
6. 前端沿用既有登录成功处理逻辑写入 token、拉取 profile 并跳转目标页。

### 5. 失败路径与边界条件

- 域名未在 `@BotFather` 绑定或使用非 HTTPS 本地地址：Telegram Widget 会显示“Bot domain invalid”；文档与配置说明中明确提示管理员需先配置 `/setdomain`，且不影响密码登录。
- 第三方脚本被浏览器隐私插件或网络环境拦截：Widget 容器显示轻量降级提示，密码登录表单全程可用。
- `auth_date` 超时重放：超过 5 分钟直接拒绝，防止截获旧授权载荷重放。
- 管理员修改 `TELEGRAM_BOT_TOKEN` 或关闭 `TELEGRAM_LOGIN_ENABLED`：立即生效，无需重启；旧 Token 签出的 Widget 载荷立刻验签失败。
- 用户被管理员禁用（`isActive=false`）或触发强制改密（`passwordResetRequired=true`）：禁用直接拒绝登录；强制改密正常返回 `passwordResetRequired: true` 并由前端路由守卫锁定到安全设置页改密。
- 安全日志约束：服务端日志可记录 `telegramId`、结果状态与失败原因分类，严禁打印 `TELEGRAM_BOT_TOKEN`、原始 `hash` 或完整 JWT。

## 影响范围

涉及的子系统：

- API：`services/api/internal/config/config.go`、`services/api/internal/handlers/auth.go`、`services/api/internal/services/auth/`（新增 Telegram 验签与登录方法）、`services/api/internal/app/routes.go` 及单测。
- Web：`services/web/src/types/api.ts`、`services/web/src/api/auth.ts`、`services/web/src/views/LoginView.vue`、`services/web/src/components/`（封装轻量 `TelegramLoginWidget.vue`）及单测。
- Bot：无代码改动（仅依赖同一 Bot 的 `TELEGRAM_BOT_TOKEN` 与 `@BotFather` 域名配置）。
- 配置/部署：新增可选运行期配置 `TELEGRAM_LOGIN_ENABLED`（默认关闭），复用 `TELEGRAM_BOT_USERNAME` 与 `TELEGRAM_BOT_TOKEN`。
- 文档：同步更新 `docs/system-architecture.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/configuration-reference.md`、`docs/runbooks/deployment.md`（补充 `/setdomain` 前置说明）。

## 验证方式

### 编译/测试

- `services/api`：`go test ./...`、`go vet ./...`、`go build ./...`
- `services/web`：`npm run test`、`npm run build`

### 关键单测与手工验证

- API 单测必须覆盖：官方示例向量 HMAC-SHA256 验签通过、篡改任意字段验签失败、过期 `auth_date` 拒绝、未开启开关拒绝、未绑定账号拒绝、禁用账号拒绝、已绑定账号成功签发有效 JWT 且保留 `passwordResetRequired` 语义。
- Web 单测必须覆盖：开关关闭时不渲染 Widget、开关开启时正确挂载组件、脚本加载失败不阻塞密码登录。
- 手工验证：在配置好 HTTPS 域名与 `/setdomain` 的环境验证已绑定用户一键登录与未绑定用户错误提示。

## 状态与推进清单

- 已完成项：
  - API 新增 `TELEGRAM_LOGIN_ENABLED` 运行期配置与 `IsTelegramLoginReady()`，扩展 `GET /api/v1/login/protection-config` 输出 `telegramLoginEnabled` / `telegramBotUsername`。
  - API 新增 `POST /api/v1/login/telegram` 与 `VerifyTelegramLoginHash` / `LoginWithTelegram`，严格执行 HMAC-SHA256 常量时间验签、`auth_date` 时效校验、仅已绑定活跃账号登录并复用统一 JWT 签发；补齐配置、Service、Handler 单测。
  - Web 新增 `TelegramLoginWidget.vue`、`loginWithTelegram` API/Store 并在 `LoginView.vue` 按配置开关挂载，脚本异常优雅降级不阻塞密码登录；补齐组件与页面 Vitest 单测并通过构建。
  - 已同步更新 `api-endpoint-catalog.md`、`configuration-reference.md` 与 `deployment.md`。
- 剩余项：无（已合入 `master` 并随 `v2.5.2` 发布）。
- 归档说明：接口、配置与 `@BotFather /setdomain` 部署说明已沉淀至 `docs/reference/api-endpoint-catalog.md`、`docs/reference/configuration-reference.md` 与 `docs/runbooks/deployment.md`，本文件仅保留历史追溯价值，已移入 `docs/archive/plan/access-auth/telegram-login.md`。

## 落地后文档处理

落地后应同步处理：

- 在 `docs/reference/api-endpoint-catalog.md` 补充 `POST /api/v1/login/telegram` 与 `GET /api/v1/login/protection-config` 新字段。
- 在 `docs/reference/configuration-reference.md` 补充 `TELEGRAM_LOGIN_ENABLED`，在 `docs/runbooks/deployment.md` 补充 `@BotFather` `/setdomain` 配置说明。
- 满足归档条件后，将本文件移入 `docs/archive/plan/access-auth/telegram-login.md` 并更新 `docs/plan/README.md`。
