# Ember 配置参考

> 本文档用于说明 Ember 当前配置的来源、用途、敏感性和生效方式，作为后续排查和维护的统一参考。

---

## 1. 先看结论

当前配置分成四类：

1. **API 运行期数据库配置**
   - 由设置中心管理
   - 保存到数据库 `settings` 表
   - 其中大多数修改后可立即生效
   - 调度相关配置修改后需要重启 API 才会生效

2. **API 部署期环境变量**
   - 用于数据库连接、签名密钥、Webhook 验签、内部服务鉴权、加密主密钥等边界配置
   - 不应放进设置中心

3. **Bot 启动环境变量**
   - Bot 进程启动时直接读取
   - `TELEGRAM_ADMIN_CHAT_ID`、`telegram_approval_admin_ids`、`TELEGRAM_GROUP_CHAT_ID`、`notify_group_link`、`telegram_welcome_message_template` 在运行期通过 API 设置中心读取，并带短 TTL 缓存
   - `TELEGRAM_ADMIN_CHAT_ID`、`TELEGRAM_GROUP_CHAT_ID` 仍支持本地 env 回退，但它们属于可选兜底，不再作为 `.env.example` 默认项

4. **Web 构建期变量**
   - 只在 `services/web` 静态构建时读取
   - 用于展示 GitHub 源码入口和当前构建对应的 commit hash
   - 不属于容器运行期配置，修改后需要重新构建 Web 镜像

API 与 Gateway 的 `LOG_LEVEL` 已迁移为设置中心数据库配置，只接受 `info/debug` 并默认 `info`。API 保存成功后当前 API 进程立即切换；独立 Gateway 通过 5 秒进程缓存同步新值，不需要重启。Python Bot 继续使用启动环境变量 `LOG_LEVEL`，不参与本次运行期配置。

Go 统一入口仍会在日志初始化前加载 `EMBER_DOTENV` 指定文件；未指定时依次检查当前目录 `.env` 与 `services/api/.env`，用于数据库连接和密钥等部署期变量。Go API/Gateway 不再读取其中的 `LOG_LEVEL`。

---

## 2. API 数据库配置

以下配置由 API 的 `ConfigService` 统一解析，并由设置中心托管。

`ConfigService` 对普通数据库 key 使用当前进程内 `60s` 惰性 TTL 缓存：首次加载后在 TTL 内复用，过期后的下一次访问同步回源，访问不会延长 TTL；数据库不存在的 key 也会缓存。设置中心保存成功后会立即失效当前 API 进程对应 key，但没有后台自动刷新、空闲淘汰或跨进程失效。Gateway 的动态日志级别、Web Surface 开关和首次转存策略另用下文所述 `5s` policy。

保留当前缓存策略。若出现持续的配置查询热点、同步回源导致的慢请求、失效竞态、内存滞留或多个配置项需要异步刷新，再按进程核对查询频率、耗时和错误，补测命中率及并发等待。GORM SQL 日志只能观测实际回源，不能单独推算命中率。历史评估见[运行期配置缓存演进](../archive/plan/architecture/runtime-settings-cache-evolution.md)。

### 2.1 基础业务

| 配置项 | 敏感 | 需重启 | 说明 |
|--------|------|--------|------|
| `registration_mode` | 否 | 否 | 注册模式，`open` 或 `invite` |
| `default_trial_days` | 否 | 否 | 开放注册时默认试用天数 |
| `notify_group_link` | 否 | 否 | Telegram 欢迎消息中的群组链接 |
| `telegram_welcome_message_template` | 否 | 否 | Telegram 入群欢迎语模板，支持 `{names}` 和 `{notifyGroupLink}` 占位符 |
| `telegram_group_verify_enabled` | 否 | 否 | 是否开启群入群网页 Turnstile 验证（默认 `false`；开启前需配置 `TELEGRAM_GROUP_CHAT_ID`、`turnstile_site_key` 与 `TURNSTILE_SECRET_KEY`） |
| `telegram_group_verify_timeout_seconds` | 否 | 否 | 入群网页验证超时时长（秒，范围 30–600，默认 `120`） |
| `telegram_group_verify_timeout_action` | 否 | 否 | 入群验证超时处置动作：`kick`（仅移出，允许重进）或 `ban`（封禁） |
| `telegram_group_verify_ban_seconds` | 否 | 否 | 超时动作选择 `ban` 时的封禁秒数，`0` 表示永久封禁 |
| `telegram_group_verify_skip_premium` | 否 | 否 | 入群验证开启时，Telegram Premium 用户（`is_premium=true`）免验证直接放行并发送欢迎语，不写验证记录（默认 `false`） |
| `email_verification` | 否 | 否 | 是否启用注册邮箱验证码 |
| `registration_allowed_email_domains` | 否 | 否 | 注册邮箱域名白名单（multiline，每行一个域名，精确匹配，不做后缀匹配）；留空表示不限制 |
| `turnstile_login_enabled` | 否 | 否 | 是否启用登录 Turnstile 人机校验 |
| `turnstile_site_key` | 否 | 否 | 登录页渲染 Turnstile 使用的公开 Site Key |
| `turnstile_expected_hostname` | 否 | 否 | 登录 Turnstile 服务端校验时要求匹配的 hostname，允许置空 |
| `stripe_allowed_payment_methods` | 否 | 否 | Stripe 支付方式限制列表 |

后台入口：`telegram_group_verify_*`、`telegram_welcome_message_template` 与 `notify_group_link` 在「Telegram 群管 → 入群设置」维护，其余项在设置中心维护；两处读写同一套配置接口。

### 2.2 媒体集成

| 配置项 | 敏感 | 需重启 | 说明 |
|--------|------|--------|------|
| `EMBY_URL` | 否 | 否 | API 访问 Emby 的基础地址 |
| `EMBY_API_KEY` | 是 | 否 | Emby API 鉴权密钥 |
| `NEXT_PUBLIC_EMBY_URL` | 否 | 否 | 控制台展示与用户跳转使用的前端 Emby 地址；沿用历史键名，作为数据库配置项保留，为空时回退 `EMBY_URL` |
| `PLAYBACK_GATEWAY_WEB_ENABLED` | 否 | 否 | 是否允许通过 Gateway 打开 Emby 网页端；默认开启，后台保存后最多 5 秒生效，不影响客户端 API、视频或 WebSocket |
| `P115_TRANSFER_TRIGGER_MODE` | 否 | 否 | 115 首次转存策略；`strict`（默认）要求明确起播许可，`compatible` 额外允许合格原文件视频 GET 首次转存，包括可能的预读；HEAD 永不新增转存 |
| `P115_COMPAT_USER_HOURLY_LIMIT` / `P115_COMPAT_USER_DAILY_LIMIT` | 否 | 否 | 缺少明确起播或匹配播放事件的兼容转存每用户子限额，默认每滚动小时 `1` 次、每业务自然日 `3` 次，范围分别 `1..100` / `1..1000` |
| `P115_COMPAT_ACCOUNT_HOURLY_LIMIT` / `P115_COMPAT_ACCOUNT_DAILY_LIMIT` | 否 | 否 | 同类兼容转存每 playback Provider 账号合计子限额，默认每滚动小时 `10` 次、每业务自然日 `30` 次，范围分别 `1..100` / `1..1000` |
| `P115_PROXY_URL` | 是 | 否 | 115 专用出口代理地址；仅作用于 115 接口与直链连接池，不影响 Emby 转发；支持 `http`/`https`/`socks5`/`socks5h`，留空直连，修改后最多 5 秒热生效 |
| `TMDB_API_KEY` | 是 | 否 | TMDB 接口密钥 |
| `MOVIEPILOT_URL` | 否 | 否 | MoviePilot 地址 |
| `MOVIEPILOT_API_KEY` | 是 | 否 | MoviePilot API Key（X-API-KEY） |

说明：

- 旧版 `MOVIEPILOT_USERNAME` / `MOVIEPILOT_PASSWORD` 已废弃。
- 若历史实例仍保存旧用户名密码配置，而 `MOVIEPILOT_API_KEY` 为空，设置中心测试应视为需要迁移，而不是“未配置成功”。
- `PLAYBACK_GATEWAY_WEB_ENABLED` 只存在于设置中心和 `settings` 表，不读取同名环境变量；Gateway 对已识别 Web Surface 使用 5 秒进程缓存，正值和默认值对应的缺失记录都会缓存，TTL 到期后的并发刷新合并为一次数据库读取。真实存储故障退避 5 秒，期间持续返回 `503`，避免数据库故障时逐请求重试；请求取消或超时不写入共享错误缓存，健康等待者使用自己的 context 重新加载，取消的等待者立即退出；关闭时返回 `404`。
- 现有合同允许的无 Token `/emby/Items/{Id}/Images/{Type}[/{Index}]` GET/HEAD 图片独立透传 Emby，不读取网页开关，也不受其配置故障影响；携 Token 图片继续执行普通身份门控。root 无 Token 图片未扩展。
- `P115_TRANSFER_TRIGGER_MODE` 只存在于设置中心和 `settings` 表，不读取环境变量；缺失记录为 `strict`，空白或非法持久值不是默认值。设置中心允许大小写和首尾空白规范化，保存非法值被拒绝。Gateway 在锁内确认目标不存在、开始新转存的准入点读取五秒缓存，单次读取最多 `500ms`；正常读取时修改最多经过一个五秒窗口收敛。过期读取失败、超时或非法值不沿用兼容授权，已有有效明确起播许可继续按严格规则处理，已有文件复用不依赖该读取。配置错误不回写 115 账号健康。
- 兼容模式作用于所有客户端，不按 UA 列白名单；开启后包括 Infuse 在内的预读可能消耗转存配额。关闭模式只约束尚未开始的准入，不能回滚已发送到 115 的写入。身份、媒体证明、账号、租约、二次查重、配额及失败释放边界保持。
- 四个 `P115_COMPAT_*_LIMIT` 仅由设置中心管理，不读取环境变量；使用相同五秒缓存，模式与限额读取合计最多 `500ms`，失败或非法值不无限放行。适用时，Redis 同一脚本检查并预占用户总配额、用户兼容子限额与账号兼容子限额；成功同一脚本幂等提交，失败尽力释放各预占，保留原 TTL 收口。明确起播与精确匹配的近期成功播放事件仍占总配额，但不占 GET-only 子限额；已有目标不新增记账。账号子限额按用途隔离的 Provider UID HMAC 共享，包含个人和管理员 playback，解绑重绑不重置同一账号窗口。日边界统一 `CRON_TIMEZONE`，不要求小时值与每日值存在大小关系。
- `P115_PROXY_URL` 只存在于设置中心和 `settings` 表（加密存储，不读取同名环境变量），允许留空恢复直连；仅绑定到 `p115` 专用连接池，不修改全局 `http.DefaultTransport` 或 Emby 转发连接池。配置变更后最多经过一个 5 秒缓存窗口生效并自动清理旧空闲连接，日志仅输出脱敏后的协议与主机端口。读取、解密失败或 URL 非法时 fail-closed：本次 115 请求失败并按既有策略回退 Emby，不静默直连或绕过代理；该故障使用独立错误 `ErrProxyConfigUnavailable`，不回写 115 账号运行期健康。代理本身不可达属于网络故障，仍按 `provider_unavailable` 处理。
- 115 连接池（`ember-api`、`ember-gateway` 及 `cmd/p115-contract-check`、`cmd/p115-transfer-contract-check`）**不再读取 `HTTP_PROXY` / `HTTPS_PROXY` / `ALL_PROXY` / `NO_PROXY`**，出口代理只以后台 `P115_PROXY_URL` 为准；未配置时直连。两个合同检查命令不连接数据库，因此始终直连。Emby 转发连接池不受影响，仍沿用进程环境变量代理。
- **升级说明**：此前通过容器环境变量 `HTTP(S)_PROXY` 让 115 流量走代理的部署，升级后 115 请求会改为直连；升级完成后须在管理后台「设置中心 → 媒体集成 → 115 出口代理地址」填写同一代理地址并保存，再从 `[P115] code=proxy_config_updated` 日志确认生效。若环境变量只为 115 而设，可同时从容器环境移除，避免误伤 Emby 转发。
- `email_verification` 会经过 Normalize（大小写与首尾空格不敏感），不要再假设只有严格字面量 `"true"` 才算开启。

### 2.3 邮件服务

| 配置项 | 敏感 | 需重启 | 说明 |
|--------|------|--------|------|
| `SMTP_HOST` | 否 | 否 | SMTP 主机 |
| `SMTP_PORT` | 否 | 否 | SMTP 端口 |
| `SMTP_USERNAME` | 是 | 否 | SMTP 用户名 |
| `SMTP_PASSWORD` | 是 | 否 | SMTP 密码 |
| `SMTP_FROM` | 否 | 否 | 发件人地址，允许置空后回退到 `SMTP_USERNAME` |
| `EMAIL_CODE_EXPIRY_MINUTES` | 否 | 否 | 邮箱验证码有效期 |
| `EMAIL_CODE_DAILY_LIMIT` | 否 | 否 | 单邮箱日发送上限 |
| `EMAIL_CODE_IP_DAILY_LIMIT` | 否 | 否 | 单 IP 日发送上限 |

### 2.4 通知与支付

| 配置项 | 敏感 | 需重启 | 说明 |
|--------|------|--------|------|
| `BOT_NOTIFY_URL` | 否 | 否 | API 推送通知到 Bot 的地址 |
| `TELEGRAM_ADMIN_CHAT_ID` | 否 | 否 | 管理员通知 Chat ID |
| `telegram_approval_admin_ids` | 否 | 否 | 订阅审批消息接收与操作人员的 Telegram user_id 列表，多个 ID 用英文逗号分隔；为空时回退 `TELEGRAM_ADMIN_CHAT_ID` |
| `TELEGRAM_GROUP_CHAT_ID` | 否 | 否 | 群推送 Chat ID，允许置空后回退到管理员 Chat ID |
| `TELEGRAM_BOT_USERNAME` | 否 | 否 | Telegram Bot 用户名（不含 `@`），用于生成 Web 端 Deep-Link 一键绑定链接与 Telegram Login Widget；留空时仅展示手动 `/bind` 验证码并隐藏 Telegram 登录 |
| `TELEGRAM_LOGIN_ENABLED` | 否 | 否 | Web 登录页 Telegram Login Widget 一键登录开关（默认 `false`；开启前需配置 `TELEGRAM_BOT_USERNAME`、`TELEGRAM_BOT_TOKEN` 并在 `@BotFather` 执行 `/setdomain` 绑定 HTTPS 域名） |
| `TELEGRAM_MINI_APP_ENABLED` | 否 | 否 | Telegram Mini App 总开关（默认 `false`；启用后开放 `initData` 静默登录/顺手绑定，并在 Bot 主菜单、提醒卡片与左下角菜单按钮挂载小程序入口；关闭时恢复左下角 `/` 命令按钮） |
| `TELEGRAM_MINI_APP_URL` | 否 | 否 | Telegram Mini App 公开 HTTPS 根地址（如 `https://ember.example.com`），用于 Bot 生成 `web_app` 入口与续费直达按钮 |
| `TELEGRAM_EXPIRY_REMINDER_ENABLED` | 否 | 否 | 限时权益到期前私聊预警开关（默认 `false`） |
| `TELEGRAM_EXPIRY_REMINDER_DAYS` | 否 | 否 | 到期预警提前天数（逗号分隔正整数 `1..365`，默认 `3,1`） |
| `TELEGRAM_RETENTION_REMINDER_ENABLED` | 否 | 否 | 观看保号临检未达标私聊预警开关（默认 `false`） |
| `TELEGRAM_RETENTION_REMINDER_LEAD_DAYS` | 否 | 否 | 观看保号临检提前预警天数（`1..30`，默认 `3`） |
| `TELEGRAM_REMINDER_SCHEDULE` | 否 | 是 | 到期预警与保号临检提醒的 cron 调度表达式（按 `CRON_TIMEZONE` 执行，默认 `30 19 * * *`） |
| `STRIPE_SECRET_KEY` | 是 | 否 | Stripe 服务端密钥 |
| `STRIPE_SUCCESS_URL` | 否 | 否 | Stripe 支付成功跳转地址 |
| `STRIPE_CANCEL_URL` | 否 | 否 | Stripe 支付取消跳转地址 |

### 2.5 调度与全局时区配置

| 配置项 | 敏感 | 需重启 | 说明 |
|--------|------|--------|------|
| `CRON_ENABLED` | 否 | 是 | API 内置 cron 总开关 |
| `CRON_SCHEDULE` | 否 | 是 | 过期检查 cron 表达式 |
| `CRON_TIMEZONE` | 否 | 是 | Ember 全局业务时区，统一用于调度、日期边界、排行榜、播放记录和用户可见时间 |
| `RANKING_CRON_ENABLED` | 否 | 是 | 播放排行榜 cron 开关，默认 `false`；需同时开启 `CRON_ENABLED` |
| `RANKING_DAILY_SCHEDULE` | 否 | 是 | 日榜 cron 表达式，默认 `0 20 * * *`（每天 20:00） |
| `RANKING_WEEKLY_SCHEDULE` | 否 | 是 | 周榜 cron 表达式，默认 `30 20 * * 0`（周日 20:30） |
| `TV_CALENDAR_STARTUP_SYNC_ENABLED` | 否 | 是 | API 启动后是否自动执行一次追剧日历补偿同步 |
| `TV_CALENDAR_SYNC_SCHEDULE` | 否 | 是 | 追剧日历同步 cron 表达式 |

说明：

- `CRON_TIMEZONE` 是项目唯一的全局业务时区，不只是 cron 触发时区；禁止为排行榜、Playback Reporting 等子系统再引入独立时区配置。
- 外部系统返回 UTC 时间时，在协议边界显式转换；外部系统保存本地时间时，部署环境必须将其运行时区与 `CRON_TIMEZONE` 对齐。

- 上述配置已经由设置中心数据库托管，API 不再依赖 Docker 环境变量回退。
- 调度相关配置虽然也在数据库中，但当前仍是“启动时装配调度器”的模型，所以修改后需要重启 API。
- 排行榜按 `CRON_TIMEZONE` 执行：日榜读取当天、周榜读取本周日期范围内执行时已有的播放数据，调度时间不代表精确冻结的历史截止点。正式榜单保存后按 Bot 通知配置推送，页面空状态不承诺固定生成时间。

### 2.6 访问凭证

| 配置项 | 敏感 | 需重启 | 说明 |
|--------|------|--------|------|
| `external_api_key_hash` | 是 | 否 | 全局 Admin API Key 的 SHA-256 hash；由设置中心专用生成 / 禁用接口维护，空值表示未启用 |

说明：

- Admin API Key 明文格式为 `ember_sk_...`，只在生成或轮换响应中展示一次。
- 配置表只保存 hash，不保存明文；设置中心不允许手填 hash。
- 该 key 只用于 `/api/v1/admin/*` 管理员接口，不替代用户 JWT，也不替代 Bot 使用的 `INTERNAL_API_SECRET`。

### 2.7 运行与诊断

| 配置项 | 敏感 | 需重启 | 说明 |
|--------|------|--------|------|
| `LOG_LEVEL` | 否 | 否 | API/Gateway 应用日志级别，`info` 或 `debug`；默认 `info`，不读取同名环境变量 |

说明：

- API 保存 `LOG_LEVEL` 后立即原子切换当前进程；Gin 安全 access 摘要和 GORM 参数化 SQL 随新级别生效，不重建数据库连接。
- Gateway 启动时读取一次最终值，之后每个进入 Gateway Handler 的业务请求先读取进程缓存；缓存 5 秒内不访问数据库，TTL 到期后的并发刷新合并为一次数据库读取，单次读取上限 `500ms`。`/health` 不承担配置刷新职责。
- Gateway 刷新失败时保留上一次有效级别并继续处理请求；真实存储故障会退避 5 秒，避免数据库故障时逐请求重试；请求取消或超时不缓存或共享，健康等待者按自己的 context 重试。同一连续失败只记录一次 `log_level_refresh_failed`，恢复时记录 `log_level_refresh_recovered`。
- `debug` 仍不得输出 query value、Header 原值、Cookie、Token、Authorization、完整外部响应或其他敏感载体，也不控制浏览器 console、Nginx、Docker logging driver 或 PostgreSQL 原生日志。
- Python Bot 继续使用环境变量 `LOG_LEVEL`；后台修改不会改变 Bot 日志级别。

### 2.8 资源投稿

Web「系统设置 → 资源投稿」对应 API 的 `business` 组，使用数据库配置，只有超级管理员本人 JWT 可读写。共享 Admin API Key 获取的配置列表不含这些键，更新也会被拒绝。`GET /api/v1/internal/settings/:key` 不允许读取这七项，Bot 通过本人投稿接口获取所需信息。

| 键 | 默认值 | 作用 |
| --- | --- | --- |
| `RESOURCE_SUBMISSION_ENABLED` | `true` | 关闭后暂停新投稿、兑换包购买和续期，仍可处理已受理投稿，保留已购授权和到期回收 |
| `RESOURCE_SUBMISSION_DAILY_LIMIT` | `5` | 每个会员按 `CRON_TIMEZONE` 自然日共用 1–50 次额度 |
| `RESOURCE_SUBMISSION_DEFAULT_POINTS` | `10` | 受理时保存的基础分，范围 1–10000。调整只影响新投稿 |
| `RESOURCE_SUBMISSION_BONUS_LIMIT` | `100` | 审核人确认入库时单条投稿可追加的积分上限，范围 0–10000。设为 0 只发基础分，不影响已入账流水 |
| `HIDDEN_LIBRARY_DURATION_DAYS` | `30` | 每个兑换包独立计时，兑换或续期增加 1–365 天，修改不追溯已生效授权 |
| `HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS` | `3` | 临期提醒提前 0–15 天，0 表示关闭。启用 `CRON_ENABLED` 时按 `CRON_TIMEZONE` 每日 09:00 扫描，关闭提醒不影响到期回收 |
| `RESOURCE_SUBMISSION_RECEIVE_DIR` | `/最近接收` | 源账号已有的非根绝对路径，须与整理工具监听目录一致，不能包含路径穿越 |

投稿凭据使用 `CONFIG_ENCRYPTION_KEY` 派生密钥加密。接收使用已有源账号凭证和 `P115_PROXY_URL`。无法确认目标时停止，不创建目录、不回退到根目录。详见[分享接收合同](./p115-share-receive-contract.md)。

---

## 3. API 环境变量

以下配置仍然应通过环境变量注入，不放进设置中心。

### 3.1 `.env.example` 默认保留项

这些项是 API 启动硬依赖或只能放环境变量里的密钥，因此会保留在 `services/api/.env.example`。

| 配置项 | 敏感 | 说明 | 原因 |
|--------|------|------|------|
| `DATABASE_URL` | 是 | PostgreSQL 连接串 | API 启动硬依赖 |
| `JWT_SECRET` | 是 | 用户 JWT 签名密钥 | 登录态信任根，不应在线修改 |
| `CONFIG_ENCRYPTION_KEY` | 是 | 数据库敏感值加密与 Token HMAC 根密钥 | settings 敏感配置、115 Cookie 与 Emby Token 摘要的用途隔离根密钥 |
| `REDIS_URL` | 条件敏感 | 115 播放租约与转存配额 Redis 连接串 | API 用于展示用量，Gateway 用于准入和记账；缺失/非法/不可用时 115 加速失败关闭，普通 Emby 播放保持可用 |
| `INTERNAL_API_SECRET` | 是 | API 与 Bot 内部调用共享密钥 | 服务间鉴权根密钥 |
| `STRIPE_WEBHOOK_SECRET` | 是 | Stripe Webhook 签名密钥 | 仅启用 Stripe Webhook 时需要，且只能走环境变量 |
| `TURNSTILE_SECRET_KEY` | 是 | 登录 Turnstile 服务端校验密钥 | 仅启用 Turnstile 登录校验时需要，且不应进入设置中心 |
| `EMBY_WEBHOOK_TOKEN` | 是 | Emby Webhook token | 仅启用 Emby Webhook 回写追剧日历时需要，且只能走环境变量 |

### 3.2 `infrastructure/docker/.env.example` 可选覆盖

这些项不是 API 启动硬依赖，因此不写入 `services/api/.env.example`。官方 Compose 会同时注入 `ember-api` 与 `ember-gateway`，并在 `infrastructure/docker/.env.example` 以注释列出可选覆盖。

| 配置项 | 敏感 | 说明 | 原因 |
|--------|------|------|------|
| `P115_DATA_PLANE_RPS` | 否 | 115 Cookie/Web 数据面每账号令牌桶速率；默认 `2`，`0` 关闭等待；必须为有限值且 `0.01..100`。`Inf`/`NaN`/过小/过大/负数/负零（`-0`）或非法值保留默认；超过 `100` 时写日志 | 保守默认，仅部署覆盖 |
| `P115_DATA_PLANE_BURST` | 否 | 115 数据面每账号突发容量；默认 `4`，上限 `1000`。`<=0`、大于 `1000` 或非法值保留默认，不把 `0` 改写成 `1`；超量写日志。过大 Burst 在 float64 令牌上 `tokens--` 不再改变数值，等于关闭限流 | 与 RPS 配套的进程内限流 |
| `P115_DATA_PLANE_MAX_WAIT` | 否 | 本地限流最长等待；默认 `2s`，上限 `1m`。入队时理论等待超过即拒绝；已入队请求也监听该截止时间，令牌计时器晚触发时到期出队。均为 `ErrDataPlaneQueueLimited`，不回写 `provider_rate_limited` 冷却。必须为正且 `<=1m`，`0`/负值/超量/非法值保留默认；超量写日志 | 避免播放请求无限排队 |
| `P115_RATE_LIMIT_COOLDOWN` | 否 | Cookie API HTTP `429` 或业务码 `590075` 的账号冷却；默认 `15s`；`<=0` 或非法值保留默认 | 短暂冷却，不停用账号 |
| `P115_RISK_CONTROL_COOLDOWN` | 否 | 业务码 `911` 的账号验证冷却；默认 `30s`；`<=0` 或非法值保留默认 | 短暂冷却，验证拦截能否自动解除未证实 |

`P115_DATA_PLANE_*` 在每个进程首次构造生产 Cookie Adapter 时读取，后续 Adapter 共用该进程内 UID 限流器；API/Gateway 不共享内存。空闲且令牌自然回满后回收桶，tombstone 提交后的清理也不提前重置余额或丢弃 FIFO 等待者；重绑不刷新突发额度。裸 HTTP `403`、CDN 拒绝和普通网络故障均不触发账号冷却。源取链和 CDN Range 各为代码内固定 5 秒窗口，不新增总读取超时或子系统时区环境变量。

说明：

- 留空则使用进程内默认值；Compose 只是把覆盖值同时注入两个进程。
- 它们不是启动硬依赖，未出现在 `services/api/.env.example`。

### 3.3 仍是环境变量来源，但不放进 `services/api/.env.example` 的项

这些值仍然可能由部署环境控制，但不是 API 示例文件的启动硬依赖。`ADMIN_USERNAME` / `ADMIN_PASSWORD` 会出现在 `infrastructure/docker/.env.example`，仅用于 users 表为空时的首次初始化。

| 配置项 | 敏感 | 说明 | 原因 |
|--------|------|------|------|
| `TRUSTED_PROXIES` | 否 | API 可采信 `X-Forwarded-For` 的代理 IP/CIDR，逗号分隔；留空为回环与私有网段，非空时完整替换默认值，格式错误拒绝启动 | 取决于部署拓扑，影响验证码 IP 配额与来源日志 |
| `PORT` | 否 | API 监听端口 | 有默认值 `8080`，属于进程启动参数 |
| `ADMIN_USERNAME` | 否 | 首次初始化管理员用户名 | 仅首次启动且需要初始化管理员时才有意义 |
| `ADMIN_PASSWORD` | 是 | 首次初始化管理员密码 | 仅首次启动且需要初始化管理员时才有意义 |

说明：

- `WEBHOOK_TOKEN` 已废弃，当前只保留 `EMBY_WEBHOOK_TOKEN`。
- `CONFIG_ENCRYPTION_KEY` 不作为客户端认证凭证；它负责数据库敏感配置与 `p115_accounts.cookie_ciphertext` 的加解密，并分别按 `emby-access-token`、`p115-playback-account-key`、`p115-playback-session-fingerprint` purpose 派生隔离 HMAC 密钥。
- `EMBY_URL`、`EMBY_API_KEY`、`TMDB_API_KEY`、`MOVIEPILOT_*`、`SMTP_*`、`CRON_*`、`BOT_NOTIFY_URL`、`TELEGRAM_ADMIN_CHAT_ID`、`TELEGRAM_GROUP_CHAT_ID` 已按设置中心模型管理，不再作为 API `.env.example` 的默认项。

### 3.4 Gateway 部署变量

| 配置项 | 敏感 | 说明 |
|--------|------|------|
| `PLAYBACK_GATEWAY_PORT` | 否 | Gateway 宿主机回环映射端口；默认 `8081`，Compose 将其映射到 Gateway 固定的容器内 `8081`，Go 进程不读取 |
| `REDIS_URL` | 条件敏感 | API 与 Gateway 共用的 Redis DSN；官方 Compose 缺省为 `redis://redis:6379/0`，外部 Redis 可覆盖 |
| `REDIS_IMAGE` | 否 | 只控制 Compose 内置 Redis 镜像；默认浮动 `redis:alpine`，不作为服务端版本锁定或兼容性声明 |
| `PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX` | 否 | 可选本地媒体源：Emby MediaSource Path 中可映射到本地的前缀，即 STRM 写入的播放路径根；须为规范、非 `/` 的绝对 POSIX 路径 |
| `PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT` | 否 | 可选本地媒体源：Gateway 容器内只读挂载的本地媒体根目录；规则同上，启动时以 `os.Root` 打开 |

API 固定使用默认端口 `8080`，Gateway 固定监听 `:8081`。直接运行 `ember gateway` 也使用 `8081`；不再提供 `PLAYBACK_GATEWAY_LISTEN_ADDR`。

本地媒体源两项必须同时配置或同时留空；只配置一项、路径不规范或根目录不可用时 Gateway 拒绝启动。两项只从环境变量读取，不进入设置中心，与容器只读挂载一起变更。行为合同见 [端到端流程 1.5 节](./p115-playback-end-to-end-flow.md#15-本地媒体源硬盘优先可选)。

私家车队的「允许成为 115 车主」按套餐分组配置，两种播放模式均默认关闭，不影响个人播放和乘客资格。私家车队使用相同的 Redis 租约和个人转存额度。车位数由个人账号总容量减一，邀请码固定 24 小时有效，不增加全局设置。兼容模式仍按用户和实际 Provider 账号分别执行安全限额。

`REDIS_URL` 不进入设置中心。客户端固定 `500ms` 连接/读/写超时并关闭自动重试，不执行 `INFO` 或版本探测。当前只支持一个 Gateway 进程，不承诺多 Gateway、Redis Cluster 或跨主机时钟兼容；Redis 当前 Key 是唯一真相，重启或数据丢失后缺失 Key 按零重新开始，不从 PostgreSQL 重建。连接串、Redis Key 和 Lua 参数不得进入日志。

---

## 4. Bot 环境变量

Bot 进程当前仍主要依赖环境变量启动；`.env.example` 保留启动硬依赖和跨进程共用的运维参数。

### 4.1 `.env.example` 默认保留项

| 配置项 | 敏感 | 默认值 | 说明 |
|--------|------|--------|------|
| `TELEGRAM_BOT_TOKEN` | 是 | — | Telegram Bot Token |
| `TELEGRAM_UPDATE_MODE` | 否 | `webhook` | Telegram 更新接入模式，`webhook` 或 `polling` |
| `TELEGRAM_WEBHOOK_SECRET` | 条件敏感 | — | `webhook` 模式下的 Telegram Webhook 校验密钥 |
| `INTERNAL_API_SECRET` | 是 | — | 与 API 共享的内部调用密钥 |
| `WEBHOOK_URL` | 条件敏感 | — | `webhook` 模式下的 Bot 对外 Webhook 地址 |
| `LOG_LEVEL` | 否 | `info` | 仅控制 Python Bot；`debug` 增加 Bot 应用诊断，Uvicorn 原生 access 固定关闭并使用脱敏路由模板摘要，第三方 HTTP logger 仍保持 `WARNING` |

### 4.2 仍支持环境变量回退，但不放进 `.env.example` 的项

| 配置项 | 敏感 | 默认值 | 说明 |
|--------|------|--------|------|
| `TELEGRAM_ADMIN_CHAT_ID` | 否 | — | 管理员 Chat ID；运行期优先读 API 设置中心，env 仅作回退 |
| `TELEGRAM_GROUP_CHAT_ID` | 否 | — | 群组 Chat ID；运行期优先读 API 设置中心，env 仅作回退 |
| `API_URL` | 否 | `http://localhost:8080` | API 地址；有默认值，不必写进示例 |
| `BOT_PORT` | 否 | `8000` | Bot 监听端口；有默认值，不必写进示例 |

说明：

- Bot 在运行期会通过 API 内部接口读取 `TELEGRAM_ADMIN_CHAT_ID`、`telegram_approval_admin_ids`、`TELEGRAM_GROUP_CHAT_ID`、`notify_group_link` 和 `telegram_welcome_message_template`，并做短 TTL 缓存。
- 当 API 未返回值时，Bot 会回退到本地环境变量中的 Chat ID。
- `telegram_approval_admin_ids` 只表示订阅审批人员，不从 Telegram 群管理员或 Ember 后台管理员自动推导；留空时订阅审批通知回退到 `TELEGRAM_ADMIN_CHAT_ID`。
- `polling` 模式下不再需要 Telegram 使用的公网域名和 HTTPS 回调入口，但 Bot 自身仍要保留内网可达地址，供 API 通过 `BOT_NOTIFY_URL` 调用 `/notify/*`。
- 因此 `TELEGRAM_ADMIN_CHAT_ID`、`TELEGRAM_GROUP_CHAT_ID` 对 Bot 来说仍可保留 env 兜底，但不再属于推荐写进示例文件的默认项。

---

## 5. Web 构建期变量

这些变量只影响前端静态产物中的构建元信息展示，不进入设置中心，也不应作为运行期配置依赖。

| 配置项 | 敏感 | 默认值 | 说明 |
|--------|------|--------|------|
| `VITE_GIT_COMMIT_SHA` | 否 | 本地 `git rev-parse --short=12 HEAD` 或空 | 当前 Web 构建对应的 commit；GitHub Actions 构建镜像时由 `${{ github.sha }}` 注入 |
| `VITE_GITHUB_REPOSITORY` | 否 | `konghanghang/ember` | GitHub 仓库 slug，用于生成仓库链接 |
| `VITE_GITHUB_REPOSITORY_URL` | 否 | `https://github.com/<VITE_GITHUB_REPOSITORY>` | 仓库完整 URL；提供后优先于 slug 生成值 |

说明：

- 本地 `npm run build` 会优先使用环境变量，缺失时尝试从当前 Git 仓库读取短 hash。
- Docker 构建上下文是 `services/web`，镜像构建时看不到仓库 `.git`，需要通过 Docker build args 注入 `VITE_GIT_COMMIT_SHA`。
- 如果 hash 缺失或不是合法 hex commit，前端会降级展示 `dev`，链接回仓库首页。

---

## 6. 关键密钥说明

### `JWT_SECRET`

- 用途：签发和校验用户登录 JWT
- 影响面：所有前台/后台用户登录态
- 备注：修改后，旧登录态会全部失效

### `INTERNAL_API_SECRET`

- 用途：API 与 Bot 之间的内部接口鉴权；`ember-gateway`（播放回写）与 `ember-api`（容量清理 cron）也用它调用 Bot `/notify/p115-account-alert` 推送 115 账号状态告警（Gateway 缺少该值时告警请求会被 Bot 拒绝，播放不受影响）
- 使用方式：`X-Internal-Secret` 请求头
- 约束：API 与 Bot 启动期都会校验非空、长度至少 32 字符，并拒绝 `.env.example` 占位值
- 备注：这是服务间信任根，不应放进设置中心

补充约束：

- 当前只允许通过环境变量提供，不允许通过设置中心热更。
- 设置中心可以展示该项的只读状态与来源，但不得回显明文。
- 运维变更该值后，API、Gateway 与 Bot 必须同步重启并同时切换，否则 Internal API 与 115 账号告警会失效。

### `external_api_key_hash`

- 用途：校验外部自动化脚本调用 `/api/v1/admin/*` 时携带的 Admin API Key
- 使用方式：`Authorization: Bearer ember_sk_xxx`
- 存储方式：数据库 `settings.external_api_key_hash` 只保存 SHA-256 hash，明文只在生成时返回一次
- 备注：禁用时清空该配置项即可立即失效；它不允许访问用户侧接口或 `/api/v1/internal/*`

### `STRIPE_WEBHOOK_SECRET`

- 用途：校验 Stripe Webhook 签名
- 备注：这是 Stripe 外部平台定义的签名密钥，不应与其他密钥复用

### `EMBY_WEBHOOK_TOKEN`

- 用途：保护 `/api/v1/webhooks/emby?token=...`
- 备注：这是项目内自定义的 Webhook 口令，不参与 JWT 或内部服务鉴权

### `CONFIG_ENCRYPTION_KEY`

- 用途：加密/解密数据库中的敏感配置、115 Cookie 和投稿分享凭据
- 影响面：`EMBY_API_KEY`、`SMTP_PASSWORD`、`STRIPE_SECRET_KEY` 等 settings 敏感值、`p115_accounts.cookie_ciphertext`、`resource_submissions.share_ciphertext`，以及 Emby Token、115 playback 账号键和播放会话指纹的 purpose 隔离 HMAC
- 兼容约束：API 与 Gateway 都接受非空、无首尾空白和换行的已有密钥，不对历史密钥追加长度门槛；新部署仍应使用随机的至少 32 字节密钥
- 备注：如果该值缺失或变更错误，数据库里已有的敏感配置、115 Cookie 和投稿分享凭据都会无法解密，已有 Emby Token 摘要也无法再命中并要求客户端重新登录；共享 `security/secretbox` 保持原 ConfigService AES-GCM 密文格式兼容，并为 115 Cookie 与 Emby Token 使用不同 purpose 派生隔离密钥
- 轮换边界：禁止为了满足新建议而直接补长或替换已有值；强制升级密钥强度必须另行实现“旧密钥解密 → 新密钥重加密 → Token 重新登录”的受控轮换流程

---

## 7. 运维建议

1. 修改数据库配置前，先确认 `CONFIG_ENCRYPTION_KEY` 已正确注入。
2. 修改调度配置后，记得重启 API。
3. 不要把 `JWT_SECRET`、`INTERNAL_API_SECRET`、`STRIPE_WEBHOOK_SECRET`、`CONFIG_ENCRYPTION_KEY` 合并成同一个值。
4. Bot 部署时，应显式提供 `INTERNAL_API_SECRET`、`TELEGRAM_BOT_TOKEN`；若使用 `webhook` 模式，还需额外提供 `TELEGRAM_WEBHOOK_SECRET` 和 `WEBHOOK_URL`。
5. 如果需要把旧环境变量导入数据库，优先使用设置中心现有的导入能力，而不是手工改表。
6. 轮换 Admin API Key 前先确认外部脚本可同步更新；重新生成后旧 key 会立即失效。

## 观看保号调度

`WATCH_RETENTION_SCHEDULE` 属于设置中心运行期数据库配置，默认 `0 2 * * *`；不读取同名环境变量，使用 `CRON_TIMEZONE`，受 `CRON_ENABLED` 控制。只支持五字段日历 cron 及 `@daily` 等日历描述符；禁止自带 `TZ`/`CRON_TZ`，拒绝 `@every` 间隔表达式。保存、运行期注册及首次日期计算共用该合同，修改后重启 API 生效。已有不支持的配置会暂停保号并记录错误，其他 cron 保持运行，权益展示不再提供检查日期；管理员修正后重启恢复。分组开关、周期与分钟数通过分组接口配置，不新增部署环境变量。详细行为见[观看保号运行手册](../runbooks/watch-retention.md)。
