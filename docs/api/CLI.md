# CLI reference

`microvm-registry help` lists normal workflows. Commands return nonzero on errors;
API commands emit JSON suitable for pipelines. Transfer progress is on stderr.
Set `MVR_URL`/`MVR_TOKEN`, or `login URL` with a token on stdin. Credentials are
saved atomically under the user's config directory with mode 0600; `logout`
removes the saved token. Environment settings take precedence. Namespace defaults
to the credential scope; inspection/pull accept `[namespace/]name:version`.

| Command | Purpose |
| --- | --- |
| `artifact create DIR --name NAME [--namespace local --version 1.0.0 --type rootfs --backend generic]` | Stream hashes and create a new manifest; review inferred roles |
| `validate DIR_OR_BUNDLE`, `inspect BUNDLE` | Validate structure and resource integrity |
| `pack DIR -o FILE.mvar[.gz]` | Deterministic USTAR member order, optional gzip |
| `unpack BUNDLE -o NEW_DIRECTORY` | Private safe extraction; destination must not exist |
| `keygen -o PRIVATE.json` | Create an exclusive private key file and display public trust data |
| `sign BUNDLE --key PRIVATE.json -o SIGNED.mvar` | DSSE-sign the canonical manifest |
| `push BUNDLE [--resume UPLOAD_ID]` / `publish` | Chunked resumable upload and immutable publish |
| `pull [namespace/]NAME:VERSION -o FILE` | Download/verify resources, reconstruct signed bundle |
| `artifact list`, `artifact inspect REF`, `artifact versions NAME` | Browse metadata |
| `artifact tag REF TAG`, `artifact delete REF` | Manage tag/version (role checked) |
| `verify BUNDLE --trusted-key PUBLIC.json`, `verify REF` | Integrity and authenticity reported separately |
| `signature inspect BUNDLE`, `signature verify ...` | Inspect DSSE or verify local publisher trust |
| `host register --profile FILE [--simulated]`, `host list`, `host inspect ID` | Host credentials/capabilities |
| `compatibility check NAME:VERSION --host ID` | Structured metadata compatibility report |
| `transfer create REF --host ID`, `transfer list/inspect/cancel` | Distribution queue |
| `cache list`, `cache inspect HOST`, `cache prune HOST` | Host-local cache reports/control |
| `replication create REF --target ID`, `replication list/inspect/cancel` | Replica jobs |
| `status`, `doctor`, `recover`, `capabilities` | Accounting, diagnostics, maintenance and capability contract |
| `api METHOD /api/v1/PATH [JSON]` | Complete administrative API access without curl |

Examples:

```sh
microvm-registry api POST /api/v1/publishers '{"publisher":"team","public_key":"BASE64_PUBLIC_KEY"}'
microvm-registry api POST /api/v1/users '{"username":"reader","password":"A_UNIQUE_LONG_SECRET","role":"reader"}'
microvm-registry api POST /api/v1/gc '{"dry_run":true}'
microvm-registry api GET /api/v1/audit?limit=25
```

Avoid entering real passwords into persistent shell history; use the dashboard
or SDK instead. CLI pull validates bytes but reconstructs in a private temporary
directory; use SDK object downloads or the host agent for persisted download
resumption. Runtime snapshot API calls are exposed separately through the Go
backend adapter and explicit hardware tests; artifact commands never execute VMs.
