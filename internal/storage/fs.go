package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Object struct {
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type Store interface {
	Put(context.Context, io.Reader, int64, string) (Object, error)
	Open(string) (*os.File, error)
	ObjectPath(string) (string, error)
	Root() string
}

type Filesystem struct {
	root string
}

func NewFilesystem(root string) (*Filesystem, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{"objects/sha256", "staging", "quarantine", "cache"} {
		if err := os.MkdirAll(filepath.Join(abs, dir), 0o700); err != nil {
			return nil, fmt.Errorf("create storage directory: %w", err)
		}
	}
	return &Filesystem{root: abs}, nil
}

func (s *Filesystem) Root() string { return s.root }

// Put streams into private staging, verifies optional expected digest, fsyncs,
// and atomically links the immutable object into its digest path.
func (s *Filesystem) Put(ctx context.Context, src io.Reader, maxBytes int64, expected string) (Object, error) {
	if maxBytes < 0 {
		return Object{}, errors.New("maximum object size cannot be negative")
	}
	tmp, err := os.CreateTemp(filepath.Join(s.root, "staging"), "upload-*")
	if err != nil {
		return Object{}, fmt.Errorf("create staging object: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return Object{}, err
	}
	h := sha256.New()
	limited := &contextReader{ctx: ctx, r: io.LimitReader(src, maxBytes+1)}
	n, err := io.Copy(io.MultiWriter(tmp, h), limited)
	if err != nil {
		tmp.Close()
		return Object{}, fmt.Errorf("stream object: %w", err)
	}
	if n > maxBytes {
		tmp.Close()
		return Object{}, fmt.Errorf("object exceeds %d-byte limit", maxBytes)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return Object{}, fmt.Errorf("sync staged object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return Object{}, fmt.Errorf("close staged object: %w", err)
	}
	digest := "sha256:" + hex.EncodeToString(h.Sum(nil))
	if expected != "" && !strings.EqualFold(expected, digest) {
		return Object{}, fmt.Errorf("digest mismatch: expected %s, got %s", expected, digest)
	}
	dst, err := s.ObjectPath(digest)
	if err != nil {
		return Object{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return Object{}, err
	}
	if err := os.Link(tmpPath, dst); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return Object{}, fmt.Errorf("publish object: %w", err)
		}
		if err := verifyFile(dst, digest, n); err != nil {
			return Object{}, fmt.Errorf("existing CAS object failed integrity check: %w", err)
		}
	}
	if err := syncDir(filepath.Dir(dst)); err != nil {
		return Object{}, err
	}
	return Object{Digest: digest, Size: n}, nil
}

func (s *Filesystem) ObjectPath(digest string) (string, error) {
	if !validDigest(digest) {
		return "", fmt.Errorf("invalid object digest %q", digest)
	}
	hexsum := strings.TrimPrefix(digest, "sha256:")
	return filepath.Join(s.root, "objects", "sha256", hexsum[:2], hexsum), nil
}

func (s *Filesystem) Open(digest string) (*os.File, error) {
	p, err := s.ObjectPath(digest)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

func (s *Filesystem) Verify(digest string, size int64) error {
	p, err := s.ObjectPath(digest)
	if err != nil {
		return err
	}
	return verifyFile(p, digest, size)
}

func (s *Filesystem) Delete(digest string) error {
	p, err := s.ObjectPath(digest)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(p))
}

func validDigest(d string) bool {
	if len(d) != 71 || !strings.HasPrefix(d, "sha256:") {
		return false
	}
	for _, c := range d[7:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func verifyFile(file, digest string, expectedSize int64) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("object path is not a regular file")
	}
	if st.Size() != expectedSize {
		return fmt.Errorf("object size %d does not match expected %d", st.Size(), expectedSize)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := "sha256:" + hex.EncodeToString(h.Sum(nil))
	if actual != digest {
		return fmt.Errorf("object digest mismatch: found %s", actual)
	}
	return nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
	}
	return r.r.Read(p)
}
