package scheduler

import (
	"testing"
	"time"

	"github.com/wakehub/wakehub/internal/device"
)

// WH-005：不存在的日历日期拒绝；闰年 2 月 29 日合法。
func TestValidateScheduleInvalidOnceDate(t *testing.T) {
	_, repo, _ := setupTestScheduler(t)
	dev := createTestDevice(t, repo, "PC-01", "AA:BB:CC:DD:EE:01", "agent-1", "255.255.255.255", nil)
	base := func(cron string) *device.ScheduleItem {
		return &device.ScheduleItem{Name: "单次", CronExpr: cron, Timezone: "Asia/Shanghai",
			TargetType: "device", TargetID: dev.ID, Action: "wake", RetryCount: 1}
	}
	for _, cron := range []string{"0 8 30 2 *", "0 8 31 4 *", "0 8 31 6 *"} {
		errs := ValidateSchedule(repo, base(cron))
		if got := fieldCodes(errs); got["cron_expr"] != "invalid_once_date" {
			t.Fatalf("%s 应报 invalid_once_date，got %+v", cron, errs)
		}
	}
	// 2 月 29 日：当年闰年则合法（可能因已过去报 past，但不得报
	// invalid）；非闰年必须报 invalid。
	errs := ValidateSchedule(repo, base("0 8 29 2 *"))
	leap := time.Date(time.Now().Year(), 2, 29, 0, 0, 0, 0, time.UTC).Day() == 29
	if leap && fieldCodes(errs)["cron_expr"] == "invalid_once_date" {
		t.Fatalf("闰年 2 月 29 日不应报 invalid，got %+v", errs)
	}
	if !leap && fieldCodes(errs)["cron_expr"] != "invalid_once_date" {
		t.Fatalf("非闰年 2 月 29 日应报 invalid，got %+v", errs)
	}
	// onceScheduleTime 同步拒绝不存在日期。
	if _, ok := onceScheduleTime(device.ScheduleItem{CronExpr: "0 8 30 2 *", Timezone: "UTC"}, time.Now()); ok {
		t.Fatal("onceScheduleTime 应拒绝 2 月 30 日")
	}
}
