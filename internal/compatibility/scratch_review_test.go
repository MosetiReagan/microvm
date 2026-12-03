package compatibility

import (
	"testing"

	"github.com/microvm-registry/microvm-registry/internal/manifest"
)

func snap() manifest.Manifest {
	m := artifact()
	m.Artifact.Type = "snapshot"
	return m
}

// Profile shaped exactly like backend.ObserveLinux output: firecracker backend
// with VMMVersions only, never SnapshotVersions.
func TestScratchObservedHostCannotReceiveSnapshots(t *testing.T) {
	h := host()
	h.Source = "observed"
	h.Backends = []Backend{{Name: "generic"}, {Name: "firecracker", VMMVersions: []string{"1.11.0"}}}
	r := Evaluate(snap(), h)
	t.Logf("observed host vs snapshot: %s %+v", r.Status, r.Findings)
}

func TestScratchFalseCompatible(t *testing.T) {
	// Different CPU model, different Firecracker release, different host kernel,
	// snapshot declares one feature only. No CPU template field exists.
	h := host()
	h.CPUModel = "Intel(R) Xeon(R) Platinum 8175M" // artifact recorded model-a
	h.Backends[0].VMMVersions = []string{"1.4.0"}
	h.HostKernel = "4.14.0"
	r := Evaluate(snap(), h)
	t.Logf("model+vmm+kernel drift: %s checked=%v findings=%+v", r.Status, r.Checked, r.Findings)
	if r.Status != "COMPATIBLE_WITH_WARNINGS" {
		t.Fatalf("got %s", r.Status)
	}
	// Feature list is publisher-declared, only subset-checked.
	m := snap()
	m.Runtime.CPU.Features = []string{"fpu"}
	h2 := host()
	h2.CPUFeatures = []string{"fpu"} // host lacks avx512 etc.
	r = Evaluate(m, h2)
	t.Logf("minimal declared features: %s", r.Status)
}
