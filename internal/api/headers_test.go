package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wakehub/wakehub/internal/config"
)

func TestSecurityHeaders(t *testing.T) {
	h, _ := setupTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))

	want := map[string]string{
		"X-Content-Type-Options":     "nosniff",
		"X-Frame-Options":            "DENY",
		"Referrer-Policy":            "same-origin",
		"Cross-Origin-Opener-Policy": "same-origin",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, must := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'"} {
		if !strings.Contains(csp, must) {
			t.Errorf("CSP 缺少 %q：%s", must, csp)
		}
	}
	// 纯 HTTP 请求不发 HSTS。
	if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HTTP 请求不应发 HSTS，got %q", got)
	}
}

func TestSecurityHeadersHSTSOverHTTPS(t *testing.T) {
	h, _ := setupTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Strict-Transport-Security"); got == "" {
		t.Error("HTTPS 请求应发 HSTS")
	}
}

func TestSPACacheControl(t *testing.T) {
	distDir := t.TempDir()
	h, _ := setupTestServerWithConfig(t, config.ServerConfig{
		ListenAddr:  ":8080",
		SecretKey:   testSecret,
		EnrollToken: testEnrollToken,
		WebDistPath: distDir,
	}, nil)

	if err := os.MkdirAll(filepath.Join(distDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "sw.js"), []byte("// sw"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "assets", "app-abc123.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}

	// SPA fallback & index.html / sw.js must send Cache-Control: no-cache
	for _, p := range []string{"/", "/devices", "/sw.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", p, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q, want %q", p, got, "no-cache")
		}
	}

	// Hashed Vite assets under /assets/ should be cached immutably
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /assets/app-abc123.js = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("GET /assets/app-abc123.js Cache-Control = %q, want immutable", got)
	}
}
