# Ember 系统流程总览

> 本文档用图说明 Ember 的组件关系和主要业务流程，方便第一次接触项目的人快速建立全局认知。
> 图中只画主干和关键分支；字段、接口、边界条件和异常处理以[系统架构](../system-architecture.md)及各参考文档为准，两者不一致时以代码和系统架构为准。

图使用 Mermaid 编写，GitHub 和大多数 Markdown 编辑器可直接渲染。

## 目录

1. [系统全景](#1-系统全景)
2. [部署拓扑与启动顺序](#2-部署拓扑与启动顺序)
3. [认证与权限](#3-认证与权限)
4. [注册](#4-注册)
5. [分组权益模型](#5-分组权益模型)
6. [Stripe 支付](#6-stripe-支付)
7. [兑换码续期](#7-兑换码续期)
8. [到期检查与观看保号](#8-到期检查与观看保号)
9. [Emby Policy 同步](#9-emby-policy-同步)
10. [求片订阅](#10-求片订阅)
11. [Emby Webhook 入库联动](#11-emby-webhook-入库联动)
12. [缺集工单](#12-缺集工单)
13. [播放网关](#13-播放网关)
14. [排行榜与 Bot 通知](#14-排行榜与-bot-通知)
15. [Telegram Bot 交互](#15-telegram-bot-交互)
16. [定时任务](#16-定时任务)
17. [配置来源](#17-配置来源)

---

## 1. 系统全景

Ember 由 Web、API、Playback Gateway 和 Telegram Bot 四个进程组成，PostgreSQL 是唯一业务数据库，Redis 只服务 Gateway 的 115 播放租约与配额。

```mermaid
flowchart LR
    subgraph Users["使用者"]
        Browser["浏览器<br/>用户 / 管理员"]
        Player["Emby 客户端<br/>Infuse / Emby Web 等"]
        TgUser["Telegram 用户 / 管理员"]
    end

    subgraph Ember["Ember"]
        Web["ember-web<br/>Vue 静态站 + Nginx"]
        API["ember-api<br/>Go API + cron"]
        Gateway["ember-gateway<br/>播放网关（可选）"]
        Bot["ember-bot<br/>Python Bot + FastAPI（可选）"]
        PG[("PostgreSQL")]
        Redis[("Redis<br/>仅 Gateway")]
    end

    subgraph External["外部系统"]
        Emby["Emby Server<br/>+ Playback Reporting"]
        TMDB["TMDB"]
        MP["MoviePilot"]
        Stripe["Stripe"]
        SMTP["SMTP"]
        TgAPI["Telegram Bot API"]
        P115["115 网盘 / CDN"]
    end

    Browser --> Web
    Web -- "/api/*" --> API
    Web -- "/telegram/webhook" --> Bot
    Player --> Gateway
    TgUser --> TgAPI --> Bot

    API --> PG
    Gateway --> PG
    Gateway --> Redis
    Bot -- "Internal API<br/>X-Internal-Secret" --> API
    API -- "火忘通知<br/>X-Internal-Secret" --> Bot

    API --> Emby
    API --> TMDB
    API --> MP
    API --> Stripe
    API --> SMTP
    Gateway --> Emby
    Gateway --> P115
    Bot --> TgAPI

    Stripe -- "Webhook" --> API
    Emby -- "Webhook" --> API
    Player -. "302 后直连" .-> P115
```

| 组件 | 职责 | 详细文档 |
| --- | --- | --- |
| Web | 用户控制台与管理后台；Nginx 反代 `/api/` 到 API、`/telegram/webhook` 到 Bot | [Web 信息架构](./web-information-architecture.md) |
| API | 账号、权益、支付、兑换、求片、排行、设置中心、cron 与全部外部集成编排 | [API 端点目录](./api-endpoint-catalog.md) |
| Gateway | Emby 反向代理；Token 映射、用户门控、115 直连 / 本地媒体 / Emby 回退决策 | [115 播放端到端流程](./p115-playback-end-to-end-flow.md) |
| Bot | Telegram 命令、审批交互、接收 API 通知并推送 | [Bot 架构参考](./bot-architecture-reference.md) |

---

## 2. 部署拓扑与启动顺序

Compose 入口为 `infrastructure/docker/docker-compose.yml`。默认只启动 PostgreSQL、API、Web；Bot 和 Gateway（含 Redis）分别由 `bot`、`gateway` profile 启用。Gateway 与 API 共用同一镜像和 `ember` 二进制，以不同子命令运行。

```mermaid
flowchart TB
    subgraph Default["默认启动"]
        PG[("postgres<br/>仅监听 127.0.0.1:5432")]
        API["ember-api :8080"]
        Web["ember-web :80"]
    end
    subgraph ProfileBot["profile: bot"]
        Bot["ember-bot :8000"]
    end
    subgraph ProfileGateway["profile: gateway"]
        GW["ember-gateway :8081<br/>（同 API 镜像，gateway 子命令）"]
        Redis[("redis<br/>AOF 持久卷")]
    end
    Web --> API
    Web --> Bot
    API --> PG
    GW --> PG
    GW --> Redis
    Bot --> API
```

```mermaid
flowchart LR
    subgraph APIStart["API 启动"]
        A1["InitDB"] --> A2["Migrate<br/>advisory lock + checksum"] --> A3["VerifySchema"] --> A4["Bootstrap<br/>默认管理员等"] --> A6["Start :8080<br/>（同进程启动 cron）"]
    end
    subgraph GWStart["Gateway 启动"]
        G1["InitDB"] --> G2["Migrate"] --> G3["VerifySchema"] --> G4["加载 LOG_LEVEL<br/>与 ConfigService"] --> G5["打开本地媒体根<br/>（可选）"] --> G6["GET /emby/System/Info<br/>校验 4.9.x 与 ServerId"] --> G7["Listen :8081"]
    end
```

- schema 只通过 `infrastructure/database/` 下的 SQL migration 演进，线上 `AUTO_MIGRATE=false`。
- 部署细节见[部署指南](../runbooks/deployment.md)与[部署环境说明](../runbooks/deployment-environment.md)。

---

## 3. 认证与权限

```mermaid
flowchart TD
    Req["HTTP 请求"] --> Kind{"路由分组"}
    Kind -- "公开：登录 / 注册 / 验证码 / Webhook" --> Public["直接处理<br/>Webhook 各自校验签名或 Token"]
    Kind -- "用户 / 统一认证" --> JWT["JWTAuth<br/>校验 HS256 JWT"]
    JWT --> PRR["PasswordResetRequired<br/>回查数据库"]
    PRR -- "停用 / 角色变化 / 密码签名变化" --> R401["401 重新登录"]
    PRR -- "需强制改密" --> OnlyReset["仅允许改密接口"]
    PRR -- "通过" --> UserOnly["UserOnly（按需）"] --> Handler["业务 handler"]
    Kind -- "管理员 /admin/*" --> AdminCred{"AdminCredentialAuth"}
    AdminCred -- "Bearer JWT" --> AdminJWT["同用户链路校验"] --> AdminOnly["AdminOnly"] --> Handler
    AdminCred -- "Bearer ember_sk_*" --> ApiKey["比对 external_api_key_hash"] --> AdminOnly
    Kind -- "内部 /internal/*" --> Internal["InternalAuth<br/>X-Internal-Secret"] --> Handler
```

- 过期用户或 Emby 侧被停用的用户仍可登录控制台续费、兑换；只有 Ember 账号停用会拒绝登录。
- 播放网关使用另一套身份：Emby AccessToken 的 HMAC 摘要映射到 Ember 用户，详见[第 13 节](#13-播放网关)。

---

## 4. 注册

```mermaid
sequenceDiagram
    autonumber
    actor U as 用户
    participant Web
    participant API
    participant DB as PostgreSQL
    participant Emby
    participant Bot

    U->>Web: 填写注册信息
    Web->>API: POST 注册
    API->>API: 读取 registration_mode
    alt invite 模式
        API->>DB: 校验注册兑换码与其分组
    else open 模式
        API->>API: 读取 default_trial_days
    end
    API->>API: 邮箱域名白名单门控
    opt 开启邮箱验证
        API->>DB: 校验并消费邮箱验证码
    end
    API->>Emby: 创建 Emby 用户（0 天试用先写禁用 Policy）
    API->>DB: 事务：创建本地用户、发放权益、记录兑换快照
    API->>Emby: 写入当前有效 Policy
    alt Policy 写入失败
        API->>DB: 记录 pending 同步任务，注册仍成功
    end
    API-->>Web: 返回 JWT
    API--)Bot: 火忘通知：新用户注册
```

---

## 5. 分组权益模型

所有授权入口（支付、兑换、注册、管理员调整）都写入同一张 `user_entitlements`，再按分组的 `entitlementRank` 选出唯一生效组，投影到用户上，最后同步 Emby Policy。

```mermaid
flowchart LR
    subgraph Sources["授权来源"]
        Pay["Stripe 支付<br/>订单权益快照"]
        Code["兑换码<br/>注册 / 续期"]
        Reg["邀请码注册"]
        Admin["管理员调整<br/>延长 / 设期限 / 永久 / 撤销"]
    end

    Sources --> Grant["权益服务<br/>用户行锁内发放"]
    Grant --> UE[("user_entitlements<br/>每用户每组一条<br/>duration / permanent")]
    Grant --> Events[("entitlement_events<br/>来源幂等键 + 前后快照")]
    UE --> Resolve{"Resolve<br/>按 entitlementRank 取<br/>最高的有效权益"}
    Resolve -- "有有效组" --> Proj["用户访问投影<br/>planGroup / expiresAt<br/>resourceAccessGranted=true"]
    Resolve -- "无有效权益" --> Off["resourceAccessGranted=false"]
    Proj --> Policy["Emby Policy 同步<br/>只用当前生效组模板"]
    Off --> Policy
```

规则要点：

- 同组续期在剩余期限上叠加；跨组独立计时，不相加也不暂停。
- 等级只决定生效优先级，各组媒体库不要求逐级包含；媒体库、Emby Policy、求片额度、115 来源模式与配额都只取当前生效组，不合并。
- 持有高等级永久权益时，购买同级或低等级权益视为无增益并被拒绝（保号判定失效的永久权益除外）。
- 管理员账号不参与权益重算，换组只保存所属分组。

---

## 6. Stripe 支付

```mermaid
sequenceDiagram
    autonumber
    actor U as 用户
    participant Web
    participant API
    participant DB as PostgreSQL
    participant Stripe
    participant Emby
    participant Bot

    U->>Web: 选择套餐
    Web->>API: 获取套餐目录（含 purchasable）
    Web->>API: 创建 Checkout
    API->>DB: 插入或复用 pending 订单（写入权益快照）
    API->>Stripe: 创建 Session（Idempotency-Key=checkout:paymentId）
    API->>DB: 回填 sessionId / checkoutUrl
    API-->>Web: 跳转 Stripe 收银台
    U->>Stripe: 完成支付
    Stripe->>API: Webhook
    API->>DB: 按 event.id 去重
    alt checkout.session.completed
        API->>DB: 锁 user 再锁 payment，按快照发放权益并重算生效组
        alt 可正常履约
            API->>DB: payment = completed
        else 无增益 / 缺快照 / 等级不可用
            API->>DB: payment = paid_review，等待人工处理
        end
        API--)Emby: commit 后异步同步 Policy
        API--)Bot: 火忘通知：支付成功
    else checkout.session.expired
        API->>DB: pending → expired
    end
```

```mermaid
stateDiagram-v2
    [*] --> pending: 创建 Checkout
    pending --> completed: 支付成功并履约
    pending --> paid_review: 已付款但无法正常履约
    pending --> failed: 支付失败
    pending --> expired: Session 过期 / 定时推进
    failed --> completed: 迟到的成功事件
    expired --> completed: 迟到的成功事件
    paid_review --> resolved: 管理员记录线下退款或发放补偿
```

---

## 7. 兑换码续期

Web 控制台和 Bot `/redeem` 共用同一条链路。

```mermaid
flowchart TD
    Start["Web 兑换 / Bot /redeem"] --> Tx["开启事务，校验兑换码有效"]
    Tx --> Dup{"该用户已兑换过此码？"}
    Dup -- "是" --> E1["拒绝：重复兑换"]
    Dup -- "否" --> Lock["锁用户行，向码指定分组发放权益<br/>重算生效组"]
    Lock --> Rec["写入兑换记录（含有效期快照）"]
    Rec --> Inc["原子递增 usedCount"]
    Inc --> Commit["提交"]
    Commit --> Async["异步同步 Emby Policy<br/>失败记 failed 任务供管理员重试"]
```

---

## 8. 到期检查与观看保号

两者都只改变权益或访问投影，再交给 Policy 同步落到 Emby；都不解除人工封禁、不修改账号 `isActive`。

```mermaid
flowchart TD
    subgraph Expiry["到期检查（CRON_SCHEDULE）"]
        X1["扫描期限已到、仍有访问<br/>或远端未停用的普通用户"] --> X2["用户行锁内重读权益<br/>排除保号失效项"]
        X2 --> X3{"还有其他有效组？"}
        X3 -- "有" --> X4["回退到最高等级有效组"]
        X3 -- "无" --> X5["停用资源访问"]
        X4 --> X6["完整 Policy 同步"]
        X5 --> X6
    end

    subgraph Retention["分组观看保号（WATCH_RETENTION_SCHEDULE）"]
        W1["选出开启保号的当前生效权益<br/>按最久未检查优先"] --> W2["事务外查询 Playback Reporting<br/>统计周期内观看分钟"]
        W2 --> W3{"达到分组门槛？"}
        W3 -- "达标" --> W4["记录审计，保持权益"]
        W3 -- "未达标" --> W5["事务内标记权益失效<br/>重算投影，写 Policy 任务"]
        W2 -- "查询失败" --> W6["记失败，不按零处理"]
    end
```

运行细节见[观看保号运行手册](../runbooks/watch-retention.md)与[权益升级与验收](../runbooks/entitlements-upgrade.md)。

---

## 9. Emby Policy 同步

用户可见的 Emby 权限（启停、媒体库、Policy 模板字段）都由 API 根据当前生效组统一计算后整体写入，不在各业务点局部修改。

```mermaid
flowchart LR
    Triggers["注册 / 支付 / 兑换 / 换组<br/>到期回退 / 保号失效<br/>后台启停 / 媒体库偏好 / 模板变更"] --> Apply["ApplyEffectiveUserPolicy<br/>用户级 advisory lock 串行"]
    Apply -- "成功" --> Done["本地标记 synced"]
    Apply -- "失败" --> Task[("emby_policy_sync_tasks")]
    Task --> Worker["Policy worker<br/>@every 1m，每轮最多 20 条"]
    Worker --> Apply
```

```mermaid
stateDiagram-v2
    [*] --> pending: 记录待同步
    pending --> processing: worker 领取
    processing --> synced: 远端写入成功
    processing --> failed: 远端写入失败
    processing --> pending: 超时回收
    failed --> processing: 管理员手动重试
    synced --> [*]
```

---

## 10. 求片订阅

```mermaid
sequenceDiagram
    autonumber
    actor U as 用户（Web / Bot /search）
    participant API
    participant DB as PostgreSQL
    participant Bot
    actor A as 审批人（Web / Telegram）
    participant MP as MoviePilot

    U->>API: TMDB 搜索（经 API 代理）
    U->>API: 提交订阅
    API->>DB: 校验资源访问；同资源活跃去重；检查分组每日自动通过额度
    alt 额度内
        API->>DB: 写入 APPROVED（AUTO_QUOTA）
        API--)MP: 异步创建订阅
        API--)Bot: 只读通知管理员
    else 超额
        API->>DB: 写入 PENDING
        API->>Bot: 通知审批人，回写消息投递记录
        A->>API: 批准或拒绝（原子条件更新）
        alt 批准
            API--)MP: commit 后异步下发，失败只记 mpError
        end
        API--)Bot: 同步各审批消息、移除按钮
        API--)Bot: 通知用户审批结果
    end
    Note over API,MP: 下载入库后由 Emby Webhook 推进为 INGESTED（见第 11 节）
```

```mermaid
stateDiagram-v2
    [*] --> PENDING: 提交（超出自动额度）
    [*] --> APPROVED: 提交（自动额度内）
    PENDING --> APPROVED: 审批通过
    PENDING --> REJECTED: 审批拒绝
    PENDING --> [*]: 用户取消
    REJECTED --> [*]: 可重新提交为新记录
    APPROVED --> INGESTED: Webhook 命中 / 整剧集数完成 / 管理员确认
```

管理员可对 APPROVED 订阅重试 MoviePilot 订阅、手动搜索候选并直接下发下载。

---

## 11. Emby Webhook 入库联动

```mermaid
flowchart LR
    Emby["Emby 新入库事件"] --> Hook["POST /api/v1/webhooks/emby<br/>校验 EMBY_WEBHOOK_TOKEN"]
    Hook --> Cal["追剧日历<br/>对应集点亮为 ready"]
    Hook --> Sub["求片订阅<br/>单季命中即 INGESTED<br/>整剧按已播集数计算进度"]
    Hook --> Gap["缺集工单<br/>未收口工单 → INGESTED<br/>IGNORED 保持不变"]
    Sub --> Notify["通知用户已入库"]
```

---

## 12. 缺集工单

超级管理员可触发全库扫描。超级管理员和获授权运营还可按单个 TMDB ID 扫描，含已完结剧的所有已激活季，不为零库存季创建整季工单。PG advisory lock 保证跨副本互斥。常规扫描在同一轮内完成两件事。

1. 对 Emby 连载剧的已激活季，对照 TMDB 生成缺集工单。按 `CRON_TIMEZONE` 仅统计今天之前已播的集数。
2. 复核未收口工单，覆盖完结剧和 Emby 剧集 ID 已变化的剧。复用本轮库存，匹配到对应集号就核销。完整查询确认整部剧不存在时转入待复核，保留工单供后续重扫。查询失败或分页不完整时不能据此核销或判定剧集消失。

[Emby 库存](./emby-media-gap-contract.md)按季展开多集文件的覆盖范围。未命中的集号与本季最大收录集号比较，小于它的归为中间缺集，大于它的归为末尾缺集。以下两类另列，管理员可在同剧同季内确认同类工单或恢复待补。

- **疑似合集**。本季仅收录 E01，有路径和单一视频来源证据，时长至少 60 分钟，且 TMDB 已播至少 20 集。缺少时长、来源数量不明、多版本、已知多分段或已覆盖多集时不按合集处理。
- **疑似编号异常**。同一 TMDB 单集 ID 在 Emby 库存中对应其他季号或集号。仅凭其他季存在相同集号、缺集比例高或集数多无法得出这个结论。

同一剧的多个 Emby 条目合并库存，任一条目读取失败则整剧保留原状。完结剧仅复核存量时，若目标季未收录任何集号，工单回到未分类并继续可见。失败项携带 `stockOnly=true` 时，定向重试也只复核库存。

分类和人工复核独立于下图中的处理状态。相同异常证据沿用人工决定。合集时长、冲突单集 ID 或位置变化、异常消失时重新判定。只有管理员发起搜索、下发才调用 MoviePilot，分类变化不触发下载。人工忽略的工单保持忽略。

```mermaid
stateDiagram-v2
    [*] --> MISSING: 扫描发现缺集
    MISSING --> SEARCHED: MoviePilot 搜索候选
    SEARCHED --> REQUESTED: 下发候选
    REQUESTED --> DISPATCH_FAILED: 明确业务拒绝
    DISPATCH_FAILED --> REQUESTED: 重新下发
    REQUESTED --> REQUESTED: 显式重发（需确认）
    MISSING --> INGESTED: Webhook / 扫描核销
    SEARCHED --> INGESTED
    REQUESTED --> INGESTED
    DISPATCH_FAILED --> INGESTED
    MISSING --> IGNORED: 管理员忽略
    SEARCHED --> IGNORED
    REQUESTED --> IGNORED
    DISPATCH_FAILED --> IGNORED
    INGESTED --> [*]: 可删除
    IGNORED --> [*]: 可删除（之后扫描可能重新生成）
```

---

## 13. 播放网关

Gateway 位于 Emby 客户端和 Emby Server 之间。Emby 正常代理播放是基线，115 直连和本地媒体都是可选加速；只有安全失败才会拒绝。

```mermaid
sequenceDiagram
    autonumber
    participant C as Emby 客户端
    participant GW as Gateway
    participant DB as PostgreSQL
    participant Emby

    C->>GW: AuthenticateByName
    GW->>Emby: 透明转发
    Emby-->>GW: AuthenticationResult
    GW->>DB: 记录 Token 摘要 → Ember 用户映射
    GW-->>C: 原样返回
    C->>GW: 后续 API / PlaybackInfo（携带 Token）
    GW->>DB: ResolvePrincipal：映射、停用、到期、Emby 禁用
    alt 身份或用户状态不合格
        GW-->>C: 401 / 403
    else 合格
        GW->>Emby: 规范化到 /emby/... 后代理
        Emby-->>GW: 响应（PlaybackInfo 时记录短期媒体证明）
        GW-->>C: 原样返回
    end
```

视频请求的决策：

```mermaid
flowchart TD
    V["视频请求"] --> Auth{"身份与用户状态"}
    Auth -- "失败 / 请求取消" --> Reject["reject<br/>401 / 403 / 499 / 504"]
    Auth -- "通过" --> Eligible{"有合格媒体证明<br/>且请求适合加速？"}
    Eligible -- "否" --> Fallback["fallback<br/>透明代理 Emby"]
    Eligible -- "是" --> Route{"按当前生效组路由<br/>personal / system 账号"}
    Route --> Admit["Redis 账号并发准入"]
    Admit -- "不可用 / 超限" --> Local
    Admit -- "通过" --> Dedup{"115 目标目录已有该文件？"}
    Dedup -- "有" --> Redirect["redirect<br/>302 到 115 CDN"]
    Dedup -- "无" --> Intent{"有起播许可<br/>或兼容策略准入？"}
    Intent -- "否" --> Local
    Intent -- "是" --> Transfer["申请转存配额<br/>保留式秒传到 playback 账号"] --> Redirect
    Transfer -- "失败" --> Local
    Local{"启用本地媒体源且命中？"}
    Local -- "是" --> LocalServe["local<br/>只读返回本地文件"]
    Local -- "否" --> Fallback
```

- 播放事件（Playing / Progress / Stopped）由 Gateway 转发给 Emby，成功后维护 Redis 租约。
- 完整组件、时序、租约和配额规则见 [115 播放端到端流程](./p115-playback-end-to-end-flow.md)；协议边界见 [Emby 播放代理合同](./emby-playback-proxy-contract.md)。

---

## 14. 排行榜与 Bot 通知

```mermaid
flowchart LR
    Cron["日榜 / 周榜 cron<br/>或管理员手动生成"] --> Gen["读取 Playback Reporting<br/>按媒体库筛选、按剧集汇总"]
    Gen --> Save[("同一事务写入<br/>批次 + 明细")]
    Save -- "新批次" --> Notify["NotifyRanking"]
    Notify --> BotRank["Bot 推送到群或管理员"]
```

下表列出 API 向 Bot 推送的主要事件。投稿审核和临期提醒检查[发送回执](./bot-architecture-reference.md#资源投稿)，失败不回滚业务。

| 事件 | Bot 端点 |
| --- | --- |
| 新求片待审批 / 自动通过 | `/notify/subscription`、`/notify/subscription-auto-approved` |
| 审批消息同步 | `/notify/subscription-admin-sync` |
| 订阅审批 / 入库结果 | `/notify/subscription-result` |
| 投稿确认入库 / 驳回 | `/notify/resource-submission` |
| 隐藏库临期提醒 | `/notify/hidden-library-expiry` |
| 新用户注册 | `/notify/registration` |
| 支付成功 | `/notify/payment` |
| 排行榜 | `/notify/ranking` |

---

## 15. Telegram Bot 交互

Bot 不直连数据库，也不直接调用 TMDB / Emby；所有业务都经 API Internal 接口完成。

```mermaid
sequenceDiagram
    autonumber
    actor T as Telegram 用户
    participant TG as Telegram Bot API
    participant Bot
    participant API

    T->>TG: 命令或按钮
    TG->>Bot: webhook 或 polling 拉取
    Bot->>API: Internal API（X-Internal-Secret）
    API-->>Bot: 结果
    Bot->>TG: 回复消息
```

| 命令 | 作用 |
| --- | --- |
| `/start` | 欢迎与菜单 |
| `/bind` | 用控制台生成的 6 位验证码绑定 Ember 账号 |
| `/info` | 查询账号与权益状态 |
| `/redeem` | 兑换码续期 |
| `/resetpw` | 重置 Ember / Emby 密码 |
| `/search` | TMDB 搜索并提交求片 |
| `/libraries` | 切换个人媒体库显示偏好 |
| `/count` | 媒体库统计 |
| `/refresh_menu`、`/refresh_menu_chat` | 刷新命令菜单 |

`polling` 模式启动前会通过 API 申请运行期租约锁，避免多副本重复消费。

---

## 16. 定时任务

全部由 API 进程内的 cron 调度，统一使用 `CRON_TIMEZONE`，受 `CRON_ENABLED` 总开关控制；调度表达式修改后需重启 API。

| 任务 | 调度 | 作用 |
| --- | --- | --- |
| 到期检查 | `CRON_SCHEDULE`（默认 `0 2 * * *`） | 回退到其他有效组或停用资源访问 |
| 分组观看保号 | `WATCH_RETENTION_SCHEDULE`（默认 `0 2 * * *`） | 考核观看时长，未达标的权益失效 |
| Emby Policy 同步 | `@every 1m` + 启动后补偿 | 领取 pending 任务、回收超时 processing |
| Emby 补偿队列 | `@every 10m` | 重试失败的 Emby 异步操作 |
| 日榜 / 周榜 | `RANKING_DAILY_SCHEDULE` / `RANKING_WEEKLY_SCHEDULE` | 另需 `RANKING_CRON_ENABLED` |
| 追剧日历同步 | `TV_CALENDAR_SYNC_SCHEDULE` + 启动后补偿 | 同步 TMDB / Emby 周历缓存 |
| 支付超时推进 | `@every 5m` | pending → expired |
| 验证码清理 | `0 3 * * *` | 清理过期邮箱验证码与 Telegram 绑定码 |
| TMDB 缓存清理 | `0 4 * * *` | 删除过期缓存 |
| 设备操作日志清理 | `0 5 * * *` | 保留 90 天 |
| 排行榜历史清理 | `0 5 * * 0` | 保留 90 天 |
| 缺集扫描历史清理 | `@weekly` | 清理旧扫描记录 |
| 媒体质量残留标记清理 | `@every 30m` | 清理残留 inflight 标记 |
| Bot 拒绝上下文清理 | `@every 30m` | 清理过期的待确认拒绝记录 |

---

## 17. 配置来源

```mermaid
flowchart LR
    DB["设置中心<br/>数据库覆盖值"] --> Resolve{"ConfigService 解析"}
    Env["环境变量"] --> Resolve
    Default["代码默认值"] --> Resolve
    Resolve --> Use["API / Gateway 运行期读取"]
    Boundary["部署边界密钥<br/>JWT_SECRET / INTERNAL_API_SECRET<br/>CONFIG_ENCRYPTION_KEY / STRIPE_WEBHOOK_SECRET"] -- "只允许环境变量" --> Use
```

- 解析优先级：数据库覆盖值 > 环境变量 > 代码默认值；已托管到设置中心的集成配置（如 Emby）不再回退环境变量。
- Bot 启动参数直接读环境变量，部分 Chat ID 可从设置中心回读。
- 完整变量字典见[配置参考](./configuration-reference.md)。
