# Security and threat model

Trust boundaries: untrusted clients/bundles, authenticated tenants, privileged
registry operator, PostgreSQL, private filesystem, replica providers, host agents,
offline publisher keys, and explicitly separate execution runtimes.

| Threat | Implemented control | Residual obligation |
| --- | --- | --- |
| Cross-tenant metadata/object access | Namespace-bound tokens and SQL predicates; object reachability authorization | Keep DB and CAS credentials private |
| Unauthorized mutation | API-layer roles; host credentials constrained to host ID and routes | Protect owner/bootstrap credentials |
| Version replacement | Unique version keys, canonical digest comparison, permanent deletion tombstones | New content needs a new version |
| Archive traversal/symlinks/devices | Declared safe relative paths, regular members only, duplicate/overlap rejection, private extraction, openat/no-follow source traversal | Local same-identity processes remain trusted |
| Huge/malformed input | Manifest/member counts, size bounds, chunk limits, streaming hashing, gzip limits/checksums, request/concurrency limits | Provision disk and proxy-level rate limits |
| Corruption | SHA-256 before publication, dedup verification, verified client/cache downloads and replica read-back | SHA-256 is not a malware scanner |
| Publisher substitution/revocation | Canonical manifest DSSE Ed25519 signatures; current trusted-key verification and revocation | A valid publisher can still sign dangerous files |
| Password/token theft | bcrypt, hashed high-entropy bearer tokens, scoped access, expiry/revocation, login limits, private CLI/session storage | HTTPS and secure operator endpoints |
| Unsafe GC/concurrency | DB advisory locks, authoritative live-resource mark, minimum age, dry-run, references/tombstones | Never manually delete active CAS bytes |
| Job crash/replay | Durable states, bounded retries, leases with random claim IDs | Monitor terminal failures and expired host tokens |
| Remote command execution via host agent | Agent accepts artifact jobs only and never executes content | VM execution requires separate explicit runtime authorization |
| Replica endpoint injection | Operator-configured targets; API accepts target IDs only | Configure private endpoints, TLS, least privilege and encryption |

A manifest signature covers every resource digest, size, role, metadata and inline
provenance through RFC 8785 canonical JSON and DSSE PAE. The registry stores no
publisher private keys. Local key files are exclusive mode-0600 files; the signer
interface supports separately managed signing providers. There is no bundled KMS
provider or automatic secret vault. Namespace publisher keys support rotation by
adding a new key and revoking the old key. Existing artifacts signed only by a
revoked key no longer meet current trust policy; publish a newly signed version
when needed. File-configured legacy trust roots must be rotated in that file.

Separately signed provenance uses DSSE `application/vnd.in-toto+json`, in-toto v1
statements, an explicit predicate type and a subject matching the immutable
canonical manifest digest. Signatures authenticate statements, not the truth of a
builder's claims. Provenance endpoints re-evaluate current key trust on retrieval.

Malware scanning is an injectable in-process `Scanner` boundary. The default
installation performs structural/integrity/trust validation only. It does not
ship a malware engine or claim sandbox safety. Add a reviewed scanner integration
before adopting malware-dependent policy.

Tenant administrators are not OS adversaries. The private storage root must not
be writable by other users or applications. Compromise of the registry OS identity,
DB administrator or host root is outside the artifact API's isolation guarantee.
Use dedicated identities, encrypted disks/backups, protected network routes and
separate execution hosts. No formal external security audit has been performed.
