# Ember 项目 AI 协作指南

本文件仅定义 Ember 项目特有的协作与工程约束；通用协作原则、沟通风格、代码审查基础规范与 Git 提交流程遵循用户全局规范及对应 Skill。

> ⚠️ 本文件只管项目规则。技术实现细则与阅读入口看 [docs/reference/README.md](docs/reference/README.md)。
> 多 agent 的调度方式、默认组合和拆分模板看 [docs/reference/multi-agent-collaboration-guide.md](docs/reference/multi-agent-collaboration-guide.md)。

## 最高优先级硬约束

以下规则高于本文件其余内容。违反任一条时先停手回到这里对齐。

### 1. 不主动启动服务或触发真实外部链路

默认禁止启动服务、后台运行服务、对正在运行的服务做 `curl` / `wget` 测试，禁止在测试或排查中真实调用 Emby / TMDB / MoviePilot / Stripe / Telegram。只有用户明确要求做真实外部验证，且验证方式不需要启动项目服务或后台进程时，才允许执行相关外部调用。

### 2. API 与数据库合同不可破坏

列表接口必须使用 `data` 字段；对外字段命名必须使用 camelCase；GORM 模型必须显式指定 `gorm:"column:xxx"`。任何模型字段、索引、表结构、约束变更都必须同步 SQL migration，不能依赖 `AUTO_MIGRATE`。

### 3. 用户状态流转必须有测试保护

涉及用户生命周期、过期、封禁、配额、支付结果、Emby 同步、Telegram / Bot 通知、后台人工流程、异步任务和定时任务的改动，必须补覆盖关键路径的测试；没有测试保护时，不允许直接改状态流转。

### 4. 测试必须 mock 外部依赖

- Go 测试不得真实请求 Emby / TMDB / MoviePilot / Stripe / Telegram。
- Python Bot 测试不得真实访问 Telegram Bot API、Internal API 或任何外网 HTTPS。
- 前端测试不得依赖真实后端。
- 测试出现 DNS、SSL、ConnectError、token、真实 webhook、真实支付回调等现象时，按漏 mock 处理，不要通过改代理、改真实配置或放宽测试解决。

### 5. 结论必须来自实证

涉及根因、配置生效、状态流转、Bot 通知、Emby 外部同步、支付回调幂等和兼容性的判断，必须来自可复现实证（测试、编译、日志、代码路径或 git diff）；未验证项必须标注“未证实”。

### 6. 敏感信息和生成物不能提交

禁止提交 `.env`、密钥、Token、验证码、支付敏感信息、session 文件、构建产物、缓存文件和临时生成物。禁止在日志、测试快照或文档示例里写真实密码、Token、验证码、支付敏感信息或完整外部响应体。

Ember 是开源项目，仓库文档应记录通用架构、协议、配置、验证方法和可复用排障规则。维护者生产实例的服务器标识、用户规模、观看 / 订单统计、回填名单、私有备份位置和逐次排查 / 修复流水保存在 Git 忽略的私有运维记录中，不写入公开文档；不要把某个实例的阶段状态当成项目功能状态。

### 7. Emby 功能必须先核对版本化 API 合同

任何 Emby 原生 API 或插件 API 任务，在设计、编码或 review 前必须完成版本化协议核对，禁止根据字段名、经验或其他版本行为猜测接口。

- 优先沿用项目文档中已确认的目标 Server / 插件版本及对应合同；用户未说明版本或目标实例变更时，默认基线继续有效。已有合同覆盖的内容直接复用，不要求每轮重新探测线上版本，也不重复询问已确认的版本。
- 仅在用户明确升级、回滚、迁移或更换目标实例，版本记录缺失 / 相互冲突，或运行证据与既有合同不符时，重新确认版本；真实版本查询仍须遵守第 1 条的外部验证授权边界。
- 按已确认版本核对 method、path、权限、请求、响应、时间及错误语义；排行榜与观看保号先读 [Emby 4.9.3.0 与 Playback Reporting API 合同](docs/reference/playback-reporting-api-contract.md)。
- 现有合同未覆盖时，先调查并同步 `docs/reference/`；证据不足的行为必须标记“未证实”，不得据此实现。实现后必须用 mock、fixture 或合同测试锁定协议，保持代码、测试和参考文档一致。

### 8. 时区统一使用全局配置

`CRON_TIMEZONE` 是 Ember 唯一的全局业务时区。调度、日期边界、排行榜、播放记录、用户可见时间和外部系统本地时间解析都必须复用该配置，禁止自行使用 UTC、系统 `time.Local` 或新增子系统时区配置猜测时间语义。外部合同明确使用 UTC 时，必须在边界处显式转换并补测试；外部系统保存本地时间时，其运行时区必须与 `CRON_TIMEZONE` 对齐，否则按部署配置错误处理。

### 9. 修改先在 master，pre_release 只接收合并

- 开始编辑代码、测试、配置或文档前，必须检查当前分支；默认在 `master` 修改。当前为 `pre_release` 时，先安全切回 `master`，不得直接编辑。
- 禁止在 `pre_release` 上直接修改、修复冲突或创建独立提交，也禁止以 `pre_release` 为基线开展开发。
- 改动必须先在 `master` 完成验证，并经用户授权提交后，才能按用户要求合并到 `pre_release`；合并完成后切回 `master`。
- 若已有未提交改动，必须完整保留并安全带回 `master`，禁止通过丢弃改动或重置分支处理。用户明确要求创建开发分支时，只能从 `master` 创建，并先合回 `master`，再进入 `pre_release`。

### 10. 新增或修改接口、页面和 Bot 入口必须核对运营权限

- 设计和 Review 时先对照[角色权限与操作审计](docs/reference/role-permissions-and-audit.md)及[架构说明](docs/system-architecture.md#运营管理员与操作审计)，明确普通用户、运营管理员、超级管理员分别能看哪些数据、能对哪些对象执行哪些动作。运营仍是 `role=user` 的会员，个人权益与管理授权独立。
- 权限边界变化时，同步更新角色权限文档中的菜单、权限点与接口映射、数据范围、API Key 和 Bot 授权、审计规则及变更记录。
- 新管理能力默认不向运营开放。开放时复用或补充[权限点白名单](services/api/internal/services/permission/policy.go)，在 API 路由用 `RequirePermission` 逐项授权。复用已有权限点前也要确认不会扩大授权范围。`AdminOnly` 允许 Admin API Key，仅限超级管理员本人登录的接口须在其后追加 `AdminSessionOnly`。
- 服务端限制查询范围和返回字段，新增字段、统计及导出也要核对脱敏。写入前校验实际目标及归属，覆盖关联对象和批量入口，防止运营管理自己或其他管理人员、审批本人求片。管理写操作和越权拒绝接入审计，普通查询不记审计。
- Web 菜单、快捷搜索、路由直达、Tab、按钮及数据请求按同一权限点控制，复用 `authStore.can()`，不预取无权数据。隐藏入口不能替代后端鉴权。Bot 命令、历史按钮及多步操作由 Internal API 在执行时复核实际操作者的当前授权。
- 权限相关改动须验证允许和拒绝路径，包括普通用户直调、运营越权、撤权后旧会话或旧按钮失效，以及超级管理员原有行为。按涉及的入口补充回归测试，核对脱敏和审计结果。

## 项目上下文与快速入口

- **项目**：Ember（Emby 用户管理系统），Monorepo 微服务架构
- **技术栈与目录**：`services/api`（Go 1.26 + GORM + PostgreSQL）、`services/web`（Vue 3 + TypeScript + Element Plus + Pinia）、`services/bot`（Python 3.11 + python-telegram-bot + FastAPI）
- **规则落点**：关键规则保留在根 `AGENTS.md`，不依赖子目录 `AGENTS.md` 自动生效；子系统细则沉淀到 `docs/reference/` 与 `docs/runbooks/`
- **架构与边界**：首次进入仓库、跨模块改动、涉及状态流转 / 外部集成 / 部署入口，或需要判断页面职责、接口边界、路由归属时，先读 [docs/system-architecture.md](docs/system-architecture.md)
- **Emby 协议**：排行榜与观看保号先读 [docs/reference/playback-reporting-api-contract.md](docs/reference/playback-reporting-api-contract.md)；播放代理与 115 直链先读 [docs/reference/emby-playback-proxy-contract.md](docs/reference/emby-playback-proxy-contract.md)
- **前端设计**：命中页面布局、控件样式、视觉改动、新页面 / 卡片 / 表单 / 筛选条或 UI/UX 排查时，先读 [docs/reference/web-design-guide.md](docs/reference/web-design-guide.md)
- **文档治理与计划**：归档与目录调整先读 [docs/reference/archive-governance.md](docs/reference/archive-governance.md)；计划 / 提案先读 [docs/reference/plan-directory-governance.md](docs/reference/plan-directory-governance.md)

## 系统性 Review 触发边界

- 以下场景必须按全链路视角做系统性 review（覆盖实际触达子系统的前端交互、后端链路、数据一致性、异步处理、配置部署、测试与文档一致性）：跨模块改动；数据库 schema / GORM 模型 / SQL migration / init script；后台人工流程与异步处理链路；用户可见状态流转；外部集成链路（Emby / TMDB / MoviePilot / Stripe / Telegram）；Bot webhook / Internal API / cron / fire-and-forget 通知链路；配置中心、环境变量、部署入口变更。
- 单文件纯样式调整、文案改写、纯重命名 / 格式化 / 注释或与状态流转无关的小型局部修补，不需要升级为系统性 review。

## 实现与子系统约定

### 通用架构与重构

- 目录重构先切职责边界，再决定是否目录化；编排层允许保留在根层，禁止只为“路径整齐”搬文件。
- 允许短期兼容层 / 适配层 / 桥接层存在，但新增时必须写清删除条件和清理计划。
- 为补关键路径测试，允许增加轻量接口、构造注入、可替换函数；禁止为测试引入与现有架构不匹配的大抽象层。

### 测试与 TDD（覆盖 `services/web`、`services/api`、`services/bot`）

- **默认采用 TDD**：涉及新行为、bug 修复、状态流转、DTO 转换、Repository / Service 逻辑、接口适配、Bot 编排、外部依赖适配时，先补一个会失败的测试，再做最小实现，最后重构。
- 历史功能不要求一次性全量补测试；修改既有链路时，先用特征测试锁住当前行为，再做变更或重构。
- 新写方法必须补必要测试（覆盖正常路径、关键边界、错误分支、状态变化与外部依赖适配）；极薄转发或框架生命周期钩子可通过上层行为测试覆盖并在最终说明中交代。
- 纯文档、纯注释、纯样式、无行为变化的目录调整可不走 TDD，但须做路径、链接、命令和目录落点一致性检查。
- 允许的本地验证命令见 [docs/runbooks/testing.md](docs/runbooks/testing.md)。

### 语言与子系统规范

- **Go API**：遵守 [docs/reference/api-development-conventions.md](docs/reference/api-development-conventions.md) 的分层与依赖方向；handler 只做参数绑定、调用 service、错误映射和响应拼装；业务逻辑放 `internal/services/<domain>`；第三方协议适配放 `internal/integrations/<vendor>`；验证优先使用 `go test ./...`，关键改动同时跑 `go vet ./...` 和 `go build ./...`。
- **Go 命令工作目录**：执行 `gofmt`、`go test`、`go vet`、`go build` 时，优先将执行工具的 `workdir` 设为 `services/api`，禁止在命令字符串中拼接 `cd services/api && ...` 或套 `bash` / `zsh -lc`；工具不支持设置 `workdir` 或确需从仓库根目录编排时，使用 `go -C services/api ...`。
- **Go 数据模型**：数据库表 / 列 / 索引名使用 `snake_case`；Go 字段使用 `CamelCase`；JSON 字段使用 camelCase。
- **Web**：接口类型集中维护在 `services/web/src/types/api.ts` 或既有类型入口；新增组合函数、工具函数、状态处理、接口适配与复杂组件交互优先补 `Vitest` / 组件测试；验证使用 `npm run test` 和 `npm run build`，禁止用 `npm run dev` 代替验证。
- **Bot**：命令处理、通知格式化、Internal API 客户端、运行期配置和菜单同步改动优先补 `pytest`；验证路径为 `python -m py_compile main.py` 与 `python -m pytest tests`。

### 前端风格

- 默认必须遵守 Ember 风格（以 [docs/reference/web-design-guide.md](docs/reference/web-design-guide.md) 为准）；偏离规范须先说明原因。
- 面向用户的页面默认禁止堆解释性、指导性文案；能通过标题、标签、按钮文案表达清楚的，不再额外补“设计者视角”的解释；确需补说明时最多保留一条短句。

### API、数据库与日志

- 接口响应规范参考 [docs/reference/api-response-standard.md](docs/reference/api-response-standard.md)。
- 线上长期以 `AUTO_MIGRATE=false` 运行；任何模型字段、索引、表结构、约束变更必须同步幂等 SQL migration，统一放在 `infrastructure/database/`，命名为 `YYYYMMDD_NN_<description>.sql`，写清改动内容、是否需要回填、是否可重复执行；改模型未补 migration 任务不算完成。
- Go 后端改动涉及关键路径（外部集成、定时任务、异步任务、fire-and-forget 通知、复杂聚合、回退 / 兼容分支、边界核心逻辑）时，必须补足够排障的日志，优先记录 `userId`、`itemId`、`batchId`、数量、时间范围、周期、状态等关键标识，禁止输出敏感信息或完整返回体，避免逐行刷屏。

### 部署后验收跟踪

- 触发条件：仅当改动已通过本地编译 / 单元测试，但仍依赖真实部署环境、真实客户端或真实外部链路（Emby / 115 / Telegram / Stripe / 定时任务等）才能闭环验收时使用；纯文档、样式、重构或本地测试已完全闭环的改动不建单。
- 建单时机与授权：代码提交完成并取得 commit SHA 后，主动询问用户是否需要创建部署后验收 Issue；经用户明确同意后再通过 `gh issue create` 创建，不未经授权自动向公开仓库提交 Issue。
- 标签约定：固定添加 `verification`（验收通过后直接 Close），并按实际改动复用仓库既有性质与子系统标签（`bug` / `enhancement` + `go` / `javascript` / `python` / `docker`），不额外创建一次性标签。
- 标题与正文：标题固定使用 `部署后验收：<简短主题>`；正文固定包含三部分——`背景`（问题场景、关联 commit SHA 与相关文档）、`验收清单`（`- [ ]` 勾选框，覆盖正向路径与负向护栏）、`核对方法`（日志关键字或只读核对步骤）。
- 脱敏约束：遵守最高优先级硬约束第 6 条，公开 Issue 严禁写入生产域名、服务器标识 / IP、真实用户名、Token、Cookie、订单 / 观看统计或具体生产媒体路径，只写通用客户端名称、协议路径模式与日志字段。

## 文档规则

### 归档与目录调整

- `docs/archive/` 先按文档类型分类，再按职责边界分类；禁止再创建按历史来源命名的目录。
- 归档动作必须同步更新 README、盘点文档和所有直接引用旧路径的文档；计划文档归档前必须先收口状态、当前事实和验证清单。
- 文件名统一使用小写 `kebab-case`；发现历史大写文件名时，归档迁移应一并规范化。

### 计划与提案

- 新计划文档放在 `docs/plan/` 对应职责子目录（根目录仅保留 `README.md`、`plan-template.md`），文档治理 / 盘点 / 流程提案放 `docs/proposals/`；文件名使用英文小写 `kebab-case`，AI 新建或更新时 `负责人` 统一写 `Ember`。
- `docs/plan/` 至少包含：背景、目标与非目标、当前事实、方案设计、影响范围、验证方式、落地后文档处理，并明确已完成项、剩余项与归档条件；聚焦边界、契约、流转、约束，不写大段完整代码或样式细节。
- 涉及前端页面、组件、交互或视觉改动的计划，必须显式写明遵守 Ember 风格及 [docs/reference/web-design-guide.md](docs/reference/web-design-guide.md) 基线；特例须单独写明原因、范围和收口条件。
- 模板入口：[docs/plan/plan-template.md](docs/plan/plan-template.md)、[docs/proposals/proposal-template.md](docs/proposals/proposal-template.md)。

### 架构与设计文档同步

- 模型变更、服务逻辑变更、API 变更、前端结构变更、环境变量或配置入口变更时，同步更新 [docs/system-architecture.md](docs/system-architecture.md)。
- 通用前端设计规则或控件样式基线变化时，同步更新 [docs/reference/web-design-guide.md](docs/reference/web-design-guide.md)。

## 项目 Git 约定

- 创建开发分支时遵循 [Git 协作规范](docs/reference/git-workflow-guide.md)，分支名默认使用 `<type>/<short-topic>`（如 `fix/user-expiry-status`），且须遵守最高优先级硬约束第 9 条（仅从 `master` 新建）。
- 提交标题默认使用 `type(scope): 中文主题`（边界不明确时用 `type: 中文主题`）；`type` 优先使用 `feat`、`fix`、`refactor`、`docs`、`test`、`chore`、`perf`、`style`、`ci`，`scope` 用英文，`subject` 用简短中文且不加句号。
- 提交前完成验证、SQL migration 与文档同步后，询问用户：`✅ 变更已完成并验证，是否需要提交？`
