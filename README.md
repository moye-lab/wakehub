# WakeHub v0.4.4

**Self-hosted Wake-on-LAN & Remote Device Management Platform.**

English | [README.en.md](README.en.md)

[![GitHub release](https://img.shields.io/github/v/release/moye-lab/wakehub)](https://github.com/moye-lab/wakehub/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Docker Hub](https://img.shields.io/docker/pulls/moyelab/wakehub)](https://hub.docker.com/r/moyelab/wakehub)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](https://go.dev/)
[![Vue](https://img.shields.io/badge/Vue-3-4FC08D?logo=vuedotjs)](https://vuejs.org/)

WakeHub 是自托管的跨网段设备唤醒与管理平台：一个 Server 集中管理，
每个局域网部署一个轻量 Agent，就能在网页里唤醒、检测、定时唤醒、
远程关机家中或办公室里的电脑与 NAS。

## 界面预览

![仪表盘](docs/screenshots/dashboard.png)
![设备列表](docs/screenshots/devices.png)
![Agent 节点](docs/screenshots/agents.png)
![SSH 终端](docs/screenshots/terminal.png)

## 适用场景

- 家里一台 NAS、一台电脑，想在外面用手机一键开机、回家前提前唤醒
- 办公室多台电脑分属不同网段 / VLAN，需要一个入口统一唤醒与关机
- 电脑每天定时开机、半夜定时关机，不用再留着不关机等它
- 出差在外要远程关一台 Windows / Linux 电脑，或临时开个终端改个配置

## 核心功能

- **Device Management** — 设备按分组管理：名称、MAC、IP、广播地址、
  WOL 端口、检测方式、睡眠方式一次配好，改动处处生效
- **Wake-on-LAN** — 标准魔术包唤醒，单台与批量均可；严格区分
  “魔术包已发送”与“设备已启动”，后者须回检确认
- **Online Status Detection** — ping / TCP 端口 / ARP 缓存三种检测方式，
  检测异常不判离线；周期自动巡检，状态变化一目了然
- **LAN Scanner** — 异步扫描局域网，勾选导入新设备，自动识别厂商；
  扫描范围受 Agent 白名单约束，扫不到不该扫的网段
- **Scheduled Tasks** — Cron + 时区的定时唤醒与定时关机，持久化存储，
  重启后自动恢复；每次执行都有独立记录与每设备结果
- **Multi-Agent Architecture** — 每个局域网一个 Agent，Server 只做集中
  管理与下发；Agent 断线自动重连，新 Agent 须管理员审批才能接入
- **Remote Shutdown & Sleep** — 受控关机 / 睡眠 / 休眠，HTTP 端点或 SSH
  直连两种方式；Linux 目标支持 sudo 提权，飞牛这类禁 root 的 NAS 也能关
- **Web SSH Terminal** — 已配置 SSH 的设备直接在网页里开交互式终端，
  手机可用；开终端须二次确认，审计只记起止，不记击键与输出
- **Audit Logs & Security** — 全部写操作写审计日志；bcrypt 密码、
  HttpOnly Cookie 会话、登录限流、占位密钥拒绝启动

## 架构

```mermaid
flowchart TB
    Browser["浏览器 / PWA<br/>Vue 3"]
    Server["WakeHub Server<br/>Go · :8080"]
    DB[("SQLite<br/>设备 · 任务 · 审计")]
    AgentA["Agent A<br/>局域网 1"]
    AgentB["Agent B<br/>局域网 2 / VLAN"]
    DevA1["电脑 / NAS"]
    DevA2["电脑 / NAS"]
    DevB1["电脑 / NAS"]
    DevB2["电脑 / NAS"]
    Browser --> Server
    Server --- DB
    Server --- AgentA
    Server --- AgentB
    AgentA --- DevA1
    AgentA --- DevA2
    AgentB --- DevB1
    AgentB --- DevB2
```

WOL 魔术包是二层广播，只在同一广播域内生效：**每个需要唤醒设备的
广播域都要部署一个 Agent**，跨网段、跨 VLAN、跨公网都到不了目标网卡。

## 快速安装（单容器）

```bash
docker pull moyelab/wakehub:0.4.4.3.1
docker run -d \
  --name=wakehub \
  --restart unless-stopped \
  --network host \
  --cap-add NET_RAW \
  -e WAKEHUB_ADMIN_PASSWORD=你的密码 \
  -v ./data:/app/data \
  moyelab/wakehub:0.4.4.3.1
```

打开 `http://本机IP:8080`，用上面设的密码登录，首次登录后请改密。

- `--network host` 是必需的：WOL 魔术包是二层广播，必须与目标设备在
  同一广播域；桥接网络里广播发不到局域网。host 网络下 Server 直接监听
  宿主机 8080 端口。
- `--cap-add NET_RAW` 是给 Agent 的 ping 检测用的，没有它 ping 方式会
  失败（TCP 检测不受影响）。
- `-v ./data:/app/data` 是唯一的数据卷：数据库、审计、SSH 密文、Agent
  token 与自动生成的密钥都在里面。删卷即删库，升级前先备份
  （`scripts/backup.sh`，或直接拷走整个 data 目录）。
- 另外两个密钥（SECRET_KEY、入网令牌）不填时首次启动自动生成并存进数据
  卷，重启后复用。**不要随手换值**：重跑 `docker run` 时换了
  `-e WAKEHUB_SECRET_KEY` 会覆盖已存密钥，已存的 SSH 密码将无法解密
  （须逐台重填）；入网令牌换值会使已部署的 Agent 掉线重入网。
- 没填管理员密码时也会自动生成一个 16 位随机密码并打印在启动日志里
  （`docker logs wakehub` 可见），但建议还是自己设一个记得住的。
- 本地 Agent 自动入网：容器内 Server 与 Agent 一起跑，家里只有一台局域
  网时这一个容器就够了；多网段才需要额外再跑 Agent（见下）。

**多网段用 Compose：** 需要隔离部署或多个网段时，用 Compose 安装器：

```bash
git clone https://github.com/moye-lab/wakehub.git
cd wakehub
bash install.sh
```

安装器先问部署模式（模式 1：server + 本地 Agent，单网段默认；模式 2：
仅 server；模式 3：仅 agent），再逐项确认配置，装完轮询健康与登录接口
确认服务就绪。详见 [docs/deployment.md](docs/deployment.md)。

**Windows 设备须先开启 OpenSSH Server**（电脑上一次操作，管理员 PowerShell）：

```powershell
Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0; Start-Service sshd; Set-Service -Name sshd -StartupType 'Automatic'
```

安装时自动放行防火墙，服务开机自启。SSH 用 Windows 登录账户的密码
（不是 PIN）。未开启时关机拨号失败回 502。

## 安全边界

- **不要把 HTTP 8080 直接暴露到公网。** Server 不内置 TLS，浏览器直连
  Server 用 HTTP；公网访问浏览器必须走 HTTPS 反向代理或 Tunnel。
- 远程 Agent 应当用 WSS；不可信网络上禁止明文 WS；WSS 必须验证服务端证书。
- Sleep-on-LAN 端点没有签名认证，仅限可信局域网内使用。
- 单容器是便捷部署，不是强隔离：Server 与 Agent 以同一用户跑在同一个
  容器里、共享同一个数据目录。需要隔离时用 Compose：Server 与 Agent 是
  两个容器、两个数据卷，Agent 触不到数据库文件。
- 单管理员模型，无多用户与 RBAC；登录限流、会话可撤销、全部写操作审计。
- 完整说明见 [docs/security.md](docs/security.md)。

## 卸载

### 单容器

1. 进入当初运行 `docker run` 的目录（数据目录 `./data` 在那里）：

   ```bash
   cd <当初运行 docker run 的目录>
   ```

2. 停止并删除容器：

   ```bash
   docker rm -f wakehub
   ```

3. 删除镜像：

   ```bash
   docker rmi moyelab/wakehub:0.4.4.3.1
   ```

4. 数据目录 `./data`（数据库、审计、SSH 密文、Agent token、自动生成的
   密钥）默认保留，之后重跑 `docker run` 即可恢复使用。

> ⚠️ **删除数据（不可恢复）：** 确认不再需要后，先备份
> （`scripts/backup.sh` 或拷走整个 `data` 目录），再删除数据目录：
>
> ```bash
> rm -rf ./data
> ```
>
> 删掉后设备、任务、审计与已存 SSH 密码全部丢失，无法找回。

### Compose（install.sh 安装）

1. 进入 WakeHub 目录：

   ```bash
   cd wakehub
   ```

2. 停止并删除容器（数据卷默认保留）：

   ```bash
   docker compose --profile server --profile agent down
   ```

3. 删除本地构建的镜像（如还拉过官方镜像，一并删除）：

   ```bash
   docker rmi wakehub:0.4.4.3.1
   docker rmi moyelab/wakehub:0.4.4.3.1
   ```

4. 如不再需要配置，删除源码目录（含含密钥的 `.env`）：

   ```bash
   cd ..
   rm -rf wakehub
   ```

> ⚠️ **删除数据（不可恢复）：** 数据在命名卷里（卷名带工程前缀，
> 如 `wakehub_wakehub_data`、`wakehub_wakehub_agent_data`）。
> 确认不再需要后，先备份（`bash scripts/backup.sh backup`），
> 再在第 2 步改用 `down -v` 一并删卷，或事后手动删卷：
>
> ```bash
> docker compose --profile server --profile agent down -v
> # 或：docker volume ls | grep wakehub   # 先看清卷名
> #     docker volume rm <工程名>_wakehub_data <工程名>_wakehub_agent_data
> ```
>
> 删卷即删库：设备、任务、审计、SSH 密文与 Agent token 全部丢失，
> 无法找回。

## 文档

- [docs/deployment.md](docs/deployment.md) — 部署、Compose 三种模式、
  反向代理、备份恢复、常见问题
- [docs/security.md](docs/security.md) — 安全模型、认证、Agent 入网、
  已知边界
- [docs/api.md](docs/api.md) — REST API 速查（51 个端点，`/api/v1`）
- [docs/upgrade.md](docs/upgrade.md) — 升级路径、迁移与回滚
- [docs/ssh-sleep.md](docs/ssh-sleep.md) — SSH 关机适配器、sudo 提权

## 已知限制

- 单管理员账号，无多用户与个人 API Token。
- Server 不内置 TLS；公网部署请走反向代理或 Tunnel 做 TLS 终止。
- 睡眠端点无签名认证，仅限可信局域网内使用。
- 扫描是 TCP 轻触 + 读 ARP 缓存，不是真主动 ARP；静默设备可能扫不到；
  OUI 厂商识别仅覆盖 27 条常见前缀。
- 扫描任务只保存在服务端内存（最近 20 个），服务重启后丢失；导入后的
  设备行才是持久结果。
- 分组暂无更新 / 删除接口。
- 前端 PWA 的 Service Worker 只缓存静态资源，`/api/` 请求不缓存。

## 开发

```bash
go test ./...          # 后端测试（CI 另跑 -race）
go vet ./...
cd web && npm ci && npm run build && npm run typecheck && npm test
```

推送与 PR 到 main 时 CI 自动跑 gofmt、go vet、go test、go test -race，
以及前端 typecheck、测试与构建。镜像发布仍由 `v*` tag 触发的
docker-publish 工作流负责。

## License

MIT（见 `LICENSE` 文件全文）。
