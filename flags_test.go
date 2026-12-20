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
	"strings"
	"sync"
	"testing"
	"time"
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
	raw, err := os.ReadFile("testdata/flags-v2-vectors.json")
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
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "s", PropertyID: "p", FlagsMode: "poll"})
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

// AJ-83: the epoch is part of the exposure memory's key: a raised epoch sends the exposure again.
func TestClientExposureEpochSendsAgainOnlyWhenRaised(t *testing.T) {
	v := loadFlagVectors(t)
	var mu sync.Mutex
	epoch, posts := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "GET" {
			flags := make([]Flag, len(v.Flags))
			copy(flags, v.Flags)
			for i := range flags {
				flags[i].Epoch = epoch
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"environment": "prod", "flags": flags})
			return
		}
		posts++
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "s", PropertyID: "p", FlagsMode: "poll"})
	c.SetConsent("analytics", "personalization")
	ctx := context.Background()
	serve := func() {
		for i := 0; i < 2; i++ {
			c.Flag(ctx, "checkout", "acct-42", FlagOptions{})
		}
	}
	sent := func() int { mu.Lock(); defer mu.Unlock(); return posts }
	serve()
	if sent() != 1 {
		t.Fatalf("first epoch: %d exposures", sent())
	}
	mu.Lock()
	epoch = 1
	mu.Unlock()
	if err := c.RefreshFlags(ctx); err != nil {
		t.Fatal(err)
	}
	serve()
	if sent() != 2 {
		t.Fatalf("raised epoch: %d exposures, want 2", sent())
	}
	if err := c.RefreshFlags(ctx); err != nil {
		t.Fatal(err)
	}
	serve()
	if sent() != 2 {
		t.Fatalf("same epoch: %d exposures, want 2", sent())
	}
}

func TestReadSSESplitsCommentsAndCRLF(t *testing.T) {
	in := "retry: 5000\n\n: ping\n\nevent: flags\r\nid: \"e2\"\r\ndata: {\"a\":\ndata: 1}\r\n\r\n"
	var got []sseEvent
	if err := readSSE(strings.NewReader(in), func(e sseEvent) { got = append(got, e) }); err != nil {
		t.Fatal(err)
	}
	want := []sseEvent{{Event: "flags", ID: `"e2"`, Data: "{\"a\":\n1}"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestFlagsStreamPushesChangesAndETag(t *testing.T) {
	push := make(chan string, 1)
	var mu sync.Mutex
	var inm string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/flags":
			mu.Lock()
			inm = r.Header.Get("if-none-match")
			mu.Unlock()
			if inm == `"e1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("etag", `"e1"`)
			_, _ = w.Write([]byte(`{"flags":[{"key":"k","enabled":true,"default_variant":"a",` +
				`"variants":[{"key":"a","weight":100}]}]}`))
		case "/v1/flags/stream":
			w.Header().Set("content-type", "text/event-stream")
			w.(http.Flusher).Flush()
			select {
			case d := <-push:
				fmt.Fprintf(w, "event: flags\nid: \"e2\"\ndata: %s\n\n", d)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			case <-r.Context().Done():
			}
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "s", PropertyID: "p"})
	defer c.Close()
	c.SetConsent("personalization")
	ctx := context.Background()
	if got := c.Flag(ctx, "k", "u", FlagOptions{}); got != "a" {
		t.Fatal(got)
	}
	if err := c.RefreshFlags(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if inm != `"e1"` {
		t.Fatalf("refresh did not send If-None-Match: %q", inm)
	}
	mu.Unlock()
	push <- `{"flags":[{"key":"k","enabled":true,"default_variant":"b",` +
		`"variants":[{"key":"b","weight":100}]}]}`
	deadline := time.Now().Add(5 * time.Second)
	for c.Flag(ctx, "k", "u", FlagOptions{}) != "b" {
		if time.Now().After(deadline) {
			t.Fatal("stream change not applied")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
