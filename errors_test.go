package bivrotha

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestErrorParsesAPIShape(t *testing.T) {
	e := newError(400, `{"error":"invalid_request","message":"bad",`+
		`"fields":[{"path":"x","rule":"r"}],"requestId":"rq","docs":"https://d"}`)
	if e.Code != "invalid_request" || e.Message != "bad" || e.RequestID != "rq" || e.Docs != "https://d" {
		t.Fatalf("%+v", e)
	}
	if len(e.Fields) != 1 || e.Fields[0].Path != "x" || e.Retryable() {
		t.Fatalf("%+v", e)
	}
	if p := newError(503, "down"); p.Code != "http_503" || p.Message != "down" || !p.Retryable() {
		t.Fatalf("%+v", p)
	}
}

func TestRetryableAndRetryAfterComeFromTheBody(t *testing.T) {
	e := newError(429, `{"error":"rate_limited","retryable":true,"retryAfter":12}`)
	if !e.Retryable() || e.RetryAfter != 12 {
		t.Fatalf("429 body: %+v", e)
	}
	if newError(503, `{"error":"profile_unavailable","retryable":false}`).Retryable() {
		t.Fatal("the body says not retryable, a 503 must not be")
	}
	if !newError(400, `{"error":"x","retryable":true}`).Retryable() {
		t.Fatal("the body says retryable, a 400 must be")
	}
	if old := newError(502, `{"error":"upstream_error"}`); !old.Retryable() || old.RetryAfter != 0 {
		t.Fatalf("an older body falls back to the status: %+v", old)
	}
}

// OP-45: a 429 quota_exceeded is never retried and carries its detail; rate_limited is retried.
func TestQuotaExceededIsNotRetried(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "1080000")
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"error":"quota_exceeded","meter":"accepted_events","scope":"plan","limit":100000,` +
				`"used":100000,"resetsAt":"2027-01-01T00:00:00Z","upgradeUrl":"https://app.bivrotha.com/billing"}`))
		case 2, 4:
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"error":"rate_limited","retryable":true,"retryAfter":1}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "k", Sleep: func(time.Duration) {}})
	err := c.send(context.Background(), "GET", "/v1/x", nil, "", nil)
	var e *Error
	if !errors.As(err, &e) || !errors.Is(err, ErrQuotaExceeded) || n.Load() != 1 {
		t.Fatalf("err=%v requests=%d", err, n.Load())
	}
	if e.Meter != "accepted_events" || e.Scope != "plan" || e.Limit != 100000 || e.Used != 100000 ||
		e.ResetsAt != "2027-01-01T00:00:00Z" || e.UpgradeURL != "https://app.bivrotha.com/billing" ||
		e.Retryable() || e.RetryAfter != 1080000 {
		t.Fatalf("%+v", e)
	}
	if err := c.send(context.Background(), "GET", "/v1/x", nil, "", nil); err != nil || n.Load() != 3 {
		t.Fatalf("rate_limited should be retried: err=%v requests=%d", err, n.Load())
	}
	if newError(429, `{"error":"quota_exceeded"}`).Retryable() {
		t.Fatal("an older server's quota_exceeded must not be retryable")
	}
}
