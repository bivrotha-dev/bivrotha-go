package bivrotha

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync"
	"testing"
)

type flagVectors struct {
	Bucket []struct{ Salt, Flag, Subject, Value string }
	Flags  []Flag
	Cases  []struct {
		Name string
		Flag string
		Ctx  struct {
			Subject         string         `json:"subject"`
			Personalization bool           `json:"personalization"`
			Segments        []string       `json:"segments"`
			Traits          map[string]any `json:"traits"`
			Environment     string         `json:"environment"`
			Now             int64          `json:"now"`
		}
		Expect FlagDecision
	}
}

func loadFlagVectors(t *testing.T) flagVectors {
	raw, err := os.ReadFile("../flags-v2-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v flagVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestFlagsSharedV2Vectors(t *testing.T) {
	v := loadFlagVectors(t)
	for _, b := range v.Bucket {
		if got := fmt.Sprintf("%.12f", Bucket(b.Salt, b.Flag, b.Subject)); got != b.Value {
			t.Errorf("bucket %s/%s/%s = %s, want %s", b.Salt, b.Flag, b.Subject, got, b.Value)
		}
	}
	flags := map[string]Flag{}
	for _, f := range v.Flags {
		flags[f.Key] = f
	}
	for _, c := range v.Cases {
		x := c.Ctx
		d := EvaluateFlag(flags[c.Flag], FlagContext{
			Subject: x.Subject, Personalization: x.Personalization, Segments: x.Segments,
			Traits: x.Traits, Environment: x.Environment, NowMs: x.Now,
		})
		if d.Variant != c.Expect.Variant || d.Exposure != c.Expect.Exposure ||
			!reflect.DeepEqual(d.Value, c.Expect.Value) {
			t.Errorf("%s: got %+v, want %+v", c.Name, d, c.Expect)
		}
	}
}

func TestClientFlagStickyTypedAndOneExposure(t *testing.T) {
	v := loadFlagVectors(t)
	var mu sync.Mutex
	gets, posts := 0, []map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "GET" {
			gets++
			_ = json.NewEncoder(w).Encode(map[string]any{"environment": "prod", "flags": v.Flags})
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		posts = append(posts, m)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "s", PropertyID: "p"})
	ctx := context.Background()
	if got := c.Flag(ctx, "checkout", "acct-42", FlagOptions{}); got != "control" || gets != 0 {
		t.Fatalf("without consent: %q after %d fetches", got, gets)
	}
	c.SetConsent("analytics", "personalization")
	for i := 0; i < 20; i++ {
		if got := c.Flag(ctx, "checkout", "acct-42", FlagOptions{}); got != "b" {
			t.Fatalf("not sticky: %q", got)
		}
	}
	if gets != 1 || len(posts) != 1 || posts[0]["eventName"] != "$exposure" {
		t.Fatalf("gets %d posts %v", gets, posts)
	}
	if n := FlagValue(ctx, c, "limit", "u3", 0.0, FlagOptions{}); n != 10 && n != 20 {
		t.Fatalf("typed value %v", n)
	}
	if s := FlagValue(ctx, c, "limit", "u3", "x", FlagOptions{}); s != "x" {
		t.Fatalf("type mismatch must fall back, got %v", s)
	}
	if got := c.Flag(ctx, "missing", "u1", FlagOptions{Fallback: "fb"}); got != "fb" {
		t.Fatal(got)
	}
}
