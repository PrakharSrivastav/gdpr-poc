#!/bin/sh
# Usage: scripts/psql.sh <role> <database> [psql args...]   (SQL on stdin or via -c / -f -)
# Runs psql inside the database container so no local psql is needed.
role="$1"; db="$2"; shift 2
exec docker compose exec -T db psql -X -U "$role" -d "$db" "$@"
