# microvm

`microvm` is a small Linux virtual machine monitor, built incrementally in Rust
on top of KVM. The first milestone is a clear, testable foundation; this
bootstrap does not launch guests yet.

## Initial scope

- Run on Linux hosts with KVM available.
- Start with one kernel image and a small, explicit VM configuration.
- Keep the VM configuration, command-line interface, and KVM execution path
  separated so each can be developed and tested independently.
- Prefer a minimal implementation whose behavior is easy to inspect.

The first usable milestone will validate configuration, open `/dev/kvm`, create
a VM and vCPU, load a Linux kernel, and run it. Device emulation, snapshots,
networking, and broad host portability are later work.

## Project map

- `src/config.rs` — validated guest configuration.
- `src/cli.rs` — command-line entry points.
- `src/main.rs` — process boundary and exit status.
- `src/` (future) — KVM setup, memory, vCPU, and device components.

## Build

Install a stable Rust toolchain, then run:

```sh
cargo test
cargo run -- --help
```

Running a guest will eventually require a Linux host with KVM enabled and a
bootable kernel image. Until then, the command-line program only provides
bootstrap information.

## Development milestones

1. Establish the crate, configuration model, CLI, and development workflow.
2. Add a Linux KVM capability check with useful errors.
3. Create guest memory, a VM, and a vCPU behind small interfaces.
4. Load a kernel and boot a minimal guest, with integration tests where KVM is
   available.
5. Add devices and operational features only after the basic boot path works.

Each milestone should land as small, independently reviewable commits. Keep
host-dependent KVM tests separate from the default test suite.
