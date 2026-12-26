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
//     无 pong（默认 90 秒）判定连接已死并断开；绝对寿命上限默认 4 小时
//     （持续有输入输出也断，防长连接绕过登录态撤销）；并发会话数有上限
//     （全局默认 10、每用户默认 5），防资源耗尽。
//   - 会话带 username/JTI/deviceID 身份标记（Options 传入）：登出、
//     改密、设备禁用/删除时，API 层经 Manager.CloseBy* 按标记撤销
//     对应会话（exit 原因 revoked，走与主动关闭相同的关闭路径）；
//     Manager 同时维护撤销状态，撤销先于登记的在途会话在 Add 时
//     被拒（创建/撤销竞态，语义见 Manager 注释）。
package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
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
	// ExitRevoked 是服务端主动撤销：登出、改密、设备禁用/删除时
	// API 层按 username/JTI/deviceID 关闭对应会话。
	ExitRevoked = "revoked"
	// ExitMaxLifetime 是绝对寿命到期（默认 4 小时）：持续有输入
	// 输出也不续命，与空闲超时相互独立。
	ExitMaxLifetime = "max_lifetime"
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
	// DefaultMaxSessions 是单服务端并发终端会话上限（全局）。
	DefaultMaxSessions = 10
	// DefaultMaxSessionsPerUser 是单个登录用户并发终端会话上限
	// （与全局上限同时生效，任一达限即拒绝新会话）。
	DefaultMaxSessionsPerUser = 5
	// DefaultMaxLifetime 是终端会话绝对寿命上限：自会话创建起算，
	// 持续有输入输出也到期断开（防长连接无限绕过登录态撤销）。
	DefaultMaxLifetime = 4 * time.Hour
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
	// Username/JTI/DeviceID 是会话的身份标记（撤销与 per-user
	// 限流用）：Username 为登录用户名，JTI 为登录会话 ID（登出
	// 只关该 JTI 的终端），DeviceID 为目标设备。生产路径三者都须
	// 填；为空时该维度不参与撤销匹配、per-user 上限不生效
	// （仅测试/旧调用方如此，Manager.CloseBy* 对空入参不关任何会话）。
	Username string
	JTI      string
	DeviceID string
	// LoginIssuedAt 是登录凭证（JWT）的签发时刻，AuthorizedAt 是
	// 本次终端请求开始授权校验的时刻。两者是撤销竞态的判定锚点
	// （见 Manager 撤销状态）：改密撤销后，签发于改密前的旧凭证
	// 不许新建终端、改密后重新登录的新凭证可以；设备禁用/删除
	// 撤销后，禁用前已开始授权的在途请求不许新建、重新启用后
	// 新发起的请求可以。生产路径（api.handleDeviceTerminal）必须
	// 填；为零时若对应维度已有撤销记录，Add fail-closed 拒绝。
	LoginIssuedAt time.Time
	AuthorizedAt  time.Time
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
	// MaxLifetime 是绝对寿命上限（0 时用默认值 4 小时；负数表示
	// 禁用——生产调用方不得禁用，测试可传较小正值验证到期断开）。
	MaxLifetime time.Duration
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
	id string
	// username/jti/deviceID 是身份标记（见 Options 同名字段）：
	// 创建后不再变化，Manager 撤销匹配时直接读，无需加锁。
	username string
	jti      string
	deviceID string
	// loginIssuedAt/authorizedAt 是撤销判定锚点（见 Options 同名
	// 字段）：创建后不再变化，Manager.Add 直接读，无需加锁。
	loginIssuedAt time.Time
	authorizedAt  time.Time
	ws            *websocket.Conn
	client        *ssh.Client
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
	// maxLifetime 是绝对寿命上限（<=0 时禁用，见 Options.MaxLifetime）。
	maxLifetime time.Duration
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
	maxLifetime := opts.MaxLifetime
	if maxLifetime == 0 {
		maxLifetime = DefaultMaxLifetime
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
		username:         opts.Username,
		jti:              opts.JTI,
		deviceID:         opts.DeviceID,
		loginIssuedAt:    opts.LoginIssuedAt,
		authorizedAt:     opts.AuthorizedAt,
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
		maxLifetime:      maxLifetime,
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

// Username 返回会话所属登录用户名（撤销/per-user 限流标记）。
func (s *Session) Username() string { return s.username }

// JTI 返回会话所属登录会话 ID（登出撤销标记）。
func (s *Session) JTI() string { return s.jti }

// DeviceID 返回会话目标设备 ID（设备禁用/删除撤销标记）。
func (s *Session) DeviceID() string { return s.deviceID }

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
	// 登记后、Run 前已被撤销（登出/改密/禁用与建会话并发）：不再
	// 等 auth、不再拨号，直接按已定的结束原因返回。
	select {
	case <-s.done:
		s.mu.Lock()
		reason := s.reason
		s.mu.Unlock()
		return reason
	default:
	}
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
		// 拨号期间被撤销：WS 已关，刚拨通的 SSH 客户端立即关掉，
		// 不再起 shell（finish 返回先定的撤销原因）。
		select {
		case <-s.done:
			_ = client.Close()
			return s.finish(ExitRevoked)
		default:
		}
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

// watchdog 按 WatchdogInterval 检查一次：发 ping、绝对寿命、空闲
// 超时、pong 超时。绝对寿命自会话创建（started）起算，不看活动：
// 持续输出刷新的只是 lastActivity，到期照样断（max_lifetime）。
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
			if s.maxLifetime > 0 && now.Sub(s.started) > s.maxLifetime {
				s.finish(ExitMaxLifetime)
				return
			}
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
	if s.ws == nil {
		return errors.New("终端未配置 WebSocket 连接")
	}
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
	if s.ws != nil {
		_ = s.ws.Close()
	}
	if onClose != nil {
		onClose(reason, duration)
	}
	return final
}

// Close 从外部结束会话（测试与将来管理接口可用）。
func (s *Session) Close() { s.finish(ExitClosed) }

// Revoke 以 revoked 原因结束会话（登出/改密/设备禁用/删除时由
// Manager.CloseBy* 调用）：走与主动关闭相同的 finish 路径——发
// 一条 exit(revoked)、关 WS、调 OnClose 记审计；已结束时无操作。
// 会话还在等 auth/拨号时同样生效（finish 关 WS 使 waitAuth 读失败、
// Run 在拨号后复检 done，不再起 shell）。
func (s *Session) Revoke() { s.finish(ExitRevoked) }

// revocationRetention 是撤销状态的保留期：登录令牌 TTL 24 小时
// （auth.sessionTTL），撤销时刻之后旧凭证最长再活 24 小时，保留
// 期覆盖这段窗口即可；过期条目在 Add/CloseBy* 时顺带清理，
// 撤销状态不无限增长。设备维度同用此保留期（在途请求窗口远
// 小于此，统一保留期只是图简单，条目量有界）。
const revocationRetention = 24 * time.Hour

// maxRevocationEntries 是单个撤销 map 的条目硬上限（防异常撤销
// 洪泛把内存撑大）。未过期记录达上限时绝不提前淘汰有效标记
// （v0.4.4.2 P2-02 方案 A）：新撤销登记被拒绝并记日志，改以
// 溢出时刻为界 fail-closed 拒绝溢出前签发/授权的在途会话
// （见 Manager 的 overflow*At），溢出后新登录/新授权不受影响。
const maxRevocationEntries = 10000

// Manager 是会话注册表：记数并限流并发会话数（全局 + per-user），
// 并按 username/JTI/deviceID 撤销会话。
//
// 撤销状态（v0.4.4.1，P2-01 创建/撤销竞态）：只关已登记会话不够
// ——终端请求过认证后、登记前发生登出/改密/禁用，撤销时会话尚
// 未登记，之后登记的新会话会存活。Manager 因此维护撤销状态，
// Add 与 CloseBy* 在同一把锁内检查/登记，竞态下只有两种结局：
// 先登记后撤销（被 CloseBy* 关掉）或先撤销后登记（被 Add 拒）。
// 三个维度的语义不同：
//   - JTI（登出）：JTI 不复用，已撤销 JTI 永久（保留期内）不许
//     新建；重新登录是新 JTI，不受影响。
//   - username（改密）：只影响改密前签发的旧凭证。撤销记时间戳，
//     Add 时与会话的 LoginIssuedAt 比较：签发早于撤销时刻（秒
//     精度，与 auth 的 iat >= password_changed_at 契约一致）拒绝，
//     改密后重新登录的新凭证放行。未提供签发时刻时 fail-closed。
//   - deviceID（禁用/删除）：只影响禁用前已开始授权的在途请求。
//     撤销记时间戳，Add 时与会话的 AuthorizedAt 比较：授权开始
//     不晚于撤销时刻拒绝，设备重新启用后新发起的请求放行（其
//     handler 校验会重新确认设备已启用）。未提供授权时刻时
//     fail-closed。
//
// 容量（v0.4.4.2 P2-02）：每维度撤销记录上限
// maxRevocationEntries 条、保留 revocationRetention。未过期
// 记录达上限时不提前淘汰有效标记：新撤销登记被拒绝并记日志
// （已登记会话照常立即关闭），同时记下溢出时刻 overflow*At；
// Add 对溢出前签发凭证（JTI/username 维度）或溢出前开始授权
// （device 维度）的在途会话一律 fail-closed 拒绝——其中可能
// 混有那条没登记上的撤销对象；溢出后新登录/新授权的会话
// 不受影响。溢出标记随保留期过期清理。
type Manager struct {
	mu         sync.Mutex
	sessions   map[string]*Session
	max        int
	maxPerUser int
	// revokedJTIs: jti → 条目到期时刻（撤销时刻+保留期）。
	revokedJTIs map[string]time.Time
	// revokedUsers/revokedDevices: 键 → 最近一次撤销时刻。
	revokedUsers   map[string]time.Time
	revokedDevices map[string]time.Time
	// overflowJTIAt/overflowUserAt/overflowDeviceAt 是各维度
	// 最近一次因达上限被拒绝登记的撤销时刻（零值表示未溢出）。
	overflowJTIAt    time.Time
	overflowUserAt   time.Time
	overflowDeviceAt time.Time
	// now 是时钟（测试可注入假时钟验证过期清理）。
	now func() time.Time
}

// NewManager 建一个全局上限为 maxSessions 的注册表（<=0 时用
// 默认值）；per-user 上限用 DefaultMaxSessionsPerUser。
func NewManager(maxSessions int) *Manager {
	return NewManagerWithLimits(maxSessions, DefaultMaxSessionsPerUser)
}

// NewManagerWithLimits 建一个全局/per-user 双上限的注册表
// （任一 <=0 时用对应默认值）。
func NewManagerWithLimits(maxSessions, maxPerUser int) *Manager {
	if maxSessions <= 0 {
		maxSessions = DefaultMaxSessions
	}
	if maxPerUser <= 0 {
		maxPerUser = DefaultMaxSessionsPerUser
	}
	return &Manager{
		sessions:       make(map[string]*Session),
		max:            maxSessions,
		maxPerUser:     maxPerUser,
		revokedJTIs:    make(map[string]time.Time),
		revokedUsers:   make(map[string]time.Time),
		revokedDevices: make(map[string]time.Time),
		now:            time.Now,
	}
}

// Add 登记一个会话；已撤销（见 Manager 撤销状态）或全局/该
// 用户已达上限时返回 false（调用方应拒绝本次连接）。撤销检查、
// 限流判定与登记在同一把锁内原子完成：与 CloseBy* 并发时，要么
// 本会话先登记、随后被撤销关掉，要么撤销先登记状态、本会话被
// 拒，不存在撤销后存活的窗口。username 为空的会话只受全局上限
// 约束（见 Options）。需区分拒绝原因时用 AddWithError。
func (m *Manager) Add(s *Session) bool {
	return m.AddWithError(s) == nil
}

// AddWithError 同 Add，但返回拒绝原因：ErrSessionRevoked（凭证/
// 设备已被撤销）或 ErrSessionLimit（并发上限）。
func (m *Manager) AddWithError(s *Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneRevocationsLocked()
	if m.isRevokedLocked(s) {
		return ErrSessionRevoked
	}
	if len(m.sessions) >= m.max {
		return ErrSessionLimit
	}
	if s.username != "" && m.countByUsernameLocked(s.username) >= m.maxPerUser {
		return ErrSessionLimit
	}
	m.sessions[s.id] = s
	return nil
}

// issuedBeforeRevocation 判定凭证签发时刻是否早于撤销时刻
// （秒精度，与 auth「iat >= password_changed_at 有效」契约
// 一致：同一秒内重新登录的新凭证放行）。未提供签发时刻
// fail-closed。
func issuedBeforeRevocation(issuedAt, revokedAt time.Time) bool {
	return issuedAt.IsZero() || issuedAt.Before(revokedAt.Truncate(time.Second))
}

// issuedBeforeOverflow 是溢出场景的保守判定（v0.4.4.3 P2-01）：
// JWT iat 只有秒精度，凭证与溢出同秒时无法区分先后，一律视为
// 溢出前签发并 fail-closed 拒绝；只有签发秒严格晚于溢出秒的
// 新凭证才放行。只用于 overflow*At，普通撤销仍用
// issuedBeforeRevocation（改密同秒重新登录放行语义不变）。
// device 维度授权时刻是服务端全精度时间戳，已有
// !authorizedAt.After(overflowDeviceAt) 本就同刻安全优先，不改。
func issuedBeforeOverflow(issuedAt, overflowAt time.Time) bool {
	return issuedAt.IsZero() || !issuedAt.Truncate(time.Second).After(overflowAt.Truncate(time.Second))
}

// isRevokedLocked 按撤销状态判定会话是否已被撤销（调用方持锁，
// 且已先 pruneRevocationsLocked）。语义见 Manager 注释；溢出
// 标记（overflow*At）按同维度的时间比较 fail-closed。
func (m *Manager) isRevokedLocked(s *Session) bool {
	if s.jti != "" {
		if _, ok := m.revokedJTIs[s.jti]; ok {
			return true
		}
		// JTI 维度溢出：没登记上的登出 JTI 无从辨认，只能按
		// 凭证签发时刻界定——溢出前签发的凭证一律拒绝，溢出
		// 后新登录（新 JTI）放行。
		if !m.overflowJTIAt.IsZero() && issuedBeforeOverflow(s.loginIssuedAt, m.overflowJTIAt) {
			return true
		}
	}
	if s.username != "" {
		if revokedAt, ok := m.revokedUsers[s.username]; ok {
			if issuedBeforeRevocation(s.loginIssuedAt, revokedAt) {
				return true
			}
		}
		if !m.overflowUserAt.IsZero() && issuedBeforeOverflow(s.loginIssuedAt, m.overflowUserAt) {
			return true
		}
	}
	if s.deviceID != "" {
		if revokedAt, ok := m.revokedDevices[s.deviceID]; ok {
			// 授权开始不晚于禁用/删除时刻的在途请求拒绝；之后
			// 新发起的请求（重新启用后 handler 已复检）放行。
			// 未提供授权时刻 fail-closed。
			if s.authorizedAt.IsZero() || !s.authorizedAt.After(revokedAt) {
				return true
			}
		}
		if !m.overflowDeviceAt.IsZero() &&
			(s.authorizedAt.IsZero() || !s.authorizedAt.After(m.overflowDeviceAt)) {
			return true
		}
	}
	return false
}

// pruneRevocationsLocked 只清理过期撤销条目与过期溢出标记
// （调用方持锁）。未过期条目永不提前淘汰（P2-02）：容量上限
// 在登记时 enforce（registerRevocationLocked）。在 Add/CloseBy*
// 入口顺带执行，无后台协程：撤销状态只在有终端活动时增长，
// 也只在那时需要清理。
func (m *Manager) pruneRevocationsLocked() {
	now := m.now()
	for jti, expiresAt := range m.revokedJTIs {
		if !now.Before(expiresAt) {
			delete(m.revokedJTIs, jti)
		}
	}
	for user, revokedAt := range m.revokedUsers {
		if !now.Before(revokedAt.Add(revocationRetention)) {
			delete(m.revokedUsers, user)
		}
	}
	for dev, revokedAt := range m.revokedDevices {
		if !now.Before(revokedAt.Add(revocationRetention)) {
			delete(m.revokedDevices, dev)
		}
	}
	if !m.overflowJTIAt.IsZero() && !now.Before(m.overflowJTIAt.Add(revocationRetention)) {
		m.overflowJTIAt = time.Time{}
	}
	if !m.overflowUserAt.IsZero() && !now.Before(m.overflowUserAt.Add(revocationRetention)) {
		m.overflowUserAt = time.Time{}
	}
	if !m.overflowDeviceAt.IsZero() && !now.Before(m.overflowDeviceAt.Add(revocationRetention)) {
		m.overflowDeviceAt = time.Time{}
	}
}

// registerRevocationLocked 登记一条撤销记录（调用方持锁，且已
// 先 pruneRevocationsLocked，故 map 内全是未过期条目）。已存在
// 的键刷新时刻（不增长条目数，满容量也允许）；新键在未达上限
// 时入表；达上限时安全拒绝——不淘汰任何未过期记录，记下溢出
// 时刻供 Add fail-closed，并打服务端日志（不记键值：JTI 是
// 会话标识，维度与上限足够运维定位）。已登记会话的立即关闭
// 不受登记拒绝影响（closeMatching 照常收集关闭）。
func (m *Manager) registerRevocationLocked(dim string, mp map[string]time.Time, key string, value, now time.Time) {
	if _, exists := mp[key]; exists || len(mp) < maxRevocationEntries {
		mp[key] = value
		return
	}
	switch dim {
	case "jti":
		m.overflowJTIAt = now
	case "username":
		m.overflowUserAt = now
	case "device":
		m.overflowDeviceAt = now
	}
	log.Printf("[Terminal] 撤销记录已达上限 %d 条（维度 %s），新撤销登记被拒绝且不淘汰未过期记录；溢出前签发/授权的在途终端会话将 fail-closed 拒绝登记，溢出后新登录/新授权不受影响",
		maxRevocationEntries, dim)
}

func (m *Manager) countByUsernameLocked(username string) int {
	n := 0
	for _, s := range m.sessions {
		if s.username == username {
			n++
		}
	}
	return n
}

// CountByUsername 返回某用户当前登记的会话数（API 层预检用，
// 权威判定仍在 Add）。
func (m *Manager) CountByUsername(username string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.countByUsernameLocked(username)
}

// MaxPerUser 返回 per-user 并发上限（API 层预检用，与 Add 同源）。
func (m *Manager) MaxPerUser() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.maxPerUser
}

// closeMatching 在同一把锁内登记撤销状态（register）并收集所有
// 满足 match 且尚未结束的会话，解锁后逐个 Revoke，返回关闭个数
// （已结束但尚未注销的会话不重复计）。登记与收集同锁是竞态的
// 关键：此后 Add 的会话必被撤销状态拦下，此前已登记的必在
// targets 里。Revoke 在锁外做：finish 会发 exit（可能等写锁最长
// 写超时）并调 OnClose（记审计），持 Manager 锁做这些会堵住
// Add/Remove/Count。被关会话的注销仍由其 handler 的 Remove 完成。
func (m *Manager) closeMatching(register func(now time.Time), match func(*Session) bool) int {
	m.mu.Lock()
	m.pruneRevocationsLocked()
	register(m.now())
	var targets []*Session
	for _, s := range m.sessions {
		if !match(s) {
			continue
		}
		select {
		case <-s.done:
			// 已结束（可能正等 handler 注销），不重复关闭/计数。
		default:
			targets = append(targets, s)
		}
	}
	m.mu.Unlock()
	for _, s := range targets {
		s.Revoke()
	}
	return len(targets)
}

// CloseByUsername 关闭某用户的全部终端会话（改密时用：全部登录
// 会话失效，终端一并撤销），并登记撤销时刻：改密前签发的旧
// 凭证此后不许新建终端，改密后重新登录的新凭证可以（见
// Manager 撤销状态）。username 为空时不关任何会话、不登记。
func (m *Manager) CloseByUsername(username string) int {
	if username == "" {
		return 0
	}
	return m.closeMatching(
		func(now time.Time) { m.registerRevocationLocked("username", m.revokedUsers, username, now, now) },
		func(s *Session) bool { return s.username == username },
	)
}

// CloseByJTI 关闭某个登录会话（JTI）开的全部终端会话（登出时用：
// 只关本次登录开的终端，其他登录会话的终端不受影响），并登记
// 该 JTI 已撤销：此后同一 JTI 不许新建终端（保留期内）。
// jti 为空时不关任何会话、不登记。
func (m *Manager) CloseByJTI(jti string) int {
	if jti == "" {
		return 0
	}
	return m.closeMatching(
		func(now time.Time) {
			m.registerRevocationLocked("jti", m.revokedJTIs, jti, now.Add(revocationRetention), now)
		},
		func(s *Session) bool { return s.jti == jti },
	)
}

// CloseByDeviceID 关闭连向某设备的全部终端会话（设备禁用/删除时
// 用），并登记撤销时刻：禁用前已开始授权的在途请求此后不许
// 新建，重新启用后新发起的请求可以（见 Manager 撤销状态）。
// deviceID 为空时不关任何会话、不登记。
func (m *Manager) CloseByDeviceID(deviceID string) int {
	if deviceID == "" {
		return 0
	}
	return m.closeMatching(
		func(now time.Time) { m.registerRevocationLocked("device", m.revokedDevices, deviceID, now, now) },
		func(s *Session) bool { return s.deviceID == deviceID },
	)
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

// ErrSessionRevoked 是会话凭证/设备已被撤销（登出/改密/设备
// 禁用删除后在途请求登记时）的哨兵错误。
var ErrSessionRevoked = errors.New("登录状态或设备状态已变更，终端连接已被撤销，请重新登录后重试")
