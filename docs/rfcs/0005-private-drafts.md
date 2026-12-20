# RFC 0005: Private drafts — unpublished manifests out of the org-readable app settings

| Field          | Value                                                                                                                                                                                  |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 3)                                                                                                                                                                     |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                      |
| Created        | 2026-12-20                                                                                                                                                                             |
| Area           | security, registry, ui                                                                                                                                                                 |
| Requirements   | [registry.md](../requirements/registry.md) `REG-FR-12`…`REG-FR-16`, `REG-NFR-07`…`REG-NFR-09`, all `Proposed (RFC 0005)`                                                               |
| Related        | SEC-FR-09, REG-FR-02, REG-FR-03, REG-FR-07, REG-FR-08, REG-FR-10, REG-FR-11, REG-NFR-01, REG-NFR-04, AUD-FR-02, AUD-FR-04, OBS-NFR-01; RFC 0004 (#69) §1, §6.4, §6.7, §6.8, decision 6 |
| Backlog item   | `RFC backlog` epic (#70): "Drafts out of `jsonData`"                                                                                                                                   |
| Decision owner | Repository owner                                                                                                                                                                       |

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
endpoints gated by the draft-reader rule (§6.3), and the datasource reads the draft it is asked to run
from the app, over its managed service account holding a dedicated `drafts:read` action, in one
snapshot together with the published revision.

After the change, a user without draft access sees only published manifests: no draft content, no draft
badge, no draft `etag` changes and no names of manifests that were never published. Published
definitions and history stay in `jsonData`, readable as today. Phase 1 ships after RFC 0004 phase 1
(its authorization checker) and after the datasource has lost its `plugins:write` on the app.

## 2. Glossary

- **Draft** — a manifest saved but not published (REG-FR-02): content plus `updatedAt`/`updatedBy`,
  the published revision it was edited from (`baseRevision`) and its own `draftEtag`.
- **Published document** — `jsonData.registry`: `current` and `history` of published entries, plus their
  `etag`s. Readable by everyone who can read the app's settings.
- **Drafts envelope** — the value of `secureJsonData.registryDrafts`: a versioned, gzip-compressed,
  base64-encoded JSON object holding every draft (§6.1).
- **Draft reader** — a user allowed to see drafts (§6.3).
- **Sequence (`seq`)** — a counter in the envelope, mirrored in the published document as `draftsSeq`,
  that detects a **stale decrypted copy** in a request's plugin context (§6.4). It does not serialise
  concurrent writers; nothing in settings storage can (RFC 0004 §6.7).

## 3. Motivation

- **A P0 requirement is not true at the storage layer.** SEC-FR-09 is marked `Done (#60)`, but the
  draft content and metadata are in the settings document every app user can read. RFC 0004's security
  review found this (finding 3, its review log row 4) and recorded it as decision 6 and a backlog item.
- **Drafts carry design intent that isn't reviewed yet.** A draft can name a new internal host, a new
  SQL statement or a new query against a production database before anyone has reviewed it. Readers who
  can't run it can still learn from it: hosts, paths, table names, header names, which systems a team is
  wiring up next. Never-published manifests reveal integration plans outright. RFC 0004 decision 6 said
  drafts "hold no secrets"; that stays true for credentials (AUTH-FR-03), but this RFC treats draft
  content as **confidential** (§7).
- **The rest of Grafana treats unpublished work as private.** A dashboard's unsaved changes are local;
  an alert rule draft is not shown to viewers. Authors expect the same.
- **The fix is cheap now and gets harder later.** Every RFC that adds draft features (RFC 0004's
  publish-by-`etag`, a two-person publish rule, per-manifest ownership) would otherwise build on a
  storage layout that leaks.

**Expected value.** Who: every org running Entire with non-admin users (viewers and editors who open
the app), and the security reviewers who assess it. How: unpublished work is confidential by default,
SEC-FR-09 becomes true end to end, and the storage split is ready for the per-manifest ownership and
two-person publish items in the backlog. How we'd know: an e2e test signed in as a `Viewer` and as an
`Editor` finds a canary draft's name and content nowhere in `GET .../settings` or any app or datasource
route they can call (REG-FR-12), and the UI shows only published manifests to them; draft readers see
exactly what they see today.

## 4. Goals and non-goals

**Goals**

- G1. No draft content, draft metadata, draft `etag` or never-published manifest name is returned by
  any **plugin or settings API** a non-reader can call. Residual channels are listed in §7.
- G2. Draft readers and draft runs behave as today: same editor, same Test tab, same conflict messages.
- G3. No **new** race class: a draft write is one settings write, as today. Cross-replica lost updates
  stay exactly as RFC 0004 §6.7 describes, now also covering drafts, until REG-FR-10. A request whose
  decrypted envelope is stale never writes it back (§6.4).
- G4. Existing drafts move automatically; migration is idempotent and never drops or overwrites a draft
  (§6.7), including across provisioning restarts, mixed-version rollouts and downgrades.
- G5. Least privilege for the datasource: it reads one draft snapshot at a time through the app, only
  after it has decided the end user may run drafts, and holds no write access to the registry.

**Non-goals**

- Hiding **published** manifests or history from users who can open the app (they stay readable through
  the settings, as today; per-manifest read scopes belong to the per-manifest ownership backlog item).
- Moving the registry to an App Platform store (REG-FR-10). This RFC puts both halves of the registry
  behind one `Store` interface so that move needs no change above it (§6.2).
- Fixing cross-replica lost updates (REG-FR-07 stays `Partial`; RFC 0004 §6.7).
- Protecting drafts from org admins or from holders of `plugins:write` on the app: they can already
  rewrite the app's settings, including `secureJsonData` (RFC 0004 T6). This RFC does not widen what they
  can do.
- Encrypting drafts with a plugin-managed key (alternative 3).

## 5. Use cases

1. **Viewer opens the app.** Sees the published manifests and their history; no "Draft saved" badges,
   no never-published entries. `GET .../settings` returns no draft (G1).
2. **Author edits a published manifest.** Same editor, same Save draft; the editor loads the draft from
   `GET manifests/{name}/draft`. Another author saving the same draft gets the conflict they get today.
3. **Author creates a new manifest and tests it.** It exists only in the envelope until published; the
   Test tab runs it against a connection. The datasource fetches the draft from the app for that run.
4. **Publisher reviews a draft** (RFC 0004 roles). They hold `manifests:publish`, so they are a draft
   reader and see the draft they promote.
5. **Upgrade.** An org with five pending drafts upgrades; the first app request migrates them; the audit
   log has one `migrate-drafts` line with the count; the settings document no longer contains them.
6. **Grafana restart with provisioning.** `provisioning/plugins/app.yaml` re-applies `jsonData` (the
   known REG-FR-11 limit), which drops `format`, `draftsSeq` and resets `etag`s. Drafts in the envelope
   survive, are not migrated again, and stay attached to their manifests through `baseRevision` (§6.4).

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

- `format: 2` marks the new layout for readers of the document (the frontend's `normalize`, an old
  datasource). It is **not** the migration marker (§6.7). Entries carry no `draft` field, and an entry
  exists in this document only once it has been published at least once.
- The published `etag` changes **only** on publish, restore and delete, so draft activity on a published
  manifest is invisible to non-readers.
- `draftsSeq` mirrors the envelope's `seq` (§6.4). It reveals that some draft write happened in the org,
  not which manifest (residual R2, §7).

**Drafts envelope** (`secureJsonData.registryDrafts`, never returned to a browser): base64 of gzip of

```json
{
  "v": 1,
  "seq": 41,
  "drafts": {
    "orders": {
      "draftEtag": "d-19a…",
      "baseRevision": 3,
      "manifest": { "…": "…" },
      "updatedAt": "2026-12-20T20:01:00Z",
      "updatedBy": "alice"
    },
    "payments-new": {
      "draftEtag": "d-5c2…",
      "baseRevision": 0,
      "manifest": { "…": "…" },
      "updatedAt": "…",
      "updatedBy": "bob"
    }
  },
  "placeholders": ["inventory-next"]
}
```

- **Two tags.** A draft has its own `draftEtag`; a published entry keeps its `etag`. Readers' clients
  see one combined tag, `etag` = `<published etag or "-">.<draftEtag or "-">`, so REG-FR-07 checks and
  RFC 0004's publish-by-`etag` keep their meaning: a draft save checks the draft half, a publish checks
  both halves, a delete checks both. Non-readers see only the published `etag`.
- **Existence spans both halves.** `checkEtag` (`pkg/registry/service.go`) treats a name as existing if
  it is in the published document **or** the envelope, so an `etag: null` create can't collide with a
  never-published draft. Delete removes both records in one write; publishing a never-published manifest
  creates its published entry and clears its draft in one write.
- **`placeholders`** hold names that RFC 0004 §6.2 keeps as an empty entry after a never-published draft
  referenced by connections is discarded; they stay out of `jsonData` (G1).
- **One key, not one key per draft.** Key names appear in `secureJsonFields`, which the browser does
  receive; per-draft keys would leak never-published names.
- **Bounds (REG-NFR-07), one constant set used for writing and decoding:** each draft ≤
  `manifest.MaxBytes` (256 KiB, `pkg/manifest/format_rules.go`); at most 100 drafts; decoded envelope ≤
  `draftsDecodedMax`; encoded envelope ≤ `draftsBudget`. Phase 0 (d) measures the
  `plugin_setting.secure_json_data` capacity on SQLite, MySQL and PostgreSQL, accounting for Grafana's
  own encryption and base64; `draftsBudget` is at most a quarter of the smallest capacity and never
  above 1 MiB. **Gate:** if `draftsBudget` can't hold four maximum-size compressed drafts, phase 1
  doesn't start and the RFC is revised. A write over any bound gets `413` `draft_budget`, nothing saved;
  decoding uses the same `draftsDecodedMax` through `io.LimitReader`, so anything that was writable is
  decodable.
- **Version field.** An envelope with an unknown `v` is never rewritten: writes get `503` `unavailable`
  ("Drafts were saved by a newer version of Entire."), so a mixed-version cluster never truncates newer
  data.
- **Lazy decode.** The envelope rides every app request's plugin context, but is decoded only on draft
  routes and registry writes.

### 6.2 One `Store` for both halves (`pkg/registry`)

`Service.update` (`pkg/registry/service.go`) today reads the whole settings document over the HTTP API
(`GrafanaAPI.LoadSettings`), mutates it under a process-local mutex and saves it with an unconditional
`SaveSettings` (`pkg/registry/grafana.go`). It moves behind one interface that covers both halves:

```go
// Snapshot is the registry as one read saw it.
type Snapshot struct {
	Published Registry  // jsonData.registry
	Drafts    Envelope  // secureJsonData.registryDrafts, decoded
	Version   Version   // settings store: seq; App Platform store: resourceVersion
	Stale     bool      // the decrypted copy is older than the published document (§6.4)
}

type Store interface {
	Load(ctx context.Context) (*Snapshot, error)
	// Save writes both halves at once. The settings store refuses a stale
	// snapshot; an App Platform store makes Version a precondition.
	Save(ctx context.Context, s *Snapshot, expected Version) error
}
```

- **Settings store.** `Load` combines the HTTP settings read with the request's
  `DecryptedSecureJSONData` (taken from the context the router puts it in), or with this process's last
  written envelope when that is newer (read-your-writes, §6.4). `Save` is **one** `POST .../settings`
  carrying `jsonData` (the published document with the new `draftsSeq`) and
  `secureJsonData.registryDrafts`; Grafana stores both in the same `plugin_setting` row.
- **What this doesn't fix.** Two replicas can still both load `seq` 41 and both save 42; the second save
  drops the first one's change. That is the RFC 0004 §6.7 lost update, unchanged in kind, now also
  covering drafts. RFC 0004's full-set rule (writers hold every write action) still applies until
  REG-FR-10, whose App Platform store implements this same interface with `resourceVersion`
  preconditions.
- Phase 0 (b) checks whether today's `SaveSettings`, which omits `pinned`, resets a pinned app; that is
  unrelated to drafts and is filed as its own issue if confirmed.

### 6.3 Who reads drafts

The rule is one function in `pkg/access`, used by the app, the datasource and the frontend
(`canReadDrafts`):

- **Users:** a draft reader holds **any** of `drafts:write`, `drafts:run`, `manifests:publish` or
  `manifests:delete` on the app (RFC 0004 actions), checked with RFC 0004's **uncached** write-path
  client, interactively and not from alerting. `drafts:run` is included on purpose: running a draft shows
  its requests, frames and errors, so separating "run" from "read" protects nothing; this amends RFC
  0004 §1's wording, and its review log gets a row. `manifests:delete` is included so that a delete-only
  role's `409`/delete on a never-published name reveals nothing it may not see.
- **Datasource service account:** holds `yesoreyeram-entire-app.drafts:read`, a new plugin action
  declared in `src/plugin.json` `roles` and **granted to no basic role**, so users never hold it; the
  datasource gets it through `src/datasource/plugin.json` `iam.permissions`. It is added to RFC 0004's
  closed action set.
- **The service-account check is RBAC on a verified identity, never a login match:** the app verifies
  the `X-Grafana-Id` token (RFC 0004 §6.3), requires a **service-account subject** matching
  `PluginContext.User`, and asks Grafana's authorization API, uncached, whether it holds `drafts:read`.
  A service account named like the datasource's gets nothing.
- **Prerequisite:** the datasource's `plugins:write` on the app (RFC 0004 SEC-FR-16, phase 2) is removed
  **before** it is granted `drafts:read`, so no single token can both read every draft and rewrite the
  registry or the envelope.
- **Every refusal is fail-closed** (no token, unreachable authz API, unknown answer → `403`/`503`, never a
  fallback), matching RFC 0004 T2.
- **Write routes and non-readers.** A write route called by a non-reader for a name that exists only in
  the envelope answers exactly as for a missing name; RFC 0004's full-set rule means such a caller
  can't write anyway.

### 6.4 Stale copies, resets and orphans

The decrypted envelope comes with the request (or from this process's own last write); the published
document comes from the HTTP API. The `seq` mirror tells them apart:

| Observed                                    | Meaning                                                                                 | Behaviour                                                                                                                                                                                                                                 |
| ------------------------------------------- | --------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `envelope.seq == draftsSeq`                 | consistent                                                                              | proceed                                                                                                                                                                                                                                   |
| `envelope.seq < draftsSeq`                  | this copy is older than the last write (another replica, or Grafana's settings cache)   | **writes refused** `503` `unavailable` ("Drafts are being updated. Try again in a moment."); user reads served marked `stale`; the **datasource route refuses** (`503`), so a draft run never uses a replaced draft                       |
| `draftsSeq` missing                         | `jsonData` replaced without the envelope (provisioning, an old replica, a direct write) | writes refused as above; once the phase 0 (c) freshness bound has passed since this process first saw it missing, the app writes `draftsSeq = envelope.seq` back (a `jsonData`-only POST) with a `drafts_seq_reseeded` log and audit line |
| `envelope.seq < draftsSeq` beyond the bound | `jsonData` carries a `draftsSeq` the envelope never had (restore, direct write)         | `drafts_seq_ahead` warning; an org admin (draft reader holding all write actions) can call `POST drafts/reseed` (audited) to set `draftsSeq = envelope.seq`                                                                               |

- **Read-your-writes.** The process keeps the last envelope it wrote, keyed by `seq`, and uses it when
  the context copy is older and `draftsSeq` equals the cached `seq`, so two quick saves on one replica
  don't fail. Phase 0 (c) measures Grafana's settings-cache delay on the same replica and across replicas.
- **Never write back an older envelope**: a `Save` whose envelope `seq` is lower than any `seq` this
  process has seen is refused.
- **Orphans and provisioning.** Drafts are matched to manifests by name and `baseRevision`, never by the
  published `etag`, which provisioning resets. A draft whose `baseRevision` is lower than the current
  published revision shows readers "This draft was started from revision N; revision M has been
  published since." (as today when someone else publishes), never silently promoted; RFC 0004's publish
  preview shows the change summary against the current revision.

### 6.5 App endpoints (`pkg/app/app.go`)

| Route                              | Who                                                      | Returns                                                                                                                                                                                    |
| ---------------------------------- | -------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET drafts`                       | draft reader                                             | `{stale, usedBytes, budgetBytes, drafts: [{name, etag, baseRevision, updatedAt, updatedBy, published, summary: {description, kind, driver, authTypes, queryCount}}]}`, no content          |
| `GET manifests/{name}/draft`       | draft reader                                             | `{etag, baseRevision, manifest, updatedAt, updatedBy}`; `404` `no_draft`                                                                                                                   |
| `GET internal/drafts/{name}`       | the datasource service account only                      | one snapshot: `{draft?: {manifest, draftEtag}, published?: {manifest, revision}}`; `503` when stale; `404` `unknown_manifest`                                                              |
| `POST drafts/reseed`               | org admin with every write action                        | `204`; audited (§6.4)                                                                                                                                                                      |
| `POST registry/ensure-migrated`    | any signed-in user with app access, or the datasource SA | `{migrated}` only; runs the §6.7 migration as the app's service account                                                                                                                    |
| existing `POST manifests/{name}/…` | unchanged (RFC 0004 rules)                               | the published document plus the **writer's own draft for this name, with content** (`ManifestPage.tsx` reads it after a save) and draft metadata for the list; never other drafts' content |

- Routes are registered from RFC 0004's route table (a non-empty action per route).
- Authorization runs **before** any lookup; non-readers always get the same `403` "Only users who can
  change manifests can see unpublished drafts.", so names can't be probed. `{name}` is checked with the
  manifest name rule (`checkName`) and looked up exactly; `NameFromSettings` (which trims and strips
  `@version`) is not used here.
- Responses carry `Cache-Control: no-store`. `summary` lets list tiles and search work for
  never-published manifests without loading content.

### 6.6 Datasource (`pkg/plugin/registry.go`, `pkg/plugin/drafts.go`)

- `Resolve(ctx, name, draft=true)` no longer reads `entry.Draft` from the settings document. After
  `queryDraftAccess`/`resourceDraftAccess` (SEC-FR-09, unchanged and checked **first**), it calls
  `GET /api/plugins/yesoreyeram-entire-app/resources/internal/drafts/{name}` with its service account
  token (the same client and response bound as `GrafanaAPI.do`).
- **One snapshot.** The response carries the draft and the published revision from the same load, so
  RFC 0004 §6.8's byte-identity check and the run use one consistent pair. With no draft, the published
  manifest **from that same response** runs, as `pick` does today.
- Drafts and these snapshots are **never cached** ("drafts never come from a stale copy", registry.md).
  Every resolved draft is re-validated with `manifest.Parse` before it runs (unchanged).
- **Inline drafts are never read** by a version with this change, whatever `format` says: the
  datasource always asks the app, and the app migrates first when needed (§6.7).
- `manifest?draft=true` keeps its check and returns what the app returned.

### 6.7 Migration

- **Marker.** The migration marker is the **presence of `registryDrafts`** in `DecryptedSecureJSONData`,
  never `format` (which provisioning and old replicas drop).
- **First migration** (no envelope): under the write lock and as the app's service account, the app moves
  every inline `draft` into a new envelope (keeping `updatedAt`, `updatedBy`; `baseRevision` = the
  current revision or 0; new `draftEtag`s), moves never-published entries out of the published document,
  sets `format: 2` and `draftsSeq`, and saves in one POST.
- **Later inline drafts** (an envelope exists, but `jsonData` holds drafts again: a mixed-version
  rollout, a downgrade-then-upgrade, a direct write): each inline draft is **added** to the envelope only
  if the envelope has no draft for that name, and never overwrites one; the rest are dropped. All are
  removed from `jsonData` in the same write. A `inline_drafts_merged` log gives counts only.
- **Idempotent, not "exactly once".** Concurrent migrations on two replicas can both run; because both
  only add missing drafts and the stale rules of §6.4 apply to their saves, the result is the same set of
  drafts. Tests run two services concurrently and in sequence.
- **Trigger: a mandatory barrier, not a visit by a reader.** The browser reads `GET .../settings`
  directly (`getAppSettings` in `src/shared/registry.ts`), which never reaches `pkg/app/app.go`, so a
  migration that waits for an app route could wait forever while non-readers keep reading inline drafts.
  Three triggers, all idempotent and single-flight per process (at most one attempt a minute):
  1. **Every app page load, for every user.** `loadRegistry()` first calls `POST registry/ensure-migrated`
     (any signed-in user with app access; it takes no input and returns only `{migrated: bool}`), and
     reads the settings only after it answers. The migration itself runs as the app's service account.
  2. **Every datasource registry read.** When the datasource's settings read (`pkg/plugin/registry.go`
     `fetch`, every cache miss, at most every 30 s) finds an inline `draft` in `jsonData`, it calls the
     same route with its service account before resolving, so dashboards, alerts and recorded queries
     migrate an org within 30 s of the first query after the upgrade, with no visitor at all.
  3. **Operator step.** The upgrade note in the README and CHANGELOG says to open Entire once after
     upgrading; `GET .../health` on the app reports `draftsMigrated: false` until done.
- **Residual window (R5, §7).** Between the upgrade and the first trigger, a direct
  `GET /api/plugins/yesoreyeram-entire-app/settings` by an API client still returns the inline drafts it
  returned before the upgrade; the upgrade doesn't widen exposure, and any page load or query closes it.
- **Audit.** `action=migrate-drafts count=N` in the AUD-FR-04 format (actor = the app service account,
  org, action, count; no names or content); AUD-FR-04 gains the action (§6.9).
- **Downgrade.** Older versions read only `jsonData`, so pending drafts are invisible to them but kept;
  drafts they save inline are merged on the next upgrade by the rule above. The README says to publish
  drafts before a downgrade and not to run mixed versions longer than a rollout.

### 6.8 Frontend (`src/shared/registry.ts`, `src/shared/permissions.ts`, pages)

- `Permissions` gains `canReadDrafts` (§6.3, from `hasPermission`). Save draft, Discard draft and
  `canTestDrafts` require `canEditManifests && canReadDrafts`, so nobody can overwrite a draft they can't
  load.
- `loadRegistry()` keeps reading the published document from settings and, **only for readers**, merges
  `GET drafts` (list) or `GET manifests/{name}/draft` (editor). `normalize` drops any inline `draft` when
  `format >= 2`. The editor takes `expected` from the combined `etag`.
- `ManifestsPage` renders once both requests finish, behind one `LoadingPlaceholder`. Tiles and search
  for never-published manifests use `summary`. If `GET drafts` fails, published tiles still show with
  `<Alert severity="warning" title="Could not load drafts">`. A `stale` answer triggers one silent refetch.
- `TestTab`: when `!canReadDrafts` the target `Combobox` offers only Published (no disabled "Saved
  draft" option with a misleading reason).
- Above 80 % of `budgetBytes`, readers see `<Alert severity="warning">` "Drafts storage is almost full.
  Publish or discard drafts you no longer need."

### 6.9 What changes elsewhere

- `docs/requirements/security.md` SEC-FR-09: status note "storage: REG-FR-12 (RFC 0005)" once done.
- `docs/requirements/registry.md` "Current design": drafts in `secureJsonData.registryDrafts`.
- `docs/requirements/auditability.md` AUD-FR-04: add `migrate-drafts` and `reseed-drafts`.
- `src/plugin.json` `roles`: `drafts:read` (no grants); `src/datasource/plugin.json` `iam`: that action,
  after `plugins:write` is removed.
- RFC 0004: `drafts:read` in its action set, the `drafts:run`-reads note (§6.3) and the
  placeholders (§6.1), recorded in its review log through an amendment.
- README: draft privacy, residual channels, downgrade and mixed-version note, size budget.

## 7. Security considerations

**Assets:** draft content and metadata, never-published names. **Actors:** viewers and editors who can
open the app; draft readers; org admins and `plugins:write` holders (trusted, §4); the datasource
process; another replica; provisioning.

| #   | Threat                                                                                                      | Mitigation                                                                                                                                                                                           | Requirement          |
| --- | ----------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------- |
| T1  | **Non-reader reads drafts** through the settings API, `secureJsonFields`, app or datasource resources.      | Drafts only in one `secureJsonData` key (encrypted at rest, never returned); opaque key name; separate `draftEtag`; routes gated; datasource checks the end user first; canary e2e.                  | REG-FR-12, REG-FR-13 |
| T2  | **Spoofed service account** reads drafts by naming itself like the datasource's.                            | Verified ID token with a service-account subject; RBAC check of `drafts:read` (granted to no basic role), uncached; no login match.                                                                  | REG-FR-14            |
| T3  | **Authz outage** opens the draft routes.                                                                    | Fail closed (`503`), no fallback; tests inject each failure.                                                                                                                                         | REG-FR-14            |
| T4  | **Stale decrypted copy drops another author's draft** when written back.                                    | `seq` mirror in the same row; stale and `draftsSeq`-missing writes refused; never write a lower `seq`; read-your-writes cache. (Concurrent writers: RFC 0004 §6.7, not this RFC.)                    | REG-FR-15            |
| T5  | **Name probing** with draft routes or write routes (`404`/`409` vs `403`).                                  | Authorization before lookup; non-readers always get the same answer; delete-only role is a reader.                                                                                                   | REG-FR-13            |
| T6  | **Leaks in logs, traces, metrics, errors or caches**.                                                       | Draft content and never-published names never logged, traced or labelled; decode and JSON errors wrapped without data; `Cache-Control: no-store`; audit lines carry counts.                          | REG-NFR-08           |
| T7  | **Storage exhaustion / oversized plugin context**.                                                          | Per-draft, count, decoded and encoded bounds from one constant set; `413 draft_budget`; lazy decode; phase 0 gate on capacity and plugin-context cost.                                               | REG-NFR-07           |
| T8  | **Decompression bomb** in a tampered envelope.                                                              | Decode through `io.LimitReader(draftsDecodedMax)`; refuse beyond; fuzzed.                                                                                                                            | REG-NFR-07           |
| T9  | **Planted draft** via a direct settings write or provisioning runs unreviewed.                              | Only trusted admins can write settings (RFC 0004 T6); every draft re-validated with `manifest.Parse` before it runs; inline drafts never run, only merged into missing slots behind the reader gate. | REG-FR-14, SEC-FR-09 |
| T10 | **Migration loses, overwrites or re-exposes drafts** (provisioning reset, mixed versions, concurrent runs). | Envelope presence is the marker; add-only merge; one POST; stale rules apply; datasource never reads inline drafts; tests for each case.                                                             | REG-FR-16            |
| T11 | **Datasource over-privilege**: one token reads every draft and rewrites the registry.                       | `plugins:write` removed before `drafts:read` is granted; read-only snapshot route; never cached; the end-user check stays first.                                                                     | REG-FR-14            |
| T12 | **Stale draft runs**: a test runs a draft that was already replaced (for example pointing at a wrong host). | The datasource route refuses stale snapshots (`503`); draft and published revision from one load.                                                                                                    | REG-FR-14            |

**Stricter-option decisions taken:** the service-account path is RBAC on a verified identity, not a
name match, even though this RFC then waits for RFC 0004's checker (T2); the datasource loses
`plugins:write` before it may read drafts (T11); one opaque key instead of per-draft keys (T1); stale
writes and stale datasource reads refused rather than merged (T4, T12); a separate `draftEtag` so draft
activity doesn't show in the published document (T1); inline drafts never run (T9).

**Residual risk.**

- R1. Org admins and `plugins:write` holders can overwrite the envelope (not read it through the API).
  Grafana server administrators with database and secret-key access can decrypt it, as they can every
  datasource secret.
- R2. `draftsSeq` in `jsonData` shows that draft writes happen in the org, not which manifest.
- R3. A connection's `jsonData.manifest` names the manifest it follows; a connection created for a
  never-published manifest (RFC 0004 draft-definition mode) shows that name to `datasources:read`
  holders. The connection's creator chose to create it; the README says so.
- R4. Grafana's own HTTP request logs and traces contain route paths, including
  `manifests/{name}/draft`; they are readable by server operators only.
- R5. Until the first migration trigger after an upgrade (§6.7), drafts that were already inline stay
  readable through the raw settings API, as before the upgrade. Any app page load or datasource query
  closes the window.

## 8. UX

- Nothing changes for draft readers: same list, badges, editor, Test tab and conflict messages, plus
  the near-budget warning.
- Non-readers: the list shows published manifests only; the Test tab offers Published only; no draft is
  shown anywhere. No new message is shown; absence is the design.
- New states use `@grafana/ui`: `LoadingPlaceholder` while the list loads; `Alert` for a failed draft
  load, `draft_budget` ("Drafts storage is full. Publish or discard drafts you no longer need.") and a
  stale `503` (shown only after one automatic retry after 2 s, with the Save button spinning and disabled
  meanwhile); the out-of-date-base notice of §6.4 as `Alert severity="info"` with `Button size="sm"`
  **Keep editing draft** and **Discard draft and load published**, the latter behind a `ConfirmModal`.
- Copy follows Grafana's style: sentence case, no jargon (`secureJsonData` never appears in the UI).

## 9. Observability, testing and docs

**Observability.** The app process gets its own collectors (`pkg/app/metrics.go`, `entire` namespace,
injected `Registerer`), exposed at `/api/plugins/yesoreyeram-entire-app/metrics`, and a tracer; the
datasource series go in `runtimeMetrics` (`pkg/plugin/metrics.go`). No draft metric carries a
`manifest` or `query` label (extends OBS-NFR-01).

| Metric                                         | Type      | Process    | Labels                                         |
| ---------------------------------------------- | --------- | ---------- | ---------------------------------------------- |
| `entire_registry_drafts`                       | gauge     | app        | —                                              |
| `entire_registry_drafts_envelope_bytes`        | gauge     | app        | —                                              |
| `entire_registry_draft_reads_total`            | counter   | app        | `caller="user\|datasource"`, `result`          |
| `entire_registry_draft_writes_refused_total`   | counter   | app        | `reason="stale\|budget\|unknown_version"`      |
| `entire_registry_drafts_migrated_total`        | counter   | app        | —                                              |
| `entire_registry_draft_fetch_duration_seconds` | histogram | datasource | — (same buckets as `request_duration_seconds`) |

Logs use the existing keys (`status`, `durationMs`) and carry counts, never names of never-published
manifests or content: `drafts_seq_stale`, `drafts_seq_reseeded`, `drafts_seq_ahead`,
`inline_drafts_merged`, `draft_budget_refused`. Audit lines (actor, org, action, count) are separate
from these warnings. Spans: `registry.drafts.list`, `registry.draft.get`, `datasource.draft.fetch`, with
`http.route`, `status`, `caller`; errors carry `ErrorSource` (authz outage: plugin; `403`: downstream).

**Testing.**

- Go: envelope encode/decode, bounds, unknown `v`, plus a fuzz target for decode (gzip bomb, truncated
  base64) in `mise run test:fuzz`; the §6.4 table, including read-your-writes, reseed and "never write a
  lower `seq`"; a `-race` test with two `Service` instances on one `httptest` settings API where one gets
  an injected older decrypted envelope (REG-FR-15); migration first-run, add-only merge, a first visitor who is a `Viewer` (the barrier migrates before the settings read returns drafts), a datasource-only trigger with no visitor, provisioning
  replay without `format`/`draftsSeq`, concurrent runs; per-route authorization with an injected
  `Checker` (reader, non-reader, delete-only, SA with and without `drafts:read`, a same-named user
  service account, authz outage); same `403` for existing and missing names; downgrade (format-1
  `normalize` reads a format-2 document and loses nothing, then the upgrade re-reads it); log and span
  capture with a canary string in a draft, asserting it appears nowhere (REG-NFR-08); metrics series.
- Jest: `normalize` drops inline drafts on `format >= 2`; `permissionsFrom` for `canReadDrafts`;
  `ManifestsPage` with summary-only tiles and a failed draft load; `TestTab` without the draft option.
- e2e (Playwright, docker-compose, which already enables `externalServiceAccounts`): `beforeAll` an
  admin saves a never-published draft with a unique name and a canary string (cleaned up after);
  then, as a `Viewer` and an `Editor` (`createUser`, as in `tests/readOnly.spec.ts`), the settings
  response contains neither, `secureJsonFields` keys are a subset of an allowlist, `GET drafts` and both
  `GET manifests/{existing|missing}/draft` return the same `403` body; the admin runs the never-published
  draft against `mockapi` from the Test tab and it succeeds (the service-account path end to end).
- CI step: `docker compose restart grafana`, then a Playwright spec tagged `@after-restart` checks the
  canary draft survived provisioning and is not in `jsonData`.

**Docs.** README draft privacy and residual risks; registry.md current design; security.md SEC-FR-09
note; AUD-FR-04; CHANGELOG with the downgrade note.

## 10. Alternatives

1. **Keep drafts in `jsonData`, filter in the UI.** Rejected: the settings API is the leak, not the UI.
2. **One `secureJsonData` key per draft.** Rejected: key names are returned in `secureJsonFields` and
   would reveal never-published names; hashing still allows guessing.
3. **Plugin-managed encryption key** (AES-GCM key in `secureJsonData`, ciphertext in `jsonData`). Same
   reachability problem for the datasource, and the plugin would own key rotation; Grafana's secrets
   service already does envelope encryption with KMS support. Rejected.
4. **Wait for the App Platform store (REG-FR-10).** It is the long-term home, but has no RFC or date, and
   SEC-FR-09 is false today. The `Store` interface makes this RFC a step towards it.
5. **Let the browser send the draft to the datasource.** Rejected: SEC-FR-09 must not trust the client,
   and a client-supplied manifest would bypass the stored-draft review RFC 0004 builds on.
6. **Match the datasource's service account by login.** Simpler and independent of RFC 0004, but a
   login is not a security boundary; rejected for the stricter option (T2).
7. **Ship the storage move before RFC 0004, keeping inline drafts for the datasource.** Faster, but it
   leaves drafts in `jsonData` for draft runs (the leak this RFC closes) and makes `format` a migration
   marker again (T10). Rejected.

## 11. Pros and cons

**Pros:** SEC-FR-09 becomes true end to end; drafts encrypted at rest; never-published integration
plans stay private; draft activity invisible in the published document; no new race class; one `Store`
ready for REG-FR-10, per-manifest ownership and two-person publish; the datasource ends with less
privilege than today.

**Cons:** depends on RFC 0004 phases 1 and 2; an extra app round trip for each datasource draft run; a
size budget smaller than the published document's, and possibly too small on some databases (phase 0
gate); stale-copy refusals can make a save wait; downgrades hide pending drafts until the next upgrade;
residual channels R2–R4.

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | Definition of done                                                                                                                                                                                      |
| ----- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | Spike on Grafana 13.2 and newest (`docker-compose.yaml`), SQLite, MySQL and PostgreSQL: (a) `POST .../settings` merges `secureJsonData` keys and keeps them when a request omits `secureJsonData`; (b) what omitting `jsonData` or `pinned` resets; (c) freshness of `DecryptedSecureJSONData` after a write, on the same replica and another (manual two-replica setup with a shared database); (d) `secure_json_data` capacity and the resulting `draftsBudget`; (e) a plugin-declared action with no grants can be held through `iam.permissions` and evaluated by the enforcement client, and `X-Grafana-Id` reaches the app with a service-account subject on the datasource's calls; (f) plugin-context cost of a budget-sized envelope; (g) whether provisioning `apps:` touches `secureJsonData`. | Results table in this RFC, §14 updated, no product code. **Gate:** if (a) or (e) fails, or `draftsBudget` can't hold four maximum-size compressed drafts, phase 1 doesn't start and the RFC is revised. |
| 1     | After RFC 0004 phase 1 and its SEC-FR-16 removal of the datasource's `plugins:write`: `Store`, envelope, `seq` rules, migration, app routes, datasource snapshot fetch with `drafts:read`, `plugin.json` changes, frontend reader gating, app metrics and tracer, logs, docs.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | REG-FR-12…16 and REG-NFR-07…09 done; Go, Jest, e2e and restart CI step of §9 green on the Grafana matrix; SEC-FR-09 note and AUD-FR-04 updated.                                                         |
| 2     | With REG-FR-10: the App Platform `Store`; drafts as an access-controlled resource; drop the envelope after migrating it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  | Same tests green on the new store; envelope removed; REG-FR-07 cross-replica part closed by REG-FR-10.                                                                                                  |

**No feature flag:** a flag back to inline drafts would re-open the leak. **Version skew:** a browser
page left open across the upgrade reads `format: 2` and sees no inline drafts until reload; its writes
carry the old `etag` form and are refused as conflicts, asking for a reload. Mixed-version backends are
handled by the add-only merge (§6.7).

## 13. Dependencies

- **RFC 0004 (#69) phase 1** (ID-token verifier, enforcement client, actions, route table) and its
  **SEC-FR-16** removal of the datasource's `plugins:write`. If RFC 0004 is dismissed, this RFC is
  revised to bring a minimal checker for these checks alone, never a login match.
- `externalServiceAccounts` (already required); the datasource's managed service account.
- Phase 0 results (a), (d) and (e).

## 14. Open questions and decisions

1. **Where do drafts go before REG-FR-10?** Decided: one `secureJsonData` key (§6.1); alternatives 1–4.
2. **How does the datasource authenticate to the app?** Decided: its managed service account holding
   `drafts:read`, checked through RBAC on a verified service-account identity, never by login (T2), and
   only after it loses `plugins:write` (T11).
3. **Should never-published names be private too?** Decided: yes (G1), with residual R3.
4. **Stale decrypted copy: merge or refuse?** Decided: refuse writes and datasource reads; serve user
   reads marked stale (T4, T12).
5. **Should draft activity be visible to non-readers?** Decided: no; separate `draftEtag` (T1), residual R2.
6. **Is `drafts:run` a reader?** Decided: yes; running a draft discloses it anyway (§6.3).
7. **Migration marker?** Decided: envelope presence, add-only merge (§6.7, T10).
8. **Budget value?** Open until phase 0 (d); capped at 1 MiB encoded, gated at four maximum-size drafts.

## 15. Review log

| #   | Reviewer                    | Finding                                                                                                                                                   | Resolution                                                                                                                                                                                                                                   |
| --- | --------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | Security (high)             | Provisioning drops `format`; migration re-runs and the datasource reads inline drafts from org-readable `jsonData`                                        | Envelope presence is the marker; add-only merge; datasource never reads inline drafts (§6.6, §6.7, T9, T10)                                                                                                                                  |
| 2   | Security (high)             | `draftsSeq` missing disables stale detection; `envelope.seq < draftsSeq` locks writes forever                                                             | Missing `draftsSeq` refuses writes then reseeds after the freshness bound; `drafts_seq_ahead` plus audited admin reseed (§6.4)                                                                                                               |
| 3   | Security (medium)           | Datasource could run a stale or replaced draft; draft and published revision not one snapshot                                                             | Internal route returns one snapshot and refuses when stale; no-draft falls back to that snapshot's published revision (§6.6, T12)                                                                                                            |
| 4   | Security (medium)           | Write bound and decode cap disagree; MySQL column may be too small                                                                                        | One constant set for write and decode, draft count limit; phase 0 gate at four maximum-size drafts (§6.1, T7)                                                                                                                                |
| 5   | Security (medium)           | Datasource SA would hold `drafts:read` and `plugins:write` together                                                                                       | Removing `plugins:write` is a prerequisite; SA subject required; uncached; `drafts:read` in RFC 0004's action set (§6.3, T11)                                                                                                                |
| 6   | Security (medium)           | Shared `etag` and `draftsSeq` leak draft activity; never-published names in connections and request logs                                                  | Separate `draftEtag`; residual R2–R4 documented; G1 narrowed to plugin and settings APIs                                                                                                                                                     |
| 7   | Security (low)              | Delete-only role can probe never-published names via `409`                                                                                                | `manifests:delete` counts as a reader; write routes answer non-readers as for a missing name (§6.3)                                                                                                                                          |
| 8   | Security (low)              | `NameFromSettings` trims and strips; doesn't validate                                                                                                     | `checkName` and exact lookup (§6.5)                                                                                                                                                                                                          |
| 9   | Security (low)              | Any route lets a Viewer trigger an SA write                                                                                                               | Kept (waiting for an admin leaves drafts exposed) but single-flight and at most once a minute; marker makes it a no-op after (§6.7)                                                                                                          |
| 10  | Security (low)              | `app.go` logs `err.Error()`; decode errors could carry data                                                                                               | Decode, base64 and JSON errors wrapped without data; tested (T6)                                                                                                                                                                             |
| 11  | System design (high)        | `seq` doesn't stop concurrent writers; G3/REG-FR-15 overclaimed                                                                                           | G3, T4 and REG-FR-15 narrowed to stale copies; RFC 0004 §6.7 lost update stated as covering drafts (§6.2)                                                                                                                                    |
| 12  | System design (high)        | §6.4 and §6.7 conflict after provisioning; migration could replace the envelope                                                                           | Same fix as row 1; add-only merge with "envelope wins" per name                                                                                                                                                                              |
| 13  | System design (high)        | Mixed-version inline drafts deleted; "exactly once" false across replicas                                                                                 | Inline drafts merged into missing slots; migration idempotent, not exactly-once; never write a lower `seq` (§6.4, §6.7)                                                                                                                      |
| 14  | System design (high)        | Provisioning resets `etag`s so every draft becomes an orphan                                                                                              | Drafts matched by `baseRevision`, not `etag` (§6.1, §6.4)                                                                                                                                                                                    |
| 15  | System design (high)        | `DraftStore` covers reads only and is tied to `PluginContext`                                                                                             | One `Store` with `Load`/`Save(Snapshot, expected Version)` (§6.2)                                                                                                                                                                            |
| 16  | System design (medium)      | Same-replica read-your-writes fails                                                                                                                       | Process keeps its last written envelope; phase 0 (c) measures same-replica delay (§6.4)                                                                                                                                                      |
| 17  | System design (medium)      | `etag` ownership: create collision, delete and first publish across halves, editor `expected`                                                             | Existence spans both halves; delete and first publish in one write; combined `etag` for readers (§6.1, §6.8)                                                                                                                                 |
| 18  | System design (medium)      | RFC 0004 interplay: placeholders in `jsonData`, `drafts:run` read semantics, publish blocked by stale, SA identity binding                                | Placeholders in the envelope; `drafts:run` is a reader (decision 6); stale `503` applies to publish too; phase 0 (e) checks SA subject                                                                                                       |
| 19  | System design (medium)      | Budget may be below one draft                                                                                                                             | Phase 0 gate (row 4); lazy decode                                                                                                                                                                                                            |
| 20  | System design (low)         | "Before RFC 0004" reader row can never apply; write responses must include the writer's draft; `pinned` fix unrelated                                     | Row removed; write responses carry the writer's own draft (§6.5); `pinned` a phase 0 check and separate issue (§6.2)                                                                                                                         |
| 21  | System design (consistency) | T9 mapped to migration; AUD-FR-04 vs AUD-FR-02; REG-NFR-04 cited loosely; RFC 0004 decision 6 reversal unrecorded                                         | T9 → REG-FR-14, SEC-FR-09; AUD-FR-04 extended (§6.9); non-goal reworded; amendment to RFC 0004 listed (§3, §6.9)                                                                                                                             |
| 22  | UX (high)                   | Never-published tiles lose description, target, auth, counts and search                                                                                   | `summary` in `GET drafts` (§6.5, §6.8)                                                                                                                                                                                                       |
| 23  | UX (high)                   | Save draft gated by `plugins:write` while the editor can't load the draft: silent overwrite                                                               | Save, Discard and Test need `canEditManifests && canReadDrafts` (§6.8)                                                                                                                                                                       |
| 24  | UX (medium)                 | Disabled "Saved draft" option with a misleading reason for non-readers                                                                                    | Test tab offers Published only (§6.8)                                                                                                                                                                                                        |
| 25  | UX (medium)                 | Orphan buttons unclear; destructive action unconfirmed                                                                                                    | **Keep editing draft** / **Discard draft and load published** with `ConfirmModal` (§8)                                                                                                                                                       |
| 26  | UX (medium/low)             | No loading, partial-failure or stale states; no budget visibility                                                                                         | `LoadingPlaceholder`, warning `Alert`, silent refetch, spinner during retry, 80 % budget warning (§6.8, §8)                                                                                                                                  |
| 27  | Observability (high)        | Metrics had no home: the app process has no collectors or tracer                                                                                          | `pkg/app/metrics.go`, app metrics endpoint, app tracer (§9)                                                                                                                                                                                  |
| 28  | Observability (high)        | Names broke conventions (`_total` gauge, missing `registry_` prefix)                                                                                      | Renamed set with refused-writes reasons, migration counter and fetch histogram (§9)                                                                                                                                                          |
| 29  | Observability (high)        | `inline_draft_ignored` log named possibly never-published manifests                                                                                       | Logs carry counts only; no draft metric has `manifest`/`query` labels (§9, T6)                                                                                                                                                               |
| 30  | Observability (medium/low)  | Spans unnamed; existing log keys; audit vs warnings                                                                                                       | Span names, attributes and `ErrorSource`; existing keys; audit lines separate (§9)                                                                                                                                                           |
| 31  | Testing (high)              | Playwright can't restart Grafana                                                                                                                          | CI step `docker compose restart grafana` plus `@after-restart` spec (§9)                                                                                                                                                                     |
| 32  | Testing (high)              | Two-backend test impossible with the compose file                                                                                                         | Go `-race` test with two `Service` instances and an injected stale envelope; phase 0 (c) manual (§9, §12)                                                                                                                                    |
| 33  | Testing (high)              | REG-FR-12 acceptance fragile, needs data set up                                                                                                           | Canary draft in `beforeAll`; allowlist for `secureJsonFields` (§9, REG-FR-12)                                                                                                                                                                |
| 34  | Testing (medium)            | Name probing, SA path, log capture and downgrade lacked realistic tests                                                                                   | e2e `403` parity and a never-published draft run against `mockapi`; canary log/span capture; Go downgrade test (§9)                                                                                                                          |
| 35  | Testing (low)               | Jest coverage and decode fuzzing                                                                                                                          | `permissionsFrom`, `ManifestsPage`, `TestTab` tests; envelope decode fuzz target (§9)                                                                                                                                                        |
| 36  | Codex (P1, security)        | Migration triggered by "any app route" never runs when a non-reader is first: the browser reads `/settings` directly, which doesn't reach the app backend | Mandatory barrier: every page load calls `POST registry/ensure-migrated` before reading settings; the datasource triggers it on finding inline drafts; operator step and health flag; residual R5; test with a `Viewer` first (§6.7, §7, §9) |
