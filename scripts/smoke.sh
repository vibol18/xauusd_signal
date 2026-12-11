#!/usr/bin/env bash
# End-to-end smoke check: waits for every service, then verifies the public API.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

BACKEND="${BACKEND_URL:-http://localhost:8088}"
AI="${AI_URL:-http://localhost:8000}"
FRONTEND="${FRONTEND_URL:-http://localhost:3000}"
MAX_WAIT="${MAX_WAIT:-180}"

wait_for() {
  local name="$1" url="$2" waited=0
  printf 'waiting for %-12s' "$name"
  until curl -fsS "$url" >/dev/null 2>&1; do
    waited=$((waited + 2))
    if [ "$waited" -ge "$MAX_WAIT" ]; then
      echo " TIMEOUT"
      return 1
    fi
    printf '.'
    sleep 2
  done
  echo " OK"
}

wait_for frontend "$FRONTEND/health"
wait_for go-backend "$BACKEND/health"
wait_for python-ai "$AI/health"

echo
echo "Checking API endpoints..."
curl -fsS "$BACKEND/api/v1/candles?symbol=XAUUSD&timeframe=M15&limit=5" \
  | python3 -c 'import json,sys; d=json.load(sys.stdin); print("candles:", len(d.get("candles", d if isinstance(d,list) else [])))'
curl -fsS "$BACKEND/api/v1/signals?limit=5" >/dev/null && echo "signals: OK"
curl -fsS "$BACKEND/api/v1/stats" >/dev/null && echo "stats: OK"
curl -fsS "$BACKEND/api/v1/settings" >/dev/null && echo "settings: OK"
curl -fsS "$BACKEND/metrics" | grep -q 'ticks_total' && echo "metrics: OK"
curl -fsS "$AI/models" >/dev/null && echo "ai models: OK"

echo
echo "Smoke test passed."
