package bivrotha

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"sync"
	"testing"
	"time"
)

type tcase struct {
	Name     string   `json:"name"`
	Consent  []string `json:"consent"`
	Response []int    `json:"responses"`
	Calls    []struct {
		Op        string   `json:"op"`
		Event     string   `json:"event"`
		Props     Props    `json:"props"`
		Subject   Subject  `json:"subject"`
		Purpose   string   `json:"purpose"`
		AccountID string   `json:"accountId"`
		Contact   *Contact `json:"contact"`
		Events    []struct {
			Event   string `json:"event"`
			Purpose string `json:"purpose"`
		} `json:"events"`
	} `json:"calls"`
	Requests    int            `json:"requests"`
	Path        string         `json:"path"`
	Body        map[string]any `json:"body"`
	SameKey     bool           `json:"sameIdempotencyKey"`
	ErrorStatus int            `json:"errorStatus"`
	BatchEvents []string       `json:"batchEvents"`
	Live        bool           `json:"live"`
	UUIDv7      bool           `json:"uuidv7"`
}

var v7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestAccountOnlySubjectSendsNoScopedId(t *testing.T) {
	e := envelope("e1", "x", nil, Subject{AccountID: "u"}, "", nil)
	if b, _ := json.Marshal(e.Subject); string(b) != `{"accountId":"u"}` {
		t.Fatalf("%s", b)
	}
	e = envelope("e1", "x", nil, Subject{AccountID: "u", AnonymousID: "a"}, "", nil)
	if e.Subject.PropertyIdScoped != "a" || e.Subject.AccountId != "u" {
		t.Fatalf("%+v", e.Subject)
	}
}

func TestGeneratedEnvelopeInSync(t *testing.T) {
	if _, err := os.Stat("../../proto"); err != nil {
		t.Skip("needs the monorepo's proto/ (standalone mirror)")
	}
	if out, err := exec.Command("node", "../py/gen_envelope.mjs", "--check").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func subset(want, got any) bool {
	w, ok := want.(map[string]any)
	if !ok {
		return reflect.DeepEqual(want, got)
	}
	g, ok := got.(map[string]any)
	if !ok {
		return false
	}
	for k, v := range w {
		if !subset(v, g[k]) {
			return false
		}
	}
	return true
}

func TestConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct{ Server struct{ Cases []tcase } }
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	f := whole.Server
	edgeURL, propID, propSecret := os.Getenv("BV_EDGE_URL"), os.Getenv("BV_PROPERTY_ID"), os.Getenv("BV_PROPERTY_SECRET")
	live := edgeURL != "" && propID != "" && propSecret != ""
	for _, c := range f.Cases {
		for _, mode := range []string{"fake", "live"} {
			if mode == "live" && !(live && c.Live) {
				continue
			}
			c, mode := c, mode
			t.Run(c.Name+"/"+mode, func(t *testing.T) {
				type seen struct {
					path, auth, key string
					body            map[string]any
				}
				var got []seen
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					b, _ := io.ReadAll(r.Body)
					var m map[string]any
					_ = json.Unmarshal(b, &m)
					got = append(got, seen{r.URL.Path, r.Header.Get("authorization"), r.Header.Get("idempotency-key"), m})
					code, resp := 0, []byte("{}")
					if mode == "live" { // forward to the real edge and relay its answer
						up, _ := http.NewRequest("POST", edgeURL+r.URL.Path, bytes.NewReader(b))
						for _, h := range []string{"content-type", "x-bivrotha-property", "x-bivrotha-secret", "idempotency-key"} {
							up.Header.Set(h, r.Header.Get(h))
						}
						res, err := http.DefaultClient.Do(up)
						if err != nil {
							t.Error(err)
							w.WriteHeader(502)
							return
						}
						code = res.StatusCode
						resp, _ = io.ReadAll(res.Body)
						res.Body.Close()
					} else {
						code = c.Response[len(got)-1]
					}
					w.WriteHeader(code)
					_, _ = w.Write(resp)
				}))
				defer srv.Close()
				o := Options{BaseURL: srv.URL, APIKey: "k", Sleep: func(time.Duration) {}}
				if mode == "live" {
					o.APIKey, o.PropertyID = propSecret, propID
				}
				cl, _ := New(o)
				if c.Consent != nil {
					cl.SetConsent(c.Consent...)
				}
				var gotErr error
				ctx := context.Background()
				for _, call := range c.Calls {
					var err error
					switch call.Op {
					case "track":
						_, err = cl.Track(ctx, Event{call.Event, call.Props, call.Subject, call.Purpose})
					case "batch":
						var evs []Event
						for _, e := range call.Events {
							evs = append(evs, Event{Name: e.Event, Purpose: e.Purpose})
						}
						_, err = cl.Batch(ctx, evs)
					default:
						_, err = cl.Identify(ctx, Subject{AccountID: call.AccountID}, call.Contact, nil, "")
					}
					if err != nil {
						gotErr = err
					}
				}
				if len(got) != c.Requests {
					t.Fatalf("requests = %d, want %d", len(got), c.Requests)
				}
				if c.ErrorStatus != 0 {
					if e, ok := gotErr.(*Error); !ok || e.Status != c.ErrorStatus {
						t.Fatalf("err = %v", gotErr)
					}
				} else if gotErr != nil {
					t.Fatal(gotErr)
				}
				if c.SameKey && got[0].key != got[1].key {
					t.Fatal("idempotency key changed across retry")
				}
				if c.Path != "" {
					if got[0].path != c.Path || (mode != "live" && got[0].auth != "Bearer k") {
						t.Fatalf("path/auth = %s %s", got[0].path, got[0].auth)
					}
				}
				if c.UUIDv7 && !v7.MatchString(got[0].body["eventId"].(string)) {
					t.Fatalf("eventId not uuidv7: %v", got[0].body["eventId"])
				}
				if c.Body != nil && !subset(c.Body, got[0].body) {
					t.Fatalf("body = %v", got[0].body)
				}
				if c.BatchEvents != nil {
					var names []string
					for _, e := range got[0].body["events"].([]any) {
						names = append(names, e.(map[string]any)["eventName"].(string))
					}
					if !reflect.DeepEqual(names, c.BatchEvents) {
						t.Fatalf("batch = %v", names)
					}
				}
			})
		}
	}
}

// C7: client credentials go to TokenURL (the management app), never BaseURL+"/v1/oauth/token".
func TestTokenURL(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
		_, _ = w.Write([]byte(`{"access_token":"jwt","expires_in":600}`))
	}))
	defer srv.Close()
	c, err := New(Options{BaseURL: "https://edge.invalid", ClientID: "i", ClientSecret: "s", TokenURL: srv.URL + "/api/oauth/token"})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := c.token(context.Background())
	if err != nil || tok != "jwt" || got != "/api/oauth/token" {
		t.Fatalf("tok=%q path=%q err=%v", tok, got, err)
	}
}

// DX-85: APIVersion is sent as the API-Version header on every call, and not at all when unset.
func TestAPIVersionHeader(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("API-Version"))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	for _, pin := range []string{"2026-12-19", ""} {
		c, err := New(Options{BaseURL: srv.URL, APIKey: "bvk_k", PropertyID: "p", APIVersion: pin})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := c.once(context.Background(), "GET", "/v1/status", nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got[0] != "2026-12-19" || got[1] != "" {
		t.Fatalf("got %q", got)
	}
}

func TestMgmtOrg(t *testing.T) {
	c, _ := New(Options{APIKey: "k", TokenURL: "https://m.invalid/api/oauth/token", Org: "o 1"})
	if u := c.mgmt("/catalogs/items/replace", url.Values{"replaceId": {"r"}}); u != "https://m.invalid/api/v1/catalogs/items/replace?orgId=o+1&replaceId=r" {
		t.Fatal(u)
	}
	if u := c.mgmt("/billing", nil); u != "https://m.invalid/api/v1/billing?orgId=o+1" {
		t.Fatal(u)
	}
}

func TestRevokeAndOfflineOutbox(t *testing.T) {
	var mu sync.Mutex
	up := false
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !up {
			w.WriteHeader(503)
			return
		}
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{"revoked":["collection_stopped"]}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "k", OfflineDir: dir, MaxRetries: -1,
		Sleep: func(time.Duration) {}})
	c.SetConsent("analytics")
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		if _, err := c.Track(ctx, Event{Name: n}); err != nil {
			t.Fatalf("outbox should absorb a transient failure: %v", err)
		}
	}
	mu.Lock()
	up = true
	mu.Unlock()
	if _, err := c.Track(ctx, Event{Name: "c"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.FlushOffline(ctx); n != 0 || len(paths) != 3 {
		t.Fatalf("left %d, sent %v", n, paths)
	}
	out, err := c.Revoke(ctx, "u1", RevokeOptions{Purposes: []string{"analytics"}, Erase: true})
	if err != nil || out["revoked"] == nil || paths[3] != "/v1/consent/revoke" {
		t.Fatalf("%v %v %v", out, err, paths)
	}
}

func TestConsentErrorsConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		ConsentErrors struct {
			Cases []struct {
				Name string `json:"name"`
				Call struct {
					Subject string `json:"subject"`
					Erase   bool   `json:"erase"`
				} `json:"call"`
				Request struct {
					Method string         `json:"method"`
					Path   string         `json:"path"`
					Body   map[string]any `json:"body"`
				} `json:"request"`
				Responses []struct {
					Status  int               `json:"status"`
					Headers map[string]string `json:"headers"`
					Body    json.RawMessage   `json:"body"`
				} `json:"responses"`
				Requests int `json:"requests"`
				Error    struct {
					Status     int    `json:"status"`
					Code       string `json:"code"`
					Message    string `json:"message"`
					RetryAfter int    `json:"retryAfter"`
				} `json:"error"`
			} `json:"cases"`
		} `json:"consentErrors"`
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	if len(whole.ConsentErrors.Cases) == 0 {
		t.Fatal("no consentErrors cases")
	}
	for _, c := range whole.ConsentErrors.Cases {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			type seen struct {
				method, path string
				body         map[string]any
			}
			var got []seen
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var m map[string]any
				_ = json.Unmarshal(b, &m)
				got = append(got, seen{r.Method, r.URL.Path, m})
				resp := struct {
					Status  int
					Headers map[string]string
					Body    []byte
				}{200, nil, []byte("{}")}
				if len(got) <= len(c.Responses) {
					x := c.Responses[len(got)-1]
					resp.Status, resp.Headers, resp.Body = x.Status, x.Headers, x.Body
				}
				for k, v := range resp.Headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(resp.Status)
				_, _ = w.Write(resp.Body)
			}))
			defer srv.Close()
			cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k", Sleep: func(time.Duration) {}})
			_, err := cl.Revoke(context.Background(), c.Call.Subject, RevokeOptions{Erase: c.Call.Erase})
			e, ok := err.(*Error)
			if !ok {
				t.Fatalf("err = %v", err)
			}
			if e.Status != c.Error.Status || e.Code != c.Error.Code || e.RetryAfter != c.Error.RetryAfter ||
				(c.Error.Message != "" && e.Message != c.Error.Message) {
				t.Fatalf("err = %+v", e)
			}
			if len(got) != c.Requests {
				t.Fatalf("requests = %d, want %d", len(got), c.Requests)
			}
			if got[0].method != c.Request.Method || got[0].path != c.Request.Path || !reflect.DeepEqual(got[0].body, c.Request.Body) {
				t.Fatalf("request = %+v", got[0])
			}
		})
	}
}

func TestConsentGetConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		ConsentGet struct {
			Cases []struct {
				Name string `json:"name"`
				Call struct {
					Subject string `json:"subject"`
				} `json:"call"`
				Request  struct{ Method, Path string } `json:"request"`
				Status   int                           `json:"status"`
				Response json.RawMessage               `json:"response"`
				Result   map[string]any                `json:"result"`
			} `json:"cases"`
		} `json:"consentGet"`
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	if len(whole.ConsentGet.Cases) == 0 {
		t.Fatal("no consentGet cases")
	}
	for _, c := range whole.ConsentGet.Cases {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			var method, path string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, path = r.Method, r.URL.EscapedPath()
				w.WriteHeader(c.Status)
				_, _ = w.Write(c.Response)
			}))
			defer srv.Close()
			cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k", Sleep: func(time.Duration) {}})
			out, err := cl.Consent(context.Background(), c.Call.Subject)
			if err != nil {
				t.Fatal(err)
			}
			if method != c.Request.Method || path != c.Request.Path {
				t.Fatalf("request = %s %s", method, path)
			}
			if !reflect.DeepEqual(out, c.Result) {
				t.Fatalf("result = %v", out)
			}
		})
	}
}

// MK-72: the offers of an item are one route, read, replaced, removed by channel and listed by channel;
// the recommend filter `channels` is sent as given.
func TestCatalogOffersAndChannelsFilter(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, err := New(Options{BaseURL: srv.URL, APIKey: "bvk_k", PropertyID: "p", TokenURL: srv.URL + "/api/oauth/token"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, _ = c.CatalogOffersGet(ctx, "", "i1")
	_, _ = c.CatalogOffersPut(ctx, "shop", "i1", []map[string]any{{"channel": "own-shop", "price": 9.5}})
	_, _ = c.CatalogOffersPut(ctx, "shop", "i1", nil)
	_, _ = c.CatalogOffersDelete(ctx, "shop", "i1", "own-shop", "")
	_, _ = c.CatalogOffersDelete(ctx, "shop", "i1", "own-shop", "x9")
	_, _ = c.CatalogOfferChannels(ctx, "")
	b, _ := json.Marshal(RecommendFilters{Channels: []string{"own-shop"}})
	want := []string{
		"GET /api/v1/catalogs/offers?catalog=default&id=i1 ",
		`PUT /api/v1/catalogs/offers {"catalog":"shop","id":"i1","offers":[{"channel":"own-shop","price":9.5}]}`,
		`PUT /api/v1/catalogs/offers {"catalog":"shop","id":"i1","offers":[]}`,
		"DELETE /api/v1/catalogs/offers?catalog=shop&channel=own-shop&id=i1 ",
		"DELETE /api/v1/catalogs/offers?catalog=shop&channel=own-shop&externalId=x9&id=i1 ",
		"GET /api/v1/catalogs/offers?catalog=default ",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if string(b) != `{"channels":["own-shop"]}` {
		t.Fatalf("filters = %s", b)
	}
}

// MK-44: catalog changes are a GET with only the options given; effects and reason are sent only when they matter.
func TestCatalogChangesEffectsReason(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		_, _ = w.Write([]byte(`{"deleted":1}`))
	}))
	defer srv.Close()
	c, err := New(Options{BaseURL: srv.URL, APIKey: "bvk_k", PropertyID: "p", TokenURL: srv.URL + "/api/oauth/token"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, after := context.Background(), 3
	items := []map[string]any{{"id": "a"}}
	_, _ = c.CatalogChanges(ctx, CatalogChangesOptions{})
	_, _ = c.CatalogChanges(ctx, CatalogChangesOptions{Catalog: "shop", Kind: "price_dropped", After: &after, Limit: 50})
	_, _ = c.CatalogUpsertEffects(ctx, "shop", "", "all", items)
	_, _ = c.CatalogUpsertEffects(ctx, "shop", "", "profile_only", items)
	_, _ = c.CatalogImport(ctx, map[string]any{"url": "https://f/x", "effects": "none"})
	_, _ = c.CatalogDelete(ctx, "shop", []string{"a"}, "sold")
	want := []string{
		"GET /api/v1/catalogs/changes ",
		"GET /api/v1/catalogs/changes?after=3&catalog=shop&kind=price_dropped&limit=50 ",
		`PUT /api/v1/catalogs/items {"catalog":"shop","items":[{"id":"a"}],"mode":"upsert"}`,
		`PUT /api/v1/catalogs/items {"catalog":"shop","effects":"profile_only","items":[{"id":"a"}],"mode":"upsert"}`,
		`POST /api/v1/catalogs/items/import {"effects":"none","url":"https://f/x"}`,
		`DELETE /api/v1/catalogs/items {"catalog":"shop","ids":["a"],"reason":"sold"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}
