# Gateway 115 直链冷启动耗时优化方案

> 状态：已完成（已归档）
> 负责人：Ember
> 更新时间：2026-12-08（阶段一、二、三及阶段三补项均已完成部署并经实机验证，收口归档）

## 背景

跨区域部署中，115 多步请求的串行往返、冷连接和源片段读取可能放大新片首次准备耗时。本方案启动时确认了以下瓶颈；下面的冗余调用描述属于实施前基线，当前实现见“当前事实”。

- **跨区域网络与冷建连抖动**：冷转存涉及多个串行 115 请求，DNS、TCP 与 TLS 的开销会叠加到同步准备阶段。
- **协议与编排链路存在确定的冗余往返**：
  - `InitRapidUpload` 每次调用均无条件请求 `GetUploadInfo`（首传与 challenge 重试各打 1 次）。
  - `challenge` 阶段的 `HashFileRange` 未复用 `preID` 阶段刚签发的源下载链接，重复调用 `GetDownloadURL`。
  - `directplay.Service` 在锁前与锁后无条件执行两次 `searchTarget`，在无并发竞争时多出 1 次完整外部往返。
  - `FindTargetFile` 首次未命中后固定等待 `500ms` 再轮询，直接增加半秒固定延迟。
- **起播前窗口未利用**：实施前未提供只读预热，源解析与 preID 读取均在同步路径执行。客户端 PlaybackInfo 可能早于或晚于视频 GET，协议不保证固定的提前窗口。

阶段一、二部署后的只读日志确认，冷连接与 CDN Range 读取仍可能占据较大准备开销，减少调用次数不能消除这些等待。排查时应分别对照 `connectionReused`、`dnsMs/connectMs/tlsMs/firstByteMs` 和 `sourceDownloadMs/rangeReadMs`；各字段可能包含嵌套阶段，不能直接相加后宣称节省时间。

实例的逐次播放时间、条目、线路和耗时明细保存在 Git 忽略的私有运维记录中；公开计划仅维护通用结论，不用不同文件或不同缓存条件的样本证明固定性能收益。

## 目标

本方案按投入产出比分为三个阶段推进：

1. **阶段一（115 专用出口代理与 DNS 优化）**：在管理后台设置中心新增 `P115_PROXY_URL`（仅作用于 115 专用连接池、加密存储、运行期热生效），降低外部 RTT 与冷建连抖动，且不误伤 Emby 源站与内网流量；收益依实际线路验证，不承诺固定起播时延。
2. **阶段二（代码层冗余往返裁剪）**：减少 UploadInfo、源取链和无竞争目标查重的重复请求，缩短首次可见性轮询间隔；以实际调用计数和同条件耗时验证收益。
3. **阶段三（异步只读预热 + 连接池保活）**：利用 `PlaybackInfo` 到视频流请求之间的窗口异步执行源文件解析与 `preID` 读取，顺带建好 115 接口与 CDN 连接；同时将 115 专用连接池空闲超时由 `90s` 延长到 `5m`，在不提前消耗转存配额的前提下压缩用户点击播放后的同步等待。

## 非目标

本次明确不做：

- 不改变 115 账号池路由、播放租约、并发流限制与转存配额扣减语义。
- 不在 `PlaybackInfo` 阶段触发 `InitRapidUpload` 等任何写操作或提前占用转存配额。
- 不为 `.iso` 等 Emby 标记不支持直链的片源或 HLS 转码路由强行接入 115 直链。
- 不破坏现有 `direct_play_redirect` / `direct_play_fallback` 的结构化诊断字段与错误分类语义。
- 不引入新的数据库表、字段或 SQL migration。

## 当前事实

以当前代码和现行文档为准：

- 相关文档：
  - `docs/archive/plan/architecture/emby-115-direct-play-gateway.md`
  - `docs/archive/plan/architecture/gateway-read-path-optimization.md`
- 相关服务与模块：
  - 传输层与代理：`services/api/internal/integrations/p115/cookie_transport.go`
  - 115 Cookie 适配器：`services/api/internal/integrations/p115/cookie_http_adapter.go`
  - 直链与转存编排：`services/api/internal/services/directplay/service.go`
  - `PlaybackInfo` 观测入口：`services/api/internal/playbackgateway/playback_info.go`
- 当前行为（业务基线 `34b07f72`，已包含于 `v2.5.0`）：
  - 115 专用连接池启用 HTTP Keep-Alive（`MaxIdleConns=64`、`MaxIdleConnsPerHost=16`、`IdleConnTimeout=5m`），代理只读取后台 `P115_PROXY_URL`，不读取环境变量代理。
  - `InitRapidUpload` 复用 UploadInfo 缓存与并发合并；`HashFileRange` 短期复用源签名链接，保留过期失效与单次重签边界。
  - `FindTargetFile` 使用 `150ms → 300ms → 500ms` 退避，保持总预算；单 Gateway 下仅在锁等待或目标代际变化时做锁内二次查重。
  - Gateway 在客户端 PlaybackInfo 成功发布普通播放凭证后投递预热；`WarmSource` 的源账号只读、缓存共享、并发和后台让路机制已实现。
  - 对显式起播但 `SupportsDirectPlay=false` 的本地源（排除光盘镜像与流媒体清单），Gateway 在成功发布客户端观察后已可复用已保留意图投递只读预热，同时不创建普通播放凭证；后续按需 GET 取得有效 proof 后再进入正式播放（已随 `2cf9215c` / `e85754f3` 合入并部署验证通过）。
- 现有限制：
  - 115 协议层多步强依赖串行状态，单次 RTT 过高时，任何多余往返都会线性放大首播延迟。

## 方案设计

### 1. 用户可见行为

- **保持不变**：
  - 播放接口协议、状态码（`302` 直链 / 回退 Emby）、播放租约、并发限制、转存配额记账、失败回退策略全部保持不变。
  - 缓存命中时的拖拽与续播仍走现有缓存路径（`5~10ms`）。
  - Emby 源站反代与回退流量、容器健康检查与数据库/Redis 连接均不受 `P115_PROXY_URL` 影响。
- **变化**：
  - 管理员可在管理后台设置中心（`媒体集成` 分组）配置或清空 `P115_PROXY_URL`（115 出口代理地址），保存后 `ember-api` 与 `ember-gateway` 运行期热生效，无需重启容器。
  - 通过减少重复请求和有条件的提前读取，降低首次准备的同步工作量；真实首帧与时延收益须独立验证。
  - 阶段三引入只读预热：合格客户端 PlaybackInfo 后，网关在后台对源账号做源解析与 preID 读取，不访问播放账号、不转存、不扣配额；能否减少后续等待取决于触发时序、缓存匹配和后台准入。
  - 115 专用连接池空闲连接保留时间由 `90s` 延长到 `5m`。

### 2. 数据与模型

> 本次不涉及数据模型变更，无需 SQL migration。

- 阶段一复用现有 `settings` 表与 `ConfigService` 短缓存机制，新增配置键 `P115_PROXY_URL`：
  - 分组：`ConfigGroupMedia`（`媒体集成`）
  - 类型：`ConfigValueSecret`（`Sensitive: true`，`is_encrypted=true` 加密存储，支持含账密的代理 URL 且不向前端/日志回显明文凭证）
  - 默认值：空字符串（留空表示 115 流量直连；115 连接池不读取 `HTTP(S)_PROXY` 环境变量，此前依赖环境变量代理的部署须改为后台配置，升级说明见 `docs/reference/configuration-reference.md`）
  - 校验规则：允许留空（清空恢复直连）；非空时仅允许绝对 URL，协议限定 `http`、`https`、`socks5`、`socks5h`，必须包含合法主机名与端口，禁止换行/控制字符/空白与非空路径片段冲突。
- 阶段二/三仅涉及进程内短期缓存与固定常量（预热并发上限、去重窗口、预算、连接池空闲超时），不新增配置项。

### 3. 接口与边界

- 对外 Emby 兼容路由、Internal API 与 Bot 命令均无契约变更。
- 管理后台设置中心接口复用现有 `/api/v1/admin/configs` 与 `PUT /api/v1/admin/configs/:key`（支持清空 `P115_PROXY_URL` 恢复直连），不新增独立 CRUD 接口。
- 前端实现约束（阶段一）：
  - 前端实现必须遵守 Ember 风格；设计与交互基线以 `docs/reference/web-design-guide.md` 为准。
  - 复用 `SettingsView.vue` 既有配置中心表单渲染与脱敏输入交互；若 `ConfigValueSecret` 尚不支持留空清空恢复直连，仅补充最小可逆交互（不新增额外页面或解释性大段文案）。
- 内部接口边界调整：
  - `config.ConfigService`（阶段一）：
    - 新增 `P115ProxyURLKey = "P115_PROXY_URL"` 及运行期短缓存读取方法 `P115ProxyURL(ctx)`，供 `ember-api` 与 `ember-gateway` 复用同一配置源。
  - `p115` 传输层（阶段一）：
    - `cookie_transport.go` 通过 `SetCookieProxyProvider(ProxyURLProvider)` 注入运行期代理地址读取器，`ProxyURLProvider` 签名为 `func(ctx context.Context) (string, error)`（返回空字符串表示直连），由 115 专用 `http.Transport.Proxy` 在每次请求时调用；仅作用于 115 专用连接池，完全隔离 `playbackgateway/transport.go`（Emby 连接池）。未绑定读取器时 115 请求直连，不读取 `HTTP(S)_PROXY` 环境变量。
    - 当运行期检测到 `P115_PROXY_URL` 值发生变化（新增、切换或清空）时，主动调用 `CloseIdleConnections()` 释放旧空闲连接，确保后续请求立即切到新出口或直连。
  - `p115.CookieHTTPAdapter` 内部维护进程内轻量缓存（阶段二）：
    - `UploadInfo` 缓存：Key 为 `(accountID, cookieFingerprint)`，TTL `15~30m`，遇鉴权拒绝或上传协议错误时主动失效；仅在秒传请求尚未发出（载荷/请求构建失败）或 `ErrCredentialRejected` 时允许单次刷新重试，请求已发出后的响应阶段协议错误只失效、不重发写入。
    - 源 `DownloadURL` 短期缓存（或 `HashFileRange` 支持复用同一转存任务内的签名下载链接）：Key 为 `(accountID, pickCode, userAgent)`，过期时间严格遵守 URL 自带 `t` 过期时间减去安全余量（如 `30s`），且仅限同进程源站 Range 读取复用；遇 `403` / 过期错误时失效并回退重签一次。
  - `directplay.Service` 锁机制边界（阶段二）：
    - 单文件锁 `Acquire` 返回是否经历等待或锁代际（generation）变化；仅在发生锁等待或同一 `(playbackAccountID, sha1, size, targetParentID)` 在锁前查询后有过写完成记录时，才在 `resolveUnderLock` 中执行二次 `searchTarget`。
  - `PlaybackGateway` → `directplay.Service`（阶段三）：
    - `directplay.Service` 新增非阻塞只读预热入口 `WarmSource(SourceWarmRequest{Path})`，返回是否已受理；Gateway 通过可选接口断言调用，未实现该接口的 `DirectPlayService` 不受影响。
    - `p115account.Service` 新增 `PeekActiveCredentialByRole`：仅普通读取 `active` 账号，不进入事务、不租用冷却期半开探测；非 `active` 时返回 `ErrAccountUnavailable`。
  - `p115` 传输层（阶段三）：`cookieTransportIdleConnTimeout` 由 `90s` 调整为 `5m`，TCP Keep-Alive（`30s`）不变。

### 4. 关键流程

#### 阶段一：管理后台 115 专用出口代理与宿主机 DNS 优化

1. **后台配置与加密存储**：管理员在管理后台「设置中心 → 媒体集成」填写 `P115_PROXY_URL`（如 `http://...` 或 `socks5h://...`）并保存；后端校验合法性后加密写入 `settings` 表并失效本地缓存；清空保存即恢复直连。
2. **115 连接池热切换**：
   - `ember-api` 与 `ember-gateway` 启动装配期将 `ConfigService.P115ProxyURL` 绑定到 `p115` 专用连接池；
   - 每次 115 请求按短缓存读取当前代理 URL；若配置与上次生效值不同，立即触发 `CloseIdleConnections()` 并记录脱敏变更日志（仅含 `scheme` 与 `host:port`，绝不输出用户名、密码或查询参数）；
   - Emby 转发连接池保持直连，不受 `P115_PROXY_URL` 影响。
3. **宿主机 DNS 缓存**：检查宿主机 DNS 解析链路，启用本地缓存（或固定低延迟递归 DNS），消除直连场景下单次解析超过 1 秒的抖动（启用 HTTP / `socks5h` 代理时，115 域名解析由代理出口侧完成）。
4. **验证基准**：对比开启代理前后 `[P115]` 日志中的 `dnsMs`、`connectMs`、`tlsMs`、`firstByteMs` 与 `directPlayMs`，并确认 Emby 列表与回退延迟无劣化。

#### 阶段二：代码层冗余往返裁剪（4 项独立可拆提交）

1. **`GetUploadInfo` 进程内缓存**（预计省 `~460~500ms`，砍 2 次请求）：
   - `InitRapidUpload` 优先命中内存缓存的 `UploadInfo`；缓存未命中时走单飞（singleflight）拉取。
   - 当 Cookie 变更（指纹变化）或 `InitRapidUpload` 返回凭证/协议失效错误时，清理缓存并按既有重试/失败语义处理。
2. **`challenge` 复用 `preID` 阶段源 `DownloadURL`**（预计省 `~350~400ms`，砍 1 次请求）：
   - 在 `HashFileRange`（或 `CookieHTTPAdapter` 内部）为源站 Range 读取增加短期签名 URL 复用；`preID` 刚签发的源链接在 `challenge` 阶段直接复用，省去第二次 `GetDownloadURL` 并提高 CDN 连接复用率。
   - 若 CDN 返回 `403` / 签名失效，自动失效缓存并重新签发一次再读取。
3. **无并发竞争时跳过锁内二次 `targetSearch`**（预计省 `~270~540ms`，砍 1 次请求）：
   - 锁前 `searchTarget` 未命中后，记录当前目标键的本地完成代际号再获取内容锁。
   - 加锁后若 `waited == false` 且代际号未变化，直接跳过锁内二次 `targetSearch`，进入转存授权与任务创建流程；若发生过锁等待或代际变化，保持原二次查询逻辑以确保不重复转存。
4. **`FindTargetFile` 渐进退避轮询**（预计省 `~350ms`）：
   - 将 `targetVisibilityPollInterval` 由固定 `500ms` 调整为渐进退避序列（例如 `150ms → 300ms → 500ms`，后续封顶 `500ms`），总超时仍保持 `10s` 与上下文取消语义不变。

#### 阶段三：基于 `PlaybackInfo` 的异步只读预热与连接池保活

1. **触发**：Gateway 在 `PlaybackInfo` 响应成功写入播放凭证（`proofAccepted=true`）后，对本次响应最多前 `2` 个已接受的 MediaSource 路径调用 `WarmSource`；调用不阻塞、不改变响应字节与状态码。
2. **受理与去重**（均为进程内固定常量）：
   - 全局并发上限 `2`，满额时直接丢弃（不排队），记 Debug 日志 `reason=busy`；
   - 同一路径正在预热或在去重窗口内已预热时丢弃：预热写入或命中 preID 后，去重截止取该 `preIDCache` 条目的实际过期时间（不晚于缓存失效）；未映射路径 `10m`；其余跳过与失败 `1m`；
   - 预热使用脱离客户端请求的独立预算 `20s`。
3. **执行步骤（全部只读，仅源账号）**：
   1. `LoadEnabledSourceLocation` + 路径映射；未命中 115 映射前缀时跳过（`reason=path_not_mapped`）。
   2. `PeekActiveCredentialByRole(source)`；源账号非 `active`（冷却、限流、风控、凭证失效）时跳过（`reason=account_not_active`），不租用半开探测。
   3. 源账号由所有用户共享 Adapter 的按 UID 数据面令牌桶（默认 `2 rps / burst 4 / MaxWait 2s`），一次预热约消耗 `3` 个令牌（`source_parent`、`source_list`、`download_url`）。预热开始前要求该 UID 令牌桶已补满且无人排队（`CookieHTTPAdapter.DataPlaneIdle`，只推算不消耗令牌）；此后预热 context 带后台优先级（`p115.WithBackgroundDataPlane`），**每次**数据面请求只原子取现成令牌，令牌不足或已有正式请求排队时立即返回 `ErrDataPlaneBusy`（属 `ErrDataPlaneQueueLimited`，不回写健康），绝不进入普通等待队列。以上任一让路均记 `reason=data_plane_busy`。
      - 源目录共享单飞由预热发起时继承后台优先级；正式请求加入后整次共享读取降为普通优先级，剩余翻页与列表正常排队；正式请求全部取消离开、只剩预热且读取未完成时，取消并移除这次共享读取（已进入普通 FIFO 的请求随之出队、令牌归还），剩余预热立即以 `ErrDataPlaneBusy` 让路结束，后续正式请求新建读取；若加入时共享读取已因后台让路失败，正式请求以自身优先级重读一次，不把让路错误当作起播失败。
   4. `ResolveFileByPath`（沿用源目录读取预算与共享读取单飞），校验源文件身份。
   5. `sourcePreID`：与真实起播共用 `preIDCache` 与单飞；命中缓存则不再读取，未命中时读取源文件前 `128KB` 并写入缓存，同时填充 Adapter 的源 `DownloadURL` 短期复用缓存。
4. **严格约束**：
   - 不加载或路由播放账号、不查目标、不调用 `GetUploadInfo` / `InitRapidUpload`、不预占或提交转存配额、不写转存任务表、不创建或续租播放租约。
   - 预热成功与失败均**不回写** 115 账号运行期健康，也不写入源失败退避；真实起播仍按原链路独立判断。
   - 预热无法判断目标是否已存在（目标属于按用户路由的播放账号），因此已转存影片也会被预热；由并发上限与去重窗口约束额外请求量（每个文件每 `10m` 最多约 `4` 次源账号只读请求）。
5. **日志**：每次执行结束输出一条 `[DirectPlay] code=source_warm_finished result=<warmed|cached|skipped|failed> reason=<...> sourceResolveMs=<n> preIDMs=<n> durationMs=<n>`，不输出 Cookie、签名 URL 或源文件哈希。
6. **连接池保活**：115 专用连接池空闲超时由 `90s` 延长到 `5m`，使间隔数分钟内的连续起播继续复用热连接。代理节点或 115 端是否会提前关闭空闲连接**未证实**，以上线后 `connectionReused` 观测为准；提前关闭的空闲连接由 Go `http.Transport` 读循环发现并剔除。

#### 阶段三补项：Infuse 显式起播意图预热（已完成并实机验证）

**事实与缺口**：已观察到客户端 JSON POST 含合法 `IsPlayback=true`，Emby 成功响应的本地源因 `SupportsDirectPlay=false` 被记为 `direct_play_unsupported`，现有意图桥接保留该起播意图。当前预热依赖普通 proof 写入，因此这条分支没有 `playback_source_warm_requested` 或 `source_warm_finished`。客户端能力字段不一致的外部原因仍未证实，不通过修改 Emby 响应解决。

**拟改边界**：

- 成功发布本次客户端观察后，预热候选可同时来自正常接受的 proof 和现有逻辑已验证、保留的显式起播意图；没有普通 proof 时，意图分支仍可投递只读预热。发布被较新响应取代时不投递。
- 新分支复用现有起播字段唯一性、身份、条目、选定媒体源和本地路径校验；不从任意响应 Path 提取候选，不扩大 ISO、远程媒体或 HLS 路由支持。正常 proof 的预热行为保持。
- 两类候选统一按路径去重、单次最多两个；复用 `WarmSource` 的映射、active 源账号、全局并发、独立预算、实际缓存截止和逐次让路，不新增配置、额外 Emby 补查或常驻任务。
- 预热不创建普通播放凭证，不伪造或延长起播许可。`SupportsDirectPlay=false` 的响应仍不具备直链资格；实际转存继续要求后续独立有效 proof、锁内准入、配额和租约校验。
- 已在正式起播中的源读取继续按现有共享和让路规则处理；晚到预热不能抢占正式请求，也不被统计为已提前完成读取。

**验证与收口**：

- mock 完整客户端 POST → 意图保留 → 预热投递链路：新分支确实被调用，普通 proof 仍为空，原响应字节与状态保持；后续独立 proof 才能进入现有播放准入。
- 覆盖新分支无明确起播、重复/非法字段、身份或选源错配、远程/不支持媒体、上游失败、响应过大/无法解码、旧发布失效时不预热；回归正常 proof、两类候选跨集合去重和总量上限。
- 分别覆盖 POST 先于视频 GET，以及视频 GET 已开始后 POST 才返回两种时序；复验共享读取、等待者取消、后台忙时让路和失败不发布缓存。
- 获得部署与真实验证授权后，对照预热投递/完成和正式请求的 `preIDCache=hit|miss`、`preIDWait`、实际 Provider 调用计数及 `directPlayMs`；匹配文件身份与缓存条件后再比较，不仅凭时间相邻关联并发日志。
- `preIDWait` 表示等待共享读取，不能当作全部等待已消除；没有提前窗口时不承诺缩短首次同步耗时。若持续观察到视频 GET 先到，后续评估聚焦冷连接、CDN 读取与目标复核，不扩大为无条件详情预取。

实施主记录仅维护于本计划；[客户端兼容主计划](./gateway-client-compatibility.md#infuse-显式起播意图预热回归本地实现与回归已完成待部署验收)记录跨客户端回归边界。代码、单测、`-race`、日志合同及架构/参考文档已随 `2cf9215c` / `e85754f3` 收口，并于 2026-12-08 部署后完成 Infuse 首次冷转存实机验证，现已归档。

### 5. 失败路径与边界条件

- **代理配置误伤内网流量与敏感信息泄露**：`P115_PROXY_URL` 仅绑定到 `p115` 专用连接池，绝不修改全局 `http.DefaultTransport` 或 Emby 转发连接池；代理账密加密存库，日志与错误消息严禁输出原始代理 URL 或账密。
- **代理不可达或运行期读取配置异常**：fail-closed 范围为 `P115_PROXY_URL` 读取失败（含数据库读取失败、解密失败）与持久值不是合法代理 URL 两类；此时本次 115 请求直接失败并回退 Emby，不静默直连、不绕过管理员配置的代理，错误只含固定原因码、不含原始 URL 或账密。该类故障使用独立哨兵 `ErrProxyConfigUnavailable`（同时满足 `ErrProviderUnavailable` 以复用回退映射），属于本地配置故障，不回写 115 账号运行期健康。代理节点本身不可达属于网络故障，按现有 `ErrProviderUnavailable` 处理并回退 Emby。未配置或配置为空时直连，不属于 fail-closed 范围。
- **`UploadInfo` 缓存陈旧**：若账号 Cookie 更新或服务端 `userkey` 轮换，缓存必须通过 Cookie 指纹自动隔离，并在遇到 `ErrCredentialRejected` / 协议错误 / 秒传业务拒绝时清除缓存；为避免重复写入，响应阶段协议错误不重发秒传请求。
- **源 `DownloadURL` 提前失效**：`challenge` 复用源链接遇 CDN `403` 或过期时，只允许自动刷新 1 次，避免死循环；刷新后仍失败则按原 `challenge_failed` 路径回退 Emby。
- **跳过二次 `targetSearch` 的并发正确性**：Gateway 只支持单副本部署，这是跳过锁内二次 `targetSearch` 的前提（代际记录只在进程内，多副本时其他进程刚完成的转存无法被感知）；在此前提下，仅在无锁等待、无代际变更时才可跳过，一旦发生锁等待或进程内存在同目标完成记录，必须重新查询目标。部署约束见 `docs/runbooks/deployment.md`。
- **只读预热触发 115 限流/风控**：预热使用固定并发上限 `2`、满额丢弃与路径去重窗口，且仅在源账号数据面令牌桶空闲时执行；源账号非 `active`（含限流冷却与风控冷却）时直接跳过，不租用半开探测，不回写账号健康，绝不阻塞真实起播请求。
- **预热与起播并发**：预热与起播共用 `preIDCache` 单飞，起播时若预热仍在读取则等待其结果（记 `preIDWait`）；预热失败不写缓存，起播按原路径重新读取。
- **延长空闲超时的副作用**：空闲连接若被中间设备静默丢弃，复用时可能在请求阶段失败；TCP Keep-Alive `30s` 维持 NAT 映射并探测死连接，失败仍按原有 `provider_unavailable` 回退 Emby。
- **兼容性约束**：不改变现有单测中对外暴露的诊断日志字段与失败分类；新增缓存命中/跳过信息仅补充字段，不删除已有字段。

## 影响范围

- **API（`services/api`）**：
  - `internal/config/config.go` 及测试（阶段一：新增 `P115_PROXY_URL` 配置定义、校验、短缓存读取）
  - `internal/integrations/p115/cookie_transport.go` 及测试（阶段一：115 专用连接池运行期代理切换与空闲连接清理）
  - `internal/app/`、`internal/playbackgateway/runtime.go`（阶段一：启动装配期将 `P115ProxyURL` 绑定至 `p115` 传输层）
  - `internal/integrations/p115/cookie_http_adapter.go`（阶段二：`UploadInfo` 缓存、源 `DownloadURL` 复用、`FindTargetFile` 渐进退避）
  - `internal/services/directplay/service.go` 及锁模块（阶段二：无竞争跳过二次 `targetSearch`）；`internal/services/directplay/source_warm.go`（阶段三：只读预热入口）
  - `internal/services/p115account/service.go`、`store.go`（阶段三：`PeekActiveCredentialByRole` / `GetActiveRuntimeByRole`）
  - `internal/playbackgateway/playback_info.go`（阶段三：异步投递只读预热）
  - `internal/integrations/p115/cookie_transport.go`（阶段三：空闲超时 `5m`）；`account_limiter.go`（阶段三：`DataPlaneIdle` 只读空闲检查）
  - 对应单元测试文件（`config/*_test.go`、`cookie_*_test.go`、`service_test.go`、`directplay/source_warm_test.go`、`playbackgateway/playback_source_warm_test.go`、`p115account/runtime_health_test.go`、`p115account/store_acquire_test.go`）
- **Web（`services/web`）**：
  - 阶段一：`views/admin/SettingsView.vue` 及对应测试（复用设置中心 `媒体集成` 分组渲染 `P115_PROXY_URL`，确认加密项支持清空恢复直连）
- **Bot**：无
- **配置/部署**：
  - 阶段一：宿主机 DNS 缓存检查（如走直连）；`P115_PROXY_URL` 通过管理后台设置中心下发，无需修改 `docker-compose.yml`。
  - 阶段三：不新增配置项、环境变量或 migration；预热参数为代码常量，随镜像发布生效。
- **文档**：
  - 同步更新 `docs/system-architecture.md` 与 `docs/reference/configuration-reference.md`（新增 `P115_PROXY_URL` 配置说明与 115 数据面缓存策略）。

## 当前进度

- **已完成项**：
  - 完成跨区冷启动耗时基线拆解与代码路径核对，形成三阶段优化方案并落位 `docs/plan/architecture/`。
  - 阶段一本地实现与前后端单元测试完成：
    - 设置中心新增 `P115_PROXY_URL`（`ConfigGroupMedia`，加密存储、留空恢复直连、`http`/`https`/`socks5`/`socks5h` 校验、5 秒短缓存读取）。
    - `p115` 专用连接池实现运行期代理热切换与 `CloseIdleConnections()` 空闲连接清理，日志仅输出脱敏协议与主机端口；`ember-api` 与 `ember-gateway` 均已装配绑定，完全隔离 Emby 转发连接池。
    - 管理后台 `SettingsView.vue` 支持可留空敏感项一键「清空」恢复直连，并补齐前端单元测试。
  - 阶段二本地实现与单元测试完成：
    - `CookieHTTPAdapter.InitRapidUpload` 进程内 `UploadInfo` 缓存与单飞合并（TTL `20m`，按凭证指纹隔离，共享拉取保留调用方 trace 且不受单个调用方取消影响；遇鉴权/协议异常自动失效，仅请求未发出或鉴权拒绝时单次刷新重试）。
    - `CookieHTTPAdapter.HashFileRange` 源 `DownloadURL` 短期复用（严格遵守 `ExpiresAt - 30s` 安全余量与 `5m` 上限，遇 CDN `401/403/410` 自动失效并单次重签回退）。
    - `CookieHTTPAdapter.FindTargetFile` 渐进退避轮询（`150ms → 300ms → 500ms`，后续封顶 `500ms`，保留总超时与取消语义）。
    - `directplay.Service` 无锁竞争且无本地代际变更时跳过锁内二次 `targetSearch`，发生锁等待或同目标写入代际变化时保留二次回查。
  - 阶段三基础实现、单元测试与部署完成；阶段三补项（Infuse 显式起播意图预热入口）已随 `2cf9215c` / `e85754f3` 完成代码、`-race`、日志合同测试、部署及实机验证：
    - `directplay.Service.WarmSource` 只读预热（并发 `2` 满额丢弃、去重截止对齐 preID 缓存过期 / 失败 `1m`、独立预算 `20s`、源账号数据面非空闲时让路），与起播共用 `preIDCache` 单飞，不回写健康。
    - `p115.CookieHTTPAdapter.DataPlaneIdle`：按 UID 推算令牌桶是否已满且无排队，不消耗令牌。
    - `p115.WithBackgroundDataPlane` / `ErrDataPlaneBusy`：后台请求逐次原子取现成令牌、忙时立即让路；源目录共享单飞在有正式请求时按普通优先级执行，最后一个正式请求离开时放弃该次读取并让剩余预热让路，让路失败时正式请求重读一次。
    - 采集白名单接纳 `source_warm_finished`、`source_warm_dropped`、`playback_source_warm_requested` 固定字段，跨语言合同新增预热日志 producer。
    - `p115account.Service.PeekActiveCredentialByRole` 与 `GetActiveRuntimeByRole` 只读加载 active 账号，不租用半开探测。
    - Gateway 在 `PlaybackInfo` 成功发布后对普通凭证及已保留显式起播意图（排除 `iso`/`bdmv`/`m3u8`/`mpd`/`m4s`）统一去重投递预热（最多 `2` 个路径），未实现预热接口时不受影响；已补齐意图预热、负向边界、跨集合去重/上限与旧发布取代不预热的单元测试与 `-race` 回归。
    - 115 专用连接池空闲超时 `90s → 5m`。
- **实机验证与收口**：
  - 2026-12-08 部署 `e85754f3` 后经受控 Infuse 首次冷转存实机验证：`SupportsDirectPlay=false` 显式起播分支正确触发 `playback_transfer_intent_retained`、`playback_info_proof_rejected` 与 `playback_source_warm_requested accepted=true`；后台预热完成 `source_warm_finished result=warmed`；正式冷转存 `302` 命中 `preIDCache=hit`（零 `preIDWait`）、`targetSearchCalls=1`、复用了源 `DownloadURL`，后续续拉命中双缓存且停止后正常撤销许可（具体实例日志流水留在私有运维记录中）。
  - 代理线路与直连的同条件长期性能对比保留为日常运维观测边界，不作为本方案阻塞项。
- **归档状态**：已于 2026-12-08 迁入 `docs/archive/plan/architecture/gateway-direct-play-latency-optimization.md`，仅保留历史追溯价值。

## 验证方式

### 编译与单元测试（所有测试必须 mock 115 外部依赖）

在 `services/api` 目录下执行：

- `go test ./internal/config/... ./internal/integrations/p115/... ./internal/services/directplay/... ./internal/playbackgateway/...`
- `go test ./...`
- `go vet ./...`
- `go build ./...`

在 `services/web` 目录下执行（阶段一涉及设置中心前端交互时）：

- `npm run test`
- `npm run build`

核心新增/更新测试用例覆盖：
1. （阶段一，已覆盖）`P115_PROXY_URL` 合法/非法 URL 校验与错误不泄露（`config/p115_proxy_url_test.go`）；加密存储读取、空值直连与 5 秒缓存（同文件）；配置切换时 `CloseIdleConnections` 触发与脱敏日志、未绑定/空配置不读环境变量代理、代理配置故障哨兵穿透观测层（`p115/cookie_transport_test.go`）；代理配置故障不回写账号健康（`directplay/file_failure_test.go`）；Gateway 装配期绑定代理读取器、Emby 连接池与全局默认连接池不受 115 代理影响（`playbackgateway/p115_proxy_binding_test.go`）；设置中心「清空」二次确认与取消（`SettingsView.spec.ts`）。
2. （阶段二，已覆盖）`UploadInfo` 缓存命中、Cookie 变更与 TTL 过期重拉、响应阶段协议错误只失效不重发、重试条件判定、单飞并发合并、单个调用方取消不影响共享拉取、全部等待方离开后取消且不写缓存（`p115/cookie_upload_info_cache_test.go`）。`ErrCredentialRejected` 重试仅有判定函数单测，秒传端点目前没有可触发该错误的 fake 响应路径。
3. （阶段二）`HashFileRange` 连续读取同一源文件的 `preID` 与 `challenge` 时仅调用 1 次 `GetDownloadURL`，以及 CDN 返回 `403`/过期时的单次重签回退。
4. （阶段二）无锁竞争跳过二次 `targetSearch`；存在并发锁等待或同目标写入后仍执行二次 `targetSearch` 且不重复转存。
5. （阶段二）`FindTargetFile` 渐进退避间隔序列、总超时上限与上下文取消行为。
6. （阶段三）`WarmSource` 只调用源账号只读接口并填充 `preIDCache`、不触发转存/不扣配额/不回写健康；并发满额丢弃、路径去重窗口、源账号非 `active`、数据面繁忙与未映射路径跳过（`directplay/source_warm_test.go`）；令牌桶空闲判定不消耗令牌、后台请求忙时让路不排队及预热开始后正式请求到达（`p115/account_limiter_test.go`）；共享源目录读取的优先级升级、让路重试，以及正式请求取消时下一次请求「尚未入队 / 已入队」两种时序下的放弃与出队（`p115/cookie_source_flight_test.go`）；命中缓存的去重不晚于 preID 过期（`directplay/source_warm_test.go`）；预热日志经真实 Python 过滤保留固定字段（`make test-gateway-contract`、`scripts/gateway-capture/tests`）；`PeekActiveCredentialByRole` 非 `active` 不探测（`p115account`）；Gateway 在 `PlaybackInfo` 凭证写入后投递预热、未实现预热接口时不受影响（`playbackgateway`）；115 连接池空闲超时常量（`p115/cookie_transport_test.go`）。

### 上线后观测验证（只读日志对比）

通过网关 `[PlaybackGateway]` 与 `[P115]` 结构化日志对比优化前后同一指标：
- `directPlayMs`（冷启动总耗时）
- `rapidUploadCalls` / `cookie_get` 次数（确认 `GetUploadInfo` 缓存生效）
- `challengeMs` 中 `sourceDownloadMs`（确认 `download_url` 复用生效）
- `targetSearchCalls`（无并发时从 `2` 降至 `1`）
- `targetVerifyMs`（确认首次未命中后的等待耗时下降）
- `dnsMs` / `connectMs` / `tlsMs`（确认代理与 DNS 优化生效）
- `source_warm_finished` 的 `result` 分布，以及预热后首播的 `preIDCache=hit` 与 `connectionReused=true` 比例（确认阶段三生效）

## 落地后文档处理

- 已将 115 缓存边界、退避策略、只读预热（含显式起播意图分支）与代理配置说明同步至 `docs/system-architecture.md`、`docs/reference/configuration-reference.md` 与 `docs/reference/p115-playback-end-to-end-flow.md`。
- 已迁入 `docs/archive/plan/architecture/gateway-direct-play-latency-optimization.md` 并同步更新 `docs/plan/README.md`、`docs/archive/README.md`、`docs/proposals/plan-inventory.md` 与 `docs/proposals/README.md`。
