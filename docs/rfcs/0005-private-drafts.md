# RFC 0005: Private drafts — unpublished manifests out of the org-readable app settings

| Field          | Value                                                                                                                                                                                                                                                           |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 9)                                                                                                                                                                                                                                              |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                                                               |
| Created        | 2026-12-20                                                                                                                                                                                                                                                      |
| Area           | security, registry, ui                                                                                                                                                                                                                                          |
| Requirements   | [registry.md](../requirements/registry.md) `REG-FR-12`…`REG-FR-16`, `REG-NFR-07`…`REG-NFR-09`, all `Proposed (RFC 0005)`                                                                                                                                        |
| Related        | SEC-FR-09, REG-FR-02, REG-FR-03, REG-FR-07, REG-FR-08, REG-FR-10, REG-FR-11, REG-NFR-01, REG-NFR-04, AUD-FR-02, AUD-FR-04, OBS-NFR-01; RFC 0004 (#69) §1, §6.2, §6.3, §6.4, §6.5, §6.6, §6.7, §6.8, decision 6; RFC 0006 (#72) §6.2; RFC 0007 (#73) §6.2, §6.5a |
| Backlog item   | `RFC backlog` epic (#70): "Drafts out of `jsonData`"                                                                                                                                                                                                            |
| Decision owner | Repository owner                                                                                                                                                                                                                                                |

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
definitions and history stay in `jsonData`, readable as today. Phase 1 ships after RFC 0004 phase 2,
which removes the datasource's `plugins:write` on the app; in RFC 0004's fallback case phase 1 **is**
RFC 0004's release B, which removes `plugins:write` and adds `drafts:read` together, and may only be
installed after release A (RFC 0004 phase 2) is fully rolled out, a required upgrade stop (§12).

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
  next full-set write moves them. **Cutover** is complete only when a full-set write made after every
  legacy replica and in-flight legacy write was drained leaves no inline draft in `jsonData`, and none
  recurs after a restart (provisioning sources, §6.7); health reports it.
  Until the first full-set write after the upgrade, inline drafts stay where they were (R5).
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
5. **Upgrade.** An org with five pending drafts upgrades; the first page load (or registry write) by a
   user who holds every registry write action migrates them inside that user's own write request
   (§6.7); the audit log has one `migrate-drafts` line with the count; the settings document no longer
   contains them.
6. **Grafana restart with provisioning.** `provisioning/plugins/app.yaml` re-applies `jsonData` (the
   known REG-FR-11 limit), which drops `format`, `draftsVersion` and resets `etag`s. Drafts in the envelope
   survive, are not migrated again, and stay attached to their manifests through `baseRevision` (§6.4).
   The missing `draftsVersion` is re-established automatically by the proven-current recovery of §6.4,
   on the next page load or registry write by a full-set writer (§6.7); until then draft writes and runs
   wait;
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
  "placeholders": {
    "inventory-next": { "draftId": "x1c7…", "draftEtag": "d-77e…", "origin": "connections" },
    "old-draft": { "draftId": "m4t0…", "draftEtag": "d-0b1…", "origin": "conflict" }
  },
  "conflicts": {
    "orders": [
      {
        "conflictId": "c-2hq…",
        "digest": "sha256:91c…",
        "manifest": { "…": "…" },
        "updatedAt": "…",
        "updatedBy": "carol",
        "source": "inline"
      }
    ]
  },
  "tombstones": { "old-draft": [{ "digest": "sha256:0aa…", "removedAt": "2026-12-19T10:00:00Z" }] },
  "removedFilter": "AAAQ…"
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
  referenced by connections is discarded (`origin: "connections"`), and names whose only record is a
  retained conflict (`origin: "conflict"`, §6.7), each with its own `draftId` and `draftEtag`; they stay
  out of `jsonData` (G1) and are listed to readers by `GET drafts` with `placeholder: true` and their tag,
  so the recreate-and-edit flow RFC 0004 keeps still works and every retained conflict has a name a
  reader can list, load and resolve with the normal conditional contracts. A `conflict` placeholder is
  removed in the same write as the last conflict under its name (by **Use this version**, which turns it
  into a live draft, or by **Discard**).
- **`conflicts`** keep, privately, inline drafts the merge can't place without losing or resurrecting
  something (§6.7). Each has a random, stable **`conflictId`**, so two retained copies under one name are
  always addressed separately; readers see "Another version of this draft was saved by an older version
  of Entire" with **Compare**, **Use this version** and **Discard** (§6.5, each conditional on the
  name's combined `etag` and the `conflictId`). **`tombstones`** record the **content digest** of every
  draft version that any write removes, per name: discard, publish, **delete** (the live draft and
  every retained conflict under the name), **Discard** of a conflict, and the removal of an inline
  draft in legacy or blocked mode (§6.7). A delete or discard that removes a name with no digest to
  record (a placeholder only) adds the name to `removedFilter` (below) in the same write. So an inline
  copy is dropped only when it is byte-for-byte what was removed, and no removal leaves a name without
  evidence. Tombstones are tiny (a digest and a time) and are **not expired by time**; they count
  towards the envelope's byte bounds and, when space runs short, the oldest digests are dropped first.
  **Removal evidence is never dropped entirely, and never grows without bound:** when the last digest
  of a name with no live draft or placeholder is evicted, the name is added to **`removedFilter`** in
  the same write: a fixed-size Bloom filter (16 KiB, 7 hash functions derived from SHA-256 of the
  name, so about 13,600 names at a 1 % false-positive rate) that is never cleared and costs the same
  bytes whether it holds one name or many. The merge treats a name the filter reports like a name with
  tombstones and no matching digest (§6.7), so a later replay of that name goes to `conflicts`, never
  back into a live slot. The filter has no false negatives; a false positive only sends a new inline
  draft to `conflicts` (lossless, resolved by a reader), never drops or resurrects anything, so removal
  markers can't exhaust the budget and need no compaction. Its worst-case encoded size (a full,
  incompressible filter: about 22 KiB after base64) is reserved inside `draftsBudget` from the first
  envelope on. Tests: a budget dominated by removals stays constant; a
  name evicted from tombstones and replayed goes to `conflicts`; delete followed by a replay of the
  deleted draft, of a retained conflict and of a placeholder-only name.
- **`contributors`** (RFC 0006 (#72) §6.2), when present on a draft, are stored inside the draft's record
  in the envelope and carried **unchanged** by every path of this RFC that moves a draft between records
  (proven-current recovery, the envelope-to-envelope parts of the merge, phase 2's move to
  `ManifestDraft`). Paths that create a draft from inline data (first migration, merge into an empty slot,
  retained conflicts) leave it **absent**, because legacy inline drafts never carry it; RFC 0006 reads an
  absent set as `"unknown"` (fail closed). **Use this version** stores `"unknown"` together with the
  caller RFC 0006 adds.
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
  above **1.5 MiB** (raised from 1 MiB in revision 9: four maximum-size drafts don't fit in 1 MiB in the
  worst case). **Worst-case workload:** four 256 KiB manifests whose descriptions and SQL text are
  random printable characters (poorly compressible; a standard-library check of such shapes gave
  1,156,184 encoded bytes), plus the `removedFilter` reservation, plus 100 tombstones; the spike's
  fixture set is these files, not compressible examples. **Gate:** if `draftsBudget` can't hold that
  workload, or phase 0 (f) finds the plugin-context cost of a 1.5 MiB envelope unacceptable on every
  app request, phase 1 doesn't start and the RFC is revised (a smaller guaranteed count needs the
  owner's sign-off, because an envelope that can't hold the drafts keeps them in public storage, §6.7). A write over any bound gets `413` `draft_budget`, nothing saved.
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
- **Prerequisite:** the datasource's `plugins:write` on the app is removed **before** it is granted
  `drafts:read`, so no single token can both read every draft and rewrite the registry or the envelope.
  RFC 0004 (#69, revision 14) phase 2 removes it **unconditionally** (SEC-FR-16). If its phase 0 found a
  read-only permission that returns the app's `jsonData`, the datasource keeps reading published
  manifests from the settings with it; if not, RFC 0004 phase 2 ships the app's
  `GET internal/manifests/{name}` (published only, same service-account check, action
  `yesoreyeram-entire-app.registry:read`, also granted to no basic role) and grants `registry:read`
  **before** switching the datasource's published reads to it, keeping `plugins:write` (release A,
  RFC 0004 §6.5). In that fallback case the removal ships in **release B**, which is this RFC's phase 1
  (draft snapshot route and `drafts:read`), and release B requires release A to be **fully rolled out**
  first (a required upgrade stop in the CHANGELOG and README): the managed account's permissions are
  shared by every replica and change when the first release-B server registers, so a replica older than
  A, still reading published manifests through the settings, would lose them. With A everywhere,
  published reads use `registry:read`, which both releases hold. Release-A replicas still draining
  during B's rollout fail draft runs closed (RFC 0004 §6.5). The datasource never holds `drafts:read`
  and `plugins:write` together (§12).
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
  missing-identity row would otherwise lock drafts after every provisioned restart. The migration step
  (§6.7), which runs only inside a full-set writer's own write request, re-mirrors `draftsVersion` from
  the envelope **only when that envelope is proven current** by a **commit-unique** value: one that
  Grafana changes on every write of the settings row and never repeats (a row version or counter), seen
  equal in the request's `AppInstanceSettings` and in the HTTP read. **An update timestamp is not a
  proof**: two writes can share it (second-resolution columns, coarse clocks), so after a newer
  envelope save and a reset that removes the mirror, an older context could match it and overwrite
  newer drafts. Phase 0 (h) looks for such a value and records the evidence; equal timestamps with
  different envelopes are a phase 0 test case. `jsonData` and `secureJsonData` live in the same row, and
  a write that omits `secureJsonData` keeps it (phase 0 (a) gate), so an envelope whose commit value
  matches the current row is the last envelope written. A delayed request carrying an older copy fails
  the proof and changes nothing. Audited as `reseed-drafts` (count only).
- **Recovery makes bounded progress.** Re-mirroring the identity is its own step: it writes the
  envelope back unchanged with a new identity and does **not** need the inline drafts to fit. The merge
  of inline drafts is then attempted in the same write; if it would exceed a byte bound, the identity
  is still re-mirrored and the registry enters the **blocked** merge state (§6.7), where source-aware
  publish, discard and delete reduce the inline set one write at a time, each recording removal
  evidence in the (now current) envelope. A missing identity therefore never blocks the cleanup that
  would let the merge fit. Test: a reset that drops the mirror together with over-capacity inline
  drafts, cleaned up over several writes until the merge runs.
- **If phase 0 (h) finds no such proof**, there is no automatic recovery: draft writes and draft runs
  stay locked, readers see `<Alert severity="error">` "Drafts are locked after a settings reset. An
  administrator must restart Grafana and then unlock drafts." (not the retry message), `GET .../health`
  reports `draftsLocked: "reseed_required"`, and `POST drafts/reseed` (org admin holding every write
  action, audited) re-mirrors the identity once every replica has restarted (which drops all cached
  plugin contexts), as a documented operator procedure. Like automatic recovery, the reseed re-mirrors
  the identity without requiring the inline drafts to fit (blocked merge state if they don't). While
  locked, inline drafts written by a legacy writer stay readable through the settings API (R6) until
  the reseed; the alert says so. The guarded first migration (§6.7) is the only other writer allowed to
  initialise `draftsVersion`.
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

| Route                                                        | Who                                                                                                                       | Returns                                                                                                                                                                                                                                                                                                                                                   |
| ------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET drafts`                                                 | draft reader                                                                                                              | `{stale, migration, usedBytes, budgetBytes, drafts: [{name, draftId, etag, baseRevision, baseChanged, updatedAt, updatedBy, published, placeholder, hasConflicts, legacy, source, summary: {description, kind, driver, authTypes, queryCount}}]}`, no content; `migration` is `migrated`, `pending` or `blocked`                                          |
| `GET manifests/{name}/draft?source=`                         | draft reader                                                                                                              | `{stale, draftId, etag, baseRevision, baseChanged, manifest, updatedAt, updatedBy, conflicts: [{conflictId, digest, manifest, updatedAt, updatedBy, source}], legacy, source}`; `404` `no_draft`; a placeholder answers `{stale, draftId, etag, placeholder: true, conflicts}`; `source` (`inline` or `envelope`) only matters while not migrated (below) |
| `POST manifests/{name}/draft/conflicts/{conflictId}/use`     | RFC 0004 draft-write rule (full set until its phase 4)                                                                    | body `{etag}` (the name's combined tag); replaces the live draft or placeholder with that conflict's content and removes the conflict, one write; `409` `conflict` on a stale tag, `404` `no_conflict`                                                                                                                                                    |
| `POST manifests/{name}/draft/conflicts/{conflictId}/discard` | RFC 0004 discard rule                                                                                                     | body `{etag}`; tombstones the conflict's digest and removes it (and a `conflict` placeholder left with nothing), one write                                                                                                                                                                                                                                |
| `GET internal/manifests/{name}`                              | the datasource service account only (shipped by RFC 0004 phase 2 when its phase 0 found no read-only settings permission) | the published manifest and revision; `404` `unknown_manifest`                                                                                                                                                                                                                                                                                             |
| `GET internal/drafts/{name}`                                 | the datasource service account only                                                                                       | one snapshot: `{draft?: {manifest, draftId, draftEtag}, published?: {manifest, revision}}`; `503` when stale; `409` `migration_pending` or `migration_blocked` while not migrated (§6.7); `404` `unknown_manifest`                                                                                                                                        |
| `POST drafts/reseed`                                         | org admin with every write action                                                                                         | `204`; audited (§6.4)                                                                                                                                                                                                                                                                                                                                     |
| `POST registry/ensure-migrated`                              | any signed-in user with app access, or the datasource SA                                                                  | `{migration, reason?, recovery}` only (`recovery`: `none`, `recoverable` or `reseed_required`, §6.4); **never writes** (RFC 0004 §6.2 option 2)                                                                                                                                                                                                           |
| `POST registry/migrate`                                      | RFC 0004 full-set writer (every registry write action and `plugins:write`, §6.7 of RFC 0004)                              | `{migration, reason?}`; a full-set write request whose only change is the §6.7 migration step; audited                                                                                                                                                                                                                                                    |
| existing `POST manifests/{name}/…`                           | unchanged (RFC 0004 rules)                                                                                                | the published document plus the **writer's own draft for this name, with content** (`ManifestPage.tsx` reads it after a save) and draft metadata for the list; never other drafts' content; each also runs the §6.7 migration step in the same write                                                                                                      |

- Routes are registered from RFC 0004's route table (a non-empty action per route). `POST
registry/ensure-migrated` is the **explicit exception class** `AppAccessNoInput` in that table, next to
  RFC 0004's `AnySignedInUser` for `GET capabilities`: it requires a verified `X-Grafana-Id` whose subject
  matches `PluginContext.User` and whose namespace matches `PluginContext.OrgID`, `plugins.app:access` on
  this app (or the datasource service account holding `drafts:read`), reads no body, and returns only
  `{migration, reason, recovery}`. **It never writes the settings**, as RFC 0004 (#69) §6.2 option 2 requires until a
  compare-and-swap store exists (REG-FR-10): a migration written on behalf of an app-access-only caller
  could be a stale whole-settings `POST` that undoes another replica's publish or delete, and neither a
  process lock nor a timed barrier fences that (RFC 0004 review log row 91). `POST registry/migrate` and
  every existing registry write route are full-set routes, so the migration step they carry is in the
  SEC-FR-18 class their caller is already trusted with. With the App Platform store (phase 2, RFC 0004
  §6.2 option 1) the migration is instead conditional on the version it read.
- **Admission (RFC 0004 §6.3).** `GET internal/drafts/{name}`, `GET internal/manifests/{name}` and
  `ensure-migrated` from the datasource use RFC 0004's **internal pool** (its §6.3 as of revision 15):
  a call is admitted by its **verified identity and route alone**: the locally verified token's org
  and service-account ID equal the datasource's **managed** service account (learned once per shared
  client, never a login), and the route is one whose reader action that identity is asked for
  (`internal/drafts` and `ensure-migrated` with `drafts:read`, `internal/manifests` with
  `registry:read`). There is no admission record to bootstrap or refresh, so the first call after
  start-up or a quiet period goes straight to the pool. The uncached `drafts:read`/`registry:read`
  check then runs **inside** the internal slot and decides the answer. At most 4 such checks are in
  flight per process (4 of the global 16 reserved); callers over it **wait in order** up to the 5 s
  timeout and then get `503` `authz_unavailable`, **never `429`**. Every other caller, including
  another service account that holds `drafts:read` or `registry:read`, uses the end-user bound of 2
  and never an internal slot. Tests (with RFC 0004's): a cold start and a call after 60 s idle under a
  saturated end-user pool are admitted at once; a second service account holding `drafts:read` and
  flooding `internal/drafts` holds at most 2 end-user slots. The
  datasource holds its per-end-user slot until the internal fetch completes (RFC 0004 §6.3), so one
  user's draft flood can't fill the pool. Test: three users' draft runs at once all succeed.
- Authorization runs **before** any lookup; non-readers always get the same `403` "Only users who can
  change manifests can see unpublished drafts.", so names can't be probed. `{name}` is checked with the
  manifest name rule (`checkName`) and looked up exactly; `NameFromSettings` (which trims and strips
  `@version`) is not used here. `{conflictId}` is checked against the conflicts of that name only.
- Responses carry `Cache-Control: no-store`. `summary` lets list tiles and search work for
  never-published manifests without loading content.
- **The internal routes never migrate.** They read the state like `ensure-migrated` and answer from it:
  `GET internal/manifests/{name}` serves the published manifest whatever the state (published entries
  are public anyway); `GET internal/drafts/{name}` refuses draft runs until migrated.
- **Legacy reads while not migrated.** While the migration is `pending` (no full-set write since the
  upgrade) or `blocked` (§6.7), `GET drafts` and `GET manifests/{name}/draft` serve the inline drafts to
  readers from `jsonData` with `legacy: true` and `source: "inline"` (same authorization), next to any
  envelope drafts (`source: "envelope"`), so readers can inspect what to publish or discard; `migration`
  and `reason` say why. **Source-aware remediation:** when both sets hold a draft under one name (a
  blocked merge), `GET manifests/{name}/draft` needs `?source=` and answers `409` `source_required`
  without it; the existing publish and discard routes **and RFC 0004's `publish-preview`** take
  `source` in the body together with that source's own precondition: for `envelope`, the combined
  `etag`; for `inline`, the legacy entry's `etag` **and** the inline draft's content digest
  (`inlineDigest`, returned by the inline read). The preview binds the selected `source` (and, for
  `inline`, the `inlineDigest`) into the preview digest RFC 0004 requires, and publish refuses a
  digest made for the other source (`409` `preview_mismatch`), so the reviewed candidate is the one
  published. A request without `source` for a colliding name gets `409` `source_required`, so reducing
  one set never previews, publishes or removes the other version. Removing an inline draft (publish,
  discard, delete) records its digest as removal evidence in the envelope in the same write (§6.1,
  §6.7). Tests: a collision with each source previewed, published and discarded; preview of one source
  then publish of the other; a stale `inlineDigest`.

### 6.6 Datasource (`pkg/plugin/registry.go`, `pkg/plugin/drafts.go`)

- `Resolve(ctx, name, draft=true)` no longer reads `entry.Draft` from the settings document. After
  `queryDraftAccess`/`resourceDraftAccess` (SEC-FR-09, unchanged and checked **first**), it calls
  `GET /api/plugins/yesoreyeram-entire-app/resources/internal/drafts/{name}` with its service account
  token (the same client and response bound as `GrafanaAPI.do`). Its published reads use the settings
  API with a read-only permission or, when phase 0 (e) finds none, `GET internal/manifests/{name}`
  holding `registry:read` (§6.3, §6.9).
- **Draft runs while not migrated** get `409` `migration_blocked` (refused with "Finish the upgrade
  first: publish or discard drafts until they fit.") or `409` `migration_pending` (refused with "Finish
  the upgrade first: someone who can publish manifests must open Entire once.") from the app; the
  datasource never falls back to the published revision for a draft run, and never reads inline drafts.
- **One snapshot.** The response carries the draft and the published revision from the same load, so
  RFC 0004 §6.8's byte-identity check and the run use one consistent pair. With no draft, the published
  manifest **from that same response** runs, as `pick` does today, **except on a draft-only
  connection** (RFC 0004 §6.6, `jsonData.draftOnly: true`): its settings were entered for the draft,
  and the published revision may send its credentials to another host, so a draft run with no draft
  is refused with `404` `no_draft` ("This connection is for testing a draft, and the draft was
  published or discarded. Convert the connection to use it with the published manifest.") and nothing
  is sent, until its owner converts it explicitly (RFC 0004's **Use with the published manifest**).
  The health check keeps RFC 0004's non-executing answer. Tests: a draft-only connection whose draft
  had a different host than the published revision, after the draft is discarded and after it is
  published, sends nothing to either host; the health check executes nothing.
- Drafts and these snapshots are **never cached** ("drafts never come from a stale copy", registry.md).
  Every resolved draft is re-validated with `manifest.Parse` before it runs (unchanged).
- **Inline drafts are never read** by a version with this change, whatever `format` says: the
  datasource always asks the app, which refuses draft runs until the org is migrated (§6.7). The
  datasource never triggers a migration.
- `manifest?draft=true` keeps its check and **its response shape**: the snapshot stays internal, and the
  resource serialises only the selected manifest (the draft, or the snapshot's published revision when
  there is no draft), as `r.Manifest` does today (`pkg/plugin/datasource.go`). The `draftId` goes into
  the run's execution context for log and audit correlation (§6.9), not into the response.

### 6.7 Migration

- **Marker.** The migration marker is the **presence of `registryDrafts`** in `DecryptedSecureJSONData`,
  never `format` (which provisioning and old replicas drop).
- **Who writes it (RFC 0004 (#69) §6.2, option 2).** The **migration step** (first migration, later
  merge, proven-current recovery of §6.4) runs **only inside a full-set writer's own write request**:
  under the same process lock, in the same single whole-settings `POST` as that writer's change, after
  a fresh settings read under the lock. The requests that carry it are every existing registry write
  route (all full-set routes until RFC 0004 phase 4) and `POST registry/migrate`, whose only change is the
  step. A stale migration write is then in the SEC-FR-18 lost-update class its caller is already trusted
  with; it can't let an app-access-only caller undo a publish or delete. No other request writes:
  `ensure-migrated` and the internal routes only report `pending`, `blocked` or `migrated`. With a
  compare-and-swap store (phase 2) the step is instead conditional on the version it read (option 1).
- **First migration** (no envelope **and** `secureJsonFields.registryDrafts` absent in the same settings
  read, so a stale context that lacks the envelope can never rebuild it): as the migration step of a
  full-set write, the app moves
  every inline `draft` into a new envelope (keeping `updatedAt`, `updatedBy`; `baseRevision` = the
  current revision or 0; new `draftId`s and `draftEtag`s; no `contributors`, §6.1), moves never-published
  entries out of the published document (an **empty** never-published entry, which RFC 0004 §6.2 keeps
  for connections after a discard, has no draft to copy and becomes a `placeholders` record with
  `origin: "connections"` and a fresh `draftId` and `draftEtag`, so the recreate-and-edit flow
  survives), sets `format: 2` and `draftsVersion`, and saves in one POST. Test: an upgrade with a
  connection referencing a retained empty entry lists it to readers as a placeholder and recreates it. Legacy drafts are admitted beyond the
  100-draft limit; if the resulting envelope would exceed **any** byte bound the normal save or decoder
  enforces (`draftsBudget` encoded, `draftsDecodedMax` decoded, or the physical capacity measured in
  phase 0 (d)), the migration does not run: `ensure-migrated` answers `{migration: "blocked", reason: "capacity"}`, readers see an `Alert`
  "Finish the upgrade: publish or discard drafts until they fit" with the list, the health check reports
  it, and the drafts stay where they were (exposed exactly as before the upgrade, R5). Nothing is ever
  partly migrated. **While blocked, the registry stays in legacy mode** so readers can actually
  get under the limit: publish, discard and delete keep working on the inline drafts exactly as today
  (same RFC 0004 authorization, one settings write each, no envelope involved), each reducing the
  inline set; **new or growing draft saves are refused** (`409` `migration_blocked`, "Finish the
  upgrade first: publish or discard drafts until they fit."), so exposure can't grow. Every such write is
  a full-set write, so it carries the migration step, which migrates as soon as the remaining drafts fit. The README's upgrade note gives a pre-upgrade check of the draft total.
  **Removal evidence during cleanup.** Each publish, discard or delete that removes an inline draft
  while the first migration is blocked also writes, in the **same** settings write, a minimal envelope
  holding only the removal evidence (the removed version's digest in `tombstones`, or the name in
  `removedFilter`), with `draftsVersion` set (the guarded first-migration write, §6.4). From then on
  the envelope exists, so the registry is in the **blocked merge** state below, which behaves the same
  for readers and writers; later cleanups add their evidence to it, and the eventual merge drops a
  replayed removed version instead of adding it back. If even the evidence can't fit, the cleanup
  write is refused with `413` `draft_budget` (never a removal without evidence). Test: cleanup while
  blocked, then migration, then a legacy replay of the discarded and the deleted draft.
- **Later inline drafts** (an envelope exists, but `jsonData` holds drafts again: a mixed-version
  rollout, a downgrade-then-upgrade, a direct write). The merge is **lossless and uses no clocks**
  (`updatedAt` from another replica proves nothing about order). For each inline draft, with `d` its
  content digest:

  | Envelope state for the name                                                 | Result                                                                                                                                                                                           |
  | --------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
  | live draft with digest `d`, a tombstone with `d`, or a conflict with `d`    | dropped: it is exactly what is already stored, or what was removed                                                                                                                               |
  | live draft with another digest                                              | kept under `conflicts` (new `conflictId`)                                                                                                                                                        |
  | placeholder                                                                 | kept under `conflicts`; the placeholder stays until a reader picks                                                                                                                               |
  | tombstones none of which is `d`, or the name reported by `removedFilter`    | kept under `conflicts`, and a `conflict` placeholder (new `draftId`, `draftEtag`) is created in the same write so the name can be listed, loaded and resolved (§6.1); never silently resurrected |
  | nothing (no draft, placeholder, conflict, tombstone or `removedFilter` hit) | added as a new draft (new `draftId`, `draftEtag`, no `contributors`)                                                                                                                             |

  A reader resolves a conflict with **Use this version** or **Discard** (§6.5): both name the
  `conflictId` and carry the name's combined `etag` as precondition, so a stale page or a second copy
  under the same name is never picked by mistake. **Use this version** replaces the live draft or the
  placeholder in one conditional write; **Discard** tombstones the conflict's digest. All inline drafts
  leave `jsonData` in the same write as the merge. An `inline_drafts_merged` log gives counts only. The
  "nothing" row is safe because removal evidence for a name is never fully dropped (`removedFilter`,
  §6.1); a test prunes a name's last tombstone for space and then replays the removed version.

- **Blocked merge.** If a merge would exceed any envelope byte bound, it doesn't run: the inline drafts
  stay where the legacy writer put them (no wider exposure than that write already caused), the envelope
  is untouched, and the registry enters the same **blocked** state as a blocked first migration,
  `reason: "capacity"`: readers see both sets (legacy reads, §6.5) with the remediation alert;
  publish, discard and delete work on either set, **source-aware** where both sets hold the name (§6.5);
  new or growing saves and draft runs get `409` `migration_blocked`; every later full-set write retries
  the step and merges once everything fits.
- **Legacy writers and cutover.** An old replica can write drafts back into `jsonData` at any time
  until it is gone, including text from an editor opened before the upgrade; each such draft is readable
  through the raw settings API until the next full-set write merges it (R6). This RFC does not claim G1 while
  legacy writers exist: the upgrade note **requires** finishing the rolling upgrade (every replica on the
  new version) before the confidentiality guarantee applies, and says to avoid editing drafts until
  then. Each merge that finds inline drafts after the first migration is evidence of a legacy writer:
  it logs `legacy_draft_write` (count only), audits it, and `GET .../health` reports
  `legacyWriterSeenAt` so operators can find the replica; readers see `<Alert severity="warning">` "An
  older version of Entire saved drafts in a readable place. Finish upgrading every Grafana server."
  for 24 hours after the last one. The migration step's save is a full-set writer's own save, in the RFC
  0004 §6.7 lost-update class like every other full-set write.
- **Cutover is a checked state, not a moment.** Draining the last legacy replica doesn't remove the
  drafts it already wrote inline. Cutover is **complete** only when a full-set write that started after
  every legacy replica and in-flight legacy write was drained (the operator runs `POST
registry/migrate`, or a full-set writer's page load does, after the rollout) leaves **no inline
  draft** in `jsonData`. `ensure-migrated` therefore answers `pending` whenever `jsonData` holds inline
  drafts, even with an envelope present, so the next full-set writer's page load merges them; if the
  merge is capacity-blocked, cutover stays incomplete (`blocked`) until cleanup lets it run. `GET
.../health` reports `cutover: "complete"` only when the envelope exists, `jsonData` holds no inline
  draft and no inline draft recurs after a restart (provisioning, below); G1, G4, R6 and REG-FR-16 use
  this definition. Test: a legacy replica writes a draft just before shutdown; after the drain, health
  says `pending` until the next full-set write, then `complete`.
- **Idempotent for unchanged input, not "exactly once".** Two full-set writes on two replicas that
  carry the step **over the same input and with no other change** converge on the same set of drafts,
  because the step only adds missing drafts and the stale rules of §6.4 apply to their saves. Two
  requests that also change different drafts are the §6.2 lost-update case (RFC 0004 §6.7): the second
  unconditional save can drop the first's change, migration step or not; the step makes no stronger
  promise than the write it rides in. Tests: two services migrating the same input concurrently and in
  sequence give the same envelope; the two-different-changes case is asserted only as RFC 0004 §6.7's
  documented lost update.
- **Triggers: full-set writes, never a visit by a non-writer.** The browser reads `GET .../settings`
  directly (`getAppSettings` in `src/shared/registry.ts`), which never reaches `pkg/app/app.go`, so
  nothing migrates by itself; and an app-access-only caller may not cause the write (above). The step
  therefore rides on full-set writes, which the app makes as early as possible:
  1. **Every app page load** first calls `POST registry/ensure-migrated` (status only) and reads the
     settings after it answers. When the answer is `pending` or `recovery: "recoverable"` (a missing
     identity that the proof of §6.4 can re-mirror; `ensure-migrated` evaluates the proof read-only)
     **and** RFC 0004's `capabilities` say the user is a full-set writer, the page calls
     `POST registry/migrate` before continuing, so the first page load by such a user migrates the org
     without a click. Other readers see `<Alert severity="warning">` "Upgrade not finished: drafts are
     still stored where every app user can read them. Someone who can publish manifests must open
     Entire." Non-readers see nothing.
  2. **Every registry write** (draft save, discard, publish, delete, restore) carries the step, so an
     author or publisher who works through the API finishes the migration too.
  3. **Operator step.** The upgrade note in the README and CHANGELOG says an org admin (a full-set
     writer) must open Entire once after upgrading; `GET .../health` on the app reports
     `draftsMigrated: false` (and `pending` or `blocked`) until done, and
     `entire_drafts_migration_pending{org}` (gauge, app, RFC 0004 §6.2's name) is 1 for that org, so
     operators can alert on it.

  The datasource never triggers the step: its draft runs get `409` `migration_pending` until then
  (§6.6), and its published reads are unaffected.

- **Residual window (R5, §7).** Between the upgrade and the first full-set write, a direct
  `GET /api/plugins/yesoreyeram-entire-app/settings` by an API client (or any app user) still returns the
  inline drafts it returned before the upgrade; the upgrade doesn't widen exposure, and the first page
  load by a full-set writer closes it. This window has **no time bound** (an org whose admins never open
  Entire stays exposed as before the upgrade); the health field, gauge and reader alert make it visible.
  This is the price of RFC 0004's rule that a non-writer never causes a whole-settings write, chosen
  as the stricter option (decision 11).
- **Audit.** `action=migrate-drafts count=N` in the AUD-FR-04 format (actor = the full-set writer whose
  request carried the step, org, action, count; no names or content); AUD-FR-04 gains the action (§6.9).
- **Provisioned apps across the upgrade restart.** Where `provisioning/plugins/app.yaml` provisions the
  app, Grafana re-applies its `jsonData` on every start (`provisioning/plugins/app.yaml:1–2`, REG-FR-11),
  so inline drafts are already lost on every restart today, before any plugin code runs. The upgrade
  restart is no different and no plugin-side migration can run first. The upgrade note says to publish
  or export pending drafts before restarting a provisioned Grafana; REG-FR-11 (merge, don't overwrite)
  is the real fix and stays its own requirement. A non-provisioned upgrade restart keeps inline drafts
  until the first full-set write migrates them (tested).
- **Provisioning sources that contain drafts.** A provisioning file whose `jsonData.registry` itself
  holds a `draft` (or a never-published entry) re-applies it inline on **every** start, after the
  migration and after every old replica is gone, so `/settings` exposes it again each time until the
  next full-set write merges it (as a match it is dropped, but the exposure recurs). Publishing or
  exporting before the upgrade doesn't remove it from the file. The upgrade note therefore
  **requires** removing `draft` fields and never-published entries from provisioned `jsonData` before
  cutover; the merge detects a recurrence (an inline draft whose digest matches a live draft or
  tombstone again after a restart) and logs `provisioned_inline_draft` (count only), `GET .../health`
  reports `provisionedInlineDrafts: true` and keeps `cutover` incomplete, and readers see
  `<Alert severity="warning">` "A provisioning file puts drafts where every app user can read them.
  Remove drafts from the provisioned app settings." Test: a restart with a provisioning source that
  holds a draft is reported, and cutover stays incomplete until the source is cleaned.
- **Downgrade.** Older versions read only `jsonData`, so pending drafts are invisible to them but kept;
  drafts they save inline are merged on the next upgrade by the rule above. The README says to publish
  drafts before a downgrade and not to run mixed versions longer than a rollout.

### 6.8 Frontend (`src/shared/registry.ts`, `src/shared/permissions.ts`, pages)

- `Permissions` gains `canReadDrafts` (§6.3, from RFC 0004's capabilities). Save draft and Discard
  draft require `canWriteDrafts && canReadDrafts`; the Test tab's draft target requires
  `canRunDrafts && canReadDrafts` (RFC 0004's separate permissions, so a `drafts:run`-only user can still
  test), so nobody can overwrite or run a draft they can't load.
- `loadRegistry()` keeps reading the published document from settings and, **only for readers**, merges
  `GET drafts` (list) or `GET manifests/{name}/draft` (editor). `normalize` drops **every** inline
  `draft` and every entry without a published `current`, **whatever `format` says**: while the
  migration is `pending` or `blocked` the settings still hold format-1 inline drafts, and today's
  `normalize` (`src/shared/registry.ts` on `mvp`) passes them through to every page. Readers get inline
  drafts only through the gated legacy reads of `GET drafts` and `GET manifests/{name}/draft` (§6.5,
  `legacy: true`). The settings API itself still returns them until cutover (R5, R6); the UI never
  shows them to a non-reader. The editor takes `expected` from the combined `etag`. Tests: as a
  non-reader during a `pending` and a `blocked` upgrade, no draft-only tile, badge or draft content is
  rendered.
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
- `src/plugin.json` `roles`: `drafts:read` (this RFC) and `registry:read` (RFC 0004 phase 2), no grants.
  `src/datasource/plugin.json` `iam`: `registry:read` **when RFC 0004's phase 0 selects the
  `internal/manifests` path**, granted by RFC 0004 phase 2 **before** the datasource's published reads
  switch to that route (the route requires it); `drafts:read` only in a release whose `iam` no longer
  holds `plugins:write` (§12). A Go test reads a published manifest through that route with and without
  `registry:read`.
- RFC 0004: the `AppAccessNoInput` route class, now status-only (§6.5), `drafts:read` and
  `registry:read` in its action set, the `drafts:run`-reads note (§6.3), the placeholders (§6.1) and the
  migration as a full-set write (§6.7), recorded in its review log through an amendment (RFC 0004 rows
  76, 84, 88, 91, 97 already reflect them).
- README: draft privacy, residual channels, downgrade and mixed-version note, size budget.

## 7. Security considerations

**Assets:** draft content and metadata, never-published names. **Actors:** viewers and editors who can
open the app; draft readers; org admins and `plugins:write` holders (trusted, §4); the datasource
process; another replica; provisioning.

| #   | Threat                                                                                                                                                           | Mitigation                                                                                                                                                                                                                                                                                                                                                                                            | Requirement                     |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------- |
| T1  | **Non-reader reads drafts** through the settings API, `secureJsonFields`, app or datasource resources.                                                           | Drafts only in one `secureJsonData` key (encrypted at rest, never returned); opaque key name; separate `draftEtag`; routes gated; datasource checks the end user first; canary e2e.                                                                                                                                                                                                                   | REG-FR-12, REG-FR-13            |
| T2  | **Spoofed service account** reads drafts by naming itself like the datasource's.                                                                                 | Verified ID token with a service-account subject; RBAC check of `drafts:read` (granted to no basic role), uncached; no login match.                                                                                                                                                                                                                                                                   | REG-FR-14                       |
| T3  | **Authz outage** opens the draft routes.                                                                                                                         | Fail closed (`503`), no fallback; tests inject each failure.                                                                                                                                                                                                                                                                                                                                          | REG-FR-14                       |
| T4  | **Stale decrypted copy drops another author's draft** when written back.                                                                                         | write identity mirrored in the same row; mismatched, missing or unknown identities refuse writes and datasource reads; reseed only from a copy proven current by a commit-unique row value, never a timestamp; never write a lower `seq`; read-your-writes cache. (Concurrent writers: RFC 0004 §6.7, not this RFC.)                                                                                  | REG-FR-15                       |
| T5  | **Name probing** with draft routes or write routes (`404`/`409` vs `403`).                                                                                       | Authorization before lookup; non-readers always get the same answer; delete-only role is a reader.                                                                                                                                                                                                                                                                                                    | REG-FR-13                       |
| T6  | **Leaks in logs, traces, metrics, errors or caches**.                                                                                                            | Draft content and never-published names never logged, traced or labelled; decode and JSON errors wrapped without data; `Cache-Control: no-store`; audit lines carry counts.                                                                                                                                                                                                                           | REG-NFR-08                      |
| T7  | **Storage exhaustion / oversized plugin context**.                                                                                                               | Per-draft, count, decoded and encoded bounds from one constant set; `413 draft_budget`; lazy decode; phase 0 gate on capacity and plugin-context cost.                                                                                                                                                                                                                                                | REG-NFR-07                      |
| T8  | **Decompression bomb** in a tampered envelope.                                                                                                                   | Read at most `draftsDecodedMax + 1` bytes and refuse beyond, before JSON decoding; encoded size checked first; fuzzed with padded and bomb inputs.                                                                                                                                                                                                                                                    | REG-NFR-07                      |
| T9  | **Planted draft** via a direct settings write or provisioning runs unreviewed.                                                                                   | Only trusted admins can write settings (RFC 0004 T6); every draft re-validated with `manifest.Parse` before it runs; inline drafts never run, only merged into missing slots behind the reader gate.                                                                                                                                                                                                  | REG-FR-14, SEC-FR-09            |
| T10 | **Migration loses, overwrites or re-exposes drafts** (provisioning reset, mixed versions, concurrent runs, pruned tombstones).                                   | Envelope presence is the marker; add-only, digest-based merge; removal evidence recorded by every removal (delete and legacy-mode cleanup included) and kept in a fixed-size `removedFilter` so pruning never resurrects and markers never exhaust the budget; conflict-only names get a private placeholder; one POST; stale rules apply; datasource never reads inline drafts; tests for each case. | REG-FR-16                       |
| T11 | **Datasource over-privilege**: one token reads every draft and rewrites the registry.                                                                            | `plugins:write` removed before `drafts:read` is granted; read-only snapshot route; never cached; the end-user check stays first.                                                                                                                                                                                                                                                                      | REG-FR-14                       |
| T12 | **Stale draft runs**: a test runs a draft that was already replaced (for example pointing at a wrong host).                                                      | The datasource route refuses stale snapshots (`503`); draft and published revision from one load.                                                                                                                                                                                                                                                                                                     | REG-FR-14                       |
| T13 | **Draft targets exported** by outgoing traces, query logs or transport errors of a draft run.                                                                    | Draft-execution flag; URL, path and statement omitted; transport errors without the URL; never-published names logged as `unpublished:<draftId>`.                                                                                                                                                                                                                                                     | REG-NFR-08                      |
| T14 | **Legacy drafts stranded in public storage** by a failed or partial migration (over limits, legacy writers).                                                     | Legacy drafts exempt from the count limit; all-or-nothing migration and merge against every byte bound; blocked state with legacy reads, visible to readers and health; digest-based, clock-free merge keeps every version privately.                                                                                                                                                                 | REG-FR-16                       |
| T15 | **Cross-org cache leak**: a copied public write identity reaches another org's cached envelope.                                                                  | Process cache and `seq` watermark keyed by org and settings identity as well as write identity; two-org test.                                                                                                                                                                                                                                                                                         | REG-FR-15                       |
| T16 | **Re-exposure by legacy writers** after migration.                                                                                                               | G1 claimed from a checked cutover only (no inline draft after the drain, none recurring from provisioning); upgrade note requires draining old replicas and cleaning provisioned drafts; every full-set write merges; `legacy_draft_write` and `provisioned_inline_draft`, health fields and reader alerts.                                                                                           | REG-FR-16                       |
| T17 | **Migration write by a non-writer undoes a privileged write**: a stale whole-settings migration `POST` on one replica overwrites a publish or delete on another. | No request from a caller without the full write set ever writes (`ensure-migrated` and the internal routes are status-only); the migration step rides only inside a full-set writer's own write request (RFC 0004 §6.2 option 2), or is conditional on the read version with a CAS store; interleaving tests with a replica paused between read and `POST`.                                           | REG-FR-16, SEC-FR-18 (RFC 0004) |
| T18 | **Wrong copy picked or removed** when two versions share a name (conflicts, blocked-merge collisions).                                                           | `conflictId` per retained copy; source-aware reads and writes with a per-source precondition; `409 source_required` without a selector.                                                                                                                                                                                                                                                               | REG-FR-16                       |
| T19 | **Draft-only connection runs the published revision** after its draft is discarded or published, sending credentials entered for the draft to another host.      | A draft run with no draft on a `draftOnly` connection gets `404 no_draft` and sends nothing until explicit conversion (RFC 0004 §6.6); health check executes nothing.                                                                                                                                                                                                                                 | REG-FR-14                       |

**Stricter-option decisions taken:** the service-account path is RBAC on a verified identity, not a
name match, even though this RFC then waits for RFC 0004's checker (T2); the datasource loses
`plugins:write` before it may read drafts (T11); one opaque key instead of per-draft keys (T1); stale
writes and stale datasource reads refused rather than merged (T4, T12); a separate `draftEtag` so draft
activity doesn't show in the published document (T1); inline drafts never run (T9); no migration write
by a caller without the full write set, even though the pre-migration window then has no time bound
(T17, R5, decision 11); removal evidence is never fully pruned and can't exhaust the budget (T10,
decision 12); automatic identity recovery only on a commit-unique proof, otherwise an operator
reseed (T4, decision 13); draft-only connections never fall back to the published revision (T19).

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
- R5. Until the first full-set write after an upgrade (§6.7), drafts that were already inline stay
  readable through the raw settings API, as before the upgrade. The first page load by a full-set writer
  closes the window; page loads by others and datasource queries don't. The window has no time bound;
  the reader alert, `draftsMigrated` health field and `entire_drafts_migration_pending{org}` gauge say it is
  open. If the migration is blocked by capacity (§6.7) the window lasts until readers publish or
  discard enough drafts; the alert and health check say so.
- R6. While a replica of an older version still runs, drafts it saves are readable through the raw
  settings API until the next full-set write merges them. Draining old replicas stops new ones; the
  drafts they already wrote stay readable until the next full-set write after the drain, which is why
  cutover is a checked state (§6.7): `legacyWriterSeenAt` shows whether a writer remains, and
  `cutover: "complete"` that nothing is left inline. A provisioning source holding drafts re-creates
  this exposure on every restart until the file is cleaned (`provisionedInlineDrafts`).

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
`manifest` or `query` label (extends OBS-NFR-01). One app process serves every org, so the per-org
gauges carry an `org` label (the numeric org ID, bounded by the number of orgs; never a name) and are
set for each org on that org's own requests; a process-wide aggregate is derived in queries
(`max`/`sum by ()`), never by overwriting one unlabelled series. Test: two orgs in different states
(one migrated, one pending) keep separate series, and migrating one doesn't clear the other's.

| Metric                                         | Type      | Process    | Labels                                                                                         |
| ---------------------------------------------- | --------- | ---------- | ---------------------------------------------------------------------------------------------- |
| `entire_registry_drafts`                       | gauge     | app        | `org`                                                                                          |
| `entire_registry_drafts_envelope_bytes`        | gauge     | app        | `org`                                                                                          |
| `entire_registry_draft_reads_total`            | counter   | app        | `caller="user\|datasource"`, `result`                                                          |
| `entire_registry_draft_writes_refused_total`   | counter   | app        | `reason="stale\|budget\|unknown_version"`                                                      |
| `entire_registry_drafts_migrated_total`        | counter   | app        | —                                                                                              |
| `entire_drafts_migration_pending`              | gauge     | app        | `org` (1 while that org's cutover is incomplete: `pending` or `blocked`; RFC 0004 §6.2's name) |
| `entire_registry_draft_fetch_duration_seconds` | histogram | datasource | — (same buckets as `request_duration_seconds`)                                                 |

Logs follow the naming rule of §6.9. Logs use the existing keys (`status`, `durationMs`) and carry counts, never names of never-published
manifests or content: `drafts_seq_stale`, `drafts_seq_reseeded`, `drafts_seq_ahead`,
`inline_drafts_merged`, `draft_budget_refused`. Audit lines (actor, org, action, count) are separate
from these warnings. Spans: `registry.drafts.list`, `registry.draft.get`, `datasource.draft.fetch`, with
`http.route`, `status`, `caller`; errors carry `ErrorSource` (authz outage: plugin; `403`: downstream).

**Testing.**

- Go: envelope encode/decode, bounds, unknown `v`, plus a fuzz target for decode (gzip bomb, truncated
  base64) in `mise run test:fuzz`; the §6.4 table, including read-your-writes, reseed and "never write a
  lower `seq`"; a `-race` test with two `Service` instances on one `httptest` settings API where one gets
  an injected older decrypted envelope (REG-FR-15); migration first-run, add-only merge, a first visitor who is a `Viewer` (nothing is written; the page reports `pending`), then a full-set writer whose page load migrates, provisioning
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
  identity; legacy reads and `409 migration_blocked` draft runs while blocked; `manifest?draft=true` returning a bare manifest;
  DNS, connection-refused and TLS failures of a draft run against canary hosts producing only the fixed
  error class; `draftId` in the reader responses, the snapshot and the draft run's logs.
- Go, added in revision 8: `ensure-migrated`, `GET internal/drafts/{name}` and
  `GET internal/manifests/{name}` never write (a settings double fails the test on any `POST`) and the
  datasource gets `409 migration_pending` for draft runs before the first full-set write; the step inside
  a draft save, a publish and `POST registry/migrate`; interleavings with a replica paused between its
  migration read and its `POST` against a publish and a delete on another (RFC 0004 §6.2 tests); a
  name's last tombstone pruned for space, then its removed version replayed (goes to `conflicts`, name
  in `removedFilter`); a conflict-only name listed, loaded, resolved by `conflictId` with a stale and a
  fresh `etag`; two conflicts under one name; a blocked-merge collision published and discarded per
  `source`, and `409 source_required` without it; `contributors` carried unchanged by recovery and left
  absent by migration, merge and retained conflicts, and "Use this version" storing `"unknown"`; the
  internal pool's wait-then-`503` (never `429`) with three concurrent users' draft runs.
- Go, added in revision 9: delete followed by a replay of the deleted draft, a retained conflict and a
  placeholder-only name; cleanup while the first migration is blocked, then migration, then a replay;
  a budget dominated by removals stays constant and an evicted name's replay goes to `conflicts`; two
  writes sharing an update timestamp with different envelopes never pass the recovery proof; a reset
  that drops the mirror together with over-capacity inline drafts, cleaned up over several writes; a
  legacy write just before the last old replica stops, then `pending` until a full-set write and
  `cutover: "complete"` after it; a provisioning source holding a draft reported on every restart;
  `ensure-migrated` answering `recovery: "recoverable"` and a full-set writer's page load unlocking
  drafts without a save; a first migration turning a retained empty entry into a `connections`
  placeholder; preview and publish bound to one `source`; a draft-only connection after its draft is
  discarded or published sending nothing; internal-pool admission by identity and route at a cold start
  and after idle; per-org gauges for two orgs in different states; the worst-case budget fixture.
- Jest: `normalize` drops inline drafts and never-published entries in format 1 and 2; `permissionsFrom` for `canReadDrafts`;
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

**Cons:** depends on RFC 0004 phases 1 and 2; inline drafts stay exposed after the upgrade until a
full-set writer opens Entire (R5); an extra app round trip for each datasource draft run; a
size budget smaller than the published document's, and possibly too small on some databases (phase 0
gate); stale-copy refusals can make a save wait; downgrades hide pending drafts until the next upgrade;
residual channels R2–R4.

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | Definition of done                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| ----- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | Spike on Grafana 13.2 and newest (`docker-compose.yaml`), SQLite, MySQL and PostgreSQL: (a) `POST .../settings` merges `secureJsonData` keys and keeps them when a request omits `secureJsonData`; (b) what omitting `jsonData` or `pinned` resets; (c) freshness of `DecryptedSecureJSONData` after a write, on the same replica and another (manual two-replica setup with a shared database); (d) `secure_json_data` capacity and the resulting `draftsBudget`; (e) a plugin-declared action with no grants can be held through `iam.permissions` and evaluated by the enforcement client, and `X-Grafana-Id` reaches the app with a service-account subject on the datasource's calls; (f) plugin-context cost of a budget-sized envelope; (g) whether provisioning `apps:` touches `secureJsonData`; (h) whether the app's `AppInstanceSettings` and the settings HTTP read expose the same **commit-unique** row value (a version or counter changed on every write; an update timestamp does not qualify), with a test of two writes sharing a timestamp (verified reseed).                                                                                                                                                                                                                                                                                   | Results table in this RFC, §14 updated, no product code. **Gate:** if (a) or (e) fails, if provisioning (g) clears or rewrites `registryDrafts`, or if `draftsBudget` can't hold four maximum-size compressed drafts, phase 1 doesn't start and the RFC is revised. (e) also records whether a read-only permission returns the app's `jsonData`; either answer lets phase 1 go ahead (§6.3).                                                                                                   |
| 1     | After RFC 0004 phase 2, which owns the datasource's `plugins:write` removal (SEC-FR-16). **Read-only permission found:** RFC 0004 phase 2 switches the datasource's settings read to it and removes `plugins:write`; this phase follows. **Fallback (RFC 0004 §6.5):** release A (RFC 0004 phase 2) ships `GET internal/manifests/{name}`, the `registry:read` role and the datasource's `registry:read` grant, switches published reads to the route and **keeps** `plugins:write`; this phase is **release B**: the datasource's `iam` loses `plugins:write` and gains `drafts:read` in the same release as the draft snapshot route, and it may only be installed after release A is **fully rolled out** (CHANGELOG and README mark A as a required upgrade stop). Phase 0 of RFC 0004 **gates** this on Grafana setting the managed account's permissions to exactly the registering version's `iam` set (not a union), so an older replica restarting mid-rollout never adds `drafts:read` next to `plugins:write`. `drafts:read` is never granted in a release whose `iam` still holds `plugins:write`. Then `Store`, envelope, `seq` rules, migration as a full-set write step, app routes (status-only `ensure-migrated`, `POST registry/migrate`, conflict routes), datasource snapshot fetch, frontend reader gating, app metrics and tracer, logs, docs. | REG-FR-12…16 and REG-NFR-07…09 done; Go, Jest, e2e and restart CI step of §9 green on the Grafana matrix; an e2e published query and draft run as admin immediately after each upgrade; mixed-version tests (RFC 0004 §6.5): a release-A datasource against release-B permissions (published query succeeds, draft run refused with no fallback) and a release-B datasource against release-A permissions (draft run refused until `drafts:read` exists); SEC-FR-09 note and AUD-FR-04 updated. |
| 2     | With REG-FR-10 (RFC 0007 if accepted): the App Platform `Store`; drafts as RFC 0007's `ManifestDraft` objects, **AES-256-GCM** encrypted as its §6.5a specifies (random 96-bit nonce, key ring, AAD binding), object names a keyed hash (`d-<base32(HMAC-SHA256(nameKey, namespace ‖ name))[:40]>`), the registry name, `baseRevision`, `baseDigest`, `updatedBy` and RFC 0006 `contributors` inside the ciphertext; the migration conditional on the version it read (RFC 0004 §6.2 option 1); drop the envelope after migrating it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | Same tests green on the new store; a test reads the stored `ManifestDraft` objects and finds no name or content in plaintext; envelope removed; REG-FR-07 cross-replica part closed by REG-FR-10.                                                                                                                                                                                                                                                                                               |

**No feature flag:** a flag back to inline drafts would re-open the leak. **Version skew:** a browser
page left open across the upgrade reads `format: 2` and sees no inline drafts until reload; its writes
carry the old `etag` form and are refused as conflicts, asking for a reload. Mixed-version backends are
handled by the add-only merge (§6.7).

## 13. Dependencies

- **RFC 0004 (#69) phases 1 and 2** (ID-token verifier, enforcement client, actions, route table,
  internal pool; phase 2's unconditional removal of the datasource's `plugins:write`, SEC-FR-16; in its
  fallback case phase 2 is release A (the `registry:read` route, `plugins:write` kept) and this RFC's
  phase 1 is release B, installed only after A is fully rolled out, behind RFC 0004's exact-set
  permission-registration gate, §12).
  The `AppAccessNoInput` class is status-only here, matching RFC 0004 §6.2 option 2, so RFC 0004 can
  register `ensure-migrated`. If RFC 0004 is dismissed, this RFC is revised to bring a minimal checker
  for these checks alone, never a login match.
- `externalServiceAccounts` (already required); the datasource's managed service account.
- Phase 0 results (a), (d), (e), (g) and (h).
- RFC 0006 (#72): its `contributors` live in the draft records of the envelope; this RFC's migration,
  merge and conflict paths carry them unchanged or leave them absent (read as `"unknown"`), and "Use
  this version" stores `"unknown"` (§6.1).
- RFC 0007 (#73), if accepted: §6.2's snapshot `Store` becomes its settings store's inner layer behind its
  operation-level `Store`, every draft write checks both halves of the combined `etag` (its §6.5), and
  phase 2 maps drafts to its `ManifestDraft` kind with AES-256-GCM encryption (§6.5a), keyed-hash object
  names and names inside the ciphertext, which keeps the at-rest and never-published-name properties.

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
8. **Budget value?** Open until phase 0 (d); capped at 1.5 MiB encoded, gated on four worst-case
   (poorly compressible) maximum-size drafts plus the removal filter (§6.1).
9. **How are legacy inline drafts ordered against envelope changes?** Decided: by content digest, never
   by clock; anything the merge can't place goes to `conflicts`; tombstones don't expire by time (§6.7).
10. **Is G1 claimed during a mixed-version rollout?** Decided: no; from cutover only, with detection (R6,
    T16), rather than an unenforceable promise.
11. **Who may cause the migration write?** Decided (stricter option, integrity over a shorter exposure
    window): only a full-set writer, inside their own write request (RFC 0004 §6.2 option 2); everyone
    else gets status only. The pre-migration window (R5) then lasts until a full-set writer opens Entire,
    without a time bound, made visible by health, a gauge and a reader alert. **Owner decision
    requested** to confirm this trade-off.
12. **What happens when removal evidence would be pruned?** Decided: never fully; the name moves to
    `removedFilter`, a fixed-size Bloom filter that is never cleared and can't exhaust the budget
    (false positives only route a replay to `conflicts`, §6.1).
13. **What proves an envelope current for automatic recovery?** Decided (stricter option): only a
    commit-unique row value seen equal in the plugin context and the HTTP read; an update timestamp is
    not accepted. Without one, drafts stay locked after a reset until an operator reseeds (§6.4). This
    costs availability after provisioned restarts if phase 0 (h) finds no such value.
14. **Budget ceiling?** Decided: 1.5 MiB, gated on the worst-case workload and on phase 0 (f), because
    a budget too small for the drafts keeps them in public storage (§6.1, §6.7); a smaller guarantee
    needs the owner's sign-off.

## 15. Review log

| #   | Reviewer                                                 | Finding                                                                                                                                                    | Resolution                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| --- | -------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | Security (high)                                          | Provisioning drops `format`; migration re-runs and the datasource reads inline drafts from org-readable `jsonData`                                         | Envelope presence is the marker; add-only merge; datasource never reads inline drafts (§6.6, §6.7, T9, T10)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 2   | Security (high)                                          | `draftsSeq` missing disables stale detection; `envelope.seq < draftsSeq` locks writes forever                                                              | Missing `draftsSeq` refuses writes then reseeds after the freshness bound; `drafts_seq_ahead` plus audited admin reseed (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 3   | Security (medium)                                        | Datasource could run a stale or replaced draft; draft and published revision not one snapshot                                                              | Internal route returns one snapshot and refuses when stale; no-draft falls back to that snapshot's published revision (§6.6, T12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 4   | Security (medium)                                        | Write bound and decode cap disagree; MySQL column may be too small                                                                                         | One constant set for write and decode, draft count limit; phase 0 gate at four maximum-size drafts (§6.1, T7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 5   | Security (medium)                                        | Datasource SA would hold `drafts:read` and `plugins:write` together                                                                                        | Removing `plugins:write` is a prerequisite; SA subject required; uncached; `drafts:read` in RFC 0004's action set (§6.3, T11)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 6   | Security (medium)                                        | Shared `etag` and `draftsSeq` leak draft activity; never-published names in connections and request logs                                                   | Separate `draftEtag`; residual R2–R4 documented; G1 narrowed to plugin and settings APIs                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 7   | Security (low)                                           | Delete-only role can probe never-published names via `409`                                                                                                 | `manifests:delete` counts as a reader; write routes answer non-readers as for a missing name (§6.3)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 8   | Security (low)                                           | `NameFromSettings` trims and strips; doesn't validate                                                                                                      | `checkName` and exact lookup (§6.5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 9   | Security (low)                                           | Any route lets a Viewer trigger an SA write                                                                                                                | Kept (waiting for an admin leaves drafts exposed) but single-flight and at most once a minute; marker makes it a no-op after (§6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 10  | Security (low)                                           | `app.go` logs `err.Error()`; decode errors could carry data                                                                                                | Decode, base64 and JSON errors wrapped without data; tested (T6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 11  | System design (high)                                     | `seq` doesn't stop concurrent writers; G3/REG-FR-15 overclaimed                                                                                            | G3, T4 and REG-FR-15 narrowed to stale copies; RFC 0004 §6.7 lost update stated as covering drafts (§6.2)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 12  | System design (high)                                     | §6.4 and §6.7 conflict after provisioning; migration could replace the envelope                                                                            | Same fix as row 1; add-only merge with "envelope wins" per name                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 13  | System design (high)                                     | Mixed-version inline drafts deleted; "exactly once" false across replicas                                                                                  | Inline drafts merged into missing slots; migration idempotent, not exactly-once; never write a lower `seq` (§6.4, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 14  | System design (high)                                     | Provisioning resets `etag`s so every draft becomes an orphan                                                                                               | Drafts matched by `baseRevision`, not `etag` (§6.1, §6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 15  | System design (high)                                     | `DraftStore` covers reads only and is tied to `PluginContext`                                                                                              | One `Store` with `Load`/`Save(Snapshot, expected Version)` (§6.2)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 16  | System design (medium)                                   | Same-replica read-your-writes fails                                                                                                                        | Process keeps its last written envelope; phase 0 (c) measures same-replica delay (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 17  | System design (medium)                                   | `etag` ownership: create collision, delete and first publish across halves, editor `expected`                                                              | Existence spans both halves; delete and first publish in one write; combined `etag` for readers (§6.1, §6.8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 18  | System design (medium)                                   | RFC 0004 interplay: placeholders in `jsonData`, `drafts:run` read semantics, publish blocked by stale, SA identity binding                                 | Placeholders in the envelope; `drafts:run` is a reader (decision 6); stale `503` applies to publish too; phase 0 (e) checks SA subject                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 19  | System design (medium)                                   | Budget may be below one draft                                                                                                                              | Phase 0 gate (row 4); lazy decode                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 20  | System design (low)                                      | "Before RFC 0004" reader row can never apply; write responses must include the writer's draft; `pinned` fix unrelated                                      | Row removed; write responses carry the writer's own draft (§6.5); `pinned` a phase 0 check and separate issue (§6.2)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 21  | System design (consistency)                              | T9 mapped to migration; AUD-FR-04 vs AUD-FR-02; REG-NFR-04 cited loosely; RFC 0004 decision 6 reversal unrecorded                                          | T9 → REG-FR-14, SEC-FR-09; AUD-FR-04 extended (§6.9); non-goal reworded; amendment to RFC 0004 listed (§3, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 22  | UX (high)                                                | Never-published tiles lose description, target, auth, counts and search                                                                                    | `summary` in `GET drafts` (§6.5, §6.8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 23  | UX (high)                                                | Save draft gated by `plugins:write` while the editor can't load the draft: silent overwrite                                                                | Save, Discard and Test need `canEditManifests && canReadDrafts` (§6.8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 24  | UX (medium)                                              | Disabled "Saved draft" option with a misleading reason for non-readers                                                                                     | Test tab offers Published only (§6.8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 25  | UX (medium)                                              | Orphan buttons unclear; destructive action unconfirmed                                                                                                     | **Keep editing draft** / **Discard draft and load published** with `ConfirmModal` (§8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 26  | UX (medium/low)                                          | No loading, partial-failure or stale states; no budget visibility                                                                                          | `LoadingPlaceholder`, warning `Alert`, silent refetch, spinner during retry, 80 % budget warning (§6.8, §8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 27  | Observability (high)                                     | Metrics had no home: the app process has no collectors or tracer                                                                                           | `pkg/app/metrics.go`, app metrics endpoint, app tracer (§9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 28  | Observability (high)                                     | Names broke conventions (`_total` gauge, missing `registry_` prefix)                                                                                       | Renamed set with refused-writes reasons, migration counter and fetch histogram (§9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 29  | Observability (high)                                     | `inline_draft_ignored` log named possibly never-published manifests                                                                                        | Logs carry counts only; no draft metric has `manifest`/`query` labels (§9, T6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 30  | Observability (medium/low)                               | Spans unnamed; existing log keys; audit vs warnings                                                                                                        | Span names, attributes and `ErrorSource`; existing keys; audit lines separate (§9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| 31  | Testing (high)                                           | Playwright can't restart Grafana                                                                                                                           | CI step `docker compose restart grafana` plus `@after-restart` spec (§9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 32  | Testing (high)                                           | Two-backend test impossible with the compose file                                                                                                          | Go `-race` test with two `Service` instances and an injected stale envelope; phase 0 (c) manual (§9, §12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 33  | Testing (high)                                           | REG-FR-12 acceptance fragile, needs data set up                                                                                                            | Canary draft in `beforeAll`; allowlist for `secureJsonFields` (§9, REG-FR-12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 34  | Testing (medium)                                         | Name probing, SA path, log capture and downgrade lacked realistic tests                                                                                    | e2e `403` parity and a never-published draft run against `mockapi`; canary log/span capture; Go downgrade test (§9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 35  | Testing (low)                                            | Jest coverage and decode fuzzing                                                                                                                           | `permissionsFrom`, `ManifestsPage`, `TestTab` tests; envelope decode fuzz target (§9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 36  | Codex (P1, security)                                     | Migration triggered by "any app route" never runs when a non-reader is first: the browser reads `/settings` directly, which doesn't reach the app backend  | Mandatory barrier: every page load calls `POST registry/ensure-migrated` before reading settings; the datasource triggers it on finding inline drafts; operator step and health flag; residual R5; test with a `Viewer` first (§6.7, §7, §9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 37  | Copilot (security)                                       | Never-published names in existing audit, error, query logs and traces; AUD-FR-04 and OBS-FR-01 require names                                               | Naming rule `unpublished:<draftId>` for every log, audit line, trace and metric; AUD-FR-04 and OBS-FR-01 amended; lifecycle canary test (§6.9, REG-NFR-08)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 38  | Copilot (P2)                                             | Draft saves checked only the draft half; a concurrent publish is missed                                                                                    | Every write checks both halves (§6.1)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 39  | Copilot (P2)                                             | Placeholders unreachable by readers                                                                                                                        | Placeholders carry a `draftEtag` and are listed and loadable by readers (§6.1, §6.5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 40  | Copilot (security)                                       | Datasource `plugins:write` removal depended on an RFC 0004 phase 0 outcome with no failure path                                                            | Removal unconditional; published reads go through `GET internal/manifests/{name}` when no read-only permission exists (§6.3, §6.5, §12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 41  | Copilot (security)                                       | Two envelopes saved at the same `seq` are indistinguishable                                                                                                | Write identity `seq.<random id>` mirrored and required everywhere (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 42  | Copilot (security)                                       | Missing `draftsSeq`: elapsed-time reseed can promote an older copy; datasource reads not refused                                                           | Datasource reads refused too; reseed only from a proven-current copy (phase 0 (h)) or after restarting every replica (§6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 43  | Copilot (medium)                                         | Revision-number comparison misses rollbacks, same-number rewrites and missing bases                                                                        | `baseDigest` plus `baseRevision`; notices for each case (§6.1, §6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 44  | Copilot (P2)                                             | Single-draft response lacked the stale flag                                                                                                                | `stale` (and `baseChanged`, `conflicts`) added (§6.5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 45  | Copilot (security)                                       | A stale context without the envelope could rebuild it and overwrite migrated drafts                                                                        | Absence cross-checked with `secureJsonFields.registryDrafts`; only the guarded first migration initialises the identity (§6.4, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 46  | Copilot (security)                                       | Over-limit legacy drafts make migration fail and stay public                                                                                               | Migration admits legacy drafts beyond the count limit; over physical capacity it doesn't run, readers get a remediation alert, nothing is partly migrated; pre-upgrade check (§6.7, R5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 47  | Copilot (medium)                                         | Add-only merge drops divergent inline edits and resurrects discarded drafts                                                                                | Divergent versions kept privately under `conflicts`; 30-day tombstones (§6.1, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 48  | Copilot (security)                                       | Settings reads bypass app routes; legacy writers re-expose drafts; non-writer-triggered migration can overwrite                                            | Barrier kept (row 36); legacy writers drained by the upgrade note and picked up losslessly; the migration save is one write per org in the RFC 0004 §6.7 class; capacity-blocked state explicit (§6.7). Thread left for the reviewer and owner                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 49  | Copilot (medium)                                         | Save/Discard/Test gated on `canEditManifests` blocks `drafts:run`-only users                                                                               | `canWriteDrafts`/`canRunDrafts` each combined with `canReadDrafts` (§6.8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 50  | Copilot (security)                                       | Draft-run traces and transport errors export the draft's host and path                                                                                     | Draft-execution flag; spans and query logs omit URL, path and statement; URL dropped from transport errors; canary run test (§6.9, REG-NFR-08)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 51  | Copilot (medium)                                         | Provisioning preserving the envelope was measured but not a gate                                                                                           | Phase 0 gate (g) (§12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 52  | Copilot (comment on b8f4a6d, medium)                     | Provisioning re-applies `jsonData` on the upgrade restart and erases legacy inline drafts before migration                                                 | Pre-existing on every restart today (REG-FR-11), not widened; upgrade note to publish or export before restarting a provisioned Grafana; non-provisioned upgrade restart tested (§6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 53  | Copilot (comment on b8f4a6d, design)                     | `ensure-migrated` open to viewers and the datasource SA conflicts with RFC 0004's route table                                                              | Explicit `AppAccessNoInput` route class with identity, org and app-access checks, no input, boolean output; RFC 0004 table amendment listed (§6.5, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 54  | Codex (P2)                                               | Capacity-blocked migration directs users to publish or discard, but those writes go through the envelope store and would fail too                          | While blocked the registry stays in legacy mode: publish, discard and delete work on inline drafts as today, new or growing saves get `409 migration_blocked`, and the barrier migrates once the rest fits (§6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 55  | Codex (P2)                                               | Inline draft colliding with a placeholder after a discard is neither added nor kept, then removed from `jsonData`                                          | Clock-free merge table: a placeholder collision goes to `conflicts`, the placeholder stays until a reader picks (§6.7); test                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 56  | Copilot (medium)                                         | REG-FR-16 "keep every draft" contradicts the merge: inline edits dropped, discarded drafts resurrected                                                     | Merge by content digest: only exact matches of stored or removed versions are dropped; tombstoned names go to `conflicts`, never back into a live slot (§6.1, §6.7); REG-FR-16 reworded                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 57  | Copilot (P1, security)                                   | Old replicas can re-expose drafts after migration; R5 covers only the first window                                                                         | G1 claimed from cutover only (G4); upgrade note requires draining old replicas; `legacy_draft_write` audit, `legacyWriterSeenAt` health field and reader alert; R6 and T16 (§6.7, §7). Thread left for the reviewer and owner                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 58  | Copilot (security)                                       | AUD-FR-04 names vs REG-NFR-08; existing emitters log never-published names                                                                                 | Already fixed in revision 6 (row 37, naming rule §6.9); revision 7 adds `draftId` propagation to the datasource (row 65). Thread left for the reviewer                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 59  | Copilot (medium)                                         | Placeholders unreachable by readers; recreate flow breaks                                                                                                  | Already fixed in revision 6 (row 39); revision 7 adds `draftId` and `conflicts` to placeholder answers (§6.5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 60  | Copilot (P2)                                             | `manifest?draft=true` would change shape to `{draft, published}`                                                                                           | Snapshot stays internal; the resource serialises only the selected manifest as today (§6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 61  | Copilot (security)                                       | `io.LimitReader` hides overflow; padded JSON parses                                                                                                        | Read `draftsDecodedMax + 1` and refuse above; encoded size checked first; padded-envelope regression and fuzz cases (§6.1, T8)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 62  | Copilot (medium)                                         | 100-draft limit in REG-NFR-07 rejects migrated 101-draft envelopes                                                                                         | Count limit only when a save creates a new name; never on decode (§6.1, REG-NFR-07)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 63  | Copilot (security)                                       | Provisioning drops `draftsVersion` every restart, locking drafts until an admin reseeds                                                                    | Automatic proven-current recovery in the barrier; without proof, a distinct alert and `draftsLocked` health state; use case 6 and the after-restart test save and run a draft (§5, §6.4, §9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 64  | Copilot (security)                                       | Process cache keyed by a public write identity leaks across orgs                                                                                           | Cache and watermark keyed by org and settings identity; two-org test; T15 (§6.2, §6.4)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 65  | Copilot (medium)                                         | `draftId` not returned to readers or the datasource                                                                                                        | Returned in both draft routes and the snapshot, stored in the examples, propagated into the run context (§6.1, §6.5, §6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 66  | Copilot (security)                                       | Capacity check misses envelopes over `draftsBudget` or `draftsDecodedMax`                                                                                  | Every byte bound blocks migration and merge (§6.7); REG-FR-16 updated; tests for both bounds                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 67  | Copilot (medium)                                         | Blocked state has no reader access to inline drafts; draft runs fall back silently                                                                         | Legacy reads with `legacy: true` and `blocked`; draft runs get `409 migration_blocked`, never a published fallback (§6.5, §6.6)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 68  | Copilot (security)                                       | Legacy writes drop `draftsVersion`, so the merge is refused and inline drafts stay public                                                                  | Same proven-current recovery as row 63, merging in the same write; test with a legacy write that removes the mirror (§6.4, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 69  | Copilot (security)                                       | Tombstone timestamps can't order legacy edits (clock skew; 30-day expiry)                                                                                  | Merge uses content digests, never clocks; tombstones never expire by time, oldest dropped only for space, which sends replays to `conflicts` (§6.1, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 70  | Copilot (medium)                                         | A later merge over the byte limits fails and leaves inline copies public with no cleanup mode                                                              | Blocked-merge state: both sets kept, legacy reads, publish/discard/delete allowed, saves and runs refused, retried after every write (§6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 71  | Copilot (medium)                                         | Newer inline draft for a placeholder-only name is lost                                                                                                     | Same as row 55                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 72  | Copilot (security)                                       | `internal/manifests` path never sees `jsonData`, so dashboard-only orgs never migrate                                                                      | Both internal app handlers run the barrier before answering; tested without a browser on both transports (§6.5, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 73  | Copilot (security)                                       | Unwrapped `url.Error` still carries the host (`net.DNSError`, `pkg/netguard/dialer.go`)                                                                    | Transport errors replaced by a fixed, target-free class; canary DNS, connection and TLS tests (§6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 74  | Copilot (medium)                                         | Fallback route needs `registry:read` but the datasource isn't granted it                                                                                   | `registry:read` granted when phase 0 (e) selects that path; Go test (§6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 75  | Copilot (design)                                         | Waiting for RFC 0004 phase 2 to remove `plugins:write` blocks this RFC                                                                                     | Phase 1 owns the removal: switch reads, remove write, then grant `drafts:read` (§12, §13); RFC 0004 cross-check to be recorded on #69                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 76  | RFC 0007 cross-check (#73)                               | 0007 §6.2/§6.5/§6.9 need 0005 to name its inner-layer role, both-halves checks and phase 2 mapping                                                         | §6.2 RFC 0007 alignment; §13 dependency; phase 2 maps drafts to `ManifestDraft`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 77  | Codex (P2) and Copilot round 4 (low)                     | Pruning a name's last tombstone for space lets a later inline replay hit the merge's `nothing` row and resurrect a discarded draft                         | Confirmed. Removal evidence is never fully dropped: the name moves to `removedNames`, which the merge treats as tombstones without a match (→ `conflicts`); a write that would evict it gets `413`; replay-after-prune test (§6.1, §6.7, T10, decision 12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 78  | Codex (P2) and Copilot round 4 (low)                     | A conflict retained under a name with no live draft or placeholder has no list entry, detail response or tag to resolve it                                 | Confirmed. The merge creates a private `conflict` placeholder (`draftId`, `draftEtag`) in the same write, so the list, detail and conditional-save contracts apply; removed with the last conflict (§6.1, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 79  | Copilot round 4 (P2)                                     | A blocked merge can hold inline and envelope drafts under one name, but the routes take only `{name}` and one tag; conflicts lack a selector               | Confirmed. Source-aware reads and publish/discard (`source`, per-source precondition: combined `etag` or legacy `etag` plus `inlineDigest`, `409 source_required` without it); `conflictId` per conflict with conditional **Use this version**/**Discard** routes (§6.1, §6.5, §6.7, T18)                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 80  | Copilot round 4 (security) and Copilot PR comment item 1 | `ensure-migrated` lets an app-access-only caller trigger an unfenced whole-settings migration write that can overwrite another replica's publish or delete | Confirmed; RFC 0004 §6.2 option 2 adopted. `ensure-migrated` and the internal routes are status-only and never write; the migration step runs only inside a full-set writer's own write request (every registry write and the new `POST registry/migrate`, auto-called on a full-set writer's page load), or conditional on the read version with a CAS store; datasource draft runs get `409 migration_pending` until then; R5 window now unbounded but visible (health, gauge, alert); decision 11 for the owner; no-write and paused-replica tests (§6.5, §6.6, §6.7, T17). The timed barrier details (30 s settle, 10 s deadline, `migratedAt`) are not adopted: RFC 0004 removed them in revision 14 (its row 91). Thread left open for the reviewer and owner |
| 81  | Copilot round 4 (P2)                                     | `registry:read` was granted only after `plugins:write` removal, but the datasource switches to the route that needs it before that                         | Confirmed. `registry:read` is granted by RFC 0004 phase 2 before the switch; only `drafts:read` waits for a release without `plugins:write` (§6.3, §6.9, §12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 82  | Copilot round 4 (low) and Copilot PR comment item 4      | Rollout still assigns the `plugins:write` removal to this RFC and calls RFC 0004's removal conditional; release constraint missing                         | Confirmed. RFC 0004 phase 2 owns the unconditional removal; in its fallback case this RFC's phase 1 ships in the same release; `drafts:read` never in a release holding `plugins:write`; e2e draft run right after the upgrade (§1, §6.3, §12, §13)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 83  | Copilot PR comment (re-review of f15bfe5)                | Items 1–6 and the internal-pool admission contract                                                                                                         | Items 1 and 4: rows 80 and 82; items 2 and 3: rows 77–79; item 5: row 85; item 6: row 86; admission: row 84                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 84  | RFC 0004 cross-check (#69, PR note)                      | `ensure-migrated` contract, rollout order, internal-pool admission and RFC 0006 contributors                                                               | Note item 1 (timed barrier) is superseded by RFC 0004 revision 14 (row 91 there); option 2 adopted instead (row 80). Item 2: row 82. Item 3: internal routes use RFC 0004's internal pool of 4, wait then `503`, never `429` (§6.5). Item 4: row 85                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 85  | RFC 0006 cross-check (#72)                               | Migration, inline re-import and "Use this version" must carry `contributors` or leave them absent                                                          | Carried unchanged by envelope-to-envelope paths; absent on paths built from inline data (read as `"unknown"`); "Use this version" stores `"unknown"`; tests (§6.1, §6.7, §13)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 86  | RFC 0007 cross-check (#73, PR note)                      | Inner-layer `Store`, both-halves checks and phase 2's encrypted `ManifestDraft` mapping                                                                    | Inner layer and both-halves checks already in revision 7 (§6.2, row 76); phase 2 now names AES-256-GCM per RFC 0007 §6.5a, keyed-hash object names and the encrypted fields, with a plaintext-absence test (§12, §13)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 87  | Copilot round 5 (high, security)                         | Delete leaves no removal evidence, so a legacy replay recreates a deleted draft                                                                            | Confirmed. Every removal records evidence: delete tombstones the live draft and every retained conflict, a placeholder-only name goes to `removedFilter`; delete-then-replay tests (§6.1). Thread left open for the reviewer                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 88  | Copilot round 5 (high, security)                         | Equal update timestamps don't prove the decrypted envelope is current                                                                                      | Confirmed. Automatic recovery needs a commit-unique row value; a timestamp is not a proof; otherwise the locked, operator-reseed path; phase 0 (h) tests equal-timestamp writes (§6.4, §12, decision 13). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 89  | Copilot round 5 (high, security)                         | The no-draft fallback runs the published revision on a draft-only connection                                                                               | Confirmed against RFC 0004 §6.6. A draft-only connection with no draft gets `404 no_draft` and sends nothing until explicit conversion; health check stays non-executing (§6.6, T19, REG-FR-14). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 90  | Copilot round 5 (high, security)                         | Cleanup while the first migration is blocked writes no removal evidence, so a later replay resurrects                                                      | Confirmed. Each such cleanup writes a minimal evidence-only envelope in the same write, turning the state into the equivalent blocked merge; refused with `413` rather than removing without evidence (§6.7). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 91  | Copilot round 5 (high, security)                         | Missing identity plus capacity pressure blocks the cleanup that would let the merge fit                                                                    | Confirmed. Re-mirroring the identity is its own step and never waits for the merge; an over-capacity merge enters the blocked state with source-aware cleanup; operator reseed likewise (§6.4). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 92  | Copilot round 5 (high, security)                         | Draining the last legacy replica doesn't remove drafts it already wrote inline                                                                             | Confirmed. Cutover is a checked state: a full-set write after the drain leaves no inline draft and none recurs; `ensure-migrated` answers `pending` while inline drafts remain; health `cutover`; G4, R6, REG-FR-16 aligned (§4, §6.7, §7). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 93  | Copilot round 5 (high)                                   | "Same set of drafts" for concurrent migrations overclaims: two requests with different changes lose one                                                    | Confirmed. Idempotence scoped to unchanged input; the different-changes case is RFC 0004 §6.7's lost update, unchanged (§6.7, REG-FR-16)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 94  | Copilot round 5 (high, security)                         | A provisioning source that holds drafts re-exposes them on every restart                                                                                   | Confirmed. Upgrade note requires removing drafts from provisioned `jsonData`; recurrence detected (`provisioned_inline_draft`, `provisionedInlineDrafts`, reader alert) and keeps cutover incomplete; restart test (§6.7, R6). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 95  | Copilot round 5 (high, security)                         | Format-1 inline drafts reach non-readers through `normalize` while pending or blocked                                                                      | Confirmed on `mvp` (`src/shared/registry.ts` `normalize` passes `draft` through). `normalize` drops inline drafts and never-published entries whatever the format; readers use the gated legacy reads; Jest and non-reader tests (§6.8, REG-FR-12). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 96  | Copilot round 5 (high, security)                         | Removing `plugins:write` when the first new replica starts breaks older replicas' published reads                                                          | Confirmed against RFC 0004 §6.5 (revision 15). Fallback: phase 1 is release B, installed only after release A (route, `registry:read`, `plugins:write` kept) is fully rolled out, behind the exact-set registration gate; mixed-version tests (§1, §6.3, §12, §13). Thread left open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| 97  | Copilot round 5 (medium)                                 | 1 MiB can't hold four maximum-size poorly compressible drafts (1,156,184 bytes measured)                                                                   | Confirmed. Worst-case fixture defined (random-text 256 KiB manifests, removal filter, tombstones); ceiling raised to 1.5 MiB, gated on that fixture and phase 0 (f); a smaller guarantee needs owner sign-off (§6.1, REG-NFR-07, decision 14)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 98  | Copilot round 5 (medium)                                 | The 30 s admission record misroutes cold calls and lets other service accounts use reserved slots                                                          | Confirmed. Adopted RFC 0004 §6.3 (revision 15): admission by verified managed-datasource identity and route, reader check uncached inside the slot, everyone else on the end-user bound; cold-start and second-SA tests (§6.5, REG-FR-14)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 99  | Copilot round 5 (medium)                                 | Source selection doesn't cover `publish-preview`, so the inline candidate can't be previewed                                                               | Confirmed. `publish-preview` takes `source` and its precondition; the source and `inlineDigest` are bound into the preview digest; mismatched publish gets `409 preview_mismatch` (§6.5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 100 | Copilot round 5 (medium)                                 | First migration drops retained empty entries kept for connections                                                                                          | Confirmed. They become `connections` placeholders with fresh IDs and tags; upgrade test (§6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 101 | Copilot round 5 (medium)                                 | `ensure-migrated` can't tell the page a missing identity is recoverable                                                                                    | Confirmed. `recovery` (`none`, `recoverable`, `reseed_required`) in the status answer, evaluated read-only; the page migrates for full-set writers; test (§6.5, §6.7)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 102 | Copilot round 5 (medium)                                 | Unlabelled per-org gauges are ambiguous in a multi-org process                                                                                             | Confirmed. `org` label on draft count, envelope size and `entire_drafts_migration_pending` (RFC 0004 §6.2's name); two-org test (§9, REG-NFR-09)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 103 | Copilot PR comment (re-review of cfa5e6b, P2)            | `removedNames` is never evicted and can exhaust the budget permanently                                                                                     | Confirmed. Replaced by `removedFilter`, a fixed-size Bloom filter: no false negatives (replay protection kept), false positives only route a replay to `conflicts`, constant size reserved in the budget; removal-dominated budget test (§6.1, decision 12)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 104 | Copilot PR comment (re-review of cfa5e6b)                | Items 1–5                                                                                                                                                  | Item 1: row 95; item 2: row 94; item 3: row 91; item 4: row 93; item 5: row 96; additional P2: row 103                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
