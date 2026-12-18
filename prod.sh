#!/usr/bin/env bash
set -euo pipefail
export GIT_SHA="${GIT_SHA:-$(git rev-parse --short HEAD 2>/dev/null || echo prod)}"

echo "[GoldSignal] Starting production-like build (GIT_SHA=${GIT_SHA})..."
docker compose up -d --build --wait

echo ""
echo "Frontend http://localhost:3000, Backend http://localhost:8088, AI http://localhost:8000"
echo ""
docker compose ps
