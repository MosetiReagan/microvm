package cliapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/pkg/client"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func namespace(c *client.Client) string {
	if ns := os.Getenv("MVR_NAMESPACE"); ns != "" {
		return ns
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	data, err := c.DoJSON(ctx, "GET", "/api/v1/me", nil)
	if err == nil {
		var p struct{ Namespace string }
		if json.Unmarshal(data, &p) == nil && p.Namespace != "" {
			return p.Namespace
		}
	}
	return "local"
}
func artifactRef(c *client.Client, ref string) (string, string, string, error) {
	name, v, err := splitRef(ref)
	if err != nil {
		return "", "", "", err
	}
	ns := namespace(c)
	if strings.Contains(name, "/") {
		parts := strings.Split(name, "/")
		if len(parts) != 2 {
			return "", "", "", errors.New("reference must be [namespace/]name:version")
		}
		ns, name = parts[0], parts[1]
	}
	return ns, name, v, nil
}
func apiCommand(args []string) error {
	if len(args) < 2 || len(args) > 3 || !strings.HasPrefix(args[1], "/api/v1/") {
		return errors.New("usage: api METHOD /api/v1/path [JSON]")
	}
	var body any
	if len(args) == 3 {
		if err := json.Unmarshal([]byte(args[2]), &body); err != nil {
			return err
		}
	}
	return callRemote(strings.ToUpper(args[0]), args[1], body)
}
func callRemote(method, path string, body any) error {
	c, _, err := clientFor()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	raw, err := c.DoJSON(ctx, method, path, body)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return printJSON(map[string]bool{"ok": true})
	}
	return printJSON(raw)
}
func jobCommand(group string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: %s list|inspect ID|cancel ID|create name:version --host ID/--target ID", group)
	}
	path := "/api/v1/" + group
	switch args[0] {
	case "list":
		return callRemote("GET", path, nil)
	case "inspect":
		if len(args) != 2 {
			return errors.New("job ID required")
		}
		return callRemote("GET", path+"/"+url.PathEscape(args[1]), nil)
	case "cancel":
		if len(args) != 2 {
			return errors.New("job ID required")
		}
		return callRemote("DELETE", path+"/"+url.PathEscape(args[1]), nil)
	case "create", "prefetch":
		fs := flag.NewFlagSet(group+" create", flag.ContinueOnError)
		host := fs.String("host", "", "host ID")
		target := fs.String("target", "", "replication target ID")
		if err := fs.Parse(moveFlagsBeforeArgs(args[1:], "--host", "--target")); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("artifact name:version required")
		}
		body := map[string]any{"artifact": fs.Arg(0)}
		if group == "transfers" {
			if *host == "" {
				return errors.New("--host required")
			}
			body["host_id"] = *host
		} else {
			if *target == "" {
				return errors.New("--target required")
			}
			body["target"] = *target
		}
		return callRemote("POST", path, body)
	}
	return errors.New("unsupported job command")
}
func createArtifact(args []string) error {
	fs := flag.NewFlagSet("artifact create", flag.ContinueOnError)
	name := fs.String("name", "", "artifact name")
	ns := fs.String("namespace", "local", "namespace")
	version := fs.String("version", "1.0.0", "immutable version")
	kind := fs.String("type", "rootfs", "artifact type")
	backend := fs.String("backend", "generic", "runtime backend")
	arch := fs.String("arch", "x86_64", "architecture")
	if err := fs.Parse(moveFlagsBeforeArgs(args, "--name", "--namespace", "--version", "--type", "--backend", "--arch")); err != nil {
		return err
	}
	if fs.NArg() != 1 || *name == "" {
		return errors.New("usage: artifact create DIRECTORY --name NAME [--namespace local --version 1.0.0 --type rootfs --backend generic]")
	}
	root := fs.Arg(0)
	out := filepath.Join(root, "manifest.json")
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		return errors.New("manifest.json already exists or cannot be inspected")
	}
	m := manifest.Manifest{SchemaVersion: "1.0", Artifact: manifest.Artifact{Namespace: *ns, Name: *name, Version: *version, Type: *kind, CreatedAt: time.Now().UTC().Format(time.RFC3339)}, Platform: manifest.Platform{Architecture: *arch, OS: "linux"}, Runtime: manifest.Runtime{Backend: *backend}}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("only regular files may be imported: %s", path)
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		h := sha256.New()
		n, e := io.Copy(h, f)
		f.Close()
		if e != nil {
			return e
		}
		role := "other"
		base := strings.ToLower(d.Name())
		switch {
		case strings.Contains(base, "rootfs") || strings.HasSuffix(base, ".ext4"):
			role = "rootfs"
		case strings.Contains(base, "vmlinux") || strings.Contains(base, "kernel"):
			role = "kernel"
		case strings.Contains(base, "memory"):
			role = "snapshot-memory"
		case strings.Contains(base, "state"):
			role = "snapshot-state"
		case strings.HasSuffix(base, ".json"):
			role = "runtime-config"
		}
		m.Resources = append(m.Resources, manifest.Resource{Name: fmt.Sprintf("resource-%d", len(m.Resources)+1), Role: role, Path: filepath.ToSlash(rel), Digest: "sha256:" + hex.EncodeToString(h.Sum(nil)), Size: n})
		return nil
	})
	if err != nil {
		return err
	}
	if err := m.Validate(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	f.Close()
	if err != nil {
		return err
	}
	return printJSON(map[string]any{"manifest": out, "resources": len(m.Resources)})
}
