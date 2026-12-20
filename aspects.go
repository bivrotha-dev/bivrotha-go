package bivrotha

import (
	"context"
	"net/url"
	"strconv"
)

// Aspects (the profile vocabulary) and keyset paging over any management list (docs/api/conventions.md "Lists").

// AspectsQuery filters GET /aspects; Cursor is ignored by AspectsAll.
type AspectsQuery struct {
	Search, Domain, Sensitivity, Cursor string
	// Type filters by aspect type (comma-separated, e.g. "map,object"); Origin by where it comes from (e.g. "org").
	Type, Origin string
	Limit        int
}

func (q AspectsQuery) values() url.Values {
	v := url.Values{"search": {q.Search}, "domain": {q.Domain}, "sensitivity": {q.Sensitivity}, "cursor": {q.Cursor}, "type": {q.Type}, "origin": {q.Origin}}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	return v
}

// Aspects returns one page: {items, total, nextCursor}.
func (c *Client) Aspects(ctx context.Context, q AspectsQuery) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/aspects", q.values()), nil, "", &out)
}

// AspectsAll pages lazily through every aspect matching q.
func (c *Client) AspectsAll(q AspectsQuery) *Pager {
	q.Cursor = ""
	return c.Paginate("/aspects", q.values())
}

// Aspect returns one aspect with relations and graph; depth 0 = server default (1).
func (c *Client) Aspect(ctx context.Context, key string, depth int) (map[string]any, error) {
	return c.AspectWith(ctx, key, AspectOptions{Depth: depth})
}

// AspectOptions narrows the relation graph of one aspect: Depth hops, Types of relation
// (comma-separated, e.g. "correlates_with,derived_from") and the MinWeight of an edge.
type AspectOptions struct {
	Depth     int
	Types     string
	MinWeight float64
}

// AspectWith is Aspect with the graph options.
func (c *Client) AspectWith(ctx context.Context, key string, o AspectOptions) (map[string]any, error) {
	q := url.Values{}
	if o.Depth > 0 {
		q.Set("depth", strconv.Itoa(o.Depth))
	}
	if o.Types != "" {
		q.Set("types", o.Types)
	}
	if o.MinWeight > 0 {
		q.Set("minWeight", strconv.FormatFloat(o.MinWeight, 'f', -1, 64))
	}
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/aspects/"+url.PathEscape(key), q), nil, "", &out)
}

// AspectDomains returns {items: [{domain, scope, aspects}]}.
func (c *Client) AspectDomains(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/aspects/domains", nil), nil, "", &out)
}

// SetAspectOverride PUTs {disabled?, label?, purposes?, explicitConsent?}; a nil value clears that field.
func (c *Client) SetAspectOverride(ctx context.Context, key string, override map[string]any) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "PUT", c.mgmt("/aspects/"+url.PathEscape(key)+"/override", nil), override, "", &out)
}

// ClearAspectOverride restores the standard aspect.
func (c *Client) ClearAspectOverride(ctx context.Context, key string) error {
	return c.send(ctx, "DELETE", c.mgmt("/aspects/"+url.PathEscape(key)+"/override", nil), nil, "", nil)
}

// Billing returns GET /billing, including devLookups {used, limit}.
func (c *Client) Billing(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	return out, c.send(ctx, "GET", c.mgmt("/billing", nil), nil, "", &out)
}

// InstallVocabulary installs the standard event vocabulary ("" = "v1"); merge also adds its missing
// optional fields to events the org already registered. Returns {vocabulary, events}.
func (c *Client) InstallVocabulary(ctx context.Context, version string, merge bool) (map[string]any, error) {
	return c.InstallVocabularyPack(ctx, version, "", merge)
}

// InstallVocabularyPack installs one named pack of the vocabulary ("core", "app_lifecycle",
// "live_commerce", "marketplace"); an unknown pack is a 404 unknown_pack.
func (c *Client) InstallVocabularyPack(ctx context.Context, version, pack string, merge bool) (map[string]any, error) {
	if version == "" {
		version = "v1"
	}
	q := url.Values{"version": {version}, "pack": {pack}}
	if merge {
		q.Set("merge", "true")
	}
	var out map[string]any
	return out, c.send(ctx, "POST", c.mgmt("/schemas/vocabulary", q), nil, "", &out)
}

// Pager walks a management list page by page, scanner style:
//
//	p := c.Paginate("/audiences", url.Values{"sort": {"-createdAt"}})
//	for p.Next(ctx) { use(p.Item()) }
//	if err := p.Err(); err != nil { ... }
type Pager struct {
	c      *Client
	path   string
	q      url.Values
	cursor string
	buf    []map[string]any
	cur    map[string]any
	done   bool
	err    error
}

// Paginate lists path (e.g. "/audiences") with q (sort, filter[x], limit...) until nextCursor is null.
// q is not modified.
func (c *Client) Paginate(path string, q url.Values) *Pager {
	return &Pager{c: c, path: path, q: q}
}

// Next advances to the next item, fetching the next page when needed. False at the end or on error.
func (p *Pager) Next(ctx context.Context) bool {
	for len(p.buf) == 0 {
		if p.done || p.err != nil {
			return false
		}
		q := url.Values{}
		for k, v := range p.q {
			q[k] = append([]string(nil), v...)
		}
		if p.cursor != "" {
			q.Set("cursor", p.cursor)
		}
		var page struct {
			Items, Rows, Members, Nodes, Profiles []map[string]any
			NextCursor                            *string `json:"nextCursor"`
			Next                                  *string `json:"next"` // profile export
		}
		if p.err = p.c.send(ctx, "GET", p.c.mgmt(p.path, q), nil, "", &page); p.err != nil {
			return false
		}
		for _, l := range [][]map[string]any{page.Items, page.Rows, page.Members, page.Nodes, page.Profiles} {
			p.buf = append(p.buf, l...)
		}
		if page.NextCursor == nil {
			page.NextCursor = page.Next
		}
		p.done = page.NextCursor == nil || *page.NextCursor == ""
		if !p.done {
			p.cursor = *page.NextCursor
		}
	}
	p.cur, p.buf = p.buf[0], p.buf[1:]
	return true
}

// Item is the current item after Next returned true.
func (p *Pager) Item() map[string]any { return p.cur }

// Err is the error that stopped Next, if any.
func (p *Pager) Err() error { return p.err }
