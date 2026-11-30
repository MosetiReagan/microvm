# Operations, backup and recovery

## Trust boundaries and access

Expose the HTTP service through a TLS reverse proxy such as the supplied Caddy
example. Keep the primary CAS, staging, uploads and quarantine private to the
service OS identity. Use encrypted disks / filesystem volumes, encrypted backups,
and PostgreSQL transport encryption outside local sockets. Raw bearer credentials
must never appear in URLs, proxy access logs, Git or artifacts.

A token binds one namespace and one role. Owners administer that namespace and
can create organizations they own. Administrators manage normal users/tokens;
publishers publish versions and distribution requests; readers inspect/download;
host credentials are restricted to artifact reads and their own heartbeat/jobs.
Use a separate namespace credential to switch namespace. User passwords use
bcrypt; password login tokens expire in 12 hours. Authentication/tenant checks
run on the server. Origin checks reject cross-origin browser mutations. Requests
are limited per direct client address; deploy additional proxy limits and trusted
network controls for shared-NAT/public traffic. Forwarded IP headers are not
blindly trusted. Headers time out at ten seconds; transfer connection reads/writes
are bounded to one hour. Direct publication concurrency is bounded at eight.

## Backups and disaster recovery

A database-only backup cannot restore missing object bytes. For a simple
consistent backup: pause API writers and replication workers, complete or cancel
active uploads, then capture the database and complete private storage directory
at the same maintenance boundary. Example commands with operator-supplied paths:

```sh
pg_dump --format=custom --file=registry.dump "$MVR_DATABASE_URL"
tar --numeric-owner -cpf registry-storage.tar -C /srv/microvm data
sha256sum registry.dump registry-storage.tar > backup.sha256
```

Encrypt the backups and store independent copies with tested retention. Protect
PostgreSQL credentials and publisher **public** trust records. Publisher private
keys belong in a separate offline/KMS key-management process; include their
recovery policy without copying them into the artifact backup. Back up object-store
replicas separately if they are part of the recovery design. A replica receipt
is not a substitute for the metadata database.

Restore into an isolated deployment with the matching application/schema version:
create a clean database, `pg_restore` the dump, restore the full storage directory
with private ownership, and start without exposing traffic. Verify checksums,
`/ready`, `microvm-registry doctor`, and hashes/signatures of representative
versions through `/verify`. Run a fresh canary publish/pull. Only then expose the
service. There is no automatic cross-primary failover or data synchronization.

## Garbage collection and retention

Version deletions create permanent identity tombstones. Reusing a deleted version
is rejected; choose a new version. Deletion removes metadata references and tags,
not shared objects. Archived artifacts retain their references.

Set retention with `PUT /api/v1/retention`. Preview using
`POST /api/v1/retention/run {"dry_run":true}`; explicitly apply with false.
Policies preserve the newest configured count, a minimum age, and tagged versions.
Retention is operator-triggered in this release; schedule the authenticated call
externally if desired. Preview before automating destructive actions.

Physical GC is restricted to the bootstrap owner because CAS deduplicates across
namespaces. It takes a global PostgreSQL advisory lock against all publications
and replication reads, marks live references from authoritative resource rows,
then sweeps only old unreferenced objects. It never uses a stale reference count.
Default dry-run is true and minimum age defaults to one hour (accepted explicit
ages must be at least a minute). Audit records report counts/bytes. If interrupted,
rerunning is safe: absent orphan bytes are harmless and live references were
protected by the lock. Do not delete files directly under `objects`.

## Crashes and diagnostics

- Objects are fsynced before atomic hard-link publication. A failed metadata
  transaction leaves unreferenced CAS objects for age-gated GC, never a visible
  partially published version. Existing objects are rehashed on deduplication.
- Upload chunks are staged and hashed, appended/fsynced, then acknowledged in SQL.
  After a crash, a retry truncates any unacknowledged tail back to the SQL offset.
  A truncated acknowledged file is rejected and must be restarted. Uploads expire
  after 24 hours; the worker cancels and removes expired session files.
- Durable transfer/replication leases reclaim interrupted jobs with at most five
  attempts. Host caches survive process restarts, verify content on reuse and
  preserve one active object's download prefix for resumption.
- `microvm-registry doctor` checks DB availability, writable storage, and stale
  work. `microvm-registry recover` expires uploads and removes abandoned staging
  files older than 24 hours while holding the publication lock. It does not guess
  missing metadata or erase live objects. Use verified GC for CAS orphans.
- Quarantine records persist rejected bundle/scan reasons in private storage and
  SQL. Unreferenced rejected bytes remain unreadable through the API and are
  reclaimable by GC. Quarantine is not a malware verdict.

Monitor disk and inode capacity on both primary and replica volumes, database
availability, failed jobs, verification failures and stale heartbeats. A disk-full
chunk/object failure must be fixed before retrying; it never becomes a published
success. Database loss fails protected operations closed.

## Observability and scaling

`/health` is process liveness; `/ready` checks PostgreSQL. `/metrics` requires an
administrator/owner credential. Metrics include requests/errors/latency sums,
active requests/transfers, object/download bytes, storage accounting, cache
hits/misses, verification failures, quarantines, GC, replication lag and heartbeat
health. Logs are structured JSON with generated request IDs; request bodies,
passwords and bearer tokens are not logged. Audit events are scoped and paginated.
Transfer/cache metrics labelled simulated by API records must not be interpreted
as VM execution evidence. Per-process counters reset at restart; persistent job
and storage gauges come from PostgreSQL. Scrape and aggregate per-instance counters.

Baseline deployment: one API process, local SSD-backed filesystem and PostgreSQL;
start with at least 2 CPU / 2 GiB memory plus disk sized for published logical
content, staging and backups. This is an operator starting point, not a measured
capacity guarantee. Memory is bounded by transfer buffers/concurrency, not whole
VM artifact size. Increase connection/transfer capacity only after workload tests.
Multiple API/worker processes require the same primary filesystem and DB. There
is no multi-primary architecture in this preview. Use host-local caches and
replicas to distribute read load. Benchmark results are in the delivery report.
