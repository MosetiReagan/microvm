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
