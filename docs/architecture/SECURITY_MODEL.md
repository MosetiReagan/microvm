# Security model

Assume every uploaded archive, manifest, resource, publisher claim, and host report is untrusted. The registry never executes, mounts, boots, or decompresses uploaded resources. Archive parsing permits only regular, declared, bounded files and safe relative paths. Streaming limits bound bytes, file count, and metadata. Staging is not served. Published object paths are derived from validated digests, never user paths.

Bearer API tokens are random high-entropy secrets shown once and stored as SHA-256 hashes; scopes and namespace authorization are enforced in handlers. HTTPS is required at the public edge. Database credentials and local signing keys are operator secrets. Ed25519 detached signatures cover canonical manifest bytes. Trusted keys are explicitly configured and revocation is separate from signature validity. Development keys must not be treated as production trust roots.

Artifact digest integrity, publisher authenticity, provenance correctness, malware status, and runtime safety are distinct claims. Valid signatures do not indicate safe execution. Firecracker also treats snapshot files as trusted input; CRC in its state format is not cryptographic authentication. Only isolate/scan/execute through separately authorized infrastructure.

Audit publication, deletion, trust changes, host credential changes, GC, and administrative recovery. Prevent namespace-crossing lookup and mutation. Apply request-size, archive-entry, object-size, concurrency, and rate limits. Keep S3 credentials scoped to the object prefix. Threats include compromised operators/keys, database tampering, denial of service, malicious images when later executed, and object-store consistency differences.
