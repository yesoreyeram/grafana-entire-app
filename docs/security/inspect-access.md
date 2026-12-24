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

## What still reaches viewers

- **Error messages** of a failed query or Save & test quote the first 200 characters of the upstream's
  answer, with the connection's own secrets redacted. SEC-INSP-06 and SEC-INSP-10 remove this.
- **Unmapped queries:** without `frame.fields`, every key of the first row becomes a column. List the
  fields explicitly for any API that returns credentials or personal data.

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

`refused` or `withheld` from a client other than the Test tab usually means a saved query still
carries the flag, or that someone is trying to read raw answers.
