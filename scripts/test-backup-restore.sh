#!/usr/bin/env bash
# Regression tests for backup/restore:
#   - database + secrets + .env restore round-trip
#   - corrupt / wrong-schema / empty SQLite archives are rejected
#     without changing the live database
#   - archives containing symlink members are rejected
#   - secret copy failure during backup is not silent (no archive)
#   - a failure mid-restore rolls DB/secrets/.env back automatically
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
export WAKEHUB_DB_PATH="$WORK/data/wakehub.db"
export WAKEHUB_ENV_FILE="$WORK/.env"
mkdir -p "$WORK/data" "$WORK/backups"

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
if [ -n "\${FAIL_CP_DEST:-}" ] && [ "\${last:-}" = "\$FAIL_CP_DEST" ] \\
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

echo 'ALL PASS: backup/restore regression tests'
