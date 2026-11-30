package manifest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

var (
	namespacePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	namePattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)
	versionPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
	digestPattern    = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

const MaxManifestBytes = 1 << 20

type Manifest struct {
	SchemaVersion string         `json:"schema_version"`
	Artifact      Artifact       `json:"artifact"`
	Platform      Platform       `json:"platform"`
	Runtime       Runtime        `json:"runtime"`
	Resources     []Resource     `json:"resources"`
	Dependencies  []string       `json:"dependencies,omitempty"`
	Provenance    map[string]any `json:"provenance,omitempty"`
}

type Artifact struct {
	Namespace   string            `json:"namespace"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Type        string            `json:"type"`
	Description string            `json:"description,omitempty"`
	CreatedAt   string            `json:"created_at,omitempty"`
	Publisher   string            `json:"publisher,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type Platform struct {
	Architecture string  `json:"architecture"`
	OS           string  `json:"os"`
	Kernel       *Kernel `json:"kernel,omitempty"`
}

type Kernel struct {
	Version string `json:"version,omitempty"`
	Cmdline string `json:"cmdline,omitempty"`
}

type Runtime struct {
	Backend         string         `json:"backend"`
	VMMVersion      string         `json:"vmm_version,omitempty"`
	SnapshotVersion string         `json:"snapshot_version,omitempty"`
	CPU             *CPU           `json:"cpu,omitempty"`
	Machine         map[string]any `json:"machine,omitempty"`
}

type CPU struct {
	Vendor   string   `json:"vendor,omitempty"`
	Model    string   `json:"model,omitempty"`
	Features []string `json:"features,omitempty"`
}

type Snapshot struct {
	Kind       string `json:"kind,omitempty"`
	BaseDigest string `json:"base_digest,omitempty"`
	Sequence   uint64 `json:"sequence,omitempty"`
}

type Resource struct {
	Name        string    `json:"name"`
	Role        string    `json:"role"`
	Path        string    `json:"path"`
	Digest      string    `json:"digest"`
	Size        int64     `json:"size"`
	Compression string    `json:"compression,omitempty"`
	Snapshot    *Snapshot `json:"snapshot,omitempty"`
}

func Parse(data []byte) (Manifest, error) {
	var m Manifest
	if len(data) == 0 || len(data) > MaxManifestBytes {
		return m, fmt.Errorf("manifest size must be between 1 and %d bytes", MaxManifestBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, fmt.Errorf("decode manifest: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return m, err
	}
	return m, m.Validate()
}

func ensureEOF(dec *json.Decoder) error {
	var extra any
	err := dec.Decode(&extra)
	if !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("manifest contains multiple JSON values")
		}
		return fmt.Errorf("manifest trailing data: %w", err)
	}
	return nil
}

func (m Manifest) Validate() error {
	if m.SchemaVersion != "1.0" {
		return fmt.Errorf("unsupported schema_version %q", m.SchemaVersion)
	}
	if !namespacePattern.MatchString(m.Artifact.Namespace) {
		return errors.New("artifact.namespace is invalid")
	}
	if !namePattern.MatchString(m.Artifact.Name) {
		return errors.New("artifact.name is invalid")
	}
	if !versionPattern.MatchString(m.Artifact.Version) {
		return errors.New("artifact.version is required and limited to 128 bytes")
	}
	switch m.Artifact.Type {
	case "microvm-image", "rootfs", "kernel", "snapshot", "runtime-package":
	default:
		return fmt.Errorf("unsupported artifact.type %q", m.Artifact.Type)
	}
	if m.Artifact.CreatedAt != "" {
		if _, err := time.Parse(time.RFC3339, m.Artifact.CreatedAt); err != nil {
			return fmt.Errorf("artifact.created_at must be RFC3339: %w", err)
		}
	}
	if m.Platform.Architecture != "x86_64" && m.Platform.Architecture != "aarch64" {
		return errors.New("platform.architecture must be x86_64 or aarch64")
	}
	if m.Platform.OS == "" || len(m.Platform.OS) > 64 {
		return errors.New("platform.os is required")
	}
	switch m.Runtime.Backend {
	case "firecracker", "cloud-hypervisor", "qemu", "generic":
	default:
		return fmt.Errorf("unsupported runtime.backend %q", m.Runtime.Backend)
	}
	if len(m.Resources) == 0 || len(m.Resources) > 256 {
		return errors.New("resources must contain 1..256 entries")
	}
	if len(m.Artifact.Description) > 4096 || len(m.Artifact.Publisher) > 256 || len(m.Artifact.Labels) > 128 || len(m.Artifact.Annotations) > 128 || len(m.Runtime.VMMVersion) > 128 || len(m.Runtime.SnapshotVersion) > 128 {
		return errors.New("manifest metadata exceeds limits")
	}
	for _, v := range m.Artifact.Labels {
		if len(v) > 1024 {
			return errors.New("label value exceeds limit")
		}
	}
	for _, v := range m.Artifact.Annotations {
		if len(v) > 4096 {
			return errors.New("annotation value exceeds limit")
		}
	}
	if m.Platform.Kernel != nil && len(m.Platform.Kernel.Cmdline) > 4096 {
		return errors.New("kernel command line exceeds limit")
	}
	seenNames, seenPaths := map[string]bool{}, map[string]bool{}
	for i, r := range m.Resources {
		prefix := fmt.Sprintf("resources[%d]", i)
		if r.Name == "" || len(r.Name) > 128 || seenNames[r.Name] {
			return fmt.Errorf("%s.name is empty, too long, or duplicated", prefix)
		}
		seenNames[r.Name] = true
		if !safePath(r.Path) || seenPaths[r.Path] {
			return fmt.Errorf("%s.path is unsafe or duplicated", prefix)
		}
		if r.Path == "manifest.json" || r.Path == "signature.dsse.json" || strings.HasPrefix(r.Path, "manifest.json/") || strings.HasPrefix(r.Path, "signature.dsse.json/") {
			return fmt.Errorf("%s.path is reserved by the bundle format", prefix)
		}
		for existing := range seenPaths {
			if strings.HasPrefix(existing, r.Path+"/") || strings.HasPrefix(r.Path, existing+"/") {
				return errors.New("resource paths overlap as file and directory")
			}
		}
		seenPaths[r.Path] = true
		switch r.Role {
		case "kernel", "rootfs", "disk", "snapshot-memory", "snapshot-state", "runtime-config", "other":
		default:
			return fmt.Errorf("%s.role is unsupported", prefix)
		}
		if !digestPattern.MatchString(r.Digest) {
			return fmt.Errorf("%s.digest must be a sha256 digest", prefix)
		}
		if r.Size < 0 {
			return fmt.Errorf("%s.size cannot be negative", prefix)
		}
		if r.Compression != "" && r.Compression != "none" {
			return fmt.Errorf("%s.compression must be none in schema v1", prefix)
		}
		if r.Snapshot != nil {
			if r.Role != "snapshot-memory" {
				return fmt.Errorf("%s.snapshot metadata requires snapshot-memory role", prefix)
			}
			if r.Snapshot.Kind != "full" && r.Snapshot.Kind != "diff" {
				return fmt.Errorf("%s.snapshot.kind must be full or diff", prefix)
			}
			if r.Snapshot.Kind == "full" && r.Snapshot.BaseDigest != "" {
				return fmt.Errorf("%s full snapshot must not declare a base", prefix)
			}
			if r.Snapshot.Kind == "diff" && !digestPattern.MatchString(r.Snapshot.BaseDigest) {
				return fmt.Errorf("%s diff snapshot must identify its base digest", prefix)
			}
		}
	}
	for _, r := range m.Resources {
		if r.Snapshot != nil && r.Snapshot.Kind == "diff" {
			found := false
			for _, base := range m.Resources {
				if base.Digest == r.Snapshot.BaseDigest && base.Digest != r.Digest {
					found = true
				}
			}
			if !found {
				return errors.New("diff memory bundle must include its base object as an explicit resource")
			}
		}
	}
	roles := map[string]bool{}
	for _, r := range m.Resources {
		roles[r.Role] = true
	}
	if m.Artifact.Type == "kernel" && !roles["kernel"] {
		return errors.New("kernel artifact requires a kernel resource")
	}
	if (m.Artifact.Type == "rootfs" || m.Artifact.Type == "microvm-image") && !roles["rootfs"] && !roles["disk"] {
		return errors.New("image artifact requires a rootfs or disk resource")
	}
	if m.Artifact.Type == "microvm-image" && !roles["kernel"] {
		return errors.New("bootable image bundle requires a kernel resource")
	}
	if m.Artifact.Type == "snapshot" {
		roles := map[string]bool{}
		for _, r := range m.Resources {
			roles[r.Role] = true
		}
		for _, role := range []string{"snapshot-memory", "snapshot-state", "runtime-config"} {
			if !roles[role] {
				return fmt.Errorf("snapshot bundle requires %s", role)
			}
		}
		if !roles["disk"] && !roles["rootfs"] {
			return errors.New("snapshot bundle requires disk backing files")
		}
		if m.Runtime.VMMVersion == "" || m.Runtime.SnapshotVersion == "" {
			return errors.New("snapshot bundle requires VMM and snapshot format versions")
		}
	}
	return nil
}

func safePath(s string) bool {
	if strings.IndexFunc(s, func(r rune) bool { return r < 32 || r == 127 }) >= 0 || s == "" || len(s) > 512 || strings.ContainsRune(s, '\\') || strings.HasPrefix(s, "/") {
		return false
	}
	clean := path.Clean(s)
	if clean != s || clean == "." || strings.HasPrefix(clean, "../") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func DigestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (m Manifest) CanonicalJSON() ([]byte, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return jsoncanonicalizer.Transform(data)
}
