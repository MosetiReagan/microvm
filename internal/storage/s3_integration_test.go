package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"testing"
)

func TestS3MultipartRealProtocol(t *testing.T) {
	path := os.Getenv("MVR_TEST_S3_CONFIG")
	if path == "" {
		t.Skip("run scripts/test-s3.sh with a local S3-compatible service")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg S3Config
	if err = json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	s, err := NewS3(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(t.TempDir(), "large-")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.CopyN(io.MultiWriter(f, h), zeroReader{}, (32<<20)+512)
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + hex.EncodeToString(h.Sum(nil))
	key := "test/" + digest[7:]
	if err := s.Put(context.Background(), key, f, n, digest); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(context.Background(), key, f, n, digest); err != nil {
		t.Fatal("immutable retry", err)
	}
	if err := s.Verify(context.Background(), key, digest, n); err != nil {
		t.Fatal(err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(b []byte) (int, error) { clear(b); return len(b), nil }
