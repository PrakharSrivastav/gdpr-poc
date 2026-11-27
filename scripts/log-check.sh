#!/bin/sh
# Builds the image (the build itself runs the check on the Go code and fails on a finding), then runs the check
# three ways: on the Go code (must pass), on the bad example (must give exactly its known number of findings)
# and on the ok example (must pass). It succeeds only when all three come out so.
set -u
cd "$(dirname "$0")/.."
# The number of calls in go/internal/logcheck/testdata/bad that the check must report.
want_bad=6
docker compose --progress plain build web || exit 1
run() { docker compose run --rm log-check "$@"; }
echo
echo "== 1. the Go code of the repo: must pass =="
run /src; repo=$?
echo "exit code: $repo"
echo
echo "== 2. the bad example: must give $want_bad findings =="
out=$(run /src/internal/logcheck/testdata/bad); bad=$?
printf '%s\n' "$out"
found=$(printf '%s\n' "$out" | grep -c '^/src/.*\.go:[0-9][0-9]*: ')
echo "exit code: $bad, findings: $found"
echo
echo "== 3. the ok example: must pass =="
run /src/internal/logcheck/testdata/ok; ok=$?
echo "exit code: $ok"
echo
if [ "$repo" -eq 0 ] && [ "$bad" -eq 1 ] && [ "$found" -eq "$want_bad" ] && [ "$ok" -eq 0 ]; then
  echo "LOG-CHECK PASS: the repo is clean, the bad example gives its $want_bad findings, the ok example passes"
else
  echo "LOG-CHECK FAIL: repo $repo (want 0), bad example $bad (want 1) with $found findings (want $want_bad), ok example $ok (want 0)"
  exit 1
fi
