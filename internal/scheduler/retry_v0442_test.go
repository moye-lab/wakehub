package scheduler

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// ---- v0.4.4.2 P1-01：结果未知时 sleep 不重派、WOL 保留重试 ----
//
// Dispatch 发送阶段的结果未知（写入错误、写后会话被替换等）与
// 超时/断开同走 agent.ErrTaskOutcomeUnknown。Scheduler 策略：
// sleep（非幂等关机）见 unknown 立即停，见
// TestExecuteScheduleSleepUnknownOutcomeNoRetry；WOL 魔术包
// 重发幂等，见 unknown 照常按 retry_count 重试（本测试）。

// TestExecuteScheduleWakeUnknownOutcomeRetries：Agent 收到 wake
// 后不回包，dispatch 超时为结果未知；retry_count=2 时应共发
// 3 次（首次+2 次重试），不因结果未知提前停。
func TestExecuteScheduleWakeUnknownOutcomeRetries(t *testing.T) {
	eng, repo, hub := setupTestScheduler(t)
	eng.Configure(300*time.Millisecond, 1)

	// 原始 WS Agent：只计数收到的 wake，永不回包（结果未知）。
	if _, err := hub.Store().CreateAgentApproved("agent-wake-unknown", "agent-wake-unknown", "192.168.1.0/24"); err != nil {
		t.Fatalf("CreateAgentApproved: %v", err)
	}
	token, err := hub.Store().IssueToken("agent-wake-unknown")
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	srv := newTestWSServer(t, hub)
	h := http.Header{}
	h.Set("X-Agent-Token", token)
	h.Set("X-Agent-ID", "agent-wake-unknown")
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", h)
	if err != nil {
		t.Fatalf("dial agent: %v", err)
	}
	defer conn.Close()
	var wakes atomic.Int32
	go func() {
		for {
			var msg struct {
				Type string `json:"type"`
			}
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type == "wake" {
				wakes.Add(1)
			}
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !hub.IsConnected("agent-wake-unknown") {
		if time.Now().After(deadline) {
			t.Fatal("agent 未上线")
		}
		time.Sleep(20 * time.Millisecond)
	}

	dev := createTestDevice(t, repo, "PC", "AA:BB:CC:DD:EE:57", "agent-wake-unknown", "192.168.1.255", boolPtr(true))
	item := createTestSchedule(t, eng, "晨间唤醒", "device", dev.ID, 2, false)
	eng.executeSchedule(*item, false)

	if got := wakes.Load(); got != 3 {
		t.Fatalf("WOL 结果未知应按 retry_count=2 重试共 3 次，实际收到 %d 次", got)
	}
	runs, _, err := eng.ListRuns(item.ID, 1, 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || len(runs[0].Devices) != 1 || runs[0].Devices[0].Status != "failed" {
		t.Fatalf("应有 1 条 failed run，实际: %+v", runs)
	}
}
