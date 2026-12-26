# 用户资源投稿与积分兑换隐藏库实现方案

> 状态：业务口径已确认，待开发
> 负责人：Ember
> 复核版本：v2.8.0
> 更新时间：2026-12-26

## 进度摘要

| 阶段 | 进度 |
| --- | --- |
| 方案 | 已确定人工确认入库发分、逐库兑换和续期规则。运营授权范围待确认 |
| 前置 | 已有媒体库模板、个人偏好、Policy 同步与失败重试，尚无按用户叠加隐藏库的能力 |
| 开发与验证 | 投稿、账本、授权、迁移、API、Web 与 Bot 通知均未开发，测试和实机验收未开始 |

## 背景

当前站点媒体资源总量偏少，仅靠管理员单方面搜集整理效率有限；同时站点中存在部分未向普通套餐分组开放的“隐藏媒体库”，目前缺少面向用户的激励与自助解锁机制：

- 用户手里有优质 115 分享资源时，没有标准化的投稿入口和激励闭环。
- 积分如果缺少立即可感知的消耗场景，冷启动期难以形成持续投稿动力；而直接抵扣月费会侵蚀基础订阅现金流。
- 现有 Emby 媒体库可见性只来自套餐分组模板（`plan_group_media_libraries`）与用户个人开关偏好（`user_media_library_preferences`），不支持在不改套餐分组的前提下按用户叠加限时隐藏库权限。

本方案引入“资源投稿 → 人工审核确认入库后发分 → 积分按月兑换/续期隐藏库”的完整闭环。

## 目标

1. 普通用户可在 Web 控制台提交 115 分享资源（链接、影片名及可选 TMDB ID），查看投稿审核状态与积分明细。
2. 管理员可在后台审核投稿，确认资源已实际入库后一键通过并发放积分（支持按默认分值或手动调整），或填写原因驳回；系统内置链接/TMDB 查重、单人每日投稿上限和防重复发分保护。
3. 管理员可将未纳入普通分组模板的 Emby 媒体库配置为“可兑换隐藏库”，逐库设定 `积分 / 30 天`。
4. 有效会员用户可在 Web 控制台使用积分逐库兑换或提前续期隐藏库（每次 +30 天，支持同时解锁多个隐藏库），兑换后立即同步 Emby 媒体库权限。
5. 隐藏库权限作为用户级附加权限与套餐分组模板做并集叠加，不因续费、换组或 Policy 重算被覆盖；基础会员到期或被禁用时随账号禁用一并失效，隐藏库自身到期后由定时任务自动收回并同步 Emby Policy。
6. Bot 负责推送投稿审核结果与隐藏库到期前提醒。

## 非目标

- 首期不自动调用 115 接口校验/转存分享链接，也不自动触发 MoviePilot / Emby 刮削入库（由管理员确认入库后审核通过）。
- 首期不新增 Bot 命令投稿或 Bot 内兑换隐藏库，仅保留 Bot 通知推送。
- 不支持积分提现、用户间转账或积分直接抵扣套餐月费。
- 不引入全站通用商城或与 115 共享车位耦合的积分来源。
- 不修改现有普通分组媒体库模板配置、延迟同步批次及未兑换隐藏库用户的 Emby Policy 同步行为。

## 当前事实

- 相关文档：[系统架构](../../system-architecture.md)、[前端设计指南](../../reference/web-design-guide.md)、[API 响应规范](../../reference/api-response-standard.md)、[配置参考](../../reference/configuration-reference.md)。
- 现有媒体库与 Policy 同步链路：
  - `services/api/internal/services/policy/effective_policy.go`：`ApplyEffectiveUserPolicy` 在用户级锁内重算并同步 Emby Policy；`resolveEnabledLibraryIDs` 当前只读取 `plan_group_media_libraries`（排除 `boxsets` 合集库）并与 `user_media_library_preferences` 合并；`targetDisabled := !user.ResourceAccessGranted || user.EmbyAccessDisabled` 统一控制账号启停。
  - `services/api/internal/services/policy/media_library_settings.go`：用户自主开关媒体库时校验 `ErrLibraryOutsideTemplate`（只允许选择当前分组模板内的库）。同步失败由 `effective_policy.go` 的 `ApplyEffectiveUserPolicyOrRecordFailure` 记录，运营可凭 `user.syncRetry` 重试已有失败任务。
- 现有定时任务与通知：
  - 定时任务统一受 `CRON_ENABLED` 与全局时区 `CRON_TIMEZONE` 控制。
  - Go `BotNotifier` 通过 Internal API 向 `services/bot` 推送通知。
- 现有限制：数据库中尚无投稿表、积分账本表、隐藏库配置表及用户隐藏库授权表。

### 投稿审核与授权边界

- 按[运营管理员与操作审计](../../system-architecture.md#运营管理员与操作审计)，运营保留 `role=user` 的个人身份，投稿和兑换按本人权益及额度校验。用户端只能查询本人的记录。Bot 只通知结果，不提供审核入口。
- 管理端按原方案使用超级管理员本人 JWT，路由需同时检查 `AdminOnly` 和 `AdminSessionOnly`。运营能否查看投稿及分享信息、审核他人投稿、调整发分或余额、管理隐藏库与授权须逐项确认，默认不开放。现有求片审批与同步重试权限均不覆盖这些动作。
- 若开放运营审核，须在服务端按实际投稿人隔离本人投稿，禁止自审、自行发分和调整本人积分。Web 入口、按钮与请求按服务端权限显示。管理写入与越权拒绝记录操作者、动作、目标和结果，普通查询不记管理审计。积分流水单独保留，审计与日志不得写入分享链接或提取码。

## 方案设计

### 1. 用户可见行为

**普通用户（Web 控制台）**

- **资源投稿**：在媒体/投稿页面提交 115 分享链接、影片名称、媒体类型（电影/剧集/其他）、可选 TMDB ID 与备注；展示今日剩余投稿额度、个人投稿记录及审核状态（待审核 / 已通过 + 获得积分 / 已驳回 + 原因）。
- **积分与隐藏库兑换**：展示当前可用积分、积分流水明细，以及所有已启用的可兑换隐藏库卡片（库名、简短说明、所需积分/30 天、当前状态：未解锁 / 有效至某日 / 已过期）；支持点击“兑换 30 天”或“续期 30 天”，支持同时解锁多个隐藏库。
- **权限生效与媒体库偏好**：兑换成功后立即触发 Emby Policy 同步，解锁的隐藏库在 Emby 客户端立即可见；用户也可以在现有“媒体库管理”页面中自主开关已解锁的隐藏库。
- **会员状态约束**：未绑定 Emby、基础会员已过期（`resource_access_granted = false`）或账号被禁用时，拒绝新的兑换/续期请求；已兑换的隐藏库在会员到期/禁用期间随 Emby 账号禁用同步失效，不单独放行。

**管理员（Web 控制台）**

- **投稿审核**：按状态筛选投稿列表，查看提交人、分享链接、影片名、TMDB ID 及系统自动标注的查重提示（是否存在同链接或同 TMDB ID 的历史通过记录）；支持“确认已入库并通过”（可调整本次发分值，默认取配置值）或“驳回（必填原因）”。
- **隐藏库配置**：从当前 Emby 媒体库列表中勾选需要作为隐藏库开放兑换的库，配置启用开关、所需积分（每 30 天）、排序与简短说明；展示各隐藏库当前有效解锁人数。
- **用户积分与隐藏库运维**：支持查看用户积分流水、手动调整积分（必填原因，记入账本）以及提前撤销某用户的隐藏库授权（立即触发 Policy 重算）。

**必须保持不变**

- 未兑换任何隐藏库的用户，其 `resolveEnabledLibraryIDs` 结果、媒体库管理页行为与 Emby Policy 同步逻辑与现状完全一致。
- 管理员 Emby 账号继续跳过普通用户 Policy 同步。
- 现有套餐分组媒体库批量同步、延迟同步与失败重试机制保持不变。

### 2. 数据与模型

新增幂等 SQL migration（`infrastructure/database/YYYYMMDD_NN_resource_submission_and_hidden_libraries.sql`）；GORM 模型显式指定 `gorm:"column:..."`；新表登记 `tableChecks`，新列与索引登记指纹：

- `resource_submissions`（资源投稿表）：
  - `id`（PK）、`user_id`（FK `users` `CASCADE`）、`share_url`、`share_url_hash`（归一化 URL 的 SHA-256）、`title`、`media_type`（`movie|tv|other`）、`tmdb_id`（可空，非空时正整数）、`note`、`status`（`pending|approved|rejected`）、`awarded_points`（默认 0）、`review_note`、`reviewed_by_user_id`（可空，FK `users` `SET NULL`）、`reviewed_at`、`created_at`、`updated_at`。
  - 索引：`(user_id, created_at DESC)`、`(status, created_at ASC)`、`(tmdb_id, media_type)`、`share_url_hash`；partial unique 索引：
    - `ux_resource_submissions_active_share_hash` ON `(share_url_hash)` WHERE `status IN ('pending', 'approved')`（防同一分享链接重复提交或重复通过）；
    - `ux_resource_submissions_approved_tmdb` ON `(media_type, tmdb_id)` WHERE `status = 'approved' AND tmdb_id IS NOT NULL`（防同一影片重复发分）。
- `user_point_balances`（用户积分余额表，行锁防并发超扣）：
  - `user_id`（PK，FK `users` `CASCADE`）、`balance`（`bigint NOT NULL DEFAULT 0 CHECK (balance >= 0)`）、`updated_at`。
- `point_ledger`（积分流水账本表，不可物理删除）：
  - `id`（PK）、`user_id`（FK `users` `CASCADE`）、`delta`（非 0 `bigint`）、`balance_after`、`reason_type`（`submission_approved|hidden_library_redeem|admin_adjust`）、`ref_type`、`ref_id`、`idempotency_key`（唯一，防重复发分与重复扣分）、`note`、`created_at`。
- `hidden_library_configs`（可兑换隐藏库配置表）：
  - `library_id`（PK，Emby 媒体库 ID）、`library_name`、`library_type`、`enabled`、`points_per_month`（`bigint CHECK (points_per_month > 0)`）、`description`、`sort_order`、`created_at`、`updated_at`。
- `user_hidden_library_grants`（用户隐藏库授权表）：
  - `id`（PK）、`user_id`（FK `users` `CASCADE`）、`library_id`（FK `hidden_library_configs` `RESTRICT`）、`expires_at`（`timestamptz`）、`status`（`active|expired|revoked`）、`last_redeemed_at`、`expiry_notified_for`（可空 `timestamptz`，记录已发送到期前提醒对应的 `expires_at`，防重复提醒）、`revoked_at`、`revoke_reason`、`created_at`、`updated_at`。
  - 唯一键：`(user_id, library_id)`（同一库续期原地顺延 `expires_at` 并置为 `active`）；索引：`(status, expires_at)` 供定时回收与临期扫描。
- 运行期配置（设置中心数据库配置，沿用现有配置缓存口径）：

| 键 | 默认 | 范围 | 含义 |
|---|---|---|---|
| `RESOURCE_SUBMISSION_ENABLED` | `true` | bool | 是否开放用户投稿与隐藏库兑换 |
| `RESOURCE_SUBMISSION_DAILY_LIMIT` | `5` | 1..50 | 单用户每日最大投稿数（按 `CRON_TIMEZONE` 自然日计） |
| `RESOURCE_SUBMISSION_DEFAULT_POINTS` | `10` | 1..10000 | 投稿审核通过时的默认奖励积分 |
| `HIDDEN_LIBRARY_DURATION_DAYS` | `30` | 1..365 | 单次兑换/续期增加的有效天数 |
| `HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS` | `3` | 0..15 | 隐藏库到期前提前提醒天数（0 关闭提醒） |

### 3. 接口与边界

用户 API（普通用户 JWT，列表使用 `data`，字段 camelCase）：

- `POST /api/v1/user/resource-submissions`：提交资源投稿（校验分享链接格式、每日上限、链接与 TMDB 查重）。
- `GET /api/v1/user/resource-submissions`：分页查询本人投稿记录与今日剩余额度。
- `GET /api/v1/user/points`：查询当前积分余额与积分流水（分页）。
- `GET /api/v1/user/hidden-libraries`：查询已启用的隐藏库列表及本人当前解锁状态与到期时间。
- `POST /api/v1/user/hidden-libraries/:libraryId/redeem`：消耗积分兑换或续期 30 天（幂等处理并发，成功后立即同步 Emby Policy）。

管理 API（超级管理员本人 JWT）：

- `GET /api/v1/admin/resource-submissions`：按状态/关键词分页查询投稿列表，附带查重标识。
- `POST /api/v1/admin/resource-submissions/:id/approve`：审核通过（`{points, reviewNote}`，事务内标记通过 + 发分入账）。
- `POST /api/v1/admin/resource-submissions/:id/reject`：审核驳回（`{reviewNote}` 必填）。
- `GET /api/v1/admin/hidden-libraries`、`PUT /api/v1/admin/hidden-libraries/:libraryId`：查询与配置可兑换隐藏库（校验库存在且不为系统合集库）。
- `GET /api/v1/admin/users/:userId/points`、`POST /api/v1/admin/users/:userId/points/adjust`：查询与手动调整用户积分。
- `GET /api/v1/admin/hidden-library-grants`、`POST /api/v1/admin/hidden-library-grants/:id/revoke`：查看与提前撤销用户隐藏库授权。

内部边界：

- 新服务包 `services/api/internal/services/resourcepoints`（或拆分为 `submission` + `points` 两个清晰文件，避免大而全）：负责投稿校验与审核、积分余额与账本原子变更、隐藏库兑换/续期/撤销/过期回收编排。
- `services/api/internal/services/policy`：
  - `resolveEnabledLibraryIDs` 读取用户有效隐藏库（`status = 'active' AND expires_at > now` 且对应配置仍有效，或已授权未过期），与当前分组模板库做并集 `allowedSet`，再叠加 `user_media_library_preferences`（若用户已有偏好记录但未包含某新解锁的隐藏库，则该隐藏库默认开启，不因历史偏好被隐藏）。
  - 用户媒体库偏好保存接口的 `ErrLibraryOutsideTemplate` 校验改为校验 `allowedSet`（分组模板 ∪ 当前有效隐藏库）。
- 通知：`BotNotifier` 新增投稿审核结果通知与隐藏库到期前提醒方法，Bot 侧新增对应 `/notify/*` 路由与文案模板。

### 4. 关键流程

**投稿与审核发分**

1. 用户在 Web 提交 115 分享链接与影片信息；后端规范化链接（去首尾空白与无关 fragment）并计算 `share_url_hash`，按 `CRON_TIMEZONE` 当日统计投稿数校验不超过 `RESOURCE_SUBMISSION_DAILY_LIMIT`，校验不存在 `pending/approved` 同链接及已 `approved` 的同 `(media_type, tmdb_id)`。
2. 管理员完成实际转存/入库确认后点击“通过”：在单事务内锁投稿行（校验仍为 `pending`）→ 更新为 `approved` → 锁 `user_point_balances`（不存在则 upsert）增加积分 → 写入 `point_ledger`（`idempotency_key = submission-approve:<id>`）。
3. 事务提交后异步发送 Bot 审核结果通知（通过含获得积分与当前余额，驳回含驳回原因）。

**积分兑换 / 续期隐藏库**

1. 校验用户状态：账户激活、`resource_access_granted = true`、未 Emby 禁用且已绑定 `emby_id`；校验隐藏库配置存在且 `enabled = true`（且该库不在用户当前分组模板内，避免白花积分兑换本就拥有的库）。
2. 在单事务内锁 `user_point_balances` 校验余额 `>= points_per_month` → 扣减余额并写 `point_ledger` → upsert `user_hidden_library_grants`：
   - 若当前为 `active` 且 `expires_at > now`：`expires_at = expires_at + 30 天`；
   - 否则：`expires_at = now + 30 天`，`status = 'active'`，清空 `revoked_at/revoke_reason`。
3. 事务提交后调用 `policy.ApplyEffectiveUserPolicyOrRecordFailure(ctx, userID, "hidden_library_redeem")` 立即同步 Emby Policy；若 Emby 临时不可用，扣分与授权不回滚，落入现有 Policy 失败重试队列并在响应中提示“权益已生效，媒体库权限同步中”。

**隐藏库到期回收与临期提醒（定时任务，受 `CRON_ENABLED` 与 `CRON_TIMEZONE` 控制）**

1. 每小时（或每 30 分钟）扫描 `status = 'active' AND expires_at <= now` 的授权记录：逐条更新为 `expired`，并调用 `ApplyEffectiveUserPolicyOrRecordFailure(ctx, userID, "hidden_library_expired")` 收回 Emby 媒体库权限。
2. 每日一次扫描 `status = 'active' AND expires_at > now AND expires_at <= now + REMIND_DAYS` 且 `expiry_notified_for IS DISTINCT FROM expires_at` 的记录：先标记 `expiry_notified_for = expires_at`，再异步发送 Bot 临期提醒。

### 5. 失败路径与边界条件

- **并发重复审核 / 重复兑换**：投稿行锁 + `point_ledger.idempotency_key` 唯一约束保证不会重复发分；用户余额行锁 + `CHECK (balance >= 0)` 保证并发兑换不会扣成负数。
- **用户已拥有该库（分组模板已含该库）**：兑换接口直接拒绝并提示“当前套餐已包含该媒体库”，避免误扣积分。
- **管理员停用某隐藏库配置**：停止新兑换与续期，但不强制没收已兑换用户剩余有效期；如需立即收回，管理员可显式执行撤销。
- **基础会员过期或被禁用**：`ApplyEffectiveUserPolicy` 按既有逻辑设置 `IsDisabled = true`，隐藏库不会单独放行；会员续费恢复后，若隐藏库仍在有效期内则自动随 Policy 重算恢复可见。
- **用户自定义媒体库偏好冲突**：用户此前保存过 `user_media_library_preferences`（只记录了分组模板里的库），兑换新隐藏库后，对偏好表中“无记录”的有效隐藏库默认视为启用，确保新解锁的库立即可见。
- **Emby 媒体库被删除**：`resolveEnabledLibraryIDs` 同步时如遇无效库 ID，遵循现有 Emby 有效库过滤规则；管理员在配置页可清理失效配置。
- **Bot 通知失败**：全部为事务提交后 fire-and-forget，记日志不回滚主业务；未绑定 Telegram 的用户跳过并记日志。

## 影响范围

- API：新增 migration 与 GORM 模型（`tableChecks` 与指纹登记）；新服务包 `resourcepoints`；`policy` 包 `resolveEnabledLibraryIDs` 与偏好保存白名单扩展；设置中心 5 个新配置项；用户与管理 API handler/路由；隐藏库到期回收与提醒定时任务；`BotNotifier` 扩展；关键路径日志（`userId`、`submissionId`、`libraryId`、`delta`、`expiresAt`）。
- Web：新增用户端资源投稿、积分流水与隐藏库兑换页面/分段；管理端投稿审核页、隐藏库配置与授权管理页；`types/api.ts` 补充接口类型。前端实现必须遵守 Ember 风格，设计与交互基线以 [docs/reference/web-design-guide.md](../../reference/web-design-guide.md) 为准，提示文案保持克制。
- Bot：新增投稿审核结果与隐藏库到期前提醒的 `/notify/*` 路由与文案模板。
- 配置/部署：5 个设置中心配置项，无新环境变量；1 份幂等 SQL migration；定时任务复用 `CRON_ENABLED` 与 `CRON_TIMEZONE`。
- 文档：`docs/system-architecture.md`、`docs/reference/configuration-reference.md`、`docs/reference/api-endpoint-catalog.md`、`docs/reference/data-model-reference.md`。

## 验证方式

### 编译/测试

- API（`services/api`：`go test ./...`、`go vet ./...`、`go build ./...`，先写失败测试，外部依赖全部 mock）：
  - 权限与审计覆盖普通用户跨账号访问、运营越权和本人投稿、撤权后旧会话、Admin API Key 限制及超级管理员审批，验证敏感字段脱敏。
  - 投稿：链接归一化与查重、TMDB 查重、每日上限（按 `CRON_TIMEZONE` 跨日重置）、驳回后允许修正重提、并发审核不重复发分。
  - 积分与兑换：余额不足拒绝、并发兑换不扣负、分组已包含该库拒绝兑换、续期顺延 30 天、过期后再兑从当前时间起算、非有效会员/禁用账号拒绝兑换。
  - Policy 叠加：`resolveEnabledLibraryIDs` 并集计算、历史偏好不隐藏新解锁隐藏库、续费/换组重算不覆盖有效隐藏库、基础会员到期禁用时不放行隐藏库、隐藏库到期回收后立即从 Emby `EnabledFolders` 移除、Emby 同步失败落入重试记录。
  - 定时任务：过期回收幂等、临期提醒按 `expiry_notified_for` 去重不重复推送。
- Web（`services/web`）：`npm run test`、`npm run build`。
- Bot（`services/bot`）：`python -m py_compile main.py`、`python -m pytest tests`。

### 手工验证

- 普通用户提交 115 分享链接 → 管理员审核通过 → 用户积分到账并收到 Bot 通知。
- 用户使用积分兑换隐藏库 → Emby 客户端立即可见该隐藏库 → 续期 30 天到期时间正确顺延。
- 隐藏库到期（或管理员手动撤销）→ 定时任务/撤销操作同步 Emby Policy → Emby 客户端不再显示该隐藏库。

## 实施进度

- 已完成：业务口径确认与实施计划编写（2026-12-17）。
- 剩余（按顺序）：开发 API（migration 与模型、投稿/积分/隐藏库服务、`policy` 权限叠加、定时任务与接口）、Web 页面、Bot 通知模板、补充单元/集成测试与文档同步并完成系统性 review。
- 归档条件：代码、测试、参考文档收口并通过系统性 review；真实环境手工验证结果同步记录（未执行项保留为验收边界）。

## 落地后文档处理

- 投稿/积分/隐藏库数据模型与 Policy 叠加规则提炼到 `docs/system-architecture.md` 与 `docs/reference/data-model-reference.md`。
- 新配置项写入 `docs/reference/configuration-reference.md`，新接口写入 `docs/reference/api-endpoint-catalog.md`。
- 满足归档条件后，本方案移入 `docs/archive/plan/media-subscription/`。
