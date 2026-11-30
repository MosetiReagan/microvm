package cache

import (
	"bytes"
	"context"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/pkg/client"
	"testing"
)

func BenchmarkVerifiedCacheHit(b *testing.B) {
	data := bytes.Repeat([]byte("x"), 1<<20)
	digest := manifest.DigestBytes(data)
	c, err := Open(b.TempDir(), 2<<20)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	if _, err = c.Store.Put(context.Background(), bytes.NewReader(data), int64(len(data)), digest); err != nil {
		b.Fatal(err)
	}
	cl := client.New("http://127.0.0.1:1", "unused")
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hit, err := c.Fetch(context.Background(), cl, digest, int64(len(data)))
		if err != nil || !hit {
			b.Fatal(hit, err)
		}
	}
}
