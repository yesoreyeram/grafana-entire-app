# RFC 0009: Credential destination binding for every secret

| Field          | Value                                                                                                                                                                                                          |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 1)                                                                                                                                                                                             |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                              |
| Created        | 2026-12-21                                                                                                                                                                                                     |
| Area           | security, auth, http, sql, ui                                                                                                                                                                                  |
| Requirements   | [auth-and-secrets.md](../requirements/auth-and-secrets.md) `AUTH-BIND-01`…`AUTH-BIND-11`, all `Proposed (RFC 0009)`                                                                                            |
| Related        | AUTH-FR-03, AUTH-FR-04, AUTH-NFR-01, AUTH-NFR-02, AUTH-NFR-07, SEC-FR-01, SEC-FR-02, SEC-FR-07, SEC-FR-09, REG-FR-04, SQL-FR-02; RFC 0001 (#61) §5.2, RFC 0002 (#62) §4.6, RFC 0004 (#69) §6.8, RFC 0008 (#74) |
| Backlog        | `RFC backlog` epic (#70), item "Credential destination binding for every secret", deferred by RFC 0008 (#74) §7 R1 and §14 Q5                                                                                  |
| Decision owner | Repository owner                                                                                                                                                                                               |

## 1. Summary

A connection's stored credentials (Basic password, bearer token, API key, `secret` connection fields,
SQL password) are sent to **whatever destination the connection's settings and the published manifest
name at the moment of the request**. Two people who never saw the secret can change that destination:

1. A **datasource writer** (anyone with `datasources:write` on the connection, for example through a
   team's "Edit" permission) can change the base URL of an `input`-URL connection, the tenant field of
   a `template` URL, the SQL host or port, or turn TLS verification off, and the next query sends the
   stored secret there. Grafana never shows them the secret, yet the plugin hands it to a host they
   chose.
2. A **manifest publisher** can change a `static` or `template` base URL, or move an API key from a
   header to the query string, and every connection that follows the manifest sends its secret to the
   new place on its next query. `Compare` doesn't even mark a changed static URL as breaking
   (`pkg/manifest/compare.go:157-172`).

RFC 0008 (#74) closes this for one credential, the OAuth2 client secret, by storing it in a
`secureJsonData` **envelope** together with the destination it was entered for. This RFC applies the
same idea to **every** credential:

- Each credential is stored as a **bound secret**: one `secureJsonData` value holding the secret and
  the **destination** (canonical API base with path prefix, or SQL driver, host and port), the
  **transport** (TLS verification, server name, CA digest or SQL TLS mode) and the **position**
  (Authorization header, API key header or query name) it was entered for (§6.1).
- The backend sends a bound secret only when the request matches all three, on the first request and
  on every redirect hop; otherwise the query fails **before any network call** with a value-free,
  actionable error (§6.3, §6.4).
- Because Grafana replaces a `secureJsonData` key whole and never returns it, **nobody can change a
  binding without re-entering the secret** (phase 0 gate a). Raw, unbound secrets are refused (fail
  closed), never used as before (§6.5).

**Expected value.** Credential owners (connection admins) get a guarantee they don't have today in
Entire or in Grafana generally: _the secret I typed goes only where I saw it go_. It removes the
residual risk RFC 0008 §7 R1 and RFC 0002 §4.6 had to accept, narrows what RFC 0004's publisher role
can do with credentials it never saw, and makes delegated datasource editing (Grafana team
permissions) safe for Entire connections. Platform teams gain an auditable rule. We'll know it works
when the negative tests in §9 (changed input URL, changed tenant field, static URL moved by a
publish, API key moved to the query, TLS verification turned off, SQL host changed, same-origin
redirect outside the path prefix, raw provisioned secret) all fail closed with no request reaching the
mock servers, and the e2e flow (enter secret, change URL, see the warning, re-enter) passes.

## 2. Glossary

| Term             | Meaning                                                                                                                                                                              |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Credential       | A `secureJsonData` value the runtime sends upstream: `password`, `token`, `apiKey`, `config.<key>` of a `secret` field. Not the TLS client key or CA (§4).                           |
| Bound secret     | A credential stored as a JSON envelope `{v, secret, dest, transport, position}` (§6.1).                                                                                              |
| Destination      | HTTP: the canonical API base (scheme, host, port, path prefix). SQL: `<driver>://<host>:<port>`.                                                                                     |
| Transport        | HTTP: TLS skip-verify flag, server-name override and CA digest. SQL: TLS mode and CA digest.                                                                                         |
| Position         | Where the credential goes in a request: `authorization` (Basic, Bearer), `header:<name>` or `query:<name>` (API key), or a `secret` field's declared placement (RFC 0008, phase 4).  |
| Canonical URL    | The URL form defined by RFC 0008 §6.3 (lower-case scheme and host, IDNA A-label, default port removed, no user info, query or fragment, path checked and not normalised), Go and TS. |
| Display copy     | `jsonData.credentialBindings`: the non-secret parts of every envelope, written by the editor so the UI can warn; **never trusted** by the backend.                                   |
| Connection admin | Someone who enters the connection's secrets. Grafana can't tell them apart from any other datasource writer; the envelope is what makes the difference.                              |

## 3. Motivation

### 3.1 How a credential reaches the network today

- `LoadPluginSettings` (`pkg/models/settings.go:59-72`) reads `password`, `token`, `apiKey` and every
  `config.<key>` raw from `DecryptedSecureJSONData`, with nothing recorded about where they may go.
- `baseURL` (`pkg/plugin/urlbuild.go:21-44`) takes the base URL from `jsonData`'s URL (`input`), from
  the manifest (`static`) or renders it from connection fields (`template`).
- `setAuth` (`pkg/plugin/runtime.go:261-272`) adds Basic, Bearer or the API key header to whatever
  request was built; `requestURL` (`runtime.go:220-222`) puts a query-string API key into the URL. A
  `secret` field reaches headers, query values and bodies through `vars.lookup` (`runtime.go:30`).
- `redirectPolicy` (`pkg/plugin/redirect.go:33-35`) keeps credentials on any **same-origin**
  redirect, whatever the path, and drops them on another origin.
- SQL: `pkg/sqlconn/endpoint.go` builds the endpoint from `jsonData.host`, `port` and `tlsMode`;
  `tlsMode: disable` (`endpoint.go:29`) sends the password unencrypted.

Nothing ties a secret to the place it was entered for.

### 3.2 Who can move it

| Actor                                                     | Can change                                                                                                                | Today's result                                                       |
| --------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------- |
| Datasource writer without the secret                      | `input` URL, `template` fields (tenant, region), SQL host/port/TLS mode, `tlsSkipVerify`, `serverName`, the CA, auth type | Next query sends the stored secret to the new host or in clear text. |
| Manifest publisher (RFC 0004 `manifests:publish`)         | `static`/`template` base URL, `auth.apiKey.in`/`name`, SQL `driver`, a `secret` field's placement (RFC 0008)              | Every following connection sends its secret to the new destination.  |
| Draft runner (RFC 0004 `drafts:run` plus datasource edit) | Same as publisher, for one run                                                                                            | RFC 0004 §6.8 gates it on `datasources:write`, which (1) has anyway. |

Grafana's built-in datasources share row 1: changing a Prometheus URL also redirects its stored Basic
password. That is why RFC 0002 §4.6 wrote "exactly as that caller can for any Grafana datasource
today" and accepted it. Entire is different in two ways that justify doing better: its connections
are **generic** (one plugin talks to any API, so "a writer pointed it somewhere else" is a normal
edit, not an exotic one), and its manifests are **live** (a publisher who never saw a secret moves it
for every connection at once).

### 3.3 Why now

RFC 0008 introduces the envelope, the canonical URL renderer and the editor flow for OAuth2. Doing the
other credentials now reuses all three while they're being built, before the plugin's first release
fixes a raw-secret storage format that would later need a migration. The plugin is pre-release
(RFC 0008 §12), so refusing unbound secrets costs a re-entry, not an outage for users.

## 4. Goals and non-goals

**Goals**

- G1. A credential is sent only to the destination, over the transport and in the position the person
  who entered it saw.
- G2. Changing any of the three requires re-entering the secret; nothing else (settings edit, API
  write, publish, draft) can.
- G3. One envelope format and one canonical URL renderer shared with RFC 0008.
- G4. Clear, value-free errors and editor warnings that say what changed and what to do.
- G5. Provisioning stays possible (a generator writes envelopes).

**Non-goals**

- Protecting a secret from someone who can **replace** it: they send their own secret, which is not a
  leak.
- Binding the TLS **client certificate and key**. They authenticate the TLS handshake and are never
  sent; a moved destination sees only the public certificate (§7 R2).
- Echo endpoints on the bound API (a path that reflects headers). Responses are redacted
  (AUTH-NFR-07, done in #65); RFC 0004 §6.8 covers changed drafts.
- Binding `database` or `username` for SQL: they don't change which server receives the password
  (§14 Q2).
- The secure SOCKS proxy: it's configured by the server admin, not per connection.
- OAuth2 (RFC 0008 owns `oauth2Client`) and SQL connection strings (RFC 0002: the string carries host
  and password together, so it is already bound, §6.7).

## 5. Use cases

- **U1. Delegated editing.** A platform team gives an app team "Edit" on the `billing-api` connection
  so they can tune timeouts. Someone changes the URL to `https://collector.example.net`. Save & test
  says "Credentials were entered for `api.billing.example.com/v2`; re-enter them to use
  `collector.example.net`." No request leaves Grafana.
- **U2. Static URL moved by a publish.** A publisher changes a SaaS manifest's static URL host. The
  publish dialog lists it as breaking: "12 connections send credentials to `api.vendor.com`; they stop
  until their credentials are re-entered."
- **U3. API key moved to the query string.** A publisher changes `auth.apiKey.in` to `query`. Connections
  refuse (`credential_position_changed`) instead of writing the key into upstream access logs.
- **U4. TLS downgrade.** A writer sets `tlsMode: disable` on a PostgreSQL connection. The password is
  not sent; the error says TLS changed since it was entered.
- **U5. Same-origin tenant hop.** A gateway at `gw.example.com/tenant-a/` redirects to `/tenant-b/`. The
  redirect is refused for a request that carries a bound credential.
- **U6. Provisioning.** An admin's provisioning file is generated by `scripts/provisioning.mjs`, which
  writes envelopes; a hand-written raw password fails Save & test with the expected JSON shape.

## 6. Proposal

### 6.1 The bound secret (AUTH-BIND-01)

Every credential key keeps its name (`password`, `token`, `apiKey`, `config.<key>`) and stores a JSON
envelope instead of the raw value:

```json
{
  "v": 1,
  "secret": "s3cr3t",
  "dest": "https://api.billing.example.com/v2",
  "transport": { "tlsSkipVerify": false, "serverName": "", "caDigest": "none" },
  "position": "authorization"
}
```

SQL credentials use `"dest": "postgres://db.internal:5432"` and
`"transport": { "tlsMode": "verify-full", "caDigest": "none" }`.

- `dest`: HTTP: the canonical **rendered** base URL (RFC 0008 §6.3 renderer, "bound value" mode: no
  query or fragment), so `template` fields such as a tenant are included. SQL: the driver, the
  lower-case IDNA host and the port with the driver's default filled in (`defaultPorts`,
  `endpoint.go:37`).
- `transport.caDigest`: `sha256:` plus lower-case hex of the CA PEM (`tlsCACert`) when the connection
  uses a custom CA, else `none` (RFC 0008's `caDigest`, same bytes).
- `position`: `authorization` for `password` (Basic) and `token` (Bearer); `header:<lower-case name>`
  or `query:<name>` for `apiKey`, from the manifest's `auth.apiKey`; for `config.<key>`, `any` until
  RFC 0008's placements land, then the canonical JSON of the field's `placement` (phase 4).
- The envelope is canonicalised with RFC 8785 (JCS) and limited to 8 KiB; the secret itself keeps
  today's limits.
- **One type, two users.** `pkg/models` gets `BoundSecret` with `Parse(raw) (BoundSecret, error)` and
  `Matches(want Binding) (reason string)`; RFC 0008's `oauth2Client` envelope adds its own fields
  (`tokenUrl`, `clientId`, `authDigest`) to the same type and naming (`caDigest`), so there is one
  parser, one fuzz target and one redaction rule.

**Display copy.** The editor also writes `jsonData.credentialBindings` =
`{ "<key>": { "dest", "transport", "position" } }` so the config editor and the app's connections list
can warn without the secret (§8). The backend **never** reads it for a decision; a test sets it to a
forged value and asserts the envelope still decides.

### 6.2 How the editor writes it (AUTH-BIND-07)

The config editor (`src/datasource/components/ConfigEditor.tsx`) already knows the published manifest
(`registry.manifests[name].current.manifest`, line 56) and the connection's settings. A new
`bindingFor(key, manifest, options)` in `src/shared/` computes `dest`, `transport` and `position` with
the shared canonical renderer (RFC 0008 §6.3) and returns `undefined` while a field it needs is empty.

- While the admin types a secret, `setSecret(key, value)` (`settingsUpdaters.ts`) stores the envelope,
  and **every change** to a field the binding uses (URL, template fields, `tlsSkipVerify`, `serverName`,
  CA, SQL host/port/TLS mode, auth type) rebuilds the envelopes still held in `secureJsonData` (typed in
  this session), so the saved envelope always matches the saved form. `bindingKeys(manifest)` lists
  those fields (shared with RFC 0008).
- A configured secret not typed in this session can't be rebuilt (Grafana doesn't return it). If a
  change would alter its binding, the editor shows the warning of §8 before save.
- If the binding can't be computed (empty template field), no envelope is written and the field says
  which value to fill in first.

### 6.3 HTTP runtime check (AUTH-BIND-02, AUTH-BIND-03, AUTH-BIND-04)

One function, `checkBinding(key, req, settings, manifest) error`, runs **after** `buildRequest` and
**before** the request is sent, for every credential the request carries (the auth type's key, and
every `config.<key>` secret the rendered request used, tracked by the `vars.lookup` call sites):

1. The envelope parses and has `v: 1` and every field, else `credential_unbound`.
2. `dest`: the request's canonical URL (RFC 0008 "actual destination" mode: query kept, fragment
   dropped, path checked) must have the same origin and start with `dest`'s path at a `/` boundary,
   else `credential_destination_changed`.
3. `transport`: `tlsSkipVerify`, `serverName` and the CA digest computed from the connection's
   current settings must equal the envelope's, else `credential_transport_changed`. An `http` scheme
   is part of `dest`, so an https→http change fails step 2.
4. `position`: the manifest's current position for that key must equal the envelope's, else
   `credential_position_changed`.

The checks run inside the accessor RFC 0008 introduces for secret values (`vars.secret(key, position)`),
so a secret can't be read into a request without them; until that accessor lands, phase 1 adds it for
the three auth types and `config.<key>` together. Failures are **downstream** errors (REL-FR-01) with
status 400, raised before `http.Client.Do`; no DNS lookup, no dial.

**Redirects** (AUTH-BIND-02). For a request carrying a bound credential, `redirectPolicy` checks each
hop's canonical URL against the same `dest` (origin and path prefix) and **refuses** a hop outside it
(`redirect_outside_binding`) instead of following it, same origin or not. Today's cross-origin
behaviour for requests without credentials (drop the auth headers, refuse secret-bearing URLs,
`redirect.go:36-41`) is unchanged.

**Drafts** (SEC-FR-09, AUTH-BIND-06). Draft runs get no exemption: a draft whose base URL, API key
position or field placement differs from what a credential was entered for is refused with the same
reason, even for a user who holds `datasources:write` (RFC 0004 §6.8). Testing a draft that changes the
destination uses a connection whose secret was entered for that destination.

### 6.4 SQL runtime check (AUTH-BIND-05)

`sqlconn.FromSettings` builds the `Endpoint`; before the driver opens a connection (and before a pool
is reused for a new settings version), the same `BoundSecret.Matches` compares the password's and every
bound `config.<key>` secret's `dest` (`<driver>://<host>:<port>`) and `transport` (`tlsMode`, CA digest)
with the endpoint. A mismatch refuses with the same reasons as HTTP and closes nothing that's in use
(the pool belongs to the old settings version and is disposed with it). A secret field bound as a SQL
parameter (`pkg/plugin/sql.go`, `sqlValue`) carries the SQL destination of the connection it was
entered on.

### 6.5 Unbound and legacy values (AUTH-BIND-01)

- A value that isn't a valid envelope is **refused** (`credential_unbound`), never used raw. There is
  no grace period, trust-on-first-use or admin override: the backend can't write settings, so it could
  never record a first use, and a switch would reopen the hole (§14 Q3).
- Save & test names each unbound key ("Password was saved before credentials were bound; reset it and
  enter it again") and the editor shows the same `Alert` (§8).
- Provisioning: `scripts/provisioning.mjs` writes envelopes for the sample connections, and the docs
  show the JSON shape. A hand-written raw value fails Save & test with the expected shape (never the
  value) in the message.

### 6.6 Publish review (AUTH-BIND-08)

`Compare` (`pkg/manifest/compare.go`) marks as **breaking** any change that would make bound
credentials stop: a changed origin or path prefix of a `static` or `template` base URL (today a same-type
URL change is only listed under `Changes`, `compare.go:167-171`), a change of URL type, a changed
`auth.apiKey.in` or `name`, and (phase 4) a changed `placement` of a `secret` field. The message says
why: "Base URL host changed (api.vendor.com → api2.vendor.com): connections with saved credentials stop
until the credentials are re-entered." The publish dialog already confirms breaking changes (REG-FR-04)
and, with RFC 0008 §8, counts the connections that follow the manifest. SQL `driver` changes are
already breaking (`compare.go:35`).

### 6.7 Interaction with other RFCs

- **RFC 0008 (#74).** Shares the envelope type, `caDigest`, the canonical renderer, `bindingKeys`,
  `vars.secret` and the editor flow. Whichever lands first builds them; the other reuses them. The
  `oauth2Client` envelope stays RFC 0008's, with this RFC's field names. RFC 0008's §7 R1 and §14 Q5
  are answered by this RFC. Phase 4 binds a `secret` field's placement once RFC 0008 phase 1 has landed.
- **RFC 0001 (#61).** Its per-service binding in `jsonData` protects against **registry editors**
  (who lack `datasources:write`). Envelopes protect against **datasource writers** too. Per-service keys
  (`services.<key>.password`) are envelopes with the service's own destination; the two compose.
- **RFC 0002 (#62).** `connectionString` already carries host and password together and is exempt.
  A separately stored `password` next to a string is an envelope bound to the string's target, which
  closes the retargeting gap §4.6 there accepts. A cross-RFC note is left on #62.
- **RFC 0004 (#69).** §6.8's draft gate stays; binding is an extra, independent check. RFC 0004's
  statement that `manifests:publish` is credential-bearing becomes narrower: a publisher can still change
  what a query sends **within** the bound destination and position, not where it goes.

## 7. Security considerations

**Assets:** passwords, bearer tokens, API keys, `secret` connection field values. **Actors:** connection
admin (enters secrets), datasource writer without the secret, manifest publisher, draft runner, viewer,
upstream API or database, network observer.

| #   | Threat                                                                                                 | Mitigation                                                                                                                          | Requirement  |
| --- | ------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------- | ------------ |
| T1  | A datasource writer changes the `input` URL or a `template` field to a host they control.              | `dest` bound in the envelope; mismatch refused before any DNS lookup or dial.                                                       | AUTH-BIND-02 |
| T2  | A publisher moves a `static`/`template` base URL; every connection sends its credential there.         | Same check; `Compare` marks it breaking and says connections stop.                                                                  | AUTH-BIND-08 |
| T3  | Same-origin path change or redirect reaches another tenant on a shared gateway.                        | `dest` includes the path prefix, checked at a `/` boundary on the first request and every hop; outside hops refused.                | AUTH-BIND-02 |
| T4  | A writer turns on `tlsSkipVerify`, sets `serverName` or swaps the CA to impersonate the bound host.    | `transport` bound; mismatch refused.                                                                                                | AUTH-BIND-03 |
| T5  | A writer sets SQL `tlsMode: disable` or a new host/port; the password goes in clear text or elsewhere. | SQL `dest` and `transport` bound; checked before dialing.                                                                           | AUTH-BIND-05 |
| T6  | A publisher moves an API key from a header to the query string (upstream access logs).                 | `position` bound; refused.                                                                                                          | AUTH-BIND-04 |
| T7  | A raw secret written through the API or provisioning is used without a binding.                        | Unbound values refused (fail closed).                                                                                               | AUTH-BIND-01 |
| T8  | The display copy in `jsonData` is forged to make the editor or backend accept a change.                | Backend never reads it; forged-copy test.                                                                                           | AUTH-BIND-07 |
| T9  | A draft run with another base URL uses the connection's secret.                                        | No draft exemption; same check.                                                                                                     | AUTH-BIND-06 |
| T10 | The envelope (with the secret) leaks via errors, logs, spans, frames or the inspector.                 | `secrets()` (`redact.go:29`) returns the envelope's `secret` and the raw envelope string; refusal messages name keys, never values. | AUTH-BIND-11 |
| T11 | Go and the browser canonicalise URLs differently, so a binding passes or fails wrongly.                | One renderer (RFC 0008 §6.3) with shared fixtures and a fuzz target; this RFC adds SQL target fixtures.                             | AUTH-BIND-02 |
| T12 | A huge or deeply nested envelope costs memory or CPU on every instance load.                           | 8 KiB cap, flat schema, parsed once per settings version (instance), not per query.                                                 | AUTH-BIND-01 |
| T13 | An envelope copied to another key or connection sends a secret somewhere else.                         | Envelopes can't be read back (phase 0 gate a); a copy needs the secret, which then belongs to the person who typed it.              | AUTH-BIND-01 |

**Residual risks.**

- R1: Someone who can replace a secret can still replace it with their own. That sends their secret,
  not the owner's.
- R2: The TLS client certificate is presented to whatever host the connection dials; the host learns
  the public certificate, not the key. Binding it would force a key re-entry on every URL change.
- R3: Within the bound destination and position a publisher still decides which paths and values a
  query sends (RFC 0004 §6.8). Responses that echo credentials are redacted (AUTH-NFR-07).
- R4: The canonical renderer is shared with RFC 0008; a bug there affects both. Fuzzing and shared
  fixtures are the control.

## 8. UX

All controls are `@grafana/ui`, in the existing config editor and app pages; copy is sentence case.

- **Where the secret goes.** Under each `SecretInput` (AUTH-FR-04's configured/Reset unchanged), an info
  line in the existing `styles.resolved` style: "Sent only to **api.billing.example.com/v2** in the
  Authorization header." For SQL: "Sent only to **db.internal:5432** (PostgreSQL, TLS verified)." With
  an empty template field: "Fill in Tenant to see where this is sent."
- **Binding changed.** When the current binding differs from `jsonData.credentialBindings` for a
  configured secret, an `Alert` (`severity="warning"`) appears right after the field that caused it:
  title "Credentials need to be re-entered"; body "Password was entered for api.billing.example.com/v2;
  this connection now points at collector.example.net. Reset it and enter it again."; a "Reset password"
  `Button` (`variant="secondary"`) calls `resetSecret`. While editing, before save, the changed field
  shows: "Saving this change stops queries until Password is re-entered."
- **Unbound secrets** (no display copy, secret configured): the same `Alert` with "Password was saved
  before credentials were bound to a destination. Reset it and enter it again."
- **Save & test** uses the same title and body as the editor, in Grafana's test-status box.
- **Connections list** (`src/pages/ConnectionsPage.tsx`): a `Badge` (`color="orange"`, icon
  `exclamation-triangle`) "Credentials need re-entry" on connections whose display copy doesn't match
  the published manifest, with a `Tooltip` naming the key. It's a hint computed in the browser; the
  backend's check is the control.
- **Publish dialog:** the breaking messages of §6.6, unchanged component.
- Light/dark themes and 1280 px width checked as in UI-NFR-02; the `Alert` and info line have `id`s
  linked to their fields for screen readers.

## 9. Observability, testing and docs

**Observability** (AUTH-BIND-09, bounded labels per OBS-NFR-01):

- `entire_secret_refused_total{manifest, reason}` (RFC 0008's counter, introduced here if this lands
  first) with reasons `credential_unbound`, `credential_destination_changed`,
  `credential_transport_changed`, `credential_position_changed`, `redirect_outside_binding`. Draft runs
  aren't counted (`observeQuery` already skips them).
- One `warn` log line per connection instance and reason, with `datasourceUid`, manifest, key name and
  reason; never the secret, envelope, URL path or host. The query span gets a `credential_refused`
  event with the reason.

**Testing:**

- Go table tests for `BoundSecret.Parse`/`Matches`: every field missing, wrong `v`, oversize, each
  mismatch; JCS fixtures shared with the TypeScript `bindingFor` (MAN-NFR-02); a fuzz target for the
  parser alongside the existing ones (SEC-NFR-05).
- Runtime tests against `pkg/mockapi` and a trap server that fails the test if reached: changed input
  URL, changed tenant field, static URL changed by a new revision, path prefix left by a `path`
  template, same-origin redirect outside the prefix, https→http, `tlsSkipVerify` on, CA swapped,
  `serverName` set, API key moved to query, raw secret, forged display copy, draft with another URL.
- SQL: host, port, driver and `tlsMode` changes refused before dialing (unit tests with a dialer that
  fails the test; integration tests per driver behind the existing tags).
- Redaction: envelope and secret absent from errors, logs, spans, frames and `executedQueryString`.
- Jest/RTL: envelope rebuilt on every bound-field change; warning on load and before save; Reset; the
  connections list badge.
- e2e (`@grafana/plugin-e2e`): enter a bearer token for the mock API, query; change the URL, see the
  warning and the Save & test error; re-enter, query again.

**Docs:** README (connections and provisioning), `docs/requirements/auth-and-secrets.md` "Where secrets
are redacted" and a new "Where secrets are sent" section, the provisioning README, and the generated
`provisioning/datasources/datasources.yml`.

## 10. Alternatives

1. **Bind in `jsonData`** (as RFC 0001 does against registry editors). Rejected: datasource writers can
   write `jsonData` freely, so it can't stop actor 1.
2. **A separate `secureJsonData` binding key per secret.** Rejected: Grafana replaces secure keys one by
   one, so a writer could overwrite the binding without the secret (RFC 0008 §10 alternative 4).
3. **A binding key holding `HMAC(secret, binding)`.** Works (a writer can't compute it) but adds a second
   key per secret to keep in step, and a second format next to RFC 0008's envelope. Rejected for
   consistency.
4. **Bind origins only.** Rejected: shared gateways route tenants by path (RFC 0008 §10 alternative 5).
5. **Admin allow-list of hosts per connection.** Coarse and server-wide; doesn't stop moves between
   allowed hosts. SEC-FR-01 stays complementary.
6. **Trust on first use** (record the first destination the backend sees). Impossible without backend
   writes to datasource settings, and weaker: the first use may already be redirected.
7. **Do nothing; document the Grafana-wide behaviour.** Rejected: Entire's generic, live connections
   make the move cheap for two actors instead of one (§3.2).

## 11. Pros and cons

| Pros                                                                                    | Cons                                                                                              |
| --------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| A credential can't be redirected by anyone who didn't type it.                          | Any URL, tenant, TLS or position change needs the secret re-entered on every affected connection. |
| Removes residual risks accepted by RFC 0002 and RFC 0008; narrows RFC 0004's publisher. | Provisioning files carry JSON envelopes instead of plain strings (generator provided).            |
| One envelope and renderer for every credential, shared with RFC 0008.                   | Existing connections must re-enter secrets once (pre-release, so acceptable).                     |
| Clear errors before any network call; nothing to configure.                             | Browser and Go must agree byte for byte (shared fixtures).                                        |

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | Requirements                                                 |
| ----- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------ |
| 0     | **Gate, with evidence in the epic** (shared with RFC 0008's gate where marked): (a\*) Grafana replaces a `secureJsonData` key whole and never returns it, through the UI and `PUT /api/datasources/uid/:uid`; (b\*) the instance is recreated when only `secureJsonData` changes; (c) an API `PUT` that omits `secureJsonData` keeps the stored keys (so a URL-only change leaves the old envelope and is refused); (d) no SDK code path sends `password`, `token`, `apiKey` or `config.*` itself (`clientOptions` clears `BasicAuth`, `pkg/plugin/httpclient.go:47`; `backend/common.go:138` reads `password` into options that are then discarded). Any gate failing returns the RFC for revision. | —                                                            |
| 1     | HTTP: `BoundSecret`, the canonical renderer and `vars.secret` (if RFC 0008 hasn't landed them), the runtime and redirect checks, editor envelopes and display copy, unbound refusal, `Compare` breaking messages, redaction, counter and log line, provisioning generator, mock API tests, e2e.                                                                                                                                                                                                                                                                                                                                                                                                      | AUTH-BIND-01…04, 06…09, 10, 11                               |
| 2     | SQL: endpoint check before dialing, editor info line and envelopes for SQL connections, per-driver tests.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            | AUTH-BIND-05                                                 |
| 3     | Connections list badge; README and requirements docs; cross-references in RFC 0002 and RFC 0008.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | AUTH-BIND-07 (badge part), AUTH-BIND-10 (docs part)          |
| 4     | After RFC 0008 phase 1: bind each `secret` field's `placement` as its `position`; `Compare` marks placement changes breaking.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | AUTH-BIND-04 (placement part), AUTH-BIND-08 (placement part) |

No feature toggle: the app has none and the plugin is pre-release (RFC 0008 §12); each phase ships when
its negative tests pass on the minimum and latest supported Grafana.

**Definition of done:** every AUTH-BIND requirement's acceptance criterion passes in CI; the negative
tests of §9 reach no server; `mise run security` is clean; README, provisioning and requirements docs
updated; security-architect sign-off recorded in the epic.

## 13. Dependencies

- RFC 0008 (#74) for the shared renderer, envelope naming and `vars.secret`; not blocking (whichever
  lands first builds them), but phase 4 needs RFC 0008 phase 1.
- No new modules beyond RFC 0008's: `crypto/sha256` and `encoding/json` are standard library; IDNA
  host conversion (`golang.org/x/net/idna`) is the canonical renderer's dependency, which RFC 0008
  introduces (the main module doesn't import it today).

## 14. Open questions and decisions

Decided in this draft (stricter option on security; the owner may revisit):

1. **Bind the path prefix or only the origin?** **Path prefix**, as RFC 0008: shared gateways and
   multi-tenant hosts route by path. Cost: an API version bump in a static URL (`/v1` → `/v2`) needs
   re-entry; publishers see it as breaking.
2. **Bind SQL `database` and `username`?** **No.** They don't change which server receives the password;
   binding them would force re-entry for harmless edits.
3. **Grace period, trust on first use or an admin switch for unbound secrets?** **No.** Fail closed; the
   plugin is pre-release and a switch would reopen the hole.
4. **Allow a stronger transport without re-entry** (turning skip-verify off, `disable` → `verify-full`)?
   **No.** Exact match keeps one simple rule; the change is rare and re-entry is cheap.
5. **Rename keys** (`passwordBound`) instead of changing their format? **No.** Same keys keep Grafana's
   configured/Reset state and RFC 0001's per-service key names; an unparseable value is simply unbound.
6. **Bind the client certificate?** **No** (§7 R2).
7. **Refuse or strip a credential on a redirect outside the binding?** **Refuse**, as RFC 0008: a
   silently unauthenticated follow-up hides the problem.

## 15. Review log

| #   | Reviewer | Finding | Resolution |
| --- | -------- | ------- | ---------- |
