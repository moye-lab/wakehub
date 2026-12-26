package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wakehub/wakehub/internal/config"
)

// TestAgentManagementAPI 覆盖契约 §3.4 的 Agent 管理接口全流程：
// 预签发 → 列表/详情 → 连接 → 重新签发 → 吊销 → 禁用/启用 → 白名单 →
// 删除，以及自助注册 pending → 审批（WS 推送 token）→ 驳回。
func TestAgentManagementAPI(t *testing.T) {
	// 回环自动批准只认“直连回环”（TCP 对端回环且未带 X-Forwarded-For，
	// 见 F-01）。测试服务器本身在回环地址上，故把 127.0.0.1 配为可信
	// 代理、拨号时带 X-Forwarded-For: 192.168.1.65，让第 8 步的自助
	// 注册走 pending 路径（真实远端 Agent 的情形——带 XFF 即视为经
	// 代理转发，不自动批准）；per-agent token 路径不看 IP，不受影响。
	_, loopbackNet, _ := net.ParseCIDR("127.0.0.1/32")
	handler, _ := setupTestServerWithConfig(t, config.ServerConfig{
		ListenAddr:       ":8080",
		SecretKey:        testSecret,
		EnrollToken:      testEnrollToken,
		WSAllowedOrigins: []string{"https://allowed.example.com"},
	}, []*net.IPNet{loopbackNet})
	cookie := loginCookie(t, handler)
	ts := httptest.NewServer(handler)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/ws/agent"

	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	mustStatus := func(rec *httptest.ResponseRecorder, want int, what string) map[string]any {
		t.Helper()
		if rec.Code != want {
			t.Fatalf("%s 应返回 %d，got %d: %s", what, want, rec.Code, rec.Body.String())
		}
		return decodeBody(t, rec)
	}
	dialWS := func(token, agentID string) (*websocket.Conn, *http.Response, error) {
		h := http.Header{}
		h.Set("X-Agent-Token", token)
		h.Set("X-Agent-ID", agentID)
		// 见本测试开头的注释：让 WS 连接的 ClientIP 为非回环，
		// 自助注册走 pending 路径。
		h.Set("X-Forwarded-For", "192.168.1.65")
		return websocket.DefaultDialer.Dial(wsURL, h)
	}
	dialMustFail := func(token, agentID string, wantStatus int, what string) {
		t.Helper()
		conn, resp, err := dialWS(token, agentID)
		if err == nil {
			_ = conn.Close()
			t.Fatalf("%s：握手应失败", what)
		}
		if resp == nil || resp.StatusCode != wantStatus {
			t.Fatalf("%s：应返回 HTTP %d，实际 resp=%v err=%v", what, wantStatus, resp, err)
		}
	}
	dialMustSucceed := func(token, agentID string, what string) *websocket.Conn {
		t.Helper()
		conn, resp, err := dialWS(token, agentID)
		if err != nil {
			status := 0
			if resp != nil {
				status = resp.StatusCode
			}
			t.Fatalf("%s：握手应成功（101），got HTTP %d err=%v", what, status, err)
		}
		return conn
	}
	// waitForAgentStatus 轮询详情接口，直到合并状态变为 want（15s 超时）。
	// 15s 而非 5s：吊销后的会话清理是异步的，全套件高负载（尤其 -race
	// 下 api 包耗时是非 race 的 12 倍）时 5s 窗口偶发超时（最终审查
	// 偶发失败记录）；清理本身正常在 1s 内完成，15s 仍是有意义的上界，
	// 清理永不发生时测试照样失败。
	waitForAgentStatus := func(t *testing.T, handler http.Handler, cookie *http.Cookie, id, want string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+id, nil)
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code == http.StatusOK {
				if body := decodeBody(t, rec); body["data"].(map[string]any)["status"] == want {
					return
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("Agent %s 状态应在 15s 内变为 %q", id, want)
	}

	// 1) 预签发：创建即 approved，一次性返回 token。
	rec := call(http.MethodPost, "/api/v1/agents", `{"agent_id":"agent-mgmt-a","name":"A","subnet":"192.168.1.0/24"}`)
	body := mustStatus(rec, http.StatusCreated, "预签发创建")
	data := body["data"].(map[string]any)
	tokenA, _ := data["token"].(string)
	if !strings.HasPrefix(tokenA, "wha_") {
		t.Fatalf("预签发应返回 wha_ token，实际 %q", tokenA)
	}
	agentA := data["agent"].(map[string]any)
	if agentA["status"] != "approved" {
		t.Fatalf("预签发应直接 approved，实际 %v", agentA["status"])
	}
	if subs, _ := agentA["allowed_subnets"].([]any); len(subs) != 1 || subs[0] != "192.168.1.0/24" {
		t.Fatalf("注册网段应自动进白名单：%v", subs)
	}

	// 1b) 非法 ID 与重复 ID。
	mustStatus(call(http.MethodPost, "/api/v1/agents", `{"agent_id":"local","name":"L"}`), http.StatusBadRequest, "local 保留 ID 应被拒")
	mustStatus(call(http.MethodPost, "/api/v1/agents", `{"agent_id":"agent-mgmt-a","name":"A2"}`), http.StatusConflict, "重复 ID 应 409")

	// 2) 列表与详情。
	body = mustStatus(call(http.MethodGet, "/api/v1/agents", ""), http.StatusOK, "列表")
	items := body["data"].([]any)
	if len(items) != 1 {
		t.Fatalf("列表应有 1 个 Agent（种子 local 已删），实际 %d", len(items))
	}
	mustStatus(call(http.MethodGet, "/api/v1/agents/agent-nope", ""), http.StatusNotFound, "不存在的 Agent 应 404")

	// 3) 持 token 连接 → connected（握手返回 101 后 RegisterConn 才
	// 注册会话，轮询等待状态翻转为 connected，避免时序抖动）。
	connA := dialMustSucceed(tokenA, "agent-mgmt-a", "持预签发 token 连接")
	defer connA.Close()
	waitForAgentStatus(t, handler, cookie, "agent-mgmt-a", "connected")

	// 4) 重新签发：旧 token 立即失效，新 token 可用。
	body = mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/reissue-token", ""), http.StatusCreated, "重新签发")
	tokenA2, _ := body["data"].(map[string]any)["token"].(string)
	if tokenA2 == tokenA || !strings.HasPrefix(tokenA2, "wha_") {
		t.Fatalf("重新签发应生成新 token，实际 %q", tokenA2)
	}
	dialMustFail(tokenA, "agent-mgmt-a", http.StatusUnauthorized, "旧 token 轮换后应失效")
	connA2 := dialMustSucceed(tokenA2, "agent-mgmt-a", "持新 token 连接")
	defer connA2.Close()

	// 5) 吊销：token 失效，会话断开。会话清理是异步的（吊销后状态仍
	// connected 是时序抖动），轮询等待状态回落，避免偶发失败。
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/revoke-token", ""), http.StatusOK, "吊销 token")
	dialMustFail(tokenA2, "agent-mgmt-a", http.StatusForbidden, "吊销后连接应 403")
	waitForAgentStatus(t, handler, cookie, "agent-mgmt-a", "approved")

	// 6) 禁用 / 启用。
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/disable", ""), http.StatusOK, "禁用")
	body = mustStatus(call(http.MethodGet, "/api/v1/agents/agent-mgmt-a", ""), http.StatusOK, "禁用后详情")
	if body["data"].(map[string]any)["status"] != "disabled" {
		t.Fatalf("禁用后状态应为 disabled，实际 %v", body["data"])
	}
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/disable", ""), http.StatusBadRequest, "重复禁用应 400")
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/enable", ""), http.StatusOK, "启用")
	body = mustStatus(call(http.MethodGet, "/api/v1/agents/agent-mgmt-a", ""), http.StatusOK, "启用后详情")
	if body["data"].(map[string]any)["status"] != "approved" {
		t.Fatalf("启用后状态应回 approved，实际 %v", body["data"])
	}

	// 7) 白名单管理。
	body = mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"10.0.1.0/24"}`), http.StatusOK, "加白名单")
	if subs, _ := body["data"].(map[string]any)["allowed_subnets"].([]any); len(subs) != 2 {
		t.Fatalf("加白名单后应有 2 条，实际 %v", subs)
	}
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"10.0.1.0/24"}`), http.StatusConflict, "重复加白名单应 409")
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"8.8.8.0/24"}`), http.StatusBadRequest, "公网网段应被拒")
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"192.168.1.0/16"}`), http.StatusBadRequest, "掩码小于 /24 应被拒")
	// CGNAT 与 0.0.0.0/0 同样拒绝（net.IP.IsPrivate 会把 CGNAT 算私有，P1-5）。
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"100.64.1.0/24"}`), http.StatusBadRequest, "CGNAT 网段应被拒")
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"0.0.0.0/0"}`), http.StatusBadRequest, "0.0.0.0/0 应被拒")
	// 建 Agent 时的 subnet 会进白名单，同一规则：坏网段 400 不建行。
	mustStatus(call(http.MethodPost, "/api/v1/agents", `{"agent_id":"agent-badsub","name":"B","subnet":"100.64.1.0/24"}`), http.StatusBadRequest, "建 Agent 带 CGNAT 网段应被拒")
	mustStatus(call(http.MethodPost, "/api/v1/agents", `{"agent_id":"agent-badsub","name":"B","subnet":"0.0.0.0/0"}`), http.StatusBadRequest, "建 Agent 带 0.0.0.0/0 应被拒")
	mustStatus(call(http.MethodGet, "/api/v1/agents/agent-badsub", ""), http.StatusNotFound, "坏网段建 Agent 不应建行")
	body = mustStatus(call(http.MethodDelete, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"10.0.1.0/24"}`), http.StatusOK, "删白名单")
	if subs, _ := body["data"].(map[string]any)["allowed_subnets"].([]any); len(subs) != 1 {
		t.Fatalf("删白名单后应剩 1 条，实际 %v", subs)
	}
	mustStatus(call(http.MethodDelete, "/api/v1/agents/agent-mgmt-a/subnets", `{"cidr":"10.0.1.0/24"}`), http.StatusNotFound, "删不存在的网段应 404")

	// 8) 自助注册 pending → 审批（WS 推送 token）。
	pendConn := dialMustSucceed(testEnrollToken, "agent-pend-1", "自助注册连接")
	defer pendConn.Close()
	_ = pendConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var first map[string]any
	if err := pendConn.ReadJSON(&first); err != nil {
		t.Fatalf("pending 模式应先收到 registration_pending：%v", err)
	}
	if first["type"] != "registration_pending" {
		t.Fatalf("首条消息应为 registration_pending，实际 %v", first["type"])
	}
	body = mustStatus(call(http.MethodGet, "/api/v1/agents/agent-pend-1", ""), http.StatusOK, "pending 详情")
	if body["data"].(map[string]any)["status"] != "pending" {
		t.Fatalf("自助注册后状态应为 pending，实际 %v", body["data"])
	}
	body = mustStatus(call(http.MethodPost, "/api/v1/agents/agent-pend-1/approve", ""), http.StatusCreated, "审批通过")
	approvedToken, _ := body["data"].(map[string]any)["token"].(string)
	if !strings.HasPrefix(approvedToken, "wha_") {
		t.Fatalf("审批应签发 token，实际 %q", approvedToken)
	}
	if body["data"].(map[string]any)["delivered_via"] != "websocket+http" {
		t.Fatalf("在线 pending Agent 审批应经 WS+HTTP 下发，实际 %v", body["data"].(map[string]any)["delivered_via"])
	}
	// WS 侧应收到同样的 token。
	_ = pendConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var pushed map[string]any
	if err := pendConn.ReadJSON(&pushed); err != nil {
		t.Fatalf("审批后应收到 registration_approved 推送：%v", err)
	}
	if pushed["type"] != "registration_approved" {
		t.Fatalf("推送类型应为 registration_approved，实际 %v", pushed["type"])
	}
	pushedPayload, _ := pushed["payload"].(map[string]any)
	if pushedPayload["token"] != approvedToken {
		t.Fatalf("WS 推送的 token 应与 HTTP 返回一致")
	}
	// 持审批签发的 token 可连接。
	approvedConn := dialMustSucceed(approvedToken, "agent-pend-1", "持审批 token 连接")
	defer approvedConn.Close()

	// 9) 驳回：删行。
	rejectConn := dialMustSucceed(testEnrollToken, "agent-pend-2", "自助注册待驳回")
	defer rejectConn.Close()
	mustStatus(call(http.MethodPost, "/api/v1/agents/agent-pend-2/reject", ""), http.StatusOK, "驳回")
	mustStatus(call(http.MethodGet, "/api/v1/agents/agent-pend-2", ""), http.StatusNotFound, "驳回后应查无此 Agent")

	// 10) 删除。
	mustStatus(call(http.MethodDelete, "/api/v1/agents/agent-mgmt-a", ""), http.StatusOK, "删除 Agent")
	mustStatus(call(http.MethodGet, "/api/v1/agents/agent-mgmt-a", ""), http.StatusNotFound, "删除后应 404")
	mustStatus(call(http.MethodDelete, "/api/v1/agents/agent-mgmt-a", ""), http.StatusNotFound, "重复删除应 404")
}

// TestLoopbackAutoApproveRequiresDirectConnection 覆盖最终审查 F-01 的
// 握手层：回环自动批准只认“直连回环”（TCP 对端回环且未带 XFF）。
// 远端经可信代理转发、XFF 首项伪造成 127.0.0.1 时不得自动批准，
// 应走 pending；不带 XFF 的直连回环仍自动批准。
// 反向验证：把 handleAgentWS 的直连回环判断改回只看 ClientIP，
// 本测试第一个断言即失败（伪造回环会被自动批准）。
func TestLoopbackAutoApproveRequiresDirectConnection(t *testing.T) {
	_, loopbackNet, _ := net.ParseCIDR("127.0.0.1/32")
	handler, _ := setupTestServerWithConfig(t, config.ServerConfig{
		ListenAddr:       ":8080",
		SecretKey:        testSecret,
		EnrollToken:      testEnrollToken,
		WSAllowedOrigins: []string{"https://allowed.example.com"},
	}, []*net.IPNet{loopbackNet})
	cookie := loginCookie(t, handler)
	ts := httptest.NewServer(handler)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/ws/agent"

	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	mustStatus := func(rec *httptest.ResponseRecorder, want int, what string) map[string]any {
		t.Helper()
		if rec.Code != want {
			t.Fatalf("%s 应返回 %d，got %d: %s", what, want, rec.Code, rec.Body.String())
		}
		return decodeBody(t, rec)
	}
	dial := func(token, agentID, xff string) (*websocket.Conn, *http.Response, error) {
		h := http.Header{}
		h.Set("X-Agent-Token", token)
		h.Set("X-Agent-ID", agentID)
		if xff != "" {
			h.Set("X-Forwarded-For", xff)
		}
		return websocket.DefaultDialer.Dial(wsURL, h)
	}
	readFirst := func(conn *websocket.Conn, what string) map[string]any {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var first map[string]any
		if err := conn.ReadJSON(&first); err != nil {
			t.Fatalf("%s：应收到首条消息：%v", what, err)
		}
		return first
	}

	// 1) XFF 伪造成 127.0.0.1：应走 pending，首条消息为 registration_pending。
	forgedConn, _, err := dial(testEnrollToken, "agent-xff-1", "127.0.0.1")
	if err != nil {
		t.Fatalf("伪造 XFF 的握手应成功建 pending 连接：%v", err)
	}
	defer forgedConn.Close()
	if first := readFirst(forgedConn, "伪造 XFF"); first["type"] != "registration_pending" {
		t.Fatalf("伪造 XFF 的首条消息应为 registration_pending，实际 %v", first["type"])
	}
	body := mustStatus(call(http.MethodGet, "/api/v1/agents/agent-xff-1", ""), http.StatusOK, "伪造 XFF 详情")
	if body["data"].(map[string]any)["status"] != "pending" {
		t.Fatalf("伪造 XFF 的 Agent 应为 pending，实际 %v", body["data"])
	}

	// 2) 对照：不带 XFF 的直连回环应自动批准，首条消息为 registration_approved 且带 token。
	directConn, _, err := dial(testEnrollToken, "agent-direct-1", "")
	if err != nil {
		t.Fatalf("直连回环的握手应成功：%v", err)
	}
	defer directConn.Close()
	first := readFirst(directConn, "直连回环")
	if first["type"] != "registration_approved" {
		t.Fatalf("直连回环的首条消息应为 registration_approved，实际 %v", first["type"])
	}
	payload, _ := first["payload"].(map[string]any)
	if token, _ := payload["token"].(string); token == "" || !strings.HasPrefix(token, "wha_") {
		t.Fatalf("直连回环应下发 wha_ token，实际 %v", payload)
	}
}

// TestAgentWSNonUpgradeRequestNoSideEffects 回归 P1-4：普通 HTTP
// 请求（非 WS 升级）带入网 token 打到 Agent WS 端点时零副作用——
// 不建 pending 行、不动已获批 Agent 的状态与 token。
func TestAgentWSNonUpgradeRequestNoSideEffects(t *testing.T) {
	srv, handler, _ := setupM3Server(t)
	token := createApprovedAgent(t, srv, "agent-approved-1")

	plainGet := func(tok, id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ws/agent", nil)
		req.Header.Set("X-Agent-Token", tok)
		req.Header.Set("X-Agent-ID", id)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := plainGet(testEnrollToken, "agent-new-1"); rec.Code != http.StatusBadRequest {
		t.Fatalf("非升级请求应 400，got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := srv.hub.Store().GetAgent("agent-new-1"); err == nil {
		t.Fatalf("非升级请求不得建 pending 行")
	}
	if rec := plainGet(testEnrollToken, "agent-approved-1"); rec.Code != http.StatusBadRequest {
		t.Fatalf("非升级请求冒用已获批 ID 应 400，got %d: %s", rec.Code, rec.Body.String())
	}
	a, err := srv.hub.Store().GetAgent("agent-approved-1")
	if err != nil || a.ApprovalStatus != "approved" {
		t.Fatalf("非升级请求不得降级已获批 Agent：a=%+v err=%v", a, err)
	}
	if _, revoked, err := srv.hub.Store().VerifyTokenHash(token); err != nil || revoked {
		t.Fatalf("非升级请求不得吊销 token：revoked=%v err=%v", revoked, err)
	}
}
