# RFC 0010: HTTP pagination with bounded page loops and destination-checked next links

| Field          | Value                                                                                                                                                                        |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 1)                                                                                                                                                           |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                            |
| Created        | 2026-12-21                                                                                                                                                                   |
| Area           | manifest, http, security, observability, ui                                                                                                                                  |
| Requirements   | [http-connector.md](../requirements/http-connector.md) `HTTP-PAG-01`…`HTTP-PAG-14`, all `Proposed (RFC 0010)`; refines MAN-FR-13 and HTTP-FR-08                              |
| Related        | HTTP-FR-01, HTTP-FR-05, HTTP-NFR-01, HTTP-NFR-02, HTTP-NFR-04, SEC-FR-07, SEC-FR-10, AUTH-NFR-02, REL-FR-05, OBS-FR-01/02/05; RFC 0001 (#61), RFC 0003 (#66), RFC 0009 (#78) |
| Decision owner | Repository owner                                                                                                                                                             |

## 1. Summary

Most JSON APIs return large collections a page at a time: GitHub, Jira, Okta, Stripe and OData all stop
after 30 to 1 000 items and say how to get the next page (a cursor in the body, a page or offset
counter, or a `Link: <…>; rel="next"` header). Entire sends **exactly one request per query**
(`pkg/plugin/datasource.go:243-270`), so a manifest author can only show the first page. The
requirement has been on the list since the start (MAN-FR-13, HTTP-FR-08, both P1 `Todo`) without a
design.

Pagination is also a **security-sensitive loop**: the runtime would send the connection's credentials
again and again to URLs and values that the **upstream** chooses. Done naively it lets a hostile or
compromised upstream:

- redirect the connection's credentials to another host or path through a `next` link (the existing
  redirect guard, `pkg/plugin/redirect.go`, only covers HTTP 3xx hops);
- make one query, or one alert rule evaluated every 10 s, issue unbounded requests and hold unbounded
  memory (today's 20 MiB limit, HTTP-NFR-02, is **per response**);
- inject an upstream-chosen value into the next request's path or headers.

This RFC adds an optional `pagination` block to an HTTP query with four strategies (`cursor`, `offset`,
`page`, `link`), and a runtime that:

- renders every page through the **same** `buildRequest` path as the first one, using new reserved
  template variables (`${__page.cursor}`, `${__page.offset}`, `${__page.number}`, `${__page.size}`)
  that are allowed **only in query values and the JSON body**, never in the path, headers or base URL;
- follows a `link` next URL **only** if, after resolution against the current request, it stays on the
  connection's API base (same scheme, host and port, and under the base path), carries no user info and
  no connection secret outside the API key parameter; anything else stops the query with an error
  before any request is sent (fail closed, no "drop the credentials and follow");
- bounds every query by **pages** (default 10, hard cap 100), **total bytes** across all pages (the
  connection's response limit, HTTP-NFR-02, now applies to the sum), **total time** (the connection's
  timeout, HTTP-NFR-01, now applies to the whole query) and **loop detection** (a repeated cursor or URL);
- reports truncation as a frame warning on dashboards and as an **error** in alert evaluation, so an
  alert rule never evaluates a silently partial result.

**Expected value.** Manifest authors (platform teams wrapping internal and SaaS APIs) can model the
APIs they actually have, instead of asking API owners for bigger page sizes or writing a proxy. Viewers
get complete tables and correct aggregates instead of the first 30 rows. Security and operators get a
pagination loop that can't leak credentials, can't be used for amplification beyond a stated budget and
shows up in metrics. We'll know it works when the sample manifests for a cursor API, an offset API and
a `Link`-header API (mock API server, TST-FR-05) return every row in e2e tests, the negative tests in §8
(cross-origin next link, path escape, cursor loop, byte, page and time budgets, cursor in a header)
all stop with no request reaching the trap server, and `entire_pagination_stops_total` shows the stop
reasons in the bundled dashboard.

## 2. Glossary

| Term          | Meaning                                                                                                                                                                                            |
| ------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Page          | One upstream request and its response within one query.                                                                                                                                            |
| Strategy      | How the next page is requested: `cursor`, `offset`, `page` or `link` (§5.1).                                                                                                                       |
| Page variable | A reserved template variable `${__page.*}` that the runtime sets per page (§5.2).                                                                                                                  |
| Next link     | An absolute or relative URL that the upstream names as the next page, from the `Link` header (RFC 8288, `rel="next"`) or from the body.                                                            |
| API base      | The connection's resolved base URL (`baseURL`, `pkg/plugin/urlbuild.go:21-44`): scheme, host, port and path prefix. Same meaning as RFC 0009's `apiBase` before that RFC's canonicalisation lands. |
| Stop reason   | Why the loop ended: `end` (no next page), `max_pages`, `bytes`, `time`, `loop`, `refused` (next link failed the destination check), `error` (a page failed), `cancelled`.                          |
| Truncated     | The loop stopped for `max_pages` while the upstream still announced a next page. `bytes` and `time` are errors, not truncation (§5.4).                                                             |

## 3. Motivation

- **Gap in the code.** `Datasource.query` builds one request, calls `doJSON` once and maps the body
  with `toFrame` (`pkg/plugin/datasource.go:243-270`). There is no loop, no page variable and no
  `pagination` key in the schema (`pkg/manifest/manifest.schema.json`, `additionalProperties: false`
  everywhere), so a manifest can't even describe it.
- **Requirement debt.** MAN-FR-13 ("`cursor`, `page`/`offset` and `Link` header strategies with a page
  limit") and HTTP-FR-08 are P1 for GA and have no design; the build task can't start them because the
  security questions (where may a next link point? which budget applies?) are open.
- **Credential exposure.** The redirect guard (SEC-FR-07, AUTH-NFR-02) drops credentials on a
  cross-origin **3xx** and refuses a URL that contains a secret, but a next link is not a redirect: the
  runtime builds a fresh request and `setAuth` adds the credentials again (`pkg/plugin/runtime.go:255-268`).
  A naive implementation would send the bearer token to whatever host the upstream names.
- **Budget gap.** The 20 MiB limit is per response (`pkg/plugin/response.go:63-72`) and the timeout is
  per request (`newHTTPClient` timeout). A loop of 100 pages could hold 2 GiB and take 200 minutes
  without either limit firing.
- **Alerting correctness.** Alert rules run the same backend path (HTTP-FR-10). A rule that counts open
  incidents over a paginated API sees only the first page today; with truncation it could still be wrong
  without anyone noticing, since frame notices are not shown in alert evaluation.

## 4. Goals and non-goals

**Goals**

1. Describe the four common pagination strategies declaratively in the manifest, validated identically
   in Go and TypeScript (MAN-NFR-02).
2. Keep every existing request control on every page: the method and header rules (MAN-FR-17), JSON
   body escaping (SEC-FR-10), host policy at dial time (SEC-FR-01/02), the redirect guard, redaction.
3. Never send a credential to a destination the first request would not have reached.
4. Bound pages, bytes and time per query with stated defaults and hard caps; detect loops.
5. Make pagination visible: per-page summaries in the Test tab, stop reasons in logs, metrics and traces.

**Non-goals**

- Parallel page fetching (pages are fetched one after another; offset strategies could be parallel,
  but sequential keeps the upstream load and the budgets simple). A later RFC may add it.
- Following next links to another origin, even without credentials (§10 alternative 3).
- GraphQL-specific pagination (`pageInfo.endCursor`) beyond what the generic `cursor` strategy with a
  JSON body already covers.
- Result caching across queries (SCL-FR-04) and retries (HTTP-NFR-04): both apply per page once they
  exist (§5.6) but are designed elsewhere.
- Pagination of the health request: **Save & test** always sends one request.
- SQL connectors: databases page with `LIMIT`/`OFFSET` in the statement already.

## 5. Use cases

- **U1. Cursor in the body.** Okta's or Slack's list APIs return `{"items": […], "next_cursor": "abc"}`
  and accept `?cursor=abc`. The author declares `cursor` with `next: "$.next_cursor"` and the query
  value `"cursor": "${__page.cursor}"`.
- **U2. Offset and limit.** An internal inventory API takes `?offset=0&limit=200` and returns a plain
  array. The author declares `offset` with `size: 200`; the loop stops on a short page.
- **U3. Page number with a total.** A ticketing API takes `?page=1&per_page=100` and returns
  `{"total_pages": 7, "data": […]}`. The author declares `page` with `totalPages: "$.total_pages"`.
- **U4. Link header.** GitHub's REST API returns `Link: <https://api.github.com/…&page=2>; rel="next"`.
  The author declares `link` with `source: "header"`.
- **U5. Next URL in the body.** OData (`@odata.nextLink`), JSON:API (`links.next`) and Django REST
  Framework (`next`) return the next URL in the body. The author declares `link` with
  `source: "body"` and `next: "$['@odata.nextLink']"`.
- **U6. Hostile next link.** A compromised upstream returns `next: "https://attacker.example/collect"`
  or `next: "/../admin/export"` relative to `https://api.example.com/v1/`. The query fails with
  "next page link leaves this connection's API base" and nothing is sent.
- **U7. Alert rule.** A rule counts open incidents with `maxPages: 20`. On the day there are 21 pages,
  the rule goes to **Error** (configurable error handling in Grafana alerting) instead of evaluating
  the first 20 pages as if they were all.

## 6. Proposal

### 6.1 Manifest format

An HTTP query gains an optional `pagination` object. Only one strategy per query; the strategy's own
keys sit next to `type`. JSONPath values use the existing evaluator (`pkg/manifest/jsonpath.go`) and are
checked at validation time like `frame.rows` (MAN-FR-21).

```json
{
  "id": "incidents",
  "request": {
    "path": "/v1/incidents",
    "query": { "status": "${status}", "limit": "${__page.size}", "cursor": "${__page.cursor}" }
  },
  "pagination": { "type": "cursor", "size": 100, "next": "$.meta.next_cursor", "maxPages": 20 },
  "frame": { "rows": "$.incidents[*]" }
}
```

| Key          | Strategies              | Type     | Default    | Meaning                                                                                                                                                                  |
| ------------ | ----------------------- | -------- | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `type`       | all                     | enum     | (required) | `cursor`, `offset`, `page`, `link`.                                                                                                                                      |
| `maxPages`   | all                     | integer  | 10         | Pages fetched at most, 1 to 100 (hard cap `MaxPages = 100`).                                                                                                             |
| `size`       | all (optional for link) | integer  | none       | Value of `${__page.size}`, 1 to 10 000. For `offset` and `page` also the short-page rule (§6.3). Required for `offset`.                                                  |
| `next`       | `cursor`, `link` (body) | JSONPath | (required) | Where the next cursor or next URL is in the response body. Must select one scalar; anything else stops with `end`.                                                       |
| `start`      | `offset`, `page`        | integer  | 0 / 1      | First offset or page number, 0 to 1 000 000.                                                                                                                             |
| `totalPages` | `page`                  | JSONPath | none       | Optional stop: total number of pages in the response.                                                                                                                    |
| `total`      | `offset`                | JSONPath | none       | Optional stop: total number of items in the response.                                                                                                                    |
| `source`     | `link`                  | enum     | `header`   | `header` reads the `Link` header (RFC 8288, `rel="next"`, first match); `body` reads `next`.                                                                             |
| `onTruncate` | all                     | enum     | `warn`     | `warn`: dashboards get the rows and a warning notice; `error`: the query fails. Alert evaluation **always** fails on truncation, whatever this says (§6.4, decision D3). |

Validation rules (both validators, same messages, fixtures in `pkg/manifest/testdata/validation.json`):

- `pagination` only on queries of `kind: http`; never on `health`.
- `link` only with `method: GET` (a `POST` next link would replay the body to an upstream-named URL).
- `cursor` requires `${__page.cursor}` in at least one query value or in the body; `offset` requires
  `${__page.offset}`; `page` requires `${__page.number}`. A strategy whose variable isn't used would
  request the same page `maxPages` times.
- `${__page.*}` is allowed **only** in `request.query` values and `request.body`; in `request.path`,
  `request.headers`, `url.value`, `health` or a query without `pagination` it is a validation error
  (MAN-FR-12 extended). Rationale: the value is upstream-controlled (a cursor) and the path and headers
  are where traversal and header-splitting risks live; query values and bodies are encoded by
  `url.Values` and `RenderJSONBody` (SEC-FR-10).
- Only the variables of the declared strategy are allowed (`${__page.cursor}` with `type: offset` is an
  error).
- `compare.go` reports adding, removing or changing `pagination` as a **behaviour change** shown in the
  publish dialog's change list, not as breaking: connections keep working, but row counts change.

The JSON Schema (`pkg/manifest/manifest.schema.json`, copied to `src/schemas/`) gets the object with
`additionalProperties: false`, so older builds that don't know `pagination` **reject** such a manifest
at validation instead of silently fetching only the first page. No `schemaVersion` bump is needed: the
field is optional and absent manifests behave exactly as today.

### 6.2 Page variables

| Variable           | Value                                      | Empty on page 1                              |
| ------------------ | ------------------------------------------ | -------------------------------------------- |
| `${__page.cursor}` | The previous page's `next` value, as text. | yes (query value omitted, body value `null`) |
| `${__page.offset}` | `start` + items received so far.           | no (`start`)                                 |
| `${__page.number}` | `start` + pages fetched so far.            | no (`start`)                                 |
| `${__page.size}`   | `size`.                                    | no                                           |

They are resolved by `vars.lookup` and `vars.value` (`pkg/plugin/runtime.go:31-79`) from a new
`pageState` in `vars`; `offset`, `number` and `size` are JSON numbers in a body, `cursor` is a string.
An empty query value is already left out (`addQueryValue`), so page 1 of a cursor API sends no
`cursor` parameter. A cursor longer than 4 KiB, or containing control characters, stops the query with
`refused`: cursors are opaque tokens, and a multi-kilobyte one is an echo or amplification attempt.

### 6.3 The page loop

`Datasource.query` calls a new `fetchPages` instead of a single `doJSON` when the query declares
`pagination`; queries without it take today's path unchanged.

```text
deadline := now + connection timeout        (HTTP-NFR-01, whole query)
budget   := connection response limit       (HTTP-NFR-02, sum of all pages)
seen     := {}                               (cursors or canonical next URLs)
for page := 1; ; page++ {
    req  := page 1 or strategy == cursor/offset/page ? buildRequest(ctx, m, qt.Request, vars+pageState)
                                                     : buildNextRequest(ctx, m, nextURL, vars)   // §6.5
    res  := doJSON(client, req, budget.remaining)   // per-page read limited by what's left
    rows := toRows(qt.Frame, res.body)              // frame.rows evaluated per page, raw body dropped
    budget.remaining -= res.bytes
    next, stop := strategy.advance(res, rows)       // end, or the next cursor/offset/page/URL
    if stop == end                       -> done
    if next in seen                      -> error "loop" (the upstream repeated a page)
    if page == maxPages                  -> truncated (§6.4)
    if budget.remaining == 0 or now >= deadline -> error "bytes" / "time"
}
frame := buildFrame(qt.Frame, allRows)              // fields from page 1 when inferred, as today
```

- **End of data.** `cursor`: `next` missing, `null`, empty or not a scalar. `offset`/`page`: a page with
  fewer items than `size` (when `size` is set), zero items, or `total`/`totalPages` reached. `link`: no
  `rel="next"` link or an empty `next`.
- **Per-page read limit.** `doJSON`'s limit becomes the **remaining** byte budget, so a hostile page
  can't allocate past the total (`readBody` already reads at most `limit+1`).
- **Raw bodies** are dropped after rows are extracted, except page 1's and the last page's when the
  query is inspected (Test tab), so memory is bounded by the budget plus the rows.
- **Time.** The loop derives a context with the deadline; each page request inherits it, so the HTTP
  client's per-request timeout and the overall deadline both apply, whichever comes first.
  Cancellation (REL-FR-05) stops the loop between and during pages; pages already fetched are dropped.
- **Errors.** A non-2xx page fails the whole query with today's error (HTTP-FR-05) naming the page
  number: `api.example.com returned 500 on page 3: …`. Partial results are not returned on error.
- **Inferred fields.** When `frame.fields` is empty, columns come from page 1's first row (today's rule,
  `inferFields`); keys first seen on later pages are ignored, and the Test tab says so.

### 6.4 Truncation

When `max_pages` stops a loop that still had a next page:

- `onTruncate: warn` (default): the frame keeps the rows and gets a **warning notice**
  (`data.Notice`, as `framesecrets.go` does today): "Showing the first 10 pages: the API has more. Raise
  `maxPages` in the manifest (up to 100) or narrow the query." `meta.custom.pagination.truncated` is
  `true`.
- `onTruncate: error`: the query fails with status 400, error source `downstream`.
- **Alert evaluation** (`backend.FromAlertHeaderName` present, as `pkg/plugin/drafts.go:28` already
  detects) **always fails** on truncation, so the rule's error handling (Error, Alerting, OK or Keep
  last state, as the rule author configured) applies instead of evaluating a partial count (decision D3).
- `bytes`, `time` and `loop` stops are always errors: they mean the result is incomplete for a reason
  the author didn't plan for, and `warn` would hide a budget the upstream forced.

### 6.5 Next links (`link` strategy)

A next link is **untrusted upstream data**. `buildNextRequest` accepts it only if all hold, in order,
and otherwise stops with `refused` **before** building a request:

1. It parses as a URL reference; a relative reference is resolved against the **current page's request
   URL** (RFC 3986 §5).
2. Scheme `http` or `https`, no user info, fragment dropped.
3. **Same origin** as the API base: scheme, host and port compared after lower-casing the host and
   removing default ports (`sameOrigin` in `redirect.go`, tightened to compare default ports). An
   `https` base never follows an `http` link.
4. **Under the API base path**: the decoded path, after `.`/`..` segments are rejected (`checkSegments`),
   starts with the base path as a segment prefix (`/v1` accepts `/v1/x`, not `/v1x`).
5. **No connection secret** in the URL other than the API key query parameter: for a query-param API
   key (`apiKey.in: query`) the parameter named `apiKeyName(m)` is **removed** from the link and set again
   by `requestURL`'s rule, so an echoed or altered key is never replayed; any other secret value found
   by `containsAny` (raw, query-escaped or path-escaped) refuses the link.
6. Length at most 8 KiB.

The request is then built with the manifest's method (`GET`), headers (rendered as on page 1), `Accept`
and `setAuth` exactly as on page 1; only the URL comes from the link. The manifest's `request.query`
values are **not** re-added: the next link carries the upstream's own continuation of them.

When RFC 0009 (#78) lands, the check at step 3-4 is replaced by its single send-site check (canonical
API base with path prefix, positions), which runs on every page as it runs on every redirect hop; this
RFC's checks then stay as the earlier, value-free refusal with a page-specific message. Either way the
stricter of the two applies; nothing here weakens RFC 0009.

Redirects within a page still go through `redirectPolicy` (at most 3 hops, credentials only to the
first request's origin), and dial-time host policy (`pkg/netguard`) applies to every page.

### 6.6 Interaction with other features

- **Retries (HTTP-NFR-04)** apply per page when built; a retried page counts once against `maxPages`
  and its bytes count against the budget.
- **RFC 0001 composite pipelines (#61):** each page is one call against the pipeline's `calls` budget
  and its per-connection calls-per-minute budget (CMP-FR-14); a step that paginates reports
  `budget=calls` before the page budget if that is smaller. This RFC adds no pipeline syntax.
- **RFC 0003 query variables (#66):** a variable query that paginates follows the same loop and the
  same caps; its option budgets apply to the merged rows.
- **RFC 0009 (#78):** see §6.5.
- **Frame secrets (AUTH-NFR-07):** `frameRedactor` runs once on the merged frame, as today.

### 6.7 Interfaces

```go
// pkg/manifest
type Pagination struct {
    Type       string `json:"type"`
    MaxPages   int    `json:"maxPages,omitempty"`
    Size       int    `json:"size,omitempty"`
    Next       string `json:"next,omitempty"`
    Start      *int   `json:"start,omitempty"`
    Total      string `json:"total,omitempty"`
    TotalPages string `json:"totalPages,omitempty"`
    Source     string `json:"source,omitempty"`
    OnTruncate string `json:"onTruncate,omitempty"`
}
// QueryType gains: Pagination *Pagination `json:"pagination,omitempty"`

// pkg/plugin
type pageStop string // end, max_pages, bytes, time, loop, refused, error, cancelled
type pageResult struct {
    rows      []any
    pages     []exchange // summaries; bodies only for page 1 and the last page when inspected
    bytes     int
    stop      pageStop
    truncated bool
}
func (d *Datasource) fetchPages(ctx context.Context, m *manifest.Manifest, qt *manifest.QueryType, v vars, fromAlert, inspect bool) (pageResult, error)
func nextLink(base, current *url.URL, raw string, m *manifest.Manifest, secrets []string) (*url.URL, error)
func parseLinkNext(h http.Header) (string, bool) // RFC 8288, rel="next", first match
```

`src/shared/manifest.ts` gets the same type and validation rules; `src/schemas/manifest.schema.json`
stays generated from the Go copy.

## 7. Security considerations

The upstream is untrusted: it controls cursors, next links, totals, page sizes and timing. Manifest
authors are registry editors (trusted to describe an API, not to exfiltrate credentials, per RFC 0009).

| #   | Threat                                                                                                          | Mitigation                                                                                                                                                                                   | Requirement              |
| --- | --------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------ |
| T1  | Next link to another origin carries the connection's credentials there.                                         | Same-origin and under-base-path check before building the request; refuse, never strip-and-follow (§6.5 steps 3-4).                                                                          | HTTP-PAG-06              |
| T2  | Next link escapes the base path on a shared gateway host (`/tenant-a/` → `/tenant-b/`, `/v1/../admin`).         | Segment-prefix check on the decoded path after rejecting `.`/`..` (§6.5 step 4); test with encoded dots and slashes.                                                                         | HTTP-PAG-06              |
| T3  | Next link carries user info, a downgraded scheme or an echoed secret.                                           | Refuse user info and `http` from an `https` base; remove and re-set the API key parameter; refuse any other secret value (§6.5 steps 2, 3, 5).                                               | HTTP-PAG-07              |
| T4  | Upstream-controlled cursor injected into the path or a header (traversal, header splitting, request smuggling). | `${__page.*}` allowed only in query values and JSON body, enforced by both validators; cursor ≤ 4 KiB without control characters; values encoded by `url.Values` and `RenderJSONBody`.       | HTTP-PAG-03, HTTP-PAG-04 |
| T5  | Amplification: unbounded pages per query, multiplied by alert rules and dashboards.                             | `maxPages` default 10, hard cap 100; sequential pages; RFC 0001 call budgets count pages; metrics of pages per query.                                                                        | HTTP-PAG-08, HTTP-PAG-12 |
| T6  | Memory exhaustion: many pages each just under the per-response limit.                                           | One byte budget for the whole query (connection response limit, max 20 MiB); each page's read limit is what remains; raw bodies dropped.                                                     | HTTP-PAG-09              |
| T7  | Slow-drip upstream keeps a query and a goroutine alive across many pages.                                       | One deadline for the whole query (connection timeout, max 120 s) plus cancellation.                                                                                                          | HTTP-PAG-10              |
| T8  | Infinite loop: the upstream returns the same cursor or link, or a cycle.                                        | `seen` set of cursors and canonical next URLs; a repeat is an error.                                                                                                                         | HTTP-PAG-11              |
| T9  | Silent partial data in alerting hides an incident.                                                              | Truncation fails alert queries always; dashboards get a warning notice.                                                                                                                      | HTTP-PAG-05              |
| T10 | `POST` body replayed to an upstream-named URL.                                                                  | `link` strategy only with `GET` (validation).                                                                                                                                                | HTTP-PAG-02              |
| T11 | Secrets in per-page summaries, logs or traces.                                                                  | Each page's summary goes through `summarizeRequest`/`inspect` and `d.redact` as page 1's does; logs and spans carry page numbers, counts and stop reasons, never URLs unredacted or cursors. | HTTP-PAG-13              |
| T12 | An older build silently paginates nothing, or mis-reads the new block.                                          | `additionalProperties: false` makes older validators reject the manifest; no fallback.                                                                                                       | HTTP-PAG-01              |

No existing control is weakened: the redirect guard, host policy, method and header rules, response
limit and timeout all still apply, and the limit and timeout become **stricter** for paginated queries
(whole query instead of per request).

## 8. UX

- **Definition tab.** The JSON editor's schema autocomplete (MAN-FR-10) offers `pagination` and its
  keys with descriptions; inline errors use the validators' messages (e.g. "`${__page.cursor}` can only
  be used in query values and the request body").
- **Test tab.** The response panel (`src/pages/manifest/TestTab.tsx`, `RequestDetails.tsx`) gains a
  **Pages** section: a compact table built from `@grafana/ui` (`InteractiveTable`) with page number,
  status, rows, bytes and duration, and the stop reason as a `Badge` (`end` green, `max_pages` orange,
  errors red). Clicking a page shows its redacted request; only page 1 and the last page include
  response bodies. A truncated or refused result shows an `Alert` (severity `warning` or `error`) with
  the reason and the fix.
- **Query editor and panels.** No new controls; truncation shows as Grafana's standard frame notice on
  the panel. The query inspector's executed query reads `GET https://…/v1/incidents (+4 pages)`.
- **Docs.** The manifest reference (README, MAN-NFR-03) gets one example per strategy.

## 9. Observability

- **Metrics** (bounded labels, OBS-NFR-01): `entire_pagination_pages` histogram (pages per query,
  buckets 1, 2, 5, 10, 20, 50, 100) by `manifest`, `query`; `entire_pagination_stops_total` counter by
  `manifest`, `query`, `reason` (eight fixed values). `entire_requests_total` keeps counting queries,
  not pages.
- **Logs.** The query log line (OBS-FR-01, `pkg/plugin/querylog.go`) adds `pages`, `paginationStop`,
  `truncated`; `upstreamBytes` and `upstreamMs` become totals across pages.
- **Traces.** One child span `entire.http.page` per page with `page`, `status`, `bytes`; the query span
  gets `entire.pagination.pages` and `entire.pagination.stop`.
- **Dashboard.** The bundled dashboard gets a "Pagination" row: pages per query (p50/p95) and stops by
  reason.

## 10. Testing and docs

- **Validators.** Fixtures in `pkg/manifest/testdata/validation.json` for every rule in §6.1 (valid per
  strategy, missing variable, variable in path/header/base URL/health, wrong strategy's variable, `link`
  with `POST`, bounds), passing in Go and TypeScript with identical messages (MAN-NFR-02).
  `compare.json` fixtures for adding, changing and removing `pagination`.
- **Runtime (Go, `httptest`).** Table tests per strategy against the mock API server (TST-FR-05): end
  detection, short page, totals, `Link` parsing (multiple links, quoted `rel`, relative URL). Negative
  tests with a **trap server** that fails the test on any request: cross-origin link, scheme downgrade,
  user info, path escape (`../`, `%2e%2e`, `%2f`), prefix confusion (`/v1x`), echoed bearer token in the
  link, oversized cursor, cursor with CR/LF, repeated cursor, byte budget exceeded on page 3, deadline on
  page 2, cancellation mid-loop, `maxPages` with `warn`, `error` and the alert header.
- **Fuzz.** `FuzzNextLink` over `nextLink` asserting that any accepted URL is same-origin and under the
  base path.
- **Benchmark.** HTTP-NFR-05 benchmark extended to 10 pages of 100 KiB; overhead per page stays under
  the per-request budget.
- **Frontend.** RTL tests for the Pages section (stop badges, truncation alert).
- **e2e.** Playwright: a cursor manifest on the mock API shows all rows; a truncated one shows the
  notice.
- **Samples.** `src/samples/` gets a cursor, an offset and a link-header manifest against the mock API.

## 11. Alternatives

1. **A `paginate` flag with auto-detection** (look for `next`, `Link` and `page` in responses). Rejected:
   guessing which value is a cursor is fragile, and auto-following links is exactly the credential risk
   in T1.
2. **Pages fetched in the browser** (frontend loop calling `/api/ds/query` per page). Rejected: breaks
   alerting and recorded queries (HTTP-FR-10) and multiplies round trips.
3. **Follow cross-origin next links without credentials**, as the redirect guard does for 3xx.
   Rejected: some APIs (pre-signed storage URLs) need it, but it turns every paginated connection into
   an unauthenticated fetcher of upstream-chosen URLs inside the host policy, a new SSRF surface. A
   later RFC can add an explicit per-manifest `allowedNextOrigins` with its own review.
4. **Page limits per connection instead of per manifest.** Kept out of v1: the author knows the API's
   page size; operators already bound total bytes and time per connection. A connection-level lower
   cap can be added without a format change.
5. **Return partial results with an error** on `bytes`/`time`. Rejected: Grafana panels hide frames of
   failed queries inconsistently, and alerting must not evaluate them.

## 12. Pros and cons

**Pros:** closes two P1 requirements; works for alerting; no new trust in the upstream; stricter
budgets for paginated queries; reuses `buildRequest`, `doJSON`, redaction and the redirect guard.

**Cons:** paginated queries are bounded by one timeout and one byte budget, so slow APIs with many
pages need a higher connection timeout; sequential pages are slower than parallel ones; cross-origin
next links (some pre-signed URL APIs) are not supported.

## 13. Rollout

| Phase | Scope                                                                                                                                      | Requirements                  |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------- |
| 1     | Format and validators (Go, TS, schema, fixtures, compare); runtime loop for `cursor`, `offset`, `page`; budgets; truncation; metrics, logs | HTTP-PAG-01…05, 08…12, 14     |
| 2     | `link` strategy (header and body) with the next-link checks, fuzz test; Test tab Pages section; samples; e2e; docs                         | HTTP-PAG-06, 07, 13 (UI part) |

Phase 2 ships `link` separately so the destination check gets its own review and fuzzing before any
upstream-named URL is followed. No feature flag: an old manifest is unaffected and a new one opts in
explicitly.

**Definition of done:** every requirement row `Done` with its acceptance test; trap-server tests and
the fuzz target in CI; sample manifests pass e2e; README reference updated; MAN-FR-13 and HTTP-FR-08
set to `Done`.

## 14. Dependencies

- TST-FR-05 mock API server (done, #57) for pagination endpoints.
- RFC 0009 (#78) is **not** a prerequisite; when it lands its send-site check also covers every page
  (§6.5).
- RFC 0001 (#61) counts pages as calls if it lands later.

## 15. Decisions on the open questions

| #   | Question                                                           | Decision and reasons                                                                                                                                       |
| --- | ------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| D1  | Per-response or whole-query byte limit?                            | Whole query (stricter). A per-page limit gives `maxPages ×` memory and is invisible to operators.                                                          |
| D2  | Per-request or whole-query timeout?                                | Whole query. Same reason; the connection timeout's ceiling (120 s) stays the bound users already know.                                                     |
| D3  | Truncation in alerting?                                            | Always an error, whatever `onTruncate` says: partial counts in alerting can hide incidents, and notices aren't shown there.                                |
| D4  | Follow cross-origin next links without credentials?                | No (stricter on security; §11 alternative 3).                                                                                                              |
| D5  | Re-add the manifest's query values to a next link?                 | No: the link is the upstream's continuation. Only credentials are re-applied by the runtime's own rule.                                                    |
| D6  | Page variables in headers (some APIs take the cursor in a header)? | No in v1: header values are where splitting risks are, and no API in the use cases needs it. A later amendment may allow it with a stricter value grammar. |

The Grafana plugin docs index (`https://grafana.com/developers/plugin-tools/llms.txt`) could not be
fetched during drafting; the platform facts this RFC relies on (`backend.FromAlertHeaderName`,
`data.Notice`, error sources) are taken from the SDK as the code already uses them
(`pkg/plugin/drafts.go`, `framesecrets.go`, `errsource.go`).

## 16. Review log

| #   | Reviewer | Finding | Resolution |
| --- | -------- | ------- | ---------- |
