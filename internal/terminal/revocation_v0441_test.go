package terminal

import (
	"sync"
	"testing"
	"time"
)

// ---- v0.4.4.1 P2-01：会话创建与撤销竞态 ----
//
// 竞态场景：终端请求已过认证（handler 校验中），此时登出/改密/
// 设备禁用先完成撤销，之后新会话才登记到 Manager。撤销时会话尚
// 未登记，CloseBy* 关不到它；若 Add 不查撤销状态，新会话存活，
// 等于登录态/设备撤销被长连接绕过。

// TestAddAfterRevokeJTIRejected：登出撤销后，同一 JTI 不许再建终端。
func TestAddAfterRevokeJTIRejected(t *testing.T) {
	m := NewManagerWithLimits(100, 100)
	m.CloseByJTI("jti-logged-out")
	if m.Add(NewSession(Options{Username: "alice", JTI: "jti-logged-out", DeviceID: "dev-1"})) {
		t.Fatalf("已撤销 JTI 的新会话不应登记成功")
	}
	// 其他 JTI（重新登录）不受影响。
	if !m.Add(NewSession(Options{Username: "alice", JTI: "jti-fresh", DeviceID: "dev-1"})) {
		t.Fatalf("新 JTI 的会话应能登记")
	}
}

// TestAddAfterRevokeUsernameOldCredentialRejected：改密撤销后，
// 持旧凭证（签发于改密前）的在途请求不许登记；改密后重新登录
// （新 JTI、签发于改密后）应能登记。
func TestAddAfterRevokeUsernameOldCredentialRejected(t *testing.T) {
	m := NewManagerWithLimits(100, 100)
	issuedBefore := time.Now().Add(-time.Hour).Truncate(time.Second)
	m.CloseByUsername("alice")
	old := NewSession(Options{
		Username: "alice", JTI: "jti-old", DeviceID: "dev-1",
		LoginIssuedAt: issuedBefore,
	})
	if m.Add(old) {
		t.Fatalf("改密前签发的旧凭证不应再登记终端会话")
	}
	fresh := NewSession(Options{
		Username: "alice", JTI: "jti-new", DeviceID: "dev-1",
		LoginIssuedAt: time.Now().Truncate(time.Second),
	})
	if !m.Add(fresh) {
		t.Fatalf("改密后重新登录的新凭证应能登记终端会话")
	}
	// 未提供签发时刻的会话在撤销后 fail-closed。
	if m.Add(NewSession(Options{Username: "alice", JTI: "jti-unknown", DeviceID: "dev-1"})) {
		t.Fatalf("未提供 LoginIssuedAt 的会话在改密撤销后应被拒绝")
	}
	// 其他用户不受影响。
	if !m.Add(NewSession(Options{Username: "bob", JTI: "jti-bob", DeviceID: "dev-1"})) {
		t.Fatalf("其他用户的会话不应受 alice 改密影响")
	}
}

// TestAddAfterRevokeDeviceInFlightRejected：设备禁用/删除撤销后，
// 禁用前已授权的在途请求不许登记；禁用后新发起的请求（设备已
// 重新启用、handler 重新校验通过）应能登记。
func TestAddAfterRevokeDeviceInFlightRejected(t *testing.T) {
	m := NewManagerWithLimits(100, 100)
	authorizedBefore := time.Now().Add(-time.Minute)
	m.CloseByDeviceID("dev-1")
	inFlight := NewSession(Options{
		Username: "alice", JTI: "jti-1", DeviceID: "dev-1",
		AuthorizedAt: authorizedBefore,
	})
	if m.Add(inFlight) {
		t.Fatalf("设备禁用前授权的在途请求不应再登记终端会话")
	}
	afterReenable := NewSession(Options{
		Username: "alice", JTI: "jti-1", DeviceID: "dev-1",
		AuthorizedAt: time.Now().Add(time.Second),
	})
	if !m.Add(afterReenable) {
		t.Fatalf("设备重新启用后新授权的请求应能登记")
	}
	// 未提供授权时刻的会话在撤销后 fail-closed。
	if m.Add(NewSession(Options{Username: "alice", JTI: "jti-2", DeviceID: "dev-1"})) {
		t.Fatalf("未提供 AuthorizedAt 的会话在设备撤销后应被拒绝")
	}
	// 其他设备不受影响。
	if !m.Add(NewSession(Options{Username: "alice", JTI: "jti-1", DeviceID: "dev-2"})) {
		t.Fatalf("其他设备的会话不应受 dev-1 撤销影响")
	}
}

// TestConcurrentAddAndRevokeNoSurvivor：高并发 Add 与撤销并发时，
// 撤销返回后不得有存活的匹配会话，且之后同维度新建一律被拒
// （JTI 永久撤销；username/device 对旧凭证/在途授权拒绝）。
// 配合 -race 运行。
func TestConcurrentAddAndRevokeNoSurvivor(t *testing.T) {
	issuedBefore := time.Now().Add(-time.Hour).Truncate(time.Second)
	authorizedBefore := time.Now().Add(-time.Minute)
	cases := []struct {
		name   string
		revoke func(m *Manager)
		mk     func() *Session
	}{
		{
			name:   "登出JTI",
			revoke: func(m *Manager) { m.CloseByJTI("jti-x") },
			mk: func() *Session {
				return NewSession(Options{Username: "alice", JTI: "jti-x", DeviceID: "dev-1"})
			},
		},
		{
			name:   "改密username",
			revoke: func(m *Manager) { m.CloseByUsername("alice") },
			mk: func() *Session {
				return NewSession(Options{
					Username: "alice", JTI: "jti-old", DeviceID: "dev-1",
					LoginIssuedAt: issuedBefore,
				})
			},
		},
		{
			name:   "禁用device",
			revoke: func(m *Manager) { m.CloseByDeviceID("dev-1") },
			mk: func() *Session {
				return NewSession(Options{
					Username: "alice", JTI: "jti-1", DeviceID: "dev-1",
					AuthorizedAt: authorizedBefore,
				})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for round := 0; round < 20; round++ {
				m := NewManagerWithLimits(100000, 100000)
				var wg sync.WaitGroup
				start := make(chan struct{})
				for i := 0; i < 32; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						for j := 0; j < 50; j++ {
							m.Add(tc.mk())
						}
					}()
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					tc.revoke(m)
				}()
				close(start)
				wg.Wait()
				// 撤销已返回：登记表中不得有存活（未结束）的匹配会话。
				m.mu.Lock()
				for _, s := range m.sessions {
					select {
					case <-s.done:
					default:
						m.mu.Unlock()
						t.Fatalf("第 %d 轮：撤销后仍有存活会话 %s", round, s.id)
					}
				}
				m.mu.Unlock()
				// 撤销之后新建一律被拒。
				if m.Add(tc.mk()) {
					t.Fatalf("第 %d 轮：撤销后新建会话不应登记成功", round)
				}
			}
		})
	}
}

// TestRevocationStateExpires：撤销状态带过期清理，不无限增长：
// 超过保留期后条目被清（旧 JTI 此时其登录令牌早已过期，
// 放行登记只剩理论意义；关键是 map 不无限增长）。
func TestRevocationStateExpires(t *testing.T) {
	m := NewManagerWithLimits(100, 100)
	base := time.Now()
	m.now = func() time.Time { return base }
	m.CloseByJTI("jti-old")
	m.CloseByUsername("alice")
	m.CloseByDeviceID("dev-1")
	if len(m.revokedJTIs) != 1 || len(m.revokedUsers) != 1 || len(m.revokedDevices) != 1 {
		t.Fatalf("撤销状态应各有 1 条，got jti=%d user=%d device=%d",
			len(m.revokedJTIs), len(m.revokedUsers), len(m.revokedDevices))
	}
	// 推进到保留期之后，下一次 Add/CloseBy 触发清理。
	m.now = func() time.Time { return base.Add(revocationRetention + time.Hour) }
	m.CloseByJTI("jti-new")
	if _, ok := m.revokedJTIs["jti-old"]; ok {
		t.Fatalf("过期 JTI 撤销条目应被清理")
	}
	if len(m.revokedUsers) != 0 || len(m.revokedDevices) != 0 {
		t.Fatalf("过期 username/device 撤销条目应被清理，got user=%d device=%d",
			len(m.revokedUsers), len(m.revokedDevices))
	}
}
