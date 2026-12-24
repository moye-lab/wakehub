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
# 恢复后重启服务。恢复前先预检全部待恢复成员（数据库完整性+核心表
# schema、密钥/.env 为普通非空文件、归档成员名与类型合法），任一不合
# 规即拒绝且不改现役数据；写入前另存当前数据库为 .bak-<时间戳> 供
# 手工回滚，并把当前数据库/密钥/.env（将覆盖者）快照到临时目录，
# 写入中途任一步失败自动回滚到恢复前状态（命名卷形态尽力回滚并
# 明确日志；回滚也失败时保留快照并打印路径，切勿直接启动服务）。
# .env 默认不恢复（避免覆盖现役密钥），须显式加 --include-env。
# 密钥文件默认也不恢复（须与同包数据库配套使用），须显式加 --include-secrets。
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
        for candidate in wakehub:0.4.3 moyelab/wakehub:0.4.3 wakehub:0.4.2 moyelab/wakehub:0.4.2; do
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

# 把待恢复的数据库（+密钥，include_secrets=1 时）一次写回命名卷：
# 清掉旧 -wal/-shm，写新库，权限 0600、属主 10001（容器内 wakehub）。
# 目标为预置符号链接时先删链接本身，绝不跟随写到卷外。
# 返回非零表示写入中途失败（卷内可能已部分更新），由调用方回滚；
# 本函数不 die。调用前须保证 Server 已停、成员已预检。
write_restore_to_volume() {
    local vol="$1" srcdir="$2" helper="$3" include_secrets="$4"
    docker run --rm --entrypoint sh --user 0 \
        -e INCLUDE_SECRETS="$include_secrets" \
        -v "$vol:/data" -v "$srcdir:/in" "$helper" -c '
        set -eu
        write_one() {
            # $1=文件名；源已在宿主机预检，这里再验一次并严格写入。
            if [ ! -f "/in/$1" ] || [ -L "/in/$1" ]; then
                echo "[backup] 错误：待恢复文件 $1 不是普通文件，已中止写入" >&2
                exit 1
            fi
            if [ -L "/data/$1" ]; then
                rm -f "/data/$1"
            fi
            cp "/in/$1" "/data/$1" || exit 1
            chmod 600 "/data/$1" || exit 1
            chown 10001:10001 "/data/$1" || exit 1
        }
        rm -f /data/wakehub.db-wal /data/wakehub.db-shm
        write_one wakehub.db
        if [ "$INCLUDE_SECRETS" = "1" ]; then
            for f in /in/.secret_key /in/.enroll_token /in/.secret_key.bak-*; do
                if [ ! -e "$f" ] && [ ! -L "$f" ]; then
                    continue
                fi
                name="${f##*/}"
                case "$name" in
                    .secret_key.bak-*)
                        suffix="${name#.secret_key.bak-}"
                        case "$suffix" in
                            ""|*[!A-Za-z0-9._-]*|.*|*..*)
                                echo "[backup] 错误：旧密钥备份文件名不符合固定模式：$name" >&2
                                exit 1
                                ;;
                        esac
                        ;;
                esac
                write_one "$name"
            done
        fi
    '
}

# 命名卷回滚：把快照目录里的恢复前状态写回卷内，并删掉恢复时新建、
# 恢复前不存在的文件（DELETE_NAMES，空格分隔，名字均已按固定模式
# 校验、无空格与通配符，此处有意分词）。尽力而为：任一步失败返回
# 非零并保留日志，由调用方保留快照供手工恢复。
rollback_volume() {
    local vol="$1" snapshotdir="$2" helper="$3" include_secrets="$4" delete_names="$5"
    docker run --rm --entrypoint sh --user 0 \
        -e INCLUDE_SECRETS="$include_secrets" -e DELETE_NAMES="$delete_names" \
        -v "$vol:/data" -v "$snapshotdir:/in" "$helper" -c '
        set -eu
        # DELETE_NAMES 已校验为固定模式文件名（无空格/通配符），有意分词。
        for name in $DELETE_NAMES; do
            rm -f "/data/$name"
        done
        write_back() {
            if [ -L "/data/$1" ]; then
                rm -f "/data/$1"
            fi
            cp "/in/$1" "/data/$1" || exit 1
            chmod 600 "/data/$1" || exit 1
            chown 10001:10001 "/data/$1" || exit 1
        }
        if [ -f /in/wakehub.db ]; then
            rm -f /data/wakehub.db-wal /data/wakehub.db-shm
            write_back wakehub.db
            for s in -wal -shm; do
                if [ -f "/in/wakehub.db$s" ]; then
                    write_back "wakehub.db$s"
                fi
            done
        fi
        if [ "$INCLUDE_SECRETS" = "1" ]; then
            for f in /in/.secret_key /in/.enroll_token /in/.secret_key.bak-*; do
                if [ ! -e "$f" ] && [ ! -L "$f" ]; then
                    continue
                fi
                write_back "${f##*/}"
            done
        fi
    '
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
        # 宿主机无数据库文件：Docker 命名卷部署，先校验前置条件。
        use_volume=1
        command -v docker >/dev/null 2>&1 || die "数据库不存在：$DB_PATH，且未找到 docker，无法从命名卷备份"
        vol="$(docker_volume_name)"
        docker volume inspect "$vol" >/dev/null 2>&1 || die "未找到数据卷 $vol（宿主机也无 $DB_PATH）"
        helper="$(docker_helper_image)" || die "找不到可用的 helper 镜像：需要 wakehub-agent-local 或 wakehub-server 容器，或本地存在 wakehub:0.4.3 / moyelab/wakehub:0.4.3（或上一版 0.4.2）镜像（docker compose down 后请先 up 再备份/恢复）"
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

# 宿主机形态写入：数据库（+密钥）。任一步失败返回非零（不 die），
# 由调用方回滚。cp 原地覆盖保留目标文件属主（单容器 bind mount 时
# 数据库属主 wakehub 不被改成宿主机用户）。
restore_host_files() {
    local name
    cp "$RESTORE_EXTRACT_DIR/wakehub.db" "$DB_PATH" || return 1
    rm -f "$DB_PATH-wal" "$DB_PATH-shm" || return 1
    chmod 600 "$DB_PATH" || return 1
    if [ "$RESTORE_INCLUDE_SECRETS" -eq 1 ] && [ "${#RESTORE_SECRET_NAMES[@]}" -gt 0 ]; then
        for name in "${RESTORE_SECRET_NAMES[@]}"; do
            cp "$RESTORE_EXTRACT_DIR/$name" "$RESTORE_DATA_DIR/$name" || return 1
            chmod 600 "$RESTORE_DATA_DIR/$name" || return 1
        done
    fi
    return 0
}

# 宿主机形态回滚：把快照写回，删掉恢复时新建的文件。
# 尽力完成每一步（一步失败不放弃其余），任一步失败返回非零。
rollback_host_files() {
    local rc=0 name suffix
    cp "$RESTORE_ROLLBACK_DIR/wakehub.db" "$DB_PATH" || rc=1
    rm -f "$DB_PATH-wal" "$DB_PATH-shm" || rc=1
    for suffix in -wal -shm; do
        if [ -f "$RESTORE_ROLLBACK_DIR/wakehub.db$suffix" ]; then
            cp "$RESTORE_ROLLBACK_DIR/wakehub.db$suffix" "$DB_PATH$suffix" || rc=1
            chmod 600 "$DB_PATH$suffix" || rc=1
        fi
    done
    chmod 600 "$DB_PATH" || rc=1
    if [ "$RESTORE_INCLUDE_SECRETS" -eq 1 ]; then
        if [ "${#ROLLBACK_DELETE_NAMES[@]}" -gt 0 ]; then
            for name in "${ROLLBACK_DELETE_NAMES[@]}"; do
                rm -f "$RESTORE_DATA_DIR/$name" || rc=1
            done
        fi
        if [ "${#ROLLBACK_SECRET_NAMES[@]}" -gt 0 ]; then
            for name in "${ROLLBACK_SECRET_NAMES[@]}"; do
                cp "$RESTORE_ROLLBACK_DIR/$name" "$RESTORE_DATA_DIR/$name" || rc=1
                chmod 600 "$RESTORE_DATA_DIR/$name" || rc=1
            done
        fi
    fi
    return "$rc"
}

restore_env_file() {
    cp "$RESTORE_EXTRACT_DIR/.env" "$ENV_FILE" || return 1
    chmod 600 "$ENV_FILE" || return 1
    return 0
}

rollback_env_file() {
    local rc=0
    if [ "$RESTORE_ENV_EXISTED" -eq 1 ]; then
        cp "$RESTORE_ROLLBACK_DIR/.env" "$ENV_FILE" || rc=1
        chmod 600 "$ENV_FILE" || rc=1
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
    fi
    # ---- 确定部署形态并预检目标 ----
    local data_dir
    data_dir="$(dirname "$DB_PATH")"
    RESTORE_DATA_DIR="$data_dir"
    if [ -e "$DB_PATH" ] || [ -L "$DB_PATH" ]; then
        # 宿主机文件形态。
        use_volume=0
        preflight_dest_file "$DB_PATH" "数据库"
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
            done
        fi
        # v0.2.9 问题 11：数据恢复到的目录 0700（与服务端启动时一致）；
        # 数据目录就是当前目录/根目录时不擅自改其权限。
        if [ "$data_dir" != "." ] && [ "$data_dir" != "/" ]; then
            chmod 700 "$data_dir" || die "无法收紧数据目录权限：$data_dir，已拒绝恢复"
        fi
    else
        # Docker 命名卷形态：Server 必须已停。
        use_volume=1
        command -v docker >/dev/null 2>&1 || die "数据库不在宿主机（$DB_PATH 不存在），且未找到 docker，无法恢复到命名卷"
        vol="$(docker_volume_name)"
        docker volume inspect "$vol" >/dev/null 2>&1 || die "未找到数据卷 $vol（宿主机也无 $DB_PATH）"
        if docker ps --format '{{.Names}}' 2>/dev/null | grep -qx 'wakehub-server'; then
            die "Server 正在运行：请先执行 docker compose --profile server --profile agent stop wakehub-server wakehub-agent-local 再恢复"
        fi
        helper="$(docker_helper_image)" || die "找不到可用的 helper 镜像：需要 wakehub-agent-local 或 wakehub-server 容器，或本地存在 wakehub:0.4.3 / moyelab/wakehub:0.4.3（或上一版 0.4.2）镜像（docker compose down 后请先 up 再备份/恢复）"
    fi
    RESTORE_USE_VOLUME="$use_volume"
    RESTORE_VOL="$vol"
    RESTORE_HELPER="$helper"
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
        RESTORE_DELETE_NAMES_STR="wakehub.db wakehub.db-wal wakehub.db-shm"
    fi
    if [ "${#ROLLBACK_DELETE_NAMES[@]}" -gt 0 ]; then
        for member in "${ROLLBACK_DELETE_NAMES[@]}"; do
            RESTORE_DELETE_NAMES_STR="${RESTORE_DELETE_NAMES_STR:+$RESTORE_DELETE_NAMES_STR }$member"
        done
    fi
    # ---- 写入（任一步失败自动回滚）----
    local preserve_parent="$data_dir"
    [ "$use_volume" -eq 1 ] && preserve_parent="$(dirname "$archive")"
    if [ "$include_secrets" -eq 1 ]; then
        info "注意：恢复密钥文件会覆盖当前的 .secret_key/.enroll_token"
    fi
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
