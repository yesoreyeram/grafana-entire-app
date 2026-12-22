# RFC 0014: Inspect access (upstream response details for registry editors only, credential-safe previews)

| Field          | Value                                                                                                                                                                                                               |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 1)                                                                                                                                                                                                  |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                   |
| Created        | 2026-12-22                                                                                                                                                                                                          |
| Area           | security, observability, http, ui                                                                                                                                                                                   |
| Requirements   | [security.md](../requirements/security.md) `SEC-INSP-01`…`SEC-INSP-09`, all `Proposed (RFC 0014)`; narrows OBS-FR-05 and UI-FR-13                                                                                   |
| Related        | OBS-FR-01, OBS-FR-02, OBS-FR-05, UI-FR-06, UI-FR-13, HTTP-FR-05, SEC-FR-09, SEC-FR-11, AUTH-NFR-01, AUTH-NFR-06; RFC 0001 (#61) T11, RFC 0004 (#69), RFC 0008 (#74), RFC 0010 (#79), RFC 0013 (#84) §6.4 and row 60 |
| Decision owner | Repository owner                                                                                                                                                                                                    |

## 1. Summary

Any user who can query an Entire connection can set `inspect: true` on a query
(`pkg/plugin/datasource.go:167-170`) and get back, in the frame's `meta.custom.response`, the upstream's
response headers and the first 2,048 characters of its **raw** body (`pkg/plugin/exchange.go:165-181`,
`maxSummaryBodyChars`). Values are redacted only against the connection's own secrets
(`pkg/plugin/redact.go:73-80`). Two things follow:

1. **Viewers see what the manifest deliberately didn't map.** A manifest author projects some fields of
   an API answer into a frame and leaves the rest out (emails, internal IDs, other tenants' rows in a
   shared answer). `inspect` hands every viewer the raw body anyway, so the frame mapping is not a
   data boundary today.
2. **Credentials the upstream issues are not redacted.** Redaction knows the secrets Entire _sent_; it
   can't know a session token, signed URL or refresh token the upstream _returns_ in a header such as
   `X-Subject-Token` or a JSON field such as `access_token`. Only `Set-Cookie`/`Set-Cookie2` and the
   request's credential header names are masked by name.

The flag exists for the manifest editor's Test tab (OBS-FR-05, UI-FR-13), whose job is debugging a frame
mapping against what the API returned: a **registry editor's** job. This RFC:

- limits inspect details to users who may run drafts (SEC-FR-09's predicate today; RFC 0004's
  `drafts:run` action once it lands), never alerting or requests without a user; everyone else still
  gets the query result, the redacted request summary, status, timing and size, plus an info notice;
- shows response-header **values** only for an allow-list of diagnostic headers, everything else as
  `***` by name, for editors too;
- masks JSON values under credential-like keys in every body preview (inspect previews and the
  200-character error snippets that every user already gets, HTTP-FR-05) before the text is cut;
- counts and logs inspect runs so an operator can see who is debugging what.

Expected value: the frame mapping becomes a real projection boundary for viewers, upstream-issued
credentials stop reaching browsers, and RFC 0013 (#84) row 60, which left "restricting inspect itself"
to the owner, gets a decision. Nothing a registry editor can debug today is lost except header values
outside the allow-list. We would know it worked when a Viewer's `/api/ds/query` with `inspect: true`
returns no `response.headers` or `response.body` (an end-to-end test), and when
`entire_inspect_total{outcome="withheld"}` shows the gate in use.

## 2. Glossary

- **Inspect details**: `meta.custom.response.headers` and `meta.custom.response.body`, today filled by
  `responseSummary.inspect` (`exchange.go:168`). The request summary (`meta.custom.request`,
  `executedQueryString`), status, `durationMs` and `bytes` are **not** inspect details: every caller gets
  them today and keeps getting them.
- **Inspector**: anyone for whom `access.CanInspect` (§6.1) returns true.
- **Body preview**: any quoted start of an upstream body: the inspect preview (`preview`,
  `exchange.go:146`) and the error snippet of a failed response (`maxErrorBodyChars`,
  `pkg/plugin/response.go:20-21,145`).
- **Credential-like key**: a JSON object key matching §6.4's rule.

## 3. Motivation

### 3.1 What happens today

- `queryModel.Inspect` is a plain query field (`datasource.go:167-170`), commented "Every query a user
  can run may set it; it only keeps other frames small". `query` calls `ex.response.inspect(...)` when it
  is set (`datasource.go:254-256`), with no access check. The draft flag right above it is checked
  (`datasource.go:215`, `access.CanUseDrafts`, `pkg/access/access.go:21-23`).
- The Test tab always sends `inspect: true` (`src/pages/manifest/TestTab.tsx:119`), and the Test tab is
  open to anyone who can open the manifest page: for non-editors it runs the published manifest
  (`ManifestPage.tsx:335`, `canTestDrafts={canEditManifests}`). Any user can also post the same body to
  `/api/ds/query` directly, or add `"inspect": true` to a panel's query JSON in Explore.
- `responseSummary.inspect` masks by name only `Set-Cookie`, `Set-Cookie2` and the request's credential
  header names (`exchange.go:161-181`); other headers and the body are redacted by value against
  `d.secrets()` and `d.sentCredentials()` (`redact.go:73-80`), which are what Entire sent.
- An error response's first 200 characters go into the error message of every failed query
  (`errorSnippet`, `response.go:144-145`, HTTP-FR-05), redacted the same way.

### 3.2 Why now

RFC 0013 (#84) had to special-case `inspect` so a viewer can't use it to bypass the cache, and left the
broader restriction open (its row 60). RFC 0010 (#79) adds pagination continuation values to inspect
previews and masks them; RFC 0001 (#61) adds per-step summaries. Each new feature that touches previews
is reasoning about a flag any viewer can set. Deciding who may inspect once, in one accessor, lets those
RFCs rely on it.

## 4. Goals and non-goals

Goals:

- G1. Inspect details only for inspectors, decided server side in one accessor, fail closed.
- G2. A non-inspector's query keeps working and says why the details are missing.
- G3. Upstream-issued credentials don't appear in any body preview or header value, for anyone.
- G4. Inspect runs are observable (metric and log field) without new cardinality or personal data.
- G5. The Test tab stays useful for everyone: table, request, status, timing and size.

Non-goals:

- Hiding the request summary from viewers. It is built from the manifest and the connection's
  non-secret settings, which viewers can already read through the datasource list in Grafana's boot
  data; secrets in it are masked by name and value today. A manifest that puts confidential non-secret
  values in a URL is a manifest problem, flagged in the docs (§10).
- Restricting the frame data itself; the manifest's mapping decides it.
- A new RBAC action: RFC 0004 (#69) keeps a closed set of six actions; this RFC reuses `drafts:run`.
- SQL inspect: SQL queries have no inspect details (`executedQueryString` only, `sql.go:159`). A future
  SQL preview must use `access.CanInspect` (SEC-INSP-01 says so).
- Content-aware PII detection in previews; §6.4 masks credential-like keys only.

## 5. Use cases

1. **Viewer on the Test tab.** Runs a published query: sees the table, the redacted request, `HTTP 200`,
   timing and size, and an info alert "Response headers and body are shown to registry editors". No
   raw body.
2. **Viewer crafting `/api/ds/query` with `inspect: true`.** Gets the same result as without the flag,
   plus an info notice on the frame; `entire_inspect_total{outcome="withheld"}` increments.
3. **Registry editor debugging a mapping.** Sees headers (allow-listed values, others `***`) and the body
   preview, with `access_token` values shown as `"***"`.
4. **Alert rule whose saved query has `inspect: true`.** Details never computed (no user, `FromAlert`);
   no notice either, so alert frames stay unchanged in shape apart from the absent fields.
5. **Anyone hitting a failing API whose error body echoes a session token.** The 200-character error
   snippet shows `"session":"***"`.

## 6. Proposal

### 6.1 One accessor

```go
// pkg/access/access.go
// CanInspect reports whether a request may receive inspect details (SEC-INSP-01).
// Same predicate as CanUseDrafts: a draft and a raw upstream answer are both
// unreviewed views that only registry editors may see, only interactively.
func CanInspect(user *backend.User, fromAlert bool) bool {
	return CanUseDrafts(user, fromAlert)
}
```

- `queryDraftAccess` (`pkg/plugin/drafts.go:27-29`) becomes `queryAccess` returning
  `requestAccess{drafts bool, inspect bool, fromAlert bool}`, computed once per `QueryData` call. This is
  the same widening RFC 0013 §6.4 item 3 proposes (`requestOrigin`); whichever RFC is built first adds
  the struct and the other reuses it (§6.6).
- When RFC 0004 lands, `CanUseDrafts` checks `drafts:run` and `CanInspect` follows automatically. A
  later decision to split them (a dedicated action) is an RFC 0004 amendment, not a change here.
- Datasource writers (`datasources:write` on the connection) are **not** inspectors: they can change
  connection fields but not the manifest's mapping, and the mapping is the boundary being protected.

### 6.2 Behaviour in `query`

```go
inspect := qm.Inspect && access.inspect
if qm.Inspect && !access.inspect && !access.fromAlert {
	meta.Notices = append(meta.Notices, data.Notice{Severity: data.NoticeSeverityInfo, Text: inspectWithheldNotice})
}
if inspect { ex.response.inspect(res, creds, d.redact) }
```

- `inspectWithheldNotice` = "Response headers and body are shown to registry editors only." A fixed
  string; no user or role name in it.
- `meta.custom.inspect` is set to `"shown"` or `"withheld"` when the flag was sent, so the Test tab can
  render the right state without parsing notice text. Absent when the flag wasn't sent.
- The query is **not** refused (unlike a draft, `draftRefused`, `drafts.go:64-66`): nothing is disclosed
  by running it without details, and refusing would break the Test tab for viewers and any saved panel
  that carries the flag. Decided in §15 D2.
- `responseSummary.inspect` stays the only writer of `Headers`/`Body`; a unit test asserts that with
  `access.inspect == false` the JSON of `meta.custom.response` has neither key whatever the query sent.
- RFC 0010 (#79) page loops pass `inspect` (already a parameter of `fetchPages`) as the **gated** value.

### 6.3 Header values: allow-list

For inspectors, `summaryHeaders` on the **response** (not the request) shows a header's value only when
its canonical name is on a fixed allow-list; every other header is listed by name with value `***`.

Allow-list (values still go through `redact`):

`Accept-Ranges`, `Age`, `Cache-Control`, `Content-Encoding`, `Content-Language`, `Content-Length`,
`Content-Range`, `Content-Type`, `Date`, `ETag`, `Expires`, `Last-Modified`, `Link` (continuation values
masked per RFC 0010), `Retry-After`, `Vary`, `RateLimit`, `RateLimit-Limit`, `RateLimit-Policy`,
`RateLimit-Remaining`, `RateLimit-Reset`, `X-RateLimit-Limit`, `X-RateLimit-Remaining`,
`X-RateLimit-Reset`, `X-Total-Count`, `X-Request-Id`, `X-Correlation-Id`, `Traceparent`.

- `Location` is not on it (a signed redirect URL is a credential); `Server`, `Via` and `X-Powered-By`
  aren't either (infrastructure fingerprinting is not needed to debug a mapping).
- `Set-Cookie`, `Set-Cookie2` and request credential names stay masked whatever the list says (the
  existing rule is kept, so a list edit can't unmask them; a test pins it).
- The list is a Go constant with a test; extending it is a code change reviewed like any other. No admin
  or manifest setting: a manifest author is exactly who must not be able to widen it for viewers, and an
  admin setting adds a surface for little gain (§11 alternative 3).

### 6.4 Credential-like keys in body previews

Every body preview (inspect previews and error snippets) masks JSON string, number and boolean values,
and whole arrays and objects, under a credential-like key, **before** `redactThenCut` cuts it:

- A key is credential-like when, lowercased with `-` and `_` removed, it **contains** one of `token`,
  `secret`, `password`, `passwd`, `apikey`, `authorization`, `cookie`, `session`, `privatekey`,
  `credential`, `signature`, or **equals** `key`, `sig`, `jwt`, `bearer`. So `access_token`,
  `refreshToken`, `client-secret`, `X-Api-Key` and `sessionId` match; `SAMLResponse` doesn't (a known
  gap, §7 R2).
- Masking is structural: `{"access_token":"abc"}` → `{"access_token":"***"}`; `{"token":{"v":"a"}}` →
  `{"token":"***"}`. Key names are kept so the editor can still map the field.
- **How:** a streaming `encoding/json` `Decoder.Token()` walk over the body bytes already held
  (`res.raw`, bounded by the connection's response limit), re-emitting tokens with masking, stopping
  once the output has `maxSummaryBodyChars + secretMarginBytes` runes (so the walk is bounded by the
  preview, not the body). Value redaction (`redact`) then runs on that output, then the cut.
- **Not JSON:** when the `Content-Type` is not JSON and the first non-space byte is not `{` or `[`, the
  preview is redacted by value as today (HTML error pages, plain text). When the body looks like JSON but
  the walk fails at byte _p_, the preview contains only the masked output up to the last complete token
  before _p_, followed by `…`; the raw remainder is **never** quoted (fail closed), and the summary gets
  `bodyTruncatedReason: "invalid_json"`.
- Error snippets (200 characters, HTTP-FR-05) use the same function, so every user's error messages get
  the masking. This is the one change that reaches non-inspectors, and it only removes values.

### 6.5 Interfaces

```go
// pkg/plugin/exchange.go
var inspectHeaderAllow = map[string]bool{ /* §6.3, canonical names */ }

func (s *responseSummary) inspect(res upstreamResponse, creds credentials, redact redactFunc) // headers: allow-list
func previewBody(b []byte, contentType string, maxChars int, redact redactFunc) (text string, cut bool, reason string)

// pkg/plugin/drafts.go (renamed access.go in the plugin package)
type requestAccess struct{ drafts, inspect, fromAlert bool }
func queryAccess(req *backend.QueryDataRequest) requestAccess
```

```ts
// src/shared/permissions.ts
canInspect: boolean; // same check as canEditManifests today; drafts:run under RFC 0004
```

`ResponseSummary` in `RequestDetails.tsx` gains `inspect?: 'shown' | 'withheld'` (read from
`meta.custom.inspect`) and `bodyTruncatedReason?: 'invalid_json'`.

### 6.6 Interaction with other RFCs

- **RFC 0013 (#84):** its §6.4 item 2 uses `drafts.allowed` as "registry editor" for the inspect bypass.
  With this RFC, a non-inspector's `inspect` is cleared before the cache sees it, so the cache's own
  sanitisation becomes defence in depth; RFC 0013 should name `access.CanInspect` instead of
  `drafts.allowed` (cross-reference comment on #84).
- **RFC 0010 (#79):** inspected page previews pass through §6.4 masking; `fetchPages` gets the gated
  flag.
- **RFC 0001 (#61):** per-step summaries are inspect details and are gated the same way (its T11).
- **RFC 0004 (#69):** no new action; `drafts:run` description gains "and see upstream response details
  (RFC 0014)" when both are accepted.
- **RFC 0008 (#74):** token endpoint responses are never previewed today; if that changes, §6.4 masks
  `access_token`.

## 7. Security considerations

Threat model: the attacker is an authenticated Grafana user with Viewer (or Editor without registry
rights) who can query a connection, or anyone who sees a browser with an editor's Test tab open. Assets:
response fields the manifest didn't map, upstream-issued credentials, infrastructure details in headers.

| #   | Threat                                                                                    | Mitigation                                                                                                                   | Requirement              |
| --- | ----------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- | ------------------------ |
| T1  | Viewer sets `inspect` via `/api/ds/query`, Explore or panel JSON to read unmapped fields. | Server-side `CanInspect`; details never computed for non-inspectors; e2e test as Viewer.                                     | SEC-INSP-01, SEC-INSP-02 |
| T2  | Saved panel or public dashboard carries `inspect: true`.                                  | The gate uses the requesting user (public dashboards and alerting have no Admin user); alerting never inspects.              | SEC-INSP-01              |
| T3  | Upstream returns a session token in a custom response header.                             | Header values shown only for the allow-list; `Set-Cookie` and credential names masked regardless.                            | SEC-INSP-04              |
| T4  | Upstream returns a token in a JSON body (`access_token`, `sessionId`).                    | Structural masking of credential-like keys before the cut, in inspect previews and error snippets.                           | SEC-INSP-05, SEC-INSP-06 |
| T5  | Malformed JSON makes the masking walk skip a value and quote it raw.                      | Walk failure stops the preview at the last complete token; remainder never quoted.                                           | SEC-INSP-05              |
| T6  | Large or deeply nested body makes the walk expensive (DoS).                               | Walk bounded by output size; body already bounded by the response limit; nesting depth cap 64, beyond it the preview stops.  | SEC-INSP-05              |
| T7  | `FromAlert` forged to suppress the notice or details.                                     | Forging `FromAlert` only removes capabilities (no drafts, no inspect); nothing is gained.                                    | SEC-INSP-01              |
| T8  | Inspect details enter a shared cache entry (RFC 0013).                                    | Non-inspector flag cleared before the cache; RFC 0013's own sanitisation kept.                                               | SEC-INSP-02              |
| T9  | Frontend hides the panel but the backend still sends details (UI-only gate).              | The backend is the gate; the frontend only decides whether to ask and how to render; an RTL test and a Go test each.         | SEC-INSP-02, SEC-INSP-07 |
| T10 | Logging inspect runs leaks who looked at what into logs readable by others.               | Log field `inspect` (`shown`/`withheld`) only; no user identity in the plugin's log line (Grafana's own request log has it). | SEC-INSP-08              |

Residual risks (accepted only as stated, not as deferrals of a finding):

- R1. Registry editors still see unmapped fields. That is the feature: they author the mapping.
- R2. The key rule misses credentials under neutral names (`SAMLResponse`, `code`, `data`). Value
  redaction still covers Entire's own secrets; editors see these values. Extending the rule is a code
  change with a test.
- R3. Error snippets for non-JSON bodies are redacted by value only, as today.

Nothing here weakens an existing control: `Set-Cookie` and credential-name masking, value redaction,
`redactThenCut` and the short-secret withholding (AUTH-NFR-06) all stay and run after the new steps.

## 8. UX

- **Test tab (non-inspector):** `TestTab` sends `inspect: canInspect`. When the frame says
  `inspect: "withheld"` (only if an old client asked), or `canInspect` is false, the response section
  shows status, timing and size, and an `Alert` with `severity="info"` and title "Response details are
  shown to registry editors", body "Ask a registry editor to inspect the raw response, or check the
  table and request above." No disabled button, no role name.
- **Test tab (inspector):** headers render as today; a masked value shows `***` with a `Tooltip`
  "Hidden: only diagnostic headers are shown" (masked credential headers keep their current rendering).
  A preview cut for invalid JSON shows a `Badge` "Preview stopped: body is not valid JSON".
- **Explore / query inspector:** the info notice appears in the panel's notice icon, as Grafana renders
  frame notices; nothing else changes.
- Components: `Alert`, `Tooltip`, `Badge`, `Collapse` from `@grafana/ui`, as `RequestDetails.tsx` uses
  today. No new selects.

## 9. Observability

- Metric `entire_inspect_total{outcome}` with `outcome` ∈ `shown`, `withheld` (bounded; no manifest or
  user label, OBS-NFR-01). `alert`-origin requests that carry the flag count as `withheld`.
- The query log line (`pkg/plugin/querylog.go:101-112`) gains `inspect` = `shown`/`withheld`, absent
  when the flag wasn't sent. Level unchanged (`debug` on success).
- Counter `entire_preview_masked_total{kind}` with `kind` ∈ `key`, `invalid_json`: how often §6.4
  changed a preview, so an operator sees whether upstreams return credentials.

## 10. Testing and docs

- **Go unit:** `CanInspect` truth table (nil user, Viewer, Editor, Admin, `FromAlert`); `query` with
  each combination asserts presence/absence of `headers`/`body` in the marshalled `meta.custom`, the
  notice and `custom.inspect`; header allow-list (every listed name shown, `Location`, `Server`,
  `X-Subject-Token` masked, `Set-Cookie` masked even if someone adds it to the list — a test mutates a
  copy); `previewBody` vectors: nested keys, arrays under `tokens`, key case and separator variants,
  credential value straddling the 2,048 cut, invalid JSON mid-value, depth 65, non-JSON HTML.
- **Fuzz:** `FuzzPreviewBody` (SEC-NFR-05): for any input and a planted credential-like key with a
  random value, the value never appears in the output.
- **Error snippets:** a failing upstream returning `{"error":"x","session":"s3cr3tvalue"}` produces an
  error message without `s3cr3tvalue`.
- **RTL:** `TestTab` sends `inspect: false` without `canInspect`, renders the info alert; with it,
  renders masked header tooltips and the invalid-JSON badge.
- **E2E (Playwright, `run-e2e` skill):** as Viewer, POST `/api/ds/query` with `inspect: true` against
  the mock API; assert no `response.headers`/`response.body`; as Admin, assert present and
  `access_token` masked.
- **Docs:** README's Test tab section states who sees response details and the header allow-list;
  `docs/security/` gets a short "What viewers can see" page (request summary yes, raw response no) with
  the advice not to put confidential non-secret values in URLs; CHANGELOG notes the behaviour change.

## 11. Alternatives

1. **Refuse the query (403) when a non-inspector sets `inspect`.** Equally safe, but breaks the Test tab
   and any saved query that carries the flag, for no disclosure benefit. Rejected (D2).
2. **Leave inspect open, rely on redaction.** Doesn't address unmapped fields at all. Rejected.
3. **Admin- or manifest-configurable header allow-list.** A manifest setting would let one author unmask
   upstream tokens on every other editor's screen; an admin setting adds a settings surface for marginal
   value. Rejected for now; revisit if editors report missing headers.
4. **Datasource writers as inspectors.** More debugging reach, but a datasource writer is not trusted
   with the mapping boundary. Rejected (D3).
5. **A dedicated `responses:inspect` RBAC action.** Finer grain, but RFC 0004 keeps a closed set and no
   use case needs inspect without draft runs. Deferred to an RFC 0004 amendment if one appears.

## 12. Pros and cons

Pros: closes a viewer data-exposure path with a one-line server gate; stops upstream-issued credentials
reaching browsers; one accessor other RFCs can rely on; small code change.

Cons: viewers lose raw-response debugging they have today (behaviour change, documented); editors lose
values of non-allow-listed headers; the JSON walk adds CPU on inspect and error paths (bounded by the
preview size).

## 13. Rollout

No feature flag: it is a security fix and both halves only remove output.

- **Phase 1 — gate** (SEC-INSP-01, 02, 03, 07, 08, 09): `CanInspect`, `requestAccess`, notice and
  `custom.inspect`, Test tab `canInspect`, metric and log field, Viewer e2e, docs and CHANGELOG.
- **Phase 2 — safe previews** (SEC-INSP-04, 05, 06): header allow-list, `previewBody` with fuzz target,
  error snippets through it, `entire_preview_masked_total`.
- **Phase 3 — RBAC** (with RFC 0004 phase 1): `CanUseDrafts` on `drafts:run` makes `CanInspect` follow;
  `permissions.ts` `canInspect` reads the same action; the RFC 0004 action description updated.

Definition of done: every SEC-INSP requirement `Done` with its acceptance test; the Viewer e2e passes on
the minimum and latest supported Grafana in CI; README and security docs updated; RFC 0013's text names
`CanInspect`.

## 14. Dependencies

- None for phases 1–2 (code on `mvp`). Phase 3 needs RFC 0004 (#69) accepted and built.
- Coordinates with RFC 0013 (#84) on `requestAccess`/`requestOrigin` (whichever ships first defines it).

## 15. Decisions on the open questions

| #   | Question                                                    | Decision (stricter on security)                                                                                    |
| --- | ----------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| D1  | Who may inspect?                                            | Exactly who may run drafts: registry editors, interactively, never alerting or user-less requests.                 |
| D2  | Refuse or degrade for non-inspectors?                       | Degrade with an info notice; no disclosure either way, and degrading keeps the Test tab and saved queries working. |
| D3  | Datasource writers?                                         | No.                                                                                                                |
| D4  | Header values for editors: deny-list or allow-list?         | Allow-list; unknown headers are masked by default.                                                                 |
| D5  | Mask credential-like keys in error snippets for every user? | Yes; it only removes values.                                                                                       |
| D6  | Configurable allow-list?                                    | No (alternative 3).                                                                                                |
| D7  | Record who inspected in the plugin log?                     | No; Grafana's request log already has the user; the plugin logs only the outcome.                                  |

## 16. Review log

| #   | Reviewer | Finding | Resolution |
| --- | -------- | ------- | ---------- |
