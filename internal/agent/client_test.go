package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wakehub/wakehub/internal/config"
)

func TestNextBackoff(t *testing.T) {
	cases := []struct{ in, want time.Duration }{
		{time.Second, 2 * time.Second},
		{2 * time.Second, 4 * time.Second},
		{32 * time.Second, 60 * time.Second},
		{60 * time.Second, 60 * time.Second},
		{120 * time.Second, 60 * time.Second},
	}
	for _, c := range cases {
		if got := nextBackoff(c.in); got != c.want {
			t.Fatalf("nextBackoff(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestJitteredBackoffRange(t *testing.T) {
	for i := 0; i < 200; i++ {
		got := jitteredBackoff(10 * time.Second)
		if got < 7500*time.Millisecond || got > 12500*time.Millisecond {
			t.Fatalf("jitteredBackoff(10s) = %v，超出 ±25%% 抖动范围", got)
		}
	}
}

func TestDedupCache(t *testing.T) {
	c := NewClient(config.AgentConfig{})
	res := ResultPayload{Success: true}
	if _, ok := c.lookupSeen("task-1"); ok {
		t.Fatalf("未记录的任务不应命中去重缓存")
	}
	c.rememberSeen("task-1", res)
	got, ok := c.lookupSeen("task-1")
	if !ok || !got.Success {
		t.Fatalf("已记录的任务应命中缓存：%+v %v", got, ok)
	}
	// 同一 id 重复记录不膨胀缓存。
	c.rememberSeen("task-1", ResultPayload{Success: false, Error: "x"})
	if len(c.seen) != 1 || len(c.seenOrder) != 1 {
		t.Fatalf("重复记录同一 id 不应膨胀缓存：seen=%d order=%d", len(c.seen), len(c.seenOrder))
	}
}

// slowSleepServer 返回一个固定延迟后 200 的 Sleep-on-LAN 端点。
// 延迟期间若请求上下文被取消（客户端断开），立即返回，避免
// httptest Close 被挂起的连接拖住。
func slowSleepServer(t *testing.T, delay time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func sleepTaskPayload(endpoint string) json.RawMessage {
	raw, _ := json.Marshal(SleepPayload{AdapterType: "http_sol", Endpoint: endpoint, Action: "sleep"})
	return raw
}

func TestHandleTaskDedup(t *testing.T) {
	c := NewClient(config.AgentConfig{})
	srv := slowSleepServer(t, time.Second)
	sendChan := make(chan Message, 16)
	ctx := context.Background()

	msg := Message{ID: "task-dedup-1", Type: "sleep", Payload: sleepTaskPayload(srv.URL)}
	start := time.Now()
	c.handleTask(ctx, msg, sendChan)
	select {
	case res := <-sendChan:
		if res.Type != "result" {
			t.Fatalf("应收到 result，实际 %q", res.Type)
		}
		var p ResultPayload
		if err := json.Unmarshal(res.Payload, &p); err != nil || !p.Success {
			t.Fatalf("慢任务首次执行应成功：%+v err=%v", p, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("首次任务结果超时")
	}
	firstElapsed := time.Since(start)
	if firstElapsed < 800*time.Millisecond {
		t.Fatalf("首次执行应真实耗时 ~1s，实际 %v", firstElapsed)
	}

	// 同一 id 再次下发：直接回放缓存结果，不重复执行。
	start = time.Now()
	c.handleTask(ctx, msg, sendChan)
	select {
	case res := <-sendChan:
		var p ResultPayload
		if err := json.Unmarshal(res.Payload, &p); err != nil || !p.Success {
			t.Fatalf("去重回放应成功：%+v err=%v", p, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("去重回放结果超时")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("去重回放应立即返回，实际耗时 %v", elapsed)
	}
	if len(c.seen) != 1 {
		t.Fatalf("去重缓存应只有 1 条，实际 %d", len(c.seen))
	}
}

func TestCancelCancelsInflight(t *testing.T) {
	c := NewClient(config.AgentConfig{})
	srv := slowSleepServer(t, 30*time.Second)
	sendChan := make(chan Message, 16)
	ctx := context.Background()

	msg := Message{ID: "task-cancel-1", Type: "sleep", Payload: sleepTaskPayload(srv.URL)}
	c.handleTask(ctx, msg, sendChan)
	// 等任务确实开始执行（在途注册完成），再发 cancel。
	deadline := time.Now().Add(3 * time.Second)
	for {
		c.inflightMu.Lock()
		_, ok := c.inflight["task-cancel-1"]
		c.inflightMu.Unlock()
		if ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.cancelTask("task-cancel-1")
	select {
	case res := <-sendChan:
		var p ResultPayload
		if err := json.Unmarshal(res.Payload, &p); err != nil {
			t.Fatalf("解析结果失败：%v", err)
		}
		if p.Success {
			t.Fatalf("取消的任务应失败，实际成功")
		}
		if !strings.Contains(strings.ToLower(p.Error), "cancel") {
			t.Fatalf("取消的任务错误应提及 cancel，实际 %q", p.Error)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("取消后 4s 内应收到任务结果（否则 sendChan 永久阻塞）")
	}
}

func TestSendResultDoesNotBlockOnDeadConn(t *testing.T) {
	c := NewClient(config.AgentConfig{})
	// 无缓冲、无接收者的 channel + 已取消的 ctx：发送必须立即返回。
	sendChan := make(chan Message)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.sendResult(ctx, sendChan, "task-x", ResultPayload{Success: true})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("连接已断时 sendResult 不应永久阻塞")
	}
}

func TestTokenResolution(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "agent-token")
	if err := os.WriteFile(tokenFile, []byte("wha_filetoken123\n"), 0o600); err != nil {
		t.Fatalf("写 token 文件：%v", err)
	}
	// 入网 token（无 wha_ 前缀）+ 文件里有 per-agent token → 文件优先。
	c := NewClient(config.AgentConfig{AgentToken: "enroll-xxx", TokenFile: tokenFile})
	if got := c.currentToken(); got != "wha_filetoken123" {
		t.Fatalf("应优先用文件里的 per-agent token，实际 %q", got)
	}
	// 环境变量里已有 per-agent token → 环境变量优先（管理员重新签发后更新 env 即生效）。
	c2 := NewClient(config.AgentConfig{AgentToken: "wha_envtoken456", TokenFile: tokenFile})
	if got := c2.currentToken(); got != "wha_envtoken456" {
		t.Fatalf("环境变量里的 per-agent token 应优先，实际 %q", got)
	}
}

func TestOnRegistrationApprovedPersists(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "sub", "agent-token")
	c := NewClient(config.AgentConfig{AgentToken: "enroll-xxx", TokenFile: tokenFile})
	c.onRegistrationApproved("wha_newtoken789")
	if got := c.currentToken(); got != "wha_newtoken789" {
		t.Fatalf("获批后内存 token 应更新，实际 %q", got)
	}
	b, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatalf("token 文件应被持久化：%v", err)
	}
	if strings.TrimSpace(string(b)) != "wha_newtoken789" {
		t.Fatalf("token 文件内容错误：%q", string(b))
	}
	info, err := os.Stat(tokenFile)
	if err != nil {
		t.Fatalf("stat token 文件：%v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token 文件权限应为 0600，实际 %o", info.Mode().Perm())
	}
}

// TestClientTaskTimeout 覆盖 v0.2.9 问题 6：Agent 任务执行上限取配置，
// 零值配置回落 10s 默认（避免 WithTimeout(0) 立即过期）。
func TestClientTaskTimeout(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.AgentConfig
		want time.Duration
	}{
		{"zero config falls back", config.AgentConfig{}, 10 * time.Second},
		{"explicit 5s", config.AgentConfig{TaskTimeout: 5 * time.Second}, 5 * time.Second},
		{"explicit 30s", config.AgentConfig{TaskTimeout: 30 * time.Second}, 30 * time.Second},
		{"negative falls back", config.AgentConfig{TaskTimeout: -time.Second}, 10 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(tc.cfg)
			if got := c.taskTimeout(); got != tc.want {
				t.Errorf("taskTimeout() = %v, want %v", got, tc.want)
			}
		})
	}
}

// handshakeBody 构造服务端握手拒绝响应体（envelope 形态）。
func handshakeBody(code string) []byte {
	raw, _ := json.Marshal(map[string]any{"data": map[string]any{"code": code}})
	return raw
}

func TestHandshakeRejectionLogKnownCodes(t *testing.T) {
	// 三个已知 code 的恢复提示必须按 code 分开，且都点明
	// 环境变量 wha_ token 优先、只删 token 文件无效须更新环境变量。
	common := []string{
		"WAKEHUB_AGENT_TOKEN",
		"wha_",
		"优先于 token 文件",
		"只删 token 文件无效",
		"入网令牌",
		"删除 token 文件",
		"重新审批",
	}
	cases := []struct {
		code string
		want []string
	}{
		{"invalid_token", []string{"凭证无效"}},
		{"token_revoked", []string{"已被吊销"}},
		{"agent_id_mismatch", []string{"WAKEHUB_AGENT_ID", "绑定", "不要改 ID 去迁就它", "local"}},
	}
	hints := map[string]string{}
	for _, tc := range cases {
		line := handshakeRejectionLog(403, handshakeBody(tc.code))
		if !strings.Contains(line, "HTTP 403 ("+tc.code+")") {
			t.Fatalf("%s 日志应含状态码与 code，实际 %q", tc.code, line)
		}
		for _, want := range append(append([]string{}, common...), tc.want...) {
			if !strings.Contains(line, want) {
				t.Fatalf("%s 恢复提示应含 %q，实际 %q", tc.code, want, line)
			}
		}
		if strings.Contains(line, "\n") {
			t.Fatalf("%s 日志应为单行，实际 %q", tc.code, line)
		}
		hints[tc.code] = handshakeRecoveryHint(tc.code)
	}
	// mismatch 的修法与凭证失效类不同，提示不能是同一句。
	if hints["agent_id_mismatch"] == hints["invalid_token"] ||
		hints["agent_id_mismatch"] == hints["token_revoked"] ||
		hints["invalid_token"] == hints["token_revoked"] {
		t.Fatalf("三个 code 的恢复提示应互不相同：%v", hints)
	}
	// mismatch 不应把问题说成凭证失效/吊销。
	if strings.Contains(hints["agent_id_mismatch"], "已被吊销") {
		t.Fatalf("mismatch 提示不应称凭证已被吊销：%q", hints["agent_id_mismatch"])
	}
}

func TestHandshakeRejectionLogUnknownAndMalformed(t *testing.T) {
	// 未知但形态合法的 code 照常记录，但不套用已知恢复提示。
	line := handshakeRejectionLog(403, handshakeBody("agent_disabled"))
	if line != "[Agent] 握手被拒: HTTP 403 (agent_disabled)" {
		t.Fatalf("未知 code 应只记录 code 本身，实际 %q", line)
	}
	// 响应体不是预期 JSON 时只记状态码。
	for _, body := range [][]byte{nil, []byte("not json"), []byte(`{"data":{}}`), []byte(`{"data":{"code":123}}`)} {
		if got := handshakeRejectionLog(401, body); got != "[Agent] 握手被拒: HTTP 401" {
			t.Fatalf("body %q 应只记状态码，实际 %q", body, got)
		}
	}
}

// TestHandshakeErrorCodeSanitization 覆盖日志注入：code 来自网络
// 对端，含控制字符/空格/超长等非法形态必须整段丢弃，日志保持
// 单行且不出现注入内容。
func TestHandshakeErrorCodeSanitization(t *testing.T) {
	bad := []string{
		"invalid_token\n[Agent] 已成功连接中心端",
		"invalid_token\r\nfake",
		"\x1b[31mred\x1b[0m",
		"invalid token",
		"invalid/token",
		"Invalid_Token",
		"code;rm -rf",
		"凭证无效",
		strings.Repeat("a", 65),
		"a\x00b",
		"\tinvalid_token",
	}
	for _, code := range bad {
		if got := parseHandshakeErrorCode(handshakeBody(code)); got != "" {
			t.Fatalf("非法 code %q 应被丢弃，实际 %q", code, got)
		}
		line := handshakeRejectionLog(403, handshakeBody(code))
		if line != "[Agent] 握手被拒: HTTP 403" {
			t.Fatalf("非法 code %q 的日志应只含状态码，实际 %q", code, line)
		}
		if strings.ContainsAny(line, "\n\r\x1b\x00") {
			t.Fatalf("日志含控制字符：%q", line)
		}
	}
	// 合法形态（含连字符、数字）放行。
	for _, code := range []string{"invalid_token", "agent_disabled", "err-500", "a1"} {
		if got := parseHandshakeErrorCode(handshakeBody(code)); got != code {
			t.Fatalf("合法 code %q 应放行，实际 %q", code, got)
		}
	}
}

// dirEntries 返回目录内全部条目名，用于断言无临时文件残留。
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录 %s：%v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestPersistTokenFileAtomicReplace(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "agent-token")
	// 旧文件权限故意放宽：rename 落地的新文件必须恰为 0600，
	// 不继承旧权限。
	if err := os.WriteFile(tokenFile, []byte("wha_oldtoken\n"), 0o644); err != nil {
		t.Fatalf("写旧 token：%v", err)
	}
	renamed, err := persistTokenFile(tokenFile, "wha_newtoken")
	if err != nil || !renamed {
		t.Fatalf("persistTokenFile 应成功：renamed=%v err=%v", renamed, err)
	}
	b, err := os.ReadFile(tokenFile)
	if err != nil || string(b) != "wha_newtoken\n" {
		t.Fatalf("token 内容错误：%q err=%v", b, err)
	}
	info, err := os.Stat(tokenFile)
	if err != nil {
		t.Fatalf("stat token 文件：%v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token 文件权限应为 0600，实际 %o", info.Mode().Perm())
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "agent-token" {
		t.Fatalf("不应有临时文件残留，目录内容：%v", names)
	}
}

// TestPersistTokenFileReplacesSymlink 验证原子写的目录项语义：
// 目标是符号链接时替换链接本身，不写穿到链接指向的文件。
func TestPersistTokenFileReplacesSymlink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep-me\n"), 0o600); err != nil {
		t.Fatalf("写 victim：%v", err)
	}
	tokenFile := filepath.Join(dir, "agent-token")
	if err := os.Symlink(victim, tokenFile); err != nil {
		t.Skipf("本机不支持符号链接：%v", err)
	}
	if _, err := persistTokenFile(tokenFile, "wha_newtoken"); err != nil {
		t.Fatalf("persistTokenFile：%v", err)
	}
	b, _ := os.ReadFile(victim)
	if string(b) != "keep-me\n" {
		t.Fatalf("符号链接指向的文件不应被写穿，实际 %q", b)
	}
	info, err := os.Lstat(tokenFile)
	if err != nil {
		t.Fatalf("lstat token 文件：%v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("token 文件应已由普通文件替换符号链接")
	}
}

// TestPersistTokenFileFailureKeepsOld 覆盖写盘失败：rename 目标
// 是已存在的目录时必然失败（root 下也成立），旧内容必须原样
// 保留且临时文件被清理。
func TestPersistTokenFileFailureKeepsOld(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "agent-token")
	if err := os.Mkdir(tokenFile, 0o700); err != nil {
		t.Fatalf("建目标目录：%v", err)
	}
	marker := filepath.Join(tokenFile, "old-token")
	if err := os.WriteFile(marker, []byte("wha_oldtoken\n"), 0o600); err != nil {
		t.Fatalf("写旧 token：%v", err)
	}
	renamed, err := persistTokenFile(tokenFile, "wha_newtoken")
	if err == nil || renamed {
		t.Fatalf("rename 到目录应失败且未落地：renamed=%v err=%v", renamed, err)
	}
	b, rerr := os.ReadFile(marker)
	if rerr != nil || string(b) != "wha_oldtoken\n" {
		t.Fatalf("失败后旧 token 应原样保留：%q err=%v", b, rerr)
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "agent-token" {
		t.Fatalf("失败后不应有临时文件残留，目录内容：%v", names)
	}
}

// TestPersistTokenFileParentIsFile 覆盖临时文件创建即失败的路径：
// 父路径是普通文件时 CreateTemp 失败，不得改动该文件。
func TestPersistTokenFileParentIsFile(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(parent, []byte("keep-me\n"), 0o600); err != nil {
		t.Fatalf("写父文件：%v", err)
	}
	renamed, err := persistTokenFile(filepath.Join(parent, "agent-token"), "wha_newtoken")
	if err == nil || renamed {
		t.Fatalf("父路径为文件时应失败：renamed=%v err=%v", renamed, err)
	}
	b, _ := os.ReadFile(parent)
	if string(b) != "keep-me\n" {
		t.Fatalf("父文件不应被改动，实际 %q", b)
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "not-a-dir" {
		t.Fatalf("不应有临时文件残留，目录内容：%v", names)
	}
}

// TestOnRegistrationApprovedPersistFailure 覆盖获批后写盘失败的
// 日志准确性：内存 token 照常切换，日志报保存失败+仅进程内
// 生效，不谎报已持久化，旧内容与目录不被破坏。
func TestOnRegistrationApprovedPersistFailure(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "agent-token")
	if err := os.Mkdir(tokenFile, 0o700); err != nil {
		t.Fatalf("建目标目录：%v", err)
	}
	marker := filepath.Join(tokenFile, "old-token")
	if err := os.WriteFile(marker, []byte("wha_oldtoken\n"), 0o600); err != nil {
		t.Fatalf("写旧 token：%v", err)
	}
	c := NewClient(config.AgentConfig{AgentToken: "enroll-xxx", TokenFile: tokenFile})

	var buf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(oldOut)
	c.onRegistrationApproved("wha_newtoken")

	if got := c.currentToken(); got != "wha_newtoken" {
		t.Fatalf("写盘失败时内存 token 仍应切换，实际 %q", got)
	}
	out := buf.String()
	for _, want := range []string{"保存新凭证到", "失败", "旧 token 文件未被改动", "仅在当前进程内生效"} {
		if !strings.Contains(out, want) {
			t.Fatalf("失败日志应含 %q，实际 %q", want, out)
		}
	}
	if strings.Contains(out, "新凭证已持久化") {
		t.Fatalf("写盘失败不得谎报已持久化，实际 %q", out)
	}
	b, _ := os.ReadFile(marker)
	if string(b) != "wha_oldtoken\n" {
		t.Fatalf("旧 token 应原样保留，实际 %q", b)
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "agent-token" {
		t.Fatalf("不应有临时文件残留，目录内容：%v", names)
	}
}
