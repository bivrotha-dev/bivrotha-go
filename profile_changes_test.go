package bivrotha

import (
	"context"
	"encoding/json"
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

func ptr[T any](v T) *T { return &v }
