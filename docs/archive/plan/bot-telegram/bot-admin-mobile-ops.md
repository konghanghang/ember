# Bot 管理员移动端快捷运维与异常告警实现方案

> 状态：已归档（随 `v2.5.2` 发布）
> 负责人：Ember
> 更新时间：2026-12-02

## 背景

这个问题为什么现在要解决：

- 目前管理员在 Telegram Bot 中只能做求片订阅审批，其他日常高频运维（看当前谁在播放、查 Emby 是否在线、帮某个用户延期/封禁/重置密码、临时发一张兑换码）都必须掏出手机登录 Web 管理后台。
- 缺集扫描与设备风控已有明确的后端能力或规划，但缺少面向管理员的即时告警推送与一键处置入口，导致异常发现滞后。
- 在保证严格权限隔离与操作审计的前提下，把高频轻量运维能力接到管理员私聊，可以大幅降低日常维护摩擦。

## 目标

本方案要实现：

1. **只读巡检命令**：新增 `/sessions`（实时在线播放会话）与 `/status`（系统概览与 Emby 连通性状态）。
2. **快捷用户查询与处置（`/user <关键词>`）**：按用户名或邮箱查询用户，查看权益/到期/保号状态，并通过带二次确认的 Inline 按钮执行延期、禁用/恢复 Emby 访问、重置密码。
3. **快捷生成兑换码（`/gencode`）**：管理员按分组与有效期类型/天数快速生成单张兑换码并返回可复制文本。
4. **缺集与设备异常告警推送**：
   - 缺集扫描发现新增缺集工单时，向管理员推送精简摘要；
   - 与 `docs/plan/console-admin/device-risk-automation.md` 衔接，接收黑名单客户端/设备风险告警并附带“一键注销设备”按钮。

## 非目标

本次明确不做：

- 不在 Bot 中复制完整的设备风控检测引擎（风险识别、落表与配置由 `docs/plan/console-admin/device-risk-automation.md` 负责，本方案仅定义 Bot 告警推送与一键注销交互契约）。
- 不支持在 Bot 中执行高危不可逆操作（如删除用户、删除套餐分组、修改系统配置或查看/修改 115 Cookie、Admin API Key）。
- 不允许在群聊中执行任何管理员用户查询、密码重置、生成兑换码或设备处置命令（防止敏感信息与管理操作泄露到群内）。
- 不支持批量生成上百张兑换码（批量发码仍留在 Web 后台）。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：
  - `docs/system-architecture.md`
  - `docs/reference/bot-architecture-reference.md`
  - `docs/reference/api-endpoint-catalog.md`
  - `docs/plan/console-admin/device-risk-automation.md`
- 相关服务/模型：
  - `services/api/internal/handlers/session.go`、`system.go`、`user.go`、`redemption_code.go`、`device.go`、`media_gap.go`
  - `services/api/internal/services/user/admin.go`、`password.go`
  - `services/api/internal/services/redemption/code_service.go`
  - `services/api/internal/services/mediagap/service.go`
  - `services/api/internal/services/device.go`
  - `services/bot/app/bot_admin.py`（`is_bot_admin` 统一管理员判定）
- 当前行为：
  - 后端已有完整的实时会话、系统信息、用户管理、兑换码创建、缺集扫描和设备强制注销 Service。
  - Bot 侧已由 `is_bot_admin` 收口管理员判定，支持区分配置管理员与普通群管理员。
- 现有限制：
  - 除订阅审批外，其余管理能力未通过 Internal API 暴露给 Bot。
  - 缺集扫描完成后不会通知管理员；设备风险告警尚无 Bot 侧端点与注销回调。

## 方案设计

### 1. 用户可见行为

- 新增管理员专属私聊命令（仅对配置管理员开放，且仅限私聊生效；普通用户触发返回无权限或忽略，且不出现在普通用户私聊命令菜单中）：
  - `/sessions`：列出当前活跃播放会话（总数、用户名、片名、客户端名称、播放进度/转码状态）；无在线播放时显示“当前无活跃播放”。
  - `/status`：展示 Emby 连接状态、用户总数/有效用户数、待审核订阅数、媒体库数量概要与当前业务时区时间。
  - `/user <关键词>`：按用户名/邮箱模糊或精确查询（最多展示前 5 条候选，若命中单条直接展示详情卡片；多条则展示选择按钮）。详情卡片包含用户名、状态、当前生效分组、各组到期时间/永久标识、Emby 访问状态、Telegram 绑定状态，并附带快捷按钮：
    - 延期（弹出常用档位如 `+7天` / `+30天` / `+90天`，点击后二次确认）
    - 禁用 / 恢复 Emby 访问（点击后二次确认）
    - 重置密码（点击后二次确认，生成随机临时密码并仅在管理员私聊展示）
  - `/gencode`：支持交互式选择套餐分组与有效期（或快捷参数如 `/gencode <groupKey> <days|permanent>`），生成单张兑换码并以等宽格式返回便于复制。
- 新增管理员告警推送：
  - **缺集扫描摘要推送**：缺集扫描任务结束且本次存在新增缺集工单（`newGapCount > 0`）时，向管理员私聊推送本次新增剧集数、缺集总数与前若干条剧名摘要，引导前往后台处理。
  - **设备异常告警推送**：当设备风控链路（衔接 `device-risk-automation.md`）发现黑名单客户端在线或并发超限时，向管理员推送告警卡片（用户名、设备名、客户端名、风险类型、时间），并附带“一键注销该设备”Inline 按钮；点击后调用设备注销接口并将原卡片状态更新为“已注销”。
- 哪些现有行为必须保持不变：
  - 现有订阅审批按钮（`approve:` / `reject:`）、拒绝原因录入和管理员多端消息同步行为保持不变。
  - 管理员 Web 后台的用户管理、兑换码管理、缺集管理和设备管理接口与行为不变。

### 2. 数据与模型

> 本次不涉及新的核心业务表结构变更；设备风险表与配置项继续归属 `docs/plan/console-admin/device-risk-automation.md`。

- 审计约束：通过 Bot 执行的用户延期、Emby 访问开关、密码重置、兑换码创建与设备强制注销，必须沿用后端既有操作审计与日志记录（如 `device_actions` 及结构化服务端日志），明确记录操作来源为 `telegram_bot` 与操作者 `adminTelegramId`。

### 3. 接口与边界

- 新增管理员 Internal API（统一 `InternalAuth` 鉴权，并校验请求体/参数中的 `adminTelegramId` 属于系统配置的管理员 Chat ID，双层防线）：
  - `GET /api/v1/internal/admin/sessions`：读取当前活跃会话列表。
  - `GET /api/v1/internal/admin/status`：读取系统概要与 Emby 连通性探测结果。
  - `POST /api/v1/internal/admin/users/search`：按 `keyword` 查询用户候选与详情摘要（限制单次返回上限，不返回密码哈希或敏感凭证）。
  - `POST /api/v1/internal/admin/users/:id/extend`：按指定分组与天数延长有效期（复用既有合并延期逻辑）。
  - `PUT /api/v1/internal/admin/users/:id/emby-access`：禁用或恢复指定用户 Emby 访问（不改变 `isActive`）。
  - `POST /api/v1/internal/admin/users/:id/reset-password`：为指定用户重置密码并返回一次性临时密码。
  - `GET /api/v1/internal/admin/plan-groups`：供 `/gencode` 交互式展示可选分组列表。
  - `POST /api/v1/internal/admin/redemption-codes`：创建单张兑换码（必填 `registrationPlanGroup` 与有效期类型/天数，复用既有校验）。
  - `POST /api/v1/internal/admin/devices/logout/:deviceId`：强制注销指定设备并写入 `device_actions` 审计（若关联 `riskEventId` 则同步标记已处置）。
- 新增 Bot HTTP 通知端点（`X-Internal-Secret` 鉴权）：
  - `POST /notify/media-gap-summary`：接收缺集扫描新增摘要并推送管理员。
  - `POST /notify/device-risk`：接收设备风险告警并推送带“一键注销”按钮的消息给管理员。
- 新增 Bot 回调前缀：
  - `adm_user:`（候选切换、延期档位、禁用/恢复、重置密码及二次确认）
  - `adm_gc:`（`/gencode` 分组与有效期选择）
  - `adm_dev:`（设备告警卡片的一键注销回调）

### 4. 关键流程

1. **权限双校验**：管理员在私聊触发命令或点击管理回调 → Bot 先用 `is_bot_admin(..., allow_group_admin=False)` 校验且拒绝非私聊上下文 → 调用对应 `/api/v1/internal/admin/*` 接口时携带 `adminTelegramId` → Go API 再次核对配置管理员身份后执行。
2. **写操作二次确认**：`/user` 下的延期、禁用/恢复、重置密码均经过“点击动作 → 展示确认提示与【确认/取消】按钮 → 确认后调 API 并编辑原消息展示结果”的两步流，避免手机误触。
3. **告警与处置闭环**：缺集扫描或设备风控触发 `BotNotifier` → Bot 发送告警消息 → 管理员点击“一键注销设备” → API 校验并注销设备 → Bot 编辑原告警消息去掉按钮并标注“已注销（操作时间）”。

### 5. 失败路径与边界条件

- 非管理员或群聊触发管理员命令：Bot 直接拒绝且不调用后端接口，不泄露任何用户或系统信息。
- 管理员在 `/user` 面板操作时目标用户已被删除或状态已变更：API 返回 404/409，Bot 编辑卡片提示明确错误并引导重新查询。
- 重置密码安全边界：仅允许重置普通用户（不允许通过 Bot 重置管理员自身或其他管理员密码）；日志中严禁打印明文临时密码。
- 设备一键注销重复点击或设备已离线：接口按幂等/状态已变更处理，Bot 更新卡片为终态并移除操作按钮，避免反复报错。
- 缺集扫描零新增或扫描失败：零新增不发通知避免噪音；扫描失败仅在需要告警时推送脱敏失败概要，不输出内部堆栈。
- 回调 `callback_data` 长度限制（Telegram 上限 64 字节）：`deviceId` 若可能超长，需通过短 ID（如 `riskEventId` 或短哈希映射）承载回调，不得直接把超长 Emby DeviceId 硬拼进 `callback_data`。

## 影响范围

涉及的子系统：

- API：`services/api/internal/handlers/`（新增内部管理路由处理或拆分 `internal_admin.go`）、`services/api/internal/app/routes.go`、`services/api/internal/services/mediagap/service.go`（扫描完成触发摘要通知）、`services/api/internal/integrations/notifier/notifier.go`。
- Web：无。
- Bot：`services/bot/app/server.py`、`services/bot/app/clients/api_client.py`、`services/bot/app/handlers/`（建议按职责拆分管理员运维 handler 模块，避免 `telegram_handler.py` 继续膨胀）、`services/bot/app/formatters/message_formatter.py` 及 `services/bot/tests/`。
- 配置/部署：无新增强制环境变量；设备风控触发开关继续沿用 `device-risk-automation.md` 的配置定义。
- 文档：同步更新 `docs/reference/bot-architecture-reference.md`、`docs/reference/api-endpoint-catalog.md`、`docs/system-architecture.md`。

## 验证方式

### 编译/测试

- `services/api`：`go test ./...`、`go vet ./...`、`go build ./...`
- `services/bot`：`python -m py_compile main.py`、`python -m pytest tests`

### 关键单测与手工验证

- 必须补测试覆盖：非管理员/群聊越权拦截、`/user` 查询与二次确认写操作、禁止重置管理员密码、`/gencode` 分组与永久/限时参数校验、`callback_data` 长度边界、缺集零新增静默与有新增推送、设备注销回调幂等。
- 手工验证：使用配置管理员私聊依次测试 `/sessions`、`/status`、`/user`、`/gencode` 及告警推送卡片按钮。

## 状态与推进清单

- 已完成项：
  - API 新增 `InternalAdminHandler` 与 9 个 `/api/v1/internal/admin/*` 双层鉴权内部路由（校验 `InternalAuth` + `adminTelegramId`），禁止通过 Bot 重置管理员密码并记录 `source=telegram_bot` 审计日志；`mediagap` 扫描新增缺集时触发管理员摘要通知；补齐单测。
  - Bot 新增独立模块 `admin_ops_handler.py`、对应 `api_client` 方法与格式化模板，接入 `/sessions`、`/status`、`/user`（含二次确认写操作）、`/gencode`、`/notify/media-gap-summary` 与 `/notify/device-risk`（短 token 控制 `callback_data <= 64` 字节），补齐 pytest 单测。
  - 已同步更新 `bot-architecture-reference.md` 与 `api-endpoint-catalog.md`。
- 剩余项：无（已合入 `master` 并随 `v2.5.2` 发布；设备风控自动检测侧仍由 `docs/plan/console-admin/device-risk-automation.md` 独立跟踪）。
- 归档说明：管理员私聊命令、告警端点、`adm_*` 回调与 `/api/v1/internal/admin/*` 路由表已沉淀至 `docs/reference/bot-architecture-reference.md` 与 `docs/reference/api-endpoint-catalog.md`，本文件仅保留历史追溯价值，已移入 `docs/archive/plan/bot-telegram/bot-admin-mobile-ops.md`。

## 落地后文档处理

落地后应同步处理：

- 更新 `docs/reference/bot-architecture-reference.md`（补充管理员私聊命令、告警端点与 `adm_*` 回调契约）。
- 更新 `docs/reference/api-endpoint-catalog.md`（补充 `/api/v1/internal/admin/*` 路由表）。
- 满足归档条件后，将本文件移入 `docs/archive/plan/bot-telegram/bot-admin-mobile-ops.md` 并更新 `docs/plan/README.md`。
