#!/bin/bash

# Reset stuck build states in the PostgreSQL control-plane database.
set -euo pipefail

if [ -z "${DATABASE_URL:-}" ]; then
  echo "DATABASE_URL is required (PostgreSQL DSN)" >&2
  exit 2
fi
if ! command -v psql >/dev/null 2>&1; then
  echo "psql is required" >&2
  exit 2
fi

echo "Resetting stuck build statuses..."
psql "$DATABASE_URL" -c \
  "UPDATE projects SET build_status='pending', task_id='', docker_image='' WHERE build_status='building';"
echo "Done."
