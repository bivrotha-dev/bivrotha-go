package bivrotha

// Flags ruleset v2 (FLG-1..6): local evaluation mirroring engine/crates/experiment and sdk/node.
// The shared vectors in sdk/flags-v2-vectors.json pin all of them to the same answers.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
)

type FlagVariant struct {
	Key    string `json:"key"`
	Weight uint32 `json:"weight"`
	// Typed payload; nil = the variant key.
	Value any `json:"value,omitempty"`
}

type FlagCondition struct {
	Attr  string `json:"attr"` // audience, environment, subject or trait.<name>
	Op    string `json:"op"`   // in, not_in, eq, neq, gt, gte, lt, lte, contains, exists, not_exists, known, unknown
	Value any    `json:"value,omitempty"`
}

type FlagRule struct {
	ID         string          `json:"id,omitempty"`
	Conditions []FlagCondition `json:"conditions,omitempty"`
	Variant    *string         `json:"variant,omitempty"`
	RolloutPct *float64        `json:"rollout_pct,omitempty"`
}

// Flag is one entry of the /v1/flags document (docs/flags.md).
type Flag struct {
	Key            string        `json:"key"`
	Enabled        bool          `json:"enabled"`
	DefaultVariant string        `json:"default_variant"`
	Variants       []FlagVariant `json:"variants"`
	Audience       string        `json:"audience,omitempty"`
	RolloutPct     *float64      `json:"rollout_pct,omitempty"`
	Type           string        `json:"type,omitempty"`
	Rules          []FlagRule    `json:"rules,omitempty"`
	Environments   []string      `json:"environments,omitempty"`
	StartAt        string        `json:"start_at,omitempty"`
	EndAt          string        `json:"end_at,omitempty"`
	// Epoch (AJ-83) is raised each time an experiment on the flag starts or resumes. It is part of
	// the exposure memory's key, so a new epoch sends each exposure again. Absent: 0.
	Epoch int `json:"epoch,omitempty"`
}

// FlagContext is everything an evaluation may look at. Subject should be the account id once
// known (sticky across devices), else the anonymous id. NowMs 0 skips the schedule check.
type FlagContext struct {
	Subject         string
	Personalization bool
	Segments        []string
	Traits          map[string]any
	Environment     string
	NowMs           int64
}

// FlagDecision: Exposure is true only for a random assignment (one $exposure event is due).
type FlagDecision struct {
	Variant  string `json:"variant"`
	Value    any    `json:"value"`
	Exposure bool   `json:"exposure"`
	Reason   string `json:"reason,omitempty"`
}

// Bucket is FNV-1a 64 over salt, flag and subject (each followed by 0xff), top 53 bits as [0, 1).
func Bucket(salt, flag, subject string) float64 {
	h := uint64(0xcbf29ce484222325)
	for _, p := range []string{salt, flag, subject} {
		for _, b := range append([]byte(p), 0xff) {
			h = (h ^ uint64(b)) * 0x100000001b3
		}
	}
	return float64(h>>11) / float64(uint64(1)<<53)
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func same(a, b any) bool {
	x, aok := num(a)
	y, bok := num(b)
	if aok || bok {
		return aok && bok && x == y
	}
	return reflect.DeepEqual(a, b)
}

func list(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out, true
	}
	return nil, false
}

// MatchFlagCondition: a missing attribute only satisfies the negative operators.
func MatchFlagCondition(c FlagCondition, ctx FlagContext) bool {
	var actual any
	switch {
	case c.Attr == "audience":
		segs := make([]any, len(ctx.Segments))
		for i, s := range ctx.Segments {
			segs[i] = s
		}
		actual = segs
	case c.Attr == "environment":
		if ctx.Environment != "" {
			actual = ctx.Environment
		}
	case c.Attr == "subject":
		actual = ctx.Subject
	case strings.HasPrefix(c.Attr, "trait."):
		actual = ctx.Traits[c.Attr[6:]]
	}
	missing := actual == nil
	wants, ok := list(c.Value)
	if !ok {
		wants = []any{c.Value}
	}
	anyIn := func(a any) bool {
		xs, ok := list(a)
		if !ok {
			xs = []any{a}
		}
		for _, x := range xs {
			for _, w := range wants {
				if same(x, w) {
					return true
				}
			}
		}
		return false
	}
	cmp := func() (int, bool) {
		if x, ok := num(actual); ok {
			if y, ok := num(c.Value); ok {
				switch {
				case x < y:
					return -1, true
				case x > y:
					return 1, true
				}
				return 0, true
			}
			return 0, false
		}
		if x, ok := actual.(string); ok {
			if y, ok := c.Value.(string); ok {
				return strings.Compare(x, y), true
			}
		}
		return 0, false
	}
	switch c.Op {
	case "exists", "known":
		return !missing
	case "not_exists", "unknown":
		return missing
	case "not_in", "neq":
		return missing || !anyIn(actual)
	}
	if missing {
		return false
	}
	switch c.Op {
	case "in", "eq":
		return anyIn(actual)
	case "gt", "gte", "lt", "lte":
		o, ok := cmp()
		if !ok {
			return false
		}
		return map[string]bool{"gt": o > 0, "gte": o >= 0, "lt": o < 0, "lte": o <= 0}[c.Op]
	case "contains":
		if s, ok := actual.(string); ok {
			n, ok := c.Value.(string)
			return ok && strings.Contains(s, n)
		}
		if xs, ok := list(actual); ok {
			for _, x := range xs {
				if same(x, c.Value) {
					return true
				}
			}
		}
	}
	return false
}

// EvaluateFlag evaluates ruleset v2. Without the personalization purpose the default is returned
// and no exposure is due.
func EvaluateFlag(f Flag, ctx FlagContext) FlagDecision {
	decide := func(key string, exposure bool) FlagDecision {
		var v any = key
		for _, x := range f.Variants {
			if x.Key == key && x.Value != nil {
				v = x.Value
			}
		}
		return FlagDecision{Variant: key, Value: v, Exposure: exposure}
	}
	def := decide(f.DefaultVariant, false)
	var total uint64
	for _, v := range f.Variants {
		total += uint64(v.Weight)
	}
	if !ctx.Personalization || !f.Enabled || total == 0 || ctx.Subject == "" {
		return def
	}
	if len(f.Environments) > 0 {
		in := false
		for _, e := range f.Environments {
			in = in || (ctx.Environment != "" && e == ctx.Environment)
		}
		if !in {
			return def
		}
	}
	if ctx.NowMs != 0 {
		// A malformed bound is ignored, like the engine.
		if t, err := time.Parse(time.RFC3339Nano, f.StartAt); err == nil && ctx.NowMs < t.UnixMilli() {
			return def
		}
		if t, err := time.Parse(time.RFC3339Nano, f.EndAt); err == nil && ctx.NowMs >= t.UnixMilli() {
			return def
		}
	}
	split := func(pct float64) FlagDecision {
		if Bucket("rollout", f.Key, ctx.Subject)*100 >= min(100, max(0, pct)) {
			return def
		}
		at := Bucket("variant", f.Key, ctx.Subject) * float64(total)
		for _, v := range f.Variants {
			if at < float64(v.Weight) {
				return decide(v.Key, true)
			}
			at -= float64(v.Weight)
		}
		return def
	}
	for _, r := range f.Rules {
		all := true
		for _, c := range r.Conditions {
			all = all && MatchFlagCondition(c, ctx)
		}
		if !all {
			continue
		}
		if r.Variant != nil {
			return decide(*r.Variant, false)
		}
		if r.RolloutPct != nil {
			return split(*r.RolloutPct)
		}
		return split(100)
	}
	if f.Audience != "" {
		in := false
		for _, s := range ctx.Segments {
			in = in || s == f.Audience
		}
		if !in {
			return def
		}
	}
	if f.RolloutPct != nil {
		return split(*f.RolloutPct)
	}
	return split(100)
}

// FlagOptions are per-call inputs for Flag, FlagValue and FlagDecision.
type FlagOptions struct {
	Segments []string
	Traits   map[string]any
	Fallback string // default "control"
}

type flagCache struct {
	flags map[string]Flag
	env   string
	etag  string
	at    time.Time
}

// RefreshFlags fetches the property's flag document now, conditional on the last ETag
// (a 304 keeps the cached ruleset).
func (c *Client) RefreshFlags(ctx context.Context) error {
	c.mu.Lock()
	prev := c.flags
	c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, "GET", c.o.BaseURL+RouteFlags, nil)
	if err != nil {
		return err
	}
	if err := c.authorize(ctx, req); err != nil {
		return err
	}
	if prev != nil && prev.etag != "" {
		req.Header.Set("if-none-match", prev.etag)
	}
	res, err := c.o.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusNotModified && prev != nil {
		cp := *prev
		cp.at = time.Now()
		c.mu.Lock()
		c.flags = &cp
		c.mu.Unlock()
		return nil
	}
	if res.StatusCode >= 300 {
		return newError(res.StatusCode, string(raw))
	}
	return c.applyFlags(raw, res.Header.Get("etag"))
}

// applyFlags replaces the cached ruleset with a flag document (from GET or the stream).
func (c *Client) applyFlags(raw []byte, etag string) error {
	var doc struct {
		Environment string `json:"environment"`
		Flags       []Flag `json:"flags"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	m := make(map[string]Flag, len(doc.Flags))
	for _, f := range doc.Flags {
		m[f.Key] = f
	}
	c.mu.Lock()
	c.flags = &flagCache{flags: m, env: doc.Environment, etag: etag, at: time.Now()}
	c.mu.Unlock()
	return nil
}

func (c *Client) ruleset(ctx context.Context) (*flagCache, error) {
	ttl := c.o.FlagsTTL
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	if c.o.FlagsMode != "poll" {
		c.startFlagStream()
	}
	c.mu.Lock()
	fc := c.flags
	c.mu.Unlock()
	// While the stream is connected it pushes every change; the TTL re-read is the fallback.
	if fc == nil || (!c.stream.live.Load() && time.Since(fc.at) >= ttl) {
		if err := c.RefreshFlags(ctx); err != nil && fc == nil {
			return nil, err
		}
		c.mu.Lock()
		fc = c.flags
		c.mu.Unlock()
	}
	return fc, nil
}

// FlagDecision evaluates key locally for subject (the account id once known, so the variant is the
// same on every device). Without the personalization purpose or for an unknown flag: the fallback.
// One $exposure event is tracked per subject, flag and variant.
func (c *Client) FlagDecision(ctx context.Context, key, subject string, o FlagOptions) FlagDecision {
	fb := o.Fallback
	if fb == "" {
		fb = "control"
	}
	miss := func(r string) FlagDecision { return FlagDecision{Variant: fb, Value: fb, Reason: r} }
	if !c.allowed("personalization") {
		return miss("no_consent")
	}
	fc, err := c.ruleset(ctx)
	if err != nil {
		return miss("unknown_flag")
	}
	f, ok := fc.flags[key]
	if !ok {
		return miss("unknown_flag")
	}
	env := c.o.Environment
	if env == "" {
		env = fc.env
	}
	d := EvaluateFlag(f, FlagContext{
		Subject: subject, Personalization: true, Segments: o.Segments, Traits: o.Traits,
		Environment: env, NowMs: time.Now().UnixMilli(),
	})
	d.Reason = "default"
	if d.Exposure {
		d.Reason = "evaluated"
		c.expose(ctx, key, d.Variant, subject, f.Epoch)
	}
	return d
}

func (c *Client) expose(ctx context.Context, key, variant, subject string, epoch int) {
	k := key + "\x00" + variant + "\x00" + subject + "\x00" + strconv.Itoa(epoch)
	c.mu.Lock()
	if c.exposed == nil || len(c.exposed) >= 50_000 { // bounded; readouts dedupe repeats
		c.exposed = map[string]bool{}
	}
	seen := c.exposed[k]
	c.exposed[k] = true
	c.mu.Unlock()
	if !seen {
		// An exposure failure must never break the caller's request.
		_, _ = c.Track(ctx, Event{Name: "$exposure", Props: Props{"flag": key, "variant": variant},
			Subject: Subject{AnonymousID: subject}})
	}
}

// Flag returns the variant key.
func (c *Client) Flag(ctx context.Context, key, subject string, o FlagOptions) string {
	return c.FlagDecision(ctx, key, subject, o).Variant
}

// FlagValue returns the typed value (FLG-5), or fallback without consent, for an unknown flag or
// when the value is of another type. JSON numbers decode as float64.
func FlagValue[T any](ctx context.Context, c *Client, key, subject string, fallback T, o FlagOptions) T {
	d := c.FlagDecision(ctx, key, subject, o)
	if d.Reason != "evaluated" && d.Reason != "default" {
		return fallback
	}
	if v, ok := d.Value.(T); ok {
		return v
	}
	return fallback
}
