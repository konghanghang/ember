# 历史归档

这里放已经完成、失效或只保留追溯价值的文档。它们可以帮助理解历史决策，但不能直接当成当前规范。

## 归档内容

- [历史实施计划](./plan/)
- [历史提案](./proposal/)
- [历史总结与测试报告](./report/)
- [旧版参考资料](./reference/)
- [MVP 历史资料](./mvp/README.md)

当前 `plan/` 目录按 Ember 现有职责边界分类，而不是按历史来源分类：

- `access-auth/`：注册、登录保护、邮箱验证、找回密码、Telegram 一键登录
  - [Telegram Login Widget 一键登录](./plan/access-auth/telegram-login.md)（2026-12-02：代码、单测、参考文档与部署说明收口并随 `v2.5.2` 发布）
  - 例如：[管理员 API Key 实现方案](./plan/access-auth/admin-api-key.md)
- `billing-redemption/`：Stripe、套餐分组、兑换码、一人一码、兑换目录重构、注册码绑定套餐分组
  - [分组观看保号](./plan/billing-redemption/watch-activity-renewal.md)（2026-12-01：代码、迁移、专用 PostgreSQL 与管理端复验收口并上线；线上观察由[观看保号运行手册](../runbooks/watch-retention.md)承接）
  - [套餐与分组权益改版](./plan/billing-redemption/plan-group-entitlements.md)（2026-10-25：实施与本地/沙盒验收收尾；剩余业务验收和种子用户操作由[升级手册](../runbooks/entitlements-upgrade.md)承接）
- `media-subscription/`：追剧日历、媒体质量、播放历史、分季订阅、排行榜、最近入库、用户侧媒体库入口收口、订阅拒绝后重提、用户媒体库管理
  - [媒体库显示顺序](./plan/media-subscription/emby-library-view-order.md)（2026-12-26，两类建号请求均已关联默认顺序写入，服务端配置与视图抽样一致。[剩余验收](../runbooks/deployment-troubleshooting.md#媒体库显示顺序)）
  - [缺集分类与存量工单复核](./plan/media-subscription/media-gap-classification-and-reconciliation.md)（2026-12-26，存量分类、人工确认记录及连续扫描结果已核对。[剩余验收](../runbooks/deployment-troubleshooting.md#缺集分类与存量工单复核)）
  - [每日播放总结分步修复](./plan/media-subscription/playback-summary-improvements.md)（五步本地实施完成；SQL 合并经评估暂缓，真实外部验收与部署未执行）
  - [支付与媒体状态问题修复计划](./plan/media-subscription/open-issue-followup.md)（#21–#25，本地代码与验证收口，未推送）
  - 例如：[订阅手动补偿下载实现方案](./plan/media-subscription/subscription-manual-moviepilot-dispatch.md)
  - 例如：[播放排行榜媒体库 allowlist 实现方案](./plan/media-subscription/playback-ranking-library-allowlist.md)
  - 例如：[按套餐分组的订阅自动通过额度实现方案](./plan/media-subscription/subscription-plan-group-auto-approval.md)
  - 例如：[缺集管理与精准补集实现方案](./plan/media-subscription/gap-management-and-precision-download.md)
  - 例如：[订阅状态可见性与结果通知实现方案](./plan/media-subscription/subscription-status-and-notification.md)
  - 例如：[用户侧媒体库入口收口方案](./plan/media-subscription/library-entry-consolidation.md)
  - 例如：[订阅拒绝后重新发起实现方案](./plan/media-subscription/subscription-resubmission-after-rejection.md)
  - 例如：[用户媒体库管理实现方案](./plan/media-subscription/user-media-library-management.md)
- `bot-telegram/`：Telegram 绑定、Bot 菜单、搜索订阅、通知、Polling、通知与信息泄露加固、多管理员审批消息同步、引导与自助服务、主动提醒、管理员移动端运维、Mini App 全站复用、群管能力
  - [Telegram 群管能力（网页入群验证、关键词回复与封禁管理）](./plan/bot-telegram/telegram-group-moderation.md)（2026-12-08：随 `v2.6.0` 发布归档，测试群端到端手工联调保留为验收边界）
  - [Telegram Mini App（全站复用）](./plan/bot-telegram/telegram-mini-app.md)（2026-12-08：随 `v2.6.0` 发布归档）
  - [Bot 入口引导、Deep-Link 一键绑定与快捷菜单面板](./plan/bot-telegram/bot-onboarding-and-menu.md)（2026-12-02：随 `v2.5.2` 发布归档）
  - [Bot 用户自助查询、求片闭环与快捷续费](./plan/bot-telegram/bot-user-self-service.md)（2026-12-02：随 `v2.5.2` 发布归档）
  - [Bot 用户到期预警与保号临检提醒](./plan/bot-telegram/bot-proactive-reminders.md)（2026-12-02：随 `v2.5.2` 发布归档）
  - [Bot 管理员移动端快捷运维与异常告警](./plan/bot-telegram/bot-admin-mobile-ops.md)（2026-12-02：随 `v2.5.2` 发布归档）
  - 例如：[Bot 通知与信息泄露加固方案](./plan/bot-telegram/bot-notification-and-info-leak-hardening.md)
  - 例如：[多管理员订阅通知消息同步方案](./plan/bot-telegram/subscription-admin-message-sync.md)
- `console-admin/`：活跃会话、统一控制台、设备管理、头像、权限模板、后台创建用户、管理员 Emby 账号绑定、后台组件基建收口、后台 UI 一致性收口、播放观察与设备链路加固、播放分析菜单合并、控制台概览与账号中心布局改造、用户端播放记录与正在播放
  - [运营管理员与管理操作审计](./plan/console-admin/operator-permissions-and-audit.md)（2026-12-26，任免、菜单与脱敏、旧会话失权及审计已实测。[剩余验收](../runbooks/deployment-troubleshooting.md#运营管理员与操作审计)）
  - [Telegram 配置按职责重新归位](./plan/console-admin/telegram-settings-regroup.md)（2026-12-26，浏览器已核对设置归属、搜索和只读刷新。[剩余验收](../runbooks/deployment-troubleshooting.md#telegram-配置归位)）
  - [用户端播放记录与正在播放](./plan/console-admin/user-playback-records.md)（2026-12-09：`/console/my-playback` 正在播放与个人播放历史、共享 5 秒会话缓存、画像入口调整的代码、测试与参考文档收口；真实 Emby 账号三项手工验收保留为验收边界）
  - 例如：[前端页面布局与设计收口方案](./plan/console-admin/web-layout-design-improvement.md)
  - 例如：[PlanGroup 媒体库延迟同步与单用户手动下发实现方案](./plan/console-admin/plan-group-media-library-deferred-sync.md)
  - 例如：[管理员 Emby 账号绑定方案](./plan/console-admin/admin-emby-binding.md)
  - 例如：[播放观察与设备链路加固方案](./plan/console-admin/playback-and-device-observation-hardening.md)
  - 例如：[「播放分析」菜单合并方案](./plan/console-admin/playback-center-merge.md)
  - 例如：[控制台概览与账号中心布局改造方案](./plan/console-admin/console-overview-account-layout-redesign.md)
- `architecture/`：设置中心、邮箱鉴权边界、前端工程质量、项目级日志、数据库迁移 baseline、数据库迁移自动应用、OSS 部署体验、schema 与部署基线等结构性方案
  - [日志链路 traceId](./plan/architecture/request-trace-id.md)（2026-12-13，第 1–9 批已部署，四项[实机验收](../runbooks/deployment-troubleshooting.md#traceid-实机验收)由排障手册跟踪）
  - [管理员多播放账号与套餐分组绑定](./plan/architecture/p115-admin-playback-accounts.md)（2026-12-13，v2.7.0 已发布，存量回填与共享账号合计并发已有证据。双账号改绑、并发隔离与停用回退见[端到端参考 §12.1](../reference/p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单)）
  - [115 直连播放运维与稳定性（阶段二）](./plan/architecture/p115-direct-play-operations.md)（2026-12-13，v2.6.3 已发布，任务查询、容量清理及告警分发已有运行记录。清理范围、管理端展示和消息送达见[端到端参考 §12.2](../reference/p115-playback-end-to-end-flow.md#122-直连运维验收)）
  - [运行期配置缓存演进](./plan/architecture/runtime-settings-cache-evolution.md)（2026-12-13，观察结束，现有负载下未见持续的配置查询热点。保留现有缓存，重新评估条件见[配置参考](../reference/configuration-reference.md)）
  - [Gateway 115 直链冷启动耗时优化](./plan/architecture/gateway-direct-play-latency-optimization.md)（2026-12-08：阶段一/二/三及 Infuse 显式起播意图预热补项均已部署并实机验证归档）
  - [Emby–115 DirectPlay 总计划](./plan/architecture/emby-115-direct-play-gateway.md)（2026-12-08：阶段 1 播放数据面主体收口归档，阶段 2 运维能力拆出至 [115 直连播放运维与稳定性（阶段二）](./plan/architecture/p115-direct-play-operations.md)）
  - [Gateway 客户端兼容与转存策略](./plan/architecture/gateway-client-compatibility.md)（2026-12-08：基于线上运行日志收口归档，未逐项抓包与客户端直连 CDN 体验保留为未验边界）
  - [Gateway 本地媒体源（硬盘优先）](./plan/architecture/gateway-local-media-source.md)（2026-12-01：代码、单测与部署文档收口并随 `v2.5.1` 上线，真实播放验收由[部署指南](../runbooks/deployment.md)与现行参考承接）
  - [Gateway 只读路径优化](./plan/architecture/gateway-read-path-optimization.md)（2026-12-01：失败退避、专用连接池与图片缓存收口并随 `v2.5.0` 上线，真实流量收益观测由现行参考承接）
  - [115 个人账号与 Redis 配额](./plan/architecture/p115-personal-account-routing-and-redis-quotas.md)（2026-10-25：四阶段实施与数据库专项完成，真实外部验收由[端到端参考](../reference/p115-playback-end-to-end-flow.md)承接）
  - [115 新增转存起播许可](./plan/architecture/p115-transfer-playback-intent.md)、[SenPlayer 原文件播放兼容](./plan/architecture/senplayer-original-stream-compatibility.md)（2026-10-25：实现已完成，未完成取证和观察项转交[客户端兼容主计划](./plan/architecture/gateway-client-compatibility.md)，不等于实机验收通过）
  - 例如：[GitHub 开放问题零迁移修复计划](./plan/architecture/github-issue-remediation.md)（本地签名提交与 fake 验收完成，未发布）
  - 例如：[Gateway 媒体路径诊断日志方案](./plan/architecture/gateway-media-path-diagnostics.md)
  - 例如：[Gateway 透明代理与 Web 访问控制方案](./plan/architecture/ember-gateway-transparent-proxy-and-web-access.md)
  - 例如：[前端工程质量收口方案](./plan/architecture/web-frontend-quality-improvement.md)
  - 例如：[115 源文件路径解析与 Emby Size 解耦方案](./plan/architecture/p115-path-resolution-without-emby-size.md)
  - 例如：[已撤销的 STRM 本地媒体回退方案](./plan/architecture/strm-local-media-fallback.md)
  - 例如：[项目级日志级别方案](./plan/architecture/project-wide-log-level.md)
  - 例如：[settings 按 Key 本地缓存方案](./plan/architecture/settings-key-cache.md)
  - 例如：[OSS 部署体验方案](./plan/architecture/oss-deployment-experience.md)
  - 例如：[数据库迁移自动应用方案](./plan/architecture/database-migration-auto-apply.md)
  - 例如：[数据库迁移 Baseline 与归档收口方案](./plan/architecture/database-migration-baseline-and-archive.md)
  - 例如：[Schema 与部署基线收口方案](./plan/architecture/schema-deployment-and-baseline-cleanup.md)
  - 例如：[system-architecture 文档拆分实现方案](./plan/architecture/system-architecture-document-split.md)

`report/` 用于保存总结、复盘和历史测试报告，例如：

- [重大 Bug 修复总结](./report/bugfix-summary.md)
- [Review 硬化收尾记录（2026-04-29）](./report/review-hardening-closeout-2026-04-29.md)
- [多 Agent 执行复盘：兑换码备注字段](./report/multi-agent-redemption-code-notes-case.md)
- [历史测试报告](./report/test/2025-12-07-mvp-core-testing.md)

`reference/` 用于收口旧版但仍需追溯的参考材料，例如：

- [旧版 API 参考](./reference/api-reference.md)
- [旧版 Emby API 探索笔记](./reference/emby-api-guide.md)

`proposal/` 用于保存已经退场的治理/重构提案，例如：

- [API 目录重构提案](./proposal/api-directory-refactor.md)
- [前端设计系统治理提案](./proposal/design-system-governance.md)
- [system-architecture 文档拆分提案](./proposal/system-architecture-document-split.md)

`docs/archive/mvp/` 当前用于收口 MVP 阶段的历史资料，例如：

- [MVP 初始设计](./mvp/design.md)
- [MVP 历史任务清单](./mvp/tasks.md)

## 使用规则

- 需要追溯历史时再看。
- 归档文档如果与当前实现冲突，以 [系统架构](../system-architecture.md) 和 `docs/reference/` 为准。
