# Clash → Sing-box 配置转换工具 — 实现规划

> 本地/内网使用的 Go 后端服务：拉取 Clash 订阅 → 解码 → 转换为 Sing-box 配置，并通过 HTTP 供 Sing-box 直接订阅导入；附带简易 Web 管理页。鉴权暂不实现。

---

## 1. 目标与范围

### 1.1 要做的事

| 能力 | 说明 |
|------|------|
| 订阅管理 | 用户填写 Clash 订阅地址，持久化存储 |
| 远程拉取 | 按地址拉取配置，支持自定义 User-Agent（默认伪装常见客户端） |
| 解码 | **主路径：Base64 节点列表**；兼容纯文本 URI 列表；YAML Clash 作为次要兼容 |
| 协议解析 | 解析订阅 URI 节点（至少常见协议：ss / vmess / vless / trojan / hysteria2 等，按优先级迭代） |
| 转换输出 | 生成 **Sing-box 1.14.0+** 完整可导入 JSON（含 TUN / mixed inbound、outbounds、基础 route） |
| 订阅下发 | 提供 HTTP 接口，让 Sing-box 直接 `URL` 拉取转换后的配置 |
| Web 界面 | 查看服务状态、增删改订阅地址、手动触发刷新、预览/下载结果 |
| 存储 | SQLite 保存订阅信息、拉取状态、可选缓存转换结果 |

### 1.2 暂不做

- 公网鉴权、多用户、HTTPS 证书托管
- 完整 Clash 规则集自动迁移（可先提供固定/可编辑的基础 route 模板）
- GUI 桌面客户端
- 热更新进程内 Sing-box 实例（本项目只做「配置转换 + 订阅服务」）

---

## 2. 推荐技术栈

| 层 | 选型 | 备注 |
|----|------|------|
| 语言 | Go 1.22+ | 与目录约定一致 |
| HTTP | `net/http` + `chi` / `gin`（择一） | 路由清晰即可 |
| 数据库 | SQLite（`modernc.org/sqlite` 或 `glebarez/sqlite`） | 免 CGO 优先 |
| ORM/SQL | 直接 `database/sql` 或轻量 `sqlc` | 表少，不必上重 ORM |
| 前端 | 单页静态 HTML + 少量 JS，或 Go `embed` 内嵌 | 保持简单，无独立前端构建也可 |
| 配置 | YAML / `.env` / 启动参数 | 监听地址（默认 **1089**，备选 8889）、默认 UA、数据目录等 |
| Clash 解析 | 自研 URI 解析为主；YAML 用 `gopkg.in/yaml.v3` 作兼容 | 主路径为 Base64 解码后的 `ss://` / `vmess://` 等行列表 |
| Sing-box 输出 | 手写 JSON 结构体序列化 | **对齐 Sing-box 1.14.0+** schema |

---

## 3. 系统架构（逻辑）

```
┌─────────────┐     填写订阅 URL / UA      ┌──────────────────┐
│  Web 管理页  │ ─────────────────────────► │   Go HTTP API    │
└─────────────┘                            └────────┬─────────┘
                                                    │
                         ┌──────────────────────────┼──────────────────────────┐
                         ▼                          ▼                          ▼
                  ┌─────────────┐           ┌─────────────┐            ┌─────────────┐
                  │   SQLite    │           │  Fetch 模块  │            │ Convert 模块│
                  │ 订阅元数据  │◄──────────│ UA / 超时   │───────────►│ Clash→Sbox  │
                  └─────────────┘           └─────────────┘            └──────┬──────┘
                                                                              │
                                                                              ▼
                                                                   ┌──────────────────┐
                                                                   │ GET /sub/{uuid}  │
                                                                   │ Sing-box 订阅 URL│
                                                                   └──────────────────┘
```

---

## 4. 核心业务流程

### 4.1 新增 / 更新订阅

1. 用户在 Web 或 API 提交：`name`、`url`、可选 `user_agent`、可选刷新间隔。
2. 写入 SQLite。
3. （可选）立即触发一次拉取与转换，记录成功/失败与时间戳。

### 4.2 拉取与解码

1. HTTP GET 目标订阅 URL。
2. 请求头设置 `User-Agent`（可配置；常见默认如 Clash / ClashMeta / curl 等）。
3. 读取响应 body（主路径）：
   - **优先按 Base64 解码**得到明文节点列表；
   - 若本身已是明文 URI 列表，直接使用；
   - 若解码后仍像 Base64，可再解码一次（防死循环，最多 2 次）；
   - 次要兼容：若内容为 Clash YAML（含 `proxies:`），走 YAML 解析分支。
4. 主路径内容形态：**每行一个** `ss://` / `vmess://` / `vless://` / `trojan://` 等 URI。
5. 解析为内部统一的 `ProxyNode` 结构。

### 4.3 转换为 Sing-box（1.14.0+）

1. 将每个 `ProxyNode` 映射为 Sing-box `outbound`（字段按 1.14.0+）。
2. 组装**完整可导入**配置骨架（默认带 inbound 模板）：
   - `log` / `dns`
   - `inbounds`（默认包含）：
     - **mixed**：本地混合入站（HTTP + SOCKS）
     - **tun**：TUN 入站（系统代理 / 透明接管用）
   - `outbounds`：节点列表 + `selector` / `urltest` 分组 + `direct` / `block`
   - `route`：与 TUN/mixed 配套的基础规则（最小可用，可后续扩展）
3. 输出 JSON（`Content-Type: application/json`）。

### 4.4 Sing-box 直接订阅

- 暴露稳定 URL，例如：`GET /api/subscribe/{id}` 或 `/sub/{token}`。
- Sing-box 客户端将该 URL 配为远程配置 / 订阅源即可周期性拉取。
- 拉取时若缓存超过 24 小时（未配置间隔的默认兜底）则同步刷新上游 Clash 订阅；否则返回缓存以降低对订阅站压力。
- 服务启动、打开管理页、外部订阅链接被访问时，后台检查所有订阅，按各自刷新间隔判断（未配置则按 24 小时兜底），过期的后台刷新（每分钟最多检查一次，同一订阅并发刷新去重）。

---

## 5. 数据模型（SQLite 草案）

### 5.1 `subscriptions`

| 字段 | 类型 | 说明 |
|------|------|------|
| id | INTEGER PK | 自增 |
| name | TEXT | 显示名称 |
| url | TEXT | Clash 订阅地址 |
| user_agent | TEXT | 可空，空则用全局默认 |
| enabled | INTEGER | 是否启用 |
| refresh_interval_sec | INTEGER | 自动刷新间隔，0 表示按 24 小时兜底刷新 |
| last_fetch_at | DATETIME | 上次拉取时间 |
| last_success_at | DATETIME | 上次成功时间 |
| last_error | TEXT | 最近错误信息 |
| created_at / updated_at | DATETIME | 审计字段 |

### 5.2 `subscription_cache`（可选但建议）

| 字段 | 类型 | 说明 |
|------|------|------|
| subscription_id | INTEGER PK/FK | 关联订阅 |
| raw_body | BLOB/TEXT | 原始拉取内容 |
| decoded_body | TEXT | 解码后内容 |
| singbox_json | TEXT | 转换结果缓存 |
| node_count | INTEGER | 节点数 |
| fetched_at | DATETIME | 缓存时间 |

### 5.3 `settings`（键值）

存放全局默认 UA、默认 Sing-box 模板片段、监听相关元信息等。

---

## 6. API 设计（草案）

> 前缀统一 `/api`；鉴权预留 Header / Token，当前全部放行。

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/health` | 健康检查：uptime、版本、DB 状态 |
| GET | `/api/status` | 服务状态摘要（订阅数、最近刷新等） |
| GET | `/api/subscriptions` | 列表 |
| POST | `/api/subscriptions` | 新建 |
| GET | `/api/subscriptions/{id}` | 详情 |
| PUT | `/api/subscriptions/{id}` | 更新 |
| DELETE | `/api/subscriptions/{id}` | 删除 |
| POST | `/api/subscriptions/{id}/refresh` | 手动拉取并转换 |
| GET | `/api/subscriptions/{id}/preview` | 预览转换结果（管理用） |
| GET | `/sub/{uuid}` | **Sing-box 订阅入口**（对外给客户端用，独立 UUID） |
| GET | `/api/backup` | 导出设置 + 订阅备份 |
| POST | `/api/backup` | 导入备份（可选 replace） |
| GET | `/api/settings` | 读取全局设置 |
| PUT | `/api/settings` | 更新全局设置（默认 UA、模板等） |

错误响应统一 JSON：`{ "error": "..." }`。

---

## 7. Web 界面（最小可用）

单页即可，建议板块：

1. **服务状态**：进程是否正常、监听地址、订阅总数、上次全局刷新时间。
2. **订阅列表**：名称、URL（可脱敏显示）、节点数、上次成功/失败、启用开关。
3. **表单**：新增/编辑订阅（名称、URL、User-Agent、刷新策略）。
4. **操作**：刷新、复制 Sing-box 订阅链接、预览 JSON、删除。
5. **全局设置**：默认 User-Agent、数据目录提示（只读也可）。

实现方式建议：后端 `embed` `web/` 静态文件，根路径 `/` 提供 UI。

---

## 8. 模块划分（Go 包建议）

```
clash2sbox/
├── cmd/server/main.go          # 入口：读配置、启 DB、启 HTTP
├── internal/
│   ├── config/                 # 应用配置
│   ├── store/                  # SQLite CRUD
│   ├── fetch/                  # HTTP 拉取 + UA + 超时
│   ├── decode/                 # Base64 / 内容探测
│   ├── clash/                  # Clash YAML / URI 解析 → ProxyNode
│   ├── convert/                # ProxyNode → Sing-box JSON
│   ├── service/                # 编排：刷新、缓存策略
│   └── httpapi/                # 路由、handler、静态页
├── web/                        # 前端静态资源
├── data/                       # 运行时 sqlite（gitignore）
├── go.mod
├── README.md
└── IMPLEMENTATION.md           # 本文件
```

---

## 9. 实现任务拆分（按优先级）

### P0 — 能跑通主路径

- [x] 初始化 Go module、目录骨架、基础配置（监听 **`:1089`**，可用参数改为 `8889`；数据路径、默认 UA）
- [x] SQLite 建表与订阅 CRUD
- [x] Fetch：带自定义 UA 拉取订阅
- [x] Decode：**Base64 节点列表**为主路径
- [x] 解析 URI 节点（优先：`ss` + `vmess`，另含 vless / trojan / hysteria2）
- [x] 转换为 Sing-box **1.14.0+** 完整 JSON：`outbounds` + `selector` + **mixed / TUN inbounds** + 基础 `dns` / `route`
- [x] `GET /sub/{uuid}` 可被 Sing-box 拉取
- [x] 极简 Web：新增订阅 + 显示状态 + 复制订阅链接

### P1 — 可用性

- [x] 支持更多协议：vless / trojan / hysteria2 / tuic / anytls 等
- [x] Clash YAML `proxies` 兼容解析（当前真实订阅主路径）
- [x] TUN / mixed 端口与开关可在全局设置中调整
- [x] 手动刷新、错误信息回写 DB
- [x] 转换结果缓存与按间隔自动刷新（后台 goroutine）
- [x] 全局 Sing-box 模板细化（dns / route / inbound 可配置）
- [x] 健康检查与状态页信息完善

### P2 — 体验与扩展

- [x] 预览节点列表（名称、类型、服务器）
- [x] 导入/导出本工具配置备份
- [x] 日志级别、请求耗时记录
- [x] 预留鉴权中间件接口（空实现）
- [ ] Docker 一键运行（可选，暂不做）
- [x] 单元测试：decode、clash 解析、convert 快照测试

---

## 10. 关键设计决策

### 10.1 已确认

| 项 | 结论 |
|----|------|
| 订阅格式 | **Base64 节点列表**为主；YAML 仅作次要兼容 |
| Sing-box 版本 | **1.14.0+**，outbound / inbound 字段按此版本 schema |
| 输出形态 | **完整可导入配置**，默认包含 **TUN + mixed** inbound |
| HTTP 监听端口 | 默认 **1089**；备选 **8889**（启动参数 / 配置可改） |

### 10.2 实现时仍可微调

1. **User-Agent 默认值**：提供可切换预设（Clash / ClashMeta / v2rayN / 自定义）。
2. **失败策略**：上游拉取失败时，有缓存则返回旧缓存并加响应头提示，无缓存则错误。
3. **节点命名**：默认保留订阅原名；可选去 emoji / 加前缀。
4. **mixed / TUN 具体参数**：本地 listen 地址、TUN stack、auto_route 等用合理默认值，并在 settings 中可改。

---

## 11. 验收标准（MVP）

1. 服务默认监听 `1089`（或配置为 `8889`）启动后，打开 Web 页可添加订阅 URL。
2. 指定特殊 User-Agent 后能成功拉取原本浏览器拉不到的订阅。
3. **Base64 节点列表**能正确解码并解析出节点。
4. 浏览器访问 `/sub/{id}` 得到合法 **Sing-box 1.14.0+** JSON，且含 **mixed + TUN** inbound。
5. Sing-box（≥1.14.0）填入该 URL 后可导入并连接（至少验证一种协议）。
6. 重启服务后订阅记录仍在（SQLite 持久化）。
7. 拉取失败时 Web 上能看到错误原因。

---

## 12. 后续落地顺序建议

1. 写本规划并确认开放问题 → **已完成**
2. 搭骨架 + SQLite + health API（监听 1089）
3. 实现 fetch / Base64 decode / URI 解析 / convert（含 TUN+mixed）
4. 接通 `/sub/{id}` 与 Web 表单
5. 按实际订阅样本补协议与字段
6. 补缓存、自动刷新、模板可配置与测试

---

## 13. 已确认结论（原开放问题）

1. **订阅格式**：常用为 **Base64 节点列表**（主实现路径）。
2. **Sing-box 目标版本**：**1.14.0+**。
3. **Inbound 模板**：需要默认带上 **TUN** 与 **mixed**。
4. **服务监听端口**：默认使用 **1089**，备选 **8889**。

以上已确认，可按第 9 节 P0 开始写代码。
