package bivrotha

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// Identifier helpers (shared vectors: sdk/conformance.d/dx-sdk-helpers.json, run by every SDK).

var (
	emailInText  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	phoneChars   = regexp.MustCompile(`^\+?[\d\s().-]*$`)
	e164Digits   = regexp.MustCompile(`^[1-9]\d{7,14}$`)
	callingCode  = regexp.MustCompile(`^\d{1,3}$`)
	camelBreak   = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	nonAlnum     = regexp.MustCompile(`[^A-Za-z0-9]+`)
	secretWords  = map[string]bool{"password": true, "passwd": true, "pwd": true, "passphrase": true, "secret": true, "ssn": true, "cvv": true, "cvc": true, "authorization": true}
	secretJoined = map[string]bool{"apikey": true, "accesskey": true, "privatekey": true, "secretkey": true, "cardnumber": true, "cardnum": true, "accesstoken": true,
		"refreshtoken": true, "idtoken": true, "authtoken": true, "apitoken": true, "bearertoken": true, "sessiontoken": true, "csrftoken": true}
)

// NormalizeEmail returns the trimmed, lower-cased address; for gmail.com and googlemail.com also
// without dots and a +tag. ok is false when raw is not an address.
func NormalizeEmail(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	at := strings.Index(s, "@")
	if at < 1 || at != strings.LastIndex(s, "@") || strings.ContainsAny(s, " \t\r\n\f\v") {
		return "", false
	}
	local, domain := s[:at], s[at+1:]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", false
	}
	if domain == "gmail.com" || domain == "googlemail.com" {
		local, _, _ = strings.Cut(local, "+")
		local = strings.ReplaceAll(local, ".", "")
		domain = "gmail.com"
		if local == "" {
			return "", false
		}
	}
	return local + "@" + domain, true
}

// NormalizePhone returns raw as E.164 (+14155552671). A number without + or 00 needs
// defaultCallingCode (digits, e.g. "44"); its one leading 0 is dropped, except for code 1.
func NormalizePhone(raw, defaultCallingCode string) (string, bool) {
	s := strings.TrimSpace(raw)
	if !phoneChars.MatchString(s) {
		return "", false
	}
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	switch {
	case strings.HasPrefix(s, "+"):
	case strings.HasPrefix(digits, "00"):
		digits = digits[2:]
	case callingCode.MatchString(defaultCallingCode):
		if defaultCallingCode != "1" {
			digits = strings.TrimPrefix(digits, "0")
		}
		digits = defaultCallingCode + digits
	default:
		return "", false
	}
	if !e164Digits.MatchString(digits) {
		return "", false
	}
	return "+" + digits, true
}

// HashIdentifier is the SHA-256 (lower-case hex) of the normalized email or phone, the form ad
// platforms match on. kind is "email" or "phone"; ok is false when raw does not normalize.
func HashIdentifier(kind, raw, defaultCallingCode string) (string, bool) {
	var v string
	var ok bool
	if kind == "email" {
		v, ok = NormalizeEmail(raw)
	} else if kind == "phone" {
		v, ok = NormalizePhone(raw, defaultCallingCode)
	}
	if !ok {
		return "", false
	}
	h := sha256.Sum256([]byte(v))
	return hex.EncodeToString(h[:]), true
}

// secretKey reports whether a key is secret by its whole segments (camelCase, _, -, .), never by a
// substring: max_tokens, token_count, tokenizer and passwordless_enabled are not.
func secretKey(key string) bool {
	var seg []string
	for _, p := range nonAlnum.Split(camelBreak.ReplaceAllString(key, "$1 $2"), -1) {
		if p != "" {
			seg = append(seg, strings.ToLower(p))
		}
	}
	if len(seg) == 1 && seg[0] == "token" {
		return true
	}
	for i, w := range seg {
		if secretWords[w] || secretJoined[w] || (i > 0 && secretJoined[seg[i-1]+w]) {
			return true
		}
	}
	return false
}

// ScrubOptions: keys (any case, exact) that are never (Allow) or always (Deny) redacted; Deny wins.
type ScrubOptions struct{ Allow, Deny []string }

func keySet(l []string) map[string]bool {
	m := map[string]bool{}
	for _, k := range l {
		m[strings.ToLower(k)] = true
	}
	return m
}

// ScrubPII returns a copy of v (maps, slices and strings as encoding/json decodes them) with the value
// of a secret key set to "[redacted]" and email addresses in text set to "[email]". At most one
// ScrubOptions is used.
func ScrubPII(v any, opts ...ScrubOptions) any {
	var o ScrubOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	allow, deny := keySet(o.Allow), keySet(o.Deny)
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return emailInText.ReplaceAllString(x, "[email]")
		case []any:
			out := make([]any, len(x))
			for i, e := range x {
				out[i] = walk(e)
			}
			return out
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, e := range x {
				l := strings.ToLower(k)
				if deny[l] || (!allow[l] && secretKey(k)) {
					out[k] = "[redacted]"
				} else {
					out[k] = walk(e)
				}
			}
			return out
		}
		return v
	}
	return walk(v)
}
