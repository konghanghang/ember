# 提案与设计

这里放“准备怎么做”的文档。它们可以指导实现，但不是当前系统的真相来源。

## 当前内容

- [Ember 项目成熟度改进路线提案](./project-maturity-improvement-roadmap.md)
- [计划文档盘点](./plan-inventory.md)
- [提案模板](./proposal-template.md)
- [`docs/plan/`](../plan/) - 进行中的功能规划与实施方案
- [`docs/archive/mvp/design.md`](../archive/mvp/design.md) - MVP 初始设计（历史资料，不代表当前实现）

2026-09-17 已归档 [支付与媒体状态问题修复计划](../archive/plan/media-subscription/open-issue-followup.md)：#21–#25 本地修复与逐项提交完成，API/Web 验证通过；真实 PostgreSQL、外部业务链路和发布未执行。

## 当前剩余重点

`docs/plan/` 经过整理后，当前主要剩余内容为：

- 7 份现行实施稿，115 私家车位第一期待验收，资源投稿前四阶段待验收、第五阶段兑换包待开发，其余 5 份待开发或待确认
- 功能方案模板与后续新增实施稿入口

2026-12-26 归档运营权限与审计、Telegram 配置归位、媒体库显示顺序、缺集分类与存量复核四份实施计划。详见[计划盘点 C 节](./plan-inventory.md#c-已完成的归档记录)，未完成的实机验证保留在[排障手册](../runbooks/deployment-troubleshooting.md#部署后专项验收)。

2026-12-13 归档四份架构计划，其中日志链路 traceId 的[实机验收](../runbooks/deployment-troubleshooting.md#traceid-实机验收)由排障手册跟踪，详见[计划盘点 C 节](./plan-inventory.md#c-已完成的归档记录)。

2026-12-09 取消并删除 Telegram 通知静音规则与站内通知中心两份待开发计划：现阶段通知统一走 Telegram Bot，暂无静音治理或站内留痕的实际需求。

2026-12-09 归档 [用户端播放记录与正在播放](../archive/plan/console-admin/user-playback-records.md)：代码、测试与参考文档已收口，真实 Emby 账号三项手工验收保留为验收边界。

2026-12-08 归档 5 份实施稿：随 `v2.6.0` 发布的 [Telegram Mini App（全站复用）](../archive/plan/bot-telegram/telegram-mini-app.md)与[Telegram 群管能力（网页入群验证、关键词回复与封禁管理）](../archive/plan/bot-telegram/telegram-group-moderation.md)、基于线上日志收口的 [Gateway 客户端兼容与转存策略](../archive/plan/architecture/gateway-client-compatibility.md)、阶段 1 播放数据面已落地的 [Emby–115 DirectPlay 总计划](../archive/plan/architecture/emby-115-direct-play-gateway.md)，以及全阶段部署并经 Infuse 首次冷转存实机验证的 [Gateway 115 直链冷启动耗时优化](../archive/plan/architecture/gateway-direct-play-latency-optimization.md)；原总计划阶段 2 运维欠账已拆出至 [115 直连播放运维与稳定性（阶段二）](../archive/plan/architecture/p115-direct-play-operations.md)，现已归档。

2026-12-02 归档随 `v2.5.2` 发布的 5 份实施稿：[Bot 入口引导、Deep-Link 一键绑定与快捷菜单面板](../archive/plan/bot-telegram/bot-onboarding-and-menu.md)、[Bot 用户自助查询、求片闭环与快捷续费](../archive/plan/bot-telegram/bot-user-self-service.md)、[Telegram Login Widget 一键登录](../archive/plan/access-auth/telegram-login.md)、[Bot 用户到期预警与保号临检提醒](../archive/plan/bot-telegram/bot-proactive-reminders.md)、[Bot 管理员移动端快捷运维与异常告警](../archive/plan/bot-telegram/bot-admin-mobile-ops.md)；设备风控自动检测侧继续由[设备风控自动化](../plan/console-admin/device-risk-automation.md)独立跟踪。

2026-12-01 归档三份代码与文档已收口并上线的计划：[Gateway 本地媒体源（硬盘优先）](../archive/plan/architecture/gateway-local-media-source.md)、[Gateway 只读路径优化](../archive/plan/architecture/gateway-read-path-optimization.md)、[分组观看保号](../archive/plan/billing-redemption/watch-activity-renewal.md)；线上播放与业务观察边界分别保留在现行 runbook 与 reference，不因归档改写为已实测通过。

2026-10-25 完成计划复核和四份归档：套餐权益、个人 115/Redis 的实施已收尾；起播许可和 SenPlayer 旧专项由客户端兼容主计划接替。未完成业务/外部验收分别保留在[权益升级手册](../runbooks/entitlements-upgrade.md)、[115 端到端参考](../reference/p115-playback-end-to-end-flow.md)和[客户端兼容主计划](../archive/plan/architecture/gateway-client-compatibility.md)，不因归档改写为通过。现行数量与逐项状态见[计划盘点](./plan-inventory.md#当前结论)。

[分组观看保号计划](../archive/plan/billing-redemption/watch-activity-renewal.md)的代码、专用 PostgreSQL 与管理员配置页面已验收，10 月 18 日保留权益起点修复已落地，并有 10 月 23 日包含该修复的历史部署记录；用户端页面、真实观看考核及远端权限同步交由[观看保号运行手册](../runbooks/watch-retention.md)继续观察。群签到只同步了此前置边界，整体仍待实施。

2026-09-16 已将 [GitHub 开放问题零迁移修复计划](../archive/plan/architecture/github-issue-remediation.md) 归档，代码与本地签名提交完成，按用户确认采用 fake 验收；真实 PostgreSQL、外部业务系统和发布不在本轮已完成证据内。此前已陆续归档 Gateway 媒体路径诊断、透明代理与 Web 访问控制、前端工程质量、115 Size 解耦等方案。2026-09-22 新增 [115 转存起播许可方案](../archive/plan/architecture/p115-transfer-playback-intent.md)，当时 `docs/plan/` 保留 9 份进行中、待验收或观察期实施稿与模板入口。

2026-09-29 [每日播放总结分步修复](../archive/plan/media-subscription/playback-summary-improvements.md) 五步本地实施完成并归档，当时实施稿保留 9 份。第一步批次存储、最新榜读取和时间展示通过本地检查及专用 PostgreSQL 验收；第二步收缩为基础发送反馈与测试；第三、四步完成统计口径、完整性、日期边界与说明修复。第五步通过 Go 非集成测试、关键 race、vet、build 和 SQLite 成本对比，仅落地媒体库回查去重，SQL 合并因收益不稳定暂缓。投递管理 / 补发已取消，真实 Emby / Telegram、浏览器与部署未执行；历史批次验证不扩大为本轮证据。

2026-08-31 已完成前端工程质量实施稿的代码、自动化验证和正式归档；真实浏览器验收未执行且未写成已通过，具体限制和剩余计划状态见 [计划文档盘点](./plan-inventory.md)。

同日 Gateway 透明代理与 Web 访问控制方案完成 v2.0.3 受控验收并按用户明确决定归档；各项实机证据、排除项和部署确认边界已保留在归档正文与稳定参考文档中。

Gateway 媒体路径诊断日志方案随后完成 v2.0.3 新格式日志回填并归档；实机暴露的 `Items/Latest` 路由误分类已转入 [GitHub Issue #8](https://github.com/konghanghang/ember/issues/8)，不再让完成态计划继续承担缺陷跟踪职责。

## 目录边界

放在 `docs/proposals/`：

- 文档治理、目录治理、流程治理提案
- 盘点清单、重构策略、收口方案
- 跨阶段决策文档，还没下沉到具体接口/页面/模型实施稿

放在 `docs/plan/`：

- 已明确到接口、模型、页面、路由、验收方式的实施稿
- 准备直接进入开发的功能方案

不该继续留在这两个目录：

- 已完成且只剩历史追溯价值：移入 `docs/archive/`
- 已稳定为现行规则或系统事实：提炼进 `docs/reference/`、`docs/runbooks/` 或 `docs/system-architecture.md`

## 兼容说明

- `docs/plan/` 仍保留原路径，因为现有协作流程和 AI 指令都依赖这个位置。
- 已完成的治理类提案会移入 `docs/archive/`，例如 [API 目录重构提案](../archive/proposal/api-directory-refactor.md)、[前端设计系统治理提案](../archive/proposal/design-system-governance.md)、[system-architecture 文档拆分提案](../archive/proposal/system-architecture-document-split.md)。

## 维护规则

- 提案一旦落地，稳定结论要提炼进 `docs/reference/` 或 `docs/runbooks/`。
- 提案如果已经完成或废弃，应移动到 `docs/archive/`，不要长期伪装成“现行文档”。
- 具体功能实现稿不要写在这里，放进 `docs/plan/` 并优先使用 [功能方案模板](../plan/plan-template.md)。
- 持续治理类文档如果已经不再指导决策，只剩历史记录，也要退出当前目录，不要长期占位。
