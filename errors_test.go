package bivrotha

import "testing"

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
