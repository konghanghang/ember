# Emby 4.9 系列播放代理 API 合同

本文档记录 Ember 播放网关依赖的 Emby 原生认证、播放信息、原始视频流、字幕和播放会话接口。目标是为后续 115 直连播放提供版本化证据，禁止根据客户端表现或其他 Emby 版本经验猜测协议。

## 1. 适用范围与证据等级

当前协议基线与运行兼容范围：

| 组件 | 版本 | 证据 | 结论 |
| --- | --- | --- | --- |
| 协议证据基线 | `4.9.3.0 Release` | Emby.SDK 提交 `6ee0155063bc85578196489926359a8f37419502` | 本文列出的 method、path 和 DTO 字段以该提交为主要出处 |
| Gateway 运行兼容范围 | `>= 4.9.0.0 && < 4.10.0.0` | 官方 `4.9.0.70` 至 `4.9.5.0` 的 9 个稳定 SDK Tag 对当前使用的 12 个 path 及核心 DTO 做过语义比对 | 四段数字版本落在该半开区间即可启动；`4.9.3.0` 不是唯一允许版本 |
| 目标 Emby Server | 已确认当前范围 | 2026-08-23 Gateway 生产启动日志确认 `4.9.3.0` 与非空 ServerId；同一实例的 `GET /System/Info/Public` 已确认无登录返回 `PublicSystemInfo`。2026-08-31 真实浏览器确认完整 Web 资源、语言/Branding/Public users、query 登录、Primary/Backdrop 与 WebSocket OPEN | 已确认本计划使用的目标版本、公开发现、Web 登录前资源、认证和图片/WebSocket Surface；未扩展到 Quick Connect 等非目标认证 |
| Infuse 客户端行为 | 已确认当前范围 | 2026-08-23 本地实测确认 `Infuse-Direct/8.5` 使用根 API path、`X-Emby-Authorization: MediaBrowser ...`，认证成功响应为 `deflate` JSON，并在登录后通过同一 Header 的非空 `Token` 字段请求普通资源。2026-08-29/31 Infuse `8.5.2` 已确认按需 PlaybackInfo、`Size=0` proof、source 映射、首次/复用 `302`、权威 Emby fallback `206`、外挂/内嵌字幕和 Playing/Progress/Stopped `204` | gzip、115 CDN 完整响应头/Range/全文件字节仍未完成目标环境取证，不影响通用代理合同结论 |

证据等级：

- **固定版本源码确认**：由 Emby `4.9.3.0` SDK OpenAPI 直接证明。
- **4.9 系列兼容确认**：官方 9 个稳定 `4.9` SDK Tag 中，Gateway 当前依赖的 12 个 path 以及 `SystemInfo`、`AuthenticationResult`、`UserDto`、`PlaybackInfoResponse`、`MediaSourceInfo` 核心字段保持一致。
- **HTTP 传输要求**：由 HTTP 标准和反向代理边界决定，但仍需客户端合同测试锁定。
- **受控生产日志确认**：只证明日志中可直接观察到的 method、path、状态、客户端标识和 Gateway 分支，不扩展推断未记录的 Header 或后续请求行为。
- **未实机确认**：OpenAPI 允许该用法，但尚未在目标 Emby 与 Infuse 组合上验证。

固定版本证据：

- [Emby.SDK 4.9.3.0 OpenAPI](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json)
- [Emby.SDK 4.9.5.0 OpenAPI](https://github.com/MediaBrowser/Emby.SDK/blob/4.9.5.0/Resources/OpenApi/openapi_v3.json)
- [Emby.SDK 官方 Tags](https://github.com/MediaBrowser/Emby.SDK/tags)
- [Emby.SDK 4.9.3.0 User Authentication](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Documentation/doc/restapi/User-Authentication.html)
- [Emby.SDK 4.9.3.0 Password Authenticator](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/SampleCode/RestApi/Emby.ApiClient/Emby.ApiClient/Client/Authentication/EmbyPasswordAuthenticator.cs)
- [Emby.SDK 4.9.3.0 SystemInfoPublic](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Documentation/reference/RestAPI/SystemService/getSystemInfoPublic.html)
- [Emby.SDK 4.9.3.0 GET PlaybackInfo 客户端合同](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/SampleCode/RestApi/Emby.ApiClient/Emby.ApiClient/Api/MediaInfoServiceApi.cs#L45-L82)
- [Emby 官方 Web 播放器 DirectStreamUrl 选择逻辑](https://github.com/MediaBrowser/emby-webcomponents/blob/69877ad3319a7b422d0e1f8289dc5ca234c4040d/playback/playbackmanager.js#L2644-L2668)
- [Ember Playback Reporting 合同](./playback-reporting-api-contract.md)
- [Emby Gateway 客户端兼容矩阵](./emby-client-compatibility-matrix.md)

## 2. 网关职责与信任边界

播放网关位于 Emby 客户端与 Emby Server 之间：

```text
Emby 客户端
	  -> Ember Playback Gateway
	       -> 普通 Emby API、字幕、播放进度：透明转发到 Emby Server
	       -> 视频流：先做本地身份门控，再尝试 115 加速
	            -> 加速成功：返回 115 直链 302
	            -> 不适用或失败：透明转发权威请求到 Emby Server
```

边界约束：

- 网关必须成为公网唯一 Emby 入口；原始 Emby Server 只允许内网或受控运维访问。
- 已通过 Token 门控的普通接口默认透明转发，不做猜测式改写；未认证 public bootstrap 路由必须先完成同版本合同核对，再加入显式 allowlist。
- 网关不得使用客户端提交的 `UserId` 作为最终身份依据，必须由 Emby AccessToken 映射到 Ember 用户。
- 视频字节在 302 成功后由客户端直接向 115 CDN 请求；115 不适用或失败时，按普通反向代理链路由 Emby 返回客户端，Gateway 不读取或提供媒体文件。
- Emby 正常代理播放是基线能力，115 直连是可选加速；合法 Principal 不能因为没有 115 条件、路径未映射或 Provider 故障而失去正常播放能力。
- 网关不得记录 AccessToken、完整 115 直链、Cookie 或其他可复用凭证。

### 2.1 客户端 root path 与上游 base path

固定 `4.9.3.0` OpenAPI 把 server base 声明为 `http://emby.media/emby`，同时把 operation path 声明为 `/System/Info/Public`、`/Users/AuthenticateByName`、`/Items/{Id}/PlaybackInfo`、`/Videos/{Id}/stream` 等根路径。9 个稳定 `4.9` SDK Tag 的顶层 family 只有 `Parties` 在 `4.9.1.90` 及之后新增，其余保持一致；Gateway 使用这 9 个版本的并集。生产 Infuse `8.5` 已确认直接请求根 `/System/Info/Public`，因此 Gateway 固定以下兼容边界：

| 客户端 path | Gateway 内部/上游 path | 处理 |
| --- | --- | --- |
| 固定 OpenAPI 顶层 API family 的根路径，例如 `/System/...` | `/emby/System/...` | 先规范化，再执行同一路由分类和门控 |
| 已带 `/emby/...` | 保持单一 `/emby/...` | 兼容历史客户端地址，不重复添加前缀 |
| 精确重复 `/emby/emby/...` | 不转发 | 返回空体 `400` 并记录固定 `request_path_invalid` |
| `GET/HEAD /`、`/favicon.ico`、`/web` 页面和静态资源 | 不做 API 规范化 | 进入独立 Web Surface，由后台数据库开关控制并在 5 秒内同步；包括单层 `/web/strings/{locale}.json` 语言资源 |
| 固定 `GET /web/ConfigurationPage(s)`、`strings`、`stringset` | `/emby/web/...` | 只对精确 OpenAPI 路径继续按受保护 Emby API 处理；`/web/strings/{locale}.json` 是目标 Web 已确认的静态资源特例，其他尾斜杠和深层变体不继承匿名权限 |
| 精确 `GET/HEAD /emby/Branding/Css.css` | 保持 `/emby/Branding/Css.css` | 目标 Web 登录前匿名请求；Gateway 不要求本地 Token，由上游决定最终状态，不放宽 root 或其他 Branding 路径 |
| 根 WebSocket Upgrade | 保持 `/` | 使用固定 query Token 合同并继续执行本地身份门控，不受 Web UI 开关影响 |
| 其他未知 Surface | 不做 API 规范化 | 继续受保护并失败关闭 |

规范化只改 `URL.Path`，必须保留 method、query、Header 和 body。存在 alternate escaping 的请求不能通过 root 规范化继承认证、bootstrap、PlaybackInfo 或视频特殊处理；大小写、尾斜杠和额外层级同样不能放宽精确路由。

### 2.2 启动期上游身份核对

协议基线 `4.9.3.0` OpenAPI 声明：

```http
GET /emby/System/Info
X-Emby-Token: <admin-api-key>
```

成功响应是 `SystemInfo`，当前启动边界只读取：

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `Id` | `string` | 固定当前上游 ServerId，并传给 `EmbyTokenService` |
| `Version` | `string` | 必须是四段数字版本，且满足 `>= 4.9.0.0 && < 4.10.0.0` |
| `ServerName` | `string` | 可选的脱敏启动诊断，不参与身份判断 |

运行要求：

- Gateway 只能在身份核对成功后进入监听状态；不能使用第一次任意登录响应静默定义 ServerId。
- `Id` 必须非空且满足长度/控制字符边界；`Version` 必须精确由四段无符号十进制数组成并落在 `[4.9.0.0, 4.10.0.0)`，前导零、后缀、空白、缺段或多段全部拒绝；`ServerName` 可空但必须有界。
- 上游重定向、非 `200`、非 JSON、响应超过 `256 KiB`、字段缺失、版本不符、超时或取消全部失败关闭。
- API Key 只存在于请求 Header，禁止进入错误、日志、响应、指标或持久化；上游 URL 和完整响应体同样不得进入错误或日志。
- 自动化只使用 fake Emby；目标实例完成显式只读验证前，仍不能宣称其版本、ServerId 和运行行为已确认。

### 2.3 上游连接池与图片缓存

Gateway 缺省为 Emby 构造独立的标准 HTTP Transport：全局 / 每主机最多保留 `128/32` 个空闲连接，空闲期限 `90s`，建连与 TLS 握手分别最多 `5s`，保留环境代理、证书校验、HTTP/2 和 Keep-Alive。不设视频总请求时限或每主机活跃连接硬上限。身份核对、普通代理和内部 PlaybackInfo 共用该池；构造失败、Runtime 关闭或运行退出时只清理自有池和依赖，调用方显式注入的 Transport 不被关闭。

图片缓存只包装普通代理的 Transport，内部 PlaybackInfo 使用原始 Transport。它不改变现有精确匿名图片范围；受保护图片每次先执行当前 Token / Principal / 用户资格门控，缓存命中不能绕过撤销或过期。匿名和受保护表示分别隔离，上游 URL、完整 query、身份与请求 Header 以摘要参与键，保留尺寸、质量、格式、tag、索引和内容协商差异，不保存明文凭据。

- 仅现有精确图片 GET 可填充缓存；HEAD 只读取新鲜 GET 的元数据且正文为空，未命中直接透传。
- 最多 `256` 条、总正文 `32 MiB`、单体 `2 MiB`、响应元数据 `16 KiB`；新鲜期最多 `5m`，固定保留最多 `10m`，时钟回退失效。只接受合适的 `200 image/*`，不保留 `Set-Cookie`、Trailer、分段响应、`private/no-store`、未知或非法缓存策略和 `Vary:*`。
- 按 `Cache-Control`、`Expires`、`Date/Age` 计算 HTTP 新鲜度，包含上游读取耗时；无明确新鲜度时只保留可用 ETag / Last-Modified 的表示并逐次重验。内部过期 GET 的 `304` 更新安全元数据后复用原 `200` 正文，不把内部 304 发给无条件客户端。HTTP 日期按协议在边界解析，不引入业务时区。
- 客户端条件请求、Range / If-Range、强制重验的 `no-cache` / `max-age=0` / `Pragma: no-cache`、带正文或 Upgrade 的请求一律透明旁路。强制重验请求不加入普通在途读取，不用缓存结果替代上游验证。
- 相同可缓存读取可合并，每个等待者独立取消；最后一个退出时取消上游，不发布已取消代次。最多 `16` 个在途键、每键 `64` 位等待者，达到上限旁路；按单体上限计算，受控候选正文最多约 `32 MiB`，不包含读取缓冲扩容和透明代理本身的内存。不可缓存响应（包括重验 304 新增 Cookie 或改为私有策略）仅交给一位等待者，其余各自透传，避免共享 Cookie 或未知响应。
- 超大或读取失败时按原顺序重放已读字节、错误和剩余流；不使用过期图片兜底。图片 miss / 重验不调用 DirectPlay，也不创建 115 文件；普通视频、字幕和 API 不进入此缓存。

Debug `image_cache_result` 只记录内部 requestId 和 `outcome=hit|filled|bypass|error`；生产自有池初始化记录 `emby_transport_ready` 的固定容量与超时，不输出上游地址或凭据。自动化与后续真实收益验证见[只读路径优化计划](../archive/plan/architecture/gateway-read-path-optimization.md)。

## 3. 用户认证合同

### 3.1 用户名密码认证

```http
POST /emby/Users/AuthenticateByName
Content-Type: application/json

{
  "Username": "example",
  "Pw": "<password>"
}
```

`4.9.3.0` OpenAPI 的请求模型是 `AuthenticateUserByName`，成功响应是 `Authentication.AuthenticationResult`：

| 字段 | 类型 | 网关用途 |
| --- | --- | --- |
| `User` | `UserDto` | 读取 `User.Id`，映射 Ember `users.emby_id` |
| `SessionInfo` | `SessionInfo` | 保留给 Emby 客户端，不作为 Ember 身份真相源 |
| `AccessToken` | `string` | 计算不可逆哈希后建立 Token 到 Ember 用户映射 |
| `ServerId` | `string` | 识别目标 Emby Server，避免跨 Server Token 混用 |

官方 SDK 示范以下应用授权头；这些是客户端请求形态证据，不是 Gateway 自行拒绝登录的白名单。Header 名允许二选一：

```http
Authorization: Emby UserId="", Client="Infuse", Device="iPhone", DeviceId="device-id", Version="version", Token=""
```

或：

```http
X-Emby-Authorization: Emby UserId="", Client="Infuse", Device="iPhone", DeviceId="device-id", Version="version", Token=""
```

目标 Infuse `8.5` 的实际认证请求使用：

```http
X-Emby-Authorization: MediaBrowser UserId="", Client="Infuse", Device="...", DeviceId="...", Version="8.5", Token=""
```

目标 Emby Web `4.9.3.0` 的 2026-08-30 实际认证请求没有上述应用头，而是在精确认证路径携带以下 query 应用元数据：

```http
POST /emby/Users/AuthenticateByName?X-Emby-Client=Emby+Web&X-Emby-Device-Name=Google+Chrome+macOS&X-Emby-Device-Id=<device-id>&X-Emby-Client-Version=4.9.3.0&X-Emby-Language=zh-cn
```

当前认证边界（2026-09-21 官方合同复核）：

- 固定 OpenAPI 的 `POST /Users/AuthenticateByName` 声明 `Username/Pw` 请求及 JSON/XML `AuthenticationResult` 成功响应；官方认证文档规定由 Emby 的 `200` 与 `4xx/5xx` 表示认证结果。SDK 的应用头示例不能推导为服务端对未知字段、重复元数据或额外 Token 的完整拒绝规则。
- 精确认证路由原样转发请求 method、query、Header、body，由 Emby 判定格式、凭据和最终状态。缺失/未知/不完整元数据、多个载体或旧 Token 不再触发 Gateway 本地登录 `401`；这不表示 Emby 一定接受这些请求，也不扩展 Quick Connect、PIN 等路由。
- 有界、唯一载体的元数据解析仅作为可选审计 fallback；非 Token 字段接受 quoted-string 或 HTTP auth-param 的无引号 token 形式，解析失败只记录 Debug `authentication_metadata_unavailable` 与固定原因，不阻断请求，不记录原值。
- 登录后身份检查独立读取 Token，不再要求 `Client/Device/DeviceId/Version` 齐全。非身份字段允许缺失、空值、扩展字段和重复值；仍要求可无歧义读取 Token 的有界 quoted-string。多个应用头、重复逻辑 Token、冲突 Token、未知 scheme 或不可解析结构继续失败关闭，避免本地资格检查和 Emby 实际身份不一致。
- 本地 Token 候选解析接受三个应用头中的 `Emby`/`MediaBrowser` grammar，scheme 按 [RFC 9110 §11.1](https://www.rfc-editor.org/rfc/rfc9110.html#section-11.1) 大小写不敏感识别。仅 scheme 比较忽略大小写，Token 原字节、quoted-string、字段长度、重复及冲突检查保持；脱敏日志使用相同识别规则并只输出固定 scheme 分类。`Authorization: MediaBrowser` 的目标 Emby/Yamby 行为仍未证实，候选解析不等于替上游认证成功。
- 2026-09-29 本地 Gateway 启动日志确认目标为 `4.9.3.0`；Yamby 登录返回 `200` 且记录映射，随后携直接 Token 的 `/emby/System/Info` 被本地拒绝，新增诊断定位到 `expected_quote field=user_id offset=12`。这证明客户端 UserId 值并非以双引号开始，不能据此推断其原值。[RFC 9110 §11.2](https://www.rfc-editor.org/rfc/rfc9110.html#section-11.2) 允许 auth-param 值为 token 或 quoted-string；当前修补让非 Token 元数据接受 §5.6.2 的有界 tchar 形式，不跳过字段、不重写 Header，Token 的 quoted-string 与冲突检查保留。同日修补后，本地 Yamby 实际请求确认登录、SystemInfo、Views、Items、Resume 和 Latest 均返回 `200`，未再出现本地认证解析错误或 `401`；这一结果证明当前登录和列表链路；图片仍被 Web 关闭策略返回 `404`，作为独立已知问题保留。用户确认播放此前正常，本次按要求不复验。提交前补齐登录后请求、Token 冲突保护和脱敏诊断的 mock 回归。
- Debug 下，应用头身份语法解析失败额外输出一条 `application_header_parse_failed`，与 `request_completed` 共用 `requestId`，包含 route、最终状态、固定原因码、字段类别、从零开始的字节偏移和字符类别。无具体位置的头部级错误使用 `offset=-1`；未知字段名统一为 `other`，不记录字段名原文、字段值或原始字符。诊断与准入共用解析器，不放宽语法或 Token 冲突检查；认证路由出现此日志仍可透传上游 `200`，不能仅凭解析日志认定登录被拒绝。
- Debug 下，登录请求在代理实际读取 body 时最多旁路保留 `16 KiB`，以 `authentication_request_shape` 记录固定媒体类型、body 完整性及 `Username/Pw/Password` 的存在、空值和类型状态；不提前读取、不修改字节或原始 Read/Close 错误，不记录字段值、字段长度或摘要。未读完、读取失败、超限、压缩及非 JSON body 只记录固定状态。`authentication_upstream_response` 记录实际取得的上游 HTTP 状态，两条日志以 `requestId` 关联；字段非空不能证明凭据正确，上游 `401` 也不能单独证明密码错误。

网关处理要求：

1. 登录请求与上游响应透明转发，保留状态、普通 Header、压缩与原始正文。
2. 仅在上游 `200` 后，从有界 JSON/XML 旁路副本提取 `User.Id`、`AccessToken`、`ServerId` 建立身份映射，不能使用请求携带的旧 Token 建立映射。
3. `SessionInfo.DeviceId/Client` 优先作为设备和客户端审计字段；缺失或越界时使用安全解析的请求元数据，无可用值时允许为空。它们不参与身份真相判断。
4. `ServerId` 必须匹配启动期上游身份；映射仍通过 `users.emby_id` 绑定用户，并受既有硬停用、到期及撤销语义约束。
5. 使用从 `CONFIG_ENCRYPTION_KEY` 按 `emby-access-token` purpose 派生的密钥计算 HMAC-SHA256；数据库只保存 32 字节摘要，不保存明文。
6. 解码/映射失败不篡改 Emby 响应，未映射 Token 的后续受保护请求仍失败关闭；短期 CDN 链接不保证可以立即撤销。

认证响应传输边界：

- 按响应 Content-Type 读取 `application/json`、`application/xml`（兼容 `text/xml`）；非 XML 或缺失/错误 Content-Type 保留既有 JSON 旁路行为。XML 只接受单一 `AuthenticationResult` 根和完整文档，不解析外部实体、不访问网络；错误根、截断、额外根及正文超限均不建立映射。该能力有 fake 合同测试，未做目标 Emby XML 实机验证。

- 目标 Emby/Infuse 实测组合返回 `Content-Encoding: deflate`；2026-08-30 目标 Emby Web `4.9.3.0` 登录成功响应实测返回 `Content-Encoding: br`、`Content-Type: application/json; charset=utf-8` 和 `Content-Length: 1302`。旧 Gateway 将 `br` 归为 `encoding_unsupported`，仍向浏览器透明返回上游 `200`，但没有建立 Token 映射，随后 Sessions Capabilities、UserSettings 与 WebSocket 均因 `token_rejected` 在本地返回 `401`。
- Gateway 的旁路检查白名单为 `identity`、`gzip`、`deflate` 和 `br`；必须原样保留响应 Header 和字节，只解码 Token 映射使用的旁路副本。gzip 是 fake 合同覆盖的兼容能力，不代表目标环境已返回 gzip。
- `gzip` 使用标准 gzip 格式，`deflate` 同时兼容 zlib-wrapped 和 legacy raw DEFLATE，`br` 使用 Brotli 数据流；编码响应读取与解码后 JSON/XML 都受 `1 MiB` 上限约束，防止压缩炸弹。
- 无效 gzip/deflate/br、解码后超限或白名单外 Content-Encoding 不能改写 Emby 成功响应，只是不建立映射，并记录固定 `contentEncoding + reasonCode + errorType`；禁止输出响应体、AccessToken 或原始 Header 值。

### 3.2 登录前 bootstrap

固定 `4.9.3.0` User Authentication 文档与 2026-08-30 目标 Emby Web 请求日志共同确认以下登录前调用；证据差异见表后边界说明：

| Method | Path | 用途 | 首期网关处理 |
| --- | --- | --- | --- |
| `GET` | `/System/Info/Public` 或 `/emby/System/Info/Public` | Infuse 登录前读取服务器公开信息 | 不做本地鉴权，规范化后透明转发并由 Emby 决定响应 |
| `GET` | `/emby/Users/Public` | 获取允许显示在登录页的公开用户 | 无 Token 或携有效 Token 时由网关直接返回 `200 []`（`Cache-Control: no-store`），不向上游透传，防止枚举用户名；携非法或冲突 Token 时仍本地拒绝 `401` |
| `GET`, `HEAD` | `/emby/Users/{Id}/Images/{Type}` | 可选公开用户头像 | 精确路径无 Token 时直接转发；携 Token 时保留本地资格检查 |
| `GET`, `HEAD` | `/emby/Branding/Css.css` | Web 登录前加载自定义 CSS | 精确路径不做本地 Token 门控，透明转发并由 Emby 决定响应 |
| `GET` | `/emby/Branding/Configuration` | Web 登录前读取自定义 CSS 与登录免责声明配置 | 要求目标 Web 的严格 query 应用元数据，并受 Web Surface 开关控制后透明转发 |
| `GET`, `HEAD` | `/web/strings/{locale}.json` | Web 登录前加载单层语言资源 | 进入 Web Surface；locale 文件名必须有界且只含字母、数字、`-`、`_` 并以 `.json` 结尾 |

边界：

- 公开用户和无 Index 用户头像是官方认证文档明确描述的登录前接口，无 Token 时不要求本地元数据；携带 Token 时仍校验映射、用户资格和撤销，非法/歧义身份不能按匿名处理。精确 `GET System/Info/Public`、`GET/HEAD /emby/Branding/Css.css` 保持既有公开策略；Branding Configuration 仍受严格 Web query 元数据和 Web 开关控制。
- query 应用元数据不属于 Token。AuthenticateByName 只做可选旁路采集，public users/公开头像不以其完整性决定准入；Branding Configuration 的既有 Web Surface 分类仍要求四个有界必填字段及可选语言字段。原始 query 不改写，普通 API/视频/WebSocket 不能仅凭元数据取得身份。
- public 用户头像只放行文档明确引用的无 `Index` 形态；上传、删除、`/Delete`、带额外 path segment 或其他用户接口仍受 Token 门控。
- `System/Info/Public` 固定参考页标记 `Requires authentication as user`，但 2026-08-23 两份运行证据推翻了这一生成标记：Infuse `8.5` 在取得用户 Token 前不带可解析应用头请求该路径；同一目标 Emby `4.9.3.0` 的精确接口在无登录请求下直接返回 `PublicSystemInfo`。Gateway 因此只对这个精确 `GET` 取消本地应用头和 Token 门控，保留原始 Header 并让 Emby 响应保持权威；其他匿名路径没有扩大。
- 固定 SDK 将 `/Users/Public`、`/Branding/Css.css`、`/Branding/Configuration` 和精确 `/web/strings` 标记为 `Requires authentication as user`，但目标 Web 在登录前分别使用 query 应用元数据或完全匿名请求。2026-08-30 目标日志已确认 query 形态的 `/Users/Public` 经 Gateway 获得上游 `200`；同一目标 Web 随后对 `/Branding/Configuration` 和 `AuthenticateByName` 使用相同 query 元数据，两者分别被旧 Gateway 以 `token_missing` 和 `application_header_invalid` 在 `0ms` 内本地拒绝。当前只按这些目标日志收窄精确载体/路径并让 Emby 保持响应权威；后两条修复后的上游状态仍标记“未验证”。服务器发现、Quick Connect 和其他登录前路径继续失败关闭。

### 3.3 Token 哈希映射与本地撤销

`emby_access_tokens` 是 Emby 身份到 Ember 用户的桥接，不是新的 Token，也不代替 Emby 验证：

- 映射主键语义为 `ServerId + HMAC-SHA256(AccessToken)`；同一 Server/Token 重复认证必须幂等 upsert。
- 认证响应的 `ServerId` 必须与网关启动期版本化核对得到的当前上游 ServerId 一致；请求参数或第一次任意登录响应不能静默定义网关身份。
- `tokenHash` 使用 `BYTEA(32)`，不进入 JSON、日志、错误、指标 label 或管理页面；数据库摘要不能作为 Emby Token 重放。
- `embyUserId` 必须等于当前 `users.emby_id`，`userId` 外键指向 Ember 用户；客户端提交的 `UserId`、`DeviceId` 和客户端名称都不能替代这一身份绑定。
- `deviceId/clientName` 只作为设备归组和审计元数据。一个用户允许多个 Token；一个设备可能因重复登录存在多个活动 Token。
- 受保护请求按 [客户端兼容矩阵](./emby-client-compatibility-matrix.md) 收集直接 Token Header、应用头 Token 和固定 query aliases，非空候选须逐字节相同。非身份元数据缺失/扩展不触发拒绝；重复身份来源、空直接 Token、冲突、未知 scheme、非法 quoted-string 仍失败关闭。任意 Bearer、Quick Connect 和插件 Token 不作为 Gateway 身份来源。
- `lastSeenAt` 只在成功通过映射和用户资格检查后更新，并至少按 5 分钟窗口限频，避免 `HEAD`、Range 和预加载制造逐请求数据库写入。
- Infuse 扫库中的 `context.Canceled` 返回固定 `499/token_request_canceled`，deadline 返回 `504/token_request_deadline_exceeded`，不再伪装成数据库不可用；只有 driver 保证未发送到 PostgreSQL 的幂等读失败才重试一次，最终存储错误记录固定原因与连接池统计。

Ember 本地撤销固定三种粒度：

| 操作 | 匹配范围 | 语义 |
| --- | --- | --- |
| 单 Token 撤销 | `serverId + tokenHash` | 只使一次登录失效 |
| 单设备撤销 | `serverId + userId + deviceId` 下全部未撤销映射 | 强制该设备重新登录，不影响其他设备 |
| 用户全部撤销 | `userId` 下全部未撤销映射 | 使该用户所有设备重新登录 |

撤销使用 `revokedAt + revokedReason + revokedBy` 软删除并保留审计，不直接删除行。固定原因至少包括 `manual_token_logout`、`manual_device_logout`、`manual_user_logout`、`user_disabled`、`emby_disabled`、`emby_access_disabled`、`emby_unbound`、`user_deleted` 和 `security_revoke`。

状态边界：

- 到期、套餐不允许、并发已满和设备策略拒绝属于动态资格失败，不写 `revokedAt`；续期或策略恢复后原映射可以再次通过。
- 用户停用、`emby_disabled=true`、`emby_access_disabled=true`、解绑或删除属于硬撤销；普通状态恢复不能静默清除历史撤销，重新通过 `AuthenticateByName` 才能建立或重新激活映射。
- “本地撤销”只保证 Ember Playback Gateway 拒绝该映射，不等于 Emby Server 已撤销原始 Token。兼容范围内 Emby 4.9 的原生会话/Token 撤销接口尚未完成版本化核对，因此当前必须标记“未证实”。

控制面联动边界：

- API 使用只依赖 PostgreSQL 的 `ControlPlaneRevoker`，不需要 AccessToken 明文、HMAC 密钥、实时 Emby 请求或 Gateway 进程内 ServerId。
- 设备撤销按 `userId + deviceId` 匹配，并保守撤销该主体所有历史 ServerId 下的活动映射；同 DeviceId 的其他用户不受影响。
- 手工/黑名单设备退出、本地用户停用或恢复、Emby 访问禁用或恢复、绑定前清理、解绑、删除和过期封禁都先完成本地撤销，再执行后续本地状态或 Emby 副作用。
- 本地撤销失败时后续状态与外部副作用不执行；本地撤销成功但 Emby 远端操作失败时不回滚本地安全结果。
- 恢复、重新启用或重新绑定不会清除历史 `revokedAt`，只允许新的成功认证建立新映射。

要让设备强制退出成立，所有受保护的公网 Emby 请求都必须先通过 Token 映射检查，而不是只在 115 视频分支检查。部署时原始 Emby 端口必须只对网关和运维网络开放；否则客户端可以绕过 Ember 使用仍被 Emby 接受的原 Token。首次切换到网关后，历史 Emby Token 没有明文可安全回填，客户端需要重新登录一次建立映射。

截至 2026-08-22，`emby_access_tokens` migration、purpose 隔离 HMAC、并发安全 upsert、实时用户资格解析、三种 Gateway 撤销、控制面状态联动、认证代理和独立进程均已实现并通过 fake/独立 PostgreSQL 测试。目标 Emby 原生设备退出是否撤销 Server Token、公开部署和 Infuse 实机行为仍未证实。

### 3.4 当前 HTTP 门控核心

当前 `internal/playbackgateway` 固定以下可测试行为：

- 固定 OpenAPI 顶层 API family 的 root path 先规范化为单一 `/emby/...`；family 与 `/emby` 前缀比较大小写不敏感，已有规范前缀保持，重复大小写变体 `/emby/emby/...` 返回空体 `400`。Web UI Surface 不参与 API 规范化，四个固定 `/web` WebAppService API 例外仍规范化并受保护。
- root 或 `/emby` 的精确 `POST Users/AuthenticateByName` 由 Emby 决定认证结果；精确 `GET System/Info/Public`、public users/无 Index 公开头像允许登录前请求，后两者携 Token 时保留本地身份检查。仅 `/emby` 的 `GET/HEAD Branding/Css.css` 保持公开，Branding Configuration 维持 Web Surface 策略；既有精确无 Token 媒体图片独立透明代理，不读取网页开关。尾斜杠、额外层级、alternate escaping 不扩展公开权限，其余路径默认受保护。
- 认证上游只有 `200` 才旁路解析；编码响应与解码副本检查上限均为 `1 MiB`。identity、gzip、deflate 或 br 响应逐字节恢复后返回，字段顺序、压缩编码和未知 JSON 字段不重编码。
- 不合法、超过检查上限或映射写入失败的成功响应仍原样返回，但该 Token 不建立映射，下一次受保护请求失败关闭。
- 受保护请求按兼容矩阵取得唯一 AccessToken，再调用 `ResolvePrincipal`；Token 来源缺失、非法、重复、冲突、未映射、已撤销和身份错配返回空体 `401`，当前用户不可用或到期返回空体 `403`，身份存储不可用返回空体 `503`。请求取消和 deadline 分别使用 `499/504`，不计作 Store outage。
- 上游网络和 transport 失败返回空体 `502`。日志只允许固定错误 code 和 Go 错误类型，禁止写入请求 URL、密码、AccessToken、认证响应体或上游原始错误文本。
- 固定 SDK 已确认 `Authorization/X-Emby-Authorization` 的 `Emby` scheme，目标 Infuse `8.5` 已确认 `X-Emby-Authorization: MediaBrowser ...`；兼容矩阵额外接受严格 `X-MediaBrowser-Authorization: MediaBrowser ...`，但不扩展到任意 Header/scheme。真实目标环境同时确认 SystemInfoPublic 无登录可访问，Gateway 对该公开路由记录不含 Header value、URL query 或响应体的上游状态日志。

当前 HTTP 核心还会让大小写兼容的 root PlaybackInfo、视频和普通进度请求复用既有证明、115 `302`、Emby fallback 与默认代理处理器；Web Surface 已完成 fake 合同与目标浏览器实机验收，Redis 播放租约及 personal/system 路由已有自动化和部分运行日志证据，仍需受控复验。Gateway 不建立数据库播放会话。Infuse 登录、普通资源 API、按需 PlaybackInfo、权威 Emby fallback `206`、source 映射、首次/复用 `302`、字幕和 Playing/Progress/Stopped 已有实机证据；115 CDN 完整响应合同、SenPlayer 的真实 115 播放分项及 10 月 25 日新增兼容修复仍待验收；Yamby 在 9 月 29 日已有登录与多项资源 API 成功记录，首页图片修复后的复测和完整播放仍缺证据，详见[客户端矩阵](./emby-client-compatibility-matrix.md)。历史收尾见 [Ember Gateway 透明代理与 Web 访问控制实现方案](../archive/plan/architecture/ember-gateway-transparent-proxy-and-web-access.md)，账号路由与租约的现行边界及未验收项见[端到端参考](./p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单)，实施历史见[个人账号与 Redis 配额归档方案](../archive/plan/architecture/p115-personal-account-routing-and-redis-quotas.md)。

### 3.5 Emby Web Surface 与根 WebSocket

固定 `4.9.3.0` OpenAPI 明确把以下 WebAppService 路径标记为 `Requires authentication as user`：

- `GET /web/ConfigurationPage`
- `GET /web/ConfigurationPages`
- `GET /web/strings`
- `GET /web/stringset`

因此 Web UI 不能简单按 `/web/*` 全部匿名代理。Gateway 只把不携带 Token 的 `GET/HEAD /`、`/favicon.ico`、`/web` 页面和静态资源识别为 `emby_web`；上述四个 API 只有精确 root path 规范化到 `/emby/web/...` 并继续执行 Token 门控。目标 Web 已确认的单层 `/web/strings/{locale}.json` 按有界文件名进入静态 Surface，精确 `GET /emby/Branding/Configuration` 只有在严格 query 元数据有效时进入同一开关边界。固定 SDK 同时把 `GET/HEAD /Items/{Id}/Images/{Type}` 与 `GET/HEAD /Items/{Id}/Images/{Type}/{Index}` 标记为 `Requires authentication as user`，后者要求 int32 图片序号；但目标 Web 在本地映射已经成功、相邻 Sessions Capabilities/UserSettings 分别取得上游 `204/200` 后，批量发出的上述两种图片请求均不携带任何 Token carrier。

第一轮修复后，无 Index Primary 图片已通过真实 Gateway 进入 `route=emby_web` 并取得上游 `200`；目标 Web 随后请求 `/emby/Items/72567/Images/Backdrop/0` 与 `/1`，仍无 Token，旧边界因额外 Index 段分别以 `token_missing` 本地 `401`。为兼容该目标行为，只有 `/emby` 前缀、无 Token、层级精确且动态段有界的 `GET/HEAD /emby/Items/{Id}/Images/{Type}`，以及追加一个规范非负十进制 int32 `{Index}` 的形态当时进入 Web Surface。2026-10-25 已将这一既有图片合同分离为 `route=item_image`，不再读取 `PLAYBACK_GATEWAY_WEB_ENABLED`；原始 query/Header 和响应不改写，Emby 上游状态保持权威。Index 只接受 `0` 或无前导零的十进制数，拒绝负数、加号、非数字、溢出和空值。携带任一支持或非法 Token carrier 的同路径回到受保护分支；root `/Items/...`、上传、删除、额外层级和 encoded path 不继承该权限。2026-08-31 真实浏览器无 Token 读取 Backdrop Index `0/1` 均取得 `200 image/jpeg` 与非零字节。

固定 SDK [Web Socket 合同](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Documentation/doc/restapi/Web-Socket.html) 使用服务根地址的 `ws/wss` Upgrade，并携带 `api_key + deviceId`。Gateway 对根 Upgrade 继续执行通用 query Token 映射，现有 ReverseProxy 透传并升级 `101`；关闭 Web UI 不影响该链路。

`PLAYBACK_GATEWAY_WEB_ENABLED` 只由设置中心数据库托管，默认 `true`，不读取环境变量。Gateway 对已识别 Web Surface 请求使用 5 秒进程缓存，正值和默认值对应的缺失记录都会缓存，TTL 到期后的并发刷新合并为一次数据库读取。真实存储故障退避 5 秒；请求取消或超时不缓存或共享，健康等待者重新回源，取消的等待者立即退出。开启则保持原始 method/path/query/Header 和响应透明代理；关闭时不访问上游，`GET` 返回固定的 `text/html; charset=utf-8` 中文友好 `404` 页面并携带 `Cache-Control: no-store`，`HEAD` 返回同状态及等价响应头但不写正文。提示页不加载 Emby、Vue、脚本、外部样式或字体，只显示“Emby 网页访问已关闭”和一条客户端/管理员指引；刷新读取失败期间仍返回空体 `503`。该读取不进入独立图片、普通 API、视频、WebSocket 或健康检查路径。

目标日志已确认浏览器访问 Gateway 时实际请求 `/`、`/favicon.ico`、完整静态资源，以及登录前 `/web/strings/zh-CN.json`、`/emby/Branding/Css.css`、`/emby/Users/Public`、`/emby/Branding/Configuration` 和 `POST /emby/Users/AuthenticateByName`。2026-08-31 真实浏览器确认完整资源、公开用户、Branding Configuration、Brotli 登录映射、Sessions Capabilities、UserSettings、Primary/Backdrop 图片和登录后 WebSocket OPEN；Web 关闭 GET/HEAD 的中文 `404`、禁缓存和 Infuse 不受影响同样通过。Web 播放 115 文件按用户当前无使用场景排除，不表述为已兼容。

### 3.6 暂不覆盖的认证方式

首版不根据经验实现以下认证方式：

- Quick Connect
- PIN 登录
- Emby Connect 交换登录
- 其他插件认证入口

如果后续需要支持，必须先把对应版本的 method、path、请求、响应、过期与错误语义补入本文档，再实现 Token 映射。

## 4. 播放信息合同

### 4.1 GET PlaybackInfo

```http
GET /emby/Items/{Id}/PlaybackInfo?UserId={UserId}
X-Emby-Token: <access-token>
```

`4.9.3.0` OpenAPI 声明：

- `Id`：必填 path 参数。
- `UserId`：必填 query 参数。
- 响应模型：`PlaybackInfoResponse`。

Gateway 不把 query `UserId` 当身份来源；只有它唯一存在且等于当前 `ResolvePrincipal.User.EmbyID` 时，成功响应才有资格形成短期证明。缺失或错配请求仍透明交给 Emby 处理，但不会进入直连证明缓存。

### 4.2 POST PlaybackInfo

```http
POST /emby/Items/{Id}/PlaybackInfo
Content-Type: application/json
X-Emby-Token: <access-token>

<PlaybackInfoRequest>
```

响应同样是 `PlaybackInfoResponse`。播放网关不得自行拼装一个缩水版响应；首版应透明转发 Emby 响应，仅在内部读取必要字段。

`PlaybackInfoRequest.UserId` 在 OpenAPI 中可选。Gateway 对不超过 `1 MiB` 的 JSON 请求体做旁路检查：字段缺失允许由 Emby 按原合同处理，非空时必须等于当前 Principal 的 EmbyID；无效、超大或错配请求仍透明转发，但不形成直连证明。

PlaybackInfo 成功响应的编码体与解码旁路副本上限均为 `2 MiB`，支持 `identity/gzip/deflate/br`（deflate 含 zlib-wrapped/raw DEFLATE）。解码失败、超限或未知编码只使本次证明不可用，客户端仍收到原压缩字节、Header 和状态；Gateway 不通过删除 `Accept-Encoding` 换取旁路解析。

#### PlaybackInfo 请求意图诊断（仅观察）

2026-09-21 重新核对固定 SDK `6ee0155063bc85578196489926359a8f37419502` 的 [OpenAPI](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json)：`POST /Items/{Id}/PlaybackInfo` 的 `PlaybackInfoRequest` 包含布尔字段 `IsPlayback/EnableDirectPlay/EnableDirectStream/EnableTranscoding/AutoOpenLiveStream`、可空 int64 `StartTimeTicks`、字符串 `CurrentPlaySessionId/MediaSourceId` 及对象 `DeviceProfile`。GET 合同仅声明 Id/UserId，不把额外 query 猜测成意图字段。该 SDK 没有保证 Infuse 的详情探测和实际起播必然使用不同字段值；这一行为仍未证实。

Gateway 在 Debug 级别旁路记录 `playback_info_request_observed`：布尔字段仅输出 `missing/null/true/false/invalid`；Ticks 仅输出 `missing/null/zero/positive/invalid`；字符串仅输出缺失、空、存在、null 或非法状态，DeviceProfile 仅输出对象存在性。异常 body 用固定 `bodyState` 标识；未知字段、完整请求体、配置内容及原始 session 均不输出。此诊断复用已有 1 MiB 有界读取并逐字节恢复转发，不改变原证明资格、认证、路由或配额。

`source=client` 表示客户端 GET/POST；`source=gateway` 表示按需解析实际发出的 GET；`playback_info_reused_on_demand source=proof_cache` 表示复用已有证明、没有新的 Emby 请求。客户端成功写入证明后记录 `playback_info_response_observed`。`requestId` 串起单请求；`itemRef` 以当前进程种子对 server/user/mapping/device/item 生成脱敏关联值，不依赖播放 session，贯穿以上日志和 `video_context_resolved`；响应及证明复用日志提供脱敏 `sessionRef`。这些引用不跨进程稳定，不参与缓存键或准入，也不能证明用户点击了播放。

#### 新增转存起播许可（Ember 内部策略）

2026-09-22 再次读取上述固定 SDK，确认 `PlaybackInfoRequest.IsPlayback` 为布尔，`MediaSourceId` 为字符串，`PlaybackStopInfo` 包含 `ItemId/MediaSourceId/PlaySessionId`。同日 Infuse `8.5.3` 详情浏览样本只有 Gateway GET 补查和视频 GET，产生一次新转存、没有播放事件；前一天三轮正式播放样本在视频前存在客户端 POST `IsPlayback=true`。这些样本支持当前优化，但不把“所有客户端必然发送此字段”升级为 Emby 协议保证。

Gateway 保持普通 proof 的授权含义，另在同一个进程缓存中记录短期新增转存许可：

- 仅合法客户端 JSON POST 中唯一、严格布尔 `IsPlayback=true`，且成功 Emby 响应提供匹配媒体身份时记录意图；实际转存仍必须取得独立合格 proof。重复字段（含大小写变体）、null/类型错误或 POST query 另带 `IsPlayback/MediaSourceId` 不授予；仍透明转发请求、响应，不因意图不明确取消普通 proof。
- 请求明确 `MediaSourceId` 时仅授予该 source；未指定时仅在响应有唯一合格 source 时授予。Gateway GET、客户端 GET、视频请求和缓存命中均不能授予或续期。
- 许可从客户端响应记录时固定有效 30 秒，不超过 proof 自身期限，按当前 server/user/mapping/device/item/source/session 及 proof 代次绑定。DirectPlay 在内容锁内二次确认目标不存在、申请转存配额和建立任务之前实时检查；旧排队请求不能使用替换 proof 的新许可。
- 没有有效许可时，目标已存在或媒体缓存命中仍正常复用；目标不存在则以 `playback_intent_required` 回退 Emby，不申请转存配额、不建任务、不执行新转存，并释放本次新 reservation。HEAD 不创建新转存；该拒绝不属于账号健康故障。
- 成功转发给 Emby 的 Stopped 撤销当时已记录的对应许可，独立于 Redis 是否有租约。事件不带 MediaSourceId 时清同身份、条目和 session 的全部 source；不影响其他会话、普通 proof 或十分钟跨会话缓存。不取消在途 PlaybackInfo；之后成功返回的显式客户端起播 POST 仍作为新的授予事件。
- 这是“开始新转存时”的短期许可，TTL 内失败允许重试，不是一次性票据；通过该准入后，后续停止或过期不会回滚已开始的转存。Range、Purpose 和 Playing 仍不是首次转存的前置条件。

2026-09-29 Infuse `8.5.5` / 目标 Emby `4.9.3.0` 日志确认：客户端 JSON POST 明确 `IsPlayback=true`，但响应的 DirectPlay/DirectStream 均为 false；随后内部 GET 返回 true 且使用另一会话。能力差异的外部原因未证实，Gateway 不改写能力字段。当前实现将这种身份有效、本地路径明确、仅因 DirectPlay 不支持而拒绝的响应意图，保存在 proof 缓存同一锁内的有界集合（全局最多 4096 条、每 mapping 最多 64 条，满载优先淘汰本 mapping 最旧记录），不把它变成媒体证明。之后独立合格的内部 proof 只有完整 principal、条目、source、路径、Container 匹配且已知 Size 一致时，才能继承剩余许可；每份意图最多绑定一个补查 session，不从 GET 重新计时。新的客户端响应清除旧意图；原客户端 session 或已绑定补查 session 的成功 Stopped 都撤销许可，停止期间在途内部 GET 不得恢复它。显式客户端响应仍遵循既有发布令牌规则。没有客户端明确信号的 GET、详情、Playing/Range 不能生成许可。Debug `playback_transfer_intent_retained` / `playback_transfer_intent_inherited` 分别标识保留与匹配继承；日志不输出原始 session。该变更已覆盖 mock 完整 POST→补查→视频→转存准入链路，真实播放器与 115 部署后验收仍待完成。

以上是默认严格模式的明确起播合同，原始实施证据见 [实施方案](../archive/plan/architecture/p115-transfer-playback-intent.md)。未提供该明确信号的客户端在严格模式下目标不存在时仍使用 Emby fallback。

#### 首次转存兼容策略（2026-10-25）

设置中心数据库项 `P115_TRANSFER_TRIGGER_MODE` 默认 `strict`；管理员可选择 `compatible`，让已经通过原文件资格、当前身份和媒体证明的 GET 在锁内二次查重仍缺失时，以独立兼容策略准入新转存。所有客户端适用，预读也可能触发转存；HEAD 永不新增转存。它不把 query false 改为 true，不创建或续期明确起播许可，也不改变账号、租约、配额、任务和失败清理。

已有有效明确起播许可优先按严格合同处理；只有缺少该许可且确需新建目标时才读取模式。读取通过五秒配置缓存，单次最多 `500ms`；失败、过期读取错误或非法值不放宽准入，也不回写 115 账号健康。配置正常时保存后最多一个五秒窗口收敛；关闭不能回滚已开始的外部写入。配置读取后仍核对请求取消和最初 proof 代次，旧请求不能借替换证明授权。已有目标复用不依赖模式读取。

### 4.3 用户条目 Container 兼容快照

固定 `4.9.3.0` OpenAPI 的 [`GET /Users/{UserId}/Items/{Id}`](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json#L92839-L92889) 返回 `BaseItemDto`；该 DTO 明确包含顶层 `Container` 与 [`MediaSources`](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json#L103723-L103755)，MediaSourceInfo 又包含 [`Id/Container/Path/Size/SupportsDirectPlay`](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json#L104395-L104471)。

目标 Infuse `8.5` 已实测在视频请求前成功读取用户条目，随后直接请求 `/Videos/{Id}/stream?MediaSourceId=...&Static=true`，不携带 `Container` 或 `PlaySessionId`。而同版本 `/Videos/{Id}/stream` 把 `Container` 声明为必填 query；原始 fallback 因此得到上游 `404`。

Gateway 对层级精确的用户条目 `200 application/json` 响应执行以下兼容观察：

- path UserId 必须等于当前 Principal.EmbyID，响应 `Id` 必须等于 path ItemId。
- 编码体和 `identity/gzip/deflate/br` 解码副本均限制为 `2 MiB`，客户端仍收到原状态、Header 与压缩字节。
- 优先只缓存 `mappingId + itemId + mediaSourceId -> container`；响应没有任何可用 MediaSource 时才保存同一条目的顶层 Container，禁止用顶层值覆盖一个不匹配的已知 MediaSourceId。不缓存 Token、Path、Size、响应体或用户可见元数据。
- Container 只允许有界小写字母、数字、逗号和连字符；重复 MediaSourceId 使整次响应不写缓存。
- 缓存 TTL 5 分钟、最多 4096 条、无后台 goroutine；每个视频请求仍先重新执行 `ResolvePrincipal`，撤销和用户状态不能被缓存绕过。
- 该快照只用于补齐正常 Emby fallback 的必填 Container，绝不是 PlaybackInfo/PlaySession 授权证明，不能凭它获得 115 `302`。
- 旁路 JSON 解析失败、响应 `Id` 缺失和响应 `Id` 与 path 不一致时，分别记录 `response_json_invalid`、`response_item_id_missing`、`response_item_id_mismatch`；日志带 quoted `mappingId/itemId` 和有界响应元数据，不记录响应体，Emby 原状态/Header/Body 仍保持权威。
- 已知实现偏差：当前六段路径分类会把 `/Users/{UserId}/Items/Latest` 的静态 `Latest` 段当成 ItemId，导致列表 JSON 触发无效 `response_json_invalid`；原响应仍透明。修复与回归测试由 [GitHub Issue #8](https://github.com/konghanghang/ember/issues/8) 跟踪。

### 4.4 PlaybackInfoResponse 关键字段

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `MediaSources` | `MediaSourceInfo[]` | 确定媒体源、路径、容器和播放能力 |
| `PlaySessionId` | `string` | 关联播放请求、进度事件和网关会话 |
| `ErrorCode` | `PlaybackErrorCode` | Emby 自身播放能力错误 |

`MediaSourceInfo` 至少关注：

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `Id` | `string` | `MediaSourceId` |
| `ItemId` | `string` | 媒体条目 ID |
| `Path` | `string` | 路径映射和源文件解析 |
| `Container` | `string` | 判断流端点和客户端请求容器 |
| `Size` | `int64` | 与 115 SHA1 一起确认文件身份 |
| `IsRemote` | `bool` | 辅助判断远端媒体，但不能替代路径规则 |
| `SupportsDirectPlay` | `bool` | 判断是否允许直接播放 |
| `SupportsDirectStream` | `bool` | 判断是否可能发生封装转换 |
| `SupportsTranscoding` | `bool` | 判断客户端是否可能发起转码请求 |
| `RequiredHttpHeaders` | `object` | 上游媒体源可能要求的请求头 |
| `DirectStreamUrl` | `string` | Emby 计算出的直接流地址；不能作为 115 文件定位依据，但可在严格限定为当前 Item 的相对视频路径后作为正常 Emby fallback 权威地址 |
| `AddApiKeyToDirectStreamUrl` | `bool` | 客户端是否需要为 DirectStreamUrl 附加 API Key；Gateway 不向 URL 写 Token，统一复用当前映射 Token Header |
| `TranscodingUrl` | `string` | 转码地址；首版 115 直连不改写该链路 |

网关必须使用 `ItemId + MediaSourceId` 作为媒体源缓存主键，不能只按 `ItemId` 假设条目永远只有一个文件。

### 4.5 缺失 PlaySessionId 的按需 PlaybackInfo

目标 Infuse `8.5` 的 plain stream 不带 PlaySessionId；仅从用户条目恢复 Container 后，真实 Emby fallback 仍返回 `404`，证明 Container-only 方案不足。旧 plain stream 的权威地址修补来自该实测及 `emby-toolkit` 的 [缺缓存时补取 PlaybackInfo](https://github.com/hbq0405/emby-toolkit/blob/00786dcd632c08a25016276d2531d650ab9ee00c/reverse_proxy.py#L1867-L1885)，不代表其他流形态也需要改写 fallback。

2026-10-25 复核固定 `4.9.3.0` [OpenAPI](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json)：`GET/HEAD /Videos/{Id}/stream.{Container}` 与 `/Videos/{Id}/{StreamFileName}` 均声明 `Static=true` 时不编码、静态返回原文件，query 未把 PlaySessionId 规定为必填。Gateway 的无会话补查范围如下；新增形态的真实客户端行为仍未验收：

| 客户端路径 | Container 要求 | 115 不适用或失败时的 Emby 请求 |
| --- | --- | --- |
| plain `/Videos/{Id}/stream` | 保留既有补齐规则 | 补查成功后使用受限 DirectStreamUrl / 扩展名权威 fallback；补查失败时保留原请求或条目 Container 降级 |
| `/Videos/{Id}/stream.{Container}` | path 为单一合法非 manifest 容器；额外 Container query 存在时必须唯一非空且与扩展名一致 | 保留客户端原 URL、RawQuery、Range 和 Header |
| 固定 `/Videos/{Id}/original.mp4` 或 `original.mkv` | SDK 的 `{StreamFileName}` 另有必填 Container query，必须显式提供唯一非空且与扩展名一致的值 | 保留客户端原 URL、RawQuery、Range 和 Header |

- 以上只处理 `GET/HEAD`、唯一非空 MediaSourceId、显式唯一 `Static=true`、完全没有 PlaySessionId key 的请求；空值或重复 key 不视为缺失。
- 新增扩展名 stream / 固定 original 只允许身份 Token aliases、MediaSourceId、Static、Container 和可选 DeviceId；DeviceId 必须唯一有界且等于当前 Principal.DeviceId。容器必须单一、合法且不是 manifest；未知参数、选流、StartTimeTicks、容器错配、DeviceId 错配、缺 MediaSourceId 和多源歧义继续回源。无 Static 的 original 缺会话不在新增范围；既有 plain stream 的 query 合同保持。
- 每次仍先完成 Token 映射和实时用户状态检查；优先复用同一 `mappingId + itemId + mediaSourceId` 下最新、未过期，且 `serverId/userId/embyUserId/deviceId` 与当前 Principal 完全一致的现有 PlaybackInfo 证明。身份不一致时重新向 Emby 解析，不能把旧 PlaySessionId 拼进 fallback。
- 无可复用证明时，Gateway 使用当前请求已经归一的用户 AccessToken，对同一 Emby 上游执行 `GET /emby/Items/{Id}/PlaybackInfo?UserId={Principal.EmbyID}`。不使用部署管理员 API Key，不把 Token 放入内部 URL，也不调用 Gateway 自身公网入口。
- 保留合法 Emby/MediaBrowser 应用头和客户端/设备元数据；只有原请求没有可用内嵌 Token 时，内部请求才使用 `X-Emby-Token` 携带同一个已映射 Token。内部请求不继承客户端任意压缩声明，只广告 Gateway 可有界解码的 `gzip, deflate`。
- 单次内部调用固定 10 秒超时；相同 mapping/item/mediaSource/device/Token-SHA256 的并发请求使用进程内 singleflight 合并，键不保留明文 Token 或输出日志；证明复用先按完整 Principal 筛选，再选择最新记录，避免其他设备的新证明遮蔽本设备仍有效的证明。每个等待方可独立取消，resolver 使用自有超时，panic 转为固定 `internal_failure`。
- 只接受无重定向 `200 application/json`、`identity/gzip/deflate/br`、非空有界 PlaySessionId、无重复 MediaSourceId，以及与请求 item/source 精确匹配且 Container 合法的 MediaSource。
- 合格 DirectPlay MediaSource 继续通过现有 `buildPlaybackProofs` 写入原证明缓存；Path、Container、SupportsDirectPlay 或身份合同不合格时不能获得 115 证明。仅旧 plain stream 可继续用有效 PlaySessionId+Container 修复正常 Emby fallback，新增形态仍使用原请求。显式 `Static=true` 的 Emby Size 继续只作观察字段，零、缺失、负数或与 Provider 不一致都不影响 proof；5.2 无 Static 的 MKV 例外仍要求正数 Size。
- 实际 singleflight owner 在同一缓存锁内复查可复用 proof，未命中才登记有界、仅请求期的内部发布令牌。结果发布也在同一锁内校验令牌并替换同 mapping/item/device 的快照；客户端响应已更新该 item、或同设备另一内部结果已先发布时，旧结果丢弃并 fallback，不能删除新起播 proof，也不能借用新许可。内部发布只使同 mapping/item/device 的其他内部令牌失效，不撤销正在读取 body 的客户端观察；其他设备可独立完成补查和使用各自证明。不同 mapping/item 相互隔离；令牌在实际内部请求退出时释放，单个等待方取消不提前释放仍在途令牌。
- Gateway 将 115 决策请求与正常 Emby fallback 请求分开：决策请求只追加缺失的 Container/PlaySessionId。新增扩展名 stream / 固定 original 的补查、证明判断或 DirectPlay 失败均使用原客户端请求回退，不把内部补齐字段或 DirectStreamUrl 写入原 URL/RawQuery。
- 只有旧 plain stream 的 fallback 优先使用所选 MediaSource 的 `SupportsDirectStream=true + DirectStreamUrl`。DirectStreamUrl 只接受无 scheme/host/user/fragment、当前 Item、固定 `/Videos/{Id}/stream[.{Container}]` 或文件名形态、匹配的 MediaSourceId/PlaySessionId/Static/Container。全部 URL Token aliases 在转发前删除，并由当前已映射用户 Token Header 替代；未知 Item、绝对 URL、编码 path、重复/错配参数和 manifest 全部拒绝采用。
- 旧 plain stream 的 DirectStreamUrl 缺失或未通过校验时，按 Emby 官方 Web 客户端行为改为 `/Videos/{Id}/stream.{Container}`；无法形成单一安全扩展名时才保留补齐参数后的 plain stream。该权威 fallback 保留原 method、Range、应用认证 Header 和非播放身份 query；DirectStreamUrl 自己的 MediaSourceId/PlaySessionId/Container/Static 不被不完整客户端参数覆盖。
- 补全后重新进入现有视频决策：证明和 115 条件齐全则可 `302`；否则按上表回退。resolver 失败不伪造成功，仅旧 plain stream 可使用已有条目 Container 降级。补查不自行授予或续期严格起播许可；严格/兼容模式继续独立决定首次转存，HEAD 仍不能新增转存或租约，发布令牌和停止隔离保持。请求自身取消/超时仍按第 9 节终止，不因此放宽为回源。
- Info 记录 `playback_info_resolved_on_demand`、`playback_info_resolve_failed`、`fallbackSource`、mappingId、itemId、proofCount、固定 reason 和上游 status。响应级合同成立后，每个唯一有效 MediaSource ID 都记录 `code=playback_info_media_source_observed`：quoted `mediaPath`、`pathPresent/pathTruncated`、`sizePresent/size`、DirectPlay/DirectStream 能力、`proofAccepted` 与固定 `proofRejectReason`；不再依赖 proof 写入成功。高频 `playback_info_reused_on_demand` 只在 Debug 输出。所有级别仍禁止 Token、UserId query value、完整响应体或完整 URL。

### 4.6 单实例短期授权证明

Gateway 正常代理客户端 PlaybackInfo，并在 4.5 的合格无会话首请求中按需补取；这两条路径在上游成功响应后执行同一套证明记录。携完整上下文且 proof 仍有效的请求不重复补查；固定会话 proof 失效后只按 4.7 的 live binding 条件重新核验，不为证明或媒体快照建表：

```text
透明返回原始响应
  + 在进程内记录短期证明和 MediaSource 快照
```

缓存键固定为：

```text
mappingId + itemId + mediaSourceId + playSessionId
```

缓存值包含当前 Principal 的 `userId/embyUserId/serverId/deviceId/clientName`，以及本次响应的 `path/size/container/direct-play` 能力。约束：

- 只有 `200 application/json`、空 `ErrorCode`、非空有界 `PlaySessionId` 和至少一个合格 MediaSource 才记录。
- 请求 path `ItemId` 是条目与 proof 缓存主键真相；`MediaSource.ItemId` 可空，在 Emby 多版本合并条目中副版本可返回副版本自身条目 ID（与 path 主条目 ID 不同），非空时仅校验有界合法格式（非法值记 `identity_invalid`）。
- MediaSource 必须具备唯一非空 Id、非空有界 Path 和 `SupportsDirectPlay=true`；重复 MediaSourceId 使整次响应不产生证明。Size 不参与 proof，115 候选归属由 Path 的 source 前缀映射决定。
- 固定 TTL 为 5 分钟，全局最大 4096 条，每个 mapping 最多 64 条。证明、独立起播许可和播放关联三个存储各自执行此容量合同：超出 mapping 配额，或全局已满且当前 mapping 已有记录时，淘汰同 mapping 最旧记录；新 mapping 在全局满载时淘汰全局最旧记录。起播许可和播放关联满载后接纳新记录，不直接拒绝。最旧按授权/创建时间确定，相同时间按写入顺序；写入和查询仍延迟清理过期项，不启动后台 goroutine。
- 有资格形成证明的客户端 PlaybackInfo 响应在入口原子使同 `mappingId + itemId` 的旧 proof/两类在途令牌失效，并登记本次客户端观察；终态仅在自己的令牌仍有效时原子替换整个 item。非 `200`、错误或不可用响应以空快照结束，旧内部 GET 不得在其后恢复旧证明；较新客户端观察已开始后，旧客户端成功/失败收尾也不能删除其快照。两类令牌共用有界容量并随实际观察结束释放。内部 GET 保持同 mapping/item/device 内的整 item 快照语义，但只有令牌仍有效时才能原子发布；检查与写入不可分离。
- 视频请求仍必须先重新执行 `ResolvePrincipal`，再用完全相同的 mapping/item/mediaSource/playSession 查询；缓存不能绕过撤销或用户实时状态。
- 进程重启会丢失证明、本地活跃关联和短期拒绝/停止抑制标记；已携固定会话却无 proof/live binding 的受限请求按 4.7 走冷会话按需核验，不再仅因内存丢失而跳过 115。多 Gateway 共享 PlaybackInfo 证明仍未实现，也不能把 Redis 当前播放租约误当成持久证明缓存。
- Token 和完整 PlaybackInfo 响应不进入日志；完整 Path 按运维授权进入上述 MediaSource 观察与最终视频决策日志。缓存对象只存在于 Gateway 进程内，不序列化为 API。
- 响应无效、过大、解析失败或没有合格 MediaSource 时，Emby 原始响应仍逐字节返回，只是不产生证明。

MediaSource 观察日志的 proof 结果固定为 `proofAccepted=true + proofRejectReason=none`，或 `proofAccepted=false` 搭配 `identity_invalid`、`path_missing`、`path_invalid`、`container_invalid`、`direct_play_unsupported`。`sizePresent/size` 只说明 Emby 观察值，不产生 proof 拒绝原因。合法 Path 完整记录；超过 proof 上限的异常 Path 使用 `pathTruncated=true` 有界记录。

### 4.7 固定会话的续播重新核验与冷会话补查

当前原文件资格允许的 `original.mp4/mkv`、显式 static 的 `stream` / `stream.*` 固定会话 GET/HEAD，在 proof 过期或缺失后，支持两条受限核验路径：

- **活跃会话重验（`verified_live_session`）**：存在同完整身份、item/source/session 的 live binding 时补查；全部成功 302 都可建立该有界媒体关联，初始 30 秒，视频请求不延长活动期，只有成功找到既有租约的 Playing/Progress 才按 active/paused 续活。新响应必须同时匹配原关联与发布时的当前关联。
- **冷会话按需补查（`cold_session_revalidated`）**：用于网关重启或客户端长间隔/跨天续播复用旧 `PlaySessionId` 且内存无 live binding 的场景（仅当 115 DirectPlay 或本地媒体源已启用，且本次请求尚未执行 4.5 无会话补查时触发）。为防止无 `DeviceProfile` 的内部 `GET PlaybackInfo` 绕过客户端原本的转码判定，同会话近期已被客户端 `PlaybackInfo` 明确拒绝（如 `direct_play_unsupported`，5 分钟有界抑制）或收到显式 `Stopped`（5 秒有界抑制，支持缺 `MediaSourceId` 通配）时，禁止冷补查并直接回退 Emby；已有其他设备/身份持有的未过期活跃关联同样 fail-closed。

两类补查均使用当前用户 Token 请求同一 Emby，重新核对路径、容器、已知 Size（`original.mkv` 仍要求 `Size > 0`）、本地媒体及播放能力；不扩大文件名、转码/选流、歧义或未知参数的资格。发布时仅写入原客户端 `PlaySessionId` 的单条内部证明别名，明确清空严格起播许可（严格模式仅复用已有目标/缓存，兼容模式走 `compatible_request` 子限额，`HEAD` 仍禁转存禁建租约），不改客户端请求/响应，不清除其他会话证明；后续 `Playing`/`Progress`/`Stopped` 自然命中原会话的 Redis 租约并重建 live binding。

请求合并按固定 session、关联代次（或冷会话设备维度）和凭证摘要隔离；owner 与等待者有界。单个等待者取消不影响其他人，全部取消则取消共享查询并禁止发布。成功 Stopped、较新客户端响应、关联删除/过期或媒体变化使旧结果失效，旧清理不得删除后来创建的同键请求。失败保持原视频 URL、Range 和 Header 回退，不套用缺失 session 的 plain stream URL 改写。

[Issue #53](https://github.com/konghanghang/ember/issues/53) 的停止抑制仍待完整验收。已观察到成功转发 `Stopped` 后，同一进程内相同 `sessionRef`、条目和媒体源的短间隔请求没有触发冷补查。此时普通证明仍可能有效，已有目标仍可返回 `302`。这些样本不足以证明停止抑制分支生效。

复验时先让普通证明过期，再成功转发 `Stopped`。在同一 Gateway 进程中复用同一设备、会话、条目及媒体源，排除新客户端 PlaybackInfo 和其他拒绝依据。用 `requestId` 对照以下 Debug 记录与最终决策。

- 停止后不足 5 秒，合格的补查请求命中 `playback_info_revalidation_suppressed`、`reasonCode=stopped_window`，在 `stage=proof` 回退。命中保护本身不延长窗口。
- 自停止起满 5 秒，允许按原条件重新核验，核对 `playback_info_revalidation_started` 及成功时的 `cold_session_revalidated`。最终能否直连仍取决于媒体、账号、租约与转存准入。
- 同键的客户端明确拒绝仍保留到原截止时间，命中时为 `reasonCode=client_playback_rejected`。重复停止从最新停止事件起计 5 秒，两种保护重叠时保留较晚的截止时间。

## 5. 原始视频流合同

`4.9.3.0` OpenAPI 明确列出以下视频流入口：

| Method | Path | 处理策略 |
| --- | --- | --- |
| `GET`, `HEAD` | `/emby/Videos/{Id}/stream` | 满足直连条件时返回 302；否则透明回退 Emby |
| `GET`, `HEAD` | `/emby/Videos/{Id}/stream.{Container}` | 同上，`Container` 是 path 参数 |
| `GET`, `HEAD` | `/emby/Videos/{Id}/{StreamFileName}` | 同上，保留客户端请求文件名 |
| `GET` | `/emby/Items/{Id}/Download` | 作为受保护接口透明转发，上游授权响应保持；不进入 115 播放加速 |

`/Videos/{Id}/stream` 与 `/Videos/{Id}/{StreamFileName}` 的 `Container` 都是必填 query 参数；`stream.{Container}` 从 path 取得必填容器。其余常见参数包括 `DeviceId`、`Static`、`StartTimeTicks`、音视频编码、码率、分辨率和字幕流索引。

处理约束：

- 不能看到 `/Videos/` 就一律返回 302；必须先判断 Token、用户状态、媒体源、路径规则和 Direct Play 能力。
- 一般请求只有 query 同时提供唯一非空 `MediaSourceId`、唯一非空 `PlaySessionId` 和精确 `Static=true` 时才尝试 115；`/stream` 还必须提供唯一非空 `Container`。完全缺 PlaySessionId 的请求先满足 4.5 才能补查；缺失 Static 的受限例外仅覆盖 5.1 的 `original.mp4` 和 5.2 的 `original.mkv`，且仍须客户端提供有效会话。显式 false、空值、重复值及其他不完整请求仍透明 fallback Emby。
- plain `/stream`、扩展名 stream 与固定 original 的无会话补查条件见 4.5；新增 original 不接受缺 Container。只有旧 plain stream 的 resolver 失败、请求也完全没有 Container key、且同一 mapping/item/mediaSource 有近期用户条目快照时，才克隆 Emby fallback 并追加有界 Container；该降级分支固定 `container_recovered` 且不尝试 115。
- 按需 PlaybackInfo 成功后，115 决策使用补齐参数的请求；只有旧 plain stream 使用 4.5 的 DirectStreamUrl/扩展名权威 Emby fallback，新增扩展名 stream / 固定 original 始终保留原 URL、RawQuery、Range 和 Header 回退。两种分支都不能把内部决策参数写回客户端请求。
- 没有可用 Container 快照、客户端已经提交任意大小写的 Container key、快照过期或响应歧义时不猜测容器，继续使用原请求 fallback。
- `stream.{Container}` 和 `{StreamFileName}` 从最后一个扩展名取得容器并与 PlaybackInfo 证明中的 Container 核对；不一致时 fallback Emby。`m3u8`、`mpd`、`m4s` 明确不进入 115 编排。
- `GET` 与 `HEAD` 都可能由客户端用于探测，不得把每个请求都计为独立播放会话。
- 客户端可能在获得 302 后向 115 CDN 发出 `Range` 请求；网关必须通过客户端合同测试确认重定向、UA 和 Range 行为。
- `/Items/{Id}/Download` 与播放流不是同一权益。当前仅验证通用代理保留上游下载授权和拒绝响应，不宣称新增 Gateway 套餐下载权益；若后续实现 115 下载，应另行确认 `EnableContentDownloading`、套餐开关与审计合同。
- 首版不改写 HLS、DASH、转码 manifest 和转码分片接口；这些请求继续透明转发 Emby，保持正常播放和转码能力。
- Audio、Sync 和普通字幕也只走受保护通用代理，不进入 115 视频编排。协议回归锁定原请求、响应字节与上游拒绝状态，不代表新增音频/同步/字幕转换能力或真实客户端验收。

### 5.1 SenPlayer 缺失 Static 的证据边界

2026-09-29 核对 `4.9.3.0` 固定 OpenAPI：`/Videos/{Id}/{StreamFileName}` 的 `Static` 是可选布尔参数，描述只保证 `true` 时不编码、静态返回原文件；没有规定文件名 `original.mp4` 会隐式设置 `Static=true`。官方 Web 客户端在未取得 `DirectStreamUrl` 时构造直出请求会显式传 `Static: true`（见第 1 节固定源码链接）。可选参数不等于省略时可以保证原文件直出。

同日用户提供的 SenPlayer `6.0.4` / Emby `4.9.3.0` 日志确认：`/emby/videos/{Id}/original.mp4` 携带 `MediaSourceId`、`PlaySessionId`，但完整 query key 列表没有 `Static`。PlaybackInfo 已记录有效证明，视频仍先在 `inspectVideoRequest` 返回 `route/request_not_eligible`，没有进入证明读取或 115 编排；原请求回退取得 `200/206`。经授权只读查询同一条目的当天 Playback Reporting 记录，客户端为 SenPlayer、播放方式为 `DirectStream`；该记录不证明 Emby 响应与原文件逐字节相同。

后续经授权对同一媒体源完成只读核对：GET PlaybackInfo 返回本地 `mp4`、支持 DirectPlay/DirectStream，但没有 `DirectStreamUrl`；分别以相同媒体源和会话对 `original.mp4` 发出缺失 Static 与 `Static=true` 的 HEAD，两者均为 `200 video/mp4`、相同非空 ETag、`Accept-Ranges: bytes` 和与媒体源 Size 一致的 Content-Length。未读取视频正文，不据此宣称 Range、完整文件字节或所有客户端均已验证。

本次受限兼容只允许精确 `original.mp4`（大小写不敏感）、完全缺失 Static、唯一有效 MediaSourceId/PlaySessionId 的 GET/HEAD；query 只允许这两个身份字段、可选唯一 DeviceId 和既有 Token aliases。转码、选流、起始时间、Container 和未知参数继续 fallback。必须取得当前用户/设备/条目/媒体源/会话的未过期证明，证明要求本地源、DirectPlay/DirectStream 能力、Container=mp4、源路径扩展名为 mp4；请求携带 DeviceId 时必须与证明相同。该边界不按 UA 放行，不修改转存起播许可，任何失败保持客户端原请求回退。其他文件名和显式 Static 的语义不变。

匹配时 Debug 记录 `code=video_original_mp4_accepted evidence=local_mp4_proof`，只关联 requestId/sessionRef，不输出 query 值或 Token。缺失/过期/错配证明继续使用既有 `playback_proof_*` 原因码，媒体源不满足条件使用 `media_not_direct_play`。SenPlayer 日志中的 POST PlaybackInfo 带 query IsPlayback/MediaSourceId，按现有起播许可规则不授予新增转存；已有目标与缓存仍可复用，缺少目标时仍可能以 `playback_intent_required` 回退。适配未扩展 query/body 绑定合同。

验证：先由新增 fake 回归复现旧版 GET/HEAD 因缺失 Static 而回退，再完成适配；Go 全量非集成测试、Gateway race、vet、build 通过。新增覆盖从客户端 PlaybackInfo 响应观察到视频请求的完整 mock 链路、Token aliases、大小写、缺失/过期/错配证明、本地媒体约束、歧义/转码参数、原请求 fallback 与起播许可保持。未执行 PostgreSQL 专项（无 schema 变更），未部署修复或验证真实 115 重定向、CDN 字节和播放器完成播放。

### 5.2 SenPlayer original.mkv 抓包证据（2026-10-14）

本轮沿用已确认的 Emby `4.9.3.0`；Gateway 镜像 revision 为 `f18c84e10f4e47010500900a777d8d8c18afa8f8`，客户端 UA 和请求日志均为 SenPlayer `6.0.4`。经用户授权抓包并提取同一窗口日志，条目 `967235` 的 3 次播放共 14 个 GET，均使用 `/emby/videos/{Id}/original.mkv`；query 只有 MediaSourceId、PlaySessionId、DeviceId 和既有 Token aliases，没有 Static 或转码/选流参数。

三次 PlaybackInfo 的媒体源均记录本地 MKV 路径、`Size=27117028268`、SupportsDirectPlay/SupportsDirectStream=true、proofAccepted=true。14 个视频响应为 3 个 200、11 个 206，Content-Type 均为 `video/x-matroska`、Accept-Ranges 均为 bytes，本轮 ETag 一致；完整长度及每个 Content-Range 的总长度均与该媒体源 Size 相同。三轮都观察到文件开头、最后 10756 字节、最后 1889289 字节、开头附近的请求序列。这些是该样本原文件范围响应形态的运行证据，不证明全文件字节相同，也不把其他 MKV 的省略 Static 行为视为 SDK 保证。

抓包时运行的 revision 只有 5.1 的 MP4 例外，本轮 14 个请求统一在 `route / request_not_eligible` 回退，没有进入 115 编排。3 次 PlaybackInfo 的 query IsPlayback 均为 false，JSON 无 IsPlayback；普通媒体证明不会授予新增转存许可。Playing/Progress/Stopped 共 13 个事件得到 Emby 204，仅证明会话上报成功，不等于首帧或全程流畅。

同日重新核对第 1 节固定 SDK：Static 仍为可选参数，但只明确 true 时静态返回原文件；POST PlaybackInfo 的起播字段在 JSON PlaybackInfoRequest，不能将该客户端 query false 推断为 true。用户确认保留“预读不新增转存”，并授权实施 [SenPlayer 原文件播放兼容方案](../archive/plan/architecture/senplayer-original-stream-compatibility.md)。

工作区实现将 MP4/MKV 收敛为相同的受限原文件匹配：GET/HEAD、精确 original.mp4/original.mkv、Static key 完全缺失、唯一有效媒体源和会话，query 仅接受身份字段及已有 Token aliases；需要身份完全匹配、未过期的本地 DirectPlay/DirectStream 证明，Container 和源路径扩展名必须与请求一致。新增 MKV 例外仅接受 Size>0；MP4 及显式 Static=true 的 Size=0 路径保持。显式 false/空/重复 Static、未知/转码/选流参数继续回退，非法身份仍拒绝；不按 UA 放行，不注入 Static 或改写原始回退请求。

匹配 MKV 在 Debug 记录 `video_original_mkv_accepted evidence=local_mkv_proof`；MP4 原诊断保留。匹配只开放既有目标/缓存的复用判断，不授予或续期起播许可，HEAD 沿既有租约门控且不能新增转存。无目标、无许可时仍返回 `playback_intent_required`，不申请转存配额、不建任务、不进行 preID/challenge/秒传。Gateway mock 覆盖 SenPlayer 的 query false / DeviceProfile body 经真实证明观察到复用或原请求回退；DirectPlay 实现以 fake Provider/Store/Redis 覆盖已有/锁内出现目标、跨会话缓存、无目标拒绝、HEAD 与 reservation 清理。

本轮全量 Go 非集成测试、Gateway/DirectPlay/配额 race、vet/build 均通过；抓包工具 17 项离线测试通过，支持上述两种原文件路径、SenPlayer UA 与固定诊断，同时保持鉴权脱敏。未新增模型、SQL 或配置；未部署，真实 SenPlayer 115 302、CDN Range、字幕和首帧改善仍未验收。

原始 PCAP 与脱敏分析留在本机仓库外的私有目录，不进入 Git 或 mock fixture。

## 6. 字幕合同

`4.9.3.0` OpenAPI 列出以下字幕流入口，均支持 `GET` 和 `HEAD`：

```text
/emby/Items/{Id}/{MediaSourceId}/Subtitles/{Index}/Stream.{Format}
/emby/Videos/{Id}/{MediaSourceId}/Subtitles/{Index}/Stream.{Format}
/emby/Items/{Id}/{MediaSourceId}/Subtitles/{Index}/{StartPositionTicks}/Stream.{Format}
/emby/Videos/{Id}/{MediaSourceId}/Subtitles/{Index}/{StartPositionTicks}/Stream.{Format}
```

首版处理策略：

- 字幕请求透明转发给 Emby Server。
- 不能把字幕请求计入视频播放并发。
- 如果后续媒体源只存在于 115 且 Emby 无法提供外挂字幕，应另行补充字幕来源合同，不能在视频 302 逻辑中临时拼接。

## 7. 播放会话合同

### Gateway 有界 JSON 旁路兼容（2026-11-01）

以下为 Ember 内部适配策略，不声称 Emby 接受任意 Content-Type，也不据此宣称某个播放器已实测通过。会话请求沿用本节固定 method/path/DTO：认证成功后，Gateway 只对至多 64 KiB、未编码的完整 JSON 对象尝试旁路解析；Content-Type 缺失或误标不单独阻止已知 JSON DTO 的观察。原 Content-Type、body 字节及上游响应保持不变，只有 Emby 成功接受后才处理本地事件。实际为表单、XML、二进制、畸形 JSON、重复关键逻辑字段或身份不完整时，不推测转换，继续透明转发且不授予活动证据。日志只记录固定 Content-Type 分类，不输出 Header 原值或事件正文。

匹配成功的事件可以为尚未进入 115 的、已由 PlaybackInfo 独立授权的同一媒体建立有界活动关联；必须匹配当前 Server/用户/映射/设备/客户端、条目、媒体源和客户端会话。缺少媒体源仅允许唯一匹配。普通活动 2 分钟、暂停 15 分钟，事件可续活动期，视频请求不可续期。该关联允许后续固定流按原用户 Token 重新核验过期媒体证明，不创建 Redis 租约、不将事件伪装为明确起播许可。曾准入 115 的会话仍只能由命中既有 Redis 租约的成功事件续活，丢失/过期租约和成功 Stopped 不由旧事件恢复。

严格模式继续只接受明确起播许可。兼容模式中，近期匹配活动单独记录 `transferTrigger=session_playback`，仍受套餐总配额约束；没有该证据的 GET 记录 `compatible_request`，还须通过独立兼容子限额。只有现有合法媒体证明与具体会话可参与该判定，不能按 UA 或全用户活跃状态放行。新增假上游合同测试与真实客户端验收分别记录。

### 7.1 开始播放

```http
POST /emby/Sessions/Playing
Content-Type: application/json

<PlaybackStartInfo>
```

### 7.2 播放进度

```http
POST /emby/Sessions/Playing/Progress
Content-Type: application/json

<PlaybackProgressInfo>
```

### 7.3 停止播放

```http
POST /emby/Sessions/Playing/Stopped
Content-Type: application/json

<PlaybackStopInfo>
```

上述 DTO 共同关注：

- `SessionId`
- `PlaySessionId`
- `ItemId`
- `MediaSourceId`
- `PositionTicks`

开始和进度 DTO 还包含 `PlayMethod`、`IsPaused`、音轨和字幕流索引等字段；停止 DTO 还包含 `Failed` 和 `IsAutomated`。

网关处理要求：

- 三类会话请求必须继续转发给 Emby，保持播放历史和进度能力；固定 POST 语义路径大小写不敏感，root 与 `/emby` 形态一致，编码、尾斜杠、额外层级及其他方法不触发本地事件处理。
- 网关旁路观察事件，在 Emby 成功接受后更新已有 Redis 播放租约；更新使用保留上下文值的 `context.WithTimeout(context.WithoutCancel(request.Context()), 2*time.Second)`，客户端在成功转发后断连不取消已接受事件的租约收口。Stopped 同时撤销已记录的匹配新增转存许可；不能篡改客户端上报内容，也不创建数据库播放会话。
- 当前 Gateway 只在本地身份门控成功后最多旁路读取 `64 KiB` JSON 请求副本并恢复原始 body，提取有界 `ItemId/MediaSourceId/PlaySessionId/PositionTicks/IsPaused` 用于日志、成功事件的租约更新及停止许可撤销；未通过身份门控时不读取 body，非法、超大、非 JSON 或不支持编码的已认证 body 仍透明转发并只记录固定 `snapshotState`。
- Redis sessionFingerprint 以 `PlaySessionId + Ember 用户 + 设备` 为主要维度。合格 GET 在 302 前只建立短期 `reservation` 并进入账号/用户占用索引；只有成功转发给 Emby 的 Playing 或 Progress 才能把已有 reservation 晋级为 `active`，API 真实活跃数不包含 reservation。
- 对于已通过完整身份与媒体匹配、继承客户端显式起播意图的内部 proof，Gateway 在建立租约时使用 proof 记录的原客户端 PlaySessionId，内部补查 PlaySessionId 仍只用于媒体证明查找。事件请求及发往 Emby 的 body 完全不改写；后续 Playing/Progress/暂停/Stopped 自然命中同一 Redis 租约。该租约身份不会在 30 秒意图或 5 分钟 proof 到期时切换，续期仍仅由真实成功事件驱动。Debug `playback_lease_session_bound` 用 sessionRef/proofSessionRef 关联两者，不输出原始会话 ID。未建立可信关联时维持原会话策略，不按 item/device 猜测匹配；缺失/过期租约仍不由事件重建。
- proof 缓存同一锁内保存有界播放关联（全局最多 4096 条，每个 mapping 最多 64 条，满载优先淘汰同 mapping 最旧关联），所有成功 302 的视频证明（包括无严格起播许可的目标复用）建立 30 秒候选，成功命中租约的真实事件分别按 active 2 分钟、paused 15 分钟更新；视频请求不续活动期。新内部 proof 在 server/user/mapping/device/client/item/source/path/container/已知 size 完整匹配且关联仍活跃时，只继承原客户端会话；不续发新增转存许可。停止、租约缺失、过期或新客户端观察清理关联，旧发布令牌和旧 proof 代次不能重新建立它。上述已准入 115 的关联不能由事件从零重建，也不把关联缓存当作 Redis 准入真相；尚未准入 115 的回退媒体活动按本节新增内部合同单独处理，仍不创建租约。
- `Progress + IsPaused=true` 表示暂停，不是 Stopped；`paused` 继续占用账号名额并使用更长 TTL。只有 Stopped 成功转发给 Emby 后才立即释放占用和活跃索引；对应新增转存许可撤销独立于租约是否存在，普通 proof 与媒体缓存保留。
- `HEAD` 不能创建 reservation 或 active，只有命中同 session 既有租约时才允许复用 115 候选，否则继续 Emby fallback。符合条件的首次/预加载/带 Range GET 在网关侧无法可靠区分，因此最多创建同 session 的一个短 reservation；重复 GET/Range 只能复用，任何视频请求都不能绕过成功的会话事件直接形成 active。

## 8. 身份与访问策略

网关在签发 302 前必须同时检查：

- AccessToken 哈希存在且未撤销。
- Token 绑定的 `ServerId` 与当前 Emby Server 一致。
- Ember 用户存在，且 `emby_id` 与 Token 用户一致。
- `is_active = true`。
- 用户未过期。
- `emby_disabled = false`。
- `emby_access_disabled = false`。
- 客户端未命中黑名单。
- 套餐允许直连播放，且未超过网关并发限制。
- 下载接口额外满足内容下载权限。
- 相同 Token 最近一次 `PlaybackInfo` 已被当前 Emby Server 成功接受，且 ItemId、MediaSourceId、PlaySessionId 与本次直连请求一致。

115 `302` 后视频字节不再经过 Emby；现有版本化合同和运行证据不能证明 Emby `SimultaneousStreamLimit` 会拦截这类分流播放，该效果保持“未证实”。Gateway 对实际 115 账号执行总占用校验。乘客选路和签发前均须核对车主生效分组已允许共享，撤权不撤销已签发的 CDN 连接。仅车队路径额外用已有用户索引对新增租约校验本人可用路数，不计算原服与直链合计并发。账号容量独立配置，车主按容量减在车人数后再受本人正数套餐上限约束，乘客各限一路。未参队的个人账号仍按配置与本人正数套餐上限取小，管理员账号仍按使用该账号的用户合计。详见[车队选路](./p115-playback-end-to-end-flow.md#私家车位)。

Token 映射只证明“该 Token 曾由该 Server 签发给该 Emby 用户”，不能单独证明 Token 此刻仍被 Emby 接受。首期必须把近期成功的 GET/POST `PlaybackInfo` 作为 115 加速授权证据；缺少证明的合法请求不能获得 302，但仍 fallback 到 Emby。Token 被撤销或用户状态变化后拒绝所有受保护请求并清除对应直链缓存和未签发会话；已经建立的 115 CDN 连接只能等到断线、重连或链接过期。

## 9. 失败与回退语义

- Token 缺失、重复、无法映射、已本地撤销、身份错配或用户硬状态拒绝：返回固定拒绝响应，不能继续转发 Emby，否则会绕过 Ember 本地安全门控。
- 请求已取消或 deadline：分别记录 `499/504`，不误报 Store outage；真实身份存储不可用仍拒绝，不能降级成未受控代理。
- DirectPlay 返回取消/deadline，或请求 context 在其完成时已经终止：分别返回空体 `499/504`，不再发起 Emby fallback；最终决策固定为 `reject + stage=direct_play + reasonCode=request_canceled|request_deadline_exceeded`。
- Principal 合法但没有近期 PlaybackInfo、证明过期、视频参数不完整或 MediaSource 不支持 Direct Play：除 §4.5 的缺 session 补查和 §4.7 的可信活跃会话重新核验外，不尝试 115 或停止尝试，透明转发原始请求到 Emby。
- 路径未命中 115 source、账号未配置/未验证/冷却、查重/Range challenge/秒传/目标复核失败时，直接转发权威请求到 Emby。
- 直链域名、过期时间、HeaderMode 或并发信息不兼容：不返回 302，直接回退 Emby。
- Emby fallback 保留客户端原始 method、Range、If-Range、实际视频 User-Agent 和应用认证 Header，不能重新拼装缩水版视频请求。仅旧 plain stream 按 4.5 修补权威 path/query 和 URL Token；新增扩展名 stream / 固定 original 的补查失败与 DirectPlay 回退保持原 URL/RawQuery。
- fallback 禁止改用 source 账号向客户端签发 115 直链。
- 已发出 302 后用户被禁用：阻止后续直链和 Token 使用，但不保证立即切断已建立的 CDN 连接。
- Emby 会话事件转发失败：返回真实失败状态并记录中文失败事件，不能伪造成功；`forwardState=not_attempted|attempted` 必须区分本地身份门控失败和已尝试上游转发。
- 开始和停止成功在 Info 分别记录 `playback_session_started/playback_session_stopped`；正常 Progress 成功只在 Debug 记录 `playback_progress_reported`，避免心跳刷屏。失败后同一请求 Token 的首次 Start/Progress 成功在 Info 额外记录一次 `playback_progress_recovered` 和 `interruptionMs`；关联键由进程内随机 seed 生成且永不输出，恢复观察最多 4096 条、TTL 6 小时，不保存原始 Token 或可跨进程复用摘要，只服务日志，不参与授权、并发或响应决策。
- 请求日志与事件成功/失败结果携带本地生成的 requestId；视频决策和已解析事件使用独立的进程种子 sessionRef 关联，不复用上述 Token 恢复观察键。Debug 在认证后记录 playback_event_received 及租约更新开始/成功/缺失/跳过，成功结果展示 reserved/active/occupied，Warn 更新失败补关联信息。所有新增观测不改变请求体、Emby 响应或 Redis 流转；范围与固定字段见 [播放链路日志](./p115-playback-end-to-end-flow.md#83-单条决策日志)。
- 设置中心数据库项 `LOG_LEVEL=debug` 时，每个经过 Gateway Handler 的请求收尾写一条 `code=request_completed` 脱敏摘要：记录有界 method/Host/原始 path、query key 名称/数量、route、pathMode、statusCode、success/failure、耗时、直接 Token Header 数量、应用头 scheme/Token presence、query Token source 数量/状态、已知 User-Agent family/version。API 保存后 Gateway 最多在 5 秒内从进程缓存刷新；TTL 到期后的并发请求只触发一次数据库读取，读取失败保留上一次有效级别且不改变请求结果。默认 `info` 不逐请求打印该详细摘要；任何级别都不得记录 query value、Header 原值、Cookie、Token 或 Authorization 内容。
- 每个视频请求在默认 Info 额外只写一条最终决策日志，并把人工可读结论放在行首：直链成功使用 `code=direct_play_redirect message="115直链成功" result=success statusCode=302 target=p115 targetState=created|reused`；DirectPlay 失败使用 `code=direct_play_fallback message="115直链失败，Emby已返回回退响应头|Emby回退失败" directPlayResult=failure fallbackResult=success|failure fallbackTarget=emby`；本地媒体源命中使用 `code=local_media_served message="本地硬盘播放" result=success|failure target=local`，附 `sizeVerified=true|false` 与 `localResult=completed|client_closed|interrupted`，`interrupted` 或失败状态码（如 `416`）记为 `result=failure` 与 warn；其他 fallback 和 reject 分别使用 `code=playback_fallback`、`code=playback_rejected`。代理取消另使用 `code=playback_canceled result=canceled statusCode=499 proxyErrorCode=request_canceled`，保留原 decision/stage/reasonCode，不再判断回退成功/失败，也不输出故障级别日志。全部继续记录 `decision=redirect|fallback|reject`、固定 `stage/reasonCode`、`fallbackSource` 和必要 ID/耗时。进入 DirectPlay 后还记录 quoted `mediaPath/embyPathPrefix/sourceRootId/mappedRelativePath`。Debug 不重复生成第二条决策，日志不建表、不进入数据库。
- `reasonCode=playback_intent_required` 是策略跳过，保持 `code=direct_play_fallback`，但使用 `directPlayResult=skipped` 和“无起播许可，跳过新增转存；Emby已返回回退响应头|Emby回退失败”。上游真实状态、`fallbackResult` 及 info/warn 继续按实际响应记录；404 不伪装成成功，真正 Provider 失败也不会被降成 skipped。
- 完整媒体 Path 已按运维排障需求明确允许进入持久日志；仍禁止记录 Token、Cookie、完整 SHA1、115 URL、PlaybackInfo 原始响应、Provider 原始错误或 Emby 代理原始错误。
- Provider 失败只允许补充固定 `providerOperation=resolve_source_path|hash_source_preid|rapid_upload|hash_source_challenge|rapid_upload_retry|verify_playback_target|search_playback_target|get_download_url`；账号加载失败只允许补充 `accountRole=source|playback`。未知诊断值必须丢弃，不能进入日志。

首期决策日志枚举固定如下；实现可以在同一 `reasonCode` 下补充脱敏上下文字段，但不能把原始错误字符串当作新枚举：

| decision | stage | reasonCode |
| --- | --- | --- |
| `reject` | `identity` | `token_missing`、`token_invalid`、`token_ambiguous`、`token_unmapped`、`token_revoked`、`identity_mismatch`、`identity_store_unavailable`、`request_canceled`、`request_deadline_exceeded` |
| `reject` | `user_state` | `user_unavailable`、`user_expired` |
| `reject` | `direct_play` | `request_canceled`、`request_deadline_exceeded` |
| `fallback` | `route` | `route_not_accelerated`、`request_not_eligible` |
| `fallback` | `proof` | `playback_proof_missing`、`playback_proof_expired`、`playback_proof_mismatch` |
| `fallback` | `eligibility` | `direct_play_disabled`、`client_incompatible`、`concurrency_limited`、`media_not_direct_play` |
| `fallback` | `direct_play` | `invalid_request`、`path_not_mapped`、`account_unavailable`、`accounts_same`、`provider_unavailable`、`provider_protocol`、`file_unavailable`、`rapid_upload_unavailable`、`target_unavailable`、`download_incompatible`、`store_unavailable`、`lock_unavailable` |
| `redirect` | `direct_play` | `direct_play_ready` |
| `local` | `direct_play`、`eligibility` | 沿用 DirectPlay 未产生 `302` 时的 `reasonCode`（如 `personal_account_missing`、`provider_unavailable`）或 `direct_play_disabled` |

本地媒体源启用时，未命中的 fallback 额外记录固定 `localReason=local_not_mapped|local_path_invalid|local_missing|local_not_regular|local_size_mismatch|local_open_failed`；未启用时不输出该字段。本地源合同见 [端到端流程 1.5 节](./p115-playback-end-to-end-flow.md#15-本地媒体源硬盘优先可选)。

`fallbackTarget=emby` 时，`fallbackSource` 只允许固定值：`client_request`、`container_recovered`、`playback_info_direct_stream`、`playback_info_extension_stream`、`playback_info_augmented_stream`；redirect/reject 留空。它只描述交给 Emby 的请求来源，不包含 URL、Container、Token 或媒体路径。

所有决策日志记录 `statusCode`；fallback 以最终 Emby 状态明确生成 `fallbackResult=success|failure`，已取得 Emby 响应时再记录 `upstreamStatus`，代理传输失败只记录固定 `proxyErrorCode`，禁止输出上游原始错误。redirect 不打印空 `fallbackSource`、零值 `upstreamStatus` 或空 `proxyErrorCode`，其他结果也省略无意义的空 task/映射字段。该日志描述 Gateway 对本次请求选择的路径和 HTTP 结果；`302` 仍只证明 Gateway 已返回重定向，不证明客户端已从 115 CDN 读取媒体字节。

代理上游返回（含包装后的）`context.Canceled` 时统一返回空体 `499`，不记录上游故障错误；普通请求只保留 Debug 取消诊断，视频回退保留单条 Info `playback_canceled` 决策。真实连接错误仍按既有 `502` 处理，不能把取消归为 Provider/账号故障。

## 10. 合同测试要求

2026-10-25 首轮回归包括：图片独立于网页开关及无效 Token 不降级、三类会话大小写与停止收口、live binding 下固定会话重新核验与全部取消/发布乱序、默认严格和可选兼容的锁内 GET 准入、HEAD 禁写、策略读取失败不扩权及旧 proof 不能借新授权。正式用例位于 `client_surface_compatibility_test.go`、`playback_revalidation_test.go`、`transfer_trigger_test.go` 与配置专项。

后续协议增量新增 `authorization_scheme_test.go`、`client_protocol_regression_test.go`、`stream_first_test.go`，覆盖 scheme 大小写、复杂响应/多源/实际视频 UA/条件 Range/非加速透传，以及 4.5 新增形态、原请求回退和原有权限/发布隔离。定向红绿回归、全量非数据库 Go 测试、Gateway/DirectPlay/EmbyToken race、vet/build 与独立代码审查均已完成；执行入口见[测试指南](../runbooks/testing.md)，结果见[主计划第 7 节](../archive/plan/architecture/gateway-client-compatibility.md#7-后续协议兼容改进2026-10-25)。本轮不新增 Web UI、配置、migration 或 CORS，未部署，真实客户端验收仍单独记录。

实现前后至少覆盖：

1. `AuthenticateByName` 的 identity/gzip/deflate/br 响应透明转发、HMAC-SHA256 映射和明文不落库；Brotli 成功、损坏、解码后超限及映射写入失败都必须保持原状态、Header 和字节。
2. GET/POST `PlaybackInfo` 的请求和关键响应字段夹具。
3. 三类原始视频流路径的 `GET`、`HEAD`、query、302、Emby fallback 和安全 reject 行为。
4. 下载接口仍受通用 Token 门控，保留上游下载授权/拒绝响应，不进入 115 播放编排；不把此测试写成新增套餐下载权益。
5. 字幕接口不被视频拦截器误判。
6. Playing、Progress、Stopped 的合法、非法、超大和不支持编码请求体逐字节到达 fake Emby；开始/停止、Progress 失败及失败后单次恢复日志包含固定 code、中文 message、有界会话字段和真实状态，正常 Progress 成功只在 Debug 输出。
7. 重复 `HEAD`、Range 和重连不会重复计并发。
8. Quick Connect 等未覆盖入口不会被错误当作已支持。
9. Debug 请求完成日志覆盖上游成功与本地拒绝，能区分 `X-Emby-Token` 缺失/空值/存在/歧义和应用认证头内嵌 Token 状态；Info 默认不输出该详细摘要，两种级别都不包含任何凭证或 query value。
10. Infuse 内嵌 Token、`X-Emby/X-MediaBrowser` Token Header、固定 query aliases、大小写变体、多来源同值、冲突、重复、空值和非法应用头保持上述接受/拒绝语义。
11. 单 Token、单设备和用户全部撤销只影响各自范围；硬撤销后请求拒绝，动态到期/套餐拒绝不错误写入 `revokedAt`。
12. `lastSeenAt` 限频、ServerId/EmbyID 错配拒绝、并发登录幂等 upsert，以及数据库/日志/JSON 均不包含 Token 明文。
13. 302 要求相同 Token 的近期成功 PlaybackInfo；缺少/过期证明时合法请求 fallback Emby，撤销后缓存重用和原始 Emby 公网绕过仍失败关闭。
14. 每个视频请求只产生一条脱敏 `redirect/fallback/reject` 日志；普通及新增首请求 fallback 保持原始请求，只有旧 plain stream 按 4.5 重建权威路径，同时保持 method、Range、应用 Header 和非身份参数语义。
15. 三种原始视频路径只有完整静态播放参数和匹配 Container 时调用 fake DirectPlay；manifest、参数缺失、无效候选和所有类型化 DirectPlay 错误均进入 fake Emby fallback。
16. 特殊 path 与 Gateway 消费的 query key 大小写不敏感但不重写原始请求；尾斜杠、额外层级、duplicate logical key 和 alternate escaping 继续失败关闭。
17. PlaybackInfo 含 `MediaStreams: []` 时客户端响应逐字节保持，SenPlayer/Yamby 等 UA 不改变认证或代理路径。
18. Store 请求取消/deadline、坏连接/连接关闭/EOF/网络超时的一次幂等只读重试、非重试 PostgreSQL 响应错误，以及最终固定原因与连接池诊断均有测试。
19. 用户条目 identity/gzip/deflate/br 响应逐字节保持；按需 PlaybackInfo 失败、仅由条目 Container 恢复 plain stream fallback 时，DirectPlay 调用次数必须为零。
20. 4.5 的合格无会话首请求使用当前用户 Token 补取 PlaybackInfo；扩展名 stream / 固定 original 的 Container/DeviceId/参数白名单、Size=0、strict/compatible、HEAD、失败原请求保持均有 fake 回归。压缩响应、source/item 错配、重复 source、非法 Container、上游非 200、取消/超时、singleflight 和 proof 复用继续复用既有回归，内部 URL 与日志不含 Token。
21. 旧 plain stream 的 115 不可用时，合法 DirectStreamUrl fallback 返回 fake Emby `200/206`；绝对 URL、错 Item/source/session/container、encoded path、manifest 被拒绝，URL Token 被删除并替换为当前用户 Header；DirectStreamUrl 缺失时固定使用 `stream.{Container}`。新增形态不套用此重写。
22. Web 开关默认值、无环境变量回退、连续数据库读取实时变化、开启透明代理、关闭不访问上游、读取失败 `503`、受保护 `/web` API、Item Image GET/HEAD/root/无 Index/合法与非法 int32 Index/修改/encoded/动态段边界、非法/携 Token Web path 和根 WebSocket `101` 均有 fake 合同测试；日志不得包含 query Token。
23. 三种应用头中的 Emby/MediaBrowser scheme 标准、小写和混合写法一致；Token 大小写、quoted-string、重复、冲突及非法 grammar 不放宽，诊断分类与准入识别一致且不泄露原值。
24. 多媒体源按 ID 选取，音轨/字幕/空数组/未知字段原字节保持；实际视频 UA、Range/If-Range 的 200/206/416 与 HEAD 合同锁定。普通字幕/HLS/Audio/Download/Sync 继续受保护透传，不能从 fake 推导新增加速或真实客户端兼容。

所有测试必须使用 fake Emby Server 或固定 fixture，禁止请求真实 Emby。

2026-10-17 A–C 补充 fake 回归覆盖 `file_unavailable` 的单条 fallback、代理取消 `499` 与非故障日志、已取消请求的成功 Stopped 释放、设备/Token 摘要合并键、匹配身份的最新证明复用，以及 proof/许可/关联的 mapping 配额与满载替换。源读取预算通过假时钟验证，未使用真实 Emby/115 或播放器证明这些新行为。

## 11. 待实机确认清单

真实只读验证需要用户明确授权，至少确认：

- 目标 Emby Server 的 `ServerName` 和完整可公开身份边界；Version 与非空 Id 已确认。
- Infuse PlaybackInfo、视频、字幕和进度的实际 path/query/Token 组合；登录和普通资源路径已确认。
- SenPlayer、Yamby、VidHub、Fileball、Conflux 与官方 Emby 客户端实际使用的 Token carriers、大小写和 DeviceId/客户端名称稳定性。
- Infuse 对 `302`、`HEAD`、`Range`、UA 和文件名的处理。
- 客户端是否始终携带 `PlaySessionId`、`MediaSourceId` 和设备标识。
- 新增显式 Static、无会话的扩展名 stream / 固定 original 在目标客户端的选源、首播、续播与回退；原文件缺 Container 或缺 Static 的请求不能借本轮扩展获得新准入。
- Direct Play、Direct Stream 与 Transcode 三种情况下的实际请求差异。
- 目标 Emby `GET /`、完整 `/web` 静态资源、登录、Primary/Backdrop 和 WebSocket 已完成浏览器实机确认；未来 Surface 扩展仍须按相同证据等级补合同。
- 目标 Emby 4.9 实例是否提供可安全调用的单 Token、单设备或会话撤销接口；确认前只能宣称 Ember 网关本地撤销。

以上未确认项不能作为实现完成的依据。

### 诊断补充：源读取与回退响应头（2026-09-29）

DirectPlay 源读取本地预算耗尽使用 `reasonCode=source_read_timeout`，保持 Emby 回退；Provider 失败可带固定 `providerStage/providerReason/providerHTTPStatus`。回退响应头到达时记录 `fallbackPhase=response_headers`、`fallbackHeadersMs`，`fallbackResult=success` 仍仅表示该 HTTP 状态的成功分类；中文改为“Emby已返回回退响应头”，不代表客户端完成播放。2026-09-29 样本中 115 等待约 10 秒后，Emby 另等约 24.6 秒才返回头；缩短源读取预算不能证明 Emby 端延迟已解决。
