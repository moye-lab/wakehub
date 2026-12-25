package device

import (
	"net"
	"testing"
)

// fakeScopeResolver 在 fakeResolver 之上提供管理网段。
type fakeScopeResolver struct {
	fakeResolver
	scope []*net.IPNet
}

func (f fakeScopeResolver) LookupAgentScope(id string) ([]*net.IPNet, error) {
	return f.scope, nil
}

func scopeResolver() fakeScopeResolver {
	_, ipnet, _ := net.ParseCIDR("192.168.1.0/24")
	return fakeScopeResolver{fakeResolver: approvedOnlineResolver(), scope: []*net.IPNet{ipnet}}
}

func hasFieldError(res ValidationResult, field, code string) bool {
	for _, e := range res.Errors {
		if e.Field == field && e.Code == code {
			return true
		}
	}
	return false
}

// TestValidateDeviceScopeConsistency：创建/编辑校验 IP/广播与
// 管理网段一致性（v0.4.4）。
func TestValidateDeviceScopeConsistency(t *testing.T) {
	repo := setupTestRepo(t)

	if res := ValidateDevice(repo, scopeResolver(), validDevice(), ""); res.HasErrors() {
		t.Fatalf("网段内设备应通过，got %+v", res.Errors)
	}

	out := validDevice()
	out.IP = "192.168.2.29"
	if res := ValidateDevice(repo, scopeResolver(), out, ""); !hasFieldError(res, "ip", "out_of_scope") {
		t.Fatalf("网段外 IP 应报 out_of_scope，got %+v", res.Errors)
	}

	pub := validDevice()
	pub.IP = "8.8.8.8"
	if res := ValidateDevice(repo, scopeResolver(), pub, ""); !hasFieldError(res, "ip", "invalid_value") {
		t.Fatalf("公网 IP 应报 invalid_value，got %+v", res.Errors)
	}

	pubBC := validDevice()
	pubBC.BroadcastAddress = "8.8.8.8"
	if res := ValidateDevice(repo, scopeResolver(), pubBC, ""); !hasFieldError(res, "broadcast_address", "invalid_value") {
		t.Fatalf("公网广播应报 invalid_value，got %+v", res.Errors)
	}

	outBC := validDevice()
	outBC.BroadcastAddress = "192.168.2.255"
	if res := ValidateDevice(repo, scopeResolver(), outBC, ""); !hasFieldError(res, "broadcast_address", "out_of_scope") {
		t.Fatalf("网段外广播应报 out_of_scope，got %+v", res.Errors)
	}

	limited := validDevice()
	limited.BroadcastAddress = "255.255.255.255"
	if res := ValidateDevice(repo, scopeResolver(), limited, ""); res.HasErrors() {
		t.Fatalf("有限广播应通过，got %+v", res.Errors)
	}

	loop := validDevice()
	loop.IP = "127.0.0.1"
	if res := ValidateDevice(repo, scopeResolver(), loop, ""); res.HasErrors() {
		t.Fatalf("回环 IP（Agent 本机）应通过，got %+v", res.Errors)
	}
}
