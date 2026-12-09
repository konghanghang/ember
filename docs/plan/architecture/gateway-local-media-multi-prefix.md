# Gateway 本地媒体源多前缀映射实现方案

> 状态：草稿（待开发）
> 负责人：Ember
> 更新时间：2026-12-09

## 背景

当前 Gateway 本地媒体源（[归档方案](../../archive/plan/architecture/gateway-local-media-source.md)）通过 `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` 与 `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT` 把单个 Emby 路径前缀映射到本地根目录，经 `os.Root` 与 `sendfile` 直出并写入 Redis `SourceLocal` 播放来源标记。

实际部署中，Emby 媒体库可能同时包含两类均落地在同一本地磁盘目录的文件：

- 已归档到网盘挂载前缀、但本地磁盘仍保留副本的条目（如 `/mnt/cloudNAS/115lifetime/video/...`）；
- 尚未归档或永久存放在本地目录的条目（如 `/mnt/storage/video/...`）。

由于 `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` 目前仅接受单个路径前缀，第二类条目在 Gateway 侧会因 `local_not_mapped` 透明回退给 Emby 原服，导致：

1. 流量多经过一层 Emby 反代读取本地磁盘，未复用 Gateway 的 `sendfile` 直出链路；
2. Gateway 未写入 Redis `SourceLocal` 标记，正在播放回落到兜底推断：管理后台实时会话显示「Emby 原服」，用户端「播放记录」页同样显示「Emby 原服」，管理员和用户都无法区分该播放实际是读本地硬盘还是经网盘挂载中转。

## 目标

本方案要实现：

1. 扩展 `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` 支持逗号分隔的多个规范绝对 POSIX 路径前缀，全部映射到同一 `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT`。
2. 匹配任意已配置前缀的本地媒体均走现有 `os.Root` + `sendfile` 直出与 `decision=local` 诊断日志，并自动写入 Redis `SourceLocal` 标记，使管理后台实时会话准确显示「Gateway 本地硬盘直出」、用户端「播放记录」页的正在播放准确显示「本地硬盘」。
3. 完全向下兼容现有单前缀配置与全部路径安全边界（拒绝越界、符号链接逃逸、非普通文件、大小不匹配与非法前缀配置）。

## 非目标

本次明确不做：

- 多本地根目录（多个 `ROOT` 分别对应不同前缀的键值对映射）；当前仍固定为单 `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT`。
- 在管理后台设置中心新增数据库配置项或修改前端页面（仍通过 `ember-gateway` 环境变量配置，管理端与用户端正在播放均已具备 `local` 来源展示能力）。
- 修改 `services/api/internal/services/nowplaying/service.go` 的兜底推测逻辑，或为 Emby 原服回退伪造 `local` 来源标记。
- 新增数据库表、字段或 SQL migration。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：
  - [Gateway 本地媒体源（已归档）](../../archive/plan/architecture/gateway-local-media-source.md)
  - [系统架构](../../system-architecture.md)
  - [配置参考](../../reference/configuration-reference.md)
  - [部署指南](../../runbooks/deployment.md)
- 相关实现：
  - `services/api/internal/playbackgateway/local_media.go`：`localMediaConfig` 仅保存单个 `prefix string`，`loadLocalMediaConfig` 对整串执行 `validLocalMediaRootPath`，`relativePath` 仅执行一次 `strings.CutPrefix(mediaPath, source.prefix+"/")`。
  - `services/api/internal/playbackgateway/video_local.go`：`serveLocalMedia` 已负责 `sendfile` 直出、`decision=local` 日志与 Redis `SourceLocal` 来源上报。
  - `services/api/internal/services/nowplaying/service.go`：管理端 `/admin/sessions` 与用户端 `/profile/now-playing` 共用的会话服务，按 `(embyUserId, deviceId, itemId)` 读取 Redis 来源标记；未命中时 `inferFallbackSource` 按 `.strm` / `emby_direct` 兜底；用户端把 `local` 折叠为 `sourceType=local`。
  - `services/web/src/views/admin/SessionsView.vue`：已支持 `source.type === 'local'` 渲染为「Gateway 本地硬盘直出」。
  - `services/web/src/views/console/MyPlaybackView.vue`：已支持 `sourceType === 'local'` 渲染为「本地硬盘」。
- 现有限制：
  - 单前缀设计无法同时覆盖网盘映射前缀与本地目录前缀。

## 方案设计

### 1. 用户可见行为

- **新增能力**：部署者可在 `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` 中用英文逗号配置多个 Emby 媒体前缀（例如 `/mnt/cloudNAS/115lifetime/video,/mnt/storage/video`），统一映射到 `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT`（例如 `/mnt/storage/video`）。命中任一前缀且本地存在匹配普通文件时，Gateway 直接 `sendfile` 直出，管理端实时会话显示「Gateway 本地硬盘直出」，用户端正在播放显示「本地硬盘」。
- **保持不变**：
  - 单前缀配置写法与启动校验行为不变；
  - 两项环境变量均留空时仍保持关闭；
  - 115 直连优先/回退顺序、播放证明、身份门控、Token 撤销、文件大小校验、`os.Root` 沙箱与 `decision=local` 日志字段契约全部保持不变。

### 2. 数据与模型

> 本次不涉及数据模型变更，无需 SQL migration。

### 3. 接口与边界

- **环境变量契约（`PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX`）**：
  - 允许单个或多个以 `,` 分隔的规范绝对 POSIX 路径。
  - 启动期解析规则（fail-fast，任一项非法即返回 `ErrRuntimeLocalMediaConfigInvalid` 拒绝启动）：
    - 按 `,` 拆分后不允许出现空段（如首尾逗号、连续逗号 `,,`）或包含首尾空白字符；
    - 每一项都必须通过既有 `validLocalMediaRootPath` 校验（绝对路径、非 `/`、`path.Clean` 幂等、无反斜杠与控制字符）；
    - 禁止重复前缀，禁止配置存在嵌套包含关系的冲突前缀（如同时配置 `/mnt/video` 与 `/mnt/video/sub`），避免同一路径映射到两个歧义相对路径；
    - 设置合理数量上限（如最多 16 个前缀）。
- **前缀匹配语义**：
  - `localMediaSource.relativePath(mediaPath)` 先按既有逻辑校验 `mediaPath` 文本与绝对规范性，再按配置顺序（或按长度降序）依次检查 `strings.CutPrefix(mediaPath, prefix+"/")`，命中首个前缀后走既有 `fs.ValidPath` 与 `os.Root` 打开/大小复核流程；均未命中时仍返回 `local_not_mapped`。

### 4. 关键流程

1. `ember-gateway` 启动时由 `loadLocalMediaConfig` 解析 `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` 列表与 `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT`，校验全部前缀合法且无重复/嵌套冲突。
2. `openLocalMediaSource` 打开单个 `os.Root` 句柄并保存已校验的前缀切片。
3. 视频请求进入本地媒体判定时，`localMediaSource.open` 遍历前缀切片定位相对路径，经 `os.Root` 打开普通文件并校验 `expectedSize`。
4. 命中后由既有 `serveLocalMedia` 返回 `200`/`206`、写 `decision=local` 日志并上报 Redis `SourceLocal`，管理端实时会话与用户端正在播放经共用会话服务自动展示本地来源。

### 5. 失败路径与边界条件

- **配置包含空段、空白、重复或嵌套前缀**：启动期直接返回 `ErrRuntimeLocalMediaConfigInvalid`，不静默忽略部分前缀。
- **只配 `PREFIX` 或只配 `ROOT`**：维持现有 fail-fast 行为。
- **兄弟前缀误匹配**：继续强制追加 `"/"` 后再 `CutPrefix`，确保 `/mnt/storage/video2/...` 不会误匹配 `/mnt/storage/video`。
- **路径穿越与符号链接逃逸**：继续由 `path.Clean`、`fs.ValidPath` 与 `os.Root` 拒绝，任何前缀均不能越出 `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT`。
- **命中前缀但本地缺文件或大小不一致**：仍返回 `local_missing` / `local_size_mismatch`，透明回退 Emby 原服（或按现有分支继续 115）。

## 影响范围

- **API / Gateway（`services/api`）**：
  - `internal/playbackgateway/local_media.go`（多前缀配置结构、校验与匹配）
  - `internal/playbackgateway/local_media_test.go`（补充多前缀正常、去重/冲突/空段/越界回归测试）
- **Web**：无（`SessionsView.vue` 与 `MyPlaybackView.vue` 已支持 `local` 来源展示）
- **Bot**：无
- **配置 / 部署**：`PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` 向后兼容单前缀，需要多前缀时在部署 `.env` 中以逗号追加即可。
- **文档**：落地后同步更新 `docs/system-architecture.md`、`docs/reference/configuration-reference.md` 与 `docs/runbooks/deployment.md`。

## 验证方式

### 编译 / 测试

- `go -C services/api test -race -count=1 -skip 'Integration|PostgreSQL' ./internal/playbackgateway`
- `go -C services/api vet ./...`
- `go -C services/api build ./...`
- 重点单测覆盖：单前缀兼容、多前缀分别命中、兄弟前缀拒绝、空段/首尾逗号/空白/重复/嵌套前缀启动拒绝、各前缀下路径穿越与符号链接逃逸拒绝。

### 手工验证

- 在部署环境将 `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` 设为多前缀（如网盘前缀 + 本地盘前缀）并重启 `ember-gateway`；
- 分别播放网盘前缀（本地有副本）与本地盘前缀影片，确认两者均出现 `decision=local` 日志，管理后台实时会话均显示「Gateway 本地硬盘直出」，播放者本人在「播放记录」页的正在播放均显示「本地硬盘」（会话缓存最多滞后 5 秒）。

## 落地后文档处理

- 将多前缀语法与冲突校验规则同步至 `docs/reference/configuration-reference.md`、`docs/runbooks/deployment.md` 与 `docs/system-architecture.md`。
- 实现、单测与文档同步完成后，将本方案移入 `docs/archive/plan/architecture/gateway-local-media-multi-prefix.md` 并同步 `docs/plan/README.md`、`docs/archive/README.md` 与 `docs/proposals/plan-inventory.md`。
