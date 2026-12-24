package config

import (
	"strings"
	"testing"
)

func TestServerConfigRejectsShortSecretKey(t *testing.T) {
	cfg := ServerConfig{
		AdminPassword: "a-strong-admin-password-1",
		SecretKey:     "abc",
		EnrollToken:   "a-random-enroll-token-xyz",
	}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "WAKEHUB_SECRET_KEY 太短") {
		t.Fatalf("短密钥应被拒绝，got %v", err)
	}

	cfg.SecretKey = strings.Repeat("a", minSecretKeyLength)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("达到最小长度的密钥应通过，got %v", err)
	}
}
