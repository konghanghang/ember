# Emby 策略同步任务列表实现方案

> 状态：草稿，页面位置、清理规则与运营可见范围待确认
> 负责人：Ember
> 复核版本：v2.8.0
> 更新时间：2026-12-26

## 进度摘要

| 阶段 | 进度 |
| --- | --- |
| 方案 | 任务列表只读，展示位置、清理范围及运营授权待确认 |
| 前置 | 任务与批次已存在，可重试失败任务。表规模和增长速度未证实 |
| 开发与验证 | 本计划新增能力尚未开发，专项测试和部署验收未开始 |

## 背景

- `emby_policy_sync_tasks` 记录每个用户的 Emby 策略同步任务，但管理后台没有任何页面或接口能列出这张表的内容。
- 批量同步失败时，「套餐分组」页面只展示前 5 个失败用户；付款、兑换、注册、观看保号等非批次触发的任务没有汇总视图，排查只能查数据库或翻日志。
- 这张表没有定期清理，终态任务持续累积。

## 目标

1. 管理员可以在后台查看全部同步任务，按状态、套餐分组、触发原因、用户和批次筛选，并看到失败原因与重试信息。
2. 实施时一并确定并落地任务表的清理规则，避免表无限增长。

## 非目标

- 不改变同步任务的产生、执行、重试和批次汇总逻辑。
- 列表不提供重试、删除等写操作；单用户重试继续在「用户管理」，批次重试继续在「套餐分组」。
- 不改变用户管理页与账号中心现有的同步状态展示口径。

## 当前事实

- 相关文档：[系统架构](../../system-architecture.md)、[Web 信息架构](../../reference/web-information-architecture.md)（§3.4 管理端计费中心）、[API 目录](../../reference/api-endpoint-catalog.md)、[数据模型参考](../../reference/data-model-reference.md)。
- 模型：`models.EmbyPolicySyncTask`（`emby_policy_sync_tasks`）字段为 `id`、`batch_id`（可空）、`user_id`、`emby_id`、`plan_group_key`、`reason`、`status`、`attempts`、`last_error`（最长 500）、`next_retry_at`、`created_at`、`updated_at`；`models.EmbyPolicySyncBatch`（`emby_policy_sync_batches`）保存批次汇总计数。
- 状态：`pending`、`processing`、`synced`、`failed`（`services/policy/media_library_settings.go`）。
- 触发原因：批次任务来自套餐分组同步；非批次任务的原因包括 `user_registered`、`payment_fulfillment`、`payment_manual_compensation`、`redemption_renewal`、`entitlement_rank_changed`、`watch_retention`。
- 索引：`batch_id`、`plan_group_key`、`user_id`、`(status, next_retry_at)`，以及每个用户至多一条 `pending`/`processing` 任务的 partial unique；`updated_at` 没有索引。
- 现有读取位置：
  - 批次详情 `GET /api/v1/admin/emby-policy-sync-batches/:id` 返回汇总计数与最多 20 个失败用户（含 `last_error`），`PlanGroupsView.vue` 展示前 5 个。
  - 用户管理列表（`services/user/admin.go`）用子查询推导用户的同步状态：存在 `processing` / `pending` 任务，或存在非批次的 `failed` 任务时分别显示对应状态；存在批次内 `failed` 任务时显示批次失败并给出批次 ID。
  - 批次汇总（`refreshBatchStatus`）每次从该批次的任务行重新计数并回写批次表。
- 批次失败查询按 `users.role = 'user'` 纳入普通用户和运营管理员，排除超级管理员，并排除错误文本含 Emby 管理员保护提示的失败任务。
- 清理：只有删除套餐分组时连带删除该分组的任务与批次，没有定期清理。
- 管理端计费中心 `/console/billing` 有五个分段：付费方案、支付记录、兑换码、兑换记录、套餐分组（`PaymentCenterView.vue`）。
- [完整策略同步](../../../services/api/internal/services/policy/effective_policy.go)成功或因 Emby 管理员保护跳过时调用 [`resolveFailedUserPolicySyncTasks`](../../../services/api/internal/services/policy/media_library_settings.go)，将该用户 `batch_id IS NULL` 的 `failed` 行更新为 `synced`，清空 `last_error` 并更新 `updated_at`。记录仍保留，批次失败行不受此方法影响。任务表实际行数与增长速度未证实，制定清理规则前核对。

### 权限与审计

- 运营仅可凭 `user.syncRetry` 对普通用户的已有失败任务执行单用户重试，不能对本人或其他管理人员操作。强制应用当前策略、查看批次详情与批量重试失败任务仍限超级管理员权限。个人账号入口不授予管理查询能力。
- 新列表默认不向运营开放。若后续授权，须另行明确查询范围和权限点，服务端限制筛选、统计、用户名及错误信息，前端同步限制直达、分段与批次跳转。`lastError` 长度截断不能替代脱敏。

按[运营管理员与操作审计](../../system-architecture.md#运营管理员与操作审计)验证普通用户直调、运营越权及撤权后旧会话、超级管理员正常操作。Web 的入口、控件和请求与 API 授权一致。管理写入和越权拒绝记审计，正常查询不记审计。

## 方案设计

### 1. 用户可见行为

- 计费中心新增第六个分段“同步任务”，排在“套餐分组”之后（位置待确认，见实施进度）。
- 列表列：用户名、套餐分组、触发原因、状态、尝试次数、失败原因、下次重试时间、更新时间；按更新时间倒序分页。
- 筛选：状态、套餐分组、触发原因、用户名关键词；支持通过链接带入批次筛选。
- 「套餐分组」页面的批次进度卡片在失败用户超过 5 个时显示“查看全部”，跳转到同步任务分段并带上该批次与失败状态筛选。
- 必须保持不变：套餐分组的批次进度与重试、用户管理的同步状态与重试、账号中心的同步状态。
- 前端遵守 Ember 风格与 [docs/reference/web-design-guide.md](../../reference/web-design-guide.md)，不新增解释性文案。

### 2. 数据与模型

列表本身不涉及数据模型变更。

任务表清理（实施时确定规则后落地）需要先满足以下约束：

- `pending` 与 `processing` 任务不清理。
- `failed` 任务参与用户管理页的同步状态推导，清理会让用户状态从“失败”变为“已同步”或“待同步”；只能清理不再代表用户当前状态的失败任务，须分别核对非批次状态与批次汇总。
- 批次汇总从任务行重新计数：批次内任务被清理后，若该批次再次刷新（例如重试失败项），计数会变小。清理批次内任务时须保证该批次不会再被刷新，或改为连同已结束的旧批次一起清理。
- 清理须走定时任务并受 `CRON_ENABLED` 控制，时间边界使用 `CRON_TIMEZONE`；涉及异步任务与用户可见状态，必须先补测试。
- 候选规则（待确认）：保留最近 N 天的终态任务；超过 N 天的 `synced` 非批次任务直接删除；超过 N 天且已结束的批次连同其任务一起删除；`failed` 任务按核对结论决定是否纳入。
- 列表按 `updated_at` 排序目前没有对应索引；是否新增索引在核对表规模后决定，新增时须同步 SQL migration。

### 3. 接口与边界

- 新增 `GET /api/v1/admin/emby-policy-sync-tasks`（草案限定超级管理员 JWT，需 `AdminOnly` 后追加 `AdminSessionOnly` 排除 API Key）。
  - 参数：`page`、`pageSize`（上限 100）、`status`、`planGroup`、`reason`、`keyword`、`batchId`。
  - 响应：`data`、`total`、`page`、`pageSize`；每项为 `id`、`batchId`、`userId`、`username`、`planGroupKey`、`planGroupName`、`reason`、`status`、`attempts`、`lastError`、`nextRetryAt`、`createdAt`、`updatedAt`。
  - 过滤口径与现有查询一致：按 `role=user` 选取任务所属会员（包括运营），排除 Emby 管理员保护类失败。
  - `lastError` 沿用表内已截断的文本，与批次详情接口暴露范围一致。
- 分层：查询放 `services/policy`，handler 只做参数绑定与响应拼装。
- 不新增 Internal API，不影响 Bot。

### 4. 关键流程

1. 管理员进入计费中心“同步任务”分段，前端按筛选条件分页请求列表。
2. 从「套餐分组」批次卡片点击“查看全部”时，带 `batchId` 与 `status=failed` 进入同一分段。
3. 清理任务（规则确定后）按计划时间删除符合条件的历史任务与批次，并记录删除数量日志。

### 5. 失败路径与边界条件

- 任务对应的套餐分组已删除：分组任务已随分组删除，不会出现孤立行。
- 任务对应的用户已删除：列表不显示该任务（与现有查询的关联方式一致），实施时核对用户删除是否连带处理任务。
- 筛选参数非法：按无该筛选处理或返回 400，与同页其他列表保持一致。
- 清理与正在进行的批次、重试并发：清理只处理已结束且超过保留期的数据，不触碰活动任务。
- 兼容性：不改变现有接口的字段与取值。

## 影响范围

- API：`services/policy` 列表查询；`handlers` 与路由；清理规则确定后新增定时任务及必要的 migration。
- Web：`PaymentCenterView` 新增分段；新增列表组件；`PlanGroupsView` 的“查看全部”跳转；`types/api.ts`、`api/admin.ts`。
- Bot：无。
- 配置/部署：列表无；清理如需可配置保留天数，在规则确认时决定是否新增设置项。
- 文档：`docs/system-architecture.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/web-information-architecture.md`（计费中心分段数量）；清理落地后补 `docs/reference/data-model-reference.md` 的保留规则。

## 验证方式

### 编译/测试

- API（工作目录 `services/api`）：`go test ./...`、`go vet ./...`、`go build ./...`；覆盖筛选、分页上限、排序、超级管理员与保护类失败的排除、返回字段。清理落地时覆盖保留期边界、活动任务不清理、批次计数不被破坏、用户同步状态不因清理改变。
- Web（工作目录 `services/web`）：`npm run test`、`npm run build`；覆盖列表加载、筛选、分页、空状态、批次跳转带入筛选。

### 手工验证

- 计费中心“同步任务”分段能看到批次任务与付款、兑换等非批次任务。
- 从批次卡片“查看全部”进入后只显示该批次的失败任务。
- 清理运行后，用户管理页的同步状态与套餐分组的批次计数不变。

## 实施进度

- 已完成：现状核对、方案编写。
- 待确认：
  - 页面位置：建议计费中心第六个分段，尚未确认。
  - 任务表清理规则：保留天数、`failed` 任务与旧批次是否清理；结合任务规模、增长速度及批次状态确定。
  - 运营可见的任务对象、筛选范围与返回字段。
- 剩余：确认上述事项；列表接口与页面；清理任务；测试；参考文档同步。
- 归档条件：列表与清理均完成实现、测试与文档同步；若清理经核对后决定不做，写明结论与重新评估条件。

## 落地后文档处理

- 接口、页面归属与保留规则提炼到 `docs/system-architecture.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/web-information-architecture.md` 与 `docs/reference/data-model-reference.md`。
- 满足归档条件后，本方案移入 `docs/archive/plan/console-admin/`，并同步 `docs/plan/README.md` 与归档索引。
