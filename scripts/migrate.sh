#!/bin/sh
# Applies db/migrations/*.sql in name order as the migration role (not owner, not superuser).
set -eu
cd "$(dirname "$0")/.."
P="scripts/psql.sh poc_migrator gdpr_poc"
# Bookkeeping table of this script. Plain text on purpose: it is on the check's allow-list.
$P -q -c "CREATE TABLE IF NOT EXISTS schema_migration (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"
for f in db/migrations/*.sql; do
  v=$(basename "$f")
  done_already=$($P -At -c "SELECT count(*) FROM schema_migration WHERE version = '$v'")
  if [ "$done_already" = "1" ]; then echo "skip   $v"; continue; fi
  echo "apply  $v"
  { echo "INSERT INTO schema_migration (version) VALUES ('$v');"; cat "$f"; } \
    | $P -v ON_ERROR_STOP=1 -1 -q 2>&1 | grep -v '^$' || true
  # grep hides psql's exit code in the pipe; verify by reading the bookkeeping row
  ok=$($P -At -c "SELECT count(*) FROM schema_migration WHERE version = '$v'")
  [ "$ok" = "1" ] || { echo "FAILED $v" >&2; exit 1; }
done
