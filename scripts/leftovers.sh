#!/bin/sh
# Where clear e-mail addresses are still lying after the encryption job. Reports only, always exit 0
# when it can look. The table files should show 0. The write-ahead log and the server log are known gaps.
set -eu
cd "$(dirname "$0")/.."
q() { docker compose exec -T db psql -X -U postgres -d gdpr_poc -At -c "$1"; }
q "CHECKPOINT" >/dev/null
data=$(q "SHOW data_directory")
for t in contact_person technician app_user work_order; do
  f=$(q "SELECT pg_relation_filepath('field_service.$t')")
  echo "$t table file, lines with a clear e-mail: $(docker compose exec -T db grep -ac '@example.invalid' "$data/$f" || true)"
done
echo "WAL files holding a clear e-mail: $(docker compose exec -T db sh -c "grep -al '@example.invalid' $data/pg_wal/0* | wc -l")"
echo "planner statistics rows holding a clear e-mail: $(q "SELECT count(*) FROM pg_statistic s WHERE s::text LIKE '%@example.invalid%'" 2>&1)"
echo "server log lines holding a clear e-mail: $(docker compose logs db 2>&1 | grep -c '@example.invalid' || true)"
docker compose logs db 2>&1 | grep '@example.invalid' | head -3 || true
