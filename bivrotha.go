// Package bivrotha is the server SDK for Go (stdlib only). It mirrors sdk/node.
//
// Consent is fail-closed: nothing is sent until SetConsent is called, and only
// events whose purpose is granted leave the process.
package bivrotha

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	mrand "math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DefaultPurpose = "analytics"

// Version is this SDK's release; the v<Version> tag publishes it (CI checks they match).
const Version = "0.5.0"

// DefaultTokenURL is where the management app issues edge JWTs for ClientID/ClientSecret.
const DefaultTokenURL = "https://app.bivrotha.com/api/oauth/token"

type Props = map[string]any

// Subject identifies who an event is about.
type Subject struct {
	AccountID   string `json:"accountId,omitempty"`
	AnonymousID string `json:"anonymousId,omitempty"`
}

type Contact struct {
	Email string `json:"email,omitempty"`
	Phone string `json:"phone,omitempty"`
}

// Event is one batch item. Empty Purpose means DefaultPurpose.
type Event struct {
	Name    string
	Props   Props
	Subject Subject
	Purpose string
}

type Options struct {
	BaseURL      string
	APIKey       string
	ClientID     string
	ClientSecret string
	PropertyID   string // set: APIKey is a property secret, sent as X-Bivrotha-* headers
	TokenURL     string // client-credentials endpoint; empty means DefaultTokenURL
	MaxRetries   int    // 0 means 3; negative disables retries
	HTTP         *http.Client
	Sleep        func(time.Duration)
	FlagsTTL     time.Duration // poll mode: how long the flag ruleset is cached; 0 means 30s
	// FlagsMode is "stream" (default: GET /v1/flags/stream keeps the ruleset current within
	// seconds, started on the first flag call; stop it with Close) or "poll" (ETag re-read per TTL).
	FlagsMode   string
	Environment string // overrides the property environment in the flag document; also the data space of management calls (?environment=, prod is not sent)
	// OfflineDir, when set, keeps sends that fail transiently in an outbox file there; they are
	// replayed in order after the next successful send or by FlushOffline.
	OfflineDir string
	// Org (default BIVROTHA_ORG) is sent as ?orgId on management calls, for tokens that reach several orgs.
	Org string
	// APIVersion is the contract date (YYYY-MM-DD) this client was built against, sent as the
	// API-Version header on every call. It asserts a minimum and never selects behaviour: a date later
	// than the server's is refused (400 invalid_request, rule unknown_version), one older than the
	// oldest kept contract too (version_retired).
	APIVersion string
}

// FieldError names one invalid request field.
type FieldError struct {
	Path string `json:"path"`
	Rule string `json:"rule"`
}

// Sentinels for errors.Is on *Error: a 402 plan_upgrade_required (see RequiredPlan, Feature) and a
// stale or foreign list cursor (400 invalid_request with field rule invalid_cursor, Code "invalid_cursor").
var (
	ErrPlanUpgradeRequired = errors.New("bivrotha: plan_upgrade_required")
	ErrInvalidCursor       = errors.New("bivrotha: invalid_cursor")
	ErrQuotaExceeded       = errors.New("bivrotha: quota_exceeded")
	// ErrCursorExpired is a paged recommend cursor past its 30 minutes (410 cursor_expired): start again without a cursor.
	ErrCursorExpired = errors.New("bivrotha: cursor_expired")
)

// Error is returned for non-retryable (or exhausted) HTTP failures. Code, Message, Fields,
// RequestID, Docs, retryable and RetryAfter come from the API error shape
// {error, message, fields, requestId, docs, retryable, retryAfter}.
type Error struct {
	Status    int
	Body      string
	Code      string
	Message   string
	Fields    []FieldError
	RequestID string
	Docs      string
	// RetryAfter is the seconds to wait before trying again (the Retry-After header, else the
	// body's retryAfter); 0 when neither says.
	RetryAfter int
	// retryable is the body's own answer; nil for an older server, then the status decides.
	retryable *bool
	// Set on 402 plan_upgrade_required.
	RequiredPlan, Feature string
	// Set on 429 quota_exceeded (OP-45), never retried: the quota on Meter is used up until ResetsAt
	// (RFC 3339); Scope is "plan" or "dev_allowance"; RetryAfter is the seconds to the reset.
	Meter    string
	Scope    string
	Limit    int
	Used     int
	ResetsAt string

	UpgradeURL string
}

func newError(status int, body string) *Error {
	var j struct {
		Error      string       `json:"error"`
		Code       string       `json:"code"`
		Message    string       `json:"message"`
		Fields     []FieldError `json:"fields"`
		RequestID  string       `json:"requestId"`
		Docs       string       `json:"docs"`
		Retryable  *bool        `json:"retryable"`
		RetryAt    float64      `json:"retryAfter"`
		Required   string       `json:"requiredPlan"`
		Feature    string       `json:"feature"`
		Meter      string       `json:"meter"`
		Scope      string       `json:"scope"`
		Limit      int          `json:"limit"`
		Used       int          `json:"used"`
		ResetsAt   string       `json:"resetsAt"`
		UpgradeURL string       `json:"upgradeUrl"`
	}
	_ = json.Unmarshal([]byte(body), &j) // non-JSON bodies keep the zero values
	e := &Error{
		Status: status, Body: body, Code: j.Error, Message: j.Message,
		Fields: j.Fields, RequestID: j.RequestID, Docs: j.Docs,
		RequiredPlan: j.Required, Feature: j.Feature,
		Meter: j.Meter, Scope: j.Scope, Limit: j.Limit, Used: j.Used, ResetsAt: j.ResetsAt, UpgradeURL: j.UpgradeURL,
		retryable: j.Retryable, RetryAfter: int(math.Ceil(j.RetryAt)),
	}
	if e.Code == "" {
		e.Code = j.Code
	}
	for _, f := range e.Fields {
		if f.Rule == "invalid_cursor" {
			e.Code = "invalid_cursor"
		}
	}
	if e.Code == "" {
		e.Code = fmt.Sprintf("http_%d", status)
	}
	if e.Message == "" {
		e.Message = body
		if len(e.Message) > 500 {
			e.Message = e.Message[:500]
		}
	}
	if e.Message == "" {
		e.Message = e.Code
	}
	return e
}

func (e *Error) Error() string {
	return fmt.Sprintf("bivrotha: http %d %s: %s", e.Status, e.Code, e.Message)
}

// Is matches ErrPlanUpgradeRequired, ErrInvalidCursor and ErrQuotaExceeded by Code.
func (e *Error) Is(target error) bool {
	return (target == ErrPlanUpgradeRequired && e.Code == "plan_upgrade_required") ||
		(target == ErrInvalidCursor && e.Code == "invalid_cursor") ||
		(target == ErrQuotaExceeded && e.Code == "quota_exceeded") ||
		(target == ErrCursorExpired && e.Code == "cursor_expired")
}

// Retryable is the body's retryable when the server sent it, else true for 408, 429 and 5xx.
// Never 429 quota_exceeded (used up until ResetsAt) or erase_rate_limited: the hourly erase limit does not clear by retrying; wait RetryAfter seconds.
func (e *Error) Retryable() bool {
	if e.Code == "erase_rate_limited" || e.Code == "quota_exceeded" {
		return false
	}
	if e.retryable != nil {
		return *e.retryable
	}
	return e.Status == 408 || e.Status == 429 || e.Status >= 500
}

type Client struct {
	o       Options
	mu      sync.Mutex
	jwt     string
	jwtExp  time.Time
	consent map[string]bool // nil = unset = denied
	flags   *flagCache
	exposed map[string]bool
	stream  flagStream
	outbox  sync.Mutex
}

// New builds a client. Unset BaseURL, APIKey and PropertyID come from BIVROTHA_EDGE_URL,
// BIVROTHA_API_KEY and BIVROTHA_PROPERTY_ID (NET_* still work), like the CLI and MCP server.
func New(o Options) (*Client, error) {
	o = withEnv(o)
	if o.APIKey == "" && (o.ClientID == "" || o.ClientSecret == "") {
		return nil, fmt.Errorf("bivrotha: APIKey or ClientID+ClientSecret required")
	}
	// Credential kind by prefix (DX-11): a server SDK takes a bvk_ secret key. Never printed.
	if o.APIKey != "" && !strings.HasPrefix(o.APIKey, "bvk_") {
		log.Print("bivrotha: APIKey: expected a bvk_ secret key")
	}
	o.BaseURL = strings.TrimRight(o.BaseURL, "/")
	if o.MaxRetries == 0 {
		o.MaxRetries = 3
	} else if o.MaxRetries < 0 {
		o.MaxRetries = 0
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 10 * time.Second}
	}
	if o.Sleep == nil {
		o.Sleep = time.Sleep
	}
	return &Client{o: o}, nil
}

// SetConsent replaces the granted purposes. Until called, every send is dropped.
func (c *Client) SetConsent(purposes ...string) {
	m := make(map[string]bool, len(purposes))
	for _, p := range purposes {
		m[p] = true
	}
	c.mu.Lock()
	c.consent = m
	c.mu.Unlock()
}

func (c *Client) allowed(p string) bool {
	if p == "" {
		p = DefaultPurpose
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.consent[p]
}

var nonPhone = regexp.MustCompile(`[^\d+]`)

// NormalizeContact lowercases/trims email and reduces phone to E.164-ish. The edge tokenises.
func NormalizeContact(c Contact) Contact {
	var out Contact
	if c.Email != "" {
		out.Email = strings.ToLower(strings.TrimSpace(c.Email))
	}
	if c.Phone != "" {
		d := nonPhone.ReplaceAllString(c.Phone, "")
		if strings.HasPrefix(d, "+") {
			d = "+" + strings.ReplaceAll(d[1:], "+", "")
		}
		out.Phone = d
	}
	return out
}

// uuid returns a UUIDv7 (the edge requires v7 event ids).
func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	ms := uint64(time.Now().UnixMilli())
	for i := 0; i < 6; i++ {
		b[i] = byte(ms >> (8 * (5 - i)))
	}
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (c *Client) token(ctx context.Context) (string, error) {
	if c.o.APIKey != "" {
		return c.o.APIKey, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.jwt != "" && time.Until(c.jwtExp) > 30*time.Second {
		return c.jwt, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.o.ClientID}, "client_secret": {c.o.ClientSecret}}
	tokenURL := c.o.TokenURL
	if tokenURL == "" {
		tokenURL = DefaultTokenURL
	}
	req, err := http.NewRequestWithContext(ctx, "POST", tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	res, err := c.o.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return "", newError(res.StatusCode, "token request failed")
	}
	var j struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return "", err
	}
	c.jwt, c.jwtExp = j.AccessToken, time.Now().Add(time.Duration(j.ExpiresIn)*time.Second)
	return c.jwt, nil
}

func (c *Client) send(ctx context.Context, method, path string, body any, idem string, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		last := attempt >= c.o.MaxRetries
		status, raw, hdr, err := c.once(ctx, method, path, payload, idem)
		if err == nil && status < 300 {
			if out != nil && len(raw) > 0 && status != 204 {
				return json.Unmarshal(raw, out)
			}
			return nil
		}
		var wait time.Duration
		if err == nil {
			e := newError(status, string(raw))
			// the Retry-After header beats the body's retryAfter
			if n, _ := strconv.Atoi(hdr.Get("Retry-After")); n > 0 {
				e.RetryAfter = n
			}
			if !e.Retryable() || last {
				return e
			}
			wait = time.Duration(e.RetryAfter) * time.Second
		}
		if err != nil && (last || ctx.Err() != nil) {
			return err
		}
		jitter := time.Duration(mrand.Float64() * math.Min(5000, 100*math.Pow(2, float64(attempt))) * float64(time.Millisecond))
		c.o.Sleep(max(wait, jitter))
	}
}

// authorize sets the property-secret headers or the bearer token on req, and the API-Version pin.
func (c *Client) authorize(ctx context.Context, req *http.Request) error {
	if c.o.APIVersion != "" {
		req.Header.Set("api-version", c.o.APIVersion)
	}
	if c.o.PropertyID != "" {
		req.Header.Set("x-bivrotha-property", c.o.PropertyID)
		req.Header.Set("x-bivrotha-secret", c.o.APIKey)
		return nil
	}
	tok, err := c.token(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bearer "+tok)
	return nil
}

func (c *Client) once(ctx context.Context, method, path string, payload []byte, idem string) (int, []byte, http.Header, error) {
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	u := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		u = c.o.BaseURL + path
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	if err := c.authorize(ctx, req); err != nil {
		return 0, nil, nil, err
	}
	if payload != nil {
		req.Header.Set("content-type", "application/json")
	}
	if idem != "" {
		req.Header.Set("idempotency-key", idem)
	}
	hc := c.o.HTTP
	if d, ok := ctx.Value(waitExtraKey{}).(time.Duration); ok && hc.Timeout > 0 {
		cp := *hc
		cp.Timeout += d
		hc = &cp
	}
	res, err := hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	return res.StatusCode, raw, res.Header, err
}

// envelope builds the proto-JSON event.v1.Envelope. The scoped id is the anonymous id only: with an
// account id alone the edge stores the event under the account, and an event id never stands in for a subject.
func envelope(id, name string, props Props, who Subject, purpose string, ids []WireIdentifier) WireEnvelope {
	if purpose == "" {
		purpose = DefaultPurpose
	}
	if p, ok := purposes[purpose]; ok {
		purpose = p
	}
	if props == nil {
		props = Props{}
	}
	return WireEnvelope{
		EventId: id, EventName: name, SchemaVersion: 1, OccurredAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Subject:    &WireSubject{PropertyIdScoped: who.AnonymousID, AccountId: who.AccountID, Identifiers: ids},
		Purposes:   []string{purpose},
		Attributes: props,
		Provenance: &WireProvenance{Sdk: "bivrotha-go", SdkVersion: Version},
	}
}

// Track returns sent=false (nothing on the wire) when the purpose is not consented.
// The idempotency key is generated once and reused across retries. Options: WithTraceparent,
// WaitProcessed (see TrackWait for the fate).
func (c *Client) Track(ctx context.Context, e Event, opts ...SendOption) (sent bool, err error) {
	_, sent, err = c.track(ctx, e, buildOpts(opts))
	return sent, err
}

// TrackWait sends the event now and waits until the engine has processed it (EV-19), for the
// WaitProcessed timeout (edge default 2s when none is given). It returns the event's fate and the
// receipts; Reached is false when the time ran out (Fate.Status is then "queued"). nil, nil when the
// purpose is not consented.
func (c *Client) TrackWait(ctx context.Context, e Event, opts ...SendOption) (*WaitedWrite, error) {
	o := buildOpts(opts)
	o.wait = true
	w, sent, err := c.track(ctx, e, o)
	if !sent {
		return nil, err
	}
	return w, err
}

func (c *Client) track(ctx context.Context, e Event, o sendOpts) (*WaitedWrite, bool, error) {
	if !c.allowed(e.Purpose) {
		return nil, false, nil
	}
	id := uuid()
	body := tracedEnvelope{envelope(id, e.Name, e.Props, e.Subject, e.Purpose, nil), pickTraceparent(o.traceparent, ctxTraceparent(ctx))}
	if !o.wait {
		return nil, true, c.deliver(ctx, RouteEvents, body, id)
	}
	// sent now, not queued: the answer is the settled fate
	var r Receipts
	if err := c.send(o.waitContext(ctx), "POST", RouteEvents+o.waitQuery(), body, id, &r); err != nil {
		return nil, true, err
	}
	w := &WaitedWrite{Receipts: r}
	if r.Wait != nil {
		w.WaitOutcome = *r.Wait
	}
	if len(r.Events) > 0 {
		w.Fate = r.Events[0].Fate
	}
	return w, true, nil
}

func (c *Client) batchItems(ctx context.Context, events []Event, o sendOpts) []tracedEnvelope {
	items := []tracedEnvelope{}
	tp := pickTraceparent(o.traceparent, ctxTraceparent(ctx))
	for _, e := range events {
		if c.allowed(e.Purpose) {
			items = append(items, tracedEnvelope{envelope(uuid(), e.Name, e.Props, e.Subject, e.Purpose, nil), tp})
		}
	}
	return items
}

func batchBody(items []tracedEnvelope, o sendOpts) map[string]any {
	body := map[string]any{"events": items}
	if o.defaults != nil {
		body["defaults"] = o.defaults
	}
	return body
}

// Batch sends only consented events and returns how many. Options: WithDefaults, WithTraceparent
// (one traceparent for every event of the batch).
func (c *Client) Batch(ctx context.Context, events []Event, opts ...SendOption) (int, error) {
	o := buildOpts(opts)
	items := c.batchItems(ctx, events, o)
	if len(items) == 0 {
		return 0, nil
	}
	return len(items), c.deliver(ctx, RouteBatch, batchBody(items, o), uuid())
}

// BatchReceipts is Batch that returns the edge's receipts: per-event status, Replayed (the whole
// request was a retry that already landed) and PayloadMismatches (duplicates whose body differs from
// the first), and for a duplicate PayloadMatches, DuplicateOf and FirstReceivedAt. It is sent now,
// never queued offline. nil receipts when no event is consented.
func (c *Client) BatchReceipts(ctx context.Context, events []Event, opts ...SendOption) (*Receipts, error) {
	o := buildOpts(opts)
	items := c.batchItems(ctx, events, o)
	if len(items) == 0 {
		return nil, nil
	}
	var r Receipts
	if err := c.send(ctx, "POST", RouteBatch, batchBody(items, o), uuid(), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Identify sends the normalised raw contact over TLS; the edge tokenises it.
func (c *Client) Identify(ctx context.Context, who Subject, contact *Contact, traits Props, purpose string) (bool, error) {
	if !c.allowed(purpose) {
		return false, nil
	}
	var ids []WireIdentifier
	if contact != nil {
		n := NormalizeContact(*contact)
		if n.Email != "" {
			ids = append(ids, WireIdentifier{Kind: "email", Value: n.Email})
		}
		if n.Phone != "" {
			ids = append(ids, WireIdentifier{Kind: "phone", Value: n.Phone})
		}
	}
	id := uuid()
	body := tracedEnvelope{envelope(id, "identify", traits, who, purpose, ids), pickTraceparent(ctxTraceparent(ctx))}
	return true, c.deliver(ctx, RouteIdentify, body, id)
}

func (c *Client) Features(ctx context.Context, subject string, patterns []string, purpose string) (map[string]any, error) {
	q := url.Values{"keys": {strings.Join(patterns, ",")}, "purpose": {purpose}}
	var out map[string]any
	err := c.send(ctx, "GET", strings.Replace(RouteProfileFeatures, "{subject}", url.PathEscape(subject), 1)+"?"+q.Encode(), nil, "", &out)
	return out, err
}

// VisitorToken is a short-lived proof that a browser is one anonymous visitor (PRO-6).
type VisitorToken struct {
	Token     string    `json:"token"`
	Header    string    `json:"header"` // send Token in this header: X-Bivrotha-Visitor
	Subject   string    `json:"subject"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// VisitorToken mints a token for the anonymous visitor this server just served, so their browser
// can read and change only that visitor's profile, preferences, messages and features.
// ttlSeconds 0 means the default (24h); otherwise 60 to 2592000. Needs the property secret.
func (c *Client) VisitorToken(
	ctx context.Context, subject string, ttlSeconds int,
) (VisitorToken, error) {
	body := map[string]any{"subject": subject}
	if ttlSeconds > 0 {
		body["ttlSeconds"] = ttlSeconds
	}
	var out VisitorToken
	err := c.send(ctx, "POST", RouteVisitorTokens, body, "", &out)
	return out, err
}

// PreferenceHistory lists who or what set each preference value (stated, inferred or network),
// newest first, at most limit entries.
func (c *Client) PreferenceHistory(
	ctx context.Context, subject string, limit int,
) (map[string]any, error) {
	var out map[string]any
	path := strings.Replace(RoutePreferenceHistory, "{subject}", url.PathEscape(subject), 1) + "?limit=" +
		fmt.Sprint(limit)
	err := c.send(ctx, "GET", path, nil, "", &out)
	return out, err
}

// GroupMember is one member of an account or group profile.
type GroupMember struct {
	Subject string `json:"subject"`
	Role    string `json:"role,omitempty"`
}

// GroupUpdate is the body of SetGroup: traits merge, Members replaces the list,
// AddMembers / RemoveMembers change it.
type GroupUpdate struct {
	Kind          string         `json:"kind,omitempty"`
	Traits        map[string]any `json:"traits,omitempty"`
	Members       []GroupMember  `json:"members,omitempty"`
	AddMembers    []GroupMember  `json:"addMembers,omitempty"`
	RemoveMembers []GroupMember  `json:"removeMembers,omitempty"`
}

// SetGroup creates or updates an account or group profile (PRO-12).
func (c *Client) SetGroup(
	ctx context.Context, groupID string, u GroupUpdate,
) (map[string]any, error) {
	var out map[string]any
	err := c.send(ctx, "PUT", strings.Replace(RouteGroup, "{group}", url.PathEscape(groupID), 1), u, "", &out)
	return out, err
}

// GetGroup returns the group rolled up from its members' consent-gated documents.
// purpose defaults to analytics on the server; after and limit page the members.
func (c *Client) GetGroup(
	ctx context.Context, groupID, purpose, after string, limit int,
) (map[string]any, error) {
	q := url.Values{}
	if purpose != "" {
		q.Set("purpose", purpose)
	}
	if after != "" {
		q.Set("after", after)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := strings.Replace(RouteGroup, "{group}", url.PathEscape(groupID), 1)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out map[string]any
	err := c.send(ctx, "GET", path, nil, "", &out)
	return out, err
}

// StrategyVisuallySimilar ranks items whose vector is closest to the anchor's, or to Vector (RC-62).
// With it, Weights {"vectors": {"image": 0.5}} blends spaces, Rules {"vectorBlend": 0.3} blends the
// vector score into other strategies, and an anchor without a vector answers fallback "no_vector".
const StrategyVisuallySimilar = "visually_similar"

// StrategyComplements ranks the items of the categories that go with the anchor's category, the
// manual map plus what buyers purchased together (RC-63). Rules {"complements": {"weights": {"price":
// 0.2, "style": 0.2, "owner": 0.1, "coBuy": 0.15}}} sets the score weights (0 turns a term off); a
// category with no complement answers fallback "no_complements". CatalogsComplementsGet, Put and
// Delete manage the map.
const StrategyComplements = "complements"

// ItemWithVectors returns item with its vectors per declared space (client spaces; a nil slice
// removes the stored vector), for CatalogUpsert (PUT /catalogs/items, RC-62).
func ItemWithVectors(item map[string]any, vectors map[string][]float64) map[string]any {
	out := make(map[string]any, len(item)+1)
	for k, v := range item {
		out[k] = v
	}
	vs := make(map[string]any, len(vectors))
	for space, v := range vectors {
		if v == nil {
			vs[space] = nil
		} else {
			vs[space] = v
		}
	}
	out["vectors"] = vs
	return out
}

// RecommendRequest is the one recommend body (docs/recommendations.md).
type RecommendRequest struct {
	Subject      string   `json:"subject,omitempty"`
	Slot         string   `json:"slot,omitempty"`
	Catalog      string   `json:"catalog,omitempty"`
	Strategy     string   `json:"strategy,omitempty"`
	ItemID       string   `json:"itemId,omitempty"`
	SegmentID    string   `json:"segmentId,omitempty"`
	CandidateIDs []string `json:"candidateIds,omitempty"`
	// Candidates: re-rank with attributes, e.g. {"id":"x","brand":"Nike","size":"10.5","price":74}.
	Candidates []map[string]any `json:"candidates,omitempty"`
	SeenIDs    []string         `json:"seenIds,omitempty"`
	// CartItemIDs are the items in the cart (strategy bundle_with).
	CartItemIDs []string `json:"cartItemIds,omitempty"`
	// Similarity tunes strategy similar: {"weights": {...}, "mustMatch": [...], "priceScale": 3}.
	Similarity map[string]any `json:"similarity,omitempty"`
	// Since (RFC 3339) and SavedSearchIDs read the matches of saved searches (strategy saved_search_matches).
	Since          string   `json:"since,omitempty"`
	SavedSearchIDs []string `json:"savedSearchIds,omitempty"`
	// Explain true answers how each item scored; WhyNot (at most 100 item ids) names the stage that left each one out (RC-76).
	Explain bool     `json:"explain,omitempty"`
	WhyNot  []string `json:"whyNot,omitempty"`
	// Locale picks the language of the reason texts and the item fields (BCP 47, e.g. "de").
	Locale string `json:"locale,omitempty"`
	// Filters is a RecommendFilters, or a map for a filter this version does not name.
	Filters any            `json:"filters,omitempty"`
	Rules   map[string]any `json:"rules,omitempty"`
	Fields  []string       `json:"fields,omitempty"`
	Limit   int            `json:"limit,omitempty"`
	Purpose string         `json:"purpose,omitempty"`
	// PersonalWeight (0 to 1) blends the caller's candidate scores with the person's own taste.
	PersonalWeight float64 `json:"personalWeight,omitempty"`
	// Weights blends the strategies' signals, e.g. {"vector": 0.5}; {"vectors": {"image": 0.5}} weighs vector spaces.
	Weights map[string]any `json:"weights,omitempty"`
	// Vector (RC-62, strategy visually_similar) ranks against this instead of the anchor's stored vector: {"space": "image", "values": [...]} or {"text": "..."}.
	Vector map[string]any `json:"vector,omitempty"`
	// Scope narrows the answer, e.g. {"owner": "seller-A"}.
	Scope map[string]any `json:"scope,omitempty"`
	// Preferences are per-rule modes, e.g. {"price_band": {"mode": "lift", "weight": 1}}.
	Preferences map[string]any `json:"preferences,omitempty"`
	// Session is the visit's intent: brands, priceMax, currency.
	Session map[string]any `json:"session,omitempty"`
	// Context is what the page knows: device, referrer, utm, localHour.
	Context map[string]any `json:"context,omitempty"`
	// Consent names the purposes the caller holds, as the edge expects them.
	Consent map[string]any `json:"consent,omitempty"`
	// Query, SearchID and Offset page a search answer; Offset is a pointer so 0 is sent.
	Query    string `json:"query,omitempty"`
	SearchID string `json:"searchId,omitempty"`
	Offset   *int   `json:"offset,omitempty"`
	// Simulate answers as if the person had these interests, preferences and views.
	Simulate map[string]any `json:"simulate,omitempty"`
	// Wearer ranks for one of the subject's wearers (PF-20).
	Wearer string `json:"wearer,omitempty"`
	// Sponsored places paid candidates at fixed positions among the organic items (RC-69):
	// {"candidates": [{"id": "x", "bid": 0.4}], "positions": [2, 6], "minRelevance": 0.2, "max": 2}.
	// A placed item answers sponsored: true and reason sponsored; always show the Sponsored label.
	Sponsored map[string]any `json:"sponsored,omitempty"`
	// Paging true stores the whole ranked list (up to 1000 items) for 30 minutes after its last read and
	// answers nextCursor (RC-50); send it as Cursor for the next page, or use RecommendPages.
	// Not with CandidateIDs, Candidates or a Mix.
	Paging bool `json:"paging,omitempty"`
	// Cursor is the nextCursor of an earlier paged answer: the next Limit items of the same list. Only
	// Limit and Fields may accompany it; an expired list answers 410 cursor_expired (ErrCursorExpired).
	Cursor string `json:"cursor,omitempty"`
	// Mix blends 2 to 5 strategies into one list (RC-58), interleaved by Share. Not with Strategy,
	// CandidateIDs or Candidates. The answer's strategy is "mix" and its "mix" lists what each served (MixServed).
	Mix []RecommendMixEntry `json:"mix,omitempty"`
}

// RecommendMixEntry is one component of RecommendRequest.Mix: the shares are relative and normalised to sum to 1.
type RecommendMixEntry struct {
	Strategy string `json:"strategy"`
	// Share is greater than 0.
	Share float64 `json:"share"`
	// ItemID and ItemIDs (at most 50) are the anchors of this component alone; SegmentID is its segment (popular_in_segment).
	ItemID    string   `json:"itemId,omitempty"`
	ItemIDs   []string `json:"itemIds,omitempty"`
	SegmentID string   `json:"segmentId,omitempty"`
}

// RecommendMixServed is what one component of a blended answer served.
type RecommendMixServed struct {
	Strategy string  `json:"strategy"`
	Share    float64 `json:"share"`
	Served   int     `json:"served"`
	// Fallback is why it served nothing: no_subject, no_consent, cold_start, unknown_item ...
	Fallback string `json:"fallback,omitempty"`
}

// MixServed reads the "mix" list of a blended Recommend result.
func MixServed(res map[string]any) []RecommendMixServed {
	var out []RecommendMixServed
	if l, ok := res["mix"].([]any); ok {
		for _, x := range l {
			m, _ := x.(map[string]any)
			s, _ := m["strategy"].(string)
			share, _ := m["share"].(float64)
			served, _ := m["served"].(float64)
			fb, _ := m["fallback"].(string)
			out = append(out, RecommendMixServed{Strategy: s, Share: share, Served: int(served), Fallback: fb})
		}
	}
	return out
}

// RecommendRange is a number range: set the bounds you want (Gte/Gt, Lte/Lt).
type RecommendRange struct {
	Gte *float64 `json:"gte,omitempty"`
	Gt  *float64 `json:"gt,omitempty"`
	Lte *float64 `json:"lte,omitempty"`
	Lt  *float64 `json:"lt,omitempty"`
}

// RecommendFilters are the filters of a recommend request (docs/recommendations.md, "Every
// filter, and how it matches"). A value of Attributes / ExcludeAttributes is a scalar (equal), a
// list (any of, at most 100) or a RecommendRange. A category also covers the ones below it.
type RecommendFilters struct {
	// Channels keeps items with a listing (offer) on one of these channels (at most 20), and with
	// InStock (the default) an available one; each item then carries `offer`, the matching listing
	// (MK-72). An item with no offers never matches.
	Channels          []string       `json:"channels,omitempty"`
	PriceMin          *float64       `json:"priceMin,omitempty"`
	PriceMax          *float64       `json:"priceMax,omitempty"`
	Currency          string         `json:"currency,omitempty"`
	Categories        []string       `json:"categories,omitempty"`
	Brands            []string       `json:"brands,omitempty"`
	Owners            []string       `json:"owners,omitempty"`
	Locale            string         `json:"locale,omitempty"`
	Attributes        map[string]any `json:"attributes,omitempty"`
	ExcludeAttributes map[string]any `json:"excludeAttributes,omitempty"`
	ExcludeOwners     []string       `json:"excludeOwners,omitempty"`
	ExcludeBrands     []string       `json:"excludeBrands,omitempty"`
	ExcludeCategories []string       `json:"excludeCategories,omitempty"`
	// CreatedSince is RFC 3339: only items listed at or after it.
	CreatedSince string `json:"createdSince,omitempty"`
	// HasImage true: only items with an image; false: only items without.
	HasImage         *bool    `json:"hasImage,omitempty"`
	InStock          *bool    `json:"inStock,omitempty"`
	ExcludeSeen      *bool    `json:"excludeSeen,omitempty"`
	ExcludePurchased *bool    `json:"excludePurchased,omitempty"`
	ExcludeIDs       []string `json:"excludeIds,omitempty"`
	KnownOnly        *bool    `json:"knownOnly,omitempty"`
}

// RemovedItem is one candidate the edge left out of a recommendation, with why:
// seen, viewed, purchased, hidden, excluded or filtered.
type RemovedItem struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
	// By names the stated list behind the reason, such as hidden_owners; empty when there is none.
	By string `json:"by,omitempty"`
}

// Removed reads the "removed" list of a Recommend result.
func Removed(res map[string]any) []RemovedItem {
	var out []RemovedItem
	if l, ok := res["removed"].([]any); ok {
		for _, x := range l {
			m, _ := x.(map[string]any)
			id, _ := m["id"].(string)
			r, _ := m["reason"].(string)
			by, _ := m["by"].(string)
			out = append(out, RemovedItem{ID: id, Reason: r, By: by})
		}
	}
	return out
}

// Recommend POSTs /v1/recommend; the result carries items and removed (see Removed).
func (c *Client) Recommend(ctx context.Context, r RecommendRequest) (map[string]any, error) {
	var out map[string]any
	err := c.send(ctx, "POST", RouteRecommend, r, "", &out)
	return out, err
}

// RecommendPages pages through one ranked list (RC-50): it sends r with Paging, then each page's
// nextCursor (with Limit and Fields), and calls fn with every page until the last or until fn
// returns an error. Limit (1 to 100) is the page size, so a list reaches up to 1000 items.
func (c *Client) RecommendPages(ctx context.Context, r RecommendRequest, fn func(page map[string]any) error) error {
	r.Paging, r.Cursor = true, ""
	for {
		page, err := c.Recommend(ctx, r)
		if err != nil {
			return err
		}
		if err := fn(page); err != nil {
			return err
		}
		next, _ := page["nextCursor"].(string)
		if next == "" {
			return nil
		}
		r = RecommendRequest{Cursor: next, Limit: r.Limit, Fields: r.Fields}
	}
}
