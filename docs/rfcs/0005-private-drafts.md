# RFC 0005: Private drafts — unpublished manifests out of the org-readable app settings

| Field          | Value                                                                                                                                   |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 1)                                                                                                                      |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                       |
| Created        | 2026-12-20                                                                                                                              |
| Area           | security, registry, ui                                                                                                                  |
| Requirements   | [registry.md](../requirements/registry.md) `REG-FR-12`…`REG-FR-16`, `REG-NFR-07`…`REG-NFR-09`, all `Proposed (RFC 0005)`                |
| Related        | SEC-FR-09, REG-FR-02, REG-FR-03, REG-FR-07, REG-FR-08, REG-FR-10, REG-FR-11, REG-NFR-01, AUD-FR-02; RFC 0004 (#69) §1, §6.4, decision 6 |
| Backlog item   | `RFC backlog` epic (#70): "Drafts out of `jsonData`"                                                                                    |
| Decision owner | Repository owner                                                                                                                        |

## 1. Summary

Unpublished drafts are stored today inside the registry document in the app's plugin settings
(`jsonData.registry.manifests[name].draft`, `src/shared/registry.ts`), and the browser reads that whole
document from `GET /api/plugins/yesoreyeram-entire-app/settings`. Every user who can open the app can
therefore read every draft, including manifests that were never published, even though SEC-FR-09
promises that "only registry editors can run or **read** unpublished drafts". The datasource enforces
that promise for its own `manifest?draft=true` endpoint (`pkg/plugin/drafts.go`), but the settings API
bypasses it.

This RFC moves drafts out of `jsonData` into **one encrypted value in the app's `secureJsonData`**
(`registryDrafts`), which Grafana encrypts at rest and never returns to a browser (only
`secureJsonFields.registryDrafts: true`). Only the app backend can decrypt it, from
`PluginContext.AppInstanceSettings.DecryptedSecureJSONData`. Drafts are then read through two new app
endpoints gated by the same rule as draft runs, and the datasource reads the draft it is asked to run
from the app over its managed service account, holding a dedicated `drafts:read` action.

After the change, a user without draft access sees only published manifests: no draft content, no draft
badge and no names of manifests that were never published. Published definitions and history stay in
`jsonData`, readable as today (REG-NFR-04).

## 2. Glossary

- **Draft** — a manifest saved but not published (REG-FR-02): content plus `updatedAt`/`updatedBy`.
- **Published document** — `jsonData.registry`: `current` and `history` of published entries, plus their
  `etag`s. Readable by everyone who can read the app's settings.
- **Drafts envelope** — the value of `secureJsonData.registryDrafts`: a versioned, gzip-compressed,
  base64-encoded JSON object holding every draft (§6.1).
- **Draft reader** — a user allowed to see drafts. Today: an org admin (`access.CanUseDrafts`). After RFC
  0004: a holder of `drafts:write`, `drafts:run` or `manifests:publish` on the app (§6.3).
- **Sequence (`seq`)** — a counter in the envelope, mirrored in the published document as `draftsSeq`,
  that detects a stale decrypted copy (§6.4).

## 3. Motivation

- **A P0 requirement is not true at the storage layer.** SEC-FR-09 is marked `Done (#60)`, but the
  draft content and metadata are in the settings document every app user can read. RFC 0004's security
  review found this (finding 3, review log row 4) and recorded it as decision 6 and a backlog item.
- **Drafts carry design intent that isn't reviewed yet.** A draft can name a new internal host, a new
  SQL statement or a new query against a production database before anyone has reviewed it. Readers who
  can't run it can still learn from it: hosts, paths, table names, header names, which systems a team is
  wiring up next. Never-published manifests reveal integration plans outright.
- **The rest of Grafana treats unpublished work as private.** A dashboard's unsaved changes are local;
  an alert rule draft is not shown to viewers. Authors expect the same.
- **The fix is cheap now and gets harder later.** Every RFC that adds draft features (RFC 0004's
  publish-by-`etag`, a two-person publish rule, per-manifest ownership) would otherwise build on a
  storage layout that leaks.

**Expected value.** Who: every org running Entire with non-admin users (viewers and editors who open
the app), and the security reviewers who assess it. How: unpublished work is confidential by default,
SEC-FR-09 becomes true end to end, and the storage split is ready for the per-manifest ownership and
two-person publish items in the backlog. How we'd know: an e2e test signed in as a `Viewer` and as an
`Editor` reads `GET /api/plugins/yesoreyeram-entire-app/settings` and finds no draft content, no draft
metadata and no never-published names (REG-FR-12), and the browser UI shows only published manifests to
them; draft readers see exactly what they see today.

## 4. Goals and non-goals

**Goals**

- G1. No draft content, draft metadata or never-published manifest name is returned by any API a
  non-reader can call (settings API, app resources, datasource resources).
- G2. Draft readers and draft runs behave as today: same editor, same Test tab, same `etag` conflicts.
- G3. No new race class: a draft write is one settings write, as today, and is detected as stale with
  the same `etag` and a stale-copy check (§6.4).
- G4. Existing drafts move automatically and exactly once, with an audit line; nothing is lost on
  upgrade, provisioning restarts or a downgrade.
- G5. Least privilege for the datasource: it can read one draft at a time through the app, and only
  after it has decided the end user may run drafts.

**Non-goals**

- Hiding **published** manifests or history from users who can open the app (REG-NFR-04 keeps them
  readable; per-manifest read scopes belong to the per-manifest ownership backlog item).
- Moving the registry to an App Platform store (REG-FR-10). This RFC puts drafts behind a `DraftStore`
  interface so that move can take drafts along without UI changes (§6.2).
- Protecting drafts from org admins or from holders of `plugins:write` on the app: they can already
  rewrite the app's settings, including `secureJsonData` (RFC 0004 T6). This RFC does not widen what they
  can do.
- Encrypting drafts with a plugin-managed key. Grafana's secrets service (envelope encryption, KMS on
  Enterprise) is the better key manager (alternative 3).

## 5. Use cases

1. **Viewer opens the app.** Sees the published manifests and their history; no "Draft saved" badges,
   no never-published entries. `GET .../settings` returns no draft (G1).
2. **Author edits a published manifest.** Same editor, same Save draft; the editor loads the draft from
   `GET manifests/{name}/draft`. Another author saving at the same time gets the conflict they get today.
3. **Author creates a new manifest and tests it.** It exists only in the envelope until published; the
   Test tab runs it against a connection. The datasource fetches the draft from the app for that run.
4. **Publisher reviews a draft** (RFC 0004 roles). They hold `manifests:publish`, so they are a draft
   reader and see the draft they promote.
5. **Upgrade.** An org with five pending drafts upgrades; the first app request migrates them; the audit
   log has one `migrate-drafts` line with the count; the settings document no longer contains them.
6. **Grafana restart with provisioning.** `provisioning/plugins/app.yaml` re-applies `jsonData` (the
   known REG-FR-11 limit); drafts in the envelope survive and are matched back (§6.4).

## 6. Proposal

### 6.1 Storage layout

**Published document** (`jsonData.registry`, readable as today):

```json
{
  "format": 2,
  "draftsSeq": 41,
  "manifests": {
    "orders": { "name": "orders", "etag": "e-7f3…", "current": { "revision": 3, "…": "…" }, "history": [] }
  }
}
```

- `format: 2` marks the new layout. Entries carry no `draft` field, and an entry exists only once it has
  been published at least once.
- `draftsSeq` mirrors the envelope's `seq` (§6.4). It reveals only how many draft writes happened.

**Drafts envelope** (`secureJsonData.registryDrafts`, never returned to a browser): base64 of gzip of

```json
{
  "v": 1,
  "seq": 41,
  "drafts": {
    "orders": { "etag": "e-7f3…", "manifest": { "…": "…" }, "updatedAt": "2026-12-20T20:01:00Z", "updatedBy": "alice" },
    "payments-new": { "etag": "e-19a…", "manifest": { "…": "…" }, "updatedAt": "…", "updatedBy": "bob" }
  }
}
```

- **One `etag` per manifest, wherever it lives.** For a published manifest the entry `etag` in the
  published document is authoritative and the draft record repeats it; every write (draft save, discard,
  publish, delete) sets a new `etag` on both. A never-published manifest's `etag` lives only in its draft
  record. REG-FR-07 checks are unchanged from the client's point of view.
- **One key, not one key per draft.** Key names appear in `secureJsonFields`, which the browser does
  receive; per-draft keys would leak never-published names. One key also keeps a draft write a single
  value change.
- **Bounded size.** Each draft is still bounded by `manifest.MaxBytes` (256 KiB,
  `pkg/manifest/format_rules.go`). The encoded envelope is bounded by `draftsBudget`, set in phase 0 to at
  most a quarter of the smallest `plugin_setting.secure_json_data` capacity measured across SQLite,
  MySQL and PostgreSQL, and never above 1 MiB. A write that would exceed it is refused with `413`
  `draft_budget`, nothing saved (REG-NFR-07). gzip typically shrinks manifests 5–10× (measured in phase 0).
- **Version field.** An envelope with an unknown `v` is not rewritten: writes are refused with `503`
  `unavailable` ("Drafts were saved by a newer version of Entire.") so a downgrade-then-upgrade or a
  mixed-version cluster never truncates newer data.

### 6.2 `DraftStore` in the app backend (`pkg/registry`)

`Service.update` (`pkg/registry/service.go`) today reads the whole settings document over the HTTP API
(`GrafanaAPI.LoadSettings`), mutates it and saves it with `SaveSettings` (`pkg/registry/grafana.go`).
It gains a draft side:

```go
// DraftStore reads and writes the drafts envelope. The settings-backed
// implementation reads from the request's decrypted app settings and writes
// together with the published document in one settings POST.
type DraftStore interface {
	Load(ctx context.Context, pc backend.PluginContext) (*Envelope, error)
}

type Settings struct {
	Enabled        bool                       `json:"enabled"`
	Pinned         bool                       `json:"pinned"`
	JSONData       map[string]json.RawMessage `json:"jsonData"`
	SecureJSONData map[string]string          `json:"secureJsonData,omitempty"`
}
```

- **Read.** The envelope comes from `req.PluginContext.AppInstanceSettings.DecryptedSecureJSONData`
  (the HTTP settings API never returns it). The app keeps no copy between requests.
- **Write.** One `POST .../settings` carries `jsonData` (the published document with the new
  `draftsSeq`) **and** `secureJsonData.registryDrafts` (the new envelope). Grafana stores both in the
  same `plugin_setting` row, so they change together. `Pinned` is now sent from what was read: today
  `SaveSettings` omits it (`pkg/registry/grafana.go`), and phase 0 checks whether that resets a pinned app.
- **Writes keep today's process-local mutex** and `etag` check. The cross-replica lost update RFC 0004
  §6.7 describes is unchanged, not widened: the envelope is written in the same request as the published
  document, so a stale writer is detected by §6.4 before it writes.
- **REG-FR-10.** The App Platform store implements `DraftStore` as a separate, access-controlled
  resource; nothing above this interface changes.

### 6.3 Who reads drafts

The rule is one function in `pkg/access`, shared by the app and the datasource:

| Phase                   | Draft reader (users)                                                       | Datasource service account           |
| ----------------------- | -------------------------------------------------------------------------- | ------------------------------------ |
| Before RFC 0004 phase 1 | `access.CanUseDrafts` (org admin, interactive, not from alerting)          | `yesoreyeram-entire-app.drafts:read` |
| After RFC 0004 phase 1  | holds `drafts:write`, `drafts:run` or `manifests:publish` (uncached check) | `yesoreyeram-entire-app.drafts:read` |

- **`drafts:read` is a new plugin action** declared in `src/plugin.json` `roles` but **granted to no
  basic role**: it exists only so the datasource's managed service account can hold it through
  `src/datasource/plugin.json` `iam.permissions`. Users never need it.
- **The service-account check is an RBAC check, never a login match.** The app verifies the caller's
  ID token and asks Grafana's authorization API whether it holds `drafts:read` on the app (the RFC 0004
  checker, `authz.NewEnforcementClient`). A service account named like the datasource's gets nothing.
  This makes the datasource path depend on that checker (§13): **phase 1 does not ship before it**.
- **Every refusal is fail-closed** (no token, unreachable authz API, unknown answer → `403`/`503`, never a
  fallback), matching RFC 0004 T2.

### 6.4 Stale copies and resets

The decrypted envelope comes with the request; the published document comes from the HTTP API. They can
disagree in two ways, and the `seq` mirror tells which:

| Observed                                          | Meaning                                                                      | Behaviour                                                                                                                                     |
| ------------------------------------------------- | ---------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `envelope.seq == draftsSeq`                       | consistent                                                                   | proceed                                                                                                                                       |
| `envelope.seq < draftsSeq`                        | this request's decrypted copy is older than the last write (another replica) | **writes refused** with `503` `unavailable` ("Drafts are being updated. Try again in a moment."); reads served with `stale: true` for readers |
| `envelope.seq > draftsSeq` or `draftsSeq` missing | `jsonData` was replaced without the envelope (provisioning, a direct write)  | envelope wins; the next write rewrites `draftsSeq`; a warning log `drafts_seq_reset`                                                          |

- **Writes never write back an older envelope**, so a stale replica cannot drop another author's draft
  (G3). A refused write saves nothing and the UI retries once after 2 s before showing the message.
- **Orphans.** A draft record whose manifest has a published entry with a different `etag` (a direct
  settings write changed `jsonData`) is shown to readers as "conflicting: reload the published version or
  keep the draft", never silently promoted. A publish of it needs a fresh draft save (RFC 0004 publish-by-`etag`).

### 6.5 App endpoints (`pkg/app/app.go`)

| Route                              | Who                                | Returns                                                                                                    |
| ---------------------------------- | ---------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| `GET drafts`                       | draft reader                       | `{stale, drafts: [{name, etag, updatedAt, updatedBy, published}]}`, no content                             |
| `GET manifests/{name}/draft`       | draft reader, or the datasource SA | `{etag, manifest, updatedAt, updatedBy}`; `404` `no_draft`                                                 |
| existing `POST manifests/{name}/…` | unchanged (RFC 0004 rules)         | the published document plus `drafts` metadata (the writer is always a reader); never other drafts' content |

- Non-readers get `403` with "Only users who can change manifests can see unpublished drafts." — the
  page doesn't call these routes for them (§8), so this is for API clients.
- `{name}` is validated with `NameFromSettings` rules before any lookup; the `404` is returned only to
  readers, so names can't be probed.
- Responses carry `Cache-Control: no-store`.

### 6.6 Datasource (`pkg/plugin/registry.go`, `pkg/plugin/drafts.go`)

- `Resolve(ctx, name, draft=true)` no longer reads `entry.Draft` from the settings document. After
  `queryDraftAccess`/`resourceDraftAccess` (SEC-FR-09, unchanged and checked **first**), it calls
  `GET /api/plugins/yesoreyeram-entire-app/resources/manifests/{name}/draft` with its service account
  token (the same client and 8 MiB response bound as `GrafanaAPI.do`).
- Drafts are **never cached**, as today ("drafts never come from a stale copy", registry.md). The
  `manifest?draft=true` resource keeps its check and now returns what the app returned.
- On a `format` < 2 document (not migrated yet), the datasource keeps reading the inline draft, so a
  partial upgrade keeps draft runs working; once `format: 2` is seen, inline drafts are ignored.
- **Service account permissions:** the datasource gains `yesoreyeram-entire-app.drafts:read` on
  `plugins:id:yesoreyeram-entire-app`. It no longer needs drafts from the settings document, which
  strengthens RFC 0004 SEC-FR-16's case for dropping its `plugins:write`.

### 6.7 Migration

- **Trigger.** Any app resource request (the UI calls `GET drafts` on every registry page load) checks
  `format`. If it is below 2, the app, under its write lock and as its service account, moves every
  `draft` into the envelope (keeping `etag`, `updatedAt`, `updatedBy`), removes never-published entries
  from the published document, sets `format: 2` and `draftsSeq`, and saves in **one** POST. The caller's
  own authorization then applies to the response.
- **Exactly once.** A concurrent migration on another replica is detected by `etag`/`format` re-read
  inside the lock; the loser re-reads and proceeds without writing.
- **Audit.** `action=migrate-drafts count=N` (AUD-FR-04 format, no names or content).
- **Drafts that reappear in `jsonData`** after migration (a direct settings write or a provisioning file
  carrying old-format data) are **ignored**, never run or merged, and removed by the next write; a
  warning log `inline_draft_ignored` names the manifest.
- **Downgrade.** Older versions read only `jsonData`, so pending drafts are invisible to them but kept;
  upgrading again shows them. The README says to publish or export drafts before a downgrade.

### 6.8 Frontend (`src/shared/registry.ts`, pages)

- `loadRegistry()` keeps reading the published document from settings and, **only for draft readers**,
  merges `GET drafts` metadata (list page) or `GET manifests/{name}/draft` (editor). `normalize` drops
  any inline `draft` when `format >= 2`.
- `Permissions` gains `canReadDrafts` (same rule as §6.3, from `hasPermission` after RFC 0004; org admin
  before).
- `ManifestsPage` shows never-published manifests and "Draft saved …" only to readers; non-readers see
  published entries only, with no empty-state change.

### 6.9 What changes elsewhere

- `docs/requirements/security.md` SEC-FR-09: status note "storage: REG-FR-12 (RFC 0005)" once done.
- `docs/requirements/registry.md` "Current design": drafts in `secureJsonData.registryDrafts`.
- `src/plugin.json` `roles`: `drafts:read` (no grants); `src/datasource/plugin.json` `iam`: that action.
- README: draft privacy, downgrade note, size budget.

## 7. Security considerations

**Assets:** draft content and metadata, never-published names. **Actors:** viewers and editors who can
open the app; draft readers; org admins and `plugins:write` holders (trusted, §4); the datasource
process; another replica.

| #   | Threat                                                                                                 | Mitigation                                                                                                                                                                  | Requirement |
| --- | ------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------- |
| T1  | **Non-reader reads drafts** through the settings API, `secureJsonFields`, app or datasource resources. | Drafts only in one `secureJsonData` key (encrypted at rest, never returned); one opaque key name; new routes gated; datasource checks the end user first; e2e asserts.      | REG-FR-12   |
| T2  | **Spoofed service account** reads drafts by naming itself like the datasource's.                       | RBAC check of `drafts:read` through Grafana's authz API on a verified ID token; no login or name match; action granted to no basic role.                                    | REG-FR-14   |
| T3  | **Authz outage** opens the draft routes.                                                               | Fail closed (`503`), no fallback; tests inject each failure.                                                                                                                | REG-FR-14   |
| T4  | **Stale replica drops another author's draft** by writing an older envelope.                           | `seq` mirror in the same row; writes refused when the decrypted copy is older (§6.4); two-replica test.                                                                     | REG-FR-15   |
| T5  | **Name probing** with `GET manifests/{name}/draft` (`404` vs `403`).                                   | Authorization before lookup; non-readers always get the same `403`.                                                                                                         | REG-FR-13   |
| T6  | **Leaks in logs, traces, errors or caches**.                                                           | Draft content never logged or put in spans; logs name the manifest only for readers' own actions; `Cache-Control: no-store`; migration audit carries a count only.          | REG-NFR-08  |
| T7  | **Storage exhaustion / oversized plugin context** (the envelope rides every app request).              | Per-draft 256 KiB, envelope `draftsBudget` ≤ 1 MiB encoded, gzip; `413 draft_budget`; plugin-context size measured in phase 0.                                              | REG-NFR-07  |
| T8  | **Decompression bomb** in a tampered envelope.                                                         | Decompress through `io.LimitReader(draftsBudget × 16)` and refuse beyond; only `plugins:write` holders can write it, but the app never trusts its size.                     | REG-NFR-07  |
| T9  | **Planted draft** via a direct settings write runs unreviewed.                                         | Only trusted admins can write settings (T6 of RFC 0004); drafts are re-validated with `manifest.Parse` on every resolve (unchanged); inline drafts ignored after migration. | REG-FR-16   |
| T10 | **Migration loses or duplicates drafts**.                                                              | One POST under the lock, re-read inside it, exactly-once test, audit line, downgrade keeps data.                                                                            | REG-FR-16   |
| T11 | **Datasource over-privilege**.                                                                         | Gains read of one draft per call only, never writes; drafts not cached; the end-user check stays first.                                                                     | REG-FR-14   |

**Stricter-option decisions taken:** the service-account path is an RBAC check, not a name match, even
though that makes this RFC wait for RFC 0004's checker (T2); one opaque key instead of per-draft keys
(T1); stale writes refused rather than merged (T4); inline drafts ignored rather than merged after
migration (T9); no plugin-managed encryption key (alternative 3).

**Residual risk.** Org admins and `plugins:write` holders can still overwrite the envelope (not read
it through the API). Grafana server administrators with database and secret-key access can decrypt it,
as they can every datasource secret.

## 8. UX

- Nothing changes for draft readers: same list, badges, editor, Test tab and conflict messages.
- Non-readers: the list shows published manifests only; the manifest page has no Test tab draft toggle
  (already hidden for them) and never shows a draft. No new message is shown; absence is the design.
- New errors use `Alert` from `@grafana/ui` with the server message: `draft_budget` ("Drafts storage is
  full. Publish or discard drafts you no longer need."), stale `503` after one automatic retry, and the
  orphan state (§6.4) as an `Alert severity="warning"` with **Reload published** and **Keep draft**
  buttons.
- Copy follows Grafana's style: sentence case, no jargon (`secureJsonData` never appears in the UI).

## 9. Observability, testing and docs

**Observability.** Logs (structured, no content): `migrate-drafts` (count), `drafts_seq_stale`,
`drafts_seq_reset`, `inline_draft_ignored`, `draft_budget_refused`. Metrics:
`entire_registry_drafts_bytes` (gauge, encoded envelope size), `entire_registry_drafts_total` (gauge),
`entire_draft_reads_total{caller="user|datasource",result="ok|forbidden|not_found|error"}`,
`entire_drafts_stale_total`. Trace spans on `GET drafts`, the draft read and the datasource fetch
(attributes: route, status; never manifest content).

**Testing.**

- Go: envelope encode/decode, gzip bound, unknown `v`; `seq` table of §6.4; migration exactly-once with two
  concurrent services against a fake settings API; per-route authorization (reader, non-reader, SA with
  and without `drafts:read`, authz failure → refusal); datasource resolve with `format` 1 and 2; budget.
- Jest: `normalize` drops inline drafts on `format >= 2`; list and editor for readers and non-readers.
- e2e (Playwright, docker-compose): signed in as `Viewer` and `Editor`, `GET .../settings` has no draft,
  no never-published name, and `secureJsonFields` has only `registryDrafts`; admin draft save, test and
  publish work; restart with provisioning keeps drafts.
- Two-backend integration test for T4 (stale replica can't drop a draft).

**Docs.** README draft privacy section; registry.md current design; security.md SEC-FR-09 note;
CHANGELOG entry with the downgrade note.

## 10. Alternatives

1. **Keep drafts in `jsonData`, filter in the UI.** Rejected: the settings API is the leak, not the UI.
2. **One `secureJsonData` key per draft.** Rejected: key names are returned in `secureJsonFields` and
   would reveal never-published names; per-draft hashing still allows guessing.
3. **Plugin-managed encryption key** (AES-GCM key in `secureJsonData`, ciphertext in `jsonData`). Same
   reachability problem for the datasource, and the plugin would own key rotation; Grafana's secrets
   service already does envelope encryption with KMS support. Rejected.
4. **Wait for the App Platform store (REG-FR-10).** It is the long-term home, but has no RFC or date, and
   SEC-FR-09 is false today. The `DraftStore` interface makes this RFC a step towards it.
5. **Let the browser send the draft to the datasource.** Rejected: SEC-FR-09 must not trust the client,
   and a client-supplied manifest would bypass the stored-draft review RFC 0004 builds on.
6. **Match the datasource's service account by login.** Simpler and independent of RFC 0004, but a
   login is not a security boundary unless Grafana reserves it; rejected for the stricter option (T2).

## 11. Pros and cons

**Pros:** SEC-FR-09 becomes true end to end; drafts encrypted at rest; never-published integration
plans stay private; no new race class; storage split ready for REG-FR-10, per-manifest ownership and
two-person publish.

**Cons:** depends on RFC 0004's checker; an extra app round trip for each datasource draft run; a size
budget smaller than the published document's; the envelope rides every app request (bounded, measured);
downgrades hide pending drafts until the next upgrade.

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | Definition of done                                                                                                                                                                      |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | Spike on Grafana 13.2 and newest (`docker-compose.yaml`), SQLite, MySQL and PostgreSQL: (a) `POST .../settings` merges `secureJsonData` keys and keeps them when a request omits `secureJsonData`; (b) omitting `jsonData` or `pinned` and what it resets; (c) freshness of `DecryptedSecureJSONData` in the app's plugin context after a write on another replica; (d) `secure_json_data` column capacity and the resulting `draftsBudget`; (e) a plugin-declared action with no grants can be held through `iam.permissions` and evaluated by the enforcement client; (f) plugin-context size cost of a 1 MiB envelope; (g) whether provisioning `apps:` touches `secureJsonData`. | Results table in this RFC, §14 updated, no product code. **Gate:** if (a) fails (a write without `secureJsonData` wipes it) or (e) fails, phase 1 doesn't start and the RFC is revised. |
| 1     | After RFC 0004 phase 1: `DraftStore`, envelope, `seq` checks, migration, app routes, datasource fetch with `drafts:read`, `plugin.json` changes, frontend reader gating, metrics, logs, docs.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | REG-FR-12…16 and REG-NFR-07…09 done; e2e of §9 green on the Grafana matrix; two-backend test green; SEC-FR-09 note updated.                                                             |
| 2     | With REG-FR-10: `DraftStore` on the App Platform; drop the envelope after migrating it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | Drafts as an access-controlled resource; envelope removed; same e2e green.                                                                                                              |

**No feature flag:** a flag back to inline drafts would re-open the leak; the migration is one-way in
storage but reversible in behaviour (§6.7 downgrade). **Version skew:** a browser page left open across
the upgrade reads `format: 2` and simply sees no inline drafts until reload; its writes still carry
`etag`s and are checked server-side.

## 13. Dependencies

- **RFC 0004 (#69) phase 1**: the ID-token verifier and enforcement client (`pkg/access.Checker`) and the
  draft-reader actions. If RFC 0004 is dismissed, this RFC is revised to bring a minimal checker for
  `drafts:read` alone, not a login match.
- `externalServiceAccounts` (already required); the datasource's managed service account.
- Phase 0 results (a) and (e).

## 14. Open questions and decisions

1. **Where do drafts go before REG-FR-10?** Decided: one `secureJsonData` key (§6.1); alternatives 1–4.
2. **How does the datasource authenticate to the app?** Decided: its managed service account holding
   `drafts:read`, checked through RBAC, never by login (T2, alternative 6). Stricter option, at the cost
   of the RFC 0004 dependency.
3. **Should never-published names be private too?** Decided: yes (G1); they live only in the envelope.
4. **Stale decrypted copy: merge or refuse?** Decided: refuse writes, serve reads marked stale (T4).
5. **Should the draft metadata (who, when) be visible to non-readers** as an "edit in progress" hint?
   Decided: no; it reveals activity on unpublished work and nobody asked for it.
6. **Budget value?** Open until phase 0 (d); the RFC caps it at 1 MiB encoded.

## 15. Review log

| #   | Reviewer | Finding | Resolution |
| --- | -------- | ------- | ---------- |
