package sleep

import "testing"

func TestLooksLikePasswordPrompt(t *testing.T) {
	yes := []string{"Password: ", "password:", "user@host's password: ", "密码：", "Enter PASSWORD"}
	no := []string{"Verification code: ", "Duo passcode or option (1-3): ", "", "Token:"}
	for _, q := range yes {
		if !looksLikePasswordPrompt(q) {
			t.Errorf("%q 应识别为密码提示", q)
		}
	}
	for _, q := range no {
		if looksLikePasswordPrompt(q) {
			t.Errorf("%q 不应识别为密码提示", q)
		}
	}
}
