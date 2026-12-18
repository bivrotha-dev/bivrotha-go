package bivrotha

// Revoke and the offline outbox (MOB-5).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// RevokeOptions: Purposes empty means all; Erase also deletes the subject's raw events.
type RevokeOptions struct {
	Purposes []string
	Erase    bool
}

// Revoke withdraws purposes for subject: collection stops and derived data is dropped.
func (c *Client) Revoke(ctx context.Context, subject string, o RevokeOptions) (map[string]any, error) {
	body := map[string]any{"subject": subject}
	if len(o.Purposes) > 0 {
		ps := make([]string, len(o.Purposes))
		for i, p := range o.Purposes {
			if w, ok := purposes[p]; ok {
				p = w
			}
			ps[i] = p
		}
		body["purposes"] = ps
	}
	if o.Erase {
		body["erase"] = true
	}
	var out map[string]any
	err := c.send(ctx, "POST", "/v1/consent/revoke", body, uuid(), &out)
	return out, err
}

type outboxItem struct {
	Path string          `json:"path"`
	Body json.RawMessage `json:"body"`
	Idem string          `json:"idem"`
}

func (c *Client) outboxFile() string { return filepath.Join(c.o.OfflineDir, "bivrotha-outbox.jsonl") }

// transient is true for network errors and retryable HTTP statuses.
func transient(err error) bool {
	var e *Error
	return !errors.As(err, &e) || e.Retryable()
}

// deliver POSTs with retries; with OfflineDir set a transient failure is kept on disk (with its
// idempotency key, so a replay never double-counts) instead of returned.
func (c *Client) deliver(ctx context.Context, path string, body any, idem string) error {
	err := c.send(ctx, "POST", path, body, idem, nil)
	if err == nil {
		if c.o.OfflineDir != "" {
			_, _ = c.FlushOffline(ctx)
		}
		return nil
	}
	if c.o.OfflineDir == "" || !transient(err) || ctx.Err() != nil {
		return err
	}
	raw, merr := json.Marshal(body)
	if merr != nil {
		return err
	}
	line, _ := json.Marshal(outboxItem{Path: path, Body: raw, Idem: idem})
	c.outbox.Lock()
	defer c.outbox.Unlock()
	f, ferr := os.OpenFile(c.outboxFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if ferr != nil {
		return err
	}
	defer f.Close()
	if _, werr := f.Write(append(line, '\n')); werr != nil {
		return err
	}
	return nil
}

// FlushOffline replays the outbox in order, stopping at the first transient failure; a permanent
// 4xx drops that entry. It returns how many entries are still waiting.
func (c *Client) FlushOffline(ctx context.Context) (int, error) {
	if c.o.OfflineDir == "" {
		return 0, nil
	}
	c.outbox.Lock()
	defer c.outbox.Unlock()
	f, err := os.Open(c.outboxFile())
	if os.IsNotExist(err) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	var items []outboxItem
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		var it outboxItem
		if json.Unmarshal(sc.Bytes(), &it) == nil {
			items = append(items, it)
		}
	}
	f.Close()
	left := items[:0:0]
	for i, it := range items {
		if err := c.send(ctx, "POST", it.Path, it.Body, it.Idem, nil); err != nil && transient(err) {
			left = items[i:]
			break
		}
	}
	tmp := c.outboxFile() + ".tmp"
	w, err := os.Create(tmp)
	if err != nil {
		return len(items), err
	}
	for _, it := range left {
		line, _ := json.Marshal(it)
		_, _ = w.Write(append(line, '\n'))
	}
	w.Close()
	return len(left), os.Rename(tmp, c.outboxFile())
}
