# RFC 0009: Credential destination binding for every secret

| Field          | Value                                                                                                                                                                                                                  |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 31)                                                                                                                                                                                                    |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                      |
| Created        | 2026-12-21                                                                                                                                                                                                             |
| Area           | security, auth, http, sql, ui                                                                                                                                                                                          |
| Requirements   | [auth-and-secrets.md](../requirements/auth-and-secrets.md) `AUTH-BIND-01`…`AUTH-BIND-12`, all `Proposed (RFC 0009)`                                                                                                    |
| Related        | AUTH-FR-03, AUTH-FR-04, AUTH-NFR-01, AUTH-NFR-02, AUTH-NFR-07, SEC-FR-01, SEC-FR-02, SEC-FR-07, SEC-FR-09, REG-FR-04, SQL-FR-02; RFC 0001 (#61) §5.2, RFC 0002 (#62) §4.6, RFC 0004 (#69) §6.8, RFC 0008 (#74, merged) |
| Backlog        | `RFC backlog` epic (#70), item "Credential destination binding for every secret", deferred by RFC 0008 (#74, merged) §7 R1 and §14 Q5                                                                                  |
| Decision owner | Repository owner                                                                                                                                                                                                       |

## 1. Summary

A connection's stored credentials (Basic password, bearer token, API key, `secret` connection fields,
SQL password) are sent to **whatever destination the connection's settings and the manifest name at
the moment of the request**. Two kinds of people who never saw the secret can change that destination:

1. A **datasource writer** (anyone with `datasources:write` on the connection, for example through a
   team's "Edit" permission) can change the base URL of an `input`-URL connection, the tenant field of
   a `template` URL, the SQL host or port, or turn TLS verification off, and the next query sends the
   stored secret there. Grafana never shows them the secret, yet the plugin hands it to a host they
   chose.
2. A **manifest publisher** can change a `static` or `template` base URL, move an API key from a header
   to the query string, or move a `secret` field from a header into a query value, and every connection
   that follows the manifest sends its secret to the new place on its next query. `Compare` doesn't even
   mark a changed static URL as breaking (`pkg/manifest/compare.go:157-172`).

RFC 0008 (#74) closes this for one credential, the OAuth2 client secret, by storing it in a
`secureJsonData` **envelope** together with the destination it was entered for. This RFC applies the
same idea to **every** credential:

- Each credential is stored under a new key (`bound.password`, `bound.token`, `bound.apiKey`,
  `bound.config.<key>`) as a **bound secret**: one value holding the secret and the **destination**
  (canonical API base with path prefix, or SQL driver, host and port), the **transport** (TLS
  verification, server name, CA digest, or SQL TLS mode) and the **positions** (Authorization header,
  API key header or query name, the request positions a `secret` field is used in) it was entered for
  (§6.1).
- `LoadPluginSettings` parses them into an opaque type with no plain-string accessor, so no code path can
  send a credential without going through the one check (§6.3). The backend sends a bound secret only
  when the request matches all three, and never follows a redirect with it (revision 30); otherwise the
  query fails **before any network call** with a value-free, actionable error (§6.4, §6.5).
- Because Grafana replaces a `secureJsonData` key whole and never returns it, **nobody can change a
  binding without re-entering the secret** (phase 0 gate a). Raw, unbound secrets are refused (fail
  closed), never used as before (§6.7).

**Expected value.** Credential owners (connection admins) get a guarantee they don't have today in
Entire or in Grafana generally: _the secret I typed goes only where I saw it go_. It removes the
residual risk RFC 0008 §7 R1 and RFC 0002 §4.6 had to accept, narrows what RFC 0004's publisher role
can do with credentials it never saw, and makes delegated datasource editing (Grafana team
permissions) safe for Entire connections. Platform teams gain an auditable rule. We'll know it works
when the negative tests in §9 (changed input URL, changed tenant field, static URL moved by a publish,
API key or secret field moved to the query, TLS verification turned off, SQL host changed, same-origin
redirect outside the path prefix, raw provisioned secret) all fail closed with no request reaching the
trap servers, and the e2e flow (enter secret, change URL, see the warning, restore or re-enter) passes.

## 2. Glossary

| Term             | Meaning                                                                                                                                                                                                                                                                                                                                                                                     |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Credential       | A secret the runtime sends upstream: the Basic password, bearer token, API key, a `secret` connection field, the SQL password, and the TLS client key (presented, not sent; bound as `bound.tlsClientKey`, §6.4). Not the CA or the public client certificate (bound by digest, §6.1).                                                                                                      |
| Bound secret     | A credential stored under a `bound.*` key as a JSON envelope with an exact key set per kind (HTTP, SQL, OAuth2; §6.1 lists them and shows complete examples).                                                                                                                                                                                                                               |
| Destination      | HTTP: `apiBase`, the canonical API base (scheme, host, port, path prefix). SQL: `sqlTarget`, `<driver>://<host>:<port>`.                                                                                                                                                                                                                                                                    |
| Transport        | HTTP: `tlsSkipVerify`, `serverName` and `caDigest` **as the SDK resolves them**. SQL: `tlsMode` and `caDigest`.                                                                                                                                                                                                                                                                             |
| Position         | Where a credential goes in a request: `authorization`, `header:<name>`, `query:<name>`, `body`, `sql`, `sql-login`, and the reserved `tls-client-auth` for the TLS client key (§6.4).                                                                                                                                                                                                       |
| Used set         | The (key, position) pairs a request actually read through the bound-secret accessor, kept in the request's context (§6.3).                                                                                                                                                                                                                                                                  |
| Canonical URL    | The URL form defined by RFC 0008 §6.3 (lower-case scheme and host, IDNA A-label, default port removed, no user info or fragment; RFC 0008's "bound value" mode also drops the query, but credential envelopes keep the base-URL query canonicalised in `apiBase` (§6.1), and "actual destination" mode keeps the request query (§6.4); path checked, not normalised), in Go and TypeScript. |
| Connection admin | Someone who enters the connection's secrets. Grafana can't tell them apart from any other datasource writer; the envelope is what makes the difference.                                                                                                                                                                                                                                     |

## 3. Motivation

### 3.1 How a credential reaches the network today

Secret values reach a request through at least six readers, none of which knows where the secret may go:

- `LoadPluginSettings` (`pkg/models/settings.go:59-72`) reads `password`, `token`, `apiKey` and every
  `config.<key>` raw from `DecryptedSecureJSONData` into plain string fields.
- `vars.lookup` (`pkg/plugin/runtime.go:41-44`) renders `${config.<secret>}` into headers, query values,
  the path and even a `template` base URL (`pkg/plugin/urlbuild.go:27-30`).
- `vars.value` → `configValue` puts secret fields into JSON bodies (`runtime.go:78-79`); `sqlValue`
  binds them as SQL parameters (`pkg/plugin/sql.go:147-161`).
- `setAuth` (`runtime.go:261-272`) adds Basic, Bearer or the API key header to whatever request was
  built; `requestURL` (`runtime.go:220-222`) puts a query-string API key into the URL.
- `sqlconn.FromSettings` copies the password into the endpoint (`pkg/sqlconn/endpoint.go:106`), which
  dials `jsonData.host`/`port`; `tlsMode: disable` (`endpoint.go:29`) sends it unencrypted.
- `redirectPolicy` (`pkg/plugin/redirect.go:33-35`) keeps credentials on any **same-origin** redirect,
  whatever the path, and checks only the URL and headers of cross-origin hops, not a re-sent body.

### 3.2 Who can move it

| Actor                                                     | Can change                                                                                                                | Today's result                                                         |
| --------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------- |
| Datasource writer without the secret                      | `input` URL, `template` fields (tenant, region), SQL host/port/TLS mode, `tlsSkipVerify`, `serverName`, the CA, auth type | Next query sends the stored secret to the new host or in clear text.   |
| Manifest publisher (RFC 0004 `manifests:publish`)         | `static`/`template` base URL, `auth.apiKey.in`/`name`, SQL `driver`, the request positions that use a `secret` field      | Every following connection sends its secret to the new place.          |
| Draft runner (RFC 0004 `drafts:run` plus datasource edit) | Same as publisher, for one run                                                                                            | RFC 0004 §6.8 gates it on `datasources:write`, which row 1 has anyway. |

Grafana's built-in datasources share row 1: changing a Prometheus URL also redirects its stored Basic
password. That is why RFC 0002 §4.6 wrote "exactly as that caller can for any Grafana datasource
today" and accepted it. Entire is different in two ways that justify doing better: its connections
are **generic** (one plugin talks to any API, so "a writer pointed it somewhere else" is a normal edit,
not an exotic one), and its manifests are **live** (a publisher who never saw a secret moves it for
every connection at once).

### 3.3 Why now

RFC 0008 introduces the envelope, the canonical URL renderer and the editor flow for OAuth2. Doing the
other credentials now reuses all three while they're being built, before the plugin's first release
fixes a raw-secret storage format that would later need a migration. The plugin is pre-release
(RFC 0008 §12), so refusing unbound secrets costs a re-entry, not an outage for users.

## 4. Goals and non-goals

**Goals**

- G1. A credential is sent only to the destination, over the transport and in the positions the person
  who entered it saw.
- G2. Changing any of the three requires re-entering the secret; nothing else (settings edit, API
  write, publish, draft) can.
- G3. One envelope schema, one reason vocabulary and one canonical URL renderer shared with RFC 0008.
- G4. Clear, value-free errors and editor warnings that say what changed and offer to restore it.
- G5. Provisioning stays possible (a generator writes envelopes).

**Non-goals**

- Protecting a secret from someone who can **replace** it: they send their own secret, which is not a
  leak.
- Keeping the TLS **client key** away from a destination: it is never sent, only used to prove the
  certificate in the handshake. What a moved destination would get is that proof, an authenticated
  identity, so the key **is** a bound credential (`bound.tlsClientKey`, revision 27; §6.4) and the
  certificate presented is bound by `clientCertDigest` (revision 21), because a gateway can route
  tenants by it.
- TLS client certificates on `oauth2` connections: refused, as RFC 0008 decides (`oauth2_client_cert`,
  revision 28; §6.1), so OAuth2 and client-certificate binding never compose in this RFC.
- Echo endpoints on the bound API (a path that reflects headers). Responses are redacted
  (AUTH-NFR-07, done in #65); RFC 0004 §6.8 covers changed drafts.
- Binding `database` or `username` for SQL: they don't change which server receives the password
  (§14 Q2). The HTTP Basic username **is** bound (`basicUser`, revision 21): a gateway can route by it.
- The secure SOCKS proxy's own configuration (server admin). Whether a connection **uses** it is per
  connection and is bound (`proxy`, §6.1).
- OAuth2's own envelope (RFC 0008 owns `oauth2Client`).
- A connections-list badge. `GET /api/datasources` doesn't return `secureJsonFields`
  (`src/shared/registry.ts:212-216`), so a list can't tell unbound or moved credentials apart without one
  request per connection; the editor and Save & test are where the state is shown (§8).

## 5. Use cases

- **U1. Delegated editing.** A platform team gives an app team "Edit" on the `billing-api` connection
  so they can tune timeouts. Someone changes the URL to `https://collector.example.net`. Save & test
  says "Password can't be sent: the connection's address changed since it was entered." No request
  leaves Grafana. The connection admin opens the editor, sees "Password was entered for
  api.billing.example.com/v2" and clicks **Restore address**.
- **U2. Static URL moved by a publish.** A publisher changes a SaaS manifest's static URL host. The
  publish dialog lists it as breaking: "Base URL changed: connections with saved credentials stop until
  their credentials are re-entered."
- **U3. API key moved to the query string.** A publisher changes `auth.apiKey.in` to `query`. Connections
  refuse (`credential_position_changed`) instead of writing the key into upstream access logs.
- **U4. Secret field moved.** A publisher moves `${config.signingKey}` from the `X-Signature` header into
  a query value. Connections refuse the same way; the publish dialog marked the change breaking.
- **U5. TLS downgrade.** A writer sets `tlsMode: disable` on a PostgreSQL connection. The password is
  not sent; the error says TLS changed since it was entered.
- **U6. Same-origin tenant hop.** A gateway at `gw.example.com/tenant-a/` redirects to `/tenant-b/`. The
  redirect is refused for a request that carries a bound credential.
- **U7. Provisioning.** An admin's provisioning file is generated by `scripts/provisioning.mjs`, which
  writes envelopes; a hand-written raw value fails Save & test with the expected JSON shape.

## 6. Proposal

### 6.1 The bound secret (AUTH-BIND-01)

**New keys.** Credentials move to new `secureJsonData` keys: `bound.password`, `bound.token`,
`bound.apiKey` and `bound.config.<key>` (RFC 0001's per-service form is `services.<svc>.bound.<…>`).
Old keys (`password`, `token`, `apiKey`, `config.<key>`, `tlsClientKey`) are **never sent**; they're still loaded for
redaction only, and Save & test names them as unbound (§6.7). New key names mean an older or
rolled-back build never reads an envelope as a raw secret and sends the JSON, secret included, without
a check (§14 Q5). Old keys that are still **stored** are a different matter: an older build would send
them, unchecked, to whatever the settings now name. They are therefore removed, not kept: the editor
resets **every** old key on its first save of a connection, and the upgrade ships a purge tool that
resets them on all Entire connections (§6.7). Rollback is supported only after the purge (§12).

**Envelope.** The same schema and field names as RFC 0008's `oauth2Client` (§6.3 there), minus the
OAuth2-only fields:

Complete, valid examples (every required key present; shown unsorted for reading, stored JCS-sorted).
HTTP credential:

```json
{
  "v": 1,
  "secret": "s3cr3t",
  "apiBase": "https://api.billing.example.com/v2",
  "configDigest": "sha256:…",
  "templatesDigest": "sha256:…",
  "caDigest": "none",
  "clientCertDigest": "none",
  "tlsSkipVerify": false,
  "serverName": "",
  "authType": "bearer",
  "basicUser": "",
  "positions": ["authorization"],
  "proxy": false,
  "setId": "b64url:…"
}
```

SQL credential:

```json
{
  "v": 1,
  "secret": "s3cr3t",
  "sqlTarget": "postgres://db.internal:5432",
  "configDigest": "sha256:…",
  "templatesDigest": "sha256:…",
  "caDigest": "none",
  "clientCertDigest": "none",
  "tlsMode": "verify-full",
  "positions": ["sql-login"],
  "proxy": false,
  "setId": "b64url:…"
}
```

Both are parser test vectors (with the `…` placeholders replaced by real digests). The `oauth2Client`
example is RFC 0008's, with this RFC's amendments (§6.9).

**Required key sets** (exactly these, no more, no fewer). `LoadPluginSettings` has no manifest (the
manifest is resolved per run, `pkg/plugin/datasource.go:108-118`), so the parser picks the set from the
envelope alone: the key name (`oauth2Client` or `bound.*`) and, for `bound.*`, which of the mutually
exclusive destination keys is present (`apiBase` → HTTP, `sqlTarget` → SQL; both or neither is invalid).
Whether that kind fits the manifest **actually run** is checked later, in the preflight and at the send
site, and a mismatch is refused there (`credential_kind_changed`), so a temporary kind change that is
reverted needs no settings reload:

| Envelope                                    | Keys                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| ------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| HTTP credential (`bound.*` on an http kind) | `v`, `secret`, `apiBase`, `configDigest`, `templatesDigest`, `caDigest`, `clientCertDigest`, `tlsSkipVerify`, `serverName`, `authType`, `basicUser`, `positions`, `proxy`, `setId`                                                                                                                                                                                                                                                                                                             |
| SQL credential (`bound.*` on a sql kind)    | `v`, `secret`, `sqlTarget`, `configDigest`, `templatesDigest`, `caDigest`, `clientCertDigest`, `tlsMode`, `positions`, `proxy`, `setId`                                                                                                                                                                                                                                                                                                                                                        |
| OAuth2 client (`oauth2Client`, RFC 0008)    | RFC 0008 §6.3's set (`v`, `secret`, `manifest`, `tokenUrl`, `apiBase`, `clientId`, `configDigest`, `caDigest`, `authDigest`, `requestDigest`, kept with RFC 0008's preimage and `requests_changed` check (revision 30); `manifest` keeps RFC 0008's manifest-reference and revision-pin check) **plus `proxy` and `templatesDigest`** (the amendments of §6.9); no `setId` and no `clientCertDigest`, because an `oauth2` connection has no other credential and no client certificate (below) |

- `apiBase`: the canonical **rendered** base URL (RFC 0008 §6.3 renderer), so non-secret `template`
  fields such as a tenant are included. A base URL can't contain a secret (§6.2). **A base-URL query is
  kept, not dropped**: base URLs may carry routing parameters today (`?tenant=a` is kept by
  `joinPath`, `pkg/plugin/urlbuild_test.go:53`), so for credential envelopes the bound value includes
  the base URL's query, canonicalised (keys sorted, each value percent-encoded once, upper-case hex), and
  a changed tenant in the base-URL query is a changed `apiBase`.
- `configDigest`: RFC 0008's digest (§6.3 there), the same bytes: SHA-256 over the JCS form of a list,
  in manifest order, with one entry per **declared connection field** (revision 23):
  `{key, type, stored, default}`. `type` is the effective declared type (`string` when none is
  declared, as `typeOrString` in `pkg/manifest/compare.go`). `stored` is the **stored representation**
  (revision 22): the JSON value exactly as held in `jsonData.config` (type and characters, strings
  untrimmed), never a value normalised by `typed` (`runtime.go:100-108` trims numeric text, so `"1"` and
  `" 1 "` would digest alike while `lookup`/`addQueryValue` send different query text); the member is
  omitted when the key is absent, so absent, `null` and `""` digest differently. `default` is the
  manifest's declared default as JSON, or `null`, and is **always** included, not only when the key is
  absent: `configValue` (`pkg/plugin/connfields.go:30-37`) falls back to `FieldDefault` whenever the
  stored value stringifies to `""` (an explicit `""`, `null` or empty list too), so a publisher who
  changed only the default would otherwise move an `X-Tenant: ${config.tenant}` request with every
  digest unchanged. `type` is included because `value` renders through `typed(inputType(…))`
  (`runtime.go:71`): a `string` → `number` change alters JSON bodies with the stored value unchanged.
  `secret` fields contribute `{key, type}` only (their values are bound by `setId`), so a field that
  becomes or stops being `secret` changes the digest too. Every sending path (`lookup`, `value`,
  `addQueryValue`, `renderBody`, `sqlValue`) is a function of these inputs, so any change in what is
  sent changes the digest; RFC 0008 adopts the same preimage (§6.9). It binds tenants routed through **request**
  templates (`request.query`, headers, bodies built from `${config.tenant}`), which `apiBase` can't see;
  changing any non-secret connection field therefore needs the credentials re-entered (§14 Q10).
- `setId`: a 128-bit random value (base64url) the editor generates for **one credential set** and writes
  into every `bound.*` envelope of the connection in the same save. `configDigest` can't cover `secret`
  fields (it would need their values), so a secret can itself route: a gateway that picks the tenant from
  `X-Tenant-Key: ${config.tenantKey}` would let a datasource writer replace only that one envelope and
  send the retained bearer token to their own tenant. The runtime therefore requires **every credential
  a request uses** (its used set, §6.3) to carry the same `setId`, else `credential_set_mismatch` before
  any network call or dial. A writer can't read the existing `setId` (it lives only inside write-only
  envelopes) or guess it, so replacing one secret means re-entering all of the connection's credentials
  together, which the editor enforces: entering any secret on a connection with other stored
  credentials asks for all of them in the same save and gives every envelope a new `setId`. A regression
  test replaces only the tenant secret and asserts the token is refused. **OAuth2 has no mixed set**
  (revision 21): this RFC keeps RFC 0008's rule that an `oauth2` manifest may not declare `secret`
  connection fields (`oauth2_secret_field`, RFC 0008 §6.3), so `oauth2Client` is the connection's only
  credential, carries no `setId`, and its access tokens are never combined with another stored secret.
  A test asserts that an `oauth2` manifest with a `secret` field fails publish and the runtime check.
  **OAuth2 has no client certificate either** (revision 28): this RFC adopts RFC 0008's refusal of any
  TLS client certificate on `oauth2` connections (`oauth2_client_cert`, before any token or API
  request), and extends what counts as configured to `jsonData.tlsAuth`, a stored `tlsClientCert`, a
  raw `tlsClientKey` or a `bound.tlsClientKey`. So an `oauth2` connection never holds a
  `bound.tlsClientKey`, `oauth2Client` needs neither `setId` nor `clientCertDigest`, and the HTTP
  envelope's `authType` never takes the value `oauth2`: any `bound.*` envelope stored on an `oauth2`
  connection is refused in the preflight and at the send site (`auth_type_changed`). Binding a client
  certificate for OAuth2 is left to the `RFC backlog`. Tests: an `oauth2` connection with each of the
  four configured forms fails Save & test and every query with `oauth2_client_cert` and no request
  reaching the trap token or API server; an `oauth2` connection with a stored `bound.token` fails with
  `auth_type_changed`.
- `templatesDigest`: SHA-256 (JCS) over **every request template that uses this credential** in the
  published manifest when it is entered, in query order: method, path, query and header templates, body,
  SQL statement and the health request, plus every request of the same queries that **could** carry a
  secret of the set, **and the definition of every query parameter those queries declare** (`key`,
  `type`, `default`, `required`, options; revision 21). Parameter definitions are rendering inputs: a
  caller that omits a parameter gets its `default` (`pkg/plugin/datasource.go:226-234`), so a publisher
  who changes only the default behind `X-Tenant: ${tenant}` would otherwise redirect the credential with
  every template unchanged. The runtime recomputes it from the manifest actually run and refuses a mismatch
  (`request_changed`). This binds routing a publisher controls: replacing `X-Tenant-Key:
${config.tenantKey}` with a literal tenant removes the routing secret from the used set, but changes the
  template, so the retained token is refused before any upstream call. The same holds for OAuth2: `oauth2Client`
  carries `templatesDigest` too, checked before any access token (cached or fresh) is sent, with the same
  routing-reference-to-literal test (the reference here is a non-secret field such as `${config.tenant}`,
  since `oauth2` manifests have no secret fields). Cost: any change to a request that uses a credential,
  or to a parameter definition of such a query, needs the credentials re-entered; `Compare` marks it
  breaking (§6.8). This settles
  §14 Q12 the strict way.
- `sqlTarget`: the driver, the lower-case IDNA host and the **effective** port: the connection's port,
  or when it is empty the TLS-aware default `FromSettings` dials, `DefaultPort(driver, tlsMode != "disable")`
  in Go (`pkg/sqlconn/endpoint.go`) and `defaultSqlPort(driver, tlsMode)` in TypeScript
  (`src/shared/manifest.ts`), never the plain `defaultPorts` table (revision 29). So a ClickHouse
  connection with no port binds `clickhouse://host:9440` under `require`, `verify-ca` and `verify-full`,
  and `clickhouse://host:9000` under `disable`, exactly what the driver connects to; switching `tlsMode`
  on a port-less ClickHouse connection changes `sqlTarget` and needs the password re-entered, like any
  other target change. Shared Go/TS fixtures cover ClickHouse with an omitted port under each TLS mode,
  an explicit port, and the other drivers (whose TLS and plain defaults are the same port).
- **Transport as the SDK resolves it.** `caDigest` is `sha256:` plus lower-case hex of the CA PEM the
  client actually trusts, so `none` unless `jsonData.tlsAuthWithCACert` is set (HTTP) or the SQL TLS
  settings use a custom CA; `tlsSkipVerify` and `serverName` are the values `HTTPClientOptions` puts
  into `opts.TLS` (`pkg/plugin/httpclient.go:44`). The backend compares the resolved options, not the
  raw keys.
- `clientCertDigest`: `none` unless the resolved transport presents a TLS client certificate (HTTP
  `jsonData.tlsAuth` with `tlsClientCert`; the SQL client certificate, `pkg/sqlconn/tls.go:41`), then
  `sha256:` plus lower-case hex of the certificate PEM (the public certificate, never the key). A gateway
  can route tenants by the certificate it is shown, so a writer who replaces only the certificate and key
  (separate `secureJsonData` keys) would otherwise send the retained token to their own tenant at an
  unchanged address (`tls_changed`).
- `basicUser` (HTTP only): the effective Basic username (`jsonData.username`, read at
  `pkg/plugin/runtime.go:264`) when the auth type is `basic`, else `""`. It isn't a connection field, so
  `configDigest` doesn't cover it, and a gateway can route by it; a change is `config_changed`.
- `authType` (HTTP only, revision 25): the effective auth type (`jsonData.authType` as `setAuth` reads
  it: `none`, `basic`, `bearer`, `apiKey`) when the credential was entered, in **every** HTTP envelope of
  the set, `secret` fields included. A datasource writer can change `jsonData.authType` without any
  secret (`AllowsAuth` permits `none`, `pkg/manifest/auth_rules.go`); switching `bearer` to `none` would
  drop the `Authorization` header while a retained `secret` field is still sent, and a gateway that picks
  the tenant from `Authorization` could then route that field to another tenant. The runtime compares
  the effective auth type with every used envelope's `authType` before any network call and refuses a
  mismatch (`auth_type_changed`), so changing the auth type needs every credential re-entered (the
  editor already asks for the whole set, `setId`). Regression: an API update switching `bearer` to
  `none` on a connection with a bound `secret` field is refused with nothing reaching the trap server.
- `proxy`: whether the connection uses Grafana's secure SOCKS proxy (`jsonData.enableSecureSocksProxy`,
  which a datasource writer can change per connection). Through the proxy the destination resolves on
  another network and only the hostname check applies (`httpclient.go` comment above `clientOptions`),
  so switching it changes where an unchanged name leads; a change is refused (`proxy_changed`).
- `positions`: the sorted list of positions this credential may fill. Header names are always
  lower-case. `["authorization"]` for Basic and Bearer; `["header:<name>"]` or `["query:<name>"]` for the
  API key, from the manifest's `auth.apiKey`; `["sql-login"]` for the SQL password (the driver's login
  handshake); `["tls-client-auth"]`, reserved, for the TLS client key (§6.4); for a `secret` field, every position the **published** manifest uses it in when the
  secret is entered (`header:<name>`, `query:<name>`, `body`, `sql`), computed by one shared function
  `secretPositions(manifest, key)` in Go (`pkg/manifest`) and TypeScript (`src/shared`) with shared
  fixtures. Once RFC 0008's declared `placement` lands, `secretPositions` returns the declared placement
  instead (phase 3); the envelope field doesn't change.
- **Strict parsing** (`models.ParseBoundSecret`): exact key case, no duplicate or unknown keys, the
  input must already be RFC 8785 (JCS) canonical, at most 8 KiB, `v: 1`, every field present. Errors
  are fixed, value-free strings ("not a bound secret"), never a `json.SyntaxError` that quotes a byte of
  the input. The editor and the generator write JCS.
- **One parser, three key sets.** RFC 0008's `oauth2Client` uses the same strict parser with its own key
  set (above) and its stricter transport rule (it refuses `serverName`, `http` and skip-verify outright
  instead of binding them, §6.9). JCS input is required for all three; RFC 0008 shows its example in
  non-JCS order, so its amendment (§6.9) makes the editor and helper write JCS. Nothing has shipped, so no
  stored envelope needs migrating; the documented examples become parser test vectors either way. One
  parser, one fuzz target, one redaction rule.

### 6.2 Secrets never in a base URL or path (AUTH-BIND-02)

A `secret` field referenced in `url.value` or in a request `path` is **refused** at publish (Go and
TypeScript validators) and at run time, in phase 1 of this RFC whether or not RFC 0008 has landed (the
rule is RFC 0008's §6.1 "never allowed" positions; whichever RFC lands first builds it). Otherwise
`apiBase` would contain the secret, a publisher could set `https://${config.token}.evil.example` and an
admin re-entering the secret would bind it there, and the secret would reach DNS (RFC 0008 §3.1). The
bundled `httpbin` sample that puts `basicPassword` in a path (`src/samples/httpbin.manifest.json:43`) is
changed as RFC 0008 describes.

### 6.3 One door for every credential (AUTH-BIND-02, AUTH-BIND-11, AUTH-BIND-12)

- `LoadPluginSettings` parses each `bound.*` key into a `models.BoundSecret` value and **removes** the
  plain `Password`, `Token`, `APIKey`, `SecretConfig` and `TLSClientKey` string fields, so every existing reader
  (`runtime.go:42,223,264-269`, `sql.go:160`, `endpoint.go:106`, `redact.go:33,45-48`, `sqlconn/tls.go:41`) fails to compile
  until it is rewritten. `BoundSecret` has a **closed interface**, the only operations on a stored
  credential:
  - `Use(ctx, position) (string, error)`: returns the value for sending, records (key, position) in the
    request's **used set** (a value in the request context) and fails if the position isn't in
    `positions`;
  - `Present() bool`: whether a valid envelope is stored, for required-field checks
    (`checkRequiredFields`, `pkg/plugin/required.go:13`), recording nothing;
  - `Binding() Binding`: the non-secret bound values, for the checks and `credential-status`.

  Redaction doesn't read values either: `models.Settings.Redactor()` returns a redactor built inside
  `pkg/models` from every envelope's secret, raw envelope string and old raw key; and
  `ContainsCredential(s string) bool` serves error and log guards (no redirect guard is left, revision 31). Nothing else returns a value.

- Every reader calls `Use`: `setAuth`, `requestURL`'s API key, `vars.lookup` (header and query
  rendering), `configValue` (bodies), `sqlValue` (SQL parameters), `sqlconn.FromSettings`, and the
  TLS client builders (`clientOptions`, `verifyFullConfig`) for `bound.tlsClientKey` (§6.4).
- A lint test (like RFC 0008's T16) fails CI if code outside `pkg/models` reads
  `DecryptedSecureJSONData`, or if `BoundSecret`'s method set differs from the closed interface above
  (`Use` is the one method returning a value, and only `pkg/plugin` and `pkg/sqlconn` may call it).
- `secrets()` (`redact.go:29`) becomes a call to the model-owned redactor; Basic redaction uses the
  parsed secret inside it.

### 6.4 HTTP check at the send site (AUTH-BIND-02, AUTH-BIND-03, AUTH-BIND-04)

`checkBinding(req)` runs at the **only** HTTP send site, `doJSON` (`pkg/plugin/response.go:41`), which
queries and the health check (`datasource.go:318`) both use, immediately before `client.Do`. For every
credential in the request's used set:

1. **Configured base, exactly.** The currently rendered base URL, canonicalised as above, must **equal**
   `apiBase` (origin, path and base query), and the current `configDigest` and `templatesDigest`
   (recomputed from the manifest actually run) must equal the envelope's, else `api_address_changed`,
   `config_changed` or `request_changed`. Equality, not a prefix: a base changed from `/api` to
   `/api/other` stops the credential even though its requests would still start with `/api`.
2. **Each request within it.** The request's URL must have `apiBase`'s origin, its path must start with
   `apiBase`'s path at a `/` boundary, and for every key in the base-URL query the request's **complete ordered list of values** for that key
   must equal the bound list exactly (no added, removed or reordered values: `?tenant=a&tenant=b` fails a
   `?tenant=a` binding, because gateways differ on which repeated value wins; the builder supports
   repeated values, `pkg/plugin/runtime.go:232-240`), on the first request and every hop, else
   `api_address_changed`. This applies to every source of a query value on the **first** request too:
   a caller-supplied parameter (`qm.Params`) or connection field rendered by `request.query` into a
   bound base-query key fails before any request (revision 23, first-hop trap test). Values a caller
   picks for keys the base URL doesn't bind are request content within the bound destination
   (§14 Q13, R7). An https→http change is a different origin. No redirect hop is followed on a
   credential-bearing request (revision 30, "Redirects" below), so a connection-derived `?tenant=a`
   can't be swapped for `?tenant=b` by a same-prefix redirect. **Path rule for credential-bearing
   requests:** within the prefix, the path must equal the bound path byte for byte; after it, a
   dot-segment in any spelling (`.`, `..`, `%2e`, `%2E`, `%252e`, mixed) is refused, while encoded
   separators (`%2F`, `%5C`) are **allowed**, because today a parameter value `a/b` is sent as one
   segment `a%2Fb` (`pkg/plugin/urlbuild_test.go:55`) and decoding it can only go deeper, never above the
   prefix. RFC 0008's stricter "refuse encoded separators everywhere" stays for `oauth2` connections;
   applying it here would break existing requests for no gain.
3. **Transport and identity.** The resolved `tlsSkipVerify`, `serverName`, CA digest, client-certificate
   digest and `proxy` must equal the envelope's, else `tls_changed` (skip-verify, server name, client
   certificate), `ca_changed` or `proxy_changed`; the effective Basic username must equal `basicUser`,
   else `config_changed`; the effective auth type must equal `authType`, else `auth_type_changed`
   (revision 25).
4. Positions were already enforced by `Use` (`credential_position_changed`).

Both destination and positions come from the **manifest object passed to `buildRequest`**, the draft
included, never from the published revision, so a draft that moves the API key to the query is refused
too. Failures are **downstream** errors (REL-FR-01) with status 400, raised before any DNS lookup or
dial. An unparseable `bound.*` value or a credential the auth type needs with only an old raw key is
`credential_unbound`.

**Redirects: none for a credential-bearing request** (revision 30). `redirectPolicy` is set once per
client (`datasource.go:94`), so it reads the used set from the redirected request's context (Go copies
the context to each hop). When the set is non-empty, **every** redirect hop is refused before it is sent
(`credential_redirect`), same origin and same prefix included: `CheckRedirect` returns the error, so Go
issues no follow-up request and the credential never leaves the first request. This replaces revisions
12–29's in-prefix redirect rules (complete-query check, decoding guard, `Referer` removal, `307`/`308`
body rule), which kept drawing findings in one area (rows 33, 60, 67, 82, 109): a followed hop can also
change the method and drop the body that carried a tenant (Codex 5039411204), with every digest
unchanged. Refusing is what RFC 0008 §14 Q14 already decided for short-secret connections. **OAuth2 too**
(revision 31): an `oauth2` connection's API request carrying an access token gets the same refusal,
amending RFC 0008's in-prefix redirect rule (§6.9), because a same-prefix hop can switch the tenant path. Following
in-prefix redirects for bound credentials, with a method- and body-preservation check, is a line item in
the `RFC backlog` (#70). The upstream's `Location` is never echoed in the error. Tests: a `301`, `302`,
`303`, `307` and `308`, same origin and same prefix, on a GET with an API key in the query and on a
bearer-authenticated POST whose body routes by `${config.tenant}`, each refused with the trap target
reached zero times; and on an `oauth2` connection bound to `https://gw.example.com/api/`, a same-origin
redirect from `/api/tenant-a/data` to `/api/tenant-b/data` is refused (`credential_redirect`) and the
`/api/tenant-b` handler receives no request and no token.

Today's cross-origin stripping (`redirect.go:36-41`) stays as a second layer, and requests with an empty
used set behave as today.

**Client certificate key is a credential** (revision 27, completed in revision 28). A request that uses
no secret could otherwise have an empty used set while the transport still presents the connection's TLS
client certificate, so a datasource writer could retarget it (base URL, host field) and authenticate as
the owner's identity to any host that trusts that certificate. The client key is therefore stored as
**`bound.tlsClientKey`**, an HTTP or SQL envelope of its kind (the same exact key set, §6.1) whose
`secret` is the PEM key, with the same destination, transport (its `clientCertDigest` is the digest of
the certificate it pairs with), `authType`, `basicUser` and `setId` as the other envelopes of the set:

- **Position.** `tls-client-auth` is a reserved position: the key envelope's `positions` is exactly
  `["tls-client-auth"]`, `secretPositions` never returns it, and `Use` refuses it for any other key and
  any other position for this key (`credential_position_changed`). Parser and exact-key-set fixtures
  include a key envelope of each kind.
- **Building the TLS client.** `clientOptions` (`pkg/plugin/httpclient.go`) overwrites the SDK's
  `opts.TLS` client certificate and key: the key comes only from `Use(ctx, "tls-client-auth")` on
  `bound.tlsClientKey`, after the same binding check against the instance's settings, and with no valid
  envelope the client gets no key (the SDK's own read of `secureJsonData.tlsClientKey` is discarded,
  phase 0 gate d). SQL does the same in `verifyFullConfig` (`pkg/sqlconn/tls.go`), which today reads
  `TLSClientKey`; that plain field is removed with the others (§6.3).
- **Every request.** Whenever the resolved transport presents a client certificate (HTTP
  `jsonData.tlsAuth`; a SQL client certificate), `buildRequest` and each SQL query call
  `Use(ctx, "tls-client-auth")` on `bound.tlsClientKey` (the value is not used there), so the key is in
  every request's used set: the first-hop check (rule 2), every redirect rule above, the per-query and
  per-dial SQL checks (§6.5) and the Save & test preflight apply even when no other secret is used. A
  configured certificate without a valid key envelope is `credential_unbound`; a key envelope whose
  `clientCertDigest` no longer matches the configured certificate (replaced or switched off) is
  `tls_changed`.
- **Old key.** A raw `secureJsonData.tlsClientKey` is an old raw key like `password`: never read,
  redacted, refusing the connection while stored (`legacy_credentials_present`), reset by the editor on
  save and by the purge (§6.7).
- **OAuth2.** `oauth2` connections refuse any client certificate (§6.1, RFC 0008 `oauth2_client_cert`).

Tests: a certificate-only HTTP connection whose base URL a writer changes to a trap host, and a SQL one
whose host is changed, fail (`api_address_changed`, `sql_target_changed`) before any dial; a redirect to
the trap host is refused; a key envelope with any position other than `tls-client-auth`, or a
`bound.token` used at `tls-client-auth`, is refused; a connection with only a raw `tlsClientKey`
presents no certificate and fails with `legacy_credentials_present`.

**Save & test preflight** (AUTH-BIND-01). `CheckHealth` returns success without any request when the
manifest declares no health request (`pkg/plugin/datasource.go:310-314`), and a health request can omit
`secret` fields queries use. Before any health result or network call, Save & test therefore runs a
**binding preflight**, which separates absent from stored credentials: every **stored** `bound.*`
envelope (the active auth type's credential and any `secret` field) must parse and match the current
`apiBase`, `configDigest`, `templatesDigest`, transport (client certificate included), the current
effective `authType`, `basicUser` and positions, and **all stored envelopes must
share one `setId`** (a partial API update fails here even when the health request doesn't use the
replaced secret, and when there is no health request; both tested); a **missing** envelope fails only for the active auth
type's credential, a `required` secret field, or a field the health request uses. An optional secret
field that was never set stays allowed, as `checkRequiredFields` allows it today
(`pkg/plugin/required.go`); a query that later needs it fails then with `credential_unbound`. Otherwise
Save & test fails with the value-free reason. Tests cover a manifest without a health request, a health
request that doesn't use a moved secret field, an unset optional secret used only by another query
(passes), and an auth-type change (`bearer` → `none`, revision 26) with a stored bearer envelope, both
with no health request and with a health request that omits the secret (each fails, 0 requests).

**Drafts** (SEC-FR-09, AUTH-BIND-06). Draft runs get no exemption: a draft whose base URL, API key
position or secret-field positions differ from what a credential was entered for is refused with the
same reason, even for a user who holds `datasources:write` (RFC 0004 §6.8). Testing a draft that changes
the destination uses a connection whose secret was entered for that destination.

### 6.5 SQL check before dialing (AUTH-BIND-05)

`sqlconn.FromSettings` is the only producer of `Endpoint.Password`. It compares the password's and every
used `secret` field's `sqlTarget`, `tlsMode`, `caDigest`, `clientCertDigest`, `proxy`, `configDigest`,
`templatesDigest` (recomputed from the manifest actually run) and `setId` with the endpoint and settings
it is building and refuses (`sql_target_changed`, `tls_changed`, `ca_changed`, `proxy_changed`,
`config_changed`, `request_changed`, `credential_set_mismatch`) before any driver is opened. That check alone doesn't
cover pool reuse: `sqlDB` returns an open same-driver pool without calling `FromSettings` again
(`sql.go:55-57`), and each query binds its own `secret` parameters (`compileSQL`), so a query could send
a secret field that wasn't used, and so wasn't checked, when the pool was opened. Every SQL query
therefore checks **its own used set** (the password and every `secret` parameter it binds) against the
current `configDigest` (SQL templates read non-secret fields through `compileSQL` → `configValue`), the
current `templatesDigest` (revision 23: the SQL statement is a credential-bearing template, so a
publisher who changes only the statement is refused with `request_changed` even on a pool opened before
the publish), the `setId` and the instance's endpoint (computed once per settings version) **before
execution** (`db.Query`, `pkg/plugin/sql.go:96`), whether the pool is new or reused; the pool-open check stays as the first layer. A warmed-pool negative test covers it (§9).

**Every actual dial is checked too.** The endpoint check approves the configured target, but a driver can
dial elsewhere afterwards: SQL Server login routing (Azure SQL redirect) makes go-mssqldb reconnect to
the host and port the server names, and every driver reconnects when a pooled connection drops. Each
driver's dialer (`mssqlDialer.DialContext`, `pkg/sqlrun/mssql.go:82`, and the matching dial hooks of the
other drivers, which today apply only the host policy) therefore compares every dial's host and port
with `sqlTarget` and refuses a different one (`sql_target_changed`) before connecting. A routed-login
trap test (a fake TDS server that answers with a routing token to another port, on which a trap listener
fails the test) and a reconnect test cover it. `tlsMode` must match exactly; a `disable` binding is possible only when the admin entered the
password with TLS disabled.

### 6.6 How the editor writes it (AUTH-BIND-07)

The config editor (`src/datasource/components/ConfigEditor.tsx`) already knows the published manifest
(line 57) and the connection's `jsonData`. A new `bindingFor(key, manifest, options)` in `src/shared/`
computes `apiBase` or `sqlTarget`, the transport (from the same `jsonData` flags the SDK reads, even
though the HTTP editor doesn't show TLS fields today) and `positions`, with the shared canonical
renderer.

- **One update.** A new `updateBound(patch)` in `settingsUpdaters.ts` applies a `jsonData` change, the
  envelopes held in `secureJsonData` (typed in this session) and the resets of old raw keys in **one**
  `onOptionsChange`. Today `setJsonData` and `setSecret` each spread the same captured `options`
  (`src/datasource/components/settingsUpdaters.ts:10-13`), so two calls would lose one update.
- Every change to a field the binding uses (URL, template fields, TLS flags, CA, SQL host/port/TLS mode,
  auth type) rebuilds the session's envelopes through `updateBound`. `bindingKeys(manifest)` (shared with
  RFC 0008) lists those fields.
- `SecretInput` shows only the envelope's `secret` (`ConfigEditor.tsx:86` binds the raw value today).
- **HTTP TLS controls.** The HTTP connection editor has no TLS fields today, so a CA, skip-verify or server
  name set through the API couldn't be re-entered or reset. Phase 1 adds a "TLS" section for HTTP
  connections, with the same components as `SqlConnection.tsx` (a `Field` + `TextArea` for the CA with
  configured/Reset, a `Switch` for skip-verify with the existing warning, an `Input` for server name)
  writing the same `jsonData`/`secureJsonData` keys the SDK reads, and a stored-CA rebinding test.
- **Stored CA.** Grafana never returns `tlsCACert`, so the editor can't hash a CA saved earlier. When a
  secret is entered on a connection with a configured custom CA that wasn't retyped in this session, the
  editor **requires the CA to be re-entered or reset in the same save** (RFC 0008 §6.3's rule, now for
  every credential).
- **Stored client certificate** (revision 21). Grafana never returns `tlsClientCert` either, so the same
  rule applies: entering a secret on a connection with a configured client certificate that wasn't
  retyped in this session requires the certificate and key to be re-entered or reset in the same save.
  The HTTP "TLS" section gains client certificate and key fields (`Field` + `TextArea`, configured/Reset,
  as `SqlConnection.tsx:59` does) writing only the `jsonData.tlsAuth` flag to `jsonData`; the
  certificate goes to `secureJsonData.tlsClientCert` and the key to the `bound.tlsClientKey` envelope
  (AUTH-FR-03; revision 27), never to readable `jsonData` (revision 25). The SQL connection editor's
  existing key field (`SqlConnection.tsx`) writes the `bound.tlsClientKey` envelope the same way and
  resets the raw `tlsClientKey` (revision 28); neither editor ever writes `secureJsonData.tlsClientKey`.
  The OAuth2 editor shows no client-certificate fields (§6.1).
- If the binding can't be computed (an empty template field), no envelope is written and the field says
  which value to fill in first.

**Binding status comes from the backend.** The editor doesn't trust anything in `jsonData` to decide
whether a stored credential still matches: a writer could forge it to hide the warning. A datasource
resource `GET credential-status` renders the current destination with the **stored** envelopes and
returns, per key, `{key, states, boundAddress, boundTransport, currentTransport}`. `states` is the list of
**every** mismatch found, or `["ok"]`, from the full reason set: `credential_unbound`,
`legacy_credentials_present`, `api_address_changed`, `config_changed`, `tls_changed`, `ca_changed`,
`proxy_changed`, `credential_position_changed`, `sql_target_changed`, `credential_kind_changed`, `credential_set_mismatch`, `request_changed`, `auth_type_changed`.
`boundTransport` and
`currentTransport` are the non-secret transport values (`scheme`, `tlsSkipVerify`, `serverName`,
`caDigest`, `proxy`, or `tlsMode` for SQL), so the editor can show and confirm a downgrade from the
backend's authoritative comparison even after a reload (§8)
where `boundAddress` is the envelope's **complete** canonical `apiBase` (scheme included, so `http` and
`https` bindings differ and Restore can rebuild the exact URL) or `sqlTarget`, never the secret; the UI
may omit the scheme in its label. It answers only callers that hold `datasources:write` on that connection, checked through
Grafana's authorization API as RFC 0004 does (fail closed: no ID token or no answer is `403`), because
`boundAddress` may name a tenant path the connection's viewers needn't see.

### 6.7 Unbound and legacy values (AUTH-BIND-01)

- A credential the auth type or a used `secret` field needs that has no valid `bound.*` envelope is
  **refused** (`credential_unbound`), never taken from an old raw key. There is no grace period,
  trust-on-first-use or admin override: the backend can't write settings, so it could never record a
  first use, and a switch would reopen the hole (§14 Q3).
- Save & test names each unbound key ("Password was saved before credentials were bound to an address;
  enter it again"), and the editor shows the same `Alert` (§8). Saving a new envelope resets the old raw
  key in the same update.
- **Old keys are purged, not kept.** The binding-aware build can't write settings, so removal is done by
  the writers that can: (1) the config editor resets every old credential key (`password`, `token`,
  `apiKey`, `config.*`, `tlsClientKey` (revision 28), and their per-service forms
  `services.<svc>.*` once RFC 0001 lands; one shared list, `legacySecretKeys`, used by detection,
  refusal, redaction, the editor reset, the purge and its report) in the same `updateBound` call on any save of a connection that still has one,
  not only the key being replaced; (2) `scripts/purge-legacy-secrets.mjs`, shipped with phase 1, uses a
  service-account token to reset those keys on every `yesoreyeram-entire-datasource` connection through
  `PUT /api/datasources/uid/:uid` (dry run by default, prints connection UIDs and key names only, never
  values); (3) Save & test warns while any old key is stored ("Old credentials are still stored on this
  connection; save it or run the purge"). The release notes make the purge the documented upgrade step
  and a **prerequisite for rollback**, run as the **last step immediately before** the rollback with
  datasource writes frozen (provisioning paused, no API or UI edits), because a provisioning file or API
  write can add an old key after an earlier purge; the runbook's final step is a dry run that must report
  zero old keys: an older build sends stored old keys unchecked. A rollback test
  runs the previous build against a connection with retained old keys and a moved URL and expects the
  trap server to be reached before the purge and not after it, including a connection whose URL was
  changed through the API **without** a migration (the URL-only edit case), and a connection with a
  retained raw `tlsClientKey` whose host was moved: the trap server sees the client certificate before
  the purge and no handshake after it (a rolled-back build then has a certificate without a key and
  refuses the connection until the key is re-entered).
- **Old keys refuse the connection.** While any old credential key is stored, the new build refuses every
  query and Save & test on that connection (`legacy_credentials_present`), even when valid `bound.*`
  envelopes exist. So every connection that works after the upgrade has no old keys, and the only
  connections an unpurged rollback could revive are ones that never worked on the new build. This is as
  far as enforcement reaches: the new build can't write settings, and a rolled-back build can't be
  changed. Automating the purge from the app backend was considered and rejected: it would need
  `datasources:write` on the app's managed service account for every datasource in the org, a standing
  privilege far larger than the risk window (§10 alternative 9). The remaining gap is R6, an owner
  decision recorded in §14 Q11.
- Provisioning: `scripts/provisioning.mjs` writes JCS envelopes for the sample connections. The docs
  show the shape and warn that a secret interpolated with `$__env{…}` into the JSON string isn't
  escaped: put the **whole envelope** in one environment variable (the generator can print it), never
  only the secret. A hand-written raw value or a malformed envelope fails Save & test with the expected
  shape (never the value) in the message; duplicate-key rejection (§6.1) stops a crafted secret from
  adding keys.

### 6.8 Publish review (AUTH-BIND-08)

`Compare` (`pkg/manifest/compare.go`) and its TypeScript twin `compareManifests`
(`src/shared/manifest.ts:756`, message for message, shared fixtures) mark as **breaking** every change
that would make bound credentials stop:

- a `static` base URL whose canonical origin, path or base-URL query changed (so a change of host case alone is
  not breaking; today a same-type URL change is only listed under `Changes`, `compare.go:167-171`);
- **any** change to a `template` base URL string, because its origin and path depend on connection values
  and can't be judged at publish time;
- a change to the `default` of **any** non-secret connection field, a change to **any** connection field's
  type (already breaking, `compare.go:129-130`), or adding or removing a field, because all of them feed
  `configDigest` (§6.1);
- a change of URL type;
- a changed `auth.apiKey.in` or `name` (`compareAuth`, `compare.go:32`, compares only types today);
- a change in `secretPositions(manifest, key)` for any `secret` field (U4), any change to a request
  template that uses a credential, and any change to a parameter definition (`key`, `type`, `default`,
  `required`, options) of a query with such a request (`templatesDigest`);
- (already breaking) a SQL `driver` change (`compare.go:35`).

The message says why: "Base URL changed (api.vendor.com → api2.vendor.com): connections with saved
credentials stop until the credentials are re-entered." The publish dialog already confirms breaking
changes (REG-FR-04). This **supersedes** RFC 0008's "security-relevant, not breaking" classification of
host and path changes for non-OAuth2 credentials (§6.9).

### 6.9 Interaction with other RFCs

- **RFC 0008 (#74).** Shares the field names, `configDigest`, the strict parser (one parser, three key
  sets, §6.1), `caDigest`, the
  canonical renderer, `bindingKeys`, the reason vocabulary (`api_address_changed`, `ca_changed`,
  plus this RFC's `credential_unbound`, `tls_changed`,
  `credential_position_changed`, `sql_target_changed`, `config_changed`, `proxy_changed`,
  `credential_redirect`, `legacy_credentials_present`, `credential_kind_changed`,
  `credential_set_mismatch`, `request_changed`, `auth_type_changed`; RFC 0008's `client_secret_unbound`
  and `oauth2_client_cert` stay for OAuth2; RFC 0008's redirect reasons `redirect_outside_api_base`,
  `secret_in_redirect`, `redirect_query_changed` and `redirect_method_changed` are replaced by
  `credential_redirect`, see the redirect amendment below) and the `entire_secret_refused_total` counter. Whichever lands first builds them. Differences
  are deliberate: OAuth2 refuses `serverName`, `http` and skip-verify outright, other credentials bind
  them (a self-signed development API keeps working when entered that way); OAuth2 binds a
  digest of its auth block, other credentials bind their positions. Amendments RFC 0008 needs: classify
  host and path changes as breaking for every credential (§6.8); adopt the strict parser and write its
  envelope in JCS (§6.1); bind `proxy` and `templatesDigest` for OAuth2 too, in addition to RFC 0008's `requestDigest` (kept, revision 30), checked whenever an access token,
  cached or fresh, is sent (RFC 0008's `oauth2_secret_field` prohibition stays, so no `setId`); keep RFC 0008's
  `oauth2_client_cert` refusal and count as a configured client certificate `jsonData.tlsAuth`, a stored
  `tlsClientCert`, a raw `tlsClientKey` or a `bound.tlsClientKey` (revision 28; so no `clientCertDigest`
  in `oauth2Client`, which revision 21 had asked for); keep `manifest` in its exact key set; compute `configDigest` over
  the stored representation of each field rather than the `typed` value (revision 22), together with
  each declared field's effective type and default, always (revision 23, above); refuse **every** API redirect of an `oauth2`
  connection while an access token is attached (`credential_redirect`, revision 31), same origin and
  same `apiBase` prefix included, replacing RFC 0008's in-prefix redirect checks (AUTH-SEC-07 and
  AUTH-SEC-08's hop rules): those keep the query, method and body but let the path change, so a
  same-origin redirect from `/api/tenant-a/…` to `/api/tenant-b/…` would carry the token to another
  tenant, and `requestDigest` can't bind an upstream `Location` (Copilot, row 111); and answer §7 R1 and
  §14 Q5 by reference to this RFC. RFC 0008 was merged in #74 without them, so **this RFC is the amendment** (docs/rfcs/README.md,
  step 5, revision 29): when it is accepted, its epic step adds an "Amended by RFC 0009 §6.9" row to
  RFC 0008's header table and these items to RFC 0008's "revisit during implementation" list, and the
  build implements them with RFC 0008's requirements, not after them.
- **RFC 0001 (#61).** Its per-service binding in `jsonData` protects against **registry editors**
  (who lack `datasources:write`). Envelopes protect against **datasource writers** too. Per-service keys
  (`services.<svc>.bound.password`) are envelopes with the service's own destination; the two compose.
- **RFC 0002 (#62)** was dismissed on 2026-12-23 (revision 26 cross-check), so there is no stored
  connection string and no `bound.connectionString` key: SQL credentials are only `bound.password` and
  the other `bound.*` envelopes above. The editor-only import idea left in the `RFC backlog` (#70) fills
  the separate fields, which are bound like any other.
- **RFC 0004 (#69).** §6.8's draft gate stays; binding is an extra, independent check. RFC 0004's
  statement that `manifests:publish` is credential-bearing becomes narrower: a publisher can still change
  what a query sends **within** the bound destination and positions, not where it goes.

## 7. Security considerations

**Assets:** passwords, bearer tokens, API keys, `secret` connection field values, TLS client keys (the
identity they prove). **Actors:** connection
admin (enters secrets), datasource writer without the secret, manifest publisher, draft runner, viewer,
upstream API or database, network observer, an older plugin build during rollback.

| #   | Threat                                                                                                                                                         | Mitigation                                                                                                                                                | Requirement                |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------- |
| T1  | A datasource writer changes the `input` URL or a `template` field to a host they control.                                                                      | `apiBase` bound in the envelope; checked at the send site before any DNS lookup or dial.                                                                  | AUTH-BIND-02               |
| T2  | A publisher moves a `static`/`template` base URL; every connection sends its credential there.                                                                 | Same check; `Compare` marks it breaking and says connections stop.                                                                                        | AUTH-BIND-02, AUTH-BIND-08 |
| T3  | Same-origin path change or redirect reaches another tenant on a shared gateway.                                                                                | `apiBase` includes the path prefix, checked at a `/` boundary on the first request; every redirect of a credential-bearing request refused (revision 30). | AUTH-BIND-02               |
| T4  | A writer turns on skip-verify, sets `serverName` or swaps the CA to impersonate the bound host.                                                                | Transport as resolved by the SDK is bound; stored CA must be re-entered with a new secret.                                                                | AUTH-BIND-03               |
| T5  | A writer sets SQL `tlsMode: disable` or a new host/port; the password goes in clear text or elsewhere.                                                         | `sqlTarget` and `tlsMode` bound; checked in `FromSettings` before any driver opens.                                                                       | AUTH-BIND-05               |
| T6  | A publisher moves an API key or a `secret` field into the query string or another header.                                                                      | `positions` bound and enforced by `use`; `Compare` marks it breaking.                                                                                     | AUTH-BIND-04               |
| T7  | A raw secret written through the API or provisioning is used without a binding.                                                                                | Old keys never sent; unbound refused (fail closed).                                                                                                       | AUTH-BIND-01               |
| T8  | A code path reads a credential without the check (body, SQL param, health check, new code).                                                                    | Plain fields removed; one accessor recording the used set; one send-site check; lint test on `DecryptedSecureJSONData` and `BoundSecret` methods.         | AUTH-BIND-12               |
| T9  | A secret placed in the base URL becomes part of `apiBase` and of a host an attacker picks.                                                                     | Secret references in `url.value` and `path` refused at publish and run time (§6.2).                                                                       | AUTH-BIND-02               |
| T10 | A cross-origin `307`/`308` re-sends a body carrying a secret field.                                                                                            | Every redirect refused when the used set is non-empty (revision 30), so no hop re-sends or drops a body.                                                  | AUTH-BIND-02               |
| T11 | A writer forges editor-visible state to hide a moved destination.                                                                                              | Status comes from `GET credential-status`, computed from the stored envelopes; no `jsonData` copy is trusted.                                             | AUTH-BIND-07               |
| T12 | The editor's prompt trains admins to re-bind to an attacker's host.                                                                                            | Primary action restores the bound address; re-entry that moves the destination needs a confirmation naming the new host.                                  | AUTH-BIND-07               |
| T13 | A draft with another base URL or positions uses the connection's secret.                                                                                       | Destination and positions come from the manifest actually run; no draft exemption.                                                                        | AUTH-BIND-06               |
| T14 | The envelope (with the secret) leaks via errors, logs, spans, frames or the inspector.                                                                         | `secrets()` covers secret, raw envelope and old keys; refusal messages name keys and reasons, never values; parser errors are fixed strings.              | AUTH-BIND-11               |
| T15 | Parser differentials (case-insensitive keys, duplicates) let a crafted envelope mean two things.                                                               | Strict parser: exact case, no duplicates or unknown keys, JCS input only; Go/TS differential fuzzing.                                                     | AUTH-BIND-01               |
| T16 | Go and the browser canonicalise URLs differently, so a binding passes or fails wrongly.                                                                        | One renderer (RFC 0008 §6.3), shared fixtures and fuzz target; this RFC adds SQL target fixtures.                                                         | AUTH-BIND-02               |
| T17 | A rolled-back build reads an envelope as a raw secret, or sends old keys still stored, unchecked.                                                              | New `bound.*` keys; old keys reset by the editor on save and by the purge tool; purge is a rollback prerequisite with a test.                             | AUTH-BIND-01, AUTH-BIND-10 |
| T18 | Query or Save & test errors shown to query-only users reveal a bound tenant path.                                                                              | Query and Save & test errors carry key and reason only; addresses only from the writer-only `credential-status`; query-only health-call test.             | AUTH-BIND-09               |
| T19 | A huge or deeply nested envelope costs memory or CPU on every instance load.                                                                                   | 8 KiB cap, flat schema, parsed once per settings version (instance), not per query.                                                                       | AUTH-BIND-01               |
| T20 | A writer replaces only the TLS client certificate and key, or the Basic username, and a gateway routes that identity to their tenant at the unchanged address. | `clientCertDigest` and `basicUser` bound (§6.1) and checked at the send site; stored client certificate re-entered with a new secret.                     | AUTH-BIND-03               |
| T21 | A publisher changes only a parameter `default` that a credential-bearing template renders (`X-Tenant: ${tenant}`).                                             | Parameter definitions are part of `templatesDigest` (`request_changed`); `Compare` marks the change breaking.                                             | AUTH-BIND-08               |
| T22 | A publisher changes only a connection field's default (used when the stored value is empty or `null`) or its type.                                             | Every field's type and default are in `configDigest` (`config_changed`); `Compare` marks both breaking.                                                   | AUTH-BIND-01, AUTH-BIND-08 |
| T23 | A publisher changes only a credential-bearing SQL statement; a pool opened earlier runs it with the bound password.                                            | `templatesDigest` checked per query before execution, new or reused pool (`request_changed`).                                                             | AUTH-BIND-05               |

**Residual risks.**

- R1: Someone who can replace a secret can still replace it with their own. That sends their secret,
  not the owner's.
- R2: The TLS client certificate is presented only to its bound destination (revision 27: the key is a
  `bound.tlsClientKey` envelope at the reserved `tls-client-auth` position, revision 28); the host
  learns the public certificate, not the key. `oauth2` connections present none (§6.1). Which certificate is presented is bound (`clientCertDigest`), so
  replacing it stops the other credentials; the cost is re-entering a stored certificate with any new
  secret.
- R3 (narrowed in revision 19 by `templatesDigest`): requests that use **no** credential remain the
  publisher's to change; within credential-bearing requests nothing changes without re-entry. Before
  revision 19: within the bound destination and positions a publisher still decided which paths and values a
  query sends (RFC 0004 §6.8). Responses that echo credentials are redacted (AUTH-NFR-07).
- R4: The canonical renderer is shared with RFC 0008; a bug there affects both. Fuzzing and shared
  fixtures are the control.
- R6: Rolling back **without** running the purge sends old stored keys as the previous build always did,
  for connections that never worked on the new build (working ones hold no old keys, §6.7). The release
  notes and the rollback runbook make the purge a prerequisite; nothing in a rolled-back build can
  enforce it (§14 Q11, owner decision).
- R7 (revision 23, §14 Q13): within the bound destination, a query user chooses the values of the
  parameters the bound templates expose (`X-Tenant: ${tenant}`, `/v2/${resource}`), exactly as the
  templates bound in `templatesDigest` say. A gateway that routes tenants by such a value outside the
  base URL routes the credential by the caller's choice. Routing values the admin must fix belong in the
  base URL or a connection field, which are bound; the docs say so.
- R5: Until RFC 0008's declared placements land (phase 3), a secret field's positions are those the
  published manifest used when the secret was entered: a later publish that adds a new position is
  refused at run time, but the positions bound at entry were never reviewed as "allowed", only observed.

## 8. UX

All controls are `@grafana/ui`, in the existing config editor; copy is sentence case.

- **Where the secret goes.** The existing "Calls" line (`ConfigEditor.tsx:184-193`) becomes "Credentials are
  sent only to **api.billing.example.com/v2**" (Authorization header, or the API key header/query name);
  for SQL: "Password is sent only to **db.internal:5432** (PostgreSQL, TLS verified)." With an empty
  template field: "Fill in Tenant to see where credentials are sent." One line, not one per secret.
- **Binding changed** (from `GET credential-status`). An `Alert` (`severity="warning"`) at the top of the
  Authentication (or SQL connection) fieldset, because a publish can cause it without any field change:
  title "Credentials were entered for another address"; body "Password was entered for
  api.billing.example.com/v2; this connection now points at collector.example.net."; primary `Button`
  **Restore address** (shown only for `input`-URL connections, where `boundAddress` maps one to one to the URL field: it puts the bound URL back; template fields and publishes can't be restored from an address, so they get only the secondary action), secondary `Button` (`variant="secondary"`) **Re-enter credentials** (resets
  the key). When the admin then saves a new secret for a destination other than the bound one, a
  `ConfirmModal` asks: "Send Password to collector.example.net? It was entered for
  api.billing.example.com/v2." with confirm text "Send to collector.example.net".
  **Transport is shown and confirmed too**, because the HTTP TLS settings can change without the
  address: the "sent only to" line shows the effective scheme, verification state ("TLS verified",
  "TLS **not** verified", "server name overridden to …") and proxy use; and when re-entry would bind a
  weaker transport than the stored envelope (verification off, a server-name override, a new CA, proxy
  switched, `https` → `http`) or one the editor can't compare (no stored envelope), the same
  `ConfirmModal` names the change ("Send Password to api.billing.example.com/v2 **without verifying
  TLS**? It was entered with TLS verified.") before the envelope is written. A TLS-only rebinding test
  covers it.
- **While editing**, before save, a field that would change a binding shows: "Saving this change stops
  queries until Password is re-entered."
- **Unbound secrets:** the same `Alert` with "Password was saved before credentials were bound to an
  address. Enter it again."
- **Stored CA:** "Re-enter or reset the CA certificate: it's bound together with the credentials you're
  entering."
- **Save & test and query errors are value-free.** Grafana's health route needs only `datasources:query`
  and `CheckHealth` (`pkg/plugin/datasource.go:285`) doesn't authorize the caller further, so Save & test
  is as public as a panel. Both say only the key and reason: "Password can't be sent: the connection's
  address changed since it was entered. Open the connection's settings to see what changed." with no
  addresses (T18). The addresses appear only in the editor, from the writer-only `credential-status`.
- **Publish dialog:** the breaking messages of §6.8, unchanged component.
- Light/dark themes and 1280 px width checked as in UI-NFR-02; the `Alert` and info line have `id`s
  referenced by `aria-describedby` on the secret inputs.

## 9. Observability, testing and docs

**Observability** (AUTH-BIND-09, bounded labels per OBS-NFR-01):

- `entire_secret_refused_total{manifest, reason}` (RFC 0008's counter, introduced here if this lands
  first) with reasons `credential_unbound`, `api_address_changed`, `tls_changed`, `ca_changed`,
  `credential_position_changed`, `sql_target_changed`, `config_changed`, `proxy_changed`,
  `credential_redirect`, `legacy_credentials_present`, `credential_kind_changed`,
  `credential_set_mismatch`, `request_changed`, `auth_type_changed` (RFC 0008 adds `client_secret_unbound` and `oauth2_client_cert`; its redirect reasons are replaced by `credential_redirect`, §6.9). Draft runs aren't
  counted (`observeQuery` already skips them).
- One `warn` log line per connection instance and reason, with `datasourceUid`, manifest, key name and
  reason; never the secret, envelope, URL path or host. The query span gets a `credential_refused`
  event with the reason.

**Testing:**

- Go table tests for `ParseBoundSecret` and the checks: every field missing, wrong `v`, oversize,
  non-JCS, duplicate and case-variant keys, unknown keys, each mismatch; value-free parser errors; JCS
  and `secretPositions` fixtures shared with TypeScript (MAN-NFR-02); a Go/TS differential fuzz target
  for the parser alongside the existing ones (SEC-NFR-05).
- Lint test: no `DecryptedSecureJSONData` outside `pkg/models`; `BoundSecret` exposes no raw value.
- Runtime tests against `pkg/mockapi` and a trap server that fails the test if reached: changed input
  URL, changed tenant field, static URL changed by a new revision, a `path` template leaving the prefix,
  any redirect of a credential-bearing request (revision 30, §6.4), https→http, skip-verify on, CA
  swapped, `serverName` set, API key moved to query, secret field moved from header to query, secret in
  `url.value` or `path`, raw old key, malformed envelope, draft with another URL or API key position,
  health check with a moved URL.
- SQL: a warmed pool (a query without secret parameters opens it after the password was re-entered for a
  new host) followed by a query binding an old `secret` field is refused before execution.
- SQL: a non-secret connection field changed with the endpoint unchanged is refused (`config_changed`),
  on a new and on a reused pool.
- Binding details (revision 12): a duplicated base-query key on the first request and on a redirect is
  refused; `credential-status` reports simultaneous mismatches and the bound and current transport; the
  TLS-only downgrade confirmation works after a page reload.
- Revision 13 (superseded by revision 30): an in-prefix redirect
  from `?api_key=…` is refused, so no hop and no `Referer` is sent; an `oauth2Client` with `proxy` parses.
- Kind change without reload: load an HTTP and a SQL envelope once, run a manifest of the other kind and
  assert `credential_kind_changed` in the preflight and at the send site before any network call or dial
  (counted in the metric), then restore the original kind and assert the same loaded envelope works
  without reloading settings.
- Rollback: an old key re-added by provisioning after an earlier purge is caught by the final dry run.
- Rollback: previous build plus retained old keys and a moved URL (also after a URL-only API edit of an
  unmigrated connection) reaches the trap server before the purge, not after; the purge's dry run prints
  no values; the new build refuses a connection holding old keys next to valid envelopes.
- Binding details: base-URL query tenant changed; base changed from `/api` to `/api/other`; a non-secret
  request-routing field changed (`config_changed`); proxy switched on; a same-prefix redirect refused
  (`credential_redirect`, revision 30); `a%2Fb` after the prefix passes and `%2e%2e` is
  refused; Save & test with no health request and with a health request that skips a moved secret field;
  SQL Server routed login and a reconnect to another port refused; a CA-only change on a string-provisioned
  connection refused; header positions compared case-insensitively (stored lower-case).
- SQL: host, port, driver and `tlsMode` changes refused with a TCP trap listener on the original and new
  addresses that fails the test on any accept (the drivers don't all take an injected dialer);
  integration tests per driver behind the existing tags.
- Revision 21: a parameter-default-only tenant change (`X-Tenant: ${tenant}`, caller omits `tenant`) is
  refused with `request_changed` before any request, and `Compare` lists it as breaking; an OAuth2
  connection whose credential-bearing template changes (`${config.tenant}` replaced with a literal) is
  refused before any upstream call with both a cached and a freshly fetched access token; replacing
  only the client certificate and key (HTTP and SQL) is refused with `tls_changed` and nothing reaches
  the trap; changing only the Basic username is refused with `config_changed`; an `oauth2` manifest with
  a `secret` field fails publish (`oauth2_secret_field`); stored-client-certificate re-entry is required
  in the editor (RTL).
- Revision 22: changing a number connection field used in `request.query` from `"1"` to `" 1 "` is
  refused with `config_changed` (Go/TS digest vectors include this pair, whose digests must differ); a
  same-prefix redirect from a connection-derived `?tenant=a` (not in the base URL) to `?tenant=b`, and
  one that adds or drops a query key, is refused with `credential_redirect` (revision 30) and the trap server
  gets nothing; a query with `params: {"config.tenant": ["other"]}` or `{"__x": …}` is refused (400)
  before any request, and an undeclared param named like a routing field is ignored, so neither
  changes routing nor reaches a credential without `Use`; an `oauth2Client` without `manifest` fails
  the strict parser.
- Revision 23: a publish that changes only a connection field's `default` is refused with
  `config_changed` for a stored `""`, a stored `null` and an absent key (Go/TS digest vectors for all
  three differ), and `Compare` lists it as breaking; a `string` → `number` type-only change of a field
  rendered into a JSON body is refused the same way; a SQL statement-only change is refused with
  `request_changed` before execution on a new and on a warmed pool, with nothing reaching the trap
  listener; a caller parameter rendered into a bound base-query key (`?tenant=b` against a
  `?tenant=a` binding) is refused on the **first** request with nothing reaching the trap server; both
  §6.1 examples parse once their digests are filled in.
- Revision 28 (TLS client key): the four certificate-only, position and raw-key tests of §6.4; both
  editors write `bound.tlsClientKey` and reset the raw key in one update (RTL); the §6.1 example
  vectors include a key envelope of each kind; the OAuth2 client-certificate refusals of §6.1; the
  raw-key rollback test of §6.7.
- A health check called by a query-only user on a moved connection returns no address.
- Redaction: envelope, secret and old raw keys absent from errors, logs, spans, frames and
  `executedQueryString`.
- Jest/RTL: `updateBound` applies URL, envelope and reset in one `onOptionsChange`; envelopes rebuilt on
  every bound-field change; `SecretInput` shows only `secret`; stored-CA re-entry required; status
  `Alert`, Restore and the move confirmation; `credential-status` `403` for non-writers.
- e2e (`@grafana/plugin-e2e`): enter a bearer token for the mock API, query; change the URL, see the
  warning and the Save & test error; Restore address, query again; flush the registry cache first (30 s
  `cacheTTL`) when a publish is involved.

**Docs:** README (connections and provisioning), `docs/requirements/auth-and-secrets.md` "Where secrets
are redacted" and a new "Where secrets are sent" section, the provisioning README (envelope shape,
whole-envelope environment variables), the generated `provisioning/datasources/datasources.yml`, and a
release note that rolling back to a pre-binding build leaves connections without credentials until
they're re-entered.

## 10. Alternatives

1. **Bind in `jsonData`** (as RFC 0001 does against registry editors). Rejected: datasource writers can
   write `jsonData` freely, so it can't stop actor 1.
2. **A separate `secureJsonData` binding key per secret.** Rejected: Grafana replaces secure keys one by
   one, so a writer could overwrite the binding without the secret (RFC 0008 §10 alternative 4).
3. **A binding key holding `HMAC(secret, binding)`.** Works (a writer can't compute it) but adds a second
   key per secret to keep in step, and a second format next to RFC 0008's envelope. Rejected for
   consistency.
4. **Keep the old key names with an envelope inside.** Rejected in revision 2: an older or rolled-back
   build would send the envelope JSON, secret included, without a check (T17).
5. **Bind origins only.** Rejected: shared gateways route tenants by path (RFC 0008 §10 alternative 5).
6. **Admin allow-list of hosts per connection.** Coarse and server-wide; doesn't stop moves between
   allowed hosts. SEC-FR-01 stays complementary.
7. **Trust on first use** (record the first destination the backend sees). Impossible without backend
   writes to datasource settings, and weaker: the first use may already be redirected.
8. **Check inside the template accessor only.** Rejected after review: bodies, SQL parameters, the auth
   header, the query-string API key and the SQL endpoint don't go through `vars.lookup`, and the accessor
   can't see the final URL (§6.3).
9. **Purge old keys automatically from the app backend.** Rejected: needs `datasources:write` on every
   datasource in the org for the app's managed service account, a standing privilege the plugin
   otherwise avoids (least privilege), to close a window the manual purge and the refusal of §6.7 already
   narrow to connections that never worked.
10. **Do nothing; document the Grafana-wide behaviour.** Rejected: Entire's generic, live connections
    make the move cheap for two actors instead of one (§3.2).

## 11. Pros and cons

| Pros                                                                                    | Cons                                                                                                  |
| --------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| A credential can't be redirected by anyone who didn't type it.                          | Any URL, tenant, TLS or position change needs the secret re-entered on every affected connection.     |
| Removes residual risks accepted by RFC 0002 and RFC 0008; narrows RFC 0004's publisher. | Provisioning files carry JSON envelopes instead of plain strings (generator provided).                |
| One envelope, parser and renderer for every credential, shared with RFC 0008.           | Existing connections must re-enter secrets once (pre-release, so acceptable).                         |
| The compiler finds every credential reader; one check at one send site.                 | More publishes are breaking (template URL edits, secret-field position changes).                      |
| Clear errors before any network call; nothing to configure.                             | Browser and Go must agree byte for byte (shared fixtures); a CA must be re-entered with a new secret. |

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | Requirements                                                 |
| ----- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------ |
| 0     | **Gate, with evidence in the epic** (shared with RFC 0008's gate where marked \*): (a\*) Grafana replaces a `secureJsonData` key whole and never returns it, through the UI and `PUT /api/datasources/uid/:uid`; (b\*) the instance is recreated when only `secureJsonData` changes; (c) an API `PUT` that omits `secureJsonData` keeps the stored keys (so a URL-only change leaves the old envelope and is refused); (d) no SDK code path sends a `bound.*` value (`clientOptions` clears `BasicAuth`, `pkg/plugin/httpclient.go:47`; `backend/common.go:138` reads the old `password` key only); (e) Go copies the request context to redirect hops (`CheckRedirect` sees it). Any gate failing returns the RFC for revision.                            | —                                                            |
| 1     | HTTP **and SQL** together (the old `password` key is shared by Basic and SQL, `settings.go:64`, `endpoint.go:106`, so they can't switch separately): `BoundSecret` and the strict parser, removal of the plain fields, `use` and the used set, the lint test, secret references refused in `url.value` and `path`, the send-site, redirect and `FromSettings` checks, `secretPositions`, the canonical renderer (if RFC 0008 hasn't landed it), editor envelopes with `updateBound` (resetting every old key on save), `scripts/purge-legacy-secrets.mjs`, per-query SQL check, stored-CA rule, `credential-status`, the status `Alert`, `Compare` and `compareManifests`, redaction, counter and log line, provisioning generator, trap-server tests, e2e. | AUTH-BIND-01…12 (AUTH-BIND-10: generator part)               |
| 2     | README, provisioning and requirements docs; release note; cross-references posted on #62 and #74.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | AUTH-BIND-10 (docs part)                                     |
| 3     | After RFC 0008 phase 1: `secretPositions` returns the declared `placement`; `Compare` reports placement changes with RFC 0008's messages.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | AUTH-BIND-04 (placement part), AUTH-BIND-08 (placement part) |

No feature toggle: the app has none and the plugin is pre-release (RFC 0008 §12); phase 1 ships when its
negative tests pass on the minimum and latest supported Grafana.

**Definition of done:** every AUTH-BIND requirement's acceptance criterion passes in CI; the negative
tests of §9 reach no server; `mise run security` is clean; README, provisioning and requirements docs
updated; security-architect sign-off recorded in the epic.

## 13. Dependencies

- RFC 0008 (#74) for the shared renderer, schema and reason names; not blocking (whichever lands first
  builds them), but phase 3 needs RFC 0008 phase 1.
- RFC 0004 (#69) for the authorization-API check `credential-status` uses; if RFC 0004 hasn't landed,
  phase 1 builds the same check (fail closed) for this one route.
- No new modules beyond RFC 0008's: `crypto/sha256` and `encoding/json` are standard library; IDNA
  host conversion (`golang.org/x/net/idna`) is the canonical renderer's dependency, which RFC 0008
  introduces (the main module doesn't import it today).

- **SEC-FR-11 (#81), a hard prerequisite, met on `mvp`** (210c541; merged into this branch in revision 24,
  so the reviewed tree has `pkg/plugin/params.go`): query `params` are built from the
  query's declared params only, keys starting with `config.` or `__` are refused (400) and manifests
  can't declare params under those prefixes (`pkg/plugin/params.go`, `pkg/manifest/input_rules.go`).
  `${config.*}` therefore resolves from the connection only (`runtime.go:41-42`), so a query can't
  override a connection-derived routing value or use a routing secret without `Use`. Phase 1 must not
  ship on a branch without it, and §9 keeps two regressions that would fail if it were reverted.

## 14. Open questions and decisions

Decided in this draft (stricter option on security, under the owner's decision of 2026-12-23 to take the stricter option and not wait for him):

1. **Bind the path prefix or only the origin?** **Path prefix**, as RFC 0008: shared gateways and
   multi-tenant hosts route by path. Cost: an API version bump in a static URL (`/v1` → `/v2`) needs
   re-entry; publishers see it as breaking.
2. **Bind SQL `database` and `username`?** **No.** They don't change which server receives the password;
   binding them would force re-entry for harmless edits.
3. **Grace period, trust on first use or an admin switch for unbound secrets?** **No.** Fail closed; the
   plugin is pre-release and a switch would reopen the hole.
4. **Allow a stronger transport without re-entry** (turning skip-verify off, `disable` → `verify-full`)?
   **No.** Exact match keeps one simple rule; the change is rare and re-entry is cheap.
5. **Rename keys or keep them?** **Rename** to `bound.*` (revision 2): an older or rolled-back build then
   sends nothing instead of the envelope JSON (T17). Grafana's configured/Reset state works with any key
   name.
6. **Bind the client certificate?** **Yes**, its digest (`clientCertDigest`, revision 21; §7 R2): a
   gateway can route tenants by it. The client key is never sent, but presenting it authenticates, so it
   **is** bound too, as `bound.tlsClientKey` (revisions 27–28, §6.4). On `oauth2` connections a client
   certificate is refused instead (RFC 0008's `oauth2_client_cert`, revision 28): binding it there
   kept producing composition findings, so that combination is cut to the `RFC backlog`.
7. **Refuse or strip a credential on a redirect outside the binding?** **Refuse**, as RFC 0008: a
   silently unauthenticated follow-up hides the problem. Revision 30 goes further: **every** redirect
   of a credential-bearing request is refused (`credential_redirect`), inside the binding too, because
   the in-prefix rules kept drawing findings; following them safely is in the `RFC backlog` (#70).
8. **A `jsonData` display copy of the bindings?** **No** (revision 2): it can be forged to hide a
   warning; the editor asks the backend (`credential-status`).
9. **Bind secret-field positions before RFC 0008's placements?** **Yes**, as observed positions
   (`secretPositions`), with R5 recorded.
10. **Bind every non-secret connection field (`configDigest`) or only the base URL?** **Every field**, as
    RFC 0008: tenants are also routed through request query values, headers and bodies, which the base
    URL can't show. Cost: any field change needs credentials re-entered.
11. **Rollback without the purge** (R6). **Decided** (revision 27, under the owner's rule of 2026-12-23:
    stricter on security, least privilege). This draft takes the strongest option that
    stays least-privilege: old keys refuse the connection on the new build, the purge is the documented
    upgrade step and rollback prerequisite, and automated purging is rejected (§10 alternative 9). If
    the owner prefers to grant the app `datasources:write` for an automatic purge, §6.7 changes. Reason:
    old keys fail closed on the new build, so the purge only removes inert data; granting the app write
    on every datasource would widen its privilege for no security gain.
12. **Publisher changes within the bound base** (R3). **Decided strict** in revision 19 after review
    showed a publisher could drop a routing secret from a request: every request template that uses a
    credential is bound (`templatesDigest`, §6.1) and changing one needs re-entry. Requests that use no
    credential stay free to change. Final (revision 27): the stricter option is kept, as in RFC 0008.
13. **Bind the values callers pick for parameters of credential-bearing requests?** **No** (revision 23),
    with the stricter pieces kept: base-URL query keys are bound on the first request as on every hop,
    whatever renders them; parameter definitions, defaults included, are in `templatesDigest`; a redirect
    keeps the initial request's complete query. Binding every rendered value would make each query with
    a variable (a search term, a resource id, the time range) need re-entry, i.e. credentials couldn't
    be used by queries at all; a parameter's value is the request content the admin delegated to query
    users by entering the credential for the bound templates (R7). **Decided** (revision 27): this is not a
    finding but a limit of the feature, listed in R7; the destination, positions and templates stay
    bound, so a caller-chosen value can't move a credential to another host or position.

## 15. Review log

| #   | Reviewer                                                                                                                                                                                                                                                                                                         | Finding                                                                                                                                                                                                              | Resolution                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (H1)                                                                                                                                                                                                                                                                                          | A check inside `vars.lookup` misses bodies, SQL parameters, `setAuth`, the query-string API key, the SQL endpoint and the health check; it can't see the final URL                                                   | Plain fields removed; opaque `BoundSecret` with one recording accessor; one check at `doJSON`; SQL check in `FromSettings`; lint test (§6.3–§6.5, T8)                                                                                                                                                                                                                                                                                                                                                                                                                |
| 2   | security-architect (H2)                                                                                                                                                                                                                                                                                          | Secret fields can still appear in a template base URL or path, putting the secret into the binding and letting a publisher pick the host                                                                             | Secret references in `url.value` and `path` refused in phase 1 (§6.2, T9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 3   | security-architect (H3)                                                                                                                                                                                                                                                                                          | Cross-origin `307`/`308` re-sends a body; `CheckRedirect` can't know which credentials a request carries                                                                                                             | Used set in the request context; outside hops refused; cross-origin `307`/`308` with a body refused (§6.4, T10, gate e)                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 4   | security-architect (M1)                                                                                                                                                                                                                                                                                          | "The manifest's current position" is ambiguous for drafts                                                                                                                                                            | Destination and positions come from the manifest passed to `buildRequest` (§6.4, T13)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 5   | security-architect (M2)                                                                                                                                                                                                                                                                                          | The `jsonData` display copy can be forged; the copy trained admins to re-bind to the attacker's host                                                                                                                 | Display copy dropped; `credential-status` resource for writers; Restore address as primary action; move confirmation (§6.6, §8, T11, T12, Q8)                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 6   | security-architect (M3), system-design (H1)                                                                                                                                                                                                                                                                      | The editor can't hash a stored CA; transport must be what the SDK resolves                                                                                                                                           | RFC 0008's CA re-entry rule for every credential; transport from resolved options and `tlsAuthWithCACert` (§6.1, §6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 7   | security-architect (M4), system-design (L14)                                                                                                                                                                                                                                                                     | `position: any` for secret fields lets a publisher move them into the query string                                                                                                                                   | Observed positions bound via `secretPositions`; `Compare` marks changes breaking; R5 (§6.1, §6.8, Q9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 8   | security-architect (M5), system-design (H3)                                                                                                                                                                                                                                                                      | Template URLs can't be judged at publish; `compareAuth` ignores `apiKey.in`/`name`; no TS twin; defaults; conflict with RFC 0008's classification                                                                    | Any template string or used default change breaking; canonical static comparison; apiKey comparator; Go/TS parity; supersedes RFC 0008 here (§6.8, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                             |
| 9   | security-architect (L1)                                                                                                                                                                                                                                                                                          | Go's `encoding/json` is case-insensitive, keeps the last duplicate, ignores unknown keys; syntax errors echo bytes                                                                                                   | Strict parser, JCS input only, fixed errors, differential fuzzing (§6.1, T15)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 10  | security-architect (L2), system-design (L12)                                                                                                                                                                                                                                                                     | `$__env{…}` inside the JSON string isn't escaped                                                                                                                                                                     | Whole envelope in one variable; generator prints it; duplicate-key rejection (§6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| 11  | security-architect (L3), system-design (L11)                                                                                                                                                                                                                                                                     | Query errors shown to viewers quote bound addresses                                                                                                                                                                  | Query errors give key and reason only (§8, T18)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 12  | security-architect (L4), system-design (M6)                                                                                                                                                                                                                                                                      | `SecretInput` would show the envelope; `setJsonData`/`setSecret` lose updates                                                                                                                                        | `SecretInput` shows `secret` only; `updateBound` single update (§6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 13  | security-architect (L5), system-design (H2)                                                                                                                                                                                                                                                                      | Envelope shape and reason names differ from RFC 0008; RFC 0008 refuses what this RFC binds                                                                                                                           | Same flat schema and field names; shared vocabulary; differences documented as deliberate; amendments listed for #74 (§6.1, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 14  | system-design (H4)                                                                                                                                                                                                                                                                                               | Phase 1 HTTP-only breaks SQL because `password` is shared                                                                                                                                                            | HTTP and SQL ship together in phase 1 (§12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 15  | system-design (H5)                                                                                                                                                                                                                                                                                               | Raw string fields still feed readers that would send the whole envelope                                                                                                                                              | Same fix as row 1                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 16  | system-design (M8)                                                                                                                                                                                                                                                                                               | The connections-list badge can't see `secureJsonFields`                                                                                                                                                              | Badge dropped; non-goal (§4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 17  | system-design (M9)                                                                                                                                                                                                                                                                                               | Rollback: an older build reads an envelope under the old key as a raw secret                                                                                                                                         | New `bound.*` keys; release note (§6.1, T17, Q5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 18  | system-design (M10)                                                                                                                                                                                                                                                                                              | Connection strings: the target is only known after parsing                                                                                                                                                           | Editor uses RFC 0002's `sql/effective`; generator uses its parser fixtures (§6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 19  | system-design (L13)                                                                                                                                                                                                                                                                                              | The alert has no causing field after a publish; the info line repeats "Calls"                                                                                                                                        | `Alert` at the top of the fieldset; "Calls" line becomes the destination line (§8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 20  | system-design (L15)                                                                                                                                                                                                                                                                                              | Tests: single update, CA re-entry, no raw reads, SQL "no dial" needs a TCP trap                                                                                                                                      | Added (§9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 21  | system-design (M7)                                                                                                                                                                                                                                                                                               | Secret fields in URL templates make `apiBase` uncomputable in the browser                                                                                                                                            | Same fix as row 2                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 22  | rfc-consistency-reviewer                                                                                                                                                                                                                                                                                         | "phase 4" left over after phases were renumbered; AUTH-BIND-10 in phase 2 while phase 1 refuses raw sample secrets                                                                                                   | Phase 3 in §6.1 and R5; generator part of AUTH-BIND-10 in phase 1, docs in phase 2 (§12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 23  | rfc-consistency-reviewer                                                                                                                                                                                                                                                                                         | `unbound` state vs `credential_unbound`; U1 and §8 Save & test copy differ; glossary canonical URL vs §6.4 query                                                                                                     | Unified names and copy; glossary names both modes                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 24  | rfc-consistency-reviewer                                                                                                                                                                                                                                                                                         | Off-by-one citations (`httpclient.go`, `endpoint.go`, `ConfigEditor.tsx`), missing path for `settingsUpdaters.ts`; T2 and §6.3 requirement IDs; `header:<lower-case name>` in AUTH-BIND-04                           | Fixed                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 25  | rfc-consistency-reviewer                                                                                                                                                                                                                                                                                         | Restore address can't tell a writer's edit from a publish, nor recover template field values from `apiBase`                                                                                                          | Restore offered only for `input`-URL connections; otherwise Re-enter (§8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 26  | Codex (P1)                                                                                                                                                                                                                                                                                                       | A reused SQL pool skips `FromSettings`, so a later query can bind a `secret` field never checked against the destination                                                                                             | Every SQL query checks its own used set against the instance endpoint before execution; warmed-pool test (§6.5, §9)                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| 27  | Codex (P1)                                                                                                                                                                                                                                                                                                       | Old keys are kept, so a rolled-back build sends them unchecked to a moved destination; the rollback-safety claim was wrong                                                                                           | Old keys reset by the editor on any save and by a purge tool; purge is the upgrade step and a rollback prerequisite with a test; claim corrected; R6 (§6.1, §6.7, T17)                                                                                                                                                                                                                                                                                                                                                                                               |
| 28  | Codex (P2)                                                                                                                                                                                                                                                                                                       | Save & test is callable with `datasources:query` and `CheckHealth` doesn't authorize further, so address-bearing health messages leak bound tenant paths                                                             | Save & test messages are value-free like query errors; addresses only from `credential-status`; query-only health test (§8, T18, §9). Also repaired U1–U3 text damaged by the revision 3 edit                                                                                                                                                                                                                                                                                                                                                                        |
| 29  | Copilot ([4997067936](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997067936), security)                                                                                                                                                                                               | Per-connection SOCKS proxy enablement is writer-controlled                                                                                                                                                           | `proxy` bound in the transport; `proxy_changed` (§4, §6.1, §6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 30  | Copilot ([4997067960](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997067960), security)                                                                                                                                                                                               | Retained old keys make rollback unsafe after a URL-only edit                                                                                                                                                         | 852907b purge plus, now, old keys refuse the connection on the new build; automated purge rejected (least privilege); R6 left for the owner (§6.7, §14 Q11)                                                                                                                                                                                                                                                                                                                                                                                                          |
| 31  | Copilot ([4997067986](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997067986), security)                                                                                                                                                                                               | Base-URL query routing parameters were dropped from the binding                                                                                                                                                      | Base query kept and canonicalised in `apiBase`; `configDigest` binds request-routed tenants (§6.1, §6.4, Q10)                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 32  | Copilot ([4997068008](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068008))                                                                                                                                                                                                         | Prefix match lets `/api` → `/api/other` keep working                                                                                                                                                                 | Rendered base must equal `apiBase` exactly; requests then checked against it (§6.4 rule 1)                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 33  | Copilot ([4997068037](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068037), security)                                                                                                                                                                                               | Same-prefix redirect can move a header-only secret into the URL                                                                                                                                                      | RFC 0008's bounded decoding guard on every hop, in phase 1 (§6.4, `secret_in_redirect`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 34  | Copilot ([4997068064](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068064), security)                                                                                                                                                                                               | SQL Server login routing and reconnects dial outside `sqlTarget`                                                                                                                                                     | Every driver dial compared with `sqlTarget`; routed-login and reconnect trap tests (§6.5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 35  | Copilot ([4997068082](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068082), security)                                                                                                                                                                                               | Reused SQL pool skips the check                                                                                                                                                                                      | Already fixed in 852907b (row 26)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 36  | Copilot ([4997068104](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068104), security)                                                                                                                                                                                               | Connection-string passwords aren't bound to the separately writable CA                                                                                                                                               | Strings no longer exempt: `bound.connectionString` envelope with transport; CA-only change test (§4, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 37  | Copilot ([4997068120](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068120), security)                                                                                                                                                                                               | Save & test exposes bound addresses to query-only callers                                                                                                                                                            | Already fixed in 6ee9b47 (row 28)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 38  | Copilot ([4997068143](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068143))                                                                                                                                                                                                         | No position for the SQL password; header case not normalised                                                                                                                                                         | `sql-login` position; all header positions lower-case (§6.1)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 39  | Copilot ([4997068161](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068161))                                                                                                                                                                                                         | JCS-only parser rejects RFC 0008's documented non-JCS example                                                                                                                                                        | Amendment: RFC 0008 writes JCS; nothing shipped, so no migration; examples become vectors (§6.1, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 40  | Copilot ([4997068184](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068184))                                                                                                                                                                                                         | Key sets differ between HTTP, SQL and OAuth2 envelopes                                                                                                                                                               | Explicit required key sets table (§6.1)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 41  | Copilot ([4997068204](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068204))                                                                                                                                                                                                         | Unexported `use` is unusable across packages; presence and redaction need value-free operations                                                                                                                      | Closed interface: `Use`, `Present`, `Binding`; model-owned redactor and `ContainsCredential`; lint pins the method set (§6.3)                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 42  | Copilot ([4997068224](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068224), security)                                                                                                                                                                                               | Save & test succeeds without reaching `doJSON`                                                                                                                                                                       | Binding preflight before any health result (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 43  | Copilot ([4997068256](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068256))                                                                                                                                                                                                         | RFC 0008's path rule breaks `a%2Fb` requests                                                                                                                                                                         | Credential path rule: exact prefix, dot-segments refused in any spelling, encoded separators allowed after the prefix; OAuth2 keeps its stricter rule (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                         |
| 44  | Copilot ([4997068281](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068281))                                                                                                                                                                                                         | HTTP editor has no CA controls                                                                                                                                                                                       | HTTP TLS section in phase 1 (§6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 45  | Copilot ([4997068299](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068299))                                                                                                                                                                                                         | `boundAddress` lacks the scheme                                                                                                                                                                                      | Complete canonical `apiBase` returned (§6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 46  | Copilot ([4997068328](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997068328))                                                                                                                                                                                                         | `sql/effective` is admin-only and string connections are read-only                                                                                                                                                   | String-provisioned credentials are provisioning-only (§6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 47  | Copilot (PR summary of round 1, item 7, security)                                                                                                                                                                                                                                                                | An old key can be re-added by provisioning or the API after a one-time purge                                                                                                                                         | The purge runs as the last step immediately before rollback with datasource writes frozen, then a dry run must report zero old keys; test for a re-added key (§6.7)                                                                                                                                                                                                                                                                                                                                                                                                  |
| 48  | Copilot (PR summary of round 1, item 10)                                                                                                                                                                                                                                                                         | R3 needs an explicit owner decision, as in RFC 0008                                                                                                                                                                  | Recorded as §14 Q12 with the draft's position; items 1–9 of the summary are rows 29–46                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 49  | Codex (P2)                                                                                                                                                                                                                                                                                                       | A static base-URL query change (`?tenant=a` → `?tenant=b`) stops connections but wasn't breaking                                                                                                                     | `Compare` and `compareManifests` compare the canonical base-URL query too; shared fixture (§6.8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 50  | Codex (P2)                                                                                                                                                                                                                                                                                                       | SQL checks compared only target and transport, not `configDigest`, though SQL templates read non-secret fields                                                                                                       | Every used SQL credential's `configDigest` (and `proxy`) checked before execution, reused pools included; negative test (§6.5, §9)                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 51  | Codex (P2)                                                                                                                                                                                                                                                                                                       | The preflight required envelopes for optional secret fields never set                                                                                                                                                | Stored envelopes always checked; missing ones fail only for the active auth credential, required fields or fields the health request uses; test for an unset optional secret (§6.4)                                                                                                                                                                                                                                                                                                                                                                                  |
| 52  | Copilot round 2 ([4997125242](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997125242))                                                                                                                                                                                                 | Re-entry confirmation shows only the address, so a TLS downgrade gets authorised unseen                                                                                                                              | Destination line shows scheme, verification, server name and proxy; re-entry that weakens or changes transport needs a confirmation naming it; TLS-only test (§8)                                                                                                                                                                                                                                                                                                                                                                                                    |
| 53  | Copilot round 2 ([4997125170](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997125170), [4997125197](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997125197), [4997125216](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997125216)) | Tenant routing via config fields, a model-owned redaction API, the scheme in `boundAddress` (reviewed 6ee9b47)                                                                                                       | Already fixed in 19c4810: `configDigest` (row 31), closed interface with model-owned redactor (row 41), full canonical `apiBase` (row 45)                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 54  | Copilot round 2 PR comment, item 1 (security)                                                                                                                                                                                                                                                                    | Repeated base-query keys (`?tenant=a&tenant=b`) pass a presence check                                                                                                                                                | Each bound key's complete ordered value list must match exactly, first request and every hop; tests (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 55  | Copilot round 2 PR comment, item 2                                                                                                                                                                                                                                                                               | `credential-status` lacks the bound transport the downgrade confirmation needs                                                                                                                                       | Returns `boundTransport` and `currentTransport` (non-secret); confirmation uses the backend comparison; reload test (§6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 56  | Copilot round 2 PR comment, item 3                                                                                                                                                                                                                                                                               | Status states omit `config_changed`, `proxy_changed`, `legacy_credentials_present`                                                                                                                                   | `states` is a list of every mismatch over the full reason set (§6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 57  | Copilot round 3 ([4997176080](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997176080), security)                                                                                                                                                                                       | A `bound.connectionString` redacts the whole string, not the embedded password echoed alone                                                                                                                          | The model-owned redactor also registers the parsed password and encodings, with RFC 0002's short-secret and fragment handling; regression test (§6.3)                                                                                                                                                                                                                                                                                                                                                                                                                |
| 58  | Copilot round 3 ([4997176191](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997176191), security)                                                                                                                                                                                       | Legacy `connectionString` missing from the old-key lists                                                                                                                                                             | Included in refusal, redaction, editor resets and purge detection, per service too; rollback tests (§6.3, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 59  | Copilot round 3 ([4997176044](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997176044))                                                                                                                                                                                                 | OAuth2 key set lacks `proxy` though §6.9 binds it                                                                                                                                                                    | `proxy` added to the OAuth2 key set and fixtures (§6.1)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 60  | Copilot round 3 ([4997176119](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997176119), security)                                                                                                                                                                                       | Go's redirect `Referer` carries a query credential in an unbound header                                                                                                                                              | `Referer` removed on every redirect when credentials are used; regression test (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 61  | Copilot round 3 ([4997175995](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997175995))                                                                                                                                                                                                 | AUTH-BIND-08 limited defaults to "used" fields and omitted field-set changes                                                                                                                                         | Row aligned with §6.8: any non-secret field added, removed or default changed is breaking; shared fixtures                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 62  | Copilot round 3 ([4997176096](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997176096), [4997176152](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997176152))                                                                                                 | Repeated base-query keys; missing status states (reviewed 555c10b)                                                                                                                                                   | Already fixed in a56613b (rows 54, 56)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 63  | Copilot re-review of revision 13, item 1                                                                                                                                                                                                                                                                         | Glossary says bound values drop the query; §6.1 keeps it in `apiBase`                                                                                                                                                | Glossary states credential envelopes keep the canonical base-URL query (RFC 0008's mode drops it)                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 64  | Copilot re-review of revision 13, items 2–3                                                                                                                                                                                                                                                                      | AUTH-BIND-02 and AUTH-BIND-11 acceptance criteria miss exact repeated query values, `Referer` removal and connection-string password redaction                                                                       | Added to both rows with their regression tests                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 65  | Copilot round 4 ([4997224425](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997224425))                                                                                                                                                                                                 | `LoadPluginSettings` has no manifest, so the parser can't pick a schema from the manifest kind                                                                                                                       | Schema chosen from the envelope (`apiBase` xor `sqlTarget`); kind compatibility checked against the manifest run, in the preflight and at the send site (`credential_kind_changed`) (§6.1)                                                                                                                                                                                                                                                                                                                                                                           |
| 66  | Copilot re-review of revision 15                                                                                                                                                                                                                                                                                 | No regression test for the no-reload kind revert; `credential_kind_changed` missing from the reason list and the metric                                                                                              | Test added (§9); reason added to §6.9's vocabulary and `entire_secret_refused_total`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 67  | Copilot round 5 ([4997269826](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4997269826), security)                                                                                                                                                                                       | A secret field can route (tenant key in a header); replacing only it redirects a retained token, since `configDigest` excludes secrets                                                                               | `setId` shared by every envelope of one credential set; every credential a request uses must match; replacing one means re-entering all; regression test (§6.1)                                                                                                                                                                                                                                                                                                                                                                                                      |
| 68  | Codex (P2)                                                                                                                                                                                                                                                                                                       | `oauth2Client` joins the credential set but its exact key set lacks `setId`                                                                                                                                          | `setId` added to the OAuth2 key set and RFC 0008 amendments; OAuth2 plus routing-secret test (§6.1, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 69  | Copilot re-review of revision 17, item 1 (security)                                                                                                                                                                                                                                                              | A publisher can replace a routing secret with a literal, dropping it from the used set so the set check passes                                                                                                       | `templatesDigest` binds every request template that uses a credential; `request_changed`; `Compare` breaking; Q12 decided strict (§6.1, §6.8, §14)                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 70  | Copilot re-review of revision 17, item 2 (security)                                                                                                                                                                                                                                                              | OAuth2 set membership end to end, including cached tokens                                                                                                                                                            | `setId` in the OAuth2 key set (row 68); tokens carry their client envelope's `setId` into the used set (§6.1)                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 71  | Copilot re-review of revision 17, item 3                                                                                                                                                                                                                                                                         | Save & test preflight doesn't check set consistency                                                                                                                                                                  | All stored envelopes must share one `setId` in the preflight; tests without and with a health request (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 72  | Codex (P1, security)                                                                                                                                                                                                                                                                                             | OAuth2 key set lacks `templatesDigest`, so a publisher can still drop a routing secret and send the token                                                                                                            | `templatesDigest` added to the OAuth2 key set and amendments; checked for cached and fresh tokens; test (§6.1, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 73  | Copilot re-review of revision 20 (PR comment, P2)                                                                                                                                                                                                                                                                | AUTH-BIND-08's acceptance omits that credential-bearing template changes are breaking                                                                                                                                | AUTH-BIND-08 now lists template and parameter-definition changes and accepts on both being breaking and refused (revision 21)                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 74  | Copilot re-review of revision 20 (PR comment, P2)                                                                                                                                                                                                                                                                | §9 has no OAuth2 `templatesDigest` regression                                                                                                                                                                        | §9 revision 21 test: template change refused with a cached and a fresh token before any upstream call                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 75  | Codex (P1, security) and Copilot (P1, security), line 241                                                                                                                                                                                                                                                        | A publisher changes only a parameter `default` rendered into a routing header; every digest still matches                                                                                                            | Parameter definitions (key, type, default, required, options) are part of `templatesDigest`; `Compare` breaking; T21; test (§6.1, §6.8, §9)                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 76  | Copilot (P1, security), line 129                                                                                                                                                                                                                                                                                 | A writer replaces only the client certificate and key; a gateway routing by certificate gets the retained token                                                                                                      | `clientCertDigest` in HTTP, SQL and OAuth2 envelopes, `tls_changed`; stored-certificate re-entry rule; HTTP TLS section gets certificate fields; non-goal and R2 revised; T20 (§4, §6.1, §6.4, §6.6, §7)                                                                                                                                                                                                                                                                                                                                                             |
| 77  | Copilot (P1, security), line 221                                                                                                                                                                                                                                                                                 | The Basic username (`jsonData.username`) isn't in `configDigest`; a gateway routing by username gets the password                                                                                                    | `basicUser` bound in HTTP envelopes, `config_changed`; T20; test (§6.1, §6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 78  | Copilot (P2), line 367                                                                                                                                                                                                                                                                                           | Preflight omits the `setId` comparison                                                                                                                                                                               | Already in the preflight since revision 19 (b6640b3: "all stored envelopes must share one `setId`", both cases tested); no change                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 79  | Copilot (P2), line 210                                                                                                                                                                                                                                                                                           | OAuth2 key set lacks `setId`, and RFC 0008 forbids secret fields on `oauth2` (`oauth2_secret_field`), so the mixed-set promise is inconsistent                                                                       | Decided the stricter way: RFC 0008's prohibition stays, the mixed-set promise and its test are removed, `oauth2Client` carries no `setId`; a test asserts the prohibition (§6.1, §6.9)                                                                                                                                                                                                                                                                                                                                                                               |
| 80  | Copilot (P2, [4998078912](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998078912))                                                                                                                                                                                                     | OAuth2 exact key set omits RFC 0008's `manifest`                                                                                                                                                                     | `manifest` added to the OAuth2 key set and the §6.9 amendments; strict-parser test (§6.1, §9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 81  | Copilot (P1, security, [4998078946](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998078946))                                                                                                                                                                                           | `configDigest` hashes `typed` values, so `"1"` and `" 1 "` digest alike while the query text differs                                                                                                                 | `configDigest` hashes each field's stored representation (no trimming or typing); RFC 0008 amendment; representation-only test (§6.1, §6.9, §9)                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 82  | Copilot (P1, security, [4998078975](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998078975))                                                                                                                                                                                           | A same-prefix redirect can change a connection-derived query value outside `apiBase`                                                                                                                                 | Every redirect hop must keep the initial request's complete query (all keys, ordered value lists), else `redirect_outside_api_base`; trap-server tests (§6.4, AUTH-BIND-02, §9)                                                                                                                                                                                                                                                                                                                                                                                      |
| 83  | Copilot (P1, security, [4998079007](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998079007))                                                                                                                                                                                           | Reserved/undeclared-param fix isn't a phase-1 prerequisite                                                                                                                                                           | SEC-FR-11 (#81, 210c541) is already on `mvp`; recorded as a hard prerequisite in §13 with two regressions in §9                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 84  | Codex (P1, security, [4998490018](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998490018))                                                                                                                                                                                             | `configValue` falls back to the manifest default when the stored value is `""` or `null`, but `configDigest` records the stored value only, so a default-only publish moves `X-Tenant: ${config.tenant}`             | Every declared field's default is always in the `configDigest` preimage (`{key, type, stored, default}`, `stored` omitted when absent); default-only tests for `""`, `null` and absent; T22; RFC 0008 amendment (§6.1, §6.8, §6.9, §9, AUTH-BIND-01, AUTH-BIND-08)                                                                                                                                                                                                                                                                                                   |
| 85  | Copilot (P1, security, [4998513399](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998513399), [4998513448](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998513448))                                                                                           | `configDigest` doesn't bind a connection field's type, which `value`/`typed` use to render bodies                                                                                                                    | Effective type of every declared field (secret fields too) in the preimage; type-only runtime regression; `Compare` already breaking (`compare.go:129`) (§6.1, §6.8, §9, AUTH-BIND-08)                                                                                                                                                                                                                                                                                                                                                                               |
| 86  | Copilot (P1, security, [4998513342](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998513342), [4998513588](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998513588); PR comment item 2)                                                                        | SQL per-query check compares `configDigest` only, not `templatesDigest`; AUTH-BIND-05 omits it                                                                                                                       | Pool-open and per-query checks compare `templatesDigest` and `setId` too, before `db.Query`, new or reused pool; statement-only negative test; T23 (§6.5, §9, AUTH-BIND-05)                                                                                                                                                                                                                                                                                                                                                                                          |
| 87  | Copilot (P1, security, [4998513534](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998513534); PR comment item 1)                                                                                                                                                                        | Caller-supplied parameter values route a credential-bearing first request to another tenant                                                                                                                          | **Partly accepted.** Base-query keys are bound on the first request whatever renders them, with a first-hop trap test; `templatesDigest` also checked at the send site. Binding every caller value **rejected**: it would make credentials unusable by any query with a variable; values within the bound destination are the request content the admin delegated (R7, §14 Q13, owner decision; thread left open) (§6.4, AUTH-BIND-02)                                                                                                                               |
| 88  | Copilot (P2, [4998513640](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998513640); PR comment item 4)                                                                                                                                                                                  | Envelope example omits required keys; SQL form only described                                                                                                                                                        | Complete HTTP and SQL examples with every required key, used as parser vectors (§6.1, glossary)                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 89  | Copilot (P2, [4998513690](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4998513690); PR comment item 5)                                                                                                                                                                                  | T20 and T21 lack the requirement column                                                                                                                                                                              | AUTH-BIND-03 and AUTH-BIND-08 added; rows ordered after T19 (§7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 90  | Claude (self-check, revision 23)                                                                                                                                                                                                                                                                                 | §14 Q6 still said the client certificate isn't bound, contradicting revision 21                                                                                                                                      | Q6 updated to `clientCertDigest` (§14)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 91  | Copilot ([4999179271](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4999179271))                                                                                                                                                                                                         | AUTH-BIND-01 said "a JCS envelope envelope"                                                                                                                                                                          | Duplicated word removed (revision 24)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 92  | Copilot (security, [4999179324](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4999179324))                                                                                                                                                                                               | AUTH-BIND-07's acceptance omitted the client-certificate fields and their re-entry rule, so the requirement could be marked done without them                                                                        | AUTH-BIND-07 now names the client certificate and key fields and the re-entry rule, with an RTL test in its acceptance (revision 24)                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 93  | Copilot ([4999179407](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4999179407))                                                                                                                                                                                                         | PR description named revision 21                                                                                                                                                                                     | PR description and checklist synchronised with revision 24                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 94  | Copilot (security, [4999179467](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r4999179467))                                                                                                                                                                                               | §13 called SEC-FR-11 met, but the reviewed tree had no `pkg/plugin/params.go`                                                                                                                                        | The claim is true on `mvp` (210c541, #81); the branch was behind, so `mvp` is merged into it in revision 24 and the reviewed tree now has the control; §13 says so                                                                                                                                                                                                                                                                                                                                                                                                   |
| 95  | Codex (P1 security, [5014562239](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5014562239))                                                                                                                                                                                              | A writer can switch `jsonData.authType` from `bearer` to `none`, dropping the routing `Authorization` header while a bound `secret` field is still sent                                                              | Every HTTP envelope binds the effective `authType`; a mismatch refuses with `auth_type_changed` before any network call; API-update regression (§6.1, AUTH-BIND-01, AUTH-BIND-03) — revision 25                                                                                                                                                                                                                                                                                                                                                                      |
| 96  | Copilot (security, [5014601935](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5014601935))                                                                                                                                                                                               | AUTH-BIND-07 named `tlsClientCert` and `tlsClientKey` as `jsonData` fields                                                                                                                                           | Only the `tlsAuth` flag is in `jsonData`; certificate and key are `secureJsonData` keys (§6.6, AUTH-BIND-07) — revision 25                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 97  | Copilot (security, HIGH, PR comment on 847880c, item 1)                                                                                                                                                                                                                                                          | The Save & test preflight did not compare the new HTTP `authType`, so a `bearer` → `none` update could pass with no health request or one that omits the secret                                                      | Preflight now matches every stored HTTP envelope against the current effective `authType`; no-health and health-omits-secret regressions added (§6, AUTH-BIND-01) — revision 26                                                                                                                                                                                                                                                                                                                                                                                      |
| 98  | Codex (P2, [5033298741](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5033298741)) and Copilot (MEDIUM, PR comment on 847880c, item 2)                                                                                                                                                   | The complete HTTP envelope example omitted the now-required `authType`, so the parser test vector was invalid                                                                                                        | `"authType": "bearer"` added to the example — revision 26                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 99  | RFC 0002 cross-check (dismissed in #62, 2026-12-23)                                                                                                                                                                                                                                                              | The RFC still defined `bound.connectionString`, its parsed-password redaction and its tests for a feature that will not be built                                                                                     | Removed; §6.9 records the dismissal, and AUTH-BIND-01 and AUTH-BIND-11 no longer mention connection strings — revision 26                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 100 | Copilot (security, HIGH, PR comment on 4f713a7, item 1)                                                                                                                                                                                                                                                          | A client-certificate-only request has an empty used set, so no destination or redirect check runs and a writer can retarget it to a host that trusts the certificate                                                 | The client key is a credential: stored as `bound.tlsClientKey` with destination and transport, used on every request of a connection with a client certificate; first-hop, redirect and preflight checks apply; trap-host retargeting test (§6, §8, §7 R2, AUTH-BIND-01) — revision 27                                                                                                                                                                                                                                                                               |
| 101 | Copilot (LOW, same comment, item 2)                                                                                                                                                                                                                                                                              | PR description still said revision 24                                                                                                                                                                                | Description updated to revision 27                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 102 | Codex (P2, [5035859076](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5035859076))                                                                                                                                                                                                       | An OAuth2 connection with a client certificate needs a second credential sharing a `setId` that `oauth2Client`'s exact key set excludes, and the HTTP envelope's `authType` excludes `oauth2`                        | **Cut**: the client-certificate area produced findings in rows 76, 92, 96, 100 and this round, so the composition is removed rather than patched. `oauth2` connections refuse any client certificate (RFC 0008's `oauth2_client_cert`, extended to `tlsAuth`, `tlsClientCert`, raw `tlsClientKey` and `bound.tlsClientKey`); `clientCertDigest` dropped from the OAuth2 amendments; a `bound.*` envelope on an `oauth2` connection is `auth_type_changed`; tests; OAuth2 client-certificate binding left to the `RFC backlog` (§4, §6.1, §6.9, §14 Q6) — revision 28 |
| 103 | Codex (P2, [5035859087](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5035859087)) and Copilot (HIGH, PR comment on ceb3d15, item 1)                                                                                                                                                     | AUTH-BIND-07 still wrote the key to `secureJsonData.tlsClientKey`, which §6.4 refuses                                                                                                                                | AUTH-BIND-07 writes only `bound.tlsClientKey` from the HTTP and SQL editors and resets the raw key, with RTL acceptance; §6.6 covers the SQL editor too — revision 28                                                                                                                                                                                                                                                                                                                                                                                                |
| 104 | Copilot (HIGH, PR comment on ceb3d15, item 2)                                                                                                                                                                                                                                                                    | Raw `tlsClientKey` was called an old key but missing from the reset and purge lists, so it could survive the upgrade and serve a rollback build                                                                      | `tlsClientKey` in one shared `legacySecretKeys` list used by detection, refusal, redaction, editor reset, purge and report; raw-key rollback trap test (§6.1, §6.7, §9, AUTH-BIND-01, AUTH-BIND-10, AUTH-BIND-11) — revision 28                                                                                                                                                                                                                                                                                                                                      |
| 105 | Copilot (MEDIUM, PR comment on ceb3d15, item 3)                                                                                                                                                                                                                                                                  | The key envelope's `positions` and how the TLS builders call `Use` were unspecified                                                                                                                                  | Reserved `tls-client-auth` position (exact `positions`, refused for any other key); `clientOptions` and `verifyFullConfig` take the key only through `Use`, discarding the SDK's raw read; every request with a client certificate records it; `TLSClientKey` plain field removed; fixtures and tests (§6.1, §6.3, §6.4, AUTH-BIND-04, AUTH-BIND-12) — revision 28                                                                                                                                                                                                   |
| 106 | Copilot (same comment, closing note)                                                                                                                                                                                                                                                                             | Glossary, §4 non-goal and §14 Q6 still said the client key isn't bound; the SQL connection settings still store it raw                                                                                               | Glossary, §4, §7 assets, R2 and Q6 corrected; `sql-connector.md` notes the proposed move to `bound.*` envelopes — revision 28                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 107 | Codex (P2, [5037641137](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5037641137))                                                                                                                                                                                                       | `sqlTarget` used the plain `defaultPorts` table, but `FromSettings` dials ClickHouse on the TLS default 9440, so a port-less TLS ClickHouse connection would be refused (`sql_target_changed`)                       | Confirmed on `mvp` (`DefaultPort(driver, withTLS)`, `defaultSqlPort(driver, tlsMode)`). `sqlTarget` binds the effective TLS-aware port, same helpers in Go and TypeScript; fixtures for ClickHouse without a port under every TLS mode (§6.1, AUTH-BIND-05) — revision 29                                                                                                                                                                                                                                                                                            |
| 108 | RFC 0008 cross-check (merged in #74, 2026-12-23)                                                                                                                                                                                                                                                                 | §6.9's amendments to RFC 0008 were to be posted on #74, now merged                                                                                                                                                   | This RFC is the amendment: its epic step records them on RFC 0008 (§6.9); references updated — revision 29                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 109 | Codex (P1, [5039411204](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5039411204))                                                                                                                                                                                                       | A same-prefix `301`/`302`/`303` turns a bound POST into a GET and drops a tenant-routing body while keeping the credential                                                                                           | Confirmed (Go rewrites the method and drops the body). Fifth finding on in-prefix redirects (rows 33, 60, 67, 82), so cut, not patched: every redirect of a credential-bearing request is refused (`credential_redirect`), same prefix included; the in-prefix rules are removed; following redirects with a method/body check goes to the `RFC backlog` (#70) (§6.4, §9, §14 Q7, AUTH-BIND-02) — revision 30                                                                                                                                                        |
| 110 | Codex (P2, [5039411215](https://github.com/yesoreyeram/grafana-entire-app/pull/78#discussion_r5039411215))                                                                                                                                                                                                       | The `oauth2Client` key set dropped RFC 0008's `requestDigest`                                                                                                                                                        | Fixed: the key set is RFC 0008's, `requestDigest` included with its preimage and check, plus `proxy` and `templatesDigest`; §6.9 says so (§6.1, §6.9) — revision 30                                                                                                                                                                                                                                                                                                                                                                                                  |
| 111 | Copilot (HIGH, security, PR comment on 0bdf518)                                                                                                                                                                                                                                                                  | §6.9 still let RFC 0008 govern OAuth2 in-prefix redirects, which keep query, method and body but allow a path change, so `/api/tenant-a` → `/api/tenant-b` forwards the access token; inconsistent with AUTH-BIND-02 | Fixed: every API redirect of an `oauth2` connection carrying a token is refused (`credential_redirect`), amending RFC 0008's merged redirect rule (§6.9, AUTH-SEC-07/08 hop rules replaced); in-prefix tenant-path switch test (§6.4) — revision 31                                                                                                                                                                                                                                                                                                                  |
