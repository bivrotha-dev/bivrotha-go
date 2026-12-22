package bivrotha

import (
	"context"
	"net/http"
)

type subjectKey struct{}

// WithSubject returns ctx carrying s, so code below a request handler can track for the request's
// subject without passing it through every call (see Client.TrackCtx).
func WithSubject(ctx context.Context, s Subject) context.Context {
	return context.WithValue(ctx, subjectKey{}, s)
}

// FromContext returns the subject WithSubject put in ctx.
func FromContext(ctx context.Context) (Subject, bool) {
	s, ok := ctx.Value(subjectKey{}).(Subject)
	return s, ok
}

// TrackCtx is Track for the subject of ctx: an event without a subject of its own gets it.
func (c *Client) TrackCtx(ctx context.Context, e Event, opts ...SendOption) (sent bool, err error) {
	if s, ok := FromContext(ctx); ok && e.Subject == (Subject{}) {
		e.Subject = s
	}
	return c.Track(ctx, e, opts...)
}

// SubjectMiddleware puts the visitor's anonymous id (the `bvr_aid` cookie the browser SDK writes with
// storage "cookie") in the request's context. accountID, when not nil, supplies the signed-in account.
func SubjectMiddleware(next http.Handler, accountID func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var s Subject
		if ck, err := r.Cookie("bvr_aid"); err == nil {
			s.AnonymousID = ck.Value
		}
		if accountID != nil {
			s.AccountID = accountID(r)
		}
		next.ServeHTTP(w, r.WithContext(WithSubject(r.Context(), s)))
	})
}
