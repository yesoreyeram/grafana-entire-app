# RFC 0006: Two-person publish rule — only a publisher who didn't write a draft can make it live

| Field          | Value                                                                                                                                                                                       |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 21): attribution only; enforcement deferred to a follow-up RFC after RFC 0007                                                                                               |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                           |
| Created        | 2026-12-21                                                                                                                                                                                  |
| Area           | security, registry, audit, ui                                                                                                                                                               |
| Requirements   | [approvals.md](../requirements/approvals.md) `APR-FR-02`, `APR-FR-03`, `APR-FR-06`, `APR-FR-07`, `APR-SEC-01`, `APR-SEC-03`, `APR-UI-01`, `APR-NFR-01`, all `Proposed (RFC 0006)`           |
| Related        | REG-FR-02, REG-FR-04, REG-FR-05, REG-FR-07, REG-FR-10, REG-FR-11, AUD-FR-01, AUD-FR-04, AUD-NFR-01, SEC-FR-09; RFC 0004 (#69) §6.2, §6.3, §6.7, decision 9; RFC 0005 (#71) §6.1, §6.4, §6.7 |
| Backlog item   | `RFC backlog` epic (#70): "Two-person publish rule (approver ≠ author)"                                                                                                                     |
| Decision owner | Repository owner                                                                                                                                                                            |

## 1. Summary

> **Revision 18 scope.** This RFC now proposes **attribution only** (§6.1): who wrote and who
> published each manifest revision, recorded by stable identity. A two-person approval rule is the
> motivation and the target of a **follow-up RFC** after RFC 0007 (#73); its design is kept in
> Appendix A and nothing in that appendix is proposed here. The title names that eventual goal.

Publishing a manifest decides which hosts and databases every connection that follows it calls, with
that connection's credentials, from dashboards and alert rules alike. Today one person decides it
alone: whoever can write the registry can save a draft and publish it a second later
(`pkg/registry/service.go`, `Publish`). RFC 0004 (#69) keeps that true: its **Manifest publisher** role
includes authoring. Organisations under change control (SOX, ISO 27001 A.8.32, SOC 2 CC8.1) expect
**four eyes** on production configuration: the person who wrote a change is not the only person who
released it.

**What this RFC proposes (phase 1, after RFC 0004 phase 1 and RFC 0005 phase 1).** Every draft
records who wrote it, every revision records who wrote and who published it, History shows both, and
audit lines carry them. Identities are recorded by stable user ID, never by login, and unknown
authorship is recorded as unknown, with a reason. It's evidence for reviewers and auditors, and the
data a later rule will need. It makes **no enforcement claim** and changes no decision: there is no
approval policy, no policy route and no publish refusal in this RFC (revision 19, row 125).

**What it doesn't propose (future only).** A per-org rule under which only a publisher who did not
write a draft may publish it. Revisions 3–7 tried to enforce it on the app's plugin settings, which
have no conditional write, and revisions 8–17 on RFC 0007's compare-and-swap store; each round found
new interleavings (review log rows 25–121). That design is kept, non-normative, in Appendix A for a
follow-up RFC after RFC 0007 (#73).

**Trust boundary (phase 1).** The attribution described here sits in the plugin settings, which
settings administrators (`plugins:write`) can rewrite. It is labelled "Recorded by the app" and
nothing reads it to allow or refuse anything. Administrators with direct database or storage access
remain outside every boundary, as for every Grafana resource.

## 2. Glossary

- **Actor** — the stable identity of a caller: the immutable user or service-account UID in the
  verified Grafana ID token (`sub`) with its org namespace, as RFC 0004 §6.3 obtains it (phase 0 gate).
  Never the login, email or display name.
- **Actor hash** — `ah1:` + the first 32 hex characters of SHA-256 over
  `"entire-actor:v1:" + namespace + ":" + actor`. Stored only in confidential places (drafts once
  private, §6.2; the revision provenance record, §6.4); never in an org-readable document or a
  response.
- **Contributor** — an actor who made a content-changing draft write (§6.2) to the current draft.
- **Unknown contributors** — a draft whose full contributor set can't be established: the sticky
  `contributorsState: "unknown"` with a reason, stored **next to** whichever contributors are known
  (possibly none), and carried onto the published revision as `writersState: "unknown"` (§6.2, §6.5).
- **Publication ID** — a random 128-bit ID created by each publish or restore and written, in the same
  settings save, to the revision's public attribution block and its confidential provenance record, so
  the two can only be paired when they come from the same publication (§6.4).
- **Manifest hash** — SHA-256 of the RFC 8785 (JCS) encoding of the parsed manifest JSON, never of
  stored text (storage may re-serialize).
- **CAS store**, **server-owned field**, **eligible publisher** — terms of the future enforcement
  design, defined in Appendix A; not used by anything this RFC proposes.

## 3. Motivation

1. **Single-person release of server-side egress.** A manifest is code the Grafana server runs; its
   hosts, paths, SQL and auth placement decide where connection credentials go (SEC-FR-01). One compromised or careless account with publish rights can repoint every connection that
   follows a manifest; REG-FR-04's breaking-change confirmation is confirmed by the person who made the
   change.
2. **RFC 0004 made it possible and deferred it** (its §4 non-goal and decision 9; `RFC backlog` #70).
3. **Today's attribution can't support four eyes.** `Draft.UpdatedBy` and `Revision.PublishedBy` hold
   the **login** (`pkg/app/app.go`, `write` passes `user.Login`; `pkg/registry/registry.go`); only the
   last editor is kept, and users can rename their own login.
4. **Auditors ask "who approved this?"** Nothing records who wrote what was published.

**Expected value.** Who: organisations under change control and their auditors. How: every revision
says who wrote it and who published it, by stable identity, and says so honestly when it can't tell.
How we'd know: History and publish audit lines name writers and publishers for every revision
published after phase 1, and a revision whose writers aren't known shows why. Making it impossible to
publish one's own change is the follow-up RFC's goal (Appendix A), not this one's.

## 4. Goals and non-goals

**Goals**

- G1. Each published revision records its writers and its publisher, and each publish is audited with
  them.
- G2. Identities are recorded as stable actor IDs from a verified token, never as logins; logins are
  display only.
- G3. Unknown authorship is recorded as an explicit unknown state with a reason, next to whichever
  writers are known (possibly none); attribution is never invented to fill the gap, and a `known` state
  never has an empty writer list.
- G4. No identity data, hashed or not, in an org-readable document or any response.
- G5. **No enforcement claim**: attribution is labelled as such and nothing reads it to allow or refuse
  an operation.

**Non-goals**

- Any approval rule, policy setting or publish refusal based on authorship: the follow-up RFC after RFC
  0007 (Appendix A).
- Stopping settings administrators from rewriting attribution, or administrators with direct storage
  access.
- A separate approve step, N-of-M approvals, approver groups or per-manifest approvers (alternative 1;
  per-manifest ownership is its own backlog item).

## 5. Use cases

1. **Attribution.** Ben publishes Ana's change to `billing-api`; History shows "Written by Ana ·
   Published by Ben", and the audit line names both by login and actor hash.
2. **Several writers.** Ana and Ben edit a draft and Cleo publishes it; History shows "Written by Ana,
   Ben · Published by Cleo".
3. **Unknown writers.** A draft saved before phase 1 is published; History shows "Written by: unknown
   (saved before attribution)". A publish while RFC 0005 still holds the org on capacity shows
   "Written by: unknown (drafts not recorded)".
4. **Renamed login.** Ana renames her login to `ana.k`; History keeps the logins as recorded and tells
   the reader that `ana` and `ana.k` are the same person (§6.4).
5. **Restore.** Ben publishes revision 6 again from History; the new revision is written by revision
   6's writers and published by Ben.

Use cases of the future approval rule (change control, the reviewer who edits, automation, emergency
rollback, break glass) are in Appendix A.

## 6. Proposal

### 6.1 Scope: attribution here, enforcement in a follow-up RFC (revision 18)

Revisions 8–17 specified enforcement (the `required` rule) on RFC 0007's compare-and-swap store, and
every review round still found new edge cases in that phase, which can't ship before RFC 0007 (#73) is
accepted and built anyway (review log rows 80–121). Revision 18 therefore narrows this RFC to what can
ship and be reviewed now: **attribution** — who wrote each draft and who wrote and published each
revision, recorded server-side by stable identity, shown in History and carried in audit lines — and
makes **no enforcement claim**. Enforcement moves to a follow-up RFC, written once RFC 0007 is accepted,
recorded in the `RFC backlog` epic (#70). Appendix A keeps the enforcement design and its store
requirements (S1–S12) as non-normative input for that RFC; nothing in it is proposed here, and its
open review threads carry over to the follow-up (row 122). Revision 19 removed what revision 18 left
behind outside the appendix — the approval-shaped evidence block, the policy refusals, the approval
classifications, the enforcement threats and the policy controls — so nothing outside Appendix A
describes enforcement as a phase-1 protection (row 125).

Sections 6.2–6.7 are the whole of what this RFC proposes.

### 6.2 Contributors (draft-side data)

Recorded on drafts once they are private (RFC 0005 phase 1), so no identity data, hashed or not, sits in
the org-readable `jsonData` (row 68). Three fields sit in the draft's record in RFC 0005's envelope
(row 136):

```json
"contributorsState": "known",
"unknownReason": null,
"contributors": [
  { "actorHash": "ah1:3c9e…", "login": "ana", "kind": "user", "at": "…" }
]
```

- **Representation (row 136).** `contributors` lists only the contributors that are known, in order of
  first write, and may be empty. `contributorsState` is `known` or `unknown`; `unknownReason` is `null`
  when `known` and one of the reasons below when `unknown`. `known` with an empty list, `unknown`
  without a reason, an unknown field value, or a record with any of the three fields missing (legacy
  drafts carry none) is read as `unknown`, reason `legacy`, with whatever valid entries the list
  holds. So unknown authorship is always representable — with no known writer at all, or next to
  known ones — and no writer is ever invented to make a state valid.
- **Content-changing draft writes** add the caller: `draft` (create and edit), each sample of Add
  samples, and RFC 0005's "Use this version" (below). Cleared only by a publish of that draft or a
  discard. Nothing in this RFC reads contributors to allow or refuse an operation.
- **Unknown is sticky (G3).** Once `unknown`, a draft stays `unknown` (with its first reason) until a
  publish of that draft or a discard clears it; later writes still add their callers to the known
  list. The draft read shows the known writers followed by "unknown" and the reason, for example
  "Written by: ana, unknown (not recorded)".
- **"Use this version" (RFC 0005 conflicts, row 133).** The draft's content is replaced by the side the
  user selects, so its provenance comes from that side: the stored draft's fields, or `unknown`
  (reason `legacy`) for a legacy conflict copy that carries none. The result is the union of the
  existing known contributors, the selected side's known contributors and the caller, under the
  overflow rule below; an unknown side or an unknown existing draft makes the state `unknown`. A test
  selects a legacy side over a known-authorship draft and expects `unknown` with the existing writers
  and the caller still listed.
- **Bounds and overflow (rows 128, 135).** At most 16 known contributors are stored. **Any** write
  whose distinct contributors would exceed 16 — a 17th distinct actor's save, or a "Use this version"
  union — succeeds, keeps the 16 earliest by first write, and makes the draft `unknown` with reason
  `overflow` (unless it was already `unknown`, which keeps its first reason). Tests: a 17th saver, and
  a union of 10 + 10 contributors. A stored `login` is bounded by its **serialized** size, not its
  length: the longest prefix of the NFC-normalised login, cut on a UTF-8 code-point boundary, whose
  JSON-escaped encoding is at most **128 bytes**, with a trailing `…` (counted in the 128) when cut.
  APR-NFR-01 measures the worst case with logins made of characters that escape to the most bytes.
- **No keyed login or email hashes in phase 1 (row 139).** Revisions 11–19 also stored HMAC hashes of
  the login and email under a per-org key in `secureJsonData`, for the future rule's deny-only check.
  Nothing in phase 1 reads them, and a server can't read back another server's key to agree on it: the
  app gets decrypted secure values only in a request's plugin context, and the settings HTTP read
  returns only `secureJsonFields`. Rather than specify a key-agreement protocol for data no phase-1
  feature uses, phase 1 records **no** keyed hashes and holds no identity key; the follow-up RFC defines
  them on RFC 0007's server-owned store (Appendix A.3). Identity in phase 1 is the actor hash alone.

How the future approval rule would use these fields (deny-only comparisons, refusals) is in Appendix
A.3; none of it is proposed here.

### 6.3 Content digest (schema `v: 1`)

Each publish and restore records one exact, versioned digest of what went live over what (row 126):

```text
contentDigest = "sha256:" + lowercase hex(SHA-256(JCS(input)))
input = {
  "v": 1,
  "namespace": <string, the org namespace from the verified token, e.g. "default" or "org-3">,
  "name": <string, the registry entry name>,
  "source": "draft" | "direct" | "revision:<n>",
  "candidateHash": <manifest hash of the bytes going live, "sha256:<64 lowercase hex>">,
  "currentRevision": <integer revision being replaced, or null when there is none>,
  "currentHash": <manifest hash of the revision being replaced, or null when there is none>
}
```

Every key is always present (`null`, never omitted); no other key is allowed; `source` is `draft` for a
publish of the stored draft's bytes, `direct` for a publish of bytes that aren't the stored draft's, and
`revision:<n>` for a restore of revision `n`. Manifest hashes are as in §2. There is **no
`generation`**: entries have no immutable generation before RFC 0007, and the future approval RFC that
adds one must define schema `v: 2` rather than change `v: 1`. A checked-in fixture
(`pkg/registry/testdata/content-digest-v1.json`: inputs, their JCS bytes and the expected digests,
including the `null` cases) is the test, and any change to the schema fails it. RFC 0004's
`summaryDigest` still binds the preview the publisher saw to the bytes committed.

### 6.4 Revision provenance record (confidential)

The public block of §6.5 holds at most five writer logins, and publishing clears the draft's
contributors, so phase 1 keeps the stable identities **and recorded logins** of each revision in a
**confidential revision provenance record** (rows 123, 127, 137):

- **Where.** In RFC 0005's encrypted envelope, in its own `provenance` section keyed by entry name and
  revision number, next to the drafts; never in `jsonData`, never in a response. It is written in the
  same settings save as the public document, so RFC 0005's write identity (`draftsVersion`, its §6.4)
  covers it.
- **What.** Per retained revision (current and every History revision):
  `{v: 1, revision, candidateHash, publicationId, publisher: {actorHash, login, kind},
contributors: [up to 16 {actorHash, login, kind, at}], writersState, unknownReason, automation}`.
  Logins are the bounded logins of §6.2 as recorded at the time, so every writer's login survives the
  draft being cleared, a sixth writer included, and stays as recorded after a rename (rows 137, 138).
  The public block's five writer logins are the **first five** of this list, in order of first write.
- **When.** Written in the same registry update as the publish or restore that creates the revision,
  and pruned in the same update that drops a revision from History, so it never outlives the document
  history. The publish audit line remains the record beyond retained history.
- **Pairing (row 141).** A record is used only when **all** hold: the request's RFC 0005 snapshot is
  not stale (its full write identity matches, RFC 0005 §6.4); the record's `revision`, `candidateHash`
  **and** `publicationId` equal the public revision's. Two servers that publish identical bytes as the
  same next revision for different callers create different publication IDs, and a settings backup
  that restores the public document without the envelope (or the reverse) leaves the IDs unequal, so a
  record is never paired with another publication. A record that fails any check is ignored and that
  revision's identities are reported as not verifiable; the logins of §6.5 still display. Tests: the
  same-revision, same-content race between two servers; a public-only backup restore; a stale
  snapshot.
- **Capacity: attribution never causes a refusal (rows 140, 145).** All attribution in RFC 0005's
  envelope — the provenance records **and** each draft's `contributors`, `contributorsState` and
  `unknownReason` (§6.2) — shares `draftsBudget` and `draftsDecodedMax` but never causes any operation
  to be refused. RFC 0005's bound checks are evaluated first on the envelope **stripped of all
  attribution** (no `provenance` section, no draft attribution fields), so whether a draft save,
  publish, restore, discard or delete is allowed is decided exactly as RFC 0005 decides it today.
  Attribution is then added back and, while the whole envelope exceeds either bound, shed in this fixed
  order: (1) provenance records, oldest publication first; (2) the written draft's three attribution
  fields; (3) the other drafts' attribution fields, least recently written first. Shedding stops as
  soon as both bounds hold, and always ends by step 3 at the stripped envelope, which RFC 0005 already
  accepted. A new provenance record that still doesn't fit is not written. A shed or unwritten record
  reads as `recorded: false` (identities not verifiable, public logins still shown). A draft whose
  fields were shed has none, so §6.2 reads it as `unknown`, reason `legacy` ("not recorded"); that
  state is sticky, so a later save that fits records its caller next to `unknown`, never a
  `known` set. The audit line of every write keeps the caller's actor hash and login regardless.
  Tests: a restore with a pending draft at the budget succeeds without a record; a draft save that
  fits only after eviction succeeds and evicts the oldest record; a near-limit draft save whose
  content fits but whose added contributor (a 16th, with a 128-byte login) crosses each bound succeeds
  with the draft's fields shed, then a smaller save re-records `unknown` plus the caller; a save that
  fits only once another draft's fields are shed. APR-NFR-01 checks the envelope's own encoded and
  decoded bounds separately from REG-NFR-01.
- **Read path (row 142).** `GET manifests/{name}/attribution` returns, for each retained revision, the
  display fields only: the writer and publisher logins as recorded (the full set, up to 16), kinds,
  `writerCount`, `writersState`, `unknownReason`, `recorded`, and a **person reference** per identity —
  a small integer that is equal for two entries with the same actor hash and different otherwise,
  assigned afresh in each response, so History can say "`ana` and `ana.k` are the same person" or "two
  different people used the login `sam`" without revealing a hash. Identities whose record is missing,
  evicted or didn't pair are marked `verifiable: false`. A test renames a login between two revisions
  and reuses a login for a new user, and checks both readings.
- **Who may call it (row 142).** Person references are derived from confidential identities, so the
  route is limited to RFC 0005's **draft readers** (its §6.3 user rule: any of RFC 0004's four user
  actions on the app, uncached, interactive), checked on the server for every call: a verified Grafana
  ID token (RFC 0004 §6.3) whose subject is a **user** equal to `PluginContext.User`, whose org
  namespace equals the request's org, and app access to this app. Service accounts are refused with
  `403` whatever they hold (`drafts:read` and `registry:read` included); so is any token that fails
  verification or names another org. Other readers still see the public logins of §6.5 in History,
  without person references. It is not RFC 0004's service-account `registry:read` route class
  (revision 19 named that by mistake); tests call it as a viewer, a draft reader, a service account
  with `registry:read`, and with a token for another org.
- **Trust.** Settings administrators can overwrite or delete the encrypted envelope (though not read
  it), so the record is attribution, not evidence for any decision; the follow-up RFC imports it as
  untrusted (Appendix A, S8).

### 6.5 Revision attribution (`Revision`, `pkg/registry/registry.go`)

Each published revision carries an **attribution-only** block in the document (row 124). It has no
`policy`, `satisfied`, `approvedBy` or acknowledgement field: nothing was approved, and the block never
says so. Approval evidence belongs to the follow-up RFC (Appendix A).

```json
"attribution": {
  "v": 1,
  "kind": "publish",
  "writers": [{ "login": "ana", "kind": "user" }],
  "writerCount": 1,
  "writersState": "known",
  "publisher": { "login": "ben", "kind": "user" },
  "automation": false,
  "candidateHash": "sha256:…",
  "contentDigest": "sha256:…",
  "publicationId": "p-6f1c…"
}
```

- `kind` is `publish` or `restore`. `writersState` is `known` or `unknown`, and `unknownReason` is
  absent when `known` and, when `unknown`, one of `legacy` (the draft's set was missing or
  undecodable), `overflow` (more than 16 contributors), `capacity-blocked` (below), `no-provenance` (a
  restored revision without a usable provenance record) or `direct` (published content that wasn't the
  stored draft's) (row 134). **Unknown with no known writers is valid (row 136):** `writers` lists only
  the writers that are known and may then be `[]`, `writerCount` counts the known ones (possibly 0),
  and the reason says why the rest are unknown; nothing invents a writer. `known` always has at least
  one writer, and a `known` block with an empty list is read as `unknown`, `legacy`. `automation` is
  `true` when any known writer is a service account.
- **Writers by publish path (rows 132, 134, 135).** A publish of the stored draft's bytes
  (`source: "draft"`) takes the draft's three fields and clears them. A publish of **other** bytes
  (`source: "direct"`) records `writersState: "unknown"`, `unknownReason: "direct"`, `writers: []`
  and the caller as publisher: the bytes didn't come through a recorded draft, so who wrote them isn't
  known, and a pending draft's contributors are **never** credited (they may have written something
  unrelated). RFC 0004 phase 1, a dependency, refuses publish bodies that carry a manifest (its decision
  5), so this path exists only where a build or store still publishes request content (for example RFC
  0007's import path); it is recorded honestly rather than refused. What a direct publish does to a
  pending draft is RFC 0004's and RFC 0005's rule, not this RFC's. A **restore** of a History revision
  without a draft (RFC 0004) copies the selected revision's writers, `writersState`, `unknownReason`
  and `automation` from its provenance record when that record pairs (§6.4), or records `unknown` with
  `no-provenance` and `writers: []` when it has none or it doesn't pair; it records the caller as
  publisher and leaves any pending draft and its contributors **untouched**. No path combines a
  draft's contributors with a caller who isn't a contributor, so no publish forms a set beyond §6.2's
  16-identity bound; the bound and its overflow rule apply wherever a union is formed (§6.2). Tests: a
  direct publish with an unrelated draft pending records `direct` and none of the draft's writers; a
  restore with no draft, with another user's draft pending, and of a revision whose record was evicted.
- **Capacity-blocked orgs (rows 129, 143).** While RFC 0005 holds inline drafts in `jsonData` because
  its first migration or a later merge is blocked on capacity, phase 1 records no contributors on
  **inline** drafts (identity data would be org-readable), and RFC 0005's inline publish path keeps
  working. Attribution follows the **source** of the published draft, which RFC 0005 already makes the
  publisher select where both sets hold the name (its §6.5, `source=`): a publish of an **envelope**
  draft (`source: "envelope"`, private) takes that draft's recorded fields as above; a publish of an
  **inline** draft records `writersState: "unknown"`, `unknownReason: "capacity-blocked"`,
  `writers: []`, the publisher's login and no provenance record, and the publish audit line still
  carries the publisher's actor hash and login. History shows "Written by: unknown (drafts not
  recorded)". Tests: a publish before the org's first migration completes; in a blocked merge, a
  publish of the envelope draft keeps its recorded writers and a publish of the inline draft records
  `capacity-blocked`.
- **Display cap and history.** The current revision shows at most 5 writer logins (the first five by
  first write), with `writerCount` for the rest; the full set (up to 16) is in the provenance record and the audit line. History
  revisions keep a compact block `{v, kind, writers (up to 5 logins), writerCount, writersState,
unknownReason, publisher.login, automation, candidateHash, publicationId}`, so "Written by" stays readable on every
  History row. With 128-byte logins the compact block is about 1.2 KiB at worst; APR-NFR-01's budget
  test measures the worst-case serialized size of the whole stored object (maximum-escaping 128-byte
  logins, 5 writers, full history, the provenance records and RFC 0005's draft data where they share a
  settings value) against the store's actual limit, and states the supported capacity from that
  measurement, not from this estimate (row 128).

### 6.6 What the UI receives

Draft reads return the known contributors' logins and kinds and the draft's `contributorsState` and
`unknownReason`. History reads its attribution from the document's `attribution` blocks and from the
§6.4 read route for person references and verifiability. No actor or identity hashes appear in any
response (APR-SEC-03). There is no approval state, `canPublish` or revision classification in phase 1;
those belong to the follow-up (Appendix A.5).

### 6.7 Audit

Publish and restore audit lines (AUD-FR-04, from phase 1) add `writers` (the full known set, each
with actor hash, bounded login as recorded and kind), `writerCount`, `writersState`, `unknownReason`,
`publisher` (actor hash, login and kind), `automation`, `source`, `candidateHash`, `contentDigest`,
`publicationId` and `provenanceRecorded`; never manifest contents. Each writer's login is the one
recorded with the draft, not looked up at publish time, so the line still names the writers after a
rename, a deletion or the pruning of History (rows 137, 138). Audit lines go to Grafana's server log,
not an org-readable document.

### 6.8 Interaction with other RFCs

- **RFC 0004 (#69).** Uses its verified actor (`sub`, phase 0 gate), `publish-preview`, `summaryDigest`
  and restore of a History revision; no new RBAC action. Its decision 5 (publish promotes the stored
  draft, no manifest in the body) means phase 1 sees `source: "direct"` only from builds or stores
  that still publish request content (§6.5). The §6.4 read route uses RFC 0005's draft-reader rule, not
  RFC 0004's service-account `registry:read` (row 142); RFC 0004 is on hold and isn't changed here, and
  when it resumes, its pinned route table (as RFC 0005 extends it with draft-reader routes) gains this
  route under that rule.
- **RFC 0005 (#71).** Recording starts for an org once RFC 0005 has made its drafts private; until
  then publishes of inline drafts are recorded as `capacity-blocked` (per source in a blocked merge,
  §6.5) or, before RFC 0005 phase 1, not at all. Its envelope holds the draft fields of §6.2
  (`contributors`, `contributorsState`, `unknownReason`) and the §6.4 `provenance` section. RFC
  0005's own bound checks see the envelope without either, and both are shed before they could make
  it exceed a bound (§6.4, row 145). Its migration and conflict
  paths carry the three draft fields unchanged or leave them absent (read as `unknown`, `legacy`), and
  "Use this version" follows §6.2. RFC 0005's review log records these as an RFC 0006 cross-check.
- **RFC 0007 (#73).** Not a dependency of this RFC. If it ships, its `ManifestDraft` ciphertext carries
  the three draft fields, and its migration moves each provenance record that pairs (§6.4) into the
  sealed part of the matching `ManifestRevision`, dropping the rest (they then read as not recorded).
  RFC 0007's references to RFC 0006's witness, policy, approval history and S4 budget describe the
  enforcement follow-up (Appendix A.1), not this RFC. The follow-up enforcement RFC depends on RFC
  0007 (Appendix A.1).

## 7. Security considerations

**Assets:** the integrity and confidentiality of attribution (who wrote, who published); who works on
unpublished drafts. **Actors:** writers, publishers, settings administrators, service accounts and
whoever controls their input, viewers, administrators with storage access.

Attribution is not a control: it doesn't stop anyone publishing anything, and no threat below is
mitigated by refusing an operation. Threats to the future approval rule are in Appendix A.6.

| #   | Threat                                                                                                             | Mitigation in this RFC                                                                                                                                                                                                                            | Requirement           |
| --- | ------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- |
| T1  | Login rename or shared login names misattribute a revision                                                         | Actor = immutable UID (phase 0 gate); logins display-only; person references in the §6.4 read path                                                                                                                                                | APR-SEC-01, APR-FR-06 |
| T4  | Writers silently lost or invented (legacy drafts, overflow, capacity-blocked orgs, restores, direct publishes)     | Explicit `unknown` state with a reason next to the known writers (possibly none); never credited to an unrelated draft                                                                                                                            | APR-FR-02, APR-FR-06  |
| T9  | Attribution rewritten by a settings administrator or a stale save                                                  | Labelled "Recorded by the app"; never used for a decision; provenance record cross-checked against the revision; audit line is the long-term record                                                                                               | APR-FR-06, APR-FR-07  |
| T10 | Identity data exposed to readers                                                                                   | Recording only once drafts are private; no keyed hashes or identity key in phase 1; provenance in the encrypted envelope; person references only to draft readers; scans by field name and fixture values                                         | APR-SEC-03            |
| T12 | Storage growth, or attribution refusing writes                                                                     | ≤ 16 contributors; logins ≤ 128 serialized bytes; compact history block; bounds decided on the envelope stripped of attribution, then provenance and draft attribution fields shed in a fixed order, never a refusal (§6.4); measured budget test | APR-NFR-01            |
| T14 | Attribution mistaken for approval                                                                                  | No `policy`, `satisfied` or `approvedBy` fields; no "Approved by" display; README says attribution only                                                                                                                                           | APR-FR-06, APR-UI-01  |
| T16 | A provenance record paired with the wrong publication (same-revision race, partial backup restore, stale snapshot) | `publicationId` in both halves of the same save; RFC 0005 write identity must match; otherwise not verifiable                                                                                                                                     | APR-FR-06             |
| T17 | Person references revealed to callers who can't see drafts, or to service accounts                                 | Route limited to RFC 0005 draft readers, verified user token for the request's org; service accounts refused                                                                                                                                      | APR-SEC-03            |

## 8. UX

All components from `@grafana/ui`; sentence case. Phase 1 adds display only; it has no setting, badge
or publish control.

- **History:** "Written by" and "Published by" columns, labelled "Recorded by the app". Unknown writers
  show the known logins followed by "unknown" and the reason in visible text ("saved before
  attribution", "too many writers to record", "drafts not recorded", "no attribution on the restored
  revision", "published from content not saved as a draft"); with no known writer the column shows
  only "unknown" and the reason. More than 5 writers show "+N more". When the §6.4 read route says two logins are the same
  person, or one login is two people, a `Toggletip` on the login says so; an identity that isn't
  verifiable or whose record was not kept shows "identity can't be verified". Person references come
  only from the §6.4 route, so readers who aren't draft readers see the logins without them. There is no "Approved by" column (row 95).
- **Draft view:** the draft's writers and, if unknown, the same reason text.

The future rule's controls (policy setting, badges, the approval section of the publish modal) are in
Appendix A.5.

## 9. Observability, testing and docs

**Audit:** §6.7. The follow-up's policy and refusal audit lines are in Appendix A.

**Metrics** belong to the enforcement follow-up (Appendix A); attribution adds none.

**Tests (phase 1).** Contributor recording; the three-field representation, including `unknown` with
no known writer and `unknown` next to known writers; sticky `unknown` and each `unknownReason`
(missing, empty, undecodable, legacy then another user's save, overflow by a 17th saver and by a "Use
this version" union, capacity-blocked, restore without provenance, direct publish with an unrelated
draft pending); "Use this version" with a legacy side; restore with no draft, with another user's draft
pending and of a revision whose record was evicted; a blocked merge publishing the envelope draft and
the inline draft; the `content-digest-v1.json` fixture; login truncation at 128 escaped bytes on a
code-point boundary; logins of more than five writers kept in the record and the audit line; the §6.4
record pruned with History, ignored when it doesn't pair (same-revision race, public-only backup,
stale snapshot), evicted instead of refusing at the budget, and person references for a renamed and a
reused login; the §6.4 route's callers (viewer, draft reader, service account, other org); "Written
by" readable on every History row; APR-SEC-03's scan. Enforcement tests belong to the follow-up RFC
(Appendix A).

**Docs.** README: what phase 1 records; that it is attribution, not enforcement or approval, and
settings administrators can rewrite it; what each "unknown" reason means; that the audit log is the
record beyond retained History.

## 10. Alternatives

Alternatives 1–3 and 6–7 concern the future approval rule and are kept for the follow-up RFC.

1. **Separate approve step** — needs third-party permission checks and stored approvals (revision 1;
   rows 4, 5). Rejected for now.
2. **Approver ≠ last editor** — compares logins, forgets earlier contributors. Rejected.
3. **`manifests:approve` action** — grows RFC 0004's closed set. Revisit with per-manifest ownership.
4. **HMAC-signed evidence with a key in `secureJsonData`** — settings administrators can overwrite the
   key. Rejected; attribution is labelled instead of signed.
5. **External GitOps review** (REG-FR-11) — complementary.
6. **Always on** — breaks single-admin installs. Rejected.
7. **Enforce on the plugin-settings store** (revisions 2–7): markers, an encrypted witness split into two
   secure keys, monotonic heads and process high-water marks. Each round of review (rows 25–75) found a
   further interleaving — stale whole-settings saves, unverifiable secure-value freshness in a request
   context, replays, regressions — because the store has no conditional write and every field is
   writable by settings administrators. **Rejected**: a security control with a growing list of known
   bypasses is worse than an honest "not yet". Its design work carries into S1–S12.
8. **Store stable identities in the public revision block** — org-readable. Rejected for the
   confidential provenance record (§6.4).

## 11. Pros and cons

**Pros:** attribution ships without waiting for RFC 0007 and is useful on its own; small surface; no
control that looks stronger than it is; unknown authorship is visible rather than hidden.

**Cons:** settings administrators can rewrite attribution; it is no two-person control (that waits for
the follow-up RFC); attribution beyond retained History lives only in audit lines.

## 12. Rollout

| Phase | Scope                                                                                                                                                                                        | Definition of done                                                                                                                                    |
| ----- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | Extend RFC 0004's spike: does `sub` carry the immutable user and service-account UID and survive a login rename?                                                                             | Result recorded. **Gate:** if not, the RFC is revised.                                                                                                |
| 1     | After RFC 0004 phase 1 and RFC 0005 phase 1: contributors on drafts, the attribution block, the provenance record and its read route, `contentDigest` `v: 1`, audit fields, History columns. | APR-FR-02, APR-FR-03, APR-FR-06, APR-FR-07, APR-SEC-01, APR-SEC-03, APR-UI-01 and APR-NFR-01 done; phase-1 tests green; README says attribution only. |
| —     | Not in this RFC: enforcement is a follow-up RFC after RFC 0007 (#73) is accepted (`RFC backlog` #70); Appendix A is its starting point.                                                      | —                                                                                                                                                     |

No feature flag: attribution changes no decision. It is recorded for every publish once the org's
drafts are private; publishes before that are recorded as `capacity-blocked` (or, before RFC 0005
phase 1 ships, carry no attribution block and display as unknown, `no-provenance`).

## 13. Dependencies

- RFC 0004 (#69) phase 1 — hard dependency.
- RFC 0005 (#71) phase 1 — hard dependency.

## 14. Open questions and decisions

1. **Unknown writers?** Sticky on the draft, cleared only by publishing that draft or discarding it;
   carried onto the revision with a reason, never as an empty list.
2. **"Use this version" with a legacy side?** The union of the existing contributors, the selected
   side and the caller; an unknown side makes it unknown (stricter of the two options, row 133).
3. **Publish of bytes that aren't the draft's?** Recorded as `unknown`, reason `direct`, with no
   writers; neither a pending draft's contributors nor the caller are credited as writers (row 134,
   reversing row 132: crediting either would invent attribution).
4. **Approval comments?** Deferred to AUD-FR-05.
5. **Enforcement?** Not in this RFC (revision 18); the follow-up's open questions (separate approve
   step, restore window, service-account eligibility, delete) are in Appendix A.7. **Decided
   (revision 20, row 144):** the narrowing stands. It is the stricter option: no control ships that
   looks stronger than its store can make it, and enforcement waits for RFC 0007's conditional writes.
6. **Keyed login and email hashes in phase 1?** Decided: no (row 139). Nothing in phase 1 reads them,
   and an identity key can't be agreed across servers on the settings store; the follow-up defines
   them on the server-owned store.
7. **Who reads person references?** Decided: RFC 0005's draft readers only, verified users, no service
   accounts (row 142), the least audience that needs them.

## Appendix A — Enforcement design carried to the follow-up RFC (non-normative)

Not proposed by this RFC. Kept so the follow-up RFC starts from the reviewed design; references to
phases, routes and requirements below describe that future RFC.

### A.1 Storage requirements for enforcement (on RFC 0007's store)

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
  classification of the current revision (A.4) **and of every retained history revision**, so the UI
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
- **S11. Exact authorship index.** As specified in A.2: one record per manifest hash, server-owned,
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

### A.2 Inherited authorship and the authorship index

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
    manifest hash gets a record with `unknownProvenance`, and the phase-1 contributor actor hashes as
    additional deny entries, so imported content stays covered after its history rolls over.
  - **Coverage boundary (row 120).** The index can only know about content it has seen: everything
    saved or published since phase 1 started recording, plus what migration finds retained. Content
    written **and evicted before** that (older than the document history at migration) has no record;
    if someone else re-enters those exact bytes later, the index sees only them. The guarantee is
    therefore stated as covering content recorded since the index's coverage start
    (`coverageSince`, stored with S12's activation record and shown in the README); the residual case
    needs the original author to get another person to re-enter their old text and is listed in A.6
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

### A.3 Publish, restore and samples under `required`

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

**Contributor-based refusals carried from revision 18's §6.2** (future only):

- A draft with `"unknown"` contributors can't be published under `required` (`409`
  `contributors_unknown`: "Nobody can tell who wrote this draft, so it can't be published under the
  approval rule. Discard it, then recreate it — the person who recreates it becomes its author, and
  another publisher can publish it.").
- Under `required` a 17th distinct contributor is refused (`409` `too_many_contributors`); under `off`
  the save succeeds and the draft becomes `"unknown"` (as phase 1 does).
- The deny-only check computes the caller's `loginHash` and `emailHash` under every key ID present in
  the contributor records; if a record's key is missing, the publish is refused with
  `identity_key_missing` (checked before `contributors_unknown`), with a `warn` log (row 121), so losing
  a key never makes a re-created author eligible. Phase 1 records no keyed hashes and holds no identity
  key (row 139), so the follow-up defines the key, its server-owned storage on RFC 0007's store and its
  key IDs (derived from the key material, as revision 19 proposed in row 130); contributors imported
  from phase 1 carry actor hashes only and are untrusted anyway (S8).

**Add samples** saves drafts only and lists them as "Saved as drafts. Another publisher must publish
them."

**`off`.** RFC 0004's behaviour; attribution still recorded; revisions record `policy: "off"` in their
server-owned evidence.

### A.4 Classification and detection

On the CAS store, the backend classifies each current revision, in this order: not equal to `head`
(including a deletion tombstone) → `stale_replay`; exactly equal to the first-enable `baseline` with no
newer `head` → `before_rule`; server-owned evidence `policy: "off"` → `rule_off`; server-owned evidence
`satisfied: true` matching `head` → approved; anything else → `unapproved` (rows 55, 59, 69). With S1–S3
these outcomes are not expected outside bugs or direct storage access; the gauge
`entire_registry_current_revisions_outside_rule{reason}` (org namespace only) is computed by each
process from the store on a 60 s timer using the app's service account, which needs no request context
on the CAS store (row 73), with `entire_registry_evidence_check_last_success_timestamp_seconds`. The
policy gauge reports the enforced state: `off` or `required` (row 75).

### A.5 Use cases, UI and server-computed approval state (moved from §5, §6.6 and §8 in revision 19)

Use cases: **change control** (Ana drafts; her **Publish** is disabled: "You edited this draft. A
publisher who didn't edit it must publish it."; Ben reviews the diff and publishes); **the reviewer
edits** (Ben fixes a typo and becomes a contributor; a third publisher must publish); **automation**
(a CI service account saves drafts; Ben publishes after confirming "I reviewed this change and didn't
write its source."); **emergency rollback** (the approved predecessor, replaced at most 30 days ago, in
one step); **break glass** (a settings administrator turns the rule off through `POST policy`, audited
at `warn`; that revision is labelled "Published while the approval rule was off").

`publish-preview` and the draft reads would return a server-computed `approval` block (`policy`,
`state`, contributor logins and kinds, `callerIsContributor`, `canPublish`, `reason`) from the same
function the publish route uses; revision classifications for the Manifests list, header and History
come from the S5 route (row 74). Revision evidence would gain `policy`, `satisfied`, `approvedBy`,
`automationAck` and `legacyContentAck` as **server-owned** fields on the CAS store, under schema `v: 2`
of the digest (with `generation`).

UI: **Approval rule setting** (shown to callers with the full set and `plugins:write`):
`RadioButtonGroup` (`Off`/`Required`) in a `Field`; `Checkbox` "Service accounts can publish under this
rule" (disabled while Off); turning it off opens a `ConfirmModal`. **Badges** from the S5 route:
`Waiting for review`, `Not approved`, `Before approval rule`, with the reason in visible text and a
`Toggletip`. **Publish:** RFC 0004's review `Modal` gains the approval section, the automation
`Checkbox` and, for unknown contributors, an `Alert` with **Discard draft**. **History:** "Approved by"
only for revisions whose server-owned evidence satisfies the rule (row 95); `Badge`s `Published while
rule was off`, `Before approval rule`, `Rollback`. Audit: `approvalPolicy`, `policy-change` (`warn`
when off), `restore-approved`, `publish-refused`. Success metric:
`max by (namespace) (entire_registry_current_revisions_outside_rule{reason=~"unapproved|evidence_mismatch|stale_replay"})`
stays 0.

### A.6 Threats to the approval rule (moved from §7 in revision 19)

| #    | Threat                                                                                                                | Mitigation in the follow-up                                                                                                                                          |
| ---- | --------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| T1b  | Author re-created under a new UID                                                                                     | Deny-only keyed login/email hash check; absent values never compared                                                                                                 |
| T2   | Self-publishing through automation                                                                                    | SA publishers need the policy flag; automation-written drafts need a user publisher and an acknowledgement; flag kept in server-owned history                        |
| T3   | Draft or current changes between review and publish                                                                   | RFC 0004 `summaryDigest`; conditional write (S1)                                                                                                                     |
| T5   | Old text laundered into a new draft                                                                                   | Server-side inheritance bound to generation and manifest hash                                                                                                        |
| T6   | Policy reverted or relaxed outside `POST policy` (stale save, provisioning, forged write)                             | Server-owned policy resource with conditional writes (S1, S2); provisioning only tightens                                                                            |
| T7   | Rollback to old, unreviewed or forged content                                                                         | Only the recorded predecessor of `head`, within 30 days by server time, matching server-owned history                                                                |
| T8   | Rule turned off to self-publish                                                                                       | Only through `POST policy` by settings administrators; audited at `warn`; revision labelled `rule_off`                                                               |
| T9b  | Forged evidence, history or replayed snapshots                                                                        | Server-owned fields (S2), monotonic `head` (S3); classification flags anything else                                                                                  |
| T11  | Cross-replica lost updates                                                                                            | Conditional writes on the CAS store (S1)                                                                                                                             |
| T13  | Contributor cap as lockout                                                                                            | Discard always allowed; any non-contributor can publish                                                                                                              |
| T14b | Enforcement claimed on a store that can't enforce                                                                     | No `required` before the CAS store meets S1–S12                                                                                                                      |
| T15  | Original author republishes content written and evicted before the index's coverage start, re-entered by someone else | Out of the index's knowledge; guarantee scoped to content recorded since `coverageSince`, documented; deny-only identity checks still apply to recorded contributors |

### A.7 Open questions for the follow-up (moved from §14 in revision 19)

Taken with the stricter option in revisions 1–17, for the follow-up's owner to confirm: publishing by
a non-contributor is the approval, with no separate approve step; unknown authorship blocks publishing;
one-step rollback only to the recorded predecessor of `head`, within 30 days; service accounts not
eligible publishers by default, and automation-written drafts need a user; a lost policy is inferred as
`required`; approval for delete is out of scope.

## 15. Review log

| #   | Reviewer                                                                                                        | Finding                                                                                                                                                                                                                                                                                                 | Resolution                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| --- | --------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (H1)                                                                                         | Re-saving a legacy draft records only the saver, making the real author eligible; same for "Load into editor" of an unapproved revision.                                                                                                                                                                | Sticky `"unknown"` sentinel cleared only by publish or discard; missing/empty/undecodable sets are unknown; "Load into editor" inherits authorship or `"unknown"` (§6.2, T4, T5).                                                                                                                                                                                                                                                                     |
| 2   | system-design-architect (2)                                                                                     | Same legacy-draft bypass, also via old-replica saves dropping `contributors` during a rolling upgrade.                                                                                                                                                                                                  | As row 1; enabling refused until `writerVersion` shows all writers are phase-1+ (§6.1); tests for both sequences (§9).                                                                                                                                                                                                                                                                                                                                |
| 3   | security-architect (H2)                                                                                         | A service account writes the draft, then the human who controls its input publishes as a "non-contributor".                                                                                                                                                                                             | Drafts with a service-account contributor need `automationAck` from the publishing user, recorded and audited; README: automation input owners are authors (§6.4, T2).                                                                                                                                                                                                                                                                                |
| 4   | security-architect (H3)                                                                                         | Re-checking a third-party approver's `manifests:publish` has no mechanism in RFC 0004 and would need a new `iam` grant.                                                                                                                                                                                 | Separate approve step removed: the non-contributor publishes, checked with their own token (§6.4, alternative 1).                                                                                                                                                                                                                                                                                                                                     |
| 5   | system-design-architect (3)                                                                                     | Same as row 4; deleted or disabled approvers undefined.                                                                                                                                                                                                                                                 | As row 4: no stored approvals remain.                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 6   | security-architect (H4)                                                                                         | A missing `policy` reads as `off`; provisioning, stale writes and old builds silently disable the rule.                                                                                                                                                                                                 | Own `jsonData.registryPolicy` key; a missing policy with `required` evidence is enforced as `required`, `error` log, policy gauge; only `POST policy` turns it off (§6.1, T6).                                                                                                                                                                                                                                                                        |
| 7   | system-design-architect (1)                                                                                     | Policy inside `registry` is dropped by every old-build write; provisioning text contradictory.                                                                                                                                                                                                          | As row 6; provisioning behaviour restated (§6.1).                                                                                                                                                                                                                                                                                                                                                                                                     |
| 8   | security-architect (M1)                                                                                         | One-step restore of any approved revision can revive old risky content (lapsed vendor domain).                                                                                                                                                                                                          | Only `history[0]` within 30 days (§6.4, T7).                                                                                                                                                                                                                                                                                                                                                                                                          |
| 9   | security-architect (M2)                                                                                         | Restore records no evidence and trusts a stored `satisfied` flag over rewritten bytes; reconciliation fails for restores.                                                                                                                                                                               | `candidateSha256` stored and checked on restore; restore evidence `kind: "restore"`; `restore-approved` audit line joins the reconciliation (§6.3–6.5, §6.7, T7b).                                                                                                                                                                                                                                                                                    |
| 10  | system-design-architect (5)                                                                                     | Restore contradicts G1 and its evidence is undefined.                                                                                                                                                                                                                                                   | G1 states the bounded rollback exception; evidence as row 9.                                                                                                                                                                                                                                                                                                                                                                                          |
| 11  | security-architect (M3)                                                                                         | `sub` may be a login or a reusable numeric ID; re-created users get a new ID.                                                                                                                                                                                                                           | Phase 0 gate on an immutable UID; deny-only login/email match check (§6.4, T1b).                                                                                                                                                                                                                                                                                                                                                                      |
| 12  | security-architect (M4)                                                                                         | Contributor data and actor IDs exposed in `jsonData` and write responses before RFC 0005.                                                                                                                                                                                                               | Only actor hashes stored; responses strip them, with a test; enforcement (phase 2) requires RFC 0005 phase 1 (§6.2, §6.6, §12, T10).                                                                                                                                                                                                                                                                                                                  |
| 13  | system-design-architect (7)                                                                                     | Phase DoDs inconsistent (audit lines, contributors display, APR-SEC-03 before RFC 0005, RFC 0005 migration loses fields).                                                                                                                                                                               | Phases rewritten; "Written by" column added; APR-SEC-03 in phase 2 after RFC 0005; RFC 0005 must carry `contributors`, gaps read as unknown (§12, §13).                                                                                                                                                                                                                                                                                               |
| 14  | system-design-architect (6)                                                                                     | Pre-rule and directly written revisions indistinguishable; success metric contradicts §6.7.                                                                                                                                                                                                             | `baseline` stored when the rule is turned on; gauge `reason` label; §3 target is `reason="unapproved"` = 0 (§6.1, §6.7).                                                                                                                                                                                                                                                                                                                              |
| 15  | system-design-architect (4)                                                                                     | Authors and the list can't see approval state; only `publish-preview` returns it.                                                                                                                                                                                                                       | `approval` block also on the draft reads (registry today, RFC 0005 draft routes), same function as publish (§6.6).                                                                                                                                                                                                                                                                                                                                    |
| 16  | system-design-architect (8)                                                                                     | `etag` vs `policyEtag`; `POST policy` doesn't fit RFC 0004's one-action route table; which writes add contributors is unclear.                                                                                                                                                                          | `policyEtag` throughout; new route class `FullSetAndAppSettings` pinned by the route-table test; content-changing writes defined (§6.1, §6.2, §6.4).                                                                                                                                                                                                                                                                                                  |
| 17  | system-design-architect (9)                                                                                     | Storage unbounded (approvals, login length); envelope budget not counted; the cap is a cheap lockout.                                                                                                                                                                                                   | Approvals removed; ≤ 16 contributors, logins ≤ 64 characters; envelope budget test; discard allowed at the cap, `warn` logged (§6.2, T12, T13).                                                                                                                                                                                                                                                                                                       |
| 18  | system-design-architect (10)                                                                                    | Add samples could publish another user's matching draft as part of a bulk confirmation.                                                                                                                                                                                                                 | Under `required`, Add samples never publishes; it only saves drafts it created (§6.4).                                                                                                                                                                                                                                                                                                                                                                |
| 19  | system-design-architect (11)                                                                                    | `ConfirmModal` for a diff, unfocusable tooltip badges, long logins in badges, inconsistent copy, settings gating, checkbox state, `409`.                                                                                                                                                                | RFC 0004's review `Modal`; state-word badges with visible text and `Toggletip`; one copy string per state; gating on capabilities; checkbox disabled while Off; `409` copy (§8).                                                                                                                                                                                                                                                                      |
| 20  | system-design-architect (12)                                                                                    | Gauge evaluation and cross-replica aggregation undefined; no policy metric; log shipping assumed; missing tests.                                                                                                                                                                                        | Recomputed on each load, `max by (namespace)`; policy gauge; README states log shipping; tests added (§6.7, §9).                                                                                                                                                                                                                                                                                                                                      |
| 21  | security-architect (L1)                                                                                         | Digest omits name and namespace; canonical encoding unnamed.                                                                                                                                                                                                                                            | Both added; RFC 8785 JCS (§6.3).                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 22  | security-architect (L2)                                                                                         | Stored approvals never expire.                                                                                                                                                                                                                                                                          | Moot: no stored approvals (row 4).                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 23  | security-architect (L3)                                                                                         | Per-approver authorization calls would run under the global write lock.                                                                                                                                                                                                                                 | Moot: no third-party checks; the rule uses data read inside the write (§6.4).                                                                                                                                                                                                                                                                                                                                                                         |
| 24  | Claude (fresh-eyes check)                                                                                       | Revision 1 let service accounts publish without an approval when they weren't contributors, contradicting `serviceAccountApprovers`.                                                                                                                                                                    | Service-account publishers are eligible only with `serviceAccountApprovers: true` (§6.1, §6.4).                                                                                                                                                                                                                                                                                                                                                       |
| 25  | Codex (4996127141, 4996128064)                                                                                  | Security: a registry-wide `writerVersion` doesn't prove every replica is upgraded, and phase-1 replicas record but don't enforce, so requests reaching them can self-publish after enabling.                                                                                                            | Phase 1 ships the refusal half: any build that sees the rule (policy, marker or `requiresCapability`) but can't enforce it refuses publish/restore with `503 approval_rule_needs_upgrade`; pre-phase-1 builds can't read data, so enabling also needs `writerVersion` plus the administrator's fleet confirmation, and anything they publish is flagged Not approved (§6.1, §6.7, §12).                                                               |
| 26  | Codex (4996127139, 4996128055)                                                                                  | Security: before the first approved publish (or after deleting every evidence-carrying entry) nothing records that the rule was on, so losing `registryPolicy` turns it off silently.                                                                                                                   | Activation marker written when enabling: registry-level `ruleMarker`, `approvalRule` on every entry and draft; inference also reads them; only `POST policy` off removes them (§6.1).                                                                                                                                                                                                                                                                 |
| 27  | Codex (4996127145, 4996128069)                                                                                  | Security: swapping a current revision's bytes under intact evidence passes the load check and reconciles against a legitimate audit line.                                                                                                                                                               | Load-time check recomputes `candidateSha256` and `contentDigest` from stored bytes (`evidence_mismatch`); reconciliation joins name, revision and the recomputed digest (§6.7).                                                                                                                                                                                                                                                                       |
| 28  | Codex (4996128078)                                                                                              | Re-enabling after break glass moves the baseline and grandfathers revisions published while off or written directly.                                                                                                                                                                                    | Baseline written on first enable only; evidence `policy: "off"` takes precedence over the baseline (§6.1, §6.7).                                                                                                                                                                                                                                                                                                                                      |
| 29  | Copilot (4996217082) + Codex (4996146170)                                                                       | Security: revision-number baselines grandfather content rewritten in place or recreated after deletion.                                                                                                                                                                                                 | Baseline binds revision, SHA-256 and entry generation, is copied to the witness and activation audit line, never recaptured (§6.1, §6.7, T16).                                                                                                                                                                                                                                                                                                        |
| 30  | Copilot (4996217099)                                                                                            | Security: losing `registryPolicy` right after enabling (empty registry, provisioning) has no independent witness.                                                                                                                                                                                       | Encrypted witness in `secureJsonData` holds the authoritative state; `jsonData` markers stay as second line; phase 0 checks provisioning keeps it (§6.1a).                                                                                                                                                                                                                                                                                            |
| 31  | Copilot (4996217116)                                                                                            | Security: a stale whole-settings save from another replica reverts an enabled policy to `off` with no `policy-change`.                                                                                                                                                                                  | Witness isn't carried by `jsonData` writes; mismatching `policyEtag` enforces the witness and logs `error` (§6.1a, T14).                                                                                                                                                                                                                                                                                                                              |
| 32  | Copilot (4996217144)                                                                                            | Policy writes must share the registry's locked load-modify-save path.                                                                                                                                                                                                                                   | Specified, with an interleaving test (§6.1).                                                                                                                                                                                                                                                                                                                                                                                                          |
| 33  | Copilot (4996217154)                                                                                            | Security: mixed-version replicas can self-publish; legacy saves strip evidence from every entry.                                                                                                                                                                                                        | Revision 3's refusal half and fleet confirmation (row 25), now also reading the witness; whole-registry evidence loss fails closed (§6.1).                                                                                                                                                                                                                                                                                                            |
| 34  | Copilot (4996217177)                                                                                            | Security: "Load into editor" provenance comes from the client.                                                                                                                                                                                                                                          | Server-side `draft-from-revision` plus byte matching on every draft write (§6.2, T15).                                                                                                                                                                                                                                                                                                                                                                |
| 35  | Copilot (4996217193)                                                                                            | Security: a service account can publish an automation-written draft with `automationAck` when `serviceAccountApprovers` is on.                                                                                                                                                                          | Automation-written content always needs a user publisher (`automation_needs_user_publisher`) (§6.4).                                                                                                                                                                                                                                                                                                                                                  |
| 36  | Copilot (4996217217)                                                                                            | Security: history bytes and their colocated `candidateSha256` can be rewritten together, then restored.                                                                                                                                                                                                 | Restore verifies against the witness's `approved` list, not `jsonData` evidence (§6.1a, §6.4, T7b).                                                                                                                                                                                                                                                                                                                                                   |
| 37  | Copilot (4996217238)                                                                                            | Security: restore skips the service-account eligibility gate.                                                                                                                                                                                                                                           | Restore applies it; automation-written revisions need a user (§6.4).                                                                                                                                                                                                                                                                                                                                                                                  |
| 38  | Copilot (4996217258)                                                                                            | Security: current-revision bytes swapped under intact evidence.                                                                                                                                                                                                                                         | Already fixed in revision 3 (row 27); evidence must also be confirmed by the witness (§6.7).                                                                                                                                                                                                                                                                                                                                                          |
| 39  | Copilot (4996217293)                                                                                            | Actor hashes in org-readable `jsonData` are returned by Grafana's settings API regardless of the app's scrubber.                                                                                                                                                                                        | Published evidence and `changedBy` carry logins only; hashes live only in drafts (encrypted after RFC 0005) and the witness; test scans settings and every route (§6.5, §6.6).                                                                                                                                                                                                                                                                        |
| 40  | Copilot (4996217304)                                                                                            | Re-enabling resets the baseline and hides break-glass publishes.                                                                                                                                                                                                                                        | Already fixed in revision 3 (row 28).                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 41  | Copilot (4996217316)                                                                                            | Detection runs only on writes; replicas hold stale gauge values.                                                                                                                                                                                                                                        | 60 s refresh per process independent of traffic, freshness and failure metrics, two-minute detection bound (§6.7).                                                                                                                                                                                                                                                                                                                                    |
| 42  | Copilot (4996217331)                                                                                            | Security: RFC 0005 phase 1 can leave capacity-blocked orgs with drafts in `jsonData`.                                                                                                                                                                                                                   | `required` and draft publishes refused with `drafts_not_private` until the org's migration completes (§6.2, §12, T17).                                                                                                                                                                                                                                                                                                                                |
| 43  | Copilot (4996217362)                                                                                            | Evidence would take about 2.6 MiB at 200 manifests with history, over budget.                                                                                                                                                                                                                           | Compact history evidence (~200 bytes); measured budget test; capacity stated lower if still over (§6.5).                                                                                                                                                                                                                                                                                                                                              |
| 44  | Copilot (PR comment on 22d9cec, #1)                                                                             | Security: replaying an older genuinely approved snapshot reinstates an expired revision; reconciliation only finds a matching event.                                                                                                                                                                    | Monotonic `head` per manifest in the witness; current must equal it, else `stale_replay`; reconciliation checks the latest event (§6.1a, §6.7, T18).                                                                                                                                                                                                                                                                                                  |
| 45  | Copilot (PR comment on 22d9cec, #2)                                                                             | Security: approver, contributors or `automationAck` can be rewritten while bytes stay genuine.                                                                                                                                                                                                          | `evidenceSha256` over the whole public block in the witness (§6.1a, §6.7, T19).                                                                                                                                                                                                                                                                                                                                                                       |
| 46  | Copilot (PR comment on 22d9cec, #3)                                                                             | Truncated stored logins vs full-length comparison lets a long re-created login through.                                                                                                                                                                                                                 | Contributors store hashes of the full normalised login and email; the deny-only check compares those (§6.2, §6.4, T20).                                                                                                                                                                                                                                                                                                                               |
| 47  | Codex (4996251262)                                                                                              | Compacted history loses automation provenance, so the restore gate can't tell automation-written revisions.                                                                                                                                                                                             | Witness `approved` entries carry `automation` (missing means `true`); restore uses it (§6.1a, §6.4).                                                                                                                                                                                                                                                                                                                                                  |
| 48  | Codex (4996251269)                                                                                              | Security: provisioning `off` contradicts the witness's authority.                                                                                                                                                                                                                                       | Provisioning can only tighten: it bootstraps `required` when no witness exists; `off` or any differing value is stale; only `POST policy` turns it off (§6.1).                                                                                                                                                                                                                                                                                        |
| 49  | Copilot (4996313868, review of 22d9cec)                                                                         | Security: provisioned enable bypasses the activation path and mixed-version gate.                                                                                                                                                                                                                       | Provisioned bootstrap runs the same initialization in the locked path; outdated writers raise `error` and `required_writers_outdated` while enforcement starts (§6.1).                                                                                                                                                                                                                                                                                |
| 50  | Copilot (4996313882)                                                                                            | Security: pre-phase-1 writes erase evidence and markers registry-wide.                                                                                                                                                                                                                                  | Witness untouched by those writes; rollback and classification read it; next phase-1+ write repairs public evidence (`evidence-repaired`); permanent loss limits documented (§6.1).                                                                                                                                                                                                                                                                   |
| 51  | Copilot (4996313897)                                                                                            | Security: raw-byte hashes break when Grafana re-serializes `jsonData` or RFC 0005 moves drafts.                                                                                                                                                                                                         | Every manifest hash is SHA-256 of the JCS encoding of the parsed manifest; round-trip test (§6.3).                                                                                                                                                                                                                                                                                                                                                    |
| 52  | Copilot (4996313969)                                                                                            | `requiresCapability` blocks phase-1 publishing after an authorized disable.                                                                                                                                                                                                                             | Disable removes it with the markers and witness state; test (§6.1).                                                                                                                                                                                                                                                                                                                                                                                   |
| 53  | Copilot (4996313986)                                                                                            | The 17th-contributor refusal changes behaviour while the rule is off.                                                                                                                                                                                                                                   | Off: save succeeds and the draft gains sticky `unknown`; required: refused (§6.2).                                                                                                                                                                                                                                                                                                                                                                    |
| 54  | Copilot (4996314002)                                                                                            | `contributors_unknown` copy suggests another publisher can clear it.                                                                                                                                                                                                                                    | New copy explains discard-and-recreate; UI never suggests another publisher (§6.2).                                                                                                                                                                                                                                                                                                                                                                   |
| 55  | Copilot (4996314030)                                                                                            | `rule_off` precedence misclassifies pre-enable publishes recorded as `off` in phase 1.                                                                                                                                                                                                                  | Byte-bound baseline checked first, `rule_off` only for revisions newer than it (§6.7).                                                                                                                                                                                                                                                                                                                                                                |
| 56  | Copilot (4996313957)                                                                                            | Evidence would push a representative registry over 4 MiB.                                                                                                                                                                                                                                               | Already compacted in revision 4 (row 43); the measured budget test decides the stated capacity under the rule.                                                                                                                                                                                                                                                                                                                                        |
| 57  | Copilot (4996313822, 4996313847, 4996313916, 4996313935, 4996314012)                                            | Review of 22d9cec repeating findings fixed later.                                                                                                                                                                                                                                                       | Already fixed: rows 35, 29, 44, 45 and 39 respectively; forged `policy: "off"` evidence can't claim approval because approval needs a witness entry (row 45).                                                                                                                                                                                                                                                                                         |
| 58  | Codex (4996335430)                                                                                              | Security: publishes rewrite the same witness that holds the policy, so a stale publish on another replica can restore `off`.                                                                                                                                                                            | Policy state moved to its own secure key written only by `POST policy` and the provisioning bootstrap; publishes never send it; witness lost updates fail closed (false `stale_replay`, fewer rollbacks) until REG-FR-10 (§6.1a).                                                                                                                                                                                                                     |
| 59  | Codex (4996335434)                                                                                              | Writing back the first-enable snapshot after a later publish is grandfathered by the baseline before `stale_replay` is checked.                                                                                                                                                                         | `head` is checked first; baseline only when no newer `head` exists (§6.7).                                                                                                                                                                                                                                                                                                                                                                            |
| 60  | Codex (4996335438)                                                                                              | The witness can't rebuild stripped public evidence (logins, `automationAck`).                                                                                                                                                                                                                           | Witness entries keep `publicEvidence`, a copy of the public block; repair is byte-identical and tested; budget revised (§6.1a).                                                                                                                                                                                                                                                                                                                       |
| 61  | Copilot (PR comment on 1d2bc19)                                                                                 | Acceptance cases for automation-authored historical restore, provisioned bootstrap and provisioned downgrade.                                                                                                                                                                                           | Added to §9 and APR-FR-01/05.                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 62  | Codex (4996347962)                                                                                              | Security: a cross-replica lost update can regress the witness `head` to an older approved state, which then classifies as approved.                                                                                                                                                                     | Superseded by revision 8: enforcement only on the CAS store, where `head` moves in the same conditional write as the entry (S1, S3).                                                                                                                                                                                                                                                                                                                  |
| 63  | Copilot (4996415162)                                                                                            | Security: `serviceAccountApprovers` wasn't in the authoritative witness.                                                                                                                                                                                                                                | Part of the server-owned policy resource; missing reads as `false` (§6.1).                                                                                                                                                                                                                                                                                                                                                                            |
| 64  | Copilot (4996415313)                                                                                            | Security: restore trusted document `history[0]` and `publishedAt`.                                                                                                                                                                                                                                      | Restore uses the predecessor and replacement time recorded with the server-owned `head` (§6.4).                                                                                                                                                                                                                                                                                                                                                       |
| 65  | Copilot (4996415186)                                                                                            | Security: automation provenance lost through inheritance and restore.                                                                                                                                                                                                                                   | Server-owned history keeps kinds and the automation flag; inheritance and restore use them; missing reads as automation (§6.2, §6.4).                                                                                                                                                                                                                                                                                                                 |
| 66  | Copilot (4996415256)                                                                                            | Security: approval entries and inheritance not bound to generation and bytes.                                                                                                                                                                                                                           | History keyed by generation; inheritance and restore require generation and manifest hash to match (S4, §6.2, §6.4).                                                                                                                                                                                                                                                                                                                                  |
| 67  | Copilot (4996415422)                                                                                            | Inherited provenance lacked login/email hashes for the deny-only check.                                                                                                                                                                                                                                 | Server-owned history keeps keyed `loginHash`/`emailHash`; inheritance copies them (§6.2).                                                                                                                                                                                                                                                                                                                                                             |
| 68  | Copilot (4996415277)                                                                                            | Unsalted login/email hashes in org-readable drafts allow offline guessing.                                                                                                                                                                                                                              | Recording starts only after RFC 0005 makes drafts private; hashes are keyed with a per-org secret (§6.2, §12).                                                                                                                                                                                                                                                                                                                                        |
| 69  | Copilot (4996415353)                                                                                            | Security: classification accepted public `off` evidence and missed deletion tombstones.                                                                                                                                                                                                                 | Classification only from server-owned evidence; `head` incl. tombstones checked first (§6.7).                                                                                                                                                                                                                                                                                                                                                         |
| 70  | Copilot (4996415448)                                                                                            | Absent emails hash equal and block distinct users.                                                                                                                                                                                                                                                      | Absent or empty values are never recorded or compared (§6.2).                                                                                                                                                                                                                                                                                                                                                                                         |
| 71  | Copilot (4996415204)                                                                                            | Security: witness mutations not fenced across replicas.                                                                                                                                                                                                                                                 | Superseded: enforcement only with conditional writes (S1).                                                                                                                                                                                                                                                                                                                                                                                            |
| 72  | Copilot (4996415477)                                                                                            | Restore copied an unauthenticated historical approver.                                                                                                                                                                                                                                                  | Copied from server-owned history only (§6.4).                                                                                                                                                                                                                                                                                                                                                                                                         |
| 73  | Copilot (4996415335)                                                                                            | The timer had no way to read a fresh decrypted witness.                                                                                                                                                                                                                                                 | No witness; on the CAS store the timer reads with the app's service account (§6.7).                                                                                                                                                                                                                                                                                                                                                                   |
| 74  | Copilot (4996415490)                                                                                            | Badges had no trusted classification source.                                                                                                                                                                                                                                                            | Authorized read route returns backend classifications (S5, §6.6).                                                                                                                                                                                                                                                                                                                                                                                     |
| 75  | Copilot (4996415390)                                                                                            | `required_inferred` reported when the enforced state is `off`.                                                                                                                                                                                                                                          | Gauge reports the enforced state only (§6.7).                                                                                                                                                                                                                                                                                                                                                                                                         |
| 76  | Copilot (4996415232)                                                                                            | Security: witness freshness in a request context can't be proven.                                                                                                                                                                                                                                       | Superseded: no witness; the CAS store's conditional reads and writes (S1).                                                                                                                                                                                                                                                                                                                                                                            |
| 77  | Copilot (4996415129)                                                                                            | Provisioning honoured `off`.                                                                                                                                                                                                                                                                            | Fixed in revision 6 (row 48); revision 8 keeps tighten-only under the store's provisioning contract (§6.1).                                                                                                                                                                                                                                                                                                                                           |
| 78  | Copilot (4996415372)                                                                                            | The success query watched only `unapproved`.                                                                                                                                                                                                                                                            | Matches `unapproved`, `evidence_mismatch` and `stale_replay` (§3).                                                                                                                                                                                                                                                                                                                                                                                    |
| 79  | Copilot (4996415508)                                                                                            | APR-FR-06 still used a numeric baseline boundary.                                                                                                                                                                                                                                                       | Exact revision, manifest hash and generation match (approvals.md).                                                                                                                                                                                                                                                                                                                                                                                    |
| 80  | Claude (decision)                                                                                               | Seven review rounds (rows 25–79) kept finding interleavings in enforcement on the plugin-settings store, which has no conditional write and whose every field settings administrators can write.                                                                                                        | **Re-scoped** in revision 8: attribution ships in phase 1; enforcement only on the REG-FR-10 store meeting S1–S6; `required` refused with `store_required` until then (§1, §6.1, alternative 7, Q7).                                                                                                                                                                                                                                                  |
| 81  | Codex (4996438789)                                                                                              | Security: per-resource conditional writes still let a publish evaluated under an obsolete policy commit after another server enabled the rule (write skew).                                                                                                                                             | New store requirement S6: the publish commit validates the policy version atomically (transaction or single serialization point); two-backend interleaving test (§6.1).                                                                                                                                                                                                                                                                               |
| 82  | Copilot (4996506399, review of 58b5eb3)                                                                         | Security: content matching several revisions with different authors; picking one could omit an author.                                                                                                                                                                                                  | Inherit the union of all matches' publishers and contributors, and `"unknown"` if any match is incomplete (§6.2).                                                                                                                                                                                                                                                                                                                                     |
| 83  | Copilot (4996506414, review of 58b5eb3)                                                                         | Unbounded deletion tombstones could exhaust capacity.                                                                                                                                                                                                                                                   | S4 adds a global budget with capacity refusal instead of reclaiming tombstones (§6.1).                                                                                                                                                                                                                                                                                                                                                                |
| 84  | Copilot (4996506280, 4996506300, 4996506318, 4996506343, 4996506366, 4996506383, 4996506438, review of 58b5eb3) | Witness bootstrap, fencing, freshness, head advancement and regression, witness-hash inheritance and secure-value budget.                                                                                                                                                                               | Superseded by revision 8's re-scope (row 80): no witness; the CAS store provides S1–S6 (fencing is S6, row 81). Inheritance already requires generation and manifest hash to match (row 66); evidence budget is measured against the CAS store (APR-NFR-01).                                                                                                                                                                                          |
| 85  | Copilot (PR comment on 6c7140f, #1)                                                                             | Security: HMAC key loss or rotation would let a re-created author slip past the deny-only check.                                                                                                                                                                                                        | Key lifecycle defined: server-owned key, key IDs on every hash, rotation keeps old keys for comparison, a missing key makes affected records `"unknown"` (fail closed, `identity_key_missing`) (§6.2).                                                                                                                                                                                                                                                |
| 86  | Codex (4996516589)                                                                                              | Security: restore didn't require the predecessor to have been approved, so an author could restore their own off-policy publish.                                                                                                                                                                        | Fifth restore condition: predecessor evidence must be `policy: "required"`, `satisfied: true`; test added (§6.4).                                                                                                                                                                                                                                                                                                                                     |
| 87  | Copilot (PR comment on 6c7140f, #3)                                                                             | Capacity refusal didn't say which mutations stop when the budget is reached.                                                                                                                                                                                                                            | Per-entry history is a bounded ring that never grows the total; only creations and recreations count against the global budget and are refused at it; other mutations keep working (S4).                                                                                                                                                                                                                                                              |
| 88  | Copilot (PR comment on 6c7140f, #2)                                                                             | The ~200-byte history estimate didn't fit the schema.                                                                                                                                                                                                                                                   | Compact history drops contributor logins (≈260 bytes worst case); the budget test measures the worst-case serialized whole object, with RFC 0005 data, against the real limit (§6.5).                                                                                                                                                                                                                                                                 |
| 89  | Copilot (4996598386)                                                                                            | A missing policy resource wasn't distinguished from first initialization.                                                                                                                                                                                                                               | Missing policy is `off` only when no approval history, `head` or required evidence exists; otherwise `required` is enforced and logged (§6.1).                                                                                                                                                                                                                                                                                                        |
| 90  | Copilot (4996598363)                                                                                            | Security: phase-1 data imported into the store could carry forged contributors.                                                                                                                                                                                                                         | S8: imported contributors become sticky `"unknown"`, imported evidence attribution-only; forged-migration test (§6.1).                                                                                                                                                                                                                                                                                                                                |
| 91  | Copilot (4996598436)                                                                                            | Security: an older backend started after enabling could self-publish.                                                                                                                                                                                                                                   | S7: every write is gated on enforcement capability, not only enabling; late-start test (§6.1).                                                                                                                                                                                                                                                                                                                                                        |
| 92  | Copilot (4996598410)                                                                                            | Enabling could capture a stale baseline if an `off` publish committed in between.                                                                                                                                                                                                                       | S6 also serializes the enable's baseline capture with entry writes (§6.1).                                                                                                                                                                                                                                                                                                                                                                            |
| 93  | Copilot (4996598457)                                                                                            | Phase-1 inheritance had no confidential, generation-bound data source.                                                                                                                                                                                                                                  | Inheritance and `draft-from-revision` move to phase 2; phase 1 records the saver only, never trusted for enforcement (§6.2, §12).                                                                                                                                                                                                                                                                                                                     |
| 94  | Copilot (4996598333)                                                                                            | 16 contributors allowed vs 5 stored on the current revision.                                                                                                                                                                                                                                            | Five is a display cap with `contributorCount`; the full set stays in server-owned history and the audit line (§6.5).                                                                                                                                                                                                                                                                                                                                  |
| 95  | Copilot (4996598528)                                                                                            | "Approved by" shown for attribution-only and off-policy publishes.                                                                                                                                                                                                                                      | "Published by" from phase 1; "Approved by" only for evidence that satisfies the rule (§8).                                                                                                                                                                                                                                                                                                                                                            |
| 96  | Copilot (4996598552)                                                                                            | The review log lost its header and rows 1–61 in revision 8.                                                                                                                                                                                                                                             | Restored from 58b5eb3 (a shell redirect truncated the file during the revision-8 rewrite).                                                                                                                                                                                                                                                                                                                                                            |
| 97  | Copilot (4996598476, 4996598504, review of 6c7140f)                                                             | Identity-key lifecycle; approved predecessor on restore.                                                                                                                                                                                                                                                | Already fixed in f7c992e (rows 85, 86).                                                                                                                                                                                                                                                                                                                                                                                                               |
| 98  | Copilot (PR comment on f7c992e)                                                                                 | Security: once a revision is evicted from every bounded history, pasting its text back lets the original author publish it.                                                                                                                                                                             | Per-org authorship Bloom filter of (manifest hash, actor/login/email hash) pairs, never evicted; false positives only refuse more; bounded growth counted against S4; roll-over test (§6.2).                                                                                                                                                                                                                                                          |
| 99  | Copilot (4996673736, review of f7c992e)                                                                         | Security: a draft saved by another server after the preview could publish under the older preview (drafts stored separately in RFC 0007).                                                                                                                                                               | S9: the publish commit fences the draft version atomically with the entry (§6.1).                                                                                                                                                                                                                                                                                                                                                                     |
| 100 | Copilot (4996673748)                                                                                            | Classification route covered only the current revision, but History shows badges too.                                                                                                                                                                                                                   | S5 extended to retained revisions with history-specific rules (§6.1).                                                                                                                                                                                                                                                                                                                                                                                 |
| 101 | Copilot (4996673810)                                                                                            | A two-entry approved-only ring can't attribute or restore all ten History rows, including off-policy ones.                                                                                                                                                                                              | S10: provenance retained for every selectable revision; ring ≥ document history; budgeted (§6.1).                                                                                                                                                                                                                                                                                                                                                     |
| 102 | Codex (4996622211)                                                                                              | Security: automation provenance lost after eviction.                                                                                                                                                                                                                                                    | `(manifestHash, "automation")` marker in the never-evicted filter (§6.2).                                                                                                                                                                                                                                                                                                                                                                             |
| 103 | Codex (4996622214)                                                                                              | Filter growth contradicted S4's promise that edits keep working at capacity.                                                                                                                                                                                                                            | Filters get their own ceiling; at it, publish under `required` fails closed (`authorship_index_full`) while drafts keep working (§6.2).                                                                                                                                                                                                                                                                                                               |
| 104 | Copilot (4996673835)                                                                                            | Phase-1 definition of done didn't list its partial requirements accurately.                                                                                                                                                                                                                             | Phase-1 parts listed per requirement (§12).                                                                                                                                                                                                                                                                                                                                                                                                           |
| 105 | Copilot (4996673775, 4996673789, review of f7c992e)                                                             | Phase-1 inheritance without a data source; laundering after eviction.                                                                                                                                                                                                                                   | Already fixed: inheritance moved to phase 2 in f5b605b (row 93); never-evicted authorship filter in d5f11a9 (row 98).                                                                                                                                                                                                                                                                                                                                 |
| 106 | Codex (4996687446), Copilot (PR comment on 060fe03, #6)                                                         | False positives compound across the Bloom-filter chain until publishing is effectively unavailable.                                                                                                                                                                                                     | Replaced by an exact keyed index, one record per manifest hash (S11, §6.2).                                                                                                                                                                                                                                                                                                                                                                           |
| 107 | Copilot (PR comment on 060fe03, #2)                                                                             | Security: at the filter ceiling, edits and discards went unrecorded, so raising the ceiling couldn't recover.                                                                                                                                                                                           | At the index ceiling every operation that would add a pair is refused (any policy); discards, deletes and reads keep working; nothing is recorded partially (§6.2).                                                                                                                                                                                                                                                                                   |
| 108 | Copilot (PR comment on 060fe03, #3)                                                                             | Security: index checks and updates weren't fenced with draft and publish commits.                                                                                                                                                                                                                       | Index record read and updated in the same transaction or precondition as the commit (S9, S11); two-backend race test (§6.2).                                                                                                                                                                                                                                                                                                                          |
| 109 | Copilot (PR comment on 060fe03, #4)                                                                             | Security: migration didn't seed the index, so imported content escaped after rollover.                                                                                                                                                                                                                  | Imported hashes get `unknownProvenance` records plus phase-1 contributor deny entries; publishing such content needs `legacyContentAck` (§6.2, S8).                                                                                                                                                                                                                                                                                                   |
| 110 | Copilot (PR comment on 060fe03, #5)                                                                             | Security: key loss for evicted authors escaped the fail-closed check.                                                                                                                                                                                                                                   | Every index entry carries its key ID; lookups compute under all key IDs in the record and refuse with `identity_key_missing` if any is unavailable (§6.2).                                                                                                                                                                                                                                                                                            |
| 111 | Copilot (PR comment on 060fe03, #1)                                                                             | Security: enabling on an empty org and then losing the policy fell back to `off`.                                                                                                                                                                                                                       | S12 activation record written atomically with the enable; a missing policy with the record present enforces `required` (§6.1).                                                                                                                                                                                                                                                                                                                        |
| 112 | Copilot (PR comment on 060fe03, #7)                                                                             | Phase-2 gate still said S1–S6.                                                                                                                                                                                                                                                                          | All gates say S1–S12 and name RFC 0007 (#73) (§6.8, §7, §12, §13).                                                                                                                                                                                                                                                                                                                                                                                    |
| 113 | Copilot (4996758287, review of d5f11a9)                                                                         | Security: S2 didn't stop direct user writes to the live manifest bytes or current-revision selection.                                                                                                                                                                                                   | S2 extended to publication fields; direct writes rejected at the storage boundary even with approval fields untouched (§6.1).                                                                                                                                                                                                                                                                                                                         |
| 114 | Copilot (4996758304)                                                                                            | Security: an unreadable policy was treated like an absent one.                                                                                                                                                                                                                                          | Read or decode failures enforce `required` and refuse publishes with `policy_unavailable`; only a successful absent read can mean first initialization (S12 still applies) (§6.1).                                                                                                                                                                                                                                                                    |
| 115 | Copilot (4996758363)                                                                                            | Security: pasting evicted content, then editing it, dropped the original authors.                                                                                                                                                                                                                       | Index hits on any draft write add the record's identities to the draft's contributors, sticky across edits (§6.2).                                                                                                                                                                                                                                                                                                                                    |
| 116 | Copilot (4996758325)                                                                                            | Security: off-policy publishes with unknown contributors left no permanent marker.                                                                                                                                                                                                                      | Any publish of a draft with `"unknown"` sets `unknownProvenance` in the index (imports were seeded in row 109) (§6.2).                                                                                                                                                                                                                                                                                                                                |
| 117 | Copilot (4996758427)                                                                                            | The compact history block dropped writer logins, losing "Written by".                                                                                                                                                                                                                                   | Compact block keeps up to 5 writer logins (~600 bytes), budgeted (§6.5).                                                                                                                                                                                                                                                                                                                                                                              |
| 118 | Copilot (4996758444)                                                                                            | Phase split of tests and requirements.                                                                                                                                                                                                                                                                  | Inheritance and index tests moved to phase 2 in §9; phase-1 parts listed per requirement since row 104.                                                                                                                                                                                                                                                                                                                                               |
| 119 | Copilot (4996758340, 4996758388, 4996758409, 4996758470, review of d5f11a9)                                     | Non-atomic filter updates; compounding false positives; filter-only key IDs; stale S1–S6 gate.                                                                                                                                                                                                          | Already fixed in ce2b582: exact index updated in the same commit (rows 106, 108), key IDs on every index entry (row 110), gates S1–S12 (row 112).                                                                                                                                                                                                                                                                                                     |
| 120 | Copilot (PR comment on ce2b582/3ef4a13, #1)                                                                     | Security: content written and evicted before migration has no index record, so its author could publish it after someone re-enters it.                                                                                                                                                                  | Guarantee scoped to content recorded since `coverageSince` (stored with S12, shown in the README); residual risk T15 documented; test added (§6.2, §7).                                                                                                                                                                                                                                                                                               |
| 121 | Copilot (same comment, #2)                                                                                      | Missing-key refusal code inconsistent (`contributors_unknown` vs `identity_key_missing`).                                                                                                                                                                                                               | Always `identity_key_missing`, checked before `contributors_unknown` (§6.2).                                                                                                                                                                                                                                                                                                                                                                          |
| 122 | Claude (decision)                                                                                               | Ten more findings on phase-2 enforcement (Copilot review of c1b02c7: 4996842758 … 4996842954; Codex 4996778004), all about a phase that depends on RFC 0007 and can't ship before it. The owner was asked to choose between the split and dropping enforcement and hasn't answered.                     | **Narrowed to attribution** in revision 18 (§6.1): enforcement is no longer proposed here, so no enforcement claim ships. The design and S1–S12 move to Appendix A as non-normative input for a follow-up RFC after RFC 0007 is accepted (`RFC backlog` #70), and these findings carry over to it. Phase-2 requirement rows removed from approvals.md. The owner can reverse this.                                                                    |
| 123 | Codex (4996860500, review of 5489a2c)                                                                           | Phase 1 cleared draft contributors on publish and pointed at the deferred server-owned approval history, so retained revisions lost their stable writer and publisher identities.                                                                                                                       | New confidential revision provenance record in RFC 0005's encrypted envelope, written with the publish, pruned with History, cross-checked against the revision, with an authorized read route that returns display fields and per-response person references only (§6.4).                                                                                                                                                                            |
| 124 | Copilot (PR comment 7901212740 #1; 4997058428)                                                                  | The phase-1 `approval` block asserted `policy: "required"`, `satisfied: true` and `approvedBy` although nothing is approved, and couldn't carry unknown writers.                                                                                                                                        | Replaced by an attribution-only `attribution` block (`writers`, `writerCount`, `writersState`, `unknownReason`, `publisher`, `automation`, `candidateHash`, `contentDigest`); approval fields moved to Appendix A.5 (§6.5, T14).                                                                                                                                                                                                                      |
| 125 | Copilot (PR comment 7901212740 #3; 4997058332, 4997058471)                                                      | Enforcement stayed normative outside the appendix: summary, goals, use cases, §6.2 refusals, §6.6 approval state, §7 threats, §8 controls, audit, docs, dependencies, cons.                                                                                                                             | Moved to Appendix A.3, A.5, A.6 and A.7; §1–§14 now describe attribution only, with no policy, route, refusal, classification or control.                                                                                                                                                                                                                                                                                                             |
| 126 | Copilot (PR comment 7901212740 #2; 4996946134)                                                                  | §6.3 required `generation` while §12 excluded it in phase 1, so implementations could produce different digests.                                                                                                                                                                                        | One exact digest schema `v: 1` without `generation`, every key always present (`null` when absent), checked by a fixture file; a later schema must be `v: 2` (§6.3, APR-FR-03).                                                                                                                                                                                                                                                                       |
| 127 | Copilot (4997058452)                                                                                            | No confidential per-revision provenance store in phase 1.                                                                                                                                                                                                                                               | Duplicate of row 123.                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 128 | Copilot (4996946158, 4997058312)                                                                                | A 64-character login bound doesn't bound serialized size; the ~600-byte estimate was wrong, and the budget covered future approval rings.                                                                                                                                                               | Logins bounded to 128 bytes of escaped JSON, cut on a code-point boundary; compact block ≈1.2 KiB at worst; APR-NFR-01 measures the escaped worst case of phase-1 storage, including provenance records, and keeps the representative 200-manifest criterion (§6.2, §6.5).                                                                                                                                                                            |
| 129 | Copilot (4997058249)                                                                                            | Capacity-blocked orgs keep publishing under RFC 0005 but would record nothing, contradicting "attribution for every published revision".                                                                                                                                                                | Such publishes record `writersState: "unknown"`, `unknownReason: "capacity-blocked"` and the publisher's login, display "drafts not recorded", and are tested; the rollout claim is scoped (§6.5, §12).                                                                                                                                                                                                                                               |
| 130 | Copilot (4997058409)                                                                                            | Sequential key IDs can collide when two servers generate keys at once and overwrite each other.                                                                                                                                                                                                         | Key IDs derived from the key material; a key is used only after read-back from the persisted settings; unmatched key IDs reported as not verifiable; concurrent-initialisation test (§6.2).                                                                                                                                                                                                                                                           |
| 131 | Copilot (4997058276)                                                                                            | The APR-SEC-03 scan looked only for prefixes, which keyed hashes don't have.                                                                                                                                                                                                                            | The scan rejects the confidential field names (`actorHash`, `loginHash`, `emailHash`, `keyId`) at any depth and searches settings and every route response for the fixture's known hash values (APR-SEC-03).                                                                                                                                                                                                                                          |
| 132 | Copilot (4997058354)                                                                                            | A restore without a draft had no defined writers and would clear an unrelated pending draft's contributors.                                                                                                                                                                                             | A restore copies the selected revision's attribution (or records `unknown`, `no-provenance`), records the caller as publisher and leaves any pending draft untouched; a `direct` publish adds the caller to the writers; tests (§6.5).                                                                                                                                                                                                                |
| 133 | Copilot (4997058377)                                                                                            | "Use this version" with a legacy conflict side dropped its unknown provenance.                                                                                                                                                                                                                          | Provenance comes from the selected side and is merged with the existing contributors and the caller; an unknown side makes the set unknown; test (§6.2).                                                                                                                                                                                                                                                                                              |
| 134 | Copilot (PR comment 7904019325 #1, review of f4c7643)                                                           | A direct publish (bytes that aren't the stored draft's) credited the pending draft's contributors, who may have written something unrelated.                                                                                                                                                            | Fixed (stricter, honest option): a `direct` publish records `writersState: "unknown"`, `unknownReason: "direct"`, `writers: []` and the caller as publisher; no draft contributor is credited, and §14 decision 3 reverses row 132. RFC 0004's decision 5 already removes this path from phase 1 publishes; it stays defined for builds or stores that still publish request content. Test with an unrelated draft pending (§6.5, §8, §9, APR-FR-06). |
| 135 | Copilot (PR comment 7904019325 #2)                                                                              | 16 draft contributors plus a distinct direct publisher made 17 identities, past the 16-identity bound, with no overflow rule.                                                                                                                                                                           | Fixed: the overflow rule applies to **any** union (a 17th saver or a "Use this version" union): keep the 16 earliest, state `unknown`, reason `overflow`; after row 134 no publish path combines a draft's set with a non-contributor. Tests for a 17th saver and a 10 + 10 union (§6.2, §6.5).                                                                                                                                                       |
| 136 | Copilot (PR comment 7904019325 #3; 4997780885)                                                                  | `unknown` with no known writers (capacity-blocked publish, restore without provenance) was unrepresentable, because `writers` held only known writers and could not be empty; draft storage couldn't keep known contributors next to the unknown marker.                                                | Fixed: drafts store `contributors` (known only, may be empty), `contributorsState` and `unknownReason`; revisions allow `writers: []` with `writerCount: 0` when `unknown`, and `known` always has a writer; malformed combinations read as `unknown`, `legacy`. G3, §2, §6.2, §6.5, APR-FR-02 and APR-FR-06 aligned; RFC 0005's "Use this version" wording amended (RFC 0005 cross-check).                                                           |
| 137 | Codex (4997682475), Copilot (4997780763)                                                                        | The provenance record kept only hashes, so a sixth writer's login was lost once the draft was cleared, and long or reused logins couldn't be paired with person references.                                                                                                                             | Fixed: the record keeps each identity's bounded login as recorded next to its actor hash; the public five are the first five by first write; the read route returns the full set (§6.4, §6.5).                                                                                                                                                                                                                                                        |
| 138 | Copilot (4997780951)                                                                                            | Use case 1 promised audit lines naming writers by login and actor hash, but the audit schema had no logins.                                                                                                                                                                                             | Fixed: audit lines carry each writer's and the publisher's recorded login next to the actor hash, plus `writerCount`, `publicationId` and `provenanceRecorded` (§6.7, APR-FR-07).                                                                                                                                                                                                                                                                     |
| 139 | Copilot (4997780730)                                                                                            | The identity key was to be "read back" from persisted settings, but decrypted secure values arrive only in the request's plugin context; the HTTP read returns `secureJsonFields` only, so another server's winning key can't be read.                                                                  | Correct. **Cut** rather than patched (third finding on the key lifecycle after rows 85 and 130): phase 1 records no keyed login or email hashes and holds no identity key, since nothing in phase 1 reads them; the follow-up defines them on RFC 0007's server-owned store (Appendix A.3). T16 (keys) removed; APR-SEC-01 and APR-SEC-03 aligned (§6.2, §14 decision 6).                                                                             |
| 140 | Copilot (4997780796)                                                                                            | Provenance records in RFC 0005's envelope could push it past `draftsBudget` or `draftsDecodedMax`, newly refusing a restore (or a draft save).                                                                                                                                                          | Fixed: RFC 0005's bound checks run on the envelope without the `provenance` section, then records are evicted oldest first until the envelope fits, and a record that doesn't fit isn't written (`recorded: false`; audit line keeps it). No operation is refused because of attribution; APR-NFR-01 checks the envelope's own bounds separately from REG-NFR-01 (§6.4).                                                                              |
| 141 | Copilot (4997780823)                                                                                            | Two servers publishing identical bytes as the same revision for different callers, or a public-only backup restore, could pair a provenance record with the wrong publication.                                                                                                                          | Fixed: a random `publicationId` is written in the same save to the public block and the record, and a record is used only when RFC 0005's full write identity matches and revision, `candidateHash` and `publicationId` all equal; tests for the race, the partial backup and a stale snapshot (§6.4, T16).                                                                                                                                           |
| 142 | Copilot (4997780852)                                                                                            | The attribution route named RFC 0004's `registry:read`, which is service-account-only, so it couldn't serve human History readers; its user checks were undefined.                                                                                                                                      | Fixed: the route uses RFC 0005's draft-reader rule (users holding any of RFC 0004's four user actions, uncached), with a verified user ID token equal to `PluginContext.User`, the request's org and app access; service accounts are refused. §6.8 no longer claims RFC 0004's route class; RFC 0004 is on hold and unchanged, its route table gains the row when it resumes (§6.4, §6.8, T17).                                                      |
| 143 | Copilot (4997780916)                                                                                            | In RFC 0005's blocked-merge state both envelope and inline drafts can be published, and the org-wide `capacity-blocked` fallback discarded the recorded writers of an envelope draft.                                                                                                                   | Fixed: attribution follows the published source RFC 0005 already requires (`source=`): an envelope draft keeps its recorded writers, an inline draft records `capacity-blocked`; tests for both (§6.5).                                                                                                                                                                                                                                               |
| 144 | Claude (decision)                                                                                               | §14 decision 5 still waited for the owner to confirm the narrowing to attribution; the motivation cited RFC 0001, which is dismissed on `mvp`.                                                                                                                                                          | Decided without waiting (docs/rfcs/README.md): the narrowing stands, as the stricter option. RFC 0001 citation dropped (SEC-FR-01 kept). Convergence: rows 123–133 (11) → 134–143 (10 findings, 4 of them from revision 19's new provenance record). If the next round again finds gaps in §6.4, the provenance record and its route are cut to the follow-up, leaving the public block and audit lines.                                              |
| 145 | Codex (5035711613, 5035858609, reviews of ae05473)                                                              | Removing only the `provenance` section before RFC 0005's bound checks left the draft attribution fields (`contributors`, `contributorsState`, `unknownReason`) in them, so a near-limit draft save whose content fit could be refused because its contributor record was added, contrary to APR-NFR-01. | Fixed (revision 21): RFC 0005's bounds are evaluated on the envelope stripped of **all** attribution; attribution is then shed in a fixed order (provenance oldest first, the written draft's fields, other drafts' fields least recently written first) and always fits by the stripped envelope; a shed draft reads `unknown`, `legacy` (sticky); new near-limit tests (§6.4, T12, APR-NFR-01).                                                     |
