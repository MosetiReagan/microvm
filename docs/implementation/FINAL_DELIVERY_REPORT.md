# Final delivery report

Recorded **2026-11-30**. Release **0.1.0-preview.1**. Repository: `microvm`.

## Recovery and result

The earlier conversation stopped at a session limit with an uncommitted Go
registry and an unverified signatures migration; the checked-in README still
described a Rust VMM bootstrap. That migration failure is resolved. The working
product is now a self-hosted **MicroVM Artifact Registry**, with source, operating
instructions, tests, CI, release tooling and local Linux release archives.
The repository and GitHub-built archives are now available on GitHub. The
original Rust scaffold remains in Git history. Work was committed in focused
architecture, core registry, distribution, CLI/SDK, dashboard, hardening,
deployment and delivery milestones.

**Assessment:** ready for evaluation as a software preview qualified locally
and in GitHub CI.
This report does **not** certify production deployment, artifact-driven guest
execution, guest isolation, or cross-host CPU compatibility. A same-host
Firecracker fixture snapshot/restore pass is recorded below; it does not remove
those limits.

## Delivered architecture and features

- Four Go executables: API server, optional worker, CLI and non-executing host agent.
- PostgreSQL metadata with four ordered checksummed migrations, organizations,
  namespaces, scoped roles, bcrypt accounts, token expiry/revocation, host identity,
  immutable manifests, deletion tombstones, audit and durable jobs.
- Filesystem primary CAS with streaming SHA-256, atomic publication, verification
  on dedup, quotas, bounded upload chunks, persistent resume offsets, ranges,
  quarantine records, reference-safe garbage collection and recovery diagnostics.
- Versioned manifest/schema, regular-file USTAR bundles, optional bounded gzip,
  no-follow packaging sources, safe extraction, snapshot completeness requirements,
  and explicit disk/memory/state relationships. Diff bases must be explicit resources.
- Ed25519/DSSE canonical manifest signatures, current publisher trust/revocation,
  offline local keys, signer/scanner integration interfaces, and signed in-toto
  provenance bound to the canonical manifest digest.
- Backend-specific compatibility reports and a Firecracker Unix-socket adapter.
  Additional VMMs have metadata extension interfaces without claimed restore support.
- Prioritized durable host transfers, scoped opaque leases, renewal/cancellation,
  Linux capability observation, labelled simulated profiles, persistent verified
  host CAS/LRU, bandwidth limits, resumable object download and restart cache reuse.
- Local and S3-compatible replication with bounded multipart transfers,
  destination read-back hashing, immutable receipts, retry limits and audit.
- Namespace quota/settings/retention, tagged-version protection, metrics, request
  IDs, structured logs, health/readiness, diagnostics and stale-work cleanup.
- Complete React/TypeScript dashboard with live API actions, safe streaming download
  handling, persistent upload sessions, empty/error/loading states and responsive
  layouts. Demo mode seeds real labelled generated records.
- Go client, installable dependency-free Python SDK, CLI administration and artifact
  workflows, OpenAPI 3.1 contract, Compose, systemd/reverse-proxy examples and CI.

See `capabilities.json` for feature-level status and `KNOWN_LIMITATIONS.md` for
intentional boundaries. The authoritative primary remains filesystem-backed;
S3 is a replication backend rather than automatic primary failover.

## Executed qualification and evidence

| Check | Actual result | Evidence |
| --- | --- | --- |
| `make verify` | PASS: real isolated PostgreSQL Go race suite, Python tests, vet, formatting, all binaries and migration consistency | `evidence/verify.txt` |
| `make web` | PASS: TypeScript and Vite production build | `evidence/release-build.txt` |
| `MVR_BROWSER_TESTS=1 make e2e` | PASS: real server/DB/CLI/SDK, two independent simulated agents and one observed Linux agent; Chromium desktop/mobile and API token creation | `evidence/e2e-browser.txt` |
| Local S3 protocol qualification | PASS: 32 MiB+ multipart upload/read-back, immutable retry, full local + S3-compatible replication E2E using Moto | `evidence/s3.txt` |
| Standalone extracted amd64 release | PASS: fresh extraction, new DB, signed pack/publish/pull, three agent processes, replica, audit, isolation and safe GC | `evidence/release-smoke.txt` |
| Python SDK installation | PASS: clean virtual environment install/import | `evidence/sdk-install.txt` |
| OpenAPI validation | PASS: independent OpenAPI 3.1 validator; 49 paths / 70 route operations | `evidence/openapi.txt` |
| Go vulnerability scan | No vulnerabilities found with patched dependencies and Go 1.27.4 | `evidence/govulncheck.txt` |
| npm dependency audit | 0 vulnerabilities, including development dependencies | `evidence/npm-audit.txt` |
| Compose configuration and startup | PASS: local configuration validation, plus GitHub CI image build and fresh Compose deployment through `/ready` | `evidence/compose-config.txt`; [containers job](https://github.com/MosetiReagan/microvm/actions/runs/46454736961/job/141974495402) |
| Hardware test compilation | PASS | `evidence/hardware-compile.txt` |
| Initial hardware gate | BLOCKED_INFRASTRUCTURE because KVM, Firecracker and fixtures were unavailable in that run | `evidence/hardware-gate.txt` |
| Same-host Firecracker qualification | PASS: full snapshot, source stop, restore in a new VMM and fresh guest vsock echo; cross-host restore unverified | `evidence/hardware-qualification.json` |
| Linux amd64 and arm64 archives | Built; amd64 executed, arm64 cross-compiled only; SHA256SUMS generated | `dist/` in repository root |
| GitHub CI after runner fix | PASS: complete verification job, browser E2E, S3 protocol tests, SDK installation and Compose startup | [run 46455993650](https://github.com/MosetiReagan/microvm/actions/runs/46455993650); `evidence/github-qualification.json` |
| GitHub release archive workflow | PASS: amd64/arm64 archives and Python wheel uploaded; downloaded checksums verified; extracted amd64 signed lifecycle passed against fresh PostgreSQL | [run 46456087285](https://github.com/MosetiReagan/microvm/actions/runs/46456087285); `evidence/github-archive-smoke.txt` |

The software E2E used a generated **10,223,616-byte** artifact. It exercised
packaging/compression, signing, intentionally interrupted upload/resume,
idempotent immutable retry, inspection/current trust, tags, ranged download,
CLI pull/extraction, compatibility, host distribution, cache hits across process
restarts, replication, audit, denied cross-tenant reads, deletion and real
age-gated garbage collection. It did not boot the generated bytes as a guest.

Security integration tests additionally cover revoked/expired credentials,
publisher/reader/host authorization, namespace denial, bad chunk hashes, duplicate
offsets, incomplete/expired/cancelled uploads, recovery of unacknowledged disk
tails, quotas, signed provenance, publisher revocation, immutable publication
races, GC/publication lock exclusion, live-reference preservation, deletion
tombstones and retention protection of tagged versions. Archive/storage tests
cover malformed/truncated content, unsafe member types, symlinks, corruption and
bounded streaming. Cache tests force an interrupted HTTP response and verify a
real ranged retry, persistent reuse, corruption recovery, pruning and locking.

Browser qualification discovered and fixed a one-time-token display bug during
refresh. The initial dependency scan identified affected pgx, x/text and AWS SDK
versions; these were upgraded. Vite was upgraded after the full npm audit.
No known failing software qualification gate remains in the recorded checks.
This is evidence from the local environment, not an independent security audit.

## Performance measurements

Linux amd64, Intel Xeon Platinum 8488C, two logical CPUs available to the Go
benchmark process, Go 1.27.4. Samples below are three-iteration local measurements,
not sustained fleet/network capacity claims. Filesystem cache, competing tasks
and storage conditions affect results. Raw outputs are retained.

| Benchmark | Result | Allocated bytes per operation |
| --- | ---: | ---: |
| CAS stream / 1 MiB | 188.47 MB/s | 57,066 |
| CAS stream / 32 MiB | 343.05 MB/s | 57,093 |
| CAS stream / 128 MiB | 128.66 MB/s | 57,162 |
| SHA-256 stream / 128 MiB | 1,297.30 MB/s | 32,896 |
| Bundle write / 1 MiB | 1,406.26 MB/s | 36,704 |
| Verified cache hit / 1 MiB | 1,344.27 MB/s | 34,488 |
| Manifest parse/validation | 23.167 microseconds | 2,696 |
| Authenticated metadata page, 50 of 1,000 SQL fixture versions | 3.036 milliseconds | 82,136 |

Source: `evidence/benchmarks.txt`. CAS samples include initial publication and
subsequent dedup verification. Bundle output is a hash-checked local discard sink,
not a network benchmark. Metadata uses a generated SQL fixture for query load.

A separately compiled 128 MiB streaming CAS benchmark exited successfully with
**13,008 KiB maximum RSS**, measured by `/usr/bin/time -v`; it did not allocate a
128 MiB artifact buffer (`evidence/memory.txt`). The full source E2E recorded
21,692 KiB server peak RSS; the extracted amd64 archive recorded 18,632 KiB. The
source E2E resumed upload took 0.1206 seconds and ranged download 0.03188 seconds
for the roughly 10 MiB local fixture. These are warm loopback development samples,
not promises of production throughput or artifact-size-independent total RSS.

## Installation and operation

- **Source development:** `make dev` starts a private persistent local PostgreSQL
  cluster and loopback registry, building the UI if needed. See INSTALLATION.md
  for prerequisites and private bootstrap-token handling.
- **Compose:** set independent secrets in `.env`, then
  `docker compose up --build -d`. The dashboard is at port 8080. Only configuration
  validation ran locally; the real container startup gate passed in GitHub CI.
- **Standalone:** unpack an archive, configure `MVR_DATABASE_URL`, storage, web
  directory and listener; run `server --migrate`, `--init-storage`, `--bootstrap`,
  then the server. Its normal operation requires no KVM or cloud credentials.
- **Production preparation:** use TLS/reverse proxy, dedicated identities, encrypted
  storage/backups, restricted credentials, monitoring and consistent DB/object
  recovery drills. Review `docs/operations/OPERATIONS.md` before exposure.
- **Integrations:** use `pkg/client`, `pkg/manifest`, Python SDK, OpenAPI or CLI.
  Distribution does not grant VM scheduling/execution privileges.

The repository is published at https://github.com/MosetiReagan/microvm. The first
[GitHub CI run](https://github.com/MosetiReagan/microvm/actions/runs/46454736961)
passed Go race tests, Python tests, builds, migration checks, dependency scans,
and the image/Compose startup gate. Browser installation failed because
`ubuntu-latest` selected Ubuntu 26.04, unsupported by pinned Playwright 1.57.0;
the remaining verification steps were skipped. Commit `5f8583b` pins that job
to supported Ubuntu 24.04. The corrected
[CI run](https://github.com/MosetiReagan/microvm/actions/runs/46455993650) passed
both jobs, including browser E2E, S3 protocol tests and SDK installation. The
[archive workflow](https://github.com/MosetiReagan/microvm/actions/runs/46456087285)
also passed on that commit. All three downloaded files matched `SHA256SUMS`,
and the extracted amd64 executables passed the signed artifact lifecycle against
a fresh local PostgreSQL database, with three host-agent processes. The arm64
archive remains cross-compiled only. Job/step results, source commits and archive
checksums are recorded in `evidence/github-qualification.json`; the downloaded
amd64 execution result is in `evidence/github-archive-smoke.txt`. The archives are
available as GitHub Actions artifacts; no tagged public release was pushed.

## Remaining qualification and exact next verification

1. **Cross-host Firecracker/KVM:** same-host snapshot creation and restoration
   passed with a prepared echo fixture, as recorded in
   `evidence/hardware-qualification.json`. Cross-host restore still requires a
   second independently characterized compatible host and separately recorded
   CPU/VMM/format metadata. See `tests/hardware/README.md` for the opt-in test.
2. **Container lifecycle:** image build and fresh Compose `/ready` startup have
   passed in GitHub CI. Repeat the documented signed artifact workflow inside
   that deployment to extend the standalone lifecycle qualification to containers.
3. **Real object-store provider:** supply a private S3-compatible config through
   `MVR_TEST_S3_CONFIG`; run `scripts/test-s3.sh` against an isolated test bucket,
   followed by a configured replica workflow. Local Moto success is not provider
   performance, durability or permission qualification.
4. **Release signing:** provide an actual offline/CI signing identity before
   publishing signed archives. Current local archives have checksums only.

Optional integrations intentionally not bundled include external KMS providers,
malware engines, automatic primary failover, alternate VMM restore engines,
federation/MFA, bundle encryption and a guest OS builder. They are explicitly
listed as unimplemented/extension boundaries rather than reported as verified.
