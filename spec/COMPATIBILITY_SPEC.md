# Compatibility report specification

Reports contain `status`, `backend`, validator name/version, artifact identity, target host profile identity/source, UTC evaluation time, checked fields, warnings, and reasons. Allowed statuses: `COMPATIBLE`, `INCOMPATIBLE`, `COMPATIBLE_WITH_WARNINGS`, `UNKNOWN`, `INSUFFICIENT_METADATA`.

Known architecture mismatch is incompatible. Known backend mismatch is incompatible for runtime snapshots. Missing data is never a pass. Unknown backend/snapshot format is unknown or insufficient. CPU vendor/model/features are compared only when the backend validator has explicit rules; absence produces a warning or insufficient metadata. VMM and snapshot format versions are separate. Firecracker diff snapshots are incompatible with direct restore absent a recorded compatible merge. A compatibility result is an advisory decision from available metadata, not proof that a VM boots.

Host capability source is required: `observed` or `simulated`. Simulated reports carry `SIMULATED` at API/report level and are never presented as hardware verification.
