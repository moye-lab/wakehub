# WakeHub (v0.4.0)

自托管网络唤醒管理平台：Server + 多 Agent 架构，集中管理多网段设备的 Wake-on-LAN
唤醒、在线状态检测、定时唤醒与受控远程关机/睡眠。

开源协议：MIT（见 `LICENSE`）。GitHub：https://github.com/moye-lab/wakehub ｜ Docker Hub：`moyelab/wakehub`（随 `v*` tag 自动构建发布，amd64 + arm64；v0.4.0 已发布，见“快速启动”）。

## 架构

```
浏览器 / PWA (Vue 3)
        │  HTTP（局域网内）+ HttpOnly Cookie 会话
        ▼
WakeHub Server (Go, :8080)
  ├─ REST API /api/v1/*        设备、分组、定时任务、审计日志
  ├─ WebSocket /api/v1/ws/agent  Agent 注册、心跳与任务下发
  ├─ Scheduler (robfig/cron)   持久化定时唤醒任务
  └─ SQLite (WAL)              设备、Agent、任务、审计日志
        │  WebSocket
        ▼
WakeHub Agent × N (Go, 各局域网一台)
  ├─ WOL 魔术包 (UDP 广播)
  ├─ 状态检测 (ping / TCP / ARP 缓存)
  ├─ 局域网扫描（TCP 轻触 + ARP 缓存，见“已知限制”）
  └─ 受控关机/睡眠 (HTTP Sleep-on-LAN 端点)
```

关键约束：**WOL 魔术包是二层广播，只在同一广播域内生效，跨网段、跨
VLAN、跨公网都到不了目标网卡。** 因此每个需要唤醒设备的局域网都要部署
一个 Agent；Server 只负责集中管理与下发指令，真正的发包动作由目标设备
所在网段的 Agent 执行。v0.2.0 已退役内置 `local` 节点（Server 不再进程内
直发），单机单网段场景也须跑一个 local agent 容器——标准安装（模式 1）
已包含。

被唤醒设备还需满足：主板 BIOS/UEFI 开启 Wake-on-LAN、网卡驱动开启
“允许此设备唤醒计算机”、关机后网口灯仍亮（待机供电正常）。

**安全模型（先读）：** Server 与浏览器、Agent 之间均为**纯 HTTP 明文**
（无内置 TLS），请只在可信局域网内使用；公网访问请走反向代理或
Cloudflare Tunnel 做 TLS 终止。登录会话是 HttpOnly Cookie（24 小时，
改密后旧会话全部失效）；每个 Agent 有独立 token + 管理员审批才能接
入；睡眠端点无签名认证，仅限可信局域网使用。详见 `docs/security.md`。

## 功能

- 设备管理：按分组管理设备（名称 / MAC / IP / 广播地址 / WOL 端口 /
  检测方式 / 睡眠端点），统一校验、分页列表、MAC 冲突 409（网络内唯一，
  同一 MAC 可在不同网络各建一台）
- 一键唤醒 / 批量唤醒：102 字节标准 WOL 魔术包，重发次数可配；
  严格区分“魔术包已发送（sent）”与“设备已启动（booted）”，后者须回检
- 状态检测：ping / TCP 端口 / ARP 缓存三种方式；检测异常不判离线，
  Agent 容器内 ping 需 `CAP_NET_RAW`（compose 已默认授予 agent）
- 局域网扫描：异步任务（创建 → 轮询进度 → 取消 → 勾选导入），按 Agent
  白名单校验网段，跳过 `.0`/`.255`，结果去重、已存在设备可识别，
  厂商 OUI 识别（27 条常见前缀，未命中显示 `Unknown Vendor`）
- 定时任务：Cron 表达式 + IANA 时区，持久化到 SQLite，重启后自动恢复；
  开放 `wake`（唤醒）与 `sleep`（关机）动作；每次执行有独立 Run ID 与每设备结果，空目标记
  `skipped` 而非假成功；sleep 按设备配置的关机适配器执行，未配置适配器的设备记 `skipped`；支持暂停/恢复、单次任务
- Agent 节点：WebSocket 长连接 + 心跳，断线指数退避重连；每 Agent 独立
  token（`wha_`），新 Agent 须管理员审批（自助注册）或预签发后接入；
  吊销一个 Agent 的 token 不影响其他 Agent
- 受控远程关机/睡眠：仅允许 shutdown / sleep / hibernate 三种白名单
  操作，两种适配器：HTTP Sleep-on-LAN 端点（设备上预先部署）或 SSH
  直连（Linux / Windows，密码加密存储、主机密钥 TOFU）。Linux 目标还
  可勾选 **sudo 提权**（v0.2.12）：飞牛这类“禁 root 登录、普通用户无权
  关机”的 NAS，勾上就能关机，目标机不用写任何规则（详见
  `docs/ssh-sleep.md`）。关机命令前台执行、失败会显示真实原因
  （v0.2.12 起不再 nohup 后台）；目标须为私有 IP 或回环地址，禁公网
  与元数据地址、禁重定向，且须落在执行 Agent 的管理网段内（v0.2.9 问题 7）
  - **Windows 目标须先开启 OpenSSH Server**（电脑上一次操作，管理员 PowerShell）：
    ```powershell
    Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0; Start-Service sshd; Set-Service -Name sshd -StartupType 'Automatic'
    ```
    安装时自动放行防火墙，服务开机自启。SSH 用 Windows 登录账户的密码（不是 PIN）。未开启时关机拨号失败回 502。
- SSH 终端（v0.4.0）：已配置 SSH 的设备可在网页里开交互式终端
  （xterm.js + WebSocket），手机浏览器可用（按键栏补 Ctrl+C / Tab /
  方向键等）。服务端直连目标设备，复用关机 SSH 客户端（密码解密、
  TOFU、内网限制）；只记会话起止审计，不记击键与终端输出
- 安全：bcrypt 管理员密码、HttpOnly Cookie 会话（可撤销）、登录限流
  （同一 IP + 同一账号 5 分钟失败 8 次后拒绝）、通用 API 限流
  （每会话 600 次/分钟）、占位密钥拒绝启动、全部写操作写审计日志
  （筛选 + 分页，保留 90 天）

## 快速启动（单容器，便捷部署）

直接拉取已发布镜像并运行（数据存在 `./data` 卷里；如需从源码本地构建，
先 `git clone https://github.com/moye-lab/wakehub.git && cd wakehub`，
再 `docker build --build-arg GOPROXY=https://goproxy.cn,direct -t wakehub:0.4.0 .`）：

```bash
docker pull moyelab/wakehub:0.4.0
docker run -d \
  --name=wakehub \
  --restart unless-stopped \
  --network host \
  --cap-add NET_RAW \
  -e WAKEHUB_ADMIN_PASSWORD=你的密码 \
  -v ./data:/app/data \
  moyelab/wakehub:0.4.0
```

容器启动后打开 `http://本机IP:8080`，用上面设的密码登录（首次登录后请在网页右上角改密）。

- `--network host` 是必需的：WOL 魔术包是二层广播，必须与目标设备
  在同一广播域；桥接网络里广播发不到局域网。host 网络下 Server 直接
  监听宿主机 8080 端口（端口被占时用 `-e WAKEHUB_LISTEN_ADDR=:18081` 改，
  `-p` 映射在 host 网络下不起作用）。
- `--cap-add NET_RAW` 是给 Agent 的 ping 用的（没有它状态检测里的
  ping 方式会失败，TCP 检测不受影响）。
- `-v ./data:/app/data` 是唯一的数据卷：数据库、审计、SSH 密文、
  Agent token、自动生成的密钥都在里面。删卷即删库，升级前先备份
  （`scripts/backup.sh`，或直接拷走整个 data 目录）。宿主机目录属主
  不对时（如 root 账号下新建的 data 目录），entrypoint 会自动改成
  wakehub，不用手动 chown（v0.3.1）。
- 只需要填管理员密码（至少 8 位）。另外两个密钥（SECRET_KEY、入网
  令牌）不填时首次启动自动生成并存进数据卷，重启后复用，不用你管；
  想自己指定也可以加 `-e WAKEHUB_SECRET_KEY=…` /
  `-e WAKEHUB_AGENT_ENROLL_TOKEN=…`。
- 没填管理员密码时也会自动生成一个 16 位随机密码并打印在启动日志里
  （`docker logs wakehub` 可见），但建议还是自己设一个记得住的。
- 注意：SECRET_KEY 一经生成即持久化到数据卷；重跑 `docker run` 时换了
  `-e WAKEHUB_SECRET_KEY` 会覆盖已存密钥，已存的 SSH 密码将无法解密
  （须逐台重填），入网令牌换值会使已部署 Agent 掉线重入网。不要随手换值。
- 本地 Agent 自动入网：容器内 Server 与 Agent 一起跑，Agent 持入网
  令牌从回环地址连接即自动获批，不用你在界面上点审批。家里只有一台
  局域网时这一个容器就够了；多网段才需要额外再跑 Agent（见下）。

**隔离说明：** 单容器是便捷部署，不是隔离部署——Server 与 Agent 以
同一用户（wakehub，uid 10001）跑在同一个容器里，共享同一个数据目录
`/app/data`（数据库、审计、SSH 密文、密钥与 Agent token 都在里面）。
在意隔离时请用下面的 Compose 部署：Server 与 Agent 是两个容器、两个
数据卷（`wakehub_data` 只归 Server，`wakehub_agent_data` 只存 Agent
token），Agent 触不到数据库文件。详见 `docs/deployment.md`。

忘记密码时：`docker exec -it wakehub /app/wakehub-server reset-password`
（交互式重置，不删库）。

## 一键安装（Docker Compose，需要隔离时推荐）

```bash
git clone https://github.com/moye-lab/wakehub.git
cd wakehub
bash install.sh
```

安装器会先问部署模式，再逐项确认端口、管理员密码等配置（已有
`.env` 的值按回车保留），写配置前会打印打码确认页，装完后轮询健康接口
与登录接口确认服务就绪；模式 1 还会自动审批本机 local agent。
重复运行 install.sh 是安全的（配置保留、服务重建）。

三种部署模式（v0.3.3 起 compose 用 profiles 区分，install.sh 会自动
带上对应的 `--profile`；不加 profile 时两个服务都不启动）：

| 模式 | 内容 | 需要什么 | install.sh 选 | 手动命令 |
| --- | --- | --- | --- | --- |
| 1 | server + local agent | 本机一个网段；端口、管理员密码、网段（自动检测） | `1`（默认） | `docker compose --profile server --profile agent up -d --build` |
| 2 | 仅 server | 多网段场景的中心端；端口、管理员密码（Agent 另行部署，不写 Agent 变量） | `2` | `docker compose --profile server up -d --build` |
| 3 | 仅 agent | 远端 server 的 WebSocket 地址（`wss://` 优先）与入网 token、负责网段 | `3` | `docker compose --profile agent up -d --build` |

模式 1 是单网段家用的默认选择；模式 2 适合“中心 server + 各网段
Agent”的多网段部署；模式 3 适合只在某台机器上跑 Agent、连到另一台
server 的场景。模式 3 不再自动拉起 server（v0.3.3 起 Agent 不再
`depends_on` server，断线重连，启动顺序不是硬性要求）。

要求：已安装 Docker 与 Docker Compose v2；8080 端口空闲（可在安装时
改）。安装器不会自动安装 Docker，缺失时会给出手动安装指引并退出。
请以 docker 组成员身份直接跑，不要 `sudo`（sudo 运行时生成的 `.env`
属主会被改回原用户，但仍建议直接跑）。

管理员密码：安装时自设（至少 8 位）或留空由安装器随机生成（只显示
一次，请立即记下）；**首次登录后请在网页右上角改密**。忘记密码时：
`docker compose --profile server --profile agent exec wakehub-server /app/wakehub-server reset-password`
（交互式重置，不删库）。

## Docker Hub 预构建镜像

镜像随 GitHub `v*` tag 自动构建发布到 Docker Hub（`moyelab/wakehub`，
amd64 + arm64 双架构），无需本地构建。v0.4.0 已发布，拉取：

```bash
docker pull moyelab/wakehub:0.4.0
```

单容器模式直接用 `moyelab/wakehub:0.4.0` 即可（见“快速启动”；如从源码
本地构建，镜像名为 `wakehub:0.4.0`）。compose 模式用预构建镜像时，把
`docker-compose.yml` 里两处 `image: wakehub:0.4.0` 改成
`image: moyelab/wakehub:0.4.0`，再按模式启动（模式 1：
`docker compose --profile server --profile agent up -d`）即可
（compose 会自动拉取，不用加 `--build`）。

## 手动启动（Docker Compose）

```bash
cd wakehub
cp .env.example .env
# 编辑 .env：把 WAKEHUB_ADMIN_PASSWORD / WAKEHUB_SECRET_KEY /
# WAKEHUB_AGENT_ENROLL_TOKEN 改成随机值（占位值会使服务端拒绝启动）
# 按模式启动（v0.3.3 起 compose 用 profiles 区分，不加 profile 时
# 两个服务都不启动；模式 2/3 见“一键安装”里的模式表）：
docker compose --profile server --profile agent up -d --build
docker compose --profile server --profile agent logs -f wakehub-server
```

打开 http://服务器IP:8080 ，用安装时设置的账号密码登录。
不要直接 `make docker-up` 做首次安装：它要求 `.env` 已存在（没有就
直接拒绝），请先跑 install.sh 生成配置。

## 本地开发（无 Docker）

```bash
cd wakehub
go mod tidy
go test ./...          # 后端测试（含 -race 建议另跑）
go vet ./...
cd web && npm ci && npm run build && npm run typecheck && npm test
make build-go          # 编译 bin/wakehub-server 与 bin/wakehub-agent
```

直接跑 server 须先给三个密钥类变量设随机值，否则启动拒绝校验会拦住：

```bash
export WAKEHUB_ADMIN_PASSWORD="$(openssl rand -hex 12)"
export WAKEHUB_SECRET_KEY="$(openssl rand -hex 32)"
export WAKEHUB_AGENT_ENROLL_TOKEN="$(openssl rand -hex 16)"
make run-server        # go run ./cmd/server（监听 :8080）
make run-agent         # go run ./cmd/agent（另开终端；Agent 侧另需配 token）
```

## 环境变量

### Server

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `WAKEHUB_LISTEN_ADDR` | `:8080` | Server 监听地址 |
| `WAKEHUB_BIND_ADDRESS` | `0.0.0.0` | 宿主机侧绑定地址（compose 端口映射；仅本机访问时才改 `127.0.0.1`，从另一台机器访问时改回环会断连，v0.2.9 问题 18） |
| `WAKEHUB_SERVER_TASK_TIMEOUT` | `15s` | 服务端等 Agent 任务结果的上限（Go 时长；应比 Agent 执行上限长，v0.2.9 问题 6） |
| `WAKEHUB_STATUS_CHECK_INTERVAL` | `300` | 周期自动检测间隔（秒；0 禁用，1–29 钳制为 30，V-N2） |
| `WAKEHUB_DB_PATH` | `./data/wakehub.db` | SQLite 路径 |
| `WAKEHUB_MIGRATIONS_PATH` | `./migrations/001_init.sql` | 迁移文件所在目录由该路径导出（M5） |
| `WAKEHUB_WEB_DIST` | `./web/dist` | 前端构建产物目录 |
| `WAKEHUB_ADMIN_USER` | `admin` | 初始管理员账号（仅首次建库时生效） |
| `WAKEHUB_ADMIN_PASSWORD` | `wakehub123`（占位，拒绝启动） | 初始管理员密码（仅首次建库时生效） |
| `WAKEHUB_SECRET_KEY` | 示例值（占位，拒绝启动） | 会话签名密钥，生产必须改随机值 |
| `WAKEHUB_AGENT_ENROLL_TOKEN` | 示例值（占位，拒绝启动） | Agent 入网 token |
| `WAKEHUB_AGENT_TOKEN` | — | 服务端 v0.2.0 不再读取（见 Agent 表） |
| `WAKEHUB_WOL_RETRIES` | `3` | 每次唤醒重发魔术包次数 |
| `WAKEHUB_TRUSTED_PROXIES` | 空（不信任） | 逗号分隔 CIDR，仅此时才信任 `X-Forwarded-For` |
| `WAKEHUB_WS_ALLOWED_ORIGINS` | 空 | 逗号分隔的完整 origin 白名单 |
| `WAKEHUB_COOKIE_SECURE` | `0` | 设为 `1` 时强制 Cookie Secure（仅 HTTPS 部署） |

镜像构建参数（Dockerfile `ARG`，`.env` 可覆盖，默认国内源）：
`NPM_REGISTRY`（默认 `https://registry.npmmirror.com`）、
`GOPROXY`（默认 `https://goproxy.cn,direct`）。海外机器或源不可达时
改回官方源（v0.2.9 问题 17）。

### Agent

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `WAKEHUB_SERVER_WS_URL` | `ws://127.0.0.1:8080/api/v1/ws/agent` | Server WebSocket 地址 |
| `WAKEHUB_AGENT_ID` | `agent-home-lan` | 节点唯一 ID（install.sh 会显式配置） |
| `WAKEHUB_AGENT_NAME` | `Home-HostNetwork-Agent` | 节点显示名 |
| `WAKEHUB_AGENT_TOKEN` | 示例值 | Agent 侧 token：首次注册时填入网 token（与服务端 `WAKEHUB_AGENT_ENROLL_TOKEN` 相同的值）；获批后自动改用 token 文件里的 per-agent token；预签发时填 `wha_` token |
| `WAKEHUB_AGENT_TOKEN_FILE` | `./data/agent-token` | 获批后下发的 per-agent token 持久化路径（0600） |
| `WAKEHUB_AGENT_SUBNET` | 无（必填） | 节点负责的网段（须与本机局域网一致；install.sh 自动检测，多网卡时编号选；启动时校验是否在本机网卡上，不符拒绝启动，`WAKEHUB_AGENT_SKIP_SUBNET_CHECK=1` 可跳过，v0.2.9 问题 8/19） |
| `WAKEHUB_AGENT_TASK_TIMEOUT` | `10s` | Agent 执行单个任务的上限（Go 时长；应比服务端等待上限短，v0.2.9 问题 6） |
| `WAKEHUB_AGENT_ALLOW_INSECURE_WS` | `0` | 设为 `1` 才允许明文 `ws://` 连非回环 Server（v0.2.9 问题 3；Server 本身不终止 TLS，`wss://` 须走反代/隧道） |
| `WAKEHUB_AGENT_TLS_SKIP_VERIFY` | `0` | 设为 `1` 时跳过服务端证书验证（仅测试用） |

## API 列表

基础路径 `/api/v1`，除登录、健康检查与 Agent 注册外全部需要登录
（HttpOnly Cookie 会话，不再接受 `Authorization: Bearer`）。全部
51 个端点见 `docs/api.md`；响应统一为 `{code, message, data}` 信封，
列表接口统一为 `{items, total, page, page_size}` 分页信封。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/v1/auth/login` | 管理员登录，下发 HttpOnly Cookie（不返回 token） |
| POST | `/api/v1/auth/logout` | 退出，撤销当前会话 |
| POST | `/api/v1/auth/change-password` | 改密（旧会话全部失效） |
| GET | `/api/v1/auth/me` | 当前登录信息 |
| GET | `/api/v1/health` | 健康检查（公开）：`{status, version, db, uptime_seconds}` |
| GET | `/api/v1/ws/agent` | Agent WebSocket 注册 |
| GET | `/api/v1/dashboard` | 仪表盘统计（含待审批 Agent 数、即将执行的任务） |
| GET | `/api/v1/devices` | 设备列表（分页 + 筛选） |
| POST | `/api/v1/devices` | 新增设备 |
| GET | `/api/v1/devices/{id}` | 设备详情 |
| PUT | `/api/v1/devices/{id}` | 更新设备（不存在 → 404） |
| DELETE | `/api/v1/devices/{id}` | 删除设备（不存在 → 404） |
| POST | `/api/v1/devices/{id}/wake` | 唤醒单个设备（可选 `verify` 回检） |
| POST | `/api/v1/devices/batch-wake` | 批量唤醒（per-device 结果） |
| POST | `/api/v1/devices/{id}/check` | 状态检测 |
| POST | `/api/v1/devices/{id}/sleep` | 关机/睡眠（仅 shutdown/sleep/hibernate） |
| GET | `/api/v1/groups` | 分组列表（分页信封） |
| POST | `/api/v1/groups` | 新建分组 |
| GET | `/api/v1/networks` | 网络列表 |
| POST | `/api/v1/networks` | 新建网络 |
| GET | `/api/v1/networks/{id}` | 网络详情 |
| PUT | `/api/v1/networks/{id}` | 更新网络 |
| DELETE | `/api/v1/networks/{id}` | 删除网络（默认网络与被设备/Agent 引用时拒绝） |
| GET | `/api/v1/agents/{id}/networks` | 某 Agent 管理的网络 |
| PUT | `/api/v1/agents/{id}/networks` | 设置某 Agent 管理的网络 |
| GET | `/api/v1/agents` | Agent 节点列表 |
| POST | `/api/v1/agents` | 预签发 Agent（路径 A，一次性返回 token） |
| GET | `/api/v1/agents/{id}` | Agent 详情 |
| POST | `/api/v1/agents/{id}/approve` | 审批通过（路径 B） |
| POST | `/api/v1/agents/{id}/reject` | 驳回注册 |
| POST | `/api/v1/agents/{id}/revoke-token` | 吊销 token |
| POST | `/api/v1/agents/{id}/reissue-token` | 重新签发（轮换） |
| POST | `/api/v1/agents/{id}/disable` | 禁用 Agent |
| POST | `/api/v1/agents/{id}/enable` | 启用 Agent |
| DELETE | `/api/v1/agents/{id}` | 删除 Agent |
| POST | `/api/v1/agents/{id}/subnets` | 增加扫描白名单网段 |
| DELETE | `/api/v1/agents/{id}/subnets` | 删除扫描白名单网段 |
| POST | `/api/v1/scan` | 创建异步扫描任务（202 + scan_id） |
| GET | `/api/v1/scan` | 扫描任务列表（内存，最近 20 个） |
| GET | `/api/v1/scan/{scan_id}` | 扫描进度查询 |
| DELETE | `/api/v1/scan/{scan_id}` | 取消扫描 |
| POST | `/api/v1/scan/import` | 导入扫描结果（逐条 best-effort） |
| GET | `/api/v1/tasks` | 定时任务列表（分页信封） |
| POST | `/api/v1/tasks` | 新建定时任务（`wake` / `sleep`） |
| PUT | `/api/v1/tasks/{id}` | 更新定时任务 |
| DELETE | `/api/v1/tasks/{id}` | 删除定时任务（不存在 → 404） |
| POST | `/api/v1/tasks/{id}/pause` | 暂停任务 |
| POST | `/api/v1/tasks/{id}/resume` | 恢复任务 |
| GET | `/api/v1/tasks/{id}/runs` | 任务执行历史（分页） |
| GET | `/api/v1/logs` | 审计日志（筛选 + 分页） |

示例（Cookie 会话；curl 须用 `-c` / `-b` 存取 Cookie）：

```bash
curl -s -c cookies.txt -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<安装时设置的密码>"}'

curl -s -b cookies.txt http://127.0.0.1:8080/api/v1/dashboard
curl -s -b cookies.txt http://127.0.0.1:8080/api/v1/devices
```

## 备份与恢复

```bash
bash scripts/backup.sh backup [目标目录]   # 备份数据库（+ .env）为 tar.gz（0600）
bash scripts/backup.sh restore <备份包>     # 恢复前先停服务；.env 默认不恢复
```

升级、恢复与回滚流程见 `docs/upgrade.md` 与 `docs/deployment.md`。

## 目录结构

```
wakehub/
├── cmd/server/main.go        Server 入口（迁移运行器、启动拒绝校验）
├── cmd/agent/main.go         Agent 入口
├── internal/
│   ├── api/router.go         REST API 与路由
│   ├── agent/hub.go          Agent 连接中心与任务下发
│   ├── agent/client.go       Agent 客户端（WebSocket + 心跳 + 重连）
│   ├── agent/store.go        Agent 数据层（token 哈希、审批状态机）
│   ├── auth/auth.go          登录、Cookie 会话、限流
│   ├── audit/audit.go        审计日志（筛选/分页/清理）
│   ├── config/config.go      环境变量配置与启动拒绝校验
│   ├── db/migrate.go         迁移运行器（001–012，含迁移前备份与数量核对）
│   ├── device/repository.go  设备/分组/Agent/定时任务存储
│   ├── device/validate.go    设备统一验证层
│   ├── scheduler/scheduler.go 持久化 Cron 调度与执行记录
│   ├── scanner/scanner.go    局域网扫描（TCP 轻触 + ARP 缓存）
│   ├── sleep/sleep.go        受控关机/睡眠适配器（SSRF 防护）
│   ├── status/status.go      设备在线检测
│   └── wol/wol.go            WOL 魔术包构建与发送
├── web/                      Vue 3 + TypeScript + Vite + Tailwind 前端（PWA）
├── migrations/               SQLite 迁移 001–012
├── scripts/backup.sh         备份 / 恢复脚本
├── Dockerfile                多阶段构建（前端 + Go + alpine 运行）
├── docker-compose.yml        server + local agent（host 网络）
├── install.sh                一键安装脚本
├── docs/                     契约、审计报告、API/安全/升级/部署文档
└── Makefile
```

## 已知限制（v0.4.0）

- 单管理员账号，无多用户与个人 API Token（见 `docs/contract-v0.2.0.md` §13 顺延清单）。
- Server 与 Agent 之间无 TLS；浏览器到 Server 也是纯 HTTP。公网部署
  请走反向代理或 Tunnel 做 TLS 终止，不要直接暴露 8080 到公网。
- 睡眠端点无签名认证，仅限可信局域网内使用（见 `docs/security.md`）。
- 扫描是 TCP 轻触 + 读 ARP 缓存，不是真主动 ARP（需 raw socket 特权，
  容器内默认做不到）；静默设备（无开放端口、不响应 TCP）可能扫不到。
- OUI 厂商识别仅覆盖 27 条常见前缀，未命中显示 `Unknown Vendor`。
- 扫描任务只保存在服务端内存（最近 20 个），服务重启后丢失；导入后
  的设备行才是持久结果。
- 分组暂无更新/删除接口。
- 前端 PWA 的 Service Worker 只缓存静态资源，`/api/` 请求不缓存。

## License

MIT（见 `LICENSE` 文件全文）。

白话说明：

- **谁都可以用**：个人用、商用、改代码、再发布，都免费，不用问作者。
- **必须保留署名**：源码里自带的 `LICENSE` 文件和版权声明
  （Copyright (c) 2026 moye-lab）不能删；改了代码再发，也要带上这份声明。
- **不能冒认**：不能把代码说成是自己写的，也不能拿原作者的名字给你的改版背书。
- **没有担保**：软件按“原样”提供，作者不对使用结果负责。
- **贡献欢迎**：提 issue 或 PR 都可以；PR 默认同样按 MIT 授权。
