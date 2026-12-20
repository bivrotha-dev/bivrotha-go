# Bivrotha Go SDK

Server-side Go client for sending consent-gated events to Bivrotha. Standard library only.

## Install

```sh
go get github.com/bivrotha-dev/bivrotha-go@latest
```

## Usage

```go
import bivrotha "github.com/bivrotha-dev/bivrotha-go"

c, err := bivrotha.New(bivrotha.Options{
	BaseURL:    "https://edge.bivrotha.com",
	APIKey:     os.Getenv("BIVROTHA_PROPERTY_SECRET"),
	PropertyID: os.Getenv("BIVROTHA_PROPERTY_ID"), // or ClientID + ClientSecret for OAuth
})
if err != nil { return err }

c.SetConsent("analytics") // fail-closed: nothing is sent before this
sent, err := c.Track(ctx, bivrotha.Event{Name: "purchase", Props: bivrotha.Props{"total": 42},
	Subject: bivrotha.Subject{AccountID: "u_1"}})
n, err := c.Batch(ctx, []bivrotha.Event{{Name: "view"}, {Name: "ad_click", Purpose: "advertising"}}) // n == 1
_, err = c.Identify(ctx, bivrotha.Subject{AccountID: "u_1"}, &bivrotha.Contact{Email: "a@b.com"}, nil, "")
```

| Method                                                           | Route                                 |
| ---------------------------------------------------------------- | ------------------------------------- |
| `SetConsent(purposes...)`                                        | – (unset = everything dropped)        |
| `Track(ctx, Event, ...SendOption) (sent bool, err error)`        | `POST /v1/events`                     |
| `TrackWait(ctx, Event, ...SendOption) (*WaitedWrite, error)`     | `POST /v1/events?wait=processed`      |
| `Batch(ctx, []Event, ...SendOption) (int, error)`                | `POST /v1/batch`                      |
| `BatchReceipts(ctx, []Event, ...SendOption) (*Receipts, error)`  | `POST /v1/batch`                      |
| `AliasBatch(ctx, []AliasPair, AliasBatchOptions)`                | `POST /v1/alias/batch`                |
| `Identify(ctx, Subject, *Contact, Props, purpose) (bool, error)` | `POST /v1/identify`                   |
| `Features(ctx, subject, patterns, purpose)`                      | `GET /v1/profiles/{subject}/features` |
| `Recommend(ctx, RecommendRequest)`                               | `POST /v1/recommend` (`StrategyVisuallySimilar`, `Vector`; `ItemWithVectors` for item vectors) |
| `Revoke(ctx, subject, RevokeOptions)`                            | `POST /v1/consent/revoke`             |
| `Consent(ctx, subject)`                                          | `GET /v1/consent/{subject}`           |
| `FlushOffline(ctx)` (with `OfflineDir`)                          | replays the outbox                    |

Send options: `WaitProcessed(timeout)` (the call waits until the engine has processed the event;
`TrackWait` returns its `Fate`, `Reached` and `WaitedMs`; `Reached` is false and the fate `queued` when the
time ran out; sent now, never queued offline), `WithTraceparent(tp)` (W3C trace context, attached as the
event's top-level `traceparent`; an invalid value is not sent; `ContextWithTraceparent(ctx, header)` carries
the incoming request's header to every event tracked with that context) and `WithDefaults(BatchDefaults{...})`
(fields the events of a batch share, sent once in `defaults`, EV-20).

```go
w, err := c.TrackWait(ctx, bivrotha.Event{Name: "order_completed", Subject: s}, bivrotha.WaitProcessed(3*time.Second))
r, err := c.BatchReceipts(ctx, events, bivrotha.WithDefaults(bivrotha.BatchDefaults{ConsentRef: "c1"}))
// r.Replayed, r.PayloadMismatches; r.Events[i].PayloadMatches, .DuplicateOf, .FirstReceivedAt
id, err := bivrotha.EventIDFrom("orders", "shop-1", "o-1") // deterministic UUIDv5 (EV-18): a re-run is a duplicate
res, err := c.AliasBatch(ctx, []bivrotha.AliasPair{{AnonymousID: "s-1", AccountID: "u-1"}}, bivrotha.AliasBatchOptions{DryRun: true})
```

`AliasBatch` needs `personalization` consent like `Alias` (nil and nothing sent without it), sends 1000 pairs per
request and numbers the rows over the whole list.

429 and 5xx are retried (`MaxRetries`, default 3) with the same idempotency key (a 429 `erase_rate_limited`
on `Revoke` with `Erase` is returned at once, with `RetryAfter` in seconds); other failures
return `*bivrotha.Error` with `Status`, `Code`, `Message`, `Fields`, `RequestID`, `Docs` and
`Retryable()` (the API error shape). Releases are git tags (`vX.Y.Z`); the Go module proxy and
pkg.go.dev pick them up.

### Management API

Calls go to `/api/v1` on the host `TokenURL` points at (OAuth client credentials).

```go
page, err := c.Aspects(ctx, bivrotha.AspectsQuery{Domain: "demographics", Limit: 50})
p := c.AspectsAll(bivrotha.AspectsQuery{Search: "age"}) // or c.Paginate("/audiences", url.Values{"sort": {"-createdAt"}})
for p.Next(ctx) {
	fmt.Println(p.Item()["key"])
}
if errors.Is(p.Err(), bivrotha.ErrInvalidCursor) { /* restart without a cursor */ }
_, err = c.SetAspectOverride(ctx, "demographics.age_band", map[string]any{"label": "Age group"})
if errors.Is(err, bivrotha.ErrQuotaExceeded) { /* never retried; err.(*bivrotha.Error).Meter, .ResetsAt, .UpgradeURL */ }
if errors.Is(err, bivrotha.ErrPlanUpgradeRequired) { /* err.(*bivrotha.Error).RequiredPlan */ }
```

Jobs of long operations: `c.Jobs().List(ctx, JobsQuery{Status: "running"})`, `Get`, `Cancel`, and
`Wait(ctx, id, timeout, interval)`, which returns the ended job or a `*Error` with code `job_wait_timeout`.

Also `Aspect(ctx, key, depth)`, `AspectDomains`, `ClearAspectOverride`, `Billing` (with `devLookups`),
`InstallVocabulary(ctx, "v1", merge)`, `DeleteEvents`, `Refund`, `Refunds`, `CatalogUpsert`.

Every other management operation (data-subject requests, rights policy, limits, log drains, properties and
their moves, operator access, connectors, interest aliases, recommend bulk runs, profile export, ...) is a method
named for the Node call: `c.DsrExportLink(ctx, id, params)`, `c.LogDrainsCreate(ctx, params)`,
`c.OperatorAccessApprove(ctx, id, nil)`. Path ids are arguments; `params` carries the query fields or JSON body
(a list is comma-joined in a query), and the result is the decoded JSON. Walks (`AspectsAllChanges`,
`ProfilesExport`) return a `*Pager`; `RecommendBulkDownload` returns the run's rows. The methods are generated
(`go run`-free: `node gen/gen_mgmt.mjs`) from `gen/mgmt_ops.json`; do not edit `admin_gen.go`.

Tests: `go test ./...` (includes the shared `conformance.json` cases).

## Flags

Flags are evaluated in-process from the cached ruleset (`GET /v1/flags`, re-read every
`Options.FlagsTTL`, default 30s), with the same hash and rules as the engine and every other SDK
(pinned by `sdk/flags-v2-vectors.json`). Pass the account id once known as the subject, so a person
sees one variant on every device. A random assignment tracks one `$exposure` per subject.

```go
c.SetConsent("analytics", "personalization")
v := c.Flag(ctx, "checkout", "acct_1", bivrotha.FlagOptions{Traits: map[string]any{"plan": "pro"}})
limit := bivrotha.FlagValue(ctx, c, "limit", "acct_1", 10.0, bivrotha.FlagOptions{}) // JSON numbers are float64
d := c.FlagDecision(ctx, "checkout", "acct_1", bivrotha.FlagOptions{}) // Variant, Value, Exposure, Reason
```

## Compatibility and support

- Feature support across every SDK: [SDK support matrix](SUPPORT-MATRIX.md). Every SDK runs the one shared conformance file (`sdk/conformance.json`, `testdata/conformance.json` in this repo): consent gating, batching, retries, UUIDv7 ids, purposes.
- Versioning: semver. Before 1.0 a minor release may change the API and says so in `CHANGELOG.md`; see the [stability promise](STABILITY.md).
- Flags stay current through `GET /v1/flags/stream` (server-sent events) started on the first flag call; `FlagsMode: "poll"` uses ETag re-reads every `FlagsTTL` instead. `Close()` stops the stream.
- This repository is a read-only mirror of the SDK in the Bivrotha monorepo. Open issues [here](https://github.com/bivrotha-dev/bivrotha-go/issues/new?template=sdk.yml); changes land upstream and sync automatically.
