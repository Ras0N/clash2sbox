# clash2sbox

将 Clash 订阅（Base64 节点列表）转换为 Sing-box 1.14+ 完整配置，并通过 HTTP 供 Sing-box 直接导入。

## 运行

```bash
go run ./cmd/server
# 或
go build -o bin/clash2sbox.exe ./cmd/server
./bin/clash2sbox.exe --listen 127.0.0.1:1089
```

长参数使用 `--name`；单字符缩写使用 `-x`（例如 `-l`、`-d`、`-a`）。`-listen` 这类单横线多字符写法会被拒绝。查看全部参数：`--help` 或 `-h`。

### GUI 启动器（Windows）

先编译服务端，再编译启动器：

```bash
go build -o bin/clash2sbox.exe ./cmd/server
dotnet build launcher/Clash2Sbox.Launcher.csproj -c Release
```

运行：`launcher/bin/Release/net9.0-windows/Clash2Sbox.Launcher.exe`

可启动/停止后台服务、打开管理页；关闭启动器不会停止已启动的服务。

- Web 管理页：`http://127.0.0.1:1089/`
- Sing-box 订阅：`http://127.0.0.1:1089/sub/{uuid}`
- 默认仅本机可访问；局域网访问加 `--allow-lan`（或 `-a`）
- 默认 UA：`clash-verge/v2.5.10`（可用 `--ua` / `-u`、全局设置或创建时填写覆盖）

数据文件默认写在 `data/clash2sbox.db`。

## 常用参数

| 参数 / 缩写 / 环境变量 | 默认 | 说明 |
|------------------------|------|------|
| `--listen` / `-l` / `LISTEN_ADDR` | `127.0.0.1:1089` | HTTP 监听（无 `--allow-lan` 时强制本机） |
| `--allow-lan` / `-a` / `ALLOW_LAN` | off | 监听 `0.0.0.0`，允许局域网访问 |
| `--trust-proxy` / `-t` / `TRUST_PROXY` | **on** | 信任本机/内网反代传来的 `X-Real-IP`、`X-Forwarded-For`（`TRUST_PROXY=0` 可关） |
| `--data` / `-d` / `DATA_DIR` | `data` | 数据目录 |
| `--ua` / `-u` / `DEFAULT_UA` | `clash-verge/v2.5.10` | 拉取订阅默认 UA |
| `MIXED_PORT` | `2080` | 生成配置中的 mixed 入站端口 |

### Nginx 反代

后端建议只监听本机，并开启 `--trust-proxy`，以便限流按真实客户端 IP 计数：

```bash
./bin/clash2sbox.exe --listen 127.0.0.1:1089 --trust-proxy
```

```nginx
server {
    listen 80;
    server_name clash2sbox.example.com;

    location / {
        proxy_pass http://127.0.0.1:1089;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;   # 不要用 $proxy_add_x_forwarded_for
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
    }
}
```

说明：默认开启。仅当直连对端为 **loopback / 私网** 时才会读转发头；限流「本机」只看 peer，忽略伪造的 `127.0.0.1`。转发头里的回环/私网值会被丢弃。可用 `TRUST_PROXY=0` 关闭。

### SSRF 防护（订阅拉取）

服务端代拉订阅 URL，已做基础 SSRF 拦截（创建/更新/刷新/备份导入均校验）：

- 仅允许 `http` / `https`
- 拒绝 `localhost`、回环、私网、链路本地、云元数据地址（如 `169.254.169.254`）等
- DNS 解析后在 **拨号前** 再次过滤 IP；重定向目标同样校验
- **不使用** `HTTP_PROXY` / `HTTPS_PROXY` 环境代理（避免经代理绕过私网过滤）

这不能替代鉴权：未登录或弱口令时攻击面仍在，请保持鉴权开启。

请求体与超时：登录/鉴权 JSON ≤ 4 KiB；普通 API JSON ≤ 1 MiB；备份导入 ≤ 16 MiB。HTTP Server 设有 Read/Write/Idle 超时；订阅抓取跟随请求 `context`（客户端断开即取消）。

### 订阅刷新策略

| 场景 | 行为 |
|------|------|
| 启动服务、打开管理页（`GET /api/subscriptions`）、访问 `/sub/{uuid}` | 后台检查全部已启用订阅，按各自刷新规则刷新过期缓存（检查最多每分钟一次；同一订阅同一时刻只抓一次） |
| 未配置 `refresh_interval_sec`（0） | 按 **24 小时** 默认规则兜底刷新 |
| 配置了 `refresh_interval_sec > 0` | 以配置为准，按该间隔判断是否刷新（即使超过 24 小时也按配置） |
| 访问 `/sub/{uuid}` 且该订阅缓存已过期 | 先同步刷新再返回；上游失败则回退缓存（`X-Cache: HIT`） |
| 抓取失败 | 1 小时内不重复自动重试，避免持续打上游；手动刷新不受限 |

---

## 登录与鉴权

**默认开启鉴权。** 未登录访问 `/` 会跳到访客页 `/status.html`；每次进程启动会清空全部 Session，需重新登录。

- **首次设密只能在服务器 CLI**：`./bin/clash2sbox.exe --set-password '密码'`（Web `/api/setup` 已关闭，防抢注）
- 已设密码：打开 `/login.html` 或在状态页点「管理员登录」
- 登录页「忘记密码？」→ `/forgot.html` 说明页（**仅说明，不提供在线找回**）

### 忘记密码（无 Web 自助恢复）

后台管理端**不做**忘记密码恢复（无邮件/短信/在线重置）。忘记密码时请登录**运行服务的机器**，用命令行重置：

```bash
# 清除旧凭据并写入新密码后退出（两项必须一起用）
./bin/clash2sbox.exe --reset-auth --set-password '新密码'

# 或直接覆盖密码再启动
./bin/clash2sbox.exe --set-password '新密码' --listen 127.0.0.1:8889
```

```bash
# 若库中曾显式关闭鉴权，可再打开：
./bin/clash2sbox.exe --enable-auth

# 允许局域网访问
./bin/clash2sbox.exe --allow-lan -l 127.0.0.1:8889
```

| 页面 / API | 说明 |
|------------|------|
| `/setup.html` | 首次设密说明（引导 CLI，无在线设密） |
| `/login.html` | admin 登录（用户名固定；Cookie 会话） |
| `/forgot.html` | 忘记密码说明（引导服务器侧重置，无在线找回） |
| `/status.html` | 访客状态页 + 动态在线时长 |
| `POST /api/login` | 登录，仅 Set-Cookie（响应体不含 token） |
| `POST /api/setup` | **已禁用**，固定返回 403 |
| `GET /api/me` | 登录态 / 角色（匿名不暴露 `password_set`） |
| `GET /api/status` | 匿名状态（含 `started_at`） |
| `GET/PUT /api/auth/settings` | 安全设置（需已登录） |

密码使用 **Argon2id** 存储（当前约 **16 MiB**/次）。会话 token 仅放在 HttpOnly Cookie，SQLite 只存 `sha256(token)`。

### 限流与并发

| 规则 | 说明 |
|------|------|
| 登录 IP 限流 | 非本机直连 peer：每 **30s** 最多 **5** 次 `/api/login`；超出返回 `429` |
| 本机豁免 | 仅按 **TCP peer** 判断 `127.0.0.1` / `::1`（转发头不能伪装成本机） |
| 并发上限 | 按内存预算 **512 MiB ÷ 16 MiB = 32**；非本机在途请求超过 32 返回 `503` |

启动日志会打印 `max_concurrent_nonlocal=32`。旧密码哈希若仍为 64 MiB 参数，登录成功后会自动重哈希为 16 MiB。

### 设计说明（实现对照）

### 目标

| 范围 | 策略 |
|------|------|
| Web 管理页 + 写操作 `/api/*` | 开启鉴权后需以 **admin** 登录 |
| 访客模式（Guest） | 未登录也可进入只读状态页，见下方 |
| `GET /sub/{uuid}` | **默认仍公开**（方便 Sing-box 拉取）；可选「订阅也需 Token」 |
| `GET /api/health`、`GET /api/status` | 匿名可访问（仅状态/uptime，无敏感配置） |

### 认证方式

1. **固定用户名 `admin` + 单口令**（不做多用户）
   - 登录表单用户名固定为 `admin`（前端可只读或隐藏，后端校验时忽略其它用户名）
   - **首次密码必须用 CLI** `--set-password` / `ADMIN_PASSWORD`；Web `/api/setup` 已关闭
   - 密码用 **Argon2id** 哈希存 SQLite，不明文保存（约 16 MiB/次）
2. **登录态**
   - `POST /api/login`：body `{ "username":"admin", "password":"..." }` → 校验 → 签发 **Session Token**（随机 32 字节）
   - 浏览器只走 Cookie：`HttpOnly` + `SameSite=Strict`；HTTPS 下用 `__Host-clash2sbox_session` 且 `Secure`
   - 响应体**不回显** token；不接受 `?token=`；管理页不写 `sessionStorage`
   - 脚本仍可带 `Authorization: Bearer`（与 Cookie 同一会话哈希）
   - `POST /api/logout`：作废当前会话并清 Cookie
   - `GET /api/me`：返回 `{ authenticated, role, auth_enabled, ... }`（匿名不暴露是否已设密码）
3. **会话存储**
   - SQLite 表 `sessions` 存 **token 的 SHA-256**，以及 `created_at` / `expires_at` / `last_seen_at`
   - 绝对有效期由 `session_ttl_hours`（钳制 **1..720**）决定；空闲约 12 小时；Touch 最多每分钟写库一次

### 访客模式（Guest）

开启鉴权且**未登录**时，不强制挡在登录页：可进入访客界面（或点「以访客浏览」）。

| 能力 | 访客 | admin |
|------|------|-------|
| 查看服务器状态页 | ✓ | ✓ |
| 动态在线时长（uptime） | ✓ | ✓ |
| 订阅数、最近刷新等非敏感摘要 | ✓（可选） | ✓ |
| 增删改订阅、改设置、备份导入导出 | ✗ | ✓ |
| 预览完整节点/配置内容 | ✗ | ✓ |

**状态页内容（访客默认落地页）：**

- 服务名 / 版本
- 运行状态：正常 / 异常
- **已运行时长**：前端用 `started_at`（ISO8601）每秒本地刷新，显示为 `Xd Xh Xm Xs`，不必每秒打 API
- 可选：订阅数量、监听地址（不含密钥）

**相关 API（匿名白名单）：**

- `GET /api/health` → `{ "ok": true, "uptime": "..." }`（现有）
- `GET /api/status` → `{ "ok", "version", "started_at", "uptime_seconds", "subscription_count", "listen" }`  
  仅汇总字段，不含订阅 URL、节点、密码哈希

访客点「管理员登录」进入登录页；登录成功后进入完整管理页。

### 鉴权开关

| 设置项 | 说明 |
|--------|------|
| `auth_enabled` | 总开关；关闭时行为与现在一致（人人可管） |
| `password_hash` | admin 的 Argon2id 编码串；开启鉴权前必须已设置 |
| `session_ttl_hours` | 会话时长 |
| `guest_enabled` | 默认 true；关闭则未登录只能看到登录页 |
| `protect_subscribe` | 为 true 时，`/sub/{uuid}` 也要求 Cookie 或 Bearer（无 query token） |

开启流程建议：

1. 服务器执行 `--set-password` → 2. 保持 `auth_enabled`（默认开）→ 3. 未登录访问写接口返回 `401`；读状态走访客页

若已开启鉴权但忘记密码：在服务器执行 `--reset-auth --set-password '新密码'`。

### Web 交互

- `login.html`：用户名固定 `admin`（只读），密码输入；旁路入口「访客模式」→ 状态页
- `status.html`（或同站路由）：访客状态页 + **动态在线时间**（由 `started_at` 驱动）
- 管理页 `index.html`：未带有效 Session 且 `auth_enabled` 时，跳转登录或访客页（由 `guest_enabled` 决定）
- `app.js` 对管理 API 的 `401` 统一处理；顶栏显示「访客 / admin · 退出」

### 中间件行为（实现要点）

已有 `authMiddleware` 扩展为：

1. `auth_enabled == false` → 直接放行（等同全员 admin）  
2. 路径在白名单（`/api/login`、`/api/health`、`/api/status`、登录/访客静态页、以及未保护时的 `/sub/*`）→ 放行  
3. 写操作与敏感读（订阅详情、预览、备份等）→ 必须有效 admin Session  
4. 从 Cookie 或 `Authorization` 取 Token → 查 `sessions` 且未过期 → 放行  
5. 否则 `401 {"error":"unauthorized"}`（前端可引导访客页或登录）

### 明确不做（本期）

- OAuth / SSO / 多用户 RBAC（访客不是独立账号，只是未登录只读）  
- HTTPS 自动证书（可由反向代理处理）  
- 验证码、二次验证  

以上能力已在 v0.4 落地。
