# cftun-web (CF-Panel)

基于 **Vue 3 + Go** 构建的自托管 **Cloudflare Tunnel & DNS** 可视化 Web 管理面板。  
支持单文件部署与多架构 Docker 部署，内置本机 `cloudflared` 进程托管、健康检查与**断网恢复自动重连**自愈机制。

---

## 核心特性

- **Cloudflare Tunnel 云端管理**
  - 查看、新建、删除云端 Tunnel（默认云端托管路由 `config_src: cloudflare`），实时查看边缘活跃连接。
  - 可视化编辑 **Public Hostname（Ingress 路由规则）**，保存时支持**一键自动同步创建/更新对应 Cloudflare DNS CNAME 记录**（自动开启代理）。
  - 一键生成 Windows / Linux / Docker 运行命令，或**一键托管到本机运行**。
- **Cloudflare DNS 记录管理**
  - 自动拉取账户下所有域名（Zones），支持按记录类型（A / AAAA / CNAME / TXT / MX / NS / SRV / CAA）和关键词快速检索。
  - 完整增删改查，支持列表页一键切换 **橙云代理（Proxied）**。
- **本机 `cloudflared` 进程托管与断网自愈**
  - 支持从云端 Tunnel 下拉直接托管或一键新建并托管（自动通过 API 拉取 Tunnel Token，无需手动复制），也支持手动粘贴外部 Token。
  - **多架构自动下载 `cloudflared`**：自动识别当前机器的 `OS / Arch`（Windows `amd64/386`、Linux `amd64/arm64/arm/386`、macOS `amd64/arm64` 自动解压 `.tgz`），网页一键下载到 `data/bin/`，并支持可选 GitHub 加速镜像前缀。
  - **三层健康检查与断网恢复自动重连**：
    1. 多目标并发探测外网连通性（默认 `1.1.1.1:443`、`api.cloudflare.com:443`、`223.5.5.5:443`），断网期间暂停无效重启并进入待恢复状态；
    2. **检测到网络从断开恢复后**，立即重新拉起已退出的隧道，并在可配置等待窗口内检测正在运行的隧道 `/ready` 状态，若连接僵死自动强制重启重建干净隧道；
    3. 在线状态下定时探测 `cloudflared` 本地 `--metrics` 端口的 `/ready` 与 `cloudflared_tunnel_ha_connections`，连续异常达到阈值自动自愈重启。
  - **实时运行日志终端**：基于 SSE 推送，支持关键词过滤、自动滚底与 Token 自动脱敏。
- **面板登录验证与安全保护**
  - 首次启动自动引导设置管理员账号密码（也支持通过环境变量 `CF_PANEL_USER` / `CF_PANEL_PASS` 预设，忘记密码可运行 `cf-panel -reset-password` 重置）。
  - 密码采用加盐 PBKDF2-HMAC-SHA256 哈希存储，全站 API 与 SSE 日志流基于 `HttpOnly` 签名 Cookie 保护，登录接口内置按 IP 防爆破限流。
- **SQLite 加密持久化与多账号智能识别**
  - 使用纯 Go 零 CGO 的 SQLite 数据库（`data/cftun.db`）持久化存储账号、隧道配置及历史断网自愈事件。
  - 所有 **Cloudflare API Token、Tunnel Token 与会话密钥** 均采用 **AES-256-GCM 认证加密**落库；支持通过环境变量 `CF_PANEL_SECRET_KEY` 自定义加密主密钥，旧版明文 `data/config.json` 会在首次启动时自动事务迁移并安全覆写删除。
  - 验证或保存 Token 时自动调用 `/accounts` 并支持从 `/zones` 兜底提取 Account ID，同时兼容 User API Token 与 Account API Token。

---

## 快速部署

### 方式一：Docker / Docker Compose 部署（推荐服务器、NAS、软路由）

镜像由 GitHub Actions 自动构建并发布至 GHCR，已内置对应 CPU 架构的官方 `cloudflared`，支持 `linux/amd64` 与 `linux/arm64`，**无需下载源码即可直接拉取运行**：

```bash
# 1. 下载 docker-compose.yml（或直接复制仓库中的 docker-compose.yml）
curl -fsSLO https://raw.githubusercontent.com/cody75523/cftun-web/main/docker-compose.yml

# 2. 一键拉取镜像并后台启动（数据持久化在 ./data）
docker compose up -d
```

启动后浏览器访问：`http://<服务器IP>:18787`（首次打开引导设置管理员密码）。

**环境变量全自动配置（无需手动打开网页填写）：**

| 环境变量 | 说明 |
| :--- | :--- |
| `CF_PANEL_SECRET_KEY` | 推荐，自定义 AES-256-GCM 加密主密钥（保护 SQLite 里的 API/Tunnel Token；留空则自动生成 `data/.secret.key`） |
| `CF_PANEL_USER` / `CF_PANEL_PASS` | 首次启动自动初始化面板管理员账号密码 |
| `CF_API_TOKEN` | 自动注入 Cloudflare API Token（修改后重启容器自动更新） |
| `CF_ACCOUNT_ID` | 可选，Cloudflare Account ID（留空时启动会自动从 API 拉取） |
| `CF_PROFILE_NAME` | 可选，环境变量账号的备注名（默认 `默认账号 (ENV)`） |
| `CF_TUNNEL_TOKEN` | 可选，直接注册并随容器自启一条本机 `cloudflared` 隧道（含健康自愈） |
| `CF_TUNNEL_NAME` / `CF_TUNNEL_PROTOCOL` | 可选，上述自启隧道的名称与协议（默认 `http2`） |

**穿透宿主机服务及其他 Docker 容器（重要）：**
1. **Linux / ARM / NAS（默认推荐 `network_mode: host`）**：`docker-compose.yml` 默认已开启 `network_mode: host`，Tunnel 域名映射的 Service **直接填 `http://127.0.0.1:<宿主机端口>`** 即可，无论是本机直接运行的服务，还是其他通过 `-p` 映射了宿主机端口的 Docker 容器都能直接打通，不受 Docker 网段防火墙拦截。
2. **穿透未映射端口的内部 Docker 容器**：如果目标容器只开在容器内部网络（未映射端口到宿主机），让 `cftun-web` 与目标容器加入同一个 Docker `networks:`，并在 Service 中填 `http://<目标容器名>:<容器内部端口>`。
3. **Windows / macOS Docker Desktop**：不支持完整 Linux `network_mode: host`，请按 `docker-compose.yml` 注释改用 `ports` + `extra_hosts`，并在 Service 中填 `http://host.docker.internal:<宿主机端口>`。

**本地自行构建多架构镜像（可选）：**
```bash
git clone https://github.com/cody75523/cftun-web.git
cd cftun-web
docker buildx build --platform linux/amd64,linux/arm64 -t cftun-web:latest .
```

---

### 方式二：源码编译单文件运行（Windows / Linux / macOS）

环境要求：Go 1.22+（推荐 1.26）、Node.js 20+、pnpm。

```powershell
# 1. 安装前端依赖
pnpm --dir web install

# 2. 一键构建前端并嵌入编译为当前平台单文件 (Windows 下生成 cf-panel.exe)
.\build.ps1

# 3. 启动（默认监听 127.0.0.1:18787，若端口被占用或被 Windows 保留会自动顺延可用端口）
.\cf-panel.exe
```

**自定义监听地址与数据目录（支持命令行参数或环境变量）：**
```powershell
.\cf-panel.exe -addr 0.0.0.0:18787 -data ./data
# 或通过环境变量：CF_PANEL_ADDR=0.0.0.0:18787  CF_PANEL_DATA=./data
```

**一键跨平台交叉编译（纯 Go 零 CGO）：**
```powershell
# 编译指定目标（支持 windows-amd64 / linux-amd64 / linux-arm64 / darwin-amd64 / darwin-arm64 / all）
.\build.ps1 -Target linux-arm64
.\build.ps1 -Target all
```

---

## Cloudflare API Token 权限说明

前往 Cloudflare 控制台 → **My Profile → API Tokens → Create Custom Token**，建议授予以下最小权限：

| 作用域 | 权限项 | 级别 | 用途 |
| :--- | :--- | :--- | :--- |
| Account | `Cloudflare Tunnel` | Edit | 创建/删除 Tunnel、管理 Ingress 路由、获取 Tunnel Token |
| Account | `Account Settings` | Read | 自动获取 Account ID（若未授权也会尝试从 Zone 中自动提取） |
| Zone | `Zone` | Read | 读取域名列表 |
| Zone | `DNS` | Edit | 管理 DNS 解析记录与自动同步 Tunnel CNAME |

---

## 本地开发模式

```powershell
# 终端 1：启动 Go 后端
go run . -addr 127.0.0.1:18787

# 终端 2：启动 Vue 3 热重载开发服务器（已代理 /api -> 127.0.0.1:18787）
pnpm --dir web dev
```

运行测试：
```powershell
go test -v ./...
pnpm --dir web typecheck
```

---

## 目录结构

```text
.
├── main.go                 # 入口、端口自动回退与优雅退出
├── web_embed.go            # Go embed 嵌入 Vue 静态资源与 SPA 路由回退
├── internal/
│   ├── store/              # 纯 Go SQLite 持久化 (data/cftun.db) 与 AES-256-GCM 敏感字段加密
│   ├── cloudflare/         # Cloudflare REST API v4 客户端 (Tunnel / Ingress / DNS / Account 自动发现)
│   ├── runner/             # cloudflared 进程托管、多架构自动下载、网络断网检测与健康自愈引擎
│   └── server/             # REST API 与 SSE 实时推送服务
├── web/                    # Vue 3 + Vite + TypeScript + Tailwind CSS v4 前端
├── Dockerfile              # 多阶段多架构 Docker 镜像（内置官方 cloudflared）
├── docker-compose.yml      # Docker Compose 一键部署配置
└── build.ps1               # Windows / Linux / macOS 跨架构单文件构建脚本
```

## License

MIT
