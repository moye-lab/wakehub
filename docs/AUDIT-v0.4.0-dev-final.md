# WakeHub v0.4.0-dev 最终冻结前审查报告

- 审查时间：2026-12-06 15:10–15:50（CST）
- 任务书：用户 2026-12-06 15:09 下达的「最终冻结前审查任务书」
- 审查基线：分支 `main`，HEAD `f13e78889fc42707bba99c011df4cd79c844ac56`（工作树干净）
- 审查方式：四路并行复查（后端与安全、前端、部署与数据安全、测试执行）+ 修复轮；后端 Go 代码自修复轮 `cfe6f06` 后未动，其后改动只在前端（`TerminalView.vue`、`terminalEdgeGuard.ts`、`touchExperiment.ts`、CSS）与文档，故复查有针对性：重点核对 `cfe6f06` 修复是否仍在、前端三轮改动是否引入回归，任务书第三部分逐项核对均对着真实代码做，不只看测试文件存在与否。
- 审查结论见 §A；修复记录见 §E；测试记录见 §D 与 `docs/TEST-REPORT-v0.4.0.md` §10；变更记录见 `docs/CHANGELOG-v0.4.0.md` §16。

## A. 总体结论

**可以冻结当前版本（本轮修复后）。**

理由：本轮四路复查共发现 4 个 P2 与 11 个 P3，无 P0、无 P1；4 个 P2 中 3 个代码问题（F-01、F-03、F-04）与 1 个数据安全问题（F-02）均已修完并配回归测试；1 个 P3（F-05，组合字符选词错位）按任务书 §5.2 明示“存在明确错位就提供最小修复及测试”修完；2 个文档类 P3（F-12、F-13）已修。唯一未修的 P2（F-06，Agent token 文件失效后不自愈）已有明确的手动恢复方法并写入部署文档，其代码层自愈改动涉及 Agent 重连语义、须用户定夺，不阻塞正常使用；其余未修项均为 P3（已知限制/家务性/既有设计），不影响正常使用。修复后全量测试全部通过：`gofmt` / `go vet` 干净；`go test` 15/15 包、255 个测试全过；`go test -race` 15/15 包全过、**0 处数据竞争**；前端 typecheck 干净、Vitest 182/182、构建通过。符合任务书 §10 F 的冻结标准（无 P0/P1，且不存在影响正常使用的数据安全问题）。

注意：沙箱无 Docker、无局域网，Docker 实际构建与启动、真实 SSH 协议 E2E、命名卷形态备份恢复、数据库迁移、N1/iPhone 真机一律**未验证**（见 §D.3）。冻结的意思是代码层面可以停了，不再改；按既有流程，用户仍须在测试 N1 上重建并做 iPhone 真机复验（长按选词、拖动扩选、终端连接等），那是部署验证，不是代码审查。

## B. 问题清单

编号说明：F-01～F-05 为本轮修完的代码问题；F-06～F-11、F-14 为未修（记为已知问题/已知限制）；F-12、F-13 为修完的文档问题；F-15 为修完的测试稳定性问题；O-01～O-04 为观察项（非缺陷，不改）。

### F-01（P2，已修）——回环自动批准信任 XFF 解析的 IP，可被伪造绕过审批

- **文件与函数**：`internal/api/router.go:916`（`handleAgentWS`）→ `internal/agent/hub.go:267`（`AuthenticateAgent`，路径 2）→ `internal/agent/hub.go:311`（旧 `isLoopbackIP` 判定）。
- **触发条件**（三者缺一不可）：攻击者知道入网 token（`WAKEHUB_AGENT_ENROLL_TOKEN`）+ 服务端配置了 `WAKEHUB_TRUSTED_PROXIES`（含反代本机 127.0.0.1/32，见 `docs/deployment.md:224`）+ 反代把伪造的 XFF 首项透传（Cloudflare 只追加不剥离，客户端发 `X-Forwarded-For: 127.0.0.1` 即被保留为首项）。
- **实际影响**：远端攻击者持入网 token、经可信代理转发、伪造 XFF 首项为 127.0.0.1，即可绕过管理员审批直接自动获批并拿到 per-agent token；默认配置（无 `WAKEHUB_TRUSTED_PROXIES`）不受影响（此时 `ClientIP` 返回 TCP 对端，远端无法伪造回环）。
- **证据**：`handleAgentWS` 取 `ip := s.authSvc.ClientIP(r)` 传给 `AuthenticateAgent`；`AuthenticateAgent` 路径 2 用 `isLoopbackIP(ip)` 判定自动批准；`ClientIP`（`internal/auth/auth.go:394`）在直连方受信时取 XFF 第一个 IP。端到端利用未实测（需真实反代环境），判定依据为代码路径与 Cloudflare 的 XFF 追加行为。
- **修复建议**：回环判定改用“直连回环”（TCP 对端是回环地址**且**请求未带 `X-Forwarded-For`）。**注意：直接改用 `RemoteAddr` 是错的**——本机 cloudflared 转发的远端请求对端也是回环，反而会把所有隧道流量都当成本机；XFF 与 RemoteAddr 须两者缺一不可。
- **是否必须修改**：是。已修（见 §E F-01）。

### F-02（P2，已修）——`backup.sh` 备份不含单容器密钥文件，数据目录丢失后 SSH 密码无法解密

- **文件与函数**：`scripts/backup.sh`（`cmd_backup`）+ `internal/secret`（密钥用途）；密钥文件 `.secret_key` / `.enroll_token` 由入口生成在数据目录（`docker-entrypoint.sh`）。
- **触发条件**：单容器部署（`docker run -v ./data:/app/data`）+ 数据目录丢失/误删 + 用备份恢复。compose 模式不受影响（密钥在 `.env` 里，已备份）。
- **实际影响**：备份包只含 `wakehub.db` + `.env`；恢复后数据库回来了，但 `.secret_key` 是新生成的，库内所有已存 SSH 密码都无法解密，须逐台设备重填 SSH 密码。
- **证据**：`cmd_backup` 的打包成员只有 `wakehub.db` 与 `.env`（旧 `tar -czf … wakehub.db $([ -f "$work/.env" ] && echo .env)`）；入口在数据目录生成 `.secret_key`（0600）且只在单容器模式自动生成。
- **修复建议**：备份时把 `.secret_key` / `.enroll_token`（若存在）一并打包；恢复默认不恢复密钥文件（与 `.env` 的 `--include-env` 同理），须显式 `--include-secrets`，且须与同包数据库配套使用。
- **是否必须修改**：是。已修（见 §E F-02）。

### F-03（P2，已修）——`backup.sh` 在 `docker compose down` 后备份/恢复直接失败

- **文件与函数**：`scripts/backup.sh`（`docker_helper_image()`、`cmd_backup`、`cmd_restore`）；对照 `scripts/migrate-agent-volume.sh:74`（已有回落）。
- **触发条件**：命名卷部署 + 执行过 `docker compose down`（容器已删，属文档记载的正常停服务操作）+ 再跑 `backup.sh backup/restore`。
- **实际影响**：`docker_helper_image()` 只查 `wakehub-agent-local` / `wakehub-server` 容器镜像，容器不存在即返回 1，备份/恢复 die；`migrate-agent-volume.sh` 有 `wakehub:0.4.0-dev` 回落，`backup.sh` 没有。
- **证据**：`docker_helper_image()` 无回落分支；`cmd_backup` / `cmd_restore` 的 die 信息只提容器。
- **修复建议**：容器查不到时回落到本地已有的 `wakehub:0.4.0-dev` 镜像（compose 的 `image:` 名，`docker-compose.yml:49,107`）；本地也没有该镜像时报错信息提示先 `up` 再备份/恢复。
- **是否必须修改**：是。已修（见 §E F-03）。

### F-04（P2，已修）——`install.sh` 切到模式 2 再切回模式 1，Agent 身份丢失

- **文件与函数**：`install.sh` 第 5 节写 `.env`（模式 2 分支，`if [ "$MODE" != "2" ]`）；对照同一文件模式 3 的“保留已有 server 配置”模式。
- **触发条件**：模式 1（server + local agent）→ 模式 2（仅 server）→ 模式 1。模式 2 写新 `.env` 时不写任何 Agent 变量。
- **实际影响**：切回模式 1 时 Agent ID 回落默认 `agent-home-lan`，重注册为另一行 Agent，旧行一直离线、旧行绑定的设备唤醒返回 502 `agent_not_found`；新 ID + 旧 token 文件组合还会触发 F-06（token 失效）。
- **证据**：模式 2 分支不写 6 个 Agent 变量（注释称 v0.3.3 问题 18：空子网会让配置加载失败）；模式 3 分支已用“只写非空旧值”模式保留 server 配置。实测复现：原版 install.sh 模式 2 写出的 `.env` 无 Agent 变量。
- **修复建议**：模式 2 沿用模式 3 的模式，只写非空旧值（6 个 Agent 变量），无旧 `.env` 的全新模式 2 安装与原来一致（不写）；空子网不写（v0.3.3 问题 18 仍适用）。
- **是否必须修改**：是。已修（见 §E F-04）。

### F-05（P3，已修，任务书 §5.2 明示可修）——组合字符 / ZWJ Emoji / VS16 长按选词换算错位

- **文件与函数**：`web/src/utils/terminalSelection.ts`（`charRangeToCellRange`、`cellColToCharIndex`、`CellWidthLine`）。
- **触发条件**：终端行内含组合字符（如 `e` + `◌́`）、ZWJ Emoji（如 👨‍👩‍👧）、VS16（如 ❤️），且用户长按其后的词。纯中文与单个 Emoji 行不受影响。
- **实际影响**：xterm 会把多个码点叠进同一格（一格含多个 UTF-16 码元），但换算按格推进时一格只消耗 1 个（BMP）或 2 个（代理对）字符下标，导致点中位置算错：点组合字符后的 `t` 得字符 2 而非 3（落在空格上，回退整行）；点 ZWJ 后的 `t` 得字符 6 而非 9（落在 👧 代理对内，错选 Emoji 族）。
- **证据**：xterm.js 6.0.0 源码（`UnicodeV6.ts` 的 `BMP_COMBINING` 覆盖 ZWJ/VS16/组合音标，`wcwidth` 0；`InputHandler.print()` 把它们叠进前一格）；用真实函数与真实 xterm 格布局做的复现 5/5 命中（已删的临时验证，不在仓库内）。
- **修复建议**：`CellWidthLine.getCell` 增加可选 `getChars()`，每格按该格实际字符数推进（`cellCharsLength`：优先 `getChars().length`，空单元格兜底 1，无 `getChars` 时沿用代理对启发式）；非组合格的行为与旧版完全一致。
- **是否必须修改**：否（P3，非阻塞）。但任务书 §5.2 明示“存在明确错位就提供最小修复及测试”，且修复小而明确、已配回归测试，故已修（见 §E F-05）；保留为已知限制也可接受。

### F-06（P2，未修，记为已知问题）——Agent token 文件“无效但存在”时永久 401/403 重连，永不自愈

- **文件与函数**：`internal/agent/client.go`（`Run` / 握手重连循环）；`internal/agent/hub.go:267`（`AuthenticateAgent`，孤儿 token 返回 401 `invalid_token`）。
- **触发条件**：管理员删 Agent 行（`001_init.sql:37` 外键 CASCADE 删 token）、吊销/重新签发 token、或 F-04 的 Agent ID 变更——之后 Agent 的 token 文件仍存旧 token。
- **实际影响**：`client.go` 启动时把 token 文件内容烘进配置、不再重读；握手被拒只记日志后重试，Agent 永久离线。恢复须人工删 token 文件 + 重启 Agent（持入网 token 重入网）。
- **证据**：`client.go` 的 token 文件只在启动时读一次；握手 401/403 后无删除 token 文件或回落入网 token 的逻辑；`AuthenticateAgent` 对孤儿 token 返回 401。
- **修复建议**（二选一，均须配回归测试）：连续 N 次（如 3 次）握手认证拒绝（401/403 且 code 为 `invalid_token` / `token_revoked` / `agent_id_mismatch`）后删 token 文件、回落入网 token 重注册（走已有 pending→审批路径）；或至少在日志里写明恢复操作。**本轮未修**：改动涉及 Agent 重连语义（删凭证文件的边界须谨慎），不属于“小而明确”的范畴；手动恢复方法已写入 `docs/deployment.md` 常见问题（删 `agent-token` 后重入网，本机自动获批、远端回 pending）。
- **是否必须修改**：否（冻结不阻塞）。由用户定夺是否在后续版本做代码层自愈。

### F-07（P3，未修，记为已知问题）——Wake verify 单轮 ctx 不随剩余时间收紧

- **文件与函数**：`internal/api/router.go:733-772`（`verifyBoot`）。
- **触发条件**：唤醒后 verify 循环中，每轮 ctx 取固定的 15 秒 `TaskTimeout`，不按剩余时间收紧。
- **实际影响**：最坏总耗时 ≈ verifyTimeout + 15 秒（默认 30 秒→45 秒，最大 120 秒→135 秒）。只拖慢唤醒验证的响应，不造成无限等待或资源泄漏。
- **证据**：`verifyBoot` 的 per-round ctx 固定 15 秒；`Dispatch` 本身无默认 deadline 只是形式问题（见 §C，8 个生产调用方都传了带 deadline 的 ctx，无限等待路径不存在）。
- **修复建议**：每轮 ctx 按剩余时间收紧（`min(15s, 剩余)`）。可选优化，不急。
- **是否必须修改**：否。

### F-08（P3，未修，记为已知问题）——`backup.sh restore` 不校验备份包数据库完整性

- **文件与函数**：`scripts/backup.sh`（`cmd_restore`）；对照备份路径的 `verify_db_copy` / `integrity_check`。
- **触发条件**：恢复一个已损坏的备份包（tar.gz 内 `wakehub.db` 损坏）。
- **实际影响**：恢复路径只检查文件存在，不做 `integrity_check`，损坏的包会报“恢复完成”；但当前库已另存为 `.bak-<时间戳>`（宿主机形态）或 `<备份包>.pre-restore-<时间戳>.db`（卷形态），可回滚，无数据丢失。
- **证据**：备份路径调 `verify_db_copy`，恢复路径只做 `[ -f "$work/wakehub.db" ]` 检查。
- **修复建议**：恢复写回前复用 `verify_db_copy` 校验一次。
- **是否必须修改**：否（有回滚兜底）。

### F-09（P3，未修，记为已知问题）——“新凭证已保存”在 token 文件写失败时仍打印

- **文件与函数**：`internal/agent/client.go:341-346`。
- **触发条件**：Agent 收到新 token 后写 token 文件失败（如目录权限问题），日志仍打印“新凭证已保存”。
- **实际影响**：误导性日志；仅在重启后暴露（重启后仍用旧 token）。无数据损坏。
- **证据**：`os.WriteFile` 失败分支记了失败日志，但成功行仍在失败后打印（代码顺序问题）。
- **修复建议**：只在写成功时打印成功行。
- **是否必须修改**：否。

### F-10（P3，未修，记为已知问题）——入口 SECRET_KEY 覆盖不可逆

- **文件与函数**：`docker-entrypoint.sh`（`resolve_secret`）；对照 `docs/AUDIT-v0.4.0-dev.md` 的 D-P2-5（既有设计）。
- **触发条件**：单容器模式下 `.env` / 环境变量的 SECRET_KEY 与数据目录已存的 `.secret_key` 不一致时，入口警告后直接覆盖旧值（同一次启动内，无备份）；compose 模式无变化检测（首次 SSH 报错 400 后才发现）。
- **实际影响**：旧密钥加密的 SSH 密码全部无法解密。属既有设计（D-P2-5），非本轮引入。
- **证据**：入口先警告、后在同一次启动内覆盖，不备份旧值。
- **修复建议**：覆盖前备份旧值 / compose 模式增加变化检测。属可选加固，冻结前不急改。
- **是否必须修改**：否。

### F-11（P3，未修，记为已知问题）——`.migrate-bak-*` 文件无轮转/清理

- **文件与函数**：`internal/db` 迁移运行器（`VACUUM INTO` 预备份）与 `scripts/backup.sh` 的 `.bak` 逻辑。
- **触发条件**：多次迁移/恢复后，数据卷内 `.migrate-bak-*` 文件累积。
- **实际影响**：仅占磁盘，无功能影响。
- **证据**：无清理逻辑。
- **修复建议**：家务性清理（如只保留最近 N 个），后续版本再做。
- **是否必须修改**：否。

### F-12（P3，已修，文档）——`docs/migration-002-003.md` 备份/回滚命令用裸卷名且 `; true` 掩盖失败

- **文件与函数**：`docs/migration-002-003.md:173,246`。
- **触发条件**：按文档走历史 v0.1.0→v0.2.0 升级路径的备份/回滚步骤。
- **实际影响**：裸卷名 `wakehub_data`（真实卷名带工程前缀，如 `wakehub_wakehub_data`）会让 `docker run -v` 挂载失败或新建空卷；备份命令末尾的 `; true` 让主库 `cp` 失败仍返回 0，用户以为备份成功。
- **证据**：文档原文；`scripts/backup.sh` 的 `docker_volume_name()`（`<工程目录名>_wakehub_data`）。
- **修复建议**：卷名改为 `$(basename "$PWD")_wakehub_data`；主库 `cp` 失败不再被掩盖（`rc=$? … exit $rc`），`-wal`/`-shm` 仍可选。
- **是否必须修改**：否（仅影响历史升级路径）。已修（文档，见 §E）。

### F-13（P3，已修，文档）——两个过期版本号

- **文件与函数**：`docker-entrypoint.sh:2,8`（用法示例仍写 `moyelab/wakehub:0.3.3`）；`docs/upgrade.md:3,7,158`（标题称当前版本为 `v0.3.x`）。
- **触发条件**：用户按文档部署/升级时看到旧版本号。
- **实际影响**：文档误导（会拉到旧镜像、按旧版本理解升级路径）；历史版本引用（v0.3.3 特性、v0.3.x 之间升级）不受影响。
- **证据**：文件原文；当前版本为 `0.4.0-dev`（`docker-compose.yml:49,107` 的 `image: wakehub:0.4.0-dev`）。
- **修复建议**：改为 `0.4.0-dev`。
- **是否必须修改**：否（文档）。已修（见 §E）。

### F-14（P3，未修，记为已知限制）——终端组件测试缺失

- **文件与函数**：`web/src/views/TerminalView.vue`；对照 `web/src/utils/*.test.ts`（16 个测试文件均为 utils/api/stores）。
- **触发条件**：终端视图（连接状态机、卸载清理、长按状态机）无组件级测试覆盖。
- **实际影响**：组件级回归只能靠 `vue-tsc` + 构建 + 真机复验；本轮前端 12 项核对均通过（见 §C），无已知组件级缺陷。
- **证据**：16 个 `*.test.ts` 均为 utils/api/stores，无 `*.vue` 组件测试；CHANGELOG §14 已记为 F-14。
- **修复建议**：补 3 个高价值组件测试（连接状态机、卸载清理、长按状态机），须新增 `@vue/test-utils` + jsdom/happy-dom 开发依赖。
- **是否必须修改**：否。新增开发依赖与“禁止换依赖”硬规则冲突，且为测试基建而非缺陷修复，冻结前不动，留待后续版本。

### F-15（P3，已修，测试稳定性）——两个测试在全套件 race 负载下偶发超时

- **文件与函数**：`internal/api/agents_test.go:82-98`（`waitForAgentStatus`，5 秒轮询）；`internal/terminal/terminal_test.go:732`（`TestSessionClosedClientFails`，等 error 消息 10 秒）。
- **触发条件**：全套件高负载（尤其 `-race` 下 api 包耗时是非 race 的 12 倍，沙箱 1.5 核）时，异步会话清理 / WS 消息投递超过固定窗口。
- **实际影响**：`go test -race` 偶发退出 1（修复前本轮：`TestAgentManagementAPI` 在 `-count=1 -v` 与 race 轮各失败 1 次；修复后首轮 race：`TestSessionClosedClientFails` 超时 10.01 秒失败 1 次）。两个测试隔离跑均通过（`TestAgentManagementAPI` 隔离 3/3、`TestSessionClosedClientFails` 隔离非 race 0.00s / race 0.01s），产品路径本身正常（清理与 error 路径均在 1 秒内完成），定性为测试侧时序抖动，非产品缺陷。
- **证据**：修复前执行记录（见 §D.2）；隔离复跑结果；`go test -race` 日志中 0 处 `DATA RACE`。
- **修复建议**：放宽轮询/等待窗口（5s→15s、10s→30s），仍保留有意义的上界（永不发生时测试照样失败）。
- **是否必须修改**：是（否则 `go test -race` 无法稳定通过）。已修（见 §E F-15）；修后 race 全量重跑 15/15 通过、0 数据竞争。

### O-01（观察，非缺陷）——Go 测试日志里的审计写入失败噪音

- **现象**：多个 Go 测试日志出现 `[Audit] 写入审计日志失败 … sql: database is closed`（`-v` 轮 15 次、race 轮 16 次，另有 `terminal_close` 3 次），均出现在已通过的测试中。
- **定性**：测试 teardown 时异步审计写入撞上已关闭的 DB 的日志噪音，不影响测试结果；首轮 `go test ./...` 日志中为 0 次（输出缓冲/时序差异）。不改。

### O-02（观察，待观察）——离线 PC 30 秒+ 检测

- **现象**：2026-12-06 10:06 曾出现离线 PC 检测 30 秒+；线上实测 2.7 秒出结果。
- **定性**：逐段上限已核对（服务端 15 秒、Agent 10 秒、单方法 ping 2.5 秒 / TCP 2 秒 / ARP 3 秒、并发上限 8 不排队），单次检测按理不超过 15 秒；能超过的唯一代码路径是三段 DB 写在锁竞争下叠满（病态求和正好 30 秒），但无证据表明三段都顶满。已排除前端重试/重入、Agent 侧检测超时叠加、任务排队、派发 ctx 未传导。保留为待观察，不盲目改动；真机计时复现方法见 `docs/TEST-REPORT-v0.4.0.md` §9.3。

### O-03（观察，已知限制）——密码字符串残留

- **现象**：`TerminalView.vue` 的 `connect()` 在发送后清除密码，但密码字符串仍被 `onopen` 闭包捕获；JS 字符串无法保证清零。
- **定性**：CHANGELOG F-12 已记为设计限制。密码不在 URL（`terminalWsUrl` 只附加 cols/rows）、不在 `console.*`、不在审计（只记动作名）、不在 localStorage/sessionStorage/IndexedDB。保留为已知限制，不改。

### O-04（观察，非缺陷）——页面隐藏时无客户端半开 socket 检测

- **现象**：前端无 `visibilitychange` / 心跳逻辑；页面隐藏期间的半开 socket 恢复依赖服务端关闭帧。
- **定性**：无复现证据，按证明门槛不列为缺陷；不加心跳，不改。

## C. 已经确认没有问题的部分

### 后端（`cfe6f06` 修复仍在，终端数据面与派发链完整）

- **`cfe6f06` 核心修复仍在**：`sleep/ssh.go` 的 `DialSSH` 在握手前按 `dialCtx` 的 deadline 给连接设 deadline、成功后清掉；回归测试 `TestDialSSHStalledAuthTimesOut` 本轮通过（服务器认证回调睡 20 秒、调用方预算 3 秒时 3.00 秒以 i/o timeout 失败）。
- **终端数据面**：32KB/码点安全的输入分块、UTF-8 输出分流（xterm.js 流式解码）、64KB/1MB 读上限（全部读入口）、stdin 与读循环解耦（`TestSessionPongSurvivesBlockedStdin` 为真实复现）、10 秒写 deadline、原子并发上限、goroutine 泄漏 `NumGoroutine` 断言。
- **Agent 派发链（任务书 §IV）**：`hub.go:736` 附近的 `ExecuteRawTask` 4 个分支（wake/check/scan/sleep）均传带各自上限的 ctx（ping 2.5 秒 / TCP 2 秒 / ARP 3 秒 / 拨号 ≤10 秒 / HTTP 5 秒）；8 个生产 `Dispatch` 调用方均传带 deadline 的 ctx；Agent 任务 ctx（10 秒）短于服务端等待（15 秒）。**无无限等待路径**——`Dispatch` 本身无默认 deadline 只是形式问题，不是漏洞（见 F-07 的定性）。
- **安全模型（任务书 §VII，8 项均与代码一致）**：登录限流 + 每会话 API 限流、Cookie 安全属性、Agent token 审批事务化 + 吊销断开在线会话、SSRF 边界、TOFU 首次写入胜出、调度器防重叠 + 重启重载、优雅关停。SSH 密码不进 URL/日志/审计/持久化。

### 前端（任务书 §III，12 项全部通过）

- **长按选词**：中文宽字符选词、拖动扩选、复制气泡、按键（Ctrl+C `\x03`、Tab、Esc、方向键序列均有单元测试）、resize（`fit.fit()` 无尺寸时安全返回）、输出洪水（`writeOutputChunk` 永不抛进消息循环）、32KB 码点安全输入分块、连接取消（`cfe6f06` 的取消按钮仍在）、卸载/重入清理（6 个定时器 + 5 组监听器 + 2 个 html 类 + ws + term，均已核对）、陈旧 WS 隔离（4 个处理器均有 `sock !== ws` 守卫）、页面隐藏/聚焦恢复（依赖服务端关闭帧）。
- **密码**：不在 URL、不在 `console.*`（前端无 `console.*`）、审计只记动作名、localStorage 只存主题、无 sessionStorage/IndexedDB；`connect()` 发送后清除密码（残留见 O-03）。
- **实验代码（任务书 §VIII，无回归）**：无参数时 `touch-action` 仍为 `pan-y`、调试条不渲染、100ms 定时器不启动；`?touch=a/b` 与 `?vv=1` 均参数门控；定时器卸载时清理；无新增全局监听。本轮构建产物确认三档 touch-action 与 `touch=` / `visualViewport` 均已编入。

### 部署与数据安全

- **镜像与容器**：Dockerfile 三阶段 + `TARGETARCH` + CI 双架构守卫（三个版本位均为 `0.4.0-dev`）；compose profiles 与卷隔离（Server `wakehub_data`、Agent `wakehub_agent_data`；单容器共享卷为已记录的设计例外）；`user 10001:10001` + `cap_drop ALL`，`NET_RAW` 仅授予 agent；入口桩测试本轮 42 PASS、5 FAIL 均为旧入口的预期反向验证失败。
- **`install.sh`**：幂等/原子写/打码确认；端口变更后 WS 地址三路同步；模式 3 保留已有 server 配置（F-04 的修复沿用此模式）。
- **迁移运行器**：每文件事务、`VACUUM INTO` 预备份失败则拒绝启动、设备数保护。
- **升级命令**：全仓无 `down -v` / `rm -v` 作升级命令（6 处出现均为“删全部数据”语境或禁令）；仅换容器不丢 SSH 解密与 Agent Token（丢失只发生在密钥变更 / 卷删除 / `.env` 丢失时）。

## D. 测试结果

### D.1 本轮实测（修复后，2026-12-06 15:30–15:50，沙箱）

| # | 命令 | 结果 |
|---|---|---|
| 1 | `gofmt -l .` | 通过，输出为空，退出码 0 |
| 2 | `go vet ./...` | 通过，无告警，退出码 0 |
| 3 | `go test -count=1 ./...` | 通过，15 个含测试包全 ok，约 57 秒 |
| 4 | `go test -race -count=1 ./...` | 通过，15/15 包全 ok，**0 处 DATA RACE**，总耗时 5m9.0s |
| 5 | `cd web && npm ci` | 通过，160 packages |
| 6 | `npm run typecheck` | 通过（vue-tsc --noEmit），退出码 0 |
| 7 | `npm test` | 通过，**16 文件 / 182 测试全过**（修复前 172，新增 10 个选词回归测试） |
| 8 | `npm run build` | 通过，5.08s；TerminalView chunk `TerminalView-C35ayH_1.js`（354.04 kB，sha256 `945cade2…1beca`） |
| 9 | `docker compose config` | **未验证**（沙箱无 docker 命令，退出码 127） |

Go 顶层测试共 **255** 个（修复前 253，新增 2 个回环回归测试），17 个包（15 个含测试，另 2 个 `cmd/*` 无测试文件）。脚本类修复的验证（沙箱实测）：`backup.sh` 宿主机文件形态端到端（备份包内含库 + `.env` + 两个密钥文件；无 `--include-secrets` 时不恢复密钥文件并有提示；带 `--include-secrets` 时恢复、内容一致、权限 0600；无密钥文件时备份正常）；`docker_helper_image` 回落（桩 docker 三种情形均通过）；`install.sh` 模式 2（桩 docker + 喂 stdin：原版无 Agent 变量、修后 6 个全保留、全新模式 2 安装仍不写）。详见 `docs/TEST-REPORT-v0.4.0.md` §10。

### D.2 本轮实测（修复前，2026-12-06 15:11–15:25，HEAD `f13e788`，测试执行路记录）

| 命令 | 结果 |
|---|---|
| `gofmt -l .` / `go vet ./...` | 均通过 |
| `go test ./...`（首轮） | 通过，15 包全 ok，约 49.5s |
| `go test -count=1 -v ./...`（补充计数轮） | 252 PASS / 1 FAIL：`TestAgentManagementAPI`（`agents_test.go:149`，5s 轮询超时）；隔离 3/3 通过、整包复跑 1/1 通过，定性为偶发时序失败 |
| `go test -race -count=1 ./...` | 整体退出码 1，唯一失败为同一测试同一行；其余 14 包全过，**0 处 DATA RACE**；总耗时 5m41.9s（api 包 336.958s） |
| `npm ci` / `typecheck` / `npm test` / `npm run build` | 均通过；Vitest 172/172、16 文件；TerminalView chunk `TerminalView-DgVEpyA2.js`（sha256 `653d7dc6…04cf6`） |
| `docker compose config` | **未验证**（docker 命令不存在，退出码 127） |

修复后首轮 race 执行中 `TestSessionClosedClientFails` 偶发超时 1 次（10.01 秒），隔离跑 0.01 秒通过；放宽至 30 秒后第二轮 race 全量 15/15 通过（见 F-15）。

### D.3 未验证（沙箱环境所限，一律标注未验证，不得把静态检查写成实际成功）

- `docker compose config`：docker 命令不存在（退出码 127），静态校验未执行。
- Docker 实际构建与启动：未验证。
- 真实 SSH 协议 E2E：未验证。
- Docker 部署、备份恢复（命名卷形态）、数据库迁移：未验证（备份恢复的宿主机文件形态已实测，见 §D.1）。
- 局域网/N1 真机、iPhone 真机：未验证（按既有流程，用户在测试 N1 上重建后复验）。

### D.4 历史结果对照（分开标注，不得复述为本轮结果）

| 项目 | 历史 | 本轮（修复后） | 结论 |
|---|---|---|---|
| Go 测试总数 | 253 | **255**（新增 2 个回环回归测试） | 增加 2 个 |
| Go 包数 | 15 个含测试包 | 15 个含测试包（共 17 个包） | 一致 |
| 前端 Vitest | 172/172、16 文件 | **182/182、16 文件**（新增 10 个选词回归测试） | 增加 10 个 |
| race | 历史未单独列出本轮对照值 | **15/15 包通过，0 DATA RACE**，5m9.0s | 本轮实测 |
| 构建产物 | 历史称线上 chunk 含实验代码 | 本轮构建 TerminalView chunk 含三档 touch-action 与 `touch=` / `visualViewport`，无参数时为 `pan-y` | 一致 |
| 线上实测（2026-12-06 10:48–11:00，云浏览器，`cfe6f06`） | 输错密码约 4.5 秒报错、取消按钮有效、离线 PC 检测 2.7 秒、日志总数 130 | 本轮沙箱未做线上实测 | 历史，不复述为本轮结果 |
| iOS A/B 实验（2026-12-06 15:03） | A、B 均无效，按任务书规则停表，不做第二阶段 JS 滚动 | 本轮只确认实验代码无回归（见 §C） | 已结案，不重开 |

## E. 修复记录

只修小而明确、有证据的 P1/P2（及任务书 §5.2 明示可修的 P3 F-05、文档类 F-12/F-13、测试稳定性 F-15）；每项修复均配回归测试并做反向验证；不动数据库结构、API 契约与依赖；不做大规模重构、新功能与装饰性改动。变更记录见 `docs/CHANGELOG-v0.4.0.md` §16。

| 编号 | 修复 | 文件 | 回归测试与验证 |
|---|---|---|---|
| F-01 | 回环自动批准只认“直连回环”（TCP 对端回环且无 XFF）；审计/握手记录仍用 ClientIP；删已无用的 `isLoopbackIP` | `internal/agent/hub.go`（`AuthenticateAgent` 增加 `directLoopback` 参数）、`internal/api/router.go`（新增 `directLoopbackConn`）、19 处测试调用点同步更新 | `TestLoopbackAutoApproveRequiresDirectLoopback`（Hub 层）+ `TestLoopbackAutoApproveRequiresDirectConnection`（握手层）；反向验证：条件改回只看 ClientIP / 改回恒真时新测试如期失败；另更新 `TestAgentManagementAPI` 顶部过时注释 |
| F-02 | 备份包一并打包 `.secret_key` / `.enroll_token`（若存在）；恢复新增 `--include-secrets`（默认不恢复，须与同包数据库配套使用） | `scripts/backup.sh`（`cmd_backup`、`cmd_restore`、新增 `write_secrets_to_volume`、`copy_db_from_volume` 拷出密钥文件）、`docs/deployment.md` 备份一节 | 沙箱端到端实测（宿主机文件形态）：备份包内含四项；无 `--include-secrets` 时不恢复并有提示；带 `--include-secrets` 时恢复、内容一致、权限 0600；无密钥文件时备份正常。命名卷形态与 `write_db_to_volume` 同模式，沙箱无 Docker 未实测、只做代码核对 |
| F-03 | `docker_helper_image()` 容器查不到时回落到本地已有的 `wakehub:0.4.0-dev` 镜像；本地也没有时报错信息提示先 `up` | `scripts/backup.sh` | 桩 docker 三种情形：无容器 + 本地有镜像 → 回落；无容器 + 本地无镜像 → 返回 1；有 `wakehub-server` 容器 → 仍取容器镜像 |
| F-04 | 模式 2 只写非空旧 Agent 变量（6 个），无旧 `.env` 的全新模式 2 安装与原来一致（不写）；空子网不写 | `install.sh` 第 5 节（沿用模式 3 的“保留旧值”模式） | 桩 docker + 喂 stdin 前后对照：原版模式 2 写出的 `.env` 无 Agent 变量（复现缺陷）；修后 6 个全保留；全新模式 2 安装仍不写 Agent 变量 |
| F-05 | 选词换算按格实际字符数推进（`getChars()`）；非组合格行为与旧版完全一致 | `web/src/utils/terminalSelection.ts`（`CellWidthLine.getCell` 增加可选 `getChars()`、新增 `cellCharsLength`） | 新增 10 个测试（组合、ZWJ、VS16、多组合音标叠加各 2 个方向 + 2 个完整链路）；反向验证：删掉 `getChars` 分支后 10 个新测试如期失败、38 个旧测试仍过；typecheck 干净、Vitest 182/182 |
| F-12 | 备份/回滚命令卷名改为 `$(basename "$PWD")_wakehub_data`；备份命令主库 `cp` 失败不再被 `; true` 掩盖 | `docs/migration-002-003.md:173,246` | 文档改动，无代码测试；卷名规则与 `scripts/backup.sh` 的 `docker_volume_name()` 一致 |
| F-13 | 用法示例与标题版本号 `0.3.3` / `v0.3.x` → `0.4.0-dev`（历史版本引用不动） | `docker-entrypoint.sh:2,8`、`docs/upgrade.md:3,7,158` | 文档改动，无代码测试 |
| F-15 | `TestAgentManagementAPI` 轮询 5s→15s；`TestSessionClosedClientFails` 等 error 消息 10s→30s（只改测试） | `internal/api/agents_test.go`、`internal/terminal/terminal_test.go` | 修后 race 全量重跑 15/15 通过、0 数据竞争（5m9.0s）；隔离跑均通过 |

未修项（F-06～F-11、F-14）见 §B，各有“是否必须修改：否”与后续方向；其中 F-06 的手动恢复方法已写入 `docs/deployment.md` 常见问题。

## F. 最终冻结建议

**冻结 v0.4.0-dev，停止修改。**

- 本轮发现的 4 个 P2 与 1 个 P3（任务书 §5.2 明示可修）均已修完并配回归测试；唯一未修的 P2（F-06）已有明确的手动恢复方法并写入文档，其代码层自愈改动涉及 Agent 重连语义、须用户另行定夺，不阻塞正常使用；其余未修项均为 P3（已知限制/家务性/既有设计）。
- 修复后全量测试全部通过（§D.1）：Go 255 个测试、`go test -race` 15/15 包、0 数据竞争；前端 182/182、构建通过。
- 不要再为了小型视觉问题、边缘体验或代码洁癖继续消耗时间。iOS Safari 竖条问题已于 2026-12-06 15:03 按任务书规则结案（A、B 均无效，停表，不做第二阶段 JS 滚动），本轮只确认实验代码无回归，不重开。
- 冻结后的待办（不是冻结条件，按既有流程走）：用户在测试 N1 上重建并做 iPhone 真机复验（长按选词、拖动扩选、终端连接、日志筛选 `terminal_` 联想等）；合入 main 与发布 v0.4.0 由用户定夺；F-06 的代码层自愈、F-07/F-08/F-09/F-10/F-11、F-14 的组件测试留待后续版本，用户定夺后再做。
