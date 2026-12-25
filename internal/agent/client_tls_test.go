package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wakehub/wakehub/internal/config"
)

// tlsWSServer 起一个 httptest TLS WebSocket 服务端（自签证书）。
// 每次成功 Upgrade 把服务端连接送进 accepted 通道，供测试断开
// 触发重连；读循环只为感知对端关闭。
func tlsWSServer(t *testing.T) (*httptest.Server, chan *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 8)
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		accepted <- conn
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, accepted
}

func tlsClientConfig(srv *httptest.Server, skipVerify bool) config.AgentConfig {
	return config.AgentConfig{
		ServerWSURL:       "wss" + strings.TrimPrefix(srv.URL, "https") + "/ws",
		AgentID:           "agent-tls-test",
		AgentName:         "TLS Test Agent",
		AgentToken:        "wha_tls-test-token",
		Subnet:            "192.168.1.0/24",
		HeartbeatInterval: time.Hour,
		TLSSkipVerify:     skipVerify,
	}
}

// connectOnce 真实走 connectAndServe 的 websocket dial 路径：
// 等服务端 Accept 后取消 ctx，断言干净退出（nil）。
func connectOnce(t *testing.T, c *Client, accepted chan *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.connectAndServe(ctx) }()
	select {
	case <-accepted:
	case err := <-done:
		cancel()
		t.Fatalf("连接应在服务端 Accept 前不返回，got err %v", err)
	case <-time.After(20 * time.Second):
		cancel()
		t.Fatal("等待服务端 Accept 超时")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("取消后 connectAndServe 应返回 nil，got %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("取消后 connectAndServe 未退出")
	}
}

// TestClientTLSDefaultRejectsSelfSigned：默认（未配置跳过）时，
// httptest 自签证书必须被拒——真实 websocket dial 路径验证，
// 不 mock TLS 层。
func TestClientTLSDefaultRejectsSelfSigned(t *testing.T) {
	srv, accepted := tlsWSServer(t)
	c := NewClient(tlsClientConfig(srv, false))
	if c.dialer.TLSClientConfig != nil && c.dialer.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("默认 dialer 不得跳过 TLS 证书验证")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err := c.connectAndServe(ctx)
	if err == nil {
		t.Fatal("自签证书默认应连接失败，实际成功")
	}
	if !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("失败原因应为证书校验，got %v", err)
	}
	select {
	case <-accepted:
		t.Fatal("证书校验失败时服务端不应收到已建立的连接")
	default:
	}
}

// TestClientTLSSkipVerifyConnects：显式 TLSSkipVerify（即
// WAKEHUB_AGENT_TLS_SKIP_VERIFY=1 解析结果）时自签证书可连。
func TestClientTLSSkipVerifyConnects(t *testing.T) {
	srv, accepted := tlsWSServer(t)
	c := NewClient(tlsClientConfig(srv, true))
	if c.dialer.TLSClientConfig == nil || !c.dialer.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("TLSSkipVerify=true 时 dialer 应跳过证书验证")
	}
	connectOnce(t, c, accepted)
}

// TestClientTLSValidCertConnects：把 httptest 证书加入根池后，
// 默认验证路径（InsecureSkipVerify=false）应连接成功——证明
// 默认拒绝自签是证书链问题、不是 wss 路径本身坏了。
func TestClientTLSValidCertConnects(t *testing.T) {
	srv, accepted := tlsWSServer(t)
	c := NewClient(tlsClientConfig(srv, false))
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c.dialer.TLSClientConfig = &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS12,
	}
	if c.dialer.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("合法证书路径不得跳过验证")
	}
	connectOnce(t, c, accepted)
}

// lockedBuffer 是并发安全的日志捕获缓冲（Run 在另一协程打日志）。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestClientTLSSkipVerifyWarningLogged：跳过验证时 [SECURITY]
// 警告启动打一条、每次重连成功再打一条（首次连接不重复）。
func TestClientTLSSkipVerifyWarningLogged(t *testing.T) {
	srv, accepted := tlsWSServer(t)
	logs := &lockedBuffer{}
	oldOut := log.Writer()
	log.SetOutput(logs)
	defer log.SetOutput(oldOut)

	c := NewClient(tlsClientConfig(srv, true))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()

	// 首次连接成功：只有启动那一条警告。
	var first *websocket.Conn
	select {
	case first = <-accepted:
	case <-time.After(20 * time.Second):
		cancel()
		t.Fatal("首次连接超时")
	}
	if got := strings.Count(logs.String(), "[SECURITY]"); got != 1 {
		t.Fatalf("首次连接后 [SECURITY] 警告应为 1 条（启动），got %d\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "WAKEHUB_AGENT_TLS_SKIP_VERIFY=1") {
		t.Fatalf("警告应点明配置项，got:\n%s", logs.String())
	}

	// 服务端断开触发重连（退避约 1s，等待放宽防 CI 慢机器）：
	// 重连成功后再打一条。
	_ = first.Close()
	select {
	case <-accepted:
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatalf("重连超时，日志:\n%s", logs.String())
	}
	deadline := time.Now().Add(20 * time.Second)
	for strings.Count(logs.String(), "[SECURITY]") < 2 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("重连成功后应再打一条 [SECURITY] 警告，日志:\n%s", logs.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := strings.Count(logs.String(), "[SECURITY]"); got != 2 {
		t.Fatalf("[SECURITY] 警告应恰为 2 条（启动+重连），got %d\n%s", got, logs.String())
	}

	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("取消后 Run 未退出")
	}
}
