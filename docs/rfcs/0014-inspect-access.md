# RFC 0014: Inspect access (upstream response details for registry editors only, credential-safe previews)

| Field          | Value                                                                                                                                                                                                                       |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Accepted (2026-12-23), merged in #95 as `d456e46` (revision 32)                                                                                                                                                             |
| Approvals      | See [Acceptance record](#acceptance-record)                                                                                                                                                                                 |
| Epic           | #102                                                                                                                                                                                                                        |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                           |
| Created        | 2026-12-22                                                                                                                                                                                                                  |
| Area           | security, observability, http, ui                                                                                                                                                                                           |
| Requirements   | [security.md](../requirements/security.md) `SEC-INSP-01`…`SEC-INSP-11`, status there (SEC-INSP-12 cut in revision 30); narrows OBS-FR-05 and UI-FR-13                                                                       |
| Related        | OBS-FR-01, OBS-FR-02, OBS-FR-05, UI-FR-06, UI-FR-13, HTTP-FR-05, HTTP-FR-13, SEC-FR-09, SEC-FR-11, SEC-NFR-05, AUTH-NFR-01, AUTH-NFR-06; RFC 0001 (#61) T11, RFC 0004 (#69), RFC 0008 (#74), RFC 0010 (#79), RFC 0013 (#84) |
| Decision owner | Repository owner; merging delegated on 2026-12-23                                                                                                                                                                           |

## Acceptance record

### Approvals

| Reviewer                                                                               | On                      | Outcome                                                                                                 |
| -------------------------------------------------------------------------------------- | ----------------------- | ------------------------------------------------------------------------------------------------------- |
| Persona: security-architect                                                            | revision 1              | Approve with changes; 10 findings folded in (rows 1–10)                                                 |
| Persona: system-design-architect, with the observability, testing and UX/UI checklists | revision 1              | Findings folded in                                                                                      |
| Personas: docs-expert, rfc-consistency-reviewer                                        | revision 1              | Findings fixed                                                                                          |
| Codex                                                                                  | `928c6e7` (revision 32) | No major issues                                                                                         |
| Copilot                                                                                | `928c6e7`, 2026-12-23   | No new findings; R6 recognised as cut to its own backlog item                                           |
| CI                                                                                     | `928c6e7`               | Green (the backend job's `TestMySQLSaveAndQuery` timing flake passed on re-run)                         |
| Owner                                                                                  | 2026-12-23              | Delegated: RFCs are merged by the RFC run once validated; no residual risk accepted on credential paths |

### Key decisions changed in review

- Inspect details leave `QueryData` entirely; only the `POST inspect` resource route returns them, to users who may run drafts (SEC-INSP-01/02).
- Inferred columns (`inferFields`) were cut into their own follow-up (revision 30, D11): no residual credential exposure is accepted on this RFC's paths.
- R7 closed: header values only from RFC-defined headers with fixed vocabularies; `X-Total-Count`, `X-RateLimit-*`, `Traceparent` and `Content-Language` removed (rows 66, 74, 77).
- R6 (pre-upgrade Grafana query-cache entries) was cut to a security item in the `RFC backlog` epic (#70): the plugin can't block a Grafana cache hit, and the exposure predates this RFC (revision 31, D12).
- Phases 1 and 2 ship in the same security release (revision 27).

### Revisit during implementation

- [ ] Phase 0 gate **C1** is open: record the evidence in §13 before the route answers anything but `503`.
- [ ] R6 lives in #70 ("Pre-upgrade Grafana query-cache entries"); the CHANGELOG of the release carries the admin cleanup note until that item ships.
- [ ] Phase 3 waits for RFC 0004 (#69, on hold); until then `CanInspect` uses `CanUseDrafts`.
- [ ] RFC 0013 (#84): once both are built, check that its `registry_editor` bypass and this route agree, and that its text no longer treats `inspect` as a cache bypass on `QueryData`.
- [x] Phase 2 as built (#114), stricter or simpler than §6.4 and §9 where they left room: the body is read
      up to 1 MiB in one pass, not in a doubling window, because a sibling after the window can decide what is
      masked; in an object that breaks off, `code` and a plain `value`/`val`/`data` without a label are masked;
      counter names (`max_tokens`) come from the fixed vocabulary too; neutral keys go through the string rules;
      no preview is computed outside the inspect route, so `entire_preview_masked_total` has no `health` site.
- [ ] Inferred columns stay as today until the #70 item "Inferred columns: no upstream credential reaches viewers through unmapped frames" is designed.

## 1. Summary

Any user who can query an Entire connection can set `inspect: true` on a query
(`pkg/plugin/datasource.go:167-170`) and get back, in the frame's `meta.custom.response`, the upstream's
response headers and the first 2,048 characters of its **raw** body (`pkg/plugin/exchange.go:165-181`,
`maxSummaryBodyChars`). Values are redacted only against the connection's own secrets
(`pkg/plugin/redact.go:73-80`). Two things follow:

1. **Viewers see what the manifest deliberately didn't map.** A manifest author who lists `frame.fields`
   projects some fields of an API answer into a frame and leaves the rest out (emails, internal IDs,
   other tenants' rows in a shared answer). `inspect` hands every viewer the raw body anyway.
2. **Credentials the upstream issues are not redacted.** Redaction knows the secrets Entire _sent_; it
   can't know a session token, signed URL or refresh token the upstream _returns_ in a header such as
   `X-Subject-Token` or a JSON field such as `access_token`. Only `Set-Cookie`/`Set-Cookie2` and the
   request's credential header names are masked by name. The same gap exists in the 200-character
   error snippets every user gets (HTTP-FR-05) and in columns inferred from an unmapped answer
   (`inferFields`, `pkg/plugin/runtime.go:302`); inferred columns are cut from this RFC into their own
   follow-up (revision 30, §6.5).

The flag exists for the manifest editor's Test tab (OBS-FR-05, UI-FR-13), whose job is debugging a frame
mapping against what the API returned: a **registry editor's** job. This RFC:

- serves inspect details only from a `POST inspect` resource route, never through `QueryData` (so
  Grafana's query cache can't store new ones; entries a build before this RFC cached stay replayable until
  they expire or are cleared, R6), and only to users who may run drafts (SEC-FR-09's predicate today; RFC 0004's
  `drafts:run` check once it lands), never alerting or requests without a user; everyone else still gets
  the query result, the redacted request summary, status, timing and size, plus an info notice;
- shows response-header **values** only for a few headers whose values come from fixed vocabularies
  (never an upstream-chosen number, date or string), everything else by name only or counted, for
  editors too;
- masks string values under credential-like keys in every body preview (inspect previews, error
  snippets, health-check messages), before anything is cut;
- gives everyone's `QueryData` and health error messages no upstream text at all: status, a safe media
  type, size and well-known error identifiers only;
- counts and logs inspect runs so an operator can see the gate in use.

Expected value: raw upstream answers stop reaching viewers through previews and headers, the
credential-like values an upstream returns stop reaching browsers through previews, header values and
error messages, and RFC 0013 (#84) row 60, which left "restricting inspect itself" to the owner, gets a
decision. Registry editors keep everything they debug today except header values outside the
allow-list and string values under credential-like keys. We would know it worked when a Viewer's
`/api/ds/query` with `inspect: true` returns no `response.headers` or `response.body` (an end-to-end
test), and when `entire_inspect_total{outcome="withheld"}` shows the gate in use.

What it does **not** cover: columns inferred for a query without `frame.fields` (cut in revision 30 into
the `RFC backlog` epic #70 as a security item of its own, §6.5), and explicitly mapped fields, which are
shown as mapped. The mapping is the author's decision.

## 2. Glossary

- **Inspect details**: `meta.custom.response.headers` and `meta.custom.response.body`, today filled by
  `responseSummary.inspect` (`exchange.go:168`). The request summary (`meta.custom.request`,
  `executedQueryString`), status, `durationMs` and `bytes` are **not** inspect details: every caller
  gets them today and keeps getting them.
- **Inspector**: a user for whom the inspect check (§6.1) passes.
- **Body preview**: any quoted part of an upstream body: the inspect preview (`preview`,
  `exchange.go:146`), the error snippet of a failed or unparsable response (`errorSnippet`,
  `pkg/plugin/response.go:144-145`, called at `response.go:55` and `:91`), and the health-check message
  built from it (`datasource.go:336-351`).
- **Credential-like key**: a JSON object key, form field name or URL query name matching §6.4's rule.
- **Conventional error fields**: the **scalar** (string, number, boolean) values at the top-level JSON
  keys `error`, `error_description`, `message`, `detail`, `title`, `code`, `status`, and at the same keys
  one level under an `error` object or the `errors[0]` object. `error` and `errors[0]` are only traversed;
  an object or array found at any named key is never copied (revision 6). Since revision 15 only listed identifiers and a numeric
  status are ever quoted from them (§6.4).

## 3. Motivation

### 3.1 What happens today

- `queryModel.Inspect` is a plain query field (`datasource.go:167-170`), commented "Every query a user
  can run may set it; it only keeps other frames small". `query` calls `ex.response.inspect(...)` when it
  is set (`datasource.go:254-256`), with no access check. The draft flag is checked
  (`datasource.go:215`, `access.CanUseDrafts`, `pkg/access/access.go:21-23`).
- The Test tab always sends `inspect: true` (`src/pages/manifest/TestTab.tsx:119`), and the Test tab is
  open to anyone who can open the manifest page: for non-editors it runs the published manifest
  (`src/pages/ManifestPage.tsx:335`, `canTestDrafts={canEditManifests}`). Any user can also post the same
  body to `/api/ds/query` directly, or add `"inspect": true` to a query's JSON in Explore.
- `responseSummary.inspect` masks by name only `Set-Cookie`, `Set-Cookie2` and the request's credential
  header names (`exchange.go:161-181`); other headers and the body are redacted by value against
  `d.secrets()` and `d.sentCredentials()` (`redact.go:73-80`).
- An error response's, or an unparsable 2xx response's, first 200 characters go into the error message
  every user sees (`response.go:55`, `:91`, `:144-145`, HTTP-FR-05), redacted the same way. A health
  check quotes them too (`datasource.go:336-351`).
- `decodeJSON` strips a UTF-8 BOM and parses whatever the content type (`response.go:77-88`), so a
  `text/plain` body is still mapped as JSON.
- With no `frame.fields`, `inferFields` turns every key of the first row into a column
  (`runtime.go:302-320`); the frame redactor masks only the connection's own secret values
  (`framesecrets.go`).

### 3.2 Why now

RFC 0013 (#84) had to special-case `inspect` so a viewer can't use it to bypass the cache, and left the
broader restriction open (its row 60). RFC 0010 (#79) adds pagination continuation values to inspect
previews and masks them; RFC 0001 (#61) adds per-step summaries. Each new feature that touches previews
reasons about a flag any viewer can set. Deciding who may inspect once, in one place, and making
previews credential-safe once, lets those RFCs rely on it.

## 4. Goals and non-goals

Goals:

- G1. Inspect details only for inspectors, decided server side, fail closed (an authorization error
  withholds, never fails the query).
- G2. A non-inspector's query keeps working and says why the details are missing.
- G3. Credential-like values an upstream returns don't appear in body previews, error messages,
  health-check messages or header values, for anyone (inferred columns: §6.5).
- G4. No extra authorization calls for queries that don't ask to inspect (RFC 0004's "published
  queries make no end-user authz call").
- G5. Inspect runs are observable (metric and log field) without new cardinality or personal data.
- G6. The Test tab stays useful for everyone: table, request, status, timing and size.

Non-goals:

- Hiding the request summary from viewers. It is built from the manifest and the connection's
  non-secret settings, which viewers can already read through the datasource list in Grafana's boot
  data; secrets in it are masked by name and value today. A manifest that puts confidential non-secret
  values in a URL is a manifest problem, flagged in the docs (§10).
- Restricting explicitly mapped frame fields; the author decides them.
- A new RBAC action: RFC 0004 (#69) keeps a closed set of six actions; this RFC reuses `drafts:run`.
- SQL: SQL queries have no inspect details (`executedQueryString` only, `sqlMeta`,
  `pkg/plugin/sql.go:160-162`). SQL driver error text (`databaseFailure`, `sql.go:178-188`) can quote row
  values on cast failures; that is a separate SQL hardening item (R5). A future SQL preview must use the
  inspect check (SEC-INSP-01).
- Content-aware PII detection; §6.4 masks credential-like keys only.

## 5. Use cases

1. **Viewer on the Test tab.** Runs a published query: sees the request details, the table,
   `HTTP 200`, timing and size, and in place of the response details a line "Response headers and body
   are hidden. Only users who can edit manifests see what the upstream returned." No raw body.
2. **Viewer crafting `/api/ds/query` with `inspect: true`.** Gets the same result as without the flag,
   plus an info notice on the frame; `entire_inspect_total{outcome="withheld"}` increments. Posting to
   the `inspect` resource route instead gets `403`; `outcome="refused"` increments.
3. **Registry editor debugging a mapping.** Sees headers (allow-listed values, others `***`) and the body
   preview, with `access_token` values shown as `"***"` and `max_tokens: 4096` shown as is.
4. **Alert rule whose saved query has `inspect: true`.** No authorization call, details never computed,
   no notice and no `custom.inspect`: alert frames are unchanged apart from the absent details;
   `entire_inspect_total{outcome="alert"}` increments.
5. **Anyone hitting a failing API whose JSON error body echoes a session token and a user list.** A
   panel's error message reads `upstream returned HTTP 400 (application/json, 812 bytes) invalid_grant
(message hidden)`, for viewers and editors alike; an editor's Test tab (the `POST inspect` route) shows the whole body with `"session":"***"`.

## 6. Proposal

### 6.1 The inspect check

```go
// pkg/access/access.go
// CanInspect reports whether a request may receive inspect details (SEC-INSP-01).
// Same predicate as CanUseDrafts: a draft and a raw upstream answer are both
// unreviewed views that only registry editors may see, only interactively.
func CanInspect(user *backend.User, fromAlert bool) bool {
	return CanUseDrafts(user, fromAlert)
}
```

- **Lazy and once per request.** `queryDraftAccess` (`pkg/plugin/drafts.go:27-29`) becomes
  `queryAccess`, returning `*requestAccess{fromAlert bool}` with memoised methods `drafts()` and
  `inspect()`. `inspect()` is called only when a query of the request has `qm.Inspect` (and is HTTP), so
  requests that don't ask make no extra check (G4). `fromAlert` short-circuits to false before any check.
- **Where it runs** (revision 4). Only the `POST inspect` resource route (§6.2) calls the check;
  `QueryData` never inspects, so panels and alerts make no extra check (G4) and a viewer setting
  `inspect` on `/api/ds/query` can't reach it at all.
- **Fail closed.** Under RFC 0004 the check becomes a remote authorization call. An error or timeout
  of that call, or no free RFC 0004 per-user or per-process slot, answers `503` (`inspect_unavailable`)
  on the route: details are never shown on an unknown answer, and no panel query is affected.
- **RFC 0013's `requestOrigin`** (its §6.4 item 3) is the same widening; whichever RFC ships first
  defines the struct and the other reuses it (§6.7).
- Datasource writers (`datasources:write` on the connection) are **not** inspectors: they can change
  connection fields but not the manifest's mapping.

### 6.2 Behaviour in `query`

```go
// QueryData: never inspects (see "Grafana's query cache" below); the flag only earns the notice.
// Resource route POST inspect: the only caller of responseSummary.inspect.
switch ok, err := access.inspect(); {          // before any upstream call
case err != nil: return inspectUnavailable()   // 503: authz error, timeout, no slot, gate C1 off
case !ok:        return inspectRefused()       // 403: the caller may not inspect
}
...
ex.response.inspect(res, creds, d.redact)
```

The per-caller parts are applied **after** the upstream call (and, with RFC 0013, after `cached`
returns), never inside anything that is stored or shared:

- when `qm.Inspect` and not `fromAlert`: `meta.custom.inspect` = `"withheld"` and an info notice
  `inspectWithheldNotice` = "Response headers and body are only shown in the manifest Test tab, to users
  who can edit manifests." (fixed string, no user or role name); `QueryData` never sets `"shown"` (see
  below);
- when `fromAlert`: neither the notice nor `custom.inspect` (use case 4);
- SQL queries ignore the flag: no notice, no `custom.inspect`.

The query is **not** refused (unlike a draft, `draftRefused`, `drafts.go:64-66`): nothing is disclosed by
running it without details, and refusing would break the Test tab for viewers and any saved query that
carries the flag (D2). `responseSummary.inspect` stays the only writer of `Headers`/`Body`; a unit test
asserts that without inspect access the marshalled `meta.custom.response` has neither key whatever the
query sent. RFC 0010 (#79) page loops receive the gated value (`fetchPages(..., inspect bool)`).

**Grafana's query cache: inspect details never travel through `QueryData`** (revision 4). Grafana
Enterprise and Cloud can cache `/api/ds/query` responses keyed on the query JSON; a cached answer is
served without reaching the plugin, so no backend gate and no caller-chosen nonce can stop an inspector's
frame being served to a viewer who posts the same JSON. So `QueryData` **never** returns inspect
details, for anyone: when a query sets `inspect`, it is answered as a plain query with
`custom.inspect` = `"withheld"` and the notice. Inspect details come only from a datasource **resource
route**, `POST inspect` (`CallResource`, reached at `/api/datasources/uid/<uid>/resources/inspect`),
which:

- takes one query in the `/api/ds/query` query shape plus the time range, runs it through the same
  `query` path (params, SEC-FR-11, drafts check, governor and limits), and answers
  `{frame, request, response}`;
- runs the inspect check first and answers `403` (`inspect_refused`) to non-inspectors and to requests
  with the `FromAlert` header, before any upstream call;
- never reads or writes RFC 0013's cache, and sets `Cache-Control: no-store, private` on its answer.

Phase 0 gate **C1** records, with evidence on the minimum and latest supported Grafana (Enterprise
query and resource caching on), that `POST` resource calls are never served from a Grafana cache. Until
C1 has that evidence, or if it shows otherwise, the route answers `503` (`inspect_unavailable`) and the
Test tab shows the hidden-details line for everyone: fail closed, not a docs instruction.

### 6.3 Header values: allow-list

For inspectors, response headers show a value only when the canonical name is on a fixed allow-list.
**Header names are emitted only from fixed lists** (revision 20; an upstream can put an issued token in a
name such as `X-Access-Token-<token>`, which no redaction can recognise): a header on the allow-list
or the name-only list below, or a credential header on the fixed list `Set-Cookie`, `Set-Cookie2`, `Authorization`,
`Proxy-Authorization`, `WWW-Authenticate`, `Proxy-Authenticate` (value `***`, `hidden: "credential"`,
whatever the allow-list says; a test adds `Set-Cookie` to a copy of the list and checks it stays
masked). Every other response header is neither named nor valued: the summary carries only
`otherHeaders: <count>` ("3 other headers hidden" in the UI). Names that are shown are still passed
through `redact` with short-secret withholding (revision 18).

Allow-list (revision 30, replacing revisions 15–25). A header shows a **value** only when that value
is chosen from a fixed vocabulary of a few tokens; **no number, date or free-text value an upstream
chooses is ever emitted** (owner rule of 2026-12-23: no residual risk on credential paths, so R7's
"about 23 numbers of at most 15 digits" is removed rather than accepted). Every listed header must arrive
as one field line; a repeated field line, an unknown token, a repeated token or more tokens than the
limit makes the value `***` with `hidden: "not_allowed"`. Tokens are emitted canonicalised (fixed order,
de-duplicated) and values still go through `redact`.

| Header             | Value shown                                                                                                 |
| ------------------ | ----------------------------------------------------------------------------------------------------------- |
| `Content-Type`     | Safe media type (§6.4): one of a fixed list of media types and charsets                                     |
| `Content-Encoding` | At most 2 tokens from `gzip`, `br`, `deflate`, `zstd`, `compress`, `identity`                               |
| `Accept-Ranges`    | `bytes` or `none`                                                                                           |
| `Cache-Control`    | Directive **names** only, from the RFC 9111 list, each at most once; directive values and arguments dropped |

**Shown by name only** (value `***`, `hidden: "not_allowed"`): `Content-Length`, `Content-Range`, `Age`,
`Retry-After`, `Date`, `Expires`, `Last-Modified`, `Vary`, `RateLimit`, `RateLimit-Policy`,
`RateLimit-Limit`, `RateLimit-Remaining`, `RateLimit-Reset`. Their presence still helps debugging, and
what an editor needs from them is available without upstream text: the response size is the plugin's
own measured `bytes`, and RFC 0011's upstream governor reports a throttled upstream through its own
fields. Showing their parsed values is an `RFC backlog` line (#70), to come back only with a design that
carries no upstream-chosen digits. Headers whose values are opaque upstream strings (`ETag`,
`X-Request-Id`, `X-Correlation-Id`) and the non-standard `X-Total-Count`, `X-RateLimit-*` and
`Traceparent` are neither named nor valued (counted in `otherHeaders`).

- `Link` is **not** on it: its URLs can carry cursors and signed query values, and RFC 0010's
  continuation masking doesn't exist on `mvp`. RFC 0010 may add it back with its masking.
- `Location` (a signed redirect URL is a credential), `Server`, `Via` and `X-Powered-By`
  (infrastructure fingerprinting isn't needed to debug a mapping) are not on it.
- The list is a Go constant with a test; extending it is a reviewed code change. No admin or manifest
  setting (D6).

### 6.4 Credential-safe previews

One function, `previewBody`, produces every body preview (inspect preview, error snippet, health-check
message). Order: **detect → structural masking (with per-string redaction) → re-encode → value
redaction → cut** (`redactThenCut`, with `more=true` when the walk stopped early so its margin rule
applies).

**Key rule.** A key is credential-like when, lowercased with every non-alphanumeric character removed,
it **contains** `token`, `secret`, `password`, `passwd`, `apikey`, `accesskey`, `signingkey`,
`clientkey`, `privatekey`, `authorization`, `cookie`, `session`, `credential`, `signature`, `jwt`,
`assertion`, `saml`, `csrf` or `xsrf`, or **equals** `key`, `sig`, `bearer`, `pwd`, `pass`, `otp`, `auth` or
`ticket`; except the exact keys `tokentype` and `sessioncount`. **Sibling context:** a key `code` is
credential-like when the same object also has a `state` or `redirect_uri` key (the OAuth authorization
response shape), so `{"code":"<issued>","state":"s"}` has `code` masked in previews
(revision 27; R2 named it but the rule didn't). The same sibling rule applies to every decoded
parameter set, URL query, fragment, form body and bare parameter list: `code` is masked when the set
also has `state` or `redirect_uri`, duplicates included (revision 29: `/callback?code=<issued>&state=s`). **Name/value pairs:** in an object with a
`name` or `key` member whose string value is credential-like (or is a credential header name such as
`Authorization`, `Cookie`, `Proxy-Authorization`), the string **and number** leaves of its `value`, `val` or `data`
member are masked too (numbers since revision 11, so `{"name":"otp","value":123456}` is masked), whatever the member order (the walk buffers that one object, within the shared
bounds) (revision 6). The **label** itself (the `name`/`key` value) is shown only if its normalised form
is on the fixed vocabulary of §6.4's "Key names in previews" or is a fixed credential header name;
otherwise it is replaced by `"***"` (revision 23:
`{"name":"access_token_<issued>","value":"x"}` → `{"name":"***","value":"***"}`). So `access_token`, `refreshToken`,
`client-secret`, `X-Api-Key`, `api.key`, `private key` and `sessionId` match; `author`, `passenger`,
`compass` don't; `SAMLResponse` matches since revision 23 (R2).

**Key names in previews** (revision 21). In inspect previews (inspectors only) a credential-like key is
shown by name only when its normalised name is on a fixed vocabulary (`accesstoken`, `refreshtoken`,
`idtoken`, `token`, `apikey`, `clientsecret`, `secret`, `password`, `passwd`, `pwd`, `session`,
`sessionid`, `sessiontoken`, `cookie`, `authorization`, `credential`, `credentials`, `signature`,
`sig`, `jwt`, `assertion`, `otp`, `csrftoken`, `xsrftoken`, `privatekey`, `accesskey`, `secretkey`);
any other credential-like key is shown as `"***"` (its value masked as below). A vocabulary match is
emitted in its **canonical spelling** (`access_token`, `refresh_token`, `id_token`, `api_key`,
`client_secret`, …), never in the upstream's original spelling (revision 25: `access_token_---`
normalises to `accesstoken` but carries `---`). The same canonical-spelling rule applies to name/value
labels and to URL query, fragment and form parameter names. Neutral key names are shown as the upstream
sent them, after value redaction.

**What is masked.** String **and number** leaves under a credential-like key, at any depth, including
leaves inside arrays and objects below it (revision 8: `{"otp":123456}` → `{"otp":"***"}`). Booleans and
`null` are kept. One narrow exception keeps counters readable: a number whose own key, normalised, ends
in `tokens` (plural), `count`, `limit`, `length`, `ttl`, `expiresin` or `expiresat` is kept, **unless an
ancestor of it is credential-like or it sits under the `value`/`val`/`data` of a credential name/value
pair** (revision 15: explicit credential ancestry overrides the exception, so
`{"name":"otp","value":{"count":123456}}` and `{"credential":{"count":123456}}` are masked), so
`max_tokens: 4096`, `total_tokens` and `expires_in: 3600` stay readable while `token: 123456` and
`pin_code` under `credential` don't. **A container under credential ancestry is replaced whole**
(revision 22): when the value of a credential-like key, or the `value`/`val`/`data` of a credential
name/value pair, is an object or array, the whole subtree becomes `"***"`, keys included, because a
descendant key can itself be an issued credential (`{"tokens":{"<issued>":{"expires_in":3600}}}`).
So `{"token":{"v":"a","n":1}}` → `{"token":"***"}`. This applies to every preview.

**Detection.** Strip a UTF-8 BOM (as `decodeJSON` does) and the complete XSSI prefixes `)]}'` (with an
optional following `,` and line break), `while(1);` and `for(;;);`, then choose JSON by the first
non-space byte, **whatever `Content-Type` says**:

- `{`, `[` or `"` → JSON walk;
- `n`, `t`, `f`, `-` or a digit → a **trial** walk: if the first value decodes as a complete JSON
  `null`, boolean or number followed by whitespace and another value (a primitive-led JSON stream), the
  whole stream is walked; otherwise (form fields such as `name=…`, plain text) it falls through to the
  rules below (revision 6);
- otherwise, when `Content-Type` is `application/x-www-form-urlencoded` → form masking: values under
  credential-like names replaced, and every other decoded value run through the same string rules as a
  JSON string (JSON-in-string unwrapping, URL-reference masking, structured-looking or unparsable strings
  masked whole) within the walk's shared bounds, so `data=%7B%22access_token%22…` is masked (revision 17);
  a credential-like field **name** is shown only from the fixed vocabulary, else as `***` (revision 23);
- otherwise → value redaction only, as today (HTML, plain text, XML; R3).

**The walk.** `encoding/json` `Decoder` with `UseNumber` (digits above 2^53 kept, HTTP-FR-13), tracking
key versus value position itself (`Token()` returns both as strings), depth cap 64. It continues across
concatenated top-level values (NDJSON). Every decoded **string** (key or value) is redacted with
`redact` **before** re-encoding, so a secret echoed with `\u` escapes is caught. Strings that themselves
parse as a JSON value (object, array **or another JSON string literal**, so a JSON-encoded string
wrapping a JSON-encoded object is unwrapped, revision 8) are walked recursively, sharing the walk's **one** input and depth
budget (64 levels counted across string nesting), so `{"error":"{\"access_token\":\"…\"}"}` and
double-encoded variants are masked. A string that looks structured (first non-space byte `{`, `[` or
`"` after unescaping) is replaced whole by `"***"`, never quoted unexamined, when the budget runs out
**or when it fails to parse completely** (a truncated embedded object, revision 8). String values that parse as a URL reference, absolute or relative (`/download?token=…`,
`?sig=…`, `postgres://u:p@h/db`), lose their userinfo (as `summaryURL` does) and have query and fragment
parameters whose names match the key rule masked (`X-Amz-Signature`, `sig`, `token`,
`#access_token=…`) (revision 6); such a parameter **name** is kept only if it is on the fixed vocabulary,
else replaced by `***` (revision 23: `?access_token_<issued>=x` → `?***=***`). A string that is itself a **bare
parameter list** (one or more `name=value` pairs joined by `&`, no scheme or path, such as
`access_token=…&token_type=Bearer`) is masked like a form body. A URL whose **path** contains `;` (path
parameters, `/app;jsessionid=…`) or `=` is masked whole, since path parameters have no names the rules
can classify (revision 26). A string that **may be** a URL reference or a parameter list (revision 18: it contains `://`, `?`, `#`
or `%`, or contains `=` with `/` or `&`) must sanitise completely, or it is replaced whole by `"***"`:
the reference must parse with `url.Parse`, and its query **and** fragment must each parse with
`url.ParseQuery` when they contain `=`. So `https://api.example/%ZZ?access_token=…`,
`download/%ZZ?access_token=…` and `#access_token=…&bad=%ZZ` are masked whole (revision 16 covered only
the first form). Query and fragment parameters with neutral names are not just kept: each
**decoded value** passes through the same string rules (JSON-in-string unwrapping, nested URL references,
structured or unparsable strings masked whole) within the shared recursion bounds, so
`/download?data=%7B%22access_token%22…` has its nested token masked (revision 19, as decoded form values
already are). Output is re-encoded
with the runtime's JSON string escaper (`manifest.EscapeJSONString`), so `redactValues`' forms match it;
then `redact` runs over the whole output as well.

**Bounds.** The walk reads at most the `redactThenCut` window (`maxChars*utf8.UTFMax +
secretMarginBytes`) of **input**, doubling up to 1 MiB while the output is shorter than the preview;
masked subtrees are skipped by scanning, not re-emitted. Reaching the input cap stops the walk with
reason `limit`. A walk that fails at byte _p_ (invalid JSON after a valid start) quotes only the output
up to the last complete token before _p_, then `…`; the raw remainder is never quoted (reason
`invalid_json`). Body sizes are already capped by the connection's response limit
(`pkg/models/limits.go:16`).

**Error messages from `QueryData` use the reduced form for everyone** (revision 6): `QueryData` never
inspects (§6.2), so there is no per-caller decision to make there, no extra check (G4), and RFC 0013's
coalesced failures can't carry an editor's fuller error to a viewer. Only the `POST inspect` route, after
its check, puts the full masked snippet in its error. Health checks always use the reduced form.

**Transport and redirect errors are value-free** (revision 18). An error from `client.Do` (connection,
TLS, timeout, redirect policy, a malformed `Location`) can embed a URL the upstream chose, including an
issued token in a `Location` query. In the reduced form such errors render only as a fixed class:
`timeout`, `connection refused`, `dns`, `tls`, `redirect refused`, `too many redirects`,
`host policy`, `response too large` or `transport error`, with no URL, host string or Go error text; the
class is chosen with `errors.Is`/`errors.As` on typed errors, never by parsing the message. Only the
`POST inspect` route shows more, and there the error text passes through the same URL and value masking.

**Safe media type** (revision 15). Wherever a content type is shown (reduced errors, the inspect header
list), only values from fixed lists are emitted, never upstream text. The essence (lowercased
`type/subtype`, parameters removed) is matched against a fixed list (`application/json`,
`application/problem+json`, `application/x-ndjson`, `application/xml`, `application/problem+xml`,
`text/xml`, `text/html`, `text/plain`, `text/csv`, `application/x-www-form-urlencoded`,
`application/octet-stream`, `application/pdf`); any other `+json` or `+xml` suffix renders as
`application/*+json` or `application/*+xml`; anything else as `other`. A charset is appended only when
it is one of `utf-8`, `us-ascii`, `iso-8859-1`, `utf-16`, `utf-16le`, `utf-16be`, `windows-1252`; every
other parameter, and any other charset, is dropped. So `text/plain; access_token=…` and
`text/plain; charset=abc123` both render as `text/plain`.

**No upstream text in reduced errors** (revision 15, replacing revision 13's syntax checks: a short
token passes any syntax test). The reduced form quotes **no** upstream string. From a JSON error body it
takes only the `error` or `code` value when it is one of a fixed list of well-known error identifiers
(the RFC 6749 §5.2 and RFC 6750 §3.1 codes: `invalid_request`, `invalid_client`, `invalid_grant`,
`unauthorized_client`, `unsupported_grant_type`, `invalid_scope`, `invalid_token`,
`insufficient_scope`; and `bad_request`, `unauthorized`, `forbidden`, `not_found`, `conflict`,
`rate_limited`, `too_many_requests`, `timeout`, `unavailable`, `internal_error`, compared
case-insensitively and emitted in the list's spelling), and a numeric `status` between 100 and 599.
`message`, `detail`, `title` and `error_description` are never quoted; their presence is stated as
`(message hidden)`. Editors read them through the `POST inspect` route.

**Reduced form.** For a JSON error body, the error message is
`upstream returned HTTP <status> (<media type>, <n> bytes)` followed by the listed identifier and status
when present and `(message hidden)` when a free-text field exists; when none exist it says `upstream returned HTTP <status> (<n> bytes, details hidden)`. A 2xx body that isn't JSON
gives `upstream returned <content-type> that isn't JSON (details hidden)` with no snippet. A non-JSON
error body (HTML, XML, plain text) gives `upstream returned HTTP <status> (<content-type>, <n> bytes,
details hidden)` with **no snippet** (revision 8: an XML `<SessionToken>` or an HTML page with unmapped
data would otherwise reach viewers; known-secret redaction can't remove an upstream-issued token).
Editors see such bodies through the `POST inspect` route.

### 6.5 Inferred columns (cut in revision 30)

**Cut from this RFC.** Masking of inferred columns (SEC-INSP-12, revisions 4–29 below) is removed from
this RFC and recorded in the `RFC backlog` epic (#70) as a security item to be drafted next, for three
reasons: (1) it drew most of this RFC's security findings (review log rows 2, 47, 85, 93, 98) and still
leaves R2, a credential under a neutral key name such as `data` reaching viewers, which a name-based
rule can't close; (2) the fix that would close it, never inferring columns in `QueryData` or requiring
`frame.fields` to publish, changes behaviour that merged RFCs rely on (RFC 0001's standalone HTTP leaves
and RFC 0003's `fields` discovery infer HTTP keys), so it needs its own RFC that amends them; (3) the
rest of this RFC (the gate, header values and error text) doesn't depend on it. The follow-up starts
from the stricter option (no inference in `QueryData`, inferred columns only in the editor-only `POST
inspect` route, explicit `frame.fields` for published revisions) and from the text below, kept as
history. Until it lands, inferred columns behave as on `mvp`, which the docs already state (explicit
`frame.fields` recommended for any API returning credentials).

The following was the revision 4–29 design, kept for the follow-up RFC only; it is **not** part of what
this RFC accepts:

When a query has no `frame.fields`, `inferFields` skips every key that matches the key rule, whatever
its value's type in any row (revision 4: an object, `null` in the first row or a later string row would
otherwise keep the column), and **every inferred row value is masked as a whole by §6.4's walk before any cell is extracted** (revision 7; revision 9 extends it from row objects to primitive and array rows, which `inferFields` maps to a single `value` column at `$`, `pkg/plugin/runtime.go:306-308`, so `["/download?access_token=…"]` is masked too), so row-level rules see sibling context: a row
`{"name":"Authorization","value":"Bearer …"}` has its `value` masked by the name/value rule even though
neither column name is credential-like. Within that walk, objects and arrays are masked structurally and
strings by the string rules (a string that parses as a JSON object or array is walked; a string that
parses as a URL reference loses userinfo and credential-named query and fragment parameters), so a nested `access_token`, a JSON-encoded `{"access_token":…}` and an
`X-Amz-Signature` are masked (revision 5). The frame gets one warning notice with a **count only** (revision 21: a
key name such as `access_token_<issued token>` can itself be a credential no redaction recognises, so no
dropped name is ever printed): "<n> columns are hidden because their names look like credentials. Map
them in frame.fields to show them." Inside the cells of kept inferred columns, credential-like members of
nested objects are **dropped** (name and value), not just masked, for the same reason (revision 21). Explicitly mapped fields are untouched: the author chose them, and the
publish review shows them.

**Row selection keeps credential ancestry** (revision 10). For an inferred frame, a masking pass masks the
**whole decoded response** before `frame.rows` selects rows, and rows are selected from that masked
copy. Since revision 22 a container under a credential-like key is replaced whole, so
`{"session":{"id":"…"}}` with `rows: "$.session"` selects the string `"***"`: the frame has **no rows**
and a warning notice "The selected rows are under a field whose name looks like a credential. Map them in
frame.fields to show them." (revision 23; this is the fail-closed projection). Frames with explicit `frame.fields` select from the unmasked response as today.

**Inferred-data masking is not the preview walk** (revision 12). The masking pass over inferred data
runs on the already-decoded value tree (`decodeJSON`'s result, bounded by the connection's response
limit, not the 1 MiB preview window), preserves its structure and applies the same rules (key rule,
name/value pairs, JSON-in-string, URL references, numbers) without any truncation, so rows beyond the
preview budget are kept. Its only limit is nesting: JSON-in-string unwrapping and container nesting
share a depth cap of 64; a subtree or embedded string beyond it is replaced by `"***"` (fail closed)
with the `entire_preview_masked_total{site="infer",kind="limit"}` count. Work is linear in the decoded
tree, which the response limit already bounds.

### 6.6 Interfaces

```go
// pkg/plugin/exchange.go
var inspectHeaderAllow = map[string]bool{ /* §6.3, canonical names */ }

type headerSummary struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Hidden string `json:"hidden,omitempty"` // "credential" | "not_allowed"
}

type responseSummary struct {
	// existing fields …
	BodyCut string `json:"bodyCut,omitempty"` // "invalid_json" | "limit"
}

type previewOptions struct {
	contentType string
	maxChars    int
	inspector   bool // false: conventional error fields only (error snippets)
	site        string // "inspect" | "error" | "health", for the metric
}
func previewBody(b []byte, o previewOptions, redact redactFunc) (text string, cut bool, reason string)

// pkg/plugin/response.go: errorSnippet gains the content type and inspector flag, and doJSON
// (its caller at response.go:55 and :91) takes the caller's inspector flag to pass on
func errorSnippet(b []byte, contentType string, inspector bool, redact redactFunc) string
func doJSON(client *http.Client, req *http.Request, limit int64, redact redactFunc, inspector bool) (upstreamResponse, error)

// pkg/plugin/drafts.go
type requestAccess struct { /* fromAlert, user, memoised drafts/inspect */ }
func queryAccess(req *backend.QueryDataRequest) *requestAccess
func resourceAccess(req *backend.CallResourceRequest) *requestAccess
func (a *requestAccess) inspect() (bool, error) // memoised; called only by the inspect route

// pkg/plugin/inspect.go: POST inspect (CallResource)
type inspectRequest struct {
	Query     json.RawMessage `json:"query"` // one /api/ds/query query object
	From, To  string          // time range, as /api/ds/query takes it
}
type inspectResponse struct {
	Frame       json.RawMessage  `json:"frame,omitempty"` // data.Frame JSON; absent when no frame was built
	Error       string           `json:"error,omitempty"` // redacted DataResponse.Error (full masked snippet)
	Status      int              `json:"status,omitempty"` // DataResponse.Status
	ErrorSource string           `json:"errorSource,omitempty"`
	Request     *requestSummary  `json:"request,omitempty"`  // absent when the query failed before a request was built
	Response    *responseSummary `json:"response,omitempty"` // absent when no upstream answer arrived
}
// The route answers HTTP 200 with this envelope whatever the query's outcome (validation, upstream,
// decoding and mapping failures included); 403 and 503 are only for the route's own refusals.
// 403 inspect_refused, 503 inspect_unavailable; Cache-Control: no-store, private
```

```ts
// src/shared/permissions.ts
canInspect: boolean; // = canEditManifests today; RFC 0004's canRunDrafts once it lands
// RequestDetails.tsx
interface HeaderSummary {
  name: string;
  value: string;
  hidden?: 'credential' | 'not_allowed';
  // ResponseSummary also gains otherHeaders?: number
}
interface ResponseSummary {
  /* … */ bodyCut?: 'invalid_json' | 'limit';
}
// meta.custom, beside response: never inside ResponseSummary
interface EntireCustomMeta {
  request: RequestSummary;
  response?: ResponseSummary;
  inspect?: 'withheld'; // QueryData only; the inspect route's answer is itself the "shown" case
}
```

### 6.7 Interaction with other RFCs

- **RFC 0013 (#84):** `QueryData` clears `inspect` for **every** caller before cache eligibility, without
  any authorization check (§6.1, G4), so `inspect` is never a cache bypass on `QueryData`; the flag is kept
  only for the per-caller notice, `custom.inspect` and the metric, applied after `cached` returns. The
  `POST inspect` route bypasses RFC 0013's cache on its own (§6.2). Test: viewer A sends `inspect`, viewer
  B a plain query, coalesced: B's frame has no notice, a cache hit for A still has it. RFC 0013's §6.4
  item 2 should drop the `drafts.allowed` bypass for `inspect` accordingly (revision 14; cross-reference
  comment on #84).
- **RFC 0010 (#79):** inspected page previews go through `previewBody`; its continuation-aware redaction
  runs in the value-redaction step (after the walk, before the cut). It may add `Link` to the allow-list
  with its masking.
- **RFC 0001 (#61):** per-step summaries are inspect details, gated the same way (its T11).
- **RFC 0004 (#69):** its §6.4 keeps `CanUseDrafts` for the Admin fallback and checks `drafts:run`
  through its remote checker in `drafts.go`; `requestAccess.inspect()` calls that same checker with the
  same cache and slots, lazily (§6.1). No new action; the `drafts:run` description gains "and see
  upstream response details (RFC 0014)" when both are accepted. The UI reads `canRunDrafts`.
- **RFC 0008 (#74):** token endpoint responses are never previewed today; if that changes, §6.4 masks
  `access_token`.

## 7. Security considerations

Threat model: the attacker is an authenticated Grafana user with Viewer (or Editor without registry
rights) who can query a connection, or anyone who sees a browser with an editor's Test tab open. Assets:
response fields the manifest didn't map, upstream-issued credentials, infrastructure details in headers.

| #   | Threat                                                                                                  | Mitigation                                                                                                                                                                        | Requirement              |
| --- | ------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------ |
| T1  | Viewer sets `inspect` via `/api/ds/query`, Explore or query JSON to read the raw response.              | Server-side inspect check; details never computed for non-inspectors; e2e test as Viewer.                                                                                         | SEC-INSP-01, SEC-INSP-02 |
| T2  | A saved query or public dashboard carries `inspect: true`.                                              | The gate trusts the role Grafana assigns to `PluginContext.User` (an auth proxy or anonymous org role set to Admin is an admin decision); alerting never inspects.                | SEC-INSP-01              |
| T3  | Upstream returns a session token in a custom response header.                                           | Header values only for the allow-list; credential names masked regardless.                                                                                                        | SEC-INSP-04              |
| T4  | Upstream returns a token in a JSON, NDJSON, BOM- or XSSI-prefixed, nested-JSON-string or form body.     | JSON detection ignores `Content-Type`; structural masking with recursion into JSON strings and URL query values; form masking.                                                    | SEC-INSP-05, SEC-INSP-06 |
| T5  | Malformed JSON makes the walk skip a value and quote it raw.                                            | Walk failure stops the preview at the last complete token; remainder never quoted.                                                                                                | SEC-INSP-05              |
| T6  | Large, deeply nested or huge-masked-subtree body makes the walk expensive on the every-user error path. | Input-byte cap with bounded doubling to 1 MiB, masked subtrees scanned not re-emitted, depth 64; benchmark acceptance.                                                            | SEC-INSP-05              |
| T7  | Re-encoding produces a spelling of a sent secret that value redaction doesn't know.                     | Each decoded string redacted before re-encoding; re-encoded with `EscapeJSONString`; output redacted again.                                                                       | SEC-INSP-05              |
| T8  | Inspect details enter a shared cache (RFC 0013 or Grafana's query or resource cache).                   | `QueryData` never returns them; only the `POST inspect` route does, with `no-store`, outside RFC 0013's cache, and `503` until gate C1 shows `POST` resource calls aren't cached. | SEC-INSP-02, SEC-INSP-11 |
| T9  | Frontend hides details but the backend still sends them (UI-only gate).                                 | The backend is the gate; the frontend only decides whether to ask and how to render; a Go test and an RTL test.                                                                   | SEC-INSP-02, SEC-INSP-07 |
| T10 | A viewer floods `inspect` to exhaust authorization capacity (RFC 0004).                                 | `QueryData` never checks; the route uses per-user slots and answers `503` when none is free.                                                                                      | SEC-INSP-01              |
| T11 | Error messages give non-inspectors raw unmapped body text.                                              | `QueryData` and health errors give everyone scalar conventional error fields of JSON bodies only, no snippet for non-JSON 2xx bodies.                                             | SEC-INSP-10              |
| T12 | Inferred columns show an upstream token to every viewer.                                                | Cut from this RFC (§6.5) into its own follow-up; not mitigated here.                                                                                                              | —                        |
| T13 | Logging inspect runs leaks who looked at what.                                                          | Log field `inspect` (outcome only) only; Grafana's request log already has the user.                                                                                              | SEC-INSP-08              |

Limits (revision 30). Under the owner rule of 2026-12-23 no residual risk is accepted on a credential
path; R2 and R7, which earlier revisions left for the owner, are closed by a fix or by cutting the part
that carried them (§15 D11, D13). R6 is **deferred, not closed**: it predates this RFC and its fix is its
own backlog security item (§15 D12). What remains are limits of the feature, not open findings:

- R1. Registry editors see unmapped fields: the feature; they author the mapping and could map any field
  into a frame anyway.
- R2 (closed by the cut). A name-based key rule can't recognise a credential under a neutral name
  (`code` without OAuth siblings, `data`, `result`). After revision 30 this matters only in the `POST
inspect` preview, which only registry editors receive (R1); every viewer-facing path in this RFC
  (`QueryData` and health errors, headers) quotes no upstream text at all. The viewer-facing case,
  inferred columns, left with §6.5.
- R3. Non-JSON, non-form bodies (HTML, plain text, XML such as AWS STS `<SessionToken>`) are redacted by
  value only in inspect previews, which only inspectors get; error messages never quote them (revision
  8). Same reasoning as R2.
- R4. Removed with §6.5 (it described inferred frames).
- R5. SQL driver error text (`sql.go:178-188`) can quote row values; tracked as a separate SQL item.
- R6 (deferred in revision 31, open in the backlog). **Entries cached before the upgrade.** Builds before this RFC return inspect
  details through `QueryData`; where an admin turned Grafana Enterprise query caching on for an Entire
  connection, such an entry can be replayed to a viewer who posts identical query JSON until it expires,
  and a cache hit never reaches the plugin. This exposure exists in today's builds and this RFC neither
  creates nor widens it. Revision 30 added a first-start cache clear with an admin-banner fallback; Codex's
  review of 99289c1 showed that the documented clean API is **global** (every cached datasource, permission
  on `datasources:*`) and that no part of the design could **block** cache hits while a clear was pending,
  so the plugin can't make this fail closed from inside the RFC. The clear, the banner and gate C2 are
  therefore cut into their own security item in the `RFC backlog` epic (#70), which starts from that
  evidence (one coordinated global clean, an enforced Grafana-layer bypass, a replay test before any
  admin action). Until that item ships, the security release's CHANGELOG tells Enterprise admins who
  enabled query caching on an Entire connection to clean the query cache once after upgrading.
- R7 (fixed). Upstream-chosen numbers and dates in allow-listed headers: no longer emitted (§6.3,
  revision 30). Header values are from fixed vocabularies of a few tokens per header, which can't carry
  an issued credential.

Nothing here weakens an existing control: credential-name masking, value redaction, `redactThenCut`'s
margin rule and short-secret withholding (AUTH-NFR-06) all stay and run after the new steps.

## 8. UX

- **Wording.** Viewers know "users who can edit manifests" (`TestTab.tsx:280`), not "registry
  editors", so every string names that capability: one string everywhere. The README's draft-access
  paragraph (`README.md:42`, "users who can change manifests") is reworded to match (SEC-INSP-09).
- **Test tab (inspector).** `TestTab` runs the query through the `POST inspect` resource route
  (`getBackendSrv().fetch`, `showErrorAlert: false`) instead of `/api/ds/query`. A query failure comes
  back as `200` with `error`, `status` and `errorSource` in the envelope and is shown like any query error,
  next to whatever request and response details exist (revision 10). Only the route's own `403` or `503`
  makes it fall back to `/api/ds/query` without `inspect` and show the hidden-details line below.
- **Test tab (non-inspector).** `TestTab` posts to `/api/ds/query` without `inspect`. Where the "Response details"
  `Collapse` would be, a muted `Text` line: "Response headers and body are hidden. Only users who can
  edit manifests see what the upstream returned." No second `Alert` (the page already shows "Read-only
  access", `ManifestPage.tsx:261`), no disabled control, no role name. Shown in both the success and the
  error panel. Also shown after an inspector's `403`/`503` fallback (permissions are read once per page
  load).
- **Test tab (inspector).** The "Response details" `Collapse` description (`RequestDetails.tsx:143-146`)
  becomes: "What the upstream returned, before the frame mapping. Only diagnostic headers (content type,
  caching, rate limits) show values; cookies and credential headers are shown as ***, and other headers
  are only counted. Values under keys like token or password are shown as ***. Long bodies are cut."
  The count renders below the header list as "<n> other headers hidden". No per-cell tooltip (not keyboard
  reachable). A preview cut by `bodyCut` ends with a muted line: "The preview stops here because the
  rest of the body isn't valid JSON." (`invalid_json`) or "The preview stops here because the body is
  too large to scan." (`limit`).
- **Explore / panel notices.** The info notice appears in the panel's notice icon, as Grafana renders
  frame notices.
- Components: `Collapse`, `Text`, `Stack` from `@grafana/ui`, as `RequestDetails.tsx` uses today.

## 9. Observability

- `entire_inspect_total{outcome}`, `outcome` ∈ `shown`, `withheld`, `refused`, `unavailable`, `alert`:
  `shown`/`refused`/`unavailable` from the resource route, `withheld`/`alert` from `QueryData`; one count per query that
  set the flag (cache hits and RFC 0010 page loops count once per query). Bounded labels (OBS-NFR-01).
- `entire_preview_masked_total{site,kind}`, `site` ∈ `inspect`, `error`, `health`; `kind` ∈
  `key`, `invalid_json`, `limit`: one count per preview that §6.4 changed.
- The query log line (`pkg/plugin/querylog.go:101-112`) gains `inspect` = `shown`/`withheld`/`refused`/`unavailable`/`alert`,
  absent when the flag wasn't sent. Level unchanged.
- Both metrics go in the README metric table (`README.md:~77`).

## 10. Testing and docs

- **Go unit:** `CanInspect` truth table (nil user, Viewer, Editor, Admin, `FromAlert`, authorization error →
  withheld); `inspect()`
  not called when no query sets the flag (counting fake); `query` per combination asserts
  presence/absence of `headers`/`body` in marshalled `meta.custom`, the notice and `custom.inspect`,
  none of them for SQL or alerts; header allow-list (every listed name shown, `Link`, `Location`,
  `Server`, `X-Subject-Token`, `X-Access-Token-<token>` not named, only counted in `otherHeaders`, `Set-Cookie` stays `credential` in a mutated list);
  `previewBody` vectors: nested keys, strings in arrays under `tokens`, `{"otp":123456}` and `{"token":123456}` masked, a JSON-encoded string wrapping an encoded object, a truncated embedded object (masked whole), XML and HTML error bodies giving no snippet, `max_tokens`/`total_tokens`/`expires_in`/
  `token_type`/`session_count` kept, key separator and case variants (`api.key`, `private key`),
  `{"\u0074oken":…}`, duplicate keys, a secret straddling the 2,048 cut, invalid JSON mid-value, depth 65,
  BOM with `text/plain` and with `application/json`, `)]}',\n`, `while(1);` and `for(;;);` prefixes with a credential, NDJSON, `null`-, boolean- and number-led streams with a credential, `name`/`value` pairs (`{"key":"Authorization","value":"Bearer …"}`, either order, and the numeric `{"name":"otp","value":123456}`), URLs with userinfo, credential fragments and relative references, an unparsable URL (`%ZZ`) with a credential query masked whole, container-valued `error`/`message`/`detail` (never copied), JSON-in-string, double-encoded JSON in an `error` field and in a health message (budget exhausted → `"***"`), signed URL
  value, form body, HTML with `application/json` (value redaction, not empty), numbers above 2^53 kept,
  a secret echoed with `\u` escapes; non-inspector error messages (conventional fields only, the two
  fixed sentences).
- **Benchmark (acceptance of SEC-INSP-05):** 1 MiB body, 1 MiB masked subtree, depth 64: walk time and
  allocations bounded (recorded in the test, fails above 2× the recorded baseline).
- **Fuzz:** extend the existing body-preview and error-quote targets in `pkg/plugin` and add
  `FuzzPreviewBody` to `mise.toml`'s `test:fuzz` list (anchor the existing entry as
  `-fuzz='^FuzzPreview$'`, since `-fuzz` refuses a pattern matching two targets, and add
  `-fuzz='^FuzzPreviewBody$'`) and SEC-NFR-05: a planted unique marker under a
  credential-like key never appears; valid JSON to which **no** masking or redaction rule applies
  (generator excludes credential-like keys and name/value pairs, structured-looking or URL strings, and
  connection secrets) and that is not cut parses back to the same value (`UseNumber`). Required
  transformations (masking a malformed structured string such as `{"message":"{"}`, URL masking) are
  tested by their own vectors (revision 14).
- **RFC 0013 coalescing test** in §6.7, when both exist.
- **RTL:** `TestTab` sends `inspect: false` without `canInspect` and renders the hidden-details line;
  with `canInspect` and a `withheld` frame, renders the line too; with `shown`, renders the new
  `Collapse` description and the `bodyCut` lines; the inspector path posts to the resource route and
  falls back on `403` and `503`.
- **E2E (Playwright, `run-e2e` skill):** the mock API (`tests/mockapi`, `pkg/mockapi`) returns
  `access_token` in the body and `X-Subject-Token` in a header; as Viewer and as Admin, POST
  `/api/ds/query` with `inspect: true` and assert no `response.headers`/`response.body` in either; as
  Viewer, POST the `inspect` route and assert `403`; as Admin, assert both present, `X-Subject-Token`
  absent from the header list and counted in `otherHeaders`, `access_token` masked, and `Cache-Control: no-store`.
- **Docs:** README paragraph on draft access (`README.md:42-45`) says who sees response details; the
  "Secrets" paragraph (`README.md:399-400`) mentions the header allow-list and key masking and links
  `docs/security/inspect-access.md` ("What viewers can see": request summary yes, raw response no,
  recommend explicit `frame.fields`, and that response details come only from the Test tab); metric table; OBS-FR-05 and UI-FR-13 text narrowed in this PR; CHANGELOG notes the behaviour
  change, including that error message text changes for every user (alert templates or log queries
  matching on it may need updating); screenshots refreshed for a viewer's and an editor's Test tab
  (`refresh-screenshots` skill).

## 11. Alternatives

1. **Refuse the query (403) when a non-inspector sets `inspect`.** Equally safe, but breaks the Test tab
   and any saved query that carries the flag, for no disclosure benefit. Rejected (D2).
2. **Leave inspect open, rely on redaction.** Doesn't address unmapped fields at all. Rejected.
3. **Admin- or manifest-configurable header allow-list.** A manifest setting would let one author unmask
   upstream tokens on every other editor's screen; an admin setting adds a settings surface for marginal
   value. Rejected for now; revisit if editors report missing headers.
4. **Datasource writers as inspectors.** A datasource writer is not trusted with the mapping. Rejected.
5. **A dedicated `responses:inspect` RBAC action.** RFC 0004 keeps a closed set and no use case needs
   inspect without draft runs. Deferred to an RFC 0004 amendment if one appears.
6. **Keep numbers under credential-like keys.** Leaves numeric credentials (`{"otp":123456}`) visible.
   Rejected in revision 8 (D8): numbers are masked, with a narrow counter exception.
7. **Require explicit `frame.fields` to publish.** Rejected in revisions 4–29 as breaking the quick-start
   flow; revision 30 instead cuts inferred columns into a follow-up RFC that starts from this option,
   since merged RFCs 0001 and 0003 rely on inference and must be amended with it (§6.5).
8. **Keep upstream numbers and dates in header values, capped at 15 digits** (revisions 15–29). Rejected
   in revision 30 (D13): the cap bounds the channel but doesn't close it.
9. **Clear pre-upgrade cache entries in this release** (revision 30). Cut in revision 31 (D12): the
   clean API is global and a pending clear can't block cache hits; it is its own backlog item.

## 12. Pros and cons

Pros: closes a viewer data-exposure path with a small, lazy server gate; stops upstream-issued
credentials reaching browsers through previews, header values and errors; one place other RFCs can
rely on.

Cons: viewers lose raw-response debugging they have today, and every user's error messages change shape
for JSON bodies (documented); editors lose values of non-allow-listed headers and string values under
credential-like keys (including some false positives such as a `ticket` id); the JSON walk adds bounded
CPU on preview and error paths; editors lose the values of number- and date-valued headers (size comes
from the plugin's own measurement); inferred columns stay as on `mvp` until the follow-up RFC (§6.5).

## 13. Rollout

No feature flag: it is a security fix and every change only removes output.

- **Phase 0 — gate C1:** with evidence (request captures on the minimum and latest supported Grafana,
  Enterprise query and resource caching on), show that `POST` resource calls are never served from a
  Grafana cache. Security sign-off recorded in this RFC. Until then the route answers `503`.
- **Phases 1 and 2 ship in the same release** (revision 27): the gate alone would leave issued
  credentials reaching viewers through error snippets, so the security release is
  cut only when both are done; they stay separate phases for review and testing only.
- **Phase 1 — gate** (SEC-INSP-01, 02, 03, 07, 11; `entire_inspect_total` and the log field of 08;
  the access paragraphs of 09): `CanInspect`, lazy `requestAccess`, notice
  and `custom.inspect`, `POST inspect` route, Test tab `canInspect` and fallback, metric and log field, Viewer e2e, docs,
  OBS-FR-05/UI-FR-13 text, CHANGELOG (with the pre-upgrade cache note of R6).
- **Phase 2 — safe previews** (SEC-INSP-04, 05, 06, 10; completes 08 and 09): header allow-list and `hidden`,
  `previewBody` with benchmark and fuzz, error snippets and health messages through it,
  `entire_preview_masked_total`, screenshots.
- **Phase 3 — RBAC** (with RFC 0004 phase 1): `requestAccess.inspect()` uses RFC 0004's `drafts:run`
  checker (same cache, slots, fail-to-`withheld`); `canInspect` reads `canRunDrafts`; RFC 0004's action
  description updated.

Definition of done: every SEC-INSP requirement `Done` with its acceptance test; the Viewer e2e passes on
the minimum and latest supported Grafana in CI; C1 has evidence; README, security docs and screenshots
updated; RFC 0013's text no longer treats `inspect` as a cache bypass on `QueryData`.

## 14. Dependencies

- None for phases 0–2 (code on `mvp`). Phase 3 needs RFC 0004 (#69) accepted and built.
- Coordinates with RFC 0013 (#84) on `requestAccess`/`requestOrigin` and with RFC 0010 (#79) on the
  preview pipeline and `Link`.

## 15. Decisions on the open questions

| #   | Question                                                     | Decision (stricter on security)                                                                                                                                                                                                                                                                    |
| --- | ------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| D1  | Who may inspect?                                             | Exactly who may run drafts: registry editors, interactively, never alerting or user-less requests.                                                                                                                                                                                                 |
| D2  | Refuse or degrade for non-inspectors?                        | Degrade with an info notice; no disclosure either way, and degrading keeps the Test tab and saved queries working.                                                                                                                                                                                 |
| D3  | Datasource writers?                                          | No.                                                                                                                                                                                                                                                                                                |
| D4  | Header values for editors: deny-list or allow-list?          | Allow-list; unknown headers masked by default; `Link` excluded until RFC 0010's masking exists.                                                                                                                                                                                                    |
| D5  | Error snippets in `QueryData` and health checks?             | No upstream text: status, safe media type, size, and well-known error identifiers from a fixed list.                                                                                                                                                                                               |
| D6  | Configurable allow-list?                                     | No (alternative 3).                                                                                                                                                                                                                                                                                |
| D7  | Record who inspected in the plugin log?                      | No; Grafana's request log already has the user; the plugin logs only the outcome.                                                                                                                                                                                                                  |
| D8  | Mask non-string values under credential-like keys?           | Numbers yes, except keys ending in `tokens`, `count`, `limit`, `length`, `ttl`, `expiresin`, `expiresat`; booleans and `null` no.                                                                                                                                                                  |
| D9  | Authorization error on the inspect check?                    | Withhold the details (fail closed) without failing the query.                                                                                                                                                                                                                                      |
| D10 | Grafana's query cache?                                       | Inspect details never travel through `QueryData`; only a `POST` resource route, `503` until gate C1 has evidence.                                                                                                                                                                                  |
| D11 | R2: accept neutral-named credentials in inferred frames?     | No (revision 30). Inferred columns are cut into a follow-up RFC that starts from "no inference in `QueryData`"; that option amends merged RFCs 0001 and 0003, so it can't be decided inside this RFC. Reason: the owner rule accepts no residual risk on a credential path.                        |
| D12 | R6: leave pre-upgrade cache entries to admins?               | Cut from this RFC (revision 31) into its own `RFC backlog` security item. Reason: the clean API is global and the plugin can't block Grafana cache hits, so no in-RFC design closes the window; the exposure predates this RFC, and the CHANGELOG tells admins to clean once until the item ships. |
| D13 | R7: keep capped upstream numbers and dates in header values? | No (revision 30). Only fixed-vocabulary tokens are shown; number- and date-valued headers by name only. Reason: same rule; a cap bounds the channel but doesn't close it.                                                                                                                          |

## 16. Review log

| #   | Reviewer                                                                                                                                               | Finding                                                                                                                                                                                                                                                                                                                                                                                                     | Resolution                                                                                                                                                                                                                                                                                            |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (high)                                                                                                                              | Masking skipped for BOM-prefixed, XSSI-prefixed and top-level-string JSON that `decodeJSON` accepts; `Content-Type` decided the path                                                                                                                                                                                                                                                                        | Detection strips BOM and XSSI prefixes and ignores `Content-Type`; `"` starts a walk (§6.4, T4)                                                                                                                                                                                                       |
| 2   | security-architect (high)                                                                                                                              | Frame mapping is not a projection boundary: `inferFields` maps every key, so tokens reach viewers through frames                                                                                                                                                                                                                                                                                            | Claims narrowed (§1); `inferFields` skips credential-like string keys with a notice (§6.5, SEC-INSP-12, T12); R4 for the rest                                                                                                                                                                         |
| 3   | security-architect (medium)                                                                                                                            | Non-inspectors still get 200 raw characters in error and health messages                                                                                                                                                                                                                                                                                                                                    | Non-inspectors get conventional error fields of JSON bodies only; no snippet for non-JSON 2xx; health checks use the inspector form only for inspectors (§6.4, T11, D5)                                                                                                                               |
| 4   | security-architect (medium)                                                                                                                            | Grafana's own query cache may serve an inspector's frame to a viewer                                                                                                                                                                                                                                                                                                                                        | Phase 0 gate C1; per-run `inspectRun` until it passes; docs say to keep caching off (§6.2, T8, SEC-INSP-11, D10)                                                                                                                                                                                      |
| 5   | security-architect (medium)                                                                                                                            | Re-encoding then redacting can produce a secret spelling `redactValues` doesn't know                                                                                                                                                                                                                                                                                                                        | Strings redacted before re-encoding with `EscapeJSONString`, output redacted again (§6.4, T7)                                                                                                                                                                                                         |
| 6   | security-architect (medium)                                                                                                                            | JSON in strings, signed URLs, form bodies, XML missed; `Link` relied on RFC 0010 masking absent on `mvp`                                                                                                                                                                                                                                                                                                    | Recursion into JSON strings, URL query masking, form masking; R3 widened to XML; `Link` dropped (§6.3, §6.4)                                                                                                                                                                                          |
| 7   | security-architect (low)                                                                                                                               | Key rule: strip all non-alphanumerics, `jwt` contains, more names; unicode-escaped and duplicate keys need vectors                                                                                                                                                                                                                                                                                          | Rule rewritten; vectors added (§6.4, §10)                                                                                                                                                                                                                                                             |
| 8   | security-architect (low)                                                                                                                               | Walk details missing: depth cap, key/value tracking, NDJSON, `more=true` to `redactThenCut`                                                                                                                                                                                                                                                                                                                 | Specified (§6.4)                                                                                                                                                                                                                                                                                      |
| 9   | security-architect (low)                                                                                                                               | SQL driver errors can quote row values; `sql.go:159` reference wrong                                                                                                                                                                                                                                                                                                                                        | R5 and the SQL non-goal; reference fixed to `sql.go:160-162`                                                                                                                                                                                                                                          |
| 10  | security-architect (low)                                                                                                                               | T2 overclaimed "public dashboards and alerting have no Admin user"                                                                                                                                                                                                                                                                                                                                          | Reworded: the gate trusts the role Grafana assigns (T2)                                                                                                                                                                                                                                               |
| 11  | system-design-architect (high)                                                                                                                         | Phase 3 misread RFC 0004: `CanUseDrafts` is unchanged there and the remote check would run on every published query                                                                                                                                                                                                                                                                                         | Lazy, memoised per request, only when a query asks; `FromAlert` first; authz error → `withheld`; phase 3 rewritten against RFC 0004's checker (§6.1, §6.7, G4, T10, D9)                                                                                                                               |
| 12  | system-design-architect (high)                                                                                                                         | The walk isn't bounded by the preview (masked subtrees, huge strings)                                                                                                                                                                                                                                                                                                                                       | Input-byte cap with bounded doubling to 1 MiB, masked subtrees scanned, reason `limit`, benchmark acceptance (§6.4, T6, §10)                                                                                                                                                                          |
| 13  | system-design-architect (high)                                                                                                                         | `application/json` HTML error pages would become empty for every user                                                                                                                                                                                                                                                                                                                                       | Detection by first byte; non-JSON goes to value redaction as today (§6.4)                                                                                                                                                                                                                             |
| 14  | system-design-architect (high)                                                                                                                         | `Token()` loses big numbers; different escaper changes spellings                                                                                                                                                                                                                                                                                                                                            | `UseNumber`, `EscapeJSONString`, round-trip fuzz property (§6.4, §10)                                                                                                                                                                                                                                 |
| 15  | system-design-architect (medium)                                                                                                                       | Notice and metric inside RFC 0013's closure would be stored or coalesced                                                                                                                                                                                                                                                                                                                                    | Per-caller parts applied after `cached`; coalescing test (§6.2, §6.7)                                                                                                                                                                                                                                 |
| 16  | system-design-architect (medium)                                                                                                                       | `Link` allow-listed while RFC 0010 masks it whole                                                                                                                                                                                                                                                                                                                                                           | `Link` dropped; RFC 0010 may add it back with its masking (§6.3, §6.7)                                                                                                                                                                                                                                |
| 17  | system-design-architect (medium)                                                                                                                       | Key rule hits `max_tokens`, `total_tokens`, `token_type`, `session_count`                                                                                                                                                                                                                                                                                                                                   | String leaves only; `tokentype` and `sessioncount` excepted; negative vectors; loss stated in §12 (D8)                                                                                                                                                                                                |
| 18  | system-design-architect (medium)                                                                                                                       | Interfaces: header `hidden` reason, `bodyCut`, `errorSnippet` signature missing                                                                                                                                                                                                                                                                                                                             | Added (§6.6)                                                                                                                                                                                                                                                                                          |
| 19  | system-design / observability                                                                                                                          | Alert requests counted as `withheld`; masked metric lacked site; count unit undefined; use case 4 contradicted §6.2                                                                                                                                                                                                                                                                                         | `outcome="alert"`; `site` label and `kind="limit"`; one count per query; alerts get no `custom.inspect` (§5, §6.2, §9)                                                                                                                                                                                |
| 20  | system-design / testing (low)                                                                                                                          | Frontend `canInspect` may disagree with the backend; SQL should get no notice; fuzz targets must be listed in `mise.toml`; unique marker                                                                                                                                                                                                                                                                    | RTL for `canInspect` + `withheld`; SQL ignores the flag; `mise.toml` and SEC-NFR-05 named; unique marker (§6.2, §10). The suggested `tests/readOnly.spec.ts` doesn't exist; the e2e uses a Viewer login added with the test                                                                           |
| 21  | system-design (low)                                                                                                                                    | OBS-FR-05 and UI-FR-13 still promise headers and body; error text change needs a CHANGELOG note                                                                                                                                                                                                                                                                                                             | Both requirement texts narrowed in this PR; CHANGELOG note (§10)                                                                                                                                                                                                                                      |
| 22  | ux-ui-architect (high)                                                                                                                                 | "Registry editors" is unknown to viewers; "check the table above" wrong; strings differ between §5 and §8                                                                                                                                                                                                                                                                                                   | One string naming "users who can edit manifests", used in §5, §6.2, §8 and SEC-INSP-03                                                                                                                                                                                                                |
| 23  | ux-ui-architect (medium)                                                                                                                               | Per-cell tooltip not keyboard reachable and wrong; invalid-JSON badge too long; two stacked alerts                                                                                                                                                                                                                                                                                                          | Collapse description explains masking; muted lines for `bodyCut` and for withheld details; no second `Alert` (§8)                                                                                                                                                                                     |
| 24  | docs-expert                                                                                                                                            | No README "Test tab section"; metrics missing from the table; new page unnamed; screenshots                                                                                                                                                                                                                                                                                                                 | README paragraphs named, metric table, `docs/security/inspect-access.md`, `refresh-screenshots` (§10)                                                                                                                                                                                                 |
| 25  | rfc-consistency-reviewer                                                                                                                               | 11 inconsistencies: §6.6→§6.7 reference; G1 named both a goal and the cache gate; 08 and 09 spanned two phases; T13 missing `alert`; use case 5 vs §6.4; "ignoring Content-Type" vs the form branch; SEC-INSP-10 missing a sentence; truth table missing the authz case; `-fuzz=FuzzPreview` would match two targets; SEC-INSP-05 reference; README wording. Plus `doJSON` doesn't know the caller's access | All fixed (revision 3): gate renamed C1; phases split 08/09 explicitly; `doJSON` takes the inspector flag (§6.6)                                                                                                                                                                                      |
| 26  | Codex (P1, security, [5014762535](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5014762535))                                   | A Test-tab nonce doesn't stop Grafana's query cache serving an inspector's response to a viewer who posts the same JSON without it; docs are not fail-closed                                                                                                                                                                                                                                                | `QueryData` never returns inspect details; they come only from a `POST inspect` resource route with `no-store`, which answers `503` until gate C1 has evidence that `POST` resource calls aren't cached; `inspectRun` removed (§6.1, §6.2, §6.6, §8, T8, D10) — revision 4                            |
| 27  | Codex (P2, security, [5014762558](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5014762558))                                   | One-level recursion leaves double-encoded JSON strings unexamined in conventional error fields                                                                                                                                                                                                                                                                                                              | Recursion shares one input and depth budget; a structured-looking string left when it runs out is replaced by `"***"`; double-encoded error and health vectors (§6.4, §10) — revision 4                                                                                                               |
| 28  | Codex (P1, security, [5014762551](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5014762551))                                   | Inferred credential columns survive when the first-row value is an object or `null`                                                                                                                                                                                                                                                                                                                         | `inferFields` drops every credential-like key whatever the type in any row, and masks nested values of the remaining object columns (§6.5, T12, SEC-INSP-12) — revision 4                                                                                                                             |
| 29  | Codex (P1, security, [5014805977](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5014805977))                                   | Inferred string values bypassed masking: a JSON-encoded token or a signed URL in a kept column reached viewers                                                                                                                                                                                                                                                                                              | Every inferred value goes through §6.4's masking, strings included (JSON-in-string walked, signed-URL query values masked); vectors added (§6.5, SEC-INSP-12) — revision 5                                                                                                                            |
| 30  | Copilot (security), [5015002293](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002293)                                     | Conventional error fields copied objects or arrays wholesale (`{"error":{"users":[…]}}`)                                                                                                                                                                                                                                                                                                                    | Scalar values only; `error` and `errors[0]` traversed, never copied; container vectors (§2, SEC-INSP-10) — revision 6                                                                                                                                                                                 |
| 31  | Copilot (security, on f226d9d), [5015002374](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002374)                         | A nonce doesn't stop Grafana cache replay; role keys and revocation                                                                                                                                                                                                                                                                                                                                         | Already fixed in revision 4 (row 26): `QueryData` never returns details; the `no-store` `POST inspect` route checks current authorization on every call and answers `503` until gate C1; nothing cacheable carries details, so revocation applies on the next call                                    |
| 32  | Copilot (security), [5015002454](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002454)                                     | `{"key":"Authorization","value":"Bearer …"}` leaves the credential visible                                                                                                                                                                                                                                                                                                                                  | Name/value pairs: the sibling `value` is masked when `name`/`key` is credential-like or a credential header name, any order (§6.4) — revision 6                                                                                                                                                       |
| 33  | Copilot (security), [5015002566](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002566)                                     | `)]}',\n` leaves a comma; `for(;;);` unrecognised                                                                                                                                                                                                                                                                                                                                                           | Complete prefixes recognised, vectors added (§6.4, §10) — revision 6                                                                                                                                                                                                                                  |
| 34  | Copilot (security), [5015002630](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002630)                                     | Primitive-led NDJSON (`null\n{"access_token":…}`) took the value-only path                                                                                                                                                                                                                                                                                                                                  | Trial walk for primitive-led streams, falling through only when it isn't a JSON stream; vectors (§6.4, SEC-INSP-05) — revision 6                                                                                                                                                                      |
| 35  | Copilot (security, on f226d9d), [5015002694](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002694)                         | One-level recursion leaves double-encoded JSON unexamined                                                                                                                                                                                                                                                                                                                                                   | Already fixed in revision 4 (row 27): shared budget, structured strings replaced by `"***"` when it runs out                                                                                                                                                                                          |
| 36  | Copilot (security), [5015002761](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002761)                                     | Userinfo, fragment parameters and relative URLs kept credentials                                                                                                                                                                                                                                                                                                                                            | URL references, absolute or relative, lose userinfo and have credential-named query and fragment parameters masked (§6.4) — revision 6                                                                                                                                                                |
| 37  | Copilot (security), [5015002822](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002822)                                     | The `inspector` argument for errors was undefined outside inspect runs; fuller editor errors could be coalesced to viewers                                                                                                                                                                                                                                                                                  | `QueryData` errors and health messages use the reduced form for everyone; only the `POST inspect` route, after its check, gives the full masked snippet (§6.4) — revision 6                                                                                                                           |
| 38  | Copilot (security, on f226d9d), [5015002888](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002888)                         | Inferred columns: first-row `null`, neutral-key containers                                                                                                                                                                                                                                                                                                                                                  | Already fixed in revisions 4–5 (rows 28–29): credential-like keys dropped whatever the type, every remaining value masked                                                                                                                                                                             |
| 39  | Copilot, [5015002956](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015002956)                                                | `inspect` typed inside `ResponseSummary` but lives at `meta.custom.inspect`                                                                                                                                                                                                                                                                                                                                 | Separate `EntireCustomMeta` type (§6.6) — revision 6                                                                                                                                                                                                                                                  |
| 40  | Codex (P1, security), [5015032488](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015032488)                                   | Per-cell masking of inferred columns can't apply the name/value rule to top-level `{"name":"Authorization","value":"Bearer …"}` rows                                                                                                                                                                                                                                                                        | Each inferred row object is masked whole by the walk before cells are extracted; regression vector (§6.5, SEC-INSP-12) — revision 7                                                                                                                                                                   |
| 41  | Copilot (HIGH security, [PR comment on b9b9f9b](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7946126350) item 1)             | A JSON-encoded string wrapping an encoded object, or a truncated embedded object, escaped the walk                                                                                                                                                                                                                                                                                                          | JSON string literals unwrapped recursively; a structured-looking string that fails to parse is masked whole, not only when the budget runs out (§6.4) — revision 8                                                                                                                                    |
| 42  | Copilot (HIGH security, same comment item 2)                                                                                                           | Per-cell inferred masking loses name/value context                                                                                                                                                                                                                                                                                                                                                          | Already fixed in revision 7 (row 40): rows masked whole before cells are extracted                                                                                                                                                                                                                    |
| 43  | Copilot (HIGH security, same comment item 3)                                                                                                           | Non-JSON error bodies (XML `<SessionToken>`, HTML) still reached viewers in error snippets; contradicted G3 and T11                                                                                                                                                                                                                                                                                         | `QueryData` and health errors quote no non-JSON body at all: status, content type and size only; R3 narrowed to inspect previews (§6.4, D5, SEC-INSP-10) — revision 8                                                                                                                                 |
| 44  | Copilot (MEDIUM security, same comment item 4)                                                                                                         | Numeric credentials (`{"otp":123456}`) kept                                                                                                                                                                                                                                                                                                                                                                 | Numbers under credential-like keys masked, with a narrow counter exception (`…tokens`, `count`, `limit`, `length`, `ttl`, `expiresin`, `expiresat`); D8 and alternative 6 reversed (§6.4) — revision 8                                                                                                |
| 45  | Codex (P2, security, [5015059034](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015059034))                                   | Primitive and array rows (`["/download?access_token=…"]`) have no row object, so revision 7's row masking skipped them                                                                                                                                                                                                                                                                                      | Every inferred row value is masked whole, primitives and arrays included; vectors added (§6.5, SEC-INSP-12) — revision 9                                                                                                                                                                              |
| 46  | Copilot (P1 security), [5015084056](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015084056)                                  | `frame.rows` drops credential ancestry: `{"session":{"id":…}}` with `rows: "$.session"` exposes `id`                                                                                                                                                                                                                                                                                                        | Inferred frames mask the whole decoded response before row selection and select from the masked copy (§6.5, SEC-INSP-12) — revision 10                                                                                                                                                                |
| 47  | Copilot (P1 security), [5015084156](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015084156)                                  | Grafana cache entries warmed by pre-upgrade builds still hold inspect details and replay without reaching the plugin                                                                                                                                                                                                                                                                                        | No plugin change can reach a cache hit; R6: upgrade notes require clearing the query cache of Entire connections with caching on, security release, C1 evidence for warm → upgrade → clear → replay miss; residual bounded by TTL, **owner decision needed** (§7 R6, §13) — revision 10               |
| 48  | Copilot (P1 security), [5015084230](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015084230)                                  | Dropped-key names in the notice can carry a connection secret; the frame redactor skips notices                                                                                                                                                                                                                                                                                                             | Key names redacted with short-secret withholding, control characters stripped, 64-character cap (§6.5, SEC-INSP-12) — revision 10                                                                                                                                                                     |
| 49  | Copilot (P2), [5015084297](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015084297)                                           | A boolean `inspect()` can't tell denial from unavailability                                                                                                                                                                                                                                                                                                                                                 | `inspect() (bool, error)`: error → `503`, false → `403` (§6.2, §6.6) — revision 10                                                                                                                                                                                                                    |
| 50  | Copilot (P2), [5015084400](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015084400)                                           | The route's envelope dropped `DataResponse.Error`                                                                                                                                                                                                                                                                                                                                                           | Envelope carries redacted `error`, `status`, `errorSource`, optional request/response; route answers `200` for every query outcome; TestTab shows the error without falling back (§6.6, §8) — revision 10                                                                                             |
| 51  | Codex (P2, security, [5015093789](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015093789))                                   | The name/value rule masked only strings, so `{"name":"otp","value":123456}` kept the number                                                                                                                                                                                                                                                                                                                 | Name/value pairs mask string and number leaves of the sibling `value`; numeric vector (§6.4) — revision 11                                                                                                                                                                                            |
| 52  | Codex (P2, [5015126482](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015126482))                                             | Reusing the bounded preview walk for inferred data would drop rows beyond 1 MiB                                                                                                                                                                                                                                                                                                                             | Separate structure-preserving masking pass on the decoded tree, same rules, no truncation, depth 64 fail-closed; regression for rows beyond the preview budget (§6.5, SEC-INSP-12) — revision 12                                                                                                      |
| 53  | Copilot (HIGH security, [PR comment on 3ec9b54](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7946297460) item 1)             | A JSON error's scalar `message` can carry XML or a plain-text token to viewers                                                                                                                                                                                                                                                                                                                              | Identifier-only `error`/`code`/`status`; free-text fields only after a plain-prose check (no markup, `=`, `&`, URLs, words over 24 characters), else `(details hidden)` (§6.4, SEC-INSP-10) — revision 13                                                                                             |
| 54  | Copilot (HIGH security, same comment item 2)                                                                                                           | `Content-Type` parameters (`text/plain; access_token=…`) reach errors and the inspect header list                                                                                                                                                                                                                                                                                                           | Safe media-type rendering (`type/subtype` and a validated `charset` only, else `unknown`) and per-header format checks for every allow-listed header (§6.3, §6.4, SEC-INSP-04, SEC-INSP-10) — revision 13                                                                                             |
| 55  | Copilot (MEDIUM, same comment item 3)                                                                                                                  | Preview limits conflict with inferred-frame projection                                                                                                                                                                                                                                                                                                                                                      | Already fixed in revision 12 (row 52): separate structure-preserving pass, no truncation                                                                                                                                                                                                              |
| 56  | Copilot (security, on af7b27d), [5015168905](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015168905)                         | Name/value numeric credentials kept                                                                                                                                                                                                                                                                                                                                                                         | Already fixed in revision 11 (row 51)                                                                                                                                                                                                                                                                 |
| 57  | Copilot (on af7b27d), [5015168975](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015168975)                                   | Preview walk too small for row inference                                                                                                                                                                                                                                                                                                                                                                    | Already fixed in revision 12 (row 52)                                                                                                                                                                                                                                                                 |
| 58  | Copilot (on af7b27d), [5015169048](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015169048)                                   | Naming the inspect check in RFC 0013's cache bypass would make `QueryData` call authorization                                                                                                                                                                                                                                                                                                               | `QueryData` clears `inspect` for every caller before cache eligibility, no check; RFC 0013 drops the bypass; definition of done aligned (§6.7, §13) — revision 14                                                                                                                                     |
| 59  | Copilot (on af7b27d), [5015169122](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015169122)                                   | The round-trip fuzz property contradicts required masking of malformed structured strings                                                                                                                                                                                                                                                                                                                   | Round-trip only for inputs no rule applies to; required transformations have their own vectors (§10, SEC-INSP-05) — revision 14                                                                                                                                                                       |
| 60  | Copilot (HIGH security, [PR comment on 4046d04](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7946520894) item 1)             | Short issued tokens pass the identifier and plain-prose checks                                                                                                                                                                                                                                                                                                                                              | Reduced errors quote no upstream text: only identifiers from a fixed list of well-known error codes and a numeric status; free-text fields stated as `(message hidden)` (§6.4, SEC-INSP-10, D5) — revision 15                                                                                         |
| 61  | Copilot (HIGH security, same comment item 2)                                                                                                           | Arbitrary `charset` tokens can carry credentials                                                                                                                                                                                                                                                                                                                                                            | Media types and charsets emitted only from fixed lists, else `other` / dropped (§6.4) — revision 15                                                                                                                                                                                                   |
| 62  | Copilot (HIGH security, same comment item 3)                                                                                                           | Counter-suffix exception kept numbers under credential ancestry                                                                                                                                                                                                                                                                                                                                             | Credential ancestry (credential-like ancestor or name/value `value`) overrides the exception (§6.4) — revision 15                                                                                                                                                                                     |
| 63  | Copilot (MEDIUM security, same comment item 4)                                                                                                         | `X-Request-Id` and other allow-listed values unconstrained; `Content-Encoding`/`Content-Range` lacked checks                                                                                                                                                                                                                                                                                                | Opaque headers (`ETag`, `X-Request-Id`, `X-Correlation-Id`) removed from the value allow-list; every remaining header has a closed-format check (§6.3 table, SEC-INSP-04) — revision 15                                                                                                               |
| 64  | Copilot (P2 security, [5015244098](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015244098), on 4046d04)                      | URL masking applied only to strings that parse; `https://api.example/%ZZ?access_token=…` kept the token                                                                                                                                                                                                                                                                                                     | URL-looking strings that don't parse completely are masked whole; preview and inferred-frame vectors (§6.4, SEC-INSP-05, SEC-INSP-12) — revision 16                                                                                                                                                   |
| 65  | Copilot (P2, [5015244208](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015244208), on 4046d04)                               | `Content-Language` was rendered by the media-type rule and would reject `en-US`                                                                                                                                                                                                                                                                                                                             | Already fixed in revision 15 (row 63): `Content-Language` has its own BCP 47 tag-list check in the §6.3 table; vectors `en-US` and `en-US, fr` added to SEC-INSP-04                                                                                                                                   |
| 66  | Copilot (MEDIUM security, [PR comment on 732e97e](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7946696102) item 1)           | `X-Total-Count` and a valid `Traceparent` can carry an issued OTP or token                                                                                                                                                                                                                                                                                                                                  | Non-standard `X-Total-Count`, `X-RateLimit-*` and `Traceparent` removed from the value allow-list; only RFC-defined headers remain; R7 records the bounded residual for an upstream abusing a standard numeric header (§6.3, SEC-INSP-04) — revision 17; **owner or reviewer to agree on R7**         |
| 67  | Copilot (MEDIUM security, same comment item 2)                                                                                                         | Form values under neutral names (`data=%7B%22access_token%22…`) escaped masking                                                                                                                                                                                                                                                                                                                             | Decoded form values go through the JSON-string rules within the shared bounds, failing closed (§6.4, SEC-INSP-05) — revision 17                                                                                                                                                                       |
| 68  | Copilot (security), [5015327853](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015327853)                                     | A connection secret echoed in a header name (`X-Token-<secret>`) is emitted unchanged                                                                                                                                                                                                                                                                                                                       | Names classified by original name, displayed names redacted with short-secret withholding (§6.3, SEC-INSP-04) — revision 18                                                                                                                                                                           |
| 69  | Copilot (security), [5015327920](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015327920)                                     | Path-relative and fragment-only references that fail to parse escaped the fail-closed guard                                                                                                                                                                                                                                                                                                                 | Broader may-be-a-URL test; query and fragment must also parse, else masked whole (§6.4, SEC-INSP-05, SEC-INSP-12) — revision 18                                                                                                                                                                       |
| 70  | Copilot (security), [5015327991](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015327991)                                     | Transport and redirect errors (`Location` with an issued token) bypass the reduced form                                                                                                                                                                                                                                                                                                                     | Reduced errors render transport failures as a fixed class chosen from typed errors, with no URL or Go error text (§6.4, SEC-INSP-10) — revision 18                                                                                                                                                    |
| 71  | Copilot (security), [5015328065](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015328065)                                     | Stripping control characters after redaction can rejoin a split secret in the notice                                                                                                                                                                                                                                                                                                                        | Control characters stripped before redaction (§6.5, SEC-INSP-12) — revision 18                                                                                                                                                                                                                        |
| 72  | Codex (P2 security, [5015358600](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015358600))                                    | Neutral-named URL query values (`?data=%7B%22access_token%22…`) were kept without walking their decoded JSON                                                                                                                                                                                                                                                                                                | Decoded query and fragment values go through the shared string rules within the recursion bounds; inferred-column vector (§6.4, SEC-INSP-05, SEC-INSP-12) — revision 19                                                                                                                               |
| 73  | Copilot (HIGH security, [PR comment on 6314684](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7946893201) item 1)             | Neutral URL parameter values carrying encoded JSON with a token                                                                                                                                                                                                                                                                                                                                             | Already fixed in revision 19 (b8fe14d, row 72)                                                                                                                                                                                                                                                        |
| 74  | Copilot (MEDIUM security, same comment item 2)                                                                                                         | R7 understated: `Content-Language: en-abc12345` passes and can carry an alphanumeric credential                                                                                                                                                                                                                                                                                                             | `Content-Language` removed from the value allow-list; R7 restated (digits, dates, fixed-list tokens only); owner decision requested (§6.3, §7) — revision 20                                                                                                                                          |
| 75  | Copilot (MEDIUM security, same comment item 3)                                                                                                         | Upstream-issued tokens in header names are displayed                                                                                                                                                                                                                                                                                                                                                        | Header names emitted only from fixed lists; all other headers reduced to a count (`otherHeaders`) (§6.3, §6.6, SEC-INSP-04) — revision 20                                                                                                                                                             |
| 76  | Copilot (HIGH security, [PR comment on e9903f6](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7947052017) item 1)             | Credential-like key names (`access_token_<issued>`) printed in the dropped-columns notice and kept in nested inferred cells and previews                                                                                                                                                                                                                                                                    | Notice gives a count only; credential-like members of nested inferred cells dropped; previews show credential-like key names only from a fixed vocabulary, else `"***"` (§6.4, §6.5, SEC-INSP-05, SEC-INSP-12) — revision 21                                                                          |
| 77  | Copilot (MEDIUM security, same comment item 2)                                                                                                         | R7 understated: `Cache-Control` values uncapped, `Content-Range` holds three numbers                                                                                                                                                                                                                                                                                                                        | 15-digit cap on every number including composite headers; R7 restated with the exact per-response bound; owner decision requested (§6.3, §7) — revision 21                                                                                                                                            |
| 78  | Copilot (LOW, same comment item 3)                                                                                                                     | UI copy and e2e still described request IDs and masked other headers                                                                                                                                                                                                                                                                                                                                        | Copy and e2e aligned with `otherHeaders` (§8, §10) — revision 21                                                                                                                                                                                                                                      |
| 79  | Copilot (security, [5015471590](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015471590), on e9903f6)                         | Descendant keys under credential ancestry kept (`{"tokens":{"<issued>":{…}}}`)                                                                                                                                                                                                                                                                                                                              | A container under credential ancestry is replaced whole by `"***"`, keys included, in previews and inferred data (§6.4, SEC-INSP-05, SEC-INSP-12) — revision 22                                                                                                                                       |
| 80  | Copilot (security, [5015471690](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015471690), on e9903f6)                         | Dropped-key names in the notice                                                                                                                                                                                                                                                                                                                                                                             | Already fixed in revision 21 (row 76): the notice gives a count only                                                                                                                                                                                                                                  |
| 81  | Copilot (HIGH security, [PR comment on 51e598d](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7947229028) item 1)             | Credential-like name/value **labels** kept (`{"name":"access_token_<issued>"}`)                                                                                                                                                                                                                                                                                                                             | Labels shown only from the fixed vocabulary, else `"***"` (§6.4, SEC-INSP-05, SEC-INSP-12) — revision 23                                                                                                                                                                                              |
| 82  | Copilot (HIGH security, same comment item 2)                                                                                                           | Credential-like URL and form parameter **names** kept                                                                                                                                                                                                                                                                                                                                                       | Names shown only from the fixed vocabulary, else `***`, query, fragment and form alike (§6.4) — revision 23                                                                                                                                                                                           |
| 83  | Copilot (MEDIUM security, same comment item 3)                                                                                                         | `RateLimit`/`RateLimit-Policy` item and parameter counts unbounded, so R7's bound didn't follow                                                                                                                                                                                                                                                                                                             | One field line, at most 2 items, each parameter at most once and ≤ 15 digits (§6.3 table); R7's 8-number bound now holds — revision 23                                                                                                                                                                |
| 84  | Copilot (MEDIUM security, same comment item 4)                                                                                                         | R6 still open                                                                                                                                                                                                                                                                                                                                                                                               | Owner decision pending, unchanged                                                                                                                                                                                                                                                                     |
| 85  | Copilot (HIGH security, same comment item 5)                                                                                                           | R2 leaves neutral-named credentials visible in inferred frames                                                                                                                                                                                                                                                                                                                                              | `saml` added to the rule; `code` credential-like next to `state`/`redirect_uri`; residual restated for inferred frames; **owner decision requested** (§7 R2) — revision 23                                                                                                                            |
| 86  | Copilot (design, same comment)                                                                                                                         | §6.5 still promised `rows: "$.session"` yields an `id` column                                                                                                                                                                                                                                                                                                                                               | Fail-closed projection specified: no rows plus a fixed notice (§6.5) — revision 23                                                                                                                                                                                                                    |
| 87  | Copilot ([5015558887](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015558887), on 51e598d)                                   | No aggregate cap across `RateLimit` and `RateLimit-Policy`                                                                                                                                                                                                                                                                                                                                                  | At most 8 parameters across both, else both `***`; over-limit case in SEC-INSP-04 (§6.3) — revision 24                                                                                                                                                                                                |
| 88  | Copilot ([5015558952](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015558952), on 51e598d)                                   | Credential-like name/value labels kept                                                                                                                                                                                                                                                                                                                                                                      | Already fixed in revision 23 (row 81)                                                                                                                                                                                                                                                                 |
| 89  | Copilot ([5015559020](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015559020), on 51e598d)                                   | Row selection into a withheld container undefined                                                                                                                                                                                                                                                                                                                                                           | Already fixed in revision 23 (row 86): no rows plus a fixed notice                                                                                                                                                                                                                                    |
| 90  | Copilot (HIGH security, [PR comment on 686fa28](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7947414117) item 1)             | Normalising before the vocabulary check let `access_token_---` emit its original spelling                                                                                                                                                                                                                                                                                                                   | Matches emitted in canonical spelling only, for keys, labels and parameter names (§6.4) — revision 25                                                                                                                                                                                                 |
| 91  | Copilot (MEDIUM security, same comment item 2)                                                                                                         | Ordered or repeated list headers (`gzip, br, gzip`) form an unbounded channel outside R7                                                                                                                                                                                                                                                                                                                    | List-valued headers: one field line, no repeats, canonicalised (sorted, de-duplicated) and bounded; R7 updated (§6.3, §7) — revision 25                                                                                                                                                               |
| 92  | Copilot (security, [5015618832](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015618832))                                     | Bare parameter lists (`access_token=…&token_type=Bearer`) and URL path parameters (`;jsessionid=…`) escaped masking                                                                                                                                                                                                                                                                                         | Bare lists masked like form bodies; URLs with `;` or `=` in the path masked whole (§6.4, SEC-INSP-05, SEC-INSP-12) — revision 26                                                                                                                                                                      |
| 93  | Copilot (HIGH security, [PR comment on 102daa9](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7947515757) item 1)             | The OAuth `code`/`state` sibling rule was in R2 but not in §6.4 or the requirements                                                                                                                                                                                                                                                                                                                         | Rule specified in §6.4 with preview and inferred-frame vectors (SEC-INSP-05, SEC-INSP-12) — revision 27                                                                                                                                                                                               |
| 94  | Copilot (HIGH security, same comment item 2)                                                                                                           | Phase 1 alone, cut as a security release, would still expose issued credentials via errors and inferred frames                                                                                                                                                                                                                                                                                              | Phases 1 and 2 ship in the same release (§13, R6) — revision 27                                                                                                                                                                                                                                       |
| 95  | Copilot (same comment items 3–4)                                                                                                                       | R2, R6, R7 still open                                                                                                                                                                                                                                                                                                                                                                                       | Owner decisions pending, unchanged                                                                                                                                                                                                                                                                    |
| 96  | Copilot ([5015666435](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5015666435))                                               | SEC-INSP-04 still expected `X-Token-<secret>` to be shown redacted, contradicting the fixed-name rule                                                                                                                                                                                                                                                                                                       | Acceptance now expects it absent and counted in `otherHeaders` — revision 28                                                                                                                                                                                                                          |
| 97  | Copilot (HIGH security, [PR comment on 9018d5c](https://github.com/yesoreyeram/grafana-entire-app/pull/95#issuecomment-7947679793) item 1)             | The `code`/`state` sibling rule didn't cover URL, fragment, form or bare parameter sets                                                                                                                                                                                                                                                                                                                     | Rule applies to every decoded parameter set, duplicates included; vectors (§6.4, SEC-INSP-05, SEC-INSP-12) — revision 29                                                                                                                                                                              |
| 98  | Copilot (HIGH security, same comment item 2)                                                                                                           | R6 described only cached inspect details, not ordinary cached results with unmasked inferred credentials                                                                                                                                                                                                                                                                                                    | R6 and gate C1's test cover both kinds of entry (§7, §13, SEC-INSP-11); owner decision pending — revision 29                                                                                                                                                                                          |
| 99  | Copilot (security, [PR #95](https://github.com/yesoreyeram/grafana-entire-app/pull/95), summary of the review of 8e44e0e) and owner rule of 2026-12-23 | R2, R6 and R7 waited for the owner's acceptance                                                                                                                                                                                                                                                                                                                                                             | No residual risk is accepted on a credential path; each is closed (§7, §15 D11–D13) — revision 30                                                                                                                                                                                                     |
| 100 | RFC run (R2, rows 2, 85, 93, 98)                                                                                                                       | Inferred-column masking keeps drawing security findings and can't close R2 with a name-based rule                                                                                                                                                                                                                                                                                                           | §6.5 and SEC-INSP-12 cut into the `RFC backlog` epic (#70) as a security item; the follow-up starts from no inference in `QueryData` and amends RFCs 0001 and 0003 — revision 30                                                                                                                      |
| 101 | RFC run (R6, row 47)                                                                                                                                   | Pre-upgrade cache entries left to admins reading upgrade notes                                                                                                                                                                                                                                                                                                                                              | First-start clear through the app's service account, blocking admin banner fallback, gate C2 (§7 R6, §13, SEC-INSP-11) — revision 30                                                                                                                                                                  |
| 102 | RFC run (R7, rows 66, 74, 77, 83, 91)                                                                                                                  | Capped upstream numbers and dates in header values remained a bounded channel                                                                                                                                                                                                                                                                                                                               | Only fixed-vocabulary tokens emitted; number- and date-valued headers by name only; parsed values to the backlog (§6.3, SEC-INSP-04) — revision 30                                                                                                                                                    |
| 103 | Codex (P1 security, [5033253604](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5033253604))                                    | The banner fallback doesn't stop a Viewer replaying a pre-upgrade cache entry through `/api/ds/query` until an admin acts                                                                                                                                                                                                                                                                                   | Agreed: nothing the plugin does can block a Grafana cache hit. R6's clear, banner and gate C2 are cut into their own `RFC backlog` security item (#70), which must start from an enforced bypass; R6 is a pre-existing exposure this RFC doesn't create (§7, §13, §15 D12, SEC-INSP-11) — revision 31 |
| 104 | Codex (P2, [5033253625](https://github.com/yesoreyeram/grafana-entire-app/pull/95#discussion_r5033253625))                                             | The documented cache clean is global, not per datasource, and needs `datasources:*`                                                                                                                                                                                                                                                                                                                         | Recorded as evidence for the backlog item; the per-connection clear is gone from this RFC with the cut of row 103 — revision 31                                                                                                                                                                       |
| 105 | Copilot (MEDIUM, PR comment on 8c968d1, item 1)                                                                                                        | R6 was called closed and §1 said the query cache can't replay inspect details, though pre-upgrade entries stay replayable                                                                                                                                                                                                                                                                                   | R6 is described as deferred to its own backlog item, not closed; §1 qualified — revision 32                                                                                                                                                                                                           |
| 106 | Copilot (MEDIUM, same comment, item 2)                                                                                                                 | SEC-INSP-05 still required masking in inferred frames after the §6.5 cut                                                                                                                                                                                                                                                                                                                                    | Its acceptance vectors now cover previews only; inferred frames are the backlog follow-up's — revision 32                                                                                                                                                                                             |
