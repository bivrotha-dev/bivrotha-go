# Bivrotha Go SDK

Server-side Go client for Bivrotha: consent-gated events, identify with contact tokenisation, and profile reads. Standard library only; Go 1.22+.

## Install

```
go get github.com/bivrotha-dev/bivrotha-go
```

## Usage

```go
import bivrotha "github.com/bivrotha-dev/bivrotha-go"

c, err := bivrotha.New(bivrotha.Options{
    BaseURL:    "https://edge.bivrotha.com",
    APIKey:     os.Getenv("BV_SECRET"),   // bvk_...
    PropertyID: os.Getenv("BV_PROPERTY"),
})
if err != nil { log.Fatal(err) }

c.SetConsent("analytics") // per visitor: create one client per request or reset consent before use
sent, err := c.Track(ctx, bivrotha.Event{Name: "signup", Props: bivrotha.Props{"plan": "pro"}, Subject: bivrotha.Subject{AccountID: "u_123"}})
n, err := c.Batch(ctx, []bivrotha.Event{{Name: "page_view"}, {Name: "ad_click", Purpose: "advertising"}}) // n == 1
ok, err := c.Identify(ctx, bivrotha.Subject{AccountID: "u_123"}, &bivrotha.Contact{Email: "ada@example.com"}, bivrotha.Props{"plan": "pro"}, "")
f, err := c.Features(ctx, "u_123", nil, "personalization")
```

Errors from the server are `*bivrotha.Error` with `Status` and `Body`.

## API

| Method | Does |
|---|---|
| `New(Options)` | `BaseURL`, `APIKey`, `PropertyID`, `ClientID`/`ClientSecret`, `MaxRetries` (0 = 3, negative disables), `HTTP`, `Sleep` |
| `SetConsent(purposes...)` | Sets the granted purposes; nothing is sent before this |
| `Track(ctx, Event)` | One event; `(sent bool, err)` |
| `Batch(ctx, []Event)` | Up to 100 consented events in one request; returns how many were sent |
| `Identify(ctx, Subject, *Contact, Props, purpose)` | Links ids and tokenises contacts |
| `Features(ctx, subject, patterns, purpose)` | Profile features (`map[string]any`) |
| `Recommend(ctx, RecommendRequest)` | See known issues |
| `NormalizeContact(Contact)` | Email lowercased and trimmed; phone as `+` and digits |

## Rules that apply to every call

- **Authenticate with the property id plus the `bvk_` secret.** They are sent as `X-Bivrotha-Property` and `X-Bivrotha-Secret`. An API key without a property id goes out as a bearer token, which the edge refuses for `bvk_` keys. The client-credentials (OAuth) option posts to the edge in 0.1.x, which does not serve the token endpoint; mint tokens at `https://app.bivrotha.com/api/oauth/token` yourself if you need them.
- **Set the base URL** to `https://edge.bivrotha.com`. There is no default.
- **Consent fails closed.** Nothing is sent until you set the purposes the person granted. A call for a purpose not granted returns false (or 0) and sends nothing. The default purpose is `analytics`; short (`advertising`) and long (`PURPOSE_ADVERTISING`) forms both work.
- **The server must also see consent.** The engine processes an event only when the person has a stored consent receipt and your organization's member policy permits the purpose ([purposes](https://bivrotha.com/docs/concepts/purposes)).
- **Retries**: 429 and 5xx are retried with jittered exponential backoff and the same `Idempotency-Key`. Other failures raise an error carrying the HTTP status and body.
- **Event ids** are generated as UUIDv7.
- **Contacts** (email, phone) are normalised and sent raw over TLS from your server; the engine tokenises them. Never hash them yourself.

## Known issues in 0.1.x

- `recommend` sends `{subject, slot, catalog}`; the edge wants `{subjectId, purpose, candidateIds, seenIds, limit}` and returns `400 bad_request`. Call `POST /v1/recommend` directly ([body](https://bivrotha.com/docs/reference/edge)).
- `features` sends `names=` (the edge reads `keys=`, so you get every feature; filter yourself) and passes the purpose through unchanged. Pass the **short** purpose, for example `personalization`; the long form returns `502`.

See [known issue K4](https://bivrotha.com/docs/known-issues#k4).

## Documentation

- [Quickstart](https://bivrotha.com/docs/quickstart)
- [Purposes and consent](https://bivrotha.com/docs/concepts/purposes)
- [Edge API reference](https://bivrotha.com/docs/reference/edge)
- [SDK matrix](https://bivrotha.com/docs/sdks)
- [Known issues](https://bivrotha.com/docs/known-issues)
- Changelog: https://bivrotha.com/docs/changelog

## License

Apache-2.0.

This repository is a read-only mirror of the package in the Bivrotha monorepo. Open issues here; changes land upstream and sync automatically.
