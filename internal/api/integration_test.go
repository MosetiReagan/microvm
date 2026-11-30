package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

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
	call("DELETE", "/api/v1/publishers/"+key.KeyID, token, nil, 204)
	verify = call("POST", "/api/v1/artifacts/local/guest/1.0/verify", token, nil, 200)
	if verify["authenticity_verified"] != false {
		t.Fatal("revoked key still trusted")
	}
	call("POST", "/api/v1/artifacts/publish", token, bundle.Bytes(), 422)
	call("DELETE", "/api/v1/hosts/sim-host", token, nil, 204)
	call("GET", "/api/v1/artifacts", hostToken, nil, 401)
	call("POST", "/api/v1/gc", token, map[string]any{"dry_run": true}, 200)
}
func stringMustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
