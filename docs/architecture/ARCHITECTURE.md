# Architecture

The registry is a modular Go service. HTTP handlers authenticate a scoped bearer token and call domain services; PostgreSQL owns identities, versions, object references, transfer state, and audit records. A filesystem CAS writes large bytes independently of the database. A failed SQL commit can leave an unreferenced immutable object but cannot expose a partial artifact version; recovery/GC reconciles such orphans.

```text
CLI / Python SDK / dashboard / host agent
                    | REST API v1 (TLS at deployment edge)
            auth + namespace authorization
          artifact / trust / compatibility services
             | PostgreSQL      | streaming CAS
             |                 + local filesystem / S3 adapter
             + audit/jobs      + quarantine/staging
```

Publication validates a bounded manifest, stages/hash-verifies each declared resource, publishes immutable objects, then commits artifact/version/resource/ref/audit metadata in one SQL transaction. Downloads resolve a published digest and stream its bytes with an ETag and range support. GC takes a database coordination lock, derives live references from published rows, and sweeps only sufficiently old objects absent from the authoritative mark set.

Firecracker, Cloud Hypervisor, QEMU, and simulation are distinct backend validators. A simulated host can answer metadata/capability questions and exercise transfer/cache behavior; its result always says `SIMULATED`. Neither registry nor agent starts a VM.

Deployment components and optional adapters are independently deployable within the monolith. UI and clients use only public versioned APIs. PostgreSQL is the source of truth; there is no in-memory-only product mode.

## Delivered implementation (2026-11-30)

Four Go executables share small domain modules: API server, optional background
worker, non-executing host agent and CLI. PostgreSQL holds scoped metadata, trust,
users, sessions, durable leases and audit. Filesystem CAS holds primary bytes;
local/S3-compatible targets receive verified replicas plus immutable receipts.
React is served on the API origin; SDK/CLI use the same REST boundary. Runtime
execution is never part of an automatic upload, scan, compatibility or prefetch.

A global advisory lock excludes destructive collection from publication and
replication reads. Namespace locks serialize quota accounting. Version uniqueness
and tombstones prevent replacement. Crash consistency crosses filesystem fsync /
atomic linking before SQL commit; orphan content is safe and recoverable by GC.
Workers claim persisted jobs with bounded retries; host credentials are bound to
host IDs and nonce leases. See operational docs for failure recovery and limits.
