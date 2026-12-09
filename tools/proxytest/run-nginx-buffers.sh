#!/usr/bin/env bash
# Tests whether raising nginx's proxy_buffer_size lets post-quantum response
# headers through. Step 1 checks each config with `nginx -t`; step 2 runs the
# same scenarios and limit probes as run.sh against the configs that start.
# Usage: ./run-nginx-buffers.sh   (KEEP=1 leaves containers running)
# Needs: docker (compose v2), Go >= 1.22 on the host.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p .build
ARCH=$(docker version --format '{{.Server.Arch}}')
CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -o .build/backend ./backend
go build -o .build/client ./client

echo "== nginx -t per config =="
for img in nginx:1.30.8 nginx:1.31.10; do
  for c in conf/nginx.conf conf/nginx-buffers/*.conf; do
    out=$(docker run --rm --add-host backend-go:127.0.0.1 \
      -v "$PWD/$c:/etc/nginx/conf.d/default.conf:ro" "$img" nginx -t 2>&1 \
      | grep -E 'emerg|successful' | sed 's/^.*nginx: //; s/^.*\[emerg\] [0-9#]*: //' | head -1 || true)
    echo "$img $(basename "$c"): $out"
  done
done | tee .build/nginx-buffers-config.txt

echo; echo "== traffic =="
docker compose -f nginx-buffers.compose.yaml up -d --force-recreate >/dev/null
trap '[ "${KEEP:-0}" = 1 ] || docker compose -f nginx-buffers.compose.yaml down >/dev/null 2>&1' EXIT
sleep 2
./.build/client -targets "\
nginx 1.30.8 default=http://localhost:18190,\
nginx 1.30.8 proxy_buffer_size 8k=http://localhost:18191,\
nginx 1.30.8 8k + proxy_busy_buffers_size 16k=http://localhost:18192,\
nginx 1.30.8 16k + proxy_busy_buffers_size 24k=http://localhost:18193,\
nginx 1.31.10 default=http://localhost:18194,\
nginx 1.31.10 proxy_buffer_size 8k=http://localhost:18195,\
nginx 1.31.10 16k + proxy_busy_buffers_size 24k=http://localhost:18196" | tee .build/nginx-buffers-results.md
