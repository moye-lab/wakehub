package auth

import (
	"errors"
	"fmt"
	"testing"
)

// v0.4.4.2 回归测试：P1-02 限流 DB 部分故障 oracle。
//
// v0.4.4.1 残余：DB 允许 DELETE、拒绝 INSERT 且无已有失败记录时，
// 错密在 finishFailure 落库失败回存储错误（503），对密在
// finishSuccess 清除成功（无行可删）回成功（200）——响应可区分
// 密码对错，且失败永不落库、限流永不触发，等于无限次猜测 oracle。
// 对称情形（INSERT 通、DELETE 拒、无行）同样可区分（401 vs 200）。
//
// 修复：reserveAttempt 临界区内、bcrypt 判定前，对实际 IP/账号
// key 做可回滚写探针（事务内 insert+delete 后 rollback）；探针
// 任一方向失败即 fail-closed 存储错误，对密错密一致。以下测试
// 先以触发器复现 oracle，再钉死修复后行为。

// TestAuthenticateInsertRejectedOracleClosed 是 oracle 本体复现：
// INSERT 全拒、DELETE 正常、无失败记录时，对密不得成功、错密
// 不得拿到凭据判定，两者同为存储错误；故障恢复后正常。
func TestAuthenticateInsertRejectedOracleClosed(t *testing.T) {
	svc, db := setupFastService(t)
	execSQL(t, db, `CREATE TRIGGER fail_all_insert BEFORE INSERT ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`)

	// 对密：修复前此处成功签发 token（oracle 的 200 一侧）。
	token, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51")
	assertStoreError(t, err)
	if token != "" {
		t.Fatal("INSERT 被拒时对密不得签发 token")
	}
	// 错密：同为存储错误，与对密不可区分；且不绕限流落库。
	token, _, err = svc.Authenticate("admin", "wrong-password", "192.168.1.51")
	assertStoreError(t, err)
	if token != "" {
		t.Fatal("INSERT 被拒时错密不得签发 token")
	}
	// 用户不存在同样一致（不泄露账号存在性差异）。
	_, _, err = svc.Authenticate("ghost", "whatever-123", "192.168.1.51")
	assertStoreError(t, err)
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != 0 {
		t.Fatalf("故障期间不应有落库/探针残留行，got %d", got)
	}
	if got := failureRowCount(t, db, "acct:admin"); got != 0 {
		t.Fatalf("故障期间不应有落库/探针残留行，got %d", got)
	}

	// 恢复后：错密回凭据错误、对密正常登录，无永久锁死。
	execSQL(t, db, `DROP TRIGGER fail_all_insert`)
	if _, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("恢复后错密应为 ErrInvalidCredentials，got %v", err)
	}
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("恢复后正确登录应成功，got %v", err)
	}
}

// TestAuthenticateProbeUsesActualKeys：触发器只拒特定实际 key 时
// 探针也必须命中——用 dummy key 探针会漏检这类部分损坏。
func TestAuthenticateProbeUsesActualKeys(t *testing.T) {
	cases := []struct {
		name    string
		trigger string
	}{
		{"insert rejected for account key only", `CREATE TRIGGER fail_acct_key_insert BEFORE INSERT ON login_failures
			WHEN NEW.key = 'acct:admin'
			BEGIN SELECT RAISE(ABORT, 'injected acct key insert failure'); END`},
		{"insert rejected for ip key only", `CREATE TRIGGER fail_ip_key_insert BEFORE INSERT ON login_failures
			WHEN NEW.key = 'ip:192.168.1.51'
			BEGIN SELECT RAISE(ABORT, 'injected ip key insert failure'); END`},
		{"delete rejected for account key only", `CREATE TRIGGER fail_acct_key_delete BEFORE DELETE ON login_failures
			WHEN OLD.key = 'acct:admin'
			BEGIN SELECT RAISE(ABORT, 'injected acct key delete failure'); END`},
		{"delete rejected for ip key only", `CREATE TRIGGER fail_ip_key_delete BEFORE DELETE ON login_failures
			WHEN OLD.key = 'ip:192.168.1.51'
			BEGIN SELECT RAISE(ABORT, 'injected ip key delete failure'); END`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := setupFastService(t)
			execSQL(t, db, tc.trigger)
			token, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51")
			assertStoreError(t, err)
			if token != "" {
				t.Fatal("实际 key 写入被拒时对密不得签发 token")
			}
			_, _, err = svc.Authenticate("admin", "wrong-password", "192.168.1.51")
			assertStoreError(t, err)
		})
	}
}

// TestAuthenticateDeleteRejectedOracleClosed 是对称 oracle：INSERT
// 通、DELETE 拒、无失败记录时，修复前错密 401、对密 200 可区分；
// 探针的 delete 一侧必须在 bcrypt 前暴露故障，两者同为存储错误。
func TestAuthenticateDeleteRejectedOracleClosed(t *testing.T) {
	svc, db := setupFastService(t)
	execSQL(t, db, `CREATE TRIGGER fail_all_delete BEFORE DELETE ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected delete failure'); END`)

	token, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51")
	assertStoreError(t, err)
	if token != "" {
		t.Fatal("DELETE 被拒时对密不得签发 token")
	}
	_, _, err = svc.Authenticate("admin", "wrong-password", "192.168.1.51")
	assertStoreError(t, err)
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != 0 {
		t.Fatalf("探针失败不应落库失败行，got %d", got)
	}

	execSQL(t, db, `DROP TRIGGER fail_all_delete`)
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("恢复后正确登录应成功，got %v", err)
	}
}

// TestAuthenticateInsertAndDeleteRejected：双向同失败时对密错密
// 一致存储错误，恢复后正常。
func TestAuthenticateInsertAndDeleteRejected(t *testing.T) {
	svc, db := setupFastService(t)
	execSQL(t, db, `CREATE TRIGGER fail_insert2 BEFORE INSERT ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`)
	execSQL(t, db, `CREATE TRIGGER fail_delete2 BEFORE DELETE ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected delete failure'); END`)

	for _, pass := range []string{"old-password-123", "wrong-password"} {
		token, _, err := svc.Authenticate("admin", pass, "192.168.1.51")
		assertStoreError(t, err)
		if token != "" {
			t.Fatal("双向写入被拒时不得签发 token")
		}
	}
	execSQL(t, db, `DROP TRIGGER fail_insert2`)
	execSQL(t, db, `DROP TRIGGER fail_delete2`)
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("恢复后正确登录应成功，got %v", err)
	}
}

// TestProbeLeavesNoResidueAndDoesNotCount：正常登录不受探针影响——
// 探针行不残留、不计入失败数、不提前触发限流。
func TestProbeLeavesNoResidueAndDoesNotCount(t *testing.T) {
	svc, db := setupFastService(t)

	// 多次对密登录后双维度行数恒为 0（探针 rollback 无残留，
	// 成功清除亦无行）。
	for i := 0; i < 20; i++ {
		ip := fmt.Sprintf("10.9.0.%d", i+1)
		if _, _, err := svc.Authenticate("admin", "old-password-123", ip); err != nil {
			t.Fatalf("第 %d 次正常登录应成功，got %v", i, err)
		}
	}
	if got := failureRowCount(t, db, "acct:admin"); got != 0 {
		t.Fatalf("对密登录后账号维度应无残留行，got %d", got)
	}

	// 7 次错密（阈值 8 之下）后对密仍应成功：若探针行被计入
	// 失败数，这里会提前锁定或计数不准。
	for i := 0; i < loginFailureThreshold-1; i++ {
		if _, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("第 %d 次错密应为 ErrInvalidCredentials，got %v", i, err)
		}
	}
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != loginFailureThreshold-1 {
		t.Fatalf("IP 维度失败行应恰为 %d（探针不计数），got %d", loginFailureThreshold-1, got)
	}
	if got := failureRowCount(t, db, "acct:admin"); got != loginFailureThreshold-1 {
		t.Fatalf("账号维度失败行应恰为 %d（探针不计数），got %d", loginFailureThreshold-1, got)
	}
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("阈值之下一格对密应成功，got %v", err)
	}
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != 0 {
		t.Fatalf("成功后 IP 维度应清零，got %d", got)
	}
}

// TestAuthenticateConcurrentInsertRejectedNoOracle：并发下 INSERT
// 被拒时对密错密混合尝试无一成功、无一拿到凭据判定，全部同为
// 存储错误（探针在预留临界区内串行化，不占预留名额、不竞态
// 绕过）；恢复后正常且预留表为空。
func TestAuthenticateConcurrentInsertRejectedNoOracle(t *testing.T) {
	svc, db := setupFastService(t)
	execSQL(t, db, `CREATE TRIGGER fail_conc_insert BEFORE INSERT ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`)

	errs := concurrentAuthenticate(svc, 40, func(i int) (string, string, string) {
		if i%2 == 0 {
			return "admin", "old-password-123", "192.168.1.51"
		}
		return "admin", "wrong-password", "192.168.1.51"
	})
	for i, err := range errs {
		if !errors.Is(err, ErrRateLimitStoreUnavailable) {
			t.Fatalf("第 %d 次并发尝试应为存储错误（对密错密一致），got %v", i, err)
		}
	}
	svc.mu.Lock()
	remaining := len(svc.inflight)
	svc.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("探针失败不应残留预留名额，got %d 条", remaining)
	}
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != 0 {
		t.Fatalf("并发故障期间不应有落库/残留行，got %d", got)
	}

	execSQL(t, db, `DROP TRIGGER fail_conc_insert`)
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("恢复后正确登录应成功，got %v", err)
	}
}

// TestAuthenticateConcurrentHealthyProbeNoResidue：健康 DB 并发对密
// 登录（多 IP、同账号，账号阈值内）全部成功，探针无残留行、
// 预留表释放干净。
func TestAuthenticateConcurrentHealthyProbeNoResidue(t *testing.T) {
	svc, db := setupFastService(t)
	errs := concurrentAuthenticate(svc, 20, func(i int) (string, string, string) {
		return "admin", "old-password-123", fmt.Sprintf("10.10.0.%d", i+1)
	})
	for i, err := range errs {
		if err != nil {
			t.Fatalf("第 %d 次并发对密登录应成功，got %v", i, err)
		}
	}
	if got := failureRowCount(t, db, "acct:admin"); got != 0 {
		t.Fatalf("并发对密后账号维度应无残留行，got %d", got)
	}
	svc.mu.Lock()
	remaining := len(svc.inflight)
	svc.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("并发结束后预留表应为空，got %d 条", remaining)
	}
}
