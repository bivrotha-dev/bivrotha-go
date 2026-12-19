package bivrotha

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Headers of a Bivrotha webhook delivery.
const (
	WebhookSignatureHeader = "X-Bivrotha-Signature"
	WebhookEventHeader     = "X-Bivrotha-Event"
	WebhookDeliveryHeader  = "X-Bivrotha-Delivery"
)

// DefaultWebhookTolerance is the largest clock difference VerifyWebhook and ConstructEvent accept.
const DefaultWebhookTolerance = 5 * time.Minute

func webhookMAC(secret, msg string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

// SignWebhook is the signature header value for body at time t:
// t=<unix>,v1=<hex hmac-sha256 of "<t>.<body>">.
func SignWebhook(secret string, body []byte, t time.Time) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	return "t=" + ts + ",v1=" + webhookMAC(secret, ts+"."+string(body))
}

// VerifyWebhook reports whether header signs body and its timestamp is within tolerance of now
// (0 = DefaultWebhookTolerance). Any v1 may match: while a secret is rotated the header carries
// one v1 per secret. Verify against the raw body, before any JSON parsing.
func VerifyWebhook(secret string, body []byte, header string, tolerance time.Duration, now time.Time) bool {
	if tolerance <= 0 {
		tolerance = DefaultWebhookTolerance
	}
	var ts string
	var v1s []string
	for _, p := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		switch {
		case !ok:
		case k == "t":
			ts = v
		case k == "v1" && v != "":
			v1s = append(v1s, v)
		}
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(v1s) == 0 {
		return false
	}
	if d := now.Sub(time.Unix(t, 0)); d > tolerance || d < -tolerance {
		return false
	}
	want := webhookMAC(secret, ts+"."+string(body))
	for _, v := range v1s {
		if hmac.Equal([]byte(v), []byte(want)) {
			return true
		}
	}
	return false
}

// WebhookEvent is a verified webhook. Family is "" for a type this SDK version does not know.
type WebhookEvent struct {
	// Type is the event type, e.g. "key.rotate" or "audience_entered".
	Type string
	// Family is data, management, alert, incident or journey.
	Family string
	// DeliveryID is the X-Bivrotha-Delivery id (stable across retries); "" when the sender names none.
	DeliveryID string
	// Data is the raw JSON body: unmarshal it into the struct for Type.
	Data json.RawMessage
}

// WebhookOptions tune ConstructEvent; the zero value is the default.
type WebhookOptions struct {
	// Tolerance is the largest clock difference accepted (default 5 minutes).
	Tolerance time.Duration
	// Now is the current time (tests); zero = time.Now().
	Now time.Time
	// Signature is used when header is nil: the X-Bivrotha-Signature value.
	Signature string
	// Event is the type when the request names none (header nil, or no X-Bivrotha-Event).
	Event string
	// DeliveryID is the delivery id when the request names none.
	DeliveryID string
	// Strict makes an unknown type an error (webhook_unknown_type) instead of Family "".
	Strict bool
}

var webhookFamily, webhookSuccessor, webhookSample = func() (f, s, x map[string]string) {
	f, s, x = map[string]string{}, map[string]string{}, map[string]string{}
	for _, d := range webhookDefs {
		f[d.Type], x[d.Type] = d.Family, d.Sample
		if d.Successor != "" {
			s[d.Type] = d.Successor
		}
	}
	return f, s, x
}()

// WebhookTypes lists every webhook event type, sorted.
func WebhookTypes() []string {
	out := make([]string, 0, len(webhookFamily))
	for t := range webhookFamily {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// WebhookFamily is the family that sends typ ("" when the type is unknown).
func WebhookFamily(typ string) string { return webhookFamily[typ] }

// SampleWebhook is a sample JSON body of typ ("" when the type is unknown).
func SampleWebhook(typ string) string { return webhookSample[typ] }

func webhookError(status int, code, msg string) *Error {
	b, _ := json.Marshal(map[string]string{"error": code, "message": msg})
	return newError(status, string(b))
}

// webhookTypeOf tells the type of a body that carries no X-Bivrotha-Event (journey sends, or a
// bare signature).
func webhookTypeOf(body []byte) string {
	var b struct {
		Type       string          `json:"type"`
		Source     string          `json:"source"`
		Status     string          `json:"status"`
		Name       string          `json:"name"`
		Kind       string          `json:"kind"`
		ChangeID   json.RawMessage `json:"change_id"`
		Attributes map[string]any  `json:"attributes"`
	}
	if json.Unmarshal(body, &b) != nil {
		return ""
	}
	switch {
	case b.Type != "": // management envelope, incident
		return b.Type
	case b.Source == "bivrotha" && (b.Status == "firing" || b.Status == "resolved"):
		return "alert." + b.Status
	case b.Name == "journey.send":
		if _, failed := b.Attributes["reason"]; failed {
			return "journey.message_failed"
		}
		return "journey.message_sent"
	case b.Kind != "" && b.ChangeID != nil: // profile change
		return b.Kind
	}
	return ""
}

// ConstructEvent verifies a webhook and returns it with its type and family. Pass the raw body
// and the request headers (or nil with opts.Signature and opts.Event).
//
// The error is an *Error with Code webhook_signature_invalid (bad or missing signature, or a
// timestamp outside the tolerance), webhook_payload_invalid (the body is not JSON) or, with
// opts.Strict, webhook_unknown_type. The legacy sha256=<hmac of body> signature of status
// subscriptions made before 2026-12-19 is accepted. The deprecated segment_entered and
// segment_exited arrive as audience_entered and audience_exited. A type this SDK version does not
// know is returned with Family "", so a type added later never breaks a receiver.
func ConstructEvent(secret string, body []byte, header http.Header, opts *WebhookOptions) (*WebhookEvent, error) {
	var o WebhookOptions
	if opts != nil {
		o = *opts
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	sig := o.Signature
	if header != nil {
		sig = header.Get(WebhookSignatureHeader)
	}
	var ok bool
	if legacy, found := strings.CutPrefix(sig, "sha256="); found {
		ok = hmac.Equal([]byte(legacy), []byte(webhookMAC(secret, string(body))))
	} else {
		ok = VerifyWebhook(secret, body, sig, o.Tolerance, o.Now)
	}
	if !ok {
		return nil, webhookError(401, "webhook_signature_invalid",
			"webhook signature does not match the body, or its timestamp is outside the tolerance")
	}
	if !json.Valid(body) {
		return nil, webhookError(400, "webhook_payload_invalid", "webhook body is not JSON")
	}
	typ := header.Get(WebhookEventHeader) // Get on a nil Header is ""
	if typ == "" {
		typ = o.Event
	}
	if typ == "" {
		typ = webhookTypeOf(body)
	}
	if next, old := webhookSuccessor[typ]; old {
		typ = next
	}
	family := webhookFamily[typ]
	if typ == "" {
		return nil, webhookError(400, "webhook_unknown_type", "the webhook names no event type")
	}
	if family == "" && o.Strict {
		return nil, webhookError(400, "webhook_unknown_type", fmt.Sprintf("unknown webhook event type %s", typ))
	}
	id := header.Get(WebhookDeliveryHeader)
	if id == "" {
		id = o.DeliveryID
	}
	if id == "" && family == "management" {
		var env struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(body, &env)
		id = env.ID
	}
	return &WebhookEvent{Type: typ, Family: family, DeliveryID: id, Data: json.RawMessage(body)}, nil
}
