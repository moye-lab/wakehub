#!/usr/bin/env bash
# 版本一致性检查：服务端/Agent/前端/lockfile/compose/README/sw/backup
# 全部引用同一版本号，任一漂移即失败。用法: scripts/check-version.sh
set -euo pipefail
cd "$(dirname "$0")/.."
VER="$(grep -o 'serverVersion = "[^"]*"' internal/api/router.go | cut -d'"' -f2)"
[ -n "$VER" ] || { echo "FAIL: 读不到 serverVersion"; exit 1; }
fail=0
check() { # 文件 特征串
  if grep -qF "$2" "$1"; then echo "OK   $1"; else echo "FAIL $1 缺少: $2"; fail=1; fi
}
check internal/agent/client.go "agentVersion = \"$VER\""
check web/package.json "\"version\": \"$VER\""
check web/package-lock.json "\"version\": \"$VER\""
check docker-compose.yml "image: wakehub:$VER"
check README.md "moyelab/wakehub:$VER"
check README.en.md "moyelab/wakehub:$VER"
check README.en.md "# WakeHub v$VER"
check web/public/sw.js "wakehub-shell-v$VER"
check scripts/backup.sh "wakehub:$VER"
check CHANGELOG.md "## v$VER"
[ "$fail" -eq 0 ] && echo "版本一致: $VER" || { echo "版本漂移，见上"; exit 1; }
