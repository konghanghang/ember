# Emby 4.9.3.0 用户与条目路由合同补充

> 核对日期：2026-09-16
> 证据等级：固定版本 SDK OpenAPI；本轮没有调用真实 Emby

## 适用范围

本文件补充 GitHub #8、#12、#19 所涉及的原生接口。协议基线为 Emby Server `4.9.3.0`，SDK 固定提交为 `6ee0155063bc85578196489926359a8f37419502`，不依赖插件。

出处：[固定版本 OpenAPI](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json)。Gateway 的运行版本窗口与历史实机证据继续以 [播放代理 API 合同](./emby-playback-proxy-contract.md) 为准。本轮未重新查询部署实例，也未对本补充中的所有接口执行完整 4.9 系列兼容比对。

## 用户与 Policy

下列 path 是 OpenAPI operation path；server base 为 `/emby`。

| Method / path | 请求 | 成功响应 |
| --- | --- | --- |
| `GET /Users/{Id}` | path 用户 ID | `200`，`UserDto` |
| `POST /Users/{Id}/Policy` | JSON `UserPolicy` | `200`，空响应 |
| `POST /Users/{Id}/Password` | JSON `UpdateUserPassword` | `200`，空响应 |
| `POST /Users/New` | JSON `CreateUserByName` | `200`，`UserDto` |
| `DELETE /Users/{Id}` | path 用户 ID | `200`，空响应 |

关键约束：

- 上述接口声明 `apikeyauth` 或 `embyauth`；API Key 可用 `X-Emby-Token` header 传递，禁止在日志或文档实例中保存真实凭证。OpenAPI 的认证声明不能单独证明任意普通用户 token 都具有修改其他用户的权限；Ember 管理链路继续使用配置的管理凭据。
- `UserPolicy.IsDisabled`、`IsAdministrator` 为 boolean，`SimultaneousStreamLimit` 为 int32。
- 2026-10-04 针对分组权益改版重新读取上述固定 OpenAPI：`UserPolicy.EnabledFolders` 为 string 数组，`EnableAllFolders` 为 boolean；限定分组库时沿用 `EnableAllFolders=false` 和库 ID 列表，不把多组模板叠加。用户已确认目标 Server 仍为 `4.9.3.0`，本功能不依赖插件；本轮只读取固定 SDK 文档，没有调用真实 Emby。该 schema 不证明既有播放会话会立即中断。
- `UpdateUserPassword` 定义 `Id`、`NewPw`（string）与 `ResetPassword`（boolean）。本地管理员是否调用该接口属于 Ember 认证策略，不能从这些字段推导。
- Policy 接口是 POST 完整策略 DTO，没有在本次核对的 operation 中声明 revision/CAS 条件写。Ember 的 `PatchUserPolicyFields` 是客户端读后合并再写，不是远端原子 PATCH；串行化与旧结果纠正必须由本地编排保证。
- 当前客户端还存在 `GET /Users/{Id}/Policy` 兼容读取分支；本次固定 OpenAPI 仅在该 path 声明 POST，因此该 GET 分支不能写成已有 SDK 合同保证。优先使用有合同依据的 `GET /Users/{Id}` 读取 `UserDto.Policy`；兼容分支的目标环境行为保持未证实。
- 2026-12-13 为建号回滚读取同一固定 OpenAPI：`POST /Users/New` 与 `DELETE /Users/{Id}` 均标注需管理员认证；`CreateUserByName` 只有 `Name`、`CopyFromUserId`、`UserCopyOptions`，不含密码，密码须在建号后通过 `POST /Users/{Id}/Password` 单独设置。Ember 建号流程为创建账号、可选写入初始禁用 Policy、设置密码；后两步失败时删除该账号，删除也失败时客户端返回带账号 ID 的 `OrphanedUserError`，由注册与后台建号调用方交给 Emby 删除补偿队列。客户端把 `DELETE` 的 `404` 视为已删除。本轮只读取固定 SDK 文档，没有调用真实 Emby。
- `UserDto` 提供 `HasPassword` 与 `HasConfiguredPassword`；尚未设置密码的账号能否通过 `POST /Users/AuthenticateByName` 登录，OpenAPI 没有描述，**未证实**，不得据此设计建号顺序或风险结论。
- 上述接口列出 `400/401/403/404/500` 错误响应；超时、连接断开和丢失响应不能证明远端没有写入，须按未确认结果处理。
- 这些写入请求不携带业务时区参数。本地到期判断复用 `CRON_TIMEZONE`，不可把服务端未声明的时间或条件写语义当作已验证能力。

## 用户条目静态路由与动态详情

| Method / path | `200` JSON 合同 | 快照边界 |
| --- | --- | --- |
| `GET /Users/{UserId}/Items/{Id}` | `BaseItemDto` | 正常动态条目详情 |
| `GET /Users/{UserId}/Items/Latest` | `BaseItemDto[]` | 静态集合端点，不将 Latest 当 ItemId |
| `GET /Users/{UserId}/Items/Resume` | `QueryResult_BaseItemDto` | 静态分页端点，不将 Resume 当 ItemId |
| `GET /Users/{UserId}/Items/Root` | `BaseItemDto` | 静态根条目端点，不将 Root 当 ItemId |

以上均声明 API Key/Emby 认证，并列出 `400/401/403/404/500`。固定版本没有给这些 path 单独声明 HEAD；Gateway 现有 HEAD 代理行为应由本地透明代理测试锁定，不据此声称 SDK 明确保证 HEAD。

`Root` 虽返回单个 DTO，仍不能按请求尾段字面值建立动态 ItemId 快照。修复路由分类时，应先识别这些静态路径，再保留动态详情现有 ID 兼容性；不据字段名猜测 ID 只能是数字。

## 用户配置与媒体库显示顺序

2026-12-11 为[媒体库显示顺序方案](../archive/plan/media-subscription/emby-library-view-order.md)读取同一固定 OpenAPI，并于同日在 Emby `4.9.3.0` 上完成只读实测比对（`VirtualFolders`、`Users/{Id}` 与 `Users/{UserId}/Views`）。

| Method / path | 请求 | 成功响应 |
| --- | --- | --- |
| `GET /Users/{Id}` | path 用户 ID | `200`，`UserDto`，其 `Configuration` 为 `UserConfiguration` |
| `POST /Users/{Id}/Configuration` | JSON `UserConfiguration`（完整对象） | `200` |
| `GET /Users/{UserId}/Views` | path 用户 ID；query `IncludeExternalContent`（boolean，必填） | `200`，`QueryResult_BaseItemDto` |

关键约束：

- 上述接口声明 `apikeyauth` / `embyauth`，Ember 使用管理凭据访问，列出 `400/401/403/404/500` 错误响应。
- `UserConfiguration.OrderedViews` 为 string 数组；SDK 未给出字段说明。同一对象还包含音轨 / 字幕语言、`SubtitleMode`、`LatestItemsExcludes`、`MyMediaExcludes`、`HidePlayedIn*`、`RememberAudioSelections`、`EnableNextEpisodeAutoPlay`、`ResumeRewindSeconds` 等用户偏好。
- Configuration 写入是完整 DTO，没有 revision / 条件写声明。Ember 必须读取 `UserDto.Configuration` 原始对象、只替换 `OrderedViews` 后整体写回，不能用固定结构体重建请求体；读到写之间的并发修改会被后写覆盖。`Configuration` 缺失时不写入，避免以空对象覆盖用户偏好。
- `POST /Users/{Id}/Configuration/Partial` 请求体仅声明为二进制流，语义不明，不使用。
- 2026-12-11 Emby `4.9.3.0` 只读实测确认：
  - `GET /emby/Library/VirtualFolders` 返回的 `ItemId` 与 `GET /emby/Users/{UserId}/Views?IncludeExternalContent=false` 返回的 `Items[].Id` 为同一数字型条目 ID（全库用户与部分可见库用户下均一一对应）；`VirtualFolders[].Guid` 与 `Views.Items[].Guid` 为同一 32 位 GUID（与 `UserPolicy.EnabledFolders` 相同体系）。
  - Emby Web 原生保存「主屏幕」媒体库顺序时，会将 `UserConfiguration.OrderedViews` 整组按 32 位 `Guid` 覆盖写入（不会残留先前写入的数字型 `ItemId` 条目），且 `GET /Users/{UserId}/Views?IncludeExternalContent=false` 返回顺序与 `OrderedViews` 中的 `Guid` 顺序逐项一致；未列入 `OrderedViews` 的新增普通媒体库及未展示视图（如 `boxsets`）均排在末尾。
  - 通过 `POST /Users/{Id}/Configuration` 整体回写仅替换 `OrderedViews`（纯 32 位 `Guid`）后，实测用户原有其他配置（字幕模式、音轨记忆、自动连播、快退秒数等）均完整保留，未被清空，未在勾选面板展示的 `boxsets` 也保留在末尾；客户端侧已确认 SenPlayer 首页按新顺序生效。
- Ember 统一采用 32 位 `Guid` 作为媒体库顺序接口与 `OrderedViews` 的库 ID（与 `VirtualFolders` 勾选卡片、`EnabledFolders` 保持同一套 ID）。`Views` 解析补充读取 `Items[].Guid`，`Id` 语义不变：管理端媒体浏览（`GetAdminLibraryContext` → `GetLibraryItems`）继续以 `Id` 作为条目 ID，只有顺序服务改用 `Guid`。合并写回原 `OrderedViews` 时，先同时移除本次提交库对应的旧条目（兼容 `Guid` 与历史 `ItemId` 两种形式），再将原 `OrderedViews` 中未在本次提交里的条目按原相对顺序追加，避免丢弃 Ember 未展示的视图位置或残留历史重复项。
- 写入后 Ember 直接以 `Views` 返回顺序作为用户当前顺序。除已验证的 SenPlayer 外，更多第三方客户端的首页同步兼容范围仍**未证实**，后续按实测补充记录。
- 2026-12-26 只读回查自助注册、后台建号和存量用户。以 `Views?IncludeExternalContent=false` 排除系统合集后的 GUID 集合分别过滤默认顺序和 `Configuration.OrderedViews`，样本中两者与视图返回顺序逐项一致。仅据此确认当前服务端顺序，批次归属及客户端表现见[排障手册](../runbooks/deployment-troubleshooting.md#媒体库显示顺序)。
- Ember 列表沿用 `GetUserViews` 的过滤（`IncludeExternalContent=false`，排除系统合集类型）。

## 回归要求与证据边界

- 用固定 fixture / fake transport 验证请求 method、path、JSON 与错误映射；不请求真实 Emby。
- Policy 测试保留非托管字段，并用屏障证明本地并发执行顺序；不能把 mock 的条件写能力添加到真实合同中。
- 条目测试覆盖三种静态端点与真实动态详情，确认原始响应透明、静态路径不产生错误快照诊断。
- Configuration 测试确认写回保留全部非 `OrderedViews` 字段、`Configuration` 缺失时不发起写入。
- 本合同补充不代表上述 issue 已修复，也不证明真实服务器权限、超时后写入结果或全部 4.9 版本行为。
