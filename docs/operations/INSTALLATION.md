# Installation

## PostgreSQL and standalone Linux

Install PostgreSQL 16+ and create a dedicated login/database using your normal
secure database provisioning process. Example for a local administrator session:

```sql
CREATE ROLE registry LOGIN PASSWORD 'REPLACE_WITH_A_RANDOM_SECRET';
CREATE DATABASE registry OWNER registry;
```

Supply the connection URL in `MVR_DATABASE_URL`; URL-encode password punctuation
or use a hex secret. PostgreSQL TLS should be enabled when the database is not a
local Unix socket or private local deployment. The application uses a bounded
16-connection pool. Never use the test script against production.

Build `make build web`, or unpack a release archive under `/opt/microvm`.
Create a service OS identity and a private writable directory owned by it at
`/var/lib/microvm-registry`. Set `MVR_STORAGE_DIR`, `MVR_WEB_DIR`,
`MVR_DATABASE_URL` and a loopback `MVR_LISTEN_ADDR` in a mode-0600 environment
file readable only by the service identity/administrator. Copy the supplied
systemd unit after adjusting paths. The daemon does not need root or `/dev/kvm`.

Apply `server --migrate`, initialize storage with `server --init-storage`, then
run `server --bootstrap` once and save its output to a private credential store.
Startup also applies unapplied migrations. `MVR_BOOTSTRAP_TOKEN` imports an
existing token at startup; it must be at least 32 characters and is never logged.
Rotate credentials by creating a replacement owner token with the bootstrap
command, verifying it, then revoking the old token through its numeric token ID.
A revoked bootstrap environment token is not silently reactivated.

## One-command development

`make dev` builds the binaries, initializes a private persistent PostgreSQL cluster
under `.dev/` when no database URL is supplied, builds the dashboard if needed,
and starts the registry on loopback. PostgreSQL development tools must be installed.
It writes a private `.dev-token` and stops its own cluster when the process exits.
An explicit database URL uses your separately managed database instead.

## Configuration

| Setting | Default / meaning |
| --- | --- |
| `MVR_DATABASE_URL` | Local PostgreSQL URL; configure explicitly for deployment |
| `MVR_STORAGE_DIR` | `./data`, private authoritative filesystem CAS |
| `MVR_LISTEN_ADDR` | `:8080`; restrict with reverse proxy/firewall |
| `MVR_WEB_DIR` | `web/dist`; release archive uses `web` |
| `MVR_MAX_BUNDLE_BYTES` | 64 GiB maximum total upload/resource bytes |
| `MVR_REQUIRE_SIGNATURES` | `false`; true requires configured publisher trust |
| `MVR_TRUSTED_PUBLISHER_KEYS` | Optional JSON file mapping key IDs to base64 public keys |
| `MVR_REPLICATION_TARGETS` | JSON object of operator-controlled target IDs to local paths or `s3config:/private/config.json` |
| `MVR_EMBEDDED_WORKER` | true; set false when running the separate `worker` binary |
| `MVR_URL`, `MVR_TOKEN` | CLI/SDK/agent registry endpoint and credential |
| `MVR_NAMESPACE` | Optional CLI namespace override; otherwise taken from credential |

`server --config file.json` loads string-valued environment-name keys. Existing
environment settings take precedence. Keep secret-containing configuration at
mode 0600 and outside artifact storage. `server --help` describes maintenance
commands. All API mutations require a scoped credential except password login.

## Compose

Set independent secrets in `.env`, then `docker compose up --build -d`. Data
volumes survive `down`; `down -v` destroys them. The application image runs
without capabilities as UID 10001, with a read-only root and private writable
volumes. The dashboard is built into the same image and served by the API.
Prometheus is optional under profile `monitoring`; create a restricted admin
metrics token in `deployments/docker/metrics.token` (mode 0600 and readable by
the container identity) before enabling it.

## Upgrade

1. Stop incoming publications and workers; back up database and object storage
   together as described in OPERATIONS.md.
2. Verify archive checksums, unpack into a new versioned directory, and review
   release/migration notes. Never change already-applied SQL files.
3. Run the new binary's `--migrate` command, then start with the existing private
   data directory. Confirm `/ready`, authenticated diagnostics, and a canary
   signed artifact publish/pull.
4. Schema rollback is by restoring the consistent backup with the matching old
   binary, not by deleting migration checksums or trying an unsupported downgrade.
