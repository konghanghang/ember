# 媒体库显示顺序实现方案

> 状态：已归档（两期均已部署，创建链路和配置回读已核对，剩余客户端验收移交排障手册）
> 负责人：Ember
> 更新时间：2026-12-26

## 背景（实施前）

- 用户在 Emby 客户端首页看到的媒体库顺序原先由 Emby 默认规则决定，管理员无法给出统一的默认顺序。
- 部署实例不向普通用户开放 Emby Web，用户主要使用第三方客户端，缺少可用的调整顺序入口。
- 不处理时，新用户首页顺序不可控，用户也没有自助调整途径。

## 目标

1. 管理员维护一份全局默认媒体库顺序。
2. 自助注册与后台创建的新用户，在 Emby 账号建立并完成权限同步后写入默认顺序。
3. 管理员可手动把默认顺序批量应用到所有现有用户，覆盖其当前顺序。
4. 用户可在 Web 账户中心与 Telegram Bot 自助调整自己的媒体库顺序。

## 非目标

- 不按套餐分组分别配置默认顺序。
- Ember 不持久化单个用户的顺序；Emby `OrderedViews` 是唯一事实源。
- 不新增已有用户的自动回填；只有管理员点击批量应用才改动现有用户。
- 不调整「可见媒体库」（Policy `EnabledFolders`）的现有语义与入口。
- 不承诺第三方客户端一定遵守 `OrderedViews`，客户端兼容性按验收结论记录。

## 实施基线与协议核对

- Emby 协议基线：Server `4.9.3.0`，固定 SDK OpenAPI（提交 `6ee0155063bc85578196489926359a8f37419502`）。2026-12-11 以下为 SDK 声明，真实实例观测另列：
  - `UserConfiguration.OrderedViews` 为 string 数组；`UserDto.Configuration` 引用同一 schema。
  - `POST /Users/{Id}/Configuration` 请求体为完整 `UserConfiguration`（JSON），声明 `apikeyauth` / `embyauth`，响应 `200/400/401/403/404/500`，无条件写声明。
  - `POST /Users/{Id}/Configuration/Partial` 请求体仅声明为二进制流，语义不明，本方案不使用。
  - `GET /Users/{UserId}/Views` 已在 [Playback Reporting 合同](../../../reference/playback-reporting-api-contract.md) 中使用；客户端是否遵循该顺序需按客户端验证，已验证范围见下文。
- 现行 Configuration 接口及完整对象写回约束见[用户与条目路由合同补充](../../../reference/emby-user-policy-and-item-route-contract.md)。
- 用户创建链路：
  - 后台创建 `services/user/create.go`：`CreateEmbyUser` → 本地落库 → `syncEmbyPolicy`，失败时清理 Emby 与本地用户。
  - 自助注册 `services/auth/register.go`：`CreateEmbyUserWithInitialDisabled` → `persistRegisteredUser`（含 Policy 同步状态）→ 通知。
  - 两条链路在 Emby 账号建立时尚不确定用户可见库，因此默认顺序必须在权限确定之后写入。
- 可见库计算：`services/policy` 的 `resolveEnabledLibraryIDs(userID, planGroupKey)` 基于 Ember 数据库给出用户实际启用的库，不依赖 Emby Policy 是否已同步完成。
- 现有批量机制：`EmbyPolicySyncBatch/Task` 由 `sync_worker.go` 处理，执行体固定为 `ApplyEffectiveUserPolicy`，`plan_group_key` 非空，语义专属 Policy 同步。
- `plan_group_media_libraries.sort_order` 只记录管理员提交模板时的库列表次序，用于 Ember 内展示，不写入 Emby，与本方案的 `OrderedViews` 无关。
- 配置存储：`settings` 表为键值结构（`key`、`value text`）。
- 媒体库 ID 统一口径（2026-12-11 Emby `4.9.3.0` 只读实测确认）：
  - `VirtualFolders[].ItemId` 与 `Views.Items[].Id` 为同一数字型条目 ID；`VirtualFolders[].Guid` 与 `Views.Items[].Guid` 为同一 32 位 GUID（与 `Policy.EnabledFolders` 及勾选卡片 ID 同源）。
  - Emby Web 原生保存 `UserConfiguration.OrderedViews` 时整组按 32 位 `Guid` 覆盖（不残留旧 `ItemId`），且 `Views` 返回顺序与 `OrderedViews` 中的 `Guid` 顺序严格一致，未列入的视图排在末尾；整体回写后原有其他配置完整保留。详见 [用户与条目路由合同补充](../../../reference/emby-user-policy-and-item-route-contract.md)。
- 现有入口：Web 账户中心「媒体库偏好」页签（`AccountCenterView.vue`）；Bot `/libraries` 面板（`telegram_handler.py` 的 `handle_libraries` / `handle_libraries_callback`）；管理端媒体库模板位于计费中心「套餐分组」。

## 方案设计

本方案涉及前端页面与交互，遵守 Ember 风格及 [web-design-guide.md](../../../reference/web-design-guide.md) 基线，无特例。

### 1. 用户可见行为

- 管理端：计费中心「套餐分组」页头新增「默认顺序」入口，弹窗内维护默认媒体库顺序（2026-12-11 由页面平铺卡片改为弹窗，避免挤占分组列表；批量运行中入口按钮显示进度），列出全部 Emby 媒体库，支持拖拽及上移/下移，保存后仅影响之后的新用户。卡片内提供「应用到所有现有用户」按钮，二次确认弹窗显示影响人数，确认后创建批量任务并展示进度与失败数，支持重试失败项。
- 新用户：注册或后台创建成功后，首页顺序按默认顺序中该用户可见的库排列；写入失败不影响账号创建。
- Web 账户中心：「媒体库偏好」页签复用可见库勾选卡片，分两种模式（见第 6 节「第一期交互合并」）；不再保留独立的「显示顺序」卡片。切到该页签时才首次读取，可见媒体库保存后自动重新读取。
- Bot：`/libraries` 面板新增「调整顺序」按钮，进入顺序面板，每个库一行配上移/下移按钮，点击即写回并刷新消息。
- 保持不变：可见媒体库勾选、Policy 同步、注册与后台创建的成功/失败/回滚语义。

### 2. 数据与模型

- 全局默认顺序直接存入 `settings` 的 `emby_default_view_order`，值为媒体库 Guid 的 JSON 数组。未配置时跳过默认顺序写入，无需种子 SQL。
- 批量应用不持久化：同一份默认顺序整体覆盖写可重复执行，进度只保存在进程内存，不新增表，不复用 `EmbyPolicySyncBatch/Task`（执行体为 Policy 专属）。
- 本次不涉及表结构变更；若 `settings` 键需要种子数据，按幂等 SQL migration 补充。

### 3. 接口与边界

Emby 集成（`internal/integrations/emby`）：

- `GetUserConfigurationRaw(embyUserID)`：`GET /Users/{Id}` 读取 `Configuration`，以 `map[string]any` 保留全部字段；缺失时返回 `ErrEmbyUserConfigurationMissing`。
- `SetUserConfigurationRaw(embyUserID, configuration)`：`POST /Users/{Id}/Configuration` 整体写回。
- 合并与校验在 `services/policy/view_order.go` 的 `ViewOrderService`：顺序服务统一使用 `Views` 的 32 位 `Guid` 作为库 ID（与 `VirtualFolders` / `EnabledFolders` 同源）；`Views` 解析补充 `Guid` 字段，不改变 `Id` 语义（管理端媒体浏览仍以 `Id` 查询条目）；只替换 `OrderedViews`，提交顺序在前，合并时同时清理本次提交库对应的旧条目（兼容 `Guid` 与历史 `ItemId` 两种形式），再将原 `OrderedViews` 中未提交的 ID 按原相对顺序追加。

Ember API（列表与字段遵守 `data` / camelCase 规范）：

| 调用方 | Method / Path | 说明 |
| --- | --- | --- |
| 管理端 | `GET /api/v1/admin/media-libraries/default-order` | 返回全部库，按默认顺序排列，未在默认顺序中的库排末尾 |
| 管理端 | `PUT /api/v1/admin/media-libraries/default-order` | 保存默认顺序；ID 必须属于当前 Emby 库列表 |
| 管理端 | `GET /api/v1/admin/media-libraries/default-order/apply-preview` | 返回将受影响的用户数，供二次确认弹窗展示 |
| 管理端 | `POST /api/v1/admin/media-libraries/default-order/apply` | 启动后台批量应用；已有运行中的批量时返回冲突 |
| 管理端 | `GET /api/v1/admin/media-libraries/default-order/apply-status` | 返回最近一次批量的状态、总数、完成数、失败数与失败用户列表；进程重启后为空 |
| 管理端 | `POST /api/v1/admin/media-libraries/default-order/apply-retry-failed` | 仅对最近一次失败的用户重新应用 |
| 用户 | `GET /api/v1/user/media-libraries/order` | 返回用户当前可见库，按 Emby 当前顺序 |
| 用户 | `PUT /api/v1/user/media-libraries/order` | 提交完整 ID 顺序；集合必须与当前可见库一致 |
| Bot | `POST /api/v1/internal/telegram/media-libraries/order` | 按 `telegramId` 读取顺序 |
| Bot | `PUT /api/v1/internal/telegram/media-libraries/order` | 按 `telegramId` 写入完整顺序 |

- 业务逻辑放 `internal/services/policy`（与媒体库偏好同域），handler 只做绑定与错误映射。
- 未绑定 Emby 的用户：用户端与 Bot 返回现有「未绑定 Emby」错误语义。

### 4. 关键流程

新用户写入默认顺序：

1. 后台创建在 `syncEmbyPolicy` 成功后、注册在 `persistRegisteredUser` 成功后调用同一服务方法。
2. 读取 `emby_default_view_order`；为空则直接返回。
3. 用 `resolveEnabledLibraryIDs` 得到用户可见库，按默认顺序过滤出交集；可见但不在默认顺序中的库追加在末尾，保持其原相对顺序。
4. 复用 `ViewOrderService` 的读取—替换—回写逻辑写入。失败只记日志（`userId`、`embyId`、可见库数量、错误），不改变创建结果。

批量应用到现有用户：

1. 管理员确认后，快照当前默认顺序与目标用户列表（`role=user` 且已绑定 `emby_id`，含禁用与过期用户），以 `async.SafeGoCtx` 启动后台执行；进程内互斥保证同一时间只有一个批量。
2. 逐个用户按快照顺序与当前可见库计算结果后写入 Emby，串行执行，不并发压 Emby。
3. 内存状态记录总数、完成数、失败数及失败用户（`userId`、用户名、错误摘要）；管理端轮询状态接口展示进度。
4. 开始、结束（含耗时与成功/失败数）及每个失败用户记日志，字段含 `userId`、`embyId`、错误原因。
5. 重试失败项只处理上次失败的用户；整体重跑即再次点击应用，结果一致。

用户自助调整：

1. 读取：`GET /Users/{UserId}/Views?IncludeExternalContent=false` 获取当前可见库与顺序。
2. 保存：校验提交集合与当前可见库集合一致后读取配置、替换 `OrderedViews` 并整体回写，再重新读取 `Views` 返回。
3. Bot 上移/下移在 Bot 侧计算新顺序后提交完整列表。

### 5. 失败路径与边界条件

- Emby 不可达或写入失败：用户端与 Bot 提示暂时不可用；新用户链路仅记日志；批量中该用户记为失败可重试。
- 超时或连接断开：不能证明 Emby 未写入，按失败处理；重试为整体覆盖写，可重复执行。
- 进程重启：运行中的批量中断，进度与失败列表丢失，已写入的用户保持新顺序；管理员重新点击应用即可，日志保留排障线索。
- 部署前提：进程内互斥只在单个 API 实例内有效；多实例部署时需改为数据库锁或持久化任务。
- 并发：Configuration 接口无条件写，用户保存与批量并发时后写覆盖先写；批量为管理员显式覆盖动作，接受该语义。批量执行期间禁止再次启动。
- 读写间隔：读取配置到写回之间用户若在其他客户端修改其他偏好，可能被覆盖；窗口极短，记录为已知限制。
- 默认顺序包含已删除的库：读取时过滤掉不在当前 Emby 库列表中的 ID，不报错。
- 提交顺序与可见库不一致（库权限刚变化）：返回参数错误，前端提示刷新重试。
- 兼容性：不修改 Policy 同步、可见库偏好、注册与后台创建的现有失败与回滚语义。

### 6. 第一期交互合并

第一期上线的独立「显示顺序」卡片（每行上移/下移）占位过大，改为复用上方可见库勾选卡片，勾选与排序分模式进行。口径于 2026-12-11 确认。

- 勾选模式（默认）：勾选与「保存偏好」保持现状；已启用的库按首页当前顺序排列，未启用的库排在其后。新增「调整顺序」按钮，存在未保存勾选或 Policy 同步中时置灰。
- 排序模式：点击「调整顺序」进入，只显示已启用的库，勾选禁用，通过卡片手柄拖拽排序；底部为「保存顺序 / 取消」，保存成功或取消后回到勾选模式。
- 拖拽使用 SortableJS（支持触屏），仅手柄可拖，点击卡片不触发排序；撤销本方案原「不引入拖拽依赖」的约束，第二期管理端默认顺序卡片复用同一依赖。
- 后端：顺序服务改用 `Views` 的 32 位 `Guid` 作为库 ID，与勾选卡片及 `EnabledFolders` 保持同一套 ID；`Views` 解析补充 `Guid` 字段，`Id` 语义不变，管理端媒体浏览链路不受影响；媒体库偏好接口不变，前端以顺序接口结果排列勾选卡片；保存仍走 `PUT /api/v1/user/media-libraries/order`，集合校验不变。合并 `OrderedViews` 时，先把本次提交的库对应的旧条目（无论 `Guid` 还是历史 `ItemId` 形式）清掉，再将原 `OrderedViews` 中未在本次提交里的条目按原相对顺序追加，不丢弃。排序模式以顺序接口（即 `Views`）返回的库为准展示与提交，对不上勾选卡片的库同样展示（仅名称），保证通过集合校验。第一期已保存过 `ItemId` 的测试账号上线后在 Ember 重新保存一次顺序即可，不写迁移脚本。
- 前置验证（已通过，2026-12-11）：已在 Emby `4.9.3.0` 只读验证 `VirtualFolders`、`Users/{Id}` 与 `Users/{UserId}/Views?IncludeExternalContent=false`——确认 `ItemId == Views.Items[].Id`、`Guid == Views.Items[].Guid`，且 Emby Web 原生保存会将 `OrderedViews` 整组覆盖为 32 位 `Guid`、`Views` 返回顺序与其严格一致、其他配置完整保留；结论已补入 [用户与条目路由合同补充](../../../reference/emby-user-policy-and-item-route-contract.md)，按统一 `Guid` 方案（方案 B）实施。
- 保持不变：可见库勾选、Policy 同步与保存失败语义，顺序保存接口与校验。

### 7. 分期交付

整个功能依赖两个前提：Emby 按 `OrderedViews` 排序 `/Users/{UserId}/Views` 返回结果，以及用户常用客户端按该顺序展示首页。2026-12-11 已实测证实 Emby `4.9.3.0` 按 `OrderedViews`（32 位 `Guid`）严格排序 `Views` 返回结果、未列入的新增普通媒体库排在末尾、原有用户配置完整保留，且客户端（SenPlayer）首页随调整生效（更多客户端兼容范围后续按实测补充）。为先验证前提再投入其余开发，按两期交付。

第一期（验证核心前提）：

- 补 Emby Configuration 合同到 `docs/reference/`。（已完成）
- Emby 集成：`GetUserConfigurationRaw`、`SetUserConfigurationRaw`。（已完成）
- 用户接口：`GET/PUT /api/v1/user/media-libraries/order`。（已完成）
- Web 账户中心「媒体库偏好」页签的显示顺序区域。（已完成）
- 交互合并：勾选卡片复用与排序模式 + 顺序接口统一改用 `Guid`（见第 6 节）。（已完成并部署验收）
- 出口条件（已满足，2026-12-11）：已部署并用测试账号在 Web 调整顺序，确认客户端（SenPlayer）首页随之变化、字幕/音轨等其他用户配置未被清空、新增普通媒体库排在末尾；结论已记入合同文档。

第二期（第一期出口条件满足后开始）：

- 全局默认顺序配置与管理端卡片。
- 新用户在两条创建链路写入默认顺序。
- 批量应用到现有用户（进程内执行）。
- Bot 顺序面板与 Internal API。
- 以上四项已随 `v2.6.3` 发布并部署。默认顺序不进设置中心，新用户写入在 `async.SafeGoCtx` 中异步执行。保存默认顺序须为当前全部库的完整排列，未列入默认顺序的库按现有媒体库接口的名称排序追加。批量状态 `completed` 为已处理数（含失败）。Bot 回调用位置下标加顺序指纹，不携带 Guid。
- 自动化验证已通过 API 测试、静态检查和构建，Web 测试和构建，以及 Bot 测试。注册时触发写入的自动化用例使用注入钩子，真实写入的证据范围见下文。


## 影响范围

- API：Emby 集成新增 Configuration 读写；`services/policy` 新增默认顺序、用户顺序与进程内批量应用；新增 handler 与路由；`services/user/create.go`、`services/auth/register.go` 接入写入默认顺序。
- Web：计费中心「套餐分组」默认顺序卡片与批量进度；账户中心「媒体库偏好」顺序区域；`types/api.ts` 与 `api/` 客户端。
- Bot：`api_client.py` 新增读写；`telegram_handler.py` 新增顺序面板与回调；消息格式化。
- 数据库：无表结构变更。
- 配置/部署：新增 `settings` 键，无新环境变量；依赖 API 单实例部署。
- 文档：`docs/reference/emby-user-policy-and-item-route-contract.md` 补 Configuration 合同；`docs/system-architecture.md` 同步配置项、接口与批量应用；`docs/reference/api-endpoint-catalog.md` 补接口。

## 验证方式

### 编译/测试

- 开发前先补 Emby Configuration 合同文档，实现后以 fake transport 锁定 method、path、完整配置回写且仅改 `OrderedViews`。
- 服务层测试：默认顺序过滤与末尾追加；新用户写入失败不影响创建（两条链路）；批量应用的成功、失败计数、仅重试失败用户、运行中拒绝再次启动；用户提交集合校验。
- `go test ./...`、`go vet ./...`、`go build ./...`（工作目录 `services/api`）。
- Web：顺序组件与 API 适配 Vitest；`npm run test`、`npm run build`。
- Bot：顺序面板格式化与上移/下移回调 pytest，mock Internal API；`python -m py_compile main.py`、`python -m pytest tests`。

### 手工验证

第一期：

- 以测试账号在 Web 调整顺序，确认常用第三方客户端首页随之变化；不遵守时记录客户端范围。（2026-12-11 已验收：第一期及统一 `Guid` 上线后 SenPlayer 均按新顺序生效；更多客户端兼容范围按需补充记录）
- 确认其他用户配置（字幕、音轨偏好）未被清空。（2026-12-11 已验收：只读核对 Emby `Users/{Id}` 确认原有配置项完整保留）
- 新增媒体库后，未在 `OrderedViews` 中的库显示位置。（2026-12-11 已验收：实测未列入 `OrderedViews` 的新增普通媒体库及 `boxsets` 均排在末尾）
- 交互合并后：勾选模式卡片顺序与首页一致；存在未保存勾选或同步中时无法进入排序模式；排序模式拖拽（含触屏）保存后客户端顺序变化，取消不产生写入。

第二期：

- [x] 默认顺序保存、批量预览和应用接口调用成功。批量结束日志同时核对目标数、处理数与成功数一致。
- [x] 2026-12-26 按相同 `traceId` 分别关联自助注册与后台建号请求及其默认顺序写入日志，两类请求均有非空可见库写入成功记录。
- [x] 在 Emby 4.9.3.0 上只读抽查两类新用户及存量用户，默认顺序按可见库过滤后与 `OrderedViews` 的可见部分及 `Views` 返回的普通媒体库 GUID 顺序一致。存量用户的当前配置无法单独归因于某次批量应用。

## 归档说明

两期实现与服务端抽样核对已完成。现行规则见[系统架构](../../../system-architecture.md)及[用户配置合同](../../../reference/emby-user-policy-and-item-route-contract.md)。客户端首页、批次归属与失败重试、Bot 调序后的实际效果继续由[排障手册](../../../runbooks/deployment-troubleshooting.md#媒体库显示顺序)跟踪，本方案仅供追溯。
