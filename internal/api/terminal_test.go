package api

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wakehub/wakehub/internal/audit"
	"github.com/wakehub/wakehub/internal/device"
	"github.com/wakehub/wakehub/internal/terminal"
	"golang.org/x/crypto/ssh"
)

// terminalTestSSHServer 是进程内 SSH 测试服务器（v0.4.0 终端测试用，
// 与 internal/terminal 的测试服务器同款模式）：密码认证 testuser/testpass，
// 接受 pty-req / window-change，shell 请求时用 `script -qec /bin/sh /dev/null`
// 在真 pty 下起 shell。sleep 包的测试服务器只支持 exec，不适用。
type terminalTestSSHServer struct {
	t        *testing.T
	listener net.Listener

	mu        sync.Mutex
	authCount int // 收到的密码认证尝试次数
}

func newTerminalTestSSHServer(t *testing.T) *terminalTestSSHServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("生成测试主机密钥失败: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("构造 signer 失败: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	s := &terminalTestSSHServer{t: t, listener: ln}
	config := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			s.mu.Lock()
			s.authCount++
			s.mu.Unlock()
			if conn.User() == "testuser" && string(password) == "testpass" {
				return nil, nil
			}
			return nil, errors.New("认证失败")
		},
	}
	config.AddHostKey(signer)
	go s.serve(config)
	return s
}

func (s *terminalTestSSHServer) addr() string { return s.listener.Addr().String() }

// AuthCount 返回收到的密码认证尝试次数。
func (s *terminalTestSSHServer) AuthCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authCount
}

func (s *terminalTestSSHServer) port() int {
	return s.listener.Addr().(*net.TCPAddr).Port
}

func (s *terminalTestSSHServer) serve(config *ssh.ServerConfig) {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn, config)
	}
}

func (s *terminalTestSSHServer) handleConn(netConn net.Conn, config *ssh.ServerConfig) {
	sshConn, chans, reqs, err := ssh.NewServerConn(netConn, config)
	if err != nil {
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	for ch := range chans {
		if ch.ChannelType() != "session" {
			_ = ch.Reject(ssh.UnknownChannelType, "只接受 session")
			continue
		}
		channel, requests, err := ch.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(channel, requests)
	}
}

func (s *terminalTestSSHServer) handleSession(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	shellDone := make(chan struct{})
	shellStarted := false
	for req := range requests {
		switch req.Type {
		case "pty-req", "window-change":
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			if !shellStarted {
				shellStarted = true
				go func() {
					cmd := exec.Command("script", "-qec", "/bin/sh", "/dev/null")
					stdinW, err := cmd.StdinPipe()
					if err != nil {
						close(shellDone)
						return
					}
					cmd.Stdout = channel
					cmd.Stderr = channel
					go func() {
						_, _ = io.Copy(stdinW, channel)
						_ = stdinW.Close()
					}()
					if err := cmd.Start(); err != nil {
						close(shellDone)
						return
					}
					_ = cmd.Wait()
					_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					close(shellDone)
					_ = channel.Close()
				}()
			}
		default:
			_ = req.Reply(false, nil)
		}
	}
	if shellStarted {
		select {
		case <-shellDone:
		case <-time.After(2 * time.Second):
		}
	}
}

// terminalWSClient 是终端测试用的浏览器端：自动回 pong，收到的服务端
// 消息进 msgs 通道。
type terminalWSClient struct {
	t    *testing.T
	conn *websocket.Conn
	msgs chan terminal.ServerMessage
	done chan struct{}
	// writeMu 串行化客户端写：gorilla 禁止并发写，读循环的自动
	// pong 回复与测试主协程的发送会撞上（与 terminal 包同款问题）。
	writeMu sync.Mutex
}

func dialTerminal(t *testing.T, url string, cookie *http.Cookie) *terminalWSClient {
	t.Helper()
	header := http.Header{}
	if cookie != nil {
		header.Set("Cookie", cookie.String())
	}
	conn, resp, err := websocket.DefaultDialer.Dial(url, header)
	if err != nil {
		if resp != nil {
			t.Fatalf("拨终端 WS 失败: %v（HTTP %d）", err, resp.StatusCode)
		}
		t.Fatalf("拨终端 WS 失败: %v", err)
	}
	c := &terminalWSClient{t: t, conn: conn, msgs: make(chan terminal.ServerMessage, 64), done: make(chan struct{})}
	t.Cleanup(func() { c.close() })
	go c.readLoop()
	return c
}

func (c *terminalWSClient) readLoop() {
	defer close(c.done)
	for {
		var msg terminal.ServerMessage
		if err := c.conn.ReadJSON(&msg); err != nil {
			return
		}
		if msg.Type == "ping" {
			_ = c.writeJSON(map[string]string{"type": "pong"})
			continue
		}
		select {
		case c.msgs <- msg:
		default:
		}
	}
}

func (c *terminalWSClient) writeJSON(v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WriteJSON(v)
}

func (c *terminalWSClient) sendInput(s string) {
	c.t.Helper()
	if err := c.writeJSON(map[string]string{"type": "input", "data": base64.StdEncoding.EncodeToString([]byte(s))}); err != nil {
		c.t.Fatalf("发终端输入失败: %v", err)
	}
}

// sendAuth 发首条 auth 消息（本次会话的 SSH 密码）。
func (c *terminalWSClient) sendAuth(password string) {
	c.t.Helper()
	if err := c.writeJSON(map[string]string{"type": "auth", "password": password}); err != nil {
		c.t.Fatalf("发终端 auth 失败: %v", err)
	}
}

func (c *terminalWSClient) close() {
	_ = c.conn.Close()
	select {
	case <-c.done:
	case <-time.After(time.Second):
	}
}

// waitOutput 等输出里出现 substr（timeout 内）。
func (c *terminalWSClient) waitOutput(t *testing.T, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	var out strings.Builder
	for {
		select {
		case msg := <-c.msgs:
			if msg.Type == "output" && msg.Data != "" {
				if b, err := base64.StdEncoding.DecodeString(msg.Data); err == nil {
					out.Write(b)
				}
			}
			if strings.Contains(out.String(), substr) {
				return
			}
		case <-deadline:
			t.Fatalf("超时未等到输出 %q，已收: %q", substr, out.String())
		}
	}
}

// waitMessage 等一条满足 pred 的消息（timeout 内）。
func (c *terminalWSClient) waitMessage(t *testing.T, timeout time.Duration, pred func(terminal.ServerMessage) bool) terminal.ServerMessage {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case msg := <-c.msgs:
			if pred(msg) {
				return msg
			}
		case <-deadline:
			t.Fatalf("超时未等到目标消息")
			return terminal.ServerMessage{}
		}
	}
}

func terminalURL(ts *httptest.Server, deviceID string) string {
	return "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/devices/" + deviceID + "/terminal"
}

// createSSHDeviceViaAPI 建一个配好 SSH 的设备（127.0.0.1 回环 + 测试 SSH 端口）。
func createSSHDeviceViaAPI(t *testing.T, handler http.Handler, cookie *http.Cookie, sshPort int, password string) string {
	t.Helper()
	body := `{"name":"TERM-1","mac":"AA:BB:CC:DD:EE:21","ip":"127.0.0.1","agent_id":"agent-home-lan","device_type":"pc","status_method":"ping","sleep_type":"ssh","ssh_user":"testuser","ssh_port":` + itoa(sshPort) + `,"ssh_password":` + jsonString(password) + `}`
	return createDeviceViaAPI(t, handler, cookie, body)
}

func TestTerminalRequiresLogin(t *testing.T) {
	_, _, ts := setupM3Server(t)
	// 不带 Cookie 拨 WS：应 401（withAuth 在升级前拦截）。
	_, resp, err := websocket.DefaultDialer.Dial(terminalURL(ts, "no-such"), nil)
	if err == nil {
		t.Fatalf("未登录应无法建立终端 WS")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，got resp=%v err=%v", resp, err)
	}
}

func TestTerminalDeviceNotFound(t *testing.T) {
	_, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	c := dialTerminal(t, terminalURL(ts, "no-such-id"), cookie)
	msg := c.waitMessage(t, 5*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "设备不存在") {
		t.Fatalf("应报设备不存在，got %q", msg.Message)
	}
}

func TestTerminalRequiresSSHConfig(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")

	// sleep_type=none 的设备：应报未配置 SSH。
	noneID := createDeviceViaAPI(t, handler, cookie,
		`{"name":"NONE","mac":"00:11:22:33:44:31","ip":"192.168.1.31","agent_id":"agent-home-lan","device_type":"pc","status_method":"ping"}`)
	c := dialTerminal(t, terminalURL(ts, noneID), cookie)
	msg := c.waitMessage(t, 5*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "未配置 SSH") {
		t.Fatalf("非 SSH 设备应报未配置 SSH，got %q", msg.Message)
	}

	// sleep_type=ssh 但没存密码：应报密码未配置。
	// 直接入库（跳过 API 校验——API 创建 SSH 设备时密码必填）。
	if err := srv.repo.CreateDevice(&device.Device{
		Name: "NOPASS", MAC: "00:11:22:33:44:32", IP: "127.0.0.1",
		AgentID: "agent-home-lan", DeviceType: "pc", StatusMethod: "ping",
		SleepType: "ssh", SSHUser: "testuser", SSHPort: 22,
	}); err != nil {
		t.Fatalf("直接入库无密码 SSH 设备失败: %v", err)
	}
	noPassDev, err := srv.repo.GetDeviceByMAC("00:11:22:33:44:32")
	if err != nil {
		t.Fatalf("查无密码设备失败: %v", err)
	}
	c2 := dialTerminal(t, terminalURL(ts, noPassDev.ID), cookie)
	msg2 := c2.waitMessage(t, 5*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg2.Message, "SSH 密码未配置") {
		t.Fatalf("无密码 SSH 设备应报密码未配置，got %q", msg2.Message)
	}
}

func TestTerminalHappyPath(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "testpass")

	c := dialTerminal(t, terminalURL(ts, id), cookie)
	c.sendAuth("testpass")
	c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "ready" })
	c.sendInput("echo api-terminal-ok\n")
	c.waitOutput(t, "api-terminal-ok", 10*time.Second)
	c.sendInput("exit\n")
	exitMsg := c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != terminal.ExitSSHClosed {
		t.Fatalf("exit 原因应为 %s，got %s", terminal.ExitSSHClosed, exitMsg.Reason)
	}

	// 审计应有 terminal_open 与 terminal_close（不含击键/输出）。
	// terminal_close 在会话收尾时异步写入，轮询等待。
	var entries []audit.LogEntry
	var opened, closed bool
	deadline := time.Now().Add(10 * time.Second)
	for {
		var err error
		entries, err = srv.auditLog.ListRecent(10)
		if err != nil {
			t.Fatalf("查审计失败: %v", err)
		}
		opened, closed = false, false
		for _, e := range entries {
			if e.TargetID == id && e.Action == "terminal_open" {
				opened = true
			}
			if e.TargetID == id && e.Action == "terminal_close" {
				closed = true
			}
		}
		if (opened && closed) || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, e := range entries {
		if e.TargetID == id && e.Action == "terminal_open" {
			opened = true
		}
		if e.TargetID == id && e.Action == "terminal_close" {
			closed = true
			if strings.Contains(e.Detail, "api-terminal-ok") {
				t.Fatalf("审计 detail 不应含终端输出/击键，got %q", e.Detail)
			}
		}
	}
	if !opened || !closed {
		t.Fatalf("审计应有 terminal_open 与 terminal_close，got opened=%v closed=%v", opened, closed)
	}
}

func TestTerminalWrongPassword(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "wrongpass")

	// 现输密码 wrongpass（与已存密码同值，但终端一律用现输密码拨号，
	// 测试 SSH 服务器只认 testpass，故必然被拒）。
	c := dialTerminal(t, terminalURL(ts, id), cookie)
	c.sendAuth("wrongpass")
	msg := c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "密码错误") {
		t.Fatalf("密码错误应回明确的密码错误文案，got %q", msg.Message)
	}

	// 审计应有 terminal_open_failed。
	entries, err := srv.auditLog.ListRecent(10)
	if err != nil {
		t.Fatalf("查审计失败: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.TargetID == id && e.Action == "terminal_open_failed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("密码错误应记 terminal_open_failed 审计")
	}
}

// TestTerminalCloseAction：关闭审计动作按结束原因选（全站走查：
// pong_timeout / idle_timeout 关闭仍标“成功”）。
// closed / ssh_closed 是正常结束 → terminal_close；
// pong_timeout / idle_timeout / error 是非正常关闭 → terminal_close_failed。
func TestTerminalCloseAction(t *testing.T) {
	cases := []struct {
		reason string
		want   string
	}{
		{terminal.ExitClosed, "terminal_close"},
		{terminal.ExitSSHClosed, "terminal_close"},
		{terminal.ExitPongTimeout, "terminal_close_failed"},
		{terminal.ExitIdleTimeout, "terminal_close_failed"},
		{terminal.ExitMaxLifetime, "terminal_close_failed"},
		{terminal.ExitRevoked, "terminal_close"},
		{terminal.ExitError, "terminal_close_failed"},
		{"", "terminal_close"},
	}
	for _, tc := range cases {
		if got := terminalCloseAction(tc.reason); got != tc.want {
			t.Errorf("terminalCloseAction(%q) = %q, want %q", tc.reason, got, tc.want)
		}
	}
}

// TestTerminalCloseFailedAuditResult：terminal_close_failed 走审计既有的
// _failed 派生（契约 §9.1）与 result 筛选，不新增存储列。
// 直接写两条审计行再按 result 筛：failed 侧只应有 terminal_close_failed
// （result=failed），success 侧只应有 terminal_close。
func TestTerminalCloseFailedAuditResult(t *testing.T) {
	srv, _, _ := setupM3Server(t)
	if err := srv.auditLog.Record("admin", "terminal_close", "device", "dev-ok", "关闭 SSH 终端：ok，原因 closed，持续 1s", "10.0.0.6"); err != nil {
		t.Fatalf("写 terminal_close 审计失败: %v", err)
	}
	if err := srv.auditLog.Record("admin", "terminal_close_failed", "device", "dev-bad", "关闭 SSH 终端：bad，原因 pong_timeout，持续 1s", "10.0.0.6"); err != nil {
		t.Fatalf("写 terminal_close_failed 审计失败: %v", err)
	}
	failed, _, err := srv.auditLog.ListFiltered(audit.Filter{Result: "failed"}, 1, 50)
	if err != nil {
		t.Fatalf("按 result=failed 查审计失败: %v", err)
	}
	var failedBad, failedOK bool
	for _, e := range failed {
		if e.TargetID == "dev-bad" && e.Action == "terminal_close_failed" {
			failedBad = true
			if e.Result != "failed" {
				t.Errorf("terminal_close_failed 的 result 应为 failed，got %q", e.Result)
			}
		}
		if e.TargetID == "dev-ok" {
			failedOK = true
		}
	}
	if !failedBad {
		t.Fatalf("result=failed 应含 terminal_close_failed 行")
	}
	if failedOK {
		t.Fatalf("result=failed 不应含 terminal_close 行")
	}
	success, _, err := srv.auditLog.ListFiltered(audit.Filter{Result: "success"}, 1, 50)
	if err != nil {
		t.Fatalf("按 result=success 查审计失败: %v", err)
	}
	var successOK, successBad bool
	for _, e := range success {
		if e.TargetID == "dev-ok" && e.Action == "terminal_close" {
			successOK = true
			if e.Result != "success" {
				t.Errorf("terminal_close 的 result 应为 success，got %q", e.Result)
			}
		}
		if e.TargetID == "dev-bad" {
			successBad = true
		}
	}
	if !successOK {
		t.Fatalf("result=success 应含 terminal_close 行")
	}
	if successBad {
		t.Fatalf("result=success 不应含 terminal_close_failed 行")
	}
}

func TestTerminalDisabledDevice(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "testpass")
	// 禁用设备（API 部分更新）。
	rec := doAPI(t, handler, cookie, http.MethodPut, "/api/v1/devices/"+id, `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("禁用设备应 200，got %d: %s", rec.Code, rec.Body.String())
	}
	c := dialTerminal(t, terminalURL(ts, id), cookie)
	msg := c.waitMessage(t, 5*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "设备已禁用") {
		t.Fatalf("禁用设备应报设备已禁用，got %q", msg.Message)
	}
}

func TestTerminalSessionLimit(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "testpass")

	// 上限收紧到 1：第一个会话占住后，第二个应被拒绝。
	srv.terminals = terminal.NewManager(1)
	c1 := dialTerminal(t, terminalURL(ts, id), cookie)
	c1.sendAuth("testpass")
	c1.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "ready" })
	c2 := dialTerminal(t, terminalURL(ts, id), cookie)
	msg := c2.waitMessage(t, 5*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "已达上限") {
		t.Fatalf("达上限应报会话数已达上限，got %q", msg.Message)
	}
	// 释放第一个会话后应能再开。
	c1.close()
	deadline := time.Now().Add(5 * time.Second)
	for srv.terminals.Count() != 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	c3 := dialTerminal(t, terminalURL(ts, id), cookie)
	c3.sendAuth("testpass")
	c3.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "ready" })
	c3.sendInput("echo limit-ok\n")
	c3.waitOutput(t, "limit-ok", 10*time.Second)
	c3.close()
}

// openResult 是并发开会话的一路结果（T7 用；worker 协程里不能调
// t.Fatalf，失败只记在结果里，由主协程统一断言）。
type openResult struct {
	ready  bool
	errMsg string
	c      *terminalWSClient
}

// openTerminalRaw 在 worker 协程里开一个终端会话：拨 WS、发 auth，
// 等 ready 或 error。dialTerminal/sendAuth/waitMessage 都调 t.Fatalf，
// 不能在 worker 协程里用，这里只用不碰 testing.T 的底层方法。
func openTerminalRaw(url string, cookie *http.Cookie) openResult {
	header := http.Header{}
	if cookie != nil {
		header.Set("Cookie", cookie.String())
	}
	conn, _, err := websocket.DefaultDialer.Dial(url, header)
	if err != nil {
		return openResult{errMsg: "dial: " + err.Error()}
	}
	c := &terminalWSClient{conn: conn, msgs: make(chan terminal.ServerMessage, 64), done: make(chan struct{})}
	go c.readLoop()
	if err := c.writeJSON(map[string]string{"type": "auth", "password": "testpass"}); err != nil {
		return openResult{errMsg: "auth: " + err.Error(), c: c}
	}
	deadline := time.After(15 * time.Second)
	for {
		select {
		case msg := <-c.msgs:
			if msg.Type == "ready" {
				return openResult{ready: true, c: c}
			}
			if msg.Type == "error" {
				return openResult{errMsg: msg.Message, c: c}
			}
		case <-deadline:
			return openResult{errMsg: "timeout", c: c}
		}
	}
}

func TestTerminalConcurrentSessionLimit(t *testing.T) {
	// 回归 T7：20 路并发开会话（同一登录用户）。Manager.Add 是原子
	// 判定（V17），handler 预检只是提前拒绝——v0.4.4 起 per-user
	// 上限 5 先于全局 10 生效，并发下应恰好 5 个成功、15 个报
	// 已达上限，无超卖；全部关闭后计数归零，应能再开。
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "testpass")

	results := make(chan openResult, 20)
	for i := 0; i < 20; i++ {
		go func() { results <- openTerminalRaw(terminalURL(ts, id), cookie) }()
	}
	var ready []*terminalWSClient
	for i := 0; i < 20; i++ {
		r := <-results
		if r.ready {
			ready = append(ready, r.c)
			continue
		}
		if !strings.Contains(r.errMsg, "已达上限") {
			t.Errorf("被拒的一路应报已达上限，got %q", r.errMsg)
		}
		if r.c != nil {
			r.c.close()
		}
	}
	if len(ready) != terminal.DefaultMaxSessionsPerUser {
		t.Fatalf("应恰好 %d 个会话成功（per-user 上限），got %d", terminal.DefaultMaxSessionsPerUser, len(ready))
	}
	if n := srv.terminals.Count(); n != terminal.DefaultMaxSessionsPerUser {
		t.Fatalf("登记计数应为 %d，got %d", terminal.DefaultMaxSessionsPerUser, n)
	}
	for _, c := range ready {
		c.close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for srv.terminals.Count() != 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := srv.terminals.Count(); n != 0 {
		t.Fatalf("关闭后计数应归零，got %d", n)
	}
	c := dialTerminal(t, terminalURL(ts, id), cookie)
	c.sendAuth("testpass")
	c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "ready" })
	c.close()
}

// TestTerminalNoAuthNoDial：连上 WS 但一直不发 auth 就断开，
// 服务端一次也不拨号（测试 SSH 服务器收不到认证尝试），且不记
// terminal_open_failed——未尝试拨号不是一次失败（B-P3-3），
// 也不记 terminal_open。
func TestTerminalNoAuthNoDial(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "testpass")

	c := dialTerminal(t, terminalURL(ts, id), cookie)
	// 等会话登记（handler 已完成前置校验、在等 auth），再断开。
	deadline := time.Now().Add(5 * time.Second)
	for srv.terminals.Count() != 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.terminals.Count() != 1 {
		t.Fatalf("会话未登记")
	}
	c.close()
	// 等会话结束（Remove 在 handler 返回时执行，之后审计已定稿）。
	deadline = time.Now().Add(5 * time.Second)
	for srv.terminals.Count() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.terminals.Count() != 0 {
		t.Fatalf("断开后会话应注销")
	}
	if n := sshSrv.AuthCount(); n != 0 {
		t.Fatalf("没收到 auth 就不应拨号，SSH 认证尝试应为 0，got %d", n)
	}
	entries, err := srv.auditLog.ListRecent(10)
	if err != nil {
		t.Fatalf("查审计失败: %v", err)
	}
	for _, e := range entries {
		if e.TargetID == id && e.Action == "terminal_open_failed" {
			t.Fatalf("未发 auth 就断开不应记 terminal_open_failed 审计")
		}
		if e.TargetID == id && e.Action == "terminal_open" {
			t.Fatalf("无 auth 不应记 terminal_open 审计")
		}
	}
}

// TestTerminalAuthIgnoresStoredPassword：已存密码与现输密码不同时，
// 终端用现输密码拨号——现输正确能连，说明没有回落到已存密码。
func TestTerminalAuthIgnoresStoredPassword(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	// 设备里存的是 wrongpass，现输 testpass（正确）应能连上。
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "wrongpass")

	c := dialTerminal(t, terminalURL(ts, id), cookie)
	c.sendAuth("testpass")
	c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "ready" })
	c.sendInput("echo stored-ignored\n")
	c.waitOutput(t, "stored-ignored", 10*time.Second)
	c.close()
}

// waitTerminalRegistered 等 handler 完成前置校验并登记会话（最多 timeout）。
func waitTerminalRegistered(t *testing.T, srv *Server, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for srv.terminals.Count() != 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.terminals.Count() != 1 {
		t.Fatalf("会话未登记")
	}
}

// TestTerminalDialRereadsDevice：dial 闭包之前捕获建连接时的设备快照，
// 建连接后管理员改了 IP/端口，已建立的终端仍连旧目标；现在拨号前
// 重读设备行（B-P3-8）。
func TestTerminalDialRereadsDevice(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv1 := newTerminalTestSSHServer(t)
	sshSrv2 := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv1.port(), "testpass")

	c := dialTerminal(t, terminalURL(ts, id), cookie)
	waitTerminalRegistered(t, srv, 5*time.Second)
	// 建连接后、发 auth 前，把设备改到第二台 SSH 服务器。
	dev, err := srv.repo.GetDevice(id)
	if err != nil {
		t.Fatalf("读设备失败: %v", err)
	}
	dev.IP = "127.0.0.1"
	dev.SSHPort = sshSrv2.port()
	if err := srv.repo.UpdateDevice(id, dev); err != nil {
		t.Fatalf("改设备失败: %v", err)
	}
	c.sendAuth("testpass")
	c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "ready" })
	c.sendInput("echo reread-ok\n")
	c.waitOutput(t, "reread-ok", 10*time.Second)
	if n := sshSrv1.AuthCount(); n != 0 {
		t.Fatalf("拨号应用新设备行，旧目标认证尝试应为 0，got %d", n)
	}
	if n := sshSrv2.AuthCount(); n != 1 {
		t.Fatalf("拨号应用新设备行，新目标认证尝试应为 1，got %d", n)
	}
	c.close()
}

// TestTerminalDialDeletedDevice：建连接后设备被删，拨号前重读失败应
// fail-closed，不拿旧快照继续拨号（B-P3-8）。
func TestTerminalDialDeletedDevice(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "testpass")

	c := dialTerminal(t, terminalURL(ts, id), cookie)
	waitTerminalRegistered(t, srv, 5*time.Second)
	if err := srv.repo.DeleteDevice(id); err != nil {
		t.Fatalf("删设备失败: %v", err)
	}
	c.sendAuth("testpass")
	msg := c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "重新读取设备失败") {
		t.Fatalf("设备已删应报重读失败，got %q", msg.Message)
	}
	if n := sshSrv.AuthCount(); n != 0 {
		t.Fatalf("设备已删不应拨号，SSH 认证尝试应为 0，got %d", n)
	}
	// 拨号失败应记 terminal_open_failed（真正尝试过拨号，B-P3-3 的反面）。
	deadline := time.Now().Add(5 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		entries, err := srv.auditLog.ListRecent(10)
		if err != nil {
			t.Fatalf("查审计失败: %v", err)
		}
		for _, e := range entries {
			if e.TargetID == id && e.Action == "terminal_open_failed" {
				found = true
			}
		}
		if found {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !found {
		t.Fatalf("拨号失败应记 terminal_open_failed 审计")
	}
}

// TestTerminalDialDisabledAfterConnect：建连接后、发 auth 前设备被禁用，
// 拨号前重读后必须重新校验启用状态并 fail-closed，不拨号。
func TestTerminalDialDisabledAfterConnect(t *testing.T) {
	srv, handler, ts := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, cookie, sshSrv.port(), "testpass")

	c := dialTerminal(t, terminalURL(ts, id), cookie)
	waitTerminalRegistered(t, srv, 5*time.Second)

	dev, err := srv.repo.GetDevice(id)
	if err != nil {
		t.Fatalf("读设备失败: %v", err)
	}
	disabled := false
	dev.Enabled = &disabled
	if err := srv.repo.UpdateDevice(id, dev); err != nil {
		t.Fatalf("禁用设备失败: %v", err)
	}
	c.sendAuth("testpass")
	msg := c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "设备已禁用") {
		t.Fatalf("设备已禁用应拒绝拨号，got %q", msg.Message)
	}
	if n := sshSrv.AuthCount(); n != 0 {
		t.Fatalf("设备已禁用不应拨号，SSH 认证尝试应为 0，got %d", n)
	}
	c.close()
}

// ---- v0.4.4：登出/改密/设备禁用/删除撤销终端、per-user 上限 ----

// openReadyTerminal 开一个终端会话并等到 ready（auth 密码 testpass）。
func openReadyTerminal(t *testing.T, ts *httptest.Server, deviceID string, cookie *http.Cookie) *terminalWSClient {
	t.Helper()
	c := dialTerminal(t, terminalURL(ts, deviceID), cookie)
	c.sendAuth("testpass")
	c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "ready" })
	return c
}

// waitTerminalExit 等一条 exit 并断言原因。
func waitTerminalExit(t *testing.T, c *terminalWSClient, wantReason string) {
	t.Helper()
	msg := c.waitMessage(t, 10*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "exit" })
	if msg.Reason != wantReason {
		t.Fatalf("exit 原因应为 %s，got %s", wantReason, msg.Reason)
	}
}

// setupTerminalRevocation 建服务 + SSH 设备，返回常用件。
func setupTerminalRevocation(t *testing.T) (*Server, http.Handler, *httptest.Server, string) {
	t.Helper()
	srv, handler, ts := setupM3Server(t)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	sshSrv := newTerminalTestSSHServer(t)
	id := createSSHDeviceViaAPI(t, handler, loginCookie(t, handler), sshSrv.port(), "testpass")
	return srv, handler, ts, id
}

// TestTerminalLogoutClosesOnlyThatLoginSession：登出只关本次登录
// （JTI）开的终端，同一用户另一登录会话的终端不受影响。
func TestTerminalLogoutClosesOnlyThatLoginSession(t *testing.T) {
	_, handler, ts, id := setupTerminalRevocation(t)
	cookie1 := loginCookie(t, handler)
	cookie2 := loginCookie(t, handler)
	c1 := openReadyTerminal(t, ts, id, cookie1)
	c2 := openReadyTerminal(t, ts, id, cookie2)

	rec := doAPI(t, handler, cookie1, http.MethodPost, "/api/v1/auth/logout", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("登出应 200，got %d: %s", rec.Code, rec.Body.String())
	}
	waitTerminalExit(t, c1, terminal.ExitRevoked)
	// 另一登录会话的终端仍可用。
	c2.sendInput("echo after-logout-ok\n")
	c2.waitOutput(t, "after-logout-ok", 10*time.Second)
	c2.close()
}

// TestTerminalChangePasswordClosesAllUserSessions：改密关该用户
// 全部终端（含其他登录会话开的）。
func TestTerminalChangePasswordClosesAllUserSessions(t *testing.T) {
	_, handler, ts, id := setupTerminalRevocation(t)
	cookie1 := loginCookie(t, handler)
	cookie2 := loginCookie(t, handler)
	c1 := openReadyTerminal(t, ts, id, cookie1)
	c2 := openReadyTerminal(t, ts, id, cookie2)

	rec := doAPI(t, handler, cookie1, http.MethodPost, "/api/v1/auth/change-password",
		`{"current_password":"`+testAdminPass+`","new_password":"new-password-456"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("改密应 200，got %d: %s", rec.Code, rec.Body.String())
	}
	waitTerminalExit(t, c1, terminal.ExitRevoked)
	waitTerminalExit(t, c2, terminal.ExitRevoked)
}

// TestTerminalDeviceDisableClosesSession：设备禁用后已开终端被
// 撤销，且审计 terminal_close 原因记 revoked。
func TestTerminalDeviceDisableClosesSession(t *testing.T) {
	srv, handler, ts, id := setupTerminalRevocation(t)
	cookie := loginCookie(t, handler)
	c := openReadyTerminal(t, ts, id, cookie)

	rec := doAPI(t, handler, cookie, http.MethodPut, "/api/v1/devices/"+id, `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("禁用设备应 200，got %d: %s", rec.Code, rec.Body.String())
	}
	waitTerminalExit(t, c, terminal.ExitRevoked)

	// 审计应有 terminal_close 且 detail 含原因 revoked（异步写入，轮询）。
	deadline := time.Now().Add(10 * time.Second)
	for {
		entries, err := srv.auditLog.ListRecent(50)
		if err != nil {
			t.Fatalf("查审计失败: %v", err)
		}
		found := false
		for _, e := range entries {
			if e.TargetID == id && e.Action == "terminal_close" && strings.Contains(e.Detail, terminal.ExitRevoked) {
				found = true
			}
		}
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("审计应有原因 revoked 的 terminal_close")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestTerminalDeviceDeleteClosesSession：设备删除后已开终端被撤销。
func TestTerminalDeviceDeleteClosesSession(t *testing.T) {
	_, handler, ts, id := setupTerminalRevocation(t)
	cookie := loginCookie(t, handler)
	c := openReadyTerminal(t, ts, id, cookie)

	rec := doAPI(t, handler, cookie, http.MethodDelete, "/api/v1/devices/"+id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("删除设备应 200，got %d: %s", rec.Code, rec.Body.String())
	}
	waitTerminalExit(t, c, terminal.ExitRevoked)
}

// TestTerminalPerUserLimit：同一用户第 6 个终端被拒（全局上限 10
// 未达）；释放一个后可再开。
func TestTerminalPerUserLimit(t *testing.T) {
	srv, handler, ts, id := setupTerminalRevocation(t)
	cookie := loginCookie(t, handler)
	var clients []*terminalWSClient
	for i := 0; i < terminal.DefaultMaxSessionsPerUser; i++ {
		clients = append(clients, openReadyTerminal(t, ts, id, cookie))
	}
	if n := srv.terminals.Count(); n != terminal.DefaultMaxSessionsPerUser {
		t.Fatalf("登记计数应为 %d，got %d", terminal.DefaultMaxSessionsPerUser, n)
	}
	// 第 6 个：WS 能升级，但应收到已达上限 error（不拨号、不起 shell）。
	c6 := dialTerminal(t, terminalURL(ts, id), cookie)
	msg := c6.waitMessage(t, 5*time.Second, func(m terminal.ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(msg.Message, "已达上限") {
		t.Fatalf("第 6 个会话应报已达上限，got %q", msg.Message)
	}
	c6.close()
	// 释放一个后可再开。
	clients[0].close()
	deadline := time.Now().Add(5 * time.Second)
	for srv.terminals.Count() != terminal.DefaultMaxSessionsPerUser-1 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	c7 := openReadyTerminal(t, ts, id, cookie)
	c7.close()
	for _, c := range clients[1:] {
		c.close()
	}
}
