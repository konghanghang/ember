# Gateway 本地媒体源（硬盘优先）实施方案

> 状态：口径已确认，待开发
> 负责人：Ember
> 更新时间：2026-11-30

## 背景

部分部署同时保留两份相同媒体：下载整理后的本地实体文件（仍在做种），以及上传到 115 的网盘副本，后者通过 STRM 进入 Emby。两份都建成 Emby 媒体库时，同一作品会以两个条目出现在首页、搜索和排行榜中。

只保留 STRM 库可以消除重复，但当前链路下，没有个人 115 播放能力的用户回退 Emby 后，视频由 Emby 经 CloudDrive2 读取网盘。即使本地硬盘有同一文件，也不会被使用，网盘下载流量与起播等待都会增加。

Emby 的视频请求只携带 `ItemId + MediaSourceId`，文件路径由 Emby 按自身数据库解析，Gateway 无法让 Emby 改读另一个路径（见 [Emby 播放代理合同](../../reference/emby-playback-proxy-contract.md)）。要按用户决定数据来源，只能由 Gateway 在已有视频决策中直接提供本地文件。

## 目标

1. 对已通过 PlaybackInfo 证明的静态原文件请求，按“115 直链 → 本地硬盘 → Emby 回退”的顺序选择数据来源。
2. 本地命中时由 Gateway 只读打开本地文件，并通过标准库处理 Range、HEAD 和条件请求。
3. 本地未配置、未命中或校验失败时，行为与现状完全一致。
4. 每个视频请求仍只输出一条最终决策日志，并能区分本地命中和本地未命中的原因。

## 非目标

- 不改变 Emby 媒体库、STRM 内容、上游归档工具或 CloudDrive2 的配置与行为。
- 不让 Gateway 直接读取网盘挂载。本地未命中时仍交给 Emby，由 Emby 读取 STRM 目标。
- 不覆盖转码、转封装、HLS、字幕提取、媒体信息探测等非静态请求，这些继续由 Emby 处理。
- 不修改 Ember 默认用户策略。现状为禁止音视频转码、允许转封装，保持不变。
- 不负责删除 Emby 媒体库、清理本地文件或统计“只在本地、没有 STRM”的文件。这些属于部署运维步骤，不进入 Ember 代码。
- 不新增数据库表、Redis Key 或设置中心配置项。

## 当前事实

- 相关文档：[115 Cookie 直连播放端到端流程](../../reference/p115-playback-end-to-end-flow.md)、[Emby 播放代理合同](../../reference/emby-playback-proxy-contract.md)、[Emby–115 DirectPlay 总计划](./emby-115-direct-play-gateway.md)、[配置参考](../../reference/configuration-reference.md)。
- 视频决策入口：`services/api/internal/playbackgateway/video.go` 的 `serveVideo`。它依次检查请求形态（`Accelerated`）、PlaybackInfo 证明、原文件与容器一致性，再调用 `directplay.ResolveMediaPath`；成功时返回 `302`，其他非终止失败统一进入 `proxyVideoFallback`，由 Gateway 透明代理 Emby。
- 回退 Emby 时，视频字节已经由 Gateway 中转；Gateway 的 `http.Server` 未设置 `WriteTimeout`，不会截断长时间视频传输。
- 用户路由：`personal` 分组且未绑定个人账号时，DirectPlay 以 `personal_account_missing` 回退；`system` 分组使用管理员共享 playback。
- 现行合同明确写着“Gateway 不读取媒体文件，也不自行实现 Range、缓存或传输编码语义”（端到端流程第 1.2 节、第 2 节组件表）。本方案落地时需要正式修订这一条。
- Ember 默认 Emby 用户策略（`integrations/emby/emby.go`）禁止音频、视频转码，允许转封装，因此 Ember 管理用户的播放主要是直接播放。
- 官方 Compose 中的 Gateway 只挂载日志卷，没有任何媒体挂载。

## 方案设计

### 1. 用户可见行为

数据来源按下列顺序决定，每个请求只选一种：

| 顺序 | 条件 | 结果 |
| --- | --- | --- |
| 1 | DirectPlay 成功 | `302` 到 115，现有行为不变 |
| 2 | DirectPlay 未产生 `302` 且非终止失败（含未绑定个人账号、配额、Redis、Provider 失败），并且本地源命中 | Gateway 返回本地文件，状态码为 `200`、`206` 或 `416` |
| 3 | 本地源未启用或未命中 | 透明回退 Emby，现有行为不变 |

必须保持不变：

- 未配置本地源时，所有请求的结果、状态码、日志字段与现状一致。
- 安全拒绝（Token、身份、用户硬状态失败）和 DirectPlay 期间的取消或超时，仍按现有规则返回 `reject`、`499` 或 `504`，不尝试本地源。
- 请求形态不合格、没有合法证明、原文件或容器不匹配的请求，直接回退 Emby，不尝试本地源。本地读取只信任经过核验的 Emby MediaSource Path，绝不使用客户端提供的路径。
- 115 直链禁用（`directPlayService == nil`）时，本地源仍可独立生效。

### 2. 数据与模型

> 本次不涉及数据模型变更。

新增 Gateway 部署配置，读取方式与容器挂载保持一致，只从环境变量读取，不进入设置中心：

| 配置 | 含义 | 规则 |
| --- | --- | --- |
| `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` | Emby MediaSource Path 中可映射到本地的前缀，即 STRM 写入的播放路径根 | 绝对 POSIX 路径；不能是 `/`；不能包含 `..`、反斜杠或控制字符 |
| `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT` | Gateway 容器内本地媒体根目录（只读挂载） | 同上；启动时解析真实路径，必须是目录 |

- 两项都为空时，本地源关闭；只配置一项，或任一项非法时，Gateway 拒绝启动并输出固定错误码，避免误以为已经生效。
- 前缀与 115 source 的 `embyPathPrefix` 相互独立，不读取、不复用 115 账号配置。

### 3. 接口与边界

- 不新增或修改任何 HTTP 路由、Internal API 或客户端可见接口。
- 视频请求新增一种最终决策：`decision=local`，HTTP 状态码由标准库按 Range 决定。
- 本地映射规则：MediaSource Path 必须以“前缀 + `/`”开头，与前缀完全相等或只是字符串前缀相同（如 `/a/video2` 对前缀 `/a/video`）时不映射；去掉前缀得到相对路径，按 POSIX 规则清理后必须仍是相对路径且不以 `..` 开头；与本地根目录拼接后，解析符号链接得到的真实路径必须仍在本地根目录的真实路径内。
- 文件要求：只读打开；打开后对文件句柄做 `stat`，必须是普通文件，避免检查与打开之间被替换。PlaybackInfo 证明带有正数 Size 且与本地大小不一致时，视为不同版本，不使用本地文件。
- 响应：交给 `http.ServeContent`，由它处理 Range、多段 Range、HEAD、`If-Range` 和 `If-Modified-Since`。`Content-Type` 按已核验容器固定映射，未知容器时使用 `application/octet-stream`，不嗅探文件内容。设置 `Cache-Control: no-store`，不输出本地路径相关的响应头。
- 播放事件和租约：本地命中不创建或续期 115 Redis 租约，也不记录 115 会话关联。Playing、Progress、Stopped 继续透明转发 Emby，并按现有“回退播放活动”规则关联。

### 4. 关键流程

1. `serveVideo` 完成现有的身份、请求形态、证明和容器检查。
2. 调用 DirectPlay。返回 `302`、`reject` 或终止时，保持现有处理，流程结束。
3. DirectPlay 返回非终止失败或未启用时，按证明 Path 尝试本地映射与文件校验。
4. 命中则由本地文件提供响应，写一条 `decision=local` 日志，并记录此前 DirectPlay 未使用的原因。
5. 未命中则记录本地未命中原因，再进入现有 `proxyVideoFallback`。

### 5. 失败路径与边界条件

- 本地未命中时使用固定原因码：`local_disabled`、`local_not_mapped`、`local_path_invalid`、`local_outside_root`、`local_missing`、`local_not_regular`、`local_size_mismatch`、`local_open_failed`。随后回退 Emby，回退日志保留该原因码。
- 响应头发出后读取失败：无法再回退 Emby，中断连接并记录 `local_stream_interrupted`。客户端取消沿用现有 `playback_canceled`（`499`）语义，不记为故障。
- 本地文件在做种结束后被删除：后续请求自然变为 `local_missing` 并回退 Emby，无需通知 Gateway。
- 本地文件与网盘副本相对路径不一致（换版、改名、来自网盘整理入口）：本地未命中，回退 Emby，不做模糊匹配。
- 本地读取不经过 Emby 的视频数据通道。Emby `SimultaneousStreamLimit` 对这类请求是否仍然生效，与 115 `302` 一样“未证实”，不写成当前保证。
- 本地源只读、不缓存文件句柄、不预读，不引入新的后台任务。

## 已确认口径

以下两项于 2026-11-30 经用户确认：

1. **115 失败后先试本地**：115 因配额、风控、Redis 等原因未产生 `302` 时，先尝试本地，再回退 Emby。
2. **`system` 分组（管理员共享 115）保持现有路由**：先走共享 115，再走本地，最后回退 Emby。需要本地优先的分组可改为 `personal`，不需要改代码。

## 影响范围

- API：有。只涉及 Gateway：`playbackgateway` 视频决策、新增本地源组件、启动配置校验、决策日志字段。DirectPlay、账号、Redis 配额逻辑不改。
- Web：无。
- Bot：无。
- 配置与部署：有。新增两个 Gateway 环境变量；官方 Compose 不默认挂载媒体，部署者按 runbook 增加只读挂载，并确认容器内运行用户对目录和文件有读权限。
- 文档：有。修订端到端流程中“Gateway 不读取媒体文件”的合同、Emby 播放代理合同中的决策类型、配置参考 3.4、`docs/system-architecture.md` 中 Gateway 的职责描述，并在 runbook 中补充部署步骤。

## 验证方式

### 编译/测试

在 `services/api` 目录执行：

- `go test ./internal/playbackgateway/...`
- `go test ./...`
- `go vet ./...`
- `go build ./...`

需要新增的行为测试：

- 路径安全表格测试：前缀边界、`..`、绝对路径注入、控制字符、指向根目录外的符号链接、目录和特殊文件、大小不一致。
- 响应语义测试：完整 `200`、单段与多段 Range `206`、越界 `416`、HEAD、`If-Range`。
- 决策顺序测试：DirectPlay 成功时不读本地；`personal_account_missing` 时本地命中；本地未命中时回退 Emby 并保留原因码；拒绝、取消、超时时不读本地；未配置时与现状一致；没有证明或请求非静态时不读本地。
- 启动配置测试：两项都为空时关闭；只配置一项或配置非法时拒绝启动。
- 日志测试：`decision=local` 和本地未命中原因码字段完整，不输出 Token。

测试只使用临时目录和 fake DirectPlay，不访问 Emby、115 或 CloudDrive2。

### 手工验证

- 未配置本地源部署时，抽查播放日志与升级前一致。
- 未绑定 115 的用户播放本地存在的条目：日志为 `decision=local`，起播与拖动进度正常。
- 同一用户播放本地不存在的条目：回退 Emby，并记录 `local_missing`。
- 已绑定个人 115 的用户：仍为 `302`。
- 需要转封装的客户端（如 Emby Web）：仍由 Emby 处理。

## 落地后文档处理

- 本地源合同、决策顺序与原因码提炼到端到端流程和 Emby 播放代理合同，配置项写入配置参考。
- 部署步骤（只读挂载、权限、启用与回滚）写入 `docs/runbooks/`。
- 实施完成、验证收口后，本方案按[归档治理](../../reference/archive-governance.md)移入 `docs/archive/plan/architecture/`。
