package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/microvm-registry/microvm-registry/internal/storage"
)

// RunBackground owns durable replication and upload-expiration cleanup. Multiple
// workers coordinate through PostgreSQL leases, never an in-memory queue.
func (s *Server) RunBackground(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if err := s.ProcessReplication(ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.cfg.Logger.Error("replication attempt failed", "error", err)
		}
		s.expireUploads(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) expireUploads(ctx context.Context) {
	rows, err := s.cfg.Database.Pool.Query(ctx, `UPDATE upload_sessions SET status='cancelled' WHERE status='uploading' AND expires_at<now() RETURNING upload_id`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			os.Remove(filepath.Join(s.cfg.Storage.Root(), "uploads", id))
		}
	}
}
func (s *Server) ProcessReplication(ctx context.Context) error {
	var id, ns, name, version, target string
	var attempt int
	err := s.cfg.Database.Pool.QueryRow(ctx, `UPDATE replication_jobs SET status='running',attempts=attempts+1,lease_until=now()+interval '31 minutes',updated_at=now() WHERE job_id=(SELECT job_id FROM replication_jobs WHERE attempts<5 AND (status='queued' OR status='running' AND lease_until<now() OR status='failed' AND updated_at<now()-interval '10 seconds') ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING job_id,namespace,artifact_name,artifact_version,target,attempts`).Scan(&id, &ns, &name, &version, &target, &attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	jobCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				var running bool
				if err := s.cfg.Database.Pool.QueryRow(jobCtx, `SELECT status='running' AND attempts=$2 FROM replication_jobs WHERE job_id=$1`, id, attempt).Scan(&running); err != nil || !running {
					cancel()
					return
				}
			}
		}
	}()
	bytesDone, copyErr := s.replicate(jobCtx, ns, name, version, target)
	status, msg := "complete", ""
	if copyErr != nil {
		status = "failed"
		msg = copyErr.Error()
	}
	// Use a bounded independent context to persist interrupted attempts at shutdown.
	finish, cancelFinish := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelFinish()
	res, err := s.cfg.Database.Pool.Exec(finish, `UPDATE replication_jobs SET status=$1,error=$2,bytes_done=$3,updated_at=now() WHERE job_id=$4 AND attempts=$5 AND status='running'`, status, msg, bytesDone, id, attempt)
	if err != nil {
		return err
	}
	if res.RowsAffected() > 0 {
		_, err = s.cfg.Database.Pool.Exec(finish, `INSERT INTO audit_events(subject,namespace,action,resource,request_id,details) VALUES('worker',$1,$2,$3,$4,jsonb_build_object('attempt',$5::int,'bytes',$6::bigint))`, ns, "replication."+status, id, id, attempt, bytesDone)
	}
	if copyErr != nil {
		return copyErr
	}
	return err
}
func (s *Server) replicate(ctx context.Context, ns, name, version, target string) (int64, error) {
	dest, ok := s.cfg.ReplicationTargets[target]
	if !ok {
		return 0, errors.New("replication target is no longer configured")
	}
	tx, err := s.cfg.Database.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(734508120)`); err != nil {
		return 0, err
	}
	m, sig, err := s.artifactManifest(ctx, ns, name, version)
	if err != nil {
		return 0, err
	}
	metadata, err := json.Marshal(map[string]any{"manifest": m, "signature": json.RawMessage(sigOrNull(sig)), "format": "microvm-replica-v1"})
	if err != nil {
		return 0, err
	}
	var local *storage.Filesystem
	var remote *storage.S3
	if strings.HasPrefix(dest, "s3config:") {
		b, e := os.ReadFile(strings.TrimPrefix(dest, "s3config:"))
		if e != nil {
			return 0, e
		}
		var cfg storage.S3Config
		if e = json.Unmarshal(b, &cfg); e != nil {
			return 0, e
		}
		remote, err = storage.NewS3(ctx, cfg)
	} else {
		local, err = storage.NewFilesystem(dest)
	}
	if err != nil {
		return 0, err
	}
	var total int64
	for _, res := range m.Resources {
		if err := s.cfg.Storage.Verify(res.Digest, res.Size); err != nil {
			return total, err
		}
		f, err := s.cfg.Storage.Open(res.Digest)
		if err != nil {
			return total, err
		}
		if remote != nil {
			sum := strings.TrimPrefix(res.Digest, "sha256:")
			err = remote.Put(ctx, "objects/sha256/"+sum[:2]+"/"+sum, f, res.Size, res.Digest)
		} else {
			_, err = local.Put(ctx, f, res.Size, res.Digest)
			if err == nil {
				err = local.Verify(res.Digest, res.Size)
			}
		}
		f.Close()
		if err != nil {
			return total, err
		}
		total += res.Size
	}
	key := filepath.ToSlash(filepath.Join("manifests", ns, name, version+".json"))
	if remote != nil {
		err = remote.PutBytes(ctx, key, metadata)
	} else {
		path := filepath.Join(local.Root(), filepath.FromSlash(key))
		err = os.MkdirAll(filepath.Dir(path), 0700)
		if err == nil {
			err = atomicMetadata(path, metadata)
		}
	}
	if err != nil {
		return total, err
	}
	return total, tx.Commit(ctx)
}
func sigOrNull(b []byte) []byte {
	if len(b) == 0 {
		return []byte("null")
	}
	return b
}
func atomicMetadata(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".replica-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
		old, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if !bytes.Equal(old, data) {
			return fmt.Errorf("replica version is immutable")
		}
		return nil
	}
	if err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
