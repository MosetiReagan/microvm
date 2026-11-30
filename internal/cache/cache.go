// Package cache provides a persistent, verified host-local CAS with LRU eviction.
package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/microvm-registry/microvm-registry/internal/storage"
	"github.com/microvm-registry/microvm-registry/pkg/client"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Cache struct {
	Store          *storage.Filesystem
	Quota          int64
	mu             sync.Mutex
	lock           *os.File
	Hits, Misses   int64
	BytesPerSecond int64
}

func Open(root string, quota int64) (*Cache, error) {
	if quota < 1 {
		return nil, errors.New("cache quota must be positive")
	}
	store, err := storage.NewFilesystem(root)
	if err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(root, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("cache is in use by another agent")
	}
	c := &Cache{Store: store, Quota: quota, lock: lock}
	var stats struct{ Hits, Misses int64 }
	if b, err := os.ReadFile(filepath.Join(root, "stats.json")); err == nil {
		_ = json.Unmarshal(b, &stats)
		c.Hits = stats.Hits
		c.Misses = stats.Misses
	}
	return c, nil
}
func (c *Cache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, _ := json.Marshal(map[string]int64{"Hits": c.Hits, "Misses": c.Misses})
	_ = os.WriteFile(filepath.Join(c.Store.Root(), "stats.json"), b, 0600)
	return c.lock.Close()
}
func (c *Cache) Fetch(ctx context.Context, cl *client.Client, digest string, size int64) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if size < 0 || size > c.Quota {
		return false, errors.New("object exceeds cache quota")
	}
	if err := c.Store.Verify(digest, size); err == nil {
		c.Hits++
		path, _ := c.Store.ObjectPath(digest)
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		return true, nil
	}
	c.Misses++
	if err := c.prune(c.Quota - size); err != nil {
		return false, err
	}
	path, err := c.Store.ObjectPath(digest)
	if err != nil {
		return false, err
	}
	if _, err := os.Lstat(path); err == nil {
		if err := c.Store.Delete(digest); err != nil {
			return false, err
		}
	}
	partial := filepath.Join(c.Store.Root(), "staging", strings.TrimPrefix(digest, "sha256:")+".part")
	// Keep at most one resumable partial per serialized cache worker.
	staged, _ := filepath.Glob(filepath.Join(c.Store.Root(), "staging", "*.part"))
	for _, p := range staged {
		if p != partial {
			_ = os.Remove(p)
		}
	}
	if st, e := os.Stat(partial); e == nil && st.Size() == size {
		f, e := os.Open(partial)
		if e == nil {
			_, e = c.Store.Put(ctx, f, size, digest)
			f.Close()
			if e == nil {
				os.Remove(partial)
				return false, nil
			}
		}
		os.Remove(partial)
	}
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		f, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return false, err
		}
		st, _ := f.Stat()
		offset := st.Size()
		if offset > size {
			f.Truncate(0)
			offset = 0
		}
		f.Seek(offset, io.SeekStart)
		req, err := http.NewRequestWithContext(ctx, "GET", cl.BaseURL+"/api/v1/objects/"+digest, nil)
		if err != nil {
			f.Close()
			return false, err
		}
		req.Header.Set("Authorization", "Bearer "+cl.Token)
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := cl.HTTP.Do(req)
		if err == nil {
			if resp.StatusCode == 200 {
				f.Truncate(0)
				f.Seek(0, io.SeekStart)
				offset = 0
			} else if resp.StatusCode != 206 {
				resp.Body.Close()
				f.Close()
				return false, fmt.Errorf("object download HTTP %d", resp.StatusCode)
			}
			if resp.StatusCode == 206 && !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", offset)) {
				resp.Body.Close()
				f.Close()
				return false, errors.New("download range response mismatch")
			}
			var src io.Reader = io.LimitReader(resp.Body, size-offset+1)
			if c.BytesPerSecond > 0 {
				src = &pacedReader{ctx: ctx, r: src, rate: c.BytesPerSecond, start: time.Now()}
			}
			_, err = io.Copy(f, src)
			resp.Body.Close()
		}
		if err == nil {
			err = f.Sync()
		}
		f.Close()
		if err == nil {
			verify, e := os.Open(partial)
			if e != nil {
				return false, e
			}
			h := sha256.New()
			n, e := io.Copy(h, verify)
			verify.Close()
			if e == nil && n == size && "sha256:"+hex.EncodeToString(h.Sum(nil)) == digest {
				in, e := os.Open(partial)
				if e != nil {
					return false, e
				}
				_, e = c.Store.Put(ctx, in, size, digest)
				in.Close()
				if e == nil {
					os.Remove(partial)
				}
				return false, e
			}
			err = errors.New("download integrity mismatch")
			os.Remove(partial)
		}
		last = err
		timer := time.NewTimer(time.Duration(1<<attempt) * 100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, ctx.Err()
		case <-timer.C:
		}
	}
	return false, last
}

type pacedReader struct {
	ctx         context.Context
	r           io.Reader
	rate, total int64
	start       time.Time
}

func (p *pacedReader) Read(b []byte) (int, error) {
	if len(b) > 64<<10 {
		b = b[:64<<10]
	}
	n, e := p.r.Read(b)
	p.total += int64(n)
	delay := time.Duration(float64(p.total)/float64(p.rate)*float64(time.Second)) - time.Since(p.start)
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-p.ctx.Done():
			timer.Stop()
			return n, p.ctx.Err()
		case <-timer.C:
		}
	}
	return n, e
}

type entry struct {
	digest string
	size   int64
	at     time.Time
}

func (c *Cache) entries() ([]entry, int64, error) {
	items := []entry{}
	var total int64
	err := filepath.WalkDir(filepath.Join(c.Store.Root(), "objects", "sha256"), func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		items = append(items, entry{"sha256:" + d.Name(), st.Size(), st.ModTime()})
		total += st.Size()
		return nil
	})
	return items, total, err
}
func (c *Cache) prune(target int64) error {
	items, total, err := c.entries()
	if err != nil {
		return err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	for _, item := range items {
		if total <= target {
			break
		}
		if err := c.Store.Delete(item.digest); err != nil {
			return err
		}
		total -= item.size
	}
	return nil
}
func (c *Cache) Prune() error { c.mu.Lock(); defer c.mu.Unlock(); return c.prune(0) }
func (c *Cache) Stats() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	items, total, err := c.entries()
	return map[string]any{"objects": len(items), "bytes": total, "quota_bytes": c.Quota, "hits": c.Hits, "misses": c.Misses, "healthy": err == nil}
}
