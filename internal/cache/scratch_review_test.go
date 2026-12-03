package cache

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/pkg/client"
)

func diskBytes(root string) int64 {
	var total int64
	seen := map[uint64]bool{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			if st, err := d.Info(); err == nil {
				ino := st.Sys().(*syscall.Stat_t).Ino
				if !seen[ino] {
					seen[ino] = true
					total += st.Size()
				}
			}
		}
		return nil
	})
	return total
}

// Peak on-disk usage of a single miss versus the configured quota.
func TestScratchMissPeakDisk(t *testing.T) {
	body := bytes.Repeat([]byte("snapshot-memory!"), (32<<20)/16) // 32 MiB
	digest := manifest.DigestBytes(body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "m", time.Time{}, bytes.NewReader(body))
	}))
	defer srv.Close()
	dir := t.TempDir()
	c, err := Open(dir, int64(len(body))) // quota exactly the object size
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var peak atomic.Int64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if n := diskBytes(dir); n > peak.Load() {
				peak.Store(n)
			}
		}
	}()
	if _, err := c.Fetch(context.Background(), client.New(srv.URL, "t"), digest, int64(len(body))); err != nil {
		t.Fatal(err)
	}
	close(stop)
	<-done
	t.Logf("quota=%d peak on-disk=%d (%.2fx quota)", c.Quota, peak.Load(), float64(peak.Load())/float64(c.Quota))

	// Evicting an object that a VMM still has open: accounting drops to zero,
	// but the inode (and its blocks) stays allocated.
	p, _ := c.Store.ObjectPath(digest)
	f, _ := os.Open(p)
	defer f.Close()
	if err := c.Prune(); err != nil {
		t.Fatal(err)
	}
	n, _ := io.Copy(io.Discard, f)
	t.Logf("after prune: cache stats bytes=%v, open fd still reads %d bytes", c.Stats()["bytes"], n)
}

// Pruning for resource N does not pin the artifact's other resources.
func TestScratchPruneEvictsSiblingResource(t *testing.T) {
	r1 := bytes.Repeat([]byte("1"), 50)
	x := bytes.Repeat([]byte("x"), 40)
	r2 := bytes.Repeat([]byte("2"), 50)
	bodies := map[string][]byte{manifest.DigestBytes(r1): r1, manifest.DigestBytes(x): x, manifest.DigestBytes(r2): r2}
	gets := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := filepath.Base(r.URL.Path)
		gets[d]++
		http.ServeContent(w, r, "o", time.Time{}, bytes.NewReader(bodies[d]))
	}))
	defer srv.Close()
	c, _ := Open(t.TempDir(), 100)
	defer c.Close()
	cl := client.New(srv.URL, "t")
	ctx := context.Background()
	c.Fetch(ctx, cl, manifest.DigestBytes(r1), 50)
	c.Fetch(ctx, cl, manifest.DigestBytes(x), 40)
	p1, _ := c.Store.ObjectPath(manifest.DigestBytes(r1))
	old := time.Now().Add(-time.Hour)
	os.Chtimes(p1, old, old) // r1 is least recently used
	// Agent fetches artifact [r2, r1]; 50+50 <= quota so the agent pre-check passes.
	c.Fetch(ctx, cl, manifest.DigestBytes(r2), 50)
	hit, _ := c.Fetch(ctx, cl, manifest.DigestBytes(r1), 50)
	t.Logf("r1 hit on second use=%v, r1 GETs=%d, x evicted too: stats=%v", hit, gets[manifest.DigestBytes(r1)], c.Stats())
}
