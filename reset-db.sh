#!/usr/bin/env bash
set -euo pipefail
read -r -p "Type YES to delete Docker DB/Redis/model volumes (XAMPP MariaDB is untouched): " CONFIRM
if [[ "${CONFIRM}" != "YES" ]]; then
  echo "Cancelled."
  exit 0
fi
docker compose -f docker-compose.yml -f docker-compose.dev.yml down -v --remove-orphans
echo "Volumes removed."
