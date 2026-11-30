# Security policy

This is preview infrastructure software. Use a dedicated OS identity and private
storage, restrict administrative access, require HTTPS outside loopback, and
maintain independent database/object backups. Do not automatically execute
uploaded artifacts. The registry does not certify guest safety or VM isolation.

Do not put vulnerabilities, private keys, tokens or exploitable deployment details
in public issues. Until a project security contact is configured, use the hosting
platform's private vulnerability-reporting channel to the repository owner. If it
is unavailable, ask the maintainer for a private reporting path before disclosing
exploit details. No unattended security-response SLA is promised for this preview.

Supported security fixes target the current preview branch. Report the exact
commit, affected API and minimal reproduction with secrets removed. See
`docs/security/SECURITY_MODEL.md` for trust boundaries and residual risks.
