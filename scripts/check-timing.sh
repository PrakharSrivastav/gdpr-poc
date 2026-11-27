#!/bin/sh
# How long does the catalogue query take? Runs it 200 times in one session, prints count, average and max in ms.
set -eu
cd "$(dirname "$0")/.."
allow=$(grep -v '^ *#' db/check/allowlist.txt | cut -d'|' -f1 | tr -d ' ' | grep -v '^$' | paste -sd, -)
q=$(grep -v '^--' db/check/unmarked.sql | tr '\n' ' ')
{
  printf "%s\n" "\\set allow '$allow'"
  printf "%s\n" "\\timing on"
  printf "%s\n" "\\o /dev/null"
  i=0; while [ $i -lt 200 ]; do echo "$q"; i=$((i+1)); done
} | scripts/psql.sh poc_app gdpr_poc -q \
  | awk '/^Time:/ {n++; s+=$2; if ($2>m) m=$2} END {printf "runs=%d average=%.3f ms max=%.3f ms\n", n, s/n, m}'
scripts/psql.sh poc_app gdpr_poc -At -c "SELECT count(*) || ' columns in the schema' FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid AND c.relkind='r' JOIN pg_namespace n ON n.oid=c.relnamespace AND n.nspname='field_service' WHERE a.attnum>0 AND NOT a.attisdropped"
