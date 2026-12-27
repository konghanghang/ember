# 部署排障

这份文档只保留部署期最常见的检查动作和恢复动作。

## 先做最小检查

```bash
cd infrastructure/docker
docker compose ps
docker compose logs --tail=100 ember-api
# 启用 gateway profile 时：docker compose logs --tail=100 ember-gateway
docker compose logs --tail=100 ember-bot
curl http://localhost:8080/health
# 启用 gateway profile 时：curl http://localhost:8081/health
curl http://localhost:8000/health
```

如果这几步都看不懂，就别急着改配置，先把报错抄清楚。

## 常见问题

### 1. `postgres` 不健康，API 起不来

检查：

- `docker compose ps` 中 `postgres` 是否为 `healthy`
- `DATABASE_URL` 是否真的指向当前 PostgreSQL
- 宿主机或数据库侧的认证是否允许当前连接

辅助命令：

```bash
docker compose logs postgres
docker compose exec postgres psql -U postgres -d ember -c '\dt'
```

### 2. API 健康检查失败

检查：

- `ember-api` 日志是否有数据库连接错误
- `JWT_SECRET`、`CONFIG_ENCRYPTION_KEY` 是否为空
- `EMBY_URL`、`EMBY_API_KEY` 是否写成了占位值

辅助命令：

```bash
docker compose logs --tail=200 ember-api
curl http://localhost:8080/health
```

### 3. 管理员没有自动创建

优先看 API 日志里是否出现：

- “跳过 admin 初始化”
- “已生成临时口令，请立即登录并修改密码”

结论很直接：

- `ADMIN_PASSWORD` 没配：仍会创建管理员，但会生成临时口令并要求首次改密
- 数据库里已有 admin：不会重复创建

### 4. Gateway 重启或健康检查失败

检查：

- 设置中心 `EMBY_URL` 是否指向容器可访问的原始 Emby，而不是 Gateway 公网地址
- `EMBY_API_KEY` 是否有效，目标 Server 是否仍为固定兼容版本
- `CONFIG_ENCRYPTION_KEY` 是否与 API 完全一致
- `PLAYBACK_GATEWAY_PORT` 是否正确映射到 Gateway 固定的容器内 `8081`
- gateway profile 的 `redis` 是否 healthy，API 与 Gateway 的 `REDIS_URL` 是否指向同一实例

辅助命令：

```bash
docker compose logs --tail=200 ember-gateway
curl http://localhost:8081/health
```

新环境尚未配置 Emby 时 Gateway fail-fast/restart 是预期；先通过 Web/API 完成设置，不要通过放宽身份核对让进程假启动。

Gateway 在通用 `ember: command=gateway code=process_failed` 之前会打印一条脱敏原因日志：

```text
[PlaybackGateway] code=process_failed stage=<runtime_init|runtime_run> reasonCode=<fixed-code> errorType=<type>
```

常见 `reasonCode`：

| reasonCode | 含义 |
| --- | --- |
| `database_url_invalid` | `DATABASE_URL` 缺失、带首尾空白或换行 |
| `encryption_key_invalid` | `CONFIG_ENCRYPTION_KEY` 缺失、带首尾空白或换行 |
| `emby_url_unavailable` | 设置中心没有可用的 `EMBY_URL` |
| `emby_api_key_unavailable` | 设置中心没有可用的 `EMBY_API_KEY`，或现有密文无法用当前根密钥解密 |
| `upstream_identity_failed` | 无法从原始 Emby 取得合法 ServerIdentity；检查网络、API Key、HTTP 状态和响应合同 |
| `upstream_version_unsupported` | Emby 版本不在 Gateway 支持范围 |
| `runtime_dependency_missing` | Token/DirectPlay 等运行依赖构造失败 |
| `listen_failed` | 固定监听端口 `8081` 不可用，通常是端口已被占用 |
| `serve_failed` / `shutdown_failed` | HTTP Serve 或 graceful shutdown 失败 |

Redis 不可用通常不会产生 `process_failed`：客户端构造不执行网络探测，实际请求会在固定短超时后记录 `reasonCode=redis_unavailable` 并走 Emby fallback，用户账号页显示“用量不可用”。先检查：

```bash
docker compose --profile gateway ps redis ember-gateway
docker compose --profile gateway logs --tail=200 redis ember-gateway
```

不要通过固定 Redis 版本、增加多 Gateway 补偿或从 `playback_transfer_tasks` 回放计数来绕过故障。当前合同接受 Redis 数据丢失后从零开始；如果使用外部 Redis，只核对私有 `REDIS_URL` 的网络、认证和通用 Lua/Sorted Set/TTL 能力，禁止把连接串或完整 Key 粘进日志。

日志不会输出原始错误文本、数据库 DSN、Emby URL、API Key 或响应体；不要为了排障把这些值手工打印出来。

#### 客户端无法登录或登录后立即失败

先记录部署镜像的版本/提交、Emby Server 版本、客户端版本与平台，以及失败操作的时间和时区。以下步骤由部署者在现有服务上执行；AI 不因本文存在而自动发起真实客户端验证。

1. 在 Ember 后台设置中心把 `LOG_LEVEL` 临时改为 `debug`。API/Gateway 不读取同名环境变量；等待至少 5 秒后发起一次客户端登录，Gateway 在业务请求边界刷新配置，无需重启。若没有 Debug 摘要，检查是否存在 `log_level_refresh_failed`，不能只凭保存设置就认定 Gateway 已生效。
2. 在实际部署使用的 Compose 目录读取该时间窗口的日志；同一时间尽量只复测一个客户端，避免把其他客户端的成功映射当成本次结果。

   ```bash
   docker compose logs --since=5m --tail=500 ember-gateway
   ```

   重点保留相邻的 `request_completed`、`authentication_*`、`token_*`、`upstream_unavailable` 和 `[EmbyToken]` 行。`request_completed` 包含 method、path、route、状态、认证载体数量和客户端 family/version；不包含 Token 值。排障共享前隐藏主机名、用户/设备/映射标识及媒体路径，禁止附上真实密码、Token、完整认证头、query value 或外部响应体。

   若 `embeddedTokenState=unparseable`，同时查找同一 `requestId` 的 `code=application_header_parse_failed`。新增诊断仅在 Debug 输出，使用现有身份解析器的失败分支，不改变请求或认证结果：

   - `reasonCode` 区分 `empty_header`、`header_too_long`、`invalid_utf8`、`header_line_break`、`unsupported_scheme`、`expected_field`、`invalid_field`、`duplicate_field`、`expected_equals`、`expected_value`、`expected_quote`、`unterminated_quote`、`invalid_escape`、`control_character`、`invalid_value` 和 `expected_comma`。
   - `field` 仅输出 `client/device/device_id/version/user_id/token/other/none`；未知字段名不输出原文。
   - `offset` 是原应用头中从零开始的字节偏移，头部级错误无法定位时为 `-1`；`characterClass` 只区分引号、分隔符、百分号、空白、控制字符、输入结束和 `other` 等固定类别，不输出字符原值。
   - 例如 `reasonCode=expected_quote field=token offset=11 characterClass=single_quote` 表示 Token 值在期望双引号的位置使用了单引号；这是诊断格式示例，不代表任何真实客户端已确认采用该语法。非 Token 元数据已允许 HTTP token 形式，`expected_value` 表示值开头既不是双引号也不是合法 tchar。结合 `route/statusCode` 判断影响：认证路由 `200` 可以与旁路解析失败并存，受保护请求出现 `token_header_invalid` 才表示本地拒绝。

   本地 GoLand 排查时，重启正确的 `cmd/ember gateway` 进程后，由操作者复现一次客户端请求；在 `services/api/logs/gateway-YYYY-MM-DD.log` 中按上述两种 code 和 requestId 取证，无需打印认证头或手动查看 Token。

   排查“同一客户端直连源站能登录、经过 Gateway 返回 `401`”时，同时按 `requestId` 收集 `authentication_request_shape`、`authentication_upstream_response` 和 `request_completed`。前者只观察代理已经读取的最多 `16 KiB`，记录 `contentType/bodyState/usernameState/pwState/passwordState`，没有用户名、密码、长度或摘要；`bodyState=valid_json` 时字段状态为 `missing/null/empty/present/invalid_type/duplicate`，其他 body 状态的字段均为 `unknown`。`pwState=missing` 与 `passwordState=present` 只能证明客户端采用了不同字段，不能据此自动改写登录 body；`present` 也不等于凭据验证通过。上游响应日志才直接证明代理实际取得的上游状态；若请求体尚未读完、超限、压缩或非 JSON，不能把 `unknown` 当成密码缺失。Info 不捕获登录 body，也不输出这组诊断。
3. 按下表判断失败阶段；仅凭时间相邻不能证明两条日志属于同一请求，缺少客户端/路径关联时标记“未证实”。

   | 证据 | 判断与下一步 |
   | --- | --- |
   | 旧版 `code=application_header_invalid route=authentication` | Gateway 在请求到达 Emby 前返回 `401`，不是 Emby 已判定密码错误。修复提交 `e611675` 已移除此登录门槛；新部署仍出现时先核对运行镜像和实例版本 |
   | `code=authentication_metadata_unavailable reasonCode=application_header_invalid` 等 Debug 记录 | 新版仅表示审计元数据无法采集，请求继续转发；不能把其中的 reasonCode 当成旧版本地拒绝 |
   | 已确认运行修复版本，`request_completed route=authentication statusCode=400/401/403/500` | 精确认证路由保留了上游返回的状态；结合 Emby 侧同一请求证据判断原因，不能把所有 `401/403` 都归为密码错误 |
   | `authentication_upstream_response statusCode=401` | 已直接观察到上游认证响应 `401`；结合相同 `requestId` 的请求字段状态、同一源站直连结果和服务端日志定位差异，不能仅凭最终状态判断字段值正确与否 |
   | `code=upstream_unavailable`，请求返回 `502` | Gateway 到上游的真实传输失败，先核对可达性与上游运行状态，不按凭据错误处理 |
   | `499`，视频为 `playback_canceled + proxyErrorCode=request_canceled`，普通代理仅有 Debug 取消诊断 | 代理请求已取消，不误判为 Emby/115 宕机；视频保留单条 Info 决策，不代表客户端收到回退视频 |
   | 登录 `200`，同时有 `authentication_response_invalid`、`authentication_response_decode_failed`、`authentication_response_read_failed`、`authentication_response_too_large` 或 `authentication_mapping_failed` | 上游成功响应已透传，但本地映射未建立；继续检查有界旁路解析、上游身份与用户绑定、存储错误。不能将客户端拿到 `200` 等同于整条登录链路通过 |
   | 登录后出现 `token_header_invalid` 或 `token_rejected` | 查看失败请求的 path、载体数量和固定原因。前者涉及 Token 缺失/无效/歧义；后者涉及映射、撤销或身份不匹配。需与本次登录关联，不能用别的客户端的映射成功日志排除问题 |

4. 复测结束后将 `LOG_LEVEL` 恢复为 `info`，按同一业务请求刷新机制生效。取证摘要只记录脱敏结果，不把整段生产日志写入仓库。

`Latest/Resume` 的旧 `item_container_snapshot_unusable` 是列表路由被误当详情后的旁路观察错误，不是登录拒绝证据；该误判已由 `c82064e` 修复。`direct_play_fallback ... statusCode=206` 属于播放回退结果，不能解释前面的登录失败。

部署认证修复后，按同一客户端依次复测：登录、媒体库与图片加载、打开详情、实际播放、字幕及进度/停止上报。分别记录“通过/失败/未执行”，并确认 Infuse、SenPlayer 的既有使用路径没有回归；`302/200/206/204` 日志只能证明对应 HTTP 步骤，不能代替播放器实际出画、声音或字幕结果。把部署提交、双方版本、平台、日期/业务时区及分项结论补入客户端兼容矩阵，未实测项不得写成已兼容。

#### Yamby 首页图片返回 404 或 503

现有合同允许的无 Token 精确 `/emby/Items/{Id}/Images/{Type}[/{Index}]` GET/HEAD 已从 Web Surface 分离，使用 `route=item_image` 原样请求 Emby。关闭网页或网页配置读取失败不再决定图片响应；携有效 Token 图片仍走普通身份门控。

- 图片仍出现 `route=emby_web`、`web_surface_disabled` 或 `web_surface_config_unavailable`：先核对部署提交和流量实际进入的实例；这是旧版图片与网页开关耦合的路径，不应通过开启整套 Web UI 修复新版本图片。
- `route=item_image` 的 `404/503`：核对同一请求的 Emby 响应或上游传输错误，不再归因于网页配置缓存；HTTP 成功仍需确认图片类型和实际显示。
- `token_header_invalid/token_rejected`：检查 Token 载体及实时用户资格；无效 Token 不能降级成匿名图片。root 无 Token `/Items/.../Images/...`、编码/尾斜杠/非法 Index 等未获合同许可的形态仍受保护。

历史版本因配置请求取消而短暂返回图片 `503` 的排查记录仍只适用于旧链路。真实 Web 页面仍使用原五秒缓存及取消隔离规则，不能仅凭 `errorType=*errors.errorString` 判断取消。部署后由操作者重新进入客户端首页确认图片显示，未执行时保留“未实机验收”。

#### SenPlayer 没有首次转存或续播转回 Emby

在设置中心“媒体集成 → 115 首次转存策略”核对 `P115_TRANSFER_TRIGGER_MODE`。默认严格模式仍要求 JSON 明确起播，SenPlayer 已记录的 query false/body 缺字段只允许复用已有目标。管理员显式选择兼容模式后，合格原文件视频 GET 可以首次转存；此模式也可能让详情预读消耗转存额度，HEAD 始终不新增转存。

最终视频日志的 `transferTrigger=explicit_playback|compatible_request|existing_target|policy_denied` 分别表示明确许可、兼容准入、既有目标复用和策略拒绝。策略拒绝仍使用 `playback_intent_required`；若伴随 Debug `transfer_policy_unavailable`，应检查配置读取或非法值，不能当作 115 账号失效。正常配置更新最多经过一个五秒缓存窗口收敛，已开始的转存不会因关闭模式回滚。

固定会话五分钟后重新请求 Range 时，只有先前成功 302 建立、并由成功租约事件续活的 session binding 才能补查。查看 `playback_info_revalidation_started/revalidated/revalidation_failed` 与最终视频决策；无活跃关联继续回退。补查使用当前用户 Token，保持原会话并核对媒体身份，不延长旧 proof 或重授严格起播许可。停止、关联过期、身份/媒体变化、所有等待者取消或较新客户端响应会阻止旧结果发布。

#### 慢起播、重复 GET 与播放名额异常

需要包端证据时使用 [Gateway 抓包与播放排查](./gateway-packet-capture.md)：脚本位于 `scripts/gateway-capture/`，支持参数化 SSH 跳板、已有容器 PID 发现与离线分析，原始包和分析产物放在仓库外。

preID/challenge 读取使用独立的源取链和 CDN Range 窗口，各最多 5 秒，名义窗口之和为 10 秒；当前 Service/Adapter 不再额外套竞争的 10 秒总定时器，仍受加速总 deadline 与客户端取消约束。查看 Debug `source_range_completed sourceDownloadMs/rangeReadMs/durationMs`，再对照各自的 `provider_operation_completed stage=download_url|source_range`：前者区分取链与实际读取，后者区分 DNS、建连、TLS、等待响应头等阶段。取链失败时不会继续请求 CDN；本地预算耗尽仍为 `source_read_timeout`，不应据此判定账号失效。旧版本的 `source_range` trace 包含内嵌取链回调，不能直接把其 `firstByteMs/connectMs` 当作单次 CDN 请求指标；先核对部署提交与合同文档。

按需 PlaybackInfo 只合并相同 mapping/item/mediaSource/device/Token 摘要；证明复用先筛选完整身份。proof、独立起播许可与播放关联各自最多 4096 条、每 mapping 64 条，满载优先淘汰本 mapping 最旧记录；不能仅凭一次缓存 miss 断言账号故障。停止事件被 Emby 成功接受后，租约更新有独立 2 秒预算，客户端此后断连不阻止释放；Emby 未接受或本次 Redis 更新失败仍按原 TTL 收口。解绑后的本地 UID 桶可能保留未回满余额/等待队列，随后自然回收；这与仍受原 TTL 约束的 Redis 播放占用是两类状态。

秒传初始化的 `provider_operation_completed stage=rapid_upload` 只描述上传 POST；获取上传信息仍是独立 `cookie_get` 观测。`rapidUploadMs` 已包含整个业务调用，不能再次叠加这两条 HTTP trace 的耗时。这里只读取已获授权的日志；真实复现仍须单独授权。

文件与账号故障先按 [运行期失败分类](../reference/p115-cookie-playback-contract.md#102-运行期失败分类) 区分：`file_unavailable`、秒传业务结果拒绝和本地文件校验不写账号故障；即使 reason 为 `provider_protocol`，也要核对具体操作是否存在健康回写。检查 `providerReason`、`networkPhase` 和 `providerHTTPStatus`。传输中断、裸 `403` 和未知业务拒绝不触发冷却。Cookie API HTTP `429` 或业务码 `590075` 触发限流冷却，`911` 触发验证冷却。业务码可查 `providerErrorCode` 与 `providerErrorCodeField`，字段缺失时不要推断账号风控。

在设置中心临时开启 `LOG_LEVEL=debug`，等待至少 5 秒后分别复现“仅打开详情”和“点击播放直到出画，再停止”。记录客户端版本、平台、部署提交及操作时间，不收集原始鉴权 Header、事件 body 或 CDN URL。

1. 找到 `video_request_started`，按 `requestId` 串起该请求。`rangeKind` 和合法字节区间帮助比较重复读取形态；`purpose/secPurpose` 仅作辅助，不能凭缺失标记就判断不是预加载。
2. 查看 `playback_info_request_observed`：`source=client` 是客户端主动请求，`source=gateway` 是实际内部补查；`playback_info_reused_on_demand source=proof_cache` 表示没有新补查。按 `itemRef` 关联同一登录/设备/条目的请求、`playback_info_response_observed` 和 `video_context_resolved`，再按 `requestId/sessionRef` 对照视频及事件。比较“仅详情、点击播放、停止后再次播放”的 `bodyState/isPlayback/enableDirectPlay/enableDirectStream/enableTranscoding/autoOpenLiveStream/startTimeTicks/currentPlaySessionId/mediaSourceId/deviceProfile`。`missing` 不等于 false，body 无法解析时不能推断字段缺失；这些固定状态只供观察，不据此拦截。内部补全、PlaybackInfo 成功或 `IsPlayback=true` 均尚不能单独证明用户点击播放。
3. 按 `direct_play_step step=... phase=started|finished` 找等待位置。尚未看到 finished 时，只能说明日志窗口内没有返回记录；取消、进程中断或日志级别变化也要排除。mediaResolutionCache=hit 时不应出现源解析/查重/取链步骤；先看本次请求的最终决策再判断失败原因。
4. 回退时比较 `video_fallback_headers` 与 `video_fallback_completed` 的 durationMs：前者为等待上游响应头，后者包含代理后续处理；两者起点相同，不能相加。没有 headers 且 upstreamStatus=0 表示未观察到上游响应头，不是 Emby 返回了状态码 0。
5. 画面开始后按 `sessionRef` 对照视频请求与播放事件，查看 `playback_event_received` 的 snapshotState，以及 `playback_lease_updated/not_found/skipped/update_failed`。成功更新应能看到 active/paused 等状态和用量；不同进程的 sessionRef 不可直接比较。Stopped 成功转发并释放租约不意味着清除短期媒体缓存。
6. 复测后恢复 Info。Gateway 只观察自身及 Emby 上游，302 后客户端访问 CDN 的状态、字节和首帧时间仍需客户端侧证据，不能由这些日志推断。

#### 播放器正在播放，控制台用量仍为零

先刷新控制台页面，区分页面快照未刷新与后端读取到零。播放器出画不等于本次创建了新的 115 文件，也不证明 Redis 租约仍存在；已有文件复用不消耗转存额度，302 后视频字节直接来自 CDN。排查使用已经下载的 API/Gateway 日志，不需要启动服务或请求真实外部系统。

1. 按操作时间查看 Gateway 的最终 `decision=redirect|fallback`。`redirect + preexisting=true` 表示复用已有文件，小时/每日转存不增加是预期；fallback 不建立新的 115 播放租约。核对日志的 `userId` 是否为当前控制台用户。
2. 新文件以 `transfer_quota_committed` 的 `added` 和 `transferHourlyUsed/transferDailyUsed` 确认是否记账。`transfer task 成功` 出现在记账之后；`targetState=created`、任务成功和客户端播放成功是不同证据。出现 `transfer_quota_commit_failed usageAvailable=false` 时，不得把未确认结果解释成成功记账。按当前合同，这类故障保留文件，后续复用可能不再补计。
3. 在设置中心临时开启 `LOG_LEVEL=debug` 后，API 立即生效，Gateway 在后续请求边界最多约 5 秒刷新级别。刷新控制台，查看 API `p115_user_usage_read` 的用户、播放及转存计数、`businessTimezone` 和日窗口；同一用户的 Gateway 写入非零、API 相近时间读取为零时，私下核对双方实际运行配置是否使用同一 Redis 实例与数据库编号、相同身份及业务时区。API 能读到一个空 Redis 库时仍会合法返回 `usageAvailable=true` 和零，不能只凭该标记证明读写端一致。不要打印 DSN 或凭证。
4. 播放路数另按同一 Gateway 进程的 `sessionRef` 查看 `playback_event_received` 与 `playback_lease_updated/not_found/skipped/update_failed`。GET 首先只有 30 秒 reservation，成功 Playing/Progress 才续为 2 分钟 active；暂停为 15 分钟。事件缺失、被拒绝或身份不匹配会使租约到期，即使 CDN 播放仍在继续。`not_found` 不会复活过期租约，不能直接通过延长 TTL 或创建缺失租约掩盖原因。
5. 收集同一时间段的 API 与 Gateway 脱敏日志后恢复 Info。新日志随包含本改动的版本上线后才可见；旧日志缺少这些 code 不证明对应步骤没执行。未取得实际日志前，读写端不一致、事件间隔或身份错配都只能作为待核对原因。

### 5. Web 能打开，但页面请求 API 失败

检查：

- `ember-api` 是否真的已启动
- 前端容器日志是否有静态资源或代理配置异常

辅助命令：

```bash
docker compose logs --tail=100 ember-web
curl http://localhost:8080/health
```

### 6. Bot 401 或收不到 Telegram 回调

检查：

- 入群按钮依赖验证消息 ID 回填。遇到 409 先核对是否已验证、已放行、已超时或回填失败。封禁需要同一操作者在同一 Bot 进程中二次确认。
- 手动封禁未确认成功时，核对 `BOT_NOTIFY_URL`、内部密钥、Bot 的封禁权限及 `[GroupVerify]` 日志。Telegram 操作与数据库提交无法跨系统原子完成。回执丢失或提交异常时，先核对群黑名单、验证记录与操作审计，避免盲目重试。
- `TELEGRAM_WEBHOOK_SECRET` 是否与 Telegram 侧一致
- `WEBHOOK_URL` 是否是公网可访问地址
- `INTERNAL_API_SECRET` 是否与 API 侧完全一致

辅助命令：

```bash
docker compose logs --tail=200 ember-bot
curl http://localhost:8000/health
```

若 polling 模式在更新后提示 `Polling 模式已有其他 Bot 实例持锁`，先检查旧实例是否仍在运行，以及旧实例的关停日志是否出现 `endpoint=release_polling_lock` 错误。旧实例已退出时，给未释放的租约留出最多 90 秒自然到期，让容器按重启策略重试。租期届满后的重试仍失败时，核对是否还有实例续租，以及 Bot 到 Internal API 的连通性和请求错误。

本地联调不要在这里反复试，直接去 [Cloudflared 本地联调](./cloudflared-local-testing.md)。

### 7. 某些功能页面能打开，但能力不可用

这通常不是“服务没起”，而是功能配置没补齐。

典型场景：

- TMDB 搜索 / 追剧日历：缺 `TMDB_API_KEY`
- MoviePilot 同步：缺 `MOVIEPILOT_*`
- Telegram 通知：缺 `TELEGRAM_*` 或 `WEBHOOK_URL`

先对照 [部署环境与配置](./deployment-environment.md) 和 [配置参考](../reference/configuration-reference.md) 补齐再说。

## 按 traceId 串联日志

API 每个响应的 `X-Request-Id` 头就是该请求的 traceId。拿到用户或前端报错时的这个值后，可以在 API 与 Bot 日志里检索同一条链路：

```bash
docker compose logs ember-api ember-bot | grep -F 'traceId=<id>'
```

- API 业务日志、请求派生的异步任务和 Bot 通知沿用同一标识。`requestId=bot-notify-N` 区分同一链路中的多次发送。实施历史见[日志链路 traceId 归档](../archive/plan/architecture/request-trace-id.md)
- 定时任务按单轮运行检索，去抖校正按非空批次检索，发生 panic 时用批次异常行的 `workerTraceId` 查常驻任务堆栈；115 合并请求查首个发起者的标识。初始化、停机和 GORM SQL 日志仍按时间定位
- 请求 panic 时先按 traceId 找到 `code=request_panic` 一行，再看同一时刻 gin 输出的 panic 堆栈
- Bot 日志的 `traceId=-` 表示这条日志不属于任何 update 或 HTTP 请求
- Playback Gateway 不使用 traceId，继续按它自己的 `requestId` 排查

### traceId 实机验收

第 1–9 批已部署。已观察到 API 访问日志携带 traceId，同一次日历同步的业务日志沿用同一标识。自助注册和后台建号请求均能按同一标识关联到默认媒体库顺序写入日志。各项独立验收，缺少样本时保持未勾选。

- [ ] **浏览器失败请求**　从开发者工具读取一次失败响应的 `X-Request-Id`，按请求路径、状态码和时间定位 API 访问日志，逐值比对 `traceId`。
- [ ] **Bot 调整媒体库顺序**　对同一次 `/libraries` 保存操作，核对 Bot 更新处理日志、Internal API 响应头、API 访问日志和业务日志的标识一致。
- [ ] **订阅审批通知**　选取一次触发通知的审批，核对 API 审批日志、BotNotifier 发送日志与 Bot 接收处理日志的 `traceId` 一致。
- [x] **定时任务跨轮隔离**　2026-12-26 复核已部署的 `61f19b24` 追踪逻辑。逐轮关联过期用户检查的「开始检查过期用户」「待封禁过期用户」「完成，封禁」日志，确认同轮调度与业务日志使用相同的非空 `traceId`，不同轮次标识不同。跳过执行的调度事件不计入样本。

验收通过后在本节记录版本、核对方式和脱敏结果。仅在获得相应授权后主动发起会改变数据或发送通知的操作。

## 部署后专项验收

优先复用已有样本。需要修改配置、操作账号、调用外部系统或触发下载、通知、重扫时，先核对相应授权。逐项记录验证版本、方法和脱敏结论，实例明细留在私有运维记录中。

### 资源投稿与转存

- [ ] **部署与权限**　核对[数据库迁移](../../infrastructure/database/20261226_05_resource_submissions.sql)和[接收目录](../reference/configuration-reference.md#28-资源投稿)。验证 Web 与 Bot 共用本人记录和额度、运营不能自审、共享 Key 不能修改投稿设置或调用管理接口。完整清单见[投稿计划](../plan/media-subscription/resource-submission-and-hidden-library-points.md#手工验证)。
- [ ] **结果不明**　按 `submissionId` 和 `attemptId` 对照 `[Submission]` 日志及转存尝试。若 `transferring` 超过两分钟，检查 `CRON_ENABLED` 和每分钟恢复任务。管理端加载列表、详情或发起转存也会按需恢复，不依赖定时任务开启。不要按接收目录已空判断失败，整理工具可能已移走文件。
- [ ] **核对与重试**　多项接收即使整体返回成功也需核对。取得接收回执或可匹配的整理记录后，逐项标明本次尝试中已接收及明确失败的文件，证据不完整时保留待核对。仅可按明确失败项的完整集合重试。`awaiting_import` 仍需独立核实实际入库才能确认发分。
- [ ] **入库与积分**　核对[积分迁移](../../infrastructure/database/20261226_06_resource_points.sql)和额外奖励上限。对照投稿受理时的基础分、到账总分、Web 与 Bot 余额、流水及审计。确认同一投稿只发一次，零奖励不显示额外奖励。核对运营不能调账，超级管理员复用同一调账请求时只记一次。
- [ ] **兑换与隔离**　核对[隐藏库迁移](../../infrastructure/database/20261226_07_hidden_libraries.sql)。从 Web 和 Mini App 核对扣分、有效期及同键重试。确认运营和共享 Key 无法管理隐藏库，基础套餐覆盖整包时不扣分，个人解锁库不进入历史用户导入模板。
- [ ] **兑换包升级**　核对[兑换包迁移](../../infrastructure/database/20261226_08_hidden_library_packages.sql)前后旧单库映射、余额、到期时间和提醒标记。核对部分重叠按原价扣分、改成员前确认有效人数、旧版本冲突和重试。按 `packageId` 查配置日志，核对有效持有人的异步同步、未处理任务的定时补偿、重叠库保留及已移除库的导入隔离。授权失效后新增的库不应写入该用户历史。
- [ ] **回收与重算**　按 `[HiddenLibrary]` 日志对照授权版本、到期时间与 `emby_policy_sync_tasks`。停售保留已购期限，撤销和每 30 分钟回收后核对 Emby 实际可见性及套餐重叠库。关闭 `CRON_ENABLED` 时不能依赖自动回收。远端失败只重试同步。
- [ ] **私聊通知**　按 `[Submission]`、`[HiddenLibrary]` 及对应的投稿或授权 ID 核对审核结果与提醒。按业务时区 09:00 核查临期提醒，确认 `CRON_ENABLED` 已开启、提醒天数大于 0、用户仍绑定且包未标记不可用。`expiry_notified_for` 只证明已认领，需结合 Bot 日志和私聊实收确认。失败不重发，不重做审核或扣分。

### 115 账号绑定

按[绑定合同](../reference/p115-qrcode-binding-contract.md)使用获授权的测试账号。记录版本、设备类型、账号角色、时间和脱敏结果，不留二维码、登录凭证、会话标识或真实账号信息。

- [ ] **升级**　核对 API、Web、Gateway 版本及[09 迁移](../../infrastructure/database/20261226_09_p115_enable_requested.sql)。升级时仅已启用且未撤销的账号回填 `enable_requested=true`。旧停用账号仍关闭，重复迁移不覆盖后续主动启停。
- [ ] **会话与权限**　核对 API 各副本的 `REDIS_URL` 与 `CONFIG_ENCRYPTION_KEY` 配置一致。验证同一 JWT 可继续扫码，切换用户、角色或登录会话不能接手。会员及运营只能绑定本人账号，系统账号限超级管理员本人，拒绝共享 Key 并核对管理审计。隔离环境中验证 Redis 不可用时扫码失败，手动验证和换号确认仍可用。
- [ ] **设备与换号**　按[扫码设备列表](../reference/p115-qrcode-binding-contract.md#登录设备)逐项核对，优先验证 iOS、iPad 返回的身份是否匹配，回归 Web、Android 生成二维码及同类设备是否掉线。核对手机浏览器和 Telegram Mini App 保存图片、115 App 相册识别、切回继续查询，以及过期、刷新和取消。对个人播放、公共播放和源账号验证同号更新与换号确认，候选验证失败或取消不覆盖旧绑定。
- [ ] **目录与启用**　播放目录先按路径复核，明确授权后才创建缺失的末级并另存配置。个人摘要核对 `directoryVerified`。源账号换号须重新核实根 ID。确认主动停用保持关闭，有启用意愿且满足配置和权益时可恢复。核对原车队、并发和额度，并在授权范围内验证实际播放与转存。

### 115 私家车位

2026-12-26 预览版本 `51ee99c4` 的检查结果如下。后续按真实使用场景逐项补证，无样本的项目保持未勾选。私有运维记录按业务时区记录时间窗、版本、角色、预期、实际结果和脱敏证据，不保存邀请码、凭证或播放直链。

- [x] **部署与迁移**　API、Gateway、Web、Bot 版本一致，健康检查通过，Bot 轮询已恢复。已核对 `20261226_02_p115_shared_seats.sql` 和 `20261226_03_plan_group_p115_seat_host.sql` 的校验值、车位表和车主资格字段，API 通过 schema 校验。
- [x] **管理端读写**　超级管理员保存分组返回 200，`UpdatePlanGroup` 审计成功，数据库中指定分组的 `p115_seat_host_enabled` 已开启。管理端车位列表查询返回 200。尚无真实车队样本，列表内容和成员权限待核对。
- [ ] **升级与回滚**　核对新旧分组初始资格默认关闭，确认所有 Gateway 已识别车队。旧版只按套餐选路，回滚前先核对仍开启的车队与在车成员，避免旧 Gateway 静默切回默认账号。不要通过删除车队记录或清空 Redis 回滚。
- [ ] **分组资格**　超级管理员在「计费中心 → 套餐分组」仅为指定组开启「允许成为 115 车主」。核对普通用户可加入其他车队，运营不能修改开关。撤销授权时检查旧码、已有乘客新起播、个人使用与管理入口，恢复后验证无需重新上车。
- [ ] **成员与权限**　按[手工用例](../plan/architecture/p115-shared-seats.md#手工验证)核对两种套餐、车队关闭、解绑与换绑、运营自涉拒绝及审计。核对邀请码一次性、撤销与 24 小时过期。跨标签切换用户时旧确认应失效，关队重建或换队后旧提交返回 409。仅用测试用户，切勿记录邀请码明文或凭证。
- [ ] **首位乘客**　对照 API 操作时间和 `p115_seat_hosts`、`p115_seat_invites`、`p115_seats` 的共享、核销与在车状态。乘客首次播放时，按同一 `sessionRef` 核对 Gateway 的 `seatRole`、`playbackAccountOwner=seat_host`、`userStreamLimit`、Redis 占用与最终 `decision`。结合客户端确认起播，单条 302 无法证明播放成功。
- [ ] **满员与并发**　车主设 3 路、已有 2 名乘客时，核对第 3 人无法上车。三人套餐均允许 2 路时，即使其余人空闲，每人第 2 路也应回退，不增加车主账号占用。一人退车后，车主可用 2 路，留队乘客仍限 1 路。对照[播放日志字段](../reference/p115-playback-end-to-end-flow.md#83-单条决策日志)区分本人超限、账号满载和共享暂停，核对旧连接自然退出及退车后新起播来源。
- [ ] **转存与通知**　比对发起人、实际目标账号和额度变化，验证兼容限额、24 小时文件保护及清理前复核。对照重复转存记录和同内容不同目录，确认近期访问的文件受保护。核对空车队关闭及双方私聊送达，暂停与恢复仅在个人页面读取时观测。
- [ ] **观察期**　完成[分阶段验收](../plan/architecture/p115-shared-seats.md#分阶段验收)，从至少一名真实乘客上车并实际使用共享播放开始，记录同一车队连续 14 天的状态。部署时间、分组开关开启时间和普通播放均不计为观察起点。检查车主冷却、凭证失效、播放失败和 Redis 淘汰计数变化，实例明细仅存私有运维记录。

### 运营管理员与操作审计

2026-12-26 已核对 Web 任免、用户列表脱敏和撤权后原会话的 `403`、身份刷新及审计记录。预览版本 `51ee99c4` 已核对发码审计迁移 `20261226_04_redemption_issue_audit.sql` 的校验值和 `issue_details` 字段。旧版支付查询限制的验收不覆盖本次撤权。

后续先在同一登录会话核对 `/api/v1/profile` 的 `isOperator` 和 `permissions`，再对照[权限矩阵](../reference/role-permissions-and-audit.md)、浏览器请求和写入或拒绝审计。普通查询日志没有调用者角色，单凭管理接口返回 200 不能判断运营是否越权。个人支付、兑换记录也不能作为管理端验收证据。

- [ ] **账号与设备**　核对不同角色的菜单、快捷搜索和直接请求。普通资料编辑不能修改身份，重复任免不能反向切换。运营不得管理本人、其他管理员或批量下线设备。对照关联设备的实际归属，并复核目标在等待执行期间被任命为运营时仍受保护。目标保护返回 `403` 后应保留个人会话。
- [ ] **人工限制与权益**　对照不同来源的人工限制，验证普通用户的账号启停、Emby 禁止与恢复均要求运营填写原因。核对本地状态、审计前后值和 Emby 同步结果，恢复访问仍应受过期和权益限制。比较任免前后的续费、兑换、保号和配额，核对禁用 Ember 账号后旧会话失权。
- [ ] **兑换码**　按[权限矩阵](../reference/role-permissions-and-audit.md)核对运营明文查码、复制、单张及批量发码、编辑和删除被拒。由超级管理员按批内非首个内部 ID 查审计，核对操作人、权益、截止时间、数量及结果，确认无明文码与备注。
- [ ] **查询与审计**　验证运营即使指定用户或订单也无法查询管理端支付，个人支付仅返回本人记录。兑换记录默认分页展示全部，运营看不到播放中心和快捷入口，直达旧链接不能进入，管理端会话、画像与播放历史接口均返回 403，个人播放记录仍可访问。核对详情、统计和 Bot 消息脱敏。按操作人、目标和结果筛选 Web、Bot、Admin API Key 记录，区分写入、拒绝、失败及外部执行结果。普通查询、个人操作和定时任务不新增管理审计。共享 Key 和运营均不得任免或读取审计。
- [ ] **Telegram 撤权**　核对显式审批名单、空名单回退和绑定运营合并去重。撤销、禁用、解绑或换绑后复查旧按钮与已开始的拒绝回复，区分独立审批授权和已失效的运营授权。
- [ ] **求片审批**　本人提交仍按个人额度处理，可按原条件取消和重提。核对本人从 Web、API 和 Bot 尝试审批、重新下发、手动下发或标记入库均不能绕过审批。其他有权人员跨端并发审批应只生效一次。按同一订阅核对 MoviePilot 实际下发、审批审计和通知失败后的状态。

### 缺集分类与存量工单复核

按[库存合同](../reference/emby-media-gap-contract.md)对照同一轮扫描的库存、工单和日志。历史失败须按同一剧集标识复查，后续整批成功不能证明已重试原失败项。

- [ ] **多版本库存**　对照合并库存与独立库存样本，按分集 ID 去重，逐项比较所属剧、季集位置、工单关联和分类。结合 `[MediaGap] 单剧处理失败` 的 `stage`、`分集库存读取失败` 和同剧后续完成记录区分 TMDB 详情失败、库存失败和重试成功。
- [ ] **分类与恢复**　按季抽查实际 Emby 库存与已播进度，核对默认待补包含中间、末尾及尚未分类的开放工单，异常分类的时长、编号证据与页面提示一致。比较人工恢复前后及重扫后的分类和下载状态，区分超级管理员同季复核与运营单条恢复。
- [ ] **整剧消失和重关联**　查找确认整剧缺失后转入 `REVIEW` 的工单，核对失败或不完整响应未被误判。重新发现后按同一 TMDB ID 关联 `stock=true`、`relinked` 和工单实际归属，核对缺集仍保留、已入库才核销。

### 媒体库显示顺序

- [x] **创建链路与配置回读**　2026-12-26 分别按同一 `traceId` 关联自助注册、后台建号与新用户默认顺序写入，确认可见库非空。按[Configuration 合同](../reference/emby-user-policy-and-item-route-contract.md)只读抽查两类新用户及存量用户，按可见库过滤的默认顺序、`Configuration.OrderedViews` 的可见部分和排除 `boxsets` 后的 `Views` 返回顺序按 GUID 逐项一致。
- [ ] **批量应用与客户端首页**　存量用户的当前顺序无法单独证明源自某次批量应用。按批次目标与处理结果确认样本归属，回读目标配置并检查未展示视图的保留。分别对照自助注册、后台创建和批量应用后的客户端首页顺序。
- [ ] **失败重试**　对照同一批次的失败集合与重试明细，确认仅处理失败用户，并以重试时的默认顺序回读配置。
- [ ] **Bot 调序**　关联 `/libraries` 保存、Internal API 写请求和 `[ViewOrder]` 成功记录，回读用户配置后刷新客户端核对显示顺序。仅有查询请求时保持未勾选。

### Telegram 公开群入群前验证

- [ ] **升级顺序**　按[分步升级](./deployment.md#polling-bot-随应用升级)停止旧 Bot，升级 API 并确认 `20261227_01_telegram_join_requests.sql` 迁移成功，再升级 Web、Bot。首次只在已授权测试群开启审批。使用普通管理员 Bot，检查 `can_invite_users`、原群管权限、`BOT_NOTIFY_URL`、双向内部密钥、目标群、验证开关、HTTPS 验证地址和 Turnstile。专用 `query_id` 模式不支持。
- [ ] **入口**　按[公开群设置](../plan/bot-telegram/public-group-join-request-verification.md#公开群设置与协议边界)开启「批准新成员」。分别使用原公开地址、审批链接和直入链接。确认申请阶段只发私聊，直入成员沿用群内验证，已批准的成员只欢迎一次。分别验证 webhook 和 polling，两者不要同时运行。
- [ ] **本人验证**　核对 Mini App 校验本人、普通网页通过后返回原私聊点击确认、转发链接不能代批、Premium 开关、手机显示和实际入群。未出现私聊时检查申请时间、是否已有管理员联系、是否仍待处理。临时私聊窗口最长 5 分钟，与投递后的验证时长分开。
- [ ] **异常**　验证超时只拒绝当前申请，失败或回执丢失查 `[GroupVerify]`、验证记录及 Telegram 原生申请列表，勿重放旧审批。核对人工抢先批准、撤回重申、退群再入、关停或换群、进程重启。`join_review`、`join_paused` 留给群管理员核对。人工拒绝或撤回若没有后续事件，本地状态可能滞后。排障不得导出 token、私聊 URL 或用户标识。
- [ ] **回退**　先关闭 Telegram 群级审批并核对额外审批链接和未决申请，再回退应用。关闭 Ember 验证不会替代 Telegram 的人工审批。

### Telegram 配置归位

- [x] **页面归属与只读刷新**　2026-12-26 通过真实浏览器确认设置中心「Telegram 接入」已移除入群验证与欢迎语。全局搜索这两个词均无匹配，搜索 Bot 用户名可以命中。群管「入群设置」包含两组配置，刷新后 `GET /api/v1/admin/configs` 返回成功，控件值与刷新前一致。
- [ ] **保存与刷新**　经授权后在群管分别保存验证和欢迎语配置，核对对应 `PATCH /api/v1/admin/configs/:key` 结果与刷新后的字段值，完成后恢复测试前配置。仅有访问日志无法确认来源页面或字段值一致。

## 恢复动作

### 只重启单个服务

```bash
docker compose restart ember-api
docker compose restart ember-gateway
docker compose restart ember-bot
docker compose restart ember-web
```

### 全量重启

```bash
docker compose down
docker compose up -d
```

### 拉取最新镜像后重启

已启用 polling Bot 的实例按[分步升级流程](./deployment.md#polling-bot-随应用升级)更新。其他实例可执行以下命令。

```bash
docker compose pull
docker compose up -d
```

### 本地构建镜像后重启

```bash
docker compose build
docker compose up -d
```

### 删除数据卷重建

```bash
docker compose down -v
docker compose up -d
```

这一步会删 PostgreSQL 数据。没备份就别装勇敢。

## 备份与恢复

### 备份

```bash
docker compose exec postgres pg_dump -U postgres ember > backup.sql
```

### 恢复

```bash
cat backup.sql | docker compose exec -T postgres psql -U postgres ember
```

## 何时停止排障，直接修配置

出现下面任一情况，就别继续“看日志碰运气”了：

- `.env` 里仍有 `your-...` 这类占位值
- 依赖的外部地址不可达
- 生产升级环境却没执行 SQL 迁移
- Webhook 地址是内网地址，却想接公网回调

## 已付款但没有续期

1. 在受控运维环境按 Stripe eventId 检查 `stripe_webhook_events` 的 `event_type/status/error_message`，结合本地 paymentId 日志定位订单与用户；不要导出完整支付响应体或凭据。
2. 新实现中本地订单 `expired/failed` 不会阻止成功付款履约；若事件是 `failed`，先处理数据库故障或错误中的业务原因。`reasonCode=plan_group_mismatch paymentId=...` 表示当前用户与订单套餐分组不匹配，必须先按业务事实处理，不能直接将事件或订单改成成功。
3. 故障排除后，通过 Stripe 既有事件重投入口再次发送该事件。API 会重新分发 `failed/received`，订单锁和 completed 终态防止重复发放。自动重试窗口有限，持续失败不能只等待，需要人工跟进。
4. 升级前已被旧代码静默记成 `processed` 的事件，重投不会自动越过去重记录。历史订单需单独只读对账、确认未履约，再制定受控补偿；本次代码升级不自动改写历史事件或补发权益。

以上是部署者的操作路径。本轮修复仅完成 fake 回归，没有执行真实 Stripe 重投、线上对账、补发或退款。

## 相关文档

- [部署指南](./deployment.md)
- [部署环境与配置](./deployment-environment.md)
- [数据库 Migration Baseline](./database-migration-baseline.md)
- [Cloudflared 本地联调](./cloudflared-local-testing.md)
- [数据库迁移说明](../../infrastructure/database/README.md)
