package bivrotha

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
)

func TestIdentifierHelpersConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		IdentifierHelpers struct {
			Cases []struct {
				Name               string
				Fn, Kind           string
				Input              any
				Allow, Deny        []string
				DefaultCallingCode string
				Expect             any
			}
		}
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	if len(whole.IdentifierHelpers.Cases) == 0 {
		t.Fatal("no identifierHelpers cases in conformance.json")
	}
	for _, c := range whole.IdentifierHelpers.Cases {
		var got any
		str := func(v string, ok bool) any {
			if !ok {
				return nil
			}
			return v
		}
		switch c.Fn {
		case "normalizeEmail":
			got = str(NormalizeEmail(c.Input.(string)))
		case "normalizePhone":
			got = str(NormalizePhone(c.Input.(string), c.DefaultCallingCode))
		case "hashIdentifier":
			got = str(HashIdentifier(c.Kind, c.Input.(string), c.DefaultCallingCode))
		default:
			got = ScrubPII(c.Input, ScrubOptions{Allow: c.Allow, Deny: c.Deny})
		}
		if !reflect.DeepEqual(got, c.Expect) {
			t.Errorf("%s: got %v want %v", c.Name, got, c.Expect)
		}
	}
}

func TestSubjectContext(t *testing.T) {
	if _, ok := FromContext(context.Background()); ok {
		t.Fatal("no subject expected")
	}
	var got Subject
	h := SubjectMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = FromContext(r.Context())
	}), func(*http.Request) string { return "acct1" })
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "bvr_aid", Value: "a1"})
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != (Subject{AccountID: "acct1", AnonymousID: "a1"}) {
		t.Fatalf("got %+v", got)
	}
}
