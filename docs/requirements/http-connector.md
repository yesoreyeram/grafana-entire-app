# HTTP connector runtime

The Go backend that turns a manifest query into an HTTP request and the JSON response into a
data frame.

## Functional requirements

| ID         | Requirement                                                                                                                                         | Priority | Status     |
| ---------- | --------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ---------- |
| HTTP-FR-01 | Resolve the base URL from the URL mode; join paths safely (no double slashes, no escaping the base path).                                           | P0       | Done       |
| HTTP-FR-02 | Render path, query, headers and body templates; URL-encode path segments and query values.                                                          | P0       | Done       |
| HTTP-FR-03 | Methods `GET`, `POST`; `PUT`/`PATCH`/`DELETE` are rejected for queries.                                                                             | P0       | Done       |
| HTTP-FR-04 | Responses are parsed as JSON; non-JSON responses return a clear error with status and content type.                                                 | P0       | Done       |
| HTTP-FR-05 | Non-2xx responses become downstream errors that include status and a truncated, secret-free body.                                                   | P0       | Done       |
| HTTP-FR-06 | Frames carry `executedQueryString` (redacted) and `custom.manifest`.                                                                                | P0       | Done       |
| HTTP-FR-07 | Support multiple queries per request concurrently, bounded per request.                                                                             | P1       | Todo       |
| HTTP-FR-08 | Pagination per MAN-FR-13 (design: RFC 0010, HTTP-PAG-01…14).                                                                                        | P1       | Todo       |
| HTTP-FR-09 | Time fields accept RFC 3339, epoch seconds and epoch milliseconds.                                                                                  | P0       | Done       |
| HTTP-FR-10 | Alerting and recorded queries work (backend-only execution, no browser dependency).                                                                 | P0       | Done       |
| HTTP-FR-11 | Time fields can declare an explicit epoch unit (`s`, `ms`, `us`, `ns`) or layout that overrides detection.                                          | P1       | Todo       |
| HTTP-FR-12 | A query can declare `format: time_series` so a long JSON result (time, label and value columns) becomes wide series, as sql queries do (SQL-FR-06). | P1       | Todo       |
| HTTP-FR-13 | Integers in JSON responses keep full precision: decoded as `json.Number`, never rounded through float64 above 2^53.                                 | P1       | Todo (#68) |

## Non-functional requirements

| ID          | Requirement                                                                                                                         | Priority | Status           |
| ----------- | ----------------------------------------------------------------------------------------------------------------------------------- | -------- | ---------------- |
| HTTP-NFR-01 | Request timeout default 30 s, configurable per connection up to 120 s.                                                              | P0       | Done             |
| HTTP-NFR-02 | Response size limit 20 MiB (configurable lower); exceeding it fails the query cleanly.                                              | P0       | Done             |
| HTTP-NFR-03 | Use the SDK `httpclient` with Grafana's proxy, TLS and middleware settings; one client per connection, reused.                      | P0       | Done             |
| HTTP-NFR-04 | Retries only for idempotent requests on 429/502/503/504, with backoff and `Retry-After`, max 2.                                     | P1       | Todo             |
| HTTP-NFR-05 | p95 runtime overhead (excluding upstream time) under 10 ms for a 1 MiB response.                                                    | P1       | Todo (benchmark) |
| HTTP-NFR-06 | Grafana's generic basic auth, custom headers and header forwarding are not applied; credentials come only from the manifest's auth. | P0       | Done             |

## Pagination (RFC 0010)

Proposed by [RFC 0010](../rfcs/0010-http-pagination.md); refines MAN-FR-13 and HTTP-FR-08.

| ID          | Requirement                                                                                                                                                                                                                       | Acceptance                                                                                       | Priority | Status              |
| ----------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------ | -------- | ------------------- |
| HTTP-PAG-01 | A query may declare `pagination` with `type` `cursor`, `offset`, `page` or `link`; both validators accept the same manifests with the same messages, and builds without support reject it (schema `additionalProperties: false`). | Fixtures per strategy pass in Go and TS; an unknown key fails validation.                        | P1       | Proposed (RFC 0010) |
| HTTP-PAG-02 | `link` pagination is only allowed with `GET`; `pagination` is refused on `health` and on sql queries.                                                                                                                             | Validation fixtures for `link`+`POST`, `health`, `kind: sql`.                                    | P1       | Proposed (RFC 0010) |
| HTTP-PAG-03 | `${__page.*}` variables are valid only in `request.query` values and `request.body` of a query with `pagination`, and only the declared strategy's variables.                                                                     | Fixtures: variable in path, header, base URL, health, wrong strategy all fail.                   | P1       | Proposed (RFC 0010) |
| HTTP-PAG-04 | A cursor longer than 4 KiB or containing control characters stops the query (`refused`) before the next request.                                                                                                                  | Trap-server test: no request after an oversized or CR/LF cursor.                                 | P1       | Proposed (RFC 0010) |
| HTTP-PAG-05 | Truncation at `maxPages` adds a warning notice (`warn`) or fails (`error`); alert queries always fail on truncation.                                                                                                              | Tests for both settings and with the `FromAlert` header.                                         | P1       | Proposed (RFC 0010) |
| HTTP-PAG-06 | A next link is followed only if, resolved against the current request, it has the API base's scheme, host and port and a path under the base path; otherwise the query fails before any request.                                  | Trap-server tests: cross-origin, downgrade, `../`, `%2e%2e`, `/v1x`; fuzz target `FuzzNextLink`. | P1       | Proposed (RFC 0010) |
| HTTP-PAG-07 | A next link with user info or a connection secret is refused; a query-param API key is removed from the link and set again by the runtime.                                                                                        | Tests with an echoed bearer token and an altered `api_key`.                                      | P1       | Proposed (RFC 0010) |
| HTTP-PAG-08 | `maxPages` defaults to 10 with a hard cap of 100; pages are fetched sequentially.                                                                                                                                                 | Validation bounds fixtures; runtime test counts requests.                                        | P1       | Proposed (RFC 0010) |
| HTTP-PAG-09 | The connection's response limit (HTTP-NFR-02) bounds the total bytes of all pages; each page's read limit is the remaining budget.                                                                                                | Test: budget exceeded on page 3 fails with `bytes`.                                              | P1       | Proposed (RFC 0010) |
| HTTP-PAG-10 | The connection's timeout (HTTP-NFR-01) bounds the whole paginated query; cancellation stops the loop.                                                                                                                             | Fake-clock test: deadline on page 2 fails with `time`; cancel test sends no further page.        | P1       | Proposed (RFC 0010) |
| HTTP-PAG-11 | A repeated cursor or next URL fails the query (`loop`).                                                                                                                                                                           | Test with an upstream that repeats its cursor.                                                   | P1       | Proposed (RFC 0010) |
| HTTP-PAG-12 | Metrics `entire_pagination_pages` and `entire_pagination_stops_total{reason}` and log fields `pages`, `paginationStop`, `truncated` are emitted with bounded labels.                                                              | Metrics and log tests.                                                                           | P1       | Proposed (RFC 0010) |
| HTTP-PAG-13 | Each page's request summary is redacted like page 1's; the Test tab lists pages with status, rows, bytes, duration and the stop reason.                                                                                           | Go summary tests; RTL tests for the Pages section.                                               | P1       | Proposed (RFC 0010) |
| HTTP-PAG-14 | Adding, changing or removing `pagination` is shown as a behaviour change (not breaking) when publishing.                                                                                                                          | `compare.json` fixtures.                                                                         | P1       | Proposed (RFC 0010) |

## Acceptance

- Table-driven tests cover every template form, URL mode, auth type and error path.
- Benchmarks for request rendering and frame building are in CI.
