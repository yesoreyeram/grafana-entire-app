# RFC 0006: Two-person publish rule — only a publisher who didn't write a draft can make it live

| Field          | Value                                                                                                                                                                                       |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 17)                                                                                                                                                                         |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                           |
| Created        | 2026-12-21                                                                                                                                                                                  |
| Area           | security, registry, audit, ui                                                                                                                                                               |
| Requirements   | [approvals.md](../requirements/approvals.md) `APR-FR-01`…`APR-FR-07`, `APR-SEC-01`…`APR-SEC-04`, `APR-UI-01`, `APR-OBS-01`, `APR-NFR-01`, all `Proposed (RFC 0006)`                         |
| Related        | REG-FR-02, REG-FR-04, REG-FR-05, REG-FR-07, REG-FR-10, REG-FR-11, AUD-FR-01, AUD-FR-04, AUD-NFR-01, SEC-FR-09; RFC 0004 (#69) §6.2, §6.3, §6.7, decision 9; RFC 0005 (#71) §6.1, §6.4, §6.7 |
| Backlog item   | `RFC backlog` epic (#70): "Two-person publish rule (approver ≠ author)"                                                                                                                     |
| Decision owner | Repository owner                                                                                                                                                                            |

## 1. Summary

Publishing a manifest decides which hosts and databases every connection that follows it calls, with
that connection's credentials, from dashboards and alert rules alike. Today one person decides it
alone: whoever can write the registry can save a draft and publish it a second later
(`pkg/registry/service.go`, `Publish`). RFC 0004 (#69) keeps that true: its **Manifest publisher** role
includes authoring. Organisations under change control (SOX, ISO 27001 A.8.32, SOC 2 CC8.1) expect
**four eyes** on production configuration: the person who wrote a change is not the only person who
released it.

This RFC adds an **opt-in, per-org approval rule**. When it is `required`, **publishing is the
approval**: only a holder of `manifests:publish` who did **not** contribute to a draft may publish it,
after reviewing its exact diff through RFC 0004's `publish-preview`. Authorship is recorded by stable
user ID, never by login; unknown authorship blocks; automation-written drafts need a person; rollback
in one step is limited to the revision just replaced.

**Two layers, shipped at different times (revision 8).**

- **Attribution** (phase 1, after RFC 0004 phase 1 and RFC 0005 phase 1): every draft records who
  wrote it, every revision records who wrote and who published it, History shows both, and audit lines
  carry them. No enforcement and no enforcement claim: it's evidence for reviewers, and the data the
  rule will need.
- **Enforcement** (phase 2): the `required` rule, **only on the compare-and-swap registry store**
  (REG-FR-10). Revisions 3–7 tried to enforce on the app's plugin settings and kept meeting the same
  wall: Grafana's settings API has no conditional write, so a stale save from another Grafana server
  can revert the policy, approval history or the current revision, and anyone with `plugins:write`
  can rewrite any of it. Each mitigation (markers, an encrypted witness, split keys, high-water marks)
  closed one interleaving and opened another (review log rows 25–61). Rather than ship a control with
  known bypasses, enforcement waits for a store where every write is conditional and the approval
  fields are **server-owned** (§6.1). Until then `POST policy` refuses `required` with `409`
  `store_required`.

**Trust boundary.** On the CAS store, approval state is written only by the app backend; users,
including org admins, change it only through the app's routes. Administrators with direct database or
storage access remain outside the boundary, as for every Grafana resource.

## 2. Glossary

- **Actor** — the stable identity of a caller: the immutable user or service-account UID in the
  verified Grafana ID token (`sub`) with its org namespace, as RFC 0004 §6.3 obtains it (phase 0 gate).
  Never the login, email or display name.
- **Actor hash** — `ah1:` + the first 32 hex characters of SHA-256 over
  `"entire-actor:v1:" + namespace + ":" + actor`. Stored only in confidential, server-owned places
  (drafts once private, §6.2; server-owned approval fields, §6.1); never in an org-readable document or
  a response.
- **Contributor** — an actor who made a content-changing draft write (§6.2) to the current draft.
- **Unknown contributors** — a draft whose full contributor set can't be established; the sticky
  sentinel `"unknown"`.
- **Manifest hash** — SHA-256 of the RFC 8785 (JCS) encoding of the parsed manifest JSON, never of
  stored text (storage may re-serialize).
- **CAS store** — the registry store of REG-FR-10, where every write carries a precondition on the
  version it read and fails if anything changed since.
- **Server-owned field** — a field only the app backend's service account can write (§6.1).
- **Eligible publisher** — under `required`, a user holding `manifests:publish` (and, before RFC 0004
  phase 4, its full write set) who is not a contributor and is not a service account (unless the
  policy allows service accounts).

## 3. Motivation

1. **Single-person release of server-side egress.** A manifest is code the Grafana server runs; its
   hosts, paths, SQL and auth placement decide where connection credentials go (SEC-FR-01, RFC 0001
   §6.5). One compromised or careless account with publish rights can repoint every connection that
   follows a manifest; REG-FR-04's breaking-change confirmation is confirmed by the person who made the
   change.
2. **RFC 0004 made it possible and deferred it** (its §4 non-goal and decision 9; `RFC backlog` #70).
3. **Today's attribution can't support four eyes.** `Draft.UpdatedBy` and `Revision.PublishedBy` hold
   the **login** (`pkg/app/app.go`, `write` passes `user.Login`; `pkg/registry/registry.go`); only the
   last editor is kept, and users can rename their own login.
4. **Auditors ask "who approved this?"** Nothing records who wrote what was published.

**Expected value.** Who: organisations under change control and their auditors. How: phase 1 gives
trustworthy attribution (who wrote, who published) on every revision; phase 2 makes it impossible to
publish one's own change. How we'd know: History and audit lines name writers and publishers from
phase 1; with the rule on, the e2e test shows an author refused and a second user publishing exactly
the reviewed bytes, and
`max by (namespace) (entire_registry_current_revisions_outside_rule{reason=~"unapproved|evidence_mismatch|stale_replay"})`
stays 0.

## 4. Goals and non-goals

**Goals**

- G1. With the rule `required`, no draft becomes current unless an eligible publisher who didn't
  contribute to it reviewed and published its exact bytes; the one exception is a bounded rollback to
  the revision just replaced, itself approved (§6.4).
- G2. Identities compare on stable actor IDs from a verified token, never on logins.
- G3. Unknown authorship blocks, never unblocks.
- G4. Evidence: each revision records writers and publisher; each step is audited.
- G5. **No enforcement claim without a store that can enforce it**: `required` exists only on the CAS
  store with server-owned approval fields.
- G6. Fail closed on a missing identity, an unreadable contributor set or a precondition failure.

**Non-goals**

- Enforcement on the plugin-settings store (rejected, §10 alternative 7).
- Stopping administrators with direct storage access.
- A separate approve step, N-of-M approvals, approver groups or per-manifest approvers (alternative 1;
  per-manifest ownership is its own backlog item).
- Approval for delete (§14 Q5), connection changes or draft runs.

## 5. Use cases

1. **Attribution (phase 1).** Ben publishes Ana's change to `billing-api`; History shows "Written by
   Ana · published by Ben", and the audit line names both by login and actor hash.
2. **Change control (phase 2).** Ana drafts; her **Publish** is disabled: "You edited this draft. A
   publisher who didn't edit it must publish it." Ben reviews the diff and publishes.
3. **The reviewer edits.** Ben fixes a typo; he is now a contributor too; a third publisher must
   publish.
4. **Automation.** A CI service account saves drafts; Ben publishes after confirming "I reviewed this
   change and didn't write its source."
5. **Emergency rollback.** Revision 7 breaks dashboards; revision 6 was approved and replaced two hours
   ago; any eligible publisher rolls back in one step. Older revisions go through a draft.
6. **Break glass.** A settings administrator turns the rule off through `POST policy` (audited at
   `warn`, banner shown), publishes, and turns it back on; that revision is labelled "Published while
   the approval rule was off".

## 6. Proposal

### 6.1 Storage requirements for enforcement (on REG-FR-10's store)

Phase 2 needs these properties from the CAS store; the store's own RFC (backlog item "App Platform
registry store", #70) must provide them, and this RFC's phase 2 doesn't start until its tests show them:

- **S1. Conditional writes.** Every write of an entry, of the policy and of approval history carries a
  precondition on the version it read and fails with a conflict if anything changed since, across all
  Grafana servers. This removes the stale-save reverts of revisions 3–7 (review log rows 31, 58, 62).
- **S2. Server-owned approval fields.** `contributors`, revision `approval` evidence, the approval
  history (`approved`, `head`) and the policy are writable **only** by the app backend's service
  account (an admission check or a separate resource users have no write permission on). Users,
  including org admins, change them only through the app's routes, which apply the rule. This removes
  forged evidence, forged history and forged policy (rows 9, 27, 36, 45, 63). The same holds for the
  **publication fields themselves** — the current revision's manifest bytes, which revision is current,
  and history — so a direct user write that changes what connections run is rejected at the storage
  boundary even when it leaves approval fields untouched (row 113); a test attempts exactly that.
- **S3. Monotonic history.** `head` per manifest (latest authorized revision, manifest hash, entry
  generation, a `seq` that only grows) is updated in the same conditional write as the entry, so it
  can't regress (rows 44, 59, 62).
- **S4. Entry generation.** Each entry has an immutable generation (the resource UID); a deleted and
  recreated name is a new generation, and approval history is keyed by it (row 66). Deletion
  tombstones and per-generation history are bounded by a global budget the store defines. Approval
  history per live entry is a ring of its last N approved revisions (N ≥ 2, so the predecessor rollback
  always works): an append to a live entry evicts its oldest **non-predecessor** entry and so never
  grows the total. Only state that replay detection needs and that only grows — tombstones and new
  generations — counts against the global budget. When it is reached, creating a manifest (or
  recreating a deleted name) is refused with a capacity error; publishes, restores, draft writes and
  deletes of existing entries keep working, and nothing replay detection needs is reclaimed (rows 83,
  87).
- **S6. Publication fenced against policy changes.** A publish, restore or delete commits only if the
  policy version it evaluated is still current: the store either commits the entry and checks the
  policy version in one transaction, or every policy change and every entry write go through one
  serialization point (for example, the policy version is part of each entry write's precondition,
  and enabling the rule or turning `serviceAccountApprovers` off bumps it). Otherwise a self-publish
  evaluated under `off` on one server could commit after another server enabled the rule, with neither
  resource's own precondition failing (write skew; row 81). A two-backend test interleaves an enable
  with a self-publish and asserts the publish fails with a conflict and is re-evaluated under
  `required`. The same serialization covers the **enable** itself: `POST policy` captures `baseline`
  from the entries and commits the policy only if none of those entries changed since the capture
  (same transaction, or a retry on any intervening entry write), so an `off` publish can't slip in
  between capture and commit (row 92).
- **S7. Every write gated on enforcement capability.** Once a policy resource exists, the store
  rejects entry and policy writes from any backend build below the enforcement capability — at every
  write, not only when enabling — so an older build started later, or a downgrade, can't write
  (row 91). A test starts an older backend after the enable and asserts its publish is rejected.
- **S8. Imported provenance isn't trusted.** Data migrated from the plugin-settings store (phase-1
  contributors, revision evidence) was writable by settings administrators, so on import every draft's
  contributors become sticky `"unknown"` and every revision's evidence is kept as attribution only
  (`imported: true`, never `satisfied`), unless independently authenticated by the app's own audit
  trail (row 90). A test forges a contributor list before migration and asserts the draft can't be
  published under `required`.
- **S5. Readable classification.** An authorized read route returns, per manifest, the backend-computed
  classification of the current revision (§6.7) **and of every retained history revision**, so the UI
  never classifies from documents a user could have written (rows 74, 100). History rows are classified
  from their own server-owned evidence only — `approved` when it shows `policy: "required"` and
  `satisfied: true`, `rule_off`, `before_rule` or `imported` otherwise — without the current-only `head`
  check.
- **S9. Draft fenced at publish.** The publish commit validates the **draft's** version (and so its
  contributors) atomically with the entry write — one transaction, or the draft version as part of the
  entry write's precondition — so a draft saved by another server after the preview can't be published
  under an older preview's approval; the publish fails with `preview_stale` (row 99). A two-backend test
  saves D2 between preview and publish of D1.
- **S10. Provenance for every selectable revision.** Display attribution (writer and publisher logins)
  and confidential provenance (actor and identity hashes, automation flag) are retained for **every**
  revision History can show or restore, off-policy and imported ones included, not only for approved
  ones; the S4 ring keeps at least as many entries as the document history, and that retention counts
  in the budget and tests (row 101).
- **S11. Exact authorship index.** As specified in §6.2: one record per manifest hash, server-owned,
  never evicted, updated in the same commit as the write it records, with its own ceiling.
- **S12. Activation record.** Enabling the rule writes, atomically with the policy, a server-owned
  activation record that only `POST policy` with `off` removes. A missing policy with an activation
  record present is enforced as `required` (row 111), so enabling on an empty org and then losing the
  policy can't fall back to `off`; a test enables on an empty org, deletes the policy resource and
  asserts `required`.

Policy resource (server-owned, S2):

```json
{
  "approval": "required",
  "serviceAccountApprovers": false,
  "since": "…",
  "changedBy": { "login": "ana" },
  "baseline": { "billing-api": { "revision": 7, "manifestHash": "…", "generation": "…" } }
}
```

- `approval` is `off` or `required`; an unknown value is enforced as `required`. A policy resource
  that **can't be read or decoded** (store error, bad data) is never treated as absent: the backend
  enforces `required` and refuses publishes with `503 policy_unavailable` until a read succeeds
  (row 114). **A policy resource that reads back as absent** is `off` only on first initialization —
  when successful reads show no S12 activation record, no approval history, no `head` and no evidence
  with `policy: "required"`. If any of those exist, the
  backend enforces `required`, logs `error` and reports it in the policy gauge until `POST policy`
  writes a policy again (fail closed; row 89). `serviceAccountApprovers`
  (default `false`, a missing value reads as `false`) is part of the same server-owned resource, so it
  can't be restored independently (row 63).
- `baseline` is written once, on the first enable, for every manifest with a current revision; a
  revision is "before the rule" only while revision, manifest hash and generation all match it.
- **Changing the policy:** `POST policy` `{v: 1, approval, serviceAccountApprovers, version}` (route class
  `access.FullSetAndAppSettings`: all four RFC 0004 user actions and `plugins:write` on the app;
  uncached, fail closed; conditional on `version`, S1). Turning it on is refused while any Grafana
  server runs a build that can't enforce (the store's own version gate) and while RFC 0005's migration
  is incomplete for the org (`drafts_not_private`). Turning it off is audited at `warn`.
- **Provisioning** follows the store's provisioning contract; provisioned policy can only turn the rule
  on, never off (row 48), and runs the same initialization as `POST policy`.

### 6.2 Contributors (draft-side data, phase 1)

Recorded on drafts once they are private (RFC 0005 phase 1), so no identity data, hashed or not, sits in
the org-readable `jsonData` (row 68):

```json
"contributors": [
  { "actorHash": "ah1:3c9e…", "login": "ana", "loginHash": "…", "emailHash": "…", "kind": "user", "at": "…" }
]
```

- **Content-changing draft writes** add the caller: `draft` (create and edit), `draft-from-revision`
  (below), each sample of Add samples, and RFC 0005's "Use this version". Cleared only by publish or
  discard; recorded whatever the policy.
- **Unknown is sticky (G3).** A missing, `null`, empty or undecodable set is `"unknown"`, stored
  explicitly on the next write; only publish or discard clears it. Under `required` such a draft can't be
  published (`409` `contributors_unknown`: "Nobody can tell who wrote this draft, so it can't be
  published under the approval rule. Discard it, then recreate it — the person who recreates it becomes
  its author, and another publisher can publish it.").
- **Inherited authorship, decided on the server (phase 2).** Inheritance needs the server-owned
  approval history and entry generation of the CAS store, so it ships in phase 2; in phase 1, "Load
  into editor" stays a client-side draft write and the draft records only its saver, which is enough
  for attribution and is never trusted for enforcement (S8) (row 93).
  `POST manifests/{name}/draft-from-revision`
  `{v: 1, etag, revision}` copies the stored revision server-side and inherits its publisher, contributors
  (with their kinds, `loginHash`, `emailHash`) and automation flag from the server-owned approval history,
  **only** when that history entry's generation and manifest hash both match the revision being copied;
  otherwise it adds `"unknown"` (rows 65, 66, 67). Every draft write also compares the saved manifest
  hash with the entry's history and the approval history (same generation), inheriting the same way, so
  pasting old text can't launder its author. When **several** revisions match the same manifest hash,
  the draft inherits the **union** of all their publishers and contributors, and `"unknown"` if any
  match has incomplete or missing provenance; it never picks one match (row 82).
- **Authorship index that never forgets (phase 2; S11).** History rings evict, so matching alone can't
  catch text pasted back after its revision left every history. The server-owned store keeps an
  **exact, keyed authorship index** (revision 15 replaces revision 13's Bloom-filter chain, whose false
  positives compounded across filters; row 106):
  - **Shape.** One record per manifest hash: the set of 64-bit truncated keyed identity hashes
    (actor, login, email; each with its key ID) of every contributor and publisher of that content, an
    `automation` bit, and an `unknownProvenance` bit. A lookup reads exactly one record; a false match
    needs a 64-bit collision for the same content and only ever refuses more.
  - **Writes are fenced (row 108).** The index record for the content being saved or published is read
    and updated in the **same** transaction or precondition as the draft or publish commit (S9), so a
    publisher can't pass the check and then race the same bytes in through another entry; a conflict
    retries the whole check. A two-backend test races a publish with a draft write of the same bytes
    in another entry.
  - **Inherited on every draft write, sticky across edits (row 115).** When a draft write's content
    hash has an index record, the record's identity hashes (with their key IDs), its `automation` bit
    and its `unknownProvenance` bit are added to the draft's contributors, where they stay until
    publish or discard. Editing the pasted text into new content therefore keeps the original authors
    as contributors. A test runs eviction → paste → edit → publish by the original author and expects
    a refusal.
  - **Unknown authorship is permanent too (row 116).** Any publish, under any policy, whose draft
    carried `"unknown"` contributors sets `unknownProvenance` on the published content's index record,
    so it stays covered after its revision leaves every history; a test covers an off-policy publish of
    a draft with unknown contributors, then rollover.
  - **Publish check.** Refuse (`publisher_is_contributor`) when any of the caller's identity hashes,
    computed under **every** key ID present in the record, is in it; refuse with
    `identity_key_missing` when a key ID the record uses is unavailable (row 110). `automation` makes
    the content automation-written (user publisher and `automationAck`, row 102).
    `unknownProvenance` requires a `legacyContentAck` from an eligible user publisher ("I didn't write
    this content"), recorded and audited like `automationAck`.
  - **Migration seeding (row 109).** On import (S8), every imported draft's and retained revision's
    manifest hash gets a record with `unknownProvenance`, and the phase-1 contributor hashes as
    additional deny entries, so imported content stays covered after its history rolls over.
  - **Coverage boundary (row 120).** The index can only know about content it has seen: everything
    saved or published since phase 1 started recording, plus what migration finds retained. Content
    written **and evicted before** that (older than the document history at migration) has no record;
    if someone else re-enters those exact bytes later, the index sees only them. The guarantee is
    therefore stated as covering content recorded since the index's coverage start
    (`coverageSince`, stored with S12's activation record and shown in the README); the residual case
    needs the original author to get another person to re-enter their old text and is listed in §7
    (T15). Failing closed for all unrecorded content isn't possible — new content is unrecorded too — so
    the RFC scopes the claim instead of overstating it. A test evicts content before migration and
    asserts the documented behaviour.
  - **Capacity (row 107).** The index has its own ceiling (default 64 MiB, about 1.5 million pairs at
    ~40 bytes each), separate from S4's creation budget; a `warn` and the gauge
    `entire_registry_authorship_index_ratio` fire at 80 %. At the ceiling, **every** operation that would
    add a pair — content-changing draft writes and publishes, under any policy — is refused with
    `authorship_index_full`; discards, deletes and reads keep working. Nothing is ever recorded
    partially or dropped, so raising the ceiling needs no backfill.
  - Tests: text pasted back after every history rolled over (human, automation and imported content);
    eligible publishers still pass after one million recorded pairs; key rotation and a missing key;
    exhaustion through edits to one existing entry, then discard, then recovery by raising the ceiling.
- **Bounds.** At most 16 stored contributors; logins stored truncated to 64 characters (comparisons use
  `loginHash`/`emailHash` of the full values). Under `required` a 17th distinct actor is refused (`409`
  `too_many_contributors`); under `off` the save succeeds and the draft becomes sticky `"unknown"`.
- **Identity hashes.** `loginHash` and `emailHash` are HMAC-SHA-256 of the full NFC-normalised,
  lower-cased value under a per-org key, so a reader of a draft can't confirm guessed logins or emails
  offline. An **absent or empty** login or email is not recorded and never compared (row 70).
- **Key lifecycle** (row 85). The key is generated once per org by the app backend and stored as a
  server-owned value on the CAS store (S2), or in the app's `secureJsonData` before then; it is never
  returned or logged. Every stored hash carries its key ID (`k1`, `k2`, …). Rotation adds a new key and
  **keeps** the old ones for comparison: the deny-only check computes the caller's hash under every key
  ID present in the contributor records. If a record's key is missing (lost or deleted), that record
  can't be compared, so under `required` the publish is refused with **`identity_key_missing`**
  (fail closed; this check runs before the `contributors_unknown` check, so a missing key always
  reports `identity_key_missing`), with a `warn` log (row 121). Losing a key therefore never makes a
  re-created author eligible. A test rotates the key and checks old and new records, and deletes a key
  and checks the refusal.

### 6.3 Content digest

`contentDigest = "sha256:" + hex(SHA-256(JCS({"v": 1, "namespace", "name", "generation", "source":
"draft" | "revision:<n>", "candidateHash", "currentRevision", "currentHash"})))` with manifest hashes
(§2). It records what went live over what; RFC 0004's `summaryDigest` still binds the preview the
publisher saw to the bytes committed.

### 6.4 Publish, restore and samples under `required` (phase 2)

**Publish of a draft.** After RFC 0004's checks, in the same conditional write, refuse (nothing written):

1. caller's actor hash among contributors: `403` `publisher_is_contributor`;
2. `"unknown"` among contributors: `409` `contributors_unknown`;
3. caller is a service account and `serviceAccountApprovers` is `false`: `403` `publisher_not_eligible`;
4. any contributor is a service account and the caller isn't a user: `403`
   `automation_needs_user_publisher`;
5. any contributor is a service account and the body lacks `automationAck: true`: `409`
   `automation_ack_required`;
6. **deny-only:** the caller's keyed `loginHash` or (present, non-empty) `emailHash` equals a
   contributor's: `403` `publisher_is_contributor` (catches an author re-created under a new UID).

The caller's permissions come from their own ID token; no third party's grants are looked up.

**Restore in one step** (`{v: 2, etag, revision, summaryDigest}`, RFC 0004) only if all hold, otherwise
`409` `approval_required_for_restore`:

- the server-owned `head` says the current revision is the authorized one, and `revision` is the
  authorized predecessor recorded with it (not merely `history[0]` of the document) (row 64);
- the predecessor was replaced at most 30 days ago, by the server-recorded replacement time (row 64);
- the approval history holds that predecessor with the same generation and manifest hash, and its
  `automation` flag is `false` unless the caller is a user (a missing flag reads as `true`) (rows 47, 65);
- the caller passes the publisher eligibility gate apart from the contributor checks;
- the predecessor's server-owned evidence shows `policy: "required"` and `satisfied: true`: an
  off-policy or pre-rule predecessor goes through a draft and another publisher, so an author can't
  restore their own self-published content after the rule is enabled (row 86).

The new current revision's evidence copies the predecessor's approver **from the server-owned approval
history**, never from the document (row 72), and is audited as `restore-approved`.

**Add samples** saves drafts only and lists them as "Saved as drafts. Another publisher must publish
them."

**`off`.** RFC 0004's behaviour; attribution still recorded; revisions record `policy: "off"` in their
server-owned evidence.

### 6.5 Revision evidence (`Revision`, `pkg/registry/registry.go`)

Phase 1 adds, as a server-owned field once on the CAS store (until then as public `jsonData` that is
**attribution only**, labelled as such and never used for any decision):

```json
"approval": {
  "v": 1,
  "kind": "publish",
  "policy": "required",
  "satisfied": true,
  "approvedBy": { "login": "ben", "kind": "user" },
  "contributors": [{ "login": "ana", "kind": "user" }],
  "contributorCount": 1,
  "automation": false,
  "automationAck": false,
  "candidateHash": "…",
  "contentDigest": "sha256:…"
}
```

The current revision's block shows at most 5 contributor logins with `contributorCount` for the rest:
a **display cap**, not truncation — the full set (up to 16) stays in the server-owned approval history
and the audit line, and inheritance uses the full set (row 94). Logins only in the evidence the UI
shows; actor and identity hashes live in the server-owned approval
history. History revisions keep a compact block: `{v, kind, policy, satisfied, approvedBy.login,
writers (up to 5 logins), contributorCount, automation, candidateHash}`, at most about 600 bytes with
64-character logins, so "Written by" stays readable for every displayed revision in both phases
(row 117) (the full block stays on the current revision and in the server-owned
approval history). APR-NFR-01's budget test measures the **worst-case serialized size** — 64-character
logins, 5 contributors on the current revision, full history, the approval history ring and
tombstones — of the whole stored object, together with RFC 0005's draft data where they share a
settings value, against the store's actual limit, and states the supported capacity from that
measurement rather than from this estimate (row 88).

### 6.6 What the UI receives

`publish-preview` and the draft reads return a server-computed `approval` block (`policy`, `state`,
contributor logins and kinds, `callerIsContributor`, `canPublish`, `reason`) from the same function the
publish route uses. Revision classifications for the Manifests list, header and History come from the
authorized read route of S5, never from documents the browser reads directly (row 74). No actor or
identity hashes appear in any response; a test scans every route.

### 6.7 Classification and detection (phase 2)

On the CAS store, the backend classifies each current revision, in this order: not equal to `head`
(including a deletion tombstone) → `stale_replay`; exactly equal to the first-enable `baseline` with no
newer `head` → `before_rule`; server-owned evidence `policy: "off"` → `rule_off`; server-owned evidence
`satisfied: true` matching `head` → approved; anything else → `unapproved` (rows 55, 59, 69). With S1–S3
these outcomes are not expected outside bugs or direct storage access; the gauge
`entire_registry_current_revisions_outside_rule{reason}` (org namespace only) is computed by each
process from the store on a 60 s timer using the app's service account, which needs no request context
on the CAS store (row 73), with `entire_registry_evidence_check_last_success_timestamp_seconds`. The
policy gauge reports the enforced state: `off` or `required` (row 75).

### 6.8 Interaction with other RFCs

- **RFC 0004 (#69).** Uses its checker, verified actor, `publish-preview`, `summaryDigest` and route
  classes; adds `FullSetAndAppSettings`; no new RBAC action. Its phase 4 (partial roles) also waits on
  REG-FR-10, so both RFCs' strongest guarantees arrive with the same store.
- **RFC 0005 (#71).** Phase 1 recording starts after RFC 0005 phase 1 so contributor data is
  confidential; its migration and conflict paths must carry `contributors` or leave them absent (read as
  `"unknown"`).
- **REG-FR-10 store RFC.** Must meet S1–S12; this RFC's phase 2 is blocked until it does.

## 7. Security considerations

**Assets:** what goes live (egress of connection credentials); integrity of attribution and approval
state; who works on unpublished drafts. **Actors:** authors, publishers, settings administrators,
service accounts and whoever controls their input, viewers, administrators with storage access.

| #   | Threat                                                                                                                | Mitigation                                                                                                                                                           | Requirement           |
| --- | --------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- |
| T1  | Login rename or shared names                                                                                          | Actor = immutable UID (phase 0 gate); logins display-only                                                                                                            | APR-SEC-01            |
| T1b | Author re-created under a new UID                                                                                     | Deny-only keyed login/email hash check; absent values never compared                                                                                                 | APR-SEC-01            |
| T2  | Self-publishing through automation                                                                                    | SA publishers need the policy flag; automation-written drafts need a user publisher and an acknowledgement; flag kept in server-owned history                        | APR-FR-04, APR-SEC-04 |
| T3  | Draft or current changes between review and publish                                                                   | RFC 0004 `summaryDigest`; conditional write (S1)                                                                                                                     | APR-FR-03             |
| T4  | Contributor loss                                                                                                      | Never dropped; sticky `"unknown"`; overflow under `off` becomes `"unknown"`                                                                                          | APR-FR-02, APR-SEC-02 |
| T5  | Old text laundered into a new draft                                                                                   | Server-side inheritance bound to generation and manifest hash                                                                                                        | APR-FR-02             |
| T6  | Policy reverted or relaxed outside `POST policy` (stale save, provisioning, forged write)                             | Server-owned policy resource with conditional writes (S1, S2); provisioning only tightens                                                                            | APR-FR-01             |
| T7  | Rollback to old, unreviewed or forged content                                                                         | Only the recorded predecessor of `head`, within 30 days by server time, matching server-owned history                                                                | APR-FR-05             |
| T8  | Rule turned off to self-publish                                                                                       | Only through `POST policy` by settings administrators; audited at `warn`; revision labelled `rule_off`                                                               | APR-FR-01, APR-FR-07  |
| T9  | Forged evidence, history or replayed snapshots                                                                        | Server-owned fields (S2), monotonic `head` (S3); classification flags anything else                                                                                  | APR-FR-06, APR-OBS-01 |
| T10 | Identity data exposed to readers                                                                                      | Recording only once drafts are private; keyed hashes; no hashes in responses                                                                                         | APR-SEC-03            |
| T11 | Cross-replica lost updates                                                                                            | Conditional writes on the CAS store (S1); no enforcement before it (G5)                                                                                              | APR-SEC-02            |
| T12 | Storage growth                                                                                                        | ≤ 16 contributors; compact history evidence; budget test on the CAS store                                                                                            | APR-NFR-01            |
| T13 | Contributor cap as lockout                                                                                            | Discard always allowed; any non-contributor can publish                                                                                                              | APR-FR-02             |
| T15 | Original author republishes content written and evicted before the index's coverage start, re-entered by someone else | Out of the index's knowledge; guarantee scoped to content recorded since `coverageSince`, documented; deny-only identity checks still apply to recorded contributors | APR-FR-04             |
| T14 | Enforcement claimed on a store that can't enforce                                                                     | `required` refused with `store_required` until REG-FR-10 meets S1–S12; phase-1 evidence on settings labelled attribution only and never used for a decision          | APR-FR-01             |

## 8. UX

All components from `@grafana/ui`; sentence case.

- **Approval rule setting** (shown to callers with the full set and `plugins:write`): `RadioButtonGroup`
  (`Off`/`Required`) in a `Field`; before the CAS store exists, `Required` is disabled with the visible
  reason "Requires the registry store upgrade (REG-FR-10)". `Checkbox` "Service accounts can publish
  under this rule" (disabled while Off). Turning it off opens a `ConfirmModal`.
- **Badges** from the S5 route: `Waiting for review`, `Not approved`, `Before approval rule`; reason in
  visible text and a `Toggletip`.
- **Publish:** RFC 0004's review `Modal` gains the approval section, the automation `Checkbox` and, for
  unknown contributors, an `Alert` with **Discard draft**.
- **History:** "Written by" and "Published by" columns from phase 1 (labelled "Recorded by the app" on
  the settings store). "Approved by" appears only for revisions whose server-owned evidence satisfies
  the rule (phase 2); attribution and off-policy publishes never show it (row 95); `Badge`s `Published while rule was off`, `Before approval rule`, `Rollback`.

## 9. Observability, testing and docs

**Audit (AUD-FR-04 extended)** from phase 1: publish lines add `contributors` (actor hashes, kinds),
`publisher`, `automationAck`, `candidateHash`, `contentDigest`; phase 2 adds `approvalPolicy`,
`policy-change` (`warn` when off), `restore-approved` and `publish-refused`.

**Metrics** (phase 2, org namespace only): `entire_registry_publish_refusals_total{reason}`,
`entire_registry_current_revisions_outside_rule{reason}`, `entire_registry_approval_policy{state}`,
`entire_registry_evidence_check_last_success_timestamp_seconds`.

**Tests.** Phase 1: contributor recording, sticky `"unknown"` (missing, empty, undecodable, legacy then
another user's save, overflow under `off`), keyed hashes and absent email, "Written by" readable on
every History row, no identity data in `jsonData` or responses. Phase 2: server-side inheritance bound to generation and hash, pasting old text, the authorship
index (eviction, paste, edit; unknown provenance; key rotation and loss); the publish decision table (every refusal code, two users without email, re-created user with a long
login, SA publisher with the flag off and on, automation draft without a user); restore of the recorded
predecessor within and after 30 days, of a non-predecessor, of an automation revision, with a tampered
approver; classification order including replay after a deletion tombstone and the first-enable
snapshot after a later publish; policy changes interleaved with publishes on two backends (no revert,
S1); provisioning can't turn the rule off; `store_required` before REG-FR-10; fuzz decoding of all new
fields; OSS e2e with two users.

**Docs.** README: what phase 1 records and that it's attribution, not enforcement; how phase 2 enforces
and that it needs the store upgrade; one person with two accounts defeats any two-person rule; whoever
controls automation input is an author; break-glass procedure.

## 10. Alternatives

1. **Separate approve step** — needs third-party permission checks and stored approvals (revision 1;
   rows 4, 5). Rejected for now.
2. **Approver ≠ last editor** — compares logins, forgets earlier contributors. Rejected.
3. **`manifests:approve` action** — grows RFC 0004's closed set. Revisit with per-manifest ownership.
4. **HMAC-signed evidence with a key in `secureJsonData`** — settings administrators can overwrite the
   key. Rejected.
5. **External GitOps review** (REG-FR-11) — complementary.
6. **Always on** — breaks single-admin installs. Rejected.
7. **Enforce on the plugin-settings store** (revisions 2–7): markers, an encrypted witness split into two
   secure keys, monotonic heads and process high-water marks. Each round of review (rows 25–75) found a
   further interleaving — stale whole-settings saves, unverifiable secure-value freshness in a request
   context, replays, regressions — because the store has no conditional write and every field is
   writable by settings administrators. **Rejected**: a security control with a growing list of known
   bypasses is worse than an honest "not yet". Its design work carries into S1–S12.

## 11. Pros and cons

**Pros:** attribution arrives early and is useful on its own; enforcement arrives with guarantees that
hold; small surface; no control that looks stronger than it is.

**Cons:** enforcement waits for REG-FR-10, which has no RFC yet (backlog item, #70); one person with two
accounts defeats it; legacy drafts must be recreated under the rule.

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                            | Definition of done                                                                                                                                                                                                                                                                                                                                                                         |
| ----- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 0     | Extend RFC 0004's spike: does `sub` carry the immutable user and service-account UID and survive a login rename?                                                                                                                                                 | Result recorded. **Gate:** if not, the RFC is revised.                                                                                                                                                                                                                                                                                                                                     |
| 1     | After RFC 0004 phase 1 and RFC 0005 phase 1: contributors on drafts, revision attribution evidence (`contentDigest` without a generation), audit fields, History "Written by" and "Published by" columns. `draft-from-revision` and inheritance move to phase 2. | Phase-1 parts done: APR-FR-02 (recording, no inheritance), APR-FR-03 (digest without generation), APR-FR-06 (attribution evidence), APR-FR-07 (publish audit fields), APR-UI-01 ("Written by"/"Published by"), APR-SEC-01 (identity and keyed hashes; publish refusals are phase 2), APR-SEC-03, APR-NFR-01 (settings store); phase-1 tests green; README says attribution only (row 104). |
| 2     | After the REG-FR-10 store (RFC 0007, #73) meets S1–S12: policy resource and route, enforcement of publish, restore and samples, classification, metrics, UI.                                                                                                     | All remaining APR rows done; phase-2 tests and OSS e2e green on the Grafana matrix.                                                                                                                                                                                                                                                                                                        |
| 3     | With RFC 0004 phase 4: Enterprise e2e with separate author and publisher roles.                                                                                                                                                                                  | An `Editor` with Manifest author can't publish own draft; a Manifest publisher can.                                                                                                                                                                                                                                                                                                        |

No feature flag: the rule is the switch and defaults to `off`.

## 13. Dependencies

- RFC 0004 (#69) phase 1 — hard dependency for phase 1.
- RFC 0005 (#71) phase 1 — hard dependency for phase 1.
- REG-FR-10 compare-and-swap store meeting S1–S12 — hard dependency for phase 2; its design is RFC 0007
  "App Platform registry store" (#73), which must list S1–S12 as requirements it meets.

## 14. Open questions and decisions

1. **Separate approve step?** No (alternative 1).
2. **Unknown contributors?** Sticky, cleared only by publish or discard.
3. **Restore?** Only the recorded predecessor of `head`, within 30 days.
4. **Service accounts?** Not eligible by default; automation drafts need a user.
5. **Approval for delete?** Out of scope.
6. **Approval comments?** Deferred to AUD-FR-05.
7. **Enforce before the CAS store?** **No** (revision 8): rejected after seven review rounds
   (alternative 7). The owner may prefer to dismiss the enforcement half until the store RFC exists;
   the attribution half stands on its own.

## 15. Review log

| #   | Reviewer                                                                                                        | Finding                                                                                                                                                                                          | Resolution                                                                                                                                                                                                                                                                                                                                                                              |
| --- | --------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (H1)                                                                                         | Re-saving a legacy draft records only the saver, making the real author eligible; same for "Load into editor" of an unapproved revision.                                                         | Sticky `"unknown"` sentinel cleared only by publish or discard; missing/empty/undecodable sets are unknown; "Load into editor" inherits authorship or `"unknown"` (§6.2, T4, T5).                                                                                                                                                                                                       |
| 2   | system-design-architect (2)                                                                                     | Same legacy-draft bypass, also via old-replica saves dropping `contributors` during a rolling upgrade.                                                                                           | As row 1; enabling refused until `writerVersion` shows all writers are phase-1+ (§6.1); tests for both sequences (§9).                                                                                                                                                                                                                                                                  |
| 3   | security-architect (H2)                                                                                         | A service account writes the draft, then the human who controls its input publishes as a "non-contributor".                                                                                      | Drafts with a service-account contributor need `automationAck` from the publishing user, recorded and audited; README: automation input owners are authors (§6.4, T2).                                                                                                                                                                                                                  |
| 4   | security-architect (H3)                                                                                         | Re-checking a third-party approver's `manifests:publish` has no mechanism in RFC 0004 and would need a new `iam` grant.                                                                          | Separate approve step removed: the non-contributor publishes, checked with their own token (§6.4, alternative 1).                                                                                                                                                                                                                                                                       |
| 5   | system-design-architect (3)                                                                                     | Same as row 4; deleted or disabled approvers undefined.                                                                                                                                          | As row 4: no stored approvals remain.                                                                                                                                                                                                                                                                                                                                                   |
| 6   | security-architect (H4)                                                                                         | A missing `policy` reads as `off`; provisioning, stale writes and old builds silently disable the rule.                                                                                          | Own `jsonData.registryPolicy` key; a missing policy with `required` evidence is enforced as `required`, `error` log, policy gauge; only `POST policy` turns it off (§6.1, T6).                                                                                                                                                                                                          |
| 7   | system-design-architect (1)                                                                                     | Policy inside `registry` is dropped by every old-build write; provisioning text contradictory.                                                                                                   | As row 6; provisioning behaviour restated (§6.1).                                                                                                                                                                                                                                                                                                                                       |
| 8   | security-architect (M1)                                                                                         | One-step restore of any approved revision can revive old risky content (lapsed vendor domain).                                                                                                   | Only `history[0]` within 30 days (§6.4, T7).                                                                                                                                                                                                                                                                                                                                            |
| 9   | security-architect (M2)                                                                                         | Restore records no evidence and trusts a stored `satisfied` flag over rewritten bytes; reconciliation fails for restores.                                                                        | `candidateSha256` stored and checked on restore; restore evidence `kind: "restore"`; `restore-approved` audit line joins the reconciliation (§6.3–6.5, §6.7, T7b).                                                                                                                                                                                                                      |
| 10  | system-design-architect (5)                                                                                     | Restore contradicts G1 and its evidence is undefined.                                                                                                                                            | G1 states the bounded rollback exception; evidence as row 9.                                                                                                                                                                                                                                                                                                                            |
| 11  | security-architect (M3)                                                                                         | `sub` may be a login or a reusable numeric ID; re-created users get a new ID.                                                                                                                    | Phase 0 gate on an immutable UID; deny-only login/email match check (§6.4, T1b).                                                                                                                                                                                                                                                                                                        |
| 12  | security-architect (M4)                                                                                         | Contributor data and actor IDs exposed in `jsonData` and write responses before RFC 0005.                                                                                                        | Only actor hashes stored; responses strip them, with a test; enforcement (phase 2) requires RFC 0005 phase 1 (§6.2, §6.6, §12, T10).                                                                                                                                                                                                                                                    |
| 13  | system-design-architect (7)                                                                                     | Phase DoDs inconsistent (audit lines, contributors display, APR-SEC-03 before RFC 0005, RFC 0005 migration loses fields).                                                                        | Phases rewritten; "Written by" column added; APR-SEC-03 in phase 2 after RFC 0005; RFC 0005 must carry `contributors`, gaps read as unknown (§12, §13).                                                                                                                                                                                                                                 |
| 14  | system-design-architect (6)                                                                                     | Pre-rule and directly written revisions indistinguishable; success metric contradicts §6.7.                                                                                                      | `baseline` stored when the rule is turned on; gauge `reason` label; §3 target is `reason="unapproved"` = 0 (§6.1, §6.7).                                                                                                                                                                                                                                                                |
| 15  | system-design-architect (4)                                                                                     | Authors and the list can't see approval state; only `publish-preview` returns it.                                                                                                                | `approval` block also on the draft reads (registry today, RFC 0005 draft routes), same function as publish (§6.6).                                                                                                                                                                                                                                                                      |
| 16  | system-design-architect (8)                                                                                     | `etag` vs `policyEtag`; `POST policy` doesn't fit RFC 0004's one-action route table; which writes add contributors is unclear.                                                                   | `policyEtag` throughout; new route class `FullSetAndAppSettings` pinned by the route-table test; content-changing writes defined (§6.1, §6.2, §6.4).                                                                                                                                                                                                                                    |
| 17  | system-design-architect (9)                                                                                     | Storage unbounded (approvals, login length); envelope budget not counted; the cap is a cheap lockout.                                                                                            | Approvals removed; ≤ 16 contributors, logins ≤ 64 characters; envelope budget test; discard allowed at the cap, `warn` logged (§6.2, T12, T13).                                                                                                                                                                                                                                         |
| 18  | system-design-architect (10)                                                                                    | Add samples could publish another user's matching draft as part of a bulk confirmation.                                                                                                          | Under `required`, Add samples never publishes; it only saves drafts it created (§6.4).                                                                                                                                                                                                                                                                                                  |
| 19  | system-design-architect (11)                                                                                    | `ConfirmModal` for a diff, unfocusable tooltip badges, long logins in badges, inconsistent copy, settings gating, checkbox state, `409`.                                                         | RFC 0004's review `Modal`; state-word badges with visible text and `Toggletip`; one copy string per state; gating on capabilities; checkbox disabled while Off; `409` copy (§8).                                                                                                                                                                                                        |
| 20  | system-design-architect (12)                                                                                    | Gauge evaluation and cross-replica aggregation undefined; no policy metric; log shipping assumed; missing tests.                                                                                 | Recomputed on each load, `max by (namespace)`; policy gauge; README states log shipping; tests added (§6.7, §9).                                                                                                                                                                                                                                                                        |
| 21  | security-architect (L1)                                                                                         | Digest omits name and namespace; canonical encoding unnamed.                                                                                                                                     | Both added; RFC 8785 JCS (§6.3).                                                                                                                                                                                                                                                                                                                                                        |
| 22  | security-architect (L2)                                                                                         | Stored approvals never expire.                                                                                                                                                                   | Moot: no stored approvals (row 4).                                                                                                                                                                                                                                                                                                                                                      |
| 23  | security-architect (L3)                                                                                         | Per-approver authorization calls would run under the global write lock.                                                                                                                          | Moot: no third-party checks; the rule uses data read inside the write (§6.4).                                                                                                                                                                                                                                                                                                           |
| 24  | Claude (fresh-eyes check)                                                                                       | Revision 1 let service accounts publish without an approval when they weren't contributors, contradicting `serviceAccountApprovers`.                                                             | Service-account publishers are eligible only with `serviceAccountApprovers: true` (§6.1, §6.4).                                                                                                                                                                                                                                                                                         |
| 25  | Codex (4996127141, 4996128064)                                                                                  | Security: a registry-wide `writerVersion` doesn't prove every replica is upgraded, and phase-1 replicas record but don't enforce, so requests reaching them can self-publish after enabling.     | Phase 1 ships the refusal half: any build that sees the rule (policy, marker or `requiresCapability`) but can't enforce it refuses publish/restore with `503 approval_rule_needs_upgrade`; pre-phase-1 builds can't read data, so enabling also needs `writerVersion` plus the administrator's fleet confirmation, and anything they publish is flagged Not approved (§6.1, §6.7, §12). |
| 26  | Codex (4996127139, 4996128055)                                                                                  | Security: before the first approved publish (or after deleting every evidence-carrying entry) nothing records that the rule was on, so losing `registryPolicy` turns it off silently.            | Activation marker written when enabling: registry-level `ruleMarker`, `approvalRule` on every entry and draft; inference also reads them; only `POST policy` off removes them (§6.1).                                                                                                                                                                                                   |
| 27  | Codex (4996127145, 4996128069)                                                                                  | Security: swapping a current revision's bytes under intact evidence passes the load check and reconciles against a legitimate audit line.                                                        | Load-time check recomputes `candidateSha256` and `contentDigest` from stored bytes (`evidence_mismatch`); reconciliation joins name, revision and the recomputed digest (§6.7).                                                                                                                                                                                                         |
| 28  | Codex (4996128078)                                                                                              | Re-enabling after break glass moves the baseline and grandfathers revisions published while off or written directly.                                                                             | Baseline written on first enable only; evidence `policy: "off"` takes precedence over the baseline (§6.1, §6.7).                                                                                                                                                                                                                                                                        |
| 29  | Copilot (4996217082) + Codex (4996146170)                                                                       | Security: revision-number baselines grandfather content rewritten in place or recreated after deletion.                                                                                          | Baseline binds revision, SHA-256 and entry generation, is copied to the witness and activation audit line, never recaptured (§6.1, §6.7, T16).                                                                                                                                                                                                                                          |
| 30  | Copilot (4996217099)                                                                                            | Security: losing `registryPolicy` right after enabling (empty registry, provisioning) has no independent witness.                                                                                | Encrypted witness in `secureJsonData` holds the authoritative state; `jsonData` markers stay as second line; phase 0 checks provisioning keeps it (§6.1a).                                                                                                                                                                                                                              |
| 31  | Copilot (4996217116)                                                                                            | Security: a stale whole-settings save from another replica reverts an enabled policy to `off` with no `policy-change`.                                                                           | Witness isn't carried by `jsonData` writes; mismatching `policyEtag` enforces the witness and logs `error` (§6.1a, T14).                                                                                                                                                                                                                                                                |
| 32  | Copilot (4996217144)                                                                                            | Policy writes must share the registry's locked load-modify-save path.                                                                                                                            | Specified, with an interleaving test (§6.1).                                                                                                                                                                                                                                                                                                                                            |
| 33  | Copilot (4996217154)                                                                                            | Security: mixed-version replicas can self-publish; legacy saves strip evidence from every entry.                                                                                                 | Revision 3's refusal half and fleet confirmation (row 25), now also reading the witness; whole-registry evidence loss fails closed (§6.1).                                                                                                                                                                                                                                              |
| 34  | Copilot (4996217177)                                                                                            | Security: "Load into editor" provenance comes from the client.                                                                                                                                   | Server-side `draft-from-revision` plus byte matching on every draft write (§6.2, T15).                                                                                                                                                                                                                                                                                                  |
| 35  | Copilot (4996217193)                                                                                            | Security: a service account can publish an automation-written draft with `automationAck` when `serviceAccountApprovers` is on.                                                                   | Automation-written content always needs a user publisher (`automation_needs_user_publisher`) (§6.4).                                                                                                                                                                                                                                                                                    |
| 36  | Copilot (4996217217)                                                                                            | Security: history bytes and their colocated `candidateSha256` can be rewritten together, then restored.                                                                                          | Restore verifies against the witness's `approved` list, not `jsonData` evidence (§6.1a, §6.4, T7b).                                                                                                                                                                                                                                                                                     |
| 37  | Copilot (4996217238)                                                                                            | Security: restore skips the service-account eligibility gate.                                                                                                                                    | Restore applies it; automation-written revisions need a user (§6.4).                                                                                                                                                                                                                                                                                                                    |
| 38  | Copilot (4996217258)                                                                                            | Security: current-revision bytes swapped under intact evidence.                                                                                                                                  | Already fixed in revision 3 (row 27); evidence must also be confirmed by the witness (§6.7).                                                                                                                                                                                                                                                                                            |
| 39  | Copilot (4996217293)                                                                                            | Actor hashes in org-readable `jsonData` are returned by Grafana's settings API regardless of the app's scrubber.                                                                                 | Published evidence and `changedBy` carry logins only; hashes live only in drafts (encrypted after RFC 0005) and the witness; test scans settings and every route (§6.5, §6.6).                                                                                                                                                                                                          |
| 40  | Copilot (4996217304)                                                                                            | Re-enabling resets the baseline and hides break-glass publishes.                                                                                                                                 | Already fixed in revision 3 (row 28).                                                                                                                                                                                                                                                                                                                                                   |
| 41  | Copilot (4996217316)                                                                                            | Detection runs only on writes; replicas hold stale gauge values.                                                                                                                                 | 60 s refresh per process independent of traffic, freshness and failure metrics, two-minute detection bound (§6.7).                                                                                                                                                                                                                                                                      |
| 42  | Copilot (4996217331)                                                                                            | Security: RFC 0005 phase 1 can leave capacity-blocked orgs with drafts in `jsonData`.                                                                                                            | `required` and draft publishes refused with `drafts_not_private` until the org's migration completes (§6.2, §12, T17).                                                                                                                                                                                                                                                                  |
| 43  | Copilot (4996217362)                                                                                            | Evidence would take about 2.6 MiB at 200 manifests with history, over budget.                                                                                                                    | Compact history evidence (~200 bytes); measured budget test; capacity stated lower if still over (§6.5).                                                                                                                                                                                                                                                                                |
| 44  | Copilot (PR comment on 22d9cec, #1)                                                                             | Security: replaying an older genuinely approved snapshot reinstates an expired revision; reconciliation only finds a matching event.                                                             | Monotonic `head` per manifest in the witness; current must equal it, else `stale_replay`; reconciliation checks the latest event (§6.1a, §6.7, T18).                                                                                                                                                                                                                                    |
| 45  | Copilot (PR comment on 22d9cec, #2)                                                                             | Security: approver, contributors or `automationAck` can be rewritten while bytes stay genuine.                                                                                                   | `evidenceSha256` over the whole public block in the witness (§6.1a, §6.7, T19).                                                                                                                                                                                                                                                                                                         |
| 46  | Copilot (PR comment on 22d9cec, #3)                                                                             | Truncated stored logins vs full-length comparison lets a long re-created login through.                                                                                                          | Contributors store hashes of the full normalised login and email; the deny-only check compares those (§6.2, §6.4, T20).                                                                                                                                                                                                                                                                 |
| 47  | Codex (4996251262)                                                                                              | Compacted history loses automation provenance, so the restore gate can't tell automation-written revisions.                                                                                      | Witness `approved` entries carry `automation` (missing means `true`); restore uses it (§6.1a, §6.4).                                                                                                                                                                                                                                                                                    |
| 48  | Codex (4996251269)                                                                                              | Security: provisioning `off` contradicts the witness's authority.                                                                                                                                | Provisioning can only tighten: it bootstraps `required` when no witness exists; `off` or any differing value is stale; only `POST policy` turns it off (§6.1).                                                                                                                                                                                                                          |
| 49  | Copilot (4996313868, review of 22d9cec)                                                                         | Security: provisioned enable bypasses the activation path and mixed-version gate.                                                                                                                | Provisioned bootstrap runs the same initialization in the locked path; outdated writers raise `error` and `required_writers_outdated` while enforcement starts (§6.1).                                                                                                                                                                                                                  |
| 50  | Copilot (4996313882)                                                                                            | Security: pre-phase-1 writes erase evidence and markers registry-wide.                                                                                                                           | Witness untouched by those writes; rollback and classification read it; next phase-1+ write repairs public evidence (`evidence-repaired`); permanent loss limits documented (§6.1).                                                                                                                                                                                                     |
| 51  | Copilot (4996313897)                                                                                            | Security: raw-byte hashes break when Grafana re-serializes `jsonData` or RFC 0005 moves drafts.                                                                                                  | Every manifest hash is SHA-256 of the JCS encoding of the parsed manifest; round-trip test (§6.3).                                                                                                                                                                                                                                                                                      |
| 52  | Copilot (4996313969)                                                                                            | `requiresCapability` blocks phase-1 publishing after an authorized disable.                                                                                                                      | Disable removes it with the markers and witness state; test (§6.1).                                                                                                                                                                                                                                                                                                                     |
| 53  | Copilot (4996313986)                                                                                            | The 17th-contributor refusal changes behaviour while the rule is off.                                                                                                                            | Off: save succeeds and the draft gains sticky `unknown`; required: refused (§6.2).                                                                                                                                                                                                                                                                                                      |
| 54  | Copilot (4996314002)                                                                                            | `contributors_unknown` copy suggests another publisher can clear it.                                                                                                                             | New copy explains discard-and-recreate; UI never suggests another publisher (§6.2).                                                                                                                                                                                                                                                                                                     |
| 55  | Copilot (4996314030)                                                                                            | `rule_off` precedence misclassifies pre-enable publishes recorded as `off` in phase 1.                                                                                                           | Byte-bound baseline checked first, `rule_off` only for revisions newer than it (§6.7).                                                                                                                                                                                                                                                                                                  |
| 56  | Copilot (4996313957)                                                                                            | Evidence would push a representative registry over 4 MiB.                                                                                                                                        | Already compacted in revision 4 (row 43); the measured budget test decides the stated capacity under the rule.                                                                                                                                                                                                                                                                          |
| 57  | Copilot (4996313822, 4996313847, 4996313916, 4996313935, 4996314012)                                            | Review of 22d9cec repeating findings fixed later.                                                                                                                                                | Already fixed: rows 35, 29, 44, 45 and 39 respectively; forged `policy: "off"` evidence can't claim approval because approval needs a witness entry (row 45).                                                                                                                                                                                                                           |
| 58  | Codex (4996335430)                                                                                              | Security: publishes rewrite the same witness that holds the policy, so a stale publish on another replica can restore `off`.                                                                     | Policy state moved to its own secure key written only by `POST policy` and the provisioning bootstrap; publishes never send it; witness lost updates fail closed (false `stale_replay`, fewer rollbacks) until REG-FR-10 (§6.1a).                                                                                                                                                       |
| 59  | Codex (4996335434)                                                                                              | Writing back the first-enable snapshot after a later publish is grandfathered by the baseline before `stale_replay` is checked.                                                                  | `head` is checked first; baseline only when no newer `head` exists (§6.7).                                                                                                                                                                                                                                                                                                              |
| 60  | Codex (4996335438)                                                                                              | The witness can't rebuild stripped public evidence (logins, `automationAck`).                                                                                                                    | Witness entries keep `publicEvidence`, a copy of the public block; repair is byte-identical and tested; budget revised (§6.1a).                                                                                                                                                                                                                                                         |
| 61  | Copilot (PR comment on 1d2bc19)                                                                                 | Acceptance cases for automation-authored historical restore, provisioned bootstrap and provisioned downgrade.                                                                                    | Added to §9 and APR-FR-01/05.                                                                                                                                                                                                                                                                                                                                                           |
| 62  | Codex (4996347962)                                                                                              | Security: a cross-replica lost update can regress the witness `head` to an older approved state, which then classifies as approved.                                                              | Superseded by revision 8: enforcement only on the CAS store, where `head` moves in the same conditional write as the entry (S1, S3).                                                                                                                                                                                                                                                    |
| 63  | Copilot (4996415162)                                                                                            | Security: `serviceAccountApprovers` wasn't in the authoritative witness.                                                                                                                         | Part of the server-owned policy resource; missing reads as `false` (§6.1).                                                                                                                                                                                                                                                                                                              |
| 64  | Copilot (4996415313)                                                                                            | Security: restore trusted document `history[0]` and `publishedAt`.                                                                                                                               | Restore uses the predecessor and replacement time recorded with the server-owned `head` (§6.4).                                                                                                                                                                                                                                                                                         |
| 65  | Copilot (4996415186)                                                                                            | Security: automation provenance lost through inheritance and restore.                                                                                                                            | Server-owned history keeps kinds and the automation flag; inheritance and restore use them; missing reads as automation (§6.2, §6.4).                                                                                                                                                                                                                                                   |
| 66  | Copilot (4996415256)                                                                                            | Security: approval entries and inheritance not bound to generation and bytes.                                                                                                                    | History keyed by generation; inheritance and restore require generation and manifest hash to match (S4, §6.2, §6.4).                                                                                                                                                                                                                                                                    |
| 67  | Copilot (4996415422)                                                                                            | Inherited provenance lacked login/email hashes for the deny-only check.                                                                                                                          | Server-owned history keeps keyed `loginHash`/`emailHash`; inheritance copies them (§6.2).                                                                                                                                                                                                                                                                                               |
| 68  | Copilot (4996415277)                                                                                            | Unsalted login/email hashes in org-readable drafts allow offline guessing.                                                                                                                       | Recording starts only after RFC 0005 makes drafts private; hashes are keyed with a per-org secret (§6.2, §12).                                                                                                                                                                                                                                                                          |
| 69  | Copilot (4996415353)                                                                                            | Security: classification accepted public `off` evidence and missed deletion tombstones.                                                                                                          | Classification only from server-owned evidence; `head` incl. tombstones checked first (§6.7).                                                                                                                                                                                                                                                                                           |
| 70  | Copilot (4996415448)                                                                                            | Absent emails hash equal and block distinct users.                                                                                                                                               | Absent or empty values are never recorded or compared (§6.2).                                                                                                                                                                                                                                                                                                                           |
| 71  | Copilot (4996415204)                                                                                            | Security: witness mutations not fenced across replicas.                                                                                                                                          | Superseded: enforcement only with conditional writes (S1).                                                                                                                                                                                                                                                                                                                              |
| 72  | Copilot (4996415477)                                                                                            | Restore copied an unauthenticated historical approver.                                                                                                                                           | Copied from server-owned history only (§6.4).                                                                                                                                                                                                                                                                                                                                           |
| 73  | Copilot (4996415335)                                                                                            | The timer had no way to read a fresh decrypted witness.                                                                                                                                          | No witness; on the CAS store the timer reads with the app's service account (§6.7).                                                                                                                                                                                                                                                                                                     |
| 74  | Copilot (4996415490)                                                                                            | Badges had no trusted classification source.                                                                                                                                                     | Authorized read route returns backend classifications (S5, §6.6).                                                                                                                                                                                                                                                                                                                       |
| 75  | Copilot (4996415390)                                                                                            | `required_inferred` reported when the enforced state is `off`.                                                                                                                                   | Gauge reports the enforced state only (§6.7).                                                                                                                                                                                                                                                                                                                                           |
| 76  | Copilot (4996415232)                                                                                            | Security: witness freshness in a request context can't be proven.                                                                                                                                | Superseded: no witness; the CAS store's conditional reads and writes (S1).                                                                                                                                                                                                                                                                                                              |
| 77  | Copilot (4996415129)                                                                                            | Provisioning honoured `off`.                                                                                                                                                                     | Fixed in revision 6 (row 48); revision 8 keeps tighten-only under the store's provisioning contract (§6.1).                                                                                                                                                                                                                                                                             |
| 78  | Copilot (4996415372)                                                                                            | The success query watched only `unapproved`.                                                                                                                                                     | Matches `unapproved`, `evidence_mismatch` and `stale_replay` (§3).                                                                                                                                                                                                                                                                                                                      |
| 79  | Copilot (4996415508)                                                                                            | APR-FR-06 still used a numeric baseline boundary.                                                                                                                                                | Exact revision, manifest hash and generation match (approvals.md).                                                                                                                                                                                                                                                                                                                      |
| 80  | Claude (decision)                                                                                               | Seven review rounds (rows 25–79) kept finding interleavings in enforcement on the plugin-settings store, which has no conditional write and whose every field settings administrators can write. | **Re-scoped** in revision 8: attribution ships in phase 1; enforcement only on the REG-FR-10 store meeting S1–S6; `required` refused with `store_required` until then (§1, §6.1, alternative 7, Q7).                                                                                                                                                                                    |
| 81  | Codex (4996438789)                                                                                              | Security: per-resource conditional writes still let a publish evaluated under an obsolete policy commit after another server enabled the rule (write skew).                                      | New store requirement S6: the publish commit validates the policy version atomically (transaction or single serialization point); two-backend interleaving test (§6.1).                                                                                                                                                                                                                 |
| 82  | Copilot (4996506399, review of 58b5eb3)                                                                         | Security: content matching several revisions with different authors; picking one could omit an author.                                                                                           | Inherit the union of all matches' publishers and contributors, and `"unknown"` if any match is incomplete (§6.2).                                                                                                                                                                                                                                                                       |
| 83  | Copilot (4996506414, review of 58b5eb3)                                                                         | Unbounded deletion tombstones could exhaust capacity.                                                                                                                                            | S4 adds a global budget with capacity refusal instead of reclaiming tombstones (§6.1).                                                                                                                                                                                                                                                                                                  |
| 84  | Copilot (4996506280, 4996506300, 4996506318, 4996506343, 4996506366, 4996506383, 4996506438, review of 58b5eb3) | Witness bootstrap, fencing, freshness, head advancement and regression, witness-hash inheritance and secure-value budget.                                                                        | Superseded by revision 8's re-scope (row 80): no witness; the CAS store provides S1–S6 (fencing is S6, row 81). Inheritance already requires generation and manifest hash to match (row 66); evidence budget is measured against the CAS store (APR-NFR-01).                                                                                                                            |
| 85  | Copilot (PR comment on 6c7140f, #1)                                                                             | Security: HMAC key loss or rotation would let a re-created author slip past the deny-only check.                                                                                                 | Key lifecycle defined: server-owned key, key IDs on every hash, rotation keeps old keys for comparison, a missing key makes affected records `"unknown"` (fail closed, `identity_key_missing`) (§6.2).                                                                                                                                                                                  |
| 86  | Codex (4996516589)                                                                                              | Security: restore didn't require the predecessor to have been approved, so an author could restore their own off-policy publish.                                                                 | Fifth restore condition: predecessor evidence must be `policy: "required"`, `satisfied: true`; test added (§6.4).                                                                                                                                                                                                                                                                       |
| 87  | Copilot (PR comment on 6c7140f, #3)                                                                             | Capacity refusal didn't say which mutations stop when the budget is reached.                                                                                                                     | Per-entry history is a bounded ring that never grows the total; only creations and recreations count against the global budget and are refused at it; other mutations keep working (S4).                                                                                                                                                                                                |
| 88  | Copilot (PR comment on 6c7140f, #2)                                                                             | The ~200-byte history estimate didn't fit the schema.                                                                                                                                            | Compact history drops contributor logins (≈260 bytes worst case); the budget test measures the worst-case serialized whole object, with RFC 0005 data, against the real limit (§6.5).                                                                                                                                                                                                   |
| 89  | Copilot (4996598386)                                                                                            | A missing policy resource wasn't distinguished from first initialization.                                                                                                                        | Missing policy is `off` only when no approval history, `head` or required evidence exists; otherwise `required` is enforced and logged (§6.1).                                                                                                                                                                                                                                          |
| 90  | Copilot (4996598363)                                                                                            | Security: phase-1 data imported into the store could carry forged contributors.                                                                                                                  | S8: imported contributors become sticky `"unknown"`, imported evidence attribution-only; forged-migration test (§6.1).                                                                                                                                                                                                                                                                  |
| 91  | Copilot (4996598436)                                                                                            | Security: an older backend started after enabling could self-publish.                                                                                                                            | S7: every write is gated on enforcement capability, not only enabling; late-start test (§6.1).                                                                                                                                                                                                                                                                                          |
| 92  | Copilot (4996598410)                                                                                            | Enabling could capture a stale baseline if an `off` publish committed in between.                                                                                                                | S6 also serializes the enable's baseline capture with entry writes (§6.1).                                                                                                                                                                                                                                                                                                              |
| 93  | Copilot (4996598457)                                                                                            | Phase-1 inheritance had no confidential, generation-bound data source.                                                                                                                           | Inheritance and `draft-from-revision` move to phase 2; phase 1 records the saver only, never trusted for enforcement (§6.2, §12).                                                                                                                                                                                                                                                       |
| 94  | Copilot (4996598333)                                                                                            | 16 contributors allowed vs 5 stored on the current revision.                                                                                                                                     | Five is a display cap with `contributorCount`; the full set stays in server-owned history and the audit line (§6.5).                                                                                                                                                                                                                                                                    |
| 95  | Copilot (4996598528)                                                                                            | "Approved by" shown for attribution-only and off-policy publishes.                                                                                                                               | "Published by" from phase 1; "Approved by" only for evidence that satisfies the rule (§8).                                                                                                                                                                                                                                                                                              |
| 96  | Copilot (4996598552)                                                                                            | The review log lost its header and rows 1–61 in revision 8.                                                                                                                                      | Restored from 58b5eb3 (a shell redirect truncated the file during the revision-8 rewrite).                                                                                                                                                                                                                                                                                              |
| 97  | Copilot (4996598476, 4996598504, review of 6c7140f)                                                             | Identity-key lifecycle; approved predecessor on restore.                                                                                                                                         | Already fixed in f7c992e (rows 85, 86).                                                                                                                                                                                                                                                                                                                                                 |
| 98  | Copilot (PR comment on f7c992e)                                                                                 | Security: once a revision is evicted from every bounded history, pasting its text back lets the original author publish it.                                                                      | Per-org authorship Bloom filter of (manifest hash, actor/login/email hash) pairs, never evicted; false positives only refuse more; bounded growth counted against S4; roll-over test (§6.2).                                                                                                                                                                                            |
| 99  | Copilot (4996673736, review of f7c992e)                                                                         | Security: a draft saved by another server after the preview could publish under the older preview (drafts stored separately in RFC 0007).                                                        | S9: the publish commit fences the draft version atomically with the entry (§6.1).                                                                                                                                                                                                                                                                                                       |
| 100 | Copilot (4996673748)                                                                                            | Classification route covered only the current revision, but History shows badges too.                                                                                                            | S5 extended to retained revisions with history-specific rules (§6.1).                                                                                                                                                                                                                                                                                                                   |
| 101 | Copilot (4996673810)                                                                                            | A two-entry approved-only ring can't attribute or restore all ten History rows, including off-policy ones.                                                                                       | S10: provenance retained for every selectable revision; ring ≥ document history; budgeted (§6.1).                                                                                                                                                                                                                                                                                       |
| 102 | Codex (4996622211)                                                                                              | Security: automation provenance lost after eviction.                                                                                                                                             | `(manifestHash, "automation")` marker in the never-evicted filter (§6.2).                                                                                                                                                                                                                                                                                                               |
| 103 | Codex (4996622214)                                                                                              | Filter growth contradicted S4's promise that edits keep working at capacity.                                                                                                                     | Filters get their own ceiling; at it, publish under `required` fails closed (`authorship_index_full`) while drafts keep working (§6.2).                                                                                                                                                                                                                                                 |
| 104 | Copilot (4996673835)                                                                                            | Phase-1 definition of done didn't list its partial requirements accurately.                                                                                                                      | Phase-1 parts listed per requirement (§12).                                                                                                                                                                                                                                                                                                                                             |
| 105 | Copilot (4996673775, 4996673789, review of f7c992e)                                                             | Phase-1 inheritance without a data source; laundering after eviction.                                                                                                                            | Already fixed: inheritance moved to phase 2 in f5b605b (row 93); never-evicted authorship filter in d5f11a9 (row 98).                                                                                                                                                                                                                                                                   |
| 106 | Codex (4996687446), Copilot (PR comment on 060fe03, #6)                                                         | False positives compound across the Bloom-filter chain until publishing is effectively unavailable.                                                                                              | Replaced by an exact keyed index, one record per manifest hash (S11, §6.2).                                                                                                                                                                                                                                                                                                             |
| 107 | Copilot (PR comment on 060fe03, #2)                                                                             | Security: at the filter ceiling, edits and discards went unrecorded, so raising the ceiling couldn't recover.                                                                                    | At the index ceiling every operation that would add a pair is refused (any policy); discards, deletes and reads keep working; nothing is recorded partially (§6.2).                                                                                                                                                                                                                     |
| 108 | Copilot (PR comment on 060fe03, #3)                                                                             | Security: index checks and updates weren't fenced with draft and publish commits.                                                                                                                | Index record read and updated in the same transaction or precondition as the commit (S9, S11); two-backend race test (§6.2).                                                                                                                                                                                                                                                            |
| 109 | Copilot (PR comment on 060fe03, #4)                                                                             | Security: migration didn't seed the index, so imported content escaped after rollover.                                                                                                           | Imported hashes get `unknownProvenance` records plus phase-1 contributor deny entries; publishing such content needs `legacyContentAck` (§6.2, S8).                                                                                                                                                                                                                                     |
| 110 | Copilot (PR comment on 060fe03, #5)                                                                             | Security: key loss for evicted authors escaped the fail-closed check.                                                                                                                            | Every index entry carries its key ID; lookups compute under all key IDs in the record and refuse with `identity_key_missing` if any is unavailable (§6.2).                                                                                                                                                                                                                              |
| 111 | Copilot (PR comment on 060fe03, #1)                                                                             | Security: enabling on an empty org and then losing the policy fell back to `off`.                                                                                                                | S12 activation record written atomically with the enable; a missing policy with the record present enforces `required` (§6.1).                                                                                                                                                                                                                                                          |
| 112 | Copilot (PR comment on 060fe03, #7)                                                                             | Phase-2 gate still said S1–S6.                                                                                                                                                                   | All gates say S1–S12 and name RFC 0007 (#73) (§6.8, §7, §12, §13).                                                                                                                                                                                                                                                                                                                      |
| 113 | Copilot (4996758287, review of d5f11a9)                                                                         | Security: S2 didn't stop direct user writes to the live manifest bytes or current-revision selection.                                                                                            | S2 extended to publication fields; direct writes rejected at the storage boundary even with approval fields untouched (§6.1).                                                                                                                                                                                                                                                           |
| 114 | Copilot (4996758304)                                                                                            | Security: an unreadable policy was treated like an absent one.                                                                                                                                   | Read or decode failures enforce `required` and refuse publishes with `policy_unavailable`; only a successful absent read can mean first initialization (S12 still applies) (§6.1).                                                                                                                                                                                                      |
| 115 | Copilot (4996758363)                                                                                            | Security: pasting evicted content, then editing it, dropped the original authors.                                                                                                                | Index hits on any draft write add the record's identities to the draft's contributors, sticky across edits (§6.2).                                                                                                                                                                                                                                                                      |
| 116 | Copilot (4996758325)                                                                                            | Security: off-policy publishes with unknown contributors left no permanent marker.                                                                                                               | Any publish of a draft with `"unknown"` sets `unknownProvenance` in the index (imports were seeded in row 109) (§6.2).                                                                                                                                                                                                                                                                  |
| 117 | Copilot (4996758427)                                                                                            | The compact history block dropped writer logins, losing "Written by".                                                                                                                            | Compact block keeps up to 5 writer logins (~600 bytes), budgeted (§6.5).                                                                                                                                                                                                                                                                                                                |
| 118 | Copilot (4996758444)                                                                                            | Phase split of tests and requirements.                                                                                                                                                           | Inheritance and index tests moved to phase 2 in §9; phase-1 parts listed per requirement since row 104.                                                                                                                                                                                                                                                                                 |
| 119 | Copilot (4996758340, 4996758388, 4996758409, 4996758470, review of d5f11a9)                                     | Non-atomic filter updates; compounding false positives; filter-only key IDs; stale S1–S6 gate.                                                                                                   | Already fixed in ce2b582: exact index updated in the same commit (rows 106, 108), key IDs on every index entry (row 110), gates S1–S12 (row 112).                                                                                                                                                                                                                                       |
| 120 | Copilot (PR comment on ce2b582/3ef4a13, #1)                                                                     | Security: content written and evicted before migration has no index record, so its author could publish it after someone re-enters it.                                                           | Guarantee scoped to content recorded since `coverageSince` (stored with S12, shown in the README); residual risk T15 documented; test added (§6.2, §7).                                                                                                                                                                                                                                 |
| 121 | Copilot (same comment, #2)                                                                                      | Missing-key refusal code inconsistent (`contributors_unknown` vs `identity_key_missing`).                                                                                                        | Always `identity_key_missing`, checked before `contributors_unknown` (§6.2).                                                                                                                                                                                                                                                                                                            |
