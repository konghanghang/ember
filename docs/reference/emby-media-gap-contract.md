# Emby 4.9.3.0 缺集扫描与库存复核合同

## 版本与证据

以 [Emby.SDK 6ee0155 的 OpenAPI](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json) 为准，`info.version` 为 `4.9.3.0`。核对入口为 `paths["/Items"].get` 以及 `components.schemas` 中的 `QueryResult_BaseItemDto`、`BaseItemDto`、`ProviderIdDictionary`、`LocationType` 和 `MediaSourceInfo`。下文区分 SDK 声明与 Ember 的判定规则。真实服务器字段返回率及实际媒体内容未证实。

## 查询与鉴权

`GET /emby/Items` 对应 SDK 的 `getItems`，服务基路径为 `/emby`。该操作要求用户身份验证，声明支持 `apikeyauth` 或 `embyauth`。Ember 复用 [GetWithAPIKey](../../services/api/internal/integrations/emby/library.go)，以 `X-Emby-Token` 请求头携带服务端 API Key。不得在日志记录密钥、完整响应或媒体路径。

| 用途 | 查询范围 | 证据边界 |
|---|---|---|
| 枚举剧集 | `Recursive=true`、`IncludeItemTypes=Series` | 不传连载过滤，按 TMDB ID 合并各版本。响应字段为 `Status`，兼容读取 `SeriesStatus`，两者均空时沿用可扫描逻辑 |
| 按剧复核 | `Recursive=true`、`IncludeItemTypes=Series`、`AnyProviderIdEquals=Tmdb.<剧集 ID>` | SDK 支持 `prov.id` 格式。不限定连载状态，逐条核对剧集级 `ProviderIds`，保留不同 Emby ID 的匹配项 |
| 读取库存 | `ParentId=<Emby 剧集 ID>`、`Recursive=true`、`IncludeItemTypes=Episode` | 读取该剧下的分集，不能用任一单页代表整季 |

`Fields` 为逗号分隔字符串。该操作的说明明确列出 `Path` 和 `ProviderIds`。DTO 定义了其他可用字段，但这不保证每项均会返回，也不保证把字段名加到 `Fields` 就会返回。

## 入库通知的分集范围

Ember 接收已鉴权的 `library.new` 和 `item.added`。实体 Episode 的 `Item.IndexNumberEnd`（兼容小驼峰）可提供同季末集。SDK 的可空 int32 来自 BaseItemDto，通知是否总会包含末集未证实。已观察到通知的 `Path` 文件名包含 `S08E11-E12` 形式的范围。

缺少末集且文件名提示跨集时，按通知的条目 ID 调用上述 `GET /emby/Items`，设置 `Ids=<单个条目 ID>`、`Recursive=true`、`IncludeItemTypes=Episode`，读取库存所用的季集、归属和实体媒体字段。4.9.3.0 实例已核实三个跨集样本均返回 HTTP 200、总数 1 和对应的起止集号。仅当完整结果中唯一实体条目的 ID、剧集 ID、季号、起集及路径都一致时采用其末集。文件名不作为核销依据。详情不可用或不一致时仅处理通知已确认的起集，剩余工单交给扫描复核。

范围核销要求 `SeriesId`，按同一剧集、同一季和闭区间查询已有工单。Episode 的 `ProviderIds.Tmdb` 可能指向分集，不能将其作为跨集的剧集 ID。缺少 `SeriesId`、末集不大于起集或超出 int32 上限时沿用单集匹配。

## 分页与失败

- HTTP 200 返回 `QueryResult_BaseItemDto`，其中 `Items` 为条目数组，`TotalRecordCount` 为 int32。查询 `StartIndex` 为起始记录下标，`Limit` 仅表示返回数上限。按实际返回的原始条数推进，不能按过滤后的有效集数推进。
- 若已知总数尚未读完，短页仍需继续，提前空页、总数冲突或无法推进均不能证明库存完整。缺失或为 null 的数组不能作为空库存证据。确认整剧消失需要成功完成不限连载状态的查找，单次连载查询未命中不足以证明消失。
- SDK 声明 HTTP 400、401、403、404、500。非 200、超时、解析失败和不完整结果都不能作为删除、忽略、核销或判定资源消失的依据。错误按原扫描范围上报，保留受影响的工单。

## 同剧多版本的分集归属

Emby 4.9.3.0 的只读样本中，同一 TMDB 剧集的不同 `ParentId` 既可能返回各自独立的分集，也可能返回重叠的分集集合，其中 `SeriesId` 指向同组的其他条目。SDK 未承诺查询结果互斥。

- 仍须完整读取每个版本。单次查询内缺失或重复的分集 ID 视为库存不完整。跨版本仅按 Episode `Id` 去重，季集号相同的不同 ID 分别参与视频数量判断。
- 明确的 `SeriesId` 必须属于本次同 TMDB 剧集组，核销和关联使用该归属。缺少归属时使用首次查询的父级，后续明确归属优先。
- 组外归属、同一分集的明确归属或季集范围冲突均中止该剧复核。重复分集的实体媒体判定、分集 TMDB ID、时长、分段数、路径有无、媒体源数量不一致时也停止，避免用矛盾证据分类或核销。

## 库存字段与判定边界

| SDK 字段 | 类型与使用限制 |
|---|---|
| `Id`、`SeriesId` | 字符串，对应条目与所属剧集。条目 ID 和外部提供方 ID 分开处理 |
| `LocationType`、`Path` | 枚举 `FileSystem / Virtual` 和字符串路径。排除虚拟条目。兼容字段 `IsMissing` 未在此版本 DTO 声明，显式为真时排除。路径或媒体源仅说明有媒体记录，不证明文件可播放 |
| `ParentIndexNumber`、`IndexNumber`、`IndexNumberEnd` | 可空 int32。正季号、正集号参与库存，末集有效时按闭区间展开。已明确覆盖多集的条目不能按只收录 E01 判断 |
| `MediaSources`、`PartCount` | 媒体版本数组与可空 int32 分段数。单个分集条目可能含多个版本，每个源可有 `Id`、`Path` 和 `RunTimeTicks`。已知多版本、多分段或多个独立条目不支持单视频推断。SDK 不提供物理文件唯一性保证 |
| `RunTimeTicks` | 可空 int64。沿用[时间单位约定](./emby-sessions-api-contract.md)，每秒 10,000,000 ticks，60 分钟为 36,000,000,000 ticks。缺失或非正值无法证明达到时长阈值 |
| `ProviderIds` | 字符串到字符串的字典。SDK 不保证包含 `Tmdb`，需区分剧集与分集两个层级 |

## 编号冲突证据

[TMDB 第三方客户端的季详情结构](https://github.com/cyruzin/golang-tmdb/blob/8d044d25b964bbd90fcc6be4ec34c56fd6091927/tv_seasons.go#L5-L21) 将 `episodes[].id` 定义为分集 ID，另有 `episode_number`、`season_number`。这是字段形态的辅助证据，无法证明 Emby 每个分集均已正确刮削。

同一剧内，目标季集号未命中，但 TMDB 分集 ID 与其他位置的实体 Episode 自身 `ProviderIds.Tmdb` 精确匹配时，可提示疑似编号冲突。此证据仅供复核，不能自动核销。缺少有效分集 ID、仅剧集 ID 一致、跨季同号、总集数接近或缺集比例高都不足以判定冲突。
