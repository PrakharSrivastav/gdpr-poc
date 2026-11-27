#!/bin/sh
# Applies the migrations in name order as the migration role (not owner, not superuser).
# Each file and its bookkeeping row are one transaction: it commits whole or not at all, and the
# script stops with a non-zero exit at the first failure.
# MIGRATIONS_DIR points the script at another folder; the proof of this behaviour uses it.
set -eu
cd "$(dirname "$0")/.."
dir="${MIGRATIONS_DIR:-db/migrations}"
P="scripts/psql.sh poc_migrator gdpr_poc"
# Bookkeeping table of this script. Plain text on purpose: it is on the check's list of exceptions.
$P -q -c "CREATE TABLE IF NOT EXISTS schema_migration (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"
for f in "$dir"/*.sql; do
  v=$(basename "$f")
  done_already=$($P -At -c "SELECT count(*) FROM schema_migration WHERE version = '$v'")
  if [ "$done_already" = "1" ]; then echo "skip   $v"; continue; fi
  echo "apply  $v"
  # psql's -1 does nothing for SQL on stdin, so the transaction is written out. With
  # ON_ERROR_STOP psql stops at the first error and exits non-zero before COMMIT, which rolls back.
  if ! { echo "BEGIN;"; echo "INSERT INTO schema_migration (version) VALUES ('$v');"; cat "$f"; echo; echo "COMMIT;"; } \
      | $P -v ON_ERROR_STOP=1 -q; then
    echo "FAILED $v: nothing of it is applied" >&2
    exit 1
  fi
done
