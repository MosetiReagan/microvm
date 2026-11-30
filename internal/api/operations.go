package api

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/microvm-registry/microvm-registry/internal/auth"
	"github.com/microvm-registry/microvm-registry/internal/database"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/signing"
	"github.com/microvm-registry/microvm-registry/internal/storage"
	"golang.org/x/crypto/bcrypt"
)

// Scanner integrates a separately managed scanner. It never executes artifacts.
type Scanner interface {
	Scan(context.Context, manifest.Manifest, storage.Store) error
}
type loginWindow struct {
	start time.Time
	count int
}

var slug = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

func (s *Server) routes() {
	s.mux.HandleFunc("POST /api/v1/login", s.login)
	s.mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		writeJSON(w, 200, map[string]string{"subject": p.Subject, "namespace": p.Namespace, "role": p.Role, "host_id": p.HostID})
	})
	s.mux.HandleFunc("GET /api/v1/status", s.storageStatus)
	s.mux.HandleFunc("GET /api/v1/tokens", s.tokens)
	s.mux.HandleFunc("DELETE /api/v1/tokens/{id}", s.tokens)
	s.mux.HandleFunc("GET /api/v1/organizations", s.organizations)
	s.mux.HandleFunc("POST /api/v1/organizations", s.organizations)
	s.mux.HandleFunc("GET /api/v1/namespaces", s.namespaces)
	s.mux.HandleFunc("POST /api/v1/namespaces", s.namespaces)
	s.mux.HandleFunc("GET /api/v1/users", s.users)
	s.mux.HandleFunc("POST /api/v1/users", s.users)
	s.mux.HandleFunc("GET /api/v1/publishers", s.publishers)
	s.mux.HandleFunc("POST /api/v1/publishers", s.publishers)
	s.mux.HandleFunc("DELETE /api/v1/publishers/{id}", s.publishers)
	s.mux.HandleFunc("GET /api/v1/settings", s.settings)
	s.mux.HandleFunc("PUT /api/v1/settings", s.settings)
	s.mux.HandleFunc("GET /api/v1/retention", s.retention)
	s.mux.HandleFunc("PUT /api/v1/retention", s.retention)
	s.mux.HandleFunc("POST /api/v1/retention/run", s.retention)
	s.mux.HandleFunc("POST /api/v1/gc", s.gc)
	s.mux.HandleFunc("GET /api/v1/quarantine", s.quarantines)
	s.mux.HandleFunc("POST /api/v1/artifacts/{namespace}/{name}/{version}/verify", s.verifyArtifact)
	s.mux.HandleFunc("GET /api/v1/artifacts/{namespace}/{name}/{version}/bundle", s.exportBundle)
	s.mux.HandleFunc("PUT /api/v1/artifacts/{namespace}/{name}/{version}/tags/{tag}", s.tag)
	s.mux.HandleFunc("DELETE /api/v1/artifacts/{namespace}/{name}/{version}/tags/{tag}", s.tag)
	s.mux.HandleFunc("GET /api/v1/artifacts/{namespace}/{name}/versions", s.versions)
	s.mux.HandleFunc("POST /api/v1/artifacts/{namespace}/{name}/archive", s.archive)
	s.mux.HandleFunc("GET /api/v1/diagnostics", s.diagnostics)
	s.mux.HandleFunc("POST /api/v1/recover", s.recover)
	s.contractRoutes()
	s.provenanceRoutes()
	s.uploadRoutes()
	s.distributionRoutes()
	if s.cfg.WebDir != "" {
		s.mux.Handle("/", http.FileServer(http.Dir(s.cfg.WebDir)))
	}
}
func (s *Server) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "HEAD" {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
				writeError(w, 403, "cross-origin mutation rejected")
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			limit := 600
			if r.URL.Path == "/api/v1/login" {
				host += "/login"
				limit = 10
			}
			s.limitMu.Lock()
			v := s.loginAttempts[host]
			now := time.Now()
			if now.Sub(v.start) > time.Minute {
				v = loginWindow{start: now}
			}
			v.count++
			s.loginAttempts[host] = v
			limited := v.count > limit
			if len(s.loginAttempts) > 10000 {
				for k, x := range s.loginAttempts {
					if now.Sub(x.start) > time.Minute {
						delete(s.loginAttempts, k)
					}
				}
			}
			s.limitMu.Unlock()
			if limited {
				w.Header().Set("Retry-After", "60")
				writeError(w, 429, "request rate limit exceeded")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func admin(w http.ResponseWriter, r *http.Request) bool {
	if auth.RequireRole(principal(r), "administrator") != nil {
		writeError(w, 403, "administrator role required")
		return false
	}
	return true
}
func (s *Server) audit(r *http.Request, action, resource string) {
	p := principal(r)
	_, err := s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO audit_events(subject,namespace,action,resource,request_id) VALUES($1,$2,$3,$4,$5)`, p.Subject, p.Namespace, action, resource, requestID(r.Context()))
	if err != nil {
		s.cfg.Logger.Error("audit failed", "error", err, "action", action)
	}
}
func (s *Server) issueToken(ctx context.Context, subject, ns, role, host string, expiry time.Time) (string, error) {
	token, err := auth.CreateToken()
	if err != nil {
		return "", err
	}
	_, err = s.cfg.Database.Pool.Exec(ctx, `INSERT INTO api_tokens(token_hash,subject,namespace,role,host_id,expires_at) VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`, database.TokenHash(token), subject, ns, role, host, expiry)
	return token, err
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct{ Username, Password, Namespace string }
	if decodeJSON(w, r, &req, 8192) != nil {
		writeError(w, 400, "invalid credentials")
		return
	}
	if req.Namespace == "" {
		req.Namespace = "local"
	}
	var hash []byte
	var role string
	err := s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT u.password_hash,m.role FROM users u JOIN memberships m USING(username) JOIN namespaces n USING(organization_id) WHERE u.username=$1 AND n.name=$2 AND NOT u.disabled`, req.Username, req.Namespace).Scan(&hash, &role)
	if err != nil {
		hash = []byte("$2a$10$7EqJtq98hPqEX7fNZaFWoO5cVNEwHyx4L.xUVI1e0GnVm.qohd7F.")
	}
	check := bcrypt.CompareHashAndPassword(hash, []byte(req.Password))
	if err != nil || check != nil {
		writeError(w, 401, "invalid credentials")
		return
	}
	token, err := s.issueToken(r.Context(), req.Username, req.Namespace, role, "", time.Now().Add(12*time.Hour))
	if err != nil {
		writeError(w, 500, "login failed")
		return
	}
	writeJSON(w, 200, map[string]any{"token": token, "namespace": req.Namespace, "role": role, "expires_in_seconds": 43200})
}
func (s *Server) organizations(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !admin(w, r) {
		return
	}
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('id',o.organization_id,'name',o.name) FROM organizations o JOIN namespaces n USING(organization_id) WHERE n.name=$1`, p.Namespace)
		return
	}
	if p.Role != "owner" {
		writeError(w, 403, "owner role required")
		return
	}
	var req struct{ ID, Name string }
	if decodeJSON(w, r, &req, 8192) != nil || !slug.MatchString(req.ID) || req.Name == "" {
		writeError(w, 400, "valid id and name required")
		return
	}
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `INSERT INTO organizations(organization_id,name) VALUES($1,$2)`, req.ID, req.Name)
	if err == nil {
		_, err = tx.Exec(r.Context(), `INSERT INTO memberships VALUES($1,$2,'owner')`, req.ID, p.Subject)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, 409, "organization exists or could not be created")
		return
	}
	s.audit(r, "organization.create", req.ID)
	writeJSON(w, 201, req)
}
func (s *Server) namespaces(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('name',n.name,'organization',n.organization_id,'quota_bytes',n.quota_bytes,'require_signatures',n.require_signatures) FROM namespaces n JOIN memberships m USING(organization_id) WHERE m.username=$1`, p.Subject)
		return
	}
	if !admin(w, r) {
		return
	}
	var req struct {
		Name         string `json:"name"`
		Organization string `json:"organization"`
		Quota        int64  `json:"quota_bytes"`
	}
	if decodeJSON(w, r, &req, 8192) != nil || !slug.MatchString(req.Name) {
		writeError(w, 400, "valid namespace name required")
		return
	}
	if req.Organization == "" {
		_ = s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT organization_id FROM namespaces WHERE name=$1`, p.Namespace).Scan(&req.Organization)
	}
	var role string
	if err := s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT role FROM memberships WHERE organization_id=$1 AND username=$2`, req.Organization, p.Subject).Scan(&role); err != nil || role != "owner" && role != "administrator" {
		writeError(w, 403, "organization administrator required")
		return
	}
	if req.Quota == 0 {
		req.Quota = 1 << 40
	}
	if req.Quota < 1 {
		writeError(w, 400, "quota must be positive")
		return
	}
	_, err := s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO namespaces(name,organization_id,quota_bytes) VALUES($1,$2,$3)`, req.Name, req.Organization, req.Quota)
	if err != nil {
		writeError(w, 409, "namespace already exists")
		return
	}
	token, err := s.issueToken(r.Context(), p.Subject, req.Name, role, "", time.Now().Add(365*24*time.Hour))
	if err != nil {
		writeError(w, 500, "credential creation failed")
		return
	}
	s.audit(r, "namespace.create", req.Name)
	writeJSON(w, 201, map[string]any{"name": req.Name, "token": token, "role": role})
}
func (s *Server) users(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	p := principal(r)
	var org string
	_ = s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT organization_id FROM namespaces WHERE name=$1`, p.Namespace).Scan(&org)
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('username',m.username,'role',m.role) FROM memberships m WHERE organization_id=$1`, org)
		return
	}
	var req struct{ Username, Password, Role string }
	if decodeJSON(w, r, &req, 8192) != nil || !slug.MatchString(req.Username) || len(req.Password) < 12 || len(req.Password) > 72 {
		writeError(w, 400, "valid username and password of 12..72 bytes required")
		return
	}
	if req.Role == "" {
		req.Role = "reader"
	}
	if req.Role != "reader" && req.Role != "publisher" && req.Role != "administrator" {
		writeError(w, 400, "unsupported role")
		return
	}
	if req.Role == "administrator" && p.Role != "owner" {
		writeError(w, 403, "owner required for administrator role")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, 400, "invalid password")
		return
	}
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `INSERT INTO users(username,password_hash) VALUES($1,$2)`, req.Username, hash)
	if err == nil {
		_, err = tx.Exec(r.Context(), `INSERT INTO memberships VALUES($1,$2,$3)`, org, req.Username, req.Role)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, 409, "user exists or creation failed")
		return
	}
	s.audit(r, "user.create", req.Username)
	writeJSON(w, 201, map[string]string{"username": req.Username, "role": req.Role})
}
func (s *Server) tokens(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	p := principal(r)
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('id',token_id,'subject',subject,'role',role,'host_id',host_id,'expires_at',expires_at,'revoked_at',revoked_at) FROM api_tokens WHERE namespace=$1 ORDER BY token_id DESC`, p.Namespace)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, 400, "invalid token id")
		return
	}
	tag, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE api_tokens SET revoked_at=now() WHERE token_id=$1 AND namespace=$2 AND ($3='owner' OR role NOT IN ('owner','administrator'))`, id, p.Namespace, p.Role)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, 404, "token not found or not permitted")
		return
	}
	s.audit(r, "token.revoke", strconv.FormatInt(id, 10))
	w.WriteHeader(204)
}
func (s *Server) publisherKeys(ctx context.Context, ns string) (map[string]ed25519.PublicKey, error) {
	keys := map[string]ed25519.PublicKey{}
	for k, v := range s.cfg.TrustedPublishers {
		keys[k] = v
	}
	rows, err := s.cfg.Database.Pool.Query(ctx, `SELECT key_id,public_key,revoked_at IS NOT NULL FROM publisher_keys WHERE namespace=$1`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, encoded string
		var revoked bool
		if err := rows.Scan(&id, &encoded, &revoked); err != nil {
			return nil, err
		}
		if revoked {
			delete(keys, id)
			continue
		}
		b, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(b) != 32 {
			return nil, errors.New("invalid stored key")
		}
		keys[id] = ed25519.PublicKey(b)
	}
	return keys, rows.Err()
}
func (s *Server) currentVerification(ctx context.Context, ns string, m manifest.Manifest, sigs []map[string]any) bool {
	keys, err := s.publisherKeys(ctx, ns)
	if err != nil {
		return false
	}
	for _, x := range sigs {
		var e signing.Envelope
		b, _ := json.Marshal(x["envelope"])
		if json.Unmarshal(b, &e) == nil && signing.Verify(m, e, keys).Verified {
			return true
		}
	}
	return false
}
func (s *Server) publishers(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('key_id',key_id,'public_key',public_key,'publisher',publisher,'revoked_at',revoked_at) FROM publisher_keys WHERE namespace=$1`, p.Namespace)
		return
	}
	if !admin(w, r) {
		return
	}
	if r.Method == "DELETE" {
		tag, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE publisher_keys SET revoked_at=now() WHERE namespace=$1 AND key_id=$2`, p.Namespace, r.PathValue("id"))
		if err != nil || tag.RowsAffected() == 0 {
			writeError(w, 404, "publisher key not found")
			return
		}
		s.audit(r, "publisher.revoke", r.PathValue("id"))
		w.WriteHeader(204)
		return
	}
	var req struct {
		PublicKey string `json:"public_key"`
		Publisher string `json:"publisher"`
	}
	if decodeJSON(w, r, &req, 8192) != nil {
		writeError(w, 400, "invalid publisher")
		return
	}
	b, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(b) != 32 || req.Publisher == "" {
		writeError(w, 400, "Ed25519 public key and publisher required")
		return
	}
	id := signing.KeyID(b)
	_, err = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO publisher_keys(namespace,key_id,public_key,publisher) VALUES($1,$2,$3,$4)`, p.Namespace, id, req.PublicKey, req.Publisher)
	if err != nil {
		writeError(w, 409, "key already exists; revoked keys cannot be reused")
		return
	}
	s.audit(r, "publisher.trust", id)
	writeJSON(w, 201, map[string]string{"key_id": id})
}
func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	p := principal(r)
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('quota_bytes',quota_bytes,'require_signatures',require_signatures) FROM namespaces WHERE name=$1`, p.Namespace)
		return
	}
	var req struct {
		Quota   int64 `json:"quota_bytes"`
		Require bool  `json:"require_signatures"`
	}
	if decodeJSON(w, r, &req, 8192) != nil || req.Quota < 1 {
		writeError(w, 400, "positive quota required")
		return
	}
	_, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE namespaces SET quota_bytes=$1,require_signatures=$2 WHERE name=$3`, req.Quota, req.Require, p.Namespace)
	if err != nil {
		writeError(w, 500, "settings update failed")
		return
	}
	s.audit(r, "settings.update", p.Namespace)
	writeJSON(w, 200, req)
}
func (s *Server) queryJSON(w http.ResponseWriter, r *http.Request, sql string, args ...any) {
	rows, err := s.cfg.Database.Pool.Query(r.Context(), sql, args...)
	if err != nil {
		s.cfg.Logger.Error("query failed", "error", err)
		writeError(w, 500, "metadata query failed")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			writeError(w, 500, "metadata decode failed")
			return
		}
		items = append(items, json.RawMessage(b))
	}
	if rows.Err() != nil {
		writeError(w, 500, "metadata query failed")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *Server) storageStatus(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	s.queryJSON(w, r, `WITH objects AS (SELECT ar.digest,max(ar.size_bytes) AS size,count(*) AS refs FROM artifact_resources ar JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 GROUP BY ar.digest) SELECT jsonb_build_object('namespace',$1::text,'objects',count(*),'physical_bytes',COALESCE(sum(size),0),'logical_bytes',COALESCE(sum(size*refs),0),'deduplication_saved_bytes',COALESCE(sum(size*(refs-1)),0),'references',COALESCE(sum(refs),0),'scope','namespace reachable objects') FROM objects`, p.Namespace)
}
func (s *Server) quarantine(r *http.Request, digest, reason string) {
	report, _ := json.Marshal(map[string]any{"manifest_digest": digest, "reason": reason, "namespace": principal(r).Namespace, "created_at": time.Now().UTC()})
	path := filepath.Join(s.cfg.Storage.Root(), "quarantine", randomID()+".json")
	_ = os.WriteFile(path, report, 0600)
	_, _ = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO quarantines(namespace,reason,manifest_digest) VALUES($1,$2,$3)`, principal(r).Namespace, reason, digest)
}
func (s *Server) quarantines(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	s.queryJSON(w, r, `SELECT jsonb_build_object('id',quarantine_id,'reason',reason,'manifest_digest',manifest_digest,'created_at',created_at) FROM quarantines WHERE namespace=$1 ORDER BY quarantine_id DESC LIMIT 200`, principal(r).Namespace)
}
func (s *Server) versions(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("namespace") != principal(r).Namespace {
		writeError(w, 404, "artifact not found")
		return
	}
	s.queryJSON(w, r, `SELECT jsonb_build_object('version',v.version,'manifest_digest',v.manifest_digest,'created_at',v.created_at,'tags',COALESCE((SELECT jsonb_agg(t.tag) FROM tags t WHERE t.artifact_id=a.artifact_id AND t.version=v.version),'[]'::jsonb)) FROM artifact_versions v JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 ORDER BY v.created_at DESC`, principal(r).Namespace, r.PathValue("name"))
}
func (s *Server) tag(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.Namespace != r.PathValue("namespace") {
		writeError(w, 404, "artifact not found")
		return
	}
	if auth.RequireRole(p, "publisher", "administrator") != nil {
		writeError(w, 403, "publisher role required")
		return
	}
	if !slug.MatchString(r.PathValue("tag")) {
		writeError(w, 400, "invalid tag")
		return
	}
	sql := `INSERT INTO tags(artifact_id,tag,version) SELECT a.artifact_id,$4,$3 FROM artifacts a JOIN artifact_versions v USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 AND v.version=$3 ON CONFLICT(artifact_id,tag) DO UPDATE SET version=EXCLUDED.version`
	if r.Method == "DELETE" {
		sql = `DELETE FROM tags t USING artifacts a WHERE t.artifact_id=a.artifact_id AND a.namespace=$1 AND a.name=$2 AND t.version=$3 AND t.tag=$4`
	}
	res, err := s.cfg.Database.Pool.Exec(r.Context(), sql, p.Namespace, r.PathValue("name"), r.PathValue("version"), r.PathValue("tag"))
	if err != nil || res.RowsAffected() == 0 {
		writeError(w, 404, "artifact or tag not found")
		return
	}
	s.audit(r, "artifact.tag", r.PathValue("name"))
	w.WriteHeader(204)
}
func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	p := principal(r)
	if p.Namespace != r.PathValue("namespace") {
		writeError(w, 404, "artifact not found")
		return
	}
	res, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE artifacts SET archived_at=now() WHERE namespace=$1 AND name=$2`, p.Namespace, r.PathValue("name"))
	if err != nil || res.RowsAffected() == 0 {
		writeError(w, 404, "artifact not found")
		return
	}
	s.audit(r, "artifact.archive", r.PathValue("name"))
	w.WriteHeader(204)
}
func (s *Server) gc(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.Role != "owner" || p.Subject != "bootstrap" {
		writeError(w, 403, "bootstrap owner required for global physical garbage collection")
		return
	}
	var req struct {
		DryRun *bool `json:"dry_run"`
		MinAge int   `json:"min_age_seconds"`
	}
	if decodeJSON(w, r, &req, 8192) != nil {
		writeError(w, 400, "invalid GC request")
		return
	}
	dry := req.DryRun == nil || *req.DryRun
	if req.MinAge < 60 {
		req.MinAge = 3600
	}
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(734508120)`); err != nil {
		writeError(w, 500, "GC lock failed")
		return
	}
	rows, err := tx.Query(r.Context(), `SELECT DISTINCT digest FROM artifact_resources`)
	if err != nil {
		writeError(w, 500, "mark failed")
		return
	}
	live := map[string]bool{}
	for rows.Next() {
		var d string
		if rows.Scan(&d) != nil {
			rows.Close()
			writeError(w, 500, "mark failed")
			return
		}
		live[d] = true
	}
	markErr := rows.Err()
	rows.Close()
	if markErr != nil {
		writeError(w, 500, "mark failed")
		return
	}
	var count, bytes int64
	err = filepath.WalkDir(filepath.Join(s.cfg.Storage.Root(), "objects", "sha256"), func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		digest := "sha256:" + d.Name()
		if _, e := hex.DecodeString(d.Name()); e != nil || len(d.Name()) != 64 {
			return fmt.Errorf("unexpected object entry")
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		if live[digest] || time.Since(st.ModTime()) < time.Duration(req.MinAge)*time.Second {
			return nil
		}
		count++
		bytes += st.Size()
		if !dry {
			if err := s.cfg.Storage.Delete(digest); err != nil {
				return err
			}
			_, err := tx.Exec(r.Context(), `DELETE FROM storage_objects WHERE digest=$1 AND NOT EXISTS(SELECT 1 FROM artifact_resources WHERE digest=$1)`, digest)
			return err
		}
		return nil
	})
	if err != nil {
		writeError(w, 500, "sweep interrupted: "+err.Error())
		return
	}
	if err = insertAudit(r.Context(), tx, p, p.Namespace, "storage.gc", "objects", requestID(r.Context()), map[string]any{"dry_run": dry, "objects": count, "bytes": bytes}); err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, 500, "GC metadata commit failed")
		return
	}
	if !dry {
		s.gcDeleted.Add(uint64(count))
	}
	writeJSON(w, 200, map[string]any{"dry_run": dry, "objects": count, "bytes": bytes, "min_age_seconds": req.MinAge})
}
func (s *Server) retention(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	p := principal(r)
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('keep_versions',keep_versions,'min_age_hours',min_age_hours,'enabled',enabled) FROM retention_policies WHERE namespace=$1`, p.Namespace)
		return
	}
	if r.Method == "PUT" {
		var req struct {
			Keep    int  `json:"keep_versions"`
			Age     int  `json:"min_age_hours"`
			Enabled bool `json:"enabled"`
		}
		if decodeJSON(w, r, &req, 8192) != nil || req.Keep < 1 || req.Age < 1 {
			writeError(w, 400, "positive keep_versions and min_age_hours required")
			return
		}
		_, err := s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO retention_policies VALUES($1,$2,$3,$4) ON CONFLICT(namespace) DO UPDATE SET keep_versions=$2,min_age_hours=$3,enabled=$4`, p.Namespace, req.Keep, req.Age, req.Enabled)
		if err != nil {
			writeError(w, 500, "retention update failed")
			return
		}
		s.audit(r, "retention.update", p.Namespace)
		writeJSON(w, 200, req)
		return
	}
	var req struct {
		DryRun *bool `json:"dry_run"`
	}
	if decodeJSON(w, r, &req, 8192) != nil {
		writeError(w, 400, "invalid retention request")
		return
	}
	dry := req.DryRun == nil || *req.DryRun
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(734508120)`)
	if err != nil {
		writeError(w, 500, "retention lock failed")
		return
	}
	rows, err := tx.Query(r.Context(), `WITH ranked AS (SELECT v.version_id,v.version,a.name,v.created_at,row_number() OVER(PARTITION BY a.artifact_id ORDER BY v.created_at DESC) AS n FROM artifact_versions v JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1) SELECT version_id,name,version FROM ranked r JOIN retention_policies p ON p.namespace=$1 WHERE p.enabled AND r.n>p.keep_versions AND r.created_at<now()-p.min_age_hours*interval '1 hour' AND NOT EXISTS(SELECT 1 FROM tags t JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 AND a.name=r.name AND t.version=r.version)`, p.Namespace)
	if err != nil {
		writeError(w, 500, "retention query failed")
		return
	}
	ids := []int64{}
	items := []string{}
	for rows.Next() {
		var id int64
		var name, v string
		if rows.Scan(&id, &name, &v) != nil {
			rows.Close()
			writeError(w, 500, "retention query failed")
			return
		}
		ids = append(ids, id)
		items = append(items, name+":"+v)
	}
	e := rows.Err()
	rows.Close()
	if e != nil {
		writeError(w, 500, "retention query failed")
		return
	}
	if !dry {
		_, err = tx.Exec(r.Context(), `DELETE FROM artifact_versions WHERE version_id=ANY($1)`, ids)
	}
	if err == nil {
		err = insertAudit(r.Context(), tx, p, p.Namespace, "retention.run", p.Namespace, requestID(r.Context()), map[string]any{"dry_run": dry, "versions": items})
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, 500, "retention transaction failed")
		return
	}
	writeJSON(w, 200, map[string]any{"dry_run": dry, "versions": items})
}
