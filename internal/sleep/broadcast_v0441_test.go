package sleep

import (
	"net"
	"strings"
	"testing"
)

// TestValidateBroadcastLimitedMultiSegment：有限广播下发 scope（v0.4.4.1
// P2-02）。有限广播 255.255.255.255 只从 Agent 的某个接口发出、
// 不带网段信息：Agent 管理多个网段时无法确认它落在哪个授权网段、
// 甚至可能从未授权网段发出，故拒绝并提示改用定向广播；单网段与
// 空 scope 保持默认 WOL 兼容。
func TestValidateBroadcastLimitedMultiSegment(t *testing.T) {
	single := []*net.IPNet{mustCIDR(t, "192.168.1.0/24")}
	multi := []*net.IPNet{mustCIDR(t, "192.168.1.0/24"), mustCIDR(t, "10.0.0.0/24")}
	cases := []struct {
		name   string
		addr   string
		cidrs  []*net.IPNet
		wantOK bool
		want   string
	}{
		{"空scope有限广播兼容", "255.255.255.255", nil, true, ""},
		{"空scope空串兼容", "", nil, true, ""},
		{"单网段有限广播默认WOL", "255.255.255.255", single, true, ""},
		{"单网段空串默认WOL", "", single, true, ""},
		{"多网段有限广播拒绝", "255.255.255.255", multi, false, "定向广播"},
		{"多网段空串拒绝", "", multi, false, "定向广播"},
		{"多网段定向广播网段一", "192.168.1.255", multi, true, ""},
		{"多网段定向广播网段二", "10.0.0.255", multi, true, ""},
		{"多网段未授权网段定向拒绝", "172.16.0.255", multi, false, "管理网段"},
		{"多网段公网广播拒绝", "8.8.8.8", multi, false, "私有"},
		// 管理网络与 Agent subnet 重复声明同一网段（AgentScopeCIDRs
		// 取并集不去重）仍是单网段，不得误拒默认 WOL。
		{"重复声明同一网段有限广播", "255.255.255.255",
			[]*net.IPNet{mustCIDR(t, "192.168.1.0/24"), mustCIDR(t, "192.168.1.0/24")}, true, ""},
		// 子网被更大的管理网段包含：有效网段仍是一个。
		{"包含关系网段有限广播", "255.255.255.255",
			[]*net.IPNet{mustCIDR(t, "192.168.0.0/16"), mustCIDR(t, "192.168.1.0/24")}, true, ""},
		// 两个不相交网段即使同属 RFC1918 也是多网段。
		{"同大段内两个子网有限广播拒绝", "255.255.255.255",
			[]*net.IPNet{mustCIDR(t, "192.168.1.0/24"), mustCIDR(t, "192.168.2.0/24")}, false, "定向广播"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateBroadcastForDispatch(tc.addr, tc.cidrs)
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

// TestValidateBroadcastInScopeSaveLevelMultiSegment：保存/预检级
// 校验不因多网段拒绝有限广播——存量设备编辑不被动失效，严格
// 拒绝只在下发时（ValidateBroadcastForDispatch）发生并提示。
func TestValidateBroadcastInScopeSaveLevelMultiSegment(t *testing.T) {
	multi := []*net.IPNet{mustCIDR(t, "192.168.1.0/24"), mustCIDR(t, "10.0.0.0/24")}
	if err := ValidateBroadcastInScope("255.255.255.255", multi); err != nil {
		t.Fatalf("保存级校验应放行有限广播，got %v", err)
	}
	if err := ValidateBroadcastInScope("8.8.8.8", multi); err == nil {
		t.Fatalf("保存级校验仍应拒绝公网广播")
	}
}
