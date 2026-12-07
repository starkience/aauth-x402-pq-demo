#!/usr/bin/env bash
# One command: build backend + client, start the bench, run all scenarios,
# print the table and the proxies' error log lines, stop the containers.
# Usage: ./run.sh            (KEEP=1 ./run.sh leaves containers running)
# Needs: docker (compose v2), Go >= 1.22 on the host.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p .build
ARCH=$(docker version --format '{{.Server.Arch}}')
CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -o .build/backend ./backend
go build -o .build/client ./client
docker compose up -d --force-recreate >/dev/null
trap '[ "${KEEP:-0}" = 1 ] || docker compose down >/dev/null 2>&1' EXIT
./.build/client -targets "\
go net/http (direct)=http://localhost:18080,\
node http (direct)=http://localhost:18081,\
nginx 1.30.8=http://localhost:18082,\
nginx 1.31.10=http://localhost:18083,\
caddy 2.11.9=http://localhost:18084,\
haproxy 3.4.9=http://localhost:18085,\
envoy 1.40.2=http://localhost:18086,\
traefik 3.8.0=http://localhost:18087" | tee .build/results.md
echo; echo "== Node $(docker compose exec -T backend-node node -v) as HTTP client, default options, direct to backend-go =="
docker compose exec -T backend-node node - < node-client.js | tee -a .build/results.md
echo; echo "== proxy log lines mentioning errors / non-2xx =="
docker compose logs --no-color nginx-stable nginx-mainline caddy haproxy envoy traefik 2>&1 \
  | grep -iE 'error|warn|too (big|large|long)|exceed|overflow|header|" (4|5)[0-9][0-9] | (4|5)[0-9][0-9] ' \
  | grep -v 'docker-entrypoint' | cut -c1-400 || true
