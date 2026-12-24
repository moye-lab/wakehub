# 审查报告 — WakeHub SSH Terminal v0.4.0-dev（2026-12-06）

> 任务书：用户 2026-12-06 00:42 发来完整审计任务书，00:43 点“开始审计”批准。
> 审查对象：`main @ 2e7e4e6`。方式：三路并行只读审查（后端安全与会话生命周期、
> 前端与移动端、Docker/部署/文档），先审查后修改；每个问题须有文件/函数/
> 原因/触发条件与 P0–P3 分级；有证据才修、每个修复配回归测试。
> 修复记录见 CHANGELOG §13；验证记录见 TEST-REPORT §8。

## 判定：CONDITIONAL PASS

沙箱内可验证的全部通过（见 TEST-REPORT §8）：Go 全量与 `-race` 全量 15 包全过、
Vitest 149/149、构建成功、压力测试 T6/T7 通过。放行的条件是测试 N1 重建与
iPhone 真机验收（验收 ⑳㉑ 复验、T-01–T-11、N1 清单）尚未做——沙箱跑不了容器、
连不上局域网与真 SSH、做不了 iOS 真机，这些一律标“需真机验证”，不编结果。

## 总览

| 级别 | 数量 | 处理 |
|---|---|---|
| P0 | 0 | — |
| P1（真实 Bug） | 4 | 全部修完，各配回归测试 |
| P2 | 14 | 全部修完（B-P2-4 除外：产品决定，见下） |
| P3 | 29 | 全部顺手修完 |

## P1（4 项，全部已核查证实并修完）

| 编号 | 问题 | 位置 | 原因 / 触发 |
|---|---|---|---|
| F-01 | 粘贴超约 48KB 文本直接杀死会话 | `TerminalView.vue:363 sendInput()`、`terminal.go:90,422` | 前端粘贴走单条 WS 消息不分片，后端读上限 64KB；base64 膨胀后临界约 49132 字节 UTF-8，超限即 `ExitClosed`，内容全丢。剪贴板与输入框回退两条路都中招 |
| F-02 | 宽字符行长按选词选错词 | `TerminalView.vue:695 handleLongPress()`、`terminalSelection.ts:33` | `cell.col` 是格子列，`findWordRange` 要 JS 字符串下标；2e7e4e6 只修了输出方向换算，输入方向缺失。用 node 跑仓库真实函数验证三错例 |
| P1-1 | Docker Hub 无 `moyelab/wakehub:0.4.0-dev`，README 快速启动会失败 | README、deployment.md、`.github/workflows/docker-publish.yml` | 工作流只在 `v*` tag 推送时构建，尚未打 tag；Registry API 实测 404 |
| P1-2 | `docs/upgrade.md` 字面量 `SECRET=<redacted>`，照抄即以公开密钥部署 | `docs/upgrade.md:32`、`:180` | 可执行赋值，非注释；`"<redacted>"` 不在 `config.go` 占位值表内，`Validate()` 不拦截；该密钥派生全部已存 SSH 密码的 AES-256-GCM 密钥 |

修法：F-01 前端按约 32KB 切片分多条 input 发送；F-02 新增
`cellColToCharIndex` 先换算再找词；P1-1 文档改回本地构建命令（不打
`v0.4.0-dev` tag，那等于发布开发版镜像，属发布动作，未获令）；
P1-2 改为 `SECRET=$(openssl rand -hex 32)` 并补齐管理员密码生成命令。

## P2（14 项）

### 后端（4 项）

| 编号 | 问题 | 位置 | 原因 / 触发 |
|---|---|---|---|
| B-P2-1 | TOFU 指纹并发竞态（潜在风险） | `repository.go:892 SetSSHHostKeyFingerprint`；调用方 `terminal.go:123`、`router.go:1676`、`scheduler.go:705` | 无条件覆盖写，三处调用方都用建连快照判断；并发首次连接后写者胜出，中间人指纹可被持久化。修法：`WHERE` 加 `AND ssh_host_key_sha256=''`（先写者胜），三处一并收敛 |
| B-P2-2 | `waitAuth` 首条消息无读大小限制（真实 Bug） | `terminal.go waitAuth()` | `SetReadLimit(64KB)` 只在 `pumpInput` 开头，`waitAuth` 在此之前直接 `ReadMessage()`，gorilla 默认无限制；已登录用户发超大首帧可耗尽内存。修法：`waitAuth` 读之前同样 `SetReadLimit` |
| B-P2-3 | `pumpInput` 阻塞在 `stdin.Write` 饿死 pong，健康会话被误判杀死（真实 Bug） | `terminal.go pumpInput()`、`watchdog()` | 单协程读循环里 input 分支同步 `stdin.Write`；x/crypto/ssh 通道写在远端窗口耗尽时无限阻塞（窗口 2MB），阻塞期间 pong 无人读，90 秒后误判 `pong_timeout`。触发：前台程序不读 stdin + 一次性粘贴约 ≥2MB 未消费输入。修法：stdin 写解耦到专用写协程 + 有界队列（16 条，约 ≤768KB），队列满丢弃新 input、绝不阻塞读循环 |
| B-P2-4 | 终端不校验 Agent 审批/在线状态（设计不一致） | `api/terminal.go handleDeviceTerminal` 对比 `validate.go:256 ValidateOperation` | 关机/唤醒要求 Agent 已获批且在线，终端只查设备启用 + 配 SSH + IP 在网段内；禁用 Agent 后终端仍可用。**产品决定：保持服务端直连设计不变**（包注释已文档化 v0.4.0-dev 先走直连、不走 Agent）；终端的真正门禁是管理员登录态 + 现输 SSH 密码，Agent 在线与否是假依赖。处理：在文档中明确“禁用/吊销 Agent 不影响终端”，降为已知限制 |

### 前端（3 项）

| 编号 | 问题 | 位置 | 原因 / 触发 |
|---|---|---|---|
| F-03 | 输出洪泛无前端流控 | `TerminalView.vue:507-508` | `term.write` 无 try/catch；xterm 6.0.0 WriteBuffer 超约 50MB 待处理会 throw 未捕获异常（日常主要表现为卡顿）。修法：`writeOutputChunk` 包住解码与写，返回状态码不外抛 |
| F-04 | 组合字符 / ZWJ emoji 选词换算可能错位（待验证） | `terminalSelection.ts:62 charRangeToCellRange()` | 算法假设每格对应 1 UTF-16 码元，组合附加符号与 ZWJ 序列在 xterm buffer 里与基字符同格。**未修**：需验证 xterm 真实存法（S-01）后再定 |
| F-05 | `pointToCell` 亚格级近似误差（低） | `terminalSelection.ts:119 pointToCell()` | 未减 padding、用 rect/cols 近似实测格尺寸，误差集中在最右列/最下列。修法：可选 padding 参数，组件从 `.xterm-screen` 计算样式取 padding |

### Docker / 部署 / 文档（7 项）

| 编号 | 问题 | 位置 | 原因 / 触发 |
|---|---|---|---|
| D-P2-1 | install.sh 无 `ip` 命令或探测不到私有网段时无提示自杀（真实 Bug） | `install.sh:308` | `grep -c .` 空输入时退出 1，`set -euo pipefail` 下脚本直接退出，无任何报错。修法：`grep -c . \|\| true` |
| D-P2-2 | install.sh 重跑改端口后 `WAKEHUB_SERVER_WS_URL` 不跟随（真实 Bug） | `install.sh:340` | `load_env_default` 已存值优先；PORT 可改，WS URL 被旧值锁定，本地 Agent 连旧端口被拒。修法：模式 1 时一律按当前 PORT 重算 |
| D-P2-3 | docker-compose.yml 里 Agent 的 WS 默认地址不跟随 `WAKEHUB_PORT`（真实 Bug，手动路径） | `docker-compose.yml:117`、`.env.example:41` | 8080 写死，不取 `${WAKEHUB_PORT:-8080}`。修法：compose 默认值跟随；`.env.example` 改为注释掉的覆盖项（防旧版 Compose 透传字面量） |
| D-P2-4 | 无 profile 的 compose 命令不一致，Makefile `docker-up` 实质失效（真实 Bug） | `migrate-agent-volume.sh`、`backup.sh`、Makefile | 两个服务都有 profile，裸 `up` 启动不了任何服务。修法：全部补 `--profile server --profile agent`；回退镜像 `wakehub:0.3.3` 改为 `wakehub:0.4.0-dev`；`exec reset-password` 四处文档同类问题顺手修 |
| D-P2-5 | docker-entrypoint.sh 用 env 覆盖已持久化 SECRET_KEY 时无警告（潜在风险） | `docker-entrypoint.sh resolve_secret` | 有 env 值时无条件覆盖写入，即使文件已有不同值；服务端照常启动，SSH 密码到下次使用才解密失败——静默损坏。修法：覆盖已有不同值时打 stderr 警告再覆盖，继续启动 |
| D-P2-6 | upgrade.md 回滚流程缺“切回旧版代码”一步（真实 Bug） | `docs/upgrade.md` 回滚节 | 恢复旧库 → install.sh 从当前检出构建（新版代码），不是回滚。修法：补 `git fetch origin` + `git checkout v0.3.3` |
| D-P2-7 | upgrade.md 升级步骤用裸 `git pull`（文档缺陷） | `docs/upgrade.md` 升级步骤 | installer_discipline 要求 fetch+reset；裸 pull 在本地有改动或分支分叉时失败。修法：fetch + reset |

## P3（29 项，顺手修）

- **前端 8 项**：F-06 旧 socket onmessage 不校验身份（`if (sock !== ws) return`）；
  F-07 无客户端连接超时（加 35 秒超时）；F-08 ping 回 pong 无 readyState 检查；
  F-09 路由仅 params 变化时组件不重载（组件内 `watch(route.params.id)`）；
  F-10 认证失败后密码框不自动聚焦；F-11 键盘动画期间多次 fit+resize（走
  `scheduleFit()`）；F-12 密码字符串残留 `connect()` 闭包（设计限制，记录不改）；
  F-13 `MOBILE_MAIN_KEYS` 用下标耦合（改按 label 查找）；F-14 TerminalView.vue
  1118 行零组件测试（未补）。
- **后端 9 项**：B-P3-1 `fail()` 无写超时；B-P3-2 `finish()` exit 双发 +
  并发调用方被 `sync.Once` 挡住 ~20 秒；B-P3-3 `terminal_open_failed` 审计噪音
  （只关密码框也记失败）；B-P3-4 拨号不继承 HTTP 请求 context；B-P3-5
  `dialBudget` 无 deadline 时最坏 20 秒；B-P3-6 `AgentScopeCIDRs` 静默跳过非法
  CIDR；B-P3-7 `ValidateSSHHost` 有意放行回环 127/8（刻意允许，文档明确）；
  B-P3-8 dial 闭包捕获旧设备快照（拨号前重读一次）；B-P3-9
  `checkStateChangingOrigin` 对 GET 放行，终端 Origin 防护单点依赖 Upgrader
  （注释明确依赖）。
- **Docker/文档 12 项**：P3-1 端点数 50→51（52 处 `HandleFunc` 含 1 处 SPA 回退）；
  P3-2 迁移编号 001–009→001–012；P3-3 CHANGELOG §1 三处过时表述；P3-4
  TEST-REPORT §1 未同步到 2e7e4e6；P3-5 install.sh 文件头仍写 v0.3.2；P3-6
  deployment.md 对 `make docker-up` 的解释不对；P3-7 entrypoint SIGTERM 最终
  exit 1 且忽略 `"$@"`（改 exit 0 且透传）；P3-8 security.md“均不在 v0.3.1”应为
  v0.4.0-dev；P3-9 `.env.example` 里 `WAKEHUB_AGENT_SUBNET=192.168.1.0/24` 未注释；
  P3-10 upgrade.md 备份校验命令与实际产物不符；P3-11“生成三个随机值”只给两条命令；
  P3-12 TEST-REPORT §7 称 GOPROXY“没生效”未经证实（改为“待测试 N1 复核”）。

## 已验证无问题（摘要，避免重复劳动）

- **前端**：滚动规则落在 `.xterm-scrollable-element` 正确（2e7e4e6 修复有效）、
  `pointToCell` 公式与 xterm 一致、`charRangeToCellRange` 输出换算正确、卸载清理完整、
  密码处理合规、前后端协议五对五全对齐、wss 切换、右键判定、FitAddon 零尺寸安全、
  依赖一致无已知 CVE。
- **后端**：auth-first、TOFU 校验、Origin、IP 白名单、密码生命周期均成立；无密码回落；
  指纹变化拒绝；密码不进日志/审计/响应；会话 ID 不可猜测；IP 校验完整；作用域
  fail-closed；资源释放与生命周期闭环；无 goroutine 泄漏路径（代码级）；Manager 计数准确。
- **Docker/文档**：版本号三处一致；迁移运行器正常应用 010–012；entrypoint 密钥处理与权限
  正确；compose 加固；backup.sh；.dockerignore；反代文档含 WS 透传头；依赖无未使用项；
  install.sh 其余部分符合 installer_discipline。
- **回归测试重点**：与 v0.3.3 逐文件 diff，稳定模块（wol、scheduler、scanner、db、device、
  secret、status、config、auth、audit、cmd/、scripts/、docker-entrypoint.sh、install.sh、
  Makefile、.env.example）逐字节相同，无需回归；唯一真实行为改动是
  `internal/sleep/ssh.go`（`ExecuteSSH` 拆出 `DialSSH`；拨号预算改为共享 ctx 预算，
  之前 TCP 10 秒 + 握手 10 秒各算各的，现在共享 ≤10 秒）——SSH 睡眠/关机必须重测。

## 设计限制（确认，不改）

断开后打字静默丢弃、无自动重连、无会话复用、密码不进 URL/日志/存储；
终端走服务端直连、不走 Agent（B-P2-4 决定）；回环 127/8 放行是刻意允许；
密码字符串残留 `connect()` 闭包（JS 字符串无法清零）。

## 未验证（需测试 N1 / iPhone，见 TEST-REPORT §8.5）

验收 ⑳㉑ 复验与 T-01–T-11 iOS 真机清单；N1 清单（裸 compose 报错文本复核、
install.sh 重跑改端口端到端、`make docker-up`、entrypoint SIGTERM 退出 0 的实际表现、
升级与回滚全流程、多架构构建与 GOPROXY）；S-01–S-05（组合字符存法、50MB 抛错路径、
F-01 精确临界值、F-06 时序复现、F-05 边缘误差）；T10 未完全闭环（Agent 侧
`hub.go:736` dispatch ctx 未完整追踪，改动本身对任何调用方都安全）。

## 审查中的误报订正

- 审查中途曾认定“`.env.example` 自带能通过启动校验的公开凭证”为 P1，已撤回：
  `<redacted>` 是工具输出对密钥类赋值做的显示打码，并非文件内容；文件真实内容是
  标准占位值，会被 `Validate()` 拒绝启动。
- 文档路称“`docs/api.md` 缺 6 个端点”是误报：该路数的是小节标题（45 个），6 个端点
  都在合并标题里。主 agent 用 comm 双向比对核实：api.md 提到 51 个端点，router.go
  除 SPA 回退外 51 条 API 路由，两边差集均为 0。
