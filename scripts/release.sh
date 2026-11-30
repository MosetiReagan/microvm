#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version="${MVR_VERSION:-0.1.0-preview.1}"
npm ci --prefix web --no-audit --no-fund
npm run --prefix web build
mkdir -p dist
for arch in amd64 arm64; do
  stage="$(mktemp -d)"
  mkdir -p "$stage/bin" "$stage/web"
  for name in server worker host-agent microvm-registry; do
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags='-s -w' -o "$stage/bin/$name" "./cmd/$name"
  done
  cp -r web/dist/. "$stage/web/"
  cp README.md LICENSE NOTICE SECURITY.md CHANGELOG.md CONTRIBUTING.md "$stage/"
  cp -r docs spec migrations "$stage/"
  tar -C "$stage" -czf "dist/microvm-registry-${version}-linux-${arch}.tar.gz" .
  rm -rf "$stage"
done
python3 -m pip wheel --no-deps --wheel-dir dist ./sdk/python
(cd dist && sha256sum *.tar.gz *.whl > SHA256SUMS)
