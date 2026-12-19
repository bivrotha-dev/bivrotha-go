package bivrotha

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// ProfileOptions narrows GET /v1/profiles/{subject}. Purpose defaults to personalization.
type ProfileOptions struct {
	Purpose string
	Include []string // sections, e.g. features, preferences, audiences
	Keys    []string // globs over <section>.<key> (interest.fashion/*, trait.plan)
	Explain bool     // add why each value is there (PRO-4)
}

// Profile returns the profile document (PRO-1). An unknown subject is {"known": false}.
func (c *Client) Profile(
	ctx context.Context, subject string, o ProfileOptions,
) (map[string]any, error) {
	if o.Purpose == "" {
		o.Purpose = "personalization"
	}
	q := url.Values{"purpose": {o.Purpose}}
	if len(o.Include) > 0 {
		q.Set("include", strings.Join(o.Include, ","))
	}
	if len(o.Keys) > 0 {
		q.Set("keys", strings.Join(o.Keys, ","))
	}
	if o.Explain {
		q.Set("explain", "1")
	}
	path := strings.Replace(RouteProfile, "{subject}", url.PathEscape(subject), 1) + "?" + q.Encode()
	var out map[string]any
	err := c.send(ctx, "GET", path, nil, "", &out)
	var he *Error
	if errors.As(err, &he) && he.Status == 404 {
		return map[string]any{"known": false}, nil
	}
	return out, err
}

// AliasResult is what POST /v1/alias did.
type AliasResult struct {
	ProfileID       string `json:"profileId"`
	Merged          bool   `json:"merged"`
	AccountWasKnown bool   `json:"accountWasKnown"`
	EventsMoved     int    `json:"eventsMoved"`
}

// Alias joins an anonymous id to an account at login (ID-2) and says what happened. It returns
// nil without a call when purpose is not consented; a shared-device clash is a 409 *Error.
func (c *Client) Alias(
	ctx context.Context, anonymousID, accountID, purpose string,
) (*AliasResult, error) {
	if !c.allowed(purpose) {
		return nil, nil
	}
	var out AliasResult
	body := map[string]string{"anonymousId": anonymousID, "accountId": accountID}
	if err := c.send(ctx, "POST", RouteAlias, body, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EventFate says whether an event arrived: {"event": {"id", "status", "reason", ...}}.
func (c *Client) EventFate(ctx context.Context, eventID string) (map[string]any, error) {
	var out map[string]any
	path := strings.Replace(RouteEventFate, "{id}", url.PathEscape(eventID), 1)
	err := c.send(ctx, "GET", path, nil, "", &out)
	return out, err
}

// RecentEvents lists the newest events of the property by status and subject (P0-3).
// Empty strings and limit 0 leave that filter out.
func (c *Client) RecentEvents(
	ctx context.Context, status, subject string, limit int,
) (map[string]any, error) {
	q := url.Values{}
	if status != "" {
		q.Set("status", status)
	}
	if subject != "" {
		q.Set("subject", subject)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := RouteEvents
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out map[string]any
	err := c.send(ctx, "GET", path, nil, "", &out)
	return out, err
}
