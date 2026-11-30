#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
# Requires a moto_server executable (pip install 'moto[server]==5.1.18') or a
# supplied S3-compatible configuration. No AWS account or cloud calls are used.
if [[ -n "${MVR_TEST_S3_CONFIG:-}" ]]; then
  exec go test -count=1 -v ./internal/storage -run TestS3
fi
moto="${MVR_MOTO_SERVER:-moto_server}"
work="$(mktemp -d /tmp/mvr-s3.XXXXXX)"
port="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')"
"$moto" -H 127.0.0.1 -p "$port" >"$work/moto.log" 2>&1 &
moto_pid=$!
cleanup() { kill "$moto_pid" 2>/dev/null || true; wait "$moto_pid" 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT
python3 - "$port" "$work/config.json" <<'PY'
import json,sys,time,urllib.request
port=int(sys.argv[1]);url=f'http://127.0.0.1:{port}'
for i in range(100):
 try:
  urllib.request.urlopen(urllib.request.Request(url+'/mvr-test',data=b'',method='PUT')).close();break
 except OSError: time.sleep(.05)
else: raise SystemExit('S3 test service unavailable')
with open(sys.argv[2],'w') as f:json.dump(dict(endpoint=url,region='us-east-1',bucket='mvr-test',access_key='local-test',secret_key='local-test',allow_http=True),f)
PY
export MVR_TEST_S3_CONFIG="$work/config.json"
go test -count=1 -v ./internal/storage -run TestS3
if [[ "${MVR_S3_E2E:-0}" == "1" ]]; then scripts/test-db.sh python3 tests/e2e/lifecycle.py; fi
