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

// AliasPair is one pair of AliasBatch: the anonymous id and the account it belongs to.
type AliasPair struct {
	AnonymousID string `json:"anonymousId"`
	AccountID   string `json:"accountId"`
	// ObservedAt is when the link was seen (RFC 3339, not in the future); empty means now.
	ObservedAt string `json:"observedAt,omitempty"`
}

// AliasBatchRow is the outcome of one pair of AliasBatch.
type AliasBatchRow struct {
	// Index is the position of the pair in the list you sent.
	Index int `json:"index"`
	// Status: merged, linked, noop, denied (no personalization consent for either id), conflict,
	// frozen or invalid.
	Status          string `json:"status"`
	ProfileID       string `json:"profileId,omitempty"`
	Merged          *bool  `json:"merged,omitempty"`
	AccountWasKnown *bool  `json:"accountWasKnown,omitempty"`
	EventsMoved     *int   `json:"eventsMoved,omitempty"`
	Error           *struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details,omitempty"`
	} `json:"error,omitempty"`
}

// AliasBatchResult is what AliasBatch returns: one row per pair, in order, and the count of each status.
type AliasBatchResult struct {
	Results []AliasBatchRow `json:"results"`
	Counts  map[string]int  `json:"counts"`
	// DryRun is true when nothing was changed.
	DryRun bool `json:"dryRun"`
}

// AliasBatchOptions are the options of AliasBatch.
type AliasBatchOptions struct {
	// DryRun changes nothing; each row says what would happen.
	DryRun bool
	// Purpose is the local consent check; empty means personalization.
	Purpose string
}

// AliasBatch joins many anonymous ids to accounts (POST /v1/alias/batch), 1000 pairs per request:
// longer lists are sent in chunks and the answers joined, Index counting over the whole list. Each
// pair is answered on its own, so a conflict in one never fails the others. Load the aliases first,
// then import the history. Like Alias it needs personalization consent: nil without it, nothing sent.
func (c *Client) AliasBatch(
	ctx context.Context, pairs []AliasPair, o AliasBatchOptions,
) (*AliasBatchResult, error) {
	if o.Purpose == "" {
		o.Purpose = "personalization"
	}
	if !c.allowed(o.Purpose) {
		return nil, nil
	}
	out := &AliasBatchResult{Results: []AliasBatchRow{}, Counts: map[string]int{
		"merged": 0, "linked": 0, "noop": 0, "denied": 0, "conflict": 0, "frozen": 0, "invalid": 0,
	}, DryRun: o.DryRun}
	for i := 0; i < len(pairs); i += 1000 {
		body := map[string]any{"pairs": pairs[i:min(i+1000, len(pairs))]}
		if o.DryRun {
			body["dryRun"] = true
		}
		var r AliasBatchResult
		if err := c.send(ctx, "POST", RouteAliasBatch, body, "", &r); err != nil {
			return nil, err
		}
		for _, row := range r.Results {
			row.Index += i
			out.Results = append(out.Results, row)
		}
		for k, n := range r.Counts {
			out.Counts[k] += n
		}
	}
	return out, nil
}
