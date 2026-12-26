#!/usr/bin/env bash
# WakeHub 备份 / 恢复脚本（M5，审计第 17 项）
#
# 用法：
#   scripts/backup.sh backup [目标目录]        # 备份数据库（+ .env + 密钥文件）为 tar.gz
#   scripts/backup.sh restore <备份包> [--include-env] [--include-secrets] [--force]
#   # 备份包也可以是裸数据库文件（如 Server 启动前自动生成的
#   # wakehub.db.migrate-bak-<时间戳>），restore 会直接用它。
#
# 备份内容：data/wakehub.db（在线安全备份，含 WAL 内容）、.env（若存在），
# 以及单容器模式的密钥文件 .secret_key/.enroll_token 与旧密钥备份（若存在；compose
# 模式没有这些文件，密钥在 .env 里）。
# 备份包权限 0600（内含数据库与密钥，请妥善保管）。
# 恢复前请先停止 WakeHub 服务（docker compose down 或 systemctl stop），
# 恢复后重启服务。恢复写入前会检测服务是否在跑：宿主机进程
# （pgrep wakehub-server）、运行中容器是否 bind mount 覆盖目标数据
# 目录（任意容器名，含父目录/单文件挂载）、是否挂载目标命名卷；
# Docker daemon 不可用或输出无法解析时无法确认停服，一律拒绝恢复
# （不静默放行）。无 docker 命令且数据目录附近无 compose 文件时按
# 宿主机原生部署处理（仍查进程，并明确提示）；有 compose 痕迹则
# 拒绝。确认服务已停的特殊场景可设 WAKEHUB_RESTORE_ALLOW_RUNNING=1
# 强制恢复（会警告，后果自负）。恢复文件保留现有文件属主（如容器
# 用户 10001）：同属主直接写，异属主须 chown 成功才写，chown 无
# 权限在写入前中止、原库完整保留（请用 sudo 运行恢复）。
# 恢复前先预检全部待恢复成员（数据库完整性+核心表
# schema、密钥/.env 为普通非空文件、归档成员名与类型合法），任一不合
# 规即拒绝且不改现役数据；写入前另存当前数据库为 .bak-<时间戳> 供
# 手工回滚，并把当前数据库/密钥/.env（将覆盖者）快照到临时目录，
# 写入中途任一步失败自动回滚到恢复前状态（命名卷形态尽力回滚并
# 明确日志；回滚也失败时保留快照并打印路径，切勿直接启动服务）。
# .env 默认不恢复（避免覆盖现役密钥），须显式加 --include-env。
# 密钥文件默认也不恢复（须与同包数据库配套使用），须显式加 --include-secrets。
#
# 数据库替换的断电安全顺序（宿主机与命名卷一致）：新库先写同目录
# 临时文件（权限/属主定稿 + fsync），回滚时快照的 -wal/-shm 先暂存
# 为 .restore-staged-*；再写标记文件 wakehub.db.restore-in-progress
# （记录新旧库 inode/size、临时文件名、暂存标志，fsync 文件与父
# 目录）；然后把旧 -wal/-shm 改名隔离为 .restore-isolated-* 并
# fsync 父目录；最后 rename 新库、fsync 父目录、装回暂存 sidecar
# （仅回滚）、删除隔离文件与标记并 fsync。任一时刻强杀/断电，
# 旧 WAL 都不会挂到新库上：下次运行 restore 时先按标记判定——
# 现役库 inode/size 等于旧库说明 rename 未提交，把隔离 sidecar
# 改回原名恢复旧状态；等于新库说明已提交，装回暂存 sidecar 并
# 清除隔离文件与标记；两者都不符、或只有隔离文件没有标记时
# 拒绝并要求手工处理，绝不猜。发现标记/隔离残留时切勿启动
# WakeHub 服务或打开数据库（会生成新 -wal/-shm 与隔离文件冲突），
# 先重跑一次 restore 让脚本恢复残留状态（密钥/.env 可能未恢复
# 完，重跑会一并补齐）。备份时发现标记/隔离残留同样拒绝。
#
# 数据库位置（v0.2.9 起支持两种部署形态）：
#   1. 宿主机文件：WAKEHUB_DB_PATH 指向的 ./data/wakehub.db 存在时直接备份；
#   2. Docker 命名卷：宿主机无此文件时，从命名卷备份（须有 docker 命令；
#      卷名默认为 <工程目录名>_wakehub_data，可用 WAKEHUB_VOLUME 覆盖）。
#      卷内数据库是 WAL 模式：先由一次性容器把 db/-wal/-shm 拷出，再在
#      宿主机用 sqlite3 或 python3 做 integrity_check + 一致备份；
#      校验失败则拒绝打包（大声失败，请停服务后重试）。
#   恢复同样分两种形态：宿主机文件直接覆盖；命名卷则要求 Server 已停，
#   由一次性容器把备份写回卷内（写前把卷内当前库另存为
#   <备份包>.pre-restore-<时间戳>.db）。
#
# 环境变量：
#   WAKEHUB_DB_PATH   数据库路径（默认 ./data/wakehub.db）
#   WAKEHUB_ENV_FILE  .env 路径（默认 ./.env）
#   WAKEHUB_VOLUME    数据卷名（默认 <工程目录名>_wakehub_data）
#   WAKEHUB_RESTORE_ALLOW_RUNNING=1
#                     跳过恢复前停服检测强制恢复（仅限确认服务不会
#                     写库时，后果自负）
set -euo pipefail

DB_PATH="${WAKEHUB_DB_PATH:-./data/wakehub.db}"
ENV_FILE="${WAKEHUB_ENV_FILE:-./.env}"
# 宿主机运行脚本的用户：一次性容器以 root 拷出的文件须改回该属主，
# 否则宿主机校验读不到（2026-11-06 晚 VM 实测：拷出的库是 root 属主
# 0600，sg 的 python3 报 unable to open database file）。
HOST_UID="$(id -u)"
HOST_GID="$(id -g)"

die() { echo "[backup] 错误：$*" >&2; exit 1; }
info() { echo "[backup] $*"; }

# 临时目录统一登记、退出时清理。回滚也失败时可注销登记，把含快照的
# 临时目录留给用户手工恢复（路径会明确打印）。
CLEANUP_DIRS=()
cleanup_tmpdirs() {
    local d
    if [ "${#CLEANUP_DIRS[@]}" -gt 0 ]; then
        for d in "${CLEANUP_DIRS[@]}"; do
            [ -n "$d" ] && rm -rf "$d"
        done
    fi
}
trap cleanup_tmpdirs EXIT
register_tmpdir() { CLEANUP_DIRS+=("$1"); }
unregister_tmpdir() {
    local kept=() d
    if [ "${#CLEANUP_DIRS[@]}" -gt 0 ]; then
        for d in "${CLEANUP_DIRS[@]}"; do
            [ "$d" = "$1" ] || kept+=("$d")
        done
    fi
    CLEANUP_DIRS=()
    if [ "${#kept[@]}" -gt 0 ]; then
        CLEANUP_DIRS=("${kept[@]}")
    fi
}
# 新建 0700 临时目录并登记清理，路径走全局变量（不用命令替换，
# 否则登记发生在子 shell 里、清理不到）。
NEW_TMPDIR=""
make_tmpdir() {
    NEW_TMPDIR="$(mktemp -d)" || die "无法创建临时目录"
    chmod 700 "$NEW_TMPDIR" || die "无法收紧临时目录权限：$NEW_TMPDIR"
    register_tmpdir "$NEW_TMPDIR"
}

# 旧 SECRET_KEY 备份的固定命名模式：.secret_key.bak-<安全后缀>。
# 后缀只允许字母数字与 ._-、首字符须为字母数字、不得含 ..；
# 备份与恢复都只接受这个模式，特殊文件名一律大声拒绝，
# 不靠未加引号分词硬撑。
is_old_secret_backup_name() {
    case "$1" in
        .secret_key.bak-*) ;;
        *) return 1 ;;
    esac
    local suffix="${1#.secret_key.bak-}"
    case "$suffix" in
        ""|*[!A-Za-z0-9._-]*|.*|*..*) return 1 ;;
    esac
    case "$suffix" in
        [A-Za-z0-9]*) return 0 ;;
        *) return 1 ;;
    esac
}

# 归档成员名白名单：数据库、.env、两个密钥文件、旧密钥备份。
is_allowed_archive_member() {
    case "$1" in
        wakehub.db|.env|.secret_key|.enroll_token) return 0 ;;
        *) is_old_secret_backup_name "$1" ;;
    esac
}

# 在线安全地拷一份数据库到目标文件。优先 sqlite3 CLI 的 .backup
#（联机一致）；其次 python3 的 sqlite3 backup API；最后退回 cp
#（须停服务，否则 WAL 未落盘的内容可能丢失）。
backup_db_file() {
    local src="$1" dest="$2"
    if command -v sqlite3 >/dev/null 2>&1; then
        sqlite3 "$src" ".backup '$dest'" || die "sqlite3 .backup 失败"
    elif command -v python3 >/dev/null 2>&1; then
        python3 - "$src" "$dest" <<'PYEOF' || die "python3 sqlite3 备份失败"
import sqlite3, sys
src, dest = sys.argv[1], sys.argv[2]
s = sqlite3.connect(f"file:{src}?mode=ro", uri=True)
d = sqlite3.connect(dest)
s.backup(d)
d.close(); s.close()
PYEOF
    else
        if [ -s "$src-wal" ]; then
            die "无 sqlite3/python3 且数据库存在非空 WAL，cp 会产出撕裂备份，已拒绝；请安装 sqlite3/python3 或停服务后待 WAL 落盘再重试"
        fi
        echo "[backup] 警告：无 sqlite3/python3，改用 cp——请先停止服务再备份" >&2
        cp "$src" "$dest" || die "cp 数据库失败"
        for suffix in -wal -shm; do
            if [ -e "$src$suffix" ] || [ -L "$src$suffix" ]; then
                cp "$src$suffix" "$dest$suffix" || die "cp 数据库 $suffix 失败，已中止备份"
            fi
        done
    fi
}

# 校验数据库副本：PRAGMA integrity_check 须返回 ok，且须是 WakeHub
# 数据库——核心表 users/devices/agents 齐全（与 internal/db/migrate.go
# 的基线回填判定一致，001_init.sql 起即有这三张表，老备份也满足），
# 并带关键列 users.username/password_hash、devices.mac、agents.name。
# 合法但错误/空的 SQLite（integrity_check 照样 ok）在此被拒绝，
# 不能拿别人的库覆盖现役库。只查最小可靠集合，不要求新版迁移表，
# 以免误拒旧版备份。
# 返回 0 通过；1 损坏/非 WakeHub schema；2 宿主机无 sqlite3/python3。
verify_db_copy() {
    local db="$1"
    if command -v sqlite3 >/dev/null 2>&1; then
        [ "$(sqlite3 "$db" "PRAGMA integrity_check;" 2>/dev/null)" = "ok" ] || return 1
        [ "$(sqlite3 "$db" "SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('users','devices','agents');" 2>/dev/null)" = "3" ] || return 1
        [ "$(sqlite3 "$db" "SELECT (SELECT count(*) FROM pragma_table_info('users') WHERE name IN ('username','password_hash')) + (SELECT count(*) FROM pragma_table_info('devices') WHERE name='mac') + (SELECT count(*) FROM pragma_table_info('agents') WHERE name='name');" 2>/dev/null)" = "4" ]
    elif command -v python3 >/dev/null 2>&1; then
        python3 - "$db" <<'PYEOF'
import sqlite3, sys
try:
    c = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
    row = c.execute("PRAGMA integrity_check").fetchone()
    if not row or row[0] != "ok":
        sys.exit(1)
    tables = c.execute(
        "SELECT count(*) FROM sqlite_master WHERE type='table' "
        "AND name IN ('users','devices','agents')").fetchone()[0]
    if tables != 3:
        sys.exit(1)
    cols = c.execute(
        "SELECT (SELECT count(*) FROM pragma_table_info('users') "
        "        WHERE name IN ('username','password_hash'))"
        "     + (SELECT count(*) FROM pragma_table_info('devices') WHERE name='mac')"
        "     + (SELECT count(*) FROM pragma_table_info('agents') WHERE name='name')"
    ).fetchone()[0]
    c.close()
    sys.exit(0 if cols == 4 else 1)
except sqlite3.DatabaseError:
    sys.exit(1)
PYEOF
    else
        return 2
    fi
}

# 解析一次性容器的 helper 镜像：优先 Agent 容器镜像（Alpine，含 sh/cp），
# 其次 Server 容器镜像；容器都不存在时（常见：docker compose down 后）
# 回落到本地已有镜像：wakehub:0.4.3、moyelab/wakehub:0.4.3（两种
# 部署形态的镜像名都认），再退一步认上一版 0.4.2 的同名镜像
# （升级途中 compose down、只有旧镜像在本地时仍能备份/恢复）；
# 只认本地已存在的镜像，绝不触发拉取。都没有则输出空并返回 1。
docker_helper_image() {
    local img="" candidate
    if docker ps -a --format '{{.Names}}' 2>/dev/null | grep -qx 'wakehub-agent-local'; then
        img="$(docker inspect --format='{{.Config.Image}}' wakehub-agent-local 2>/dev/null || true)"
    fi
    if [ -z "$img" ] && docker ps -a --format '{{.Names}}' 2>/dev/null | grep -qx 'wakehub-server'; then
        img="$(docker inspect --format='{{.Config.Image}}' wakehub-server 2>/dev/null || true)"
    fi
    if [ -z "$img" ]; then
        for candidate in wakehub:0.5.2 moyelab/wakehub:0.5.2 wakehub:0.5.1 moyelab/wakehub:0.5.1 wakehub:0.4.4.3 moyelab/wakehub:0.4.4.3 wakehub:0.4.4.1 moyelab/wakehub:0.4.4.1 wakehub:0.4.4 moyelab/wakehub:0.4.4 wakehub:0.4.3 moyelab/wakehub:0.4.3 wakehub:0.4.2 moyelab/wakehub:0.4.2; do
            if docker image inspect "$candidate" >/dev/null 2>&1; then
                img="$candidate"
                break
            fi
        done
    fi
    [ -n "$img" ] || return 1
    echo "$img"
}

# 数据卷名：WAKEHUB_VOLUME 优先，其次 COMPOSE_PROJECT_NAME，最后取工程目录名。
docker_volume_name() {
    echo "${WAKEHUB_VOLUME:-${COMPOSE_PROJECT_NAME:-$(basename "$PWD")}_wakehub_data}"
}

# 从命名卷把数据库（含 -wal/-shm）与单容器密钥文件拷到宿主机目录。
# 参数：卷名 目标目录 helper镜像 是否要求数据库存在(1/0) 是否拷密钥(1/0)。
# 已存在的 secret/旧密钥/wal/shm 复制失败一律大声失败（fail-closed），
# 绝不静默跳过生成缺密钥的备份/快照；源文件为符号链接或非普通文件、
# 旧密钥文件名不符合固定模式同样拒绝。拷出文件改回宿主机用户属主，
# 改属主失败也报错（否则宿主机校验读不到，见文件头 HOST_UID 说明）。
copy_state_from_volume() {
    local vol="$1" destdir="$2" helper="$3" require_db="$4" copy_secrets="$5"
    docker run --rm --entrypoint sh --user 0 \
        -e HOST_UID="$HOST_UID" -e HOST_GID="$HOST_GID" \
        -e REQUIRE_DB="$require_db" -e COPY_SECRETS="$copy_secrets" \
        -v "$vol:/data:ro" -v "$destdir:/out" "$helper" -c '
        set -eu
        # 上次恢复中断残留（标记/隔离 sidecar）时现役库可能缺 WAL
        # 内容，拷出备份/快照会静默漏事务：拒绝，先重跑 restore
        # 按标记恢复残留状态（restore 快照前已先恢复，故快照路径
        # 不会误伤）。
        for residue in /data/wakehub.db.restore-in-progress \
            /data/wakehub.db.restore-isolated-wal \
            /data/wakehub.db.restore-isolated-shm; do
            if [ -e "$residue" ] || [ -L "$residue" ]; then
                echo "[backup] 错误：数据卷内存在上次恢复中断残留：${residue##*/}，已拒绝备份/快照；请勿启动服务，先重跑一次 restore 按标记恢复残留状态" >&2
                exit 1
            fi
        done
        copy_one() {
            # $1=卷内文件名；存在则必须为普通非链接文件且复制成功。
            if [ -e "/data/$1" ] || [ -L "/data/$1" ]; then
                if [ ! -f "/data/$1" ] || [ -L "/data/$1" ]; then
                    echo "[backup] 错误：数据卷内 $1 不是普通文件（或为符号链接），已拒绝" >&2
                    exit 1
                fi
                # copy_one 在条件上下文被调用时 set -e 在函数内失效
                # （ash/bash 皆然），每步必须显式 exit，禁止静默。
                cp "/data/$1" "/out/$1" || exit 1
                chown "${HOST_UID:-0}:${HOST_GID:-0}" "/out/$1" || exit 1
                chmod 600 "/out/$1" || exit 1
                return 0
            fi
            return 1
        }
        if ! copy_one wakehub.db; then
            if [ "$REQUIRE_DB" = "1" ]; then
                echo "[backup] 错误：数据卷内没有 wakehub.db" >&2
                exit 1
            fi
        fi
        for s in -wal -shm; do
            copy_one "wakehub.db$s" || true
        done
        if [ "$COPY_SECRETS" = "1" ]; then
            for s in .secret_key .enroll_token; do
                copy_one "$s" || true
            done
            for f in /data/.secret_key.bak-*; do
                if [ ! -e "$f" ] && [ ! -L "$f" ]; then
                    continue
                fi
                name="${f##*/}"
                suffix="${name#.secret_key.bak-}"
                case "$suffix" in
                    ""|*[!A-Za-z0-9._-]*|.*|*..*)
                        echo "[backup] 错误：数据卷内旧密钥备份文件名不符合固定模式：$name，已拒绝" >&2
                        exit 1
                        ;;
                esac
                copy_one "$name" || true
            done
        fi
    ' || die "从数据卷复制数据库/密钥失败（已中止，未生成不完整备份/快照）"
    if [ "$require_db" = "1" ] && [ ! -f "$destdir/wakehub.db" ]; then
        die "数据卷内没有 wakehub.db"
    fi
}

# 从命名卷备份数据库到目标文件：拷出 → 校验 → 一致备份。
# scratch 为调用方提供的临时目录（由调用方负责清理）。
backup_db_from_volume() {
    local vol="$1" dest="$2" helper="$3" scratch="$4"
    mkdir -p "$scratch"
    # v0.2.9 问题 11：临时拷贝目录 0700（里面是数据库明文拷贝）。
    chmod 700 "$scratch"
    copy_state_from_volume "$vol" "$scratch" "$helper" 1 1
    [ -r "$scratch/wakehub.db" ] || die "拷出的数据库宿主机无法读取：$scratch/wakehub.db（属主/权限异常）"
    local rc=0
    verify_db_copy "$scratch/wakehub.db" || rc=$?
    if [ "$rc" -eq 1 ]; then
        die "从数据卷拷出的数据库校验失败（损坏或非 WakeHub schema，可能正在写入导致复制撕裂）：请先停掉 Server（docker compose --profile server --profile agent stop wakehub-server）再重试备份"
    elif [ "$rc" -eq 2 ]; then
        die "宿主机无 sqlite3/python3，无法校验卷内数据库备份"
    fi
    backup_db_file "$scratch/wakehub.db" "$dest"
}

# 命名卷内数据库替换事务的 sh 实现（一次性 helper 容器内运行，
# 与宿主机 swap_db_file/recover_db_swap_residue 同一状态机）：
# 临时文件定稿 -> 暂存 sidecar -> 标记 -> 隔离旧 sidecar ->
# rename 新库 -> 装回暂存 -> 清理隔离/标记。helper 镜像不保证
# 有 python3，持久化用 sync（全局刷盘，恢复不频繁）代替 fsync；
# 属主固定容器用户 10001。卷内现役库可以不存在（空卷首次恢复），
# 标记 old_inode/old_size 记 0/0 表示无旧库。
volume_swap_lib() {
    cat <<'VOLLIB'
VDB=/data/wakehub.db
vfault() {
    case "${WAKEHUB_RESTORE_FAULT_INJECT:-}" in
        prepared|isolated|replaced) ;;
        *) return 0 ;;
    esac
    if [ "$WAKEHUB_RESTORE_FAULT_INJECT" = "$1" ]; then
        echo "[backup] 故障注入：中断点 $1，模拟强杀/断电（SIGKILL 自杀）" >&2
        kill -9 $$
        exit 137
    fi
}
vid() {
    stat -c '%i %s' "$1" 2>/dev/null
}
vprepare() {
    # $1=源文件；结果 V_TMP。权限/属主定稿后 sync。
    V_TMP="$(mktemp /data/.wakehub-restore-tmp.XXXXXX)" || return 1
    cp "$1" "$V_TMP" || { rm -f "$V_TMP"; return 1; }
    chmod 600 "$V_TMP" || { rm -f "$V_TMP"; return 1; }
    chown 10001:10001 "$V_TMP" || { rm -f "$V_TMP"; return 1; }
    sync || { rm -f "$V_TMP"; return 1; }
    return 0
}
vrecover() {
    marker="$VDB.restore-in-progress"
    if [ ! -e "$marker" ] && [ ! -L "$marker" ]; then
        for suffix in -wal -shm; do
            if [ -e "$VDB.restore-isolated$suffix" ] || [ -L "$VDB.restore-isolated$suffix" ]; then
                echo "[backup] 错误：数据卷内发现 sidecar 隔离残留但没有标记文件：wakehub.db.restore-isolated$suffix，无法判定现役库新旧，已拒绝继续；请勿启动服务，手工确认后处理" >&2
                return 1
            fi
        done
        cleaned=0
        for suffix in -wal -shm; do
            if [ -e "$VDB.restore-staged$suffix" ] || [ -L "$VDB.restore-staged$suffix" ]; then
                rm -f "$VDB.restore-staged$suffix" || return 1
                cleaned=1
            fi
        done
        for path in /data/.wakehub-restore-tmp.*; do
            [ -e "$path" ] || [ -L "$path" ] || continue
            rm -f "$path" || return 1
            cleaned=1
        done
        if [ "$cleaned" -eq 1 ]; then
            sync || return 1
            echo "[backup] 提示：已清理数据卷内上次恢复中断留下的临时/暂存文件" >&2
        fi
        return 0
    fi
    if [ ! -f "$marker" ] || [ -L "$marker" ]; then
        echo "[backup] 错误：数据卷内恢复标记不是普通文件，已拒绝继续，请手工检查" >&2
        return 1
    fi
    m_version=""; m_old_inode=""; m_old_size=""; m_new_inode=""; m_new_size=""
    m_tmp=""; m_staged_wal=""; m_staged_shm=""
    while IFS='=' read -r key value || [ -n "$key" ]; do
        case "$key" in
            version) m_version="$value" ;;
            old_inode) m_old_inode="$value" ;;
            old_size) m_old_size="$value" ;;
            new_inode) m_new_inode="$value" ;;
            new_size) m_new_size="$value" ;;
            tmp) m_tmp="$value" ;;
            staged_wal) m_staged_wal="$value" ;;
            staged_shm) m_staged_shm="$value" ;;
            *) echo "[backup] 错误：数据卷内恢复标记含未知字段：$key，已拒绝继续" >&2; return 1 ;;
        esac
    done < "$marker"
    for field in "$m_old_inode" "$m_old_size" "$m_new_inode" "$m_new_size"; do
        case "$field" in
            ""|*[!0-9]*) echo "[backup] 错误：数据卷内恢复标记字段异常，已拒绝继续" >&2; return 1 ;;
        esac
    done
    [ "$m_version" = "1" ] || { echo "[backup] 错误：数据卷内恢复标记版本异常，已拒绝继续" >&2; return 1; }
    case "$m_tmp" in
        .wakehub-restore-tmp.*) ;;
        *) echo "[backup] 错误：数据卷内恢复标记临时文件名异常，已拒绝继续" >&2; return 1 ;;
    esac
    case "$m_tmp" in
        */*) echo "[backup] 错误：数据卷内恢复标记临时文件名异常，已拒绝继续" >&2; return 1 ;;
    esac
    case "$m_staged_wal" in 0|1) ;; *) echo "[backup] 错误：数据卷内恢复标记 staged_wal 异常" >&2; return 1 ;; esac
    case "$m_staged_shm" in 0|1) ;; *) echo "[backup] 错误：数据卷内恢复标记 staged_shm 异常" >&2; return 1 ;; esac
    cur_inode="0"; cur_size="0"
    if [ -e "$VDB" ] || [ -L "$VDB" ]; then
        if [ ! -f "$VDB" ] || [ -L "$VDB" ]; then
            echo "[backup] 错误：数据卷内现役数据库不是普通文件，已拒绝继续" >&2
            return 1
        fi
        cur="$(vid "$VDB")" || { echo "[backup] 错误：无法读取卷内数据库 inode/size" >&2; return 1; }
        cur_inode="${cur%% *}"; cur_size="${cur##* }"
    fi
    if [ "$cur_inode" = "$m_old_inode" ] && [ "$cur_size" = "$m_old_size" ]; then
        for suffix in -wal -shm; do
            if [ -e "$VDB.restore-isolated$suffix" ] || [ -L "$VDB.restore-isolated$suffix" ]; then
                if [ -e "$VDB$suffix" ] || [ -L "$VDB$suffix" ]; then
                    echo "[backup] 错误：卷内隔离 sidecar 与现役 sidecar 同时存在，已拒绝自动处理，请手工确认" >&2
                    return 1
                fi
                mv "$VDB.restore-isolated$suffix" "$VDB$suffix" || return 1
            fi
        done
        rm -f "$VDB.restore-staged-wal" "$VDB.restore-staged-shm" || return 1
        rm -f "/data/$m_tmp" || return 1
        rm -f "$marker" || return 1
        sync || return 1
        echo "[backup] 提示：上次卷内恢复在数据库替换提交前中断，已把隔离的旧 WAL/SHM 改回原名" >&2
        return 0
    fi
    if [ "$cur_inode" = "$m_new_inode" ] && [ "$cur_size" = "$m_new_size" ] && [ "$cur_inode" != "0" ]; then
        for suffix in -wal -shm; do
            if [ "$suffix" = "-wal" ]; then staged_flag="$m_staged_wal"; else staged_flag="$m_staged_shm"; fi
            if [ -e "$VDB.restore-staged$suffix" ] || [ -L "$VDB.restore-staged$suffix" ]; then
                [ "$staged_flag" = "1" ] || { echo "[backup] 错误：标记未记录暂存 sidecar 但文件存在，已拒绝自动处理" >&2; return 1; }
                if [ -e "$VDB$suffix" ] || [ -L "$VDB$suffix" ]; then
                    echo "[backup] 错误：卷内暂存 sidecar 与现役 sidecar 同时存在，已拒绝自动处理" >&2
                    return 1
                fi
                mv "$VDB.restore-staged$suffix" "$VDB$suffix" || return 1
            fi
        done
        rm -f "$VDB.restore-isolated-wal" "$VDB.restore-isolated-shm" || return 1
        rm -f "/data/$m_tmp" || return 1
        rm -f "$marker" || return 1
        sync || return 1
        echo "[backup] 提示：上次卷内恢复的数据库替换已提交但清理未完成，已清除隔离的旧 WAL/SHM 与标记；密钥可能未恢复完，如需补齐请重新运行 restore" >&2
        return 0
    fi
    echo "[backup] 错误：卷内现役数据库 inode/size 与恢复标记记录的新旧库都不符，已拒绝自动处理；请勿启动服务，手工确认后处理标记与隔离文件" >&2
    return 1
}
vswap() {
    # $1=新库源文件 $2=待装回 sidecar 源前缀（可空）
    src="$1"; staged_prefix="$2"
    for residue in "$VDB.restore-in-progress" "$VDB.restore-isolated-wal" \
        "$VDB.restore-isolated-shm" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"; do
        if [ -e "$residue" ] || [ -L "$residue" ]; then
            echo "[backup] 错误：数据卷内存在上次恢复残留，拒绝开始新的数据库替换：$residue" >&2
            return 1
        fi
    done
    old_id="0 0"
    if [ -e "$VDB" ] || [ -L "$VDB" ]; then
        if [ ! -f "$VDB" ] || [ -L "$VDB" ]; then
            echo "[backup] 错误：数据卷内现役数据库不是普通文件，拒绝替换" >&2
            return 1
        fi
        old_id="$(vid "$VDB")" || { echo "[backup] 错误：无法读取卷内数据库 inode/size" >&2; return 1; }
    fi
    vprepare "$src" || { echo "[backup] 错误：准备卷内恢复临时文件失败，现役库未修改" >&2; return 1; }
    tmp="$V_TMP"
    new_id="$(vid "$tmp")" || { rm -f "$tmp"; return 1; }
    staged_wal=0; staged_shm=0
    if [ -n "$staged_prefix" ]; then
        for suffix in -wal -shm; do
            if [ -e "$staged_prefix$suffix" ] || [ -L "$staged_prefix$suffix" ]; then
                if [ ! -f "$staged_prefix$suffix" ] || [ -L "$staged_prefix$suffix" ]; then
                    echo "[backup] 错误：待装回 sidecar 不是普通文件，已中止替换" >&2
                    rm -f "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"
                    return 1
                fi
                vprepare "$staged_prefix$suffix" || {
                    rm -f "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"
                    return 1
                }
                mv "$V_TMP" "$VDB.restore-staged$suffix" || {
                    rm -f "$V_TMP" "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"
                    return 1
                }
                if [ "$suffix" = "-wal" ]; then staged_wal=1; else staged_shm=1; fi
            fi
        done
        if [ "$staged_wal" -eq 1 ] || [ "$staged_shm" -eq 1 ]; then
            sync || { rm -f "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"; return 1; }
        fi
    fi
    marker_tmp="$(mktemp /data/.wakehub-restore-tmp.XXXXXX)" || {
        rm -f "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"
        return 1
    }
    if ! printf 'version=1\nold_inode=%s\nold_size=%s\nnew_inode=%s\nnew_size=%s\ntmp=%s\nstaged_wal=%s\nstaged_shm=%s\n' \
        "${old_id%% *}" "${old_id##* }" "${new_id%% *}" "${new_id##* }" \
        "${tmp##*/}" "$staged_wal" "$staged_shm" > "$marker_tmp"; then
        rm -f "$marker_tmp" "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"
        return 1
    fi
    chmod 600 "$marker_tmp" || { rm -f "$marker_tmp" "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"; return 1; }
    sync || { rm -f "$marker_tmp" "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"; return 1; }
    mv "$marker_tmp" "$VDB.restore-in-progress" || {
        rm -f "$marker_tmp" "$tmp" "$VDB.restore-staged-wal" "$VDB.restore-staged-shm"
        return 1
    }
    sync || { vrecover || true; return 1; }
    vfault prepared
    for suffix in -wal -shm; do
        if [ -e "$VDB$suffix" ] || [ -L "$VDB$suffix" ]; then
            if [ ! -f "$VDB$suffix" ] || [ -L "$VDB$suffix" ]; then
                echo "[backup] 错误：卷内数据库 $suffix 不是普通文件，拒绝替换" >&2
                vrecover || true
                return 1
            fi
            mv "$VDB$suffix" "$VDB.restore-isolated$suffix" || { vrecover || true; return 1; }
        fi
    done
    sync || { vrecover || true; return 1; }
    vfault isolated
    mv -f "$tmp" "$VDB" || {
        echo "[backup] 错误：卷内新数据库 rename 失败，正在按标记恢复旧库 sidecar" >&2
        vrecover || true
        return 1
    }
    sync || { vrecover || true; return 1; }
    for suffix in -wal -shm; do
        if [ -e "$VDB.restore-staged$suffix" ] || [ -L "$VDB.restore-staged$suffix" ]; then
            if [ -e "$VDB$suffix" ] || [ -L "$VDB$suffix" ]; then
                echo "[backup] 错误：装回暂存 sidecar 时现役 sidecar 已存在，残留与标记保留" >&2
                return 1
            fi
            mv "$VDB.restore-staged$suffix" "$VDB$suffix" || return 1
        fi
    done
    if [ "$staged_wal" -eq 1 ] || [ "$staged_shm" -eq 1 ]; then
        sync || { vrecover || true; return 1; }
    fi
    vfault replaced
    rm -f "$VDB.restore-isolated-wal" "$VDB.restore-isolated-shm" || {
        echo "[backup] 错误：卷内数据库已替换但删除隔离的旧 sidecar 失败，标记保留" >&2
        return 1
    }
    sync || return 1
    rm -f "$VDB.restore-in-progress" || {
        echo "[backup] 错误：卷内数据库已替换但删除恢复标记失败，下次 restore 会清理" >&2
        return 1
    }
    sync || return 1
    return 0
}
vwrite_one() {
    # $1=文件名，源在 /in，目标 /data；临时文件定稿后 rename。
    if [ ! -f "/in/$1" ] || [ -L "/in/$1" ]; then
        echo "[backup] 错误：待恢复文件 $1 不是普通文件，已中止写入" >&2
        return 1
    fi
    vprepare "/in/$1" || return 1
    mv -f "$V_TMP" "/data/$1" || { rm -f "$V_TMP"; return 1; }
    sync || return 1
    return 0
}
VOLLIB
}

# 把待恢复的数据库（+密钥，include_secrets=1 时）写回命名卷：
# 数据库走替换事务（旧 WAL/SHM 先隔离、标记、rename 提交、清理
# 隔离，见 volume_swap_lib），密钥临时文件定稿后 rename，权限
# 0600、属主 10001。目标为预置符号链接时 rename 直接替换链接
# 本身，绝不跟随写到卷外。返回非零表示写入中途失败，由调用方
# 回滚；本函数不 die。调用前须保证 Server 已停、成员已预检、
# 残留已恢复（cmd_restore 快照前已调 recover_volume_residue，
# 这里再 recover 一次兜底）。
write_restore_to_volume() {
    local vol="$1" srcdir="$2" helper="$3" include_secrets="$4" script
    script="$(volume_swap_lib)
        set -eu
        vrecover || exit 1
        vswap /in/wakehub.db '' || exit 1
        if [ \"\$INCLUDE_SECRETS\" = \"1\" ]; then
            for f in /in/.secret_key /in/.enroll_token /in/.secret_key.bak-*; do
                if [ ! -e \"\$f\" ] && [ ! -L \"\$f\" ]; then
                    continue
                fi
                name=\"\${f##*/}\"
                case \"\$name\" in
                    .secret_key.bak-*)
                        suffix=\"\${name#.secret_key.bak-}\"
                        case \"\$suffix\" in
                            \"\"|*[!A-Za-z0-9._-]*|.*|*..*)
                                echo \"[backup] 错误：旧密钥备份文件名不符合固定模式：\$name\" >&2
                                exit 1
                                ;;
                        esac
                        ;;
                esac
                vwrite_one \"\$name\" || exit 1
            done
        fi
    "
    docker run --rm --entrypoint sh --user 0 \
        -e INCLUDE_SECRETS="$include_secrets" \
        -e WAKEHUB_RESTORE_FAULT_INJECT="${WAKEHUB_RESTORE_FAULT_INJECT:-}" \
        -v "$vol:/data" -v "$srcdir:/in" "$helper" -c "$script"
}

# 命名卷残留恢复：快照/写入前按标记判定上次中断的替换事务
# （未提交改回隔离 sidecar、已提交清隔离/装暂存），判定不了
# 返回非零并打印原因，调用方拒绝继续。
recover_volume_residue() {
    local vol="$1" helper="$2" script
    script="$(volume_swap_lib)
        set -eu
        vrecover || exit 1
    "
    docker run --rm --entrypoint sh --user 0 \
        -e WAKEHUB_RESTORE_FAULT_INJECT= \
        -v "$vol:/data" "$helper" -c "$script"
}

# 命名卷回滚：先按标记恢复残留，再用同一替换事务把快照库写回
# （快照 WAL/SHM 暂存后于提交后装回），删掉恢复时新建、恢复前
# 不存在的文件（DELETE_NAMES，空格分隔，名字均已按固定模式
# 校验、无空格与通配符，此处有意分词）。快照无库（恢复前卷内
# 无库）时先删 sidecar 再删库并 sync，中断也不会留下孤儿 WAL
# 挂到后来新建的库上。尽力而为：任一步失败返回非零并保留日志，
# 由调用方保留快照供手工恢复。
rollback_volume() {
    local vol="$1" snapshotdir="$2" helper="$3" include_secrets="$4" delete_names="$5" script
    script="$(volume_swap_lib)
        set -eu
        vrecover || exit 1
        if [ -f /in/wakehub.db ]; then
            vswap /in/wakehub.db /in/wakehub.db || exit 1
        else
            rm -f /data/wakehub.db-wal /data/wakehub.db-shm
            sync
            rm -f /data/wakehub.db
            sync
        fi
        # DELETE_NAMES 已校验为固定模式文件名（无空格/通配符），有意分词。
        for name in \$DELETE_NAMES; do
            case \"\$name\" in
                wakehub.db|wakehub.db-wal|wakehub.db-shm) continue ;;
            esac
            rm -f \"/data/\$name\"
        done
        sync
        if [ \"\$INCLUDE_SECRETS\" = \"1\" ]; then
            for f in /in/.secret_key /in/.enroll_token /in/.secret_key.bak-*; do
                if [ ! -e \"\$f\" ] && [ ! -L \"\$f\" ]; then
                    continue
                fi
                vwrite_one \"\${f##*/}\" || exit 1
            done
        fi
    "
    docker run --rm --entrypoint sh --user 0 \
        -e WAKEHUB_RESTORE_FAULT_INJECT= \
        -e INCLUDE_SECRETS="$include_secrets" -e DELETE_NAMES="$delete_names" \
        -v "$vol:/data" -v "$snapshotdir:/in" "$helper" -c "$script"
}

# 把源目录里已存在的密钥文件（.secret_key/.enroll_token/旧密钥备份）
# 严格复制到目标目录（备份用）：存在却不是普通文件、为符号链接、
# 文件名不符合固定模式或复制失败，一律 die 中止——绝不静默跳过、
# 生成缺密钥却看似成功的备份包。
copy_secrets_strict() {
    local srcdir="$1" destdir="$2" secret src name
    for secret in .secret_key .enroll_token; do
        src="$srcdir/$secret"
        if [ -e "$src" ] || [ -L "$src" ]; then
            if [ ! -f "$src" ] || [ -L "$src" ]; then
                die "$src 不是普通文件（或为符号链接），已中止备份；请先处理该文件再重试"
            fi
            cp "$src" "$destdir/$secret" || die "复制 $secret 失败，已中止备份（不会生成缺密钥的备份包）"
            chmod 600 "$destdir/$secret" || die "收紧 $secret 副本权限失败，已中止备份"
        fi
    done
    for src in "$srcdir"/.secret_key.bak-*; do
        if [ ! -e "$src" ] && [ ! -L "$src" ]; then
            continue
        fi
        name="$(basename "$src")"
        is_old_secret_backup_name "$name" || die "旧密钥备份文件名不符合固定模式：$name，已中止备份；请改名或移走该文件再重试"
        if [ ! -f "$src" ] || [ -L "$src" ]; then
            die "$src 不是普通文件（或为符号链接），已中止备份；请先处理该文件再重试"
        fi
        cp "$src" "$destdir/$name" || die "复制 $name 失败，已中止备份（不会生成缺旧密钥的备份包）"
        chmod 600 "$destdir/$name" || die "收紧 $name 副本权限失败，已中止备份"
    done
}

# 生成未被占用的路径（同名已存在或为符号链接时加 -1/-2…后缀），
# 结果走全局变量 UNIQUE_PATH。避免同秒备份/恢复互相覆盖 .bak。
UNIQUE_PATH=""
unique_path() {
    local base="$1" n=0
    UNIQUE_PATH="$base"
    while [ -e "$UNIQUE_PATH" ] || [ -L "$UNIQUE_PATH" ]; do
        n=$((n + 1))
        UNIQUE_PATH="$base-$n"
    done
}

cmd_backup() {
    local dest_dir="${1:-./backups}"
    local use_volume=0 vol="" helper=""
    if { [ -e "$DB_PATH" ] || [ -L "$DB_PATH" ]; } && [ ! -f "$DB_PATH" ]; then
        die "数据库路径不是普通文件：$DB_PATH"
    fi
    if [ ! -f "$DB_PATH" ]; then
        if [ -e "$DB_PATH.restore-in-progress" ] || [ -L "$DB_PATH.restore-in-progress" ] \
            || [ -e "$DB_PATH.restore-isolated-wal" ] || [ -L "$DB_PATH.restore-isolated-wal" ] \
            || [ -e "$DB_PATH.restore-isolated-shm" ] || [ -L "$DB_PATH.restore-isolated-shm" ]; then
            die "宿主机数据库不存在但发现上次恢复中断残留（$DB_PATH.restore-*），已拒绝备份；请勿启动服务，手工确认现役库去向后处理残留"
        fi
        # 宿主机无数据库文件：Docker 命名卷部署，先校验前置条件。
        use_volume=1
        command -v docker >/dev/null 2>&1 || die "数据库不存在：$DB_PATH，且未找到 docker，无法从命名卷备份"
        vol="$(docker_volume_name)"
        docker volume inspect "$vol" >/dev/null 2>&1 || die "未找到数据卷 $vol（宿主机也无 $DB_PATH）"
        # 命名卷备份是拷出三文件再校验，服务在跑时可能撕裂：拒绝并
        # 要求停服（宿主机形态走 sqlite 在线备份，不受此限）。
        if [ "${WAKEHUB_BACKUP_ALLOW_RUNNING:-}" != "1" ]; then
            local _names _cid _mounts
            _names="$(docker ps --format '{{.Names}}' 2>/dev/null || true)"
            if printf '%s\n' "$_names" | grep -qxE 'wakehub|wakehub-server|wakehub-agent-local'; then
                die "WakeHub 容器正在运行，命名卷备份可能撕裂，已拒绝：请先停止服务再备份（或设 WAKEHUB_BACKUP_ALLOW_RUNNING=1 强行备份，后果自负）"
            fi
            for _cid in $(docker ps -q 2>/dev/null || true); do
                _mounts="$(docker inspect --format '{{range .Mounts}}{{.Name}} {{end}}' "$_cid" 2>/dev/null || true)"
                case " $_mounts " in
                    *" $vol "*) die "有运行中容器挂载数据卷 $vol，命名卷备份可能撕裂，已拒绝：请先停止该容器再备份" ;;
                esac
            done
        fi
        helper="$(docker_helper_image)" || die "找不到可用的 helper 镜像：需要 wakehub-agent-local 或 wakehub-server 容器，或本地存在 wakehub:0.5.2 / moyelab/wakehub:0.5.2（或旧版 0.5.1/0.4.4.3/0.4.4.1/0.4.4/0.4.3/0.4.2）镜像（docker compose down 后请先 up 再备份/恢复）"
    fi
    mkdir -p "$dest_dir" || die "无法创建目标目录：$dest_dir"
    # v0.2.9 问题 11：备份目录 0700（备份包内是数据库与 .env）；
    # 目标就是当前目录/根目录时不擅自改其权限。
    if [ "$dest_dir" != "." ] && [ "$dest_dir" != "/" ]; then
        chmod 700 "$dest_dir" || die "无法收紧备份目录权限：$dest_dir"
    fi
    local stamp
    stamp="$(date +%Y%m%d-%H%M%S)"
    make_tmpdir
    local work="$NEW_TMPDIR"
    if [ "$use_volume" = 1 ]; then
        info "宿主机无数据库文件，从数据卷 $vol 备份……"
        backup_db_from_volume "$vol" "$work/wakehub.db" "$helper" "$work/volcopy"
        # 命名卷形态：密钥文件已由 copy_state_from_volume 拷到 volcopy，
        # 再严格复制进打包目录（复制失败中止，不静默缺密钥）。
        copy_secrets_strict "$work/volcopy" "$work"
    else
        check_no_db_swap_residue "$DB_PATH"
        backup_db_file "$DB_PATH" "$work/wakehub.db"
        # 宿主机文件形态：单容器模式的密钥文件与数据库同目录。
        copy_secrets_strict "$(dirname "$DB_PATH")" "$work"
    fi
    # 打包前校验备份出的数据库：损坏或非 WakeHub schema 不打包。
    # 无 sqlite3/python3 时无法校验（cp 兜底路径）：大声警告后继续，
    # 恢复时仍会强制校验，届时需要装上其中之一。
    local verify_rc=0
    verify_db_copy "$work/wakehub.db" || verify_rc=$?
    if [ "$verify_rc" -eq 1 ]; then
        die "备份出的数据库校验失败（损坏或非 WakeHub schema），未生成备份包；请先停服务后重试"
    elif [ "$verify_rc" -eq 2 ]; then
        echo "[backup] 警告：宿主机无 sqlite3/python3，本次备份未经完整性/schema 校验" >&2
    fi
    chmod 600 "$work/wakehub.db" || die "收紧数据库副本权限失败，已中止备份"
    if [ -f "$ENV_FILE" ]; then
        cp "$ENV_FILE" "$work/.env" || die "复制 .env 失败，已中止备份"
        chmod 600 "$work/.env" || die "收紧 .env 副本权限失败，已中止备份"
    elif [ -e "$ENV_FILE" ] || [ -L "$ENV_FILE" ]; then
        die ".env 路径不是普通文件：$ENV_FILE，已中止备份"
    else
        info "未找到 $ENV_FILE，备份包内不含 .env"
    fi
    # 备份包成员：数据库必含；.env 与密钥文件仅在存在时打包。
    # 密钥文件恢复时默认不恢复（与 .env 同理），须显式 --include-secrets。
    # 成员名走数组传给 tar，不靠未加引号分词（特殊文件名已在前面拒绝）。
    local members=("wakehub.db") secret_path
    [ -f "$work/.env" ] && members+=(".env")
    for secret in .secret_key .enroll_token; do
        [ -f "$work/$secret" ] && members+=("$secret")
    done
    for secret_path in "$work"/.secret_key.bak-*; do
        [ -f "$secret_path" ] && members+=("$(basename "$secret_path")")
    done
    unique_path "$dest_dir/wakehub-backup-$stamp.tar.gz"
    local archive="$UNIQUE_PATH"
    if ! tar -czf "$archive" -C "$work" "${members[@]}"; then
        rm -f "$archive"
        die "打包备份失败，未保留不完整备份包"
    fi
    if ! chmod 600 "$archive"; then
        rm -f "$archive"
        die "收紧备份包权限失败，未保留备份包"
    fi
    info "备份完成：$archive"
}

# --- 恢复状态（全局，供写入/回滚函数共用，避免数组传参） ---
ARCHIVE_MEMBERS=()
RESTORE_SECRET_NAMES=()
ROLLBACK_SECRET_NAMES=()
ROLLBACK_DELETE_NAMES=()
RESTORE_INCLUDE_SECRETS=0
RESTORE_INCLUDE_ENV=0
RESTORE_USE_VOLUME=0
RESTORE_VOL=""
RESTORE_HELPER=""
RESTORE_DATA_DIR=""
RESTORE_EXTRACT_DIR=""
RESTORE_ROLLBACK_DIR=""
RESTORE_WORK_DIR=""
RESTORE_ENV_EXISTED=0
RESTORE_DB_EXISTED=1
RESTORE_DELETE_NAMES_STR=""

# 校验并解包 tar.gz 备份：成员名只接受白名单（wakehub.db/.env/
# .secret_key/.enroll_token/.secret_key.bak-<安全后缀>，可带 ./ 前缀），
# 成员类型只接受普通文件——符号链接、硬链接、目录、设备等一律拒绝，
# 且在解包前就拒绝；解包后再复查无链接/目录/多余文件。
# 结果成员名（已去 ./ 前缀）存入全局 ARCHIVE_MEMBERS。
validate_and_extract_archive() {
    local archive="$1" extract_dir="$2"
    local listing types name type_line member existing dup extra file_count
    local count_names count_types
    listing="$(tar -tzf "$archive" 2>/dev/null)" || die "备份包无法列出成员（不是有效的 tar.gz）：$archive"
    types="$(tar -tvzf "$archive" 2>/dev/null)" || die "备份包无法列出成员类型：$archive"
    [ -n "$listing" ] || die "备份包为空，已拒绝恢复"
    count_names="$(printf '%s\n' "$listing" | wc -l | tr -d ' ')"
    count_types="$(printf '%s\n' "$types" | wc -l | tr -d ' ')"
    [ "$count_names" = "$count_types" ] || die "备份包成员列表异常（成员名可能含换行），已拒绝恢复"
    ARCHIVE_MEMBERS=()
    while IFS= read -r name <&3 && IFS= read -r type_line <&4; do
        case "$name" in
            ./*) name="${name#./}" ;;
        esac
        if [ -z "$name" ] || [ "$name" = "." ]; then
            [ "${type_line:0:1}" = "d" ] || die "备份包含异常成员，已拒绝恢复"
            continue
        fi
        is_allowed_archive_member "$name" || die "备份包含不允许的成员名：$name（只接受 wakehub.db、.env、.secret_key、.enroll_token、.secret_key.bak-<安全后缀>），已拒绝恢复"
        case "${type_line:0:1}" in
            -) ;;
            l) die "备份包成员 $name 是符号链接，已拒绝恢复" ;;
            h) die "备份包成员 $name 是硬链接，已拒绝恢复" ;;
            *) die "备份包成员 $name 不是普通文件，已拒绝恢复" ;;
        esac
        dup=0
        if [ "${#ARCHIVE_MEMBERS[@]}" -gt 0 ]; then
            for existing in "${ARCHIVE_MEMBERS[@]}"; do
                [ "$existing" = "$name" ] && dup=1
            done
        fi
        [ "$dup" -eq 0 ] || die "备份包含重复成员：$name，已拒绝恢复"
        ARCHIVE_MEMBERS+=("$name")
    done 3<<<"$listing" 4<<<"$types"
    [ "${#ARCHIVE_MEMBERS[@]}" -gt 0 ] || die "备份包内没有可恢复文件，已拒绝恢复"
    tar -xzf "$archive" -C "$extract_dir" || die "解包失败：$archive"
    extra="$(find "$extract_dir" -mindepth 1 ! -type f -print -quit)"
    [ -z "$extra" ] || die "解包后发现非普通文件：$extra，已拒绝恢复"
    file_count="$(find "$extract_dir" -mindepth 1 -type f | wc -l | tr -d ' ')"
    [ "$file_count" -eq "${#ARCHIVE_MEMBERS[@]}" ] || die "解包后文件数与归档成员数不一致，已拒绝恢复"
    for member in "${ARCHIVE_MEMBERS[@]}"; do
        if [ ! -f "$extract_dir/$member" ] || [ -L "$extract_dir/$member" ]; then
            die "解包后成员 $member 不是普通文件，已拒绝恢复"
        fi
        chmod 600 "$extract_dir/$member" || die "收紧解包文件 $member 权限失败，已拒绝恢复"
    done
}

# 预检一个将要覆盖/新建的宿主机目标文件：已存在则必须为普通文件、
# 非符号链接且可写；不存在则父目录必须存在且可写。任一不合规 die，
# 保证问题在写入前暴露，而不是写到一半才失败。
preflight_dest_file() {
    local path="$1" label="$2" parent
    if [ -e "$path" ] || [ -L "$path" ]; then
        if [ ! -f "$path" ] || [ -L "$path" ]; then
            die "$label 目标不是普通文件（或为符号链接）：$path，已拒绝恢复；请先处理该路径"
        fi
        [ -w "$path" ] || die "$label 目标不可写：$path，已拒绝恢复"
    else
        parent="$(dirname "$path")"
        [ -d "$parent" ] || die "$label 目标目录不存在：$parent，已拒绝恢复"
        [ -w "$parent" ] || die "$label 目标目录不可写：$parent，已拒绝恢复"
    fi
}


# 文件属主 "uid:gid"（GNU stat / BSD stat 都认）；读不到或格式异常
# 返回非零，调用方大声失败，绝不猜属主。
file_owner() {
    local owner
    owner="$(stat -c '%u:%g' "$1" 2>/dev/null)" \
        || owner="$(stat -f '%u:%g' "$1" 2>/dev/null)" \
        || return 1
    case "$owner" in
        ""|*[!0-9:]*|:*|*:|*:*:*) return 1 ;;
    esac
    echo "$owner"
}

# 属主保留预检（写入前）：目标已存在且属主与当前用户不同时，先在
# 同目录用临时文件实测能否 chown 成目标属主（如 bind mount 场景
# 数据库属主容器用户 10001、恢复以普通用户运行）。不能则在改动
# 任何现役文件前 die 中止，原库完整保留；同属主直接放行，不做
# 无谓 chown。atomic_write_file 写入时仍严格复核（防预检后变化）。
preflight_owner_preservation() {
    local path="$1" label="$2" owner dir probe
    [ -e "$path" ] || return 0
    owner="$(file_owner "$path")" \
        || die "无法读取 $label 现有文件属主：$path，已拒绝恢复（当前数据未修改）"
    [ "$owner" = "$HOST_UID:$HOST_GID" ] && return 0
    dir="$(dirname "$path")"
    probe="$(mktemp "$dir/.wakehub-owner-probe.XXXXXX")" \
        || die "无法在 $dir 创建属主探测临时文件，已拒绝恢复（当前数据未修改）"
    if ! chown "$owner" "$probe" 2>/dev/null; then
        rm -f "$probe"
        die "$label 现有文件属主为 $owner，与当前用户 $HOST_UID:$HOST_GID 不同，且当前用户无权把恢复文件改成该属主（chown 失败），已拒绝恢复，当前数据未修改；请用 sudo 运行恢复（容器部署属主通常为 10001，恢复后须保持，否则服务写不了库）"
    fi
    rm -f "$probe"
}

# 路径绝对化+词法规范化：相对路径按 $PWD 补全，去尾斜杠，折叠
# //、/./ 与 ../（不访问文件系统，符号链接由 canonical_path 处理）。
normalize_path() {
    local path="$1" part joined=""
    case "$path" in
        /*) ;;
        *) path="$PWD/$path" ;;
    esac
    local raw=() stack=()
    IFS='/' read -r -a raw <<< "$path"
    if [ "${#raw[@]}" -gt 0 ]; then
        for part in "${raw[@]}"; do
            case "$part" in
                ""|.) ;;
                ..)
                    if [ "${#stack[@]}" -gt 0 ]; then
                        stack=("${stack[@]:0:${#stack[@]}-1}")
                    fi
                    ;;
                *) stack+=("$part") ;;
            esac
        done
    fi
    if [ "${#stack[@]}" -eq 0 ]; then
        echo "/"
        return 0
    fi
    for part in "${stack[@]}"; do
        joined="$joined/$part"
    done
    echo "$joined"
}

# 路径规范化并尽力解析符号链接：目录本身或文件所在目录存在时用
# pwd -P 解析（数据目录是符号链接、挂载源经符号链接指向数据目录
# 都能对齐）；不存在的路径（如已失效的挂载源）只做词法规范化。
canonical_path() {
    local path dir base resolved
    path="$(normalize_path "$1")"
    if [ -d "$path" ]; then
        if resolved="$(cd -- "$path" 2>/dev/null && pwd -P)"; then
            echo "$resolved"
            return 0
        fi
    elif [ -e "$path" ] || [ -L "$path" ]; then
        dir="$(dirname "$path")"
        base="$(basename "$path")"
        if resolved="$(cd -- "$dir" 2>/dev/null && pwd -P)"; then
            echo "${resolved%/}/$base"
            return 0
        fi
    fi
    echo "$path"
}

# $1 是否覆盖 $2：相等、或是 $2 的父目录（均为已规范化绝对路径）。
path_covers() {
    [ "$1" = "$2" ] && return 0
    [ "$1" = "/" ] && return 0
    case "$2" in
        "$1"/*) return 0 ;;
    esac
    return 1
}

# fsync 一个文件或目录。优先 python3 精确 fsync；无 python3 时退回
# 全局 sync（刷全部文件系统，恢复不频繁，可接受）。失败返回非零，
# 调用方大声失败——fsync 不成功时 rename 的断电持久性无保证，
# 绝不静默当作成功。
fsync_path() {
    if command -v python3 >/dev/null 2>&1; then
        python3 - "$1" <<'PYEOF'
import os, sys
fd = os.open(sys.argv[1], os.O_RDONLY)
try: os.fsync(fd)
finally: os.close(fd)
PYEOF
    else
        sync
    fi
}

# 文件 "inode size"（GNU stat / BSD stat 都认）；读不到或格式异常
# 返回非零。标记文件靠它区分 rename 前/后：新旧库临时文件与现役
# 库 inode 天然不同，rename 原子地把现役路径指向新 inode。
file_inode_size() {
    local out inode size
    out="$(stat -c '%i %s' "$1" 2>/dev/null)" \
        || out="$(stat -f '%i %z' "$1" 2>/dev/null)" \
        || return 1
    inode="${out%% *}"
    size="${out##* }"
    case "$inode" in ""|*[!0-9]*) return 1 ;; esac
    case "$size" in ""|*[!0-9]*) return 1 ;; esac
    echo "$inode $size"
}

# 测试用故障注入钩子（默认关闭）：WAKEHUB_RESTORE_FAULT_INJECT
# 精确等于某个固定中断点名时，脚本立即 SIGKILL 自杀，模拟强杀/
# 断电后进程不复存在（trap 不运行）。钩子只能触发自杀，不能改
# 路径、不能执行命令；能设置该环境变量者本就能控制本次调用，
# 不构成额外权限。生产环境不要设置。
fault_inject_point() {
    case "${WAKEHUB_RESTORE_FAULT_INJECT:-}" in
        prepared|isolated|replaced) ;;
        *) return 0 ;;
    esac
    if [ "$WAKEHUB_RESTORE_FAULT_INJECT" = "$1" ]; then
        echo "[backup] 故障注入：中断点 $1，模拟强杀/断电（SIGKILL 自杀）" >&2
        kill -KILL $$
        # kill 失败时也不许继续执行。
        exit 137
    fi
}

# 准备同目录临时文件：cp 源文件、权限定稿 0600、属主定稿（$3 非空
# 时必须改成该属主并校验，chown 失败大声失败、绝不忽略）、fsync
# 文件内容。结果路径走全局 PREPARED_TMP。权限/属主在 rename 前
# 定稿，rename 后不再 chmod——提交后不存在“权限修改失败”窗口。
# 失败返回非零且不留临时文件，此时目标文件未被触碰。
PREPARED_TMP=""
prepare_tmp_file() {
    local src="$1" dir="$2" owner="${3:-}" tmp tmp_owner
    PREPARED_TMP=""
    tmp="$(mktemp "$dir/.wakehub-restore-tmp.XXXXXX")" || {
        echo "[backup] 错误：无法在 $dir 创建恢复临时文件，已中止写入，原文件未修改" >&2
        return 1
    }
    if ! cp "$src" "$tmp"; then
        echo "[backup] 错误：复制恢复文件失败，已中止写入，原文件未修改：$src" >&2
        rm -f "$tmp"; return 1
    fi
    if ! chmod 600 "$tmp"; then
        echo "[backup] 错误：收紧恢复临时文件权限失败，已中止写入，原文件未修改：$tmp" >&2
        rm -f "$tmp"; return 1
    fi
    if [ -n "$owner" ]; then
        tmp_owner="$(file_owner "$tmp")" || { rm -f "$tmp"; return 1; }
        if [ "$tmp_owner" != "$owner" ]; then
            if ! chown "$owner" "$tmp"; then
                echo "[backup] 错误：无法把恢复文件属主改为现有文件属主 $owner，已中止写入，原文件未修改；请用 sudo 运行恢复" >&2
                rm -f "$tmp"; return 1
            fi
            tmp_owner="$(file_owner "$tmp")" || { rm -f "$tmp"; return 1; }
            if [ "$tmp_owner" != "$owner" ]; then
                echo "[backup] 错误：恢复文件属主校验失败（期望 $owner，实际 $tmp_owner），已中止写入，原文件未修改" >&2
                rm -f "$tmp"; return 1
            fi
        fi
    fi
    if ! fsync_path "$tmp"; then
        echo "[backup] 错误：恢复临时文件 fsync 失败，已中止写入，原文件未修改：$tmp" >&2
        rm -f "$tmp"; return 1
    fi
    PREPARED_TMP="$tmp"
    return 0
}

# 原子写：同目录临时文件（权限/属主定稿 + fsync）+ rename + 父目录
# fsync，避免原地截断 cp 在中断时留下撕裂文件，也避免断电后
# rename 本身丢失。目标已存在时保留其属主（bind mount 场景数据库
# 属主容器用户 10001）。父目录 fsync 失败时 rename 已提交，返回
# 非零由调用方回滚并大声报告，不假装成功。
atomic_write_file() {
    local src="$1" dest="$2" dir owner=""
    dir="$(dirname "$dest")"
    if [ -e "$dest" ]; then
        owner="$(file_owner "$dest")" || {
            echo "[backup] 错误：无法读取现有文件属主，已中止写入，原文件未修改：$dest" >&2
            return 1
        }
    fi
    prepare_tmp_file "$src" "$dir" "$owner" || return 1
    mv -f "$PREPARED_TMP" "$dest" || {
        echo "[backup] 错误：恢复文件 rename 失败，已中止写入，原文件未修改：$dest" >&2
        rm -f "$PREPARED_TMP"; return 1
    }
    if ! fsync_path "$dir"; then
        echo "[backup] 错误：恢复文件已 rename 但父目录 fsync 失败，断电持久性无保证：$dest" >&2
        return 1
    fi
    return 0
}

# --- 数据库替换事务（WAL/SHM 断电安全）---
# 伴生文件命名（均与数据库同目录，SQLite 只认 <db>-wal/<db>-shm，
# 以下名字不会被 SQLite 当作 sidecar 打开）：
#   <db>.restore-in-progress   标记：新旧库 inode/size、临时文件名、
#                              暂存 sidecar 标志
#   <db>.restore-isolated-wal/-shm  旧库的 WAL/SHM 隔离区
#   <db>.restore-staged-wal/-shm    回滚时待装回的快照 WAL/SHM
# 顺序见文件头。核心不变量：新库 rename 提交前，旧 sidecar 已不在
# <db>-wal/-shm 位置；提交后旧 sidecar 只在隔离区，永不改回。
# 因此任何中断点下打开现役库都不会误用旧 WAL：未提交时现役库是
# 旧库（缺 WAL 时只是少了未 checkpoint 的事务，库本身一致，
# 隔离区保留着 WAL 待恢复）；已提交时现役库是新库且无旧 sidecar。

# 清理无标记时的无害残留：暂存 sidecar 与恢复临时文件从未被
# SQLite 引用，删除安全。隔离文件无标记时来源不明（无法判定
# 现役库是新是旧），拒绝并要求手工处理，绝不猜、绝不删。
# 返回 0 表示状态干净（或已清理/已恢复），1 表示拒绝/失败。
recover_db_swap_residue() {
    local dest="$1" dir marker suffix path
    dir="$(dirname "$dest")"
    marker="$dest.restore-in-progress"
    if [ ! -e "$marker" ] && [ ! -L "$marker" ]; then
        for suffix in -wal -shm; do
            path="$dest.restore-isolated$suffix"
            if [ -e "$path" ] || [ -L "$path" ]; then
                echo "[backup] 错误：发现数据库 sidecar 隔离残留但没有标记文件：$path，无法判定现役库是恢复前还是恢复后的库，已拒绝继续；请勿启动 WakeHub 服务或打开数据库，手工确认现役库版本后：若现役库是旧库，把隔离文件改回 $dest$suffix；若现役库是新库，删除隔离文件" >&2
                return 1
            fi
        done
        local cleaned=0
        for suffix in -wal -shm; do
            path="$dest.restore-staged$suffix"
            if [ -e "$path" ] || [ -L "$path" ]; then
                if [ -d "$path" ] && [ ! -L "$path" ]; then
                    echo "[backup] 错误：暂存 sidecar 残留是目录，拒绝自动清理：$path" >&2
                    return 1
                fi
                rm -f "$path" || {
                    echo "[backup] 错误：清理暂存 sidecar 残留失败：$path" >&2
                    return 1
                }
                cleaned=1
            fi
        done
        for path in "$dir"/.wakehub-restore-tmp.*; do
            [ -e "$path" ] || [ -L "$path" ] || continue
            if [ -d "$path" ] && [ ! -L "$path" ]; then
                echo "[backup] 错误：恢复临时文件残留是目录，拒绝自动清理：$path" >&2
                return 1
            fi
            rm -f "$path" || {
                echo "[backup] 错误：清理恢复临时文件残留失败：$path" >&2
                return 1
            }
            cleaned=1
        done
        if [ "$cleaned" -eq 1 ]; then
            fsync_path "$dir" || {
                echo "[backup] 错误：清理残留后父目录 fsync 失败：$dir" >&2
                return 1
            }
            echo "[backup] 提示：已清理上次恢复中断留下的临时/暂存文件（未触碰现役库与其 WAL/SHM）" >&2
        fi
        return 0
    fi
    # 有标记：严格解析，任一字段异常即拒绝手工处理。
    if [ ! -f "$marker" ] || [ -L "$marker" ]; then
        echo "[backup] 错误：数据库恢复标记不是普通文件：$marker，已拒绝继续，请手工检查数据目录" >&2
        return 1
    fi
    local m_version="" m_old_inode="" m_old_size="" m_new_inode="" m_new_size=""
    local m_tmp="" m_staged_wal="" m_staged_shm="" key value
    while IFS='=' read -r key value || [ -n "$key" ]; do
        case "$key" in
            version) m_version="$value" ;;
            old_inode) m_old_inode="$value" ;;
            old_size) m_old_size="$value" ;;
            new_inode) m_new_inode="$value" ;;
            new_size) m_new_size="$value" ;;
            tmp) m_tmp="$value" ;;
            staged_wal) m_staged_wal="$value" ;;
            staged_shm) m_staged_shm="$value" ;;
            *) echo "[backup] 错误：数据库恢复标记含未知字段：$key（$marker），已拒绝继续，请手工检查" >&2; return 1 ;;
        esac
    done < "$marker"
    local field
    for field in "$m_old_inode" "$m_old_size" "$m_new_inode" "$m_new_size"; do
        case "$field" in
            ""|*[!0-9]*)
                echo "[backup] 错误：数据库恢复标记字段异常（$marker），已拒绝继续，请手工检查" >&2
                return 1 ;;
        esac
    done
    if [ "$m_version" != "1" ]; then
        echo "[backup] 错误：数据库恢复标记版本异常：$m_version（$marker），已拒绝继续，请手工检查" >&2
        return 1
    fi
    case "$m_tmp" in
        .wakehub-restore-tmp.*) ;;
        *) echo "[backup] 错误：数据库恢复标记临时文件名异常：$m_tmp，已拒绝继续，请手工检查" >&2; return 1 ;;
    esac
    case "$m_tmp" in
        */*) echo "[backup] 错误：数据库恢复标记临时文件名异常：$m_tmp，已拒绝继续，请手工检查" >&2; return 1 ;;
    esac
    case "$m_staged_wal" in 0|1) ;; *) echo "[backup] 错误：数据库恢复标记 staged_wal 异常，已拒绝继续" >&2; return 1 ;; esac
    case "$m_staged_shm" in 0|1) ;; *) echo "[backup] 错误：数据库恢复标记 staged_shm 异常，已拒绝继续" >&2; return 1 ;; esac
    if [ ! -f "$dest" ] || [ -L "$dest" ]; then
        echo "[backup] 错误：存在恢复标记但现役数据库不存在或不是普通文件：$dest，已拒绝继续；请勿启动服务，手工检查数据目录（标记 $marker、隔离文件 $dest.restore-isolated-wal/-shm）" >&2
        return 1
    fi
    local cur cur_inode cur_size
    cur="$(file_inode_size "$dest")" || {
        echo "[backup] 错误：无法读取现役数据库 inode/size：$dest，已拒绝继续" >&2
        return 1
    }
    cur_inode="${cur%% *}"
    cur_size="${cur##* }"
    local staged_flag
    if [ "$cur_inode" = "$m_old_inode" ] && [ "$cur_size" = "$m_old_size" ]; then
        # rename 未提交：现役库是旧库，把隔离 sidecar 改回原名。
        for suffix in -wal -shm; do
            path="$dest.restore-isolated$suffix"
            if [ -e "$path" ] || [ -L "$path" ]; then
                if [ -e "$dest$suffix" ] || [ -L "$dest$suffix" ]; then
                    echo "[backup] 错误：隔离 sidecar 与现役 sidecar 同时存在（$path 与 $dest$suffix），可能已在残留状态下启动过服务/打开过数据库，已拒绝自动处理；请勿启动服务，手工确认哪份 WAL 属于现役库" >&2
                    return 1
                fi
                mv "$path" "$dest$suffix" || {
                    echo "[backup] 错误：把隔离 sidecar 改回原名失败：$path -> $dest$suffix，残留保留，请手工处理" >&2
                    return 1
                }
            fi
        done
        for suffix in -wal -shm; do
            rm -f "$dest.restore-staged$suffix" || {
                echo "[backup] 错误：清理暂存 sidecar 失败：$dest.restore-staged$suffix" >&2
                return 1
            }
        done
        rm -f "$dir/$m_tmp" || {
            echo "[backup] 错误：清理恢复临时文件失败：$dir/$m_tmp" >&2
            return 1
        }
        rm -f "$marker" || {
            echo "[backup] 错误：删除恢复标记失败：$marker" >&2
            return 1
        }
        fsync_path "$dir" || {
            echo "[backup] 错误：残留恢复后父目录 fsync 失败：$dir" >&2
            return 1
        }
        echo "[backup] 提示：上次恢复在数据库替换提交前中断，已把隔离的旧 WAL/SHM 改回原名，现役库为恢复前状态" >&2
        return 0
    fi
    if [ "$cur_inode" = "$m_new_inode" ] && [ "$cur_size" = "$m_new_size" ]; then
        # rename 已提交：现役库是新库。装回暂存 sidecar（回滚场景，
        # 属于新库），删除隔离的旧 sidecar（属于旧库，绝不改回）。
        for suffix in -wal -shm; do
            if [ "$suffix" = "-wal" ]; then staged_flag="$m_staged_wal"; else staged_flag="$m_staged_shm"; fi
            path="$dest.restore-staged$suffix"
            if [ -e "$path" ] || [ -L "$path" ]; then
                if [ "$staged_flag" != "1" ]; then
                    echo "[backup] 错误：标记未记录暂存 sidecar 但文件存在：$path，已拒绝自动处理，请手工检查" >&2
                    return 1
                fi
                if [ -e "$dest$suffix" ] || [ -L "$dest$suffix" ]; then
                    echo "[backup] 错误：暂存 sidecar 与现役 sidecar 同时存在（$path 与 $dest$suffix），已拒绝自动处理，请手工确认" >&2
                    return 1
                fi
                mv "$path" "$dest$suffix" || {
                    echo "[backup] 错误：装回暂存 sidecar 失败：$path -> $dest$suffix，残留保留，请手工处理" >&2
                    return 1
                }
            fi
        done
        for suffix in -wal -shm; do
            path="$dest.restore-isolated$suffix"
            if [ -e "$path" ] || [ -L "$path" ]; then
                rm -f "$path" || {
                    echo "[backup] 错误：删除隔离的旧 sidecar 失败：$path，残留保留（不影响现役库，但请手工删除）" >&2
                    return 1
                }
            fi
        done
        if [ -e "$dir/$m_tmp" ] || [ -L "$dir/$m_tmp" ]; then
            echo "[backup] 警告：数据库已提交但临时文件仍存在（文件系统目录状态异常），删除之：$dir/$m_tmp" >&2
            rm -f "$dir/$m_tmp" || return 1
        fi
        rm -f "$marker" || {
            echo "[backup] 错误：删除恢复标记失败：$marker" >&2
            return 1
        }
        fsync_path "$dir" || {
            echo "[backup] 错误：残留恢复后父目录 fsync 失败：$dir" >&2
            return 1
        }
        echo "[backup] 提示：上次恢复的数据库替换已提交但清理未完成，已清除隔离的旧 WAL/SHM 与标记；现役库为上次恢复的新库，密钥/.env 可能未恢复完，如需补齐请重新运行 restore" >&2
        return 0
    fi
    echo "[backup] 错误：现役数据库 inode/size（$cur_inode/$cur_size）与恢复标记记录的新旧库（旧 $m_old_inode/$m_old_size、新 $m_new_inode/$m_new_size）都不符，可能在残留状态下被替换过，已拒绝自动处理；请勿启动服务，手工确认现役库版本后处理标记 $marker 与隔离文件 $dest.restore-isolated-wal/-shm" >&2
    return 1
}

# 数据库替换事务：把 $1（新库文件）原子替换到 $2；$3 非空时为
# 待装回 sidecar 的源前缀（如回滚快照 .../wakehub.db，其 -wal/-shm
# 属于新库，提交后才装回；恢复场景传空，新库为自包含单文件）。
# 宿主机形态要求现役库已存在（恢复/回滚均然）。任一步 handled
# 失败都先尝试按标记恢复残留状态再返回非零；恢复也失败时残留
# 与标记保留并大声报告，绝不简单删除掩盖。强杀/断电不依赖 trap：
# 残留由下次 restore 的 recover_db_swap_residue 按标记判定。
swap_db_file() {
    local src="$1" dest="$2" staged_prefix="${3:-}" dir owner suffix path
    dir="$(dirname "$dest")"
    if [ ! -f "$dest" ] || [ -L "$dest" ]; then
        echo "[backup] 错误：现役数据库不存在或不是普通文件，拒绝替换：$dest" >&2
        return 1
    fi
    # 残留未清时拒绝开始新事务（调用方应先 recover）。
    if [ -e "$dest.restore-in-progress" ] || [ -L "$dest.restore-in-progress" ] \
        || [ -e "$dest.restore-isolated-wal" ] || [ -L "$dest.restore-isolated-wal" ] \
        || [ -e "$dest.restore-isolated-shm" ] || [ -L "$dest.restore-isolated-shm" ] \
        || [ -e "$dest.restore-staged-wal" ] || [ -L "$dest.restore-staged-wal" ] \
        || [ -e "$dest.restore-staged-shm" ] || [ -L "$dest.restore-staged-shm" ]; then
        echo "[backup] 错误：数据目录存在上次恢复残留（标记/隔离/暂存文件），拒绝开始新的数据库替换：$dest.restore-*" >&2
        return 1
    fi
    owner="$(file_owner "$dest")" || {
        echo "[backup] 错误：无法读取现役数据库属主，拒绝替换：$dest" >&2
        return 1
    }
    local old_id new_id
    old_id="$(file_inode_size "$dest")" || {
        echo "[backup] 错误：无法读取现役数据库 inode/size，拒绝替换：$dest" >&2
        return 1
    }
    # 1. 准备新库临时文件（权限/属主定稿 + fsync）。
    prepare_tmp_file "$src" "$dir" "$owner" || return 1
    local tmp="$PREPARED_TMP"
    new_id="$(file_inode_size "$tmp")" || {
        echo "[backup] 错误：无法读取恢复临时文件 inode/size，已中止替换，现役库未修改" >&2
        rm -f "$tmp"; return 1
    }
    # 2. 暂存待装回 sidecar（回滚场景）：先写临时文件再 rename 到
    #    暂存名并 fsync，提交前绝不出现在 <db>-wal/-shm 位置。
    local staged_wal=0 staged_shm=0
    if [ -n "$staged_prefix" ]; then
        for suffix in -wal -shm; do
            if [ -e "$staged_prefix$suffix" ] || [ -L "$staged_prefix$suffix" ]; then
                if [ ! -f "$staged_prefix$suffix" ] || [ -L "$staged_prefix$suffix" ]; then
                    echo "[backup] 错误：待装回 sidecar 不是普通文件，已中止替换，现役库未修改：$staged_prefix$suffix" >&2
                    rm -f "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
                    return 1
                fi
                if ! prepare_tmp_file "$staged_prefix$suffix" "$dir" "$owner"; then
                    rm -f "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
                    return 1
                fi
                if ! mv "$PREPARED_TMP" "$dest.restore-staged$suffix"; then
                    echo "[backup] 错误：暂存 sidecar rename 失败，已中止替换，现役库未修改" >&2
                    rm -f "$PREPARED_TMP" "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
                    return 1
                fi
                if [ "$suffix" = "-wal" ]; then staged_wal=1; else staged_shm=1; fi
            fi
        done
        if [ "$staged_wal" -eq 1 ] || [ "$staged_shm" -eq 1 ]; then
            if ! fsync_path "$dir"; then
                echo "[backup] 错误：暂存 sidecar 后父目录 fsync 失败，已中止替换，现役库未修改" >&2
                rm -f "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
                return 1
            fi
        fi
    fi
    # 3. 写标记（临时文件 + rename + fsync 文件与父目录）。标记
    #    落盘后任何中断都可按 inode 判定提交与否。
    local marker_tmp
    marker_tmp="$(mktemp "$dir/.wakehub-restore-tmp.XXXXXX")" || {
        echo "[backup] 错误：无法创建恢复标记临时文件，已中止替换，现役库未修改" >&2
        rm -f "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
        return 1
    }
    if ! printf 'version=1\nold_inode=%s\nold_size=%s\nnew_inode=%s\nnew_size=%s\ntmp=%s\nstaged_wal=%s\nstaged_shm=%s\n' \
        "${old_id%% *}" "${old_id##* }" "${new_id%% *}" "${new_id##* }" \
        "$(basename "$tmp")" "$staged_wal" "$staged_shm" > "$marker_tmp"; then
        echo "[backup] 错误：写恢复标记失败，已中止替换，现役库未修改" >&2
        rm -f "$marker_tmp" "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
        return 1
    fi
    if ! chmod 600 "$marker_tmp" || ! fsync_path "$marker_tmp"; then
        echo "[backup] 错误：恢复标记权限/fsync 失败，已中止替换，现役库未修改" >&2
        rm -f "$marker_tmp" "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
        return 1
    fi
    if ! mv "$marker_tmp" "$dest.restore-in-progress"; then
        echo "[backup] 错误：恢复标记 rename 失败，已中止替换，现役库未修改" >&2
        rm -f "$marker_tmp" "$tmp" "$dest.restore-staged-wal" "$dest.restore-staged-shm"
        return 1
    fi
    if ! fsync_path "$dir"; then
        echo "[backup] 错误：恢复标记落盘后父目录 fsync 失败，正在按标记恢复残留状态" >&2
        recover_db_swap_residue "$dest" || true
        return 1
    fi
    fault_inject_point prepared
    # 4. 隔离旧 sidecar 并 fsync 父目录。此后打开现役库（旧库）
    #    不会带旧 WAL，新库提交后旧 WAL 也只在隔离区。
    for suffix in -wal -shm; do
        path="$dest$suffix"
        if [ -e "$path" ] || [ -L "$path" ]; then
            if [ ! -f "$path" ] || [ -L "$path" ]; then
                echo "[backup] 错误：数据库 $suffix 不是普通文件，拒绝替换：$path，正在按标记恢复残留状态" >&2
                recover_db_swap_residue "$dest" || true
                return 1
            fi
            if ! mv "$path" "$dest.restore-isolated$suffix"; then
                echo "[backup] 错误：隔离旧 sidecar 失败：$path，正在按标记恢复残留状态" >&2
                recover_db_swap_residue "$dest" || true
                return 1
            fi
        fi
    done
    if ! fsync_path "$dir"; then
        echo "[backup] 错误：隔离旧 sidecar 后父目录 fsync 失败，正在按标记恢复残留状态" >&2
        recover_db_swap_residue "$dest" || true
        return 1
    fi
    fault_inject_point isolated
    # 5. 提交：rename 新库 + 父目录 fsync。
    if ! mv -f "$tmp" "$dest"; then
        echo "[backup] 错误：新数据库 rename 失败，正在按标记恢复旧库 sidecar" >&2
        recover_db_swap_residue "$dest" || true
        return 1
    fi
    if ! fsync_path "$dir"; then
        echo "[backup] 错误：新数据库已 rename 但父目录 fsync 失败，断电持久性无保证，正在按标记完成清理" >&2
        recover_db_swap_residue "$dest" || true
        return 1
    fi
    # 6. 装回暂存 sidecar（回滚场景，属于新库）并 fsync。
    for suffix in -wal -shm; do
        path="$dest.restore-staged$suffix"
        if [ -e "$path" ] || [ -L "$path" ]; then
            if [ -e "$dest$suffix" ] || [ -L "$dest$suffix" ]; then
                echo "[backup] 错误：装回暂存 sidecar 时现役 sidecar 已存在：$dest$suffix，残留与标记保留，请手工确认" >&2
                return 1
            fi
            if ! mv "$path" "$dest$suffix"; then
                echo "[backup] 错误：装回暂存 sidecar 失败：$path，残留与标记保留，下次 restore 会按标记补装" >&2
                return 1
            fi
        fi
    done
    if [ "$staged_wal" -eq 1 ] || [ "$staged_shm" -eq 1 ]; then
        if ! fsync_path "$dir"; then
            echo "[backup] 错误：装回暂存 sidecar 后父目录 fsync 失败，正在按标记完成清理" >&2
            recover_db_swap_residue "$dest" || true
            return 1
        fi
    fi
    fault_inject_point replaced
    # 7. 清理隔离文件与标记并 fsync。清理失败不掩盖：返回非零，
    #    标记保留，下次 restore 按已提交状态清理。
    for suffix in -wal -shm; do
        path="$dest.restore-isolated$suffix"
        if [ -e "$path" ] || [ -L "$path" ]; then
            if ! rm -f "$path"; then
                echo "[backup] 错误：数据库已替换但删除隔离的旧 sidecar 失败：$path，标记保留，下次 restore 会清理" >&2
                return 1
            fi
        fi
    done
    if ! fsync_path "$dir"; then
        echo "[backup] 错误：清理隔离文件后父目录 fsync 失败，标记保留，下次 restore 会清理" >&2
        return 1
    fi
    if ! rm -f "$dest.restore-in-progress"; then
        echo "[backup] 错误：数据库已替换但删除恢复标记失败：$dest.restore-in-progress，下次 restore 会清理" >&2
        return 1
    fi
    if ! fsync_path "$dir"; then
        echo "[backup] 错误：删除恢复标记后父目录 fsync 失败" >&2
        return 1
    fi
    return 0
}

# 备份前残留检查（宿主机形态）：标记/隔离残留时现役库可能缺
# WAL 内容，联机备份会静默漏掉未 checkpoint 事务，拒绝备份，
# 先重跑 restore 恢复残留状态。
check_no_db_swap_residue() {
    local dest="$1" suffix
    if [ -e "$dest.restore-in-progress" ] || [ -L "$dest.restore-in-progress" ]; then
        die "发现上次恢复中断的标记文件：$dest.restore-in-progress，现役库状态待恢复，已拒绝备份；请勿启动服务，先重跑一次 restore 让脚本按标记恢复残留状态"
    fi
    for suffix in -wal -shm; do
        if [ -e "$dest.restore-isolated$suffix" ] || [ -L "$dest.restore-isolated$suffix" ]; then
            die "发现数据库 sidecar 隔离残留：$dest.restore-isolated$suffix，已拒绝备份；请勿启动服务或打开数据库，手工确认现役库版本后处理隔离文件"
        fi
    done
}

# 检测 WakeHub 服务是否在跑（恢复写入前调用，在跑则拒绝，避免活 WAL
# checkpoint 把恢复成果覆盖回去）：
#   1. 宿主机进程 pgrep wakehub-server（原生部署；bind mount 容器内
#      进程宿主机 pgrep 看不到，靠第 2 步补齐）。无 pgrep 时退 ps，
#      两者皆无则无法确认、拒绝。
#   2. Docker 运行中容器枚举：任一容器（不限名字）的挂载 Source
#      覆盖目标数据库文件/数据目录（bind mount 数据目录、其父目录、
#      单文件挂载都算；路径规范化并解析符号链接），或挂载目标命名
#      卷，即拒绝。无关挂载放行，容器已停（不在运行列表）放行。
#   3. Docker 命令存在但 daemon 不可用、inspect 失败或输出无法解析
#      时无法确认停服，拒绝（不静默放行）。
#   4. 无 docker 命令：数据目录或其父目录有 compose 文件、设了
#      WAKEHUB_VOLUME、或脚本自身在容器内（/.dockerenv）时疑似
#      Docker 部署却无法核查，拒绝；否则按宿主机原生部署处理，
#      第 1 步进程检测已过，明确提示后放行——没装 Docker 的机器
#      上不可能有容器在挂载数据目录，原生部署不被误伤。
# WAKEHUB_RESTORE_ALLOW_RUNNING=1 可绕过全部检测（仅限确认服务不
# 会写库的特殊场景，会警告，后果自负）。
check_service_not_running() {
    local use_volume="$1" vol="${2:-}"
    if [ "${WAKEHUB_RESTORE_ALLOW_RUNNING:-}" = "1" ]; then
        echo "[backup] 警告：WAKEHUB_RESTORE_ALLOW_RUNNING=1，跳过服务在跑检测，服务若在写库恢复成果可能被覆盖" >&2
        return 0
    fi
    if command -v pgrep >/dev/null 2>&1; then
        local pid
        for pid in $(pgrep -f 'wakehub-server' 2>/dev/null || true); do
            [ "$pid" = "$$" ] && continue
            die "检测到 wakehub-server 进程正在运行（PID $pid），已拒绝恢复：请先停止 WakeHub 服务再恢复"
        done
    elif command -v ps >/dev/null 2>&1; then
        if ps -eo args= 2>/dev/null | grep -q '[w]akehub-server'; then
            die "检测到 wakehub-server 进程正在运行，已拒绝恢复：请先停止 WakeHub 服务再恢复"
        fi
    else
        die "无法确认 WakeHub 服务是否停止：宿主机无 pgrep/ps，已拒绝恢复；确认已停服可设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）"
    fi
    if ! command -v docker >/dev/null 2>&1; then
        if [ "$use_volume" -eq 1 ]; then
            die "未找到 docker 命令，无法确认数据卷 $vol 是否有运行中容器挂载，已拒绝恢复；确认已停服可设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）"
        fi
        local data_dir parent trace
        data_dir="$(dirname "$DB_PATH")"
        parent="$(dirname "$data_dir")"
        for trace in \
            "$data_dir/docker-compose.yml" "$data_dir/docker-compose.yaml" \
            "$data_dir/compose.yml" "$data_dir/compose.yaml" \
            "$parent/docker-compose.yml" "$parent/docker-compose.yaml" \
            "$parent/compose.yml" "$parent/compose.yaml"; do
            if [ -e "$trace" ]; then
                die "无法确认 WakeHub 服务是否停止：未找到 docker 命令，但数据目录附近存在 $trace，疑似 Docker 部署，bind mount 容器是否在跑无从核查，已拒绝恢复；请修复 docker 后重试，或确认容器已停后设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）"
            fi
        done
        if [ -n "${WAKEHUB_VOLUME:-}" ] || [ -e /.dockerenv ]; then
            die "无法确认 WakeHub 服务是否停止：未找到 docker 命令，但存在 Docker 部署痕迹（WAKEHUB_VOLUME 已设或脚本在容器内运行），容器是否在跑无从核查，已拒绝恢复；确认已停服可设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）"
        fi
        echo "[backup] 提示：未找到 docker 命令且数据目录附近无 compose 文件，按宿主机原生部署处理（已确认无 wakehub-server 进程）" >&2
        return 0
    fi
    local cids cid inspect_out line first cname mtype msource mname
    local db_file data_dir_canon src_canon
    db_file="$(canonical_path "$DB_PATH")"
    data_dir_canon="$(dirname "$db_file")"
    if ! cids="$(docker ps -q 2>/dev/null)"; then
        die "无法确认 WakeHub 服务是否停止：docker ps 失败（Docker daemon 不可用或无权限），已拒绝恢复；请修复 Docker 并停掉容器后重试，或确认服务已停后设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）"
    fi
    # cids 为容器 ID 列表，有意分词。
    for cid in $cids; do
        if ! inspect_out="$(docker inspect --format '{{.Name}}{{"\n"}}{{range .Mounts}}{{.Type}}{{"\t"}}{{.Source}}{{"\t"}}{{.Name}}{{"\n"}}{{end}}' "$cid" 2>/dev/null)"; then
            die "无法确认 WakeHub 服务是否停止：docker inspect 容器 $cid 失败，已拒绝恢复；请重试，或确认服务已停后设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）"
        fi
        first=1
        cname=""
        while IFS= read -r line; do
            if [ "$first" -eq 1 ]; then
                first=0
                case "$line" in
                    /*) cname="${line#/}" ;;
                    *) die "无法确认 WakeHub 服务是否停止：docker inspect 容器 $cid 输出无法解析，已拒绝恢复；确认服务已停可设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）" ;;
                esac
                continue
            fi
            [ -n "$line" ] || continue
            IFS=$'\t' read -r mtype msource mname <<< "$line"
            case "$mtype" in
                bind|volume|tmpfs|npipe|cluster) ;;
                *) die "无法确认 WakeHub 服务是否停止：docker inspect 容器 $cid 输出无法解析（挂载类型异常），已拒绝恢复；确认服务已停可设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）" ;;
            esac
            if [ "$use_volume" -eq 1 ] && [ "$mtype" = "volume" ] && [ "$mname" = "$vol" ]; then
                die "运行中容器 $cname 挂载数据卷 $vol，已拒绝恢复：请先停止该容器（docker stop $cname）再恢复"
            fi
            if [ "$use_volume" -eq 0 ] && [ -n "$msource" ]; then
                src_canon="$(canonical_path "$msource")"
                if path_covers "$src_canon" "$db_file" \
                    || path_covers "$src_canon" "$data_dir_canon"; then
                    die "运行中容器 $cname 挂载了数据库目录（$mtype mount 源 $msource 覆盖 $data_dir_canon），已拒绝恢复：请先停止该容器（docker stop $cname）再恢复"
                fi
            fi
        done <<< "$inspect_out"
        if [ "$first" -eq 1 ]; then
            die "无法确认 WakeHub 服务是否停止：docker inspect 容器 $cid 输出为空、无法解析，已拒绝恢复；确认服务已停可设 WAKEHUB_RESTORE_ALLOW_RUNNING=1 强制恢复（后果自负）"
        fi
    done
}

# 宿主机形态写入：数据库走替换事务（旧 WAL/SHM 先隔离、rename
# 提交、清理隔离，见 swap_db_file），密钥走原子写。权限/属主在
# rename 前定稿，提交后不再 chmod。任一步失败返回非零（不 die），
# 由调用方回滚。
restore_host_files() {
    local name
    swap_db_file "$RESTORE_EXTRACT_DIR/wakehub.db" "$DB_PATH" "" || return 1
    if [ "$RESTORE_INCLUDE_SECRETS" -eq 1 ] && [ "${#RESTORE_SECRET_NAMES[@]}" -gt 0 ]; then
        for name in "${RESTORE_SECRET_NAMES[@]}"; do
            atomic_write_file "$RESTORE_EXTRACT_DIR/$name" "$RESTORE_DATA_DIR/$name" || return 1
        done
    fi
    return 0
}

# 宿主机形态回滚：先按标记恢复上次替换残留（若有），再用同一
# 替换事务把快照库写回、快照 WAL/SHM 暂存后于提交后装回，删掉
# 恢复时新建的密钥文件。尽力完成每一步，任一步失败返回非零。
rollback_host_files() {
    local rc=0 name
    recover_db_swap_residue "$DB_PATH" || rc=1
    if [ -f "$RESTORE_ROLLBACK_DIR/wakehub.db" ]; then
        swap_db_file "$RESTORE_ROLLBACK_DIR/wakehub.db" "$DB_PATH" \
            "$RESTORE_ROLLBACK_DIR/wakehub.db" || rc=1
    else
        echo "[backup] 错误：回滚快照内没有数据库，无法回滚数据库" >&2
        rc=1
    fi
    if [ "$RESTORE_INCLUDE_SECRETS" -eq 1 ]; then
        if [ "${#ROLLBACK_DELETE_NAMES[@]}" -gt 0 ]; then
            for name in "${ROLLBACK_DELETE_NAMES[@]}"; do
                rm -f "$RESTORE_DATA_DIR/$name" || rc=1
            done
        fi
        if [ "${#ROLLBACK_SECRET_NAMES[@]}" -gt 0 ]; then
            for name in "${ROLLBACK_SECRET_NAMES[@]}"; do
                atomic_write_file "$RESTORE_ROLLBACK_DIR/$name" "$RESTORE_DATA_DIR/$name" || rc=1
            done
        fi
    fi
    return "$rc"
}

restore_env_file() {
    atomic_write_file "$RESTORE_EXTRACT_DIR/.env" "$ENV_FILE" || return 1
    return 0
}

rollback_env_file() {
    local rc=0
    if [ "$RESTORE_ENV_EXISTED" -eq 1 ]; then
        atomic_write_file "$RESTORE_ROLLBACK_DIR/.env" "$ENV_FILE" || rc=1
    else
        rm -f "$ENV_FILE" || rc=1
    fi
    return "$rc"
}

# 回滚也失败时保留快照：优先复制到 $1 目录下（0700），复制不了就
# 注销临时目录清理、把快照留在原地。路径一律明确打印。
preserve_rollback_snapshot() {
    local parent="$1" preserved
    preserved="$parent/.wakehub-restore-rollback-$(date +%Y%m%d-%H%M%S)-$$"
    if [ ! -e "$preserved" ] && [ ! -L "$preserved" ] \
        && cp -a "$RESTORE_ROLLBACK_DIR" "$preserved" 2>/dev/null; then
        chmod 700 "$preserved" 2>/dev/null || true
        echo "[backup] 恢复前快照已保留在：$preserved（内含数据库与密钥，请妥善保管，手工恢复后删除）" >&2
        return 0
    fi
    unregister_tmpdir "$RESTORE_WORK_DIR"
    echo "[backup] 恢复前快照保留在临时目录：$RESTORE_ROLLBACK_DIR（内含数据库与密钥，请立即另存，手工恢复后删除）" >&2
    return 1
}

# 写入中途失败：自动回滚数据库/密钥/.env 到恢复前状态后 die。
# $1=失败原因，$2=快照保留目录（回滚失败时用）。
fail_restore_with_rollback() {
    local reason="$1" preserve_parent="$2" rb_ok=1
    echo "[backup] 错误：$reason，正在自动回滚到恢复前状态……" >&2
    if [ "$RESTORE_USE_VOLUME" -eq 1 ]; then
        if rollback_volume "$RESTORE_VOL" "$RESTORE_ROLLBACK_DIR" "$RESTORE_HELPER" \
            "$RESTORE_INCLUDE_SECRETS" "$RESTORE_DELETE_NAMES_STR"; then
            echo "[backup] 数据卷 $RESTORE_VOL 已回滚到恢复前状态" >&2
        else
            echo "[backup] 错误：数据卷 $RESTORE_VOL 回滚失败，卷内状态可能不一致" >&2
            rb_ok=0
        fi
    else
        if rollback_host_files; then
            echo "[backup] 宿主机数据库/密钥已回滚到恢复前状态" >&2
        else
            echo "[backup] 错误：宿主机数据库/密钥回滚失败，当前状态可能不一致" >&2
            rb_ok=0
        fi
    fi
    if [ "$RESTORE_INCLUDE_ENV" -eq 1 ]; then
        if rollback_env_file; then
            echo "[backup] .env 已回滚到恢复前状态" >&2
        else
            echo "[backup] 错误：.env 回滚失败" >&2
            rb_ok=0
        fi
    fi
    if [ "$rb_ok" -eq 1 ]; then
        die "$reason；已自动回滚，当前数据库/密钥/.env 与恢复前一致，未完成恢复"
    fi
    preserve_rollback_snapshot "$preserve_parent" || true
    die "$reason；自动回滚未完全成功，请勿启动 WakeHub 服务，先按上面保留的快照手工恢复"
}

cmd_restore() {
    local archive="${1:-}"
    shift || true
    local include_env=0 force=0 include_secrets=0 use_volume=0 vol="" helper=""
    for arg in "$@"; do
        case "$arg" in
            --include-env) include_env=1 ;;
            --include-secrets) include_secrets=1 ;;
            --force) force=1 ;;
            *) die "未知参数：$arg" ;;
        esac
    done
    [ -n "$archive" ] || die "用法：$0 restore <备份包> [--include-env] [--include-secrets] [--force]"
    [ -f "$archive" ] || die "备份包不存在：$archive"
    if [ "$force" -ne 1 ]; then
        printf "恢复前请确认 WakeHub 服务已停止。继续恢复？[y/N] "
        read -r answer || true
        case "$answer" in
            y|Y|yes|YES) ;;
            *) echo "[backup] 已取消"; exit 0 ;;
        esac
    fi
    RESTORE_INCLUDE_SECRETS="$include_secrets"
    RESTORE_INCLUDE_ENV="$include_env"
    make_tmpdir
    local work="$NEW_TMPDIR"
    RESTORE_WORK_DIR="$work"
    local extract_dir="$work/extract" rollback_dir="$work/rollback"
    mkdir -p "$extract_dir" "$rollback_dir" || die "无法创建恢复临时目录"
    chmod 700 "$extract_dir" "$rollback_dir" || die "无法收紧恢复临时目录权限"
    RESTORE_EXTRACT_DIR="$extract_dir"
    RESTORE_ROLLBACK_DIR="$rollback_dir"
    # 备份包可以是 tar.gz，也可以是裸数据库文件（如 .migrate-bak）。
    if tar -tzf "$archive" >/dev/null 2>&1; then
        validate_and_extract_archive "$archive" "$extract_dir"
    elif [ "$(head -c 15 "$archive" 2>/dev/null)" = "SQLite format 3" ]; then
        info "备份包是裸数据库文件，直接使用"
        cp "$archive" "$extract_dir/wakehub.db" || die "复制数据库失败"
        chmod 600 "$extract_dir/wakehub.db" || die "收紧数据库副本权限失败"
        ARCHIVE_MEMBERS=("wakehub.db")
    else
        die "备份包既不是 tar.gz 也不是 SQLite 数据库：$archive"
    fi
    # ---- 预检全部待恢复成员（写入前完成，任一不合规不改现役数据）----
    [ -f "$extract_dir/wakehub.db" ] || die "备份包内没有 wakehub.db，已拒绝恢复"
    local verify_rc=0
    verify_db_copy "$extract_dir/wakehub.db" || verify_rc=$?
    if [ "$verify_rc" -eq 1 ]; then
        die "备份包内 wakehub.db 校验失败（损坏，或合法 SQLite 但不是 WakeHub 数据库/空库），已拒绝恢复；当前数据库未修改"
    elif [ "$verify_rc" -eq 2 ]; then
        die "无法校验备份数据库：宿主机需要 sqlite3 或 python3，已拒绝恢复"
    fi
    info "备份数据库完整性与 WakeHub schema 校验通过"
    RESTORE_SECRET_NAMES=()
    local has_env=0 member
    for member in "${ARCHIVE_MEMBERS[@]}"; do
        case "$member" in
            .env) has_env=1 ;;
            .secret_key|.enroll_token|.secret_key.bak-*) RESTORE_SECRET_NAMES+=("$member") ;;
        esac
    done
    if [ "$include_secrets" -eq 1 ]; then
        [ "${#RESTORE_SECRET_NAMES[@]}" -gt 0 ] \
            || die "已指定 --include-secrets，但备份包内没有密钥文件，已拒绝恢复（当前数据未修改）"
        for member in "${RESTORE_SECRET_NAMES[@]}"; do
            [ -s "$extract_dir/$member" ] \
                || die "备份包内密钥文件 $member 为空，已拒绝恢复（当前数据未修改）"
        done
        # 密钥配套门：只有 .secret_key.bak-* 旧备份、没有现役 .secret_key
        # 时恢复必然错配；.secret_key 过短同样拒绝（entrypoint 生成 64 hex）。
        [ -f "$extract_dir/.secret_key" ] \
            || die "已指定 --include-secrets，但备份包内没有现役 .secret_key（只有旧密钥备份不算配套），已拒绝恢复（当前数据未修改）"
        [ "$(wc -c < "$extract_dir/.secret_key" | tr -d ' ')" -ge 8 ] \
            || die "备份包内 .secret_key 过短（疑似损坏/截断），已拒绝恢复（当前数据未修改）"
        if { [ -f "$extract_dir/.secret_key" ] && [ ! -f "$extract_dir/.enroll_token" ]; } \
            || { [ ! -f "$extract_dir/.secret_key" ] && [ -f "$extract_dir/.enroll_token" ]; }; then
            info "注意：备份包内只有 .secret_key/.enroll_token 之一，恢复后另一文件保持现役值，请确认配套"
        fi
    fi
    if [ "$include_env" -eq 1 ]; then
        [ "$has_env" -eq 1 ] \
            || die "已指定 --include-env，但备份包内没有 .env，已拒绝恢复（当前数据未修改）"
        [ -s "$extract_dir/.env" ] \
            || die "备份包内 .env 为空，已拒绝恢复（当前数据未修改）"
        preflight_dest_file "$ENV_FILE" ".env"
        preflight_owner_preservation "$ENV_FILE" ".env"
    fi
    # ---- 确定部署形态并预检目标 ----
    local data_dir
    data_dir="$(dirname "$DB_PATH")"
    RESTORE_DATA_DIR="$data_dir"
    if [ -e "$DB_PATH" ] || [ -L "$DB_PATH" ]; then
        # 宿主机文件形态。
        use_volume=0
        preflight_dest_file "$DB_PATH" "数据库"
        preflight_owner_preservation "$DB_PATH" "数据库"
        [ -d "$data_dir" ] || die "数据目录不存在：$data_dir，已拒绝恢复"
        [ -w "$data_dir" ] || die "数据目录不可写：$data_dir，已拒绝恢复"
        local suffix
        for suffix in -wal -shm; do
            if [ -e "$DB_PATH$suffix" ] || [ -L "$DB_PATH$suffix" ]; then
                if [ ! -f "$DB_PATH$suffix" ] || [ -L "$DB_PATH$suffix" ]; then
                    die "数据库 $suffix 文件不是普通文件（或为符号链接）：$DB_PATH$suffix，已拒绝恢复"
                fi
            fi
        done
        if [ "$include_secrets" -eq 1 ]; then
            for member in "${RESTORE_SECRET_NAMES[@]}"; do
                preflight_dest_file "$data_dir/$member" "密钥文件 $member"
                preflight_owner_preservation "$data_dir/$member" "密钥文件 $member"
            done
        fi
        # v0.2.9 问题 11：数据恢复到的目录 0700（与服务端启动时一致）；
        # 数据目录就是当前目录/根目录时不擅自改其权限。
        if [ "$data_dir" != "." ] && [ "$data_dir" != "/" ]; then
            chmod 700 "$data_dir" || die "无法收紧数据目录权限：$data_dir，已拒绝恢复"
        fi
    else
        # 宿主机库不存在但旁边有恢复残留：不是命名卷形态，是上次
        # 恢复中断后现役库被删/移走，拒绝猜测，要求手工处理。
        if [ -e "$DB_PATH.restore-in-progress" ] || [ -L "$DB_PATH.restore-in-progress" ] \
            || [ -e "$DB_PATH.restore-isolated-wal" ] || [ -L "$DB_PATH.restore-isolated-wal" ] \
            || [ -e "$DB_PATH.restore-isolated-shm" ] || [ -L "$DB_PATH.restore-isolated-shm" ]; then
            die "宿主机数据库不存在但发现上次恢复中断残留（$DB_PATH.restore-*），已拒绝恢复；请勿启动服务，手工确认现役库去向后处理残留"
        fi
        # Docker 命名卷形态：Server 必须已停。
        use_volume=1
        command -v docker >/dev/null 2>&1 || die "数据库不在宿主机（$DB_PATH 不存在），且未找到 docker，无法恢复到命名卷"
        vol="$(docker_volume_name)"
        docker volume inspect "$vol" >/dev/null 2>&1 || die "未找到数据卷 $vol（宿主机也无 $DB_PATH）"
        if docker ps --format '{{.Names}}' 2>/dev/null | grep -qx 'wakehub-server'; then
            die "Server 正在运行：请先执行 docker compose --profile server --profile agent stop wakehub-server wakehub-agent-local 再恢复"
        fi
        helper="$(docker_helper_image)" || die "找不到可用的 helper 镜像：需要 wakehub-agent-local 或 wakehub-server 容器，或本地存在 wakehub:0.5.2 / moyelab/wakehub:0.5.2（或旧版 0.5.1/0.4.4.3/0.4.4.1/0.4.4/0.4.3/0.4.2）镜像（docker compose down 后请先 up 再备份/恢复）"
    fi
    RESTORE_USE_VOLUME="$use_volume"
    RESTORE_VOL="$vol"
    RESTORE_HELPER="$helper"
    # ---- 停服检测 + 上次恢复残留恢复（快照前）----
    # 先确认服务已停（保守拒绝逻辑不变），再按标记恢复上次强杀/
    # 断电留下的替换残留，最后才快照——快照必须拍到已恢复的
    # 一致状态，不能把隔离中的 WAL 漏掉。
    check_service_not_running "$use_volume" "$vol"
    if [ "$use_volume" -eq 0 ]; then
        recover_db_swap_residue "$DB_PATH" \
            || die "上次恢复残留无法自动恢复（原因见上），已拒绝继续恢复；当前数据未修改"
    else
        recover_volume_residue "$vol" "$helper" \
            || die "数据卷内上次恢复残留无法自动恢复（原因见上），已拒绝继续恢复；卷内数据未修改"
    fi
    # ---- 快照当前状态（回滚副本）+ 手工回滚 .bak ----
    # 快照失败即中止，此时尚未写入任何现役文件。
    ROLLBACK_SECRET_NAMES=()
    ROLLBACK_DELETE_NAMES=()
    RESTORE_ENV_EXISTED=0
    if [ "$use_volume" -eq 0 ]; then
        RESTORE_DB_EXISTED=1
        cp "$DB_PATH" "$rollback_dir/wakehub.db" || die "保存当前数据库快照失败，已中止恢复（当前数据未修改）"
        chmod 600 "$rollback_dir/wakehub.db" || die "收紧数据库快照权限失败，已中止恢复"
        for suffix in -wal -shm; do
            if [ -f "$DB_PATH$suffix" ]; then
                cp "$DB_PATH$suffix" "$rollback_dir/wakehub.db$suffix" \
                    || die "保存当前数据库 $suffix 快照失败，已中止恢复（当前数据未修改）"
                chmod 600 "$rollback_dir/wakehub.db$suffix" || die "收紧数据库快照权限失败，已中止恢复"
            fi
        done
        if [ "$include_secrets" -eq 1 ]; then
            for member in "${RESTORE_SECRET_NAMES[@]}"; do
                if [ -f "$data_dir/$member" ]; then
                    cp "$data_dir/$member" "$rollback_dir/$member" \
                        || die "保存当前密钥文件 $member 快照失败，已中止恢复（当前数据未修改）"
                    chmod 600 "$rollback_dir/$member" || die "收紧密钥快照权限失败，已中止恢复"
                    ROLLBACK_SECRET_NAMES+=("$member")
                else
                    ROLLBACK_DELETE_NAMES+=("$member")
                fi
            done
        fi
        # 手工回滚副本：当前数据库另存为 .bak-<时间戳>（不覆盖已有文件）。
        unique_path "$DB_PATH.bak-$(date +%Y%m%d-%H%M%S)"
        local bak="$UNIQUE_PATH"
        cp "$DB_PATH" "$bak" || die "备份当前数据库失败，已中止恢复（当前数据未修改）"
        chmod 600 "$bak" || die "收紧当前数据库备份权限失败，已中止恢复"
        for suffix in -wal -shm; do
            if [ -f "$DB_PATH$suffix" ]; then
                if [ -e "$bak$suffix" ] || [ -L "$bak$suffix" ]; then
                    die "当前数据库备份目标已存在：$bak$suffix，已中止恢复（当前数据未修改）"
                fi
                cp "$DB_PATH$suffix" "$bak$suffix" || die "备份当前数据库 $suffix 失败，已中止恢复（当前数据未修改）"
                chmod 600 "$bak$suffix" || die "收紧当前数据库备份权限失败，已中止恢复"
            fi
        done
        info "当前数据库已另存为：$bak"
    else
        # 卷内当前状态快照到宿主机临时目录（密钥仅在将覆盖时拷）；
        # 卷内文件为符号链接/非普通文件或复制失败在此大声中止。
        copy_state_from_volume "$vol" "$rollback_dir" "$helper" 0 "$include_secrets"
        if [ -f "$rollback_dir/wakehub.db" ]; then
            RESTORE_DB_EXISTED=1
            # 手工回滚副本：卷内当前库另存为 <备份包>.pre-restore-<时间戳>.db。
            unique_path "${archive}.pre-restore-$(date +%Y%m%d-%H%M%S).db"
            local pre="$UNIQUE_PATH"
            cp "$rollback_dir/wakehub.db" "$pre" || die "保存卷内当前数据库失败，已中止恢复（卷内数据未修改）"
            chmod 600 "$pre" || die "收紧卷内当前数据库备份权限失败，已中止恢复"
            for suffix in -wal -shm; do
                if [ -f "$rollback_dir/wakehub.db$suffix" ]; then
                    if [ -e "$pre$suffix" ] || [ -L "$pre$suffix" ]; then
                        die "卷内当前数据库备份目标已存在：$pre$suffix，已中止恢复（卷内数据未修改）"
                    fi
                    cp "$rollback_dir/wakehub.db$suffix" "$pre$suffix" \
                        || die "保存卷内当前数据库 $suffix 失败，已中止恢复（卷内数据未修改）"
                    chmod 600 "$pre$suffix" || die "收紧卷内当前数据库备份权限失败，已中止恢复"
                fi
            done
            info "卷内当前数据库已另存为：$pre"
        else
            RESTORE_DB_EXISTED=0
            info "数据卷内当前没有 wakehub.db，恢复将新建；回滚时会删除新建的数据库"
        fi
        if [ "$include_secrets" -eq 1 ]; then
            for member in "${RESTORE_SECRET_NAMES[@]}"; do
                if [ -f "$rollback_dir/$member" ]; then
                    ROLLBACK_SECRET_NAMES+=("$member")
                else
                    ROLLBACK_DELETE_NAMES+=("$member")
                fi
            done
        fi
    fi
    if [ "$include_env" -eq 1 ] && [ -f "$ENV_FILE" ]; then
        cp "$ENV_FILE" "$rollback_dir/.env" || die "保存当前 .env 快照失败，已中止恢复（当前数据未修改）"
        chmod 600 "$rollback_dir/.env" || die "收紧 .env 快照权限失败，已中止恢复"
        RESTORE_ENV_EXISTED=1
    fi
    # 卷回滚时要删掉的新建文件名单（名字均已校验，无空格/通配符）。
    RESTORE_DELETE_NAMES_STR=""
    if [ "$RESTORE_DB_EXISTED" -eq 0 ]; then
        RESTORE_DELETE_NAMES_STR="wakehub.db-wal wakehub.db-shm wakehub.db"
    fi
    if [ "${#ROLLBACK_DELETE_NAMES[@]}" -gt 0 ]; then
        for member in "${ROLLBACK_DELETE_NAMES[@]}"; do
            RESTORE_DELETE_NAMES_STR="${RESTORE_DELETE_NAMES_STR:+$RESTORE_DELETE_NAMES_STR }$member"
        done
    fi
    # 密钥配套警告（写入前）：包内有密钥但未恢复、或包内无密钥而现役
    # 有密钥时，恢复后数据库与密钥可能不配套，已存 SSH 密码将无法解密。
    if [ "$include_secrets" -ne 1 ] && [ "${#RESTORE_SECRET_NAMES[@]}" -gt 0 ]; then
        echo "[backup] 警告：备份包内含密钥文件但未指定 --include-secrets，恢复后现役密钥与该数据库可能不配套，已存 SSH 密码可能无法解密" >&2
    fi
    # 停服检测已在快照前完成（见上），此处直接写入。
    # ---- 写入（任一步失败自动回滚）----
    local preserve_parent="$data_dir"
    [ "$use_volume" -eq 1 ] && preserve_parent="$(dirname "$archive")"
    if [ "$include_secrets" -eq 1 ]; then
        info "注意：恢复密钥文件会覆盖当前的 .secret_key/.enroll_token"
    fi
    # 写入阶段信号处理：INT/TERM 时回滚并保留快照路径，不留撕裂状态。
    RESTORE_PRESERVE_PARENT="$preserve_parent"
    trap 'echo "[backup] 收到中断信号，正在回滚……" >&2; fail_restore_with_rollback "恢复被信号中断" "$RESTORE_PRESERVE_PARENT"' INT TERM
    if [ "$use_volume" -eq 0 ]; then
        restore_host_files || fail_restore_with_rollback "恢复数据库/密钥文件失败" "$preserve_parent"
    else
        write_restore_to_volume "$vol" "$extract_dir" "$helper" "$include_secrets" \
            || fail_restore_with_rollback "写入数据卷 $vol 失败" "$preserve_parent"
    fi
    if [ "$include_env" -eq 1 ]; then
        restore_env_file || fail_restore_with_rollback "恢复 .env 失败" "$preserve_parent"
        info ".env 已恢复"
    elif [ "$has_env" -eq 1 ]; then
        info "备份包内含 .env，未恢复（加 --include-env 可恢复）"
    fi
    if [ "$include_secrets" -eq 1 ]; then
        info "密钥文件已恢复"
    elif [ "${#RESTORE_SECRET_NAMES[@]}" -gt 0 ]; then
        info "备份包内含 .secret_key/.enroll_token，未恢复（加 --include-secrets 可恢复）"
    fi
    trap - INT TERM
    if [ "$use_volume" -eq 0 ]; then
        info "恢复完成：$DB_PATH（请重启 WakeHub 服务）"
    else
        info "恢复完成：数据卷 $vol（请重启 WakeHub 服务）"
    fi
}

case "${1:-}" in
    backup) shift; cmd_backup "${1:-}" ;;
    restore) shift; cmd_restore "$@" ;;
    *) echo "用法：$0 backup [目标目录] | restore <备份包> [--include-env] [--include-secrets] [--force]" >&2; exit 1 ;;
esac
