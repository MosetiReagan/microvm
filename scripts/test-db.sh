#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ -n "${MVR_TEST_DATABASE_URL:-}" ]]; then
  if [[ $# -eq 0 ]]; then set -- go test -race -count=1 ./...; fi
  exec "$@"
fi
pgbin="$(pg_config --bindir)"
testroot="$(mktemp -d /tmp/mvr-pg.XXXXXX)"
mkdir "$testroot/socket"
cleanup() { "$pgbin/pg_ctl" -D "$testroot/db" -m immediate stop >/dev/null 2>&1 || true; rm -rf "$testroot"; }
trap cleanup EXIT
"$pgbin/initdb" -D "$testroot/db" -A trust --no-locale >"$testroot/init.log"
"$pgbin/pg_ctl" -D "$testroot/db" -l "$testroot/postgres.log" -o "-k $testroot/socket -h '' -p 55439 -F" -w start >/dev/null
"$pgbin/createdb" -h "$testroot/socket" -p 55439 mvr_test
export MVR_TEST_DATABASE_URL="postgresql:///mvr_test?host=$testroot/socket&port=55439"
if [[ $# -eq 0 ]]; then set -- go test -race -count=1 ./...; fi
"$@"
