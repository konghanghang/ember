# 操作手册

这里放“怎么做”的文档，目标是让部署、测试、构建和联调可重复执行。

## 文档列表

- [观看保号配置与排障](./watch-retention.md) - 分组规则、考核调度、统计边界与权益恢复
- [Emby 账号安全加固与应急对账](./emby-security-hardening-and-reconciliation.md) - 登录页隐藏、反代按 IP 限流、Emby 与 `ember.users` 差集审计及 API Key 零中断轮换

- [部署指南](./deployment.md) - Docker 部署入口与最小启动路径
- [部署环境与配置](./deployment-environment.md) - 必填变量、迁移策略、管理员初始化
- [数据库 Migration Baseline](./database-migration-baseline.md) - baseline 生成、验证与旧迁移归档流程
- [部署排障](./deployment-troubleshooting.md) - 部署失败时的检查动作和恢复动作
- [Gateway 抓包与播放排查](./gateway-packet-capture.md) - 可跨机器复用的 SSH 采集、日志过滤、离线 HTTP/TLS 分析与历史样本
- [测试指南](./testing.md) - 测试入口与最短验证路径
- [集成测试手册](./integration-testing.md) - API 集成测试、未来 Web+API 联测与结果产物约定
- [手工测试清单](./manual-testing-checklist.md) - 按变更范围选跑的手工回归清单
- [测试排障](./testing-troubleshooting.md) - 编译、联调、集成测试常见阻塞
- [115 Cookie Provider 一次性只读合同验证](./p115-read-only-contract-check.md) - 不启动服务、不连接数据库的真实 115 脱敏验证流程
- [115 playback 保留式秒传合同验证](./p115-retained-transfer-contract-check.md) - 在专用目录秒传、复核、验证 playback Range 并保留文件
- [Stripe 支付测试指南](./stripe-payment-testing.md) - Stripe CLI、Cloudflared 与 ngrok 三种沙盒支付联调方式
- [Cloudflared 本地联调](./cloudflared-local-testing.md) - Telegram Webhook 本地联调
- [Docker 构建指南](./docker-build-guide.md) - 镜像构建与本地 build 使用方式
- [发布流程](./release-process.md) - `pre_release`、Tag 与 Draft Release 流程

## 维护规则

- 只写可执行步骤，不写抽象原则。
- 入口页负责导航，专项细节拆出去，不要再回到“大而全单文件”。
- 如果文档里的命令、路径、环境变量已经变了，必须立即更新；操作手册不能容忍“差不多”。
