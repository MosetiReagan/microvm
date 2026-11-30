package manifest

import (
	"strings"
	"testing"
)

func validManifest() Manifest {
	return Manifest{SchemaVersion: "1.0", Artifact: Artifact{Namespace: "team", Name: "runtime", Version: "1.0.0", Type: "rootfs"}, Platform: Platform{Architecture: "x86_64", OS: "linux"}, Runtime: Runtime{Backend: "firecracker"}, Resources: []Resource{{Name: "root", Role: "rootfs", Path: "rootfs.ext4", Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 12}}}
}

func TestParseAndCanonicalize(t *testing.T) {
	m := validManifest()
	data := `{"schema_version":"1.0","artifact":{"namespace":"team","name":"runtime","version":"1.0.0","type":"rootfs"},"platform":{"architecture":"x86_64","os":"linux"},"runtime":{"backend":"firecracker"},"resources":[{"name":"root","role":"rootfs","path":"rootfs.ext4","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":12}]}`
	parsed, err := Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	a, err := parsed.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Fatalf("canonical forms differ:\n%s\n%s", a, b)
	}
}

func TestRejectsMalformedAndUnsafeManifest(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Manifest)
	}{
		{"traversal", func(m *Manifest) { m.Resources[0].Path = "../../etc/passwd" }},
		{"digest", func(m *Manifest) { m.Resources[0].Digest = "sha256:not-a-digest" }},
		{"duplicate", func(m *Manifest) { m.Resources = append(m.Resources, m.Resources[0]) }},
		{"unsupported compression", func(m *Manifest) { m.Resources[0].Compression = "gzip" }},
		{"diff missing base", func(m *Manifest) {
			m.Resources[0].Role = "snapshot-memory"
			m.Resources[0].Snapshot = &Snapshot{Kind: "diff"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.change(&m)
			if err := m.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if _, err := Parse([]byte(`{"schema_version":"1.0","unknown":true}`)); err == nil {
		t.Fatal("unknown fields accepted")
	}
	if _, err := Parse([]byte(strings.Repeat("x", MaxManifestBytes+1))); err == nil {
		t.Fatal("oversized manifest accepted")
	}
}

func TestDiffNeedsBaseAndCannotBeFull(t *testing.T) {
	m := validManifest()
	m.Artifact.Type = "runtime-package"
	m.Resources[0].Role = "snapshot-memory"
	m.Resources[0].Snapshot = &Snapshot{Kind: "diff", BaseDigest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Sequence: 1}
	m.Resources = append(m.Resources, Resource{Name: "base", Role: "snapshot-memory", Path: "base.mem", Digest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Size: 12, Snapshot: &Snapshot{Kind: "full"}})
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	m.Resources[0].Snapshot = &Snapshot{Kind: "full", BaseDigest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	if err := m.Validate(); err == nil {
		t.Fatal("full memory accepted a base digest")
	}
}
