# Real Firecracker qualification

`go test ./...` excludes this opt-in runtime integration. The registry never
invokes it. The test starts its own source VM, demands a fresh vsock echo,
creates a full snapshot, stops the source, restores into a new VMM, and demands
a different fresh echo. HTTP success alone cannot pass the test.

Prepare an isolated Linux KVM host with accessible `/dev/kvm`, a pinned
Firecracker binary on PATH, an absolute-path kernel and trusted rootfs fixture.
The rootfs init process must run a newline echo service on the chosen vsock port.
Pass a Firecracker JSON configuration with `boot-source`, `drives` and
`machine-config`; use absolute host paths. Do not configure network interfaces.
The test copies every backing disk to its private temporary directory, overrides
the vsock UDS, and owns/kills both VMM processes. It never changes the source
fixture disk. Space is required for the copied disks and full memory snapshot.

```sh
export MVR_HARDWARE_CONFIG=/private/fixture/firecracker-config.json
export MVR_GUEST_ECHO_PORT=5252
go test -tags hardware -count=1 -v ./tests/hardware
```

Example fixture configuration (replace only with trusted, prepared fixtures):

```json
{"boot-source":{"kernel_image_path":"/private/fixture/vmlinux","boot_args":"console=ttyS0 reboot=k panic=1 pci=off"},"drives":[{"drive_id":"rootfs","path_on_host":"/private/fixture/rootfs.ext4","is_root_device":true,"is_read_only":false}],"machine-config":{"vcpu_count":1,"mem_size_mib":128}}
```

No KVM/binary/explicit configuration yields a failing `BLOCKED_INFRASTRUCTURE`
result. Successful evidence is scoped to same-host creation/restoration and
fresh guest execution. Cross-host restoration requires a second independently
characterized compatible host and is not verified here. Diff memory must be
merged by version-matched Firecracker tooling before restore. This script itself
has only been compiled locally; no hardware pass is claimed.
