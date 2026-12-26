package terminal

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

// testSSHServer 是进程内真实 SSH 协议测试服务器（与 internal/sleep 的
// testSSHServer 同款模式，本包自带一份——sleep 的测试服务器不导出，
// 且终端需要 pty + shell，而非 exec）：
//   - 密码认证 testuser/testpass；
//   - 接受 pty-req 与 window-change（记录尺寸）；
//   - shell 请求时用 `script -qec /bin/sh /dev/null` 在真 pty 下起一个
//     shell（行缓冲、回显、作业控制都与真终端一致），桥接通道与进程。
type testSSHServer struct {
	t        *testing.T
	listener net.Listener
	signer   ssh.Signer

	mu          sync.Mutex
	authSeen    []string
	ptySizes    [][2]int // 每次 pty-req / window-change 的 (cols, rows)
	shells      int      // 已起的 shell 数
	shellClosed int      // 已结束的 shell 数
	// noReadShell 为真时 shell 请求只回 true、不读通道输入：模拟前台
	// 程序不消费 stdin（如 sleep），客户端 stdin 写顶满 2MB 通道
	// 窗口后会阻塞（B-P2-3 回归用）。
	noReadShell bool
	// floodShell 为真时 shell 请求后持续写 8KB 输出洪泛，直到通道
	// 关闭：模拟大输出 + 慢客户端的背压（T6 回归用）。
	floodShell bool
}

func newTestSSHServer(t *testing.T) *testSSHServer {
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
	s := &testSSHServer{t: t, listener: ln, signer: signer}
	config := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			s.mu.Lock()
			s.authSeen = append(s.authSeen, conn.User()+":"+string(password))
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

func (s *testSSHServer) addr() string { return s.listener.Addr().String() }

func (s *testSSHServer) fingerprint() string {
	sum := sha256.Sum256(s.signer.PublicKey().Marshal())
	return hex.EncodeToString(sum[:])
}

func (s *testSSHServer) serve(config *ssh.ServerConfig) {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn, config)
	}
}

func (s *testSSHServer) handleConn(netConn net.Conn, config *ssh.ServerConfig) {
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

func (s *testSSHServer) handleSession(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	// shell 在单独协程里跑，请求循环继续消费 pty-req / window-change；
	// 否则 resize 到达时循环正堵在 runShell 里，永远处理不到。
	shellDone := make(chan struct{})
	shellStarted := false
	for req := range requests {
		switch req.Type {
		case "pty-req":
			var p struct {
				Term          string
				Cols, Rows    uint32
				Width, Height uint32
				Modelist      string
			}
			if err := ssh.Unmarshal(req.Payload, &p); err == nil {
				s.mu.Lock()
				s.ptySizes = append(s.ptySizes, [2]int{int(p.Cols), int(p.Rows)})
				s.mu.Unlock()
			}
			_ = req.Reply(true, nil)
		case "window-change":
			var p struct{ Cols, Rows, Width, Height uint32 }
			if err := ssh.Unmarshal(req.Payload, &p); err == nil {
				s.mu.Lock()
				s.ptySizes = append(s.ptySizes, [2]int{int(p.Cols), int(p.Rows)})
				s.mu.Unlock()
			}
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			if s.noReadShell {
				// 壳不读通道输入：通道窗口顶满后客户端的 stdin 写
				// 会阻塞；请求循环本身继续跑（resize 仍能处理）。
				continue
			}
			if s.floodShell {
				// 输出洪泛：8KB 一块不停写，直到通道关闭。
				// WakeHub 侧 pumpOutput 持续读、向 WS 同步发送；
				// 对端不读时顶到 10 秒写超时即结束会话（T6）。
				go func() {
					chunk := bytes.Repeat([]byte("y"), 8<<10)
					for {
						if _, err := channel.Write(chunk); err != nil {
							return
						}
					}
				}()
				continue
			}
			if !shellStarted {
				shellStarted = true
				go func() {
					s.runShell(channel)
					close(shellDone)
					// shell 退出后关通道（真 sshd 的行为）：客户端
					// 的 session.Wait() 要收到 exit-status 且通道
					// EOF 才返回，只发 exit-status 不关通道会一直堵住。
					_ = channel.Close()
				}()
			}
		default:
			_ = req.Reply(false, nil)
		}
	}
	// 客户端已关通道：等 shell 自行退出（stdin EOF），最多 2 秒。
	if shellStarted {
		select {
		case <-shellDone:
		case <-time.After(2 * time.Second):
		}
	}
}

// runShell 在真 pty 下起 /bin/sh 并桥接通道。进程退出后发 exit-status 0。
//
// 注意：不能用 cmd.Run() 且把通道直接当 stdin——Run 会等 stdin 拷贝
// 协程结束，而该协程读通道直到 EOF，通道却要等客户端收到 exit-status
// 后才关，于是 Run 永远等不到 exit-status 就发不出去（死锁，
// TestSessionEchoResizeAndExit 实测命中）。改成 StdinPipe + 自有拷贝
// 协程：Wait 只等进程退出与 stdout/stderr 拷贝，stdin 喂入不再阻塞它。
func (s *testSSHServer) runShell(channel ssh.Channel) {
	s.mu.Lock()
	s.shells++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.shellClosed++
		s.mu.Unlock()
	}()
	cmd := exec.Command("script", "-qec", "/bin/sh", "/dev/null")
	stdinW, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	cmd.Stdout = channel
	cmd.Stderr = channel
	// 把通道上的输入喂给 shell stdin（独立协程，不阻塞 cmd.Wait）。
	go func() {
		_, _ = io.Copy(stdinW, channel)
		_ = stdinW.Close()
	}()
	if err := cmd.Start(); err != nil {
		return
	}
	_ = cmd.Wait()
	_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
}

func (s *testSSHServer) ptySizeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.ptySizes)
}

// authCount 返回测试 SSH 服务器收到的密码认证尝试次数。
func (s *testSSHServer) authCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.authSeen)
}

func (s *testSSHServer) lastPTYSize() [2]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ptySizes) == 0 {
		return [2]int{0, 0}
	}
	return s.ptySizes[len(s.ptySizes)-1]
}

func (s *testSSHServer) shellStats() (started, closed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shells, s.shellClosed
}

// dialTestSSH 用 DialSSH 同款参数连测试服务器（密码认证，不校验指纹）。
func dialTestSSH(t *testing.T, srv *testSSHServer) *ssh.Client {
	t.Helper()
	config := &ssh.ClientConfig{
		User: "testuser",
		Auth: []ssh.AuthMethod{ssh.Password("testpass")},
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			return nil
		},
		Timeout: 5 * time.Second,
	}
	client, err := ssh.Dial("tcp", srv.addr(), config)
	if err != nil {
		t.Fatalf("拨测试 SSH 失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// testWSClient 是测试用浏览器端：自动回 pong（可关），收到的服务端
// 消息进 msgs 通道。
type testWSClient struct {
	t        *testing.T
	conn     *websocket.Conn
	msgs     chan ServerMessage
	autoPong bool
	done     chan struct{}
	// writeMu 串行化客户端写：gorilla 禁止并发写，读循环的自动
	// pong 回复与测试主协程的 send 会撞上（race 实测命中）。
	writeMu sync.Mutex
}

func newTestWSClient(t *testing.T, url string, autoPong bool) *testWSClient {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("拨 WS 失败: %v", err)
	}
	c := &testWSClient{t: t, conn: conn, msgs: make(chan ServerMessage, 64), autoPong: autoPong, done: make(chan struct{})}
	t.Cleanup(func() { c.close() })
	go c.readLoop()
	return c
}

func (c *testWSClient) readLoop() {
	defer close(c.done)
	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg ServerMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msg.Type == "ping" && c.autoPong {
			_ = c.writeJSON(clientMessage{Type: "pong"})
			continue
		}
		select {
		case c.msgs <- msg:
		default:
		}
	}
}

func (c *testWSClient) writeJSON(v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WriteJSON(v)
}

func (c *testWSClient) writeMessage(messageType int, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WriteMessage(messageType, data)
}

func (c *testWSClient) send(msg clientMessage) {
	c.t.Helper()
	if err := c.writeJSON(msg); err != nil {
		c.t.Fatalf("发 WS 消息失败: %v", err)
	}
}

func (c *testWSClient) sendInput(s string) {
	c.send(clientMessage{Type: "input", Data: base64.StdEncoding.EncodeToString([]byte(s))})
}

func (c *testWSClient) close() {
	_ = c.conn.Close()
	// 等读循环退出（最多 1 秒），避免 goroutine 泄漏进下一测试。
	select {
	case <-c.done:
	case <-time.After(time.Second):
	}
}

// readUntil 在 timeout 内等一条满足 pred 的消息，返回它的 output 文本
// 累积（output 消息的 data 解 base64 后拼接）与最后一条消息。
func (c *testWSClient) readUntil(t *testing.T, timeout time.Duration, pred func(ServerMessage) bool) (string, ServerMessage) {
	t.Helper()
	var out strings.Builder
	deadline := time.After(timeout)
	for {
		select {
		case msg := <-c.msgs:
			if msg.Type == "output" && msg.Data != "" {
				if b, err := base64.StdEncoding.DecodeString(msg.Data); err == nil {
					out.Write(b)
				}
			}
			if pred(msg) {
				return out.String(), msg
			}
		case <-deadline:
			t.Fatalf("超时未等到目标消息，已收输出: %q", out.String())
			return "", ServerMessage{}
		}
	}
}

// waitOutput 等输出里出现 substr（timeout 内）。
func (c *testWSClient) waitOutput(t *testing.T, substr string, timeout time.Duration) {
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

// serveTerminal 起一个 httptest WS 服务：升级后即建 terminal.Session 跑起来。
// 返回服务 URL（ws://…）与会话结束原因通道。
func serveTerminal(t *testing.T, sshSrv *testSSHServer, opts Options) (string, chan string) {
	t.Helper()
	reasonCh := make(chan string, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		client := dialTestSSH(t, sshSrv)
		o := opts
		o.WS = ws
		o.SSHClient = client
		o.OnClose = func(reason string, d time.Duration) {
			select {
			case reasonCh <- reason:
			default:
			}
			if opts.OnClose != nil {
				opts.OnClose(reason, d)
			}
		}
		sess := NewSession(o)
		_ = sess.Run()
		_ = client.Close()
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), reasonCh
}

// serveTerminalAuth 起一个走 auth 流程的 httptest WS 服务：会话收到首条
// auth 消息后，用该密码拨测试 SSH 服务器（testuser/ 密码须为 testpass）。
// 返回服务 URL（ws://…）与会话结束原因通道。
func serveTerminalAuth(t *testing.T, sshSrv *testSSHServer, opts Options) (string, chan string) {
	t.Helper()
	reasonCh := make(chan string, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		o := opts
		o.WS = ws
		o.SSHClient = nil
		o.Dial = func(ctx context.Context, password string) (*ssh.Client, error) {
			config := &ssh.ClientConfig{
				User: "testuser",
				Auth: []ssh.AuthMethod{ssh.Password(password)},
				HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
					return nil
				},
				Timeout: 5 * time.Second,
			}
			return ssh.Dial("tcp", sshSrv.addr(), config)
		}
		o.OnClose = func(reason string, d time.Duration) {
			select {
			case reasonCh <- reason:
			default:
			}
			if opts.OnClose != nil {
				opts.OnClose(reason, d)
			}
		}
		sess := NewSession(o)
		_ = sess.Run()
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), reasonCh
}

// sendAuth 发首条 auth 消息（本次会话的 SSH 密码）。
func (c *testWSClient) sendAuth(password string) {
	c.t.Helper()
	if err := c.writeJSON(clientMessage{Type: "auth", Password: password}); err != nil {
		c.t.Fatalf("发 auth 消息失败: %v", err)
	}
}

func TestSessionEchoResizeAndExit(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminal(t, sshSrv, Options{})
	c := newTestWSClient(t, url, true)

	// 等 ready。
	_, ready := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	if ready.Cols != DefaultCols || ready.Rows != DefaultRows {
		t.Fatalf("ready 应带默认尺寸 %dx%d，got %dx%d", DefaultCols, DefaultRows, ready.Cols, ready.Rows)
	}
	if n, _ := sshSrv.shellStats(); n != 1 {
		// ready 已到但服务器侧 shell 计数可能还没来得及加（1.5 核沙箱全量
		// 并行下调度会抖）：等一等再断言，起不来照样失败。
		deadline := time.Now().Add(5 * time.Second)
		for {
			if n, _ := sshSrv.shellStats(); n == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("应起 1 个 shell，got %d", n)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// resize 应被服务端记录。
	c.send(clientMessage{Type: "resize", Cols: 120, Rows: 40})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got := sshSrv.lastPTYSize(); got == [2]int{120, 40} {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resize 未到达 SSH 端，当前记录: %v", sshSrv.ptySizes)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 发命令、收回显与输出。
	c.sendInput("echo hello-terminal\n")
	c.waitOutput(t, "hello-terminal", 10*time.Second)

	// 敲 exit：shell 退出，浏览器应收到 exit(ssh_closed)，OnClose 同值。
	c.sendInput("exit\n")
	_, exitMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitSSHClosed {
		t.Fatalf("exit 原因应为 %s，got %s", ExitSSHClosed, exitMsg.Reason)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitSSHClosed {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitSSHClosed, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
	// 反向验证：shell 确实在服务端结束了。
	deadline = time.Now().Add(5 * time.Second)
	for {
		_, closed := sshSrv.shellStats()
		if closed >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("服务端 shell 未结束")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSessionIdleTimeout(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminal(t, sshSrv, Options{
		IdleTimeout:      2 * time.Second,
		PingInterval:     time.Hour, // 本测试不发 ping，只测空闲
		PongTimeout:      time.Hour,
		WatchdogInterval: 200 * time.Millisecond,
	})
	c := newTestWSClient(t, url, true)
	c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	// 之后什么都不发：shell 起始 prompt 输出后即空闲，2 秒后应被断开。
	_, exitMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitIdleTimeout {
		t.Fatalf("exit 原因应为 %s，got %s", ExitIdleTimeout, exitMsg.Reason)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitIdleTimeout {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitIdleTimeout, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

func TestSessionPongTimeout(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminal(t, sshSrv, Options{
		IdleTimeout:      time.Hour,
		PingInterval:     200 * time.Millisecond,
		PongTimeout:      600 * time.Millisecond,
		WatchdogInterval: 100 * time.Millisecond,
	})
	// 客户端读消息但从不回 pong。
	c := newTestWSClient(t, url, false)
	c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	_, exitMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitPongTimeout {
		t.Fatalf("exit 原因应为 %s，got %s", ExitPongTimeout, exitMsg.Reason)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitPongTimeout {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitPongTimeout, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

func TestSessionWriteDeadlineEndsSession(t *testing.T) {
	// 回归：半开连接上 WriteJSON 会一直堵住（无写超时），输出泵与
	// 看门狗都被卡死，空闲/pong 超时再也跑不到，会话泄漏。本测试
	// 模拟对端已死但不读消息：客户端只写不读，服务端输出把双方
	// 内核缓冲写满后，写必须在 WriteTimeout 内报错、会话随即以
	// closed 结束；没修之前这里会一直卡住，等不到 OnClose。
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminal(t, sshSrv, Options{
		WriteTimeout:     200 * time.Millisecond,
		IdleTimeout:      time.Hour, // 只测写失败，不让空闲超时抢先
		PingInterval:     100 * time.Millisecond,
		PongTimeout:      time.Hour, // 只测写失败，不让 pong 超时抢先
		WatchdogInterval: 100 * time.Millisecond,
	})
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("拨 WS 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// 收紧客户端接收缓冲，让输出更快把缓冲写满（不依赖默认缓冲大小）。
	if tc, ok := conn.UnderlyingConn().(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096)
	}
	// 等 shell 起好（不读消息，只等时间；输入会在泵启动后处理）。
	time.Sleep(time.Second)
	// 约 3.5MB 输出：远超双方内核缓冲之和，写必然堵住。
	if err := conn.WriteJSON(clientMessage{Type: "input", Data: base64.StdEncoding.EncodeToString([]byte("seq 1 500000\n"))}); err != nil {
		t.Fatalf("发 input 失败: %v", err)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitClosed {
			t.Fatalf("写失败后 OnClose 原因应为 %s，got %s", ExitClosed, reason)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("写堵住后 15 秒内会话仍未结束（写超时未生效）")
	}
}

func TestSessionBrowserCloseEndsShell(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminal(t, sshSrv, Options{})
	c := newTestWSClient(t, url, true)
	c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	c.close()
	select {
	case reason := <-reasonCh:
		if reason != ExitClosed {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitClosed, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("浏览器断开后 OnClose 未被调用")
	}
	// 反向验证：服务端 shell 随会话结束而退出。
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, closed := sshSrv.shellStats()
		if closed >= 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("浏览器断开后服务端 shell 未结束")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSessionBadInputIgnored(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, _ := serveTerminal(t, sshSrv, Options{})
	c := newTestWSClient(t, url, true)
	c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	// 畸形 JSON 与非法 base64 应被忽略，会话继续可用。
	_ = c.writeMessage(websocket.TextMessage, []byte("{not json"))
	_ = c.writeJSON(clientMessage{Type: "input", Data: "!!!not-base64!!!"})
	_ = c.writeJSON(clientMessage{Type: "resize", Cols: -1, Rows: 0})
	c.sendInput("echo still-alive\n")
	c.waitOutput(t, "still-alive", 10*time.Second)
}

func TestManagerLimit(t *testing.T) {
	m := NewManager(1)
	if m.Count() != 0 {
		t.Fatalf("初始应为 0，got %d", m.Count())
	}
	s1 := NewSession(Options{})
	s2 := NewSession(Options{})
	if !m.Add(s1) {
		t.Fatalf("第一个会话应能登记")
	}
	if m.Add(s2) {
		t.Fatalf("达上限后第二个会话应被拒绝")
	}
	if m.Count() != 1 {
		t.Fatalf("计数应为 1，got %d", m.Count())
	}
	m.Remove(s1.ID())
	if !m.Add(s2) {
		t.Fatalf("注销后应能再登记")
	}
	if m.Count() != 1 {
		t.Fatalf("计数应为 1，got %d", m.Count())
	}
}

func TestSessionClosedClientFails(t *testing.T) {
	// SSH 客户端已关时建会话应失败：浏览器收到 error 消息，
	// OnClose 原因应为 ExitError。
	sshSrv := newTestSSHServer(t)
	client := dialTestSSH(t, sshSrv)
	_ = client.Close()

	reasonCh := make(chan string, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		sess := NewSession(Options{WS: ws, SSHClient: client, OnClose: func(reason string, d time.Duration) {
			reasonCh <- reason
		}})
		_ = sess.Run()
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := newTestWSClient(t, wsURL, true)
	// 30s 而非 10s：error 路径本身是瞬时的（隔离跑 0.01s），但全套件
	// -race 负载下（沙箱 1.5 核）消息投递曾超过 10s 导致偶发超时
	// （最终审查 race 轮）；30s 仍是有意义的上界，error 永不到时
	// 测试照样失败。
	_, errMsg := c.readUntil(t, 30*time.Second, func(m ServerMessage) bool { return m.Type == "error" })
	if errMsg.Message == "" {
		t.Fatalf("应收到 error 消息")
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitError {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitError, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

// TestSessionAuthSuccess：auth 密码正确时能建 shell、回显、退出。
func TestSessionAuthSuccess(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminalAuth(t, sshSrv, Options{})
	c := newTestWSClient(t, url, true)
	c.sendAuth("testpass")
	_, ready := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	if ready.Cols != DefaultCols || ready.Rows != DefaultRows {
		t.Fatalf("ready 应带默认尺寸 %dx%d，got %dx%d", DefaultCols, DefaultRows, ready.Cols, ready.Rows)
	}
	if n := sshSrv.authCount(); n != 1 {
		t.Fatalf("正确密码应恰好拨号 1 次，got %d", n)
	}
	c.sendInput("echo auth-ok\n")
	c.waitOutput(t, "auth-ok", 10*time.Second)
	c.sendInput("exit\n")
	_, exitMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitSSHClosed {
		t.Fatalf("exit 原因应为 %s，got %s", ExitSSHClosed, exitMsg.Reason)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitSSHClosed {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitSSHClosed, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

// TestSessionAuthWrongPassword：auth 密码错误时回明确错误、不断言 shell、
// 不回落（测试 SSH 服务器只认 testpass，wrongpass 必然被拒）。
func TestSessionAuthWrongPassword(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminalAuth(t, sshSrv, Options{})
	c := newTestWSClient(t, url, true)
	c.sendAuth("wrongpass")
	_, errMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "error" })
	if !strings.Contains(errMsg.Message, "密码错误") {
		t.Fatalf("密码错误应回明确的密码错误文案，got %q", errMsg.Message)
	}
	// 反向验证：密码错了没起 shell（Dial 被拒后直接断开）。
	if n, _ := sshSrv.shellStats(); n != 0 {
		t.Fatalf("密码错误不应起 shell，got %d", n)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitError {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitError, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

// TestSessionAuthWrongPasswordErrorPrompt：密码错误时 error 帧必须及时
// 到达客户端（全站走查：输错密码后终端页 15 秒以上无报错；服务端
// 本应立即发 error 并断开——本测试把“及时”钉死，免得将来拨号重试
// 之类改动把失败拖过拨号预算）。
// 计时从发 auth 起算：本地测试 SSH 立即拒掉错误密码，正常耗时远小于
// 1 秒；5 秒上限既容得下沙箱调度抖动，又远小于 10 秒拨号预算与实测
// 的 15 秒静默。只钉服务端行为：帧已发出且连接已关闭即通过，
// 浏览器收不收得到、显不显示是前端的事（见报告）。
func TestSessionAuthWrongPasswordErrorPrompt(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminalAuth(t, sshSrv, Options{})
	c := newTestWSClient(t, url, true)
	start := time.Now()
	c.sendAuth("wrongpass")
	_, errMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "error" })
	elapsed := time.Since(start)
	if !strings.Contains(errMsg.Message, "密码错误") {
		t.Fatalf("密码错误应回明确的密码错误文案，got %q", errMsg.Message)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("错误密码的 error 帧应 5 秒内到达，实际耗时 %s", elapsed)
	}
	// error 帧之后连接应随即关闭（finish(ExitError) 关 WS），
	// 读循环退出即证明服务端已关闭连接。
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatalf("收到 error 帧后 5 秒内连接仍未关闭")
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitError {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitError, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

// TestSessionAuthTimeout：一直不发 auth 时超时断开，且一次也没拨号。
func TestSessionAuthTimeout(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminalAuth(t, sshSrv, Options{AuthTimeout: 500 * time.Millisecond})
	c := newTestWSClient(t, url, true)
	// 什么都不发：500ms 后服务端应回 error 并断开。
	_, errMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "error" })
	if errMsg.Message == "" {
		t.Fatalf("超时应回 error 消息")
	}
	if n := sshSrv.authCount(); n != 0 {
		t.Fatalf("没收到 auth 就不应拨号，SSH 认证尝试应为 0，got %d", n)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitError {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitError, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

// TestSessionAuthFirstMessageMustBeAuth：首条消息不是 auth 时拒绝，
// 不拨号（input 先到也不行）。
func TestSessionAuthFirstMessageMustBeAuth(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminalAuth(t, sshSrv, Options{})
	c := newTestWSClient(t, url, true)
	c.sendInput("echo should-not-run\n")
	_, errMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "error" })
	if errMsg.Message == "" {
		t.Fatalf("首条非 auth 消息应回 error")
	}
	if n := sshSrv.authCount(); n != 0 {
		t.Fatalf("首条非 auth 就不应拨号，SSH 认证尝试应为 0，got %d", n)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitError {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitError, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

func TestSessionAuthOversizedFirstFrame(t *testing.T) {
	// 回归 B-P2-2：首条消息无读上限时，10MB 首帧会被整帧读进内存再
	// Unmarshal、甚至拿 10MB 密码去拨号；现在 waitAuth 前同样限 64KB，
	// 超限即拒绝，不拨号。
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminalAuth(t, sshSrv, Options{})
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("拨 WS 失败: %v", err)
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	// 首帧必须是合法 auth（带 10MB 密码）：旧实现会整帧读进内存、
	// Unmarshal 成功、拿 10MB 密码去拨号；新实现在 64KB 处截断，
	// 根本不拨号。垃圾帧测不出这个区别（旧实现也在 Unmarshal 处拒掉）。
	var buf bytes.Buffer
	buf.WriteString(`{"type":"auth","password":"`)
	buf.Write(bytes.Repeat([]byte("A"), 10<<20))
	buf.WriteString(`"}`)
	huge := buf.Bytes()
	// 10MB 帧发进已满的 socket 会阻塞写端，放协程里发。
	go func() { _ = conn.WriteMessage(websocket.TextMessage, huge) }()
	// 服务端应以 1009 关闭连接（不必读完整帧）。注意 gorilla 在读限
	// 超限时会自动发 close 1009 帧，error 文案抢不过它——断言 1009
	// 本身就是读限在 waitAuth 阶段已生效的证据：旧实现会读完整帧、
	// 走到拨号失败回一条 "密码错误" 的 error 消息，不会发 1009。
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	sawErr := false
	sawClose := false
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Logf("读到连接结束: %v", err)
			if websocket.IsCloseError(err, websocket.CloseMessageTooBig) {
				sawClose = true
			}
			break
		}
		var msg ServerMessage
		if json.Unmarshal(raw, &msg) == nil && msg.Type == "error" {
			sawErr = true
		}
	}
	if !sawClose {
		t.Fatalf("超大首帧应以 1009 关闭连接（读限生效），got sawErr=%v sawClose=%v", sawErr, sawClose)
	}
	if n := sshSrv.authCount(); n != 0 {
		t.Fatalf("超大首帧不应拨号，SSH 认证尝试应为 0，got %d", n)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitError {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitError, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("超大首帧后 OnClose 未被调用")
	}
}

func TestSessionPongSurvivesBlockedStdin(t *testing.T) {
	// 回归 B-P2-3：前台程序不读 stdin 时，约 2MB 未消费输入顶满 SSH
	// 通道窗口，stdin.Write 无限阻塞；旧实现里读循环同步写 stdin，
	// 阻塞期间 pong 无人处理，看门狗 90 秒后误判 pong_timeout 杀死
	// 健康会话。新实现把写解耦到写协程 + 有界队列，读循环继续处理
	// pong，会话应一直活着（pong 超时参数已调小，不用真等 90 秒）。
	// 注意：超时参数不能压得太紧——600ms 级窗口在 -race 全量并行
	// （1.5 核共享 CPU）下会被调度延迟击穿，pong 回复晚到即误判，
	// 测试本身先 flaky（2026-12-06 全量 race 实测复现）；3 秒窗口
	// 仍比生产 90 秒小 30 倍，旧实现必在 3 秒内误判。
	sshSrv := newTestSSHServer(t)
	sshSrv.noReadShell = true
	url, reasonCh := serveTerminal(t, sshSrv, Options{
		IdleTimeout:      time.Hour,
		PingInterval:     500 * time.Millisecond,
		PongTimeout:      3 * time.Second,
		WatchdogInterval: 250 * time.Millisecond,
	})
	// goroutine 基线：会话正常关闭后应归零（写协程已退出）。
	before := runtime.NumGoroutine()
	c := newTestWSClient(t, url, true)
	c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })

	// 4MB 输入：约 2MB 顶满通道窗口 + 队列，其余被丢弃；写协程堵住。
	chunk := strings.Repeat("x", 40<<10)
	for i := 0; i < 100; i++ {
		c.sendInput(chunk)
	}
	// 等 16 秒（> 5 倍 pong 超时）：旧实现必已误判 pong_timeout。
	time.Sleep(16 * time.Second)
	drain := true
	for drain {
		select {
		case msg := <-c.msgs:
			if msg.Type == "exit" {
				t.Fatalf("stdin 阻塞期间不应收到 exit，got reason=%s", msg.Reason)
			}
		default:
			drain = false
		}
	}
	select {
	case reason := <-reasonCh:
		t.Fatalf("stdin 阻塞期间会话不应结束，got reason=%s", reason)
	default:
	}
	// 会话仍可用：resize 正常处理（读循环活着的直接证据）。
	c.send(clientMessage{Type: "resize", Cols: 120, Rows: 40})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got := sshSrv.lastPTYSize(); got == [2]int{120, 40} {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resize 未到达 SSH 端，读循环可能已死，当前记录: %v", sshSrv.ptySizes)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// 关闭后写协程退出、goroutine 归零。
	c.close()
	select {
	case reason := <-reasonCh:
		if reason != ExitClosed {
			t.Fatalf("关闭后 OnClose 原因应为 %s，got %s", ExitClosed, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("关闭后 OnClose 未被调用")
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		if n := runtime.NumGoroutine(); n <= before+3 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("关闭后 goroutine 未归零：基线 %d，当前 %d", before, runtime.NumGoroutine())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSessionSlowClientBackpressure(t *testing.T) {
	// 回归 T6：SSH 输出洪泛 + 不读的 WS 客户端。输出路径无队列、
	// 同步发送 + 10 秒写超时：写超时后会话应结束、goroutine 归零，
	// 服务端没有无限堆积。看门狗与空闲超时都调到 1 小时，本测试
	// 的结束只能来自写超时，不会被别的机制抢先。
	sshSrv := newTestSSHServer(t)
	sshSrv.floodShell = true
	url, reasonCh := serveTerminal(t, sshSrv, Options{
		IdleTimeout:      time.Hour,
		PingInterval:     time.Hour,
		PongTimeout:      time.Hour,
		WatchdogInterval: time.Hour,
	})
	before := runtime.NumGoroutine()
	// 原始客户端：只读到 ready，之后再也不读——模拟半开/慢客户端。
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("拨 WS 失败: %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("等 ready 失败: %v", err)
		}
		var msg ServerMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msg.Type == "ready" {
			break
		}
	}
	// 洪泛输出顶满 TCP 缓冲后，服务端写顶到 10 秒超时即结束会话。
	select {
	case reason := <-reasonCh:
		if reason != ExitClosed {
			t.Fatalf("慢客户端会话应以 %s 结束，got %s", ExitClosed, reason)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("慢客户端会话 30 秒内未结束，输出背压未生效")
	}
	_ = conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if n := runtime.NumGoroutine(); n <= before+3 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("关闭后 goroutine 未归零：基线 %d，当前 %d", before, runtime.NumGoroutine())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSessionIdleTimeoutSendsSingleExit(t *testing.T) {
	// 回归 B-P3-2：看门狗空闲分支之前先单独发一条 exit、再调 finish，
	// finish 内又发一条——浏览器收到两条相同的 exit 帧。
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminal(t, sshSrv, Options{
		IdleTimeout:      2 * time.Second,
		PingInterval:     time.Hour,
		PongTimeout:      time.Hour,
		WatchdogInterval: 200 * time.Millisecond,
	})
	c := newTestWSClient(t, url, true)
	c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	_, exitMsg := c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitIdleTimeout {
		t.Fatalf("exit 原因应为 %s，got %s", ExitIdleTimeout, exitMsg.Reason)
	}
	// 再等 1 秒，把可能重复的第二条 exit 也收进来，一并计数。
	time.Sleep(time.Second)
	exits := 1
	drain := true
	for drain {
		select {
		case msg := <-c.msgs:
			if msg.Type == "exit" {
				exits++
			}
		default:
			drain = false
		}
	}
	if exits != 1 {
		t.Fatalf("空闲超时应只发一条 exit，got %d 条", exits)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitIdleTimeout {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitIdleTimeout, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

func TestSessionConcurrentFinishNotBlocked(t *testing.T) {
	// 回归 B-P3-2：finish 的 exit 发送在 closeOnce.Do 内时，某泵
	// 正占着 wsWrite 堵写，并发调 finish 的协程会被 Once 挡住 ~20 秒。
	// 现在发送移出 Do，输掉 Once 的调用方应立刻返回。
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	wsCh := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wsCh <- ws
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	client, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("拨 WS 失败: %v", err)
	}
	defer client.Close()
	// 客户端只写不读，收紧接收缓冲，让服务端的写尽快堵住。
	if tc, ok := client.UnderlyingConn().(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096)
	}
	serverWS := <-wsCh
	var onCloseCalls int32
	sess := NewSession(Options{
		WS:           serverWS,
		WriteTimeout: time.Second,
		OnClose: func(reason string, d time.Duration) {
			atomic.AddInt32(&onCloseCalls, 1)
		},
	})
	// 写协程持续占着 wsWrite（对端不读，每次写顶到 1 秒写超时）。
	stopWriter := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		big := ServerMessage{Type: "output", Data: strings.Repeat("A", 1<<20)}
		for {
			select {
			case <-stopWriter:
				return
			default:
			}
			_ = sess.sendMessage(big)
		}
	}()
	time.Sleep(300 * time.Millisecond) // 等写协程堵住
	// 两路并发调 finish：其一赢 Once、去等写锁（最长 ~2 秒）；
	// 另一路应立刻返回同一原因。
	type res struct {
		reason string
		took   time.Duration
	}
	results := make(chan res, 2)
	for i := 0; i < 2; i++ {
		go func() {
			start := time.Now()
			reason := sess.finish(ExitClosed)
			results <- res{reason, time.Since(start)}
		}()
	}
	collect := func() (res, res) {
		timeout := time.After(15 * time.Second)
		var got []res
		for len(got) < 2 {
			select {
			case r := <-results:
				got = append(got, r)
			case <-timeout:
				t.Fatalf("两次 finish 应在 15 秒内都返回，只收到 %d 次", len(got))
			}
		}
		return got[0], got[1]
	}
	r1, r2 := collect()
	close(stopWriter)
	<-writerDone
	if r1.reason != ExitClosed || r2.reason != ExitClosed {
		t.Fatalf("两次 finish 应都返回 %s，got %q / %q", ExitClosed, r1.reason, r2.reason)
	}
	fastest := r1.took
	if r2.took < fastest {
		fastest = r2.took
	}
	if fastest > time.Second {
		t.Fatalf("输掉 Once 的 finish 调用应立刻返回，两次耗时 %v / %v", r1.took, r2.took)
	}
	if n := atomic.LoadInt32(&onCloseCalls); n != 1 {
		t.Fatalf("OnClose 应恰好调用 1 次，got %d", n)
	}
}

func TestSessionDialCancelledByRequestContext(t *testing.T) {
	// 回归 B-P3-4：拨号 ctx 之前由 Background 派生，浏览器在拨号
	// 10 秒窗口内断开也取消不了拨号；现在继承 HTTP 请求 context。
	ctx, cancel := context.WithCancel(context.Background())
	dialStarted := make(chan struct{})
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	reasonCh := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		sess := NewSession(Options{
			WS: ws,
			Dial: func(dialCtx context.Context, password string) (*ssh.Client, error) {
				close(dialStarted)
				<-dialCtx.Done()
				return nil, dialCtx.Err()
			},
			RequestContext: ctx,
			OnClose: func(reason string, d time.Duration) {
				select {
				case reasonCh <- reason:
				default:
				}
			},
		})
		_ = sess.Run()
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := newTestWSClient(t, wsURL, true)
	c.sendAuth("whatever")
	// 等拨号开始，再取消请求 context：Run 应很快返回，不等 10 秒。
	select {
	case <-dialStarted:
	case <-time.After(5 * time.Second):
		t.Fatalf("拨号未开始")
	}
	cancel()
	select {
	case reason := <-reasonCh:
		if reason != ExitError {
			t.Fatalf("取消拨号后 OnClose 原因应为 %s，got %s", ExitError, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("取消请求 context 后 5 秒内会话仍未结束（拨号未继承请求 context）")
	}
}

// ---- v0.4.4：会话撤销 / 绝对寿命 / per-user 上限 ----

// TestManagerPerUserLimit：per-user 上限 5（第 6 个被拒），其他用户
// 与无用户名会话不受该用户计数影响；全局上限仍独立生效。
func TestManagerPerUserLimit(t *testing.T) {
	m := NewManager(DefaultMaxSessions)
	if m.Max() != DefaultMaxSessions || m.MaxPerUser() != DefaultMaxSessionsPerUser {
		t.Fatalf("默认上限应为全局 %d / per-user %d，got %d / %d",
			DefaultMaxSessions, DefaultMaxSessionsPerUser, m.Max(), m.MaxPerUser())
	}
	for i := 0; i < DefaultMaxSessionsPerUser; i++ {
		if !m.Add(NewSession(Options{Username: "alice", JTI: "jti-a", DeviceID: "dev-1"})) {
			t.Fatalf("alice 第 %d 个会话应能登记", i+1)
		}
	}
	if m.Add(NewSession(Options{Username: "alice", JTI: "jti-a2", DeviceID: "dev-1"})) {
		t.Fatalf("alice 第 %d 个会话应被 per-user 上限拒绝", DefaultMaxSessionsPerUser+1)
	}
	if got := m.CountByUsername("alice"); got != DefaultMaxSessionsPerUser {
		t.Fatalf("alice 计数应为 %d，got %d", DefaultMaxSessionsPerUser, got)
	}
	// 其他用户不受 alice 计数影响。
	if !m.Add(NewSession(Options{Username: "bob", JTI: "jti-b", DeviceID: "dev-1"})) {
		t.Fatalf("bob 的会话不应被 alice 的 per-user 上限拒绝")
	}
	// 注销一个后 alice 应能再登记。
	for _, s := range m.sessions {
		if s.username == "alice" {
			m.Remove(s.ID())
			break
		}
	}
	if !m.Add(NewSession(Options{Username: "alice", JTI: "jti-a3", DeviceID: "dev-1"})) {
		t.Fatalf("注销后 alice 应能再登记")
	}

	// 全局上限独立于 per-user：per-user 放宽到 100 时全局 3 仍封顶。
	g := NewManagerWithLimits(3, 100)
	for i := 0; i < 3; i++ {
		if !g.Add(NewSession(Options{Username: "alice"})) {
			t.Fatalf("全局上限内第 %d 个会话应能登记", i+1)
		}
	}
	if g.Add(NewSession(Options{Username: "bob"})) {
		t.Fatalf("达全局上限后新会话应被拒绝")
	}
}

// TestManagerCloseByDimensions：按 username/JTI/deviceID 撤销只关
// 匹配的会话，原因均为 revoked；空入参不关任何会话。
func TestManagerCloseByDimensions(t *testing.T) {
	m := NewManagerWithLimits(100, 100)
	reasons := make(chan string, 16)
	mk := func(user, jti, dev string) *Session {
		s := NewSession(Options{
			Username: user, JTI: jti, DeviceID: dev,
			OnClose: func(reason string, d time.Duration) { reasons <- reason },
		})
		if !m.Add(s) {
			t.Fatalf("登记会话 %s/%s/%s 失败", user, jti, dev)
		}
		return s
	}
	mk("alice", "jti-1", "dev-1")
	mk("alice", "jti-1", "dev-2")
	mk("alice", "jti-2", "dev-1")
	mk("bob", "jti-3", "dev-1")

	if n := m.CloseByJTI(""); n != 0 {
		t.Fatalf("空 JTI 不应关任何会话，got %d", n)
	}
	if n := m.CloseByUsername(""); n != 0 {
		t.Fatalf("空 username 不应关任何会话，got %d", n)
	}
	if n := m.CloseByDeviceID(""); n != 0 {
		t.Fatalf("空 deviceID 不应关任何会话，got %d", n)
	}
	// 登出语义：只关 jti-1 的两个，alice/jti-2 与 bob 不受影响。
	if n := m.CloseByJTI("jti-1"); n != 2 {
		t.Fatalf("CloseByJTI(jti-1) 应关 2 个，got %d", n)
	}
	// 设备禁用/删除语义：dev-1 还剩 alice/jti-2 与 bob/jti-3 两个
	// 未结束会话（jti-1 的 dev-1 已关，不重复计数）。
	if n := m.CloseByDeviceID("dev-1"); n != 2 {
		t.Fatalf("CloseByDeviceID(dev-1) 应关 2 个，got %d", n)
	}
	// 改密语义：alice 的会话此时已全部结束，再关为 0（不重复回调）。
	if n := m.CloseByUsername("alice"); n != 0 {
		t.Fatalf("CloseByUsername(alice) 应关 0 个（已全部结束），got %d", n)
	}
	// OnClose 恰好每个会话一次（4 个），原因全是 revoked：
	// 重复撤销不重复回调。
	for i := 0; i < 4; i++ {
		select {
		case r := <-reasons:
			if r != ExitRevoked {
				t.Fatalf("撤销原因应为 %s，got %s", ExitRevoked, r)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("OnClose 只收到 %d 次，应为 4 次", i)
		}
	}
	select {
	case r := <-reasons:
		t.Fatalf("OnClose 不应多于 4 次，多出原因 %s", r)
	case <-time.After(200 * time.Millisecond):
	}
}

// serveManagedTerminal 起一个带身份标记并登记到 mgr 的终端服务：
// 身份从 URL query 取（user/jti/device），模拟 API 层创建路径。
func serveManagedTerminal(t *testing.T, sshSrv *testSSHServer, mgr *Manager) string {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		client := dialTestSSH(t, sshSrv)
		q := r.URL.Query()
		sess := NewSession(Options{
			WS: ws, SSHClient: client,
			Username: q.Get("user"), JTI: q.Get("jti"), DeviceID: q.Get("device"),
		})
		if !mgr.Add(sess) {
			_ = ws.Close()
			_ = client.Close()
			return
		}
		defer mgr.Remove(sess.ID())
		_ = sess.Run()
		_ = client.Close()
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

// TestSessionRevokeSelectiveAndNoCrossTalk：双会话并行不串话；
// 按 JTI 撤销只断目标会话，另一会话继续可用。
func TestSessionRevokeSelectiveAndNoCrossTalk(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	mgr := NewManager(DefaultMaxSessions)
	url := serveManagedTerminal(t, sshSrv, mgr)

	c1 := newTestWSClient(t, url+"/?user=alice&jti=jti-1&device=dev-1", true)
	c2 := newTestWSClient(t, url+"/?user=alice&jti=jti-2&device=dev-1", true)
	c1.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	c2.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })

	// 各发各的标记：只应收到自己的输出。
	c1.sendInput("echo marker-one\n")
	c2.sendInput("echo marker-two\n")
	c1.waitOutput(t, "marker-one", 10*time.Second)
	c2.waitOutput(t, "marker-two", 10*time.Second)

	// 撤销 jti-1：c1 收 exit(revoked)，c2 不受影响、仍可执行。
	if n := mgr.CloseByJTI("jti-1"); n != 1 {
		t.Fatalf("CloseByJTI(jti-1) 应关 1 个，got %d", n)
	}
	_, exitMsg := c1.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitRevoked {
		t.Fatalf("被撤销会话 exit 原因应为 %s，got %s", ExitRevoked, exitMsg.Reason)
	}
	c2.sendInput("echo still-alive-two\n")
	c2.waitOutput(t, "still-alive-two", 10*time.Second)

	// 按设备撤销：c2 也断开（同一 device）。
	if n := mgr.CloseByDeviceID("dev-1"); n < 1 {
		t.Fatalf("CloseByDeviceID(dev-1) 应至少关 1 个，got %d", n)
	}
	_, exitMsg2 := c2.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg2.Reason != ExitRevoked {
		t.Fatalf("按设备撤销 exit 原因应为 %s，got %s", ExitRevoked, exitMsg2.Reason)
	}
}

// TestSessionMaxLifetimeDespiteActivity：持续输出也到期断开。
// 空闲超时设 3 秒、寿命 2 秒、shell 每 0.2 秒输出一行刷新活动：
// 若寿命被活动续命，会话不会在 2 秒断；断开原因须为 max_lifetime。
func TestSessionMaxLifetimeDespiteActivity(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	url, reasonCh := serveTerminal(t, sshSrv, Options{
		IdleTimeout:      3 * time.Second,
		PingInterval:     200 * time.Millisecond,
		PongTimeout:      5 * time.Second,
		MaxLifetime:      2 * time.Second,
		WatchdogInterval: 100 * time.Millisecond,
	})
	c := newTestWSClient(t, url, true)
	c.readUntil(t, 10*time.Second, func(m ServerMessage) bool { return m.Type == "ready" })
	start := time.Now()
	c.sendInput("while true; do echo tick; sleep 0.2; done\n")
	// 先确认确实有持续输出（活动在刷新）。
	c.waitOutput(t, "tick", 10*time.Second)
	_, exitMsg := c.readUntil(t, 15*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitMaxLifetime {
		t.Fatalf("exit 原因应为 %s，got %s", ExitMaxLifetime, exitMsg.Reason)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("绝对寿命 2 秒应及时断开，实际耗时 %s", elapsed)
	}
	select {
	case reason := <-reasonCh:
		if reason != ExitMaxLifetime {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitMaxLifetime, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OnClose 未被调用")
	}
}

// TestSessionRevokeBeforeRun：登记后、Run 前被撤销，Run 直接以
// revoked 返回且不拨号。
func TestSessionRevokeBeforeRun(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	wsCh := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wsCh <- ws
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := newTestWSClient(t, wsURL, true)
	serverWS := <-wsCh

	dialed := make(chan struct{}, 1)
	mgr := NewManager(DefaultMaxSessions)
	sess := NewSession(Options{
		WS: serverWS, Username: "alice", JTI: "jti-1", DeviceID: "dev-1",
		Dial: func(ctx context.Context, password string) (*ssh.Client, error) {
			dialed <- struct{}{}
			return nil, errors.New("不应被调用")
		},
	})
	if !mgr.Add(sess) {
		t.Fatalf("登记失败")
	}
	if n := mgr.CloseByUsername("alice"); n != 1 {
		t.Fatalf("CloseByUsername 应关 1 个，got %d", n)
	}
	if reason := sess.Run(); reason != ExitRevoked {
		t.Fatalf("Run 原因应为 %s，got %s", ExitRevoked, reason)
	}
	select {
	case <-dialed:
		t.Fatalf("被撤销后不应拨号")
	default:
	}
	// 浏览器端应收到 exit(revoked)。
	_, exitMsg := c.readUntil(t, 5*time.Second, func(m ServerMessage) bool { return m.Type == "exit" })
	if exitMsg.Reason != ExitRevoked {
		t.Fatalf("exit 原因应为 %s，got %s", ExitRevoked, exitMsg.Reason)
	}
}

// TestSessionRevokeDuringDial：拨号进行中被撤销，拨号返回后不
// 起 shell、Run 以 revoked 返回。
func TestSessionRevokeDuringDial(t *testing.T) {
	sshSrv := newTestSSHServer(t)
	dialStarted := make(chan struct{})
	releaseDial := make(chan struct{})
	mgr := NewManager(DefaultMaxSessions)
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	reasonCh := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		sess := NewSession(Options{
			WS: ws, Username: "alice", JTI: "jti-1", DeviceID: "dev-1",
			Dial: func(ctx context.Context, password string) (*ssh.Client, error) {
				close(dialStarted)
				<-releaseDial
				config := &ssh.ClientConfig{
					User: "testuser",
					Auth: []ssh.AuthMethod{ssh.Password(password)},
					HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
						return nil
					},
					Timeout: 5 * time.Second,
				}
				return ssh.Dial("tcp", sshSrv.addr(), config)
			},
			OnClose: func(reason string, d time.Duration) {
				select {
				case reasonCh <- reason:
				default:
				}
			},
		})
		if !mgr.Add(sess) {
			_ = ws.Close()
			return
		}
		defer mgr.Remove(sess.ID())
		_ = sess.Run()
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := newTestWSClient(t, wsURL, true)
	c.sendAuth("testpass")
	select {
	case <-dialStarted:
	case <-time.After(5 * time.Second):
		t.Fatalf("拨号未开始")
	}
	if n := mgr.CloseByDeviceID("dev-1"); n != 1 {
		t.Fatalf("CloseByDeviceID 应关 1 个，got %d", n)
	}
	close(releaseDial)
	select {
	case reason := <-reasonCh:
		if reason != ExitRevoked {
			t.Fatalf("OnClose 原因应为 %s，got %s", ExitRevoked, reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("拨号中撤销后 OnClose 未被调用")
	}
	if n, _ := sshSrv.shellStats(); n != 0 {
		t.Fatalf("拨号中被撤销不应起 shell，got %d", n)
	}
}
