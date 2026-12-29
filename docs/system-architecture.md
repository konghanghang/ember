# Ember 系统架构文档

> 本文档记录 Ember 系统的高层架构、服务边界、关键流转和参考文档入口。
> 供 AI 协作时快速加载系统上下文，避免重复探索代码。

## 文档职责说明

本文件是 Ember 的**系统入口文档**，优先承载以下内容：

- 系统边界、服务职责与核心目录结构
- 核心数据关系、关键状态流转与外部集成关系
- 进入更细粒度参考文档的导航入口

为避免继续膨胀，以下内容不再把“完整清单”长期保留在本文件中：

- 全量配置与环境变量字典：看 [docs/reference/configuration-reference.md](./reference/configuration-reference.md)
- 详细部署与排障步骤：看 [docs/runbooks/deployment.md](./runbooks/deployment.md)、[docs/runbooks/deployment-environment.md](./runbooks/deployment-environment.md)、[docs/runbooks/deployment-troubleshooting.md](./runbooks/deployment-troubleshooting.md)
- Gateway 包端证据：看 [Gateway 抓包与播放排查](./runbooks/gateway-packet-capture.md)；`scripts/gateway-capture/` 为独立 Python 标准库工具，不属于服务运行时，真实采集须显式执行，离线分析不连接外部系统
- 组件关系与主要业务流程的图示总览：看 [docs/reference/system-flow-overview.md](./reference/system-flow-overview.md)
- 115 Cookie 账号到 Infuse/Emby/115 CDN 的完整链路图：看 [docs/reference/p115-playback-end-to-end-flow.md](./reference/p115-playback-end-to-end-flow.md)

当前主文档中的大块枚举型内容已迁移到 `docs/reference/`；后续以目录入口收尾、引用校正和归档准备为主。

---

## 1. 系统概览

Ember 是一个 Emby 媒体服务器的用户管理系统，提供：
- 用户注册/登录（可配置开放注册或兑换码注册，支持邮箱验证码）
- Emby 账号自动创建与生命周期管理（试用 → 续期 → 过期封禁）
- 兑换码系统（注册门控 + 续期工具，统一模型；同一用户同一码仅可兑换一次）
- 付费方案与 Stripe 一次性支付
- 求片订阅（TMDB 搜索 → 管理员审批 → MoviePilot 自动下载）
- 播放排行榜（日榜 / 周榜，从 Emby PlaybackActivity 生成）
- Telegram Bot（订阅审批、新用户通知、排行榜推送、欢迎消息、账号绑定/查询/续期、媒体库统计、媒体库显示偏好、群管网页 Turnstile 入群验证、关键词回复与 `/ban` / `/unban` 封禁管理）
  - Web 全站仅允许同源页面和 `https://web.telegram.org` 嵌入。Telegram 网页版通过该入口打开 Mini App，身份和权限仍由应用校验。代理配置见[部署环境说明](runbooks/deployment-environment.md)。
  - [公开群入群申请](reference/bot-architecture-reference.md#入群申请与直接入群)使用原群地址和 Telegram 的「批准新成员」设置。Bot 按事件类型分流。申请人私聊验证，Mini App 核验本人，普通网页还需回原私聊确认。明确审批入群后只欢迎一次，来源不明沿用群内验证。人工审批由 Telegram 原生申请列表处理。
  - 直接入群提示将人机验证单独放在第一行，放行和封禁并排放在第二行。管理员二次确认后，API 按验证单、群和消息核验待处理状态，回调 Bot 永久封禁。后台区分管理员封禁与验证超时，详见[群管权限与审计](reference/role-permissions-and-audit.md)。
  - [群管命令](reference/bot-architecture-reference.md)在配置群内校验匿名管理员占位身份和发送群。API 以「群匿名管理员」记录此类操作，不关联个人账号。
- 定时任务（过期检查、验证码清理、排行榜生成、Emby Policy 同步）

## 2. 技术栈

| 层 | 技术 |
|----|------|
| 后端 | Go 1.26 + Gin + GORM |
| 数据库 | PostgreSQL 16 |
| 前端 | Vue 3 + TypeScript + Element Plus + Tailwind CSS |
| Bot | Python 3.11 + python-telegram-bot + FastAPI |
| 支付 | Stripe（一次性支付，Checkout Session 模式）|
| 外部集成 | Emby API, TMDB API, MoviePilot API, Stripe API |
| 定时任务 | robfig/cron/v3 |
| 部署 | Docker + Docker Compose |

数据库 schema 约定补充：
- 表名、列名、索引名统一使用 `snake_case`
- Go / GORM 字段继续使用 `CamelCase`，通过显式 `gorm:"column:..."` 映射到数据库列
- API / 前端 JSON 字段继续使用 `camelCase`

## 3. 目录结构

```
services/
├─ api/                          # Go 后端
│  ├─ cmd/ember/main.go          # 统一生产入口：api / gateway 子命令
│  ├─ cmd/p115-contract-check/   # 显式授权后运行的一次性真实 115 只读合同检查器
│  ├─ cmd/p115-transfer-contract-check/ # 显式授权后运行的 retained playback 秒传检查器
│  └─ internal/
│     ├─ entrypoint/             # 单二进制子命令解析、信号与进程分发
│     ├─ app/                    # API 启动装配、路由和 cron
│     ├─ config/                 # 运行期配置定义 / 解析 / 校验
│     │  ├─ config.go            # ConfigService（配置定义/解析/测试/导入）
│     │  ├─ setting.go           # Stripe 支付方式规范化
│     │  └─ errors.go            # 配置层错误定义
│     ├─ models/                 # 数据模型（GORM）
│     │  ├─ user.go              # User（核心用户模型）
│     │  ├─ redemption_code.go   # RedemptionCode（统一兑换码）
│     │  ├─ redemption.go        # Redemption（兑换历史）
│     │  ├─ setting.go           # Setting（系统配置 KV）
│     │  ├─ subscription.go      # Subscription（求片订阅）
│     │  ├─ email_verification.go # EmailVerification（邮箱验证码）
│     │  ├─ telegram_bind_code.go # TelegramBindCode（Telegram 绑定验证码）
│     │  ├─ plan.go              # Plan（付费方案）
│     │  ├─ plan_group.go        # PlanGroup（套餐分组）
│     │  ├─ payment.go           # Payment（支付记录）
│     │  ├─ playback_ranking.go  # PlaybackRanking（播放排行快照）
│     │  ├─ playback_ranking_batch.go # PlaybackRankingBatch（整期元数据与周期幂等）
│     │  ├─ media_quality_cache.go # MediaQualityCache（媒体质量缓存）
│     │  ├─ client_blacklist.go  # ClientBlacklist（客户端黑名单）
│     │  ├─ device_action.go     # DeviceAction（设备操作日志）
│     │  ├─ media_gap.go         # MediaGap（缺集工单）
│     │  ├─ p115_account.go      # P115Account（管理员 115 源账号 / 播放账号加密凭证）
│     │  ├─ playback_transfer_task.go # PlaybackTransferTask（保留式秒传任务与 provenance）
│     │  ├─ emby_access_token.go # EmbyAccessToken（单向摘要映射与本地撤销审计）
│     │  ├─ tv_calendar.go       # TVCalendar（追剧日历 + 订阅 + TMDB 缓存）
│     │  └─ utils.go             # generateCUID()
│     ├─ integrations/           # 外部系统集成
│     │  ├─ emby/
│     │  │  ├─ emby.go           # Emby HTTP 客户端
│     │  │  ├─ library.go        # Emby 媒体库列表/条目查询
│     │  │  ├─ user_configuration.go # 用户 UserConfiguration 原始读取与整体回写
│     │  │  └─ server_identity.go # Gateway 启动期 SystemInfo 身份核对
│     │  ├─ moviepilot/
│     │  │  └─ client.go         # MoviePilot HTTP 客户端
│     │  ├─ p115/
│     │  │  ├─ provider.go       # 115 Cookie / OpenAPI 共用 Provider 业务合同
│     │  │  ├─ cookie_provider.go # 完整 Cookie Provider 组合与编译期接口保护
│     │  │  ├─ cookie_validator.go # Cookie 登录状态只读验证
│     │  │  ├─ cookie_http_adapter.go # 源解析、查重、秒传、Range、直链与删除 Adapter
│     │  │  └─ p115cipher/       # Cookie 上传 AES/LZ4 与下载 RSA 固定向量协议层
│     │  └─ notifier/
│     │     └─ notifier.go       # BotNotifier（火忘式推送通知给 Bot）
│     ├─ playbackgateway/
│     │  ├─ authorization.go     # Emby 应用/设备授权头严格解析
│     │  ├─ gateway.go           # 认证/bootstrap 代理、Token 门控和脱敏传输错误边界
│     │  ├─ runtime.go           # 版本核对、依赖装配、health 与 HTTP 生命周期
│     │  ├─ local_media.go       # 可选本地媒体源：前缀映射、os.Root 根目录边界与只读打开
│     │  ├─ video_local.go       # 115 未产生 302 时的本地文件响应与 decision=local 日志
│     │  ├─ transport.go         # 自有 Emby 连接池与连接建立预算
│     │  ├─ image_cache.go       # 门控后的图片缓存、条件重验与并发合并
│     │  └─ process.go           # 数据库/配置装配，不初始化 API JWT、Bot 或 cron
│     ├─ services/               # 业务逻辑
│     │  ├─ accessauth/
│     │  │  └─ admin_api_key.go  # 全局 Admin API Key 生成、hash、禁用与校验
│     │  ├─ auth/
│     │  │  ├─ service.go        # AuthService（共享装配 / 模板权限应用）
│     │  │  ├─ login.go          # AuthService（登录链路编排）
│     │  │  ├─ register.go       # AuthService（注册链路编排）
│     │  │  ├─ register_persist.go # AuthService（注册落库事务）
│     │  │  ├─ register_notify.go # AuthService（注册通知副作用）
│     │  │  └─ emby_binding.go   # 管理员 Emby 账号自助绑定 / 解绑链路
│     │  ├─ user/
│     │  │  ├─ service.go        # UserService（共享依赖 / Emby 同步）
│     │  │  ├─ admin.go          # 用户管理 / 后台创建 / 续期 / 启停 / 删除
│     │  │  ├─ profile.go        # 用户资料 / 邮箱更新
│     │  │  ├─ password.go       # 用户密码修改 / 管理员重置密码
│     │  │  └─ password_reset.go # 用户邮箱验证码重置密码
│     │  ├─ system/
│     │  │  ├─ service.go        # SystemService（系统信息 / Emby 探活）
│     │  │  └─ expiry.go         # SystemService（过期用户检查）
│     │  ├─ media.go             # 媒体统计（带 5min 缓存）
│     │  ├─ media_quality.go     # MediaQualityService（媒体质量盘点）
│     │  ├─ mediagap/
│     │  │  ├─ service.go        # MediaGapService（缺集扫描 / 搜索候选 / 下发 / webhook 核销）
│     │  │  ├─ types.go          # 缺集领域请求/响应与快照结构
│     │  │  └─ errors.go         # 缺集领域错误
│     │  ├─ subscription.go      # 订阅工作流
│     │  ├─ email/
│     │  │  ├─ service.go        # EmailService（配置读取 / 开关判断）
│     │  │  ├─ verification.go   # EmailService（邮箱验证码发送 / 校验 / 清理）
│     │  │  └─ sender.go         # EmailService（SMTP 发送 / 连接测试）
│     │  ├─ telegram/
│     │  │  ├─ service.go        # TelegramService（绑定/查询/续期）
│     │  │  ├─ wiring.go         # Telegram 默认依赖装配（redemption/subscription/emby）
│     │  │  └─ errors.go         # Telegram 领域错误
│     │  ├─ redemption/
│     │  │  ├─ service.go        # RedemptionService（兑换核心逻辑 + 历史）
│     │  │  ├─ code_service.go   # RedemptionCodeService（兑换码 CRUD）
│     │  │  ├─ errors.go         # 兑换领域错误
│     │  │  └─ types.go          # 兑换领域请求/响应结构
│     │  ├─ playback/
│     │  │  ├─ history.go        # PlaybackHistoryService（播放历史查询）
│     │  │  ├─ profile.go        # UserPlaybackProfileService（用户播放画像）
│     │  │  ├─ profile_list.go   # 用户画像总览聚合
│     │  │  └─ ranking.go        # PlaybackRankingService（播放排行生成）
│     │  ├─ payment/
│     │  │  └─ service.go        # PaymentService（Stripe 支付流程）
│     │  ├─ p115account/
│     │  │  ├─ service.go        # 115 管理员/个人账号控制面、凭证读取与 Cookie 轮换
│     │  │  ├─ routing.go        # personal/system 非敏感路由快照与准入后凭证加载
│     │  │  └─ store.go          # p115_accounts GORM 持久化与 revoked tombstone
│     │  ├─ p115quota/           # Redis 播放租约、用户归因、转存配额及进程内 fake
│     │  ├─ p115ops/             # 115 运维：转存任务只读查询与失败分布、playback 容量清理
│     │  ├─ p115alert/           # 115 账号状态变化告警分发（Gateway 播放回写与 API 容量清理共用）
│     │  ├─ directplay/
│     │  │  ├─ service.go        # 目标查重、秒传、复核与直链候选编排
│     │  │  ├─ failure_backoff.go # 稳定源取链拒绝的短期退避
│     │  │  ├─ store.go          # playback_transfer_tasks 状态与 provenance 持久化
│     │  │  └─ lock.go           # 内容级 PostgreSQL session advisory lock
│     │  ├─ embytoken/
│     │  │  ├─ service.go        # Emby Token 摘要映射、身份解析与三种本地撤销
│     │  │  └─ store.go          # 并发安全 upsert、实时用户状态读取与撤销审计
│     │  ├─ policy/
│     │  │  ├─ effective_policy.go # 普通用户 Emby Policy 统一重算入口
│     │  │  ├─ media_library_settings.go # 分组媒体库模板、用户偏好和同步批次
│     │  │  ├─ view_order.go     # 用户首页媒体库顺序（按 Views Guid 读写 Emby OrderedViews，不落库）
│     │  │  └─ default_view_order.go # 全局默认媒体库顺序、新用户写入与进程内批量应用
│     │  ├─ device.go            # DeviceService（设备管理）
│     │  ├─ tvcalendar/
│     │  │  └─ service.go        # TVCalendarService（追剧日历）
│     │  └─ *_errors.go          # 领域错误定义（按业务拆分）
│     ├─ handlers/               # HTTP 处理层（Gin）
│     │  ├─ auth.go              # 登录 / 注册
│     │  ├─ admin_api_key.go     # Admin API Key 状态 / 生成 / 禁用接口
│     │  ├─ user.go              # 用户管理（列表 / 后台创建 / 编辑 / 删除）
│     │  ├─ redemption_code.go   # 兑换码管理
│     │  ├─ config.go            # 设置中心配置接口
│     │  ├─ setting.go           # 系统配置
│     │  ├─ system.go            # 系统信息
│     │  ├─ media.go             # 媒体信息
│     │  ├─ media_quality.go     # 媒体质量盘点
│     │  ├─ media_gap.go         # 缺集管理
│     │  ├─ subscription.go      # 订阅管理
│     │  ├─ tmdb.go              # TMDB 搜索 / 剧集季列表
│     │  ├─ ranking.go           # 播放排行
│     │  ├─ session.go           # 活跃会话
│     │  ├─ playback_history.go  # 播放历史
│     │  ├─ user_playback_profile.go # 用户播放画像
│     │  ├─ device.go            # 设备管理
│     │  ├─ telegram.go          # Telegram 绑定与 Bot Internal API
│     │  ├─ payment.go           # 支付与方案
│     │  ├─ media_library_policy.go # 媒体库模板 / 用户偏好 / Emby Policy 同步接口
│     │  └─ tv_calendar.go       # 追剧日历
│     ├─ middleware/
│     │  ├─ admin_credential_auth.go # 管理员 JWT / Admin API Key 组合认证
│     │  ├─ jwt.go               # JWTAuth + AdminOnly + UserOnly
│     │  └─ internal_auth.go     # InternalAuth（Bot 内部通信认证）
│     ├─ common/
│     │  ├─ jwt.go               # Token 生成/解析（HS256, 7天有效）
│     │  └─ utils.go             # CalculateExpiryDate
│     ├─ security/secretbox/
│     │  └─ secretbox.go         # CONFIG_ENCRYPTION_KEY 共享 AES-GCM 格式与用途隔离派生
│     ├─ security/tokenhash/
│     │  └─ hasher.go            # purpose 隔离的外部 AccessToken HMAC-SHA256
│     └─ db/
│        ├─ db.go                # DB 初始化 + VerifySchema + Bootstrap（启动期不再调用 AutoMigrate）
│        └─ migrate.go           # 启动期自动迁移：advisory lock + schema_migrations 记账 + 五分支判断
├─ web/                          # Vue 3 前端
│  ├─ src/
│  │  ├─ api/                    # Axios 请求层
│  │  │  ├─ request.ts           # 基础配置：baseURL=/api/v1, 401拦截
│  │  │  ├─ auth.ts              # login, register, getRegistrationMode
│  │  │  ├─ user.ts              # redeem, redemptions, tmdb
│  │  │  ├─ admin.ts             # 管理后台全部接口
│  │  │  └─ console.ts           # 统一认证路由接口（profile, account-links, subscriptions, payments, rankings, media-libraries 等）
│  │  ├─ plugins/
│  │  │  └─ element-plus.ts      # Element Plus 按需组件/指令/样式注册入口
│  │  ├─ components/
│  │  │  ├─ console/             # 控制台外框组件（Sidebar 分区导航 / TopBar 面包屑 / CommandPalette 快速跳转）
│  │  │  ├─ home/                # 首页（HomeScreen 银幕 / SeatingHall 放映厅入座动画 / HomeEntry 入口 / Navbar / FeaturesSection / Footer）
│  │  │  ├─ common/
│  │  │  │  ├─ BrandMark.vue     # 品牌标识（首页与控制台共用）
│  │  │  │  └─ DefaultAvatar.vue # 默认头像（首字母 + 稳定配色）
│  │  │  ├─ ember/               # Ember Web 基础组件层（后台/控制台高频骨架）
│  │  │  │  ├─ data-display/
│  │  │  │  │  ├─ EmberMetricCard.vue # 统计卡基线
│  │  │  │  │  └─ EmberTableCard.vue  # 表格容器 + 分页区基线
│  │  │  │  ├─ filters/
│  │  │  │  │  ├─ EmberDateField.vue      # 单日期筛选字段
│  │  │  │  │  ├─ EmberDateRangeField.vue # 日期范围筛选字段
│  │  │  │  │  ├─ EmberSearchInput.vue    # 搜索输入框
│  │  │  │  │  └─ EmberSelectField.vue    # 下拉筛选字段
│  │  │  │  ├─ forms/
│  │  │  │  │  └─ EmberFormDialog.vue # 通用弹窗表单容器
│  │  │  │  ├─ feedback/
│  │  │  │  │  └─ EmberEmptyStateCard.vue # 空状态容器基线
│  │  │  │  └─ layout/
│  │  │  │     ├─ EmberFilterPanel.vue    # 筛选区容器
│  │  │  │     ├─ EmberPageHeaderCard.vue # 页头卡片
│  │  │  │     └─ EmberSegmentTabs.vue    # 页内分段 tabs
│  │  │  └─ profile/
│  │  │     └─ PlaybackProfileContent.vue # 用户画像共享主体（user/admin 共用）
│  │  ├─ types/api.ts            # 所有 TypeScript 接口定义
│  │  ├─ store/
│  │  │  ├─ auth.ts              # Pinia: token 持久化；role / passwordResetRequired 仅来自 /profile 内存态
│  │  │  ├─ console.ts           # 控制台共享状态（账号资源入口等）
│  │  │  ├─ user.ts              # 用户状态
│  │  │  └─ admin.ts             # 管理员状态
│  │  ├─ router/index.ts         # 路由 + 导航守卫（角色鉴权）
│  │  ├─ constants/consoleNavigation.ts # 控制台导航单一数据源（侧边栏 / 面包屑 / 快速跳转共用）
│  │  └─ views/
│  │     ├─ HomeView.vue         # 首页（放映厅：银幕标题 + 入座动画 + 注册 / 登录入口）
│  │     ├─ LoginView.vue        # 登录
│  │     ├─ NotFoundView.vue     # 404
│  │     ├─ user/
│  │     │  └─ RegisterView.vue  # 注册（动态模式：open/invite，支持邮箱验证码，读取 ?code= 预填兑换码）
│  │     ├─ console/             # 统一控制台（admin + user 共享布局）
│  │     │  ├─ Layout.vue        # 控制台布局
│  │     │  ├─ DashboardView.vue # 概览页（会员状态 / 媒体统计 / 服务器入口 / 最近入库摘要 / Emby 桥接）
│  │     │  ├─ AccountCenterView.vue # 账号中心（邮箱 / 密码 / Telegram 绑定 / 媒体库偏好与排序模式 / 115 播放账号）
│  │     │  ├─ ProfileAnalyticsView.vue # 我的画像
│  │     │  ├─ SubscriptionsView.vue  # 求片订阅
│  │     │  ├─ NewSubscriptionView.vue # 新建订阅
│  │     │  ├─ TVCalendarView.vue # 追剧日历
│  │     │  ├─ RankingsView.vue  # 播放排行
│  │     │  ├─ MyPlaybackView.vue # 播放记录（正在播放 + 个人播放历史）
│  │     │  └─ RenewalCenterView.vue # 续费中心（支付 + 兑换码）
│  │     └─ admin/               # 管理后台
│  │        ├─ UserCenterView.vue # 用户中心（用户管理）
│  │        ├─ UsersView.vue     # 用户管理（筛选 / 后台创建 / 编辑）
│  │        ├─ PlaybackCenterView.vue # 播放中心（实时会话 + 用户画像 + 播放历史）
│  │        ├─ UserPlaybackProfilesView.vue # 用户画像总览（嵌入播放中心容器）
│  │        ├─ UserPlaybackProfileView.vue # 单用户画像（详情）
│  │        ├─ RedemptionCodesView.vue # 兑换码管理
│  │        ├─ RedemptionHistoryView.vue # 兑换历史
│  │        ├─ PaymentCenterView.vue # 计费中心（付费方案 + 支付记录 + 兑换码 + 兑换记录 + 套餐分组）
│  │        ├─ PlanGroupsView.vue # 用户分组 / 权益模板管理
│  │        ├─ useTrackedSyncBatches.ts # 套餐分组页 Emby Policy 同步批次跟踪（批次 ID 存 localStorage，刷新后恢复并轮询；全部成功自动移除，失败保留至手动关闭）
│  │        ├─ DefaultLibraryOrderCard.vue / useDefaultOrderApply.ts # 套餐分组页头「默认顺序」弹窗（排序、批量应用进度与重试；批量状态由页面持有，弹窗关闭后继续轮询，运行中入口按钮显示进度）
│  │        ├─ SettingsView.vue  # 设置中心
│  │        ├─ AdminConfigItemField.vue / useAdminConfigEditor.ts # 设置中心与群管入群设置共用的配置项渲染与草稿保存
│  │        ├─ TelegramModerationView.vue # Telegram 群管（入群设置 + 关键词回复 + 验证记录 + 封禁名单）
│  │        ├─ TelegramGroupSettingsPanel.vue # 群管入群设置（入群验证、欢迎语配置）
│  │        ├─ P115AccountsView.vue # 115 源账号 / 播放账号控制面（含转存任务分段）
│  │        ├─ P115TransferTasksPanel.vue # 115 转存任务只读筛选、失败分布与列表
│  │        ├─ PlansView.vue     # 方案管理
│  │        ├─ PaymentsView.vue  # 支付记录审计
│  │        ├─ SessionsView.vue  # 活跃会话
│  │        ├─ PlaybackHistoryView.vue # 播放历史（嵌入播放中心容器）
│  │        ├─ MediaQualityView.vue # 媒体质量盘点
│  │        ├─ MediaGapsView.vue # 缺集管理
│  │        └─ DevicesView.vue   # 设备管理
│  ├─ vite.config.ts             # dev:3000, proxy /api→:8080, build Rolldown codeSplitting 分包
│  └─ tailwind.config.js         # 自定义色：ember（丝绒红 #B3141D）、cinema（暖白底）、gray/slate 覆盖为暖灰色板
└─ bot/                          # Python Telegram Bot
   ├─ main.py                    # 入口
   ├─ requirements.txt           # Python 依赖
   ├─ Dockerfile                 # 容器构建
   └─ app/
      ├─ config.py               # 启动期环境变量加载
      ├─ runtime_settings.py     # Bot 运行期设置读取（API + TTL 缓存）
      ├─ server.py               # FastAPI + Telegram Application（Webhook 模式，lifespan 负责 HTTP client 生命周期与 notify 入口）
      ├─ handlers/
      │  ├─ telegram_handler.py  # 消息/回调处理（审批、欢迎消息、菜单清理）
      │  └─ search_cache.py      # 搜索会话缓存
      ├─ formatters/
      │  └─ message_formatter.py # Telegram 消息格式化
      └─ clients/
         └─ api_client.py        # Ember API 内部客户端（共享 AsyncClient 连接池）
```

---

### 3.1 Web 信息架构入口

Web 共享组件层、状态管理、路由守卫、关键页面职责与兼容路由已迁移到 [docs/reference/web-information-architecture.md](./reference/web-information-architecture.md)。

主文档只保留高层边界：

- Web 端继续采用“共享布局 / 页面 view / API 层 / Store”分层
- 共享组件层只承载稳定 UI 契约，不侵入业务编排
- 页面职责、中心页 Tab 结构、兼容路由与页面级数据源统一维护在 [docs/reference/web-information-architecture.md](./reference/web-information-architecture.md)

---

## 4. 数据模型

完整字段字典、模型设计要点和关系说明已迁移到 [docs/reference/data-model-reference.md](./reference/data-model-reference.md)。

本节只保留系统入口级摘要。

### 4.1 核心模型分组

- 账号与认证：`users`、`email_verifications`、`telegram_bind_codes`、`p115_accounts`、`emby_access_tokens`
- Telegram 群管：`telegram_group_verifications`、`telegram_keyword_rules`、`telegram_group_bans`。验证单按 `source=direct/join_request` 隔离，申请和成员事件分别按时间与更新 ID 识别批次。申请使用独立的 `join_*` 状态，超时仅拒绝已送达的申请，不对申请人执行群内解禁、踢出或封禁。
- 兑换与支付：`redemption_codes`、`redemptions`、`plans`、`plan_groups`、`payments`、`stripe_webhook_events`
- 内容与行为：`user_point_balances`、`point_ledger`、`resource_submissions`、`resource_transfer_attempts`、`subscriptions`、`subscription_admin_notifications`、`playback_ranking_batches`、`playback_rankings`、`client_blacklists`、`device_actions`
- 追剧与媒体：`tv_calendar_sources`、`tv_calendar_items`、`tv_calendar_subscriptions`、`tmdb_cache`、`media_gaps`
- 系统运行期：`settings`、`failed_emby_async_ops`、`media_gap_scans`、`bot_runtime_locks`、`playback_transfer_tasks`

### 4.2 关键关系

- `User` 是核心主体，向外关联 `Redemption`、`Subscription`、`Payment`、`TelegramBindCode` 和追剧订阅
- 后台“编辑用户”提供分组下拉；仅提交 `planGroup` 时在用户行锁事务内替换当前组权益与分组投影，原期限、访问状态、人工限制及其他权益不变。无需等级配置；目标组已持有返回 409，不覆盖或合并，历史订单不变；提交后复用 Policy 同步。
- `Plan.planGroup/validityType/days → Payment.benefits（新订单单项快照）→ UserEntitlement` 构成售卖与发放主链路；`PlanGroup.entitlementRank` 决定当前生效组，`User.planGroup/expiresAt/resourceAccessGranted` 是重算后的访问投影，不用于限制套餐展示
- `Subscription` 承载媒体订阅状态流转，`APPROVED → INGESTED` 与 Emby 入库事件联动；`SubscriptionAdminNotification` 记录每条 Telegram 管理员审批消息的 `chatId/messageId`，用于 Web / Telegram 任一端审批后的消息同步
- `TVCalendarSource / Item / Subscription` 构成追剧日历缓存和用户关注关系
- `Setting` 作为运行期配置 KV 存储层，不通过外键耦合业务表；全局 Admin API Key 仅在该表保存 `external_api_key_hash`，不保存明文
- `P115Account` 同时承载管理员全局 source/shared playback 与普通用户唯一个人 playback；个人账号以 `ownerUserId` 关联用户，解绑写入清空 owner/凭证的 revoked tombstone，管理员控制面始终排除个人和 revoked 记录
- `EmbyAccessToken` 通过 `serverId + HMAC-SHA256(AccessToken)` 关联 Ember 用户；用户删除后只允许保留已撤销且 `userId` 置空的审计行，明文 Token 永不落库
- source 账号同时持有 `embyPathPrefix + sourceRootId`，把 Emby 本地路径映射到 115 源目录；首期是一对一账号配置，不建立独立路径映射表
- `PlaybackTransferTask` 通过 source/playback 账号、SHA1 和 size 记录保留式秒传 provenance；签名 URL 与 Cookie 永不落库

### 4.3 维护约束

- 数据库 schema 真相以 `infrastructure/database/` 顶层 migration 为准
- 改模型字段、索引、表结构、约束时，必须同时补 SQL migration
- 完整字段表、枚举和表关系图统一维护在 [docs/reference/data-model-reference.md](./reference/data-model-reference.md)

---

## 5. 后端服务层

### 5.1 AuthService (`services/auth/service.go`, `services/auth/login.go`, `services/auth/register.go`, `services/auth/register_persist.go`, `services/auth/register_notify.go`, `services/auth/emby_binding.go`)

**登录流程**：
1. 通过 `ConfigService` 读取登录保护公开配置；若 `turnstile_login_enabled=true`，则先校验 `turnstileToken`
2. Turnstile 校验通过后再查找用户（`lower(username) = ?` 大小写不敏感比较，按 `createdAt ASC` 取最早记录）→ Admin: bcrypt 校验 → 普通用户: 优先以 Emby 为权威认证，Emby 通过且 `embyUser.ID == user.EmbyID` 时同步本地 hash；Emby 失败时降级本地 bcrypt 校验
3. **不再反向覆盖 Emby 密码**：本地通过 + Emby 失败的路径不再调用 `UpdateUserPassword`，登录链路不修改 Emby 端密码
4. **EmbyID 错配显式拒登**：Emby 返回 `embyUser.ID != user.EmbyID` 时记 ERROR 日志（`username / localEmbyID / remoteEmbyID`）+ 返回与"用户名或密码错误"统一文案，不再静默走兜底
5. 过期用户**可以登录**（前端显示过期提示 + 兑换入口）
6. `/login` 在 15 分钟窗口内限制同 IP + 用户名失败 10 次、同 IP 失败 30 次，`/forgot-password/reset` 限制同 IP 验证码错误 10 次；超限返回 429 + `Retry-After`。`/user/register` 限制同 IP 每小时成功注册 3 次，失败的注册不计数。`/internal/telegram/bind` 限制同一 Telegram 账号 15 分钟内绑定失败 5 次，绑定成功清零。计数在 API 进程内存，重启清零、多副本不共享；登录成功只清 IP + 用户名计数。其余 Internal API 与 Telegram 登录不受限。Emby 不可用且本地密码不匹配时按凭证错误计数

**注册流程**：
1. 通过 `ConfigService` 读取 `registration_mode` → `"invite"`: 调用注册场景兑换码校验（会额外校验 `registrationPlanGroup` 仍存在）→ `"open"`: 读取 `default_trial_days`
2. 调用 `ConfigService.IsRegistrationEmailAllowed(email)` 做注册邮箱域名白名单门控；非空白名单且邮箱域名不在白名单内时直接返回 400，不消耗邀请码、不调用 Emby、不写库；空白名单视为关闭限制（详见 §5.5 与 §5.13；reset / change_email / 后台创建用户不走该门控）
3. 如果 `ConfigService` 解析的 `email_verification` 开启，且 SMTP 已配置：校验邮箱验证码（VerifyCode 在事务中"校验即消费"，详见 §5.13）
4. 创建 Emby 用户：开放注册且 `default_trial_days <= 0` 时，在设置 Emby 密码前先写入 `IsDisabled=true` 初始策略；随后设置 Emby 密码并创建本地用户（含 bcrypt hash）；invite 模式使用兑换码必填的 `registrationPlanGroup` 写入 `users.planGroup`；open 模式显式写入当前默认分组，避免新增用户继续依赖 `users.plan_group IS NULL` 的隐式跟随语义
5. invite 模式按兑换码的限时/永久类型授予对应分组权益并记录兑换快照；永久码不走零天试用禁用分支，开放注册零天试用保持原行为。本地事务提交后调用 `ApplyEffectiveUserPolicy(user_registered)` 全量写入当前有效 Emby Policy；若外部写入失败，注册仍按成功返回，响应带 `policySyncStatus=pending`，并记录 `emby_policy_sync_tasks(status=pending, reason=user_registered)` 交给 Policy worker 重试
6. 签发 JWT
7. 火忘式通知 Bot（新用户注册）

**唯一性校验**：`ensureRegisterUserUnique` 用 `lower(username) = ?` / `lower(email) = ?` 比较，与登录链路保持一致；schema 层由 `20260426_01_users_lower_unique_indexes.sql` 创建的函数唯一索引（`uq_users_username_lower` / `uq_users_email_lower`）兜底，避免并发或多入口写入造成大小写逻辑重复账号。

**关键 struct**：
- `RegisterUserRequest{Username, Password, Email, Code, EmailCode}` — Code/EmailCode 可选
- `LoginRequest{Username, Password, TurnstileToken}`
- `LoginResponse{Token, User, IsExpired}`

**Admin API Key**（`services/accessauth/admin_api_key.go`）：
- 设置中心提供全局 Admin API Key 的状态、生成 / 轮换和禁用能力；生成的明文以 `ember_sk_` 开头，只在 `POST /api/v1/admin/external-api-key` 响应中返回一次
- 数据库只保存 `settings.external_api_key_hash`（SHA-256 hex）；空值表示未启用，重新生成会覆盖旧 hash，禁用会清空 hash
- 校验路径由 `AdminCredentialAuth()` 识别 `Authorization: Bearer ember_sk_xxx`，使用 constant-time compare 对比 hash；成功后注入 `authType=api_key`、`role=admin`、`userID=api_key`
- API Key 没有真实当前用户语义，不进入 `/api/v1/user/*`、统一认证用户侧接口或 `/api/v1/internal/*`；管理 key 本身的接口禁止 API Key 自管理

**管理员 Emby 账号自助绑定**（`emby_binding.go`）：
- `ListAdminEmbyUsers(userID, {query, limit})` — 要求 `query` 至少 2 个字符；通过 `EmbyService.GetUsers` 拉取 Emby 用户列表后在服务端按用户名 / ID 过滤并截断到 `limit`，再合并本地 `users.emby_id` 占用状态；返回 `data[]`，每项包含 `embyId / name / hasPassword / boundUsername / boundToCurrent / available`，供前端选择绑定目标；前端弹窗不自动加载全量 Emby 用户
- `BindEmbyAccount(userID, {embyId})` — 复用 `EmbyService.GetUserByID` 校验目标 Emby 用户仍存在 → 应用层先查冲突：当前用户已绑同一 ID 走幂等成功；当前用户绑了其他 ID 返回 409 `ErrEmbyAlreadyBound`；目标 ID 已被其他本地账号占用返回 409 `ErrEmbyUserOccupied`（错误消息含冲突方 username）→ UPDATE `users.emby_id`；DB 层由偏唯一索引 `uniq_users_emby_id` 兜底并发，`23505` 唯一约束冲突翻译为 `ErrEmbyUserOccupied`
- `UnbindEmbyAccount(userID)` — 直接清空 `emby_id`，幂等；不删除 Emby 真实用户、不修改 Emby 任何属性
- 不影响登录链路：管理员仍走本地密码；该接口仅用于让管理员获得普通用户级别的 Emby 相关读权限（媒体 latest、个人播放档案、自助兑换等）
- 绑定流不接收 Emby 明文密码；外部 Emby 用户不存在返回 404，Emby 配置缺失或不可达返回 502，401 只保留给 Ember 登录态失效
- 不影响启动期 `seedDefaultAdmin`：seed 仍纯本地，不调用 Emby

### 5.2 UserService (`services/user/service.go`, `services/user/admin.go`, `services/user/profile.go`, `services/user/password.go`, `services/user/password_reset.go`)

- `GetUsers(page, pageSize, search, isActive, expiresAfter, embyStatus, planGroup, entitlementGroup)` — 分页搜索（`expiresAfter` 格式 `YYYY-MM-DD`，筛选 `expiresAt > expiresAfter`；`embyStatus` 支持 `available/disabled/unlinked`）。`planGroup` 筛选已应用的当前分组，未设置分组时归入系统默认组，不实时重算到期回退；`entitlementGroup` 按持有权益筛选，仅匹配永久或到期时间严格晚于本次检查时刻的权益，不要求该组当前生效。两者可独立使用或取交集，计数与分页共享检查时刻，每个用户只返回一行；查询不改变用户权益或访问状态。
- `UpdateUserByAdmin(userID, req)` — 对普通用户更新邮箱/状态，并可通过 `expiresAt` 或 `clearExpiresAt=true` 设置当前组到期时间/永久；无偏移日期按 `CRON_TIMEZONE` 解析，继续兼容 RFC3339。编辑表单统一提供保持不变（默认）、延长天数、指定日期和设永久，移除操作列独立延期入口。`extendDays` 与资料在同一事务保存，必填 `operationId` 复用既有权益审计保证延期重试幂等；延期不能与换组、日期或永久混合提交。换组与改期限分开保存；单独换组沿用保留期限的原子迁移，其他组权益和人工限制保持不变，不影响订单快照。独立权益入口直接提供延长天数、指定到期时间、设为永久三种操作及撤销。
- 管理员账号复用 `PUT /api/v1/admin/users/:id` 与“编辑用户”表单调整所属分组，可合并原有邮箱/启停修改；换组不发放或迁移权益，不改变有效期、角色和资源访问投影，不触发 Emby Policy 同步。管理员不显示“权益”入口或期限控件，后端仍拒绝管理员的期限与权益调整。115 播放来源与配额继续读取所选分组的现有配置，不按管理员身份隐式借用共享账号。
- `ExtendExpiry(userID, days)` — 已过期从 now 起算，未过期从 ExpiresAt 叠加
- `GetProfile(userID)` — 获取用户个人资料
- `UpdateEmail(userID, req)` — 邮箱变更落库；`UpdateEmailRequest{NewEmail string \`binding:"required,email"\`, Code string \`binding:"required,len=6"\`}`，先做 `unchangedEmailCheck` → 调用 `EmailService.IsRegistrationEmailAllowed(newEmail)` 做注册邮箱域名白名单门控（命中拒绝在事务开启前直接返回，不消费验证码、不写库；与 `SendEmailChangeCode` 共用同一份语义防御 send-code 通过后管理员收紧白名单的窗口）→ 事务内 `EmailService.ConsumeCodeTx(tx, newEmail, code, change_email)`（校验即消费）→ `UPDATE users.email`；返回 `*UpdateEmailResult{OldEmail, User}` 由 handler 用于 fire-and-forget 通知旧邮箱
- `UpdatePassword(userID, old, new)` — Emby + 本地 hash 同步
- `ResetPassword(userID, new)` — 管理员重置，Emby + 本地 hash 同步
- `ResetPasswordByCode(email, code, newPassword)` — 通过注入的验证码校验能力完成邮箱验证码重置，不再在方法内部自行构造 EmailService
- `ToggleUserStatus(userID)` — 翻转 IsActive

### 5.3 RedemptionCodeService (`services/redemption/code_service.go`)

- `CreateRedemptionCode(maxUses, validityType, defaultDays, expiresAt, registrationPlanGroup, notes)` — 生成 16 字符 hex 码；`registrationPlanGroup` 必填，创建时校验分组存在
- `CreateRedemptionCodesBatch(count, maxUses, validityType, defaultDays, expiresAt, registrationPlanGroup, notes)` — 批量生成兑换码，`registrationPlanGroup` 必填，单次最多 100 个，整批事务提交
- `GetRedemptionCodes(page, pageSize, showAll, code, status, registrationPlanGroup)` — 支持按兑换码关键字、状态（`active|expired|exhausted`）和注册套餐分组过滤，并返回 `notes`、`registrationPlanGroupName`；未指定 `status` 且 `showAll=false` 时仅返回当前仍可兑换的码
- `ValidateRegistrationCode(code)` — 注册场景兑换码校验；查找 + IsValid()，并强校验 `registrationPlanGroup` 仍存在
- `ValidateRenewalCode(code)` — 续期场景兑换码可用性校验；实际兑换只向 `registrationPlanGroup` 指定组发放权益；旧码由 migration 标记 `legacyInvalidated`，注册/续期均拒绝
- 创建、批量和编辑统一支持 `validityType=duration|permanent`；省略类型按 `duration` 兼容旧请求。限时要求 `defaultDays > 0`，永久要求 `defaultDays=0`；`expiresAt` 仍仅控制兑换码截止时间。管理表单区分权益有效期与兑换截止时间，用户端和后台历史显示权益类型。
- `UseCode(code)` — 原子递增 usedCount

### 5.4 RedemptionService (`services/redemption/service.go`)

**核心方法 `RedeemCode(userID, code)`**：
1. 开启事务后查询兑换码并校验 `IsValid()`
2. 在事务中检查 `redemptions(userId, code)` 是否已存在，存在则返回 `ErrRedemptionDuplicate`
3. 对用户行执行 `FOR UPDATE`，通过与注册共用的 `CodeBenefit` 解析兑换码，再由权益服务授予 `registrationPlanGroup` 指定组：限时按既有规则累加，永久保存 `validityType=permanent/expiresAt=null`；重算当前生效组，不覆盖其他组权益或解除人工限制（**Emby 调权移到 commit 后执行**）
4. 先插入含 `validityType/days` 快照的 Redemption 记录，后续修改兑换码不回写历史（依赖 `redemptions(userId, code)` 唯一约束兜底并发重复兑换）
5. 原子递增 usedCount（`WHERE usedCount < maxUses AND (expiresAt IS NULL OR expiresAt > now)`）→ 提交
6. 事务内写入 `emby_policy_sync_tasks(status=pending, reason=redemption_renewal)`，commit 后异步调用 `ProcessPendingUserPolicySync` 立即消费：成功后刷新 Emby 禁用缓存；进程中断时由 Policy worker 接手；同步失败任务落为 `failed`，由管理员在用户管理中手动重试

### 5.5 ConfigService (`config/config.go`)

- `List()` — 返回配置定义 + 当前解析结果（来源、是否有值、是否敏感、是否需重启）
- `Update(key, req, userID)` — 更新单项配置，支持敏感值加密存储
- `ResolveString(key)` / `GetString(key)` — 统一配置读取入口
- `GetRegistrationMode()` / `GetDefaultTrialDays()` / `IsEmailVerificationEnabled()` / `GetStripeAllowedPaymentMethods()` / `GetRegistrationAllowedEmailDomains()` — 业务配置便捷读取
- `IsRegistrationEmailAllowed(email)` — 注册邮箱域名白名单门控；空白名单视为关闭，非空时按 `mail.ParseAddress` 解析后的 host 与白名单做精确小写比较（不做后缀匹配），由 `auth.RegisterUser` 与 `email.SendVerificationCode(register)` 共用同一份语义；保存时由 `validateRegistrationEmailDomains` + `normalizeRegistrationEmailDomains` 拒绝非主机名格式（协议 / 端口 / 路径 / 通配符 / `@`），并落库为小写、去重、按字典序排序的稳定形态
- `TestGroup(group)` — 分组配置连通性测试（v1: `media`、`email`）

**关键职责**：
- 配置定义注册表（标签、分组、类型、校验、默认值）
- 读取策略由配置定义控制：已托管的运行期集成配置优先数据库并可禁用 env 回退；部署边界配置仍保留 env / default 解析
- 敏感值加密：`CONFIG_ENCRYPTION_KEY`
- 运行期配置中心 API 的后端基础设施
- `external_api_key_hash` 属于设置中心可见的只读敏感项，由 Admin API Key 专用接口写入或清空，不通过通用 `UpdateConfig` 手填

**缓存边界**：
- 普通数据库配置按 key 使用进程内 `60s` 惰性 TTL 缓存，同时缓存不存在记录；TTL 从加载时间计算，命中不会续期，过期后的下一次访问同步回源
- 单 key 并发 miss/过期会合并回源；设置中心及已知直接写 `settings` 的路径成功后失效当前 API 进程对应 key，并防止失效前的在途结果重新填回
- 当前没有后台自动刷新、`expireAfterAccess`、空闲条目主动淘汰或跨进程失效；独立 Gateway 的 `LOG_LEVEL`、`PLAYBACK_GATEWAY_WEB_ENABLED`、`P115_TRANSFER_TRIGGER_MODE`、`P115_PROXY_URL` 使用另行定义的 `60s` policy
- 运行期配置保留现有进程内缓存。出现持续查询热点、同步回源阻塞或失效竞态时，按[配置参考](reference/configuration-reference.md)重新评估。取舍见[缓存演进归档](archive/plan/architecture/runtime-settings-cache-evolution.md)。

### 5.6 SystemService (`services/system/service.go`, `services/system/expiry.go`)

- `GetSystemInfo()` — 统计：用户数、活跃数、兑换码数
- `CheckExpiredUsersWithContext(ctx)` — **cron 核心**：扫描当前期限已到的普通用户，在行锁内重算有效权益（排除保号失效项），有其他有效组则回退，无权益才停用；提交后复用完整 Policy 同步；支持 `context cancel`，并对错误样本 / 失败用户返回做上限保护，避免长时间任务在中断或大量失败时继续无界膨胀

### 5.7 EmbyService (`integrations/emby/emby.go`)

Emby 媒体服务器 HTTP 客户端，10 秒超时。

| 方法 | Emby 端点 | 用途 |
|------|-----------|------|
| `AuthenticateUser` | `POST /emby/Users/AuthenticateByName` | 用户认证 |
| `CreateEmbyUser` / `CreateEmbyUserWithInitialDisabled` | `POST /emby/Users/New` | 创建账号；0 天试用注册会在设置密码前追加初始禁用 Policy；后续步骤失败且回滚删除也失败时返回带账号 ID 的错误，由调用方交给删除补偿队列 |
| `UpdateUserPassword` | `POST /emby/Users/{id}/Password` | 修改密码 |
| `SetUserPolicy` | `POST /emby/Users/{id}/Policy` | 封禁/解封（IsDisabled） |
| `GetMediaStats` | `GET /emby/Items/Counts` | 媒体库统计 |
| `GetLibraries` | `GET /emby/Library/VirtualFolders/Query` / `GET /emby/Library/VirtualFolders` | 媒体库列表；过滤 Emby 系统生成的 `boxsets` 合集入口 |
| `GetAdminLibraryContext` | `GET /emby/Users` + `GET /emby/Users/{adminUserId}/Views` | 返回确定的管理员 ID 和同一用户上下文下的媒体库视图；找不到管理员直接失败 |
| `GetUserConfigurationRaw` / `SetUserConfigurationRaw` | `GET /emby/Users/{id}` / `POST /emby/Users/{id}/Configuration` | 读取完整用户配置并整体回写；媒体库顺序只替换 `OrderedViews`（写入库 `Guid`，同时清理本次提交库的旧 `ItemId` 条目），`Configuration` 缺失时不写入 |
| `GetUserLibraryItemsByIDs` | `GET /emby/Users/{adminUserId}/Items?ParentId=...&Ids=...&Recursive=true` | 在同一管理员上下文中查询候选条目与所选媒体库的交集，避免混用用户 Views 与全局 Items |
| `GetUsers` | `GET /emby/Users` | 连接测试 |
| `GetDevices` | `GET /emby/Devices` | 设备列表 |
| `GetAllSessions` | `GET /emby/Sessions` | 全量会话（含非播放） |
| `LogoutDevice` | `DELETE /emby/Devices/{id}` | 强制设备下线 |

**认证方式**：`X-Emby-Token` 头

**配置读取**：
- `refreshConfig()` 在调用前通过 `ConfigService` 重新解析 `EMBY_URL` / `EMBY_API_KEY`
- Emby 相关配置已切换为设置中心托管，运行期不再隐式回退到 Docker env
- 设置中心改完 Emby 配置后，无需重启 API 即可对新请求生效

### 5.8 MediaService (`services/media.go`)

- `GetEmbyConfig()` — 返回前端展示所需的默认入口（优先取 `NEXT_PUBLIC_EMBY_URL`，为空时回退 `EMBY_URL`）与可选 `PLAYBACK_GATEWAY_URL`（通过 `/emby/config` 的 `url` 与 `gatewayUrl` 下发）；配置了 `PLAYBACK_GATEWAY_URL` 时概览页主推 Gateway 入口并将默认入口作为次入口，未配置时继续主推默认入口
- `IsEmbyConfigured()` — 代理 `EmbyService.IsConfigured()`，供 dashboard 媒体接口在调用上游前判断"系统是否已配置 Emby"，避免把"未配置"当成上游错误返回
- `GetMediaStats()` — 5 分钟 RWMutex 缓存层；Emby integration 继续解析上游 PascalCase，HTTP handler 映射为 `data.movieCount / seriesCount / episodeCount`，Web Dashboard 与 Bot `/count` 共用该 Ember camelCase 合同
- `GetLatestItems(embyUserID, itemType, limit)` — 通过 Emby `/Users/{userId}/Items/Latest` 获取最近入库媒体，并做短 TTL 去重缓存

> Dashboard 三个接口（`/emby/config`、`/media/stats`、`/media/latest`）在 emby 未配置 / 用户未绑定 Emby 时返回 `200 + configured/bound` 业务标志位，仅在依赖已配置但调用真实失败时才走 `500 + "上游服务暂不可用"`；详见 [docs/reference/api-response-standard.md](reference/api-response-standard.md) 的《未初始化态 vs 上游错误》章节。前端首屏探测请求统一带 `silent: true`，由组件自行渲染空态，避免 fresh-install 场景下叠加触发全局 toast。

### 5.9 SubscriptionService (`services/subscription.go`)

- 普通用户取消以 `id + user_id + status=PENDING` 原子条件删除；本人订阅已被审批时返回 409，前端刷新列表，不存在或非本人记录保持 404。取消先完成时审批条件更新不命中，不启动通知和 MoviePilot 下发；管理员删除权限保持不受状态限制。

- `CreateSubscription(userID, type, name, tmdbId, season)` — 提交前强校验用户 `embyId` 非空，且显式读取并按 `resourceAccessGranted && !EmbyAccessDisabled` 判定资源可用；新建与重新提交共用此查询，不按请求时钟重算过期，也不依赖 `embyDisabled` 缓存；随后在事务内同时串行化“同资源活跃唯一”和“用户当天自动通过额度”两类约束。命中所属 `PlanGroup.subscriptionAutoApproveDailyLimit` 时直接写 `APPROVED + reviewedAt + reviewSource='AUTO_QUOTA'` 并异步下发 MoviePilot，只向管理员发送只读通知；超额时继续写 `PENDING` 并走现有待审批通知。命中已有活跃订阅返回 `AlreadyExists=true` 幂等成功（不再 409）
- `ResubmitSubscription(userID, rejectedSubscriptionID, note)` — 同上资格校验、幂等保护和自动通过额度判断；新记录写入 `retryFromId`，原记录保持 `REJECTED`
- `ApproveSubscription(ctx, id)` — **批次 2 改原子状态转移**：`UPDATE WHERE status='PENDING'`，`RowsAffected=0` 返回 `ErrSubscriptionStateConflict` → handler 映射 409。MoviePilot 调用从同步路径剥离到 commit 后 `async.SafeGoCtx(ctx, "subscription.dispatchMoviePilot", ...)`，失败仅写 `mpError`，状态保持 APPROVED；状态更新成功后异步同步所有已落库的 Telegram 管理员审批消息并移除按钮
- `RejectSubscription(id, reason)` — 同样原子状态转移，`RowsAffected=0` 返回 `ErrSubscriptionStateConflict`；状态更新成功后异步同步所有已落库的 Telegram 管理员审批消息并移除按钮
- `RedispatchSubscription(id)` — **批次 2 新增**：管理员手动重试 MoviePilot 调用，仅在 `status='APPROVED'` 且 `mpError != nil` 时允许；状态保持 APPROVED；mpError 由本次结果覆盖。路由 `PUT /api/v1/admin/subscriptions/:id/redispatch`
- `ManualSearchSubscription(id, season?)` — 管理员手动补偿搜索，仅允许 `APPROVED` 订阅；电影按 `tmdbId + movie` 搜索，单季剧按订阅季号搜索，整剧订阅 (`season=0`) 必须显式提交季号。路由 `POST /api/v1/admin/subscriptions/:id/manual-search`
- `ManualDispatchSubscription(id, candidate, season?)` — 管理员将选定候选直接下发 MoviePilot 下载入口；请求体带 `torrent_in` 与 `tmdbid`，TV 订阅同时带 `season`，整剧订阅 (`season=0`) 必须提交搜索时使用的季号；订阅状态保持 `APPROVED`。成功清空 `mpError`（清除旧的自动订阅失败痕迹）；**失败不写 `mpError`**（避免与 `RedispatchSubscription` 的"重试订阅创建"链路混用，redispatch 可见条件依赖 `mpError` 非空），仅同步返回错误。`POST /api/v1/download/add` 业务失败（HTTP 200 + 顶层 `success=false`）由 `DispatchDownloadCandidate` 显式识别，不再被误判为 `Accepted:true`；该路径返回 sentinel `ErrMoviePilotBusinessRejected`，handler 层 `errors.Is` 命中后映射为 **409 Conflict**（业务拒绝是状态冲突，如重复添加），业务原因（脱敏后的 message）透传给管理员；基础设施错误（网络/HTTP 5xx）仍走 `SafeUpstreamError` 脱敏 + 500
- `MarkSubscriptionIngestedAsAdmin(id)` — 管理员校验 Emby 后手动收口为 INGESTED；批次 2 起触发与 webhook 一致的 `notifyIngested` 通知
- `MarkSubscriptionsIngestedByWebhook(payload)` — **批次 2 拆分整剧 / 单季命中策略**：
  - 单季订阅 (`season=N`)：webhook 命中即 INGEST
  - 整剧订阅 (`season=0`)：用 TMDB 已播出剧集清单计算总量 `X`，再结合 Emby 当前实际库存与 `IGNORED` 集排除项计算已完成集数 `Y`，写 `ingestProgress="Y/X"`；`Y >= X` 时自动收口为 INGESTED 并触发用户通知。TMDB / Emby 任一侧缺失时不做错误自动收口，fallback 记最近一集 `S01E10`，由管理员通过 `MarkSubscriptionIngestedAsAdmin` 显式确认
  - 剧集 webhook 缺主条目 `tmdbId` 时，会调用 `resolveSeriesTMDBIDBySeriesID(seriesId)`；该解析结果已加 5 分钟进程内 TTL 缓存，避免同批 webhook 反复查询 Emby

### 5.10 DeviceService (`services/device.go`)

- `GetDevices(req)` — 设备列表（支持 userId/clientName/isBlacklisted 过滤 + 分页）
- `GetBlacklist()` / `AddClientToBlacklist()` / `RemoveClientFromBlacklist()` — 客户端黑名单管理
- `LogoutDevice(deviceID)` — 强制注销单设备
- `LogoutBlacklistedDevices()` — 批量注销黑名单设备
- `GetStats()` — 客户端分布、设备分布、黑名单数量、活跃会话数
- `GetDeviceActions(limit)` — 最近设备操作日志

### 5.11 MediaGapService (`services/mediagap/service.go`)

- `ScanMediaGaps(tmdbId?)` — 常规扫描对 Emby 连载剧的已激活季发现新增缺集，同轮复核未收口工单，包括已完结剧集。连载列表为空仍复核存量，定向扫描仅处理指定 TMDB ID。后台异步执行，PG advisory lock 保证跨副本扫描互斥。执行入口用 `defer` 覆盖正常、取消和 panic 收尾，以独立上下文写终态和释放锁；解锁失败销毁物理连接，不能把持锁 session 归还连接池。
- 超级管理员与具有 `mediaGap.scanSeries` 权限的运营通过「指定剧集扫描」输入单个 TMDB ID，或在聚合卡片点击「重新扫描」。两个入口都刷新 TMDB 元数据并读取 Emby 库存，覆盖该剧所有已收录季，支持完结剧，不为零库存季批量建单。预检只读配置，单次扫描使用自己的 TMDB 密钥快照。全库扫描和存量专用重试仍限管理员。
- 全库、指定剧集及重扫使用同一 `EmberFormDialog`。扫描请求及后台终态分别写入操作审计，目标为规范化 TMDB ID 或 `all`。定向查询成功但没有匹配剧集时，状态返回 `seriesNotFound=true`，页面提示未找到并刷新工单。
- [库存复核与分类](./reference/system-flow-overview.md#12-缺集工单)按 TMDB ID、季号和集号核对 [Emby 库存](./reference/emby-media-gap-contract.md)。同剧多版本分别完整读取，按 Emby 分集 ID 跨版本去重，优先使用分集自身的组内归属。组外归属或重复分集的核销、分类证据冲突时整剧跳过，不使用局部库存写回工单。
- 只复核存量的剧集复用上次已播摘要和单集 ID，不请求 TMDB 或补建历史工单。整剧查无匹配时保留待复核工单，查询失败不据此判定缺失。重分类不触发下载，也不计入 Bot 新增工单摘要。
- 单季 TMDB 元数据失败时该剧扫描失败，不把残缺结果算成功；批次返回失败剧集、季号（已知时）和安全原因。状态接口区分 `succeeded / partial / failed`，全部失败为 `failed`；数据库沿用 `success / failed`，部分失败落 `failed` 并保存计数摘要。Web 展示失败项并支持指定 `tmdbId` 强制重扫；失败清单属于当前进程的最近一次任务状态，不是持久化历史清单。
- `ListGroupedMediaGaps(query)` — 默认 `status=OPEN`，在查询阶段仅保留 MISSING / SEARCHED / REQUESTED / DISPATCH_FAILED，再分组、排序、统计和分页。全已入库、全已忽略或两种终态混合的剧集退出默认列表。`ALL` 或指定状态可查历史。页码超界回退最后有效页，空结果为第 1 页。明细接口省略状态仍返回全部状态。
- Web 两种视图默认请求 `status=OPEN` 和 `category=ACTIONABLE`，包含中间、末尾和未分类工单。聚合视图支持 `sort=priority`，优先展示有中间缺集的剧。省略分类可查全部待跟进工单。分类计数按工单计算，列表按剧聚合时同剧只展示一次。
- 管理员可确认疑似合集、编号异常或恢复待补，仅作用于同剧同季相同疑似类型的开放工单。分类决定与工单状态分开保存，确认不会把工单改为已入库或已忽略。参见[缺集接口契约](./reference/api-endpoint-catalog.md#缺集分类与复核)。
- `SearchGap(id)` — MoviePilot 搜索候选，以读取时状态为条件回写；仅 MISSING 推进 SEARCHED，保留 REQUESTED 搜索入口。冲突返回 409，前端清空旧候选并刷新。
- `DispatchGap(id, candidate)` — 先取得工单级 PG session advisory lock，再读取工单；持锁直到外部下发及结果回写结束。发送前以 `id + status + dispatchSnapshot` 条件记录 REQUESTED、候选快照、请求时间及“结果待确认”。同工单并发下发返回 409；普通请求不能重发 REQUESTED，显式重发必须携带 `retry=true` 和当前 `expectedUpdatedAt`，Web 二次确认提示先核对 MoviePilot。
- 下发受理后清空 `lastDispatchError`；明确业务拒绝进入 DISPATCH_FAILED 并保留安全原因；网络/HTTP 等不能确认是否受理的错误保持 REQUESTED 和待确认提示。中断或回写失败也保留发送意图，禁止自动重试。结果回写使用独立上下文及快照条件，不能覆盖人工忽略或入库终态；409 不代表已撤回外部请求，也不承诺上游 exactly-once。失败后 Web 刷新权威列表与当前工单，保留有效候选；目标已不在当前筛选页时关闭弹窗。
- 扫描元数据不携带旧状态，历史空状态单独条件修复；Webhook 与扫描入库在 SQL 中保留 IGNORED 和已有 ingestedAt，核销及清理统计使用实际影响行数。
- 缺集 Webhook 依据 [Emby 分集范围](./reference/emby-media-gap-contract.md#入库通知的分集范围)核销同一 Emby 剧集、同一季内起止集号之间的已有工单。缺少末集时仅对带跨集标记的文件按条目 ID 复核。单集沿用原匹配顺序，订阅与追剧日历仍按原事件处理。
- `DeleteClosedGaps(ids)` — 管理员单条/批量删除已入库或已忽略工单；显式 ID 列表最多 100 条，去重后在事务内按 ID 顺序 `FOR UPDATE` 锁定并重新校验。任何记录缺失、未收口或删除失败都整批回滚；不取消 MoviePilot 下载、不删除媒体文件。删除忽略记录也移除其扫描抑制依据，仍缺集时后续扫描可重新生成。
- Web 将 `OPEN` 展示为“待跟进”，包含待处理、已搜索、已下发和下发失败。聚合卡片的季集明细直接消费后端返回的 `seasons`，不随未提交的筛选选项二次裁剪；季摘要显示工单数，只有终态记录时隐藏整季忽略操作；没有季集明细时不推断工单已入库或已忽略。查询失败清除旧列表和统计并显示独立错误态，迟到失败不得覆盖较新的成功结果。
- 明细视图提供单条删除及当前页勾选删除，非终态不可选；确认框显示数量和忽略记录重新生成风险。删除成功或冲突后刷新列表，页码超界回退并清空旧选择，不提供按筛选条件一键清空。
- `IgnoreGap(id, reason)` — 将单条缺集工单标记为 `IGNORED`；显式忽略写 `ignoreReasonCode='manual'`
- `MarkIngestedByWebhook(payload)` — Emby webhook 命中缺集工单后按状态分支处理：
  - `MISSING` / `SEARCHED` / `REQUESTED` / `DISPATCH_FAILED` → 收口为 `INGESTED`
  - `INGESTED` → noop
  - `IGNORED` → **仅 INFO 日志，不再清空 `ignoredAt / ignoreReason / ignoreReasonCode`**（管理员的忽略决定不能被自动撤销）

### 5.12 MoviePilotClient (`integrations/moviepilot/client.go`)

- `IsConfigured()` — 检查 `MOVIEPILOT_URL` 与 `MOVIEPILOT_API_KEY` 是否齐全
- `TestConnection()` — `GET /api/v1/site/`，请求头使用 `X-API-KEY`
- `CreateSubscription(type, name, tmdbId, season)` — `POST /api/v1/subscribe/`，请求头使用 `X-API-KEY`（`type` 转中文：movie→电影, tv→电视剧；`season>0` 时透传季号）
- `SearchMediaCandidates(tmdbId, mediaType, season)` — `GET /api/v1/search/media/tmdb:<tmdbId>`，Ember 内部 `mediaType=movie|tv` 会在 MoviePilot client 适配为 `mtype=电影|电视剧`，电视剧传 `season=N`，用于订阅手动补偿
- `SearchTitleCandidates(keyword)` — `GET /api/v1/search/title`，通用标题搜索入口；缺集搜索包装会调用它
- `SearchGapCandidates(seriesName, season, episode)` — `GET /api/v1/search/title`，优先搜索 `SxxExx` 单集，空结果时回退 `Sxx` 整季包；候选按做种数、体积排序
- `DispatchDownloadCandidate(candidatePayload, tmdbId?, season?)` — `POST /api/v1/download/add`，将选中的资源快照放入 `torrent_in`，有 TMDB ID 时同时传 `tmdbid`，TV 手动下发传 `season`；解析响应顶层 `success` 字段：`success=false` 时返回业务错误（MoviePilot v2 在业务失败时 HTTP 仍返回 200，仅靠 `success` 区分）
- `DispatchGapCandidate(candidatePayload, tmdbId)` — 缺集业务包装，内部调用 `DispatchDownloadCandidate`

### 5.13 EmailService (`services/email/service.go`, `services/email/verification.go`, `services/email/sender.go`)

邮箱验证码发送、校验和清理服务，基于 SMTP。

- `SendVerificationCode(email, ip, codeType)` — 先对 email 做 `strings.ToLower(strings.TrimSpace(...))` 规范化 → `codeType=register` 时调用 `ConfigService.IsRegistrationEmailAllowed` 做域名白名单门控（命中拒绝直接返回 `ErrEmailDomainNotAllowed`，handler 映射 400；不消耗限流配额、不调用 SMTP；reset / change_email 不走该门控以保留反账号枚举语义）→ 生成 6 位随机验证码 → 按类型频率限制（每邮箱/每 IP 每日上限）→ SMTP 发送
- `SendEmailChangeCode(currentEmail, newEmail, ip)` — 账号中心邮箱变更专用，`codeType` 固定为 `change_email`，验证码发往新邮箱；业务前置校验"新邮箱与当前邮箱相同"返回 `ErrEmailUnchanged`、命中注册邮箱域名白名单门控返回 `ErrEmailDomainNotAllowed`（与 `register` 路径共用 `ConfigService.IsRegistrationEmailAllowed` 同一份语义；只校验 `newEmail`，不看 `currentEmail`，避免老用户被锁）、"新邮箱被其他用户占用"返回 `ErrEmailAlreadyBound`，三者均不消耗限流配额；其余流程复用 advisory lock + 24h 双维度限流骨架，与 `register` / `reset` 共用同一份限流入口但配额按 `(email, type)` / `(ip, type)` 隔离
- `IsRegistrationEmailAllowed(email)` — `ConfigService.IsRegistrationEmailAllowed` 的 thin delegate，让 `UserService.UpdateEmail` 等上层不直接依赖 `ConfigService`，把"邮箱业务策略"在 EmailService 层统一收口
- `SendEmailChangeNotification(oldEmail, newEmail)` — 邮箱变更成功后给旧邮箱发送通知邮件；不写 `email_verifications` 表、不消耗限流配额；SMTP 未配置直接返回 `ErrEmailNotConfigured`，其余失败仅记日志
- `VerifyCode(email, code, codeType)` — **"校验即消费"契约**：先按同一 email 规范化规则查询；在事务中 `Clauses(clause.Locking{Strength: "UPDATE"})` 锁行 → 校验有效期与 code 匹配 → 立即 DELETE 该行；同一码不可重放用于注册或重置，并发拿到同一码的第二个请求统一返回 `ErrEmailCodeInvalid`
- `CheckCode(email, code, codeType)` — 行锁内校验但不消费；输错在独立事务内累计 `failed_attempts`，满 5 次该验证码作废（记录保留以占用每日配额），计数写入失败按无效处理。注册、重置密码、换邮箱均在业务事务**之前**调用，业务事务内再由 `ConsumeCodeTx` 复核并消费
- `CleanupExpired()` — 删除已过期且创建超过 24 小时的验证码（cron 调用）；24 小时内的记录保留，供发送限额计数
- `IsEnabled()` — 通过 `ConfigService` 解析 `email_verification`，并叠加 SMTP 完整性判断
- `TestConnection()` — 基于当前 SMTP 配置做连通性探活

**频率限制**：
- 每邮箱每日：`EMAIL_CODE_DAILY_LIMIT`（默认 5，按规范化后的 email + `codeType` 隔离计数）
- 每 IP 每日：`EMAIL_CODE_IP_DAILY_LIMIT`（默认 15，**按 `codeType` 隔离计数**：`register` / `reset` / `change_email` 三类配额互不串号）
- 验证码有效期：`EMAIL_CODE_EXPIRY_MINUTES`（默认 10 分钟）

**忘记密码反枚举**：`SendResetCode` handler 除请求格式错误（400）和 SMTP 未配置（503）外，所有内部错误（未注册邮箱 / 限流 / 发送失败 / 其他）一律折叠为 200 + 与已注册一致的统一文案；service 层在 reset 路径上无论邮箱是否注册都先消耗 IP / email 限流配额（未注册邮箱仍写入限流计数行但不发送邮件），攻击者无法借响应状态、文案或限流差异（200 vs 429）枚举站内邮箱。内部记录 emailHash 前 8 位 + clientIP + 错误细节用于排障。

**账号中心邮箱变更状态码映射**：
- `POST /api/v1/email/send-code` / `POST /api/v1/user/email/send-code`
  - 200：`{"message":"验证码已发送至新邮箱"}`
  - 400：请求体格式错误、`ErrEmailUnchanged`（新邮箱与当前邮箱相同）、`ErrEmailDomainNotAllowed`（新邮箱不在注册邮箱域名白名单内）、`ErrEmailAlreadyBound`（新邮箱被他人占用）、`ErrEmailAlreadyRegistered`
  - 429：`ErrEmailCodeRateLimit` / `ErrEmailCodeIPRateLimit`
  - 503：`ErrEmailNotConfigured`（SMTP 未配置）
  - 500：其余内部错误统一走 `httpx.InternalError`
- `PUT /api/v1/email` / `PUT /api/v1/user/email`
  - 200：返回更新后的 `User` 对象，handler 紧接着 `go func()` 调 `SendEmailChangeNotification` 通知旧邮箱（带 `recover`，仅当 `oldEmail != ""` 时触发）
  - 400：请求体格式错误（缺 `newEmail` / `code` 不是 6 位）、`ErrEmailUnchanged`、`ErrEmailCodeInvalid`、`ErrEmailAlreadyExists`、`config.ErrRegistrationEmailDomainNotAllowed`、`config.ErrRegistrationEmailInvalid`
  - 404：`ErrUserNotFound`
  - 500：其余内部错误统一走 `httpx.InternalError`

### 5.14 BotNotifier (`integrations/notifier/notifier.go`)

火忘式 HTTP 推送通知服务，将事件推送给 Telegram Bot。

- 进程内通过 `GetSharedBotNotifier()` 复用单例，避免每次通知都重建客户端与配置解析
- `BOT_NOTIFY_URL` 读取带 30 秒刷新节流；`Reload()` 可强制刷新配置缓存
- 发送日志统一包含 `endpoint / event / payloadSize / requestId / latency`；`requestId`（`bot-notify-N`）区分同一进程内的逐次发送，行末的 `traceId` 用于串联 API → Bot 通知链路
- 所有通知方法的首参是 `ctx`，只用于携带 traceId：请求头 `X-Request-Id` 发送上下文中的 traceId，上下文没有时生成一个；通知请求不随 `ctx` 取消
- 排行通知使用独立的结果解析：日志关联 `batchId / period`，只有 Bot 显式返回 `ok: true, sent: true` 才记录已发送；Bot 未配置或无接收目标明确跳过。HTTP / 网络错误、超时和无效 / 旧响应记录结果未确认，不输出异常原文、URL 或响应体，也不重试或写入投递表；其余通知行为保持不变

**通知类型**：
| 方法 | Bot 端点 | 触发时机 |
|------|----------|----------|
| `NotifyNewSubscriptionWithDeliveries` | `POST /notify/subscription` | 用户创建求片订阅；Bot 返回管理员消息投递引用供 API 落库 |
| `SyncSubscriptionAdminMessages` | `POST /notify/subscription-admin-sync` | 订阅审批成功后批量同步管理员审批消息状态 |
| `NotifySubscriptionApproved` / `NotifySubscriptionRejected` / `NotifySubscriptionIngested` | `POST /notify/subscription-result` | 用户订阅审核结果 / 入库结果 |
| `NotifyResourceSubmission` | `POST /notify/resource-submission` | 确认投稿入库或驳回后私聊通知投稿人 |
| `NotifyHiddenLibraryExpiry` | `POST /notify/hidden-library-expiry` | 授权进入临期窗口后私聊提醒持有人 |
| `NotifyNewRegistration` | `POST /notify/registration` | 新用户注册 |
| `NotifyUserDisabled` | `POST /notify/user-disabled` | 观看保号失效或权益到期导致 Emby 状态从启用变为禁用 |
| `NotifyPaymentSuccess` | `POST /notify/payment` | Stripe 支付履约成功 |
| `NotifyRanking` | `POST /notify/ranking` | 排行榜整期提交后异步发送；核对本次发送 / 跳过反馈并记录日志 |
| `NotifyGroupJoinRequest` | `POST /internal/group-verify/join-request` | 单次批准或拒绝申请。Bot 在调用 Telegram 前向 API 回查当前批次和处置权，结果不明交人工核对 |
| `NotifyGroupVerifyPass` / `NotifyGroupVerifyExpire` | `POST /internal/group-verify/pass` / `expire` | 入群人机验证通过解除禁言或超时踢出/封禁 |
| `NotifyEmbyCompensationExhausted` | `POST /notify/emby-compensation-alert` | Emby 补偿任务（当前仅注册 / 后台建号残留账号清理）越过重试上限的那一次通知管理员；此后仍每日重试但不再通知 |
| `NotifyGroupUnban` / `NotifyKeywordRulesRefresh` | `POST /internal/group-bans/unban` / `keyword-rules/refresh` | 后台解封群成员或触发 Bot 刷新关键词回复缓存 |

**认证方式**：`X-Internal-Secret` 头（值 = `INTERNAL_API_SECRET`）

**通知载荷脱敏（PaymentSuccessNotification）**：admin 通知不再包含 `Email` / `StripeSessionID` / `StripePaymentIntentID`，避免长期落 Telegram 服务器。运维侧追溯单笔支付走后台审计页，通过 `paymentId` / `userId` 查询。

### 5.15 PlaybackRankingService (`services/playback/ranking.go`)

从 Emby PlaybackActivity 数据库生成播放排行。

- `GenerateRanking(period)` — 读取媒体库范围 → 有效范围先无数据校验 PlaybackActivity 六个必需字段，再完整聚合电影 / Episode 并筛选 → 在同一事务写入 `playback_ranking_batches` 与全部 `playback_rankings` 明细 → 只有新批次触发既有 Bot 通知。非空选库全部失效时直接生成空榜，不查询全库播放记录；空榜同样保存并参与去重
- 手动生成的 `start/end` 接收含首尾的日期，按 `CRON_TIMEZONE` 转为 `[开始日零点,结束日次日零点)`；与自动榜单共用半开查询，包含结束日最后一秒及小数秒，旧快照不追溯改写
- `GetLatestRanking(period)` — 按 `periodEnd / snapshotAt / createdAt` 获取最近已生成批次，再读取该批次明细；只排除周期开始或生成时间在未来的记录，不等待当前自然日 / 周结束。空批次可覆盖上一期非空榜
- `GetHistoryRanking(period, rangeStart, rangeEnd)` — 批次 `periodEnd <= rangeEnd` 包含完整周期上界并兼容周期内截点；旧空 `batchId` 已由 migration 确定性补齐，读取统一按批次进行。播放明细仍采用 `[start, end)`
- `NotifyRanking` 推送 payload 包含关联日志的 `batchId`、整期 `totalDuration` 与业务时区 RFC3339 `snapshotAt`；Web / Bot 展示所属日期和实际生成时间。`periodEnd` 的日期展示将零点排他上界换算成最后一个覆盖日期，`cutoffAt` 保留为生成时分的兼容字段，不代表精确冻结时刻
- `PreviewRanking(period)` — 即时预览当前周期排行（不持久化、不推送）
- `GetRankingLibraryAllowlist()` / `UpdateRankingLibraryAllowlist()` — 管理员读取或保存排行榜参与统计的媒体库 allowlist；读取只报告失效 ID，不清空配置。保存先校验全部 ID，再规范化显式全选；只有用户主动保存空选择 / 全选才使用全部媒体库语义
- 媒体库选择器通过管理员 `Views?IncludeExternalContent=false` 读取候选；前端区分读取失败与成功空列表，两者均可重新读取。读取失败或加载期间禁止保存和恢复全库，避免将未确认的空列表误提交为全库统计

**支持周期**：`daily`（日榜）、`weekly`（周榜）

**实现约束**：

- 正式榜单按 `batchId` 组织；批次保存周期、生成时间与总时长，同一期电影榜和剧集榜共享批次。`20260929_01_playback_ranking_batches.sql` 回填历史关系并更换唯一约束，历史总时长未知保留 NULL，不还原缺失明细或触发历史通知
- 最新榜不再按 `category` 分开读取，统一返回整期榜单
- 电影 / Episode 分别按稳定 `ItemId` 聚合，`MAX(ItemName)` 只选确定的展示名称，不代表最新名称；同 ID 改名不拆分，同名不同 ID 不合并
- 电影和单集都先读取当前周期的完整聚合，按媒体库筛选、按 Series 汇总后，再应用 60 秒上榜门槛与 Top 10。总播放时长只包含本次可统计的电影 / 剧集正净时长，不受上榜门槛或 Top 10 限制；旧快照不重算
- 聚合响应按 `colums` 的别名解析，缺列、短行或数值解析失败返回错误；缺失 ID / 名称、非正净时长以及成功回查后缺少条目 / Series 信息的记录跳过并按数量与有限样本记录日志。上游请求失败，包括部分批次失败，终止本次生成，不写快照或通知；不新增“不完整”标签
- 电影榜直接依赖 PlaybackActivity 的 `ItemId`
- 当前 PlaybackActivity 不返回 `SeriesId` / `SeriesName`，剧集榜需额外回查 Emby 媒体详情后按 `SeriesId` 归并
- 排行榜媒体库范围使用全站统一 allowlist，而不是按用户可见媒体库拆分
- allowlist 为空时默认统计全部媒体库中的电影 / 剧集；非空时把管理员 View ID 和完整的电影 `ItemId` / 剧集 `SeriesId` 候选交给 `/Users/{adminUserId}/Items` 做范围查询。部分失效只统计有效库，全部失效仍保存并推送“暂无播放数据”的空榜；不自动改写配置或放开全库，接口组合筛选语义仍保留实机验证边界
- 媒体库归属按稳定 View ID 顺序查询尚未匹配的候选，命中任一已选库后停止该条目的后续回查；成功归属沿用按管理员、媒体类型和完整选库集合隔离的缓存，缺失结果不缓存。仍按最多 100 个 ID 分批，未匹配候选的请求失败终止生成。电影 / Episode 两次聚合暂不合并，本地 SQL 成本对比未显示稳定收益，见 [Playback Reporting 合同](./reference/playback-reporting-api-contract.md)
- 每天 20:00 是执行计划，查询当天范围内执行时已有数据，不要求精确 20:00 快照。生成成功表示快照已保存；日榜和周榜异步通知收到 Bot HTTP 5xx（504 除外）后间隔 10 秒重试，最多共 3 次。请求超时或结果无法解析时不重试。每次尝试记录日志，不回滚快照、不持久化重试任务。历史榜继续在页面查询，投递管理与补发已从计划范围移除
- 排行榜页面空状态仅显示“暂无播放数据”，不在未读取调度配置时承诺固定生成时间；实际计划由设置中心管理

### 5.16 PaymentService (`services/payment/service.go`)

Stripe 一次性支付流程管理。

- `GetPlanGroups()` / `CreatePlanGroup()` / `UpdatePlanGroup()` / `DeletePlanGroup()` — 后台套餐分组管理；默认分组全局唯一；分组除名称/排序外还承载 `subscriptionAutoApproveDailyLimit` 这类审核权益配置。分组存在性及引用检查覆盖套餐权益、订单快照、用户权益和兑换码；默认分组变更不失效订单。权益等级通过完整映射保存，只校验等级完整且互不重复，配置不齐时拒绝新购；等级仅决定生效优先级，不要求高等级媒体库包含低等级，媒体库始终只跟随当前生效组
- `CreateCheckoutSession(userID, planID)` — **批次 2 改造为占位幂等模式**：先在事务里 `INSERT payments (status='pending', stripeSessionId='') ON CONFLICT (uq_payments_pending_user_plan) DO NOTHING`，命中冲突回查现有 pending 复用；事务外调 Stripe 时携带 `Idempotency-Key=checkout:<paymentId>`，并发的两个请求拿到同一 paymentId → Stripe 返回同一 Session；最后 `UPDATE payments SET stripeSessionId, checkoutUrl WHERE id=?` 回填
- 套餐列表与创建/编辑响应关联唯一分组的当前名称 `planGroupName`；商品不再接收或返回 `benefits`，历史订单快照保持不变。后台权益保存后同步刷新列表与打开弹窗的当前分组；用户不再匹配筛选时关闭旧弹窗。
- 同一订单重试收费的金额、币种及天数始终来自 `Payment.Amount/Currency/Days`，与 `Payment.benefits` 一起形成不可变交付快照；改价或修改套餐权益仅影响新订单。名称/描述、跳转 URL 和支付方式未持久化为请求快照，它们变更后仍可能造成 Stripe 幂等参数不一致拒绝，不自动改写已有订单或生成替代身份。
- `GetPlansForUser(userID)` — 向所有登录用户返回同一启用套餐目录，附 `purchasable/purchaseReason`；不按当前分组筛选，永久高等级覆盖的无增益购买会被拒绝
- `HandleWebhook(payload, signature)` — 签名验证后按 `event.id` 在 `stripe_webhook_events` 做去重 + 失败重试状态机：
  - 首次 `INSERT ON CONFLICT DO NOTHING` 成功 → 进入业务分发
  - 命中冲突时回查 status：`processed / skipped` → 真正幂等 200 不再分发；`received / failed` → 视为上次未完成（崩溃中断 / 业务返回 5xx），允许 Stripe 自动重试驱动履约，同时把 `receivedAt` 刷新为本次重投时间
  - 分发完成后 UPDATE 写终态；`checkout.session.expired` → `MarkPaymentExpired(sessionID)` 把本地 pending 收口为 expired
- `fulfillPayment(sessionID, paymentIntentID, eventCreated, metadata)` — 先非锁定定位订单归属，再按 `user → payment` 顺序加行锁并复验订单，保持与后台改分组的锁顺序一致；套餐按已提交快照读取，不在持有 payment 锁时再等待 plan 锁。`completed`、`paid_review`、`resolved` 都阻止重复发放，本地 failed/expired 与通用 updatedAt 不会吞掉真实付款成功。事务内按订单权益快照发放各组授权、写幂等审计并更新生效组，并写入 `emby_policy_sync_tasks(status=pending, reason=payment_fulfillment)`；commit 后异步调用 `ProcessPendingUserPolicySync` 立即消费，进程中断时由 Policy worker 接手，外部失败不回滚付款权益
- 付款时已无增益、历史订单缺权益快照或目标组等级不可用时，保存 `paidAt` 并进入 `paid_review`，不冒充正常履约。管理员可记录线下已退款或原子发放补偿，完成后为 `resolved`；不自动退款，重复回调/人工提交不重复发放
- `markPaymentFailed(sessionID, eventCreated)` — 同样接受 `eventCreated`，做乱序保护
- `MarkPaymentExpired(sessionID)` — `UPDATE payments SET status='expired' WHERE stripeSessionId=? AND status='pending'`，`RowsAffected=0` 视为已收口（noop）
- 邀请码模板用户 Policy 复制链路已废弃；注册权益只来自 `registrationPlanGroup` 对应的分组媒体库模板和 Emby 权益模板

### 5.16.1 分组权益服务（`services/entitlement`）

- `user_entitlements` 按用户/分组保存独立的 `duration/permanent` 授权；同组续期在尚有效期限上追加，已到期从履约时起算，使用 `CRON_TIMEZONE` 的自然日计算。
- 跨组不相加、不暂停；新商品只发放一组，历史组合订单仍按完整快照分别发放，永久授权不会被限时购买覆盖。仅最高等级有效组提供完整媒体库、求片及 115 模式/并发/配额，不合并配置或清零用量。
- `entitlement_events` 记录来源幂等键和前后权益。支付、兑换、注册及管理员调整在各自事务中共享用户行锁、发放和投影逻辑；兑换只续目标组，永久已拥有时不消耗次数。
- 开放注册试用为 0 不创建权益；邀请码注册只发码指定组的期限；管理员可对指定组延长、设到期日/永久或撤销。
- 存量用户按当前授权回填，不重放支付。空期限按既有永久语义映射，分组不自动猜等级；已持有权益和历史记录保留，旧码统一失效，新码不受迁移重跑影响。
- 具体升级步骤见 [权益改版升级说明](runbooks/entitlements-upgrade.md)。

### 5.16.2 默认媒体库顺序（`services/policy/default_view_order.go`）

- 全局默认顺序存于 `settings` 表键 `emby_default_view_order`（媒体库 `Guid` 的 JSON 数组），不注册进设置中心；缺失或空数组视为未配置，无表结构变更。
- 管理端读取时列出 Emby 当前全部媒体库：已保存顺序在前，未列入的库按现有媒体库接口的名称排序追加，已删除的库自动丢弃；保存要求提交当前全部库的完整排列，否则 `400`。
- 新用户：后台创建在 `syncEmbyPolicy` 之后、自助注册在 `persistRegisteredUser` 之后，以 `async.SafeGoCtx` 异步写入；可见库按数据库 `resolveEnabledLibraryIDs` 计算，顺序为默认顺序中的可见库再追加其余可见库，只替换 `OrderedViews` 后整体回写。未配置跳过，失败只记日志，不影响创建结果。
- 批量应用：目标为 `role=user` 且已绑定 `emby_id` 的用户（含禁用与过期），快照默认顺序与用户后串行写入，不并发访问 Emby；状态只保存在进程内存（`completed` 为已处理数，含失败），重启后丢失，进程内互斥只在单个 API 实例内有效。重试只处理上次失败用户并使用当前默认顺序。
- Bot 通过 Internal API 按 `telegramId` 复用 `ViewOrderService` 读写用户自己的顺序。

### 5.17 错误定义（按业务拆分）

统一的业务错误定义已按领域拆分，例如：

- `services/redemption/errors.go`
- `services/email/errors.go`
- `services/payment/errors.go`
- `services/subscription/errors.go`
- `services/telegram/errors.go`
- `services/device/errors.go`
- `services/tvcalendar/errors.go`
- `services/playback/errors.go`
- `services/media_quality_errors.go`

handler 继续通过 `errors.Is()` 做错误映射。

### 5.18 TelegramService (`services/telegram/service.go`)

Telegram 账号绑定与 Bot 自助能力服务。

- `GenerateBindCode(userID)` — 生成 6 位绑定验证码（5 分钟有效）；改用 `Clauses(clause.OnConflict{Columns: userId, DoUpdates: code/expiresAt/createdAt}).Create` **原地刷新**，与 `telegram_bind_codes(userId)` 上的唯一索引（`uq_telegram_bind_codes_user`，由 `20260426_01` migration 引入）配合实现真正的原子互斥，不再依赖事务里的 DELETE+INSERT
- `VerifyBind(telegramID, code)` — 校验验证码并绑定 Telegram ID（事务 + 行锁）；命中同 code 多条记录时记 ERROR 日志（`code / count`）+ 改返回 `ErrTelegramBindCodeInvalid`，**反 DoS**：避免攻击者借"绑定码碰撞"造成全量用户绑不上
- `Unbind(userID)` — 解绑 Telegram ID
- `GetAccountInfo(telegramID)` — 查询绑定用户账号状态
- `RedeemByTelegram(telegramID, code)` — 复用 `RedemptionService` 完成续期兑换
- `ResetPassword(telegramID, newPassword)` — 通过 Telegram 身份重置 Ember/Emby 密码
- `/libraries` — Bot 私聊媒体库偏好入口；通过 Internal API 查询、切换单个媒体库或恢复分组默认，最终仍由 API 统一重算 Emby Policy
- `/search` — Bot 私聊 TMDB 搜索入口；Bot 通过 `InternalAuth` 保护的内部 TMDB 代理访问搜索与剧集季列表，不重新开放匿名 TMDB 代理
- `SubscribeByTelegram(req)` — Bot 求片订阅入口；电影直接确认，电视剧先选季再提交，并透传 `season`；为保持既有体验，Bot 提交默认视为已确认库内已存在提示，不走 Web 二次确认弹窗
- `CleanupExpiredBindCodes()` — 删除过期绑定码（cron 调用）

**反账号枚举（handler 层）**：`VerifyBind` 命中绑定码无效、Telegram 已绑定或 Ember 用户已绑定时统一返回 400 + 中性绑定失败文案；`GetAccountInfo` / `RedeemByTelegram` / `ResetPassword` / `SubscribeByTelegram` 命中 `ErrTelegramNotBound` 时统一返回 400 + `请求参数错误`，不再透传 sentinel 字面值；攻击者无法借 `/bind`、`/redeem`、`/resetpw` 等命令枚举 Telegram↔Ember 的绑定关系。具体非枚举业务错误（兑换码无效、密码长度不够等）继续按各自 sentinel 返回。

**订阅管理员消息同步**：订阅审批通知接收人先读取设置项 `telegram_approval_admin_ids`，语义是显式 Telegram 审批人员 user_id 列表；为空时回退 `TELEGRAM_ADMIN_CHAT_ID`，再合并有效且已绑定的运营人员并去重，不从 Telegram 群管理员或 Ember 后台 `role=admin` 推导。Bot 对每个审批人员私聊发送待审批消息，返回 `adminTelegramId/chatId/messageId/hasPhoto/deliveryStatus`，API 写入 `subscription_admin_notifications`。Web 后台或 Telegram 任一端审批成功后，API 调 `POST /notify/subscription-admin-sync`，Bot 逐条编辑消息为最终结果并移除按钮；编辑失败只写回 `edit_failed/deleted`，不回滚订阅审批状态。

**审批拒绝上下文持久化**：Bot 使用 `reject-request/peek` 非破坏读取同一 `chatId + adminUserId` 最近点击对应的未过期记录，再以固定 `pendingRequestId` 调用 `reject-request/complete`。API 在事务中锁上下文和订阅，只对 PENDING 转 REJECTED 的成功提交触发通知；重复提交返回订阅权威状态与原拒绝原因。上下文保留到原五分钟窗口结束再由既有任务清理，已完成的新记录不向旧记录回退；处理其他订阅需重新点击拒绝。旧 `pop` 仅用于 API 先升级、Bot 后升级的过渡，所有旧 Bot 退出且无需回滚后删除。搜索交互 `message_id` 仍保留为 10 分钟 TTL 的私聊会话态边界，只用于校验用户是否在操作最新一条搜索消息。

**Bot HTML 预算**：通知在字段层裁剪后转义，最终按实体解析后的文本长度限制并闭合完整标签；审批结果优先保留终态。搜索海报和文本降级分别使用 caption/text 预算，附加无海报提示后仍在发送边界检查，避免超长或破损 HTML 使两条发送路径同时失败。

### 5.19 TVCalendarService (`services/tvcalendar/service.go`)

追剧日历聚合服务，主链路改为“Emby 全库发现 + 周历同步 + Webhook 点亮 + 读时纠偏”，TMDB 仍使用三层缓存（内存 + PostgreSQL + TMDB）。

- `DiscoverContinuingSeries(ctx)` — 从 Emby 自动发现所有 `Continuing` 且带 `Tmdb` Provider ID 的剧集
- `SyncWeeklyCalendar(ctx, weekOffset, tmdbId, force)` — 按指定周偏移同步周历缓存；默认同步当前周与下周，并优先同步最近 30 天活跃剧，单剧源 TMDB/Emby 异常会记录日志并跳过，不再中断整批同步
- `GetGlobalWeeklyCalendar(ctx, weekOffset, status)` — 查询全局周历视图（只读当前缓存/数据库，不触发即时同步）
- `GetFollowingWeeklyCalendar(ctx, userID, weekOffset, status)` — 查询当前用户的关注周历视图（只读当前缓存/数据库，不触发即时同步）
- `FetchCalendar(userID, startDate, endDate, status)` — 兼容旧平铺接口，底层仍复用新的全局缓存数据
- `Subscribe(userID, tmdbId, showName, posterUrl)` — 创建或更新用户关注
- `GetSubscriptions(userID)` — 获取用户关注列表
- `Unsubscribe(userID, tmdbId)` — 取消关注
- `SyncCalendar(weekOffsets, tmdbId, force)` — 管理员手动同步（单剧 / 全部 / 指定周）；默认优先同步最近 30 天活跃剧，`force=true` 时回退全量
- `MarkEpisodeReadyByWebhook(...)` — Emby Webhook 将剧集状态点亮为 `ready`
- 周历查询阶段会按 `CRON_TIMEZONE` 实时归一非 `ready` 状态，避免 `upcoming/today/missing` 因 UTC 边界或缓存未刷新而长期滞后
- 当前周可见范围内，读链路会按 `seriesId` 对非 `ready` 条目做轻量物理校验；若 Emby 已存在对应季集，会即时纠正为 `ready` 并回写数据库
- 同步和 Webhook 都会刷新 `lastEpisodeIngestedAt`，保证仍在更新的剧源不会被增量同步窗口错误跳过
- Webhook 只信任显式 `SeriesId` 字段，`ParentId` 不参与 `seriesId` 持久化，避免季节点误写污染追剧源

### 5.20 PlaybackHistoryService (`services/playback/history.go`)

管理员播放历史查询服务，复用 Emby Playback Reporting 插件能力，支持分页和条件筛选。

- `GetPlaybackHistory(req)` — 支持 `username` / `keyword` / `startDate` / `endDate` / `page` / `pageSize`，兼容旧 `userId`
- 对 `keyword` 做白名单校验并转义，避免 SQL 注入
- 统一输出播放时长格式（`Xm` / `Xh Ym`）
- 插件不可用时返回统一错误：`Playback Reporting 查询失败`
- 与旧兼容逻辑相比，当前不再按列位置猜字段，也不再把查询退化成“全量拉回后本地分页”；当 Playback Reporting 返回缺列或不受支持 schema 时，接口显式返回兼容错误

### 5.21 UserPlaybackProfileService (`services/playback/profile.go`)

管理员/用户播放画像聚合服务，基于单个用户的 `PlaybackActivity` 记录输出摘要、分布和勋章结果。

- `GetUserProfile(ctx, userID, query)` — 支持 `range=today|7d|30d|90d|all`，也支持 `startDate/endDate` 自定义日期时间范围
- 先读取本地 `users` 表映射 `embyId`，未绑定时回退使用本地 `userId`
- 输出指标：`totalPlayCount` / `totalPlayDuration` / `activeDays` / `averagePlayDuration` / `lastPlayedAt`
- 输出分布：`hourlyDistribution` / `deviceDistribution` / `clientDistribution`
- 输出最近记录预览：`recentRecords`（最多 10 条）
- 画像标签包含行为标签和高阈值勋章，例如：`evening_viewer` / `steady_viewer` / `night_owl` / `weekend_warrior` / `hardcore_viewer`
- 自定义日期时间范围最大跨度限制为 `92` 天
- 关键日志包含 `userID` / `embyUserID` / `range` / 结果统计 / 耗时，便于排障

### 5.22 UserPlaybackProfileOverview (`services/playback/profile_list.go`)

管理员侧用户画像总览聚合能力，按用户维度汇总指定时间窗口内的播放活跃度，并输出分页列表。

- `GetUserProfilesOverview(ctx, query)` — 支持 `range`，也支持 `startDate/endDate` 自定义日期时间范围，并支持 `keyword` / `sortBy` / `sortOrder` / `page` / `pageSize`
- 聚合结果字段：`totalPlayDuration` / `totalPlayCount` / `activeDays` / `lastPlayedAt` / `peakHourLabel`
- 总览页标签只返回精简预览（默认前 2 个），避免列表噪音
- 默认按累计播放时长倒序，可切换按播放次数、活跃天数、最近播放排序
- 总览摘要包含：`userCount` / `totalPlayCount` / `totalPlayDuration`
- 自定义日期时间范围最大跨度限制为 `92` 天，和单用户画像保持一致
- 查询策略已收敛为“全量聚合 + 当前页明细补充”：先按 `UserId` 聚合出总览摘要并排序分页，再只为当前页用户补拉明细计算 `peakHourLabel` 与 badge 预览；不再先拉全量明细再分页

### 5.23 MediaQualityService (`services/media_quality.go`)

管理员媒体库质量盘点服务，按媒体库维度（支持 `libraryId=all`）聚合分辨率、编码、HDR 分布，并输出低画质汇总清单。

- `GetLibraryQuality(ctx, libraryID, force)` — 缓存命中优先（`force=false`），否则触发扫描
- `ScanLibraryQuality(ctx, libraryID)` — 拉取媒体库条目并生成质量报告
- `GetGroupLowQualityDetails(ctx, libraryID, groupID, force)` — 按汇总分组下钻低画质明细
- 缓存模型：`media_quality_caches`（PostgreSQL 持久化，按 `libraryId` 唯一）
- force 扫描使用 `inflightUntil` 做进程间互斥，残留 inflight 由 cron 清理；清理失败会记日志，避免静默残留
- `libraryId=all` 路径单库失败时保留已成功媒体库结果，并在报告中返回 `failedLibraries`
- 低画质清单按“影片/剧集”汇总，避免电视剧按单集展开造成噪音
- 低画质汇总项包含 `groupId`，前端使用 `groupId` 请求下钻接口
- 报告字段：`resolutionDistribution` / `codecDistribution` / `hdrDistribution` / `lowQualityItems` / `lowQualityTotal` / `page` / `pageSize` / `scanAt`

### 5.24 P115AccountService 与 Cookie HTTP 适配器 (`services/p115account/`, `integrations/p115/`)

#### 私家车队

- `services/p115seat` 按 Ember 用户管理共享、邀请和关系，独立于 115 凭证。普通用户与运营管理员的车主和乘客身份互斥。车主还须取得当前生效套餐分组的 `p115SeatHostEnabled` 授权，缺省使用默认分组。新旧分组默认关闭，仅超级管理员本人可以设置。开启、发码及兑换时锁定车主及其分组，乘客选路、签发前复核和暂停恢复通知按同一规则检查。分组撤权后保留原有成员和名额，暂停共享，车主仍可自用。乘客自身分组不需要车主权限。一次性邀请 24 小时有效，每车主滚动一小时最多发出 100 张，兑换事务复核核销状态、容量和角色。车队成员与共享版本取同一只读快照，退车核对完整车位 ID，关闭核对共享版本。解绑、换绑、账号停用、套餐到期都不自动解除车位。物理删除与结束关系同事务。
- [播放链路](reference/p115-playback-end-to-end-flow.md#私家车位)先按车队身份覆盖默认套餐来源。每个乘客独占一路，车主使用剩余路数。权益和账号异常时回退仍服从请求人的访问门禁。计额及转存任务记录发起者，文件写入实际选中的账号。
- 账号中心管理个人车队。后台 `/console/p115-seats` 对应[车位 API](reference/api-endpoint-catalog.md#4-管理路由与运营授权)。运营可查询和按权限强制单个乘客下车，不能处置本人所在车队或受保护目标。关闭整队仅供超级管理员本人操作。权限、动作与结果进入现有管理审计。
- `p115seatnotice` 在关系事务提交后登记去重并异步调用 Bot `POST /notify/p115-seat`。空车队关闭也单独通知车主。登记迟到的上车、暂停或恢复通知时复核当前状态。绑定用户收到私聊，投递失败不重试。车主和乘客查询时观测暂停与恢复，未观测到的短暂变化不补发。没有新增定时解散任务。

当前已落地 115 Cookie 模式的管理员全局账号与普通用户个人 playback 控制面、完整 Provider 合同适配、`directplay.Service` 的 personal/system 路由、Redis 播放租约/转存配额，以及播放网关的认证、Token 门控、PlaybackInfo 证明、视频 `115 302 → Emby` 决策和运行时装配。完整组件、时序、状态和数据边界见 [115 Cookie 直连播放端到端流程参考](./reference/p115-playback-end-to-end-flow.md)。2026-08-22 真实只读、保留式写入和 preexisting 复用检查均已通过；2026-08-31 macOS Infuse `8.5.2` 已确认既有共享账号链路的登录、普通资源、Emby fallback `206`、115 首次/复用 `302`、字幕和 Playing/Progress/Stopped `204`。个人 Cookie 默认 UA、Redis 准入/配额和个人账号路由目前只有 fake/单元证据，尚未执行真实服务或客户端验证：

- 管理 API：`/api/v1/admin/p115-accounts` 提供列表、详情、创建、Cookie 替换、source 路径更新、显式验证和启停；全部只允许管理员 JWT，Admin API Key 返回 `403`
- 用户 API：`/api/v1/user/p115-account` 提供当前会员本人的扫码或手动绑定与更新、显式验证、目录、并发、启停和 revoked 解绑；`/api/v1/user/p115-usage` 返回本人播放归因与转存用量，Redis 故障时计数为 `null`
- 管理 Web：`/console/p115-accounts` 提供安全摘要、创建、source 路径配置、Cookie 替换、显式验证和启停；客户端类型从 Cookie 自动展示，未知编码才开放人工兜底；Cookie 输入不会从查询结果回填，提交成功或关闭弹窗后立即从页面状态清空
- 用户 Web：`/console/p115` 只对普通用户开放，按绑定、验证、目录/并发配置、启用四步渐进披露；Cookie 不回显，配置值、套餐值、有效值及 Redis 用量分开显示
- [扫码和手动绑定](./reference/api-endpoint-catalog.md#115-账号绑定)共用 `PrepareBinding` 与 `CommitBinding`。服务端在原绑定外验证候选凭证，换号必须确认，写入时再次核对归属、角色、配置版本和旧身份。验证失败不改变原记录。
- Web 用户中心与管理后台复用 [P115QRBinding](../services/web/src/components/account/P115QRBinding.vue) 和 `api/p115Binding.ts`。Mini App 沿用相同页面。账号页从各自的 `qr/devices` 接口加载默认值和候选设备，后端会话校验与登录适配共用同一设备表。客户端只展示扫码图片及脱敏进度，换号及创建远端目录分别确认。
- 扫码会话在 Redis 加密保存两分钟，个人绑定按用户保留一个会话，管理绑定按登录会话隔离，读取及确认均核对发起 JWT。手动绑定或解绑成功后废弃该用户的扫码状态。目录保存按账号 ID 和配置版本拒绝过期操作。手动输入独立使用短时换号确认值，无需 Redis。设备及真实外部验证边界见[扫码合同](./reference/p115-qrcode-binding-contract.md)。
- 源账号换号保留 Emby 前缀，清空原根 ID 后待补配。同号刷新重新检查根 ID。播放账号按原路径重新解析，无法核实则清空目录 ID，保留路径和并发。个人摘要通过 `directoryVerified` 区分已核实目录和仅保留的路径。用户确认创建仅适用于播放目录的末级，创建后仍需另存配置。
- 验证通过后提交加密凭证、客户端类型及 Provider 身份，清除冷却和旧错误。新绑定默认请求启用，既有账号保留 `enable_requested`。绑定、显式验证成功或补齐配置后尝试恢复，主动停用优先。角色冲突或个人套餐不允许时保留已保存的停用账号。
- `Validate(ctx, accountID)`：调用固定的登录状态端点；成功进入 `active` 并按启用意愿检查配置，凭证失效进入 `expired + disabled`，网络或协议失败进入 `error`；回写按 Cookie 密文做乐观并发检查
- `SetEnabled(ctx, accountID, enabled)`：事务行锁内要求 `active + providerUserId + lastValidatedAt`；source 还必须具备完整位置，playback 必须具备目标目录；partial unique 保证 source 至多一个启用账号（playback 可同时启用多个）、任意两个非 revoked 账号不能是同一 Provider 用户
- `LoadCredentialForValidation(ctx, accountID)`：仅供显式账号验证读取待验证凭证
- `LoadActiveCredential(ctx, accountID)`：只允许读取 `enabled + active` 账号，防止播放链路误用未验证 Cookie
- `LoadActiveCredentialByRole(ctx, role)`：按数据库唯一角色加载运行期账号，source 返回 Emby 前缀/115 root，playback 返回目标目录，并携带解密后的窄 Credential；`active` 直接可用，未到期的 `cooling_down` 失败关闭，已到期冷却在事务行锁内把 `cooldown_until` 延长 1 分钟并只放行一个半开探测；历史 source 缺位置时同样失败关闭，Cookie 仍不进入 JSON
- `LoadEnabledSourceLocation(ctx)`：只读取唯一启用 source 的 `id/embyPathPrefix/sourceRootId`，不读取 Provider UID、不解密 Cookie，也不受 `active/error/cooling_down` 影响；手工停用或位置非法时失败关闭。DirectPlay 在读取 playback 凭证和调用 Provider 前完成路径映射，后续严格凭证加载仍会复核同一 source 位置
- `ResolvePlaybackRoute(ctx, userId, now)`：在同一 PostgreSQL 事务内读取管理员或普通用户的有效套餐、Emby Policy 模板和精确 personal/shared playback 非敏感元数据；两种角色均按套餐选择账号来源与转存配额：`personal` 取本人账号，`system` 只取本分组绑定的管理员 playback（`plan_groups.p115_playback_account_id`），未绑定或绑定账号停用 / revoked 时返回账号不可用并回退 Emby，不改走其他管理员账号；管理员不隐式改走管理员账号或绕过准入，个人账号管理仍限普通用户。Redis 准入成功后 `AcquirePlaybackRoute` 才按 account ID/owner/`config_version` 锁定并解密凭证
- PlaybackInfo 的 Debug 意图诊断只记录固定版本合同中的白名单字段状态，区分客户端请求、网关补查及证明复用；进程内脱敏 `itemRef` 关联同一登录/设备/条目的请求与视频，`sessionRef` 关联播放事件。诊断不记录原始请求体或会话、不改变透明代理与普通证明资格。独立的新增转存策略只在客户端 POST 明确 `IsPlayback=true` 且 Emby 成功响应匹配时，为选定媒体源记录固定 30 秒许可；复用现有 proof 缓存及其锁，能力不足的客户端响应意图单独有界保存，不增加 SQL。完整媒体身份匹配的独立内部 proof 可继承原 30 秒窗口内剩余许可，最多绑定一个补查会话，原会话或补查会话停止都撤销；不把客户端能力 false 改写为 true。许可绑定身份、条目、source、session 和 proof 代次；Gateway GET 与缓存命中不授予或续期，成功 Stopped 撤销且不依赖 Redis 租约存在。默认严格模式下无许可仍可复用已有目标/十分钟跨会话缓存；目标缺失则在内容锁内、配额和任务之前以 `playback_intent_required` 回退，HEAD 不新增转存。该许可控制开始新转存时的准入，不能回滚已开始的操作；默认严格模式下，其他播放器缺少明确起播字段时首次目标缺失走 Emby，客户端兼容证据不能由单元测试代替。
- 客户端原会话与补查会话的可信关联同时用于 115 租约身份：继承 proof 在创建租约时使用原客户端 PlaySessionId，内部会话仅校验媒体证明；事件仍原样转发 Emby，并按原会话更新已有租约。proof 缓存锁内另保存最多 4096 条、每个 mapping 最多 64 条成功准入后的会话关联；满载优先淘汰同 mapping 最旧关联并接纳新记录，初始 30 秒，仅成功命中已有租约的真实事件按 active 2 分钟/paused 5 分钟续期；新补查 proof 完整媒体身份匹配时可以只继承原会话，不续发转存许可。停止、缺失、过期及新客户端观察清除关联，晚到结果不得恢复；不新增 SQL，不重建已过期/停止的租约。Debug playback_lease_session_bound 关联两类脱敏 sessionRef。
- 内部 PlaybackInfo GET 与客户端响应观察共用 proof 缓存内有界的请求期令牌；缓存复查/登记和终态检查/整 item 替换均在同一锁内。客户端响应入口废弃同 item 的旧 proof/两类旧令牌，终态只有自身令牌有效才替换；内部发布只替换同 mapping/item/device 的快照并废弃同设备其他内部结果，不撤销读取 body 中的客户端观察；其他设备的并发补查结果可以独立发布。旧 GET 不能覆盖新许可或恢复已失效证明，旧客户端失败收尾也不能清除较新快照；过时内部响应丢弃，不借用新许可。实际观察退出后释放令牌，不新增 SQL、持久 tombstone 或第二套媒体缓存。
- 个人账号生命周期：先验证候选凭证再创建，后端派生 `appType` 并固定 Provider UA；验证后分别配置已有目录和 `1..100` 播放路数，启用时复验当前套餐。解绑保留 transfer 引用的 revoked tombstone，用户删除固定先撤销 Gateway Token、再 tombstone、再把该用户待支付订单置为过期并尽力失效对应 Stripe 会话、最后删除 Emby/本地用户；tombstone 事务成功后才以该事务锁定记录的旧 Provider UID 通知本进程限流器清理，失败/幂等未命中不清理，也不触碰 Redis 租约
- 内部 `config_version` 从 1 开始，Cookie 替换、显式验证、启停、目录/并发修改和解绑原子递增；健康回写和半开探测只更新 `updated_at`。路由及目录解析后的保存以配置版本防并发覆盖，健康回写同时检查配置版本和健康时间；账号摘要返回 `configVersion` 供确认目录创建
- `ReportRuntimeHealth(ctx, account, outcome)`：DirectPlay 回传 `succeeded/credential_rejected/probe_inconclusive/provider_rate_limited/provider_risk_control/provider_protocol` 六种固定结果；首次成功与冷却/错误恢复立即更新 `last_succeeded_at` 并清除冷却/错误，持续健康成功按 1 分钟采样，凭证失效进入 `expired + disabled`，普通不可用和未知业务拒绝不改变账号健康，已取得的到期冷却探测租约通过 `probe_inconclusive` 归还，仅更新冷却截止和版本时间，保留原错误、状态与成功时间，不重复告警。限流默认 15 秒冷却、风控默认 30 秒冷却且均不 `expired + disabled`，账号级 `provider_protocol` 回写进入 `error`，文件/请求级失败按 [Cookie 失败分类](./reference/p115-cookie-playback-contract.md#102-运行期失败分类) 隔离。回写同时匹配请求加载时的 Cookie 密文、`config_version` 和 `updated_at`，旧请求不能覆盖 Cookie 替换、显式验证、手工启停或更新后的运行期结果。回写成功且状态从其他状态进入 `expired` / `error` / `cooling_down` 时，`p115alert.Dispatcher`（Gateway 播放回写与 API 容量清理 cron 各自装配一份）异步经 Bot `/notify/p115-account-alert` 告警：`expired` 发账号所有者（系统账号发管理员，个人账号私聊已绑定 Telegram 的用户，未绑定不发），`error` 发管理员，`cooling_down` 发管理员并以 Redis `SET NX EX 86400` 按账号与原因码去重（Redis 不可用跳过）；状态不变不重复告警，告警失败不影响回写
- source 的真实路径解析及媒体身份校验成功后，后续因起播许可、播放账号、配额或存储失败退出仍独立报告源健康成功，结束半开探测；若后续源 preID/challenge 明确凭证失效或临时网络故障则不报成功；文件片段的业务/协议错误只影响该请求，不污染账号健康。写入推迟到源调用结束，仍使用凭证快照 CAS，不能覆盖较新故障、停用或 Cookie 替换。playback 恢复仍要求真实下载接口成功，缓存命中不算探测。
- 健康采样复用获取凭证时的快照：只有 active、无冷却/错误且 `last_succeeded_at = updated_at` 的近期成功才跳过 SQL；配置修改后的首次成功、失败及半开恢复仍立即尝试 CAS。跳过的观察不推进健康版本，不代表新状态已落库；不新增缓存、后台队列或工作协程
- `integrations/p115.CookieCredentialValidator`：固定请求 `GET https://my.115.com/?ct=guide&ac=status`，严格解析布尔 `state` 并从 Cookie `UID` 规范化 Provider 用户 ID；测试使用 fake HTTP server，不访问真实 115
- `integrations/p115.DetectCookieAppType`：只解析 Cookie `UID` 的第二段 `ssoent` 并映射固定客户端类型，不调用 115；`A1` 归一为 `web`，未知编码不猜测
- `integrations/p115.CookieProvider`：组合 `CookieCredentialValidator` 与 `CookieHTTPAdapter`，通过编译期断言完整实现 Provider-neutral 接口；生产账号控制面注入该对象的验证边界，后续 direct play Service 可复用同一具体 Provider
- `integrations/p115.CookieHTTPAdapter.GetUploadInfo`：固定请求上传信息端点，严格映射顶层 `user_id` / `userkey`，并要求响应用户与 Cookie UID 一致
- `InitRapidUpload` 的 UploadInfo 进程内缓存：按账号 ID、Cookie、AppType、UA 的 SHA-256 指纹隔离（不保留明文 Cookie），TTL `20m`、最多 256 条；并发未命中单飞合并，共享拉取保留首个调用方的 trace 上下文但不继承其取消，全部等待方离开才取消。鉴权拒绝、协议错误或秒传业务拒绝会失效缓存；只有请求尚未发出（载荷/请求构建失败）或 `ErrCredentialRejected` 时才用刷新后的 UploadInfo 重试一次，请求已发出后的响应读取/解密/映射等协议错误只失效缓存、不重发秒传写入
- `integrations/p115.CookieHTTPAdapter.ResolveFileByPath`：相对路径存在父目录时，以显式 `sourceRootId` 作为 `parent_id`、相对父目录作为 `path` 并固定 `is_create=0`，通过 `/files/get_path_id` 一次取得父目录 ID；文件直接位于 source root 时跳过该调用。随后只在最终目录完整分页 `/files`，按精确文件名和非目录类型唯一取得 Provider 权威 Size/SHA1/fileId/pickCode；不使用 Emby Size 过滤。路径 ID 缺失/零值/冲突、无效 cid 回退、分页漂移、最终文件同名歧义和目录超过 10,000 项全部失败关闭；中间目录选择信任 Provider 路径接口，当前只有 fake HTTP 证据，尚未执行目标账号真实只读验证
- `integrations/p115.CookieHTTPAdapter.ResolveDirectoryByPath`：接受一个可选前导 `/` 的 playback 目录路径，逐级只接受唯一目录并返回稳定 ID/规范化路径；根目录、最终文件、同名歧义和 cid 回退全部失败关闭
- DirectPlay 的源路径解析使用与 Adapter 目录 flight 对齐的 30 秒只读预算；preID/challenge 源片段读取由 Adapter 分别给源取链（含本地数据面排队）和 CDN Range 请求各 5 秒预算；Service 与 Adapter 都不再叠加竞争的 10 秒总定时器，避免抹掉具体失败阶段。Range 的 DNS、连接、TLS、响应头与完整有界 body 读取在自己的 5 秒内完成，不再消耗取链阶段剩余窗口；各阶段均受调用方更早 deadline 与整次加速 2 分钟总 deadline 约束。超预算以 `source_read_timeout` 回退，大目录和范围读取超时不回写账号故障，不使用这些只读预算中断秒传写入；客户端取消仍终止请求。这个预算不保证完整起播时间：目标查询、存储和 Emby 回退有各自耗时。
- Provider 的 Debug `provider_operation_completed` 覆盖源读取、下载 URL 与秒传 `rapid_upload`，上传信息 GET 与上传 POST 使用独立 trace；记录固定操作/原因、HTTP 状态、网络阶段和 DNS/连接/TLS/首字节耗时，不输出 URL、Header 或响应体。回退决策的 `fallbackPhase=response_headers` 和 `fallbackHeadersMs` 只表示 Emby 响应头与等待时间，不证明客户端收完或完成播放。
- source 目录读取使用 Adapter 内的在途请求合并：按账号/精确凭证/Provider UA/AppType/root/相对父目录摘要隔离，共享父目录解析与完整分页，各文件独立匹配；完成即移除，不引入 TTL 缓存。等待者独立取消，全部离开取消上游；共享读取总预算 30 秒，耗尽映射 `ErrSourceDirectoryTimeout` 并以 `source_read_timeout` 回退 Emby，不回写账号健康；单 HTTP 仍为 10 秒。账号/用户门控、Redis 配额和下载 URL 不共享。Debug `source_directory_resolved` 仅记录合并人数、条目数、耗时与结果；中间目录重名选择仍未证实，不能把最终文件唯一性表述为完整路径唯一性
- Cookie/Web 数据面（源列表、SHA1 查重、downurl、秒传、删除等）按 Provider UID 使用进程内 FIFO 发牌限流，默认 `2 rps / burst 4 / 最长等待 2s`，可通过 `P115_DATA_PLANE_RPS`、`P115_DATA_PLANE_BURST`、`P115_DATA_PLANE_MAX_WAIT` 覆盖。`RPS=0` 关闭等待；`Inf`/`NaN`/小于 `0.01`、大于 `100`、负数与负零 RPS、非正或大于 `1000` 的 `Burst`、以及非正或超过 `1m` 的 `MaxWait` 保留默认，超量覆盖写日志。令牌只在真正可用时发给队头。恰好到达 `MaxWait` 时，发牌和截止回调都按 FIFO 分配当时可用的令牌，主动取消先出队；超过 `MaxWait` 的本地排队使用独立错误 `ErrDataPlaneQueueLimited`（入队估计与入队后真实截止时间都约束），不回写账号健康，该请求仍可回退 Emby。只在真正发出 Cookie/Web HTTP 前取令牌，含 `DeleteFile`；CDN Range GET 不取令牌。Cookie API HTTP `429` 或明确失败响应的业务码 `590075` 映射限流，业务码 `911` 映射验证拦截。业务码依据社区实现，真实端点行为未证实。普通 HTTP 错误（含裸 `403`）和 CDN Range HTTP 拒绝不冷却账号。`<=0` 的冷却覆盖保留默认，CDN Range `403` 不走该映射。生产 Adapter 共用一个进程内 UID 限流器，配置在首次构造时读取；测试 Adapter 默认不挂限流器。无人排队且令牌自然回满的桶由计时器回收，覆盖其他进程执行解绑后的本地残留；删除钩子不提前重置未回满余额，不中断既有排队，旧桶的定时回调不能修改重绑后新桶。官方 Compose 把上述限流/冷却变量注入 `ember-api` 与 `ember-gateway`。登录态校验走独立 Validator，不是播放数据面热路径，不挂同一令牌桶。
- `integrations/p115.CookieHTTPAdapter.SearchBySHA1`：无 parent 时使用旧全局 `shasearch` 并兼容 Web 短字段/app2 长字段；有 parent 时改用目录作用域 `/files/search`，只接受目标目录内 SHA1、size、非目录全部匹配的唯一候选，避免全局单候选造成假未命中
- `integrations/p115.CookieHTTPAdapter.InitRapidUpload`：校验完整内容身份后获取账号上传信息，调用 `p115cipher.BuildUploadRequest` 生成 `k_ec` 与加密 body；响应 AES-CBC 只解密完整 blocks 并忽略不足 16 字节的短尾部，再把 `status=1/2/7` 映射为普通上传拒绝、复用和有界 Range challenge
- `integrations/p115.CookieHTTPAdapter.FindTargetFile`：`status=2` 后立即查询目标目录，只接受 SHA1、size、非目录和 parent 全部一致的唯一候选；未命中按 `150ms → 300ms → 500ms` 渐进退避轮询（之后封顶 `500ms`），10s 截止并执行最终查询，超时和多候选使用独立错误
- `integrations/p115.CookieHTTPAdapter.GetDownloadURL`：使用真实播放客户端 UA 请求 Chrome downurl，RSA 解密单文件响应，并严格映射 HTTPS 115 域名 allowlist、UTC 过期时间、并发限制和 `f` HeaderMode；`c=0` 表示无限并发且只描述 115 CDN 打开上限，不改 Ember Redis 路数配额。allowlist 使用完整域边界允许 `115.com`、`115cdn.net` 及两者的子域，域名证据与限制见 [Cookie 下载地址合同](./reference/p115-cookie-playback-contract.md#55-下载地址)。Gateway 最终 302 与直链缓存命中复用同一 allowlist 做纵深校验，URL 不通过 JSON 或错误回显。直链缓存安全窗为 `min(5m, 剩余寿命 10%)`，短寿命链接仍可缓存
- 下载 URL 策略拒绝使用类型化安全证据；DirectPlay 普通失败日志和 Gateway Info 最终决策在 `host_not_allowed` 时额外记录 `providerRejectedHost`，仅包含最长 253 字符的小写 ASCII hostname，拒绝 IP literal 和其他 URL 组成部分。短期源失败缓存保留该安全字段，命中后仍可诊断被拒主机；普通错误文本与 API 仍使用通用 sentinel。一次性检查器可额外读取固定 reason、scheme，所有出口都禁止 URL path、query、签名、端口值、userinfo 或 IP literal
- `integrations/p115.CookieHTTPAdapter.HashFileRange`：使用源账号配置 UA 获取签名 URL，按 HeaderMode 在 Provider 内发起最大 1 MiB 的 Range GET，只接受精确 `206/Content-Range/Content-Length` 并只返回大写 SHA1 与读取字节数。`download_url` 与 `source_range` 的 HTTP trace 分开，后者只描述 CDN 请求；Debug `source_range_completed` 用 `sourceDownloadMs/rangeReadMs/durationMs/sourceDownloadCacheHit` 描述两阶段与整次 Hash 读取，仍不记录 URL、Cookie 或源字节。同一源文件连续 Range 读取（preID 与 challenge）在进程内复用源签名下载链接：键为凭证指纹 + pickcode + UA，有效期取 URL 自带过期时间减 `30s` 安全余量并封顶 `5m`，最多 512 条；命中缓存遇 CDN `401/403/410` 或过期时失效并重签一次，仍失败按原路径回退
- `integrations/p115.CookieHTTPAdapter.DeleteFile`：只发送单个规范化 file ID，并按 Cookie Provider UID 使用进程内共享锁串行删除；真正发 HTTP 前走同一账号数据面 FIFO 限流。不同 UID 可并行，等待支持 context 取消
- `DeleteFile` 只由 API 进程的 `p115ops.CleanupService` 调用：账号所有者设置容量上限（≥200GB）后，每天 `CRON_TIMEZONE` 04:00 按最近访问从旧到新删除 Ember 转存的文件直到降回上限，24 小时内访问过的不删；删除前实时核对 file ID/SHA1/size 与目标目录（记录文件已不在时只标记 `cleaned_at`），Redis 不可用整轮跳过，非车队账号有播放即跳过。私家车队准备取链期间跳过该账号，其他时间按实际账号、目录和文件 ID 去重并复核整组访问时间；限流/风控结束整轮，凭证失效结束当前账号并回写失效，普通不可用仅结束当前账号，不回写健康。Stopped、会话 TTL 与 DirectPlay 播放路径仍不删除文件
- Cookie HTTP 公共边界：10 秒超时、禁止跟随重定向、响应体限额、网络/HTTP/业务/协议错误分层；downurl、通用 GET 和秒传响应体读取中断在调用方 context 有效时归入请求级不可用，秒传结果不明时不重发，已取消/到期则保留 context 错误；错误不包含 Cookie、URL、响应正文或上游原始文本
- DirectPlay 每次入口返回仅用于日志的 Timing 快照，成功/失败均附在 Gateway 单条最终决策日志：directPlayMs、prepare/sourceResolve/targetSearch/lockWait/preID/rapidUpload/challenge/targetVerify/transferCommit/downloadURL 的 Ms 与 Calls，以及未分类 otherMs；重复调用累计，未执行阶段省略。使用单调时钟，不改业务时区或控制流。源目录共享任务 Debug 另含 parentResolveMs/listMs/listPages；统计解释见端到端流程第 8.3 节，Gateway durationMs 不等于首帧耗时
- `integrations/p115/p115cipher`：基于固定提交黑盒输出独立实现上传 `k_ec`/AES-CBC/LZ4、完整签名表单和下载 RSA request/response 变换；上传响应兼容完整 AES blocks 后的 1 至 15 字节短尾部，以及 LZ4 剩余 1–2 字节/零长度头终止语义，没有完整 AES block 或正数截断 LZ4 block 时失败关闭；固定向量不含真实账号信息
- `integrations/p115.Provider`：账号验证、上传信息、源路径解析、SHA1 搜索、秒传初始化、目标复核、下载地址、受限 Range Hash 和串行删除的 Cookie 实现均已有 fake HTTP 合同；2026-08-22 本地真实检查已通过 source 只读链路，以及 playback `range_challenge → reused → 目标复核 → downurl → 128 KiB Range` 保留式写入链路
- `cmd/p115-contract-check`：只组合 Provider 的六个只读方法；凭证仅从当前进程环境读取，CI 或缺少确认值时拒绝运行，报告不包含可复用凭证、完整文件身份或签名 URL。失败码与 `p115-transfer-contract-check` 共用 `providerContractErrorCode`，覆盖 `provider_rate_limited` / `provider_risk_control` / `data_plane_queue_limited` / `source_directory_timeout`，429 不得写成 `unknown`
- `cmd/p115-transfer-contract-check`：单进程执行 playback 目录解析、双重查重、preID、零/一次 challenge、目标复核、playback 下载 URL/Range 和保留报告；不含 `DeleteFile`、不连接数据库，明确输出 `databaseLockValidated=false` 与 `cleanup.attempted=false`
- `security/secretbox`：复用 ConfigService 历史 AES-GCM 密文格式，已有 settings 密文保持兼容；115 Cookie 通过 `p115-cookie` purpose 派生独立密钥，禁止与 settings 密文跨用途替换
- `p115_accounts` 存储使用局部静默 GORM session，避免 PostgreSQL 失败行详情携带 Cookie 密文；错误日志只保留操作名、SQLSTATE 和约束名
- 数据库约束：`source` 至多一条启用记录，`playback` 可启用多条并由 `system` 套餐分组绑定选择；同一 Provider 用户不能同时成为两个启用角色；播放账号必须有目标目录

### 5.25 DirectPlayTransferService (`services/directplay/`)

当前完成的是播放网关之前的生产编排核心，不注册路由、不启动独立服务，也不解析 Emby 请求：

- `TransferProvider` 只包含源路径解析、目标查重、Range Hash、秒传初始化、目标复核和下载 URL；接口刻意不包含 `DeleteFile`，第一阶段无法自动删除保留文件
- `ResolveMediaPath` 加载唯一可运行的 source 和本次套餐路由选中的 playback 账号并核对 Provider UID 不同；未到期冷却直接返回账号不可用，由 Gateway fallback Emby，已到期冷却只允许一个数据库租约持有者探测。随后按 source 账号配置把 Emby `Path` 严格转换为 `rootId + relativePath`；Provider 唯一解析后返回的正数 Size/SHA1 才作为后续查重、锁、秒传和任务身份
- 首次目录作用域查重命中时跳过任务与锁，成功签发直链后用单条条件 UPDATE 按 1 分钟窗口刷新最近成功任务的 `lastAccessedAt`；按 `created_at DESC, id DESC` 选定任务后再判断窗口，旧请求不回退时间，外部预存或窗口内访问允许零行更新
- 未命中时以 `playbackAccountId + SHA1 + size` 获取 PostgreSQL session advisory lock；锁内二次查重按条件执行：本次取锁经历过本地排队、连接槽位或 advisory lock 等待，或同进程内同一 `(playbackAccountId, SHA1, size, targetParentId)` 在锁前查询后有转存完成代际变化时才再次查重，否则复用锁前查询结论直接进入准入。该跳过只依赖进程内代际记录，前提是 Gateway 单副本部署（见[部署指南](./runbooks/deployment.md)）；同进程同内容先在借连接前排队，未拿到数据库锁的轮询立即归还连接。有限连接池最多允许 `MaxOpenConns - 1` 个在途取锁/持锁任务，为任务 SQL 保留连接；池上限为 1 时拒绝转存。相同内容仍只有一个请求进入秒传，其余请求复用目标文件
- 锁内目标仍缺失（含按上条条件跳过二次查重的情况）、且实时转存准入（明确起播许可或管理员兼容策略）通过后才申请配额并创建 `playback_transfer_tasks`，状态依次覆盖初始化、一次 challenge、目标复核和终态；许可缺失以 `playback_intent_required` 回退，不创建任务、不消耗转存配额。真实 Provider message、Cookie、完整路径和签名 URL 均不落库
- Gateway 创建任务时记录实际触发转存的 Ember 用户 ID（`playback_transfer_tasks.user_id`），成功或失败均保留，其他人复用文件不改变归属。管理员列表按 ID 关联当前用户名，用户名筛选同时作用于分页总数、任务列表和失败分布。历史任务不回填，删除用户保留任务中的 ID。
- 新增转存的 Redis 提交在 Info 记录 `transfer_quota_committed`，关联 `userId/taskId/playbackAccountId`、幂等新增结果及 pending/小时/每日用量；预算耗尽在 Warn 记录 `transfer_quota_commit_failed usageAvailable=false`，不伪造零。控制台用户用量成功读取在 Debug 记录 `p115_user_usage_read`，包含同一用户的播放/转存快照与 `CRON_TIMEZONE` 日窗口，供对照 Gateway 写入端和 API 展示端；详见 [部署排障](./runbooks/deployment-troubleshooting.md)。不输出 Redis 连接串、完整 Key、attempt ID 或凭证
- `status=1`、重复/越界 challenge、Provider 故障和目标复核失败均写入固定脱敏失败码；成功保存目标 fileId/pickCode、完成时间和 `lastAccessedAt`
- 已取得的 advisory lock 固定在一条 PostgreSQL 物理连接上；释放使用独立超时 context。取锁响应丢失或解锁失败时丢弃连接，避免状态不明的 session 锁进入连接池
- downurl 的 `url=false/null/空` 与已知文件不存在 errno 使用 `ErrFileUnavailable`，映射为 Gateway `file_unavailable` fallback；空/失效直链、负数并发候选、秒传业务拒绝、无效/重复 challenge 和目标文件不符只结束当前请求/任务，不回写账号 `provider_protocol`。`99/990001` 才按本次明确 errno 表判断凭证失效，未知码保持既有拒绝分类；公开逆向证据和“未经真实账号证实”边界见 [Cookie 合同 §5.5.1](./reference/p115-cookie-playback-contract.md#551-downurl-文件失败与-errno未经真实账号证实)。
- 任务成功并释放锁后才签发本次 playback 下载 URL；需要客户端 Cookie 的 HeaderMode 失败关闭，不向播放器泄露 playback Cookie
- source 路径及身份解析形成独立成功观察，后续目标/配额/存储失败不抹掉该观察；playback 只有实际下载接口成功才报告成功，缓存不伪造恢复。凭证、传输、限流、风控和账号级协议错误按实际账号回写，已识别文件失败与源路径/片段的业务或协议失败按 [Cookie 失败分类](./reference/p115-cookie-playback-contract.md#102-运行期失败分类) 隔离。回写独立限时 2 秒，失败不改写 302/fallback；请求取消和本地预算不回写故障
- 源路径解析的业务拒绝、协议异常及无效源文件身份统一限制在当前请求：不回写源账号 `error`，不进入查重/秒传，释放本次新播放 reservation，并保留 `providerOperation=resolve_source_path` 供 Gateway 的单条 fallback 日志排障。源解析明确返回凭证失效、限流或验证拦截时回写账号状态。未知业务拒绝仅影响请求，playback 的协议故障仍按合同回写账号 `error`。失败日志仅按白名单记录业务码字段名和经校验的数字码
- 单 Gateway 内同 `sessionFingerprint` 的候选请求串行，取消/失败清理结束后才放行下一个请求；排队和候选主流程共用固定 2 分钟预算，耗尽按 `playback_resolve_timeout` 回退 Emby，客户端自身取消/超时仍为 `499/504`。GET 新建或复用 reservation 时刷新 30 秒 TTL，处理期间每 10 秒续租，返回前原子确认并再次续租；丢失/过期/Stopped 的租约不重建，按 `playback_lease_lost` 回退。HEAD 使用同一原子确认同时取得租约与账号/用户用量，不创建或续租；active/paused 的 TTL 仍只由播放事件更新。内部预算或续租失败不污染 Provider 健康
- PostgreSQL 集成测试在独立 `itest_*` schema 中执行完整 migration/`VerifySchema` 并重复执行新 migration，已证明两个并发请求只调用一次 fake `InitRapidUpload`、challenge 后 `attemptCount=2`、普通上传要求落为 `failed`，以及限流进入共享冷却、冷却期间不触达 Provider、过期冷却只放行一个探测、成功探测恢复、凭证失效停用和旧 Cookie 请求不覆盖新状态

### 5.26 EmbyTokenService (`services/embytoken/`, `security/tokenhash/`)

当前完成的是 Playback Gateway 的身份核心，不注册 HTTP 路由，也不代理或请求 Emby：

- `RecordAuthenticationResult` 只接受已由调用方确认成功的兼容 Emby 4.9 `ServerId/User.Id/AccessToken` 和设备元数据；先核对固定 ServerId，再按唯一 `users.emby_id` 绑定 Ember 用户
- AccessToken 使用从 `CONFIG_ENCRYPTION_KEY` 按 `emby-access-token` purpose 派生的 HMAC-SHA256 密钥计算 32 字节摘要；明文和摘要均不出现在 Service 返回值、JSON 或日志
- `server_id + token_hash` 唯一索引、冲突忽略和行锁共同保证并发 upsert；活动摘要不能换绑身份，已撤销的同一身份只有新的成功认证能重新激活
- `ResolvePrincipal` 每次重新读取用户，动态检查停用、Emby 禁用、Emby 访问禁用、解绑和到期；`lastSeenAt` 至少按 5 分钟窗口限频更新
- `FindMapping/FindUserByEmbyID/FindUserByID` 的幂等 SELECT 对 `driver.ErrBadConn`、`sql.ErrConnDone`、EOF、pgconn 安全重试/超时和 `net.Error` 等已分类连接故障最多重试一次；请求取消、deadline、PostgreSQL 响应错误、业务错误和所有写操作不重试
- Store 保留 `context.Canceled/context.DeadlineExceeded`，Gateway 分别映射为 `499/504`，不再误报 `token_store_unavailable`；最终真实存储失败只记录固定 `reasonCode + retryable`、SQLSTATE/constraint（如有）与 database/sql 连接池计数，能区分坏连接、连接关闭、EOF、网络/超时和 PostgreSQL connection class，不记录 DSN、SQL 参数、Token digest 或错误原文
- `RevokeToken`、`RevokeDevice`、`RevokeUserTokens` 使用固定原因和操作者写入软撤销审计；这只保证未来 Playback Gateway 本地拒绝，不宣称 Emby Server 已吊销原始 Token
- `ControlPlaneRevoker` 不依赖 Token 明文、HMAC 密钥或 runtime ServerId；设备按 `userId + deviceId` 跨历史 Server 撤销，用户按 userId 全部撤销，同 DeviceId 的其他用户不受影响
- 手工/黑名单设备退出、用户停用与恢复、Emby 访问禁用与恢复、绑定前清理、解绑、删除和过期 cron 已接入本地优先撤销；撤销失败不继续状态/外部副作用，远端失败不回滚本地撤销
- 恢复状态不清除历史撤销；用户删除后已撤销审计通过 `ON DELETE SET NULL` 保留
- 独立 PostgreSQL schema 集成测试已覆盖 8 路并发认证只生成一条映射、身份冲突、三种撤销粒度、重新认证、动态到期和用户删除后的审计保留
- `internal/playbackgateway` 已通过窄接口调用 `RecordAuthenticationResult/ResolvePrincipal`，并把 Principal 保留在请求 context 供 PlaybackInfo 观察和后续视频路由使用

### 5.27 Playback Gateway HTTP 核心与运行时 (`cmd/ember gateway`, `internal/playbackgateway/`)

当前已有单 `ember` 二进制、同镜像双容器 Compose、可注入 `http.Handler` 和 HTTP 生命周期装配；`v2.0.3` 目标部署已完成外部 HTTPS Gateway、Infuse/Web 受控验收，原始 Emby 公网隔离由部署管理员确认收口：

- 进程模型为“一个 `ember-api` 镜像、一个 `ember` 二进制、`api/gateway` 两个子命令、`ember-api/ember-gateway` 两个容器”；单二进制只统一分发入口，不把两个进程合并运行
- `internal/entrypoint` 负责无参数默认 API、显式 `api/gateway`、help/usage、可选 dotenv bootstrap、日志 writer 初始化和退出码；合法运行命令先按 `EMBER_DOTENV → .env → services/api/.env` 选择并加载一次环境文件，再以安全 `info` 默认级别初始化对应进程日志文件，最后进入 API/Gateway。help 与非法参数保持无环境读取副作用；`InitDB` 保留一次静默兜底以兼容直接调用方
- entrypoint 把已解析的进程角色传给共享日志初始化：API 同时写 stdout 与 `logs/api-YYYY-MM-DD.log`，Gateway 同时写 stdout 与 `logs/gateway-YYYY-MM-DD.log`；Compose 再用独立 `api_logs/gateway_logs` volume 隔离持久文件，非 Docker 同目录双进程也不会混写。API/Gateway 的 `LOG_LEVEL=info|debug` 改由设置中心数据库托管并默认 `info`：API 在 settings 表可用后加载最终值，后台保存后立即原子切换；Gateway 启动加载一次，之后在业务请求边界读取 5 秒进程缓存，TTL 到期后的并发刷新合并为一次带 `500ms` 上限的数据库读取，仅真实存储故障退避 5 秒，请求取消或超时不缓存或共享，失败时保留上一次有效级别且不影响请求。GORM 在每次事件读取当前级别，所以不重建连接也能切换参数化 SQL；Bot 继续独立读取环境变量 `LOG_LEVEL`，第三方 Bot HTTP logger 不随 Debug 放宽
- Compose 通过显式 `gateway` profile 启动 `ember-gateway`，普通默认启动不覆盖 `ember-api` 命令，避免当前钉版旧镜像因不认识新子命令而破坏 userspace

- Gateway 进程启动顺序为 `InitDB → Migrate → VerifySchema → load LOG_LEVEL → load ConfigService → open local media root（可选）→ GET /emby/System/Info → build EmbyTokenService/Gateway → listen`；不初始化 API JWT、Internal API Secret、默认管理员、Bot 或 cron
- Gateway runtime 初始化或运行失败时先记录固定 `stage + reasonCode + errorType`，区分数据库 DSN、加密密钥、Emby URL/API Key、上游身份、版本、依赖、监听、Serve 和 shutdown；禁止输出原始错误文本、URL、DSN、API Key 或响应体
- `GET /emby/System/Info` 使用设置中心的 `EMBY_URL/EMBY_API_KEY`，只接受无重定向 `200 application/json` 和不超过 `256 KiB` 的响应；要求非空 `Id`、四段数字 `Version` 满足 `>= 4.9.0.0 && < 4.10.0.0`，并要求有界 `ServerName`，失败时不会产生监听器；`4.9.3.0` 是协议证据基线，不是唯一运行版本
- 核对得到的 `Id` 是本进程唯一 `expectedServerID`；API Key、URL 和响应体不进入错误或日志
- 部署期要求 `DATABASE_URL` 和非空、无首尾空白/换行的 `CONFIG_ENCRYPTION_KEY`；已有短密钥保持兼容且禁止直接更换，新部署推荐随机至少 32 字节。Gateway 固定监听 `:8081`，API 固定使用默认端口 `8080`，宿主机回环映射只由 Compose 的 `PLAYBACK_GATEWAY_PORT` 控制；Emby URL/API Key 继续由现有 ConfigService 管理，不建立第二套环境变量真相源
- 独立 `GET /health` 在完整构造后返回固定 JSON，不查询数据库或 Emby、不经过 Token 门控；HTTP Server 设置 5 秒 `ReadHeaderTimeout`、60 秒 `IdleTimeout`、1 MiB Header 上限和 10 秒 graceful shutdown

- Gateway 按支持范围内 9 个稳定 Emby `4.9` OpenAPI 顶层 API family 的并集，把客户端根路径 `/System/...`、`/Users/...`、`/Items/...`、`/Videos/...`、`/Sessions/...` 等规范化为单一上游 `/emby/...`；family 与 `/emby` 前缀比较大小写不敏感，重复大小写变体 `/emby/emby/...` 返回空体 `400`，query/Header/body 不改写
- `GET/HEAD /`、`/favicon.ico` 与 `/web` 页面/静态资源进入独立 `emby_web` Surface，不做 API path 改写或本地用户 Token 门控；目标 Web 已确认的单层有界 `/web/strings/{locale}.json`、精确 `/emby/Branding/Css.css`、携严格 query 应用元数据的精确 `GET /emby/Branding/Configuration`属于该 Surface。无 Token、层级精确的 `GET/HEAD /emby/Items/{Id}/Images/{Type}` 与可选规范非负 int32 `{Index}` 使用独立 `item_image` 路由，不读取网页开关。固定 Emby 4.9.3.0 `GET /web/ConfigurationPage(s)|strings|stringset` 精确 API、图片 root/非法 Index/修改/深层变体、其他 Branding 和未知 Surface 仍失败关闭
- 固定 SDK 根 WebSocket Upgrade 使用 `api_key + deviceId`，继续走通用 Token 映射与用户状态门控，并由现有 ReverseProxy 完成 `101` 升级；它不属于 Web UI Surface，关闭网页访问不能破坏 Infuse/原生客户端长连接
- root 或 `/emby` 形态的 `GET System/Info/Public` 在固定语义段上大小写不敏感并进入独立公开路由，不做本地应用头或 Token 校验；其他 method、尾斜杠、额外层级和 percent-encoding 变体不继承公开权限
- `POST /Users/AuthenticateByName` 或 `/emby/Users/AuthenticateByName` 的固定语义段大小写不敏感并进入认证路由；公开用户与无 Index 公共用户头像同时接受 root 和 `/emby` 形态
- 精确 AuthenticateByName 请求直接交给 Emby 判定；应用头/query 元数据只做可选有界审计采集，缺失、冲突、未知字段或旧 Token 不再触发本地登录 `401`。元数据采集失败仅输出固定 Debug 原因，不改写请求。
- 认证响应透明转发；上游 `200` 最多旁路检查 `1 MiB`，按 Content-Type 解码 JSON/XML `AuthenticationResult`，以 `User.Id/AccessToken/ServerId` 建立映射。XML 要求单一完整根、不解析外部实体；未知字段不重编码，状态/Header/原始字节保持。
- public users/无 Index 公开用户头像不要求本地应用元数据，无 Token 时由 Emby 决定响应；携 Token 时保留映射、撤销和用户资格检查。其余用户接口、普通 API、视频及 WebSocket 不继承公开权限。
- 目标 Emby/Infuse 实测认证响应使用 `Content-Encoding: deflate`，目标 Emby Web `4.9.3.0` 实测使用 `Content-Encoding: br`；Gateway 原样返回响应字节，只对有界旁路副本按 `identity/gzip/deflate/br` 白名单解码，其中 deflate 兼容 zlib-wrapped/raw DEFLATE，br 使用固定 `andybalholm/brotli v1.2.3`。解码失败、未知编码或解码后超过 `1 MiB` 不改写响应且不建立 Token 映射，只记录固定脱敏原因码；gzip 为 fake 合同测试覆盖的兼容能力，不表述为目标环境实测行为
- 响应无效、超过检查上限或 Token 映射写入失败时不建立映射，但仍返回 Emby 原始成功响应；错误日志只记录固定 code 和错误类型，不记录密码、AccessToken、上游 URL 或响应体
- 认证成功响应的 `SessionInfo.DeviceId/Client` 优先作为非权威设备/客户端审计信息；缺失或不合法时回退到有界请求元数据，无可用值允许为空。二者不能替代 `User.Id/ServerId/AccessToken` 身份绑定。
- 其他请求按 [Emby Gateway 客户端兼容矩阵](./reference/emby-client-compatibility-matrix.md) 收集直接 Token Header、应用头 Token 和固定 query aliases；非空候选同值才调用 `ResolvePrincipal`。应用元数据缺失/扩展不影响身份解析；重复身份来源、空直接 Token、冲突或非法 grammar 仍返回 `401`，用户不可用/到期返回 `403`，取消/deadline 返回 `499/504`，身份存储故障返回 `503`。
- 三种应用授权头中的 `Emby` / `MediaBrowser` scheme 按 [RFC 9110 §11.1](https://www.rfc-editor.org/rfc/rfc9110.html#section-11.1) 大小写不敏感识别，Token 原字节、quoted-string、长度、重复与冲突检查保持；日志使用同一识别规则，只输出固定分类。本地候选接受不代表目标 Emby 已验证所有头部组合。
- 非 Token 应用元数据允许 HTTP auth-param 的无引号 token 形式，按 RFC 9110 tchar 扫描且保留整体和字段长度边界；用于兼容本地 Yamby 请求中已观察到的无双引号 UserId。字段仍完整解析，原 Header 不改写，Token 的 quoted-string 与重复/冲突检查保持；2026-09-29 本地 Yamby 复测确认登录、SystemInfo、Views 和列表请求均为 `200`；当时无 Token 图片被 Web 关闭策略阻断；2026-10-25 已分离图片路由并补本地回归，真实 Yamby 图片显示尚未复测；用户确认播放此前正常，本次不复验。登录后请求、Token 冲突和脱敏诊断已补 mock 回归。
- `PLAYBACK_GATEWAY_WEB_ENABLED` 是设置中心 `media` 分组的数据库布尔项，默认 `true`、`restartRequired=false`、没有同名环境变量。API 保存后，独立 Gateway 最多在 5 秒内同步新值；已识别 Web Surface 请求读取同一短期进程缓存，正值和默认值对应的缺失记录都会缓存，TTL 到期后的并发刷新合并为一次带 request context 的数据库读取，仅真实存储故障退避 5 秒，请求取消或超时不缓存或共享。关闭时不访问上游：`GET` 返回固定、无外部依赖且禁止缓存的中文友好 HTML `404`，`HEAD` 返回同状态及等价响应头但无正文；刷新读取失败期间 fail-closed 返回空体 `503`。普通 API、视频、WebSocket 和 `/health` 不读取该项
- 设置中心继续使用数据驱动的 boolean 控件展示该项并标记“立即生效”，不新增页面或前端运行期配置源
- `P115_TRANSFER_TRIGGER_MODE` 为设置中心媒体集成分组的数据库枚举，默认 `strict`，可选 `compatible`，无环境变量回退。严格许可保持原语义；兼容模式只在合格原文件 GET、锁内二次查重仍缺失且原 proof 代次有效时提供独立准入，不改写起播字段、不生成严格许可。该策略适用于全部客户端，允许预读触发转存，HEAD 永不新增转存。模式仅在需要额外准入时读取，复用五秒缓存和 `500ms` 单次读取上限；过期读取失败/非法值不沿用兼容授权，已有严格许可和目标复用不依赖该读取。正常配置变更在一个五秒窗口收敛，不撤回已开始的外部写入；身份、租约、配额、去重和失败释放保持
- 兼容转存按证据分级：明确 JSON 起播许可优先；兼容模式下精确匹配的近期成功播放事件记录 `session_playback`，纯 GET 记录 `compatible_request`。纯 GET 还受四个数据库 `P115_COMPAT_*_LIMIT` 子限额约束：每用户小时/日默认 `1/3`，每 playback Provider 账号合计小时/日默认 `10/30`。Redis 在同一 Lua 中同时检查/预占总量和子限额、幂等提交成功；失败尽力退款，晚到成功及五分钟 pending 保持。已有目标不计新转存，明确起播和会话确认只占总配额。模式与限额读取共用 500ms 预算和五秒缓存，无 SQL schema 或新环境变量。
- 播放事件旁路对完成身份校验后的有界合法 JSON 不再以 Content-Type 缺失/误标单独拒绝；关键逻辑字段必须唯一，正文和 Header 保持原样，仅 Emby 成功接受后处理。固定 Content-Type 分类进入 Debug。未知格式不猜转换，不记录原始 body。
- 尚未准入 115 的媒体可由完整身份和媒体匹配的成功事件建立有界回退活动（active 2m/paused 15m），用于固定流过期 proof 的本人 Token 重新核验；不建立 Redis 租约或严格许可。已准入 115 的关联仍只由命中租约的事件续活，Redis 租约丢失不能转成回退活动。停止与代次隔离保留；媒体证明中的路径、授权时间和许可不因事件或视频读取被直接续期。
- 每个经过 Gateway Handler 的请求都可在 Debug 级别记录 `code=request_completed`：包含有界 method/Host/原始 path、query key 名称/数量、route/pathMode、statusCode、success/failure、耗时，直接 Token Header 数量、应用头 scheme/Token presence、query Token source 数量/状态和已知 User-Agent family/version；默认 Info 不逐请求输出该摘要。所有级别都禁止记录 query value、Header 原值、Cookie、Token 或 Authorization 内容
- 应用头身份语法解析失败时，Debug 额外输出同一 requestId 的 `application_header_parse_failed`：固定原因码、字段类别、零基字节偏移（无具体位置为 `-1`）与字符类别，以及 route/最终状态；未知字段名统一为 `other`，不保留原字段名或值。诊断与准入共用解析器，登录透明转发、受保护请求的 Token 冲突与失败关闭规则保持不变，Info 不输出该细节
- 登录 Debug 诊断在代理读取请求 body 时最多旁路观察 `16 KiB`，只记录 `Username/Pw/Password` 的存在、空值和类型状态及 body 完整性；不提前读取、不改写请求或 Read/Close 错误，不记录字段值、长度或摘要。`authentication_request_shape` 与实际上游状态 `authentication_upstream_response` 通过 `requestId` 关联；Info 不捕获 body，字段非空或上游 `401` 均不能代替凭据及源站行为取证
- 三类固定 `POST /Sessions/Playing*` 语义路径按大小写不敏感分类，root 与 `/emby` 形态一致，编码/尾斜杠/深层变体不触发事件；请求只在本地身份门控成功后最多旁路读取 `64 KiB` JSON 并恢复原始 body，提取有界 `ItemId/MediaSourceId/PlaySessionId/PositionTicks/IsPaused` 用于排障及成功转发后的既有租约更新，Stopped 同时撤销已记录的匹配新增转存许可；未通过身份门控时不读取 body，非法、超大或不支持编码的已认证 body 仍原样透明转发，只记录固定 `snapshotState`。开始/停止成功、任一会话失败和失败后的首次恢复使用中文 Info 事件；正常 Progress 心跳只在 Debug 输出，避免每 10 秒刷 Info
- 会话失败恢复观察使用进程内随机 seed 生成且永不输出的 Token 关联值，最多 4096 条、TTL 6 小时、无后台 goroutine，不保存原始 Token 或可跨进程复用的稳定摘要；它不参与授权、并发、播放历史或响应决策。身份 Store 或 Emby 上游失败仍返回真实失败状态，禁止伪造 `204`；同一 Token 后续 Start/Progress 成功时只输出一次 `playback_progress_recovered`
- bootstrap allowlist 只覆盖层级精确的 SystemInfoPublic、public 用户列表、无 Index 用户头像和已确认 Branding 路径。用户列表/头像无 Token 时不要求应用元数据；Branding Configuration 仍要求严格 query 元数据并受 Web 开关控制。发现、Quick Connect、其他 Branding 和猜测路径继续受 Token 门控。
- 固定 SDK 将无 Index 与 int32 Index Item Image 都标记为用户认证接口，但目标 Web 在认证映射已成功、相邻受保护接口已返回上游 `204/200` 后，发出的 `/emby/Items/{Id}/Images/Primary` 与 `/Images/Backdrop/0|1` 均不携带 Token。Gateway 只把精确 `/emby` GET/HEAD、两个有界动态段、可选规范非负 int32 Index 和无 Token 形态独立透传 Emby，不读取 Web 开关；原 query/Header/响应保持，携 Token 时继续 `ResolvePrincipal`，root、非法 Index、修改、encoded 和深层图片路径不继承权限
- 2026-08-31 目标 Emby `4.9.3.0` 受控验收确认：macOS Infuse `8.5.2` 可经 Gateway 登录、浏览、读取外挂/内嵌字幕，本地硬盘条目以 `path_not_mapped` 进入权威 Emby 扩展名 fallback 并取得 `206`，115 条目首次/复用均取得 `302`，Playing/Progress/Stopped 均取得 `204`；Emby Web 完整资源、query 登录、Primary/Backdrop 图片和 WebSocket OPEN 均通过。Gateway `302` 与用户播放观察不替代 115 CDN 完整响应头、HEAD/Range 和全文件字节取证；Web 播放 115 文件按用户当前无使用场景排除
- SystemInfoPublic 上游响应只记录固定 route、pathMode 和 statusCode，不记录 Header、URL、ServerId 或响应体；上游 `401/403/500` 仍逐状态透明返回
- 上游传输失败返回空体 `502`；反向代理内部错误日志被关闭，只保留不含 URL 和凭证的固定脱敏日志
- fake Emby 测试已覆盖 root/`/emby` 与大小写路径、重复前缀拒绝、SystemInfoPublic、认证响应透明、三种应用头、Header/query Token aliases、多来源冲突、public bootstrap、用户条目 Container 快照/身份隔离/缺参 fallback、取消/deadline、统一请求日志和传输错误脱敏；没有请求真实 Emby
- root 或 `/emby` 形态的客户端 GET/POST PlaybackInfo 固定语义段大小写不敏感并继续透明代理；成功 `200 application/json` 响应按 `identity/gzip/deflate/br` 有界解码旁路副本并生成 `mappingId + itemId + mediaSourceId + playSessionId` 证明，同时保存 Path、Emby Size 观察值、Container 和 DirectPlay 能力，不改写原压缩响应。Emby Size 为零、缺失或异常都不阻断 proof 或 115 路径解析；按需补查覆盖后述合格无会话首请求，以及具有可信活跃关联的固定会话重新核验
- GET 只有大小写不敏感的唯一 `UserId` key 等于 Principal.EmbyID 才可形成证明；POST 有界检查可选 UserId，错配、无效或超大请求仍透明转发但不缓存
- 层级精确的 `GET /Users/{UserId}/Items/{ItemId}` 只有 path UserId 等于 Principal.EmbyID、上游 `200 application/json` 且响应 Id 匹配时，才从 `identity/gzip/deflate/br` 有界旁路副本缓存 `mappingId + itemId + mediaSourceId -> container`；有可用 MediaSource 时不使用顶层 Container 猜测其他 source。JSON 非法、响应 Id 缺失和响应 Id 错配分别记录固定 `response_json_invalid`、`response_item_id_missing`、`response_item_id_mismatch`，原响应仍透明返回。快照不含 Token、Path、Size 或响应体，TTL 5 分钟、最多 4096 条
- 用户条目详情分类显式排除 `Latest`、`Resume`、`Root` 静态端点，按普通受保护请求透明代理，不以路径字面值生成 ItemId 快照。fake 回归覆盖 root/`/emby`、大小写、HEAD 与 gzip 响应保持，静态端点不产生快照误报；动态详情解析错误仍正常记录
- 成功转发 `Stopped` 后，同会话缺少有效证明时抑制补查 5 秒。满 5 秒后按原设备、媒体和授权条件重新核验，不自动恢复租约或转存许可。客户端明确拒绝直播放行仍保护 5 分钟。诊断与验收见[固定会话补查合同](./reference/emby-playback-proxy-contract.md#47-固定会话的续播重新核验与冷会话补查)。
- 证明缓存固定 5 分钟、最多 4096 条、每个 mapping 最多 64 条；证明、独立起播许可与播放关联各自沿用全局上限并执行相同 mapping 配额，满载优先淘汰同 mapping 最旧记录，首次出现的新 mapping 才使用全局最旧记录腾位，相同时间按写入顺序淘汰。延迟清理过期项，无后台 goroutine；不保存原始 Token。PlaybackInfo 响应级合同成立后，Info 按唯一有效 MediaSource ID 记录 `code=playback_info_media_source_observed`，包含完整 `MediaSources[].Path`、Size/DirectPlay/DirectStream 能力、`proofAccepted` 和固定 `proofRejectReason`；该观察不依赖 proof 写入成功。进程重启后证明和活跃关联丢失，固定会话冷请求继续 fallback；客户端 PlaybackInfo 或合格无会话首请求补查可重建证明后再判断加速资格
- GET/HEAD 的 plain stream、`stream.{Container}` 和固定 `original.mp4/mkv` 具备唯一非空 MediaSourceId、显式唯一 `Static=true` 且完全没有 PlaySessionId key 时，可按[播放合同 4.5](./reference/emby-playback-proxy-contract.md#45-缺失-playsessionid-的按需-playbackinfo)补查。新增扩展名形态只许身份 Token、MediaSourceId、Static、Container 与可选唯一匹配 Principal 的 DeviceId；容器必须单一合法且不是 manifest，stream 的额外 Container 必须一致，original 必须显式提供同扩展名 Container。缺 Static/源、未知或选流参数、歧义、容器/设备错配继续回源
- 无会话补查先按 mapping/item/source 复用最新证明，并核对当前 server/user/Emby user/device 完整身份；未命中或身份变化则使用当前用户 AccessToken 对同一内部 Emby 执行 10 秒有界 GET PlaybackInfo。内部 URL 只有 UserId，不含 Token；相同 mapping/item/mediaSource/device/Token-SHA256 的并发请求使用 singleflight 合并，键不保留明文 Token；缓存复用先按完整 Principal 筛选再选择最新证明，其他设备的新证明不遮蔽本设备可复用结果，等待方可独立取消
- 按需 PlaybackInfo 内部请求只广告 gzip/deflate，并只接受无重定向 `200 application/json`、identity/gzip/deflate/br、匹配 item/source 的非重复 MediaSources 和非空 PlaySessionId；合格 source 写入原证明缓存。115 决策请求追加缺失 Container/PlaySessionId；新增扩展名 stream / 固定 original 的补查或 DirectPlay 失败均保留原 URL、RawQuery、Range 和 Header 回退，只有旧 plain stream 独立生成 DirectStreamUrl / `stream.{Container}` 权威 fallback
- 旧 plain stream 的 DirectStreamUrl 只接受相对视频路径，拒绝外部 host、未知 Item、编码 path、source/session/static/container 错配和 manifest；URL Token aliases 全部删除并替换为当前映射 Token Header，Range、method、应用头和非播放身份参数保持。无法安全生成权威 fallback 时才退回补齐后的 plain stream
- root 或 `/emby` 形态的固定 `GET/HEAD Videos/{Id}/stream`、`stream.{Container}` 和 `{StreamFileName}` 在语义段上大小写不敏感并进入视频编排；Gateway 消费的 `MediaSourceId/PlaySessionId/Static/Container` query key 大小写不敏感但重复逻辑 key 拒绝加速，只有完整参数、匹配 Container 和当前证明同时成立时才调用 DirectPlay
- 目标 Infuse 实测 plain `/Videos/{Id}/stream` 只带 `MediaSourceId + Static`；原始、Container-only 与按需补齐参数后的 plain fallback 均由同一 Emby 返回 `404`，但按需 PlaybackInfo 已成功形成 proof。当前改用 DirectStreamUrl/扩展名权威 Emby fallback；只有 resolver 失败且近期条目快照可用时才进入 `container_recovered` 降级
- 运行时使用现有 `CONFIG_ENCRYPTION_KEY`、数据库、`CookieProvider` 和 `p115account.Service` 构造生产 `directplay.Service`，构造过程不请求 115；账号未配置或 Provider/任务/直链失败只影响加速
- DirectPlay 使用两层同设备进程缓存，均不按 PlaySessionId 隔离：媒体解析缓存最多 1024 条、按最早到期淘汰，绑定用户/登录/设备/媒体路径/UA、source 与 playback 配置版本/凭证/Provider 参数及目录；命中跳过源解析与目标查重并引用仍有效的最终直链。媒体跨会话新鲜度截止于文件解析开始后 10 分钟与引用 URL 原期限的较早值；同一已确认 active/paused 的原会话可以复用至 URL 安全截止时间，其他会话仍须在新鲜度到期后重新验证文件。直链层仍为 1024 条 LRU、单 URL 最大 16 KiB，截止于 `ExpiresAt - min(5m, 剩余寿命 10%)`，不附加本地 10 分钟上限，也不再用固定 10 秒窗口。两层命中都不续期，不落 Redis/数据库。每次仍执行实时身份/证明、账号/套餐、独立 Redis 准入和最终确认；Stopped 释放租约但保留缓存。任一账号恢复探测绕过媒体缓存，playback 探测及新转存实际取链。同键昂贵查询跨 session 串行、获锁后加载账号；错误/取消/最终确认失败不发布媒体缓存。命中不共享任务或用量，继续访问采样，不回写虚构的健康成功。决策日志以 mediaResolutionCache/downloadURLCache=hit|miss|bypass 区分；fake 已覆盖跨会话 Provider 调用减少，真实客户端延迟收益尚未验收。
- 媒体/直链 miss、bypass 另有固定 `mediaResolutionCacheReason/downloadURLCacheReason`，hit 无原因；只描述当前读取可证实的缺失、过期、时钟回退、新鲜度及依赖 URL 失效，不把 miss 猜测为配置变更或容量淘汰。实际触及缓存才输出 `mediaCacheEvictions/downloadCacheEvictions`，是进程累计容量淘汰快照，不是请求增量；离线只报告 `maxObserved`、`intervalDelta=unknown`，不能求和。既有缓存 key、容量、TTL 与门控不变，枚举见[Cookie 合同 9.1](./reference/p115-cookie-playback-contract.md#91-同设备短期直链缓存ember-内部合同)。
- DirectPlay 另有独立的源 preID 成功哈希复用层：1024 条 LRU、成功读取后固定 10 分钟，key 绑定 source 账号/Provider 身份/正 `DownloadCacheVersion`/精确凭据/Provider 参数及完整文件身份和范围，不绑定用户、playback、设备、会话或播放器 UA。仅在双重查重、转存许可、配额预留和任务 `Initializing` 后使用，命中不共享任务、配额、租约或健康结论。source 恢复探测、未知版本或不完整身份 bypass cache/flight/publish；成功哈希与字节数验证且请求未取消即可发布，不等目标上传，challenge 不缓存。低层 `Resolve` 只禁用前述媒体/直链两层，不禁用本层内容结果；实施验证进度见[主计划第 8 节](./archive/plan/architecture/gateway-client-compatibility.md#8-采集缓存诊断与-preid-复用2026-10-25)，真实命中率和延迟收益未验证。
- 可选本地媒体源：`PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX/ROOT` 同时配置时启用。对已核验证明且 DirectPlay 未产生 `302` 的静态原文件请求，Gateway 按证明 Path 去掉前缀后，经 `os.Root` 在只读根目录内打开普通文件，由 `http.ServeContent` 处理 Range/HEAD/条件请求，并记录 `decision=local`；正数 Size 不一致或未命中时以固定 `localReason` 回退 Emby。请求状态与本地响应包装均透传底层 `io.ReaderFrom`，底层支持时保留标准库文件发送快路径，否则使用普通流式复制。请求取消/超时、无证明或非静态请求不读本地；本地命中不新建 115 租约，同会话既有租约沿用现有事件续期。未配置时行为不变，详见[实施计划](./archive/plan/architecture/gateway-local-media-source.md)
- DirectPlay 返回安全候选时 Gateway 输出空体 `302`；普通请求继续原样代理。只有已由 Infuse 观察到的“plain static stream 缺播放上下文”通用兼容分支，会在按需 PlaybackInfo 成功后把 method/Range/Header 与非身份参数迁移到 Emby 权威 DirectStreamUrl/扩展名路径；不按客户端名称分支，Emby 状态、响应头和视频体仍保持透传
- SenPlayer `6.0.4` 已观察到缺失 Static 的 `original.mp4` 与 `original.mkv`。MP4 有只读 HEAD 对比；2026-10-14 MKV 抓包的类型、ETag 与 Range 总长度和正数媒体源 Size 一致。受限原文件匹配只允许这两个固定文件名及身份 query，要求未过期且身份完全匹配的本地媒体证明、DirectPlay/DirectStream 能力及一致的 Container/源路径扩展名；新增 MKV 例外还要求 Size>0，MP4 及显式 Static=true 的旧规则保持。不接受转码/选流/未知参数，不按 UA 放行，分别记录 Debug `video_original_mp4_accepted` / `video_original_mkv_accepted`；115 失败仍保留原请求回退。该原文件例外不授予或续期明确起播许可；默认严格模式下，SenPlayer 的 query IsPlayback=false 和缺失 body 起播字段只能复用已有目标，无目标无许可时回退。管理员开启兼容模式后，合格 GET 可通过独立策略准入首次转存，HEAD 仍禁止新增。mock 验证覆盖已有目标/缓存、无任务/配额/哈希/秒传写入和 HEAD 租约门控；真实客户端 302、CDN 字节与首帧效果仍待部署验收，详见 [播放合同 5.2](./reference/emby-playback-proxy-contract.md#52-senplayer-originalmkv-抓包证据2026-10-14)。
- 正在播放来源标记（`internal/services/playbacksource`）：Gateway 在视频决策时以 `(embyUserId, deviceId, itemId)` 写入短 TTL（`10m`）Redis 标记（`p115_transfer` / `p115_reuse` / `local` / `emby_strm` / `emby_direct`，附带 `accountOwner` 与 `cacheHit`），同一会话首次转存后后续 Range 缓存复用保留 `p115_transfer` 主标签，`Playing/Progress` 续期、`Stopped` 清理；`GET /api/v1/admin/sessions` 批量 `MGET` 关联返回 `playbackSource`，标记缺失或 Redis 不可用时按 `NowPlayingItem.Path` 后缀推断来源。命中 `emby_direct` 且条目路径以 `.strm` 结尾时，仅将响应中的来源校正为 `emby_strm`，不改写 Redis 或覆盖 115、本地硬盘标记。会话组装位于 `internal/services/nowplaying`，Emby 会话列表进程内共享缓存 5 秒（失败不缓存），管理端按播放中优先、用户名（忽略大小写）、设备名、会话 ID 稳定排序；用户端 `GET /api/v1/profile/now-playing` 按 `users.emby_id` 过滤主 `UserId`，来源折叠为 `local` / `p115` / `emby`，不返回会话 / 设备 / 条目 ID、路径与 115 账号细节，协议边界见 [会话列表合同](./reference/emby-sessions-api-contract.md)。
- `playback_media_cache` 和 `direct_play_sessions` 均未建表；播放租约已经使用 Redis 分开维护 playback 账号/用户的准入占用与真实活跃数。合格 GET 在 302 前只建立 `30s reservation`，HEAD 无既有租约时直接 fallback；同设备（`ServerID + UserID + MappingID + DeviceID`）携带新 `PlaySessionId` 准入时，先在同一播放账号下原子回收该设备残留的 `reservation` / `paused` 旧租约（不顶替 `active` 态）；成功 Playing/Progress 才晋级 `active` 并刷新 `2m` TTL，暂停继续占用并刷新 `5m` TTL，Stopped 成功转发后释放；成功会话事件的 Redis 更新保留请求上下文值，通过 `WithoutCancel + 2s timeout` 独立完成，不随客户端断连取消；account/user `leases + active` 及同设备指针使用 `6m` Key TTL。账号键使用规范化 Provider UID 的用途隔离 HMAC，同一真实账号解绑重绑后继续命中旧占用。个人与共享 playback 都先读取无 Cookie 路由元数据、完成 Redis 准入，再按 account ID/owner/`config_version` 加载凭证；Redis 失败不消耗半开探测机会。Redis 不锁定或探测版本，当前只支持单 Gateway；当前 Key 是唯一真相，缺失按零，不从 PostgreSQL 重建。migration 与新建套餐组默认 `personal`，只有管理员显式设置 `system` 才路由到共享 playback
- 个人账号容量 `1..100` 独立于套餐。未参队时个人账号按配置值与正数套餐上限取小，管理员账号按实际使用者合计。车队成员在 Redis 新准入时同时检查账号总路数与个人路数。
- 管理员共享 playback 使用 `PUT /api/v1/admin/p115-accounts/:id/playback-config` 完整提交已有目录路径和正整数并发上限；目录解析和账号版本条件成立后才原子保存 path、ID、并发。管理员可同时启用多个 playback（source 仍只能启用一个），套餐分组保存时为 `system` 模式选定其中一个，列表同时返回每个 playback 被哪些分组绑定（`boundPlanGroups`）；停用仍被绑定的账号不受限，对应分组回退 Emby。管理员列表/详情返回该账号现存租约合计，Redis Key 缺失是可用零值，故障则 `usageAvailable=false` 且计数为 `null`
- 套餐转存配额默认每小时 `5`、每天 `10`，范围分别为 `1..100`、`1..1000` 且不要求大小关系。Redis 按发起用户统计，只有目标缺失且秒传/复核成功的新文件计一次；固定 `5m` pending 防并发穿透，成功以同一 opaque `transferAttemptId` 幂等转入 succeeded。晚到成功仍补记；成功提交使用独立 `2s` 总预算重试，Redis 客户端读写遵守调用方剩余 deadline，最终失败保留文件和 pending 并 fallback，不增加数据库补偿或历史重建。失败退款遇到 Redis 错误记录 `transfer_quota_release_failed`，保留原 pending TTL 收口，正常不存在不告警
- 分组表单打开时刷新管理员播放账号，同名账号用 ID 尾号区分。编辑时仅在播放来源或绑定变化时提交相应字段。管理端停用播放账号前重新读取绑定分组，读取失败或缺少绑定信息时中止操作
- 控制台 115 页面复用个人账号摘要中可用的用户与转存统计。未绑定、摘要查询失败或统计不可用时才调用独立用量接口。未绑定个人账号的 `system` 用户也能查看本人播放和转存用量，共享账号合计仅管理员可见。可用零值不触发重复查询，刷新失败清除旧用量
- 115 `302` 使视频字节不经过 Emby 视频上游。当前没有证据证明 Emby `SimultaneousStreamLimit` 能限制这类分流播放，因此该效果保持“未证实”；车队成员的 115 租约限制不覆盖原服和分流的合计并发，不能把未证实的 Emby 行为写成已实现保证
- 个人账号从合法 `UID` 派生 `app_type`，固定 Provider User-Agent `Mozilla/5.0`。换号保留并发、共享关系和额度记录。revoked tombstone 清空 owner、凭证、目录、并发和健康字段并保留 transfer provenance。最终直链仍使用真实播放器 UA，秒传初始化使用版本绑定上传 UA；个人 Cookie 的固定 Provider UA 尚未经过真实 115 验证
- 视频处理固定为“本地身份/硬状态失败 reject；Principal 合法后 115 加速成功 redirect，否则 fallback Emby”，正常 Emby 视频代理是基线，115 只是可选加速
- 每个视频请求在 Info 保留一条 `decision=redirect|fallback|reject` 决策日志；行首使用中文结论和稳定 code/result 明示 `115直链成功`、`115直链失败，Emby已返回回退响应头|Emby回退失败` 或 `播放请求已拒绝`。成功 `302` 同时记录 `target=p115 + targetState=created|reused`；DirectPlay 失败记录固定 `providerOperation`，可用时补充 `providerStage/providerReason/providerHTTPStatus`，账号加载失败只补 `accountRole=source|playback`。Debug 可再输出统一 `request_completed` 请求摘要，但不能重复生成第二条决策。按需 PlaybackInfo 选中的原始 `mediaPath` 会进入最终决策，即使 `proofCount=0` / `playback_proof_missing` 也不丢；真正进入 DirectPlay 后再补 `embyPathPrefix`、`sourceRootId` 和 `mappedRelativePath`，使 `302` 与 fallback 都能核对路径替换。无意义的空结果字段不打印；不新建日志表或 migration，仍禁止 Token、Cookie、完整 SHA1、115 URL、完整响应体和上游原始错误
- 缺少起播许可的 `playback_intent_required` 仍使用 `code=direct_play_fallback`，但记录 `directPlayResult=skipped` 和“无起播许可，跳过新增转存”，不冒充 115 Provider 故障；实际 Emby 响应的状态、fallbackResult 和 info/warn 保留。只有 STRM 路径但 Emby 没有实际媒体挂载的部署，回退仍可能返回 404，不构成可用视频源兜底。
- Debug 追加视频入口的规范化 Range/预取分类、按需 PlaybackInfo 开始/结束、DirectPlay 固定阶段与排队开始/结束、缓存结果、租约新建/复用、播放事件租约更新及 Emby fallback 开始/响应头/代理退出耗时。进程生成 requestId 贯穿单请求，带随机种子的 sessionRef 关联视频与播放事件，不输出原始会话或复用 Redis Key；finished/completed 只表示阶段返回，不能当作播放成功。Info 仍只有唯一视频最终决策，新增过程日志不改变授权、缓存、租约和代理行为，详见播放链路参考的日志字段说明。
- `PlaybackInfo` 只读预热：Gateway 在 `PlaybackInfo` 响应成功发布后，对最多 `2` 个已接受播放凭证或已保留显式起播意图（排除光盘镜像/流媒体清单且不创建播放凭证）的本地媒体路径统一去重并非阻塞调用 `directplay.Service.WarmSource`。预热只用 `PeekActiveCredentialByRole` 读取 active 源账号（不租用半开探测），执行源文件解析与 preID 读取并写入共享 `preIDCache`，顺带建好 115 接口与 CDN 连接；不加载播放账号、不查目标、不调用 `GetUploadInfo` / `InitRapidUpload`、不占配额 / 任务 / 租约，成功与失败均不回写账号健康或源失败退避。全局并发 `2`（满额丢弃）、开始前要求源账号数据面令牌桶已满且无人排队，之后每次数据面请求以后台优先级只取现成令牌、忙时立即让路不排队（`reason=data_plane_busy`；共享源目录读取有正式请求在场时按普通优先级，最后一个正式请求离开时放弃该次读取、已排队请求出队、剩余预热让路）、去重截止对齐 preID 缓存过期 / 失败后 `1m`、独立预算 `20s`，每次结束输出 `[DirectPlay] code=source_warm_finished`。115 专用连接池空闲超时为 `5m`。设计与验收见[直链冷启动优化计划（已归档）](./archive/plan/architecture/gateway-direct-play-latency-optimization.md)。
- `preIDCache=hit|miss|bypass` 只描述内容结果复用，`preIDCalls/preIDMs` 仅统计当前请求真实执行的 HashFileRange，串行等待单独计 `preIDWaitCalls/preIDWaitMs`；缓存命中不复制 owner 的 Provider 事件或伪造账号恢复成功，真实 source 路径观察仍按原合同回写健康。
- Gateway 采集工具保留原输出并新增 `diagnosticSummary`：认证诊断逐 code 过滤，PCAP 只补固定路由类别和有界客户端 family/version。应用日志仅按唯一一致的 requestId 关联，重复/冲突记 ambiguity；图片摘要只有最终状态，缺少明确上游证据保持 unknown，登录 200 不证明映射成功。PCAP 与日志不按时间跨源 join，累计淘汰快照不求和，详见[抓包手册](./runbooks/gateway-packet-capture.md)。这批采集增量没有新增匿名入口、Web UI、配置或 migration；后续只读优化另见下条。
- Gateway 只读路径优化：生产使用独立的 Emby HTTP Transport，空闲连接 `128/32`、建连与 TLS 握手各 `5s`，不增加长视频总时限，Runtime 仅清理自有池。普通代理在实时身份门控之后包装精确图片缓存（256 条、正文总 32 MiB、单体 2 MiB、新鲜最多 5m、保留最多 10m），保留变体、凭据摘要与 HTTP 新鲜度/内部重验；客户端条件/强制刷新、Range、不可缓存或超大图片透明旁路，不缓存字幕、视频或内部 PlaybackInfo。DirectPlay 对 typed `host_not_allowed` 源 preID 失败提供独立 `10s/1024` 条退避，位于目标双查及许可之后、配额和任务之前，较新的成功 preID 优先；只省后续失败读取与任务，不省源解析和目标查重，不改变账号健康、起播策略或 115 白名单。实现与假上游验证见[只读路径优化计划](./archive/plan/architecture/gateway-read-path-optimization.md)，真实收益未验收。
- Gateway 持续自动化由三个独立测试入口承接：采集工具离线测试、Gateway/DirectPlay/115 账号/配额/Provider 五包 race，以及 Go 实际诊断日志到 Python 过滤/摘要的跨语言合同。CI 按 API、工具与测试入口路径分别触发，采集矩阵固定 Ubuntu 24.04 并覆盖 Python 3.9/3.11，避免 ubuntu-latest 升级后缺少最低 Python 版本构建；三个专项均不启动项目服务或访问真实业务依赖。统一 Makefile/报告入口和日志产物说明见[测试指南](./runbooks/testing.md#gateway-持续自动化专项)，不改变当前单 Gateway 运行范围，也不替代真实客户端验收。
- 所有成功 302（含无严格起播许可的原文件复用）均可保存有界媒体/session binding，初始 30 秒，仅成功命中既有租约的真实 Playing/Progress 按 active/paused 续期，GET 不续活动期限。固定会话原文件或 static stream 的 proof 失效后，仅凭同完整身份、item/source/session 的 live binding 发起当前用户 Token 的重新核验；无活跃关联仍回退。新响应必须匹配旧/当前媒体快照，写入原客户端 session 的单条内部别名且清空严格许可，不延长旧 proof、不影响其他会话。并发按固定 session、binding 代次和凭证摘要合并，全部等待者取消则终止共享查询；停止、新客户端观察、关联失效和旧补查乱序不能恢复许可、在途租约或覆盖较新证明
- 视频最终决策按实际分支补充 `transferTrigger=explicit_playback|compatible_request|existing_target|policy_denied`。Debug `transfer_policy_unavailable` 与 `playback_info_revalidation_started/revalidated/revalidation_failed` 分别定位策略读取和固定会话核验；采集工具仅放行这些固定 code/归因值，原始错误、凭据与 URL 继续丢弃。2026-10-25 改动的实现与本地验证记录见 [Gateway 客户端兼容计划](./archive/plan/architecture/gateway-client-compatibility.md)，不扩展为真实客户端验收
- 上游代理取消错误统一返回空体 `499`；普通请求仅记 Debug 取消信息，视频回退保留单条 Info `playback_canceled` 决策，不误记为上游故障或输出原始错误。
- fake 测试已覆盖三种视频路径、GET/HEAD、302、完整原始请求 fallback、manifest、不完整参数、证明缺失/过期/错配、所有 DirectPlay 错误类、安全 reject、上游失败和每请求单条日志；没有请求真实 Emby/115
- 客户端协议回归锁定复杂多 MediaSources 的按 ID 选择、音轨/字幕/空数组/未知字段原字节保留、实际视频请求 UA，以及 If-Range 的 200/206/416 与 HEAD 响应保持。普通字幕、HLS、Audio、Download、Sync 继续受保护透传，Audio/Sync 不增加专用能力，Download 不宣称新增套餐权益。2026-10-25 后续协议增量的整体测试与审查状态以主计划为准；本轮不增加 Web UI、配置、migration 或 CORS 实施，真实客户端未验收
- 2026-08-24 本地实机日志已确认目标 Emby `4.9.3.0` 与 Infuse `8.5` 的根路径发现、登录、普通资源 API、PlaybackInfo 证明和扩展名 fallback `206`；2026-08-29 Infuse `8.5.2` 的 `Size=0` 条目确认 `proofAccepted=true`、source 前缀映射、Provider 权威 Size、首次保留式转存和首次/复用 Gateway `302`。2026-08-31 macOS Infuse `8.5.2` 进一步确认本地条目的 `path_not_mapped` 权威 Emby fallback `206` 实际播放、115 首次/复用 `302` 实际播放、外挂/内嵌字幕和 Playing/Progress/Stopped `204`。现有证据仍不扩展证明 115 CDN 完整响应头、HEAD/Range、全文件字节、其他播放器或生产 Provider 故障分类

### 5.28 资源投稿、115 分享接收与积分

- [Web 积分中心](./reference/web-information-architecture.md#资源投稿与投稿管理)与 [Bot 私聊](./reference/bot-architecture-reference.md#资源投稿)经各自的认证入口调用 `services/resourcepoints`。按 Ember 会员共用 `CRON_TIMEZONE` 自然日额度。提交时匿名读取顶层分享，受理时锁定基础分。分享标识跨入口查重，同一 TMDB 的不同分享只提示。
- 超级管理员或具有 `submission.review` 的运营通过本人 JWT 审核，运营不能自审。服务端先认领转存尝试，再复查所选条目并按[分享接收合同](./reference/p115-share-receive-contract.md)将其接收到 115 源账号的[指定目录](./reference/configuration-reference.md#28-资源投稿)。外部请求不占用数据库事务。投稿不使用 Gateway 播放租约、播放转存额度或缓存清理任务。
- [投稿与尝试记录](./reference/data-model-reference.md#223-资源投稿与转存尝试)区分接收成功、明确失败和结果未知。未知时先核对，已接收项不得重发。接收成功仅进入待确认入库，后续整理由外部工具承担。只有人工核实入库后才可将 `awaiting_import` 改为 `approved`。
- [积分入账](./reference/data-model-reference.md#224-积分余额与流水)按投稿计一次，取受理时的基础分和审核人追加的积分。锁定投稿和用户余额，在同一事务写入通过状态、余额、流水及成功审计。仅超级管理员本人可以调账。Web 与 Bot 查询同一积分账户，Bot「我的积分」可打开 Mini App 兑换页。确认入库或驳回提交后异步通知已启用且绑定 Telegram 的投稿人，发送失败记日志，不回滚审核或积分。
- 会员兑换或续期[隐藏库](./reference/data-model-reference.md#225-隐藏库配置与授权)时，按包复核配置版本、价格、周期与授权版本。基础套餐覆盖全部成员才阻止重复购买，部分覆盖或其他包重叠仍按整包原价兑换。扣分、流水、授权与 `pending` Policy 任务同事务提交。撤销、到期回收也与同步任务同事务，提交后立即尝试消费。远端失败时重试同步，不重复扣分。
- `services/policy` 按实际库 ID 合并套餐模板与各有效包的当前成员，再应用个人偏好。各包独立计时，过期或撤销只移除没有其他来源的库。仅关闭个人库时，套餐库继续跟随模板扩容和换组。Web 保存时校验加载时的可选库集合，范围变化后需刷新确认。Bot 按全部可选库统计数量并标记个人兑换库。停售保留已购期限和成员更新。历史用户权限导入预览和应用均排除仅有个人授权来源的库，含已过期或已撤销但远端尚未移除的库。兑换包配置、查看全部授权和提前撤销仅限超级管理员本人。
- 修改兑换包成员前确认配置版本和有效持有人数。成员变更与持有人的 Policy 任务同事务提交，随后异步逐人尝试同步，仍待处理的任务由定时任务补偿。授权期限和交易快照不变。反向导入按用户实际获得过的库隔离，不将后续新增成员追溯给已失效的持有人。

---

## 6. API 端点总览

完整路由目录、分组和用途已迁移到 [docs/reference/api-endpoint-catalog.md](./reference/api-endpoint-catalog.md)。

本节只保留系统入口级摘要。

### 6.1 路由分组

- 公开路由：登录、注册、验证码发送、Webhook
- 统一认证路由：当前登录用户可访问的个人信息、订阅、TMDB 搜索代理、兑换、支付、追剧日历、排行等能力
- 用户路由包含 `/user/resource-submissions`、`/user/points` 等会员专属入口及兼容别名
- 管理员路由：用户管理、单用户 Emby Policy 同步失败重试、配置中心、Admin API Key 管理、投稿审核、兑换包管理、支付与兑换后台、媒体质量、设备、追剧日历同步、cron 手动触发
- 内部服务路由：Bot 通过 `InternalAuth` 访问的审批、配置、媒体统计、TMDB 代理和 Telegram 内部能力

### 6.2 关键约束

- 列表接口统一使用 `data` 字段
- 字段命名统一使用 camelCase
- 公开与 Internal `/tmdb/search` 复用同一 handler，统一返回 `{data,total}`；Web 求片与 Bot `/search` 只消费该 Ember 合同，上游 TMDB `results/total_results` 只停留在 integration 边界
- 返回格式约定以 [docs/reference/api-response-standard.md](./reference/api-response-standard.md) 为准
- 完整路径清单和分组用途统一维护在 [docs/reference/api-endpoint-catalog.md](./reference/api-endpoint-catalog.md)

### 6.3 日志链路 traceId

API 与 Bot 用 `traceId` 串联同一次请求在两端的日志，验收进度见 [部署排障手册](./runbooks/deployment-troubleshooting.md#traceid-实机验收)。Playback Gateway 沿用自己的进程内 `requestId`，不接入。

- **产生**：API 全局中间件为每个请求生成 16 位小写十六进制 traceId，写入请求上下文，并在所有响应（含错误与 panic 后的 500）的 `X-Request-Id` 头返回。请求自带的 `X-Request-Id` 一律不采用
- **跨服务**：只有通过 `InternalAuth` 的 Internal API 请求才采用调用方传入的 `X-Request-Id`（需匹配 `^[A-Za-z0-9._-]{1,64}$`，否则沿用已生成的值）；API 回调 Bot 时由 BotNotifier 发送当前 traceId
- **日志格式**：`logging.InfoCtx` / `DebugCtx` 在日志首行末尾追加 ` traceId=<id>`，上下文没有 traceId 时不追加；进程初始化、关闭、GORM SQL 和第三方库自身的日志不要求附加该字段
- **访问日志与 panic**：三类访问日志（失败 / 慢请求 / Debug）都带 traceId；panic 时 gin 原有记录不变，另有一行 `code=request_panic` 带 traceId，用于定位到该 panic 记录
- **异步任务**：`async.SafeGoCtx` 派生的 goroutine 继承 traceId，不继承请求的取消与超时
- **定时任务**：每轮执行生成独立的 traceId，业务处理与任务 panic 使用同一标识。因防重入而跳过的调度事件独立记录
- **共享与合并**：115 合并请求沿用首个发起者的标识，账号告警继承触发方标识，日历校正按非空批次生成独立标识
- **防回退**：`internal/logging/usage_check_test.go` 检查业务代码直接调用的无上下文日志和 `context.TODO()`，仅豁免日志包、Playback Gateway 和指定生命周期函数

---

## 7. 认证与授权

- **JWT**：HS256，7 天有效期，Claims = {userID, username, role, pwdSig}
- **Token 传递**：`Authorization: Bearer {token}`
- **用户 / 统一认证路由中间件链**：`JWTAuth()` → `PasswordResetRequired()` → `UserOnly()`（如需用户角色）
- **管理员路由中间件链**：`AdminCredentialAuth()` → `OperationAudit` → `AdminOnly()` 或逐路由 `RequirePermission`；其中 JWT 分支仍执行用户状态、角色、密码签名和密码重置闭环校验，Admin API Key 分支只校验 `external_api_key_hash`
- **会话状态收口**：`PasswordResetRequired()`（`middleware/password_reset_required.go`）是 `JWTAuth` 之后每请求必经的数据库回查点，承担会话失效语义：
  - 账号被管理员停用（`is_active=false`）→ 401，旧 token 立即失效
  - JWT 内 `role` 与数据库实际 `role` 不一致（被升/降级）→ 401，强制重新登录换新 token；因此该中间件之后下游可信任 context `role`
  - JWT 内 `pwdSig` 与数据库当前密码哈希重新计算出的签名不一致（用户改密 / 管理员重置 / Telegram 重置 / 邮箱找回重置后）→ 401，旧 token 立即失效
  - 被标记 `password_reset_required` 的账号只能访问改密闭环白名单接口
  - 仅校验 Ember 账号状态 `is_active`；**不校验 `emby_disabled` / 过期**，过期或 Emby 侧被停用的用户仍可登录控制台续费/兑换
- **登录态校验**：`AuthService.authenticateLoginUser` 在凭据校验前先拒绝 `is_active=false` 账号（返回与凭据错误一致文案），阻止停用账号重新登录换取新 JWT
- **Admin API Key**：`Authorization: Bearer ember_sk_xxx` 只允许进入 `/api/v1/admin/*`；未配置、格式错误或 hash 不匹配返回 401，配置读取失败返回 500；日志只记录 `authType=api_key`、路径、方法、客户端 IP 和失败原因，不输出明文或 hash
- **InternalAuth**：`middleware/internal_auth.go` — 校验 `X-Internal-Secret` header，用于 Bot ↔ API 内部通信；`INTERNAL_API_SECRET` 在 API 与 Bot 启动期均要求非空、长度至少 32 字符，并拒绝示例占位值
- **Context 变量**：`userID`, `username`, `role`, `pwdSig`, `claims`, `principal`, `authType`
- **密码存储**：bcrypt（DefaultCost），所有用户统一存本地 hash
- **后台密码重置**：管理员账号（包括已绑定 Emby 的管理员）只重置 Ember 本地密码并清除强制改密标记，不依赖 Emby 配置；普通用户要求 EmbyID，先同步远端密码再保存本地 hash。密码 hash 变化继续通过 pwdSig 使旧 JWT 失效

#### 运营管理员与操作审计

- 会员身份保持 `role=user`，`users.is_operator` 控制额外运营授权。普通登录、Telegram 登录与 `/profile` 返回 `isOperator`，授权人员同时取得 `permissions`。`validateJWTSessionState` 每次从数据库重读标志，撤销后原 JWT 只能继续个人业务。有效期和观影权益不决定管理权限。
- 超级管理员本人登录后可通过 `PUT /api/v1/admin/users/:id/operator` 指定 `isOperator`。成功任免与审计同事务，不变更分组、额度或有效期。`GET /api/v1/admin/operation-logs` 支持操作人、动作、目标、结果及业务日期区间筛选。共享 API Key 无法访问这两个新接口。
- `services/permission` 维护固定动作白名单，前端通过 Pinia、路由、导航、快捷搜索和页面控件消费。功能失权返回 403 和 `permission_denied`，刷新身份后退出无权页面。目标受保护只提示拒绝，401 仍按会话失效处理。
- 运营查询用户时统一脱敏，运营不能进入播放中心或查询管理端实时会话、播放历史及用户画像，仍可查看本人的播放记录与画像。运营可查看及复制明文兑换码、单张和批量发码、分页查看全部兑换记录，不能编辑或删除兑换码、查询管理端支付记录或处理订单。个人支付查询仍限本人。完整边界见[角色权限与操作审计](reference/role-permissions-and-audit.md)。账号管理仅允许操作普通用户，启停与 Emby 访问变更要求运营填写原因，允许解除其他人的人工限制，仍按权益计算访问权限。设备、群管及同步重试须校验实际关联对象。
- 个人求片沿用会员额度。运营不得自审或借手动下发绕过审批。运营下发仅提交候选 ID，订阅按当前搜索结果重新核验，缺集按工单快照核验。运营只能查看已有媒体质量报告，缺集可指定单剧扫描，复查仅允许单条恢复，禁止全库扫描和存量专用重试。
- `admin_operation_logs` 保存 Web、Bot 和 API Key 的管理写入及越权拒绝，不保存正常查询、个人自助和定时任务。审批与 MoviePilot 下发、本地访问状态与 Emby 策略同步分别记录结果。任免、兑换码签发、投稿发分和人工调账分别与成功审计同事务提交。发码按请求记录一条，`issue_details` 仅含签发参数与内部 ID，支持按批内任意 ID 检索。其他操作审计失败写入排障日志，不重放已执行的外部操作。审计无手动删除和自动清理入口。
- 上线先应用[运营权限迁移](../infrastructure/database/20261226_01_operator_permissions.sql)及[发码审计迁移](../infrastructure/database/20261226_04_redemption_issue_audit.sql)，同步升级 API、Web、Bot。旧 Bot 缺少实际审批人参数，不能与新 API 混用。撤权排查依次核对账号启停、运营标志、Telegram 绑定、独立审批授权及审计结果，参见 [Bot 管理合同](reference/bot-architecture-reference.md)。

- **存量迁移**：`Password == ""` 时降级 Emby 认证，成功后自动补存本地 hash

---

## 8. 前端架构总览

完整的共享组件层、状态管理、路由守卫、页面职责与兼容路由已迁移到 [docs/reference/web-information-architecture.md](./reference/web-information-architecture.md)。

本节只保留系统入口级摘要。

### 8.1 前端分层

- Store：基于 Pinia 维护认证态、用户态、管理员态
- API：`request.ts` 负责 token 注入和 401 收口，各业务模块按职责拆分
- Router：通过 `requiresAuth / role` 守卫做鉴权和 redirect 收口；刷新后先用 token 拉 `/profile`，再以服务端返回的 `role / passwordResetRequired` 判断 UI 权限
- `/profile` 的网络/5xx 故障保留 token 与目标路由，在现有登录页展示可重试恢复态；401 清理身份。恢复标记只影响展示，重试成功后仍通过角色与强制改密守卫，不渲染未经资料确认的受保护页面
- View：页面继续保留接口调用、路由状态、筛选参数和弹窗编排
- Shared Components：`components/ember/` 承载稳定 UI 契约，不侵入业务
- Build Metadata：`components/common/ProjectSourceLink.vue` 读取 Vite 构建期注入的 GitHub 仓库与 commit SHA，在首页导航和控制台侧边栏展示源码入口；控制台保留低干扰当前构建短 hash

### 8.2 高层页面边界

- 账号中心基本资料对普通用户不展示 Emby 关联卡片或内部用户 ID，Telegram 绑定区使用单列；管理员保留「Emby 关联」卡片及关联/解除操作，内部标识明确标注为「Emby 用户 ID」。
- 用户侧重点页面：Dashboard、Renewal、积分中心、Subscriptions、TV Calendar、Rankings、Profile Analytics
- Renewal 的套餐卡片以深色标题和右上角钱币图标标识套餐，浅红背景与淡红描边的独立区域展示完整描述，深色价格与有效期组合展示；价格、分组和购买区整体底部对齐，移动端减少容器嵌套留白并采用自然高度，购买与权益发放规则不变。
- Renewal 仅对 HKD 套餐展示人民币参考价：前端按用户确认的固定汇率 `1 HKD = 0.85 CNY` 换算，保留两位小数；CNY 与其他币种不展示。页面提示参考金额不代表实际扣款，订单与 Stripe 仍按原币种、原金额处理，无数据库或后端配置变更。
- 管理侧重点页面：User Center、投稿管理、Playback Center、Billing Center、Media Quality、Devices、Settings
- 管理端中心页由容器 view 统一承载唯一页头与分段导航，嵌入子页只保留统计、操作、筛选和数据主体
- 注册/续期兑换码和兑换记录作为计费中心同级分段（`codes/history`），直接复用原业务页面，不增加侧边栏菜单。旧兑换中心及兑换码/记录链接统一重定向至 `/console/billing` 对应分段并保留其他查询参数；最终路由仍受管理员权限保护。
- 页面级职责、Tab 结构、兼容路由和关键数据源统一维护在 [docs/reference/web-information-architecture.md](./reference/web-information-architecture.md)

---

## 9. Telegram Bot 架构总览

完整的运行模式、端点、命令处理器与环境变量说明已迁移到 [docs/reference/bot-architecture-reference.md](./reference/bot-architecture-reference.md)。

本节只保留系统入口级摘要。

### 9.1 运行边界

- Bot 使用 Python 3.11 + python-telegram-bot + FastAPI，支持 `webhook` / `polling` 双模式
- 与 Go API 通过 `X-Internal-Secret` 做双向内部通信
- API → Bot 通过 `BotNotifier` 火忘式推送通知；Telegram 用户交互则通过 Bot 再调用 Go Internal API
- Bot 运行期群配置的显式空值会清除缓存目的地，排行榜回退管理员；字段缺失或刷新失败仅保留最近缓存，不撤销已成功读取的清空结果

### 9.2 关键约束

- `polling` 模式启动前会通过 Internal API 申请 `bot_runtime_locks(name='telegram_polling')` 租约锁，避免多副本重复消费
- `webhook` 模式注册失败达到最大重试次数后，`GET /health` 返回 `degraded`
- Bot 全部日志行末带 `traceId=<id>`（没有时为 `-`）：每个 Telegram update 与每个 HTTP 请求各有一个 traceId，调用 Internal API 时经 `X-Request-Id` 传给 API；只有通过内部密钥校验的 `/notify/*`、`/internal/*` 请求才采用 API 传入的值。运行时若内部密钥含非 ASCII 字符，内部接口返回 401，健康检查与 Telegram webhook 仍独立处理
- 私聊投稿在确认时按 Telegram 发送者复核会员绑定。通过 Internal API 提交投稿、查询本人记录与积分，Bot 不接触源账号凭证或执行转存。
- 详细端点、命令、群菜单策略和环境变量语义统一维护在 [docs/reference/bot-architecture-reference.md](./reference/bot-architecture-reference.md)

---

## 10. 定时任务

| 任务 | 调度 | 控制变量 | 说明 |
|------|------|----------|------|
| 过期用户检查 | `CRON_SCHEDULE`（默认 `0 2 * * *`）| `CRON_ENABLED` | 重算到期权益：回退有效组或停用无权益账号 |
| 验证码清理 | `0 3 * * *` | `CRON_ENABLED` | 删除过期 EmailVerification + TelegramBindCode |
| 日榜生成 | `RANKING_DAILY_SCHEDULE`（默认 `0 20 * * *`）| `CRON_ENABLED` + `RANKING_CRON_ENABLED` | 从 Emby 生成日播放排行 |
| 周榜生成 | `RANKING_WEEKLY_SCHEDULE`（默认 `30 20 * * 0`）| `CRON_ENABLED` + `RANKING_CRON_ENABLED` | 从 Emby 生成周播放排行 |
| 追剧日历同步 | `TV_CALENDAR_SYNC_SCHEDULE`（默认 `0 */12 * * *`） | `CRON_ENABLED` | 同步 TMDB/Emby 追剧日历缓存 |
| 投稿转存恢复 | `* * * * *` | `CRON_ENABLED` | 每次最多检查 100 条超过两分钟仍在转存的投稿，仅转为待核对，不重发接收请求。管理端列表、详情及发起转存也会按需恢复 |
| 隐藏库到期回收 | `*/30 * * * *` | `CRON_ENABLED` | 复核已到期的活动授权，更新状态并按最新权益重新同步 Policy |
| 隐藏库临期提醒 | `0 9 * * *` | `CRON_ENABLED`、`HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS > 0` | 业务时区每日 09:00 复核授权与绑定，按到期时间认领后单次发送。停售仍提醒，已标记不可用的库跳过 |
| Emby Policy 同步 | `@every 1m` | `CRON_ENABLED` | 领取 pending Policy 同步任务，回收超时 processing 任务 |

补充说明：
- API 启动后默认会在 `15s` 后额外执行一次追剧日历补偿同步，用于预热周历缓存。
- API 启动后默认会在 `15s` 后额外执行一次 Emby Policy 同步补偿，用于回收上次进程中断遗留的 processing 任务。
- 单用户 Emby Policy 同步失败以 `failed` 终态保留给管理员处理；覆盖后台 Emby 启停、用户分组变更、过期封禁、支付履约和兑换续期等账号状态变更；管理员可在用户管理中手动重试，成功后旧失败任务会被收口为 `synced`。
- 完整 Policy 同步以用户级 PostgreSQL advisory lock 跨实例串行，获锁后才重读当前权益，直到远端写入和本地成功状态收口后释放；等待者每次 try-lock 失败归还连接。锁内 SQL 与 token 撤销复用连接，池容量已满时明确失败并释放锁，为真实 Emby 配置刷新避免嵌套取连接阻塞；不新增 revision、任务表或 migration。
- 同步数据库操作与锁等待使用从调用方 context 派生的两分钟预算；worker 的取消贯穿到同步入口。已发出的 Emby HTTP 仍受原客户端 timeout 管理，取消不代表远端未写入。解锁使用独立五秒窗口，panic 同样先清理，未知锁状态连接丢弃；worker 取消后的失败记账也有独立五秒窗口，worker 在每次同步前逐条领取任务，每轮最多 20 条，取消时未开始的任务保持 pending，下一轮可立即领取；进程中断或当前任务记账失败留下的 processing 仍由既有超时回收处理。
- 追剧日历启动补偿由 `TV_CALENDAR_STARTUP_SYNC_ENABLED` 控制，默认 `"true"`；关闭后不影响 `TV_CALENDAR_SYNC_SCHEDULE` 对应的定时同步。
- `CRON_TIMEZONE` 是 Ember 唯一的全局业务时区，统一作为调度、日期边界、排行榜、播放记录、追剧日历状态和用户可见时间的判定基线。

**通用配置**：
这些项由 `ConfigService` 从设置中心数据库读取，未保存时使用默认值；正常数据库运行模式不回退到同名环境变量。旧环境值需通过设置中心显式导入。调度器在 API 启动时装配，保存后需重启 API 才会生效。

| 配置项 | 默认值 | 说明 |
|----------|--------|------|
| `CRON_ENABLED` | `"true"` | API 内置 cron 总开关，关闭时排行榜定时生成也停用 |
| `CRON_SCHEDULE` | `"0 2 * * *"` | 过期检查 cron 表达式 |
| `CRON_TIMEZONE` | `"Asia/Shanghai"` | Ember 全局业务时区；统一用于调度、日期边界、排行榜、播放记录、追剧日历状态和用户可见时间 |
| `RANKING_CRON_ENABLED` | `"false"` | 排行榜定时生成开关；需同时开启 `CRON_ENABLED` |
| `RANKING_DAILY_SCHEDULE` | `"0 20 * * *"` | 日榜 cron 表达式 |
| `RANKING_WEEKLY_SCHEDULE` | `"30 20 * * 0"` | 周榜 cron 表达式 |
| `TV_CALENDAR_STARTUP_SYNC_ENABLED` | `"true"` | 是否启用 API 启动后的追剧日历补偿同步 |
| `TV_CALENDAR_SYNC_SCHEDULE` | `"0 */12 * * *"` | 追剧日历自动同步表达式 |

**过期检查逻辑**：沿用 `CRON_SCHEDULE` 的已配置时点（可每日多次）、`CRON_ENABLED` 和 `CRON_TIMEZONE`，不新增实时回退、每分钟到期轮询或启动兜底。扫描当前期限已到且本地仍有访问或远端尚未停用的普通用户，用户行锁内重读权益后选择最高等级有效组；有低组则回退，无有效权益才停用。Token 撤销继续由 Policy 在串行边界内根据最新状态决定。允许自然到期到下次检查之间延迟处理，本地权限消费者使用 `resourceAccessGranted` 与当前组，不自行按时钟切组；不解除人工封禁，也不修改 `isActive`。

---

### 10.1 分组观看保号

- 分组三项配置为 `watchRetentionEnabled/watchRetentionDays/watchRetentionMinMinutes`；默认关闭，观察期与统计窗口共用周期，默认 30 天。`UserEntitlement` 保存本轮实际接替起点及保号失效时间，考核只使用该权益起点；开启、重新开启或修改分组规则不重开周期，不重复配置用户级门槛。修改 N 时按原起点和新的 N 重算首次日期，修改分钟门槛不改变日期。
- `20261018_01_remove_watch_retention_reset.sql` 删除分组重开列并替换校验约束，不回填或改写用户权益起点、失效及审计。旧镜像仍依赖被删列，升级须先停止旧 API/Gateway 再启用同版镜像，不能直接回滚旧版 API。历史权益起点缺失时跳过并记录 `reason=missing_entitlement_start`，不从注册、表记录创建或迁移时间猜测。
- 分组表单将未配置或为零的分钟门槛展示为空白，开启保号后须明确填写正整数才能保存；关闭时空值按接口约定提交为 `0`，已有正数门槛在切换开关时保留。
- `WATCH_RETENTION_SCHEDULE` 为设置中心可配置的日历 cron，默认 `0 2 * * *`，受 `CRON_ENABLED` 控制并统一使用 `CRON_TIMEZONE`，重启 API 后生效。保存、运行期注册和首次日期计算共用校验，拒绝 `@every`；已有不支持的配置暂停保号并记录修正提示，权益仍可读取且不显示检查日期。只考核当前生效权益；被其他组替代时暂停，重新接替时重开完整周期。关闭保号不恢复已失效权益。
- `WatchRetentionWorker` 在事务外调用固定版本 Playback Reporting 聚合电影/剧集累计秒数，事务内重查用户/组/起点后写入审计、失效标记、访问投影及待同步 Policy 任务。提交后按用户立即消费任务；中断由既有 Policy worker 补偿，外部失败保留 failed 记录供管理员重试。替换已有活跃任务时换新任务 ID、保留批次关系，旧 worker 不能关闭新意图。查询故障不按零处理；没有任何有效权益才停用资源访问，不解除人工限制。
- `watch_retention_scan_states` 每用户保存最近尝试时间，读取状态和查询播放前独立落库；每轮先处理从未尝试及最久未尝试的用户。10 分钟预算耗尽或进程重启后，下一轮优先覆盖尚未触达者；失败也推进顺序，不生成虚假观看判定。迁移为 `20261011_01_watch_retention_scan_progress.sql`，无历史回填，用户删除时级联清理。
- 保号日志记录调度注册的表达式、全局时区与下次执行时间，并以 `checkedAt` 关联本轮候选、已尝试、达标、失效、分类跳过、失败及剩余数量；“考核完成”只在事务提交后打印。Policy worker 按 `userId/taskId/reason` 记录已持久化的任务终态，旧任务结果、终态写入失败和未领取任务分别记录，不冒充同步成功；日志口径见运行手册。
- 概览“服务状态”显示当前组要求，账号中心持有权益逐条显示开启保号的要求，未开启则隐藏；服务端给出首次检查日期。Bot 权益摘要识别失效标记，避免将失效永久权益显示为永久可用。
- 配置、实际流程、历史起点恢复、验证方式及外部统计限制见[观看保号运行手册](./runbooks/watch-retention.md)。历史起点修复须依据当前连续生效周期的可信证据，锁定并复核原状态、同事务写入审计，不触发考核或外部同步；实例核实清单与执行记录保存在私有运维目录。

## 11. 配置与环境变量边界

本节只保留配置分层和系统边界。完整变量字典、敏感性、优先级和生效方式统一以 [docs/reference/configuration-reference.md](./reference/configuration-reference.md) 为准。

### 配置分层

| 层级 | 典型项 | 真相源 | 说明 |
|------|--------|--------|------|
| API 运行期数据库配置 | `registration_mode`、`EMBY_URL`、`SMTP_*`、`CRON_*`、`external_api_key_hash` | [configuration-reference](./reference/configuration-reference.md) | 由设置中心统一解析；大多数可运行期生效，调度相关配置改后需重启 API |
| API 部署期环境变量 | `DATABASE_URL`、`JWT_SECRET`、`CONFIG_ENCRYPTION_KEY`、`INTERNAL_API_SECRET`、`EMBY_WEBHOOK_TOKEN` | [configuration-reference](./reference/configuration-reference.md) | 作为启动边界或信任根，不放进设置中心 |
| Bot 启动环境变量 | `TELEGRAM_BOT_TOKEN`、`TELEGRAM_UPDATE_MODE`、`WEBHOOK_URL` | [configuration-reference](./reference/configuration-reference.md) | Bot 进程启动直接读取；部分 Chat ID 支持通过 API 设置中心回读并以 env 兜底 |
| Web 构建期变量 | `VITE_GIT_COMMIT_SHA`、`VITE_GITHUB_REPOSITORY`、`VITE_GITHUB_REPOSITORY_URL` | [configuration-reference](./reference/configuration-reference.md) | 仅用于静态前端构建元信息展示，不属于运行期配置 |

### 关键约束

- 配置解析优先级固定为：数据库覆盖值 > 环境变量 > 代码默认值
- 设置中心按组保存失败时，由请求层提示错误，页面接住异常、保留草稿并解除保存态，允许修正后重试。
- `JWT_SECRET`、`INTERNAL_API_SECRET`、`STRIPE_WEBHOOK_SECRET`、`CONFIG_ENCRYPTION_KEY` 属于边界密钥，只允许通过环境变量提供
- `.env` 默认填写方式与 compose 入口以 `infrastructure/docker/.env.example` 和部署 runbook 为准，不再在本文件重复维护全量变量表
- Stripe Dashboard 仍是支付方式能力的真实来源；系统设置中的 `stripe_allowed_payment_methods` 仅用于进一步限制 Checkout 可展示的支付方式

---

## 12. 外部集成汇总

| 服务 | 用途 | 配置变量 |
|------|------|----------|
| **Emby API** | 用户创建/认证/封禁/解封、媒体统计、播放活动 | `EMBY_URL`, `EMBY_API_KEY` |
| **TMDB API** | 电影/电视剧搜索（求片功能）| `TMDB_API_KEY` |
| **MoviePilot API** | 自动订阅下载（审批后触发）| `MOVIEPILOT_URL`, `MOVIEPILOT_API_KEY` |
| **Stripe API** | 一次性支付（Checkout Session + Webhook）| `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET` |
| **SMTP** | 邮箱验证码发送 | `SMTP_HOST/PORT/USERNAME/PASSWORD` |
| **Telegram Bot API** | 通知推送、订阅审批、账号绑定/查询/续期 | `TELEGRAM_BOT_TOKEN` 等（见 Bot 章节）|
| **115 Cookie/Web API** | 直连播放 Cookie Provider；管理员全局与用户个人 playback 控制面、personal/system 路由、Redis 租约/转存配额和 Gateway 事件接入已实现。既有共享账号 302/字幕/事件有受控验收；个人 Cookie、Redis 与个人路由仍只有 fake 证据，115 CDN 完整响应合同未完成 | Cookie 密文在 `p115_accounts`；Redis 只存用途隔离 HMAC/会话指纹和计数；当前链路见 `p115-playback-end-to-end-flow.md` |

---

## 13. 部署拓扑与关键约束

本节只保留部署拓扑和关键边界。具体部署步骤、环境变量填写和排障动作统一以 runbook 为准：

- [docs/runbooks/deployment.md](./runbooks/deployment.md)
- [docs/runbooks/deployment-environment.md](./runbooks/deployment-environment.md)
- [docs/runbooks/deployment-troubleshooting.md](./runbooks/deployment-troubleshooting.md)

### 部署拓扑

- 默认部署拓扑为 PostgreSQL 16 + Go API + Vue Web；Telegram Bot 由 `bot` profile 控制，Playback Gateway 与 Redis 由 `gateway` profile 控制，两个 profile 默认均不启动
- Compose 主入口为 `infrastructure/docker/docker-compose.yml`
- API 与 Web 使用独立镜像；Gateway 复用 API 镜像，Redis 使用浮动 `redis:alpine`、AOF 和独立持久卷，并只在 gateway profile 启用
- Web 镜像的 Node builder 使用构建机原生架构（`$BUILDPLATFORM`），锁文件安装失败即终止；只复制静态产物到目标架构 Nginx，保留 amd64 / arm64 发布。Web 构建工作流设置 20 分钟任务超时，运行层 arm64 `apk` 仍通过 binfmt 支持。
- PostgreSQL 默认仅监听 `127.0.0.1:5432`；远程访问应通过 SSH tunnel 或受控反代

### 关键约束

- `POSTGRES_USER`、`POSTGRES_PASSWORD`、`JWT_SECRET`、`CONFIG_ENCRYPTION_KEY`、`INTERNAL_API_SECRET` 是 compose 启动硬依赖；启用 Bot 时还要求 `TELEGRAM_BOT_TOKEN`
- `DATABASE_URL` 缺省时由 compose 按 `POSTGRES_USER/PASSWORD/DB` 自动拼接到内置 postgres，外部覆盖路径保留
- API 容器以非 root 用户 `ember:ember` 运行，健康检查使用 `GET /health`
- 数据库 schema 初始化与升级全部由 API 启动期 `Migrate` 阶段接管；启动序列固定为 `InitDB → Migrate → VerifySchema → Bootstrap → Start`
- 启动期迁移依赖 `schema_migrations` 记账、`pg_advisory_lock` 串行和 checksum 防改写；支持窗口内升级路径已收口为 `docker compose pull && up -d`
- 当前直接升级支持起点是 `2026-06-05` / v1.6.0 截点；`archive/` 不参与运行时链路，旧于该截点且未执行过已归档增量的数据库不承诺直接跳升
- 数据库迁移资产、baseline 和归档边界以 [`infrastructure/database/README.md`](../infrastructure/database/README.md) 为准
- 数据库连接池基线：MaxIdle=15、MaxOpen=30、MaxLifetime=1h、MaxIdleTime=10min
- 时间处理约束：所有时间戳 UTC 存储（GORM `NowFunc` 强制 UTC）

---

## 14. 代码模式入口

常见实现约定不再单独维护碎片速查页，而是按边界收口到现行参考文档：

- handler / service 分工、火忘通知、上游错误脱敏、ID/密码生成约定：看 [docs/reference/api-development-conventions.md](./reference/api-development-conventions.md)
- 列表响应、错误响应、操作结果格式：看 [docs/reference/api-response-standard.md](./reference/api-response-standard.md)
- Internal API / Bot / 配置来源边界：看 [docs/reference/configuration-reference.md](./reference/configuration-reference.md) 与 [docs/reference/bot-architecture-reference.md](./reference/bot-architecture-reference.md)
