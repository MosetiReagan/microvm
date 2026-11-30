# Contributing

Use Go 1.27.4, PostgreSQL 16+, Python 3.10+, Node 22+ and npm. Product operation
requires no KVM; hardware qualification is an explicit separate gate.

Run `make verify`, `make web`, and `make e2e`. For UI changes install Playwright's
Chromium and run `MVR_BROWSER_TESTS=1 make e2e`. Database tests use a dedicated
disposable PostgreSQL database, not a production URL. S3 integration tests use a
local protocol service; never claim they qualify a production storage deployment.

Keep commits focused and independently buildable. Prefer Conventional Commit
subjects. Never store credentials, generated guest disks, private keys, local
`.env` files or runtime data in Git. Avoid unbounded reads of VM-sized resources.

Add migration files under both `migrations/` and `internal/database/`. Never edit
an applied migration. Run `python3 scripts/check-migrations.py` and regenerate
the API contract with `python3 scripts/generate-openapi.py` after route changes.

For every new capability provide code, relevant real-software tests, operational
instructions and honest capability status. Simulated results must remain labelled
in the API, CLI, dashboard, metrics and reports. Snapshot transfer is distinct
from VM execution. See `tests/hardware/README.md` for the hardware gate.

Report vulnerabilities privately following SECURITY.md.
