# Emby 4.9.3.0 会话列表 API 合同

> 协议基线核对于 2026-12-09，播放来源判定复核于 2026-12-26。
> 接口字段依据固定版本 SDK OpenAPI，路径表现另有真实会话只读观测。

## 适用范围

本文件约束 Ember 读取 Emby 活跃会话的原生接口，覆盖管理端实时会话与用户端「播放记录」页的正在播放。协议基线为 Emby Server `4.9.3.0`，SDK 固定提交为 `6ee0155063bc85578196489926359a8f37419502`（OpenAPI `info.version` 为 `4.9.3.0`），不依赖插件。

出处：[固定版本 OpenAPI](https://github.com/MediaBrowser/Emby.SDK/blob/6ee0155063bc85578196489926359a8f37419502/Resources/OpenApi/openapi_v3.json)。客户端经 Gateway 上报的 `POST /Sessions/Playing*` 事件不在本文件范围内，见 [播放代理 API 合同](./emby-playback-proxy-contract.md)。

## 接口

下列 path 是 OpenAPI operation path；server base 为 `/emby`。

| Method / path | 查询参数（均可选） | 成功响应 |
| --- | --- | --- |
| `GET /Sessions` | `ControllableByUserId`、`DeviceId`、`Id`（string） | `200`，`Session.SessionInfo[]` |

- 认证声明为 `apikeyauth` 或 `embyauth`；Ember 使用设置中心托管的管理 API Key，经 `X-Emby-Token` header 传递，禁止在日志或文档中保存真实凭证。
- 错误响应声明 `400/401/403/404/500`，均无响应体 schema。超时、连接失败和非 `200` 一律按「会话不可用」处理，不能解释为「当前没有播放」。
- `ControllableByUserId` 的语义是「该用户有权远程控制的会话」，不是「属于该用户的会话」。按用户归属过滤时不得使用该参数，必须在 Ember 侧按 `UserId` 过滤。
- 接口一次返回全服会话，包括未播放的空闲会话；Ember 以 `NowPlayingItem` 存在作为「正在播放」判定。

## 关键字段

`Session.SessionInfo`（Ember 只读取下列字段）：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Id` | string | 会话 ID，仅内部使用 |
| `UserId` / `UserName` | string | 会话主用户；对应本地 `users.emby_id` |
| `Client` / `ApplicationVersion` | string | 客户端名称与版本 |
| `DeviceName` / `DeviceId` | string | 设备名称与 ID；`DeviceId` 与 `UserId` 组成 Gateway 播放来源 Redis 键 |
| `RemoteEndPoint` | string（`format: ipv4`） | 客户端地址；schema 标注 ipv4，IPv6 或带端口形式未证实，Ember 按原字符串透传，不解析 |
| `LastActivityDate` | string（`date-time`） | 展示时须按 `CRON_TIMEZONE` 转换 |
| `NowPlayingItem` | `BaseItemDto` | 仅播放中存在；读取 `Id`、`Name`、`Type`、`MediaType`、`RunTimeTicks`（int64）、`SeriesName`、`IndexNumber`、`ParentIndexNumber`、`ProductionYear`、`Path` |
| `PlayState` | `PlayerStateInfo` | 读取 `PositionTicks`（int64）、`IsPaused`、`IsMuted`、`PlayMethod` |

- `PlayMethod` 枚举为 `Transcode`、`DirectStream`、`DirectPlay`；其他值按未知处理，不报错。
- Ticks 单位为 100 纳秒（`10,000,000` ticks = 1 秒）。
- `SessionInfo` 另有 `AdditionalUsers`（`SessionUserInfo[]`）表示共享会话的附加用户。Ember 只按主 `UserId` 归属，不把附加用户视为会话所有者；附加用户场景在目标实例的实际出现方式未证实。
- `NowPlayingItem.Path` 仅用于后端判断播放来源，不向客户端返回原始路径。

## Ember 播放来源判定

Gateway 回退到 Emby 时，媒体路径可能为空，也可能是 PlaybackInfo 展开后的目标路径。两者都可能被标记为 `emby_direct`。实测同一播放会话可同时出现该标记和以 `.strm` 结尾的 `NowPlayingItem.Path`。所有客户端和播放方式是否都返回原始路径仍未证实。

| Gateway 来源标记 | 会话条目路径以 `.strm` 结尾 | 其他路径或路径缺失 |
| --- | --- | --- |
| 未命中、来源为空或 Redis 不可用 | `emby_strm` | `emby_direct` |
| `emby_direct` | `emby_strm` | `emby_direct` |
| `emby_strm`、`local`、`p115_transfer`、`p115_reuse` | 保留标记 | 保留标记 |

排查「STRM 显示为 Emby 原服」时，在播放期间按 `UserId`、`DeviceId` 和 `NowPlayingItem.Id` 关联同一条 Redis 标记，对照会话路径后缀与管理端 `playbackSource.type`。API 只校正返回值，不回写 Redis。仅凭 `PlayMethod` 或 Gateway 的媒体路径无法确认条目类型。

## 测试约束

- 测试通过注入的会话函数或 fake HTTP 上游提供 `SessionInfo` fixture，不得真实请求 Emby。
- 需锁定：按 `UserId` 过滤、空闲会话排除、非 `200` 与连接失败报错、未知 `PlayMethod` 容错。
