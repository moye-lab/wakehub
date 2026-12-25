#!/bin/sh
# WakeHub 单容器入口（v0.4.4.3.1）：同一容器内同时运行 Server 与本地 Agent。
#
# 用法（唯一推荐的单容器部署）：
#   docker run -d --name=wakehub --restart unless-stopped --network host \
#     --cap-add NET_RAW \
#     -e WAKEHUB_ADMIN_PASSWORD=你的密码 \
#     -v ./data:/app/data wakehub:0.4.4.3.1
#
# 权限模型（v0.3.1 改动，修 v0.3.0 的 bind mount 权限 bug）：
#   入口本身以 root 启动：先把数据目录属主改成 wakehub(10001)、权限
#   0700（已是正确属主时跳过），再解析密钥并写文件（属主 wakehub、
#   0600），最后用 su-exec 把 Server 与 Agent 降权到 wakehub 身份运行。
#   长驻进程仍以非 root 运行，安全姿态与 v0.3.0 一致；只有启动瞬间
#   的准备工作是 root。bind mount 的宿主机目录属主不对时（如 root
#   账号下 ./data 属主是 root），不用再手动 chown，entrypoint 自动修。
#   v0.3.0 的教训：容器以 wakehub(10001) 直接启动时，root 属主的
#   ./data 写不进，密钥写失败、Server 初始化数据库失败，容器无限
#   重启循环（VM 真机 2026-11-07 实测）。
#
# 密钥解析规则（env 优先，文件次之，缺失则生成；解析出的值一律写回
# 文件，保证重启后与首次一致）：
#   WAKEHUB_ADMIN_PASSWORD  管理员密码：env（非占位值）> 文件
#                           .admin_password > 随机生成并打印。
#                           注意：密码只在首次启动建账号时生效；已建
#                           账号后改密码走网页改密或 reset-password。
#   WAKEHUB_SECRET_KEY      会话/SSH 加密密钥：env（非占位值）> 文件
#                           .secret_key > 随机生成。换值会使已存的
#                           SSH 密码无法解密，故一经生成即持久化。
#                           env 与文件已有值不同时先打警告、把旧值备份为
#                           .secret_key.bak-<时间戳>-…（wakehub 属主、
#                           0600，备份失败拒绝覆盖）再覆盖（D-P2-5）。
#                           管理员密码/enroll token 换值不留明文 .bak。
#   WAKEHUB_AGENT_ENROLL_TOKEN
#                           本地 Agent 入网令牌：env（非占位值）> 文件
#                           .enroll_token > 随机生成。Server 与 Agent
#                           共用同一值（回环自动批准的前提）。
#
# 失败策略（v0.3.1）：任何一步写失败立即向 stderr 报错并 exit 1，
# 绝不打印虚假的“已保存”。v0.3.0 的误报教训：写失败时 `set -e` 在
# 命令替换里不一定生效（BusyBox ash 与 dash 行为不一致），“已随机
# 生成并保存到数据卷”照常打印，掩盖了真正的问题。v0.3.1 起
# resolve_secret 不再用命令替换返回值，改走全局变量 + 显式检查。
#
# 进程监督：Server 与 Agent 双双后台启动，任一退出即杀掉另一个、
# 整个容器退出。SIGTERM/SIGINT 转发给两个子进程；收到信号优雅停止时
# 退出码为 0，任一进程自己崩溃时退出码为 1（--restart unless-stopped
# 只重拉非零退出的容器，优雅停止不重拉）。
# 显式传参时直接执行该命令（如 docker run --rm -it <image> sh 调试），
# 不启动 Server/Agent；无参数时跑默认的双进程。
#
# 注意：本脚本只在“默认入口”（单容器模式）下运行；docker-compose
# 的 server/agent 两个服务会显式覆盖 entrypoint，各自只跑一个进程，
# 不走本脚本（且 compose 服务用 user: "10001:10001" 跑成 wakehub，
# 不经过本脚本的 root 阶段）。

set -eu

DATA_DIR="${WAKEHUB_DATA_DIR:-/app/data}"
# resolve_secret 的返回值走全局变量（不用命令替换，见上文失败策略）。
RESOLVED_VALUE=""

# --- 数据目录：属主 wakehub(10001)、权限 0700 ---
# 以 root 运行时修正属主（已是正确属主时跳过 chown）；chmod 失败、
# chown 失败都直接报错退出——继续跑只会重蹈 v0.3.0 的重启循环。
# 非 root 运行时（不支持的用法，仅作兼容）跳过属主修正，只尝试 chmod，
# 失败警告不拦截；后续密钥写失败时会由 resolve_secret 报错退出。
if [ "$(id -u)" = "0" ]; then
  mkdir -p "$DATA_DIR"
  # v0.4.4：只修正 WakeHub 自有文件属主，不再 chown -R 整个目录——
  # 用户把数据目录绑到已有目录时，目录内非 WakeHub 文件不应被改属主。
  # 清单：目录本身、DB（按 WAKEHUB_DB_PATH 实际路径，含 -wal/-shm）、
  # 三个密钥文件（含 .secret_key.bak-*）、agent-token。
  _db_path="${WAKEHUB_DB_PATH:-$DATA_DIR/wakehub.db}"
  _token_file="${WAKEHUB_AGENT_TOKEN_FILE:-$DATA_DIR/agent-token}"
  for _f in "$DATA_DIR" \
    "$_db_path" "$_db_path-wal" "$_db_path-shm" \
    "$DATA_DIR/wakehub.db" "$DATA_DIR/wakehub.db-wal" "$DATA_DIR/wakehub.db-shm" \
    "$DATA_DIR/.admin_password" "$DATA_DIR/.enroll_token" \
    "$_token_file" "$DATA_DIR/agent-token" \
    "$DATA_DIR/.secret_key" "$DATA_DIR"/.secret_key.bak-*; do
    [ -e "$_f" ] || [ -L "$_f" ] || continue
    # 符号链接不跟随 chown（resolve_secret 对密钥链接另有拒绝逻辑）。
    [ -L "$_f" ] && continue
    _f_uid="$(stat -c '%u' "$_f" 2>/dev/null || echo "")"
    if [ "$_f_uid" != "10001" ]; then
      if ! chown wakehub:wakehub "$_f"; then
        echo "[entrypoint] 错误：无法把 $_f 属主改成 wakehub(10001)，容器无法启动（请检查挂载点属主与文件系统；只读挂载无法运行 WakeHub，数据库需要写入）" >&2
        exit 1
      fi
    fi
  done
  if ! chmod 700 "$DATA_DIR"; then
    echo "[entrypoint] 错误：无法把 $DATA_DIR 权限收紧为 0700，容器无法启动（只读挂载无法运行 WakeHub，数据库需要写入）" >&2
    exit 1
  fi
else
  mkdir -p "$DATA_DIR"
  # 数据目录收紧为 0700（v0.2.9 问题 11）；非 root 时失败只警告不拦截。
  chmod 700 "$DATA_DIR" 2>/dev/null || echo "[entrypoint] 警告：数据目录 $DATA_DIR 收紧为 0700 失败"
fi

# rand_hex <字节数>：输出指定字节数的随机十六进制串。
rand_hex() {
  head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'
}

# rand_password <长度>：输出指定长度的随机字母数字密码。
rand_password() {
  tr -dc 'A-Za-z0-9' < /dev/urandom | head -c "$1"
}

# ensure_owner <文件>：属主不是 wakehub(10001) 时才 chown（已正确时跳过）。
# 以 root 运行时才改属主；chown 失败返回 1（由调用方报错退出）。
ensure_owner() {
  _cur_uid="$(stat -c '%u' "$1" 2>/dev/null || echo "")"
  if [ "$_cur_uid" != "10001" ]; then
    if [ "$(id -u)" = "0" ]; then
      if ! chown wakehub:wakehub "$1"; then
        echo "[entrypoint] 错误：无法把 $1 属主改成 wakehub" >&2
        return 1
      fi
    else
      echo "[entrypoint] 错误：$1 属主不是 wakehub，当前非 root 无法修正" >&2
      return 1
    fi
  fi
}

# secure_secret_file <文件>：密钥文件收紧为属主 wakehub、权限 0600。
# 失败返回 1（由调用方报错退出）。
secure_secret_file() {
  ensure_owner "$1" || return 1
  if ! chmod 600 "$1"; then
    echo "[entrypoint] 错误：无法把 $1 权限收紧为 0600" >&2
    return 1
  fi
}

# backup_old_secret_key <文件>：覆盖 SECRET_KEY 前把旧值另存一份，
# 避免密钥轮换失误后完全失去解密已存 SSH 密码的可能。
# 只给 SECRET_KEY 留旧值备份：管理员密码与 enroll token 不留明文 .bak
# （前者只在首次建账号时生效，后者可重新入网，留明文副本只有风险）。
# 备份文件属主 wakehub(10001)、权限 0600；文件名带时间戳+PID+随机后缀
# 且排他创建（set -C / noclobber，BusyBox ash 支持）：目标已存在或为
# 预置符号链接时换名重试，绝不跟随符号链接写到数据目录外。
# 任一步失败返回 1，由调用方拒绝覆盖（fail-closed）：宁可容器起不来，
# 也不能让一次权限/磁盘问题毁掉唯一旧密钥。失败时清掉自己建的残文件，
# 原文件此时尚未被触碰。
backup_old_secret_key() {
  _src="$1"
  _attempt=0
  while [ "$_attempt" -lt 10 ]; do
    _attempt=$((_attempt + 1))
    _suffix="$(rand_hex 4)"
    _bak="$_src.bak-$(date +%Y%m%d-%H%M%S)-$$-$_attempt${_suffix:+-$_suffix}"
    if [ -e "$_bak" ] || [ -L "$_bak" ]; then
      continue
    fi
    # 先排他创建空文件占住名字（umask 077 使其一出生就是 0600），
    # 创建失败且目标已出现说明被抢占/预置，换名重试；否则是真失败。
    if ! (umask 077; set -C; : > "$_bak") 2>/dev/null; then
      if [ -e "$_bak" ] || [ -L "$_bak" ]; then
        continue
      fi
      echo "[entrypoint] 错误：无法创建旧 SECRET_KEY 备份 $_bak，已拒绝覆盖。请检查数据目录空间与权限。" >&2
      return 1
    fi
    # 名字已由我们排他占住；写前再确认它没被换成符号链接。
    if [ -L "$_bak" ] || [ ! -f "$_bak" ] || ! cat "$_src" > "$_bak"; then
      rm -f "$_bak"
      echo "[entrypoint] 错误：无法写入旧 SECRET_KEY 备份 $_bak，已拒绝覆盖。请检查数据目录空间与权限。" >&2
      return 1
    fi
    # 内容逐字节一致、属主 wakehub、权限 0600，三者都验过才算备份成功。
    if [ -L "$_bak" ] || ! cmp -s "$_src" "$_bak" || ! secure_secret_file "$_bak" \
      || [ "$(stat -c '%u' "$_bak" 2>/dev/null || echo '')" != "10001" ] \
      || [ "$(stat -c '%a' "$_bak" 2>/dev/null || echo '')" != "600" ]; then
      rm -f "$_bak"
      echo "[entrypoint] 错误：旧 SECRET_KEY 备份 $_bak 校验失败（内容/属主/权限），已拒绝覆盖。" >&2
      return 1
    fi
    echo "[entrypoint] 旧 SECRET_KEY 已备份至 $_bak（属主 wakehub、权限 0600；仅用于回滚，请与数据库备份一并保管）。" >&2
    return 0
  done
  echo "[entrypoint] 错误：多次尝试仍无法为旧 SECRET_KEY 备份找到未被占用的文件名，已拒绝覆盖。" >&2
  return 1
}

# resolve_secret <env 名> <文件名> <种类：password|hex> <是否打印：0|1>：
#   解析出的值存进全局变量 RESOLVED_VALUE（调用方读它，不要用 $(...)）。
#   env 有非占位值 → 用 env 值并写回文件（与文件已有值不同时先打警告
#   再覆盖：换 SECRET_KEY 会使已存 SSH 密码无法解密，见 D-P2-5）；
#   否则文件存在且非空 → 用文件值（并把权限收紧为 0600、属主 wakehub）；
#   否则按种类生成 → 写文件（0600、属主 wakehub）→ 用生成值。
#   任何一步写失败立即 stderr 报错并 exit 1；“已保存”只在写成功后打印。
# 占位值列表与 internal/config 的 Validate() 保持一致。
resolve_secret() {
  _env_name="$1"
  _file="$DATA_DIR/$2"
  _kind="$3"
  _print="$4"
  _env_val="$(printenv "$_env_name" 2>/dev/null || true)"
  case "$_env_val" in
    ""|"wakehub123"|"replace-with-a-strong-admin-password"|"change-me-in-production-wakehub-secret"|"replace-with-strong-secret-key"|"replace-with-random-secret-key"|"local-agent-secret-token"|"replace-with-random-agent-token")
      ;;
    *)
      # env 值与数据卷已存值不同时先打警告再覆盖（D-P2-5）：静默覆盖
      # 会让已存的 SSH 密码到下次使用时才解密失败。按密钥种类说明后果。
      if [ -s "$_file" ]; then
        _old_val="$(cat "$_file" 2>/dev/null || true)"
        if [ -n "$_old_val" ] && [ "$_old_val" != "$_env_val" ]; then
          case "$_env_name" in
            WAKEHUB_SECRET_KEY) _warn="旧 SECRET_KEY 对应的已存 SSH 密码将无法解密（须逐台重填）" ;;
            WAKEHUB_AGENT_ENROLL_TOKEN) _warn="已部署的 Agent 将掉线，须用新 token 重入网" ;;
            *) _warn="管理员密码只在首次建账号时生效，之后改它不会改已建账号的密码" ;;
          esac
          echo "[entrypoint] 警告：$_env_name 与数据卷已存值不同，将覆盖 $_file。$_warn。如非有意换值，请停掉容器并去掉该环境变量。" >&2
          # 已存文件是符号链接时拒绝覆盖：printf > 会跟随链接写到
          # 数据目录外（可能覆盖任意文件），且旧值备份也无从谈起。
          if [ -L "$_file" ]; then
            echo "[entrypoint] 错误：$_file 是符号链接，已拒绝覆盖。请先移除该链接并放回普通文件，或去掉 $_env_name 环境变量。" >&2
            exit 1
          fi
          # 只为 SECRET_KEY 在覆盖前保留旧值（见 backup_old_secret_key）；
          # 管理员密码/enroll token 不留明文 .bak。备份失败则拒绝覆盖。
          if [ "$_env_name" = "WAKEHUB_SECRET_KEY" ]; then
            backup_old_secret_key "$_file" || exit 1
          fi
        fi
      fi
      if ! printf '%s' "$_env_val" > "$_file"; then
        echo "[entrypoint] 错误：无法写入 $_file（请检查 $DATA_DIR 的属主与权限）" >&2
        exit 1
      fi
      secure_secret_file "$_file" || exit 1
      RESOLVED_VALUE="$_env_val"
      return 0
      ;;
  esac
  if [ -s "$_file" ]; then
    secure_secret_file "$_file" || exit 1
    if ! RESOLVED_VALUE="$(cat "$_file")"; then
      echo "[entrypoint] 错误：无法读取 $_file" >&2
      exit 1
    fi
    return 0
  fi
  if [ "$_kind" = "password" ]; then
    _val="$(rand_password 16)"
  else
    _val="$(rand_hex 32)"
  fi
  if [ -z "$_val" ]; then
    echo "[entrypoint] 错误：无法生成 $_env_name 的随机值" >&2
    exit 1
  fi
  if ! printf '%s' "$_val" > "$_file"; then
    echo "[entrypoint] 错误：无法写入 $_file（请检查 $DATA_DIR 的属主与权限）" >&2
    exit 1
  fi
  secure_secret_file "$_file" || exit 1
  if [ "$_print" = "1" ]; then
    echo "[entrypoint] 未设置 $_env_name，已随机生成并保存到数据卷：$_val" >&2
  else
    echo "[entrypoint] 未设置 $_env_name，已随机生成并保存到数据卷（不打印）" >&2
  fi
  RESOLVED_VALUE="$_val"
}

# --- 解析三个密钥（顺序固定：先解析，后导出） ---
resolve_secret WAKEHUB_ADMIN_PASSWORD .admin_password password 1
ADMIN_PASSWORD="$RESOLVED_VALUE"
resolve_secret WAKEHUB_SECRET_KEY .secret_key hex 0
SECRET_KEY="$RESOLVED_VALUE"
resolve_secret WAKEHUB_AGENT_ENROLL_TOKEN .enroll_token hex 0
ENROLL_TOKEN="$RESOLVED_VALUE"

export WAKEHUB_ADMIN_PASSWORD="$ADMIN_PASSWORD"
export WAKEHUB_SECRET_KEY="$SECRET_KEY"
export WAKEHUB_AGENT_ENROLL_TOKEN="$ENROLL_TOKEN"

# --- Server 默认路径（容器内固定值，compose 模式由 .env 覆盖） ---
export WAKEHUB_LISTEN_ADDR="${WAKEHUB_LISTEN_ADDR:-:8080}"
export WAKEHUB_DB_PATH="${WAKEHUB_DB_PATH:-/app/data/wakehub.db}"
export WAKEHUB_MIGRATIONS_PATH="${WAKEHUB_MIGRATIONS_PATH:-/app/migrations/001_init.sql}"
export WAKEHUB_WEB_DIST="${WAKEHUB_WEB_DIST:-/app/web/dist}"

# --- 本地 Agent 默认配置（与 Server 同容器，回环连接） ---
# WS 端口跟随 Server 监听端口（WAKEHUB_LISTEN_ADDR），改端口时不脱节。
_LISTEN_PORT="${WAKEHUB_LISTEN_ADDR##*:}"
_LISTEN_PORT="${_LISTEN_PORT:-8080}"
export WAKEHUB_SERVER_WS_URL="${WAKEHUB_SERVER_WS_URL:-ws://127.0.0.1:${_LISTEN_PORT}/api/v1/ws/agent}"
export WAKEHUB_AGENT_ID="${WAKEHUB_AGENT_ID:-agent-local}"
export WAKEHUB_AGENT_NAME="${WAKEHUB_AGENT_NAME:-Local Agent}"
export WAKEHUB_AGENT_TOKEN="${WAKEHUB_AGENT_TOKEN:-$ENROLL_TOKEN}"
export WAKEHUB_AGENT_TOKEN_FILE="${WAKEHUB_AGENT_TOKEN_FILE:-/app/data/agent-token}"
# 网段不配时 Agent 启动时自动检测本机首个非回环 IPv4 网段（v0.3.0）。

# --- 降权方式：以 root 启动时用 su-exec 降到 wakehub 再跑长驻进程 ---
# su-exec（setuid/setgid 后直接 exec 目标，无中间包装进程）：PID 与
# 信号行为与直接启动一致，环境变量原样透传。非 root 运行时（不支持
# 的用法，仅作兼容）不降权，直接以当前用户启动。
if [ "$(id -u)" = "0" ]; then
  command -v su-exec >/dev/null 2>&1 || { echo "[entrypoint] 错误：未找到 su-exec（镜像构建缺失），无法降权启动" >&2; exit 1; }
  id wakehub >/dev/null 2>&1 || { echo "[entrypoint] 错误：镜像内无 wakehub 用户，无法降权启动" >&2; exit 1; }
  RUN_AS="su-exec wakehub:wakehub"
else
  echo "[entrypoint] 警告：当前非 root 运行，跳过属主修正与降权，Server/Agent 将以当前用户运行" >&2
  RUN_AS=""
fi

# 显式传参时直接执行该命令（调试用，如 docker run --rm -it <image> sh），
# 不启动 Server/Agent；Dockerfile 未设默认 CMD，正常启动时无参数。
if [ "$#" -gt 0 ]; then
  exec $RUN_AS "$@"
fi

echo "[entrypoint] WakeHub 单容器启动：Server 监听 ${WAKEHUB_LISTEN_ADDR}，本地 Agent ID ${WAKEHUB_AGENT_ID}"

# --- 双进程启动与监督 ---
$RUN_AS /app/wakehub-server &
SERVER_PID=$!
$RUN_AS /app/wakehub-agent &
AGENT_PID=$!

cleanup() {
  kill "$SERVER_PID" "$AGENT_PID" 2>/dev/null || true
  wait "$SERVER_PID" 2>/dev/null || true
  wait "$AGENT_PID" 2>/dev/null || true
}
# 信号处理：先记下“优雅停止”，再清场；循环结束时按该标志决定退出码
#（收到 SIGTERM/SIGINT → 0；进程自己崩溃 → 1）。
STOPPING=0
on_term() {
  STOPPING=1
  cleanup
}
trap on_term TERM INT

# 任一进程退出即结束循环；sleep 会被 trap 打断，属正常。
while kill -0 "$SERVER_PID" 2>/dev/null && kill -0 "$AGENT_PID" 2>/dev/null; do
  sleep 1
done

echo "[entrypoint] 任一进程已退出，正在停止另一个并退出容器"
cleanup
if [ "$STOPPING" = "1" ]; then
  exit 0
else
  exit 1
fi
