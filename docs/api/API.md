# REST API v1

The checked-in `openapi.json` describes implemented routes and request fields.
It is also served at authenticated `GET /api/v1/openapi.json`. Generate it from
the route inventory with `python3 scripts/generate-openapi.py`. The public Go
client is `pkg/client`; the Python package is `sdk/python`.

All protected operations use `Authorization: Bearer TOKEN`. The credential binds
one namespace; a namespace path cannot expand its access. `/health`, `/ready`,
password login and static dashboard assets are public. `/metrics` is protected.
Errors have `error.message` and (registry handler errors) `error.request_id`; every
response supplies `X-Request-ID`. 401 is invalid/expired/revoked authentication;
403 is an insufficient role; 404 hides inaccessible tenant resources; 409 is an
immutable/offset/lease conflict; 422 is failed trust/compatibility validation;
429 is a rate/concurrency bound. Lists use `items`, with `limit`/`offset` on
artifact, audit and job lists (default 50, maximum 200).

## Artifact lifecycle

1. POST `/artifacts/publish` streams a USTAR or gzip-wrapped bundle. The manifest
   must be first, each declared resource must match size/digest, and an optional
   DSSE signature is checked against current namespace trust. Existing identical
   versions return 200; new publication is 201; changed/tombstoned versions are 409.
2. GET `/artifacts` lists published versions. GET
   `/artifacts/{namespace}/{name}/{version}` returns manifest, resources, signatures,
   current signature status and creation metadata. `/versions` on the artifact
   name lists immutable versions and mutable discovery tags.
3. PUT/DELETE `/artifacts/{namespace}/{name}/{version}/tags/{tag}` manages discovery
   labels; POST `/artifacts/{namespace}/{name}/archive` archives an artifact while
   retaining references. DELETE the version requires an administrator and leaves
   a permanent version identity tombstone.
4. GET `/objects/{sha256:digest}` supports standard single/multiple HTTP ranges,
   ETag and If-Range through the native HTTP content server. Authorization checks
   a live artifact reference in the token namespace, not knowledge of a digest.
5. GET `.../{version}/bundle` generates a streamed bundle. It does not support
   whole-bundle resumption; use object ranges for resumable large transfers.
6. POST `.../{version}/verify` rehashes live objects and reports integrity,
   current authenticity, provenance and `execution_verified:false` separately.

## Resumable upload protocol

POST `/uploads {"size_bytes":N}` returns an upload ID, expiration and 16 MiB maximum
chunk size. GET `/uploads/{id}` reports the acknowledged offset. PATCH that path
with binary bytes, `Upload-Offset` and a lowercase hex `X-Chunk-SHA256`. Each
accepted chunk is fsynced before offset advancement. Retrying an acknowledged
chunk at its old offset returns 409 with `Upload-Offset`; query and resume.
Do not infer offset from local socket writes. POST `/uploads/{id}/publish` is
allowed only after the full declared length. DELETE cancels a session. Sessions
are subject/namespace bound, expire after 24h and are capped at 32 active sessions
per namespace. Checkpoint upload IDs across process restarts in your application.

## Trust and provenance

POST `/publishers` accepts a publisher name and base64 Ed25519 public key. The key
ID is SHA-256 of the raw public key. DELETE `/publishers/{key_id}` irreversibly
revokes the namespace key. GET lists public trust and revocation. Private keys
must never be submitted. POST `.../{version}/provenance` accepts a signed DSSE
in-toto statement; its subject must match the canonical manifest digest. GET
returns envelopes with current trust status. Inline manifest provenance is
immutable and covered by the manifest signature.

## Hosts and jobs

POST `/hosts` registers a host as an administrator and returns a unique host
credential once. `simulated:true` results in source `simulated` regardless of
submitted profile text. DELETE `/hosts/{id}` revokes all host credentials and
cancels its jobs. Only that host's credential can POST its `/heartbeat` or `/claim`.
Transfer create accepts `artifact`, `host_id`, `priority`; compatibility policy
requires COMPATIBLE or COMPATIBLE_WITH_WARNINGS. Claim returns an opaque lease ID.
PATCH `/transfers/{id}` requires that host/lease, unexpired running status and a
valid next status. GET jobs is paginated; DELETE cancels. Cache inspection is
host-reported; DELETE `/cache/{id}` requests idle pruning at the next poll.

POST `/replication` accepts `artifact` and a configured `target` ID. GET
`/replication-targets` lists safe target IDs/types without secret paths. Jobs
persist results, attempts and bytes; cancellation is explicit. See distribution
operations for target configuration, retries and primary/replica semantics.

## Administration

Users, organizations, namespaces, tokens, settings, retention, audit, diagnostics,
quarantine and recovery are exposed under corresponding paths in OpenAPI.
`POST /login` accepts username/password/namespace. Owners can create administrator
accounts; administrators can create publishers/readers. Tokens are shown once,
stored hashed, and revoked by numeric ID. Namespace quotas count logical declared
resource bytes; dedup physical bytes and global orphan bytes are separate concepts.
Owner bootstrap privileges are required for global physical GC/recovery.

API compatibility: v1 manifests are immutable. Reject unknown top-level schema
fields and unsupported schema versions rather than silently discarding signed
content. Future schema migrations must retain the original signed manifest and
publish a new version, not modify a published one in place.
