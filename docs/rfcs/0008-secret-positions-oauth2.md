# RFC 0008: Declared secret positions and OAuth2 client credentials

| Field          | Value                                                                                                                                                                                                                       |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 31)                                                                                                                                                                                                         |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                           |
| Created        | 2026-12-21                                                                                                                                                                                                                  |
| Area           | security, auth, manifest, http, ui                                                                                                                                                                                          |
| Requirements   | [auth-and-secrets.md](../requirements/auth-and-secrets.md) `AUTH-FR-10`…`AUTH-FR-16`, `AUTH-SEC-01`…`AUTH-SEC-08`, `AUTH-OBS-01`, `AUTH-UI-01`, `AUTH-UI-02`, all `Proposed (RFC 0008)`                                     |
| Related        | AUTH-FR-05, AUTH-FR-06, AUTH-NFR-01, AUTH-NFR-02, AUTH-NFR-03, AUTH-NFR-06, AUTH-NFR-07, SEC-FR-01, SEC-FR-02, SEC-FR-03, SEC-FR-07, SEC-FR-10, MAN-FR-12, MAN-NFR-02, REL-FR-01, OBS-NFR-01; RFC 0001 (#61) T7 and phase 1 |
| Decision owner | Repository owner                                                                                                                                                                                                            |

## 1. Summary

Two gaps in how Entire handles credentials, one a security hole and one a missing feature, share one
design: **where a connection's secrets may go.**

1. **Secrets can be rendered anywhere today.** A `secret` connection field is referenced as
   `${config.<key>}` and `vars.lookup` (`pkg/plugin/runtime.go:41-43`) substitutes the decrypted value
   into whatever template asks for it: the URL path, a query value, any header, the body, the SQL
   statement and even a `url.type: template` base URL, where it becomes part of a **hostname** and leaks
   to DNS resolvers. `validateReferences` (`pkg/manifest/reference_rules.go:84-107`) checks only that the
   field is declared, never where it is used. The bundled `httpbin` sample does exactly this: its query
   `basicAuth` puts the secret `basicPassword` in the URL path (`src/samples/httpbin.manifest.json:43`),
   where it lands in upstream access logs and proxies. AUTH-NFR-03 asks for the fix but has no design,
   and RFC 0001 (#61) lists it as a phase-1 prerequisite.
2. **No OAuth2.** AUTH-FR-06 (client credentials) is P1 and `Todo`. Most SaaS APIs (Microsoft Graph,
   Auth0-protected APIs, Salesforce, ServiceNow, Okta, Snowflake SQL API) issue short-lived tokens from a
   token endpoint and don't offer static API keys, so users can't build those datasources at all. The
   SDK's `httpclient` has no client-credentials support (it handles forwarded identity headers only:
   `backend/http_headers.go` in grafana-plugin-sdk-go v0.303.3).

This RFC proposes:

- **Declared secret positions** (§6.1): a `secret` field lists the request positions it may fill in
  `placement` (named headers, named query parameters, the body, or a bound SQL parameter), the key and
  shape RFC 0001 (#61) already uses for its header-only rule. Anything else (URL path, base URL, health
  path, header and parameter names) is refused at publish **and** at run time, through one accessor that
  every substitution path calls. This delivers AUTH-NFR-03 and, with header positions, AUTH-FR-05.
- **OAuth2 client credentials** (§6.2–§6.6): a new auth type `oauth2` whose token endpoint is declared by
  the manifest, whose client secret is stored **bound to the exact token URL, API base, client ID and
  auth block the admin saw when they entered it**, and whose token request runs through the same host
  policy with stricter rules (https only, verified TLS, no redirects, 64 KiB, fixed error messages,
  never Go's default client). Tokens are cached per connection instance and replica with single-flight
  refresh, rate-limited invalidation, failure backoff and redaction everywhere.

**Expected value.** Connection admins can connect token-based APIs without a sidecar or a long-lived
key, and every secret's destination becomes reviewable in the manifest. Platform teams and security
reviewers get a rule they can audit: a secret never appears in a URL path or hostname, and a registry
edit can't silently redirect a client secret. We'll know it works when the httpbin sample and every
fixture pass the new rule, the OAuth2 e2e test runs against the mock API's token endpoint, and the
negative tests in §9 (secret in path, changed token URL, redirecting token endpoint, oversized token
response, `error_description` echo) all fail closed.

## 2. Glossary

| Term            | Meaning                                                                                                                                                                                                                                                 |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Position        | A place in a rendered request where a template value lands: URL path, base URL, a query value, a header value, the body, a SQL bound parameter.                                                                                                         |
| Placement       | The positions a `secret` field declares it may fill (§6.1).                                                                                                                                                                                             |
| Token endpoint  | The OAuth2 authorization server URL that issues access tokens (RFC 6749 §3.2).                                                                                                                                                                          |
| Client envelope | The single `secureJsonData` value that holds the client secret together with the destinations and auth block it was entered for (§6.3).                                                                                                                 |
| Canonical URL   | A URL normalised the same way in Go and TypeScript (§6.3): lower-case scheme and host, IDNA A-label host, default port removed, trailing-dot hosts refused, no user info, query or fragment.                                                            |
| Binding         | The manifest reference, canonical token URL, API base, client ID, config digest, CA digest and auth digest recorded in the client envelope; the runtime sends the secret, or a token obtained with it, only when all seven still match.                 |
| Auth digest     | SHA-256 of the JCS form of exactly `{grant, tokenUrl, clientAuth, scopes, params}` **as rendered** for the connection: `tokenUrl` the canonical URL string, scopes in manifest order, every `params` value after substituting connection fields (§6.3). |

## 3. Motivation

### 3.1 Secrets in the wrong positions

Credentials in URLs are a well-known leak: paths and query strings are logged by upstreams, load
balancers and corporate proxies, kept in browser and proxy caches, and echoed in `Location` headers.
Hostnames are worse: they're sent in clear to DNS resolvers and in TLS SNI. Entire's redaction
(AUTH-NFR-01, AUTH-NFR-07) hides secrets from Grafana's own surfaces, but it can't take them back from an
upstream's access log.

Today a manifest author can, by accident or on purpose, write:

```json
{ "url": { "type": "template", "value": "https://${config.apiKey}.example.com" } }
```

and every connection that fills `apiKey` sends it to DNS. The publish review (AUD-FR-01) shows the
change, but nothing in the summary says "this moves a secret into the hostname".

Query values are a legitimate position for some APIs (signed URLs, `?api_key=`; `auth.apiKey.in: query`
already exists, `pkg/plugin/runtime.go:222`), so the rule can't be "headers only". It has to be
**declared**, so reviewers see it and the runtime can enforce it.

### 3.2 Token-based APIs

Client credentials is the standard machine-to-machine grant. Without it users either can't connect, or
mint a long-lived token by hand and paste it as `bearer`, which then expires (often in an hour) and
breaks dashboards and alerts at night. AUTH-FR-06 has been `Todo` since the requirements were written.

### 3.3 Why one RFC

Both parts answer "where may a credential go?" OAuth2 adds the hardest case (a secret sent to a _second_
host, the token endpoint), and its design reuses the positions model: the token endpoint is a position
only the client secret may fill, and the access token is a position only the `Authorization` header may
fill.

## 4. Goals and non-goals

**Goals**

1. Every `secret` field declares its positions; undeclared positions are refused at publish and at run
   time (AUTH-FR-10, AUTH-FR-11).
2. URL paths, base URLs and hostnames never carry a secret, whatever the manifest says.
3. Manifests can offer `oauth2` client credentials with a declared token endpoint, scopes and an
   allow-listed set of extra parameters (AUTH-FR-12).
4. A client secret is only ever sent to the token URL, for the client ID and scopes, and its access token
   only to the API base, that the connection admin saw when entering the secret (AUTH-FR-13).
5. Tokens are cached and refreshed without stampedes, and neither failures nor callers (Viewers
   included) can make a replica hammer the identity provider (AUTH-FR-14).
6. Nothing from the token endpoint (body, `error_description`, token) reaches errors, logs, spans,
   frames or the inspector (AUTH-SEC-02, AUTH-SEC-03).

**Non-goals**

- **Other grants.** Authorization code, device code, refresh tokens issued to users, JWT bearer
  assertions (RFC 7523) and mTLS client auth (RFC 8705) are out of scope; private-key JWT client auth is
  recorded in the `RFC backlog` epic.
- **Forwarding the signed-in user's token** (AUTH-FR-07, `oauthPassThru`). It has a different threat
  model (a user's identity sent to a host a registry editor chose) and its own decisions; it stays P2.
- **Binding API origins for the other auth types.** Today an API key, bearer token or password follows
  the connection's base URL, so a registry editor who changes a `static` URL, or a datasource writer who
  changes an `input` URL, redirects it; the same is true of `secret` connection fields. §6.3 closes this
  for OAuth2 only; extending the envelope to every secret is recorded in the backlog (§14 Q5), because it
  changes every existing connection.
- **Per-connection scopes.** Scopes are fixed by the manifest in v1 (§14 Q3).
- **SQL OAuth/IAM auth** (AUTH-FR-09 cloud IAM). SQL manifests keep their existing auth.

## 5. Use cases

| #   | Actor                                   | Story                                                                                                                                                                                                                                                          |
| --- | --------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| U1  | Manifest author                         | Builds a Microsoft Graph manifest: `tokenUrl` template `https://login.microsoftonline.com/${config.tenant}/oauth2/v2.0/token`, scope `https://graph.microsoft.com/.default`; publishes it.                                                                     |
| U2  | Connection admin                        | Creates a connection, enters tenant, client ID and secret, sees "Your client secret is sent only to login.microsoftonline.com; access tokens only to graph.microsoft.com", clicks Save & test, sees "Token endpoint login.microsoftonline.com issued a token". |
| U3  | Manifest author                         | Needs a vendor header `X-Tenant-Secret`: declares the secret field with `"placement": { "headers": ["X-Tenant-Secret"] }` and references it in that header only.                                                                                               |
| U4  | Manifest author                         | Tries to put a secret in the path: publish fails with `query "basicAuth": request.path: secret field "basicPassword" can't be used in the URL path`.                                                                                                           |
| U5  | Registry editor (malicious or mistaken) | Publishes a revision whose `tokenUrl` points at another host. Every OAuth2 connection stops with "token endpoint changed; re-enter the client secret to approve"; no secret is sent.                                                                           |
| U6  | Datasource writer without the secret    | Changes the connection's API URL, or a tenant field the token URL uses. Queries stop with "Client secret needs to be re-entered"; nothing is sent to the new address.                                                                                          |
| U7  | On-call                                 | The IdP is down: queries fail fast with a downstream error and `entire_oauth2_token_requests_total{outcome="network"}` rises; each replica hits the IdP at most once per backoff step per connection.                                                          |
| U8  | Registry editor                         | Runs a draft that changes the scopes against a real connection: the run is refused with `auth_changed` until the change is published and the connection admin re-enters the secret.                                                                            |

## 6. Proposal

### 6.1 Declared secret positions (AUTH-NFR-03, AUTH-FR-05)

**Manifest.** An `Input` of type `secret` in `connection.fields` gains an optional `placement`
(`pkg/manifest/manifest.go`, `Input`; the JSON Schemas `pkg/manifest/manifest.schema.json` and
`src/schemas/manifest.schema.json`). The key and its `headers` list are the shape RFC 0001 (#61) §6.5
already uses, so composite manifests need no second schema:

```json
{
  "key": "tenantSecret",
  "type": "secret",
  "label": "Tenant secret",
  "placement": { "headers": ["X-Tenant-Secret"], "query": ["signature"], "body": true, "sql": true }
}
```

| Placement      | Allowed template locations                                                                                                                                     | Extra rules                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `headers: [n]` | The value of `request.headers[n]` (name compared case-insensitively) in queries and `health`.                                                                  | `n` passes `CheckHeader` (SEC-FR-04); it is **never** `Authorization` or `Proxy-Authorization` (Basic, bearer and `oauth2` own them), nor the **effective** API-key name when the manifest offers `apiKey` (§6.2): the declared `auth.apiKey.name`, or the runtime default `X-API-Key` (header) or `api_key` (query) when it is omitted (`apiKeyName`, `runtime.go:274`). Validators, runtime and redirect checks share one `effectiveAPIKeyName` helper. |
| `query: [n]`   | The value of `request.query[n]`.                                                                                                                               | Not the `auth.apiKey` query name when the manifest offers `apiKey` in the query. Listed as security-relevant in the publish review ("sends a secret in the URL").                                                                                                                                                                                                                                                                                         |
| `body: true`   | `request.body` of a request whose `method` is `POST`, escaped by position (SEC-FR-10); a secret in a `GET` body is refused by both validators and at run time. | —                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `sql: true`    | A `sql` query statement, where the compiler always binds it as a parameter (SQL-FR-03) and never inlines it.                                                   | Only on `kind: sql` manifests.                                                                                                                                                                                                                                                                                                                                                                                                                            |

**Never allowed**, whatever `placement` says: `url.value`, `request.path`, query and header **names**,
frame mappings and step `params` (RFC 0001). A secret field without `placement` can't be referenced at
all. RFC 0001's composite leaf queries keep their stricter, header-only profile: in a manifest with
`services`, a `query`, `body` or `sql` placement is a validation error.

**Validation** (`validateReferences`, `pkg/manifest/reference_rules.go`; mirrored in
`src/shared/manifest.ts`, same messages, MAN-NFR-02). The `scope` gains the set of secret keys and, per
check, the position being checked; `checkRequestReferences` passes the position (path, query value of
`n`, header value of `n`, body; SQL statement). A secret reference outside its placement is an error in
the validators' current message format:

```
query "basicAuth": request.path: secret field "basicPassword" can't be used in the URL path: a secret goes only in a header, query value, body or SQL parameter listed in its "placement"
```

**Runtime enforcement** (AUTH-FR-11). Validation runs at publish, but revisions published before this
rule, and manifests read with `Decode` (no rules), still exist. Today a secret reaches a request through
three paths: `vars.lookup` (`pkg/plugin/runtime.go:41-43`, used by `render`, by `checkURLTemplateValues`
in `urlbuild.go:49` and by `checkRequiredFields` in `required.go:13`), `vars.value` → `configValue` for
JSON bodies (`runtime.go:80`), and `sqlValue` → `configValue` for SQL (`sql.go:141-160`). The proposal
makes `SecretConfig` readable **only** through one accessor:

```go
// secret returns a secret field's value for one position, or an error if the
// manifest doesn't place it there. It never falls back to a field default.
func (v vars) secret(key string, pos position) (string, error)
```

with a typed, required `position` (`posURL`, `posPath`, `posHeader{name}`, `posQuery{name}`, `posBody`,
`posSQL`, `posCheck` for presence checks that never send the value). `lookup`, `value`, `configValue`
and `sqlValue` take a position and call it; a refusal fails the request with
`secret_position_refused` (a downstream error: the published manifest caused it, REL-FR-01 and
`pkg/plugin/errsource.go:16-21`) naming the field and the position, never the value. A lint test asserts
that production code in `pkg/plugin` reads `SecretConfig` only in the accessor and in the redaction
collector `secrets()` (`redact.go:29`), which must keep enumerating **every** stored secret, removed or
unplaced fields included, and never renders one. Secret fields can't have
defaults (`input_rules.go:74`), and the accessor never consults `FieldDefault`, so a `Decode`-only
manifest can't smuggle one in. It also **fails closed when `SecretConfig[key]` is missing**: today's
paths fall through to `settings.Config[key]` (`runtime.go:42`, `sql.go:160`), so a datasource API
writer could put the value in readable `jsonData.config`, where `secrets()` doesn't redact it. For a
field declared `secret` the accessor never reads `Config` or a default; a missing value is treated as
empty (required-field checks then refuse the query), and a `jsonData.config` entry under a secret
field's key is ignored and reported once in the configure log. A plaintext-config regression test
covers it.

**Config references come only from the connection** (prerequisite, phase 1). On `mvp` a query's
`params` map takes every key the request sends, declared or not (`pkg/plugin/datasource.go:226-234`), and
`addQueryValue`'s multi-value fast path reads `v.params[m[1]]` before `config.` is resolved
(`pkg/plugin/runtime.go:232-245`). For `?tenant=${config.tenant}` a Viewer sending
`params: {"config.tenant": ["other-tenant"]}` therefore picks the tenant, whatever the connection says.
This RFC requires, before any placement or binding check is meaningful, the contract SEC-FR-11 already
ships on `mvp` (#81, `pkg/plugin/params.go`): param keys **reserved** for connection fields (`config.`)
and built-ins (`__`) are refused (user error 400, "param … is reserved"), and **other undeclared keys
are ignored**, never rendered, so saved panels keep working after a manifest drops a parameter; and
every renderer (`lookup`, `value`, `addQueryValue`) resolves `config.*` and the `__from`/`__to` names
from the connection and time range only, never from `params`. Regression: the request above is refused
as reserved and, for an `oauth2` connection, the mock API receives nothing; a request with an unrelated
undeclared key (`params: {"stale": ["x"]}`) runs and the key appears nowhere in the upstream request
(revision 27).

**Redirects** (AUTH-SEC-08). Placement is also enforced on what a redirect would send, because
today's guard (`redirectPolicy`, `pkg/plugin/redirect.go:28-42`) returns early for same-origin
redirects and, across origins, looks only for raw or conventionally escaped secrets. On **every** hop,
same origin included, the runtime percent-decodes the target URL's path and query layer by layer, hex
case-insensitive, decoding query names and values the way servers parse them
(form-style, so `+` is also read as a space, alongside the plain percent-decoded form), and checks the **raw URL and every intermediate layer**, not only the final one (a
secret that itself contains `%63` would otherwise surface only in a middle layer). Decoding is bounded:
a `Location` over 8 KiB, or a URL that still changes after 3 decoding passes, is refused
(`redirect_encoding_refused`) before any further work. The hop is refused (`secret_in_redirect`) if a
secret appears **anywhere** in any layer (host, path, query names and values, fragment) except a same-origin
query value of one of that secret's declared `query` placements, or, for the built-in API key with
`auth.apiKey.in: query`, a same-origin value of that one query parameter (its implicit placement);
across origins, anywhere at all.
A `307`/`308` would replay the request body: when the body rendered a secret (`body` placement), a
cross-origin `307`/`308` is refused before the body is resent. The set of values looked for in every layer is the
connection's secrets **plus** `sentCredentials()` (the Basic forms, both OAuth2 client forms and the
captured token), because decoding can't turn an echoed Basic credential back into the password. The
**Errors are value-free:** a refused hop returns the fixed classification only; the `*url.Error` Go
wraps around a `CheckRedirect` refusal carries the target URL (with any encoded credential), so it is
never formatted into query or health errors, logs or spans. **Short secrets:** a secret shorter than
8 bytes can't be searched for in URLs without false hits on ordinary hosts and paths, so it isn't;
instead a connection holding one refuses **every redirect, same origin included** (`short_secret_redirect`,
with a value-free message telling the admin to use a longer secret): an upstream that received the
6-byte header secret `abc123` could otherwise answer `Location: /echo/abc123` and have the plugin write it
into a path and the upstream's access log.
The `Referer` header, which Go's client fills with the previous URL on every redirect, is **removed on
every hop**, so a key left in an earlier same-origin URL can't follow a later cross-origin redirect. Negative tests cover `?key=%73ecret`, a
same-origin path secret, a same-origin secret query **name** (`/data?<secret>=1`), a secret containing
a literal escape (`ab%63def` reached through `/%61b%2563def`), a 4 000-level nested encoding (refused
within the budget), both status codes with a secret body, and, for a connection with the 6-byte
header secret `abc123`, a same-origin redirect to `/echo/abc123` and one to `/data?x=abc123` (both
refused with `short_secret_redirect`, the target receiving nothing).

**Compare** (AUTH-FR-16; `pkg/manifest/compare.go`, `compareManifests` in TypeScript). `ChangeSummary` gains a third
list, `security`, next to `breaking` and `changes`. Adding a header or body placement is a change;
adding a `query` placement, and changing a `static`/`template` base URL's scheme, host, effective port
or path while the manifest offers any credential (an auth type other than `none`, or a secret field with a placement),
are **security-relevant**, and so is, while the manifest offers `apiKey`, changing `auth.apiKey.in` from
`header` to `query` or changing the effective query name (`effectiveAPIKeyName`) while it is `query`:
that moves every existing connection's key into URLs and upstream access logs, yet today's
`compareAuth` (`pkg/manifest/compare.go:32`) compares only `auth.types`. A shared Go/TS fixture covers
the `header`→`query` change with unchanged types. Removing a placement is breaking. For a manifest offering `oauth2`, any
change of a `static`/`template` base URL that can change a connection's rendered `apiBase` (host, port
or path) is **breaking**, because it invalidates every connection's binding (§6.3). Compare sees
manifests, not connections, so it can't compute rendered digests; instead, for an `oauth2` manifest it
treats as **breaking** any change to the **set** of non-secret connection fields or to any of their
`default`s, because every one of them feeds `configDigest` (§6.3) and connections relying on a
default, or gaining or losing a field, get a new binding. Today's field comparators ignore defaults, so this is a new rule with shared
Go/TS fixtures. Messages are identical in
Go and TypeScript.

**Migration.** Entire is pre-release (PR #2 is still open), so there is no compatibility window:

- the `httpbin` sample's `basicAuth` query hard-codes httpbin's throwaway pair
  (`/basic-auth/user/passwd`), the `basicUser`/`basicPassword` fields are removed, and the description
  says the connection must use Basic auth `user`/`passwd` for that query. Making the field a `string`
  was rejected: it would move the real Basic password into org-readable `jsonData` and teach authors to
  dodge the rule (residual risk R4);
- fixtures in `pkg/manifest/testdata` and `src/shared` gain cases for every row of the table and every
  never-allowed location; validator tests check template **shape** only (which fields a position may
  reference), and the runtime tests check **values** (a rendered tenant containing `:` or `/`, §6.2)
  and assert that no request is made;
- existing runtime tests that reference secret fields without a placement are migrated
  (`pkg/plugin/sql_test.go`, `redact_test.go`, `urlbuild_test.go`, and the tracing test that puts a
  secret in a path on purpose, which becomes a refusal test);
- `scripts/provisioning.mjs` stops setting `config.basicPassword` and embeds the new httpbin sample, and
  both generated outputs (`provisioning/datasources/datasources.yml`, `provisioning/plugins/app.yaml`)
  are regenerated in phase 1;
- **stored revisions load without the placement rule.** The registry loader calls `manifest.Parse`
  (`pkg/plugin/registry.go:234`), which validates the whole manifest, so adding the rule there would
  reject an old revision before any query runs, safe ones included. Placement becomes a **publish rule**
  (publish, draft save and draft run validate it); stored revisions are read with `ParseStored`, which
  runs every other rule and leaves placement to the run-time accessor. A revision that breaks the rule
  keeps loading (History, compare) and only its affected queries fail until it is republished; a test
  covers a revision with one safe and one forbidden query.

### 6.2 OAuth2 client credentials in the manifest (AUTH-FR-12)

`auth.types` accepts `oauth2` (`supportedAuthTypes`, `pkg/manifest/auth_rules.go:17`). A manifest that
offers it must declare `auth.oauth2`:

```json
"auth": {
  "types": ["oauth2"],
  "oauth2": {
    "grant": "client_credentials",
    "tokenUrl": {
      "type": "template",
      "value": "https://login.microsoftonline.com/${config.tenant}/oauth2/v2.0/token"
    },
    "clientAuth": "header",
    "scopes": ["https://graph.microsoft.com/.default"],
    "params": { "audience": "${config.audience}" }
  }
}
```

| Field        | Rules                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| ------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `grant`      | Only `client_credentials`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `tokenUrl`   | `type` `static` or `template`. `https` only (no SEC-FR-02 `http` exception: the mock API serves TLS, `pkg/mockapi/tls.go`); no user info, query or fragment. Template references only **non-secret** connection fields, each filling either a whole host label (`[a-z0-9-]{1,63}`) or a whole path segment (`[A-Za-z0-9._~-]{1,128}`, not `.` or `..`). A value outside its class is **refused, not encoded**: this renderer is stricter than the base URL's (`urlbuild.go`, which allows `:` for host:port), so a tenant value can't add a port, path or host. |
| `clientAuth` | `header` (HTTP Basic, `client_secret_basic`, default) or `body` (`client_secret_post`). Never both: auto-detection, which retries with the other style and so sends the secret twice, is not offered.                                                                                                                                                                                                                                                                                                                                                           |
| `scopes`     | 0–20 strings of RFC 6749 `scope-token` characters, each ≤ 256 bytes; sent space-separated.                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `params`     | Extra form parameters, keys only from the allow-list `audience`, `resource`; values static or `${config.<non-secret key>}`; ≤ 512 bytes rendered. `grant_type`, `client_id`, `client_secret` and `scope` are reserved and refused.                                                                                                                                                                                                                                                                                                                              |

The access token is sent as `Authorization: Bearer <token>` to the connection's API origin only, as
`bearer` is today (`runtime.go:265`). `oauth2` is not combinable in one connection with another auth type
(a connection picks one `authType`, as now).

Validation is part of `validateAuth`, in the validators' current message format, mirrored in TypeScript.
It checks the template's **shape** (which fields fill which host labels or path segments); the
character classes of the **values** are checked by the run-time token-URL renderer, which refuses
before any request.
`Compare` treats any change of the auth digest (`tokenUrl`, `clientAuth`, `scopes`, `params`) as
**breaking** ("OAuth2 settings changed: every connection must re-enter its client secret"), because it
changes the binding of every connection (§6.3).

### 6.3 Connection settings and the client envelope (AUTH-FR-13)

| Where            | Key              | Value                                                                                                                                                                                                                                                                                     |
| ---------------- | ---------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `jsonData`       | `authType`       | `oauth2`                                                                                                                                                                                                                                                                                  |
| `jsonData`       | `oauth2ClientId` | The client ID (not secret, ≤ 256 bytes).                                                                                                                                                                                                                                                  |
| `jsonData`       | `oauth2Binding`  | A **display copy** of the binding (`{manifest, tokenUrl, apiBase, clientId, configDigest, caDigest, authDigest, requestDigest}`), so the editor can warn on load (§8). The backend never trusts it.                                                                                       |
| `secureJsonData` | `oauth2Client`   | The **client envelope**: `{"v":1,"secret":"…","manifest":"graph","tokenUrl":"https://login.example.com/t1/oauth2/v2.0/token","apiBase":"https://graph.microsoft.com/v1.0","clientId":"…","configDigest":"sha256:…","caDigest":"none","authDigest":"sha256:…","requestDigest":"sha256:…"}` |

**What is bound.** Origins alone are too weak on shared hosts: on a path-routed gateway or a shared IdP
(`https://gw.example.com/${config.tenant}/token`, Keycloak `/realms/${config.realm}`) a changed tenant
sends the secret to another tenant's backend on the same origin. The envelope therefore binds:

- `manifest`: the connection's manifest reference exactly as stored in `jsonData.manifest` (name, and
  the `@revision` pin when there is one, `pkg/models/settings.go:27`). `jsonData` is writable without the
  secret, so a datasource writer could otherwise switch the connection to another published manifest
  with the same OAuth2 block, API base and fields but other request paths or tenant queries, and every
  other binding would still match. A different reference refuses with `manifest_changed`; changing the
  manifest (or its pin) in the editor rebuilds the envelope, so it needs the secret re-entered;
- `tokenUrl`: the full canonical rendered token URL;
- `apiBase`: the canonical scheme, host, port and **path prefix** of the rendered base URL; a request
  is allowed when its canonical URL starts with `apiBase` at a `/` boundary;
- `clientId`: the client ID the secret belongs to;
- `configDigest`: SHA-256 (same digest form) of every non-secret connection field value, defaults
  applied, plus the base URL's **query**, which for `oauth2` connections must be empty (a query-bearing
  base URL is refused with `oauth2_base_query`). Query- or path-routed tenants (`?tenant=${config.tenant}`
  in `request.query`, `/${config.org}/…` in `request.path`) are thereby bound: a datasource writer who
  changes any field must re-enter the secret (`config_changed`). This is deliberately stricter than
  binding only the fields that look routing-relevant. The **preimage** is exactly the JCS form of
  `{"baseQuery": "", "fields": {<key>: <string>}}` with one entry per non-secret field the manifest
  declares (sorted by key), each value the **stored representation**: the JSON value exactly as held in `jsonData.config` (type and characters, strings untrimmed; string, number, boolean, array or object as stored), the field default when unset, `null` when neither exists (revision 25, RFC 0009 cross-check). Not the `typed` value: `typed` (`runtime.go:100-108`) trims numeric text, so `"1"` and `" 1 "` would digest alike while `lookup`/`addQueryValue` send different query text. Binding only the text rendering is not enough either: `stringify` maps both `"tenant-a,tenant-b"` and `["tenant-a","tenant-b"]` to the same text while a whole-value JSON-body substitution keeps their types. Every sending path (`lookup`, `value`, `addQueryValue`, `renderBody`) is a function of the stored value, so all of them are bound. Shared Go/TS vectors cover defaults, missing values,
  `"1"` versus `" 1 "`, numbers, booleans, non-ASCII and that string/array pair, whose digests must differ. **Secret connection fields** can't be bound this way (they are write-only and separately
  writable), so an `oauth2` manifest may not declare `secret` connection fields at all
  (`oauth2_secret_field`): the token is the connection's only credential;
- `caDigest`: SHA-256 of the connection's custom CA PEM (`tlsCACert`), or `none`. The CA is a separate
  `secureJsonData` key that a datasource writer can replace without the secret; with an on-path or DNS
  position they could then impersonate the unchanged token host and API host. A different CA refuses
  with `ca_changed`. Grafana never returns a stored CA, so the editor can't compute the digest of a CA
  saved earlier, and the display copy `jsonData.oauth2Binding.caDigest` is writable by anyone with
  datasource write, so it can't be trusted either. **Whenever** the editor creates an envelope while a
  CA is stored, with or without an existing binding, it requires the CA to be re-entered or reset in
  the same save and computes `caDigest` only from the PEM typed in that save. UI tests cover the
  Basic→OAuth2 conversion and a tampered display copy;
- `authDigest`: the auth digest of the `auth.oauth2` block **as rendered for this connection**, so a
  connection field used only in `params` (`"audience": "${config.audience}"`) is bound too: changing
  it changes the digest and refuses the token request until the secret is re-entered. The preimage is
  exactly the JCS form of `{"grant": "client_credentials", "tokenUrl": "<canonical rendered token URL
string>", "clientAuth": "header"|"body", "scopes": [<in manifest order, not sorted or deduplicated>],
"params": {<key>: "<rendered string>"}}`, with no other member: never the manifest's `tokenUrl`
  object (`{type, value}`) or any other key of the block. Scope order is kept because it is the order
  sent; reordering scopes therefore changes the digest (breaking in Compare, §6.2).
- `requestDigest` (revision 28, closes R5): SHA-256 (same digest form) of the JCS form of
  `{"queries": {<query id>: {"method", "path", "query", "headers", "body"}}, "params": {<query id>:
{<param key>: {"type", "default", "options", "required"}}}, "connection": {<field key>: {"type", "default",
"options", "required"}}, "healthQuery": <id or null>}` taken from the manifest revision the connection resolves,
  **unrendered** (template text exactly as published), every query and every connection field of the
  manifest included. Connection-field types are bound because rendering depends on them: `vars.value`
  (`pkg/plugin/runtime.go`) passes a `number` field through `typed`, so a stored `"1000"` is sent as the
  string `"1000"` under `string` and as the number `1000` under `number`; `configDigest` binds the stored
  value but not its declared type (revision 30, Codex 5031247407). The `required` flag of params and
  connection fields is bound too (revision 31): `checkRequiredFields` (`pkg/plugin/required.go`) refuses a
  request while a required value is unset, so a required → optional change can let a token-bearing
  request run that could not run before; Compare marks that transition security-relevant (AUTH-FR-16). Any change by a registry editor to where or how a token-bearing request is
  sent (a path, a query or body template, a header, a method, a param default or option list, which
  query Save & test runs) therefore no longer reaches the token until a **connection admin** has seen it:
  the connection refuses with `requests_changed` until the admin opens the connection, reviews the
  Compare diff the editor shows (§8), and re-enters the client secret, which rebuilds the envelope with
  the new digest. Re-entering the secret is required, as for every other binding, because Grafana never
  returns `secureJsonData` to the browser and the backend must not rewrite an envelope on its own.

**Client certificates.** The SDK's TLS options (`HTTPClientOptions`, used by `clientOptions` in
`pkg/plugin/httpclient.go`) still present a client certificate (`jsonData.tlsAuth`,
`secureJsonData.tlsClientCert`/`tlsClientKey`), and those are writable without the client secret. On a
gateway that routes by client-certificate identity a datasource writer could replace the certificate and
forward the bearer token to another tenant with every binding unchanged. `oauth2` connections
therefore **refuse a configured client certificate** (`oauth2_client_cert`, before any request; mTLS
client auth is a non-goal, §4), on the token client as before (§6.4) and now on the API client too.

**Digest form.** The editor, the provisioning helper and the backend compute the same bytes: the
rendered block as JSON canonicalised by **RFC 8785 (JCS)** (sorted keys, ECMAScript number and string
serialisation, so `&`, `<` and `>` are not escaped as Go's `encoding/json` does by default), with every
optional field present at its default (`clientAuth: "header"`, `scopes: []`, `params: {}`), hashed with
SHA-256 (`crypto/sha256` in Go; in the browser a bundled, audited pure-JS implementation,
`@noble/hashes/sha256`, not `crypto.subtle`, which only exists in secure contexts and would break
Grafana served over plain HTTP) and written as `sha256:` plus lower-case
hex. Shared vectors cover key order, escaping, non-ASCII and omitted defaults.

**Canonical URLs.** One renderer, implemented in Go (`pkg/manifest`) and TypeScript (`src/shared`) with
shared fixtures (MAN-NFR-02): lower-case scheme and host, IDNA A-label host, default port removed,
trailing-dot hosts and user info refused, no query or fragment. The **path is checked, not
normalised**: after percent-decoding once, any `.` or `..` segment, an empty segment (`//`), a
backslash, a semicolon (literal or `%3b`, which servers such as Tomcat treat as path parameters, so
`/tenant-a/..;/tenant-b` would route elsewhere), an encoded separator (`%2f`, `%5c`, any case) or a
double-encoded `%25` is **refused**, so
`/tenant-a/%2e%2e/tenant-b/data` can never pass a prefix check that a gateway would later resolve
elsewhere; percent-encodings of unreserved characters are decoded and hex is upper-cased, so each
path has one spelling. The prefix check compares these canonical paths at a `/` boundary. The same renderer checks the envelope values, the first request and every redirect hop, in two
modes: **bound values** (`tokenUrl`, `apiBase`) may carry no query or fragment; **actual API
destinations** keep their query string (`requestURL` in `pkg/plugin/runtime.go` adds `request.query`
before the request is built) and drop any fragment, and only their canonical origin and path are
compared with `apiBase`. It replaces the
raw `Host` comparison of `sameOrigin` (`redirect.go:46`) for binding checks; `resolveBaseUrl`
(`src/shared/manifest.ts:148`) stays a display helper and is not used for the envelope.

**How the editor writes it.** While the admin types a secret, the editor holds the envelope in
`secureJsonData.oauth2Client` and **rebuilds it on every change** to anything a bound value is
computed from: the manifest reference, the URL, the client ID, the CA and **every non-secret connection field** (all of them
feed `configDigest`; `bindingKeys(manifest)`, new in `src/shared/manifest.ts`, returns that full set),
so the saved envelope always matches the saved form. An editor test changes an unrelated field after
entering the secret and asserts the saved envelope's `configDigest` matches. The `SecretInput` shows
only the envelope's `secret`. If a template field is empty, no envelope is written and the form says
which field to fill in.

**Why it holds.** Grafana replaces a `secureJsonData` key whole and never returns it (phase 0 gate a),
so **nobody can change the binding without re-entering the secret**: a datasource writer who doesn't
know it can change the URL or the tenant field, but not the envelope.

**Run-time check.** Before any token request, and before sending a token, the backend renders the token
URL and base URL canonically and compares all eight bound values (`manifest`, `tokenUrl`, `apiBase`,
`clientId`, `configDigest`, `caDigest`, `authDigest`, `requestDigest`). A mismatch fails the query before any
network call with `manifest_changed`, `token_endpoint_changed`, `api_address_changed`,
`client_id_changed`, `config_changed`, `ca_changed`,
`auth_changed` or `requests_changed`; all are downstream errors (the connection's settings or the published manifest caused
them, REL-FR-01) with status 400 and the same user-facing copy (§8).

**Every hop is checked.** Rendering the configured URLs isn't enough: an API response can redirect.
Today `redirectPolicy` (`pkg/plugin/redirect.go:33-34`) accepts any same-origin redirect with
`Authorization` intact, so a redirect from `https://gw.example.com/tenant-a/…` to `/tenant-b/…` would
carry the token to another tenant. For `oauth2` connections the API client's `CheckRedirect` checks each
hop's canonical URL against `apiBase` (same origin **and** path prefix at a `/` boundary) and **refuses**
a redirect outside it (`redirect_outside_api_base`, downstream error), instead of following it without
the token. The same check runs on the first request, so a `path` template can't leave the prefix
either. A hop may also **not change the query**: a redirect from `/api?tenant=a` to `/api?tenant=b`
stays inside `apiBase`, but a gateway routing on that value would hand the token to another tenant, and
`configDigest` can't see an upstream's redirect. Every hop's decoded query parameters must equal the
first request's **as an ordered list of values per name** (names compared as a set; the values of a
repeated name compared in order, because an API may route on the first or the last occurrence, and
`addQueryValue` in `pkg/plugin/runtime.go` does send repeated names), otherwise the hop is refused
(`redirect_query_changed`, downstream error); AUTH-SEC-07 tests it, including `?tenant=a&tenant=b`
redirected to `?tenant=b&tenant=a` (revision 26). A hop may also **not change the method or drop the
body**: Go's client turns a `POST` into a body-less `GET` on 301, 302 and 303, so a body-routed gateway
would lose the bound tenant selector and could apply the token to its default tenant. On `oauth2`
connections `CheckRedirect` compares the hop's method with the first request's and, for a request with
a body, requires 307 or 308 (which keep method and body); anything else is refused
(`redirect_method_changed`, downstream error), never followed without the token (revision 26).

**No server-name override.** The SDK's TLS options keep `jsonData.serverName`, which a datasource
writer can change without the secret; a certificate valid for that name could then authenticate the
unchanged token or API URL. `oauth2` connections refuse a set `serverName` (`oauth2_server_name_override`)
and both clients verify the certificate against the destination URL's own hostname.

**Verified HTTPS for token-bearing requests.** The token's strict TLS rules would be pointless if the
API request leaked it: an `oauth2` connection refuses an `http` base URL (even when the server admin
allows `http`, SEC-FR-02) and `tlsSkipVerify`, on the first request and on every hop
(`oauth2_requires_verified_https`), and uses system roots plus the bound custom CA only.

**Drafts** (SEC-FR-09). A registry editor can run an unpublished draft against a real connection
(`pkg/plugin/drafts.go`). A draft whose auth digest differs from the envelope's is refused with
`auth_changed`, so a draft can't mint tokens with other scopes, audience or token URL using a
connection's secret without publish review and the connection admin re-entering it. R5 relies on the
publish review for request templates, which a draft run would bypass, so on an `oauth2` connection a
draft run is also refused (`draft_unreviewed_change`, before any token request) whenever Compare
(§6.1) of the revision the connection resolves against the draft reports **any breaking or
security-relevant change**; for `oauth2` manifests that is every change to a request template (method,
path, query, headers, body) or a param default (AUTH-FR-16). Drafts that change only descriptions,
frames or other non-routing parts still run. A regression runs a draft that changes only `request.path`
under the bound base and asserts the refusal and 0 requests.

**Unbound values.** An envelope that doesn't parse, has another `v`, or lacks a bound value is refused
(`client_secret_unbound`), never used as a plain secret. A raw secret written by the API or by
provisioning without the envelope is therefore refused with a message showing the expected JSON shape.
Provisioning files write the envelope directly (documented, with a helper that computes `authDigest`).

**Redaction** (`d.secrets()`, `pkg/plugin/redact.go:29`): the envelope's `secret`, the raw envelope
string, and both Basic forms of the client credentials, `base64(id:secret)` and the form x/oauth2 sends,
`base64(QueryEscape(id):QueryEscape(secret))` (`internal/token.go:202` in v0.38.0), in
`sentCredentials`.

**RFC 0001.** When composite manifests land, the envelope moves per service
(`secureJsonData["services.<key>.oauth2Client"]`) and the auth digest joins RFC 0001's per-service
`authDigest` in its binding (§5.2 there); the rules here apply per service unchanged.

### 6.4 Token request (AUTH-SEC-01, AUTH-SEC-02, AUTH-SEC-06)

Implemented with `golang.org/x/oauth2/clientcredentials` v0.38.0, a **wholly new module** (in neither `go.mod` nor
`go.sum`) that must pass `govulncheck` and the dependency review, behind one wrapper that owns
every security-relevant default:

- **One call site.** Only `fetchToken` in `pkg/plugin/oauth2.go` calls x/oauth2, and only
  `clientcredentials.Config.Token`. It builds its context as
  `context.WithValue(context.WithoutCancel(ctx), oauth2.HTTPClient, tokenClient)` with its own deadline
  of `min(connection timeout, 10 s)`. Without that value x/oauth2 silently falls back to
  `http.DefaultClient` (`internal/transport.go:21-27`): no host policy, 10 redirects that resend the
  form body, no timeout. `TokenSource`, `Client` and `ReuseTokenSource` are **forbidden** (a CI grep
  test): `ReuseTokenSource` treats a missing `expires_in` as never expiring. A test replaces
  `http.DefaultTransport` with one that fails the test if it is ever called.
- **Client.** A dedicated `*http.Client` per instance from `clientOptions` (`pkg/plugin/httpclient.go:41`)
  with the host policy dialer and per-request check (SEC-FR-01) and the secure socks proxy, but **not**
  the API client's redacting tracer (see Tracing below), and these differences:
  - **TLS:** system roots plus, at most, the connection's custom CA **when its digest matches the
    envelope's `caDigest`** (§6.3). Never `tlsSkipVerify` and never the connection's client
    certificate (AUTH-FR-08), which belong to the API, not the IdP.
  - **Proxies:** with Grafana's secure socks proxy or an HTTP proxy, the proxy resolves the name and
    the guarded dialer can't check the resolved address (the comment above `clientOptions` in
    `httpclient.go`). An explicit hostname allow rule isn't enough: the name could still resolve to a
    denied address at the proxy. Token requests and token-bearing API requests through a proxy
    therefore **fail closed** (`refused_policy`) unless the server admin sets the plugin setting
    `proxyEnforcesHostPolicy`, stating that the proxy applies the same address deny-list; the setting
    is off by default and documented as an assertion the admin is responsible for. Tests: an allowed
    hostname resolving to a denied address through the proxy is refused with the setting off.
  - **Tracing:** its own tracing middleware records only scheme, host, method, status and outcome.
    The redacting tracer used for API calls records the full URL in `http.url` and the raw transport
    error, which would leak tenant or realm paths, so it isn't used here; tests assert every emitted
    span, children included.
  - **Redirects:** `CheckRedirect` refuses every redirect (a `307` would resend the form, secret
    included, to the new location).
  - **Size:** the middleware chain includes `ResponseLimitMiddleware(64 << 10)`; the SDK default
    (`0`) is unlimited, and x/oauth2's own cap is 1 MiB.
- **Response.** The token type must be `Bearer` (case-insensitive; empty is accepted as Bearer, as
  x/oauth2 does) and `access_token` at least 16 and at most 16 KiB bytes long (a shorter token can't
  be redacted reliably, AUTH-NFR-06). A wrong token type fails with `unsupported_token_type`, a token
  over 16 KiB with `too_large`, and one under 16 bytes with `invalid_token_response`.
- **Auth style.** `AuthStyleInHeader` or `AuthStyleInParams` from `clientAuth`, never
  `AuthStyleAutoDetect`.
- **Errors.** x/oauth2's `RetrieveError.Error()` includes `error_description`, `error_uri` and, when the body isn't
  OAuth JSON, the **whole body** (`token.go:201-213`), and `RetrieveError.Response.Request` still carries
  the Basic `Authorization` header. A `*RetrieveError` never leaves `fetchToken`: only its `ErrorCode`
  (if it is one of `invalid_request`, `invalid_client`, `invalid_grant`, `unauthorized_client`,
  `unsupported_grant_type`, `invalid_scope`, else `other`) and the HTTP status are copied into a fixed
  message, `oauth2 token request failed: <code> (HTTP <status>)`. Network, timeout and policy failures
  use the existing classified messages (no URL, no resolved address). **Any other error** the library
  returns (a malformed `2xx` body gives a plain parse error that can quote the response) becomes
  `oauth2 token request failed: invalid_token_response (HTTP <status>)` with metric outcome
  `invalid_token_response`; no library error text is ever passed on. Everything passes through `redact`
  as a second layer.
- **Error source and status.** Token endpoint failures (HTTP, OAuth error, network, timeout) are
  **downstream** with query status `502 Bad Gateway`, so `entire_requests_total{status_class}` doesn't
  report an IdP `401` as an API `4xx`; binding, unbound-envelope and policy refusals are downstream too, with status 400, because
  `pkg/plugin/errsource.go:16-21` counts manifest, settings and host-policy problems as downstream
  (REL-FR-01), and none of them is retryable.

### 6.5 Token cache (AUTH-FR-14, AUTH-SEC-05)

Everything here is **per replica**: each Grafana server caches, single-flights and backs off on its own,
so the IdP sees up to N replicas × the per-replica rates below.

- **Limiter outside the instance.** A settings update replaces the instance, so throttling state kept
  in it could be reset by anyone who can change an unrelated setting (the timeout, say) and then call
  Save & test. The fetch spacing, failure backoff, 401-invalidation and health-check timestamps
  therefore live in a **per-replica limiter record** keyed by org ID and datasource UID, outside the
  instance. Records live in **one table per org**, each bounded at 1 000 records; there is no shared
  pool, so no number of other orgs can take an org's capacity (a shared 10 000-record table with a
  1 000-per-org cap would let ten orgs fill it and lock out an eleventh). Memory stays bounded per org
  (a record is a few timestamps and counters). A record is **never evicted while any of its deadlines
  is still running** (fetch spacing, backoff, 401 or health window) **or while it remembers a failure**:
  a record whose last fetch failed stays active until 120 s (twice the maximum backoff) after that
  failure, so churning idle records between failures can't reset the consecutive-failure count and
  hold a failing connection at the 5 s minimum; the count resets only on a success. Only idle records
  are evicted, least recently used first. If an org's table is full of active records, a connection of
  that org without a record fails closed with `token_rate_limited` instead of getting a fresh one, and
  only that org is affected. Tests: eviction under churn during an active 60 s backoff; churn after a
  backoff expires, followed by another failure, still backs off 10 s; one org's full table leaves
  another org's connections working. `Dispose` drops the token, never the limiter record.
- **Scope.** One token slot per datasource instance (`Datasource`). Grafana's instance manager disposes the
  instance when settings change (`Dispose`, `pkg/plugin/datasource.go:147`; phase 0 gate b), so a new
  secret, client ID or URL always starts empty. The slot records the auth digest it was minted for;
  since drafts with another digest are refused (§6.3), published and draft runs share it and can't
  thrash it.
- **Single flight.** Callers that need a token join one fetch (`singleflight.Group.DoChan`, already used
  for registry reads, SCL-FR-01). The fetch runs on `context.WithoutCancel` with its own deadline
  (§6.4); a cancelled query stops waiting without cancelling it for the others. Waiters record a
  "waited for token" span event, since the fetch span's parent is the first caller's trace. A fetch that
  completes after `Dispose` doesn't store its token.
- **Lifetime.** A token is used until `expiry − min(max(30 s, 10 % of lifetime), lifetime / 2)`. A
  missing `expires_in` counts as 60 s; any lifetime is capped at 24 h. Successive fetches are at least
  **10 s** apart, whatever the lifetime. The refresh point only starts a refresh: while a fetch isn't
  allowed yet, queries keep using the token until its real expiry; a query that finds the token expired
  and no fetch allowed fails at once with `token_rate_limited` (downstream, 503, never waits). A 10 s
  token is refreshed at 5 s only if 10 s have passed since the last fetch, otherwise used to 10 s, and a
  query between expiry and the next allowed fetch fails fast.
- **Failure backoff.** After a failed fetch, callers get the same classified error without a network
  call for 5 s, doubling to 60 s on consecutive failures, reset by a success. The cached error is
  tagged with the **credential generation** that produced it (the SHA-256 of the envelope); a new
  instance with another envelope (the admin re-entered the secret) keeps the record's deadline but
  gets `token_rate_limited` with the time to wait, never the previous credential's `invalid_client`,
  matching Save & test below. A regression replaces the secret during a backoff. **Precedence:** an
  unexpired token is always used, whatever the backoff or spacing state (a failed proactive refresh
  never interrupts queries); with no usable token, a running backoff returns the last classified fetch
  error, otherwise a running spacing window returns `token_rate_limited`. Tests cover a failed
  proactive refresh and an initial failure.
- **401.** A `401` from the API drops the cached token only if it is **the token that request sent**
  (compare-and-delete) and that token is older than 30 s, and at most once per 30 s per limiter record
  (so a settings update doesn't reset it). A
  missing API permission therefore can't turn every query into a token fetch. No automatic retry in v1:
  queries can be `POST` and RFC 0001 counts requests.
- **Save & test** fetches a fresh token at most once per 30 s per limiter record; within that window it
  reuses a cached token and says so, or, when there is none (for example right after a settings
  update), reports `token_rate_limited` with the time to wait rather than an older credential's error. The first health check after a settings change fetches only if
  the limiter record's spacing and backoff allow it.
  A health-fetched token replaces the cached one.
- **Redaction of rotating values.** Each request captures the token it sent and keeps it in its own
  redaction set, in addition to the connection's secrets, until the request's response, errors and
  frames are fully processed, so a slow response that echoes a token rotated meanwhile is still
  hidden. The connection-level set (`secrets()`, `hasShortSecret()`) becomes guarded by a lock.
- **Redact before truncating.** API error messages quote the start of the response body
  (`errorSnippet`, `pkg/plugin/response.go:119-123`, 200 characters) and callers redact the final
  message, so a secret or token crossing the cut keeps its prefix. The snippet is redacted with the
  connection's secrets and the request's captured token **before** it is truncated, and a value cut at
  the boundary can't survive. This gap existed for every secret and is fixed on `mvp` (#76,
  `redactThenCut` in `pkg/plugin/redact.go`); AUTH-SEC-03 extends it to the captured token. The same holds for the
  response preview (`exchange.go:20-23`, `previewWindowBytes`): its window becomes at least three
  times the longest secret or token (the URL-escaped worst case) beyond the preview length, so a
  16 KiB token can't straddle the cut. JSON bodies are redacted **after decoding**: strings and keys
  are parsed, redacted and re-encoded before a snippet or preview is cut, so `abc\/def` or a
  `\u` escape can't hide a token; a JSON-typed body that doesn't parse is withheld from snippets.
- **Percent-encoded spellings.** `redactValues` (`redact.go:86-98`) matches a secret raw and as
  `url.QueryEscape`/`url.PathEscape` produce it, upper-case hex only, so a token `abc/def` echoed as
  `abc%2fdef` or `ab%63/def` survives, and JSON decoding doesn't decode URL text. Redaction matches each
  secret and token in **every percent-encoded spelling**: any byte may appear literally or as `%XX`
  with either hex case (and a space as `+`), implemented as one matcher per value rather than a list of
  encodings. It runs before any snippet, preview or frame value is produced or cut. AUTH-SEC-03 adds
  lower-case and partially encoded cases.
- **Numeric echoes.** IdPs may issue all-digit tokens and the frame redactor skips numbers
  (`framesecrets.go:77-81`, AUTH-NFR-08). `decodeJSON` (`response.go:80`) parses numbers into
  `float64`, so `9007199254740993` becomes `9007199254740992` before any check, and equality misses a
  token embedded in a longer number (`123456` in `91234567`) or written another way (`1e21` for the
  token `1000000000000000000000`). For **every** connection holding a digit-only secret or token (revision 28: not only `oauth2`), the body is therefore decoded with
  `UseNumber`, keeping each number's **literal text** until token matching is done, and a JSON number
  node is redacted when a digit-only secret or token equals or is **contained in** any of three
  spellings: its literal; the plain decimal expansion of its exact value (`math/big`, no exponent, so
  `1e16` is checked as `10000000000000000` and contains the token `1000000000000000`); and the plain
  decimal expansion of the `float64` it will become (`strconv.FormatFloat(f, 'f', -1, 64)`), so a
  literal that rounds into a token-bearing value (`9999999999999999` → `10000000000000000`) is caught
  too. The expansion is bounded: a literal whose exponent puts its expansion beyond 1 100 digits (past
  `float64` range, which overflows or underflows anyway) is withheld whenever the connection has a
  digit-only secret or token, never expanded (revision 27). This runs on the decoded
  tree **before** frames, error snippets and inspector previews are produced, nested values included:
  in frames the value is nulled with a frame notice; in snippets and previews the node is re-encoded
  as `"***"`. Conversion to `float64` happens only afterwards. This implements AUTH-NFR-08 for every auth type (API keys, bearer tokens, basic passwords, `secret` fields), not only OAuth2 tokens.
  **SQL frames too** (revision 29): a SQL result arrives as typed columns, never as JSON, and the frame
  redactor skips number fields (`framesecrets.go`, string and JSON fields only). For every SQL
  connection holding a digit-only secret, each cell of an integer, unsigned, float or decimal column is
  checked with the same rule before the frame leaves the plugin: an integer by its decimal text, a float
  by both `strconv.FormatFloat(f, 'f', -1, 64)` and the exact decimal expansion of its value, a decimal
  (`numeric`, scanned as text) by its literal and its plain expansion; a match nulls the cell and adds
  the same frame notice. A secret selected as a number (`SELECT CAST(password AS bigint)`) therefore
  never reaches a panel, and the same rule applies to the number fields of HTTP frames.
- **Memory only.** Tokens are never written to settings, disk, logs or spans, and `Dispose` drops them.

### 6.6 Health check (AUTH-FR-15)

Save & test (`CheckHealth`) with `oauth2` fetches a token as §6.5 allows and reports "Token endpoint
login.example.com issued a token (expires in 59 min)" before running the manifest's health query
(below), if it names one, with it. A binding mismatch, unbound envelope or token failure is reported with the messages of §8. The
result appears in Grafana's own test-status box under the form, which the config editor can't read, so
the backend message is the approved copy. The short-secret warning (AUTH-NFR-06) applies to the client
secret. **Authorization:** Save & test must grant nothing a query doesn't: whoever may query this
datasource can already make it use the token for the manifest's queries. A separate `health` request,
even a body-less `GET`, can target an endpoint no query uses, and GET endpoints can have side effects,
so restricting its method is not enough. An `oauth2` manifest therefore may **not declare a `health`
request** (validation error `oauth2_health_request`, replacing revision 22's `oauth2_health_method`);
it may instead name one of its own queries in `healthQuery` (`"healthQuery": "me"`), which Save & test
runs through the query path with that query's param defaults, exactly as a query by the same user
would run (same templates, placement, binding and redirect checks). Without `healthQuery`, Save & test
checks only the token. Validator fixtures refuse an `oauth2` manifest with a `health` GET to a
distinct, state-changing endpoint (`GET /admin/rotate`) and accept one with `healthQuery`; a runtime
test with a `Decode`-only stored revision carrying such a `health` request refuses it and the mock
endpoint's counter stays at 0. The health check requires at least the permission to query this
datasource;
phase 0 gate d records which Grafana permission guards the health endpoint, with evidence, and a CI
test asserts that a user without query access on the datasource gets Grafana's refusal and causes no
token request. If the gate finds a weaker guard than query access, the RFC returns for revision. The
30 s rule holds either way.

### 6.7 Interaction with other RFCs

- **RFC 0001 (#61)** lists AUTH-NFR-03 as a phase-1 prerequisite and defines a header-only
  `placement` for composite leaf queries (§6.5 there). This RFC adopts the same key and `headers` shape
  and keeps 0001's stricter profile for manifests with `services` (§6.1); its envelope and auth digest
  move per service when 0001 lands (§6.3). 0001's own text needs one cross-reference to this RFC, made
  in phase 3 (§12).
- **RFC 0003 (#66)** query variables run the same request path and inherit both rules.
- **RFC 0005 (#71) / RFC 0007 (#73)** store manifests; `placement` and `auth.oauth2` are manifest content
  and need no storage change. The client envelope lives in the **datasource's** `secureJsonData`, not in
  the registry.

## 7. Security considerations

**Assets:** client secrets, access tokens, other secret fields. **Actors:** connection admin (has
datasource write and enters secrets), datasource writer without the secret, registry editor/publisher,
viewer, upstream API, identity provider (IdP), network observer, DNS resolver.

| #   | Threat                                                                                                                                       | Mitigation                                                                                                                                                                                                                                          | Requirement             |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------- |
| T1  | A secret is placed in a URL path or hostname and lands in upstream/proxy logs or DNS.                                                        | Declared positions; path and `url.value` never allowed; validator and runtime both enforce.                                                                                                                                                         | AUTH-FR-10, AUTH-FR-11  |
| T2  | A registry editor publishes a `tokenUrl` on a host they control to collect client secrets.                                                   | Envelope binds the full token URL and auth digest; mismatch refuses before any request; `Compare` marks it breaking.                                                                                                                                | AUTH-FR-13, AUTH-FR-16  |
| T3  | A datasource writer without the secret changes the API URL, a tenant field or the client ID, including to another tenant on the same host.   | Envelope binds token URL, API base with path prefix, and client ID; mismatch refuses; the binding can't change without re-entering the secret.                                                                                                      | AUTH-FR-13              |
| T4  | Token endpoint redirects (307/308) to another host and the form body (secret) is resent.                                                     | Token client refuses every redirect.                                                                                                                                                                                                                | AUTH-SEC-01             |
| T4a | The token request silently uses Go's default client (no host policy, redirects, no timeout).                                                 | One call site sets `oauth2.HTTPClient` on a detached context; `TokenSource`/`Client`/`ReuseTokenSource` forbidden; default-transport trap test.                                                                                                     | AUTH-SEC-06             |
| T4b | The client secret goes over unverified TLS, or the API's client certificate is shown to the IdP.                                             | Token client uses system roots plus custom CA only; never skip-verify or the client certificate.                                                                                                                                                    | AUTH-SEC-01             |
| T4c | A registry editor runs a draft with other scopes or audience to mint tokens with a connection's secret.                                      | Draft runs refused unless their auth digest matches the envelope.                                                                                                                                                                                   | AUTH-FR-13              |
| T5  | SSRF through the token URL (metadata IPs, loopback, internal hosts).                                                                         | Same host policy at dial time and per request (SEC-FR-01); `https` only; template values can't change scheme or port.                                                                                                                               | AUTH-SEC-01             |
| T6  | IdP error body or `error_description` echoes the secret or internal detail into errors, logs or spans.                                       | Fixed messages with an allow-listed `error` code; body never formatted; `redact` as second layer.                                                                                                                                                   | AUTH-SEC-02             |
| T7  | Access token or client secret leaks via inspector, frames, logs or spans.                                                                    | Envelope secret, raw envelope, both Basic forms, and the token each request sent are redacted (AUTH-NFR-01, AUTH-NFR-07).                                                                                                                           | AUTH-SEC-03             |
| T8  | Oversized or slow token responses exhaust memory or goroutines.                                                                              | 64 KiB body cap, 16 KiB token cap, 10 s timeout, single flight, failure backoff.                                                                                                                                                                    | AUTH-SEC-01, AUTH-FR-14 |
| T9  | Alert evaluation, a 401 loop or a Viewer calling Save & test hammers the IdP (lockout, rate limits).                                         | Per replica: single flight, ≥ 10 s between fetches, backoff 5–60 s, 401 invalidation compare-and-delete at most once per 30 s, health fetch at most once per 30 s.                                                                                  | AUTH-FR-14              |
| T10 | Client secret sent twice or to the wrong place by auth-style auto-detection.                                                                 | Explicit `clientAuth`; auto-detect never used.                                                                                                                                                                                                      | AUTH-FR-12              |
| T11 | Extra token parameters smuggle `grant_type`/`client_secret` or arbitrary data.                                                               | `params` key allow-list (`audience`, `resource`); reserved keys refused; non-secret values only; size cap.                                                                                                                                          | AUTH-FR-12              |
| T12 | A secret header collides with `Authorization` or the API key header and overrides the auth type's value.                                     | Header placements may not name `Authorization`, `Proxy-Authorization` or the `auth.apiKey` header name when the manifest offers `apiKey`.                                                                                                           | AUTH-FR-10              |
| T13 | A provisioned or API-written raw secret is used without a binding.                                                                           | Unbound envelopes are refused (fail closed), never treated as a plain secret.                                                                                                                                                                       | AUTH-SEC-04             |
| T14 | A token minted for an old manifest revision (other scopes) is reused after publish.                                                          | The slot records the auth digest; a digest change fails with `auth_changed` until re-entry, which disposes the instance.                                                                                                                            | AUTH-FR-14              |
| T15 | A redirect carries a secret: in a same-origin path, in an alternately encoded query value across origins, or in a replayed `307`/`308` body. | Every hop decoded and checked against placements; cross-origin secret-bearing URLs and secret-body `307`/`308` replays refused.                                                                                                                     | AUTH-SEC-08             |
| T19 | A datasource writer swaps the custom CA to impersonate the bound token or API host.                                                          | `caDigest` bound in the envelope; mismatch refuses (`ca_changed`).                                                                                                                                                                                  | AUTH-FR-13              |
| T20 | A token is sent over `http` or unverified TLS to the API.                                                                                    | `oauth2` connections require verified HTTPS on every hop.                                                                                                                                                                                           | AUTH-SEC-07             |
| T21 | A proxy resolves the token or API host to a denied internal address.                                                                         | Through a name-resolving proxy, token and token-bearing requests fail closed unless the admin sets `proxyEnforcesHostPolicy` (asserting the proxy applies the same address deny-list); the host policy's normal hostname rules still apply as well. | AUTH-SEC-01             |
| T16 | Old revisions, `Decode`-only paths, JSON bodies, SQL or presence checks bypass the publish-time rule.                                        | One accessor `vars.secret(key, position)` for every path; lint test; never a field default.                                                                                                                                                         | AUTH-FR-11              |
| T18 | An API redirect within the same origin sends the token to another tenant's path.                                                             | Every hop checked against the bound API base (origin and path prefix); redirects outside it refused.                                                                                                                                                | AUTH-SEC-07             |
| T17 | URL strings differ between browser and Go (default port, IDN, trailing dot), so checks pass or fail wrongly.                                 | One canonical URL renderer in Go and TypeScript with shared fixtures and a fuzz target.                                                                                                                                                             | AUTH-FR-13              |
| T22 | A datasource writer switches `jsonData.manifest` to another manifest with the same OAuth2 block and API base but other routes.               | `manifest` reference bound in the envelope; mismatch refuses (`manifest_changed`).                                                                                                                                                                  | AUTH-FR-13              |
| T23 | A datasource writer swaps the API client certificate to reach another tenant on a certificate-routed gateway.                                | `oauth2` connections refuse any client certificate (`oauth2_client_cert`).                                                                                                                                                                          | AUTH-SEC-07             |
| T24 | An API redirect inside `apiBase` changes a tenant query value (`?tenant=a` → `?tenant=b`).                                                   | A hop whose query differs from the first request's, repeated values compared in order, is refused (`redirect_query_changed`); a hop that changes the method or drops the body is refused (`redirect_method_changed`).                               | AUTH-SEC-07             |
| T25 | A registry editor runs a draft that reroutes requests under the bound base, bypassing publish review.                                        | Draft runs on `oauth2` connections refused when Compare reports a breaking or security-relevant change (`draft_unreviewed_change`).                                                                                                                 | AUTH-FR-13              |
| T26 | Save & test calls a distinct, side-effecting endpoint a query user couldn't call.                                                            | `oauth2` manifests can't declare a `health` request; Save & test runs a named query (`healthQuery`) through the query path.                                                                                                                         | AUTH-FR-15              |
| T27 | A query user overrides a connection field by sending a `config.*` param.                                                                     | Reserved `config.*`/`__*` param keys refused (SEC-FR-11, done on `mvp`); other undeclared keys ignored, never rendered; `config.*` resolved only from the connection.                                                                               | AUTH-FR-11              |

**Residual risks.**

- R1: A registry editor can still move an API key, bearer token, password or `secret` connection field
  of the **other** auth types by changing a `static` or `template` base URL, as today. This RFC doesn't
  make that worse and flags any change of scheme, host, effective port or path as security-relevant in
  the publish review whenever the manifest offers a credential; §14 Q5 records the follow-up.
- R2: An IdP or API that logs requests sees the secret in its legitimate position. That's inherent.
- R3: `query` placements still put secrets in URLs. They're opt-in, declared and flagged in the publish
  review, because some APIs require them.
- R4: A secret typed into a non-secret field is not protected. The docs and the httpbin sample say so;
  nothing can detect it.
- R5 (**closed in revision 28** by the owner's decision of 2026-12-23, no compromise on security):
  within the bound API base, a registry editor could change a request template (method, path, query,
  headers, body), a param default, a connection field's declared type or the `healthQuery` of an
  `oauth2` manifest and send the token to
  another endpoint or tenant under the same base, relying only on the publish review. The envelope now
  binds `requestDigest` (§6.3): any such change refuses every query of the connection with
  `requests_changed` until a connection admin reviews the diff and re-enters the secret. The publish
  review still flags these changes as security-relevant (AUTH-FR-16), and draft runs with them stay
  refused (§6.3). Admins should still bind the narrowest base URL that isolates their tenant.

## 8. UX

All controls are `@grafana/ui`, in the existing config editor (`ConfigEditor.tsx`) and manifest pages.

- **Auth type picker:** the existing `RadioButtonGroup` (`ConfigEditor.tsx:201`) gets
  `oauth2: 'OAuth2 client credentials'` in `AUTH_LABELS` and shows it when the manifest offers it.
- **OAuth2 section** (AUTH-UI-01): `Field` + `Input` for Client ID (`id="entire-config-oauth2-client-id"`);
  a **Custom CA** control (`Field` + `TextArea` for the PEM, configured/Reset like other secure values,
  `id="entire-config-oauth2-ca"`), which the HTTP editor lacks today (only `SqlConnection` has one) and
  §6.3's CA re-entry needs;
  `Field` + `SecretInput` for Client secret (`id="entire-config-oauth2-client-secret"`, configured/Reset
  as other secrets, AUTH-FR-04, showing only the envelope's `secret`); the rendered token URL and the
  scopes as read-only text in the existing `styles.resolved` style (like "Calls", line 192), scopes
  monospace and space-separated, "No scopes requested" when empty; and an info line: "Your client secret
  is sent only to **login.example.com**. Access tokens are sent only to **graph.microsoft.com**." (port
  shown when not the default). With an empty template field: "Fill in Tenant to see the token endpoint."
  The existing secret, URL and Username inputs get `id`s at the same time so their labels are linked.
- **Binding changed** (AUTH-UI-01). The editor compares the current canonical binding with the display
  copy `jsonData.oauth2Binding` (§6.3) on load and while editing. When they differ and a secret is
  configured, an `Alert` (`severity="warning"`) appears right after the field that caused it:
  - title: "Client secret needs to be re-entered";
  - body: "It was entered for login.example.com; the token endpoint is now login.other.com. Reset the
    client secret and enter it again.";
  - a "Reset client secret" button that calls the existing `resetSecret`.

  Before saving a change that would cause this, the field shows: "Saving this change stops queries
  until the client secret is re-entered." The backend's Save & test message for the same case uses the
  same title and body; it appears in Grafana's test-status box.

  For `requests_changed` (revision 28) the same `Alert` reads "The manifest's requests changed since
  this client secret was entered", lists the changed queries with the Compare summary (method, path,
  query, header, body, default, connection field type or `healthQuery` changes, each marked
  security-relevant), links to the
  manifest's History diff, and offers "Reset client secret"; re-entering the secret is the connection
  admin's approval of the new requests.

- **Manifest pages** (AUTH-UI-02): placement and `auth.oauth2` errors in the validators' message format;
  the "Compared with published" panel (`DefinitionTab.tsx:51`) renders the new `security` list under its
  own heading with a `warning` icon; the publish `ConfirmModal` (`ManifestPage.tsx:366`) opens for
  `breaking` **or** `security` changes, is titled "Publish breaking or security-relevant changes?", and
  states the number of connections using the manifest ("3 connections will stop working until their
  client secret is re-entered"), which it doesn't show today. The list is also consumed **after**
  publish: History's `RevisionChanges` (`src/pages/manifest/HistoryTab.tsx:101-104`) renders
  `security` items with the same `warning` icon next to `breaking` and `changes`, and the publish audit
  line (`auditArgs`, `pkg/app/app.go:149-150`) logs a `securityChanges` count beside
  `breakingChanges` and `otherChanges`. A stored revision summary without `security` (published before
  this RFC) is read as an empty list in Go and TypeScript; RTL and Go tests cover a security-only
  revision in History and in the audit line, and an old summary without the key.
- **Copy:** sentence case; "client ID", "client secret", "token endpoint", "scope"; one message per event.
- Light/dark themes and 1280 px width checked as in UI-NFR-02.

## 9. Observability, testing and docs

**Observability** (AUTH-OBS-01, bounded labels per OBS-NFR-01, through a `tokenObserver` interface
on `runtimeMetrics` and `nopMetrics` built by `newRuntimeMetrics(reg)`, `pkg/plugin/metrics.go`). Draft
runs are not counted, as `observeQuery` already skips them, so unpublished names never become label
values; the one exception is the `draft_unreviewed_change` refusal, which only arises against a
published revision and is labelled with that revision's name.

- `entire_oauth2_token_requests_total{manifest, outcome}`: `outcome` is `ok`, one of the six RFC 6749
  §5.2 codes, `oauth_error_other`, `http_error`, `network`, `timeout`, `too_large`,
  `unsupported_token_type`, `invalid_token_response`, `refused_policy` or `refused_redirect`.
- `entire_oauth2_token_request_duration_seconds{manifest}` histogram.
- `entire_oauth2_token_cache_total{manifest, result}`: `hit`, `miss`, `backoff`, mirroring the registry
  cache counters.
- `entire_secret_refused_total{manifest, reason}`: `secret_position_refused`, `secret_in_redirect`,
  `token_endpoint_changed`, `api_address_changed`, `client_id_changed`, `ca_changed`, `auth_changed`, `requests_changed`,
  `client_secret_unbound`, `redirect_outside_api_base`, `redirect_encoding_refused`,
  `oauth2_server_name_override`, `oauth2_requires_verified_https`,
  `token_rate_limited`, `config_changed`, `oauth2_base_query`, `short_secret_redirect`,
  `manifest_changed`, `oauth2_client_cert`, `redirect_query_changed`, `redirect_method_changed`,
  `draft_unreviewed_change`, and
  `oauth2_health_request` (a stored revision refused at run time). This is the complete set of run-time
  refusals in §§6.1–6.6; a test asserts every refusal constant maps to one of these values.
- An "OAuth2 token request" span (child of the first caller's query span) with host, outcome and token
  lifetime; never the path, query, client ID or token. Waiters add a "waited for token" event.
- One `info` log line per change of token outcome (ok ↔ failing) per connection, with `datasourceUid`,
  manifest, host and outcome; never the token, secret or body.

**Testing** (Go table tests, Jest, e2e):

- Validator and runtime: a case per row of the placement table and per never-allowed location, Go and
  TypeScript sharing fixtures (MAN-NFR-02); runtime cases for path, base URL, header value, body and SQL
  through the accessor; the `SecretConfig` lint test; fuzz the position check and the canonical URL
  renderer alongside the template fuzzers (SEC-NFR-05).
- Mock API (`pkg/mockapi`) serves TLS from a **fixed test CA** checked into `pkg/mockapi/testdata`; the
  e2e connection sets that PEM as its custom CA (bound in `caDigest`), since `oauth2` connections refuse
  `tlsSkipVerify`. It gains a token endpoint with modes: ok, slow, 64 KiB+1 body, `307` to
  another host, `error_description` containing the secret, non-JSON 500 echoing the form, wrong token
  type, missing `expires_in`, self-signed certificate (refused even with the connection's skip-verify
  on), and a counter of hits. A trap `http.DefaultTransport` fails any test that reaches it.
- Cache (injected clock, TST-NFR-02; `-race`): single flight under 100 concurrent queries (one hit),
  refresh-ahead including lifetimes under 30 s, the 10 s minimum spacing, backoff timing, 401
  compare-and-delete and its 30 s limit, Save & test's 30 s limit, refresh during a slow query, `Dispose`
  during a fetch, a publish that changes the digest failing with `auth_changed` and no token request, then a new fetch after re-entry.
- Query-bearing first requests and redirects within the API base pass; a query on a bound value is
  refused.
- Canonical paths: `%2e%2e`, `%2E.`, `..`, `.`, `//`, `%2f`, `%5C`, `\\` and `%252e` refused in shared
  Go/Jest fixtures and as redirect targets.
- Envelope: mismatch of each bound value, a tenant change on the same host, a change of a field used
  only in `params`, draft with another digest,
  unbound and malformed envelopes, raw secret refused.
- Redaction: token (current and rotated) and secret, in both Basic forms with a secret containing `+/&`,
  absent from errors, spans, logs, frames and `executedQueryString`.
- e2e (`@grafana/plugin-e2e`): create an OAuth2 connection against the mock API, Save & test, run a query;
  change the token endpoint in a new revision and see the warning, flushing the registry cache first
  (its 30 s `cacheTTL`) so the test isn't timing-dependent.

**Docs:** README manifest reference (`placement`, `auth.oauth2`), a provisioning example with the envelope,
the "Where secrets are redacted" section in `auth-and-secrets.md`, and the samples.

## 10. Alternatives

1. **Classify positions by header name heuristics** (allow secrets in headers whose name contains
   `key`/`token`). Rejected: undeclared, unreviewable and easy to bypass.
2. **Allow secrets anywhere and rely on redaction.** Rejected: redaction protects Grafana's surfaces,
   not upstream logs or DNS (§3.1).
3. **Token URL must share the API host.** Rejected: most IdPs live on another host (U1).
4. **Bind origins with an HMAC or a separate `secureJsonData` key.** A separate key can be rewritten
   without the secret (Grafana merges secure keys one by one); an HMAC needs a plugin-held key and
   rotation. One envelope gets the same guarantee from Grafana's existing write-only semantics.
5. **Bind origins only.** Rejected after review: a tenant change on a shared IdP or gateway host keeps
   the origin (§6.3).
6. **Admin allow-list of token hosts only.** Useful but coarse and per server; it doesn't stop a
   registry editor moving secrets between allowed hosts. Complementary, via SEC-FR-01.
7. **Write our own token client.** Less dependency surface but re-implements form encoding, Basic
   escaping (RFC 6749 §2.3.1 URL-encodes the client ID and secret) and JSON/form response parsing. x/oauth2
   with a safe wrapper is chosen; the wrapper owns every security-relevant default (§6.4).
8. **Grafana's frontend data proxy routes with `tokenAuth`** (`plugin.json` routes). Rejected: Entire is
   a backend datasource so alerting works; routes don't run for backend queries and are static per
   plugin, not per manifest.

## 11. Pros and cons

| Pros                                                                                  | Cons                                                                                                                           |
| ------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------ |
| Closes a real leak path (secrets in paths/hostnames) present in a bundled sample.     | Manifest authors must add `placement`; existing manifests with secrets in templates need republishing.                         |
| Unlocks token-based APIs, the largest class of APIs users can't connect today.        | The envelope makes provisioning slightly more complex (documented JSON shape).                                                 |
| A registry or datasource edit can't redirect an OAuth2 secret or token.               | Changing the token endpoint or API URL needs the client secret again (intended, but extra work).                               |
| Same rule in validator and runtime; small, testable additions to existing code paths. | Two new dependencies (`golang.org/x/oauth2`, wrapped so its unsafe defaults are unreachable; `@noble/hashes` in the frontend). |

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | Requirements                                                                            |
| ----- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| 0     | **Gate, with evidence in the epic:** (a) Grafana replaces a `secureJsonData` key whole on update and never returns it, through both the UI and `PUT /api/datasources/uid/:uid`; (b) the instance manager disposes and recreates the instance when only `secureJsonData` changes; (c) x/oauth2 v0.38.0 uses the context `HTTPClient` for every token request, falls back to `http.DefaultClient` without it, and honours explicit `AuthStyle`; (d) which permission Grafana requires to call a datasource's health check. Any gate failing returns the RFC for revision. | —                                                                                       |
| 1     | Declared secret positions: schema, Go and TS validators, runtime check, `Compare` messages, httpbin sample, fixtures, docs. Ships unflagged (pre-release).                                                                                                                                                                                                                                                                                                                                                                                                              | AUTH-FR-10, AUTH-FR-11, AUTH-FR-16, AUTH-SEC-08, AUTH-UI-02 (placement part)            |
| 2     | OAuth2: manifest block, canonical URL renderer, envelope, token client, cache, health check, metrics, config editor, mock token endpoint, e2e. No feature toggle: the plugin is pre-release and the app has no toggle mechanism; `oauth2` is simply not accepted by the validators until this phase merges with its e2e and negative tests passing on the minimum and latest Grafana.                                                                                                                                                                                   | AUTH-FR-12…15, AUTH-SEC-01…07, AUTH-OBS-01, AUTH-UI-01, AUTH-UI-02 (`auth.oauth2` part) |
| 3     | Mark AUTH-FR-05, AUTH-FR-06 and AUTH-NFR-03 `Done`; add the cross-reference in RFC 0001.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | —                                                                                       |

**Definition of done:** every requirement's acceptance criterion passes in CI; `mise run security`
clean; the negative tests in §9 fail closed; README and samples updated; security-architect sign-off
recorded in the epic.

## 13. Dependencies

- None blocking. Phase 1 should land before RFC 0001's phase 1 (it's its prerequisite).
- `golang.org/x/oauth2` (BSD-3) is a wholly new module (in neither `go.mod` nor `go.sum`) and must pass
  `govulncheck` and the dependency review; `golang.org/x/sync` is already a direct dependency.
- `@noble/hashes` (MIT, audited) is a new frontend dependency for SHA-256 (§6.3) and must pass
  `pnpm audit` and the same dependency review.

## 14. Open questions and decisions

Decided in this draft (stricter option on security; the owner may revisit):

1. **Token endpoint `http` for development?** Decided **no**: `https` only, the mock API has TLS.
2. **Automatic retry on 401?** Decided **no** in v1: invalidate only (§6.5).
3. **Per-connection scopes?** Decided **no**: fixed by the manifest; a later RFC can add an allow-listed
   subset.
4. **Secret `query` placements?** Decided **allowed when declared** (never in composite leaf queries), flagged as security-relevant in the
   publish review, because some APIs require them (signed URLs).
5. **Bind API origins for basic/bearer/apiKey too?** Deferred: changes every existing connection's
   secret storage; recorded in the `RFC backlog` epic as "Credential destination binding for every
   secret".
6. **Envelope vs. two keys?** Decided **one envelope** (§10 alternative 4), binding the full token URL,
   API base path, client ID and auth digest, not only origins (§10 alternative 5).
7. **Key name `uses` or `placement`?** Decided **`placement`**, RFC 0001's key and shape.
8. **Feature toggle?** Decided **none** (§12).
9. **Missing `expires_in`?** Decided **60 s**, not the common 1 h guess, so a misbehaving IdP costs at
   most one fetch a minute per connection.
10. **Health request for `oauth2` manifests?** Decided **none**: only `healthQuery`, a declared query
    run through the query path (§6.6), rather than requiring datasource-write permission, which the
    plugin can't check reliably.
11. **Client certificates with `oauth2`?** Decided **refused** (`oauth2_client_cert`) rather than bound:
    Grafana never returns a stored certificate, so the editor couldn't compute a digest (as with the CA).
12. **Redirects that change the query?** Decided **refused** for `oauth2` API requests
    (`redirect_query_changed`), rather than an approved-values list.
13. **Draft runs with routing changes on `oauth2` connections?** Decided **refused**
    (`draft_unreviewed_change`), not added to R5.
14. **Redirects for short-secret connections?** Decided **all refused**, same origin included.
15. **R5: accept the residual risk of request-template changes within the bound API base, or bind them?**
    Decided by the owner on 2026-12-23 ("Agree what ever recommended. Consider no compromise in
    security."): **bind** (`requestDigest`, §6.3); a changed template refuses with `requests_changed`
    until a connection admin re-enters the secret.
16. **Numeric echoes for non-`oauth2` secrets?** Decided **redacted for every connection** (AUTH-NFR-08
    implemented here), not left to a later change.

## 15. Review log

| #   | Reviewer                                                                                                                                                                                                                                    | Finding                                                                                                                                                                                                                                                      | Resolution                                                                                                                                                                                                                                                                                            |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect                                                                                                                                                                                                                          | H1: x/oauth2 falls back to `http.DefaultClient` without the context client (likely on a detached context); `ReuseTokenSource` treats missing expiry as forever; `RetrieveError` carries the Basic header                                                     | §6.4: one call site with `oauth2.HTTPClient` on `WithoutCancel` and own deadline; `TokenSource`/`Client`/`ReuseTokenSource` forbidden; `RetrieveError` never escapes; trap-transport test; gate c; T4a, AUTH-SEC-06                                                                                   |
| 2   | security-architect                                                                                                                                                                                                                          | H2: making httpbin's `basicPassword` a `string` moves the real Basic password into readable `jsonData`                                                                                                                                                       | Sample hard-codes httpbin's throwaway `user`/`passwd`; fields removed; R4 added (§6.1, §7)                                                                                                                                                                                                            |
| 3   | security-architect, system-design                                                                                                                                                                                                           | Runtime check only in `render`; bodies (`configValue`), SQL (`sqlValue`), `checkURLTemplateValues`, `checkRequiredFields` and default fallbacks bypass it                                                                                                    | One accessor `vars.secret(key, position)` for every path, never a default; lint test; runtime cases for body, SQL, base URL, header (§6.1, T16, AUTH-FR-11)                                                                                                                                           |
| 4   | security-architect                                                                                                                                                                                                                          | Binding origins only is too weak: tenant or realm on a shared IdP or gateway host, URL path, client ID                                                                                                                                                       | Envelope binds full token URL, API base with path prefix, client ID and auth digest (§6.3, T3, alternative 5)                                                                                                                                                                                         |
| 5   | security-architect, system-design                                                                                                                                                                                                           | Browser and Go origins differ (default port, IDN, trailing dot); `resolveBaseUrl` is a display helper                                                                                                                                                        | Canonical URL renderer in Go and TS with shared fixtures and fuzzing (§6.3, T17)                                                                                                                                                                                                                      |
| 6   | security-architect, system-design                                                                                                                                                                                                           | Save & test bypasses backoff and 401 invalidation resets it, so Viewers or a missing permission can hammer the IdP; lifetimes under 30 s fetch every query                                                                                                   | Health fetch ≤ 1 per 30 s; 401 compare-and-delete, token older than 30 s, ≤ 1 per 30 s; margin `min(max(30 s,10 %), lifetime/2)`; ≥ 10 s between fetches; gate d (§6.5, §6.6, T9)                                                                                                                     |
| 7   | security-architect, system-design                                                                                                                                                                                                           | x/oauth2 sends `base64(QueryEscape(id):QueryEscape(secret))`; only the plain form was redacted                                                                                                                                                               | Both Basic forms redacted; test with `+/&` (§6.3, AUTH-SEC-03)                                                                                                                                                                                                                                        |
| 8   | security-architect                                                                                                                                                                                                                          | SDK `ResponseLimitMiddleware(0)` is unlimited; the 64 KiB claim needs the token client's own middleware                                                                                                                                                      | §6.4 names `ResponseLimitMiddleware(64 << 10)`                                                                                                                                                                                                                                                        |
| 9   | security-architect                                                                                                                                                                                                                          | Token URL "same rules as base URL" contradicts `urlbuild.go` (allows `:`; refuses rather than encodes)                                                                                                                                                       | Stricter token-URL renderer: values fill whole host labels or path segments of fixed classes, refused otherwise (§6.2)                                                                                                                                                                                |
| 10  | security-architect                                                                                                                                                                                                                          | Message example used JSON pointers; validators use `query "x": request.path:`                                                                                                                                                                                | Current format kept (§5 U4, §6.1)                                                                                                                                                                                                                                                                     |
| 11  | security-architect                                                                                                                                                                                                                          | R1 should name secret connection fields; Compare should flag host changes when secrets have placements                                                                                                                                                       | R1 extended; host change security-relevant (§6.1, §7)                                                                                                                                                                                                                                                 |
| 12  | security-architect                                                                                                                                                                                                                          | x/oauth2 isn't needed by the main module today                                                                                                                                                                                                               | Called a new direct dependency that must pass `govulncheck` (§6.4, §13)                                                                                                                                                                                                                               |
| 13  | system-design                                                                                                                                                                                                                               | Conflicts with RFC 0001's header-only `placement` and per-service binding                                                                                                                                                                                    | Adopted `placement` key and shape; composite leaf queries stay header-only; envelope and digest per service when 0001 lands; 0001 cross-reference in phase 3 (§6.1, §6.3, §6.7, Q7)                                                                                                                   |
| 14  | system-design                                                                                                                                                                                                                               | Token client inherits the API's skip-verify and client certificate                                                                                                                                                                                           | System roots plus custom CA only; self-signed test (§6.4, T4b)                                                                                                                                                                                                                                        |
| 15  | system-design                                                                                                                                                                                                                               | Drafts can mint tokens with other scopes or audience; cache key per manifest hash thrashes or grows                                                                                                                                                          | Auth digest in the envelope; drafts with another digest refused; one slot per instance (§6.3, §6.5, T4c, U8)                                                                                                                                                                                          |
| 16  | system-design                                                                                                                                                                                                                               | Cache, single flight and backoff are per replica                                                                                                                                                                                                             | Stated in §6.5, U7 and T9; acceptance criteria per replica                                                                                                                                                                                                                                            |
| 17  | system-design                                                                                                                                                                                                                               | Concurrency under-specified: `DoChan`, detached context, store after `Dispose`, mutable redaction set                                                                                                                                                        | §6.5: `DoChan` on `WithoutCancel`, no store after `Dispose`, per-request captured token, lock on the set; `-race` tests                                                                                                                                                                               |
| 18  | system-design (observability)                                                                                                                                                                                                               | Metrics: drafts must be skipped; `backoff` isn't a request; position refusals aren't OAuth2; missing outcomes; query status; log key; observer interface; waiter span event                                                                                  | §9 rewritten: `tokenObserver`, cache and refusal counters, full outcome set, `datasourceUid`, waiter event; §6.4 status 502                                                                                                                                                                           |
| 19  | system-design                                                                                                                                                                                                                               | No app feature-toggle mechanism exists                                                                                                                                                                                                                       | Toggle dropped; validators reject `oauth2` until phase 2 merges (§12, Q8)                                                                                                                                                                                                                             |
| 20  | system-design (testing)                                                                                                                                                                                                                     | e2e endpoint change races the 30 s registry cache; fuzz canonical origins; draft test                                                                                                                                                                        | §9: cache flush, fuzz target, draft case                                                                                                                                                                                                                                                              |
| 21  | ux-ui                                                                                                                                                                                                                                       | Editor never sees the Save & test result                                                                                                                                                                                                                     | Backend message is the approved copy, shown in Grafana's test-status box (§6.6, §8)                                                                                                                                                                                                                   |
| 22  | ux-ui                                                                                                                                                                                                                                       | Editor can't detect a changed binding on load (write-only envelope)                                                                                                                                                                                          | Display copy `jsonData.oauth2Binding`, never trusted by the backend (§6.3, §8)                                                                                                                                                                                                                        |
| 23  | ux-ui                                                                                                                                                                                                                                       | Envelope goes stale if fields change after typing the secret; `SecretInput` would show JSON                                                                                                                                                                  | Envelope rebuilt on every change to origin-affecting fields; input shows only `secret`; `bindingKeys` (§6.3)                                                                                                                                                                                          |
| 24  | ux-ui                                                                                                                                                                                                                                       | No `security` bucket in `Compare`; confirm modal shows no connection count                                                                                                                                                                                   | `ChangeSummary.security`; panel heading; modal for breaking or security with the count (§6.1, §8, AUTH-UI-02)                                                                                                                                                                                         |
| 25  | ux-ui                                                                                                                                                                                                                                       | Inputs lack ids; disabled inputs for read-only values; alert placement                                                                                                                                                                                       | Ids for new and existing inputs; `styles.resolved` text; alert after the triggering field (§8)                                                                                                                                                                                                        |
| 26  | ux-ui                                                                                                                                                                                                                                       | Picker is a `RadioButtonGroup`; `AUTH_LABELS`; `TagList` implies meaning                                                                                                                                                                                     | Named exactly; label added; scopes as monospace text (§8)                                                                                                                                                                                                                                             |
| 27  | ux-ui                                                                                                                                                                                                                                       | Three messages for one event; "re-enter" needs a Reset step; port; empty template field                                                                                                                                                                      | One title/body/inline copy; Reset button; port shown; "Fill in Tenant…" (§8)                                                                                                                                                                                                                          |
| 28  | rfc-consistency-reviewer                                                                                                                                                                                                                    | 11 inconsistencies: leftover `uses`/origin wording, T14 vs §6.5, digest-change fetch vs §6.3, T2 citation, which API-key header, path count, RFC 0001 phase, Q numbers, phase split of AUTH-FR-16/AUTH-UI-02, AUTH-FR-12 limits, `error_uri`                 | All fixed in revision 2 (RFC 0001 calls it a phase-1 prerequisite; this RFC now says so)                                                                                                                                                                                                              |
| 29  | Codex (P1, [4996698865](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996698865))                                                                                                                                  | `authDigest` hashed the manifest's `params` template, so a datasource writer could change `${config.audience}` and mint tokens for another audience with the retained secret                                                                                 | Auth digest is computed over the **rendered** block (token URL, scopes, rendered `params`); the editor rebuilds the envelope when a `params` field changes (`bindingKeys`); negative test added (§2, §6.3, AUTH-FR-13)                                                                                |
| 30  | Codex (P1, [4996703479](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996703479))                                                                                                                                  | Same-origin redirects keep `Authorization`, so a redirect to another tenant's path on the same host carries the token                                                                                                                                        | `oauth2` API client checks every hop (and the first request) against `apiBase` origin and path prefix and refuses redirects outside it (`redirect_outside_api_base`) (§6.3, T18, AUTH-SEC-07)                                                                                                         |
| 31  | Codex (P2, [4996703481](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996703481))                                                                                                                                  | Throttling state lives in the instance, so changing an unrelated setting resets it and lets a datasource writer hammer the IdP                                                                                                                               | Per-replica limiter record keyed by org and datasource UID outside the instance, bounded LRU, evicted records start in backoff; first health check after a change no longer bypasses it (§6.5, AUTH-FR-14)                                                                                            |
| 32  | Codex (P1, [4996703475](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996703475))                                                                                                                                  | Rendered `audience`/`resource` not bound (duplicate of row 29)                                                                                                                                                                                               | Already fixed in d93d36b (row 29)                                                                                                                                                                                                                                                                     |
| 33  | Codex (P1, [4996719162](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996719162))                                                                                                                                  | A redirect to `/tenant-a/%2e%2e/tenant-b/data` keeps the bound prefix but a normalising gateway routes it to another tenant                                                                                                                                  | Canonical path rules refuse decoded `.`/`..` and empty segments, backslashes, encoded separators and double encoding before the prefix check; shared fixtures and redirect regression cases (§6.3, §9, AUTH-SEC-07)                                                                                   |
| 34  | Codex (P2, [4996727349](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996727349))                                                                                                                                  | The canonical renderer forbids query strings, yet checks actual requests, which carry `request.query`                                                                                                                                                        | Two modes: bound values allow no query or fragment; actual destinations keep their query and only origin and path are compared; query-bearing fixtures (§6.3, §9)                                                                                                                                     |
| 35  | Copilot ([4996778319](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996778319))                                                                                                                                    | "Canonical JSON" for the digest is unspecified; Go escapes `&`, JavaScript doesn't                                                                                                                                                                           | Digest form: RFC 8785 JCS, defaults present, SHA-256 via `crypto/sha256` and `crypto.subtle`, shared vectors (§6.3)                                                                                                                                                                                   |
| 36  | Copilot (4996778293)                                                                                                                                                                                                                        | AUTH-FR-14 expects a fetch after a digest change                                                                                                                                                                                                             | Already fixed in revision 2 (row 28): refusal first, fetch after re-entry                                                                                                                                                                                                                             |
| 37  | Copilot (4996778234)                                                                                                                                                                                                                        | Validator can't see rendered tenant values                                                                                                                                                                                                                   | Shape checks in validators, value checks at run time with no-request assertions (§6.1, §6.2, AUTH-FR-12)                                                                                                                                                                                              |
| 38  | Copilot (security, 4996778348)                                                                                                                                                                                                              | Cross-origin `307`/`308` replays a secret-bearing body                                                                                                                                                                                                       | Refused before replay; tests for both codes (§6.1 Redirects, T15, AUTH-SEC-08)                                                                                                                                                                                                                        |
| 39  | Copilot (4996778369)                                                                                                                                                                                                                        | `secrets()` must enumerate every stored secret; lint would forbid it                                                                                                                                                                                         | Lint scoped to production reads, redaction collector exempt and never renders (§6.1, AUTH-FR-11)                                                                                                                                                                                                      |
| 40  | Copilot (4996778421)                                                                                                                                                                                                                        | Migration misses runtime tests and the provisioning generator/outputs                                                                                                                                                                                        | Listed: test migrations, `scripts/provisioning.mjs`, both generated outputs (§6.1)                                                                                                                                                                                                                    |
| 41  | Copilot (security, 4996778578)                                                                                                                                                                                                              | Token-bearing API requests allow `http` and skip-verify                                                                                                                                                                                                      | `oauth2` connections require verified HTTPS on every hop (§6.3, T20, AUTH-SEC-07)                                                                                                                                                                                                                     |
| 42  | Copilot (4996778388)                                                                                                                                                                                                                        | Path-only base change breaks OAuth2 bindings unflagged; credential host changes of other auth types unflagged                                                                                                                                                | Compare: rendered `apiBase` change breaking for `oauth2`; host or path change security-relevant whenever any credential is offered (§6.1, AUTH-FR-16)                                                                                                                                                 |
| 43  | Copilot (security, 4996778611)                                                                                                                                                                                                              | Same-origin redirect to another tenant                                                                                                                                                                                                                       | Already fixed in revision 4 (row 30)                                                                                                                                                                                                                                                                  |
| 44  | Copilot (security, 4996778522)                                                                                                                                                                                                              | Rendered `audience` not bound; a draft could change the field default                                                                                                                                                                                        | Already fixed in revision 3 (row 29); the digest is over values rendered with the draft's own defaults, so a draft default change refuses too                                                                                                                                                         |
| 45  | Copilot (4996778897)                                                                                                                                                                                                                        | Binding, placement and policy refusals called plugin errors, contrary to REL-FR-01 and `errsource.go`                                                                                                                                                        | Downstream, status 400, not retryable; `token_rate_limited` 503 (§6.1, §6.3, §6.4, §6.5)                                                                                                                                                                                                              |
| 46  | Copilot (security, 4996778700)                                                                                                                                                                                                              | The redacting tracer's child span records the full token URL                                                                                                                                                                                                 | Token client has its own tracing: scheme, host, method, status, outcome; child spans tested (§6.4)                                                                                                                                                                                                    |
| 47  | Copilot (4996778681)                                                                                                                                                                                                                        | x/oauth2 is in neither `go.mod` nor `go.sum`; x/sync is already direct                                                                                                                                                                                       | Inventory corrected (§6.4, §13); earlier `go.sum` sighting came from a local `go mod download`                                                                                                                                                                                                        |
| 48  | Copilot (security, 4996778651)                                                                                                                                                                                                              | Encoded traversal past the prefix                                                                                                                                                                                                                            | Already fixed in revision 5 (row 33)                                                                                                                                                                                                                                                                  |
| 49  | Copilot (4996778464)                                                                                                                                                                                                                        | Registry loader's `manifest.Parse` would reject old revisions whole                                                                                                                                                                                          | Placement is a publish rule; stored revisions load via `ParseStored`, enforcement in the accessor; mixed-revision test (§6.1)                                                                                                                                                                         |
| 50  | Copilot (security, 4996778991)                                                                                                                                                                                                              | Redirect guard skips same-origin and decodes only once                                                                                                                                                                                                       | Every hop decoded until stable and checked against placements (§6.1 Redirects, T15, AUTH-SEC-08)                                                                                                                                                                                                      |
| 51  | Copilot (security, 4996778827)                                                                                                                                                                                                              | Malformed `2xx` yields a library error quoting the body                                                                                                                                                                                                      | Fixed-message fallback `invalid_token_response` for every other library error; metric outcome (§6.4, AUTH-SEC-02)                                                                                                                                                                                     |
| 52  | Copilot (security, 4996778727)                                                                                                                                                                                                              | Proxies resolve names, defeating post-DNS checks                                                                                                                                                                                                             | Proxied token requests require an explicit hostname allow rule, else fail closed; proxied test (§6.4, T21)                                                                                                                                                                                            |
| 53  | Copilot (4996778943)                                                                                                                                                                                                                        | Short lifetimes leave a no-fetch gap with undefined behaviour                                                                                                                                                                                                | Use until real expiry; expired and no fetch allowed fails fast with `token_rate_limited` (§6.5, AUTH-FR-14)                                                                                                                                                                                           |
| 54  | Copilot (security, 4996778759)                                                                                                                                                                                                              | A datasource writer can swap the custom CA                                                                                                                                                                                                                   | `caDigest` in the envelope; `ca_changed` (§6.3, §6.4, T19)                                                                                                                                                                                                                                            |
| 55  | Copilot (PR comment on e64484b, P1)                                                                                                                                                                                                         | `errorSnippet` truncates an API error body before redaction, so an echoed token crossing the 200-character cut leaks its prefix                                                                                                                              | Redact before truncating with the connection's secrets and the captured token (§6.5, AUTH-SEC-03); pre-existing for every secret, filed as #76                                                                                                                                                        |
| 56  | Copilot (PR comment on e64484b, P2)                                                                                                                                                                                                         | Churning 10 000 limiter records evicts a connection's history and shortens its deadlines                                                                                                                                                                     | Records with a running deadline are never evicted; a full table of active records fails closed with `token_rate_limited`; eviction-under-churn test (§6.5, AUTH-FR-14)                                                                                                                                |
| 57  | Codex (P2, [4996808405](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996808405))                                                                                                                                  | A same-origin redirect can carry a secret as a query **name**                                                                                                                                                                                                | Rule inverted to an allow-list: a secret anywhere in the decoded URL is refused except a same-origin value of its declared `query` placement; query-name regression case (§6.1 Redirects, AUTH-SEC-08)                                                                                                |
| 58  | Copilot (review of e64484b, [4996825748](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996825748))                                                                                                                 | Compare sees only manifests; changing a default referenced by `params` or the token/base URL template invalidates bindings without a breaking warning                                                                                                        | Compare marks a changed default of any field referenced by `auth.oauth2` or an `oauth2` manifest's template base URL as breaking; shared fixtures (§6.1, AUTH-FR-16)                                                                                                                                  |
| 59  | Copilot (review of e64484b: 4996825653, 4996825680, 4996825706, 4996825774, 4996825799)                                                                                                                                                     | Redaction collector exemption, path-only API-base change, downstream classification, token tracing, limiter eviction                                                                                                                                         | Already fixed in revisions 7–8 (rows 39, 42, 45, 46, 56); the review was of an older commit                                                                                                                                                                                                           |
| 60  | Copilot ([4996864462](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996864462))                                                                                                                                    | Decode-until-stable is quadratic on deeply nested encodings                                                                                                                                                                                                  | `Location` ≤ 8 KiB and ≤ 3 decoding passes, else `redirect_encoding_refused`; nested-encoding case (§6.1, AUTH-SEC-08)                                                                                                                                                                                |
| 61  | Copilot (security, [4996864500](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996864500))                                                                                                                          | Checking only the final decoding misses secrets that contain literal escapes                                                                                                                                                                                 | Raw URL and every intermediate layer checked; `ab%63def` case (§6.1, AUTH-SEC-08)                                                                                                                                                                                                                     |
| 62  | Copilot ([4996864518](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996864518))                                                                                                                                    | An existing connection with a stored CA can't produce `caDigest` (Grafana never returns the CA)                                                                                                                                                              | CA must be re-entered or reset with the client secret when no binding exists; conversion UI test (§6.3, AUTH-UI-01)                                                                                                                                                                                   |
| 63  | Copilot (security, [4996864545](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996864545))                                                                                                                          | `jsonData.serverName` override lets a certificate for another name authenticate the bound host                                                                                                                                                               | `oauth2` connections refuse a set `serverName`; certificates verified against the destination hostname (§6.3, AUTH-SEC-01, AUTH-SEC-07)                                                                                                                                                               |
| 64  | Copilot (4996895033, 4996895068, 4996895103)                                                                                                                                                                                                | Three wording inconsistencies: AUTH-FR-11 still said "plugin error"; §6.4 client sentence still named the redacting tracer; the rotated-token sentence was split by an inserted paragraph                                                                    | All three fixed: downstream wording only, token client explicitly without the redacting tracer, rotated-token rule rewritten (retained until the request is fully processed) and the truncation rule moved to its own bullet (§6.4, §6.5, AUTH-FR-11)                                                 |
| 65  | Copilot (PR comment on 0283430)                                                                                                                                                                                                             | AUTH-FR-14 still expected a new fetch after a publish changing the digest                                                                                                                                                                                    | Fixed: `auth_changed` and 0 token requests, fetch only after re-entry; row 36 corrected (an earlier edit had silently not applied)                                                                                                                                                                    |
| 66  | Copilot (security, [4996930629](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996930629))                                                                                                                          | A missing `SecretConfig` value falls back to readable, unredacted `Config`                                                                                                                                                                                   | Accessor fails closed: no `Config` or default fallback for secret fields; a `jsonData.config` entry under a secret key is ignored; regression test (§6.1, AUTH-FR-11)                                                                                                                                 |
| 67  | Copilot ([4996930683](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996930683))                                                                                                                                    | Validators accept a GET body, so a body placement could be used on GET                                                                                                                                                                                       | Body placements only in `POST` requests; refused in a `GET` body by validators and runtime (§6.1, AUTH-FR-10)                                                                                                                                                                                         |
| 68  | Copilot ([4996930707](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996930707))                                                                                                                                    | Collision rules incomplete: `Authorization` allowed unless `apiKey`; query placement can reuse the API-key query name                                                                                                                                        | `Authorization`/`Proxy-Authorization` never allowed; API-key header and query names refused when `apiKey` is offered (§6.1, AUTH-FR-10)                                                                                                                                                               |
| 69  | Copilot ([4996930656](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996930656), [4996930721](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996930721))                                    | The binding was described as four values, omitting `caDigest`                                                                                                                                                                                                | Five values everywhere (glossary, §6.3, AUTH-FR-13) with the CA-mismatch no-request case in AUTH-FR-13                                                                                                                                                                                                |
| 70  | Copilot (security, [4996972696](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996972696))                                                                                                                          | The editor could reuse a tampered `oauth2Binding.caDigest` display copy when the secret is re-entered                                                                                                                                                        | CA re-entry or reset required whenever an envelope is created with a stored CA; digest only from the PEM typed in that save; tampered-display-copy UI test (§6.3, AUTH-UI-01)                                                                                                                         |
| 71  | Copilot ([4996972724](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996972724))                                                                                                                                    | A same-origin redirect keeping a built-in query API key would be refused                                                                                                                                                                                     | The built-in query API key's parameter is its implicit placement for same-origin redirects; passing regression case (§6.1, AUTH-SEC-08)                                                                                                                                                               |
| 72  | Copilot ([4996972750](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4996972750))                                                                                                                                    | `crypto.subtle` is missing in insecure contexts (Grafana over HTTP)                                                                                                                                                                                          | Bundled pure-JS SHA-256 (`@noble/hashes`), new frontend dependency subject to `pnpm audit` (§6.3)                                                                                                                                                                                                     |
| 73  | Copilot (security, PR comment on ec692c2)                                                                                                                                                                                                   | Redirect decoding ignored form-style `+`, so `?key=two+words` hides the secret `two words`                                                                                                                                                                   | Query names and values are checked in both the plain percent-decoded and the form-decoded (`+` as space) forms; regression in AUTH-SEC-08 (§6.1)                                                                                                                                                      |
| 74  | Copilot (security, [4997014696](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997014696), [4997014774](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997014774))                          | Query-routed tenants (base URL query, `request.query` from config) aren't bound                                                                                                                                                                              | `oauth2` base URLs may carry no query (`oauth2_base_query`); a `configDigest` of all non-secret field values binds query- and path-routed tenants (`config_changed`) (§6.3, AUTH-FR-13)                                                                                                               |
| 75  | Copilot (security, [4997014796](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997014796))                                                                                                                          | A registry revision can change `request.path` under a shared base                                                                                                                                                                                            | Datasource-writer path changes bound by `configDigest`; manifest path/query changes of `oauth2` manifests are security-relevant in the publish review; residual risk R5 states the registry-editor trust boundary (§6.1, §7, AUTH-FR-16)                                                              |
| 76  | Copilot (security, [4997014813](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997014813))                                                                                                                          | Health-check authorization unspecified                                                                                                                                                                                                                       | Requires at least query permission on the datasource (grants nothing a query doesn't); gate d records the guard with evidence; CI test for a user without query access; weaker guard returns the RFC (§6.6)                                                                                           |
| 77  | Copilot (4997014724, 4997014750)                                                                                                                                                                                                            | `+` as space in redirect queries                                                                                                                                                                                                                             | Already fixed in revision 16 (row 73); review was of ec692c2                                                                                                                                                                                                                                          |
| 78  | Copilot (PR comment on cab56c1)                                                                                                                                                                                                             | `configDigest` covers every non-secret field but the editor rebuilt the envelope only for URL/param fields, so a later unrelated edit saved a stale envelope                                                                                                 | Rebuild on every field that feeds a bound value (`bindingKeys` returns all non-secret fields, URL, client ID, CA); editor regression (§6.3, AUTH-UI-01)                                                                                                                                               |
| 79  | Codex (P2, [4997028125](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997028125))                                                                                                                                  | A changed default of a query-only field changes `configDigest` without a breaking warning                                                                                                                                                                    | For `oauth2` manifests, any change to the set of non-secret fields or any of their defaults is breaking; query-only-field fixture (§6.1, AUTH-FR-16)                                                                                                                                                  |
| 80  | Codex (P2, [4997028119](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997028119))                                                                                                                                  | Editor rebuild set narrower than `configDigest`                                                                                                                                                                                                              | Already fixed in revision 18 (row 78)                                                                                                                                                                                                                                                                 |
| 81  | Copilot (security, 4997116696)                                                                                                                                                                                                              | Go's `Referer` carries an earlier same-origin URL with a key across a later cross-origin hop                                                                                                                                                                 | `Referer` removed on every hop; chain test (§6.1, AUTH-SEC-08)                                                                                                                                                                                                                                        |
| 82  | Copilot (security, 4997116715)                                                                                                                                                                                                              | Redirect checks miss echoed Basic credentials, which decoding can't recover                                                                                                                                                                                  | `sentCredentials()` checked in every layer, OAuth2 client forms included (§6.1, AUTH-SEC-08)                                                                                                                                                                                                          |
| 83  | Copilot (security, 4997116676)                                                                                                                                                                                                              | Validators ignore the default API-key names                                                                                                                                                                                                                  | One `effectiveAPIKeyName` helper (declared name or `X-API-Key`/`api_key`) for validators, runtime and redirects; unnamed-key fixtures (§6.1, AUTH-FR-10)                                                                                                                                              |
| 84  | Copilot (security, 4997116770)                                                                                                                                                                                                              | `/tenant-a/..;/tenant-b` passes on servers that strip `;` parameters                                                                                                                                                                                         | Literal and encoded semicolons refused in canonical paths (§6.3, AUTH-SEC-07)                                                                                                                                                                                                                         |
| 85  | Copilot (security, 4997116795)                                                                                                                                                                                                              | A hostname allow rule doesn't enforce the address deny-list at a proxy                                                                                                                                                                                       | Proxied token and token-bearing requests fail closed unless the admin asserts `proxyEnforcesHostPolicy` (§6.4, AUTH-SEC-01)                                                                                                                                                                           |
| 86  | Copilot (4997116749)                                                                                                                                                                                                                        | Scheme and port changes move credentials without a warning                                                                                                                                                                                                   | Compare flags scheme, host, effective port or path changes when any credential is offered; R1 aligned (§6.1, §7, AUTH-FR-16)                                                                                                                                                                          |
| 87  | Copilot (4997116813)                                                                                                                                                                                                                        | One org can fill the shared limiter table                                                                                                                                                                                                                    | Per-org cap of 1 000 records within the 10 000 global bound (§6.5, AUTH-FR-14)                                                                                                                                                                                                                        |
| 88  | Copilot (security, 4997116852)                                                                                                                                                                                                              | Reversible JSON escapes (`\/`, `\u`) hide tokens from redaction                                                                                                                                                                                              | JSON bodies redacted after decoding and re-encoded before cutting; unparseable JSON withheld (§6.5, AUTH-SEC-03)                                                                                                                                                                                      |
| 89  | Copilot (security, 4997116833)                                                                                                                                                                                                              | `exchange.go` preview window can cut an escaped 16 KiB token                                                                                                                                                                                                 | Window at least 3× the longest secret beyond the preview length (§6.5, AUTH-SEC-03)                                                                                                                                                                                                                   |
| 90  | Copilot (security, 4997116648)                                                                                                                                                                                                              | All-digit tokens echoed as numbers aren't redacted                                                                                                                                                                                                           | Numeric values equal to the current or captured token nulled with a notice for `oauth2` connections (§6.5, AUTH-SEC-03)                                                                                                                                                                               |
| 91  | Copilot (PR comment on 1c9d6c7)                                                                                                                                                                                                             | T21 still named a hostname allow rule as the proxy mitigation                                                                                                                                                                                                | T21 aligned with §6.4 and AUTH-SEC-01: fail closed through a name-resolving proxy unless `proxyEnforcesHostPolicy` is set; hostname rules still apply in addition                                                                                                                                     |
| 92  | Copilot (security, 4997238788)                                                                                                                                                                                                              | The `*url.Error` around a redirect refusal carries the encoded credential                                                                                                                                                                                    | Refusals are value-free; the wrapped error is never formatted into errors, logs or spans (§6.1, AUTH-SEC-08)                                                                                                                                                                                          |
| 93  | Copilot (security, 4997238848)                                                                                                                                                                                                              | A separately writable secret field placed in the query can reroute the token                                                                                                                                                                                 | `oauth2` manifests may not declare secret connection fields (`oauth2_secret_field`) (§6.3, AUTH-FR-12)                                                                                                                                                                                                |
| 94  | Copilot (security, 4997238988)                                                                                                                                                                                                              | A `health` POST could do more than queries                                                                                                                                                                                                                   | `oauth2` health requests must be body-less `GET` (`oauth2_health_method`) (§6.6, AUTH-FR-15)                                                                                                                                                                                                          |
| 95  | Copilot (security, 4997238897)                                                                                                                                                                                                              | Short captured tokens escape the short-secret check                                                                                                                                                                                                          | Tokens shorter than 16 bytes are refused (`invalid_token_response`) (§6.4, AUTH-SEC-01)                                                                                                                                                                                                               |
| 96  | Copilot (security, 4997239042)                                                                                                                                                                                                              | Short secrets cause false redirect refusals or misses                                                                                                                                                                                                        | Secrets under 8 bytes aren't URL-searched; such connections refuse every cross-origin redirect (`short_secret_redirect`); same-origin allowed (§6.1, AUTH-SEC-08)                                                                                                                                     |
| 97  | Copilot (4997238927)                                                                                                                                                                                                                        | 401 and health windows said per instance; Save & test result undefined without a cached token                                                                                                                                                                | Windows per limiter record; Save & test reports `token_rate_limited` with wait time (§6.5)                                                                                                                                                                                                            |
| 98  | Copilot (4997239108)                                                                                                                                                                                                                        | Backoff contradicted using an unexpired token; error precedence undefined                                                                                                                                                                                    | Unexpired token always used; backoff error, then spacing `token_rate_limited`; tests (§6.5, AUTH-FR-14)                                                                                                                                                                                               |
| 99  | Copilot (4997239013)                                                                                                                                                                                                                        | Header/body/health/default changes can reroute without a warning                                                                                                                                                                                             | Every request-template or param-default change of an `oauth2` manifest is security-relevant; R5 updated (§7, AUTH-FR-16)                                                                                                                                                                              |
| 100 | Copilot (4997239078)                                                                                                                                                                                                                        | `configDigest` preimage undefined                                                                                                                                                                                                                            | Exact preimage and value rendering defined; shared vectors (§6.3)                                                                                                                                                                                                                                     |
| 101 | Copilot (4997239182)                                                                                                                                                                                                                        | e2e can't trust the mock's self-signed certificate                                                                                                                                                                                                           | Fixed test CA in `pkg/mockapi/testdata`, bound as the connection's custom CA (§9)                                                                                                                                                                                                                     |
| 102 | Copilot (4997239151)                                                                                                                                                                                                                        | HTTP editor has no CA input for the re-entry rule                                                                                                                                                                                                            | Custom CA control in the OAuth2 section (§8, AUTH-UI-01)                                                                                                                                                                                                                                              |
| 103 | Copilot (4997239201)                                                                                                                                                                                                                        | `@noble/hashes` missing from the dependency inventory                                                                                                                                                                                                        | Added to §11 and §13 with `pnpm audit`                                                                                                                                                                                                                                                                |
| 104 | Copilot (4997238820, 4997238877, 4997238963)                                                                                                                                                                                                | Referer, semicolons, numeric tokens                                                                                                                                                                                                                          | Already fixed in revision 20 (rows 81, 84, 90); review was of 99e2400                                                                                                                                                                                                                                 |
| 105 | Copilot (PR comment on 51c303b)                                                                                                                                                                                                             | §6.4 mapped a short token to `too_large`                                                                                                                                                                                                                     | Each case named: wrong type `unsupported_token_type`, over 16 KiB `too_large`, under 16 bytes `invalid_token_response` (§6.4)                                                                                                                                                                         |
| 106 | Copilot (security, [4997359894](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997359894))                                                                                                                          | Changing `auth.apiKey.in` from `header` to `query` moves every key into URLs, but `compareAuth` compares only `auth.types`                                                                                                                                   | Security-relevant in Compare (and an effective query-name change while `in: query`); shared fixture with unchanged types (§6.1, AUTH-FR-16)                                                                                                                                                           |
| 107 | Copilot (security, [4997359924](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997359924))                                                                                                                          | A datasource writer can switch `jsonData.manifest` to another manifest with the same OAuth2 block, base and fields but other routes                                                                                                                          | `manifest` reference (name and pin) is a seventh bound value; `manifest_changed`; editor rebuilds on change; T22 (§2, §6.3, AUTH-FR-13)                                                                                                                                                               |
| 108 | Copilot (security, [4997359950](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997359950))                                                                                                                          | `configDigest` excludes secret fields that requests may use                                                                                                                                                                                                  | Already fixed in revision 22 (row 93): `oauth2` manifests may not declare secret fields; the review was of 53110c6                                                                                                                                                                                    |
| 109 | Copilot (security, [4997359982](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997359982))                                                                                                                          | Client certificate isn't bound, so a swapped certificate can reach another tenant on a certificate-routed gateway                                                                                                                                            | `oauth2` connections refuse any client certificate (`oauth2_client_cert`) on the API client as well as the token client; T23 (§6.3, AUTH-SEC-07)                                                                                                                                                      |
| 110 | Copilot (security, [4997360001](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997360001))                                                                                                                          | A redirect from `?tenant=a` to `?tenant=b` stays inside `apiBase` and keeps the token                                                                                                                                                                        | A hop whose decoded query differs from the first request's is refused (`redirect_query_changed`); T24 (§6.3, AUTH-SEC-07)                                                                                                                                                                             |
| 111 | Copilot (security, [4997360023](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997360023))                                                                                                                          | A draft changing only `request.path`/`query` runs with the live token, bypassing the publish review R5 relies on                                                                                                                                             | Draft runs on `oauth2` connections refused (`draft_unreviewed_change`) when Compare reports any breaking or security-relevant change; regression; T25, R5 (§6.3, §7, AUTH-FR-13)                                                                                                                      |
| 112 | Copilot (security, [4997360059](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997360059))                                                                                                                          | `redactValues` matches upper-case escapes only, so `abc%2fdef` survives                                                                                                                                                                                      | One matcher per value accepts every percent-encoded spelling (any byte, either hex case, `+`) before snippets, previews and frames; lower-case and partial cases (§6.5, AUTH-SEC-03)                                                                                                                  |
| 113 | Copilot (security, [4997360098](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997360098))                                                                                                                          | Numeric equality misses embedded tokens, and `float64` decoding rounds large integers before matching                                                                                                                                                        | `UseNumber` decoding; number literals containing a digit-only token are redacted before conversion (§6.5, AUTH-SEC-03)                                                                                                                                                                                |
| 114 | Copilot (security, [4997476579](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997476579))                                                                                                                          | JSON-number echoes such as `1e21` reach snippets and previews; numeric protection covered frames only                                                                                                                                                        | Exact decimal comparison (`math/big`) plus literal containment on the decoded tree before frames, snippets and previews, nested values included (§6.5, AUTH-SEC-03)                                                                                                                                   |
| 115 | Copilot ([4997360125](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997360125))                                                                                                                                    | History and the audit line ignore the new `security` list                                                                                                                                                                                                    | History renders it, audit logs `securityChanges`; missing key on old summaries read as empty; tests (§8, AUTH-UI-02)                                                                                                                                                                                  |
| 116 | Copilot ([4997360154](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997360154))                                                                                                                                    | A 10 000 table with a 1 000 per-org cap lets ten orgs lock out an eleventh                                                                                                                                                                                   | One table of at most 1 000 records per org, no shared pool; cross-org test (§6.5, AUTH-FR-14)                                                                                                                                                                                                         |
| 117 | Copilot ([4997360174](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997360174))                                                                                                                                    | Evicting a failed record after its backoff resets the failure count                                                                                                                                                                                          | A record that failed stays unevictable for 120 s after the failure; count resets only on success; churn-after-expiry test (§6.5, AUTH-FR-14)                                                                                                                                                          |
| 118 | Copilot (security, [4997476506](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997476506)); PR comment on c3f23ef (P1)                                                                                              | Same-origin redirects of a short-secret connection can echo the secret into a path or query name                                                                                                                                                             | Connections holding a secret under 8 bytes refuse every redirect, same origin included (`short_secret_redirect`); `/echo/abc123` regressions (§6.1, AUTH-SEC-08)                                                                                                                                      |
| 119 | Copilot (security, [4997476531](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997476531))                                                                                                                          | `addQueryValue` reads `params["config.tenant"]` before config, and undeclared params are accepted (pre-existing on `mvp`)                                                                                                                                    | Prerequisite: undeclared params refused (`unknown_param`), `config.*`/`__*` never read from params; OAuth2 regression; T27; to be tracked as its own fix (§6.1, AUTH-FR-11)                                                                                                                           |
| 120 | Copilot (security, [4997476547](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997476547))                                                                                                                          | `configDigest` hashes `stringify` text, so `"a,b"` and `["a","b"]` collide while bodies keep the type                                                                                                                                                        | Preimage binds the typed effective value; shared vector that the pair differs (§6.3, AUTH-FR-13)                                                                                                                                                                                                      |
| 121 | Copilot ([4997476604](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997476604))                                                                                                                                    | A new client secret during backoff replays the old credential's `invalid_client`                                                                                                                                                                             | Cached errors tagged with the credential generation; a new one gets `token_rate_limited` with the wait, deadline kept; regression (§6.5, AUTH-FR-14)                                                                                                                                                  |
| 122 | Copilot ([4997476638](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997476638))                                                                                                                                    | `authDigest` preimage inexact (members, `tokenUrl` form, scope order); glossary named four members                                                                                                                                                           | Exact object `{grant, tokenUrl, clientAuth, scopes, params}`, `tokenUrl` the canonical string, scopes in manifest order; glossary aligned (§2, §6.3)                                                                                                                                                  |
| 123 | Copilot ([4997476664](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997476664))                                                                                                                                    | Refusal-reason set omits `config_changed`, `oauth2_base_query`, `short_secret_redirect`                                                                                                                                                                      | Added with the new refusals; test that every refusal constant maps to a value (§9, AUTH-OBS-01)                                                                                                                                                                                                       |
| 124 | Copilot (security, PR comment on c3f23ef, P1; follows [4997238988](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997238988))                                                                                       | A body-less `GET` `health` can still target a distinct, side-effecting endpoint                                                                                                                                                                              | `oauth2` manifests may not declare `health` (`oauth2_health_request`); `healthQuery` names a declared query run through the query path; state-changing-GET fixture and runtime case; T26 (§6.6, AUTH-FR-12, AUTH-FR-15)                                                                               |
| 125 | RFC 0009 cross-check (from Copilot on #78, [4998078946](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998078946), security)                                                                                        | `configDigest` hashed `typed` values, so `"1"` and `" 1 "` digest alike while the query text differs                                                                                                                                                         | `configDigest` hashes each field's stored representation; shared vector added (§6.3)                                                                                                                                                                                                                  |
| 126 | Codex (security, [4997702210](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997702210), P1, on 7f50276)                                                                                                            | A `number` field stored as `"1000"` or `"1e3"` keeps the typed binding but changes the URL text                                                                                                                                                              | Already fixed by revision 25 (row 125): `configDigest` hashes the stored representation, so the two spellings digest differently; vector named in AUTH-FR-13                                                                                                                                          |
| 127 | Codex (security, [4997702219](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997702219), P2) and Copilot (security, [4997736200](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997736200)) | Comparing redirect queries as a multiset lets `?tenant=a&tenant=b` → `?tenant=b&tenant=a` change first- or last-value routing                                                                                                                                | Values of each name compared in order; reversed-duplicate redirect case in AUTH-SEC-07 (§6.4, T24) — revision 26                                                                                                                                                                                      |
| 128 | Copilot (security, [4997736164](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997736164))                                                                                                                          | A same-URL 301/302/303 turns a token-bearing `POST` into a body-less `GET`, losing a body-routed tenant selector                                                                                                                                             | `oauth2` hops must keep method and body (only 307/308 for body-bearing requests), else `redirect_method_changed`; 301/302/303 regressions in AUTH-SEC-07 (§6.4, T24, §6.7 refusal set) — revision 26                                                                                                  |
| 129 | Copilot ([4998522937](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4998522937))                                                                                                                                    | AUTH-FR-13 still said `configDigest` binds the typed effective value, contradicting §6.3 revision 25                                                                                                                                                         | AUTH-FR-13 now names the stored representation and the `"1"`/`" 1 "`, `"1000"`/`"1e3"` vectors — revision 26                                                                                                                                                                                          |
| 130 | Copilot (security, PR comment on 3a056fe, HIGH)                                                                                                                                                                                             | A digit-only token inside the expanded decimal of `1e16`, or of the `float64` a literal rounds to, matched neither the literal nor exact-value equality                                                                                                      | Containment checked in the literal, the exact plain expansion and the `float64` plain expansion; expansions past 1 100 digits withheld; `1e16`/`9999999999999999` regressions (§6.5, AUTH-SEC-03) — revision 27                                                                                       |
| 131 | Copilot (security, [5014574424](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r5014574424))                                                                                                                          | §6.1 prerequisite refused every undeclared key, contradicting SEC-FR-11 (#81)                                                                                                                                                                                | Aligned with SEC-FR-11: reserved `config.*`/`__*` keys refused, other undeclared keys ignored and never rendered; stale-key regression; T27 (§6.1) — revision 27                                                                                                                                      |
| 132 | Copilot (security, [5014574331](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r5014574331))                                                                                                                          | AUTH-FR-11 acceptance said undeclared keys fail with `unknown_param`                                                                                                                                                                                         | AUTH-FR-11 now states the SEC-FR-11 contract and tests both the reserved refusal and the ignored stale key — revision 27                                                                                                                                                                              |
| 133 | Copilot (security, [4997736115](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r4997736115))                                                                                                                          | `"1"` and `"1.0"` digest alike as typed values while the URL text differs                                                                                                                                                                                    | Already fixed by revision 25 (row 125): `configDigest` hashes the stored representation; answered in the thread                                                                                                                                                                                       |
| 134 | Owner decision (2026-12-23) and Copilot (security, MEDIUM, PR comment on 418a575)                                                                                                                                                           | R5: a registry editor can reroute the token within the bound API base, relying only on publish review                                                                                                                                                        | Closed: the envelope binds `requestDigest` over every request template, param default and `healthQuery`; a change refuses with `requests_changed` until a connection admin re-enters the secret (§6.3, §7 R5, §14 Q15, AUTH-FR-13) — revision 28                                                      |
| 135 | Copilot (security, MEDIUM, PR comment on 418a575)                                                                                                                                                                                           | Numeric echoes of digit-only secrets stayed unredacted for non-`oauth2` auth types (AUTH-NFR-08 Todo)                                                                                                                                                        | Numeric containment applies to every connection with a digit-only secret or token; AUTH-NFR-08 designed here (§6.5, §14 Q16, AUTH-SEC-03) — revision 28                                                                                                                                               |
| 136 | Copilot (security, MEDIUM, PR comment on b6dea2f, item 1)                                                                                                                                                                                   | The envelope example omitted `requestDigest`, and AUTH-FR-13 still said seven bound values, so an implementation following the declared schema could leave R5 unbound                                                                                        | `requestDigest` added to the envelope example (§6.3); AUTH-FR-13 lists the envelope's ten keys, eight bound values and every refusal (`config_changed`, `requests_changed` included) — revision 29                                                                                                    |
| 137 | Copilot (security, MEDIUM, PR comment on b6dea2f, item 2)                                                                                                                                                                                   | Numeric redaction covered decoded JSON only; SQL returns typed number columns that the frame redactor skips, and the requirements still said numbers are unchanged                                                                                           | Number cells of SQL and HTTP frames checked with the same three-spelling rule and nulled with a notice (§6.5); AUTH-SEC-03 and AUTH-NFR-08 updated, the contradictory wording replaced, a SQL numeric-echo regression added — revision 29                                                             |
| 138 | Codex (security, P2, [5031247407](https://github.com/yesoreyeram/grafana-entire-app/pull/74#discussion_r5031247407), on b6dea2f)                                                                                                            | A published revision that changes only a connection field's type (`string` → `number`) changes the token-bearing request (`typed` sends `1000` instead of `"1000"`) while every digest still matches, bypassing the connection-admin approval that closes R5 | Confirmed on `mvp` (`vars.value` → `typed(inputType(connectionFields…))`). `requestDigest` now also covers every connection field's `type`, `default` and `options`; a type-only publish refuses with `requests_changed` until the secret is re-entered; regression added to AUTH-FR-13 — revision 30 |
| 139 | Copilot (security, MEDIUM, PR comment on 41b0702)                                                                                                                                                                                           | `requestDigest` omitted the `required` flag: a required → optional change of an unset field lets a token-bearing request pass `checkRequiredFields` with every digest unchanged                                                                              | `required` of every param and connection field is in `requestDigest`; Compare marks required → optional security-relevant; regression in AUTH-FR-13 — revision 31                                                                                                                                     |
