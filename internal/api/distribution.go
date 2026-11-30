package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/microvm-registry/microvm-registry/internal/auth"
	"github.com/microvm-registry/microvm-registry/internal/compatibility"
)

func (s *Server) distributionRoutes() {
	s.mux.HandleFunc("GET /api/v1/hosts/{id}", s.hostByID)
	s.mux.HandleFunc("DELETE /api/v1/hosts/{id}", s.hostByID)
	s.mux.HandleFunc("POST /api/v1/hosts/{id}/heartbeat", s.heartbeat)
	s.mux.HandleFunc("POST /api/v1/hosts/{id}/claim", s.claim)
	s.mux.HandleFunc("GET /api/v1/cache", s.cache)
	s.mux.HandleFunc("GET /api/v1/cache/{id}", s.cache)
	s.mux.HandleFunc("DELETE /api/v1/cache/{id}", s.cache)
	s.mux.HandleFunc("GET /api/v1/transfers", s.transfers)
	s.mux.HandleFunc("POST /api/v1/transfers", s.transfers)
	s.mux.HandleFunc("GET /api/v1/transfers/{id}", s.transfers)
	s.mux.HandleFunc("PATCH /api/v1/transfers/{id}", s.transfers)
	s.mux.HandleFunc("DELETE /api/v1/transfers/{id}", s.transfers)
	s.mux.HandleFunc("GET /api/v1/replication", s.replication)
	s.mux.HandleFunc("POST /api/v1/replication", s.replication)
	s.mux.HandleFunc("GET /api/v1/replication/{id}", s.replication)
	s.mux.HandleFunc("DELETE /api/v1/replication/{id}", s.replication)
	s.mux.HandleFunc("GET /api/v1/replication-targets", s.replicationTargets)
}
func (s *Server) hostCredential(ctx context.Context, p auth.Principal, id string) (string, error) {
	return s.issueToken(ctx, "host:"+id, p.Namespace, "host-agent", id, time.Now().Add(90*24*time.Hour))
}
func hostAllowed(w http.ResponseWriter, r *http.Request, id string) bool {
	p := principal(r)
	if p.Role != "host-agent" || p.HostID == "" || p.HostID != id {
		writeError(w, 403, "credential for this host required")
		return false
	}
	return true
}
func (s *Server) hostByID(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id := r.PathValue("id")
	if r.Method == "GET" {
		s.queryJSON(w, r, `SELECT jsonb_build_object('id',host_id,'name',name,'profile',profile,'source',source,'simulated',source='simulated','cache',cache,'agent_version',agent_version,'last_seen_at',last_seen_at,'revoked_at',revoked_at) FROM hosts WHERE namespace=$1 AND host_id=$2`, p.Namespace, id)
		return
	}
	if !admin(w, r) {
		return
	}
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	res, err := tx.Exec(r.Context(), `UPDATE hosts SET revoked_at=now() WHERE namespace=$1 AND host_id=$2`, p.Namespace, id)
	if err != nil || res.RowsAffected() == 0 {
		writeError(w, 404, "host not found")
		return
	}
	_, err = tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at=now() WHERE namespace=$1 AND host_id=$2`, p.Namespace, id)
	if err == nil {
		_, err = tx.Exec(r.Context(), `UPDATE transfers SET status='cancelled',updated_at=now() WHERE namespace=$1 AND host_id=$2 AND status IN ('queued','running')`, p.Namespace, id)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, 500, "host revocation failed")
		return
	}
	s.audit(r, "host.revoke", id)
	w.WriteHeader(204)
}
func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !hostAllowed(w, r, id) {
		return
	}
	var req struct {
		Profile      compatibility.HostProfile `json:"profile"`
		Cache        json.RawMessage           `json:"cache"`
		AgentVersion string                    `json:"agent_version"`
	}
	if decodeJSON(w, r, &req, 1<<20) != nil || req.Profile.ID != id {
		writeError(w, 400, "invalid heartbeat")
		return
	}
	if len(req.Cache) == 0 {
		req.Cache = json.RawMessage(`{}`)
	}
	var cacheFields map[string]json.RawMessage
	if json.Unmarshal(req.Cache, &cacheFields) != nil || cacheFields == nil {
		writeError(w, 400, "cache must be an object")
		return
	}
	for _, key := range []string{"bytes", "objects", "quota_bytes", "hits", "misses"} {
		if value, ok := cacheFields[key]; ok {
			var n int64
			if json.Unmarshal(value, &n) != nil || n < 0 {
				writeError(w, 400, "cache counts must be nonnegative integers")
				return
			}
		}
	}
	delete(cacheFields, "prune_requested")
	req.Cache, _ = json.Marshal(cacheFields)
	raw, _ := json.Marshal(req.Profile)
	res, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE hosts SET profile=$1,cache=$2::jsonb || CASE WHEN cache->'prune_requested'='true'::jsonb THEN '{"prune_requested":true}'::jsonb ELSE '{}'::jsonb END,agent_version=$3,last_seen_at=now() WHERE host_id=$4 AND namespace=$5 AND revoked_at IS NULL AND source=$6`, raw, []byte(req.Cache), req.AgentVersion, id, principal(r).Namespace, req.Profile.Source)
	if err != nil || res.RowsAffected() == 0 {
		writeError(w, 409, "host missing, revoked, or source changed")
		return
	}
	writeJSON(w, 200, map[string]any{"status": "reported", "source": req.Profile.Source, "execution_verified": false})
}
func (s *Server) cache(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id := r.PathValue("id")
	if r.Method == "DELETE" {
		if !admin(w, r) {
			return
		}
		res, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE hosts SET cache=jsonb_set(cache,'{prune_requested}','true') WHERE namespace=$1 AND host_id=$2 AND revoked_at IS NULL`, p.Namespace, id)
		if err != nil || res.RowsAffected() == 0 {
			writeError(w, 404, "host not found")
			return
		}
		s.audit(r, "cache.prune.request", id)
		writeJSON(w, 202, map[string]string{"status": "requested"})
		return
	}
	s.queryJSON(w, r, `SELECT jsonb_build_object('host_id',host_id,'source',source,'cache',cache,'last_seen_at',last_seen_at) FROM hosts WHERE namespace=$1 AND ($2='' OR host_id=$2) AND revoked_at IS NULL`, p.Namespace, id)
}
func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !hostAllowed(w, r, id) {
		return
	}
	p := principal(r)
	tx, err := s.cfg.Database.Pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var revoked bool
	var prune bool
	err = tx.QueryRow(r.Context(), `SELECT revoked_at IS NOT NULL,COALESCE((cache->>'prune_requested')::boolean,false) FROM hosts WHERE namespace=$1 AND host_id=$2 FOR UPDATE`, p.Namespace, id).Scan(&revoked, &prune)
	if err != nil || revoked {
		writeError(w, 403, "host revoked")
		return
	}
	if prune {
		_, err = tx.Exec(r.Context(), `UPDATE hosts SET cache=cache-'prune_requested' WHERE host_id=$1`, id)
		if err != nil {
			writeError(w, 500, "cache request failed")
			return
		}
	}
	var job, name, version string
	var simulated bool
	lease := randomID()
	err = tx.QueryRow(r.Context(), `UPDATE transfers SET status='running',attempts=attempts+1,lease_until=now()+interval '30 minutes',lease_id=$3,updated_at=now() WHERE transfer_id=(SELECT transfer_id FROM transfers WHERE host_id=$1 AND namespace=$2 AND attempts<5 AND (status='queued' OR status='running' AND lease_until<now() OR status='failed' AND updated_at<now()-interval '10 seconds') ORDER BY priority DESC,created_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING transfer_id,artifact_name,artifact_version,simulated`, id, p.Namespace, lease).Scan(&job, &name, &version, &simulated)
	if err != nil && err != pgx.ErrNoRows {
		writeError(w, 500, "queue claim failed")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "queue claim failed")
		return
	}
	var item any
	if job != "" {
		item = map[string]any{"id": job, "artifact": name + ":" + version, "namespace": p.Namespace, "simulated": simulated, "lease_id": lease}
	}
	writeJSON(w, 200, map[string]any{"job": item, "prune_cache": prune})
}
func (s *Server) transfers(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id := r.PathValue("id")
	if r.Method == "GET" {
		limit, offset := pagination(r)
		s.queryJSON(w, r, `SELECT jsonb_build_object('id',transfer_id,'host_id',host_id,'artifact',artifact_name||':'||artifact_version,'status',status,'simulated',simulated,'bytes_done',bytes_done,'attempts',attempts,'error',error,'created_at',created_at,'updated_at',updated_at) FROM transfers WHERE namespace=$1 AND ($2='' OR transfer_id=$2) AND ($3='' OR host_id=$3) ORDER BY priority DESC,created_at DESC LIMIT $4 OFFSET $5`, p.Namespace, id, p.HostID, limit, offset)
		return
	}
	if r.Method == "POST" {
		if auth.RequireRole(p, "publisher", "administrator") != nil {
			writeError(w, 403, "publisher role required")
			return
		}
		var req struct {
			HostID   string `json:"host_id"`
			Artifact string `json:"artifact"`
			Priority int    `json:"priority"`
		}
		if decodeJSON(w, r, &req, 8192) != nil {
			writeError(w, 400, "invalid transfer request")
			return
		}
		nv := strings.SplitN(req.Artifact, ":", 2)
		if len(nv) != 2 {
			writeError(w, 400, "name:version required")
			return
		}
		m, _, err := s.artifactManifest(r.Context(), p.Namespace, nv[0], nv[1])
		if err != nil {
			writeError(w, 404, "artifact not found")
			return
		}
		var raw []byte
		err = s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT profile FROM hosts WHERE namespace=$1 AND host_id=$2 AND revoked_at IS NULL`, p.Namespace, req.HostID).Scan(&raw)
		if err != nil {
			writeError(w, 404, "host not found")
			return
		}
		var h compatibility.HostProfile
		_ = json.Unmarshal(raw, &h)
		report := compatibility.Evaluate(m, h)
		if report.Status != "COMPATIBLE" && report.Status != "COMPATIBLE_WITH_WARNINGS" {
			writeJSON(w, 422, map[string]any{"error": map[string]string{"message": "compatibility policy rejected transfer"}, "report": report})
			return
		}
		id = randomID()
		_, err = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO transfers(transfer_id,namespace,host_id,artifact_name,artifact_version,status,simulated,priority) VALUES($1,$2,$3,$4,$5,'queued',$6,$7)`, id, p.Namespace, req.HostID, nv[0], nv[1], h.Source == "simulated", req.Priority)
		if err != nil {
			writeError(w, 500, "transfer creation failed")
			return
		}
		s.audit(r, "transfer.create", id)
		writeJSON(w, 201, map[string]any{"id": id, "status": "queued", "simulated": h.Source == "simulated"})
		return
	}
	if r.Method == "DELETE" {
		if !admin(w, r) {
			return
		}
		res, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE transfers SET status='cancelled',updated_at=now() WHERE namespace=$1 AND transfer_id=$2 AND status IN ('queued','running','failed')`, p.Namespace, id)
		if err != nil || res.RowsAffected() == 0 {
			writeError(w, 409, "transfer cannot be cancelled")
			return
		}
		s.audit(r, "transfer.cancel", id)
		w.WriteHeader(204)
		return
	}
	if p.Role != "host-agent" || p.HostID == "" {
		writeError(w, 403, "host credential required")
		return
	}
	var req struct {
		Status string `json:"status"`
		Bytes  int64  `json:"bytes_done"`
		Error  string `json:"error"`
		Lease  string `json:"lease_id"`
	}
	if decodeJSON(w, r, &req, 8192) != nil || req.Bytes < 0 || (req.Status != "running" && req.Status != "complete" && req.Status != "failed") {
		writeError(w, 400, "invalid progress update")
		return
	}
	res, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE transfers SET status=$1,bytes_done=GREATEST(bytes_done,$2),error=$3,lease_until=now()+interval '30 minutes',updated_at=now() WHERE namespace=$4 AND transfer_id=$5 AND host_id=$6 AND lease_id=$7 AND status='running' AND lease_until>now()`, req.Status, req.Bytes, req.Error, p.Namespace, id, p.HostID, req.Lease)
	if err != nil || res.RowsAffected() == 0 {
		writeError(w, 409, "transfer lease expired or cancelled")
		return
	}
	if req.Status != "running" {
		s.audit(r, "transfer."+req.Status, id)
	}
	w.WriteHeader(204)
}
func (s *Server) replicationTargets(w http.ResponseWriter, r *http.Request) {
	items := []map[string]string{}
	for id, path := range s.cfg.ReplicationTargets {
		kind := "filesystem"
		if strings.HasPrefix(path, "s3config:") {
			kind = "s3-compatible"
		}
		items = append(items, map[string]string{"id": id, "type": kind})
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *Server) replication(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id := r.PathValue("id")
	if r.Method == "GET" {
		limit, offset := pagination(r)
		s.queryJSON(w, r, `SELECT jsonb_build_object('id',job_id,'artifact',artifact_name||':'||artifact_version,'target',target,'status',status,'bytes_done',bytes_done,'attempts',attempts,'error',error,'created_at',created_at,'updated_at',updated_at) FROM replication_jobs WHERE namespace=$1 AND ($2='' OR job_id=$2) ORDER BY created_at DESC LIMIT $3 OFFSET $4`, p.Namespace, id, limit, offset)
		return
	}
	if !admin(w, r) {
		return
	}
	if r.Method == "DELETE" {
		res, err := s.cfg.Database.Pool.Exec(r.Context(), `UPDATE replication_jobs SET status='cancelled',updated_at=now() WHERE namespace=$1 AND job_id=$2 AND status IN ('queued','running','failed')`, p.Namespace, id)
		if err != nil || res.RowsAffected() == 0 {
			writeError(w, 409, "replication cannot be cancelled")
			return
		}
		s.audit(r, "replication.cancel", id)
		w.WriteHeader(204)
		return
	}
	var req struct{ Artifact, Target string }
	if decodeJSON(w, r, &req, 8192) != nil {
		writeError(w, 400, "invalid replication request")
		return
	}
	if _, ok := s.cfg.ReplicationTargets[req.Target]; !ok {
		writeError(w, 400, "target must be configured by operator")
		return
	}
	nv := strings.SplitN(req.Artifact, ":", 2)
	if len(nv) != 2 {
		writeError(w, 400, "name:version required")
		return
	}
	if _, _, err := s.artifactManifest(r.Context(), p.Namespace, nv[0], nv[1]); err != nil {
		writeError(w, 404, "artifact not found")
		return
	}
	id = randomID()
	_, err := s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO replication_jobs(job_id,namespace,artifact_name,artifact_version,target) VALUES($1,$2,$3,$4,$5)`, id, p.Namespace, nv[0], nv[1], req.Target)
	if err != nil {
		writeError(w, 500, "replication creation failed")
		return
	}
	s.audit(r, "replication.create", id)
	writeJSON(w, 201, map[string]string{"id": id, "status": "queued"})
}
