# 115 直连播放运维与稳定性（阶段二）实现方案

> 状态：草稿（待开发）
> 负责人：Ember
> 更新时间：2026-12-08（从 [Emby 115 直连播放网关总计划](../../archive/plan/architecture/emby-115-direct-play-gateway.md) 拆分独立）

## 背景

[Emby 115 直连播放网关总计划](../../archive/plan/architecture/emby-115-direct-play-gateway.md) 的阶段 1 播放数据面主体、个人账号路由、Redis 播放租约与转存配额、客户端兼容与冷启动耗时优化均已落地并投入运行。原总计划中仅剩阶段 2 的三类运营与稳定性欠账尚未开发：

- `playback_transfer_tasks` 表已落库，但管理员无法在后台查询转存任务、查看失败趋势或触发受控手工重试。
- 被动运行期健康回写与共享冷却已落地，但缺少主动定时健康检查与账号失效 / 连续失败的管理员 Bot 告警。
- playback 目录文件当前无限保留，缺少基于 `lastAccessedAt`、Redis 活跃播放租约与容量水位的安全串行清理机制，长期运行会累积无用缓存占用空间。

将这三项拆为独立待开发计划后，原总计划可按既定边界归档，后续运维能力按需独立排期实施。

## 目标

本方案要实现（按单 Gateway 运行边界设计）：

1. **转存任务运维（查询、失败趋势与手工重试）**：提供 JWT-only 管理员 API 与管理后台界面，支持按状态 / 账号 / 时间范围分页查询 `playback_transfer_tasks`、查看失败原因分布趋势，并对失败任务执行受控手工重试。
2. **主动账号健康检查与 Bot 告警**：定时探测启用中的 source / playback 115 账号状态，当账号凭证失效或连续出现账号级故障时向管理员推送脱敏 Telegram Bot 告警（带冷却防刷屏）。
3. **playback 缓存文件安全清理**：基于 `lastAccessedAt`、Redis 活跃播放租约与容量水位，提供支持 `dry-run` 的串行清理任务，删除前复核 provenance（确认归属当前 Ember 管理的 `targetParentId`），复用现有 `CookieHTTPAdapter.DeleteFile`。

## 非目标

本次明确不做：

- 多 Gateway 副本协调、跨实例分布式清理锁或跨主机时钟同步（当前按单 Gateway 维护；未来扩容时单独立项）。
- 在数据库中建立全量直连播放会话历史表（实时播放租约继续以 Redis 为真相源）。
- 115 OpenAPI Provider 或多源 / 多播放小号智能选路池。
- 修改现有 302 直连决策、转存许可、配额扣减或 Emby 回退语义。
- 在没有 provenance 复核或存在活跃播放租约时强制删除 playback 文件，或自动删除 source 账号文件。

## 当前事实

以当前代码与现行文档为准：

- 相关文档：
  - [系统架构](../../system-architecture.md)
  - [115 Cookie 直连播放端到端流程参考](../../reference/p115-playback-end-to-end-flow.md)
  - [115 Cookie 播放兼容合同](../../reference/p115-cookie-playback-contract.md)
  - [Emby 115 直连播放网关总计划（已归档）](../../archive/plan/architecture/emby-115-direct-play-gateway.md)
- 相关服务 / 模型 / 适配层：
  - 数据表：`p115_accounts`、`playback_transfer_tasks`（已有 `status`、`last_accessed_at`、`target_parent_id`、`target_file_id` 等 provenance 字段）
  - Provider 适配：`services/api/internal/integrations/p115/cookie_http_adapter.go` 已实现 `DeleteFile`（按 Provider UID 进程内串行锁）及单元测试，当前无生产业务调用方
  - 健康回写：`services/api/internal/services/directplay/` 与 `services/api/internal/services/p115account/` 已实现被动运行期健康回写与共享冷却
  - 通知链路：`services/api/internal/integrations/notifier/notifier.go` 已支持向 Bot 发送管理员异常告警
- 现有限制：
  - `lastAccessedAt` 按 1 分钟采样刷新，不提供逐次播放审计；清理策略必须计入采样窗口并结合 Redis 活跃租约判断，不能仅凭时间戳直接删除。
  - `DeleteFile` 仍须严格隔离在受控清理服务内，不暴露给普通直连播放路径。

## 方案设计

### 1. 用户可见行为

- **管理员（Web 后台）**：
  - 在 115 直连管理区域查看转存任务列表（筛选状态、账号角色、时间范围）与失败原因统计，并对终态失败任务发起手工重试。
  - 查看并触发 playback 缓存清理的 `dry-run` 预览，确认命中文件数、释放空间预估及跳过原因后再按配置启用自动清理。
  - 前端实现必须遵守 Ember 风格；设计与交互基线以 [docs/reference/web-design-guide.md](../../reference/web-design-guide.md) 为准（复用 `EmberPageHeaderCard`、`EmberFilterPanel`、`EmberTableCard`、`EmberEmptyStateCard` 等基础组件，遵循文案克制规则）；本方案不预设偏离规范的特例。
- **管理员（Telegram Bot）**：
  - 当 115 源账号或播放账号出现凭证失效或连续账号级失败时，收到脱敏告警消息（不含 Cookie、Token、完整路径或签名 URL）。
- **保持不变**：
  - 普通用户 Emby 播放、302 直连、失败回退与个人 115 账号管理体验不变。
  - 既有被动健康回写、冷却与半开探测语义不变。

### 2. 数据与模型

- 优先复用现有 `playback_transfer_tasks` 与 `p115_accounts` 表字段；实施前核对是否需要新增清理记录表、告警去重时间戳或设置中心运行期配置项（如清理水位、保留天数、告警冷却秒数）。
- 如实施阶段新增表、列或索引，必须同步提供幂等 SQL migration（`infrastructure/database/YYYYMMDD_NN_<description>.sql`）并注册到 `VerifySchema`，遵循 `snake_case` 列名、GORM 显式 `gorm:"column:xxx"` 与 JSON `camelCase`。
- 所有调度与日期边界统一复用全局 `CRON_TIMEZONE`。

### 3. 接口与边界

- **管理 API（JWT-only，Admin API Key 拒绝访问 115 敏感运维能力）**：
  - `GET /api/v1/admin/p115/transfer-tasks`：分页列表（`{ data, total, page, pageSize }`）与失败原因汇总。
  - `POST /api/v1/admin/p115/transfer-tasks/:id/retry`：对终态失败任务执行受控重试，复用幂等键，**不得绕过账号冷却、账号可用性与用户转存配额**。
  - `POST /api/v1/admin/p115/cleanup/preview`（或同语义接口）：执行 `dry-run` 扫描并返回候选清理摘要，不产生外部删除。
- **Bot 内部通知**：
  - 复用现有 `services/api/internal/integrations/notifier/` 与 Bot 管理员告警端点，按事件类型与账号 ID 做冷却去重。
- **Provider 窄接口隔离**：
  - 仅清理服务持有 `DeleteFile` 窄接口；`directplay.Service` 播放路径继续不持有删除能力。

### 4. 关键流程

1. **转存任务查询与手工重试**：管理员筛选失败任务 → 触发重试 → 校验任务状态、账号健康冷却与用户转存配额 → 复用内容锁与幂等键重新调度，返回脱敏结果。
2. **主动健康检查与告警**：定时任务按 `CRON_TIMEZONE` 扫描启用账号 → 复用只读 `ValidateCredential`（跳过冷却期内账号，不覆盖较新运行期结果）→ 凭证失效或连续失败达阈值时触发脱敏 Bot 告警并记录告警冷却时间。
3. **playback 缓存串行清理**：按保留时长与水位选出候选任务 → 排除 Redis 中存在活跃播放租约及处于 `lastAccessedAt` 采样安全窗口内的记录 → 逐条复核 `targetParentId` 与 provenance → `dry-run` 仅输出统计，正式清理调用 `DeleteFile` 串行删除并标记任务清理状态。

### 5. 失败路径与边界条件

- **Redis 不可用时的清理保护**：无法确认活跃播放租约时，清理任务必须 **fail-closed 跳过本次删除**，禁止盲删正在播放的文件。
- **provenance 不匹配或文件已不存在**：目标不在受管 `targetParentId` 下时拒绝删除并记录结构化告警；远端确认已不存在时幂等收口本地状态。
- **删除触发限流或风控**：立即中止本轮剩余删除并回写对应退避，不影响在线播放路径。
- **日志与通知脱敏**：任何 API 响应、日志或 Bot 告警均不得输出 Cookie、Token、完整 SHA1、签名 URL 或原始外部响应体。

## 影响范围

- **API（`services/api`）**：新增转存任务管理 / 主动健康巡检 / 缓存清理 Service、Handler、Cron 注册及可选 SQL migration。
- **Web（`services/web`）**：在管理后台 115 管理区域补充转存任务列表、重试与清理预览交互（遵守 `web-design-guide.md`）。
- **Bot（`services/bot`）**：复用现有管理员告警推送链路，按需补充 115 账号异常告警文案格式化。
- **配置 / 部署**：按需在设置中心增加主动巡检 / 清理开关与水位配置，默认关闭自动删除以确保升级安全。
- **文档**：落地后同步 `docs/system-architecture.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/configuration-reference.md`、`docs/reference/p115-playback-end-to-end-flow.md`。

## 验证方式

### 编译 / 测试

- API：`go -C services/api test -race -count=1 ./internal/services/directplay ./internal/services/p115account ./internal/handlers`、`go -C services/api vet ./...`、`go -C services/api build ./...`
- Web：`npm run test`、`npm run build`（`workdir: services/web`）
- Bot：`python -m pytest tests`（`workdir: services/bot`，如涉及告警格式化改动）
- 所有测试必须 mock 115 与 Telegram Bot API，覆盖：手工重试不绕过冷却/配额、Redis 不可用时清理 fail-closed、活跃租约与采样窗口保护、provenance 不匹配拒删、告警冷却去重。

### 手工验证

- 管理后台查看转存任务列表与失败统计，对单条失败任务触发重试。
- 执行一次清理 `dry-run`，确认候选文件与活跃播放排除结果符合预期后再开启正式清理。
- 模拟账号失效观察管理员 Bot 告警内容脱敏且不刷屏。

## 落地后文档处理

- 将稳定的运维接口、配置项、清理边界与告警规则同步至 `docs/system-architecture.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/configuration-reference.md` 与 `docs/reference/p115-playback-end-to-end-flow.md`。
- 三项运维能力完成实现、测试与文档同步后，将本方案移入 `docs/archive/plan/architecture/p115-direct-play-operations.md` 并同步 `docs/plan/README.md`、`docs/archive/README.md` 与 `docs/proposals/plan-inventory.md`。
