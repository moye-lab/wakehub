package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestDispatchCancelledContextDoesNotSend：已取消 ctx 不下发（v0.4.4）。
func TestDispatchCancelledContextDoesNotSend(t *testing.T) {
	hub := setupTestHub(t)
	srv := newTestServer(t, hub)
	token := setupApprovedAgent(t, hub, "agent-ctx-cancel")
	ta := connectTestAgent(t, wsURL(srv), token, "agent-ctx-cancel", 500*time.Millisecond, true)
	defer ta.Close()
	waitFor(t, 15*time.Second, "Agent 上线", func() bool { return hub.IsConnected("agent-ctx-cancel") })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := hub.Dispatch(ctx, "agent-ctx-cancel", "wake",
		WakePayload{MAC: "AA:BB:CC:DD:EE:FF", BroadcastAddress: "255.255.255.255", Port: 9, Count: 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 ctx 应返回 context.Canceled，实际 %v", err)
	}
	// Agent 不应收到 wake 任务（心跳 ack 不算）。
	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case msg := <-ta.received:
			if msg.Type == "wake" {
				t.Fatalf("已取消 ctx 不应下发任务，Agent 却收到 wake")
			}
		case <-deadline:
			return
		}
	}
}

// TestDispatchDisconnectWakesPending：断线/关会话立即唤醒 pending，
// 不等满 Dispatch 超时（v0.4.4）。
func TestDispatchDisconnectWakesPending(t *testing.T) {
	for _, mode := range []string{"disconnect", "close_session"} {
		t.Run(mode, func(t *testing.T) {
			hub := setupTestHub(t)
			srv := newTestServer(t, hub)
			id := "agent-wake-" + mode
			token := setupApprovedAgent(t, hub, id)
			// autoReply=false：任务下发后永不回包，只能靠唤醒返回。
			ta := connectTestAgent(t, wsURL(srv), token, id, 500*time.Millisecond, false)
			waitFor(t, 15*time.Second, "Agent 上线", func() bool { return hub.IsConnected(id) })

			errCh := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				_, err := hub.Dispatch(ctx, id, "wake",
					WakePayload{MAC: "AA:BB:CC:DD:EE:FF", BroadcastAddress: "255.255.255.255", Port: 9, Count: 1})
				errCh <- err
			}()
			waitFor(t, 15*time.Second, "任务登记 pending", func() bool {
				hub.mu.RLock()
				defer hub.mu.RUnlock()
				return len(hub.pending) == 1
			})
			// 给写出留一点时间，确保任务已 dispatched 再断开。
			time.Sleep(200 * time.Millisecond)
			if mode == "disconnect" {
				ta.Close()
			} else {
				hub.CloseSession(id, 4403, "revoked")
				defer ta.Close()
			}
			select {
			case err := <-errCh:
				if err == nil {
					t.Fatalf("断线后 Dispatch 应返回错误")
				}
				if !strings.Contains(err.Error(), "断开") && !strings.Contains(err.Error(), "关闭") {
					t.Fatalf("错误应说明连接断开/会话关闭，实际 %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("断线后 5s 内 Dispatch 未被唤醒（等满超时）")
			}
		})
	}
}

// TestDispatchScopeValidation：下发前统一网段校验（v0.4.4）——
// 公网广播/网段外目标拒绝，网段内与有限广播正常。
// 测试 Agent subnet 为 192.168.1.0/24（setupApprovedAgent）。
func TestDispatchScopeValidation(t *testing.T) {
	hub := setupTestHub(t)
	srv := newTestServer(t, hub)
	token := setupApprovedAgent(t, hub, "agent-scope")
	ta := connectTestAgent(t, wsURL(srv), token, "agent-scope", 500*time.Millisecond, true)
	defer ta.Close()
	waitFor(t, 15*time.Second, "Agent 上线", func() bool { return hub.IsConnected("agent-scope") })

	ctx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 5*time.Second)
	}
	wake := func(broadcast string) error {
		c, cancel := ctx()
		defer cancel()
		_, err := hub.Dispatch(c, "agent-scope", "wake",
			WakePayload{MAC: "AA:BB:CC:DD:EE:FF", BroadcastAddress: broadcast, Port: 9, Count: 1})
		return err
	}
	check := func(ip string) error {
		c, cancel := ctx()
		defer cancel()
		_, err := hub.Dispatch(c, "agent-scope", "check", CheckPayload{IP: ip, Method: "ping"})
		return err
	}

	if err := wake("8.8.8.8"); err == nil || !strings.Contains(err.Error(), "私有") {
		t.Fatalf("公网广播应被基线拒绝，实际 %v", err)
	}
	if err := wake("192.168.2.255"); err == nil || !strings.Contains(err.Error(), "管理网段") {
		t.Fatalf("网段外广播应被拒绝，实际 %v", err)
	}
	if err := wake("192.168.1.255"); err != nil {
		t.Fatalf("网段内广播应正常下发，实际 %v", err)
	}
	if err := wake("255.255.255.255"); err != nil {
		t.Fatalf("有限广播应正常下发，实际 %v", err)
	}
	if err := check("8.8.8.8"); err == nil || !strings.Contains(err.Error(), "私有") {
		t.Fatalf("公网 check 目标应被基线拒绝，实际 %v", err)
	}
	if err := check("10.0.0.5"); err == nil || !strings.Contains(err.Error(), "管理网段") {
		t.Fatalf("网段外 check 目标应被拒绝，实际 %v", err)
	}
	if err := check("192.168.1.29"); err != nil {
		t.Fatalf("网段内 check 应正常下发，实际 %v", err)
	}
	if err := check("127.0.0.1"); err != nil {
		t.Fatalf("回环 check（Agent 本机）应放行，实际 %v", err)
	}
}
