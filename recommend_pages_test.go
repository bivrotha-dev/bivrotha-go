package bivrotha

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestRecommendPagesFollowsNextCursor(t *testing.T) {
	var bodies []map[string]any
	next := map[string]any{"c1": "c2"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		bodies = append(bodies, m)
		out := map[string]any{"recId": "rec_1", "items": []any{}}
		switch m["cursor"] {
		case nil:
			out["nextCursor"] = "c1"
		case "c1":
			out["nextCursor"] = next["c1"]
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k"})
	pages := 0
	err := cl.RecommendPages(context.Background(), RecommendRequest{Subject: "anon-1", Slot: "grid", Limit: 2, Fields: []string{"name"}},
		func(map[string]any) error { pages++; return nil })
	if err != nil || pages != 3 {
		t.Fatalf("pages %d err %v", pages, err)
	}
	want := []map[string]any{
		{"subject": "anon-1", "slot": "grid", "limit": 2.0, "fields": []any{"name"}, "paging": true},
		{"limit": 2.0, "fields": []any{"name"}, "cursor": "c1"},
		{"limit": 2.0, "fields": []any{"name"}, "cursor": "c2"},
	}
	if !reflect.DeepEqual(bodies, want) {
		t.Fatalf("bodies %v, want %v", bodies, want)
	}
}

func TestRecommendPagesStopsWhenTheCallbackFails(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"items":[],"nextCursor":"c1"}`))
	}))
	defer srv.Close()
	cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k"})
	stop := errors.New("stop")
	if err := cl.RecommendPages(context.Background(), RecommendRequest{Limit: 2}, func(map[string]any) error { return stop }); err != stop || calls != 1 {
		t.Fatalf("err %v calls %d", err, calls)
	}
}

func TestRecommendCursorExpiredMatchesTheSentinel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(410)
		_, _ = w.Write([]byte(`{"error":"cursor_expired","message":"start again without a cursor"}`))
	}))
	defer srv.Close()
	cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k"})
	_, err := cl.Recommend(context.Background(), RecommendRequest{Cursor: "old", Limit: 2})
	if !errors.Is(err, ErrCursorExpired) {
		t.Fatalf("err %v", err)
	}
}

func TestRecommendMixBodyAndServed(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"strategy":"mix","items":[],"mix":[{"strategy":"for_you","share":0.6,"served":0,"fallback":"no_consent"},{"strategy":"newest","share":0.4,"served":10}]}`))
	}))
	defer srv.Close()
	cl, _ := New(Options{BaseURL: srv.URL, APIKey: "k"})
	res, err := cl.Recommend(context.Background(), RecommendRequest{Subject: "acct-42", Catalog: "shop", Limit: 10,
		Mix: []RecommendMixEntry{{Strategy: "for_you", Share: 0.6}, {Strategy: "newest", Share: 0.4}}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got["mix"], []any{map[string]any{"strategy": "for_you", "share": 0.6}, map[string]any{"strategy": "newest", "share": 0.4}}) {
		t.Fatalf("body %v", got)
	}
	want := []RecommendMixServed{{"for_you", 0.6, 0, "no_consent"}, {"newest", 0.4, 10, ""}}
	if m := MixServed(res); !reflect.DeepEqual(m, want) {
		t.Fatalf("mix %v, want %v", m, want)
	}
}
