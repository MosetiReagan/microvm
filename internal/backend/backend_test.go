package backend

import (
	"context"
	"encoding/json"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestFirecrackerAdapterUsesUnixAPI(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "api.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid JSON")
		}
		if r.URL.Path == "/snapshot/create" && body["snapshot_type"] != "Full" {
			t.Error(body)
		}
		if r.URL.Path == "/snapshot/load" && body["resume_vm"] != true {
			t.Error(body)
		}
		w.WriteHeader(204)
	})}
	done := make(chan struct{})
	go func() { server.Serve(listener); close(done) }()
	defer func() { server.Close(); <-done; os.Remove(socket) }()
	if err := CreateSnapshot(context.Background(), socket, "/state", "/memory"); err != nil {
		t.Fatal(err)
	}
	if err := LoadSnapshot(context.Background(), socket, "/state", "/memory"); err != nil {
		t.Fatal(err)
	}
	server.Close()
	<-done
	if len(seen) != 3 {
		t.Fatal(seen)
	}
}
func TestSimulationNeverReportsExecution(t *testing.T) {
	r := (SimulatedBackend{}).RestoreLifecycle(manifest.Manifest{})
	if !r.Simulated || r.VMExecuted || r.Status != "SIMULATED" {
		t.Fatal(r)
	}
}
