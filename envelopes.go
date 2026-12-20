package bivrotha

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// MaxEnvelopeBatch is the most envelopes one request carries (the edge answers 400 too_many past it).
const MaxEnvelopeBatch = 100

// SignedEnvelope is one signed envelope; Type is "<product>.<object>.<verb>" or an unlisted type a
// source rule maps.
type SignedEnvelope struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	OccurredAt string `json:"occurred_at"`
	// Person is absent only for an envelope a catalog rule writes as a context fact (a campaign send or cost).
	Person *EnvelopePerson `json:"person,omitempty"`
	Org    *EnvelopeOrg    `json:"org,omitempty"`
	// ConsentRef names the consent receipt the sender holds for the person.
	ConsentRef string `json:"consent_ref,omitempty"`
	// AttributionID is the link, referral or campaign tracking id behind the event. Never an identity
	// key, and not the handoff Network ID.
	AttributionID string `json:"attribution_id,omitempty"`
	// NetworkID is the deprecated old name of AttributionID, still read; send AttributionID.
	NetworkID string         `json:"network_id,omitempty"`
	Purposes  []string       `json:"purposes,omitempty"`
	Context   map[string]any `json:"context,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

// EnvelopePerson is the person an envelope is about.
type EnvelopePerson struct {
	ID            string `json:"id"`
	AnonymousID   string `json:"anonymous_id,omitempty"`
	Email         string `json:"email,omitempty"`
	EmailVerified *bool  `json:"email_verified,omitempty"`
}

// EnvelopeOrg is the sender's own organization id and name.
type EnvelopeOrg struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// EnvelopeResult is what became of one envelope of a batch.
type EnvelopeResult struct {
	ID     string `json:"id"`
	Status string `json:"status"` // accepted, ignored or invalid
	Events int    `json:"events"`
	Error  string `json:"error,omitempty"`
	// Lane is "anonymous" when the consent lane counted the event and did not profile it.
	Lane   string `json:"lane,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// SendEnvelopes sends signed envelopes to a connector source (the ingestUrl of POST /integrations),
// signed with the source's secret. A batch is 1 to MaxEnvelopeBatch envelopes in one request and is
// not atomic: read the per-item results, one per envelope in request order. A single envelope that
// the consent lane did not keep comes back with Lane "anonymous". A refused request (401, 400
// too_many) is an *Error; an empty or oversized batch is refused without a request. A nil client is
// http.DefaultClient and a zero now is the current time.
func SendEnvelopes(ctx context.Context, client *http.Client, ingestURL, secret string, envelopes []SignedEnvelope, now time.Time) ([]EnvelopeResult, error) {
	if len(envelopes) == 0 || len(envelopes) > MaxEnvelopeBatch {
		return nil, newError(400, fmt.Sprintf(`{"error":"too_many","message":"a batch holds 1 to %d envelopes, got %d"}`, MaxEnvelopeBatch, len(envelopes)))
	}
	var body []byte
	var err error
	if len(envelopes) == 1 {
		body, err = json.Marshal(envelopes[0])
	} else {
		body, err = json.Marshal(envelopes)
	}
	if err != nil {
		return nil, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ingestURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(WebhookSignatureHeader, SignWebhook(secret, body, now))
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, newError(res.StatusCode, string(raw))
	}
	var answer struct {
		Accepted int              `json:"accepted"`
		Results  []EnvelopeResult `json:"results"`
		Warnings []struct {
			Code string `json:"code"`
		} `json:"warnings"`
	}
	_ = json.Unmarshal(raw, &answer) // an unreadable 2xx body is an answer with nothing in it
	if answer.Results != nil {
		return answer.Results, nil
	}
	one := EnvelopeResult{ID: envelopes[0].ID, Status: "accepted", Events: answer.Accepted}
	if len(answer.Warnings) > 0 {
		one.Lane, one.Reason = "anonymous", answer.Warnings[0].Code
	}
	return []EnvelopeResult{one}, nil
}
