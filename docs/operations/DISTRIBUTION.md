# Host agents and replication

## Register and distribute

Register a host through `POST /api/v1/hosts` as an administrator. A unique
90-day host credential is returned once. Store it privately on that host. It can
read artifacts/publisher trust in its namespace and act on its own leases and
heartbeat only. It cannot create users, publish artifacts, register other hosts,
read audit logs, or manage trust. Host revocation also revokes all its credentials.
Re-register as an administrator to rotate the host credential and revoke the old
token explicitly. Never deploy an owner credential on a host.

Observed Linux agent:

```sh
MVR_URL=https://registry.example.com MVR_TOKEN=HOST_CREDENTIAL \
  host-agent --id host-01 --cache /var/lib/mvr-agent/cache --quota 21474836480
```

The agent observes Linux architecture, CPU fields, host kernel and any
`firecracker --version` available. Observation is host-reported metadata, not
hardware qualification. Snapshot format versions are deliberately not inferred
from VMM version; supply a reviewed profile when exact support is known.

A simulated host supplies a profile JSON with `source: simulated`, architecture
and explicit backend capabilities, then runs `--profile file.json`. The transfer
uses real files/network and cache operations; VM lifecycle and host metadata
remain simulated. The registry never sends shell commands or boots uploaded VMs.

```sh
microvm-registry transfer create guest:1.0.0 --host host-01
microvm-registry transfer list
microvm-registry cache inspect host-01
microvm-registry cache prune host-01
```

By default agents require signatures verified independently against the current
namespace publisher keys. `--require-signatures=false` is an explicit opt-out
for local unsigned fixtures. Namespace keys are visible through the authenticated
publisher endpoint. Prefer namespace-managed keys to legacy file-only roots for
agents. Use `--bytes-per-second` to cap a host's streaming download rate.

Caches are private CAS directories with exclusive process locks, per-access
integrity checks, persistent counters and mtime LRU. A full artifact must fit its
configured cache quota. Partial transfers persist as a single resumable `.part`
file and are checked before atomic CAS promotion. Partial files for other objects
are removed when a new object becomes active. Cache prune applies on the next
agent poll and never deletes active transfers. HTTP ranges resume verified file
transfers. Workers renew 30-minute leases every ten seconds; cancellation or
revocation interrupts transfers when the next lease update fails.

## Replication

The filesystem primary is authoritative. Replicas are immutable distribution /
backup copies, not independent registries with synchronized metadata databases.
Targets are configured only by the operator; API callers cannot supply arbitrary
filesystem paths or URLs.

```sh
export MVR_REPLICATION_TARGETS='{"secondary":"/srv/mvr-replica","object-store":"s3config:/etc/mvr/s3.json"}'
microvm-registry replication create guest:1.0.0 --target secondary
microvm-registry replication list
```

S3 config example (keep secret values outside Git and the artifact store):

```json
{"endpoint":"https://object-store.example.com","region":"eu-north-1","bucket":"private-artifacts","prefix":"registry-replica","access_key":"...","secret_key":"..."}
```

An empty endpoint uses the AWS SDK endpoint and credential provider chain. Use
short-lived workload credentials where possible. The bucket must already exist;
this application does not provision cloud resources. Restrict credentials to the
chosen bucket/prefix, enable encryption at rest and TLS, and consider versioning
for accidental deletion. Only local test services should use `allow_http:true`.

Replication verifies the source, uploads using bounded multipart buffers, then
GETs and hashes the destination. ETags are not used as content digests. A version
receipt is committed after all objects pass. SDK optional checksum negotiation is
not required; mandatory full SHA-256 read-back is the integrity gate. Jobs have
bounded retries (five), persisted status/errors, stale-lease recovery, and audit
events. Cancellation may leave harmless complete objects at the destination.
Transfer costs include data transfer, GET read-back, PUT/multipart requests and
replica storage if using a billed service; no paid service is required.

Run an additional `worker` process with the same DB/storage/target configuration
when needed. All processes sharing one primary must see the same filesystem;
PostgreSQL coordination alone does not replicate primary data. Remote replicas
are not currently used for automatic read failover.
