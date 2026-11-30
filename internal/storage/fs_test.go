package storage

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPutDeduplicatesAndVerifies(t *testing.T) {
	s, err := NewFilesystem(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	body := bytes.Repeat([]byte("microvm"), 16384)
	one, err := s.Put(ctx, bytes.NewReader(body), int64(len(body)), "")
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.Put(ctx, bytes.NewReader(body), int64(len(body)), one.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if one != two {
		t.Fatalf("duplicate differs: %#v %#v", one, two)
	}
	if err := s.Verify(one.Digest, int64(len(body))); err != nil {
		t.Fatal(err)
	}
	f, err := s.Open(one.Digest)
	if err != nil {
		t.Fatal(err)
	}
	actual := make([]byte, len(body))
	if _, err := f.Read(actual); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, actual) {
		t.Fatal("object content mismatch")
	}
	if err := s.Verify("sha256:"+string(bytes.Repeat([]byte{'0'}, 64)), int64(len(body))); err == nil {
		t.Fatal("missing object verified")
	}
}

func TestPutRejectsSizeAndDigestMismatch(t *testing.T) {
	s, _ := NewFilesystem(t.TempDir())
	if _, err := s.Put(context.Background(), bytes.NewReader([]byte("too big")), 3, ""); err == nil {
		t.Fatal("oversized object accepted")
	}
	if _, err := s.Put(context.Background(), bytes.NewReader([]byte("payload")), 100, "sha256:"+string(bytes.Repeat([]byte{'0'}, 64))); err == nil {
		t.Fatal("wrong digest accepted")
	}
	entries, err := os.ReadDir(filepath.Join(s.Root(), "objects", "sha256"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed puts published objects: %v", entries)
	}
}

func TestVerifyDetectsFilesystemCorruption(t *testing.T) {
	s, _ := NewFilesystem(t.TempDir())
	o, err := s.Put(context.Background(), bytes.NewReader([]byte("valid")), 5, "")
	if err != nil {
		t.Fatal(err)
	}
	path, _ := s.ObjectPath(o.Digest)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(o.Digest, 5); err == nil {
		t.Fatal("corruption was not detected")
	}
}
