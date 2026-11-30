package packaging

import (
	"bytes"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"io"
	"testing"
)

func BenchmarkStreamingBundle(b *testing.B) {
	data := bytes.Repeat([]byte("data"), 1<<18)
	m := manifest.Manifest{SchemaVersion: "1.0", Artifact: manifest.Artifact{Namespace: "local", Name: "bench", Version: "1", Type: "rootfs"}, Platform: manifest.Platform{Architecture: "x86_64", OS: "linux"}, Runtime: manifest.Runtime{Backend: "generic"}, Resources: []manifest.Resource{{Name: "root", Role: "rootfs", Path: "rootfs", Digest: manifest.DigestBytes(data), Size: int64(len(data))}}}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := Write(io.Discard, m, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }); err != nil {
			b.Fatal(err)
		}
	}
}
