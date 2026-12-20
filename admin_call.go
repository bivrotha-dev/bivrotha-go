package bivrotha

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The generated management methods (admin_gen.go) are one-line calls into mgmtCall / mgmtPager.

const (
	bodyNone  = iota // remaining params go to the query string
	bodyRest         // params outside Query go to the JSON body
	bodyWhole        // the params map is the JSON body
)

type mgmtOpt struct {
	Body     int
	Query    []string          // bodyRest: the params sent as query instead of body
	Fixed    map[string]string // constant query params
	Rename   map[string]string // param name -> wire name (query)
	Time     []string          // params normalised to ISO-8601 UTC with milliseconds
	Defaults map[string]any
}

// qstr renders a query value: a list is comma-joined, a number has no exponent.
func qstr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []string:
		return strings.Join(x, ",")
	case []any:
		s := make([]string, len(x))
		for i, e := range x {
			s[i] = qstr(e)
		}
		return strings.Join(s, ",")
	}
	return fmt.Sprint(v)
}

// isoMs normalises an RFC 3339 time to UTC with milliseconds; anything else is sent as it is.
func isoMs(v any) any {
	const f = "2006-01-02T15:04:05.000Z"
	if s, ok := v.(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UTC().Format(f)
		}
	}
	if t, ok := v.(time.Time); ok {
		return t.UTC().Format(f)
	}
	return v
}

func (o mgmtOpt) params(p map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range o.Defaults {
		out[k] = v
	}
	for k, v := range p {
		if slices.Contains(o.Time, k) {
			v = isoMs(v)
		}
		out[k] = v
	}
	return out
}

// query builds the query string; with rest only the params named in Query go to it.
func (o mgmtOpt) query(p map[string]any, rest bool) url.Values {
	q := url.Values{}
	for k, v := range o.Fixed {
		q.Set(k, v)
	}
	for k, v := range p {
		if rest && !slices.Contains(o.Query, k) {
			continue
		}
		if w := o.Rename[k]; w != "" {
			k = w
		}
		q.Set(k, qstr(v))
	}
	return q
}

func (c *Client) mgmtCall(ctx context.Context, method, path string, args []string, p map[string]any, o mgmtOpt) (any, error) {
	for _, a := range args {
		path = strings.Replace(path, "{}", url.PathEscape(a), 1)
	}
	p = o.params(p)
	var body any
	switch o.Body {
	case bodyWhole:
		body = p
	case bodyRest:
		b := map[string]any{}
		for k, v := range p {
			if !slices.Contains(o.Query, k) {
				b[k] = v
			}
		}
		body = b
	}
	idem := ""
	if method != "GET" && method != "DELETE" {
		idem = uuid()
	}
	var out any
	err := c.send(ctx, method, c.mgmt(path, o.query(p, o.Body != bodyNone)), body, idem, &out)
	return out, err
}

// mgmtPager lists path page by page; p holds the filters, sent again with every page.
func (c *Client) mgmtPager(path string, p map[string]any, o mgmtOpt) *Pager {
	return c.Paginate(path, o.query(o.params(p), false))
}
