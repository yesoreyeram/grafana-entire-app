# Security

Manifests let users make the Grafana server call arbitrary hosts, so the runtime is a
server-side request surface. Security requirements here take priority over features.

## Threats

- SSRF: a manifest or connection points at internal services or cloud metadata endpoints.
- Credential leakage: secrets sent to the wrong host, or shown in errors, logs or the inspector.
- Privilege escalation: a viewer changes manifests that editors' connections use.
- Injection: template values change the request target, or SQL values change the statement.
- Resource exhaustion: huge responses, slow upstreams, unbounded fan-out.

## Functional requirements

| ID        | Requirement                                                                                                                                                                 | Priority | Status                                                                              |
| --------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ----------------------------------------------------------------------------------- |
| SEC-FR-01 | Admin-configured host allow-list and deny-list (default deny: link-local, metadata IPs, loopback) applied after DNS resolution and on every redirect.                       | P0       | Done ([host policy](../security/host-policy.md))                                    |
| SEC-FR-02 | Only `http`/`https` schemes; `https` required unless the admin allows `http`.                                                                                               | P0       | Done ([host policy](../security/host-policy.md#https-only-sec-fr-02))               |
| SEC-FR-03 | Template values can't change scheme, host or port (encoded as data only).                                                                                                   | P0       | Done                                                                                |
| SEC-FR-04 | Header deny-list (`Host`, `Cookie`, `X-Grafana-*`, hop-by-hop headers).                                                                                                     | P0       | Done                                                                                |
| SEC-FR-05 | Registry writes validated server-side and restricted by RBAC (REG-FR-08, REG-NFR-04).                                                                                       | P0       | Done (#32)                                                                          |
| SEC-FR-06 | SQL uses bound parameters only (SQL-FR-03) and read-only sessions (SQL-NFR-01).                                                                                             | P0       | Done for postgres (bound parameters, read-only transactions and sessions; #36, #39) |
| SEC-FR-09 | Only registry editors can run or read unpublished drafts (the query `draft` flag and `manifest?draft=true`); requests without a user or from alerting never run drafts.     | P0       | Done (#60)                                                                          |
| SEC-FR-10 | JSON request bodies escape interpolated values by position (inside a string: JSON-string escaped; a whole value: serialised as JSON); the rendered body must parse as JSON. | P0       | Done (#67)                                                                          |
| SEC-FR-08 | Host policy refusals (SEC-FR-01) are logged with connection UID, host and rule (never the resolved address) and counted as a metric.                                        | P1       | Todo                                                                                |
| SEC-FR-07 | Max redirects 3; cross-host redirects drop auth (AUTH-NFR-02).                                                                                                              | P0       | Done                                                                                |

## Non-functional requirements

| ID         | Requirement                                                                                                                                                  | Priority | Status                                                                                                                                                             |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| SEC-NFR-01 | `govulncheck`, `npm audit` (high+), CodeQL and secret scanning run in CI and block merges.                                                                   | P0       | Done (CodeQL, gosec SARIF, govulncheck, pnpm audit)                                                                                                                |
| SEC-NFR-02 | Dependencies pinned; Dependabot enabled.                                                                                                                     | P1       | Todo                                                                                                                                                               |
| SEC-NFR-03 | A threat model document is kept current and reviewed for each new connector kind.                                                                            | P1       | Todo                                                                                                                                                               |
| SEC-NFR-04 | `SECURITY.md` with a disclosure process.                                                                                                                     | P1       | Todo                                                                                                                                                               |
| SEC-NFR-05 | Fuzz tests for the template renderer, JSONPath evaluator and URL builder.                                                                                    | P1       | Partial (JSONPath, template reference, JSON request body, URL builder host policy, manifest schema, SQL template compiler and body preview redaction fuzz targets) |
| SEC-NFR-06 | The frontend works under a Content Security Policy without `'unsafe-eval'`: schema validators are precompiled at build time instead of generated at runtime. | P1       | Todo                                                                                                                                                               |
