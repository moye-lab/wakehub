package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
)

// --- 登录限流（双维度：IP + 账号，契约 §2.5）---
//
// 同一 IP 5 分钟内失败 ≥ 8 次、或同一账号 5 分钟内失败 ≥ 40 次即锁定（429；
// 账号阈值为何更高见 auth.go）；成功登录清除该 IP 与该账号的失败记录；5 分钟清理 ticker 定期删过期记录；
// 存储硬上限见 maxRateLimitKeys / maxRateLimitRows，超限时淘汰最旧记录
// （防内存/磁盘无限增长）。
//
// v0.4.4：默认后端改为 SQLite（login_failures 表，迁移 013），限流记录
// 跨重启保留——重启不再清零解锁。判定路径出错时 fail-closed，绝不因
// 存储故障放行暴力尝试。
//
// v0.4.4.1：并发原子预留 + 存储故障显式报错。旧流程是「查计数 →
// bcrypt → 记失败」三步无原子性，并发尝试可在记录落库前全部穿透
// 阈值；且 recordFailure 写入失败只记日志，调用方仍回凭据错误。
// 现在 reserveAttempt 在 s.mu 下按「持久化失败数 + 在途预留 <
// 阈值」放行并占名额，bcrypt 在锁外，finishFailure/finishSuccess
// 在同一临界区内落库并释放名额；存储读写任一失败返回
// ErrRateLimitStoreUnavailable 的 wrap 并记安全日志，不退回内存。
//
// v0.4.4.2：部分故障 oracle 关闭。只拒 INSERT、允许 DELETE 且无
// 已有失败记录时，错密落库失败回 503、对密清除成功（无行可删）
// 回 200，响应可区分密码对错且失败永不落库、限流永不触发；
// 对称的只拒 DELETE 亦然（401 vs 200）。reserveAttempt 放行前
// 在同一临界区内对实际 IP/账号 key 做可回滚写探针（事务内
// insert+delete 后 rollback，见 failureStore.Probe），任一方向
// 写不进去即在 bcrypt 判定前 fail-closed，对密错密一致 503。

// maxRateLimitRows 是 SQLite 后端的行数硬上限：每次失败写 ip/acct 两行，
// 上限与内存后端的 key 上限同量级（10000 行），超限淘汰最旧行。
// 分布式刷失败填满上限时淘汰最旧记录，与内存后端淘汰最旧 key 是
// 同一取舍：容量有界优先，窗口本身只有 5 分钟。
const maxRateLimitRows = maxRateLimitKeys

// failureStore 是登录失败记录的存储后端。
// 默认实现为 sqliteFailureStore（持久化）；memoryFailureStore 保留供
// 测试与无 DB 场景。调用方（Service）在方法内持 s.mu 调用后端；
// 后端方法返回 error，由调用方决定 fail-closed / 记日志策略，
// 后端本身不吞错误。
type failureStore interface {
	// Count 返回 key 在 cutoff 之后的新近失败次数。
	Count(key string, cutoff time.Time) (int, error)
	// Append 追加一次失败记录；容量满时淘汰最旧记录。
	Append(key string, now time.Time) error
	// Delete 删除 key 的全部记录。
	Delete(key string) error
	// Prune 删除全部过期记录，并把总量压回容量上限内。
	Prune(cutoff time.Time) error
	// Len 返回当前 key 数（容量检查用）。
	Len() (int, error)
	// Probe 验证 ipKey/acctKey 两个实际 key 当前可写（INSERT 与
	// DELETE 双向），不留任何记录、不计入失败数。登录放行前调用：
	// 任一方向写不进去都必须在密码判定前 fail-closed，否则部分
	// 故障（只拒 INSERT 或只拒 DELETE）会让对密/错密响应可区分，
	// 成为猜测 oracle。必须用实际 key 而非 dummy key——触发器/
	// 损坏可能只拒绝特定 key。调用方持 s.mu，与并发预留串行化。
	Probe(ipKey, acctKey string, now time.Time) error
}

// failureRecord 是一条 key（"ip:"+IP 或 "acct:"+用户名）的失败记录。
type failureRecord struct {
	times    []time.Time
	lastSeen time.Time
}

// memoryFailureStore 是 failureStore 的内存实现：重启后记录清空。
// 仅供测试与无 DB 时回落；生产默认走 sqliteFailureStore。
type memoryFailureStore struct {
	records map[string]*failureRecord
}

func newMemoryFailureStore() *memoryFailureStore {
	return &memoryFailureStore{records: make(map[string]*failureRecord)}
}

func (m *memoryFailureStore) Count(key string, cutoff time.Time) (int, error) {
	rec, ok := m.records[key]
	if !ok {
		return 0, nil
	}
	var recent []time.Time
	for _, t := range rec.times {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	rec.times = recent
	return len(recent), nil
}

func (m *memoryFailureStore) Append(key string, now time.Time) error {
	rec, ok := m.records[key]
	if !ok {
		if len(m.records) >= maxRateLimitKeys {
			m.evictOldest()
		}
		rec = &failureRecord{}
		m.records[key] = rec
	}
	rec.times = append(rec.times, now)
	rec.lastSeen = now
	return nil
}

// evictOldest 在达到容量上限时淘汰最旧的 key（lastSeen 最早）。
func (m *memoryFailureStore) evictOldest() {
	var oldestKey string
	var oldest time.Time
	for k, rec := range m.records {
		if oldestKey == "" || rec.lastSeen.Before(oldest) {
			oldestKey, oldest = k, rec.lastSeen
		}
	}
	if oldestKey != "" {
		delete(m.records, oldestKey)
	}
}

func (m *memoryFailureStore) Delete(key string) error {
	delete(m.records, key)
	return nil
}

func (m *memoryFailureStore) Prune(cutoff time.Time) error {
	for key, rec := range m.records {
		var recent []time.Time
		for _, t := range rec.times {
			if t.After(cutoff) {
				recent = append(recent, t)
			}
		}
		if len(recent) == 0 {
			delete(m.records, key)
		} else {
			rec.times = recent
		}
	}
	return nil
}

func (m *memoryFailureStore) Len() (int, error) {
	return len(m.records), nil
}

// Probe 内存后端无部分故障模式（写入不会单向失败），恒可写。
func (m *memoryFailureStore) Probe(ipKey, acctKey string, now time.Time) error {
	return nil
}

// sqliteFailureStore 是 failureStore 的 SQLite 实现（迁移 013 的
// login_failures 表）：一行一次失败，key 为 "ip:"+IP / "acct:"+用户名，
// failed_at 为 Unix 毫秒。记录跨重启保留，窗口语义与内存实现一致
// （严格晚于 cutoff 才计数）。
type sqliteFailureStore struct {
	db *sql.DB
	// mu 保护 rows/rowsKnown 缓存计数。Service 已持 s.mu 串行调用，
	// 这里再加一层是为后端被直接并发调用时计数不乱。
	mu sync.Mutex
	// rows 是表内行数的缓存，避免每次 Append 都全表 COUNT。
	// 首次 Append / 每次 Prune 时与真实行数对齐；本进程外写入
	// （另一 Service 实例同库）造成的偏差由 Prune 的 recount
	// 修正，容量上限至多在一个清理周期内被小幅突破。
	rows      int64
	rowsKnown bool
}

func newSQLiteFailureStore(db *sql.DB) *sqliteFailureStore {
	return &sqliteFailureStore{db: db}
}

func (s *sqliteFailureStore) Count(key string, cutoff time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(1) FROM login_failures WHERE key = ? AND failed_at > ?`,
		key, cutoff.UnixMilli(),
	).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (s *sqliteFailureStore) Append(key string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(
		`INSERT INTO login_failures (key, failed_at) VALUES (?, ?)`,
		key, now.UnixMilli(),
	); err != nil {
		return err
	}
	if s.rowsKnown {
		s.rows++
	} else if err := s.recountLocked(); err != nil {
		// 行已写入但计数对齐失败：上报错误（调用方记日志），
		// 下次 Append/Prune 会重新对齐，容量上限不因此失效。
		return err
	}
	if s.rows > maxRateLimitRows {
		if err := s.evictOldestLocked(s.rows - maxRateLimitRows); err != nil {
			// 淘汰失败时缓存计数已不可信，作废以便下次重新对齐。
			s.rowsKnown = false
			return err
		}
		s.rows = maxRateLimitRows
	}
	return nil
}

// evictOldestLocked 删除最旧的 excess 行（failed_at 升序、同毫秒按
// rowid 升序，即写入顺序）。调用方须持 s.mu。
func (s *sqliteFailureStore) evictOldestLocked(excess int64) error {
	_, err := s.db.Exec(
		`DELETE FROM login_failures WHERE rowid IN (
			SELECT rowid FROM login_failures
			ORDER BY failed_at ASC, rowid ASC LIMIT ?
		)`, excess)
	return err
}

// recountLocked 把缓存行数与真实行数对齐。调用方须持 s.mu。
func (s *sqliteFailureStore) recountLocked() error {
	var n int64
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM login_failures`).Scan(&n); err != nil {
		s.rowsKnown = false
		return err
	}
	s.rows = n
	s.rowsKnown = true
	return nil
}

func (s *sqliteFailureStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM login_failures WHERE key = ?`, key)
	if err != nil {
		return err
	}
	if s.rowsKnown {
		if n, err := res.RowsAffected(); err == nil {
			s.rows -= n
			if s.rows < 0 {
				s.rows = 0
			}
		} else {
			s.rowsKnown = false
		}
	}
	return nil
}

func (s *sqliteFailureStore) Prune(cutoff time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(
		`DELETE FROM login_failures WHERE failed_at <= ?`, cutoff.UnixMilli(),
	); err != nil {
		return err
	}
	// 顺带把缓存计数与真实行数对齐，并把总量压回上限内
	// （兜住本进程外写入造成的偏差）。
	if err := s.recountLocked(); err != nil {
		return err
	}
	if s.rows > maxRateLimitRows {
		if err := s.evictOldestLocked(s.rows - maxRateLimitRows); err != nil {
			s.rowsKnown = false
			return err
		}
		s.rows = maxRateLimitRows
	}
	return nil
}

func (s *sqliteFailureStore) Len() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(DISTINCT key) FROM login_failures`).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}

// Probe 在单个事务内对两个实际 key 各做一次 insert+delete 再
// rollback：验证与真实 Append/Delete 相同的表、key、时间戳写入
// 路径双向可写，且不留行、不动 rows 缓存、不计入失败数、不触发
// 容量淘汰。delete 按探针行 rowid 精确删除（触发器逐行触发，
// 与真实 DELETE WHERE key=? 同样暴露 DELETE 拒绝），绝不误删
// 已有失败记录。事务内只用 tx 操作——生产单连接池
// （MaxOpenConns(1)）下嵌套 s.db 查询会自锁等待。
//
// 写放大：每次放行尝试多一个小写事务（2 insert + 2 delete +
// rollback；WAL 下小事务 rollback 通常不追加 WAL 帧，只短暂持
// 写锁）。登录本就是低频且 bcrypt 在锁外，探针在 s.mu 临界区内
// 串行执行不改变并发语义；已被限流拒绝的尝试不探针（429 在
// 判定前返回、不泄露密码对错），洪泛时不额外放大。
func (s *sqliteFailureStore) Probe(ipKey, acctKey string, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for _, key := range []string{ipKey, acctKey} {
		res, err := tx.Exec(
			`INSERT INTO login_failures (key, failed_at) VALUES (?, ?)`,
			key, now.UnixMilli(),
		)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		rowID, err := res.LastInsertId()
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		if _, err := tx.Exec(
			`DELETE FROM login_failures WHERE rowid = ?`, rowID,
		); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	// 探针行已在事务内删除，即使 rollback 异常也不会残留记录；
	// rollback 出错仍按探针失败上报（fail-closed 方向一致）。
	return tx.Rollback()
}

// loginReservation 是一次已放行登录尝试的在途预留：放行时 IP 与
// 账号两个维度各占一个名额，尝试结束（finishFailure /
// finishSuccess / abortReservation）时释放。done 只在 s.mu 内读写，
// 保证名额恰好释放一次。
type loginReservation struct {
	ipKey   string
	acctKey string
	done    bool
}

// reserveAttempt 原子判定并预留一次登录尝试（v0.4.4.1）：在 s.mu
// 下读持久化失败数，IP/账号任一维度「持久化失败 + 在途预留」
// 已达阈值即 ErrRateLimited，否则两维度预留各 +1 后放行。
// bcrypt 判定在锁外进行，不全局串行化；并发尝试在判定完成前就
// 占住名额，无法穿透阈值。放行前无法区分密码对错，在途尝试一律
// 占名额——正确密码在名额占满时得 ErrRateLimited（瞬时，名额
// 随尝试结束释放），绝不被误判为凭据错误。
//
// 存储查询失败 fail-closed：返回 ErrRateLimitStoreUnavailable 的
// wrap 并记安全日志，不退回内存计数、不放行。
//
// v0.4.4.2：放行前在同一临界区内对实际双 key 做写探针
// （failures.Probe）。只拒 INSERT 或只拒 DELETE 的部分故障若
// 等到判定后才暴露，对密/错密响应不同即成 oracle；探针在
// bcrypt 前统一 fail-closed。探针失败不占预留名额，故障恢复
// 后下一次尝试探针即通过、无永久锁死（无 unhealthy 粘性状态）。
// 已达阈值的尝试先回 ErrRateLimited 不探针：429 在判定前返回、
// 不区分密码对错，且洪泛时不做无谓写事务。
func (s *Service) reserveAttempt(ip, username string) (*loginReservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ipKey, acctKey := "ip:"+ip, "acct:"+username
	cutoff := time.Now().Add(-loginFailureWindow)
	ipCount, err := s.failures.Count(ipKey, cutoff)
	if err != nil {
		log.Printf("[Auth] 登录限流查询失败（IP 维度），fail-closed 拒绝登录: %v", err)
		return nil, fmt.Errorf("%w: %w", ErrRateLimitStoreUnavailable, err)
	}
	acctCount, err := s.failures.Count(acctKey, cutoff)
	if err != nil {
		log.Printf("[Auth] 登录限流查询失败（账号维度），fail-closed 拒绝登录: %v", err)
		return nil, fmt.Errorf("%w: %w", ErrRateLimitStoreUnavailable, err)
	}
	if ipCount+s.inflight[ipKey] >= loginFailureThreshold ||
		acctCount+s.inflight[acctKey] >= accountFailureThreshold {
		return nil, ErrRateLimited
	}
	if err := s.failures.Probe(ipKey, acctKey, time.Now()); err != nil {
		log.Printf("[Auth] 登录限流写探针失败，fail-closed 拒绝登录: %v", err)
		return nil, fmt.Errorf("%w: %w", ErrRateLimitStoreUnavailable, err)
	}
	if s.inflight == nil {
		s.inflight = make(map[string]int)
	}
	s.inflight[ipKey]++
	s.inflight[acctKey]++
	return &loginReservation{ipKey: ipKey, acctKey: acctKey}, nil
}

// releaseLocked 释放预留名额，计数归零即删条目（预留表大小只与
// 当前并发尝试数相关）。调用方须持 s.mu。
func (s *Service) releaseLocked(res *loginReservation) {
	if res.done {
		return
	}
	res.done = true
	for _, key := range []string{res.ipKey, res.acctKey} {
		if s.inflight[key] <= 1 {
			delete(s.inflight, key)
		} else {
			s.inflight[key]--
		}
	}
}

// appendFailuresLocked 把一次失败写入 IP 与账号两个维度。两个维度
// 都尝试写入，一个失败不跳过另一个；任一失败记安全日志并返回
// ErrRateLimitStoreUnavailable 的 wrap。调用方须持 s.mu。
func (s *Service) appendFailuresLocked(ipKey, acctKey string) error {
	now := time.Now()
	var errs []error
	if err := s.failures.Append(ipKey, now); err != nil {
		log.Printf("[Auth] 记录登录失败出错（IP 维度），fail-closed: %v", err)
		errs = append(errs, err)
	}
	if err := s.failures.Append(acctKey, now); err != nil {
		log.Printf("[Auth] 记录登录失败出错（账号维度），fail-closed: %v", err)
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrRateLimitStoreUnavailable, errors.Join(errs...))
	}
	return nil
}

// deleteFailuresLocked 清除 IP 与账号两个维度的失败记录，语义同
// appendFailuresLocked。调用方须持 s.mu。
func (s *Service) deleteFailuresLocked(ipKey, acctKey string) error {
	var errs []error
	if err := s.failures.Delete(ipKey); err != nil {
		log.Printf("[Auth] 清除登录失败记录出错（IP 维度），fail-closed: %v", err)
		errs = append(errs, err)
	}
	if err := s.failures.Delete(acctKey); err != nil {
		log.Printf("[Auth] 清除登录失败记录出错（账号维度），fail-closed: %v", err)
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrRateLimitStoreUnavailable, errors.Join(errs...))
	}
	return nil
}

// finishFailure 结束一次失败尝试：同一临界区内落库失败记录并
// 释放预留（不留「已落库但名额未释」的双计窗口，也不在落库前
// 释名额给并发尝试穿透）。落库失败返回存储错误，预留照常释放——
// 故障恢复后正常用户不被永久锁住。
func (s *Service) finishFailure(res *loginReservation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.releaseLocked(res)
	return s.appendFailuresLocked(res.ipKey, res.acctKey)
}

// finishSuccess 结束一次成功尝试：同一临界区内清除双维度失败
// 记录并释放预留。清除失败返回存储错误且调用方不签发 token：
// 否则 DB 只读期间错密回存储错误、正确密码回成功，等于给攻击者
// 一个区分密码对错的 oracle；fail-closed 方向一致，恢复后重试
// 即可。v0.4.4.2 起放行前写探针已在判定前拦截既存的部分故障，
// 这里的检查保留为纵深防御（探针后、判定期间新发生的故障）。
func (s *Service) finishSuccess(res *loginReservation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.releaseLocked(res)
	return s.deleteFailuresLocked(res.ipKey, res.acctKey)
}

// abortReservation 中止一次未完成判定的尝试（内部错误）：只释放
// 预留，不记失败。
func (s *Service) abortReservation(res *loginReservation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseLocked(res)
}

// isRateLimited 判断 IP 或账号当前是否处于锁定状态（含在途预留）。
// 存储出错时 fail-closed 视为已限流。Authenticate 的放行判定走
// reserveAttempt（需区分存储故障与真锁定）；本函数保留给状态
// 查询与测试。
func (s *Service) isRateLimited(ip, username string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-loginFailureWindow)
	ipKey, acctKey := "ip:"+ip, "acct:"+username
	ipCount, err := s.failures.Count(ipKey, cutoff)
	if err != nil {
		log.Printf("[Auth] 登录限流查询失败（IP 维度），fail-closed 视为限流: %v", err)
		return true
	}
	if ipCount+s.inflight[ipKey] >= loginFailureThreshold {
		return true
	}
	acctCount, err := s.failures.Count(acctKey, cutoff)
	if err != nil {
		log.Printf("[Auth] 登录限流查询失败（账号维度），fail-closed 视为限流: %v", err)
		return true
	}
	return acctCount+s.inflight[acctKey] >= accountFailureThreshold
}

// recordFailure 记一次登录失败（IP 与账号双维度），返回存储错误。
// Authenticate 路径走 finishFailure（落库与释放预留同临界区）；
// 本函数供无预留的直接记录（测试与状态维护）使用，错误语义一致：
// 任一维度写入失败返回 ErrRateLimitStoreUnavailable 的 wrap。
func (s *Service) recordFailure(ip, username string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendFailuresLocked("ip:"+ip, "acct:"+username)
}

// recordSuccess 清除该 IP 与该账号的失败记录，返回存储错误。
// Authenticate 路径走 finishSuccess；本函数供无预留的直接清除使用。
func (s *Service) recordSuccess(ip, username string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteFailuresLocked("ip:"+ip, "acct:"+username)
}

// pruneFailures 删除全部过期的失败记录（定期清理，5 分钟 ticker 驱动）。
func (s *Service) pruneFailures(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failures.Prune(now.Add(-loginFailureWindow)); err != nil {
		log.Printf("[Auth] 清理过期登录失败记录出错: %v", err)
	}
}
