# Authentication and secrets

## Functional requirements

| ID         | Requirement                                                                                            | Priority | Status                                                                          |
| ---------- | ------------------------------------------------------------------------------------------------------ | -------- | ------------------------------------------------------------------------------- |
| AUTH-FR-01 | Auth types: none, basic, bearer, API key in header or query.                                           | P0       | Done                                                                            |
| AUTH-FR-02 | A connection can only choose auth types its manifest allows.                                           | P0       | Done                                                                            |
| AUTH-FR-03 | Secrets (`password`, `token`, `apiKey`, secret connection fields) are stored only in `secureJsonData`. | P0       | Done                                                                            |
| AUTH-FR-04 | Secrets are never returned to the browser; the UI shows "configured" with Reset.                       | P0       | Done                                                                            |
| AUTH-FR-05 | Custom headers with secret values (`secureJsonData`).                                                  | P1       | Todo                                                                            |
| AUTH-FR-06 | OAuth2 client credentials with token caching and refresh.                                              | P1       | Todo                                                                            |
| AUTH-FR-07 | Forward the signed-in user's OAuth token (`oauthPassThru`) where the manifest allows it.               | P2       | Todo                                                                            |
| AUTH-FR-08 | TLS: custom CA, client certificate and key, skip-verify (off by default, with warning).                | P1       | Partial (backend applies Grafana TLS settings via the SDK client; no editor UI) |
| AUTH-FR-09 | SQL auth: username/password, TLS modes; cloud IAM auth later.                                          | P1       | Todo                                                                            |

## Non-functional requirements

| ID          | Requirement                                                                                                      | Priority | Status                                                               |
| ----------- | ---------------------------------------------------------------------------------------------------------------- | -------- | -------------------------------------------------------------------- |
| AUTH-NFR-01 | Every secret value is redacted (`***`) in errors, logs, traces and `executedQueryString`.                        | P0       | Partial (query string and query/health errors; logs and traces todo) |
| AUTH-NFR-02 | Secrets are only sent to the connection's own resolved host; redirects to another host drop auth headers.        | P0       | Done                                                                 |
| AUTH-NFR-03 | Templates can't place a secret into the URL path or a non-auth header unless the field is declared for that use. | P1       | Todo                                                                 |
| AUTH-NFR-04 | Sample credentials in the repo are clearly test values and never real.                                           | P0       | Done                                                                 |
