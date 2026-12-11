# 日志链路 traceId 实现方案

> 状态：草稿，待确认后实施
> 负责人：Ember
> 更新时间：2026-12-11

## 背景

- API 的业务日志是约 635 处全局 `log.Printf` / `logging.Infof`，分布在约 100 个文件里，不经过请求上下文；同一请求的日志无法串联。
- API 访问日志（`logging.GinAccessLogger`）只记录方法、路径、状态码和耗时，没有请求标识。
- Bot 没有任何请求标识；API 回调 Bot 的 `BotNotifier` 虽然发送 `X-Request-Id`，但值是进程内自增序号（`bot-notify-N`），Bot 也不读取，两端日志对不上。
- 排查用户反馈、审批 / 通知链路或异步任务时，只能靠时间和用户 ID 人工拼接日志。

## 目标

1. API 与 Bot 的每一条日志都带 `traceId`，同一请求（含它派生的异步任务和跨服务调用）的日志可以用同一个值串起来。
2. API 在响应头 `X-Request-Id` 返回 `traceId`，便于用户或前端报错时提供。
3. 定时任务、后台 worker 每次运行有独立 `traceId`，运行内的日志可串联。
4. 迁移完成后有自动检查，禁止新增不带上下文的日志调用。

## 非目标

- 不改 Playback Gateway：它已有进程内 `requestId`，并有意不信任外部请求头；本方案不统一其格式，也不接入 API 的 `traceId`。
- 不接入 Nginx、Web 前端日志或外部日志平台（OpenTelemetry、Jaeger 等）。
- 不改变日志级别语义、现有日志字段与文案（只追加 `traceId`）。
- 不涉及数据库变更。

## 当前事实

- 日志包：`services/api/internal/logging/logger.go`，导出 `Infof` / `Debugf` / `GinAccessLogger` / `Init` 等，未接收 `context.Context`。
- 路由：`services/api/internal/app/server.go` 使用 `gin.New()` + `GinAccessLogger()` + `gin.Recovery()`；Internal API 路由组挂 `middleware.InternalAuth()`（`internal/app/routes.go`）。
- 异步：`internal/async/safe.go` 的 `SafeGo(name, fn)` 不携带上下文。
- 定时任务与 worker：`internal/app/cron.go`、`cron_scheduler.go`、`p115_cleanup_cron.go`，`services/policy/sync_worker.go`，`services/telegram/reminder_worker.go`，`services/entitlement/watch_retention_worker.go`。
- 上下文现状：`internal/services` 下 1367 个函数中约 295 个接收 `ctx context.Context`；其余需要补参数。
- 与 Gateway 共用的包：`services/directplay`、`services/p115account`、`services/p115quota`、`services/p115alert`、`services/embytoken`、`services/playbacksource`、`integrations/p115`、`integrations/emby`、`integrations/notifier`、`internal/config`、`internal/db`。
- Bot：日志在 `services/bot/app/server.py` 统一初始化（`logging.Formatter("%(asctime)s %(levelname)s %(name)s: %(message)s")`）；Internal API 调用集中在 `app/clients/api_client.py`；通知入口是 FastAPI。

## 方案设计

### 1. traceId 的产生与传递

| 场景 | traceId 来源 |
| --- | --- |
| 公网 / 前端请求 API | 中间件生成；忽略请求携带的 `X-Request-Id`，防止外部伪造或注入 |
| Bot 调用 Internal API | 采用请求头 `X-Request-Id`（仅 `InternalAuth` 通过的路由组）；缺失或不合法时生成 |
| API 回调 Bot 通知 | `BotNotifier` 发送当前上下文的 `traceId`；Bot 接收后用作本次处理的 traceId |
| Bot 处理 Telegram 更新 | 每个 update 生成一个 |
| 请求派生的异步任务 | 继承原请求 traceId |
| 定时任务 / worker | 每次运行（cron 一次触发、worker 一次批量 / 一个任务）生成一个 |

- 格式：16 位小写十六进制随机值；接收外部值时要求匹配 `^[A-Za-z0-9._-]{1,64}$`，否则丢弃并重新生成。
- API 所有响应（含错误）都设置 `X-Request-Id`。

### 2. API 日志接口

- `logging` 包新增上下文接口（命名开发时定稿）：`WithTraceID(ctx, id) context.Context`、`TraceID(ctx) string`、`InfoCtx(ctx, format, args...)`、`DebugCtx(ctx, format, args...)`。
- 输出格式：在原日志末尾追加 ` traceId=<id>`；上下文中没有 traceId（例如 Gateway 调用共用包）时不追加，Gateway 日志保持原样。
- 中间件把 traceId 写入 `c.Request.Context()`，handler 一律以 `c.Request.Context()` 向下传递。
- `async.SafeGo` 增加带上下文的版本，新 goroutine 使用 `context.WithoutCancel(ctx)` 继承 traceId，不继承请求取消；panic 日志带 traceId。
- 定时任务与 worker 在每次运行入口生成 traceId 并向下传递。
- 访问日志三类（失败 / 慢请求 / debug）都输出 traceId。

### 3. Bot

- 用 `contextvars.ContextVar` 保存 traceId，logging `Filter` 注入 `%(trace_id)s`，Formatter 追加 `traceId=...`；无值时输出 `-`。
- Telegram：在 Application 最高优先级（group -1）的 TypeHandler 中为每个 update 设置 traceId。
- FastAPI：中间件读取 `X-Request-Id`（同样校验格式），缺失时生成。
- `api_client` 的统一请求入口把当前 traceId 放进 `X-Request-Id`。

### 4. 分批交付

每批单独测试、单独提交，按顺序推进：

| 批次 | 范围 | 说明 |
| --- | --- | --- |
| 1 基础设施 | `logging` 上下文接口、traceId 中间件与响应头、Internal API 接收、访问日志、`SafeGo` 上下文版本、cron / worker 运行 ID、`BotNotifier` 改用 traceId；Bot 全量接入 | 完成后 Bot 全部日志与 API 访问日志、跨服务调用已可串联 |
| 2 handlers 与中间件 | `internal/handlers`、`internal/middleware`、`internal/app` | handler 内日志改用上下文接口，并把 `c.Request.Context()` 传给下层 |
| 3 账号与认证 | `services/auth`、`account`、`accessauth`、`user`、`email` | |
| 4 媒体库策略 | `services/policy`（含 `sync_worker`、默认 / 用户顺序） | |
| 5 计费与权益 | `services/payment`、`redemption`、`entitlement`（含保号 worker） | |
| 6 媒体与订阅 | `services/subscription`、`media`、`mediagap`、`tvcalendar`、`playback`、`nowplaying`、`integrations/moviepilot` | |
| 7 Telegram 与系统 | `services/telegram`（含提醒 worker）、`device`、`system`、`integrations/notifier` | |
| 8 115 与播放共用包 | `services/directplay`、`p115account`、`p115quota`、`p115ops`、`p115alert`、`embytoken`、`playbacksource`、`integrations/p115`、`integrations/emby` | 与 Gateway 共用：Gateway 调用不带 traceId，输出不变；发布需重建 Gateway |
| 9 收口 | 剩余调用点；新增检查禁止 `internal/logging` 之外直接调用 `log.Printf` / `log.Println` 及无上下文的 `logging.Infof` / `Debugf` | 检查以 Go 测试实现，纳入 `go test ./...` |

- 签名调整原则：被迁移函数补 `ctx context.Context` 首参；可统一修改的内部调用方同步修改，不保留旧签名重载。
- 每批只改日志调用与上下文传递，不顺带改业务逻辑或日志文案。

### 5. 失败路径与边界条件

- 外部传入的 `X-Request-Id` 在公网路由一律忽略；Internal API 只接受格式合法的值。
- 异步任务继承 traceId 但不继承取消；请求结束不会中断已派生的后台任务（与现状一致）。
- traceId 不包含任何用户、Token 或敏感信息，可安全返回给前端。
- Gateway 进程日志与行为不变；共用包在 Gateway 中无 traceId 时不追加字段。

## 影响范围

- API：`logging`、`app`、`middleware`、`handlers`、`async`、几乎全部 `services` 与 `integrations` 的日志调用与函数签名。
- Bot：日志初始化、Telegram update 入口、FastAPI 中间件、`api_client`。
- Web：无代码变更（可从响应头读取 `X-Request-Id`，本方案不改前端展示）。
- 配置 / 部署：无新增环境变量；批次 8 需要重建 Gateway。
- 文档：`docs/system-architecture.md`（日志与链路）、`docs/runbooks/deployment-troubleshooting.md`（按 traceId 排查）、`docs/reference/bot-architecture-reference.md`。

## 验证方式

### 编译/测试

- `go -C services/api test ./...`、`go -C services/api vet ./...`、`go -C services/api build ./...`（每批）。
- `services/bot`：`python -m py_compile main.py`、`python -m pytest tests`（批次 1 及涉及 Bot 的批次）。
- 新增测试：中间件生成 / 忽略公网头 / 接收合法内部头 / 响应头；上下文日志输出 traceId、无值不追加；`SafeGo` 上下文版本继承且不继承取消；cron / worker 每次运行生成新 ID；`BotNotifier` 发送当前 traceId；Bot 过滤器、update 与 FastAPI 入口设置 traceId、`api_client` 携带请求头；批次 9 的禁用检查。

### 手工验证

- 前端一次失败请求：响应头 `X-Request-Id` 与 API 日志中 `traceId` 一致。
- Bot `/libraries` 调整顺序：Bot 日志与 API Internal API 日志 traceId 一致。
- 订阅审批通知：API 触发通知与 Bot 处理通知日志 traceId 一致。
- 定时任务一次运行内日志 traceId 一致，不同运行不同。

## 落地后文档处理

- 日志与链路规则沉淀到 `docs/system-architecture.md` 与排障手册。
- 批次 9 完成并验收后，本方案移入 `docs/archive/plan/architecture/`。
