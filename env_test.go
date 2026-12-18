package bivrotha

import "testing"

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
