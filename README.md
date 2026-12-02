# MicroVM Artifact Registry

**Build once. Verify everywhere. Distribute microVM artifacts reliably.**

A self-hosted registry for versioned microVM images, root filesystems, kernels,
complete snapshot bundles and runtime packages. Package real files, publish
immutable manifests, store deduplicated content, verify publishers, evaluate host
compatibility, and distribute artifacts through authenticated host agents.

**Release: 0.1.0 preview.** The software lifecycle is tested locally without KVM.
A same-host Firecracker snapshot/restore qualification passed with a prepared
echo fixture. Simulated hosts are labelled throughout, and artifact transfers
do not execute VMs. Cross-host CPU compatibility remains unverified. See the
[delivery report](docs/implementation/FINAL_DELIVERY_REPORT.md) and
[capability report](docs/implementation/capabilities.json) for exact evidence.

## Quick start with Docker Compose

Requirements: Docker Engine with Compose. No KVM or cloud account is required.

```sh
cp .env.example .env
chmod 600 .env
# Replace BOTH values with independent random values (openssl rand -hex 32).
docker compose up --build -d
```

Open **http://localhost:8080**. Sign in using `MVR_BOOTSTRAP_TOKEN` from `.env`.
The API and dashboard share an origin. PostgreSQL, artifact data and a local
replica each use a persistent volume. The default listener is loopback only.
Use the [production guide](docs/operations/OPERATIONS.md) before remote access.
GitHub CI builds the image and verifies a fresh Compose deployment reaches
`/ready`. See the [delivery report](docs/implementation/FINAL_DELIVERY_REPORT.md)
for test evidence and qualification boundaries.

## Standalone or source installation

Install PostgreSQL 16+, Go 1.27.4 (or permit automatic Go toolchain download),
Node 22+ and Python 3.10+. Build and start with a dedicated empty database:

```sh
make build web
export MVR_DATABASE_URL='postgresql://registry:YOUR_PASSWORD@127.0.0.1:5432/registry?sslmode=disable'
export MVR_LISTEN_ADDR=127.0.0.1:8080
export MVR_STORAGE_DIR="$PWD/data"
bin/server --migrate
bin/server --init-storage
bin/server --bootstrap > .dev-token
chmod 600 .dev-token
bin/server
```

Use the generated token to log in. The standalone archive contains four Linux
binaries and the dashboard; set `MVR_WEB_DIR` to its `web` directory. Migrations
are embedded, transactional and checksummed. `server --config settings.json`
accepts string-valued `MVR_*` settings; explicit environment values win.
See [installation](docs/operations/INSTALLATION.md) for database setup, systemd,
configuration, upgrade and backups.

## Publish your first artifact

In another terminal:

```sh
export MVR_URL=http://127.0.0.1:8080
export MVR_TOKEN="$(cat .dev-token)"
bin/microvm-registry login "$MVR_URL"
mkdir -p /tmp/example-artifact
printf 'generated demo bytes; not a bootable filesystem\n' > /tmp/example-artifact/rootfs.ext4
bin/microvm-registry artifact create /tmp/example-artifact --name example --version 1.0.0
bin/microvm-registry pack /tmp/example-artifact -o /tmp/example.mvar
bin/microvm-registry push /tmp/example.mvar
bin/microvm-registry artifact inspect example:1.0.0
bin/microvm-registry verify example:1.0.0
bin/microvm-registry pull example:1.0.0 -o /tmp/download.mvar
bin/microvm-registry unpack /tmp/download.mvar -o /tmp/downloaded-example
bin/microvm-registry status
```

Use your actual rootfs/kernel/snapshot files for real workloads. The generated
fixture above tests storage and transfer; it cannot boot. `artifact create`
hashes regular files and generates a manifest. Review roles and runtime metadata
before publication. Full images require kernel plus disk; snapshots require VM
state, memory, runtime configuration, disk backing files and version metadata.

To sign, generate an offline key with `keygen`, add its **public** key through
Publishers in the dashboard, then `sign bundle --key private.json -o signed.mvar`.
Never upload the private key. Trust enforcement and revocation are explained in
[security](docs/security/SECURITY_MODEL.md). `verify` reports integrity and
current authenticity separately. Enable required signatures in namespace settings
or set `MVR_REQUIRE_SIGNATURES=true` globally.

## Delivered components

- Go REST API and CLI, PostgreSQL metadata, organizations/namespaces and roles.
- Streaming immutable filesystem CAS with checksums, quotas, deduplication,
  resumable upload sessions, range downloads, quarantine and safe garbage collection.
- Ed25519/DSSE manifests, revocable publisher trust and signed in-toto provenance.
- Firecracker-specific metadata checks and explicit Unix-socket snapshot adapter;
  metadata-only generic interfaces for additional VMMs.
- Linux host agent, separately labelled simulated profiles, persistent verified
  LRU cache, bandwidth limits, durable prioritized transfer jobs and lease recovery.
- Local and S3-compatible replica targets with multipart transfers and destination
  read-back verification. Filesystem CAS remains the authoritative primary store.
- React/TypeScript dashboard, Python SDK, public Go client, OpenAPI contract,
  metrics, audit, retention, diagnostics, recovery, Compose and systemd examples.

## Development and qualification

```sh
make test                  # real isolated PostgreSQL, Go race tests, Python tests
make e2e                   # CLI/SDK + two independent simulated host-agent processes
make web                   # type-check and build the dashboard
npm exec --prefix web -- playwright install --with-deps chromium
MVR_BROWSER_TESTS=1 make e2e # Chromium UI against the live E2E registry
make verify                # formatting, vet, tests, builds, migration consistency
make release               # Linux amd64/arm64 archives plus SHA256SUMS
```

`make test` needs local PostgreSQL server tools and runs as an ordinary user.
It creates and removes a private temporary cluster; it never changes the system
cluster. `MVR_TEST_DATABASE_URL` can point to a dedicated disposable test database.
For S3 protocol tests, see `scripts/test-s3.sh`. Hardware tests are explicit:
[qualification instructions](tests/hardware/README.md); missing prerequisites
produce a failing `BLOCKED_INFRASTRUCTURE` result, never a passing VM test.

## Documentation

- [Architecture](docs/architecture/ARCHITECTURE.md), [artifact specification](spec/ARTIFACT_FORMAT_SPEC.md),
  [JSON Schema](spec/manifest-v1.schema.json), [compatibility](spec/COMPATIBILITY_SPEC.md).
- [REST API](docs/api/API.md), [OpenAPI JSON](docs/api/openapi.json),
  [CLI reference](docs/api/CLI.md), [Python SDK](sdk/python/README.md).
- [Host agents and replicas](docs/operations/DISTRIBUTION.md),
  [operations and recovery](docs/operations/OPERATIONS.md),
  [known limits](docs/implementation/KNOWN_LIMITATIONS.md), [release notes](CHANGELOG.md).
- Demo: `PYTHONPATH=sdk/python python3 examples/demo.py` creates real generated
  records in a visibly labelled `demo` namespace and writes a private `.demo-token`.
- [Contributing](CONTRIBUTING.md), [security policy](SECURITY.md), [Apache-2.0 license](LICENSE).
