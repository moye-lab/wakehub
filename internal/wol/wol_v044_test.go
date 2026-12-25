package wol

import (
	"context"
	"testing"
)

// TestSendRejectsPublicBroadcast：Agent 侧基线拒绝公网广播（v0.4.4）。
func TestSendRejectsPublicBroadcast(t *testing.T) {
	for _, addr := range []string{"8.8.8.8", "100.64.0.1", "169.254.1.1"} {
		err := Send(context.Background(), SendOptions{
			MAC: "01:02:03:04:05:06", BroadcastAddress: addr, Port: 9, Count: 1,
		})
		if err == nil {
			t.Fatalf("公网/特殊广播地址 %s 应被拒绝", addr)
		}
	}
	if err := ValidateBroadcastAddress("255.255.255.255"); err != nil {
		t.Fatalf("有限广播应放行：%v", err)
	}
	if err := ValidateBroadcastAddress("192.168.1.255"); err != nil {
		t.Fatalf("私有广播应放行：%v", err)
	}
}
