# RFC 0011: Upstream call governor (concurrency, rate limits, bounded retries, circuit breaker)

| Field          | Value                                                                                                                                                                                                                                         |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Accepted (2026-12-23), merged in #80 as `6ab6470`                                                                                                                                                                                             |
| Approvals      | See [Acceptance record](#acceptance-record)                                                                                                                                                                                                   |
| Epic           | #99                                                                                                                                                                                                                                           |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                                             |
| Created        | 2026-12-21                                                                                                                                                                                                                                    |
| Area           | reliability, scalability, http, sql, security, observability, ui                                                                                                                                                                              |
| Requirements   | [reliability.md](../requirements/reliability.md) `REL-GOV-01`…`REL-GOV-16`, all `Todo`; refines HTTP-FR-07, SCL-FR-03, REL-FR-03, HTTP-NFR-04 and REL-FR-04                                                                                   |
| Related        | REL-FR-01, REL-FR-05, REL-NFR-01, REL-NFR-03, SQL-NFR-03, HTTP-NFR-01, SEC-FR-01, SEC-FR-07, SEC-FR-09, AUD-FR-04, OBS-FR-02/03/04/06, OBS-NFR-01, SCL-NFR-03; RFC 0001 (#61), RFC 0004 (#69), RFC 0008 (#74), RFC 0009 (#78), RFC 0010 (#79) |
| Decision owner | Repository owner; merging delegated on 2026-12-23                                                                                                                                                                                             |

## Acceptance record

### Approvals

| Reviewer                                                                            | On                    | Outcome                                                                                  |
| ----------------------------------------------------------------------------------- | --------------------- | ---------------------------------------------------------------------------------------- |
| Persona: security-architect                                                         | revision 1            | Approve with changes; 13 findings folded in (rows 1–13)                                  |
| Persona: system-design-architect, with the observability, testing and UX checklists | revision 1            | Findings folded in (rows 14–24)                                                          |
| Persona: rfc-consistency-reviewer                                                   | revision 1            | Findings fixed (row 26)                                                                  |
| Codex                                                                               | `7ed8c4b`             | No findings                                                                              |
| Copilot                                                                             | `7ed8c4b`, 2026-12-21 | No further findings                                                                      |
| CI                                                                                  | `7ed8c4b`             | Green                                                                                    |
| Owner                                                                               | 2026-12-23            | Delegated: "You can merge RFCs on your own like any other PR once the validations done." |

The separate Codex security review was requested but never started; the Codex review of the head covers it.

### Key decisions changed in review

- The alert reserve applies at **every** gate (connection, destination, process), not only the connection (row 27).
- State registry simplified: tombstones and markers were removed after five rounds; only an over-share org's own idle entries may be evicted (rows 85–87, Q8).
- Buckets and destination limits ship in observe mode for one release (row 23, Q7).
- Retries and transport replays are bounded separately; the last permitted send uses a single-use transport (rows 67–73).
- One deadline per query starts before admission and token waits (row 88).

### Revisit during implementation

- Phase 0 gates **GATE-1 to GATE-3** are open: prove them before the code that relies on them, and record the evidence in §13. RFC 0003 §2.1 already shows that a client can set `FromAlert` itself, so expect the §6.3 fallback for GATE-1.
- R1: limits are per replica.
- R4: HTTP/2 may re-send provably unprocessed streams, charged after the fact and only down to the bucket's floor.
- R5: slots and queues are enforced from the first release; watch connections that run more than 8 calls at once.
- R6: an over-share org can lose idle state. Recheck the table size with real data.
- Q3: a breaker per path is a later option. Q7: switch the buckets to `enforce` in phase 2.
- References to RFC 0001 reservations wait: RFC 0001 is dismissed. RFC 0010 must use this bucket.

## 1. Summary

Every Entire connection talks to someone else's API or database, and today nothing stands between
Grafana's load and that upstream. `QueryData` runs a request's queries one after another
(`pkg/plugin/datasource.go:177-186`), every query sends exactly one attempt through `doJSON`
(`datasource.go:253`), a `429` or `503` fails the panel at once, and a dead upstream is hammered at the
full rate of every dashboard refresh and alert evaluation until each call times out (30 s default,
HTTP-NFR-01). Five requirements already ask for the fix (HTTP-FR-07, SCL-FR-03, REL-FR-03, HTTP-NFR-04,
REL-FR-04), two open RFCs depend on them (RFC 0001 §5.5 and RFC 0010 §6.5 each define their own
per-connection bucket in the meantime), and none has a design.

This RFC adds one **upstream call governor**: a single place every outbound attempt passes through
(queries, health checks, pages, pipeline calls, OAuth2 token fetches, retries and redirect hops). It
holds:

1. **Per-request concurrency** (HTTP-FR-07): the queries of one `QueryData` request run in parallel, at
   most 4 at a time.
2. **Per-connection concurrency** (SCL-FR-03): at most 8 attempts in flight per connection and replica,
   with bounded wait queues and **a reserved share of slots and tokens for alert evaluation**, so
   dashboards can't starve alert rules.
3. **One per-connection token bucket** of attempts per minute (default 600, admin hard cap 6 000) that
   RFC 0001 and RFC 0010 adopt instead of their own, plus **aggregate limits per destination** and
   **process-wide caps**, so creating more connections to one upstream doesn't multiply the load.
4. **Bounded retries** (REL-FR-03, HTTP-NFR-04): idempotent requests only, on 429/502/503/504 and
   failures before the request was written, at most 2, full-jitter backoff, `Retry-After` honoured up to
   a cap, a **retry budget** of 10 % of attempts, all inside **one deadline per logical call**.
5. **A circuit breaker** (REL-FR-04): after repeated upstream failures interactive queries fail fast for
   a cool-down instead of tying up goroutines and the upstream; alert evaluation is never refused by it.

Limits are set by three parties, and the effective value is always the **minimum**: the server admin's
hard caps (`grafana.ini`), the connection's settings, and the manifest's declared upstream limits.

## 2. Glossary

| Term           | Meaning                                                                                                                                                  |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Logical call   | One governed call (a query, health check or token request) to the upstream, including its retries and redirect hops, bounded by one deadline.            |
| Attempt        | One outbound HTTP request (each redirect hop and each retry included), one SQL statement execution or ping, or one OAuth2 token request.                 |
| Governor       | The object every attempt asks for permission: slot, bucket token, breaker state, retry budget. One per connection, plus one per destination (aggregate). |
| Destination    | The canonical upstream an attempt reaches: the request URL's origin for HTTP, `<driver>://<host>:<port>` for SQL (RFC 0009's `sqlTarget` form).          |
| Slot           | A unit of the per-connection concurrency semaphore, held for the duration of one attempt (not during backoff).                                           |
| Alert class    | Attempts of queries that the gate-verified alerting signal marks (§6.3); the other classes are interactive and draft.                                    |
| Retry budget   | A per-connection allowance: each first attempt deposits 0.1 retry token, each retry withdraws 1.                                                         |
| Upstream fault | An outcome that counts against the breaker (§6.5). Never a refusal that didn't reach the upstream, never a 4xx other than 429, never a cancel.           |

## 3. Motivation

### 3.1 What happens today

- **Serial queries.** A panel with five Entire queries waits for the sum of their latencies, not the
  maximum, because `QueryData` loops over `req.Queries` (`datasource.go:182-184`).
- **No upstream protection.** Nothing limits how many requests one connection sends. Grafana runs
  panels in parallel and alert rules on their own schedule, so a busy dashboard and an alert group with
  a 10 s interval can together exceed a vendor's rate limit and get the organisation's token throttled
  or blocked.
- **No retries.** A transient `503` or a connection reset during a vendor deploy fails the panel and,
  worse, an alert evaluation, which then goes to its error state and pages someone for nothing.
- **No fail-fast.** When the upstream is down every attempt waits for its full timeout; goroutines and
  sockets pile up for nothing.
- **SQL** has a pool cap (`MaxOpenConns = 10`, `pkg/sqlrun/sqlrun.go:31`) that bounds connections but
  not queueing: waiters block on `database/sql`'s pool with no bound and no alert priority.
- **No call deadline.** `pkg/plugin` sets no context deadline (`runCancellable`, `cancel.go:53`, only
  checks cancellation); the only bound is the per-attempt `http.Client` timeout (`httpclient.go`) and the
  SQL statement timeout inside `sqlrun`. Retries need a deadline for the whole call first.

### 3.2 Why now

RFC 0001 (composite pipelines) and RFC 0010 (pagination) multiply calls per query by up to 100 and
1 000. Both define a private per-connection bucket "until SCL-FR-03 lands" and reference retries "when
HTTP-NFR-04 lands". Designing the shared governor now keeps one bucket, one retry rule and one set of
metrics instead of three that drift. RFC 0004's review also raised "multiple users can starve alert
fetches" (#69, thread r4997390788): an alert share is the general fix.

## 4. Goals and non-goals

**Goals**

- G1. Every outbound attempt passes the governor (no bypass path), checked by a lint test (§6.1).
- G2. Dashboards get faster (parallel refs) without raising peak load beyond the limits.
- G3. Alert evaluation keeps working when dashboards saturate a connection or trip its breaker.
- G4. Transient upstream failures are absorbed without retry storms.
- G5. A dead upstream costs bounded probes, not one timeout per refresh.
- G6. Nothing weakens an existing control: retries go through the same send-site checks, host policy
  and redirect policy as first attempts.
- G7. Bounded memory, goroutines and time whatever the load, the number of connections or the
  upstream's behaviour.

**Non-goals**

- Response caching (SCL-FR-04): separate design with its own per-user data-exposure questions.
- Cluster-wide limits shared between replicas: replicas share no state (REL-NFR-03); limits are per
  replica and the docs say N replicas allow N × the limit. A shared store would need RFC 0007's App
  Platform store or an external cache.
- Adaptive concurrency (AIMD, gradient limiters): fixed limits first; revisit with load-test data
  (SCL-NFR-03).
- Retrying non-idempotent requests by default, or retrying SQL statements (§6.4).
- Per-user or per-dashboard quotas.

## 5. Use cases

| #   | Actor            | Scenario                                                                                                                                                                                                                                  |
| --- | ---------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| U1  | Dashboard viewer | A panel with 4 queries on one connection returns in the time of the slowest one, not their sum.                                                                                                                                           |
| U2  | Manifest author  | The vendor allows 300 calls/min; the manifest declares `upstream.limits.callsPerMinute: 300`, so no connection of that manifest sends more per replica.                                                                                   |
| U3  | Alerting         | A dashboard with 40 panels saturates a connection; the alert rule on the same connection still gets a slot and a token from the alert share and evaluates on time.                                                                        |
| U4  | Dashboard viewer | The vendor deploys (on a connection that has already served traffic) and returns `503` with `Retry-After: 2` for a few seconds; the panel waits ~2 s, retries once and renders. An alert evaluation in that window succeeds.              |
| U5  | Operator         | The vendor is down; once the breaker opens, panels fail at once with "paused after repeated upstream failures" and each replica sends one probe per cool-down (30 s rising to 5 min); alert rules still run, bounded by slots and tokens. |
| U6  | Server admin     | Sets `GF_PLUGIN_MAX_CALLS_PER_MINUTE=1200` so no connection editor can configure more.                                                                                                                                                    |
| U7  | Connection admin | Lowers a connection's concurrency to 2 for a fragile internal API, in the connection's "Limits" section.                                                                                                                                  |
| U8  | Manifest author  | A `POST /search` query is read-only; the author declares `retry: { idempotent: true }` on it so it is retried like a `GET`; the publish review flags the change.                                                                          |
| U9  | Connection admin | Fixes a wrong base URL on a paused connection; Save & test probes the new destination at once instead of waiting out the cool-down.                                                                                                       |

## 6. Proposal

### 6.1 Where the governor sits

A new package `pkg/governor` owns the state; `pkg/plugin` calls it where operations start. The
**governed unit** is an _attempt_ (§2): one HTTP request or redirect hop, one OAuth2 token request, or
one **SQL operation** (one `sqlrun.(*DB).Query` or `Check` call, whatever statements, pings and session
setup it runs inside; revision 4).

- **HTTP:** `doJSON` (`pkg/plugin/response.go`) is the only upstream send site (queries at
  `datasource.go:253`, health check at `datasource.go:334`; RFC 0009 makes it the binding-check site
  too). It becomes `d.send(ctx, req, policy)`, which calls `Gov.Do` (§6.7): admission (§6.3),
  `client.Do`, **bounded body read or drain and `Close`**, classification, release, maybe retry. The
  attempt's permits and its deadline are held until the body has been read (at most the response limit)
  or drained (at most 64 KiB) and closed, so slow bodies and their sockets stay inside the in-flight caps
  (revision 4).
- **OAuth2 token requests** (RFC 0008) are a **separate governed operation** that completes **before**
  the API attempt takes any permit: `d.send` first obtains a token (cached, or fetched through its own
  `Gov.Do` call against the token endpoint's destination), then admits the API attempt. The shared fetch
  keeps RFC 0008's own bounded deadline (§6.4–§6.5 there), independent of any caller: each waiter waits
  under its **own** call deadline and stops waiting when that expires or it is cancelled, while the
  fetch continues for the remaining waiters until its own deadline (revision 5). An alert that joins just
  before the initiating dashboard times out keeps waiting and gets the token. Nothing holds an API slot while waiting for a token, so `concurrency: 1` can't deadlock.
  The shared refresh (RFC 0008's single flight) runs with the **highest class among its waiters**: when a
  verified alert joins a refresh that is still waiting for admission, its queue entry is promoted to the
  alert queue (§6.3), so an alert never waits behind dashboards for a shared token.
- **Redirect hops** are attempts on their **actual target**. `redirectPolicy` (`redirect.go`) calls
  `Gov.AdmitHop` (§6.7) for each hop it allows: the target destination's breaker, a token from the
  connection bucket and from the target's destination bucket, and, when the target is a destination the
  attempt doesn't already hold, a slot of its aggregate concurrency, each keeping the alert reserve.
  Admission is **non-blocking and all-or-nothing** (no wait inside `CheckRedirect`; a partial admission is
  rolled back), so it can't deadlock on conflicting destination permits. A refused hop fails with
  `budget=rate`, `budget=destination` or the breaker refusal, none of which is a fault. The hop's outcome
  (fault or success) is recorded against the target destination's breaker; the connection breaker
  records the final response. Hop permits are released with the attempt's. A retry after a redirected
  attempt starts again from a clone of the **original** request (URL, headers, body bytes), never from
  `resp.Request` (RFC 0010 §6.6's per-hop rule, made general).
- **SQL:** the exported `sqlrun.(*DB).Query` (`pkg/sqlrun/query.go:32`) and `Check`
  (`pkg/sqlrun/health.go`) are the governed entry points; `sqlQuery` (`pkg/plugin/sql.go:81`) and the SQL
  health path call them through `Gov.Do`, one attempt and one token each. The statements, pings and
  session setup inside them (`db.Conn`, `BeginTx`, `QueryRowContext`, `PingContext`) are part of that
  one operation and take no nested permit. SQL slots are capped at `MaxOpenConns` (10), so the
  governor's queues, not `database/sql`'s unbounded pool queue, do the waiting.
- **Bypass lint test** (G1, REL-GOV-12), **type-aware** (`go/packages` with type information, not name
  matching): it fails if any code in `pkg/` calls a method of `*http.Client` (`Do`, `Get`, `Post`,
  `PostForm`, `Head`), the package-level `http.Get`/`Post`/`PostForm`/`Head`, uses `http.DefaultClient`,
  calls `RoundTrip` on any `http.RoundTripper`, or calls `doJSON`, `sqlrun.(*DB).Query` or
  `sqlrun.(*DB).Check`, outside an explicit allow-list of **functions**: the governed helpers
  (`d.send`, the token fetcher, the SQL wrappers), the transport decorators that forward a call already
  admitted (the `netguard` dialer wrapper, the tracing and redaction middlewares in `httpclient.go`), and
  the calls that reach Grafana itself, not an upstream (`pkg/plugin/registry.go`,
  `pkg/registry/grafana.go`). Inside `pkg/sqlrun`, statement-executing calls are allowed only in
  functions reachable from `Query` and `Check` (the private session helpers included). Positive and
  negative fixtures (a planted `client.Get`, a planted `http.PostForm`, a decorator) keep the lint honest.

**State lives outside the instance.** The SDK's instance manager disposes and recreates the instance on
every settings save; per-instance state would double in-flight counts during a save and let a writer
reset a drained bucket by saving. State is therefore kept in a **process-wide registry**:

- one entry per connection, keyed by `(orgID, datasourceUID)`: the resizable slot semaphore and its
  queues, the bucket, the retry budget, the per-connection breaker and a hash of the upstream-affecting
  settings (base URL, auth type, TLS, proxy, SQL target and the RFC 0009 binding digests when present);
- one entry per destination, keyed by `(orgID, destination)`: an aggregate bucket, an aggregate slot
  count, an aggregate **retry budget** and an aggregate breaker shared by every connection that reaches
  it (REL-GOV-15);
- process-wide caps on total in-flight attempts (default 256, `GF_PLUGIN_MAX_INFLIGHT`) and total
  waiters (default 1 024), the waiter cap counting **every** wait of a query, the outer pipeline and
  pagination waits included (§6.3).

Every gate (query admission, connection slots and bucket, destination slots and bucket, process
in-flight and waiter caps) keeps the same **alert reserve** of 25 % for alert-class attempts, so
saturating any gate with interactive traffic, from one connection or many, can't starve alerts.

Limits are re-read from the new settings when an instance is created: a lower limit applies to the
next acquisition (the semaphore is a counter under a mutex, not a fixed-size `x/sync/semaphore`;
in-flight attempts finish). A **new** connection entry starts with its bucket at the alert reserve plus one reservation chunk,
`25 % + max(1, floor(capacity/10))` of capacity (revision 9: so the first `Reserve` on a fresh governor
succeeds), and **no** retry tokens (revision 4), so deleting and recreating a connection hands out no
fresh budget; retries also need the destination's retry budget, which connection churn can't refill
(§6.4). The per-connection breaker **resets** when the upstream-affecting hash changes, so an admin who
fixes a URL or credential isn't locked out (U9); the destination breaker doesn't.

**Registry bounds** (revision 11, replacing revisions 6–10's tombstones and markers: each round of review
found another way for bounded storage and lossless eviction to contradict each other, so the design
now states exactly what can be lost, by whom, and accepts it).

- **Capacity.** At most 10 000 connection and 10 000 destination entries per process. Only entries that
  are **in use** (with holders or waiters) are pinned, and those are bounded by the process caps (256
  in flight plus 1 024 waiters, far below the table size).
- **State recovers with time.** Buckets refill from their floor (`−capacity`) to a new entry's level
  within 85 s; the fault window (consecutive faults included, §6.5) empties within 30 s of the last
  fault; retry budgets are never negative, so never below a new entry's zero; an open breaker passes to
  half-open after its cool-down (at most 5 min) and needs a probe to close.
- **Fair share** (revision 12). Each org's fair share is `floor(capacity / number of orgs holding
entries)`, counting an arriving org, with **no minimum**, and no org may hold more than half of the
  table. Shares therefore sum to at most the capacity: when a full table meets a new org, at least one
  org holds more than its share **as recomputed with the newcomer** (ten orgs at 1 000 each become
  candidates once an eleventh arrives and the share drops to 909). The guarantees are stated against
  that recomputed share: an org at or below it is never evicted, and an arriving org is always admitted
  to the connection table.
- **Overflow for pinned entries** (revision 13). Pinned entries can't be evicted, so an over-share org
  whose surplus is all in use could leave no eligible victim while every idle entry belongs to orgs at
  or below their share. The table therefore has an **overflow allowance** equal to the process in-use
  bound (1 280 entries): when no idle entry of an over-share org exists, the new entry is placed in the
  overflow. **Draining the overflow** (revision 14): while the table is above its nominal 10 000, every
  insertion evicts one extra eligible entry (an idle entry of an over-share org) when one exists, and a
  sweep every 10 s evicts eligible entries until the table is back at nominal size, so the overflow
  drains as soon as the pinned surplus becomes idle. The nominal capacity is 10 000; the **hard cap** is
  11 280 connection entries, the memory bound. An arriving org is always admitted and no org at or
  below its share is evicted. Tests: one org holding 1 279 pinned entries, nineteen orgs at 459 idle
  entries each, and a 21st org arriving; one org with 200 pinned entries and 100 orgs at 98 idle each,
  and a 102nd arriving; and the table back at 10 000 within one sweep after the pins are released.
- **Atomic admission** (revision 14). Creating an entry is one critical section under the table's
  mutex: recompute the shares with the arriving org, choose the victim or an overflow slot, evict, and
  insert. Lookups of existing entries don't take that mutex (a concurrent map, read-mostly), so only
  creation is serialised, and creation is rare. Concurrent arrivals therefore can't all see the same
  share or the same free slot. Test: 1 000 goroutines creating entries for 50 new orgs against a full
  table never exceed 11 280 entries and never evict an org at or below its recomputed share (`-race`).
- **Connection-table eviction, cheapest first.** When the connection table is full, the governor evicts
  an idle connection entry (no holders or waiters) from the **org holding the most entries above its
  share**, preferring an entry whose state equals a new entry's (nothing is lost), then the least
  recently used one. A re-created connection entry starts as a **new** entry: closed breaker, a new
  entry's bucket and no retry tokens.
- **Destination entries keep their rate state** (revision 12). The destination bucket is what enforces
  the aggregate upstream limit, so it is never reset by eviction. A destination entry is evictable only
  when its **bucket has recovered** to a new entry's level (at most 85 s after its last debit); its
  breaker and window may be lost (R6). When the destination table is full and no such victim exists in
  an over-share org, a new destination entry waits for one inside the call deadline (a bucket recovers within
  85 s of its last debit) and, if none appears in time, fails with `budget=destination` (429), so churn can delay admission to a new destination but never amplify
  the rate to an existing one. A test repeatedly forces a destination out and checks its aggregate rate
  is never exceeded.
- **Accepted loss** (R6). An org above its share can lose, under pressure, the unrecovered state of its
  own idle **connection** entries (a key can come back with a closed breaker before its cool-down ended,
  reopening after at most 10 faulted attempts, or with a new entry's bucket) and the breaker and window
  of its own idle destination entries. Destination buckets, the destination's limits and the process
  caps still apply, and new connection entries start with no retry tokens, so the loss never raises the
  aggregate rate to any upstream and falls only on the org causing the pressure.

### 6.2 Limits and who sets them

| Limit                                          | Default                                        | Admin hard cap (env, from `grafana.ini` `[plugin.yesoreyeram-entire-datasource]`)     | Connection (`jsonData.limits`) | Manifest (`upstream.limits`) |
| ---------------------------------------------- | ---------------------------------------------- | ------------------------------------------------------------------------------------- | ------------------------------ | ---------------------------- |
| `requestConcurrency` (workers per `QueryData`) | 4                                              | `GF_PLUGIN_MAX_REQUEST_CONCURRENCY`, default 8                                        | —                              | —                            |
| `concurrency` (slots per connection)           | 8 (SQL: ≤ `MaxOpenConns`)                      | `GF_PLUGIN_MAX_CONNECTION_CONCURRENCY`, default 32                                    | 1…cap                          | 1…64                         |
| `callsPerMinute` (bucket per connection)       | 600                                            | `GF_PLUGIN_MAX_CALLS_PER_MINUTE`, default 6 000                                       | 6…cap                          | 6…60 000                     |
| Destination concurrency / calls per minute     | 32 / 6 000                                     | `GF_PLUGIN_MAX_DESTINATION_CONCURRENCY`, `GF_PLUGIN_MAX_DESTINATION_CALLS_PER_MINUTE` | —                              | —                            |
| Waiters per connection (interactive / alert)   | 64 / 16                                        | fixed                                                                                 | —                              | —                            |
| Alert share of every gate                      | 25 %, at least one slot when `concurrency ≥ 2` | fixed                                                                                 | —                              | —                            |

- **Effective value** = `min(admin cap, connection value if set else default, manifest value if
declared)` (revision 4). An absent manifest limit adds no constraint, so a connection set to 1 200
  calls per minute under the default cap gets 1 200 when the manifest declares nothing. Nobody below the
  server admin can raise a limit above the cap; the publisher can only lower what connections send, and
  the connection admin can lower it further.
- **Validation on save, clamping at run time.** Values outside the ranges above are rejected by the
  config editor and by Save & test ("Calls per minute must be between 6 and 6 000 on this server").
  The plugin can't refuse the save itself, and an admin may lower a cap after connections were saved, so
  at load a stored value above the cap is **clamped** to it with one warning per connection, and the
  Limits section says "capped by the server". Manifest values are validated against the fixed absolute
  ranges above (the TypeScript validator can't know a server's cap) and clamped the same way.
- **Caps** are read once per process with `os.Getenv`, as `netguard.Load` does
  (`pkg/netguard/policy.go:114`). An **absent** variable means the default cap. A **set but invalid**
  one (unparsable, or below the floor of 1 slot or 6 calls per minute) is never replaced by the default
  (revision 4): the plugin uses the **floor** (the most restrictive value), logs an error once per minute
  and sets `entire_governor_config_invalid{key}` to 1, so a typo can only ever reduce traffic.
- **One setting key.** `jsonData.limits.callsPerMinute` is the only connection setting for the bucket.
  RFC 0001's `jsonData.pipelineBudgets.callsPerMinute` becomes a read-only alias: when present and
  `limits.callsPerMinute` isn't, it is used; the editor writes only `limits` (amendment for #61, §6.8).
- **Manifest format** (phase 2, behind an admin switch, §13): a new optional top-level `upstream`
  object and an optional per-query `retry` object:

  ```json
  "upstream": {
    "limits": { "concurrency": 4, "callsPerMinute": 300 },
    "retry": { "maxRetries": 2 }
  }
  ```

  `maxRetries` is 0…2 (0 disables). Unknown keys are rejected as everywhere in the schema. Changing
  `upstream` is listed under `Changes` in `Compare`.

- **Security-relevant retry changes** (revision 4). `Compare` lists under a "Review" heading, the publish
  dialog confirms as it does for breaking changes (REG-FR-04), and the audit line records (AUD-FR-04):
  adding, removing or changing a query's `retry.idempotent`; **any** change to the request template
  (method, path, query, headers, body) or to the parameter definitions and defaults of a query that is
  retry-enabled (`retry.idempotent: true`, or a `POST` carrying an `Idempotency-Key` or
  `X-Idempotency-Key` header); and adding either header to a `POST` query. A retry-enabled query can
  therefore never become a different operation without a reviewed confirmation.
- **`Idempotency-Key` headers stay valid** (revision 4, replacing revision 2's refusal, which would have
  broken published manifests that `CheckHeader` accepts today). A manifest that sends one declares the
  request idempotent: that is the header's meaning, and Go's transport may re-send such a request on a
  broken reused connection before any byte was written (R4). Adding one is a security-relevant change as
  above, so the declaration is reviewed like `retry.idempotent`.

### 6.3 Admission, queueing and the alert class

- **One deadline per query** (revision 11). `QueryData` derives `context.WithTimeout(ctx, connection
timeout)` (HTTP-NFR-01, the same value `newHTTPClient` uses; for SQL the statement timeout) once per
  query, **before** `Gov.Admit` and before any token acquisition, and passes it to `Gov.Do`, which uses
  it and creates none of its own. Admission and token waits, slot and bucket waits, every attempt, body
  read and backoff sleep fit inside it; each attempt uses what remains. Tests cover saturated query
  admission and a pending token refresh against that deadline.
- **Minimum execution budget** (revision 4). An attempt is started only when at least
  `min(5 s, half the connection timeout)` of the deadline remains; otherwise the call fails with
  `budget=time` (504, downstream) without sending, which is not a fault. So a long local queue or backoff
  can't turn a healthy upstream into a timeout fault (§6.5).
- **Per request (HTTP-FR-07).** `QueryData` runs refs through a pool of `requestConcurrency` workers.
  Each ref keeps its own `safeQuery` (panic isolation, REL-NFR-01; log and metric per ref) and
  `runCancellable` (REL-FR-05). Results go to a pre-sized slice indexed by query position and are copied
  into `response.Responses` after the pool, so there is no concurrent map write. Responses are keyed by
  `refId` as today. If the pinned SDK ships an `experimental/concurrent` helper with per-query panic
  isolation, it may be used instead (GATE-2).
- **Query admission first** (revision 4). Before any other wait, each query takes a **process admission
  ticket** (counted against the process waiter cap while it waits and released on completion or
  cancellation). RFC 0001's per-pipeline semaphore and RFC 0010's "4 paginated queries in flight"
  semaphore become governor **query-admission gates** with the same alert reserve and alert-first queue,
  so four interactive paginated queries can't keep an alert out, and no query waits outside the process
  bound.
- **Per connection (SCL-FR-03).** `concurrency` slots, of which the alert share is reserved: an
  alert-class attempt may take any free slot; others only a non-reserved one. Waiters queue FIFO per
  class, at most 64 interactive and 16 alert waiters per connection (bucket-delay waiters included); a
  request arriving at a full queue fails at once with `budget=concurrency` (429, downstream). Waiting
  honours cancellation and the call deadline. When a slot frees, an alert waiter is served first.
- **Order of acquisition** (no hold-and-wait across shared gates, revision 4):
  1. process admission ticket, then the query-admission gate (outer, per query);
  2. the **connection slot** (the only gate an attempt waits for while holding nothing shared), then the
     connection bucket token (a wait here holds only this connection's slot);
  3. the **aggregate gates** together: destination slot, destination bucket token and process in-flight
     slot are taken **all-or-nothing** under one lock. If any is unavailable, everything taken in this
     step is released and the attempt waits in that gate's bounded queue (alert waiters first, alert
     reserve kept, counted against the process waiter cap), then retries step 3. No attempt ever holds a
     destination or process permit while it waits.

  Retries repeat steps 2 and 3. Slots are released during backoff and between pages or pipeline calls,
  so one long query can't hold the connection. Redirect hops use the non-blocking `AdmitHop` (§6.1).

- **The alert class** grants three privileges: the **reserved share** at every gate, **priority** in
  every queue, and **breaker bypass** (§6.5). The first two are granted only on a signal a browser can't
  forge. Today `FromAlert` (`drafts.go:33-39`) is only used to **deny** drafts, where a forged header
  costs the forger. GATE-1 (§13) verifies, on the minimum and latest supported Grafana, that Grafana sets
  `FromAlert` on alert and recording-rule queries **and** strips or overrides a client-sent `FromAlert`
  on `/api/ds/query`. If the second check fails, the reserved share and priority require `FromAlert`
  **and** a request identity that isn't a browser user (no `PluginContext.User`, or Grafana's alerting
  service identity), whichever the gate shows to be reliable; if neither is, the reserved share and
  priority ship disabled and §15 Q6 goes back to the owner. **Breaker bypass keys on the `FromAlert`
  header alone, verified or not** (revision 4): forging it only lets a user send their own queries to a
  failing upstream within slots and buckets, while requiring verification would let an open breaker
  refuse real alert evaluations whenever GATE-1 fails.
- **Class per query** (revision 4). The base class (alert or interactive) is set once per request in
  `QueryData` from the trusted signal; each ref then gets its own context, and a ref whose `draft` flag
  is set and authorized (SEC-FR-09) is overridden to the draft class before any governed operation, so
  one request can mix published and draft refs without drafts touching the breaker. The class travels in
  the context, so RFC 0001 pipeline steps and RFC 0010 pages inherit it.

### 6.4 Bucket, retries and `Retry-After`

**Bucket.** One token bucket per connection (and one per destination), refilled at
`callsPerMinute/60` per second, capacity `callsPerMinute` (one minute of budget, RFC 0001's capacity).
It is a small own implementation with an injected clock (~80 lines), because it needs two things
`x/time/rate` doesn't give atomically: a **reserved alert share** and chunked reservations. Rules:

- **The reserve is checked after each debit** (revision 4): an interactive debit of `n` tokens (a single
  attempt or a `Reserve`) succeeds only if the level **after** the debit is still at least 25 % of
  capacity, computed atomically under the bucket's lock with outstanding reservations already deducted.
  Alert-class debits may use the reserve.
- A single attempt takes one token, waiting at most until the remaining deadline minus the minimum
  execution budget; if the wait would be longer it fails with `budget=rate` (429, downstream) **without
  sending**.
- Multi-call callers (RFC 0001 steps, RFC 0010 page runs) call `Reserve(n)`, which succeeds only if the
  tokens are available **now** (no waiting, RFC 0001's rule) and `n` is at most
  `max(1, floor(capacity / 10))` (revision 4: at the 6–9 calls-per-minute floor a chunk is one token);
  larger runs reserve in chunks. Attempts made under a reservation consume it (`WithReservation`, §6.7)
  and don't take another token; unused tokens are refunded, never above capacity.
- **Reservations are always enforced**, observe mode included (§13): RFC 0001 and RFC 0010 required an
  enforced bucket from their first release, so their budgets never become observe-only.
- RFC 0001's own per-step retry allowance and the governor's retry budgets both apply; a retry needs
  all of them.

**Which requests retry.**

- HTTP `GET` and `HEAD` **queries**; a `POST` query only when it declares `retry.idempotent: true` (U8)
  or sends an `Idempotency-Key`/`X-Idempotency-Key` header. A `POST` body is resent from the bytes
  already rendered (`req.GetBody`), never re-rendered. The **health request** retries only when it is a
  `GET` or `HEAD`; a `POST` health request is never retried (revision 4: it has no opt-in of its own).
- **Status-based** retries: 429, 502, 503, 504. For an opted-in `POST` these replay a request the
  upstream received: that is what the opt-in declares, and it is reviewed (§6.2).
- **Transport-based** retries only when the failure **positively** happened before any byte of the
  request could reach the upstream (revision 4): the `httptrace` `GotConn` callback never fired (dial,
  DNS or proxy-connect error) or the error is a TLS handshake error before `WroteHeaders`. A reset,
  `EOF` or timeout after `GotConn`, including a partial write, is ambiguous and **not** retried.
- **Never retried:** host-policy refusals (`netguard.IsBlocked`, `pkg/netguard/dialer.go`), binding
  refusals (RFC 0009), `secret_in_redirect` and redirect-policy refusals, "stopped after N redirects",
  `errResponseTooLarge`, budget and breaker refusals, cancellations.
- SQL operations are **not** retried by the governor: `database/sql` already retries
  `driver.ErrBadConn` on a fresh connection before a statement is sent; anything later may have run.

**How many and when.**

- At most `maxRetries` (default 2, the manifest may lower) per logical call.
- Backoff: full jitter, `random(0, min(4 s, 250 ms × 2^n))`, from an injected random source.
- `Retry-After` (delta-seconds or HTTP-date, RFC 9110 §10.2.3) on 429 or 503 replaces the backoff only
  when it is at most **10 s** and fits the remaining deadline minus the minimum execution budget. Any
  larger value means **don't retry**: the query fails at once with the upstream's status and "the API
  asked to retry after N s" (the number only, never the header text). A negative or unparsable value is
  ignored and the normal backoff applies.
- Each retry takes a slot and a token like any attempt (no slot is held while sleeping) and passes the
  breaker.
- **Retry budgets** (revision 4): a retry needs one token from the **connection** budget and one from
  the **destination** budget. Each first attempt deposits 0.1 token into both (cap 10 each). A new
  connection or destination entry starts with **no** tokens (revision 6: also destinations, so eviction
  can never replenish them). Retry budgets are never negative
  (revision 10: replays that weren't admitted beforehand are charged to the buckets only, below). Connection churn can't refill the destination budget, so retries stay near 10 % of a destination's traffic however many
  connections are created. With either budget empty, a failing attempt returns its own error. U4
  therefore holds for a connection and destination that have already served traffic (ten first
  attempts earn one retry).
- The body of a response that will be retried is drained up to 64 KiB and closed before its permits
  are released.

**Every retry is a full send.** It goes through the same `d.send`: RFC 0009's `checkBinding` (when it
lands), the host-policy dialer (dial-time SSRF check), the redirect policy and the response limit.
Nothing from the failed response (no `Location`, no header) changes the retried request.

**Transport replays** (revision 7, replacing revision 6's `GetBody` rule, which broke 307/308
redirects with a body and didn't cover bodiless requests). Go's transports may re-send a request inside
one `RoundTrip`: HTTP/1 only on a **reused** connection (when nothing was written, or, for requests it
considers replayable, `GET`/`HEAD`/`OPTIONS`/`TRACE` or carrying `Idempotency-Key`/`X-Idempotency-Key`,
when the server closed it before the first response byte), and HTTP/2 on `REFUSED_STREAM` or an
uncovering `GOAWAY` (up to seven times after the original send: Go's HTTP/2 transport retries while
`retry <= 6`). The governor therefore uses **two transports** per connection,
both built from the same SDK options, dialer, host policy and middlewares:

- the **pooled** transport (keep-alives, HTTP/2 when negotiated) for a send whose request policy allows
  retries (`GET`/`HEAD` queries and health requests, opted-in `POST` queries) **and** whose call still
  has at least one retry left, both in `maxRetries` and in the two retry budgets (revision 8: chosen per
  send, so the last permitted send of a call always uses the single-use transport);
- a **single-use** transport (`DisableKeepAlives: true`, HTTP/2 disabled with an empty `TLSNextProto`)
  for every request whose policy forbids a replay: a non-opted `POST` query, every `POST` health request
  (with or without an idempotency header, bodiless or not), and any request when `maxRetries` is 0. A
  connection is never reused, so HTTP/1 can't replay, and HTTP/2's stream retries can't happen. Request
  bodies keep their `GetBody`, so 307/308 redirects with a body still work (`redirectPolicy` decides
  them as today). The cost, a new TCP and TLS handshake per such request, falls only on requests that
  opted out of retries.

**Write barrier on pooled HTTP/1 connections** (revision 8). The pooled transport's dialer wraps each
connection. The wrapper starts **unarmed** (revision 10): writes before the connection's first
`GotConn` (the TLS handshake, a proxy `CONNECT`) pass freely, because they set up the connection and
carry no request. The `GotConn` callback binds the connection to the attempt and hands it one **send permit**
from the call's remaining allowance (`maxRetries` left and both retry budgets), reserved before the
bind. The wrapper's first `Write` after a bind (on TLS, the record carrying the HTTP request) consumes
that permit; with no permit it returns an error
**without writing a byte**. Go then sees a nothing-written failure and may try another idle connection,
which is refused the same way, until it dials a new connection, whose failure it doesn't retry. A
post-write replay therefore needs a permit before it can send anything, so a call never exceeds
`maxRetries`, however many reused connections Go tries in one `RoundTrip`. HTTP/2 connections (which
multiplex streams) aren't wrapped; their internal retries only re-send streams the upstream provably
didn't process and are charged as below.

On the pooled transport, internal replays are observed with `httptrace` **per transport round trip**: a
thin RoundTripper directly around the transport opens a trace scope for each call, so a redirect hop
(a new `RoundTrip`, already admitted by `AdmitHop`) is never mistaken for a replay; only a second
`GotConn` inside one scope is. **Retry budgets are never negative** (revision 10): every governor retry
takes its tokens before it is sent, and an HTTP/1 post-write replay needs a send permit, reserved from
the retry budgets, before it can write. The only replays not admitted beforehand are of requests the
upstream provably never processed (nothing written, HTTP/2 `REFUSED_STREAM` or uncovering `GOAWAY`).
These are charged **after the fact to the buckets only**, which may go down to their floor (`−capacity`,
one minute of budget). Debits past the floor are dropped: this is a bounded, accepted overage (R4) of at
most seven HTTP/2 re-sends per stream after the original (Go's limit), with a boundary test, on requests that put no processing load on the
upstream, and every later attempt already waits a full minute. These replays still count in metrics. A replay after the request was written (an HTTP/1 idle close) counts against
`maxRetries` and as a retry in metrics; a replay of a request the upstream provably never processed
(nothing written, `REFUSED_STREAM`, uncovering `GOAWAY`) counts as `kind="transport_replay"` but not
against `maxRetries`, since the upstream processed it at most once. Tests against a trap server over
HTTP/1 and HTTP/2: a bodiless `POST` health request with `Idempotency-Key` and a non-opted `POST` are
never re-sent after a reused-connection close (they never use a reused connection); a non-retry-enabled
`POST` and a `POST` health request follow a same-origin 307/308 with their body; repeated
`REFUSED_STREAM` on a pooled `GET` is charged exactly; `maxRetries: 0` requests never replay; a redirect
over a new connection isn't counted as a replay.

### 6.5 Circuit breaker (REL-FR-04)

States per connection and per destination: `closed` → `open` → `half-open` → `closed`.

- **Connection faults.** HTTP: transport errors, timeouts, 5xx and 429 responses. SQL: connection-level
  errors only (dial, TLS and `driver.ErrBadConn` errors); authentication failures, statement errors and
  statement timeouts are configuration or query problems and don't count.
- **Destination faults** (revision 4) are the subset that says the **destination** is unhealthy, not
  one connection's credentials or quota: refused or reset connections, dial errors, timeouts, and 502, 503 and 504. A 429 (quota is per
  credential), a 500 (often request-specific) and TLS certificate-verification and client-certificate
  failures (TLS settings are per connection, revision 8) count only for the connection. One connection's
  bad credentials, wrong CA or exhausted quota therefore can't pause another connection to the same
  destination; a test shares a destination between a wrong-CA connection and a correct one.
- **Not counted anywhere:** 4xx other than 429, every refusal that didn't reach the upstream (host
  policy, binding, budget, breaker), cancellations, `budget=time` expirations and every draft run.
- **Timeouts** (revision 5) count as faults whenever the attempt actually ran on the upstream for at
  least the minimum execution budget, `min(5 s, half the connection timeout)`, the same threshold §6.3
  uses to start an attempt; only an attempt cut off before that point is excluded. A stalled upstream that
  accepts connections and never answers therefore still opens the breaker, while local queueing can't.
- **Opening.** A rolling 30 s window (10 buckets) with at least 20 attempts and ≥ 50 % faults, or 10
  consecutive faults **within the window** (revision 9: the consecutive count resets when the window
  holds no fault, so fault history always clears within 30 s of the last fault).
- **Open.** Interactive attempts fail at once with 503, `downstream`, and the static message
  `connection paused after repeated upstream failures` (no host, no countdown; the next check time is in
  `limits-status`). The cool-down starts at 30 s and doubles after each failed probe up to 5 min.
- **Attempts carrying `FromAlert` are never refused by either breaker** (§6.3). They are bounded by
  slots and buckets, and their outcomes still count. So a viewer who drives the upstream into errors
  with a heavy query can pause dashboards, not alert rules (G3, residual R2), whether or not GATE-1
  verifies the header.
- **Half-open.** After the cool-down one interactive attempt is admitted as the probe (an alert attempt
  may serve as one at any time; for a destination breaker, an attempt from any connection). Only an
  **actual upstream response that isn't a fault** closes the breaker; a fault reopens it with the doubled
  cool-down. A probe that ends without reaching the upstream (refusal, cancellation, slot or bucket
  denial, `budget=time`) returns the probe permit and the breaker stays half-open.
- **Check now.** A datasource resource `POST check-now` runs the **published** manifest's health
  request as the probe, at most once per 10 s per connection; it doesn't reset the cool-down doubling.
  It goes through `Gov.Probe` (§6.7, revision 7), which admits it through **both** open breakers as
  their half-open probe: the connection breaker's, and the destination breaker's when that one is open
  too (one probe permit each, returned if the probe doesn't reach the upstream). Its outcome is recorded
  on both, so a success closes both and a fault reopens both with the doubled cool-down. Slots, buckets
  and the alert reserve still apply.
  It answers callers with `datasources:write` on the connection, checked through Grafana's authorization
  API (fail closed), as `credential-status` in RFC 0009. Save & test by such a caller does the same.
  Drafts never change breaker state and are refused while it is open. A manifest without a health
  request makes Check now admit the next interactive query as the probe.
- **Granularity.** Per connection and per destination, not per path (§15 Q3).

### 6.6 Errors and frames

| Refusal                | Status               | Error source | Message (no host, path or value)                                                                   |
| ---------------------- | -------------------- | ------------ | -------------------------------------------------------------------------------------------------- |
| Queue full             | 429                  | downstream   | `connection busy: too many queries waiting (budget=concurrency)`                                   |
| Bucket                 | 429                  | downstream   | `connection rate limit reached: <effective callsPerMinute> calls per minute (budget=rate)`         |
| Destination limit      | 429                  | downstream   | `upstream rate limit for this server reached (budget=destination)`                                 |
| Not enough time left   | 504                  | downstream   | `not enough time left to call the API (budget=time)`                                               |
| Breaker open           | 503                  | downstream   | `connection paused after repeated upstream failures`                                               |
| Registry full          | 503                  | plugin       | `too many active connections on this server`                                                       |
| Process cap            | 429                  | downstream   | `server busy: too many upstream calls in flight (budget=process)`                                  |
| `Retry-After` too long | upstream status      | downstream   | `the API asked to retry after N s`                                                                 |
| Retries exhausted      | last upstream status | downstream   | `the API returned <status> after N retries` (revision 4: governor-owned; no host, no body excerpt) |

The `budget=` vocabulary extends RFC 0001's. Messages are static per reason (a changing countdown would
churn alert error text). The last attempt's detailed, redacted error (`doJSON`'s, with host and body
excerpt) goes only to the `debug` log and the Test tab for registry editors, not to the query error.
Successful frames that needed retries carry `meta.custom.attempts`; when OBS-FR-04 notices exist, an
`info` notice "Retried 1 time after 503". Frames never carry `Retry-After` text or upstream headers.

### 6.7 Interfaces

```go
package governor

type Class uint8 // Interactive, Alert, Draft

type Limits struct{ Concurrency, CallsPerMinute, MaxRetries int }

// For returns the connection's governor, creating it on first use; it fails
// closed only when more than 1 280 entries are pinned, which the process
// caps make impossible (§6.1).
func For(conn ConnKey, settingsHash [32]byte, l Limits) (*Gov, error)

// Admit takes the process ticket and a query-admission gate for one query.
func (g *Gov) Admit(ctx context.Context, gate QueryGate) (release func(), err error)

// Do runs one logical call under one deadline: admission steps 2 and 3
// (§6.3), attempt, bounded body read or drain and close, classification,
// release and retries. attempt is called once per try with a fresh clone of
// the original request and must read or drain and close the body itself.
func (g *Gov) Do(ctx context.Context, dest Dest, p RetryPolicy,
    attempt func(ctx context.Context) (Outcome, error), opts ...Option) error

// AdmitHop admits one redirect hop to dest without waiting (all-or-nothing)
// and records its outcome against dest's breaker; release with the attempt.
func (g *Gov) AdmitHop(ctx context.Context, dest Dest) (hop *Hop, err error)

// Reserve takes n tokens now (n ≤ max(1, capacity/10)) or fails; attempts
// made with WithReservation(r) consume them; Release refunds the rest.
func (g *Gov) Reserve(ctx context.Context, dest Dest, n int) (*Reservation, error)

// Probe runs the published health request as the half-open probe of the
// connection and, if open, the destination breaker (check-now, Save & test),
// at most once per 10 s per connection.
func (g *Gov) Probe(ctx context.Context, dest Dest,
    attempt func(ctx context.Context) (Outcome, error)) error

func (g *Gov) Status() Status // state, next probe, in-flight, waiters, limits; no values
```

The base class comes from the context (`governor.WithClass`), set in `QueryData` and overridden per
draft ref (§6.3).

`GET limits-status` (datasource resource) returns the breaker states, the next probe time and the
effective limits with the party that set each, to callers with `datasources:read` on the connection;
in-flight and waiter counts (which reveal other users' activity) only to callers with
`datasources:write`. Both checks go through Grafana's authorization API, fail closed (RFC 0004). It
reveals no host or value.

### 6.8 Interaction with other RFCs

- **RFC 0001 (#61):** CMP-FR-14's per-connection calls-per-minute bucket **is** this bucket (capacity =
  the budget, reservations fail at once and are always enforced, default 600, hard limit 6 000 from the
  same env cap). Amendments for #61: the setting moves to `jsonData.limits.callsPerMinute` (the old key
  is read as an alias); step reservations are `Reserve` chunks of at most `max(1, capacity/10)`;
  attempts consume them through `WithReservation`; the step's 10 % retry allowance and both of this RFC's
  retry budgets must hold; the per-pipeline semaphore becomes a governor query-admission gate with the
  alert reserve, taken after the process ticket.
- **RFC 0010 (#79):** the per-connection page bucket is this bucket (always enforced); the "4 paginated
  queries in flight" semaphore becomes a query-admission gate with the alert reserve; page runs reserve
  in chunks; HTTP-PAG-19's "the stricter limit applies" holds. Pages and their redirect hops are attempts.
- **RFC 0009 (#78):** retries call `checkBinding` like any send; the binding digests feed the settings
  hash that resets the per-connection breaker.
- **RFC 0008 (#74):** token requests are a separate governed operation against the token endpoint's
  destination, completed before the API attempt is admitted; a shared refresh runs with its waiters'
  highest class.
- **RFC 0004 (#69):** the alert share answers "multiple users can starve alert fetches" for upstream
  calls.
- **RFC 0007 (#73):** a later amendment could share bucket state across replicas through the store.

## 7. Security considerations

**Assets:** upstream availability and the organisation's API quota; Grafana's goroutines, sockets and
memory; alert evaluation; credentials sent on retries. **Actors:** viewers and editors running
dashboards, alert rules, manifest publishers, connection admins (datasource writers), registry editors,
server admins, a hostile or broken upstream, a network attacker.

| #   | Threat                                                                                                                                                        | Mitigation                                                                                                                                                                                                                                                                                        | Requirement        |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------ |
| T1  | A hostile upstream sends `Retry-After: 86400` or an endless body on a 503 to hold goroutines and slots.                                                       | `Retry-After` over 10 s means no retry; no slot held while sleeping; retried bodies drained ≤ 64 KiB; one deadline per logical call.                                                                                                                                                              | REL-GOV-06         |
| T2  | Retries multiply an outage or let Grafana amplify load against a third party.                                                                                 | Max 2 retries, full jitter, retry budget ≈ 10 %, every retry takes a token, breaker stops interactive traffic, destination and process caps.                                                                                                                                                      | REL-GOV-05, 07, 15 |
| T3  | A retried non-idempotent `POST` duplicates a side effect, or an opted-in query is changed into a write.                                                       | `GET`/`HEAD` by default; `POST` only when declared (`retry.idempotent` or an `Idempotency-Key` header); any template or parameter change of a retry-enabled query is a reviewed, audited change; transport retries only when no byte can have been sent; `POST` health requests never retried.    | REL-GOV-05, 13     |
| T4  | A retry or redirect sends credentials where the first attempt couldn't go.                                                                                    | A retry is a clone of the original request through the same send path (binding, dial-time host policy, redirect policy); nothing from the failed response is used; policy refusals are never retried.                                                                                             | REL-GOV-08         |
| T5  | Many waiters or connections exhaust memory or goroutines.                                                                                                     | Bounded per-class queues; a process admission ticket before any wait, outer pipeline and pagination waits included; process in-flight and waiter caps; bounded per-org registry that fails closed; 4 workers per request; permits held until bodies are read or drained and closed; goleak tests. | REL-GOV-03, 09, 15 |
| T6  | Dashboard load (on one connection or many) starves alert evaluation.                                                                                          | Alert reserve at every gate (query admission, connection, destination, process, buckets, checked after each debit); alert-first queues; aggregate gates all-or-nothing, never held while waiting; shared token refreshes promoted to the alert class; alerts never refused by breakers.           | REL-GOV-04         |
| T7  | A browser forges `FromAlert` to take the alert share.                                                                                                         | Gate GATE-1 verifies Grafana strips client-sent `FromAlert`; otherwise the class also requires a non-browser identity, or the share ships disabled; a forger gains at most the reserved share.                                                                                                    | REL-GOV-04         |
| T8  | A datasource writer or publisher raises limits above what the server admin allows.                                                                            | Effective limit is the minimum of admin cap, connection and manifest; caps only from the server environment; over-cap values refused on save and clamped at load.                                                                                                                                 | REL-GOV-02         |
| T9  | A publisher sets tiny limits (or `maxRetries: 0`) to degrade every connection of a manifest.                                                                  | Floors (1 slot, 6 calls/min); changes listed in `Compare` and audited; the publisher can already break queries outright.                                                                                                                                                                          | REL-GOV-02, 13     |
| T10 | A writer resets protection by saving settings or deleting and recreating a connection, or multiplies limits or retries with many connections to one upstream. | State outside the instance; new connection entries start with a quarter bucket and no retry tokens; destination limits, retry budget and breaker shared across connections; process caps.                                                                                                         | REL-GOV-09, 15     |
| T11 | Filling the state registry (or pinning it with abandoned open breakers) evicts others' state or denies other orgs.                                            | Only in-use entries pinned; an org below its fair share is always admitted; eviction only from the org holding the most above its fair share, whose own idle entries come back as new entries (R6); no other org's state is ever touched.                                                         | REL-GOV-09         |
| T12 | A viewer drives the upstream into errors to open the breaker and deny service, or one connection's bad credentials or quota pause other connections.          | `FromAlert` attempts never refused by breakers; SQL auth and statement errors don't count; destination breaker counts only destination-health faults (no 429, no 500); local deadline expirations and attempts started short of their timeout don't count (residual R2).                          | REL-GOV-07         |
| T13 | A draft (other URL) succeeds as a probe and closes the published connection's breaker.                                                                        | Drafts never change breaker state; Check now probes with the published health request.                                                                                                                                                                                                            | REL-GOV-07         |
| T14 | Errors or `limits-status` reveal hosts, paths, upstream header or body text, or other users' activity.                                                        | Static governor-owned messages (retries exhausted included); detailed errors only in `debug` logs and the editors' Test tab; `Retry-After` reduced to a number; status requires `datasources:read`, activity counts `datasources:write`, fail closed.                                             | REL-GOV-10         |
| T15 | Metric labels by connection or URL blow up cardinality.                                                                                                       | Labels `manifest` and bounded enums only (OBS-NFR-01).                                                                                                                                                                                                                                            | REL-GOV-11         |
| T16 | Parallel refs race on shared state.                                                                                                                           | Results in a pre-sized slice copied after the pool; per-ref records; `-race` tests; registry resolve already single-flight (SCL-FR-01).                                                                                                                                                           | REL-GOV-01         |
| T17 | A new code path sends without the governor.                                                                                                                   | Governed helpers only; type-aware lint over `pkg/` (client methods, package-level helpers, `RoundTrip`, SQL entry points) with an explicit allow-list of functions and positive and negative fixtures.                                                                                            | REL-GOV-12         |
| T18 | A mistyped admin cap silently raises the limit.                                                                                                               | An invalid configured cap uses the floor, never the default, with an error log and a metric.                                                                                                                                                                                                      | REL-GOV-02         |
| T19 | Token refresh deadlocks or inverts priority while API slots are held.                                                                                         | Token acquisition is a separate governed operation finished before the API attempt is admitted; shared refreshes take their waiters' highest class.                                                                                                                                               | REL-GOV-03, 04     |

**Residual risks.** R1: limits are per replica; N replicas allow N × the limit (documented, shown on the
bundled dashboard). R2: a viewer who can make the upstream fail can pause interactive queries on that
connection for a cool-down; alerts keep running. R3: an upstream that answers 200 with an error body is
invisible to the breaker. R4: on pooled HTTP/2 connections Go may still re-send, up to seven times, a stream the upstream provably
never processed; these are charged to the buckets after the fact down to their floor, not admitted
beforehand, and debits past the floor are dropped. HTTP/1 post-write replays need a
send permit (§6.4). R6: under table pressure, an org above its fair share may lose the unrecovered state of its own idle
entries, which come back as new entries (§6.1). R5: slots and queues are enforced from the first release, so a
connection that today runs more than 8 attempts at once (or queues more than 64) is limited on upgrade.

## 8. UX

- **Connection editor** (`src/datasource/components/ConfigEditor.tsx`): a collapsed **"Limits"**
  section (`Collapse` + `Field` + `Input type="number"`) with Concurrency and Calls per minute. Empty
  means "default". For a saved connection, each description shows the effective value and who set it,
  from `limits-status` ("Effective: 300, set by the manifest"; "capped by the server" when clamped).
  For an unsaved connection it shows the defaults and "Limits are checked when you save".
- **Status**: when `limits-status` reports `open` or `half-open`, the connection editor and the
  Connections page row show a `Badge` "Paused" (`color="orange"`, icon `pause-circle`) with a `Tooltip`
  "The API failed repeatedly. Next check at 14:32." Datasource writers get a "Check now" `Button`
  (`variant="secondary"`), disabled for 10 s after use.
- **Manifest editor**: the Definition schema autocompletes `upstream` and `retry`; the publish dialog's
  review list shows `retry.idempotent` changes; the Test tab (OBS-FR-05) lists each attempt (status,
  duration, "retry after 2 s").
- **Copy** in Grafana's voice: sentence case, no blame ("The API is not responding", not "Your API
  failed").
- No new pages; `@grafana/ui` components only; light and dark themes; keyboard reachable.

## 9. Observability

Labels per OBS-NFR-01 (`manifest` and bounded enums only):

- `entire_upstream_attempts_total{manifest, kind="first|retry|transport_replay", outcome="ok|fault|client_error"}`
- `entire_upstream_refused_total{manifest, class="interactive|alert|draft", reason="concurrency|rate|destination|retry_after|retry_budget|breaker_open|registry_full|process", mode="enforce|observe"}`
- `entire_upstream_inflight{manifest}` (gauge), `entire_upstream_queue_wait_seconds{manifest, class}` (histogram)
- `entire_breaker_transitions_total{manifest, scope="connection|destination", to="open|half_open|closed"}` and `entire_breakers_open{manifest, scope}` (gauge)

Logs: one `warn` per breaker transition with `datasourceUid`, manifest, scope, state and cool-down;
refusal logs rate-limited to one per connection, reason and minute; a `debug` line per retry with
attempt number, status and wait; never URL, host or header values. Spans (when OBS-FR-03 lands): a
`governor.wait` span and a `retry` event per retry. The bundled dashboard (OBS-FR-06) gets an "Upstream
protection" row, including alert-class refusals, which operators should alert on.

## 10. Testing and docs

- **Unit (`pkg/governor`):** an injected clock, sleeper and random source drive every timer. Bucket
  refill, capacity, alert reserve, chunked `Reserve` and refund, consumption through `WithReservation`;
  deadline refusal; slot accounting with alert share and separate queues (a synchronous `Status` hook
  checks waiter order); queue overflow; cancellation while waiting; resizing a semaphore down with
  holders; retry budget arithmetic and starting tokens; backoff bounds; `Retry-After` table (seconds,
  HTTP-date, negative, 11 s, 1 day, garbage); breaker window, thresholds, consecutive rule, cool-down
  doubling, half-open single probe, probe permit returned on refusal and cancel, alert bypass,
  non-counted outcomes; settings-hash reset of the connection breaker but not the destination breaker;
  new-entry starting state; eviction rules and fail-closed full registry.
- **Runtime (`pkg/plugin` with `pkg/mockapi`):** the mock API gains `/status/{code}` with optional
  `Retry-After`, `/flaky?fail=n` and `/__stats` (in-flight and total counts; shared with RFC 0001,
  whichever lands first). Tests: 4 refs run in parallel (wall time ≈ max); in-flight never exceeds the
  limit under 50 concurrent queries (`-race`, goleak); a 503-looping upstream returns within the
  connection timeout; 503 + `Retry-After: 1` retried once; 120 s not waited; `POST` and a `POST` health
  request not retried unless declared; reset after `WroteRequest` not retried; a host-policy refusal
  not retried; a retry after a cross-origin redirect starts from the original URL and headers; retries
  pass the host-policy dialer (trap) and, with RFC 0009, the binding check; interactive-only faults
  never stop an alert query; drafts don't count and don't close the breaker; deleting and recreating a
  connection doesn't restore a full bucket; two connections to one destination share its limit; interactive traffic that saturates destination and process capacity doesn't stop an alert query; connections starting at different origins and redirecting to one capped destination are refused past its limits; a
  pipeline fan-out and a paginated query on one connection don't deadlock (`-race`). Revision 4: permits are held until a slow body is read (in-flight never exceeds the cap with slow bodies); an OAuth2 refresh at `concurrency: 1` and under saturation doesn't deadlock, and an alert joining an interactive refresh is promoted; interactive traffic across two connections and four interactive paginated queries don't keep an alert out; an interactive `Reserve` never leaves less than 25 % (capacity 6 and 100); `Reserve(1)` succeeds at 6 calls per minute; a connection set to 1 200 calls per minute with no manifest limit gets 1 200; an invalid env cap uses the floor; a partial-write reset isn't retried; a `POST` health request isn't retried; a mixed published and draft request leaves the breaker to the published ref; one connection's 429s and SQL auth failures don't pause another connection to the same destination; queue-induced deadline expirations don't trip a breaker; recreating connections never refills the destination retry budget; a stalled upstream (connections accepted, no response) opens the breaker; a late alert joiner of a shared token refresh gets the token after the initiator times out; retries-exhausted errors carry no host or body text; the lint catches `client.Get` and `http.PostForm` and allows the decorators.
- **SQL:** slots cap waiting on a pool of 10; statement errors don't open the breaker, dial errors do;
  statement not retried; integration tests behind the existing tags.
- **Bypass lint test** (REL-GOV-12) with planted violations for HTTP and SQL.
- **Jest/RTL:** Limits section (effective value, source, cap error, unsaved state), Paused badge,
  Check now disabled for 10 s, publish review entry for `retry.idempotent`.
- **e2e:** a connection to the mock's `/status/503` shows Paused after enough refreshes; Check now.
- **Load (SCL-NFR-03):** the k6 nightly asserts the in-flight cap and the bucket per replica.
- **Docs:** README "Upstream protection" (limits, who sets them, per-replica note, retries and methods,
  observe mode), provisioning (`jsonData.limits`, env caps), manifest reference (`upstream`, `retry`),
  runbook entry for a paused connection.

## 11. Alternatives

1. **SDK HTTP client middleware for retries** (`httpclient.Options.Middlewares`). Rejected as the only
   layer: middleware can't see the query's class, call deadline, RFC 0001 reservations or SQL, and a
   retry inside middleware would run below `checkBinding`. The existing middlewares still run per attempt.
2. **`hashicorp/go-retryablehttp`.** Unaware of budgets, slots and alert priority; retries `POST` by
   default; another dependency.
3. **`sony/gobreaker` and `golang.org/x/time/rate`.** Mature, but no injected clock in the breaker, no
   "doesn't count" or "probe returned" outcomes, and no atomic reserved share in the limiter. Own code is
   small and fully fake-clock tested; reconsider if it grows.
4. **Limits only in the manifest, or only in the connection.** The manifest author knows the vendor;
   the connection admin knows their quota; the server admin knows Grafana's capacity. Minimum of all
   three serves each.
5. **Cluster-wide limits via Redis or the store.** Correct but adds infrastructure; deferred.
6. **Keep serial queries.** Simplest, but U1 is the most visible win and HTTP-FR-07 asks for it.
7. **Breaker refuses alerts too.** Fails fastest during outages, but lets a viewer pause alerting (T12).

## 12. Pros and cons

**Pros:** faster dashboards; alert rules protected from dashboard load and viewer-induced trips; vendor
quotas respected; fewer false alert errors on transient faults; fail-fast during outages; one bucket
and one retry rule for RFC 0001 and RFC 0010; no control weakened.

**Cons:** more moving parts in the hot path (measured against HTTP-NFR-05's 10 ms overhead budget);
per-replica limits are approximate in clusters; parallel refs make per-request load spikier (bounded by
the slots); retries add latency to failing panels (bounded by the call deadline); alert rules still
reach a dead upstream (bounded by their share).

## 13. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  | Requirements                                                 |
| ----- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------ |
| 0     | **Gates** (evidence on the minimum and latest supported Grafana, recorded here): GATE-1 `FromAlert` is set on alert **and** recording-rule queries (shared with RFC 0010's gate) **and** a client-sent `FromAlert` on `/api/ds/query` is stripped or overridden (else §6.3's fallback); GATE-2 whether the pinned SDK ships an `experimental/concurrent` helper with per-query panic isolation; GATE-3 an alert rule whose query returns 429/503 `downstream` goes to the rule's configured error state, not `NoData`. | none                                                         |
| 1     | `pkg/governor` (slots, queues, alert class, buckets, `Reserve`, call deadline), state registry with destination entries and process caps, governed send helpers and bypass lint, per-request pool, env caps, `jsonData.limits`, errors, metrics, logs. The buckets and destination limits ship in **observe mode** (`GF_PLUGIN_UPSTREAM_LIMITS=observe`, the default for this release): refusals are counted with `mode="observe"` and logged, not enforced; slots and queues are enforced from the start.             | REL-GOV-01…04, 09, 11, 12, 15 (breaker parts in phase 3), 16 |
| 2     | Retries (`Retry-After`, budgets, idempotency opt-in and `Idempotency-Key` declarations, transport-replay accounting); manifest `upstream` and `retry` in schema, validators and `Compare`, behind the admin switch `features.upstreamManifest` (as RFC 0010's `features.paginationLink`); manifest limits join the minimum; Test-tab attempts list. Default switches to `enforce`.                                                                                                                                     | REL-GOV-02 (manifest part), 05, 06, 08, 13                   |
| 3     | Breaker (connection and destination), `limits-status`, `check-now`, Paused badge, bundled dashboard row, e2e, docs.                                                                                                                                                                                                                                                                                                                                                                                                    | REL-GOV-07, 09/11/15 (breaker parts), 10, 14                 |

**Upgrades.** Observe mode means no connection starts failing on upgrade **because of a bucket or a
destination rate limit**. Limits enforced from the first release (revision 4): 8 slots and 64 + 16
waiters per connection, 32 slots per destination, the process caps (256 in flight, 1 024 waiters), the
registry bounds and the minimum execution budget; reservations by RFC 0001 and RFC 0010 are always
enforced. A connection that today runs more than 8 attempts at once is queued, and one that queues more
than 64 gets `budget=concurrency` (R5); the release notes say so and name the env caps. They point admins at `entire_upstream_refused_total{mode="observe"}` and the env caps before enforcement. An older
replica **rejects** a manifest with `upstream` or `retry` (unknown keys, `manifest.Parse` validates on
every resolve), so those keys are publishable only after the admin switch is on, which the docs say to
do once every replica runs phase 2; a replica that still rejects such a manifest fails closed (the query
errors), never runs it without limits. Older replicas ignore `jsonData.limits`.

**Definition of done:** every REL-GOV row `Done` with its acceptance test; HTTP-FR-07, SCL-FR-03,
REL-FR-03, HTTP-NFR-04 and REL-FR-04 set to `Done`; RFC 0001 and RFC 0010 reference the governor's
bucket; README and manifest reference updated; the bundled dashboard row exists; the overhead benchmark
stays within HTTP-NFR-05; gate evidence recorded.

## 14. Dependencies

- None blocking. TST-FR-05 mock API (done) gets new endpoints. OBS-FR-04 notices and OBS-FR-03 spans
  are used when present. RFC 0001 and RFC 0010 consume this design; they don't block it.
- No new Go dependency (§11 alternative 3).

## 15. Decisions on the open questions

| #   | Question                                                        | Decision and reasons                                                                                                                                                                                                                                                                                                                                                                                                                    |
| --- | --------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Q1  | Retry `POST` by default?                                        | **No** (stricter). A duplicated write is worse than a failed panel; authors opt in per query, and the opt-in is reviewed and audited.                                                                                                                                                                                                                                                                                                   |
| Q2  | Should draft runs bypass an open breaker?                       | **No.** Drafts are refused while it is open and never change its state; repair goes through Check now or Save & test with the published health request.                                                                                                                                                                                                                                                                                 |
| Q3  | Breaker per connection, per destination, per path or per query? | **Per connection and per destination.** Per destination stops connection churn from bypassing it; per path is a later option.                                                                                                                                                                                                                                                                                                           |
| Q4  | May a datasource writer raise limits above the default?         | **Yes, up to the admin cap.** The cap is the server admin's statement of Grafana's capacity; destination limits stop many connections from multiplying it.                                                                                                                                                                                                                                                                              |
| Q5  | Where does state live, and when does it reset?                  | **Process-wide registry**, not the instance. The connection breaker resets on upstream-affecting settings changes (repair); buckets, retry budget and destination state don't.                                                                                                                                                                                                                                                          |
| Q6  | Alert share size and signal?                                    | **25 %** of slots and tokens, at least one slot when concurrency ≥ 2, granted only on the gate-verified signal (§6.3); disabled if none is reliable.                                                                                                                                                                                                                                                                                    |
| Q7  | Enforce the bucket on upgrade?                                  | **Observe for one release**, then enforce: a 600/min default would otherwise turn working high-volume connections into 429s without warning.                                                                                                                                                                                                                                                                                            |
| Q8  | Keep evicted state losslessly, or accept a bounded loss?        | **Accept a bounded loss, confined to the org causing it** (revision 11). Five review rounds showed that bounded storage, lossless eviction and guaranteed admission can't all hold. Admission of orgs below their fair share and isolation between orgs are kept; the loss falls only on an over-share org's own idle entries, which come back as new entries, still under destination limits, process caps and zero retry tokens (R6). |

## 16. Review log

| #   | Reviewer                                                        | Finding                                                                                                                                                                                                                                                         | Resolution                                                                                                                                                                                                                                                                           |
| --- | --------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 1   | security-architect (H1)                                         | `FromAlert` would grant priority on an unverified header                                                                                                                                                                                                        | Gate GATE-1 also checks client-sent `FromAlert` is stripped; fallback to a non-browser identity, else share disabled; T7 (§6.3, §13)                                                                                                                                                 |
| 2   | security-architect (H2)                                         | Policy refusals are dial errors and would be retried; "written" undetectable; transport re-sends `Idempotency-Key` requests; health may be `POST`                                                                                                               | Explicit never-retried list; `httptrace` `WroteRequest`; `Idempotency-Key` headers refused, R4; health follows the query rule (§6.2, §6.4)                                                                                                                                           |
| 3   | security-architect (H3)                                         | Delete/recreate resets state; K connections give K× limits; pinned entries fill the registry                                                                                                                                                                    | New entries start drained; destination limits and breaker; process caps; registry fails closed when nothing is evictable; T10, T11, REL-GOV-15 (§6.1)                                                                                                                                |
| 4   | security-architect (H4)                                         | A viewer can open the breaker and deny alerts                                                                                                                                                                                                                   | Alert attempts never refused by the breaker; SQL statement errors don't count; T12, R2 (§6.5)                                                                                                                                                                                        |
| 5   | security-architect (M1)                                         | Alert share covers slots but not the bucket; big reservations; bucket waiters outside the queue                                                                                                                                                                 | 25 % token reserve; `Reserve` ≤ 10 % of capacity in chunks; bucket waiters count against the queues (§6.3, §6.4)                                                                                                                                                                     |
| 6   | security-architect (M2)                                         | A draft probe can close the breaker; Check now unspecified                                                                                                                                                                                                      | Drafts never change breaker state; `POST check-now` with the published health request, `datasources:write`, fail closed, no doubling reset; T13 (§6.5)                                                                                                                               |
| 7   | security-architect (M3), system-design (10)                     | Bypass lint targets the wrong methods and would flag registry calls                                                                                                                                                                                             | Lint over `pkg/` on the real send methods and `sqlrun.Query`/`Check`, allow-list for Grafana API calls; token fetches governed (§6.1)                                                                                                                                                |
| 8   | security-architect (M4)                                         | `retry.idempotent` change listed as ordinary                                                                                                                                                                                                                    | Security-relevant: publish review confirmation and audit (§6.2)                                                                                                                                                                                                                      |
| 9   | security-architect (L1)                                         | `Retry-After` > 1 day ignored but 120 s fails                                                                                                                                                                                                                   | Any value over 10 s means no retry (§6.4)                                                                                                                                                                                                                                            |
| 10  | security-architect (L2), system-design (6)                      | Rejecting at load contradicts min and breaks connections when a cap is lowered                                                                                                                                                                                  | Refuse on save, clamp at load with a warning and "capped by the server"; manifest ranges absolute; cap below floor uses default (§6.2)                                                                                                                                               |
| 11  | security-architect (L3), system-design (9)                      | Redirect token rule unspecified; retries after redirects                                                                                                                                                                                                        | Non-blocking token in `CheckRedirect`, not a fault; retries clone the original request; test (§6.1)                                                                                                                                                                                  |
| 12  | security-architect (L4)                                         | `limits-status` reveals other users' activity                                                                                                                                                                                                                   | Activity counts only to `datasources:write`; state to `datasources:read`; fail closed (§6.7)                                                                                                                                                                                         |
| 13  | security-architect (L5)                                         | Residual risks missing                                                                                                                                                                                                                                          | R2 and R4 added; R1 kept (§7)                                                                                                                                                                                                                                                        |
| 14  | system-design (1)                                               | No query deadline exists to measure against                                                                                                                                                                                                                     | One `context.WithTimeout` per logical call in `Gov.Do`; 503-loop test (§3.1, §6.3)                                                                                                                                                                                                   |
| 15  | system-design (2)                                               | Bucket burst can't serve reservations; RFC 0001 differences hidden; double charging                                                                                                                                                                             | Capacity = one minute (RFC 0001's); immediate chunked `Reserve`; `WithReservation`; one key with alias; amendments listed (§6.4, §6.8)                                                                                                                                               |
| 16  | system-design (3)                                               | Half-open closes on refusals and leaks the permit on cancel                                                                                                                                                                                                     | Only a non-fault upstream response closes; permit returned otherwise; tests (§6.5)                                                                                                                                                                                                   |
| 17  | system-design (4)                                               | Keeping an open breaker across saves blocks repair                                                                                                                                                                                                              | Connection breaker resets on an upstream-affecting settings hash change; destination breaker doesn't; writers may Check now; U9 (§6.1, §6.5)                                                                                                                                         |
| 18  | system-design (5)                                               | Rolling-upgrade claim wrong; manifest limits in phase 1                                                                                                                                                                                                         | Admin switch as RFC 0010; older replicas fail closed; manifest part of REL-GOV-02 in phase 2 (§13)                                                                                                                                                                                   |
| 19  | system-design (7)                                               | Alerts refused at a full shared queue                                                                                                                                                                                                                           | Separate alert queue of 16 (§6.3)                                                                                                                                                                                                                                                    |
| 20  | system-design (8)                                               | Semaphore lifecycle unspecified                                                                                                                                                                                                                                 | Resizable counter in the registry entry; eviction skips holders and waiters; tests (§6.1, §10)                                                                                                                                                                                       |
| 21  | system-design (9)                                               | Retry budget start, nesting order                                                                                                                                                                                                                               | Starts at 2 tokens; acquisition order stated; deadlock test (§6.3, §6.4)                                                                                                                                                                                                             |
| 22  | system-design (11)                                              | Alert class must reach pipeline steps and pages                                                                                                                                                                                                                 | Class in the context (§6.3, §6.7)                                                                                                                                                                                                                                                    |
| 23  | system-design (12)                                              | Enforcing 600/min on upgrade is a behaviour change                                                                                                                                                                                                              | Observe mode for one release; REL-GOV-16; Q7 (§13)                                                                                                                                                                                                                                   |
| 24  | system-design (low: observability, testing, UX)                 | Missing `class` label and `retry_budget`; injected sleeper and random; editor can't know caps before save; countdown churns alert text                                                                                                                          | Labels and reasons added, refusal logs rate-limited; injected clock, sleeper, random; unsaved-connection copy; static messages, next check in `limits-status` (§6.6, §8, §9, §10)                                                                                                    |
| 25  | web research                                                    | Grafana plugin docs (`llms.txt`) could not be fetched in this run                                                                                                                                                                                               | Platform behaviour this design rests on is stated as phase 0 gates GATE-1…GATE-3, per the RFC process                                                                                                                                                                                |
| 26  | rfc-consistency-reviewer                                        | Acquisition order differs between §6.1 and §6.3; rows in phases before their mechanisms; undefined `would refuse` metric; wrong code lines; example numbers in static messages; process-cap refusal undefined; goal and gate IDs collide; REL-GOV-03/07 wording | All fixed: order unified; phase rows moved; metric named; `datasource.go:182-184`, `policy.go:114`; placeholders; process-cap row and reason; gates renamed GATE-1…3; rows aligned                                                                                                   |
| 27  | Codex (P1), §6.3                                                | Interactive traffic can fill destination or process capacity, so the connection-level alert share doesn't protect alerts; destination-before-connection order makes waiters hoard aggregate slots                                                               | Alert reserve of 25 % at every gate (destination slots and bucket, process caps); order changed to connection, destination, process, tokens, with waiting only for the connection slot before aggregates; test (§6.1, §6.3, §10, REL-GOV-04/15)                                      |
| 28  | Codex (P1), §6.1                                                | A cross-origin redirect hop doesn't check the target's destination limits or breaker                                                                                                                                                                            | Each hop checks the target destination's breaker and takes its bucket token and, for a new destination, an aggregate slot, non-blocking; test with several origins redirecting to one capped destination (§6.1, §10, REL-GOV-15)                                                     |
| 29  | Codex (P2) and Copilot, §6.2                                    | An absent manifest limit used the default as a ceiling, capping raised connections at 600                                                                                                                                                                       | Effective = min(cap, connection value or default, manifest value if declared); test (revision 4)                                                                                                                                                                                     |
| 30  | Codex (P2) and Copilot, §6.4                                    | `Reserve` ceiling below one token at 6–9 calls per minute                                                                                                                                                                                                       | Ceiling `max(1, floor(capacity/10))`; boundary test (revision 4)                                                                                                                                                                                                                     |
| 31  | Copilot (security), §6.1                                        | Permits released before the body is read let slow bodies escape the in-flight caps                                                                                                                                                                              | Permits and deadline held through bounded read or drain and close (revision 4)                                                                                                                                                                                                       |
| 32  | Copilot (security), §6.1                                        | OAuth2 token refresh while holding an API slot can deadlock                                                                                                                                                                                                     | Token acquisition is a separate governed operation completed before the API attempt is admitted; T19 (revision 4)                                                                                                                                                                    |
| 33  | Copilot (security), §6.1                                        | Redirect hops need per-hop admission and outcome accounting on the actual destination                                                                                                                                                                           | `AdmitHop` (non-blocking, all-or-nothing) in §6.7; hop outcomes recorded on the target's breaker (revision 4)                                                                                                                                                                        |
| 34  | Copilot (security), §6.1                                        | SQL entry points undercount internal statements and pings                                                                                                                                                                                                       | The governed SQL unit is one operation (`Query` or `Check`), defined in §2 and §6.1 (revision 4)                                                                                                                                                                                     |
| 35  | Copilot (security), §6.1                                        | Lint misses `client.Get`/`PostForm` and flags decorators and SQL helpers                                                                                                                                                                                        | Type-aware lint, convenience methods covered, function allow-list, fixtures; T17 (revision 4)                                                                                                                                                                                        |
| 36  | Copilot (security), REL-GOV-04/15                               | Shared gates and the pagination semaphore can exhaust alert capacity                                                                                                                                                                                            | Alert reserve at every gate including query admission (pipeline and pagination semaphores become governor gates); tests (revision 4)                                                                                                                                                 |
| 37  | Copilot (security), §6.3                                        | Destination-first order and bucket waits hold shared slots                                                                                                                                                                                                      | Connection slot first; aggregate gates all-or-nothing, released before waiting; process cap in the protocol (revision 4)                                                                                                                                                             |
| 38  | Copilot (security), §6.3                                        | Outer waits escape the process waiter bound                                                                                                                                                                                                                     | Process admission ticket before any wait; outer waits counted (revision 4)                                                                                                                                                                                                           |
| 39  | Copilot (security), §6.3                                        | If GATE-1 fails, real alerts lose breaker bypass                                                                                                                                                                                                                | Breaker bypass keys on `FromAlert` alone; reserve and priority need verification (revision 4)                                                                                                                                                                                        |
| 40  | Copilot (security), §6.4                                        | The 25 % floor must hold after each debit                                                                                                                                                                                                                       | Checked atomically after each debit, outstanding reservations deducted (revision 4)                                                                                                                                                                                                  |
| 41  | Copilot (security), §6.4                                        | `WroteRequest` absence doesn't prove nothing was sent; status retries of `POST` replay after write                                                                                                                                                              | Transport retries only before `GotConn` or on TLS handshake errors; status replays documented as the opt-in's meaning (revision 4)                                                                                                                                                   |
| 42  | Copilot (security), §6.4                                        | Short remaining deadline turns healthy upstreams into faults                                                                                                                                                                                                    | Minimum execution budget; `budget=time` isn't a fault; short-started timeouts not counted (revision 4)                                                                                                                                                                               |
| 43  | Copilot (security), §6.4                                        | Two free retry tokens per new connection survive churn                                                                                                                                                                                                          | Connections start with none; a destination retry budget also required (revision 4)                                                                                                                                                                                                   |
| 44  | Copilot (security), §6.2                                        | Changing an opted-in query's request skips review                                                                                                                                                                                                               | Template and parameter changes of retry-enabled queries are security-relevant (revision 4)                                                                                                                                                                                           |
| 45  | Copilot, §6.2                                                   | Refusing `Idempotency-Key` breaks published manifests                                                                                                                                                                                                           | Refusal dropped; the header counts as an idempotency declaration, reviewed when added; R4 (revision 4)                                                                                                                                                                               |
| 46  | Copilot (security), §6.1                                        | Abandoned open breakers pin the registry; one org can fill it                                                                                                                                                                                                   | Per-org shares; open entries evictable after cool-down with a tombstone; T11 (revision 4)                                                                                                                                                                                            |
| 47  | Copilot (security), §6.2                                        | An invalid configured cap silently becomes the default                                                                                                                                                                                                          | Invalid set caps use the floor, with error log and metric; T18 (revision 4)                                                                                                                                                                                                          |
| 48  | Copilot (security), §6.5                                        | One connection's credential faults pause other connections via the destination breaker                                                                                                                                                                          | Destination faults are destination-health only; SQL auth failures not counted (revision 4)                                                                                                                                                                                           |
| 49  | Copilot, §13                                                    | Observe-mode compatibility claim too broad                                                                                                                                                                                                                      | Limits enforced from the start listed; R5 (revision 4)                                                                                                                                                                                                                               |
| 50  | Copilot, §13                                                    | Observe mode would weaken RFC 0001/0010's enforced buckets                                                                                                                                                                                                      | Reservations always enforced; REL-GOV-16 (revision 4)                                                                                                                                                                                                                                |
| 51  | Copilot (security), §6.7                                        | A request-wide class mislabels draft refs                                                                                                                                                                                                                       | Base class per request, overridden per authorized draft ref (revision 4)                                                                                                                                                                                                             |
| 52  | Copilot, §6.7                                                   | Shared token refresh inherits the initiator's class (priority inversion)                                                                                                                                                                                        | Refresh runs with the waiters' highest class; promotion on join (revision 4)                                                                                                                                                                                                         |
| 53  | Copilot, §6.4                                                   | No opt-in place for `POST` health retries                                                                                                                                                                                                                       | `POST` health requests are never retried (revision 4)                                                                                                                                                                                                                                |
| 54  | Copilot (security), §6.6                                        | Retries-exhausted message embeds host and body excerpt                                                                                                                                                                                                          | Governor-owned static message; details only in `debug` logs and the editors' Test tab (revision 4)                                                                                                                                                                                   |
| 55  | Copilot re-review of b184ee5, item 1 (security)                 | Go's transport replays sends invisibly, after a write for replayable requests                                                                                                                                                                                   | Each `GotConn` after the first is a transport replay, charged to buckets and both retry budgets without waiting, cancelled when unaffordable, counted in metrics; tests after a complete write (§6.4) (revision 5)                                                                   |
| 56  | Copilot re-review of b184ee5, item 2 (security)                 | Five orgs at their 2 000 share fill the process table for a sixth                                                                                                                                                                                               | Only in-use entries are pinned (bounded by process caps); idle open breakers compact to tombstones; eviction from the org holding most; fair share `max(64, capacity/orgs)` always admitted (§6.1, REL-GOV-09) (revision 5)                                                          |
| 57  | Copilot re-review of b184ee5, item 3                            | Phase 2 still prescribes the `Idempotency-Key` refusal                                                                                                                                                                                                          | Removed from §13 (revision 5)                                                                                                                                                                                                                                                        |
| 58  | Copilot re-review of b184ee5, P2                                | REL-GOV-06 uses a 500 ms reserve, §6.3/§6.4 the minimum execution budget                                                                                                                                                                                        | REL-GOV-06 aligned on the minimum execution budget (revision 5)                                                                                                                                                                                                                      |
| 59  | Copilot re-review of b184ee5, P2                                | Shared refresh deadline differs from RFC 0008                                                                                                                                                                                                                   | Shared fetch keeps RFC 0008's own bounded deadline; each waiter its own; late alert joiner test (§6.1) (revision 5)                                                                                                                                                                  |
| 60  | Codex (P2), §6.5                                                | Requiring the full timeout to remain hides stalled upstreams                                                                                                                                                                                                    | Timeouts count when the attempt ran at least the minimum execution budget; stalled-response test (§6.5) (revision 5)                                                                                                                                                                 |
| 61  | Copilot re-review of ce1311c, item 1 (security)                 | Cancelling at `GotConn` isn't a pre-send barrier                                                                                                                                                                                                                | Requests the policy forbids replaying get `GetBody` nil so the transport can't re-send them; remaining replays (bodiless GET/HEAD, provably unprocessed) charged as debt; HTTP/1 and HTTP/2 trap tests (§6.4) (revision 6)                                                           |
| 62  | Copilot re-review of ce1311c, item 2 (security)                 | Eviction discards bucket and retry-budget state                                                                                                                                                                                                                 | Eviction only of entries no more permissive than new ones; others compacted to tombstones with full accounting until recovered; destinations start with no retry tokens (§6.1, §6.4) (revision 6)                                                                                    |
| 63  | Copilot re-review of ce1311c, item 3 (security)                 | HTTP/2 can replay POSTs; `maxRetries: 0` and health POST not enforced on replays                                                                                                                                                                                | Same `GetBody` rule covers HTTP/2 `REFUSED_STREAM`/`GOAWAY`; tests for non-opted and health `POST` and `maxRetries: 0` (§6.4) (revision 6)                                                                                                                                           |
| 64  | Copilot re-review of ce1311c, item 4 (security)                 | Tombstones have no process-wide bound                                                                                                                                                                                                                           | 20 000 process-wide and a per-org fair share; the org over its share is refused, nobody's state is reset (§6.1) (revision 6)                                                                                                                                                         |
| 65  | Copilot re-review of ce1311c, note                              | §9 metric lacks `transport_replay`                                                                                                                                                                                                                              | Added to the `kind` label (revision 6)                                                                                                                                                                                                                                               |
| 66  | Codex (P2), §6.4                                                | A `POST` health request with `Idempotency-Key` could be replayed by the transport                                                                                                                                                                               | Covered by the `GetBody` rule and its trap test (revision 6)                                                                                                                                                                                                                         |
| 67  | Copilot re-review of aadc942, item 1 (security)                 | A bodiless `POST` health request with `Idempotency-Key` can still be replayed with `GetBody` nil                                                                                                                                                                | Policy-forbidden requests use a single-use transport (no keep-alive, no HTTP/2), so no reused connection exists to replay on (§6.4) (revision 7)                                                                                                                                     |
| 68  | Copilot re-review of aadc942, item 2 (security)                 | HTTP/2 can retry up to six times, past the debt floor and `maxRetries`                                                                                                                                                                                          | Single-use transport for `maxRetries: 0` and forbidden requests; pooled replays charged without a floor; unprocessed replays don't count against `maxRetries`, post-write ones do (§6.4) (revision 7)                                                                                |
| 69  | Copilot re-review of aadc942, item 3                            | Redirect hops counted as transport replays                                                                                                                                                                                                                      | Trace scope per transport round trip; only a second `GotConn` inside one scope is a replay; test (§6.4) (revision 7)                                                                                                                                                                 |
| 70  | Copilot re-review of aadc942, item 4                            | Check now has no path through an open breaker                                                                                                                                                                                                                   | `Gov.Probe` admits it as the half-open probe of both open breakers and records the outcome on both; test with both open (§6.5, §6.7) (revision 7)                                                                                                                                    |
| 71  | Codex (P2), §6.4                                                | A nil `GetBody` breaks 307/308 redirects with a body                                                                                                                                                                                                            | `GetBody` rule removed; redirects keep their body; test (§6.4) (revision 7)                                                                                                                                                                                                          |
| 72  | Codex (P2), §6.1                                                | Deleting closed entries drops fault history                                                                                                                                                                                                                     | Deletion needs empty fault history; tombstones keep consecutive faults and window counts; nine-faults test (§6.1) (revision 7)                                                                                                                                                       |
| 73  | Copilot re-review of d4ef560, item 1 (security)                 | The pooled transport can exceed `maxRetries` through a post-write HTTP/1 replay of the last permitted retry                                                                                                                                                     | Transport chosen per send (the last permitted send always single-use); a write barrier on pooled HTTP/1 connections requires a send permit before any byte; test: status retry then post-write replay (§6.4) (revision 8)                                                            |
| 74  | Copilot re-review of d4ef560, item 2 (security)                 | Protected breaker tombstones can fill storage and deny a new org                                                                                                                                                                                                | Breaker tombstones decay to 8-byte suspect markers (half-open on re-creation) after 1 h or under pressure; per-org cap of half the storage; R6 (§6.1) (revision 8)                                                                                                                   |
| 75  | Codex (P2), §6.5                                                | A misconfigured connection's TLS failures pause healthy connections to the same destination                                                                                                                                                                     | Certificate-verification and client-certificate failures count only for the connection; shared-destination test (§6.5) (revision 8)                                                                                                                                                  |
| 76  | Copilot re-review of 1a419f4, item 1 (security)                 | Breaker decay to a key-only marker resets the bucket and retry debt                                                                                                                                                                                             | Every quantity has a floor; a marked key restarts at the most restrictive state (half-open, bucket at `−capacity`, retry budgets at −10), never more permissive than the tombstone (§6.1, §6.4) (revision 9)                                                                         |
| 77  | Copilot re-review of 1a419f4, item 2 (security)                 | Retry debt never recovers, so closed-breaker tombstones with debt can fill storage                                                                                                                                                                              | Retry debt recovers with time to zero; any tombstone, not only breaker ones, decays under pressure; floors bound debt (§6.1, §6.4) (revision 9)                                                                                                                                      |
| 78  | Codex (P2), §6.1                                                | A new bucket at exactly the reserve can't serve the first `Reserve`                                                                                                                                                                                             | New entries start at 25 % + one reservation chunk; first-call test (§6.1) (revision 9)                                                                                                                                                                                               |
| 79  | Codex (P2), §6.1                                                | A leftover consecutive-fault count never clears, so tombstones pile up                                                                                                                                                                                          | Consecutive faults counted within the 30 s window; any tombstone decays under pressure (§6.1, §6.5) (revision 9)                                                                                                                                                                     |
| 80  | Copilot re-review of 83fe747, item 1 (security)                 | Replay debt can be discarded past the floors and forgiven by time                                                                                                                                                                                               | Retry budgets are never negative (governor retries and HTTP/1 post-write replays need tokens or a permit beforehand); only provably unprocessed replays are charged after the fact, to buckets only, with the overage past the floor bounded and accepted as R4 (§6.4) (revision 10) |
| 81  | Copilot re-review of 83fe747, item 2 (security), and Codex (P2) | Marker restore as half-open can shorten a breaker cool-down                                                                                                                                                                                                     | Marked keys restart open with the maximum 5 min cool-down from re-creation; test right after a maximum-cool-down failure (§6.1) (revision 10)                                                                                                                                        |
| 82  | Copilot re-review of 83fe747, item 3                            | An 8-byte key hash can't enforce the per-org ring cap                                                                                                                                                                                                           | 16-byte markers carry the org ID; per-org counts; overwrite only from the org holding the most (§6.1) (revision 10)                                                                                                                                                                  |
| 83  | Copilot re-review of 83fe747, note                              | Bucket recovery takes 85 s, not 75 s, with the reservation chunk                                                                                                                                                                                                | Corrected (§6.1) (revision 10)                                                                                                                                                                                                                                                       |
| 84  | Codex (P2), §6.4                                                | The dialer-level write barrier blocks TLS handshakes and proxy `CONNECT`                                                                                                                                                                                        | The barrier starts unarmed and gates only the first write after each `GotConn`; HTTPS and `CONNECT` tests (§6.4) (revision 10)                                                                                                                                                       |
| 85  | Copilot re-review of 7df778d, item 1 (security)                 | A full marker ring with every org below its fair share can't free space                                                                                                                                                                                         | Tombstones and markers removed; eviction only from the org holding the most above its fair share, so an org below its share is always admitted (§6.1) (revision 11)                                                                                                                  |
| 86  | Copilot re-review of 7df778d, item 2 (security)                 | Marker decay can pause healthy connections of another org                                                                                                                                                                                                       | No markers; another org's state is never evicted; an over-share org's own idle entries come back as new entries (closed, never paused); accepted loss R6 (§6.1) (revision 11)                                                                                                        |
| 87  | Copilot re-review of 7df778d, item 3                            | Go's HTTP/2 transport allows seven re-sends, not six                                                                                                                                                                                                            | R4 and §6.4 corrected; boundary test (revision 11)                                                                                                                                                                                                                                   |
| 88  | Codex (P2), §6.3                                                | The deadline starts inside `Gov.Do`, after admission and token waits                                                                                                                                                                                            | One deadline per query created before `Gov.Admit` and token acquisition, passed into `Gov.Do`; tests (§6.3) (revision 11)                                                                                                                                                            |
| 89  | Codex (P2) and Copilot re-review of 6f78d84, item 1 (security)  | The 64-entry minimum share leaves no victim; arrival changes shares                                                                                                                                                                                             | Share `floor(capacity / orgs)` with the newcomer and no minimum; guarantees stated against the recomputed share; tests for 2 048 orgs and for ten orgs at 1 000 plus an eleventh (§6.1) (revision 12)                                                                                |
| 90  | Copilot re-review of 6f78d84, item 2 (security)                 | Evicting a destination entry resets its aggregate bucket, so churn amplifies the upstream rate                                                                                                                                                                  | Destination entries evictable only once their bucket has recovered; otherwise admission to a new destination waits or fails with `budget=destination`; repeated-eviction test (§6.1) (revision 12)                                                                                   |
| 91  | Copilot re-review of a7d629e (security)                         | An over-share org whose surplus is all pinned leaves no eligible victim, so a newcomer is denied                                                                                                                                                                | Overflow allowance equal to the process in-use bound (1 280); the table returns to nominal size at the next eligible eviction; regression test with 1 279 pinned entries (§6.1) (revision 13)                                                                                        |
| 92  | Copilot re-review of 0eaab03, item 1                            | The overflow never drains (evict-then-insert keeps the size), and REL-GOV-09 still says 10 000                                                                                                                                                                  | Extra eviction per insertion and a 10 s sweep while above nominal; nominal 10 000, hard cap 11 280 in the RFC and REL-GOV-09 (§6.1) (revision 14)                                                                                                                                    |
| 93  | Copilot re-review of 0eaab03, item 2 (security)                 | Admission isn't atomic; concurrent arrivals can exceed the cap or evict protected orgs                                                                                                                                                                          | One critical section per creation (shares, victim or overflow, eviction, insertion) under the table mutex; concurrent-arrival test (§6.1) (revision 14)                                                                                                                              |
| 94  | Codex (P2), §6.1                                                | Pinned over-share org blocks admission (200 pinned, 100×98 idle)                                                                                                                                                                                                | Covered by row 91's overflow; this case added to the tests (revision 14)                                                                                                                                                                                                             |
