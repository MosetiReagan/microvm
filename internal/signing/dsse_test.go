package signing

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"os"
	"path/filepath"
	"testing"
)

func TestDSSESignVerifyAndTamper(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	m := manifest.Manifest{SchemaVersion: "1.0", Artifact: manifest.Artifact{Namespace: "ns", Name: "vm", Version: "1", Type: "runtime-package"}, Platform: manifest.Platform{Architecture: "x86_64", OS: "linux"}, Runtime: manifest.Runtime{Backend: "firecracker"}, Resources: []manifest.Resource{{Name: "state", Role: "snapshot-state", Path: "state", Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}
	e, err := Sign(m, k)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := decodePublic(k)
	if err != nil {
		t.Fatal(err)
	}
	result := Verify(m, e, map[string]ed25519.PublicKey{k.KeyID: pub})
	if !result.Verified || !result.Trusted {
		t.Fatalf("verify: %+v", result)
	}
	m.Artifact.Version = "2"
	if result := Verify(m, e, map[string]ed25519.PublicKey{k.KeyID: pub}); result.Verified {
		t.Fatal("tampered manifest signature verified")
	}
	encoded, _ := json.Marshal(e)
	var again Envelope
	if err := json.Unmarshal(encoded, &again); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateKeyFileIsExclusiveAndPrivate(t *testing.T) {
	k, _ := GenerateKey()
	path := filepath.Join(t.TempDir(), "private.json")
	if err := SaveKey(path, k); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	if err := SaveKey(path, k); err == nil {
		t.Fatal("overwrote an existing key")
	}
	if _, err := LoadKey(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(path); err == nil {
		t.Fatal("loaded a publicly readable private key")
	}
}

func decodePublic(k KeyFile) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(k.PublicKey)
	return ed25519.PublicKey(b), err
}
