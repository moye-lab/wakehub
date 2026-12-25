package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wakehub/wakehub/internal/config"
)

// TestCancelImmediatelyAfterHandleTask：cancel 紧跟任务到达不丢
// （v0.4.4 inflight 先登记再执行）——不等登记完成就 cancel，
// 任务仍须被取消而不是跑满。
func TestCancelImmediatelyAfterHandleTask(t *testing.T) {
	c := NewClient(config.AgentConfig{})
	srv := slowSleepServer(t, 30*time.Second)
	sendChan := make(chan Message, 16)

	msg := Message{ID: "task-cancel-immediate", Type: "sleep", Payload: sleepTaskPayload(srv.URL)}
	c.handleTask(context.Background(), msg, sendChan)
	// 不做任何等待：登记已在 handleTask 内同步完成。
	c.cancelTask("task-cancel-immediate")
	select {
	case res := <-sendChan:
		var p ResultPayload
		if err := json.Unmarshal(res.Payload, &p); err != nil {
			t.Fatalf("解析结果失败：%v", err)
		}
		if p.Success || !strings.Contains(strings.ToLower(p.Error), "cancel") {
			t.Fatalf("立即 cancel 应取消任务，实际 %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("cancel 后 5s 内未收到结果（cancel 丢失）")
	}
}

// TestHandleTaskConcurrentSameIDSingleExecution：同 task_id 在途
// 并发下发只执行一次，两个等待者拿到同一结果（v0.4.4）。
func TestHandleTaskConcurrentSameIDSingleExecution(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-time.After(500 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(config.AgentConfig{})
	sendChan := make(chan Message, 16)
	msg := Message{ID: "task-same-id", Type: "sleep", Payload: sleepTaskPayload(srv.URL)}
	c.handleTask(context.Background(), msg, sendChan)
	c.handleTask(context.Background(), msg, sendChan)

	for i := 0; i < 2; i++ {
		select {
		case res := <-sendChan:
			var p ResultPayload
			if err := json.Unmarshal(res.Payload, &p); err != nil || !p.Success {
				t.Fatalf("第 %d 个结果应成功：%+v err=%v", i+1, p, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("第 %d 个结果超时", i+1)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("同 id 在途并发应只执行一次，实际执行 %d 次", got)
	}
}
