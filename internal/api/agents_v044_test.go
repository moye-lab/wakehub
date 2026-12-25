package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/wakehub/wakehub/internal/config"
)

// TestDeleteAgentThenReconnectRejected：删除先删 DB 再关会话
// （v0.4.4），删除后持旧 token 重连被拒、无残留已获批会话。
func TestDeleteAgentThenReconnectRejected(t *testing.T) {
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
	dial := func(token, agentID string) (*websocket.Conn, *http.Response, error) {
		h := http.Header{}
		h.Set("X-Agent-Token", token)
		h.Set("X-Agent-ID", agentID)
		h.Set("X-Forwarded-For", "192.168.1.65")
		return websocket.DefaultDialer.Dial(wsURL, h)
	}

	rec := call(http.MethodPost, "/api/v1/agents", `{"agent_id":"agent-del-1","name":"D","subnet":"192.168.1.0/24"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("预签发应 201，got %d: %s", rec.Code, rec.Body.String())
	}
	token, _ := decodeBody(t, rec)["data"].(map[string]any)["token"].(string)
	if token == "" {
		t.Fatalf("预签发应返回 token")
	}
	conn, _, err := dial(token, "agent-del-1")
	if err != nil {
		t.Fatalf("删除前连接应成功：%v", err)
	}
	defer conn.Close()

	if rec := call(http.MethodDelete, "/api/v1/agents/agent-del-1", ""); rec.Code != http.StatusOK {
		t.Fatalf("删除应 200，got %d: %s", rec.Code, rec.Body.String())
	}
	// 持旧 token 重连：token 行已级联删除，握手应被拒。
	conn2, resp, err := dial(token, "agent-del-1")
	if err == nil {
		_ = conn2.Close()
		t.Fatalf("删除后持旧 token 重连应被拒")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("删除后重连应 401，实际 resp=%v err=%v", resp, err)
	}
}
