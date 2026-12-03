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
	raw, err := os.ReadFile("../py/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Cases []tcase }
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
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
				w.WriteHeader(c.Response[len(got)-1])
				_, _ = w.Write([]byte("{}"))
			}))
			defer srv.Close()
			cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k", Sleep: func(time.Duration) {}})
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
				if got[0].path != c.Path || got[0].auth != "Bearer k" {
					t.Fatalf("path/auth = %s %s", got[0].path, got[0].auth)
				}
			}
			if c.Body != nil && !subset(c.Body, got[0].body) {
				t.Fatalf("body = %v", got[0].body)
			}
			if c.BatchEvents != nil {
				var names []string
				for _, e := range got[0].body["events"].([]any) {
					names = append(names, e.(map[string]any)["event"].(string))
				}
				if !reflect.DeepEqual(names, c.BatchEvents) {
					t.Fatalf("batch = %v", names)
				}
			}
		})
	}
}
