package bivrotha

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type webhookCase struct {
	Name      string            `json:"name"`
	Secret    string            `json:"secret"`
	Now       int64             `json:"now"`
	Signature string            `json:"signature"`
	Skew      int64             `json:"skew"`
	Tamper    bool              `json:"tamper"`
	Bare      bool              `json:"bare"`
	Strict    bool              `json:"strict"`
	Event     string            `json:"event"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	Expect    struct {
		Type       string  `json:"type"`
		Family     *string `json:"family"`
		DeliveryID *string `json:"deliveryId"`
		Error      string  `json:"error"`
	} `json:"expect"`
}

// The one conformance file: sdk/conformance.json upstream, testdata/ in the mirror.
func webhookCases(t *testing.T) []webhookCase {
	t.Helper()
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		raw, err = os.ReadFile("../conformance.json")
	}
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Webhooks struct {
			Cases []webhookCase `json:"cases"`
		} `json:"webhooks"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Webhooks.Cases) == 0 {
		t.Fatal("no webhook conformance cases")
	}
	return f.Webhooks.Cases
}

func TestWebhookConformance(t *testing.T) {
	for _, c := range webhookCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			now := time.Unix(c.Now, 0)
			body := []byte(c.Body)
			var sig string
			switch c.Signature {
			case "v1":
				sig = SignWebhook(c.Secret, body, now.Add(time.Duration(c.Skew)*time.Second))
			case "v1_overlap": // a rotation: one v1 for a secret the receiver no longer holds, one for its own
				at := now.Add(time.Duration(c.Skew) * time.Second)
				sig = SignWebhook("the old secret", body, at) + ",v1=" + strings.Split(SignWebhook(c.Secret, body, at), ",v1=")[1]
			case "bad":
				sig = SignWebhook("another secret", body, now)
			case "sha256":
				m := hmac.New(sha256.New, []byte(c.Secret))
				m.Write(body)
				sig = "sha256=" + hex.EncodeToString(m.Sum(nil))
			}
			if c.Tamper {
				body = append([]byte(nil), body...)
				body[len(body)-2] ^= 1
			}
			opts := &WebhookOptions{Now: now, Strict: c.Strict}
			var h http.Header
			if c.Bare {
				opts.Signature, opts.Event = sig, c.Event
			} else {
				h = http.Header{}
				for k, v := range c.Headers {
					h.Set(k, v)
				}
				if sig != "" {
					h.Set(WebhookSignatureHeader, sig)
				}
			}
			ev, err := ConstructEvent(c.Secret, body, h, opts)
			if c.Expect.Error != "" {
				var e *Error
				if !errors.As(err, &e) || e.Code != c.Expect.Error {
					t.Fatalf("error = %v, want code %s", err, c.Expect.Error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			family, id := "", ""
			if c.Expect.Family != nil {
				family = *c.Expect.Family
			}
			if c.Expect.DeliveryID != nil {
				id = *c.Expect.DeliveryID
			}
			if ev.Type != c.Expect.Type || ev.Family != family || ev.DeliveryID != id {
				t.Fatalf("got %s/%s/%s, want %s/%s/%s", ev.Type, ev.Family, ev.DeliveryID, c.Expect.Type, family, id)
			}
			if string(ev.Data) != c.Body {
				t.Fatalf("data = %s", ev.Data)
			}
		})
	}
}

func TestVerifyWebhookWindowAndRotation(t *testing.T) {
	at := time.Unix(1000, 0)
	sig := SignWebhook("s", []byte("{}"), at)
	if !VerifyWebhook("s", []byte("{}"), sig, 0, at) || !VerifyWebhook("s", []byte("{}"), sig, 0, at.Add(5*time.Minute)) {
		t.Fatal("a fresh signature must verify")
	}
	if VerifyWebhook("s", []byte("{}"), sig, 0, at.Add(5*time.Minute+time.Second)) {
		t.Fatal("a stale signature must not verify")
	}
	if VerifyWebhook("other", []byte("{}"), sig, 0, at) || VerifyWebhook("s", []byte("{}"), "", 0, at) || VerifyWebhook("s", []byte("{}"), "v1=abc", 0, at) {
		t.Fatal("a wrong, missing or malformed signature must not verify")
	}
	both := sig + ",v1=" + SignWebhook("new", []byte("{}"), at)[len("t=1000,v1="):]
	if !VerifyWebhook("new", []byte("{}"), both, 0, at) || !VerifyWebhook("s", []byte("{}"), both, 0, at) {
		t.Fatal("either secret must verify during a rotation")
	}
}

func TestWebhookCatalog(t *testing.T) {
	types := WebhookTypes()
	if len(types) < 17 {
		t.Fatalf("%d webhook types", len(types))
	}
	if WebhookFamily("key.rotate") != "management" || WebhookFamily("audience_entered") != "data" || WebhookFamily("nope") != "" {
		t.Fatal("families")
	}
	for _, typ := range types {
		if !json.Valid([]byte(SampleWebhook(typ))) {
			t.Fatalf("sample of %s is not JSON", typ)
		}
	}
	body := []byte(SampleWebhook("key.rotate"))
	at := time.Unix(50, 0)
	ev, err := ConstructEvent("s", body, nil, &WebhookOptions{Now: at, Signature: SignWebhook("s", body, at)})
	if err != nil || ev.Type != "key.rotate" || ev.DeliveryID == "" {
		t.Fatalf("%+v %v", ev, err)
	}
}
