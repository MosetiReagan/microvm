//go:build hardware

package hardware

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/microvm-registry/microvm-registry/internal/backend"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The operator supplies trusted kernel/rootfs fixtures whose init process serves
// a newline echo protocol on vsock. Both VMM processes belong to this test.
func TestRealFirecrackerSnapshotRestore(t *testing.T) {
	configPath := os.Getenv("MVR_HARDWARE_CONFIG")
	port := os.Getenv("MVR_GUEST_ECHO_PORT")
	binary, err := exec.LookPath("firecracker")
	kvm, kvmErr := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if kvm != nil {
		kvm.Close()
	}
	if err != nil || kvmErr != nil || configPath == "" || port == "" {
		t.Fatal(`{"status":"BLOCKED_INFRASTRUCTURE","reason":"requires accessible KVM, firecracker binary, MVR_HARDWARE_CONFIG and MVR_GUEST_ECHO_PORT","vm_execution_verified":false}`)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]json.RawMessage
	if err = json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	if len(config["network-interfaces"]) > 0 {
		var network []any
		_ = json.Unmarshal(config["network-interfaces"], &network)
		if len(network) > 0 {
			t.Fatal("qualification fixture must use vsock without network interfaces")
		}
	}
	dir := t.TempDir()
	var drives []map[string]any
	if err := json.Unmarshal(config["drives"], &drives); err != nil || len(drives) == 0 {
		t.Fatal("fixture requires explicit drives")
	}
	for i, drive := range drives {
		path, ok := drive["path_on_host"].(string)
		if !ok || !filepath.IsAbs(path) {
			t.Fatal("fixture backing paths must be absolute")
		}
		src, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, fmt.Sprintf("disk-%d", i))
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			src.Close()
			t.Fatal(err)
		}
		_, err = io.Copy(out, src)
		src.Close()
		syncErr := out.Sync()
		out.Close()
		if err != nil || syncErr != nil {
			t.Fatal("cannot copy disposable backing disk", err, syncErr)
		}
		drive["path_on_host"] = dest
	}
	config["drives"], _ = json.Marshal(drives)
	vsock := filepath.Join(dir, "guest.vsock")
	config["vsock"], _ = json.Marshal(map[string]any{"guest_cid": 3, "uds_path": vsock})
	config["logger"] = nil
	delete(config, "logger")
	config["metrics"] = nil
	delete(config, "metrics")
	configFile := filepath.Join(dir, "config.json")
	raw, _ = json.Marshal(config)
	if err := os.WriteFile(configFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	start := func(name string, configFile string) (string, func()) {
		socket := filepath.Join(dir, name+".api.sock")
		args := []string{"--api-sock", socket}
		if configFile != "" {
			args = append(args, "--config-file", configFile)
		}
		cmd := exec.CommandContext(ctx, binary, args...)
		log, err := os.Create(filepath.Join(dir, name+".log"))
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Start(); err != nil {
			log.Close()
			t.Fatal(err)
		}
		stopped := false
		stop := func() {
			if !stopped {
				stopped = true
				cmd.Process.Kill()
				cmd.Wait()
				log.Close()
			}
		}
		for i := 0; i < 100; i++ {
			if _, err := os.Stat(socket); err == nil {
				return socket, stop
			}
			time.Sleep(20 * time.Millisecond)
		}
		stop()
		t.Fatal("VMM API socket did not appear")
		return "", func() {}
	}
	source, stopSource := start("source", configFile)
	defer stopSource()
	probe := func() {
		nonce := make([]byte, 32)
		if _, err := rand.Read(nonce); err != nil {
			t.Fatal(err)
		}
		challenge := "mvr-" + hex.EncodeToString(nonce)
		var last error
		for i := 0; i < 100; i++ {
			conn, err := net.DialTimeout("unix", vsock, 200*time.Millisecond)
			if err != nil {
				last = err
				time.Sleep(50 * time.Millisecond)
				continue
			}
			conn.SetDeadline(time.Now().Add(time.Second))
			reader := bufio.NewReader(conn)
			fmt.Fprintf(conn, "CONNECT %s\n", port)
			line, err := reader.ReadString('\n')
			if err == nil && len(line) >= 3 && line[:3] == "OK " {
				fmt.Fprintln(conn, challenge)
				reply, e := reader.ReadString('\n')
				conn.Close()
				if e == nil && reply == challenge+"\n" {
					return
				}
				last = e
			} else {
				conn.Close()
				last = err
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("fresh guest vsock echo did not complete", last)
	}
	probe()
	state, memory := filepath.Join(dir, "state"), filepath.Join(dir, "memory")
	if err := backend.CreateSnapshot(ctx, source, state, memory); err != nil {
		t.Fatal(err)
	}
	stopSource()
	_ = os.Remove(vsock)
	restore, stopRestore := start("restore", "")
	defer stopRestore()
	if err := backend.LoadSnapshot(ctx, restore, state, memory); err != nil {
		t.Fatal(err)
	}
	probe()
	t.Log(`{"status":"HARDWARE_VERIFIED","scope":"same-host create, restore and fresh guest vsock echo using disposable backing copies","cross_host_verified":false}`)
}
