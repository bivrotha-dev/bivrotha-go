package bivrotha

import (
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func prefPath(subject string) string {
	return strings.Replace(RouteProfilePreferences, "{subject}", url.PathEscape(subject), 1)
}

// GetPreferences returns the subject's stated preferences document.
func (c *Client) GetPreferences(ctx context.Context, subject string) (map[string]any, error) {
	var out map[string]any
	err := c.send(ctx, "GET", prefPath(subject), nil, "", &out)
	return out, err
}

// SetPreferences writes stated preferences (PREF-1); a nil value clears that key. It needs the
// personalization purpose and returns false without a call when that is not granted.
func (c *Client) SetPreferences(ctx context.Context, subject string, values map[string]any) (bool, error) {
	if !c.allowed("personalization") {
		return false, nil
	}
	return true, c.send(ctx, "PUT", prefPath(subject), map[string]any{"values": values}, uuid(), nil)
}

// ClearPreferences removes every stated preference of the subject.
func (c *Client) ClearPreferences(ctx context.Context, subject string) (map[string]any, error) {
	var out map[string]any
	err := c.send(ctx, "DELETE", prefPath(subject), nil, "", &out)
	return out, err
}

// SizeEntry is one entry of the `sizes` preference (PF-72): a size in one garment domain. At most
// 100 entries, none twice. Domain is shoes (or footwear), tops, bottoms, dresses or outerwear; Value
// is the size as written in its system (1 to 32 characters); System is us, uk, eu, fr, it, jp, au,
// intl, alpha, cm, in or mondopoint (empty: the catalog's or org's system is assumed); Scale is
// mens, womens, kids or unisex. Width and Length are kept, not compared.
type SizeEntry struct {
	Domain string `json:"domain"`
	Value  string `json:"value"`
	System string `json:"system,omitempty"`
	Scale  string `json:"scale,omitempty"`
	Width  string `json:"width,omitempty"`
	Length string `json:"length,omitempty"`
}

// SetSizes writes the `sizes` preference: the person's sizes per garment domain and sizing system.
func (c *Client) SetSizes(ctx context.Context, subject string, sizes []SizeEntry) (bool, error) {
	return c.SetPreferences(ctx, subject, map[string]any{"sizes": sizes})
}

// mergeList appends extra to prev, skipping empties and duplicates, keeping order.
func mergeList(prev any, extra []string) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if l, ok := prev.([]any); ok {
		for _, v := range l {
			if s, ok := v.(string); ok {
				add(s)
			}
		}
	}
	for _, s := range extra {
		add(s)
	}
	return out
}

func (c *Client) addPref(ctx context.Context, subject, key string, extra []string) (bool, error) {
	if len(mergeList(nil, extra)) == 0 {
		return false, nil
	}
	doc, err := c.GetPreferences(ctx, subject)
	if err != nil {
		return false, err
	}
	var cur any
	if p, ok := doc["preferences"].(map[string]any); ok {
		if e, ok := p[key].(map[string]any); ok {
			cur = e["value"]
		}
	}
	return c.SetPreferences(ctx, subject, map[string]any{key: mergeList(cur, extra)})
}

// NotInterested makes recommendations exclude these interests / item ids (`not_interested`).
func (c *Client) NotInterested(ctx context.Context, subject string, ids ...string) (bool, error) {
	return c.addPref(ctx, subject, "not_interested", ids)
}

// HideBrand makes recommendations never show items of these brands (`hidden_brands`).
func (c *Client) HideBrand(ctx context.Context, subject string, brands ...string) (bool, error) {
	return c.addPref(ctx, subject, "hidden_brands", brands)
}

// removePref removes values from the list the subject stored under key.
func (c *Client) removePref(ctx context.Context, subject, key string, drop []string) (bool, error) {
	if len(mergeList(nil, drop)) == 0 {
		return false, nil
	}
	doc, err := c.GetPreferences(ctx, subject)
	if err != nil {
		return false, err
	}
	var cur any
	if p, ok := doc["preferences"].(map[string]any); ok {
		if e, ok := p[key].(map[string]any); ok {
			cur = e["value"]
		}
	}
	gone := map[string]bool{}
	for _, s := range drop {
		gone[s] = true
	}
	kept := []string{}
	for _, s := range mergeList(cur, nil) {
		if !gone[s] {
			kept = append(kept, s)
		}
	}
	var v any = kept
	if len(kept) == 0 {
		v = nil // an empty list clears the key
	}
	return c.SetPreferences(ctx, subject, map[string]any{key: v})
}

// HideOwner makes recommendations never show items of these owners (sellers, authors, publishers:
// the `owner` ids of catalog items; `hidden_owners`, up to 5,000).
func (c *Client) HideOwner(ctx context.Context, subject string, owners ...string) (bool, error) {
	return c.addPref(ctx, subject, "hidden_owners", owners)
}

// followKeys maps what a person can follow to the stored list.
var followKeys = map[string]string{
	"owner":    "followed_owners",
	"brand":    "followed_brands",
	"category": "followed_categories",
}

// Follow records that the subject follows owners, brands or categories (kind "owner", "brand" or
// "category"; up to 5,000 each). The from_followed strategy and a recommend rule with `preference`
// read them for a person who consented to recommendations.
func (c *Client) Follow(ctx context.Context, subject, kind string, ids ...string) (bool, error) {
	key, ok := followKeys[kind]
	if !ok {
		return false, &Error{Code: "invalid_argument", Message: "follow: kind must be owner, brand or category"}
	}
	return c.addPref(ctx, subject, key, ids)
}

// Unfollow stops following: it removes the ids from the list Follow wrote.
func (c *Client) Unfollow(ctx context.Context, subject, kind string, ids ...string) (bool, error) {
	key, ok := followKeys[kind]
	if !ok {
		return false, &Error{Code: "invalid_argument", Message: "unfollow: kind must be owner, brand or category"}
	}
	return c.removePref(ctx, subject, key, ids)
}

// ProfileChange is one entry of the profile change feed (PRO-10).
type ProfileChange map[string]any

// ChangesOptions filters the change feed. Names "legacy" returns segment_* kinds.
type ChangesOptions struct {
	After, Subject, Names string
	Limit                 int
}

// Changes returns changes after o.After plus the cursor for the next page.
func (c *Client) Changes(ctx context.Context, o ChangesOptions) ([]ProfileChange, string, error) {
	q := url.Values{}
	for k, v := range map[string]string{"after": o.After, "subject": o.Subject, "names": o.Names} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if o.Limit > 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	var out struct {
		Changes []ProfileChange `json:"changes"`
		Next    string          `json:"next"`
	}
	err := c.send(ctx, "GET", RouteProfileChanges+"?"+q.Encode(), nil, "", &out)
	return out.Changes, out.Next, err
}

// ChangeStream follows the SSE change stream and calls fn per change until ctx ends. It
// reconnects from the last id with jittered backoff; a 4xx other than 429 is returned.
func (c *Client) ChangeStream(ctx context.Context, after, subject string, fn func(ProfileChange)) error {
	backoff := time.Second
	for ctx.Err() == nil {
		q := url.Values{}
		if after != "" {
			q.Set("after", after)
		}
		if subject != "" {
			q.Set("subject", subject)
		}
		status, body, err := c.changeStreamOnce(ctx, RouteProfileChangesStream+"?"+q.Encode(),
			func(ev sseEvent) {
				if ev.Event != "change" {
					return
				}
				var ch ProfileChange
				if json.Unmarshal([]byte(ev.Data), &ch) != nil {
					return
				}
				after = ev.ID
				if after == "" {
					if id, ok := ch["id"]; ok {
						b, _ := json.Marshal(id)
						after = strings.Trim(string(b), `"`)
					}
				}
				backoff = time.Second
				fn(ch)
			})
		if err == nil && status >= 400 && status < 500 && status != 429 {
			return newError(status, body)
		}
		wait := backoff/2 + time.Duration(rand.Int63n(int64(backoff)))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		if backoff *= 2; backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
	return nil
}

func (c *Client) changeStreamOnce(ctx context.Context, path string, fn func(sseEvent)) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.o.BaseURL+path, nil)
	if err != nil {
		return 0, "", err
	}
	if err := c.authorize(ctx, req); err != nil {
		return 0, "", err
	}
	req.Header.Set("accept", "text/event-stream")
	hc := *c.o.HTTP
	hc.Timeout = 0 // a stream is long-lived; ctx ends it
	res, err := hc.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return res.StatusCode, string(b), nil
	}
	return res.StatusCode, "", readSSE(res.Body, fn)
}
