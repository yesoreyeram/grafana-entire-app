# Authentication and secrets

## Functional requirements

| ID         | Requirement                                                                                                                                                                                          | Priority | Status                                                                          |
| ---------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ------------------------------------------------------------------------------- |
| AUTH-FR-01 | Auth types: none, basic, bearer, API key in header or query.                                                                                                                                         | P0       | Done                                                                            |
| AUTH-FR-02 | A connection can only choose auth types its manifest allows.                                                                                                                                         | P0       | Done                                                                            |
| AUTH-FR-03 | Secrets (`password`, `token`, `apiKey`, secret connection fields) are stored only in `secureJsonData`; the runtime ignores a readable `jsonData.config` copy of a secret field.                      | P0       | Done (readable copies ignored, logged by key and flagged by Save & test, #77)   |
| AUTH-FR-04 | Secrets are never returned to the browser; the UI shows "configured" with Reset.                                                                                                                     | P0       | Done                                                                            |
| AUTH-FR-05 | Custom headers with secret values (`secureJsonData`).                                                                                                                                                | P1       | Todo                                                                            |
| AUTH-FR-06 | OAuth2 client credentials with token caching and refresh.                                                                                                                                            | P1       | Todo                                                                            |
| AUTH-FR-07 | Forward the signed-in user's OAuth token (`oauthPassThru`) where the manifest allows it; such connections are user-scoped and never use the query result cache (SCL-CACHE-04, proposed by RFC 0013). | P2       | Todo                                                                            |
| AUTH-FR-08 | TLS: custom CA, client certificate and key, skip-verify (off by default, with warning).                                                                                                              | P1       | Partial (backend applies Grafana TLS settings via the SDK client; no editor UI) |
| AUTH-FR-09 | SQL auth: username/password, TLS modes; cloud IAM auth later.                                                                                                                                        | P1       | Todo                                                                            |
| AUTH-FR-17 | The connection editor removes a readable `jsonData.config` value under a secret field's key when the connection is saved (left behind when a field became `secret`, or written through the API).     | P1       | Todo                                                                            |

## Non-functional requirements

| ID          | Requirement                                                                                                                                                                                                                                         | Priority | Status                                                                                                                                                                                                                                   |
| ----------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| AUTH-NFR-01 | Every secret value is redacted (`***`) in errors, logs, traces and `executedQueryString`.                                                                                                                                                           | P0       | Done (query string, query/health errors and outgoing-request spans, #30; no log line carries URLs or settings; upstream bodies are redacted before error messages and previews cut them, so no prefix of a secret survives the cut, #76) |
| AUTH-NFR-02 | Secrets are only sent to the connection's own resolved host; redirects to another host drop auth headers.                                                                                                                                           | P0       | Done                                                                                                                                                                                                                                     |
| AUTH-NFR-03 | Templates can't place a secret into the URL path or a non-auth header unless the field is declared for that use.                                                                                                                                    | P1       | Todo                                                                                                                                                                                                                                     |
| AUTH-NFR-04 | Sample credentials in the repo are clearly test values and never real.                                                                                                                                                                              | P0       | Done                                                                                                                                                                                                                                     |
| AUTH-NFR-05 | Connection-scoped backend log lines go through a logger that redacts the connection's secrets, so a new log call can't leak one by accident.                                                                                                        | P1       | Todo                                                                                                                                                                                                                                     |
| AUTH-NFR-06 | Short secrets (under 3 bytes) can't leak through error messages: messages that may echo upstream text are replaced with value-free ones. Redaction also covers the credential forms the plugin sends (Basic header value, `Bearer` token, API key). | P1       | Done (#63): text that may hold a short secret is withheld whole; Save & test and the configure log warn; the Basic credential is redacted too                                                                                            |
| AUTH-NFR-07 | Secrets echoed by an upstream are redacted from returned frames (http and sql), not only from errors and summaries.                                                                                                                                 | P1       | Done (#65): string and JSON values, field names and series labels; a value holding a secret under 3 bytes is withheld whole with a frame notice                                                                                          |
| AUTH-NFR-08 | A secret made only of digits that an upstream echoes as a number is hidden from number fields too (the value is nulled), not only from text.                                                                                                        | P2       | Todo                                                                                                                                                                                                                                     |

## Where secrets are redacted

Each connection knows its own secret values (API key, token, password and `secret` connection
fields) and replaces them, raw and URL-escaped, with `***` in:

- `executedQueryString` in the query inspector, and query and health-check error messages;
- returned frames (http and sql): every string and JSON value, field name and series label, so an
  upstream that echoes the request (httpbin's `/anything`, a `SELECT` of a secret field) can't hand
  a secret to panels, the query inspector or saved dashboard data. A value that holds a secret
  shorter than 3 bytes is replaced whole by `***` and the frame gets a warning notice; number, time
  and boolean values are not changed (AUTH-NFR-08);
- the "HTTP Outgoing Request" span of every upstream call: the SDK's tracing middleware is replaced
  by one that records the redacted URL without user info, and the redacted error message instead of
  the raw transport error (which repeats the URL). The other SDK middlewares are kept.

Backend log lines never include request URLs, settings or upstream bodies.

## Secret connection fields

A connection field the published manifest declares `secret` is read only from `secureJsonData`
(`config.<key>`), through the one accessor every substitution path uses (URL, headers, JSON body,
SQL binds and the required-field check). A value under the same key in `jsonData.config`, which
everyone who can read the datasource sees, is never sent and never falls back to: the connection
logs a warning once with the field's key (never its value), Save & test adds a warning naming the
field, and a required secret field fails with a message that says to enter it again (AUTH-FR-03).
