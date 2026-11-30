# Technical research

Research was bounded to official specifications and upstream documentation captured on 2026-11-30. Source snapshots and SHA-256 checksums are in [`references/`](references/). Versions/URLs below are the basis for decisions; upstream compatibility guidance can change and should be rechecked when qualifying a backend release.

## Firecracker

Primary source: [Firecracker v1.11 snapshotting guide](https://github.com/firecracker-microvm/firecracker/blob/v1.11.0/docs/snapshotting/snapshot-support.md), [snapshot versioning](https://github.com/firecracker-microvm/firecracker/blob/v1.11.0/docs/snapshotting/versioning.md), [kernel/rootfs guide](https://github.com/firecracker-microvm/firecracker/blob/v1.11.0/docs/rootfs-and-kernel-setup.md), [jailer guide](https://github.com/firecracker-microvm/firecracker/blob/v1.11.0/docs/jailer.md), and [design/threat containment](https://github.com/firecracker-microvm/firecracker/blob/v1.11.0/docs/design.md).

Firecracker snapshotting saves guest memory and emulated/KVM/VMM state separately; attached block devices are user-managed, separate files. A complete registry bundle must explicitly enumerate those files, not mistake the state file for the whole VM. Firecracker documents snapshot versions as independent of binary versions and checked by the loader. Full snapshots are resumable; diff memory snapshots are not standalone and must be merged in order into a base using Firecracker tooling. The compatibility guide says restoration requires identical software and hardware configuration and documents only limited, not guaranteed, host-kernel cases. The registry therefore reports evidence-based metadata matches, not a guarantee that execution will succeed.

Firecracker calls snapshotting developer preview in this pinned documentation. Snapshot files are trusted by the VMM and its state-file CRC64 is not a cryptographic integrity boundary; registry SHA-256 and signatures protect transfer/publication but do not make input safe to execute. Kernel images and root filesystems are separate boot inputs. The jailer guide calls for a statically linked Firecracker binary of the same version. We package and inspect artifacts; we do not launch untrusted content.

## Formats, storage, and transfer

- [OCI Distribution Specification 1.1.1](https://github.com/opencontainers/distribution-spec/blob/v1.1.1/spec.md) informed immutable digest-addressed objects and manifest descriptors. The registry's format is deliberately not advertised as OCI-compatible.
- [RFC 8785 JSON Canonicalization Scheme](https://www.rfc-editor.org/rfc/rfc8785) provides canonical manifest bytes for signatures. Go's ordinary struct JSON output is not claimed to be JCS; signed manifests use a canonicalization implementation and golden test vectors.
- Linux [`FICLONE`](https://man7.org/linux/man-pages/man2/ioctl_ficlone.2.html), [`rename`](https://man7.org/linux/man-pages/man2/rename.2.html), and [`fsync`](https://man7.org/linux/man-pages/man2/fsync.2.html) document reflink and durability primitives. The baseline store uses same-filesystem staging, fsync, and atomic no-replace publication; reflinks are an optional cache optimization, never a correctness assumption.
- [RFC 9110](https://www.rfc-editor.org/rfc/rfc9110) defines HTTP range semantics. Transfers use digest-addressed, authenticated object resources, range reads, and independently verified bytes. Resumable uploads use durable offset/chunk state rather than trusting a client offset.
- Amazon's [PutObject API](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutObject.html) is the object-store reference. The S3-compatible adapter is optional; local storage is sufficient for operation without cloud credentials.
- [DSSE protocol](https://github.com/secure-systems-lab/dsse/blob/master/protocol.md) and [in-toto Statement v1](https://github.com/in-toto/attestation/blob/main/spec/v1/statement.md) inform detached signatures and provenance. Signatures establish key possession and byte integrity, not artifact safety or publisher truth.

## Decisions and open validation

Use Go 1.22, PostgreSQL, streaming CAS, a modular monolith, REST/OpenAPI, a standalone CLI and Python client. Keep database publication atomic; immutable CAS objects written before the metadata transaction can become harmless orphans and are reclaimed only by verified mark-and-sweep. Avoid pretending storage and SQL share a distributed transaction.

No Firecracker binary or accessible KVM device is available in the audited environment. No snapshot creation/restore claim is tested. Exact Firecracker state-header parsing is versioned and must be validated against a pinned binary/source fixture before being treated as a parser; until then, compatibility depends on publisher-supplied structured metadata and is labeled accordingly. Docker/Compose deployment cannot be executed locally because Docker is absent.
