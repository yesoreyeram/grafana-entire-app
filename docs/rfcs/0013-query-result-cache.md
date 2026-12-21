# RFC 0013: Query result cache (opt-in, connection-scoped, never for alerts, drafts or user-scoped credentials)

| Field          | Value                                                                                                                                                                                                                          |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Status         | Draft (revision 1)                                                                                                                                                                                                             |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                              |
| Created        | 2026-12-21                                                                                                                                                                                                                     |
| Area           | scalability, reliability, security, manifest, ui, observability                                                                                                                                                                |
| Requirements   | [scalability.md](../requirements/scalability.md) `SCL-CACHE-01`…`SCL-CACHE-14`, all `Proposed (RFC 0013)`; refines SCL-FR-04                                                                                                   |
| Related        | SCL-FR-01, SCL-FR-02, REL-NFR-03, SEC-FR-01, SEC-FR-09, SEC-FR-11, AUTH-FR-07, AUTH-NFR-01, AUTH-NFR-07, OBS-FR-02, OBS-NFR-01; RFC 0001 (#61), RFC 0003 (#66), RFC 0008 (#74), RFC 0009 (#78), RFC 0010 (#79), RFC 0011 (#80) |
| Decision owner | Repository owner                                                                                                                                                                                                               |

## 1. Summary

A dashboard with ten viewers on a 30 s refresh sends ten identical calls to the upstream API every 30 s:
`QueryData` (`pkg/plugin/datasource.go:174-182`) runs every query to the upstream, every time, for every
viewer. SCL-FR-04 asks for "optional response caching per query with TTL set by the manifest" and has no
design; RFC 0011 (#80) §4 and RFC 0003 (#66) both defer caching to a separate design "with its own
per-user data-exposure questions". This is that design.

This RFC adds an **opt-in, in-process query result cache** in the backend datasource:

1. **Three keys must turn it on**: the server admin enables it in `grafana.ini` (off by default), the
   manifest publisher declares a TTL on a query (`cache.ttl`), and the connection doesn't switch it off.
   Effective TTL is the minimum of the three, capped by the admin.
2. **Results are cached per connection, never per user**, and only when nothing in the request is derived
   from the signed-in user. Every auth type that is or may become user-scoped (forwarded OAuth identity,
   AUTH-FR-07; anything not on an explicit allow-list) disables the cache for that connection, fail
   closed.
3. **Never cached:** draft runs (SEC-FR-09), alert evaluations (`FromAlert`), Test-tab inspect runs,
   errors, partial or truncated results, and health checks or resource calls.
4. **The key binds everything that changes the answer**: org, connection UID, a keyed digest of the
   connection's whole settings (secrets included, so a credential change or a destination change
   invalidates), the manifest name and published revision, the query id, the validated params, the time
   range, interval and max data points, and the host-policy digest.
5. **Bounded memory**: one process-wide byte budget (default 64 MiB), a per-connection share of it (so
   one connection can't evict everyone else), a per-entry cap, LRU eviction, Arrow-encoded entries whose
   size is exact.
6. **Identical concurrent misses are coalesced** (single flight per key), so a dashboard opened by
   twenty people at once costs one upstream call, inside RFC 0011's governor.
7. Hits are visible: `custom.cache` on the frame meta, an info line in the query inspector, Prometheus
   counters with bounded labels.

Expected value: fewer upstream calls and faster panels for shared dashboards on rate-limited or slow
APIs and databases (the cases RFC 0011 protects), for Grafana OSS users who don't have Grafana's own
query caching. We'd know it works from `entire_query_cache_requests_total{result="hit"}` against
`entire_upstream_attempts_total` on the bundled dashboard, and from fewer `429` refusals in RFC 0011's
metrics for connections that enable it.

## 2. Glossary

| Term            | Meaning                                                                                                                                  |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| Entry           | One cached successful `DataResponse` for one key: its frames Arrow-encoded, its creation time and TTL.                                   |
| Key             | SHA-256 over the canonical, length-prefixed encoding of every input in §6.3.                                                             |
| Settings digest | HMAC-SHA256, under a random per-process key, of the connection's canonical settings (`jsonData`, decrypted `secureJsonData`, `Updated`). |
| User-scoped     | A request whose bytes depend on who is signed in (forwarded OAuth token, ID token, user headers, cookies). Never cached.                 |
| Coalescing      | Concurrent misses for one key wait for a single leader's upstream call instead of each making their own.                                 |

## 3. Motivation

### 3.1 What happens today

- `QueryData` runs each query through `safeQuery` → `runCancellable` → `query`
  (`pkg/plugin/datasource.go:174-266`, `pkg/plugin/cancel.go:53-62`). There is no result reuse: the only
  caches are the registry's manifest cache (SCL-FR-01, `pkg/plugin/registry.go`) and the per-connection
  HTTP client and SQL pool (SCL-FR-02).
- Every dashboard viewer, every panel refresh and every variable refresh (RFC 0003) reaches the upstream.
  For rate-limited SaaS APIs (GitHub, Jira, Stripe style quotas) this exhausts the quota for the whole
  organisation; for SQL it puts the same read load on the database once per viewer.
- RFC 0011 will **refuse** excess calls to protect the upstream; without a cache, the refusals land on
  ordinary dashboard viewers. A cache turns repeated identical calls into hits so fewer are refused.
- Grafana's own query caching is a Grafana Enterprise and Cloud feature (to be confirmed by gate G1);
  OSS users have nothing, and even where it exists it can't know Entire's rules (drafts, user-scoped
  credentials, manifest revisions).

### 3.2 Why now

RFC 0011 (#80) is in review and excludes caching explicitly; RFC 0003 (#66) recommends "On dashboard
load" for expensive variable queries "until caching (SCL-FR-04)". RFC 0008 (#74) adds OAuth2 client
credentials and defers forwarded user identity (AUTH-FR-07); deciding **now** that user-scoped
credentials are never cached means AUTH-FR-07 can't later open a cross-user leak by accident.

## 4. Goals and non-goals

**Goals**

- G1. Identical queries on one connection within a declared TTL are answered from memory, without an
  upstream call, with the same frames the upstream answer produced.
- G2. A cached result is never served to anyone who couldn't have got the same bytes from the upstream
  at that moment with the connection's current settings, manifest revision and host policy.
- G3. Off unless the admin, the publisher and the connection all allow it; any doubt disables it.
- G4. Bounded, observable memory; no connection can starve another's entries.
- G5. Alerting, drafts and Test-tab runs always see fresh data.

**Non-goals**

- A cache shared between Grafana replicas (Redis, memcached, the App Platform store). Replicas share no
  state (REL-NFR-03); N replicas fill N caches. Revisit with load-test data (SCL-NFR-03).
- Caching per user, or caching user-scoped requests in any form.
- Caching resource calls (`CallResource`: RFC 0012's schema browser, manifest reads), health checks or
  OAuth2 tokens (RFC 0008 owns its token cache).
- Caching pipeline steps (RFC 0001) or individual pages (RFC 0010): only the final result of a query is
  cached (§6.8).
- Incremental querying (fetching only the new part of a time range and merging). Possible later; out of
  scope.
- A viewer-facing "bypass cache" control in v1 (§15 D4).

## 5. Use cases

1. **Shared status dashboard.** Thirty people open a dashboard backed by a GitHub-issues manifest with
   `cache.ttl: "60s"`. The first load costs one call per panel; everyone else within 60 s gets hits;
   coalescing stops the thundering herd at 9 a.m.
2. **Expensive SQL summary.** A ClickHouse manifest declares `cache.ttl: "5m"` on a daily-rollup query;
   the connection owner lowers it to `2m`; the admin cap is `5m`; effective TTL 2 min.
3. **Credential rotation.** A datasource writer replaces the API key. The settings save recreates the
   instance and changes the settings digest: no entry made with the old key is ever served.
4. **Alert rule on the same query.** The alert's evaluation bypasses the cache and always calls the
   upstream (and its result isn't stored), so a stale hit can never hold an alert in `Normal`.
5. **Publisher tests a draft.** Test-tab runs are drafts or inspect runs: never served from or written to
   the cache.
6. **Forwarded identity (future AUTH-FR-07).** A manifest allows `oauthPassThru`; every connection of it
   reports user-scoped and the cache is off for it, whatever the manifest's `cache.ttl` says; the editor
   explains why.

## 6. Proposal

### 6.1 Where the cache sits

The cache wraps the part of `Datasource.query` (`pkg/plugin/datasource.go:203-266`) after the manifest
is resolved, the query found, and params parsed and checked (`queryParams`, `checkRequiredParams`, so
SEC-FR-11's refusals happen first), and **before** the kind dispatch (`d.sqlQuery` or `buildRequest` →
`doJSON`). So both HTTP and SQL queries are covered, and the key uses validated values only.

```
query() ─ parse ─ draft check ─ resolve ─ find query ─ params ─┬─ eligible? ── no ──► run (today's path)
                                                               └─ yes ─► key ─► lookup ─ hit ─► decode, set RefID, add meta
                                                                                    └ miss ─► single flight ─► run ─► store if cacheable
```

`safeQuery`'s log and metric (`datasource.go:186-200`) still record every query; the `queryRecord` gains
`cache` (`hit`, `miss`, `coalesced`, `bypass:<reason>`, `off`).

### 6.2 Who turns it on (three opt-ins)

| Layer      | Setting                                                                                                                                                                                                                  | Default                 | Who can change it          |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------- | -------------------------- |
| Server     | `[plugin.yesoreyeram-entire-datasource]` `query_cache_enabled`, `query_cache_max_bytes`, `query_cache_max_ttl`, `query_cache_max_entry_bytes` (read like the host policy, `GF_PLUGIN_*`, `pkg/netguard/policy.go:38-43`) | off; 64 MiB; 5 m; 4 MiB | Server admin only          |
| Manifest   | per query `cache: { ttl: "<duration>" }`, 1 s … 1 h in the schema                                                                                                                                                        | absent = not cached     | Registry editors (publish) |
| Connection | `jsonData.cache.enabled` (default `true` when the other two allow it) and optional `jsonData.cache.maxTtl`                                                                                                               | follows manifest        | Datasource writers         |

Effective TTL = `min(manifest ttl, connection maxTtl if set, admin max ttl)`; zero or any unparseable
value means "not cached". Hard caps compiled in: `max_bytes` ≤ 1 GiB, `max_ttl` ≤ 1 h,
`max_entry_bytes` ≤ min(`max_bytes`/8, 64 MiB). An admin value over a hard cap is clamped and logged once
at `warn`.

The manifest block is a new optional property validated by the JSON Schema and both validators with the
same messages (MAN-NFR-02); `schemaVersion` doesn't change. Older builds' strict schema **refuses** the
unknown property, so the publish UI warns that older replicas can't run the manifest until they're
upgraded, as RFC 0011 does for `upstream`. A `cache` block on a manifest is only metadata: no
cache exists until the admin enables it.

### 6.3 The key

The key is SHA-256 over a canonical encoding where every field is length-prefixed (so no two different
inputs can encode to the same bytes):

| #   | Input                                                         | Why                                                                                                          |
| --- | ------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| 1   | Key format version (`v1`)                                     | Format changes never reuse old entries.                                                                      |
| 2   | Org ID and datasource UID                                     | No sharing between orgs or connections.                                                                      |
| 3   | Settings digest                                               | Any change to URL, fields, auth type or any secret (incl. RFC 0008/0009 envelopes) or `Updated` invalidates. |
| 4   | Manifest name and published revision                          | A publish invalidates (revisions are immutable, `pkg/plugin/datasource.go:28-29`).                           |
| 5   | Query id and kind                                             |                                                                                                              |
| 6   | Validated params, canonical form                              | Sorted keys; values as the runtime will render them (`typed`, `pkg/plugin/runtime.go:101`), arrays in order. |
| 7   | Time range `from`/`to` (ms), `Interval` (ms), `MaxDataPoints` | SQL `$__timeGroup` uses the interval (`pkg/plugin/sql.go:87`); templates use the range.                      |
| 8   | Host-policy digest                                            | An admin who denies a host stops cached answers from it at once (SEC-FR-01).                                 |
| 9   | Query `format` and frame mapping digest                       | Belt and braces with #4, in case an amendment ever lets a frame mapping change within a revision.            |

The settings digest is HMAC-SHA256 under a 32-byte key from `crypto/rand` made once per process and
never written anywhere, so a digest that leaks (it doesn't leave memory, but defence in depth) can't be
used to test guesses of a secret offline. The key itself, the digest and the params are **never logged**
(only a 12-hex-character prefix of the key at `debug`, for correlating log lines).

Anything a template can read must be in the key. The test in §10 enumerates every `vars` accessor
(`lookup`, `value`, `connectionFields`, `queryParams`, the time macros) and fails when a new one isn't
covered.

### 6.4 Eligibility (fail closed)

A query is **eligible** only if all hold; otherwise the reason is recorded as `bypass:<reason>`:

1. The admin switch is on and the effective TTL > 0.
2. Not a draft (`qm.Draft`), not an inspect run (`qm.Inspect`).
3. The request has no `FromAlert` header (`backend.FromAlertHeaderName`, as `pkg/plugin/drafts.go:28`
   reads it). The header may only **deny** here (it bypasses), never grant, per the security persona's
   "a header that grants must be unforgeable" rule: a forged `FromAlert` from a browser only makes that
   one query fresh, bounded by RFC 0011's limits.
4. The connection is **not user-scoped**: its auth type is on the allow-list `none`, `basic`, `bearer`,
   `apiKey`, and (once RFC 0008 lands) `oauth2` client credentials; and the manifest forwards no user
   identity, headers or cookies. Any other auth type, any future identity-forwarding option, or an
   unknown value disables the cache. The allow-list lives in one function the auth code must update; a
   test fails when a new auth type is added without a decision there.
5. The connection's HTTP client has no header forwarding (`httpclient.Options.ForwardHTTPHeaders` false,
   which HTTP-NFR-06 already guarantees) — asserted at configure time.

A **result** is stored only if: no `Error`, status OK, every frame converts to Arrow, no frame carries a
`warning` or `error` notice, no partial or truncated marker (RFC 0010's `truncated`, OBS-FR-04), no
secret was withheld by the frame redactor (AUTH-NFR-07 notices), and the encoded size ≤
`max_entry_bytes` and ≤ the connection's share.

### 6.5 Storage, memory and eviction

- **One process-wide store** (`pkg/querycache`), injected through `deps` (TST-NFR-02,
  `pkg/plugin/deps.go:19-27`) with the clock, so tests need no sleeps.
- Entries hold the frames **after** redaction (`frameRedactor().apply`) as Arrow bytes
  (`data.Frames.MarshalArrow`), so their size is exact and a hit can't alias a frame another request
  mutates. A hit decodes, sets `RefID` per request and adds the meta.
- Budget: `max_bytes` overall; each connection may hold at most `max(max_bytes/8, max_entry_bytes)`.
  Storing past a connection's share evicts that connection's own least-recently-used entries first, so a
  caller sending random params (cache-busting) only churns its own connection's share. Overall LRU
  across connections only when the total is full.
- Expired entries are dropped on read and by a sweep every 30 s.
- `Dispose` (`pkg/plugin/datasource.go:144-158`) purges the instance's entries (the instance manager
  recreates the instance on every settings save), and `Shutdown` purges all. Purge on dispose is a memory
  measure; correctness comes from the settings digest in the key, because a disposed instance's in-flight
  miss may still finish (it stores under the old digest, which nothing will read).
- Entry count is bounded too (`max_bytes / 1 KiB`), so tiny entries can't make the map overhead unbounded.

### 6.6 Coalescing and the governor

- Concurrent misses on one key share a single-flight group. The leader runs the query with **its own**
  context; followers wait on the result **or their own context**. If the leader fails or is cancelled,
  followers don't inherit its error: each one then runs its own call (no retry loop beyond that one).
- Followers take no RFC 0011 slot or token; only the leader's attempts do. Hits take nothing.
- Coalescing applies only to eligible queries, so alerts are never made to wait behind a dashboard leader.
- A follower waits at most its own remaining deadline.

### 6.7 Interfaces

```go
// pkg/querycache
type Key [32]byte

type Entry struct {
    Arrow    [][]byte
    Created  time.Time
    TTL      time.Duration
}

type Store interface {
    Get(conn ConnID, k Key) (Entry, bool)
    Put(conn ConnID, k Key, e Entry) (stored bool, reason string)
    PurgeConnection(conn ConnID)
    PurgeAll()
    Stats() Stats
}

type Config struct { Enabled bool; MaxBytes, MaxEntryBytes int64; MaxTTL time.Duration }
func Load(getenv func(string) string) Config // clamps to hard caps

// pkg/plugin
func (d *Datasource) cachePolicy(m *manifest.Manifest, qt *manifest.QueryType, qm queryModel, fromAlert bool) (ttl time.Duration, reason string)
func cacheKey(org int64, d *Datasource, r Resolved, qt *manifest.QueryType, params map[string]any, q backend.DataQuery) Key
```

`ConnID` is `(orgID, uid, settingsDigest)`, so a recreated instance is a different connection in the
store.

### 6.8 Interaction with other RFCs

| RFC        | Interaction                                                                                                                                                              |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 0001 (#61) | Only a pipeline query's final result is cached; steps aren't. A pipeline that calls more than one service is eligible only if every service's auth is on the allow-list. |
| 0003 (#66) | Variable queries run through `QueryData` and are cached like any query; RFC 0003's "On dashboard load" advice can mention caching once this ships.                       |
| 0008 (#74) | `oauth2` client credentials join the allow-list (the token is per connection, not per user); the token cache stays RFC 0008's.                                           |
| 0009 (#78) | Binding envelopes live in `secureJsonData`, so they're in the settings digest; a binding refusal is an error and isn't cached.                                           |
| 0010 (#79) | A paginated result is cached only if complete (no `truncated` marker, no page-limit notice).                                                                             |
| 0011 (#80) | Hits and followers take no governor capacity; leaders take it as any call. A governor refusal is an error and isn't cached. Circuit-open answers aren't cached.          |
| 0012 (#82) | Schema browser resources aren't cached by this RFC; identifier params are in the key like any param.                                                                     |

## 7. Security considerations

The cache adds a store of upstream answers shared between users of one connection. Grafana checks that a
user may query the datasource before `QueryData` is called, and every user of a connection without
user-scoped credentials can already get exactly the same bytes from the upstream; the threats are about
serving something **other** than that.

| #   | Threat                                                                                                        | Mitigation                                                                                                                                                                          | Requirement  |
| --- | ------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------ |
| T1  | User A's data served to user B when the upstream answer depends on the user (forwarded identity, AUTH-FR-07). | Eligibility allow-list of auth types; any user-derived request input disables caching; header forwarding asserted off; test fails on a new auth type without a decision.            | SCL-CACHE-04 |
| T2  | Cross-org or cross-connection leak through a key collision.                                                   | Org, UID and settings digest in the key; length-prefixed canonical encoding; SHA-256; fuzz test on the encoder for injectivity.                                                     | SCL-CACHE-03 |
| T3  | Stale answer after a credential rotation or destination change (old key's data, or data from the old host).   | Settings digest covers `jsonData`, all decrypted secrets and `Updated`; instance purge on dispose.                                                                                  | SCL-CACHE-03 |
| T4  | Admin denies a host, but cached answers from it keep being served.                                            | Host-policy digest in the key.                                                                                                                                                      | SCL-CACHE-03 |
| T5  | Unreviewed draft output reaches viewers through the cache.                                                    | Drafts never read or write the cache; published revision in the key.                                                                                                                | SCL-CACHE-05 |
| T6  | Alert rule evaluated on stale data stays `Normal`.                                                            | `FromAlert` bypasses read and write; a forged header only forces freshness.                                                                                                         | SCL-CACHE-05 |
| T7  | Memory exhaustion or eviction of others' entries by random params (cache-busting).                            | Global byte and entry caps, per-entry cap, per-connection share evicting own entries first; misses still bounded by RFC 0011.                                                       | SCL-CACHE-06 |
| T8  | Secrets in cached frames.                                                                                     | Entries stored after frame redaction (AUTH-NFR-07); results with withheld-secret notices aren't stored; key, digest and params never logged.                                        | SCL-CACHE-07 |
| T9  | Offline guessing of a secret from a leaked settings digest.                                                   | HMAC with a per-process random key that is never persisted or logged.                                                                                                               | SCL-CACHE-03 |
| T10 | Timing side channel: a viewer learns another viewer ran a query (fast answer).                                | Accepted as not a disclosure: the viewer can run the same query on the same connection and get the same data; documented. Panels show cache age only to users who can query anyway. | —            |
| T11 | Errors or partial answers pinned for the TTL (an upstream glitch becomes minutes of wrong data).              | Only complete, notice-free successes are stored.                                                                                                                                    | SCL-CACHE-07 |
| T12 | A follower inherits a leader's error or cancellation, or waits past its deadline.                             | Followers fall back to their own call; wait bounded by their own context.                                                                                                           | SCL-CACHE-08 |
| T13 | A template input missing from the key lets two different requests share an answer.                            | Key covers every `vars` accessor; test enumerates them and fails on a new one; key version bump on format change.                                                                   | SCL-CACHE-03 |
| T14 | A datasource writer raises TTL beyond what the publisher or admin allowed.                                    | Connection setting can only lower (`min`); admin hard caps compiled in.                                                                                                             | SCL-CACHE-02 |

Nothing here weakens an existing control: every request that reaches the upstream goes through the same
path as today (host policy at dial time, redaction, governor).

## 8. UX

- **Manifest editor.** The JSON Schema autocompletes `cache.ttl` with a description ("Cache successful
  results for this long, per connection. Ignored unless the Grafana server admin enables query caching.
  Never applies to alerts or drafts."). The Preview tab lists cached queries and their TTL. If the
  server reports caching disabled (from the existing settings or a `cache-status` resource), an inline
  `Alert` severity `info` says so.
- **Connection editor.** A collapsed "Caching" section (`CollapsableSection`) shows: a `Switch` "Cache
  query results" (on by default when the manifest declares a TTL), an optional `Input` "Maximum TTL"
  (duration, validated, can only lower), and read-only text "Effective TTL per query" from a backend
  `cache-status` resource. When the connection is user-scoped or the admin switch is off, the section
  shows why in an `Alert` severity `info` and the switch is disabled.
- **Panels.** No notice on every hit (it would be noise); the frame meta carries
  `custom.cache: {hit, ageSeconds, ttlSeconds}`, which the query inspector's Data and JSON tabs show.
  The query inspector's "Query" tab uses `executedQueryString` from the original call unchanged.
- **Test tab.** Always fresh (inspect runs bypass); a short line "Test runs never use the cache"
  appears under the Run button only when the query declares `cache.ttl`.
- Components: `@grafana/ui` `CollapsableSection`, `Switch`, `Input`, `Field`, `Alert`; no deprecated
  `Select` (UI-NFR-06). Copy is plain and says what happens, not how.

## 9. Observability

- Metrics (bounded labels, OBS-NFR-01): `entire_query_cache_requests_total{result}` with `result` in
  `hit`, `miss`, `coalesced`, `bypass`, `off`; `entire_query_cache_bypass_total{reason}` with a fixed
  reason set (`draft`, `inspect`, `alert`, `user_scoped`, `no_ttl`, `disabled`); `entire_query_cache_stores_total{outcome}`
  (`stored`, `too_large`, `not_cacheable`); `entire_query_cache_evictions_total{cause}` (`lru`,
  `share`, `expired`, `purge`); gauges `entire_query_cache_bytes` and `entire_query_cache_entries`. No
  manifest or connection label on the high-rate counters (the existing query metric already has the
  manifest label); the existing `entire_requests_total` gets no new label.
- Logs: the existing per-query line (`OBS-FR-01`) gains `cache=<result>` and, at `debug`, the 12-char
  key prefix and entry age. One `info` line at start with the effective config; `warn` once on clamping.
- Traces: when OBS-FR-03 spans land, the query span gets `cache.result`.
- The bundled dashboard (OBS-FR-06, when it ships) gets a hit-ratio panel.

## 10. Testing and docs

- Unit (`pkg/querycache`): LRU and share eviction, entry cap, expiry with an injected clock, purge,
  concurrent Get/Put under `-race`, Arrow round trip of every field type Entire emits.
- Key: table tests that changing each input in §6.3 changes the key; fuzz target that two different
  canonical inputs never encode to the same bytes; a reflection test over `vars` accessors (T13).
- Eligibility: one test per bypass reason; the auth-type allow-list test (T1); `FromAlert` bypasses read
  and write.
- Integration (`pkg/mockapi`): a counting mock API; ten identical queries → one upstream call; a settings
  save (new `Updated`) → miss; a publish → miss; a host-policy change → miss; an upstream 503 → not stored;
  RFC 0010 truncated result → not stored; concurrency test that 50 concurrent identical misses make one
  call, and a cancelled leader doesn't fail followers.
- SQL: the same counting test against the PostgreSQL CI container using `pg_stat_statements` or a
  counting function.
- e2e: connection editor Caching section states (enabled, admin off, user-scoped).
- Docs: README "Caching" section (three opt-ins, what is never cached, per-replica memory, the
  "replicas each have a cache" note, interaction with Grafana's own query caching per gate G1); manifest
  reference for `cache.ttl`; admin settings in the provisioning docs.

## 11. Alternatives

1. **Rely on Grafana's query caching.** Enterprise/Cloud only (gate G1), can't see drafts, manifest
   revisions or user-scoped auth, so it can't apply Entire's rules. Kept as an admin choice: the docs say
   to enable one of the two, not both.
2. **Cache in the browser / frontend.** Doesn't help alerts, recorded queries or many viewers; can't
   share across users safely; rejected.
3. **Cache raw upstream HTTP responses (HTTP-level, `Cache-Control`).** Doesn't cover SQL, would cache
   pre-redaction bodies containing echoed secrets, and lets the upstream choose TTLs; rejected. Honouring
   `Cache-Control: no-store` from the upstream as an extra bypass is an open question (§15 D5).
4. **Per-user cache.** Safe for user-scoped auth but multiplies memory by users and gives little for
   shared dashboards; rejected for v1 (user-scoped stays uncached).
5. **Shared cache across replicas.** More hits, but adds infrastructure and a network trust boundary for
   result data; non-goal.

## 12. Pros and cons

**Pros:** fewer upstream calls and faster shared dashboards; protects quotas before RFC 0011 has to
refuse; same rules for HTTP and SQL; all opt-in with admin control; strong invalidation by construction.

**Cons:** up to `max_bytes` of memory per replica; stale data within the TTL by design (the publisher
chooses); per-replica caches give lower hit rates behind load balancers; adds a manifest property that
older builds refuse.

## 13. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                        | Done when                                                                                            |
| ----- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| 0     | **Gates** with evidence in this RFC: G1 Grafana's own query caching (editions, whether it applies to app-nested datasources, double-caching advice); G2 `FromAlert` is set on every alert and recording-rule evaluation on the minimum and latest supported Grafana; G3 the instance manager recreates the instance on every settings save (SDK `NeedsUpdate` compares `Updated`, `instancemgmt/instance_manager.go:68-69`). | Evidence recorded; if G2 fails, recording rules get a separate signal or caching stays off for them. |
| 1     | `pkg/querycache` store, admin config, key, eligibility, HTTP and SQL wiring behind the admin switch; metrics and logs; unit, fuzz and integration tests.                                                                                                                                                                                                                                                                     | SCL-CACHE-01…09, 11, 12 Done; admin switch default off.                                              |
| 2     | Manifest `cache.ttl` in the schema and both validators; connection Caching section and `cache-status` resource; docs.                                                                                                                                                                                                                                                                                                        | SCL-CACHE-02, 10, 13 Done; e2e green.                                                                |
| 3     | Coalescing tuned with RFC 0011 (if merged) and load test (SCL-NFR-03) numbers for the default budget.                                                                                                                                                                                                                                                                                                                        | SCL-CACHE-14 measured; defaults confirmed or changed by amendment.                                   |

**Definition of done:** every SCL-CACHE requirement Done with its acceptance test; the README section;
default off; no regression in `pkg/plugin` coverage; the security tests (T1–T14) in CI.

## 14. Dependencies

- None blocking. RFC 0011 is not required (without it, coalescing still bounds identical misses); when
  both land, §6.6's governor rules apply. RFC 0008's `oauth2` joins the allow-list when it lands.
- AUTH-FR-07 (forwarded identity) must not ship without the eligibility function marking it user-scoped;
  this RFC adds that obligation to AUTH-FR-07's row.

## 15. Decisions on the open questions

| #   | Question                                                                | Decision (stricter on security)                                                                                                                          |
| --- | ----------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| D1  | Default when the admin enables caching but the connection says nothing? | Follow the manifest (on): the admin and the publisher have both opted in; the connection can switch it off. User-scoped connections stay off regardless. |
| D2  | Cache alert evaluations?                                                | Never, read or write (G5).                                                                                                                               |
| D3  | Cache negative results (errors, empty because of 404)?                  | Never; an empty but successful result (zero rows, status 200) is cached like any success.                                                                |
| D4  | Viewer "refresh, bypass cache" control?                                 | Not in v1: it's another cache-busting lever, and the TTL is short by design. Editors use the Test tab.                                                   |
| D5  | Honour upstream `Cache-Control: no-store` / `private`?                  | Yes, as an extra bypass for HTTP (never as a way to lengthen TTL): `no-store` or `private` on the response means "not stored". Added to SCL-CACHE-07.    |
| D6  | Time alignment (snap relative ranges so they hit)?                      | Not in v1: it changes the data sent; a later amendment may add an opt-in `cache.align`.                                                                  |

## 16. Review log

| #   | Reviewer | Finding | Resolution |
| --- | -------- | ------- | ---------- |
