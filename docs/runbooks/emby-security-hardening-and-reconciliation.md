# Emby 账号安全加固与应急对账手册

本手册用于 Ember 生产部署的 Emby 账号安全基线加固、Emby 与 `ember.users` 差集审计、异常入侵应急取证，以及 Emby API Key 零中断轮换。

> 所有示例中的 `http://emby:8096`、`emby.example.com`、`YOUR_EMBY_API_KEY` 均为占位值；执行命令时替换为实际内网地址与凭据，不要在日志或工单中保留明文密钥。

---

## 一、Emby 登录面与反代加固

### 1. 检查并清空 `/emby/Users/Public` 暴露面

无需鉴权即可查询当前暴露在登录页的公开用户数：

```bash
curl -s http://emby:8096/emby/Users/Public | jq 'length'
```

预期结果为 `0`。若大于 `0`，批量将所有现存用户设置为登录页隐藏（不影响用户正常输入账号密码登录）：

```python
import json
import urllib.request

BASE = 'http://emby:8096'
HEADERS = {'X-Emby-Token': 'YOUR_EMBY_API_KEY', 'Content-Type': 'application/json'}

req = urllib.request.Request(f'{BASE}/emby/Users', headers=HEADERS)
users = json.loads(urllib.request.urlopen(req, timeout=15).read().decode())

for user in users:
    policy = user.get('Policy') or {}
    if not policy.get('IsHidden') or not policy.get('IsHiddenRemotely'):
        policy['IsHidden'] = True
        policy['IsHiddenRemotely'] = True
        up = urllib.request.Request(
            f"{BASE}/emby/Users/{user['Id']}/Policy",
            data=json.dumps(policy).encode('utf-8'),
            headers=HEADERS,
            method='POST',
        )
        urllib.request.urlopen(up, timeout=15)
```

执行后再次请求 `/emby/Users/Public`，确认返回 `[]`。

### 2. 检查 Ember 新开号策略模板默认隐藏

避免后续经 Ember 注册的新用户重新出现在公开列表，在 Ember 管理后台或数据库检查 `plan_group_emby_policy_templates`，确保所有分组模板默认包含：

- `IsHidden = true`
- `IsHiddenRemotely = true`

### 3. 在公网入口 Nginx 配置按 IP 登录限流

Emby 内置的 `LoginAttemptsBeforeLockout` 按**用户名**锁定而非按来源 IP 锁定；对唯一管理员设置过低阈值容易被恶意试错反锁。防爆破应优先放在**直接承接公网客户端流量的 Nginx 层**（若存在外部中转反代节点，限流必须加在该中转节点上）：

```nginx
# 放在 http 块或 conf.d 顶层：按真实客户端 IP 限流
limit_req_zone $binary_remote_addr zone=emby_auth:10m rate=10r/m;

server {
    listen 443 ssl;
    server_name emby.example.com;

    location ~* ^/(?:emby/)?Users/AuthenticateByName$ {
        limit_req zone=emby_auth burst=5 nodelay;
        limit_req_status 429;

        proxy_pass http://emby_backend;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
    }

    location / {
        proxy_pass http://emby_backend;
    }
}
```

- 若 Nginx 前面经过 CDN，务必先配置 `set_real_ip_from` 与 `real_ip_header X-Forwarded-For; real_ip_recursive on;`，确保 `$binary_remote_addr` 为真实客户端 IP。
- 修改后执行 `nginx -t && nginx -s reload`，并确认 `/emby/System/Ping` 返回 `HTTP 200`。
- 若管理员账号因误配 `LoginAttemptsBeforeLockout` 被锁定，可通过有效 API Key 调用 `POST /emby/Users/{id}/Policy` 将 `IsDisabled` 设为 `false` 立即解锁。

### 4. 收敛 Ember 到 Emby 的内网调用

Ember 后端（`ember-api` / `ember-gateway`）与 `emby` 处于同一 Docker 网络时，应将数据库 `settings` 表中的 `EMBY_URL` 设为内网地址（如 `http://emby:8096`），仅将 `NEXT_PUBLIC_EMBY_URL` 保留为公网访问域名：

```sql
SELECT key, value FROM settings WHERE key IN ('EMBY_URL', 'NEXT_PUBLIC_EMBY_URL');
```

在计划收紧宿主机 Emby 映射端口（例如改为 `127.0.0.1:8096:8096`）之前，必须先确认：

1. `settings.EMBY_URL` 已切换为 Docker 内网地址，不再经由宿主机公网 IP 访问；
2. 外部中转反代节点没有直连该宿主机端口（否则应改连源站 Nginx 或在宿主机防火墙仅放行中转节点 IP）。

同时在 Emby `system.xml` 中保持 `<IsBehindProxy>true</IsBehindProxy>`。

---

## 二、Emby 与 `ember.users` 差集审计

定期或在怀疑存在越权开号时，对比 Emby 全量用户与 Ember 数据库 `users` 表，筛出绕过 Ember 私自创建的野号，以及异常管理员/全库权限账号：

```bash
EMBER_USERS=$(docker exec postgres psql -U ember -d ember -Atc \
  "SELECT COALESCE(emby_id,'') || '|' || COALESCE(username,'') FROM users")

python3 - "$EMBER_USERS" <<'PY'
import json, sys, urllib.request

ember_ids, ember_names = set(), set()
for line in sys.argv[1].splitlines():
    if '|' not in line:
        continue
    eid, uname = line.split('|', 1)
    if eid.strip():
        ember_ids.add(eid.strip().lower())
    if uname.strip():
        ember_names.add(uname.strip().lower())

req = urllib.request.Request(
    'http://emby:8096/emby/Users',
    headers={'X-Emby-Token': 'YOUR_EMBY_API_KEY'},
)
users = json.loads(urllib.request.urlopen(req, timeout=20).read().decode())

admins = [u['Name'] for u in users if (u.get('Policy') or {}).get('IsAdministrator')]
all_libs = [u['Name'] for u in users if (u.get('Policy') or {}).get('EnableAllFolders')]
untracked = [
    (u.get('DateCreated', ''), u.get('Name'), u.get('Id'),
     bool((u.get('Policy') or {}).get('IsAdministrator')),
     bool((u.get('Policy') or {}).get('EnableAllFolders')))
    for u in users
    if (u.get('Id') or '').lower() not in ember_ids
    and (u.get('Name') or '').lower() not in ember_names
]

print('ADMINS:', admins)
print('ENABLE_ALL_FOLDERS:', all_libs)
print(f'UNTRACKED_IN_EMBER ({len(untracked)}):')
for row in sorted(untracked, reverse=True):
    print(' ', row)
PY
```

核对差集结果后的处理口径：

- **确认是合法自建账号**：在 `ember` 数据库中补录 `users`（绑定 `emby_id`、`plan_group`、`is_active = true`）与 `user_entitlements`（设置 `validity_type` 与有效期），纳入统一管理。
- **确认是入侵私建野号**：记录账号 ID 后通过 `DELETE /emby/Users/{id}` 彻底删除，并重新跑一次上方脚本确认 `ADMINS`、`ENABLE_ALL_FOLDERS` 和 `UNTRACKED_IN_EMBER` 归零。

---

## 三、应急取证与管理员凭证重置

### 1. 只读排查 `activitylog.db`

通过只读 URI 打开 Emby 的 `activitylog.db`，定位登录失败（通常 `TypeId=7`）、新建用户（`TypeId=6`）、策略变更（`TypeId=2`）与密码修改（`TypeId=1`）时间线，判断是否遭遇密码喷洒或单点撞库：

```python
import datetime, sqlite3

db = sqlite3.connect('file:/opt/emby/config/data/activitylog.db?mode=ro', uri=True)
print('TYPES:', db.execute('SELECT TypeId, Name FROM ActivityLogTypes').fetchall())

rows = db.execute("""
    SELECT Id, DateCreatedMs, TypeId, Name, Overview
    FROM ActivityLog
    WHERE TypeId IN (1, 2, 3, 6, 7)
    ORDER BY Id DESC
    LIMIT 100
""").fetchall()

for rid, ms, tid, name, ov in rows:
    ts = datetime.datetime.fromtimestamp(ms / 1000).strftime('%Y-%m-%d %H:%M:%S')
    print(f'[{rid}] {ts} | t={tid} | {name} | {(ov or "").replace(chr(10), " ")[:80]}')
```

### 2. 管理员双端强密码轮换与会话清理

1. 生成 16～20 位高熵随机强密码（大小写字母 + 数字），在 Emby 为管理员重置密码并验证：
   - 新密码调用 `POST /emby/Users/AuthenticateByName` 返回 `200`；
   - 空密码调用同一接口返回 `401`。
2. 同步更新 `ember.users` 中该管理员的 `password`（标准 bcrypt `$2a$10$` 哈希），保证 Ember Web 与 Emby 密码一致。
3. 查询 `GET /emby/Devices`，对管理员名下所有异常或未知设备执行 `DELETE /emby/Devices?Id={deviceId}`，使旧 `AccessToken` 立即失效。

---

## 四、Emby API Key 零中断轮换步骤

一旦管理员凭据泄露或怀疑 API Key 外泄，按「先建新 Key → 替换应用 → 验证连通 → 撤销旧 Key」顺序全量轮换：

1. **盘点现有 Key**：调用 `GET /emby/Auth/Keys`，核对所有 `AppName` 与 `DateCreated`；确认无用的临时 Key 可直接 `DELETE /emby/Auth/Keys/{accessToken}` 撤销。
2. **创建新 Key（保留旧 Key 并存）**：对每个在用应用调用 `POST /emby/Auth/Keys?App=<AppName>`，再次 `GET /emby/Auth/Keys` 按 `DateCreated` 区分新旧 Token。
3. **更新 Ember 中的 `EMBY_API_KEY`**：
   - 优先在 Ember 管理后台或通过 `PATCH /api/v1/admin/configs/EMBY_API_KEY` 更新，由服务端 `secretbox`（基于 `CONFIG_ENCRYPTION_KEY` 的 SHA-256 + AES-256-GCM）加密写入 `settings` 表并刷新缓存；
   - 随后调用 `POST /api/v1/admin/system/test-emby` 验证新 Key 连通性。
4. **更新其余联动应用**：将各自新 Key 写入对应配置文件或数据库后重启/重载，并验证返回 `HTTP 200` 且日志无 `401 Unauthorized`。
5. **撤销全部旧 Key**：确认所有应用均已切到新 Key 后，使用新管理员 Key 逐个 `DELETE /emby/Auth/Keys/{oldAccessToken}`，最后再次 `GET /emby/Auth/Keys` 核对仅剩新 Key。

---

## 五、例行安全巡检基线

| 检查项 | 预期健康状态 |
| --- | --- |
| `GET /emby/Users/Public` | 返回 `[]`（0 个公开用户） |
| Emby 管理员与全库权限账号 | 仅包含预期管理员账号 |
| Emby 与 `ember.users` 差集 | 差集为 `0`，无未纳管野号 |
| `GET /emby/Auth/Keys` | 仅存在当前在用应用，无闲置或未知 Key |
| Ember `settings.EMBY_URL` | 指向内网地址（如 `http://emby:8096`），与 `NEXT_PUBLIC_EMBY_URL` 分离 |
| 公网入口 Nginx 登录接口 | 已对 `/Users/AuthenticateByName` 启用按真实 IP 限流（`429`） |
