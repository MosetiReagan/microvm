package storage

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"testing"
)

func BenchmarkCASStreaming(b *testing.B) {
	for _, size := range []int64{1 << 20, 32 << 20, 128 << 20} {
		b.Run(fmt.Sprintf("%dMiB", size>>20), func(b *testing.B) {
			store, err := NewFilesystem(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			f, err := os.CreateTemp(b.TempDir(), "source-")
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			if _, err = io.CopyN(f, zeroReader{}, size); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(size)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err = f.Seek(0, io.SeekStart); err != nil {
					b.Fatal(err)
				}
				if _, err = store.Put(context.Background(), f, size, ""); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkSHA256Streaming(b *testing.B) {
	f, err := os.CreateTemp(b.TempDir(), "hash-")
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	const size = 128 << 20
	if _, err := io.CopyN(f, zeroReader{}, size); err != nil {
		b.Fatal(err)
	}
	buffer := make([]byte, 32<<10)
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.Seek(0, io.SeekStart)
		h := sha256.New()
		if _, err := io.CopyBuffer(h, f, buffer); err != nil {
			b.Fatal(err)
		}
	}
}
