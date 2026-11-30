package packaging

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/storage"
)

const SignatureMember = "signature.dsse.json"

type Bundle struct {
	Manifest       manifest.Manifest
	ManifestBytes  []byte
	ManifestDigest string
	Objects        []storage.Object
	Signature      []byte
}

// Write emits the deterministic member order and streams each resource file.
func Write(dst io.Writer, m manifest.Manifest, open func(string) (io.ReadCloser, error)) error {
	return WriteSigned(dst, m, open, nil)
}

func WriteSigned(dst io.Writer, m manifest.Manifest, open func(string) (io.ReadCloser, error), signature []byte) error {
	if err := m.Validate(); err != nil {
		return err
	}
	manifestBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	manifestBytes = append(manifestBytes, '\n')
	w := tar.NewWriter(dst)
	if err := writeBytes(w, "manifest.json", manifestBytes); err != nil {
		return err
	}
	for _, resource := range m.Resources {
		if resource.Path == "manifest.json" || resource.Path == SignatureMember {
			return fmt.Errorf("resource path %q is reserved by the bundle format", resource.Path)
		}
		f, err := open(resource.Path)
		if err != nil {
			return fmt.Errorf("open resource %q: %w", resource.Path, err)
		}
		err = writeResource(w, resource.Path, resource.Size, resource.Digest, f)
		closeErr := f.Close()
		if err != nil {
			return fmt.Errorf("write resource %q: %w", resource.Path, err)
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if len(signature) > 0 {
		if err := validateJSON(signature); err != nil {
			return fmt.Errorf("invalid signature envelope: %w", err)
		}
		if err := writeBytes(w, SignatureMember, signature); err != nil {
			return err
		}
	}
	return w.Close()
}

func LoadManifest(dir string) (manifest.Manifest, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return manifest.Manifest{}, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return manifest.Manifest{}, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return manifest.Manifest{}, errors.New("artifact path must be a directory, not a symlink")
	}
	path := filepath.Join(root, "manifest.json")
	st, err := os.Lstat(path)
	if err != nil {
		return manifest.Manifest{}, fmt.Errorf("read manifest.json: %w", err)
	}
	if !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
		return manifest.Manifest{}, errors.New("manifest.json must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return manifest.Manifest{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, manifest.MaxManifestBytes+1))
	closeErr := f.Close()
	if err != nil {
		return manifest.Manifest{}, err
	}
	if closeErr != nil {
		return manifest.Manifest{}, closeErr
	}
	return manifest.Parse(data)
}

func ValidateDirectory(dir string, maxResourceBytes int64) (manifest.Manifest, error) {
	m, err := LoadManifest(dir)
	if err != nil {
		return m, err
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return m, err
	}
	for _, resource := range m.Resources {
		if resource.Size > maxResourceBytes {
			return m, fmt.Errorf("resource %q exceeds the %d-byte validation limit", resource.Name, maxResourceBytes)
		}
		f, err := openRegular(root, resource.Path)
		if err != nil {
			return m, fmt.Errorf("resource %q: %w", resource.Name, err)
		}
		objHash := sha256.New()
		n, copyErr := io.Copy(objHash, io.LimitReader(f, maxResourceBytes+1))
		closeErr := f.Close()
		if copyErr != nil {
			return m, copyErr
		}
		if closeErr != nil {
			return m, closeErr
		}
		actual := "sha256:" + hex.EncodeToString(objHash.Sum(nil))
		if n != resource.Size || actual != resource.Digest {
			return m, fmt.Errorf("resource %q failed integrity check: declared %d bytes %s, found %d bytes %s", resource.Name, resource.Size, resource.Digest, n, actual)
		}
	}
	return m, nil
}

func PackDirectory(dir, out string, signature []byte, maxResourceBytes int64) error {
	m, err := ValidateDirectory(dir, maxResourceBytes)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	parent := filepath.Dir(out)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(parent, ".mvar-stage-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	open := func(name string) (io.ReadCloser, error) { return openRegular(root, name) }
	var output io.Writer = tmp
	var gz *gzip.Writer
	if strings.HasSuffix(out, ".gz") {
		gz = gzip.NewWriter(tmp)
		output = gz
	}
	if err := WriteSigned(output, m, open, signature); err != nil {
		tmp.Close()
		return err
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return err
	}
	if err := os.Link(tmpPath, out); err != nil {
		return fmt.Errorf("publish bundle %s (destination must not already exist): %w", out, err)
	}
	dirFile, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dirFile.Close()
	return dirFile.Sync()
}

func ValidateBundle(src io.Reader, maxTotal int64) (Bundle, error) {
	root, err := os.MkdirTemp("", "mvr-validate-*")
	if err != nil {
		return Bundle{}, err
	}
	defer os.RemoveAll(root)
	store, err := storage.NewFilesystem(root)
	if err != nil {
		return Bundle{}, err
	}
	return Ingest(context.Background(), src, store, maxTotal)
}

func UnpackBundle(src io.Reader, destination string, maxTotal int64) (manifest.Manifest, error) {
	temp, err := os.MkdirTemp("", "mvr-unpack-*")
	if err != nil {
		return manifest.Manifest{}, err
	}
	defer os.RemoveAll(temp)
	store, err := storage.NewFilesystem(temp)
	if err != nil {
		return manifest.Manifest{}, err
	}
	bundle, err := Ingest(context.Background(), src, store, maxTotal)
	if err != nil {
		return manifest.Manifest{}, err
	}
	if err := os.Mkdir(destination, 0o700); err != nil {
		return manifest.Manifest{}, fmt.Errorf("create unpack directory (must not already exist): %w", err)
	}
	for _, resource := range bundle.Manifest.Resources {
		if err := writeExtracted(destination, resource.Path, store, resource.Digest); err != nil {
			_ = os.RemoveAll(destination)
			return manifest.Manifest{}, err
		}
	}
	if err := writeExtractedBytes(destination, "manifest.json", bundle.ManifestBytes); err != nil {
		_ = os.RemoveAll(destination)
		return manifest.Manifest{}, err
	}
	if len(bundle.Signature) > 0 {
		if err := writeExtractedBytes(destination, SignatureMember, bundle.Signature); err != nil {
			_ = os.RemoveAll(destination)
			return manifest.Manifest{}, err
		}
	}
	return bundle.Manifest, nil
}

func writeExtracted(root, rel string, store storage.Store, digest string) error {
	if !safeRelative(rel) {
		return errors.New("unsafe extraction path")
	}
	destination := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	src, err := store.Open(digest)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func writeExtractedBytes(root, rel string, data []byte) error {
	if !safeRelative(rel) {
		return errors.New("unsafe extraction path")
	}
	destination := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func openRegular(root, rel string) (*os.File, error) {
	if !safeRelative(rel) {
		return nil, errors.New("unsafe resource path")
	}
	fd, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		flags := syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
		if i < len(parts)-1 {
			flags |= syscall.O_DIRECTORY
		}
		next, e := syscall.Openat(fd, part, flags, 0)
		syscall.Close(fd)
		if e != nil {
			return nil, e
		}
		fd = next
	}
	f := os.NewFile(uintptr(fd), rel)
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("resource is not a regular file")
	}
	return f, nil
}

func safeRelative(value string) bool {
	if value == "" || filepath.IsAbs(value) || strings.Contains(value, "\\") {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(value)))
	if clean != value || clean == "." || strings.HasPrefix(clean, "../") {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func writeBytes(w *tar.Writer, name string, data []byte) error {
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func writeResource(w *tar.Writer, name string, size int64, expectedDigest string, src io.Reader) error {
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.CopyN(io.MultiWriter(w, h), src, size)
	if err != nil {
		return err
	}
	if n != size {
		return io.ErrUnexpectedEOF
	}
	actualDigest := "sha256:" + hex.EncodeToString(h.Sum(nil))
	if actualDigest != expectedDigest {
		return fmt.Errorf("resource changed while packaging: expected %s, got %s", expectedDigest, actualDigest)
	}
	var extra [1]byte
	if n, err := src.Read(extra[:]); n != 0 || err == nil {
		return errors.New("resource file is larger than its manifest size")
	}
	if !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Ingest streams a bounded ustar bundle into immutable CAS objects. If SQL
// publication later fails, written objects are harmless GC-eligible orphans.
func Ingest(ctx context.Context, src io.Reader, store storage.Store, maxTotal int64) (Bundle, error) {
	var result Bundle
	br := bufio.NewReader(src)
	prefix, _ := br.Peek(2)
	var input io.Reader = br
	if len(prefix) == 2 && prefix[0] == 0x1f && prefix[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return Bundle{}, err
		}
		defer gz.Close()
		input = gz
	}
	tr := tar.NewReader(input)
	first, err := tr.Next()
	if err != nil {
		return result, fmt.Errorf("read bundle manifest: %w", err)
	}
	if first.Name != "manifest.json" || (first.Typeflag != tar.TypeReg && first.Typeflag != tar.TypeRegA) || first.Size <= 0 || first.Size > manifest.MaxManifestBytes {
		return result, errors.New("first bundle member must be a bounded regular manifest.json")
	}
	manifestBytes, err := io.ReadAll(io.LimitReader(tr, manifest.MaxManifestBytes+1))
	if err != nil {
		return result, err
	}
	if int64(len(manifestBytes)) != first.Size {
		return result, errors.New("manifest member size mismatch")
	}
	m, err := manifest.Parse(manifestBytes)
	if err != nil {
		return result, err
	}
	result.Manifest, result.ManifestBytes = m, manifestBytes
	canonical, err := m.CanonicalJSON()
	if err != nil {
		return result, err
	}
	result.ManifestDigest = manifest.DigestBytes(canonical)
	byPath := make(map[string]manifest.Resource, len(m.Resources))
	for _, resource := range m.Resources {
		byPath[resource.Path] = resource
	}
	seen := map[string]bool{"manifest.json": true}
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return result, fmt.Errorf("read bundle entry: %w", err)
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return result, fmt.Errorf("bundle member %q is not a regular file", h.Name)
		}
		if h.Name != SignatureMember {
			resource, ok := byPath[h.Name]
			if !ok {
				return result, fmt.Errorf("undeclared bundle member %q", h.Name)
			}
			if seen[h.Name] {
				return result, fmt.Errorf("duplicate bundle member %q", h.Name)
			}
			seen[h.Name] = true
			if h.Size != resource.Size {
				return result, fmt.Errorf("resource %q size mismatch: manifest %d, archive %d", h.Name, resource.Size, h.Size)
			}
			if h.Size < 0 || h.Size > maxTotal-total {
				return result, fmt.Errorf("bundle exceeds %d-byte resource limit", maxTotal)
			}
			total += h.Size
			obj, err := store.Put(ctx, tr, h.Size, resource.Digest)
			if err != nil {
				return result, fmt.Errorf("store resource %q: %w", h.Name, err)
			}
			if obj.Size != resource.Size {
				return result, fmt.Errorf("resource %q truncated", h.Name)
			}
			result.Objects = append(result.Objects, obj)
		} else {
			if seen[SignatureMember] {
				return result, errors.New("duplicate signature member")
			}
			seen[SignatureMember] = true
			if h.Size <= 0 || h.Size > 1<<20 {
				return result, errors.New("signature envelope size is invalid")
			}
			result.Signature, err = io.ReadAll(io.LimitReader(tr, (1<<20)+1))
			if err != nil {
				return result, err
			}
			if int64(len(result.Signature)) != h.Size {
				return result, errors.New("signature envelope size mismatch")
			}
			if err := validateJSON(result.Signature); err != nil {
				return result, fmt.Errorf("signature envelope: %w", err)
			}
		}
	}
	// Read bounded zero padding to EOF so gzip trailers/checksums are validated.
	padding, err := io.ReadAll(io.LimitReader(input, (1<<20)+1))
	if err != nil {
		return result, fmt.Errorf("bundle trailer: %w", err)
	}
	if len(padding) > 1<<20 {
		return result, errors.New("excessive archive padding")
	}
	for _, b := range padding {
		if b != 0 {
			return result, errors.New("unexpected data after archive end")
		}
	}
	for _, resource := range m.Resources {
		if !seen[resource.Path] {
			return result, fmt.Errorf("bundle is missing resource %q", resource.Path)
		}
	}
	return result, nil
}

func validateJSON(data []byte) error {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	var value map[string]any
	if err := dec.Decode(&value); err != nil {
		return err
	}
	if value == nil {
		return errors.New("expected JSON object")
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON data")
	}
	return nil
}
