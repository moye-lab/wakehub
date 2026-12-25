package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/wakehub/wakehub/internal/device"
	"github.com/wakehub/wakehub/internal/scanner"
	"github.com/wakehub/wakehub/internal/sleep"
	"github.com/wakehub/wakehub/internal/status"
	"github.com/wakehub/wakehub/internal/wol"
)

// WS 协议常量（契约 §3.5）。
const (
	// wsReadLimit 是双向消息上限；超限服务端以 1009 关闭连接。
	wsReadLimit = 1 << 20
	// defaultHeartbeatTimeout 是服务端判定僵死连接的阈值：45s 未收到
	// 应用层心跳即关闭连接、置 offline。
	defaultHeartbeatTimeout = 45 * time.Second
	// defaultPingInterval 是服务端 WS Ping 间隔。
	defaultPingInterval = 30 * time.Second
	// writeDeadline 是单次 WS 写的截止时间。
	writeDeadline = 5 * time.Second
)

type Message struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"` // heartbeat, wake, check, scan, sleep, result, registration_*, cancel
	Payload json.RawMessage `json:"payload"`
}

type WakePayload struct {
	MAC              string `json:"mac"`
	BroadcastAddress string `json:"broadcast_address"`
	Port             int    `json:"port"`
	Count            int    `json:"count"`
}

type CheckPayload struct {
	IP     string `json:"ip"`
	MAC    string `json:"mac"`
	Method string `json:"method"`
	Port   int    `json:"port"`
}

type ScanPayload struct {
	CIDR string `json:"cidr"`
}

type SleepPayload struct {
	AdapterType string       `json:"adapter_type"`
	Endpoint    string       `json:"endpoint"`
	Action      sleep.Action `json:"action"`
	// SSH 适配器字段（契约 §6.3，仅 adapter_type == "ssh" 时使用）：
	// SSHHost 为设备 IP（服务端取设备行，不接受客户端任意主机名）；
	// SSHKnownHostKey 为 TOFU 已信任指纹，为空表示首次连接学习；
	// SSHTargetOS 为目标系统 linux/windows（空视为 linux）。
	SSHHost         string `json:"ssh_host,omitempty"`
	SSHPort         int    `json:"ssh_port,omitempty"`
	SSHUser         string `json:"ssh_user,omitempty"`
	SSHPassword     string `json:"ssh_password,omitempty"`
	SSHKnownHostKey string `json:"ssh_known_host_key,omitempty"`
	SSHTargetOS     string `json:"ssh_target_os,omitempty"`
	// SSHUseSudo 为“使用 sudo 关机”（v0.2.12，Linux 专用）：Agent 以单次
	// 会话 sudo -S 执行关机命令，密码经 stdin 一次喂给 sudo，校验与断电
	// 在同一个 sudo 调用里完成，不依赖跨会话的时间戳；目标机无需预先写
	// 规则；Windows 目标忽略。
	SSHUseSudo bool `json:"ssh_use_sudo,omitempty"`
}

type ResultPayload struct {
	Success bool            `json:"success"`
	Error   string          `json:"error,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// RegistrationPendingPayload 是 pending 模式建立后服务端发给 Agent 的首条消息。
type RegistrationPendingPayload struct {
	AgentID string `json:"agent_id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// RegistrationApprovedPayload 在审批通过时推送；Agent 须持久化 token 后重连。
type RegistrationApprovedPayload struct {
	AgentID string `json:"agent_id"`
	Token   string `json:"token"`
}

// RegistrationRejectedPayload 在驳回时推送，随后服务端以 4403 关闭 WS。
type RegistrationRejectedPayload struct {
	AgentID string `json:"agent_id"`
	Message string `json:"message"`
}

// CancelPayload 取消在途任务（契约 §3.5）。
type CancelPayload struct {
	TaskID string `json:"task_id"`
}

type connectedSession struct {
	conn *websocket.Conn
	mu   sync.Mutex
	// approved 标记该会话是否已获批。pending 模式的会话只能收心跳与
	// 注册消息，Dispatch 拒绝向其下发任务。
	approved bool
	// lastHeartbeat 是最近一次收到该 Agent 任意消息的时间（Unix 纳秒），
	// 由监控协程用于僵死判定。
	lastHeartbeat atomic.Int64
	ctx           context.Context
	cancel        context.CancelFunc
}

func (s *connectedSession) writeJSON(v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeJSONLocked(v)
}

// writeJSONLocked 写一条 JSON 消息（调用方须持 s.mu）：Dispatch
// 的发送路径要在同一把写锁内先判定会话是否仍有效、再写出，
// 判定与写之间不让关闭/替换的写帧插进来。
func (s *connectedSession) writeJSONLocked(v any) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(writeDeadline))
	return s.conn.WriteJSON(v)
}

func (s *connectedSession) ping() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeDeadline))
}

// close 发一个 Close 控制帧后关闭连接。多次调用安全。
func (s *connectedSession) close(code int, reason string) {
	s.mu.Lock()
	_ = s.conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason),
		time.Now().Add(writeDeadline),
	)
	s.mu.Unlock()
	_ = s.conn.Close()
}

// TaskStatus 是 Hub 内一次下发任务的统一状态（v0.2.9 问题 5）：
// pending → dispatched → completed/failed；等待中被取消时按 ctx.Err()
// 区分 cancelled（调用方主动取消）与 timeout（截止时间到）。
// 状态机由 Dispatch 唯一推进。
type TaskStatus string

const (
	TaskStatusPending    TaskStatus = "pending"
	TaskStatusDispatched TaskStatus = "dispatched"
	TaskStatusCompleted  TaskStatus = "completed"
	TaskStatusFailed     TaskStatus = "failed"
	TaskStatusCancelled  TaskStatus = "cancelled"
	TaskStatusTimeout    TaskStatus = "timeout"
)

// TaskInfo 是 Hub 内一次下发任务的可观测状态快照。
type TaskInfo struct {
	ID         string
	AgentID    string
	Type       string
	Status     TaskStatus
	StartedAt  time.Time
	FinishedAt time.Time
	Error      string
}

// maxTrackedTasks 是 Hub 保留的任务状态记录上限（最近 100 条，
// 供排障观测；下发路径本身不依赖它）。
const maxTrackedTasks = 100

// pendingTask 是一次已登记、等待 Agent 回包的下发任务。
// sess 是实际承载任务的会话：该会话断开/被关闭/被替换时，
// failPendingForSession 立即以错误唤醒等待者，不等满超时。
// dispatched 为 false 表示消息尚未确认写出，此时会话关闭
// 不唤醒——Dispatch 的写失败重试路径会自行处理（见 Dispatch）。
type pendingTask struct {
	agentID    string
	sess       *connectedSession
	dispatched bool
	resCh      chan ResultPayload
	failCh     chan error
}

type Hub struct {
	store *Store
	// repo 供下发前网段 scope 校验取管理网络（AgentScopeCIDRs）；
	// NewHubWithStore 构造时为 nil，此时 scope 只含 Agent subnet。
	repo *device.Repository
	mu   sync.RWMutex
	// registerMu 串行化“RegisterConn 回查 DB + 会话入表”与
	// CloseSession 的摘表：吊销/禁用先改 DB 再 CloseSession，
	// 与注册竞态时要么回查读到新状态拒绝注册，要么会话已入表
	// 被 CloseSession 摘除关闭，不存在改完 DB、CloseSession 扑空、
	// 旧权限会话随后入表的窗口。
	registerMu sync.Mutex
	// sessions 是当前 live WS 会话，按 agent_id 索引。
	sessions map[string]*connectedSession
	pending  map[string]*pendingTask
	// tasks 是下发任务的统一状态记录（v0.2.9 问题 5），按 msgID 索引；
	// taskOrder 是插入顺序，用于超限时淘汰最旧记录。
	tasks     map[string]*TaskInfo
	taskOrder []string

	// HeartbeatTimeout 是判定僵死连接的阈值（默认 45s）；
	// PingInterval 是服务端 Ping 间隔（默认 30s）。
	// 零值时取默认值；测试可调小以加速验证。
	HeartbeatTimeout time.Duration
	PingInterval     time.Duration
}

func NewHub(repo *device.Repository) *Hub {
	h := NewHubWithStore(NewStore(repo.DB()))
	h.repo = repo
	return h
}

// NewHubWithStore 供测试与调用方直接注入 Store。
func NewHubWithStore(store *Store) *Hub {
	return &Hub{
		store:    store,
		sessions: make(map[string]*connectedSession),
		pending:  make(map[string]*pendingTask),
	}
}

// Store 暴露 Agent 数据层，供 API 层（Agent 管理路由、WS 握手）使用。
func (h *Hub) Store() *Store {
	return h.store
}

func (h *Hub) heartbeatTimeout() time.Duration {
	if h.HeartbeatTimeout > 0 {
		return h.HeartbeatTimeout
	}
	return defaultHeartbeatTimeout
}

func (h *Hub) pingInterval() time.Duration {
	if h.PingInterval > 0 {
		return h.PingInterval
	}
	return defaultPingInterval
}

// AgentAuthError 是 WS 握手失败（契约 §3.5）：HTTP 状态 + 中文文案 +
// 机器可读 code。调用方（router）据此写 JSON 信封，不得用纯文本 http.Error。
type AgentAuthError struct {
	Status  int
	Message string
	Code    string
}

func (e *AgentAuthError) Error() string {
	return e.Message
}

// AgentAuth 是握手认证成功的结果。
type AgentAuth struct {
	AgentID string
	// Approved 为 true 表示已获批，可执行任务；Pending 为 true 表示
	// 待审批模式（只许心跳，不下发任务）。
	Approved   bool
	Pending    bool
	Created    bool // 本次新建了 pending 行（自助注册）
	ReEnrolled bool // 回环已获批 Agent 持入网 token 重入网，轮换 token（非回环重入网已被拒绝，不再降级）
	// AutoApproved 为 true 表示本次由回环自动批准（v0.3.0 单容器）：
	// 回环 Agent 持有效入网令牌直接获批，无须管理员手动审批。
	AutoApproved bool
	// Token 是本次新签发的 per-agent token 明文（仅自动批准时设置，
	// 仅此一次）：WS 握手后服务端须经 registration_approved 下发，
	// Agent 持久化后重连。
	Token string
}

// AuthenticateAgent 做 WS 握手前的身份认证与注册分流（契约 §3.5）。
// 不做 HTTP Upgrade，不写审计（调用方按 Created/ReEnrolled 写 agent_register）。
//
//  1. per-agent token：验哈希（恒定时间）→ 未吊销 → 审批状态 approved
//     → token 绑定的 agent_id 与 X-Agent-ID 一致 → Approved。
//  2. 入网 token：验入网密钥（恒定时间）→ 新 ID 建 pending 行；
//     已存在且 pending 的 ID 保持 pending；已存在且 approved 的 ID
//     一律拒绝——入网 token 是共享凭证，持它冒用已获批 ID 不得吊销
//     其 per-agent token、不得把已获批 Agent 降回 pending（否则任何
//     拿到入网 token 的人都能远程瘫痪已获批 Agent，且本函数在 WS
//     Upgrade 之前执行，连完整握手都不需要）；已存在且 disabled
//     的 ID 拒绝。唯一例外是直连回环自动批准（同容器进程，见下），
//     那条路径轮换 token 但不降级。
//  3. `local` 是保留 ID，任何远程 Agent 不得以此注册（修复 B-N8）。
//
// 自报 subnet 在入口即按扫描白名单规则收敛（sanitizeSubnet）：
// 不合规的当作未上报，绝不存入 agents.subnet、绝不写白名单。
func (h *Hub) AuthenticateAgent(token, agentID, name, subnet, version, osName, arch, ip string, directLoopback bool, enrollToken string) (*AgentAuth, error) {
	if token == "" || agentID == "" {
		return nil, &AgentAuthError{Status: 400, Message: "缺少 Agent 身份凭证", Code: "invalid_token"}
	}
	if ReservedAgentID(agentID) {
		return nil, &AgentAuthError{Status: 403, Message: "Agent 身份与凭证不匹配", Code: "agent_id_mismatch"}
	}
	subnet = sanitizeSubnet(subnet)

	// 路径 1：per-agent token。
	if boundID, revoked, err := h.store.VerifyTokenHash(token); err == nil {
		if revoked {
			return nil, &AgentAuthError{Status: 403, Message: "Agent 凭证已被吊销", Code: "token_revoked"}
		}
		if boundID != agentID {
			return nil, &AgentAuthError{Status: 403, Message: "Agent 身份与凭证不匹配", Code: "agent_id_mismatch"}
		}
		a, err := h.store.GetAgent(agentID)
		if err != nil {
			// token 存在但 Agent 行已删（孤儿 token）：按凭证无效处理。
			return nil, &AgentAuthError{Status: 401, Message: "Agent 凭证无效", Code: "invalid_token"}
		}
		switch a.ApprovalStatus {
		case "disabled":
			return nil, &AgentAuthError{Status: 403, Message: "Agent 已被禁用", Code: "agent_disabled"}
		case "pending":
			return nil, &AgentAuthError{Status: 403, Message: "Agent 尚未获批", Code: "agent_not_approved"}
		case "approved":
			// 已获批：更新握手上报信息与 token 最近使用时间。
			_ = h.store.UpdateHandshake(agentID, name, subnet, version, osName, arch, ip)
			h.store.TouchTokenLastUsed(agentID)
			return &AgentAuth{AgentID: agentID, Approved: true}, nil
		default:
			return nil, &AgentAuthError{Status: 403, Message: "Agent 尚未获批", Code: "agent_not_approved"}
		}
	} else if err != nil && !errors.Is(err, ErrTokenNotFound) {
		return nil, err
	}

	// 路径 2：入网 token（自助注册 / 重入网）。
	// v0.3.0 单容器：回环 Agent（与 Server 同一容器）持有效入网令牌
	// 直接自动获批，无须管理员手动审批。自动批准只认“直连回环”
	// （directLoopback：TCP 对端是回环地址且请求未带 X-Forwarded-For，
	// 由调用方按原始请求算出）——直连回环本身即证明它是本机容器内
	// 进程，入网令牌又是服务端同容器生成的随机值，两者缺一不可。
	// 只看 ClientIP 不够：经可信代理转发时 XFF 首项可由客户端伪造
	// （Cloudflare 只追加不剥离，如发 XFF: 127.0.0.1）；而直连对端
	// 是本机 cloudflared 时 RemoteAddr 本身也是回环，也不能单认
	// RemoteAddr。两者缺一不可；经代理转发的请求一律不自动批准，
	// 走 pending。非回环仍走原流程（pending，须手动审批）。
	if enrollToken != "" && tokensEqual(token, enrollToken) {
		if directLoopback {
			return h.autoApproveLoopback(agentID, name, subnet, version, osName, arch, ip)
		}
		a, err := h.store.GetAgent(agentID)
		if err != nil {
			if errors.Is(err, ErrAgentNotFound) {
				if _, err := h.store.CreateAgentPending(agentID, name, subnet, version, osName, arch, ip); err != nil {
					return nil, err
				}
				return &AgentAuth{AgentID: agentID, Pending: true, Created: true}, nil
			}
			return nil, err
		}
		switch a.ApprovalStatus {
		case "disabled":
			return nil, &AgentAuthError{Status: 403, Message: "Agent 已被禁用", Code: "agent_disabled"}
		case "pending":
			_ = h.store.UpdateHandshake(agentID, name, subnet, version, osName, arch, ip)
			return &AgentAuth{AgentID: agentID, Pending: true}, nil
		case "approved":
			// 已获批 Agent 持入网 token 连接：拒绝，且零副作用——
			// 不吊销其 per-agent token、不降回 pending、不更新握手
			// 信息、不动现有会话。恢复路径只有两条：用原 per-agent
			// token 连接，或请管理员重新签发 token 后更新本机凭证。
			return nil, &AgentAuthError{Status: 403, Message: "Agent 已获批，请使用其专属 token 连接", Code: "agent_already_approved"}
		default:
			return nil, &AgentAuthError{Status: 403, Message: "Agent 尚未获批", Code: "agent_not_approved"}
		}
	}

	return nil, &AgentAuthError{Status: 401, Message: "Agent 凭证无效", Code: "invalid_token"}
}

// autoApproveLoopback 是回环 Agent 的自动批准（v0.3.0 单容器）：
// 入网令牌已在 AuthenticateAgent 里验过，此处只按 Agent 现状分流，
// 全部直接获批并签发 per-agent token（调用方经 registration_approved
// 下发，Agent 持久化后重连）：
//   - 不存在：新建已获批行 + 首个 token；
//   - 已是 approved：token 文件丢失的重入网，轮换 token、不降级；
//   - 仍是 pending：按正常审批签发 token；
//   - disabled：仍拒绝（禁用是禁用，回环也不放行）。
func (h *Hub) autoApproveLoopback(agentID, name, subnet, version, osName, arch, ip string) (*AgentAuth, error) {
	a, err := h.store.GetAgent(agentID)
	if err != nil {
		if errors.Is(err, ErrAgentNotFound) {
			if _, token, err := h.store.CreateAgentApprovedWithToken(agentID, name, subnet); err != nil {
				return nil, err
			} else {
				_ = h.store.UpdateHandshake(agentID, name, subnet, version, osName, arch, ip)
				return &AgentAuth{AgentID: agentID, Approved: true, Created: true, AutoApproved: true, Token: token}, nil
			}
		}
		return nil, err
	}
	switch a.ApprovalStatus {
	case "disabled":
		return nil, &AgentAuthError{Status: 403, Message: "Agent 已被禁用", Code: "agent_disabled"}
	case "pending":
		token, err := h.store.ApproveAgent(agentID)
		if err != nil {
			return nil, err
		}
		// 旧 pending 会话主动关闭：新 token 经本次连接下发，Agent
		// 持久化后以 per-agent token 重连，不留旧权限会话。
		h.CloseSession(agentID, 4403, "token issued")
		_ = h.store.UpdateHandshake(agentID, name, subnet, version, osName, arch, ip)
		return &AgentAuth{AgentID: agentID, Approved: true, AutoApproved: true, Token: token}, nil
	case "approved":
		token, err := h.store.IssueToken(agentID)
		if err != nil {
			return nil, err
		}
		// 重入网轮换 token 后主动关闭旧会话：旧 token 已失效，
		// 旧会话不得凭权限快照继续接任务（即使本次 WS Upgrade
		// 随后失败也一样）。
		h.CloseSession(agentID, 4403, "token reissued")
		_ = h.store.UpdateHandshake(agentID, name, subnet, version, osName, arch, ip)
		return &AgentAuth{AgentID: agentID, Approved: true, ReEnrolled: true, AutoApproved: true, Token: token}, nil
	default:
		return nil, &AgentAuthError{Status: 403, Message: "Agent 尚未获批", Code: "agent_not_approved"}
	}
}

// sessionStillAllowed 回查 DB 确认会话权限与当前状态一致（不信
// 握手时的快照）：认证与注册之间管理员可能已吊销/禁用/删除该
// Agent，旧权限会话不得入表。approved 会话须 Agent 当前仍
// approved 且 token 未吊销；pending 会话只收心跳与注册消息，
// Agent 仍 pending 或刚获批（等 token 推送后重连）都可留，
// disabled/已删除则拒绝。查不到/查询失败一律拒绝（fail-closed）。
func (h *Hub) sessionStillAllowed(agentID string, approved bool) bool {
	a, err := h.store.GetAgent(agentID)
	if err != nil {
		return false
	}
	if approved {
		if a.ApprovalStatus != "approved" {
			return false
		}
		revoked, err := h.store.TokenRevoked(agentID)
		return err == nil && !revoked
	}
	return a.ApprovalStatus == "pending" || a.ApprovalStatus == "approved"
}

// RegisterConn 接管一条已完成握手认证的 WS 连接，直到连接断开才返回。
// approved=false 为 pending 待审批模式：只处理心跳，不下发任务。
//
// 入表前回查 DB（sessionStillAllowed）：不满足直接以 4403 关闭
// 连接、不注册、不置 online。回查与入表在 registerMu 内原子完成，
// 与吊销/禁用后的 CloseSession 串行化（见 registerMu 注释）。
//
// 竞态修复（审计第 1 项）：
//   - 新连接替换旧连接时，先在锁内交换 map 引用，解锁后再关闭旧连接
//     （关闭旧连接不持有 hub 锁）；
//   - 旧连接的 defer 在删除前比对 sessions[agentID] == sess，只有匹配
//     才删并置 offline，绝不误删新连接。
func (h *Hub) RegisterConn(agentID string, conn *websocket.Conn, approved bool) {
	ctx, cancel := context.WithCancel(context.Background())
	sess := &connectedSession{conn: conn, approved: approved, ctx: ctx, cancel: cancel}
	sess.lastHeartbeat.Store(time.Now().UnixNano())

	h.registerMu.Lock()
	if !h.sessionStillAllowed(agentID, approved) {
		h.registerMu.Unlock()
		cancel()
		sess.close(4403, "agent not approved")
		return
	}
	h.mu.Lock()
	old, hadOld := h.sessions[agentID]
	h.sessions[agentID] = sess
	h.mu.Unlock()
	_ = h.store.SetAgentStatus(agentID, "online")
	h.registerMu.Unlock()
	if hadOld {
		old.close(websocket.CloseNormalClosure, "replaced by new connection")
		// 旧会话承载的在途任务回包已无路可达，立即唤醒等待者。
		h.failPendingForSession(old, errors.New("Agent 连接已被新连接替换，任务结果无法送达"))
	}
	if !approved {
		// pending 模式：建会话后立即发首条待审批消息。
		raw, _ := json.Marshal(RegistrationPendingPayload{
			AgentID: agentID, Status: "pending", Message: "等待管理员审批",
		})
		_ = sess.writeJSON(Message{ID: uuid.NewString(), Type: "registration_pending", Payload: raw})
	}

	defer func() {
		cancel()
		// 会话结束（断线/心跳超时/被关闭）：该会话承载的在途
		// 任务立即以错误唤醒，不等满 Dispatch 超时。
		h.failPendingForSession(sess, errors.New("Agent 连接已断开，任务结果无法送达"))
		// 摘表与置 offline 在 registerMu 内完成，与新会话的
		// 入表+置 online 串行化，避免旧连接的 offline 覆盖
		// 新会话的 online（CloseSession 已摘表时 current=false，
		// offline 由 CloseSession 置）。
		h.registerMu.Lock()
		h.mu.Lock()
		current := h.sessions[agentID] == sess
		if current {
			delete(h.sessions, agentID)
		}
		h.mu.Unlock()
		if current {
			_ = h.store.SetAgentStatus(agentID, "offline")
		}
		h.registerMu.Unlock()
		_ = conn.Close()
	}()

	conn.SetReadLimit(wsReadLimit)
	_ = conn.SetReadDeadline(time.Now().Add(h.heartbeatTimeout()))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(h.heartbeatTimeout()))
		return nil
	})

	// 监控协程：服务端 Ping + 心跳超时清理僵死连接。
	go h.monitorSession(agentID, sess)

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		// 任意消息都证明 Agent 存活：刷新读超时与心跳时间戳。
		_ = conn.SetReadDeadline(time.Now().Add(h.heartbeatTimeout()))
		sess.lastHeartbeat.Store(time.Now().UnixNano())
		switch msg.Type {
		case "heartbeat":
			_ = h.store.SetAgentHeartbeat(agentID)
			_ = sess.writeJSON(Message{ID: msg.ID, Type: "heartbeat_ack"})
		case "result":
			var res ResultPayload
			if err := json.Unmarshal(msg.Payload, &res); err != nil {
				// 回包无法解析是协议错误：不要静默丢弃（否则 Dispatch
				// 一直等到 ctx 超时），直接给等待者一个明确的失败结果。
				res = ResultPayload{Success: false, Error: "Agent 返回了无法解析的结果"}
			} else if !res.Success && res.Error == "" {
				// json.Unmarshal("null") 成功且得到零值；空错误会一路
				// 变成空 message，在此补一个明确文案。
				res.Error = "Agent 任务执行失败（未返回错误信息）"
			}
			h.mu.Lock()
			pt, ok := h.pending[msg.ID]
			h.mu.Unlock()
			if ok {
				select {
				case pt.resCh <- res:
				default:
				}
			}
		}
	}
}

// monitorSession 是单会话的监控协程：每 PingInterval 发一次 Ping，
// 定期检查心跳新鲜度；超 heartbeatTimeout 未收到消息即判定
// 僵死，关闭连接（读循环随之退出并清理会话）。
func (h *Hub) monitorSession(agentID string, sess *connectedSession) {
	pingTicker := time.NewTicker(h.pingInterval())
	defer pingTicker.Stop()
	// 检查间隔：默认 5s；超时阈值很小时（如测试）按阈值的一半检查，
	// 避免僵死判定被检查粒度拖慢。
	checkEvery := 5 * time.Second
	if ht := h.heartbeatTimeout(); ht < 10*time.Second {
		checkEvery = ht / 2
	}
	checkTicker := time.NewTicker(checkEvery)
	defer checkTicker.Stop()
	for {
		select {
		case <-sess.ctx.Done():
			return
		case <-pingTicker.C:
			if err := sess.ping(); err != nil {
				sess.close(websocket.CloseNormalClosure, "ping failed")
				return
			}
		case <-checkTicker.C:
			last := time.Unix(0, sess.lastHeartbeat.Load())
			if time.Since(last) > h.heartbeatTimeout() {
				sess.close(websocket.CloseNormalClosure, "heartbeat timeout")
				return
			}
		}
	}
}

func (h *Hub) session(agentID string) (*connectedSession, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	sess, ok := h.sessions[agentID]
	return sess, ok
}

// IsConnected 报告该 Agent 当前是否有 live WS 会话。
func (h *Hub) IsConnected(agentID string) bool {
	_, ok := h.session(agentID)
	return ok
}

// recordTask 登记一次下发任务的初始状态；超限时淘汰最旧记录。
func (h *Hub) recordTask(task *TaskInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tasks == nil {
		h.tasks = make(map[string]*TaskInfo)
	}
	h.tasks[task.ID] = task
	h.taskOrder = append(h.taskOrder, task.ID)
	for len(h.taskOrder) > maxTrackedTasks {
		oldest := h.taskOrder[0]
		h.taskOrder = h.taskOrder[1:]
		delete(h.tasks, oldest)
	}
}

// TaskStatus 返回一次下发任务的统一状态快照（不存在时 ok=false，
// 例如已被淘汰出最近 100 条记录）。
func (h *Hub) TaskStatus(id string) (TaskInfo, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	task, ok := h.tasks[id]
	if !ok {
		return TaskInfo{}, false
	}
	return *task, true
}

// SessionCount 返回当前 live 会话数（主要供测试与运维观测）。
func (h *Hub) SessionCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.sessions)
}

// CloseSession 立即关闭该 Agent 的 live 会话（吊销/禁用/驳回/删除/
// 重新签发时调用；调用方须先改 DB 状态再调本函数）。先在
// registerMu 内摘表并置 offline 再关连接：摘表后 Dispatch 立即
// 找不到该会话，不会再往正在关闭的连接下发任务；与并发的
// RegisterConn 串行化（见 registerMu 注释）。
// code 用 WS 私有码段：4403 禁止（契约 §3.5）。
func (h *Hub) CloseSession(agentID string, code int, reason string) {
	h.registerMu.Lock()
	h.mu.Lock()
	sess, ok := h.sessions[agentID]
	if ok {
		delete(h.sessions, agentID)
	}
	h.mu.Unlock()
	if ok {
		_ = h.store.SetAgentStatus(agentID, "offline")
	}
	h.registerMu.Unlock()
	if ok {
		sess.close(code, reason)
		// 吊销/禁用/删除后在途任务立即失败返回，不等满超时。
		h.failPendingForSession(sess, errors.New("Agent 会话已被关闭，任务结果无法送达"))
	}
}

// failPendingForSession 以错误唤醒指定会话承载的全部已下发
// pending 任务并摘除登记（Dispatch 的 defer 摘除随之成为空操作）。
// 尚未确认写出（dispatched=false）的任务不唤醒：其 Dispatch
// 尚在写/重试路径中，会自行发现会话变化。多次调用安全。
func (h *Hub) failPendingForSession(sess *connectedSession, err error) {
	h.mu.Lock()
	var wake []*pendingTask
	for id, pt := range h.pending {
		if pt.sess == sess && pt.dispatched {
			delete(h.pending, id)
			wake = append(wake, pt)
		}
	}
	h.mu.Unlock()
	for _, pt := range wake {
		select {
		case pt.failCh <- err:
		default:
		}
	}
}

// NotifyApproved 在审批通过时向在线的 pending Agent 推送新 token。
func (h *Hub) NotifyApproved(agentID, token string) error {
	sess, ok := h.session(agentID)
	if !ok {
		return ErrAgentNotFound
	}
	raw, _ := json.Marshal(RegistrationApprovedPayload{AgentID: agentID, Token: token})
	return sess.writeJSON(Message{ID: uuid.NewString(), Type: "registration_approved", Payload: raw})
}

// NotifyRejected 在驳回时向在线的 pending Agent 推送驳回消息。
// 调用方随后应以 4403 关闭该会话。
func (h *Hub) NotifyRejected(agentID string) error {
	sess, ok := h.session(agentID)
	if !ok {
		return ErrAgentNotFound
	}
	raw, _ := json.Marshal(RegistrationRejectedPayload{AgentID: agentID, Message: "注册已被驳回"})
	return sess.writeJSON(Message{ID: uuid.NewString(), Type: "registration_rejected", Payload: raw})
}

// ErrTaskOutcomeUnknown 表示任务可能已到达 Agent、但结果未知：
// 发送阶段写入错误（可能已部分写出）、写成功后确认阶段会话被
// 替换/断开、dispatch 超时/取消，或承载会话断开导致结果无法
// 送达。Agent 可能已经执行（也可能没有），调用方不得对非幂等
// 操作（如 sleep 关机）盲目自动重试——每次新 Dispatch 都是新
// 任务 ID，Agent 的同 ID 去重缓存挡不住重复执行。Agent 明确
// 回报失败（ResultPayload.Success=false）不属于此类，那是
// 已知失败；发送前 ctx 取消、会话已失效、Agent 不存在/未获批
// 也不属于此类，那是 Known Unsent（确定未写出任何字节），
// 可按原策略重试。
var ErrTaskOutcomeUnknown = errors.New("任务结果未知")

// sendOutcome 是 Dispatch 一次发送尝试的三分类结果（v0.4.4.2
// P1-01）：重试决策只认这个分类，不认错误文案。
type sendOutcome int

const (
	// sendKnownUnsent：确定未写出任何字节（发送前 ctx 取消或
	// 会话已失效）。Hub 内可改发新会话，调用方可按原策略重试。
	sendKnownUnsent sendOutcome = iota
	// sendOutcomeUnknown：可能已到达 Agent（写入错误可能已
	// 部分写出，或写成功后确认阶段会话被替换/断开）。绝不
	// 改发、绝不自动重试非幂等操作，错误必带
	// ErrTaskOutcomeUnknown。
	sendOutcomeUnknown
	// sendConfirmed：已写出且会话仍是当前会话，正常等回包。
	sendConfirmed
)

// Dispatch 向指定 Agent 下发任务。`local` 进程内直发已退役（契约 §3.6）：
// 全部任务必须经注册 Agent 执行，agent_id 为空或无 live 会话即报错。
// 未获批（pending）的会话不允许执行任何设备操作。
//
// 发送三分类（v0.4.4.2 P1-01，见 sendOutcome）：只有 Known
// Unsent（写出任何字节前发现 ctx 取消/会话已失效）才重新取
// 当前会话改发一次——改发前须复检新会话 approved，未获批的
// 新会话不发、直接返回错误。Outcome Unknown（写入错误、写
// 成功后确认阶段会话被替换/断开）绝不改发：旧 Agent 可能已
// 收到并执行，改发等于重复执行非幂等操作。
//
// v0.2.9 问题 5：carrier 记录实际成功发送的会话；后续 cancel 只发给
// 承载任务的会话（不再发往已被替换的旧会话）；任务状态由 TaskStatus
// 统一记录（pending → dispatched → completed/failed/cancelled/timeout）。
func (h *Hub) Dispatch(ctx context.Context, agentID, taskType string, payload any) (ResultPayload, error) {
	// 已取消的 ctx 不下发（v0.4.4）：入口先查，避免任务已发出
	// 而调用方早已放弃、Agent 白执行一次。
	if err := ctx.Err(); err != nil {
		return ResultPayload{}, err
	}
	if agentID == "" {
		return ResultPayload{}, errors.New("未指定 Agent")
	}
	sess, ok := h.session(agentID)
	if !ok {
		return ResultPayload{}, fmt.Errorf("目标节点 %s 当前离线", agentID)
	}
	if !sess.approved {
		return ResultPayload{}, errors.New("Agent 尚未获批")
	}
	// 下发前统一网段校验（v0.4.4）：wake 广播 / check 目标 /
	// sleep 目标须过 RFC1918 基线 + Agent 管理网段 scope，
	// 与关机路径同一标准。所有调用方（手动/批量/定时/周期
	// 检测）都经此处，不靠各入口自觉。
	if err := h.validateDispatchScope(agentID, taskType, payload); err != nil {
		return ResultPayload{}, err
	}
	if err := ctx.Err(); err != nil {
		return ResultPayload{}, err
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return ResultPayload{}, err
	}
	msgID := uuid.NewString()
	pt := &pendingTask{
		agentID: agentID,
		sess:    sess,
		resCh:   make(chan ResultPayload, 1),
		failCh:  make(chan error, 1),
	}

	h.mu.Lock()
	h.pending[msgID] = pt
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.pending, msgID)
		h.mu.Unlock()
	}()

	// 统一任务状态：状态机由 Dispatch 唯一推进。
	task := &TaskInfo{ID: msgID, AgentID: agentID, Type: taskType, Status: TaskStatusPending, StartedAt: time.Now()}
	h.recordTask(task)
	setStatus := func(status TaskStatus) {
		h.mu.Lock()
		task.Status = status
		h.mu.Unlock()
	}
	finish := func(status TaskStatus, errMsg string) {
		h.mu.Lock()
		task.Status = status
		task.FinishedAt = time.Now()
		task.Error = errMsg
		h.mu.Unlock()
	}

	msg := Message{ID: msgID, Type: taskType, Payload: raw}
	// carrier 是实际承载任务的会话：首次发送 Known Unsent 且
	// 会话已被替换时改发新会话，后续 cancel 也发往它。
	carrier := sess
	// trySend 向 target 发送一次并按三分类返回（见 sendOutcome）。
	//
	// 写前判定在 target 写锁内做：会话替换/关闭的 Close 帧也要
	// 抢这把锁，判定“仍是当前会话”与写出之间不会被替换插队
	// ——判定失效时确定未写出任何字节（Known Unsent，可改发）。
	// hub.mu 只用 TryRLock 非阻塞试探：持会话写锁等 hub 锁会
	// 堵住关闭帧/Ping/心跳 ack；试探失败（恰有注册/摘表在
	// 改 map）就跳过写前判定直接写，写后确认仍是权威判定，
	// 最坏按 Outcome Unknown 保守处理，绝不误判为未发送。
	//
	// 一旦开始写，任何失败都无法证明未到达（帧可能已部分
	// 写出）：写入错误与“写成功但确认阶段会话已被替换/断开”
	// 一律 Outcome Unknown。确认与 dispatched 登记同锁完成，
	// 与 failPendingForSession 之间无窗口。
	trySend := func(target *connectedSession) (sendOutcome, error) {
		if err := ctx.Err(); err != nil {
			return sendKnownUnsent, err
		}
		target.mu.Lock()
		if h.mu.TryRLock() {
			current := h.sessions[agentID] == target
			h.mu.RUnlock()
			if !current {
				target.mu.Unlock()
				return sendKnownUnsent, errors.New("Agent 连接已断开或被替换")
			}
		}
		// 等写锁期间 ctx 可能已取消：仍未写出任何字节，
		// Known Unsent，不写。
		if err := ctx.Err(); err != nil {
			target.mu.Unlock()
			return sendKnownUnsent, err
		}
		writeErr := target.writeJSONLocked(msg)
		target.mu.Unlock()
		if writeErr != nil {
			return sendOutcomeUnknown, fmt.Errorf(
				"%w：发送指令至 Agent 时连接出错，指令可能已部分写出、Agent 可能已执行: %v",
				ErrTaskOutcomeUnknown, writeErr)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.sessions[agentID] != target {
			return sendOutcomeUnknown, fmt.Errorf(
				"%w：指令已写入 Agent 后连接被替换或断开，Agent 可能已执行",
				ErrTaskOutcomeUnknown)
		}
		pt.sess = target
		pt.dispatched = true
		return sendConfirmed, nil
	}
	outcome, err := trySend(sess)
	if outcome == sendOutcomeUnknown {
		// 结果未知优先于 ctx 状态：哪怕 ctx 同时已取消/超时，
		// 也不能把可能已执行的任务报成普通取消让调用方重试。
		finish(TaskStatusFailed, err.Error())
		return ResultPayload{}, err
	}
	if err != nil {
		// Known Unsent：确定未写出，可改发新会话一次。
		if ctxErr := ctx.Err(); ctxErr != nil {
			finish(TaskStatusCancelled, ctxErr.Error())
			return ResultPayload{}, ctxErr
		}
		if sess2, ok2 := h.session(agentID); ok2 && sess2 != sess {
			// 改发前必须复检新会话的 approved：旧会话获批不代表
			// 替换它的新会话获批（例如 Agent 被降级/重注册后以
			// pending 会话重连），不得把任务发给未获批会话。
			if !sess2.approved {
				finish(TaskStatusFailed, "Agent 尚未获批")
				return ResultPayload{}, errors.New("Agent 尚未获批")
			}
			outcome2, err2 := trySend(sess2)
			if outcome2 == sendOutcomeUnknown {
				finish(TaskStatusFailed, err2.Error())
				return ResultPayload{}, err2
			}
			if err2 != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					finish(TaskStatusCancelled, ctxErr.Error())
					return ResultPayload{}, ctxErr
				}
				finish(TaskStatusFailed, err2.Error())
				return ResultPayload{}, fmt.Errorf("发送指令至 Agent 失败: %w", err2)
			}
			carrier = sess2
		} else {
			finish(TaskStatusFailed, err.Error())
			return ResultPayload{}, fmt.Errorf("发送指令至 Agent 失败: %w", err)
		}
	}
	setStatus(TaskStatusDispatched)

	select {
	case <-ctx.Done():
		// 服务端取消向 Agent 传播 cancel（契约 §3.5），只发给承载任务的会话。
		cancelRaw, _ := json.Marshal(CancelPayload{TaskID: msgID})
		_ = carrier.writeJSON(Message{ID: uuid.NewString(), Type: "cancel", Payload: cancelRaw})
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			finish(TaskStatusTimeout, ctx.Err().Error())
			// 任务已下发、Agent 可能已执行：结果未知，见
			// ErrTaskOutcomeUnknown，非幂等操作不得盲目重试。
			return ResultPayload{}, fmt.Errorf("%w：Agent 任务执行超时，Agent 可能已执行", ErrTaskOutcomeUnknown)
		}
		finish(TaskStatusCancelled, ctx.Err().Error())
		return ResultPayload{}, fmt.Errorf("%w：任务已取消，Agent 可能已执行", ErrTaskOutcomeUnknown)
	case err := <-pt.failCh:
		// 会话断开/吊销/被替换：立即失败，不等满超时（v0.4.4）。
		// failPendingForSession 只唤醒已下发任务，结果同样未知。
		finish(TaskStatusFailed, err.Error())
		return ResultPayload{}, fmt.Errorf("%w：%s，Agent 可能已执行", ErrTaskOutcomeUnknown, err.Error())
	case res := <-pt.resCh:
		if !res.Success {
			finish(TaskStatusFailed, res.Error)
			return res, errors.New(res.Error)
		}
		finish(TaskStatusCompleted, "")
		return res, nil
	}
}

// validateDispatchScope 是下发前统一网段校验（v0.4.4）：
// wake 校验广播地址、check 校验目标 IP、sleep 校验端点/SSH
// 目标，标准与关机路径一致（RFC1918 基线 + 管理网段 scope，
// 空 scope 只做基线，理由见 sleep.ValidateIPInScope）。
// scope 查询失败 fail-closed 拒绝下发。scan 不在此列（已有
// 扫描白名单校验）；未知类型不校验、由 Agent 回未知任务。
// check 目标 IP 为空时不拦截：Agent 回 unknown、不产生网络
// 探测，保持既有语义。
func (h *Hub) validateDispatchScope(agentID, taskType string, payload any) error {
	var check func(cidrs []*net.IPNet) error
	switch taskType {
	case "wake":
		p, ok := payload.(WakePayload)
		if !ok {
			return nil
		}
		check = func(cidrs []*net.IPNet) error {
			// 下发级校验：多管理网段时拒绝有限广播、要求定向
			// 广播（P2-02）；保存校验不拦存量设备，见 sleep 包。
			return sleep.ValidateBroadcastForDispatch(p.BroadcastAddress, cidrs)
		}
	case "check":
		p, ok := payload.(CheckPayload)
		if !ok || strings.TrimSpace(p.IP) == "" {
			return nil
		}
		check = func(cidrs []*net.IPNet) error {
			return sleep.ValidateIPInScope(p.IP, cidrs)
		}
	case "sleep":
		p, ok := payload.(SleepPayload)
		if !ok {
			return nil
		}
		check = func(cidrs []*net.IPNet) error {
			if p.AdapterType == "ssh" {
				return sleep.ValidateIPInScope(p.SSHHost, cidrs)
			}
			return sleep.ValidateEndpointInScope(p.Endpoint, cidrs)
		}
	default:
		return nil
	}
	cidrs, err := h.agentScopeCIDRs(agentID)
	if err != nil {
		return fmt.Errorf("Agent 管理网段查询失败，已拒绝下发: %w", err)
	}
	return check(cidrs)
}

// agentScopeCIDRs 取 Agent 管理网段：有 repo 时走完整
// AgentScopeCIDRs（管理网络 + subnet）；无 repo（测试注入
// Store）时只取 subnet。任一失败返回 error，调用方 fail-closed。
func (h *Hub) agentScopeCIDRs(agentID string) ([]*net.IPNet, error) {
	if h.repo != nil {
		return AgentScopeCIDRs(h.repo, h.store, agentID)
	}
	a, err := h.store.GetAgent(agentID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Subnet) == "" {
		return nil, nil
	}
	_, ipnet, err := net.ParseCIDR(strings.TrimSpace(a.Subnet))
	if err != nil {
		return nil, fmt.Errorf("Agent %s 的 subnet 非法: %w", agentID, err)
	}
	return []*net.IPNet{ipnet}, nil
}

// ExecuteRawTask 供远程独立 Agent 统一调用的底层网络任务执行器。
func ExecuteRawTask(ctx context.Context, taskType string, raw json.RawMessage) ResultPayload {
	switch taskType {
	case "wake":
		var p WakePayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return ResultPayload{Success: false, Error: err.Error()}
		}
		err := wol.Send(ctx, wol.SendOptions{
			MAC:              p.MAC,
			BroadcastAddress: p.BroadcastAddress,
			Port:             p.Port,
			Count:            p.Count,
		})
		if err != nil {
			return ResultPayload{Success: false, Error: err.Error()}
		}
		return ResultPayload{Success: true}

	case "check":
		var p CheckPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return ResultPayload{Success: false, Error: err.Error()}
		}
		st := status.Check(ctx, p.IP, p.MAC, p.Method, p.Port)
		data, _ := json.Marshal(st)
		return ResultPayload{Success: true, Data: data}

	case "scan":
		var p ScanPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return ResultPayload{Success: false, Error: err.Error()}
		}
		devs, err := scanner.ScanSubnet(ctx, p.CIDR)
		if err != nil {
			return ResultPayload{Success: false, Error: err.Error()}
		}
		data, _ := json.Marshal(devs)
		return ResultPayload{Success: true, Data: data}

	case "sleep":
		var p SleepPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return ResultPayload{Success: false, Error: err.Error()}
		}
		if p.AdapterType == "ssh" {
			// SSH 适配器（契约 §6.3）：Agent 直连目标执行关机命令。
			observed, err := sleep.ExecuteSSH(ctx, sleep.SSHOptions{
				Host:               p.SSHHost,
				Port:               p.SSHPort,
				User:               p.SSHUser,
				Password:           p.SSHPassword,
				KnownHostKeySHA256: p.SSHKnownHostKey,
				TargetOS:           p.SSHTargetOS,
				Action:             p.Action,
				UseSudo:            p.SSHUseSudo,
			})
			if err != nil {
				return ResultPayload{Success: false, Error: err.Error()}
			}
			// 观测到的主机密钥指纹回传给服务端做 TOFU 持久化
			// （首次学习；已信任时服务端忽略）。
			data, _ := json.Marshal(map[string]string{"host_key_sha256": observed})
			return ResultPayload{Success: true, Data: data}
		}
		if err := sleep.Execute(ctx, p.AdapterType, p.Endpoint, p.Action); err != nil {
			return ResultPayload{Success: false, Error: err.Error()}
		}
		return ResultPayload{Success: true}

	default:
		return ResultPayload{Success: false, Error: "未知的任务类型: " + taskType}
	}
}
