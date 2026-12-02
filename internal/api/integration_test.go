package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/microvm-registry/microvm-registry/internal/database"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/packaging"
	"github.com/microvm-registry/microvm-registry/internal/signing"
	"github.com/microvm-registry/microvm-registry/internal/storage"
)

func TestRegistryLifecycle(t *testing.T) {
	url := os.Getenv("MVR_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("real PostgreSQL integration: run scripts/test-db.sh")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx); err != nil {
		t.Fatal("idempotent migration", err)
	}
	token := "integration-owner-token-with-at-least-32-bytes"
	if db.EnsureBootstrapToken(ctx, token) != nil {
		t.Fatal("bootstrap")
	}
	store, _ := storage.NewFilesystem(t.TempDir())
	server := New(Config{Database: db, Storage: store, ReplicationTargets: map[string]string{"local": t.TempDir()}})
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	call := func(method, path, tok string, body any, want int) map[string]any {
		t.Helper()
		var rd io.Reader
		if b, ok := body.([]byte); ok {
			rd = bytes.NewReader(b)
		} else if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, httpServer.URL+path, rd)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s got %d want %d: %s", method, path, resp.StatusCode, want, b)
		}
		m := map[string]any{}
		_ = json.Unmarshal(b, &m)
		return m
	}
	call("GET", "/ready", "", nil, 200)
	call("GET", "/api/v1/artifacts", "", nil, 401)
	key, _ := signing.GenerateKey()
	call("POST", "/api/v1/publishers", token, map[string]any{"public_key": key.PublicKey, "publisher": "test-publisher"}, 201)
	content := []byte(strings.Repeat("guest disk data", 2048))
	m := manifest.Manifest{SchemaVersion: "1.0", Artifact: manifest.Artifact{Namespace: "local", Name: "guest", Version: "1.0", Type: "rootfs"}, Platform: manifest.Platform{Architecture: "x86_64", OS: "linux"}, Runtime: manifest.Runtime{Backend: "generic"}, Resources: []manifest.Resource{{Name: "rootfs", Role: "rootfs", Path: "rootfs.ext4", Digest: manifest.DigestBytes(content), Size: int64(len(content))}}}
	e, _ := signing.Sign(m, key)
	sig, _ := json.Marshal(e)
	var bundle bytes.Buffer
	if err := packaging.WriteSigned(&bundle, m, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(content)), nil }, sig); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/v1/artifacts/publish", token, bundle.Bytes(), 201)
	call("GET", "/api/v1/artifacts/local/guest/1.0", token, nil, 200)
	verify := call("POST", "/api/v1/artifacts/local/guest/1.0/verify", token, nil, 200)
	if verify["authenticity_verified"] != true {
		t.Fatal(verify)
	}
	call("POST", "/api/v1/artifacts/publish", token, bundle.Bytes(), 200)
	reader := call("POST", "/api/v1/tokens", token, map[string]any{"subject": "reader", "role": "reader"}, 201)["token"].(string)
	call("POST", "/api/v1/artifacts/publish", reader, bundle.Bytes(), 403)
	call("DELETE", "/api/v1/artifacts/local/guest/1.0", reader, nil, 403)
	call("POST", "/api/v1/users", token, map[string]any{"username": "alice", "password": "integration-password", "role": "publisher"}, 201)
	login := call("POST", "/api/v1/login", "", map[string]any{"username": "alice", "password": "integration-password", "namespace": "local"}, 200)
	call("GET", "/api/v1/artifacts", login["token"].(string), nil, 200)
	other := call("POST", "/api/v1/namespaces", token, map[string]any{"name": "other"}, 201)["token"].(string)
	call("GET", "/api/v1/artifacts/local/guest/1.0", other, nil, 404)
	call("GET", "/api/v1/objects/"+m.Resources[0].Digest, other, nil, 404)
	req, _ := http.NewRequest("GET", httpServer.URL+"/api/v1/objects/"+m.Resources[0].Digest, nil)
	req.Header.Set("Authorization", "Bearer "+reader)
	req.Header.Set("Range", "bytes=3-15")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 206 || !bytes.Equal(part, content[3:16]) {
		t.Fatal("range failed", res.StatusCode)
	}
	upload := call("POST", "/api/v1/uploads", token, map[string]any{"size_bytes": bundle.Len()}, 201)
	id := upload["id"].(string)
	call("POST", "/api/v1/uploads/"+id+"/publish", token, nil, 409)
	for i, chunk := range [][]byte{bundle.Bytes()[:1024], bundle.Bytes()[1024:]} {
		off := 0
		if i > 0 {
			off = 1024
		}
		hash := sha256.Sum256(chunk)
		req, _ := http.NewRequest("PATCH", httpServer.URL+"/api/v1/uploads/"+id, bytes.NewReader(chunk))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Upload-Offset", json.Number(stringMustJSON(off)).String())
		req.Header.Set("X-Chunk-SHA256", hex.EncodeToString(hash[:]))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal("chunk", resp.StatusCode, string(b))
		}
	}
	call("POST", "/api/v1/uploads/"+id+"/publish", token, nil, 200)
	call("GET", "/api/v1/status", token, nil, 200)
	host := call("POST", "/api/v1/hosts", token, map[string]any{"id": "sim-host", "name": "Simulated", "simulated": true, "profile": map[string]any{"architecture": "x86_64", "backends": []map[string]any{{"name": "generic"}}}}, 200)
	hostToken := host["token"].(string)
	job := call("POST", "/api/v1/transfers", token, map[string]any{"host_id": "sim-host", "artifact": "guest:1.0"}, 201)
	claim := call("POST", "/api/v1/hosts/sim-host/claim", hostToken, nil, 200)["job"].(map[string]any)
	call("POST", "/api/v1/hosts/another/claim", hostToken, nil, 403)
	call("PATCH", "/api/v1/transfers/"+job["id"].(string), hostToken, map[string]any{"status": "complete", "bytes_done": len(content), "lease_id": claim["lease_id"]}, 204)
	call("GET", "/api/v1/cache", token, nil, 200)
	call("POST", "/api/v1/replication", token, map[string]any{"artifact": "guest:1.0", "target": "local"}, 201)
	call("GET", "/api/v1/audit", token, nil, 200)
	call("GET", "/metrics", token, nil, 200)
	t.Run("concurrent publication and GC safety", func(t *testing.T) {
		makeBundle := func(version string, payload []byte) []byte {
			m2 := m
			m2.Artifact.Name = "raced"
			m2.Artifact.Version = version
			m2.Resources = append([]manifest.Resource(nil), m.Resources...)
			m2.Resources[0].Digest = manifest.DigestBytes(payload)
			m2.Resources[0].Size = int64(len(payload))
			var b bytes.Buffer
			if err := packaging.Write(&b, m2, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(payload)), nil }); err != nil {
				t.Fatal(err)
			}
			return b.Bytes()
		}
		bodies := [][]byte{makeBundle("1", []byte("first")), makeBundle("1", []byte("second"))}
		var wg sync.WaitGroup
		codes := make(chan int, 2)
		for _, b := range bodies {
			wg.Add(1)
			go func(b []byte) {
				defer wg.Done()
				req, _ := http.NewRequest("POST", httpServer.URL+"/api/v1/artifacts/publish", bytes.NewReader(b))
				req.Header.Set("Authorization", "Bearer "+token)
				res, e := http.DefaultClient.Do(req)
				if e != nil {
					codes <- 0
					return
				}
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
				codes <- res.StatusCode
			}(b)
		}
		wg.Wait()
		a, b := <-codes, <-codes
		if !(a == 201 && b == 409 || a == 409 && b == 201) {
			t.Fatalf("immutable race returned %d/%d", a, b)
		}
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(734508120)`); err != nil {
			t.Fatal(err)
		}
		third := makeBundle("2", []byte("third"))
		done := make(chan int, 1)
		go func() {
			req, _ := http.NewRequest("POST", httpServer.URL+"/api/v1/artifacts/publish", bytes.NewReader(third))
			req.Header.Set("Authorization", "Bearer "+token)
			res, e := http.DefaultClient.Do(req)
			if e != nil {
				done <- 0
				return
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			done <- res.StatusCode
		}()
		select {
		case code := <-done:
			tx.Rollback(ctx)
			t.Fatalf("publication bypassed GC lock: %d", code)
		case <-time.After(75 * time.Millisecond):
		}
		if err = tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if code := <-done; code != 201 {
			t.Fatal("publication did not resume", code)
		}
		path, _ := store.ObjectPath(m.Resources[0].Digest)
		past := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(path, past, past); err != nil {
			t.Fatal(err)
		}
		call("POST", "/api/v1/gc", token, map[string]any{"dry_run": false}, 200)
		if err := store.Verify(m.Resources[0].Digest, m.Resources[0].Size); err != nil {
			t.Fatal("GC removed live object", err)
		}
	})
	t.Run("concurrent publications cannot exceed namespace quota", func(t *testing.T) {
		namespace := fmt.Sprintf("quota-race-%d", time.Now().UnixNano())
		quota := int64(len(content))
		ns := call("POST", "/api/v1/namespaces", token, map[string]any{"name": namespace, "quota_bytes": quota}, 201)
		nsToken := ns["token"].(string)

		// Pause each publication after bundle ingestion but before it acquires the
		// namespace lock. A delayed database insert then gives an unlocked
		// implementation time to let both requests pass the quota read.
		suffix := fmt.Sprintf("%d", time.Now().UnixNano())
		functionName := "mvr_quota_delay_" + suffix
		triggerName := "mvr_quota_delay_trigger_" + suffix
		_, err := db.Pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION public.%s() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT 1 FROM artifacts WHERE artifact_id=NEW.artifact_id AND namespace='%s') THEN
    PERFORM pg_sleep(0.5);
  END IF;
  RETURN NEW;
END;
$$`, functionName, namespace))
		if err != nil {
			t.Fatal("create quota race delay function:", err)
		}
		_, err = db.Pool.Exec(ctx, fmt.Sprintf(`CREATE TRIGGER %s BEFORE INSERT ON artifact_versions FOR EACH ROW EXECUTE FUNCTION public.%s()`, triggerName, functionName))
		if err != nil {
			_, _ = db.Pool.Exec(ctx, fmt.Sprintf(`DROP FUNCTION public.%s()`, functionName))
			t.Fatal("create quota race delay trigger:", err)
		}
		t.Cleanup(func() {
			_, _ = db.Pool.Exec(context.Background(), fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON artifact_versions`, triggerName))
			_, _ = db.Pool.Exec(context.Background(), fmt.Sprintf(`DROP FUNCTION IF EXISTS public.%s()`, functionName))
		})

		arrived := make(chan struct{}, 2)
		release := make(chan struct{})
		previousScanner := server.cfg.Scanner
		server.cfg.Scanner = scannerFunc(func(ctx context.Context, _ manifest.Manifest, _ storage.Store) error {
			arrived <- struct{}{}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		defer func() { server.cfg.Scanner = previousScanner }()

		makeBundle := func(name string) []byte {
			t.Helper()
			quotaManifest := m
			quotaManifest.Artifact.Namespace = namespace
			quotaManifest.Artifact.Name = name
			quotaManifest.Artifact.Version = "1"
			var out bytes.Buffer
			if err := packaging.Write(&out, quotaManifest, func(string) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(content)), nil
			}); err != nil {
				t.Fatal(err)
			}
			return out.Bytes()
		}
		bodies := [][]byte{makeBundle("quota-a"), makeBundle("quota-b")}
		start := make(chan struct{})
		codes := make(chan int, len(bodies))
		var wg sync.WaitGroup
		for _, body := range bodies {
			wg.Add(1)
			go func(body []byte) {
				defer wg.Done()
				<-start
				req, err := http.NewRequest("POST", httpServer.URL+"/api/v1/artifacts/publish", bytes.NewReader(body))
				if err != nil {
					codes <- 0
					return
				}
				req.Header.Set("Authorization", "Bearer "+nsToken)
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					codes <- 0
					return
				}
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
				codes <- res.StatusCode
			}(body)
		}
		close(start)
		for i := 0; i < len(bodies); i++ {
			select {
			case <-arrived:
			case <-time.After(5 * time.Second):
				close(release)
				wg.Wait()
				t.Fatal("both publishes did not reach quota barrier")
			}
		}
		close(release)
		wg.Wait()
		first, second := <-codes, <-codes
		if !((first == http.StatusCreated && second == http.StatusRequestEntityTooLarge) || (first == http.StatusRequestEntityTooLarge && second == http.StatusCreated)) {
			t.Fatalf("concurrent quota publishes returned %d/%d; want one 201 and one 413", first, second)
		}

		var logical int64
		if err := db.Pool.QueryRow(ctx, `SELECT COALESCE(sum(ar.size_bytes),0) FROM artifact_resources ar JOIN artifact_versions v USING(version_id) JOIN artifacts a USING(artifact_id) WHERE a.namespace=$1`, namespace).Scan(&logical); err != nil {
			t.Fatal("read namespace logical usage:", err)
		}
		if logical > quota {
			t.Fatalf("concurrent publishes exceeded quota: logical usage %d > quota %d", logical, quota)
		}
	})
	t.Run("retention protects tagged versions", func(t *testing.T) {
		for _, v := range []string{"1", "2", "3"} {
			copy := m
			copy.Artifact.Name = "retained"
			copy.Artifact.Version = v
			var out bytes.Buffer
			if err := packaging.Write(&out, copy, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(content)), nil }); err != nil {
				t.Fatal(err)
			}
			call("POST", "/api/v1/artifacts/publish", token, out.Bytes(), 201)
			_, err := db.Pool.Exec(ctx, `UPDATE artifact_versions v SET created_at=now()-($1::int*interval '1 hour') FROM artifacts a WHERE v.artifact_id=a.artifact_id AND a.name='retained' AND v.version=$2`, 100-(int(v[0])-'0'), v)
			if err != nil {
				t.Fatal(err)
			}
		}
		call("PUT", "/api/v1/artifacts/local/retained/1/tags/keep", token, nil, 204)
		call("PUT", "/api/v1/retention", token, map[string]any{"keep_versions": 1, "min_age_hours": 1, "enabled": true}, 200)
		preview := call("POST", "/api/v1/retention/run", token, map[string]any{"dry_run": true}, 200)
		if len(preview["versions"].([]any)) < 1 {
			t.Fatal(preview)
		}
		call("POST", "/api/v1/retention/run", token, map[string]any{"dry_run": false}, 200)
		call("GET", "/api/v1/artifacts/local/retained/1", token, nil, 200)
		call("GET", "/api/v1/artifacts/local/retained/2", token, nil, 404)
		call("GET", "/api/v1/artifacts/local/retained/3", token, nil, 200)
	})
	call("GET", "/api/v1/openapi.json", token, nil, 200)
	call("GET", "/api/v1/capabilities.json", token, nil, 200)
	t.Run("signed provenance and revocation", func(t *testing.T) {
		canonical, _ := m.CanonicalJSON()
		statement, _ := json.Marshal(map[string]any{"_type": "https://in-toto.io/Statement/v1", "subject": []map[string]any{{"name": "guest", "digest": map[string]string{"sha256": strings.TrimPrefix(manifest.DigestBytes(canonical), "sha256:")}}}, "predicateType": "https://slsa.dev/provenance/v1", "predicate": map[string]any{"buildDefinition": map[string]string{"buildType": "fixture"}}})
		env, err := signing.SignPayload(ctx, signing.ProvenancePayloadType, statement, signing.LocalSigner{Key: key})
		if err != nil {
			t.Fatal(err)
		}
		call("POST", "/api/v1/artifacts/local/guest/1.0/provenance", token, env, 201)
		call("GET", "/api/v1/artifacts/local/guest/1.0/provenance", token, nil, 200)
	})
	t.Run("token expiry revocation and tenant administration", func(t *testing.T) {
		issued := call("POST", "/api/v1/tokens", token, map[string]any{"subject": "temporary", "role": "publisher", "expires_in_hours": 1}, 201)["token"].(string)
		_, err := db.Pool.Exec(ctx, `UPDATE api_tokens SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, database.TokenHash(issued))
		if err != nil {
			t.Fatal(err)
		}
		call("GET", "/api/v1/me", issued, nil, 401)
		_, err = db.Pool.Exec(ctx, `UPDATE api_tokens SET revoked_at=now() WHERE token_hash=$1`, database.TokenHash(reader))
		if err != nil {
			t.Fatal(err)
		}
		call("GET", "/api/v1/me", reader, nil, 401)
		call("POST", "/api/v1/users", login["token"].(string), map[string]any{"username": "intruder", "password": "secretpassword12"}, 403)
	})
	t.Run("upload offsets bad hashes and crash reconciliation", func(t *testing.T) {
		upload := call("POST", "/api/v1/uploads", token, map[string]any{"size_bytes": bundle.Len()}, 201)
		uid := upload["id"].(string)
		// A failed chunk never advances metadata. An unacknowledged disk append is truncated on retry.
		request := func(offset, hash string, body []byte, want int) {
			t.Helper()
			req, _ := http.NewRequest("PATCH", httpServer.URL+"/api/v1/uploads/"+uid, bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Upload-Offset", offset)
			req.Header.Set("X-Chunk-SHA256", hash)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != want {
				t.Fatalf("chunk got %d want %d: %s", res.StatusCode, want, b)
			}
		}
		request("0", strings.Repeat("0", 64), []byte("bad"), 400)
		hash := sha256.Sum256(bundle.Bytes()[:512])
		path := filepath.Join(store.Root(), "uploads", uid)
		if err := os.WriteFile(path, []byte("uncommitted append"), 0600); err != nil {
			t.Fatal(err)
		}
		request("0", hex.EncodeToString(hash[:]), bundle.Bytes()[:512], 200)
		request("0", hex.EncodeToString(hash[:]), bundle.Bytes()[:512], 409)
		state := call("GET", "/api/v1/uploads/"+uid, token, nil, 200)
		if state["offset"] != float64(512) {
			t.Fatal(state)
		}
		call("DELETE", "/api/v1/uploads/"+uid, token, nil, 204)
		call("POST", "/api/v1/uploads/"+uid+"/publish", token, nil, 409)
		expired := call("POST", "/api/v1/uploads", token, map[string]any{"size_bytes": 512}, 201)["id"].(string)
		_, err := db.Pool.Exec(ctx, `UPDATE upload_sessions SET expires_at=now()-interval '1 second' WHERE upload_id=$1`, expired)
		if err != nil {
			t.Fatal(err)
		}
		call("POST", "/api/v1/uploads/"+expired+"/publish", token, nil, 410)
		server.expireUploads(ctx)
		if _, err := os.Stat(filepath.Join(store.Root(), "uploads", expired)); !os.IsNotExist(err) {
			t.Fatal("expired upload was not removed")
		}
	})
	t.Run("namespace quota", func(t *testing.T) {
		_, err := db.Pool.Exec(ctx, `UPDATE namespaces SET quota_bytes=1 WHERE name='local'`)
		if err != nil {
			t.Fatal(err)
		}
		call("POST", "/api/v1/artifacts/publish", token, bundle.Bytes(), 200) // idempotent retry does not consume quota
		copyManifest := m
		copyManifest.Artifact.Name = "over-quota"
		var b bytes.Buffer
		if err := packaging.Write(&b, copyManifest, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(content)), nil }); err != nil {
			t.Fatal(err)
		}
		call("POST", "/api/v1/artifacts/publish", token, b.Bytes(), 413)
		_, _ = db.Pool.Exec(ctx, `UPDATE namespaces SET quota_bytes=1099511627776 WHERE name='local'`)
	})
	call("GET", "/api/v1/diagnostics", token, nil, 200)
	call("POST", "/api/v1/recover", token, nil, 200)
	call("DELETE", "/api/v1/publishers/"+key.KeyID, token, nil, 204)
	verify = call("POST", "/api/v1/artifacts/local/guest/1.0/verify", token, nil, 200)
	if verify["authenticity_verified"] != false {
		t.Fatal("revoked key still trusted")
	}
	call("POST", "/api/v1/artifacts/publish", token, bundle.Bytes(), 422)
	call("DELETE", "/api/v1/hosts/sim-host", token, nil, 204)
	call("GET", "/api/v1/artifacts", hostToken, nil, 401)
	call("POST", "/api/v1/gc", token, map[string]any{"dry_run": true}, 200)
	call("DELETE", "/api/v1/artifacts/local/guest/1.0", token, nil, 204)
	unsigned := new(bytes.Buffer)
	if err := packaging.Write(unsigned, m, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(content)), nil }); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/v1/artifacts/publish", token, unsigned.Bytes(), 409)

}
func stringMustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

type scannerFunc func(context.Context, manifest.Manifest, storage.Store) error

func (f scannerFunc) Scan(ctx context.Context, m manifest.Manifest, store storage.Store) error {
	return f(ctx, m, store)
}
