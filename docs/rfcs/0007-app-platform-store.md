# RFC 0007: App Platform registry store — manifests as Grafana resources with compare-and-swap writes

| Field          | Value                                                                                                                                                                                            |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Status         | Draft (revision 1)                                                                                                                                                                               |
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

Four open RFCs work around that gap instead of fixing it: RFC 0004 refuses partial registry roles until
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
| **Kind**               | A resource type with a schema, here `Manifest`, `ManifestRevision`, `ManifestDraft` and `RegistryState` (§6.3).                                  |
| **Namespace**          | The App Platform's tenant boundary; one per Grafana org (or stack). All objects of one registry live in its org's namespace.                     |
| **`resourceVersion`**  | The opaque version the API server gives every object on every write. An update or delete that names it succeeds only if the object is unchanged. |
| **CAS**                | Compare-and-swap: a write conditional on the version the writer read.                                                                            |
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
   back. After this RFC, Ben gets "This manifest changed since you opened it" and reloads.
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

The design depends on platform behaviour that this RFC can't assume. Phase 0 is a spike against Grafana
13.2 (the minimum) and the latest release, with and without Grafana's unified storage, recorded in this
RFC with commands, versions and outputs. **Every check must pass**; any failure stops the App Platform
work and the RFC is revised or dismissed before phase 2.

| #   | Check                                                                                                                                                                                                          | Why it matters                                     |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------- |
| P1  | An **app plugin** can declare its own kinds (schema, group, versions) and have **Grafana's own API server** serve them, with no external API server, operator or extra deployment.                             | Non-goal: no extra infrastructure.                 |
| P2  | Update and delete with a `resourceVersion` precondition are refused (`409 Conflict`) when the object changed, on every supported storage mode, **across two Grafana replicas sharing one database**.           | G1 is the whole point.                             |
| P3  | Create of an existing name is refused (`409 AlreadyExists`) across replicas.                                                                                                                                   | Create-must-not-exist (`Expected` nil) and §6.5.   |
| P4  | Who can create, update and delete the kinds can be limited to **the app's managed service account**; org `Admin`, Grafana server admins and `plugins:write` holders get **no** write verb unless we grant one. | G4: otherwise validation and audit are bypassable. |
| P5  | Who can **read** `ManifestDraft` can be limited the same way (no basic role reads it).                                                                                                                         | G5.                                                |
| P6  | The namespace for an org is derivable in the backend from the plugin context, and objects in one namespace are invisible to a token of another org.                                                            | Tenant isolation.                                  |
| P7  | The per-object size limit, list pagination and any per-namespace quota are documented or measured.                                                                                                             | G3, §6.7.                                          |
| P8  | The app's managed service account (`plugin.json` `iam`) can be granted exactly the verbs on exactly these kinds, and the datasource's account read-only access to `Manifest` and `ManifestRevision`.           | Least privilege.                                   |
| P9  | Kinds declared by the plugin survive plugin upgrade, downgrade and uninstall without deleting data, and the behaviour on uninstall is documented.                                                              | Data safety; §6.8 rollback.                        |
| P10 | The platform's own audit or history for these objects does not copy draft content to a place readable by users who can't read drafts.                                                                          | G5.                                                |

If P4 fails but the platform can call the plugin backend for **validating admission** on every write,
the stricter rule applies: admission must refuse every write whose user identity is not the app's
service account. If neither is possible, the gate fails. There is no "accept the risk" outcome.

The spike also records whether the platform offers a **watch**, server-side `fieldSelector`/label
selectors and a dry-run write, which §6.6 and §9 would use if present.

### 6.2 `Store` interface (`pkg/registry`, REG-FR-10)

Today `Service` holds a `SettingsStore` (whole-document `LoadSettings`/`SaveSettings`). It moves behind
an **entry-scoped** interface whose contract is conditional writes:

```go
// Version is an opaque precondition: an App Platform resourceVersion, or
// the settings store's per-entry etag. Empty means "must not exist".
type Version string

// Stored is an object with the version a later write must name.
type Stored[T any] struct {
	Value   T
	Version Version
}

type Store interface {
	// Published side.
	GetManifest(ctx context.Context, name string) (*Stored[ManifestObject], error) // ErrNotFound
	ListManifests(ctx context.Context, cont string, limit int) ([]Stored[ManifestObject], string, error)
	PutManifest(ctx context.Context, m ManifestObject, expected Version) (Version, error) // ErrConflict
	DeleteManifest(ctx context.Context, name string, expected Version) error            // ErrConflict

	// Immutable revisions (history).
	CreateRevision(ctx context.Context, r RevisionObject) error // ErrExists if a different body has the name
	GetRevision(ctx context.Context, objectName string) (*RevisionObject, error)
	DeleteRevision(ctx context.Context, objectName string) error

	// Drafts: one per manifest.
	GetDraft(ctx context.Context, name string) (*Stored[DraftObject], error)
	PutDraft(ctx context.Context, d DraftObject, expected Version) (Version, error)
	DeleteDraft(ctx context.Context, name string, expected Version) error

	// Store-wide state (§6.5).
	State(ctx context.Context) (*Stored[RegistryState], error)
}
```

- **Contract tests** (`pkg/registry/storetest`) run the same suite against every implementation and a
  fake: conflict on stale version, not-found vs conflict, create-must-not-exist, list pagination,
  idempotent revision create.
- **Settings implementation** keeps today's behaviour exactly: it maps the interface onto
  read-modify-write of `jsonData.registry` under the process mutex, with the entry `etag` as `Version`.
  It is **honest about its limits**: it reports `Capabilities{CrossReplicaCAS: false}`, which RFC 0004
  §6.7 reads to keep its full-set rule. Only the App Platform store reports `true`.
- **RFC 0005 alignment.** RFC 0005 §6.2 proposes a snapshot interface (`Load`/`Save` of both halves).
  That interface becomes the settings implementation's internal layer, not the public `Store`; RFC 0005
  needs an amendment row saying so (§6.9). If RFC 0005 ships first, its `Snapshot` is wrapped, not
  rewritten.
- `Service` keeps its public methods (`SaveDraft`, `DiscardDraft`, `Publish`, `Delete`, `Load`), so
  `pkg/app` and the UI don't change (REG-FR-10's acceptance criterion).

### 6.3 Data model (App Platform store)

The API group is derived from the plugin ID as the platform requires (recorded in phase 0; written
`<group>` below), version `v0alpha1` until the RFC's phase 4, then `v1`. Four kinds, all namespaced:

| Kind               | Resource            | `metadata.name`                    | Mutable | Holds                                                                                                                                                                                                                                        |
| ------------------ | ------------------- | ---------------------------------- | ------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Manifest`         | `manifests`         | object name of the manifest (§6.4) | yes     | `spec.name` (the registry name), `spec.current` (revision number, object name of its `ManifestRevision`, content, `publishedAt`, `publishedBy`, `summary`, RFC 0006 evidence), `spec.history` (object names, newest first, ≤ `HistoryLimit`) |
| `ManifestRevision` | `manifestrevisions` | `<object>-r<N>-<digest8>`          | no      | One published revision: content, number, `publishedAt`, `publishedBy`, `summary`, `sha256` of the content. Labelled with the manifest's object name.                                                                                         |
| `ManifestDraft`    | `manifestdrafts`    | object name of the manifest        | yes     | The draft, **encrypted** (§6.5a): `keyId`, `nonce`, `ciphertext`; plaintext only `baseRevision` and `updatedAt`. `updatedBy` and RFC 0006 contributors live inside the ciphertext.                                                           |
| `RegistryState`    | `registrystates`    | `registry` (singleton)             | yes     | Migration phase, source digest, store schema version (§6.8).                                                                                                                                                                                 |

- **Why the current content is also in `Manifest`.** The datasource resolves a query with **one** read
  (`GetManifest`), as it does from the cache today; it never needs the revision object. The
  `ManifestRevision` for the current revision exists too, so history and restore read one kind.
- **Why history is separate objects.** An entry with 10 revisions no longer has to fit one object's
  size limit, revisions are immutable (so they can't be edited after publish, which RFC 0006's evidence
  relies on), and the history limit can later grow without touching the hot object.
- **`etag` stays opaque to the UI.** The browser keeps sending `etag` (REG-FR-07); with this store it is
  the `Manifest`'s `resourceVersion`, and RFC 0005's `draftEtag` is the `ManifestDraft`'s. The UI
  doesn't parse either.
- **Status.** None of the kinds uses a status subresource; there is no controller.

### 6.4 Names

Kubernetes-style object names are DNS subdomains (lowercase alphanumerics, `-`, `.`, ≤ 253 characters).
New manifest names already match `^[a-z0-9][a-z0-9-]*$`, ≤ 100 characters
(`pkg/registry/service.go`, `newNamePattern`, `maxNameLength`), and are used unchanged. **Legacy
names** stored by earlier builds may contain anything (RFC 0001 notes names with `/`), so:

- a name that is a valid object name maps to itself;
- any other name maps to `x-<base32(sha256(name))[:40]>`, and `spec.name` keeps the real name; the
  `x-` prefix can't collide with a valid new name because new names may not start with `x-` followed by
  exactly 40 base32 characters (the new-name rule gains that exclusion, RST-FR-04);
- lookups by registry name go through the same function, so callers never see object names;
- a label `entire.manifest/object=<object name>` on revisions and drafts lets one list call find them.

### 6.5 Writes

Every write is one `Service` method, run in the app backend after authorization (today
`access.CanEditRegistry`, RFC 0004's actions once accepted), validated with `manifest.Parse`, attributed
to the signed-in user and audited (`pkg/app/app.go`, `auditArgs`), exactly as today. Only the storage
calls change. The **linearization point** of every write is a single conditional write to `Manifest`
or `ManifestDraft`.

| Operation          | Steps (App Platform store)                                                                                                                                                                                                                                                                                                                                                      |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Save draft         | `PutDraft(expected = draftEtag the writer read)`. On a manifest that doesn't exist yet, also `PutManifest(expected = "")` with no `current`, **first**, so the name is reserved; a second creator gets `conflict`.                                                                                                                                                              |
| Discard draft      | `DeleteDraft(expected)`.                                                                                                                                                                                                                                                                                                                                                        |
| Publish            | 1. `CreateRevision` for the new revision `N+1` (name includes the content digest, so two racing publishers create two different objects and neither fails). 2. `PutManifest(expected = etag the writer read)` pointing `current` at it and pushing the old current onto `history` — **the commit**. 3. `DeleteDraft(expected = draft version read in step 0)`. 4. Trim history. |
| Restore a revision | Same as publish, with the restored revision's content.                                                                                                                                                                                                                                                                                                                          |
| Delete             | `DeleteManifest(expected)` — **the commit**; then delete the draft and revisions by label. Connections are looked up first, as today (REG-FR-06).                                                                                                                                                                                                                               |

Failure handling, because there is no multi-object transaction:

- **Before the commit fails** (conflict, timeout): nothing is visible. A `ManifestRevision` created in
  step 1 and never referenced is an **orphan**; it is never shown (history lists only names that
  `Manifest.spec` references) and is deleted by the next publish of that manifest when older than 1 h.
- **Commit timed out, outcome unknown:** the service re-reads `Manifest`; if `current` names the
  revision it created, the publish succeeded; otherwise it reports `conflict` (never a silent retry, so
  a publish can't land twice).
- **After the commit fails** (draft delete or trim): the publish **has** happened and is reported as
  such. A leftover draft whose `baseRevision` is older than `current` is shown with the existing
  "based on an older revision" state, never published automatically; leftover history is trimmed by the
  next publish. Connections only ever read `Manifest`, so they see the old or the new revision, never a
  mix.
- Every step's outcome is logged with the request's trace ID (§9).

#### 6.5a Draft confidentiality at rest

RFC 0005 keeps drafts in `secureJsonData`, which Grafana encrypts at rest. App Platform objects are
stored as plain JSON in Grafana's database, so moving drafts there would weaken that control. To keep
it (G5, "nothing weakens an existing control"):

- The app backend generates a 256-bit **draft key** once, stored in the app's `secureJsonData`
  (`registryDraftKeys`, a key ring `{active, keys{id: key}}`), readable only from
  `DecryptedSecureJSONData` in the backend.
- `ManifestDraft` stores AES-256-GCM ciphertext with a random 96-bit nonce; the **additional
  authenticated data** is `namespace | object name | baseRevision | keyId`, so a ciphertext copied to
  another manifest, org or base revision fails to decrypt and is reported as a corrupt draft (`500`
  `draft_unreadable`, logged without content), never shown.
- Rotation: a new active key; old keys stay until a background re-encrypt pass (one conditional
  `PutDraft` per draft) finishes, recorded in `RegistryState`.
- A lost key ring makes drafts unreadable, not published manifests. The UI offers "Discard unreadable
  draft"; the audit log records it. Backups must include plugin settings (documented).
- Published manifests are **not** encrypted: they are readable by every user who can query a
  connection today (REG-NFR-04) and, by design, hold no secrets (secret values live in connections'
  `secureJsonData`, MAN-FR-03).

### 6.6 Reads

- **Datasource.** `grafanaRegistry.fetch` (`pkg/plugin/registry.go`) reads one `Manifest` object with
  the datasource's service account instead of the whole settings document. The 30 s TTL, the 10 min
  stale copy with 10 s retry back-off and single flight are unchanged (G7). The request is bounded by
  the per-object limit (§6.7), not 8 MiB.
- **Draft runs** (SEC-FR-09) read `ManifestDraft` through the app (RFC 0005 §6.3's route), because only
  the app's account can read and decrypt it (P5, §6.5a).
- **App UI.** The registry page lists manifests through an app route that pages `ListManifests`
  (100 per page) and returns the same shape as today; drafts are added only for callers who may read
  them (RFC 0005).
- **Watch.** Not in this RFC. If phase 0 shows the platform offers one, a follow-up can replace the TTL
  for faster propagation; REG-NFR-02 holds either way.

### 6.7 Limits

| Limit                  | Value                                                                                   | Enforced                                                          |
| ---------------------- | --------------------------------------------------------------------------------------- | ----------------------------------------------------------------- |
| Manifest content       | 256 KiB (`manifest.MaxBytes`, unchanged)                                                | `manifest.Parse`, before any write                                |
| `Manifest` object      | content + metadata ≤ 512 KiB, and ≤ half the platform's per-object limit measured in P7 | Service, before `PutManifest`; `413` `manifest_too_large`         |
| `ManifestDraft` object | ciphertext of ≤ 256 KiB content                                                         | Service                                                           |
| Manifests per org      | 1 000 (`maxManifests`, a constant; raised by a later change if needed)                  | Service on create; `409` `registry_full`, message names the limit |
| History per manifest   | 10 (`HistoryLimit`, unchanged)                                                          | Trim after publish                                                |
| List page              | 100                                                                                     | App route                                                         |

The 1 000-manifest bound is a safety bound on list cost and storage growth per org, five times
REG-NFR-01's 200; RST-NFR-02 measures that a 1 000-manifest registry lists within budget.

### 6.8 Migration from the settings store

The store in use is decided by `RegistryState` in the org's namespace, never by a setting a user can
write:

| `RegistryState` | Readers use        | Writers                                                      |
| --------------- | ------------------ | ------------------------------------------------------------ |
| absent          | settings store     | settings store (today's behaviour)                           |
| `migrating`     | settings store     | **refused**: `503` `registry_migrating`, "retry in a minute" |
| `active`        | App Platform store | App Platform store; settings writes refused                  |

Migration steps, run by the app backend as its service account:

1. **Claim.** `Create RegistryState{phase: migrating, startedAt, sourceDigest: ""}` with
   create-must-not-exist (P3). Exactly one replica wins; the others see `migrating` and wait.
2. **Copy.** Read the settings document; for each entry create its `Manifest`, `ManifestRevision`s and
   (encrypted) `ManifestDraft` with create-must-not-exist. An object that already exists with the
   **same** content digest counts as done (resumable after a crash); with a different digest the
   migration stops with `migration_diverged` and an error log naming the manifest, and stays
   `migrating` (writes refused, queries unaffected) until an admin retries.
3. **Settle.** Re-read the settings document after **twice the write timeout** (2 × 10 s). If its
   registry digest differs from what was copied (a write accepted by a replica that checked state just
   before step 1), go back to step 2 for the changed entries. Stop after three rounds with
   `migration_unstable`.
4. **Activate.** `Put RegistryState{phase: active, sourceDigest}` conditional on the version from step
   1. From here, every reader and writer uses the App Platform store.
5. **Detect late writes.** For 24 h after activation, the app backend compares the settings
   registry's digest with `sourceDigest` at start-up and hourly. A mismatch means a write committed
   after step 3 (for example by a replica paused mid-request). It is **not** applied automatically; the
   backend logs an error and an audit line naming the manifests, and the Manifests page shows an
   `Alert` to registry admins: "Changes saved during the storage move weren't carried over: `<names>`.
   Review and re-apply them." with an action that loads each changed entry **as a draft** (never
   published) for review.
6. **Keep the old copy.** The settings registry is left in place, frozen, for one minor release as a
   rollback source (§11), then removed by a later write that a registry admin confirms.

Who starts it: phase 3 starts it automatically on the first registry write by a caller holding every
registry write action (RFC 0004's SEC-FR-18 class), or from **Move registry storage** in the app's
configuration page (§8). RFC 0005's drafts envelope, if present, is decrypted and re-encrypted into
`ManifestDraft` in step 2.

### 6.9 Effect on other RFCs

| RFC                 | Today it waits on…               | After this RFC                                                                                                                                                                           |
| ------------------- | -------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0004 (#69)          | §6.7 full-set rule, T13, phase 4 | `Capabilities.CrossReplicaCAS` is `true` once `RegistryState` is `active`; RFC 0004 phase 4 lifts the full-set rule **for that org only**, with its own two-backend test.                |
| 0005 (#71)          | §6.2 snapshot store, phase 2     | Its `Snapshot` interface becomes the settings store's inner layer (§6.2); phase 2 maps drafts to `ManifestDraft` with §6.5a encryption, so its at-rest property holds. Amendment needed. |
| 0006 (#72)          | T11 cross-replica window         | Contributors live in the draft ciphertext; evidence in the immutable `ManifestRevision`; T11 closes with the conditional `PutManifest`.                                                  |
| 0001 (#61)          | §12 registry size                | Per-object limits (§6.7) replace the 4 MiB budget; composite manifests stay within `manifest.MaxBytes`.                                                                                  |
| Ownership (backlog) | manifests as objects             | Unblocked; its RFC decides scopes.                                                                                                                                                       |

## 7. Security considerations

The store holds no credentials. Its assets are the **integrity** of published manifests (they decide
which hosts and databases every connection calls, with that connection's credentials), the
**confidentiality** of drafts (SEC-FR-09, RFC 0005), and the **integrity of the audit trail**.

| #   | Threat                                                                                                                                                                          | Mitigation                                                                                                                                                                                                                                                                                                                                                                                       | Requirement           |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------- |
| T1  | A user writes a `Manifest` directly through the platform API, skipping `manifest.Parse`, authorization, attribution and audit (REG-FR-08).                                      | P4: only the app's service account holds write verbs; if not expressible, admission refuses any other identity; otherwise the gate fails. A test with an org `Admin` token and a `plugins:write` holder asserts `403` on every verb.                                                                                                                                                             | RST-SEC-01            |
| T2  | A user reads `ManifestDraft` directly (draft disclosure).                                                                                                                       | P5: no basic role reads it; content is ciphertext under a key only the backend holds (§6.5a), so even a misgranted read reveals only names and timestamps.                                                                                                                                                                                                                                       | RST-SEC-02            |
| T3  | Cross-org access: a token of org 2 reads or writes org 1's registry.                                                                                                            | Namespace derived from the plugin context's org on the server, never from the request (P6); test with two orgs.                                                                                                                                                                                                                                                                                  | RST-SEC-03            |
| T4  | Lost update across replicas undoes a publish or delete.                                                                                                                         | Every commit is a `resourceVersion`-conditional write (P2); unknown outcomes are re-read, never retried blindly (§6.5).                                                                                                                                                                                                                                                                          | RST-FR-02             |
| T5  | Draft ciphertext moved to another manifest, org or base revision to confuse a reviewer.                                                                                         | AEAD with AAD binding namespace, object, base revision and key ID (§6.5a).                                                                                                                                                                                                                                                                                                                       | RST-SEC-02            |
| T6  | Name collision: a crafted new name maps to a legacy name's hashed object.                                                                                                       | New names may not match the hashed form `x-` + 40 base32 characters (§6.4); `spec.name` is compared on every read and a mismatch is refused.                                                                                                                                                                                                                                                     | RST-FR-04             |
| T7  | Writes during migration are lost or the state is flipped back to settings by someone who can write plugin settings.                                                             | State lives in `RegistryState`, writable only by the app's account; writes refused while `migrating`; settle re-read; late writes detected and surfaced, never auto-applied (§6.8).                                                                                                                                                                                                              | RST-FR-05, RST-FR-06  |
| T8  | Resource exhaustion: a writer creates thousands of manifests, revisions or orphans.                                                                                             | 1 000 manifests per org, history trimmed to 10, orphans deleted after 1 h, per-object size checked before write (§6.7); writes need registry write actions.                                                                                                                                                                                                                                      | RST-NFR-02            |
| T9  | Over-privileged service accounts.                                                                                                                                               | App account: verbs on its four kinds only; datasource account: `get` on `manifests` and `manifestrevisions` only; the app account keeps `plugins:write` on this app only, because the draft key ring lives in its `secureJsonData`; registry writes stop using it once `active`.                                                                                                                 | RST-SEC-04            |
| T10 | Draft content leaks through the platform's own history, audit or logs.                                                                                                          | P10; drafts are ciphertext before they reach the platform; our logs carry names, versions and digests, never content (OBS-NFR-01).                                                                                                                                                                                                                                                               | RST-SEC-02            |
| T11 | Loss of the draft key ring makes drafts unrecoverable.                                                                                                                          | Availability risk only (published manifests unaffected); documented backup requirement; explicit "discard unreadable draft" path; audited.                                                                                                                                                                                                                                                       | RST-FR-07             |
| T12 | A downgrade to a build without this store reads the frozen settings copy and serves stale manifests.                                                                            | Documented: downgrade after activation needs an export/import; the frozen copy is kept one release only; the release notes say so (§11).                                                                                                                                                                                                                                                         | RST-FR-08             |
| T13 | A user with `plugins:write` on the app replaces the draft key ring through the settings API (drafts become unreadable, or new drafts are encrypted under a key the user knows). | The key ring carries a key-check value (HMAC of a fixed label under each key) mirrored in `RegistryState`, writable only by the app account; a ring that doesn't match is refused, drafts are not written under it, and an error and audit line are raised. A known key alone reveals nothing without read access to `ManifestDraft` (T2). RFC 0004 removes `plugins:write` from registry roles. | RST-FR-07, RST-SEC-02 |

No existing control is weakened: validation, authorization and audit stay in the app backend (T1),
drafts stay encrypted at rest (T2, §6.5a), and the datasource's access narrows from reading the whole
settings document to reading published manifests (T9).

## 8. UX

Most of this is invisible. Visible changes, all with `@grafana/ui` components:

- **Conflicts** use the existing message and **Reload** action (REG-FR-07); they now also happen across
  servers.
- **Configuration page** (app config, registry admins only): a **Registry storage** `Field` showing
  "Plugin settings" or "Grafana resources", with a `Badge` for `migrating`. A **Move registry storage**
  `Button` opens a `ConfirmModal` ("Manifests will move to Grafana resources. Editing is paused for up to
  a minute; queries keep working. This can't be undone from the UI.") and shows progress with
  `LoadingBar` and the per-step result.
- **During migration**, write buttons on the Manifests page are disabled with a `Tooltip` "Registry
  storage is moving; try again in a minute"; the API returns `503` `registry_migrating`.
- **Late writes** (§6.8 step 5): an `Alert` (severity `warning`) on the Manifests page listing the
  manifest names, each with **Load as draft**.
- **Unreadable draft**: the draft panel shows an `Alert` (severity `error`) "This draft can't be
  decrypted" with **Discard draft**.
- **Full registry**: the create form shows "This org has 1 000 manifests, the most it can hold. Delete
  unused manifests to add more."

Copy follows `.github/agents/ux-ui-architect.agent.md` (sentence case, plain words, say what happens
next).

## 9. Observability, testing and docs

**Metrics** (app backend, registered like `pkg/plugin/metrics.go`):

- `entire_registry_store_operations_total{store, op, result}` (`result` = `ok`, `conflict`,
  `not_found`, `too_large`, `error`);
- `entire_registry_store_operation_duration_seconds{store, op}` histogram;
- `entire_registry_store_conflicts_total{op}` (G1's signal);
- `entire_registry_migration_state{phase}` gauge and `entire_registry_migration_late_writes`.

No metric label carries a manifest name (cardinality and confidentiality).

**Logs and audit.** Each store call logs at debug with op, object name, versions and duration; never
content. Migration steps log at info; divergence, instability and late writes at error, and as audit
lines (AUD-FR-04) with the actor and the manifest names. **Traces**: one span per store call under the
request span (`pkg/plugin/tracing.go` conventions).

**Tests.**

- `storetest` contract suite (§6.2) against the fake, the settings store and the App Platform store.
- **Two-backend test** in CI: two Grafana replicas on one database (docker compose), concurrent
  publish/draft/delete on the same and different manifests; asserts no lost update, conflicts counted
  (RST-NFR-01). This is the test RFC 0004 phase 4 and RFC 0006 T11 reference.
- **Crash tests**: kill the app between every publish step and every migration step; assert the
  invariants of §6.5 and §6.8 (no mixed revision visible, resumable migration, no auto-applied late
  write).
- **Authorization tests**: T1, T2, T3 with real tokens on a real Grafana.
- **Name mapping** fuzz test (round trip, no collision between valid new names and hashed names).
- **Crypto** tests: AAD binding, key rotation, unreadable draft path.
- E2E (Playwright, `run-e2e` skill): migration from a seeded settings registry; conflict across two
  servers; late-write alert.

**Docs.** `docs/requirements/registry.md` current design; README "Storage and high availability";
upgrade notes (migration, rollback, backup of plugin settings for the key ring); `docs/development.md`
for the two-replica compose profile.

## 10. Alternatives

1. **Keep the settings store with RFC 0004's full-set rule.** No CAS ever: partial roles stay refused,
   RFC 0006 T11 stays, the 4 MiB ceiling stays. This is the outcome if the gate fails.
2. **External API server or operator** (an app-sdk app deployed beside Grafana, or a Kubernetes
   cluster's API server). Real CAS, but every install needs extra infrastructure, credentials and
   network paths that a Grafana plugin can't assume. Rejected (non-goal).
3. **One App Platform object holding the whole registry.** CAS, but the size ceiling stays, every write
   contends with every other, and per-manifest permissions stay impossible. Rejected.
4. **A plugin-managed database** (SQLite on disk, or a connection to Grafana's database). Not shared
   between replicas (SQLite) or reaches into Grafana's schema without a contract (shared DB). Rejected
   on reliability and security.
5. **Borrow another Grafana resource with versions** (dashboards' `version`, library panels). Has a
   precondition, but stores manifests as something they aren't, visible and editable through other
   UIs and permissions. Rejected.
6. **Lease/lock in plugin settings.** Without a conditional write, a lease can't be taken safely
   either. Rejected.
7. **Unencrypted drafts in `ManifestDraft`** relying only on RBAC. Simpler, but weakens RFC 0005's
   at-rest property. Rejected (stricter option).

## 11. Pros and cons

**Pros:** real cross-replica conflict detection; no registry-wide size ceiling; one-object reads for
queries; unblocks RFC 0004 phase 4, RFC 0005 phase 2, RFC 0006 T11 and per-manifest ownership; history
becomes immutable; the `Store` interface is worth having even if the gate fails.

**Cons:** depends on platform features that must be verified first; multi-object publish needs careful
failure handling; a new key ring to back up; a one-way migration whose rollback is export/import; more
API calls per publish (four instead of two).

## 12. Rollout

| Phase | Scope                                                                                                                                                        | Flag / gate                                                                   |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------- |
| 0     | Platform spike: P1–P10 with evidence, recorded in this RFC. **Gate.**                                                                                        | Gate fails → revise or dismiss                                                |
| 1     | `Store` interface and settings implementation; `storetest`; `Service` uses it. No behaviour change. (Worth shipping even if phase 0 fails.)                  | None                                                                          |
| 2     | App Platform store, kinds, draft encryption, service-account permissions; two-backend and authorization tests; only used when `RegistryState` is `active`.   | Behind `registryStore` = `appplatform` in the backend's config for tests only |
| 3     | Migration (§6.8), UI (§8), metrics; new installs start `active`.                                                                                             | Automatic, with the admin action                                              |
| 4     | RFC 0004 phase 4 / RFC 0005 phase 2 / RFC 0006 T11 switch on per org; settings registry writes removed from the code; kinds go `v1`; remove the frozen copy. | After one release with no migration errors                                    |

**Definition of done:** P1–P10 recorded; every `RST-*` requirement `Done` with tests; the two-backend
test green in CI on the minimum and latest Grafana; migration crash tests green; docs and upgrade notes
published; no open security finding.

## 13. Dependencies

- Grafana platform support (phase 0). The plugin's `grafanaDependency` (`>=13.2.0`) may need raising if
  P1 needs a newer release; that is a decision for the owner, recorded here.
- RFC 0004 for the action names writers are authorized with (until then, `access.CanEditRegistry`).
- RFC 0005 for the draft read route; this RFC works with or without it (it migrates the settings draft
  or RFC 0005's envelope).

## 14. Open questions and decisions

1. **Encrypt drafts in the App Platform store?** Decided: yes (§6.5a, alternative 7), the stricter
   option.
2. **Who may write the kinds directly?** Decided: only the app's service account; failing that,
   admission; failing both, the gate fails (§6.1).
3. **Auto-apply late writes after migration?** Decided: no; surface them and load as drafts (§6.8),
   because an automatic apply would publish something nobody reviewed.
4. **Multi-org.** Open, out of scope: objects are namespaced, but the managed service account is
   single-org. Tracked in the backlog if phase 0 shows a way.
5. **Raise `grafanaDependency`?** Open until phase 0.
6. **History limit.** Kept at 10; separate objects make raising it cheap later.

## 15. Review log

| #   | Reviewer | Finding | Resolution |
| --- | -------- | ------- | ---------- |
