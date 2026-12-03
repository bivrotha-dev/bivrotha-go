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
	"fmt"
	"io"
	"math"
	mrand "math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const DefaultPurpose = "analytics"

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
	MaxRetries   int // 0 means 3; negative disables retries
	HTTP         *http.Client
	Sleep        func(time.Duration)
}

// Error is returned for non-retryable (or exhausted) HTTP failures.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string { return fmt.Sprintf("bivrotha: http %d: %s", e.Status, e.Body) }

type Client struct {
	o       Options
	mu      sync.Mutex
	jwt     string
	jwtExp  time.Time
	consent map[string]bool // nil = unset = denied
}

func New(o Options) (*Client, error) {
	if o.APIKey == "" && (o.ClientID == "" || o.ClientSecret == "") {
		return nil, fmt.Errorf("bivrotha: APIKey or ClientID+ClientSecret required")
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

func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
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
	req, err := http.NewRequestWithContext(ctx, "POST", c.o.BaseURL+"/v1/oauth/token", strings.NewReader(form.Encode()))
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
		return "", &Error{res.StatusCode, "token request failed"}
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
		status, raw, err := c.once(ctx, method, path, payload, idem)
		if err == nil && status < 300 {
			if out != nil && len(raw) > 0 && status != 204 {
				return json.Unmarshal(raw, out)
			}
			return nil
		}
		if err == nil && (!(status == 429 || status >= 500) || last) {
			return &Error{status, string(raw)}
		}
		if err != nil && (last || ctx.Err() != nil) {
			return err
		}
		c.o.Sleep(time.Duration(mrand.Float64() * math.Min(5000, 100*math.Pow(2, float64(attempt))) * float64(time.Millisecond)))
	}
}

func (c *Client) once(ctx context.Context, method, path string, payload []byte, idem string) (int, []byte, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return 0, nil, err
	}
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.o.BaseURL+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("authorization", "Bearer "+tok)
	if payload != nil {
		req.Header.Set("content-type", "application/json")
	}
	if idem != "" {
		req.Header.Set("idempotency-key", idem)
	}
	res, err := c.o.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	return res.StatusCode, raw, err
}

func envelope(id string, e Event) map[string]any {
	if e.Purpose == "" {
		e.Purpose = DefaultPurpose
	}
	if e.Props == nil {
		e.Props = Props{}
	}
	return map[string]any{
		"event_id": id, "event": e.Name, "timestamp": time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"subject": e.Subject, "properties": e.Props, "purpose": e.Purpose,
	}
}

// Track returns sent=false (nothing on the wire) when the purpose is not consented.
// The idempotency key is generated once and reused across retries.
func (c *Client) Track(ctx context.Context, e Event) (sent bool, err error) {
	if !c.allowed(e.Purpose) {
		return false, nil
	}
	id := uuid()
	return true, c.send(ctx, "POST", "/v1/events", envelope(id, e), id, nil)
}

// Batch sends only consented events and returns how many.
func (c *Client) Batch(ctx context.Context, events []Event) (int, error) {
	items := []map[string]any{}
	for _, e := range events {
		if c.allowed(e.Purpose) {
			items = append(items, envelope(uuid(), e))
		}
	}
	if len(items) == 0 {
		return 0, nil
	}
	return len(items), c.send(ctx, "POST", "/v1/batch", map[string]any{"events": items}, uuid(), nil)
}

// Identify sends the normalised raw contact over TLS; the edge tokenises it.
func (c *Client) Identify(ctx context.Context, who Subject, contact *Contact, traits Props, purpose string) (bool, error) {
	if !c.allowed(purpose) {
		return false, nil
	}
	body := map[string]any{"subject": who}
	if contact != nil {
		body["contact"] = NormalizeContact(*contact)
	}
	if traits != nil {
		body["traits"] = traits
	}
	return true, c.send(ctx, "POST", "/v1/identify", body, uuid(), nil)
}

func (c *Client) Features(ctx context.Context, subject string, patterns []string, purpose string) (map[string]any, error) {
	q := url.Values{"names": {strings.Join(patterns, ",")}, "purpose": {purpose}}
	var out map[string]any
	err := c.send(ctx, "GET", "/v1/profiles/"+url.PathEscape(subject)+"/features?"+q.Encode(), nil, "", &out)
	return out, err
}

type RecommendRequest struct {
	Subject string `json:"subject,omitempty"`
	Slot    string `json:"slot"`
	Catalog string `json:"catalog"`
	Limit   int    `json:"limit,omitempty"`
	Purpose string `json:"purpose,omitempty"`
}

func (c *Client) Recommend(ctx context.Context, r RecommendRequest) (map[string]any, error) {
	var out map[string]any
	err := c.send(ctx, "POST", "/v1/recommend", r, "", &out)
	return out, err
}
