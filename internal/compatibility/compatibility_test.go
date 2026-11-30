package compatibility

import (
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"testing"
)

func artifact() manifest.Manifest {
	return manifest.Manifest{SchemaVersion: "1.0", Artifact: manifest.Artifact{Namespace: "ns", Name: "vm", Version: "1"}, Platform: manifest.Platform{Architecture: "x86_64", OS: "linux"}, Runtime: manifest.Runtime{Backend: "firecracker", VMMVersion: "1.11.0", SnapshotVersion: "1.0.0", CPU: &manifest.CPU{Vendor: "GenuineIntel", Model: "model-a", Features: []string{"sse4_2"}}}, Resources: []manifest.Resource{{Name: "state", Role: "snapshot-state", Path: "state", Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}
}
func host() HostProfile {
	return HostProfile{ID: "h", Architecture: "x86_64", CPUVendor: "GenuineIntel", CPUModel: "model-a", CPUFeatures: []string{"sse4_2"}, Backends: []Backend{{Name: "firecracker", VMMVersions: []string{"1.11.0"}, SnapshotVersions: []string{"1.0.0"}}}, Source: "simulated"}
}
func TestCompatibilityOutcomes(t *testing.T) {
	t.Run("match remains simulated", func(t *testing.T) {
		r := Evaluate(artifact(), host())
		if r.Status != "COMPATIBLE" || !r.Simulated {
			t.Fatalf("unexpected report: %+v", r)
		}
	})
	t.Run("architecture mismatch", func(t *testing.T) {
		h := host()
		h.Architecture = "aarch64"
		if r := Evaluate(artifact(), h); r.Status != "INCOMPATIBLE" {
			t.Fatalf("status %s", r.Status)
		}
	})
	t.Run("vendor mismatch", func(t *testing.T) {
		h := host()
		h.CPUVendor = "AuthenticAMD"
		if r := Evaluate(artifact(), h); r.Status != "INCOMPATIBLE" {
			t.Fatalf("status %s", r.Status)
		}
	})
	t.Run("missing feature", func(t *testing.T) {
		h := host()
		h.CPUFeatures = nil
		if r := Evaluate(artifact(), h); r.Status != "INSUFFICIENT_METADATA" {
			t.Fatalf("status %s", r.Status)
		}
	})
	t.Run("unsupported snapshot version", func(t *testing.T) {
		h := host()
		h.Backends[0].SnapshotVersions = []string{"2.0.0"}
		if r := Evaluate(artifact(), h); r.Status != "INCOMPATIBLE" {
			t.Fatalf("status %s", r.Status)
		}
	})
	t.Run("vmm drift warns", func(t *testing.T) {
		h := host()
		h.Backends[0].VMMVersions = []string{"1.12.0"}
		if r := Evaluate(artifact(), h); r.Status != "COMPATIBLE_WITH_WARNINGS" {
			t.Fatalf("status %s", r.Status)
		}
	})
}
