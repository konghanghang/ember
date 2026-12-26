# 用户资源投稿与积分兑换隐藏库实现方案

> 状态：业务规则已确认，115 分享接收合同待核实，尚未开发
> 负责人：Ember
> 复核基线：`fb235602`（含运营权限与审计调整）
> 更新时间：2026-12-26

## 进度摘要

| 阶段 | 进度 |
| --- | --- |
| 方案 | Web 投稿 → 人工发起 115 转存 → Symedia 整理 → 人工确认入库发分 → 积分逐库兑换或续期 |
| 前置 | 已有媒体库模板、个人偏好、Policy 同步与失败重试，尚无按用户叠加隐藏库的能力 |
| 开发与验证 | 投稿、分享接收、积分账本、授权、迁移、API、Web 与 Bot 通知均未开发，测试和实机验收未开始 |

## 背景

当前站点媒体资源总量偏少，仅靠管理员单方面搜集整理效率有限；同时站点中存在部分未向普通套餐分组开放的“隐藏媒体库”，目前缺少面向用户的激励与自助解锁机制：

- 用户手里有优质 115 分享资源时，没有标准化的投稿入口和激励闭环。
- 积分如果缺少立即可感知的消耗场景，冷启动期难以形成持续投稿动力；而直接抵扣月费会侵蚀基础订阅现金流。
- 现有 Emby 媒体库可见性只来自套餐分组模板（`plan_group_media_libraries`）与用户个人开关偏好（`user_media_library_preferences`），不支持在不改套餐分组的前提下按用户叠加限时隐藏库权限。

本方案引入“资源投稿 → 人工审核确认入库后发分 → 积分按月兑换/续期隐藏库”的完整闭环。

## 目标

1. 会员在 Web 提交 115 分享资源，查看每日剩余额度、审核进度、积分余额与明细。
2. 超级管理员和运营管理员审核投稿，点击转存到源账号的单一接收目录。Symedia 负责后续整理，审核人确认实际入库后一次性发放固定基础积分和额外奖励。
3. 所有有效会员均可逐库兑换或续期，不按套餐分组另设兑换资格。每次默认增加 30 天，支持同时解锁多个库。到期或主动撤销时收回附加授权。
4. 复用 Emby Policy 同步和失败重试，保留分组基础权限与个人偏好。Bot 通知审核结果及隐藏库临期提醒。

## 非目标

- Ember 不承担文件整理、刮削或 STRM 生成，首期不对接 Symedia 回调、不自动判定入库、不按文件哈希扫描查重。
- 不按类型、清晰度、数量或大小自动计算奖励，不支持积分提现、转账、抵扣月费或与 115 车位奖励互通。
- 不提供 Bot 投稿、兑换或审核命令，不改变普通媒体库模板、延迟同步批次和未兑换用户的现有行为。

## 当前事实

- 相关文档：[系统架构](../../system-architecture.md)、[前端设计指南](../../reference/web-design-guide.md)、[API 响应规范](../../reference/api-response-standard.md)、[配置参考](../../reference/configuration-reference.md)。
- 现有媒体库与 Policy 同步链路：
  - `services/api/internal/services/policy/effective_policy.go`：`ApplyEffectiveUserPolicy` 在用户级锁内重算并同步 Emby Policy；`resolveEnabledLibraryIDs` 当前只读取 `plan_group_media_libraries`（排除 `boxsets` 合集库）并与 `user_media_library_preferences` 合并；`targetDisabled := !user.ResourceAccessGranted || user.EmbyAccessDisabled` 统一控制账号启停。
  - `services/api/internal/services/policy/media_library_settings.go`：用户自主开关媒体库时校验 `ErrLibraryOutsideTemplate`（只允许选择当前分组模板内的库）。同步失败由 `effective_policy.go` 的 `ApplyEffectiveUserPolicyOrRecordFailure` 记录，运营可凭 `user.syncRetry` 重试已有失败任务。
- 现有定时任务与通知：
  - 定时任务统一受 `CRON_ENABLED` 与全局时区 `CRON_TIMEZONE` 控制。
  - Go `BotNotifier` 通过 Internal API 向 `services/bot` 推送通知。
- 现有限制：数据库中尚无投稿表、积分账本表、隐藏库配置表及用户隐藏库授权表。

### 115 接收能力与待核实项

现有 [115 Cookie 播放合同](../../reference/p115-cookie-playback-contract.md)中的源账号用于读取源信息与 Range，播放转存走秒传。此次增加的是**接收外部分享**，会向源账号写入文件。复用账号与凭证管理，现有播放接口不能证明分享接收可用。

开发前核对分享标识与提取码解析、接收接口、目标目录定位、成功与失败响应、超时后能否查证接收结果。确认源账号中的接收目录与 Symedia 监听范围一致。默认目录是配置建议，真实路径与自动整理结果尚未验证。核实后将合同与脱敏测试样本纳入参考文档及测试。

### 投稿审核与授权边界

以下为拟新增权限，当前已上线权限以[角色权限与操作审计](../../reference/role-permissions-and-audit.md)为准。

| 动作 | 普通会员 | 运营管理员 | 超级管理员 |
| --- | --- | --- | --- |
| 投稿、查本人进度与积分、兑换和续期 | 本人 | 同普通会员 | 不设个人入口 |
| 查看投稿列表、分享链接和提取码 | 仅本人投稿 | 可审核范围 | 全部 |
| 驳回、发起或重试转存、确认入库并发分 | 无 | 仅他人投稿 | 可操作 |
| 查看用户积分流水 | 仅本人 | 可查看 | 可查看 |
| 手动增减余额、管理隐藏库及价格、提前撤销授权 | 无 | 无 | 可操作 |
| 修改基础积分、额外奖励上限及接收目录等系统设置 | 无 | 无 | 可操作 |

- 运营投稿与兑换使用本人会员身份，受相同额度和权益约束。服务端按实际投稿人校验，禁止运营操作本人投稿的审核、驳回、转存和发分，不能借重试或直接调用接口绕过。
- 运营只能针对投稿执行转存，不能浏览源盘、获取凭证、指定账号或更改目录。现有求片审批、播放转存、同步重试等权限不授予投稿管理能力。
- 管理写入与越权拒绝记录操作者、动作、目标、结果，普通查询不记写审计。积分流水与操作审计分开保存，日志、审计和通知禁止包含分享链接、提取码或账号凭证。

## 方案设计

### 1. 用户可见行为

菜单名称和归属为建议，开发时按 Ember 现有导航和权限落位。

- **用户端 · 积分中心**。资源投稿填写 115 分享链接、影片名称、媒体类型（电影、剧集、其他），可附 TMDB ID 和备注。显示今日剩余额度、本人进度、驳回原因或奖励明细。积分明细显示余额、获得、消费和人工调整。隐藏库卡片显示说明、价格、当前状态及到期时间，支持兑换或续期。
- **管理端 · 投稿管理**。按状态、关键词筛选，查看分享信息、历史投稿和已有版本提示。审核人可以驳回、转存、查看进度和确认入库。确认窗口展示只读基础分、额外奖励（默认 0）、备注与合计。用户积分流水按权限只读，人工调账须填写原因。
- **超级管理员**。从可用 Emby 媒体库配置兑换开关、每期积分、排序与说明，查看有效授权人数及兑换记录，必要时提前撤销授权。在系统设置中维护投稿参数。
- **兑换与偏好**。新授权默认开启，用户可在媒体库管理中自行关闭或恢复。兑换后立即尝试同步，页面区分已同步和同步待重试。基础会员过期等情形见第 5 节。

**必须保持不变**

- 未兑换任何隐藏库的用户，其 `resolveEnabledLibraryIDs` 结果、媒体库管理页行为与 Emby Policy 同步逻辑与现状完全一致。
- 管理员 Emby 账号继续跳过普通用户 Policy 同步。
- 现有套餐分组媒体库批量同步、延迟同步与失败重试机制保持不变。

### 2. 数据与模型

以下表结构、接口、状态名及失败处理为实施建议，开发前按现有合同复核。

新增幂等 SQL migration（`infrastructure/database/YYYYMMDD_NN_resource_submission_and_hidden_libraries.sql`）；GORM 模型显式指定 `gorm:"column:..."`；新表登记 `tableChecks`，新列与索引登记指纹：

- `resource_submissions`（资源投稿表）
  - 记录投稿人、标题、媒体类型、可选正整数 TMDB ID、备注、状态、审核人、审核时间、审核说明及创建与更新时间。分享链接与提取码受限存储，按统一分享标识计算 `share_id_hash`，不以完整 URL 作唯一键。
  - 转存记录关联投稿 ID、尝试标识、发起人、目标账号与目录引用、时间、结果和脱敏错误，保留每次尝试供重试核对。具体字段及是否拆表待接收合同确认。
  - 通过时保存 `base_points`、`bonus_points`、`awarded_points`，总额等于前两者之和，未通过不发分。
  - 索引覆盖本人记录、状态队列和 `(media_type, tmdb_id)`。对未驳回记录的 `share_id_hash` 建部分唯一索引，覆盖处理中、失败待重试、待确认及已通过状态。TMDB 仅建普通索引，允许同一作品不同版本分别入库。

- `user_point_balances`（用户积分余额表，行锁防并发超扣）：
  - `user_id`（PK，FK `users` `CASCADE`）、`balance`（`bigint NOT NULL DEFAULT 0 CHECK (balance >= 0)`）、`updated_at`。
- `point_ledger`（积分流水账本表，不可物理删除）：
  - `id`（PK）、`user_id`（账号删除时保留脱敏流水，避免级联删除）、`delta`（非 0 `bigint`）、`balance_after`、`reason_type`（`submission_approved|hidden_library_redeem|admin_adjust`）、`ref_type`、`ref_id`、`idempotency_key`（唯一，防重复发分与重复扣分）、发分时的基础分和额外奖励快照、`note`、`created_at`。
- `hidden_library_configs`（可兑换隐藏库配置表）：
  - `library_id`（PK，Emby 媒体库 ID）、`library_name`、`library_type`、`enabled`、`points_per_month`（`bigint CHECK (points_per_month > 0)`）、`description`、`sort_order`、`created_at`、`updated_at`。
- `user_hidden_library_grants`（用户隐藏库授权表）：
  - `id`（PK）、`user_id`（FK `users` `CASCADE`）、`library_id`（FK `hidden_library_configs` `RESTRICT`）、`expires_at`（`timestamptz`）、`status`（`active|expired|revoked`）、`last_redeemed_at`、`expiry_notified_for`（可空 `timestamptz`，记录已发送到期前提醒对应的 `expires_at`，防重复提醒）、`revoked_at`、`revoke_reason`、`created_at`、`updated_at`。
  - 唯一键：`(user_id, library_id)`（同一库续期原地顺延 `expires_at` 并置为 `active`）；索引：`(status, expires_at)` 供定时回收与临期扫描。

#### 运行期配置建议

沿用设置中心配置缓存。下表为建议键名与初值，额度、上限及具体菜单位置在实施设计时细化。

| 键 | 默认 | 范围 | 含义 |
|---|---|---|---|
| `RESOURCE_SUBMISSION_ENABLED` | `true` | bool | 是否开放用户投稿与隐藏库兑换 |
| `RESOURCE_SUBMISSION_DAILY_LIMIT` | `5` | 1..50 | 单用户每日最大投稿数（按 `CRON_TIMEZONE` 自然日计） |
| `RESOURCE_SUBMISSION_DEFAULT_POINTS` | `10` | 1..10000 | 确认入库时的固定基础分，审核人员不可修改 |
| `RESOURCE_SUBMISSION_BONUS_LIMIT` | 待定 | 非负整数 | 仅限制每次额外奖励，0 表示只能发基础分 |
| `RESOURCE_SUBMISSION_RECEIVE_DIR` | `/最近接收` | 单一目录 | 115 源账号中由 Symedia 监听的目录 |
| `HIDDEN_LIBRARY_DURATION_DAYS` | `30` | 1..365 | 单次兑换/续期增加的有效天数 |
| `HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS` | `3` | 0..15 | 隐藏库到期前提前提醒天数（0 关闭提醒） |

### 3. 接口与边界

用户 API（普通用户 JWT，列表使用 `data`，字段 camelCase）：

- `POST /api/v1/user/resource-submissions`：提交资源投稿（校验分享链接格式、每日上限、分享标识强制查重，TMDB 重复只提示）。
- `GET /api/v1/user/resource-submissions`：分页查询本人投稿记录与今日剩余额度。
- `GET /api/v1/user/points`：查询当前积分余额与积分流水（分页）。
- `GET /api/v1/user/hidden-libraries`：查询可兑换隐藏库及本人当前授权与到期时间。已停售但仍有效的授权继续展示，不提供续期按钮。
- `POST /api/v1/user/hidden-libraries/:libraryId/redeem`：消耗积分兑换或续期一个周期，默认 30 天（幂等处理并发，成功后立即同步 Emby Policy）。

管理 API 使用本人 JWT，拒绝共享 Admin API Key。运营可用的动作通过 `AdminSessionOnly` 和独立的 `RequirePermission` 授权，超级管理员专属动作使用 `AdminOnly` 与 `AdminSessionOnly`。下列路径为拟议合同。

- `GET /api/v1/admin/resource-submissions`：按状态/关键词分页查询投稿列表，附带重复提示。
- `GET /api/v1/admin/resource-submissions/:id`：按审核权限读取详情，按需返回分享信息。
- `POST /api/v1/admin/resource-submissions/:id/transfer`：针对本次投稿发起转存或重试已明确失败的尝试，目标由服务端配置决定。
- `POST /api/v1/admin/resource-submissions/:id/approve`：确认实际入库。请求仅接受 `bonusPoints` 和 `reviewNote`，总分由服务端计算，拒绝覆盖基础分。
- `POST /api/v1/admin/resource-submissions/:id/reject`：审核驳回（`{reviewNote}` 必填）。
- `GET /api/v1/admin/hidden-libraries`、`PUT /api/v1/admin/hidden-libraries/:libraryId`：查询与配置可兑换隐藏库（校验库存在且不为系统合集库）。
- `GET /api/v1/admin/users/:userId/points`、`POST /api/v1/admin/users/:userId/points/adjust`：查询与手动调整用户积分。
- `GET /api/v1/admin/hidden-library-grants`、`POST /api/v1/admin/hidden-library-grants/:id/revoke`：查看与提前撤销用户隐藏库授权。

内部边界：

- 新服务包 `services/api/internal/services/resourcepoints`（或拆分为 `submission` + `points` 两个清晰文件，避免大而全）：负责投稿校验与审核、分享接收编排、积分余额与账本原子变更、隐藏库兑换/续期/撤销/过期回收编排。
- `services/api/internal/services/policy`：
  - `resolveEnabledLibraryIDs` 读取用户有效隐藏库（`status = 'active' AND expires_at > now`，停售不影响存量有效授权），与当前分组模板库做并集 `allowedSet`，再叠加 `user_media_library_preferences`（若用户已有偏好记录但未包含某新解锁的隐藏库，则该隐藏库默认开启，不因历史偏好被隐藏）。
  - 用户媒体库偏好保存接口的 `ErrLibraryOutsideTemplate` 校验改为校验 `allowedSet`（分组模板 ∪ 当前有效隐藏库）。
- 通知：`BotNotifier` 新增投稿审核结果通知与隐藏库到期前提醒方法，Bot 侧新增对应 `/notify/*` 路由与文案模板。

### 4. 关键流程

**投稿与审核发分**

| 状态 | 允许操作与结果 |
| --- | --- |
| 待审核 `pending` | 审核人驳回并填写原因，或点击转存进入 `transferring` |
| 转存中 `transferring` | 拒绝重复发起和发分。明确成功进入 `awaiting_import`，明确失败进入 `transfer_failed`，超时等结果未知时保留待核对标记 |
| 转存失败 `transfer_failed` | 展示安全的失败原因，允许重试或驳回 |
| 待确认入库 `awaiting_import` | 等待 Symedia 整理，审核人核对实际入库后确认通过，也可填写原因驳回 |
| 已通过 `approved` / 已驳回 `rejected` | 终态。通过只发一次积分，驳回不发分，可修正后重新投稿 |

1. **受理**。按 `CRON_TIMEZONE` 自然日并发校验个人投稿额度。规范化 115 分享标识，同一分享即使更换域名、提取码或参数也不能重复受理。不同分享的同类型 TMDB ID、历史通过记录和媒体库已有版本仅提示审核人。支持补季、全集、不同音轨或更高质量版本，实际内容是否重复由人工判断。
2. **转存**。审核人员点击后由服务端原子认领一次尝试，提交状态后再调用 115。使用当前源账号的有效凭证和唯一接收目录，凭证更新沿用账号配置。无可用凭证或目录无法确认时停止，不回退到根目录或播放账号。分享接收与播放转存分开记录，不消耗用户播放转存额度，接收文件不进入播放缓存清理范围。
3. **确认入库**。接收成功只代表转存完成，Symedia 负责识别、整理及后续入库。管理员核对实际入库结果后才可确认。提交、转存、整理等待和驳回均不得发分。驳回不会自动删除网盘文件。
4. **发分**。在同一事务锁定投稿，复核操作者与待确认状态。服务端读取固定基础分，校验额外奖励为不超过上限的非负整数，默认 0。按投稿发放一次合计积分，锁定余额、写入含两项明细的流水（`submission-approve:<id>`）、更新投稿与记录管理审计。任何一步失败均回滚。积分永久有效。
5. **通知**。事务提交后异步推送结果。通过通知含基础分、额外奖励、合计与当前余额，驳回通知含原因。

**积分兑换 / 续期隐藏库**

1. 所有有效会员都可兑换，不新增分组资格开关。校验账户激活、`resource_access_granted = true`、未 Emby 禁用且已绑定 `emby_id`；校验隐藏库配置存在且 `enabled = true`，并确认该库不在当前分组模板内，避免重复付费。
2. 以每次兑换请求的幂等键防止重试重复扣费，主动续期使用新键。每期按 `HIDDEN_LIBRARY_DURATION_DAYS` 计，默认 30 天。在单事务内锁 `user_point_balances` 校验余额 `>= points_per_month` → 扣减余额并写 `point_ledger` → upsert `user_hidden_library_grants`：
   - 若当前为 `active` 且 `expires_at > now`：`expires_at = expires_at + 一个周期`；
   - 否则：`expires_at = now + 一个周期`，`status = 'active'`，清空 `revoked_at/revoke_reason`。
3. 事务提交后调用 `policy.ApplyEffectiveUserPolicyOrRecordFailure(ctx, userID, "hidden_library_redeem")` 立即同步 Emby Policy；若 Emby 临时不可用，扣分与授权不回滚，落入现有 Policy 失败重试队列并在响应中提示“权益已生效，媒体库权限同步中”。

**隐藏库到期回收与临期提醒（定时任务，受 `CRON_ENABLED` 与 `CRON_TIMEZONE` 控制）**

1. 每小时（或每 30 分钟）扫描 `status = 'active' AND expires_at <= now` 的授权记录：逐条更新为 `expired`，并调用 `ApplyEffectiveUserPolicyOrRecordFailure(ctx, userID, "hidden_library_expired")` 重算 Emby 媒体库权限，保留当前套餐已授予的访问权。
2. 每日一次扫描 `status = 'active' AND expires_at > now AND expires_at <= now + REMIND_DAYS` 且 `expiry_notified_for IS DISTINCT FROM expires_at` 的记录：先标记 `expiry_notified_for = expires_at`，再异步发送 Bot 临期提醒。

### 5. 失败路径与边界条件

- **转存结果未知**。请求超时或进程中断后，先核对 115 接收结果及整理记录，避免重复接收。Symedia 可能已移走文件，仅凭接收目录为空不能判定失败。核实成功后转待确认入库，核实失败后才允许重试，无法确认时保持待核对。对账方式待接口核实。

- **并发重复审核 / 重复兑换**：投稿行锁 + `point_ledger.idempotency_key` 唯一约束保证不会重复发分；用户余额行锁 + `CHECK (balance >= 0)` 保证并发兑换不会扣成负数。
- **用户已拥有该库（分组模板已含该库）**：兑换接口直接拒绝并提示“当前套餐已包含该媒体库”，避免误扣积分。
- **管理员停用某隐藏库配置**：停止新兑换与续期，但不强制没收已兑换用户剩余有效期；如需立即收回，超级管理员可显式执行撤销。
- **基础会员过期或被禁用**：`ApplyEffectiveUserPolicy` 按既有逻辑设置 `IsDisabled = true`，隐藏库不会单独放行；附加授权到期时间继续计算。会员续费恢复后，若隐藏库仍在有效期内则自动随 Policy 重算恢复可见。
- **用户自定义媒体库偏好冲突**：用户此前保存过 `user_media_library_preferences`（只记录了分组模板里的库），兑换新隐藏库后，对偏好表中“无记录”的有效隐藏库默认视为启用，确保新解锁的库立即可见。
- **Emby 媒体库被删除**：`resolveEnabledLibraryIDs` 同步时如遇无效库 ID，遵循现有 Emby 有效库过滤规则；管理员在配置页可清理失效配置。
- **Bot 通知失败**：全部为事务提交后 fire-and-forget，记日志不回滚主业务；未绑定 Telegram 的用户跳过并记日志。

## 影响范围

- API：新增 migration 与 GORM 模型（`tableChecks` 与指纹登记）；新服务包 `resourcepoints`；`policy` 包 `resolveEnabledLibraryIDs` 与偏好保存白名单扩展；115 分享接收适配与设置中心配置；用户与管理 API handler/路由；隐藏库到期回收与提醒定时任务；`BotNotifier` 扩展；关键路径日志（`userId`、`submissionId`、`libraryId`、`delta`、`expiresAt`）。
- Web：新增用户端资源投稿、积分流水与隐藏库兑换页面/分段；管理端投稿审核页、隐藏库配置与授权管理页；`types/api.ts` 补充接口类型。前端实现必须遵守 Ember 风格，设计与交互基线以 [docs/reference/web-design-guide.md](../../reference/web-design-guide.md) 为准，提示文案保持克制。
- Bot：新增投稿审核结果与隐藏库到期前提醒的 `/notify/*` 路由与文案模板。
- 配置/部署：复用源账号和设置中心，无新环境变量；1 份幂等 SQL migration；定时任务复用 `CRON_ENABLED` 与 `CRON_TIMEZONE`。
- 文档：`docs/system-architecture.md`、`docs/reference/configuration-reference.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/data-model-reference.md`。

## 验证方式

### 编译/测试

- API（`services/api`：`go test ./...`、`go vet ./...`、`go build ./...`，先写失败测试，外部依赖全部 mock）：
  - 权限与审计覆盖普通用户跨账号访问、运营越权和本人投稿、撤权后旧会话、Admin API Key 限制及超级管理员审批，验证敏感字段脱敏。
  - 投稿覆盖同分享不同域名、参数和提取码的去重，同 TMDB 不同分享可受理，驳回后可修正重提，每日上限按 `CRON_TIMEZONE` 跨日重置。
  - 转存覆盖目标账号与目录不可由客户端覆盖、重复点击、明确失败重试、结果未知待核对、源凭证更新、不消耗播放转存额度及不参与播放缓存清理。
  - 发分覆盖转存成功仍为零分、并发确认只入账一次、禁止自审、基础分不可覆盖、额外奖励为零或越界、流水和审计写入失败回滚。
  - 积分与兑换：余额不足拒绝、并发兑换不扣负、分组已包含该库拒绝兑换、续期顺延 30 天、过期后再兑从当前时间起算、非有效会员/禁用账号拒绝兑换。
  - Policy 叠加：`resolveEnabledLibraryIDs` 并集计算、历史偏好不隐藏新解锁隐藏库、续费/换组重算不覆盖有效隐藏库、基础会员到期禁用时不放行隐藏库、隐藏库到期回收后立即从 Emby `EnabledFolders` 移除、Emby 同步失败落入重试记录。
  - 定时任务：过期回收幂等、临期提醒按 `expiry_notified_for` 去重不重复推送。
- Web（`services/web`）运行 `npm run test`、`npm run build`。用模拟响应核对菜单、快捷搜索、路由直达、按钮及请求权限，覆盖待确认入库、重复提示、积分拆分、兑换后同步中等状态。
- Bot（`services/bot`）：`python -m py_compile main.py`、`python -m pytest tests`。

### 手工验证

真实外部验证经授权后执行，只保留脱敏证据。按步骤分别验收，前一步成功不能替代后续结果。

- [ ] 普通会员提交分享，换域名或提取码仍拦截相同分享。同一影片的不同版本可提交，审核人看到重复提示。驳回附原因，修正后可重提。
- [ ] 运营能审核他人投稿，无法自审、改转存目的地、调账、改价或撤销授权。撤权后原会话及旧按钮失权，管理写入与拒绝可追溯。
- [ ] 用受控分享验证源账号接收至配置目录，核对 Symedia 整理结果与 Emby 实际入库。确认入库前积分不变，接收失败和结果不明均不得发分。
- [ ] 分别验证仅发基础分、基础分加额外奖励。重复确认不重复入账，余额、明细、审计和 Bot 通知相符。
- [ ] 不同套餐的有效会员均能逐库兑换，套餐已包含的库不扣分。核对多库并存、提前续期顺延 30 天、过期后重新起算，以及 Emby 客户端实际可见性。
- [ ] 会员过期或禁用时无法访问，附加权限仍按原期限计时。续费、换组或重算后保留仍有效的授权和个人偏好。停售保留已购时长，到期或撤销后只移除附加授权，套餐自身包含的库仍可用。

## 实施进度

- 已完成业务规则讨论和计划更新（2026-12-26）。代码、数据库迁移及真实环境验收均未开始。
- 建议按下列顺序开发，权限、审计和测试随对应功能实现。各阶段是开发顺序，不代表独立上线。

| 阶段 | 工作内容 |
| --- | --- |
| 1. 投稿与转存 | 核实 115 分享接收合同和 Symedia 目录，完成投稿、查重、审核、转存及状态跟踪 |
| 2. 入库与积分 | 人工确认、固定基础分与额外奖励、积分账本、余额及超级管理员调账 |
| 3. 隐藏库 | 逐库定价、兑换与续期、偏好与 Policy 叠加、到期回收、撤销与同步重试 |
| 4. 联调与验收 | Bot 通知、权限及审计复查、全流程验证、文档同步和系统性 Review |

- 归档条件：代码、测试、参考文档收口并通过系统性 review；真实环境手工验证结果同步记录（未执行项保留为验收边界）。

## 落地后文档处理

- 投稿/积分/隐藏库数据模型与 Policy 叠加规则提炼到 `docs/system-architecture.md` 与 `docs/reference/data-model-reference.md`。
- 新配置项写入 `docs/reference/configuration-reference.md`，新接口写入 `docs/reference/api-endpoint-catalog.md`。
- 同步[角色权限与操作审计](../../reference/role-permissions-and-audit.md)、Web 信息架构及 Bot 通知合同。部署后的真实验收和异常处理步骤写入[部署排障手册](../../runbooks/deployment-troubleshooting.md)。
- 满足归档条件后，本方案移入 `docs/archive/plan/media-subscription/`。
