# Environment audit

Recorded 2026-11-30, before implementation.

- Repository: `/home/ubuntu/microvm`, branch `main`, seven existing bootstrap commits, clean working tree.
- Existing code: a small Rust VMM configuration/CLI scaffold, not an artifact registry. No deployable registry or database schema. Replace this unbuilt scaffold with the requested Go registry; Git preserves it.
- Go 1.22.2, Python 3.12.3, Node 18.19.1, npm 9.2.0 are installed. Rust and Docker are absent.
- PostgreSQL 16.15 binaries and a stopped system cluster are present. Use an isolated unprivileged cluster for tests; do not alter the system cluster.
- Linux x86_64, ~32 GiB disk free. User `ubuntu`, passwordless sudo available; ordinary product operation will not require root.
- `/dev/kvm` exists but is not accessible to the current user. Firecracker is not installed. Real boot/restore is BLOCKED_INFRASTRUCTURE until explicitly qualified on a suitable host.
- HTTPS access to upstream documentation works. Go dependency cache is populated.
- No production S3 credentials, signing infrastructure, or multiple physical hosts assumed.

## Decisions

Use Go + PostgreSQL, streaming filesystem CAS, React/TypeScript, Python standard-library SDK. Run separate local agent processes for distribution tests. Implement an S3-compatible adapter and test against a local object-store emulator where possible. Document Docker as unverified locally unless a container engine becomes available. Keep all hardware tests separately classified.
