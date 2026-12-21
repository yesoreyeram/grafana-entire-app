# RFC 0010: HTTP pagination with bounded page loops and destination-checked next links

| Field          | Value                                                                                                                                                                        |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 39)                                                                                                                                                          |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                            |
| Created        | 2026-12-21                                                                                                                                                                   |
| Area           | manifest, http, security, observability, ui                                                                                                                                  |
| Requirements   | [http-connector.md](../requirements/http-connector.md) `HTTP-PAG-01`…`HTTP-PAG-20`, all `Proposed (RFC 0010)`; refines MAN-FR-13 and HTTP-FR-08                              |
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
a `Link`-header API (mock API server, TST-FR-05) return every row in e2e tests, the negative tests in §10
(cross-origin next link, path escape, cursor loop, byte, page and time budgets, cursor in a header)
all stop with no request reaching the trap server, and `entire_pagination_stops_total` shows the stop
reasons in the bundled dashboard.

## 2. Glossary

| Term          | Meaning                                                                                                                                                                                                                                           |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Page          | One upstream request and its response within one query.                                                                                                                                                                                           |
| Strategy      | How the next page is requested: `cursor`, `offset`, `page` or `link` (§6.1).                                                                                                                                                                      |
| Page variable | A reserved template variable `${__page.*}` that the runtime sets per page (§6.2).                                                                                                                                                                 |
| Next link     | An absolute or relative URL that the upstream names as the next page, from the `Link` header (RFC 8288, `rel="next"`) or from the body.                                                                                                           |
| API base      | The connection's resolved base URL (`baseURL`, `pkg/plugin/urlbuild.go:21-44`): scheme, host, port and path prefix. Same meaning as RFC 0009's `apiBase` before that RFC's canonicalisation lands.                                                |
| Stop reason   | Why the loop ended: `end` (no next page), `max_pages`, `bytes`, `time`, `budget` (a call budget ran out), `loop`, `refused` (next link failed the destination check), `error` (a page failed), `cancelled`.                                       |
| Truncated     | The loop stopped for `max_pages` without confirmed completion: the upstream announced a next page, or (offset/page without totals) the last page was non-empty, so more data **may** exist. `bytes` and `time` are errors, not truncation (§6.4). |

## 3. Motivation

- **Gap in the code.** `Datasource.query` builds one request, calls `doJSON` once and maps the body
  with `toFrame` (`pkg/plugin/datasource.go:243-270`). There is no loop, no page variable and no
  `pagination` key in the schema (`src/schemas/manifest.schema.json`, `additionalProperties: false`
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
- Following next links to another origin, even without credentials (§11 alternative 3).
- GraphQL-specific pagination (`pageInfo.endCursor`) beyond what the generic `cursor` strategy with a
  JSON body already covers.
- Result caching across queries (SCL-FR-04) and retries (HTTP-NFR-04): both apply per page once they
  exist (§6.6) but are designed elsewhere.
- Pagination of the health request: **Save & test** always sends one request.
- SQL connectors: databases page with `LIMIT`/`OFFSET` in the statement already.

## 5. Use cases

- **U1. Cursor in the body.** Okta's or Slack's list APIs return `{"items": […], "next_cursor": "abc"}`
  and accept `?cursor=abc`. The author declares `cursor` with `next: "$.next_cursor"` and the query
  value `"cursor": "${__page.cursor}"`.
- **U2. Offset and limit.** An internal inventory API takes `?offset=0&limit=200` and returns a plain
  array. The author declares `offset` with `size: 200`; the loop advances by the items received and stops on an
  empty page (or a validated `total`), never on a short one, since the API may cap `limit`.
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

| Key                | Strategies              | Type          | Default                | Meaning                                                                                                                                                                                                                                                                                     |
| ------------------ | ----------------------- | ------------- | ---------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `type`             | all                     | enum          | (required)             | `cursor`, `offset`, `page`, `link`.                                                                                                                                                                                                                                                         |
| `maxPages`         | all                     | integer       | 10                     | Pages fetched at most, 1 to 100 (hard cap `MaxPages = 100`).                                                                                                                                                                                                                                |
| `size`             | all (optional for link) | integer       | none                   | Value of `${__page.size}`, 1 to 10 000. Required for `offset` and `page`, which must send it, and for any strategy whose request references `${__page.size}`; otherwise optional. Used by the short-page and page-width rules (§6.3); `offset` advances by items received, never by `size`. |
| `next`             | `cursor`, `link` (body) | JSONPath      | (required)             | Where the next cursor or next URL is in the response body. Missing, `null` or empty means `end`; a non-scalar or several matches is an **error**.                                                                                                                                           |
| `start`            | `offset`, `page`        | integer       | 0 / 1                  | First offset or page number, 0 to 1 000 000.                                                                                                                                                                                                                                                |
| `items`            | `offset`, `page`        | JSONPath      | `frame.rows`           | Raw items of a page, counted for the short-page rule before any frame flattening (§6.3).                                                                                                                                                                                                    |
| `firstPage`        | `page`                  | integer       | 1                      | The API's page numbering base, 0 or 1; `totalPages` is a count of pages starting there. `start` defaults to it and may not be lower.                                                                                                                                                        |
| `totalPages`       | `page`                  | JSONPath      | none                   | Optional stop: total number of pages in the response.                                                                                                                                                                                                                                       |
| `total`            | `offset`, `page`        | JSONPath      | none                   | Total number of items in the response. For `offset`, expected items = `max(0, total - start)`; for `page`, expected items = `max(0, total - (start - firstPage) × size)`. Required for `page` to accept a short last page (§6.3).                                                           |
| `source`           | `link`                  | enum          | `header`               | `header` reads the `Link` header (RFC 8288, `rel="next"`, first match); `body` reads `next`.                                                                                                                                                                                                |
| `scope`            | `link`                  | path template | page 1's rendered path | Optional continuation scope: next links must start with this rendered path (segment-wise); without it they must keep page 1's path exactly (§6.5 check 5a). Same template rules as `request.path`, no page variables.                                                                       |
| `continuationKeys` | `link`                  | string array  | `[]`                   | Query keys a next link may add or change (at most 10, unique, valid query names); may not name a base-URL query key or the API key parameter. U4 uses `["page"]`, U5 `["$skiptoken"]`; without it a link that adds any key is refused.                                                      |
| `recordCursor`     | `cursor`                | boolean       | `false`                | Declares the cursor is a record identifier, so its values aren't masked in frames (§6.5, decision D9); masked everywhere else.                                                                                                                                                              |
| `onTruncate`       | all                     | enum          | `warn`                 | `warn`: dashboards get the rows and a warning notice; `error`: the query fails. Alert evaluation **always** fails on truncation, whatever this says (§6.4, decision D3).                                                                                                                    |

Validation rules (both validators, same messages, fixtures in `pkg/manifest/testdata/validation.json`):

- `pagination` only on queries of `kind: http`; never on `health`.
- `offset` and `page` require an explicit `items` selector when `frame.rows` is nested: more than one
  wildcard segment **as parsed by the JSONPath evaluator** (`pkg/manifest/jsonpath.go`), whatever its
  spelling (`[*]`, `.*`, `['*']`), e.g. `$.orders[*].lines[*]` or `$.orders.*.lines.*`; the evaluator
  supports no filters or recursive descent, which validation already rejects: the default would count lines
  instead of orders, skipping orders or ending early on a page of orders without lines. The default
  (`frame.rows`) is allowed only when it is a **property path with at most one terminal wildcard**
  (`$`, `$.items`, `$.data.items[*]`); an index (`$.orders[0].lines[*]`) or a non-terminal wildcard
  (`$.orders[*].lines`) anywhere requires an explicit `items`. Validation and runtime fixtures cover both.
- `link` may not be combined with a `secret` connection field (or `${config.<secret>}`) in `request.query`,
  `request.path` or `scope` (check 5a would keep it in every link and step 6 would refuse every link);
  for the other strategies, a redirect that keeps a secret URL component is refused by step 6 as well.
  Same rule:
  the runtime never re-adds a secret to an upstream-named URL, and a link that echoes it is refused by
  step 6. Credentials reach next links only through `setAuth` and the API-key setter.
- `link` only with `method: GET` **and no `request.body`** (`buildRequest` renders bodies for GET too, and
  a body replayed to an upstream-named URL is undefined); fixture for GET with a body.
- `cursor` requires `${__page.cursor}` as the **whole** value of a query parameter or a whole JSON
  value in the body (`"c-${__page.cursor}"` is an error, since it would send `c-` on page 1); `offset` requires
  `${__page.offset}` and `${__page.size}`; `page` requires `${__page.number}` and `${__page.size}`. A strategy whose variable isn't used would
  request the same page `maxPages` times.
- Every `${__page.*}` reference must be the **whole** value of a query parameter or a whole JSON value
  in the body, and is allowed **only** in `request.query` values and `request.body`; in `request.path`,
  `request.headers`, `url.value`, `health` or a query without `pagination` it is a validation error
  (MAN-FR-12 extended). Rationale: the value is upstream-controlled (a cursor) and the path and headers
  are where traversal and header-splitting risks live; query values and bodies are encoded by
  `url.Values` and `RenderJSONBody` (SEC-FR-10).
- Only the variables of the declared strategy are allowed (`${__page.cursor}` with `type: offset` is an
  error).
- A change to a query's `scope`, `continuationKeys` or a continuation key's initial value (including
  adding a scope or keys to a query that had none) is decided from the manifests alone, since
  `Compare(prev, next)` and `compareManifests` can't see connections and approvals match exactly: it
  is listed in `ChangeSummary.Breaking` (connections fail before page 1 until re-approved), in Go and
  TypeScript, with comparison fixtures; HTTP-PAG-14 says so.
- `compare.go` lists every other addition, removal or change of `pagination` in `ChangeSummary.Changes`
  (`pkg/manifest/compare.go:13-16`) with a fixed message ("query X: pagination changed, row counts may
  change"), not in `Breaking`: connections keep working. The TypeScript `compareManifests` matches.

The JSON Schema (source of truth `src/schemas/manifest.schema.json`; the Go copy is generated from it by
`go generate`, `pkg/manifest/schema.go:18-22`) gets the object with
`additionalProperties: false`, so older builds that don't know `pagination` **reject** such a manifest
at validation instead of silently fetching only the first page. No `schemaVersion` bump is needed: the
field is optional and absent manifests behave exactly as today.

**Rolling upgrades.** `manifest.Parse` validates on every resolve (`pkg/plugin/registry.go:234`), so an
older replica rejects the **whole** manifest, failing every query of it, not only the paginated one.
That is the intended fail-closed behaviour, but it must not happen by surprise: publishing (not
drafting or testing) a manifest that uses `pagination` is refused until an Admin turns on **Allow
pagination in manifests** on the app's configuration page (`jsonData.features.pagination`). The switch
says that every replica must run a build with HTTP-PAG support first; turning it on is the admin action
the system-design rules require for formats older builds can't read. Turning it off again doesn't
unpublish anything; it only blocks new publishes (HTTP-PAG-16).

The switch lives in its own `jsonData.features` key, is changed only through a plugin resource endpoint
that takes the same registry lock as publishing, and every registry write re-reads `features` under that
lock and writes back the value it just read, so a registry save can't restore a switch an admin turned
off (`registry.Service.update` saves a whole-settings snapshot today). Publishing checks the switch from
that fresh read. Across replicas, until RFC 0007's compare-and-swap store, a publish racing a switch-off
can still land, and a replica holding a stale whole-settings snapshot can even write the switch back
on. The design does not rely on the switch for safety: an older replica rejects any manifest with
`pagination` on its own (fail closed), so a switch that stays on only means paginated manifests keep
failing on not-yet-upgraded replicas, never that one is mis-executed. An atomic, sticky switch-off
comes with RFC 0007's compare-and-swap store (a dependency, §14); until then the rollback runbook is:
turn the switch off, wait one registry cache TTL, confirm it reads off on every replica, repeat if not.
Tests interleave a registry write with a switch-off in one process and across two simulated replicas.

### 6.2 Page variables

| Variable           | Value                                      | Empty on page 1                              |
| ------------------ | ------------------------------------------ | -------------------------------------------- |
| `${__page.cursor}` | The previous page's `next` value, as text. | yes (query value omitted, body value `null`) |
| `${__page.offset}` | `start` + raw items received so far.       | no (`start`)                                 |
| `${__page.number}` | `start` + pages fetched so far.            | no (`start`)                                 |
| `${__page.size}`   | `size`.                                    | no                                           |

They are resolved by `vars.lookup` and `vars.value` (`pkg/plugin/runtime.go:31-79`) from a new
`pageState` in `vars`; `offset`, `number` and `size` are JSON numbers in a body, `cursor` is a string.
An empty query value is already left out (`addQueryValue`), so page 1 of a cursor API sends no
`cursor` parameter. A cursor longer than 4 KiB, or containing control characters, stops the query with
`refused`: cursors are opaque tokens, and a multi-kilobyte one is an echo or amplification attempt.

**Numeric cursors keep full precision.** A `next` value that is a JSON number is extracted from the raw
body with `json.Number` (`UseNumber`), never through `float64`, so `9007199254740993` is sent back
exactly; until HTTP-FR-13 (#68) makes `UseNumber` the default decoder, the paging loop decodes with it
for the cursor lookup. A test covers a cursor above 2^53.

**Totals are well-formed.** A declared `total` or `totalPages` must select exactly one non-negative JSON
integer (read as `json.Number`, at most 2^53); missing, negative, fractional, non-numeric or multiple
matches fail the query, with fixtures for each.

**Runtime-owned names.** A page variable may not be used in a `request.query` key equal to the API key
parameter name (`apiKeyName(m)` when `apiKey.in: query`): the runtime sets that parameter after rendering
and would overwrite the cursor. Validation and a runtime check refuse it.

**No secrets in paginated URLs.** For every strategy, validation rejects a `secret` connection field (or
`${config.<secret>}`) in `request.path`, `request.query` or `scope` of a paginated query, and in a
template base URL (`url.value`, e.g. `https://api.example.com/bot${config.token}/`) of any manifest that
has a paginated query, because step 6
refuses any URL carrying a secret on every page; credentials go only through `auth` (`setAuth`, the API
key setter). Validator and runtime fixtures cover each slot.

**Every rebuilt request is checked like a link.** Before each page of any strategy is sent, its final
URL passes step 6 (no connection secret in any decoded component or in the decoded path and query as a
whole), so an upstream that returns the bearer token as the next cursor can't move it into a URL, and
its base-URL query keys must still hold their exact values (check 5); validation rejects a page variable
in a `request.query` key that the base URL already sets (`tenant` in `?tenant=a`). Trap tests: echoed
bearer token as cursor, cursor aimed at a base key.

**Placement is enforced at runtime too, not only by the validators.** `pageState` is set only on the
`vars` passed to `addQueryValue` and `renderBody`; the path, header, base-URL and health renderers get
`vars` without it and fail on any `__page.*` reference, so a manifest that slipped past validation (a
direct registry write) still can't put a cursor in a host, path or header. User-supplied query params
named `__page.` or starting with it are refused on **paginated** queries only, and validators reject a
param, default or connection field declared with a `__page.` name on a query with `pagination`, so
legacy non-paginated manifests that use other `__` names keep working (`pkg/plugin/datasource.go:232-234`
merges any key today) (HTTP-PAG-03). Whole-value placement is also enforced
at runtime: `addQueryValue` and `RenderJSONBody` resolve a `__page.*` reference only when the template
is exactly that one placeholder (the existing whole-value branch, `pkg/plugin/runtime.go:232-245`); an
embedded reference such as `prefix-${__page.cursor}` in a registry-sourced template fails the query
before any request. Concretely, a **position validator** (`checkPagePositions`) walks the resolved
query once before page 1: every `__page.*` reference must be the entire value of a `request.query` entry
or an entire JSON value (never a JSON object key, never part of a string) in `request.body`; anything
else stops the query. `pageState` lives in a separate `pageVars` value passed only to `addQueryValue`
and `renderBody`; `vars.lookup` **errors** on a `__page.*` name when no `pageVars` is present, instead of
returning empty text. Tests cover forbidden fields, partial values and JSON keys.

### 6.3 The page loop

`Datasource.query` calls a new `fetchPages` instead of a single `doJSON` when the query declares
`pagination`; queries without it take today's path unchanged.

```text
deadline := set in Datasource.query before the manifest is resolved (HTTP-NFR-01, whole query:
            registry resolution, semaphore wait, pages and frame mapping all count)
budget   := connection response limit       (HTTP-NFR-02, sum of all pages)
seenCursors := {}                              (cursor strategy: cursors only)
seenURLs    := {canonical(page 1 URL)}         (link strategy only: requested and final response URLs)
check approvals (scope, keys, initial values) -> refused before page 1 on mismatch
for page := 1; ; page++ {
    req  := page 1 or strategy == cursor/offset/page ? buildRequest(ctx, m, qt.Request, vars+pageState)
                                                     : buildNextRequest(ctx, m, nextURL, vars)   // §6.5
    res  := doJSON(client, req, budget.remaining)   // per-page read limited by what's left
    if link && final(res) != requested(req) {       // a redirect landed elsewhere
        if final(res) in seenURLs        -> error "loop"
        record final(res) in seenURLs               // before the next link is looked at
    }
    rows := toRows(qt.Frame, res.body)              // unwraps only collection selectors, never enumerating ones
    allRows = append(allRows, rows...)              // accumulated before the completion check; raw body dropped
    items := offset/page ? count(pagination.items or frame.rows match, res.body) : n/a // only offset/page need it
    budget.remaining -= res.bytes
    next, stop := strategy.advance(res, items)      // raw item count, never frame rows
    if stop == end                       -> done
    if next in seen                      -> error "loop" (the upstream repeated a page)
    record next                                     // seenCursors or seenURLs, by strategy
    if page == maxPages                  -> truncated (§6.4)   // checked before any budget
    reserve one unit of each call budget  -> budget (429) if none left; reserved only now, when the
                                            next request will actually be sent
    // doJSON returns errResponseTooLarge -> "bytes"; the derived deadline -> "time"
}
frame := buildFrame(qt.Frame, allRows)              // inferred fields from the first merged row, as today
```

- **End of data.** `cursor`: `next` missing, `null` or empty (a non-scalar or multiple matches is an
  error, not an end). `offset`/`page`: a page whose **raw item count** is **zero**, or `total`/`totalPages`
  reached. The raw item count is defined syntactically by the
  selector (default `frame.rows`): an **enumerating** selector, whose last **parsed** segment is a wildcard
  (`[*]`, `[ * ]`, `.*`, `['*']`; classified from `pkg/manifest/jsonpath.go`'s parser in both validators
  and the runtime, never by spelling), counts
  its matches, so an item that is itself an array counts as one; a **collection** selector, without a
  trailing wildcard (`$.items`, `$`), must match exactly one array and counts its elements, and
  anything else is an error. **Missing is not empty**: the selector's parent must exist and, for a
  collection, be an array; a 200 response without it (`{"error":"rate limited"}`) fails the query instead of
  ending it, and only an existing empty array (or zero wildcard matches over an existing array) counts as
  zero items. Item counting (array-only) applies to `offset`/`page`. For **every** strategy, `frame.rows` gets a
  separate **presence** check on every page: its selector's parent must exist (always true for `$`) and,
  when it names an array or a wildcard over one, that array must exist; object and scalar rows are
  accepted as today's mapper accepts them. So a `cursor` or `link` page answering 200
  `{"error":"rate limited"}` to a `$.items` selector (no rows, no next) fails instead of ending the loop
  as complete; a genuinely empty array still ends it; a paginated `frame.rows: "$"` object envelope
  keeps working (fixtures for all three). For `page`, a page with **more** raw items than `size` fails the query (502, "page 3 returned more items than `size`"): numbered pages advance by `size`, so a larger page overlaps the next one (400 records served 200 at a time from `(page-1)*100` would otherwise return 700 rows); fixture. A non-empty page shorter than `size` is accepted **only** as the last page of a run that
  starts at `firstPage` and declares an item `total` that the cumulative items received match exactly
  (with or without `totalPages`; a 100/100/50 run with `total: 250` succeeds). Every other short page
  fails closed, including any short page when `start` skips earlier pages (a skipped prefix can't prove
  the effective page width: `size=200`, `start=2`, `total=300` capped at 100 would otherwise pass), with a
  message to declare `total` or lower `size`; `offset` has no such ambiguity because it advances by
  items received. For `offset`, a short page (fewer items
  than `size`) does **not** end the loop: APIs silently cap `limit`, and a short page then looks like the
  last one. Without `total` the loop asks for one more page and ends on an empty one; with it, it ends
  when `total` is reached. `link`: no `rel="next"` link or an empty `next`. The offset advances by the page's **raw item count** (never by frame rows, never by the requested
  `size`), so nested `frame.rows` (`$.orders[*].lines[*]`) can't skip
  or repeat items.
- **Totals that disagree.** When `total` or `totalPages` is declared and the loop ends with fewer items
  or pages than it said **counted from the requested start** (expected items = `max(0, total - start)`
  for `offset`; expected pages = `max(0, totalPages - (start - firstPage))` for `page`, where `firstPage` (0 or 1,
  default 1) is the API's numbering base and `start` defaults to `firstPage`), and not by `max_pages`, the query fails; so does a count **above** the start-adjusted total at
  any point (`total: 0` with a non-empty page). Received pages and items are counted only for
  **non-empty** pages, so the empty discovery page of a zero result (`{"totalPages": 0, "items": []}`), or
  an empty page when `start` is past the last page, ends the query successfully with no rows; fixtures
  for both: the API capped `per_page` below
  `size` or changed underneath, and the result is partial.
- **Call budgets beyond one query.** `maxPages` bounds one query, but one `QueryData` request can carry
  many refs and many requests can run at once. Phase 1 therefore adds, per replica: a **per-request
  page budget** (all paginated refs of one `QueryData` together, 200 pages); a
  **per-connection concurrency limit** of 4 paginated queries in flight (a semaphore; waiting counts
  against the query's deadline); and a **per-connection token bucket** of 600 pages per minute. Exhausting any of them stops the query with `budget` (429, downstream) before the next
  request is sent. In this RFC these are **fixed constants** (200 pages per request, 4 in flight, 600 pages per minute per
  connection and replica), not settings: no editor, no `jsonData` key, nothing to validate, so every
  implementation exposes the same amplification bound. They don't wait for SCL-FR-03 or RFC 0001; if
  RFC 0001 later makes call budgets configurable, it may only lower them (HTTP-PAG-19).
- **One revision per query.** The manifest is resolved once; every page uses that revision even if the
  registry cache refreshes during the loop.
- **Headers and redirect hops count.** Every response of the query, redirect hops included, charges
  its header bytes (status line plus every header name and value, as received) and the redirect body
  the client drains before following (at most 2 KiB) against the same byte budget; `pagedRedirectPolicy`
  checks the budget through the `pageGuard` before following each hop. The connection's transport sets
  `MaxResponseHeaderBytes` to 256 KiB (Go's default is 10 MiB) for every query, paginated or not; that
  tightens an existing limit and nothing legitimate sends more. Test: an upstream sending 200 KiB of
  headers on every hop and page with tiny bodies stops with `bytes`.
- **Per-page read limit.** `doJSON`'s limit becomes the **remaining** byte budget, so a hostile page
  can't allocate past the total (`readBody` already reads at most `limit+1`).
- **Raw bodies** are dropped after rows are extracted, except page 1's and the last page's when the
  query is inspected (Test tab); their bytes count against the budget.
- **Bounded decoding.** The paged path never decodes a page with `json.Unmarshal`: it decodes with a
  streaming `json.Decoder` (token by token, `UseNumber`) that charges **every** value it builds,
  unselected subtrees included, against a per-query budget of 1 000 000 decoded JSON values and a depth
  limit of 64, and stops with `bytes` ("result too large") **before** allocating past it. So a 19 MiB page
  of millions of `{}` fails during decoding, not after (test: 3 000 000 `{}` within the byte limit; a
  concurrent-queries variant checks peak heap stays under a stated bound). Because this decoder yields
  `json.Number` for **every** number, record values included, phase 1 teaches frame mapping to accept it
  without waiting for HTTP-FR-13: `kindOf` (`pkg/plugin/runtime.go:327`) infers it as a number, `toFloat`
  (`runtime.go:372`) converts it, and `parseTime` (`pkg/plugin/timeparse.go:38`) reads it as an epoch like
  a `float64`. Fixtures show a paginated query and the same single-page query produce identical frames
  for inferred numeric columns, explicit numeric fields and epoch-second and epoch-millisecond times.
- **Row and node bounds.** Independently of fields, a query retains at most 1 000 000 raw rows and visits
  at most 10 000 000 decoded JSON nodes during selection, counted while selecting and before rows are
  kept, so millions of `{}` records (zero inferred fields) can't hold hundreds of MiB. Selection is
  **budget-aware**: the paged path uses a visitor over `pkg/manifest/jsonpath.go`'s parsed selector that
  receives the remaining row, node and cell budget and stops at the limit, instead of an evaluator that
  first copies every wildcard match into a slice; a 19 MiB page of seven million `0` items fails without
  allocating the matches (test).
- **Frame size.** Bytes don't bound frame memory: a tiny first row with 10 000 keys and 500 000 empty
  rows would make 5 billion cells. The merged result is bounded **before allocation**: at most 1 000
  inferred fields (`MaxInferredFields`) and at most 5 000 000 cells (rows × fields, `MaxFrameCells`),
  checked as rows are appended, and the **materialized** values (every string, number and time value
  copied into the frame, including object values serialized by `stringify`) may total at most the
  connection's response limit, counted before each copy; exceeding any of these stops with `bytes`
  ("result too large"). This catches 1 000 fields each selecting a 10 MiB object. Frame mapping
  runs under the same deadline as the network reads and checks it every 10 000 rows **and** inside
  collection traversal and value serialization (every 10 000 nodes visited), so one large mapped value
  can't outlive the deadline; test with a single row whose field selects a huge array.
- **Time.** The loop derives a context with the deadline; each page request inherits it, so the HTTP
  client's per-request timeout and the overall deadline both apply, whichever comes first.
  Cancellation (REL-FR-05) stops the loop between and during pages; pages already fetched are dropped.
- **Errors.** A non-2xx page fails the whole query with today's error (HTTP-FR-05) naming the page
  number: `api.example.com returned 500 on page 3: …`. Partial results are not returned on error.
- **Inferred fields.** When `frame.fields` is empty, columns come from the first row of the merged rows
  (today's rule, `inferFields`; page 1 may be empty); keys first seen in later rows are ignored, and the
  Test tab says so.

**Status and error source per stop reason** (`pkg/plugin/errsource.go`, `cancel.go`):

| Stop                               | Status                                                                                      | Error source          | Notes                                                                                                        |
| ---------------------------------- | ------------------------------------------------------------------------------------------- | --------------------- | ------------------------------------------------------------------------------------------------------------ |
| `end`                              | 200                                                                                         | n/a                   |                                                                                                              |
| `max_pages` with `warn`            | 200 with a warning notice                                                                   | n/a                   | Alert queries: as `max_pages` with `error`.                                                                  |
| `max_pages` with `error`           | 400                                                                                         | downstream            |                                                                                                              |
| `bytes`                            | 400                                                                                         | downstream            | Wraps `errResponseTooLarge`, names the total budget.                                                         |
| `time`                             | 504 (`StatusTimeout`)                                                                       | downstream            | Derived deadline; never reported as `cancelled`, since `callerCancelled` looks at the caller's context only. |
| `budget`                           | 429 (`StatusTooManyRequests`)                                                               | downstream            | A per-request, concurrency or pages-per-minute budget (§6.3) ran out before the next page.                   |
| `loop`, `refused`, totals disagree | 502 (`StatusBadGateway`)                                                                    | downstream            | The upstream sent something unusable; messages never quote the cursor or link.                               |
| `error` (a page failed)            | today's mapping: 502 for a non-2xx response, 504 for a timeout, 403 for a host-policy block | as today (downstream) | Message names the page number.                                                                               |
| `cancelled`                        | 499                                                                                         | downstream            | `cancelledResponse` with the meta frame of the pages sent so far.                                            |

### 6.4 Truncation

When `max_pages` stops a loop that still had a next page:

- `onTruncate: warn` (default): the frame keeps the rows and gets a **warning notice**
  (`data.Notice`, as `framesecrets.go` does today): "Showing the first N pages: the API may have more. Raise
  `maxPages` in the manifest (up to 100) or the connection's page limit, or narrow the query." N is
  the effective limit (the lower of the manifest's and the connection's). `meta.custom.pagination.truncated` is
  `true`.
- `onTruncate: error`: the query fails with status 400, error source `downstream`.
- **Alert evaluation** (`backend.FromAlertHeaderName` present, as `pkg/plugin/drafts.go:28` already
  detects; today that flag only reaches `draftAccess`, so `QueryData` passes a new `fromAlert` field of
  the per-request context down to `fetchPages`) **always fails** on truncation, so the rule's error handling (Error, Alerting, OK or Keep
  last state, as the rule author configured) applies instead of evaluating a partial count (decision D3).
- `bytes`, `time` and `loop` stops are always errors: they mean the result is incomplete for a reason
  the author didn't plan for, and `warn` would hide a budget the upstream forced.

### 6.5 Next links (`link` strategy)

A next link is **untrusted upstream data**. `nextLink` accepts it only if all hold, in order, and
otherwise stops with `refused` **before** building a request. Refusal messages, logs and spans never
quote the link or a cursor.

1. Length at most 8 KiB **before and after** resolution (the resolved URL, and every redirect URL, is
   capped at 8 KiB before it is stored or sent, so repeated relative links can't grow it); it parses as a URL reference; a relative reference is resolved against the
   **final URL of the current page's response** (after its redirects, each of which already passed the
   same checks; RFC 3986 §5), so `/v1/a` redirected to `/v1/b/` with `Link: <?page=2>` asks for
   `/v1/b/?page=2` (which needs a declared and approved `scope: "/v1/"` to pass check 5a).
2. Scheme `http` or `https`, no user info, fragment dropped.
3. **Same origin** as the API base, by a new `canonicalOrigin` helper (lower-case scheme and host, IDNA
   A-label, default port removed). The redirect guard's `sameOrigin` is left as it is. An `https` base
   never follows an `http` link.
4. **Under the API base path, compared escaped.** The link's _escaped_ path is compared with the base's
   escaped path segment by segment, byte for byte (RFC 0009 §6.4 rule 2): `/v1` accepts `/v1/x`, not
   `/v1x` or `/v1%2Fx`. In the remainder after the base path the escaped path is checked against an
   **allow-list**, not a deny-list: each segment may contain only `A-Z a-z 0-9 - . _ ~ ! $ & ' ( ) * + , = : @`
   and percent escapes only for `%20` and for sequences that form **valid, shortest-form non-ASCII
   UTF-8** (so `%00`, `%0D`, overlong `%C0%AF` and stray continuation bytes are refused). Every other
   escape (so `%3B`/`%3b`, `%2E`, `%2F`, `%5C`, `%25` in any hex case), a literal `;`, a backslash and
   `.`/`..` segments are refused, which also closes `/v1/..%3B/admin` for gateways that decode before
   handling matrix parameters. The allow-list applies to the **upstream-chosen** part only: segments equal
   byte for byte to page 1's rendered path or the rendered `scope` (frozen by check 5a, and produced by
   `renderPath`, which may emit `%2F` or `%28`) are exempt; the suffix after them is checked. `checkSegments` is not
   reused: it decodes once and is safe only for manifest paths that `url.PathEscape` already encoded.
5. **Base query kept.** Every query key of the API base keeps its exact ordered values in the link
   (`?tenant=a` can't become `?tenant=b`).
   5a. **Rendered request kept (continuation scope).** The manifest's rendered request also binds the
   link, because a tenant often lives in `request.path` or `request.query`, not in the base URL: the
   link's escaped path must **equal** page 1's rendered path (`/api/tenants/a/items`), unless the
   manifest declares `pagination.scope`, a path template rendered like `request.path` (for example
   `/api/tenants/${config.tenant}/`) that the link's path must then start with segment by segment, **after joining the rendered scope to
   the base URL's path** exactly as `joinPath` joins `request.path` (base `/api`, scope `/tenants/acme` →
   `/api/tenants/acme`); a non-root base URL fixture covers it. The
   scope must be a segment prefix of `request.path`'s **template** that keeps every templated segment
   (so `/api/tenants/` is invalid for `/api/tenants/${config.tenant}/items`): a scope can widen the static
   tail, never drop a tenant-bearing segment. At runtime the rendered scope must also contain page 1's
   rendered path segment-wise (page 1's path starts with it), and the scope's **literal** segments pass the same
   allow-list as an upstream suffix, so a scope like `/v1/..;` can't grant an exemption; segments produced
   by rendering a template value through `renderPath` (a tenant `a/b` rendered as `a%2Fb`) are trusted
   like page 1's frozen path (encoded-tenant test). Scope templates may reference only `${config.*}`
   values, never query params, so a scope renders identically on every run of a connection.
   Because a tenant can also be a **literal** segment (`/api/tenants/a/items`), any scope shorter than page
   1's rendered path is a widening that the **connection** must approve, **per query**, and so is any
   non-empty `continuationKeys`: the connection editor lists each paginated query's scope template (and
   its rendering for this connection) and its continuation keys, and stores the approved values in
   `jsonData.paginationApprovals[<queryId>] = {scope, renderedScope, continuationKeys: {<key>: {template, rendered}}}`:
   the scope template and its rendering for this connection, and each key's manifest template or literal
   and its rendered initial value, exactly as shown. The runtime renders both again before page 1, so a
   changed manifest default (an unset `config.tenant` defaulting to `b` instead of `a`) or connection value
   no longer matches; a query whose scope, keys
   or initial values differ from its approval, or that widens without one, is refused **before page 1**
   (nothing is sent) with an actionable error. `continuationKeys` may not name a key that `request.query` binds to a `${config.*}` value (a
   connection-bound `tenant` can never become mutable); a key with a **literal** value (`page: "1"`) may be
   listed, the literal being only its initial value on page 1, because the per-query approval shows the
   connection owner every mutable key and its initial value and stores that value, so a republish that
   changes `tenant=acme` to `tenant=victim` needs re-approval (fixture). Multi-query and
   sibling-tenant (`tenant` listed as a continuation key, not approved) fixtures.
   Without a declared scope, links must keep page 1's exact path. Literal-tenant trap test
   (`/api/tenants/a/items`, scope `/api/tenants/`, link to `/api/tenants/b/export`, not approved). Validation fixture and a broad-scope sibling-tenant trap test. Every
   query key declared in `request.query` (other than page variables **and keys listed in
   `continuationKeys`**, which may change even if page 1 sent them, e.g. `page=1` → `page=2`) keeps its **presence and ordered
   values** from page 1: sent keys must appear with exactly the rendered values, and declared keys that
   page 1 omitted (an empty optional value) must stay absent, so `tenant=b` can't be introduced. Before
   page 1, a `request.query` key that would override a base-URL query key with a different value is
   refused (validation for static and template URLs, runtime for input URLs), since checks 5 and 5a could
   never both hold. The link may add or change only **continuation keys**: those
   declared in `pagination.continuationKeys` (for `link`, e.g. `["page", "cursor", "$skiptoken"]`); any
   other added key (`all_tenants=true`) is refused, and a declared `request.query` key can only be a
   continuation key if it isn't otherwise bound. An upstream that drops or changes bound keys is
   refused; the author can't loosen this except through `scope` for the path and `continuationKeys`.
   **Order and parsing.** Before checks 5 and 5a, the query string is parsed **strictly**: any parse
   error, a `;` separator or an ambiguous pair refuses the link (`url.Values` silently drops malformed
   pairs), and only the validated pairs are re-encoded and sent. The runtime-owned API key parameter is
   removed first and excluded from the compared key sets of checks 5 and 5a, then set again only by the
   shared setter, so an echoed or stale key neither fails check 5a nor survives.
6. **No connection secret** in the URL, **host and user info included** (checked before dialling, so a
   secret never reaches DNS; test with a secret-bearing host), other than the API key query parameter: for a query-param API key
   (`apiKey.in: query`) the parameter named `apiKeyName(m)` is **removed** from the link and set again by
   the runtime's own rule. The check compares the raw secrets **and every form the runtime sends** (`sentCredentials()`, e.g. Basic's
   `base64(username:password)`) against the complete decoded request target (path, `?` and query
   together) as well as its components. Every other component (each path segment, each query key and value) is
   **percent-decoded** (any hex case, every byte, so `%73` for `s` counts) and compared with the
   connection's secrets, and so are the **fully decoded path and the fully decoded query string** as
   wholes (a secret like `abc/def` across two segments); a match, or a component that still holds a percent escape after one decode
   (double encoding), refuses the link. `containsAny`'s three fixed spellings are not enough. Summaries
   and logs redact every percent-encoded spelling the same way (as RFC 0008 #74 row 112 requires for
   all redaction).

The request is then built with the manifest's method (`GET`), headers (rendered as on page 1, without
page variables), `Accept` and credentials added **only** through `setAuth` and the shared API-key setter
(RFC 0009's `Use` accessor once it lands), never by a copy in `buildNextRequest`. Only the URL comes from
the link. The manifest's `request.query` values are **not** re-added; the link must already carry them
unchanged (check 5a), so the upstream continues the same request and can't widen it.

**Redirects.** Every page of a paginated query uses a stricter `CheckRedirect`: a hop outside the API
base (canonical origin **and** escaped path prefix, checks 3-4), that changes, adds, duplicates or
removes a value of a base query key (check 5), that fails check 5a (page 1's rendered path or the declared `scope`, and every declared query value), or
that fails check 6 is **refused**, same origin or not,
and **whether or not the request carries credentials** (a paginated query never leaves the API base,
so there is no credential-free exception to reason about). Every hop of a paginated query is checked the same way as a next link, so a tenant boundary in
the base query (`?tenant=a`) can't be crossed by `302 Location: /api?tenant=b`. Without this, a valid next link answering `302 /tenant-b/export`
would carry the token to a sibling prefix, because today's `redirectPolicy` keeps credentials on any
same-origin hop (`pkg/plugin/redirect.go:33-35`). The 3-hop limit and dial-time host policy
(`pkg/netguard`) still apply.

**Method and body on redirects.** Any paginated request that is **not a GET**, or has a body (POST with or
without a body, or GET with a body, which the cursor, offset and page strategies allow), may follow only
`307`/`308`,
which keep the method and body; a `301`/`302`/`303`, which Go turns into a `GET` without the body, is
refused, so a redirect can't drop the cursor and filters while keeping credentials. Phase-1 tests cover
each status.

**Per-query state without shared mutation.** The redirect policy and the continuation sanitiser need
per-query state, but the connection's `http.Client` and tracing middleware are shared
(`pkg/plugin/httpclient.go:80-82`, `tracing.go:54-76`). They are never mutated per query: the client
keeps one `CheckRedirect` that reads the query's `pageGuard` (scope, pinned keys, seen continuation
values) from the request context and applies today's policy when there is none, and the tracing
middleware reads the same context value. A `-race` test runs paginated and non-paginated queries on one
connection concurrently.

**Strategy-owned keys on redirects.** For every strategy, `link` included (its `continuationKeys`), the
query keys whose values
were rendered from page variables on the request being redirected (`offset`, `limit`, `cursor`, …) are
**pinned**, not free: a redirect hop must keep each of them with exactly the value sent (order may
change, since servers canonicalise query order), so the same page can be redirected but not moved to
another one (a `link` page `?page=1` can't be redirected to `?page=5`: advancement happens only through
next links); every other key follows check 5a as usual. The **path** is pinned the same way for `link`
pages after the first: a redirect hop must keep the escaped path of the request being redirected byte for
byte, since a link's continuation can live in the path (`/v1/continue/token-A` can't be redirected to
`/v1/continue/token-B`, test). Page 1 and the other strategies keep check 5's path rule.

**Approvals are credential-bound (RFC 0009).** `jsonData` is writable by anyone who can edit the
connection, and a widening approval can let a link reach a sibling resource with the stored token. So
`paginationApprovals` is part of the state that retained credentials are bound to: when RFC 0009 lands,
its `templatesDigest` input for each paginated query includes the query's `pagination` block and the
connection's approval for it, so an approval-only edit is `config_changed` and needs the credentials
re-entered (regression test). Approvals therefore ship **only with or after RFC 0009** (phase 2 depends
on it, §13 and §14); before that, no approval can be stored, so a scope can't widen and
`continuationKeys` can't be used, which is the safe default. This RFC proposes that amendment to
RFC 0009.

**RFC 0009 (#78).** When it lands, its single send-site check (canonical API base with path prefix,
positions) is **added to** these checks and runs on every page and every hop; this RFC's checks stay as
the earlier, page-specific refusal. Nothing here weakens RFC 0009; it doesn't need to land first because
this RFC brings its own path-prefix redirect check for paginated queries, shipped in **phase 1** with
the first paginated strategy (cursor, offset and page requests can be redirected too).

**Continuation tokens are masked.** Cursors and next links can be bearer-like (pre-signed or
session-bound continuation tokens), and today's redaction only knows the connection's own secrets.
So, structurally and not by value matching: a query value or JSON body value rendered from `${__page.cursor}` is
shown as `<cursor>` in request summaries (the body preview is built from a masked render, before
truncation), `executedQueryString`, the trace URL (`traceableURL`) and logs; for every URL the upstream chose (a next link,
or any redirect hop on **any** page, page 1 included), the path after the frozen rendered path or scope
is shown as `/<continuation>` and every query **key and value** other than the bound keys as
`<continuation>` (a token can sit in the path, a value or a key name); the `Link` response
header is masked whole in inspected responses; in inspected body previews **every continuation
value seen so far in the query** (all cursors and links, raw and in any escaped spelling, wherever they
appear, e.g. a `previous_cursor` echo) is replaced by `<continuation>` before truncation, and a preview
that can't be sanitized is withheld; continuation values never reach returned frames (decision D9, stricter): every value the **upstream**
chose (each cursor, whatever its type or length, and each next-link URL) is registered as a frame token,
and the node at the `next` JSONPath is replaced by `<continuation>` in the decoded body **before** frame
mapping (so `frame.rows: "$"` with inferred fields shows `<continuation>`). Neither length nor equality with
a row field proves a cursor isn't a credential, so there is no heuristic exemption. Values the
**runtime** generates (offsets, page numbers) are counters, not upstream secrets, and are never
registered. Tokens of at least 8 characters are masked wherever they appear in a cell; shorter tokens and
numeric cursors are masked only in cells whose **whole** value equals them, so `page=2`-style collisions
can't alter a cell like `item-2` (test). The one exception is explicit: `pagination.recordCursor: true`
(`cursor` only) declares that the cursor is a record identifier (`next: "$.items[-1].id"` or a
`$.next_cursor` naming the next page's first record); its values are then not registered as frame tokens,
so record IDs and joins stay intact, and they stay masked in URLs, summaries, traces and logs. The flag is
listed in the manifest diff and shown in the connection's Pagination section. Fixtures: an API echoing an
opaque cursor in a row (masked), a short and a numeric cursor echoed as a whole cell (masked) and inside a
longer cell (untouched), and a UUID record cursor with `recordCursor: true` (intact). Matching does **not** enumerate escaped spellings (that grows exponentially):
each text is normalised once into a decoded view (percent-decoding and JSON unescaping) with a map back to
source positions, tokens are matched on that view with one automaton, and the mapped source spans are
masked; text that can't be decoded unambiguously is withheld instead. At most 1 000 continuation values
are tracked per query; reaching that bound stops the query with `budget` before another request. The
work checks the query context every 10 000 cells, so redaction can't run
past the deadline or a cancellation; and transport errors for pages after the first name the
host and page number only, never the URL (HTTP-PAG-18). The same pagination-aware sanitiser runs
on exception messages recorded on spans. Because the tracing middleware ends each HTTP span before the
body is decoded, values discovered later can't be masked after the fact: for a paginated query, every
hop's `http.url` attribute (page 1 included) records the origin, the manifest's **unrendered**
`request.path` template (`/v1/tenants/${config.tenant}/items`, never a rendered or upstream-chosen path)
and the query **keys** only, every query value written as `<redacted>`, with no value-based masking
needed (tests: a bound page-1 path or query value later returned as the cursor, and a token-bearing path
in an approved next link, never appear in any span).

**Error bodies.** For every page after the first, **and** for any page (page 1 included) that was
reached through a redirect carrying upstream-chosen continuation values, **every** error snippet of the page (`errorSnippet`: the
non-2xx path, `pkg/plugin/response.go:54-55`, and the decoding-error path in `decodeJSON` for a 200
non-JSON body such as an HTML login page) is redacted for **every continuation value seen so far in the query** (not only this page's, so a
page-3 error echoing a page-1 `previous_cursor` is covered): every occurrence of each cursor or next-link
URL (and its path suffix, query keys and values), raw and in any
percent-encoded or JSON-escaped spelling, becomes `<continuation>` **before** the snippet is cut, the
same redact-then-cut order as AUTH-NFR-01. Tests: page 2 answers 400 with a body echoing its token, and 200 `text/html` echoing it; page 1
redirected to `?cursor=opaque-token` is refused (it introduces a pinned key) with a message that names no
value; a page 2 redirected with its cursor unchanged then answering 400 or 200 HTML that echoes it; an offset page
redirected to the same path with its keys reordered (allowed) or with another `offset` (refused).

**All exported metadata, not only designated locations.** Every continuation value seen in the query
(cursors, links, redirect-introduced query values) is redacted, before truncation, from **every**
exported text: all response headers and body previews of every page (failed responses included, which
read `res.raw` separately from `errorSnippet`), request summaries of redirect hops (a copied query
value), error snippets, logs and span attributes. Tests cover successful and failed responses echoing a
token in another header or body property and a redirect copying it (HTTP-PAG-18).

**Inspection metadata is bounded.** Inspected queries keep response headers only for page 1 and the last
page, at most 16 KiB of headers per page and 64 KiB per query (the rest replaced by a "headers
truncated" marker); per-page summaries of the other pages carry status, rows, bytes and duration only.

### 6.6 Interaction with other features

- **Retries (HTTP-NFR-04)** apply per page when built; a retried page counts once against `maxPages`
  and its bytes count against the budget. **Every outbound attempt** (each redirect hop and each
  retry) is reserved against the per-request page budget, the per-connection pages-per-minute bucket and RFC
  0001's `calls` budgets before it is sent (so a page with three redirect hops costs four units); `maxPages` keeps counting logical pages.
- **RFC 0001 composite pipelines (#61):** each page is one call against the pipeline's `calls` budget
  and its per-connection calls-per-minute budget (CMP-FR-14); a step that paginates reports
  `budget=calls` before the page budget if that is smaller. This RFC adds no pipeline syntax. The
  query's `pagination` block is part of RFC 0001's flow-source digest, so changing it on a query that
  feeds an approved flow requires reconfirmation there; for single-service use it stays in `Changes`.
- **RFC 0003 query variables (#66):** a variable query that paginates follows the same loop and the
  same caps; its option budgets apply to the merged rows.
- **RFC 0009 (#78):** see §6.5. Pagination approvals (phase 2) depend on it: they are bound to retained
  credentials through its `templatesDigest`, and this RFC proposes that amendment there.
- **Frame secrets (AUTH-NFR-07):** `frameRedactor` runs once on the merged frame, as today.

### 6.7 Interfaces

```go
// pkg/manifest
type Pagination struct {
    Type       string `json:"type"`
    MaxPages   int    `json:"maxPages,omitempty"`
    Size       int    `json:"size,omitempty"`
    Next       string `json:"next,omitempty"`
    Items      string `json:"items,omitempty"`
    Start      *int   `json:"start,omitempty"`
    FirstPage  *int   `json:"firstPage,omitempty"`
    Total      string `json:"total,omitempty"`
    TotalPages string `json:"totalPages,omitempty"`
    Source     string `json:"source,omitempty"`
    Scope      string `json:"scope,omitempty"`
    ContinuationKeys []string `json:"continuationKeys,omitempty"`
    OnTruncate string `json:"onTruncate,omitempty"`
}
// QueryType gains: Pagination *Pagination `json:"pagination,omitempty"`

// pkg/plugin
type pageStop string // end, max_pages, bytes, time, budget, loop, refused, error, cancelled
type pageResult struct {
    rows      []any
    pages     []exchange // summaries; bodies only for page 1 and the last page when inspected
    bytes     int
    stop      pageStop
    truncated bool
}
func (d *Datasource) fetchPages(ctx context.Context, m *manifest.Manifest, qt *manifest.QueryType, v vars, fromAlert, inspect bool) (pageResult, error)
func nextLink(base, final *url.URL, raw string, scope continuationScope, m *manifest.Manifest, secrets []string) (*url.URL, error)
func canonicalOrigin(u *url.URL) string
func pagedRedirectPolicy(base *url.URL, scope continuationScope, secrets func() []string) func(*http.Request, []*http.Request) error
// continuationScope: page 1's rendered path or the rendered pagination.scope, and the declared query values page 1 sent
func parseLinkNext(h http.Header) (string, bool) // RFC 8288, rel="next", first match
```

**Frame metadata.** `custom.request` and `custom.response` stay page 1's (backward compatible with
`TestTab.tsx` and the query inspector); `custom.pagination = {pages, stop, truncated}` is always set;
`custom.pages[]` (per-page summaries) is sent **only when the query is inspected**, so dashboard frames
stay small. The TypeScript types in `RequestDetails.tsx` gain both.

`src/shared/manifest.ts` gets the same type and validation rules; the schema change is made in
`src/schemas/manifest.schema.json` and copied to Go by `go generate`.

## 7. Security considerations

The upstream is untrusted: it controls cursors, next links, totals, page sizes and timing. Manifest
authors are registry editors (trusted to describe an API, not to exfiltrate credentials, per RFC 0009).

| #   | Threat                                                                                                                                                                                             | Mitigation                                                                                                                                                                                                                                                                                                                                                                                     | Requirement                                        |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------- |
| T1  | Next link to another origin carries the connection's credentials there.                                                                                                                            | Same-origin and under-base-path check before building the request; refuse, never strip-and-follow (§6.5 steps 3-4).                                                                                                                                                                                                                                                                            | HTTP-PAG-06                                        |
| T2  | Next link escapes the base path on a shared gateway host (`/tenant-a/` → `/tenant-b/`, `/v1/..;/admin`, `%252e%252e`, `/v1%2Fx`).                                                                  | Escaped, segment-by-segment comparison with the base path; `;`, `%25`, encoded dots and slashes refused in the remainder; base query values kept (§6.5 steps 4-5); fuzz seeds for each.                                                                                                                                                                                                        | HTTP-PAG-06                                        |
| T3  | Next link carries user info, a downgraded scheme or an echoed secret.                                                                                                                              | Refuse user info and `http` from an `https` base; remove and re-set the API key parameter; refuse any other secret value (§6.5 steps 2, 3, 6).                                                                                                                                                                                                                                                 | HTTP-PAG-07                                        |
| T4  | Upstream-controlled cursor injected into the path, host or a header (traversal, header splitting), including through a manifest written straight to the registry or a user param named `__page.*`. | Validators allow `${__page.*}` only as whole query or JSON-body values; at runtime only those renderers see `pageVars` and `checkPagePositions` runs before page 1; on paginated queries `__page.` names are reserved (user params refused; declared params, defaults and connection fields with those names rejected), other `__` names untouched; cursor ≤ 4 KiB without control characters. | HTTP-PAG-03, HTTP-PAG-04                           |
| T5  | Amplification: unbounded pages per query, multiplied by alert rules, dashboards and Grafana HA replicas (each replica evaluates alert rules, so load is pages × rules × replicas).                 | `maxPages` default 10, hard cap 100; an admin-set per-connection ceiling `maxPages` (HTTP-PAG-15); sequential pages; a per-request page budget and per-connection concurrency and pages-per-minute budgets that don't wait for RFC 0001 (§6.3); pages-per-query metric.                                                                                                                        | HTTP-PAG-08, HTTP-PAG-12, HTTP-PAG-15, HTTP-PAG-19 |
| T6  | Memory exhaustion: many pages each just under the per-response limit.                                                                                                                              | One byte budget for the whole query (connection response limit, max 20 MiB); each page's read limit is what remains; raw bodies dropped.                                                                                                                                                                                                                                                       | HTTP-PAG-09                                        |
| T7  | Slow-drip upstream keeps a query and a goroutine alive across many pages.                                                                                                                          | One deadline for the whole query (connection timeout, max 120 s) plus cancellation.                                                                                                                                                                                                                                                                                                            | HTTP-PAG-10                                        |
| T8  | Infinite loop: the upstream returns the same cursor or link, or a cycle.                                                                                                                           | `seen` set of cursors and canonical next URLs; a repeat is an error.                                                                                                                                                                                                                                                                                                                           | HTTP-PAG-11                                        |
| T9  | Silent partial data in alerting hides an incident.                                                                                                                                                 | Truncation fails alert queries always; dashboards get a warning notice.                                                                                                                                                                                                                                                                                                                        | HTTP-PAG-05                                        |
| T10 | `POST` body replayed to an upstream-named URL.                                                                                                                                                     | `link` strategy only with `GET` (validation).                                                                                                                                                                                                                                                                                                                                                  | HTTP-PAG-02                                        |
| T11 | Secrets or bearer-like continuation tokens in per-page summaries, inspected bodies, logs, traces or transport errors.                                                                              | Connection secrets redacted in every percent-encoded spelling; cursors, next-link query values, the `Link` header and the `next` value masked structurally; page errors name host and page only (§6.5).                                                                                                                                                                                        | HTTP-PAG-13, HTTP-PAG-18                           |
| T15 | A small response expands into billions of frame cells (many inferred keys × many empty rows).                                                                                                      | At most 1 000 inferred fields and 5 000 000 cells per query, checked before allocation; mapping runs under the query deadline (§6.3).                                                                                                                                                                                                                                                          | HTTP-PAG-17                                        |
| T12 | An older build mis-reads the new block, or a rolling upgrade breaks a manifest by surprise.                                                                                                        | `additionalProperties: false`: older replicas reject the whole manifest (every query of it fails, by design); publishing with `pagination` needs the admin switch, turned on after every replica is upgraded (§6.1).                                                                                                                                                                           | HTTP-PAG-01, HTTP-PAG-16                           |
| T13 | A valid next link or page answers with a same-origin redirect to a sibling path prefix, another tenant in the rendered path, or another base-query or declared-query tenant.                       | Every redirect hop of a paginated query is refused, with or without credentials, unless it passes checks 3-6 including 5a (rendered path or `scope`, declared query values) (§6.5 Redirects).                                                                                                                                                                                                  | HTTP-PAG-06, HTTP-PAG-20                           |
| T14 | A malformed `next`, a silently capped `per_page`, a filtered or array-valued `frame.rows` ends the loop early and an alert evaluates a partial count.                                              | Non-scalar `next` is an error; offset advances by the raw item count; raw items count the elements of a single matched array; a short page never ends the loop (only an empty page or the declared totals do); disagreeing totals fail (§6.3).                                                                                                                                                 | HTTP-PAG-05, HTTP-PAG-11                           |

No existing control is weakened: the redirect guard, host policy, method and header rules, response
limit and timeout all still apply, and the limit and timeout become **stricter** for paginated queries
(whole query instead of per request).

## 8. UX

- **Definition tab.** The JSON editor's schema autocomplete (MAN-FR-10) offers `pagination` and its
  keys with descriptions; inline errors use the validators' messages (e.g. "`${__page.cursor}` can only
  be used in query values and the request body").
- **Pagination approvals (phase 2).** The connection editor gets a **Pagination approvals** section: for
  each paginated query that widens its scope or declares `continuationKeys`, it shows the query label,
  the scope template and its rendering for this connection, the keys and their initial values, and an
  **Approve** button; an approval that no longer matches the manifest shows as **Needs re-approval** with
  the difference, and queries refused for a missing approval explain which query and what to approve.
  RTL tests cover approve, changed scope and refused-query cases.
- **Settings.** The app configuration page gets the **Allow pagination in manifests** switch (and in
  phase 2 **Allow link pagination**) as `Switch` fields in a `FieldSet` with a description of the
  replica requirement; the connection editor's request limits (`RequestLimits.tsx`) get a **Max pages**
  `Input` (1 to 100, empty = manifest's value) and updated help saying timeout and response size apply
  to the **whole** query, all pages included, for paginated queries. Publishing while a switch is off
  shows an `Alert` in the publish dialog naming the switch and who can turn it on. RTL tests cover all
  three.
- **Test tab.** The response panel (`src/pages/manifest/TestTab.tsx`, `RequestDetails.tsx`) gains a
  **Pages** section: a compact table built from `@grafana/ui` (`InteractiveTable`) with page number,
  status, rows, bytes and duration, and the stop reason as a `Badge` (`end` green, `max_pages` orange,
  errors red, as `StatusBadge` in `RequestDetails.tsx` does) and an accessible label ("Pages of this
  query"). Each row expands (`renderExpandedRow`) into the existing `RequestDetails` for that page; only
  page 1 and the last page include response bodies. Truncation shows an `Alert` with severity
  `warning`, a refused link or a budget stop one with severity `error`, each with the reason and the
  fix. When inferred columns ignored keys first seen after the first row, a short text under the table
  says so.
- **Query editor and panels.** No new controls; truncation shows as Grafana's standard frame notice on
  the panel. The query inspector's executed query reads `GET https://…/v1/incidents (+4 pages)`.
- **Docs.** The manifest reference (README, MAN-NFR-03) gets one example per strategy.

## 9. Observability

- **Metrics** (bounded labels, OBS-NFR-01; labels from `rec.labels()`, unknown values as `unknown`;
  drafts skipped as `observeQuery` does, `pkg/plugin/metrics.go:92-95`):
  `entire_pagination_pages_per_query` histogram (buckets 1, 2, 5, 10, 20, 50, 100) by `manifest`,
  `query`; `entire_pagination_stops_total` counter by `manifest`, `query`, `reason` with the eight fixed
  values `end`, `max_pages`, `bytes`, `time`, `loop`, `refused`, `budget`, `error`, `cancelled` (added to OBS-FR-02's
  list). `entire_requests_total` keeps counting queries, not pages; response byte metrics become per
  query.
- **Logs.** The query log line (OBS-FR-01, `pkg/plugin/querylog.go`) adds `pages`, `paginationStop`,
  `truncated`; `upstreamBytes` and `upstreamMs` become totals across pages.
- **Traces.** No new span per page: the existing SDK-compatible `HTTP Outgoing Request` span
  (`pkg/plugin/tracing.go:64`), one per round trip, gets `entire.page` and `entire.page.of` attributes
  from the request context. Query-level attributes (`entire.pagination.pages`, `entire.pagination.stop`)
  arrive with the query span of OBS-FR-03 (still `Todo`) and are not a phase-1 deliverable.
- **Dashboards.** The repository has no bundled dashboard yet; the README's metrics section gets example
  PromQL for pages per query (p50/p95) and stops by reason instead.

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
  page 2, cancellation mid-loop, `maxPages` with `warn`, `error` and the alert header (also on the
  draft path). Also: a valid link answering `302` to a sibling prefix (T13), `..;`, `..%3B`, `..%3b`, `%252e%252e`,
  `/v1%2Fx`, a changed base query value, a secret echoed as `%73…` or double-encoded, a redirect followed
  by a relative link (resolved against the final URL), `/a` redirecting to `/b` whose page links to `/b` (a `loop` error, never duplicate rows), tenant swapped in the rendered path and in a declared query value, a dropped declared query key, a
  link under and outside a declared `scope`, 100 refs × 100 pages against the request budget, budget exhaustion through redirect hops, concurrent
  requests against the semaphore, the token bucket on a fake clock, `$.items` array with exactly `size` and with
  fewer items than `size` (loop continues to the empty page), 10 000 inferred keys × 500 000 rows
  (refused before allocation), cursor masked in summary/trace/log (query and JSON body), a next link with a token in its path
  (`/v1/continue/opaque-token`) masked in summary and trace, `Link` header and `next` value masked
  in inspected output, `prefix-${__page.cursor}` written past the validator (runtime refusal), a redirect that changes or removes a base query value (`302` to
  `?tenant=b` or without `tenant`), offset with nested `frame.rows`, a capped `per_page` with
  `total`, a non-scalar `next`, a manifest with `${__page.cursor}` in a header written past the
  validator (runtime refusal), a user param `__page.cursor`, one revision across a mid-loop cache
  refresh, the stop-reason → status/source table, `custom.pages` absent when not inspecting, and the
  byte budget counting page 1's retained body. Metric and log fields asserted with injected collectors
  and loggers; `go test -race` on `fetchPages`.
- **Old builds.** A fixture showing that the pre-RFC schema rejects a manifest with `pagination`; tests
  that publishing with `pagination` is refused while the admin switch is off.
- **Fuzz.** `FuzzNextLink` over `nextLink` asserting that any accepted URL has the base's canonical
  origin, its escaped path prefix and its query values, seeded with every refused spelling above.
- **Benchmark.** HTTP-NFR-05 benchmark (still to be written) includes 10 pages of 100 KiB; overhead per page stays under
  the per-request budget.
- **Frontend.** RTL tests for the Pages section (stop badges, truncation alert, expanded rows, table
  label), the admin switch, and TypeScript `compareManifests` parity with Go.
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
4. **Page limits only per connection instead of per manifest.** Rejected: the author knows the API's
   page size. Both exist instead: the manifest's `maxPages`, and an optional per-connection ceiling
   (`jsonData.maxPages`, 1 to 100) that only lowers it, so an admin can limit what a registry editor's
   manifest does against internal targets (HTTP-PAG-15).
5. **Return partial results with an error** on `bytes`/`time`. Rejected: Grafana panels hide frames of
   failed queries inconsistently, and alerting must not evaluate them.

## 12. Pros and cons

**Pros:** closes two P1 requirements; works for alerting; no new trust in the upstream; stricter
budgets for paginated queries; reuses `buildRequest`, `doJSON`, redaction and the redirect guard.

**Cons:** paginated queries are bounded by one timeout and one byte budget, so slow APIs with many
pages need a higher connection timeout; sequential pages are slower than parallel ones; cross-origin
next links (some pre-signed URL APIs) are not supported.

## 13. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                     | Requirements                                                                                                          |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------- |
| 0     | **Gate** (evidence on the minimum and latest supported Grafana, recorded in the RFC): alert evaluation ignores frame notices; a query error with status 4xx/5xx follows the rule's configured error state; `FromAlert` is set on alert and recording-rule queries. If any fails, D3 is redesigned before phase 1.         | none                                                                                                                  |
| 1     | Format and validators (Go, TS, schema, fixtures, compare); runtime loop for `cursor`, `offset`, `page`; `pagedRedirectPolicy` with its path, query and secret checks and destination trap tests; with runtime placement checks; budgets; truncation; status table; admin switch and per-connection ceiling; metrics, logs | HTTP-PAG-01…05 (non-link parts), 06, 07 and 20 (redirect parts), 08…12, 13 (Go summaries), 14…19 (16: first switch)   |
| 2     | `link` strategy (header and body) with the next-link checks; pagination approvals (after RFC 0009 lands), fuzz test; Test tab Pages section; samples; e2e; docs                                                                                                                                                           | HTTP-PAG-01, 02 and 16 (link parts: format, validation, second switch), 06, 07 and 20 (next-link parts), 13 (UI part) |

Phase 2 ships `link` separately so the destination check gets its own review and fuzzing before any
upstream-named URL is followed. Phase-1 validators **reject** `type: link` ("not supported by this
version"), and phase 2 adds a **second** admin switch (`features.paginationLink`), so neither the format
nor the first switch lets anyone publish a strategy some replicas can't run. An old manifest is unaffected; a new one opts in explicitly, and its
publish waits for the admin switch (§6.1 Rolling upgrades).

**Definition of done:** every requirement row `Done` with its acceptance test; trap-server tests and
the fuzz target in CI; sample manifests pass e2e; README reference updated; MAN-FR-13 and HTTP-FR-08
set to `Done`.

## 14. Dependencies

- TST-FR-05 mock API server (done, #57) for pagination endpoints.
- RFC 0009 (#78) is **not** a prerequisite for phase 1, which brings its own path-prefix redirect check for
  paginated queries (§6.5); when RFC 0009 lands its send-site check is added on every page. It **is** a
  prerequisite for pagination approvals in phase 2 (widening scopes and `continuationKeys`), which are
  bound to retained credentials through its `templatesDigest`.
- RFC 0001 (#61) counts pages as calls if it lands later.

## 15. Decisions on the open questions

| #   | Question                                                           | Decision and reasons                                                                                                                                                                                                                                              |
| --- | ------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| D1  | Per-response or whole-query byte limit?                            | Whole query (stricter). A per-page limit gives `maxPages ×` memory and is invisible to operators.                                                                                                                                                                 |
| D2  | Per-request or whole-query timeout?                                | Whole query. Same reason; the connection timeout's ceiling (120 s) stays the bound users already know.                                                                                                                                                            |
| D3  | Truncation in alerting?                                            | Always an error, whatever `onTruncate` says: partial counts in alerting can hide incidents, and notices aren't shown there.                                                                                                                                       |
| D4  | Follow cross-origin next links without credentials?                | No (stricter on security; §11 alternative 3).                                                                                                                                                                                                                     |
| D5  | Re-add the manifest's query values to a next link?                 | No, but **require** them: the link must keep page 1's rendered path (or the declared `scope`) and every declared query value unchanged (check 5a), so an upstream can't move a request to another tenant rendered in the path or query.                           |
| D6  | Page variables in headers (some APIs take the cursor in a header)? | No in v1: header values are where splitting risks are, and no API in the use cases needs it. A later amendment may allow it with a stricter value grammar.                                                                                                        |
| D7  | Per-connection page ceiling?                                       | Yes (stricter): an admin can lower `maxPages` per connection; it can never raise it above the manifest's value or 100.                                                                                                                                            |
| D8  | How are older replicas protected?                                  | Fail closed (they reject the manifest) and an admin switch gates publishing until every replica is upgraded.                                                                                                                                                      |
| D9  | Mask short, numeric and record-equal cursors in frames?            | Yes (stricter; decided in revision 39, replacing the open owner question on thread 4998371586): every upstream-chosen continuation value is masked in frames, short and numeric ones as whole cells only; the only exception is an explicit `recordCursor: true`. |

The Grafana plugin docs index (`https://grafana.com/developers/plugin-tools/llms.txt`) could not be
fetched during drafting; the platform facts this RFC relies on (`backend.FromAlertHeaderName`,
`data.Notice`, error sources) are taken from the SDK as the code already uses them
(`pkg/plugin/drafts.go`, `framesecrets.go`, `errsource.go`).

## 16. Review log

| #   | Reviewer                                                                                                        | Finding                                                                                                                                                                                                                                               | Resolution                                                                                                                                                                                                                   |
| --- | --------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (persona)                                                                                    | H1: a same-origin redirect from a valid next link reaches a sibling path prefix with credentials (`redirect.go:33-35`)                                                                                                                                | §6.5 Redirects: `pagedRedirectPolicy` refuses hops outside the API base while credentials are attached; T13; trap test                                                                                                       |
| 2   | security-architect (persona)                                                                                    | H2: decoded-path prefix check misses `..;`, `%252e`, `/v1%2Fx`                                                                                                                                                                                        | §6.5 step 4: escaped byte-wise segment comparison; refused characters in the remainder; `checkSegments` not reused; fuzz seeds                                                                                               |
| 3   | security-architect (persona)                                                                                    | M1: page-variable placement enforced only by validators; user params can set `__page.*`                                                                                                                                                               | §6.2: `pageState` only on query/body renderers; `__` params refused; runtime test past the validator; T4                                                                                                                     |
| 4   | security-architect (persona)                                                                                    | M2: base query not checked; "replaced by" RFC 0009 contradicts "stricter applies"                                                                                                                                                                     | §6.5 step 5 keeps base query values; RFC 0009 check is added, not a replacement; credentials only via `setAuth`/shared setter                                                                                                |
| 5   | security-architect (persona)                                                                                    | M3: non-scalar `next`, capped `per_page`, filtered rows end the loop silently, against D3                                                                                                                                                             | §6.1/§6.3: non-scalar `next` is an error; `size` must be sent; `items` raw count; offset += `size`; disagreeing totals fail; T14                                                                                             |
| 6   | security-architect (persona)                                                                                    | L1: which URL a relative link resolves against; links and cursors in messages                                                                                                                                                                         | §6.5 step 1: the URL sent for the page; messages, logs and spans never quote them                                                                                                                                            |
| 7   | security-architect (persona)                                                                                    | L2: changing `sameOrigin` loosens the redirect guard                                                                                                                                                                                                  | New `canonicalOrigin` helper; `sameOrigin` unchanged                                                                                                                                                                         |
| 8   | security-architect (persona)                                                                                    | L3: a registry editor can set 100 pages against internal targets                                                                                                                                                                                      | Per-connection ceiling `jsonData.maxPages` (HTTP-PAG-15, D7)                                                                                                                                                                 |
| 9   | system-design-architect (persona)                                                                               | High: older replicas reject the whole manifest during a rolling upgrade                                                                                                                                                                               | §6.1 Rolling upgrades: admin switch gates publishing (HTTP-PAG-16, D8); T12 reworded                                                                                                                                         |
| 10  | system-design-architect (persona)                                                                               | High: per-page and query spans don't exist; OBS-FR-03 is Todo                                                                                                                                                                                         | §9 Traces: attributes on the existing outgoing span; query-level attributes wait for OBS-FR-03                                                                                                                               |
| 11  | system-design-architect (persona)                                                                               | Offset counted frame rows, which flattening changes                                                                                                                                                                                                   | Offset advances by the raw item count; `items` JSONPath for the short-page rule                                                                                                                                              |
| 12  | system-design-architect (persona)                                                                               | Alert flag only reaches `draftAccess`                                                                                                                                                                                                                 | §6.4: `fromAlert` passed to `fetchPages`; test on the draft path                                                                                                                                                             |
| 13  | system-design-architect (persona)                                                                               | No status/error-source table per stop reason                                                                                                                                                                                                          | §6.3 table (504 for `time`, 499 for cancel with meta, 502 for loop/refused)                                                                                                                                                  |
| 14  | system-design-architect (persona)                                                                               | Frame meta shape unspecified                                                                                                                                                                                                                          | §6.7: `custom.request/response` stay page 1; `custom.pagination` always; `custom.pages[]` only when inspected                                                                                                                |
| 15  | system-design-architect (persona)                                                                               | "Behaviour change" category doesn't exist in `ChangeSummary`                                                                                                                                                                                          | §6.1: listed in `Changes` with a fixed message; TS parity                                                                                                                                                                    |
| 16  | system-design-architect (persona)                                                                               | HA replicas multiply alert load; one revision per loop                                                                                                                                                                                                | T5 updated; §6.3 one revision per query                                                                                                                                                                                      |
| 17  | system-design-architect (persona)                                                                               | Metrics: drafts, labels, histogram name, reason list                                                                                                                                                                                                  | §9 updated (`entire_pagination_pages_per_query`, `rec.labels()`, drafts skipped, eight reasons)                                                                                                                              |
| 18  | system-design-architect (persona)                                                                               | No bundled dashboard exists                                                                                                                                                                                                                           | Claim dropped; README PromQL examples instead                                                                                                                                                                                |
| 19  | system-design-architect (persona)                                                                               | `"c-${__page.cursor}"` sends `c-` on page 1                                                                                                                                                                                                           | Cursor must be the whole query or JSON value (validation fixture)                                                                                                                                                            |
| 20  | system-design-architect (persona)                                                                               | Inferred fields come from the first merged row; `remaining == 0` check is dead                                                                                                                                                                        | §6.3 wording fixed                                                                                                                                                                                                           |
| 21  | system-design-architect (persona)                                                                               | Wrong cross-references (§8, §10, §5.4)                                                                                                                                                                                                                | Fixed                                                                                                                                                                                                                        |
| 22  | system-design-architect (persona, testing and UX lenses)                                                        | Missing tests and UX details                                                                                                                                                                                                                          | §10 tests added (race, metrics, status table, inspect, old-build fixture, compare parity); §8 `renderExpandedRow`, labels, alert severities                                                                                  |
| 23  | rfc-consistency-reviewer (persona)                                                                              | Ten inconsistencies: section refs, T3 step, metric name, `items` missing from the struct, whole-value rule scope, phase of HTTP-PAG-13 Go part, nonexistent benchmark, metrics line range, truncation advice with the connection ceiling, table order | All fixed in revision 3; requirement rows 12 and 14 aligned                                                                                                                                                                  |
| 24  | Codex (P1, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997742597))          | Redirects of a paginated query could change the base query (`?tenant=a` → `?tenant=b`) and keep credentials                                                                                                                                           | §6.5 Redirects: every hop must keep the base query's exact ordered values (check 5) or is refused; T13 and HTTP-PAG-06 updated; trap test for a changed and a removed `tenant`                                               |
| 25  | Copilot (HIGH 1)                                                                                                | Redirect bypasses base-query isolation; are credential-free redirects allowed?                                                                                                                                                                        | Fixed in revision 4 (row 24); revision 5: every hop of a paginated query stays in the API base with or without credentials; duplicate values refused                                                                         |
| 26  | Copilot (HIGH 2)                                                                                                | `containsAny` misses other percent spellings (`%73…`)                                                                                                                                                                                                 | §6.5 step 6: components percent-decoded and compared; double encoding refused; redaction covers every spelling                                                                                                               |
| 27  | Copilot (HIGH 3)                                                                                                | Byte budget doesn't bound frame memory                                                                                                                                                                                                                | §6.3 Frame size: 1 000 inferred fields, 5 000 000 cells, checked before allocation; deadline during mapping; T15, HTTP-PAG-17                                                                                                |
| 28  | Copilot (MEDIUM 4)                                                                                              | Continuation tokens leak into traces, summaries, inspected bodies                                                                                                                                                                                     | §6.5 Continuation tokens are masked (structural); T11; HTTP-PAG-18                                                                                                                                                           |
| 29  | Copilot (HIGH 5)                                                                                                | `frame.rows: $.items` counts 1 item                                                                                                                                                                                                                   | Raw item count = length of a single matched array (§6.3); tests                                                                                                                                                              |
| 30  | Copilot (MEDIUM 6)                                                                                              | Silent `per_page` caps make page 1 look short                                                                                                                                                                                                         | A short page no longer ends the loop; only an empty page or declared totals do (one extra request); T14                                                                                                                      |
| 31  | Copilot (MEDIUM 7)                                                                                              | Relative links resolved against the pre-redirect URL                                                                                                                                                                                                  | Resolved against the final response URL, whose hops passed the same checks (§6.5 step 1; supersedes row 6's choice)                                                                                                          |
| 32  | Copilot (MEDIUM 8)                                                                                              | Whole-value placement not enforced at runtime                                                                                                                                                                                                         | §6.2: page variables resolve only as a whole template; embedded references fail the query; test past the validator                                                                                                           |
| 33  | Codex (P1, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997775722))          | Offset advancing by `size` skips records when the API silently caps the page size                                                                                                                                                                     | Offset advances by the page's raw item count (`items`, unflattened), so a capped page continues at the right offset; the empty page ends the loop; test with `size: 200` capped at 100 (supersedes row 11's choice)          |
| 34  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997775732))          | Cursor in a JSON request body not masked in summaries                                                                                                                                                                                                 | Body values rendered from `${__page.cursor}` are masked as `<cursor>`, the preview built from a masked render before truncation; body-cursor summary test                                                                    |
| 35  | Codex (P1, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997789886))          | Phase 1 strategies can be redirected but the stricter redirect policy was deferred to phase 2                                                                                                                                                         | `pagedRedirectPolicy` and its trap tests move to phase 1; only next-link following waits for phase 2 (§13, §14)                                                                                                              |
| 36  | Codex (P1, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997789876))          | `/v1/..%3B/admin` passes the deny-list                                                                                                                                                                                                                | Step 4 is now an allow-list: only unreserved and safe sub-delims, percent escapes only for non-ASCII bytes and `%20`; `%3B` in any case refused; trap tests and fuzz seeds                                                   |
| 37  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997803829))          | Continuation tokens in a next link's path are not masked                                                                                                                                                                                              | The path suffix after the API base path of a next-link page is shown as `/<continuation>` in summaries, traces and logs; path-token test (HTTP-PAG-18)                                                                       |
| 38  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997803822))          | The default `items` counts nested rows (`$.orders[*].lines[*]` counts lines, not orders)                                                                                                                                                              | `offset`/`page` require an explicit `items` when `frame.rows` is nested; the default applies only to single-collection paths; validation fixtures and runtime tests without a total                                          |
| 39  | Codex security (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997885462)) | A next link can move the request to another tenant rendered in `request.path` or `request.query`                                                                                                                                                      | Check 5a: the link must keep page 1's rendered path (or the declared `scope` prefix) and every declared query value; D5 reworded; tests for a path tenant and a query tenant swap                                            |
| 40  | Codex security (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997885473)) | Per-query limits don't bound many refs or concurrent requests                                                                                                                                                                                         | §6.3 Call budgets: per-request page budget, per-connection concurrency and pages-per-minute token bucket in phase 1, stop reason `budget` (429); T5; HTTP-PAG-19                                                             |
| 41  | Copilot r1 (4997900346)                                                                                         | Pagination changes on a flow source bypass RFC 0001 reconfirmation                                                                                                                                                                                    | `pagination` is part of RFC 0001's flow-source digest (§6.6)                                                                                                                                                                 |
| 42  | Copilot r1 (4997900377)                                                                                         | Schema source of truth is `src/schemas`, not the Go copy                                                                                                                                                                                              | §3, §6.1, §6.7 corrected                                                                                                                                                                                                     |
| 43  | Copilot r1 (4997900416)                                                                                         | Numeric cursors lose precision above 2^53                                                                                                                                                                                                             | Cursor extracted as `json.Number` (§6.2); test                                                                                                                                                                               |
| 44  | Copilot r1 (4997900464)                                                                                         | No explicit runtime position validator; `lookup` returns empty                                                                                                                                                                                        | `checkPagePositions`, separate `pageVars`, `lookup` errors (§6.2); tests for fields, partial values, JSON keys                                                                                                               |
| 45  | Copilot r1 (4997900484)                                                                                         | Refusing all `__` params breaks legacy manifests                                                                                                                                                                                                      | Only `__page.` reserved, only on paginated queries; declared keys and defaults validated (§6.2, HTTP-PAG-03)                                                                                                                 |
| 46  | Copilot r1 (4997900565)                                                                                         | Totals compared without the start position                                                                                                                                                                                                            | Expected counts relative to `start` (§6.3); non-default-start fixtures                                                                                                                                                       |
| 47  | Copilot r1 (4997900712)                                                                                         | Redirect hops and retries not charged to call budgets                                                                                                                                                                                                 | Every outbound attempt reserved against the bucket and RFC 0001 budgets (§6.6)                                                                                                                                               |
| 48  | Copilot r1 (4997900734)                                                                                         | Inspected headers unbounded across pages                                                                                                                                                                                                              | Headers only for page 1 and last, 16 KiB/page, 64 KiB/query (§6.5)                                                                                                                                                           |
| 49  | Copilot r1 (4997900766)                                                                                         | No UX for the switch, the connection ceiling, whole-query help                                                                                                                                                                                        | §8 Settings bullet; RTL tests                                                                                                                                                                                                |
| 50  | Copilot r1 (4997900812)                                                                                         | Trace URLs and exception messages of redirect hops not sanitised                                                                                                                                                                                      | Pagination-aware sanitiser on every hop's span attribute and span exceptions (§6.5)                                                                                                                                          |
| 51  | Copilot r1 (4997900847)                                                                                         | One switch lets `link` be published before its runtime exists                                                                                                                                                                                         | Phase-1 validators reject `link`; second switch in phase 2 (§13)                                                                                                                                                             |
| 52  | Copilot r1 (4997900915)                                                                                         | Alerting behaviour assumed, not verified                                                                                                                                                                                                              | Phase 0 gate with evidence on minimum and latest Grafana (§13)                                                                                                                                                               |
| 53  | Copilot r1 (4997900502, 534, 599, 622, 648, 697, 867)                                                           | Array count, capped pages, relative-link base, `%3b`, encoded secrets, redirect base query, phase-1 redirect policy                                                                                                                                   | Already fixed in revisions 4-7 (rows 24, 28-33, 35-36); review was of 528053f                                                                                                                                                |
| 54  | Copilot r1 (4997900674)                                                                                         | A secret query value has no working continuation with `link`                                                                                                                                                                                          | Validators reject `link` with a secret connection field in `request.query`; credentials only via `setAuth`/API-key setter (§6.1); fixture                                                                                    |
| 55  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997901213))          | A non-2xx continuation page can echo its token in the error snippet                                                                                                                                                                                   | Continuation-aware redaction before truncation for pages after the first (§6.5 Error bodies); test with page 2 returning 400 that echoes its token (HTTP-PAG-18)                                                             |
| 56  | Copilot r2 (comment 7904331958 #1)                                                                              | Redirect hops not bound to the continuation scope (check 5a)                                                                                                                                                                                          | Redirect rule and `pagedRedirectPolicy` now enforce check 5a on every hop, credential-independent; T13, HTTP-PAG-06/20                                                                                                       |
| 57  | Copilot r2 (#2)                                                                                                 | Budgets count pages, not outbound attempts                                                                                                                                                                                                            | Already reserved per attempt since revision 11 (row 47); now stated for the per-request budget too, with a test exhausting budgets through redirects                                                                         |
| 58  | Copilot r2 (#3)                                                                                                 | Totals with a nonzero start                                                                                                                                                                                                                           | Already relative to `start` since revision 11 (row 46), including `start >= total` (expected 0)                                                                                                                              |
| 59  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997930439))          | `totalPages` arithmetic wrong for zero-based page numbers                                                                                                                                                                                             | New `firstPage` (0 or 1) separate from `start`; expected pages = `max(0, totalPages - (start - firstPage))`; zero-based fixture (`firstPage: 0`, `totalPages: 3`, `maxPages: 3` completes untruncated)                       |
| 60  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4997943207))          | Decoding-error snippets of a 200 non-JSON page can echo the token                                                                                                                                                                                     | Continuation-aware redaction covers every `errorSnippet` path, including `decodeJSON`; 200 HTML fixture (HTTP-PAG-18)                                                                                                        |
| 61  | Copilot r3 (4998046330)                                                                                         | Array-valued items counted as their elements                                                                                                                                                                                                          | Enumerating vs collection selectors defined syntactically (§6.3); array-valued-item fixture (HTTP-PAG-11)                                                                                                                    |
| 62  | Copilot r3 (4998046368)                                                                                         | Cell caps don't bound materialized bytes                                                                                                                                                                                                              | Materialized-value byte budget counted before each copy (§6.3); repeated object-valued mapping test (HTTP-PAG-17)                                                                                                            |
| 63  | Copilot r3 (4998046423)                                                                                         | Error bodies echo continuation tokens                                                                                                                                                                                                                 | Already fixed in revisions 13 and 16 (rows 55, 60)                                                                                                                                                                           |
| 64  | Copilot r3 (4998046456)                                                                                         | Non-ASCII escape rule admits control bytes and overlong UTF-8                                                                                                                                                                                         | Only `%20` and valid shortest-form non-ASCII UTF-8 (§6.5 step 4); trap and fuzz seeds                                                                                                                                        |
| 65  | Copilot r3 (4998046480)                                                                                         | Next links can add widening keys; bound keys block `page=2`                                                                                                                                                                                           | `pagination.continuationKeys`; other added keys refused (§6.5 check 5a, HTTP-PAG-20)                                                                                                                                         |
| 66  | Copilot r3 (4998046509)                                                                                         | Secrets across path segments                                                                                                                                                                                                                          | Fully decoded path and query string also checked (§6.5 step 6, HTTP-PAG-07)                                                                                                                                                  |
| 67  | Copilot r3 (4998046544)                                                                                         | Redirects omit check 5a                                                                                                                                                                                                                               | Already fixed in revision 14 (row 56)                                                                                                                                                                                        |
| 68  | Copilot r3 (4998046570)                                                                                         | Tokens in query key names                                                                                                                                                                                                                             | Keys and values beyond the bound keys masked (§6.5)                                                                                                                                                                          |
| 69  | Copilot r3 (4998046596)                                                                                         | Page-1 redirect URLs not masked                                                                                                                                                                                                                       | Every upstream-chosen URL, any page, masked (§6.5)                                                                                                                                                                           |
| 70  | Copilot r3 (4998046617)                                                                                         | Echoed earlier cursors in previews                                                                                                                                                                                                                    | All continuation values seen in the query masked before truncation; unsanitizable previews withheld                                                                                                                          |
| 71  | Copilot r3 (4998046640)                                                                                         | Continuation token returned as a frame column                                                                                                                                                                                                         | `next` node replaced before frame mapping; `frameRedactor` masks seen continuation values; test without inspection (HTTP-PAG-18)                                                                                             |
| 72  | Copilot r3 (4998046669)                                                                                         | Page numbering base ambiguous                                                                                                                                                                                                                         | Already fixed in revision 15 (`firstPage`, row 59)                                                                                                                                                                           |
| 73  | Copilot r3 (4998046697)                                                                                         | Truncation claims more data when completion is unconfirmed                                                                                                                                                                                            | Glossary and notice say "may have more"; alerts still fail closed; test with exactly `maxPages` data pages                                                                                                                   |
| 74  | Copilot r3 (4998046734)                                                                                         | Pseudocode passes rows, never fills `seen`                                                                                                                                                                                                            | Pseudocode fixed: `advance(res, items)`, `seen` seeded and updated                                                                                                                                                           |
| 75  | Copilot r3 (4998046780)                                                                                         | Frozen rendered segments with `%2F` fail the allow-list                                                                                                                                                                                               | Frozen segments exempt; the allow-list applies to the upstream-chosen suffix only (§6.5 step 4)                                                                                                                              |
| 76  | Copilot r3 (4998046804)                                                                                         | HTTP-PAG-06 wording contradicts §6.5                                                                                                                                                                                                                  | Requirement row aligned: final response URL, refusal with or without credentials, unauthenticated off-base hop and duplicated base-query value cases                                                                         |
| 77  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4998074170))          | Page-1 redirect to a continuation URL followed by an error echoing it                                                                                                                                                                                 | Continuation-aware error redaction also on any page reached through a continuation-bearing redirect; page-1 redirect/error fixtures                                                                                          |
| 78  | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4998074166))          | Check 5a on redirects rejects strategy-owned page keys                                                                                                                                                                                                | Strategy-owned keys pinned to the values sent (order free) on redirects; same-scope redirect test in phase 1                                                                                                                 |
| 79  | Copilot r4 (comment 7904791405)                                                                                 | Requirements lag §6.3/§6.5 (HTTP-PAG-06, 17, 18, 20); later-page errors can echo an earlier cursor                                                                                                                                                    | HTTP-PAG-06/20 were aligned in revision 17 (head text checked); HTTP-PAG-17 acceptance and HTTP-PAG-18 now list every control and case; error snippets redact every continuation value seen in the query (§6.5 Error bodies) |
| 80  | Copilot r5 (4998210798)                                                                                         | Wildcard spellings `.*`, `['*']` missed                                                                                                                                                                                                               | Nesting defined from parsed wildcard segments; fixtures for each spelling                                                                                                                                                    |
| 81  | Copilot r5 (4998210829)                                                                                         | Registry saves can restore a disabled switch                                                                                                                                                                                                          | Own `features` key, admin endpoint under the registry lock, fresh re-read on every write and publish; cross-replica race documented as fail-closed rollout aid; interleaving test                                            |
| 82  | Copilot r5 (4998210878)                                                                                         | Array-valued records counted as elements                                                                                                                                                                                                              | Already fixed in revision 17 (row 61)                                                                                                                                                                                        |
| 83  | Copilot r5 (4998210918)                                                                                         | Broad `scope` drops the tenant segment                                                                                                                                                                                                                | Scope must keep every templated segment of `request.path`; validation fixture, broad-scope trap test                                                                                                                         |
| 84  | Copilot r5 (4998210948)                                                                                         | Omitted declared keys can be introduced                                                                                                                                                                                                               | Presence and values bound; omitted keys stay absent                                                                                                                                                                          |
| 85  | Copilot r5 (4998210987)                                                                                         | Same-path redirect to another page                                                                                                                                                                                                                    | Already fixed in revision 18 (row 78, pinned strategy keys)                                                                                                                                                                  |
| 86  | Copilot r5 (4998211021)                                                                                         | Echoed tokens in other headers, properties, failed previews, redirect copies                                                                                                                                                                          | All exported metadata redacted for all seen continuation values, failed responses included                                                                                                                                   |
| 87  | Copilot r5 (4998211060)                                                                                         | Page-1 redirect-introduced token in errors                                                                                                                                                                                                            | Already fixed in revision 18 (row 77)                                                                                                                                                                                        |
| 88  | Copilot r5 (4998211086)                                                                                         | `nextLink` lacks the continuation scope                                                                                                                                                                                                               | Signature takes `continuationScope` and the final URL                                                                                                                                                                        |
| 89  | Copilot r5 (4998211126)                                                                                         | Redirect parts of HTTP-PAG-07/20 only in phase 2                                                                                                                                                                                                      | Split: redirect parts phase 1, next-link parts phase 2                                                                                                                                                                       |
| 90  | Copilot r5 (4998211162)                                                                                         | GET link queries may carry a body                                                                                                                                                                                                                     | `link` requires no `request.body`; fixture                                                                                                                                                                                   |
| 91  | Copilot r5 (4998211210)                                                                                         | `error` row says upstream status passes through                                                                                                                                                                                                       | Row states today's mapping (502, 504, 403)                                                                                                                                                                                   |
| 92  | Copilot r5 (4998211244)                                                                                         | Base query and `request.query` can conflict                                                                                                                                                                                                           | Conflicting override refused before page 1; collision test                                                                                                                                                                   |
| 93  | Copilot r5 (4998211270)                                                                                         | MAN-FR-13 doesn't point at the design                                                                                                                                                                                                                 | Pointer added in manifest.md                                                                                                                                                                                                 |
| 94  | Copilot r5 (4998211301)                                                                                         | T4 still refuses all `__` params                                                                                                                                                                                                                      | T4 aligned with §6.2                                                                                                                                                                                                         |
| 95  | Copilot r6 (comment 7905196726)                                                                                 | HTTP-PAG-11 still counts elements of a single matched array                                                                                                                                                                                           | Requirement aligned with §6.3 (enumerating vs collection selectors); tuple and empty array-valued record tests                                                                                                               |
| 96  | Copilot r7 (4998371292)                                                                                         | Bearer token returned as a cursor lands in a URL                                                                                                                                                                                                      | Every rebuilt page URL passes step 6; echoed-bearer trap test                                                                                                                                                                |
| 97  | Copilot r7 (4998371338)                                                                                         | Page variable can overwrite a base-query key                                                                                                                                                                                                          | Check 5 on every send; validation rejects page variables in base-set keys; trap test                                                                                                                                         |
| 98  | Copilot r7 (4998371376)                                                                                         | Wildcards classified by spelling                                                                                                                                                                                                                      | Last parsed segment classified from the parser in both validators and runtime                                                                                                                                                |
| 99  | Copilot r7 (4998371407)                                                                                         | Counts above the total pass                                                                                                                                                                                                                           | Counts above the start-adjusted total fail; zero-total case                                                                                                                                                                  |
| 100 | Copilot r7 (4998371438)                                                                                         | Independent scope can exempt `/v1/..;`                                                                                                                                                                                                                | Rendered scope must contain page 1's path; scope segments pass the allow-list; gateway trap test                                                                                                                             |
| 101 | Copilot r7 (4998371489)                                                                                         | Lenient query parsing hides `;all_tenants=true`                                                                                                                                                                                                       | Strict parsing, `;` and parse errors refused, only validated pairs re-encoded                                                                                                                                                |
| 102 | Copilot r7 (4998371519)                                                                                         | Shared client mutated per query                                                                                                                                                                                                                       | Context-carried `pageGuard`, no shared mutation; mixed `-race` test                                                                                                                                                          |
| 103 | Copilot r7 (4998371555)                                                                                         | POST redirects 301/302/303 drop the body                                                                                                                                                                                                              | Only 307/308 followed for paginated POST; tests per status                                                                                                                                                                   |
| 104 | Copilot r7 (4998371586)                                                                                         | Numeric cursor echoes in numeric columns                                                                                                                                                                                                              | Frame masking limited to opaque tokens (strings ≥ 8 chars, links); numeric cursors are counters, masked structurally elsewhere; **owner to confirm**                                                                         |
| 105 | Copilot r7 (4998371621)                                                                                         | Masking counters alters ordinary cells                                                                                                                                                                                                                | Same rule; short-token collision test                                                                                                                                                                                        |
| 106 | Copilot r7 (4998371658)                                                                                         | Redactor unbounded on large frames                                                                                                                                                                                                                    | Precomputed bounded matcher; context checks every 10 000 cells                                                                                                                                                               |
| 107 | Copilot r7 (4998371695)                                                                                         | Echoed API key fails check 5a before step 6                                                                                                                                                                                                           | API key normalized first and excluded from checks 5/5a                                                                                                                                                                       |
| 108 | Copilot r7 (4998371741)                                                                                         | Continuation keys present on page 1 stay bound                                                                                                                                                                                                        | `continuationKeys` excluded from binding; page-1 key case                                                                                                                                                                    |
| 109 | Copilot r7 (4998371787)                                                                                         | `continuationKeys` undefined in the format table                                                                                                                                                                                                      | Row added (type, strategy, default, bounds, reserved names); U4/U5 examples                                                                                                                                                  |
| 110 | Copilot r7 (4998371826)                                                                                         | Phase mapping for HTTP-PAG-07/20                                                                                                                                                                                                                      | Already split in revision 20 (row 89)                                                                                                                                                                                        |
| 111 | Copilot r8 (comment 7905620603)                                                                                 | A scope can drop a literal tenant segment                                                                                                                                                                                                             | Any widening scope needs the connection's approval of its rendered value (`jsonData.paginationScope`); literal-tenant trap test                                                                                              |
| 112 | Copilot r8 (comment 7905620603)                                                                                 | HTTP-PAG-20 contradicts `continuationKeys`                                                                                                                                                                                                            | Requirement aligned; page-1 `page=1` → `page=2` case                                                                                                                                                                         |
| 113 | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4998413677))          | Pre-mapping `next` replacement erases a record's numeric ID used as cursor                                                                                                                                                                            | Replacement only for opaque tokens outside the records `frame.rows` selects; record fields, numeric and short cursors stay intact; fixture with a numeric record ID as cursor                                                |
| 114 | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4998434335))          | Merged-frame redaction still masks long record-backed string cursors                                                                                                                                                                                  | Record-backed cursors are not registered as frame tokens; still masked in URLs, summaries, traces, logs; UUID record-ID fixture                                                                                              |
| 115 | Copilot r9 (4998584242)                                                                                         | Default item selector unsafe for indexes and non-terminal wildcards                                                                                                                                                                                   | Default only for property paths with at most one terminal wildcard; fixtures                                                                                                                                                 |
| 116 | Copilot r9 (4998584611)                                                                                         | `toRows` unwraps tuples; rows never accumulated                                                                                                                                                                                                       | Only collection selectors unwrap; rows accumulated before the completion check; one-tuple final page test                                                                                                                    |
| 117 | Copilot r9 (4998584776)                                                                                         | Missing collection treated as completion                                                                                                                                                                                                              | Missing is not empty: absent parent or wrong shape fails the query; test after a non-empty page                                                                                                                              |
| 118 | Copilot r9 (4998584816)                                                                                         | Page-number strategy with capped rows skips records                                                                                                                                                                                                   | `page` without `totalPages` fails closed on a non-empty short page; separate test                                                                                                                                            |
| 119 | Copilot r9 (4998584853)                                                                                         | Literal tenant segment                                                                                                                                                                                                                                | Already fixed in revision 23 (row 111, connection-approved scope)                                                                                                                                                            |
| 120 | Copilot r9 (4998584899)                                                                                         | POST redirects change method/body                                                                                                                                                                                                                     | Already fixed in revision 22 (row 103)                                                                                                                                                                                       |
| 121 | Copilot r9 (4998584944)                                                                                         | `continuationKeys` undefined                                                                                                                                                                                                                          | Already fixed in revision 22 (row 109)                                                                                                                                                                                       |
| 122 | Copilot r9 (4998584990)                                                                                         | Secrets in `request.path` or `scope` with `link`                                                                                                                                                                                                      | Validation rejects them; redirects keeping secret URL components refused for all strategies                                                                                                                                  |
| 123 | Copilot r9 (4998585036)                                                                                         | Cancellation only between rows                                                                                                                                                                                                                        | Checks inside traversal and serialization; large single-row test                                                                                                                                                             |
| 124 | Copilot r9 (4998585068)                                                                                         | Resolved URLs can grow unbounded; example lacks scope                                                                                                                                                                                                 | 8 KiB cap after resolution and for redirects; example declares an approved scope                                                                                                                                             |
| 125 | Copilot r9 (4998585107)                                                                                         | Scope compared without the base path                                                                                                                                                                                                                  | Rendered scope joined to the base path before comparison; non-root base fixture                                                                                                                                              |
| 126 | Copilot r9 (4998585140)                                                                                         | Initial `page=1` bound                                                                                                                                                                                                                                | Already fixed in revision 22 (row 108)                                                                                                                                                                                       |
| 127 | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4998604506))          | Empty discovery page with `totalPages: 0` treated as too many pages                                                                                                                                                                                   | Only non-empty pages count against totals; zero-result and start-past-end fixtures                                                                                                                                           |
| 128 | Copilot r10 (comment 7906166146 #1)                                                                             | `totalPages` can't prove capped pages complete                                                                                                                                                                                                        | `page`: a short non-last page always fails; a short last page needs a matching item `total`; fixture (400 records, `size=200`, capped at 100, `totalPages=2`)                                                                |
| 129 | Copilot r10 (#2)                                                                                                | HTTP-PAG-11 and HTTP-PAG-18 disagree with §6.3/§6.5                                                                                                                                                                                                   | Requirements aligned: offset vs page short-page rules; frame masking limited to opaque, non-record tokens                                                                                                                    |
| 130 | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4998629210))          | `page` can't declare the item `total` its short-last-page rule needs                                                                                                                                                                                  | `total` allowed for `page` with start-adjusted arithmetic `max(0, total - (start - firstPage) × size)`; fixture: 250 items in 100/100/50 with `totalPages: 3`, `total: 250` succeeds                                         |
| 131 | Copilot r11 (4998773049)                                                                                        | Default selector with index or non-terminal wildcard                                                                                                                                                                                                  | Already fixed in revision 26 (row 115)                                                                                                                                                                                       |
| 132 | Copilot r11 (4998773086)                                                                                        | Cross-replica switch restoration                                                                                                                                                                                                                      | Safety doesn't rely on the switch (older replicas fail closed); atomic sticky switch-off depends on RFC 0007; rollback runbook; two-replica interleaving test; **owner to confirm**                                          |
| 133 | Copilot r11 (4998773125)                                                                                        | Missing collection ends the loop                                                                                                                                                                                                                      | Already fixed in revision 26 (row 117)                                                                                                                                                                                       |
| 134 | Copilot r11 (4998773175)                                                                                        | `continuationKeys` can make a tenant key mutable without approval                                                                                                                                                                                     | Non-empty `continuationKeys` needs per-query connection approval; keys bound to literals or `${config.*}` can't be listed; sibling-tenant fixture                                                                            |
| 135 | Copilot r11 (4998773209)                                                                                        | Root-object envelope treated as a record                                                                                                                                                                                                              | Only array elements are records; root envelope `next` still masked                                                                                                                                                           |
| 136 | Copilot r11 (4998773251)                                                                                        | Enumerating escaped spellings grows exponentially                                                                                                                                                                                                     | Normalised decoded view with position mapping and one automaton; undecodable text withheld                                                                                                                                   |
| 137 | Copilot r11 (4998773295)                                                                                        | More than 100 continuation values                                                                                                                                                                                                                     | Bound of 1 000 per query, fail closed with `budget` before another request                                                                                                                                                   |
| 138 | Copilot r11 (4998773359)                                                                                        | Totals values undefined                                                                                                                                                                                                                               | Exactly one non-negative JSON integer (≤ 2^53) or the query fails; fixtures                                                                                                                                                  |
| 139 | Copilot r11 (4998773405)                                                                                        | API key query name overwrites a page variable                                                                                                                                                                                                         | Page variables refused in the API key parameter's key (validation and runtime)                                                                                                                                               |
| 140 | Copilot r11 (4998773452)                                                                                        | Scope changes needing re-approval aren't breaking                                                                                                                                                                                                     | Listed in `ChangeSummary.Breaking` in Go and TS; HTTP-PAG-14                                                                                                                                                                 |
| 141 | Copilot r11 (4998773488)                                                                                        | Secret fields in paginated URLs validate but fail at runtime                                                                                                                                                                                          | Validation rejects secret fields in `request.path`, `request.query` and `scope` for every strategy                                                                                                                           |
| 142 | Copilot r11 (4998773535)                                                                                        | Empty discovery page with `totalPages: 0`                                                                                                                                                                                                             | Already fixed in revision 27 (row 127)                                                                                                                                                                                       |
| 143 | Copilot r11 (4998773583)                                                                                        | Scope compared without the base path                                                                                                                                                                                                                  | Already fixed in revision 26 (row 125)                                                                                                                                                                                       |
| 144 | Copilot r11 (4998773621)                                                                                        | Encoded tenant in a templated scope fails the allow-list                                                                                                                                                                                              | Rendered template segments trusted; allow-list for literal scope segments only; encoded-tenant test                                                                                                                          |
| 145 | Copilot r11 (4998773671)                                                                                        | One connection-wide approval can't cover several queries or parameterized scopes                                                                                                                                                                      | Per-query approvals of the template; scope templates use `${config.*}` only; multi-query fixture                                                                                                                             |
| 146 | Copilot r11 (4998773723)                                                                                        | External cursor equal to a record ID masks the record                                                                                                                                                                                                 | A cursor whose value equals a row field on the same page isn't registered as a frame token; fixture                                                                                                                          |
| 147 | Copilot r11 (4998773772)                                                                                        | HTTP-PAG-16 lacks the second switch; link parts not split                                                                                                                                                                                             | Requirement covers both switches; rollout table splits link parts of HTTP-PAG-01/02/16 into phase 2                                                                                                                          |
| 148 | Copilot r12 (comment 7906697691)                                                                                | A literal `page: "1"` can't be a continuation key                                                                                                                                                                                                     | Literal values allowed as initial values of approved continuation keys; `${config.*}`-bound keys still excluded; `page=1` → `page=2` fixture validates                                                                       |
| 149 | Copilot r13 (4999005811)                                                                                        | Short last page with a non-default start                                                                                                                                                                                                              | Short pages accepted only for runs starting at `firstPage` with a matching item `total`; skipped-prefix case fails; HTTP-PAG-11                                                                                              |
| 150 | Copilot r13 (4999005877)                                                                                        | `{}` rows bypass the cell bound                                                                                                                                                                                                                       | 1 000 000 raw rows and 10 000 000 decoded nodes per query, counted during selection                                                                                                                                          |
| 151 | Copilot r13 (4999005936)                                                                                        | Derived credential forms and secrets across `?`                                                                                                                                                                                                       | Step 6 compares raw and sent credential forms against the complete decoded target and components                                                                                                                             |
| 152 | Copilot r13 (4999005977)                                                                                        | GET bodies dropped on 301/302/303                                                                                                                                                                                                                     | Body-preservation rule for every body-bearing request                                                                                                                                                                        |
| 153 | Copilot r13 (4999006039)                                                                                        | `link` redirects can move to another page                                                                                                                                                                                                             | Continuation keys pinned on redirects for `link` too                                                                                                                                                                         |
| 154 | Copilot r13 (4999006103)                                                                                        | Matcher bounds                                                                                                                                                                                                                                        | Already fixed in revision 30 (rows 136–137)                                                                                                                                                                                  |
| 155 | Copilot r13 (4999006152)                                                                                        | Cursor and URL histories share a namespace                                                                                                                                                                                                            | Separate histories; URL history seeded only for `link`                                                                                                                                                                       |
| 156 | Copilot r13 (4999006213)                                                                                        | Final response URLs not recorded                                                                                                                                                                                                                      | Final URLs recorded before accepting the next link; redirect-to-self-next test                                                                                                                                               |
| 157 | Copilot r13 (4999006265)                                                                                        | Item count required for cursor/link                                                                                                                                                                                                                   | Raw item count only for `offset`/`page`                                                                                                                                                                                      |
| 158 | Copilot r13 (4999006310)                                                                                        | Total-only page runs rejected                                                                                                                                                                                                                         | Short last page accepted with a matching `total`, `totalPages` optional; total-only fixture; error message says `total`                                                                                                      |
| 159 | Copilot r13 (4999006376)                                                                                        | Per-query approvals                                                                                                                                                                                                                                   | Already fixed in revision 30 (row 145)                                                                                                                                                                                       |
| 160 | Copilot r13 (4999006442)                                                                                        | Root-object envelope                                                                                                                                                                                                                                  | Already fixed in revision 30 (row 135)                                                                                                                                                                                       |
| 161 | Copilot r13 (4999006508)                                                                                        | No approval UX                                                                                                                                                                                                                                        | §8 Pagination approvals section; RTL tests                                                                                                                                                                                   |
| 162 | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4999031996))          | Cursor equal to the next page's first record ID still masked                                                                                                                                                                                          | Collision check runs across the merged result before frame redaction; fixture where a page's cursor is the next page's first record ID                                                                                       |
| 163 | Copilot r14 (comment 7907224511, #1)                                                                            | Approvals store key names, not initial values; checked only before page 2                                                                                                                                                                             | Approvals store each continuation key's initial value; scope, keys or values that differ refuse the query before page 1; value change is `Breaking`; `tenant=acme` → `tenant=victim` fixture                                 |
| 164 | Copilot r14 (comment 7907224511, #2)                                                                            | Pseudocode checks `next` before recording the final response URL                                                                                                                                                                                      | A redirected final URL is checked and recorded before the next link is looked at; `/a` → `/b`, `/b` links `/b` fixture                                                                                                       |
| 165 | Copilot r14 (comment 7907224511, #3)                                                                            | HTTP-PAG-02 limits the secret-field rule to `link` query params                                                                                                                                                                                       | HTTP-PAG-02 now rejects secret fields in `request.path`, `request.query` and `scope` for every strategy, as §6.1 says                                                                                                        |
| 166 | Copilot r14 (comment 7907224511, #4)                                                                            | `budget` stop reason missing from `pageStop` and the status table                                                                                                                                                                                     | Added to `pageStop`, the glossary and the status table (429, downstream)                                                                                                                                                     |
| 167 | Copilot r15 (4999192296)                                                                                        | HTTP-PAG-02 weaker than §6.1/§6.2                                                                                                                                                                                                                     | Secret-field rule for every strategy (row 165) plus template base URLs; page-variable/API-key collision, GET-with-body and `items` fixtures added to HTTP-PAG-02                                                             |
| 168 | Copilot r15 (4999192338)                                                                                        | HTTP-PAG-11 empty page stops every strategy                                                                                                                                                                                                           | Empty page ends only `offset`/`page`; `cursor`/`link` continue while a next cursor or link exists; empty-intermediate-page fixtures                                                                                          |
| 169 | Copilot r15 (4999192379)                                                                                        | HTTP-PAG-20 vs §6.5: approvals, bound keys, current-page pinning                                                                                                                                                                                      | HTTP-PAG-20 requires per-query approval, excludes `${config.*}`-bound keys, pins strategy-owned keys to the current page's sent value on redirects; page-2 `offset=100` redirect fixture                                     |
| 170 | Copilot r15 (4999192469)                                                                                        | `Compare` can't see approvals                                                                                                                                                                                                                         | Manifest-only rule: any change to `scope`, `continuationKeys` or a key's initial value is `Breaking`; HTTP-PAG-14 aligned                                                                                                    |
| 171 | Copilot r15 (4999192522)                                                                                        | Secret in a template base URL                                                                                                                                                                                                                         | Validation rejects secret references in `url.value` of any manifest with a paginated query; fixture                                                                                                                          |
| 172 | Copilot r15 (4999192433)                                                                                        | `size` undefined for cursor; stale offset-step wording                                                                                                                                                                                                | `size` required whenever `${__page.size}` is referenced; offset-step wording removed                                                                                                                                         |
| 173 | Copilot r15 (4999192846)                                                                                        | Headers and redirect hops escape the byte budget                                                                                                                                                                                                      | Header bytes and drained redirect bodies of every response charged to the budget; transport `MaxResponseHeaderBytes` 256 KiB; repeated-large-header test                                                                     |
| 174 | Copilot r15 (4999192906)                                                                                        | Approvals are writable `jsonData`, outside RFC 0009's binding                                                                                                                                                                                         | Approvals bound to retained credentials via RFC 0009's `templatesDigest` (proposed amendment); approvals ship only with or after RFC 0009; approval-only edit regression                                                     |
| 175 | Copilot r15 (4999192707)                                                                                        | Wildcard matches materialized before the cell check                                                                                                                                                                                                   | Budget-aware selection visitor stops at the remaining row, node and cell budget; seven-million-zeros test                                                                                                                    |
| 176 | Copilot r15 (4999192588)                                                                                        | Deadline starts after manifest resolution                                                                                                                                                                                                             | Deadline set in `Datasource.query` before resolution; covers semaphore wait and mapping                                                                                                                                      |
| 177 | Copilot r15 (4999192760)                                                                                        | `page` accepts pages larger than `size`                                                                                                                                                                                                               | A numbered page with more items than `size` fails; 200/200/200/100 fixture in HTTP-PAG-11                                                                                                                                    |
| 178 | Copilot r15 (4999192803)                                                                                        | Item `total` alone can't prove completion                                                                                                                                                                                                             | Already fixed in revision 32 (with or without `totalPages`)                                                                                                                                                                  |
| 179 | Copilot r15 (4999192974)                                                                                        | Approval binds the scope template, not its rendering                                                                                                                                                                                                  | Approval stores rendered scope and rendered initial values; changed default or connection value needs re-approval                                                                                                            |
| 180 | Copilot r15 (4999193022)                                                                                        | Record-backed cursor across pages                                                                                                                                                                                                                     | Already fixed in revision 33 (row 162)                                                                                                                                                                                       |
| 181 | Copilot r15 (4999192661)                                                                                        | Redirect destinations not in the visited set                                                                                                                                                                                                          | Already fixed in revision 34 (row 164)                                                                                                                                                                                       |
| 182 | Copilot r16 (comment 7907684565, #1)                                                                            | Row and node checks run after `json.Unmarshal` decoded the whole body                                                                                                                                                                                 | Paged path decodes with a streaming, budgeted decoder: 1 000 000 decoded values per query (unselected subtrees included), depth 64, stops before allocating; 3 000 000 `{}` test; HTTP-PAG-09                                |
| 183 | Copilot r16 (comment 7907684565, #2)                                                                            | U2 says offset stops on a short page                                                                                                                                                                                                                  | U2 now continues to an empty page or a validated `total`                                                                                                                                                                     |
| 184 | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4999244569))          | `json.Number` from the streaming decoder breaks frame mapping                                                                                                                                                                                         | `kindOf`, `toFloat` and `parseTime` accept `json.Number` in phase 1; paged vs single-page frame-equality fixtures for inferred numbers, explicit numeric fields and epoch times                                              |
| 185 | Copilot r17 (4999396334)                                                                                        | `Compare` can't see approvals                                                                                                                                                                                                                         | Already fixed in ce4ce40 (row 170): manifest-only rule                                                                                                                                                                       |
| 186 | Copilot r17 (4999396228)                                                                                        | HTTP-PAG-17 omits row and node bounds                                                                                                                                                                                                                 | HTTP-PAG-17 lists 1 000 000 raw rows and the decoding budget (1 000 000 values, depth 64) with the `{}` acceptance case                                                                                                      |
| 187 | Copilot r17 (4999396412)                                                                                        | Missing collection ends cursor/link loops as complete                                                                                                                                                                                                 | `frame.rows` shape check on every page of every strategy; rate-limited 200 fixture for cursor and link                                                                                                                       |
| 188 | Copilot r17 (4999396448)                                                                                        | `budget` preempts `max_pages`                                                                                                                                                                                                                         | `maxPages` checked first; a budget unit is reserved only when another request will be sent                                                                                                                                   |
| 189 | Copilot r17 (4999396686)                                                                                        | Path-borne link continuation can change on redirect                                                                                                                                                                                                   | Redirect hops of `link` pages after the first keep the escaped path byte for byte; token-A → token-B test                                                                                                                    |
| 190 | Copilot r17 (4999396285)                                                                                        | HTTP-PAG-20 lets redirects change continuation keys                                                                                                                                                                                                   | HTTP-PAG-20: only next links change them, redirect hops keep every strategy-owned key; page-1 cursor-introducing redirect fixture now expects refusal                                                                        |
| 191 | Copilot r17 (4999396375)                                                                                        | Secret in base URL host reaches DNS                                                                                                                                                                                                                   | Validation rejects it since ce4ce40 (row 171); step 6 now also checks host and user info before dialling; pre-DNS test                                                                                                       |
| 192 | Copilot r17 (4999396536)                                                                                        | Budget settings undefined                                                                                                                                                                                                                             | Call budgets are fixed constants (no settings); a later RFC 0001 may only lower them; HTTP-PAG-19                                                                                                                            |
| 193 | Copilot r17 (4999396727)                                                                                        | Span `http.url` recorded before continuation values are known                                                                                                                                                                                         | Paginated spans record query keys only, every value `<redacted>`; bound-value-later-returned test                                                                                                                            |
| 194 | Copilot r17 (4999396498)                                                                                        | Short-page paragraph contradicts the `page` rule                                                                                                                                                                                                      | Paragraph scoped to `offset` and `total`                                                                                                                                                                                     |
| 195 | Copilot r17 (4999396604)                                                                                        | POST without body follows 301/302/303                                                                                                                                                                                                                 | Every non-GET paginated request follows only 307/308                                                                                                                                                                         |
| 196 | Copilot r17 (4999396571)                                                                                        | Decoding before bounds                                                                                                                                                                                                                                | Already fixed in 7a5b382 (row 182): one streaming budgeted decoder, cursor lookup included; `{}` regression                                                                                                                  |
| 197 | Copilot r18 (comment 7908184412, #1)                                                                            | Span path can carry a token                                                                                                                                                                                                                           | Spans record the unrendered `request.path` template and query keys only; page-1 path value and token-bearing link path tests                                                                                                 |
| 198 | Copilot r18 (comment 7908184412, #2)                                                                            | Short, numeric and row-equal cursors exempt from frame masking                                                                                                                                                                                        | D9: every upstream-chosen cursor masked in frames (short and numeric as whole cells); only exception is explicit `recordCursor: true`; echo and short-token fixtures; HTTP-PAG-18                                            |
| 199 | Copilot r18 (comment 7908184412, #3)                                                                            | Array-only shape check breaks object `frame.rows`                                                                                                                                                                                                     | Item counting stays array-only for offset/page; `frame.rows` gets a presence check for every strategy; paginated root-object fixture                                                                                         |
| 200 | Codex (P2, [thread](https://github.com/yesoreyeram/grafana-entire-app/pull/79#discussion_r4999428282))          | Shape check rejects `frame.rows: "$"` envelopes                                                                                                                                                                                                       | Same as row 199: fixed in revision 39 (presence check for `frame.rows`, array-only counting for offset/page, root-envelope fixture)                                                                                          |
