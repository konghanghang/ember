# 日志链路 traceId 实现方案

> 状态：批次 1 已随 `v2.7.0` 发布，批次 2–9 已实现，待部署与实机验收
> 负责人：Ember
> 更新时间：2026-12-13

## 背景（接入前）

- API 的业务日志是约 635 处全局 `log.Printf` / `logging.Infof`，分布在约 100 个文件里，不经过请求上下文；同一请求的日志无法串联。
- API 访问日志（`logging.GinAccessLogger`）只记录方法、路径、状态码和耗时，没有请求标识。
- Bot 没有任何请求标识；API 回调 Bot 的 `BotNotifier` 虽然发送 `X-Request-Id`，但值是进程内自增序号（`bot-notify-N`），Bot 也不读取，两端日志对不上。
- 排查用户反馈、审批 / 通知链路或异步任务时，只能靠时间和用户 ID 人工拼接日志。

## 目标

1. API 与 Bot 在请求、Telegram update、定时任务和 worker 处理过程中输出的应用日志都带 `traceId`，同一请求（含它派生的异步任务和跨服务调用）的日志可以用同一个值串起来。
2. API 在响应头 `X-Request-Id` 返回 `traceId`，便于用户或前端报错时提供。
3. 定时任务、后台 worker 每次运行有独立 `traceId`，运行内的日志可串联。
4. 迁移完成后有自动检查，禁止新增不带上下文的日志调用。

## 非目标

- 不改 Playback Gateway：它已有进程内 `requestId`，并有意不信任外部请求头；本方案不统一其格式，也不接入 API 的 `traceId`。
- 不接入 Nginx、Web 前端日志或外部日志平台（OpenTelemetry、Jaeger 等）。
- 不改变日志级别语义、现有日志字段与文案（只追加 `traceId`）；两处外部 `X-Request-Id` 读取按方案第 2 节收口。Telegram 重复绑定码告警保留 `code` 字段，值固定为 `[REDACTED]`。
- 不给以下日志加 `traceId`：GORM SQL 日志（独立 logger）、cron 库自身日志、进程启动 / 关闭阶段日志与 `log.Fatalf`。
- 不新增前端读取或展示 `X-Request-Id` 的入口。
- 不改变任何调用的取消语义，见方案设计第 2 节。
- 不涉及数据库变更。

## 当前事实

- 批次 1 已部署。API 在请求入口生成 `traceId`，已鉴权的内部请求可沿用合法的上游 ID。Bot 的 HTTP 入口和 Telegram update 已接入，API 业务日志的本地迁移已完成。现行规则见[系统架构](../../system-architecture.md)和[部署排障](../../runbooks/deployment-troubleshooting.md)。
- 部署验证已覆盖普通成功与失败请求的 API 访问日志。通过 Bot 客户端读取非敏感配置时，Internal API 响应头与访问日志均沿用调用方传入的标识。真实 Telegram update 到业务处理的完整链路仍待核对。

### 批次 2–9 本地进度

- Handler、服务、内部接口、测试替身及共用适配器已同步签名。请求派生的异步通知和独立超时任务继承链路标识，原本接受请求取消的调用保持原有取消边界。
- 115 合并调用采用首个发起者的标识。账号告警直接派生后台任务，沿用触发方标识。日历按非空校正批次分配标识，异常时通过 `workerTraceId` 关联常驻任务堆栈。
- 调度器封装为每轮任务分配独立标识，panic 与本轮业务日志关联。防重入跳过事件单独记录。原有启动、关闭、进程级限流配置初始化、日志包和 Gateway 保持豁免。
- 已清空待迁移目录和过渡用 `context.TODO()`。日志检查覆盖业务闭包，旧的无上下文 `async.SafeGo` 已移除，异步异常保留 `[async.SafeGo]` 日志前缀。
- 各域完成定向验证，合并工作区运行 Go 全量单测、竞态检测、静态检查、构建和 Bot 回归。未对每个中间批次分别构建或提交。全量回归未启用 PostgreSQL 集成库。
- 后续发布需重建 API 和 Gateway。完成下方手工验证后再归档。

### 批次 1 接入前的代码盘点

- 日志包：`services/api/internal/logging/logger.go`，导出 `Infof` / `Debugf` / `GinAccessLogger` / `Init` 等，未接收 `context.Context`。
- 路由：`services/api/internal/app/server.go` 使用 `gin.New()` + `GinAccessLogger()` + `gin.Recovery()`；Internal API 路由组挂 `middleware.InternalAuth()`（`internal/app/routes.go`）。
- 日志调用：631 处 `log.Printf`、9 处 `log.Println`、7 处 `logging.Debugf`、13 处 `log.Fatalf` / `log.Fatal`；`logging.Infof` 在包外没有调用方。
- 已有的请求标识读取：`internal/common/httpx/response.go` 的 `InternalError` 先读 gin 上下文键 `requestId`（全仓没有任何地方设置），再回退到请求头 `X-Request-Id` 并写入日志；`internal/handlers/tv_calendar.go` 的 `HandleEmbyWebhook` 直接把请求头 `X-Request-Id` 写入日志。两处的值都由外部控制。
- `BotNotifier`：`post` / `postAndDecode` 与约 25 个 `Notify*` 方法都不接收 `ctx`；日志自带 `requestId=bot-notify-N` 字段，逐次调用可区分。
- panic：`gin.Recovery()` 的 panic 日志经 `gin.DefaultErrorWriter` 输出，不经过 `logging`。
- 异步：`internal/async/safe.go` 的 `SafeGo(name, fn)` 不携带上下文，调用点 28 处。Gateway 之外另有 7 处裸 `go`：`handlers/user.go`（旧邮箱通知）、`services/tvcalendar/service.go`、`services/directplay/lease_guard.go` 与 `source_warm.go`、`services/p115alert/dispatcher.go`、`integrations/p115/cookie_source_flight.go` 与 `cookie_upload_info_cache.go`。
- 多请求共用一次执行的结构：`integrations/p115` 的两个合并请求、`services/tvcalendar/correction_debouncer.go` 的去抖、`services/p115alert/dispatcher.go` 的异步告警。
- 取消语义现状：`internal` 下有 77 处 `context.Background()` / `context.TODO()`，这些调用目前不随请求取消。
- 定时任务与 worker：`internal/app/cron.go`、`cron_scheduler.go`、`p115_cleanup_cron.go`，`services/policy/sync_worker.go`，`services/telegram/reminder_worker.go`，`services/entitlement/watch_retention_worker.go`。
- 上下文现状：`internal/services` 下 1367 个函数中约 295 个接收 `ctx context.Context`；其余需要补参数。
- 与 Gateway 共用的包：`services/directplay`、`services/p115account`、`services/p115quota`、`services/p115alert`、`services/embytoken`、`services/playbacksource`、`integrations/p115`、`integrations/emby`、`integrations/notifier`、`internal/config`、`internal/db`。
- Bot：日志在 `services/bot/app/server.py` 统一初始化（`logging.Formatter("%(asctime)s %(levelname)s %(name)s: %(message)s")`）；Internal API 调用集中在 `app/clients/api_client.py` 的 `_request`；通知入口是 FastAPI，已有 `log_http_request` 中间件输出访问日志。
- Bot Telegram 入口：`Application` 开启 `concurrent_updates(8)`；group -1 已注册 `TypeHandler(Update, handle_update_lifecycle)`。python-telegram-bot 同一 group 只执行第一个匹配的 handler。webhook 模式下 update 由 FastAPI 路由调用 `tg_app.process_update` 处理。

## 方案设计

### 1. traceId 的产生与传递

| 场景 | traceId 来源 |
| --- | --- |
| 公网 / 前端请求 API | 中间件生成；忽略请求携带的 `X-Request-Id`，防止外部伪造或注入 |
| Bot 调用 Internal API | 采用请求头 `X-Request-Id`（仅 `InternalAuth` 通过的路由组）；缺失或不合法时生成 |
| API 回调 Bot 通知 | `BotNotifier` 发送当前上下文的 `traceId`；Bot 接收后用作本次处理的 traceId |
| Bot 处理 Telegram 更新 | 每个 update 生成一个 |
| 请求派生的异步任务（`SafeGo` 与裸 `go`） | 继承原请求 traceId |
| 合并请求（多个调用方共用一次执行） | 沿用首个发起者的 traceId |
| 115 账号告警 | 后台发送沿用触发状态变更的 traceId |
| 去抖合并后的执行 | 独立生成 |
| 定时任务 / worker | 每次运行（cron 一次触发、worker 一次批量 / 一个任务）生成一个 |

- 格式：16 位小写十六进制随机值；接收外部值时要求匹配 `^[A-Za-z0-9._-]{1,64}$`，否则丢弃并重新生成。
- API 所有响应（含错误与 panic 后的 500）都设置 `X-Request-Id`。
- 中间件顺序：traceId 中间件注册在 `GinAccessLogger` 与 recovery 之前，先生成并写入响应头；Internal API 路由组在 `InternalAuth` 之后再挂一个中间件，请求头合法时覆盖上下文中的 traceId 并重设响应头。

### 2. API 日志接口

- `logging` 包新增上下文接口（命名开发时定稿）：`WithTraceID(ctx, id) context.Context`、`TraceID(ctx) string`、`InfoCtx(ctx, format, args...)`、`DebugCtx(ctx, format, args...)`。
- 输出格式：在原日志首行末尾追加 ` traceId=<id>`，多行日志（如带堆栈的 panic 日志）不追加到最后一行；上下文中没有 traceId（例如 Gateway 调用共用包）时不追加，Gateway 日志保持原样。
- 中间件把 traceId 写入 `c.Request.Context()`，handler 把 `c.Request.Context()` 向下传递。
- 取消语义不变：新增的 `ctx` 参数只用于携带 traceId。下层原本使用 `context.Background()` / `context.TODO()` 的数据库或外部调用，改为 `context.WithoutCancel(ctx)`，不随请求取消；原本已使用请求 `ctx` 的调用保持不变。
- 过渡写法：调用方所在批次尚未迁移、拿不到 `ctx` 时，传 `context.TODO()`；批次 9 清零。
- `async.SafeGo` 增加带上下文的版本，新 goroutine 使用 `context.WithoutCancel(ctx)` 继承 traceId，不继承请求取消；panic 日志带 traceId。裸 `go` 按同一规则继承，随所在批次处理。
- panic：改用 `gin.CustomRecovery`，在回调里补一行带 traceId 的日志并返回 500；gin 原有的 panic 输出与响应保持不变。
- 定时任务与 worker 在每次运行入口生成 traceId 并向下传递；`internal/app/cron.go` 中不接收 `ctx` 的闭包（验证码清理、排行榜生成）随对应域批次迁移后再接入。
- 访问日志三类（失败 / 慢请求 / debug）都输出 traceId。
- 外部 `X-Request-Id` 读取收口：`InternalError` 删除对 gin 上下文键 `requestId` 与请求头的读取，日志改为只带 traceId；`HandleEmbyWebhook` 的日志把原 `requestId=` 字段统一改为 `traceId=`（值为上下文 traceId，不再读取外部请求头）。
- `BotNotifier`：`post` / `postAndDecode` 与 `Notify*` 方法补 `ctx` 首参，请求头 `X-Request-Id` 改发 traceId；上下文没有 traceId 时生成一个。日志中原有的 `requestId=bot-notify-N` 字段保留，用于区分同一 traceId 下的多次通知。

### 3. Bot

- 用 `contextvars.ContextVar` 保存 traceId，logging `Filter` 注入 `%(trace_id)s`，Formatter 追加 `traceId=...`；无值时输出 `-`。
- `Filter` 挂在 stream 与 file 两个 handler 上，不挂在 root logger 上，保证子 logger 与第三方库的记录也带字段。
- Telegram：在已有的 `handle_update_lifecycle`（group -1）开头为每个 update 设置 traceId，不再新增同组 handler。
- FastAPI：在已有的 `log_http_request` 中间件里读取 `X-Request-Id`（同样校验格式），缺失时生成；访问日志带 traceId。
- webhook 模式下，FastAPI 中间件与 update 入口各设置一次 traceId：update 入口在 webhook 模式复用已有值，访问日志与 update 处理日志相同；polling 模式每个 update 生成新值。
  - 实证（批次 1，Starlette 中间件直调 ASGI 应用，未启动 uvicorn）：中间件在 `call_next` 前设置的值，在路由与 `process_update` 内的 handler 中都可见；路由或 handler 里改写后的值回不到中间件；并发 update 之间不串值。
  - `v2.7.0` 发布验证已按 `requirements.txt` 安装依赖并通过 Bot 测试，真实 uvicorn 下跨请求隔离仍未实测。
- Bot 仅对通过 `X-Internal-Secret` 校验的 `/notify/*`、`/internal/*` 采用合法外部 `X-Request-Id`，`/telegram/webhook` 等公网入口一律自行生成。
- `api_client` 的统一请求入口把当前 traceId 放进 `X-Request-Id`。

### 4. 分批交付

原计划按以下批次单独测试与提交，实际验证范围见上方本地进度。

| 批次 | 范围 | 说明 |
| --- | --- | --- |
| 1 基础设施 | `logging` 上下文接口、traceId 中间件与响应头、Internal API 接收、访问日志、recovery、`SafeGo` 上下文版本、cron / worker 运行入口生成 ID、`BotNotifier` 签名与请求头、两处外部 `X-Request-Id` 读取收口、带白名单的禁用检查；Bot 全量接入 | 完成后可串联：Bot 全部日志、API 访问日志、Bot→API 调用。API→Bot 通知与 cron 运行内的串联，随调用方所在批次迁移逐步生效 |
| 2 handlers 与中间件 | `internal/handlers`、`internal/middleware`、`internal/app` | handler 内日志改用上下文接口，并把 `c.Request.Context()` 传给下层 |
| 3 账号与认证 | `services/auth`、`account`、`accessauth`、`user`、`email` | |
| 4 媒体库策略 | `services/policy`（含 `sync_worker`、默认 / 用户顺序） | |
| 5 计费与权益 | `services/payment`、`redemption`、`entitlement`（含保号 worker） | |
| 6 媒体与订阅 | `services/subscription`、`media`、`mediagap`、`tvcalendar`、`playback`、`nowplaying`、`integrations/moviepilot` | |
| 7 Telegram 与系统 | `services/telegram`（含提醒 worker）、`device`、`system`、`integrations/notifier` | |
| 8 115 与播放共用包 | `services/directplay`、`p115account`、`p115quota`、`p115ops`、`p115alert`、`embytoken`、`playbacksource`、`integrations/p115`、`integrations/emby` | 与 Gateway 共用：Gateway 调用不带 traceId，输出不变；发布需重建 Gateway |
| 9 收口 | 剩余调用点；清零过渡用的 `context.TODO()`；禁用检查的白名单收缩到只剩固定豁免 | |

- 禁用检查：以 Go 测试实现，纳入 `go test ./...`；禁止直接调用 `log.Printf` / `log.Println` 及无上下文的 `logging.Infof` / `Debugf`。批次 1 上线时白名单包含全部未迁移的包，每批迁移后移除对应条目，防止已迁移的包回退。固定豁免：`internal/logging` 自身、`internal/playbackgateway`、进程启动 / 关闭阶段代码与 `log.Fatalf`。
- 签名调整原则：被迁移函数补 `ctx context.Context` 首参；可统一修改的内部调用方同步修改，不保留旧签名重载。
- 涉及用户状态流转的链路，迁移前确认已有测试覆盖；没有覆盖时先补特征测试再改签名。
- 每批只改日志调用与上下文传递，不顺带改业务逻辑或日志文案。

### 5. 失败路径与边界条件

- 外部传入的 `X-Request-Id` 在公网路由一律忽略；Internal API 只接受格式合法的值。
- 异步任务继承 traceId 但不继承取消；请求结束不会中断已派生的后台任务（与现状一致）。
- 客户端断开不会中断迁移前不受请求取消影响的数据库或外部调用（与现状一致）。
- panic 后的 500 响应带 `X-Request-Id`，且有一行带 traceId 的日志可定位到 panic 输出。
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
- 新增测试：中间件生成 / 忽略公网头 / 接收合法内部头 / 响应头；上下文日志输出 traceId、无值不追加、多行日志追加在首行；panic 后响应头与 traceId 日志；`InternalError` 与 Emby webhook 不再输出外部请求头的值；`SafeGo` 上下文版本继承且不继承取消；合并请求、异步告警、去抖的 traceId 归属；cron / worker 每次运行生成新 ID；`BotNotifier` 发送当前 traceId、无值时生成、保留 `requestId` 字段；Bot 过滤器、update 与 FastAPI 入口设置 traceId、并发 update 之间 traceId 不串、`api_client` 携带请求头；禁用检查及其白名单。

### 手工验证

- 已核对失败响应带 `X-Request-Id`、失败访问日志带 `traceId`。仍需从浏览器对同一次失败请求逐值比对。
- Bot `/libraries` 调整顺序：Bot 日志与 API Internal API 日志 traceId 一致，同时核对响应头、访问日志和业务日志。
- 订阅审批通知：API 触发通知与 Bot 处理通知日志 traceId 一致。
- 定时任务一次运行内日志 traceId 一致，不同运行不同。

## 落地后文档处理

- 日志与链路规则沉淀到 `docs/system-architecture.md` 与排障手册。
- 批次 9 完成并验收后，本方案移入 `docs/archive/plan/architecture/`。
