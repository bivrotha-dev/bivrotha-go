package bivrotha

import (
	"context"
	"errors"
)

// LookalikeOptions are the optional fields of POST /v1/lookalike. Nothing is attached for you:
// without Subject and Consent the query is anonymous and context-only.
type LookalikeOptions struct {
	Subject  map[string]string `json:"subject,omitempty"`
	Consent  map[string]any    `json:"consent,omitempty"`
	Scope    string            `json:"scope,omitempty"` // site, network or auto
	Outcomes []string          `json:"outcomes,omitempty"`
	Explain  *bool             `json:"explain,omitempty"` // nil = server default; set to send false explicitly
}

// LookalikeScoreOptions name who is scored: a known subject or a context.
type LookalikeScoreOptions struct {
	Subject map[string]string `json:"subject,omitempty"`
	Context map[string]any    `json:"context,omitempty"`
	Explain *bool             `json:"explain,omitempty"` // nil = server default
}

// Lookalike returns what visitors like this one went on to do (docs/lookalikes.md): conversion,
// AOV, categories, next items, channel and send hour over >= 50 similar past visitors, never ids.
// lctx is the first request and session (referrer, utm, userAgent, landingUrl, localHour, events).
func (c *Client) Lookalike(ctx context.Context, lctx map[string]any, o LookalikeOptions) (map[string]any, error) {
	body := struct {
		LookalikeOptions
		Context map[string]any `json:"context,omitempty"`
	}{o, lctx}
	var out map[string]any
	err := c.send(ctx, "POST", RouteLookalike, body, "", &out)
	return out, err
}

// LookalikeScore is the similarity of a subject or context to a seed: {"score", "percentile"}.
func (c *Client) LookalikeScore(ctx context.Context, seed string, o LookalikeScoreOptions) (map[string]any, error) {
	if seed == "" {
		return nil, errors.New("bivrotha: LookalikeScore: seed is required")
	}
	body := struct {
		Seed string `json:"seed"`
		LookalikeScoreOptions
	}{seed, o}
	var out map[string]any
	err := c.send(ctx, "POST", RouteLookalikeScore, body, "", &out)
	return out, err
}
