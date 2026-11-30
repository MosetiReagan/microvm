#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
owned_cluster=''
server_pid=''
cleanup() {
  if [[ -n "$server_pid" ]]; then kill "$server_pid" 2>/dev/null || true; wait "$server_pid" 2>/dev/null || true; fi
  if [[ -n "$owned_cluster" ]]; then "$pgbin/pg_ctl" -D "$owned_cluster" -m fast stop >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM
if [[ -z "${MVR_DATABASE_URL:-}" ]]; then
  pgbin="$(pg_config --bindir)"
  mkdir -p .dev/socket
  chmod 700 .dev .dev/socket
  if [[ ! -f .dev/postgres/PG_VERSION ]]; then "$pgbin/initdb" -D .dev/postgres -A trust --no-locale > .dev/init.log; fi
  if ! "$pgbin/pg_ctl" -D .dev/postgres status >/dev/null 2>&1; then
    "$pgbin/pg_ctl" -D .dev/postgres -l .dev/postgres.log -o "-k $PWD/.dev/socket -h '' -p 55440" -w start >/dev/null
    owned_cluster="$PWD/.dev/postgres"
  fi
  "$pgbin/createdb" -h "$PWD/.dev/socket" -p 55440 mvr_dev 2>/dev/null || true
  export MVR_DATABASE_URL="postgresql:///mvr_dev?host=$PWD/.dev/socket&port=55440"
fi
if [[ ! -d web/dist ]]; then npm ci --prefix web --no-audit --no-fund; npm run --prefix web build; fi
if [[ -z "${MVR_BOOTSTRAP_TOKEN:-}" ]]; then
  if [[ ! -f .dev-token ]]; then (umask 077; bin/server --bootstrap > .dev-token); fi
  export MVR_BOOTSTRAP_TOKEN="$(cat .dev-token)"
  echo 'Use the bootstrap credential in .dev-token (mode 0600) to sign in.'
fi
export MVR_LISTEN_ADDR="${MVR_LISTEN_ADDR:-127.0.0.1:8080}"
bin/server &
server_pid=$!
wait "$server_pid"
