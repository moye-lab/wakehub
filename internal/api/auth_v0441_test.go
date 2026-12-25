package api

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wakehub/wakehub/internal/agent"
	"github.com/wakehub/wakehub/internal/audit"
	"github.com/wakehub/wakehub/internal/auth"
	"github.com/wakehub/wakehub/internal/config"
	"github.com/wakehub/wakehub/internal/device"
	"github.com/wakehub/wakehub/internal/scheduler"
	"github.com/wakehub/wakehub/internal/terminal"
	_ "modernc.org/sqlite"
)

// v0.4.4.1 回归测试（handler 层）：P1-01 登录限流存储故障回 503
// 不伪装 401；P1-04 登出撤销失败回 500、不清 Cookie、先关 JTI
// 终端、审计区分。故障注入用 SQLite 触发器 RAISE(ABORT)。

// setupAuthTestServer 与 setupTestServer 相同装配，但额外暴露
// *Server 与 *sql.DB，供触发器注入、终端登记与审计查询。
func setupAuthTestServer(t *testing.T) (http.Handler, *Server, *sql.DB, *auth.Service) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	db.SetMaxOpenConns(1)
	for _, f := range []string{"../../migrations/001_init.sql", "../../migrations/002_auth.sql", "../../migrations/003_agent.sql", "../../migrations/004_runs.sql", "../../migrations/005_indexes.sql", "../../migrations/006_ssh_sleep.sql", "../../migrations/007_ssh_windows.sql", "../../migrations/008_network_identity.sql", "../../migrations/009_rename_seeded_networks.sql", "../../migrations/010_ssh_use_sudo.sql", "../../migrations/011_network_cidr_unique.sql", "../../migrations/012_task_runs_keep_history.sql", "../../migrations/013_login_failures.sql"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if _, err := db.Exec(string(b)); err != nil {
			t.Fatalf("apply %s: %v", f, err)
		}
	}
	t.Cleanup(func() { db.Close() })

	cfg := config.ServerConfig{
		ListenAddr:       ":8080",
		SecretKey:        testSecret,
		EnrollToken:      testEnrollToken,
		WSAllowedOrigins: []string{"https://allowed.example.com"},
	}
	authSvc := auth.NewService(db, cfg.SecretKey, nil)
	if err := authSvc.EnsureAdmin("admin", testAdminPass); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	repo := device.NewRepository(db)
	hub := agent.NewHub(repo)
	sched := scheduler.NewEngine(repo, hub)
	srv := NewServer(cfg, repo, authSvc, hub, sched, audit.NewLogger(db))
	return srv.Handler(), srv, db, authSvc
}

func execTestSQL(t *testing.T, db *sql.DB, stmt string) {
	t.Helper()
	if _, err := db.Exec(stmt); err != nil {
		t.Fatalf("exec %q: %v", stmt, err)
	}
}

// auditActions 返回全部审计 (action, detail)，按写入顺序。
func auditActions(t *testing.T, db *sql.DB) [][2]string {
	t.Helper()
	rows, err := db.Query(`SELECT action, detail FROM audit_logs ORDER BY rowid ASC`)
	if err != nil {
		t.Fatalf("query audit: %v", err)
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var action, detail string
		if err := rows.Scan(&action, &detail); err != nil {
			t.Fatalf("scan audit: %v", err)
		}
		out = append(out, [2]string{action, detail})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("audit rows: %v", err)
	}
	return out
}

func countAudit(actions [][2]string, want string) int {
	n := 0
	for _, a := range actions {
		if a[0] == want {
			n++
		}
	}
	return n
}

func doLogout(handler http.Handler, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.RemoteAddr = "192.168.1.51:64692"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestLoginFailureStoreUnavailableReturns503（P1-01）：限流失败记录
// 写不进去时错密登录回 503（不伪装 401 凭据错误），审计 detail
// 与凭据错误区分；故障恢复后错密回 401、正确密码回 200。
func TestLoginFailureStoreUnavailableReturns503(t *testing.T) {
	handler, _, db, _ := setupAuthTestServer(t)
	execTestSQL(t, db, `CREATE TRIGGER fail_login_failure_insert BEFORE INSERT ON login_failures
		BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`)

	rec := doLogin(t, handler, "admin", "wrong-password")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("限流存储故障时登录应回 503，got %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["message"] == "用户名或密码错误" {
		t.Fatalf("503 不得伪装成凭据错误文案，got %v", body["message"])
	}
	if data, ok := body["data"].(map[string]any); !ok || data["code"] != "rate_limit_store_unavailable" {
		t.Fatalf("503 响应 data 应含 code=rate_limit_store_unavailable，got %v", body["data"])
	}
	actions := auditActions(t, db)
	if countAudit(actions, "login_failed") != 1 {
		t.Fatalf("应记一条 login_failed 审计，got %v", actions)
	}
	for _, a := range actions {
		if a[0] == "login_failed" && !strings.Contains(a[1], "限流存储") {
			t.Fatalf("审计 detail 应区分存储故障，got %q", a[1])
		}
	}

	execTestSQL(t, db, `DROP TRIGGER fail_login_failure_insert`)
	if rec := doLogin(t, handler, "admin", "wrong-password"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("恢复后错密应回 401，got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doLogin(t, handler, "admin", testAdminPass); rec.Code != http.StatusOK {
		t.Fatalf("恢复后正确登录应回 200，got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestLoginInternalErrorNotDisguisedAs401（P1-01 延伸）：Authenticate
// 的其他内部错误（如 users 表不可用）回 500，不伪装 401；审计
// detail 与凭据错误区分，响应不外泄内部错误原文。
func TestLoginInternalErrorNotDisguisedAs401(t *testing.T) {
	handler, _, db, _ := setupAuthTestServer(t)
	execTestSQL(t, db, `DROP TABLE users`)
	rec := doLogin(t, handler, "admin", testAdminPass)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("内部错误应回 500，got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "no such table") {
		t.Fatalf("500 响应不得外泄内部错误原文：%s", rec.Body.String())
	}
	actions := auditActions(t, db)
	found := false
	for _, a := range actions {
		if a[0] == "login_failed" && a[1] != "用户名或密码错误" {
			found = true
		}
	}
	if !found {
		t.Fatalf("审计应区分内部错误与凭据错误，got %v", actions)
	}
}

// TestLogoutRevokeFailureReturns500（P1-04）：撤销表写不进去时登出
// 必须回 500 明确错误、先关 JTI 终端、不清 Cookie（让用户重试，
// 避免误以为已登出）、审计记 auth_logout_failed；恢复后重试登出
// 成功，旧 token 在新 Service（模拟重启）下仍被拒。
func TestLogoutRevokeFailureReturns500(t *testing.T) {
	handler, srv, db, authSvc := setupAuthTestServer(t)
	cookie := loginCookie(t, handler)
	sess, err := authSvc.VerifyToken(cookie.Value)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}

	// 登记一个属于该 JTI 的终端会话（nil WS，OnClose 可观测）。
	var terminalClosed atomic.Bool
	term := terminal.NewSession(terminal.Options{
		Username: sess.Username,
		JTI:      sess.JTI,
		DeviceID: "device-1",
		OnClose: func(reason string, _ time.Duration) {
			terminalClosed.Store(true)
		},
	})
	if !srv.terminals.Add(term) {
		t.Fatal("登记终端会话失败")
	}
	defer srv.terminals.Remove(term.ID())

	execTestSQL(t, db, `CREATE TRIGGER fail_revoke_insert BEFORE INSERT ON revoked_tokens
		BEGIN SELECT RAISE(ABORT, 'injected revoke failure'); END`)

	rec := doLogout(handler, cookie)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("撤销失败时登出应回 500，got %d: %s", rec.Code, rec.Body.String())
	}
	if sc := rec.Header().Get("Set-Cookie"); strings.Contains(sc, "Max-Age=0") {
		t.Fatalf("撤销失败时不得清 Cookie（须让用户重试），got %q", sc)
	}
	if !terminalClosed.Load() {
		t.Fatal("撤销失败时 JTI 终端也必须先关（立即）")
	}
	actions := auditActions(t, db)
	if countAudit(actions, "auth_logout_failed") != 1 {
		t.Fatalf("应记一条 auth_logout_failed 审计，got %v", actions)
	}
	if countAudit(actions, "auth_logout") != 0 {
		t.Fatalf("撤销失败不得记 auth_logout 成功审计，got %v", actions)
	}
	// 诚实状态：撤销未落库，token 此刻仍有效——所以更不能清
	// Cookie 假装登出成功。
	if _, err := authSvc.VerifyToken(cookie.Value); err != nil {
		t.Fatalf("撤销未落库时 token 应仍有效，got %v", err)
	}

	// 故障恢复后重试：登出成功、清 Cookie、旧 Cookie 失效。
	execTestSQL(t, db, `DROP TRIGGER fail_revoke_insert`)
	rec = doLogout(handler, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("恢复后重试登出应回 200，got %d: %s", rec.Code, rec.Body.String())
	}
	if sc := rec.Header().Get("Set-Cookie"); !strings.Contains(sc, "Max-Age=0") {
		t.Fatalf("登出成功应清 Cookie，got %q", sc)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard", nil)
	req.AddCookie(cookie)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("登出后旧 Cookie 应失效，got %d", rec2.Code)
	}
	// 重启后旧 token 仍被拒。
	restarted := auth.NewService(db, testSecret, nil)
	if _, err := restarted.VerifyToken(cookie.Value); !errors.Is(err, auth.ErrRevokedToken) {
		t.Fatalf("重启后旧 token 应被拒，got %v", err)
	}
	if countAudit(auditActions(t, db), "auth_logout") != 1 {
		t.Fatal("重试成功后应记一条 auth_logout 审计")
	}
}

// TestLogoutClosesOnlyOwnJTITerminals（P1-04）：正常登出只关本次
// 登录（JTI）的终端，其他登录会话的终端与 Cookie 不受影响。
func TestLogoutClosesOnlyOwnJTITerminals(t *testing.T) {
	handler, srv, _, authSvc := setupAuthTestServer(t)
	cookie1 := loginCookie(t, handler)
	cookie2 := loginCookie(t, handler)
	sess1, err := authSvc.VerifyToken(cookie1.Value)
	if err != nil {
		t.Fatalf("VerifyToken 1: %v", err)
	}
	sess2, err := authSvc.VerifyToken(cookie2.Value)
	if err != nil {
		t.Fatalf("VerifyToken 2: %v", err)
	}
	if sess1.JTI == sess2.JTI {
		t.Fatal("两次登录应有不同 JTI")
	}
	var closed1, closed2 atomic.Bool
	term1 := terminal.NewSession(terminal.Options{
		Username: sess1.Username, JTI: sess1.JTI, DeviceID: "device-1",
		OnClose: func(string, time.Duration) { closed1.Store(true) },
	})
	term2 := terminal.NewSession(terminal.Options{
		Username: sess2.Username, JTI: sess2.JTI, DeviceID: "device-1",
		OnClose: func(string, time.Duration) { closed2.Store(true) },
	})
	if !srv.terminals.Add(term1) || !srv.terminals.Add(term2) {
		t.Fatal("登记终端会话失败")
	}
	defer srv.terminals.Remove(term1.ID())
	defer srv.terminals.Remove(term2.ID())

	if rec := doLogout(handler, cookie1); rec.Code != http.StatusOK {
		t.Fatalf("登出应回 200，got %d: %s", rec.Code, rec.Body.String())
	}
	if !closed1.Load() {
		t.Fatal("登出应关本次 JTI 的终端")
	}
	if closed2.Load() {
		t.Fatal("登出不得关其他登录会话的终端")
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard", nil)
	req.AddCookie(cookie2)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("其他登录会话 Cookie 应仍有效，got %d", rec.Code)
	}
}
