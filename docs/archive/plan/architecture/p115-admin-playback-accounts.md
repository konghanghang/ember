# 管理员多播放账号与套餐分组绑定实现方案

> 状态：已归档（v2.7.0 实施完成，保留多账号实机验收）
> 负责人：Ember
> 更新时间：2026-12-13

## 实施前背景

- 管理员的 115 播放账号在本次升级前只能启用一个，所有 `system` 模式套餐分组的用户都路由到这一个账号，合计并发先到先得。
- 用户规模增长后，单个账号的播放路数、转存压力和风控风险都集中在一处；账号 Cookie 失效或进入冷却时，全部 `system` 用户同时失去 115 加速。
- 管理员无法按分组区分资源，例如让高等级分组独占一个账号、低等级分组共用另一个账号。

## 目标

1. 管理员可以同时启用多个播放账号。
2. `system` 模式的套餐分组明确绑定其中一个账号，该分组用户播放时路由到绑定的账号；一个账号可被多个分组绑定。
3. 升级前后现有 `system` 分组用户走的账号不变。

## 非目标

- 不设“账号组”，不做一个分组背后多个账号的分流或故障自动切换；需要时再把绑定对象从单个账号扩展为一组账号。
- 不新增按用户的并发限制，不新增账号级转存总量；管理员账号的并发、转存、兼容范围、容量清理和告警规则保持现状。
- 不改变 `personal` 模式与个人账号的任何行为；`personal` 分组用户仍不借用管理员账号。
- 不改变源账号（`source`）规则，源账号仍只能启用一个。
- 不修改 302 直连决策、转存起播许可和 Emby 回退语义。
- 不解决不同播放账号对同一文件各自转存的重复占用。

## 实施前基线

以下为 2026-12-12 的改动前快照：

- 相关文档：[115 Cookie 直连播放端到端流程](../../../reference/p115-playback-end-to-end-flow.md)（账号与路由、12.1 待验收清单）、[系统架构](../../../system-architecture.md)、[数据模型参考](../../../reference/data-model-reference.md)、[API 目录](../../../reference/api-endpoint-catalog.md)。
- 唯一约束：`uq_p115_accounts_enabled_shared_role` 是 `p115_accounts (role)` 上的 partial unique（`enabled = true AND owner_user_id IS NULL AND status <> 'revoked'`，`20260903_01` migration），同时限制管理员的源账号与播放账号各最多启用一个；违反时服务返回 `ErrRoleAlreadyEnabled`（`p115account/store.go` 的 `enabledRoleConstraint`）。该索引登记在 `db/db.go` 的 schema 校验中。
- 套餐分组：`plan_groups.p115_playback_mode` 取 `personal|system`（约束 `ck_plan_groups_p115_playback_mode`），分组不记录具体账号。保存校验在 `services/payment/plan_groups.go`。
- 播放路由：`p115account/routing_store.go` 的 `ResolvePlaybackRouteMetadata` 每次请求在事务内读取用户分组策略（`loadPlanPolicy`），`personal` 查本人账号，其他模式用 `owner_user_id IS NULL AND role = playback AND status <> revoked AND enabled` 取第一条；`routing.go` 的 `validatePlaybackRouteAccount` 对 `system` 只校验账号无 owner。路由阶段没有分组策略缓存。
- `GetSharedPlaybackMetadata` 在 store 接口与实现中存在，未检索到生产调用点。
- 并发与转存：Redis 租约与用量按账号 ID 记，管理员账号的有效并发是账号配置的 `max_concurrent_streams`，不与单个套餐比较；转存额度取用户分组的小时/每日上限，兼容模式的账号级范围按 Provider UID 计。
- 固定会话：同一播放会话的账号发生变化时返回 `ErrPlaybackRouteChanged` 并回退 Emby。
- 容量清理：扫描所有 `role = playback AND enabled AND status = active AND cleanup_capacity_gb IS NOT NULL` 的账号，本身不区分数量。
- 告警：`p115alert` 的管理员告警已携带账号别名。
- 决策日志：管理员账号的归属值为 `playbackAccountOwner=shared`。
- Web：`PlanGroupsView.vue` 的新建与编辑表单用下拉框选择“用户个人账号 / 系统共享账号”，列表列显示同样的文案；`types/api.ts` 的 `P115PlaybackMode`；“共享账号”文案还出现在 `components/account/P115AccountSection.vue` 与 `views/console/AccountCenterView.vue`；管理端账号页为 `views/admin/P115AccountsView.vue`（`/console/p115-accounts`）。
- 管理员账号没有删除接口，只能停用。
- 改动前仅有模拟验证。归档时的运行证据见下方实施进度。

## 方案设计

### 1. 用户可见行为

管理员：

- 「115 账号」页面可以同时启用多个播放账号；源账号仍只能启用一个。
- 每个播放账号显示绑定它的套餐分组。停用前刷新绑定，无法确认时停止操作。仍有绑定时列出受影响分组并提示回退 Emby。确认展示的是刷新时的绑定，弹窗期间的并发改绑不在本次快照内。
- 套餐分组的新建与编辑表单：播放来源选项“系统共享账号”改名为“管理员账号”。选中后下方出现“播放账号”下拉框，列出全部已启用的管理员播放账号（显示别名，状态不是 `active` 的带状态标记），必选；选“用户个人账号”时不显示该下拉框，保存后绑定清空。
- 套餐分组列表显示绑定账号的别名或“未绑定”。同名播放账号在列表、账号卡和下拉选项中附加 ID 末六位，尾号重复时显示完整 ID。
- 每次打开新建或编辑弹窗时刷新播放账号。编辑时仅在播放来源或绑定发生变化时提交对应字段，避免修改其他字段时覆盖并发改绑。

普通用户：

- `system` 分组用户播放时走本分组绑定的账号。账号中心展示本人播放及转存用量，无需先绑定个人账号。已绑定的个人账号单独展示账号统计，管理员共享账号的合计用量仅管理员可见。
- 绑定的账号不可用、被停用或分组未绑定时，播放回退 Emby。

必须保持不变：

- 升级后未做任何操作时，现有 `system` 分组用户走的账号、并发上限、转存额度和回退行为与升级前一致。
- `personal` 分组与个人账号的全部行为；`playbackMode=system`、`playbackAccountOwner=shared` 等日志与接口取值。
- 前端面向用户的文案遵守 Ember 风格与 [docs/reference/web-design-guide.md](../../../reference/web-design-guide.md)，不新增解释性文案。

### 2. 数据与模型

新增 SQL migration `infrastructure/database/20261213_01_p115_admin_playback_accounts.sql`（幂等，可重复执行）：

- `plan_groups` 新增 `p115_playback_account_id varchar(25) NULL`，外键引用 `p115_accounts(id)`（`ON DELETE RESTRICT`），并建普通索引。
- 新增约束：`p115_playback_mode = 'personal'` 时 `p115_playback_account_id` 必须为空。`system` 允许为空，表示未绑定。
- 回填：把所有 `p115_playback_mode = 'system'` 且绑定为空的分组，回填为当前唯一启用的管理员播放账号（`owner_user_id IS NULL AND role = 'playback' AND enabled AND status <> 'revoked'`）；不存在该账号时保持为空。回填在调整唯一索引之前执行。
- 删除 `uq_p115_accounts_enabled_shared_role`，新建 `uq_p115_accounts_enabled_shared_source`：`p115_accounts (role)` 上的 partial unique，条件为原条件加 `role = 'source'`。
- GORM 模型 `PlanGroup` 显式指定列名。启动时校验新列和索引，外键及模式约束由 SQL 和 PostgreSQL 集成测试覆盖。

### 3. 接口与边界

管理 API（管理员 JWT，字段 camelCase，列表使用 `data`）：

- 套餐分组创建与更新请求新增 `p115PlaybackAccountId`（可空字符串）；分组响应新增 `p115PlaybackAccountId` 与 `p115PlaybackAccountAlias`。
- 保存校验：模式为 `system` 时必须提供绑定账号（保存前已是未绑定的 `system` 分组除外，可保持未绑定，2026-12-13 确认）；模式为 `personal` 时忽略并清空。绑定账号发生变化（含模式切到 `system`）时校验目标账号为管理员账号、角色为 `playback`、未 revoked 且已启用；绑定未变化时不重复校验，避免账号被停用后分组的其他字段无法保存。
- `GET /api/v1/admin/p115-accounts` 的播放账号新增 `boundPlanGroups`（`[{key, name}]`）。
- `PUT /api/v1/admin/p115-accounts/:id/enabled`：播放账号不再受“同角色只能启用一个”限制；源账号保持原限制与原错误。

内部边界：

- `PersonalPlanPolicy` 增加绑定账号 ID，由 `loadPlanPolicy` 一并读出。
- `ResolvePlaybackRouteMetadata` 的 `system` 分支改为按绑定账号 ID 查询（保留无 owner、角色、未 revoked、已启用四个条件）；未绑定时直接返回 `ErrAccountUnavailable`，不查询账号。
- `validatePlaybackRouteAccount` 对 `system` 增加“账号 ID 等于分组绑定 ID”的校验。
- `GetSharedPlaybackMetadata` 依赖“唯一共享账号”的语义，实施时确认无调用点后删除。
- Gateway、Redis 租约与配额、清理任务、告警不需要改接口；Gateway 与 API 共用 `p115account`，发布需同时重建两者。

### 4. 关键流程

播放路由：

1. 读取用户分组策略，得到模式与绑定账号 ID。
2. `personal`：与现状一致。
3. `system`：按绑定账号 ID 取账号元数据，校验后进入现有的 Redis 准入、凭证加载、转存与 302 流程。
4. 未绑定、账号不存在或不可用：回退 Emby，沿用现有 `ErrAccountUnavailable` 的决策日志。

管理员改绑：

1. 在套餐分组表单选择另一个账号并保存。
2. 新的播放请求立即按新账号路由（路由每次请求读库）。
3. 改绑前已开始的播放会话，后续请求因账号变化回退 Emby；原账号上的租约按现有规则到期释放。

### 5. 失败路径与边界条件

- 绑定账号被停用、Cookie 失效、`error`：该分组用户回退 Emby，告警照旧发给管理员；不自动切换到其他账号，由管理员手动改绑。
- 冷却中：沿用现有冷却与半开探测规则。
- 升级时没有已启用的管理员播放账号：`system` 分组绑定为空，用户回退 Emby（与升级前实际表现一致），管理员需在分组表单手动选择账号；选定之前该分组的其他字段仍可保存。
- 两个管理员账号的 Provider UID 相同：沿用现有非 revoked 账号 Provider UID 唯一约束，无法同时存在。
- 不同账号各有转存目录：同一文件被不同账号的用户播放会各转存一次，占用各自账号的空间与用户转存额度。
- 回滚：旧代码按“任取一个已启用的管理员播放账号”路由。回滚前必须先停用多余账号、只保留一个，否则 `system` 用户可能路由到非预期账号；新增列与约束可保留。
- 兼容性：`personal` / `system` 现有测试保持通过；模式值、日志字段与接口取值不变。

## 影响范围

- API：migration 与 `PlanGroup` 模型、`db/db.go` schema 校验；`p115account`（分组策略、`system` 路由查询与校验、启用约束错误映射、账号列表的绑定分组）；`payment` 套餐分组的创建、更新校验与响应；关键路径日志补充绑定账号 ID（`userId`、`planGroup`、`accountId`、分支原因）。
- Web：`PlanGroupsView`（表单下拉框、校验、列表列、选项改名）；`P115AccountsView`（多账号启用、绑定分组展示、停用确认）；`types/api.ts`；`P115AccountSection` 与 `AccountCenterView` 中“共享账号”文案核对。
- Bot：无。
- 配置/部署：无新环境变量与设置项；一份 migration；API 与 Gateway 同时发布。
- 文档：`docs/system-architecture.md`；`docs/reference/p115-playback-end-to-end-flow.md`（账号数量约束、`system` 路由口径、12.1 的 P115-01 与 P115-04 验收项）；`docs/reference/data-model-reference.md`；`docs/reference/api-endpoint-catalog.md`。

## 验证方式

### 编译/测试

API（工作目录 `services/api`：`go test ./...`、`go vet ./...`、`go build ./...`，先写失败测试，115 与 Redis 全部 fake）覆盖：

- 路由：`system` 分组按绑定账号路由；两个分组绑定不同账号互不串用；未绑定、绑定账号停用或 revoked 时回退；账号 ID 与绑定不一致时拒绝；`personal` 回归。
- 分组保存：新建或切换到 `system` 时必须绑定，原有未绑定的 `system` 分组可保持未绑定；绑定个人账号、源账号、已 revoked 或未启用账号被拒绝；切回 `personal` 清空绑定；绑定未变化且账号已停用时其他字段仍可保存。
- 账号启用：可同时启用两个播放账号；第二个源账号仍被拒绝并返回原错误。
- 账号列表返回绑定分组。
- migration：重复执行幂等；存在唯一启用播放账号时 `system` 分组被回填；不存在时保持为空；`personal` 分组不回填；索引更名后与 schema 校验一致。

PostgreSQL 集成（`EMBER_INTEGRATION_DATABASE_URL` 隔离库）：migration 在旧结构上执行、约束与外键语义、回填结果。

Web（工作目录 `services/web`）：`npm run test`、`npm run build`；覆盖下拉框的显示与隐藏、必选校验、切回个人账号清空绑定、列表列显示别名、停用确认列出分组。

### 手工验证范围（需单独授权的真实环境）

- 升级后不做任何操作，原 `system` 分组用户仍走原账号。
- 启用第二个播放账号，把一个分组改绑过去，该分组用户播放走新账号，其他分组不受影响。
- 停用其中一个账号，只有绑定它的分组回退 Emby。

本方案完成后再执行端到端参考 12.1 的前置真实验收，P115-01 与 P115-04 按多账号口径验收一次。

## 实施进度

- 已完成：口径确认（2026-12-12）、计划编写；2026-12-13 完成 migration `20261213_01_p115_admin_playback_accounts.sql` 与模型、`p115account` 路由与校验、套餐分组保存与响应、账号页与分组页前端、单元与 PostgreSQL 集成测试、参考文档同步。
- 实现口径：
  - 迁移时仅在恰好存在一个启用的管理员播放账号时回填未绑定的 `system` 分组。正常启动跳过已记账且校验一致的迁移。
  - 更新请求既不带播放来源也不带绑定账号时不触发绑定校验；带任一字段且结果为 `system` 无绑定时返回 400，但保存前已是未绑定的 `system` 分组允许保持未绑定，分组表单对这类分组不强制选择账号。
  - `boundPlanGroups` 只在账号列表接口返回，播放账号未被绑定时为空数组；单账号接口不返回该字段。
  - 新增日志：`[P115Account] system 路由不可用`（`userId`、`planGroup`、`accountId`、`reason=unbound|account_unavailable|cooling_down`）与 `[PlanGroup] 115 播放账号绑定变更`。
- 系统性 review（2026-12-13）：无 P0/P1；已处理文档残留的单账号表述、路由日志不再把存储错误记为账号不可用、补“不带 115 字段的更新不触发绑定校验”用例、迁移 README 补混合模式下旧索引的核对说明。
- 已知项：`directplay.NewService`（不带路由的构造）仍按角色任取一个管理员播放账号，生产只使用 `NewRoutedService`，该入口仅测试在用。
- [x] `079c01b4` 完成绑定与迁移，`2b799462` 补充编辑保护、刷新、重名区分与本人用量。Go 全量测试（含 PostgreSQL）、`go vet ./...`、`go build ./...`、`npm run test` 和 `npm run build` 通过。
- [x] 已核对迁移记账、存量绑定和升级前后新增转存所用账号一致。共享账号出现合计占满后限制新请求的样本，命中本地媒体时仍可走本地播放。
- [ ] 双账号改绑和并发隔离、停用绑定账号后的分组回退、动态降低上限仍需实机核对。

## 归档结论

实现、回归和系统性审查已完成。稳定规则见[系统架构](../../../system-architecture.md)、[数据模型](../../../reference/data-model-reference.md)与 [API 目录](../../../reference/api-endpoint-catalog.md)。剩余验证由[端到端参考 §12.1](../../../reference/p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单)的 P115-01、P115-04 跟踪。[共享车位](../../../plan/architecture/p115-shared-seats.md)第一期仍须完成前置验收。
