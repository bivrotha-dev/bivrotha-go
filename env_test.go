package bivrotha

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
)

func TestEnvDefaultPrefersNewNames(t *testing.T) {
	for _, n := range []string{"BIVROTHA_ORG", "NET_ORG", "BIVROTHA_TOKEN", "NET_TOKEN"} {
		t.Setenv(n, "")
	}
	t.Setenv("NET_ORG", "old")
	if EnvDefault("ORG") != "old" {
		t.Fatal("NET_ fallback")
	}
	t.Setenv("BIVROTHA_ORG", "new")
	if EnvDefault("ORG") != "new" {
		t.Fatal("BIVROTHA_ first")
	}
	t.Setenv("NET_API_TOKEN", "legacy")
	if EnvDefault("TOKEN") != "legacy" {
		t.Fatal("NET_API_TOKEN")
	}
}

func TestNewReadsSharedEnv(t *testing.T) {
	t.Setenv("BIVROTHA_API_KEY", "bvk_env")
	t.Setenv("BIVROTHA_PROPERTY_ID", "p_env")
	t.Setenv("BIVROTHA_EDGE_URL", "")
	t.Setenv("NET_EDGE_URL", "")
	c, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.o.APIKey != "bvk_env" || c.o.PropertyID != "p_env" || c.o.BaseURL != DefaultEdgeURL {
		t.Fatalf("got %+v", c.o)
	}
}

// DX-11: a server SDK warns once, at construction, when APIKey is not a bvk_ secret key.
func TestAPIKeyPrefixWarning(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	for key, want := range map[string]int{"bvk_x": 0, "bvp_x": 1} {
		buf.Reset()
		if _, err := New(Options{APIKey: key}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(buf.String(), "expected a bvk_ secret key"); got != want {
			t.Fatalf("%s: %d warnings, want %d", key, got, want)
		}
		if strings.Contains(buf.String(), key) {
			t.Fatal("the warning holds the key")
		}
	}
}
