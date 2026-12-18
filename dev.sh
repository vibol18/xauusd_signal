#!/usr/bin/env bash
set -euo pipefail
export GIT_SHA="${GIT_SHA:-$(git rev-parse --short HEAD 2>/dev/null || echo dev)}"

echo "[GoldSignal] Starting dev mode (GIT_SHA=${GIT_SHA})..."
docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d --build --wait

echo ""
echo "Frontend http://localhost:3000, Backend http://localhost:8088, AI http://localhost:8000"
echo ""
docker compose -f docker-compose.yml -f docker-compose.dev.yml ps
echo ""
echo "=== Last 30 log lines ==="
docker compose -f docker-compose.yml -f docker-compose.dev.yml logs --tail 30
