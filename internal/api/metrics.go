package api

import (
	"fmt"
	"net/http"
)

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, `# TYPE microvm_registry_http_requests_total counter
microvm_registry_http_requests_total %d
microvm_registry_http_errors_total %d
microvm_registry_active_requests %d
microvm_registry_http_duration_seconds_sum %f
microvm_registry_http_duration_seconds_count %d
microvm_registry_upload_bytes_total %d
microvm_registry_download_bytes_total %d
microvm_registry_verification_failures_total %d
microvm_registry_gc_deleted_objects_total %d
`, s.requests.Load(), s.requestErrors.Load(), s.active.Load(), float64(s.latencyMicros.Load())/1e6, s.requests.Load(), s.uploaded.Load(), s.downloaded.Load(), s.verificationFailures.Load(), s.gcDeleted.Load())
	var physical, logical, failed, active, quarantine, lag, hosts, hits, misses int64
	db := s.cfg.Database.Pool
	ns := principal(r).Namespace
	_ = db.QueryRow(r.Context(), `SELECT COALESCE(sum(size),0) FROM (SELECT ar.digest,max(ar.size_bytes) AS size FROM artifact_resources ar JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1 GROUP BY ar.digest) objects`, ns).Scan(&physical)
	_ = db.QueryRow(r.Context(), `SELECT COALESCE(sum(ar.size_bytes),0) FROM artifact_resources ar JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1`, ns).Scan(&logical)
	_ = db.QueryRow(r.Context(), `SELECT count(*) FILTER(WHERE status='failed'),count(*) FILTER(WHERE status='running') FROM transfers WHERE namespace=$1`, ns).Scan(&failed, &active)
	_ = db.QueryRow(r.Context(), `SELECT count(*) FROM quarantines WHERE namespace=$1`, ns).Scan(&quarantine)
	_ = db.QueryRow(r.Context(), `SELECT COALESCE(extract(epoch FROM now()-min(created_at)),0)::bigint FROM replication_jobs WHERE namespace=$1 AND status IN ('queued','running')`, ns).Scan(&lag)
	_ = db.QueryRow(r.Context(), `SELECT count(*) FILTER(WHERE last_seen_at>now()-interval '2 minutes'),COALESCE(sum((cache->>'hits')::bigint),0),COALESCE(sum((cache->>'misses')::bigint),0) FROM hosts WHERE namespace=$1 AND revoked_at IS NULL`, ns).Scan(&hosts, &hits, &misses)
	fmt.Fprintf(w, "microvm_registry_storage_physical_bytes %d\nmicrovm_registry_storage_logical_bytes %d\nmicrovm_registry_failed_transfers %d\nmicrovm_registry_active_transfers %d\nmicrovm_registry_quarantined_artifacts %d\nmicrovm_registry_replication_lag_seconds %d\nmicrovm_registry_deduplication_saved_bytes %d\n", physical, logical, failed, active, quarantine, lag, max(logical-physical, 0))
	rows, err := db.Query(r.Context(), `SELECT source,count(*) FILTER(WHERE last_seen_at>now()-interval '2 minutes'),COALESCE(sum((cache->>'hits')::bigint),0),COALESCE(sum((cache->>'misses')::bigint),0) FROM hosts WHERE namespace=$1 AND revoked_at IS NULL GROUP BY source`, ns)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var source string
			var healthy, hits, misses int64
			if rows.Scan(&source, &healthy, &hits, &misses) == nil {
				fmt.Fprintf(w, "microvm_registry_healthy_hosts{source=%q} %d\nmicrovm_registry_cache_hits{source=%q} %d\nmicrovm_registry_cache_misses{source=%q} %d\n", source, healthy, source, hits, source, misses)
			}
		}
	}

}
