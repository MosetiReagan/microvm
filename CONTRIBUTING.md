# Contributing

## Local checks

Before committing Rust changes, run:

```sh
cargo fmt --check
cargo test
cargo clippy --all-targets -- -D warnings
```

The default test suite must work without `/dev/kvm`. Put tests that require a
Linux KVM host behind an explicit opt-in so configuration and CLI changes stay
easy to verify on ordinary development machines.

## Commits

Keep each commit focused on one reviewable change and make sure it builds on its
own. Use a short Conventional Commit-style subject, for example:

```text
feat: add KVM capability detection
test: cover invalid guest memory settings
docs: describe the guest boot flow
```

Prefer small, sequential commits that explain the project as it grows. Avoid
combining unrelated refactors, features, and formatting changes in one commit.

## Design direction

Keep host-specific KVM access separate from guest configuration and CLI
handling. Validate user input before opening host resources, and report host
capability or I/O failures with enough context to diagnose them.
