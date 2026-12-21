# RFC 0011: Upstream call governor (concurrency, rate limits, bounded retries, circuit breaker)

| Field          | Value                                                                                                                                                                                                                                         |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 3)                                                                                                                                                                                                                            |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                                             |
| Created        | 2026-12-21                                                                                                                                                                                                                                    |
| Area           | reliability, scalability, http, sql, security, observability, ui                                                                                                                                                                              |
| Requirements   | [reliability.md](../requirements/reliability.md) `REL-GOV-01`…`REL-GOV-16`, all `Proposed (RFC 0011)`; refines HTTP-FR-07, SCL-FR-03, REL-FR-03, HTTP-NFR-04 and REL-FR-04                                                                    |
| Related        | REL-FR-01, REL-FR-05, REL-NFR-01, REL-NFR-03, SQL-NFR-03, HTTP-NFR-01, SEC-FR-01, SEC-FR-07, SEC-FR-09, AUD-FR-04, OBS-FR-02/03/04/06, OBS-NFR-01, SCL-NFR-03; RFC 0001 (#61), RFC 0004 (#69), RFC 0008 (#74), RFC 0009 (#78), RFC 0010 (#79) |
| Decision owner | Repository owner                                                                                                                                                                                                                              |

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
| U4  | Dashboard viewer | The vendor deploys and returns `503` with `Retry-After: 2` for a few seconds; the panel waits ~2 s, retries once and renders. An alert evaluation in that window succeeds.                                                                |
| U5  | Operator         | The vendor is down; once the breaker opens, panels fail at once with "paused after repeated upstream failures" and each replica sends one probe per cool-down (30 s rising to 5 min); alert rules still run, bounded by slots and tokens. |
| U6  | Server admin     | Sets `GF_PLUGIN_MAX_CALLS_PER_MINUTE=1200` so no connection editor can configure more.                                                                                                                                                    |
| U7  | Connection admin | Lowers a connection's concurrency to 2 for a fragile internal API, in the connection's "Limits" section.                                                                                                                                  |
| U8  | Manifest author  | A `POST /search` query is read-only; the author declares `retry: { idempotent: true }` on it so it is retried like a `GET`; the publish review flags the change.                                                                          |
| U9  | Connection admin | Fixes a wrong base URL on a paused connection; Save & test probes the new destination at once instead of waiting out the cool-down.                                                                                                       |

## 6. Proposal

### 6.1 Where the governor sits

A new package `pkg/governor` owns the state; `pkg/plugin` calls it where attempts start:

- **HTTP:** `doJSON` (`pkg/plugin/response.go`) is the only upstream send site (queries at
  `datasource.go:253`, health check at `datasource.go:334`; RFC 0009 makes it the binding-check site
  too). It becomes `d.send(ctx, req, policy)`, which calls `Gov.Do` (§6.7): deadline, breakers, connection,
  destination and process slots, buckets, `client.Do`, release, classify, maybe retry. RFC 0008's OAuth2 token requests go through the same
  helper and are attempts on the connection (their own destination for the aggregate limits).
- **Redirect hops** are attempts: `redirectPolicy` (`redirect.go`) admits each hop it allows against
  the connection bucket **and the hop target's own destination** (revision 3): it checks that
  destination's breaker, takes a token from its bucket and, when the target is another destination than
  the attempt already holds, a slot of its aggregate concurrency (with the alert reserve, §6.3), all
  **non-blocking** (no wait inside `CheckRedirect`, because the hop already holds the attempt's
  connection slot). Any of them unavailable, and the hop fails with `budget=rate`, `budget=destination`
  or the breaker refusal, none of which is a fault. Destination slots taken by hops are released when
  the attempt ends. So connections that start at different origins can't all redirect to one upstream
  and bypass its aggregate limits. A retry after
  a redirected attempt starts again from a clone of the **original** request (URL, headers, body bytes),
  never from `resp.Request` (RFC 0010 §6.6's per-hop rule, made general).
- **SQL:** the exported `sqlrun.(*DB).Query` (`pkg/sqlrun/query.go:32`) and the health check
  (`pkg/sqlrun/health.go`) are the governed entry points: `sqlQuery` (`pkg/plugin/sql.go:81`) and the SQL
  health path call them through `Gov.Do`. Inside `sqlrun`, `db.Conn`, `BeginTx`, `QueryRowContext` and
  `PingContext` stay as they are. SQL slots are capped at `MaxOpenConns` (10), so the governor's queues,
  not `database/sql`'s unbounded pool queue, do the waiting.
- **Bypass lint test** (G1, REL-GOV-12): a Go AST test over all of `pkg/` fails if any of
  `(*http.Client).Do`, `http.Get`/`Post`/`Head`, `http.DefaultClient`, a `RoundTrip` call, `doJSON`,
  `sqlrun.(*DB).Query` or `sqlrun.(*DB).Check` is called outside the governed helpers, with an explicit
  allow-list for the calls that reach Grafana itself, not an upstream: the registry client
  (`pkg/plugin/registry.go`, `pkg/registry/grafana.go`). Inside `pkg/sqlrun` only `Query` and `Check`
  may open statements (also checked).

**State lives outside the instance.** The SDK's instance manager disposes and recreates the instance on
every settings save; per-instance state would double in-flight counts during a save and let a writer
reset a drained bucket by saving. State is therefore kept in a **process-wide registry**:

- one entry per connection, keyed by `(orgID, datasourceUID)`: the resizable slot semaphore and its
  queues, the bucket, the retry budget, the per-connection breaker and a hash of the upstream-affecting
  settings (base URL, auth type, TLS, proxy, SQL target and the RFC 0009 binding digests when present);
- one entry per destination, keyed by `(orgID, destination)`: an aggregate bucket, an aggregate slot
  count and an aggregate breaker shared by every connection that reaches it (REL-GOV-15);
- process-wide caps on total in-flight attempts (default 256, `GF_PLUGIN_MAX_INFLIGHT`) and total
  waiters (default 1 024).

Every gate (connection slots and bucket, destination slots and bucket, process in-flight and waiter
caps) keeps the same **alert reserve** of 25 % for alert-class attempts, so saturating any aggregate
gate with interactive traffic can't starve alerts (revision 3).

Limits are re-read from the new settings when an instance is created: a lower limit applies to the
next acquisition (the semaphore is a counter under a mutex, not a fixed-size `x/sync/semaphore`;
in-flight attempts finish). A **new** connection entry starts with its bucket at one quarter of its
burst and two retry tokens, so deleting and recreating a connection doesn't hand out a fresh full
budget; the destination entry is unaffected by connection churn. The per-connection breaker **resets**
when the upstream-affecting hash changes, so an admin who fixes a URL or credential isn't locked out
(U9); the destination breaker doesn't (a new destination has its own). The registry holds at most
10 000 connection entries and 10 000 destination entries; an entry is evictable only when it has no
holders or waiters, its breaker is closed and it was idle for 15 minutes. When the registry is full and
nothing is evictable, creating a new entry **fails closed**: the query fails with 503 (plugin) "too many
active connections on this server" and a metric, instead of evicting live state.

### 6.2 Limits and who sets them

| Limit                                          | Default                                        | Admin hard cap (env, from `grafana.ini` `[plugin.yesoreyeram-entire-datasource]`)     | Connection (`jsonData.limits`) | Manifest (`upstream.limits`) |
| ---------------------------------------------- | ---------------------------------------------- | ------------------------------------------------------------------------------------- | ------------------------------ | ---------------------------- |
| `requestConcurrency` (workers per `QueryData`) | 4                                              | `GF_PLUGIN_MAX_REQUEST_CONCURRENCY`, default 8                                        | —                              | —                            |
| `concurrency` (slots per connection)           | 8 (SQL: ≤ `MaxOpenConns`)                      | `GF_PLUGIN_MAX_CONNECTION_CONCURRENCY`, default 32                                    | 1…cap                          | 1…64                         |
| `callsPerMinute` (bucket per connection)       | 600                                            | `GF_PLUGIN_MAX_CALLS_PER_MINUTE`, default 6 000                                       | 6…cap                          | 6…60 000                     |
| Destination concurrency / calls per minute     | 32 / 6 000                                     | `GF_PLUGIN_MAX_DESTINATION_CONCURRENCY`, `GF_PLUGIN_MAX_DESTINATION_CALLS_PER_MINUTE` | —                              | —                            |
| Waiters per connection (interactive / alert)   | 64 / 16                                        | fixed                                                                                 | —                              | —                            |
| Alert share of slots and tokens                | 25 %, at least one slot when `concurrency ≥ 2` | fixed                                                                                 | —                              | —                            |

- **Effective value** = `min(admin cap, connection value or default, manifest value or default)`.
  Nobody below the server admin can raise a limit above the cap; the publisher can only lower what
  connections send, and the connection admin can lower it further.
- **Validation on save, clamping at run time.** Values outside the ranges above are rejected by the
  config editor and by Save & test ("Calls per minute must be between 6 and 6 000 on this server").
  The plugin can't refuse the save itself, and an admin may lower a cap after connections were saved, so
  at load a stored value above the cap is **clamped** to it with one warning per connection, and the
  Limits section says "capped by the server". Manifest values are validated against the fixed absolute
  ranges above (the TypeScript validator can't know a server's cap) and clamped the same way.
- Caps are read once per process with `os.Getenv`, as `netguard.Load` does (`pkg/netguard/policy.go:114`).
  An unparsable value, or one below the floor (1 slot, 6 calls/min), uses the default cap and logs one
  warning.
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
  `upstream` is listed under `Changes` in `Compare`; adding or changing a query's `retry.idempotent` is a
  **security-relevant** change: `Compare` lists it under a "Review" heading, the publish dialog asks for
  confirmation as it does for breaking changes (REG-FR-04), and the audit line records it (AUD-FR-04).

- Manifest headers may not set `Idempotency-Key` or `X-Idempotency-Key` (both validators): Go's
  transport silently re-sends requests carrying them on a broken reused connection, below the governor.

### 6.3 Concurrency, queueing and the alert class

- **One deadline per logical call.** `Gov.Do` derives `context.WithTimeout(ctx, connection timeout)`
  (HTTP-NFR-01, the same value `newHTTPClient` uses; for SQL the statement timeout) for the whole call:
  slot and bucket waits, every attempt and every backoff sleep. Each attempt uses what remains. A query
  therefore never takes longer than its connection timeout, retries included.
- **Per request (HTTP-FR-07).** `QueryData` runs refs through a pool of `requestConcurrency` workers.
  Each ref keeps its own `safeQuery` (panic isolation, REL-NFR-01; log and metric per ref) and
  `runCancellable` (REL-FR-05). Results go to a pre-sized slice indexed by query position and are copied
  into `response.Responses` after the pool, so there is no concurrent map write. Responses are keyed by
  `refId` as today. If the pinned SDK ships an `experimental/concurrent` helper with per-query panic
  isolation, it may be used instead (GATE-2).
- **Per connection (SCL-FR-03).** `concurrency` slots, of which the alert share is reserved: an
  alert-class attempt may take any free slot; others only a non-reserved one. Waiters queue FIFO per
  class, at most 64 interactive and 16 alert waiters per connection (bucket-delay waiters included); a
  request arriving at a full queue fails at once with `budget=concurrency` (429, downstream). Waiting
  honours cancellation and the call deadline. When a slot frees, an alert waiter is served first.
- **Order of acquisition** (no deadlock): RFC 0001's per-pipeline semaphore and RFC 0010's paginated
  query semaphore first (outer, per query), then the connection slot, then the destination slot, then
  the process slot, then the bucket tokens (revision 3). Waiting happens only for the connection slot;
  the aggregate gates are taken only by an attempt that already holds its connection slot, so
  interactive requests queued behind a connection's non-reserved slots never hold destination or
  process capacity while they wait. An aggregate gate that is full makes the attempt wait in that
  gate's own bounded queue (alert waiters first, alert reserve kept) up to the call deadline. Retries
  keep this order; redirect hops take aggregate capacity without waiting (§6.1). Slots are held per attempt and released
  during backoff and between pages or pipeline calls, so one long query can't hold the connection.
- **The alert class** is granted only on a signal a browser can't forge. Today `FromAlert`
  (`drafts.go:33-39`) is only used to **deny** drafts, where a forged header costs the forger; here it
  would **grant** priority. Gate GATE-1 (§13) verifies, on the minimum and latest supported Grafana, that
  Grafana sets `FromAlert` on alert and recording-rule queries **and** strips or overrides a
  client-sent `FromAlert` on `/api/ds/query`. If the second check fails, the alert class requires
  `FromAlert` **and** a request identity that isn't a browser user (no `PluginContext.User`, or Grafana's
  alerting service identity), whichever the gate shows to be reliable; if neither is, the alert share
  ships disabled (all queries interactive) and §15 Q6 goes back to the owner. Even when forged, the
  alert class gains only the reserved share, never more than `concurrency` or the bucket.
- **Class propagation.** The class travels in the context, so RFC 0001 pipeline steps and RFC 0010 pages
  of an alert query are alert-class attempts too.

### 6.4 Bucket, retries and `Retry-After`

**Bucket.** One token bucket per connection (and one per destination), refilled at
`callsPerMinute/60` per second, capacity `callsPerMinute` (one minute of budget, RFC 0001's capacity).
It is a small own implementation with an injected clock (~80 lines), because it needs two things
`x/time/rate` doesn't give atomically: a **reserved alert share** (interactive attempts can't take a
token when the level is below 25 % of capacity) and chunked reservations. Rules:

- A single attempt takes one token, waiting at most until the call deadline minus 500 ms; if the wait
  would be longer it fails with `budget=rate` (429, downstream) **without sending**.
- Multi-call callers (RFC 0001 steps, RFC 0010 page runs) call `Reserve(n)`, which succeeds only if
  the tokens are available **now** (no waiting, RFC 0001's rule) and `n` is at most 10 % of capacity;
  larger runs reserve in chunks. Attempts made under a reservation consume it (`WithReservation`, §6.7)
  and don't take another token; unused tokens are refunded, never above capacity.
- RFC 0001's own per-step retry allowance and the governor's retry budget both apply; a retry needs
  both.

**Which requests retry.**

- HTTP `GET` and `HEAD`; `POST` only when the query declares `retry.idempotent: true` (U8). The health
  request follows the same rule as a query (it may be a `POST`). A `POST` body is resent from the bytes
  already rendered (`req.GetBody`), never re-rendered.
- Outcomes: status 429, 502, 503, 504; or a transport error **before the request was written**, detected
  with `httptrace` (`WroteRequest` not yet called: dial, TLS handshake or connection-reset errors).
  After `WroteRequest`, a timeout or reset is **not** retried (the upstream may be working on it).
- **Never retried:** host-policy refusals (`netguard.IsBlocked`, `pkg/netguard/dialer.go`), binding
  refusals (RFC 0009), `secret_in_redirect` and redirect-policy refusals, "stopped after N redirects",
  `errResponseTooLarge`, budget and breaker refusals, cancellations.
- SQL statements are **not** retried by the governor: `database/sql` already retries
  `driver.ErrBadConn` on a fresh connection before a statement is sent; anything later may have run.

**How many and when.**

- At most `maxRetries` (default 2, the manifest may lower) per logical call.
- Backoff: full jitter, `random(0, min(4 s, 250 ms × 2^n))`, from an injected random source.
- `Retry-After` (delta-seconds or HTTP-date, RFC 9110 §10.2.3) on 429 or 503 replaces the backoff only
  when it is at most **10 s** and fits the call's remaining deadline minus 500 ms. Any larger value means
  **don't retry**: the query fails at once with the upstream's status and "the API asked to retry after
  N s" (for example 120 s) (the number only, never the header text). A negative or unparsable value is ignored and the
  normal backoff applies.
- Each retry takes a slot and a token like any attempt (no slot is held while sleeping) and passes the
  breaker.
- **Retry budget**: per connection; each first attempt deposits 0.1 token (cap 10), each retry withdraws
  1; a new entry starts with 2 tokens. With no token, a failing attempt returns its own error. Retries
  stay at about 10 % of traffic over time.
- The body of a response that will be retried is drained up to 64 KiB and closed.

**Every retry is a full send.** It goes through the same `d.send`: RFC 0009's `checkBinding` (when it
lands), the host-policy dialer (dial-time SSRF check), the redirect policy and the response limit.
Nothing from the failed response (no `Location`, no header) changes the retried request. Go's transport
may still re-send an idempotent request on a broken **reused** connection before any byte was written
(residual R4); the governor doesn't see those, and they never carry a body the governor wouldn't retry.

### 6.5 Circuit breaker (REL-FR-04)

States per connection (and per destination): `closed` → `open` → `half-open` → `closed`.

- **Faults.** HTTP: transport errors, timeouts, 5xx and 429 responses. SQL: connection-level errors
  only (dial, TLS, authentication-handshake and `driver.ErrBadConn` errors); statement errors and
  statement timeouts depend on the query and don't count. **Not counted:** 4xx other than 429, every
  refusal that didn't reach the upstream (host policy, binding, budget, breaker), cancellations, and
  every draft run.
- **Opening.** A rolling 30 s window (10 buckets) with at least 20 attempts and ≥ 50 % faults, or 10
  consecutive faults.
- **Open.** Interactive attempts fail at once with 503, `downstream`, and the static message
  `connection paused after repeated upstream failures` (no host, no countdown; the next check time is in
  `limits-status`). The cool-down starts at 30 s and doubles after each failed probe up to 5 min.
- **Alert-class attempts are never refused by the breaker.** They are bounded by slots, the alert share
  and the bucket, and their outcomes still count. So a viewer who drives the upstream into errors with a
  heavy query can pause dashboards, not alert rules (G3, residual R2).
- **Half-open.** After the cool-down one interactive attempt is admitted as the probe (an alert attempt
  may serve as one at any time). Only an **actual upstream response that isn't a fault** closes the
  breaker; a fault reopens it with the doubled cool-down. A probe that ends without reaching the
  upstream (refusal, cancellation, slot or bucket denial) returns the probe permit and the breaker stays
  half-open.
- **Check now.** A datasource resource `POST check-now` runs the **published** manifest's health
  request as the probe, at most once per 10 s per connection; it doesn't reset the cool-down doubling.
  It answers callers with `datasources:write` on the connection, checked through Grafana's authorization
  API (fail closed), as `credential-status` in RFC 0009. Save & test by such a caller does the same.
  Drafts never change breaker state and are refused while it is open. A manifest without a health
  request makes Check now admit the next interactive query as the probe.
- **Granularity.** Per connection and per destination, not per path (§15 Q3).

### 6.6 Errors and frames

| Refusal                | Status               | Error source | Message (no host, path or value)                                                           |
| ---------------------- | -------------------- | ------------ | ------------------------------------------------------------------------------------------ |
| Queue full             | 429                  | downstream   | `connection busy: too many queries waiting (budget=concurrency)`                           |
| Bucket                 | 429                  | downstream   | `connection rate limit reached: <effective callsPerMinute> calls per minute (budget=rate)` |
| Destination limit      | 429                  | downstream   | `upstream rate limit for this server reached (budget=destination)`                         |
| Breaker open           | 503                  | downstream   | `connection paused after repeated upstream failures`                                       |
| Registry full          | 503                  | plugin       | `too many active connections on this server`                                               |
| Process cap            | 429                  | downstream   | `server busy: too many upstream calls in flight (budget=process)`                          |
| `Retry-After` too long | upstream status      | downstream   | `the API asked to retry after N s`                                                         |
| Retries exhausted      | last upstream status | downstream   | the last attempt's existing error (redacted as today) plus `after N retries`               |

The `budget=` vocabulary extends RFC 0001's. Messages are static per reason (a changing countdown would
churn alert error text). Successful frames that needed retries carry `meta.custom.attempts`; when
OBS-FR-04 notices exist, an `info` notice "Retried 1 time after 503". Frames never carry `Retry-After`
text or upstream headers.

### 6.7 Interfaces

```go
package governor

type Class uint8 // Interactive, Alert, Draft

type Limits struct{ Concurrency, CallsPerMinute, MaxRetries int }

// For returns the connection's governor, creating it on first use; it fails
// closed when the registry is full and nothing is evictable.
func For(conn ConnKey, settingsHash [32]byte, l Limits) (*Gov, error)

// Do runs one logical call under one deadline: breakers, connection,
// destination and process slots, buckets, attempt, classification and retries. attempt is
// called once per try with a fresh clone of the original request.
func (g *Gov) Do(ctx context.Context, dest Dest, p RetryPolicy,
    attempt func(ctx context.Context) (Outcome, error), opts ...Option) error

// Reserve takes n tokens now (n ≤ 10 % of capacity) or fails; attempts made
// with WithReservation(r) consume them; Release refunds the rest.
func (g *Gov) Reserve(ctx context.Context, dest Dest, n int) (*Reservation, error)

func (g *Gov) Status() Status // state, next probe, in-flight, waiters, limits; no values
```

The class comes from the context (`governor.WithClass`), set once in `QueryData`.

`GET limits-status` (datasource resource) returns the breaker state, the next probe time and the
effective limits with the party that set each, to callers with `datasources:read` on the connection;
in-flight and waiter counts (which reveal other users' activity) only to callers with
`datasources:write`. Both checks go through Grafana's authorization API, fail closed (RFC 0004). It
reveals no host or value.

### 6.8 Interaction with other RFCs

- **RFC 0001 (#61):** CMP-FR-14's per-connection calls-per-minute bucket **is** this bucket (capacity =
  the budget, reservations fail at once, default 600, hard limit 6 000 from the same env cap). Amendments
  for #61: the setting moves to `jsonData.limits.callsPerMinute` (the old key is read as an alias); step
  reservations are `Reserve` chunks of at most 10 % of capacity; attempts consume them through
  `WithReservation`; both the step's 10 % retry allowance and this RFC's retry budget must hold; the
  pipeline semaphore is acquired before the governor's slots.
- **RFC 0010 (#79):** the per-connection page bucket is this bucket and the "4 paginated queries in
  flight" semaphore sits outside the governor's slots; page runs reserve in chunks; HTTP-PAG-19's "the
  stricter limit applies" holds because both apply. Pages and their redirect hops are attempts.
- **RFC 0009 (#78):** retries call `checkBinding` like any send; the binding digests feed the settings
  hash that resets the per-connection breaker.
- **RFC 0008 (#74):** token requests are attempts on the connection and on the token endpoint's
  destination.
- **RFC 0004 (#69):** the alert share answers "multiple users can starve alert fetches" for upstream
  calls.
- **RFC 0007 (#73):** a later amendment could share bucket state across replicas through the store.

## 7. Security considerations

**Assets:** upstream availability and the organisation's API quota; Grafana's goroutines, sockets and
memory; alert evaluation; credentials sent on retries. **Actors:** viewers and editors running
dashboards, alert rules, manifest publishers, connection admins (datasource writers), registry editors,
server admins, a hostile or broken upstream, a network attacker.

| #   | Threat                                                                                                                                             | Mitigation                                                                                                                                                                                                                    | Requirement        |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------ |
| T1  | A hostile upstream sends `Retry-After: 86400` or an endless body on a 503 to hold goroutines and slots.                                            | `Retry-After` over 10 s means no retry; no slot held while sleeping; retried bodies drained ≤ 64 KiB; one deadline per logical call.                                                                                          | REL-GOV-06         |
| T2  | Retries multiply an outage or let Grafana amplify load against a third party.                                                                      | Max 2 retries, full jitter, retry budget ≈ 10 %, every retry takes a token, breaker stops interactive traffic, destination and process caps.                                                                                  | REL-GOV-05, 07, 15 |
| T3  | A retried non-idempotent `POST` duplicates a side effect.                                                                                          | Only `GET`/`HEAD` by default; `POST` only with `retry.idempotent: true`, flagged in the publish review and audited; no retry after the request was written; `Idempotency-Key` headers refused so the transport can't re-send. | REL-GOV-05, 13     |
| T4  | A retry or redirect sends credentials where the first attempt couldn't go.                                                                         | A retry is a clone of the original request through the same send path (binding, dial-time host policy, redirect policy); nothing from the failed response is used; policy refusals are never retried.                         | REL-GOV-08         |
| T5  | Many waiters or connections exhaust memory or goroutines.                                                                                          | Bounded per-class queues (bucket waits included), process-wide in-flight and waiter caps, bounded registry that fails closed, 4 workers per request; goleak tests.                                                            | REL-GOV-03, 09, 15 |
| T6  | Dashboard load starves alert evaluation.                                                                                                           | Alert share of slots and tokens, a separate alert queue, alert waiters served first, alerts never refused by the breaker.                                                                                                     | REL-GOV-04         |
| T7  | A browser forges `FromAlert` to take the alert share.                                                                                              | Gate GATE-1 verifies Grafana strips client-sent `FromAlert`; otherwise the class also requires a non-browser identity, or the share ships disabled; a forger gains at most the reserved share.                                | REL-GOV-04         |
| T8  | A datasource writer or publisher raises limits above what the server admin allows.                                                                 | Effective limit is the minimum of admin cap, connection and manifest; caps only from the server environment; over-cap values refused on save and clamped at load.                                                             | REL-GOV-02         |
| T9  | A publisher sets tiny limits (or `maxRetries: 0`) to degrade every connection of a manifest.                                                       | Floors (1 slot, 6 calls/min); changes listed in `Compare` and audited; the publisher can already break queries outright.                                                                                                      | REL-GOV-02, 13     |
| T10 | A writer resets protection by saving settings or deleting and recreating a connection, or multiplies limits with many connections to one upstream. | State outside the instance; new entries start with a quarter bucket and two retry tokens; destination limits and breaker shared across connections; process caps.                                                             | REL-GOV-09, 15     |
| T11 | Filling the state registry evicts other connections' drained state or grows memory.                                                                | Entries with holders, waiters or an open breaker are never evicted; when full and nothing is evictable, new entries fail closed.                                                                                              | REL-GOV-09         |
| T12 | A viewer drives the upstream into 5xx or timeouts with a heavy query to open the breaker and deny service.                                         | Alert attempts are never refused by the breaker; SQL statement errors and timeouts don't count; the pause affects only interactive queries for at most the cool-down (residual R2).                                           | REL-GOV-07         |
| T13 | A draft (other URL) succeeds as a probe and closes the published connection's breaker.                                                             | Drafts never change breaker state; Check now probes with the published health request.                                                                                                                                        | REL-GOV-07         |
| T14 | Errors or `limits-status` reveal hosts, paths, upstream header text or other users' activity.                                                      | Static value-free messages; `Retry-After` reduced to a number; status requires `datasources:read`, activity counts `datasources:write`, fail closed.                                                                          | REL-GOV-10         |
| T15 | Metric labels by connection or URL blow up cardinality.                                                                                            | Labels `manifest` and bounded enums only (OBS-NFR-01).                                                                                                                                                                        | REL-GOV-11         |
| T16 | Parallel refs race on shared state.                                                                                                                | Results in a pre-sized slice copied after the pool; per-ref records; `-race` tests; registry resolve already single-flight (SCL-FR-01).                                                                                       | REL-GOV-01         |
| T17 | A new code path sends without the governor.                                                                                                        | Governed helpers only; AST lint over `pkg/` with an explicit allow-list for Grafana API calls.                                                                                                                                | REL-GOV-12         |

**Residual risks.** R1: limits are per replica; N replicas allow N × the limit (documented, shown on the
bundled dashboard). R2: a viewer who can make the upstream fail can pause interactive queries on that
connection for a cool-down; alerts keep running. R3: an upstream that answers 200 with an error body is
invisible to the breaker. R4: Go's transport re-sends idempotent requests on a broken reused
connection before any byte is written; these aren't counted.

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

- `entire_upstream_attempts_total{manifest, kind="first|retry", outcome="ok|fault|client_error"}`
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
  pipeline fan-out and a paginated query on one connection don't deadlock (`-race`).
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
| 2     | Retries (`Retry-After`, budget, idempotency, `Idempotency-Key` refusal); manifest `upstream` and `retry` in schema, validators and `Compare`, behind the admin switch `features.upstreamManifest` (as RFC 0010's `features.paginationLink`); manifest limits join the minimum; Test-tab attempts list. Default switches to `enforce`.                                                                                                                                                                                  | REL-GOV-02 (manifest part), 05, 06, 08, 13                   |
| 3     | Breaker (connection and destination), `limits-status`, `check-now`, Paused badge, bundled dashboard row, e2e, docs.                                                                                                                                                                                                                                                                                                                                                                                                    | REL-GOV-07, 09/11/15 (breaker parts), 10, 14                 |

**Upgrades.** Observe mode means no working high-volume connection starts failing on upgrade; the
release notes point admins at `entire_upstream_refused_total{mode="observe"}` and the env caps before enforcement. An older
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

| #   | Question                                                        | Decision and reasons                                                                                                                                                           |
| --- | --------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Q1  | Retry `POST` by default?                                        | **No** (stricter). A duplicated write is worse than a failed panel; authors opt in per query, and the opt-in is reviewed and audited.                                          |
| Q2  | Should draft runs bypass an open breaker?                       | **No.** Drafts are refused while it is open and never change its state; repair goes through Check now or Save & test with the published health request.                        |
| Q3  | Breaker per connection, per destination, per path or per query? | **Per connection and per destination.** Per destination stops connection churn from bypassing it; per path is a later option.                                                  |
| Q4  | May a datasource writer raise limits above the default?         | **Yes, up to the admin cap.** The cap is the server admin's statement of Grafana's capacity; destination limits stop many connections from multiplying it.                     |
| Q5  | Where does state live, and when does it reset?                  | **Process-wide registry**, not the instance. The connection breaker resets on upstream-affecting settings changes (repair); buckets, retry budget and destination state don't. |
| Q6  | Alert share size and signal?                                    | **25 %** of slots and tokens, at least one slot when concurrency ≥ 2, granted only on the gate-verified signal (§6.3); disabled if none is reliable.                           |
| Q7  | Enforce the bucket on upgrade?                                  | **Observe for one release**, then enforce: a 600/min default would otherwise turn working high-volume connections into 429s without warning.                                   |

## 16. Review log

| #   | Reviewer                                        | Finding                                                                                                                                                                                                                                                         | Resolution                                                                                                                                                                                                                                      |
| --- | ----------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (H1)                         | `FromAlert` would grant priority on an unverified header                                                                                                                                                                                                        | Gate GATE-1 also checks client-sent `FromAlert` is stripped; fallback to a non-browser identity, else share disabled; T7 (§6.3, §13)                                                                                                            |
| 2   | security-architect (H2)                         | Policy refusals are dial errors and would be retried; "written" undetectable; transport re-sends `Idempotency-Key` requests; health may be `POST`                                                                                                               | Explicit never-retried list; `httptrace` `WroteRequest`; `Idempotency-Key` headers refused, R4; health follows the query rule (§6.2, §6.4)                                                                                                      |
| 3   | security-architect (H3)                         | Delete/recreate resets state; K connections give K× limits; pinned entries fill the registry                                                                                                                                                                    | New entries start drained; destination limits and breaker; process caps; registry fails closed when nothing is evictable; T10, T11, REL-GOV-15 (§6.1)                                                                                           |
| 4   | security-architect (H4)                         | A viewer can open the breaker and deny alerts                                                                                                                                                                                                                   | Alert attempts never refused by the breaker; SQL statement errors don't count; T12, R2 (§6.5)                                                                                                                                                   |
| 5   | security-architect (M1)                         | Alert share covers slots but not the bucket; big reservations; bucket waiters outside the queue                                                                                                                                                                 | 25 % token reserve; `Reserve` ≤ 10 % of capacity in chunks; bucket waiters count against the queues (§6.3, §6.4)                                                                                                                                |
| 6   | security-architect (M2)                         | A draft probe can close the breaker; Check now unspecified                                                                                                                                                                                                      | Drafts never change breaker state; `POST check-now` with the published health request, `datasources:write`, fail closed, no doubling reset; T13 (§6.5)                                                                                          |
| 7   | security-architect (M3), system-design (10)     | Bypass lint targets the wrong methods and would flag registry calls                                                                                                                                                                                             | Lint over `pkg/` on the real send methods and `sqlrun.Query`/`Check`, allow-list for Grafana API calls; token fetches governed (§6.1)                                                                                                           |
| 8   | security-architect (M4)                         | `retry.idempotent` change listed as ordinary                                                                                                                                                                                                                    | Security-relevant: publish review confirmation and audit (§6.2)                                                                                                                                                                                 |
| 9   | security-architect (L1)                         | `Retry-After` > 1 day ignored but 120 s fails                                                                                                                                                                                                                   | Any value over 10 s means no retry (§6.4)                                                                                                                                                                                                       |
| 10  | security-architect (L2), system-design (6)      | Rejecting at load contradicts min and breaks connections when a cap is lowered                                                                                                                                                                                  | Refuse on save, clamp at load with a warning and "capped by the server"; manifest ranges absolute; cap below floor uses default (§6.2)                                                                                                          |
| 11  | security-architect (L3), system-design (9)      | Redirect token rule unspecified; retries after redirects                                                                                                                                                                                                        | Non-blocking token in `CheckRedirect`, not a fault; retries clone the original request; test (§6.1)                                                                                                                                             |
| 12  | security-architect (L4)                         | `limits-status` reveals other users' activity                                                                                                                                                                                                                   | Activity counts only to `datasources:write`; state to `datasources:read`; fail closed (§6.7)                                                                                                                                                    |
| 13  | security-architect (L5)                         | Residual risks missing                                                                                                                                                                                                                                          | R2 and R4 added; R1 kept (§7)                                                                                                                                                                                                                   |
| 14  | system-design (1)                               | No query deadline exists to measure against                                                                                                                                                                                                                     | One `context.WithTimeout` per logical call in `Gov.Do`; 503-loop test (§3.1, §6.3)                                                                                                                                                              |
| 15  | system-design (2)                               | Bucket burst can't serve reservations; RFC 0001 differences hidden; double charging                                                                                                                                                                             | Capacity = one minute (RFC 0001's); immediate chunked `Reserve`; `WithReservation`; one key with alias; amendments listed (§6.4, §6.8)                                                                                                          |
| 16  | system-design (3)                               | Half-open closes on refusals and leaks the permit on cancel                                                                                                                                                                                                     | Only a non-fault upstream response closes; permit returned otherwise; tests (§6.5)                                                                                                                                                              |
| 17  | system-design (4)                               | Keeping an open breaker across saves blocks repair                                                                                                                                                                                                              | Connection breaker resets on an upstream-affecting settings hash change; destination breaker doesn't; writers may Check now; U9 (§6.1, §6.5)                                                                                                    |
| 18  | system-design (5)                               | Rolling-upgrade claim wrong; manifest limits in phase 1                                                                                                                                                                                                         | Admin switch as RFC 0010; older replicas fail closed; manifest part of REL-GOV-02 in phase 2 (§13)                                                                                                                                              |
| 19  | system-design (7)                               | Alerts refused at a full shared queue                                                                                                                                                                                                                           | Separate alert queue of 16 (§6.3)                                                                                                                                                                                                               |
| 20  | system-design (8)                               | Semaphore lifecycle unspecified                                                                                                                                                                                                                                 | Resizable counter in the registry entry; eviction skips holders and waiters; tests (§6.1, §10)                                                                                                                                                  |
| 21  | system-design (9)                               | Retry budget start, nesting order                                                                                                                                                                                                                               | Starts at 2 tokens; acquisition order stated; deadlock test (§6.3, §6.4)                                                                                                                                                                        |
| 22  | system-design (11)                              | Alert class must reach pipeline steps and pages                                                                                                                                                                                                                 | Class in the context (§6.3, §6.7)                                                                                                                                                                                                               |
| 23  | system-design (12)                              | Enforcing 600/min on upgrade is a behaviour change                                                                                                                                                                                                              | Observe mode for one release; REL-GOV-16; Q7 (§13)                                                                                                                                                                                              |
| 24  | system-design (low: observability, testing, UX) | Missing `class` label and `retry_budget`; injected sleeper and random; editor can't know caps before save; countdown churns alert text                                                                                                                          | Labels and reasons added, refusal logs rate-limited; injected clock, sleeper, random; unsaved-connection copy; static messages, next check in `limits-status` (§6.6, §8, §9, §10)                                                               |
| 25  | web research                                    | Grafana plugin docs (`llms.txt`) could not be fetched in this run                                                                                                                                                                                               | Platform behaviour this design rests on is stated as phase 0 gates GATE-1…GATE-3, per the RFC process                                                                                                                                           |
| 26  | rfc-consistency-reviewer                        | Acquisition order differs between §6.1 and §6.3; rows in phases before their mechanisms; undefined `would refuse` metric; wrong code lines; example numbers in static messages; process-cap refusal undefined; goal and gate IDs collide; REL-GOV-03/07 wording | All fixed: order unified; phase rows moved; metric named; `datasource.go:182-184`, `policy.go:114`; placeholders; process-cap row and reason; gates renamed GATE-1…3; rows aligned                                                              |
| 27  | Codex (P1), §6.3                                | Interactive traffic can fill destination or process capacity, so the connection-level alert share doesn't protect alerts; destination-before-connection order makes waiters hoard aggregate slots                                                               | Alert reserve of 25 % at every gate (destination slots and bucket, process caps); order changed to connection, destination, process, tokens, with waiting only for the connection slot before aggregates; test (§6.1, §6.3, §10, REL-GOV-04/15) |
| 28  | Codex (P1), §6.1                                | A cross-origin redirect hop doesn't check the target's destination limits or breaker                                                                                                                                                                            | Each hop checks the target destination's breaker and takes its bucket token and, for a new destination, an aggregate slot, non-blocking; test with several origins redirecting to one capped destination (§6.1, §10, REL-GOV-15)                |
