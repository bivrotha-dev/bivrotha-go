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
