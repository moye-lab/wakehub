# Test Report — v0.4.0

> 本报告记录 v0.4.0 的全部验证结果。诚实区分：已跑过且通过的、
> 反向验证过的、以及未验证的（Docker 构建）。沙箱不能运行 Docker
> （runc setns 被禁），也到不了家里局域网，容器与 Docker 构建一律标
> UNVERIFIED，不宣称通过。2026-11-08 01:39 用户已在测试 N1 + iPhone
> 上真机验证终端连通飞牛（见 §5）；2026-12-06 23:02–23:27 用户 iPhone
> 真机复验全部通过，冻结确认（见 §12）。

## 环境

- Go 1.22.12（`~/go1.22/go`），Node v24.22.1，npm 10.9.4
- 基准：`~/workspace/wakehub`，提交 `fc0e911`（v0.3.3，已发布）；
  v0.4.0-dev 改动在工作副本 `~/workspace/wakehub`
- 沙箱：无 Docker、无局域网、无 OpenSSH sshd（见 §5）

## 1. 全量测试（全部通过）

| 检查 | 结果 |
|---|---|
| `go vet ./...` | 通过，无输出 |
| `gofmt -l`（全部 Go 文件） | 干净，无输出 |
| `go test ./...`（15 个包；新增 `internal/terminal`） | 全部通过：agent、api、audit、auth、config、db、device、scanner、scheduler、secret、sleep、status、statuspoller、terminal、wol；顶层 Test 函数 234 个（`internal/terminal` 12 个，含新增 `TestSessionWriteDeadlineEndsSession`）。2026-12-06 审计基线（2e7e4e6）重跑：15 包全过。审计修复后重跑：15 包全过（terminal 35.8s，含新增 T6 慢客户端 10.1s 与 pong 存活测试 16.5s；api 37.4s）；顶层 Test 函数 249 个（`internal/terminal` 18 个）。全站走查修复后顶层 Test 函数 253 个（`internal/terminal` 19 个，`internal/sleep` 22 个）；全量重跑 15 包全过（api 26.9s、terminal 35.7s、sleep 5.0s），中间两轮并行抖动见 §9.5。 |
| `go test -race ./internal/terminal/ ./internal/sleep/` | 通过 |
| `go test -race ./...` | 全部通过（15 包；2026-12-06 审计基线，api 208.7s、auth 118.3s、terminal 7.2s）。审计修复后重跑：全部通过（15 包；api 373.1s、auth 221.3s、terminal 41.1s）。全站走查修复后重跑：全部通过（15 包；api 295.2s、auth 168.7s、terminal 39.4s、sleep 6.4s）。 |
| `go test -race ./internal/api/ -run TestTerminal` | 通过（9/9） |
| `npm run build`（vite） | 通过，5.17s；TerminalView 懒加载分包 344 kB（gzip 89 kB）。第二轮移动端修订后重跑：通过，4.65s；分包 347 kB（gzip 90 kB）。第三轮（只优化手机端）后重跑：通过，5.17s；分包 349 kB（gzip 91 kB）。气泡改小 + 滚动条可抓后重跑：通过，分包 351.5 kB（gzip 91.6 kB）。本轮后重跑：通过，9.93s；分包 351.58 kB（gzip 91.64 kB）。删自定义滚动条 + 按键滚动后重跑：通过，4.95s；分包 350.45 kB（gzip 91.31 kB）。2e7e4e6 基线：通过，11.89s；TerminalView 分包 350.71 kB（gzip 91.51 kB）。审计修复后重跑：通过，18.55s；TerminalView 分包 352.36 kB（gzip 92.24 kB）。全站走查修复后重跑：通过，11.82s；TerminalView 分包 352.46 kB（gzip 92.26 kB）。 |
| `npm run typecheck`（vue-tsc --noEmit） | 通过，无输出 |
| Vitest | **70/70 通过**（8 个测试文件）。第二轮移动端修订后：**85/85 通过**（10 个测试文件），新增 `terminalSelection`（9）与 `visualViewport`（6）两个测试文件。第三轮后：**95/95 通过**（11 个测试文件），新增 `terminalKeys`（10）。选择修复轮后：**108/108 通过**（11 个测试文件），新增 `pointToCell`（6）、`compareCells`（1）、`rangeBetween`（4）、`resolveContextMenuAction`（2）。气泡改小 + 滚动条可抓后：**119/119 通过**（12 个测试文件），新增 `terminalScrollbar`（11）。本轮后：**121/121 通过**（12 个测试文件），新增 `resetPageScroll`（2）。删自定义滚动条 + 按键滚动后：**118/118 通过**（11 个测试文件），删 `terminalScrollbar`（11），新增 `pageScrollTarget`（6）与手机键位重排（净增 2）。上翻/下翻修好后：**117/117 通过**（11 个测试文件），删 `pageScrollTarget`（6），新增 `pageScrollLines`（5）。2e7e4e6 基线（2026-12-06）：**122/122 通过**（11 个测试文件）。审计修复后：**149/149 通过**（13 个测试文件），新增 `terminalInput`（11）、`terminalOutput`（5），`terminalSelection` +11。全站走查修复后：**154/154 通过**（14 个测试文件），新增 `scan` store（4）、`serverHealth` +1。 |

说明：一次 `go test ./...` 全量并行跑曾报 `internal/api FAIL`
（26s，输出被截断、未见 `DATA RACE` 字样），随后单独重跑通过
（18.9s），再一次全量重跑亦全部通过（api 25.3s）。判定为并行负载下
的超时抖动，与 v0.3.3 报告里记录的同款 flake 一致，非数据竞争——
`go test -race ./internal/api/ -run TestTerminal` 与全量非 race 测试
均通过。另有一次全量跑后 api 包单跑通过、重跑全量亦通过，同一结论。
修订后（移动端体验 + 密码确认）又出现一次同款全量 flake，单跑与重跑
全量均通过，不再单独记。

## 2. 新增测试（终端）

### `internal/terminal`（12 个，全部通过）

进程内 SSH 测试服务器（真实 SSH 协议：密码认证、pty-req /
window-change / shell 请求；shell 经 `script -qec /bin/sh` 跑在真
pty 上）+ WebSocket 测试客户端：

| 测试 | 覆盖 |
|---|---|
| `TestSessionEchoResizeAndExit` | 回显 + `resize` 后 `stty size` 变化 + `exit` 后原因 `ssh_closed` |
| `TestSessionIdleTimeout` | 无输入无输出 10 分钟→断开（测试用短超时） |
| `TestSessionPongTimeout` | 3 次 ping 无 pong→断开 |
| `TestSessionBrowserCloseEndsShell` | 浏览器断开→shell 进程结束 |
| `TestSessionBadInputIgnored` | 畸形/非法 base64 输入被忽略，不崩 |
| `TestManagerLimit` | 并发上限 10，超限报 `ErrSessionLimit` |
| `TestSessionClosedClientFails` | 会话关闭后写输入报错 |
| `TestSessionAuthSuccess`（修订新增） | auth 密码正确 → ready → 回显 → `exit(ssh_closed)`；恰好拨号 1 次 |
| `TestSessionAuthWrongPassword`（修订新增） | auth 密码错误 → 明确的密码错误文案，不起 shell |
| `TestSessionAuthTimeout`（修订新增） | 一直不发 auth → 500ms 超时断开，SSH 认证尝试为 0（不拨号） |
| `TestSessionAuthFirstMessageMustBeAuth`（修订新增） | 首条消息不是 auth（如先发 input）→ 拒绝，不拨号 |
| `TestSessionWriteDeadlineEndsSession`（2e7e4e6 新增） | 半开连接上 WS 写阻塞超 WriteTimeout 即报错、会话以 closed 结束 |

测试中修掉的 3 个测试服务器 bug（只影响测试代码）：`cmd.Run()` 以
SSH channel 作 stdin 时 stdin 复制 goroutine 永远等 EOF 而死锁，
改 `cmd.StdinPipe()` + 自有复制 goroutine；`runShell` 阻塞请求循环
致 window-change 无响应，改 shell 跑 goroutine、请求循环常驻；
`session.Wait()` 需 channel EOF，shell 退出后测试服务器须
`channel.Close()`（与真实 sshd 行为一致）。

### `internal/api` 终端端点（9 个，全部通过）

| 测试 | 覆盖 |
|---|---|
| `TestTerminalRequiresLogin` | 未登录→WS 握手 401 |
| `TestTerminalDeviceNotFound` | 设备不存在→`error` 帧 |
| `TestTerminalRequiresSSHConfig` | 非 SSH 设备 / SSH 未存密码→对应错误文案 |
| `TestTerminalHappyPath` | 登录→发 auth（正确密码）→ready→`echo` 输出→`exit`；审计有 `terminal_open` / `terminal_close`，detail 不含终端输出 |
| `TestTerminalWrongPassword` | 发 auth（错误密码）→明确的密码错误文案 + `terminal_open_failed` 审计 |
| `TestTerminalDisabledDevice` | 已禁用设备→拒绝 |
| `TestTerminalSessionLimit` | 管理器上限收紧到 1 时第二连接被拒 |
| `TestTerminalNoAuthNoDial`（修订新增） | 连上 WS 不发 auth 就断开 → 一次也不拨号（SSH 认证尝试为 0），记 `terminal_open_failed`、不记 `terminal_open` |
| `TestTerminalAuthIgnoresStoredPassword`（修订新增） | 已存密码错误、现输密码正确 → 能连上（反向验证：没有回落到已存密码） |

修订测试里修掉的 1 个测试 bug（只影响测试代码）：`TestTerminalNoAuthNoDial`
原先用 `terminals.Count()==0` 等服务端处理完，但会话还没登记时计数也是
0，循环立刻退出、审计还没记；改成轮询审计等 `terminal_open_failed` 出现。

### `internal/sleep`（`TestDialSSH`，新增，全部通过）

首次学习指纹、指纹匹配放行、指纹不匹配拒绝、密码错误、公网 IP
拒绝、拨号成功后可再开会话。

### 前端（`web/src/api/terminal.test.ts`，3 个，全部通过）

`terminalWsUrl`：http→`ws://` 带 `cols`/`rows`；https→`wss://`
无尺寸时不带查询串；设备 ID 做 URL 编码。

## 3. 端到端（真实 server 二进制 + 真实 SSH 协议 + 真 pty）

独立 E2E 程序（`/tmp/wakehub-e2e/e2e/main.go`，不在仓库内）：
编译 `cmd/server` 成真实二进制启动（`WAKEHUB_LISTEN_ADDR=127.0.0.1:18099`，
临时数据目录），走 HTTP API 登录→建 agent（网段 `127.0.0.0/8`）→
建 SSH 设备（目标为进程内 pty SSH 测试服务器，`testuser`/`testpass`），
再开 WebSocket 终端。修订后 E2E 覆盖 auth 三条场景（正确密码能连、
密码错误被拒、无密码不拨号）：

```
server healthy, version check: health 200 ... "version":"0.4.0-dev"
login ok
agent created
device created: 7b1a1e8d-ca05-4ce3-9ae1-47fd633c3730
ws ready, shell started
command output received: "echo e2e-real-server-ok\r\n"
exit received: reason=ssh_closed
audit terminal_open/terminal_close present, no output leak
wrong password rejected: SSH 密码错误，请检查后重新输入
no-auth connection got no ready within 3s (server waits for auth)
E2E PASS
```

即：真实二进制 + 真实 SSH 握手 + 真 pty shell，先发 auth（正确密码）
→ ready → `echo` 输出经 WS 回到客户端 → `exit` 后回
`exit(ssh_closed)`，审计有起止记录且不含终端输出；另开两条连接，
密码错误被明确拒绝、无 auth 不给 ready。**E2E PASS**（直接跑编译好的
E2E 二进制，连续 3 次全过）。E2E 程序已更新为先发 auth 再等 ready，
另补密码错误与无 auth 两段。

E2E 中修掉的 2 个 harness bug（只影响 `/tmp` 下的测试程序）：
`ed25519.GenerateKey` 返回的第一值是公钥，`NewSignerFromKey` 须传
私钥；E2E 程序 `os.Exit` 时 `defer` 不跑、server 进程持有 stdout
管道致 `tail` 永远等不到 EOF，改 server 日志写文件。

E2E 过程中的 2 次偶发失败（均非终端代码问题，见下）：第一次用
`go run` 跑 E2E 时 `exit` 步骤 15s 超时（随后同条件重跑通过，单元测
试 `TestSessionEchoResizeAndExit` 亦稳定通过，判为 pty `script` 首次
调用时序抖动）；另一次用 `go run` 且同命令混 `pkill` 时 server 日志
出现「正在优雅关闭服务...」，WS 报 1006——是 exec 命令里的 pkill/
进程组清理误伤了 server 进程。改直接跑编译好的 E2E 二进制后连续
3 次全过。

## 4. 反向验证（本版未做）

本版新增功能无既有行为可还原对比；回归面由 §1 全量测试覆盖
（`internal/sleep`、`internal/api` 全部通过，关机/睡眠行为未动）。
未对 `DialSSH` 抽取做「还原旧 `ExecuteSSH`」反向验证——抽取后
`ExecuteSSH` 的关机路径由既有 `TestExecuteSSH*` 测试覆盖。

## 5. 真机验证与未验证

2026-11-08 01:39 用户在测试 N1（10.0.0.2）+ iPhone 上真机验证：
终端连上飞牛 ACN150（真实 OpenSSH，Last login from 10.0.0.2），
提示符 `sg@ACN150:/$`，手机按键栏齐全。**真实 OpenSSH sshd 与真机
局域网设备两项至此已验证通过。** 附注：飞牛 sg 用户无 /home/sg，
终端报 "Could not chdir to home directory /home/sg" 后落在 /，无害。

| 项 | 状态 |
|---|---|
| 真实 OpenSSH sshd | ✅ 已验证（用户真机，飞牛 ACN150） |
| 真机局域网设备（飞牛） | ✅ 已验证（用户真机） |
| Docker 镜像构建 | UNVERIFIED——沙箱不能运行 Docker。修订后须用户在测试 N1 上重新构建验证（见 §7）。 |
| 修订后的移动端体验（长按复制/粘贴按钮/触摸滚动/全屏/字体 12px） | UNVERIFIED——触摸滚动与长按选中依赖 iOS Safari 的触摸行为，沙箱无法实测；须用户在 iPhone 上验收。另：`navigator.clipboard` 在 http 局域网访问下不可用，粘贴走输入框回退，该回退路径亦须真机确认。 |
| 第二轮移动端修订（键盘 visualViewport 适配/收起提示/长按选词+复制气泡/按键栏两排） | UNVERIFIED——键盘弹起高度、长按选词、复制气泡、按键触点都依赖 iOS Safari 真机行为，沙箱无法实测；须用户在 iPhone 上验收（验收清单见 §7）。纯函数部分已由新增 Vitest 覆盖：`findWordRange`（路径/命令/IP/URL 选词、分隔符、越界）9/9、`isKeyboardOpen`/`keyboardOpenHeight`（URL 栏伸缩不误判、容器顶为负、保底高度）6/6。 |
| 选择修复轮（手机长按选词 + 拖动扩选 + 电脑右键复制） | UNVERIFIED——长按选词、拖动扩选、兼容鼠标事件拦截、右键复制都依赖 iOS Safari / 桌面浏览器真机行为，沙箱无法实测；须用户在 iPhone 与电脑上验收（验收清单见 §7 ⑧⑨⑩）。纯函数部分已由新增 Vitest 覆盖：`pointToCell`（xterm 取整、框外、夹取）6/6、`compareCells` 1/1、`rangeBetween`（同行、反向、跨行、单格）4/4、`resolveContextMenuAction` 2/2。 |
| 气泡改小 + 滚动条可抓（触屏自定义滚动条 + touchmove 改 passive） | UNVERIFIED——内容拖动滚动、滑块拖动、轨道固定都依赖 iOS Safari 真机触摸行为，沙箱无法实测；须用户在 iPhone 上验收（验收清单见 §7 ⑪⑫⑬）。纯函数部分已由新增 Vitest 覆盖：`thumbGeometry`（一屏不显示、比例换算、最小 28px、越界夹取）6/6、`scrollTopForThumbDrag`（不动、等比、上下夹取、不可滚时不动）5/5。 |
| 键盘弹出白条 + 按键栏缩小（页面滚动指示条消除 + 手机按键栏 40/36px） | UNVERIFIED——页面指示条是否消失、按键栏是否变矮且点得准都依赖 iOS Safari 真机行为，沙箱无法实测；须用户在 iPhone 上验收（验收清单见 §7 ⑭⑮）。纯函数部分已由新增 Vitest 覆盖：`resetPageScroll`（两端置 0、已是 0 不动）2/2。 |
| 删自定义滚动条 + 按键滚动（上翻/下翻按钮 + 手机按键栏重排） | UNVERIFIED——按键滚动与键位重排都依赖 iOS Safari 真机行为，沙箱无法实测；须用户在 iPhone 上验收（验收清单见 §7 ⑯⑰）。纯函数部分已由新增 Vitest 覆盖：`pageScrollTarget`（步长八成、下翻、上翻、两端夹取、一屏不动）6/6、手机键位重排（主栏 6 键、更多 6 键、两排覆盖 8 键）3/3。 |
| 上翻/下翻点了没效果（改走 term.scrollLines） | UNVERIFIED——按键滚动是否生效依赖 iOS Safari 真机行为，沙箱无法实测；须用户在 iPhone 上验收（验收清单见 §7 ⑱⑲）。纯函数部分已由新增 Vitest 覆盖：`pageScrollLines`（步长八成、上下翻、四舍五入、0 行不动）5/5。 |
| 修订后的密码确认（密码框、auth 流程） | 后端三条场景已由单元测试 + E2E 验证（§2、§3）；前端密码框交互须用户在 iPhone 上验收。 |
| 前端真机交互（旧版按键栏） | ✅ 已验证（用户真机，按键栏齐全） |

## 6. 已知限制（非缺陷）

- 服务端直连目标设备，要求服务端与设备同局域网；跨网段拨号失败、浏览器收错误提示（`internal/api/terminal.go` 顶部有架构说明）。
- 空闲 10 分钟自动断开；并发上限 10 个会话；终端不经过 Agent 转发。
- 终端只对已配置 SSH 的设备开放，无任意主机拨号入口。
- 密码确认：每次开终端都要重新输一次 SSH 密码，密码不保存；断开/失败后回到密码框重新输入。

## 7. 用户在测试 N1 上重新构建验证（命令，沿用已验证过的）

测试 N1（10.0.0.2，Docker 已装）上执行。Docker daemon 须走飞牛
mihomo 代理（10.0.0.3:7890，systemd drop-in 已配好）；飞牛每日
00:00 睡眠、08:00 唤醒，夜间代理不通，须确认飞牛开机且代理可达
（`curl -s http://10.0.0.3:7890` 或先 `docker pull alpine:3.20`
测通）。

```bash
# 1. 预先拉取三个基础镜像（已验证过的步骤）
docker pull alpine:3.20
docker pull node:20-alpine
docker pull golang:1.22-alpine

# 2. 拉取最新代码并构建（显式传 GOPROXY；Dockerfile 里的 ARG 默认值是否生效待测试 N1 复核）
cd ~/wakehub   # 或代码所在的目录
docker build --build-arg GOPROXY=https://goproxy.cn,direct -t wakehub:0.4.0-dev .

# 3. 运行（密码 admin123，仅测试用）
docker run -d --name=wakehub --restart unless-stopped --network host \
  --cap-add NET_RAW -e WAKEHUB_ADMIN_PASSWORD=admin123 \
  -v ./data:/app/data wakehub:0.4.0-dev

# 4. 打开 http://10.0.0.2:8080，密码 admin123 登录；
#    设备须先配 SSH（设备卡片「···」→编辑→睡眠方式选 SSH→填用户名与密码→保存），
#    再点「终端」，先输一次 SSH 密码，确认能连进 shell；
#    另验收：长按复制、粘贴按钮、上下滑只滚终端、字体、全屏。
#    第二轮移动端修订验收（2026-11-08）：
#    ① 点终端弹键盘时，输入行（提示符）与按键栏不被键盘遮住，键盘收起后终端恢复原高度；
#    ② 顶部提示默认只有一行，点「详情」可展开全文；
#    ③ 长按某行文字（如路径/IP）：按住约 250ms 出现圆环，松手前选中该词、手指附近弹出「复制/全选」气泡，点「复制」即复制，点「全选」再点「复制」复制全部；长按后不自动弹键盘；
#    ④ 按键栏第一排 Ctrl+C、Tab、Esc、粘贴、↑、↓ 更大更好按，第二排有 Ctrl+D、←、→、复制、全屏。
#    第三轮移动端修订验收（2026-11-08，只优化手机端）：
#    ⑤ 手机按键栏只有一排：Ctrl+C、Tab、Esc、粘贴、↑、↓ + “更多”；点“更多”展开 Ctrl+D、←、→、复制、全屏，再点收起；电脑端按键栏仍是原来两排；
#    ⑥ 全屏时按键栏不被 iPhone home indicator 遮住；
#    ⑦ 电脑端在终端内点鼠标右键直接粘贴（http 下走输入框回退）；手机长按气泡里有「粘贴」，点一下即粘贴，长按选词 + 复制不受影响。
#    选择修复轮验收（2026-11-08，手机长按选词 + 拖动扩选 + 电脑右键复制）：
#    ⑧ 手机长按某行文字（如 "Last login: ... from 10.0.0.2" 里的词）：按住约 250ms 出现圆环，400ms 选中手指下的词（不是单个字符），抬指后选区还在、气泡在抬指点出现，点「复制」复制的是选中的词；
#    ⑨ 长按选中后手指不松开拖动：选区跟着手指扩大（可跨行），拖动时终端不滚动，松开后气泡出现，点「复制」复制当前选区；
#    ⑩ 电脑端左键拖选文字后点右键：直接复制选区并提示“已复制到剪贴板”，选区保留，不再弹出粘贴输入框；无选区时点右键仍粘贴（http 下走输入框回退）。
#    气泡改小 + 滚动条可抓验收（2026-11-08）：
#    ⑪ 长按弹出的复制/粘贴/全选气泡明显变小，不再占终端一大块，三个按钮都点得准；
#    ⑫ 终端内容上下拖动滚动跟手、不发滞（多滚几屏回滚区，如 docker ps 输出）；
#    ⑬ 终端右缘有一条固定竖条（轨道），拖它什么都不发生、位置也不动；竖条里一段灰色滑块，手指按住滑块附近上下拖，终端跟着滚动；内容一屏装得下时滑块不出现、轨道还在。
#    键盘弹出白条 + 按键栏缩小验收（2026-11-08）：
#    ⑭ 键盘弹出后，终端最右侧不再有白色细条，拖屏幕右缘什么都不发生、页面不跟着动；终端内容拖动与自定义滑块滚动不受影响；键盘收起后页面恢复正常；
#    ⑮ 手机按键栏明显变矮（主栏一排、展开的第二排都更紧凑），终端多看一两行；按键仍点得准；电脑端按键栏不变。
#    删自定义滚动条 + 按键滚动验收（2026-11-08）：
#    ⑯ 终端右缘不再有固定竖条和滑块；第一排是 Esc、Ctrl+C、上翻、下翻、粘贴、“更多”共 6 个键，点 上翻/下翻 终端内容滚一屏（约八成高度），连续点接着翻，到顶/到底不再动；
#    ⑰ “更多”展开后第二排是 Tab、↑、↓、Ctrl+D、←、→、复制、全屏共 8 个键，Tab、↑、↓ 都能正常发键；电脑端按键栏两排不变；终端内容手指拖动滚动仍跟手；键盘弹出后最右侧仍无白色细条。
#    上翻/下翻点了没效果验收（2026-11-08）：
#    ⑱ 有回滚内容时（如 docker ps 输出多屏），点 下翻 终端内容向下滚约八成屏，连续点接着翻，到底不再动；点 上翻 回到顶部，不再动；
#    ⑲ 内容一屏装得下时点 上翻/下翻 什么都不发生（不报错、不跳动）；电脑端按键栏不变。
#    自查修 bug 验收（2026-11-08）：
#    ⑳ 含中文的行（如 ls 中文文件名、中文目录名）长按选中词：选区正好框住那个词，不偏左、不少选；长按后拖动扩选同样准确；
#    ㉑ 终端滚到顶/到底再往外拖，页面不跟着动；触屏上仍看不到终端原生滚动条；电脑端按键栏不变。
```

## 8. 正式审计与修复后验证（2026-12-06）

用户发审计任务书批准后，三路并行只读审查（后端、前端、Docker/部署/文档），
结论无 P0、P1 四项、P2 十四项、P3 二十九项，全部修完（见 CHANGELOG §13）。
本节只记审计后的验证结果；审查发现的逐条清单与裁决见
`~/workspace/goals/wakehub-network-wake-up-project-build-test-and-deploy/hidden_files/audit-v0.4.0-phase1-adjudication.md`
（工作区外的工作记录，不随仓库发布）。

### 8.1 审计后全量（全部通过）

| 检查 | 结果 |
|---|---|
| `gofmt -l` / `go vet ./...` | 干净，无输出（修前基线与修后重跑各一次） |
| `go test ./...`（15 包） | 全部通过（terminal 35.8s、api 37.4s、auth 24.9s；顶层 Test 函数 249 个） |
| `go test -race ./...`（15 包） | 全部通过（api 373.1s、auth 221.3s、terminal 41.1s） |
| `npm run typecheck` | 通过，无输出 |
| Vitest | **149/149 通过**（13 个测试文件） |
| `npm run build` | 通过，18.55s；TerminalView 分包 352.36 kB（gzip 92.24 kB） |
| `scripts/test-entrypoint.sh` | PASS=42，FAIL=5——5 个 FAIL 是反向验证 R1（×3）+ R2（×2）的预期失败（旧版入口应有的坏行为），与 v0.3.3 报告一致；脚本本身退出码为 1（按设计，FAIL≠0 即非零），不是回归 |
| `bash -n`（install.sh、docker-entrypoint.sh、scripts/*.sh） | 全部通过；`docker-compose.yml` 经 Python YAML 解析通过 |

修前基线（2e7e4e6，2026-12-06 00:53）：gofmt/vet 干净、`go test ./...`
15 包全过、`go test -race ./...` 15 包全过、Vitest 122/122、构建成功。
修后重跑在树静止后做（审查期间三路并发编辑曾污染过一次中间运行：
`TestTerminalHappyPath`、`TestTerminalNoAuthNoDial`、
`TestSessionEchoResizeAndExit` 在半改动的树上失败，重跑即过，不计入基线）。

### 8.2 审计新增回归测试（15 个 Go + 27 个 Vitest，全部通过）

| 测试 | 覆盖 |
|---|---|
| `TestSessionAuthOversizedFirstFrame` | B-P2-2：10MB 合法 auth 首帧，服务端以 close 1009 关闭、不拨号 |
| `TestSessionPongSurvivesBlockedStdin` | B-P2-3：不读 stdin 的壳 + 4MB 粘贴，16 秒内无 `pong_timeout`、resize 仍通、关闭后 goroutine 归零 |
| `TestSessionIdleTimeoutSendsSingleExit` | B-P3-2：空闲超时只收到一条 exit |
| `TestSessionConcurrentFinishNotBlocked` | B-P3-2：写锁被占时，输掉的 finish 1 秒内返回、`OnClose` 恰好 1 次 |
| `TestSessionDialCancelledByRequestContext` | B-P3-4：取消请求 ctx 后拨号立即取消、`Run` 5 秒内返回 |
| `TestSetSSHHostKeyFingerprintFirstWriterWins` + `TestSetSSHHostKeyFingerprintConcurrent` | B-P2-1：第二次保存不覆盖、20 路并发恰好一个胜出、不存在的设备仍报 `ErrDeviceNotFound` |
| `TestAgentScopeCIDRsInvalidSubnet` / `InvalidNetworkCIDR` / `Valid` | B-P3-6：非法 subnet/网络 CIDR 返回错误，合法与空作用域行为不变 |
| `TestDialBudgetRespectsDeadline` | B-P3-5：剩余 500ms/100ms 时预算不超过剩余；已过期返回最小正值；无 deadline 与剩余 20 秒时封顶 10 秒 |
| `TestTerminalDialRereadsDevice` / `TestTerminalDialDeletedDevice` | B-P3-8：改 IP/端口后拨号走新行（旧目标认证 0 次、新目标 1 次）；设备已删则报重读失败、不拨号，且记 `terminal_open_failed` |
| `TestTerminalNoAuthNoDial`（更新） | B-P3-3：无 auth 断开不再记 `terminal_open_failed` |
| `TestSessionSlowClientBackpressure`（T6） | 见 8.3 |
| `TestTerminalConcurrentSessionLimit`（T7） | 见 8.3 |
| Vitest `terminalInput.test.ts`（11 个） | F-01：100KB 切片后解码拼接等于原文、每片 WS 帧 <64KB；中文按码点切、emoji 代理对不拆开 |
| Vitest `terminalOutput.test.ts`（5 个） | F-03：`writeOutputChunk` 正常写返回 ok、写抛错返回 `write-error` 不外抛、非法 base64 返回 `decode-error` |
| Vitest `terminalSelection.test.ts`（+11 个） | F-02：`cellColToCharIndex` 各格、长按选词完整链路 4 个（点“文”第二格选中“中文”、点空格格返回 null、点第二词首字选中第二词、点中文后的 ASCII 词选中 test）；`pointToCell` padding 4 个 |

三项新测试用 `git stash` 在旧代码上验证过区分力：
`TestSessionPongSurvivesBlockedStdin` 在旧代码上以 `pong_timeout` 失败、
`TestSessionIdleTimeoutSendsSingleExit` 在旧代码上收到 2 条 exit、
`TestSessionAuthOversizedFirstFrame` 在旧代码上收不到 1009（收到的是拨号失败的
error 消息）。三项在新代码上均通过。

### 8.3 压力 / 并发测试（全部通过）

- **T6 慢客户端背压**（`TestSessionSlowClientBackpressure`，10.1s 通过，
  race 下 10.4s 通过）：SSH 输出洪泛（8KB 一块不停写）+ 不读的 WS 客户端
  （只读到 ready 就停读）。会话在写超时后以 `closed` 结束（约 10 秒）、
  goroutine 归零。输出路径无队列、同步发送 + 10 秒写超时，服务端没有无限堆积。
- **T7 并发上限**（`TestTerminalConcurrentSessionLimit`，0.34s 通过，
  race 下 3.7s 通过）：20 路并发开会话，默认上限 10——恰好 10 个成功、
  10 个报“已达上限”，无超卖；全部关闭后计数归零，可再开。
- **T1/T2/T3**：核心断言已由 8.2 的回归测试覆盖（2MB 粘贴、10MB 首帧、
  20 路并发指纹）。T5 半开连接 finish 耗时已有单元测试覆盖核心逻辑。
- **T10**：只核对了关机路径 ctx 均带 deadline；Agent 侧 `hub.go:736` 的
  dispatch ctx 未完整追踪——改动只在调用方 deadline 内收紧超时，对任何
  调用方都安全，未再追。

### 8.4 修测试时发现的 flaky（已修，生产代码无问题）

`TestSessionPongSurvivesBlockedStdin` 在全量 `-race` 下失败一次
（`write: broken pipe`，发 WS 消息时服务端已关连接）：根因是测试把 pong
超时压到 600ms，`-race` 全量并行（1.5 核共享 CPU）下调度延迟击穿窗口，
pong 回复晚到即误判——用 3 个 CPU 空转进程复现（3 次里 1 次同款失败）。
修法：超时参数放大到 PingInterval 500ms / PongTimeout 3s /
WatchdogInterval 250ms、等待 16 秒（仍 >5 倍超时，旧实现必在 3 秒内误判）；
放大后 CPU 满载下 `-race -count=3` 全过。生产 pong 超时 90 秒不受影响。

### 8.5 未验证（需测试 N1 / iPhone）

- 验收 ⑳㉑ 复验（F-02 修后中文选词、㉑ 滚到边缘拖动）与 T-01–T-11
  iOS 真机清单（中文选词、滚到边缘拖动、键盘弹收、全屏安全区、http 下
  复制粘贴回退、大输出性能、断线重连、100KB+ 粘贴、组合字符选词、
  横屏/iPad 键盘）。
- N1 清单：裸 compose 命令的实际报错文本（现已无裸命令可触发，按新提示
  复核即可）、install.sh 在 N1 上重跑改端口（Local Agent 是否连上新端口）、
  `make docker-up` 在有 `.env` 的 N1 上是否按模式 1 启动双服务、entrypoint
  SIGTERM 退出 0 后 `docker stop` / compose restart 的实际表现、升级全流程
  与回滚流程（按修正后的步骤走一遍）、Dockerfile 多架构构建与 GOPROXY
  ARG 默认值是否生效（TEST-REPORT §7 的说法已改为“待复核”，不再写成定论）。
- S-01：xterm buffer 里组合字符/ZWJ 的真实存法（F-04 待验证后再定）。
- S-02：F-03 的 50MB 抛错路径（jsdom 跑不出，建议后端压测 + 真机 cat 大文件）。
- S-03：F-01 精确临界值（理论约 49132 字节 UTF-8），前后端联调逐档加大粘贴确认。
- S-04：F-06 时序复现（mock WebSocket 旧 socket 在新 connect() 后触发
  onclose/onmessage(exit)；组件状态机部分目前只有 typecheck + build 覆盖）。
- S-05：F-05 边缘误差（真机点最右列/最下列确认选格）。

### 8.6 审查中的误报订正

- 审查中途曾认定“`.env.example` 自带能通过启动校验的公开凭证”为 P1，
  已撤回：`<redacted>` 是工具输出对密钥类赋值做的显示打码，并非文件内容；
  文件真实内容是标准占位值，会被 `Validate()` 拒绝启动。
- 文档路称“`docs/api.md` 缺 6 个端点”是误报：该路数的是小节标题（45 个），
  6 个端点都在合并标题里（网络三合一、Agent 网络二合一、disable/enable、
  subnets 增删、pause/resume）。主 agent 用 comm 双向比对核实：api.md
  提到 51 个端点，router.go 除 SPA 回退外 51 条 API 路由，两边差集均为 0。

## 9. 全站走查后修复验证（2026-12-06）

用户在公网部署全站走查确认 7 项问题，全部修完（见 CHANGELOG §14）：
后端 3 项（输错密码、PC 检测、关闭标成功）+ 前端 4 项（About 版本、
页脚版本、扫描反馈、日志操作者列）+ 主 agent 补的日志筛选终端动作。

### 9.1 后端新增回归测试（4 个，全部通过）

| 测试 | 覆盖 |
|---|---|
| `TestSessionAuthWrongPasswordErrorPrompt`（terminal） | 密码错误时 error 帧 5 秒内到达客户端、随后 5 秒内连接关闭。反向验证：拨号人为拖 6 秒时测试如期失败（6.01s）。**注意**：进程内测试服务器拒错是瞬时的，这个测试量不到真机 PAM 延迟；真机定因见下 `TestDialSSHStalledAuthTimesOut` |
| `TestDialSSHStalledAuthTimesOut`（sleep，主 agent 补） | **订正后端路初版结论**：`ClientConfig.Timeout` 只管 TCP 拨号（x/crypto v0.28.0 源码：只在 `ssh.Dial` 里用 `net.DialTimeout`，`NewClientConn` 全程不设 deadline），`DialSSH` 自己拨号、不走 `ssh.Dial`，旧 `Timeout` 字段是死的，`dialCtx` 也只约束 `DialContext`——认证（PAM 失败延迟 + keyboard-interactive 重试）在真机上无上限。修法：握手前按 `dialCtx` 的 deadline 给连接设 deadline、成功后清掉。测试让服务器认证回调先睡 20 秒、调用方预算 3 秒：修好后 3.00 秒以 i/o timeout 失败；反向验证（stash 掉修复）旧代码 20.02 秒才返回且竟成功 |
| `TestTerminalCloseAction`（api） | 关闭审计动作映射表：closed/ssh_closed → terminal_close；pong_timeout/idle_timeout/error → terminal_close_failed。反向验证：映射临时改回全 terminal_close 时测试如期失败 |
| `TestTerminalCloseFailedAuditResult`（api） | terminal_close_failed 走既有 `_failed` 派生与 result 筛选：result=failed 只含新动作（result=failed），result=success 只含 terminal_close |

### 9.2 前端新增回归测试（5 个，全部通过）

| 测试 | 覆盖 |
|---|---|
| `scan.test.ts`（4 个，新建） | `loadRecent` 成功记 `recentRefreshedAt`、进行中 `recentLoading` 为真、并发调用合并为一次、失败保留旧值且置 error |
| `serverHealth.test.ts`（+1 个） | 健康轮询成功记 `version`、失败清 `version`、reset 清 `version` |

其余前端改动（About 动态版本、页脚版本、日志行内操作者、终端取消连接按钮）为模板/组件内改动，无组件测试基建（F-14 已记），以 `vue-tsc` + 构建验证；取消按钮与中文选词等手势行为仍需 N1 + iPhone 真机复验。

### 9.3 离线 PC 检测 30 秒+：代码定因结论（未修）

逐段上限（代码实测，非猜测）：

| 一段 | 上限 | 依据 |
|---|---|---|
| 前端 `check()` | 单次 fetch，无重试；`refreshAll` 有重入 guard | `devices.ts` check()/refreshAll() |
| 服务端 `handleCheckDevice` | `TaskTimeout` 默认 15 秒（`WAKEHUB_SERVER_TASK_TIMEOUT` 可覆盖，部署未改则为 15 秒） | `router.go:1494`、`config.go:142` |
| `hub.Dispatch` | 同上 15 秒 ctx；WS 写限 5 秒 | `hub.go:606` select、`hub.go:32` writeDeadline |
| Agent 任务执行 | 10 秒（`WAKEHUB_AGENT_TASK_TIMEOUT`） | `client.go:364` taskCtx |
| Agent 单方法检测 | ping 2.5 秒 / TCP 2 秒 / ARP 3 秒（单方法，不叠加） | `status.go:79,100,175` |
| Agent 并发 | 上限 8，超限立即回 `agent busy`，不排队 | `client.go:41,357` |
| DB 写 | 每段 `busy_timeout` 5 秒；本路径 3 段写（`UpdateDeviceStatus` ×2 + `recordAudit`） | `repository.go:195`、`router.go:1494` |

单次检测按理不超过 15 秒；能超过的唯一代码路径是三段 DB 写在锁竞争下
叠满（病态求和正好 30 秒），但无证据表明三段都顶满。已排除：前端重试/
重入、Agent 侧检测超时叠加、任务排队、派发 ctx 未传导。

**真机计时复现方法（在测试 N1 上做，沙箱连不上局域网）：**

```bash
# 1. 先确认部署的超时是不是默认值（容器内执行）
docker exec wakehub printenv WAKEHUB_SERVER_TASK_TIMEOUT WAKEHUB_AGENT_TASK_TIMEOUT
# 预期：均为空（走默认 15s / 10s）。若有值且 ≥30s，即为成因。

# 2. 直接计时调检测接口（取一次登录后的 Cookie；PC 的设备 id 见 /api/v1/devices）
time curl -s -X POST -b /tmp/wk-cookie.txt \
  -H 'Content-Type: application/json' -d '{"auto":false}' \
  http://10.0.0.2:8086/api/v1/devices/<PC-id>/check
# 看总耗时与返回：15 秒整返回 502 “Agent 任务执行超时”= 派发顶满；
# 30 秒+ 才返回 = 另有等待（贴出耗时与 code 再定因）。

# 3. 同一时段看审计：/logs 里找同一时间的 device_check / device_check_failed，
# 对照 created_at，确认服务端侧实际耗时；并看 Agent 容器日志有无
# “agent busy”或任务超时记录。
```

### 9.4 未覆盖

- 异常关闭（pong_timeout / idle_timeout）的端到端审计断言：handler 用默认
  超时（空闲 10 分钟 / pong 90 秒），无超时注入口，无法在测试里快速驱动
  一次真实异常关闭不断言。映射函数 `terminalCloseAction` 即 handler 选
  动作的唯一位置（表测试覆盖），另有 `TestTerminalHappyPath` 断言正常关闭
  仍记 `terminal_close`。

### 9.5 复验中的并行抖动（沙箱 1.5 核，已定性为测试侧抖动）

- 全量 `go test ./...` 连续两轮里 `internal/api` 各 FAIL 一次（伴随
  `[Audit] 写入审计日志失败 terminal_close: sql: database is closed`），
  第二轮另有 `TestSessionEchoResizeAndExit` “应起 1 个 shell，got 0”
  （0.01 秒即失败）；单包重跑与 `-race` 全量均全过，api + terminal
  两包合跑也全过。定性：全量并行下 1.5 核调度抖动，与 §1 记过的
  api 并行抖动同一模式，生产代码未动。
- 顺带把 `TestSessionEchoResizeAndExit` 里 ready 后立即断言 shell 数
  的零等待改成 5 秒轮询（起不来照样失败）：ready 到达时服务器侧
  shell 计数可能还没加，抖动窗口就在这里。改完后全量重跑 15 包全过。

### 9.6 线上实测（2026-12-06 10:48–11:00，云浏览器，部署已重建为 cfe6f06）

- 输错密码：故意错密码连 armbian，**约 4.5 秒**出现“SSH 密码错误，请检查后重新输入”（旧版 15 秒+）；连接中的“取消连接”按钮存在且有效。
- 离线 PC 检测：**2.7 秒**出结果“离线（ICMP Ping 无响应）”，远低于 15 秒上限——10:06 的 30 秒+ 应为当时偶发卡顿，非代码 bug。
- 其余修复点均在线可见：About 显示 v0.4.0-dev（旧版写死 v0.3.3）、扫描空态带“最近刷新”时间、日志行有操作者列、页脚版本全页显示。
- 日志总数：接口 `total: 130`（早上 124 条，+6，其中 5 条为本次检查产生），无丢失；检查中看到的“32 条”是页面加载瞬间的过期数字，与侧栏闪 `0 / 0` 同类加载滞后。
### 9.7 终端滚动条漏藏修复（2026-12-06 12:15，用户 iPhone 真机反馈后）

- 用户拖动终端时右缘两条竖条几乎每次都被触发，拖动扩选没法用。定因（读 xterm 源码）：长条是 xterm 自带的自定义滚动条滑块（`.scrollbar > .slider`），藏原生滚动条的 CSS 对它无效；最右侧细条是页面滚动指示条，`overscroll-behavior: contain` 写在了错的元素上（应写在 `overflow-y: scroll` 的 `.xterm-viewport` 上）。修法仅 CSS（`TerminalView.vue`）：触屏下藏掉自定义 `.scrollbar`、藏掉 `.xterm-viewport` 原生滚动条、两边都加 `overscroll-behavior: contain`；电脑端不受影响。
- 本地验证：typecheck 干净、Vitest 154/154、构建通过；构建产物 CSS 中确认三条新规则都在（`xterm-viewport::-webkit-scrollbar`、`.scrollbar{display:none}`、`.xterm-viewport{overscroll-behavior:contain}`）。
- 待用户 N1 重建后 iPhone 真机复验：拖动时两条竖条是否消失、正常滚动与长按拖动扩选是否正常。

- **2026-12-06 12:30 录屏复验（用户重建 cf71db8 后，12 秒）**：逐帧分析：键盘弹起后右缘竖条仍在（x≈709–713，约 460px 长，随滚动移动）；2.5 秒处一条竖条横贯终端框、按键栏、标签栏、键盘区——xterm 滑块不可能伸出终端框，证实剩下的条是页面滚动指示条；顶栏被顶出半截，页面本身在滚。定因：上一轮键盘弹起修复漏了 `.app-shell` 的 `min-h-screen`（100vh）与文档流里的 `.app-footer`，文档仍比可视区高。补修：kb-open 下壳下限归零、页脚不占位、文档滚动锁死（仅 CSS）。本地验证：typecheck 干净、Vitest 154/154、构建通过；构建产物 CSS 中确认三条新规则都在。待用户 N1 重建后再次录屏复验。

- **2026-12-06 13:18 录屏复验（用户重建 0751a12 后，20 秒，40 帧逐帧测量）**：键盘弹起后拖动，右缘 x≈709–713 竖条已消失——0751a12 的页面锁在键盘弹起时生效；键盘收起时拖动（t=0.5–2.5 秒），竖条仍在（y≈190–1450，横贯终端框、按键栏、标签栏，证实是页面指示条）。定因：锁只绑键盘弹起，收起时文档仍比可视区高约 113px。修法：锁改挂终端路由挂载期（新类 `terminal-locked`）。本地验证：typecheck 干净、Vitest 154/154、构建通过；构建产物 CSS 中确认三条新规则都在。待用户 N1 重建后再次录屏复验（重点：键盘收起时拖动）。

- **2026-12-06 13:26 录屏复验（用户重建 7294972 后，60 秒，120 帧逐帧测量）**：键盘收起时拖动（t=0–8 秒、52–55.5 秒）右缘竖条已消失——`terminal-locked` 生效；键盘弹起时拖动，竖条间歇出现（x≈709–713，y≈114–820），顶栏跟着滑出、松手弹回——定因为 iOS 橡皮筋回弹（可视区 560px < 布局区 852px），非文档滚动。修法：`overscroll-behavior` 一律改 `none`（终端 viewport、scrollable-element、文档层）。本地验证：typecheck 干净、Vitest 154/154、构建通过；构建产物 CSS 中确认新规则都在、旧 `contain` 已清零。待用户 N1 重建后再次录屏复验（重点：键盘弹起时拖到顶/到底）。

- **2026-12-06 13:36 录屏复验（用户重建 c62bf9f 后，55 秒，111 帧逐帧测量）**：键盘收起/输入框未聚焦时拖动（t=0–5.5 秒、7.5–14 秒、50–53.5 秒）右缘竖条已消失——`terminal-locked` 生效；键盘弹起时拖动，竖条仍间歇出现（x≈709–713，y≈114–820），顶栏跟着滑出又回来；t=6–7 秒（输入框刚聚焦、键盘收起态）出现一次横贯全屏的竖条（y≈183–1450，长约 1267px）。结论：`overscroll-behavior: none` 没拦住键盘弹起时的拖动——它是 iOS 可视区平移（`visualViewport.offsetTop`），浏览器层的手势，不是 CSS 滚动串联；`interactive-widget=resizes-content` 的 meta 早已写在 `index.html`，iOS Safari 不认（WebKit bug 259770），走不通。修法（JS）：终端框上单独挂非 passive `touchmove` 监听（`onEdgeGuardTouchMove`），只在回滚到顶/到底后再往外拖时 `preventDefault`；边界判定抽成纯函数 `shouldBlockEdgeDrag`（`web/src/utils/terminalEdgeGuard.ts`），用 buffer 状态（`viewportY/length/rows`）判定，不读 DOM。另：本轮读 xterm 6.0.0 源码（`src/browser/Viewport.ts`）纠正旧结论——`.xterm-viewport` 只是外层容器（本身不滚；89d0e4a 已证实改它 `scrollTop` 是空操作），真正滚动的是它里面的 `.xterm-scrollable-element`（滚动位置在 buffer 的 `ydisp` 里）；第一版守卫曾写成读 `.xterm-viewport` 的 `scrollTop`，自查发现它恒为 0、会把所有拖动都拦死，已在推送前改成 buffer 版。本地验证：typecheck 干净、Vitest 161/161（15 文件，新增 7 个边界判定测试）、构建通过；构建产物 JS 中确认守卫已打进 TerminalView chunk。待用户 N1 重建后再次录屏复验（重点：键盘弹起时拖到顶/到底、拖动是否还顺滑、长按选词是否正常）。

- **2026-12-06 14:05 录屏复验（用户重建 899b2bb 后新录，31 秒，64 帧逐帧测量，终端区分键盘区竖条后单独量终端区）**：键盘收起时拖动（t=0–6.5 秒、21–23 秒）右缘竖条已消失；键盘弹起时拖动（t≈24.5–29.5 秒），终端区竖条仍在（x≈709–713，y 从 114 移到 349 再回 114，跟着拖动走），顶栏跟着滑出（t≈25.5–27 秒、28.5–29.5 秒顶栏消失）；键盘收起后顶栏仍未回来（t=30–31.5 秒，`offsetTop` 卡住，WebKit bug 297779）。结论：边界守卫的 `preventDefault` 没拦住——iOS 可视区平移是浏览器层的手势，不认页面的 `touchmove` `preventDefault`（与 CSS 拦不住是同一层原因）。部署已核对无误（线上 TerminalView chunk 哈希 = 本地 899b2bb 构建），不是没装上。剩下的路只有一条：`touch-action: none` 让浏览器根本不启动平移手势、滚动全由 JS 接管（`term.scrollLines`），但原生滚动的惯性就没了，拖起来会变生硬，且长按选词要另作区分；改动不小、本地测不了。等用户定夺：试这一条，还是就此打住（只剩键盘弹起时拖动出竖条 + 顶栏滑动，松手即回；键盘收起时已全好）。

- **2026-12-06 14:10 定夺：就此打住（用户让助手定夺，助手决定停）**：不再试 `touch-action: none`。理由：竖条只在键盘弹起时拖动出现、松手即回，终端本身（滚动、输入、长按选词）都正常；键盘收起时已全好。剩下的路子要拿滚动手感去换——JS 接管滚动会丢掉原生滚动的惯性，拖起来变生硬，而滚动是天天用的东西，拿它换一个只在拖动时出现的竖条不值；且改动不小、本地测不了，又要一轮重建 + 录屏，回报不确定。五轮修好的部分保留：xterm 自定义滑块已藏、页面已锁死、键盘收起时拖动已无竖条；边界守卫（`899b2bb`）留着——它在回滚边界拦手势是无害的（到顶/到底时本来就没内容可滚），不值得为删它再重建一次。终端保持当前部署（`899b2bb` + 文档 `94124a1`）继续用。
- **2026-12-06 14:37 GPT 任务书第一阶段 A/B 实验（用户批准开工，只做第一阶段）**：用户把问题说明拿去问 GPT，GPT 回了一份五阶段任务书；助手先对着当前代码核过前提（`.terminal-box` 确为 `touch-action: pan-y`，vv 监听与 debounce 清理都对），评估后建议只先做第一阶段（最小 CSS 实验，不直接上 JS 滚动；A、B 都无效就停），用户批准。实现按助手提议改了两处：① A、B 不分两次重建，一次构建用 URL 参数切换（`?touch=a` 走 A 方案 `pan-x pinch-zoom`、`?touch=b` 走 B 方案 `none`，无参数仍是现行 `pan-y`）；② `?vv=1` 显示 visualViewport 调试条（实时 `offsetTop`/高度/键盘状态/当前方案，100ms 刷新，`top` 跟着 `offsetTop` 走贴在可视区顶边，`pointer-events: none` 不挡手势），否则录屏里看不到任务书要求记录的 offsetTop/height 数。新增 `web/src/utils/touchExperiment.ts`（参数解析 + 调试条文案，纯函数）及测试 11 个；TerminalView 接线（类绑定 + 调试条 + 100ms 刷新定时器，卸载时清掉）。本地验证：typecheck 干净、Vitest 172/172（16 文件，新增 11 个）、构建通过，产物 CSS 含 `touch-action:pan-x pinch-zoom` 与 `touch-action:none`。注意：A/B 下浏览器不再接管垂直手势，终端原生滚动随之停掉——这是实验要验证的（只看竖条与顶栏是否还动，不要求内容能滚），不是 bug。待用户 iPhone 真机分别测基线（`?vv=1`）、A、B 三组，记录每组的竖条、顶栏、`top=` 读数。
- **2026-12-06 14:47 录屏 vid7（26.5 秒，53 帧逐帧测量）**：用户发来录屏，但未带参数——53 帧里调试条一次都没出现，测的是新构建的默认 `pan-y` 基线，不是 A/B。重建本身已证实成功（线上新 chunk 含实验代码、旧 chunk 已不存在）。基线结果与旧版一致：键盘弹起时拖动仍出页面指示条（x≈710–712，t=12–14 秒 y≈114–548，t=24 秒 y≈322–741），页面整体平移；键盘收起后顶栏恢复，未见 offsetTop 卡住。测量纠正：逐帧扫描须把键盘右缘（y≈981–1501，键盘弹起即有）与页面指示条分开量，前者是误报。待用户用三条链接（基线/A/B）重测。
- **2026-12-06 15:03 第一阶段 A/B 实验结论：A、B 均无效，按任务书规则停表、不做第二阶段 JS 滚动（三段录屏逐帧复验）**：基线（vid8b，`touch=—`，19.5 秒）：拖动时页面平移 `top=429`（t=5.5 秒，顶栏完全滑出、底栏露出），指示条随拖动移动（y 247–681 → 349–768）。A（vid8a，`touch=A`，23.9 秒）：`top=380`（t=15.0 秒，顶栏滑出、底栏露出），t=21.0 秒更有一次严重平移（顶栏与调试条都滑出屏外、留出大片空白）；但也有 `top=0` 的时段（t=12.0–14.0、20.5）。B（vid8c，`touch=B`，27.8 秒）：`top=300`（t≈16.77 秒，瞬态、0.5 秒内弹回 0），另有约 6 秒连续拖动 `top=0` 无平移（t=9.43–15.73）。三组共同点：指示条在键盘弹起拖动时都出现，且**指示条与平移可分离**——`top=0` 时指示条仍在（A 的 t=12.0–14.0、B 的 t=15.0–15.5），说明指示条是 iOS 在拖动时画出的文档滚动指示（文档比可视区高），touch-action 管不住它；平移也未被根除，只是频率大降（基线约 70% 的拖动时间在平移，A 约 15%、B 约 7%）。结论：A、B 均未达到验收标准（平移、竖条、顶栏滑出三项须全无），按任务书第一阶段决策规则停表，不做第二阶段 JS 滚动。残留平移的触发点未定（可能起于终端框外的拖动，或键盘弹起时的可视区平移手势本身就不受 touch-action 管辖），不再追。另：平移瞬间调试条读数 `h=in`、`kb=关` 是 Safari 在手势中途上报视口值的瞬态假象（键盘实际仍开着），不是 visualViewport.ts 的 bug（其监听与清理已核对无误）。实验代码（touchExperiment.ts、`?touch=`/`?vv=1`）无参数时行为与现行一致，留着不动，不值得为删它再重建；终端保持当前部署（`1305d91`）继续用。

## 10. 最终冻结前审查验证（2026-12-06）

用户 15:09 下达最终冻结前审查任务书；四路并行复查 + 全量测试重跑。
本节只记录本轮（修复后）的实测结果；修复前的本轮执行记录见 §10.4；
历史结果见 §10.5 对照；沙箱未验证项见 §10.6。原始日志：
`/tmp/final-audit/go-test-race-postfix2.log`（race 全量）、
`/tmp/final-audit/test-results.md`（修复前执行记录）。

### 10.1 本轮全量测试（修复后，全部通过）

| # | 命令 | 结果 |
|---|---|---|
| 1 | `gofmt -l .` | 通过，输出为空，退出码 0 |
| 2 | `go vet ./...` | 通过，无告警，退出码 0 |
| 3 | `go test -count=1 ./...` | 通过，15 个含测试包全 ok，约 57 秒 |
| 4 | `go test -race -count=1 ./...` | 通过，15/15 包全 ok，**0 处 DATA RACE**，总耗时 5m9.0s（api 包 304.2s、terminal 包 39.0s） |
| 5 | `cd web && npm ci` | 通过，160 packages |
| 6 | `npm run typecheck` | 通过（vue-tsc --noEmit），退出码 0 |
| 7 | `npm test` | 通过，**16 文件 / 182 测试全过**（修复前 172，新增 10 个选词回归测试） |
| 8 | `npm run build` | 通过，5.08s；TerminalView chunk `TerminalView-C35ayH_1.js`（354.04 kB，sha256 `945cade2…1beca`），实验代码仍编入产物，无参数时 `touch-action` 为 `pan-y` |

Go 顶层测试共 **255** 个（修复前 253，新增 2 个回环回归测试），
17 个包（15 个含测试，另 2 个 `cmd/*` 无测试文件）。

### 10.2 新增回归测试（本轮，全部通过）

| 测试 | 覆盖 |
|---|---|
| `TestLoopbackAutoApproveRequiresDirectLoopback`（agent） | 入网 token + ClientIP 看似回环（XFF 伪造情形）但非直连回环时走 pending、不自动批准；直连回环时自动批准。反向验证：条件改回恒真时测试如期失败 |
| `TestLoopbackAutoApproveRequiresDirectConnection`（api） | 握手层：可信代理 + XFF 伪造成 127.0.0.1 时走 pending（首条消息 `registration_pending`、详情状态 `pending`）；不带 XFF 的直连回环自动批准（首条消息 `registration_approved` 且带 `wha_` token） |
| `terminalSelection.test.ts`（+10 个） | 组合字符（`e`+`◌́`）、ZWJ Emoji（👨‍👩‍👧）、VS16（❤️）、多组合音标叠加：两方向换算 + 2 个完整链路（点 `t` 选中 `test`）。反向验证：删掉 `getChars` 分支后 10 个新测试如期失败、38 个旧测试仍过 |
| `TestAgentManagementAPI` 轮询 5s → 15s（api，测试稳定性） | 吊销后状态回落的轮询窗口放宽；修后 race 全量中 api 包通过 |
| `TestSessionClosedClientFails` 等 error 消息 10s → 30s（terminal，测试稳定性） | 同上；修后 race 全量中 terminal 包通过 |

### 10.3 脚本类修复的验证（沙箱实测，无 Docker）

- **`backup.sh` 备份/恢复（宿主机文件形态，端到端实测）**：建 SQLite 测试库 + `.env` + `.secret_key` / `.enroll_token`，备份包内含四项（库、`.env`、两个密钥文件）；无 `--include-secrets` 恢复时数据库恢复、密钥文件不恢复并有提示、`.env` 不恢复；带 `--include-secrets` 恢复时密钥文件恢复、内容一致、权限 0600；无密钥文件时备份正常（包内只有库 + `.env`）。
- **`docker_helper_image` 回落（桩 docker，三种情形）**：无容器 + 本地有 `wakehub:0.4.0-dev` 镜像 → 回落该镜像；无容器 + 本地无镜像 → 返回 1；有 `wakehub-server` 容器 → 仍取容器镜像。命名卷形态的密钥拷出/写回与 `write_db_to_volume` 同模式，沙箱无 Docker 未实测、只做代码核对。
- **`install.sh` 模式 2 保留 Agent 变量（桩 docker + 喂 stdin，前后对照）**：原版模式 2 写出的 `.env` 无 Agent 变量（复现缺陷）；修后 6 个全保留（`WAKEHUB_AGENT_TOKEN/ID/NAME/SUBNET`、`WAKEHUB_SERVER_WS_URL`、`WAKEHUB_AGENT_ALLOW_INSECURE_WS`）；全新模式 2 安装仍不写 Agent 变量（与原来一致）。

### 10.4 修复前本轮执行记录（2026-12-06 15:11–15:25，HEAD `f13e788`）

| 命令 | 结果 |
|---|---|
| `gofmt -l .` / `go vet ./...` | 均通过 |
| `go test ./...`（首轮） | 通过，15 包全 ok，约 49.5s |
| `go test -count=1 -v ./...`（补充计数轮） | 252 PASS / 1 FAIL：`TestAgentManagementAPI`（`agents_test.go:149`，5s 轮询超时）；同测试隔离 3/3 通过、整包复跑 1/1 通过，定性为偶发时序失败 |
| `go test -race -count=1 ./...` | 整体退出码 1，唯一失败为同一测试同一行；其余 14 包全过，**0 处 DATA RACE**；总耗时 5m41.9s（api 包 336.958s） |
| `npm ci` / `typecheck` / `npm test` / `npm run build` | 均通过；Vitest 172/172、16 文件；TerminalView chunk `TerminalView-DgVEpyA2.js`（sha256 `653d7dc6…04cf6`） |
| `docker compose config` | **未验证**——沙箱无 docker 命令（退出码 127），静态校验也未执行 |

### 10.5 与历史结果的对照

| 项目 | 历史 | 本轮（修复后） | 结论 |
|---|---|---|---|
| Go 测试总数 | 253 | **255**（新增 2 个回环回归测试） | 增加 2 个 ✅ |
| Go 包数 | 15 个含测试包 | 15 个含测试包（共 17 个包） | 一致 ✅ |
| 前端 Vitest | 172/172、16 文件 | **182/182、16 文件**（新增 10 个选词回归测试） | 增加 10 个 ✅ |
| race | 历史未单独列出本轮对照值 | **15/15 包通过，0 DATA RACE**，5m9.0s | 本轮实测 ✅ |
| 构建产物 | 历史称线上 chunk 含实验代码 | 本轮构建 TerminalView chunk 含三档 touch-action 与 `touch=`/`visualViewport`，无参数时为 `pan-y` | 一致 ✅ |
| `TestAgentManagementAPI` | 历史报告中通过 | 修复前本轮偶发失败 1 次（5s 轮询超时），放宽至 15s 后 race 全量通过 | 修复后通过 ✅ |
| `TestSessionClosedClientFails` | 历史报告中通过 | 修复后首轮 race 偶发超时 1 次（10.01s），放宽至 30s 后 race 全量通过 | 修复后通过 ✅ |

### 10.6 未验证（沙箱环境所限，一律标注未验证）

- `docker compose config`：docker 命令不存在（退出码 127），静态校验未执行。
- Docker 实际构建与启动：未验证。
- 真实 SSH 协议 E2E：未验证。
- Docker 部署、备份恢复（命名卷形态）、数据库迁移：未验证。
- 局域网/N1 真机、iPhone 真机：未验证（按既有流程，用户在测试 N1 上重建后复验）。

### 10.7 偶发失败与日志噪音记录（非缺陷，仅记录）

- 修复后首轮 race 执行（`go-test-race-postfix.log`）中 `TestSessionClosedClientFails` 偶发失败 1 次（10.01s 超时、未收到任何输出）；隔离跑非 race 0.00s、race 0.01s 均通过，定性为全套件 race 负载下消息投递延迟，已放宽至 30s；第二轮 race 全量 15/15 通过。
- 多个 Go 测试日志中出现 `[Audit] 写入审计日志失败 … sql: database is closed`（teardown 时异步审计写入撞上已关闭的 DB），均出现在已通过的测试中，属日志噪音，不影响结果；首轮 `go test ./...` 日志中为 0 次（输出缓冲/时序差异）。
- `devices.test.ts:235` 的 `Error: boom` 堆栈是预期内 stderr（该用例主动触发失败以验证容错路径），不是测试失败。

## 11. 全功能核查与侧栏计数修复（2026-12-06 16:19–16:23，云端浏览器）

用户重建到 `277cf5d` 后要求逐项核查全部功能再冻结。云端浏览器全功能核查 9 项：8 项与预期一致，1 项真实缺陷（F-16，侧栏 Agent 计数卡住，已修，见 §11.2）。未实际点击唤醒/睡眠（会改变真实设备状态）；终端 SSH 连接未输密码（由用户 iPhone 真机复验）；未发起新扫描。

### 11.1 核查结果（逐项）

- **仪表盘**：设备总数 3（在线 2、离线 1、未知 0），Agent 节点 1（在线 1），运行 6 分钟（16:23 时 9 分钟），最近操作 6 条（`agent_connect` 16:13:40、`terminal_close_failed` ×3 15:00 前后、`terminal_open` ×2），“即将执行的任务：暂无已启用的定时任务”；数字与设备页、节点页一致。PC 卡片加载时短暂显示“刷新中…”（自动刷新状态）。
- **设备**：3 台，均已启用、均属 Local Agent 与默认网络，WOL 端口均为 9。PC（10.0.0.29，MAC 00:E0:97:24:C8:D7，电脑，离线，ICMP Ping 无响应）；armbian（10.0.0.2，MAC C2:80:D5:FA:4F:D9，服务器，在线）；LAN-3（10.0.0.3，MAC 8C:32:23:54:86:A2，电脑，在线）。三台编辑视图均已打开核对并以“取消”关闭、未作修改（广播 255.255.255.255、Ping 检测、TCP 检测端口 22、SSH 关机；PC 目标 Windows/SSH 用户 sg，armbian 目标 Linux/SSH 用户 root，LAN-3 目标 Linux/SSH 用户 sg 且“使用 sudo 执行关机命令”已勾选）。离线 PC“检测”已执行：5 秒内完成，仍离线（ICMP Ping 无响应），记入日志 `device_check`（成功，16:22:50），日志总数由 181 变 182。每台设备行均有“唤醒”和“睡眠”按钮（均存在，未点击）。
- **节点**：Local Agent（agent-local）在线，127.0.0.1，linux/arm64，0.4.0-dev，上报网段 10.0.0.0/24，最后心跳 16:23:10（观测时仅数秒前），扫描白名单 10.0.0.0/24，管理网络未分配；控件有重新签发 Token、吊销 Token、禁用、删除、“+ 预签发 Agent”；无待审批 Agent。
- **日志**：总数 182 条，第 1/4 页，50 条/页（可选 20/50/100/200）。操作类型填 `terminal_open` 筛选：61 条（第 1/2 页），逐条核对全部是 `terminal_open`、成功、操作者 admin；操作者填 `admin` 筛选：150 条（第 1/3 页），其余 32 条为 agent-local 等非 admin 操作者；筛选已清空。datalist 按 DOM/源码确认存在：`LogsView-Bp0fE_k_.js` 中有 `id="log-actions"` 的 datalist，输入框设 `list="log-actions"`，选项来自 `logs-BaHQMfo7.js` 的常量列表（39 个动作名，含 terminal_open/terminal_open_failed/terminal_close/terminal_close_failed）；视觉上输入 `terminal_` 时仍不弹出建议（与上次一致，属无头浏览器的常见渲染表现，iPhone 真机 11:55 已验证可弹出，待用户本次重建后 iPhone 再确认）。
- **设置**：服务端 v0.4.0-dev，服务 ok，数据库 ok，已运行 8 分钟，3 台设备 · 1 个 Agent（1 在线）；账号 admin，会话签发 2026/12/06 10:02:51、过期 2026/12/07 10:02:51（24 小时固定有效期）；外观深色主题；数据备份注明“由服务器本机 scripts/backup.sh 执行；v0.2.0 不提供网页端备份下载接口”；关于为 WakeHub v0.4.0-dev。注意：设置页不存在 WOL 端口、唤醒间隔、重试次数、通知开关、任务超时这些全局项（已滚动到底部确认）；WOL 端口 9 只存在于每台设备的编辑对话框里。修改密码表单存在，未触碰。
- **扫描页**：正常加载，执行节点下拉显示 Local Agent（在线），目标网段待填，“开始扫描”按钮存在（未点击）；“最近扫描任务”显示“暂无扫描记录。最近刷新：2026/12/06 16:20:17”。
- **定时任务页**：正常加载，显示“暂无定时任务”，仅有“+ 新建任务”按钮和说明文字。
- **终端页（armbian）**：正常加载，状态“已断开”，提示“请输入 armbian 的 SSH 密码以打开终端（每次连接都要输一次，密码不保存）”，密码输入框与“连接终端”按钮存在（未输入密码时禁用）；底部按钮栏已渲染（Ctrl+C、Tab、Esc、粘贴、方向键、Ctrl+D、复制、全屏；未连接时除“复制”“全屏”外其余禁用）。
- **侧栏 Agent 计数（F-16，唯一缺陷）**：不是“慢”，是卡住，且按整页加载、而非按页面区分。仪表盘 1/1、设备 1/1、节点 1/1、扫描 1/1、任务 1/1、日志（页内跳转）1/1；日志（整页加载）0/0（3 秒与再等 5 秒后均为 0/0）；设置三次整页加载均为 0/0；终端页加载约 7 分钟仍 0/0、从未变回 1/1。机制与代码吻合：侧栏显示 `onlineCount()/items.length`，Agent 列表只在应用挂载时加载一次，60 秒健康轮询只在“服务由故障恢复”时才重载，平时不刷新。

### 11.2 F-16 修复与验证

- **根因**（见 CHANGELOG §17）：`App.vue` 的 `onMounted` 只在 `auth.me` 当时已就绪才调 `agents.load()`，而 `auth.me` 由路由守卫的 `restore()` 异步填充，挂载时通常还没回来；`auth.me` 的 watcher 只启停轮询、不拉列表；健康轮询只在恢复时重拉。修法：把 `agents.load()` 移进 `auth.me` 的 watcher（`me` 变真时拉一次，`immediate: true` 覆盖已就绪的情况），删掉 `onMounted` 里的调用。
- **验证**：typecheck 干净、Vitest 182/182、构建通过（新 TerminalView chunk `TerminalView-DZrwYIRU.js`）。线上复验待用户重建后由云端浏览器逐页核对侧栏计数（整页加载各页均应为 1/1）。组件级回归测试未加（需新增测试依赖，冻结前不动；线上复验即回归验证）。

## 12. 冻结确认：云端复核与 iPhone 真机复验（2026-12-06）

### 12.1 云端复核（16:28–16:30，用户重建到 bd70cff 后）

- 新 TerminalView chunk `TerminalView-DZrwYIRU.js` 在跑，容器启动约 45 秒。
- 8 个页面整页加载，侧栏 Agent 计数全为 1/1（F-16 确认修好）。
- 设备 3 台、Agent 在线（心跳 16:29:24），日志 183 条（新增 16:28:24 的 `agent_connect`）。

### 12.2 iPhone 真机复验（23:02–23:27，用户 iPhone）

- **日志联想**：日志筛选框输 `terminal_`，联想建议正常弹出（datalist，39 个动作名）。
- **终端连接**：WakeHub 终端连上 armbian，跑 `printf 'aa 👨‍👩‍👧 bb\ne\xcc\x81 test\n'`，两行输出正确（`aa 👨‍👩‍👧 bb`、`é test`）。
- **F-05 长按选词**：23:21 长按 `bb`（家庭 Emoji 后），复制粘贴出 exactly `bb`；23:27 长按 `test`（组合字符 `é` 后），复制粘贴出 exactly `test`。两词均正好只选中自己，F-05 修好。
- **结论**：三项全部通过，v0.4.0-dev 冻结，2026-12-06 23:27 正式发布为 v0.4.0。
