#!/usr/bin/env bash
# Regression tests for backup/restore:
#   - database + secrets + .env restore round-trip
#   - corrupt / wrong-schema / empty SQLite archives are rejected
#     without changing the live database
#   - archives containing symlink members are rejected
#   - secret copy failure during backup is not silent (no archive)
#   - a failure mid-restore rolls DB/secrets/.env back automatically
#   - restore is refused while a container bind-mounts the data dir
#     (any container name, parent dir, symlink, single-file mount),
#     while a container mounts the named volume, and when Docker
#     state cannot be determined (daemon down, unparseable output);
#     unrelated mounts / stopped containers / native (no docker)
#     deployments are allowed
#   - owner preservation: same owner ok, different owner kept,
#     chown/tempfile/rename failure aborts with the live DB intact
#   - WAL/SHM power-loss safety (P2-01): old sidecars are isolated
#     before the new DB rename commits, marker+inode residue
#     recovery on the next restore, fault injection at prepared /
#     isolated / replaced points (SIGKILL of the restore process;
#     this simulates process death, not true power loss — directory
#     fsync durability itself cannot be observed from user space),
#     chmod/rename failure with a live WAL, isolated-without-marker
#     refusal, backup refusal with residue, named-volume equivalents
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
export WAKEHUB_DB_PATH="$WORK/data/wakehub.db"
export WAKEHUB_ENV_FILE="$WORK/.env"
mkdir -p "$WORK/data" "$WORK/backups"

# Fake docker, first in PATH for the whole suite so results do not
# depend on whether the test host has Docker / a running daemon.
# State file lines (only *running* containers are listed; a stopped
# container is modeled by removing its line):
#   cid<TAB>name<TAB>type|source|volname;type|source|volname
# `docker run` simulates the one-shot helper container: the named
# volume maps to $FAKE_DOCKER_VOLUME_DIR, bind dirs map to themselves,
# and chown 10001:10001 is a no-op because the real helper runs as
# root (--user 0) while the stub runs as the test user.
export FAKE_DOCKER_STATE="$WORK/docker-state"
export FAKE_DOCKER_VOLUME_DIR="$WORK/fake-volume"
: > "$FAKE_DOCKER_STATE"
mkdir -p "$WORK/fakebin-docker" "$FAKE_DOCKER_VOLUME_DIR"
cat > "$WORK/fakebin-docker/docker" <<'STUB'
#!/bin/sh
state="${FAKE_DOCKER_STATE:?}"
cmd="${1:-}"; [ $# -gt 0 ] && shift
case "$cmd" in
ps)
  if [ -n "${FAKE_DOCKER_PS_FAIL:-}" ]; then
    echo "Cannot connect to the Docker daemon at unix:///var/run/docker.sock" >&2
    exit 1
  fi
  case " $* " in
    *" -q "*) cut -f1 "$state" ;;
    *) cut -f2 "$state" ;;
  esac
  ;;
inspect)
  if [ -n "${FAKE_DOCKER_INSPECT_FAIL:-}" ]; then
    echo "Error: No such object" >&2; exit 1
  fi
  if [ -n "${FAKE_DOCKER_INSPECT_GARBAGE:-}" ]; then
    echo "garbage-not-inspect-output"; exit 0
  fi
  fmt=""; cid=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --format) fmt="$2"; shift 2 ;;
      --format=*) fmt="${1#--format=}"; shift ;;
      *) cid="$1"; shift ;;
    esac
  done
  case "$fmt" in
    *Mounts*) ;;
    *) echo "stub docker: unexpected inspect format: $fmt" >&2; exit 1 ;;
  esac
  line="$(awk -F '\t' -v c="$cid" '$1==c{print; exit}' "$state")"
  [ -n "$line" ] || { echo "Error: No such object: $cid" >&2; exit 1; }
  printf '/%s\n' "$(printf '%s' "$line" | cut -f2)"
  mounts="$(printf '%s' "$line" | cut -f3)"
  if [ -n "$mounts" ]; then
    printf '%s\n' "$mounts" | tr ';' '\n' | while IFS='|' read -r t s v; do
      printf '%s\t%s\t%s\n' "$t" "$s" "$v"
    done
  fi
  ;;
volume)
  if [ -n "${FAKE_DOCKER_VOLUME_EXISTS:-}" ]; then echo '[]'; exit 0; fi
  echo "Error: No such volume" >&2; exit 1
  ;;
image)
  if [ -n "${FAKE_DOCKER_IMAGE_EXISTS:-}" ]; then echo '[]'; exit 0; fi
  exit 1
  ;;
run)
  data_dir=""; out_dir=""; in_dir=""; script=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --rm) shift ;;
      --entrypoint|--user) shift 2 ;;
      -e) export "$2"; shift 2 ;;
      -v)
        spec="$2"; shift 2
        src="${spec%%:*}"; rest="${spec#*:}"; dst="${rest%%:*}"
        case "$dst" in
          /data) data_dir="${FAKE_DOCKER_VOLUME_DIR:?}" ;;
          /out) out_dir="$src" ;;
          /in) in_dir="$src" ;;
          *) echo "stub docker run: unexpected mount $spec" >&2; exit 1 ;;
        esac
        ;;
      -c) script="$2"; shift 2 ;;
      *) shift ;; # image name
    esac
  done
  [ -n "$script" ] || { echo "stub docker run: no -c script" >&2; exit 1; }
  script="$(printf '%s' "$script" | sed \
    -e "s|/data/|$data_dir/|g" \
    -e "s|/out/|${out_dir:-/nonexistent}/|g" \
    -e "s|/in/|${in_dir:-/nonexistent}/|g" \
    -e 's|chown 10001:10001|: # stub: container-root chown|g')"
  exec sh -c "$script"
  ;;
*)
  echo "stub docker: unsupported command: $cmd $*" >&2; exit 1
  ;;
esac
STUB
chmod 755 "$WORK/fakebin-docker/docker"
export PATH="$WORK/fakebin-docker:$PATH"

# Minimal WakeHub schema (core tables users/devices/agents + key columns,
# as restore validation requires) plus a sentinel table for assertions.
make_wakehub_db() {
  python3 - "$1" "$2" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL)")
c.execute("CREATE TABLE devices (id TEXT PRIMARY KEY, mac TEXT NOT NULL)")
c.execute("CREATE TABLE agents (id TEXT PRIMARY KEY, name TEXT NOT NULL)")
c.execute("CREATE TABLE sentinel (value TEXT NOT NULL)")
c.execute("INSERT INTO sentinel VALUES (?)", (sys.argv[2],))
c.commit(); c.close()
PY
}

assert_sentinel() {
  python3 - "$WAKEHUB_DB_PATH" "$1" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
values = [r[0] for r in c.execute("SELECT value FROM sentinel")]
c.close()
assert values == [sys.argv[2]], values
PY
}

fail() { echo "FAIL: $*" >&2; exit 1; }

make_wakehub_db "$WAKEHUB_DB_PATH" original
printf 'active-secret' > "$WORK/data/.secret_key"
printf 'previous-secret' > "$WORK/data/.secret_key.bak-20260101-000000"
printf 'enroll-token' > "$WORK/data/.enroll_token"
printf 'live-env' > "$WORK/.env"
chmod 600 "$WORK/data/.secret_key" "$WORK/data/.secret_key.bak-20260101-000000" "$WORK/data/.enroll_token" "$WORK/.env"
bash "$ROOT/scripts/backup.sh" backup "$WORK/backups" >/dev/null
ARCHIVE="$(find "$WORK/backups" -name 'wakehub-backup-*.tar.gz' -print -quit)"
[ -n "$ARCHIVE" ] || fail 'backup archive not created'
python3 - "$WAKEHUB_DB_PATH" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1]); c.execute("INSERT INTO sentinel VALUES ('changed')"); c.commit(); c.close()
PY
rm -f "$WORK/data/.secret_key" "$WORK/data/.secret_key.bak-20260101-000000" "$WORK/data/.enroll_token"
bash "$ROOT/scripts/backup.sh" restore "$ARCHIVE" --include-secrets --force >/dev/null
[ "$(cat "$WORK/data/.secret_key")" = 'active-secret' ] || fail 'secret_key not restored'
[ "$(cat "$WORK/data/.secret_key.bak-20260101-000000")" = 'previous-secret' ] || fail 'old secret backup not restored'
[ "$(cat "$WORK/data/.enroll_token")" = 'enroll-token' ] || fail 'enroll_token not restored'
assert_sentinel original
echo 'PASS: database and secrets restore'

# --- Corrupt SQLite archive must be rejected, live DB unchanged ---
mkdir "$WORK/corrupt"
printf 'not a sqlite database' > "$WORK/corrupt/wakehub.db"
tar -czf "$WORK/corrupt.tar.gz" -C "$WORK/corrupt" wakehub.db
if bash "$ROOT/scripts/backup.sh" restore "$WORK/corrupt.tar.gz" --force >/dev/null 2>&1; then
  fail 'corrupt archive was restored'
fi
assert_sentinel original
echo 'PASS: corrupt restore is rejected without changing live DB'

# --- Valid SQLite but wrong schema (no WakeHub core tables) ---
mkdir "$WORK/wrong-schema"
python3 - "$WORK/wrong-schema/wakehub.db" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE sentinel (value TEXT NOT NULL)")
c.execute("INSERT INTO sentinel VALUES ('wrong')")
c.commit(); c.close()
PY
tar -czf "$WORK/wrong-schema.tar.gz" -C "$WORK/wrong-schema" wakehub.db
if bash "$ROOT/scripts/backup.sh" restore "$WORK/wrong-schema.tar.gz" --force >/dev/null 2>&1; then
  fail 'wrong-schema archive was restored'
fi
assert_sentinel original
echo 'PASS: wrong-schema restore is rejected without changing live DB'

# --- Empty SQLite database ---
mkdir "$WORK/empty-db"
python3 - "$WORK/empty-db/wakehub.db" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE t (x INTEGER)")
c.execute("DROP TABLE t")
c.commit(); c.close()
PY
tar -czf "$WORK/empty-db.tar.gz" -C "$WORK/empty-db" wakehub.db
if bash "$ROOT/scripts/backup.sh" restore "$WORK/empty-db.tar.gz" --force >/dev/null 2>&1; then
  fail 'empty-db archive was restored'
fi
assert_sentinel original
echo 'PASS: empty-db restore is rejected without changing live DB'

# --- Archive with a symlink member must be rejected ---
mkdir "$WORK/symlink-archive"
make_wakehub_db "$WORK/symlink-archive/wakehub.db" restored
printf 'outside-secret' > "$WORK/outside-secret"
ln -s "$WORK/outside-secret" "$WORK/symlink-archive/.secret_key"
tar -czf "$WORK/symlink-archive.tar.gz" -C "$WORK/symlink-archive" wakehub.db .secret_key
if bash "$ROOT/scripts/backup.sh" restore "$WORK/symlink-archive.tar.gz" --include-secrets --force >/dev/null 2>&1; then
  fail 'symlink-member archive was restored'
fi
assert_sentinel original
[ "$(cat "$WORK/data/.secret_key")" = 'active-secret' ] || fail 'live secret changed by rejected symlink restore'
echo 'PASS: symlink-member archive is rejected without changing live data'

# --- Secret copy failure during backup must not be silent ---
FAKEBIN="$WORK/fakebin"
mkdir -p "$FAKEBIN" "$WORK/backups2"
REAL_CP="$(command -v cp)"
cat > "$FAKEBIN/cp" <<EOF
#!/bin/sh
# With FAIL_SECRET_COPY=1, fail when copying the live .secret_key
# (backup secret copy step; restore snapshots copy it too, hence the
# flag). Or fail when the destination is \$FAIL_CP_DEST
# (mid-restore failure below).
for a in "\$@"; do
  if [ -n "\${FAIL_SECRET_COPY:-}" ] && [ "\$a" = "$WORK/data/.secret_key" ]; then
    echo "stub cp: simulated secret copy failure" >&2
    exit 1
  fi
  last="\$a"
done
_fail_dest=0
case "\${last:-}" in */.wakehub-restore-tmp.*) case "\$1" in */.env) _fail_dest=1;; esac;; esac
if [ -n "\${FAIL_CP_DEST:-}" ] && [ "\$_fail_dest" = 1 ] \
    && [ ! -e "\${FAIL_CP_MARKER:-/nonexistent}" ]; then
  # Fail once only: the rollback copy to the same destination must be
  # allowed through, or rollback itself would (correctly) report failure.
  : > "\$FAIL_CP_MARKER"
  echo "stub cp: simulated mid-restore copy failure" >&2
  exit 1
fi
exec $REAL_CP "\$@"
EOF
chmod 755 "$FAKEBIN/cp"
if FAIL_SECRET_COPY=1 PATH="$FAKEBIN:$PATH" bash "$ROOT/scripts/backup.sh" backup "$WORK/backups2" >/dev/null 2>&1; then
  fail 'backup succeeded despite secret copy failure'
fi
if find "$WORK/backups2" -name 'wakehub-backup-*.tar.gz' -print -quit | grep -q .; then
  fail 'backup archive was created despite secret copy failure'
fi
echo 'PASS: secret copy failure aborts backup without creating an archive'

# --- Failure mid-restore rolls back DB, secrets and .env ---
mkdir "$WORK/restore-src"
make_wakehub_db "$WORK/restore-src/wakehub.db" restored
printf 'restored-secret' > "$WORK/restore-src/.secret_key"
printf 'restored-old-secret' > "$WORK/restore-src/.secret_key.bak-20260101-000000"
printf 'restored-enroll' > "$WORK/restore-src/.enroll_token"
printf 'restored-env' > "$WORK/restore-src/.env"
tar -czf "$WORK/restore-src.tar.gz" -C "$WORK/restore-src" \
  wakehub.db .secret_key .secret_key.bak-20260101-000000 .enroll_token .env
# .env is written after DB+secrets; failing that copy must roll all back.
if FAIL_CP_DEST="$WORK/.env" FAIL_CP_MARKER="$WORK/fail-once.marker" PATH="$FAKEBIN:$PATH" \
    bash "$ROOT/scripts/backup.sh" restore "$WORK/restore-src.tar.gz" \
      --include-secrets --include-env --force >"$WORK/rollback.log" 2>&1; then
  fail 'restore succeeded despite simulated mid-restore failure'
fi
grep -q '已自动回滚' "$WORK/rollback.log" || fail 'restore failure did not report automatic rollback'
assert_sentinel original
[ "$(cat "$WORK/data/.secret_key")" = 'active-secret' ] || fail 'secret_key not rolled back'
[ "$(cat "$WORK/data/.secret_key.bak-20260101-000000")" = 'previous-secret' ] || fail 'old secret backup not rolled back'
[ "$(cat "$WORK/data/.enroll_token")" = 'enroll-token' ] || fail 'enroll_token not rolled back'
[ "$(cat "$WORK/.env")" = 'live-env' ] || fail '.env not rolled back'
echo 'PASS: mid-restore failure rolls back DB, secrets and .env'

# --- Same archive restores cleanly without the failure stub ---
bash "$ROOT/scripts/backup.sh" restore "$WORK/restore-src.tar.gz" \
  --include-secrets --include-env --force >/dev/null
assert_sentinel restored
[ "$(cat "$WORK/data/.secret_key")" = 'restored-secret' ] || fail 'secret_key not restored (clean run)'
[ "$(cat "$WORK/data/.enroll_token")" = 'restored-enroll' ] || fail 'enroll_token not restored (clean run)'
[ "$(cat "$WORK/.env")" = 'restored-env' ] || fail '.env not restored (clean run)'
echo 'PASS: database, secrets and .env restore together'

# --- bak-only secrets archive must be rejected (pairing gate) ---
mkdir "$WORK/bak-only"
make_wakehub_db "$WORK/bak-only/wakehub.db" bakonly
printf 'old-secret-only' > "$WORK/bak-only/.secret_key.bak-20260101-000000"
tar -czf "$WORK/bak-only.tar.gz" -C "$WORK/bak-only" wakehub.db .secret_key.bak-20260101-000000
if bash "$ROOT/scripts/backup.sh" restore "$WORK/bak-only.tar.gz" --include-secrets --force >/dev/null 2>&1; then
  fail 'bak-only secrets archive was restored'
fi
assert_sentinel restored
echo 'PASS: bak-only secrets archive is rejected'

# --- restore refused while wakehub-server process is running ---
mkdir -p "$WORK/fakeproc"
printf '#!/bin/sh\ntrap "kill \$! 2>/dev/null; exit 0" TERM INT\nsleep 30 &\nwait\n' > "$WORK/fakeproc/wakehub-server"
chmod 755 "$WORK/fakeproc/wakehub-server"
"$WORK/fakeproc/wakehub-server" &
FAKE_PID=$!
# pgrep -f matches the path containing wakehub-server
sleep 1
if bash "$ROOT/scripts/backup.sh" restore "$WORK/restore-src.tar.gz" --force >"$WORK/running.log" 2>&1; then
  kill "$FAKE_PID" 2>/dev/null || true
  fail 'restore succeeded while wakehub-server running'
fi
kill "$FAKE_PID" 2>/dev/null || true
grep -q '正在运行' "$WORK/running.log" || fail 'running-service refusal message missing'
assert_sentinel restored
echo 'PASS: restore refused while service running'

# --- bind mount / docker-state / owner-preservation tests (v0.4.4.1) ---
set_sentinel() {
  python3 - "$WAKEHUB_DB_PATH" "$1" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("DELETE FROM sentinel")
c.execute("INSERT INTO sentinel VALUES (?)", (sys.argv[2],))
c.commit(); c.close()
PY
}
assert_sentinel_in() {
  python3 - "$1" "$2" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
values = [r[0] for r in c.execute("SELECT value FROM sentinel")]
c.close()
assert values == [sys.argv[2]], values
PY
}
expect_refused() {
  local log="$1"; shift
  if "$@" >"$log" 2>&1; then
    cat "$log" >&2
    fail "restore unexpectedly succeeded (log above)"
  fi
}
expect_ok() {
  local log="$1"; shift
  if ! "$@" >"$log" 2>&1; then
    cat "$log" >&2
    fail "restore unexpectedly failed (log above)"
  fi
}
mkdir "$WORK/incoming"
make_wakehub_db "$WORK/incoming/wakehub.db" incoming
tar -czf "$WORK/incoming.tar.gz" -C "$WORK/incoming" wakehub.db
INCOMING="$WORK/incoming.tar.gz"

# Bind mount of the data dir by a container with an unrelated name:
# host pgrep cannot see the container process, restore must refuse.
set_sentinel live
printf 'c1\tmyapp\tbind|%s|\n' "$WORK/data" > "$FAKE_DOCKER_STATE"
expect_refused "$WORK/bind.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q 'myapp' "$WORK/bind.log" || fail 'bind-mount refusal does not name the container'
assert_sentinel live
echo 'PASS: restore refused while container bind-mounts data dir (any name)'

# Parent dir mount, trailing slash, ./ ../ normalization, symlink and
# single-file bind mount all cover the database and must refuse.
ln -s "$WORK/data" "$WORK/data-link"
for src in "$WORK" "$WORK/data/" "$WORK/./data/../data" "$WORK/data-link" "$WORK/data/wakehub.db"; do
  set_sentinel live
  printf 'c1\tmyapp\tbind|%s|\n' "$src" > "$FAKE_DOCKER_STATE"
  expect_refused "$WORK/bind2.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
  assert_sentinel live
done
echo 'PASS: parent/trailing-slash/dotdot/symlink/single-file mounts refused'

# Multiple containers sharing the mount (plus an unrelated one) refuse.
set_sentinel live
printf 'c1\tone\tbind|%s/other|\nc2\ttwo\tbind|%s|\nc3\tthree\tbind|%s|\n' \
  "$WORK" "$WORK/data" "$WORK/data" > "$FAKE_DOCKER_STATE"
expect_refused "$WORK/bind3.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel live
echo 'PASS: multiple containers sharing the data mount refused'

# Unrelated mount only: allowed. Container stopped (not listed): allowed.
mkdir -p "$WORK/other"
set_sentinel live
printf 'c1\tmyapp\tbind|%s/other|\n' "$WORK" > "$FAKE_DOCKER_STATE"
expect_ok "$WORK/bind4.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel incoming
set_sentinel live
: > "$FAKE_DOCKER_STATE"
expect_ok "$WORK/bind5.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel incoming
echo 'PASS: unrelated mount and stopped container allow restore'

# Forced override with a bind-mount container running: allowed + warning.
set_sentinel live
printf 'c1\tmyapp\tbind|%s|\n' "$WORK/data" > "$FAKE_DOCKER_STATE"
expect_ok "$WORK/bind6.log" env WAKEHUB_RESTORE_ALLOW_RUNNING=1 \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q 'WAKEHUB_RESTORE_ALLOW_RUNNING=1' "$WORK/bind6.log" || fail 'forced restore warning missing'
assert_sentinel incoming
: > "$FAKE_DOCKER_STATE"
echo 'PASS: WAKEHUB_RESTORE_ALLOW_RUNNING=1 forces restore with warning'

# Docker daemon unavailable / inspect failure / unparseable output:
# cannot confirm the service is stopped, must refuse (not silently allow).
for flag in FAKE_DOCKER_PS_FAIL FAKE_DOCKER_INSPECT_FAIL FAKE_DOCKER_INSPECT_GARBAGE; do
  set_sentinel live
  printf 'c1\tmyapp\tbind|%s/other|\n' "$WORK" > "$FAKE_DOCKER_STATE"
  expect_refused "$WORK/daemon.log" env "$flag=1" \
    bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
  grep -q '无法确认' "$WORK/daemon.log" || fail "$flag refusal does not explain uncertainty"
  assert_sentinel live
done
: > "$FAKE_DOCKER_STATE"
echo 'PASS: daemon down / inspect failure / garbage output refuse restore'

# No docker command at all (native deployment): allowed with an explicit
# note when there is no Docker trace; refused when a compose file next
# to the data dir suggests a Docker deployment we cannot verify.
NODOCKER_BIN="$WORK/nodocker-bin"
mkdir -p "$NODOCKER_BIN"
for c in bash sh id date mktemp chmod rm mkdir cp mv tar gzip grep sed awk \
         wc tr find head dirname basename cat python3 pgrep stat chown sync; do
  p="$(command -v "$c" 2>/dev/null || true)"
  [ -n "$p" ] && ln -s "$p" "$NODOCKER_BIN/$c"
done
[ ! -e "$NODOCKER_BIN/docker" ] || fail 'nodocker farm unexpectedly contains docker'
set_sentinel live
expect_ok "$WORK/native.log" env PATH="$NODOCKER_BIN" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '原生部署' "$WORK/native.log" || fail 'native-deployment note missing'
assert_sentinel incoming
printf 'services: {}\n' > "$WORK/docker-compose.yml"
set_sentinel live
expect_refused "$WORK/native2.log" env PATH="$NODOCKER_BIN" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '无法确认' "$WORK/native2.log" || fail 'compose-trace refusal does not explain uncertainty'
assert_sentinel live
expect_ok "$WORK/native3.log" env PATH="$NODOCKER_BIN" WAKEHUB_RESTORE_ALLOW_RUNNING=1 \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel incoming
rm -f "$WORK/docker-compose.yml"
echo 'PASS: no-docker native deployment allowed, compose trace refused'

# Named volume: running container mounting the volume refuses (any
# name); once stopped, volume restore succeeds.
make_wakehub_db "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" vol-live
chmod 600 "$FAKE_DOCKER_VOLUME_DIR/wakehub.db"
printf 'c9\tothername\tvolume|/var/lib/docker/volumes/wakehub_test_data/_data|wakehub_test_data\n' \
  > "$FAKE_DOCKER_STATE"
expect_refused "$WORK/vol.log" env \
  WAKEHUB_DB_PATH="$WORK/volhost/data/wakehub.db" WAKEHUB_VOLUME=wakehub_test_data \
  FAKE_DOCKER_VOLUME_EXISTS=1 FAKE_DOCKER_IMAGE_EXISTS=1 \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '数据卷' "$WORK/vol.log" || fail 'volume refusal message missing'
assert_sentinel_in "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" vol-live
: > "$FAKE_DOCKER_STATE"
expect_ok "$WORK/vol2.log" env \
  WAKEHUB_DB_PATH="$WORK/volhost/data/wakehub.db" WAKEHUB_VOLUME=wakehub_test_data \
  FAKE_DOCKER_VOLUME_EXISTS=1 FAKE_DOCKER_IMAGE_EXISTS=1 \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel_in "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" incoming
echo 'PASS: named-volume container running refused, stopped allows restore'

# --- Owner preservation (P2-03) ---
FAKEBIN2="$WORK/fakebin2"
mkdir -p "$FAKEBIN2"
REAL_CHOWN="$(command -v chown)"
REAL_MKTEMP="$(command -v mktemp)"
REAL_MV="$(command -v mv)"
REAL_CHMOD="$(command -v chmod)"
cat > "$FAKEBIN2/chown" <<EOF
#!/bin/sh
if [ -n "\${FAIL_CHOWN_PROBE:-}" ]; then
  for a in "\$@"; do
    case "\$a" in *wakehub-owner-probe*)
      echo "stub chown: simulated no-permission (probe)" >&2; exit 1 ;;
    esac
  done
fi
if [ -n "\${FAIL_CHOWN_TMP_ONCE:-}" ] && [ ! -e "\${FAIL_CHOWN_MARKER:-/nonexistent}" ]; then
  for a in "\$@"; do
    case "\$a" in *wakehub-restore-tmp*)
      : > "\$FAIL_CHOWN_MARKER"
      echo "stub chown: simulated atomic-write chown failure" >&2; exit 1 ;;
    esac
  done
fi
exec $REAL_CHOWN "\$@"
EOF
cat > "$FAKEBIN2/mktemp" <<EOF
#!/bin/sh
if [ -n "\${FAIL_MKTEMP_TMP_ONCE:-}" ] && [ ! -e "\${FAIL_MKTEMP_MARKER:-/nonexistent}" ]; then
  for a in "\$@"; do
    case "\$a" in *wakehub-restore-tmp*)
      : > "\$FAIL_MKTEMP_MARKER"
      echo "stub mktemp: simulated tempfile creation failure" >&2; exit 1 ;;
    esac
  done
fi
exec $REAL_MKTEMP "\$@"
EOF
cat > "$FAKEBIN2/mv" <<EOF
#!/bin/sh
if [ -n "\${FAIL_MV_ONCE:-}" ] && [ ! -e "\${FAIL_MV_MARKER:-/nonexistent}" ]; then
  for a in "\$@"; do last="\$a"; done
  if [ "\${last:-}" = "$WORK/data/wakehub.db" ]; then
    : > "\$FAIL_MV_MARKER"
    echo "stub mv: simulated rename failure" >&2; exit 1
  fi
fi
exec $REAL_MV "\$@"
EOF
cat > "$FAKEBIN2/chmod" <<EOF
#!/bin/sh
if [ -n "\${FAIL_CHMOD_TMP_ONCE:-}" ] && [ ! -e "\${FAIL_CHMOD_MARKER:-/nonexistent}" ]; then
  for a in "\$@"; do
    case "\$a" in *wakehub-restore-tmp*)
      : > "\$FAIL_CHMOD_MARKER"
      echo "stub chmod: simulated permission failure on restore tempfile" >&2; exit 1 ;;
    esac
  done
fi
exec $REAL_CHMOD "\$@"
EOF
chmod 755 "$FAKEBIN2/chown" "$FAKEBIN2/mktemp" "$FAKEBIN2/mv" "$FAKEBIN2/chmod"

# Same owner: restore succeeds, owner unchanged.
set_sentinel live
owner_before="$(stat -c '%u:%g' "$WAKEHUB_DB_PATH")"
expect_ok "$WORK/owner1.log" env PATH="$FAKEBIN2:$PATH" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel incoming
[ "$(stat -c '%u:%g' "$WAKEHUB_DB_PATH")" = "$owner_before" ] || fail 'same-owner restore changed owner'
echo 'PASS: same-owner restore keeps owner'

# Tempfile creation failure and rename failure: abort, live DB intact,
# automatic rollback reported.
set_sentinel live
expect_refused "$WORK/mktemp.log" env PATH="$FAKEBIN2:$PATH" \
  FAIL_MKTEMP_TMP_ONCE=1 FAIL_MKTEMP_MARKER="$WORK/fail-mktemp.marker" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '已自动回滚' "$WORK/mktemp.log" || fail 'mktemp failure did not report rollback'
assert_sentinel live
expect_refused "$WORK/mv.log" env PATH="$FAKEBIN2:$PATH" \
  FAIL_MV_ONCE=1 FAIL_MV_MARKER="$WORK/fail-mv.marker" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '已自动回滚' "$WORK/mv.log" || fail 'rename failure did not report rollback'
assert_sentinel live
echo 'PASS: tempfile/rename failure aborts with live DB intact'

# Different owner (container user 10001): preserved on success; chown
# without permission aborts before/without touching the live DB.
if [ "$(id -u)" -eq 0 ]; then
  chown 10001:10001 "$WAKEHUB_DB_PATH"
  set_sentinel live
  expect_ok "$WORK/owner2.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
  assert_sentinel incoming
  [ "$(stat -c '%u:%g' "$WAKEHUB_DB_PATH")" = '10001:10001' ] \
    || fail 'different-owner restore did not preserve 10001:10001'
  echo 'PASS: different-owner (10001) restore preserves owner'

  set_sentinel live
  expect_refused "$WORK/owner3.log" env PATH="$FAKEBIN2:$PATH" FAIL_CHOWN_PROBE=1 \
    bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
  grep -q '属主' "$WORK/owner3.log" || fail 'chown-permission refusal does not mention owner'
  assert_sentinel live
  [ "$(stat -c '%u:%g' "$WAKEHUB_DB_PATH")" = '10001:10001' ] \
    || fail 'chown-permission refusal changed live DB owner'
  echo 'PASS: chown without permission aborts, live DB intact'

  expect_refused "$WORK/owner4.log" env PATH="$FAKEBIN2:$PATH" \
    FAIL_CHOWN_TMP_ONCE=1 FAIL_CHOWN_MARKER="$WORK/fail-chown.marker" \
    bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
  grep -q '属主' "$WORK/owner4.log" || fail 'atomic chown failure does not mention owner'
  grep -q '已自动回滚' "$WORK/owner4.log" || fail 'atomic chown failure did not report rollback'
  assert_sentinel live
  [ "$(stat -c '%u:%g' "$WAKEHUB_DB_PATH")" = '10001:10001' ] \
    || fail 'atomic chown failure changed live DB owner'
  echo 'PASS: atomic-write chown failure aborts and rolls back, live DB intact'
  chown "$(id -u):$(id -g)" "$WAKEHUB_DB_PATH"
else
  echo 'SKIP: different-owner tests need root to chown the live DB to 10001'
fi

# --- WAL/SHM power-loss safety (P2-01) ---
# Live DB whose walmark row exists only in an uncheckpointed WAL:
# if the old WAL were ever attached to the incoming DB, walmark
# would appear there; if it is lost on rollback, walmark disappears.
make_live_wal_db() {
  rm -f "$1" "$1-wal" "$1-shm" "$1.restore-in-progress" \
    "$1.restore-isolated-wal" "$1.restore-isolated-shm" \
    "$1.restore-staged-wal" "$1.restore-staged-shm"
  python3 - "$1" "$2" <<'PY'
import os, sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("PRAGMA journal_mode=WAL")
c.execute("PRAGMA wal_autocheckpoint=0")
c.execute("CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL)")
c.execute("CREATE TABLE devices (id TEXT PRIMARY KEY, mac TEXT NOT NULL)")
c.execute("CREATE TABLE agents (id TEXT PRIMARY KEY, name TEXT NOT NULL)")
c.execute("CREATE TABLE sentinel (value TEXT NOT NULL)")
c.execute("CREATE TABLE walmark (value TEXT NOT NULL)")
c.execute("INSERT INTO sentinel VALUES (?)", (sys.argv[2],))
c.commit()
c.execute("PRAGMA wal_checkpoint(TRUNCATE)")
c.execute("INSERT INTO walmark VALUES ('old-wal')")
c.commit()
os._exit(0)  # no close: WAL stays uncheckpointed, -wal/-shm remain
PY
  [ -s "$1-wal" ] || fail "live WAL db setup left no -wal: $1"
  chmod 600 "$1"
}
assert_walmark() {
  # $1=db $2=present|absent. Opening the DB checkpoints its WAL,
  # so call only when the on-disk sidecar state no longer matters.
  python3 - "$1" "$2" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
tables = [r[0] for r in c.execute(
    "SELECT name FROM sqlite_master WHERE type='table' AND name='walmark'")]
values = [r[0] for r in c.execute("SELECT value FROM walmark")] if tables else []
c.close()
if sys.argv[2] == "present":
    assert values == ["old-wal"], values
else:
    assert values == [], values
PY
}
assert_no_swap_residue() {
  local p f
  for p in "$1.restore-in-progress" "$1.restore-isolated-wal" \
      "$1.restore-isolated-shm" "$1.restore-staged-wal" "$1.restore-staged-shm"; do
    if [ -e "$p" ] || [ -L "$p" ]; then fail "swap residue left behind: $p"; fi
  done
  for f in "$(dirname "$1")"/.wakehub-restore-tmp.*; do
    [ -e "$f" ] || [ -L "$f" ] || continue
    fail "restore tempfile residue left behind: $f"
  done
}

# Clean restore over a live WAL: incoming DB wins, old WAL never
# attached (no walmark), no sidecars/residue, mode 0600.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_ok "$WORK/wal-clean.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel incoming
assert_walmark "$WAKEHUB_DB_PATH" absent
if [ -e "$WAKEHUB_DB_PATH-wal" ] || [ -e "$WAKEHUB_DB_PATH-shm" ]; then
  fail 'old sidecars left next to restored DB'
fi
assert_no_swap_residue "$WAKEHUB_DB_PATH"
[ "$(stat -c '%a' "$WAKEHUB_DB_PATH")" = '600' ] || fail 'restored DB mode is not 600'
echo 'PASS: restore over live WAL does not attach old WAL, no residue'

# Unknown fault-inject value is ignored (whitelist, no backdoor).
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_ok "$WORK/wal-bogus.log" env WAKEHUB_RESTORE_FAULT_INJECT=bogus \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel incoming
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: unknown fault-inject value ignored'

# Kill at "prepared" (new DB staged + marker written, old sidecars
# untouched): old DB+WAL intact on disk; next restore recovers
# residue and completes. Do not open the DB between kill and rerun.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_refused "$WORK/wal-prepared.log" env WAKEHUB_RESTORE_FAULT_INJECT=prepared \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '故障注入' "$WORK/wal-prepared.log" || fail 'prepared kill did not report fault injection'
[ -f "$WAKEHUB_DB_PATH.restore-in-progress" ] || fail 'prepared kill left no marker'
[ -s "$WAKEHUB_DB_PATH-wal" ] || fail 'prepared kill touched old WAL'
[ ! -e "$WAKEHUB_DB_PATH.restore-isolated-wal" ] || fail 'prepared kill isolated sidecars early'
expect_ok "$WORK/wal-prepared2.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '提交前中断' "$WORK/wal-prepared2.log" || fail 'prepared residue recovery not reported'
assert_sentinel incoming
assert_walmark "$WAKEHUB_DB_PATH" absent
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: kill at prepared, next restore recovers and completes'

# Kill at "isolated" (old sidecars isolated, new DB not committed):
# no -wal next to the old DB, WAL preserved in isolation; next
# restore puts it back, snapshots, and completes.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_refused "$WORK/wal-isolated.log" env WAKEHUB_RESTORE_FAULT_INJECT=isolated \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
[ -f "$WAKEHUB_DB_PATH.restore-in-progress" ] || fail 'isolated kill left no marker'
[ ! -e "$WAKEHUB_DB_PATH-wal" ] || fail 'isolated kill left -wal next to old DB'
[ -s "$WAKEHUB_DB_PATH.restore-isolated-wal" ] || fail 'isolated kill lost old WAL'
expect_ok "$WORK/wal-isolated2.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '提交前中断' "$WORK/wal-isolated2.log" || fail 'isolated residue recovery not reported'
assert_sentinel incoming
assert_walmark "$WAKEHUB_DB_PATH" absent
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: kill at isolated, next restore recovers and completes'

# Kill at "isolated", then the rerun fails at the DB rename:
# recovery + rollback must restore the old DB with its WAL content.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_refused "$WORK/wal-isolated3.log" env WAKEHUB_RESTORE_FAULT_INJECT=isolated \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
expect_refused "$WORK/wal-isolated4.log" env PATH="$FAKEBIN2:$PATH" \
  FAIL_MV_ONCE=1 FAIL_MV_MARKER="$WORK/fail-mv-wal.marker" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '已自动回滚' "$WORK/wal-isolated4.log" || fail 'rename failure after residue recovery did not report rollback'
assert_sentinel live
assert_walmark "$WAKEHUB_DB_PATH" present
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: kill at isolated + rename failure rolls back old DB with WAL'

# Kill at "replaced" (new DB committed, isolation not yet cleaned):
# opening the DB shows the incoming DB without the old WAL; next
# restore cleans isolation/marker and completes.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_refused "$WORK/wal-replaced.log" env WAKEHUB_RESTORE_FAULT_INJECT=replaced \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
[ -f "$WAKEHUB_DB_PATH.restore-in-progress" ] || fail 'replaced kill left no marker'
[ -s "$WAKEHUB_DB_PATH.restore-isolated-wal" ] || fail 'replaced kill lost isolated old WAL'
assert_sentinel incoming
assert_walmark "$WAKEHUB_DB_PATH" absent
expect_ok "$WORK/wal-replaced2.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '已提交' "$WORK/wal-replaced2.log" || fail 'replaced residue recovery not reported'
assert_sentinel incoming
assert_walmark "$WAKEHUB_DB_PATH" absent
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: kill at replaced, new DB clean, next restore cleans residue'

# Permission failure while preparing the new DB (chmod on the
# tempfile, before any commit): abort + rollback, old DB+WAL intact.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_refused "$WORK/wal-chmod.log" env PATH="$FAKEBIN2:$PATH" \
  FAIL_CHMOD_TMP_ONCE=1 FAIL_CHMOD_MARKER="$WORK/fail-chmod.marker" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '权限' "$WORK/wal-chmod.log" || fail 'chmod failure not reported as permission problem'
grep -q '已自动回滚' "$WORK/wal-chmod.log" || fail 'chmod failure did not report rollback'
assert_sentinel live
assert_walmark "$WAKEHUB_DB_PATH" present
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: chmod failure aborts before commit, old DB with WAL intact'

# Rename failure with a live WAL: old sidecars restored from
# isolation, rollback keeps WAL content, no residue.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_refused "$WORK/wal-mv.log" env PATH="$FAKEBIN2:$PATH" \
  FAIL_MV_ONCE=1 FAIL_MV_MARKER="$WORK/fail-mv-wal2.marker" \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '已自动回滚' "$WORK/wal-mv.log" || fail 'rename failure (WAL) did not report rollback'
assert_sentinel live
assert_walmark "$WAKEHUB_DB_PATH" present
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: rename failure with live WAL rolls back with WAL intact'

# Isolated sidecars without a marker: provenance unknown, refuse
# and leave everything untouched (never guess, never delete).
make_live_wal_db "$WAKEHUB_DB_PATH" live
mv "$WAKEHUB_DB_PATH-wal" "$WAKEHUB_DB_PATH.restore-isolated-wal"
[ ! -e "$WAKEHUB_DB_PATH-shm" ] || mv "$WAKEHUB_DB_PATH-shm" "$WAKEHUB_DB_PATH.restore-isolated-shm"
expect_refused "$WORK/wal-nomarker.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '隔离残留' "$WORK/wal-nomarker.log" || fail 'isolated-without-marker refusal message missing'
[ -s "$WAKEHUB_DB_PATH.restore-isolated-wal" ] || fail 'refusal deleted isolated WAL'
mv "$WAKEHUB_DB_PATH.restore-isolated-wal" "$WAKEHUB_DB_PATH-wal"
[ ! -e "$WAKEHUB_DB_PATH.restore-isolated-shm" ] \
  || mv "$WAKEHUB_DB_PATH.restore-isolated-shm" "$WAKEHUB_DB_PATH-shm"
assert_sentinel live
assert_walmark "$WAKEHUB_DB_PATH" present
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: isolated sidecars without marker refused, untouched'

# Backup with residue marker present: refused (would silently miss
# uncheckpointed WAL); rerunning restore recovers first.
make_live_wal_db "$WAKEHUB_DB_PATH" live
expect_refused "$WORK/wal-backup0.log" env WAKEHUB_RESTORE_FAULT_INJECT=isolated \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
expect_refused "$WORK/wal-backup.log" bash "$ROOT/scripts/backup.sh" backup "$WORK/backups"
grep -q '标记' "$WORK/wal-backup.log" || fail 'backup-with-residue refusal does not mention marker'
expect_ok "$WORK/wal-backup2.log" bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
assert_sentinel incoming
assert_no_swap_residue "$WAKEHUB_DB_PATH"
echo 'PASS: backup refused with residue, restore recovers'

# Named volume: kill the helper at "isolated" — host survives and
# must roll the volume back to the old DB with its WAL, no residue.
: > "$FAKE_DOCKER_STATE"
make_live_wal_db "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" vol-live
expect_refused "$WORK/vol-wal.log" env \
  WAKEHUB_DB_PATH="$WORK/volhost/data/wakehub.db" WAKEHUB_VOLUME=wakehub_test_data \
  FAKE_DOCKER_VOLUME_EXISTS=1 FAKE_DOCKER_IMAGE_EXISTS=1 \
  WAKEHUB_RESTORE_FAULT_INJECT=isolated \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '已自动回滚' "$WORK/vol-wal.log" || fail 'volume kill did not report rollback'
assert_sentinel_in "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" vol-live
assert_walmark "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" present
assert_no_swap_residue "$FAKE_DOCKER_VOLUME_DIR/wakehub.db"
echo 'PASS: volume kill at isolated rolls back old DB with WAL'

# Named volume crafted residue, not committed (marker old = live
# DB): recovery renames isolated sidecar back, restore completes.
rm -f "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" "$FAKE_DOCKER_VOLUME_DIR/wakehub.db-wal" "$FAKE_DOCKER_VOLUME_DIR/wakehub.db-shm"
make_wakehub_db "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" vol-live
chmod 600 "$FAKE_DOCKER_VOLUME_DIR/wakehub.db"
printf 'dummy-wal' > "$FAKE_DOCKER_VOLUME_DIR/wakehub.db.restore-isolated-wal"
printf 'version=1\nold_inode=%s\nold_size=%s\nnew_inode=999999999\nnew_size=1\ntmp=.wakehub-restore-tmp.crafted\nstaged_wal=0\nstaged_shm=0\n' \
  "$(stat -c '%i' "$FAKE_DOCKER_VOLUME_DIR/wakehub.db")" \
  "$(stat -c '%s' "$FAKE_DOCKER_VOLUME_DIR/wakehub.db")" \
  > "$FAKE_DOCKER_VOLUME_DIR/wakehub.db.restore-in-progress"
expect_ok "$WORK/vol-residue1.log" env \
  WAKEHUB_DB_PATH="$WORK/volhost/data/wakehub.db" WAKEHUB_VOLUME=wakehub_test_data \
  FAKE_DOCKER_VOLUME_EXISTS=1 FAKE_DOCKER_IMAGE_EXISTS=1 \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '提交前中断' "$WORK/vol-residue1.log" || fail 'volume not-committed residue recovery not reported'
assert_sentinel_in "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" incoming
assert_no_swap_residue "$FAKE_DOCKER_VOLUME_DIR/wakehub.db"
echo 'PASS: volume not-committed residue recovered, restore completes'

# Named volume crafted residue, committed (marker new = live DB):
# recovery deletes isolated old sidecar, restore completes.
rm -f "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" "$FAKE_DOCKER_VOLUME_DIR/wakehub.db-wal" "$FAKE_DOCKER_VOLUME_DIR/wakehub.db-shm"
make_wakehub_db "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" vol-live
chmod 600 "$FAKE_DOCKER_VOLUME_DIR/wakehub.db"
printf 'dummy-wal' > "$FAKE_DOCKER_VOLUME_DIR/wakehub.db.restore-isolated-wal"
printf 'version=1\nold_inode=999999999\nold_size=1\nnew_inode=%s\nnew_size=%s\ntmp=.wakehub-restore-tmp.crafted\nstaged_wal=0\nstaged_shm=0\n' \
  "$(stat -c '%i' "$FAKE_DOCKER_VOLUME_DIR/wakehub.db")" \
  "$(stat -c '%s' "$FAKE_DOCKER_VOLUME_DIR/wakehub.db")" \
  > "$FAKE_DOCKER_VOLUME_DIR/wakehub.db.restore-in-progress"
expect_ok "$WORK/vol-residue2.log" env \
  WAKEHUB_DB_PATH="$WORK/volhost/data/wakehub.db" WAKEHUB_VOLUME=wakehub_test_data \
  FAKE_DOCKER_VOLUME_EXISTS=1 FAKE_DOCKER_IMAGE_EXISTS=1 \
  bash "$ROOT/scripts/backup.sh" restore "$INCOMING" --force
grep -q '已提交' "$WORK/vol-residue2.log" || fail 'volume committed residue recovery not reported'
assert_sentinel_in "$FAKE_DOCKER_VOLUME_DIR/wakehub.db" incoming
assert_no_swap_residue "$FAKE_DOCKER_VOLUME_DIR/wakehub.db"
echo 'PASS: volume committed residue cleaned, restore completes'

echo 'ALL PASS: backup/restore regression tests'
