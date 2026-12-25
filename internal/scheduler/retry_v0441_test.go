package scheduler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wakehub/wakehub/internal/device"
)

// TestExecuteScheduleSleepUnknownOutcomeNoRetry：sleep 结果未知时
// 不盲目自动重试非幂等电源操作（v0.4.4.1 重试语义核实）。
// 场景：受控端收到关机请求后迟迟不回（可能已执行），dispatch
// 超时——结果未知。retry_count=2 也不得再发：每次重试都是新
// 任务 ID，Agent 去重缓存挡不住，重复关机可能把期间被重新
// 唤醒的设备再关掉。已知失败（Agent 明确回失败）的重试语义
// 不变，见 TestExecuteScheduleSleepRetryLimit。
func TestExecuteScheduleSleepUnknownOutcomeNoRetry(t *testing.T) {
	eng, repo, hub := setupTestScheduler(t)
	eng.Configure(300*time.Millisecond, 1)
	setupLiveAgent(t, hub, "agent-live-unknown")

	var hits atomic.Int32
	release := make(chan struct{})
	sol := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// 挂住不回：模拟受控端已收到（甚至已执行）但结果送不回来。
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer sol.Close()
	defer close(release)

	dev := &device.Device{
		Name: "NAS-挂", MAC: "AA:BB:CC:DD:EE:56", IP: "192.168.1.4", AgentID: "agent-live-unknown",
		SleepType: "http_sol", SleepEndpoint: sol.URL + "/sol",
	}
	if err := repo.CreateDevice(dev); err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}
	item := createTestScheduleWithAction(t, eng, "午夜关机", "device", dev.ID, "sleep", 2, false)
	eng.executeSchedule(*item, false)

	// 给潜在的盲目重试留出发生窗口（backoff 500ms × 2 + 超时）。
	time.Sleep(1500 * time.Millisecond)
	if got := hits.Load(); got != 1 {
		t.Fatalf("结果未知时不应自动重试关机，受控端应只收到 1 次，实际 %d 次", got)
	}
	runs, _, err := eng.ListRuns(item.ID, 1, 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || len(runs[0].Devices) != 1 {
		t.Fatalf("应有 1 条 run 含 1 台设备，实际: %+v", runs)
	}
	row := runs[0].Devices[0]
	if row.Status != "failed" || !strings.Contains(row.Reason, "结果未知") {
		t.Fatalf("设备行应 failed 且原因说明结果未知，实际: %+v", row)
	}
}
