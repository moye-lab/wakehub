package sleep

import (
	"net"
	"strings"
	"testing"
)

// TestValidateBroadcastInScope：广播地址基线+scope（v0.4.4）。
func TestValidateBroadcastInScope(t *testing.T) {
	scope := []*net.IPNet{mustCIDR(t, "192.168.1.0/24")}
	cases := []struct {
		name   string
		addr   string
		cidrs  []*net.IPNet
		wantOK bool
		want   string
	}{
		{"空串默认有限广播", "", scope, true, ""},
		{"有限广播", "255.255.255.255", scope, true, ""},
		{"网段内定向广播", "192.168.1.255", scope, true, ""},
		{"回环", "127.0.0.1", scope, true, ""},
		{"公网广播拒绝", "8.8.8.8", scope, false, "私有"},
		{"公网广播无网段也拒绝", "8.8.8.8", nil, false, "私有"},
		{"网段外私有广播拒绝", "192.168.2.255", scope, false, "管理网段"},
		{"无网段声明私有放行", "10.0.0.255", nil, true, ""},
		{"CGNAT 拒绝", "100.64.0.255", nil, false, "私有"},
		{"链路本地拒绝", "169.254.1.255", nil, false, "私有"},
		{"非法地址", "999.1.1.1", scope, false, "合法 IPv4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateBroadcastInScope(tc.addr, tc.cidrs)
			if tc.wantOK && err != nil {
				t.Fatalf("应通过，got %v", err)
			}
			if !tc.wantOK {
				if err == nil {
					t.Fatalf("应被拒")
				}
				if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("错误应含 %q，got %v", tc.want, err)
				}
			}
		})
	}
}

// TestValidateIPInScopeBaseline：空 scope 时基线仍生效（v0.4.4），
// 公网/CGNAT 拒绝，私有/回环放行。
func TestValidateIPInScopeBaseline(t *testing.T) {
	for _, ip := range []string{"8.8.8.8", "100.64.1.1", "169.254.169.254", "203.0.113.5"} {
		if err := ValidateIPInScope(ip, nil); err == nil {
			t.Fatalf("公网/特殊地址 %s 无网段时也应被基线拒绝", ip)
		}
	}
	for _, ip := range []string{"10.0.0.2", "172.16.0.5", "192.168.1.29", "127.0.0.1"} {
		if err := ValidateIPInScope(ip, nil); err != nil {
			t.Fatalf("私有/回环 %s 应放行，got %v", ip, err)
		}
	}
}
