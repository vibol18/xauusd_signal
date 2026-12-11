#!/usr/bin/env bash
# Fail unless every core container reports healthy.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

services=(redis python-ai go-backend frontend)
failed=0

# XAMPP MariaDB runs on the Windows host, not as a compose service. Check it
# directly so a database outage fails the health check.
db_port="${MYSQL_PORT:-3306}"
if (exec 3<>/dev/tcp/127.0.0.1/"$db_port") 2>/dev/null; then
  exec 3<&- 3>&-
  echo "OK   xampp-mysql (127.0.0.1:$db_port)"
else
  echo "FAIL xampp-mysql: 127.0.0.1:$db_port unreachable"
  failed=1
fi

for svc in "${services[@]}"; do
  id="$(docker compose ps -q "$svc" 2>/dev/null || true)"
  if [ -z "$id" ]; then
    echo "FAIL $svc: container not running"
    failed=1
    continue
  fi
  status="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$id")"
  if [ "$status" = "healthy" ]; then
    echo "OK   $svc"
  else
    echo "FAIL $svc: $status"
    failed=1
  fi
done
exit "$failed"
