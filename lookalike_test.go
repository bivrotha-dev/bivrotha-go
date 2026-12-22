package bivrotha

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"testing"
)

func TestLookalikeConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		Lookalike struct {
			Cases []struct {
				Name string
				Call struct {
					Op      string
					Seed    string
					Context map[string]any
					Options json.RawMessage
				}
				Request      map[string]any
				Response     any
				Result       any
				Status       int
				Error        json.RawMessage // true = rejected before sending; {status, code} = typed HTTP error
				VisitorToken string
			}
		}
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	for _, c := range whole.Lookalike.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.VisitorToken != "" {
				t.Skip("visitor tokens are for browser/mobile SDKs")
			}
			var got []any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var m any
				_ = json.Unmarshal(b, &m)
				got = append(got, map[string]any{"method": r.Method, "path": r.URL.Path, "body": m})
				if c.Status != 0 {
					w.WriteHeader(c.Status)
				}
				_ = json.NewEncoder(w).Encode(c.Response)
			}))
			defer srv.Close()
			cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k"})
			ctx := context.Background()
			var res map[string]any
			if c.Call.Op == "lookalike" {
				var o LookalikeOptions
				if c.Call.Options != nil {
					_ = json.Unmarshal(c.Call.Options, &o)
				}
				res, err = cl.Lookalike(ctx, c.Call.Context, o)
			} else {
				var o LookalikeScoreOptions
				if c.Call.Options != nil {
					_ = json.Unmarshal(c.Call.Options, &o)
				}
				res, err = cl.LookalikeScore(ctx, c.Call.Seed, o)
			}
			var want struct {
				Status int
				Code   string
			}
			if json.Unmarshal(c.Error, &want) == nil && want.Code != "" {
				var e *Error
				if !errors.As(err, &e) || e.Status != want.Status || e.Code != want.Code || len(got) != 1 {
					t.Fatalf("want %+v, got %v (requests=%d)", want, err, len(got))
				}
				return
			}
			if string(c.Error) == "true" {
				if err == nil || len(got) != 0 {
					t.Fatalf("want error and no request, got err=%v requests=%d", err, len(got))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(any(res), c.Result) {
				t.Fatalf("result %v, want %v", res, c.Result)
			}
			if !reflect.DeepEqual(got, []any{c.Request}) {
				t.Fatalf("requests %v, want %v", got, c.Request)
			}
		})
	}
}

type confCase struct {
	Name string
	Call map[string]any
	// recommend
	Request  map[string]any
	Response any
	// management
	Exchanges []struct {
		Request  map[string]any
		Status   int
		Response json.RawMessage
	}
	Result any
	Error  *struct {
		Status                int
		Code                  string
		RequiredPlan, Feature string
	}
}

func loadCases(t *testing.T, section string) []confCase {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole map[string]json.RawMessage
	var sec struct{ Cases []confCase }
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(whole[section], &sec); err != nil {
		t.Fatal(err)
	}
	return sec.Cases
}

func TestRecommendConformance(t *testing.T) {
	for _, c := range loadCases(t, "recommend") {
		t.Run(c.Name, func(t *testing.T) {
			var got map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var m any
				_ = json.NewDecoder(r.Body).Decode(&m)
				got = map[string]any{"method": r.Method, "path": r.URL.Path, "body": m}
				_ = json.NewEncoder(w).Encode(c.Response)
			}))
			defer srv.Close()
			cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k"})
			b, _ := json.Marshal(c.Call["body"])
			var req RecommendRequest
			if err := json.Unmarshal(b, &req); err != nil {
				t.Fatal(err)
			}
			res, err := cl.Recommend(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(any(res), c.Result) || !reflect.DeepEqual(any(got), any(c.Request)) {
				t.Fatalf("result %v request %v", res, got)
			}
			var want []RemovedItem
			removed, _ := c.Response.(map[string]any)["removed"].([]any) // most cases have none
			for _, x := range removed {
				m := x.(map[string]any)
				by, _ := m["by"].(string)
				want = append(want, RemovedItem{ID: m["id"].(string), Reason: m["reason"].(string), By: by})
			}
			if rm := Removed(res); !reflect.DeepEqual(rm, want) {
				t.Fatalf("removed %v, want %v", rm, want)
			}
		})
	}
}

func TestManagementConformance(t *testing.T) {
	for _, c := range loadCases(t, "management") {
		t.Run(c.Name, func(t *testing.T) {
			n := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/oauth/token" {
					_, _ = w.Write([]byte(`{"access_token":"jwt","expires_in":600}`))
					return
				}
				if n >= len(c.Exchanges) {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(500)
					return
				}
				ex := c.Exchanges[n]
				n++
				q := map[string]any{}
				for k, v := range r.URL.Query() {
					q[k] = v[0]
				}
				got := map[string]any{"method": r.Method, "path": r.URL.EscapedPath(), "query": q}
				want := map[string]any{"method": ex.Request["method"], "path": ex.Request["path"], "query": ex.Request["query"]}
				if want["query"] == nil {
					want["query"] = map[string]any{}
				}
				if body, ok := ex.Request["body"]; ok {
					var m any
					_ = json.NewDecoder(r.Body).Decode(&m)
					got["body"], want["body"] = m, body
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("request %v, want %v", got, want)
				}
				w.WriteHeader(ex.Status)
				if string(ex.Response) != "null" {
					_, _ = w.Write(ex.Response)
				}
			}))
			defer srv.Close()
			// result links point at the platform host; the fake serves them too
			to, _ := url.Parse(srv.URL)
			hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != to.Host {
					r = r.Clone(r.Context())
					r.URL.Scheme, r.URL.Host = to.Scheme, to.Host
				}
				return http.DefaultTransport.RoundTrip(r)
			})}
			s := func(k string) string { v, _ := c.Call[k].(string); return v }
			opts := Options{BaseURL: srv.URL, ClientID: "i", ClientSecret: "s", TokenURL: srv.URL + "/api/oauth/token", MaxRetries: 0, HTTP: hc}
			if env := s("adminEnvironment"); env != "" { // OP-12: the data-space environment is sent next to the org
				opts.Environment, opts.Org = env, s("orgId")
			}
			cl, _ := New(opts)
			ctx := context.Background()
			i := func(k string) int { v, _ := c.Call[k].(float64); return int(v) }
			aq := AspectsQuery{Search: s("search"), Domain: s("domain"), Sensitivity: s("sensitivity"), Cursor: s("cursor"), Type: s("type"), Origin: s("origin"), Limit: i("limit")}
			collect := func(p *Pager) (any, error) {
				out := []any{}
				for p.Next(ctx) {
					out = append(out, any(p.Item()))
				}
				return out, p.Err()
			}
			var res any
			var err error
			switch c.Call["op"] {
			case "aspects.list":
				res, err = cl.Aspects(ctx, aq)
			case "aspects.all":
				res, err = collect(cl.AspectsAll(aq))
			case "aspects.get":
				mw, _ := c.Call["minWeight"].(float64)
				res, err = cl.AspectWith(ctx, s("key"), AspectOptions{Depth: i("depth"), Types: s("types"), MinWeight: mw})
			case "aspects.setOverride":
				res, err = cl.SetAspectOverride(ctx, s("key"), c.Call["override"].(map[string]any))
			case "aspects.clearOverride":
				res, err = nil, cl.ClearAspectOverride(ctx, s("key"))
			case "paginate":
				q := url.Values{}
				for k, v := range c.Call["query"].(map[string]any) {
					q.Set(k, v.(string))
				}
				before := q.Encode()
				res, err = collect(cl.Paginate(s("path"), q))
				if q.Encode() != before {
					t.Errorf("caller query mutated: %s", q.Encode())
				}
			case "billing":
				res, err = cl.Billing(ctx)
			case "vocabulary.install":
				m, _ := c.Call["merge"].(bool)
				res, err = cl.InstallVocabularyPack(ctx, s("version"), s("pack"), m)
			case "tombstone.get":
				res, err = cl.Tombstone(ctx, s("subject"))
			case "tombstone.lift":
				res, err = cl.LiftTombstone(ctx, s("subject"), s("reason"))
			case "members.tokens": // list, then end one token when the case names it
				res, err = cl.MembersTokens(ctx, s("userId"), map[string]any{"orgId": s("orgId")})
				if rv := s("revoke"); err == nil && rv != "" {
					res, err = cl.MembersRevokeToken(ctx, s("userId"), rv, map[string]any{"orgId": s("orgId")})
				}
			case "recommend.bulk.download":
				res, err = cl.RecommendBulkDownload(ctx, s("id"))
			default:
				var ok bool
				if res, err, ok = callGenOp(ctx, cl, c.Call); !ok {
					t.Fatalf("no Go client method for op %v", c.Call["op"])
				}
			}
			if n != len(c.Exchanges) {
				t.Errorf("%d requests, want %d", n, len(c.Exchanges))
			}
			if c.Error != nil {
				var e *Error
				if !errors.As(err, &e) || e.Status != c.Error.Status || e.Code != c.Error.Code ||
					e.RequiredPlan != c.Error.RequiredPlan || e.Feature != c.Error.Feature {
					t.Fatalf("want %+v, got %#v", *c.Error, err)
				}
				if e.Code == "invalid_cursor" && !errors.Is(err, ErrInvalidCursor) ||
					e.Code == "plan_upgrade_required" && !errors.Is(err, ErrPlanUpgradeRequired) {
					t.Fatalf("errors.Is failed for %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !within(normal(c.Result), normal(res)) {
				t.Fatalf("result %v, want %v", res, c.Result)
			}
		})
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// normal round-trips through JSON so typed nils and maps compare like the fixture.
func normal(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// within: every field of want is in got with the same value (extra response fields are fine).
func within(want, got any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if !within(v, g[k]) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !within(w[i], g[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(want, got)
}
