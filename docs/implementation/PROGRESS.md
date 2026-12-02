# Implementation progress

## Milestone 0: audit

Completed repository/toolchain/permission/storage audit. Files: ENVIRONMENT_AUDIT.md, PROGRESS.md. Checks: git status/log; go/python/node/npm/psql versions; cluster status; disk capacity; KVM access; Firecracker lookup; upstream HTTPS. Results recorded in the audit. No registry tests exist yet. Next: bounded official-source research, specifications, then core implementation.

## Milestone 1: recovered core implementation

Recovered the prior session's Go registry, CLI, filesystem CAS, PostgreSQL migrations, manifest/bundle validation, signing and compatibility engine. The original Rust scaffold is preserved in Git history. `go test ./...` passes. Next: exercise clean migrations and the HTTP lifecycle against an isolated PostgreSQL cluster, then complete operations and distribution.

## Milestone 2: PostgreSQL lifecycle, security and operations

Added migrations for organizations/namespaces, bcrypt users, scoped tokens, revocable publisher keys, upload sessions, durable jobs, retention and quarantine. Added real-database integration coverage for signed publication, immutable versions, namespace and role isolation, login, ranges, chunk resumption, host credentials, transfer leases and revocation. `scripts/test-db.sh go test -count=1 -v ./internal/api` passed against a freshly initialized isolated PostgreSQL 16 database (2026-11-30). Original signatures migration failure is resolved.

## Milestone 3: distribution and storage adapters

Implemented a Linux host agent, persistent verified LRU CAS cache, resumable ranged object retrieval with retries and bandwidth limits, durable prioritized transfer leases, local and S3-compatible replication with destination read-back verification, upload expiration, and optional separate worker. Firecracker socket operations are explicit library calls; the server never boots uploads. The SimulatedBackend labels results and never reports execution. Next: independent-process E2E, SDK, dashboard, packaging and release qualification.

## Milestone 4: CLI, SDK, dashboard and independent-process E2E

CLI now supports manifest generation, chunked resumable push, namespace-aware inspection, version/tag operations, remote verification, host jobs, cache control, diagnostic API commands and replication. Added installable dependency-free Python SDK with resumable uploads and verified ranged downloads. Added React/TypeScript dashboard with real API operations for artifacts, uploads, trust, hosts, jobs, cache, quotas, users, tokens, audit and retention; seeded demo mode uses real labelled records.

Passed `scripts/test-db.sh python3 tests/e2e/lifecycle.py`: fresh server process, real PostgreSQL, generated ~10 MiB artifact, compression, signing, interrupted upload/resume, CLI push/pull, SDK object ranges, extraction, two independent simulated host-agent processes, cache reuse across restarts, replication, audit, isolation and real dry-run/destructive safe GC. Passed Chromium browser test against that live service, including desktop/mobile layouts and token creation. Browser testing caught and fixed one-time token loss during UI refresh. S3 multipart (32 MiB+) and full replication passed against a local Moto protocol service; this is not production S3 qualification.

## Milestone 5: hardening in progress

Added immutable deletion tombstones, signed in-toto/DSSE provenance, strict host credential routing, request limits, recovery diagnostics, cache-prune delivery, job lease renewal/cancellation and archive trailer checks. Race tests pass against real PostgreSQL. Initial vulnerability scan identified old pgx/x-text/AWS dependencies; upgraded to patched versions and Go 1.27.4. Subsequent govulncheck reports no vulnerabilities. Updated the Vite development dependency after npm audit; final checks and release packaging follow.

## Milestone 6: completed local software qualification and delivery

All local software qualification gates pass: `make verify`, real-service E2E and
Chromium desktop/mobile, local S3 multipart + replication, extracted amd64 archive
lifecycle, SDK installation, OpenAPI validation, dependency scans and benchmarks.
Go race tests run against a new isolated PostgreSQL cluster. An observed Linux
agent was also exercised alongside two simulated agents. Recorded memory and
throughput samples are in evidence and the final report. Linux amd64/arm64
archives and checksums were built; arm64 was cross-compiled rather than executed.

Compose configuration validates; at this milestone Docker Engine/container
launch and real Firecracker/KVM restoration remained explicit infrastructure
gates. The hardware test compiled and correctly failed as
BLOCKED_INFRASTRUCTURE on the recorded workstation. No application-driven VM
execution or cross-host restoration was claimed at that point. Release signing
lacked a production identity.

README, contributor guidance, Apache-2.0 license, operations/security/API/CLI
instructions, known limits, capability JSON and FINAL_DELIVERY_REPORT.md now
match the delivered registry. CI is configured but not remotely run. No remote
exists, so commits/releases remain local. Next external work is qualification on
a real Docker/KVM/provider environment, not another scaffold implementation pass.

## Milestone 7: GitHub publication and remote qualification

Published all 16 implementation commits to `MosetiReagan/microvm`. The first
GitHub CI run passed image build, fresh Compose startup through `/ready`, local
software verification and dependency scans, but Playwright installation failed
when `ubuntu-latest` selected unsupported Ubuntu 26.04. Commit `5f8583b` pins
the browser verification job to supported Ubuntu 24.04.

Corrected CI run 46455993650 passed both jobs, including Chromium browser E2E,
S3 protocol tests, SDK installation and container startup. Archive workflow run
46456087285 built and uploaded Linux amd64/arm64 archives and the Python wheel.
Downloaded all three files, verified their checksums, and passed the full signed
artifact lifecycle using the extracted GitHub-built amd64 executables against
a fresh local PostgreSQL database. At that point, arm64 execution, Firecracker
restoration, cross-host restore, real object-store provider qualification and
production release signing retained their existing boundaries. No tagged release
was pushed.

Evidence: `evidence/github-qualification.json` and
`evidence/github-archive-smoke.txt`. The delivery report, README, capability JSON
and known limits now record the verified GitHub/Compose results.

## Milestone 8: same-host Firecracker fixture qualification

On 2026-11-30, the hardware-tagged Firecracker test passed on a KVM host using
Firecracker v1.18.0 and pinned kernel/rootfs fixtures. It created a full
snapshot, stopped the source VMM, restored in a new VMM, and completed a fresh
guest vsock echo before and after restore. The test used disposable backing disk
copies. Version hashes, fixture hashes and result are recorded in
`evidence/hardware-qualification.json`.

This qualifies same-host execution of the fixture test only. Artifact-driven VM
execution, production guest isolation, and cross-host restore remain unverified;
`vm_execution_verified` therefore remains false.
