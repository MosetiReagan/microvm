// Package manifest exposes the versioned manifest API to external Go integrations.
package manifest

import domain "github.com/microvm-registry/microvm-registry/internal/manifest"

type Manifest = domain.Manifest
type Artifact = domain.Artifact
type Resource = domain.Resource
type Platform = domain.Platform
type Runtime = domain.Runtime
type CPU = domain.CPU
type Snapshot = domain.Snapshot

var Parse = domain.Parse
var DigestBytes = domain.DigestBytes
