package bivrotha

// FLG-6: GET /v1/flags/stream (server-sent events) keeps the local ruleset current within seconds.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type flagStream struct {
	once sync.Once
	stop context.CancelFunc
	live atomic.Bool // a stream is connected and pushing changes
}

// sseEvent is one dispatched server-sent event.
type sseEvent struct{ Event, ID, Data string }

// readSSE calls fn for every event on r until r ends. Comments, retry fields and CRLF are handled.
func readSSE(r io.Reader, fn func(sseEvent)) error {
	br := bufio.NewReader(r)
	var ev sseEvent
	var data []string
	for {
		line, err := br.ReadString('\n')
		if err != nil && line == "" {
			if err == io.EOF {
				return nil
			}
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if data != nil {
				ev.Data = strings.Join(data, "\n")
				fn(ev)
			}
			ev, data = sseEvent{}, nil
		case strings.HasPrefix(line, ":"):
		default:
			k, v, _ := strings.Cut(line, ":")
			v = strings.TrimPrefix(v, " ")
			switch k {
			case "event":
				ev.Event = v
			case "id":
				ev.ID = v
			case "data":
				data = append(data, v)
			}
		}
	}
}

func (c *Client) startFlagStream() {
	c.stream.once.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		c.stream.stop = cancel
		go c.streamFlags(ctx)
	})
}

// Close stops the flag stream, if one was started. The client stays usable (TTL re-reads).
func (c *Client) Close() {
	c.stream.once.Do(func() {}) // a later flag call must not start a stream
	if c.stream.stop != nil {
		c.stream.stop()
	}
}

func (c *Client) streamFlags(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		healthy := false
		_ = c.streamFlagsOnce(ctx, &healthy)
		c.stream.live.Store(false)
		if healthy {
			backoff = time.Second
		}
		// The server closes streams every few minutes on purpose; reconnect with jittered backoff.
		wait := backoff/2 + time.Duration(rand.Int63n(int64(backoff)))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if backoff *= 2; backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (c *Client) streamFlagsOnce(ctx context.Context, healthy *bool) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.o.BaseURL+"/v1/flags/stream", nil)
	if err != nil {
		return err
	}
	if err := c.authorize(ctx, req); err != nil {
		return err
	}
	req.Header.Set("accept", "text/event-stream")
	c.mu.Lock()
	if c.flags != nil && c.flags.etag != "" {
		req.Header.Set("last-event-id", c.flags.etag)
	}
	c.mu.Unlock()
	hc := *c.o.HTTP
	hc.Timeout = 0 // a stream is long-lived; ctx ends it
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("bivrotha: flags stream status %d", res.StatusCode)
	}
	c.stream.live.Store(true)
	return readSSE(res.Body, func(ev sseEvent) {
		if ev.Event == "flags" && c.applyFlags([]byte(ev.Data), ev.ID) == nil {
			*healthy = true
		}
	})
}
