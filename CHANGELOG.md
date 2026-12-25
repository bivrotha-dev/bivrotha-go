# Changelog

All notable changes to this SDK. Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [semver](https://semver.org/) (see STABILITY.md).

## [Unreleased]

### Removed

- **Breaking:** flags and experiments: `Client.Flag`, `FlagValue`, `FlagDecision`, `RefreshFlags`, `Close`, `EvaluateFlag`, `MatchFlagCondition`, `Bucket`, the `Flag*` types and `Options.FlagsTTL` and `Options.FlagsMode`.

### Migration

- Feature flags and experiments are no longer part of Bivrotha; use a flag service such as Lucida or any OpenFeature provider. Customers keep sending `$exposure` through `Track` if they want it in Bivrotha.

## [0.5.0] - 2026-12-22

The deprecation-notice period and the release-candidate week were waived for this pre-1.0 release; see Migration.

### Added

- `NormalizeEmail`, `NormalizePhone`, `HashIdentifier`, `ScrubPII`; `WithSubject(ctx, subject)`, `FromContext(ctx)`, `Client.TrackCtx` and `SubjectMiddleware` for `net/http`.
- Management methods for the rest of the ops the shared conformance file names: region moves (`RegionMovesPlan`, `RegionMovesCancel`), sandbox seed and clear, network agreement and reports, market licenses, ledger and statements, billing profile, portal, plan change, estimate and usage export, org get and update, `PropertiesPromote`, interest settings and aspect coverage. `Options.Environment` (`dev` or `staging`) now also picks the data space of management calls, sent as `?environment=` (OP-12).
- `RecommendRequest` carries `CartItemIDs`, `Similarity`, `Since`, `SavedSearchIDs`, `Explain`, `WhyNot` and `Locale`, so the strategies that take them (bundle_with, similar, saved_search_matches, explain, whyNot, locale) can be asked for through the typed request.
- `SendEnvelopes(ctx, client, ingestURL, secret, envelopes, now)` with `SignedEnvelope` and `EnvelopeResult` (IN-41, IN-P22): sends 1 to `MaxEnvelopeBatch` (100) signed envelopes to a connector source, signed like a webhook, and returns one result per envelope in order; a single envelope the consent lane did not keep has `Lane` `anonymous`.
- `NewUnits(amount, unit)` and `MustUnits` (EV-54, F-P21): the `{amount, unit}` value of a schema field of type units (points, credits, tokens), beside `NewMoney`; the unit is upper-cased and the amount is a decimal string the edge rounds to the unit's registered decimals.
- Flag rules: the `known` and `unknown` condition operators (MK-20) match like `exists` and `not_exists`; the shared vectors pin them.
- Exposure epoch (AJ-83): `Flag.Epoch` (raised each time an experiment on the flag starts or resumes) is part of the exposure memory's key, so a new epoch sends each `$exposure` again.
- `StrategyVisuallySimilar` and `ItemWithVectors(item, vectors)` (RC-62, RC-P28): the visually_similar strategy with `Vector`, `Weights["vectors"]`, `Rules["vectorBlend"]` and the `no_vector` fallback, and item vectors per declared space for `CatalogUpsert`.
- `SizeEntry` and `SetSizes(ctx, subject, sizes)` write the `sizes` preference (PF-72, PF-P40): an entry per garment domain and sizing system; empty `System`, `Scale`, `Width` and `Length` are left out.
- `CatalogChanges` (`GET /catalogs/changes`), `CatalogImport`, `CatalogDelete(reason)` and `CatalogUpsertEffects` (`profile_only` or `none` for a history load; `all` sends nothing); `reason "sold"` logs a delete as a sale (MK-44).
- Every management operation of the shared conformance file as a client method (about 100: `Dsr*`, `Rights*`, `Limits*`, `LogDrains*`, `Properties*`, `PropertyGroups*`, `OperatorAccess*`, `Connectors*`, `Interests*`, `Requests*`, `Members*`, `RecommendBulk*`, `ProfilesExport`, `ProfilesAt`, ...), generated from `gen/mgmt_ops.json`; `RecommendBulkDownload`, `InstallVocabularyPack`; `LookalikeScoreOptions.Explain`.
- `RecommendRequest` sends `Weights`, `Scope`, `Preferences`, `Session`, `Context`, `Consent`, `Query`, `SearchID`, `Offset` and `Simulate`; `AspectsQuery` has `Type` and `Origin`; `AspectWith(ctx, key, AspectOptions{Depth, Types, MinWeight})` reads the relation graph.
- A 429 `quota_exceeded` is never retried (even from an older server) and its `*Error` carries `Meter`, `Scope`, `Limit`, `Used`, `ResetsAt` and `UpgradeURL`; `errors.Is(err, ErrQuotaExceeded)` matches it (OP-45).
- `RecommendFilters` and `RecommendRange` (the typed `RecommendRequest.Filters`): attributes as a value, an any-of list or a number range, `ExcludeAttributes`, `ExcludeOwners`, `ExcludeBrands`, `ExcludeCategories`, `CreatedSince`, `HasImage`. `RecommendRequest.Filters` is now `any`: pass a `RecommendFilters` or a map. `RemovedItem.By` names the list behind a removal (`hidden_owners`).
- `HideOwner`, `Follow` and `Unfollow`: the stated lists `hidden_owners`, `followed_owners`, `followed_brands` and `followed_categories`; use `Strategy: "from_followed"` to rank the owners a person follows.
- `Jobs()` (management API): `List`, `Get`, `Cancel` and `Wait` for long-running operations; `Wait` returns a
  `*Error` with code `job_wait_timeout` when the job is still running at the timeout.
- `Consent(ctx, subject)`: the stored consent of the person a subject belongs to (`GET /v1/consent/{subject}`).
- `Error.RetryAfter` (seconds, from `Retry-After`); a 429 `erase_rate_limited` on `Revoke` with `Erase` is
  returned at once and never retried.
- `Tombstone` and `LiftTombstone` (management API); `RecommendRequest.PersonalWeight`.
- `AliasBatch` (`POST /v1/alias/batch`): many pairs at once, a status per pair, `ObservedAt`, `DryRun`; 1000 pairs
  per request; needs personalization consent like `Alias`.
- `EventIDFrom(namespace, parts...)`: deterministic UUIDv5 event ids (EV-18), the same in every SDK.
- `BatchReceipts` and the typed `Receipts` / `Receipt`: `Replayed`, `PayloadMismatches`, and on a duplicate
  `PayloadMatches`, `DuplicateOf`, `FirstReceivedAt`.
- `WaitProcessed(timeout)` send option and `TrackWait`: wait until the event is processed and get its fate (EV-19).
- `BatchDefaults` and the `WithDefaults` option: fields shared by a batch, sent once in `defaults` (EV-20).
- W3C trace context (DX-107): `ValidTraceparent`, `WithTraceparent`, `ContextWithTraceparent`; a valid traceparent is
  sent as the event's top-level `traceparent`, an invalid one is not.
- `Track` and `Batch` take optional `...SendOption`.

### Changed

- Warns once when the `APIKey` does not start with `bvk_` (`expected a bvk_ secret key`). The key is never printed.
- `ProfileOptions.Keys` is documented as globs over `<section>.<key>`.
- An event with only an account id sends `subject {accountId}` alone; `propertyIdScoped` is sent only for an
  anonymous id, and an event id no longer stands in for a missing subject.

### Migration

- A new one-time warning appears if the API key does not start with `bvk_`; use a secret key to silence it.
- A server event with only an account id now sends `subject {accountId}`; nothing to change unless you relied on the event id as the subject.

## [0.4.1] - 2026-12-19

### Added

- `Options.Org` (default `BIVROTHA_ORG`) sent as `?orgId` on management calls.

## [0.4.0] - 2026-12-18

### Added

- Aspects (management API): `Aspects` (one page), `AspectsAll` (every page, lazily), `Aspect(key, depth)`,
  `AspectDomains`, `SetAspectOverride`, `ClearAspectOverride`.
- `Paginate(path, query)` returns a `*Pager` (`Next(ctx)`, `Item()`, `Err()`) over any management list;
  keeps your sort and filters, adds the cursor, stops when `nextCursor` is null. Reads `items`, `rows`,
  `members` or `nodes`.
- `Billing` (includes `devLookups {used, limit}`) and `InstallVocabulary(version, merge)`.
- Typed errors: `*Error` gains `RequiredPlan` and `Feature` (402); `errors.Is(err, ErrPlanUpgradeRequired)`
  and `errors.Is(err, ErrInvalidCursor)` (400 with field rule `invalid_cursor`, `Code` "invalid_cursor").
  A 403 from the edge keeps its code (`server_only`, `visitor_token_invalid`, ...).
- `RemovedItem` and `Removed(res)` read the candidates a `Recommend` left out and why.

### Added

- Lookalikes: `lookalike(context, options)` (`POST /v1/lookalike`) and `lookalikeScore(seed)`
  (`POST /v1/lookalike/score`). Answers are aggregates over at least 50 neighbours; see
  docs/lookalikes.md. Scoring a known user (`accountId`/`userId`) needs a server secret key.

## [0.3.0] - 2026-12-18

### Added

- `New` reads `BIVROTHA_EDGE_URL`, `BIVROTHA_API_KEY` and `BIVROTHA_PROPERTY_ID` when unset
  (`NET_*` still work); `EnvDefault(name)` exposes the shared variables.
- `Profile` (include, keys, explain), `Alias` (merge result), `EventFate` and `RecentEvents`.
- `Features` sends `keys=` (globs such as `interest.*` work); the edge still reads `names=`.
- Flags stay current through `GET /v1/flags/stream` (default; `FlagsMode: "poll"` re-reads with the ETag, `Close()` stops the stream). `Revoke`, an offline outbox (`OfflineDir`, `FlushOffline`), `Version`.
- `*Error` parses the API error shape: `Code`, `Message`, `Fields`, `RequestID`, `Docs`, `Retryable()`.
- Flags ruleset v2 evaluated in-process: `Flag`, `FlagValue`, `FlagDecision`, `RefreshFlags`, `EvaluateFlag` (typed values, ordered rules, environments, schedules, sticky bucketing by account id, one `$exposure` per subject); `Options.FlagsTTL` and `Options.Environment`. Pinned to the engine by `sdk/flags-v2-vectors.json`.
- README documents every method, its edge route, retries and errors; links to the SDK support matrix and stability promise.
- Release workflow publishes to the registry when enabled (see the monorepo `docs/runbooks/sdk-releasing.md`).

## [0.1.0]

First release.
