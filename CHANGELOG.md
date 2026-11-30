# Changelog

## 0.1.0-preview.1 — 2026-11-30

First working MicroVM Artifact Registry preview. Replaces the original unbuilt
Rust VMM bootstrap; that scaffold remains in repository history.

- Go API, PostgreSQL migrations, filesystem CAS, immutable versions/tombstones,
  namespaces/organizations, bcrypt users, scoped tokens and revocation.
- Streamed validated bundles, optional gzip, Ed25519/DSSE manifests, signed
  in-toto provenance, compatibility reports, quarantine, quotas and safe GC.
- Resumable uploads, HTTP object ranges, Linux/simulated host agents, persistent
  verified LRU caches, lease-based transfers, local/S3-compatible replication.
- CLI, Python SDK, React dashboard, OpenAPI, metrics/audit/diagnostics/recovery,
  deployment examples, CI, E2E/browser/security/race and benchmark tooling.
- Patched Go dependencies and Vite after vulnerability checks.

This is a locally qualified software preview. Hardware restores, real object-store
providers and container deployments are separately classified in the delivery
report. No production signing key or public release remote was configured.
