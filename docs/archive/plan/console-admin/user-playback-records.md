# 用户端播放记录与正在播放实现方案

> 状态：已完成，已归档（2026-12-09）
> 负责人：Ember
> 更新时间：2026-12-09

## 背景

- 普通用户只能在「我的画像」底部看到统计窗口内最多 10 条「最近播放记录」，不能分页、筛选，也看不到当前正在播放的会话。
- 用户无法自行发现账号正被其他设备使用，也无法自查当前播放是直放还是转码、来自本地硬盘还是 115；这些信息目前只在管理端「实时会话」可见。
- 「我的画像」承载统计类内容，继续叠加实时与明细列表会让页面过载。

## 目标

1. 用户端新增独立菜单「播放记录」，同页展示「正在播放」与可筛选、可分页的完整播放历史。
2. 「正在播放」只展示当前用户自己的活跃会话，后端强制按当前用户归属过滤。
3. 「我的画像」移除用户端的最近播放记录区块，改为跳转入口；管理端用户画像保持不变。

## 非目标

- 不改 Bot 端（不新增命令，也不改 `/internal/telegram/profile/analytics`）。
- 不提供远程停止、踢下线等会话操作。
- 不改管理端实时会话页的展示与交互，不改管理端播放历史。
- 不删除 `/api/v1/profile/analytics` 响应中的 `recentRecords` 字段。
- 不新增数据库表、字段或 SQL migration。

## 当前事实

- 相关文档：[Emby 会话列表 API 合同](../../../reference/emby-sessions-api-contract.md)、[系统架构](../../../system-architecture.md)、[Web 信息架构](../../../reference/web-information-architecture.md)、[API 端点目录](../../../reference/api-endpoint-catalog.md)、[Web 设计规范](../../../reference/web-design-guide.md)
- 实时会话：`GET /api/v1/admin/sessions` → `handlers/session.go`。handler 内直接调用 `EmbyService.GetSessions`（`GET /emby/Sessions`，只保留有 `NowPlayingItem` 的会话），再用 `playbacksource.Store.BatchGet` 按 `(UserId, DeviceId)` 补充 Gateway 写入的来源；未命中时按 `.strm` 后缀推断兜底来源。组装逻辑放在 handler 中，没有缓存。
- 管理端页面 `views/admin/SessionsView.vue` 每 10 秒自动刷新，并提供开关。
- 播放历史：`services/playback/history.go` 的 `PlaybackHistoryService` 支持 `userId/username/keyword/startDate/endDate/page/pageSize` 参数（默认每页 20 条、上限 100 条），日期按配置的业务时区解析，`userId` 通过 `users.emby_id` 解析为 Emby 用户 ID；目前只开放给管理员（`/api/v1/admin/playback-history`）。
- 画像：`components/profile/PlaybackProfileContent.vue` 被用户端 `ProfileAnalyticsView.vue` 和管理端 `UserPlaybackProfileView.vue` 共用，底部「最近播放记录」来自 `recentRecords`（最多 10 条，`playback/profile.go`）。
- 导航：`constants/consoleNavigation.ts` 是侧边栏、面包屑和 Ctrl+K 快速跳转共用的单一数据源。
- 路由冲突：`/console/playback-history` 已用作管理端旧书签重定向（跳到 `/console/playback?tab=history`），不能复用。

## 方案设计

### 1. 用户可见行为

**新增「播放记录」页**

- 侧边栏「我的 → 观影」分组新增「播放记录」，放在「播放排行榜」之后；路由为 `/console/my-playback`，所有登录用户可见。
- 页面上半部分是「正在播放」：
  - 列出当前用户的全部活跃播放会话（可能来自多台设备）；没有会话时只显示一行「当前没有正在播放的内容」。
  - 每条会话显示：片名（剧集显示为「剧名 SxxExx · 单集名」）、进度条与「已播放 / 总时长」、暂停状态、设备名、客户端名、播放方式（直接播放 / 直接串流 / 转码）、来源类型（本地硬盘 / 115 / Emby 原服）、**完整 IP**。
  - 每 10 秒自动刷新，并提供手动刷新按钮；不提供自动刷新开关。标签页隐藏时暂停刷新，重新可见时立即刷新一次，离开页面时停止。
  - 会话获取失败时，只在本区块显示失败提示和重试按钮，不影响历史区块。
- 页面下半部分是「历史记录」：支持关键词、日期范围筛选和分页；只在首次进入、改变筛选、翻页或手动刷新时加载，不自动刷新。列字段为片名、类型、播放时间、设备、客户端、播放时长。

**「我的画像」调整**

- 用户端去掉「最近播放记录」区块，在原位置附近提供「查看播放记录」入口，跳转到 `/console/my-playback`。
- 管理端「用户画像」继续展示最近播放记录，行为不变。

**必须保持不变**

- 管理端实时会话的字段、来源判定、10 秒刷新和开关保持不变。
- `/api/v1/admin/sessions`、`/api/v1/admin/playback-history`、`/api/v1/profile/analytics` 的请求与响应保持不变。

### 2. 数据与模型

> 本次不涉及数据模型变更。

### 3. 接口与边界

两个新接口都放在 `authenticated` 分组。当前用户身份只取自 JWT 上下文中的 `userID`，不读取请求中的任何用户参数。

**`GET /api/v1/profile/now-playing`**

- 响应：`{ "data": NowPlayingSession[] }`
- `NowPlayingSession`（用户端专用 DTO，不复用管理端 `ActiveSession`）：
  - `itemName`、`itemType`（`Movie` / `Episode` 等）、`seriesName`、`seasonNumber`、`episodeNumber`、`productionYear`
  - `positionTicks`、`runTimeTicks`、`isPaused`
  - `deviceName`、`clientName`
  - `playMethod`：`DirectPlay` / `DirectStream` / `Transcode`，未知值返回空字符串
  - `sourceType`：`local` / `p115` / `emby`（映射规则：`local` → `local`；`p115_transfer`、`p115_reuse` → `p115`；`emby_strm`、`emby_direct` 及兜底推断 → `emby`）
  - `remoteEndpoint`：Emby `RemoteEndPoint` 原值
- 不返回：会话 ID、设备 ID、Emby 用户 ID 与用户名、条目 ID、`Path`、`accountOwner`、`cacheHit`、应用版本。
- 用户未绑定 `emby_id` 时返回 `200` 与空 `data`。Emby 不可用时返回 `503`，前端按失败态展示。

**`GET /api/v1/profile/playback-history`**

- 请求：`keyword`、`startDate`、`endDate`、`page`、`pageSize`，校验与上限沿用 `PlaybackHistoryService`；请求中的 `userId`、`username` 不绑定、不生效。
- 后端固定使用当前登录用户 ID 调用现有历史服务，用户解析规则与 `/profile/analytics` 一致。
- 响应：`{ data, total, page, pageSize }`，`data` 项为 `itemName`、`itemType`、`playedAt`、`deviceName`、`clientName`、`playDuration`、`playDurationFormatted`（不返回 `userId`、`username`）。
- 错误映射沿用管理端历史接口：参数错误返回 `400`，Playback Reporting 不可用返回 `503`。

**服务层边界**

- 把「拉取 Emby 会话 → 补充 Gateway 来源 → 兜底推断」从 `handlers/session.go` 下沉到服务层，管理端和用户端共用；handler 只负责参数绑定、调用服务和拼装响应，符合 [API 开发约定](../../../reference/api-development-conventions.md)。
- 服务层给 Emby 会话列表加 **5 秒**进程内共享缓存（不缓存失败结果，并发请求合并为一次上游调用），避免多个用户同时打开页面时放大 Emby 请求。管理端也经过同一缓存，数据最多滞后 5 秒，小于其 10 秒刷新间隔。
- 用户端在服务层按 `UserId == users.emby_id` 过滤；不使用 Emby `ControllableByUserId` 参数，原因见合同。共享会话的 `AdditionalUsers` 不参与归属判定。

### 4. 关键流程

正在播放：

1. 前端进入页面后请求 `/profile/now-playing`，此后在页面可见期间每 10 秒请求一次。
2. 后端从 JWT 取得当前用户 ID，查询 `emby_id`；未绑定时直接返回空列表。
3. 服务层读取缓存或调用 Emby `GET /Sessions`，保留有 `NowPlayingItem` 且 `UserId` 匹配的会话。
4. 用这些会话的 `(UserId, DeviceId)` 批量查询 Redis 来源，未命中时按路径兜底推断，再映射为 `sourceType`。
5. 组装用户端 DTO 并返回，内部字段在服务层就裁掉。

播放历史：

1. 前端按筛选和分页条件请求 `/profile/playback-history`。
2. handler 用当前用户 ID 组装 `PlaybackHistoryRequest`，忽略请求中的用户参数，调用现有服务。
3. 把结果裁剪为用户端 DTO 后返回。

### 5. 失败路径与边界条件

- Emby 未配置、连接失败或返回非 `200`：`now-playing` 返回 `503`，不缓存失败；日志记录 `userId`、失败阶段和 HTTP 状态，不记录响应体和 API Key。
- Redis 来源查询失败：沿用管理端现有降级方式，用路径兜底推断，不让接口失败。
- 同一用户多设备同时播放：全部列出，按 `LastActivityDate` 倒序排列。
- `RunTimeTicks` 为 0 或缺失：只显示已播放时长，不画进度条。
- 用户在 Emby 侧被禁用或已过期：仍只返回 Emby 报告的会话，不额外推断。
- 安全边界：任何请求参数都不能让用户读到其他用户的会话或历史；`Path`、设备 ID、115 账号归属等字段不得出现在用户端响应中。

## 影响范围

- API：新增 2 个 authenticated 接口和用户端 DTO；会话组装下沉到服务层并增加短缓存；管理端 handler 改为调用该服务，响应不变。
- Web：新增 `views/console/MyPlaybackView.vue` 与路由 `/console/my-playback`；`consoleNavigation.ts` 与 TopBar 标题；`types/api.ts` 与 `api/console` 适配；`PlaybackProfileContent.vue` 增加是否展示最近播放记录的属性（默认展示，管理端不受影响），用户端画像传入不展示并加跳转入口。前端实现必须遵守 Ember 风格，设计与交互基线以 [Web 设计规范](../../../reference/web-design-guide.md) 为准，本次无偏离特例。
- Bot：无。
- 配置/部署：无新增配置。
- 文档：`docs/system-architecture.md`（前端目录、会话服务）、`docs/reference/api-endpoint-catalog.md`、`docs/reference/web-information-architecture.md`、`docs/plan/README.md`。

## 验证方式

### 编译/测试

- Go（工作目录 `services/api`）：`go test ./...`、`go vet ./...`、`go build ./...`
  - 会话服务：只返回 `emby_id` 匹配的播放中会话、排除空闲会话、未绑定时返回空列表、Emby 失败报错且不缓存、5 秒内复用缓存、`sourceType` 映射与兜底、未知 `PlayMethod` 容错、用户端 DTO 不含内部字段（序列化断言）。
  - 管理端 `/admin/sessions`：改造前先用特征测试锁住现有响应，改造后保持通过。
  - 用户端历史 handler：传入他人 `userId` / `username` 也只返回当前用户数据，错误码映射与管理端一致。
- Web（工作目录 `services/web`）：`npm run test`、`npm run build`
  - 「播放记录」页：会话渲染（剧集标题、进度、来源、IP）、空态、失败态与重试、10 秒轮询以及隐藏/恢复时的暂停与刷新、历史分页与筛选。
  - 画像：用户端不渲染最近播放记录并显示入口，管理端用户画像仍然渲染。
  - 导航：普通用户和管理员的「我的」分区都出现「播放记录」。
- 所有测试使用 fake 会话函数、fake Redis 来源存储与测试库，不请求真实 Emby。

### 验证结果

- [x] Go：`go build ./...`、`go vet ./...`、`go test ./...` 全部通过；会话服务与相关 handler 测试另以 `-race` 通过。
- [x] Web：`npm run test`（65 个文件通过、1 个跳过；467 项通过、3 项既有跳过），`npm run build`（含 `vue-tsc`）通过。
- [x] 上述测试均使用 fake 依赖，未请求真实 Emby。

### 手工验证（验收边界）

以下三项需在部署后用真实 Emby 账号执行，归档时未反馈结果，保留为验收边界，不能视为已通过：

- 用一个绑定账号在两台设备上同时播放，确认两条会话都显示，并能看到来源与 IP。
- 用另一个账号登录，确认看不到上述会话和历史。
- 打开管理端实时会话，确认展示和刷新行为与改造前一致。

## 实施结果

- 已完成：`internal/services/nowplaying` 会话服务（5 秒共享缓存、归属过滤、来源映射）；管理端 `/admin/sessions` 改为调用该服务且响应不变；`/profile/now-playing`、`/profile/playback-history` 两个接口及路由；Web `MyPlaybackView`、导航、画像入口与 `showRecentRecords`；Go 与 Vitest 测试；参考文档与架构文档同步。实现提交为 `4af32bf0`。
- 与方案正文的实现差异：
  - 历史区不单设刷新按钮，以「查询」重新加载（回到第 1 页），因设计规范不允许筛选区同时出现「查询」与「刷新」。
  - 非剧集标题附年份（如「沙丘 (2021)」），与管理端实时会话一致。
  - 正在播放获取失败时清空已显示会话，只显示失败态，避免把已结束的播放当成仍在进行。
  - 合同之外的 `playMethod` / `sourceType` 值按未知处理，不显示。

## 落地后文档处理

- 用户端新接口写入 `api-endpoint-catalog.md`，页面职责写入 `web-information-architecture.md` 与 `system-architecture.md`。
- 会话服务的缓存与归属过滤规则写入 `system-architecture.md`；Emby 协议边界继续以 [会话列表合同](../../../reference/emby-sessions-api-contract.md) 为准。
- 以上提炼已完成，现行事实以 `docs/system-architecture.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/web-information-architecture.md` 与 [会话列表合同](../../../reference/emby-sessions-api-contract.md) 为准；本文档只保留追溯价值，于 2026-12-09 归档至 `docs/archive/plan/console-admin/`。
