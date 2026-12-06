# Changelog — v0.4.0

> 本文件记录 v0.4.0 的全部变更。v0.4.0 是一次**功能版本**：
> 集成网页 SSH 终端（xterm.js + WebSocket），已配置 SSH 的设备可直
> 接在 WakeHub 网页里开交互式 shell。服务端直连目标设备复用现有
> SSH 关机客户端（密码解密、TOFU、内网限制），不新增 Agent 协议；
> 只记录会话起止审计，不记击键与终端输出。无新迁移，升级方式与
> v0.3.3 相同：已有部署直接换镜像重跑同一条命令。测试报告见
> `docs/TEST-REPORT-v0.4.0.md`。2026-12-06 冻结并正式发布。

## 1. 网页 SSH 终端（新功能）

**改动文件**：`internal/terminal/terminal.go`（新）、`internal/terminal/terminal_test.go`（新）、`internal/api/terminal.go`（新）、`internal/api/terminal_test.go`（新）、`internal/api/router.go`、`internal/sleep/ssh.go`、`internal/sleep/ssh_test.go`、`web/src/views/TerminalView.vue`（新）、`web/src/views/DevicesView.vue`、`web/src/router/index.ts`、`web/src/api/client.ts`、`web/src/api/terminal.test.ts`（新）、`web/package.json`、`web/package-lock.json`。

- **后端 WebSocket 端点**：`GET /api/v1/devices/{id}/terminal`（`withAuth` 保护，会话 Cookie 认证）。只对已配置 SSH 的设备开放：设备存在、已启用、`sleep_type=ssh` 且 `ssh_user`、IP、已存密码齐全；Agent 作用域校验与睡眠 SSH 分支完全一致（`agentScopeCIDRs` + `sleep.ValidateIPInScope`，查库失败时 fail-closed）。校验失败一律在 WS 升级后以 `{"type":"error","message":"..."}` 回给浏览器（升级失败无 HTTP body 可读）。密码用首条 auth 消息里现输的密码拨号直连，不回落已存密码（已存密码只作“已配 SSH”门禁）；TOFU 指纹新学到时经 `repo.SetSSHHostKeyFingerprint` 持久化。
- **会话模型**（`internal/terminal`）：一连接一会话，`Manager` 注册表上限 10 个并发（超限报 `终端会话数已达上限，请稍后再试`）。pty 经 `RequestPty("xterm")` + `Shell()`，stdout/stderr 各一泵推给浏览器；空闲 10 分钟（无浏览器输入且无 SSH 输出）自动断开；应用层 ping 30s、pong 超时 90s（3 次未回）；关闭时 `OnClose(reason, duration)` 只触发一次。`exit` 原因：`closed` / `idle_timeout` / `ssh_closed` / `pong_timeout` / `error`。
- **线路协议**（JSON 文本帧，`data` 字段 base64）：客户端→服务端 `input` / `resize` / `pong`；服务端→客户端 `ready` / `output` / `ping` / `exit` / `error`。`data` 用 base64 是因为终端原始字节可能含非法 UTF-8，直接放 WS 文本帧会解析失败。初始尺寸由 URL `?cols=&rows=`（1–1000，默认 80x24）决定，之后由 `resize` 消息跟随前端 fit。
- **审计**：`terminal_open` / `terminal_close`（含原因与持续时长）/ `terminal_open_failed`（未起 shell 即断开：auth 失败、拨号失败等，不只拨号失败）。detail 只有设备名与 IP，不记击键、不记终端输出（测试断言审计 detail 不含终端输出）。
- **SSH 拨号复用**（`internal/sleep/ssh.go`）：从 `ExecuteSSH` 抽出导出的 `DialSSH(ctx, opts SSHOptions) (*ssh.Client, string, error)`——内网白名单、端口/用户/密码校验、10s TCP 拨号、密码 + keyboard-interactive 认证、TOFU 回调，返回客户端与观测到的指纹；握手失败时关闭底层连接。`ExecuteSSH` 改为调 `DialSSH` 再跑关机脚本，关机/睡眠行为不变（全量 `internal/sleep` 测试通过）。
- **前端**：`TerminalView.vue`（路由 `/devices/:id/terminal`，不在导航栏，属设备子视图）。xterm.js 6.0.0 + addon-fit 0.11.0，懒加载分包（约 339 kB，gzip 87 kB，不进首屏）。状态徽标（加载中/连接中/已连接/已断开）、断开与重新连接按钮、失败文案；窗口变化时 `ResizeObserver` + 防抖 120ms 重新 fit 并发 `resize`。手机按键栏补手机键盘没有的键：Ctrl+C、Ctrl+D、Tab、Esc、↑、↓（44px 触点，点后保持终端焦点、键盘不收起）。
- **入口**：设备列表桌面行与手机「更多」菜单各加「终端」按钮，仅当 `sleep_type === 'ssh' && ssh_password_set` 时显示。`terminalWsUrl(deviceId, cols, rows)` 按页面协议选 ws/wss，同源（浏览器自动带会话 Cookie）。
- **已知限制**：服务端直连目标设备（与睡眠 SSH 同款路径），要求服务端与设备同局域网；若服务端与设备不在同一网段，拨号失败、浏览器收到错误提示（`internal/api/terminal.go` 顶部有架构说明）。终端不经过 Agent 转发。

## 2. 版本号 0.4.0

**改动文件**：`internal/api/router.go`（`serverVersion`）、`internal/agent/client.go`（`agentVersion`）、`web/package.json`、`Dockerfile`、`README.md`、`docker-compose.yml`、`docs/api.md`、`docs/deployment.md`、`docs/security.md`、`internal/api/m5_test.go`、`internal/api/m7_test.go`（版本断言）。

历史「v0.3.3 起 / v0.3.3 问题」等叙述性备注刻意保留原样（`docker-compose.yml:155` 等）。

## 3. 文档

- 本文件与 `docs/TEST-REPORT-v0.4.0.md`（新）。
- `docs/api.md`：新增 SSH 终端 WebSocket 端点一节（路径、认证、前置校验、线路协议、退出原因、审计动作）。
- `docs/security.md`：新增终端段落（只对已配 SSH 的设备、登录必需、无任意主机、无击键记录、会话上限与超时）。
- `docs/upgrade.md`：v0.4.0-dev 无新迁移。
- `README.md`：功能列表加 SSH 终端一行；`CHANGELOG.md` 顶部加 v0.4.0-dev 条目。

## 4. 移动端体验与开终端密码确认（真机反馈后修订，2026-11-08）

用户在测试 N1 + iPhone 上真机验证终端能连通飞牛后反馈：长按不能复制粘贴、上下滑带动网页、看不到全部内容、一点就进 shell 不安全。按反馈修订如下。

**改动文件**：`web/src/views/TerminalView.vue`、`internal/terminal/terminal.go`、`internal/terminal/terminal_test.go`、`internal/api/terminal.go`、`internal/api/terminal_test.go`、`docs/api.md`、`docs/security.md`。

- **移动端体验**（`TerminalView.vue`）：
  - 复制：终端支持选中文字。长按 500ms 且手指基本不动 → 全选（再点「复制」）；另有「复制」按钮，优先复制当前选中，无选中时复制全部回滚内容（`term.buffer` 各行拼接）；复制走 `navigator.clipboard.writeText`，不可用时用 textarea + `execCommand('copy')` 回退；选中复制后不自动清掉。
  - 粘贴：按键栏加「粘贴」按钮，位置在 Esc 之后（顺序 Ctrl+C、Ctrl+D、Tab、Esc、粘贴、↑、↓），是粘贴的主要入口。点它先走 `navigator.clipboard.readText`；不可用或被拒时不静默失败，给明确提示并弹出输入框回退——长按输入框用系统菜单粘贴，再点「发送到终端」（http 局域网访问下剪贴板 API 不可用，这是必备回退）。
  - 滚动：终端容器接管触摸滚动——`.xterm-viewport` 设 `overscroll-behavior: contain` + `touch-action: pan-y`，手指在终端区域上下滑只滚终端自己的回滚区，不带动页面；长按选中与滚动用位移阈值（10px）区分，滑动即取消长按计时。
  - 字体：终端字号 14px → 12px，手机上多显示几行。
  - 全屏：按键栏加「全屏」按钮，点开后终端占满屏（`fixed inset-0`），再点「收起」还原；尺寸变化经 `ResizeObserver` 重新 fit。断开/重连与手机按键栏（Ctrl+C、Ctrl+D、Tab、Esc、上下键）保留。
  - 按键栏改 6 列网格：第一排 Ctrl+C、Ctrl+D、Tab、Esc、粘贴、↑；第二排 ↓、复制、全屏。
- **开终端密码确认**（前后端）：
  - 点「终端」不再直接连：先弹密码框，要求输入这台设备的 SSH 密码，密码对了才连进去；每次连接都要输一次，密码不保存、不放 URL。
  - 前端：WS 建好后第一条消息发 `{"type":"auth","password":"..."}`；发完即清掉输入框里的密码。断开/失败后回到密码框，可重新输入再连。
  - 后端（`internal/terminal`）：会话等收到首条 auth 消息才用该密码拨 SSH（复用 `sleep.DialSSH`）；密码错了回明确错误（`SSH 密码错误，请检查后重新输入`）并断开，不回落到已存密码；收不到 auth（超时 30s、首条不是 auth、密码为空）也不拨号。已存密码只作“设备已配 SSH”的门禁（入口按钮与端点前置校验共用同一条件），终端拨号一律用现输密码；睡眠 SSH 关机仍用已存密码，不受影响。
  - 审计仍只记起止（`terminal_open` 在 shell 起时记、`terminal_close` 在结束时记、没起 shell 记 `terminal_open_failed`），不记密码、不记击键与终端输出。
- **已知限制**：触摸滚动与长按选中依赖 iOS Safari 的触摸行为，沙箱无法实测，需在真机 iPhone 上验收；`navigator.clipboard` 在 http 局域网访问下不可用，粘贴走输入框回退。

## 5. 移动端体验第二轮（真机反馈后再次修订，2026-11-08）

用户在测试 N1 上跑了 6ee506c 后反馈“还是不好用”，并确认四项都要改。只改前端（`TerminalView.vue` 及相关样式），密码确认流程与后端 auth 协议未动。

**改动文件**：`web/src/views/TerminalView.vue`、`web/src/utils/terminalSelection.ts`（新）、`web/src/utils/visualViewport.ts`（新）、`web/src/utils/terminalSelection.test.ts`（新）、`web/src/utils/visualViewport.test.ts`（新）、`web/index.html`（viewport meta）。

- **键盘顶住输入行**：iOS Safari 弹键盘时不改 layout viewport（`window.innerHeight` 与 `100dvh` 都不变），只缩小 visualViewport，键盘盖住终端底部。`TerminalView` 监听 `visualViewport` 的 resize/scroll：键盘弹起时把容器高度改成“可视高度 − 容器顶”（`keyboardOpenHeight`，保底 240px），再重新 fit 并滚到底部，输入行与按键栏始终可见；收起时恢复 CSS 高度。键盘弹起期间隐藏移动端底部导航（`html.terminal-kb-open .mobile-bottom-nav`，iOS 上 fixed 底栏可能被顶到键盘上方挤占空间）。另：viewport meta 加 `interactive-widget=resizes-content`，Android 弹键盘时直接改布局高度（iOS 忽略该值，走 visualViewport 监听）。
- **终端行数太少**：顶部提示改成默认收起的一行小提示（“点终端打字 · 长按选中复制 · 按键栏发特殊键”，点“详情”展开全文）；标题缩小（移动端 text-lg）、设备 IP 后缀只在 ≥sm 显示；页面间距 space-y-3 → 2（移动端）。终端区域尽量占满剩余高度。
- **长按复制还是不好使**：上一版的问题有三处——长按 500ms 后才 `selectAll`，期间零反馈；选区是全屏高亮而非手指下的词；长按结束补发的 click 还会聚焦弹键盘、盖住复制入口。这一版：按住 250ms 先出按压圆环（即时反馈）；400ms 到了按手指位置换算终端格子（`.xterm-screen` 宽高 ÷ cols/rows，可视行加 `buffer.active.viewportY` 换算成 buffer 坐标，`select()` 用 buffer 坐标），选中该格所在的“词”（路径/命令/IP/URL 整体算一个词，`findWordRange`，纯函数有单元测试）；点在空白或行外回退到整行，再不行回退到全选。选中后在手指附近弹出复制气泡（手指太靠上时改放手指下方），一点即复制；气泡留有「全选」按钮；长按后的 click 不聚焦、不弹键盘；原生长按菜单用 `@contextmenu.prevent` 禁掉；移动阈值放宽到 14px。复制按钮仍在按键栏兜底。限制：词边界按字符下标近似，含宽字符（中文）的行可能差一两列。
- **按键栏不顺手**：改两排布局。第一排是常用键、大触点（52px、14px 加粗）：Ctrl+C、Tab、Esc、粘贴、↑、↓，粘贴仍紧跟 Esc 之后；第二排（48px）：Ctrl+D、←、→（新增方向键）、复制、全屏。按键加 `touch-action: manipulation`（去双击缩放延迟）与点按缩放反馈。复制/全屏按钮保留可用。
- **未动**：密码确认流程（进终端先输 SSH 密码）、后端 auth 协议、12px 字体、终端内滚动、全屏按钮、粘贴按钮在 Esc 后的位置。
- **已知限制**：键盘适配、长按选词、复制气泡依赖 iOS Safari 的 visualViewport 与触摸行为，沙箱无法实测，需用户在 iPhone 真机上验收。

## 6. 只优化手机端：按键栏精简重排 + 桌面右键粘贴 + 气泡粘贴（2026-11-08）

用户 2026-11-08 验收反馈：电脑端体验不错，手机端是重点——按键栏按手机端好好排列、只放常用键。另补两个粘贴入口（电脑端终端内鼠标右键粘贴、手机端长按气泡粘贴）。只改前端（`TerminalView.vue` + `web/src/utils/terminalKeys.ts` 新），密码流程与后端未动，电脑端布局不动。

**改动文件**：`web/src/views/TerminalView.vue`、`web/src/utils/terminalKeys.ts`（新）、`web/src/utils/terminalKeys.test.ts`（新）。

- **手机按键栏精简重排**：主栏一排常用键（Ctrl+C、Tab、Esc、粘贴、↑、↓，粘贴仍紧跟 Esc），6 个键等宽分满整行、52px 高大触点（iPhone 14 Pro 393px 上每键约 50px，12px 字不折行）；次常用键（Ctrl+D、←、→、复制、全屏）收到 40px 宽的“更多”入口里（点“更多 ▾”展开一行，点“更多 ▴”收起；展开后点键不自动收起，方便连续按 ←/→；断开时自动收起），功能不删。键位编排抽成纯函数（`terminalKeys.ts`，`mobileMainLabels`、`shouldPasteOnContextMenu`，有单测）。电脑端按键栏保持原来的两排原样不动（`hidden sm:block` / 移动栏 `sm:hidden` 切换）。
- **安全区**：全屏时手机按键栏底部留 `env(safe-area-inset-bottom)`，不被 iPhone home indicator 遮住；单排按键栏比两排省约一行高度，终端多看一行。
- **桌面右键粘贴**：终端内点鼠标右键直接粘贴（读剪贴板发给终端）。只处理真实鼠标右键 + 精确指针设备（`shouldPasteOnContextMenu`：button 2 且 `matchMedia('(pointer: fine)')`），触屏长按触发的 contextmenu（button 0）不粘贴；终端框本来就禁了原生右键菜单，其他区域右键行为不受影响；剪贴板 API 不可用时走已有的粘贴输入框回退。
- **长按气泡粘贴**：长按弹出的复制气泡加「粘贴」按钮（复制 / 粘贴 / 全选并列），点一下从剪贴板粘贴，同样走输入框回退；气泡横向夹取范围随三个按钮加宽（半宽 96px + 余量）；长按选词 + 复制气泡原有行为不动。
- **未动**：密码确认流程、后端 auth 协议、电脑端布局与行为、12px 字体、终端内滚动、全屏功能本身、6ded5de 的 visualViewport 键盘适配与提示收起。
- **已知限制**：右键粘贴与气泡粘贴依赖浏览器剪贴板行为，沙箱无法实测，需真机验收（电脑端点右键、手机端长按气泡点粘贴）。

## 7. 选择问题修复（真机反馈后，2026-11-08）

用户在测试 N1 上跑了 80c34fe 后反馈两处选择问题，均只改前端（`TerminalView.vue` + `web/src/utils/terminalSelection.ts`、`terminalKeys.ts`），密码流程与后端未动，电脑端布局与手机单排按键栏未动。

**改动文件**：`web/src/views/TerminalView.vue`、`web/src/utils/terminalSelection.ts`、`web/src/utils/terminalSelection.test.ts`、`web/src/utils/terminalKeys.ts`、`web/src/utils/terminalKeys.test.ts`。

- **手机长按选不中文字（第一优先级）**：根因有两处。① 坐标换算与 xterm 不一致：旧版 `cellAtPoint` 用 `Math.floor`，xterm 自身的选区坐标（`MouseService.getCoords`）用 `ceil((x + 半格) / 格宽)`，词边界处差一列，手指落在词尾边缘误选相邻的单字词。② 选区被抬指后的兼容鼠标事件清掉：iOS Safari 在 touchend 后补发 mousemove → mousedown（左键）→ mouseup → click，xterm 的 `_handleSingleClick` 在 mousedown 里把 `selectionStartLength` 置 0，刚选好的词被清掉，抬指的微小位移还留下一个单格选区——截图里只框住 “8” 一个字符正是这个残留。修法：坐标换算改用新纯函数 `pointToCell`（与 xterm 的 ceil + 半格偏移一致，有单测）；`touchend` 时 `preventDefault()` 拦住整组兼容事件（只在长按已触发时拦，普通点按不受影响），抬指后在抬指点重新弹出气泡；长按后的 click 仍有 800ms 抑制作后备。
- **手机长按后拖动扩选**：长按选中词后手指不松开拖动，选区从初始词扩展到手指处，松开后气泡在抬指点出现，气泡里的「复制」复制当前选区。实现：`handleLongPress` 记下初始词/行在 buffer 坐标里的起止格作锚点；`@touchmove` 改非 passive，拖动时 `preventDefault()` 拦住终端滚动，按当前格（夹取到终端内）与锚点算 `rangeBetween`（纯函数，长度按 xterm 选区模型 `cols * 行差 + 列差 + 1`）重新 `term.select`；拖动时收起气泡。选了整行时同样可拖；全选回退时不启用拖动。展开提示文案补了“手指不松开拖动可扩大选区”。
- **电脑端右键复制选区**：旧版 `onTerminalContextMenu` 不管有没有选区都走粘贴，http 下剪贴板 API 不可用就直接弹出粘贴输入框。改成经典终端行为：右键时有选区 → 复制选区（`copyCurrentSelection`：先 `clipboard.writeText`，http 下走 textarea + `execCommand('copy')` 回退；成功提示“已复制到剪贴板”，两个都失败才提示；复制后保留选区不清掉）；无选区 → 粘贴（现有逻辑 + 输入框回退不变）。判定抽成纯函数 `resolveContextMenuAction`（有单测）。右键 mousedown 本身不清选区（xterm 只在左键 mousedown 清选区；右键点在选区外时 macOS 默认改选点下的词，Windows 上不改选区），读到的 `getSelection()` 就是用户刚拖选的内容。
- **未动**：密码确认流程、后端 auth 协议、电脑端布局与行为、手机单排按键栏、12px 字体、终端内滚动、全屏功能、visualViewport 键盘适配。
- **已知限制**：长按选词、拖动扩选、兼容鼠标事件拦截依赖 iOS Safari 真机行为，沙箱无法实测，需用户在 iPhone 上验收（验收清单见 TEST-REPORT §7 ⑧⑨⑩）。

## 8. 气泡改小 + 滚动条可抓（真机反馈后，2026-11-08）

用户在测试 N1 上跑了 9a9c6b3 后确认两个选择问题都已解决，新反馈两处，都只改前端（`TerminalView.vue` + 新 `web/src/utils/terminalScrollbar.ts`），密码流程与后端未动，电脑端布局与手机单排按键栏未动。

**改动文件**：`web/src/views/TerminalView.vue`、`web/src/utils/terminalScrollbar.ts`（新）、`web/src/utils/terminalScrollbar.test.ts`（新）。

- **复制气泡太大**：长按弹出的复制/粘贴/全选气泡占了终端一大块。改紧凑：按钮 40px → 36px 高（仍不小于 36px 触点）、14px → 13px 字、最小宽 56px → 44px，气泡内边距 6px → 4px、间距 6px → 4px，三个按钮一共约 148px 宽；气泡定位夹取随之收窄（横向余量 104px → 84px）。三个按钮与功能不变。
- **终端拖动滚动不灵敏（根因两处）**：① 终端框上的 `@touchmove` 是非 passive 监听，iOS 每次拖动都要先等 JS 跑完才开始原生滚动，拖起来发滞；手指落在滚动条轨道附近拖动时也一样被挡。② iOS 原生滚动条是约 7px 宽的悬浮指示条，手指抓不住滑块——想抓滑块时手指总落在滑块外的轨道上，拖动滚不起来（原生指示条本来就不是可拖的控件）。修法：终端框的 `@touchmove` 改 `.passive`，只做长按取消判断，普通拖动第一时间交给浏览器原生滚动；长按后拖动扩选需要 `preventDefault` 拦住滚动，改由 `handleLongPress` 时挂上的非 passive 监听 `onDragExtendTouchMove` 专门处理，长按结束就摘掉（平时不挡滚动；长按选词/拖动扩选行为不变）。
- **触屏自定义滚动条（轨道固定、滑块可拖）**：用户补充要求轨道（图上红圈那条）固定、不可拖动，滚动只靠拖终端内容和滑块（绿圈那条）。实现：终端框右缘加一条固定轨道（`pointer-events: none`，不接受触摸、不随滚动移动，会话期间一直在，退出终端才消失）+ 一个可拖滑块（28px 宽透明触摸区里一条 8px 可见竖条，手指落在触摸区里就算抓住滑块，不用精确按中竖条；拖滑块按比例滚回滚区；`stopPropagation`，不触发终端框的长按选词/清选区）。滑块几何抽成纯函数（`thumbGeometry`：高度按可见比例换算、最小 28px，顶边跟随 scrollTop；`scrollTopForThumbDrag`：手指位移按可滚距离/滑块行程换算，两端夹取；有单测）。滑块跟着 viewport 的 `scroll` 事件、fit 与每次输出写入刷新；内容一屏装得下时滑块不显示（轨道还在）。触屏上隐藏原生滚动条（`::-webkit-scrollbar { width: 0 }`，仅 `@media (pointer: coarse)`），电脑端用原生滚动条不动。
- **未动**：密码确认流程、后端 auth 协议、电脑端布局与行为、手机单排按键栏、12px 字体、长按选词/拖动扩选/气泡复制粘贴本身的行为、全屏功能、visualViewport 键盘适配。
- **已知限制**：内容拖动滚动、滑块拖动、轨道固定都依赖 iOS Safari 真机触摸行为，沙箱无法实测，需用户在 iPhone 上验收（验收清单见 TEST-REPORT §7 ⑪⑫⑬）。

## 9. 键盘弹出后白色细条 + 手机按键栏再缩小（真机反馈后，2026-11-08）

用户在测试 N1 上跑了 9a4e67f 后反馈两处，都只改前端（`TerminalView.vue` + `web/src/utils/visualViewport.ts`），密码流程与后端未动，电脑端布局与气泡未动。

**改动文件**：`web/src/views/TerminalView.vue`、`web/src/utils/visualViewport.ts`、`web/src/utils/visualViewport.test.ts`。

- **键盘弹出后最右侧白色细条还是可以滑动（根因已核实，不是终端滚动条）**：先用像素取证排除了两个猜想——截图里那条白色细条在终端框之外（x≈1161..1169，终端框右缘在 x≈1143）、上下超出终端框范围（y≈150..950，终端框 y≈480..1020），且在 9a4e67f 之前（11:33 截图）同一位置就已存在，所以它不是终端 viewport 的原生滚动条（`::-webkit-scrollbar` 隐藏规则是静态非 scoped 样式，与键盘状态无关，不会被 fit 弄丢），也不是 9a4e67f 加的自定义轨道（轨道是终端框内那条深灰色竖条，滑块是灰色竖条）。它就是 **iOS Safari 的页面滚动指示条**。成因：键盘弹起后可视区只剩约 560px，但文档仍按 100vh（852px）算——`.app-frame { min-height: 100vh }` 兜底 + `.app-content` 底部 88px 预留（给已藏起的移动端底栏留的），文档比可视区高约 292px，页面可滚，指示条出现在屏幕右缘，拖它会滚整个页面。修法：键盘弹起时（`html.terminal-kb-open`，已有切换逻辑）去掉 `.app-frame` 的 100vh 下限、`.app-content` 的底部预留，让文档高度正好等于可视高度；另在 `applyKeyboardLayout` 里量容器顶之前先 `resetPageScroll(document)` 把页面滚回顶部——iOS 弹键盘聚焦输入框时会自动滚页面，滚过的距离会污染 `getBoundingClientRect` 量的容器顶，按它算出的高度比可视区多出已滚的距离，文档仍可滚、指示条仍在。`resetPageScroll` 抽成纯函数（有单测）。收起键盘后 class 摘掉，恢复原样；电脑端不动。
- **手机按键栏再缩小**：主栏 52px → 40px 高、第二排（“更多”展开）48px → 36px、字 12px → 11px，第二排间距 `mb-1.5/gap-1.5` → `mb-1/gap-1`；“更多”收起时省 12px、展开时省约 28px（约多 1~2 行终端）。只压 `.key-bar-mobile` 下的按钮，电脑端按键栏（52px/48px）不动，气泡不动；高度不低于 32px，仍点得准。
- **未动**：密码确认流程、后端 auth 协议、电脑端布局与行为、长按选词/拖动扩选/气泡复制粘贴本身的行为、全屏功能、自定义滚动条轨道/滑块。
- **已知限制**：页面指示条消失与按键栏缩小都依赖 iOS Safari 真机触摸行为，沙箱无法实测，需用户在 iPhone 上验收（验收清单见 TEST-REPORT §7 ⑭⑮）。


## 10. 删自定义滚动条 + 按键滚动（真机反馈后，2026-11-08）

用户在测试 N1 上跑了 b1de282 后新决定：既然最右侧白色细条是系统自带的页面指示条，绿圈的自定义滑块没必要保留，上下滑动改成按键滚动。都只改前端（`TerminalView.vue` + `web/src/utils/terminalKeys.ts`），密码流程与后端未动，电脑端布局与按键栏未动。

**改动文件**：`web/src/views/TerminalView.vue`、`web/src/utils/terminalKeys.ts`、`web/src/utils/terminalKeys.test.ts`；删 `web/src/utils/terminalScrollbar.ts`、`web/src/utils/terminalScrollbar.test.ts`。

- **删自定义滚动条**：9a4e67f 加的终端右缘固定轨道 + 可拖滑块全部去掉，`terminalScrollbar.ts` 及其单测一并清掉；`TerminalView.vue` 里的轨道/滑块渲染、滑块触摸处理（`onThumbTouchStart/Move/End`）、几何刷新（`updateScrollbar`，含 fit、输出写入、`scroll` 监听挂接）与轨道/滑块 CSS 全拆干净，不留死代码。触屏隐藏原生滚动条的规则保留（仅 `@media (pointer: coarse)`，电脑端仍用原生滚动条）；b1de282 的页面指示条消除（键盘弹起时去掉 100vh 下限与底部预留、`resetPageScroll`）保留；内容区手指拖动滚动（原生滚动）保留。
- **按键滚动**：手机主栏加 上翻/下翻 两个本地滚动按钮（不发序列），点一下终端内容滚一屏——步长为 viewport 高度的八成（`PAGE_SCROLL_RATIO = 0.8`，留两成重叠、上下文不断），两端夹取不越界，直接改 `scrollTop`（不用平滑滚动，连续点立即响应），断开时也能翻回滚区。步长换算抽成纯函数 `pageScrollTarget`（有单测）。
- **手机按键栏重排（用户两次补充定死）**：主栏共 6 个键——Esc、Ctrl+C、上翻、下翻、粘贴、“更多”；Tab、↑、↓ 移入“更多”展开的第二排，第二排共 8 个键——Tab、↑、↓、Ctrl+D、←、→、复制、全屏。主栏 40px 高、字 11px，第二排 36px 高、11px 字（高度不低于 32px，仍点得准）；键位定义抽成 `MOBILE_MAIN_KEYS` / `MOBILE_MORE_KEYS`（从共用数组按下标取，序列值只有一份来源，顺序由单测 pin 死）。电脑端按键栏两排原样不动（主栏仍有 Tab、↑、↓）。
- **未动**：密码确认流程、后端 auth 协议、电脑端布局与行为、长按选词/拖动扩选/气泡复制粘贴本身的行为、全屏功能、内容拖动滚动、键盘弹起白条消除。
- **已知限制**：按键滚动与键位重排都依赖 iOS Safari 真机触摸行为，沙箱无法实测，需用户在 iPhone 上验收（验收清单见 TEST-REPORT §7 ⑯⑰）。

## 11. 上翻/下翻点了没效果（真机反馈后，2026-11-08）

用户在测试 N1 上跑了 89d0e4a 后反馈：手机第一排的 上翻/下翻 按钮点了没有效果，终端内容不滚动。都只改前端（`TerminalView.vue` + `web/src/utils/terminalKeys.ts`），密码流程与后端未动，电脑端布局与按键栏、手机按键栏尺寸与排布未动。

**改动文件**：`web/src/views/TerminalView.vue`、`web/src/utils/terminalKeys.ts`、`web/src/utils/terminalKeys.test.ts`。

- **根因（在 xterm.js 6.0.0 源码里核实过，不是猜的）**：89d0e4a 的 `scrollPage` 直接改 `.xterm-viewport` 的 `scrollTop`，但 xterm.js 6.0 里 `.xterm-viewport` 是个空的覆盖层 div——`CoreBrowserTerminal.ts` 建出来只给 OverviewRuler / DomRenderer 用，本项目两个都没开（没配 overviewRuler、用的默认 canvas 渲染器），里面一个子节点都没有。真正的滚动由 `Viewport` 服务的 `SmoothScrollableElement`（`.xterm-scrollable-element`，裹着 `.xterm-screen`）管，滚动状态存在 buffer 的 `ydisp` 里。空 div 的 `scrollHeight == clientHeight`，像素版 `pageScrollTarget` 夹取后永远是 0，赋值是静默空操作——按钮看着能点、点击也触发了，实际什么都没滚。顺带：同一轮里 `.xterm-viewport` 上的 `::-webkit-scrollbar` 隐藏规则与 `overscroll-behavior`/`touch-action` 也是死的（目标元素不存在），内容拖动能滚是因为 SmoothScrollableElement 自己处理触摸滚动，不受这两条规则影响；本次不动它们，只修滚动路径。
- **修法**：走 Terminal 公开 API `term.scrollLines`（与键盘 PageUp 同一路，`CoreBrowserTerminal.ts:877`），由 xterm 内部按 `ydisp` 夹取与同步滚动条。像素版纯函数 `pageScrollTarget` 删掉，换成行数版 `pageScrollLines(rows, direction)`：步长仍是 viewport 行数的八成（`PAGE_SCROLL_RATIO = 0.8`，25 行滚 20 行），返回带符号行数（上翻为负），`scrollLines` 内部夹取、内容一屏装得下时不动。`scrollLines` 走 xterm 内置的短时平滑滚动（与 PageUp 键一致），连续点会复用动画改目标，仍立即响应。
- **前端缓存核实（用户把网页添加到主屏幕当 app 用）**：Vite 构建产物文件名自带内容 hash（`index-CniKTo3-.js`、`TerminalView-CHD4dZRP.js` 等），新构建换文件名，旧 JS 不会残留；Go 端用 `http.ServeFile` 直供 `web/dist`，不设 `Cache-Control`（只按 Last-Modified 协商），`index.html` 本身一般不会被长期缓存。本次用户手机上已经能看到新第一排（上翻/下翻按钮在），说明跑的就是新构建，缓存不是本次失效的原因。如果以后重建后仍看到旧界面，先硬刷新（Safari 长按刷新按钮选“请求桌面网站”无用，应在设置里清网站数据），或删掉主屏幕图标重新添加。
- **未动**：密码确认流程、后端 auth 协议、电脑端布局与行为、手机按键栏尺寸与排布、长按选词/拖动扩选/气泡复制粘贴本身的行为、内容拖动滚动、键盘弹起白条消除。
- **已知限制**：按键滚动是否生效依赖 iOS Safari 真机行为，沙箱无法实测，需用户在 iPhone 上验收（验收清单见 TEST-REPORT §7 ⑱⑲）。

## 12. 自查修 bug（用户要求“自己检查一遍”，2026-11-08）

用户在 a09f990 验收通过（上翻/下翻有效）后要求自查一遍 bug。通读了后端 `internal/terminal`、`sleep/ssh.go` 与前端 `TerminalView` 及三个 terminal 工具模块，go vet 干净、单测全过，在此基础上找到两个真 bug、一个已知限制与四处顺手小项，一并修了。

**改动文件**：`internal/terminal/terminal.go`、`internal/terminal/terminal_test.go`、`internal/api/terminal.go`、`internal/sleep/ssh.go`、`web/src/views/TerminalView.vue`、`web/src/utils/terminalSelection.ts`、`web/src/utils/terminalSelection.test.ts`。

- **bug 1：WS 写没有超时，半开连接会卡死看门狗、会话泄漏（后端）**：`sendMessage` 里 `WriteJSON` 从来没设过写超时，全仓库只有终端这里没设（Agent 的 WS 代码都设了）。平时手机断网、切后台，TCP 会发 FIN/RST，`pumpInput` 读到错就正常结束，所以一直没暴露；但如果对端是半开状态（网络断了没发 FIN），`WriteJSON` 会一直堵住，而发 ping 与查空闲/pong 超时都在同一个 `watchdog` 协程里，堵住就全停了，10 分钟空闲断开与 90 秒 pong 超时都不会触发，会话与 SSH 连接一直挂着，只能等服务端重启。修法：新增 `DefaultWriteTimeout = 10s`（`Options.WriteTimeout` 可改，测试用小值），`sendMessage` 每次写前 `SetWriteDeadline` 并返回错误；输出泵、看门狗 ping、ready 发送收到写错误即以 `ExitClosed` 结束会话；`waitAuth`/建会话失败的 error 与 `finish` 里最后的 exit 仍是尽力而为、忽略返回值。新增回归测试 `TestSessionWriteDeadlineEndsSession`（客户端只写不读、约 3.5MB 输出把双方内核缓冲写满，写必须在 200ms 内报错、会话随即以 closed 结束）：修好后 1.6 秒通过；把 deadline 临时改成 1 小时反证，16 秒超时失败，证明测试确实覆盖了这个 bug。
- **bug 2：防滚动链的 `overscroll-behavior` 写在死的 `.xterm-viewport` 上（前端）**：第 11 轮已核实 `.xterm-viewport` 是 xterm 6.0 里一个空的覆盖层 div（只给 OverviewRuler 用），写在它上面的 `overscroll-behavior: contain` / `touch-action: pan-y` 与 `::-webkit-scrollbar` 隐藏规则一条都没生效过——本轮在 bundle 里又核实了一遍：`_viewportElement` 只传给 OverviewRuler 与 DomRenderer、无子节点，真正滚动的是 `SmoothScrollableElement`（`.xterm-scrollable-element`，裹着 `.xterm-screen`）。修法：`overscroll-behavior: contain` 移到 `.terminal-box :deep(.xterm-scrollable-element)`；触屏隐藏原生滚动条的规则同样从 `.xterm-viewport` 改到 `.xterm-scrollable-element`；`.terminal-box` 本身已有 `touch-action: pan-y`，不动。
- **宽字符行选词列号偏差（已知限制转正修）**：`findWordRange` 给的是 JS 字符串下标，`term.select` 要的是 buffer 格子列，中文占两格，之前直接拿字符下标当列号，含中文的行选区会偏左、少选（代码注释里自己写明了这个限制）。修法：新增纯函数 `charRangeToCellRange(line, text, start, length)`，按行的实际格宽逐格换算（宽字符首格记 2 格、占位格不消耗字符下标；emoji 占两个 UTF-16 码元、一个格子宽，一次消耗两个下标），`handleLongPress` 里选词与拖动扩选的锚点都改用换算后的格子列；入参非法或换算不上时原样返回（不比以前差）。单测：纯 ASCII 恒等、中文词、中文后的 ASCII 词、emoji、非法入参回退。
- **顺手小项**：① 并发上限 10 在 `api/terminal.go` 预检与 `router.go` 建 Manager 两处各写死了一份，新增 `Manager.Max()`，预检改取它。② 会话的 5 个后台协程（shell 等待、两路输出泵、输入泵、看门狗）加 `goSafe` 包装：panic 被收住后按 error 结束会话，不拖垮整个服务端进程（net/http 只保 handler 所在协程）。③ 拨号超时叠加：`Run` 的 10 秒外层 ctx 下，`DialSSH` 里 TCP 拨号 10 秒与握手 `Timeout` 10 秒各算各的，最坏 20 秒才报超时；新增 `dialBudget(ctx)`，两段共享调用方 ctx 的剩余时间、各不超过 10 秒（握手超时在拨号完成后按剩余预算重算；ctx 没 deadline 时仍是各 10 秒，关机路径行为不变）。
- **未动**：密码确认流程、auth 协议、电脑端布局与按键栏、手机按键栏尺寸与排布、长按选词/拖动扩选/气泡/全屏/键盘适配本身的行为、内容拖动滚动、上翻/下翻滚动逻辑。
- **已知限制**：宽字符选词换算与防滚动链都依赖 iOS Safari 真机行为，沙箱无法实测，需用户在 iPhone 上验收（验收清单见 TEST-REPORT §7 ⑳㉑）。

## 13. 正式审计与修复（用户发任务书批准，2026-12-06）

用户 2026-12-06 00:42 发来完整审计任务书、00:43 点“开始审计”批准：三路并行只读审查（后端安全与会话生命周期、前端与移动端、Docker/部署/文档），先审查后修改，每个问题须有文件/函数/原因/触发条件与 P0–P3 分级，有证据才修、每个修复配回归测试。结论：无 P0；P1 四项（前端 2、文档 2），P2 十四项，P3 二十九项。以下只列修了的；设计限制与未修项见末尾。

**改动文件**：`internal/terminal/terminal.go`、`internal/terminal/terminal_test.go`、`internal/api/terminal.go`、`internal/api/terminal_test.go`、`internal/device/repository.go`、`internal/device/repository_test.go`、`internal/agent/scope.go`、`internal/agent/scope_test.go`（新建）、`internal/sleep/ssh.go`、`internal/sleep/ssh_test.go`、`internal/api/router.go`（仅注释）、`web/src/views/TerminalView.vue`、`web/src/utils/terminalSelection.ts`、`web/src/utils/terminalSelection.test.ts`、`web/src/utils/terminalKeys.ts`、新建 `web/src/utils/terminalInput.ts` + `terminalInput.test.ts`、`web/src/utils/terminalOutput.ts` + `terminalOutput.test.ts`；部署/文档：`README.md`、`docs/deployment.md`、`docs/upgrade.md`、`docs/security.md`、`docs/CHANGELOG-v0.4.0.md`、`docs/TEST-REPORT-v0.4.0.md`、`install.sh`、`docker-compose.yml`、`.env.example`、`docker-entrypoint.sh`、`Makefile`、`scripts/backup.sh`、`scripts/migrate-agent-volume.sh`、`scripts/test-entrypoint.sh`。

- **P1 粘贴超约 48KB 直接杀死会话（前端，F-01）**：`sendInput` 单条 WS 消息不分片，后端读上限 64KB，base64 膨胀后超限即 `ExitClosed`，剪贴板与输入框回退两条路都中招。修法：新增 `terminalInput.ts`，`sendInputChunks` 按 32KB UTF-8 切片（按码点切、代理对不拆开）分多条 input 发送，逐片查 `readyState`、断开即停；`utf8ToB64` 从组件抽出、逐字节拼串改按 0x8000 字节一段拼。回归测试：100KB 文本分片后解码拼接等于原文、每片 WS 帧 <64KB。
- **P1 宽字符行长按选词选错词（前端，F-02）**：§12 只修了输出方向换算（`charRangeToCellRange`），输入方向漏了——`handleLongPress` 把格子列 `cell.col` 直接传给要 JS 字符串下标的 `findWordRange`。修法：新增 `cellColToCharIndex(line, text, cellCol)`（按行实际格宽反向走：宽字符首格对应字符下标、占位格算在该字符上、astral 字符一次耗两个下标），长按先换算再找词；拖动扩选用格子坐标，不动。回归测试：点“文”第二格选中“中文”、点空格格返回 null、点第二词首字选中第二词、纯 ASCII 行为不变、emoji 行覆盖。这正是验收 ⑳ 要测的行为，修完须真机复验。
- **P1 Docker Hub 无 `moyelab/wakehub:0.4.0-dev`，README 快速启动会失败（文档）**：工作流只在 `v*` tag 推送时构建，尚未打 tag。决定：不打 `v0.4.0-dev` tag（那等于发布开发版镜像，属发布动作，未获令）。修法：README 快速启动、预构建镜像节、deployment.md 单容器与 compose 指引、upgrade.md 升级步骤，全部改回本地构建命令（与测试 N1 已验证的流程一致）；并注明正式版随 `v0.4.0` tag 上架。
- **P1 `docs/upgrade.md` 字面量 `SECRET=<redacted>`（文档）**：两处（:32、:180）逐字写着可执行的 `SECRET=<redacted>`，不在 `config.go` 占位值表内，`Validate()` 不拦截；照抄即以公开密钥部署，该密钥派生全部已存 SSH 密码的 AES-256-GCM 密钥。修法：两处改为 `SECRET=$(openssl rand -hex 32)`，并补齐缺失的管理员密码生成命令（文件称“生成三个随机值”只给了两条）。另：审查中途曾把 `.env.example` 的同类显示当作 P1，已撤回——那是工具输出对密钥类赋值的显示打码，文件真实内容是标准占位值，会被启动校验拒绝。
- **P2 首条消息无读大小限制（后端，B-P2-2）**：`SetReadLimit(64KB)` 只在 `pumpInput` 开头，`waitAuth` 在此之前直接 `ReadMessage()`，gorilla 默认无限制，已登录用户发一条超大首帧即可耗尽内存。修法：`waitAuth` 读之前同样 `SetReadLimit`。回归测试：10MB 合法 auth 首帧，服务端以 close 1009 关闭、不拨号。
- **P2 stdin 写阻塞饿死 pong，健康会话被误判杀死（后端，B-P2-3）**：`pumpInput` 单协程读 WS 循环里 input 分支同步 `stdin.Write`；x/crypto/ssh 通道写在远端窗口耗尽时无限阻塞（窗口 2MB），阻塞期间 pong 无人读，90 秒后看门狗误判 `pong_timeout` 杀死活着的会话。修法：stdin 写与 WS 读循环解耦——专用写协程 `pumpStdin` + 有界队列（16 条，约 ≤768KB），队列满时丢弃新到的 input、绝不阻塞读循环；`Run` 6 路协程，结束时 `session.Close()` 打断可能阻塞的写。回归测试：不读 stdin 的壳 + 4MB 粘贴，3 秒（>5 倍 pong 超时）内无 `pong_timeout`、resize 仍通、关闭后 goroutine 归零；三项新测试用 `git stash` 在旧代码上验证过区分力（旧代码上如期失败）。
- **P2 TOFU 指纹并发竞态（后端，B-P2-1）**：`SetSSHHostKeyFingerprint` 无条件覆盖写，三处调用方（终端、手动关机、定时关机）都用建连快照判断；并发首次连接后写者胜出，中间人指纹可被持久化。修法：`UPDATE` 加 `AND ssh_host_key_sha256=''`（先写者胜）；0 行受影响时查一次设备：已删返回 `ErrDeviceNotFound`，已被先写则返回 nil（不覆盖、不报错）。回归测试：第二次保存不覆盖、20 路并发恰好一个胜出、不存在的设备仍报 `ErrDeviceNotFound`。
- **P2 终端不校验 Agent 审批/在线状态（后端，B-P2-4，产品决定）**：关机/唤醒走 `ValidateOperation`（Agent 已获批且在线），终端只查设备启用 + 配 SSH + IP 在网段内；禁用 Agent 后终端仍可用。决定：保持服务端直连设计不变（`terminal.go` 包注释已文档化 v0.4.0-dev 先走直连、不走 Agent）；终端的真正门禁是管理员登录态 + 现输 SSH 密码，Agent 在线与否是假依赖。处理：在 `docs/security.md` 与本节明确“禁用/吊销 Agent 不影响终端”，降为已知限制。如用户不同意，再加校验。
- **P2 输出洪泛无前端流控（前端，F-03）**：`term.write` 无 try/catch，xterm 6.0.0 WriteBuffer 超约 50MB 待处理会 throw 未捕获异常。修法：新建 `terminalOutput.ts`，`writeOutputChunk` 包住 atob 解码与 `term.write`，返回 `ok | decode-error | write-error` 不外抛；写失败提示“终端输出过多，已丢弃部分内容”，解码失败静默丢弃。
- **P2 `install.sh` 无 `ip` 命令时静默自杀（部署，D-P2-1）**：`:308` 的 `grep -c .` 在空输入时退出 1，`set -euo pipefail` 下脚本直接退出、无任何报错（用户已答完约 6 个提示后死亡）。修法：`grep -c . || true`，并加注释；复核全仓库仅此一处无保护的 `$(... grep -c ...)`。
- **P2 `install.sh` 重跑改端口后 WS 地址不跟随（部署，D-P2-2）**：`load_env_default` 已存值优先，PORT 可改、WS URL 被旧值锁定，本地 Agent 连旧端口被拒。修法：模式 1 时一律按当前 PORT 重算 `ws://127.0.0.1:${PORT}/api/v1/ws/agent`；模式 3 的远端地址由用户显式输入，不动。
- **P2 compose 里 Agent 的 WS 默认地址不跟随 `WAKEHUB_PORT`（部署，D-P2-3）**：`docker-compose.yml:117` 与 `.env.example:41` 的 8080 写死。修法：compose 默认值改为 `ws://127.0.0.1:${WAKEHUB_PORT:-8080}/api/v1/ws/agent`；`.env.example` 改为注释掉的覆盖项（.env 里的 `${}` 插值依赖较新 Compose 版本，旧版会原样透传，注释做法零版本风险）。
- **P2 无 profile 的 compose 命令不一致（部署，D-P2-4）**：两个服务都有 profile（server/agent），但 `migrate-agent-volume.sh`（:61/:85/:130/:80）、`backup.sh`（:129/:240）、Makefile `docker-up` 均无 profile，裸 `up` 启动不了任何服务。修法：全部补 `--profile server --profile agent`；`migrate-agent-volume.sh:74` 回退镜像 `wakehub:0.3.3` 改为 `wakehub:0.4.0-dev`；同类问题顺手修：`docker compose exec wakehub-server … reset-password` 四处文档 + `install.sh` 成功页改用已有的 `$PROFILES` 变量。
- **P2 entrypoint 用 env 覆盖已持久化 SECRET_KEY 时无警告（部署，D-P2-5，潜在风险）**：`resolve_secret` 优先级 env > 文件 > 生成，有 env 值时无条件覆盖写入；服务端照常启动，SSH 密码到下次使用才解密失败——静默损坏。修法：env 值与文件已有值不同时，先打警告到 stderr 再覆盖（按密钥种类说明后果：SECRET_KEY→已存 SSH 密码无法解密须重填；入网 token→Agent 掉线重入网；管理员密码→只在首次建账号时生效），继续启动不拒绝；README 与 deployment.md 各加一条同等警告。`scripts/test-entrypoint.sh` 新增场景 4 覆盖。
- **P2 upgrade.md 回滚缺“切回旧版代码”一步（文档，D-P2-6）**：恢复旧库 → `install.sh` 从当前检出构建（新版代码），新版代码 + 旧库重跑迁移 = 回到新版，不是回滚。修法：恢复旧库之后、重跑之前，补 `git fetch origin` + `git checkout v0.3.3`（注明改成升级前的旧版本号、切 tag 会 detached HEAD、验证完用 `git checkout main` 回主线）。
- **P2 upgrade.md 升级步骤用裸 `git pull`（文档，D-P2-7）**：改为 `git fetch origin` + `git reset --hard origin/main`（或切目标 tag），并注明不用裸 pull 的原因（本地改动/分叉时失败；reset 丢本地改动，先备份）。
- **P3（顺手修，29 项）**：前端——旧 socket 处理器加身份守卫（F-06，`if (sock !== ws) return`）；35 秒客户端连接超时（F-07）；ping 回 pong 前查 `readyState`（F-08）；路由仅 params 变化时组件内 `watch(route.params.id)`（F-09）；认证失败后密码框自动聚焦（F-10）；键盘弹起分支走 120ms 防抖的 `scheduleFit()`（F-11）；`MOBILE_MAIN_KEYS` 改按 label 查找（F-13）。后端——`fail()` 加写超时（B-P3-1）；`finish()` 的 exit 发送移出 `closeOnce.Do`、空闲分支不再双发（B-P3-2）；仅真正尝试拨号才记 `terminal_open_failed`，未发 auth 就断开不记（B-P3-3）；拨号 ctx 继承 HTTP 请求 context（`Options.RequestContext`，B-P3-4）；`dialBudget` 在剩余 <1s 时不再取整 1 秒（B-P3-5）；`AgentScopeCIDRs` 非法 CIDR 返回错误（B-P3-6）；dial 闭包拨号前重读设备行，失败 fail-closed（B-P3-8）；注释明确终端 Origin 防护单点依赖 `wsUpgrade.CheckOrigin`（B-P3-9）。文档/部署——端点数 50→51（52 处 `HandleFunc` 含 1 处 SPA 回退，B-P3-1 文）；迁移编号 001–009→001–012；CHANGELOG §1 三处订正（函数名、`terminal_open_failed` 描述、超限文案）；TEST-REPORT §1 同步到 2e7e4e6（顶层 Test 函数 234 个）；`install.sh` 文件头 v0.3.2→v0.4.0-dev；deployment.md 的 `make docker-up` 解释按实情改；entrypoint SIGTERM 优雅停止改 exit 0 且 `$@` 透传（有参数时 `exec` 之，如 `docker run <image> sh` 调试；无参数跑默认双进程）；security.md“均不在 v0.3.1”→“均不在 v0.4.0-dev”；`.env.example` 的 `WAKEHUB_AGENT_SUBNET=192.168.1.0/24` 改为注释掉的示例行；upgrade.md 备份校验命令改为先解包 `wakehub-backup-<timestamp>.tar.gz` 再 `sqlite3 … integrity_check`；TEST-REPORT §7 的“GOPROXY 没生效”改为“待测试 N1 复核”，不再写成定论。
- **回归测试（新增 15 个 Go 测试 + 27 个 Vitest）**：Go——`TestSessionAuthOversizedFirstFrame`（10MB 首帧 close 1009）、`TestSessionPongSurvivesBlockedStdin`（2MB 粘贴 + pong 存活）、`TestSessionIdleTimeoutSendsSingleExit`（空闲超时只一条 exit）、`TestSessionConcurrentFinishNotBlocked`（输掉的 finish 1 秒内返回、`OnClose` 恰好 1 次）、`TestSessionDialCancelledByRequestContext`（取消请求 ctx 后拨号立即取消）、`TestSetSSHHostKeyFingerprintFirstWriterWins` + `TestSetSSHHostKeyFingerprintConcurrent`（20 路并发恰好一个胜出）、`TestAgentScopeCIDRsInvalidSubnet/InvalidNetworkCIDR/Valid`（新建 `scope_test.go`）、`TestDialBudgetRespectsDeadline`、`TestTerminalDialRereadsDevice` / `TestTerminalDialDeletedDevice`、`TestTerminalNoAuthNoDial`（更新：无 auth 断开不再记失败）；压力测试——`TestSessionSlowClientBackpressure`（T6：输出洪泛 + 不读的 WS 客户端，写超时后会话以 closed 结束、goroutine 归零）、`TestTerminalConcurrentSessionLimit`（T7：20 路并发开会话，恰好 10 个成功、10 个报已达上限、无超卖，关闭后计数归零、可再开）。Vitest——`terminalInput.test.ts`（11 个：100KB 切片、中文按码点切、emoji 代理对不拆开）、`terminalOutput.test.ts`（5 个）、`terminalSelection.test.ts`（+11 个：`cellColToCharIndex` 各格、长按选词完整链路 4 个、`pointToCell` padding 4 个）。另修测试脚手架竞态：`testWSClient`（terminal 包）与 `terminalWSClient`（api 包）的读循环自动回 pong 与主协程发送并发写 gorilla 连接，加 `writeMu` 串行化（仅改测试文件）。
- **修测试时发现的 flaky（已修，生产代码无问题）**：`TestSessionPongSurvivesBlockedStdin` 在全量 `-race` 下失败一次（`write: broken pipe`，发 WS 消息时服务端已关连接）：根因是测试把 pong 超时压到 600ms，`-race` 全量并行（1.5 核共享 CPU）下调度延迟击穿窗口，pong 回复晚到即误判——用 3 个 CPU 空转进程复现（3 次里 1 次同款失败）。修法：超时参数放大到 PingInterval 500ms / PongTimeout 3s / WatchdogInterval 250ms、等待 16 秒（仍 >5 倍超时，旧实现必在 3 秒内误判）；放大后 CPU 满载下 `-race -count=3` 全过。生产 pong 超时 90 秒不受影响。
- **未修**：F-04 组合字符/ZWJ emoji 选词换算（待验证 xterm buffer 真实存法，见 TEST-REPORT §8 S-01）；F-12 密码字符串残留 `connect()` 闭包（设计限制，JS 字符串无法清零）；F-14 TerminalView.vue 零组件测试（F-06/F-07/F-08/F-09/F-10/F-11 的组件状态机部分只有 typecheck + build 覆盖，S-04 建议组件测试层补或留待真机验收）；B-P3-7 回环 127/8 放行是刻意允许（文档已明确）；T10 未完全闭环（只核对关机路径 ctx 均带 deadline，Agent 侧 `hub.go:736` dispatch ctx 未完整追踪——改动只在调用方 deadline 内收紧，对任何调用方都安全）。
- **已知限制（确认，不改）**：断开后打字静默丢弃、无自动重连、无会话复用、密码不进 URL/日志/存储；终端走服务端直连、不走 Agent（B-P2-4 决定见上）；禁用/吊销 Agent 不影响终端。
- **验证**：见 TEST-REPORT §8（审计后全量重跑 + 压力测试记录）。

## 14. 全站走查后修 bug（用户要求“有问题就修”，2026-12-06）

用户在公网部署上全站走查一遍，确认 7 项问题，后端路修其中 3 项（前端路另修其余 4 项）。

- **终端输错 SSH 密码 15 秒以上无报错（已修，根因在服务端 + 前端缓解）**：**订正**：后端路初版结论“服务端行为已正确、根因在前端不显示 error 帧”是错的——主 agent 读 x/crypto v0.28.0 源码核实：`ClientConfig.Timeout` 的文档就是“只管 TCP 拨号”，只在 `ssh.Dial` 里用 `net.DialTimeout`，`NewClientConn` 全程不设 deadline；而 `DialSSH` 自己拨号、不走 `ssh.Dial`，所以之前写的 `Timeout: dialBudget(ctx)` 是死的，`dialCtx` 也只约束 `DialContext`——握手/认证（PAM 失败延迟 + keyboard-interactive 重试）在真机上无上限，实测 15 秒+。进程内测试服务器拒错是瞬时的，所以旧测试 `TestSessionAuthWrongPassword`（10 秒窗口）与新加的 `TestSessionAuthWrongPasswordErrorPrompt`（5 秒）都量不出来。**修法（后端）**：`DialSSH` 在 `NewClientConn` 前按 `dialCtx` 的 deadline 给连接设 deadline、成功后清掉，总耗时卡在调用方 ctx 的剩余预算内（默认 10 秒），预算本身不变；删掉死的 `Timeout` 字段并修正注释。回归测试 `TestDialSSHStalledAuthTimesOut`（internal/sleep）：服务器认证回调先睡 20 秒模拟停滞 PAM、调用方预算 3 秒，修好后 3.00 秒以 i/o timeout 失败；反向验证（stash 掉修复）旧代码 20.02 秒才返回且竟成功。**前端缓解**：连接中加“取消连接”按钮（复用 `disconnect()`，晚到的 error/onclose 被 F-06 身份守卫挡掉）；error 帧本身服务端一直发、前端收到就显示，信号链没断过。
- **前端 4 项（已修）**：① 设置“关于”`WakeHub v0.3.3` 字面量改动态 `v{{ stats?.version }}`，grep 全仓库确认 web/src 再无写死版本号的展示文案；② 扫描“查看最近扫描”加反馈：store 加 `recentLoading` + `recentRefreshedAt`（并发调用合并为一次），按钮显示“刷新中…”并禁用，空态显示“暂无扫描记录。最近刷新：…”；③ 页脚版本：`serverHealth` 跟踪 `version`（复用已有 60 秒轮询，零新增请求；失败/重置时清掉不展示过期版本），App.vue 公共页脚全页显示，仪表盘重复的那行删掉；④ 日志行内加操作者（`max-w-28 truncate` + title 悬停全名）。Vitest 新增 5 个（scan store 4 个：成功/loading/并发合并/失败保留旧值；serverHealth 补 1 个：成功记版本/失败清版本/reset 清版本）。
- **日志筛选下拉补终端动作（已修，主 agent 补）**：`KNOWN_ACTIONS` 原先未收录任何终端动作，新动作 `terminal_close_failed` 进不了筛选下拉。补齐 `terminal_open` / `terminal_open_failed` / `terminal_close` / `terminal_close_failed` 四个（仅作下拉选项，列表渲染不受影响）。
- **裁决记录**：后端路初版把输错密码的根因定在前端，主 agent 以 x/crypto 源码 + 反向验证推翻，改为服务端修治本、前端加取消按钮缓解；两路报告里的其他结论（PC 检测、关闭映射）复核无误。
- **离线 PC 状态检测 30 秒+（未修：代码上证不明）**：逐段算过上限——前端 `check()` 单次 fetch、无重试，`refreshAll` 有重入 guard；服务端 `handleCheckDevice`（`router.go:1494`）以 `TaskTimeout`（默认 15 秒）为 ctx 调 `hub.Dispatch`，`Dispatch` 的 select 即以该 ctx 为限、WS 写限 5 秒；Agent 侧任务超时 10 秒、单方法检测 ping 2.5 秒 / TCP 2 秒 / ARP 3 秒、并发上限 8（超限立即回 `agent busy`，不排队）。单次检测按理不超过 15 秒；能超过的唯一代码路径是三段 DB 写（`UpdateDeviceStatus` ×2 + `recordAudit`，各带 5 秒 busy_timeout）在锁竞争下叠满——病态求和正好 30 秒，但无证据表明三段都顶满。已排除：前端重试/重入、Agent 侧检测超时叠加、任务排队、派发 ctx 未传导。还剩的可能：① 部署 `.env` 改大了 `WAKEHUB_SERVER_TASK_TIMEOUT`；② Agent 未及时回包致派发顶满 15 秒 + DB 写 stall；③ 浏览器计时的起点含页面初载。需真机计时复现（见 TEST-REPORT §9）。
- **超时断开的终端仍标“成功”（已修）**：`audit.ResultOf` 只按动作名 `_failed` 后缀派生结果。改法：关闭审计动作按结束原因选——`closed` / `ssh_closed` 仍记 `terminal_close`，`pong_timeout` / `idle_timeout` / `error` 改记 `terminal_close_failed`（`internal/api/terminal.go` 新增 `terminalCloseAction`）。不改 `ResultOf`、不新增存储列，`result=failed` 筛选（`LIKE '%\_failed'`）自动容纳；命名遵循契约 §1.6 的对称 `_failed` 惯例（`device_check` / `device_check_failed` 同款），§9.1 派生规则本就是通用后缀规则；v0.2.0 契约未列终端动作（终端是 v0.4.0-dev 新增），词汇以 `docs/api.md` 为准，已同步。前端 `KNOWN_ACTIONS` 也已补齐四个终端动作（见下）。回归测试：`TestTerminalCloseAction`（映射表）+ `TestTerminalCloseFailedAuditResult`（写两行再按 result 筛，failed 侧只含新动作且 result=failed）。缺口：handler 用默认超时（空闲 10 分钟 / pong 90 秒），无超时注入口，异常关闭的端到端审计断言未覆盖——映射函数即 handler 选动作的唯一位置，另有 `TestTerminalHappyPath` 断言正常关闭仍记 `terminal_close`。

## 15. 终端滚动条漏藏（用户 iPhone 真机反馈，2026-12-06）

用户在 iPhone 上拖动终端时，右缘两条竖条几乎每次都被触发，拖动扩选没法用。定因（读 xterm 源码 + 用户截图）：① 终端右缘最长那条灰色竖条是 xterm 自带的自定义滚动条滑块（`.scrollbar > .slider`，VS Code 式淡入淡出、可拖动），不是 iOS 系统的；之前藏滚动条的 CSS 只藏了浏览器原生的 `::-webkit-scrollbar`，对它完全无效；② 最右侧最细那条是整个页面的滚动指示条——防滚动串联的 `overscroll-behavior: contain` 只写在了 `.xterm-scrollable-element` 上，但 xterm.css 里 `overflow-y: scroll` 的是 `.xterm-viewport`，规则写错了元素，页面照样跟着滚。修法（仅 CSS，`web/src/views/TerminalView.vue`）：触屏（`pointer: coarse`）下把 xterm 自定义 `.scrollbar` 整个 `display: none`；`.xterm-viewport` 的原生滚动条也藏掉；`overscroll-behavior: contain` 两边都写。电脑端（细指针）不受影响，滑块保留。另订正了代码里“`.xterm-viewport` 是空覆盖层”的旧注释。待用户 iPhone 真机复验（拖动时两条竖条是否消失、正常滚动与长按拖动扩选是否正常）。

- **页面滚动指示条仍在（2026-12-06 12:30，用户重建后录屏复验）**：cf71db8 藏掉 xterm 滑块后，用户重建并录屏 12 秒逐帧复验：右缘竖条仍在、键盘弹起时顶栏被顶出半截，页面本身还在滚。定因：录屏里的条已不是 xterm 滑块，而是页面滚动指示条——键盘弹起时可视区约 560px，文档仍按 852px 算，页面可滚约 30–290px。上一轮键盘弹起修复只去了 `.app-frame` 的 `min-height: 100vh` 下限，漏了 `.app-shell` 的 `min-h-screen`（100vh）与文档流里的 `.app-footer`（约 30px）。补修（仅 CSS）：`html.terminal-kb-open` 下壳的下限也去掉、页脚不占位、并直接锁死文档滚动（`overflow: hidden`，终端滚自己的回滚区不受影响）；收起键盘后恢复原样。待用户 N1 重建后再次录屏复验。

- **指示条只在键盘收起时出现（2026-12-06 13:18，用户重建 0751a12 后录屏 20 秒复验）**：逐帧测量：键盘弹起后拖动，右缘 x≈709–713 的竖条已消失（0751a12 的页面锁在键盘弹起时生效）；但键盘收起时拖动，竖条仍在（y≈190–1450，横贯全屏，证实是页面指示条）。定因：锁只绑了键盘弹起，收起时文档仍比可视区高约 113px（容器 100dvh-7rem + 顶栏 + 底部 88px 预留 + 页脚），页面仍可滚。修法：锁改挂终端路由挂载期（`html.terminal-locked`，onMounted 加、onUnmounted 摘，离开路由恢复，其他页不受影响），三条规则（壳下限归零、页脚不占位、文档 `overflow: hidden`）随之改挂新类；键盘弹起的两条旧规则不动。待用户 N1 重建后再次录屏复验（重点：键盘收起时拖动）。

- **键盘弹起时拖动仍整页回弹（2026-12-06 13:26，用户重建 7294972 后录屏 60 秒复验）**：120 帧逐帧测量：键盘收起时拖动竖条已消失（`terminal-locked` 生效）；键盘弹起时拖动，右缘竖条间歇出现（y≈114–820，顶栏跟着滑出去、松手弹回来）——不是文档滚动（`overflow: hidden` 已锁死），是 iOS 的橡皮筋回弹：键盘弹起时可视区（约 560px）比布局区（852px）小，拖动在终端回滚到头时整页跟着晃。`overscroll-behavior: contain` 只拦串联、不拦回弹。修法（仅 CSS）：终端 viewport 与 scrollable-element、以及文档层（`html.terminal-locked`）的 `overscroll-behavior` 一律改 `none`（边界既不串联也不回弹，终端滚到头就停死）；键盘弹起的两条旧规则里 viewport 的 `contain` 也同步改 `none`。待用户 N1 重建后再次录屏复验（重点：键盘弹起时拖到顶/到底）。

- **键盘弹起时拖动仍平移（2026-12-06 13:36，用户重建 c62bf9f 后录屏 55 秒复验）**：111 帧逐帧测量：键盘收起/输入框未聚焦时拖动竖条已消失（`terminal-locked` 生效）；键盘弹起时拖动，右缘 x≈709–713 竖条仍间歇出现（y≈114–820，顶栏跟着滑出又回来），t=6–7 秒（输入框刚聚焦、键盘收起态）还出现过一次横贯全屏的竖条（y≈183–1450）。结论：`overscroll-behavior: none` 没拦住——这是 iOS 键盘弹起时可视区平移（`visualViewport.offsetTop`），浏览器层的手势，不是 CSS 滚动串联；meta 里 `interactive-widget=resizes-content` 早已写了，iOS Safari 不认（WebKit bug 259770，26.5 前都不支持），走不通。另：本轮读 xterm 6.0.0 源码（`src/browser/Viewport.ts`）纠正了一个旧结论——`.xterm-viewport` 只是外层容器（CSS 里虽写 `overflow-y: scroll`，但装的内容不溢出、本身不滚；89d0e4a 已证实改它 `scrollTop` 是空操作），真正滚动的是它里面的 `.xterm-scrollable-element`（VS Code `SmoothScrollableElement`，滚动位置存在 buffer 的 `ydisp` 里）；cf71db8 时称它是“原生滚动容器”是误判，已订正（连带代码里样式块的旧注释）。修法（JS，不再是 CSS）：终端框上单独挂非 passive `touchmove` 监听（`onEdgeGuardTouchMove`，onMounted 挂、onUnmounted 摘），只在回滚到顶/到底后再往外拖时 `preventDefault`；边界用 buffer 状态判定（新 util `shouldBlockEdgeDrag`：`viewportY/length/rows`，纯内存取值，不读 DOM、不触发布局），终端还能滚时完全不动手，原生滚动不受影响；长按扩选期间不插手（`onDragExtendTouchMove` 负责）。第一版曾写成读 `.xterm-viewport` 的 `scrollTop`，自查发现它恒为 0、会把所有拖动都拦死（终端滚不动），已在推送前改成 buffer 版。待用户 N1 重建后再次录屏复验（重点：键盘弹起时拖到顶/到底、拖动是否还顺滑、长按选词是否正常）。

- **边界守卫没拦住（2026-12-06 14:05，用户重建 899b2bb 后新录 31 秒复验）**：64 帧逐帧测量：键盘收起时拖动竖条已消失；键盘弹起时拖动（t≈24.5–29.5 秒），终端区竖条仍在（x≈709–713，y 从 114 移到 349 再回 114，跟着拖动走），顶栏跟着滑出（t≈25.5–27 秒、28.5–29.5 秒顶栏消失），键盘收起后顶栏仍未回来（t=30–31.5 秒，`offsetTop` 卡住，WebKit bug 297779）。结论：守卫的 `preventDefault` 没拦住——iOS 可视区平移是浏览器层的手势，不认页面的 `touchmove` `preventDefault`（与 CSS 拦不住是同一层原因）。部署已核对无误（线上 TerminalView chunk 哈希 = 本地 899b2bb 构建），不是没装上。剩下的路只有一条：`touch-action: none` 让浏览器根本不启动平移手势、滚动全由 JS 接管（`term.scrollLines`），但原生滚动的惯性就没了，拖起来会变生硬，且长按选词要另作区分；改动不小、本地测不了。等用户定夺：是试这一条，还是就此打住（只剩键盘弹起时拖动出竖条 + 顶栏滑动，松手即回；键盘收起时已全好）。

- **就此打住（2026-12-06 14:10，用户让助手定夺，助手决定停）**：不再试 `touch-action: none`。理由：竖条只在键盘弹起时拖动出现、松手即回，终端本身（滚动、输入、长按选词）都正常；键盘收起时已全好。剩下的路子要拿滚动手感去换——JS 接管滚动会丢掉原生滚动的惯性，拖起来变生硬，而滚动是天天用的东西，拿它换一个只在拖动时出现的竖条不值；且改动不小、本地测不了，又要一轮重建 + 录屏，回报不确定。五轮修好的部分保留：xterm 自定义滑块已藏、页面已锁死、键盘收起时拖动已无竖条；边界守卫（`899b2bb`）留着——它在回滚边界拦手势是无害的（到顶/到底时本来就没内容可滚），不值得为删它再重建一次。终端就保持当前部署（`899b2bb` + 文档 `ed08629`）继续用。
- **GPT 任务书第一阶段 A/B 实验（2026-12-06 14:37，用户批准开工，只做第一阶段）**：用户把问题说明拿去问 GPT，GPT 回了一份五阶段任务书；助手评估后建议只先做第一阶段（最小 CSS 实验，不直接上 JS 滚动；A、B 都无效就停）。实现方式按助手提议改了两处：① A、B 不分两次重建，一次构建用 URL 参数切换（`?touch=a` 走 A 方案 `pan-x pinch-zoom`、`?touch=b` 走 B 方案 `none`，无参数仍是现行 `pan-y`）；② `?vv=1` 显示 visualViewport 调试条（实时 `offsetTop`/高度/键盘状态/当前方案，100ms 刷新，`top` 跟着 `offsetTop` 走贴在可视区顶边，`pointer-events: none` 不挡手势），否则录屏里看不到任务书要求记录的 offsetTop/height 数。新增 `web/src/utils/touchExperiment.ts`（参数解析 + 调试条文案，纯函数）及测试 11 个；TerminalView 接线（类绑定 + 调试条 + 100ms 刷新定时器，卸载时清掉）。验证：typecheck 干净、Vitest 172/172（16 文件）、构建通过，产物 CSS 含 `touch-action:pan-x pinch-zoom` 与 `touch-action:none`。注意：A/B 下浏览器不再接管垂直手势，终端原生滚动随之停掉——这是实验要验证的（只看竖条与顶栏是否还动，不要求内容能滚），不是 bug。待用户 iPhone 真机分别测基线（`?vv=1`）、A、B 三组。
- **2026-12-06 14:47 录屏 vid7（26.5 秒，53 帧）**：用户发来录屏，但未带参数——53 帧里调试条一次都没出现，测的是新构建的默认 `pan-y` 基线，不是 A/B。重建本身已证实成功（线上新 chunk 含实验代码、旧 chunk 已不存在）。基线结果与旧版一致：键盘弹起时拖动仍出页面指示条（x≈710–712，t=12–14 秒 y≈114–548，t=24 秒 y≈322–741），页面整体平移；键盘收起后顶栏恢复，未见 offsetTop 卡住。测量纠正：逐帧扫描须把键盘右缘（y≈981–1501，键盘弹起即有）与页面指示条分开量，前者是误报。待用户用三条链接（基线/A/B）重测。
- **第一阶段 A/B 实验结论：A、B 均无效，按任务书规则停表、不做第二阶段 JS 滚动（2026-12-06 15:03，三段录屏逐帧复验）**：基线（vid8b，`touch=—`，19.5 秒）：拖动时页面平移 `top=429`（t=5.5 秒，顶栏完全滑出、底栏露出），指示条随拖动移动（y 247–681 → 349–768）。A（vid8a，`touch=A`，23.9 秒）：`top=380`（t=15.0 秒，顶栏滑出、底栏露出），t=21.0 秒更有一次严重平移（顶栏与调试条都滑出屏外、留出大片空白）；但也有 `top=0` 的时段（t=12.0–14.0、20.5）。B（vid8c，`touch=B`，27.8 秒）：`top=300`（t≈16.77 秒，瞬态、0.5 秒内弹回 0），另有约 6 秒连续拖动 `top=0` 无平移（t=9.43–15.73）。三组共同点：指示条在键盘弹起拖动时都出现，且**指示条与平移可分离**——`top=0` 时指示条仍在（A 的 t=12.0–14.0、B 的 t=15.0–15.5），说明指示条是 iOS 在拖动时画出的文档滚动指示（文档比可视区高），touch-action 管不住它；平移也未被根除，只是频率大降（基线约 70% 的拖动时间在平移，A 约 15%、B 约 7%）。结论：A、B 均未达到验收标准（平移、竖条、顶栏滑出三项须全无），按任务书第一阶段决策规则停表，不做第二阶段 JS 滚动。残留平移的触发点未定（可能起于终端框外的拖动，或键盘弹起时的可视区平移手势本身就不受 touch-action 管辖），不再追。另：平移瞬间调试条读数 `h=in`、`kb=关` 是 Safari 在手势中途上报视口值的瞬态假象（键盘实际仍开着），不是 visualViewport.ts 的 bug（其监听与清理已核对无误）。实验代码（touchExperiment.ts、`?touch=`/`?vv=1`）无参数时行为与现行一致，留着不动，不值得为删它再重建；终端保持当前部署（`1305d91`）继续用。

## 16. 最终冻结前审查与修复（用户发任务书，2026-12-06）

用户 15:09 下达最终冻结前审查任务书：四路并行复查（后端、安全、前端、部署与数据安全）+ 全量测试重跑，目标是确认能否冻结当前版本。结论：**无 P0/P1，4 个 P2 + 1 个 P3（任务书 §5.2 明示可修）已修完并配回归测试；其余 P2/P3 记为已知问题/已知限制（见 `docs/AUDIT-v0.4.0-dev-final.md`），修完即可冻结**。本轮改动只修小而明确、有证据的问题，不动数据库结构、API 契约与依赖；iOS Safari 竖条问题已于 15:03 结案，本轮只确认实验代码无回归（无参数时 `touch-action` 仍为 `pan-y`、调试条不渲染、100ms 定时器不启动）。

- **F-01（P2，安全）：回环自动批准只认“直连回环”**。旧逻辑：`handleAgentWS` 把 `ClientIP(r)` 传给 `AuthenticateAgent`，回环判定看 XFF 解析出的 IP——配置了 `WAKEHUB_TRUSTED_PROXIES` 且攻击者知道入网 token 时，经 Cloudflare 转发、发 `X-Forwarded-For: 127.0.0.1`（Cloudflare 只追加不剥离）即可绕过审批自动获批。注意：直接改用 `RemoteAddr` 是错的——本机 cloudflared 转发的远端请求对端也是回环，反而会把所有隧道流量都当成本机。修法：`AuthenticateAgent` 增加 `directLoopback` 参数（TCP 对端是回环地址**且**请求未带 `X-Forwarded-For`，由 `handleAgentWS` 的新函数 `directLoopbackConn` 按原始请求算出）；审计与握手记录仍用 `ClientIP`（真实客户端 IP）；删除已无用的 `isLoopbackIP`。本机 Agent 直连 `127.0.0.1`、不带 XFF，仍正常自动批准。回归测试：`TestLoopbackAutoApproveRequiresDirectLoopback`（Hub 层：XFF 伪造回环走 pending、直连回环自动批准）与 `TestLoopbackAutoApproveRequiresDirectConnection`（握手层：可信代理 + 伪造 XFF 时走 pending、不带 XFF 时自动批准）；反向验证：条件改回只看 ClientIP / 改回恒真时新测试如期失败。另更新了 `TestAgentManagementAPI` 顶部注释（旧注释称“回环自动批准只看 ClientIP”已过时）。

- **F-02（P2，数据安全）：`backup.sh` 备份单容器密钥文件 + 恢复新增 `--include-secrets`**。旧逻辑：备份包只含 `wakehub.db` + `.env`；单容器自动生成的 `.secret_key` 只在数据目录里，数据目录丢失后恢复的库内 SSH 密码无法解密、须逐台重填。修法：备份时把 `.secret_key` / `.enroll_token`（若存在）一并打包（宿主机文件形态从数据目录取，命名卷形态从卷内拷出）；恢复新增 `--include-secrets`，默认不恢复密钥文件（与 `.env` 的 `--include-env` 同理，须与同包数据库配套使用，恢复会覆盖当前密钥文件并有提示）。验证（沙箱，无 Docker，宿主机文件形态实测）：备份包内含四项；无 `--include-secrets` 恢复时数据库恢复、密钥文件不恢复并有提示；带 `--include-secrets` 恢复时密钥文件恢复、内容一致、权限 0600；无密钥文件时备份正常（包内只有库 + `.env`）。命名卷形态的密钥拷出/写回与 `write_db_to_volume` 同模式，沙箱无 Docker 未实测、只做代码核对。

- **F-03（P2，部署）：`backup.sh` helper 镜像在 `docker compose down` 后仍可用**。旧逻辑：`docker_helper_image()` 只查 `wakehub-agent-local` / `wakehub-server` 容器镜像，`down` 后（容器已删）备份/恢复直接 die。修法：容器查不到时回落到本地已有的 `wakehub:0.4.0-dev` 镜像（与 `migrate-agent-volume.sh` 的回落一致）；本地也没有该镜像时报错信息改为提示先 `up` 再备份/恢复。验证（桩 docker）：无容器 + 本地有镜像 → 回落 `wakehub:0.4.0-dev`；无容器 + 本地无镜像 → 返回 1；有 `wakehub-server` 容器 → 仍取容器镜像。

- **F-04（P2，部署）：`install.sh` 模式 2 保留已有 Agent 配置**。旧逻辑：切到模式 2（仅 server）写新 `.env` 时不写任何 Agent 变量；再切回模式 1 时 Agent ID 回落默认 `agent-home-lan`，重注册为另一行，旧行离线、旧行绑定的设备唤醒 502 `agent_not_found`，且新 ID + 旧 token 文件组合会触发 token 失效问题。修法（沿用模式 3 已有的“保留旧值”模式）：模式 2 只写非空旧值（6 个 Agent 变量），无旧 `.env` 的全新模式 2 安装与原来一致（不写）；空子网不写（v0.3.3 问题 18 仍适用）。验证（桩 docker + 喂 stdin，前后对照）：原版模式 2 写出的 `.env` 无 Agent 变量；修后 6 个全保留；全新模式 2 安装仍不写 Agent 变量。

- **F-05（P3，前端，任务书 §5.2 明示“存在明确错位就提供最小修复及测试”）：组合字符 / ZWJ Emoji / VS16 长按选词换算错位**。旧逻辑：`charRangeToCellRange` 与 `cellColToCharIndex` 按格推进时，一格只消耗 1 个（BMP）或 2 个（代理对）字符下标；但 xterm 会把组合字符（如 `e` + `◌́`）、ZWJ Emoji（如 👨‍👩‍👧）、VS16（如 ❤️）叠进同一格，一格含多个码点——点组合字符后的词会错位（点 `t` 得字符 2 而非 3，回退整行；点 ZWJ 后的 `t` 得字符 6 而非 9，错选 Emoji 族）。修法（纯函数，`web/src/utils/terminalSelection.ts`）：`CellWidthLine.getCell` 增加可选 `getChars()`，每格按该格实际字符数推进（`cellCharsLength`：优先 `getChars().length`，空单元格兜底 1，无 `getChars` 时沿用代理对启发式）；非组合格的行为与旧版完全一致，纯中文与单个 Emoji 行不受影响。回归测试新增 10 个（组合、ZWJ、VS16、多组合音标叠加各 2 个方向 + 2 个完整链路）；反向验证：删掉 `getChars` 分支后 10 个新测试如期失败、38 个旧测试仍过。

- **测试稳定性（非产品缺陷，两处）**：`TestAgentManagementAPI` 轮询 5s → 15s（本轮全量与 race 执行中该测试偶发失败——吊销后 5 秒内状态未由 `connected` 回落为 `approved`；隔离 3/3 通过、整包复跑通过，定性为异步会话清理的时序抖动；race 下 api 包耗时是非 race 的 12 倍，5 秒窗口更易超时）；`TestSessionClosedClientFails` 等 error 消息 10s → 30s（修复后首轮 race 执行中该测试偶发超时 10.01 秒、未收到任何输出，隔离跑 0.01 秒通过，定性为全套件 race 负载下消息投递延迟）。只改测试（轮询 deadline），清理与 error 路径本身正常 1 秒内完成，15s / 30s 仍是有意义的上界，永不发生时测试照样失败。修后 race 全量重跑 15 包全过、0 数据竞争。

- **文档**：`docs/migration-002-003.md` 备份/回滚命令的裸卷名 `wakehub_data` 改为 `$(basename "$PWD")_wakehub_data`（真实卷名带工程前缀），备份命令末尾的 `; true` 改为 `rc=$? … exit $rc`（主库 `cp` 失败不再被掩盖，`-wal`/`-shm` 仍可选）；`docker-entrypoint.sh` 用法示例与标题版本号 `0.3.3` → `0.4.0-dev`；`docs/upgrade.md` 当前版本指引 `v0.3.x` → `v0.4.0-dev`（标题、当前升级路径、文内引用三处，历史版本引用不动）；`docs/deployment.md` 备份一节补充 `--include-secrets` 与 helper 回落说明，常见问题新增“Agent token 文件失效后反复 401/403”的恢复方法（删 `agent-token` 后持入网 token 重入网）。

- **未修（记入最终审查报告，由用户定夺）**：Agent token 文件失效后永久 401/403 不自愈（D-F-03，代码层自愈改动涉及重连语义，需用户定夺；文档已写明手动恢复方法）；Wake verify 单轮 ctx 不随剩余时间收紧（B-F-02，最多多等 15 秒，仅影响响应时长）；恢复时不校验备份包数据库完整性（D-F-05，有 `.bak` 回滚兜底）；“新凭证已保存”在 token 文件写失败时仍打印（D-F-06，仅日志误导）；入口 SECRET_KEY 覆盖不可逆（D-F-07，既有设计）；`.migrate-bak-*` 无轮转（D-F-08，家务性）；终端组件测试缺失（F-14 旧项，需新增测试依赖，冻结前不动）；离线 PC 30 秒+ 检测（无明确代码缺陷，保留待观察；线上实测 2.7 秒）；密码字符串残留（JS 字符串无法保证清零，已记为设计限制）。

## 17. 全功能核查与侧栏 Agent 计数修复（2026-12-06，用户要求冻结前逐项核查）

用户重建到 `277cf5d` 后要求逐项核查全部功能再冻结。云端浏览器 16:19–16:23 全功能核查 9 项，8 项与预期一致，1 项真实缺陷（F-16，见下）。其余未测：唤醒/睡眠未实际点击（会改变真实设备状态）、终端 SSH 连接未输密码（由用户 iPhone 真机复验）、新扫描未发起。

- **F-16（P3，前端，显示问题）：侧栏 Agent 计数在整页加载时经常卡在 0/0**。根因：`App.vue` 的 `onMounted` 只在 `auth.me` 当时已就绪才调 `agents.load()`；但 `auth.me` 由路由守卫里的 `restore()` 异步填充（`api.me()`），挂载时通常还没回来，`load()` 被跳过；而 `auth.me` 的 watcher 只启停健康轮询、不拉 Agent 列表，60 秒健康轮询也只在“服务由故障恢复”时才重拉——于是那次没取到就整页生命周期都停在 0/0（直到进节点页或健康恢复）。云端核查实测：仪表盘/设备/节点整页加载 1/1，日志整页加载 0/0（8 秒后仍 0/0），设置三次整页加载均为 0/0，终端页加载 7 分钟仍 0/0；同一标签页内页内跳转时计数保持不变。修法（最小改动，`web/src/App.vue`）：把 `agents.load()` 移进 `auth.me` 的 watcher（`me` 变真时拉一次，`immediate: true` 覆盖挂载时已就绪的情况），删掉 `onMounted` 里的挂载时调用（避免重复拉取）；节点本身在线状态不受影响（节点页与仪表盘统计一直显示 1 个在线）。验证：typecheck 干净、Vitest 182/182、构建通过；线上复验待用户重建后由云端浏览器逐页核对侧栏计数。组件级回归测试未加（需新增测试依赖，冻结前不动，与 F-14 同理，线上复验即回归验证）。
