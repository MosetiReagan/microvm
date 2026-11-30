package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/microvm-registry/microvm-registry/internal/auth"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/packaging"
	"github.com/microvm-registry/microvm-registry/internal/signing"
)

func (s *Server) uploadRoutes() {
	s.mux.HandleFunc("POST /api/v1/uploads", s.startUpload)
	s.mux.HandleFunc("GET /api/v1/uploads", func(w http.ResponseWriter, r *http.Request) {
		s.queryJSON(w, r, `SELECT jsonb_build_object('id',upload_id,'size_bytes',size_bytes,'offset',offset_bytes,'status',status,'expires_at',expires_at) FROM upload_sessions WHERE namespace=$1 ORDER BY created_at DESC LIMIT 200`, principal(r).Namespace)
	})
	s.mux.HandleFunc("GET /api/v1/uploads/{id}", s.upload)
	s.mux.HandleFunc("PATCH /api/v1/uploads/{id}", s.upload)
	s.mux.HandleFunc("DELETE /api/v1/uploads/{id}", s.upload)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/publish", s.upload)
}
func randomID() string {
	t, err := auth.CreateToken()
	if err != nil {
		panic(err)
	}
	return t
}
func (s *Server) startUpload(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if auth.RequireRole(p, "publisher", "administrator") != nil {
		writeError(w, 403, "publisher role required")
		return
	}
	var req struct {
		Size int64 `json:"size_bytes"`
	}
	if decodeJSON(w, r, &req, 8192) != nil || req.Size < 1 || req.Size > s.cfg.MaxBundleBytes {
		writeError(w, 400, "size_bytes must be within bundle limit")
		return
	}
	var active int
	if err := s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT count(*) FROM upload_sessions WHERE namespace=$1 AND status='uploading' AND expires_at>now()`, p.Namespace).Scan(&active); err != nil || active >= 32 {
		writeError(w, 429, "upload session limit reached")
		return
	}
	id := randomID()
	dir := filepath.Join(s.cfg.Storage.Root(), "uploads")
	if os.MkdirAll(dir, 0700) != nil {
		writeError(w, 500, "staging unavailable")
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, id), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		writeError(w, 500, "staging unavailable")
		return
	}
	f.Close()
	expires := time.Now().Add(24 * time.Hour)
	_, err = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO upload_sessions(upload_id,namespace,subject,size_bytes,expires_at) VALUES($1,$2,$3,$4,$5)`, id, p.Namespace, p.Subject, req.Size, expires)
	if err != nil {
		os.Remove(filepath.Join(dir, id))
		writeError(w, 500, "upload metadata failed")
		return
	}
	w.Header().Set("Location", "/api/v1/uploads/"+id)
	writeJSON(w, 201, map[string]any{"id": id, "offset": 0, "size_bytes": req.Size, "expires_at": expires, "max_chunk_bytes": 16 << 20})
}
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if auth.RequireRole(p, "publisher", "administrator") != nil {
		writeError(w, 403, "publisher role required")
		return
	}
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var size, offset int64
	var expires time.Time
	var status string
	id := r.PathValue("id")
	err = tx.QueryRow(r.Context(), `SELECT size_bytes,offset_bytes,expires_at,status FROM upload_sessions WHERE upload_id=$1 AND namespace=$2 AND subject=$3 FOR UPDATE`, id, p.Namespace, p.Subject).Scan(&size, &offset, &expires, &status)
	if err != nil {
		writeError(w, 404, "upload not found")
		return
	}
	if r.Method == "GET" {
		writeJSON(w, 200, map[string]any{"id": id, "offset": offset, "size_bytes": size, "expires_at": expires, "status": status})
		return
	}
	if status != "uploading" {
		writeError(w, 409, "upload is no longer active")
		return
	}
	if time.Now().After(expires) {
		writeError(w, 410, "upload expired")
		return
	}
	path := filepath.Join(s.cfg.Storage.Root(), "uploads", id)
	if r.Method == "DELETE" {
		_, err = tx.Exec(r.Context(), `UPDATE upload_sessions SET status='cancelled' WHERE upload_id=$1`, id)
		if err == nil {
			err = tx.Commit(r.Context())
		}
		if err != nil {
			writeError(w, 500, "cancellation failed")
			return
		}
		os.Remove(path)
		s.audit(r, "upload.cancel", id)
		w.WriteHeader(204)
		return
	}
	if r.Method == "PATCH" {
		want, e := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
		if e != nil || want != offset {
			w.Header().Set("Upload-Offset", strconv.FormatInt(offset, 10))
			writeError(w, 409, "upload offset mismatch")
			return
		}
		expected := r.Header.Get("X-Chunk-SHA256")
		if len(expected) != 64 {
			writeError(w, 400, "X-Chunk-SHA256 required")
			return
		}
		tmp, e := os.CreateTemp(filepath.Dir(path), "chunk-*")
		if e != nil {
			writeError(w, 500, "staging unavailable")
			return
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		h := sha256.New()
		n, e := io.Copy(io.MultiWriter(tmp, h), http.MaxBytesReader(w, r.Body, 16<<20))
		if e != nil || n == 0 || n > size-offset || hex.EncodeToString(h.Sum(nil)) != expected {
			writeError(w, 400, "chunk size or checksum invalid")
			return
		}
		f, e := os.OpenFile(path, os.O_RDWR, 0600)
		if e != nil {
			writeError(w, 500, "staging unavailable")
			return
		}
		defer f.Close()
		st, e := f.Stat()
		if e != nil || st.Size() < offset {
			writeError(w, 500, "staged upload is truncated; cancel and restart")
			return
		}
		if e = f.Truncate(offset); e == nil {
			_, e = f.Seek(offset, io.SeekStart)
		}
		if e == nil {
			_, e = tmp.Seek(0, io.SeekStart)
		}
		if e == nil {
			_, e = io.Copy(f, tmp)
		}
		if e == nil {
			e = f.Sync()
		}
		if e != nil {
			writeError(w, 507, "cannot persist chunk")
			return
		}
		offset += n
		_, e = tx.Exec(r.Context(), `UPDATE upload_sessions SET offset_bytes=$2 WHERE upload_id=$1`, id, offset)
		if e == nil {
			e = tx.Commit(r.Context())
		}
		if e != nil {
			writeError(w, 500, "chunk commit failed; resume at acknowledged offset")
			return
		}
		s.uploaded.Add(n)
		w.Header().Set("Upload-Offset", strconv.FormatInt(offset, 10))
		writeJSON(w, 200, map[string]any{"id": id, "offset": offset})
		return
	}
	if offset != size {
		writeError(w, 409, "upload is incomplete")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, 500, "staging unavailable")
		return
	}
	defer f.Close()
	copyReq := r.Clone(r.Context())
	copyReq.Body = io.NopCloser(f)
	copyReq.ContentLength = size
	rec := &statusWriter{ResponseWriter: w, status: 200}
	s.publish(rec, copyReq)
	if rec.status < 300 {
		_, err = tx.Exec(r.Context(), `UPDATE upload_sessions SET status='complete' WHERE upload_id=$1`, id)
		if err == nil {
			err = tx.Commit(r.Context())
		}
		if err != nil {
			s.cfg.Logger.Error("upload completion bookkeeping failed", "upload", id, "error", err)
		} else {
			os.Remove(path)
		}
	}
}
func (s *Server) artifactManifest(ctx context.Context, ns, name, version string) (manifest.Manifest, []byte, error) {
	var raw, signature []byte
	err := s.cfg.Database.Pool.QueryRow(ctx, `SELECT v.manifest,COALESCE((SELECT s.envelope FROM signatures s WHERE s.version_id=v.version_id LIMIT 1),'null'::jsonb) FROM artifact_versions v JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 AND v.version=$3 AND a.archived_at IS NULL`, ns, name, version).Scan(&raw, &signature)
	if err != nil {
		return manifest.Manifest{}, nil, err
	}
	m, err := manifest.Parse(raw)
	if string(signature) == "null" {
		signature = nil
	}
	return m, signature, err
}
func (s *Server) verifyArtifact(w http.ResponseWriter, r *http.Request) {
	ns := principal(r).Namespace
	if ns != r.PathValue("namespace") {
		writeError(w, 404, "artifact not found")
		return
	}
	m, sig, err := s.artifactManifest(r.Context(), ns, r.PathValue("name"), r.PathValue("version"))
	if err != nil {
		writeError(w, 404, "artifact not found")
		return
	}
	for _, res := range m.Resources {
		if err := s.cfg.Storage.Verify(res.Digest, res.Size); err != nil {
			s.verificationFailures.Add(1)
			s.quarantine(r, manifest.DigestBytes([]byte(res.Digest)), "object integrity verification failed")
			writeError(w, 422, "object integrity failure: "+res.Name)
			return
		}
	}
	keys, err := s.publisherKeys(r.Context(), ns)
	if err != nil {
		writeError(w, 503, "trust store unavailable")
		return
	}
	var e signing.Envelope
	_ = json.Unmarshal(sig, &e)
	v := signing.Verify(m, e, keys)
	s.audit(r, "artifact.verify", m.Artifact.Name+":"+m.Artifact.Version)
	writeJSON(w, 200, map[string]any{"integrity_verified": true, "authenticity_verified": v.Verified, "signature": v, "provenance": m.Provenance, "execution_verified": false})
}
func (s *Server) exportBundle(w http.ResponseWriter, r *http.Request) {
	ns := principal(r).Namespace
	if ns != r.PathValue("namespace") {
		writeError(w, 404, "artifact not found")
		return
	}
	m, sig, err := s.artifactManifest(r.Context(), ns, r.PathValue("name"), r.PathValue("version"))
	if err != nil {
		writeError(w, 404, "artifact not found")
		return
	}
	byPath := map[string]string{}
	for _, res := range m.Resources {
		byPath[res.Path] = res.Digest
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.mvar"`, m.Artifact.Name, m.Artifact.Version))
	if err := packaging.WriteSigned(w, m, func(path string) (io.ReadCloser, error) { return s.cfg.Storage.Open(byPath[path]) }, sig); err != nil {
		s.cfg.Logger.Error("bundle export interrupted", "error", err)
	}
}
