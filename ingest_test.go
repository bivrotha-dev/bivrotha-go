package bivrotha

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
)

func conformanceSection(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole map[string]json.RawMessage
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(whole[name], into); err != nil {
		t.Fatal(err)
	}
}

// jsonEqual compares two values through JSON, so structs and decoded maps meet on the wire form.
func jsonEqual(t *testing.T, want json.RawMessage, got any) {
	t.Helper()
	b, _ := json.Marshal(got)
	var w, g any
	_ = json.Unmarshal(want, &w)
	_ = json.Unmarshal(b, &g)
	if !subset(w, g) {
		t.Fatalf("result = %s, want %s", b, want)
	}
}

type recorded struct {
	method, path, query string
	body                map[string]any
}

func recorder(t *testing.T, replies ...[]byte) (*Client, *[]recorded) {
	t.Helper()
	var got []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		got = append(got, recorded{r.Method, r.URL.Path, r.URL.RawQuery, m})
		rep := []byte("{}")
		if len(got) <= len(replies) {
			rep = replies[len(got)-1]
		}
		_, _ = w.Write(rep)
	}))
	t.Cleanup(srv.Close)
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "k", Sleep: func(time.Duration) {}})
	return c, &got
}

func TestEventIDFromConformance(t *testing.T) {
	var s struct {
		Cases []struct {
			Name, Namespace, Expected string
			Parts                     []string
		}
	}
	conformanceSection(t, "eventIdFrom", &s)
	if len(s.Cases) == 0 {
		t.Fatal("no eventIdFrom cases")
	}
	for _, c := range s.Cases {
		if got, err := EventIDFrom(c.Namespace, c.Parts...); err != nil || got != c.Expected {
			t.Errorf("%s: %q %v, want %q", c.Name, got, err, c.Expected)
		}
	}
	if _, err := EventIDFrom(""); err == nil {
		t.Error("an empty namespace must fail")
	}
}

func TestTraceConformance(t *testing.T) {
	var s struct {
		Cases []struct {
			Name          string
			SDKs          []string `json:"sdks"`
			Traceparent   *string
			RequestHeader *string
			Expect        struct{ Traceparent *string }
		}
	}
	conformanceSection(t, "trace", &s)
	for _, c := range s.Cases {
		if c.SDKs != nil && !contains(c.SDKs, "go") {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			cl, got := recorder(t)
			cl.SetConsent("analytics")
			ctx := context.Background()
			if c.RequestHeader != nil {
				ctx = ContextWithTraceparent(ctx, *c.RequestHeader)
			}
			var opts []SendOption
			if c.Traceparent != nil {
				opts = append(opts, WithTraceparent(*c.Traceparent))
			}
			if _, err := cl.Track(ctx, Event{Name: "x", Subject: Subject{AccountID: "u"}}, opts...); err != nil {
				t.Fatal(err)
			}
			tp, present := (*got)[0].body["traceparent"]
			switch {
			case c.Expect.Traceparent == nil && present:
				t.Fatalf("traceparent sent: %v", tp)
			case c.Expect.Traceparent != nil && tp != *c.Expect.Traceparent:
				t.Fatalf("traceparent = %v", tp)
			}
		})
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestAliasConformance(t *testing.T) {
	var s struct {
		Cases []struct {
			Name    string
			Consent []string
			Call    struct {
				Op          string
				Pairs       []AliasPair
				DryRun      bool
				AnonymousID string `json:"anonymousId"`
				AccountID   string `json:"accountId"`
			}
			Exchanges []struct {
				Request struct {
					Method, Path string
					Body         json.RawMessage
				}
				Status   int
				Response json.RawMessage
			}
			Result json.RawMessage
		}
	}
	conformanceSection(t, "alias", &s)
	for _, c := range s.Cases {
		if c.Call.Op != "aliasBatch" {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			var replies [][]byte
			for _, x := range c.Exchanges {
				replies = append(replies, x.Response)
			}
			cl, got := recorder(t, replies...)
			cl.SetConsent(c.Consent...)
			res, err := cl.AliasBatch(context.Background(), c.Call.Pairs, AliasBatchOptions{DryRun: c.Call.DryRun})
			if err != nil {
				t.Fatal(err)
			}
			if len(*got) != len(c.Exchanges) {
				t.Fatalf("requests = %d, want %d", len(*got), len(c.Exchanges))
			}
			for i, x := range c.Exchanges {
				var want any
				_ = json.Unmarshal(x.Request.Body, &want)
				if (*got)[i].method != x.Request.Method || (*got)[i].path != x.Request.Path || !reflect.DeepEqual((*got)[i].body, want) {
					t.Fatalf("request = %+v", (*got)[i])
				}
			}
			if string(c.Result) == "null" {
				if res != nil {
					t.Fatalf("result = %+v", res)
				}
				return
			}
			jsonEqual(t, c.Result, res)
		})
	}
}

func TestAliasBatchChunksPairsOver1000(t *testing.T) {
	cl, got := recorder(t,
		[]byte(`{"results":[{"index":999,"status":"linked"}],"counts":{"linked":1}}`),
		[]byte(`{"results":[{"index":0,"status":"noop"}],"counts":{"noop":1}}`))
	cl.SetConsent("personalization")
	res, err := cl.AliasBatch(context.Background(), make([]AliasPair, 1001), AliasBatchOptions{})
	if err != nil || len(*got) != 2 || res.Results[1].Index != 1000 || res.Counts["linked"] != 1 || res.Counts["noop"] != 1 {
		t.Fatalf("%v %d %+v", err, len(*got), res)
	}
}

func TestIngestConformance(t *testing.T) {
	var s struct {
		Cases []struct {
			Name    string
			Consent []string
			Call    struct {
				Op      string
				Event   string
				Subject Subject
				Purpose string
				Options struct {
					Wait      string
					TimeoutMs int
				}
				Events []struct {
					Event   string
					Subject Subject
				}
				Defaults *BatchDefaults
			}
			Request struct {
				Path, Query string
				Defaults    json.RawMessage
			}
			Response json.RawMessage
			Result   json.RawMessage
		}
	}
	conformanceSection(t, "ingest", &s)
	ran := 0
	for _, c := range s.Cases {
		wait, defaults := c.Call.Options.Wait == "processed", c.Call.Defaults != nil
		if !wait && !defaults {
			continue
		}
		ran++
		t.Run(c.Name, func(t *testing.T) {
			cl, got := recorder(t, c.Response)
			cl.SetConsent(c.Consent...)
			ctx := context.Background()
			if wait {
				w, err := cl.TrackWait(ctx, Event{Name: c.Call.Event, Subject: c.Call.Subject, Purpose: c.Call.Purpose},
					WaitProcessed(time.Duration(c.Call.Options.TimeoutMs)*time.Millisecond))
				if err != nil {
					t.Fatal(err)
				}
				jsonEqual(t, c.Result, struct {
					Reached  bool         `json:"reached"`
					WaitedMs int          `json:"waitedMs"`
					Fate     *ReceiptFate `json:"fate"`
				}{w.Reached, w.WaitedMs, w.Fate})
			} else {
				var evs []Event
				for _, e := range c.Call.Events {
					evs = append(evs, Event{Name: e.Event, Subject: e.Subject})
				}
				if _, err := cl.Batch(ctx, evs, WithDefaults(*c.Call.Defaults)); err != nil {
					t.Fatal(err)
				}
				var want any
				_ = json.Unmarshal(c.Request.Defaults, &want)
				if !reflect.DeepEqual((*got)[0].body["defaults"], want) {
					t.Fatalf("defaults = %v", (*got)[0].body["defaults"])
				}
			}
			if (*got)[0].path != c.Request.Path || (*got)[0].query != c.Request.Query {
				t.Fatalf("request = %+v", (*got)[0])
			}
		})
	}
	if ran != 3 {
		t.Fatalf("ran %d wait/defaults cases, want 3", ran)
	}
}

func TestBatchReceiptsCarryReplayAndMismatches(t *testing.T) {
	cl, _ := recorder(t, []byte(`{"accepted":0,"duplicate":2,"dryRun":false,"policyVersion":1,"replayed":true,"payloadMismatches":1,
"warnings":[],"requestId":"r","events":[
{"index":0,"status":"duplicate","id":"e1","duplicateOf":"e1","firstReceivedAt":"2026-01-01T00:00:00Z","payloadMatches":true},
{"index":1,"status":"duplicate","id":"e2","duplicateOf":"e0","firstReceivedAt":"2026-01-01T00:00:01Z","payloadMatches":false}]}`))
	cl.SetConsent("analytics")
	r, err := cl.BatchReceipts(context.Background(), []Event{{Name: "a"}, {Name: "b"}})
	if err != nil || !r.Replayed || r.PayloadMismatches != 1 || r.Duplicate != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	if e := r.Events[1]; e.DuplicateOf != "e0" || e.FirstReceivedAt == "" || e.PayloadMatches == nil || *e.PayloadMatches {
		t.Fatalf("%+v", e)
	}
	if r, err := cl.BatchReceipts(context.Background(), []Event{{Name: "a", Purpose: "research"}}); r != nil || err != nil {
		t.Fatalf("unconsented batch sent: %v %v", r, err)
	}
}

func TestValidTraceparentRejectsBadValues(t *testing.T) {
	ok := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	if ValidTraceparent(ok) != ok || ValidTraceparent("") != "" || ValidTraceparent(ok+"x") != "" {
		t.Fatal("ValidTraceparent")
	}
}
