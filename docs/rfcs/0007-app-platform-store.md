# RFC 0007: App Platform registry store — manifests as Grafana resources with compare-and-swap writes

| Field          | Value                                                                                                                                                                                            |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Status         | Draft (revision 15, after Copilot and Codex review)                                                                                                                                              |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                |
| Created        | 2026-12-21                                                                                                                                                                                       |
| Area           | registry, scalability, reliability, security                                                                                                                                                     |
| Requirements   | [registry-store.md](../requirements/registry-store.md) (`RST-*`, all `Proposed (RFC 0007)`)                                                                                                      |
| Related        | REG-FR-07, REG-FR-08, REG-FR-10, REG-FR-11, REG-NFR-01…REG-NFR-05, SEC-FR-09, AUD-FR-04; RFC 0001 (#61) §12; RFC 0004 (#69) §6.7, T13, phase 4; RFC 0005 (#71) §6.2, phase 2; RFC 0006 (#72) T11 |
| Backlog item   | `RFC backlog` epic (#70): "App Platform registry store (`DatasourceDefinition` kind, REG-FR-10)"                                                                                                 |
| Decision owner | Repository owner                                                                                                                                                                                 |

## 1. Summary

The manifest registry lives in **one JSON document**: the app's plugin settings,
`jsonData.registry` (`pkg/registry/registry.go`). Every write reads the whole settings document,
changes one entry under a **process-local** mutex and writes the whole document back with an
**unconditional** `POST /api/plugins/yesoreyeram-entire-app/settings` (`pkg/registry/service.go`,
`update`; `pkg/registry/grafana.go`, `SaveSettings`). On a single Grafana server the per-entry `etag`
check is atomic; across replicas it is not, so two servers can both pass the check and the second save
silently drops the first one's change (REG-FR-07 is `Partial` for this reason).

Three open RFCs and one backlog item work around that gap instead of fixing it: RFC 0004 refuses partial registry roles until
a compare-and-swap store exists (§6.7, T13, phase 4), RFC 0005 keeps drafts in one encrypted settings
value until "the App Platform `Store`" (phase 2), RFC 0006 leaves a cross-replica window (T11), and
per-manifest ownership (backlog) needs manifests to be objects that permissions can name.

This RFC designs that store:

- a narrow, **entry-scoped `Store` interface** in `pkg/registry` (REG-FR-10), with conditional writes
  as its contract; today's settings document becomes one implementation of it, unchanged in behaviour;
- an **App Platform implementation** where every manifest, every published revision and every draft is
  its own Grafana API object in the org's namespace, and every write is **conditional on the
  `resourceVersion` it read**, enforced by Grafana's API server across replicas;
- a **one-way, resumable migration** from the settings document, and a **phase 0 platform gate**: the
  App Platform implementation is built only if Grafana (≥ 13.2, the plugin's `grafanaDependency`) lets
  an app plugin declare its own kinds **without extra infrastructure** and lets us restrict who may
  write them. If it doesn't, this RFC is revised or dismissed, and the settings store with RFC 0004's
  full-set rule stays.

Nothing changes for users except that concurrent edits on different servers become real conflicts
instead of lost updates, the registry stops having a 4 MiB ceiling, and the datasource reads one
manifest instead of the whole settings document on a cache miss.

## 2. Glossary

| Term                   | Meaning                                                                                                                                          |
| ---------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| **Registry**           | Every manifest of one org, with its published revision, history and draft (REG-FR-01…05).                                                        |
| **Entry**              | One manifest in the registry: `registry.Entry` today.                                                                                            |
| **Settings store**     | Today's storage: the whole registry in `jsonData.registry` of the app's plugin settings.                                                         |
| **App Platform store** | The proposed storage: Grafana API objects (Kubernetes-style resources) of kinds this plugin declares, served by Grafana's own API server.        |
| **Kind**               | A resource type with a schema, here `Manifest`, `ManifestRevision`, `ManifestDraft`, `RegistryJournal` and `RegistryState` (§6.3).               |
| **Namespace**          | The App Platform's tenant boundary; one per Grafana org (or stack). All objects of one registry live in its org's namespace.                     |
| **`resourceVersion`**  | The opaque version the API server gives every object on every write. An update or delete that names it succeeds only if the object is unchanged. |
| **CAS**                | Compare-and-swap: a write conditional on the version the writer read.                                                                            |
| **Registry admin**     | A user holding every registry write action (RFC 0004's SEC-FR-18 class; today an org `Admin`).                                                   |
| **Platform gate**      | Phase 0: the checks in §6.1 that must all pass, with evidence, before any App Platform code is written.                                          |

## 3. Motivation

Evidence in the code today:

1. **Lost updates across replicas.** `Service.update` serializes writes with `sync.Mutex`
   (`pkg/registry/service.go`), loads the settings, checks the entry `etag`, and saves the whole
   document unconditionally. Grafana's settings API has no precondition, so replica B can overwrite a
   publish or delete made on replica A seconds earlier. Nobody is told; the audit log records both
   writes as successes. This is RFC 0004 T13 and RFC 0006 T11.
2. **One size budget for the whole org.** The settings document is bounded at 4 MiB (REG-NFR-01;
   `maxAPIBytes` is 8 MiB in `pkg/registry/grafana.go`). An entry keeps its current revision, a draft
   and 10 history revisions, so a 256 KiB manifest (`manifest.MaxBytes`) can grow to ~3 MiB alone;
   RFC 0001 §12 notes that large composite manifests "need the App Platform store".
3. **Every cache miss reads everything.** The datasource resolves one manifest by fetching the whole
   settings document (`pkg/plugin/registry.go`, `fetch`), so read cost grows with the registry, not with
   the manifest a query needs.
4. **No object to attach permissions to.** RFC 0004 can only grant registry actions org-wide; per-team
   ownership needs each manifest to be an object that a scope can name (backlog item).
5. **Drafts share the published document's fate.** RFC 0005 moves them into one encrypted
   `secureJsonData` value, which keeps them confidential but makes every draft write rewrite every
   other draft, and still rides the same unconditional settings save.

Expected value: registry editors on multi-replica Grafana (any HA install, Grafana Cloud) stop losing
publishes and deletes silently; teams with many or large manifests stop hitting the size ceiling; and
the three security RFCs above can ship their final phases. We'd know by the two-backend concurrent
write test (§9) passing, `entire_registry_store_conflicts_total` counting refused writes instead of
the audit log showing overwritten ones, and RFC 0004 phase 4 shipping.

## 4. Goals and non-goals

**Goals**

- G1. Every registry write is atomic with its precondition **across replicas**: a write that read a
  stale version is refused with the existing `conflict` error, never applied.
- G2. A `Store` interface in `pkg/registry` that the service, the app routes and the datasource use,
  so the backend can change without UI changes (REG-FR-10).
- G3. Per-manifest storage: no registry-wide size ceiling; per-object limits stated and enforced before
  a write.
- G4. Writes still go through the app backend only (REG-FR-08): validation (`manifest.Parse`),
  attribution and audit can't be bypassed by writing the objects directly.
- G5. Drafts stay as confidential as RFC 0005 makes them, including at rest.
- G6. A migration that is idempotent, resumable after a crash, one-way, and detects any change it
  couldn't carry over.
- G7. Today's read guarantees hold: changes reach every replica within 30 s (REG-NFR-02), the last good
  copy is served for 10 min during an outage (REG-NFR-03), single-flight reads (REG-NFR-05).

**Non-goals**

- Per-manifest ownership (object-scoped permissions). This RFC makes it possible; the design is the
  backlog item's own RFC.
- Multi-org registries. The objects are namespaced per org, but the managed service account the
  backend writes with is single-org (`docs/requirements/registry.md`, Known limits); lifting that is
  separate (open question 4).
- Watch-based cache invalidation. The 30 s TTL stays; a watch is a later optimisation (§6.6).
- GitOps or `kubectl` editing of manifests. Direct writes are refused by design (G4); a supported
  import path is REG-FR-09 and REG-FR-11.
- An external API server, operator or database. Rejected (§10, alternative 2).
- Any change to the manifest format, to connections, or to plugin IDs and types.

## 5. Use cases

1. **HA install, two editors.** Ana publishes `billing-api` on server A while Ben, on server B, saves a
   draft of `billing-api` that he loaded before her publish. Today Ben's save can write Ana's old state
   back. After this RFC, Ben gets today's conflict message ("was changed by someone else after you
   opened it. Nothing was saved.") and loads the latest version.
2. **Two editors, two manifests.** Ana publishes `billing-api` and Ben deletes `old-api` at the same
   moment on different servers. Today one change can vanish; after this RFC both succeed, because they
   touch different objects.
3. **Large registry.** A platform team keeps 400 manifests, some with big composite definitions. Today
   publishing refuses past the settings budget; after this RFC each manifest has its own budget.
4. **Upgrade.** An admin upgrades the plugin on a 3-replica Grafana. The registry migrates once,
   without downtime for queries; a change written by an old replica during the rollout is either
   carried over or reported by name.
5. **Partial roles.** With RFC 0004 accepted, an org grants a team **Manifest author** only. Today that
   role is refused until CAS exists (RFC 0004 §6.7); after this RFC it works.

## 6. Proposal

### 6.1 Platform gate (phase 0)

The design depends on platform behaviour that this RFC can't assume: the Grafana plugin documentation
could not be read during drafting, so no platform fact below is taken as given. Phase 0 is a spike
against Grafana 13.2 (the minimum) and the latest release, with and without Grafana's unified storage,
recorded in this RFC with commands, versions and outputs. **Every check must pass**; any failure stops
the App Platform work and the RFC is revised or dismissed before phase 2. There is no "accept the risk"
outcome, and phase 2 starts only after a **security-architect sign-off row** in §15 confirms P4, P5,
P6, P8, P16 and P17.

| #   | Check                                                                                                                                                                                                                                                                                                                                                                                                                                | Why it matters                                                                       |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------ |
| P1  | An **app plugin** can declare its own kinds (schema, group, versions) and have **Grafana's own API server** serve them, with no external API server, operator or extra deployment.                                                                                                                                                                                                                                                   | Non-goal: no extra infrastructure.                                                   |
| P2  | Update and delete with a `resourceVersion` precondition are refused (`409 Conflict`) when the object changed, on every supported storage mode, **across two Grafana replicas sharing one database**.                                                                                                                                                                                                                                 | G1 is the whole point.                                                               |
| P3  | Create of an existing name is refused (`409 AlreadyExists`) across replicas.                                                                                                                                                                                                                                                                                                                                                         | Create-must-not-exist; §6.8 claim.                                                   |
| P4  | The verbs `create`, `update`, `patch`, `delete`, `deletecollection` and every subresource on the kinds can be limited to **the app's managed service account**. Evidence that **no other identity** gets them: org `Admin`, Grafana server admins, `plugins:write` holders, other plugins' service accounts, the datasource's account, provisioning and import pipelines, server-internal identities and Cloud access-policy tokens. | G4: otherwise validation and audit are bypassable.                                   |
| P5  | `get`, `list`, `watch` and any search on `ManifestDraft` and `RegistryJournal` can be limited the same way (no basic role, no other service account), and `RegistryState` to the app's and the datasource's accounts. `RegistryState` keeps migration source names and digests only in `spec.sealed`.                                                                                                                                | G5.                                                                                  |
| P6  | The namespace for an org is derivable in the backend from the plugin context, and objects in one namespace are invisible to a token of another org.                                                                                                                                                                                                                                                                                  | Tenant isolation.                                                                    |
| P7  | The per-object size limit, list pagination and any per-namespace quota are documented or measured.                                                                                                                                                                                                                                                                                                                                   | G3, §6.7.                                                                            |
| P8  | The app's managed service account (`plugin.json` `iam`) can be granted exactly the verbs on exactly these kinds, and the datasource's account read-only access to `Manifest`, `ManifestRevision` and `RegistryState`.                                                                                                                                                                                                                | Least privilege.                                                                     |
| P9  | Kinds declared by the plugin survive plugin upgrade, downgrade and uninstall without deleting data, and the behaviour on uninstall is documented.                                                                                                                                                                                                                                                                                    | Data safety; §6.8 step 6, §12 rollback.                                              |
| P10 | The platform's own audit or history for these objects does not copy draft content to a place readable by users who can't read drafts.                                                                                                                                                                                                                                                                                                | G5.                                                                                  |
| P11 | A `get` right after a write on another replica returns that write (linearizable read, not a lagging watch cache), or a read option that guarantees it exists.                                                                                                                                                                                                                                                                        | §6.5 checks and outcome re-reads.                                                    |
| P12 | A write whose client timed out can't commit later than a known bound (measured).                                                                                                                                                                                                                                                                                                                                                     | §6.5 unknown outcomes.                                                               |
| P13 | Label selectors and `deletecollection` work; whether owner references are garbage-collected is recorded.                                                                                                                                                                                                                                                                                                                             | §6.5 delete and sweeper.                                                             |
| P14 | The nested datasource keeps its own managed service account, distinct from the app's.                                                                                                                                                                                                                                                                                                                                                | T10.                                                                                 |
| P15 | API rate limits per namespace or per client are documented or measured.                                                                                                                                                                                                                                                                                                                                                              | Sweeper, migration and list budgets.                                                 |
| P16 | Who may `get` and `list` `Manifest` and `ManifestRevision` can be set to **exactly today's audience** for published manifests: users who can open the app or query an Entire connection (REG-NFR-04).                                                                                                                                                                                                                                | Published read audience neither widens nor narrows.                                  |
| P17 | A plugin settings save that carries **only** `secureJsonData` leaves `jsonData` and every secure key it doesn't name unchanged, across two replicas.                                                                                                                                                                                                                                                                                 | §6.5a: a delayed key-ring save can't replace another ring or restore stale settings. |

If P4 or P5 fails but the platform can call the plugin backend for **validating admission** on every
request, the stricter rule applies: admission refuses every request whose identity is not the app's
service account, matched by its **immutable UID** (never its name or login), and **fails closed** when
the plugin backend is unreachable. If neither is possible, the gate fails.

The spike is not a one-off: the authorization checks (P4, P5, P6, P16) become tests (RST-SEC-01…03)
that run in the two-replica CI matrix (RST-NFR-01) on the minimum and latest Grafana, and the backend
**refuses to activate** the App Platform store on a Grafana version outside the tested range
(RST-SEC-05).

The spike also records whether the platform offers a **watch** and a dry-run write, which §6.6 and §9
would use if present.

### 6.2 `Store` interface (`pkg/registry`, REG-FR-10)

Today `Service` holds a `SettingsStore` (whole-document `LoadSettings`/`SaveSettings`). It moves behind
a `Store` interface whose **reads** are entry-scoped and whose **writes** are whole registry operations,
each with its preconditions, so that every implementation decides its own steps (the settings store
keeps publishing atomic, as today):

```go
// Version is an opaque precondition: an App Platform resourceVersion, or
// the settings store's per-entry etag. Empty means "must not exist".
type Version string

// Expected is what a writer read: the published half and the draft half
// (RFC 0005's combined etag). Every write checks both.
type Expected struct{ Published, Draft Version }

type Capabilities struct {
	CrossReplicaCAS bool // false for the settings store, and on any error reading the store state
}

type Store interface {
	Capabilities(ctx context.Context) Capabilities

	// Reads.
	Get(ctx context.Context, name string) (*EntryView, error) // published half and versions; ErrNotFound
	List(ctx context.Context, cont string, limit int) ([]EntryView, string, error)
	Draft(ctx context.Context, name string) (*DraftView, error) // decrypted; app backend only
	Revision(ctx context.Context, name string, revision int) (*Revision, error)

	// Writes. Each returns ErrConflict when any precondition fails, and
	// ErrOutcomeUnknown when the commit's result can't be established (§6.5).
	SaveDraft(ctx context.Context, name string, d Draft, exp Expected) (Expected, error)
	DiscardDraft(ctx context.Context, name string, exp Expected) (Expected, error)
	Publish(ctx context.Context, name string, p PublishRequest, exp Expected) (Expected, error)
	Restore(ctx context.Context, name string, revision int, exp Expected) (Expected, error)
	Delete(ctx context.Context, name string, exp Expected) error
}
```

- **Contract tests** (`pkg/registry/storetest`) run the same suite against every implementation and a
  fake: conflict on either stale half, not-found vs conflict, create-must-not-exist, list pagination,
  outcome-unknown handling with an injected transport fault.
- **Settings implementation** keeps today's behaviour exactly: each write is one read-modify-write of
  `jsonData.registry` under the process mutex, with the entry `etag` as both halves until RFC 0005 splits
  them. It reports `CrossReplicaCAS: false`, which RFC 0004 §6.7 reads to keep its full-set rule.
- **RFC 0005 alignment.** RFC 0005 §6.2's snapshot interface (`Load`/`Save` of both halves) becomes the
  settings implementation's inner layer, not the public `Store`. If RFC 0005 ships first, its
  `Snapshot` is wrapped, not rewritten. Amendment needed (§6.9). RFC 0005's private drafts (its phase 1)
  are an **entry condition of phase 3** (migrating an existing registry, §6.8), so no writer that can
  overlap a migration keeps drafts in org-readable `jsonData`.
- **What changes outside `pkg/registry`.** `Service` keeps its methods, so the write routes in
  `pkg/app/app.go` don't change their requests. Two things do change, in phase 2: the write response
  returns **one entry** instead of the whole `Registry` (`pkg/app/app.go` returns `result.Registry`
  today), and the browser stops reading the registry from `GET /api/plugins/…/settings`
  (`src/shared/registry.ts`) in favour of app read routes (`GET manifests`, `GET manifests/{name}`),
  which RFC 0005 also introduces. The UI's components don't change.

### 6.3 Data model (App Platform store)

The API group is derived from the plugin ID as the platform requires (recorded in phase 0; written
`<group>` below), version `v0alpha1` until phase 4, then `v1`. The backlog and REG-FR-10 call the
kind `DatasourceDefinition`; this RFC splits it into the kinds below and names the main one `Manifest`,
the product's own word. REG-FR-10's text is updated in phase 1. All five kinds are namespaced:

| Kind               | Resource            | `metadata.name`                                           | Mutable | Holds                                                                                                                                                                                                                                                                                                                                             |
| ------------------ | ------------------- | --------------------------------------------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Manifest`         | `manifests`         | object name of the manifest (§6.4)                        | yes     | `spec.name`, `spec.incarnation` (random 128-bit ID given when the entry is first created), `spec.deleted` (tombstone), `spec.current` (revision number, its `ManifestRevision` name, content, `publishedAt`, `publishedBy`, `summary`), `spec.history` (revision object names, newest first, ≤ `HistoryLimit`), `spec.sealed` (§6.5a)             |
| `ManifestRevision` | `manifestrevisions` | `r-<incarnation>-<N>`                                     | no      | One published revision: content, number, `publishedAt`, `publishedBy`, `summary`, `sha256` of the content, `spec.sealed`. Label `entire.manifest/incarnation=<incarnation>`.                                                                                                                                                                      |
| `ManifestDraft`    | `manifestdrafts`    | `d-<base32(HMAC-SHA256(nameKey, namespace ‖ name))[:40]>` | yes     | Plaintext envelope: `updatedAt`, `keyId`, `nonce` and the **incarnation** (a random ID that reveals nothing about the name, needed before decryption because it is bound into the AAD). Everything else, **including the registry name**, `baseRevision`, `baseDigest`, `updatedBy` and RFC 0006 contributors, is AES-256-GCM ciphertext (§6.5a). |
| `RegistryJournal`  | `registryjournals`  | operation ID                                              | no      | One settings-store write (§6.8 step 5): operation ID, time, entry digest. No name, no content. Deleted in phase 4.                                                                                                                                                                                                                                |
| `RegistryState`    | `registrystates`    | `registry` (singleton)                                    | yes     | Store phase, migration run (§6.8), ring ID and key-check values (§6.5a), RFC 0006's policy (sealed), `entryCount`, `generations`, `committedCreates`, `firstPublishes` and aborted operation IDs (sealed, §6.5, §6.7), store schema version.                                                                                                      |

- **One read per query.** `Manifest` carries the current content, so the datasource resolves a query
  with one `get`, as it does from its cache today. A `Manifest` with `spec.deleted` or without
  `spec.current` is "not found" to the datasource.
- **History as separate, immutable objects.** An entry with 10 revisions doesn't have to fit one
  object, revisions can't be edited after publish (RFC 0006's evidence relies on that), and raising the
  history limit later doesn't touch the hot object.
- **Never-published names stay hidden.** No `Manifest` exists until the first publish, and a draft's
  object name is a keyed hash, so users and service accounts that can read published manifests learn
  nothing about drafts (RFC 0005 keeps never-published names confidential).
- **Identities.** `publishedBy` keeps today's value and audience (it is in org-readable `jsonData`
  today). RFC 0006's actor hashes and approval evidence go only into `spec.sealed`, never plaintext.
- **`etag` stays opaque to the UI and carries both halves.** The browser keeps sending one `etag`
  (REG-FR-07). With this store it is an opaque encoding of both versions the caller read, the
  `Manifest`'s `resourceVersion` (or empty) and, for callers who may read drafts, the `ManifestDraft`'s,
  so the backend reconstructs `Expected{Published, Draft}` from it whether or not RFC 0005 has shipped;
  RFC 0005's separate `draftEtag`, once it ships, is the same draft half. The UI never parses it.
- **No status subresource, no controller.**

### 6.4 Names

Kubernetes-style object names are DNS subdomains (lowercase alphanumerics, `-`, `.`, ≤ 253 characters).
New manifest names already match `^[a-z0-9][a-z0-9-]*$`, ≤ 100 characters
(`pkg/registry/service.go`, `newNamePattern`, `maxNameLength`), and are used unchanged for `Manifest`.
**Legacy names** stored by earlier builds may contain anything (RFC 0001 notes names with `/`), so:

- a name that is a valid object name maps to itself;
- any other name maps to `x-` followed by the first 40 characters of the **lowercase, unpadded RFC 4648
  base32** encoding of `sha256(name)`; `spec.name` keeps the real name. New names may not match
  `^x-[a-z2-7]{40}$` (RST-FR-04), so a new name can't take a legacy name's slot. An **existing** entry whose name already matches
  that reserved form (today's validator allows it) is routed through the hashed mapping too, so two
  existing entries can never map to the same object (migration test with both cases);
- every read compares `spec.name` with the requested name and refuses a mismatch;
- callers never see object names; lookups go through the mapping function;
- labels carry only the incarnation (32 hex characters), never a name, so the 63-character label limit
  and name confidentiality both hold.

### 6.5 Writes

Every write is one `Service` method, run in the app backend after authorization (today
`access.CanEditRegistry`, RFC 0004's actions once accepted), validated with `manifest.Parse`, attributed
to the signed-in user and audited (`pkg/app/app.go`, `auditArgs`), exactly as today. The **commit** of
every write is a single conditional write to one object; everything before it is invisible, everything
after it is clean-up that a later write or the sweeper finishes.

| Operation          | Steps (App Platform store)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Save draft         | 1. Read `Manifest`; refuse with `conflict` unless its version equals `Expected.Published` (empty = must not exist; a tombstone is cleaned up first, then treated as absent). 2. **Commit:** `PutDraft` conditional on `Expected.Draft` (create-must-not-exist when empty). The draft records `baseRevision` and `baseDigest`. A publish landing between 1 and 2 leaves a draft based on an older revision, shown as stale (RST-FR-09), never published as is. 3. **Post-commit check**, only for a save that read a published `Manifest` (non-empty `Expected.Published`): re-read `Manifest`; if it is now tombstoned, gone, or has an incarnation other than the one the draft's envelope carries, a delete won the race, so the save deletes its own draft conditionally on the version it just wrote and returns `conflict` ("This manifest was deleted while you were saving."); it never reports success for a draft that deletion has invalidated. A save of a **never-published** entry (empty `Expected.Published`) checks the opposite: it re-reads `Manifest` and `RegistryState`, and if a live `Manifest` now exists or a first publish of this draft object is committed (First publish below), a first publication won the race with an incarnation other than the save's, so the save deletes its own draft conditionally and returns `conflict`; absence is the expected case and passes. A draft carrying a **staged first publish** is treated like a lock: `conflict`. A save that creates a **new** entry takes its slot as in §6.7 (staged unconfirmed, committed by the `RegistryState` increment, then confirmed).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| Discard draft      | 1. Read `Manifest`; refuse with `conflict` unless its version equals `Expected.Published`, as a save does. 2. **Commit:** delete `ManifestDraft` conditional on `Expected.Draft`. A draft carrying a delete's lock is treated like a save does (§6.5 Delete): `conflict` while the lock is fresh, and a stale lock is broken only after the same `Manifest` fence. The rule holds for **every** draft write — save, discard and publish's draft step — so no path removes a lock without fencing the delete. A draft carrying a staged first publish is handled as Delete describes: `conflict` if committed, otherwise abort fence first.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| Publish            | For an entry with no live `Manifest` (empty `Expected.Published`) see **First publish**. 0. Read `ManifestDraft`; refuse with `conflict` unless its version equals `Expected.Draft` (empty = no draft must exist). The request's content is what gets published, as today: an import (`ManifestsPage.tsx`, `publish(name, m, null)`) or unsaved editor content (`ManifestPage.tsx`) publishes directly, with no stored draft needed. When a draft exists, its digest is recorded as the one the publish replaced; RFC 0004's "publish the stored draft" and RFC 0006's digest binding add their own checks on top once accepted. 1. Make sure the **already published** revision `N` has its `ManifestRevision` (create it from `Manifest.spec.current` if a crash left it missing; that content is already public). No object is created for the candidate before the commit, so an unpublished candidate is never readable by the published-read audience. 2. **Commit:** `PutManifest` conditional on `Expected.Published`, setting `current` to revision `N+1` with its content and pushing `N` onto `history`; RFC 0006's witness head is part of this same write (`spec.sealed`). 3. Create `ManifestRevision` `r-<incarnation>-<N+1>` from the committed `current` (idempotent; the sweeper creates it if this step is lost). 4. Delete the draft conditional on the version read in step 0; if it changed meanwhile, keep it (it is now stale) and audit "draft changed during publish". 5. Trim history.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| First publish      | Used when `Expected.Published` is empty: a new name, a draft-only entry, or a name with a retained tombstone. A create-must-not-exist `Manifest` can't be fenced (there is no object to change), so the **commit is a write to `RegistryState`**, the object that policy changes, slot reservations and abort fences also write. 0. Read `RegistryState` (version `S`, policy, counters) and apply its policy. 1. **Stage** in the entry's `ManifestDraft` (hashed name, nothing revealed): set `spec.sealed.staged` (operation ID, incarnation, content, digest, policy version) conditional on `Expected.Draft`, or create a staged-only `ManifestDraft` with create-must-not-exist when `Expected.Draft` is empty. From here a draft save, discard or draft-only delete of this entry gets `conflict` or must abort the stage first (Delete). 2. **Commit:** update `RegistryState` conditional on `S`, adding the operation ID to sealed `firstPublishes` (draft object name, staged version), incrementing `generations` (RFC 0006 S4's creation budget; at the budget, `409` `registry_full`) and, for a name with no draft, `entryCount` (§6.7). Any policy change, reservation or abort fence since step 0 makes it fail with `conflict`; the stage is then removed conditionally. 3. **Roll forward** (idempotent; the sweeper finishes it from `firstPublishes`): create `Manifest` with the staged incarnation and content (create-must-not-exist, or replace a retained tombstone conditionally, keeping its generations), create `ManifestRevision` 1, delete the draft conditionally on the staged version, then remove the operation ID from `firstPublishes`. The publish counts as landed from step 2 on (outcome resolution reads `firstPublishes` too).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| Restore a revision | Same as publish, with the restored revision's content and no draft step.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| Delete             | A **draft-only** entry (never published) is deleted by deleting its `ManifestDraft` conditional on `Expected.Draft`, with no `Manifest` or tombstone, so its name never becomes visible; its entry slot is released after the commit. If the draft it read carries a **staged first publish**: a stage committed in `RegistryState.firstPublishes` makes the delete `conflict` (the entry is being published); an uncommitted stage is first **aborted** by a conditional `RegistryState` write recording its operation ID, which makes the paused publisher's step 2 fail, and only then is the draft deleted conditionally. Whichever of the two `RegistryState` writes lands first wins. A published entry: connections are looked up first, as today (REG-FR-06). 1. **Draft lock:** set `spec.lock` (operation ID, time) on the `ManifestDraft` conditional on `Expected.Draft`, or create a lock-only `ManifestDraft` with create-must-not-exist when `Expected.Draft` is empty; a stale `Expected.Draft` gets `conflict`, so another editor's newer draft is never deleted. While the lock is held, draft saves get `conflict`. A lock never simply expires: a draft save that finds a lock older than 10× the P12 bound first **fences** the delete with a conditional write to the `Manifest` (setting `spec.fence` to its own operation ID), which changes the version the paused delete's tombstone commit is conditional on, and only then removes the lock conditionally. A delete that resumes after that gets `conflict`. 2. **Commit:** `PutManifest` conditional on `Expected.Published` with `spec.deleted = true` (a tombstone; connections see "not found" from here). If the commit fails, the lock is released conditionally. 3. Delete the locked draft (conditional on the lock's version) and the revisions with this incarnation's label, then **slim** the tombstone conditionally to a **retained generation tombstone**: `spec.deleted`, the incarnation and `spec.sealed` with RFC 0006's `head` and this generation's approval history, no content. It is "not found" to every reader and never removed automatically, because RFC 0006's replay classifier reads it (S4); generations are already counted against the creation budget when created, so deletes keep working at the budget. A first publish on a tombstoned name replaces the tombstone conditionally and keeps its generations in `spec.sealed.generations`. |

**Unknown outcomes.** When the commit times out or the connection drops, the service re-reads the
object (P11). Every write carries a random 128-bit **operation ID**, committed with it: in
`spec.current.operationId` (copied into the `ManifestRevision`, so it survives in `history`), in the
tombstone (`spec.deletedBy.operationId`), and inside the draft ciphertext. A publish is known to have
landed only if a revision with **its operation ID** is `current` or in `history` (or, for a first publish, is in `RegistryState.firstPublishes`) (the revision name or
number alone is not enough: two publishers from the same base both target `N+1`); a delete only if the
tombstone carries its operation ID, or the object is gone and the audit trail of this incarnation shows
its tombstone; a draft write only if the decrypted draft carries its operation ID. Otherwise the result is `503`
`outcome_unknown` ("We couldn't confirm the change was saved. Load the latest version to check before trying again."),
audited with `outcome=unknown`, never retried by the server, so nothing lands twice.

**Sweeper.** An idempotent clean-up runs in the app backend every 10 minutes (jittered) on every
replica, with conditional writes only: it finishes tombstones (down to retained generation tombstones), rolls
forward committed first publishes and confirms committed creates (§6.7), aborts uncommitted stages older
than 10× the P12 bound (abort fence first, as Delete), creates a missing `ManifestRevision` for a
committed `current`, deletes `ManifestRevision`s of incarnations that no longer have a `Manifest`, deletes
drafts whose incarnation has no `Manifest` and isn't a never-published draft (decrypted check),
re-encrypts drafts during key rotation and compacts the journal (§6.8 step 5). It also prunes revisions
a **live** `Manifest` no longer references (a publish that crashed after trimming `history` but before
deleting the evicted object): it **lists** the incarnation's revisions first, then reads the `Manifest`
uncached (P11), and deletes a listed revision only if its number is below `current` and absent from
`history`. A revision object exists only after its commit, so a revision listed before the read is
referenced by that read unless it was trimmed, and a trimmed number is never created again. It logs
counts, not names.

**Policy changes (RFC 0006).** A publish reads the approval policy from `RegistryState` and records the
policy version it applied in its `Manifest` commit. Making the policy **stricter** is a two-step change:
`RegistryState` records the new policy as `pending`, then the app writes a conditional fence
(`spec.policyFence`) to every `Manifest`, so any publish that read the old policy fails its commit with
`conflict` and re-reads; only when every manifest is fenced **and every first publish committed before `pending` has been
rolled forward** does the policy become `effective`, and the UI shows "Turning on…" until then. A
**first publish** has no `Manifest` to fence, so it commits by a conditional write to `RegistryState`
itself (§6.5 First publish): one that read the old policy fails its commit as soon as `pending` is
recorded, in an empty registry too. Relaxing the policy needs no fence. The two-backend test covers
enable-versus-publish, including a first publish paused between reading the policy and its commit, with
an empty registry.

**Draft–manifest binding.** The draft ciphertext's AAD includes the incarnation, so a draft left behind
by a deleted manifest can't decrypt as a draft of a new manifest with the same name.

#### 6.5a Draft confidentiality at rest

RFC 0005 keeps drafts in `secureJsonData`, which Grafana encrypts at rest. App Platform objects are
stored as plain JSON in Grafana's database, so moving drafts there unencrypted would weaken that
control. To keep it (G5):

- The app backend holds a **key ring** in the app's `secureJsonData` under
  `registryKeys.<ringId>`: `{nameKey, active, keys: {id: draftKey}}`, 256-bit keys, where `ringId` is
  random and `RegistryState` names the one in use. Every ring change (initialisation, takeover,
  rotation, **Destroy key**) writes a complete ring under a **new** ring ID with a **secure-only**
  settings save (no `jsonData`, P17) and then switches `RegistryState` to it conditionally, so a delayed
  save of an older or superseded ring writes a key nobody reads, never replaces the ring in use and never
  restores stale settings; unused rings are left in place. The **naming key** is a single, separate
  key that draft-key rotation never touches, so every draft keeps the object name it was created under.
  Replacing the naming key (only if it is exposed) is its own procedure: the sweeper copies each draft to
  its new name with create-must-not-exist, then deletes the old object conditionally, while draft writes
  look under both names and refuse to create a second draft. Draft keys use **random key IDs** (they are visible in
  `secureJsonFields`, so they never encode names), readable only from `DecryptedSecureJSONData` in the
  backend.
- `ManifestDraft` stores AES-256-GCM ciphertext with a random 96-bit nonce; the AAD is
  `namespace ‖ object name ‖ incarnation ‖ keyId`. A ciphertext moved to another object, org or
  incarnation fails to decrypt and is reported as `500` `draft_unreadable` (logged without content),
  never shown. `spec.sealed` on `Manifest`, `ManifestRevision` and `RegistryState` uses the same
  scheme. The decryptor takes the incarnation and key ID from the draft's plaintext envelope, so a
  never-published draft opens after a restart with no other record; for a published entry, the
  envelope's incarnation must also equal `Manifest.spec.incarnation`, otherwise the draft belongs to an
  earlier incarnation and is treated as orphaned.
- `RegistryState` records a **key-check value** per key (HMAC of a fixed label). The ring is initialised in
  recorded stages, so a crash between writes is recoverable: (1) the migration claim (or a new install's
  activation) records `keyring: pending` with the key-check values of a ring generated in memory; (2) one
  secure-only settings save stores that ring under its ring ID; (3) `RegistryState` moves to
  `keyring: ready` naming that ring ID, conditionally. Before
  stage 3, **no encrypted object exists**, so a takeover that finds the ring missing or mismatched may
  generate a fresh ring under a new ring ID and replace the pending ring ID and check values
  conditionally; the old holder's delayed save then lands under its own, unused ring ID. From stage 3 on, if the ring is missing or doesn't match the
  check values (a whole-settings write, a restore, tampering), the backend **never regenerates it**: it
  refuses draft saves and publishes with `503` `keyring_mismatch` (deleting an unreadable draft stays allowed), logs an error, audits it and shows registry
  admins an `Alert`. Published manifests keep working.
- Rotation adds a new active key used for every new encryption. The sweeper re-encrypts every
  **mutable** sealed object (drafts, `Manifest.spec.sealed`, `RegistryState.spec.sealed`) with one
  conditional write each. `ManifestRevision`s are immutable, so they are never re-encrypted: a key is
  **retired** (no new encryption) but **kept indefinitely**, with its key-check value: a writer that read
  a key and paused can still commit ciphertext under it, and no object-version precondition can fence a
  key removal, so retired keys are never removed automatically (each is 32 bytes; rotation is rare).
  Writers re-check that the key is `active` immediately before encrypting. A key is removed only by an
  explicit **Destroy key** admin action, meant for a compromised key, after a full re-encryption pass;
  any object found later under a destroyed key is, by design, reported as unreadable and handled by the
  unreadable-draft path, and the audit log records the destruction.
- A lost key ring makes drafts unreadable, not published manifests. The UI offers **Discard unreadable
  draft**; the audit log records it. Backups must include plugin settings (documented, RST-FR-08).
- Published content is **not** encrypted: it is readable by every user who can query a connection
  today (REG-NFR-04, P16) and, by design, holds no secrets (secret values live in connections'
  `secureJsonData`, MAN-FR-03).

### 6.6 Reads

- **Which store.** The **app** decides, from `RegistryState`, the marker and a presence check, and
  fails closed (§6.8 table): only its account can list every kind, drafts included. "Kind not served"
  (API discovery) is told apart from "object absent". The **datasource** never infers the store from
  the absence of the one object it asked for: it reads `RegistryState` directly (`get`, P8) and, when
  that is absent, asks the app's internal route `GET internal/store-status` (authorized by the
  datasource's verified service-account identity, as RFC 0005 §6.3's internal routes), which answers
  `settings`, `appplatform` or `unavailable` and nothing about drafts. The answer is cached for 30 s;
  if the app can't be reached, the datasource serves its cached manifests for up to 10 min and then
  fails, never falling back to settings on its own.
- **Datasource.** `grafanaRegistry.fetch` (`pkg/plugin/registry.go`) reads one `Manifest` object instead
  of the whole settings document. The 30 s TTL, the 10 min stale copy with 10 s retry back-off and
  single flight are unchanged (G7). The response is bounded by the per-object limit (§6.7), not 8 MiB.
- **Draft runs** (SEC-FR-09) read the draft through the app (RFC 0005 §6.3's route), because only the
  app's account can read and decrypt it (P5, §6.5a).
- **App UI.** The registry page lists manifests through app routes that page `List` (100 per page) and
  return the same entry shape as today; drafts are added only for callers who may read them (RFC 0005).
- **Watch.** Not in this RFC; REG-NFR-02 holds with the TTL.

### 6.7 Limits

| Limit                  | Value                                                                      | Enforced                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ---------------------- | -------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Manifest content       | 256 KiB (`manifest.MaxBytes`, unchanged)                                   | `manifest.Parse`, before any write                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `Manifest` object      | ≤ 512 KiB, and ≤ half the platform's per-object limit measured in P7       | Service, before the commit; `413` `manifest_too_large`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `ManifestDraft` object | ciphertext of ≤ 256 KiB content                                            | Service                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| Entries per org        | 1 000 published **or draft-only** entries (`maxEntries`), a **hard** bound | A create first **stages** its object unconfirmed (`spec.pendingCreate`, operation ID; readers treat it as absent), then **commits** by a conditional `RegistryState` update that increments `entryCount` and records the operation ID in `committedCreates` (creates are rare, so the contention is acceptable), then confirms the object and prunes the record (sweeper-finished). An unconfirmed object without a committed record is inert and swept. Deletes release the slot after their commit. The daily reconciliation counts confirmed objects **plus** unconfirmed ones whose operation ID is in `committedCreates`, and writes the count conditionally on the `RegistryState` version it read, so a creator paused before its commit fails its increment and re-reads; a held reservation is never reset. Over the bound: `409` `registry_full`. |
| History per manifest   | 10 (`HistoryLimit`, unchanged)                                             | Trim after publish; sweeper                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| List page              | 100                                                                        | App route                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |

### 6.8 Migration from the settings store

**Which store is in use** is decided by `RegistryState`, writable only by the app's account, plus a
marker that old builds and readers that can't reach the state can see. Every case fails closed:

| `RegistryState`                                                   | `jsonData.registryStore` marker | Readers                                                     | Writers                                                            |
| ----------------------------------------------------------------- | ------------------------------- | ----------------------------------------------------------- | ------------------------------------------------------------------ |
| kind not served, no marker and no activation record               | absent                          | settings store (today)                                      | settings store (today)                                             |
| absent, no registry object¹                                       | absent                          | settings store                                              | settings store; each save re-reads the state, uncached, first      |
| `migrating`                                                       | any                             | settings store; `registryFrozen` once the marker is written | **refused**: `503` `registry_migrating`                            |
| `active`                                                          | any                             | App Platform store                                          | App Platform store; settings writes refused                        |
| absent or unreadable, but the marker or a registry object¹ exists | any                             | **fail closed**: cached copy up to 10 min, then fail        | **refused**: `503` `registry_unavailable`; error log, audit, alert |

Activation writes **two** durable discriminators: the `jsonData.registryStore` marker and an
`secureJsonData.registryStoreActivation` record (backend-only, checked against a key-check value).
Either one, or any registry object, means the App Platform store was activated: with the kind not served
or `RegistryState` unreadable, that is `unavailable`, never the settings store.

¹ A **registry object** is a `Manifest`, `ManifestRevision` or `ManifestDraft`. `RegistryJournal`
records are written by design while the settings store is in use (step 5), so they never count as
evidence that the App Platform store is in use.

Migration of an **existing** registry starts **only** from the admin action (**Move registry
storage**, §8), never automatically, because older builds don't read `RegistryState`: the admin
confirms that every Grafana server runs this plugin version or later, and the backend also refuses to
start while any replica reports an older build in its last 10 minutes of registry reads (as RFC 0006's
`writers_outdated`). That report comes from the phase 2 build, which records its build version in
`RegistryJournal`-style heartbeats; builds older than phase 2 can't report, so phase 3 requires the
phase 2 build to have been the only deployed version first (the admin confirms it, and the upgrade notes
say so), and the fail-closed guarantees of this section hold for builds from phase 2 on. The phase 2 build also
keeps drafts private (RFC 0005 phase 1, an entry condition of phase 3), and the backend refuses to start
a migration while `jsonData.registry` holds any draft: a settings save paused across activation can then
put back only published content, which is public anyway, never drafts or never-published names, and the
hourly detector does not have to prevent a disclosure. An older or
downgraded build ignores the marker; it sees an emptied `jsonData.registry` (step 4), and anything it
writes there is caught by step 5, never served by a current build.

New installs with an empty registry start `active` through the same persisted stages, marker first: the
settings save writing `jsonData.registryStore` and the `secureJsonData` activation record (below) comes
**before** `RegistryState` is created as `active`, so a lost `RegistryState` on an empty install still
fails closed.

1. **Claim.** `Create RegistryState{phase, run, holder, heartbeatAt}` (phase `migrating`, a random run ID, this replica's ID) with create-must-not-exist (P3). One replica wins. The holder renews `heartbeatAt`
   every 10 s with a conditional update; if it stops for 60 s, another replica (re)started by the admin
   action takes over with a conditional update that **increments `epoch`** and continues the same run
   under the new epoch (fencing, below).
2. **Copy.** Read the settings document; for each **published** entry create its `Manifest`, `ManifestRevision`s and
   encrypted `ManifestDraft`; a **never-published** entry becomes only an encrypted `ManifestDraft` (no
   `Manifest`, so its name stays hidden); each annotated `entire.migration/run=<run>`. The run may update or delete
   **its own** objects conditionally. Comparisons use digests of the **plaintext** content, so
   re-encryption with a new nonce is still "the same". Published entries no longer in settings are tombstoned and draft-only ones deleted, in steps 2 and 3 only; after the activation checkpoint (step 4) the copy step never runs again.
   RFC 0005's drafts envelope, if present, is decrypted and re-encrypted; RFC 0006's policy and witness
   move into `RegistryState` and each `Manifest`'s `spec.sealed`. An object without this run's
   annotation that differs stops the run with `migration_diverged`, naming the manifest; the state stays
   `migrating` (writes refused, queries unaffected) until an admin retries.
3. **Settle.** Re-read the settings document and repeat step 2 for every entry whose digest changed.
   This narrows the window for a write accepted by a replica that checked the state just before step 1;
   it is **not** a fence (a paused replica can still commit later, the lesson of RFC 0004's removed
   timed barrier), which is why step 5 exists. Stop after three rounds with `migration_unstable`.
4. **Activate**, in three checkpointed writes, so a crash between any two resumes forward and never
   replays step 2 against an emptied source:
   1. `RegistryState` to phase `activating` with `sourceDigests` (object name → plaintext digest, in
      `spec.sealed`),
      conditional on the claim's version. From here a takeover **never** runs steps 2 or 3.
   2. One settings save writes the marker `jsonData.registryStore` (`{store: "appplatform", run}`) and
      moves the **published half** of the copied registry to `jsonData.registryFrozen` and removes every
      draft from `jsonData` (none should exist, by the entry condition above; removed defensively), so
      nothing unreviewed stays readable through the settings API; rollback draft material goes, encrypted,
      to `secureJsonData.registryFrozenDrafts`, backend-only. An older build then sees an empty registry
      (its connections fail closed) instead of a stale one. A takeover in `activating` repeats this save
      only if the marker is missing, taking the source from `jsonData.registry` or, if that is already
      empty, from `registryFrozen` after verifying it against `sourceDigests`.
      The marker carries the epoch of the holder that wrote it. After this save, the current holder
      re-reads settings; a marker or frozen copy with an older epoch (a superseded holder's delayed save)
      is rewritten from the App Platform objects, which are authoritative, never from settings; step 5
      repeats that check.
   3. `RegistryState` to `active`, conditional on the `activating` version. Readers treat `activating`
      like `migrating` (settings store, or `registryFrozen` once the marker exists; writes refused).
5. **Detect late writes**, per entry, until phase 4 removes the frozen copy. Settings saves are
   unconditional, so a write by a replica paused across steps 1–4 can land in `jsonData.registry` after
   activation, or be **overwritten by the activation save itself** and exist nowhere in settings. Two
   records make both cases detectable:
   - **Write journal.** From the phase 2 build on (the build every replica must run before a migration
     can start), every settings-store write first creates a `RegistryJournal` object (app account only)
     in state `intent`, holding its operation ID, time and the digest of the entry it is about to save,
     **no name and no content**, and refuses the write if that create fails; after its save (or after
     refusing the write) it updates the journal conditionally to `applied` (or `abandoned`). Each
     settings-store entry also records its `lastOperationId`.
   - **Settle snapshot.** Each settle round (step 3) **lists the journal before re-reading settings**
     and labels every journal it found `applied` or `abandoned` with `entire.migration/settled=<run>`
     (conditional updates): those writes were saved, or refused, before that settings read, so the copy
     covers them. Detection never uses creation time: an `intent` created before the claim whose save
     lands later is unlabelled and checked.
   - **Copy record.** `sourceDigests` stores, per entry, the `lastOperationId` that was copied.
   - **Compaction.** While no migration is claimed, the sweeper keeps the journal bounded: it lists
     `applied` and `abandoned` journals, **then** reads `RegistryState` uncached, and deletes the listed
     ones conditionally only if it is still absent; a journal resolved before the claim was saved before
     every settle read. From the claim on nothing is deleted until phase 4, and since writes are refused
     from then, only late writes add journals. An `intent` left by a writer that crashed is resolved as
     `applied` when its operation ID is an entry's `lastOperationId`; otherwise it is kept and listed on
     the Storage page, and if 1 000 unresolved intents accumulate, settings-store writes are refused with
     `503` `registry_unavailable` and an alert until an admin acknowledges them (audited).

   At start-up and hourly the app backend compares any `jsonData.registry` that reappears and
   `registryFrozen` with `sourceDigests`, and **every journal without this run's `settled` label**,
   whatever its creation time, with the copied `lastOperationId`s. A journal that isn't `abandoned` and
   whose operation was not copied is a lost or late write, reported
   by operation ID and time; the audit line every write already emits (AUD-FR-04) carries the same
   operation ID and names the manifest for registry admins. A mismatch is **never applied**: the backend
   logs an error and an audit line, and registry admins see an `Alert` listing the changes, each with
   **Review as draft** when the content still exists in settings, or a link to its audit line when it
   was overwritten. A loaded draft has **unknown provenance** (RFC 0006): it is never credited to the
   admin who clicks, the draft panel shows "Author unknown" and a diff against the published revision,
   and RFC 0006's rule treats it as a draft whose contributors are unknown.

6. **Keep the frozen copy** for one minor release as a rollback source (§12, rollback). It is verified
   against `sourceDigests` before any rollback or export; a copy that doesn't match is refused.

**Fencing a superseded holder.** A conditional write on one object can't check the `RegistryState`
lease, so a holder that paused past its lease must be unable to change anything that matters:

- Every object the migration writes carries `entire.migration/epoch=<epoch>`. An object whose stamp
  differs from `RegistryState.epoch` is **inert**: readers (app and datasource, which read
  `RegistryState` anyway) treat it as absent, writers never build on it, and the sweeper deletes it, but **only while `RegistryState` is `active`**: during `migrating` and
  `activating` the sweeper never touches an object carrying a migration stamp, whatever its epoch, so a
  takeover can't lose the previous holder's work before re-stamping it.
- A holder may update or delete only objects it **read** with its own epoch stamp, using that read's
  `resourceVersion` as the precondition. On takeover, the new holder first adopts the run's objects with conditional re-stamps before
  any other step: in `migrating`, every object of the run, **whatever epoch it carries** (steps 2–3 then
  run again and reconcile them with settings); in `activating`, **only** objects whose plaintext
  digest matches their entry in the checkpoint's `sourceDigests`, so a superseded holder's late create
  of an entry absent from the checkpoint stays inert and is swept once `active`. Re-stamping changes each adopted object's version, so any later write by the old holder fails its
  precondition, and anything the old holder creates afterwards carries the old epoch and is inert.
- At activation (step 4.1) `RegistryState` records the final epoch. Every normal registry write after
  activation removes the migration stamp from the object it commits, which changes its
  `resourceVersion`, so no migration write, by any holder, can land on an object a user has changed
  since. A late create by a superseded holder carries an old epoch and stays inert.
- The two-backend fault tests pause a holder past its lease and resume it after takeover and after
  activation; nothing it writes may become visible (RST-FR-05).

### 6.9 Effect on other RFCs

| RFC                 | Today it waits on…               | After this RFC                                                                                                                                                                                                                                                                                                                                                                                           |
| ------------------- | -------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0004 (#69)          | §6.7 full-set rule, T13, phase 4 | `Capabilities.CrossReplicaCAS` is `true` only while `RegistryState` is readable and `active`; RFC 0004 phase 4 lifts the full-set rule **for that org only**, with its own two-backend test. Its SEC-FR-16 (datasource loses `plugins:write`) is a phase 2 entry condition here.                                                                                                                         |
| 0005 (#71)          | §6.2 snapshot store, phase 2     | **Amendment:** its `Snapshot` becomes the settings store's inner layer; every draft write checks both halves (as §6.5); drafts map to `ManifestDraft` with §6.5a encryption and hashed object names, so its confidentiality and at-rest properties hold.                                                                                                                                                 |
| 0006 (#72)          | T11 cross-replica window         | **Amendment:** the witness head moves into each `Manifest`'s `spec.sealed`, committed in the same conditional write as the publish, and the policy into `RegistryState`; contributors live in the draft ciphertext; evidence in the immutable `ManifestRevision`; S4's deletion tombstones are retained generation tombstones and its creation budget is `generations` (§6.5). Only then does T11 close. |
| 0001 (#61)          | §12 registry size                | Per-object limits (§6.7) replace the 4 MiB budget; composite manifests stay within `manifest.MaxBytes`.                                                                                                                                                                                                                                                                                                  |
| Ownership (backlog) | manifests as objects             | Unblocked; its RFC decides scopes.                                                                                                                                                                                                                                                                                                                                                                       |

## 7. Security considerations

The store holds no credentials. Its assets are the **integrity** of published manifests (they decide
which hosts and databases every connection calls, with that connection's credentials), the
**confidentiality** of drafts, including the names of never-published manifests (SEC-FR-09, RFC 0005),
and the **integrity of the audit trail**.

| #   | Threat                                                                                                                                                                                         | Mitigation                                                                                                                                                                                                                                                                                                                                                                | Requirement           |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- |
| T1  | A user or another identity writes a kind directly through the platform API, skipping `manifest.Parse`, authorization, attribution and audit (REG-FR-08).                                       | P4 with every verb and every non-user identity; else admission by immutable UID, failing closed; else the gate fails. Tests with each identity class assert `403` on every verb, in the CI matrix.                                                                                                                                                                        | RST-SEC-01            |
| T2  | A user reads drafts or learns never-published names.                                                                                                                                           | P5 (`get`, `list`, `watch`, search); draft object names are keyed hashes; names, identities and content are ciphertext (§6.5a); no `Manifest` before the first publish; logs use `unpublished:<draft object name>`. A misgranted read reveals only `updatedAt`.                                                                                                           | RST-SEC-02            |
| T3  | Cross-org access: a token of org 2 reads or writes org 1's registry.                                                                                                                           | Namespace derived from the plugin context's org on the server, never from the request (P6); two-org test.                                                                                                                                                                                                                                                                 | RST-SEC-03            |
| T4  | Lost update across replicas undoes a publish or delete.                                                                                                                                        | Every commit is one conditional write (P2); draft writes check both halves; unknown outcomes are reported, never retried (§6.5).                                                                                                                                                                                                                                          | RST-FR-02             |
| T5  | Draft ciphertext moved to another manifest, org or incarnation to confuse a reviewer.                                                                                                          | AEAD with AAD binding namespace, object, incarnation and key ID (§6.5a).                                                                                                                                                                                                                                                                                                  | RST-FR-07             |
| T6  | Name collision: a crafted new name maps to a legacy name's hashed object.                                                                                                                      | New names may not match `^x-[a-z2-7]{40}$`; `spec.name` compared on every read (§6.4).                                                                                                                                                                                                                                                                                    | RST-FR-04             |
| T7  | The store choice is flipped back to settings (by a `plugins:write` holder, a lost `RegistryState`, an uninstall or a downgrade), serving stale manifests and re-enabling unconditional writes. | State writable only by the app account; marker plus fail-closed table (§6.8); "kind not served" distinguished from "absent"; `CrossReplicaCAS` false on any read error.                                                                                                                                                                                                   | RST-FR-11             |
| T8  | Writes during migration are lost, or tampered settings content is laundered into the registry as a "late write".                                                                               | Admin-only start with version check; writes refused while `migrating`; settle; late writes detected per entry, never applied, loaded only as drafts of **unknown provenance** with a diff (§6.8).                                                                                                                                                                         | RST-FR-05, RST-FR-06  |
| T9  | Resource exhaustion: many entries, revisions or orphans.                                                                                                                                       | Hard 1 000-entry bound, history of 10, sweeper, per-object size checked before write (§6.7); writes need registry write actions.                                                                                                                                                                                                                                          | RST-NFR-02, RST-FR-10 |
| T10 | Over-privileged service accounts.                                                                                                                                                              | App account: verbs on its five kinds, `plugins:write` on this app only (key ring) and its existing `datasources:read` (the connection-in-use lookup before a delete, `GrafanaAPI.ConnectionsUsing`); datasource account: `get` on `manifests`, `manifestrevisions` and `registrystates` only, and **no** `plugins:write` (RFC 0004 SEC-FR-16, a phase 2 entry condition). | RST-SEC-04            |
| T11 | Draft content leaks through the platform's own history, audit or logs.                                                                                                                         | P10; drafts are ciphertext before they reach the platform; our logs carry object names, versions and digests, never content or never-published names (OBS-NFR-01).                                                                                                                                                                                                        | RST-SEC-02            |
| T12 | Loss or tampering of the key ring makes drafts unreadable or silently turns encryption off.                                                                                                    | Key-check values in `RegistryState`; a missing or mismatched ring refuses draft writes and alerts; never regenerated automatically; documented backup; audited discard of unreadable drafts.                                                                                                                                                                              | RST-FR-07             |
| T13 | A user with `plugins:write` replaces the key ring with one they know.                                                                                                                          | Key-check mismatch → refusal (T12). A known key alone reveals nothing without read access to `ManifestDraft` (T2). RFC 0004 removes `plugins:write` from registry roles.                                                                                                                                                                                                  | RST-FR-07, RST-SEC-02 |
| T14 | A downgrade or rollback serves a stale or tampered frozen copy.                                                                                                                                | Activation empties `jsonData.registry` so old builds fail closed; the frozen copy is verified against `sourceDigests` before any rollback or export; kept one release only.                                                                                                                                                                                               | RST-FR-08, RST-FR-11  |
| T15 | Publish commits a draft other than the one reviewed (RFC 0006's `summaryDigest`).                                                                                                              | Publish step 0 checks the draft's version and decrypted digest against what the publisher reviewed; a draft change during publish is kept as stale and audited.                                                                                                                                                                                                           | RST-FR-02             |

No existing control is weakened: validation, authorization and audit stay in the app backend (T1),
drafts and never-published names stay confidential and encrypted at rest (T2, §6.5a), and the
datasource's access narrows from reading the whole settings document, with `plugins:write`, to reading
published manifests (T10).

## 8. UX

Most of this is invisible. Visible changes, all with `@grafana/ui` components (no deprecated `Select`;
none is needed):

- **Conflicts** keep today's message and action (`src/shared/registry.ts`, `ManifestPage.tsx`):
  `Manifest "<name>" was changed by someone else after you opened it. Nothing was saved.` with **Load
  latest version**. They now also happen across servers.
- **Unknown outcome:** a warning `Alert`, "We couldn't confirm the change was saved. Load the latest version to check before trying again.", with **Load latest version**.
- **Stale draft** (new, RST-FR-09): a warning `Alert` on the draft panel, "This draft is based on
  revision N; the published revision is now M.", with **Compare** (the existing diff view).
- **Storage page** (new): the app has no configuration page today (`src/module.tsx` only calls
  `setRootPage`). Phase 3 adds one with `AppPlugin.addConfigPage`, titled **Storage**, visible to
  registry admins only. It shows a `Field` "Registry storage" with "Plugin settings" or "Grafana API
  objects (recommended)" and a description of what changes for users ("Edits on different servers are
  checked against each other; no size limit for the whole registry."). **Move registry storage** is a
  `Button` that opens a `ConfirmModal`: "Manifests will move to Grafana API objects. Editing is paused
  until the move finishes, usually under a minute; queries keep working. Every Grafana server must run
  Entire vX or later. This can't be undone from the UI." Progress is a `Stack` of steps, each with an
  `Icon` (spinner, check or error) and a label, inside an `aria-live="polite"` region.
- **Migration failure:** an error `Alert` naming the step and the manifest (`migration_diverged`,
  `migration_unstable`), with **Retry move**.
- **During migration**, the Manifests page shows an info `Alert` (the existing read-only pattern),
  "Registry storage is moving. Editing is paused; queries keep working.", and the write buttons are
  disabled. Disabled buttons don't carry tooltips (they can't be focused).
- **Late writes:** a warning `Alert` listing the manifest names, each with **Review as draft**; the
  loaded draft shows "Author unknown" and the diff.
- **Unreadable draft** or **key ring mismatch:** an error `Alert`; for an unreadable draft, **Discard
  unreadable draft**.
- **Full registry:** the create form shows "This org has 1 000 manifests and drafts, the most it can
  hold. Delete unused ones to add more."

Copy follows `.github/agents/ux-ui-architect.agent.md` (sentence case, plain words, say what happens
next). New states get screenshots (`refresh-screenshots` skill).

## 9. Observability, testing and docs

**Metrics** (app backend, registered like `pkg/plugin/metrics.go`):

- `entire_registry_store_operations_total{store, op, result}` (`result` = `ok`, `conflict`,
  `not_found`, `too_large`, `outcome_unknown`, `error`);
- `entire_registry_store_operation_duration_seconds{store, op}` histogram;
- `entire_registry_store_conflicts_total{op}` (G1's signal);
- `entire_registry_migration_phase{phase}` gauge, `entire_registry_migration_late_writes_total`;
- `entire_registry_sweeper_removed_total{kind}`, `entire_registry_keyring_mismatch_total`.

No metric label carries a manifest name.

**Logs and audit.** Each store call logs at debug with op, object name (hashed for drafts), versions and
duration; never content. Migration steps log at info; divergence, instability, late writes, unknown
outcomes and key-ring mismatches at error, and as audit lines (AUD-FR-04) with the actor. **Traces**:
one span per store call under the request span (`pkg/plugin/tracing.go` conventions).

**Tests.**

- `storetest` contract suite (§6.2) against the fake, the settings store and the App Platform store.
- **Two-backend test** in CI (RST-FR-02, RST-NFR-01): two Grafana replicas on one database (docker
  compose profile), concurrent publish, draft and delete on the same and different manifests; asserts no
  lost update and counts conflicts. RFC 0004 phase 4 and RFC 0006 T11 reference it.
- **Fault injection:** timeouts after the commit (unknown outcome), stale reads, a crash between every
  publish, delete and migration step; asserts §6.5 and §6.8 invariants (no mixed revision visible, no
  double publish, resumable migration, no auto-applied late write).
- **Rolling upgrade:** an old build writing settings during a migration; asserts the version check
  refuses to start, and that a forced late write is detected.
- **Recreate after partial delete:** the old draft doesn't decrypt under the new incarnation.
- **Authorization** (RST-SEC-01…03, 05): every identity class and verb, two orgs, on minimum and latest
  Grafana.
- **Fuzz:** name mapping round trip, no collision, label lengths.
- **Crypto:** AAD binding, rotation, missing and mismatched key ring.
- **E2E** (Playwright, `run-e2e` skill): migration from a seeded settings registry, conflict across two
  servers, late-write review, stale-draft alert.

**Docs.** `docs/requirements/registry.md` current design and REG-FR-10's wording; README "Storage and
high availability"; upgrade notes in the README's upgrade section and `CHANGELOG.md` (migration,
version requirement for every server, rollback, backing up plugin settings for the key ring);
`docs/development.md` for the two-replica compose profile; screenshots of the new states.

## 10. Alternatives

1. **Keep the settings store with RFC 0004's full-set rule.** No CAS ever: partial roles stay refused,
   RFC 0006 T11 stays, the 4 MiB ceiling stays. This is the outcome if the gate fails.
2. **External API server or operator** (an app-sdk app deployed beside Grafana, or a Kubernetes
   cluster's API server). Real CAS, but every install needs extra infrastructure, credentials and
   network paths that a Grafana plugin can't assume. Rejected (non-goal).
3. **One App Platform object holding the whole registry.** CAS, but the size ceiling stays, every write
   contends with every other, and per-manifest permissions stay impossible. Rejected.
4. **A plugin-managed database** (SQLite on disk, or a connection to Grafana's database). Not shared
   between replicas (SQLite) or reaches into Grafana's schema without a contract. Rejected.
5. **Borrow another Grafana resource with versions** (dashboards' `version`, library panels). Stores
   manifests as something they aren't, visible and editable through other UIs and permissions. Rejected.
6. **Lease or lock in plugin settings.** Without a conditional write, a lease can't be taken safely
   either. Rejected.
7. **Unencrypted drafts in `ManifestDraft`** relying only on RBAC. Weakens RFC 0005's at-rest property
   and exposes never-published names. Rejected (stricter option).
8. **Reserve the name with a stub `Manifest` on first draft.** Simpler uniqueness, but discloses
   never-published names to every published-manifest reader. Rejected (review log row 2).

## 11. Pros and cons

**Pros:** real cross-replica conflict detection; no registry-wide size ceiling; one-object reads for
queries; unblocks RFC 0004 phase 4, RFC 0005 phase 2, RFC 0006 T11 and per-manifest ownership; history
becomes immutable; the `Store` interface is worth having even if the gate fails.

**Cons:** depends on platform features that must be verified first; a multi-object publish needs a
sweeper and careful failure handling; a key ring to back up; a one-way migration whose rollback is
export/import; about six API calls per publish (reads, revision create, commit, draft delete, trim)
instead of two.

## 12. Rollout

| Phase    | Scope                                                                                                                                                                                                                                                                                                                                                                                        | Entry condition / gate                                                                                      |
| -------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| 0        | Platform spike: P1–P16 with evidence, recorded in this RFC. **Gate.**                                                                                                                                                                                                                                                                                                                        | Gate fails → revise or dismiss                                                                              |
| 1        | `Store` interface and settings implementation; `storetest`; `Service` uses it; REG-FR-10 wording. No behaviour change. (Worth shipping even if phase 0 fails.)                                                                                                                                                                                                                               | None                                                                                                        |
| 2        | App Platform store, kinds, sweeper, encryption, service-account permissions, app read routes and one-entry write responses; two-backend, fault-injection and authorization tests; used only when `RegistryState` is `active` (tests activate it directly).                                                                                                                                   | Phase 0 passed; security sign-off in §15; datasource has lost `plugins:write` (RFC 0004 SEC-FR-16)          |
| 3        | Migration (§6.8), Storage page and alerts (§8), metrics; new installs start `active`.                                                                                                                                                                                                                                                                                                        | Phase 2 green on minimum and latest Grafana; RFC 0005 phase 1 (private drafts) shipped in the phase 2 build |
| 4        | RFC 0004 phase 4, RFC 0005 phase 2 and RFC 0006 T11 switch on per migrated org; the settings registry **writer** is removed, the settings reader and the migration stay: an org not yet migrated is read-only with a banner "Move registry storage to keep editing" and its admins can migrate at any time; the frozen copy is removed one release after an org's activation; kinds go `v1`. | One release with no migration errors reported                                                               |
| Rollback | Before phase 4: restore from the frozen copy after verifying it against `sourceDigests` (changes made after activation are exported first and re-imported as drafts). After phase 4: export/import only.                                                                                                                                                                                     | Documented in the upgrade notes                                                                             |

**Definition of done:** P1–P16 recorded and signed off; every `RST-*` requirement `Done` with tests; the
two-backend test green in CI on the minimum and latest Grafana; fault-injection and rolling-upgrade
tests green; docs and upgrade notes published; no open security finding.

## 13. Dependencies

- Grafana platform support (phase 0). The plugin's `grafanaDependency` (`>=13.2.0`) may need raising if
  P1 needs a newer release; that is a decision for the owner, recorded here.
- RFC 0004 for the action names writers are authorized with (until then, `access.CanEditRegistry`), and
  its SEC-FR-16 before phase 2.
- RFC 0005 for the draft read route and app read routes, and its private drafts (phase 1) before
  phase 3: migrating an existing registry requires that no writer keeps drafts in `jsonData` (§6.8).
  Phases 1 and 2 and new installs don't depend on it.
- RFC 0006 amendment for the witness location (§6.9) before its T11 can close.

## 14. Open questions and decisions

1. **Encrypt drafts in the App Platform store?** Decided: yes, names included (§6.5a, alternatives 7 and
   8), the stricter option.
2. **Who may write the kinds directly?** Decided: only the app's service account; failing that,
   admission by immutable UID that fails closed; failing both, the gate fails (§6.1).
3. **Auto-apply late writes after migration?** Decided: no; surface them and load as drafts of unknown
   provenance (§6.8), because an automatic apply would publish something nobody reviewed, and the
   settings document is writable by more people than the registry.
4. **Multi-org.** Open, out of scope: objects are namespaced, but the managed service account is
   single-org.
5. **Raise `grafanaDependency`?** Open until phase 0.
6. **History limit.** Kept at 10; separate objects make raising it cheap later.
7. **Start migration automatically?** Decided: no for existing registries (admin action with version
   check), yes for new installs (§6.8), because old builds don't read `RegistryState`.
8. **Store choice when the state can't be read?** Decided: fail closed (§6.8), never fall back to the
   settings copy once a marker or any object exists.

## 15. Review log

| #   | Reviewer                       | Finding                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | Resolution                                                                                                                                                                                                                                                                     |
| --- | ------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 1   | security-architect (high)      | Store choice fails open when `RegistryState` can't be read; the datasource can't read it at all.                                                                                                                                                                                                                                                                                                                                                                        | Marker plus fail-closed table (§6.8); "kind not served" vs "absent"; datasource `get` on `registrystates` (P8, T7, RST-FR-11).                                                                                                                                                 |
| 2   | security-architect (high)      | Stub `Manifest` reservation, draft object names, labels and logs leak never-published names; RFC 0006 identities in plaintext.                                                                                                                                                                                                                                                                                                                                          | No stub; hashed draft object names; names inside ciphertext; incarnation labels; `spec.sealed` for RFC 0006 data; P16 read audience; T2 rewritten (§6.3–§6.5a).                                                                                                                |
| 3   | security-architect (high)      | RFC 0006 witness stays in unconditionally saved settings, so T11 doesn't close.                                                                                                                                                                                                                                                                                                                                                                                         | Witness head committed inside the `Manifest` write, policy in `RegistryState`; migrated in §6.8 step 2; RFC 0006 amendment (§6.9).                                                                                                                                             |
| 4   | security-architect (high)      | Late writes can launder `plugins:write` content into drafts; frozen copy unprotected.                                                                                                                                                                                                                                                                                                                                                                                   | Unknown provenance, "Author unknown", diff; detection until phase 4; frozen copy verified against `sourceDigests` (§6.8 steps 5–6, T8, T14).                                                                                                                                   |
| 5   | security-architect (medium)    | Gate gaps: verbs, non-user identities, admission identity, one-off spike, no sign-off.                                                                                                                                                                                                                                                                                                                                                                                  | P4/P5 expanded; admission by immutable UID, fail closed; CI matrix and activation range (RST-SEC-05); sign-off row before phase 2 (§6.1).                                                                                                                                      |
| 6   | security-architect (medium)    | Datasource keeps `plugins:write` and could replace the key ring or frozen copy.                                                                                                                                                                                                                                                                                                                                                                                         | Its removal (RFC 0004 SEC-FR-16) is a phase 2 entry condition; T10, RST-SEC-04.                                                                                                                                                                                                |
| 7   | security-architect (medium)    | A lost key ring could be silently regenerated, turning encryption off; key IDs could leak names.                                                                                                                                                                                                                                                                                                                                                                        | Key-check values; never regenerated after activation; refuse and alert; random key IDs (§6.5a, T12).                                                                                                                                                                           |
| 8   | security-architect (medium)    | Publish not tied to the reviewed draft.                                                                                                                                                                                                                                                                                                                                                                                                                                 | Publish step 0 checks draft version and digest; draft change during publish audited (§6.5, T15).                                                                                                                                                                               |
| 9   | security-architect (low)       | Base32 alphabet unspecified; entry bound ignores draft-only entries.                                                                                                                                                                                                                                                                                                                                                                                                    | Lowercase unpadded RFC 4648 base32 (§6.4); `maxEntries` counts drafts (§6.7).                                                                                                                                                                                                  |
| 10  | system-design-architect (high) | Draft save conditional only on the draft half: use case 1 gives no conflict.                                                                                                                                                                                                                                                                                                                                                                                            | Draft writes check both halves; remaining window ends in a stale draft (§6.5, RST-FR-09); RFC 0005 amendment.                                                                                                                                                                  |
| 11  | system-design-architect (high) | Unknown-outcome handling reports `conflict` wrongly.                                                                                                                                                                                                                                                                                                                                                                                                                    | Look in `current` or `history`; else `503` `outcome_unknown`, audited; sweeper age tied to P12 (§6.5).                                                                                                                                                                         |
| 12  | system-design-architect (high) | Delete leftovers: old drafts decrypt under a recreated name; orphan clean-up only on next publish.                                                                                                                                                                                                                                                                                                                                                                      | Incarnation in AAD and labels; tombstone delete; periodic sweeper (§6.5, RST-FR-10).                                                                                                                                                                                           |
| 13  | system-design-architect (high) | Rolling upgrade: old builds ignore `RegistryState`; settle step is a timed barrier.                                                                                                                                                                                                                                                                                                                                                                                     | Admin-only start with version check; uncached state re-read before settings saves; settle stated as narrowing, not a fence; detection until phase 4 (§6.8).                                                                                                                    |
| 14  | system-design-architect (high) | Migration steps contradict; deletions unhandled; nonce breaks digest comparison; crashed claimer blocks forever.                                                                                                                                                                                                                                                                                                                                                        | Run annotation; own-object updates; plaintext digests; tombstones for removed entries; holder heartbeat and takeover (§6.8).                                                                                                                                                   |
| 15  | system-design-architect (high) | Readers can't tell which store to use; `404` ambiguity.                                                                                                                                                                                                                                                                                                                                                                                                                 | Same as row 1 (§6.6, §6.8).                                                                                                                                                                                                                                                    |
| 16  | system-design-architect (med)  | Interface incomplete; settings store would lose atomic publish; "no UI change" false.                                                                                                                                                                                                                                                                                                                                                                                   | Operation-level writes, `Capabilities`; settings store keeps one-step writes; app read routes and one-entry responses in phase 2 (§6.2).                                                                                                                                       |
| 17  | system-design-architect (med)  | Gate missing linearizable reads, late commits, selectors, separate datasource account, rate limits.                                                                                                                                                                                                                                                                                                                                                                     | P11–P15 added (§6.1).                                                                                                                                                                                                                                                          |
| 18  | system-design-architect (med)  | Label length, base32 case, non-atomic entry bound, stub semantics.                                                                                                                                                                                                                                                                                                                                                                                                      | Incarnation labels; base32 specified; soft bound stated; no stubs (§6.4, §6.7).                                                                                                                                                                                                |
| 19  | system-design-architect (low)  | Missing tests; wrong rollback reference; metric name; call count.                                                                                                                                                                                                                                                                                                                                                                                                       | Tests added (§9); rollback row in §12; `_total`; six calls (§11).                                                                                                                                                                                                              |
| 20  | ux-ui / docs (high)            | No app config page exists; "existing" stale-draft state doesn't exist; conflict copy wrong; no migration failure UI.                                                                                                                                                                                                                                                                                                                                                    | New Storage page via `addConfigPage`; new stale-draft `Alert` (RST-FR-09); real strings quoted; failure `Alert` with **Retry move** (§8).                                                                                                                                      |
| 21  | ux-ui / docs (medium)          | Disabled buttons with tooltips; "up to a minute" promise; `LoadingBar` can't show steps; references; labels; kind name.                                                                                                                                                                                                                                                                                                                                                 | Info `Alert`; "usually under a minute"; step `Stack` in `aria-live`; references fixed; one label; `DatasourceDefinition` rename stated (§6.3, §8).                                                                                                                             |
| 22  | ux-ui / docs (low)             | "Registry admin" undefined; size missing in RST-NFR-02; docs list incomplete; UI jargon.                                                                                                                                                                                                                                                                                                                                                                                | Glossary entry; 512 KiB stated; CHANGELOG, screenshots, upgrade notes location (§9); "Grafana API objects".                                                                                                                                                                    |
| 23  | fresh-eyes consistency check   | 13 contradictions: cross-references (P9, P14), RFC count, witness location, key-ring generation time, discard under mismatch, readers during step 4, tombstone on first draft, entry count, RST-NFR-02 clause, copy, table overlap, list indentation.                                                                                                                                                                                                                   | All fixed in revision 2.                                                                                                                                                                                                                                                       |
| 24  | Codex (P1, security)           | Migration and draft-only deletes created public `Manifest`s or tombstones, exposing never-published names.                                                                                                                                                                                                                                                                                                                                                              | Draft-only entries migrate and delete as `ManifestDraft` only (§6.5 Delete, §6.8 step 2). Thread left open for the reviewer.                                                                                                                                                   |
| 25  | Codex (P1, security)           | A candidate `ManifestRevision` created before the commit is readable by the published-read audience, even when the publish loses.                                                                                                                                                                                                                                                                                                                                       | No object before the commit: the candidate lives only in the conditional `Manifest` write; its `ManifestRevision` is created after the commit (§6.5 Publish). Thread left open for the reviewer.                                                                               |
| 26  | Codex (P1)                     | A crash after the settings save but before `active` replays the copy against an emptied source and tombstones everything.                                                                                                                                                                                                                                                                                                                                               | Three checkpointed activation writes with an `activating` phase; no replay of steps 2–3 after it; resume from the verified frozen copy (§6.8 step 4).                                                                                                                          |
| 27  | Codex (P2)                     | The app account's permission list omitted `datasources:read`, which the delete check needs.                                                                                                                                                                                                                                                                                                                                                                             | Kept, scoped as today (T10, RST-SEC-04).                                                                                                                                                                                                                                       |
| 28  | Codex (P1)                     | A migration holder paused past its lease could resume after takeover or activation and overwrite newer entries; conditional object writes don't prove the lease.                                                                                                                                                                                                                                                                                                        | Epoch fencing: objects stamped with the holder's epoch, stale-epoch objects inert to every reader, re-stamp on takeover, stamp removed by every normal write after activation; pause-and-resume fault tests (§6.8 fencing).                                                    |
| 29  | Codex (P1)                     | Unknown-outcome resolution by revision name can report a losing publish as successful (both target `N+1`).                                                                                                                                                                                                                                                                                                                                                              | Operation IDs committed with every write and kept in revisions, tombstones and draft ciphertext; success only on a matching ID (§6.5).                                                                                                                                         |
| 30  | Codex (P2)                     | Rotation drops keys still needed by sealed `Manifest`, `RegistryState` and immutable `ManifestRevision` data.                                                                                                                                                                                                                                                                                                                                                           | Rotation re-encrypts every mutable sealed object; keys are retired, not removed, until no object references them; revisions keep theirs until trimmed (§6.5a).                                                                                                                 |
| 31  | Codex (P2)                     | Publish step 0 required a saved draft, breaking imports and direct publishes.                                                                                                                                                                                                                                                                                                                                                                                           | Request content is published as today; a draft, if any, is checked against `Expected.Draft` and recorded; RFC 0004 and 0006 checks layer on top (§6.5 Publish).                                                                                                                |
| 32  | Codex (P1)                     | A paused settings writer committing before the activation save is overwritten and undetectable.                                                                                                                                                                                                                                                                                                                                                                         | Create-only `RegistryJournal` record before every settings-store write (no name or content), `lastOperationId` per entry, copied IDs in `sourceDigests`; uncopied journal entries reported with their audit lines (§6.8 step 5).                                               |
| 33  | Codex (P2)                     | Delete ignored `Expected.Draft` and could remove another editor's newer draft.                                                                                                                                                                                                                                                                                                                                                                                          | Draft lock conditional on `Expected.Draft` before the tombstone commit; draft saves refused while locked; lock released if the commit fails (§6.5 Delete).                                                                                                                     |
| 34  | Codex (P1)                     | Pre-migration `RegistryJournal` records count as App Platform objects and make the settings store fail closed.                                                                                                                                                                                                                                                                                                                                                          | Presence test counts only `Manifest`, `ManifestRevision` and `ManifestDraft` (§6.8 table, footnote).                                                                                                                                                                           |
| 35  | Codex (P1)                     | After a takeover bumps the epoch, the sweeper could delete the previous holder's objects before they are re-stamped.                                                                                                                                                                                                                                                                                                                                                    | Sweeper deletes stale-epoch objects only while `active`; never touches migration-stamped objects during `migrating` or `activating`; takeover re-stamps every run object first (§6.8 fencing).                                                                                 |
| 36  | Codex (P2)                     | A delete paused past its lock's expiry could still commit and orphan a newer draft.                                                                                                                                                                                                                                                                                                                                                                                     | Locks don't expire: a save breaking a stale lock first fences the delete with a conditional `Manifest` write, so the paused tombstone commit gets `conflict` (§6.5 Delete).                                                                                                    |
| 37  | Codex (P2)                     | Takeover during `activating` could adopt a superseded holder's late create and resurrect a deleted entry.                                                                                                                                                                                                                                                                                                                                                               | In `activating`, adoption only re-stamps objects matching the checkpoint's `sourceDigests`; others stay inert and are swept (§6.8 fencing).                                                                                                                                    |
| 38  | Codex (P2)                     | The incarnation needed for the AAD was only inside the ciphertext, so never-published drafts couldn't be decrypted after a restart.                                                                                                                                                                                                                                                                                                                                     | Incarnation, key ID and nonce in the draft's plaintext envelope (random, name-free); published entries also match it against `Manifest.spec.incarnation` (§6.3, §6.5a).                                                                                                        |
| 39  | Codex (P2)                     | Draft object names depended on a per-ring-entry naming key, so rotation broke lookups.                                                                                                                                                                                                                                                                                                                                                                                  | One stable naming key outside draft-key rotation; replacing it is a separate rename procedure that looks under both names (§6.5a).                                                                                                                                             |
| 40  | Codex (P2)                     | Discard could remove a delete's draft lock without fencing, letting a paused delete orphan a later draft.                                                                                                                                                                                                                                                                                                                                                               | Every draft write (save, discard, publish) refuses a fresh lock and fences the `Manifest` before breaking a stale one (§6.5 Discard draft).                                                                                                                                    |
| 41  | Codex (P2)                     | A save paused before its create-only `PutDraft` could succeed after a delete's clean-up and report success for an orphaned draft.                                                                                                                                                                                                                                                                                                                                       | Post-commit check re-reads `Manifest`; a tombstone, absence or different incarnation makes the save delete its draft and return `conflict` (§6.5 Save draft).                                                                                                                  |
| 42  | Codex (P2)                     | The datasource's `get`-only grants can't establish that no registry object exists, so it can't apply the fail-closed table.                                                                                                                                                                                                                                                                                                                                             | The app decides the store; the datasource reads `RegistryState` and otherwise asks the app's `internal/store-status` route, never inferring from one missing object; unreachable app → cached copy then fail (§6.6).                                                           |
| 43  | Copilot (round 1, on 93f8cef)  | 24 findings. Already fixed by Codex rounds: staged revisions (row 25), operation IDs (row 29), delete/save fencing (rows 33, 36, 40, 41), draft-only tombstones and migration (row 24), pause–sweep–resume (row 25: no pre-commit revisions), naming key (row 39), incarnation (row 38), sealed-key retention (row 30), datasource probe (row 42), holder fencing (rows 28, 35, 37), late writes (row 32), activation checkpoint (row 26), `datasources:read` (row 27). | Each thread answered with the fixing row.                                                                                                                                                                                                                                      |
| 44  | Copilot (P1)                   | Approval policy outside the publish commit: a publish that read `off` can land after `required` is enabled.                                                                                                                                                                                                                                                                                                                                                             | Stricter policies go `pending` → every `Manifest` fenced → `effective`; publishes record the policy version (§6.5 Policy changes).                                                                                                                                             |
| 45  | Copilot                        | One `etag` can't carry both versions the store needs.                                                                                                                                                                                                                                                                                                                                                                                                                   | `etag` is an opaque encoding of both halves (§6.3).                                                                                                                                                                                                                            |
| 46  | Copilot (P1)                   | Key-ring initialisation has no crash recovery.                                                                                                                                                                                                                                                                                                                                                                                                                          | Staged `keyring: pending` → ring save → `ready`; regeneration only before any encrypted object exists (§6.5a).                                                                                                                                                                 |
| 47  | Copilot (P1)                   | Store discovery can't rule out a prior activation when the kind isn't served and the marker was cleared.                                                                                                                                                                                                                                                                                                                                                                | Second discriminator in `secureJsonData`; either one or any registry object → `unavailable` (§6.8).                                                                                                                                                                            |
| 48  | Copilot (P1)                   | Older builds can't report their version; clearing `jsonData.registry` doesn't fence them.                                                                                                                                                                                                                                                                                                                                                                               | Phase 2 build must be the only deployed version before phase 3; fail-closed guarantees scoped to phase 2+ builds; old-build writes caught by step 5 (§6.8).                                                                                                                    |
| 49  | Copilot (P1)                   | New installs need the durable marker too.                                                                                                                                                                                                                                                                                                                                                                                                                               | Marker and activation record written before `RegistryState` becomes `active` (§6.8).                                                                                                                                                                                           |
| 50  | Copilot (P1)                   | The frozen copy kept inline drafts readable through the settings API.                                                                                                                                                                                                                                                                                                                                                                                                   | Only the published half is frozen in `jsonData`; drafts removed from `jsonData`, rollback drafts encrypted in `secureJsonData` (§6.8 step 4).                                                                                                                                  |
| 51  | Copilot (P1)                   | A superseded holder's delayed activation settings save could overwrite the frozen copy.                                                                                                                                                                                                                                                                                                                                                                                 | Marker carries the epoch; stale saves are rewritten from the App Platform objects (§6.8 step 4).                                                                                                                                                                               |
| 52  | Copilot (P2)                   | Existing names already in the reserved hashed form could collide.                                                                                                                                                                                                                                                                                                                                                                                                       | Routed through the hashed mapping too (§6.4).                                                                                                                                                                                                                                  |
| 53  | Copilot (P2)                   | The cached entry count can't bound overshoot by the replica count.                                                                                                                                                                                                                                                                                                                                                                                                      | Hard bound via conditional `entryCount` reservation in `RegistryState` (§6.7).                                                                                                                                                                                                 |
| 54  | Copilot                        | `RegistryState`'s read audience is ungated and `sourceDigests` derive from drafts.                                                                                                                                                                                                                                                                                                                                                                                      | P5 covers `RegistryState` and `RegistryJournal`; source names and digests in `spec.sealed` (§6.1, §6.8).                                                                                                                                                                       |
| 55  | Copilot                        | "Only" permission lists omit grants other RFCs need (draft runs, settings reads, authz queries).                                                                                                                                                                                                                                                                                                                                                                        | RST-SEC-04 pins this RFC's grants **in addition to** those of accepted RFCs 0004 and 0005, never `plugins:write` on the datasource (§7 T10).                                                                                                                                   |
| 56  | Copilot (P2)                   | Phase 4 removed the settings writer while migration is opt-in.                                                                                                                                                                                                                                                                                                                                                                                                          | Phase 4 removes only the writer; unmigrated orgs are read-only with a migrate banner (§12).                                                                                                                                                                                    |
| 57  | Copilot                        | Discard didn't check the published half.                                                                                                                                                                                                                                                                                                                                                                                                                                | Discard reads `Manifest` and checks `Expected.Published` first (§6.5).                                                                                                                                                                                                         |
| 58  | Codex (P1), Copilot (P1)       | The post-commit check deleted every never-published draft on save, because such drafts have no `Manifest` by design.                                                                                                                                                                                                                                                                                                                                                    | The check applies only to saves that read a published `Manifest`; draft-only saves rely on their own conditional write (§6.5 Save draft).                                                                                                                                      |
| 59  | Copilot (medium, security)     | A writer paused across a rotation could commit ciphertext under a key that was then removed.                                                                                                                                                                                                                                                                                                                                                                            | Retired keys are kept indefinitely and never removed automatically; writers re-check `active` before encrypting; removal only by an audited **Destroy key** action for compromised keys (§6.5a).                                                                               |
| 60  | Codex (P1), Copilot (P1)       | The policy fence doesn't cover first publication: a publisher that read `off` with no `Manifest` can create it after the stricter policy is effective, in an empty registry too.                                                                                                                                                                                                                                                                                        | First publishes commit by a conditional `RegistryState` write (the object policy changes write), after staging in the hashed `ManifestDraft`; `effective` waits for committed first publishes to roll forward; paused-first-publish test (§6.5 First publish, Policy changes). |
| 61  | Copilot (P2, security)         | A draft-only delete can succeed while a paused first publish then creates the `Manifest`, making a deleted entry public.                                                                                                                                                                                                                                                                                                                                                | The stage on the `ManifestDraft` changes its version; a delete that read a stage must abort it with a `RegistryState` write first, so only one of the two commits (§6.5 Delete).                                                                                               |
| 62  | Copilot (P1)                   | A save that read no `Manifest` can be acknowledged after a direct first publish created one with another incarnation.                                                                                                                                                                                                                                                                                                                                                   | Direct first publishes stage in the same `ManifestDraft` (create-must-not-exist); never-published saves re-read `Manifest` and `firstPublishes` and return `conflict` if a first publish won (§6.5 Save draft).                                                                |
| 63  | Codex (P2), Copilot (P2)       | Daily reconciliation can reset an outstanding `entryCount` reservation, allowing 1 001 entries.                                                                                                                                                                                                                                                                                                                                                                         | Objects are staged unconfirmed, the increment is the commit and is recorded in `committedCreates`; reconciliation counts those and writes conditionally, so a paused creator's increment fails (§6.7).                                                                         |
| 64  | Copilot (P1), PR comment       | Journal detection filtered to records newer than the claim, missing a pre-claim intent saved after the last settle read.                                                                                                                                                                                                                                                                                                                                                | Journals move `intent` → `applied`/`abandoned`; each settle round labels resolved journals before reading settings; detection checks every unlabelled journal, whatever its creation time (§6.8 step 5).                                                                       |
| 65  | Copilot (P2)                   | Journals kept until phase 4 grow without bound during normal settings-store use.                                                                                                                                                                                                                                                                                                                                                                                        | Sweeper deletes resolved journals while no migration is claimed (list, then uncached state read); crashed intents resolved or surfaced, capped at 1 000 (§6.8 step 5).                                                                                                         |
| 66  | Copilot (P2)                   | History trimmed by a publish that crashed before deleting the evicted revision is never cleaned up.                                                                                                                                                                                                                                                                                                                                                                     | Sweeper lists the incarnation's revisions, then reads the `Manifest`, and deletes listed revisions below `current` and not in `history` (§6.5 Sweeper, RST-FR-10).                                                                                                             |
| 67  | Copilot (P1, security)         | A superseded holder's delayed key-ring save can replace the ring a takeover made ready, losing the key.                                                                                                                                                                                                                                                                                                                                                                 | Rings live under random ring IDs that `RegistryState` names; every ring change is a secure-only save under a new ID, then a conditional switch; gate check P17 (§6.1, §6.5a).                                                                                                  |
| 68  | Copilot (P1, security)         | Without RFC 0005, a phase 2 settings save paused across activation puts inline drafts and never-published names back into `jsonData`.                                                                                                                                                                                                                                                                                                                                   | Stricter option: RFC 0005's private drafts are a phase 3 entry condition and migration refuses to start while `jsonData.registry` holds drafts (§6.2, §6.8, §12, §13).                                                                                                         |
| 69  | Copilot (P1, security)         | Clean-up deleted the tombstones and evidence RFC 0006 S4's replay detection must keep.                                                                                                                                                                                                                                                                                                                                                                                  | Deletes end in a retained generation tombstone (sealed `head` and approval history, no content), never removed automatically; creations count against `generations` (S4's budget) (§6.5 Delete, §6.9).                                                                         |
| 70  | Copilot (P1, P2)               | RST-FR-11 said "any kind object", contradicting §6.8's exclusion of `RegistryJournal`.                                                                                                                                                                                                                                                                                                                                                                                  | RST-FR-11 enumerates the discriminators and registry objects and tests that journals alone keep the settings store.                                                                                                                                                            |
| 71  | Copilot (round 2, on 993a827)  | Never-published saves always conflicted; retired keys could be removed under a paused writer.                                                                                                                                                                                                                                                                                                                                                                           | Already fixed in revision 14 (rows 58, 59).                                                                                                                                                                                                                                    |
