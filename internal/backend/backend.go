// Package backend describes artifact compatibility; execution remains explicit.
package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/microvm-registry/microvm-registry/internal/compatibility"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type Result struct {
	Status     string `json:"status"`
	Simulated  bool   `json:"simulated"`
	VMExecuted bool   `json:"vm_executed"`
	Message    string `json:"message"`
}
type Adapter interface {
	Name() string
	Validate(manifest.Manifest) error
}
type Firecracker struct{}

func (Firecracker) Name() string { return "firecracker" }
func (Firecracker) Validate(m manifest.Manifest) error {
	if m.Runtime.Backend != "firecracker" {
		return errors.New("artifact is not Firecracker-specific")
	}
	return m.Validate()
}

type SimulatedBackend struct{}

func (SimulatedBackend) Name() string                       { return "simulated" }
func (SimulatedBackend) Validate(m manifest.Manifest) error { return m.Validate() }
func (SimulatedBackend) RestoreLifecycle(m manifest.Manifest) Result {
	return Result{Status: "SIMULATED", Simulated: true, VMExecuted: false, Message: "metadata lifecycle simulated; no VM or KVM verification performed"}
}

// FirecrackerRequest performs an explicitly requested operation against an already
// running operator-owned VMM socket. The registry never invokes this automatically.
func FirecrackerRequest(ctx context.Context, socket, method, path string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return fmt.Errorf("Firecracker HTTP %d: %s", resp.StatusCode, b)
	}
	return nil
}
func CreateSnapshot(ctx context.Context, socket, state, memory string) error {
	if err := FirecrackerRequest(ctx, socket, "PATCH", "/vm", map[string]string{"state": "Paused"}); err != nil {
		return err
	}
	return FirecrackerRequest(ctx, socket, "PUT", "/snapshot/create", map[string]string{"snapshot_type": "Full", "snapshot_path": state, "mem_file_path": memory})
}
func LoadSnapshot(ctx context.Context, socket, state, memory string) error {
	return FirecrackerRequest(ctx, socket, "PUT", "/snapshot/load", map[string]any{"snapshot_path": state, "mem_backend": map[string]string{"backend_type": "File", "backend_path": memory}, "resume_vm": true})
}
func ObserveLinux(id string) (compatibility.HostProfile, error) {
	if runtime.GOOS != "linux" {
		return compatibility.HostProfile{}, errors.New("Linux observation required")
	}
	if id == "" {
		return compatibility.HostProfile{}, errors.New("registered --id required")
	}
	name, _ := os.Hostname()
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	if arch == "arm64" {
		arch = "aarch64"
	}
	h := compatibility.HostProfile{ID: id, Name: name, Architecture: arch, Source: "observed", Backends: []compatibility.Backend{{Name: "generic"}}}
	if f, err := os.Open("/proc/cpuinfo"); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			parts := strings.SplitN(scanner.Text(), ":", 2)
			if len(parts) != 2 {
				continue
			}
			k, v := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			switch k {
			case "vendor_id":
				h.CPUVendor = v
			case "model name":
				h.CPUModel = v
			case "flags", "Features":
				if len(h.CPUFeatures) == 0 {
					h.CPUFeatures = strings.Fields(v)
				}
			}
		}
	}
	if version, err := exec.Command("firecracker", "--version").Output(); err == nil {
		fields := strings.Fields(string(version))
		if len(fields) >= 2 {
			h.Backends = append(h.Backends, compatibility.Backend{Name: "firecracker", VMMVersions: []string{strings.TrimPrefix(fields[1], "v")}})
		}
	}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		h.HostKernel = strings.TrimSpace(string(b))
	}
	return h, nil
}
