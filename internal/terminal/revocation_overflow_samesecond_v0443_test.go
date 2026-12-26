package terminal

import (
	"testing"
	"time"
)

// ---- v0.4.4.3 P2-01：撤销溢出同秒边界 ----
//
// JWT iat 只有秒精度：凭证 12:00:00.100 签发、溢出 12:00:00.800
// 时 iat=12:00:00，旧 issuedBeforeRevocation 用
// issuedAt.Before(overflowAt.Truncate(Second)) 判定为「非溢出前」，
// 本应 fail-closed 的旧凭证被放行。溢出场景须保守：同一秒签发
// 也视为溢出前。普通撤销（改密/登出）语义不变。

func TestRevocationOverflowSameSecond(t *testing.T) {
	// 溢出时刻带亚秒：12:00:00.800；同秒签发 iat=12:00:00。
	overflowAt := time.Date(2026, 12, 24, 12, 0, 0, 800_000_000, time.UTC)
	sameSecond := overflowAt.Truncate(time.Second)

	for _, dim := range []string{"jti", "user", "device"} {
		t.Run(dim, func(t *testing.T) {
			m := NewManagerWithLimits(100, 100)
			m.now = func() time.Time { return overflowAt }
			fillRevocations(m, dim, overflowAt)
			switch dim {
			case "jti":
				m.CloseByJTI("jti-overflow")
			case "user":
				m.CloseByUsername("user-overflow")
			case "device":
				m.CloseByDeviceID("device-overflow")
			}

			mk := func(issued time.Time, suffix string) *Session {
				return NewSession(Options{
					Username: "alice-" + suffix, JTI: "jti-" + suffix,
					DeviceID: "dev-" + suffix, LoginIssuedAt: issued,
					AuthorizedAt: issued,
				})
			}
			// 同秒签发（iat 截断值）：拒绝。
			if m.Add(mk(sameSecond, "same")) {
				t.Fatalf("与溢出同一秒签发的旧凭证应 fail-closed 拒绝")
			}
			// 完全相同时刻：拒绝。
			if m.Add(mk(overflowAt, "equal")) {
				t.Fatalf("签发时刻与溢出完全相同应拒绝")
			}
			// 不同秒的旧凭证：拒绝。
			if m.Add(mk(sameSecond.Add(-time.Second), "older")) {
				t.Fatalf("溢出前旧凭证应拒绝")
			}
			// 溢出后下一秒新凭证：放行。
			if !m.Add(mk(sameSecond.Add(time.Second), "fresh")) {
				t.Fatalf("溢出后新凭证应能登记")
			}
		})
	}
}

// TestRevocationNormalSemanticsUnchangedV0443：普通撤销不因溢出
// 保守判断改变——改密同秒重新登录放行、JTI 登出精确拦截、
// device 禁用后重新授权放行。
func TestRevocationNormalSemanticsUnchangedV0443(t *testing.T) {
	base := time.Date(2026, 12, 24, 12, 0, 0, 800_000_000, time.UTC)

	// username 改密撤销：同秒新登录（iat=截断秒）放行，旧凭证拒绝。
	m := NewManagerWithLimits(100, 100)
	m.now = func() time.Time { return base }
	m.CloseByUsername("alice")
	if m.Add(NewSession(Options{
		Username: "alice", JTI: "jti-old", DeviceID: "dev-1",
		LoginIssuedAt: base.Add(-time.Hour).Truncate(time.Second),
		AuthorizedAt:  base,
	})) {
		t.Fatalf("改密前旧凭证应拒绝")
	}
	if !m.Add(NewSession(Options{
		Username: "alice", JTI: "jti-new", DeviceID: "dev-1",
		LoginIssuedAt: base.Truncate(time.Second),
		AuthorizedAt:  base.Add(time.Second),
	})) {
		t.Fatalf("改密同秒重新登录的新凭证应放行（普通撤销语义不变）")
	}

	// JTI 登出：该 JTI 拒绝，其他 JTI 放行。
	m2 := NewManagerWithLimits(100, 100)
	m2.now = func() time.Time { return base }
	m2.CloseByJTI("jti-out")
	if m2.Add(NewSession(Options{
		Username: "bob", JTI: "jti-out", DeviceID: "dev-1",
		LoginIssuedAt: base.Truncate(time.Second), AuthorizedAt: base,
	})) {
		t.Fatalf("已登出 JTI 应拒绝")
	}
	if !m2.Add(NewSession(Options{
		Username: "bob", JTI: "jti-in", DeviceID: "dev-1",
		LoginIssuedAt: base.Truncate(time.Second), AuthorizedAt: base,
	})) {
		t.Fatalf("其他 JTI 应放行")
	}

	// device 禁用：禁用前授权拒绝，重新授权（之后）放行。
	m3 := NewManagerWithLimits(100, 100)
	m3.now = func() time.Time { return base }
	m3.CloseByDeviceID("dev-1")
	if m3.Add(NewSession(Options{
		Username: "carol", JTI: "jti-1", DeviceID: "dev-1",
		LoginIssuedAt: base.Truncate(time.Second),
		AuthorizedAt:  base.Add(-time.Minute),
	})) {
		t.Fatalf("禁用前授权的在途会话应拒绝")
	}
	if !m3.Add(NewSession(Options{
		Username: "carol", JTI: "jti-2", DeviceID: "dev-1",
		LoginIssuedAt: base.Truncate(time.Second),
		AuthorizedAt:  base.Add(time.Second),
	})) {
		t.Fatalf("重新启用后新授权应放行")
	}
}
