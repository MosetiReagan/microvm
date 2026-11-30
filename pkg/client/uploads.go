package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

func (c *Client) PushResumable(ctx context.Context, f *os.File, id string, progress func(string, int64, int64)) (json.RawMessage, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	if id == "" {
		b, err := c.DoJSON(ctx, "POST", "/api/v1/uploads", map[string]int64{"size_bytes": size})
		if err != nil {
			return nil, err
		}
		var x struct{ ID string }
		if err = json.Unmarshal(b, &x); err != nil {
			return nil, err
		}
		id = x.ID
	}
	path := "/api/v1/uploads/" + id
	var offset int64
	state, err := c.DoJSON(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var status struct {
		Offset int64 `json:"offset"`
		Size   int64 `json:"size_bytes"`
	}
	if err = json.Unmarshal(state, &status); err != nil {
		return nil, err
	}
	if status.Size != size {
		return nil, fmt.Errorf("upload size differs from local file")
	}
	offset = status.Offset
	if progress != nil {
		progress(id, offset, size)
	}
	buf := make([]byte, 8<<20)
	failures := 0
	for offset < size {
		if _, err = f.Seek(offset, io.SeekStart); err != nil {
			return nil, err
		}
		n, err := io.ReadFull(f, buf[:min(int64(len(buf)), size-offset)])
		if err != nil {
			return nil, err
		}
		chunk := buf[:n]
		hash := sha256.Sum256(chunk)
		req, err := http.NewRequestWithContext(ctx, "PATCH", c.BaseURL+path, bytes.NewReader(chunk))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
		req.Header.Set("X-Chunk-SHA256", hex.EncodeToString(hash[:]))
		resp, err := c.HTTP.Do(req)
		if err == nil {
			data, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if e != nil {
				err = e
			} else if resp.StatusCode != 200 {
				err = fmt.Errorf("upload chunk HTTP %d: %s", resp.StatusCode, data)
			} else {
				var ack struct{ Offset int64 }
				err = json.Unmarshal(data, &ack)
				if err == nil {
					offset = ack.Offset
					failures = 0
				}
			}
		}
		if err != nil {
			failures++
			if failures > 3 {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(failures) * time.Second):
			}
			b, e := c.DoJSON(ctx, "GET", path, nil)
			if e != nil {
				return nil, e
			}
			if e = json.Unmarshal(b, &status); e != nil {
				return nil, e
			}
			offset = status.Offset
		}
		if progress != nil {
			progress(id, offset, size)
		}
	}
	return c.DoJSON(ctx, "POST", path+"/publish", nil)
}
