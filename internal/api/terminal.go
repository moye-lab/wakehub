package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wakehub/wakehub/internal/auth"
	"github.com/wakehub/wakehub/internal/sleep"
	"github.com/wakehub/wakehub/internal/terminal"
	"golang.org/x/crypto/ssh"
)

// terminalCloseAction 按会话结束原因选关闭审计动作：
//   - closed / ssh_closed / revoked：用户主动断开、shell 正常退出，
//     或登出/改密/设备禁用/删除触发的服务端撤销（有意为之）
//     → terminal_close；
//   - pong_timeout / idle_timeout / max_lifetime / error：超时或
//     异常关闭 → terminal_close_failed。
//
// 结果由 audit.ResultOf 按 _failed 后缀派生（契约 §9.1），无需改派生规则
// 与存储；terminal_close_failed 遵循 §1.6 的对称命名（device_check /
// device_check_failed 同款）。前端 KNOWN_ACTIONS 尚未收录终端动作
// （列表本身按 action 原样渲染，不影响显示；筛选下拉需前端路补）。
func terminalCloseAction(reason string) string {
	switch reason {
	case terminal.ExitPongTimeout, terminal.ExitIdleTimeout, terminal.ExitMaxLifetime, terminal.ExitError:
		return "terminal_close_failed"
	default:
		return "terminal_close"
	}
}

// handleDeviceTerminal 是网页 SSH 终端（v0.4.0 新增）：浏览器经
// WebSocket 连入，服务端用浏览器现输的 SSH 密码直连目标开一个带 pty
// 的交互式 shell，双向桥接（terminal.Session）。
//
// 架构说明：终端由服务端直连目标（与 SSH 关机不同——关机走 Agent 下发，
// 因为关机要在目标断电瞬间由 Agent 就近执行；终端是长连接交互会话，
// 走 Agent 需要另设计一套流式透传协议，v0.4.0 先走服务端直连）。
// 标准单容器部署里服务端与 Agent 同机、同局域网，直连与 Agent 视角
// 一致；若服务端与设备不在同一网段，拨号失败会以 error 消息回给浏览器。
//
// 认证流程（v0.4.0 修订）：终端不再用已存 SSH 密码直连。WS 建好
// 后浏览器须先发一条 auth 消息（{"type":"auth","password":"..."}，
// 密码只走 WS 文本帧，不放 URL）；会话收到后才用该密码拨 SSH。
// 密码错了回明确错误并断开，不回落到已存密码；收不到 auth 也不拨号。
// 已存密码只作“设备已配 SSH”的门禁（入口按钮与本端点的前置校验共用
// 同一条件），终端拨号一律用现输密码；睡眠 SSH 关机仍用已存密码，不受影响。
//
// 鉴权与范围：
//   - 须登录（withAuth）；只许已在 WakeHub 配好 SSH 的设备
//     （sleep_type=ssh 且 ssh_user/ssh_password 已存），不接受调用方
//     另传任意主机/IP；目标 IP 须过 sleep.ValidateSSHHost（私有 IP）
//     与 Agent 管理网段校验（fail-closed，与关机同规则）；
//   - 密码、击键与终端输出不进日志、不进审计；审计只记 terminal_open /
//     terminal_close（原因与持续时长）与 terminal_open_failed（拨号失败）。
//     非正常关闭（pong_timeout / idle_timeout / max_lifetime / error）记
//     terminal_close_failed（结果 failed，见 terminalCloseAction）。
//   - 会话带 username/JTI/deviceID 标记：登出关该 JTI、改密关该用户
//     全部、设备禁用/删除关该 deviceID（router.go 各调用点）；撤销
//     与建会话并发时，Manager 撤销状态（JTI 永久拒绝、改密按凭证
//     签发时刻、禁用按请求授权时刻判定）加登记前后凭证复验保证
//     在途会话不存活；撤销记录达容量上限时不提前淘汰有效标记，
//     新登记安全拒绝并记日志、溢出前在途会话 fail-closed 拒绝
//     （terminal.Manager 容量语义）；绝对
//     寿命 4 小时到期断开（max_lifetime，记审计 + 服务端日志）；
//     并发上限全局 10、每用户 5。
//
// 校验失败一律在升级后的 WS 里以 {"type":"error","message":"..."} 回给
// 浏览器再关闭——WS 升级失败时浏览器读不到 HTTP 响应体，前端拿不到
// 具体原因；只有登录态校验（withAuth）在升级前以 JSON 401 返回。
// 初始尺寸可由 ?cols=&rows= 指定（1–1000，默认 80x24），前端在打开
// 终端后还会发 resize 同步。
func (s *Server) handleDeviceTerminal(w http.ResponseWriter, r *http.Request, actor string) {
	// authorizedAt 是本次请求开始授权校验的时刻：设备禁用/删除
	// 撤销竞态的判定锚点（terminal.Manager 撤销状态）。请求在
	// 禁用前开始、登记在禁用后时，Add 据此拒绝在途会话。
	authorizedAt := time.Now()
	id := r.PathValue("id")
	ip := s.authSvc.ClientIP(r)
	conn, err := s.wsUpgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	// fail 是升级后的统一错误出口：发 error 消息并关连接。
	// 写带超时：半开连接上 WriteJSON 会一直堵住 handler 协程；
	// 与会话内所有写走同一 10 秒纪律（B-P3-1）。
	fail := func(message string) {
		_ = conn.SetWriteDeadline(time.Now().Add(terminal.DefaultWriteTimeout))
		_ = conn.WriteJSON(terminal.ServerMessage{Type: "error", Message: message})
		_ = conn.Close()
	}

	// 并发上限先粗查（权威判定在 Manager.Add，原子执行；上限取
	// Manager 自身的 Max/MaxPerUser，不另写一份默认值）。
	// 全局 10 与 per-user 5 任一达限即拒绝。
	if s.terminals.Count() >= s.terminals.Max() ||
		s.terminals.CountByUsername(actor) >= s.terminals.MaxPerUser() {
		fail(terminal.ErrSessionLimit.Error())
		return
	}
	// 登录会话 JTI（登出撤销标记）：withAuth 已把会话放进 context。
	// 取不到时 JTI 为空——该会话登出时关不掉，但改密（按 username）
	// 与设备禁用/删除（按 deviceID）仍能关；正常路径恒能取到。
	loginSess, _ := auth.SessionFromContext(r.Context())

	d, err := s.repo.GetDevice(id)
	if err != nil {
		fail("设备不存在")
		return
	}
	if !d.IsEnabled() {
		fail("设备已禁用")
		return
	}
	if d.SleepType != "ssh" {
		fail("设备未配置 SSH（请先在设备编辑里把远程关机适配器设为 SSH 并保存密码）")
		return
	}
	if strings.TrimSpace(d.SSHUser) == "" {
		fail("SSH 用户名未配置")
		return
	}
	if strings.TrimSpace(d.IP) == "" {
		fail("设备未配置 IP，SSH 终端需要目标 IP")
		return
	}
	if strings.TrimSpace(d.SSHPasswordEnc) == "" {
		fail("SSH 密码未配置，请先在设备编辑里填写并保存")
		return
	}
	// 作用域校验（与关机同规则，fail-closed）。
	scope, err := s.agentScopeCIDRs(d.AgentID)
	if err != nil {
		fail("Agent 管理网段查询失败，已拒绝本次终端连接")
		return
	}
	if err := sleep.ValidateIPInScope(d.IP, scope); err != nil {
		fail("SSH 目标不在执行 Agent 的管理网段内：" + err.Error())
		return
	}
	// 已存密码只作“设备已配 SSH”的门禁，不解密、不用于拨号。
	// 终端拨号一律用浏览器现输的密码（首条 auth 消息），见 Dial 闭包。

	// dialAttempted 标记是否真正尝试过拨号：只打开终端页、关掉
	// 密码框就走人（未发 auth）不是一次失败，不记 terminal_open_failed
	// 审计（B-P3-3）。
	dialAttempted := false

	// 拨号回调：会话收到首条 auth 消息后调它，用现输密码拨 SSH。
	// 拨号与认证复用 sleep.DialSSH（密码/键盘交互认证、TOFU）。
	// 密码错了 DialSSH 即报错，会话回明确错误并断开，不回落到已存密码。
	dial := func(ctx context.Context, password string) (*ssh.Client, error) {
		dialAttempted = true
		// 拨号前重读设备行：建连接后管理员可能改了 IP/端口/用户
		// 或删了设备，拿旧快照拨号会连向错误目标（B-P3-8）；
		// 重读也收敛了 TOFU 竞态的窗口（指纹以最新行为准，B-P2-1）。
		fresh, err := s.repo.GetDevice(d.ID)
		if err != nil {
			return nil, fmt.Errorf("重新读取设备失败: %w", err)
		}
		if !fresh.IsEnabled() {
			return nil, fmt.Errorf("设备已禁用")
		}
		if fresh.SleepType != "ssh" || strings.TrimSpace(fresh.SSHUser) == "" || strings.TrimSpace(fresh.SSHPasswordEnc) == "" {
			return nil, fmt.Errorf("设备 SSH 配置已失效")
		}
		if strings.TrimSpace(fresh.IP) == "" {
			return nil, fmt.Errorf("设备未配置 IP，SSH 终端需要目标 IP")
		}
		freshScope, err := s.agentScopeCIDRs(fresh.AgentID)
		if err != nil {
			return nil, fmt.Errorf("Agent 管理网段查询失败，已拒绝本次终端连接")
		}
		if err := sleep.ValidateIPInScope(fresh.IP, freshScope); err != nil {
			return nil, fmt.Errorf("SSH 目标不在执行 Agent 的管理网段内：%w", err)
		}
		freshPort := fresh.SSHPort
		if freshPort == 0 {
			freshPort = 22
		}
		sshClient, observed, err := sleep.DialSSH(ctx, sleep.SSHOptions{
			Host:               fresh.IP,
			Port:               freshPort,
			User:               fresh.SSHUser,
			Password:           password,
			KnownHostKeySHA256: fresh.SSHHostKeySHA256,
		})
		if err != nil {
			return nil, err
		}
		// TOFU：首次成功后保存观测到的主机密钥指纹（先写者胜，
		// 并发首次连接已被别人先写时本次不覆盖、不报错；真正钉住
		// 时写审计 + 服务端警告，见 pinSSHHostKey）。
		if fresh.SSHHostKeySHA256 == "" && observed != "" {
			s.pinSSHHostKey(actor, ip, fresh, observed, "SSH 终端")
		}
		return sshClient, nil
	}

	cols, rows := terminal.DefaultCols, terminal.DefaultRows
	if v := strings.TrimSpace(r.URL.Query().Get("cols")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 1000 {
			cols = n
		}
	}
	if v := strings.TrimSpace(r.URL.Query().Get("rows")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 1000 {
			rows = n
		}
	}

	// opened 标记 shell 是否起过：起过才算打开成功（记 terminal_open /
	// terminal_close）；没起过且真正尝试过拨号才记 terminal_open_failed
	// （未发 auth 就断开不记，见 dialAttempted）。
	// verifyCredential 复验登录凭证仍有效（未登出撤销、未因改密
	// 失效、未过期）且仍是同一登录会话。登记前后各验一次，与
	// Manager 撤销状态构成双保险：撤销发生在登记前，Manager
	// 撤销状态或登记前复验拦下；发生在登记后，CloseBy* 关掉
	// 已登记会话、登记后复验兜底。
	verifyCredential := func() bool {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" {
			return false
		}
		fresh, err := s.authSvc.VerifyToken(cookie.Value)
		return err == nil && fresh.JTI == loginSess.JTI && fresh.Username == actor
	}
	if !verifyCredential() {
		fail("登录状态已失效，请重新登录后重试")
		return
	}

	opened := false
	sess := terminal.NewSession(terminal.Options{
		WS:             conn,
		Username:       actor,
		JTI:            loginSess.JTI,
		DeviceID:       d.ID,
		LoginIssuedAt:  loginSess.IssuedAt,
		AuthorizedAt:   authorizedAt,
		Dial:           dial,
		RequestContext: r.Context(),
		Cols:           cols,
		Rows:           rows,
		OnReady: func() {
			opened = true
			s.recordAudit(actor, "terminal_open", "device", d.ID, "打开 SSH 终端："+d.Name+" ("+d.IP+")", ip)
		},
	})
	if err := s.terminals.AddWithError(sess); err != nil {
		// ErrSessionRevoked（登出/改密/禁用与建会话并发，撤销先
		// 于登记）与 ErrSessionLimit 文案不同，直接透传哨兵文案。
		fail(err.Error())
		return
	}
	defer s.terminals.Remove(sess.ID())
	// 登记后复验：登记与复验之间若已登出/改密，CloseBy* 已关
	// 本会话（Run 会以 revoked 返回）；复验失败再兜底拒绝，
	// 不让会话进入等 auth/拨号阶段。
	if !verifyCredential() {
		fail("登录状态已失效，请重新登录后重试")
		return
	}

	started := time.Now()
	reason := sess.Run()
	if !opened {
		if dialAttempted {
			s.recordAudit(actor, "terminal_open_failed", "device", d.ID, "打开 SSH 终端失败", ip)
		}
		return
	}
	if reason == terminal.ExitMaxLifetime {
		// 绝对寿命到期除审计外再记一条服务端日志：长会话被强制
		// 断开是安全相关事件，运维查日志时应能直接看到。
		log.Printf("[Terminal] 会话达到绝对寿命上限已断开 device=%s name=%q user=%s 持续 %s",
			d.ID, d.Name, actor, time.Since(started).Round(time.Second))
	}
	s.recordAudit(actor, terminalCloseAction(reason), "device", d.ID,
		fmt.Sprintf("关闭 SSH 终端：%s，原因 %s，持续 %s", d.Name, reason, time.Since(started).Round(time.Second)), ip)
}
