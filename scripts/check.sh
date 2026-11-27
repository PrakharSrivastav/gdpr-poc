#!/bin/sh
# Runs the unmarked-column check. Exit 1 and print the columns when it finds any.
# Optional: CHECK_PRELUDE=<sql file> runs first in the same transaction; everything is rolled back.
set -eu
cd "$(dirname "$0")/.."
allow=$(grep -v '^ *#' db/check/allowlist.txt | cut -d'|' -f1 | tr -d ' ' | grep -v '^$' | paste -sd, -)
out=$({
  echo "\\set allow '$allow'"
  echo "BEGIN;"
  [ -n "${CHECK_PRELUDE:-}" ] && cat "$CHECK_PRELUDE"
  cat db/check/unmarked.sql
  echo "ROLLBACK;"
} | scripts/psql.sh poc_migrator gdpr_poc -v ON_ERROR_STOP=1 -q -At -F ' : ')
if [ -n "$out" ]; then
  echo "CHECK FAILED. Columns without a decision:"
  echo "$out" | sed 's/^/  /'
  exit 1
fi
echo "CHECK OK: every text, bytea and json column has a personal type with a subject, or the note personal=no."
