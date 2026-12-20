package bivrotha

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func testEnvelope(id string) SignedEnvelope {
	return SignedEnvelope{ID: id, Type: "acme.form.submitted", OccurredAt: "2026-12-19T10:00:00Z", Person: &EnvelopePerson{ID: "acc_1"}}
}

func TestSendEnvelopesSignsTheRawBodyAndReturnsPerItemResults(t *testing.T) {
	var body, sig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body, sig = string(b), r.Header.Get(WebhookSignatureHeader)
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"accepted":1,"results":[{"id":"a","status":"accepted","events":1},{"id":"b","status":"ignored","events":0}]}`))
	}))
	defer srv.Close()
	now := time.Unix(1766138400, 0)
	got, err := SendEnvelopes(context.Background(), srv.Client(), srv.URL, "whsec", []SignedEnvelope{testEnvelope("a"), testEnvelope("b")}, now)
	if err != nil || len(got) != 2 || got[0].Status != "accepted" || got[1].Status != "ignored" {
		t.Fatalf("%v %+v", err, got)
	}
	var sent []map[string]any
	if json.Unmarshal([]byte(body), &sent) != nil || len(sent) != 2 {
		t.Fatalf("a batch is posted as an array: %s", body)
	}
	if !VerifyWebhook("whsec", []byte(body), sig, 0, now) {
		t.Fatalf("signature %q does not sign the body", sig)
	}
}

func TestSendEnvelopesRefusesAnEmptyOrOversizedBatchWithoutARequest(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()
	big := make([]SignedEnvelope, MaxEnvelopeBatch+1)
	for _, batch := range [][]SignedEnvelope{nil, big} {
		_, err := SendEnvelopes(context.Background(), srv.Client(), srv.URL, "s", batch, time.Time{})
		var e *Error
		if !errors.As(err, &e) || e.Code != "too_many" {
			t.Fatalf("err %v", err)
		}
	}
	if called {
		t.Fatal("no request is made for a batch outside 1 to 100")
	}
}

// signedEnvelopeBatch cases of sdk/conformance.json (IN-41).
func TestSignedEnvelopeBatchConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		SignedEnvelopeBatch struct {
			Cases []struct {
				Name      string           `json:"name"`
				Envelopes int              `json:"envelopes"`
				Status    int              `json:"status"`
				Answer    json.RawMessage  `json:"answer"`
				Returns   []EnvelopeResult `json:"returns"`
				Error     string           `json:"error"`
				Request   json.RawMessage  `json:"request"`
			} `json:"cases"`
		} `json:"signedEnvelopeBatch"`
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	for _, c := range whole.SignedEnvelopeBatch.Cases {
		t.Run(c.Name, func(t *testing.T) {
			called := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(max(c.Status, 200))
				_, _ = w.Write(c.Answer)
			}))
			defer srv.Close()
			sent := make([]SignedEnvelope, c.Envelopes)
			for i := range sent {
				sent[i] = testEnvelope("e" + strconv.Itoa(i+1))
			}
			got, err := SendEnvelopes(context.Background(), srv.Client(), srv.URL, "s", sent, time.Time{})
			if c.Error != "" {
				var e *Error
				if !errors.As(err, &e) || e.Code != c.Error {
					t.Fatalf("want error %s, got %v", c.Error, err)
				}
			} else if err != nil || !reflect.DeepEqual(got, c.Returns) {
				t.Fatalf("got %+v %v, want %+v", got, err, c.Returns)
			}
			if string(c.Request) == "null" && called {
				t.Fatal("a request was made")
			}
		})
	}
}
