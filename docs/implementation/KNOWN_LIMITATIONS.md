# Known limits and qualification boundaries

- Preview software, without an independent security audit or long-running fleet
  qualification. Local checks do not establish production availability or scale.
- Same-host Firecracker snapshot/restore with a prepared guest echo fixture was
  verified; see `evidence/hardware-qualification.json`. This does not qualify
  artifact-driven VM execution, guest isolation, production workloads or
  cross-host restoration. Cross-host restore remains unverified. The opt-in test
  requires trusted bootable guest fixtures and a real vsock echo; missing
  prerequisites fail as blocked.
- Compatibility checks compare declared/observed metadata. They cannot certify
  CPU microcode, all device state, security policy or actual restore success.
  Cloud Hypervisor/QEMU have metadata interfaces, not implemented restore engines.
- The authoritative primary is filesystem CAS. S3-compatible storage is a
  verified replication backend, not a transparent primary/read-failover backend.
  S3 protocol tests use Moto; a real provider/MinIO deployment needs its own test.
- GitHub CI builds the application image and boots a fresh Compose deployment
  through `/ready`. The full signed artifact lifecycle was tested in standalone
  processes; it has not been repeated inside the container deployment.
- Archive resource compression is `none`; optional whole-bundle gzip is supported.
  No built-in bundle encryption/key escrow, OCI registry wire protocol, or guest
  OS builder is supplied. Use encrypted storage/backups or an external transport
  envelope. These are not silently advertised as completed adapters.
- Diff memory is packaged with its base as an explicit resource and rejected for
  direct restore. Merge using matching backend tooling first. Dependency strings
  are declarations, not a cross-artifact dependency resolver or snapshot-merger.
- No default malware engine or KMS provider is bundled. Scanner/signer boundaries
  are available; structural/hash/trust checks do not certify execution safety.
- Retention is explicitly triggered; there is no built-in policy scheduler.
  Replica receipts and audit APIs support integrations; no outbound webhooks.
- One process serializes each host cache. A full artifact must fit its cache quota.
  Primary API processes sharing a DB must also share the primary filesystem.
  Whole-bundle downloads stream but cannot be range-resumed; individual objects can.
- Request limits use the direct peer IP; reverse proxies/NAT need appropriate
  independent limits. Per-process counters reset at restart. Audit rows are
  access-controlled DB records, not a tamper-proof external ledger.
- User creation/login and scoped roles are implemented; federation, MFA,
  interactive organization invitations and a password-reset email service are
  outside this self-hosted preview. Use restricted administrator access.
- Release checksums are generated; no production signing identity was provided,
  so release archives are not falsely described as signed or publicly published.
