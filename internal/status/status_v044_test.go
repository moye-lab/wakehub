package status

import (
	"context"
	"strings"
	"testing"
)

// TestCheckRejectsPublicIP：Agent 侧基线拒绝公网目标检测（v0.4.4）。
func TestCheckRejectsPublicIP(t *testing.T) {
	for _, ip := range []string{"8.8.8.8", "100.64.1.1", "169.254.169.254"} {
		res := Check(context.Background(), ip, "", "tcp", 22)
		if res.State != StateUnknown || !strings.Contains(res.ErrorReason, "私有") {
			t.Fatalf("公网/特殊 IP %s 应 unknown 且说明基线拒绝，got %+v", ip, res)
		}
	}
}
