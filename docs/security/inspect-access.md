# Inspect access (RFC 0014)

_Inspect details_ are what an upstream returned before the manifest's frame mapping: its response
headers and the start of its body. They can hold fields the manifest deliberately leaves out, so they
are an editor's view, not part of a query's result.

## Who sees what

| Part of a run                                             | Everyone who can query the connection | Users who can edit manifests (org admins) |
| --------------------------------------------------------- | ------------------------------------- | ----------------------------------------- |
| The table: the fields the manifest maps                   | Yes                                   | Yes                                       |
| The request: method, URL, headers, body, secrets as `***` | Yes                                   | Yes                                       |
| Upstream status, time and size                            | Yes                                   | Yes                                       |
| Upstream response headers and body                        | No                                    | Test tab only, once gate C1 is open       |

**Gate C1 is closed, so today nobody sees response headers or bodies.** Grafana Enterprise can cache
answers. The route below stays off until tests on the oldest and newest supported Grafana, with query
and resource caching on, show that its answers are never cached (SEC-INSP-11). The evidence goes into
[RFC 0014](../rfcs/0014-inspect-access.md) §13; then `resourceCacheVerified` in `pkg/plugin/inspect.go`
is set to `true`.

## How it is enforced

- **Queries never carry the details** (`/api/ds/query`: panels, Explore, alerts), whoever sends them.
  A query that sets `inspect: true` runs normally and gets `meta.custom.inspect = "withheld"` and an
  info notice. Alert rules and SQL queries ignore the flag.
- **One route returns them:** `POST /api/datasources/uid/<uid>/resources/inspect`. It checks the caller
  first, before it reads the body or calls the upstream. Its answers carry
  `Cache-Control: no-store, private`.

  | Answer                    | When                                                                                          |
  | ------------------------- | --------------------------------------------------------------------------------------------- |
  | `403 inspect_refused`     | The caller can't edit manifests, there is no user, or an alert or recording rule sent it      |
  | `503 inspect_unavailable` | Gate C1 is closed, or access couldn't be checked                                              |
  | `200`                     | The query ran; a failed query is also a `200`, with `error`, `status` and `errorSource` in it |

- **The Test tab falls back.** On `403` or `503` it runs the query without the details and says they are
  hidden.

## What editors see

Redaction by value only knows the secrets Entire sent. A credential the upstream issued is recognised
by where it sits, so the response details show less than the upstream sent (SEC-INSP-04, SEC-INSP-05).

**Headers.** Every name and value shown comes from a fixed list in `pkg/plugin/responseheaders.go`:

| Header                                                                               | Shown                                             |
| ------------------------------------------------------------------------------------ | ------------------------------------------------- |
| `Content-Type`, `Content-Encoding`, `Accept-Ranges`                                  | Known values only                                 |
| `Cache-Control`                                                                      | Directive names, without their arguments          |
| `Content-Length`, `Date`, `Retry-After`, `Vary`, the `RateLimit` headers and similar | The name; the value reads `***` (`not_allowed`)   |
| `Set-Cookie`, `WWW-Authenticate`, the connection's own credential headers            | The name; the value reads `***` (`credential`)    |
| Any other, such as `X-Request-Id`, `Location` or `X-Subject-Token`                   | Only counted: an issued token can sit in the name |

**Body.** The first 2,048 characters, after these rules (`pkg/plugin/bodymask.go`):

- Text and numbers under a credential-like name read `***`, for example `access_token`, `X-Api-Key`,
  `sessionId` or `otp`. An object or list there is replaced whole.
- The name itself is shown only when it is a well-known one; `access_token_<token>` reads `***`.
- Counters stay readable: `max_tokens: 4096`.
- `{"name":"Authorization","value":"…"}` hides the value, and `code` is hidden next to `state` or
  `redirect_uri`.
- The same rules apply inside JSON strings, URLs (user info, query, fragment) and form bodies. Text
  that looks like one of them but can't be read completely is replaced whole, so some harmless text
  with a `%`, `?` or `=` in it also reads `***`.
- A body that stops being valid JSON, or is over 1 MiB or 64 levels deep, is shown up to that point.

A credential under a neutral name, such as `data`, is **not** recognised, and HTML, XML and plain text are only
redacted by value. That is why only users who can edit manifests get these previews.

## What still reaches viewers

- **Unmapped queries:** without `frame.fields`, every key of the first row becomes a column. List the
  fields explicitly for any API that returns credentials or personal data.

## Error messages

The error of a failed query or **Save & test** quotes no upstream text, for any user (SEC-INSP-10).
Redaction only knows the secrets Entire sent; a token the upstream issued would pass it.

| What happened                | Message                                                                                               |
| ---------------------------- | ----------------------------------------------------------------------------------------------------- |
| An answer outside 2xx        | `upstream returned HTTP 400 (application/json, 812 bytes) invalid_grant, status 400 (message hidden)` |
| The same, nothing recognised | `upstream returned HTTP 502 (text/html, 1520 bytes, details hidden)`                                  |
| A 2xx answer that isn't JSON | `upstream returned HTTP 200 with text/html that isn't valid JSON (details hidden)`                    |
| No answer                    | `upstream request failed: <class>`                                                                    |

- Content types, charsets and error codes come from fixed lists in `pkg/plugin/upstreamerror.go`; any
  other value is left out or shown as `other`. A numeric `status` field is shown from 100 to 599.
- `(message hidden)` means the body has a `message`, `detail`, `title` or `error_description`.
- The class is `timeout`, `connection refused`, `dns`, `tls`, `redirect refused`, `too many redirects`,
  `host policy`, `response too large` or `transport error`. For `host policy`, a fixed hint
  names the default rules, and the plugin's log names the host and the rule ([host policy](host-policy.md#monitoring-refusals-sec-fr-08)).
- The inspect route's own errors quote the body, masked like the preview above, and the URL of a failed
  request without its credentials. The route is off until gate C1 opens. Until then, call the API directly to read its error text.

## Monitoring

`entire_inspect_total{outcome}` counts HTTP queries that asked for the details, and the query log line
has the same value in `inspect`. Neither names the user.

| Outcome       | Meaning                                            |
| ------------- | -------------------------------------------------- |
| `shown`       | The route ran the query for a user who may inspect |
| `refused`     | The route refused the caller                       |
| `unavailable` | Gate C1 is closed, or access couldn't be checked   |
| `withheld`    | A query set `inspect`; it ran without the details  |
| `alert`       | An alert or recording rule's query set `inspect`   |

`entire_preview_masked_total{site,kind}` counts the body previews that hide something. `site` is
`inspect` (the response details) or `error` (the route's error); `kind` is `key` (a credential-like
name or value), or `invalid_json` or `limit` when the preview stops early.

`refused` or `withheld` from a client other than the Test tab usually means a saved query still
carries the flag, or that someone is trying to read raw answers.
