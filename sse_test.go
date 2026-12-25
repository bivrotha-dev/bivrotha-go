package bivrotha

import (
	"reflect"
	"strings"
	"testing"
)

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
