# RFC 0005: Private drafts — unpublished manifests out of the org-readable app settings

| Field          | Value                                                                                                                                                                                  |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 7)                                                                                                                                                                     |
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
- **Write identity (`draftsVersion`)** — `"<seq>.<random id>"`, written into the envelope and mirrored
  in the published document on every draft-side save,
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
  version it can't prove was removed (§6.7), including across provisioning restarts, mixed-version
  rollouts and downgrades. **G1 holds from cutover**: while a replica of an older version still runs, it
  can write drafts back into `jsonData`, where they are readable as before the upgrade (R6, §7) until the
  next barrier moves them; the upgrade is complete only when no legacy writer remains (§6.7).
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
   known REG-FR-11 limit), which drops `format`, `draftsVersion` and resets `etag`s. Drafts in the envelope
   survive, are not migrated again, and stay attached to their manifests through `baseRevision` (§6.4).
   The missing `draftsVersion` is re-established automatically by the proven-current recovery of §6.4;
   only if phase 0 (h) finds no such proof are draft writes and runs locked until an admin reseeds,
   with a distinct alert and health state (`draftsLocked: "reseed_required"`).

## 6. Proposal

### 6.1 Storage layout

**Published document** (`jsonData.registry`, readable as today):

```json
{
  "format": 2,
  "draftsVersion": "41.9f2c…",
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
- `draftsVersion` mirrors the envelope's write identity (§6.4). It reveals that some draft write happened in the org,
  not which manifest (residual R2, §7).

**Drafts envelope** (`secureJsonData.registryDrafts`, never returned to a browser): base64 of gzip of

```json
{
  "v": 1,
  "seq": 41,
  "drafts": {
    "orders": {
      "draftId": "k3v9…",
      "draftEtag": "d-19a…",
      "baseRevision": 3,
      "baseDigest": "sha256:4be1…",
      "manifest": { "…": "…" },
      "updatedAt": "2026-12-20T20:01:00Z",
      "updatedBy": "alice"
    },
    "payments-new": {
      "draftId": "p8q2…",
      "draftEtag": "d-5c2…",
      "baseRevision": 0,
      "baseDigest": null,
      "manifest": { "…": "…" },
      "updatedAt": "…",
      "updatedBy": "bob"
    }
  },
  "placeholders": { "inventory-next": { "draftId": "x1c7…", "draftEtag": "d-77e…" } },
  "conflicts": {
    "orders": [
      { "digest": "sha256:91c…", "manifest": { "…": "…" }, "updatedAt": "…", "updatedBy": "carol", "source": "inline" }
    ]
  },
  "tombstones": { "old-draft": [{ "digest": "sha256:0aa…", "removedAt": "2026-12-19T10:00:00Z" }] }
}
```

- **Two tags.** A draft has its own `draftEtag`; a published entry keeps its `etag`. Readers' clients
  see one combined tag, `etag` = `<published etag or "-">.<draftEtag or "-">`, so REG-FR-07 checks and
  RFC 0004's publish-by-`etag` keep their meaning: **every write checks both halves** (draft save,
  discard, publish, delete), so a draft save from an editor that read `oldPublished.-` is a conflict once
  someone publishes or restores, and stale published text is never attached to a newer base. Non-readers see only the published `etag`.
- **Existence spans both halves.** `checkEtag` (`pkg/registry/service.go`) treats a name as existing if
  it is in the published document **or** the envelope, so an `etag: null` create can't collide with a
  never-published draft. Delete removes both records in one write; publishing a never-published manifest
  creates its published entry and clears its draft in one write.
- **`placeholders`** hold names that RFC 0004 §6.2 keeps as an empty entry after a never-published draft
  referenced by connections is discarded, each with its own `draftEtag`; they stay out of `jsonData` (G1)
  and are listed to readers by `GET drafts` with `placeholder: true` and their tag, so the
  recreate-and-edit flow RFC 0004 keeps still works.
- **`conflicts`** keep, privately, inline drafts the merge can't place without losing or resurrecting
  something (§6.7); readers see "Another version of this draft was saved by an older version of Entire"
  with **Compare** and **Use this version** (which replaces the live draft or placeholder through a
  normal conditional draft save). **`tombstones`** record the **content digest** of every discarded or
  published draft version per name, so an inline copy is dropped only when it is byte-for-byte what was
  removed. Tombstones are tiny (a digest and a time) and are **not expired by time**; they count
  towards the envelope's byte bounds and, when space runs short, the oldest are dropped first, which
  only ever sends a later replay to `conflicts`, never back into a live slot.
- **`draftId`** is a random, stable ID created with the draft (or placeholder) and kept across saves; it
  names never-published manifests in logs and audit lines (§6.9) and is returned to readers and to the
  datasource (§6.5).
- **Base identity.** `baseRevision` and `baseDigest` (SHA-256 of the published manifest bytes the draft
  started from) identify its base; §6.4 compares both.
- **One key, not one key per draft.** Key names appear in `secureJsonFields`, which the browser does
  receive; per-draft keys would leak never-published names.
- **Bounds (REG-NFR-07), one constant set used for writing and decoding:** each draft ≤
  `manifest.MaxBytes` (256 KiB, `pkg/manifest/format_rules.go`); at most 100 drafts, enforced **only
  when a save creates a new draft name** (migrated legacy drafts beyond 100 stay readable, editable,
  publishable and discardable, and decoding never checks the count, §6.7); decoded envelope ≤
  `draftsDecodedMax`; encoded envelope ≤ `draftsBudget`. Phase 0 (d) measures the
  `plugin_setting.secure_json_data` capacity on SQLite, MySQL and PostgreSQL, accounting for Grafana's
  own encryption and base64; `draftsBudget` is at most a quarter of the smallest capacity and never
  above 1 MiB. **Gate:** if `draftsBudget` can't hold four maximum-size compressed drafts, phase 1
  doesn't start and the RFC is revised. A write over any bound gets `413` `draft_budget`, nothing saved.
  Decoding reads at most `draftsDecodedMax + 1` bytes from the gzip stream and **refuses** (`500`
  `draft_unreadable`, no data in the error) if it got more, before any JSON decoding, so an over-limit
  envelope padded with whitespace can't parse; the encoded size is checked against `draftsBudget`
  before base64 decoding. Anything writable is decodable.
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
  carrying `jsonData` (the published document with the new `draftsVersion`) and
  `secureJsonData.registryDrafts`; Grafana stores both in the same `plugin_setting` row.
- **What this doesn't fix.** Two replicas can still both load `seq` 41 and both save 42; the second save
  drops the first one's change. That is the RFC 0004 §6.7 lost update, unchanged in kind, now also
  covering drafts. RFC 0004's full-set rule (writers hold every write action) still applies until
  REG-FR-10, whose App Platform store implements this same interface with `resourceVersion`
  preconditions.
- **RFC 0007 alignment** (#73, §6.2, §6.9). If RFC 0007 is accepted, this snapshot `Store` becomes the
  settings implementation's **inner layer** behind RFC 0007's operation-level `Store`; the combined
  `etag`'s draft half is RFC 0007's `Expected.Draft`, and every draft write checks both halves (§6.1), as
  RFC 0007 §6.5 makes explicit for its store.
- **Process cache scope.** The read-your-writes envelope and the "highest `seq` seen" watermark (§6.4)
  are keyed by **org ID and the app's settings identity** as well as the write identity, never by the
  identity alone: the identity is publicly readable in `jsonData`, so an admin of org B copying org A's
  identity into B's settings must not reach A's cached envelope. A two-org Go test covers it.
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
- **Prerequisite, made unconditional:** the datasource's `plugins:write` on the app is removed **before**
  it is granted `drafts:read`, so no single token can both read every draft and rewrite the registry or
  the envelope. RFC 0004 removes it only if its phase 0 finds a read-only permission that returns the
  app's `jsonData`; this RFC doesn't depend on that outcome. If such a permission exists, the datasource
  keeps reading published manifests from the settings with it; if not, it reads them from the app's
  `GET internal/manifests/{name}` (published only, same service-account check, action
  `yesoreyeram-entire-app.registry:read`, also granted to no basic role). Phase 0 (e) records which.
- **Every refusal is fail-closed** (no token, unreachable authz API, unknown answer → `403`/`503`, never a
  fallback), matching RFC 0004 T2.
- **Write routes and non-readers.** A write route called by a non-reader for a name that exists only in
  the envelope answers exactly as for a missing name; RFC 0004's full-set rule means such a caller
  can't write anyway.

### 6.4 Stale copies, resets and orphans

The decrypted envelope comes with the request (or from this process's own last write); the published
document and `secureJsonFields` come from the HTTP API. Every save writes a fresh **write identity**
`draftsVersion = "<seq>.<random 128-bit id>"` into both the envelope and `jsonData`, so two different
envelopes saved at the same `seq` are told apart. Snapshot reads, saves and the read-your-writes cache
all require the full identity to match.

| Observed                                                               | Meaning                                                                                 | Behaviour                                                                                                                                                                                                               |
| ---------------------------------------------------------------------- | --------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| identities equal                                                       | consistent                                                                              | proceed                                                                                                                                                                                                                 |
| identities differ (lower `seq`, or same `seq` and different id)        | this copy is not the last write (another replica, or Grafana's settings cache)          | **writes refused** `503` `unavailable` ("Drafts are being updated. Try again in a moment."); user reads served with `stale: true`; the **datasource route refuses** (`503`), so a draft run never uses a replaced draft |
| no decrypted envelope, but `secureJsonFields.registryDrafts` is `true` | this request's copy predates the migration or a later write                             | everything refused as stale; **never** treated as "not migrated yet" (§6.7)                                                                                                                                             |
| `draftsVersion` missing, envelope present                              | `jsonData` replaced without the envelope (provisioning, an old replica, a direct write) | writes **and datasource reads** refused until the **proven-current recovery** below re-mirrors the identity; never after elapsed time alone                                                                             |
| `draftsVersion` present that no envelope has (restore, direct write)   | `jsonData` ahead of every envelope                                                      | as the row above, plus a `drafts_version_unknown` warning                                                                                                                                                               |

- **Proven-current recovery (automatic).** Provisioning and every legacy write drop `draftsVersion`
  (legacy code serialises only `Registry.Manifests`, `pkg/registry/registry.go`, `service.go`), so the
  missing-identity row would otherwise lock drafts after every provisioned restart. The barrier (§6.7)
  re-mirrors `draftsVersion` from the envelope, merging any inline drafts in the same write, **only when
  that envelope is proven current**: the request's `AppInstanceSettings.Updated` equals the settings
  row's update time as the HTTP read reports it (phase 0 (h) confirms Grafana exposes both). `jsonData`
  and `secureJsonData` live in the same row, and a write that omits `secureJsonData` keeps it (phase 0
  (a) gate), so an envelope from the current row is the last envelope written. A delayed request
  carrying an older copy fails the proof and changes nothing. Audited as `reseed-drafts` (count only).
- **If phase 0 (h) finds no such proof**, there is no automatic recovery: draft writes and draft runs
  stay locked, readers see `<Alert severity="error">` "Drafts are locked after a settings reset. An
  administrator must restart Grafana and then unlock drafts." (not the retry message), `GET .../health`
  reports `draftsLocked: "reseed_required"`, and `POST drafts/reseed` (org admin holding every write
  action, audited) re-mirrors the identity once every replica has restarted (which drops all cached
  plugin contexts), as a documented operator procedure. The guarded first migration (§6.7) is the only
  other writer allowed to initialise `draftsVersion`.
- **Read-your-writes.** The process keeps the last envelope it wrote, keyed by org, settings identity and its full write identity (§6.2), and uses
  it when `jsonData` carries that identity and the context copy is older, so two quick saves on one
  replica don't fail. Phase 0 (c) measures Grafana's settings-cache delay on the same replica and across
  replicas.
- **Never write back an older envelope**: a `Save` whose `seq` is lower than any this process has seen,
  or whose identity isn't the one it loaded, is refused.
- **Orphans and provisioning.** Drafts are matched to manifests by name and base identity
  (`baseRevision` and `baseDigest`), never by the published `etag`, which provisioning resets. Readers
  get a notice, and nothing is silently promoted, whenever the base no longer matches the current
  definition: a newer revision ("This draft was started from revision N; revision M has been published
  since."), a rollback or a same-number revision with different content ("The published manifest this
  draft started from has changed."), or a missing base ("The published manifest this draft started
  from no longer exists."). RFC 0004's publish preview shows the change summary against the current
  definition.

### 6.5 App endpoints (`pkg/app/app.go`)

| Route                              | Who                                                                                              | Returns                                                                                                                                                                                                                                              |
| ---------------------------------- | ------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET drafts`                       | draft reader                                                                                     | `{stale, blocked?, usedBytes, budgetBytes, drafts: [{name, draftId, etag, baseRevision, baseChanged, updatedAt, updatedBy, published, placeholder, hasConflicts, legacy, summary: {description, kind, driver, authTypes, queryCount}}]}`, no content |
| `GET manifests/{name}/draft`       | draft reader                                                                                     | `{stale, draftId, etag, baseRevision, baseChanged, manifest, updatedAt, updatedBy, conflicts, legacy}`; `404` `no_draft`; a placeholder answers `{stale, draftId, etag, placeholder: true, conflicts}`                                               |
| `GET internal/manifests/{name}`    | the datasource service account only (only if phase 0 (e) found no read-only settings permission) | the published manifest and revision; `404` `unknown_manifest`                                                                                                                                                                                        |
| `GET internal/drafts/{name}`       | the datasource service account only                                                              | one snapshot: `{draft?: {manifest, draftId, draftEtag}, published?: {manifest, revision}}`; `503` when stale; `409` `migration_blocked` while blocked (§6.7); `404` `unknown_manifest`                                                               |
| `POST drafts/reseed`               | org admin with every write action                                                                | `204`; audited (§6.4)                                                                                                                                                                                                                                |
| `POST registry/ensure-migrated`    | any signed-in user with app access, or the datasource SA                                         | `{migrated}` only; runs the §6.7 migration as the app's service account                                                                                                                                                                              |
| existing `POST manifests/{name}/…` | unchanged (RFC 0004 rules)                                                                       | the published document plus the **writer's own draft for this name, with content** (`ManifestPage.tsx` reads it after a save) and draft metadata for the list; never other drafts' content                                                           |

- Routes are registered from RFC 0004's route table (a non-empty action per route). `POST
registry/ensure-migrated` is an **explicit exception class** in that table, `AppAccessNoInput`, next to
  RFC 0004's `AnySignedInUser` for `GET capabilities`: it requires a verified `X-Grafana-Id` whose subject
  matches `PluginContext.User` and whose namespace matches `PluginContext.OrgID`, `plugins.app:access` on
  this app (or the datasource service account holding `drafts:read`), reads no body, returns only
  `{migrated, blocked}`, and can only run the deterministic §6.7 migration as the app's service account,
  at most once a minute per process. RFC 0004's table is amended to list the class (§6.9).
- Authorization runs **before** any lookup; non-readers always get the same `403` "Only users who can
  change manifests can see unpublished drafts.", so names can't be probed. `{name}` is checked with the
  manifest name rule (`checkName`) and looked up exactly; `NameFromSettings` (which trims and strips
  `@version`) is not used here.
- Responses carry `Cache-Control: no-store`. `summary` lets list tiles and search work for
  never-published manifests without loading content.
- **Both internal routes run the migration barrier first** (§6.7): before answering, they apply the same
  idempotent, single-flight check the `ensure-migrated` route runs, so a datasource on the
  `GET internal/manifests/{name}` path (which never sees `jsonData`) still triggers migration.
- **Legacy reads while blocked.** While migration or a later merge is blocked (§6.7), `GET drafts` and
  `GET manifests/{name}/draft` serve the inline drafts to readers from `jsonData` with `legacy: true`
  (same authorization), so readers can inspect what to publish or discard; `blocked` names the reason.

### 6.6 Datasource (`pkg/plugin/registry.go`, `pkg/plugin/drafts.go`)

- `Resolve(ctx, name, draft=true)` no longer reads `entry.Draft` from the settings document. After
  `queryDraftAccess`/`resourceDraftAccess` (SEC-FR-09, unchanged and checked **first**), it calls
  `GET /api/plugins/yesoreyeram-entire-app/resources/internal/drafts/{name}` with its service account
  token (the same client and response bound as `GrafanaAPI.do`). Its published reads use the settings
  API with a read-only permission or, when phase 0 (e) finds none, `GET internal/manifests/{name}`
  holding `registry:read` (§6.3, §6.9).
- **Draft runs while blocked** get `409` `migration_blocked` from the app and are refused with "Finish
  the upgrade first: publish or discard drafts until they fit."; the datasource never falls back to the
  published revision for a draft run, and never reads inline drafts.
- **One snapshot.** The response carries the draft and the published revision from the same load, so
  RFC 0004 §6.8's byte-identity check and the run use one consistent pair. With no draft, the published
  manifest **from that same response** runs, as `pick` does today.
- Drafts and these snapshots are **never cached** ("drafts never come from a stale copy", registry.md).
  Every resolved draft is re-validated with `manifest.Parse` before it runs (unchanged).
- **Inline drafts are never read** by a version with this change, whatever `format` says: the
  datasource always asks the app, and the app migrates first when needed (§6.7).
- `manifest?draft=true` keeps its check and **its response shape**: the snapshot stays internal, and the
  resource serialises only the selected manifest (the draft, or the snapshot's published revision when
  there is no draft), as `r.Manifest` does today (`pkg/plugin/datasource.go`). The `draftId` goes into
  the run's execution context for log and audit correlation (§6.9), not into the response.

### 6.7 Migration

- **Marker.** The migration marker is the **presence of `registryDrafts`** in `DecryptedSecureJSONData`,
  never `format` (which provisioning and old replicas drop).
- **First migration** (no envelope **and** `secureJsonFields.registryDrafts` absent in the same settings
  read, so a stale context that lacks the envelope can never rebuild it): under the write lock and as the app's service account, the app moves
  every inline `draft` into a new envelope (keeping `updatedAt`, `updatedBy`; `baseRevision` = the
  current revision or 0; new `draftEtag`s), moves never-published entries out of the published document,
  sets `format: 2` and `draftsVersion`, and saves in one POST. Legacy drafts are admitted beyond the
  100-draft limit; if the resulting envelope would exceed **any** byte bound the normal save or decoder
  enforces (`draftsBudget` encoded, `draftsDecodedMax` decoded, or the physical capacity measured in
  phase 0 (d)), the migration does not run: `ensure-migrated` answers `{migrated: false, blocked: "capacity"}`, readers see an `Alert`
  "Finish the upgrade: publish or discard drafts until they fit" with the list, the health check reports
  it, and the drafts stay where they were (exposed exactly as before the upgrade, R5). Nothing is ever
  partly migrated. **While blocked, the registry stays in legacy mode** so readers can actually
  get under the limit: publish, discard and delete keep working on the inline drafts exactly as today
  (same RFC 0004 authorization, one settings write each, no envelope involved), each reducing the
  inline set; **new or growing draft saves are refused** (`409` `migration_blocked`, "Finish the
  upgrade first: publish or discard drafts until they fit."), so exposure can't grow. After every such
  write the barrier re-checks and migrates as soon as the remaining drafts fit. The README's upgrade note gives a pre-upgrade check of the draft total.
- **Later inline drafts** (an envelope exists, but `jsonData` holds drafts again: a mixed-version
  rollout, a downgrade-then-upgrade, a direct write). The merge is **lossless and uses no clocks**
  (`updatedAt` from another replica proves nothing about order). For each inline draft, with `d` its
  content digest:

  | Envelope state for the name                         | Result                                                             |
  | --------------------------------------------------- | ------------------------------------------------------------------ |
  | live draft with digest `d`, or a tombstone with `d` | dropped: it is exactly what is already stored, or what was removed |
  | live draft with another digest                      | kept under `conflicts`                                             |
  | placeholder                                         | kept under `conflicts`; the placeholder stays until a reader picks |
  | tombstones only, none with `d`                      | kept under `conflicts` (never silently resurrected)                |
  | nothing                                             | added as a new draft (new `draftId`, `draftEtag`)                  |

  A reader resolves a conflict with **Use this version** (a normal conditional draft save, replacing the
  live draft or the placeholder) or **Discard** (which tombstones its digest). All inline drafts leave
  `jsonData` in the same write as the merge. An `inline_drafts_merged` log gives counts only.

- **Blocked merge.** If a merge would exceed any envelope byte bound, it doesn't run: the inline drafts
  stay where the legacy writer put them (no wider exposure than that write already caused), the envelope
  is untouched, and the registry enters the same **blocked** state as a blocked first migration,
  `blocked: "capacity"`: readers see both sets (legacy reads, §6.5) with the remediation alert;
  publish, discard and delete work on either set; new or growing saves and draft runs get `409`
  `migration_blocked`; the barrier retries after every write and merges once everything fits.
- **Legacy writers and cutover.** An old replica can write drafts back into `jsonData` at any time
  until it is gone, including text from an editor opened before the upgrade; each such draft is readable
  through the raw settings API until the next barrier merges it (R6). This RFC does not claim G1 while
  legacy writers exist: the upgrade note **requires** finishing the rolling upgrade (every replica on the
  new version) before the confidentiality guarantee applies, and says to avoid editing drafts until
  then. Each merge that finds inline drafts after the first migration is evidence of a legacy writer:
  it logs `legacy_draft_write` (count only), audits it, and `GET .../health` reports
  `legacyWriterSeenAt` so operators can find the replica; readers see `<Alert severity="warning">` "An
  older version of Entire saved drafts in a readable place. Finish upgrading every Grafana server."
  for 24 hours after the last one. The migration's own save is in the RFC 0004 §6.7 lost-update class like every other
  write, but happens once per org: after it, the marker exists.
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
     same route with its service account before resolving. On the `GET internal/manifests/{name}` path
     the datasource never sees `jsonData`, so that **app handler runs the barrier itself** before
     answering (§6.5). Either way dashboards, alerts and recorded queries migrate an org within 30 s of
     the first query after the upgrade, with no visitor at all; both transports are tested without a
     browser.
  3. **Operator step.** The upgrade note in the README and CHANGELOG says to open Entire once after
     upgrading; `GET .../health` on the app reports `draftsMigrated: false` until done.
- **Residual window (R5, §7).** Between the upgrade and the first trigger, a direct
  `GET /api/plugins/yesoreyeram-entire-app/settings` by an API client still returns the inline drafts it
  returned before the upgrade; the upgrade doesn't widen exposure, and any page load or query closes it.
- **Audit.** `action=migrate-drafts count=N` in the AUD-FR-04 format (actor = the app service account,
  org, action, count; no names or content); AUD-FR-04 gains the action (§6.9).
- **Provisioned apps across the upgrade restart.** Where `provisioning/plugins/app.yaml` provisions the
  app, Grafana re-applies its `jsonData` on every start (`provisioning/plugins/app.yaml:1–2`, REG-FR-11),
  so inline drafts are already lost on every restart today, before any plugin code runs. The upgrade
  restart is no different and no plugin-side migration can run first. The upgrade note says to publish
  or export pending drafts before restarting a provisioned Grafana; REG-FR-11 (merge, don't overwrite)
  is the real fix and stays its own requirement. A non-provisioned upgrade restart keeps inline drafts
  until the barrier migrates them (tested).
- **Downgrade.** Older versions read only `jsonData`, so pending drafts are invisible to them but kept;
  drafts they save inline are merged on the next upgrade by the rule above. The README says to publish
  drafts before a downgrade and not to run mixed versions longer than a rollout.

### 6.8 Frontend (`src/shared/registry.ts`, `src/shared/permissions.ts`, pages)

- `Permissions` gains `canReadDrafts` (§6.3, from RFC 0004's capabilities). Save draft and Discard
  draft require `canWriteDrafts && canReadDrafts`; the Test tab's draft target requires
  `canRunDrafts && canReadDrafts` (RFC 0004's separate permissions, so a `drafts:run`-only user can still
  test), so nobody can overwrite or run a draft they can't load.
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
- `docs/requirements/auditability.md` AUD-FR-04 and `docs/requirements/observability.md` OBS-FR-01:
  add `migrate-drafts` and `reseed-drafts`, and the **naming rule** below.
- **Naming rule for logs, audit lines, traces and metrics.** A manifest that has a published revision is
  named as today (its name is public). A manifest that has none is named `unpublished:<draftId>`, where
  `draftId` is a random id stored with the draft and shown to readers in the editor, so audit lines stay
  correlatable without revealing the name. This applies to the existing app audit and error logs
  (`pkg/app/app.go` save, discard, delete), the datasource's query logs and traces for draft runs
  (`pkg/plugin/querylog.go`, `pkg/plugin/tracing.go`), and errors returned to readers keep the real name.
- **Draft runs don't export their targets.** A draft run carries a draft-execution flag in its context;
  outgoing spans and query logs for it omit `http.url`, path and `db.statement`, keeping only the host
  policy decision, status and timing. Transport errors are **replaced by a fixed, target-free
  class** (`dns_error`, `connect_refused`, `connect_timeout`, `tls_error`, `policy_denied`,
  `response_too_large`, `other`) chosen with `errors.As` on the typed cause; no part of the original error
  text is kept, because the causes themselves carry the target (`net.DNSError.Name`, and
  `pkg/netguard/dialer.go` wraps lookups as `resolving <host>: …`). Readers running the draft see the
  same class in the panel error. Published runs are unchanged.
- **`draftId` propagation.** The app returns `draftId` to readers (§6.5) and to the datasource in the
  snapshot; the datasource carries it in the draft run's execution context, so its query logs and spans
  name the run `unpublished:<draftId>`, matching the app's audit lines.
- `src/plugin.json` `roles`: `drafts:read` and `registry:read` (no grants);
  `src/datasource/plugin.json` `iam`: `drafts:read`, plus `registry:read` **when phase 0 (e) selects the
  `internal/manifests` path**, both added only after `plugins:write` is removed (phase 1 order, §12). A
  Go test reads a published manifest through that route with and without `registry:read`.
- RFC 0004: the `AppAccessNoInput` route class (§6.5), `drafts:read` and `registry:read` in its action set, the `drafts:run`-reads note (§6.3) and the
  placeholders (§6.1), recorded in its review log through an amendment.
- README: draft privacy, residual channels, downgrade and mixed-version note, size budget.

## 7. Security considerations

**Assets:** draft content and metadata, never-published names. **Actors:** viewers and editors who can
open the app; draft readers; org admins and `plugins:write` holders (trusted, §4); the datasource
process; another replica; provisioning.

| #   | Threat                                                                                                       | Mitigation                                                                                                                                                                                                                                                           | Requirement          |
| --- | ------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------- |
| T1  | **Non-reader reads drafts** through the settings API, `secureJsonFields`, app or datasource resources.       | Drafts only in one `secureJsonData` key (encrypted at rest, never returned); opaque key name; separate `draftEtag`; routes gated; datasource checks the end user first; canary e2e.                                                                                  | REG-FR-12, REG-FR-13 |
| T2  | **Spoofed service account** reads drafts by naming itself like the datasource's.                             | Verified ID token with a service-account subject; RBAC check of `drafts:read` (granted to no basic role), uncached; no login match.                                                                                                                                  | REG-FR-14            |
| T3  | **Authz outage** opens the draft routes.                                                                     | Fail closed (`503`), no fallback; tests inject each failure.                                                                                                                                                                                                         | REG-FR-14            |
| T4  | **Stale decrypted copy drops another author's draft** when written back.                                     | write identity mirrored in the same row; mismatched, missing or unknown identities refuse writes and datasource reads; reseed only from a proven-current copy; never write a lower `seq`; read-your-writes cache. (Concurrent writers: RFC 0004 §6.7, not this RFC.) | REG-FR-15            |
| T5  | **Name probing** with draft routes or write routes (`404`/`409` vs `403`).                                   | Authorization before lookup; non-readers always get the same answer; delete-only role is a reader.                                                                                                                                                                   | REG-FR-13            |
| T6  | **Leaks in logs, traces, metrics, errors or caches**.                                                        | Draft content and never-published names never logged, traced or labelled; decode and JSON errors wrapped without data; `Cache-Control: no-store`; audit lines carry counts.                                                                                          | REG-NFR-08           |
| T7  | **Storage exhaustion / oversized plugin context**.                                                           | Per-draft, count, decoded and encoded bounds from one constant set; `413 draft_budget`; lazy decode; phase 0 gate on capacity and plugin-context cost.                                                                                                               | REG-NFR-07           |
| T8  | **Decompression bomb** in a tampered envelope.                                                               | Read at most `draftsDecodedMax + 1` bytes and refuse beyond, before JSON decoding; encoded size checked first; fuzzed with padded and bomb inputs.                                                                                                                   | REG-NFR-07           |
| T9  | **Planted draft** via a direct settings write or provisioning runs unreviewed.                               | Only trusted admins can write settings (RFC 0004 T6); every draft re-validated with `manifest.Parse` before it runs; inline drafts never run, only merged into missing slots behind the reader gate.                                                                 | REG-FR-14, SEC-FR-09 |
| T10 | **Migration loses, overwrites or re-exposes drafts** (provisioning reset, mixed versions, concurrent runs).  | Envelope presence is the marker; add-only merge; one POST; stale rules apply; datasource never reads inline drafts; tests for each case.                                                                                                                             | REG-FR-16            |
| T11 | **Datasource over-privilege**: one token reads every draft and rewrites the registry.                        | `plugins:write` removed before `drafts:read` is granted; read-only snapshot route; never cached; the end-user check stays first.                                                                                                                                     | REG-FR-14            |
| T12 | **Stale draft runs**: a test runs a draft that was already replaced (for example pointing at a wrong host).  | The datasource route refuses stale snapshots (`503`); draft and published revision from one load.                                                                                                                                                                    | REG-FR-14            |
| T13 | **Draft targets exported** by outgoing traces, query logs or transport errors of a draft run.                | Draft-execution flag; URL, path and statement omitted; transport errors without the URL; never-published names logged as `unpublished:<draftId>`.                                                                                                                    | REG-NFR-08           |
| T14 | **Legacy drafts stranded in public storage** by a failed or partial migration (over limits, legacy writers). | Legacy drafts exempt from the count limit; all-or-nothing migration and merge against every byte bound; blocked state with legacy reads, visible to readers and health; digest-based, clock-free merge keeps every version privately.                                | REG-FR-16            |
| T15 | **Cross-org cache leak**: a copied public write identity reaches another org's cached envelope.              | Process cache and `seq` watermark keyed by org and settings identity as well as write identity; two-org test.                                                                                                                                                        | REG-FR-15            |
| T16 | **Re-exposure by legacy writers** after migration.                                                           | G1 claimed from cutover only; upgrade note requires draining old replicas; every barrier merges; `legacy_draft_write` audit, health field and reader alert.                                                                                                          | REG-FR-16            |

**Stricter-option decisions taken:** the service-account path is RBAC on a verified identity, not a
name match, even though this RFC then waits for RFC 0004's checker (T2); the datasource loses
`plugins:write` before it may read drafts (T11); one opaque key instead of per-draft keys (T1); stale
writes and stale datasource reads refused rather than merged (T4, T12); a separate `draftEtag` so draft
activity doesn't show in the published document (T1); inline drafts never run (T9).

**Residual risk.**

- R1. Org admins and `plugins:write` holders can overwrite the envelope (not read it through the API).
  Grafana server administrators with database and secret-key access can decrypt it, as they can every
  datasource secret.
- R2. `draftsVersion` in `jsonData` shows that draft writes happen in the org, not which manifest.
- R3. A connection's `jsonData.manifest` names the manifest it follows; a connection created for a
  never-published manifest (RFC 0004 draft-definition mode) shows that name to `datasources:read`
  holders. The connection's creator chose to create it; the README says so.
- R4. Grafana's own HTTP request logs and traces contain route paths (the plugin can't change them), including
  `manifests/{name}/draft`; they are readable by server operators only.
- R5. Until the first migration trigger after an upgrade (§6.7), drafts that were already inline stay
  readable through the raw settings API, as before the upgrade. Any app page load or datasource query
  closes the window. If the migration is blocked by capacity (§6.7) the window lasts until readers
  publish or discard enough drafts; the alert and health check say so.
- R6. While a replica of an older version still runs, drafts it saves are readable through the raw
  settings API until the next barrier merges them (at most one page load or 30 s of datasource reads
  later). Draining old replicas ends this; `legacyWriterSeenAt` shows whether one remains.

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

Logs follow the naming rule of §6.9. Logs use the existing keys (`status`, `durationMs`) and carry counts, never names of never-published
manifests or content: `drafts_seq_stale`, `drafts_seq_reseeded`, `drafts_seq_ahead`,
`inline_drafts_merged`, `draft_budget_refused`. Audit lines (actor, org, action, count) are separate
from these warnings. Spans: `registry.drafts.list`, `registry.draft.get`, `datasource.draft.fetch`, with
`http.route`, `status`, `caller`; errors carry `ErrorSource` (authz outage: plugin; `403`: downstream).

**Testing.**

- Go: envelope encode/decode, bounds, unknown `v`, plus a fuzz target for decode (gzip bomb, truncated
  base64) in `mise run test:fuzz`; the §6.4 table, including read-your-writes, reseed and "never write a
  lower `seq`"; a `-race` test with two `Service` instances on one `httptest` settings API where one gets
  an injected older decrypted envelope (REG-FR-15); migration first-run, add-only merge, a first visitor who is a `Viewer` (the barrier migrates before the settings read returns drafts), a datasource-only trigger with no visitor, provisioning
  replay without `format`/`draftsVersion`, two envelopes saved at the same `seq` with different ids, a stale context without the envelope while `secureJsonFields` shows one, over-capacity legacy drafts, a divergent inline draft and a tombstoned one, concurrent runs; per-route authorization with an injected
  `Checker` (reader, non-reader, delete-only, SA with and without `drafts:read`, a same-named user
  service account, authz outage); same `403` for existing and missing names; downgrade (format-1
  `normalize` reads a format-2 document and loses nothing, then the upgrade re-reads it); log and span
  capture with a canary string in a draft, asserting it appears nowhere (REG-NFR-08); metrics series.
- Go, added in revision 7: the merge table of §6.7 row by row, including an inline draft colliding with a
  placeholder, a replay of a removed version after any amount of time, and a skewed legacy clock (the
  merge must not read `updatedAt`); a blocked merge after the first migration; both byte bounds blocking
  migration; a 101-draft migrated envelope that decodes, saves and publishes; a padded over-limit
  envelope refused before JSON decoding; proven-current recovery after a legacy write and after a
  provisioning replay, and the lockout path without proof; a two-org cache test with a copied write
  identity; the barrier triggered from `GET internal/manifests/{name}` with no browser; legacy reads and
  `409 migration_blocked` draft runs while blocked; `manifest?draft=true` returning a bare manifest;
  DNS, connection-refused and TLS failures of a draft run against canary hosts producing only the fixed
  error class; `draftId` in the reader responses, the snapshot and the draft run's logs.
- Jest: `normalize` drops inline drafts on `format >= 2`; `permissionsFrom` for `canReadDrafts`;
  `ManifestsPage` with summary-only tiles and a failed draft load; `TestTab` without the draft option.
- e2e (Playwright, docker-compose, which already enables `externalServiceAccounts`): `beforeAll` an
  admin saves a never-published draft with a unique name and a canary string (cleaned up after);
  then, as a `Viewer` and an `Editor` (`createUser`, as in `tests/readOnly.spec.ts`), the settings
  response contains neither, `secureJsonFields` keys are a subset of an allowlist, `GET drafts` and both
  `GET manifests/{existing|missing}/draft` return the same `403` body; the admin runs the never-published
  draft against `mockapi` from the Test tab and it succeeds (the service-account path end to end).
- CI step: `docker compose restart grafana`, then a Playwright spec tagged `@after-restart` checks the
  canary draft survived provisioning and is not in `jsonData`, then **saves and runs** it (proving the
  identity was recovered after provisioning dropped it).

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

**Cons:** depends on RFC 0004 phase 1; an extra app round trip for each datasource draft run; a
size budget smaller than the published document's, and possibly too small on some databases (phase 0
gate); stale-copy refusals can make a save wait; downgrades hide pending drafts until the next upgrade;
residual channels R2–R4.

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | Definition of done                                                                                                                                                                                                                                                                                                                                                                            |
| ----- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | Spike on Grafana 13.2 and newest (`docker-compose.yaml`), SQLite, MySQL and PostgreSQL: (a) `POST .../settings` merges `secureJsonData` keys and keeps them when a request omits `secureJsonData`; (b) what omitting `jsonData` or `pinned` resets; (c) freshness of `DecryptedSecureJSONData` after a write, on the same replica and another (manual two-replica setup with a shared database); (d) `secure_json_data` capacity and the resulting `draftsBudget`; (e) a plugin-declared action with no grants can be held through `iam.permissions` and evaluated by the enforcement client, and `X-Grafana-Id` reaches the app with a service-account subject on the datasource's calls; (f) plugin-context cost of a budget-sized envelope; (g) whether provisioning `apps:` touches `secureJsonData`; (h) whether the app's `AppInstanceSettings.Updated` and the settings HTTP read expose the same update time (verified reseed). | Results table in this RFC, §14 updated, no product code. **Gate:** if (a) or (e) fails, if provisioning (g) clears or rewrites `registryDrafts`, or if `draftsBudget` can't hold four maximum-size compressed drafts, phase 1 doesn't start and the RFC is revised. (e) also records whether a read-only permission returns the app's `jsonData`; either answer lets phase 1 go ahead (§6.3). |
| 1     | After RFC 0004 phase 1 (checker, ID-token verifier). **This phase owns the datasource's `plugins:write` removal**, in this order: (1) ship the published-read path phase 0 (e) selected (read-only permission or `GET internal/manifests/{name}` with `registry:read`) and switch the datasource to it; (2) remove `plugins:write` from `src/datasource/plugin.json`; (3) grant `drafts:read`. Then `Store`, envelope, `seq` rules, migration, app routes, datasource snapshot fetch, frontend reader gating, app metrics and tracer, logs, docs.                                                                                                                                                                                                                                                                                                                                                                                       | REG-FR-12…16 and REG-NFR-07…09 done; Go, Jest, e2e and restart CI step of §9 green on the Grafana matrix; SEC-FR-09 note and AUD-FR-04 updated.                                                                                                                                                                                                                                               |
| 2     | With REG-FR-10 (RFC 0007 if accepted): the App Platform `Store`; drafts as RFC 0007's encrypted `ManifestDraft` objects; drop the envelope after migrating it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | Same tests green on the new store; envelope removed; REG-FR-07 cross-replica part closed by REG-FR-10.                                                                                                                                                                                                                                                                                        |

**No feature flag:** a flag back to inline drafts would re-open the leak. **Version skew:** a browser
page left open across the upgrade reads `format: 2` and sees no inline drafts until reload; its writes
carry the old `etag` form and are refused as conflicts, asking for a reload. Mixed-version backends are
handled by the add-only merge (§6.7).

## 13. Dependencies

- **RFC 0004 (#69) phase 1** (ID-token verifier, enforcement client, actions, route table). The
  datasource's `plugins:write` removal (RFC 0004 SEC-FR-16, which RFC 0004 makes conditional on its phase 2) is **done by this RFC's phase 1** when it hasn't happened yet, so this RFC never waits on that
  condition (§12). If RFC 0004 is dismissed, this RFC is revised to bring a minimal checker for these
  checks alone, never a login match.
- `externalServiceAccounts` (already required); the datasource's managed service account.
- Phase 0 results (a), (d), (e), (g) and (h).
- RFC 0007 (#73), if accepted: §6.2's snapshot `Store` becomes its settings store's inner layer, and
  phase 2 below maps drafts to its encrypted `ManifestDraft` kind (keyed-hash object names, names inside
  the ciphertext), which keeps the at-rest and never-published-name properties.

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
9. **How are legacy inline drafts ordered against envelope changes?** Decided: by content digest, never
   by clock; anything the merge can't place goes to `conflicts`; tombstones don't expire by time (§6.7).
10. **Is G1 claimed during a mixed-version rollout?** Decided: no; from cutover only, with detection (R6,
    T16), rather than an unenforceable promise.

## 15. Review log

| #   | Reviewer                             | Finding                                                                                                                                                   | Resolution                                                                                                                                                                                                                                     |
| --- | ------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | Security (high)                      | Provisioning drops `format`; migration re-runs and the datasource reads inline drafts from org-readable `jsonData`                                        | Envelope presence is the marker; add-only merge; datasource never reads inline drafts (§6.6, §6.7, T9, T10)                                                                                                                                    |
| 2   | Security (high)                      | `draftsSeq` missing disables stale detection; `envelope.seq < draftsSeq` locks writes forever                                                             | Missing `draftsSeq` refuses writes then reseeds after the freshness bound; `drafts_seq_ahead` plus audited admin reseed (§6.4)                                                                                                                 |
| 3   | Security (medium)                    | Datasource could run a stale or replaced draft; draft and published revision not one snapshot                                                             | Internal route returns one snapshot and refuses when stale; no-draft falls back to that snapshot's published revision (§6.6, T12)                                                                                                              |
| 4   | Security (medium)                    | Write bound and decode cap disagree; MySQL column may be too small                                                                                        | One constant set for write and decode, draft count limit; phase 0 gate at four maximum-size drafts (§6.1, T7)                                                                                                                                  |
| 5   | Security (medium)                    | Datasource SA would hold `drafts:read` and `plugins:write` together                                                                                       | Removing `plugins:write` is a prerequisite; SA subject required; uncached; `drafts:read` in RFC 0004's action set (§6.3, T11)                                                                                                                  |
| 6   | Security (medium)                    | Shared `etag` and `draftsSeq` leak draft activity; never-published names in connections and request logs                                                  | Separate `draftEtag`; residual R2–R4 documented; G1 narrowed to plugin and settings APIs                                                                                                                                                       |
| 7   | Security (low)                       | Delete-only role can probe never-published names via `409`                                                                                                | `manifests:delete` counts as a reader; write routes answer non-readers as for a missing name (§6.3)                                                                                                                                            |
| 8   | Security (low)                       | `NameFromSettings` trims and strips; doesn't validate                                                                                                     | `checkName` and exact lookup (§6.5)                                                                                                                                                                                                            |
| 9   | Security (low)                       | Any route lets a Viewer trigger an SA write                                                                                                               | Kept (waiting for an admin leaves drafts exposed) but single-flight and at most once a minute; marker makes it a no-op after (§6.7)                                                                                                            |
| 10  | Security (low)                       | `app.go` logs `err.Error()`; decode errors could carry data                                                                                               | Decode, base64 and JSON errors wrapped without data; tested (T6)                                                                                                                                                                               |
| 11  | System design (high)                 | `seq` doesn't stop concurrent writers; G3/REG-FR-15 overclaimed                                                                                           | G3, T4 and REG-FR-15 narrowed to stale copies; RFC 0004 §6.7 lost update stated as covering drafts (§6.2)                                                                                                                                      |
| 12  | System design (high)                 | §6.4 and §6.7 conflict after provisioning; migration could replace the envelope                                                                           | Same fix as row 1; add-only merge with "envelope wins" per name                                                                                                                                                                                |
| 13  | System design (high)                 | Mixed-version inline drafts deleted; "exactly once" false across replicas                                                                                 | Inline drafts merged into missing slots; migration idempotent, not exactly-once; never write a lower `seq` (§6.4, §6.7)                                                                                                                        |
| 14  | System design (high)                 | Provisioning resets `etag`s so every draft becomes an orphan                                                                                              | Drafts matched by `baseRevision`, not `etag` (§6.1, §6.4)                                                                                                                                                                                      |
| 15  | System design (high)                 | `DraftStore` covers reads only and is tied to `PluginContext`                                                                                             | One `Store` with `Load`/`Save(Snapshot, expected Version)` (§6.2)                                                                                                                                                                              |
| 16  | System design (medium)               | Same-replica read-your-writes fails                                                                                                                       | Process keeps its last written envelope; phase 0 (c) measures same-replica delay (§6.4)                                                                                                                                                        |
| 17  | System design (medium)               | `etag` ownership: create collision, delete and first publish across halves, editor `expected`                                                             | Existence spans both halves; delete and first publish in one write; combined `etag` for readers (§6.1, §6.8)                                                                                                                                   |
| 18  | System design (medium)               | RFC 0004 interplay: placeholders in `jsonData`, `drafts:run` read semantics, publish blocked by stale, SA identity binding                                | Placeholders in the envelope; `drafts:run` is a reader (decision 6); stale `503` applies to publish too; phase 0 (e) checks SA subject                                                                                                         |
| 19  | System design (medium)               | Budget may be below one draft                                                                                                                             | Phase 0 gate (row 4); lazy decode                                                                                                                                                                                                              |
| 20  | System design (low)                  | "Before RFC 0004" reader row can never apply; write responses must include the writer's draft; `pinned` fix unrelated                                     | Row removed; write responses carry the writer's own draft (§6.5); `pinned` a phase 0 check and separate issue (§6.2)                                                                                                                           |
| 21  | System design (consistency)          | T9 mapped to migration; AUD-FR-04 vs AUD-FR-02; REG-NFR-04 cited loosely; RFC 0004 decision 6 reversal unrecorded                                         | T9 → REG-FR-14, SEC-FR-09; AUD-FR-04 extended (§6.9); non-goal reworded; amendment to RFC 0004 listed (§3, §6.9)                                                                                                                               |
| 22  | UX (high)                            | Never-published tiles lose description, target, auth, counts and search                                                                                   | `summary` in `GET drafts` (§6.5, §6.8)                                                                                                                                                                                                         |
| 23  | UX (high)                            | Save draft gated by `plugins:write` while the editor can't load the draft: silent overwrite                                                               | Save, Discard and Test need `canEditManifests && canReadDrafts` (§6.8)                                                                                                                                                                         |
| 24  | UX (medium)                          | Disabled "Saved draft" option with a misleading reason for non-readers                                                                                    | Test tab offers Published only (§6.8)                                                                                                                                                                                                          |
| 25  | UX (medium)                          | Orphan buttons unclear; destructive action unconfirmed                                                                                                    | **Keep editing draft** / **Discard draft and load published** with `ConfirmModal` (§8)                                                                                                                                                         |
| 26  | UX (medium/low)                      | No loading, partial-failure or stale states; no budget visibility                                                                                         | `LoadingPlaceholder`, warning `Alert`, silent refetch, spinner during retry, 80 % budget warning (§6.8, §8)                                                                                                                                    |
| 27  | Observability (high)                 | Metrics had no home: the app process has no collectors or tracer                                                                                          | `pkg/app/metrics.go`, app metrics endpoint, app tracer (§9)                                                                                                                                                                                    |
| 28  | Observability (high)                 | Names broke conventions (`_total` gauge, missing `registry_` prefix)                                                                                      | Renamed set with refused-writes reasons, migration counter and fetch histogram (§9)                                                                                                                                                            |
| 29  | Observability (high)                 | `inline_draft_ignored` log named possibly never-published manifests                                                                                       | Logs carry counts only; no draft metric has `manifest`/`query` labels (§9, T6)                                                                                                                                                                 |
| 30  | Observability (medium/low)           | Spans unnamed; existing log keys; audit vs warnings                                                                                                       | Span names, attributes and `ErrorSource`; existing keys; audit lines separate (§9)                                                                                                                                                             |
| 31  | Testing (high)                       | Playwright can't restart Grafana                                                                                                                          | CI step `docker compose restart grafana` plus `@after-restart` spec (§9)                                                                                                                                                                       |
| 32  | Testing (high)                       | Two-backend test impossible with the compose file                                                                                                         | Go `-race` test with two `Service` instances and an injected stale envelope; phase 0 (c) manual (§9, §12)                                                                                                                                      |
| 33  | Testing (high)                       | REG-FR-12 acceptance fragile, needs data set up                                                                                                           | Canary draft in `beforeAll`; allowlist for `secureJsonFields` (§9, REG-FR-12)                                                                                                                                                                  |
| 34  | Testing (medium)                     | Name probing, SA path, log capture and downgrade lacked realistic tests                                                                                   | e2e `403` parity and a never-published draft run against `mockapi`; canary log/span capture; Go downgrade test (§9)                                                                                                                            |
| 35  | Testing (low)                        | Jest coverage and decode fuzzing                                                                                                                          | `permissionsFrom`, `ManifestsPage`, `TestTab` tests; envelope decode fuzz target (§9)                                                                                                                                                          |
| 36  | Codex (P1, security)                 | Migration triggered by "any app route" never runs when a non-reader is first: the browser reads `/settings` directly, which doesn't reach the app backend | Mandatory barrier: every page load calls `POST registry/ensure-migrated` before reading settings; the datasource triggers it on finding inline drafts; operator step and health flag; residual R5; test with a `Viewer` first (§6.7, §7, §9)   |
| 37  | Copilot (security)                   | Never-published names in existing audit, error, query logs and traces; AUD-FR-04 and OBS-FR-01 require names                                              | Naming rule `unpublished:<draftId>` for every log, audit line, trace and metric; AUD-FR-04 and OBS-FR-01 amended; lifecycle canary test (§6.9, REG-NFR-08)                                                                                     |
| 38  | Copilot (P2)                         | Draft saves checked only the draft half; a concurrent publish is missed                                                                                   | Every write checks both halves (§6.1)                                                                                                                                                                                                          |
| 39  | Copilot (P2)                         | Placeholders unreachable by readers                                                                                                                       | Placeholders carry a `draftEtag` and are listed and loadable by readers (§6.1, §6.5)                                                                                                                                                           |
| 40  | Copilot (security)                   | Datasource `plugins:write` removal depended on an RFC 0004 phase 0 outcome with no failure path                                                           | Removal unconditional; published reads go through `GET internal/manifests/{name}` when no read-only permission exists (§6.3, §6.5, §12)                                                                                                        |
| 41  | Copilot (security)                   | Two envelopes saved at the same `seq` are indistinguishable                                                                                               | Write identity `seq.<random id>` mirrored and required everywhere (§6.4)                                                                                                                                                                       |
| 42  | Copilot (security)                   | Missing `draftsSeq`: elapsed-time reseed can promote an older copy; datasource reads not refused                                                          | Datasource reads refused too; reseed only from a proven-current copy (phase 0 (h)) or after restarting every replica (§6.4)                                                                                                                    |
| 43  | Copilot (medium)                     | Revision-number comparison misses rollbacks, same-number rewrites and missing bases                                                                       | `baseDigest` plus `baseRevision`; notices for each case (§6.1, §6.4)                                                                                                                                                                           |
| 44  | Copilot (P2)                         | Single-draft response lacked the stale flag                                                                                                               | `stale` (and `baseChanged`, `conflicts`) added (§6.5)                                                                                                                                                                                          |
| 45  | Copilot (security)                   | A stale context without the envelope could rebuild it and overwrite migrated drafts                                                                       | Absence cross-checked with `secureJsonFields.registryDrafts`; only the guarded first migration initialises the identity (§6.4, §6.7)                                                                                                           |
| 46  | Copilot (security)                   | Over-limit legacy drafts make migration fail and stay public                                                                                              | Migration admits legacy drafts beyond the count limit; over physical capacity it doesn't run, readers get a remediation alert, nothing is partly migrated; pre-upgrade check (§6.7, R5)                                                        |
| 47  | Copilot (medium)                     | Add-only merge drops divergent inline edits and resurrects discarded drafts                                                                               | Divergent versions kept privately under `conflicts`; 30-day tombstones (§6.1, §6.7)                                                                                                                                                            |
| 48  | Copilot (security)                   | Settings reads bypass app routes; legacy writers re-expose drafts; non-writer-triggered migration can overwrite                                           | Barrier kept (row 36); legacy writers drained by the upgrade note and picked up losslessly; the migration save is one write per org in the RFC 0004 §6.7 class; capacity-blocked state explicit (§6.7). Thread left for the reviewer and owner |
| 49  | Copilot (medium)                     | Save/Discard/Test gated on `canEditManifests` blocks `drafts:run`-only users                                                                              | `canWriteDrafts`/`canRunDrafts` each combined with `canReadDrafts` (§6.8)                                                                                                                                                                      |
| 50  | Copilot (security)                   | Draft-run traces and transport errors export the draft's host and path                                                                                    | Draft-execution flag; spans and query logs omit URL, path and statement; URL dropped from transport errors; canary run test (§6.9, REG-NFR-08)                                                                                                 |
| 51  | Copilot (medium)                     | Provisioning preserving the envelope was measured but not a gate                                                                                          | Phase 0 gate (g) (§12)                                                                                                                                                                                                                         |
| 52  | Copilot (comment on b8f4a6d, medium) | Provisioning re-applies `jsonData` on the upgrade restart and erases legacy inline drafts before migration                                                | Pre-existing on every restart today (REG-FR-11), not widened; upgrade note to publish or export before restarting a provisioned Grafana; non-provisioned upgrade restart tested (§6.7)                                                         |
| 53  | Copilot (comment on b8f4a6d, design) | `ensure-migrated` open to viewers and the datasource SA conflicts with RFC 0004's route table                                                             | Explicit `AppAccessNoInput` route class with identity, org and app-access checks, no input, boolean output; RFC 0004 table amendment listed (§6.5, §6.9)                                                                                       |
| 54  | Codex (P2)                           | Capacity-blocked migration directs users to publish or discard, but those writes go through the envelope store and would fail too                         | While blocked the registry stays in legacy mode: publish, discard and delete work on inline drafts as today, new or growing saves get `409 migration_blocked`, and the barrier migrates once the rest fits (§6.7)                              |
| 55  | Codex (P2)                           | Inline draft colliding with a placeholder after a discard is neither added nor kept, then removed from `jsonData`                                         | Clock-free merge table: a placeholder collision goes to `conflicts`, the placeholder stays until a reader picks (§6.7); test                                                                                                                   |
| 56  | Copilot (medium)                     | REG-FR-16 "keep every draft" contradicts the merge: inline edits dropped, discarded drafts resurrected                                                    | Merge by content digest: only exact matches of stored or removed versions are dropped; tombstoned names go to `conflicts`, never back into a live slot (§6.1, §6.7); REG-FR-16 reworded                                                        |
| 57  | Copilot (P1, security)               | Old replicas can re-expose drafts after migration; R5 covers only the first window                                                                        | G1 claimed from cutover only (G4); upgrade note requires draining old replicas; `legacy_draft_write` audit, `legacyWriterSeenAt` health field and reader alert; R6 and T16 (§6.7, §7). Thread left for the reviewer and owner                  |
| 58  | Copilot (security)                   | AUD-FR-04 names vs REG-NFR-08; existing emitters log never-published names                                                                                | Already fixed in revision 6 (row 37, naming rule §6.9); revision 7 adds `draftId` propagation to the datasource (row 65). Thread left for the reviewer                                                                                         |
| 59  | Copilot (medium)                     | Placeholders unreachable by readers; recreate flow breaks                                                                                                 | Already fixed in revision 6 (row 39); revision 7 adds `draftId` and `conflicts` to placeholder answers (§6.5)                                                                                                                                  |
| 60  | Copilot (P2)                         | `manifest?draft=true` would change shape to `{draft, published}`                                                                                          | Snapshot stays internal; the resource serialises only the selected manifest as today (§6.6)                                                                                                                                                    |
| 61  | Copilot (security)                   | `io.LimitReader` hides overflow; padded JSON parses                                                                                                       | Read `draftsDecodedMax + 1` and refuse above; encoded size checked first; padded-envelope regression and fuzz cases (§6.1, T8)                                                                                                                 |
| 62  | Copilot (medium)                     | 100-draft limit in REG-NFR-07 rejects migrated 101-draft envelopes                                                                                        | Count limit only when a save creates a new name; never on decode (§6.1, REG-NFR-07)                                                                                                                                                            |
| 63  | Copilot (security)                   | Provisioning drops `draftsVersion` every restart, locking drafts until an admin reseeds                                                                   | Automatic proven-current recovery in the barrier; without proof, a distinct alert and `draftsLocked` health state; use case 6 and the after-restart test save and run a draft (§5, §6.4, §9)                                                   |
| 64  | Copilot (security)                   | Process cache keyed by a public write identity leaks across orgs                                                                                          | Cache and watermark keyed by org and settings identity; two-org test; T15 (§6.2, §6.4)                                                                                                                                                         |
| 65  | Copilot (medium)                     | `draftId` not returned to readers or the datasource                                                                                                       | Returned in both draft routes and the snapshot, stored in the examples, propagated into the run context (§6.1, §6.5, §6.9)                                                                                                                     |
| 66  | Copilot (security)                   | Capacity check misses envelopes over `draftsBudget` or `draftsDecodedMax`                                                                                 | Every byte bound blocks migration and merge (§6.7); REG-FR-16 updated; tests for both bounds                                                                                                                                                   |
| 67  | Copilot (medium)                     | Blocked state has no reader access to inline drafts; draft runs fall back silently                                                                        | Legacy reads with `legacy: true` and `blocked`; draft runs get `409 migration_blocked`, never a published fallback (§6.5, §6.6)                                                                                                                |
| 68  | Copilot (security)                   | Legacy writes drop `draftsVersion`, so the merge is refused and inline drafts stay public                                                                 | Same proven-current recovery as row 63, merging in the same write; test with a legacy write that removes the mirror (§6.4, §6.7)                                                                                                               |
| 69  | Copilot (security)                   | Tombstone timestamps can't order legacy edits (clock skew; 30-day expiry)                                                                                 | Merge uses content digests, never clocks; tombstones never expire by time, oldest dropped only for space, which sends replays to `conflicts` (§6.1, §6.7)                                                                                      |
| 70  | Copilot (medium)                     | A later merge over the byte limits fails and leaves inline copies public with no cleanup mode                                                             | Blocked-merge state: both sets kept, legacy reads, publish/discard/delete allowed, saves and runs refused, retried after every write (§6.7)                                                                                                    |
| 71  | Copilot (medium)                     | Newer inline draft for a placeholder-only name is lost                                                                                                    | Same as row 55                                                                                                                                                                                                                                 |
| 72  | Copilot (security)                   | `internal/manifests` path never sees `jsonData`, so dashboard-only orgs never migrate                                                                     | Both internal app handlers run the barrier before answering; tested without a browser on both transports (§6.5, §6.7)                                                                                                                          |
| 73  | Copilot (security)                   | Unwrapped `url.Error` still carries the host (`net.DNSError`, `pkg/netguard/dialer.go`)                                                                   | Transport errors replaced by a fixed, target-free class; canary DNS, connection and TLS tests (§6.9)                                                                                                                                           |
| 74  | Copilot (medium)                     | Fallback route needs `registry:read` but the datasource isn't granted it                                                                                  | `registry:read` granted when phase 0 (e) selects that path; Go test (§6.9)                                                                                                                                                                     |
| 75  | Copilot (design)                     | Waiting for RFC 0004 phase 2 to remove `plugins:write` blocks this RFC                                                                                    | Phase 1 owns the removal: switch reads, remove write, then grant `drafts:read` (§12, §13); RFC 0004 cross-check to be recorded on #69                                                                                                          |
| 76  | RFC 0007 cross-check (#73)           | 0007 §6.2/§6.5/§6.9 need 0005 to name its inner-layer role, both-halves checks and phase 2 mapping                                                        | §6.2 RFC 0007 alignment; §13 dependency; phase 2 maps drafts to `ManifestDraft`                                                                                                                                                                |
