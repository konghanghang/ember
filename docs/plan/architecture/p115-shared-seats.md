# 115 共享车位实现方案

> 状态：口径已确认，待开发
> 负责人：Ember
> 更新时间：2026-12-09（按系统性 review 修订：转存与并发准入、结算模型、状态流转规则表、删除语义、通知、邀请码、防超卖、清理与防套利）

## 背景

Ember 的 115 直连播放目前只有两种账号来源：

- `personal`：用户绑定自己的 115 playback 账号，只给本人使用。
- `system`：管理员全局共享 playback 账号，按套餐分组整体路由。

没有自备 115 会员的用户只能依赖管理员账号，规模和成本都压在管理员身上；而已经绑定个人账号的用户，其账号空闲的播放路数和会员权益无法安全地分给别人。用户之间直接传递 Cookie 不仅暴露网盘内容，多人多地使用还会触发 115 风控。

本方案引入“共享车位”：已绑定个人账号的用户（车主）可以在自己的账号上开放车位，没有 115 会员的用户（乘客）坐上车位，用车主账号完成转存和 302 直连；乘客拿不到车主的 Cookie，也看不到车主网盘里的其他内容。

## 目标

1. 车主可以在个人 playback 账号上开放车位，车位分为私家车位（车主邀请）和公共车位（系统分配）。
2. 乘客播放时路由到所在车位的车主账号，复用现有转存、查重、302、租约、配额和容量清理链路。
3. 公共车位按“乘客实际可被服务且账号健康”逐日结算，自动为车主延长权益。
4. 车主账号受硬性保护：车位数不超卖、车主保留 1 路、乘客转存总量受限，均由系统强制执行。
5. 车主账号不可用时乘客不中断播放，公共车位乘客在宽限期后自动换车。
6. 乘客身份、价格和续期完全接入现有套餐分组、权益、兑换码和支付体系。

## 非目标

- 不新增账号类型；车主账号就是现有个人 playback 账号，管理员共享账号继续只服务 `system` 模式。
- 不处理车主与私家车位乘客之间的费用，Ember 不经手、不记录。
- 不按乘客拆分转存目录，不向车主隐藏目标目录里的文件名。
- 不向车主展示乘客 IP；防共享依靠现有设备管理、客户端黑名单与本方案的路数硬限制。
- 乘客没有可用车位时不借用管理员共享账号。
- 不做积分、现金分成或资源上传换回报；不做乘客上传分享链接。
- 不校验公共车位定价与车主分组价格的关系，定价由管理员负责。
- 不修改 302 直连决策、转存起播许可、Emby 回退语义，以及现有 `personal` / `system` 的路由、并发、额度行为。

## 当前事实

以 2026-12-09 `master` 代码为准：

- 相关文档：[115 Cookie 直连播放端到端流程](../../reference/p115-playback-end-to-end-flow.md)、[115 直连播放运维与稳定性（阶段二）](./p115-direct-play-operations.md)、[系统架构](../../system-architecture.md) §5.16.1 / §5.24、[配置参考](../../reference/configuration-reference.md)。
- 套餐模式：`plan_groups.p115_playback_mode`（`varchar(20)`）只接受 `personal|system`。校验点：`services/payment/plan_groups.go`（分组保存，允许管理员原地修改模式）、`services/p115account/personal_store.go` 的 `validatePersonalPlanPolicy`（被 `GetPersonalAccount`、`GetPersonalUsage` 等用户接口依赖）、`personal_configuration.go`。Web `types/api.ts` 的模式类型只有两个值，`PlanGroupsView.vue` 把非 `system` 一律显示为“用户个人账号”。
- 播放路由：`p115account.Service.ResolvePlaybackRoute` 读取用户有效分组策略和唯一 playback 账号元数据；`validatePlaybackRouteAccount` 对 `personal` 要求 `owner = 本人`，对 `system` 要求 `owner IS NULL`，其他模式拒绝并回退 Emby。`personal` 有效并发为 `min(账号配置, 正数 SimultaneousStreamLimit)`。`directplay/service.go` 只有诊断字段按模式分支，播放主链路与模式无关。
- 并发租约：`p115quota` 的 Redis Lua（reserve / transition / release / stop / confirm / usage）与 `MemoryLeaseStore` 只按账号占用准入；会话值编码 `account|user|state|expiresAt`；用户索引只用于展示和归因。参考文档明确“不新增 Gateway 用户级总并发门控”。
- 转存额度：用户小时/每日额度来自分组；`validateTransferScopes` 最多允许 2 个附加范围，每个范围小时额度 `1..100`、每日 `1..1000`。兼容模式固定使用 `compat-user-<userId>` 与 `compat-account-<Provider UID HMAC>` 两个附加范围；任一附加范围被拒都返回 `ErrCompatibilityQuotaExceeded`；`ErrTransferLimitInvalid` 被映射为 Redis 不可用。
- 权益：`entitlement.Resolve` 按分组等级选出最高有效分组；全部到期时用户 `plan_group` 不变，只把资源访问置为 false。`GrantLocked` 在调用方事务与用户行锁内授予，按 `sourceKey` 幂等；授予被永久权益覆盖时返回 `ErrAlreadyOwned`，分组等级未就绪时返回 `ErrGroupsNotReady`。
- 容量清理：`p115ops.CleanupService` 每日按 `playback_account_id + target_parent_id` 清理 `active` 账号下 Ember 转存的文件；账号上存在任何播放租约时整体跳过；`last_accessed_at` 在 24 小时内的文件不删，复用已有文件时 `TouchSucceeded` 按分钟刷新访问时间。`playback_transfer_tasks` 不记录用户 ID。
- 告警：`p115alert.Dispatcher` 只在账号进入 `expired` 时通知个人账号所有者；`error`、`cooling_down` 只通知管理员；不通知其他用户。
- 设备：`emby_access_tokens` 记录 `user_id`、`device_id`、`last_seen_at`。
- 删除：用户为物理删除；个人账号解绑写 revoked tombstone 并清空 `owner_user_id`（`ON DELETE RESTRICT`）；用户删除顺序为 Token 撤销 → tombstone → Emby 删除 → Ember 用户删除。
- 定时任务：`app/cron.go` 受 `CRON_ENABLED` 控制，调度器使用 `SkipIfStillRunning`。schema 指纹在 `db/db.go` 的 `schemaFingerprintColumns/Indexes` 登记。
- 验证现状：个人账号路由与 Redis 配额只有 fake/单元证据，真实服务和客户端验收仍在[端到端参考 12.1](../../reference/p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单) 待执行。

## 术语

| 术语 | 含义 |
|---|---|
| 车主 | 拥有个人 playback 账号并开启共享的普通用户 |
| 乘客 | 有效分组模式为 `pool_seat` 或 `private_seat` 的普通用户 |
| 车位 | 乘客与车主账号之间的一条占用关系，分 `private`（私家）和 `pool`（公共） |
| 车主有效路数 | `min(账号 maxConcurrentStreams, 车主当前有效分组正数 SimultaneousStreamLimit)` |
| 车位容量 | `车主有效路数 - 1`，与管理员单账号车位上限取较小值；私家 + 公共车位数不得超过它 |
| 车主合格 | 账号未 revoked、共享开启，且车主当前有效分组模式为 `personal` |
| 账号可服务 | 车主合格、账号 `enabled` 且状态为 `active` 或冷却中、车主有有效权益、车主有效路数 `>= 2` |
| 乘客可服务 | 乘客 `is_active`、有有效权益、有效分组模式与车位类型匹配（`pool_seat↔pool`，`private_seat↔private`） |
| 车位可服务 | 账号可服务、乘客可服务，且该车位未因容量下降被标记为超额 |

## 方案设计

### 1. 用户可见行为

**车主**

- 在 `/console/p115` 新增“车队”分段，仅当个人账号已启用且有效分组为 `personal` 时显示。
- 可开启/关闭共享，设置公共车位数与私家车位数；两者之和不超过车位容量。车主有效路数为 1 时不能开启共享。
- 开启共享时必须确认风险提示（一句）：多人共用 115 会员可能触发风控或违反 115 使用条款，风险由车主承担。
- 可生成一次性私家车位邀请码，可移除私家车位乘客；不能移除单个公共车位乘客。
- 主动调低私家车位数到当前私家乘客数以下时拒绝保存，需先移除乘客；调低公共车位数时最晚上车的公共乘客先下车并立即重新分配。
- 可查看乘客列表：用户名（脱敏）、车位类型、上车时间、当前播放路数、近期设备数；不展示 IP。
- 可查看公共车位逐日结算记录（日期、健康小时、结果与原因）。

**乘客**

- `pool_seat` 用户：权益生效后由系统自动分配公共车位；暂无空位时显示排队状态，期间回退 Emby 播放。
- `private_seat` 用户：输入车主提供的邀请码上车；未上车前回退 Emby 播放。
- 可查看当前车位状态（类型、车主昵称脱敏、可服务/不可服务/排队/保留中）和同车人数，可主动退车。
- 隐私告知（一句）：邀请码输入处、首次分配通知与车位视图中说明“车主可以看到你观看过的文件名和设备数量”。建议管理员在车位套餐描述中写明同一内容。
- 乘客视图不显示个人账号绑定流程；`/p115-usage` 等现有接口对乘客返回其本人在车位上的用量，不再报错。

**必须保持不变**

- `personal`、`system` 用户的路由、并发、额度、清理和回退行为不变；未开启共享的个人账号与现状一致。
- 车主本人的转存额度与兼容子限额不因开启共享而减少；车主永久保留 1 路播放。

### 2. 数据与模型

新增 SQL migration（`infrastructure/database/YYYYMMDD_NN_p115_shared_seats.sql`，幂等），GORM 模型显式列名，新列与索引登记 schema 指纹：

- `plan_groups.p115_playback_mode`：允许值扩展为 `personal|system|pool_seat|private_seat`；若存在数据库约束同步修改，历史数据不回填。
- `p115_accounts` 新增车主共享配置（仅个人 playback 账号使用；revoked tombstone 时清空）：`seat_sharing_enabled`、`pool_seat_count`、`private_seat_count`、`seat_sharing_acknowledged_at`、`seat_unavailable_since`。
- `p115_seats`：`id`、`host_account_id`（FK `RESTRICT`，账号不物理删除）、`host_user_id`（快照，FK `SET NULL`）、`passenger_user_id`（FK `SET NULL`）、`kind(private|pool)`、`status(active|ended)`、`overflowed`（容量下降导致的超额标记）、`joined_at`、`ended_at`、`end_reason`、`passenger_expired_at`（私家车位保留期起点）。partial unique：每个乘客至多一条 `active`。车位不物理删除。
- `p115_seat_invites`：`id`、`host_account_id`、`code_hash`（SHA-256）、`expires_at`、`used_by_user_id`（FK `SET NULL`）、`used_at`、`revoked_at`。
- `p115_seat_hour_samples`：`seat_id`、`hour_start`（`CRON_TIMEZONE` 整点）、`host_user_id`、`host_plan_group`、`healthy`。唯一键 `(seat_id, hour_start)`，写入为 upsert；保留 35 天后清理。
- `p115_seat_credit_days`：`id`、`host_user_id`（FK `SET NULL`）、`host_account_id`、`seat_id`（FK `SET NULL`）、`credit_date`、`slot`、`plan_group`（结算分组快照）、`healthy_hours`、`sampled_hours`、`day_hours`、`status(pending|credited|skipped|failed)`、`reason`、`source_key`、`attempts`。唯一键 `(host_user_id, credit_date, slot)` 与 `source_key`。
- 运行期配置（设置中心数据库配置，禁用环境变量回退，带范围校验，读取沿用五秒配置缓存口径）：

| 键 | 默认 | 范围 | 含义 |
|---|---|---|---|
| `P115_SEAT_MAX_PER_ACCOUNT` | 3 | 1..10 | 单账号车位上限 |
| `P115_SEAT_CREDIT_MAX_SEATS` | 1 | 0..10 | 每个车主每日最多结算的公共车位数，0 关闭结算 |
| `P115_SEAT_CREDIT_HEALTHY_HOURS` | 20 | 1..24 | 24 小时日所需健康小时数，非 24 小时日按比例折算 |
| `P115_SEAT_REASSIGN_GRACE_HOURS` | 24 | 1..168 | 公共车位换车宽限 |
| `P115_SEAT_PRIVATE_RETAIN_DAYS` | 7 | 1..30 | 乘客权益到期后私家车位保留天数 |
| `P115_SEAT_ACCOUNT_HOURLY_LIMIT` | 30 | 1..100 | 全车乘客每小时转存总量 |
| `P115_SEAT_ACCOUNT_DAILY_LIMIT` | 300 | 1..1000 | 全车乘客每日转存总量 |
| `P115_SEAT_INVITE_TTL_HOURS` | 24 | 1..168 | 私家车位邀请码有效期 |

### 3. 接口与边界

用户 API（普通用户 JWT，列表使用 `data`，字段 camelCase）：

- `GET /api/v1/user/p115-seats/host`：共享配置、车位容量、占用、乘客列表。
- `PUT /api/v1/user/p115-seats/host`：`{sharingEnabled, poolSeatCount, privateSeatCount, riskAcknowledged}`。
- `POST /api/v1/user/p115-seats/host/invites`：生成邀请码，响应只返回一次明文。
- `DELETE /api/v1/user/p115-seats/host/invites/:id`：撤销未使用的邀请码。
- `DELETE /api/v1/user/p115-seats/host/passengers/:seatId`：移除私家乘客；公共车位返回 `403`。
- `GET /api/v1/user/p115-seats/host/credits`：结算记录分页。
- `GET /api/v1/user/p115-seat`：乘客当前车位状态。
- `POST /api/v1/user/p115-seat/join`：`{inviteCode}`，仅 `private_seat` 用户。
- `DELETE /api/v1/user/p115-seat`：乘客退车。
- 既有 `GET /api/v1/user/p115-account`、`GET /api/v1/user/p115-usage`：对车位模式用户不再报策略错误，按乘客视图返回。

管理 API（管理员 JWT）：

- `GET /api/v1/admin/p115-seats`：按车主、乘客、类型、状态筛选。
- `POST /api/v1/admin/p115-seats/:seatId/end`：强制下车（公共车位随后重新分配）。
- `GET /api/v1/admin/p115-seat-credits`：结算记录筛选，可对 `failed` 手动重试。
- 分组保存：存在 `active` 车位的乘客或车主当前有效分组为该分组时，拒绝修改其 `p115PlaybackMode`，返回需先迁移用户的错误。

内部边界：

- 新服务包 `services/p115seat`：车位关系、邀请、分配、换车、采样、结算、通知编排；只依赖 `p115account`、`entitlement` 的读写接口，不直接调用 115。
- `p115account` 在解绑、Cookie 替换、启停、目录/并发变更后，通过注入的回调接口通知车位服务，避免包循环依赖；`validatePersonalPlanPolicy` / `applyPersonalPlanPolicy` 扩展车位模式。
- 分组变化钩子入口：支付履约、兑换码兑换、管理员权益调整、权益到期对账、分组等级与模式变更、用户启停与删除。钩子只用于加快生效，失败不阻塞原业务，由每小时对账兜底。
- `p115quota`：新增乘客租约维度与车位转存范围（见流程）。
- 通知：Go `BotNotifier` 新增车位事件方法，Bot 新增对应 `/notify/*` 入口与模板。

### 4. 关键流程

**状态判定三层**

1. 路由实时判定为准：每次播放按“车位可服务”实时计算，不满足即回退 Emby，不依赖车位表状态是否已更新。
2. 每小时任务全量对账：按下表处理全部 `active` 车位，结束、换车、标记超额与解除。
3. 事件钩子只加快生效；钩子缺失或失败时最迟一小时内由对账收口。

**状态流转规则表**

| 条件 | 公共车位 | 私家车位 |
|---|---|---|
| 车主解绑（revoked）、关闭共享，或车主有有效权益但有效分组模式不是 `personal` | 立即结束并重新分配 | 立即结束，通知乘客 |
| 账号不可服务（Cookie 失效、停用、error、pending、车主无有效权益、车主有效路数 < 2） | 设置 `seat_unavailable_since`；超过宽限期结束并重新分配 | 只通知车主和乘客，不自动结束 |
| 车位容量下降（车主降低并发或分组降级） | 最晚上车的超额公共乘客立即结束并重新分配 | 最晚上车的超额私家车位标记 `overflowed`，不可服务，通知车主处理；容量恢复后解除 |
| 乘客无有效权益 | 立即结束，空位释放给排队乘客 | 保留，记录 `passenger_expired_at`；保留期内续期恢复，期满结束并通知车主 |
| 乘客有有效权益但模式与车位类型不匹配（含 `private_seat↔pool_seat` 互转） | 立即结束；新模式为 `pool_seat` 时进入排队 | 立即结束；新模式为 `pool_seat` 时进入排队 |
| 乘客被禁用 | 立即结束 | 立即结束 |
| 乘客退车 / 车主移除私家乘客 / 管理员强制下车 | 结束；公共车位强制下车后乘客重新排队 | 结束 |
| 用户删除 | 先结束其全部车位（两种身份），车主的 `pending` 结算记为 `skipped(host_deleted)`，再按现有删除顺序 | 同左 |

**乘客播放路由**

1. 读取乘客有效分组：模式为 `pool_seat` / `private_seat` 时查询其 `active` 车位。
2. 实时判定车位可服务；否则回退 Emby，日志记录 `seatId`、原因。
3. 账号归属校验：车位模式要求账号 `owner` 为车位的 `host_user_id`；其余账号条件沿用 `validatePlaybackRouteAccount`。
4. 并发准入（Redis 单脚本原子判定）：账号总占用 `<` 车主有效路数；账号乘客合计占用 `<` 车主有效路数 − 1；乘客本人占用 `<` 乘客分组正数 `SimultaneousStreamLimit`（0 表示不限）。会话值新增角色位（owner/passenger），新增账号乘客索引；reserve / transition / release / stop / confirm / usage 全部脚本与 `MemoryLeaseStore` 同步维护，车主路径不受乘客索引影响。参考文档中“不新增用户级并发门控”改为“仅车位模式新增乘客维度门控”。
5. 转存准入：乘客本人分组额度为总额；附加范围为 `seat-account-<accountId>`（全车乘客小时/每日总量）与兼容模式下的 `compat-user-<乘客>`，不使用车主的 `compat-account-*`，因此附加范围仍不超过 2 个。车主本人转存只走自己的额度与原兼容范围，不计入车位总量。范围拒绝按类型返回独立错误与日志码（`seat_quota_exceeded` / `compatibility_quota_exceeded`），不再混同。
6. 转存写入车主目标目录，任务 `playback_account_id` 记车主账号；转存日志带 `seatId` 与乘客 `userId` 用于归因；随后复用查重、302 与容量清理。

**公共车位分配**

1. 触发：乘客权益生效或模式变为 `pool_seat`、公共车位结束、车主增加公共车位数或容量恢复、每小时任务。
2. 候选车主：车主合格且账号可服务、公共空位 `> 0`；排除近 30 天与乘客在 `emby_access_tokens` 中存在相同非空 `device_id` 的车主。
3. 排序：公共空位数降序，再按近 7 天健康采样比例降序，再按账号 ID。
4. 事务内锁定车主账号与乘客，复核空位与条件后写入车位；提交后通知双方。
5. 无候选时乘客保持排队，回退 Emby。

**私家车位上车**

1. 邀请码为 16 字节随机值（展示为 base32），只存 SHA-256；同一用户每小时最多 10 次尝试，连续 5 次失败锁定 1 小时；错误不区分不存在、过期或已用。
2. 在车主账号行锁内复核：邀请码有效、车主合格且账号可服务、私家占用 `<` 私家车位数、乘客模式为 `private_seat` 且可服务、乘客无 `active` 车位；成功后邀请码作废。

**每小时任务（`CRON_ENABLED`，每小时第 5 分钟，`CRON_TIMEZONE`）**

1. 按状态流转规则表对账全部 `active` 车位，维护 `seat_unavailable_since`、`overflowed`、`passenger_expired_at`。
2. 对每个公共车位 upsert 本小时采样：`healthy = 车位可服务 且 账号状态为 active`（冷却中的小时不计健康）；记录车主当时的有效分组快照。
3. 执行排队分配。
4. 清理 35 天前的采样。

**逐日结算（`CRON_ENABLED`，每日 00:30，`CRON_TIMEZONE`）**

1. 为前一自然日生成结算记录：每个车主取 `sampled_hours >= 12` 且 `healthy_hours / day_hours >= P115_SEAT_CREDIT_HEALTHY_HOURS / 24` 的公共车位，按 `healthy_hours` 降序、`seat_id` 升序取前 N 个，按 `slot` 写入 `pending`，选择结果随记录持久化，重试不重选；`sampled_hours < 12` 的日期记 `skipped(insufficient_samples)` 并输出平台侧告警日志。`day_hours` 按该日实际小时数（夏令时为 23 或 25）。
2. 处理近 7 天内全部 `pending` / `failed` 记录：在车主用户行锁事务中以快照分组调用 `GrantLocked` 授予 1 天，`source_key = p115-seat-credit:<hostUserId>:<date>:<slot>`。
3. 结果映射：成功 → `credited`；`ErrAlreadyOwned`（永久权益）→ `skipped(permanent)`；快照分组已不是 `personal` 模式 → `skipped(group_changed)`；车主已删除 → `skipped(host_deleted)`；`ErrGroupsNotReady` 或其他错误 → `failed`，`attempts + 1`，超过 7 天不再自动重试，由管理员手动处理。
4. 提交后按需触发 Emby Policy 同步与通知，失败沿用现有失败记录机制。

**通知（API 进程内由车位服务编排，提交后 fire-and-forget）**

- 乘客：上车、下车（含原因）、换车完成、车位不可服务持续超过 1 小时、私家车位保留期即将到期。
- 车主：公共乘客变动、账号不可服务持续超过 1 小时（补足 `p115alert` 只通知 `expired` 的缺口）、私家车位超额待处理、结算失败。
- 不可服务类通知按 `(seatId 或 accountId, 不可服务起点)` 去重，每段不可服务只发一次；由每小时任务检测，不跟随冷却抖动。用户未绑定 Telegram 时跳过并记录日志。

**容量清理调整**

- 开启共享的账号不再因账号上存在播放租约而整体跳过清理，只按文件判断，保留 24 小时访问保护；未开启共享的账号保持现状。
- 已知边界：单次播放连续超过 24 小时且期间没有新的复用请求时，文件可能在播放中被删除，客户端重新请求后重新转存。

### 5. 失败路径与边界条件

- Redis 不可用：沿用现状，停止 115 加速、回退 Emby；车位关系、采样与结算不依赖 Redis。
- 采样任务被跳过或进程重启：采样按 `(seat_id, hour_start)` upsert，补跑不重复计数；缺失小时不计入 `sampled_hours`，平台停机不直接惩罚车主，不足 12 小时的日期跳过结算。
- 分配并发：partial unique 保证乘客至多一个 `active` 车位；空位计算在车主账号行锁内完成，防止超卖。
- 结算重试：选择结果持久化、`source_key` 幂等，重试不会突破每日车位数，也不会重复授予。
- 冷却抖动：冷却中账号仍算可服务，不触发换车计时和通知，但该小时不计健康。
- 防套利：分配排除与车主有设备重叠的乘客；定价前提为公共车位套餐价格不低于车主分组的日均价格，否则逐日结算可能形成套利，由管理员定价时负责。
- 兼容性：旧代码遇到新模式值时播放路由回退 Emby；所有新模式分支必须有测试覆盖，`personal` / `system` 现有测试保持通过。

## 影响范围

- API：模型与 migration、schema 指纹、`p115account`（路由、策略校验、回调接口、用户接口乘客视图）、`p115quota`（乘客租约维度、车位转存范围、错误区分，Lua 与内存 fake）、`directplay`（车位路由、诊断归属值、转存归因日志）、`p115ops` 清理规则、`payment` 分组模式校验与修改保护、各分组变化钩子入口、新服务 `p115seat`、用户与管理 API、两个定时任务、`BotNotifier` 新方法、关键路径日志（`userId`、`seatId`、`hostAccountId`、分支原因）。
- Web：`/console/p115` 车主“车队”分段与乘客视图；管理端车位与结算列表；`PlanGroupsView` 模式选项与标签、`types/api.ts` 模式类型。前端实现必须遵守 Ember 风格，设计与交互基线以 [docs/reference/web-design-guide.md](../../reference/web-design-guide.md) 为准，提示文案遵守文案克制规则。
- Bot：车位通知 `/notify/*` 入口与模板。
- 配置/部署：8 个设置中心配置项，无新环境变量；两个定时任务受 `CRON_ENABLED` 控制；日志采集工具的固定枚举白名单需放行新的归属值与错误码。
- 文档：`docs/system-architecture.md`、`docs/reference/p115-playback-end-to-end-flow.md`（并发门控口径、车位路由）、`docs/reference/configuration-reference.md`、API 参考。

## 验证方式

### 前置验收

- 先完成[端到端参考 12.1](../../reference/p115-playback-end-to-end-flow.md#121-个人账号与-redis-待验收清单) 中个人账号路由、Redis 租约与配额的真实验收；未完成前车位功能只能有 fake 证据。

### 编译/测试

API（`services/api`：`go test ./...`、`go vet ./...`、`go build ./...`，先写失败测试，外部依赖全部 fake）必须覆盖：

- 路由：车位可服务判定各分支、归属校验、旧模式值回退、`personal` / `system` 回归。
- 并发：乘客合计、车主保留 1 路、乘客本人上限；Lua 与 `MemoryLeaseStore` 在 reserve / transition / release / stop / confirm / usage 上的一致性，停止与过期后乘客计数正确释放。
- 转存：车位范围与兼容模式叠加、车主兼容额度不受乘客影响、错误码区分。
- 状态流转：规则表每一行，含多分组降级、`private_seat↔pool_seat` 互转、容量下降、保留期、用户删除顺序。
- 分配与邀请：并发分配不超卖、设备重叠排除、邀请码限流与锁定、行锁内容量复核。
- 采样与结算：采样幂等与补跑、夏令时日长、阈值折算、选择持久化、各错误映射、7 天重试窗口、`source_key` 幂等。
- 钩子缺失时每小时对账兜底；清理规则对共享与非共享账号的差异。

PostgreSQL 集成（`EMBER_INTEGRATION_DATABASE_URL` 指定的隔离库）：migration 幂等、partial unique、外键删除语义、并发分配、结算幂等。

Web（`services/web`）：`npm run test`、`npm run build`，覆盖分组模式标签、车主与乘客视图分支。

Bot（`services/bot`）：`python -m py_compile main.py`、`python -m pytest tests`，新模板与入口测试，不访问真实 Telegram。

### 手工验证（需单独授权的真实环境）

- 车主开启共享、生成邀请码，私家乘客上车后播放走车主账号 302，文件进入车主目标目录。
- 公共乘客自动分配、排队、车主账号失效后回退 Emby、宽限期后换车。
- 乘客占满后车主仍可播放 1 路；乘客转存达到全车总量后回退 Emby，车主转存不受影响。
- 次日结算为车主延长 1 天，重复执行不重复授予。

## 实施进度

- 已完成：口径确认、计划编写、系统性 review 与修订。
- 剩余：前置真实验收；API（模型/migration、准入、路由、车位服务、定时任务、接口）；Web；Bot；参考文档同步；系统性 review。
- 归档条件：代码、测试、参考文档收口并通过系统性 review；真实环境手工验证结果记录到现行参考文档（未执行的保留为验收边界）。

## 落地后文档处理

- 车位模型、路由、并发门控与状态流转提炼到 `docs/system-architecture.md` 与 `docs/reference/p115-playback-end-to-end-flow.md`。
- 配置项写入 `docs/reference/configuration-reference.md`。
- 满足归档条件后，本方案移入 `docs/archive/plan/architecture/`。
