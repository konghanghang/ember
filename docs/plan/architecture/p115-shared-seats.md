# 115 共享车位实现方案

> 状态：私家车位方案及权限已确认，待开发，验收分阶段推进。公共车位部分规则待确认
> 负责人：Ember
> 复核版本：v2.8.0
> 更新时间：2026-12-26

## 进度摘要

| 阶段 | 进度 |
| --- | --- |
| 方案 | 第一期私家车位，第二期公共车位。分期范围与出口条件见第 6 节 |
| 前置 | 已有个人与系统账号路由。个人账号、Redis 租约与转存配额仅部分实测，可与第一期开发并行验证，正式开放前完成关键验收 |
| 开发 | 两期车位模型、迁移、API、Web、Bot 均未开始 |
| 验证 | 车位专项测试、真实车主带乘客验证和第一期 14 天观察均未开始 |

## 背景

Ember 的 115 直连播放目前只有两种账号来源：

- `personal`：用户绑定自己的 115 playback 账号，只给本人使用。
- `system`：使用套餐分组绑定的管理员 playback 账号，多个分组可共用一个账号。

没有自备 115 会员的用户只能依赖管理员账号，规模和成本都压在管理员身上；而已经绑定个人账号的用户，其账号空闲的播放路数和会员权益无法安全地分给别人。用户之间直接传递 Cookie 不仅暴露网盘内容，多人多地使用还会触发 115 风控。

本方案引入“共享车位”：已绑定个人账号的用户（车主）可以在自己的账号上开放车位，没有 115 会员的用户（乘客）坐上车位，用车主账号完成转存和 302 直连；乘客拿不到车主的 Cookie，也看不到车主网盘里的其他内容。

## 目标

1. 车主可以在个人 playback 账号上开放车位，车位分为私家车位（车主邀请，车主与乘客各自按基础分组续费）和公共车位（系统分配，乘客购买含车位费的公共车位分组，车主达标即可免续费）。
2. 乘客播放时路由到所在车位的车主账号，复用现有转存、查重、302、租约、配额和容量清理链路。
3. 公共车位按“开放并保持达标数量的公共车位且账号健康”逐日结算，自动为车主当前权益延长天数（满月即免续费）；公共池无空位时支持限售/停售保护。
4. 车主账号受硬性保护：车位数不超卖、车主保留 1 路、乘客转存总量受限、必须配置容量清理，均由系统强制执行。
5. 车主账号不可用时乘客不中断播放，公共车位乘客在宽限期后自动换车。
6. 乘客身份、价格和续期完全接入现有套餐分组、权益、兑换码和支付体系。

按两期交付：第一期只做私家车位，第二期做公共车位（目标 3、目标 5 的自动换车及目标 1 的公共部分），范围划分见「6. 分期交付」。正文中标注「第二期」的内容不在第一期实现。

## 非目标

- 不新增账号类型；车主账号就是现有个人 playback 账号，管理员共享账号继续只服务 `system` 模式。
- 不处理车主与私家车位乘客之间的费用，Ember 不经手、不记录。
- 不按乘客拆分转存目录，不向车主隐藏目标目录里的文件名。
- 不向车主展示乘客 IP；防共享依靠现有设备管理、客户端黑名单与本方案的路数硬限制。
- 乘客没有可用车位时不借用管理员共享账号。
- 不做积分、现金分成或资源上传换回报；不做乘客上传分享链接。
- 不校验公共车位定价与车主分组价格的关系，定价由管理员负责。
- 不修改 302 直连决策、转存起播许可、Emby 回退语义，以及现有 `personal` / `system` 的路由、并发、额度、日志行为。
- 不修复 `SessionsView` 115 归属标签与 `directplay` 写入值不一致的既有问题，另行处理。

## 当前事实

按 [v2.8.0](../../releases/v2.8.0.md) 复核现有播放链路。下文车位表、路由及并发规则均为拟开发内容。

- [管理员多播放账号与套餐分组绑定](../../archive/plan/architecture/p115-admin-playback-accounts.md)已实现并归档。车位路由需另设显式分支，超级管理员不能作为车主或乘客。

- 相关文档：[Emby 4.9 系列播放代理 API 合同](../../reference/emby-playback-proxy-contract.md)（§2、§4.6、§4.7、§8、§9）、[115 Cookie 直连播放端到端流程](../../reference/p115-playback-end-to-end-flow.md)、[115 直连播放运维与稳定性（阶段二）](../../archive/plan/architecture/p115-direct-play-operations.md)、[系统架构](../../system-architecture.md) §5.16.1 / §5.24、[配置参考](../../reference/configuration-reference.md)。
- Gateway 门控：签发 302 前须通过合同 §8 的全部身份与访问检查；115 只是可选加速，合法用户不能因 115 条件不满足而失去 Emby 正常播放（§2）。§8 写明“Redis 用户索引只用于展示和归因，不新增 Gateway 用户级总并发门控”。
- 固定会话补查：proof 过期后，活跃会话重验与冷会话补查（§4.7，`playbackgateway/playback_revalidation.go`）只重建证明别名，随后仍走 `ResolvePlaybackRoute → Reserve`；同会话账号变化时返回 `ErrPlaybackRouteChanged` 并回退。
- 决策日志：共享账号并发达到上限时记录 `reasonCode=account_concurrency_exceeded`，需同时核对最终 `decision`。已有 `local` 本地媒体响应样本，不能只统计 `fallback`。`appendRoutingDecisionContext` 只放行 `playbackMode=personal|system` 与 `playbackAccountOwner=shared|current_user`，其他值被丢弃。
- 套餐模式：`plan_groups.p115_playback_mode`（`varchar(20)`）受约束 `ck_plan_groups_p115_playback_mode CHECK IN ('personal','system')`（`20260903_01` migration）。校验点：`services/payment/plan_groups.go`（分组保存，允许原地修改模式）、`services/p115account/personal_store.go` 的 `validatePersonalPlanPolicy`（`GetPersonalAccount`、`GetPersonalUsage` 依赖）、`personal_configuration.go`；Web `types/api.ts` 模式类型、`PlanGroupsView.vue` 的 `isValidP115Policy` 与标签、`components/account/P115AccountSection.vue`（账号中心 115 页签，`/console/p115` 只是重定向到 `/console/account`）。
- 播放路由：`ResolvePlaybackRoute` 读取 `users.plan_group`（缺省取默认分组）的策略。`personal` 查本人账号，有效并发为 `min(账号配置, 正数 SimultaneousStreamLimit)`。`system` 只查 `plan_groups.p115_playback_account_id` 指定的管理员播放账号，未绑定或不可用时不借用其他账号。
- 权益投影：`entitlement.Resolve` 按分组等级选最高有效分组；`projectLocked` 只在授予、调整和每日过期任务（默认 `CRON_SCHEDULE=0 2 * * *`）时把结果投影到 `users.plan_group` 与 `users.resource_access_granted`，Gateway 以后者判断过期。`GrantLocked` 按 `sourceKey` 幂等；新建 holding 不带观看保号作废标记，会恢复作废权益；永久覆盖返回 `ErrAlreadyOwned`，等级未就绪返回 `ErrGroupsNotReady`。注册会按默认分组授予权益。
- 并发租约：Redis Lua（reserve / transition / release / stop / confirm / usage）与 `MemoryLeaseStore` 只按账号占用准入；会话值严格为 4 段 `account|user|state|expiresAt`，Lua 与 `decodeLeaseSession` 均严格匹配；准备、活跃、暂停的 TTL 分别为 30 秒、2 分钟、5 分钟。
- [预约脚本](../../../services/api/internal/services/p115quota/redis_lease.go)和[确认脚本](../../../services/api/internal/services/p115quota/redis_confirmation.go)在有设备指纹时使用 `KEYS[6]` 关联设备。确认时记录会话指纹，同设备新会话预约时可回收同账号、同用户的旧准备或暂停租约，不顶替活跃租约。
- 实时会话保留 115 和本地硬盘标签的优先级。Gateway 回退路径为空或已展开时，可用 Emby 条目路径的 `.strm` 后缀识别 STRM。播放来源标签不能证明使用了车位或完成了转存。
- 转存额度：`validateTransferScopes` 最多 2 个附加范围，小时 `1..100`、每日 `1..1000`。兼容模式固定使用 `compat-user-<userId>` 与 `compat-account-<Provider UID HMAC>`；任一附加范围被拒都返回 `ErrCompatibilityQuotaExceeded`。
- 账号运行期写入：健康回写以 `config_version + updated_at` 做 CAS；`config_version` 变化会使已准入路由与下载缓存失效；清理任务为此使用 `UpdateColumns` 写结果。
- 容量清理：只扫描 `cleanup_capacity_gb IS NOT NULL`（非空时至少 200）的 `active` 账号；账号上有任何租约时整体跳过；`last_accessed_at` 在 24 小时内的文件不删，复用文件时按分钟刷新访问时间。`playback_transfer_tasks.user_id` 记录发起转存的用户，历史空值不回填。区分发起人、账号所有者和文件复用者，跨用户复用后的归属仍需[实测](../../reference/p115-playback-end-to-end-flow.md#122-直连运维验收)。
- 进程：API、Gateway、清理定时任务各自构造 `p115account.Service`；Cookie 失效、`error` 等运行期状态变化发生在 Gateway 进程。
- 告警：`p115alert` 只在 `expired` 时通知个人账号所有者，`error`、`cooling_down` 只通知管理员。
- 设备：`emby_access_tokens` 记录 `user_id`、`device_id`、`last_seen_at`。
- 删除：用户物理删除；个人账号解绑写 revoked tombstone 并清空 `owner_user_id`（`RESTRICT`）；删除顺序为 Token 撤销 → tombstone → Emby 删除 → Ember 用户删除。
- 定时任务受 `CRON_ENABLED` 控制，调度器 `SkipIfStillRunning`；schema 校验依赖 `db/db.go` 的 `tableChecks` 与列/索引指纹。
- 验证现状：已观察到个人与管理员账号的直链签发、共享账号合计并发限制、同一 `sessionRef` 短暂停后恢复、显式停止释放租约及新增转存计额。仍需核对个人并发上限变化、不同账号隔离、同设备新会话回收、暂停后连续 5 分钟未续租时的自然过期、配额临界值与晚到提交、Redis 故障及恢复等场景。逐项证据见[端到端参考 12.1](../../reference/p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单)。

### 运营权限与审计

[运营管理员](../../reference/api-endpoint-catalog.md#4-管理路由与运营授权)仍使用 `role=user`，现有运营权限不含 115 账号和转存任务管理。既有超级管理员限制继续有效。以下为第一期拟新增的车位权限。

| 动作 | 普通用户 | 运营管理员 | 超级管理员 |
| --- | --- | --- | --- |
| 成为车主或乘客、管理自己的车队 | 按个人权益 | 与普通用户相同 | 不允许 |
| 后台查看车位列表及使用情况 | 不允许 | 允许 | 允许 |
| 后台强制乘客下车 | 不允许 | 须填写原因，禁止涉及本人利益的操作 | 允许 |
| 强制关闭他人车队、修改全局车位配置或套餐车位策略 | 不允许 | 不允许 | 允许 |
| 查看他人 Cookie 或邀请码 | 不允许 | 不允许 | 不允许 |

车主在个人入口移除自己的私家乘客沿用车主规则。后台强制下车须由服务端核对当前车主和乘客，运营作为车主或乘客时不得借管理权限干预所在车队。强制下车和关闭车队均记管理操作审计，记录操作人、目标、结果及填写的原因，禁止记录 Cookie、邀请码或直链。Bot 只发送车位通知。

## 术语与判定数据源

| 术语 | 含义 |
|---|---|
| 车主 | 拥有个人 playback 账号并开启共享的普通用户 |
| 乘客 | 有效分组模式为 `pool_seat` 或 `private_seat` 的普通用户 |
| 车位 | 乘客与车主账号之间的一条占用关系，分 `private`（私家）和 `pool`（公共） |
| 车主有效路数 | `min(账号 maxConcurrentStreams, 车主有效分组正数 SimultaneousStreamLimit)` |
| 车位容量 | `min(车主有效路数 − 1, P115_SEAT_MAX_PER_ACCOUNT)`，不小于 0 |
| 车主类型权益 | 车主持有的、模式为 `personal` 的有效分组权益（不论是否被更高等级分组盖过） |
| 乘客类型权益 | 乘客持有的、模式与车位类型匹配（`pool_seat↔pool`、`private_seat↔private`）的有效分组权益 |
| 账号可服务 | 车主存在、`is_active` 且未被 Emby 硬禁用（`emby_disabled` / `emby_access_disabled`），账号未 revoked、`enabled`、状态为 `active` 或冷却中，共享开启，车主有效分组为 `personal` 且有效，车位容量 `>= 1` |
| 车位可服务 | 账号可服务，乘客存在、`is_active` 且未被 Emby 硬禁用，乘客有效分组模式与车位类型匹配，车位未被标记 `overflowed` 且不在私家保留期 |
| 私家保留期 | 私家车位保留但不提供服务的期间，分乘客侧（乘客类型权益失效或被更高分组盖过，自 `passenger_unavailable_since` 起算）与车主侧（账号不可服务，自 `unavailable_since` 起算）；任一侧连续超过 `P115_SEAT_PRIVATE_RETAIN_DAYS` 即结束车位 |
| 私家占用 | `active` 私家车位数，含保留期与 `overflowed` 车位；车主调低私家车位数时以此校验 |
| 私家有效占用 | 私家占用减去 `overflowed` 车位数 |
| 公共占用 | `active` 公共车位数 |

数据源分两类，差异为现有权益投影延迟（最长到下一次每日过期任务），与现有到期用户的播放行为一致：

- **路由实时判定**：读投影 `users.plan_group` 与 `users.resource_access_granted`，与 Gateway 现有门控同源。
- **对账、采样、结算与钩子**：对用户 holdings 实时执行 `entitlement.Resolve(now)`，判定“有效分组”“类型权益是否有效”“是否作废”。车位服务复用 `Reconcile` 的等级补全逻辑（抽为共用 helper）；遇到 `ErrGroupsNotReady` 时跳过该用户并记日志，**不据此结束车位、不出队**，结算记 `failed`。
- 分配与健康采样同时要求投影模式与实时模式都匹配车位类型，避免投影延迟期间分配给路由上仍走其他模式的乘客或多计车主健康。
- 超级管理员永远不作为车主或乘客；车位模式不能被设为默认分组或注册分组，因此 `plan_group` 为空的用户不会落入车位模式。

## 方案设计

### 1. 用户可见行为

**车主**

- 在账号中心 115 页签（`P115AccountSection`）新增“车队”分段：个人账号已启用且有效分组为 `personal` 时完整显示；不满足该条件但名下仍有未结束车位或共享仍开启时以受限状态显示，只能查看乘客、移除乘客和关闭共享，不能生成邀请码或调高车位数。
- 开启共享的前置条件：车位容量 `>= 1`、账号已配置清理容量上限、确认风险提示（一句：多人共用 115 会员可能触发风控或违反 115 使用条款，风险由车主承担）。共享开启期间不能清空清理容量上限。
- 替换 Cookie 时自动关闭共享（公共乘客回到排队，私家车位结束并通知乘客）；新账号验证并启用后，需重新确认风险提示再开启。
- 可设置私家车位数与公共车位数（公共为第二期），两者之和不超过车位容量；调低私家车位数到当前私家乘客数以下时拒绝保存，需先移除乘客；调低公共车位数时最晚上车的公共乘客先下车并换车。
- 可生成、撤销一次性私家车位邀请码，可移除私家乘客；不能移除单个公共乘客。
- 可查看乘客列表：用户名（脱敏）、车位类型、上车时间、当前播放路数、近期设备数；不展示 IP。
- 可查看逐日结算记录（日期、名额、健康小时、结果与原因）（第二期）。

**乘客**

- `pool_seat` 用户（第二期）：权益生效后进入排队，按排队时间先到先分配；排队期间回退 Emby 播放。
- `private_seat` 用户：输入车主提供的邀请码上车；未上车前回退 Emby 播放。
- 可查看车位状态（类型、车主昵称脱敏、可服务/不可服务/排队/保留中）和同车人数。
- 私家车位退车即结束。公共车位退车等于换车（第二期）：立即回到排队，`P115_SEAT_EXCLUSION_DAYS`（默认 30 天）内不再分配到原车主。
- 私家车位在保留期内不提供服务、播放回退 Emby：乘客侧原因（类型权益失效或被更高分组盖过）解除后自动恢复；车主侧账号不可服务恢复后自动恢复。任一侧连续超过 `P115_SEAT_PRIVATE_RETAIN_DAYS` 未恢复则车位结束并通知双方，乘客需重新上车。
- 隐私告知（一句）：邀请码输入处、首次分配通知与车位视图中说明“车主可以看到你观看过的文件名和设备数量”；建议管理员在车位套餐描述中写明同一内容。
- 乘客视图不显示个人账号绑定流程；曾作为车主、仍绑定个人账号的乘客只能停用或解绑该账号，不能启用。现有 `/p115-account`、`/p115-usage` 对乘客按乘客视图返回，不再报错。

**必须保持不变**

- `personal`、`system` 用户的路由、并发、额度、清理、日志字段与回退行为不变；未开启共享的个人账号与现状一致（清理容量仍可选、可清空）。
- 车主本人的转存额度与兼容子限额不因开启共享而减少；车主永久保留 1 路播放。
- 购买、兑换恢复观看保号作废权益的现有行为不变。

### 2. 数据与模型

新增 SQL migration（`infrastructure/database/YYYYMMDD_NN_p115_shared_seats.sql`，幂等）；GORM 模型显式列名；新表登记 `tableChecks`，新列与索引登记指纹：

- `plan_groups`：DROP 后重建 `ck_plan_groups_p115_playback_mode`，第一期允许 `personal|system|private_seat`，第二期的 migration 再加入 `pool_seat`；历史数据不回填。车位模式不能设为默认分组，也不能作为兑换码 `registrationPlanGroup`（服务层校验）。
- `p115_seat_hosts`（共享配置独立成表，避免写 `p115_accounts` 打断健康 CAS 与路由版本）：`account_id`（PK，FK `p115_accounts` `RESTRICT`）、`host_user_id`（FK `SET NULL`）、`sharing_enabled`、`private_seat_count`、`risk_acknowledged_at`、`unavailable_since`、`created_at`、`updated_at`；`pool_seat_count` 随第二期 migration 加入。
- `p115_seats`：`id`、`host_account_id`（FK `RESTRICT`）、`host_user_id`（快照，FK `SET NULL`）、`passenger_user_id`（FK `SET NULL`）、`kind(private|pool)`（第一期只写入 `private`）、`status(active|ended)`、`overflowed`、`overflowed_at`、`passenger_unavailable_since`、`joined_at`、`ended_at`、`end_reason`。partial unique：每个乘客至多一条 `active`。不物理删除。
- `p115_seat_queue`（第二期）：`passenger_user_id`（PK，FK `CASCADE`）、`queued_at`。
- `p115_seat_exclusions`（第二期）：`passenger_user_id`（FK `CASCADE`）、`host_user_id`（FK `CASCADE`）、`until`；唯一键 `(passenger_user_id, host_user_id)`。
- `p115_seat_invites`：`id`、`host_account_id`（FK `RESTRICT`）、`code_hash`（SHA-256）、`expires_at`、`used_by_user_id`（FK `SET NULL`）、`used_at`、`revoked_at`。
- `p115_seat_host_hour_samples`（第二期）：`host_account_id`（FK `RESTRICT`）、`host_user_id`（FK `SET NULL`）、`hour_start`（`timestamptz`，按 `CRON_TIMEZONE` 整点）、`healthy_pool_seats`、`host_plan_group`（审计快照）。唯一键 `(host_account_id, hour_start)`，upsert；保留 35 天。
- `p115_seat_cron_runs`（第二期）：`hour_start`（PK，`timestamptz`）、`completed_at`；每小时任务完成时写入，作为结算的平台运行小时分母，保留 35 天。
- `p115_seat_credit_days`（第二期）：`id`、`host_user_id`（FK `SET NULL`）、`host_account_id`（FK `RESTRICT`）、`credit_date`、`slot`、`healthy_hours`、`sampled_hours`、`day_hours`、`granted_plan_group`、`status(pending|credited|skipped|failed)`、`reason`、`source_key`、`attempts`。唯一键 `(host_account_id, credit_date, slot)` 与 `source_key`。
- `p115_seat_notifications`：`dedupe_key`（唯一）、`sent_at`；先插入后发送，语义为至多一次，发送失败只记日志不重试；保留 35 天。
- 运行期配置（设置中心数据库配置，禁用环境变量回退，范围校验，沿用五秒配置缓存口径）：

| 键 | 默认 | 范围 | 含义 | 期 |
|---|---|---|---|---|
| `P115_SEAT_MAX_PER_ACCOUNT` | 3 | 1..10 | 单账号车位上限 | 一 |
| `P115_SEAT_PRIVATE_RETAIN_DAYS` | 7 | 3..30 | 私家保留期天数（乘客侧与车主侧共用） | 一 |
| `P115_SEAT_ACCOUNT_HOURLY_LIMIT` | 30 | 1..100 | 全车乘客每小时转存总量 | 一 |
| `P115_SEAT_ACCOUNT_DAILY_LIMIT` | 300 | 1..1000 | 全车乘客每日转存总量 | 一 |
| `P115_SEAT_INVITE_TTL_HOURS` | 24 | 1..168 | 私家车位邀请码有效期 | 一 |
| `P115_SEAT_CREDIT_MIN_POOL_SEATS` | 2 | 1..10 | 车主触发每日免续费结算所需的最低健康公共车位数 | 二 |
| `P115_SEAT_CREDIT_MAX_SEATS` | 1 | 0..10 | 每个车主每日结算名额，0 关闭结算（默认 1，达标即每日顺延 1 天） | 二 |
| `P115_SEAT_CREDIT_HEALTHY_HOURS` | 20 | 1..24 | 每 24 个采样小时所需健康小时数，按比例折算 | 二 |
| `P115_SEAT_POOL_SALE_GUARD_ENABLED` | true | bool | 公共池可用空位不足时限制新购/续购 `pool_seat` 套餐 | 二 |
| `P115_SEAT_REASSIGN_GRACE_HOURS` | 24 | 1..168 | 公共车位换车宽限 | 二 |
| `P115_SEAT_EXCLUSION_DAYS` | 30 | 1..365 | 退车或强制下车后不再分配到原车主的天数 | 二 |

### 3. 接口与边界

用户 API（普通用户 JWT，列表使用 `data`，字段 camelCase）：

- `GET /api/v1/user/p115-seats/host`：共享配置、车位容量、可用私家/公共数、乘客列表。
- `PUT /api/v1/user/p115-seats/host`：`{sharingEnabled, privateSeatCount, riskAcknowledged}`；`poolSeatCount` 随第二期加入。受限状态下只接受关闭共享。
- `POST /api/v1/user/p115-seats/host/invites`、`DELETE /api/v1/user/p115-seats/host/invites/:id`。
- `DELETE /api/v1/user/p115-seats/host/passengers/:seatId`：移除私家乘客；公共车位返回 `403`。
- `GET /api/v1/user/p115-seats/host/credits`：结算记录分页（第二期）。
- `GET /api/v1/user/p115-seat`：`{state: none|queued|seated|retained, kind, hostDisplayName, serviceable, unavailableReason, queuedAt, joinedAt, retainUntil, passengerCount}`。
- `POST /api/v1/user/p115-seat/join`：`{inviteCode}`，仅 `private_seat` 用户。
- `DELETE /api/v1/user/p115-seat`：退车（公共车位按换车处理）。
- 既有 `GET /api/v1/user/p115-account`、`GET /api/v1/user/p115-usage`：车位模式用户按乘客视图返回（账号接口新增 `viewer: owner|passenger` 与只读的车位摘要，用量接口返回乘客本人的租约与转存用量，计数口径不变）；个人账号清理容量接口在共享开启时拒绝清空。

管理 API（本人 JWT，按上表逐项授权）：

- `GET /api/v1/admin/p115-seats` 返回车位列表和使用情况。`POST /api/v1/admin/p115-seats/:seatId/end` 强制单个乘客下车，运营提交时 `reason` 必填（公共车位按换车处理并排除原车主）。
- 强制关闭车队为独立的超级管理员动作，按规则表第 3 条处理全部车位。运营不得调用。
- `GET /api/v1/admin/p115-seat-credits`；`POST /api/v1/admin/p115-seat-credits/:id/retry` 手动重试 `failed` 记录（均为第二期）。管理端页面为 `/console/p115-seats`（第一期只有车位分段，第二期加入结算分段）。
- 分组保存：存在 `active` 车位（含保留期）或排队成员、且其当前有效分组为该分组时，拒绝修改其 `p115PlaybackMode`；创建、编辑、切换默认分组与创建兑换码时拒绝把车位模式设为默认或注册分组。

内部边界：

- 新服务包 `services/p115seat`：车位关系、邀请、排队与分配、换车、对账、采样、结算、通知编排；只依赖 `p115account`、`entitlement` 的读写接口，不调用 115。
- `routing_store` 为车位模式新增显式分支（按车位的 `host_account_id` 查询车主账号），**禁止落入查询管理员共享账号的 else 分支**；`validatePlaybackRouteAccount` 增加车位归属校验；`validatePersonalPlanPolicy` / `applyPersonalPlanPolicy` 扩展车位模式。
- 回调与进程：`p115account` 通过注入的回调接口通知车位服务，只在 API 进程注入；解绑（revoked）与替换 Cookie 在同一事务内关闭共享并结束车位；用户删除在删除事务内、删除用户行之前结束其全部车位（两种身份），加锁顺序与下文一致（先车主行，再乘客用户行）。Gateway 进程不写车位、不发通知，运行期状态变化由每小时对账收口。
- 分组变化钩子入口：所有权益授予与调整入口（注册授予、管理员建用户、管理员换组 `TransferLocked`、支付履约与争议处理、兑换码兑换、管理员权益调整）、权益到期对账、观看保号作废、分组等级与模式变更、用户启停与删除；钩子一律在原业务事务提交后执行（原事务已持有用户行锁，事务内调用会与车位写入的锁顺序相反），只加快生效，失败不阻塞也不回滚原业务。
- 锁：车位相关写入统一锁 `p115_seat_hosts` 行（不锁 `p115_accounts`，避免与 Gateway 健康 CAS 和冷却探测争锁），顺序为车主行 → 乘客用户行；开启共享与清空清理容量都先锁同一 `p115_seat_hosts` 行，防止写偏斜。
- `p115quota`：新增账号乘客索引与车位转存范围，会话值格式不变（见流程）。
- `playbackgateway`：`appendRoutingDecisionContext` 放行 `playbackMode=pool_seat|private_seat`、`playbackAccountOwner=seat_host` 与 `seatId`、`concurrencyScope`；`recordPlaybackSource` 写入车位归属值。`seatId` 只进入 Gateway 本地日志，不进入采集脚本。
- 通知：Go `BotNotifier` 新增车位事件方法，Bot 新增对应 `/notify/*` 入口与模板。

### 4. 关键流程

**状态判定三层**

1. 路由实时判定为准：每次播放按“车位可服务”计算，不满足即回退 Emby，不依赖车位表是否已更新。
2. 每小时任务全量对账：按规则表处理全部 `active` 车位。
3. 事件钩子只加快生效；缺失或失败时最迟一小时内由对账收口。

**状态流转规则表（按优先级自上而下匹配第一条）**

| 优先级 | 条件 | 公共车位 | 私家车位 |
|---|---|---|---|
| 1 | 乘客不存在（已删除）、`is_active=false` 或 Emby 硬禁用 | 立即结束 | 立即结束 |
| 2 | 乘客有效分组模式为 `personal`（转为车主） | 立即结束 | 立即结束 |
| 3 | 车主不存在、解绑、替换 Cookie、关闭共享 | 立即结束，乘客回到排队 | 立即结束，通知乘客 |
| 4 | 车主类型权益仍有效但车主有效分组模式不是 `personal`（被更高分组盖过） | 立即结束，乘客回到排队 | 进入车主侧保留期：记录 `unavailable_since`，盖过解除后恢复；连续超过 `P115_SEAT_PRIVATE_RETAIN_DAYS` 结束并通知双方 |
| 5 | 乘客类型权益已失效（不论是否还有其他非 `personal` 分组） | 立即结束，空位释放 | 进入乘客侧保留期：记录 `passenger_unavailable_since`；保留期内类型权益恢复则恢复，期满结束并通知双方 |
| 6 | 乘客类型权益仍有效，但有效分组模式与车位类型不匹配（被更高分组盖过或 `private_seat↔pool_seat` 互转） | 立即结束；新模式为 `pool_seat` 时进入排队 | 新模式为 `pool_seat` 时立即结束并进入排队（第二期）；其他情况进入乘客侧保留期，处理同规则 5 |
| 7 | 账号不可服务（车主被禁用或 Emby 硬禁用、Cookie 失效、停用、error、车主类型权益失效、车位容量为 0） | 记录 `unavailable_since`；超过宽限期结束并回到排队 | 进入车主侧保留期：记录 `unavailable_since` 并通知车主和乘客，恢复可服务后恢复；连续超过 `P115_SEAT_PRIVATE_RETAIN_DAYS` 结束并通知双方 |
| 8 | 车位容量 `>= 1` 但小于有效占用 | 按超额算法处理 | 按超额算法处理 |
| 9 | 其他 | 可服务 | 可服务 |

公共车位一列整体属于第二期。私家车位的保留期只暂停服务不释放名额：保留期车位仍计入私家占用。乘客转为 `personal`（规则 2）不适用保留期。容量为 0 表示账号当前无法服务任何乘客（与故障同类，车主调回并发即可恢复），公共车位走宽限、私家车位走车主侧保留期；容量仍 `>= 1` 但变小表示车主主动缩减，按禁止超卖规则立即让位。车主被禁用或 Emby 硬禁用期间不计健康。

**容量与超额算法**（均在车主账号行锁内计算，`overflowed` 车位不计入有效占用）

- 可用私家 = `min(私家配置, 容量) − 私家有效占用`；可用公共 = `min(公共配置, 容量 − 私家占用) − 公共占用`（扣除全部私家，含 `overflowed` 与保留期，保证私家优先恢复）。上车与分配都按此公式复核。
- 任何分配前，先在同一把锁内按“最早上车”解除 `overflowed`，直到 `公共占用 + 私家有效占用 = 容量` 或没有可解除的车位。
- 超额数 = `公共占用 + 私家有效占用 − 容量`：先按“最晚上车”结束公共车位（乘客回到排队），剩余超额再按“最晚上车”把私家车位标记 `overflowed` 并通知车主。

**乘客播放路由**

1. 乘客先通过合同 §8 的全部门控与 PlaybackInfo 证明（含 §4.7 补查），车位逻辑不放宽任何既有检查；读取投影分组，模式为车位模式时用一次联表查询取齐其 `active` 车位、车主用户、车主账号与车主分组策略，不为车位判定新增额外数据库往返；`personal` / `system` 用户不执行该查询。
2. 车位不可服务或不存在时回退 Emby，决策日志新增固定枚举 `fallback/direct_play/seat_missing`（无车位或排队）与 `seat_unavailable`（车位不可服务），附 `seatId`。
3. 账号归属校验：账号 `owner` 必须等于车位的 `host_user_id`；其余条件沿用 `validatePlaybackRouteAccount`。
4. 并发准入（Redis 单脚本原子判定）：账号总占用 `<` 车主有效路数；账号乘客合计 `<` 车主有效路数 − 1；乘客本人占用 `<` 乘客分组正数 `SimultaneousStreamLimit`（0 不限）。**角色由“会话指纹在账号乘客索引中且分数大于当前时间”判定，会话值格式不变**。乘客索引是与账号 leases 同分数（过期时间）的 ZSET，作为独立键传给 reserve / transition / release / stop / confirm / usage，逐脚本核对键位，避免与可选设备键冲突：乘客会话在所有写入账号 leases 分数的位置（reserve 新建与续期、confirm、transition）同步 ZADD 并与其他索引一起 PEXPIRE，在 release / stop / 同设备旧租约回收 / 过期清理路径同步删除；`MemoryLeaseStore` 同样实现。部署前已存在的会话不在索引中，按车主处理；回滚时旧代码忽略该索引。拒绝沿用 `fallback/direct_play/account_concurrency_exceeded`，补充 `concurrencyScope=account|passengers|passenger`。
5. 转存准入：乘客本人分组额度为总额；附加范围为 `seat-account-<accountId>`（全车乘客小时/每日总量，按账号 ID 计；同一 115 账号解绑重绑后额度重新计算，属于接受的边界）与兼容模式下的 `compat-user-<乘客>`，不使用车主的 `compat-account-*`，附加范围仍不超过 2 个。车主本人转存只走自己的额度与原兼容范围。范围拒绝按类型返回独立错误与日志码（`seat_quota_exceeded` / `compatibility_quota_exceeded`）。
6. 转存写入车主目标目录，任务 `playback_account_id` 记车主账号，转存日志带 `seatId` 与乘客 `userId`；随后复用查重、302 与容量清理。

**公共车位排队与分配（第二期）**

1. 入队：乘客成为 `pool_seat` 且无 `active` 车位时写入 `p115_seat_queue`，`queued_at` 为首次发现的时间；公共车位因系统原因结束（宽限换车、超额、车主不合格）时以原 `joined_at` 重新入队，优先于新乘客；乘客主动退车或被强制下车时以当前时间重新入队。
2. 触发：入队、空位出现、车主增加公共车位数或容量恢复、每小时任务。
3. 按 `queued_at` 先到先分配；为每位乘客选择候选车主：账号可服务、可用公共 `> 0`、不在 `p115_seat_exclusions` 有效期内、近 30 天与乘客在 `emby_access_tokens` 无相同非空 `device_id`；按可用公共数降序、近 7 天健康采样比例降序、账号 ID 排序。
4. 事务内按锁顺序锁定车主行与乘客，复核后写入车位并出队；提交后通知双方。
5. 乘客主动退车或被管理员强制下车时写入排除记录，有效期 `P115_SEAT_EXCLUSION_DAYS`。

**私家车位上车**

1. 邀请码为 16 字节随机值（展示为 base32），只存 SHA-256；同一用户每小时最多 10 次尝试，连续 5 次失败锁定 1 小时；错误不区分不存在、过期或已用。
2. 在 `p115_seat_hosts` 行锁内复核：邀请码有效、账号可服务、可用私家 `> 0`、乘客模式为 `private_seat` 且类型权益有效、乘客无 `active` 车位；成功后邀请码作废。

**每小时任务（`CRON_ENABLED`，每小时第 5 分钟，`CRON_TIMEZONE`）**

1. 按规则表对账全部 `active` 车位，维护 `unavailable_since`、`overflowed`、`passenger_unavailable_since`，执行超额与解除算法，结束保留期届满的私家车位。
2. （第二期）排队对账：有效模式为 `pool_seat`、无 `active` 车位且不在队中的用户入队；不再是 `pool_seat` 或类型权益失效的用户出队。
3. （第二期）为每个开启共享的车主 upsert 本小时采样：`healthy_pool_seats` = 当前可服务且账号状态为 `active`（冷却中不计）的公共车位数，并记录车主有效分组快照。采样为该时刻瞬时状态。
4. （第二期）执行排队分配，清理过期的采样、运行记录与排除记录；第一期只清理过期的通知去重记录。
5. （第二期）写入 `p115_seat_cron_runs` 本小时记录。

**逐日结算（第二期；`CRON_ENABLED`，每日 00:30，`CRON_TIMEZONE`）**

1. 只处理已结束的自然日（不含运行当天）：对近 7 天内、当日有该车主采样但尚无任何名额记录的（账号, 日期）补生成名额 `slot = 1..N`（N 为生成时 `P115_SEAT_CREDIT_MAX_SEATS` 配置），漏跑的日期因此会被补算：`healthy_hours(slot)` = 当日 `healthy_pool_seats >= P115_SEAT_CREDIT_MIN_POOL_SEATS + slot - 1` 且该小时存在平台运行记录的小时数（默认 `MIN=2, MAX=1`，即单小时至少保持 2 个健康公共车位才计入当日免续费健康小时，避免单车位 1 换 1 倒挂与白嫖）；`sampled_hours` = 当日平台运行小时数（`p115_seat_cron_runs` 条数），车主未开共享、无采样的运行小时按 0 计；`day_hours` = 当日实际小时数，仅作审计。
2. 判定：平台运行小时 `< 12` → `skipped(insufficient_samples)` 并输出平台侧告警日志；`healthy_hours / sampled_hours < P115_SEAT_CREDIT_HEALTHY_HOURS / 24` → `skipped(below_threshold)`；否则 `pending`。不达标也写记录，车主可见原因。平台停机缺失的小时不计入分母，车主关闭共享的小时计入分母。
3. 处理近 7 天内全部 `pending` / `failed`：在车主用户行锁事务中实时 `Resolve`（含等级补全）车主当前有效分组；授予失败时事务回滚，在独立事务中把记录写为 `failed`：
   - `host_user_id` 为空（车主已删除）→ `skipped(host_deleted)`；
   - 有效分组模式不是 `personal` 或无有效权益 → `skipped(group_not_personal)`；
   - 该分组 holding 已被观看保号作废 → `skipped(retention_invalidated)`（防御性分支：`Resolve` 本身已跳过作废 holding，正常情况下不会命中）；
   - 调用 `GrantLocked` 授予当前有效分组 1 天，`source_key = p115-seat-credit:<accountId>:<date>:<slot>`：成功 → `credited`，写入 `granted_plan_group`；`ErrAlreadyOwned` → `skipped(permanent)`；`ErrGroupsNotReady` 或其他错误 → `failed`、`attempts + 1`，超过 7 天不再自动重试，由管理员手动处理。
4. 提交后按需触发 Emby Policy 同步与通知，失败沿用现有失败记录机制。

**通知（API 进程车位服务编排，提交后 fire-and-forget，去重键写入 `p115_seat_notifications`）**

- 乘客：上车、下车（含原因，含保留期届满）、换车完成（第二期）、车位不可服务持续超过 1 小时、私家车位保留期到期前 2 天（乘客侧与车主侧各一次；保留天数下限为 3）。
- 车主：账号不可服务持续超过 1 小时（补足 `p115alert` 只通知 `expired` 的缺口）、私家车位保留期到期前 2 天与届满结束、私家车位超额待处理；公共乘客变动与结算失败（每条记录首次失败一次）为第二期。
- 发送语义为至多一次。不可服务类去重键为 `(车位或账号, unavailable_since)`，超额为 `(车位, overflowed_at)`；由每小时任务检测，不跟随冷却抖动。用户未绑定 Telegram 时跳过并记录日志。

**容量清理调整**

- 开启共享的账号不再因账号上存在租约而整体跳过，只按文件 24 小时访问保护判断；未开启共享的账号保持现状。
- 已知边界：单次播放连续超过 24 小时且期间无新的复用请求时，文件可能在播放中被删除，客户端重新请求后重新转存。

### 5. 失败路径与边界条件

- Redis 不可用：沿用现状，停止 115 加速、回退 Emby；车位关系、采样与结算不依赖 Redis。
- 车位在播放中结束或变为不可服务：已建立的 CDN 连接不切断；已有租约会被同会话 Playing/Progress 持续续活并继续占用该账号乘客路数，直到 Stopped 或 TTL，期间新上车乘客可能被 `passengers` 范围拒绝，属于已知边界。§4.7 只重建证明，同会话后续视频请求在 DirectPlay 路由阶段按实时判定回退 Emby。
- 采样补跑或重启：按 `(host_account_id, hour_start)` upsert，不重复计数；`hour_start` 为 `timestamptz`，夏令时回拨日两个本地 01:00 不冲突。
- 结算重试：名额按车主与日期确定、`source_key` 幂等，重试不重复授予。
- 冷却抖动：冷却中账号仍算可服务，不触发换车计时与通知，但该小时不计健康。
- 权益投影延迟：路由在投影更新前可能继续服务已过期乘客或车主，与现有到期行为一致；对账、采样、结算使用实时 `Resolve`，不因投影延迟多计回报。
- 兼容范围语义：账号级兼容上限 `P115_COMPAT_ACCOUNT_*` 只约束车主本人的兼容转存；账号整体兼容转存上限变为车主兼容额度加车位总量，需写入配置参考。
- Provider 数据面限流按 Provider UID 共享，乘客的转存与取链会消耗车主的令牌，可能增加车主起播延迟（未证实）；由车位转存总量与路数限制约束，上线后观察。
- 防套利：分配排除与车主有设备重叠的乘客；公共车位定价不低于车主分组日均价格由管理员负责。
- 名额与车位转存范围按账号 ID 计：车主同日解绑重绑可产生两份名额记录，属于接受的低概率边界。
- 兼容性：`personal` / `system` 现有测试保持通过；车位模式不会落入管理员共享账号查询分支。

### 6. 分期交付

多人共用一个 115 账号在真实环境下是否稳定、是否触发风控，是整个功能的前提，且个人账号路由与 Redis 配额的真实验收尚未完成。为先验证前提、再投入排队分配与自动延长权益，按两期交付。

第一期（私家车位）：

- 分组模式 `private_seat`；车主开启共享、设置私家车位数、邀请码上车、移除乘客、乘客退车。
- 乘客路由到车主账号、并发准入（乘客索引、车主保留 1 路、乘客本人上限）、车位转存范围、容量清理调整。
- 规则表的私家车位一列、两侧保留期、超额标记，每小时对账任务（只含对账与通知去重清理）。
- 数据：`p115_seat_hosts`、`p115_seats`、`p115_seat_invites`、`p115_seat_notifications`；配置表中标注为“一”的 5 个键。
- 接口：车主配置、邀请码、移除乘客、乘客车位查询 / 上车 / 退车、账号与用量接口的乘客视图、管理端车位列表与用量、强制下车及强制关闭车队；Web 车主“车队”分段（含受限状态）、乘客视图、管理端车位分段；Bot 私家车位通知。
- 出口条件：第一期手工验证完成，且部署后至少有一个车主账号带真实乘客连续运行 14 天，期间没有因乘客使用导致该账号进入冷却、`error` 或 Cookie 失效；结论记入[端到端参考](../../reference/p115-playback-end-to-end-flow.md)。观察期内出现无法通过路数与转存限制约束的风控问题时停止第二期，本方案按实际结论收口。

第二期（公共车位，第一期出口条件满足后开始）：

- 分组模式 `pool_seat`、公共车位数、排队与分配、换车与排除期、规则表的公共车位一列；公共池可用空位统计与 `P115_SEAT_POOL_SALE_GUARD_ENABLED` 限售保护（支付下单与购买页展示可用状态，避免池满继续售卖导致长期排队）。
- 每小时任务的排队对账、健康采样、分配与运行记录；逐日结算与车主权益延长（含 `P115_SEAT_CREDIT_MIN_POOL_SEATS` 最低公共车位数门槛）。
- 数据：`p115_seat_queue`、`p115_seat_exclusions`、`p115_seat_host_hour_samples`、`p115_seat_cron_runs`、`p115_seat_credit_days`，`p115_seat_hosts.pool_seat_count` 与分组模式约束扩展；配置表中标注为“二”的 6 个键。
- 接口：`poolSeatCount`、车主结算记录、管理端结算列表与重试；Web 结算分段；Bot 公共车位与结算通知。
- 开工前须先确认的口径：
  - `P115_SEAT_CREDIT_MAX_SEATS` 为 0 期间的日期，调回正数后是否补生成名额。
  - 可分配车主很少时，乘客主动退车后被排除期挡在队列中的处理（提示、豁免或缩短排除期）。

## 影响范围

- API：模型与 migration（含 CHECK 重建、`tableChecks`、指纹）；`p115account`（路由显式分支、策略校验、回调接口、用户接口乘客视图、清理容量清空限制）；`p115quota`（乘客索引、车位转存范围、错误区分，Lua 与内存 fake）；`directplay`（车位路由、诊断归属值、转存归因日志）；`playbackgateway`（日志白名单、`playbacksource`）；`p115ops` 清理规则；`payment` 分组模式校验与修改保护、默认分组与注册分组限制；兑换码注册分组校验；各分组变化钩子；新服务 `p115seat`；用户与管理 API；两个定时任务；`BotNotifier` 新方法；关键路径日志（`userId`、`seatId`、`hostAccountId`、分支原因）。
- Web：账号中心 115 页签 `P115AccountSection` 的车主“车队”分段与乘客视图；管理端 `/console/p115-seats` 车位与结算列表；`PlanGroupsView` 的 `isValidP115Policy`、模式选项与标签；`types/api.ts` 模式类型。前端实现必须遵守 Ember 风格，设计与交互基线以 [docs/reference/web-design-guide.md](../../reference/web-design-guide.md) 为准，提示文案遵守文案克制规则。
- Bot：车位通知 `/notify/*` 入口与模板。
- 配置/部署：11 个设置中心配置项（第一期 5 个、第二期 6 个），无新环境变量；两个定时任务受 `CRON_ENABLED` 控制（第一期只有每小时对账）；两期各一份 migration；`scripts/gateway-capture/logs.py` 只放行 `concurrencyScope` 与新枚举值，不放行 `seatId`。
- 文档：`docs/system-architecture.md`；`docs/reference/emby-playback-proxy-contract.md`（§8 并发口径；§9 新增 `seat_missing` / `seat_unavailable` 与 `concurrencyScope`，`local` 行沿用的 reasonCode 补充车位枚举，并把 `fallback/direct_play` 行补齐到与代码一致）；`docs/reference/p115-playback-end-to-end-flow.md`（并发门控口径、车位路由）；`docs/reference/configuration-reference.md`（新配置与兼容范围语义）；API 参考。

## 验证方式

### 分阶段验收

1. **开发期间**。按[端到端参考 12.1](../../reference/p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单)并行补证。现有样本覆盖个人账号达到并发上限、共享账号合计限制、活跃租约与索引到期时间一致、成功计额与任务归属匹配。正常计额不能证明临界值、退款或晚到提交正确。
2. **第一期正式开放前**。用受控账号核对路由隔离、并发调整、暂停到期与同设备重播。隔离环境验证额度边界、失败释放、晚到成功、Redis 故障回退与恢复。核对下文私家车位手工场景，发现影响车主保护或计额的问题须先修复并复验。
3. **运行观察**。开放前后分别对比 Redis 内存峰值及 `evicted_keys` 增量，单独记录 `expired_keys`。实例累计淘汰数不能证明车位数据丢失。无需预先扩容、拆分实例或更改淘汰策略。第二期仍受第 6 节连续 14 天观察条件约束，已有普通播放样本不计入观察期。

### 编译/测试

API（`services/api`：`go test ./...`、`go vet ./...`、`go build ./...`，先写失败测试，外部依赖全部 fake）必须覆盖：

- 权限：验证个人车主操作与后台处置的区别、运营自涉与空白原因拒绝、普通用户直调、仅超级管理员可关闭他人车队、运营撤权后旧会话拒绝、敏感字段隐藏及管理审计。
- 路由：车位可服务各分支、车位判定只执行一次查询且 `personal` / `system` 不执行、归属校验、车位模式永不选中管理员共享账号、旧模式值回退、`personal` / `system` 回归；新增 `reasonCode` 与 `concurrencyScope` 的固定枚举合同测试；§4.7 补查后乘客角色不丢失。
- 设备重播：覆盖有、无设备指纹两条路径。回收旧准备或暂停租约时同时释放乘客占用，旧活跃会话及其他设备的占用保持不变，确认操作不得覆盖乘客索引。
- 并发：乘客合计、车主保留 1 路、乘客本人上限；Lua 与 `MemoryLeaseStore` 在全部脚本上的乘客索引一致性与释放路径；乘客播放超过 30 秒与超过 16 分钟后乘客合计和车主保留路不变；部署前旧会话按车主处理、回滚兼容。
- 转存：车位范围与兼容模式叠加、车主兼容额度不受乘客影响、错误码区分。
- 状态流转：规则表每一行及优先级，含乘客删除与 Emby 硬禁用、车主禁用、乘客转为车主、替换 Cookie 关闭共享，含 `private_seat` 到期回落到默认 `system` 分组时进入保留期、车主 `personal` 到期回落时进入宽限、容量降为 0 走宽限、超额算法、互转、排队与排除期、用户删除。
- 私家保留期：车主或乘客被更高分组盖过时车位保留且不可服务、解除后恢复；车主侧账号不可服务恢复后恢复；两侧各自连续超过 `P115_SEAT_PRIVATE_RETAIN_DAYS` 时结束并通知双方；保留期车位计入私家占用；受限状态下车主只能查看、移除乘客和关闭共享。
- 钩子与锁：各入口钩子在原事务提交后执行，钩子失败不回滚原业务；权益授予与车位写入并发、用户删除与车位写入并发不死锁。
- 分配与邀请：并发分配不超卖、容量公式、`overflowed` 私家优先于公共分配恢复、保留期车位计入占用、设备重叠排除、FIFO、排队对账入队与出队、邀请码限流与锁定。
- 实时判定：`ErrGroupsNotReady` 时不结束车位、不出队、结算记 `failed`；投影与实时模式不一致时不分配、不计健康；车位模式不能设为默认或注册分组。
- 采样与结算（第二期）：不为运行当天生成名额、无平台运行记录的小时不计健康、采样幂等与补跑、平台运行小时分母、关闭共享小时计入分母、漏跑日期补生成、夏令时、名额统计、阈值与 `insufficient_samples`、授予失败在独立事务写 `failed`、作废权益跳过、当前分组授予、各错误映射、7 天重试窗口、`source_key` 幂等。
- 共享配置写入不改变 `p115_accounts` 的 `updated_at` / `config_version`；钩子缺失时每小时对账兜底；共享与非共享账号的清理差异；共享开启时禁止清空清理容量。

PostgreSQL 集成（`EMBER_INTEGRATION_DATABASE_URL` 隔离库）：migration 幂等与 CHECK 重建、partial unique、外键删除语义、并发分配、结算幂等。

Web（`services/web`）：`npm run test`、`npm run build`，覆盖分组模式校验与标签、车主与乘客视图分支。

Bot（`services/bot`）：`python -m py_compile main.py`、`python -m pytest tests`，新模板与入口测试，不访问真实 Telegram。

### 手工验证（需单独授权的真实环境）

第一期：

- 车主开启共享（需已配置清理容量）、生成邀请码，私家乘客上车后播放走车主账号 302，文件进入车主目标目录。
- 乘客占满后车主仍可播放 1 路；乘客转存达到全车总量后回退 Emby，车主转存不受影响。
- 车主账号失效后乘客回退 Emby、车位保留，恢复后乘客无需重新上车即可继续走车主账号。

第二期：

- 公共乘客排队与分配、退车后换到其他车主、车主账号失效后回退 Emby、宽限期后换车。
- 次日结算为车主当前分组延长 1 天，重复执行不重复授予。

## 实施进度

- 已完成：口径确认、计划编写、三轮系统性 review 与修订；2026-12-12 确认分两期交付、车主侧保留期与受限入口、被更高分组盖过时保留车位，并补入钩子提交后执行、单次路由查询与结算修正；同日确认第一期出口条件增加 14 天观察期；2026-12-17 对齐简化运营口径（第一期先落地私家车位，第二期公共池补充最低健康公共车位数门槛与无空位限售保护）。
- 2026-12-26 确认运营权限和分阶段验收，剩余验证与第一期开发并行。
- 第一期剩余：开发 API（模型与 migration、准入、路由、车位服务、每小时对账、接口）、Web 和 Bot、同步参考文档与合同并完成系统性 review。代码提交后按项目规则询问是否创建部署后验收 Issue，再进行第一期手工验证与 14 天观察。
- 第二期剩余：确认「6. 分期交付」列出的两项口径；公共车位、排队分配、采样与结算的全部实现、测试、文档与验收。
- 归档条件：两期的代码、测试、参考文档收口并通过系统性 review（或第一期出口条件不满足、按实际结论收口）；真实环境手工验证结果记录到现行参考文档（未执行的保留为验收边界）。

## 落地后文档处理

- 车位模型、路由、并发门控与状态流转提炼到 `docs/system-architecture.md` 与 `docs/reference/p115-playback-end-to-end-flow.md`。
- 配置项与兼容范围语义写入 `docs/reference/configuration-reference.md`。
- 满足归档条件后，本方案移入 `docs/archive/plan/architecture/`。
