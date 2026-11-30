package cache

import (
	"bytes"
	"context"
	"fmt"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
	"github.com/microvm-registry/microvm-registry/pkg/client"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestPersistentCacheResumesVerifiesAndEvicts(t *testing.T) {
	body := bytes.Repeat([]byte("disk-data"), 1024)
	digest := manifest.DigestBytes(body)
	var calls atomic.Int32
	var ranges atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			w.Write(body[:1024])
			return
		}
		if r.Header.Get("Range") != "" {
			ranges.Add(1)
		}
		http.ServeContent(w, r, "disk", time.Time{}, bytes.NewReader(body))
	}))
	defer srv.Close()
	dir := t.TempDir()
	c, err := Open(dir, int64(len(body)*2))
	if err != nil {
		t.Fatal(err)
	}
	cl := client.New(srv.URL, "test-token")
	hit, err := c.Fetch(context.Background(), cl, digest, int64(len(body)))
	if err != nil || hit || ranges.Load() != 1 {
		t.Fatal("resumption", hit, err, ranges.Load())
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c, err = Open(dir, int64(len(body)*2))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hit, err = c.Fetch(context.Background(), cl, digest, int64(len(body)))
	if err != nil || !hit || calls.Load() != 2 {
		t.Fatal("cache reuse", hit, err, calls.Load())
	}
	path, _ := c.Store.ObjectPath(digest)
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	hit, err = c.Fetch(context.Background(), cl, digest, int64(len(body)))
	if err != nil || hit {
		t.Fatal("corruption not recovered", err)
	}
	if err = c.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("prune failed")
	}
	if _, err := Open(dir, int64(len(body))); err == nil {
		t.Fatal("allowed concurrent process cache access")
	}
	_ = filepath.Separator
}
