package device

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- v0.4.4.3 P1-01：Server 启动前检查数据库恢复残留 ----
//
// backup.sh 恢复状态机中断（断电/SIGKILL）会留下
// <db>.restore-in-progress / .restore-isolated-wal/-shm /
// .restore-staged-wal/-shm。Server 若抢先打开 DB 并创建新
// WAL/SHM，可判定的恢复状态会被搅乱。InitDB 必须在打开
// SQLite 前检查残留并拒绝；不删标记、不自动回滚/提交。

var restoreResidueSuffixes = []string{
	".restore-in-progress",
	".restore-isolated-wal",
	".restore-isolated-shm",
	".restore-staged-wal",
	".restore-staged-shm",
}

func TestInitDBRefusesRestoreResidue(t *testing.T) {
	for _, suffix := range restoreResidueSuffixes {
		t.Run(suffix, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "wakehub.db")
			if err := os.WriteFile(dbPath+suffix, []byte("residue"), 0o600); err != nil {
				t.Fatal(err)
			}
			db, err := InitDB(dbPath)
			if err == nil {
				db.Close()
				t.Fatalf("存在恢复残留 %s 时应拒绝打开数据库", suffix)
			}
			if !strings.Contains(err.Error(), "未完成的数据库恢复") ||
				!strings.Contains(err.Error(), suffix) {
				t.Fatalf("错误应指出残留文件与恢复指引，实际: %v", err)
			}
			// 拒绝时 DB 未被打开：数据库文件不得被创建，
			// 残留标记不得被删除。
			if _, statErr := os.Stat(dbPath); !os.IsNotExist(statErr) {
				t.Fatalf("拒绝启动时不应创建数据库文件，stat err=%v", statErr)
			}
			if _, statErr := os.Stat(dbPath + suffix); statErr != nil {
				t.Fatalf("残留标记不得被自动删除: %v", statErr)
			}
			// 清理残留后允许正常启动。
			if err := os.Remove(dbPath + suffix); err != nil {
				t.Fatal(err)
			}
			db, err = InitDB(dbPath)
			if err != nil {
				t.Fatalf("清理残留后应能打开: %v", err)
			}
			db.Close()
		})
	}
}

func TestInitDBRestoreResidueMultipleAndNormalWAL(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "wakehub.db")

	// 正常 WAL/SHM 不误判。
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(dbPath+suffix, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("正常 WAL/SHM 不应被误判为恢复残留: %v", err)
	}
	db.Close()

	// 多种残留同时存在：拒绝且错误列出全部。
	for _, suffix := range restoreResidueSuffixes {
		if err := os.WriteFile(dbPath+suffix, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if db, err := InitDB(dbPath); err == nil {
		db.Close()
		t.Fatalf("多残留时应拒绝")
	} else {
		for _, suffix := range restoreResidueSuffixes {
			if !strings.Contains(err.Error(), suffix) {
				t.Fatalf("错误应列出残留 %s，实际: %v", suffix, err)
			}
		}
	}
}

func TestInitDBRestoreResidueOtherDirAndStatError(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	// 残留只在 A 目录：B 的 DB 不受影响（按实际路径检查）。
	if err := os.WriteFile(filepath.Join(dirA, "wakehub.db.restore-in-progress"),
		[]byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := InitDB(filepath.Join(dirB, "wakehub.db"))
	if err != nil {
		t.Fatalf("其他目录的残留不应误伤本 DB: %v", err)
	}
	db.Close()
	if db, err := InitDB(filepath.Join(dirA, "wakehub.db")); err == nil {
		db.Close()
		t.Fatalf("本目录残留应拒绝")
	}

	// 无法确认标记状态（父路径是普通文件，stat 返回 ENOTDIR
	// 而非不存在）必须 fail-closed，不能放行。
	blocker := filepath.Join(dirB, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if db, err := InitDB(filepath.Join(blocker, "wakehub.db")); err == nil {
		db.Close()
		t.Fatalf("无法确认恢复标记状态时应 fail-closed 拒绝")
	}
}

// v0.4.4.3.1.1 P2-01：空数据库路径 fail-closed，不得解释为内存库。
func TestInitDBEmptyPathRejected(t *testing.T) {
	if db, err := InitDB(""); err == nil {
		db.Close()
		t.Fatalf("空数据库路径应拒绝初始化")
	}
}

// v0.4.4.3.1.1 P2-02：悬空符号链接形式的恢复标记同样拒绝启动。
func TestInitDBDanglingSymlinkResidueRejected(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "wakehub.db")
	link := dbPath + ".restore-in-progress"
	if err := os.Symlink(filepath.Join(dir, "nonexistent-target"), link); err != nil {
		t.Skipf("平台不支持创建符号链接，跳过: %v", err)
	}
	db, err := InitDB(dbPath)
	if err == nil {
		db.Close()
		t.Fatalf("悬空符号链接恢复标记应拒绝初始化")
	}
	if !strings.Contains(err.Error(), "wakehub.db.restore-in-progress") {
		t.Fatalf("错误信息应包含残留文件名: %v", err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("悬空符号链接不得被自动删除: %v", err)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("拒绝时不应创建数据库文件，stat err=%v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	db, err = InitDB(dbPath)
	if err != nil {
		t.Fatalf("删除链接后应允许正常初始化: %v", err)
	}
	db.Close()
}
