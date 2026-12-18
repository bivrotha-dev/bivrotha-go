package bivrotha

import (
	"reflect"
	"testing"
)

func TestMergeListDedupesAndSkipsEmpty(t *testing.T) {
	got := mergeList([]any{"a", "b", 3}, []string{"b", "", "c"})
	if !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("got %v", got)
	}
}
