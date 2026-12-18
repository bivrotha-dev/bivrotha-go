# Changelog

All notable changes to this SDK. Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [semver](https://semver.org/) (see STABILITY.md).

## [Unreleased]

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
- Release workflow publishes to the registry when enabled (see the monorepo `docs/sdk-releasing.md`).

## [0.1.0]

First release.
