package bivrotha

import (
	"context"
	"strconv"
	"time"
)

// ReceiptCounters are the nine counters of a 202; every one is always present.
type ReceiptCounters struct {
	Accepted    int `json:"accepted"`
	Quarantined int `json:"quarantined"`
	Duplicate   int `json:"duplicate"`
	Test        int `json:"test"`
	Rejected    int `json:"rejected"`
	Valid       int `json:"valid"`
	Anonymous   int `json:"anonymous"`
	Sampled     int `json:"sampled"`
	OverBudget  int `json:"overBudget"`
}

// ReceiptField is one entry of a receipt's fields or warnings.
type ReceiptField struct {
	Path    string `json:"path"`
	Rule    string `json:"rule"`
	Message string `json:"message,omitempty"`
}

// ReceiptFate is what became of an event a waiting write carried. Status is queued when the time ran
// out before the engine consumed the event.
type ReceiptFate struct {
	Status string   `json:"status"`
	Reason string   `json:"reason,omitempty"`
	Detail []string `json:"detail,omitempty"`
}

// Receipt is the edge's answer for one event of a write.
type Receipt struct {
	Index    int    `json:"index"`
	ID       string `json:"id,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	// Status: accepted, quarantined, duplicate, test, rejected, valid, anonymous, sampled or overBudget.
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	// DuplicateOf (duplicate): the id of the first event it repeats.
	DuplicateOf string `json:"duplicateOf,omitempty"`
	// FirstReceivedAt (duplicate): when the edge first received that event (RFC 3339).
	FirstReceivedAt string `json:"firstReceivedAt,omitempty"`
	// PayloadMatches (duplicate): whether the body equals the first one's; false means the first
	// body stays and yours is ignored. nil when the first body is unknown.
	PayloadMatches *bool          `json:"payloadMatches,omitempty"`
	Fields         []ReceiptField `json:"fields,omitempty"`
	Warnings       []ReceiptField `json:"warnings,omitempty"`
	Purposes       []string       `json:"purposes,omitempty"`
	// Fate is present on a write that waited (EV-19).
	Fate *ReceiptFate `json:"fate,omitempty"`
}

// WaitOutcome is receipts.wait, the outcome of a wait=processed write.
type WaitOutcome struct {
	// Reached: every waited event left the queue and the answer was a 200.
	Reached  bool `json:"reached"`
	WaitedMs int  `json:"waitedMs"`
	// Skipped is "busy" when the edge held its maximum number of waiting requests and did not wait.
	Skipped string `json:"skipped,omitempty"`
}

// Receipts is the 202 body of every edge write route.
type Receipts struct {
	ReceiptCounters
	DryRun bool `json:"dryRun"`
	// PolicyVersion is the version of the event policy the edge judged these events by (0 = none saved).
	PolicyVersion int `json:"policyVersion"`
	// Replayed: every event of the request was a duplicate, a retry of a request that already landed.
	Replayed bool `json:"replayed"`
	// PayloadMismatches counts duplicates whose body differs from the first one; 0 when none.
	PayloadMismatches int           `json:"payloadMismatches,omitempty"`
	Note              string        `json:"note,omitempty"`
	Warnings          []ReceiptWarn `json:"warnings"`
	Events            []Receipt     `json:"events"`
	RequestID         string        `json:"requestId"`
	Wait              *WaitOutcome  `json:"wait,omitempty"`
}

// ReceiptWarn is one entry of Receipts.Warnings.
type ReceiptWarn struct {
	EventID string `json:"eventId"`
	Path    string `json:"path"`
	Rule    string `json:"rule"`
}

// WaitedWrite is what a write with WaitProcessed returns: the event's fate and the full receipts.
type WaitedWrite struct {
	WaitOutcome
	// Fate of the event; nil when the edge did not accept it (read Receipts.Events).
	Fate     *ReceiptFate
	Receipts Receipts
}

// BatchDefaults are fields shared by the events of one batch, sent once in `defaults` and applied by
// the edge to each event that lacks them (EV-20). Subject, Context and Provenance merge one level
// deep (the event's keys win); the rest are whole values; a null in the event opts out. This client
// always sends its own purposes and provenance, so use defaults for Context, ConsentRef and SentAt.
type BatchDefaults struct {
	Subject    *WireSubject      `json:"subject,omitempty"`
	Purposes   []string          `json:"purposes,omitempty"`
	Context    *WireContext      `json:"context,omitempty"`
	SentAt     string            `json:"sentAt,omitempty"` // client clock at send time; the edge removes skew
	ConsentRef string            `json:"consentRef,omitempty"`
	Provenance map[string]string `json:"provenance,omitempty"`
	Test       bool              `json:"test,omitempty"`
}

type sendOpts struct {
	wait        bool
	timeout     time.Duration
	traceparent string
	defaults    *BatchDefaults
}

// SendOption changes one Track, TrackWait, Batch or BatchReceipts call.
type SendOption func(*sendOpts)

// WaitProcessed makes a write wait until the engine has processed the event (wait=processed, EV-19)
// for at most timeout (100ms to 10s, clamped; 0 means the edge default of 2s). The event is sent now,
// never queued offline; TrackWait returns its fate.
func WaitProcessed(timeout time.Duration) SendOption {
	return func(o *sendOpts) { o.wait, o.timeout = true, timeout }
}

// WithTraceparent attaches W3C trace context to the event; an invalid value is not sent.
// Default: the traceparent of ContextWithTraceparent.
func WithTraceparent(traceparent string) SendOption {
	return func(o *sendOpts) { o.traceparent = traceparent }
}

// WithDefaults sends fields shared by a batch once, in `defaults` (Batch and BatchReceipts only).
func WithDefaults(d BatchDefaults) SendOption {
	return func(o *sendOpts) { o.defaults = &d }
}

func buildOpts(opts []SendOption) sendOpts {
	var o sendOpts
	for _, f := range opts {
		f(&o)
	}
	return o
}

// waitQuery is the query of a waiting write.
func (o sendOpts) waitQuery() string {
	if !o.wait {
		return ""
	}
	q := "?wait=processed"
	if o.timeout > 0 {
		ms := min(max(o.timeout.Milliseconds(), 100), 10000)
		q += "&timeoutMs=" + strconv.FormatInt(ms, 10)
	}
	return q
}

// tracedEnvelope is the envelope plus the top-level traceparent the generated type lacks.
type tracedEnvelope struct {
	WireEnvelope
	Traceparent string `json:"traceparent,omitempty"`
}

type waitExtraKey struct{}

// waitContext lengthens the HTTP timeout of this call by the wait, so a long wait is not cut off by
// the client's own timeout.
func (o sendOpts) waitContext(ctx context.Context) context.Context {
	if !o.wait {
		return ctx
	}
	d := o.timeout
	if d <= 0 {
		d = 2 * time.Second
	}
	return context.WithValue(ctx, waitExtraKey{}, min(max(d, 100*time.Millisecond), 10*time.Second))
}
