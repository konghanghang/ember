# Ember 代码审计记录

最新一轮在前。第三轮正文之后保留第二轮复审原文，不代表当前实现。

## 第三轮：全量审计（2026-12-12）

### 检查点

- 审计基线：`master@31a49f4d`。审计期间 master 另有两笔只改 `docs/plan/` 的提交（至 `d72a8f88`），不影响结论。
- 方式：7 个只读分片并行审计（API 安全、状态流转与并发、外部集成、前端、Bot、API 与前端合同、部署与数据库），汇总时去重。没有修改代码、启动服务、连接数据库或调用真实第三方接口。
- 编号沿用 `AUD-NNN`，本轮自 AUD-016 起。等级：P1 高、P2 中、P3 低。本轮未确认 P0。
- “复核”列：`✓` 表示汇总时已对照代码再次核对；`部分` 表示只核对了其中一半；`—` 表示仅来自分片报告，修复前需先复核。
- “口径”列：`需确认` 表示修复会改变用户可见行为、对外合同或默认值，动手前先确认。
- 路径前缀：`API/` = `services/api/internal/`，`WEB/` = `services/web/src/`，`BOT/` = `services/bot/app/`。行号以审计基线为准。
- 涉及用户状态流转的条目，修复前先补会失败的测试。

### 进度快照（2026-12-13）

- 编号问题 44 条：已修复 28 条，核实后不改代码 1 条（AUD-022），待修复 15 条。各条状态与提交号见问题总表，修复记录、复核订正与未处理的残留见对应详情。
- 待修复且需先确认口径：AUD-030、033、038、041（含并入的 AUD-055）、054、056、057。
- 待修复且口径明确：AUD-043、046、049、059。
- 待修复的文档与配置类：AUD-031、032、058。
- “P3 与可优化项”清单尚未开始处理。
- 审计之外新增一项：Emby 补偿任务重试超限时通知管理员（`07f8117b`），记录在 AUD-042 详情下。

### 问题总表

| 编号 | 等级 | 子系统 | 问题 | 复核 | 口径 | 状态 |
|---|---|---|---|---|---|---|
| AUD-016 | P1 | API | Emby API Key 经 URL 泄露到日志、数据库和管理端响应 | ✓ | | 已修复，`c4b22776`，已推送 |
| AUD-017 | P1 | API | 付款 / 兑换后的 Emby 同步没有持久意图 | ✓ | | 已修复，`84bda967`，已推送 |
| AUD-018 | P1 | 部署 | Compose 不透传 Stripe 与 Turnstile 密钥 | ✓ | | 已修复，`451a0d5b`，已推送 |
| AUD-019 | P1 | Bot | polling 锁续租一次失败即永久停收消息 | ✓ | | 已修复，`2673f2c8`，已推送 |
| AUD-020 | P1 | API / Web | `bind-webapp` 用 401 表示 initData 无效，前端强制登出 | ✓ | 已确认 | 已修复，`8df2fd76`，已推送 |
| AUD-021 | P1 | API | MoviePilot 订阅不判业务 `success=false` | ✓ | | 已修复，`dd753556`，已推送 |
| AUD-022 | P3 | API / 部署 | Emby webhook 口令不拒绝占位值（核实后由 P1 降级） | ✓ | 已确认 | 不改代码 |
| AUD-023 | P2 | API | 注册接口无限流、无人机校验 | ✓ | 已确认 | 已修复，`076f2848`，已推送 |
| AUD-024 | P2 | API / 部署 | Internal API 经 Nginx 对公网可达 | ✓ | 已确认 | 已修复，`6d55bc21`，已推送 |
| AUD-025 | P2 | API | Telegram 绑定码 6 位数字且无失败计数 | ✓ | 已确认 | 已修复，`67755f27`，已推送 |
| AUD-026 | P2 | Bot / 部署 | Bot 端口绑定全部网卡，文档端点未关闭 | 部分 | 已确认 | 已修复，`1fe8f0d0`，已推送 |
| AUD-027 | P2 | API | 公开的兑换码校验接口返回完整模型 | ✓ | 已确认 | 已修复，`828d65a4`，已推送 |
| AUD-028 | P2 | API | 用户订单列表带出管理侧字段 | ✓ | 已确认 | 已修复，`828d65a4`，已推送 |
| AUD-029 | P2 | API / Web | MoviePilot 原始错误对普通用户可见 | ✓ | 已确认 | 已修复，`828d65a4`，已推送 |
| AUD-030 | P2 | API | 首启管理员临时口令明文写日志 | ✓ | 需确认 | 待修复 |
| AUD-031 | P2 | API | `JWT_SECRET` / `CONFIG_ENCRYPTION_KEY` 不拒绝示例占位值 | 部分 | | 待修复 |
| AUD-032 | P2 | 文档 | 公开文档含维护者生产实例信息与本机绝对路径 | 部分 | | 待修复 |
| AUD-033 | P2 | API | 无有效权益时 `users.expires_at` 保留旧值 | ✓ | 需确认 | 待修复 |
| AUD-034 | P2 | API | 多权益用户换到未配置等级的分组后重算永久失败 | ✓ | | 已修复，`24e982fc`，已推送 |
| AUD-035 | P2 | API | 删除用户不收口待支付订单 | ✓ | 已确认 | 已修复，`b23b2396`，已推送 |
| AUD-036 | P2 | Bot | 入群先禁言后建单，失败无回滚 | ✓ | 已确认 | 已修复，`eabaa11f`，已推送 |
| AUD-037 | P2 | API | 网页入群验证先写终态再回调 Bot | ✓ | 已确认 | 已修复，`404af348`，已推送 |
| AUD-038 | P2 | API | Stripe 履约不核对金额、币种、`livemode`，无退款 / 拒付处理 | ✓ | 需确认 | 待修复 |
| AUD-039 | P2 | API | 预警发送失败也写去重记录 | ✓ | 已确认 | 已修复，`d1f2ff57`，已推送 |
| AUD-040 | P2 | API | 邮箱验证码日限额被清理与消费删除重置 | ✓ | 已确认 | 已修复，`9b1d8309`，本地已提交，未推送 |
| AUD-041 | P2 | API / Bot | API 到 Bot 的通知失败即丢失 | ✓ | 需确认 | 待修复 |
| AUD-042 | P2 | API | Emby 建号回滚失败被吞，留下孤儿账号 | ✓ | 已确认 | 已修复，`00082aa9`，已推送 |
| AUD-043 | P2 | API | 共享 Emby / MoviePilot 客户端无锁改写配置 | ✓ | | 待修复 |
| AUD-044 | P2 | Bot | 快捷解封先改库后调 Telegram | ✓ | 已确认 | 已修复，`ced886e9`，本地已提交，未推送 |
| AUD-045 | P2 | Web | 登出请求失败时不跳登录页 | ✓ | 已确认 | 已修复，`78dd6a87`，已推送 |
| AUD-046 | P2 | Web | Mini App 防串号校验冷启动不生效 | ✓ | | 待修复 |
| AUD-047 | P2 | Web | 发起支付后购买按钮卡在“跳转中” | ✓ | 已确认 | 已修复，`78dd6a87`，已推送 |
| AUD-048 | P2 | Web | 管理员敏感操作无防重复提交，重置密码先展示后提交 | ✓ | 已确认 | 已修复，`78dd6a87`，已推送 |
| AUD-049 | P2 | Web | 列表加载被套餐组请求串行阻塞 | ✓ | | 待修复 |
| AUD-050 | P2 | Web | 后台分页列表无过期响应保护 | ✓ | | 已修复，`52d5fd79`，本地已提交，未推送 |
| AUD-051 | P2 | Bot | `/mysubs` 把电视剧显示成电影 | ✓ | | 已修复，`b5436527`，已推送 |
| AUD-052 | P2 | Bot | 没有全局 error handler，回调不应答 | ✓ | 已确认 | 已修复，`69d2be51`，本地已提交，未推送 |
| AUD-053 | P2 | Bot | polling 模式下 update 串行处理 | ✓ | 已确认 | 已修复，`69d2be51`，本地已提交，未推送 |
| AUD-054 | P2 | Bot | webhook 注册失败 6 次后放弃，健康检查仍 200 | 部分 | 需确认 | 待修复 |
| AUD-055 | P2 | Bot | Telegram 429 / 超时未处理 | ✓ | 已确认 | 并入 AUD-041，待修复 |
| AUD-056 | P2 | API | `GET /user/subscriptions` 返回裸数组 | ✓ | 需确认 | 待修复 |
| AUD-057 | P2 | Bot / API | Bot 时间展示回退 `TZ` 而非 `CRON_TIMEZONE` | ✓ | 需确认 | 待修复 |
| AUD-058 | P2 | 文档 | `AUTO_MIGRATE` 等部署文档与实现不符 | ✓ | 需确认 | 待修复 |
| AUD-059 | P2 | 部署 | `make db-backup` 硬编码 `-U postgres` | ✓ | | 待修复 |

### P1 详情

#### AUD-016：Emby API Key 经 URL 泄露

- **定位**：`API/integrations/emby/emby.go:173, 253, 291, 384, 460, 522, 621, 1047, 1099`；`API/integrations/emby/library.go:545, 606`。
- **触发与影响**：这些调用把 Key 拼成 `?api_key=`，失败时用 `%v` 包装 `*url.Error`，错误文本带完整 URL。Emby 不可达或超时即可触发。扩散路径：
  - 日志：`library.go:170, 219` 以及 `httpx.InternalError`。
  - 数据库：`API/services/policy/effective_policy.go:133` 经 `truncateError`（只截断不脱敏）写入 `emby_policy_sync_tasks.last_error`；`API/services/account/emby_compensation.go:261` 写入 `failed_emby_async_ops.last_error`。
  - 管理端响应：`API/handlers/system.go:45`、`API/services/policy/media_library_settings.go:699`。
- **建议与验收**：统一改用 `X-Emby-Token` 请求头（`API/config/config.go:682-687` 已是这种写法），连接错误统一走 `upstream.SafeUpstreamError(err, "emby")`，`system.go:45` 改回通用文案。补单测断言传输失败时的错误文本不含密钥。修复后清理两张表的历史 `last_error`，并评估轮换密钥。
- **修复记录（2026-12-12）**：按确认口径只移走密钥、不改错误文案。11 处请求改为只用 `X-Emby-Token` 传递，新增 `TestAPIKeyNeverTravelsInURL` 覆盖全部调用点。历史数据不做清理：`emby_policy_sync_tasks.last_error`、`failed_emby_async_ops.last_error`、`media_gap_scans.error_message` 与日志中可能残留旧密钥，上线后须轮换 Emby API Key 使其失效。`System/Info`、`Items/Counts`、`Images/Primary` 三个接口不在仓库合同内，请求头认证需部署后在真实 Emby 上验证。

#### AUD-017：付款 / 兑换后的 Emby 同步没有持久意图

- **定位**：`API/services/payment/service.go:1382-1391`；`API/services/redemption/service.go:141-150`；`API/services/policy/media_library_settings.go:1466-1477`；`API/services/policy/sync_worker.go:148-156, 218-231`。同模式：`API/services/payment/entitlements.go:81-85, 133-135`。
- **触发与影响**：履约事务提交后才起 goroutine 同步 Emby，事务内不写同步意图。同步失败只落 `failed` 任务且 `next_retry_at` 为空，没有自动重试；事务内入队的 `EnqueueUserPolicySyncTx` 只有观看保号一个调用方。已过期用户付款或兑换时 Emby 短暂不可用，或进程在 goroutine 完成前重启，用户已付款但 Emby 持续禁用；后一种情况连失败记录都没有。
- **建议与验收**：在 `fulfillPayment` 和 `redeemCodeWithDB` 的事务内调用 `EnqueueUserPolicySyncTx`，提交后立即消费，与观看保号链路一致；四个调用点一起收口。补“提交后同步失败 / 进程中断”的恢复测试。是否给 `failed` 增加自动退避属行为变更，单独确认。
- **修复记录（2026-12-12）**：按确认口径只解决“进程中断导致同步意图丢失”，`failed` 任务的自动重试另议。支付履约、兑换续期、人工补偿、设置权益等级四处改为事务内调用 `EnqueueUserPolicySyncTx`，提交后用 `ProcessPendingUserPolicySync` 消费；前两处仍为后台异步，后两处仍在请求内同步完成。新增 `API/app/integration_policy_intent_test.go` 4 个用例，在专用 PostgreSQL 与假 Emby 上执行通过。Emby 不可达时任务仍落为 `failed` 等人工处理，行为与修复前一致。

#### AUD-018：Compose 不透传 Stripe 与 Turnstile 密钥

- **定位**：`infrastructure/docker/docker-compose.yml:61-82`；`API/services/payment/service.go:1004-1007`；`API/services/auth/turnstile.go:74`；`API/config/config.go:2308`；`docs/reference/configuration-reference.md:194-195`；`docs/runbooks/deployment-environment.md:74, 243, 252`。
- **触发与影响**：代码只从环境变量读 `STRIPE_WEBHOOK_SECRET` 和 `TURNSTILE_SECRET_KEY`，compose 用显式 `environment:` 列表且没有 `env_file`，列表里没有这两项。按文档写进 compose `.env` 不生效：启用 Stripe 后 webhook 恒判未配置，付款后不履约；Turnstile 无法开启。
- **建议与验收**：`ember-api` 的 `environment` 增加两项透传（默认空），模板以注释列出，部署文档同步。
- **修复记录（2026-12-12）**：`infrastructure/docker/docker-compose.yml` 的 `ember-api` 环境变量清单新增 `STRIPE_WEBHOOK_SECRET` 与 `TURNSTILE_SECRET_KEY` 两项透传，默认值为空；`docs/runbooks/deployment-environment.md` 新增“仅经环境变量注入的密钥”小节并在可选变量表补 `STRIPE_WEBHOOK_SECRET`。`environment:` 优先级高于 `env_file:`，以 `env_file:` 注入这两项的既有部署升级后会被空值覆盖，须改为在 compose `.env` 中填写。`infrastructure/docker/.env.example` 未改。Compose 文件只做了 YAML 解析检查，未用 `docker compose config` 渲染，也未部署验证。

#### AUD-019：Bot polling 锁续租一次失败即永久停收消息

- **定位**：`BOT/server.py:299-315, 525-539`；`BOT/clients/api_client.py:583-609`。
- **触发与影响**：`renew_polling_lock` 对网络失败、5xx 和 409 一律返回 `False`，续租循环收到后立即停掉 updater 并退出，不重新抢锁。`/health` 在 polling 模式恒返回 `ok`，容器不会重启。API 重启或发版撞上续租即可触发，之后 Bot 不处理任何命令、回调和入群事件。
- **建议与验收**：只有明确 409 才停；网络错误或 5xx 在租约剩余时间内重试；彻底失锁后退出进程或让 `/health` 返回非 200。补 pytest：续租瞬时失败不应停 polling。
- **修复记录（2026-12-12）**：`renew_polling_lock` 改为区分续租成功、明确丢锁（409）与暂不可达；续租循环在 90 秒租约内重试暂时性失败，明确丢锁或租约耗尽时停止 polling 并向自身发送 SIGTERM 退出，由容器重启策略拉起后重新申请锁。关停流程不再对已停止的 updater 重复调用 `stop()`（PTB 21.6 会抛 `RuntimeError` 并中断后续的锁释放）。`/health` 行为未改。新增 6 个 pytest 用例；未在真实容器内验证“退出后自动重启并重新抢锁”。

#### AUD-020：`bind-webapp` 用 401 表示 initData 无效

- **定位**：`API/handlers/telegram.go:155-162`；`WEB/api/request.ts:74-85`；`WEB/main.ts:45-53`；`WEB/views/LoginView.vue:220-229`。
- **触发与影响**：Mini App 内 initData 过期后，用户按提示用密码登录，自动绑定带着同一份 initData 发出并得到 401。前端把除登录 / 登出外的 401 都当会话失效，刚登录就被清会话并提示“登录已过期”，除非重开小程序。
- **建议与验收**：后端把业务校验失败改为 400 并保留 `code`（改变对外状态码，需确认）；只动前端豁免属于打补丁。补拦截器与登录流组合层的测试。
- **修复记录（2026-12-12）**：按确认口径改后端，`POST /telegram/bind-webapp` 在 `initData` 无效或过期时由 401 改为 400，`code=telegram_auth_invalid` 不变；`POST /login/telegram-webapp` 的 401 不变。复核发现更常见的触发条件：`initData` 有效期 5 分钟（`API/services/auth/telegram_login.go:20`），未绑定用户打开小程序后超过 5 分钟才完成密码登录即可触发。新增后端用例覆盖过期 `initData`。前端未改：绑定请求本身是 `silent`，登录页已有“自动绑定失败”提示；未新增前端用例，未在真实小程序内验证。

#### AUD-021：MoviePilot 订阅不判业务失败

- **定位**：`API/integrations/moviepilot/client.go:463-488`；对照同文件 `427-431` 的注释与下载接口判定；调用方 `API/services/subscription/service.go:885, 973`。
- **触发与影响**：`CreateSubscription` 只看 HTTP 状态。上游以 200 加 `success=false` 拒绝时不写 `mpError`，订阅保持已通过，实际没有下发，手动重试也显示成功。
- **证据边界**：仓库没有 MoviePilot 的版本化合同文档；订阅接口是否沿用该语义，依据的是代码对同一上游的自述，未证实。
- **建议与验收**：先补合同文档；`CreateSubscription` 复用 `parseJSONMap` 与 `lookupResponseSuccess`，补 200 加 `success=false` 的单测。
- **修复记录（2026-12-12）**：`CreateSubscription` 读取响应体，顶层 `success=false` 时返回 `ErrMoviePilotSubscribeRejected`（附 MoviePilot 的 `message`，截断到 200 字符以保证能写入 `mp_error`）；缺少 `success` 字段或非 JSON 响应仍按成功处理。调用方未改。MoviePilot 官方文档确认统一响应信封为 `success` / `message` / `data`，但新增订阅接口在哪些场景（如订阅已存在）返回 `success=false` 仍未证实，仓库也未补 MoviePilot 合同文档；测试使用假响应，未对真实 MoviePilot 验证。拒绝原因经 `mpError` 对普通用户可见（见 AUD-029）。

#### AUD-022：Emby webhook 口令不拒绝占位值

- **定位**：`API/handlers/tv_calendar.go:239-251, 411-413`；`API/app/routes.go:38`；`infrastructure/docker/docker-compose.yml:74`；`infrastructure/docker/.env.example:70, 78, 86`。
- **触发与影响**：`resolveEmbyWebhookToken` 只判断非空，没有占位值或长度校验（`INTERNAL_API_SECRET` 有）。分片报告称模板里该项是未注释的非空占位值，照抄后任何人可伪造入库事件，改写追剧日历、求片入库和缺集核销状态。
- **证据边界**：代码一半已复核；模板内容未复核。
- **建议与验收**：模板相关项改为空值或注释；口令解析比照 `INTERNAL_API_SECRET` 增加占位拒绝和最小长度。
- **核实结论（2026-12-12）**：维护者确认模板中 `EMBY_WEBHOOK_TOKEN` 为空或已注释，不存在可照抄的示例口令；分片报告“模板带非空占位值”的说法有误。口令为空时接口返回 503 拒绝请求，默认状态安全。剩余风险仅为部署者自行设置弱口令，由 P1 降为 P3。按确认口径不改代码：增加长度下限会让口令较短的既有部署在升级后入库通知全部被拒。

### P2 详情

#### 安全与暴露面

- **AUD-023 注册接口无限流**
  - 位置：`API/app/routes.go:31`；`API/handlers/auth.go:368-390`；`API/db/db.go:402-406`。
  - 影响：限流只挂在登录和找回密码上，Turnstile 只接登录。默认开放注册且不验证邮箱时可批量开号并领试用。
  - 建议：注册加与登录同款的按 IP 限流并复用 Turnstile；默认注册模式是否改为邀请制另行确认。
  - 修复记录（2026-12-12）：按确认口径只加限流。同一 IP 每小时最多成功注册 3 次，超限返回 429 + `Retry-After`；失败的注册不计数。复用登录限流器并支持自定义窗口，计数在进程内存，重启清零，换 IP 可绕过。未接入 Turnstile，未改默认注册模式。
- **AUD-024 Internal API 对公网可达**
  - 位置：`services/web/nginx.conf:42-49`；`API/app/routes.go:179-231`；`API/services/telegram/service.go:419-444`。
  - 影响：`/api/` 整体转发，`/api/v1/internal/` 只靠共享密钥；其中 Telegram 重置密码不排除管理员，与 `API/handlers/internal_admin.go:427-431` 不一致。
  - 建议：Nginx 对该前缀返回 404；`ResetPassword` 拒绝管理员。
  - 修复记录（2026-12-12）：`services/web/nginx.conf` 对 `/api/v1/internal/` 返回 404，Bot 经容器内网直连 `ember-api` 不受影响；部署文档同步说明异机 Bot 不能再经 `ember-web` 访问 Internal API。按确认口径不改 `/internal/telegram/reset-password`：它是用户经 Bot `/resetpw` 重置本人密码的自助接口，管理员重置自己的密码属预期行为，与“禁止经 Bot 重置其他管理员”的接口语义不同。本机无 nginx，配置语法未在本地检查，由 CI 的 `nginx -t` 步骤覆盖；未部署验证。
- **AUD-025 Telegram 绑定码强度不足**
  - 位置：`API/services/telegram/service.go:71-80, 222-251, 510-517`。
  - 影响：6 位数字、只按码全局查找、失败不计数不作废，命中即绑定到码主账号。Bot 侧是否对 `/bind` 限速未证实。
  - 建议：按 `telegramId` 做失败计数和冷却，或加长为 8 位以上字母数字。
  - 修复记录（2026-12-12）：按确认口径只加试错限制。`VerifyBind` 按 `telegramId` 计数，15 分钟内失败 5 次后返回 429 + `Retry-After`，系统故障不计数，绑定成功清零；Bot 原样回显 API 的错误文案，未改。已核对 Bot 的 `/bind` 与 `/start bind_<code>` 两个入口均无限速。计数在进程内存，重启清零；持有多个 Telegram 账号仍可分摊试错，绑定码长度未改。
- **AUD-026 Bot 暴露面过宽**
  - 位置：`infrastructure/docker/docker-compose.yml:206-207`；`BOT/server.py:272, 495, 533, 779`。
  - 影响：端口映射为 `8000:8000`（已复核），`/notify/*` 与 `/internal/*` 明文暴露；FastAPI 文档端点未关闭、`/health` 回显错误原文（未复核）。
  - 建议：改为回环绑定；关闭文档端点；`/health` 只回固定错误码。
  - 修复记录（2026-12-12）：按确认口径只改 Compose，Bot 端口映射改为 `127.0.0.1:8000:8000`；API 与内置 nginx 均经容器网络访问 Bot，不受影响。FastAPI 文档端点与 `/health` 错误回显未改，端口回环绑定后外部不可达。Compose 文件只做了 YAML 解析检查，未部署验证。
- **AUD-027 兑换码校验接口返回完整模型**
  - 位置：`API/app/routes.go:36, 254, 297`；`API/handlers/redemption_code.go:136-152`；`API/models/redemption_code.go:11-23`。
  - 影响：匿名访问者可读到管理员备注、剩余次数和内部 ID。
  - 建议：改返回最小 DTO，前端类型同步收窄。
  - 修复记录（2026-12-12）：注册与续期两个校验接口（含 `/user/redeem/:code/validate` 别名）改为只返回 `validityType`、`defaultDays`、`registrationPlanGroupName`；Web 的返回类型同步收窄为 `RedemptionCodeValidation`。
- **AUD-028 用户订单列表带出管理侧字段**
  - 位置：`API/handlers/payment.go:78-97`；`API/services/payment/service.go:122-126, 1548-1550`；`API/models/payment.go:22-43`。
  - 影响：普通用户能读到处理人 ID、人工处理备注和 Stripe 会话标识。
  - 建议：用户侧列表单独出 DTO。
  - 修复记录（2026-12-12）：用户订单列表清除 `manualReviewReason`、`resolutionNote`、`resolvedBy`、`stripeSessionId`、`stripePaymentIntentId`、`checkoutUrl`；管理端列表不变。未新增 DTO，`stripeSessionId` 以空字符串返回。
- **AUD-029 MoviePilot 原始错误对普通用户可见**
  - 位置：`API/services/subscription/service.go:891, 979`；`WEB/views/console/SubscriptionsView.vue:775-778`。
  - 影响：上游错误原文入库并在用户侧 tooltip 展示。
  - 建议：后端对非管理员不返回 `mpError`。
  - 修复记录（2026-12-12）：按确认口径，用户侧订阅查询（分页列表、`/user/subscriptions` 别名、Bot 自助列表）把 `mpError` 替换为固定文案“下发异常，请联系管理员”，保留页面上的异常标记；管理员列表仍返回原文。前端未改。
- **AUD-030 临时管理员口令写日志**
  - 位置：`API/db/db.go:372-379`。
  - 影响：口令留在日志卷和容器日志里，改密前可被日志读者使用。
  - 建议：只输出一次且不落文件，或写入一次性受限文件。
- **AUD-031 签名与加密密钥不拒绝占位值**
  - 位置：`API/common/jwt.go:26-36`；`API/security/secretbox/secretbox.go:28-34`；`Makefile:26`。
  - 影响：直跑路径下可能以模板公开值签发 JWT 和加密配置。Compose 路径强制显式提供，不受影响。
  - 建议：比照 `INTERNAL_API_SECRET` 增加占位拒绝，模板值留空。
  - 复核（2026-12-13）：代码侧成立：`InitJWT` 只校验非空与长度，`secretbox.New` 只校验非空，而 `INTERNAL_API_SECRET` 已有占位值拒绝。模板文件中的占位值未能读取，未证实。
- **AUD-032 公开文档含私有信息**
  - 位置：`docs/runbooks/entitlements-upgrade.md`、`docs/runbooks/gateway-packet-capture.md`、`docs/runbooks/p115-read-only-contract-check.md`、`docs/proposals/plan-inventory.md`、`docs/reference/emby-client-compatibility-matrix.md` 及 `docs/archive/plan/` 下 4 份；`infrastructure/docker/README.md:30-34`。
  - 影响：含服务器别名、部署流水、生产 Compose 路径等；部署入口 README 的链接是本机绝对路径，在仓库页面全部失效。
  - 建议：条目迁到私有运维记录，示例主机改占位名，链接改相对路径。是否清理 Git 历史单独决策。
  - 复核（2026-12-13）：`infrastructure/docker/README.md` 的本机绝对路径链接成立，另有十余份文档含本机绝对路径；各 runbook 中的私有实例信息仅抽查，未逐份核对。

#### 状态与数据一致性

- **AUD-033 `users.expires_at` 投影保留旧值**
  - 位置：`API/services/entitlement/store.go:156-173`；`API/services/user/admin.go:381-398, 417-422`；`API/services/system/expiry.go:128-136, 182, 191`。
  - 影响：无有效权益时只把 `resource_access_granted` 置 false，到期时间沿用旧值。后台展示失真；叠加 AUD-017 时过期任务的兜底条件捡不到该用户。
  - 建议：先定投影口径；兜底条件改为不依赖 `expires_at`。
- **AUD-034 多权益换组后重算永久失败**
  - 位置：`API/services/entitlement/transfer.go:47-96`；`API/services/entitlement/store.go:195-199, 216-220`；`API/services/system/expiry.go:117-122`。
  - 影响：持有两条以上权益的用户被换到未配置等级的分组后，每轮过期检查都报错并跳过，到期不会被禁用。
  - 建议：换组后仍持有多条权益时要求目标分组已有等级。
  - 修复记录（2026-12-13）：换组写入前对换组后的权益集合做与重算相同的校验，持有多条权益且存在无等级分组时返回 400 并整体回滚；单条权益不受影响。存量已处于该状态的用户不自动修复，补齐等级后下一轮过期检查恢复。新增集成测试。
- **AUD-035 删除用户不收口待支付订单**
  - 位置：`API/services/user/admin.go:584-610`；`API/services/payment/service.go:204-206, 506-508, 1294-1299`。
  - 影响：用户之后在旧会话上付款，钱已收但履约失败，订单不进人工处理。
  - 建议：删除前调用已有的 `ExpirePendingPaymentsForUser` 与 `ExpireStripeCheckoutSessions`。
  - 修复记录（2026-12-12）：删除用户时在撤销 115 账号之后、删除 Emby 账号之前收口待支付订单：本地置为过期（失败则中止删除），再尽力失效对应 Stripe 会话（失败只记日志）。新增单元与集成测试。按确认口径未处理的残留：Stripe 会话失效失败，或付款通知在用户删除后才到达时，履约仍因用户不存在而失败且不进人工处理；兜底需同时让人工处理支持用户已删除的订单，另议。未对真实 Stripe 验证。
- **AUD-036 入群先禁言后建单**
  - 位置：`BOT/handlers/group_moderation_handler.py:331-350, 373-382`。
  - 影响：建单失败时成员被禁言且无验证单；提示发送失败时成员不知情，到期被处置。
  - 建议：建单失败时恢复权限，或先建单再禁言。
  - 修复记录（2026-12-13）：保持先禁言后建单；建单失败或验证提示发送失败时恢复成员发言权限并记告警日志，后者同时把验证单结束为无操作人的 `manual_passed`。按确认口径，API 不可用期间入群的成员不经验证即可发言。新增 Bot 测试。未对真实 Telegram 验证。
- **AUD-037 网页验证先写终态再回调**
  - 位置：`API/services/telegram/group_moderation.go:373-399`；`API/integrations/notifier/notifier.go:177`。
  - 影响：回调失败后状态已是 `passed`，用户仍被禁言且重试只得到“已处理”。
  - 建议：回调失败时条件回退为 `pending`，或增加待同步状态由定时任务重投。
  - 复核订正（2026-12-13）：原“无法恢复”不准确。群内提示上的“管理员放行”按钮不看验证单状态，仍可解禁；问题在于必须有管理员介入，否则成员一直被禁言。
  - 修复记录（2026-12-13）：回调 Bot 解禁失败时把记录从 `passed` 条件退回 `pending`，截止时间不变，错误提示改为可重试。按确认口径未处理的残留：用户未在截止前重试成功（含 Bot 已解禁但响应超时）时按超时处置；未做持久待同步标记与定时重投。新增单元测试。未对真实 Telegram 验证。
- **AUD-038 Stripe 履约缺少二次核对**
  - 位置：`API/services/payment/service.go:154-169, 1125-1144, 1267`。
  - 影响：不比对实收金额、币种，不校验 `livemode`；退款或拒付后权益不回收、后台无标记。
  - 建议：金额或币种不符转人工处理；退款与拒付事件至少落为待人工处理。
- **AUD-039 预警失败不重发**
  - 位置：`API/services/telegram/reminder_worker.go:185-194, 310-319, 461-473`。
  - 影响：发送失败也写去重记录，查询不看状态。保号预警整个提前期共用一个 key，一次失败即全程无提醒。
  - 建议：去重只统计已发送，失败行可覆盖。
  - 修复记录（2026-12-13）：去重查询只认 `sent`；同键再次写入时覆盖 `status`、`error_code`、`sent_at`。按确认口径，所有失败（含用户拉黑 Bot）下一轮都重试；表内只保留最后一次结果。未处理的残留：到期预警的去重键含剩余天数，任务每天一轮时当天失败次日不会补发该档位。新增集成测试，更新原“重复执行全部跳过”的单元断言。未对真实 Telegram 验证。
- **AUD-040 验证码日限额被重置**
  - 位置：`API/services/email/verification.go:146-164, 270, 278-281`；`API/app/cron.go:135-141`。
  - 影响：限额按表内行数统计，而每日清理按过期时间删除、校验成功也删行。
  - 建议：清理条件改为创建时间早于 24 小时；消费改为标记已用（需 migration）。
  - 修复记录（2026-12-13）：清理任务只删除已过期且创建超过 24 小时的行，限额保持滚动 24 小时统计，不再于 03:00 重置。按确认口径不改为自然日统计（零点会出现同样的翻倍），校验成功仍删行，不新增“已使用”字段；校验成功的发送不计入限额这一点保留。新增集成测试。
  - 复核（2026-12-13）：成立。实际表现为限额在每日 03:00 清理后重置，且校验成功的验证码不计入次数。
- **AUD-041 通知失败即丢失**
  - 位置：`API/integrations/notifier/notifier.go:177, 234-282`；`BOT/handlers/telegram_handler.py:500-591, 763-793`。
  - 影响：Bot 重启窗口内的支付、注册、禁用、订阅结果通知永久丢失；5 秒超时可能丢弃已发送成功的投递回执。超时是否真会发生未实测。
  - 建议：带回执的端点单独设超时；关键通知落库补发；Bot 如实返回发送结果。
- **AUD-042 Emby 建号留下孤儿账号**
  - 位置：`API/integrations/emby/emby.go:290-343`；`API/services/auth/register_persist.go:68-85`。
  - 影响：设密码失败且回滚删除也失败时，错误被吞，留下无密码账号并占用用户名。
  - 建议：回滚失败返回可识别错误并入补偿队列；建号后先写禁用策略再设密码。
  - 修复记录（2026-12-13）：回滚删除失败时客户端返回带账号 ID 的 `OrphanedUserError`，注册与后台建号复用各自已有的清理函数（再次删除，仍失败则入 Emby 删除补偿队列）。`POST /Users/New` 与 `DELETE /Users/{Id}` 的合同已补入参考文档。按确认口径不调整“先禁用再设密码”的顺序。入队这一步沿用原有清理函数，单元测试只断言到清理函数被以正确账号 ID 调用。未对真实 Emby 验证。
  - 后续（2026-12-13）：补偿任务越过重试上限的那一次通知管理员 Chat（约入队后 55 小时，每条任务一次），消息含动作、Emby 账号 ID、用户名、已重试次数与入队时间，不含原始错误；入队时把用户名写入任务 `payload`。订正：队列当前只有注册 / 后台建号清理在入队，`payment_unban` 与 `redemption_unban` 两种来源已无调用方，支付与兑换的 Emby 同步走 Policy 同步任务。Policy 同步任务失败后的通知逻辑未核对。通知为 fire-and-forget，Bot 不可用时丢失，属 AUD-041 范围。已提交 `07f8117b`，已推送。
  - 复核（2026-12-13）：成立。回滚删除的错误被 `_ =` 丢弃。孤儿账号无密码时能否直接登录取决于 Emby 合同，未证实；修复前须按硬约束第 7 条核对。
- **AUD-043 共享客户端无锁改写配置**
  - 位置：`API/integrations/emby/emby.go:63-87`；`API/integrations/moviepilot/client.go:40-56`。
  - 影响：进程级单例每次调用都写 `baseURL` 与 `apiKey`，并发下是数据竞争，切换配置瞬间可能新旧混搭。未跑 `-race`。
  - 建议：每次调用取局部快照，或加读写锁。
- **AUD-044 快捷解封顺序颠倒**
  - 位置：`BOT/handlers/group_moderation_handler.py:692-708`。
  - 影响：先标记已解封再调 Telegram，后者失败时两边不一致且按钮无法重试。
  - 建议：先调 Telegram，成功后回写，与 `/unban` 命令一致。
  - 复核订正（2026-12-13）：原“按钮无法重试”不准确。失败时消息不改写，再次点击会按记录 ID 取回目标并重试 Telegram 解封。实际影响是失败后名单显示已解封而成员仍被封，且后台一键解封因记录非生效中而不可用。
  - 修复记录（2026-12-13）：新增只读内部接口 `POST /internal/telegram/group-bans/lookup`，快捷解封改为先查询、再调 Telegram、成功后回写。回写失败只记日志。新增 Go 服务测试与 Bot 测试；路由与处理函数为薄转发，未单独测试。未对真实 Telegram 验证。

#### 前端

- **AUD-045 登出失败不跳转**
  - 位置：`WEB/components/console/TopBar.vue:94-99`；`WEB/store/auth.ts:250-256`。
  - 影响：登出请求失败时 store 已清空但页面停在控制台。
  - 建议：`handleLogout` 用 `finally` 跳转，并补失败用例。
  - 修复记录（2026-12-13）：登出请求失败时仍清理本地数据并跳转登录页；“已登出”只在请求成功时提示。新增组件测试。
- **AUD-046 Mini App 防串号冷启动失效**
  - 位置：`WEB/store/auth.ts:198-212`；`WEB/router/index.ts:322-336`。
  - 影响：比对依赖内存里的 profile，冷启动为空，首屏沿用旧 token 展示上一个账号的数据。多账号客户端是否共享存储未证实。
  - 建议：登录时把 tgId 与 token 一起持久化，或守卫先取 profile 再比对。
- **AUD-047 购买按钮卡在“跳转中”**
  - 位置：`WEB/views/console/RenewalCenterView.vue:142-161`；`WEB/utils/telegram-webapp.ts:212-219`。
  - 影响：Mini App 内页面不卸载，从支付页回来后所有购买按钮禁用。
  - 建议：Mini App 分支调用后立即复位；浏览器分支监听 `pageshow`。
  - 修复记录（2026-12-13）：`openExternalLink` 返回当前页面是否跳转离开，Mini App 内打开支付页后立即复位按钮；浏览器从后退缓存恢复（`pageshow` 且 `persisted`）时复位。按确认口径，Mini App 内可再次点击购买。新增组件测试。未在真实 Telegram 客户端验证。
- **AUD-048 管理员操作无防重复提交**
  - 位置：`WEB/views/admin/UsersView.vue:462-470, 489-509`；`WEB/views/console/AccountCenterView.vue:491-510`。
  - 影响：切换状态连点会翻回原值；重置密码先展示随机密码再发请求，失败时拿到的是没生效的密码。
  - 建议：加行级进行中标志；请求成功后再展示密码。
  - 修复记录（2026-12-13）：随机密码改为重置请求成功后展示；账号状态切换按用户加进行中保护；修改密码按钮请求中禁用。复核订正：状态切换入口在行操作下拉菜单内，需重新展开菜单才能再次触发。“禁用 Emby 访问”带确认弹窗且请求携带目标状态，未改。新增组件测试。
- **AUD-049 列表被套餐组请求阻塞**
  - 位置：`WEB/views/admin/UsersView.vue:801-804`；`WEB/views/admin/PlansView.vue:253-256`。
  - 影响：套餐组接口失败时整个列表为空且无重试入口。
  - 建议：改为并行并降级为空数组。
- **AUD-050 分页列表无过期响应保护**
  - 位置：`WEB/views/admin/` 下 `UsersView.vue:144`、`PaymentsView.vue:81`、`PlansView.vue:95`、`PlanGroupsView.vue:191`、`RedemptionCodesView.vue:93`、`RedemptionHistoryView.vue:24`。
  - 影响：慢请求后返回时表格与当前筛选错位，管理员可能对错位数据做禁用或删除。
  - 建议：沿用项目已有的请求序号模式。
  - 修复记录（2026-12-13）：用户、订单、套餐、兑换码、兑换记录五个列表按已有的请求序号写法丢弃过期响应，加载态只由最新请求关闭。复核订正：`PlanGroupsView.vue` 一次拉全量且无分页筛选，不存在结果与筛选错位，未改。前四个页面各新增一个组件测试；兑换记录页无测试文件，只改实现。

#### Bot

- **AUD-051 `/mysubs` 类型判断大小写不匹配**
  - 位置：`BOT/formatters/message_formatter.py:833-834`；`API/models/subscription.go:23-24`；`services/bot/tests/test_self_service_handler.py:82-83`。
  - 影响：电视剧显示为“电影”，季信息丢失；测试夹具用了 API 不会返回的小写值。
  - 建议：比较前统一大小写，夹具改为真实合同值。
  - 修复记录（2026-12-13）：类型值转大写后与 `TV` 比较；测试夹具改为 `MOVIE` / `TV` 并断言类型与季标注。
- **AUD-052 没有全局 error handler**
  - 位置：`BOT/server.py:198-246`；`BOT/handlers/telegram_handler.py:1442-1508`；`BOT/handlers/admin_ops_handler.py:238, 249, 385`。
  - 影响：编辑抛错后回调不应答，按钮一直转圈；命令异常时静默。
  - 建议：注册全局 error handler 兜底应答；应答文本截断到 200 字符。
  - 修复记录（2026-12-13）：注册全局错误处理函数，按钮回调弹固定提示，私聊回复固定文案，群内只记日志；日志含更新类型、用户 ID、异常类型与堆栈。按确认口径未逐处截断现有按钮提示文本，超长导致的应答失败由全局函数兜底。新增 Bot 测试。未对真实 Telegram 验证。
- **AUD-053 update 串行处理**
  - 位置：`BOT/server.py:198`；`BOT/clients/api_client.py:18, 94-144`。
  - 影响：一次慢请求会让其他用户的 update 排队数十秒。
  - 建议：开启并发处理，或缩短交互路径的超时与重试。
  - 修复记录（2026-12-13）：构建应用时开启并发处理，上限固定 8。依据 python-telegram-bot 22.8 文档：未设置时逐条处理；`ConversationHandler` 依赖串行，项目未使用。webhook 模式原本即按 HTTP 请求并发处理。按确认口径接受同一用户连续操作可能交错。单元测试只断言配置值，并在真实库下核对了构建入口；不同用户互不阻塞的实际效果未验证。
  - 复核（2026-12-13）：静态成立：`Application.builder()` 未开启并发处理。排队时长未实测。
- **AUD-054 webhook 注册失败后放弃**
  - 位置：`BOT/server.py:249-292, 525-534`；`services/bot/Dockerfile:45-46`。
  - 影响：约 62 秒后不再重试，`/health` 以 200 返回 `degraded`（已复核），容器仍显示健康。
  - 建议：封顶退避持续重试，或 degraded 时返回 503。
- **AUD-055 Telegram 限流与超时未处理**
  - 位置：`BOT/handlers/telegram_handler.py:517-531, 605-617, 774-782, 869-909`；`BOT/handlers/admin_ops_handler.py:416, 439`。
  - 影响：被限流或超时的通知直接丢失；发图失败降级发文本可能造成重复审批消息。
  - 建议：对 `RetryAfter` 等待后重试一次，通知入口返回结构化失败。
  - 处置（2026-12-13）：并入 AUD-041 一起设计。Bot 端单独重试会受 API 侧 5 秒超时限制，且库自带限流器需新增依赖。

#### 硬约束、文档与部署

- **AUD-056 列表返回裸数组**
  - 位置：`API/app/routes.go:310`；`API/handlers/subscription.go:208-224`。
  - 影响：违反“列表必须用 `data`”。Web 与 Bot 均无调用方，外部调用方未核对。
  - 建议：指向分页实现或删除别名，两者都改变对外行为。
- **AUD-057 Bot 时区回退 `TZ`**
  - 位置：`BOT/formatters/message_formatter.py:17, 209, 244, 308-316, 343, 395-396, 503`；`services/bot/Dockerfile:32`。
  - 影响：`CRON_TIMEZONE` 不是镜像写死的时区时，Bot 消息时间与 Web 不一致；非法时区值会让通知 500。
  - 建议：API 在这些载荷补 `businessTimezone`，Bot 去掉 `TZ` 回退并补测试。
  - 复核（2026-12-13）：成立。Compose 未向 Bot 传入时区变量，Bot 使用镜像内的 `TZ`；格式化函数中有 5 处调用未带 `businessTimezone`。
- **AUD-058 部署文档与实现不符**
  - 位置：`AGENTS.md`、`docs/runbooks/deployment-environment.md:146, 216`、`infrastructure/database/README.md:7-20, 96`；`infrastructure/docker/.env.example:62, 92-105`。
  - 影响：文档称线上以 `AUTO_MIGRATE=false` 运行，但 `services/api` 非测试代码不读取该变量（已复核）；迁移入口清单缺 6 个文件、Cron 段在 Compose 下无效、默认管理员触发条件与注释不符（未复核）。
  - 建议：先确认迁移的实际口径，再统一文档。
- **AUD-059 备份命令硬编码数据库用户**
  - 位置：`Makefile:154-155, 160-161`；`docs/runbooks/deployment-troubleshooting.md:34, 298, 304`。
  - 影响：按模板部署后角色不存在，备份失败但仍留下空文件。运行表现未证实。
  - 建议：从 compose 环境读取用户与库名，失败时删除空文件。

### P3 与可优化项

未单独编号，修复时再升格。

**API**

- [ ] Emby 认证失败时不区分“密码错误”与“不可达”，都回退本地旧 hash（`API/services/auth/login.go:95-110`）。
- [ ] 换邮箱不要求当前密码，JWT 7 天不可主动吊销（`API/services/user/profile.go:35-70`）。
- [ ] 配置中心对只读信任根也回显末 4 位（`API/config/config.go:866-890`）。
- [ ] 登录防爆破只按 IP、只在进程内，可按耗时枚举用户名（`API/handlers/auth_failure_limiter.go:16-22`）。
- [ ] 没有请求体大小限制和读超时（`API/app/http_server.go:23-29`）；多处上游响应 `io.ReadAll` 无上限。
- [ ] 网关 debug 日志漏脱敏两个 token 载体（`API/playbackgateway/request_debug_log.go:19-26`）。
- [ ] 网关身份只在请求入口校验；匿名可达面无限流（`API/playbackgateway/gateway.go:245-304, 388-398`）。
- [ ] Emby webhook 口令放在 query，请求体无上限（`API/handlers/tv_calendar.go:246-253`）。
- [ ] Emby 错误带未截断的上游响应体（`API/integrations/emby/emby.go:191, 321, 372, 474` 等）。
- [ ] 本地订单过期与 Stripe 会话不同步，列表 GET 内同步调 Stripe（`API/services/payment/cron.go:17-21`）。
- [ ] `ToggleUserStatus` 读后写无锁（`API/services/user/admin.go:545-567`）。
- [ ] 审批后 MoviePilot 下发无持久标记，中断后无法重派（`API/services/subscription/service.go:859-861, 953-960`）。
- [ ] 记录不存在映射成 500（`API/handlers/entitlements.go:82-88`）；未知 session 的成功支付事件返回 500（`API/services/payment/service.go:1282-1287`）。
- [ ] 已付款但履约持续失败的订单没有人工处理标记（`API/services/payment/service.go:1333-1356`）。
- [ ] 预警剩余天数按小时除 24 计算，夏令时时区会漏档（`API/services/telegram/reminder_worker.go:504-510`）。
- [ ] 若干处自行使用 UTC；时区无效时静默回退 UTC（`API/services/user/admin.go:173-178`、`API/app/cron.go:102-106`）。
- [ ] 补偿队列超限后永不终止；解禁补偿入口无调用方（`API/services/account/emby_compensation.go`）。
- [ ] 排行榜未按合同做响应上限，保留了合同禁止的 `columns` 回退（`API/services/playback/ranking.go:186, 941`）。
- [ ] 用户搜索关键字拼进插件 SQL，仅靠转义（`API/services/playback/history.go:432-438`）。
- [ ] 登录 / 注册响应的 `user` 是原始模型；两处 502 响应外形不规范（`API/handlers/telegram_moderation.go:199`、`API/handlers/device.go:115-120`）。
- [ ] Gin 运行模式未设置，生产默认 debug。
- [ ] 可优化：`pageSize` 无上限（`API/services/user/admin.go:36-38` 等）；发验证码时在事务与锁内发 SMTP（`API/services/email/verification.go:129-208`）；`SetEntitlementRanks` 全量锁用户并串行同步（`API/services/payment/entitlements.go:29-85`）；`users.expires_at` 无索引；Policy 同步每人多读一次；TMDB 剧集详情 4 套缓存键。

**Web**

- [ ] 锁释放后迟到的 401 二次清场并覆盖 redirect（`WEB/api/request.ts:38-50`）。
- [ ] `console.error(err)` 打印完整请求错误，含 Bearer token（`WEB/views/admin/SessionsView.vue:168`、`WEB/views/console/RankingsView.vue`）。
- [ ] 外链 href 无协议白名单（`WEB/components/console/HelpWidget.vue:127, 166`）。
- [ ] Turnstile 卸载时只 reset 不 remove（`WEB/components/TurnstileWidget.vue:150-152`）。
- [ ] 新建用户到期时间按浏览器时区解释（`WEB/views/admin/UsersView.vue:314-315`）。
- [ ] 搜索、筛选、翻页的请求没有 catch。
- [ ] `types/api.ts` 与真实返回有 9 处类型漂移（缺集、订阅、排行榜、登录、支付等）。
- [ ] 可优化：`index.html` 无 `no-cache` 且无 chunk 加载失败兜底（`services/web/nginx.conf:31-39`）；跨源 iframe 被禁，Telegram Web 版承载方式未证实；计费中心同步打包 5 个子页；favicon 过大；会话轮询后台不暂停；多处重复实现的格式化函数。
- [ ] 测试缺口：`RenewalCenterView` 零测试；Mini App 登录链路、`main.ts` 的 401 装配无用例。

**Bot**

- [ ] 非 ASCII 鉴权头导致 500（`BOT/server.py:427-431, 551-552`）。
- [ ] 后台任务不保留引用；交互态只存在内存，重启后静默失效。
- [ ] 管理员写回调无在途去重（`BOT/handlers/admin_ops_handler.py:248-257, 383-392`）。
- [ ] TMDB 字段未转义进 HTML（`BOT/formatters/message_formatter.py:628-643, 667-692`）。
- [ ] 保护名单查询失败时放行；两个群管回调不校验目标群；踢出半成功会变成永久封禁（`BOT/handlers/group_moderation_handler.py`）。
- [ ] `/resetpw` 明文密码留在聊天记录（`BOT/handlers/telegram_handler.py:1611-1640`）。
- [ ] 关键词正则同步跑在事件循环上；`/gencode` 分组 key 直接拼进 callback_data。
- [ ] 可优化：运行期配置每 30 秒 11 个独立请求；审批人每条文本都触发一次查询；`/search` 多一次账号查询。
- [ ] 测试缺口：入群验证处置、群管回调、polling 锁、`/bind`、`/redeem`、`/resetpw` 无用例；`tests/conftest.py` 用 `setdefault`，本地真实配置可能渗入测试。

**部署、数据库与 CI**

- [ ] `20261004_01` 存量 `days<=0` 时无提示失败（`infrastructure/database/20261004_01_plan_group_entitlements.sql:27-28`）。
- [ ] 重复与冗余索引；`idx_users_email` 对空串唯一；模型索引名与 SQL 不一致。
- [ ] `services/api/test_api.sh` 是过期脚本；Agent 定义引用已不存在的 `initdb` 目录。
- [ ] Web 镜像以 root 运行；Bot 镜像带入测试文件与轮转日志；基础镜像只钉 tag；所有服务无降权与资源限制；Web 以 80 端口明文发布。
- [ ] `test.yml` 未声明 `permissions`；action 只钉主版本标签；`pre_release` 推送无测试门禁。
- [ ] Bot 依赖无锁文件；Python 补丁版本三处不一致。
- [ ] 清理候选：十余个后端路由和前端封装无调用方（`/user/*` 兼容别名、`/admin/subscriptions` 等），删除前需确认外部调用方。

### 未证实与待确认

1. 依赖是否存在已知漏洞：未运行 `govulncheck`、`npm audit`、`pip-audit`。Git 历史中是否提交过密钥：只检查了当前树。
2. Emby 合同未覆盖的接口：`DELETE /emby/Devices/{id}`（404 被当成功，强制下线可能假成功）、`DELETE /Users/{id}`、`GET /Items/Counts`、`GET /Devices` 等，以及 Webhooks 插件的事件名与载荷。按硬约束第 7 条应先补合同。
3. 管理员修改到期时间会重置观看保号起算点（`API/services/user/admin.go:381`）；保号失效的限时权益再次购买时在原剩余时间上叠加。是否预期未见文档说明。
4. Stripe 默认会话有效期、幂等键在参数变化后的行为，依赖上游，未验证。
5. Telegram 行为相关：webhook 重复投递、客户端能否伪造 `callback_data`、论坛话题里 `/ban` 的目标、受限成员退群后的状态。
6. 多实例重复执行定时任务：只有主动预警用了 advisory lock，部署文档是否声明单实例未核对。

### 验证记录与限制

- Web：`npm run test`，72 个文件通过、1 个跳过，552 个用例通过。未跑构建。
- API：`go vet ./...` 无输出；`go test ./...` 全部通过，未出现漏 mock。本机已设置 `EMBER_INTEGRATION_DATABASE_URL`，`API/app/integration_*_test.go` 在专用 PostgreSQL 上实际执行；状态流转分片报告中“数据库级测试被跳过”的说法有误，已更正。未跑 `-race`。
- Bot：`python -m py_compile main.py` 通过；全量 pytest 150 个通过（由外部集成分片执行）。
- 结论全部来自代码路径阅读与上述离线测试，没有运行期复现、真实数据库、真实第三方或真实客户端验证。

### 覆盖与续扫清单

- [x] API 路由鉴权、认证会话、IDOR、SQL 注入、Stripe 验签与去重：未发现问题。
- [x] 权益发放主链路（行锁、幂等键、条件扣减）：重复与并发回调沿代码走通。
- [x] 前端调用的 170 余个接口与后端路由、方法、路径一致；Bot Internal API 双向对齐。
- [x] 42 张表的模型与 migration 列对比无缺失，模型字段均显式 `column:`。
- [ ] 播放网关：只有一次再分包的子审计，授权头解析、播放 proof、租约并发未审。
- [ ] `integrations/p115/`、`services/directplay`、`p115*`、`embytoken` 未覆盖。
- [ ] 追剧日历、缺集的同步主体；登录、密码重置、Emby 绑定的服务内部逻辑。
- [ ] 前端十余个大视图未逐行阅读（`MediaGapsView`、`PlanGroupsView`、`TelegramModerationView` 等）。
- [ ] Bot 的搜索、绑定、自助与管理员命令的交互细节。

---

以下为第二轮复审原文。

## 2026-09-17 修复收口补记

AUD-011–015 已在 `fix/open-issue-followup` 按 issue 完成本地修复与签名提交，详见 [修复归档](docs/archive/plan/media-subscription/open-issue-followup.md)。API 非集成、相关包 race、vet/build 与 Web 测试/构建通过；真实 PostgreSQL、第三方服务、生产容量和浏览器验收未执行，远端 issue 尚未关闭。以下复审正文与证据保留原审计基线，不能把其中的旧代码描述当作当前实现。

## 审计检查点：第二轮复审

- 日期：2026-09-17。
- 仓库：`konghanghang/ember`；固定基线：`master@930b1cc9b653a1ae62c1fdc4dd0bc6dce8804c1f`。
- 上轮基线：`bb1cbc6ae955221ab9b99531721ecb3c7fc331d9`。
- 修复入口：[PR #20](https://github.com/konghanghang/ember/pull/20) 已合并；#8、#10–#19 已关闭。
- [上轮完整审计报告](https://github.com/konghanghang/ember/blob/5db0ef797e4b6b2e1571339e450840fc107ed297/CODE_AUDIT.md) 仍保留在 [PR #9](https://github.com/konghanghang/ember/pull/9) 的审计分支中，本轮核对时尚未合并到 master。
- 本轮审计文档通过独立分支 `docs/code-audit-round-2` 提交，合并目标为 master；不自动合并。
- 本轮只审查与验证，没有修改业务代码、启动服务、访问共享数据库或调用真实第三方业务接口；已按用户授权登记 AUD-011–015 对应的新 Issue，未重新打开旧 Issue。
- 复核范围：上轮 10 项修复及相关代码增量，继续检查付款创建、订阅生命周期、媒体缺集、排行榜和日历。不是全仓穷尽审计或生产环境验收。

## 结论

上轮 10 项问题的原触发路径均已在代码中修正，本轮未发现足够证据重开这些 Issue。Bot 修复进行了离线测试；Go/Web 的本轮判断以代码、已有测试审阅及独立查询的 CI 状态为依据，不冒充本地完整测试。

继续扫描发现 **2 项 P1、3 项 P2**，均为本轮新发现的既有问题，没有证据表明是 PR #20 引入。付款快照一致性和历史排行榜边界应优先处理。没有在本轮范围内确认 P0。

| 编号 | 等级 | 问题 | 证据 | 状态 |
|---|---|---|---|---|
| AUD-011 / P1-1 | P1 | Checkout 重试混用当前套餐收费与旧订单权益 | 静态调用链和跨请求状态推演 | [#21](https://github.com/konghanghang/ember/issues/21)，本地已修复，待推送 |
| AUD-012 / P1-2 | P1 | 历史查询排除完整日榜、周榜快照 | 原 SQL 条件离线反例 | [#22](https://github.com/konghanghang/ember/issues/22)，本地已修复，待推送 |
| AUD-013 / P2-1 | P2 | 白名单剧榜先截单集再聚合，漏掉高总时长剧集 | 提取窗口常量后的算法反例 | [#23](https://github.com/konghanghang/ember/issues/23)，本地已修复，待推送 |
| AUD-014 / P2-2 | P2 | 普通用户取消与审批并发，可删除已审核订阅 | 静态并发交错 | [#24](https://github.com/konghanghang/ember/issues/24)，本地已修复，待推送 |
| AUD-015 / P2-3 | P2 | 缺集搜索/下发的旧结果覆盖入库或忽略状态 | 静态并发交错 | [#25](https://github.com/konghanghang/ember/issues/25)，本地已修复，待推送 |

## 上轮问题逐项复核

“代码修复”表示原最小触发路径被消除，不等于所有部署方式、并发和外部失败场景都已实测。

| 上轮编号 / Issue | 复核判断 | 具体证据与验证限制 |
|---|---|---|
| AUD-001 / #10 | 代码已修复 | 成功付款只对 completed 跳过；expired/failed 可进入履约，分组不符保留 failed 事件供重投。新增 SQL mock 与 billing 集成用例；本轮未本地运行 Go。 |
| AUD-002 / #11 | 代码已修复 | 兑换、管理员续期和支付统一锁用户后读取并累加有效期。已有兑换与人工续期集成用例；两个不同兑换码、兑换与支付的独立并发用例仍建议补充。 |
| AUD-003 / #12 | 代码已修复 | 完整同步按用户取得 PostgreSQL advisory lock 后重读状态，覆盖 worker 取消与释放。已读 fake/SQL mock 回归；本轮未运行真实 advisory lock 双实例验证。 |
| AUD-004 / #13 | 代码已修复 | 暂时资料故障进入稳定恢复态，401 才清理身份；重试后仍执行角色与强制改密守卫。新增 memory-router/组件测试；本轮未本地运行 Web。 |
| AUD-005 / #14 | 原风险路径已有修复 | 同内容先本地排队；失败 try-lock 归还连接；有限池为任务 SQL 留出连接，未知锁结果丢弃连接。已读小池 fake driver 测试；真实 PostgreSQL 专项本轮未跑。 |
| AUD-006 / #15 | 原风险路径已有修复 | GET reservation 定时续租，返回前原子确认；丢失租约不返回成功候选；同会话串行且整个准备阶段限时。已读慢解析、失效租约、Stopped/HEAD 回归；本轮未本地运行 Go/Redis。 |
| AUD-007 / #16 | 代码修复，Bot 离线测试通过 | 明确空群 ID 清除缓存并回退管理员；字段缺失/失败保留最近缓存。 |
| AUD-008 / #17 | 代码修复，Bot 离线测试通过 | 改为 peek + 固定 pendingRequestId 的 complete，事务锁上下文和订阅；终态幂等回放，失败可重试。Go 事务测试本轮仅阅读。 |
| AUD-009 / #18 | 代码修复，Bot 离线测试通过 | 按可见文本预算裁剪、保留实体/闭合标签，审批结果预留终态空间，caption/text 分别限长。 |
| AUD-010 / #19 | 代码已修复 | 已绑定及未绑定 Emby 的管理员均走本地重置分支；普通用户保持同步语义。新增本地重置及会话签名测试；本轮未本地运行 Go。 |

已知 #8 的 Latest/Resume/Root 静态路由排除也已阅读对应修改和测试，本轮没有依据重新打开。

历史上已被错误记录为 processed 的支付事件不在 PR #20 的自动补偿范围。该限制在 PR 中已明确说明，属于另行对账工作，不重复报为原修复失败。API/Bot 滚动升级和 Policy 混合版本互斥也应遵循 PR #20 的部署说明。

## AUD-011 / P1-1：付款重试的价格与权益快照不一致

**定位**

- [services/api/internal/services/payment/service.go:700](https://github.com/konghanghang/ember/blob/930b1cc9b653a1ae62c1fdc4dd0bc6dce8804c1f/services/api/internal/services/payment/service.go#L700)：读取当前 Plan，拿到预留 Payment 后仍传当前 Plan 创建 Checkout。
- 同文件 840–850 行保存初始 Amount/Currency/Days；886–898 行复用旧 pending；912–921 行构造上游金额/币种/days；1323 行按 Payment.Days 履约。
- 同文件 288–300、341–355 行：改价/天数/币种不会使 pending 失效，只有改分组才执行失效处理。

**触发与影响**

1. 套餐为 10 美元/10 天，首次创建 Checkout 已写本地 pending，但上游请求尚未成功发出便失败，checkoutUrl 为空。
2. 管理员把同一套餐改为 100 美元/100 天。
3. 用户在 30 分钟内重试，复用旧 Payment ID 和 10 天快照，却以当前 Plan 请求收费 100 美元。
4. 成功付款后只发放 10 天，本地账单金额也仍为旧金额。反向改价同样可能以新低价获得旧高权益。

此序列只要求首次上游会话尚未建立，不依赖对 Stripe 默认有效期或幂等行为的猜测。没有执行真实付款或 Go 生命周期复现。

**建议与验收**

同一 Payment ID 的上游收费参数和本地履约必须来自同一不可变快照；若需要采用新价格，应创建新的订单身份。补“占位成功 → 上游创建前失败 → 改价/天数/币种 → 重试 → webhook”的测试，断言收费、本地账单和权益一致；继续验证重复回调只履约一次。

## AUD-012 / P1-2：完整周期排行榜在历史接口中查不到

**定位**

- [services/api/internal/services/playback/ranking.go:932](https://github.com/konghanghang/ember/blob/930b1cc9b653a1ae62c1fdc4dd0bc6dce8804c1f/services/api/internal/services/playback/ranking.go#L932)；旧批次分支同文件 952 行。
- 默认 dayRange/weekRange 在同文件 330–350 行，computeRanking 在 370–375 行。
- [services/api/internal/handlers/ranking.go:198](https://github.com/konghanghang/ember/blob/930b1cc9b653a1ae62c1fdc4dd0bc6dce8804c1f/services/api/internal/handlers/ranking.go#L198)：历史接口生成相同周期上界。

**触发与影响**

默认日榜记录的 period_end 为次日零点，周榜为下周一零点；历史请求 rangeEnd 也是这个时间。查询却要求 `period_end < rangeEnd`，恰好排除了完整周期快照。于是默认定时/手动生成的记录已保存，按日期查询却返回空榜；若有较早截点快照，也可能只能返回不完整记录。

**已执行反例**

从原 Go 文件提取完整 WHERE 条件，在内存 SQLite 插入日榜和周榜边界记录：

```text
daily:  stored=1, current returned=0, inclusive returned=1
weekly: stored=1, current returned=0, inclusive returned=1
```

这是原 SQL 条件验证，不是 PostgreSQL/GORM 或 HTTP 集成测试。

**建议与验收**

快照元数据选择允许 `period_end <= rangeEnd`，覆盖完整日/周、周期内截点及旧批次。播放明细本身仍保留 `DateCreated >= start AND DateCreated < end` 的半开区间，不要连带改错。

## AUD-013 / P2-1：白名单剧集榜的候选截断使排名错误

**定位**

[services/api/internal/services/playback/ranking.go:190](https://github.com/konghanghang/ember/blob/930b1cc9b653a1ae62c1fdc4dd0bc6dce8804c1f/services/api/internal/services/playback/ranking.go#L190)，203 行以“已聚合到 10 剧”为提前终止条件；225–244 行先按单个 Episode 聚合时长排序并 LIMIT；随后才汇总 Series。

**触发与影响**

开启媒体库白名单，单集候选多于首窗口 300，首窗口已经涵盖 10 部剧。若 A0…A9 各有 30 集、每集累计 100 秒，它们占据前 300 条，每剧 3000 秒；B 有 40 集、每集 99 秒，实际总时长 3960 秒，本应第一，却完全不在候选榜中。已入榜的剧也可能丢失被截掉的单集时长。

离线反例从源码读取窗口常量，得到 `window=300, reported top=3000, omitted B=3960`。这是算法反例，不是运行原 Go 函数或请求 Emby。

**建议与验收**

先完整聚合到 Series 再截前十，或采用能够证明结果正确的候选终止条件。“已有 10 部剧”不能证明剩余单集汇总后不会超过它们。补上述反例，以及已入榜剧的部分集落在窗口外的用例。

## AUD-014 / P2-2：取消请求可删除刚审核完成的订阅

**定位**

[services/api/internal/services/subscription/service.go:739](https://github.com/konghanghang/ember/blob/930b1cc9b653a1ae62c1fdc4dd0bc6dce8804c1f/services/api/internal/services/subscription/service.go#L739) 的 DeleteSubscription；批准逻辑 821–867 行；拒绝事务在 `services/api/internal/services/subscription/pending_reject.go`。

**触发与影响**

用户取消先读取 PENDING 并通过检查；另一请求随后批准并安排 MoviePilot 下发/通知；取消继续按主键 Delete，没有把 `user_id + status=PENDING` 放入删除条件，于是硬删除已批准记录。用户和管理员都可能收到成功，但异步任务继续执行，订阅记录已经无法承接错误或入库回写。并发拒绝也存在同类窗口。

这是静态可达交错，未运行数据库并发测试。管理员本来允许删除任意状态，不将该独立权限报为问题。

**建议与验收**

普通用户取消采用包含 id、user_id、PENDING 的原子条件删除，检查 RowsAffected；审批已完成时返回状态冲突。以屏障测试取消与批准/拒绝交错，确认记录、返回值及后续副作用一致。

## AUD-015 / P2-3：缺集工单旧结果覆盖最新终态

**定位**

[services/api/internal/services/mediagap/service.go:430](https://github.com/konghanghang/ember/blob/930b1cc9b653a1ae62c1fdc4dd0bc6dce8804c1f/services/api/internal/services/mediagap/service.go#L430)：SearchGap 读取后等待外部搜索，454–465 行仅按 id 回写状态；DispatchGap 的 510–515、534–545 行也无状态条件；Webhook 的 602–617 行只在内存快照检查 IGNORED。

**触发与影响**

搜索读取 MISSING → 等待响应 → Webhook 已置 INGESTED 或管理员已置 IGNORED → 搜索返回把旧快照写成 SEARCHED。已完成工单重新可下发，人工忽略失效。下发成功/失败回写及 Webhook 与忽略竞争也有相同模式。

证据为原代码的读写谓词和可达时序，未动态运行 Go 并发场景。此结论不需要推断 MoviePilot 的特殊协议。

**建议与验收**

状态更新加允许的来源状态/CAS 条件并检查 RowsAffected；晚到的搜索快照与状态分开处理，不覆盖更晚的终态。避免为等待外部请求持有长事务。用阻塞 fake MoviePilot，交错 Ignore/Webhook，并断言终态不回退。

## 待确认项：不计入上述 5 项

1. **日历“每日全量”语义**：`tvcalendar/service.go:903-919` 的全量分支仍按 30 天活跃标记筛选，lastFullSyncAt 过期本身不能恢复停更源。文档同时存在活跃优先约定，需先确认产品希望每天覆盖全部 continuing 还是仅活跃源；暂不据注释单独判 Bug。
2. **过长密码的外部副作用**：普通用户修改/重置密码先写 Emby，再做本地 bcrypt；超过 72 字节会在本地失败。仓内有长密码失败测试，但没有外部写入顺序用例。真实 Emby 是否接受这类密码本轮未验证，因此“两端已实际不一致”未证实。建议至少在外部调用前完成本地校验和 hash，并以 fake client 检查无效输入不产生远端调用。

## 验证记录与限制

本轮实际运行 61 项 Bot 离线测试：

| 模块 | 数量 | 执行方式 |
|---|---:|---|
| test_message_formatter | 14 | 直接 unittest |
| test_telegram_handler | 29 | 直接 unittest，使用仓库既有 stub |
| test_runtime_settings | 3 | 预载既有 handler 测试 stub 后运行原测试 |
| test_runtime_settings_notifications | 1 | 同上 |
| test_search_cache | 3 | 同上 |
| test_api_client | 11 | 同上 |

后四组预载 `test_telegram_handler` 提供的 httpx/dotenv/telegram 内存替身；没有安装依赖或请求外网，不能称为真实 transport 集成测试。

另执行完整日/周历史 SQL 边界及剧集候选截断的离线反例。Go 不在当前环境 PATH，Web 项目缺少 node_modules，因此未本地运行 Go、Vitest、完整构建、PostgreSQL/Redis 集成或真实第三方验证。

独立读取 [当前基线 CI](https://github.com/konghanghang/ember/actions/runs/35098742621)，Test Go API、Test Vue Web、Test Python Bot 与汇总 job 均 success；[修复 PR 的 CI](https://github.com/konghanghang/ember/actions/runs/35097682422) 同样成功。这些是已有 CI 结果，不是本轮触发；成功不能证明新增反例已有覆盖，也不能扩展为所有专项数据库并发测试通过。

## 覆盖与续扫清单

- [x] 固定最新基线，核对修复 PR、Issue 状态及 101 个变更文件的范围。
- [x] 逐项复核原 10 项问题及相关测试、跨模块调用面。
- [x] 继续检查付款创建/改价/履约、订阅创建/重提/审批/删除/异步回写。
- [x] 检查媒体缺集搜索/下发/忽略/入库、排行榜查询和候选聚合、日历增量筛选及同步入口。
- [x] 阅读播放锁、租约确认/续租、账号配置版本、成功采样及迁移相关变更；本轮未确认新增缺陷。
- [x] 为 AUD-011–015 建立 Issue #21–#25，并关联到本报告。
- [x] 为 AUD-011–015 建立正式回归并按 issue 创建本地签名提交。
- [ ] 推送修复并创建 PR（本轮未授权）。
- [ ] 补专项 PostgreSQL advisory lock、兑换与支付交错、Redis/多实例验证。
- [ ] 确认日历全量语义及密码边界；没有足够证据前不将待确认项计入确定缺陷。
- [ ] 更广的安全审计、全部 API/DTO 和部署故障恢复仍未穷尽覆盖。

下一轮先比较目标 commit 与本基线，复核变化模块，再更新每项状态和 Issue/PR。保留本轮静态证据与运行验证的区别，不以 Issue 已关闭或 CI 绿色替代逐项复核。
