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
)

func TestLookalikeConformance(t *testing.T) {
	raw, err := os.ReadFile("../conformance.json")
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
				Request  map[string]any
				Response any
				Result   any
				Error    bool
			}
		}
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	for _, c := range whole.Lookalike.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var got []any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var m any
				_ = json.Unmarshal(b, &m)
				got = append(got, map[string]any{"method": r.Method, "path": r.URL.Path, "body": m})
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
			if c.Error {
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
