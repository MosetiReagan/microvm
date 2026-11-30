#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
archive="${1:-dist/microvm-registry-0.1.0-preview.1-linux-amd64.tar.gz}"
stage="$(mktemp -d /tmp/mvr-release.XXXXXX)"
trap 'rm -rf "$stage"' EXIT
tar -xzf "$archive" -C "$stage"
export MVR_BIN_DIR="$stage/bin"
export MVR_E2E_WEB_DIR="$stage/web"
"$stage/bin/microvm-registry" --help >/dev/null
scripts/test-db.sh python3 tests/e2e/lifecycle.py
