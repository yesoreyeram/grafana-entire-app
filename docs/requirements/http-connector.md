# HTTP connector runtime

The Go backend that turns a manifest query into an HTTP request and the JSON response into a
data frame.

## Functional requirements

| ID         | Requirement                                                                                                                                                                        | Priority | Status     |
| ---------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ---------- |
| HTTP-FR-01 | Resolve the base URL from the URL mode; join paths safely (no double slashes, no escaping the base path).                                                                          | P0       | Done       |
| HTTP-FR-02 | Render path, query, headers and body templates; URL-encode path segments and query values.                                                                                         | P0       | Done       |
| HTTP-FR-03 | Methods `GET`, `POST`; `PUT`/`PATCH`/`DELETE` are rejected for queries.                                                                                                            | P0       | Done       |
| HTTP-FR-04 | Responses are parsed as JSON; non-JSON responses return a clear error with status and content type.                                                                                | P0       | Done       |
| HTTP-FR-05 | Non-2xx responses become downstream errors that include status and a truncated, secret-free body.                                                                                  | P0       | Done       |
| HTTP-FR-06 | Frames carry `executedQueryString` (redacted) and `custom.manifest`.                                                                                                               | P0       | Done       |
| HTTP-FR-07 | Support multiple queries per request concurrently, bounded per request.                                                                                                            | P1       | Todo       |
| HTTP-FR-08 | Pagination per MAN-FR-13.                                                                                                                                                          | P1       | Todo       |
| HTTP-FR-09 | Time fields accept RFC 3339, epoch seconds and epoch milliseconds.                                                                                                                 | P0       | Done       |
| HTTP-FR-10 | Alerting and recorded queries work (backend-only execution, no browser dependency).                                                                                                | P0       | Done       |
| HTTP-FR-11 | Time fields can declare an explicit epoch unit (`s`, `ms`, `us`, `ns`) that overrides detection.                                                                                   | P1       | Done (#90) |
| HTTP-FR-12 | A query can declare `format: time_series` so a long JSON result (time, label and value columns) becomes wide series, as sql queries do (SQL-FR-06).                                | P1       | Todo       |
| HTTP-FR-13 | Integers in JSON responses keep full precision: decoded as `json.Number`, never rounded through float64 above 2^53.                                                                | P1       | Done (#68) |
| HTTP-FR-14 | Time fields can declare a text layout that overrides detection (e.g. `DD/MM/YYYY HH:mm`), checked by both validators when the manifest is validated; split from HTTP-FR-11 in #90. | P1       | Todo       |

## Non-functional requirements

| ID          | Requirement                                                                                                                                                                                     | Priority | Status                                       |
| ----------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | -------------------------------------------- |
| HTTP-NFR-01 | Request timeout default 30 s, configurable per connection up to 120 s.                                                                                                                          | P0       | Done                                         |
| HTTP-NFR-02 | Response size limit 20 MiB (configurable lower); exceeding it fails the query cleanly.                                                                                                          | P0       | Done                                         |
| HTTP-NFR-03 | Use the SDK `httpclient` with Grafana's proxy, TLS and middleware settings; one client per connection, reused.                                                                                  | P0       | Done                                         |
| HTTP-NFR-04 | Retries only for idempotent requests on 429/502/503/504, with backoff and `Retry-After`, max 2.                                                                                                 | P1       | Todo                                         |
| HTTP-NFR-05 | p95 runtime overhead (excluding upstream time) under 10 ms for a 1 MiB response.                                                                                                                | P1       | Todo (benchmark)                             |
| HTTP-NFR-06 | Grafana's generic basic auth, custom headers and header forwarding are not applied; credentials come only from the manifest's auth.                                                             | P0       | Done                                         |
| HTTP-NFR-07 | The cells of an http frame are bounded before its columns are allocated: a small sparse response (many keys in the first row, many empty rows) can't exhaust the plugin's memory; found in #96. | P0       | Done (#101: 10 000 columns, 5 000 000 cells) |

## Acceptance

- Table-driven tests cover every template form, URL mode, auth type and error path.
- Benchmarks for request rendering and frame building are in CI.
