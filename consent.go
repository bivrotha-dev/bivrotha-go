package bivrotha

import (
	"context"
	"net/url"
	"strings"
)

// Consent returns the stored consent of the person subject belongs to (GET /v1/consent/{subject}):
// answers recorded on any linked id count, per scope the newest answer wins and a denial wins a tie.
// The result has subject, ids, found, purposes, denied, answers and receipts.
func (c *Client) Consent(ctx context.Context, subject string) (map[string]any, error) {
	// ':' is escaped too, so an id like "account:a" stays one opaque path segment.
	seg := strings.ReplaceAll(url.PathEscape(subject), ":", "%3A")
	var out map[string]any
	err := c.send(ctx, "GET", strings.Replace(RouteConsent, "{subject}", seg, 1), nil, "", &out)
	return out, err
}
