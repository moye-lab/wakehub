// Package terminal 是 WakeHub 的网页 SSH 终端（v0.4.0 新增）。
//
// 浏览器经 WebSocket 连到服务端，服务端用浏览器现输的 SSH 密码直连
// 目标设备开一个带 pty 的交互式 shell，两端字节流互通。SSH 拨号与认证
// 复用 internal/sleep 的 DialSSH（密码认证、TOFU 主机密钥、只许私有
// IP），本包只做 WebSocket ↔ SSH 会话的桥接与会话生命周期管理。
//
// 认证流程（v0.4.0 修订）：终端不再用服务端已存的 SSH 密码直连。
// WebSocket 建好后，浏览器须先发一条 auth 消息
// {"type":"auth","password":"..."}（密码只走 WS 文本帧，不放 URL）；
// 本包收到后才用该密码拨 SSH。密码错了回明确错误并断开，不回落到已
// 存密码；收不到 auth（超时或首条消息不是 auth）也不拨号。
//
// 线路协议（均为 JSON 文本帧，data 字段为 base64，避免终端原始字节
// 里出现非法 UTF-8 时 WebSocket 文本帧解析失败）：
//
//	浏览器 → 服务端：
//	  {"type":"auth","password":"..."}  首条消息：本次会话的 SSH 密码
//	  {"type":"input","data":"<base64>"}  终端输入字节
//	  {"type":"resize","cols":80,"rows":24} 终端尺寸变化
//	  {"type":"pong"}  应答服务端的 ping
//	服务端 → 浏览器：
//	  {"type":"ready","cols":80,"rows":24}  shell 已启动，可以输入
//	  {"type":"output","data":"<base64>"}  终端输出字节
//	  {"type":"ping"}  存活探测（浏览器须回 pong）
//	  {"type":"exit","reason":"..."}  会话结束（原因见 ExitReason*）
//	  {"type":"error","message":"..."}  建会话失败（pty/shell 启动失败等）
//
// 安全与审计：
//   - 会话只由 API 层在设备已配 SSH 且登录态有效时创建，本包不做鉴权；
//   - 密码、击键与终端输出不进日志、不进审计，审计只记会话的打开/关闭
//     （由调用方经 OnReady / OnClose 回调记录）；
//   - 空闲超时（默认 10 分钟无输入也无输出）自动断开；连续 3 次 ping
//     无 pong（默认 90 秒）判定连接已死并断开；并发会话数有上限
//     （Manager.MaxSessions，默认 10），防资源耗尽。
package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

// ExitReason* 是会话结束原因（exit 消息的 reason，也是 OnClose 的入参）。
const (
	// ExitClosed 是浏览器主动关闭 WebSocket（关页面、点断开）。
	ExitClosed = "closed"
	// ExitIdleTimeout 是空闲超时（无输入也无输出）。
	ExitIdleTimeout = "idle_timeout"
	// ExitPongTimeout 是连续 ping 无 pong，判定连接已死。
	ExitPongTimeout = "pong_timeout"
	// ExitSSHClosed 是目标 shell 退出（如用户敲 exit）或 SSH 会话断开。
	ExitSSHClosed = "ssh_closed"
	// ExitError 是建会话失败（pty/shell 启动失败等）。
	ExitError = "error"
)

// 默认会话参数。
const (
	// DefaultIdleTimeout 是空闲超时：无输入也无输出达此时长即断开。
	DefaultIdleTimeout = 10 * time.Minute
	// DefaultPingInterval 是服务端发 ping 的间隔。
	DefaultPingInterval = 30 * time.Second
	// DefaultPongTimeout 是连续无 pong 即判死的时长。
	DefaultPongTimeout = 90 * time.Second
	// DefaultMaxSessions 是单服务端并发终端会话上限。
	DefaultMaxSessions = 10
	// DefaultWriteTimeout 是单条 WS 消息的写超时：半开连接上 WriteJSON
	// 会一直堵住（无 deadline），看门狗发 ping 的协程与输出泵都会被
	// 卡死，空闲/pong 超时再也跑不到，会话就泄漏了。写失败即结束会话。
	DefaultWriteTimeout = 10 * time.Second
	// DefaultCols/DefaultRows 是客户端尚未发 resize 时的初始尺寸。
	DefaultCols = 80
	DefaultRows = 24
	// DefaultAuthTimeout 是等首条 auth 消息的超时（只防占位不发
	// auth 的连接；正常浏览器在 WS 打开后立刻发 auth）。
	DefaultAuthTimeout = 30 * time.Second
)

// maxWSMessageBytes 是单条 WS 消息上限（防超大 input 帧耗内存）。
const maxWSMessageBytes = 64 << 10

// outChunkBytes 是每条 output 消息最多携带的终端输出字节数。
const outChunkBytes = 8 << 10

// inputQueueSize 是 stdin 写队列的容量（条）：读循环只把 input 入队，
// 写协程慢慢写进 SSH 通道；队列满时新到的 input 直接丢弃，绝不阻塞
// 读循环——阻塞读循环会饿死 pong 处理，健康会话被误判 pong 超时
// 杀死（B-P2-3）。单条 input 解码后 ≤48KB，队列最多约 768KB 内存。
const inputQueueSize = 16

// clientMessage 是浏览器发来的消息。
type clientMessage struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	// Password 只用于首条 auth 消息（本次会话的 SSH 密码）。
	Password string `json:"password,omitempty"`
}

// ServerMessage 是服务端发给浏览器的消息。
type ServerMessage struct {
	Type    string `json:"type"`
	Data    string `json:"data,omitempty"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// Options 是建会话的入参。
type Options struct {
	// WS 是已升级的 WebSocket 连接（调用方负责升级与鉴权）。
	WS *websocket.Conn
	// SSHClient 是已认证的 SSH 客户端（调用方负责拨号与 TOFU）。
	// 与 Dial 二选一：Dial 非空时走“先收 auth 再拨号”流程（生产
	// 路径）；SSHClient 非空时用已拨好的客户端（测试用）。
	SSHClient *ssh.Client
	// Dial 是按 auth 密码拨号的回调（生产路径）：收到浏览器首条
	// auth 消息后调它拿 SSH 客户端；返回的客户端由会话负责关闭。
	// 拨号失败时 Run 回明确错误并断开，不回落到任何已存密码。
	Dial func(ctx context.Context, password string) (*ssh.Client, error)
	// RequestContext 是触发本次会话的 HTTP 请求 context：拨号用它
	// 派生（浏览器中途断开可取消拨号）；为空时用 Background。
	RequestContext context.Context
	// AuthTimeout 是等首条 auth 消息的超时（0 时用默认值；Dial 为空时无用）。
	AuthTimeout time.Duration
	// Cols/Rows 是初始终端尺寸（<=0 时用默认值）。
	Cols int
	Rows int
	// IdleTimeout 为 0 时用默认值；<=0 且显式想禁用时传负数——
	// 生产调用方不得禁用，测试可传较小正值。
	IdleTimeout time.Duration
	// PingInterval/PongTimeout 为 0 时用默认值。
	PingInterval time.Duration
	PongTimeout  time.Duration
	// WriteTimeout 是单条 WS 消息的写超时（0 时用默认值；测试可设小）。
	WriteTimeout time.Duration
	// WatchdogInterval 是空闲/pong 检查的间隔（0 时 5 秒；测试可设小）。
	WatchdogInterval time.Duration
	// OnReady 在 shell 启动、ready 消息发出后调用一次（调用方可
	// 在此记 terminal_open 审计）。
	OnReady func()
	// OnClose 在会话结束时恰好调用一次（reason 见 ExitReason*）。
	OnClose func(reason string, duration time.Duration)
}

// Session 是一次终端会话：一个 WebSocket 连接对应一个 SSH pty 会话。
type Session struct {
	id     string
	ws     *websocket.Conn
	client *ssh.Client
	// dial 非空时走“先收 auth 再拨号”流程；ownsClient 表示 client
	// 是本次 Run 里 dial 出来的，由会话负责关闭。
	dial        func(ctx context.Context, password string) (*ssh.Client, error)
	authTimeout time.Duration
	ownsClient  bool
	// parentCtx 是拨号的父 context（HTTP 请求 context，未设时为 Background）。
	parentCtx context.Context
	// inputCh 是 stdin 写队列：读循环入队，写协程出队写进 SSH 通道
	// （解耦后读循环永不阻塞在 stdin.Write 上，pong 始终有人处理）。
	inputCh chan []byte

	cols int
	rows int

	idleTimeout  time.Duration
	pingInterval time.Duration
	pongTimeout  time.Duration
	// writeTimeout 是单条 WS 消息的写超时。
	writeTimeout time.Duration
	// watchdogInterval 是空闲/pong 检查的间隔。
	watchdogInterval time.Duration

	onReady func()
	onClose func(reason string, duration time.Duration)

	mu        sync.Mutex // 保护 ws 写与 lastActivity/lastPong
	wsWrite   sync.Mutex // 串行化 ws 写（gorilla 要求同一时间一个写者）
	done      chan struct{}
	closeOnce sync.Once
	reason    string

	// lastActivity 是最近一次浏览器输入或 SSH 输出的时间。
	lastActivity time.Time
	// lastPong 是最近一次收到 pong 的时间。
	lastPong time.Time
	started  time.Time
}

// NewSession 建一个会话（不启动）。opts.WS 必填；opts.Dial 与
// opts.SSHClient 二选一（Dial 优先，走 auth 流程）。
func NewSession(opts Options) *Session {
	cols, rows := opts.Cols, opts.Rows
	if cols <= 0 {
		cols = DefaultCols
	}
	if rows <= 0 {
		rows = DefaultRows
	}
	authTimeout := opts.AuthTimeout
	if authTimeout <= 0 {
		authTimeout = DefaultAuthTimeout
	}
	idle := opts.IdleTimeout
	if idle == 0 {
		idle = DefaultIdleTimeout
	}
	ping := opts.PingInterval
	if ping == 0 {
		ping = DefaultPingInterval
	}
	pong := opts.PongTimeout
	if pong == 0 {
		pong = DefaultPongTimeout
	}
	writeTimeout := opts.WriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = DefaultWriteTimeout
	}
	watchdog := opts.WatchdogInterval
	if watchdog <= 0 {
		watchdog = 5 * time.Second
	}
	now := time.Now()
	return &Session{
		id:               uuid.NewString(),
		ws:               opts.WS,
		client:           opts.SSHClient,
		dial:             opts.Dial,
		authTimeout:      authTimeout,
		parentCtx:        opts.RequestContext,
		inputCh:          make(chan []byte, inputQueueSize),
		cols:             cols,
		rows:             rows,
		idleTimeout:      idle,
		pingInterval:     ping,
		pongTimeout:      pong,
		writeTimeout:     writeTimeout,
		watchdogInterval: watchdog,
		onReady:          opts.OnReady,
		onClose:          opts.OnClose,
		done:             make(chan struct{}),
		lastActivity:     now,
		lastPong:         now,
		started:          now,
	}
}

// ID 返回会话 ID（Manager 登记用）。
func (s *Session) ID() string { return s.id }

// waitAuth 读首条 WS 消息，期望是 auth（带本次会话的 SSH 密码）。
// 超时、断开、消息不是 auth 或密码为空都算失败（已发 error 消息）。
// 成功后清除读 deadline，免得影响后续 pumpInput 的读。
func (s *Session) waitAuth() (string, bool) {
	// 首条消息同样限 64KB：gorilla 默认无读上限，SetReadLimit 只在
	// pumpInput 开头调的话，认证客户端一条超大首帧就能把整帧读进
	// 内存再 Unmarshal（B-P2-2）。
	s.ws.SetReadLimit(maxWSMessageBytes)
	_ = s.ws.SetReadDeadline(time.Now().Add(s.authTimeout))
	defer s.ws.SetReadDeadline(time.Time{})
	_, raw, err := s.ws.ReadMessage()
	if err != nil {
		s.sendError("等待 SSH 密码超时或连接已断开，请重新输入密码连接")
		return "", false
	}
	var msg clientMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		s.sendError("认证消息格式错误，请重新输入密码连接")
		return "", false
	}
	if msg.Type != "auth" || msg.Password == "" {
		s.sendError("请先输入 SSH 密码进行认证")
		return "", false
	}
	return msg.Password, true
}

// dialErrorMessage 把拨号错误翻译成给浏览器看的明确文案。
// 认证失败（x/crypto/ssh 的 unable to authenticate）单独提示密码错误，
// 其余按原样返回（连接失败、超时等）。
func dialErrorMessage(err error) string {
	if err != nil && strings.Contains(err.Error(), "unable to authenticate") {
		return "SSH 密码错误，请检查后重新输入"
	}
	return "SSH 连接失败：" + err.Error()
}

// Run 启动 shell 并桥接双向数据流，直到任一端结束才返回。
// 返回的 reason 见 ExitReason*。Dial 路径下客户端由本函数关闭
// （dial 出来的归会话管）；SSHClient 路径下调用方仍须自己关 client。
func (s *Session) Run() string {
	if s.dial != nil {
		// 先收首条 auth 消息，拿到密码再拨号；收不到或密码错了
		// 直接回错误断开，不拨号、不回落到任何已存密码。
		password, ok := s.waitAuth()
		if !ok {
			return s.finish(ExitError)
		}
		// 拨号 ctx 继承 HTTP 请求 context：浏览器在拨号 10 秒窗口内
		// 断开，拨号随即取消，不再跑完才发现对端已死（B-P3-4）。
		parent := s.parentCtx
		if parent == nil {
			parent = context.Background()
		}
		dialCtx, cancel := context.WithTimeout(parent, 10*time.Second)
		client, err := s.dial(dialCtx, password)
		cancel()
		if err != nil {
			s.sendError(dialErrorMessage(err))
			return s.finish(ExitError)
		}
		s.client = client
		s.ownsClient = true
	}
	if s.client == nil {
		s.sendError("终端未配置 SSH 连接")
		return s.finish(ExitError)
	}
	defer func() {
		if s.ownsClient && s.client != nil {
			_ = s.client.Close()
		}
	}()

	session, err := s.client.NewSession()
	if err != nil {
		s.sendError("建立 SSH 会话失败: " + err.Error())
		return s.finish(ExitError)
	}
	defer session.Close()

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 38400,
		ssh.TTY_OP_OSPEED: 38400,
	}
	if err := session.RequestPty("xterm", s.rows, s.cols, modes); err != nil {
		s.sendError("目标不支持伪终端（pty）: " + err.Error())
		return s.finish(ExitError)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		s.sendError("建立 SSH 输入失败: " + err.Error())
		return s.finish(ExitError)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		s.sendError("建立 SSH 输出失败: " + err.Error())
		return s.finish(ExitError)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		s.sendError("建立 SSH 错误输出失败: " + err.Error())
		return s.finish(ExitError)
	}
	if err := session.Shell(); err != nil {
		s.sendError("启动目标 shell 失败: " + err.Error())
		return s.finish(ExitError)
	}

	// shell 已起：通知浏览器可以输入，随后启动三路泵。ready 发不出去
	// 说明对端已死（半开连接上写会顶到写超时才报错），直接结束会话，
	// 不等泵去发现——泵的读在半开连接上同样会一直堵住。
	if err := s.sendMessage(ServerMessage{Type: "ready", Cols: s.cols, Rows: s.rows}); err != nil {
		return s.finish(ExitClosed)
	}
	if s.onReady != nil {
		s.onReady()
	}

	shellDone := make(chan struct{})
	s.goSafe(func() {
		_ = session.Wait()
		close(shellDone)
	})
	s.goSafe(func() { s.pumpOutput(stdout) })
	s.goSafe(func() { s.pumpOutput(stderr) })
	s.goSafe(func() { s.pumpInput(session) })
	s.goSafe(func() { s.pumpStdin(stdin) })
	s.goSafe(s.watchdog)

	select {
	case <-s.done:
	case <-shellDone:
		s.finish(ExitSSHClosed)
	}
	// done 已关：输入/输出泵随即退出（监听 done 或读写错误）；
	// deferred 的 session.Close() 会打断可能阻塞的 stdin 写。
	s.mu.Lock()
	reason := s.reason
	s.mu.Unlock()
	return reason
}

// goSafe 起一个会话内协程：panic 不拖垮整个服务端进程（net/http
// 只保 handler 所在协程），收住后按 error 结束会话。
func (s *Session) goSafe(fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.finish(ExitError)
			}
		}()
		fn()
	}()
}

// pumpOutput 把一路 SSH 输出（stdout 或 stderr）以 base64 分块发给浏览器。
// 写失败（对端已死/半开连接上顶到写超时）即结束会话：不结束的话
// 这个泵会一直堵在 WriteJSON 上，而读泵在半开连接上也读不到错，
// 会话就泄漏了。
func (s *Session) pumpOutput(r io.Reader) {
	buf := make([]byte, outChunkBytes)
	for {
		select {
		case <-s.done:
			return
		default:
		}
		n, err := r.Read(buf)
		if n > 0 {
			s.touchActivity()
			if err := s.sendMessage(ServerMessage{Type: "output", Data: base64.StdEncoding.EncodeToString(buf[:n])}); err != nil {
				s.finish(ExitClosed)
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// pumpInput 读浏览器消息：input 入 stdin 写队列，resize 调整 pty
// 尺寸，pong 刷新存活时间。读出错（浏览器断开）即按 closed 结束会话。
//
// 注意：input 只入队、不直接写 stdin——x/crypto/ssh 的通道写在远端
// 窗口耗尽时会无限阻塞（前台程序不读 stdin 时约 2MB 未消费输入即
// 顶满），同步写会卡住整个读循环，pong/resize 无人处理，看门狗
// 90 秒后误判 pong 超时杀死健康会话（B-P2-3）。写由 pumpStdin
// 专职；队列满时丢弃新到的 input（读循环绝不能阻塞），丢的是
// 用户多粘的尾巴，会话本身不受影响。
func (s *Session) pumpInput(session *ssh.Session) {
	s.ws.SetReadLimit(maxWSMessageBytes)
	for {
		select {
		case <-s.done:
			return
		default:
		}
		_, raw, err := s.ws.ReadMessage()
		if err != nil {
			s.finish(ExitClosed)
			return
		}
		var msg clientMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "input":
			if msg.Data == "" {
				continue
			}
			data, err := base64.StdEncoding.DecodeString(msg.Data)
			if err != nil || len(data) == 0 {
				continue
			}
			s.touchActivity()
			select {
			case s.inputCh <- data:
			case <-s.done:
				return
			default:
				// 队列满：丢弃本次 input，读循环继续（见上）。
			}
		case "resize":
			if msg.Cols > 0 && msg.Rows > 0 && msg.Cols <= 1000 && msg.Rows <= 1000 {
				s.mu.Lock()
				s.cols, s.rows = msg.Cols, msg.Rows
				s.mu.Unlock()
				// 尺寸变化不致命：失败只记在案，会话继续。
				_ = session.WindowChange(msg.Rows, msg.Cols)
			}
		case "pong":
			s.mu.Lock()
			s.lastPong = time.Now()
			s.mu.Unlock()
		}
	}
}

// pumpStdin 把写队列里的输入写进 SSH stdin。写出错（目标关了通道）
// 即按 ssh_closed 结束会话；阻塞只卡住本协程，读循环与看门狗不受影响。
// 会话结束时 Run 的 deferred session.Close() 会打断可能阻塞的写。
func (s *Session) pumpStdin(stdin io.WriteCloser) {
	for {
		select {
		case <-s.done:
			return
		case data := <-s.inputCh:
			if _, err := stdin.Write(data); err != nil {
				s.finish(ExitSSHClosed)
				return
			}
		}
	}
}

// watchdog 按 WatchdogInterval 检查一次：发 ping、空闲超时、pong 超时。
// ping 写失败（对端已死/半开连接上顶到写超时）即结束会话：这个协
// 程是空闲/pong 超时的唯一检查者，写堵住会把它也卡死，会话泄漏。
func (s *Session) watchdog() {
	ticker := time.NewTicker(s.watchdogInterval)
	defer ticker.Stop()
	pingTicker := time.NewTicker(s.pingInterval)
	defer pingTicker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-pingTicker.C:
			if err := s.sendMessage(ServerMessage{Type: "ping"}); err != nil {
				s.finish(ExitClosed)
				return
			}
		case <-ticker.C:
			now := time.Now()
			s.mu.Lock()
			idle := now.Sub(s.lastActivity)
			sincePong := now.Sub(s.lastPong)
			s.mu.Unlock()
			if s.idleTimeout > 0 && idle > s.idleTimeout {
				// 只调 finish：它会发唯一一条 exit 帧；这里再先发
				// 一条会让浏览器收到两条相同 exit（B-P3-2）。
				s.finish(ExitIdleTimeout)
				return
			}
			if sincePong > s.pongTimeout {
				s.finish(ExitPongTimeout)
				return
			}
		}
	}
}

// touchActivity 刷新最近活动时间（浏览器输入或 SSH 输出）。
func (s *Session) touchActivity() {
	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()
}

// sendMessage 向浏览器发一条 JSON 消息。每次写都设写超时：半开连接
// 上 WriteJSON 会一直堵住（无 deadline 时），调用方须把返回的错误
// 当作会话已死处理（输出泵/看门狗收到错误即结束会话），否则写死
// 的协程会把空闲/pong 超时检查也卡住，会话泄漏。调用方不关心时
// （建会话失败的 error、finish 里最后的 exit）可忽略返回值。
func (s *Session) sendMessage(msg ServerMessage) error {
	s.wsWrite.Lock()
	defer s.wsWrite.Unlock()
	_ = s.ws.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	return s.ws.WriteJSON(msg)
}

// sendError 发一条 error 消息并关闭 WS（建会话失败时用）。
func (s *Session) sendError(message string) {
	s.sendMessage(ServerMessage{Type: "error", Message: message})
}

// finish 结束会话（只执行一次）：记原因、关 done、发一条 exit、
// 关 WS、调 OnClose。返回最终原因，供 Run 返回。
//
// 关键：发 exit 与关 WS 在 closeOnce.Do 之外——Do 的函数体内只关
// done、记原因。之前 exit 发送在 Do 内，某泵正占着 wsWrite 堵写
// （最长 10 秒）时，发送要先等锁、再顶自己的 10 秒 deadline，
// 另一个调 finish 的协程会被 Once 挡住 ~20 秒（B-P3-2）。现在
// 只有赢得 Once 的调用方可能等写锁，其余调用方 Do 一返回就读到
// 原因直接返回；done 已关，Run 不受发送快慢影响。
func (s *Session) finish(reason string) string {
	var (
		final    string
		duration time.Duration
		onClose  func(string, time.Duration)
		won      bool
	)
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.reason = reason
		final = reason
		duration = time.Since(s.started)
		onClose = s.onClose
		s.mu.Unlock()
		close(s.done)
		won = true
	})
	if !won {
		s.mu.Lock()
		final = s.reason
		s.mu.Unlock()
		return final
	}
	// 先发 exit 再关连接，让浏览器有机会看到结束原因。
	if reason != ExitError {
		s.sendMessage(ServerMessage{Type: "exit", Reason: reason})
	}
	_ = s.ws.Close()
	if onClose != nil {
		onClose(reason, duration)
	}
	return final
}

// Close 从外部结束会话（API 层不需要，但测试与将来管理接口可用）。
func (s *Session) Close() { s.finish(ExitClosed) }

// Manager 是会话注册表：记数并限流并发会话数。
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	max      int
}

// NewManager 建一个上限为 maxSessions 的注册表（<=0 时用默认值）。
func NewManager(maxSessions int) *Manager {
	if maxSessions <= 0 {
		maxSessions = DefaultMaxSessions
	}
	return &Manager{sessions: make(map[string]*Session), max: maxSessions}
}

// Add 登记一个会话；已达上限时返回 false（调用方应拒绝本次连接）。
func (m *Manager) Add(s *Session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sessions) >= m.max {
		return false
	}
	m.sessions[s.id] = s
	return true
}

// Remove 注销一个会话（会话结束时调用）。
func (m *Manager) Remove(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, id)
}

// Count 返回当前会话数。
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// Max 返回并发会话上限（与 NewManager 传入的值一致；API 层预检用
// 它，不再另写一份 DefaultMaxSessions，两处改一处漏就对不上）。
func (m *Manager) Max() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.max
}

// ErrSessionLimit 是并发会话数已达上限的哨兵错误。
var ErrSessionLimit = errors.New("终端会话数已达上限，请稍后再试")
