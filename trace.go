package bivrotha

import (
	"context"
	"regexp"
	"strings"
)

// W3C trace context for events (DX-107). The edge keeps a valid traceparent beside the event's
// receipt (GET /v1/events/{id} returns traceId) and drops an invalid one with a warning, so the SDK
// sends only values that pass the same check.
var traceparentRE = regexp.MustCompile(`^[0-9a-f]{2}-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$`)

// ValidTraceparent returns v when it is valid W3C trace context (lowercase hex, version not ff,
// trace and parent ids not all zero), else "".
func ValidTraceparent(v string) string {
	m := traceparentRE.FindStringSubmatch(v)
	if m == nil || strings.HasPrefix(v, "ff-") || strings.Trim(m[1], "0") == "" || strings.Trim(m[2], "0") == "" {
		return ""
	}
	return v
}

// pickTraceparent is the first valid candidate, else "".
func pickTraceparent(candidates ...string) string {
	for _, c := range candidates {
		if v := ValidTraceparent(c); v != "" {
			return v
		}
	}
	return ""
}

type traceKey struct{}

// ContextWithTraceparent carries the incoming request's traceparent header to every event tracked
// with the returned context. A per-event WithTraceparent wins; an invalid value is ignored.
func ContextWithTraceparent(ctx context.Context, traceparent string) context.Context {
	return context.WithValue(ctx, traceKey{}, traceparent)
}

func ctxTraceparent(ctx context.Context) string {
	s, _ := ctx.Value(traceKey{}).(string)
	return s
}
