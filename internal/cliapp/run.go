package cliapp

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/microvm-registry/microvm-registry/internal/compatibility"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/packaging"
	"github.com/microvm-registry/microvm-registry/internal/signing"
	"github.com/microvm-registry/microvm-registry/pkg/client"
)

const maxBundleBytes = int64(64 << 30)

type config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func Run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		usage(os.Stdout)
		return nil
	}
	switch args[0] {
	case "login":
		return login(args[1:])
	case "logout":
		return logout()
	case "status":
		return status(args[1:])
	case "pack":
		return pack(args[1:])
	case "unpack":
		return unpack(args[1:])
	case "validate", "inspect":
		return validate(args[1:])
	case "push", "publish":
		return push(args[1:])
	case "pull":
		return pull(args[1:])
	case "verify":
		return verify(args[1:])
	case "keygen":
		return keygen(args[1:])
	case "sign":
		return signBundle(args[1:])
	case "artifact":
		return artifact(args[1:])
	case "signature":
		return signature(args[1:])
	case "host":
		return host(args[1:])
	case "compatibility":
		return compat(args[1:])
	case "replication", "transfers":
		return jobCommand(args[0], args[1:])
	case "transfer":
		return jobCommand("transfers", args[1:])
	case "cache":
		if len(args) == 3 && args[1] == "prune" {
			return callRemote("DELETE", "/api/v1/cache/"+args[2], nil)
		}
		return remoteJSON(args[0], args[1:])
	case "doctor":
		return callRemote("GET", "/api/v1/diagnostics", nil)
	case "recover":
		return callRemote("POST", "/api/v1/recover", nil)
	case "capabilities":
		return callRemote("GET", "/api/v1/capabilities.json", nil)
	case "api":
		return apiCommand(args[1:])
	default:
		return fmt.Errorf("unknown command %q (run microvm-registry help)", args[0])
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `microvm-registry — manage immutable microVM artifacts

Usage:
  microvm-registry login <registry-url>   Read a token from stdin and save it
  microvm-registry logout | status
  microvm-registry pack <directory> [-o bundle.mvar]
  microvm-registry unpack <bundle.mvar> [-o directory]
  microvm-registry validate <directory-or-bundle>
  microvm-registry push <bundle.mvar>
  microvm-registry pull <name:version> [-o bundle.mvar]
  microvm-registry verify <bundle.mvar> [--trusted-key public-key.json]
  microvm-registry keygen [-o private-key.json]
  microvm-registry sign <bundle.mvar> --key private-key.json [-o signed.mvar]
  microvm-registry artifact create DIRECTORY --name NAME
  microvm-registry artifact list | inspect <name:version> | delete <name:version>
  microvm-registry artifact tag <name:version> TAG | versions NAME
  microvm-registry transfer create <name:version> --host ID | list | inspect ID
  microvm-registry replication create <name:version> --target ID | list | inspect ID
  microvm-registry cache list | inspect HOST | prune HOST
  microvm-registry api METHOD /api/v1/path [JSON]
  microvm-registry signature inspect <bundle.mvar>
  microvm-registry host list | register --profile profile.json [--simulated]
  microvm-registry compatibility check <name:version> --host <host-id>

Configuration: MVR_URL, MVR_TOKEN, or a mode-0600 file in the user config directory.
This client transfers artifacts only; it never boots a virtual machine.`)
}

func clientFor() (*client.Client, config, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, cfg, err
	}
	if v := os.Getenv("MVR_URL"); v != "" {
		cfg.URL = v
	}
	if v := os.Getenv("MVR_TOKEN"); v != "" {
		cfg.Token = v
	}
	if cfg.URL == "" {
		cfg.URL = "http://127.0.0.1:8080"
	}
	return client.New(cfg.URL, cfg.Token), cfg, nil
}
func configPath() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "microvm-registry", "config.json"), nil
}
func loadConfig() (config, error) {
	var c config
	p, err := configPath()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}
func saveConfig(c config) error {
	p, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(p), ".config-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, p)
}
func login(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: login <registry-url>; send the API token on stdin or set MVR_TOKEN")
	}
	token := strings.TrimSpace(os.Getenv("MVR_TOKEN"))
	if token == "" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 4097))
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(data))
	}
	if len(token) < 32 {
		return errors.New("no valid token supplied; pipe one on stdin or set MVR_TOKEN")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	cfg.URL = strings.TrimRight(args[0], "/")
	cfg.Token = token
	c := client.New(cfg.URL, cfg.Token)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := c.DoJSON(ctx, http.MethodGet, "/api/v1/me", nil)
	if err != nil {
		return err
	}
	if err := saveConfig(cfg); err != nil {
		return err
	}
	return printJSON(resp)
}
func logout() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	cfg.Token = ""
	return saveConfig(cfg)
}
func status(args []string) error {
	if len(args) > 0 {
		return errors.New("usage: status")
	}
	c, _, err := clientFor()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	data, err := c.DoJSON(ctx, http.MethodGet, "/api/v1/status", nil)
	if err != nil {
		return err
	}
	return printJSON(data)
}

func pack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	out := fs.String("o", "", "output bundle path")
	key := fs.String("key", "", "optional Ed25519 key used to sign the manifest")
	if err := fs.Parse(moveFlagsBeforeArgs(args, "-o", "--key")); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pack <directory> [-o bundle.mvar] [--key private-key.json]")
	}
	dir := fs.Arg(0)
	m, err := packaging.LoadManifest(dir)
	if err != nil {
		return err
	}
	var envelope []byte
	if *key != "" {
		k, err := signing.LoadKey(*key)
		if err != nil {
			return err
		}
		signed, err := signing.Sign(m, k)
		if err != nil {
			return err
		}
		envelope, err = json.Marshal(signed)
		if err != nil {
			return err
		}
	}
	if *out == "" {
		*out = fmt.Sprintf("%s-%s.mvar", m.Artifact.Name, m.Artifact.Version)
	}
	if err := packaging.PackDirectory(dir, *out, envelope, maxBundleBytes); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "packed %s/%s:%s -> %s\n", m.Artifact.Namespace, m.Artifact.Name, m.Artifact.Version, *out)
	return nil
}
func validate(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: validate <artifact-directory-or-bundle>")
	}
	st, err := os.Stat(args[0])
	if err != nil {
		return err
	}
	if st.IsDir() {
		m, err := packaging.ValidateDirectory(args[0], maxBundleBytes)
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"valid": true, "artifact": m.Artifact, "resources": len(m.Resources), "integrity": "verified"})
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := packaging.ValidateBundle(f, maxBundleBytes)
	if err != nil {
		return err
	}
	return printJSON(map[string]any{"valid": true, "artifact": b.Manifest.Artifact, "resources": len(b.Manifest.Resources), "manifest_digest": b.ManifestDigest, "signature_present": len(b.Signature) > 0, "integrity": "verified"})
}
func unpack(args []string) error {
	fs := flag.NewFlagSet("unpack", flag.ContinueOnError)
	dest := fs.String("o", "", "destination directory")
	if err := fs.Parse(moveFlagsBeforeArgs(args, "-o")); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: unpack <bundle.mvar> [-o directory]")
	}
	if *dest == "" {
		*dest = strings.TrimSuffix(fs.Arg(0), filepath.Ext(fs.Arg(0)))
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	m, err := packaging.UnpackBundle(f, *dest, maxBundleBytes)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "unpacked %s/%s:%s -> %s\n", m.Artifact.Namespace, m.Artifact.Name, m.Artifact.Version, *dest)
	return nil
}

func push(args []string) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	resume := fs.String("resume", "", "resume upload session ID")
	if err := fs.Parse(moveFlagsBeforeArgs(args, "--resume")); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: push BUNDLE [--resume UPLOAD_ID]")
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	c, _, err := clientFor()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	defer cancel()
	raw, err := c.PushResumable(ctx, f, *resume, func(id string, done, total int64) {
		width := 24
		filled := int(done * int64(width) / max(total, 1))
		fmt.Fprintf(os.Stderr, "\r[%s%s] %d/%d bytes (session %s)", strings.Repeat("=", filled), strings.Repeat(" ", width-filled), done, total, id)
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	return printJSON(raw)
}

func pull(args []string) error {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	out := fs.String("o", "", "output bundle file")
	if err := fs.Parse(moveFlagsBeforeArgs(args, "-o")); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pull <name:version> [-o bundle.mvar]")
	}
	name, version, err := splitRef(fs.Arg(0))
	if err != nil {
		return err
	}
	c, _, err := clientFor()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	defer cancel()
	ns := namespace(c)
	if strings.Contains(name, "/") {
		parts := strings.SplitN(name, "/", 2)
		ns, name = parts[0], parts[1]
	}
	raw, err := c.GetArtifact(ctx, ns, name, version)
	if err != nil {
		return err
	}
	var detail struct {
		Manifest   manifest.Manifest `json:"manifest"`
		Signatures []struct {
			Envelope json.RawMessage `json:"envelope"`
		} `json:"signatures"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		return err
	}
	if err := detail.Manifest.Validate(); err != nil {
		return fmt.Errorf("registry manifest: %w", err)
	}
	if detail.Manifest.Artifact.Name == "" {
		return errors.New("registry returned no artifact manifest")
	}
	tmp, err := os.MkdirTemp("", "mvr-pull-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	manifestBytes, err := json.MarshalIndent(detail.Manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), append(manifestBytes, '\n'), 0o600); err != nil {
		return err
	}
	for _, r := range detail.Manifest.Resources {
		full := filepath.Join(tmp, filepath.FromSlash(r.Path))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		h := sha256.New()
		n, copyErr := c.Download(ctx, r.Digest, io.MultiWriter(f, h))
		syncErr := f.Sync()
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
		actual := "sha256:" + hex.EncodeToString(h.Sum(nil))
		if n != r.Size || actual != r.Digest {
			return fmt.Errorf("download integrity failure for %s", r.Name)
		}
	}
	var signature []byte
	if len(detail.Signatures) > 0 {
		signature = detail.Signatures[0].Envelope
	}
	if *out == "" {
		*out = fmt.Sprintf("%s-%s.mvar", name, version)
	}
	if err := packaging.PackDirectory(tmp, *out, signature, maxBundleBytes); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "pulled %s -> %s\n", fs.Arg(0), *out)
	return nil
}

func splitRef(ref string) (string, string, error) {
	parts := strings.SplitN(ref, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", errors.New("artifact reference must be name:version")
	}
	return parts[0], parts[1], nil
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	trustedPath := fs.String("trusted-key", "", "publisher public key JSON")
	if err := fs.Parse(moveFlagsBeforeArgs(args, "--trusted-key")); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: verify <bundle.mvar> [--trusted-key public-key.json]")
	}
	if strings.Contains(fs.Arg(0), ":") {
		c, _, err := clientFor()
		if err != nil {
			return err
		}
		ns, name, v, err := artifactRef(c, fs.Arg(0))
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		data, err := c.DoJSON(ctx, "POST", "/api/v1/artifacts/"+ns+"/"+name+"/"+v+"/verify", nil)
		if err != nil {
			return err
		}
		return printJSON(data)
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	bundle, err := packaging.ValidateBundle(f, maxBundleBytes)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	report := map[string]any{"integrity_verified": true, "artifact": bundle.Manifest.Artifact, "manifest_digest": bundle.ManifestDigest, "signature_present": len(bundle.Signature) > 0, "authenticity_verified": false}
	if len(bundle.Signature) > 0 && *trustedPath != "" {
		pub, id, err := signing.LoadPublic(*trustedPath)
		if err != nil {
			return err
		}
		var env signing.Envelope
		if err := json.Unmarshal(bundle.Signature, &env); err != nil {
			return err
		}
		v := signing.Verify(bundle.Manifest, env, map[string]ed25519.PublicKey{id: pub})
		report["authenticity_verified"] = v.Verified
		report["publisher_key_id"] = v.KeyID
		report["signature_message"] = v.Message
		if !v.Verified {
			return printJSONThenError(report, errors.New(v.Message))
		}
	}
	return printJSON(report)
}
func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	out := fs.String("o", "private-key.json", "private key output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: keygen [-o private-key.json]")
	}
	k, err := signing.GenerateKey()
	if err != nil {
		return err
	}
	if err := signing.SaveKey(*out, k); err != nil {
		return err
	}
	pub := map[string]string{"key_type": k.KeyType, "key_id": k.KeyID, "public_key": k.PublicKey}
	return printJSON(map[string]any{"private_key_file": *out, "public_trust_key": pub, "warning": "keep the private key offline; do not treat development keys as production trust roots"})
}
func signBundle(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	keyPath := fs.String("key", "", "private key file")
	out := fs.String("o", "", "signed bundle output")
	if err := fs.Parse(moveFlagsBeforeArgs(args, "--key", "-o")); err != nil {
		return err
	}
	if fs.NArg() != 1 || *keyPath == "" {
		return errors.New("usage: sign <bundle.mvar> --key private-key.json [-o signed.mvar]")
	}
	src, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "mvr-sign-*")
	if err != nil {
		src.Close()
		return err
	}
	defer os.RemoveAll(tmp)
	m, err := packaging.UnpackBundle(src, filepath.Join(tmp, "input"), maxBundleBytes)
	closeErr := src.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	key, err := signing.LoadKey(*keyPath)
	if err != nil {
		return err
	}
	env, err := signing.Sign(m, key)
	if err != nil {
		return err
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	if *out == "" {
		*out = fs.Arg(0) + ".signed.mvar"
	}
	if err := packaging.PackDirectory(filepath.Join(tmp, "input"), *out, data, maxBundleBytes); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "signed bundle -> %s\n", *out)
	return nil
}

func artifact(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: artifact list|inspect|delete")
	}
	switch args[0] {
	case "create":
		return createArtifact(args[1:])
	case "tag":
		if len(args) != 3 {
			return errors.New("usage: artifact tag [namespace/]name:version TAG")
		}
		c, _, err := clientFor()
		if err != nil {
			return err
		}
		ns, name, v, err := artifactRef(c, args[1])
		if err != nil {
			return err
		}
		return callRemote("PUT", "/api/v1/artifacts/"+ns+"/"+name+"/"+v+"/tags/"+args[2], nil)
	case "versions":
		if len(args) != 2 {
			return errors.New("usage: artifact versions NAME")
		}
		c, _, err := clientFor()
		if err != nil {
			return err
		}
		return callRemote("GET", "/api/v1/artifacts/"+namespace(c)+"/"+args[1]+"/versions", nil)
	case "list":
		c, _, err := clientFor()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := c.ListArtifacts(ctx, 100, 0)
		if err != nil {
			return err
		}
		return printJSON(data)
	case "inspect":
		if len(args) != 2 {
			return errors.New("usage: artifact inspect <name:version>")
		}
		name, version, err := splitRef(args[1])
		if err != nil {
			return err
		}
		c, _, err := clientFor()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ns := namespace(c)
		if strings.Contains(name, "/") {
			parts := strings.SplitN(name, "/", 2)
			ns, name = parts[0], parts[1]
		}
		data, err := c.GetArtifact(ctx, ns, name, version)
		if err != nil {
			return err
		}
		return printJSON(data)
	case "delete":
		if len(args) != 2 {
			return errors.New("usage: artifact delete <name:version>")
		}
		name, version, err := splitRef(args[1])
		if err != nil {
			return err
		}
		c, _, err := clientFor()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := c.DoJSON(ctx, http.MethodDelete, "/api/v1/artifacts/"+namespace(c)+"/"+name+"/"+version, nil)
		if err != nil {
			return err
		}
		if len(data) > 0 {
			return printJSON(data)
		}
		fmt.Fprintln(os.Stdout, "deleted")
		return nil
	default:
		return fmt.Errorf("unknown artifact command %q", args[0])
	}
}

func signature(args []string) error {
	if len(args) == 2 && args[0] == "inspect" {
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		b, err := packaging.ValidateBundle(f, maxBundleBytes)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if len(b.Signature) == 0 {
			return printJSON(map[string]any{"signature_present": false})
		}
		var env signing.Envelope
		if err := json.Unmarshal(b.Signature, &env); err != nil {
			return err
		}
		return printJSON(map[string]any{"signature_present": true, "payload_type": env.PayloadType, "signatures": env.Signatures})
	}
	if len(args) > 1 && args[0] == "verify" {
		return verify(args[1:])
	}
	return errors.New("usage: signature inspect <bundle.mvar> | signature verify <bundle.mvar> --trusted-key public-key.json")
}

func host(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: host list|register")
	}
	c, _, err := clientFor()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch args[0] {
	case "inspect":
		if len(args) != 2 {
			return errors.New("host ID required")
		}
		return callRemote("GET", "/api/v1/hosts/"+args[1], nil)
	case "list":
		data, err := c.DoJSON(ctx, http.MethodGet, "/api/v1/hosts", nil)
		if err != nil {
			return err
		}
		return printJSON(data)
	case "register":
		fs := flag.NewFlagSet("host register", flag.ContinueOnError)
		profilePath := fs.String("profile", "", "JSON host profile")
		simulated := fs.Bool("simulated", false, "label this host as simulated")
		if err := fs.Parse(moveFlagsBeforeArgs(args[1:], "--profile", "--simulated")); err != nil {
			return err
		}
		if *profilePath == "" {
			return errors.New("host register requires --profile JSON-file")
		}
		data, err := os.ReadFile(*profilePath)
		if err != nil {
			return err
		}
		var h compatibility.HostProfile
		if err := json.Unmarshal(data, &h); err != nil {
			return err
		}
		if h.ID == "" {
			h.ID = "local-host"
		}
		if h.Name == "" {
			h.Name = h.ID
		}
		response, err := c.DoJSON(ctx, http.MethodPost, "/api/v1/hosts", map[string]any{"id": h.ID, "name": h.Name, "profile": h, "simulated": *simulated})
		if err != nil {
			return err
		}
		return printJSON(response)
	default:
		return fmt.Errorf("unknown host command %q", args[0])
	}
}

func compat(args []string) error {
	if len(args) < 2 || args[0] != "check" {
		return errors.New("usage: compatibility check <name:version> --host <host-id>")
	}
	fs := flag.NewFlagSet("compatibility check", flag.ContinueOnError)
	hostID := fs.String("host", "", "registered host ID")
	if err := fs.Parse(moveFlagsBeforeArgs(args[1:], "--host")); err != nil {
		return err
	}
	if fs.NArg() != 1 || *hostID == "" {
		return errors.New("compatibility check requires artifact and --host")
	}
	c, _, err := clientFor()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	data, err := c.DoJSON(ctx, http.MethodPost, "/api/v1/compatibility/check", map[string]string{"artifact": fs.Arg(0), "host_id": *hostID})
	if err != nil {
		return err
	}
	return printJSON(data)
}

func remoteJSON(group string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: %s inspect|list", group)
	}
	c, _, err := clientFor()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	path := "/api/v1/" + group
	if args[0] == "inspect" && len(args) == 2 {
		path += "/" + args[1]
	} else if args[0] != "list" {
		return fmt.Errorf("unsupported %s command %q", group, args[0])
	}
	data, err := c.DoJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return printJSON(data)
}

func printJSON(value any) error {
	var data []byte
	switch v := value.(type) {
	case []byte:
		data = v
	case json.RawMessage:
		data = v
	default:
		var err error
		data, err = json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
	}
	var out bytes.Buffer
	if err := json.Indent(&out, data, "", "  "); err == nil {
		fmt.Fprintln(os.Stdout, out.String())
	} else {
		fmt.Fprintln(os.Stdout, string(data))
	}
	return nil
}
func printJSONThenError(value any, err error) error { _ = printJSON(value); return err }

func moveFlagsBeforeArgs(args []string, valueFlags ...string) []string {
	known := make(map[string]bool, len(valueFlags))
	for _, flagName := range valueFlags {
		known[flagName] = true
	}
	flags, operands := []string{}, []string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		key := arg
		if index := strings.IndexByte(arg, '='); index >= 0 {
			key = arg[:index]
		}
		if known[key] {
			flags = append(flags, arg)
			if arg == key && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			operands = append(operands, arg)
		}
	}
	return append(flags, operands...)
}

var _ = manifest.Manifest{}
