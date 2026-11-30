package agent

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/microvm-registry/microvm-registry/internal/cache"
	"github.com/microvm-registry/microvm-registry/internal/compatibility"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/internal/signing"
	"github.com/microvm-registry/microvm-registry/pkg/client"
	"time"
)

type Agent struct {
	Client            *client.Client
	Cache             *cache.Cache
	Profile           compatibility.HostProfile
	RequireSignatures bool
}

func (a *Agent) Heartbeat(ctx context.Context) error {
	_, err := a.Client.DoJSON(ctx, "POST", "/api/v1/hosts/"+a.Profile.ID+"/heartbeat", map[string]any{"profile": a.Profile, "cache": a.Cache.Stats(), "agent_version": "0.1.0"})
	return err
}

// Once claims one durable transfer. It distributes files and never boots a VM.
func (a *Agent) Once(ctx context.Context) (bool, error) {
	if err := a.Heartbeat(ctx); err != nil {
		return false, err
	}
	raw, err := a.Client.DoJSON(ctx, "POST", "/api/v1/hosts/"+a.Profile.ID+"/claim", nil)
	if err != nil {
		return false, err
	}
	var claim struct {
		Job *struct {
			ID, Artifact, Namespace string
			Lease                   string `json:"lease_id"`
		} `json:"job"`
		Prune bool `json:"prune_cache"`
	}
	if err = json.Unmarshal(raw, &claim); err != nil {
		return false, err
	}
	if claim.Prune {
		if err := a.Cache.Prune(); err != nil {
			return false, err
		}
		if err := a.Heartbeat(ctx); err != nil {
			return false, err
		}
	}
	if claim.Job == nil {
		return false, nil
	}
	job := claim.Job
	var name, version string
	for i, c := range job.Artifact {
		if c == ':' {
			name, version = job.Artifact[:i], job.Artifact[i+1:]
			break
		}
	}
	if name == "" || version == "" {
		return true, errors.New("invalid job reference")
	}
	progress := func(status, msg string, n int64) error {
		_, err := a.Client.DoJSON(ctx, "PATCH", "/api/v1/transfers/"+job.ID, map[string]any{"status": status, "error": msg, "bytes_done": n, "lease_id": job.Lease})
		return err
	}
	jobCtx, cancelJob := context.WithCancel(ctx)
	defer cancelJob()
	renewDone := make(chan struct{})
	go func() {
		defer close(renewDone)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				if err := progress("running", "", 0); err != nil {
					cancelJob()
					return
				}
			}
		}
	}()
	n, downloadErr := a.fetch(jobCtx, job.Namespace, name, version, func(n int64) error { return progress("running", "", n) })
	cancelJob()
	<-renewDone
	status, msg := "complete", ""
	if downloadErr != nil {
		status = "failed"
		msg = downloadErr.Error()
	}
	reportErr := progress(status, msg, n)
	_ = a.Heartbeat(ctx)
	if downloadErr != nil {
		return true, downloadErr
	}
	return true, reportErr
}
func (a *Agent) fetch(ctx context.Context, ns, name, version string, progress func(int64) error) (int64, error) {
	raw, err := a.Client.GetArtifact(ctx, ns, name, version)
	if err != nil {
		return 0, err
	}
	var detail struct {
		Manifest   manifest.Manifest `json:"manifest"`
		Signatures []struct {
			Envelope signing.Envelope `json:"envelope"`
		} `json:"signatures"`
	}
	if err = json.Unmarshal(raw, &detail); err != nil {
		return 0, err
	}
	if err := detail.Manifest.Validate(); err != nil {
		return 0, err
	}
	report := compatibility.Evaluate(detail.Manifest, a.Profile)
	if report.Status != "COMPATIBLE" && report.Status != "COMPATIBLE_WITH_WARNINGS" {
		return 0, fmt.Errorf("host compatibility policy: %s", report.Status)
	}
	if a.RequireSignatures {
		raw, err := a.Client.DoJSON(ctx, "GET", "/api/v1/publishers", nil)
		if err != nil {
			return 0, err
		}
		var list struct {
			Items []struct {
				ID      string     `json:"key_id"`
				Public  string     `json:"public_key"`
				Revoked *time.Time `json:"revoked_at"`
			} `json:"items"`
		}
		if err = json.Unmarshal(raw, &list); err != nil {
			return 0, err
		}
		keys := map[string]ed25519.PublicKey{}
		for _, key := range list.Items {
			b, err := base64.StdEncoding.DecodeString(key.Public)
			if err == nil && key.Revoked == nil && len(b) == 32 {
				keys[key.ID] = b
			}
		}
		verified := false
		for _, sig := range detail.Signatures {
			if signing.Verify(detail.Manifest, sig.Envelope, keys).Verified {
				verified = true
			}
		}
		if !verified {
			return 0, errors.New("no signature verified against current trusted publishers")
		}
	}
	var total int64
	seen := map[string]bool{}
	for _, r := range detail.Manifest.Resources {
		if !seen[r.Digest] {
			if r.Size > a.Cache.Quota-total {
				return 0, errors.New("complete artifact exceeds host cache quota")
			}
			total += r.Size
			seen[r.Digest] = true
		}
	}
	var bytes int64
	for _, r := range detail.Manifest.Resources {
		if _, err := a.Cache.Fetch(ctx, a.Client, r.Digest, r.Size); err != nil {
			return bytes, err
		}
		bytes += r.Size
		if err := progress(bytes); err != nil {
			return bytes, err
		}
	}
	return bytes, nil
}
