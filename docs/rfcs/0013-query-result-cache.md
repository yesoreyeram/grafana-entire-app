# RFC 0013: Query result cache (opt-in, connection-scoped, never for alerts, drafts or user-scoped credentials)

| Field          | Value                                                                                                                                                                                                                                                     |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Accepted (2026-12-23), merged in #84 as `6057c4c` (revision 18)                                                                                                                                                                                           |
| Approvals      | See [Acceptance record](#acceptance-record)                                                                                                                                                                                                               |
| Epic           | #104                                                                                                                                                                                                                                                      |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                                                         |
| Created        | 2026-12-21                                                                                                                                                                                                                                                |
| Area           | scalability, reliability, security, manifest, ui, observability                                                                                                                                                                                           |
| Requirements   | [scalability.md](../requirements/scalability.md) `SCL-CACHE-01`…`SCL-CACHE-15`, all `Todo`; refines SCL-FR-04                                                                                                                                             |
| Related        | SCL-FR-01, SCL-FR-02, REL-NFR-03, SEC-FR-01, SEC-FR-09, SEC-FR-11, AUTH-FR-07, AUTH-NFR-01, AUTH-NFR-07, OBS-FR-01, OBS-FR-02, OBS-NFR-01; RFC 0001 (#61), RFC 0003 (#66), RFC 0008 (#74), RFC 0009 (#78), RFC 0010 (#79), RFC 0011 (#80), RFC 0012 (#82) |
| Decision owner | Repository owner; merging delegated on 2026-12-23                                                                                                                                                                                                         |

## Acceptance record

### Approvals

| Reviewer                                                                                       | On                      | Outcome                                                                                                 |
| ---------------------------------------------------------------------------------------------- | ----------------------- | ------------------------------------------------------------------------------------------------------- |
| Persona: security-architect                                                                    | revision 1              | Approve with changes; 11 findings folded in (rows 1–11)                                                 |
| Personas: system-design-architect, testing-architect, observability-architect, ux-ui-architect | revision 1              | Findings folded in                                                                                      |
| Persona: rfc-consistency-reviewer                                                              | before the PR           | Findings fixed                                                                                          |
| Codex                                                                                          | `7b0a2d6` (revision 18) | No major issues                                                                                         |
| Copilot                                                                                        | `7b0a2d6`, 2026-12-23   | Re-review: no new findings                                                                              |
| CI                                                                                             | `7b0a2d6`               | Green                                                                                                   |
| Owner                                                                                          | 2026-12-23              | Delegated: RFCs are merged by the RFC run once validated; no residual risk accepted on credential paths |

### Key decisions changed in review

- Off unless the admin, the publisher and the connection all allow it; only auth types on an allow-list are eligible, user-scoped credentials never (SCL-CACHE-04, D1).
- The key is an HMAC over the rendered request plus a floor (whole settings digest, manifest revision, plugin build), not a list of template inputs (rows 1, 3).
- Alerts, drafts and every registry editor's run bypass the cache, decided server-side (`registry_editor`, revision 18, D8); `inspect` is never a bypass (revision 15, D4), and RFC 0014 (merged) took inspect details out of `QueryData`, which settles row 60.
- Followers share the leader's result, including errors; only the leader's own cancellation promotes a follower (D7).
- Nested per-org and per-connection budgets with fair-share eviction (row 5); `Cache-Control` can only restrict (D5).

### Revisit during implementation

- [ ] Phase 0 gates **G1–G3** are open (§13): record the evidence before phase 1. If G2 (`FromAlert` set on every alert path and stripped from browser requests, shared with RFC 0011 GATE-1) fails, caching can't be enabled in that build.
- [ ] Remaining limits, not findings: replicas don't share a cache and may serve different revisions within the registry's 30 s TTL; upstream-side revocation keeps serving within the TTL (T16, documented).
- [ ] `oauth2` (RFC 0008, epic #103) joins the allow-list when its phase 2 lands; AUTH-FR-07 must ship marked user-scoped.
- [ ] RFC 0011's governor: when both are built, check §6.4 item 3 and §6.6 against its buckets and breaker.
- [ ] Default budget and TTL cap are confirmed by the SCL-NFR-03 load test (SCL-CACHE-14).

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
   closed, decided on the server from the built HTTP client options.
3. **Never cached:** draft runs (SEC-FR-09), alert evaluations (`FromAlert`), every run by a registry editor
   (published or draft, Test tab or dashboard; revision 18), errors, partial or truncated results, `Cache-Control: no-store`/`private` answers,
   health checks and resource calls.
4. **The key is what is actually sent**: the rendered HTTP request (method, final URL, headers, body
   digest, nothing masked) or the compiled SQL statement and its bound arguments, plus a floor
   of org, connection UID, a keyed digest of the connection's **whole** instance settings (secrets
   included), the plugin build, the manifest name and published revision, the query id and the frame
   mapping. Two requests share an entry only if they would send byte-identical upstream requests from
   identical settings and manifest.
5. **Bounded, fair memory**: one process-wide byte budget (default 64 MiB), nested per-org and
   per-connection shares (so one org or connection can't evict the others), a per-entry cap, LRU
   eviction, Arrow-encoded entries whose size is exact.
6. **Identical concurrent misses are coalesced** (single flight per key): followers share the leader's
   result, including its upstream error, so a dashboard opened by twenty people at once costs one
   upstream call, and an upstream `503` isn't answered with a burst of twenty retries.
7. Hits are visible: `custom.cache` and a "Cache age" stat on the frame meta (the query inspector's
   Stats tab), bounded-label Prometheus counters, `cache=<result>` on the per-query log line.

**Where it hits, honestly.** The key contains the time range only when the query's request uses it, and
browsers resolve `now` themselves, so two viewers of a relative range (`now-1h`) send different
millisecond bounds. Hits come from: queries that don't use the time range (current-state lists, status
endpoints, catalog and variable queries, RFC 0003), absolute ranges, and queries whose publisher opts in
to **time alignment** (`cache.align`, phase 3), which snaps the range before the request is rendered.

**Expected value.** Fewer upstream calls and faster panels for shared dashboards on rate-limited or slow
APIs and databases (the cases RFC 0011 protects), and lighter variable refreshes, for Grafana OSS users
who don't have Grafana's own query caching. We'd know from `entire_query_cache_lookups_total{result="hit"}`
against `entire_requests_total` (and RFC 0011's `entire_upstream_attempts_total` once it lands) on the
bundled dashboard, and from fewer RFC 0011 refusals on connections that enable it.

## 2. Glossary

| Term             | Meaning                                                                                                                                                                  |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Entry            | One cached successful `DataResponse` for one key: its frames Arrow-encoded, its creation time and TTL.                                                                   |
| Rendered request | For HTTP, the `*http.Request` `buildRequest` returns (`pkg/plugin/runtime.go:154`); for SQL, the `sqltemplate.Statement` `compileSQL` returns (`pkg/plugin/sql.go:121`). |
| Key              | HMAC-SHA256 (per-process random key) over a canonical, length-prefixed encoding of the floor fields and the rendered request (§6.3).                                     |
| Settings digest  | HMAC-SHA256, under a random per-process key, of the connection's whole `DataSourceInstanceSettings` in canonical form, decrypted secrets included.                       |
| User-scoped      | A request whose bytes depend on who is signed in (forwarded OAuth token, ID token, user headers, cookies). Never cached.                                                 |
| Coalescing       | Concurrent misses for one key wait for a single leader's call instead of each making their own.                                                                          |

## 3. Motivation

### 3.1 What happens today

- `QueryData` runs each query through `safeQuery` → `runCancellable` → `query`
  (`pkg/plugin/datasource.go:174-266`, `pkg/plugin/cancel.go:53-62`). There is no result reuse: the only
  caches are the registry's manifest cache (SCL-FR-01, `pkg/plugin/registry.go`) and the per-connection
  HTTP client and SQL pool (SCL-FR-02).
- Every dashboard viewer, every panel refresh and every variable refresh (RFC 0003) reaches the upstream.
  For rate-limited SaaS APIs this exhausts the quota for the whole organisation; for SQL it puts the same
  read load on the database once per viewer.
- RFC 0011 will **refuse** excess calls to protect the upstream; without a cache, the refusals land on
  ordinary dashboard viewers. A cache turns repeated identical calls into hits so fewer are refused.
- Grafana's own query caching is, as far as we know, a Grafana Enterprise and Cloud feature (gate G1
  confirms it); OSS users have nothing, and where it exists it can't know Entire's rules (drafts,
  user-scoped credentials, manifest revisions).

### 3.2 Why now

RFC 0011 (#80) is in review and excludes caching explicitly; RFC 0003 (#66) recommends "On dashboard
load" for expensive variable queries until caching exists. RFC 0008 (#74) adds OAuth2 client credentials
and defers forwarded user identity (AUTH-FR-07); deciding **now** that user-scoped credentials are never
cached means AUTH-FR-07 can't later open a cross-user leak by accident.

## 4. Goals and non-goals

**Goals**

- G1. Identical upstream requests on one connection within a declared TTL are answered from memory,
  with the same frames the upstream answer produced.
- G2. A cached result is never served to anyone who couldn't have got the same bytes from the upstream
  with the connection's current settings and manifest revision, apart from staleness within the TTL.
- G3. Off unless the admin, the publisher and the connection all allow it; any doubt disables it.
- G4. Bounded, observable memory; no org or connection can evict another's entries while it stays
  within its own share, except global LRU when every org is at or below its fair share.
- G5. Alerting, drafts and every registry editor's run (so every editor Test-tab run, published or
  draft, whatever route the Test tab uses) always see fresh data from this cache.

**Non-goals**

- A cache shared between Grafana replicas (Redis, memcached, the App Platform store). Replicas share no
  state (REL-NFR-03): N replicas fill N caches and coalesce separately (N leaders behind a load
  balancer), and after a publish replicas can serve different revisions for up to the registry's 30 s TTL
  (SCL-FR-01), as they already do without a cache.
- Caching per user, or caching user-scoped requests in any form.
- Caching resource calls (`CallResource`: RFC 0012's schema browser, manifest reads), health checks or
  OAuth2 tokens (RFC 0008 owns its token cache).
- Caching pipeline steps (RFC 0001) or individual pages (RFC 0010): only a query's final result (§6.8).
- Incremental querying (fetching only the new part of a range and merging).
- A viewer-facing "bypass cache" control (§15 D4).

## 5. Use cases

1. **Shared status board.** Thirty people open a dashboard whose panels list open incidents and service
   status from an API (no time range in the request) with `cache.ttl: "60s"`. The first load costs one
   call per panel; everyone else within 60 s gets hits; coalescing stops the 9 a.m. thundering herd.
2. **Time-series panel with alignment.** A request-rate query declares `cache.ttl: "60s"` and
   `cache.align: "1m"`. Its range is snapped to whole minutes before rendering, so every viewer in the
   same minute sends the same request and shares one entry; the panel's newest point can be up to a
   minute old, which the publisher chose.
3. **Expensive SQL summary.** A ClickHouse daily-rollup query over an absolute range declares
   `cache.ttl: "300s"`; the connection owner lowers it to 120 s; the admin cap is 300 s; effective 120 s.
4. **Credential rotation.** A datasource writer replaces the API key. The settings digest changes (and
   the instance is recreated): no entry made with the old key is ever served.
5. **Alert rule on the same query.** The evaluation bypasses the cache and stores nothing, so a stale hit
   can never hold an alert in `Normal`.
6. **Publisher tests a draft or the published query.** A registry editor's runs never read, write or
   join the cache (`registry_editor`, §6.4 item 2), so the Test tab is fresh for both targets whether it
   posts to `/api/ds/query` (today, `src/pages/manifest/TestTab.tsx:102-118`, `draft: false`,
   `inspect: true`) or to RFC 0014's `POST inspect` route, and after RFC 0014's `403`/`503` fallback.
7. **Forwarded identity (future AUTH-FR-07).** A connection forwarding the user's token is user-scoped and
   never cached, whatever the manifest's `cache.ttl` says; the editor explains why.

## 6. Proposal

### 6.1 Where the cache sits

The lookup needs the rendered request; the store needs the final response. So the cache is one helper
both kind branches call, at the point where the request exists and before anything is sent:

- **HTTP** (`pkg/plugin/datasource.go:236-265`): after `buildRequest` succeeds and **before** `doJSON`.
- **SQL** (`pkg/plugin/sql.go:81-110`): after `compileSQL` succeeds and **before** `d.sqlDB`/`db.Query`.

```go
// in each branch, once the request is rendered:
return d.cached(ctx, q, rec, cacheInputs{r, qt, qm, origin, rendered}, func(qm queryModel) (backend.DataResponse, runInfo) {
    // today's code from doJSON / sqlDB onwards, reading the qm parameter (never the caller's
    // captured model): send, build frames,
    // redact (frameRedactor().apply), set meta; plus the runInfo below
})
```

`d.cached` checks eligibility (§6.4), computes the key (§6.3), looks up, coalesces misses (§6.6), runs
the closure on a miss, and stores the closure's **final** `DataResponse` (redacted, meta attached) if it
is storable.

The closure also returns a **`runInfo`** that never leaves the process: `share` (`shared`,
`leaderOnly`), filled on the HTTP path from the upstream's `Cache-Control` (`no-store` or `private` →
`leaderOnly`; also `no-cache`, **any** `Vary` header (revision 16 `Vary: *`; revision 17 every `Vary`,
because the key doesn't cover headers the runtime adds after rendering, such as the per-span
`traceparent`, so a varied response can't be shown to match a later request), **any followed redirect**
(revision 17: `doJSON` keeps only the final response's headers, so a hop's `no-store`, `private` or
`Vary` would otherwise be lost) and any directive that can't be parsed, because v1 has no revalidation
and reuse can't be shown safe, so even the current flight's followers don't get it), a `store` flag
(false on `no-store`, `private`, `no-cache`, any `Vary`, any followed redirect, `must-revalidate` with a
zero `max-age`, or any directive that can't be parsed) and a `maxFresh` duration: the freshness lifetime (`s-maxage`, else `max-age`, else `Expires` minus
`Date`, else, for a response with **no** freshness information, the effective TTL; revision 15) **minus the response's current age** as RFC 9111 §4.2.3 computes it, in every branch: the runtime
records `request_time` before sending and `response_time` when the headers arrive;
`apparent_age = max(0, response_time − Date)`,
`corrected_age_value = Age + (response_time − request_time)`,
`corrected_initial_age = max(apparent_age, corrected_age_value)`, and at store time
`current_age = corrected_initial_age + (now − response_time)`. So a slow response is charged its delay
(`Age: 20`, `max-age=30` and a 20 s request leave no freshness), and so an already-stale answer (for example `Expires` 60 s after `Date` with
`Age: 120`) has `maxFresh` ≤ 0 and isn't stored; read **before** `doJSON`'s `upstreamResponse.header` is dropped (today the headers reach the
frames only for inspect runs, `pkg/plugin/exchange.go`, `responseSummary.inspect`), and `leaderLocal`
(the leader's own cancellation or deadline, §6.6). **Exhausted freshness is leader-only too**
(revision 15): when `maxFresh` ≤ 0 and the response carries `must-revalidate`, `proxy-revalidate` or
`s-maxage` (or any freshness lifetime of zero, such as `max-age=0`), `share` is `leaderOnly`, so a
follower of the same flight never receives an answer its upstream says must be revalidated; v1 doesn't
revalidate, so the follower runs its own request. A closure that doesn't set `share` (a code path added
later) yields `leaderOnly`, so a missing signal fails closed: not stored and not shared. SQL sets
`shared`. A query with several HTTP responses (RFC 0010 pages, RFC 0001 steps, once they become eligible)
combines them strictly: any `leaderOnly` makes the result `leaderOnly`, any `store=false` makes it
unstorable, and `maxFresh` is the minimum. **A successful SQL run** sets `share` `shared`, `store`
true and `maxFresh` = the effective TTL (a database answer has no freshness headers); a successful
HTTP run whose response has no `Cache-Control`, `Expires` or other freshness information sets `store`
true and `maxFresh` = the effective TTL minus its current age (revision 15). Acceptance: an ordinary SQL
query and a header-less API response are each stored and hit on the second call. Both the store decision and follower delivery read `runInfo`, never the frames.

**Order.** Eligibility (§6.4) is decided **before** alignment: `cache.align` snaps the time range only
for a request that is eligible, and is then rendered with the snapped range; every bypass (alert, draft,
admin off, any other reason) renders with the original bounds, so alignment never changes what
an alert or a draft sees.

Everything before the call (query JSON, draft check, resolve, params with SEC-FR-11's
refusals, required checks, rendering) runs on every request, hit or miss, so validation never depends on
the cache.

On a hit, `rec.upstream` stays nil, so the per-query metrics don't count an upstream call that didn't
happen; the `queryRecord` gains `cache` (`hit`, `miss`, `coalesced`, `bypass`) and `cacheAgeMs`.

### 6.2 Who turns it on (three opt-ins)

| Layer      | Setting                                                                                                                                                                                                                                   | Default                   | Who can change it          |
| ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------- | -------------------------- |
| Server     | `[plugin.yesoreyeram-entire-datasource]` `query_cache_enabled`, `query_cache_max_bytes`, `query_cache_max_ttl`, `query_cache_max_entry_bytes`, read once per process like the host policy (`GF_PLUGIN_*`, `pkg/netguard/policy.go:38-43`) | off; 64 MiB; 300 s; 4 MiB | Server admin only          |
| Manifest   | per query `cache: { ttl: "<duration>", align: "<duration>" }`; `ttl` 1 s…1 h; `align` optional, 1 s…1 h, phase 3                                                                                                                          | absent = not cached       | Registry editors (publish) |
| Connection | `jsonData.cache.enabled` (default `true`) and optional `jsonData.cache.maxTtlSeconds` (whole seconds)                                                                                                                                     | follows manifest          | Datasource writers         |

Effective TTL = `min(manifest ttl, connection maxTtlSeconds if set, admin max ttl)`; zero or any
unparseable value means "not cached". A connection setting can only lower or disable. Hard caps compiled
in: `max_bytes` ≤ 1 GiB, `max_ttl` ≤ 1 h, `max_entry_bytes` ≤ min(`max_bytes`/16, 64 MiB). An admin value
over a hard cap is clamped and logged once at `warn`.

The manifest `cache` block is validated by the JSON Schema and both validators with the same messages
(MAN-NFR-02); `schemaVersion` doesn't change. Older builds' strict schema refuses the unknown property,
so a warning isn't enough: publishing through the API would still break that manifest's connections on
older replicas during a rolling upgrade. The **app backend refuses** to publish a manifest with a `cache`
block (`422 cache_not_enabled`) unless the server admin has set `manifest_cache_enabled = true` under
`[plugin.yesoreyeram-entire-app]` (read once per process from `GF_PLUGIN_*`, like the host policy); the
upgrade notes say to set it only after every replica runs a build that knows the property, the same
admin-controlled, server-enforced gate RFC 0010 uses for its manifest additions. A `cache` block is only metadata until the admin enables caching.

### 6.3 The key

The key is HMAC-SHA256, under the same never-persisted per-process key as the settings digest, over a canonical encoding in which every field is length-prefixed and typed, so that
`decode(encode(x)) == x` (the encoding is injective; the hash adds collision resistance).

**Floor** (always present):

| #   | Input                                                                                                                         | Why                                                                                                                                                                                                                                                                                                                                                         |
| --- | ----------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | Key format version (`v1`) and the plugin build version                                                                        | Format or runtime changes never reuse old entries.                                                                                                                                                                                                                                                                                                          |
| 2   | Org ID and datasource UID                                                                                                     | No sharing between orgs or connections.                                                                                                                                                                                                                                                                                                                     |
| 3   | Settings digest (§6.3.1)                                                                                                      | Any change to the connection's settings or secrets invalidates.                                                                                                                                                                                                                                                                                             |
| 4   | Manifest name, published revision, SHA-256 of the published manifest bytes, the revision's `PublishedAt` (ns), query id, kind | A publish invalidates. Revision numbers are reused (a deleted manifest republished under the same name starts again at 1, `pkg/registry/service.go:95-104`), and identical bytes can be republished, so the publication's own timestamp makes every incarnation distinct; RFC 0007's store replaces it with its non-reused object UID and resource version. |
| 5   | Digest of the query's `frame` mapping and `format`                                                                            | Belt and braces with #4.                                                                                                                                                                                                                                                                                                                                    |
| 6   | Effective `cache.align`                                                                                                       | Two alignments never share an entry.                                                                                                                                                                                                                                                                                                                        |

**Rendered request** (what is actually sent):

- **HTTP:** method; the final URL exactly; every header name and value, sorted by name, exactly;
  SHA-256 of the body bytes. **Nothing is masked**, credential positions included: a manifest may render
  `Authorization` or an API-key header from a query param (`Authorization` isn't on the SEC-FR-04
  deny-list, `pkg/manifest/request_rules.go:16-29`, and `setAuth` leaves it alone for `none`), and
  masking by slot as `summarizeRequest` does (`credentialsOf`, `pkg/plugin/exchange.go:69-77`) would let
  two callers' different tokens share one entry. Raw values are safe in the key because it is an HMAC
  that stays in memory and is never logged or returned (only a 12-character prefix at `debug`).
  Requests whose credential positions come from the caller aren't cached at all (§6.4 item 6).
- **SQL:** driver; `stmt.SQL` exactly; every bound argument with its Go type and canonical value, in
  order. `$__timeGroup`'s interval (`sql.go:87`) and the time macros are already in the SQL or the
  arguments.

So the time range, interval and every template input are in the key exactly when, and only as, they
change what is sent; inputs a template doesn't read drop out. **Multi-request queries** (RFC 0001
pipelines, RFC 0010 pagination) can't be keyed on their first request: a later step or page may use a
caller input the first one doesn't (a tenant, a resource ID, the time range), so two callers with the
same first request can get different answers. Their key is the floor plus **every external input the
query can read**: the first rendered request, the canonical validated params (all of them, sorted, as
the runtime types them), the time range, interval and alignment. Inputs from upstream responses (next
links, cursors, step outputs) are functions of these plus the upstream. Until RFC 0001 and RFC 0010 are
accepted, their queries bypass the cache (`multi_request`), and each of those RFCs must state its key
inputs before its queries become eligible.

The key, the digest, params and rendered requests are **never logged**: only a 12-hex-character prefix of
the key at `debug`, for correlating lines.

#### 6.3.1 Settings digest

HMAC-SHA256 under a 32-byte key from `crypto/rand`, made once per process and never persisted, logged or
returned, over a canonical encoding of the **whole** `backend.DataSourceInstanceSettings`: every scalar
field (`ID`, `UID`, `Type`, `Name`, `URL`, `User`, `Database`, `BasicAuthEnabled`, `BasicAuthUser`,
`Updated`, …), the raw `JSONData` canonicalised (sorted keys), and every `DecryptedSecureJSONData` key and
value, sorted. Parsing into `models.PluginSettings` first would drop fields the HTTP client still reads
(`tlsSkipVerify`, `serverName`, the secure socks proxy via `s.HTTPClientOptions`,
`pkg/plugin/httpclient.go:44`) and the top-level `URL` (`pkg/models/settings.go:63`), so the digest never
uses the parsed form. A test reflects over the SDK struct and fails when it gains a field the encoder
doesn't handle. The digest is computed once in `configure` and kept on the `Datasource` with the UID.

**Org.** `configure` gets instance settings, not an org (`pkg/plugin/deps.go:55-68`). The org comes from
each query's `PluginContext.OrgID`, which Grafana sets server-side; a query with org `0` or no plugin
context bypasses the cache (`no_org`). So `ConnID = (org from the query, UID, settings digest)` is built
per query. `Dispose` purges by `(UID, settings digest)` across orgs (the store keeps that index), which
can only remove more than needed, never less.

### 6.4 Eligibility (fail closed, server side)

A query is **eligible** only if all hold; otherwise it is a bypass with one reason from a fixed set:

1. The admin switch is on; the effective TTL > 0 (`no_ttl`); the connection hasn't switched it off
   (`connection_off`).
2. Not a draft (`draft`). `inspect` is **never** a bypass (revision 15, RFC 0014 cross-check): RFC 0014
   (#95) makes `QueryData` clear `inspect` for every caller, with no authorization check, and serves
   inspect details only from its `POST inspect` resource route, which never reads or writes this cache.
   So no caller can use `inspect` to skip the cache (the viewer bypass D4
   rejects), and no check runs for it. Concretely, `cached` passes the closure a **sanitised copy** of the query model with `Inspect` false
   for every eligible request, and the closure reads only that parameter (a closure that captured the
   caller's model would still see `Inspect: true`; the regression test below
   enforce it), so `responseSummary.inspect`
   (`pkg/plugin/datasource.go:245-246`) never runs on a path that can store or share: inspect details
   never enter a cached or coalesced frame.
   **Not from a registry editor** (`registry_editor`, revision 18): a request whose
   `requestOrigin.drafts` is true (`access.CanUseDrafts`: an org `Admin`, never a `FromAlert` request,
   `pkg/access/access.go:21-23`) neither reads, writes nor joins a flight, published or draft, inspect
   or not. The decision comes from the signed-in user Grafana sets, never from a client field, so it is
   no viewer lever (D4), and it needs no RFC 0014 route: the Test tab posts published runs to
   `/api/ds/query` today (`src/pages/manifest/TestTab.tsx:102-118`) and falls back there under RFC 0014
   (§8 of that RFC), and both stay fresh (D8). Registry editors are org admins, so the extra upstream
   load is their own dashboards' calls, exactly today's.
3. No `FromAlert` header (`alert`). Today `queryDraftAccess` reads it and keeps only `allowed`
   (`pkg/plugin/drafts.go:27-29`); this RFC widens that struct to a per-request `requestOrigin`
   (`drafts bool`, `fromAlert bool`) passed into `cached`, so every lookup, coalescing and store decision
   sees it. Caching can't be enabled (the admin switch is ignored with a `warn`) in a build whose phase 0
   gate G2 has no evidence: if alert or recording-rule evaluations can't be told apart, no query is
   cached. The header only denies
   here. Its bound: without RFC 0011, a forged `FromAlert` costs the upstream exactly what a viewer
   already causes with a fresh string param value (no cache can stop that); with RFC 0011, `FromAlert`
   also earns breaker exemption and reserved slots there, which RFC 0011's GATE-1 (Grafana strips a
   client-sent `FromAlert`) and its bounded alert share govern; this RFC inherits that gate's outcome and
   adds no new privilege to the header.
4. The connection is **not user-scoped** (`user_scoped`) and its auth type is on the allow-list
   (`not_allowlisted_auth`): `none`, `basic`, `bearer`, `apiKey`, and `oauth2` client credentials once
   RFC 0008 lands. Any other or unknown auth type, or any identity-forwarding option, fails closed. The
   allow-list lives in one function; a test fails when an auth type is added to the manifest schema
   without a decision there.
5. The connection's **built** HTTP client options have no forwarding: `ForwardHTTPHeaders` false and the
   middleware set is Entire's replacement set (`pkg/plugin/httpclient.go:48-51`), so `oauthPassThru` or
   `keepCookies` in `jsonData` can't come back through `HTTPClientOptions`. Checked once in `configure`
   from the built options, never from a `jsonData` copy; the editor shows status from the backend.
   **Propagated context** (revision 15): the tracing middleware injects the global propagator's headers
   after the request is built (`pkg/plugin/tracing.go:72`), and `baggage` or `tracestate` can carry user
   or tenant metadata, so two callers could send different upstream headers under one key. For an
   eligible run the middleware injects into a scratch carrier first, and if that carrier holds any key
   other than `traceparent` the run is a bypass (`propagated_context`); `traceparent` identifies a span,
   not a caller. Regression: two contexts with different `baggage` both call the upstream and nothing
   is stored.
6. No **credential position is caller-scoped** (`caller_credential`): the query's rendered
   `Authorization`, `Proxy-Authorization`, API-key header or query parameter, and any header or query
   value a `secret` field is placed in (RFC 0008), comes only from connection settings and literals,
   never from a query param or a built-in that varies per request. Decided per query when the manifest is
   resolved, from the templates' references; a reference to a param in such a position makes the query
   uncached. A per-caller token is per-user data in all but name.
7. No **header** is rendered from a query param or a per-request built-in (`caller_header`), whatever
   its name: a custom `X-Access-Token: ${token}` is as much a credential as `Authorization`, and header
   names can't be classified reliably, so every param-rendered header fails closed. Query-string and body
   values rendered from params stay eligible: they are the ordinary filters, and because the key is the
   unmasked rendered request (§6.3), an entry is only ever served to a caller who sends byte-identical
   values. A token a manifest puts in a query or body field therefore reaches only callers holding that
   same token; the README tells publishers to put credentials in connection fields, never params.

A **result** is storable only if: no `Error`, status OK; no frame carries a `warning` or `error` notice
(this covers AUTH-NFR-07's withheld-secret warning, `pkg/plugin/framesecrets.go:58`, and RFC 0010's
truncation and page-limit notices); the HTTP response had no `Cache-Control: no-store` or `private`
and its `store` flag is true (D5); the entry's TTL is `min(effective TTL, maxFresh)`, and a `maxFresh`
of zero or less means not stored; no configured secret of the connection is made **only of characters that a typed cell's value can
render** (`typed_secret` bypass, checked once in `configure`; revision 16). `frameRedactor` scans only
string and JSON cells (`pkg/plugin/framesecrets.go`), and an upstream value mapped to a number, boolean
or time field (`pkg/plugin/runtime.go`) is stored as that type, so a secret could otherwise sit inside a
typed cell where no redactor sees it: `123` or `1e6` as a number, `true` as a boolean, `2025-01` inside
the time `2025-01-02T03:04:05Z`. Shape tests ("parses as a number", "parses as a time") miss secrets
**contained** in a typed value, so the rule is by alphabet instead: the canonical text of every number,
boolean and time value Entire produces uses only ASCII digits, space and `+ - . : e E T Z t r u f a l s n
I N`; a secret with at least one other character can't be a substring of any typed cell, and a secret
without one makes the whole connection uncached. The rule is **permanent**: it isn't retired when
AUTH-NFR-08 or a typed-cell redactor lands, because redacting a typed cell changes what is stored, not
whether a fragment of it can be the secret. Regressions: secrets `123`, `-1.5e3`, `true` and `2025-01`
each bypass (echoes into number, boolean and time fields never stored or shared), and `s3cr3t-x` is
eligible; the encoded size ≤ `max_entry_bytes` and fits the connection's share; the connection hasn't been
purged (§6.5).

### 6.5 Storage, memory and eviction

- **One process-wide store** (`pkg/querycache`), injected through `deps` (TST-NFR-02,
  `pkg/plugin/deps.go:19-27`) with the clock and a Prometheus registerer, so tests need no sleeps or
  global registry.
- Entries hold the final frames as Arrow bytes (`data.Frames.MarshalArrow`), so size is exact and no two
  requests ever share a `*data.Frame`. A hit decodes fresh frames, sets `RefID`, and adds the cache meta
  (§8).
- **Nested budgets.** `max_bytes` overall; each org may hold at most `max_bytes/4`; each connection at
  most `max_bytes/16` (never below `max_entry_bytes`). A store past a connection's share evicts that
  connection's own LRU entries; past its org's share, that org's LRU entries. When the global budget is
  full, eviction takes from orgs above their fair share (`max_bytes / orgs with entries`) first, and
  only then global LRU. So random-param flooding (cache-busting) churns the flooding connection's and
  org's own entries.
- `Store.Sweep(now)` drops expired entries; production calls it from a 30 s ticker, tests call it
  directly. Expired entries are also dropped on read.
- **A generation owned by the instance.** Each `Datasource` holds one `*generation` (a mutex and a
  `closed` flag) created in `configure`. `cached` and every `Put` take the generation's lock and refuse
  when `closed`, and a `Put` **holds that lock through the store insertion** (lock order: generation,
  then store; the store never calls back into a generation), so close-and-purge and a store are
  serialised: either the entry is inserted before `Dispose` takes the lock and then purged, or the `Put`
  sees `closed` (`closed` bypass, `purged` store outcome). `Dispose` (`pkg/plugin/datasource.go:144-158`)
  sets `closed` under that lock **before** calling `PurgeConnection(uid, digest)`. So a query that got the
  instance, paused, and resumes after `Dispose` can neither start a miss nor store, however long its call
  ran (HTTP timeouts reach 120 s), and the store keeps no record per dead generation: the state lives and
  dies with the instance, so nothing outside the byte and entry budgets can grow.
- **Flight quotas.** Concurrent coalescing groups (distinct in-flight misses) are capped at 64 per
  connection and 256 per org, independent of RFC 0011 (which §14 keeps optional). A query **reserves a
  provisional flight slot before alignment and rendering**, as part of eligibility; if its key then
  joins an existing flight or hits, the slot is released at once. When no slot is free, the query is a
  `flight_cap` bypass decided **before** alignment, so it renders with the original bounds like every
  other bypass (a follower that would only have joined may also bypass; that errs towards freshness).
  Such a query runs uncached and uncoalesced and its result isn't stored, so exhaustion fails
  closed to today's behaviour and never evicts anyone's entries.
- **Entry-count quotas** nest like the byte budget: `max_bytes / 1 KiB` overall, a quarter of that per
  org, a sixteenth per connection; past a quota the store evicts that connection's or org's own entries,
  exactly as for bytes. `Shutdown` purges all. Correctness doesn't depend on the purge: a recreated instance has a different settings digest
  (at least `Updated` changes) and so a different `ConnID`.
- `Stats()` and any status resource expose counts and bytes only, never a `ConnID` or digest.

### 6.6 Coalescing and the governor

- Concurrent misses on one key share a single-flight group. The leader runs the closure with **its own**
  context; followers wait for the result or their own context, whichever comes first.
- **Followers share the leader's result**, success or upstream error (already redacted, for the same
  connection and the same request), as Arrow-decoded copies whose `RefID` (error frames included) is set to
  the follower's own query's `RefID`; a success that isn't storable only because
  of its size or a notice is shared the same way and not stored. A response marked
  `Cache-Control: no-store` or `private` goes to **its leader only**: the upstream said it may not be
  shared, so the waiting followers each run their own call (no coalescing for them). Only when the leader's failure was **local to the leader** (its context cancelled
  or its deadline passed) does one follower re-enter the group as the new leader; the others keep
  waiting. So an upstream `503` costs one call, not one per viewer.
- **Panic safety.** Completing the flight (publishing its result or failure to followers) and removing it
  from the group map, releasing its flight slot, happen in a `defer` in `cached` that runs even when the
  closure panics; a panic is recorded as a leader-local failure (one follower is promoted, the others keep
  waiting) and then re-raised so `safeQuery`'s existing recover (`pkg/plugin/datasource.go:189-192`)
  turns it into that query's error (REL-NFR-01). No flight or slot outlives its leader.
- Followers take no RFC 0011 slot or token; only the leader's attempts do. Hits take nothing.
- Only eligible queries coalesce, so alerts never wait behind a dashboard leader.

### 6.7 Interfaces

```go
// pkg/querycache
type Key [32]byte
type ConnID struct{ Org int64; UID string; Settings [32]byte }

type Entry struct {
    Arrow   [][]byte
    Created time.Time
    TTL     time.Duration
}

type Store interface {
    Get(c ConnID, k Key, now time.Time) (Entry, bool)
    Put(c ConnID, k Key, e Entry) (stored bool, outcome string)
    PurgeConnection(c ConnID, now time.Time)
    PurgeAll()
    Sweep(now time.Time)
    Stats() Stats // counts and bytes only
}

type Config struct{ Enabled bool; MaxBytes, MaxEntryBytes int64; MaxTTL time.Duration }
func Load(getenv func(string) string) Config // clamps to hard caps, reports what it clamped

// pkg/plugin
type queryCacheObserver interface{ /* lookups, bypasses, stores, evictions */ } // not the registry's cacheObserver
func (d *Datasource) cached(ctx context.Context, q backend.DataQuery, rec *queryRecord, in cacheInputs, run func(qm queryModel) (backend.DataResponse, runInfo)) backend.DataResponse

type runInfo struct {
    Share       shareMode     // zero value = leaderOnly (fail closed)
    Store       bool          // zero value = false: not stored unless the run says so
    MaxFresh    time.Duration // remaining freshness at response time; zero or less = not stored
    RespondedAt time.Time     // response_time, so resident time is added at store time
    LeaderLocal bool          // the leader's own cancellation, deadline or panic
}
func renderedKey(floor keyFloor, rendered any) Key // *http.Request or sqltemplate.Statement
```

### 6.8 Interaction with other RFCs

| RFC        | Interaction                                                                                                                                                                                                                                                                                          |
| ---------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0001 (#61) | Only a pipeline's final result is cached, keyed on the floor plus every external input (§6.3, multi-request queries); bypassed (`multi_request`) until RFC 0001 is accepted and names its key inputs. Eligible only if every service's auth is on the allow-list and no step is caller-credentialed. |
| 0003 (#66) | Variable queries run through `QueryData` and are cached like any query; they rarely use the time range, so they hit well.                                                                                                                                                                            |
| 0008 (#74) | `oauth2` client credentials join the allow-list (one token per connection, not per user); the token cache stays RFC 0008's.                                                                                                                                                                          |
| 0009 (#78) | Binding envelopes live in `secureJsonData`, so they're in the settings digest; a binding refusal is an error and isn't stored.                                                                                                                                                                       |
| 0010 (#79) | Only a complete paginated result is stored (truncation and page-limit notices are warnings).                                                                                                                                                                                                         |
| 0011 (#80) | Hits and followers take no governor capacity; leaders take it as any call. Refusals and open-breaker answers are errors: shared with current followers, never stored. `FromAlert` bound per §6.4 item 3.                                                                                             |
| 0012 (#82) | Schema browser resources aren't cached; identifier params are in the rendered SQL like any value.                                                                                                                                                                                                    |

## 7. Security considerations

The cache adds a store of upstream answers shared between the users of one connection. Grafana checks
that a user may query the datasource before `QueryData` runs, the request is built only from params and
the connection's own settings and credentials (`runtime.go:154-193`; the SDK's forwarding middlewares are
replaced, `httpclient.go:48-51`), and Grafana-interpolated user variables arrive as params and so change
the rendered request. Every user of a connection without user-scoped credentials can already get exactly
the same bytes from the upstream; the threats are about serving something **other** than that.

| #   | Threat                                                                                                                                                                       | Mitigation                                                                                                                                                                                                                                                          | Requirement                |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------- |
| T1  | User A's data served to user B when the upstream answer depends on the user (forwarded identity, AUTH-FR-07).                                                                | Auth allow-list; user-scoped fails closed; forwarding checked on the built client options; test fails on a new auth type without a decision.                                                                                                                        | SCL-CACHE-04               |
| T2  | Cross-org or cross-connection leak through a key collision.                                                                                                                  | Org, UID, settings digest in the key; injective length-prefixed encoding; SHA-256.                                                                                                                                                                                  | SCL-CACHE-03               |
| T3  | Answer served after a credential rotation or destination change.                                                                                                             | Settings digest over the whole instance settings (top-level `URL`, `User`, basic-auth fields, raw `jsonData`, all secrets, `Updated`); reflection test on the SDK struct.                                                                                           | SCL-CACHE-03               |
| T4  | Admin narrows the host policy, cached answers from a now-denied host keep being served.                                                                                      | The policy is read once per process (`pkg/plugin/datasource.go:38`, `netguard.Load`), so a change needs a restart, which empties the cache. Within the TTL a hit skips the dial-time DNS check; accepted, as the same answer was fetched under the policy in force. | SCL-CACHE-01               |
| T5  | Unreviewed draft output reaches viewers through the cache.                                                                                                                   | Drafts never read or write; published revision in the key.                                                                                                                                                                                                          | SCL-CACHE-05               |
| T6  | Alert rule evaluated on stale data stays `Normal`.                                                                                                                           | `FromAlert` bypasses read and write.                                                                                                                                                                                                                                | SCL-CACHE-05               |
| T7  | A viewer forces uncached calls (inspect flag, forged `FromAlert`).                                                                                                           | `inspect` is never a bypass (RFC 0014 clears it in `QueryData`); forged `FromAlert` bounded as §6.4 item 3 (no more than a fresh param value already costs; RFC 0011 GATE-1 for its own exemptions).                                                                | SCL-CACHE-05               |
| T8  | Memory exhaustion, or one org or connection evicting others (cache-busting with random params, many connections).                                                            | Global, per-org and per-connection byte budgets, fair-share eviction across orgs, entry-count cap, per-entry cap; misses still bounded by RFC 0011 when present.                                                                                                    | SCL-CACHE-06               |
| T9  | Secrets in cached frames, keys or logs.                                                                                                                                      | Entries are the final redacted frames; withheld-secret results not stored; no credential masking in the key, which is an in-memory HMAC; caller-supplied credentials never cached; key, digest, params never logged; `Stats` exposes no `ConnID`.                   | SCL-CACHE-07, SCL-CACHE-12 |
| T10 | Offline guessing of a secret from a leaked settings digest.                                                                                                                  | HMAC with a per-process random key never persisted, logged or returned.                                                                                                                                                                                             | SCL-CACHE-03               |
| T11 | Timing side channel: a viewer learns another viewer ran a query.                                                                                                             | Accepted: the viewer can run the same query on the same connection and get the same data. Documented.                                                                                                                                                               | —                          |
| T12 | Errors or partial answers pinned for the TTL.                                                                                                                                | Only complete, notice-free successes are stored; errors are only shared with current followers.                                                                                                                                                                     | SCL-CACHE-07               |
| T13 | Coalescing amplifies an outage (every follower retries) or leaks a frame between requests.                                                                                   | Followers share the leader's result; only a leader-local failure promotes one follower; followers get decoded copies.                                                                                                                                               | SCL-CACHE-08               |
| T14 | An input that changes the upstream request is missing from the key.                                                                                                          | The key is the rendered request; property test: equal keys ⇒ byte-identical rendered requests.                                                                                                                                                                      | SCL-CACHE-03               |
| T15 | A datasource writer raises TTL beyond what the publisher or admin allowed.                                                                                                   | Connection can only lower (`min`); compiled hard caps.                                                                                                                                                                                                              | SCL-CACHE-02               |
| T16 | Access revoked or narrowed **at the upstream** (Grafana settings unchanged) keeps serving for up to the TTL.                                                                 | Accepted within the TTL (≤ admin cap, default 5 min); documented in the README and the editor copy.                                                                                                                                                                 | SCL-CACHE-13               |
| T17 | A disposed instance's in-flight miss stores after its purge.                                                                                                                 | Instance-owned generation: `Dispose` sets `closed` under its lock before purging; `cached` and `Put` refuse a closed generation however long the call ran (see T27).                                                                                                | SCL-CACHE-11               |
| T18 | A credential rendered from a query param (`Authorization: Bearer ${token}` with `authType: none`) is masked out of the key, so callers with different tokens share an entry. | Key includes every rendered byte unmasked (HMAC, in memory only); queries whose credential positions reference a param aren't cached.                                                                                                                               | SCL-CACHE-03, SCL-CACHE-04 |
| T19 | A pipeline or paginated query keyed on its first request only: a later step or page uses a caller input the first doesn't, so callers share a wrong answer.                  | Multi-request keys include every external input (all params, time range, interval, alignment); bypassed until RFC 0001/0010 name their key inputs.                                                                                                                  | SCL-CACHE-03               |
| T20 | An upstream answer marked `no-store`/`private` is shared with coalesced followers.                                                                                           | Leader only; followers run their own calls.                                                                                                                                                                                                                         | SCL-CACHE-08               |
| T21 | A deleted and recreated manifest restarts at revision 1, so an old incarnation's entry matches.                                                                              | Digest of the published manifest bytes in the floor.                                                                                                                                                                                                                | SCL-CACHE-03               |
| T22 | Org unknown at `configure`, so entries of identical UIDs and settings in different orgs could share.                                                                         | Org from each query's server-set `PluginContext.OrgID`; org `0` bypasses.                                                                                                                                                                                           | SCL-CACHE-03               |
| T23 | The alert signal is lost before the cache decision, so alert evaluations read stale entries.                                                                                 | `requestOrigin` carries `fromAlert` into `cached`; caching refuses to enable without G2 evidence.                                                                                                                                                                   | SCL-CACHE-05               |
| T24 | A caller credential in a custom header (`X-Access-Token: ${token}`) escapes the named-position check.                                                                        | Every param-rendered header fails closed (`caller_header`); query and body values are keyed unmasked, so only same-bytes callers share.                                                                                                                             | SCL-CACHE-04               |
| T25 | Delete and republish of identical bytes reuses the old key.                                                                                                                  | Publication timestamp (later RFC 0007 UID and resource version) in the floor.                                                                                                                                                                                       | SCL-CACHE-03               |
| T26 | A non-editor's inspect details are stored and served to others.                                                                                                              | `cached` clears `inspect` before any eligible run.                                                                                                                                                                                                                  | SCL-CACHE-05               |
| T27 | A disposed instance registers a new miss and stores an orphan; dead-generation records or in-flight groups exhaust shared caps.                                              | Instance-owned generation with an atomic `closed` flag; per-connection and per-org flight quotas and nested entry-count quotas, failing closed to uncached.                                                                                                         | SCL-CACHE-06, SCL-CACHE-11 |
| T28 | Alignment shifts the range of alerts, drafts or other bypassing requests.                                                                                                    | Eligibility before alignment; bypasses use original bounds.                                                                                                                                                                                                         | SCL-CACHE-15               |
| T29 | A `cache` block published during a rolling upgrade breaks connections on older replicas.                                                                                     | App backend refuses `cache` unless the admin enabled `manifest_cache_enabled` after upgrading.                                                                                                                                                                      | SCL-CACHE-10               |
| T30 | Upstream freshness limits (`no-cache`, `max-age`) ignored for up to the TTL.                                                                                                 | Not stored on `no-cache`; TTL capped by `s-maxage`/`max-age`/`Expires`.                                                                                                                                                                                             | SCL-CACHE-07               |
| T31 | A secret echoed into a number, boolean or time cell is stored unredacted.                                                                                                    | Connections with any secret made only of typed-value characters bypass permanently (`typed_secret`, §6.4).                                                                                                                                                          | SCL-CACHE-07               |
| T32 | A forged `FromAlert` forces every call upstream on queries without free params.                                                                                              | G2 extended: Grafana must strip a browser-sent `FromAlert`, else caching can't be enabled.                                                                                                                                                                          | SCL-CACHE-05               |
| T33 | A registry editor tests a published query and is served a stale cached result, so a fix or an upstream change looks broken or working when it isn't.                         | `registry_editor` bypass on every editor run, decided from the Grafana user, whatever route the Test tab uses (§6.4 item 2, D8).                                                                                                                                    | SCL-CACHE-05               |

Nothing here weakens an existing control: every request that reaches the upstream goes through the same
path as today (validation, host policy at dial time, redaction, governor).

## 8. UX

- **Manifest editor** (app page, no connection): the JSON Schema autocompletes `cache.ttl` and
  `cache.align` (phase 3) with descriptions ("Cache successful results for this long, per connection. Used only
  when the Grafana server admin enables query caching; never for alerts or drafts."). The Preview tab
  lists cached queries with their TTL (and alignment, phase 3). Static copy only: the app has no connection to ask
  for the server state.
- **Connection editor** (`src/datasource/components/ConfigEditor.tsx` builds sections with `FieldSet`, lines
  134-229): a `FieldSet label="Caching"` after the `Limits` `FieldSet` (`RequestLimits`), shown only when the manifest declares a
  `cache` block:
  - a `Switch` "Cache query results" in a `Field`; when the server has caching off or the connection is
    user-scoped, it is disabled and the `Field` `description` says why (accessible, not only a banner);
  - "Maximum cache time" as `Input type="number"` with a `suffix` of `s`, whole seconds from 1 to the
    server cap, the manifest's TTL as placeholder, reusing `parseLimit` and `limitError` and the copy
    style of `src/datasource/components/RequestLimits.tsx:14-58` ("Enter a whole number of seconds from 1 to N");
  - "Cache time per query": computed in the browser as `min(manifest ttl, this field)` and capped by the
    server cap and state, which come from a backend `cache-status` resource (labelled "after you save"
    when the form has unsaved changes);
  - one line of copy: "Viewers may see results up to this old, even after access is revoked at the upstream. Alerts always get fresh data."
- **Panels.** No notice on hits (noise). Frame meta gets `stats` entry "Cache age" (unit `s`), which the
  query inspector's Stats tab shows, and `custom.cache: {ageSeconds, ttlSeconds, fromOriginalCall}`. The existing
  `custom.request`/`custom.response` summaries on a hit describe the original call; `custom.cache` says
  so (`"fromOriginalCall": true`).
- **Test tab.** Registry editors' runs are always fresh (the server-side `registry_editor` bypass, §6.4
  item 2); when the query declares `cache.ttl`, a short line "Your runs never use the cache" sits under
  the Run button for them. Other users' published runs may be hits: the Test tab shows "Cached result,
  N s old" from `custom.cache` on a hit, and never claims freshness for them.
- Components: `@grafana/ui` `FieldSet`, `Field`, `Switch`, `Input`; no deprecated `Select` (UI-NFR-06).

## 9. Observability

- Metrics, fixed label sets, no manifest or connection labels (OBS-NFR-01), behind the new
  `queryCacheObserver` interface (the registry's `cacheObserver`, `metrics.go:28-33`, is a different
  thing, as are `entire_registry_cache_*_total`):
  - `entire_query_cache_lookups_total{result}`: `hit`, `miss`, `coalesced`, `bypass`;
  - `entire_query_cache_bypass_total{reason}`: `draft`, `alert`, `user_scoped`,
    `not_allowlisted_auth`, `caller_credential`, `caller_header`, `multi_request`, `no_org`, `closed`, `flight_cap`, `typed_secret`, `propagated_context`, `registry_editor`, `no_ttl`, `connection_off`; `sum(bypass_total) == lookups_total{result="bypass"}`;
  - `entire_query_cache_stores_total{outcome}`: `stored`, `too_large`, `not_cacheable`, `no_store`,
    `share`, `purged`;
  - `entire_query_cache_evictions_total{cause}`: `lru`, `org_share`, `connection_share`, `fair_share`, `expired`,
    `purge`;
  - gauges `entire_query_cache_bytes`, `entire_query_cache_entries`.
- With the admin switch **off**, nothing is registered or emitted.
- `entire_request_duration_seconds` keeps its contract: `observeQuery` measures every non-draft query end
  to end (`metrics.go:92-101`), hits and followers included. It gains one bounded label,
  `cache` (`hit`, `coalesced`, `miss`, `bypass`), so upstream slowness stays visible as
  `cache!="hit"` and hits can't hide it;
  `entire_requests_total` counts every query as today. Draft bypasses carry no manifest label, as
  `observeQuery` already skips drafts (`metrics.go:93`).
- Logs: the per-query line (OBS-FR-01, `pkg/plugin/querylog.go:93-101`) gains `cache` (fixed values) and,
  on hits, `cacheAgeMs`; at `debug`, the 12-char key prefix. One `info` line at start with the effective
  config; `warn` once per clamped value.
- Traces: when OBS-FR-03 spans land, the query span gets `cache.result`.
- The bundled dashboard (OBS-FR-06, when it ships) gets a hit-ratio panel.

## 10. Testing and docs

- **Store** (`pkg/querycache`): per-connection, per-org and global eviction including "one org floods,
  another org's entry survives"; entry and count caps; `Sweep(now)` with an injected clock; a closed
  generation refusing a new miss and a late `Put` (barrier before registration and before store); flight-quota
  exhaustion bypassing without eviction; entry-count-quota exhaustion evicting only the over-quota
  connection's or org's own LRU entries; delete and identical republish missing;
  a viewer's inspect request never storing inspect details; concurrent `Get`/`Put` under `-race`; Arrow round trip of every field type Entire
  emits, a zero-field frame (an empty success), and `custom` holding the request/response summaries
  (`pkg/plugin/exchange.go:210-217`) and notices.
- **Key:** fuzz `decode(encode(x)) == x` for the canonical encoder; property test that equal keys imply
  byte-identical rendered requests (HTTP and SQL); table tests that each floor input changes the key;
  reflection test that every `DataSourceInstanceSettings` field is in the settings digest.
- **Eligibility:** one test per bypass reason; `inspect` from a non-editor is not a bypass; **editor
  published-run regression** (revision 18): with a fresh entry warmed by a viewer, a registry editor's
  published run through `/api/ds/query`, with `inspect: true` and without, and through the `POST inspect`
  route once RFC 0014 lands, each reaches the counting upstream, gets no `custom.cache`, leaves the
  entry unchanged and doesn't join a viewer's in-flight leader; a viewer's identical run is still a hit;
  RTL: the Test tab shows the cache line only to editors and "Cached result" on a viewer's hit; the auth
  allow-list test; `FromAlert` bypasses read and write; forwarding check on the built client options.
- **Integration** (`pkg/mockapi`, a counting handler): ten identical queries → one call; settings save →
  miss; publish → miss; upstream 503 → not stored and shared with current followers only; RFC 0010
  truncated result → not stored; `Cache-Control: no-store` → not stored; 50 concurrent misses → one call
  (a gated `httptest` handler holds the leader until a test hook has counted the followers); a cancelled
  leader promotes exactly one follower.
- **SQL:** the counting test against the PostgreSQL CI container (`pg_stat_statements` delta).
- **Metrics:** label-set test, the bypass sum invariant, nothing registered with the switch off; a log
  test that no key, digest or param value appears.
- **Frontend:** RTL tests for the Caching section states, including "server off" with a mocked
  `cache-status`; e2e for enabled and user-scoped against the provisioned instance.
- **Docs:** README "Caching" section (three opt-ins, what is never cached, staleness within the TTL incl.
  upstream revocation, per-replica caches, relative ranges need `align`, use Grafana's own query caching
  **or** this one, not both, per gate G1); manifest reference for `cache`; admin settings in the
  provisioning docs.

## 11. Alternatives

1. **Rely on Grafana's query caching.** Enterprise/Cloud only (gate G1), can't see drafts, revisions or
   user-scoped auth, so it can't apply Entire's rules. Kept as an admin choice: the docs say to enable
   one of the two.
2. **Cache in the browser.** Doesn't help alerts or many viewers; can't share safely; rejected.
3. **Cache raw HTTP responses (`Cache-Control`-driven).** Doesn't cover SQL, holds pre-redaction bodies
   with echoed secrets, lets the upstream choose TTLs; rejected. `no-store`/`private` is honoured as an
   extra bypass only (D5).
4. **A key listing template inputs** (revision 1). Misses inputs outside `vars` (SQL interval, manifest
   URL parts, pipeline and pagination inputs) and makes nearly every key unique by including inputs a
   query doesn't use; replaced by the rendered-request key.
5. **Per-user cache.** Safe for user-scoped auth but multiplies memory by users; rejected for v1.
6. **Shared cache across replicas.** More hits, but new infrastructure and a network trust boundary for
   result data; non-goal.

## 12. Pros and cons

**Pros:** fewer upstream calls and faster shared dashboards and variables; protects quotas before RFC 0011
has to refuse; one rule for HTTP and SQL; all opt-in with admin control; invalidation by construction.

**Cons:** up to `max_bytes` of memory per replica; stale data within the TTL by design; relative-range
queries hit only with alignment; per-replica caches and coalescing give lower hit rates behind load
balancers; a manifest property older builds refuse.

## 13. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | Done when                             |
| ----- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------- |
| 0     | **Gates**, evidence recorded here: G1 Grafana's own query caching (editions, whether it applies to this app-nested datasource, double-caching advice); G2 `FromAlert` is present on every alert and recording-rule evaluation on the minimum and latest supported Grafana (if not, the missing path gets another signal or caching stays off for it), **and** Grafana strips or overrides a `FromAlert` header a browser sends to `/api/ds/query` (shared with RFC 0011 GATE-1); if either part fails, caching can't be enabled in that build (the admin switch is ignored with a `warn`), because a forged header would force every call upstream on queries with no free parameter; G3 the instance manager recreates the instance on every settings save (SDK `NeedsUpdate` compares `Updated`, `backend/instancemgmt/instance_manager.go:68-69`; correctness doesn't depend on it, memory does). | Evidence in the RFC.                  |
| 1     | `pkg/querycache`, admin config, settings digest, rendered-request key, eligibility, HTTP and SQL wiring, coalescing, frame stats, metrics and logs, and the manifest `cache.ttl` in the schema and both validators, behind the admin switch (default off); unit, fuzz, property and integration tests.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | SCL-CACHE-01…12 Done.                 |
| 2     | Connection Caching section and `cache-status` resource; docs.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | SCL-CACHE-13 Done; RTL and e2e green. |
| 3     | `cache.align` (schema, both validators and editor support; snap the range before rendering) and load-test numbers (SCL-NFR-03) for the default budget and TTL cap.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | SCL-CACHE-14, 15 Done.                |

**Definition of done:** every SCL-CACHE requirement Done with its acceptance test; the README section;
default off; no drop in `pkg/plugin` coverage; the security tests for T1–T17 in CI.

## 14. Dependencies

- None blocking. G5's Test-tab freshness doesn't depend on RFC 0014 (#95): the `registry_editor` bypass
  holds on today's `/api/ds/query` Test tab, on RFC 0014's `POST inspect` route and on its fallback
  (revision 18). Without RFC 0011, coalescing still bounds identical misses; when both land, §6.4 item 3
  and §6.6 apply. RFC 0008's `oauth2` joins the allow-list when it lands.
- AUTH-FR-07 must not ship without the eligibility function marking it user-scoped; its requirement row
  now says so.

## 15. Decisions on the open questions

| #   | Question                                                                     | Decision (stricter on security)                                                                                                                                                                                                                                                                                    |
| --- | ---------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| D1  | Default when the admin enables caching and the connection says nothing?      | Follow the manifest: admin and publisher both opted in; the connection can switch it off. User-scoped connections stay off regardless.                                                                                                                                                                             |
| D2  | Cache alert evaluations?                                                     | Never, read or write.                                                                                                                                                                                                                                                                                              |
| D3  | Cache errors?                                                                | Never stored; shared only with followers of the same in-flight call. A successful empty result is stored like any success.                                                                                                                                                                                         |
| D4  | Viewer "refresh, bypass cache" control?                                      | No: it is a cache-busting lever and TTLs are short by design. `inspect` is never a bypass (revision 15).                                                                                                                                                                                                           |
| D5  | Honour upstream `Cache-Control`?                                             | Yes, only to restrict: `no-store`/`private` → not stored and leader only; `no-cache`, unparseable directives → not stored; `s-maxage`/`max-age`/`Expires` cap the TTL; never to lengthen it. No revalidation in v1.                                                                                                |
| D6  | Time alignment?                                                              | Yes, opt-in per query (`cache.align`, phase 3): the range is snapped before rendering so the bytes sent match the key; never implicit.                                                                                                                                                                             |
| D7  | What do coalesced followers get when the leader fails?                       | The leader's result, unless the failure was the leader's own cancellation or deadline; then one follower becomes leader.                                                                                                                                                                                           |
| D8  | How do registry editors' Test-tab runs stay fresh before and after RFC 0014? | Server-side bypass for every registry editor's run (`registry_editor`, revision 18), not a client `fresh` flag or a rollout dependency on RFC 0014's route: it is decided from the Grafana user, can't be forged by a viewer, and covers the route, its `403`/`503` fallback and today's `/api/ds/query` Test tab. |

## 16. Review log

| #   | Reviewer                                                                                                                                                          | Finding                                                                                                                                                                                                                                                                                                               | Resolution                                                                                                                                                                                                                                                                                                                                                                       |
| --- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (pre-PR)                                                                                                                                       | H1: key listed template inputs; misses SQL interval, manifest URL parts, pipeline and page inputs                                                                                                                                                                                                                     | Key is the rendered request plus a floor (§6.3); property test replaces the accessor test (§10, T14)                                                                                                                                                                                                                                                                             |
| 2   | security-architect                                                                                                                                                | H2: `inspect` is settable by any user, so bypassing on it is a viewer bypass; forged `FromAlert` buys uncached, breaker-exempt calls under RFC 0011                                                                                                                                                                   | `inspect` bypasses only for registry editors; `FromAlert` bound stated with and without RFC 0011, inheriting its GATE-1 (§6.4, T7)                                                                                                                                                                                                                                               |
| 3   | security-architect                                                                                                                                                | M1: settings digest over parsed settings misses top-level `URL`, `User`, basic-auth fields and `jsonData` keys the HTTP client reads                                                                                                                                                                                  | Digest over the whole `DataSourceInstanceSettings`; plugin build in the key floor (#1); SDK-struct reflection test (§6.3.1, T3)                                                                                                                                                                                                                                                  |
| 4   | security-architect; system-design-architect                                                                                                                       | M2 / design 3: followers re-running after a leader's 429/503 is a retry burst                                                                                                                                                                                                                                         | Followers share the leader's result; only leader-local failures promote one follower (§6.6, D7, T13)                                                                                                                                                                                                                                                                             |
| 5   | security-architect                                                                                                                                                | M3: per-connection share alone lets one org with many connections evict other orgs                                                                                                                                                                                                                                    | Nested per-org and per-connection budgets with fair-share eviction; flood test (§6.5, T8)                                                                                                                                                                                                                                                                                        |
| 6   | security-architect; system-design-architect                                                                                                                       | M4 / design 1: relative ranges make every key unique, so UC1 never hits                                                                                                                                                                                                                                               | Time range only in the key when sent; "Where it hits" in §1; UC1 rewritten; `cache.align` brought into v1 phase 3 (D6, SCL-CACHE-15)                                                                                                                                                                                                                                             |
| 7   | security-architect                                                                                                                                                | L1: host policy read once per process, so a policy digest never changes                                                                                                                                                                                                                                               | Removed from the key; T4 reworded (restart empties the cache; hits skip dial-time DNS within the TTL)                                                                                                                                                                                                                                                                            |
| 8   | security-architect                                                                                                                                                | L2: upstream-side revocation keeps serving within the TTL                                                                                                                                                                                                                                                             | Added T16; documented in README and editor copy                                                                                                                                                                                                                                                                                                                                  |
| 9   | security-architect                                                                                                                                                | L3: an in-flight miss stores after purge                                                                                                                                                                                                                                                                              | Purge marker refuses late `Put`s (§6.5, T17)                                                                                                                                                                                                                                                                                                                                     |
| 10  | security-architect                                                                                                                                                | L4: hit must leave `rec.upstream` nil; cached response summary must be marked; `Stats` mustn't expose `ConnID`                                                                                                                                                                                                        | All three (§6.1, §8, §6.5)                                                                                                                                                                                                                                                                                                                                                       |
| 11  | security-architect                                                                                                                                                | L5: forwarding check must use the built client options, server side only                                                                                                                                                                                                                                              | §6.4 item 5                                                                                                                                                                                                                                                                                                                                                                      |
| 12  | system-design-architect                                                                                                                                           | 2: insertion point vague; redaction and meta are inside each kind branch                                                                                                                                                                                                                                              | Lookup after rendering, store the closure's final `DataResponse` (§6.1)                                                                                                                                                                                                                                                                                                          |
| 13  | system-design-architect                                                                                                                                           | 4: followers of a non-storable success would share `*data.Frame`                                                                                                                                                                                                                                                      | Followers always get decoded copies (§6.6)                                                                                                                                                                                                                                                                                                                                       |
| 14  | system-design-architect                                                                                                                                           | 5: multi-replica revision skew and per-replica coalescing unstated                                                                                                                                                                                                                                                    | Non-goals and cons (§4, §12)                                                                                                                                                                                                                                                                                                                                                     |
| 15  | system-design-architect                                                                                                                                           | 6: `Dispose` can't build a `ConnID`                                                                                                                                                                                                                                                                                   | `cacheConn` set in `configure` (§6.3.1)                                                                                                                                                                                                                                                                                                                                          |
| 16  | system-design-architect                                                                                                                                           | 7: §1 cites RFC 0011's metric as if it existed                                                                                                                                                                                                                                                                        | Marked as RFC 0011's, `entire_requests_total` used today (§1)                                                                                                                                                                                                                                                                                                                    |
| 17  | system-design-architect                                                                                                                                           | `MaxDataPoints` read nowhere                                                                                                                                                                                                                                                                                          | Dropped; only what is rendered is in the key                                                                                                                                                                                                                                                                                                                                     |
| 18  | testing-architect                                                                                                                                                 | 1: reflection over unexported `vars` methods can't work                                                                                                                                                                                                                                                               | Moot with the rendered-request key; property test instead                                                                                                                                                                                                                                                                                                                        |
| 19  | testing-architect                                                                                                                                                 | 2: fuzzing can't find SHA-256 collisions                                                                                                                                                                                                                                                                              | Acceptance is `decode(encode(x)) == x` (SCL-CACHE-03)                                                                                                                                                                                                                                                                                                                            |
| 20  | testing-architect                                                                                                                                                 | 3: "switch off, no metric moves" contradicts `off`/`disabled` labels                                                                                                                                                                                                                                                  | With the switch off nothing is registered; labels removed (§9)                                                                                                                                                                                                                                                                                                                   |
| 21  | testing-architect                                                                                                                                                 | 4: injected clock can't drive a ticker; metrics on the default registerer                                                                                                                                                                                                                                             | `Store.Sweep(now)`; registerer injected through `deps` (§6.5)                                                                                                                                                                                                                                                                                                                    |
| 22  | testing-architect                                                                                                                                                 | 5: coalescing test needs a hold point                                                                                                                                                                                                                                                                                 | Gated `httptest` handler and a follower-count hook (§10)                                                                                                                                                                                                                                                                                                                         |
| 23  | testing-architect                                                                                                                                                 | 6: e2e "admin off" needs a second Grafana                                                                                                                                                                                                                                                                             | RTL with a mocked `cache-status`; e2e covers enabled and user-scoped (§10)                                                                                                                                                                                                                                                                                                       |
| 24  | testing-architect                                                                                                                                                 | 7: zero-field frame and `custom` summaries round trip                                                                                                                                                                                                                                                                 | Added (§10)                                                                                                                                                                                                                                                                                                                                                                      |
| 25  | ux-ui-architect                                                                                                                                                   | 1: editor uses `FieldSet`, not `CollapsableSection`                                                                                                                                                                                                                                                                   | `FieldSet label="Caching"` after `RequestLimits` (§8)                                                                                                                                                                                                                                                                                                                            |
| 26  | ux-ui-architect                                                                                                                                                   | 2: duration string doesn't match the other limits                                                                                                                                                                                                                                                                     | Whole seconds, `Input type="number"`, `parseLimit`/`limitError` (§6.2, §8)                                                                                                                                                                                                                                                                                                       |
| 27  | ux-ui-architect                                                                                                                                                   | 3: effective TTL from the saved instance ignores unsaved edits                                                                                                                                                                                                                                                        | Computed in the browser; server cap and state from `cache-status`, labelled "after you save" (§8)                                                                                                                                                                                                                                                                                |
| 28  | ux-ui-architect                                                                                                                                                   | 4: hits only visible in JSON                                                                                                                                                                                                                                                                                          | `meta.stats` "Cache age" for the Stats tab; `hit` dropped; original-call marker (§8)                                                                                                                                                                                                                                                                                             |
| 29  | ux-ui-architect                                                                                                                                                   | 5: disabled switch reason must be accessible; manifest editor has no connection for `cache-status`                                                                                                                                                                                                                    | Reason in the `Field` description; manifest editor uses static copy (§8)                                                                                                                                                                                                                                                                                                         |
| 30  | observability-architect                                                                                                                                           | 1: hits would pull `entire_request_duration_seconds` p95 down                                                                                                                                                                                                                                                         | Hits and followers not observed there (§9)                                                                                                                                                                                                                                                                                                                                       |
| 31  | observability-architect                                                                                                                                           | 2: names clash with `entire_requests_total` and the registry's `cacheObserver`                                                                                                                                                                                                                                        | `entire_query_cache_lookups_total`; `queryCacheObserver` (§9, §6.7)                                                                                                                                                                                                                                                                                                              |
| 32  | observability-architect                                                                                                                                           | 3: double-counted bypasses; incomplete label sets                                                                                                                                                                                                                                                                     | Sum invariant; `no_store`, `share`, `purged`, `not_allowlisted_auth` added (§9)                                                                                                                                                                                                                                                                                                  |
| 33  | observability-architect                                                                                                                                           | 4, 5: log field names; draft bypass labels                                                                                                                                                                                                                                                                            | `cache`, `cacheAgeMs`; drafts carry no manifest label (§9)                                                                                                                                                                                                                                                                                                                       |
| 34  | rfc-consistency-reviewer                                                                                                                                          | 14 consistency items: `cache.ttl` schema needed in phase 1; `align` phase; frame stats phase; key-prefix logging; revocation copy; UI paths and `Limits` label; row 3 wording; `fair_share` eviction cause; followers in duration rule; `fromOriginalCall`; host-policy citation; SCL-FR-04 pointer; G4 vs global LRU | All fixed (revision 3): §13, §8, §9, T4, G4, SCL-CACHE-09/10/12/13, SCL-FR-04                                                                                                                                                                                                                                                                                                    |
| 35  | Codex ([#84 r4999239297](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999239297)), P1 security                                          | Masking credential slots in the key lets callers with different param-rendered `Authorization` tokens share an entry (`request_rules.go` allows `Authorization`; `credentialsOf` always masks it)                                                                                                                     | Confirmed. Key is now an HMAC over the unmasked rendered request (§6.3); new eligibility rule 6 bypasses queries whose credential positions reference a caller param (`caller_credential`); T18; SCL-CACHE-03/04 and the bypass metric updated (revision 4)                                                                                                                      |
| 36  | Codex ([#84 r4999244271](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999244271)), P1 security                                          | Same as row 35 (masked credential slots; also the API-key slot masked whatever the auth type)                                                                                                                                                                                                                         | Already fixed in 6c85f76: nothing is masked, caller-credentialed queries bypass                                                                                                                                                                                                                                                                                                  |
| 37  | Codex ([#84 r4999244276](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999244276)), P1 security                                          | A pipeline keyed on its first step's request returns one caller's result to another whose later steps differ                                                                                                                                                                                                          | Confirmed. Multi-request queries key on every external input; bypass (`multi_request`) until RFC 0001/0010 are accepted and state their key inputs; T19; §6.8 (revision 5)                                                                                                                                                                                                       |
| 38  | Copilot ([#84 issue comment](https://github.com/yesoreyeram/grafana-entire-app/pull/84#issuecomment-7907781887)) 1, 2                                             | Same as rows 35 and 37                                                                                                                                                                                                                                                                                                | Already fixed in 6c85f76 and 5e00e91                                                                                                                                                                                                                                                                                                                                             |
| 39  | Copilot 3, HIGH security                                                                                                                                          | `no-store`/`private` answers shared with followers                                                                                                                                                                                                                                                                    | Leader only; followers run their own calls (§6.6, T20, SCL-CACHE-08)                                                                                                                                                                                                                                                                                                             |
| 40  | Copilot 4, MEDIUM security                                                                                                                                        | Revision numbers restart at 1 after delete and recreate (`pkg/registry/service.go:95-104`)                                                                                                                                                                                                                            | Confirmed; manifest-bytes digest in the floor (§6.3 #4, T21)                                                                                                                                                                                                                                                                                                                     |
| 41  | Copilot 5, MEDIUM security                                                                                                                                        | Purge markers expire with the TTL, not with in-flight calls, and aren't bounded                                                                                                                                                                                                                                       | Generation tokens bounded by in-flight calls (§6.5, T17)                                                                                                                                                                                                                                                                                                                         |
| 42  | Copilot 6, MEDIUM security                                                                                                                                        | `configure` has no org; `ConnID` org unspecified                                                                                                                                                                                                                                                                      | Org from each query's `PluginContext.OrgID`, `no_org` bypass, dispose purges by UID and digest (§6.3.1, T22)                                                                                                                                                                                                                                                                     |
| 43  | Copilot 7, MEDIUM security                                                                                                                                        | `FromAlert` reduced to `allowed` and never reaches the cache decision                                                                                                                                                                                                                                                 | `requestOrigin` carries it; caching refuses to enable without G2 evidence (§6.4 item 3, T23)                                                                                                                                                                                                                                                                                     |
| 44  | Codex ([#84 r4999280679](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999280679)), P2                                                   | The closure returns only a `DataResponse`, and the upstream headers are dropped outside inspect runs, so `no-store`/`private` can't be enforced                                                                                                                                                                       | Confirmed. The closure returns a process-internal `runInfo` (share mode set from `Cache-Control` before the headers are dropped, leader-local failure flag); an unset share mode means leader-only (§6.1, §6.7; revision 7)                                                                                                                                                      |
| 45  | Copilot re-review of 8a75332 ([comment](https://github.com/yesoreyeram/grafana-entire-app/pull/84#issuecomment-7907879454)) 1, HIGH security                      | Caller credentials in unrecognised positions (custom headers, query, body) stay cacheable                                                                                                                                                                                                                             | Every param-rendered header fails closed (`caller_header`); query/body values keyed unmasked so only identical-bytes callers share; README guidance (§6.4 item 7, T24)                                                                                                                                                                                                           |
| 46  | Copilot re-review 2, MEDIUM security                                                                                                                              | Identical delete and republish reuses the key                                                                                                                                                                                                                                                                         | `PublishedAt` of the revision in the floor; RFC 0007 UID/resource version later (§6.3 #4, T25)                                                                                                                                                                                                                                                                                   |
| 47  | Copilot re-review 3, MEDIUM security                                                                                                                              | Non-editor inspect details enter shared metadata (`datasource.go:245-246`)                                                                                                                                                                                                                                            | `cached` clears `inspect` before any eligible run (§6.4 item 2, T26)                                                                                                                                                                                                                                                                                                             |
| 48  | Copilot re-review 4, MEDIUM security                                                                                                                              | A query can register after disposal                                                                                                                                                                                                                                                                                   | Instance-owned generation, `closed` set atomically before purge, checked by `cached` and `Put` (§6.5, T27)                                                                                                                                                                                                                                                                       |
| 49  | Copilot re-review 5, MEDIUM security                                                                                                                              | Generation records and in-flight groups lack fair bounds without RFC 0011                                                                                                                                                                                                                                             | No store-side generation records; flight quotas per connection and org; nested entry-count quotas; exhaustion bypasses (§6.5, T27)                                                                                                                                                                                                                                               |
| 50  | Copilot review of bd9fb2c (review 6437983105): 8 threads (r4999414600, r4999414642, r4999414683, r4999414737, r4999414829, r4999414874, r4999414918, r4999415208) | Same findings as rows 35–49                                                                                                                                                                                                                                                                                           | Already fixed in 6c85f76…3e4b9cd; replied with the fixing commits; r4999414918's multi-response veto combining added in revision 9                                                                                                                                                                                                                                               |
| 51  | Copilot r4999414502, P1 security                                                                                                                                  | Alignment applied before eligibility shifts alert and draft windows                                                                                                                                                                                                                                                   | Eligibility first; bypasses keep original bounds (§6.1 Order, T28, SCL-CACHE-15)                                                                                                                                                                                                                                                                                                 |
| 52  | Copilot r4999414551, P1                                                                                                                                           | Publishing `cache` breaks older replicas; a warning doesn't stop API publishes                                                                                                                                                                                                                                        | Server-enforced admin gate `manifest_cache_enabled` in the app backend (§6.2, T29, SCL-CACHE-10)                                                                                                                                                                                                                                                                                 |
| 53  | Copilot r4999414774, P1                                                                                                                                           | `no-cache` and `max-age`/`s-maxage` ignored                                                                                                                                                                                                                                                                           | Restrict-only handling (§6.1 `runInfo`, §6.4, D5, T30, SCL-CACHE-07)                                                                                                                                                                                                                                                                                                             |
| 54  | Copilot r4999414973, P1 security                                                                                                                                  | Digit-only secrets echoed as numbers pass redaction (AUTH-NFR-08 Todo)                                                                                                                                                                                                                                                | `numeric_secret` bypass until AUTH-NFR-08 is Done (§6.4, T31)                                                                                                                                                                                                                                                                                                                    |
| 55  | Copilot r4999415270, P2                                                                                                                                           | Followers keep the leader's `RefID`                                                                                                                                                                                                                                                                                   | Each follower's frames (errors included) get its own `RefID` (§6.6, SCL-CACHE-08)                                                                                                                                                                                                                                                                                                |
| 56  | Copilot r4999415346, P2                                                                                                                                           | Excluding hits changes the duration histogram's end-to-end meaning                                                                                                                                                                                                                                                    | Reverses row 30: histogram observes every query as today, with a bounded `cache` label (§9, SCL-CACHE-12)                                                                                                                                                                                                                                                                        |
| 57  | Copilot r4999415129, P2 security                                                                                                                                  | Forged `FromAlert` beats the fresh-param argument for fixed queries                                                                                                                                                                                                                                                   | G2 extended to header stripping; caching can't be enabled without it (§13, T32)                                                                                                                                                                                                                                                                                                  |
| 58  | Copilot r4999415052, P2                                                                                                                                           | Isolation test stronger than the eviction rule                                                                                                                                                                                                                                                                        | Acceptance qualified by eviction level (SCL-CACHE-06)                                                                                                                                                                                                                                                                                                                            |
| 59  | Copilot re-review of 0c96ed9 ([comment](https://github.com/yesoreyeram/grafana-entire-app/pull/84#issuecomment-7908192516)) 2, MEDIUM security                    | A `Put` that checks `closed`, releases the lock and inserts later can land after the purge                                                                                                                                                                                                                            | `Put` holds the generation lock through the insertion; lock order generation → store; interleaving test (§6.5)                                                                                                                                                                                                                                                                   |
| 60  | Copilot re-review 1, MEDIUM security                                                                                                                              | Non-editor `inspect` still works on bypass paths                                                                                                                                                                                                                                                                      | Not changed by this RFC: any query may set `inspect` today by design (`pkg/plugin/datasource.go:166-169`, OBS-FR-05, redacted), and a bypass returns that caller's own response exactly as today. The cache only has to keep inspect output out of stored and shared results, which §6.4 item 2 does. Restricting inspect itself is a separate decision; left open for the owner |
| 61  | Codex ([#84 r4999459265](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999459265)), P2                                                   | The `Expires` branch ignored the response's age, so an aged, already-stale answer could be stored                                                                                                                                                                                                                     | `maxFresh` is the freshness lifetime minus the current age in every branch; stale answers aren't stored, with a test (§6.1, SCL-CACHE-07; revision 11)                                                                                                                                                                                                                           |
| 62  | Copilot ([#84 r4999489695](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999489695)), P2 security                                        | Clearing `Inspect` on the copy in `cacheInputs` doesn't reach the closure, which reads the caller's captured model (`datasource.go:245`)                                                                                                                                                                              | The closure takes the sanitised `queryModel` as its parameter and reads only that (§6.1, §6.4 item 2, §6.7); regression: an inspect miss followed by a normal hit carries no inspect details                                                                                                                                                                                     |
| 63  | Copilot ([#84 r4999489774](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999489774)), P2                                                 | Tests require entry-count exhaustion to bypass without eviction, contradicting §6.5                                                                                                                                                                                                                                   | Only flight-quota exhaustion bypasses; entry-count quotas evict the over-quota connection's or org's own entries (§10, SCL-CACHE-06)                                                                                                                                                                                                                                             |
| 64  | Copilot re-review of 80383a3 ([comment](https://github.com/yesoreyeram/grafana-entire-app/pull/84#issuecomment-7908475352)) 1, HIGH security                      | Numeric-secret bypass misses signed, decimal and exponent secrets (`runtime.go:318-336`, `framesecrets.go:76-80`)                                                                                                                                                                                                     | Any secret that parses as a JSON number bypasses until AUTH-NFR-08 (§6.4, T31, SCL-CACHE-07)                                                                                                                                                                                                                                                                                     |
| 65  | Copilot re-review 2, MEDIUM security                                                                                                                              | `no-cache` answers still shared with current followers                                                                                                                                                                                                                                                                | `no-cache` and unparseable directives are leader-only as well as unstored (§6.1, D5)                                                                                                                                                                                                                                                                                             |
| 66  | Copilot re-review 3, MEDIUM                                                                                                                                       | Current age omitted response delay                                                                                                                                                                                                                                                                                    | Full RFC 9111 §4.2.3 corrected age with request and response times (§6.1, SCL-CACHE-07)                                                                                                                                                                                                                                                                                          |
| 67  | Copilot re-review 4, MEDIUM                                                                                                                                       | A late `flight_cap` bypass would send aligned bounds                                                                                                                                                                                                                                                                  | Provisional flight slot reserved before alignment; `flight_cap` decided before rendering (§6.5)                                                                                                                                                                                                                                                                                  |
| 68  | Copilot re-review 5, MEDIUM                                                                                                                                       | A panicking leader strands its flight and quota                                                                                                                                                                                                                                                                       | Completion, removal and slot release in a `defer`; panic is leader-local and re-raised to `safeQuery` (§6.6)                                                                                                                                                                                                                                                                     |
| 69  | Copilot ([#84 r4999569868](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999569868)), P2                                                 | §6.7's `runInfo` lacked the `store` veto and `maxFresh` from §6.1                                                                                                                                                                                                                                                     | `runInfo` has `Share`, `Store`, `MaxFresh`, `RespondedAt`, `LeaderLocal`; every zero value fails closed (§6.7)                                                                                                                                                                                                                                                                   |
| 70  | Copilot r4999569805 and r4999569729 (review of 80383a3)                                                                                                           | Signed/decimal numeric secrets; response delay in the age                                                                                                                                                                                                                                                             | Already fixed in 235e6e0 (rows 64, 66)                                                                                                                                                                                                                                                                                                                                           |
| 71  | Copilot ([r4999659555](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999659555), security)                                               | The tracing middleware injects propagated `baggage`/`tracestate` after the eligibility check, so identity-bearing context could differ under one key                                                                                                                                                                  | Eligible runs inject into a scratch carrier first; any key other than `traceparent` makes the run a bypass (`propagated_context`); two-context regression (§6.4 item 5, SCL-CACHE-04) — revision 15                                                                                                                                                                              |
| 72  | Copilot ([r4999659609](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999659609), security)                                               | A timestamp-shaped secret mapped into a `time` field passes the numeric guard and `frameRedactor` skips time cells                                                                                                                                                                                                    | `time_secret` bypass for any secret that parses under `timeparse.go`'s layouts until time-cell redaction exists; regression (§6.4, SCL-CACHE-07) — revision 15                                                                                                                                                                                                                   |
| 73  | Copilot ([r4999659651](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999659651), correctness)                                            | `max-age=0, must-revalidate` only vetoed storage; followers still got an answer that needed revalidation                                                                                                                                                                                                              | Exhausted freshness with `must-revalidate`, `proxy-revalidate`, `s-maxage` or a zero lifetime makes the run `leaderOnly`; concurrent-miss acceptance (§6.2, SCL-CACHE-08) — revision 15                                                                                                                                                                                          |
| 74  | Copilot ([r4999659720](https://github.com/yesoreyeram/grafana-entire-app/pull/84#discussion_r4999659720), correctness)                                            | SQL and header-less HTTP runs had no defined `store`/`maxFresh`, so they could never be stored                                                                                                                                                                                                                        | SQL success: `shared`, stored, `maxFresh` = effective TTL; header-less HTTP: stored, effective TTL minus current age; acceptance for both (§6.2, SCL-CACHE-07) — revision 15                                                                                                                                                                                                     |
| 75  | RFC 0014 cross-check (PR comments on #84, 2026-12-22)                                                                                                             | RFC 0014 revision 14 clears `inspect` for every `QueryData` caller; the `drafts.allowed` bypass for editors' inspect runs is obsolete                                                                                                                                                                                 | `inspect` is never a bypass; no authorization check for it (§6.4 item 2, SCL-CACHE-05) — revision 15                                                                                                                                                                                                                                                                             |
| 76  | Copilot (HIGH security, PR comment on acdf8d8, item 1)                                                                                                            | The numeric and time shape guards miss secrets contained in a typed value (`2025-01` inside a timestamp) and boolean secrets (`true`)                                                                                                                                                                                 | Replaced by one alphabet rule: a secret made only of characters a number, boolean or time value can render bypasses (`typed_secret`); regressions for `123`, `-1.5e3`, `true`, `2025-01` (§6.4, T31, SCL-CACHE-07) — revision 16                                                                                                                                                 |
| 77  | Copilot (HIGH security, same comment, item 2)                                                                                                                     | `numeric_secret` would retire when AUTH-NFR-08 is Done, which covers only digit-only secrets in number fields                                                                                                                                                                                                         | The `typed_secret` rule is permanent; no retirement condition — revision 16                                                                                                                                                                                                                                                                                                      |
| 78  | Copilot (MEDIUM security, same comment, item 3)                                                                                                                   | A fresh `Vary: *` response could be stored and shared without revalidation                                                                                                                                                                                                                                            | `Vary: *` is leader-only and unstored (§6.2 `runInfo`, SCL-CACHE-07); hit and concurrent-miss tests — revision 16                                                                                                                                                                                                                                                                |
| 79  | Copilot (LOW, same comment, item 4)                                                                                                                               | The bypass counter's reasons missed `time_secret` and `propagated_context` and kept the obsolete `inspect`                                                                                                                                                                                                            | Reasons are now `typed_secret` and `propagated_context`, `inspect` removed, and the stale inspect statements in §5, T7 and D4 corrected — revision 16                                                                                                                                                                                                                            |
| 80  | Copilot (MEDIUM security, PR comment on ea1f4b7, item 1)                                                                                                          | `doJSON` keeps only the final response's headers, so a redirect hop's `no-store` or `Vary: *` is lost and the final answer is stored and shared                                                                                                                                                                       | Any followed redirect makes the run leader-only and unstored; hit and concurrent-follower tests (§6.2, SCL-CACHE-07) — revision 17                                                                                                                                                                                                                                               |
| 81  | Copilot (MEDIUM security, same comment, item 2)                                                                                                                   | The unkeyed per-span `traceparent` defeats `Vary: traceparent`                                                                                                                                                                                                                                                        | Any `Vary` header makes the run leader-only and unstored; distinct-context hit and follower tests — revision 17                                                                                                                                                                                                                                                                  |
| 82  | Copilot (LOW, same comment, item 3)                                                                                                                               | The alignment rule still listed `inspect` as a bypass                                                                                                                                                                                                                                                                 | Removed — revision 17                                                                                                                                                                                                                                                                                                                                                            |
| 83  | Copilot (MEDIUM, [PR comment on 59aed3d](https://github.com/yesoreyeram/grafana-entire-app/pull/84#issuecomment-8001391622))                                      | Published Test-tab runs go to `/api/ds/query` with `draft: false`, `inspect: true` (`TestTab.tsx:102-118`); `inspect` is cleared and isn't a bypass, so a warmed entry is served despite G5 and §8's freshness promise; RFC 0014's route is still a proposal                                                          | Confirmed on `mvp`. Every registry editor's run bypasses server-side (`registry_editor`, from `requestOrigin.drafts`); no dependency on RFC 0014, and its fallback is covered too; §8 claims freshness only for editors; editor published-run regression (§5, §6.4, §8, §10, §14, T33, D8, SCL-CACHE-05) — revision 18                                                           |
