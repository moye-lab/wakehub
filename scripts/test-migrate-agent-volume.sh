#!/usr/bin/env bash
# WH-002 回归：migrate-agent-volume.sh 镜像选择（假 docker 桩）。
# 场景：无容器+当前本地镜像 / 只有官方镜像 / 候选都不存在报错 /
# 现存 Agent 容器优先用其实际镜像。旧卷不存在走全新安装路径，
# 只验证镜像选择与新卷创建，不触碰真实 Docker。
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/bin" "$WORK/proj/scripts"
cp "$ROOT/docker-compose.yml" "$WORK/proj/"
cp "$ROOT/scripts/migrate-agent-volume.sh" "$WORK/proj/scripts/"
TAG="$(grep -m1 -E '^[[:space:]]*image:' "$ROOT/docker-compose.yml" | sed -E 's/.*://')"
cat > "$WORK/bin/docker" <<'STUB'
#!/bin/sh
# 状态经环境变量注入：FAKE_CONTAINER_IMAGE（空=无容器）、
# FAKE_IMAGES（空格分隔的本地镜像列表）
case "$1" in
ps) [ -n "${FAKE_CONTAINER_IMAGE:-}" ] && echo wakehub-agent-local; exit 0 ;;
inspect) echo "${FAKE_CONTAINER_IMAGE:-}"; exit 0 ;;
image)
  # docker image inspect <name>
  for img in ${FAKE_IMAGES:-}; do [ "$img" = "$3" ] && exit 0; done
  exit 1 ;;
volume)
  case "$2" in
    inspect) exit 1 ;;  # 旧卷不存在 -> 全新安装路径
    create) echo "$3"; exit 0 ;;
  esac ;;
run) echo PERMS_OK; exit 0 ;;
compose) exit 0 ;;
*) exit 0 ;;
esac
STUB
chmod +x "$WORK/bin/docker"
run_case() { # 名称 容器镜像 本地镜像列表 期望子串 期望退出码
  local name="$1" cimg="$2" images="$3" want="$4" want_rc="$5" out rc=0
  out="$(cd "$WORK/proj" && PATH="$WORK/bin:$PATH" FAKE_CONTAINER_IMAGE="$cimg" FAKE_IMAGES="$images" \
    bash scripts/migrate-agent-volume.sh 2>&1)" || rc=$?
  if [ "$rc" -ne "$want_rc" ]; then echo "FAIL $name: exit=$rc want=$want_rc"; echo "$out"; exit 1; fi
  case "$out" in *"$want"*) echo "OK   $name" ;; *) echo "FAIL $name: 缺少 [$want]"; echo "$out"; exit 1 ;; esac
}
run_case "无容器+当前本地镜像" "" "wakehub:$TAG" "复制载体镜像：wakehub:$TAG" 0
run_case "无容器+只有官方镜像" "" "moyelab/wakehub:$TAG" "复制载体镜像：moyelab/wakehub:$TAG" 0
run_case "候选都不存在报错" "" "" "本地没有当前版本镜像" 1
run_case "现存容器优先" "wakehub:old-custom" "wakehub:$TAG" "复制载体镜像：wakehub:old-custom" 0
echo "migrate-agent-volume 镜像选择回归全部通过 (tag=$TAG)"
