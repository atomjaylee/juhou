#!/bin/sh
set -eu

cd "$(dirname "$0")"

printf '%s\n' '正在构建追光镜像…'
docker compose build juhou

printf '%s\n' '正在更新追光容器…'
if ! docker compose up -d --no-build --pull never --no-deps --wait --wait-timeout 30 juhou; then
  docker compose logs --tail 40 juhou >&2 || true
  exit 1
fi

if command -v curl >/dev/null 2>&1 && address=$(docker compose port juhou 8080 2>/dev/null) && [ -n "$address" ]; then
  case "$address" in
    0.0.0.0:*) address="127.0.0.1:${address##*:}" ;;
    '[::]:'*|:::*) address="[::1]:${address##*:}" ;;
  esac
  url="http://$address"
  if ! curl --fail --silent --noproxy '*' --max-time 2 \
    --retry 15 --retry-delay 1 --retry-connrefused --retry-max-time 30 "$url/healthz" >/dev/null; then
    printf '追光启动后未通过健康检查（%s/healthz）。\n' "$url" >&2
    docker compose logs --tail 40 juhou >&2 || true
    exit 1
  fi
  printf '追光已就绪，访问 %s\n' "$url"
else
  printf '%s\n' '追光容器已启动。'
fi
