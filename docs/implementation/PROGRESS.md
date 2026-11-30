# Implementation progress

## Milestone 0: audit

Completed repository/toolchain/permission/storage audit. Files: ENVIRONMENT_AUDIT.md, PROGRESS.md. Checks: git status/log; go/python/node/npm/psql versions; cluster status; disk capacity; KVM access; Firecracker lookup; upstream HTTPS. Results recorded in the audit. No registry tests exist yet. Next: bounded official-source research, specifications, then core implementation.

## Milestone 1: recovered core implementation

Recovered the prior session's Go registry, CLI, filesystem CAS, PostgreSQL migrations, manifest/bundle validation, signing and compatibility engine. The original Rust scaffold is preserved in Git history. `go test ./...` passes. Next: exercise clean migrations and the HTTP lifecycle against an isolated PostgreSQL cluster, then complete operations and distribution.

## Milestone 2: PostgreSQL lifecycle, security and operations

Added migrations for organizations/namespaces, bcrypt users, scoped tokens, revocable publisher keys, upload sessions, durable jobs, retention and quarantine. Added real-database integration coverage for signed publication, immutable versions, namespace and role isolation, login, ranges, chunk resumption, host credentials, transfer leases and revocation. `scripts/test-db.sh go test -count=1 -v ./internal/api` passed against a freshly initialized isolated PostgreSQL 16 database (2026-11-30). Original signatures migration failure is resolved.

## Milestone 3: distribution and storage adapters

Implemented a Linux host agent, persistent verified LRU CAS cache, resumable ranged object retrieval with retries and bandwidth limits, durable prioritized transfer leases, local and S3-compatible replication with destination read-back verification, upload expiration, and optional separate worker. Firecracker socket operations are explicit library calls; the server never boots uploads. The SimulatedBackend labels results and never reports execution. Next: independent-process E2E, SDK, dashboard, packaging and release qualification.
