package bivrotha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Management-API calls (EV-10, REC-3). They go to the host the token URL points at, like the py SDK.

func (c *Client) mgmt(path string, q url.Values) string {
	tu := c.o.TokenURL
	if tu == "" {
		tu = DefaultTokenURL
	}
	base := strings.TrimRight(strings.SplitN(tu, "/api/oauth/token", 2)[0], "/")
	u := base + "/api/v1" + path
	for k, v := range q {
		if len(v) == 0 || v[0] == "" {
			q.Del(k)
		}
	}
	// Environment selects the data space (prod is the default and is not sent); a per-call value wins.
	if _, own := q["environment"]; !own && c.o.Environment != "" && c.o.Environment != "prod" {
		withEnv := url.Values{"environment": {c.o.Environment}}
		for k, v := range q {
			withEnv[k] = v
		}
		q = withEnv // a copy: the caller's query is never changed
	}
	qs := q.Encode()
	if _, own := q["orgId"]; c.o.Org != "" && !own { // orgId first, like the py SDK
		qs = strings.TrimSuffix("orgId="+url.QueryEscape(c.o.Org)+"&"+qs, "&")
	}
	if qs != "" {
		u += "?" + qs
	}
	return u
}

// DeleteEventsOptions selects events to delete: a subject, an event id or a time range.
type DeleteEventsOptions struct {
	Subject, EventID, From, To, EventName string
	DryRun                                bool
}

// DeleteEvents calls DELETE /events; DryRun counts without deleting.
func (c *Client) DeleteEvents(ctx context.Context, o DeleteEventsOptions) (map[string]any, error) {
	if o.Subject == "" && o.EventID == "" && o.From == "" && o.To == "" {
		return nil, errors.New("bivrotha: subject, event id or a time range required")
	}
	q := url.Values{"subject": {o.Subject}, "eventId": {o.EventID}, "from": {o.From}, "to": {o.To},
		"eventName": {o.EventName}, "propertyId": {c.o.PropertyID}}
	if o.DryRun {
		q.Set("dryRun", "true")
	}
	var out map[string]any
	return out, c.send(ctx, "DELETE", c.mgmt("/events", q), nil, uuid(), &out)
}

// Refund calls POST /events/refunds. An empty amount refunds the whole purchase; amount is a decimal string.
func (c *Client) Refund(ctx context.Context, eventID, reason, amount, currency string) (map[string]any, error) {
	body := map[string]string{"eventId": eventID, "reason": reason}
	if amount != "" {
		body["amount"] = amount
	}
	if currency != "" {
		body["currency"] = currency
	}
	var out map[string]any
	return out, c.send(ctx, "POST", c.mgmt("/events/refunds", nil), body, uuid(), &out)
}

// Refunds calls GET /events/refunds, optionally for one purchase.
func (c *Client) Refunds(ctx context.Context, eventID string) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/events/refunds", url.Values{"eventId": {eventID}}), nil, "", &out)
}

// CatalogUpsert calls PUT /catalogs/items in chunks of 1000. mode "replace" over more than one chunk
// uses a replace session: nothing is deleted until commit, and a failed chunk aborts it.
func (c *Client) CatalogUpsert(ctx context.Context, catalog, mode string, items []map[string]any) (map[string]any, error) {
	return c.CatalogUpsertEffects(ctx, catalog, mode, "", items)
}

// CatalogUpsertEffects is CatalogUpsert with the MK-44 effects: "profile_only" or "none" stores the
// items without letting their changes start journeys (a history load); "all" or "" sends nothing.
func (c *Client) CatalogUpsertEffects(ctx context.Context, catalog, mode, effects string, items []map[string]any) (map[string]any, error) {
	if catalog == "" {
		catalog = "default"
	}
	if mode == "" {
		mode = "upsert"
	}
	res := map[string]any{"upserted": 0}
	if len(items) == 0 {
		return res, nil
	}
	u := c.mgmt("/catalogs/items", nil)
	rid := ""
	if mode == "replace" && len(items) > 1000 {
		var r struct {
			ReplaceID string `json:"replaceId"`
		}
		if err := c.send(ctx, "POST", c.mgmt("/catalogs/items/replace", nil), map[string]string{"catalog": catalog}, uuid(), &r); err != nil {
			return nil, err
		}
		rid = r.ReplaceID
	}
	abort := func(err error) (map[string]any, error) {
		if rid != "" {
			_ = c.send(ctx, "DELETE", c.mgmt("/catalogs/items/replace", url.Values{"replaceId": {rid}}), nil, "", nil)
		}
		return nil, err
	}
	upserted := 0
	for i := 0; i < len(items); i += 1000 {
		body := map[string]any{"catalog": catalog, "mode": mode, "items": items[i:min(i+1000, len(items))]}
		if rid != "" {
			body["replaceId"] = rid
		}
		if effects == "profile_only" || effects == "none" {
			body["effects"] = effects
		}
		var r struct {
			Upserted int  `json:"upserted"`
			Deleted  *int `json:"deleted"`
		}
		if err := c.send(ctx, "PUT", u, body, uuid(), &r); err != nil {
			return abort(err)
		}
		upserted += r.Upserted
		if r.Deleted != nil {
			res["deleted"] = *r.Deleted
		}
	}
	if rid != "" {
		var r struct {
			Deleted int `json:"deleted"`
		}
		if err := c.send(ctx, "POST", c.mgmt("/catalogs/items/replace/commit", nil), map[string]string{"catalog": catalog, "replaceId": rid}, uuid(), &r); err != nil {
			return abort(err)
		}
		res["deleted"] = r.Deleted
	}
	res["upserted"] = upserted
	return res, nil
}

// CatalogImport calls POST /catalogs/items/import (RC-27): opts (url, catalog, format, compression, mode,
// replaceId, maxRejects, effects) are posted as given; the answer is the queued job.
func (c *Client) CatalogImport(ctx context.Context, opts map[string]any) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "POST", c.mgmt("/catalogs/items/import", nil), opts, uuid(), &out)
}

// CatalogDelete calls DELETE /catalogs/items by ids, in chunks of 1000. reason "sold" (MK-44) logs each
// delete as a sale, which starts the journeys whose entry is a sold change; the default "removed" starts none.
func (c *Client) CatalogDelete(ctx context.Context, catalog string, ids []string, reason string) (map[string]any, error) {
	if catalog == "" {
		catalog = "default"
	}
	deleted := 0
	for i := 0; i < len(ids); i += 1000 {
		body := map[string]any{"catalog": catalog, "ids": ids[i:min(i+1000, len(ids))]}
		if reason == "sold" {
			body["reason"] = "sold"
		}
		var r struct {
			Deleted int `json:"deleted"`
		}
		if err := c.send(ctx, "DELETE", c.mgmt("/catalogs/items", nil), body, uuid(), &r); err != nil {
			return nil, err
		}
		deleted += r.Deleted
	}
	return map[string]any{"catalog": catalog, "deleted": deleted}, nil
}

// CatalogChangesOptions are the options of CatalogChanges; a zero value is not sent (After nil: first page).
type CatalogChangesOptions struct {
	Catalog string
	Kind    string // created, price_dropped, back_in_stock, sold, ...
	After   *int   // the last changeId read
	Limit   int
}

// CatalogChanges calls GET /catalogs/changes (MK-44): what the catalog log detected, oldest first. Page with
// After; nextAfter is set while more follow. The answer is returned as it came.
func (c *Client) CatalogChanges(ctx context.Context, o CatalogChangesOptions) (map[string]any, error) {
	q := url.Values{"catalog": {o.Catalog}, "kind": {o.Kind}}
	if o.After != nil {
		q.Set("after", strconv.Itoa(*o.After))
	}
	if o.Limit > 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/catalogs/changes", q), nil, "", &out)
}

// CatalogOffersGet calls GET /catalogs/offers (MK-72): the listings (one per channel, each with its own
// url, price and availability) of one item, with the item's availability. 404 when the item does not exist.
func (c *Client) CatalogOffersGet(ctx context.Context, catalog, id string) (map[string]any, error) {
	if catalog == "" {
		catalog = "default"
	}
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/catalogs/offers", url.Values{"catalog": {catalog}, "id": {id}}), nil, "", &out)
}

// CatalogOffersPut calls PUT /catalogs/offers: replaces the item's offers (at most 32; an empty list
// removes them) and returns the item's offers and availability. An offer is {channel, externalId?, url?,
// price?, currency?, available?, listedAt?}.
func (c *Client) CatalogOffersPut(ctx context.Context, catalog, id string, offers []map[string]any) (map[string]any, error) {
	if catalog == "" {
		catalog = "default"
	}
	if offers == nil {
		offers = []map[string]any{}
	}
	var out map[string]any
	return out, c.send(ctx, "PUT", c.mgmt("/catalogs/offers", nil),
		map[string]any{"catalog": catalog, "id": id, "offers": offers}, uuid(), &out)
}

// CatalogOffersDelete calls DELETE /catalogs/offers: removes the item's offers on one channel, or only
// the one with externalID (when not empty); 404 when there are none. The answer is {catalog, id, channel, removed}.
func (c *Client) CatalogOffersDelete(ctx context.Context, catalog, id, channel, externalID string) (map[string]any, error) {
	if catalog == "" {
		catalog = "default"
	}
	q := url.Values{"catalog": {catalog}, "id": {id}, "channel": {channel}}
	if externalID != "" {
		q.Set("externalId", externalID)
	}
	var out map[string]any
	return out, c.send(ctx, "DELETE", c.mgmt("/catalogs/offers", q), nil, uuid(), &out)
}

// CatalogOfferChannels calls GET /catalogs/offers without an id: the channels a catalog's offers are
// on, with how many offers each holds and how many are available.
func (c *Client) CatalogOfferChannels(ctx context.Context, catalog string) (map[string]any, error) {
	if catalog == "" {
		catalog = "default"
	}
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/catalogs/offers", url.Values{"catalog": {catalog}}), nil, "", &out)
}

// Tombstone reads the erasure tombstone of a subject (GET /consent/tombstones).
func (c *Client) Tombstone(ctx context.Context, subject string) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/consent/tombstones", url.Values{"subject": {subject}}), nil, "", &out)
}

// LiftTombstone lifts a subject's tombstone with a reason (DELETE /consent/tombstones).
func (c *Client) LiftTombstone(ctx context.Context, subject, reason string) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "DELETE", c.mgmt("/consent/tombstones", url.Values{"subject": {subject}}),
		map[string]string{"reason": reason}, "", &out)
}

// RecommendBulkDownload returns the rows of a done bulk run: it reads the run, then the NDJSON of its
// result link (no credential is sent to the link). Code "bulk_not_done" while the run has no link.
func (c *Client) RecommendBulkDownload(ctx context.Context, id string) ([]map[string]any, error) {
	r, err := c.RecommendBulkGet(ctx, id, nil)
	if err != nil {
		return nil, err
	}
	run, _ := r.(map[string]any)
	link, _ := run["resultUrl"].(string)
	if link == "" {
		return nil, &Error{Status: 409, Code: "bulk_not_done", Message: fmt.Sprintf("run %s is %v", id, run["status"])}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.o.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		return nil, &Error{Status: res.StatusCode, Body: string(raw), Code: fmt.Sprintf("http_%d", res.StatusCode), Message: fmt.Sprintf("bulk results: HTTP %d", res.StatusCode)}
	}
	rows := []map[string]any{}
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(l), &row); err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}
