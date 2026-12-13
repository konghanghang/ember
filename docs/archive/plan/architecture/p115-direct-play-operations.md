# 115 直连播放运维与稳定性（阶段二）实现方案

> 状态：已归档（v2.6.3 实施完成，系统性审查通过）
> 负责人：Ember
> 更新时间：2026-12-13

## 实施前背景

[Emby 115 直连播放网关总计划](./emby-115-direct-play-gateway.md) 的阶段 1 播放数据面、个人账号路由、Redis 播放租约与转存配额、客户端兼容与冷启动优化均已落地。阶段一结束时还有三项运维需求：

- `playback_transfer_tasks` 已落库，但管理员无法在后台查看转存任务和失败原因分布。
- 账号在播放中出问题时只会被动回写状态，没有任何人收到通知；Cookie 失效后账号被自动停用，所有者往往要等用户反馈才发现。
- 转存进 playback 目录的文件无限保留，长期运行会持续占用 115 空间。

## 目标

1. 管理员可在后台分页查看转存任务，并查看失败原因分布。
2. 账号运行期状态发生变化时，按问题类型把告警发给对应的人，状态不变不重复告警。
3. 账号所有者可为 playback 账号设置容量上限，超出时自动删除 Ember 转存的、最久未访问的文件。

## 非目标

- 不做转存任务手工重试：任务记录不含用户 ID 与源文件路径，无法脱离播放请求重新发起；用户再次播放会自动重试（受失败退避约束）。
- 不做定时主动巡检：不额外用 Cookie 请求 115，长期未使用的账号失效要到下次使用时才会发现。
- 不按 115 真实容量或水位清理（适配层无容量接口），不提供保留天数、清理预览或单独的清理开关。
- 不删除非 Ember 转存的文件、旧转存目录里的文件或 source 账号文件。
- 不做多 Gateway 协调、分布式清理锁或 115 OpenAPI Provider；不修改 302 直连决策、转存许可、配额扣减与 Emby 回退语义。

## 实施前基线

以下为 2026-12-09 实施前的快照，交付结果见实施进度。

- 相关文档：[系统架构](../../../system-architecture.md)、[115 Cookie 直连播放端到端流程参考](../../../reference/p115-playback-end-to-end-flow.md)、[115 Cookie 播放兼容合同](../../../reference/p115-cookie-playback-contract.md)
- 转存任务：`models.PlaybackTransferTask`（`playback_transfer_tasks`）有 `status`（`pending/initializing/challenging/verifying/succeeded/failed`）、`source_account_id`、`playback_account_id`、`size`、`file_name`、`target_parent_id`、`target_file_id`、`last_error_code`、`started_at`、`completed_at`、`last_accessed_at`；`sha1`、`target_file_id`、`target_pick_code` 不对外输出。**没有用户 ID 和源文件路径。**
- 转存触发：`directplay.Service` 在用户播放请求内同步执行，依次经过起播许可、用户转存配额预留（`ReserveTransfer`）、按源路径解析源文件（`ResolveFileByPath`）后才 `BeginAttempt`；`TouchSucceeded` 在复用已转存文件时按 1 分钟采样刷新 `last_accessed_at`。302 之后客户端直连 CDN，长时间播放期间该时间不一定刷新。
- 账号模型：`models.P115Account` 的 `role` 为 `source` 或 `playback`；`owner_user_id` 非空表示用户个人账号（只会是 playback）。状态含 `active/expired/error/cooling_down` 等。
- 被动健康回写：`p115account.Service.ReportRuntimeHealth` → `CompleteRuntimeHealth` 以 `(id, cookie_ciphertext, config_version, updated_at)` 条件更新，并发请求只有一个能写成功。映射为：`credential_rejected` → `expired` 且 `enabled=false`；`provider_unavailable` / `provider_rate_limited` / `provider_risk_control` → `cooling_down`（15 秒至 1 分钟）；`provider_protocol` → `error`。风控结果目前保留未启用，实际只有 429 与 115 不可用会进入冷却。
- 告警通道：`notifier.BotNotifier` 只有专用事件方法（如 `NotifyDeviceRisk` → Bot `/notify/device-risk`），没有通用的 115 账号告警端点；用户 Telegram 绑定在 `users.telegram_id`。
- 删除能力：`CookieHTTPAdapter.DeleteFile` 已实现（按 Provider UID 串行），当时尚未用于容量清理。
- 复用判断：是否已有可复用的转存文件由实时 `SearchBySHA1` / `FindTargetFile` 查询 115 决定，不读取任务记录；文件被删后下次播放会自然走新转存。
- 播放租约：Redis 租约只记录账号、用户与不可逆会话指纹，**不记录具体文件**，无法判断单个文件是否正在播放；可按 playback 账号读取当前占用数。
- 现有入口：管理端 `/api/v1/admin/p115-accounts/*`（含 `playback-config`）、`views/admin/P115AccountsView.vue`；用户端 `/api/v1/user/p115-account/*`、`/api/v1/user/p115-usage`，页面在账号中心。

## 方案设计

### 1. 用户可见行为

**转存任务（管理员）**

- 115 账号管理区域新增转存任务列表：按状态、playback 账号、source 账号、时间范围筛选并分页；列出文件名、大小、账号别名、状态、尝试次数、错误码、开始/完成/最近访问时间。
- 同页展示所选时间范围内的失败原因分布（按 `last_error_code` 计数）。
- 只读，无重试或删除操作。

**账号告警**

只在账号状态**实际变化**进入下列状态时告警一次；状态不变不重复；恢复为 `active` 后再次出问题才会再告警。

| 进入状态 | 接收人 | 去重 |
| --- | --- | --- |
| `expired`（Cookie 失效，已自动停用） | 账号所有者：系统账号发管理员；个人账号私聊所有者（未绑定 Telegram 则不推送，账号中心已显示状态） | 状态变化即一次 |
| `error`（115 响应格式不兼容） | 管理员（系统与个人账号都发） | 状态变化即一次 |
| `cooling_down`（限流 / 115 暂不可用） | 管理员 | 同一账号同一原因 24 小时内最多一次；Redis 不可用时跳过 |

告警内容只含账号别名、角色（系统 / 个人）、原因与业务时区时间；不含 Cookie、Token、文件路径、签名 URL 或外部响应体。

**容量清理（账号所有者）**

- playback 账号新增可选设置「容量上限（GB）」：管理员在系统 playback 账号配置中设置，用户在账号中心为自己的个人账号设置。留空表示不清理；填写时必须 ≥ 200，否则保存失败（后端校验为准，前端同步校验）。
- 配置处显示「Ember 转存占用 X GB / 上限 Y GB」以及上次清理时间与删除数量。
- 设置上限即开启每日自动清理；正常清理不发通知。

**保持不变**

- 播放、302 直连、转存许可、配额、失败回退与个人账号管理的现有行为。
- 被动健康回写的状态映射、冷却与 CAS 语义；告警只在其写成功之后追加，不改变回写结果。
- 现有管理端与用户端 115 接口的请求与响应。

### 2. 数据与模型

需要新增 SQL migration（`infrastructure/database/YYYYMMDD_NN_p115_playback_cleanup.sql`，幂等），并同步 GORM 模型与 `VerifySchema`：

- `p115_accounts` 新增 `cleanup_capacity_gb`（integer，可空；非空时 `>= 200` 的 CHECK 约束）、`last_cleanup_at`（timestamptz，可空）、`last_cleanup_deleted_count`（integer，可空）。
- `playback_transfer_tasks` 新增 `cleaned_at`（timestamptz，可空），表示该转存文件已被清理；不新增状态枚举，保持 `succeeded` 语义不变；`TouchSucceeded` 刷新最近访问时间时需排除 `cleaned_at IS NOT NULL` 的记录。
- 为清理与统计查询补索引：`playback_transfer_tasks (playback_account_id, target_parent_id, status) WHERE cleaned_at IS NULL` 与按 `started_at` 的列表索引，具体以实施时查询计划为准。
- 均无需回填；存量数据保持 `NULL`，即「未设置上限」「未清理」。

### 3. 接口与边界

管理端（JWT-only，Admin API Key 拒绝访问）：

- `GET /api/v1/admin/p115/transfer-tasks`：参数 `status`、`playbackAccountId`、`sourceAccountId`、`startDate`、`endDate`、`page`、`pageSize`；响应 `{ data, total, page, pageSize }`。日期按 `CRON_TIMEZONE` 解析。
- `GET /api/v1/admin/p115/transfer-tasks/failure-summary`：同筛选参数；响应 `{ data: [{ code, count }] }`。
- `PUT /api/v1/admin/p115-accounts/:id/cleanup-capacity`：请求 `{ cleanupCapacityGb: number | null }`；仅 `role=playback` 且非个人账号。

用户端：

- `PUT /api/v1/user/p115-account/cleanup-capacity`：请求同上，只作用于当前用户自己的个人账号。

账号响应（管理端与用户端现有账号 DTO）新增只读字段：`cleanupCapacityGb`、`transferUsageBytes`、`lastCleanupAt`、`lastCleanupDeletedCount`。

Bot（Internal API，`X-Internal-Secret`）：

- 新增 `POST /notify/p115-account-alert`：`{ event: expired|error|cooling_down, recipient: admin|owner, ownerTelegramId?, accountAlias, accountRole, reasonCode, occurredAt }`；`recipient=owner` 时只私聊 `ownerTelegramId`，`admin` 时沿用现有管理员告警的接收人配置。

边界：

- 只有清理服务持有 `DeleteFile` 窄接口；`directplay.Service` 播放路径不获得删除能力。
- 告警发送为 fire-and-forget，失败只记日志，不影响播放请求与状态回写。

### 4. 关键流程

**告警**

1. 播放请求完成后，DirectPlay 照常调用 `ReportRuntimeHealth`。
2. 运行期凭证快照携带读取时的账号状态；`CompleteRuntimeHealth` 写成功后，若新状态属于 `expired/error/cooling_down` 且与快照状态不同，则产生一次告警事件。
3. `cooling_down` 事件先以 Redis `SET NX EX 86400`（键含账号 ID 与原因码）去重，未抢到或 Redis 不可用则不发。
4. 按上表确定接收人，异步调用 Bot `/notify/p115-account-alert`。

**容量清理（每日 04:00，`CRON_TIMEZONE`）**

1. 选出 `cleanup_capacity_gb` 非空、已启用且状态为 `active` 的 playback 账号，逐个串行处理。
2. Redis 不可用 → 整轮跳过；账号当前租约占用数大于 0 → 本轮跳过该账号。
3. 统计占用：`status=succeeded`、`cleaned_at IS NULL`、`target_parent_id` 等于账号当前 `target_parent_id` 的记录 `size` 之和。未超过上限则结束该账号。
4. 候选：同一范围内、按 `COALESCE(last_accessed_at, completed_at, started_at)` 升序，排除最近 24 小时内访问过的记录。
5. 逐条处理直至占用降到上限以下：再次核对记录的 `target_parent_id` 仍等于账号当前目录，按目标目录、SHA1、大小和文件 ID 核验文件。查不到原文件时仅标记已清理，匹配时复查播放占用，调用 `DeleteFile` 成功后写 `cleaned_at`；遇到限流 / 风控立即停止本轮并照常回写运行期健康（可能触发冷却告警）；其余错误按下方实施记录区分处理。
6. 写回账号的 `last_cleanup_at` 与本轮删除数量。若候选耗尽仍超上限（全部在 24 小时内），只记日志，次日再处理。

### 5. 失败路径与边界条件

- 账号已改转存目录：旧目录记录不计入占用、不进入候选，也不会被删除。
- 用户手动放进转存目录的文件：没有转存记录，不计入也不删除。
- 文件已被手动删除：目录内查不到原目标文件时，只更新 `cleaned_at`，占用随之下降。
- 已清理文件再次被播放：115 上搜不到该文件，正常走一次新转存并产生新记录；旧记录保留 `cleaned_at` 不再计入占用。
- 清理与转存并发：同一内容的转存持有内容级锁；清理删除前核对记录与目录，删除后写 `cleaned_at` 以条件更新防止覆盖新记录。最后一次检查到删除之间仍有并发窗口，详见端到端参考 P2-4。
- 日志与告警脱敏：不输出 Cookie、Token、完整 SHA1、签名 URL、完整路径或原始外部响应体；日志记录账号 ID、任务 ID、数量与字节数。

## 影响范围

- API：转存任务查询服务与两个管理端接口；告警事件产生与 Redis 去重；清理服务与 cron 注册；两个容量上限接口及账号 DTO 字段；GORM 模型、migration 与 `VerifySchema`。
- Web：管理后台 115 区域新增转存任务列表与失败分布，系统 playback 账号配置增加容量上限；账号中心个人 115 账号增加容量上限与占用展示。前端实现必须遵守 Ember 风格，设计与交互基线以 [Web 设计规范](../../../reference/web-design-guide.md) 为准，本方案不预设偏离规范的特例。
- Bot：新增 `/notify/p115-account-alert` 端点与消息格式化，区分管理员与所有者私聊。
- 配置 / 部署：无新增环境变量；执行 migration 后才能部署新版本 API。
- 文档：见「落地后文档处理」。

## 验证方式

### 编译 / 测试

- API（工作目录 `services/api`）：`go test ./...`、`go vet ./...`、`go build ./...`；`directplay`、`p115account`、清理服务另跑 `-race`。重点覆盖：
  - 告警只在状态实际变化时产生；同状态重复回写不告警；并发回写只产生一次；接收人按状态与账号归属分流；`cooling_down` 24 小时去重与 Redis 不可用跳过；告警失败不影响回写。
  - 清理：未超上限不删；按最近访问升序删到上限以下；24 小时内访问的不删；Redis 不可用整轮跳过；有活跃占用的账号跳过；目录不一致拒删；非当前目录与无记录文件不计入；限流立即停止；文件不存在幂等；已清理记录不再计入占用且不被 `TouchSucceeded` 刷新。
  - 容量上限校验：空值清除、小于 200 拒绝、source 账号与他人个人账号拒绝。
  - 转存任务查询：筛选、分页、时区边界与失败分布；不输出 SHA1 与目标文件 ID。
  - migration 幂等与 `VerifySchema` 一致。
- Web（工作目录 `services/web`）：`npm run test`、`npm run build`。
- Bot（工作目录 `services/bot`）：`python -m py_compile main.py`、`python -m pytest tests`；覆盖管理员与所有者两种接收人、未绑定时不发送、内容脱敏。
- 所有测试 mock 115、Telegram Bot API 与 Redis，不触发真实外部链路。

### 手工验证范围

- 管理后台筛选转存任务并查看失败分布。
- 为测试 playback 账号设置一个略低于当前占用的上限，次日确认只删除最久未访问的 Ember 转存文件，目录中其他文件未受影响。
- 让测试账号 Cookie 失效，确认所有者只收到一次告警，更换 Cookie 恢复后再次失效会重新告警。

## 实施进度

- [x] 转存任务只读查询与失败分布（`37ba00ba`）：`p115ops.TransferTaskService`、两个管理端接口、115 账号页「转存任务」分段。
- [x] 账号状态变化分流告警（`9f197394`）：`p115account` 回写成功后产生事件，Gateway 内 `p115alert.Dispatcher` 分流，Bot `/notify/p115-account-alert`；Gateway 容器补 `INTERNAL_API_SECRET`。
- [x] 按账号容量上限清理：migration `20261209_01_p115_playback_cleanup.sql`、两个容量上限接口、`p115ops.CleanupService` 与每日 04:00 cron、管理端与账号中心设置及占用展示。删除前用 `SearchBySHA1`（带目标目录）实时核对 file ID，满足 Cookie 合同对删除前复核的要求。
- [x] 系统性 review（无 P0/P1）及 P2/P3 修复。
- [x] 已核对转存任务与失败分布接口成功响应、定时清理执行和管理员冷却告警分发调用。
- [ ] 继续核对筛选与展示、文件删除顺序及无关文件保护、个人账号失效通知送达和恢复后再次告警。

实现与方案正文的差异：

- 用户端容量上限路径为 `PUT /api/v1/user/p115-account/cleanup-capacity`（与现有 `/user/p115-account/*` 同组）。
- 管理端容量上限使用独立弹窗，不并入「配置播放账号」；用户端设置项沿用「账号配置」区规则，Cookie 验证通过后才显示。
- 清理过程中每删除一个文件前都会再次检查账号是否有预留或活跃播放，有则结束该账号本轮。
- 错误范围：限流、风控、超时/取消结束整轮；凭证失效与 115 不可用只结束当前账号；删除被拒只跳过该文件。
- 目录内同内容唯一文件的 ID 与记录不同时，视为记录文件已不在，只标记 `cleaned_at`、不删除现存文件。
- migration `20261209_01` 同时为管理端列表补 `started_at` 索引。
- 已知项：转存任务时间按浏览器时区展示（沿用全站写法），清理 cron 注册暂无单测。

## 归档结论

转存查询、告警和容量清理均已交付。发布验证通过 Go 测试、静态检查与构建、Web 测试与构建、Bot 测试。`deleted=true` 表示删除接口成功后标记清理，`deleted=false` 只确认记录收口。告警分发日志先于发送调用，不能证明消息已送达。

稳定规则见[系统架构](../../../system-architecture.md)和 [API 目录](../../../reference/api-endpoint-catalog.md)。剩余实机核对由[直连运维验收](../../../reference/p115-playback-end-to-end-flow.md#122-直连运维验收)跟踪。本文保留阶段二范围和实施取舍。
