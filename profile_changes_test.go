package bivrotha

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestMergeListDedupesAndSkipsEmpty(t *testing.T) {
	got := mergeList([]any{"a", "b", 3}, []string{"b", "", "c"})
	if !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("got %v", got)
	}
}

func TestFollowRejectsAnUnknownKindAndFiltersEncode(t *testing.T) {
	c := &Client{}
	if ok, err := c.Follow(context.Background(), "u", "seller", "a"); ok || err == nil {
		t.Fatalf("ok %v err %v", ok, err)
	}
	b, err := json.Marshal(RecommendFilters{
		Attributes:    map[string]any{"size": []string{"M", "L"}, "age": RecommendRange{Gte: ptr(2.0)}},
		ExcludeOwners: []string{"s1"},
		HasImage:      ptr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"attributes":{"age":{"gte":2},"size":["M","L"]},"excludeOwners":["s1"],"hasImage":true}`
	if string(b) != want {
		t.Fatalf("got %s", b)
	}
}

func TestSetSizesSendsEntriesWithoutUnsetKeys(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "k"})
	c.SetConsent("personalization")
	ok, err := c.SetSizes(context.Background(), "u1", []SizeEntry{
		{Domain: "shoes", Value: "10.5", System: "us", Scale: "mens"},
		{Domain: "tops", Value: "M"},
	})
	if err != nil || !ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	want := `{"values":{"sizes":[{"domain":"shoes","value":"10.5","system":"us","scale":"mens"},{"domain":"tops","value":"M"}]}}`
	if body != want {
		t.Fatalf("got %s", body)
	}
}

func ptr[T any](v T) *T { return &v }

func TestItemWithVectorsKeepsTheItemAndSendsNullToRemove(t *testing.T) {
	item := map[string]any{"id": "a"}
	got := ItemWithVectors(item, map[string][]float64{"image": {0.1, 0.2}, "text": nil})
	b, _ := json.Marshal(got)
	if string(b) != `{"id":"a","vectors":{"image":[0.1,0.2],"text":null}}` {
		t.Fatalf("got %s", b)
	}
	if _, ok := item["vectors"]; ok {
		t.Fatal("input item was changed")
	}
	rb, _ := json.Marshal(RecommendRequest{Strategy: StrategyVisuallySimilar, Rules: map[string]any{"vectorBlend": 0.3}})
	if string(rb) != `{"strategy":"visually_similar","rules":{"vectorBlend":0.3}}` {
		t.Fatalf("got %s", rb)
	}
}

// RC-63: the complements strategy carries its weights in Rules, and the catalog map has typed calls.
func TestStrategyComplementsBody(t *testing.T) {
	rb, _ := json.Marshal(RecommendRequest{
		Strategy: StrategyComplements, ItemID: "T1",
		Rules: map[string]any{"complements": map[string]any{"weights": map[string]any{"price": 0.3}}},
	})
	if string(rb) != `{"strategy":"complements","itemId":"T1","rules":{"complements":{"weights":{"price":0.3}}}}` {
		t.Fatalf("got %s", rb)
	}
}
