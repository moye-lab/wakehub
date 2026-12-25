package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// ---- v0.4.4.2 P1-01：Agent 发送与会话替换竞态 ----
//
// Dispatch 的发送结果必须三分类，Scheduler 据此决定非幂等操作
// （sleep 关机）能否重试：
//   - Known Unsent：发送前 ctx 取消 / 会话已失效（尚未写出任何
//     字节），可按原策略重试（Hub 内可改发新会话）；
//   - Outcome Unknown：writeJSON 已成功但确认阶段会话被替换/
//     断开，或写入中连接错误（可能已部分写出、无法证明未到达），
//     必须返回 ErrTaskOutcomeUnknown，Hub 内绝不改发新会话，
//     Scheduler 对非幂等操作绝不重派；
//   - Confirmed Dispatched：写出且会话仍是当前会话，正常等回包。
//
// 确定性手法（同 TestDispatchCancelGoesToRetriedSession）：锁住
// 旧会话的写互斥量冻结 Dispatch 的发送，测试在此期间翻转
// sessions map（模拟新会话接管/断开），再放锁让发送继续。
// 不用随机 sleep 猜时序。

// frozenDispatch 搭一个已获批在线 Agent（A1），锁住其会话写锁后
// 在协程里启动 Dispatch（任务冻结在发送入口），返回 A1、其会话与
// Dispatch 结果通道。调用方翻转 map / 取消 ctx 后须 unlock 写锁。
func frozenDispatch(t *testing.T, hub *Hub, srvURL, token, id string, ctx context.Context) (*testAgentConn, *connectedSession, chan error) {
	t.Helper()
	ta := connectTestAgent(t, srvURL, token, id, 0, false)
	waitFor(t, 15*time.Second, "A1 上线", func() bool { return hub.IsConnected(id) })
	sess, ok := hub.session(id)
	if !ok {
		t.Fatal("A1 会话不存在")
	}
	sess.mu.Lock()
	errCh := make(chan error, 1)
	go func() {
		_, err := hub.Dispatch(ctx, id, "sleep", SleepPayload{
			AdapterType: "http_sol", Endpoint: "http://192.168.1.4/sol", Action: "shutdown",
		})
		errCh <- err
	}()
	waitFor(t, 15*time.Second, "Dispatch 注册 pending", func() bool {
		hub.mu.RLock()
		defer hub.mu.RUnlock()
		return len(hub.pending) == 1
	})
	return ta, sess, errCh
}

func setupOutcomeHub(t *testing.T, id string) (*Hub, string, string) {
	t.Helper()
	hub := setupTestHub(t)
	// 拉长心跳/Ping，避免监控协程在冻结窗口内抢写锁或判僵死。
	hub.HeartbeatTimeout = 30 * time.Second
	hub.PingInterval = 30 * time.Second
	srv := newTestServer(t, hub)
	token := setupApprovedAgent(t, hub, id)
	return hub, wsURL(srv), token
}

// fakeSession 建一个不走 RegisterConn 的会话（真实 WS 连接、
// approved），供测试手动注入 sessions map 模拟新会话接管；
// 返回会话与对端客户端连接（可读它收到的消息）。
func fakeSession(t *testing.T) (*connectedSession, *websocket.Conn) {
	t.Helper()
	client, server := captureServerConn(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &connectedSession{conn: server, approved: true, ctx: ctx, cancel: cancel}, client
}

// drainTaskTypes 在窗口内收集对端收到的任务类消息类型。
// 读协程+通道实现：gorilla 连接读超时后不可再读（会 panic），
// 不能用 SetReadDeadline 轮询。
func drainTaskTypes(conn *websocket.Conn, window time.Duration) []string {
	ch := make(chan string, 16)
	go func() {
		for {
			var msg Message
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type == "sleep" || msg.Type == "wake" {
				ch <- msg.Type
			}
		}
	}()
	var types []string
	deadline := time.NewTimer(window)
	defer deadline.Stop()
	for {
		select {
		case typ := <-ch:
			types = append(types, typ)
		case <-deadline.C:
			return types
		}
	}
}

func recvDispatchErr(t *testing.T, errCh chan error) error {
	t.Helper()
	select {
	case err := <-errCh:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Dispatch 未在 10s 内返回")
		return nil
	}
}

// TestDispatchWrittenThenReplacedIsUnknown：writeJSON 成功写到旧
// Agent、确认阶段发现会话已被新会话替换——旧 Agent 可能已执行
// 关机，结果未知：必须返回 ErrTaskOutcomeUnknown，且绝不把同一
// 任务再发给新会话（旧实现按普通发送失败重试到新会话，重复执行）。
func TestDispatchWrittenThenReplacedIsUnknown(t *testing.T) {
	hub, url, token := setupOutcomeHub(t, "agent-out-replaced")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ta1, sess1, errCh := frozenDispatch(t, hub, url, token, "agent-out-replaced", ctx)
	defer ta1.Close()

	// 发送冻结期间新会话接管，但旧连接尚未关闭（写仍会成功）：
	// 这正是“消息已写入旧 Agent、确认前被替换”的危险窗口。
	sess2, client2 := fakeSession(t)
	// 先翻 map 再放锁的话，发送前复检会发现会话失效（Known
	// Unsent）；要复现“已写出才被替换”，须让写先发生、确认后
	// 才替换——用 sess2 注入前先放锁并等旧 Agent 收到任务，
	// 再立刻替换仍可能赶在确认前（确认只是一次加锁比对）。
	// 确定性做法：放锁前把 hub.mu 锁住，Dispatch 写完后卡在
	// 确认加锁处，测试翻转 map 后再放 hub.mu。
	hub.mu.Lock()
	sess1.mu.Unlock()
	// 等旧 Agent 真收到 sleep（writeJSON 已成功）。
	waitFor(t, 15*time.Second, "旧 Agent 收到 sleep", func() bool {
		select {
		case msg := <-ta1.received:
			return msg.Type == "sleep"
		default:
			return false
		}
	})
	hub.sessions["agent-out-replaced"] = sess2
	hub.mu.Unlock()

	err := recvDispatchErr(t, errCh)
	if !errors.Is(err, ErrTaskOutcomeUnknown) {
		t.Fatalf("写成功后会话被替换应返回 ErrTaskOutcomeUnknown，实际 %v", err)
	}
	if got := drainTaskTypes(client2, 500*time.Millisecond); len(got) != 0 {
		t.Fatalf("结果未知时不得把任务再发给新会话，新会话收到 %v", got)
	}
}

// TestDispatchWrittenThenDisconnectedIsUnknown：writeJSON 成功后
// 会话断开且无新会话——同样结果未知，不得返回普通发送失败
// （旧实现返回普通错误，Scheduler 会重试非幂等关机）。
func TestDispatchWrittenThenDisconnectedIsUnknown(t *testing.T) {
	hub, url, token := setupOutcomeHub(t, "agent-out-disconn")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ta1, sess1, errCh := frozenDispatch(t, hub, url, token, "agent-out-disconn", ctx)
	defer ta1.Close()

	hub.mu.Lock()
	sess1.mu.Unlock()
	waitFor(t, 15*time.Second, "旧 Agent 收到 sleep", func() bool {
		select {
		case msg := <-ta1.received:
			return msg.Type == "sleep"
		default:
			return false
		}
	})
	delete(hub.sessions, "agent-out-disconn")
	hub.mu.Unlock()

	err := recvDispatchErr(t, errCh)
	if !errors.Is(err, ErrTaskOutcomeUnknown) {
		t.Fatalf("写成功后断开应返回 ErrTaskOutcomeUnknown，实际 %v", err)
	}
}

// TestDispatchWriteErrorIsUnknown：写入中连接错误无法证明消息
// 未到达（可能已部分写出）：返回 ErrTaskOutcomeUnknown（旧实现
// 返回普通发送失败，Scheduler 会重试非幂等关机，可能重复执行）。
func TestDispatchWriteErrorIsUnknown(t *testing.T) {
	hub, url, token := setupOutcomeHub(t, "agent-out-writeerr")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ta1, sess1, errCh := frozenDispatch(t, hub, url, token, "agent-out-writeerr", ctx)
	defer ta1.Close()

	// 发送冻结期间连接断开：放锁后写必然失败，但失败前字节
	// 是否已部分写出无从证明。关连接会触发 RegisterConn 清理
	// 摘表（那时写前判定会判 Known Unsent，是另一条路径）；
	// 等清理完把会话重新注入 map，模拟“写时仍是当前会话、
	// 写入中连接出错”的窗口。
	_ = sess1.conn.Close()
	waitFor(t, 15*time.Second, "旧会话摘表", func() bool {
		return !hub.IsConnected("agent-out-writeerr")
	})
	hub.mu.Lock()
	hub.sessions["agent-out-writeerr"] = sess1
	hub.mu.Unlock()
	sess1.mu.Unlock()

	err := recvDispatchErr(t, errCh)
	if !errors.Is(err, ErrTaskOutcomeUnknown) {
		t.Fatalf("写入错误应返回 ErrTaskOutcomeUnknown，实际 %v", err)
	}
}

// TestDispatchSessionStaleBeforeWriteIsKnownUnsent：会话在写出
// 任何字节前已被替换（旧连接还开着）——Known Unsent：不得往
// 旧会话写，改发新会话一次并正常等回包（旧实现会先写旧会话、
// 确认失败再写新会话，同一任务发两遍）。
func TestDispatchSessionStaleBeforeWriteIsKnownUnsent(t *testing.T) {
	hub, url, token := setupOutcomeHub(t, "agent-out-stale")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ta1, sess1, errCh := frozenDispatch(t, hub, url, token, "agent-out-stale", ctx)
	defer ta1.Close()

	sess2, client2 := fakeSession(t)
	hub.mu.Lock()
	hub.sessions["agent-out-stale"] = sess2
	hub.mu.Unlock()
	sess1.mu.Unlock()

	// 新会话应收到 sleep；回包成功后 Dispatch 正常返回。
	_ = client2.SetReadDeadline(time.Now().Add(10 * time.Second))
	var msg Message
	if err := client2.ReadJSON(&msg); err != nil {
		t.Fatalf("新会话应收到改发的 sleep: %v", err)
	}
	if msg.Type != "sleep" {
		t.Fatalf("新会话收到的应是 sleep，实际 %q", msg.Type)
	}
	hub.mu.RLock()
	pt := hub.pending[msg.ID]
	hub.mu.RUnlock()
	if pt == nil {
		t.Fatalf("pending 中应有任务 %s", msg.ID)
	}
	pt.resCh <- ResultPayload{Success: true}
	if err := recvDispatchErr(t, errCh); err != nil {
		t.Fatalf("Known Unsent 改发新会话后应成功，实际 %v", err)
	}
	// 旧会话不得收到任何任务（写前已判定失效）。
	select {
	case m := <-ta1.received:
		if m.Type == "sleep" {
			t.Fatalf("会话写前已失效，不得往旧会话写任务")
		}
	case <-time.After(300 * time.Millisecond):
	}
}

// TestDispatchCtxCancelBeforeWriteIsKnownUnsent：ctx 在写出前
// 取消——Known Unsent：不写任何字节，返回 ctx 错误且不带
// ErrTaskOutcomeUnknown（Scheduler 可按原策略重试）。
func TestDispatchCtxCancelBeforeWriteIsKnownUnsent(t *testing.T) {
	hub, url, token := setupOutcomeHub(t, "agent-out-ctx")
	ctx, cancel := context.WithCancel(context.Background())
	ta1, sess1, errCh := frozenDispatch(t, hub, url, token, "agent-out-ctx", ctx)
	defer ta1.Close()

	cancel()
	sess1.mu.Unlock()

	err := recvDispatchErr(t, errCh)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("写前取消应返回 context.Canceled，实际 %v", err)
	}
	if errors.Is(err, ErrTaskOutcomeUnknown) {
		t.Fatalf("写前取消是 Known Unsent，不得标记结果未知: %v", err)
	}
	select {
	case m := <-ta1.received:
		if m.Type == "sleep" {
			t.Fatalf("ctx 写前已取消，不得写出任务")
		}
	case <-time.After(300 * time.Millisecond):
	}
}
