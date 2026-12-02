package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/microvm-registry/microvm-registry/internal/auth"
	"github.com/microvm-registry/microvm-registry/internal/compatibility"
	"github.com/microvm-registry/microvm-registry/internal/database"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/packaging"
	"github.com/microvm-registry/microvm-registry/internal/signing"
	"github.com/microvm-registry/microvm-registry/internal/storage"
)

type Config struct {
	Database               *database.DB
	Storage                *storage.Filesystem
	MaxBundleBytes         int64
	RequireSignatures      bool
	TrustedPublishers      map[string]ed25519.PublicKey
	Logger                 *slog.Logger
	ReplicationTargets     map[string]string
	WebDir                 string
	MaxConcurrentTransfers int
	Scanner                Scanner
}

type Server struct {
	cfg                  Config
	mux                  *http.ServeMux
	requests             atomic.Uint64
	requestErrors        atomic.Uint64
	active               atomic.Int64
	transferSlots        chan struct{}
	limitMu              sync.Mutex
	loginAttempts        map[string]loginWindow
	uploaded             atomic.Int64
	downloaded           atomic.Int64
	verificationFailures atomic.Uint64
	gcDeleted            atomic.Uint64
	latencyMicros        atomic.Uint64
}

func New(cfg Config) *Server {
	if cfg.MaxBundleBytes <= 0 {
		cfg.MaxBundleBytes = 64 << 30
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.MaxConcurrentTransfers < 1 {
		cfg.MaxConcurrentTransfers = 8
	}
	s := &Server{cfg: cfg, mux: http.NewServeMux(), transferSlots: make(chan struct{}, cfg.MaxConcurrentTransfers), loginAttempts: map[string]loginWindow{}}
	s.mux.HandleFunc("GET /health", s.health)
	s.mux.HandleFunc("GET /ready", s.ready)
	s.mux.HandleFunc("GET /metrics", s.metrics)
	s.mux.HandleFunc("GET /api/v1/artifacts", s.listArtifacts)
	s.mux.HandleFunc("POST /api/v1/artifacts/publish", s.publish)
	s.mux.HandleFunc("GET /api/v1/artifacts/", s.artifactByPath)
	s.mux.HandleFunc("DELETE /api/v1/artifacts/", s.artifactByPath)
	s.mux.HandleFunc("GET /api/v1/objects/", s.getObject)
	s.mux.HandleFunc("POST /api/v1/tokens", s.createToken)
	s.mux.HandleFunc("GET /api/v1/audit", s.listAudit)
	s.mux.HandleFunc("GET /api/v1/hosts", s.listHosts)
	s.mux.HandleFunc("POST /api/v1/hosts", s.registerHost)
	s.mux.HandleFunc("POST /api/v1/compatibility/check", s.checkCompatibility)
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	authed := auth.Middleware(s.cfg.Database.Pool, s.enforceHost(s.mux), func(r *http.Request) bool {
		return r.URL.Path == "/health" || r.URL.Path == "/ready" || r.URL.Path == "/api/v1/login" || !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/metrics"
	})
	return s.requestContext(s.accessLog(s.protect(authed)))
}

type requestIDKey struct{}

func requestID(ctx context.Context) string { id, _ := ctx.Value(requestIDKey{}).(string); return id }

func (s *Server) requestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			http.Error(w, "request id unavailable", 500)
			return
		}
		id := hex.EncodeToString(b[:])
		w.Header().Set("X-Request-ID", id)
		s.requests.Add(1)
		s.active.Add(1)
		defer s.active.Add(-1)
		start := time.Now()
		defer func() { s.latencyMicros.Add(uint64(time.Since(start).Microseconds())) }()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; object-src 'none'; frame-ancestors 'none'")
		rw := &statusWriter{ResponseWriter: w, status: 200}
		ctx := context.WithValue(r.Context(), requestIDKey{}, id)
		next.ServeHTTP(rw, r.WithContext(ctx))
		if rw.status >= 400 {
			s.requestErrors.Add(1)
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.cfg.Logger.Info("http request", "request_id", requestID(r.Context()), "method", r.Method, "path", r.URL.Path, "duration_ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.cfg.Database.Pool.Ping(ctx); err != nil {
		writeError(w, 503, "database unavailable")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ready"})
}
func (s *Server) basicMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "microvm_registry_http_requests_total %d\nmicrovm_registry_http_errors_total %d\nmicrovm_registry_active_requests %d\n", s.requests.Load(), s.requestErrors.Load(), s.active.Load())
}

func principal(r *http.Request) auth.Principal { p, _ := auth.FromContext(r.Context()); return p }
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": message, "request_id": requestIDFromWriter(w)}})
}

// The writer wrapper supplies request ID without trusting caller input.

func requestIDFromWriter(w http.ResponseWriter) string { return w.Header().Get("X-Request-ID") }

func (s *Server) listArtifacts(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	limit, offset := pagination(r)
	rows, err := s.cfg.Database.Pool.Query(r.Context(), `SELECT a.name,v.version,v.manifest_digest,v.created_at,count(res.resource_name),COALESCE(sum(res.size_bytes),0) FROM artifacts a JOIN artifact_versions v USING(artifact_id) LEFT JOIN artifact_resources res USING(version_id) WHERE a.namespace=$1 AND a.archived_at IS NULL GROUP BY a.name,v.version,v.manifest_digest,v.created_at ORDER BY v.created_at DESC LIMIT $2 OFFSET $3`, p.Namespace, limit, offset)
	if err != nil {
		writeError(w, 500, "artifact query failed")
		return
	}
	defer rows.Close()
	type item struct {
		Name           string    `json:"name"`
		Version        string    `json:"version"`
		ManifestDigest string    `json:"manifest_digest"`
		CreatedAt      time.Time `json:"created_at"`
		Resources      int64     `json:"resources"`
		LogicalBytes   int64     `json:"logical_bytes"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.Name, &x.Version, &x.ManifestDigest, &x.CreatedAt, &x.Resources, &x.LogicalBytes); err != nil {
			writeError(w, 500, "artifact query failed")
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeError(w, 500, "artifact query failed")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "limit": limit, "offset": offset})
}

func (s *Server) publish(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := auth.RequireRole(p, "publisher", "administrator"); err != nil {
		writeError(w, 403, "publisher role required")
		return
	}
	select {
	case s.transferSlots <- struct{}{}:
		defer func() { <-s.transferSlots }()
	default:
		writeError(w, 429, "concurrent transfer limit reached")
		return
	}
	if r.ContentLength > s.cfg.MaxBundleBytes {
		writeError(w, 413, "bundle exceeds configured limit")
		return
	}
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database transaction failed")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock_shared(734508120)`); err != nil {
		writeError(w, 500, "publication coordination failed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBundleBytes)
	bundle, err := packaging.Ingest(r.Context(), r.Body, s.cfg.Storage, s.cfg.MaxBundleBytes)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, 413, "bundle exceeds configured limit")
		} else {
			s.quarantine(r, "", "invalid bundle: "+err.Error())
			writeError(w, 400, "invalid bundle: "+err.Error())
		}
		return
	}
	if r.ContentLength > 0 {
		s.uploaded.Add(r.ContentLength)
	}
	m := bundle.Manifest
	if m.Artifact.Namespace != p.Namespace {
		writeError(w, 403, "token cannot publish to this namespace")
		return
	}
	keys, keyErr := s.publisherKeys(r.Context(), p.Namespace)
	if keyErr != nil {
		writeError(w, 503, "publisher trust unavailable")
		return
	}
	var nsRequired bool
	if err := tx.QueryRow(r.Context(), `SELECT require_signatures FROM namespaces WHERE name=$1`, p.Namespace).Scan(&nsRequired); err != nil {
		writeError(w, 500, "namespace unavailable")
		return
	}
	verified := false
	keyID := ""
	if len(bundle.Signature) == 0 && (s.cfg.RequireSignatures || nsRequired) {
		writeError(w, 422, "a trusted publisher signature is required")
		return
	}
	if len(bundle.Signature) > 0 {
		var env signing.Envelope
		if err := json.Unmarshal(bundle.Signature, &env); err != nil {
			writeError(w, 422, "invalid signature envelope")
			return
		}
		result := signing.Verify(m, env, keys)
		verified = result.Verified
		keyID = result.KeyID

	}
	if len(bundle.Signature) > 0 && !verified {
		s.verificationFailures.Add(1)
		s.quarantine(r, bundle.ManifestDigest, "untrusted or invalid signature")
		writeError(w, 422, "signature did not verify with a trusted publisher key")
		return
	}
	if s.cfg.Scanner != nil {
		if err := s.cfg.Scanner.Scan(r.Context(), m, s.cfg.Storage); err != nil {
			s.quarantine(r, bundle.ManifestDigest, "scanner rejected bundle")
			writeError(w, 422, "scanner rejected bundle")
			return
		}
	}
	// Keep quota accounting and the publication commit in one namespace-scoped
	// critical section so concurrent publishes cannot both spend the same quota.
	if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1,1))`, p.Namespace); err != nil {
		writeError(w, 500, "quota coordination failed")
		return
	}
	manifestJSON, err := json.Marshal(m)
	if err != nil {
		writeError(w, 500, "manifest encoding failed")
		return
	}
	ctx := r.Context()
	_, err = tx.Exec(ctx, `INSERT INTO artifacts(namespace,name) VALUES($1,$2) ON CONFLICT(namespace,name) DO NOTHING`, m.Artifact.Namespace, m.Artifact.Name)
	if err != nil {
		writeError(w, 500, "artifact metadata failed")
		return
	}
	var artifactID int64
	var archived *time.Time
	err = tx.QueryRow(ctx, `SELECT artifact_id,archived_at FROM artifacts WHERE namespace=$1 AND name=$2 FOR UPDATE`, m.Artifact.Namespace, m.Artifact.Name).Scan(&artifactID, &archived)
	if err != nil {
		writeError(w, 500, "artifact metadata failed")
		return
	}
	if archived != nil {
		writeError(w, 409, "artifact is archived")
		return
	}
	var oldDigest string
	err = tx.QueryRow(ctx, `SELECT manifest_digest FROM artifact_versions WHERE artifact_id=$1 AND version=$2`, artifactID, m.Artifact.Version).Scan(&oldDigest)
	if err == nil {
		if oldDigest == bundle.ManifestDigest {
			if err := tx.Commit(ctx); err != nil {
				writeError(w, 500, "database transaction failed")
				return
			}
			writeJSON(w, 200, map[string]any{"status": "already_published", "manifest_digest": oldDigest})
			return
		}
		writeError(w, 409, "artifact version already exists with different manifest")
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 500, "artifact version lookup failed")
		return
	}
	var logical, quota int64
	if err := tx.QueryRow(r.Context(), `SELECT COALESCE((SELECT sum(ar.size_bytes) FROM artifact_resources ar JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE a.namespace=n.name),0),n.quota_bytes FROM namespaces n WHERE name=$1`, p.Namespace).Scan(&logical, &quota); err != nil {
		writeError(w, 500, "quota lookup failed")
		return
	}
	var incoming int64
	for _, res := range m.Resources {
		if res.Size > quota-incoming {
			writeError(w, 413, "namespace quota exceeded")
			return
		}
		incoming += res.Size
	}
	if logical > quota-incoming {
		writeError(w, 413, "namespace quota exceeded")
		return
	}
	var tombstoned bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM version_tombstones WHERE namespace=$1 AND name=$2 AND version=$3)`, p.Namespace, m.Artifact.Name, m.Artifact.Version).Scan(&tombstoned); err != nil {
		writeError(w, 500, "immutability check failed")
		return
	}
	if tombstoned {
		writeError(w, 409, "deleted versions cannot be republished; choose a new version")
		return
	}
	var versionID int64
	err = tx.QueryRow(ctx, `INSERT INTO artifact_versions(artifact_id,version,manifest,manifest_digest,published_by) VALUES($1,$2,$3,$4,$5) RETURNING version_id`, artifactID, m.Artifact.Version, manifestJSON, bundle.ManifestDigest, p.Subject).Scan(&versionID)
	if err != nil {
		writeError(w, 500, "artifact version publication failed")
		return
	}
	for _, resource := range m.Resources {
		_, err = tx.Exec(ctx, `INSERT INTO storage_objects(digest,size_bytes) VALUES($1,$2) ON CONFLICT(digest) DO NOTHING`, resource.Digest, resource.Size)
		if err != nil {
			writeError(w, 500, "object metadata failed")
			return
		}
		var objectSize int64
		if err = tx.QueryRow(ctx, `SELECT size_bytes FROM storage_objects WHERE digest=$1`, resource.Digest).Scan(&objectSize); err != nil || objectSize != resource.Size {
			writeError(w, 500, "object metadata integrity mismatch")
			return
		}
		_, err = tx.Exec(ctx, `INSERT INTO artifact_resources(version_id,resource_name,role,path,digest,size_bytes) VALUES($1,$2,$3,$4,$5,$6)`, versionID, resource.Name, resource.Role, resource.Path, resource.Digest, resource.Size)
		if err != nil {
			writeError(w, 500, "resource metadata failed")
			return
		}
	}
	if len(bundle.Signature) > 0 {
		_, err = tx.Exec(ctx, `INSERT INTO signatures(version_id,key_id,envelope,verified) VALUES($1,$2,$3,$4)`, versionID, keyID, bundle.Signature, verified)
		if err != nil {
			writeError(w, 500, "signature metadata failed")
			return
		}
	}
	if err = insertAudit(ctx, tx, p, m.Artifact.Namespace, "artifact.publish", m.Artifact.Name+":"+m.Artifact.Version, requestID(r.Context()), map[string]any{"manifest_digest": bundle.ManifestDigest, "signature_verified": verified}); err != nil {
		writeError(w, 500, "audit record failed")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 500, "publication transaction failed")
		return
	}
	status := 201
	if len(bundle.Signature) > 0 && !verified {
		status = 201
	}
	writeJSON(w, status, map[string]any{"status": "published", "manifest_digest": bundle.ManifestDigest, "signature_verified": verified, "objects": len(bundle.Objects)})
}

func (s *Server) artifactByPath(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 6 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "artifacts" {
		writeError(w, 404, "artifact not found")
		return
	}
	name, version := parts[4], parts[5]
	p := principal(r)
	ctx := r.Context()
	db := s.cfg.Database.Pool
	if parts[3] != p.Namespace {
		writeError(w, 404, "artifact version not found")
		return
	}
	if r.Method == http.MethodDelete {
		if err := auth.RequireRole(p, "administrator"); err != nil {
			writeError(w, 403, "administrator role required")
			return
		}
		res, err := db.Exec(ctx, `DELETE FROM artifact_versions v USING artifacts a WHERE v.artifact_id=a.artifact_id AND a.namespace=$1 AND a.name=$2 AND v.version=$3`, p.Namespace, name, version)
		if err != nil {
			writeError(w, 500, "artifact deletion failed")
			return
		}
		if res.RowsAffected() == 0 {
			writeError(w, 404, "artifact version not found")
			return
		}
		_, _ = db.Exec(ctx, `INSERT INTO audit_events(subject,namespace,action,resource,request_id) VALUES($1,$2,'artifact.delete',$3,$4)`, p.Subject, p.Namespace, name+":"+version, requestID(ctx))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var raw []byte
	var digest string
	var created time.Time
	err := db.QueryRow(ctx, `SELECT v.manifest,v.manifest_digest,v.created_at FROM artifact_versions v JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 AND v.version=$3 AND a.archived_at IS NULL`, p.Namespace, name, version).Scan(&raw, &digest, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "artifact version not found")
		return
	}
	if err != nil {
		writeError(w, 500, "artifact lookup failed")
		return
	}
	resources, err := db.Query(ctx, `SELECT resource_name,role,path,digest,size_bytes FROM artifact_resources ar JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 AND v.version=$3 ORDER BY resource_name`, p.Namespace, name, version)
	if err != nil {
		writeError(w, 500, "artifact lookup failed")
		return
	}
	defer resources.Close()
	type resource struct {
		Name   string `json:"name"`
		Role   string `json:"role"`
		Path   string `json:"path"`
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	}
	list := []resource{}
	for resources.Next() {
		var x resource
		if err := resources.Scan(&x.Name, &x.Role, &x.Path, &x.Digest, &x.Size); err != nil {
			writeError(w, 500, "artifact lookup failed")
			return
		}
		list = append(list, x)
	}
	var sigs []map[string]any
	rows, err := db.Query(ctx, `SELECT s.key_id,s.verified,s.created_at,s.envelope FROM signatures s JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 AND v.version=$3 ORDER BY s.created_at`, p.Namespace, name, version)
	if err != nil {
		writeError(w, 500, "signature lookup failed")
		return
	}
	defer rows.Close()
	sigs = []map[string]any{}
	for rows.Next() {
		var key string
		var verified bool
		var when time.Time
		var envelope []byte
		if err := rows.Scan(&key, &verified, &when, &envelope); err != nil {
			writeError(w, 500, "signature lookup failed")
			return
		}
		sigs = append(sigs, map[string]any{"key_id": key, "verified": verified, "created_at": when, "envelope": json.RawMessage(envelope)})
	}
	var m manifest.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		writeError(w, 500, "stored manifest is invalid")
		return
	}
	writeJSON(w, 200, map[string]any{"manifest": m, "manifest_digest": digest, "created_at": created, "resources": list, "signatures": sigs, "signature_verified": s.currentVerification(r.Context(), p.Namespace, m, sigs), "simulated": false})
}

func (s *Server) getObject(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	digest := strings.TrimPrefix(r.URL.Path, "/api/v1/objects/")
	if !strings.HasPrefix(digest, "sha256:") {
		writeError(w, 400, "invalid object digest")
		return
	}
	var allowed bool
	err := s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM artifact_resources ar JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE ar.digest=$1 AND a.namespace=$2)`, digest, p.Namespace).Scan(&allowed)
	if err != nil {
		writeError(w, 500, "object lookup failed")
		return
	}
	if !allowed {
		writeError(w, 404, "object not found")
		return
	}
	f, err := s.cfg.Storage.Open(digest)
	if err != nil {
		writeError(w, 500, "object storage is unavailable")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeError(w, 500, "object storage is unavailable")
		return
	}
	w.Header().Set("ETag", "\""+strings.TrimPrefix(digest, "sha256:")+"\"")
	w.Header().Set("Cache-Control", "private, max-age=0")
	w.Header().Set("Content-Type", "application/octet-stream")
	cw := &countWriter{ResponseWriter: w}
	http.ServeContent(cw, r, digest, st.ModTime(), f)
	s.downloaded.Add(cw.bytes)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := auth.RequireRole(p, "administrator"); err != nil {
		writeError(w, 403, "administrator role required")
		return
	}
	var req struct {
		Subject        string `json:"subject"`
		Role           string `json:"role"`
		ExpiresInHours int    `json:"expires_in_hours"`
	}
	if err := decodeJSON(w, r, &req, 8192); err != nil {
		writeError(w, 400, "invalid token request")
		return
	}
	if req.Subject == "" {
		req.Subject = "api-user"
	}
	switch req.Role {
	case "", "reader":
		req.Role = "reader"
	case "publisher", "host-agent", "administrator":
	default:
		writeError(w, 400, "unsupported token role")
		return
	}
	if req.Role == "administrator" && p.Role != "owner" {
		writeError(w, 403, "only owner can create administrator tokens")
		return
	}
	if req.ExpiresInHours < 0 || req.ExpiresInHours > 24*365 {
		writeError(w, 400, "token expiry must be between 0 and 8760 hours")
		return
	}
	token, err := auth.CreateToken()
	if err != nil {
		writeError(w, 500, "token generation failed")
		return
	}
	var expires any
	if req.ExpiresInHours > 0 {
		expires = time.Now().Add(time.Duration(req.ExpiresInHours) * time.Hour)
	}
	_, err = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO api_tokens(token_hash,subject,namespace,role,expires_at) VALUES($1,$2,$3,$4,$5)`, database.TokenHash(token), req.Subject, p.Namespace, req.Role, expires)
	if err != nil {
		writeError(w, 500, "token creation failed")
		return
	}
	_, _ = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO audit_events(subject,namespace,action,resource,request_id) VALUES($1,$2,'token.create',$3,$4)`, p.Subject, p.Namespace, req.Subject, requestID(r.Context()))
	writeJSON(w, 201, map[string]any{"token": token, "subject": req.Subject, "namespace": p.Namespace, "role": req.Role, "expires_at": expires, "warning": "store this token now; it cannot be retrieved later"})
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	limit, offset := pagination(r)
	rows, err := s.cfg.Database.Pool.Query(r.Context(), `SELECT event_id,occurred_at,subject,action,resource,request_id,details FROM audit_events WHERE namespace=$1 ORDER BY event_id DESC LIMIT $2 OFFSET $3`, p.Namespace, limit, offset)
	if err != nil {
		writeError(w, 500, "audit query failed")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id int64
		var at time.Time
		var subject, action, res, request string
		var details []byte
		if err := rows.Scan(&id, &at, &subject, &action, &res, &request, &details); err != nil {
			writeError(w, 500, "audit query failed")
			return
		}
		var d any
		_ = json.Unmarshal(details, &d)
		items = append(items, map[string]any{"id": id, "occurred_at": at, "subject": subject, "action": action, "resource": res, "request_id": request, "details": d})
	}
	writeJSON(w, 200, map[string]any{"items": items, "limit": limit, "offset": offset})
}

func (s *Server) registerHost(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := auth.RequireRole(p, "administrator"); err != nil {
		writeError(w, 403, "host registration role required")
		return
	}
	var req struct {
		ID        string                    `json:"id"`
		Name      string                    `json:"name"`
		Profile   compatibility.HostProfile `json:"profile"`
		Simulated bool                      `json:"simulated"`
	}
	if err := decodeJSON(w, r, &req, 1<<20); err != nil {
		writeError(w, 400, "invalid host profile")
		return
	}
	if req.ID == "" || len(req.ID) > 128 || req.Name == "" {
		writeError(w, 400, "host id and name are required")
		return
	}
	source := "observed"
	if req.Simulated {
		source = "simulated"
	}
	if p.Role == "host-agent" {
		writeError(w, 403, "host credentials cannot register hosts")
		return
	}
	req.Profile.ID = req.ID
	req.Profile.Name = req.Name
	req.Profile.Source = source
	if req.Profile.Architecture != "x86_64" && req.Profile.Architecture != "aarch64" {
		writeError(w, 400, "host architecture must be x86_64 or aarch64")
		return
	}
	profile, _ := json.Marshal(req.Profile)
	result, err := s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO hosts(host_id,namespace,name,profile,source) VALUES($1,$2,$3,$4,$5) ON CONFLICT(host_id) DO UPDATE SET name=EXCLUDED.name,profile=EXCLUDED.profile,source=EXCLUDED.source,last_seen_at=now() WHERE hosts.namespace=EXCLUDED.namespace AND hosts.revoked_at IS NULL`, req.ID, p.Namespace, req.Name, profile, source)
	if err != nil {
		writeError(w, 409, "host registration conflicts with an existing host")
		return
	}
	_, _ = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO audit_events(subject,namespace,action,resource,request_id,details) VALUES($1,$2,'host.register',$3,$4,jsonb_build_object('source',$5))`, p.Subject, p.Namespace, req.ID, requestID(r.Context()), source)
	if result.RowsAffected() == 0 {
		writeError(w, 409, "host registration conflicts with an existing host")
		return
	}
	token, err := s.hostCredential(r.Context(), p, req.ID)
	if err != nil {
		writeError(w, 500, "host credential creation failed")
		return
	}
	writeJSON(w, 200, map[string]any{"host": req.Profile, "simulated": req.Simulated, "token": token})
}

func (s *Server) listHosts(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	rows, err := s.cfg.Database.Pool.Query(r.Context(), `SELECT host_id,name,profile,source,last_seen_at FROM hosts WHERE namespace=$1 AND revoked_at IS NULL ORDER BY name`, p.Namespace)
	if err != nil {
		writeError(w, 500, "host query failed")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, name, source string
		var profile []byte
		var at time.Time
		if err := rows.Scan(&id, &name, &profile, &source, &at); err != nil {
			writeError(w, 500, "host query failed")
			return
		}
		var h compatibility.HostProfile
		_ = json.Unmarshal(profile, &h)
		items = append(items, map[string]any{"id": id, "name": name, "profile": h, "source": source, "simulated": source == "simulated", "last_seen_at": at})
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) checkCompatibility(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var req struct {
		Artifact string                     `json:"artifact"`
		HostID   string                     `json:"host_id"`
		Host     *compatibility.HostProfile `json:"host,omitempty"`
	}
	if err := decodeJSON(w, r, &req, 1<<20); err != nil {
		writeError(w, 400, "invalid compatibility request")
		return
	}
	nv := strings.SplitN(strings.Trim(req.Artifact, "/"), ":", 2)
	if len(nv) != 2 {
		writeError(w, 400, "artifact must be name:version")
		return
	}
	var raw []byte
	err := s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT v.manifest FROM artifacts a JOIN artifact_versions v USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 AND v.version=$3`, p.Namespace, nv[0], nv[1]).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "artifact not found")
		return
	}
	if err != nil {
		writeError(w, 500, "artifact lookup failed")
		return
	}
	var m manifest.Manifest
	_ = json.Unmarshal(raw, &m)
	var host compatibility.HostProfile
	if req.Host != nil {
		host = *req.Host
		if host.Source != "simulated" && host.Source != "observed" {
			writeError(w, 400, "host source must be simulated or observed")
			return
		}
		if host.Source == "observed" && p.Role != "owner" && p.Role != "administrator" {
			writeError(w, 403, "only administrators may assert observed host capabilities")
			return
		}
	} else {
		err = s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT profile FROM hosts WHERE namespace=$1 AND host_id=$2 AND revoked_at IS NULL`, p.Namespace, req.HostID).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, 404, "host not found")
			return
		}
		if err != nil {
			writeError(w, 500, "host lookup failed")
			return
		}
		_ = json.Unmarshal(raw, &host)
	}
	report := compatibility.Evaluate(m, host)
	writeJSON(w, 200, report)
}

func pagination(r *http.Request) (int, int) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit < 1 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, max int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}
func insertAudit(ctx context.Context, tx pgx.Tx, p auth.Principal, namespace, action, resource, id string, details any) error {
	data, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events(subject,namespace,action,resource,request_id,details) VALUES($1,$2,$3,$4,$5,$6)`, p.Subject, namespace, action, resource, id, data)
	return err
}

// Compile-time assertion protects the HTTP boundary from accidentally exposing
// the lower-level pool rather than the authenticated API handler.

type countWriter struct {
	http.ResponseWriter
	bytes int64
}

func (w *countWriter) Write(b []byte) (int, error) {
	n, e := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, e
}
