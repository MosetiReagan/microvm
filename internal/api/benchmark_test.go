package api

import (
	"bytes"
	"context"
	"github.com/microvm-registry/microvm-registry/internal/database"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/storage"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func BenchmarkMetadataList(b *testing.B) {
	url := os.Getenv("MVR_TEST_DATABASE_URL")
	if url == "" {
		b.Skip("benchmark requires real PostgreSQL via scripts/test-db.sh")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, url)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	token := "benchmark-token-123456789012345678901234567890"
	if err = db.EnsureBootstrapToken(ctx, token); err != nil {
		b.Fatal(err)
	}
	store, _ := storage.NewFilesystem(b.TempDir())
	data := []byte("metadata-benchmark-object")
	digest := manifest.DigestBytes(data)
	if _, err = store.Put(ctx, bytes.NewReader(data), int64(len(data)), digest); err != nil {
		b.Fatal(err)
	}
	_, err = db.Pool.Exec(ctx, `INSERT INTO artifacts(namespace,name) VALUES('local','benchmark') ON CONFLICT DO NOTHING; INSERT INTO artifact_versions(artifact_id,version,manifest,manifest_digest,published_by) SELECT a.artifact_id,'bench-'||n,'{}'::jsonb,'metadata-only-fixture','benchmark' FROM artifacts a CROSS JOIN generate_series(1,1000) n WHERE namespace='local' AND name='benchmark' ON CONFLICT DO NOTHING`)
	if err != nil {
		b.Fatal(err)
	}
	_, err = db.Pool.Exec(ctx, `INSERT INTO storage_objects(digest,size_bytes) VALUES($1,$2) ON CONFLICT DO NOTHING`, digest, len(data))
	if err != nil {
		b.Fatal(err)
	}
	_, err = db.Pool.Exec(ctx, `INSERT INTO artifact_resources(version_id,resource_name,role,path,digest,size_bytes) SELECT v.version_id,'root','rootfs','rootfs',$1,$2 FROM artifact_versions v JOIN artifacts a USING(artifact_id) WHERE a.name='benchmark' ON CONFLICT DO NOTHING`, digest, len(data))
	if err != nil {
		b.Fatal(err)
	}
	s := New(Config{Database: db, Storage: store})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, _ := http.NewRequest("GET", srv.URL+"/api/v1/artifacts?limit=50", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			b.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			b.Fatal(res.StatusCode)
		}
	}
}
