package db

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// restoreResidueSuffixes 是 backup.sh 恢复状态机在中断（断电/
// SIGKILL）时可能留下的未完成恢复标记后缀，与 scripts/backup.sh
// 中的命名保持一致（宿主机与命名卷同一套状态机）：
//
//	<db>.restore-in-progress    恢复进行中标记
//	<db>.restore-isolated-wal   旧库 WAL 隔离区
//	<db>.restore-isolated-shm   旧库 SHM 隔离区
//	<db>.restore-staged-wal     回滚待装回的快照 WAL
//	<db>.restore-staged-shm     回滚待装回的快照 SHM
//
// 正常数据库的 -wal/-shm 伴生文件不在此列，不会被误判。
var restoreResidueSuffixes = []string{
	".restore-in-progress",
	".restore-isolated-wal",
	".restore-isolated-shm",
	".restore-staged-wal",
	".restore-staged-shm",
}

// CheckRestoreResidue 在打开 SQLite 之前检查数据库路径旁是否
// 存在未完成的恢复残留（v0.4.4.3 P1-01）。
//
// 恢复中断后若 Server 抢先打开 DB，SQLite 会创建新的 WAL/SHM，
// 把原本可由 backup.sh 判定的恢复状态搅乱。发现任一残留即
// 拒绝启动：不打开 DB、不删除标记、不自动猜测回滚还是提交，
// 由管理员先运行 backup.sh restore 完成恢复或人工处理。
// 无法确认标记状态（权限错误等 stat 失败）同样 fail-closed。
// :memory: 无文件路径，直接放行。
func CheckRestoreResidue(dbPath string) error {
	if dbPath == "" {
		return fmt.Errorf("数据库路径为空，已拒绝启动；请配置 WAKEHUB_DB_PATH 或检查数据目录设置")
	}
	if dbPath == ":memory:" {
		return nil
	}
	var found []string
	for _, suffix := range restoreResidueSuffixes {
		residue := dbPath + suffix
		// Lstat：悬空符号链接形式的残留也算存在（与 backup.sh
		// 的 [ -e ] || [ -L ] 判定一致）。
		if _, err := os.Lstat(residue); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return fmt.Errorf("无法确认数据库恢复标记状态（%s: %w），已拒绝启动；请检查数据目录权限后重试，或先运行 backup.sh restore 完成恢复", residue, err)
		}
		found = append(found, residue)
	}
	if len(found) > 0 {
		return fmt.Errorf("检测到未完成的数据库恢复，WakeHub 已拒绝启动。残留文件: %s。请先运行 backup.sh restore 完成恢复或按恢复指引人工处理，不要手动删除标记或启动服务", strings.Join(found, ", "))
	}
	return nil
}
