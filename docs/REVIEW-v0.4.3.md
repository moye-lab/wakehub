# WakeHub v0.4.3 测试候选改造记录与验证边界

## 状态

- 基于 v0.4.2，目标测试仓为 `sg/wakehub-v043-test`。
- v0.4.3 目前是测试候选，不是正式发布版；公共镜像未发布。
- SSH 核心未改。无数据库迁移、无新增运行时依赖、无新增 API 端点。
- Docker/VM 部署验收与 iPhone 真机验收仍待完成。本文不把源码检查、
  静态检查或局部脚本结果表述为 Docker、VM 或真机已经通过。
- 沙箱自动化已实际运行并通过，明细见“自动化验证”；Docker daemon
  不可用，镜像构建未验。

## 本轮修复范围

### 手机 SSH 终端与英文窄屏

- 主操作区为五列：Esc、Ctrl+C、粘贴、键盘唤起、更多；主按钮高度
  46px。Tab、方向键、Ctrl+D、翻页、复制、全屏保留在四列辅助面板，
  按钮至少 44px；顶部另有全屏/退出全屏入口。
- 终端断开后，已有本地内容仍可滚动查看和复制；发送类按键仍只在已
  连接时可用。
- 全屏采用应用内固定布局，不依赖 iOS Safari 不稳定的浏览器
  Fullscreen API；四边均按 safe-area 避让刘海与 Home Indicator。
  全屏时收起提示区，保留连接状态和退出入口；键盘弹出时继续由
  `visualViewport` 适配终端高度。
- 英文界面窄屏布局继续收紧长文案换行与溢出处理。
- 键盘唤起按钮只调用 xterm `focus()`，不发送 SSH 输入。
- 保留 xterm.js、WebSocket 消息格式、SSH 密码二次确认、长按选词/
  拖动扩选、剪贴板回退和 `visualViewport` 键盘适配。

### Entrypoint 与 SECRET_KEY

- entrypoint 覆盖已有 `WAKEHUB_SECRET_KEY` 前，只备份旧
  SECRET_KEY，不把管理员密码或入网令牌一并做成同类旧密钥备份。
- 旧 SECRET_KEY 备份文件属主为 10001、权限为 0600。
- 备份失败时 fail-closed：停止覆盖并报错，不带病启动。
- SECRET_KEY 备份只是回滚材料。恢复时必须使用配套时间点的数据库与
  旧密钥；只恢复密钥或只恢复数据库都不能保证已存 SSH 密码可解密。

### 备份与恢复

- 恢复写入现役数据前执行数据库完整性与 schema 校验；无法校验、
  校验失败或 schema 不符合预期时 fail-closed，拒绝恢复。
- 拒绝备份包中的链接成员，避免解包或恢复路径被链接指向包外位置。
- 校验或写入失败时保留回滚材料，不把现役数据留在半恢复状态。
- 备份包仍包含数据库与配套密钥材料时必须按敏感文件保管；恢复密钥
  文件仍须显式选择，并与同包数据库配套使用。

### Agent 凭证

- Agent 按握手错误 code 分别给出恢复提示：
  `invalid_token`、`token_revoked`、`agent_id_mismatch` 不再合并成
  笼统的连接失败说明。
- 新 token 采用原子写入；写盘失败时明确报错，不记录或提示“已保存”。
- 凭证失效仍采用明确日志提示的人工恢复，不自动删除 token 文件，
  避免错误识别认证拒绝时破坏仍有效的凭证。

## 自动化验证（沙箱实测）

- `gofmt -l cmd internal`：无输出。
- `go vet ./...`：通过。
- `go test ./... -count=1`：15 个有测试的包全部通过，2 个 cmd 包无测试文件。
- 前端 `npm run typecheck`：通过。
- 前端 `npm test`：17 个文件、202 个 Vitest 全部通过。
- 前端 `npm run build`：通过；构建产物未保留进候选目录。
- `bash -n`（entrypoint、backup、migrate、两个脚本测试、install）与
  `sh -n docker-entrypoint.sh`：通过。
- `scripts/test-backup-restore.sh`：全部通过，含错误 schema、空库、
  符号链接成员拒绝、secret 复制失败中止、恢复中途失败回滚。
- `scripts/test-entrypoint.sh`：47 项通过；无本仓库 `.git` 时反向验证
  按预期跳过。
- Docker CLI 存在但 daemon 不可用，镜像构建未验。

## 待 VM / iPhone 验证

以下项目仍属待验证，不得提前记为通过：
- [ ] VM 上从 `sg/wakehub-v043-test` 源码构建本地镜像并完成部署验收。
- [ ] VM 上验证单容器与 Compose 启动、登录、Agent 入网和健康检查。
- [ ] VM 上验证备份恢复往返、异常备份拒绝、链接成员拒绝与回滚材料。
- [ ] VM 上验证 SECRET_KEY 覆盖前只备份旧密钥，且属主 10001、权限
  0600；备份失败时拒绝覆盖。
- [ ] VM 上验证 Agent 三类握手错误 code 的提示、原子 token 写入和
  写盘失败不误报。
- [ ] iPhone 真机验证终端连接、断开后本地滚动/复制、长按选词、
  剪贴板回退和键盘适配。
- [ ] iPhone 真机验证全屏进入/退出、四边 safe-area、刘海与 Home
  Indicator 避让。
- [ ] iPhone 真机验证英文窄屏无关键文案溢出或遮挡。

## 已知保守边界

- Agent 凭证失效不自动清除 token 文件；后续若要自动恢复，需把
  enrollment token 与 per-agent token 分开持久化，并配套状态机与
  安全测试。
- 公共镜像未发布前，测试只能从测试仓源码本地构建；本地镜像名
  `wakehub:0.4.3` 不等于已发布镜像。
- VM 与 iPhone 验收完成前，不应把本候选写成正式版或直接替换生产
  部署。
