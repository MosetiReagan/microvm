# Storage design

Resource bytes are immutable SHA-256 objects under `objects/sha256/aa/<full-lowercase-digest>`. Writers stream to a unique same-filesystem staging file while hashing and enforcing size limits, sync the file, then publish without replacement and sync the parent. If another writer won the same digest, verify the existing object's size/content before removing the staging copy. Staging is private, never downloadable, and recoverable after restart.

SQL artifact-resource rows reference immutable object digests. Deduplication is physical; logical usage sums all resource references, while physical usage sums objects. Refcounts are queryable derived data, never sufficient input for destructive deletion. Mark-and-sweep derives live digests from published rows under a GC advisory lock and requires a minimum object age. An interrupted sweep is safe to repeat. Objects from failed publication are orphans, never visible through artifact lookup.

Large transfers use `io.Reader`/`io.Writer`, bounded buffers, per-object size limits, digest verification, API read/write deadlines, and HTTP range GET. Resumable chunks have a durable session, exact offset/length/digest, and idempotent replay checks. Full chunk-state persistence is added only alongside transactional SQL records; a request parameter alone is not trusted. Filesystem and SQL cannot share an atomic commit, so recovery always favors a harmless orphan over dangling published metadata.

The S3 adapter must use digest keys, conditional immutable writes, server-side checksums where supported, bounded multipart uploads, and explicit endpoint/path-style configuration. S3 compatibility varies; conditional semantics and checksum behavior require integration tests against each target before production qualification.
