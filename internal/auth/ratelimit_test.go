package auth

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestMemoryFailureStore 覆盖内存存储后端：计数含过期丢弃、
// 删除、定期清理、容量上限淘汰最旧 key。
func TestMemoryFailureStore(t *testing.T) {
	now := time.Now()
	cutoff := now.Add(-loginFailureWindow)
	s := newMemoryFailureStore()

	mustAppend := func(key string, at time.Time) {
		t.Helper()
		if err := s.Append(key, at); err != nil {
			t.Fatalf("Append(%q): %v", key, err)
		}
	}
	mustCount := func(key string) int {
		t.Helper()
		n, err := s.Count(key, cutoff)
		if err != nil {
			t.Fatalf("Count(%q): %v", key, err)
		}
		return n
	}

	// Append + Count：窗口内 3 次，窗口外 1 次不计。
	mustAppend("ip:192.168.1.1", now.Add(-6*time.Minute))
	mustAppend("ip:192.168.1.1", now.Add(-4*time.Minute))
	mustAppend("ip:192.168.1.1", now.Add(-2*time.Minute))
	mustAppend("ip:192.168.1.1", now)
	if got := mustCount("ip:192.168.1.1"); got != 3 {
		t.Fatalf("Count 应为 3（窗口外那次丢弃），got %d", got)
	}
	if got := mustCount("ip:9.9.9.9"); got != 0 {
		t.Fatalf("不存在的 key 应为 0，got %d", got)
	}

	// Delete：删后计数归零。
	if err := s.Delete("ip:192.168.1.1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := mustCount("ip:192.168.1.1"); got != 0 {
		t.Fatalf("Delete 后应为 0，got %d", got)
	}

	// Prune：只剩过期记录的 key 整个删掉，有新近记录的 key 保留。
	mustAppend("ip:192.168.1.2", now.Add(-6*time.Minute))
	mustAppend("ip:192.168.1.3", now.Add(-1*time.Minute))
	if err := s.Prune(cutoff); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got, err := s.Len(); err != nil || got != 1 {
		t.Fatalf("Prune 后应只剩 1 个 key，got %d err %v", got, err)
	}
	if got := mustCount("ip:192.168.1.3"); got != 1 {
		t.Fatalf("保留的 key 计数应为 1，got %d", got)
	}

	// 容量上限：写满后追加，淘汰最旧的 key，总数不增长且新 key 存在
	//（各 key 的 lastSeen 相同，淘汰哪一个旧 key 不确定，只断言不变量）。
	full := newMemoryFailureStore()
	for i := 0; i < maxRateLimitKeys; i++ {
		if err := full.Append(fmt.Sprintf("k%d", i), now); err != nil {
			t.Fatalf("Append k%d: %v", i, err)
		}
	}
	if err := full.Append("k-new", now); err != nil {
		t.Fatalf("Append k-new: %v", err)
	}
	if got, err := full.Len(); err != nil || got != maxRateLimitKeys {
		t.Fatalf("超限追加后总数应仍为 %d，got %d err %v", maxRateLimitKeys, got, err)
	}
	if got, err := full.Count("k-new", cutoff); err != nil || got != 1 {
		t.Fatalf("新 key 应被记录，got %d err %v", got, err)
	}
}

// TestSQLiteFailureStore 覆盖 SQLite 后端基本语义：窗口计数、删除、
// 过期清理、行数上限淘汰（Append 路径与 Prune 兜底路径）。
func TestSQLiteFailureStore(t *testing.T) {
	db := setupTestDB(t)
	s := newSQLiteFailureStore(db)
	now := time.Now()
	cutoff := now.Add(-loginFailureWindow)

	for _, at := range []time.Time{
		now.Add(-6 * time.Minute), now.Add(-4 * time.Minute),
		now.Add(-2 * time.Minute), now,
	} {
		if err := s.Append("ip:192.168.1.1", at); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if got, err := s.Count("ip:192.168.1.1", cutoff); err != nil || got != 3 {
		t.Fatalf("Count 应为 3（窗口外不计），got %d err %v", got, err)
	}
	if err := s.Delete("ip:192.168.1.1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got, err := s.Count("ip:192.168.1.1", cutoff); err != nil || got != 0 {
		t.Fatalf("Delete 后应为 0，got %d err %v", got, err)
	}

	// Prune 删过期、留新近。
	if err := s.Append("ip:192.168.1.2", now.Add(-6*time.Minute)); err != nil {
		t.Fatalf("Append old: %v", err)
	}
	if err := s.Append("ip:192.168.1.3", now.Add(-time.Minute)); err != nil {
		t.Fatalf("Append recent: %v", err)
	}
	if err := s.Prune(cutoff); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got, err := s.Len(); err != nil || got != 1 {
		t.Fatalf("Prune 后应只剩 1 个 key，got %d err %v", got, err)
	}

	// 行数上限（Append 路径）：SQL 预填至上限，再 Append 一条，
	// 总行数不超上限、最旧行被淘汰、新行在。
	if _, err := db.Exec(`DELETE FROM login_failures`); err != nil {
		t.Fatalf("clear: %v", err)
	}
	prefill := func(n int, base time.Time) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		stmt, err := tx.Prepare(`INSERT INTO login_failures (key, failed_at) VALUES (?, ?)`)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		for i := 0; i < n; i++ {
			if _, err := stmt.Exec(fmt.Sprintf("ip:10.0.%d.%d", i/256, i%256),
				base.Add(time.Duration(i)*time.Millisecond).UnixMilli()); err != nil {
				t.Fatalf("prefill %d: %v", i, err)
			}
		}
		if err := stmt.Close(); err != nil {
			t.Fatalf("stmt close: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit: %v", err)
		}
	}
	rowCount := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT COUNT(1) FROM login_failures`).Scan(&n); err != nil {
			t.Fatalf("row count: %v", err)
		}
		return n
	}
	// 新 store 计数未对齐，首次 Append 应先 recount 再淘汰。
	s2 := newSQLiteFailureStore(db)
	prefill(maxRateLimitRows, now.Add(-time.Minute))
	if err := s2.Append("ip:203.0.113.9", now); err != nil {
		t.Fatalf("Append over cap: %v", err)
	}
	if got := rowCount(); got != maxRateLimitRows {
		t.Fatalf("超限 Append 后行数应为上限 %d，got %d", maxRateLimitRows, got)
	}
	if got, err := s2.Count("ip:203.0.113.9", cutoff); err != nil || got != 1 {
		t.Fatalf("新行应被记录，got %d err %v", got, err)
	}
	if got, err := s2.Count("ip:10.0.0.0", cutoff); err != nil || got != 0 {
		t.Fatalf("最旧行应被淘汰，got %d err %v", got, err)
	}

	// 行数上限（Prune 兜底）：外部写入把行数顶过上限后，Prune 压回。
	prefill(500, now)
	if got := rowCount(); got != maxRateLimitRows+500 {
		t.Fatalf("预填后行数应为 %d，got %d", maxRateLimitRows+500, got)
	}
	if err := s2.Prune(cutoff); err != nil {
		t.Fatalf("Prune over cap: %v", err)
	}
	if got := rowCount(); got != maxRateLimitRows {
		t.Fatalf("Prune 后行数应压回上限 %d，got %d", maxRateLimitRows, got)
	}
}

// TestRateLimitPersistedAcrossRestart：达阈值触发限流后，用同一 DB
// 重建 Service（模拟服务重启）仍限流；窗口过期（改 failed_at）后恢复。
func TestRateLimitPersistedAcrossRestart(t *testing.T) {
	db := setupTestDB(t)
	svc := NewService(db, testSecret, nil)
	if err := svc.EnsureAdmin("admin", "old-password-123"); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	// 默认后端必须是 SQLite 持久化实现。
	if _, ok := svc.failures.(*sqliteFailureStore); !ok {
		t.Fatalf("默认失败存储应为 sqliteFailureStore，got %T", svc.failures)
	}

	for i := 0; i < loginFailureThreshold-1; i++ {
		svc.recordFailure("192.168.1.51", "admin")
	}
	if svc.isRateLimited("192.168.1.51", "admin") {
		t.Fatal("未达阈值不应限流")
	}
	svc.recordFailure("192.168.1.51", "admin")
	if !svc.isRateLimited("192.168.1.51", "admin") {
		t.Fatal("达到 IP 阈值应限流")
	}

	// 模拟重启：同 DB 新建 Service，限流记录仍在。
	restarted := NewService(db, testSecret, nil)
	if !restarted.isRateLimited("192.168.1.51", "admin") {
		t.Fatal("重启后窗口内仍应限流（持久化）")
	}
	if _, _, err := restarted.Authenticate("admin", "old-password-123", "192.168.1.51"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("重启后锁定期间正确密码也应被拒，got %v", err)
	}
	// 其他 IP 不受 IP 维度连带（账号未达 40 次阈值）。
	if _, _, err := restarted.Authenticate("admin", "old-password-123", "192.168.1.99"); err != nil {
		t.Fatalf("其他 IP 正确登录不应受影响，got %v", err)
	}

	// 窗口过期恢复：把失败时间改到 6 分钟前（注意上面成功登录已
	// 清掉 acct:admin 记录，这里重新记满再改时间）。
	for i := 0; i < loginFailureThreshold; i++ {
		restarted.recordFailure("192.168.1.52", "admin")
	}
	if !restarted.isRateLimited("192.168.1.52", "admin") {
		t.Fatal("重新记满后应限流")
	}
	if _, err := db.Exec(`UPDATE login_failures SET failed_at = ?`,
		time.Now().Add(-6*time.Minute).UnixMilli()); err != nil {
		t.Fatalf("age failures: %v", err)
	}
	if restarted.isRateLimited("192.168.1.52", "admin") {
		t.Fatal("窗口过期后应恢复")
	}
	if _, _, err := restarted.Authenticate("admin", "old-password-123", "192.168.1.52"); err != nil {
		t.Fatalf("窗口过期后正确登录应成功，got %v", err)
	}
	// pruneFailures 把过期行真正删掉。
	restarted.pruneFailures(time.Now())
	var rows int
	if err := db.QueryRow(`SELECT COUNT(1) FROM login_failures`).Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 0 {
		t.Fatalf("清理后过期行应全删，got %d", rows)
	}
}

// TestRateLimitConcurrentRecordFailure：50 并发记录失败不丢计数。
func TestRateLimitConcurrentRecordFailure(t *testing.T) {
	svc := setupService(t)
	const n = 50
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.recordFailure("192.168.1.51", "admin")
		}()
	}
	wg.Wait()
	cutoff := time.Now().Add(-loginFailureWindow)
	if got, err := svc.failures.Count("ip:192.168.1.51", cutoff); err != nil || got != n {
		t.Fatalf("并发记录后 IP 计数应为 %d，got %d err %v", n, got, err)
	}
	if got, err := svc.failures.Count("acct:admin", cutoff); err != nil || got != n {
		t.Fatalf("并发记录后账号计数应为 %d，got %d err %v", n, got, err)
	}
	if !svc.isRateLimited("192.168.1.51", "admin") {
		t.Fatal("并发记满后应限流")
	}
}

// TestRateLimitFailClosedOnDBError：限流表被删 / DB 关闭时判定
// fail-closed。v0.4.4.1 起 Authenticate 区分存储故障与真锁定：
// 返回 ErrRateLimitStoreUnavailable（handler 回 503），不再伪装
// ErrRateLimited；isRateLimited 状态查询仍 fail-closed 为 true。
// 记录/清除返回存储错误，不 panic。
func TestRateLimitFailClosedOnDBError(t *testing.T) {
	t.Run("table dropped", func(t *testing.T) {
		db := setupTestDB(t)
		svc := NewService(db, testSecret, nil)
		if err := svc.EnsureAdmin("admin", "old-password-123"); err != nil {
			t.Fatalf("EnsureAdmin: %v", err)
		}
		if _, err := db.Exec(`DROP TABLE login_failures`); err != nil {
			t.Fatalf("drop table: %v", err)
		}
		if !svc.isRateLimited("192.168.1.51", "admin") {
			t.Fatal("限流表缺失时应 fail-closed 视为限流")
		}
		if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); !errors.Is(err, ErrRateLimitStoreUnavailable) {
			t.Fatalf("DB 异常时正确密码也应被存储错误拒绝，got %v", err)
		}
		if err := svc.recordFailure("192.168.1.51", "admin"); !errors.Is(err, ErrRateLimitStoreUnavailable) {
			t.Fatalf("recordFailure 应返回存储错误，got %v", err)
		}
		if err := svc.recordSuccess("192.168.1.51", "admin"); !errors.Is(err, ErrRateLimitStoreUnavailable) {
			t.Fatalf("recordSuccess 应返回存储错误，got %v", err)
		}
		svc.pruneFailures(time.Now())
	})

	t.Run("db closed", func(t *testing.T) {
		db := setupTestDB(t)
		svc := NewService(db, testSecret, nil)
		if err := db.Close(); err != nil {
			t.Fatalf("close db: %v", err)
		}
		if !svc.isRateLimited("192.168.1.51", "admin") {
			t.Fatal("DB 关闭时应 fail-closed 视为限流")
		}
		if err := svc.recordFailure("192.168.1.51", "admin"); !errors.Is(err, ErrRateLimitStoreUnavailable) {
			t.Fatalf("recordFailure 应返回存储错误，got %v", err)
		}
	})
}

// TestRateLimitNormalLoginUnaffected：正常登录不受持久化限流影响；
// 少量失败后成功登录清零计数。
func TestRateLimitNormalLoginUnaffected(t *testing.T) {
	svc := setupService(t)
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("正常登录应成功，got %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, _, err := svc.Authenticate("admin", "wrong-password", "192.168.1.51"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("第 %d 次错密应为 ErrInvalidCredentials，got %v", i+1, err)
		}
	}
	if _, _, err := svc.Authenticate("admin", "old-password-123", "192.168.1.51"); err != nil {
		t.Fatalf("未达阈值时正确登录应成功，got %v", err)
	}
	cutoff := time.Now().Add(-loginFailureWindow)
	if got, err := svc.failures.Count("ip:192.168.1.51", cutoff); err != nil || got != 0 {
		t.Fatalf("成功登录后 IP 失败计数应清零，got %d err %v", got, err)
	}
	if got, err := svc.failures.Count("acct:admin", cutoff); err != nil || got != 0 {
		t.Fatalf("成功登录后账号失败计数应清零，got %d err %v", got, err)
	}
}
