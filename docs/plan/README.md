# 功能方案

这里放具体功能或模块的实现方案。默认要求是：写到足够让另一个工程师直接开做，但不要把文档写成源码替代品。

## 什么时候放这里

- 新功能设计
- 重要功能重构方案
- 需要明确接口、数据结构、行为边界的实施稿

## 目录规则

`docs/plan/` 根目录只保留入口和模板：

- `README.md`
- `plan-template.md`

新增计划文档默认按职责边界落位，不再平铺在根目录。

当前标准目录为：

- `docs/plan/access-auth/`
- `docs/plan/billing-redemption/`
- `docs/plan/media-subscription/`
- `docs/plan/bot-telegram/`
- `docs/plan/console-admin/`
- `docs/plan/architecture/`

具体归类规则见 [docs/reference/plan-directory-governance.md](../reference/plan-directory-governance.md)。

## 不该放这里的内容

- 文档治理、盘点、重构策略：放 `docs/proposals/`
- 已完成或废弃的旧方案：移到 `docs/archive/`
- 稳定规则或现行事实：提炼到 `docs/reference/` 或 `docs/system-architecture.md`

截至 2026-12-27，`docs/plan/` 共 9 份现行实施稿，115 私家车位第一期、115 账号绑定四阶段、资源投稿五阶段及 Telegram 公开群入群前验证待实机验收，其余 5 份待开发或待确认。实施归档与外部验收分开记录，未验证事项由现行计划、运行手册或参考文档跟踪。

- [自助注册人数上限](./access-auth/registration-user-capacity.md)（待开发）
- [115 账号扫码绑定](./architecture/p115-qrcode-account-binding.md)（四阶段离线开发完成。扫码和手动输入共用验证、换号确认、目录核实和自动启用规则，部署后按[实机清单](../runbooks/deployment-troubleshooting.md#115-账号绑定)验收）
- [115 共享车位](./architecture/p115-shared-seats.md)（第一期部署基础检查通过，待[真实车队验收及 14 天观察](../runbooks/deployment-troubleshooting.md#115-私家车位)。两种播放模式均可参与，车主资格按分组授权、默认关闭，按用户保留车队关系，乘客各占一路。第二期公共池与奖励待复核）
- [群签到与双途径保号](./bot-telegram/group-checkin-retention.md)（产品规则已确认，整体待实施；正文已同步 10 月 18 日观看保号起点边界，首次日期持久化、签到、迁移与双条件考核尚未实现）
- [Telegram 公开群入群前验证](./bot-telegram/public-group-join-request-verification.md)（本地实现完成，待测试群验收。保留公开群地址，收到申请时私聊验证，直接入群沿用群内验证）
- [Emby 策略同步任务列表](./console-admin/emby-policy-sync-task-list.md)（草稿待确认；计费中心只读任务列表，实施时一并确定任务表清理规则）
- [设备风控自动化](./console-admin/device-risk-automation.md)（待开发）
- [媒体去重与质量治理](./media-subscription/media-dedupe-and-quality-governance.md)（待开发）
- [用户资源投稿与积分兑换隐藏库](./media-subscription/resource-submission-and-hidden-library-points.md)（已实现投稿、转存、积分、兑换包、授权回收和 Bot 通知。[外部接收样本](../reference/p115-share-receive-contract.md)与产品验收分开记录，待真实环境验证）

最近已完成归档的实施稿包括：

- [运营管理员与管理操作审计](../archive/plan/console-admin/operator-permissions-and-audit.md)（2026-12-26，任免、菜单与脱敏、旧会话失权及审计已实测。[剩余验收](../runbooks/deployment-troubleshooting.md#运营管理员与操作审计)）
- [Telegram 配置按职责重新归位](../archive/plan/console-admin/telegram-settings-regroup.md)（2026-12-26，浏览器已核对设置归属、搜索和只读刷新。[剩余验收](../runbooks/deployment-troubleshooting.md#telegram-配置归位)）
- [媒体库显示顺序](../archive/plan/media-subscription/emby-library-view-order.md)（2026-12-26，两类建号请求均已关联默认顺序写入，服务端配置与视图抽样一致。[剩余验收](../runbooks/deployment-troubleshooting.md#媒体库显示顺序)）
- [缺集分类与存量工单复核](../archive/plan/media-subscription/media-gap-classification-and-reconciliation.md)（2026-12-26，存量分类、人工确认记录及连续扫描结果已核对。[剩余验收](../runbooks/deployment-troubleshooting.md#缺集分类与存量工单复核)）
- [日志链路 traceId](../archive/plan/architecture/request-trace-id.md)（2026-12-13，第 1–9 批已部署，四项[实机验收](../runbooks/deployment-troubleshooting.md#traceid-实机验收)由排障手册跟踪）
- [管理员多播放账号与套餐分组绑定](../archive/plan/architecture/p115-admin-playback-accounts.md)（2026-12-13，v2.7.0 已发布，存量回填与共享账号合计并发已有证据。双账号改绑、并发隔离与停用回退见[端到端参考 §12.1](../reference/p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单)）
- [115 直连播放运维与稳定性（阶段二）](../archive/plan/architecture/p115-direct-play-operations.md)（2026-12-13，v2.6.3 已发布，任务查询、容量清理及告警分发已有运行记录。清理范围、管理端展示和消息送达见[端到端参考 §12.2](../reference/p115-playback-end-to-end-flow.md#122-直连运维验收)）
- [运行期配置缓存演进](../archive/plan/architecture/runtime-settings-cache-evolution.md)（2026-12-13，观察结束，现有负载下未见持续的配置查询热点。保留现有缓存，重新评估条件见[配置参考](../reference/configuration-reference.md)）
- [用户端播放记录与正在播放](../archive/plan/console-admin/user-playback-records.md)（2026-12-09：`/console/my-playback` 正在播放与个人播放历史、共享 5 秒会话缓存、画像入口调整的代码、测试与参考文档收口；真实 Emby 账号三项手工验收保留为验收边界）
- [Gateway 115 直链冷启动耗时优化](../archive/plan/architecture/gateway-direct-play-latency-optimization.md)（2026-12-08：阶段一、二、三及阶段三补项 Infuse 显式起播意图预热均已部署并经实机验证收口归档）
- [Emby–115 DirectPlay 总计划](../archive/plan/architecture/emby-115-direct-play-gateway.md)（2026-12-08：阶段 1 播放数据面主体收口归档，阶段 2 运维能力拆出至 [115 直连播放运维与稳定性（阶段二）](../archive/plan/architecture/p115-direct-play-operations.md)，现已归档）
- [Gateway 客户端兼容与转存策略](../archive/plan/architecture/gateway-client-compatibility.md)（2026-12-08：基于线上日志收口归档，未逐项抓包与客户端直连 CDN 体验保留为未验边界；Infuse 显式起播意图预热已随[冷启动优化计划](../archive/plan/architecture/gateway-direct-play-latency-optimization.md)部署并验证归档）
- [Telegram 群管能力（网页入群验证、关键词回复与封禁管理）](../archive/plan/bot-telegram/telegram-group-moderation.md)（2026-12-08：代码、迁移、单测与架构/配置文档收口并随 `v2.6.0` 发布；测试群端到端手工联调保留为验收边界）
- [Telegram Mini App（全站复用）](../archive/plan/bot-telegram/telegram-mini-app.md)（2026-12-08：代码、单测、参考文档与部署说明收口并随 `v2.6.0` 发布）
- [Bot 入口引导、Deep-Link 一键绑定与快捷菜单面板](../archive/plan/bot-telegram/bot-onboarding-and-menu.md)（2026-12-02：代码、单测与参考文档收口并随 `v2.5.2` 发布）
- [Bot 用户自助查询、求片闭环与快捷续费](../archive/plan/bot-telegram/bot-user-self-service.md)（2026-12-02：代码、单测与参考文档收口并随 `v2.5.2` 发布）
- [Telegram Login Widget 一键登录](../archive/plan/access-auth/telegram-login.md)（2026-12-02：代码、单测、参考文档与部署说明收口并随 `v2.5.2` 发布）
- [Bot 用户到期预警与保号临检提醒](../archive/plan/bot-telegram/bot-proactive-reminders.md)（2026-12-02：代码、迁移、单测与参考文档收口并随 `v2.5.2` 发布）
- [Bot 管理员移动端快捷运维与异常告警](../archive/plan/bot-telegram/bot-admin-mobile-ops.md)（2026-12-02：代码、单测与参考文档收口并随 `v2.5.2` 发布；设备风控自动检测侧仍由[设备风控自动化](./console-admin/device-risk-automation.md)独立跟踪）

- [Gateway 本地媒体源（硬盘优先）](../archive/plan/architecture/gateway-local-media-source.md)（2026-12-01：代码、单测与部署文档收口并随 `v2.5.1` 上线；挂载目录后的真实播放验收由[部署指南](../runbooks/deployment.md)与现行参考承接）
- [Gateway 只读路径优化](../archive/plan/architecture/gateway-read-path-optimization.md)（2026-12-01：失败退避、专用连接池与图片缓存收口并随 `v2.5.0` 上线；真实流量收益观测由现行参考承接）
- [分组观看保号](../archive/plan/billing-redemption/watch-activity-renewal.md)（2026-12-01：代码、迁移、专用 PostgreSQL 与管理端复验收口并上线；线上观察由[观看保号运行手册](../runbooks/watch-retention.md)承接）

- [套餐与分组权益改版](../archive/plan/billing-redemption/plan-group-entitlements.md)（2026-10-25：实施与本地/沙盒验收收尾；剩余业务验收和种子用户迁组状态由[升级手册](../runbooks/entitlements-upgrade.md)维护）
- [115 个人账号与 Redis 配额](../archive/plan/architecture/p115-personal-account-routing-and-redis-quotas.md)（2026-10-25：四阶段实施与数据库专项完成；真实个人 Cookie/Redis/配额验收留在[端到端参考](../reference/p115-playback-end-to-end-flow.md)）
- [115 新增转存起播许可](../archive/plan/architecture/p115-transfer-playback-intent.md)（2026-10-25：实施完成，剩余取证由客户端兼容主计划接替，未标为真实验收通过）
- [SenPlayer 原文件播放兼容](../archive/plan/architecture/senplayer-original-stream-compatibility.md)（2026-10-25：适配已实现，剩余 302/CDN/字幕等分项由客户端兼容主计划接替）
- [每日播放总结分步修复](../archive/plan/media-subscription/playback-summary-improvements.md)（2026-09-29：五步本地实施完成；回查去重已落地，SQL 合并经成本评估暂缓，真实 Emby / Telegram 与部署未执行）
- [支付与媒体状态问题修复计划](../archive/plan/media-subscription/open-issue-followup.md)（2026-09-17：#21–#25 已修复并逐项本地提交；真实 PostgreSQL/外部验证未执行）
- [GitHub 开放问题零迁移修复计划](../archive/plan/architecture/github-issue-remediation.md)（2026-09-16：9 项修复、2 项已有修复验收；用户确认 fake 验收，真实 PostgreSQL 未执行）
- `architecture/gateway-media-path-diagnostics.md` → `docs/archive/plan/architecture/gateway-media-path-diagnostics.md`
- `architecture/ember-gateway-transparent-proxy-and-web-access.md` → `docs/archive/plan/architecture/ember-gateway-transparent-proxy-and-web-access.md`
- `architecture/web-frontend-quality-improvement.md` → `docs/archive/plan/architecture/web-frontend-quality-improvement.md`
- `architecture/p115-path-resolution-without-emby-size.md` → `docs/archive/plan/architecture/p115-path-resolution-without-emby-size.md`
- `console-admin/web-layout-design-improvement.md` → `docs/archive/plan/console-admin/web-layout-design-improvement.md`
- `media-subscription/subscription-manual-moviepilot-dispatch.md` → `docs/archive/plan/media-subscription/subscription-manual-moviepilot-dispatch.md`
- `architecture/project-wide-log-level.md` → `docs/archive/plan/architecture/project-wide-log-level.md`
- `access-auth/admin-api-key.md` → `docs/archive/plan/access-auth/admin-api-key.md`
- `architecture/settings-key-cache.md` → `docs/archive/plan/architecture/settings-key-cache.md`
- `console-admin/plan-group-media-library-deferred-sync.md` → `docs/archive/plan/console-admin/plan-group-media-library-deferred-sync.md`
- `media-subscription/playback-ranking-library-allowlist.md` → `docs/archive/plan/media-subscription/playback-ranking-library-allowlist.md`
- `media-subscription/subscription-plan-group-auto-approval.md` → `docs/archive/plan/media-subscription/subscription-plan-group-auto-approval.md`
- `media-subscription/user-media-library-management.md` → `docs/archive/plan/media-subscription/user-media-library-management.md`
- `console-admin/console-overview-account-layout-redesign.md` → `docs/archive/plan/console-admin/console-overview-account-layout-redesign.md`
- `bot-telegram/subscription-admin-message-sync.md` → `docs/archive/plan/bot-telegram/subscription-admin-message-sync.md`
- `architecture/oss-deployment-experience.md` → `docs/archive/plan/architecture/oss-deployment-experience.md`
- `architecture/database-migration-auto-apply.md` → `docs/archive/plan/architecture/database-migration-auto-apply.md`
- `console-admin/admin-emby-binding.md` → `docs/archive/plan/console-admin/admin-emby-binding.md`
- `architecture/baseline-fresh-install-rewrite.md` → `docs/archive/plan/architecture/baseline-fresh-install-rewrite.md`
- `architecture/system-architecture-document-split.md` → `docs/archive/plan/architecture/system-architecture-document-split.md`

## 模板

- [功能方案模板](./plan-template.md)

## 编写标准

- 讲清目标、非目标、影响面和验收方式
- 写清接口、数据结构、用户可见行为
- 不贴大段实现代码
- 不写“先这样后面再说”的空话
- 新文档创建前，先判断主链路属于哪个职责目录；不要默认直接放在 `docs/plan/` 根目录
