package bivrotha

import "os"

// DefaultEdgeURL is used when neither Options.BaseURL nor BIVROTHA_EDGE_URL is set.
const DefaultEdgeURL = "https://edge.bivrotha.com"

// EnvDefault reads one of the variables the CLI, the MCP server and every server SDK share
// (CLI-1): BIVROTHA_<name> wins; NET_<name> is the deprecated pre-rename spelling. Names:
// API_KEY, PROPERTY_ID, EDGE_URL, API_URL, TOKEN, ORG. Empty counts as unset.
func EnvDefault(name string) string {
	if v := os.Getenv("BIVROTHA_" + name); v != "" {
		return v
	}
	if v := os.Getenv("NET_" + name); v != "" {
		return v
	}
	if name == "TOKEN" {
		return os.Getenv("NET_API_TOKEN")
	}
	return ""
}

// withEnv fills unset BaseURL, APIKey and PropertyID from the shared variables.
func withEnv(o Options) Options {
	if o.BaseURL == "" {
		o.BaseURL = EnvDefault("EDGE_URL")
	}
	if o.BaseURL == "" {
		o.BaseURL = DefaultEdgeURL
	}
	if o.APIKey == "" && o.ClientID == "" {
		o.APIKey = EnvDefault("API_KEY")
	}
	if o.PropertyID == "" {
		o.PropertyID = EnvDefault("PROPERTY_ID")
	}
	if o.Org == "" {
		o.Org = EnvDefault("ORG")
	}
	return o
}
