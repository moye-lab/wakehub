package agent

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wakehub/wakehub/internal/device"
	_ "modernc.org/sqlite"
)

// setupScopeTestDB 建一个应用了全部 12 个迁移的临时库（网络表在
// 008，testhelper 的 setupTestDB 只到 003，不够用）。
func setupScopeTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, f := range []string{"001_init.sql", "002_auth.sql", "003_agent.sql", "004_runs.sql", "005_indexes.sql", "006_ssh_sleep.sql", "007_ssh_windows.sql", "008_network_identity.sql", "009_rename_seeded_networks.sql", "010_ssh_use_sudo.sql", "011_network_cidr_unique.sql", "012_task_runs_keep_history.sql"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "migrations", f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if _, err := db.Exec(string(b)); err != nil {
			t.Fatalf("apply %s: %v", f, err)
		}
	}
	return db
}

func TestAgentScopeCIDRsInvalidSubnet(t *testing.T) {
	// 回归 B-P3-6：Agent 的 subnet 非法时旧实现静默跳过，作用域
	// 退化为空、只做基线校验；现在应返回错误（fail-closed）。
	db := setupScopeTestDB(t)
	repo := device.NewRepository(db)
	store := NewStore(db)
	if _, err := store.CreateAgentApproved("agent-bad", "坏", "192.168.1.0/24"); err != nil {
		t.Fatalf("建 Agent 失败: %v", err)
	}
	// 非法 subnet 现在进不了库（自报/传入时即被 sanitizeSubnet
	// 丢弃，P1-5）；只能来自旧数据或直接改库，故绕过 Store 写。
	if _, err := db.Exec(`UPDATE agents SET subnet = 'not-a-cidr' WHERE id = 'agent-bad'`); err != nil {
		t.Fatalf("写坏 subnet 失败: %v", err)
	}
	_, err := AgentScopeCIDRs(repo, store, "agent-bad")
	if err == nil {
		t.Fatalf("非法 subnet 应返回错误")
	}
	if !strings.Contains(err.Error(), "subnet 非法") {
		t.Fatalf("错误应说明 subnet 非法，got %v", err)
	}
}

func TestAgentScopeCIDRsInvalidNetworkCIDR(t *testing.T) {
	// 回归 B-P3-6：管理网络的 CIDR 非法（只能来自直接改库，创建时
	// 已校验）同样应返回错误，不静默跳过。
	db := setupScopeTestDB(t)
	repo := device.NewRepository(db)
	store := NewStore(db)
	if _, err := store.CreateAgentApproved("agent-ok", "好", "192.168.1.0/24"); err != nil {
		t.Fatalf("建 Agent 失败: %v", err)
	}
	// 直接插一行非法 CIDR 的网络（CreateNetwork 会校验，绕不过去）。
	if _, err := db.Exec(`INSERT INTO networks (id, name, cidr) VALUES ('net-bad', '坏网络', 'not-a-cidr')`); err != nil {
		t.Fatalf("插坏网络失败: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO agent_networks (agent_id, network_id) VALUES ('agent-ok', 'net-bad')`); err != nil {
		t.Fatalf("挂网络失败: %v", err)
	}
	_, err := AgentScopeCIDRs(repo, store, "agent-ok")
	if err == nil {
		t.Fatalf("非法网络 CIDR 应返回错误")
	}
	if !strings.Contains(err.Error(), "CIDR 非法") {
		t.Fatalf("错误应说明 CIDR 非法，got %v", err)
	}
}

func TestAgentScopeCIDRsValid(t *testing.T) {
	// 合法行为不变：subnet 进作用域；未声明任何网络时返回空
	// slice（调用方只做基线校验的已有回退）。
	db := setupScopeTestDB(t)
	repo := device.NewRepository(db)
	store := NewStore(db)
	if _, err := store.CreateAgentApproved("agent-ok", "好", "192.168.1.0/24"); err != nil {
		t.Fatalf("建 Agent 失败: %v", err)
	}
	scope, err := AgentScopeCIDRs(repo, store, "agent-ok")
	if err != nil {
		t.Fatalf("合法 subnet 不应报错: %v", err)
	}
	if len(scope) != 1 || scope[0].String() != "192.168.1.0/24" {
		t.Fatalf("作用域应为 [192.168.1.0/24]，got %v", scope)
	}

	if _, err := store.CreateAgentApproved("agent-empty", "空", ""); err != nil {
		t.Fatalf("建 Agent 失败: %v", err)
	}
	scope, err = AgentScopeCIDRs(repo, store, "agent-empty")
	if err != nil {
		t.Fatalf("空 subnet 不应报错: %v", err)
	}
	if len(scope) != 0 {
		t.Fatalf("未声明网络时作用域应为空，got %v", scope)
	}
}
