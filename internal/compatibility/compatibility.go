package compatibility

import (
	"fmt"
	"slices"
	"time"

	"github.com/microvm-registry/microvm-registry/internal/manifest"
)

type HostProfile struct {
	ID           string    `json:"id"`
	Name         string    `json:"name,omitempty"`
	Architecture string    `json:"architecture"`
	CPUVendor    string    `json:"cpu_vendor,omitempty"`
	CPUModel     string    `json:"cpu_model,omitempty"`
	CPUFeatures  []string  `json:"cpu_features,omitempty"`
	Backends     []Backend `json:"backends"`
	Source       string    `json:"source"`
	HostKernel   string    `json:"host_kernel,omitempty"`
}

type Backend struct {
	Name             string   `json:"name"`
	VMMVersions      []string `json:"vmm_versions,omitempty"`
	SnapshotVersions []string `json:"snapshot_versions,omitempty"`
}

type Finding struct {
	Field    string `json:"field"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}
type Report struct {
	Status           string    `json:"status"`
	Simulated        bool      `json:"simulated"`
	Backend          string    `json:"backend"`
	Validator        string    `json:"validator"`
	ValidatorVersion string    `json:"validator_version"`
	Artifact         string    `json:"artifact"`
	HostID           string    `json:"host_id"`
	HostSource       string    `json:"host_source"`
	EvaluatedAt      time.Time `json:"evaluated_at"`
	Checked          []string  `json:"checked"`
	Findings         []Finding `json:"findings"`
}

type Validator interface {
	Backend() string
	Evaluate(manifest.Manifest, HostProfile) Report
}

type Firecracker struct{}

func (Firecracker) Backend() string { return "firecracker" }
func (Firecracker) Evaluate(m manifest.Manifest, h HostProfile) Report {
	return evaluate("firecracker-v1", m, h)
}

type Generic struct{ Name string }

func (v Generic) Backend() string { return v.Name }
func (v Generic) Evaluate(m manifest.Manifest, h HostProfile) Report {
	return evaluate("metadata-v1", m, h)
}

func Evaluate(m manifest.Manifest, h HostProfile) Report {
	var validator Validator
	switch m.Runtime.Backend {
	case "firecracker":
		validator = Firecracker{}
	default:
		validator = Generic{Name: m.Runtime.Backend}
	}
	return validator.Evaluate(m, h)
}

func evaluate(version string, m manifest.Manifest, h HostProfile) Report {
	r := Report{Status: "COMPATIBLE", Simulated: h.Source == "simulated", Backend: m.Runtime.Backend, Validator: m.Runtime.Backend, ValidatorVersion: version, Artifact: m.Artifact.Namespace + "/" + m.Artifact.Name + ":" + m.Artifact.Version, HostID: h.ID, HostSource: h.Source, EvaluatedAt: time.Now().UTC(), Checked: []string{"architecture", "backend"}}
	unknown, insufficient, warning, incompatible := false, false, false, false
	add := func(field, severity, message string) {
		r.Findings = append(r.Findings, Finding{field, severity, message})
		switch severity {
		case "error":
			incompatible = true
		case "warning":
			warning = true
		case "unknown":
			unknown = true
		case "insufficient":
			insufficient = true
		}
	}
	if h.Source != "observed" && h.Source != "simulated" {
		add("host.source", "insufficient", "host capability provenance is missing or invalid")
	}
	if h.Architecture == "" {
		add("host.architecture", "insufficient", "host architecture is missing")
	} else if h.Architecture != m.Platform.Architecture {
		add("architecture", "error", fmt.Sprintf("artifact architecture %s differs from host %s", m.Platform.Architecture, h.Architecture))
	}
	var backend *Backend
	for i := range h.Backends {
		if h.Backends[i].Name == m.Runtime.Backend {
			backend = &h.Backends[i]
			break
		}
	}
	if backend == nil {
		add("backend", "error", "host does not report the artifact runtime backend")
	} else {
		if m.Runtime.VMMVersion != "" {
			r.Checked = append(r.Checked, "vmm_version")
			if len(backend.VMMVersions) == 0 {
				add("vmm_version", "insufficient", "host VMM version capability is missing")
			} else if !slices.Contains(backend.VMMVersions, m.Runtime.VMMVersion) {
				add("vmm_version", "warning", "host VMM version differs from the artifact's recorded version; backend restore compatibility is not guaranteed")
			}
		}
		if m.Runtime.SnapshotVersion != "" {
			r.Checked = append(r.Checked, "snapshot_version")
			if len(backend.SnapshotVersions) == 0 {
				add("snapshot_version", "insufficient", "host snapshot format versions are not reported")
			} else if !slices.Contains(backend.SnapshotVersions, m.Runtime.SnapshotVersion) {
				add("snapshot_version", "error", "host does not support the artifact snapshot format version")
			}
		}
	}
	if m.Artifact.Type == "snapshot" && m.Runtime.CPU == nil {
		add("cpu", "insufficient", "snapshot CPU requirements are missing")
	}
	if m.Artifact.Type == "snapshot" && (m.Runtime.VMMVersion == "" || m.Runtime.SnapshotVersion == "") {
		add("runtime", "insufficient", "snapshot VMM or format version is missing")
	}
	if m.Runtime.Backend != "firecracker" && m.Runtime.Backend != "generic" {
		add("backend", "unknown", "backend-specific restore rules are not implemented; only metadata was compared")
	}
	if m.Runtime.CPU != nil {
		r.Checked = append(r.Checked, "cpu_vendor", "cpu_model", "cpu_features")
		if m.Runtime.CPU.Vendor == "" || h.CPUVendor == "" {
			add("cpu_vendor", "insufficient", "CPU vendor is missing on artifact or host")
		} else if m.Runtime.CPU.Vendor != h.CPUVendor {
			add("cpu_vendor", "error", "CPU vendor differs; this backend does not claim cross-vendor snapshot restoration")
		}
		if m.Runtime.CPU.Model == "" || h.CPUModel == "" {
			add("cpu_model", "insufficient", "CPU model is missing on artifact or host")
		} else if m.Runtime.CPU.Model != h.CPUModel {
			add("cpu_model", "warning", "CPU model differs; verify backend-specific snapshot restore support")
		}
		if len(m.Runtime.CPU.Features) == 0 || len(h.CPUFeatures) == 0 {
			add("cpu_features", "insufficient", "CPU feature set is incomplete")
		} else {
			for _, feature := range m.Runtime.CPU.Features {
				if !slices.Contains(h.CPUFeatures, feature) {
					add("cpu_features", "error", fmt.Sprintf("host lacks required CPU feature %s", feature))
				}
			}
		}
	}
	for _, resource := range m.Resources {
		if resource.Snapshot != nil && resource.Snapshot.Kind == "diff" {
			add("resources."+resource.Name, "error", "diff snapshot memory is not directly resumable; merge it with the complete base using backend tooling")
		}
	}
	switch {
	case incompatible:
		r.Status = "INCOMPATIBLE"
	case unknown && warning:
		r.Status = "INSUFFICIENT_METADATA"
	case unknown:
		r.Status = "UNKNOWN"
	case insufficient:
		r.Status = "INSUFFICIENT_METADATA"
	case warning:
		r.Status = "COMPATIBLE_WITH_WARNINGS"
	}
	return r
}
