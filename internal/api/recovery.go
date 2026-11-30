package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *Server) enforceHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		if p.Role == "host-agent" {
			path := r.URL.Path
			allowed := false
			if p.HostID != "" {
				switch r.Method {
				case "GET":
					allowed = path == "/api/v1/me" || path == "/api/v1/publishers" || strings.HasPrefix(path, "/api/v1/objects/") || strings.HasPrefix(path, "/api/v1/artifacts/") || strings.HasPrefix(path, "/api/v1/transfers") || path == "/api/v1/hosts/"+p.HostID || path == "/api/v1/cache/"+p.HostID
				case "POST":
					allowed = path == "/api/v1/hosts/"+p.HostID+"/claim" || path == "/api/v1/hosts/"+p.HostID+"/heartbeat"
				case "PATCH":
					allowed = strings.HasPrefix(path, "/api/v1/transfers/")
				}
			}
			if !allowed {
				writeError(w, 403, "host credential cannot perform this operation")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	dbErr := s.cfg.Database.Pool.Ping(ctx)
	var referenced, expired, stale int64
	_ = s.cfg.Database.Pool.QueryRow(ctx, `SELECT count(DISTINCT digest) FROM artifact_resources`).Scan(&referenced)
	_ = s.cfg.Database.Pool.QueryRow(ctx, `SELECT count(*) FROM upload_sessions WHERE status='uploading' AND expires_at<now()`).Scan(&expired)
	_ = s.cfg.Database.Pool.QueryRow(ctx, `SELECT count(*) FROM replication_jobs WHERE status='running' AND lease_until<now()`).Scan(&stale)
	test, err := os.CreateTemp(filepath.Join(s.cfg.Storage.Root(), "staging"), "diagnostic-")
	writable := err == nil
	if test != nil {
		test.Close()
		os.Remove(test.Name())
	}
	writeJSON(w, 200, map[string]any{"database_available": dbErr == nil, "storage_writable": writable, "referenced_objects": referenced, "expired_uploads": expired, "stale_replication_leases": stale, "recovery": "expired uploads are cancelled; stale jobs are retried by durable workers; use verified GC for orphaned objects", "execution_verified": false})
}
func (s *Server) recover(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	p := principal(r)
	if p.Subject != "bootstrap" || p.Role != "owner" {
		writeError(w, 403, "bootstrap owner required for global recovery")
		return
	}
	s.expireUploads(r.Context())
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(734508120)`); err != nil {
		writeError(w, 500, "recovery lock failed")
		return
	}
	entries, err := os.ReadDir(filepath.Join(s.cfg.Storage.Root(), "staging"))
	if err != nil {
		writeError(w, 500, "staging unavailable")
		return
	}
	removed := 0
	for _, e := range entries {
		st, err := e.Info()
		if err != nil {
			writeError(w, 500, "staging inspection failed")
			return
		}
		if !e.IsDir() && time.Since(st.ModTime()) > 24*time.Hour {
			if err := os.Remove(filepath.Join(s.cfg.Storage.Root(), "staging", e.Name())); err != nil {
				writeError(w, 500, "staging cleanup failed")
				return
			}
			removed++
		}
	}
	if err := insertAudit(r.Context(), tx, p, p.Namespace, "storage.recover", "staging", requestID(r.Context()), map[string]any{"removed_files": removed}); err != nil {
		writeError(w, 500, "recovery audit failed")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "recovery commit failed")
		return
	}
	writeJSON(w, 200, map[string]any{"removed_staging_files": removed, "status": "reconciled", "note": fmt.Sprintf("jobs retain bounded retry leases; %d old staging files removed", removed)})
}
