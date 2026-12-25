package scheduler

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wakehub/wakehub/internal/device"
)

// TestReloadExpiredRunOnceSkipped：已过期的单次任务 Reload 时
// 标记跳过并禁用，不排到明年（v0.4.4）。
func TestReloadExpiredRunOnceSkipped(t *testing.T) {
	eng, repo, _ := setupTestScheduler(t)
	now := time.Now().UTC()
	// 今年 1 月 1 日 00:01：除新年第一分钟外恒为过去。
	if now.Month() == time.January && now.Day() == 1 && now.Hour() == 0 && now.Minute() < 2 {
		t.Skip("新年第一分钟无法构造今年已过期的单次任务")
	}
	dev := createTestDevice(t, repo, "PC-once", "AA:BB:CC:DD:EE:41", "agent-once", "255.255.255.255", nil)
	item := &device.ScheduleItem{
		Name: "过期单次", CronExpr: "1 0 1 1 *", Timezone: "UTC",
		TargetType: "device", TargetID: dev.ID, Action: "wake",
		Enabled: true, RunOnce: true,
	}
	if err := repo.CreateSchedule(item); err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	if err := eng.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	got, err := repo.GetSchedule(item.ID)
	if err != nil {
		t.Fatalf("GetSchedule: %v", err)
	}
	if got.Enabled {
		t.Fatalf("过期单次任务应被禁用")
	}
	if n := len(eng.cron.Entries()); n != 0 {
		t.Fatalf("过期单次任务不应注册 Cron（排到明年），实际 %d 条", n)
	}
	runs, _, err := eng.ListRuns(item.ID, 1, 50)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].Status != "skipped" || !strings.Contains(runs[0].Output, "过期") {
		t.Fatalf("应记一条 skipped 过期记录，实际 %+v", runs)
	}
	// 再次 Reload 不重复记记录（已禁用）。
	if err := eng.Reload(); err != nil {
		t.Fatalf("Reload2: %v", err)
	}
	runs, _, _ = eng.ListRuns(item.ID, 1, 50)
	if len(runs) != 1 {
		t.Fatalf("重复 Reload 不应重复记过期记录，实际 %d 条", len(runs))
	}
}

// TestReloadFutureRunOnceKept：未过期的单次任务正常注册。
func TestReloadFutureRunOnceKept(t *testing.T) {
	eng, repo, _ := setupTestScheduler(t)
	now := time.Now().UTC()
	if now.Month() == time.December && now.Day() == 31 && now.Hour() == 23 && now.Minute() >= 59 {
		t.Skip("年末最后一分钟无法构造今年未过期的单次任务")
	}
	dev := createTestDevice(t, repo, "PC-once-future", "AA:BB:CC:DD:EE:42", "agent-once", "255.255.255.255", nil)
	item := &device.ScheduleItem{
		Name: "未来单次", CronExpr: "59 23 31 12 *", Timezone: "UTC",
		TargetType: "device", TargetID: dev.ID, Action: "wake",
		Enabled: true, RunOnce: true,
	}
	if err := repo.CreateSchedule(item); err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	if err := eng.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	got, err := repo.GetSchedule(item.ID)
	if err != nil {
		t.Fatalf("GetSchedule: %v", err)
	}
	if !got.Enabled {
		t.Fatalf("未过期单次任务不应被禁用")
	}
	if n := len(eng.cron.Entries()); n != 1 {
		t.Fatalf("未过期单次任务应注册 1 条 Cron，实际 %d", n)
	}
}

// TestExecuteScheduleWakeBroadcastOutOfScope：定时唤醒广播地址
// 公网/网段外记 skipped 不下发（v0.4.4）。测试 Agent 网段
// 192.168.1.0/24（setupLiveAgent）。
func TestExecuteScheduleWakeBroadcastOutOfScope(t *testing.T) {
	eng, repo, hub := setupTestScheduler(t)
	setupLiveAgent(t, hub, "agent-scope-wake")
	for i, broadcast := range []string{"8.8.8.8", "192.168.2.255"} {
		dev := createTestDevice(t, repo, fmt.Sprintf("PC-scope-%d", i),
			fmt.Sprintf("AA:BB:CC:DD:EE:5%d", i), "agent-scope-wake", broadcast, nil)
		item := createTestSchedule(t, eng, fmt.Sprintf("网段外唤醒-%d", i), "device", dev.ID, 0, false)
		eng.executeSchedule(*item, false)
		runs, _, err := eng.ListRuns(item.ID, 1, 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(runs) != 1 || runs[0].Status != "skipped" {
			t.Fatalf("广播 %s 应记 skipped，实际 %+v", broadcast, runs)
		}
		if len(runs[0].Devices) != 1 || !strings.Contains(runs[0].Devices[0].Reason, "管理网段") {
			t.Fatalf("广播 %s 跳过原因应说明管理网段，实际 %+v", broadcast, runs[0].Devices)
		}
	}
}
