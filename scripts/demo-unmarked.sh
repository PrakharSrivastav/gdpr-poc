#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
echo "== 1. check on the real schema =="
scripts/check.sh
echo
echo "== 2. check after db/demo/unmarked_column.sql (applied, then rolled back) =="
set +e
CHECK_PRELUDE=db/demo/unmarked_column.sql scripts/check.sh
rc=$?
set -e
echo "exit code: $rc"
echo
echo "== 3. check again: the demo column is gone =="
scripts/check.sh
[ "$rc" -ne 0 ]
