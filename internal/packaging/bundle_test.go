package packaging

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/storage"
)

func fixture(t *testing.T) (manifest.Manifest, []byte) {
	t.Helper()
	body := bytes.Repeat([]byte("snapshot-data"), 1024)
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	m := manifest.Manifest{SchemaVersion: "1.0", Artifact: manifest.Artifact{Namespace: "local", Name: "guest", Version: "1.0", Type: "microvm-image"}, Platform: manifest.Platform{Architecture: "x86_64", OS: "linux"}, Runtime: manifest.Runtime{Backend: "firecracker"}, Resources: []manifest.Resource{{Name: "root", Role: "rootfs", Path: "rootfs.ext4", Digest: digest, Size: int64(len(body))}}}
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	mb, _ := json.Marshal(m)
	mb = append(mb, '\n')
	_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mb)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR})
	_, _ = tw.Write(mb)
	_ = tw.WriteHeader(&tar.Header{Name: "rootfs.ext4", Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR})
	_, _ = tw.Write(body)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return m, out.Bytes()
}

func TestIngestStreamsAndVerifiesBundle(t *testing.T) {
	m, data := fixture(t)
	store, err := storage.NewFilesystem(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := Ingest(context.Background(), bytes.NewReader(data), store, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Manifest.Artifact, m.Artifact) || len(got.Objects) != 1 || got.Objects[0].Digest != m.Resources[0].Digest {
		t.Fatalf("unexpected bundle: %+v", got)
	}
	if err := store.Verify(got.Objects[0].Digest, got.Objects[0].Size); err != nil {
		t.Fatal(err)
	}
}

func TestIngestRejectsMissingAndUndeclaredFiles(t *testing.T) {
	_, data := fixture(t)
	store, _ := storage.NewFilesystem(t.TempDir())
	if _, err := Ingest(context.Background(), bytes.NewReader(data[:len(data)/2]), store, 1<<20); err == nil {
		t.Fatal("truncated archive accepted")
	}
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	manifestBytes := []byte(`{"schema_version":"1.0"}`)
	_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(manifestBytes)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR})
	_, _ = tw.Write(manifestBytes)
	_ = tw.WriteHeader(&tar.Header{Name: "../../evil", Mode: 0o600, Size: 0, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR})
	_ = tw.Close()
	if _, err := Ingest(context.Background(), bytes.NewReader(out.Bytes()), store, 1<<20); err == nil {
		t.Fatal("malformed manifest and traversal accepted")
	}
}

func TestIngestRejectsSymlinks(t *testing.T) {
	_, data := fixture(t)
	var out bytes.Buffer
	tr := tar.NewReader(bytes.NewReader(data))
	tw := tar.NewWriter(&out)
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		h.Typeflag = tar.TypeSymlink
		h.Linkname = "/etc/passwd"
		h.Size = 0
		_ = tw.WriteHeader(h)
	}
	_ = tw.Close()
	store, _ := storage.NewFilesystem(t.TempDir())
	if _, err := Ingest(context.Background(), bytes.NewReader(out.Bytes()), store, 1<<20); err == nil {
		t.Fatal("symlink entry accepted")
	}
}
