package api

import (
	"encoding/json"
	"github.com/microvm-registry/microvm-registry/internal/auth"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/signing"
	"net/http"
)

func (s *Server) provenanceRoutes() {
	s.mux.HandleFunc("GET /api/v1/artifacts/{namespace}/{name}/{version}/provenance", s.provenance)
	s.mux.HandleFunc("POST /api/v1/artifacts/{namespace}/{name}/{version}/provenance", s.provenance)
}
func (s *Server) provenance(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.Namespace != r.PathValue("namespace") {
		writeError(w, 404, "artifact not found")
		return
	}
	m, _, err := s.artifactManifest(r.Context(), p.Namespace, r.PathValue("name"), r.PathValue("version"))
	if err != nil {
		writeError(w, 404, "artifact not found")
		return
	}
	var versionID int64
	err = s.cfg.Database.Pool.QueryRow(r.Context(), `SELECT v.version_id FROM artifact_versions v JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 AND a.name=$2 AND v.version=$3`, p.Namespace, m.Artifact.Name, m.Artifact.Version).Scan(&versionID)
	if err != nil {
		writeError(w, 404, "artifact not found")
		return
	}
	keys, err := s.publisherKeys(r.Context(), p.Namespace)
	if err != nil {
		writeError(w, 503, "trust unavailable")
		return
	}
	if r.Method == "GET" {
		rows, err := s.cfg.Database.Pool.Query(r.Context(), `SELECT envelope FROM provenance_attestations WHERE version_id=$1 ORDER BY created_at`, versionID)
		if err != nil {
			writeError(w, 500, "provenance lookup failed")
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var raw []byte
			if rows.Scan(&raw) != nil {
				writeError(w, 500, "provenance lookup failed")
				return
			}
			var e signing.Envelope
			if json.Unmarshal(raw, &e) != nil {
				writeError(w, 500, "invalid stored provenance")
				return
			}
			_, id, err := signing.VerifyPayload(e, signing.ProvenancePayloadType, keys)
			items = append(items, map[string]any{"envelope": e, "key_id": id, "currently_verified": err == nil})
		}
		if rows.Err() != nil {
			writeError(w, 500, "provenance lookup failed")
			return
		}
		writeJSON(w, 200, map[string]any{"items": items})
		return
	}
	if auth.RequireRole(p, "publisher", "administrator") != nil {
		writeError(w, 403, "publisher role required")
		return
	}
	var envelope signing.Envelope
	if decodeJSON(w, r, &envelope, 1<<20) != nil {
		writeError(w, 400, "valid DSSE envelope required")
		return
	}
	payload, id, err := signing.VerifyPayload(envelope, signing.ProvenancePayloadType, keys)
	if err != nil {
		writeError(w, 422, "trusted signature required")
		return
	}
	digest, err := signing.ManifestDigest(m)
	if err != nil || signing.ValidateStatement(payload, digest) != nil {
		writeError(w, 422, "provenance subject must match manifest digest")
		return
	}
	raw, _ := json.Marshal(envelope)
	_, err = s.cfg.Database.Pool.Exec(r.Context(), `INSERT INTO provenance_attestations(version_id,digest,envelope,key_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, versionID, manifest.DigestBytes(raw), raw, id)
	if err != nil {
		writeError(w, 500, "provenance persistence failed")
		return
	}
	s.audit(r, "provenance.publish", m.Artifact.Name+":"+m.Artifact.Version)
	writeJSON(w, 201, map[string]any{"verified": true, "manifest_digest": digest, "key_id": id})
}
