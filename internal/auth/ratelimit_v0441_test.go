package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// v0.4.4.1 回归测试：P1-01（限流存储写入失败必须 fail-closed 返回
// 非凭据错误）与 P1-02（并发登录不得绕过限流阈值）。
//
// 故障注入用 SQLite 触发器 RAISE(ABORT) 拒绝 login_failures 的
// INSERT/DELETE，可按 key 前缀区分 IP / 账号维度。

// setupFastService 建一个 admin 密码为 MinCost 哈希的 Service：
// 并发测试要跑几十次 bcrypt，DefaultCost 会让 race 套件慢到不可用；
// 限流语义与哈希成本无关。
func setupFastService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db := setupTestDB(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("old-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO users (id, username, password_hash, role) VALUES ('u1', 'admin', ?, 'admin')`,
		string(hash),
	); err != nil {
		t.Fatalf("insert admin: %v", err)
	}
	return NewService(db, testSecret, nil), db
}

func execSQL(t *testing.T, db *sql.DB, stmt string) {
	t.Helper()
	if _, err := db.Exec(stmt); err != nil {
		t.Fatalf("exec %q: %v", stmt, err)
	}
}

func failureRowCount(t *testing.T, db *sql.DB, key string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM login_failures WHERE key = ?`, key).Scan(&n); err != nil {
		t.Fatalf("count failures %q: %v", key, err)
	}
	return n
}

// assertStoreError 断言 err 是限流存储故障的明确非凭据错误：
// 不是 ErrInvalidCredentials（不伪装成密码错误），也不是
// ErrRateLimited（不是用户触发的锁定），且是哨兵
// ErrRateLimitStoreUnavailable 的 wrap。
func assertStoreError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("限流存储故障时应返回错误，got nil")
	}
	if errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("存储故障不得伪装成凭据错误，got %v", err)
	}
	if errors.Is(err, ErrRateLimited) {
		t.Fatalf("存储故障不得伪装成限流锁定，got %v", err)
	}
	if !errors.Is(err, ErrRateLimitStoreUnavailable) {
		t.Fatalf("存储故障应 wrap ErrRateLimitStoreUnavailable，got %v", err)
	}
}

// TestAuthenticateFailureStoreWriteError（P1-01）：recordFailure 任一
// 维度写入失败，Authenticate 必须返回非凭据的存储错误；故障恢复后
// 正常登录。正常写入路径一并覆盖。
func TestAuthenticateFailureStoreWriteError(t *testing.T) {
	t.Run("normal write", func(t *testing.T) {
		svc, db := setupFastService(t)
		if _, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("错密应为 ErrInvalidCredentials，got %v", err)
		}
		if got := failureRowCount(t, db, "ip:192.168.1.51"); got != 1 {
			t.Fatalf("IP 维度应落库 1 行，got %d", got)
		}
		if got := failureRowCount(t, db, "acct:admin"); got != 1 {
			t.Fatalf("账号维度应落库 1 行，got %d", got)
		}
	})

	cases := []struct {
		name    string
		trigger string
	}{
		{"ip dimension insert fails", `CREATE TRIGGER fail_ip_insert BEFORE INSERT ON login_failures
			WHEN NEW.key LIKE 'ip:%'
			BEGIN SELECT RAISE(ABORT, 'injected ip insert failure'); END`},
		{"account dimension insert fails", `CREATE TRIGGER fail_acct_insert BEFORE INSERT ON login_failures
			WHEN NEW.key LIKE 'acct:%'
			BEGIN SELECT RAISE(ABORT, 'injected acct insert failure'); END`},
		{"all inserts fail", `CREATE TRIGGER fail_all_insert BEFORE INSERT ON login_failures
			BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := setupFastService(t)
			execSQL(t, db, tc.trigger)

			// 错密：失败记录写不进去 → 存储错误，不得返回凭据错误。
			token, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51")
			assertStoreError(t, err)
			if token != "" {
				t.Fatal("存储故障时不得签发 token")
			}
			// 用户不存在（dummy bcrypt 路径）同样 fail-closed。
			_, _, err = svc.Authenticate("ghost", "whatever-123", "192.168.1.52")
			assertStoreError(t, err)

			// 故障恢复：删触发器后错密回凭据错误、正确密码正常登录。
			var trig string
			if err := db.QueryRow(
				`SELECT name FROM sqlite_master WHERE type='trigger' AND tbl_name='login_failures'`,
			).Scan(&trig); err != nil {
				t.Fatalf("find trigger: %v", err)
			}
			execSQL(t, db, `DROP TRIGGER `+trig)
			if _, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51"); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("恢复后错密应为 ErrInvalidCredentials，got %v", err)
			}
			if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
				t.Fatalf("恢复后正确登录应成功，got %v", err)
			}
		})
	}
}

// TestAuthenticateSuccessStoreDeleteError（P1-01 延伸）：成功登录后
// 清除失败记录写不进去时同样 fail-closed 返回存储错误、不签发
// token。否则 DB 只读期间错密回 503、正确密码回 200，等于给攻击者
// 一个区分密码对错的 oracle。恢复后正常登录。
func TestAuthenticateSuccessStoreDeleteError(t *testing.T) {
	svc, db := setupFastService(t)
	// 先种一条失败记录：DELETE 触发器逐行触发，无行可删时不报错，
	// 必须有真实行被删才会暴露清除失败。
	if _, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("种失败记录应为 ErrInvalidCredentials，got %v", err)
	}
	execSQL(t, db, `CREATE TRIGGER fail_delete BEFORE DELETE ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected delete failure'); END`)
	token, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51")
	assertStoreError(t, err)
	if token != "" {
		t.Fatal("清除失败记录出错时不得签发 token")
	}
	execSQL(t, db, `DROP TRIGGER fail_delete`)
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("恢复后正确登录应成功，got %v", err)
	}
}

// concurrentAuthenticate 并发跑 n 次 Authenticate（起跑栅栏对齐），
// 返回每次的错误（成功为 nil）。
func concurrentAuthenticate(svc *Service, n int, attempt func(i int) (user, pass, ip string)) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			user, pass, ip := attempt(i)
			<-start
			_, _, errs[i] = svc.Authenticate(user, pass, ip)
		}(i)
	}
	close(start)
	wg.Wait()
	return errs
}

func tallyErrors(errs []error) (ok, invalid, limited, other int) {
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrInvalidCredentials):
			invalid++
		case errors.Is(err, ErrRateLimited):
			limited++
		default:
			other++
		}
	}
	return
}

// TestAuthenticateConcurrentSameIPSameAccount（P1-02）：同 IP 同账号
// 50 并发错密，真正跑 bcrypt 并落库的失败不得超过 IP 阈值 8，
// 其余必须 ErrRateLimited——旧实现检查与记录之间无原子性，50 次
// 全部穿透。
func TestAuthenticateConcurrentSameIPSameAccount(t *testing.T) {
	svc, db := setupFastService(t)
	errs := concurrentAuthenticate(svc, 50, func(i int) (string, string, string) {
		return "admin", "wrong-password", "192.168.1.51"
	})
	ok, invalid, limited, other := tallyErrors(errs)
	if ok != 0 || other != 0 {
		t.Fatalf("不应有成功/其他错误：ok=%d invalid=%d limited=%d other=%d", ok, invalid, limited, other)
	}
	if invalid != loginFailureThreshold {
		t.Fatalf("实际失败尝试应恰为 IP 阈值 %d，got invalid=%d limited=%d", loginFailureThreshold, invalid, limited)
	}
	if limited != 50-loginFailureThreshold {
		t.Fatalf("其余应全部 ErrRateLimited，got %d", limited)
	}
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != loginFailureThreshold {
		t.Fatalf("IP 维度落库应为 %d，got %d", loginFailureThreshold, got)
	}
	if got := failureRowCount(t, db, "acct:admin"); got != loginFailureThreshold {
		t.Fatalf("账号维度落库应为 %d，got %d", loginFailureThreshold, got)
	}
	// 锁定后正确密码也被拒（既有语义）。
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("锁定后正确密码应 ErrRateLimited，got %v", err)
	}
}

// TestAuthenticateConcurrentSameIPManyAccounts（P1-02）：同 IP 多账号
// 并发错密，IP 维度阈值 8 封顶实际尝试。
func TestAuthenticateConcurrentSameIPManyAccounts(t *testing.T) {
	svc, db := setupFastService(t)
	errs := concurrentAuthenticate(svc, 50, func(i int) (string, string, string) {
		return fmt.Sprintf("ghost-%d", i), "wrong-password", "192.168.1.51"
	})
	ok, invalid, limited, other := tallyErrors(errs)
	if ok != 0 || other != 0 || invalid != loginFailureThreshold || limited != 50-loginFailureThreshold {
		t.Fatalf("同 IP 多账号应 invalid=%d limited=%d，got ok=%d invalid=%d limited=%d other=%d",
			loginFailureThreshold, 50-loginFailureThreshold, ok, invalid, limited, other)
	}
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != loginFailureThreshold {
		t.Fatalf("IP 维度落库应为 %d，got %d", loginFailureThreshold, got)
	}
}

// TestAuthenticateConcurrentSameAccountManyIPs（P1-02）：同账号多 IP
// 并发错密（分布式撞库），账号维度阈值 40 封顶实际尝试。
func TestAuthenticateConcurrentSameAccountManyIPs(t *testing.T) {
	svc, db := setupFastService(t)
	errs := concurrentAuthenticate(svc, 50, func(i int) (string, string, string) {
		return "admin", "wrong-password", fmt.Sprintf("10.7.0.%d", i+1)
	})
	ok, invalid, limited, other := tallyErrors(errs)
	if ok != 0 || other != 0 || invalid != accountFailureThreshold || limited != 50-accountFailureThreshold {
		t.Fatalf("同账号多 IP 应 invalid=%d limited=%d，got ok=%d invalid=%d limited=%d other=%d",
			accountFailureThreshold, 50-accountFailureThreshold, ok, invalid, limited, other)
	}
	if got := failureRowCount(t, db, "acct:admin"); got != accountFailureThreshold {
		t.Fatalf("账号维度落库应为 %d，got %d", accountFailureThreshold, got)
	}
}

// TestAuthenticateConcurrentMixedCorrectAndWrong（P1-02）：正确与错误
// 密码并发混合。预留语义：放行前无法区分对错，在途尝试一律占
// 阈值名额；但正确密码绝不能被判成凭据错误——要么成功，要么在
// 名额被占满时 ErrRateLimited（瞬时），窗口过期/名额释放后恢复。
func TestAuthenticateConcurrentMixedCorrectAndWrong(t *testing.T) {
	t.Run("within threshold all correct succeed", func(t *testing.T) {
		svc, _ := setupFastService(t)
		// 4 正确 + 4 错误 = 8，恰在 IP 阈值内：全部应被放行判定，
		// 正确密码全部成功、错误密码全部凭据错误。
		errs := concurrentAuthenticate(svc, 8, func(i int) (string, string, string) {
			if i%2 == 0 {
				return "admin", "old-password-123", "192.168.1.51"
			}
			return "admin", "wrong-password", "192.168.1.51"
		})
		ok, invalid, limited, other := tallyErrors(errs)
		if ok != 4 || invalid != 4 || limited != 0 || other != 0 {
			t.Fatalf("阈值内混合应 ok=4 invalid=4，got ok=%d invalid=%d limited=%d other=%d",
				ok, invalid, limited, other)
		}
	})

	t.Run("flood never misjudges correct password", func(t *testing.T) {
		svc, db := setupFastService(t)
		// 20 错误 + 5 正确同 IP 并发：正确密码只许成功或
		// ErrRateLimited，绝不许 ErrInvalidCredentials/存储错误；
		// 错误密码只许凭据错误或 ErrRateLimited。
		errs := concurrentAuthenticate(svc, 25, func(i int) (string, string, string) {
			if i%5 == 4 {
				return "admin", "old-password-123", "192.168.1.51"
			}
			return "admin", "wrong-password", "192.168.1.51"
		})
		for i, err := range errs {
			if i%5 == 4 {
				if err != nil && !errors.Is(err, ErrRateLimited) {
					t.Fatalf("正确密码第 %d 次不应被误判，got %v", i, err)
				}
			} else if !errors.Is(err, ErrInvalidCredentials) && !errors.Is(err, ErrRateLimited) {
				t.Fatalf("错误密码第 %d 次结果异常，got %v", i, err)
			}
		}
		// 窗口过期后正确密码恢复（改 failed_at 模拟）。
		execSQL(t, db, fmt.Sprintf(`UPDATE login_failures SET failed_at = %d`,
			time.Now().Add(-6*time.Minute).UnixMilli()))
		if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
			t.Fatalf("窗口过期后正确登录应成功，got %v", err)
		}
	})
}

// TestAuthenticateConcurrentStoreWriteErrorFailClosed（P1-01+P1-02）：
// 并发期间限流存储写失败，每次尝试都必须 fail-closed——被放行
// 判定的返回存储错误，名额被在途预留占满的返回 ErrRateLimited；
// 不许有任何一次拿到凭据判定（成功/凭据错误）。恢复后正常。
func TestAuthenticateConcurrentStoreWriteErrorFailClosed(t *testing.T) {
	svc, db := setupFastService(t)
	execSQL(t, db, `CREATE TRIGGER fail_all_insert BEFORE INSERT ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`)
	errs := concurrentAuthenticate(svc, 20, func(i int) (string, string, string) {
		return "admin", "wrong-password", "192.168.1.51"
	})
	storeErrs := 0
	for i, err := range errs {
		switch {
		case errors.Is(err, ErrRateLimitStoreUnavailable):
			storeErrs++
		case errors.Is(err, ErrRateLimited):
			// 在途预留占满名额时的 fail-closed 拒绝，同样不给
			// 凭据判定。
		default:
			t.Fatalf("第 %d 次并发尝试应为存储错误或限流，got %v", i, err)
		}
	}
	// 至少 IP 阈值个尝试被放行判定并暴露存储错误（出现限流
	// 意味着当时已有阈值个在途尝试，它们必然以存储错误结束）。
	if storeErrs < loginFailureThreshold {
		t.Fatalf("存储错误数应至少为 IP 阈值 %d，got %d", loginFailureThreshold, storeErrs)
	}
	if got := failureRowCount(t, db, "ip:192.168.1.51"); got != 0 {
		t.Fatalf("写入被拒时不应有落库记录，got %d", got)
	}
	execSQL(t, db, `DROP TRIGGER fail_all_insert`)
	if _, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("恢复后错密应为 ErrInvalidCredentials，got %v", err)
	}
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("恢复后正确登录应成功，got %v", err)
	}
}

// TestAuthenticateWindowExpiryAfterConcurrentLockout（P1-02）：并发
// 锁定后窗口过期（改 failed_at）恢复登录。
func TestAuthenticateWindowExpiryAfterConcurrentLockout(t *testing.T) {
	svc, db := setupFastService(t)
	_ = concurrentAuthenticate(svc, 50, func(i int) (string, string, string) {
		return "admin", "wrong-password", "192.168.1.51"
	})
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("锁定期间正确密码应 ErrRateLimited，got %v", err)
	}
	execSQL(t, db, fmt.Sprintf(`UPDATE login_failures SET failed_at = %d`,
		time.Now().Add(-6*time.Minute).UnixMilli()))
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("窗口过期后正确登录应成功，got %v", err)
	}
}

// TestRevokedTokenRejectedAfterRestart（P1-04）：登出撤销落库后，
// 用同一 DB 新建 Service（模拟重启）旧 token 仍被拒。
func TestRevokedTokenRejectedAfterRestart(t *testing.T) {
	svc, db := setupFastService(t)
	token, sess, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if err := svc.RevokeSession(sess.JTI, sess.Username, sess.ExpiresAt); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	restarted := NewService(db, testSecret, nil)
	if _, err := restarted.VerifyToken(token); !errors.Is(err, ErrRevokedToken) {
		t.Fatalf("重启后旧 token 应被拒（ErrRevokedToken），got %v", err)
	}
}

// TestReservationReleasedAndBounded（P1-02）：预留表有界且并发结束
// 即释放——大量不同账号/IP 的历史尝试不在预留表留痕，并发风暴
// 结束后预留表为空，正常用户不被残留名额锁住。
func TestReservationReleasedAndBounded(t *testing.T) {
	svc, db := setupFastService(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("old-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	// 60 个不同账号、不同 IP 顺序错密：每次都应拿到凭据判定，
	// 预留逐次释放、不累积。
	for i := 0; i < 60; i++ {
		user := fmt.Sprintf("user-%d", i)
		if _, err := db.Exec(
			`INSERT INTO users (id, username, password_hash, role) VALUES (?, ?, ?, 'admin')`,
			fmt.Sprintf("u-%d", i), user, string(hash),
		); err != nil {
			t.Fatalf("insert %s: %v", user, err)
		}
		ip := fmt.Sprintf("10.8.0.%d", i+1)
		if _, _, err := svc.Authenticate(user, "wrong-password", ip); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("第 %d 个不同账号错密应为 ErrInvalidCredentials，got %v", i, err)
		}
	}
	svc.mu.Lock()
	remaining := len(svc.inflight)
	svc.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("顺序尝试后预留表应为空，got %d 条", remaining)
	}

	// 并发风暴结束后同样为空，且新 IP 正确登录不受残留影响。
	_ = concurrentAuthenticate(svc, 50, func(i int) (string, string, string) {
		return "admin", "wrong-password", "192.168.1.51"
	})
	svc.mu.Lock()
	remaining = len(svc.inflight)
	svc.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("并发结束后预留表应为空，got %d 条", remaining)
	}
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.99"); err != nil {
		t.Fatalf("并发风暴后其他 IP 正确登录应成功，got %v", err)
	}
}
