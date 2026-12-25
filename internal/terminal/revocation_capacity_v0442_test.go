package terminal

import (
	"fmt"
	"testing"
	"time"
)

// ---- v0.4.4.2 P2-02：撤销记录容量上限不得提前淘汰有效标记 ----
//
// revokedJTIs/revokedUsers/revokedDevices 各有 24h 保留期与
// 10000 条上限。旧实现超限时淘汰最早到期的未过期条目：被淘汰
// 的撤销标记随即失效，登出/改密/禁用前已在途的终端请求又能
// 登记存活。方案 A：未过期记录达上限时不提前淘汰，新撤销登记
// 安全拒绝并记日志；同时以溢出时刻为界 fail-closed——溢出前
// 签发凭证/开始授权的在途会话一律拒绝登记（其中可能混有那条
// 没登记上的撤销），溢出后新登录/新授权的会话不受影响。
// 三个维度同规则。

// fillRevocations 把某维度撤销 map 直接填到上限（条目均未过期），
// 返回最早一条的键。直接填 map 而非逐条 CloseBy：逐条登记每次
// 都全量 prune，10000 次是 O(n²)；容量边界行为由随后真实的
// CloseBy* 调用验证。
func fillRevocations(m *Manager, dim string, base time.Time) string {
	for i := 0; i < maxRevocationEntries; i++ {
		key := fmt.Sprintf("%s-%d", dim, i)
		switch dim {
		case "jti":
			m.revokedJTIs[key] = base.Add(revocationRetention)
		case "user":
			m.revokedUsers[key] = base
		case "device":
			m.revokedDevices[key] = base
		}
	}
	return dim + "-0"
}

func revocationLen(m *Manager, dim string) int {
	switch dim {
	case "jti":
		return len(m.revokedJTIs)
	case "user":
		return len(m.revokedUsers)
	default:
		return len(m.revokedDevices)
	}
}

func revocationHas(m *Manager, dim, key string) bool {
	switch dim {
	case "jti":
		_, ok := m.revokedJTIs[key]
		return ok
	case "user":
		_, ok := m.revokedUsers[key]
		return ok
	default:
		_, ok := m.revokedDevices[key]
		return ok
	}
}

// TestRevocationCapacityNoEarlyEviction：三维度填满未过期记录后
// 再登记新撤销——最早的有效标记不得被淘汰，map 不得超上限，
// 新条目不登记（安全拒绝），且已登记撤销的拦截仍然有效。
func TestRevocationCapacityNoEarlyEviction(t *testing.T) {
	for _, dim := range []string{"jti", "user", "device"} {
		t.Run(dim, func(t *testing.T) {
			m := NewManagerWithLimits(100, 100)
			base := time.Now()
			m.now = func() time.Time { return base }
			oldest := fillRevocations(m, dim, base)

			switch dim {
			case "jti":
				m.CloseByJTI("jti-overflow")
			case "user":
				m.CloseByUsername("user-overflow")
			case "device":
				m.CloseByDeviceID("device-overflow")
			}

			if got := revocationLen(m, dim); got != maxRevocationEntries {
				t.Fatalf("撤销 map 应保持上限 %d 条，实际 %d", maxRevocationEntries, got)
			}
			if !revocationHas(m, dim, oldest) {
				t.Fatalf("未过期的最早撤销标记 %s 不得被提前淘汰", oldest)
			}
			overflowKey := dim + "-overflow"
			if revocationHas(m, dim, overflowKey) {
				t.Fatalf("达上限时新撤销登记应被拒绝，%s 不应入表", overflowKey)
			}
			// 已登记的撤销拦截仍然有效（以 device 维度为例抽查
			// 全部三维度的在途会话拒绝）。
			var inFlight *Session
			switch dim {
			case "jti":
				inFlight = NewSession(Options{Username: "alice", JTI: oldest, DeviceID: "dev-1"})
			case "user":
				inFlight = NewSession(Options{
					Username: oldest, JTI: "jti-1", DeviceID: "dev-1",
					LoginIssuedAt: base.Add(-time.Hour).Truncate(time.Second),
				})
			case "device":
				inFlight = NewSession(Options{
					Username: "alice", JTI: "jti-1", DeviceID: oldest,
					AuthorizedAt: base.Add(-time.Minute),
				})
			}
			if m.Add(inFlight) {
				t.Fatalf("已登记撤销 %s 的在途会话仍应被拒绝", oldest)
			}
		})
	}
}

// TestRevocationCapacityOverflowFailClosed：新撤销因达上限没登记
// 上时，溢出前签发/授权的在途会话一律拒绝（可能正是那条没登记
// 上的撤销对象）；溢出后新登录/新授权的会话可正常登记，不因
// 容量问题被长期误伤。
func TestRevocationCapacityOverflowFailClosed(t *testing.T) {
	base := time.Now()

	t.Run("device", func(t *testing.T) {
		m := NewManagerWithLimits(100, 100)
		m.now = func() time.Time { return base }
		// 已登记会话仍被立即关闭（容量只影响撤销记录登记，
		// 不影响关闭现存会话）。
		live := NewSession(Options{
			Username: "alice", JTI: "jti-1", DeviceID: "device-overflow",
			AuthorizedAt: base.Add(-time.Minute),
		})
		if !m.Add(live) {
			t.Fatalf("溢出前会话应能登记")
		}
		fillRevocations(m, "device", base)
		if n := m.CloseByDeviceID("device-overflow"); n != 1 {
			t.Fatalf("登记被拒时已登记会话仍应被关闭 1 个，实际 %d", n)
		}
		select {
		case <-live.done:
		default:
			t.Fatalf("已登记会话应已被撤销关闭")
		}
		// 溢出后登记在途会话：授权在溢出前，应被拒。
		inFlight := NewSession(Options{
			Username: "alice", JTI: "jti-1", DeviceID: "device-overflow",
			AuthorizedAt: base.Add(-time.Minute),
		})
		if m.Add(inFlight) {
			t.Fatalf("溢出前授权的在途会话应 fail-closed 拒绝")
		}
		// 溢出后新授权（设备重新启用后 handler 复检通过）放行。
		fresh := NewSession(Options{
			Username: "alice", JTI: "jti-1", DeviceID: "device-overflow",
			AuthorizedAt: base.Add(time.Second),
		})
		if !m.Add(fresh) {
			t.Fatalf("溢出后新授权的会话应能登记")
		}
		// 未提供授权时刻 fail-closed。
		if m.Add(NewSession(Options{Username: "alice", JTI: "jti-2", DeviceID: "dev-x"})) {
			t.Fatalf("溢出后未提供 AuthorizedAt 应 fail-closed 拒绝")
		}
	})

	t.Run("username", func(t *testing.T) {
		m := NewManagerWithLimits(100, 100)
		m.now = func() time.Time { return base }
		fillRevocations(m, "user", base)
		m.CloseByUsername("user-overflow")
		old := NewSession(Options{
			Username: "user-overflow", JTI: "jti-old", DeviceID: "dev-1",
			LoginIssuedAt: base.Add(-time.Hour).Truncate(time.Second),
		})
		if m.Add(old) {
			t.Fatalf("溢出前签发的旧凭证应 fail-closed 拒绝")
		}
		fresh := NewSession(Options{
			Username: "user-overflow", JTI: "jti-new", DeviceID: "dev-1",
			LoginIssuedAt: base.Add(time.Second).Truncate(time.Second),
		})
		if !m.Add(fresh) {
			t.Fatalf("溢出后重新登录的新凭证应能登记")
		}
	})

	t.Run("jti", func(t *testing.T) {
		m := NewManagerWithLimits(100, 100)
		m.now = func() time.Time { return base }
		fillRevocations(m, "jti", base)
		m.CloseByJTI("jti-overflow")
		// 没登记上的登出 JTI 其凭证签发于溢出前：拒绝。
		old := NewSession(Options{
			Username: "alice", JTI: "jti-overflow", DeviceID: "dev-1",
			LoginIssuedAt: base.Add(-time.Hour).Truncate(time.Second),
		})
		if m.Add(old) {
			t.Fatalf("溢出前签发的凭证应 fail-closed 拒绝")
		}
		// 溢出后新登录（新 JTI、签发于溢出后）放行。
		fresh := NewSession(Options{
			Username: "alice", JTI: "jti-fresh", DeviceID: "dev-1",
			LoginIssuedAt: base.Add(time.Second).Truncate(time.Second),
		})
		if !m.Add(fresh) {
			t.Fatalf("溢出后新登录的会话应能登记")
		}
	})
}

// TestRevocationCapacityBoundaryAndExpiry：恰好上限-1 时新登记
// 成功入表；条目过期清理后容量释放，新登记恢复正常；已存在键
// 在满容量时刷新时间戳不被拒绝（不增长条目数）。
func TestRevocationCapacityBoundaryAndExpiry(t *testing.T) {
	m := NewManagerWithLimits(100, 100)
	base := time.Now()
	m.now = func() time.Time { return base }
	fillRevocations(m, "device", base)
	delete(m.revokedDevices, "device-0") // 上限-1

	m.CloseByDeviceID("device-new")
	if !revocationHas(m, "device", "device-new") {
		t.Fatalf("上限-1 时新撤销应登记成功")
	}
	if got := len(m.revokedDevices); got != maxRevocationEntries {
		t.Fatalf("登记后应恰好上限 %d 条，实际 %d", maxRevocationEntries, got)
	}
	// 满容量时刷新已存在键：允许，条目数不变、时刻更新。
	later := base.Add(time.Hour)
	m.now = func() time.Time { return later }
	m.CloseByDeviceID("device-new")
	if got := len(m.revokedDevices); got != maxRevocationEntries {
		t.Fatalf("刷新已存在键不应增长条目数，实际 %d", got)
	}
	if !m.revokedDevices["device-new"].Equal(later) {
		t.Fatalf("刷新应更新撤销时刻，实际 %v", m.revokedDevices["device-new"])
	}
	// 推进到保留期后：过期条目清理，容量释放，新登记恢复。
	m.now = func() time.Time { return base.Add(revocationRetention + 2*time.Hour) }
	m.CloseByDeviceID("device-after-expiry")
	if !revocationHas(m, "device", "device-after-expiry") {
		t.Fatalf("过期清理后新撤销应登记成功")
	}
	if got := len(m.revokedDevices); got != 1 {
		t.Fatalf("过期条目应全部清理，只剩新登记 1 条，实际 %d", got)
	}
}
