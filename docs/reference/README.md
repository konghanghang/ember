# 参考文档入口

这里放长期有效、应该被反复引用的稳定文档。它们描述的是规则、边界和事实，不是阶段性方案。

## 最短阅读路径

1. [系统架构](../system-architecture.md)
   - 想先看图了解组件与业务流程：看 [系统流程总览](./system-flow-overview.md)
2. [API 开发与目录规范](./api-development-conventions.md)
3. [项目治理经验](./project-governance-guide.md)
4. [Git 协作规范](./git-workflow-guide.md)
5. [归档治理规范](./archive-governance.md)
6. [`docs/plan/` 目录治理规范](./plan-directory-governance.md)
7. [API 响应规范](./api-response-standard.md)
8. 按任务进入对应参考或操作手册：
   - [配置参考](./configuration-reference.md)
   - [数据模型参考](./data-model-reference.md)
   - [API 端点目录](./api-endpoint-catalog.md)
   - [角色权限与操作审计](./role-permissions-and-audit.md)
   - [Emby 4.9.3.0 与 Playback Reporting API 合同](./playback-reporting-api-contract.md)
   - [Emby 4.9 系列播放代理 API 合同](./emby-playback-proxy-contract.md)
   - [Emby 4.9.3.0 会话列表 API 合同](./emby-sessions-api-contract.md)
   - [Emby Gateway 客户端兼容矩阵](./emby-client-compatibility-matrix.md)
   - [115 Cookie 直连播放端到端流程参考](./p115-playback-end-to-end-flow.md)
   - [115 账号绑定与扫码兼容合同](./p115-qrcode-binding-contract.md)
   - [115 Cookie 播放兼容合同](./p115-cookie-playback-contract.md)
   - [115 投稿分享接收合同](./p115-share-receive-contract.md)
   - [115 OpenAPI 直连、查重与秒传合同](./p115-direct-play-contract.md)
   - [测试策略](./testing-strategy.md)
   - [Web 信息架构参考](./web-information-architecture.md)
   - [Bot 架构参考](./bot-architecture-reference.md)
   - [Web 设计规范](./web-design-guide.md)
   - [前端构建优化规范](./web-build-optimization-guide.md)
   - [部署指南](../runbooks/deployment.md)
   - [测试指南](../runbooks/testing.md)

## 文档判断规则

- 当前系统怎么实现：看 [系统架构](../system-architecture.md)。
- 长期有效的开发约束：看 `docs/reference/`。
- 遇到治理、重构、目录收口、文档归档判断：看 [项目治理经验](./project-governance-guide.md)。
- 遇到 archive 分类、计划归档和索引同步问题：看 [归档治理规范](./archive-governance.md)。
- 遇到新计划文档该放在哪个目录的问题：看 [`docs/plan/` 目录治理规范](./plan-directory-governance.md)。
- 需要在 Ember 项目里使用多 agent 协作：看 [多 Agent 协作指南](./multi-agent-collaboration-guide.md)。
- 前端打包体积、共享依赖注册和 chunk 切分：看 [前端构建优化规范](./web-build-optimization-guide.md)。
- 某个功能准备怎么做：优先看 `docs/plan/`；新稿直接从 `docs/plan/plan-template.md` 起步。
- 历史方案和旧实现：只去 `docs/archive/` 追溯，不拿它当现行依据。

## 文档地图

- [项目治理经验](./project-governance-guide.md) - 结构治理、重构推进和文档收尾的稳定经验
- [Git 协作规范](./git-workflow-guide.md) - 分支命名、PR 合并和发布分支约束
- [归档治理规范](./archive-governance.md) - `docs/archive/` 的分类、收尾和索引同步规则
- [`docs/plan/` 目录治理规范](./plan-directory-governance.md) - 新计划文档的职责分类与落位规则
- [多 Agent 协作指南](./multi-agent-collaboration-guide.md) - 多 agent 任务拆分、职责边界与提问模板
- [配置参考](./configuration-reference.md) - 配置来源、优先级和边界
- [系统流程总览](./system-flow-overview.md) - 用 Mermaid 图说明组件关系、部署启动、认证、权益、支付、求片、播放网关、Bot 与定时任务等主要流程
- [数据模型参考](./data-model-reference.md) - 系统表结构、字段语义与关系说明
- [API 端点目录](./api-endpoint-catalog.md) - HTTP / Internal API 路由分组与用途总表
- [Emby 4.9.3.0 与 Playback Reporting API 合同](./playback-reporting-api-contract.md) - 播放排行榜依赖的 Emby / Playback Reporting 接口、字段、时间语义、兼容边界与固定版本出处
- [Emby 4.9 系列播放代理 API 合同](./emby-playback-proxy-contract.md) - 播放网关依赖的认证、PlaybackInfo、视频流、字幕、会话事件与身份边界
- [Emby 4.9.3.0 用户与条目路由合同补充](./emby-user-policy-and-item-route-contract.md) - 用户 Policy、密码接口与 Latest/Resume/Root 静态路由的固定版本边界
- [Emby 4.9.3.0 会话列表 API 合同](./emby-sessions-api-contract.md) - `GET /Sessions` 的字段、按用户归属过滤、错误语义与固定版本出处
- [Emby Gateway 客户端兼容矩阵](./emby-client-compatibility-matrix.md) - 多客户端 Token 载体、路径/query 大小写、响应保持、UA 观察与实机证据边界
- [115 Cookie 直连播放端到端流程参考](./p115-playback-end-to-end-flow.md) - 管理员账号、Token/PlaybackInfo、秒传、302/fallback/reject、数据边界、验证证据和已知问题的完整链路图
- [115 Cookie 播放兼容合同](./p115-cookie-playback-contract.md) - 尚无 OpenAPI AppID 时，Cookie Provider 的账号角色、查重、秒传加密、直链约束与验证边界
- [115 投稿分享接收合同](./p115-share-receive-contract.md) - 匿名查询、源账号接收、Symedia 整理与 Emby 入库的实测边界
- [115 OpenAPI 直连、查重与秒传合同](./p115-direct-play-contract.md) - 115 授权、Token 生命周期、SHA1 查重、跨账号秒传、Range challenge 与直链安全边界
- [测试策略](./testing-strategy.md) - 测试分层、回归边界与结果保留约定
- [API 开发与目录规范](./api-development-conventions.md) - `services/api` 的分层、依赖方向与稳定实现模式
- [API 响应规范](./api-response-standard.md) - 接口返回、字段命名和模型映射约定
- [Web 信息架构参考](./web-information-architecture.md) - 共享组件层、页面职责与路由归属
- [Bot 架构参考](./bot-architecture-reference.md) - Bot 端点、命令处理器、运行模式与通信边界
- [Web 设计规范](./web-design-guide.md) - 前端设计系统与实现约束
- [前端构建优化规范](./web-build-optimization-guide.md) - Web 体积、依赖注册和 chunk 切分约束

## 维护规则

- 改动涉及模型、服务边界、API 路由、前端结构、配置来源时，同步更新 [系统架构](../system-architecture.md)。
- 新增稳定规范时，不要塞进入口文档，直接落到对应 `docs/reference/` 文件。
- 只有“当前仍然有效”的内容才能放这里。
- 如果文档主要描述“准备怎么做”，那不是参考文档，应转去 `docs/proposals/` 或 `docs/plan/`。
