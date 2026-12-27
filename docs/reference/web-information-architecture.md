# Ember Web 信息架构参考

> 本文档承接 Ember Web 端当前的信息架构、共享组件层边界、路由归属与关键页面职责。
> 视觉与交互规范以 [Web 设计规范](./web-design-guide.md) 为准；本文件只记录当前实现边界与页面职责。

## 1. Web 共享组件层

`services/web/src/components/ember/` 是当前 Web 端的 Ember 基础组件层，职责是把后台与控制台高频重复的 UI 骨架收口为稳定契约，而不是把业务逻辑搬进组件。

- `layout/`
  - `EmberPageHeaderCard`：统一页面标题、说明、统计 badge、右侧 actions slot；中心页容器承载唯一页头和分段导航，嵌入子页通过 `hideTitle` 隐藏重复标题并保留统计与操作
  - `EmberFilterPanel`：统一筛选区容器、字段区布局、按钮区对齐
  - `EmberSegmentTabs`：统一页内单选分段切换，当前以 `radiogroup / radio` 语义提供共享键盘交互约定，但不默认承诺 `tabpanel` 语义
- `filters/`
  - `EmberSearchInput`、`EmberSelectField`、`EmberDateField`、`EmberDateRangeField`
  - 负责筛选字段的 Ember 风格外观与交互基线，消费共享 field token，不承载页面查询逻辑
- `data-display/`
  - `EmberTableCard`：统一表格容器、可选标题头、表头样式和分页区
  - `EmberMetricCard`：统一简单统计卡基线
- `forms/`
  - `EmberFormDialog`：统一弹窗表单容器和 footer 区域
- `feedback/`
  - `EmberEmptyStateCard`：统一中性 / 风险态空状态容器和可选动作区
- `components/common/`
  - `ProjectSourceLink`：展示 GitHub 仓库入口与可选当前前端构建短 commit hash；首页 Navbar 只展示源码入口，控制台 Sidebar 展示低干扰 build 信息，不承载业务状态
  - `BrandMark`：品牌图形 + 字标，首页导航与控制台侧边栏共用
- 控制台外框（`views/console/Layout.vue` + `components/console/`）
  - 导航数据单一来源 `constants/consoleNavigation.ts`：分区（我的 / 管理）、分组、条目、中心页子 tab 快捷项，以及按身份过滤和最长前缀匹配
  - `Sidebar`：超级管理员和运营管理员可在“我的 / 管理”间切换，普通用户只有“我的”
  - `TopBar`：面包屑（分区 › 父级页面）、页面标题、快速跳转入口、账号菜单
  - `CommandPalette`：`Ctrl / ⌘ + K` 快速跳转，候选来自导航数据源
- 首页（`views/HomeView.vue` + `components/home/`）
  - `HeroSection`：组合银幕、放映厅与入口，并把入座事件联动到银幕（点亮海报、按入座比例调亮）
  - `HomeScreen`：抽象海报墙慢推镜头 + 压暗层，标题通过插槽放在银幕上；暴露 `lightPoster()`
  - `SeatingHall`：四排座椅与入座动画，定时派人入座、坐满后清场；页面不可见时跳过派人，卸载时清理计时器，减少动态效果时不启动计时器
  - `HomeEntry`：注册 / 登录入口（已登录时换成进入控制台），读取注册模式显示说明，读取失败不显示
  - `screening.ts`：座位布局、空座选择、行走时长、银幕亮度等纯逻辑
  - 注册页读取 `?code=` 预填兑换码（可用于管理员分享的邀请链接），提交时仍按原流程校验

当前已接入这套基础组件的后台页面包括：

- 列表/表单类页面：
  - `services/web/src/views/admin/UsersView.vue`
  - `services/web/src/views/admin/PaymentsView.vue`
  - `services/web/src/views/admin/PlaybackHistoryView.vue`
  - `services/web/src/views/admin/RedemptionCodesView.vue`
  - `services/web/src/views/admin/RedemptionHistoryView.vue`
  - `services/web/src/views/admin/UserPlaybackProfilesView.vue`
  - `services/web/src/views/admin/PlansView.vue`
  - `services/web/src/views/admin/PlanGroupsView.vue`（用户分组 / 权益模板主入口）
  - `services/web/src/views/admin/DevicesView.vue`
  - `services/web/src/views/admin/MediaGapsView.vue`
- 容器型中心页：
  - `services/web/src/views/admin/UserCenterView.vue`
  - `services/web/src/views/admin/PaymentCenterView.vue`
  - `services/web/src/views/admin/PlaybackCenterView.vue`
  - `services/web/src/views/admin/SettingsView.vue`
  - `services/web/src/views/admin/SessionsView.vue`
  - `services/web/src/views/admin/MediaQualityView.vue`
  - `services/web/src/views/admin/P115AccountsView.vue`

当前已接入这套基础组件的控制台页面与区块包括：

- `services/web/src/views/console/AccountCenterView.vue`（含嵌入的 `services/web/src/components/account/P115AccountSection.vue`）
- `services/web/src/views/console/ProfileAnalyticsView.vue`
- `services/web/src/views/console/SubscriptionsView.vue`
- `services/web/src/views/console/NewSubscriptionView.vue`
- `services/web/src/views/console/RenewalCenterView.vue`
- `services/web/src/views/console/DashboardView.vue`
- `services/web/src/views/console/RankingsView.vue`

边界约束：

- 页面 view 继续保留接口调用、路由状态、筛选参数、弹窗状态和数据编排
- Ember 基础组件只承载稳定 UI 契约，不侵入 store 和 API 请求
- 强业务、强视觉特例页面仍允许保留页面内实现，例如 `services/web/src/views/console/TVCalendarView.vue`

## 2. 前端架构

### 2.1 状态管理（Pinia）

- `store/auth.ts`：Token 持久化；`role / passwordResetRequired` 只接受登录响应或 `/profile` 返回的服务端事实，不再从 localStorage 恢复
  - State: `token`, `role`, `passwordResetRequired`, `protectionConfig`, `crossTabSyncEnabled`
  - Computed: `isAuthenticated`, `isAdmin`, `isUser`, `isOperator`
  - Actions: `login`, `register`, `logout`, `setAuth`, `setSessionFromProfile`, `clearAuth`, `restoreAuth`, `initCrossTabSync`, `loadProtectionConfig`
- `store/user.ts` 的 `profile` 提供 `isOperator` 和 `permissions`。运营仍满足 `isUser`，仅超级管理员满足 `isAdmin`。`authStore.can(permission)` 对超级管理员放行，对运营逐项检查权限列表。

### 2.2 API 层

- `api/request.ts` — 基础配置：baseURL=/api/v1, Bearer token 自动注入；普通接口 401 单例化收口为“清本地登录态 + 跳 `/login?redirect=`”；`/login` 和 `/logout` 走专门分支，不混入“登录过期”逻辑
- 受保护路由首次加载 profile 遇到网络/5xx 时进入现有登录页的 `recovery=profile` 展示态，保留 token 和合法 redirect；重试成功后重新走角色/强制改密守卫，401 则清理身份。恢复态复用 `EmberEmptyStateCard` 和单一请求错误提示，不新增页面；已有 profile 的会话不能被伪造 recovery query 强制显示故障
- `api/auth.ts` — login, getLoginProtectionConfig, register, getRegistrationMode, sendEmailCode, sendResetCode, resetPasswordByCode
- `api/user.ts` — redeem, redemptions, tmdb
- `api/admin.ts` — 管理后台全部接口（users, codes, settings, subscriptions, plans, payments, sessions, devices, rankings, p115-accounts）
- `api/console.ts` — 统一认证路由（profile, subscriptions, payments, rankings, media, emby, telegram, media-libraries；账号中心邮箱变更走 `sendEmailChangeCode(newEmail)` + `updateEmail(newEmail, code)` 两步流，旧 `updateProfile` 已下线）

### 2.3 路由守卫

- 未认证 → 重定向 `/login`（带 redirect 参数）
- `redirect` 仅接受站内已解析路由：必须以 `/` 开头、不能以 `//` 开头、不能落到 `not-found`
- 已认证但本地尚无 profile → 先调用 `/profile` 同步服务端 `role / passwordResetRequired`，再做角色守卫与强制改密跳转
- 角色不匹配 → 重定向 `/console/dashboard` 并提示“当前账号无权访问该页面”
- 守卫遍历 `to.matched` 收集 `requiresAuth / role`，不再只看最后一层 `meta`
- 多标签页登录态通过 `storage` 事件同步：其他窗口登出后，当前窗口会清空本地状态并跳回登录页
- `role: 'admin'` 的路由默认仅限超级管理员，声明 `meta.permission` 后允许持有该权限的运营进入。侧栏、快捷搜索、直达路由、Tab、按钮和数据请求均按权限过滤，计费中心的无权 Tab 回落到首个可用项，整个播放中心仅超级管理员可进入。
- 收到 `403 permission_denied` 时刷新身份并重新判断页面权限。`TARGET_PROTECTED` 只表示本次操作的目标受保护。详见[运营管理员与操作审计](../system-architecture.md#运营管理员与操作审计)。

### 2.4 设计系统

- **CSS 类**：`panel-clean`（卡片）, `input-ember`（输入框）, `btn-ember`（按钮）
- **颜色**：ember 色系（丝绒红 `#B3141D`）+ 暖灰中性色板（覆盖 Tailwind `gray` / `slate`）
- **布局**：Tailwind 响应式 grid + Element Plus 组件
- **图标**：`@element-plus/icons-vue`
- **构建元信息**：`utils/buildInfo.ts` 统一消费 `VITE_GIT_COMMIT_SHA`、`VITE_GITHUB_REPOSITORY`、`VITE_GITHUB_REPOSITORY_URL`，缺失 hash 时降级展示 `dev`

## 3. 页面与路由职责

### 3.1 Dashboard 双态设计

用户面板根据 `isExpired` computed 做渐进式降级：
- **活跃态**：绿色 banner + 媒体统计 + 续费中心入口
- **过期态**：橙色警告 banner + 明显的“立即续费”入口 + 媒体统计灰化
- **定位**：Dashboard 只负责账户概览，不再承载兑换码输入和续费历史

### 3.2 续费中心

- 路由：`/console/renewal`（user）
- 兼容路由：`/console/pricing` → 重定向到 `/console/renewal`
- 视图：`views/console/RenewalCenterView.vue`
- 页面结构：
  - 当前会员状态
  - 续费方式 Tab
    - 在线购买（Stripe Checkout）
    - 兑换码续期
  - 支付记录 + 兑换记录
- 目标：把“在线支付”和“兑换码续期”统一到同一续费心智下，而不是分散在 Dashboard 和独立价格页中

### 3.2.1 管理端用户中心

- 路由：`/console/users`（`user.read`）
- 可按普通用户、运营管理员、超级管理员筛选。超级管理员在“更多操作”任免运营，撤销时留意独立的 Telegram 审批授权。
- 运营只能按用户名搜索，查看脱敏资料。账号操作仅限普通用户，切换账号状态或 Emby 访问必须填写原因，不能编辑资料或调整权益。
- 视图：`views/admin/UserCenterView.vue`
- 子视图：`views/admin/UsersView.vue`
- 容器统一承载“用户中心”页头，用户管理子视图以嵌入模式复用原有统计、操作、筛选和数据主体
- 主筛选区显示关键词、Emby 状态、当前分组、持有权益组；“更多筛选”收纳到期晚于，折叠时显示其已选数量。持有权益组只查询永久或未到期权益，允许查找非当前组的权益；两个分组条件同时选择时取交集，重置清空全部条件并回到第一页。
- 历史媒体库同步仍以所选“当前分组”为范围，不按持有权益组或列表的其他条件缩小同步范围。

### 3.2.2 管理操作审计

仅超级管理员可进入 `/console/operation-logs`（`views/admin/OperationLogsView.vue`）。页面只读，支持按操作者、目标、动作、结果和日期筛选，展示[审计记录](./data-model-reference.md#211-adminoperationlog)。

### 3.2.3 运营的订阅、群管和缺集入口

- `/console/subscriptions` 保留个人订阅，运营可查看全部订阅，不能审批或代为下发本人的求片。
- `/console/telegram-moderation` 开放关键词维护、入群验证记录、封禁列表和解封，群组配置仅限超级管理员。验证记录区分入群申请与直接入群，人工审批仍在 Telegram 进行。
- `/console/media-gaps` 开放查询、指定剧集扫描、聚合卡片重新扫描、搜索、下发、忽略和单条恢复。运营不能全库扫描、存量专用重试、批量处理或删除。全库、指定剧集和重扫共用 400px 自适应 `EmberFormDialog`，任务运行时禁用扫描入口。

### 3.3 管理端兑换码与兑换记录

- 主入口：计费中心 `/console/billing`。运营可查看、复制及单张或批量生成兑换码，不能编辑或删除。兑换记录默认分页显示全部，支持用户名模糊查询和兑换码精确查询。
- 分段与视图：
  - `codes`（兑换码）：`views/admin/RedemptionCodesView.vue`，管理注册/续期兑换码
  - `history`（兑换记录）：`views/admin/RedemptionHistoryView.vue`
- 旧链接保留为书签兼容入口，统一重定向至 `/console/billing`，保留其他查询参数，按目标 Tab 校验权限：
  - `/console/redemptions?tab=history` → `?tab=history`；无 tab 或非法 tab → `?tab=codes`
  - `/console/redemption-codes`、`/admin/redemption-codes` → `?tab=codes`
  - `/console/redemption-history`、`/admin/redemption-history` → `?tab=history`
- 旧路径不承载业务页面；外部书签仍可能使用时保留重定向，只有明确结束旧链接兼容后才删除，并同步清理路由测试与本节说明。
- 数据源：
  - `GET /api/v1/admin/redemption-codes`（支持兑换码、状态、注册套餐分组筛选；返回 `notes`、`registrationPlanGroup`、`registrationPlanGroupName`）
  - `POST /api/v1/admin/redemption-codes`（必须提交 `registrationPlanGroup`，支持可选备注 `notes`）
  - `POST /api/v1/admin/redemption-codes/batch`（必须提交 `registrationPlanGroup`，支持可选备注 `notes`）
  - `PUT /api/v1/admin/redemption-codes/:id`（必须提交 `registrationPlanGroup`，支持更新备注 `notes`）
  - `DELETE /api/v1/admin/redemption-codes/:id`
  - `GET /api/v1/admin/redemptions`（支持按用户名、用户 ID、兑换码筛选）

### 3.4 管理端计费中心

- 路由：`/console/billing`（`billing.plan.read`）。运营只读付费方案和套餐分组，不显示管理支付记录及用户中心支付快捷入口，个人续费中心仍可查本人支付记录。
- 兼容路由：
  - `/console/plans` → `?tab=plans`
  - `/console/payments` → `?tab=payments`
- 视图：`views/admin/PaymentCenterView.vue`
- Tab 结构：
  - `plans`：`views/admin/PlansView.vue`
  - `payments`：`views/admin/PaymentsView.vue`
  - `codes`：`views/admin/RedemptionCodesView.vue`
  - `history`：`views/admin/RedemptionHistoryView.vue`
  - `groups`：`views/admin/PlanGroupsView.vue`
- 五个分段按付费方案、支付记录、兑换码、兑换记录、套餐分组排列，直接嵌入业务子页；统一页头与分段由计费中心容器承载，遵守 Ember 设计规范，不嵌套第二层中心页导航。
- 数据源：
  - `GET /api/v1/admin/plans`
  - `POST /api/v1/admin/plans`
  - `PUT /api/v1/admin/plans/:id`
  - `DELETE /api/v1/admin/plans/:id`
  - `GET /api/v1/admin/payments`

### 3.4.1 管理端用户分组 / 权益模板

- 主入口：`/console/billing?tab=groups`（`billing.group.read`，仅超级管理员可编辑）
- 不注册 `/console/plan-groups` 或 `/admin/plan-groups` 页面及兼容重定向
- 视图：`views/admin/PlanGroupsView.vue`
- 页面职责：
  - 用户业务分组 CRUD
  - 超级管理员在分组创建或编辑的 115 播放策略中设置「允许成为 115 车主」。默认关闭，运营仅能查看。
  - 配置 `personal|system` 115 播放账号来源（界面文案为“用户个人账号 / 管理员账号”），选“管理员账号”时必选一个已启用的管理员 playback（编辑原本未绑定的分组时可不选），列表显示绑定账号别名或“未绑定”；以及独立的滚动小时/自然日转存额度；创建默认 `personal / 5 / 10`，每日额度允许小于小时额度
  - 分组媒体库模板配置
  - 分组 Emby 权益模板配置
  - 展示模板保存后创建的 Emby Policy 同步批次入口结果
- 数据源：
  - `GET /api/v1/admin/plan-groups`
  - `POST /api/v1/admin/plan-groups`
  - `PUT /api/v1/admin/plan-groups/:key`
  - `DELETE /api/v1/admin/plan-groups/:key`
  - `GET /api/v1/admin/media-libraries`
  - `GET /api/v1/admin/plan-groups/:key/media-libraries`
  - `PUT /api/v1/admin/plan-groups/:key/media-libraries`
  - `GET /api/v1/admin/plan-groups/:key/emby-policy-template`
  - `PUT /api/v1/admin/plan-groups/:key/emby-policy-template`

### 3.5 管理端设备管理

- 路由：`/console/devices`（`device.read`）。运营只读黑名单，仅可下线服务端标记 `canLogout` 的单台设备。
- 新增视图：`views/admin/DevicesView.vue`
- 数据源：
  - `GET /api/v1/admin/devices`
  - `GET /api/v1/admin/devices/stats`
  - `GET /api/v1/admin/devices/blacklist`
  - `POST /api/v1/admin/devices/logout/:deviceId`

### 3.5.1 管理端 115 账号

管理端和个人中心共用 `components/account/P115QRBinding.vue` 和[绑定接口](./api-endpoint-catalog.md#115-账号绑定)。默认选中扫码，点击生成后才向 115 发起登录。设备下拉使用 Ember 表单样式，候选项和默认设备由 API 提供。更新时优先回选原设备，无法获取列表时允许重试或选择手动绑定。同类登录可能影响原会话。图片可下载，手机端可尝试长按保存。页面隐藏时暂停轮询，返回后查询原会话。切换绑定方式、修改目标或刷新二维码会放弃旧会话。真实相册识别、设备并存及 Mini App 下载行为待实机验收。

手动绑定无需扫码服务。两个入口均先验证，异号显示脱敏身份并要求确认。已主动停用的账号保持关闭，凭证失效且保留启用意愿时允许取消自动恢复。播放目录明确不存在时才询问是否创建末级目录，另选或取消不会创建。

- 路由：`/console/p115-accounts`（admin）
- 兼容路由：`/admin/p115-accounts` → `/console/p115-accounts`
- 视图：`views/admin/P115AccountsView.vue`
- 页面职责：
  - 只展示 `owner_user_id IS NULL AND status <> revoked` 的管理员 source/shared playback 安全摘要、验证状态、启用状态及脱敏错误
  - 创建账号、配置 source 的 Emby 挂载目录/115 源目录 ID、替换 Cookie、显式验证和启停。playback 可同时启用多个并显示绑定分组。同名播放账号与分组页使用相同的 ID 尾号标识。停用前刷新绑定，刷新失败时停止操作，有绑定时列出受影响分组并确认回退 Emby 的影响
  - 共享 playback 通过已有目录路径和最大路数整体提交；页面不要求管理员填写内部目录 ID，并区分 Redis 零占用与用量不可用
  - `pending / expired / error / cooling_down` 账号不提供启用操作；停用不受验证状态限制
  - Cookie 只存在于创建或替换表单，提交成功或关闭弹窗后立即清空，任何查询结果都不回填
  - 页头分段「账号 / 转存任务」，同步 `?tab=accounts|transfers`；转存任务分段（`P115TransferTasksPanel.vue`）只读展示筛选（转存用户、状态、playback/source 账号、日期）、失败原因分布与分页列表。转存用户列展示发起人的当前用户名，已删除用户显示「用户已删除」，无归属显示「—」。列表和失败分布共用用户名、账号、日期条件，失败分布固定统计失败状态；账号下拉复用已加载的管理员账号列表，不含个人账号
- 数据源：
  - `GET /api/v1/admin/p115-accounts`
  - `POST /api/v1/admin/p115-accounts`
  - `PUT /api/v1/admin/p115-accounts/:id/cookie`
  - `PUT /api/v1/admin/p115-accounts/:id/source-location`
  - `PUT /api/v1/admin/p115-accounts/:id/playback-config`
  - `POST /api/v1/admin/p115-accounts/:id/validate`
  - `PUT /api/v1/admin/p115-accounts/:id/enabled`
  - `GET /api/v1/admin/p115/transfer-tasks`
  - `GET /api/v1/admin/p115/transfer-tasks/failure-summary`
- 权限边界：路由只允许管理员角色进入，后端账号接口只接受管理员 JWT，Admin API Key 返回 `403`

### 3.5.2 用户端 115 网盘

- 主入口：账号中心 `/console/account` 的「115 播放账号」分段；旧路径 `/console/p115` 路由级重定向至 `/console/account`（仅 `role=user`）
- 视图与组件：`views/console/AccountCenterView.vue` + `components/account/P115AccountSection.vue`（嵌入态隐藏重复页头标题，仅在已绑定账号时保留状态徽章）
- 页面职责：
  - 扫码或手动验证后重新加载本人账号。用 `directoryVerified` 区分保留路径和可用目录，补齐目录与并发后按 `enableRequested` 判断是否自动启用，实际启用以 `enabled` 为准
  - Cookie 只存在于密码输入框，创建/替换成功后立即销毁，不回显 Provider User-Agent、owner 或内部目录 ID
  - 账号总容量与本人可用路数分开，展示`SimultaneousStreamLimit`，以及账号/本人 reservation、真实活跃、总占用和转存用量
  - 车队身份读取失败时保留重试及可确认的本人用量，隐藏身份不明的写入口。单次邀请码在发码后的刷新失败时仍可复制，换账号后清除。确认操作前后核对会话，旧车位或共享版本冲突时重新加载。
  - Redis 可用且 Key 缺失显示零；读取失败显示“用量不可用”，不把 `null` 渲染成成功读取的零
  - 两种套餐均允许维护个人账号和加入车队。分组未授权时隐藏「开启共享」。原车队暂停后保留管理与关闭操作，禁用发码。车主和乘客身份互斥，解绑不隐藏车队管理入口。未绑定个人账号也可查看本人播放和转存用量，共享账号合计用量仅在管理端展示
- 数据源：
  - `GET/POST/DELETE /api/v1/user/p115-account`
  - `PUT /api/v1/user/p115-account/cookie`
  - `POST /api/v1/user/p115-account/validate`
  - `PUT /api/v1/user/p115-account/directory`
  - `PUT /api/v1/user/p115-account/concurrency`
  - `PUT /api/v1/user/p115-account/enabled`
  - `GET /api/v1/user/p115-usage`
  - `/api/v1/user/p115-seats/host` 管理共享、邀请和乘客，`/api/v1/user/p115-seat` 查询本人车位、上车和退车

### 私家车队管理

- `/console/p115-seats` 对超级管理员及有 `p115Seat.read` 的运营开放，可搜索车主或乘客、查看车队与用量。
- 持有 `p115Seat.end` 的运营只能处置允许的目标，必须填写原因。关闭整队仅限超级管理员本人。菜单、路由、按钮和直接请求分别校验权限。

### 资源投稿与投稿管理

- `/console/resource-submissions` 为「积分中心」，仅 `role=user` 可见，含运营的个人身份。支持粘贴 115 分享文本，填写名称与类型，可补提取码、TMDB ID 和备注。提交前展示剩余额度及基础分，提交后只看本人记录。
- `/console/submission-review` 对超级管理员和有 `submission.review` 权限的运营开放。审核详情允许勾选分享顶层文件或目录，默认全选、不递归。运营不能处理本人投稿。接收状态未知时逐项核对，明确失败才可重试。接收成功进入待确认入库，实际入库后才能按基础分快照和可选奖励确认发分。
- 两个入口均支持 `?tab=points`。会员在「积分明细」查询本人余额及流水，投稿管理中「积分管理」允许运营查询其他会员。调账仅对超级管理员本人开放。
- 会员在 `?tab=libraries`「兑换包」查看成员、已拥有的库、整包价格和预计到期时间，Bot 可通过 Mini App 打开。基础套餐已覆盖整包时不可兑换。已购包独立续期，停售不影响剩余期限。在账号中心逐库关闭显示不暂停计时。
- 投稿管理下的 `?tab=libraries`「兑换包管理」与 `?tab=grants`「兑换包授权」仅对超级管理员展示。编辑成员需确认新增、移除和有效持有人数。授权按会员和包展示，逐笔扣分查积分流水。运营直达这些分段时回到投稿审核，不请求管理数据。
- 到账前只显示基础分，到账后显示实际合计。仅在额外奖励大于 0 时注明其中的奖励分，避免把分项与总额相加。
- 目标账号及目录由后端固定，审核页不提供路径输入或网盘浏览。仅超级管理员本人可在「系统设置 → 资源投稿」维护[投稿配置](./configuration-reference.md#28-资源投稿)。

### 3.6 管理端播放中心

- 主路由：`/console/playback`（仅超级管理员，含旧入口 `/console/sessions` 和 `/console/playback-history`），分段 Tab 切换
  - `?tab=sessions`（默认）：实时会话
  - `?tab=profiles`：用户画像总览，仅超级管理员可见
  - `?tab=history`：播放历史
- 容器视图：`views/admin/PlaybackCenterView.vue`
- 子视图：
  - `views/admin/SessionsView.vue`（实时会话）
  - `views/admin/UserPlaybackProfilesView.vue`（用户画像总览）
  - `views/admin/PlaybackHistoryView.vue`（播放历史）
- 数据源：
  - `GET /api/v1/admin/sessions`（实时会话）
  - `GET /api/v1/admin/playback-profiles`（用户画像总览，支持 `range / startDate / endDate / keyword / sortBy / sortOrder / page / pageSize`）
  - `GET /api/v1/admin/playback-history`（播放历史，支持 username / keyword / 日期范围 / 分页筛选，兼容旧 `userId`）
- 跨 Tab 上下文：切 Tab 时透传 `username / userId / startDate / endDate`；`keyword` 与 `range` 各 Tab 内部自治，不跨 Tab 透传
- 联动：
  - 用户画像总览支持跳转到「播放历史」Tab 或单用户画像详情
  - 播放历史支持跳转到单用户画像详情
- 兼容路由（全部以 redirect 形式保留）：
  - `/console/user-profiles` → `/console/playback?tab=profiles`
  - `/console/playback-history` → `/console/playback?tab=history`
  - `/admin/users` 等历史 admin 路径不涉及
- `/console/sessions` 继续保留为实时会话独立入口，中心页与独立入口复用 `SessionsView.vue`

### 3.7 管理端单用户画像

- 主路由：`/console/playback/users/:id`（admin）
- 兼容路由（redirect）：
  - `/console/user-profiles/:id` → `/console/playback/users/:id`
  - `/console/users/:id/profile` → `/console/playback/users/:id`
- 视图：`views/admin/UserPlaybackProfileView.vue`
- 主入口：`views/admin/UserPlaybackProfilesView.vue`（嵌入「播放中心」容器中）
- 辅助入口：`views/admin/PlaybackHistoryView.vue`（嵌入「播放中心」容器中）
- 兼容入口：`views/admin/UsersView.vue`
- 页面主体：复用 `components/profile/PlaybackProfileContent.vue`，仅在外层补管理员操作
- 数据源：`GET /api/v1/admin/users/:id/profile?range=today|7d|30d|90d|all` 或 `startDate/endDate`
- 页面模块：
  - 摘要卡：累计播放时长 / 播放次数 / 活跃天数 / 最近播放
  - 时间范围：推荐快捷范围 + 自定义日期时间范围（最大 92 天）
  - 分布：24 小时活跃时段、设备分布、客户端分布
  - 勋章：基于固定阈值的解释型画像标签
  - 最近记录：最近 10 条播放记录预览，并支持跳回播放历史

### 3.8 用户端我的画像

- 新增路由：`/console/profile-analytics`（user）
- 新增视图：`views/console/ProfileAnalyticsView.vue`
- 页面主体：复用 `components/profile/PlaybackProfileContent.vue`
- 数据源：`GET /api/v1/profile/analytics?range=today|7d|30d|90d|all` 或 `startDate/endDate`
- 页面模块：
  - 摘要卡：累计播放时长 / 播放次数 / 活跃天数 / 最近播放
  - 时间范围：推荐快捷范围 + 自定义日期时间范围（最大 92 天）
  - 活跃时段：24 小时分布 + 峰值时段摘要
  - 画像标签：展示当前时间窗口内最有代表性的少量标签
  - 偏好分布：设备偏好 / 客户端偏好
  - 页头工具栏「查看播放记录」跳转 `/console/my-playback`；用户端不渲染最近播放记录（`showRecentRecords=false`），管理端单用户画像仍展示

### 3.8.1 用户端播放记录

- 路由：`/console/my-playback`（所有登录用户，侧边栏「我的 → 观影」）；`/console/playback-history` 仍是管理端旧书签重定向
- 视图：`views/console/MyPlaybackView.vue`
- 正在播放：`GET /api/v1/profile/now-playing`，展示片名 / 进度 / 暂停 / 设备 / 客户端 / 播放方式 / 来源（本地硬盘、115、Emby 原服）/ 完整 IP；10 秒静默轮询，标签页隐藏时暂停、恢复时立即刷新；失败只影响本区块
- 历史记录：`GET /api/v1/profile/playback-history`，关键词 + 日期范围筛选与分页，不自动刷新

### 3.9 管理端媒体质量盘点

- 路由：`/console/media-quality`（`mediaQuality.read`）。运营只读有效缓存，不能触发扫描或强制刷新。
- 新增视图：`views/admin/MediaQualityView.vue`
- 数据源：
  - `GET /api/v1/admin/media-quality/libraries`
  - `GET /api/v1/admin/media-quality/libraries/:libraryId?force=true|false&page=1&pageSize=20`
  - `POST /api/v1/admin/media-quality/libraries/:libraryId/scan`
  - `GET /api/v1/admin/media-quality/posters/:itemId`
- 支持 `libraryId=all` 进行全媒体库汇总分析
- 低画质结果按“影片/剧集”汇总后分页展示

### 3.10 播放排行榜

- 主入口：`/console/rankings`
- 视图：`views/console/RankingsView.vue`
- 数据源：
  - `GET /api/v1/rankings/latest?period=daily|weekly`
  - `GET /api/v1/rankings/history?period=daily|weekly&date=YYYY-MM-DD`
  - 管理员额外使用：
    - `POST /api/v1/admin/rankings/preview?type=daily|weekly`
    - `GET /api/v1/admin/rankings/library-allowlist`
    - `PUT /api/v1/admin/rankings/library-allowlist`
- 页面行为：
  - 普通用户只查看日榜 / 周榜与历史榜
  - 管理员可在同页预览即时排行，并配置“参与统计的媒体库” allowlist
  - allowlist 为全站统一配置，同时影响日榜、周榜、预览生成、正式入库结果与 Telegram 推送
  - allowlist 为空时默认统计全部媒体库

### 3.11 最近入库

- 主入口：`/console/dashboard`（user）
- 展示位置：`views/console/DashboardView.vue` + `components/console/RecentLibrarySection.vue`
- 兼容路径：`/console/library` 路由级重定向到 `/console/dashboard`
- 数据源：`GET /api/v1/media/latest?type=Movie|Series&limit=20`
- 封面：前端通过 `GET /api/v1/media/posters/:itemId?type=Movie|Series` 拉取 blob，再转 object URL；不再直接拼 Emby 公网图床
- 权限边界：封面代理只允许访问“当前用户最近入库列表里已经出现的条目”，避免把管理员 API key 图床直接暴露给浏览器
- 行为：在概览页展示当前用户视角的最近入库摘要，支持电影/剧集切换、横向滑动与手动刷新，不做搜索和分页

### 3.12 Dashboard Emby 入口

- 主入口：`/console/dashboard`
- 数据源：`GET /api/v1/emby/config`
- 行为：概览页只展示后端返回的单条 Emby 地址，不再由前端伪造“备用线路 A/B”；用户侧操作仅保留复制地址与新窗口打开

## 套餐与权益管理补充（2026-10-04）

- 计费中心套餐配置只选择一个目标组和限时/永久；限时填写正整数天数，永久隐藏天数。用户续费中心展示统一目录、单组有效期和购买资格；支付历史与人工补偿保留多项权益展示/编辑。
- 分组页提供“权益等级”，独立于展示排序，完整映射由服务端校验等级完整且互不重复，不要求媒体库逐级包含；未配置完成前暂停新购。
- 用户列表“权益”入口支持选定分组延长、设期限/永久、撤销；普通编辑支持邮箱、账号状态、当前分组以及当前组到期时间/永久；更换分组原子替换当前权益，保留原期限，不生成第二份权益。
- 账号中心展示持有权益和当前组；概览以 API `resourceAccessGranted/isExpired` 决定访问状态，允许等待既有到期任务。
- 支付记录展示订单权益快照，支持 `paid_review/resolved` 和人工退款记录/补偿入口；按钮不执行外部退款。
- 权益输入与展示使用 API 返回的 `businessTimezone`，公共日期模块提供 `formatDateTimeInTimezone`；样式继续遵守 Ember 设计规范。

用户列表“编辑信息”弹窗保留邮箱和账号状态，并提供普通用户的分组下拉及当前组有效期编辑（保持不变／延长天数／指定到期时间／设为永久）。默认保持不变；操作列不再单独提供延期按钮，编辑保存通过一次请求原子更新资料和延期，失败重试复用操作号。日期回填和提交使用权益接口返回的全局 `businessTimezone`；时区读取失败只禁用期限编辑。换组与改期限分开保存，更换分组原样保留有效期，不在前端计算天数；管理员账号不显示分组与期限控件。目标组已有权益时保留表单并展示冲突，不能静默合并。

“管理用户权益”通过共享分段控件直接展示“延长天数／指定到期时间／设为永久”，按操作只发送必要字段，保留失败重试的操作号。保存与取消右对齐，遵守 Ember 按钮基线，不再通过二级下拉隐藏永久选项。

## 观看要求展示

概览“服务状态”只展示当前开启保号的生效组要求；账号中心“持有权益”逐项展示开启保号的组，关闭者无提示或占位。统一使用一条“观看要求”，按服务端阶段显示首次检查日期、每天检查或生效满 N 天后检查，不显示“观察期”术语，不新增菜单/进度条。管理员分组表单配置开关、周期天数、最低分钟数；样式沿用 Ember 表单基线。文案与恢复规则见[观看保号运行手册](../runbooks/watch-retention.md)。
