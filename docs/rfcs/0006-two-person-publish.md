# RFC 0006: Two-person publish rule — only a publisher who didn't write a draft can make it live

| Field          | Value                                                                                                                                                                                       |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 7)                                                                                                                                                                          |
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

This RFC adds an **opt-in, per-org approval rule**. When it is `required`:

- the backend records every actor who **contributed** to a draft (every content-changing draft write),
  by a pseudonymous hash of the stable user ID from the verified Grafana ID token, never by login;
- **publishing is the approval**: only a holder of `manifests:publish` who is **not** a contributor may
  publish a draft. They review the exact candidate and its diff through RFC 0004's `publish-preview`,
  and the publish commits exactly those bytes (RFC 0004's `summaryDigest`);
- a draft whose contributors are **unknown** (written by an older build, migrated, restored from an
  unapproved revision) can't be published until it is discarded and recreated;
- a draft written by a **service account** needs a publishing user who explicitly confirms they didn't
  author its source;
- a one-step **rollback** is allowed only to the revision just replaced, within 30 days, if that one was
  itself approved; anything else goes through a draft;
- every revision records its approval evidence; History shows who approved it; a revision that went
  live **outside** the rule is flagged.

The rule is `off` by default, so nothing changes for installs that don't turn it on.

**Trust boundary, stated up front.** Holders of `plugins:write` on the app (org admins by default) can
write the app's settings directly and so bypass every registry control, this one included (RFC 0004
§4, T6). The rule therefore **binds** everyone who reaches the registry through the app backend and
**detects** (§6.7), but cannot prevent, a bypass by a settings administrator. Until RFC 0004 phase 4,
every registry writer also holds `plugins:write` (its §6.7 full-set rule), so in that period the rule is
a **process control among trusted admins, with tamper evidence**. From RFC 0004 phase 4 it is an
enforced control against any single author who is not a settings administrator. The UI and README say
which applies (§8).

## 2. Glossary

- **Actor** — the stable identity of a caller: the immutable user or service-account UID carried by the
  verified Grafana ID token (`sub`), with its org namespace, as RFC 0004 §6.3 obtains it (phase 0 gate,
  §12). Never the login, email or display name.
- **Actor hash** — `ah1:` + the first 32 hex characters of SHA-256 over
  `"entire-actor:v1:" + namespace + ":" + actor`. Stored only in confidential places: drafts'
  contributors (inside RFC 0005's encrypted envelope once it lands) and the encrypted witness (§6.1a).
  Raw actor IDs are never stored or returned, and no hash appears in `jsonData` or in any response.
- **Contributor** — an actor who made a content-changing draft write (§6.2) to the current draft.
- **Unknown contributors** — a draft whose full contributor set can't be established; represented by the
  sticky sentinel `"unknown"` in its contributor list.
- **Candidate** — what a publish would make current: the stored draft, or a revision from history.
- **Content digest** — SHA-256 over the RFC 8785 (JCS) canonical encoding of
  `{v, namespace, name, source, candidateSha256, currentRevision, currentSha256}` (§6.3).
- **Eligible publisher** — under `required`, a user who holds `manifests:publish` (and, before RFC 0004
  phase 4, its full write set), is not a contributor, and is not a service account.
- **Settings administrator** — a holder of `plugins:write` on the app.

## 3. Motivation

1. **Single-person release of server-side egress.** A manifest is code that the Grafana server runs:
   its hosts, paths, SQL and auth placement decide where connection credentials go (SEC-FR-01,
   RFC 0001 §6.5). One compromised or careless account with publish rights can repoint every connection
   that follows a manifest; today's breaking-change confirmation (REG-FR-04) is confirmed by the person
   who made the change.
2. **RFC 0004 made it possible and deferred it.** RFC 0004 §4 lists "a two-person publish rule
   (approver ≠ author)" as a non-goal, and its decision 9 calls publish-by-`etag` "its foundation". The
   `RFC backlog` epic (#70) carries it. Separate author and publisher roles alone still let a publisher
   publish their own work.
3. **Today's attribution can't support four eyes.** `Draft.UpdatedBy` and `Revision.PublishedBy` hold
   the **login** (`pkg/app/app.go`, `write` passes `user.Login`; `pkg/registry/registry.go`). Only the
   last editor is kept, so earlier contributors are lost; and Grafana users can change their own login
   in their profile, so a login comparison is trivially defeated (T1).
4. **Auditors ask "who approved this?"** AUD-FR-04 logs who published; nothing records that anyone else
   looked, or who wrote what was published.

**Expected value.** Who: organisations that run Entire under change control, and their security and
audit reviewers. How: no manifest change reaches production connections unless a publisher who didn't
write it reviewed the exact diff; every revision carries who wrote it and who approved it; out-of-band
changes stand out. How we'd know: the policy-on e2e test shows the author refused and a second user
publishing exactly the reviewed bytes; History shows approvers; in orgs with the rule on,
`max by (namespace) (entire_registry_current_revisions_outside_rule{reason="unapproved"})` stays 0
(§9); no issue reports a publish by a contributor under `required`.

## 4. Goals and non-goals

**Goals**

- G1. With the rule `required`, no draft becomes current unless an eligible publisher who didn't
  contribute to it reviewed and published its exact bytes against the exact current revision. The one
  exception is a bounded rollback to the revision just replaced, which was itself approved (§6.4).
- G2. Identities compare on stable actor IDs from a verified token, never on logins.
- G3. Unknown authorship blocks, never unblocks.
- G4. Evidence: each revision records contributors and approver; each step is audited; a revision that
  went live outside the rule is flagged and counted.
- G5. `off` by default; turning it on or off is a privileged, audited action, and the rule can't turn
  itself off by losing its stored value.
- G6. Fail closed on a missing identity, an unreadable contributor set, a missing policy after it was
  `required`, or a digest mismatch.

**Non-goals**

- Stopping settings administrators. They stay trusted, as for every Grafana app (RFC 0004 §4); this RFC
  detects their bypass (§6.7).
- A separate approve step that someone else then publishes, N-of-M approvals, approver groups or
  per-manifest approvers (alternative 1; per-manifest ownership needs REG-FR-10, backlog item).
- Approval for **delete**: it removes egress rather than adding it, already needs the name typed when
  connections use it (REG-FR-06) and is audited. §14 Q5.
- Approving connection changes (Grafana datasource RBAC) or draft runs (SEC-FR-09, RFC 0004 §6.8).
- Review comments or notifications (AUD-FR-05 may add a publish comment later).

## 5. Use cases

1. **Platform team with change control.** Ana drafts a change to `billing-api` and asks Ben to review
   it. Ben opens the manifest, sees "Waiting for review", the full diff and the summary, and publishes.
   History shows "Published and approved by Ben · written by Ana".
2. **The author tries to publish.** Ana's **Publish** button is disabled with the visible reason "You
   edited this draft. A publisher who didn't edit it must publish it."
3. **The reviewer edits.** Ben fixes a typo before publishing. Ben is now a contributor too; a third
   publisher must publish.
4. **Automation.** A CI service account saves drafts from a Git repository. Ben publishes; the review
   dialog asks him to confirm "I reviewed this change and didn't write its source", because whoever
   controls the CI input is the real author.
5. **Emergency rollback.** Revision 7 breaks dashboards; revision 6 was approved under the rule and was
   replaced two hours ago. Any publisher, Ana included, rolls back to 6 in one step. Restoring revision
   3 needs "Load into editor" and a publish by someone else.
6. **Break glass.** The only other publisher is away during an incident. A settings administrator turns
   the rule off (audited at `warn`, banner shown), publishes, and turns it back on; the revision is
   flagged "Published while the approval rule was off".

## 6. Proposal

### 6.1 Policy (`jsonData.registryPolicy`)

The policy lives in its **own `jsonData` key**, `registryPolicy`, not inside `jsonData.registry`. The
registry backend's settings store already preserves other `jsonData` keys on write
(`pkg/registry/grafana.go`), so builds that know nothing of this RFC keep it intact, and readers see
which rule applies (it isn't confidential):

```json
{
  "registryPolicy": {
    "v": 1,
    "approval": "required",
    "serviceAccountApprovers": false,
    "policyEtag": "p-6f1c…",
    "changedAt": "2026-12-21T10:00:00Z",
    "changedBy": { "login": "ana" },
    "baseline": {
      "billing-api": { "revision": 7, "sha256": "…", "entryGen": "g-91a2…" },
      "orders": { "revision": 3, "sha256": "…", "entryGen": "g-04ce…" }
    }
  }
}
```

- `approval`: `off` or `required`. An unknown value is enforced as `required` and logged at `warn`; the
  settings page shows it as Required with a warning.
- `serviceAccountApprovers` (default `false`): when `true`, a service account that isn't a contributor
  may publish under the rule. Off by default because a service account's input is usually controlled by
  a person (T2).
- `baseline`: for every manifest that has a current revision when the rule is turned on **for the
  first time**, its revision number, the SHA-256 of its stored bytes and the entry's **generation**
  (`entryGen`, a random ID written when an entry is created and never changed, so a deleted and
  recreated name starts a new generation). It is written once, copied into the witness (§6.1a) and the
  activation audit line, and never moved by later off/on toggles. A revision is grandfathered only
  while all three still match; a missing baseline grandfathers nothing (it is never recaptured from
  current content). Changes made while the rule was off, or written directly, are therefore never
  grandfathered (§6.7).
- **Activation marker.** Turning the rule on also writes `ruleMarker: {since, policyEtag}` at the top
  of `jsonData.registry` and `approvalRule: true` on every entry and on every draft written while the
  rule is on. Only `POST policy` with `approval: "off"` removes them. They are the durable evidence
  for the inference below, independent of whether any revision was published under the rule.
- **The rule can't silently turn itself off (G5).** A missing or unreadable `registryPolicy` is `off`
  **only** if no evidence says the rule was on. If the registry's `ruleMarker`, any entry's or draft's
  `approvalRule`, or any revision's `policy: "required"` evidence (§6.5) is present, the backend
  enforces `required` (the witness, §6.1a, is checked first), logs `error` "Approval policy
  missing; enforcing required" once per process per hour, and sets
  `entire_registry_approval_policy{state="required_inferred"}`. Losing the key to a provisioning reload
  or a stale whole-settings write (RFC 0004 §6.7) therefore fails closed. The only way to turn the rule
  off is `POST policy` with `approval: "off"`; its `policy-change` audit line and the stored `off`
  value then stop the inference.
- **Changing the policy:** `POST policy` `{v: 1, approval, serviceAccountApprovers, policyEtag}`
  (`policyEtag: null` when none exists). Route class `access.FullSetAndAppSettings` (new; §6.4): all
  four RFC 0004 user actions **and** `plugins:write` on the app (core check, RFC 0004 §6.3), uncached,
  fail closed. Only someone who could bypass the rule anyway may change it, so the route adds no bypass.
  A stale `policyEtag` is `409`.
- **Provisioning can only tighten the rule.** The witness (§6.1a) is authoritative, so `jsonData` from
  a provisioning file is treated like any other copy:
  - When **no witness exists** and a provisioned `registryPolicy.approval` is `required`, the next
    backend load runs the **same initialization as `POST policy`** inside the locked save path: it
    writes the witness, `baseline`, the markers and `requiresCapability: 2`, and audits a
    `policy-change` with `source: provisioning`. Provisioning is itself the operator's fleet action, so
    there's no confirmation dialog. If `writerVersion` is outdated, enforcement still starts; the
    backend logs `error` "Approval rule enabled by provisioning while older plugin versions may still
    write the registry" and sets `entire_registry_approval_policy{state="required_writers_outdated"}`
    until every writer reports phase 1+. Anything an old writer publishes meanwhile is flagged Not
    approved (§6.7).
  - A provisioned `off`, or any value that differs from an existing witness, is stale: the witness is
    enforced and `error` is logged. Turning the rule off is possible only through `POST policy`.
  - The README tells provisioned installs that the provisioning file can switch the rule on but never
    off.
- **Replicas that can't enforce refuse instead of publishing.** A recorded `writerVersion` proves only
  that one writer was upgraded, so the rollout doesn't rely on it alone:
  - **Phase 1 ships the refusal half of enforcement.** Every phase-1 build reads `registryPolicy`,
    `ruleMarker` and `approvalRule`; when any says the rule is (or may be) on, and the build can't
    enforce it, every publish, restore and Add samples publish is refused with `503`
    `approval_rule_needs_upgrade` and nothing is written. Phase-1 builds also read the witness
    (§6.1a), so a stale or provisioned `jsonData` can't hide the rule from them. Policy writes also carry
    `requiresCapability: 2`; a build whose capability is lower refuses the same way. An authorized
    disable (`POST policy` with `off`) removes `requiresCapability`, the markers and the witness's
    `required` state in the same save, so the turn-off-before-downgrade procedure (§12) leaves phase-1
    builds publishing normally; a test disables and then publishes on a phase-1 build.
  - **Pre-phase-1 builds can't be gated by data** (they don't read these fields). `POST policy` refuses
    `required` with `409` `writers_outdated` while `writerVersion` is absent or older than phase 1, and
    the confirmation asks the administrator to confirm that every Grafana server runs the new plugin
    version. Anything an old replica still publishes carries no evidence and is flagged **Not
    approved** (§6.7), so a mistaken rollout is detected, not silent.
  - Phase 1 must have shipped in a release before phase 2 (§12).
  - A whole-registry save by a pre-phase-1 build strips contributors, evidence and markers from
    **every** entry, not only the one it edits. The result fails closed: drafts read as `"unknown"`
    (§6.2), and the witness (§6.1a), which that save doesn't touch, still says the rule is on. Approval
    history survives in the witness (`approved`, `head`): rollback (§6.4) and classification (§6.7)
    read it, not `jsonData`, so they keep working, and the next phase-1+ write **repairs** the public
    evidence and markers from the witness (audited as `evidence-repaired`). What's lost for good is
    public evidence of revisions older than the witness's last 11 per manifest; the downgrade guidance
    (§12) says so.
- **One locked path for policy and registry writes.** `POST policy` runs inside the registry
  service's process-shared load-modify-save (`Service.update`'s mutex, `pkg/registry/service.go`):
  loading settings, checking `policyEtag`, computing `baseline`, writing `registryPolicy`, the markers
  and the witness happen in one save, serialized with every draft, publish, restore and delete in the
  process. Across replicas the remaining window is RFC 0004 §6.7's; the witness closes it for the
  policy itself (§6.1a). A test interleaves a policy change with a draft save in one process and
  asserts neither is lost.

### 6.1a Witness (`secureJsonData.registryApprovalPolicy` and `secureJsonData.registryApprovalWitness`)

`jsonData` is replaceable by any whole-settings write: a stale save from another replica (A reads
`off`, B enables `required`, A writes its old settings back), an older build, or a provisioning reload.
None of those carries `secureJsonData`, which Grafana keeps when a settings write omits it
(`pkg/registry/grafana.go`'s `SaveSettings` sends only `enabled` and `jsonData`; phase 0 confirms the
keep-on-omit behaviour on the Grafana matrix and on a provisioning reload). So the rule's
authoritative state lives in encrypted values the browser can't read and stale `jsonData` writes can't
revert. It is split into **two secure keys with different writers**, because Grafana's settings store
has no conditional write across replicas (RFC 0004 §6.7):

- **`registryApprovalPolicy`** — the rule's state. Written **only** by `POST policy` and the
  provisioning bootstrap (§6.1); no publish, restore, delete or draft write ever sends it. So a stale
  publish on replica A can't write back an old `off` after replica B enabled the rule: A's save doesn't
  carry this key, and Grafana keeps it (phase 0 confirms that a settings write naming one secure key
  keeps the others). Two concurrent policy changes on different replicas are both settings-administrator
  actions; the later save wins, both are audited, and the reconciliation shows the order.

```json
{
  "v": 1,
  "approval": "required",
  "policyEtag": "p-6f1c…",
  "since": "…",
  "baseline": { "billing-api": { "revision": 7, "sha256": "…", "entryGen": "g-91a2…" } }
}
```

- **`registryApprovalWitness`** — approval history and the latest authorized state, written by every
  publish, restore and delete under the rule:

```json
{
  "v": 1,
  "approved": {
    "billing-api": [
      {
        "revision": 9,
        "candidateSha256": "…",
        "publisherHash": "ah1:b07c…",
        "contributorHashes": ["ah1:3c9e…"],
        "complete": true,
        "automation": false,
        "evidenceSha256": "…",
        "publicEvidence": {
          "kind": "publish",
          "policy": "required",
          "satisfied": true,
          "approvedBy": { "login": "ben", "kind": "user" },
          "contributors": [{ "login": "ana", "kind": "user" }],
          "contributorCount": 1,
          "automationAck": false
        }
      }
    ]
  },
  "head": { "billing-api": { "seq": 42, "revision": 9, "candidateSha256": "…", "entryGen": "g-91a2…" } }
}
```

- **Written** only by the app backend. `registryApprovalPolicy` as above. `registryApprovalWitness` by
  every publish or restore under the rule (`approved`: the last 11 approved revisions per manifest, with up to
  5 contributor hashes each and `complete: false` when there were more; `evidenceSha256` is the
  SHA-256 of the JCS encoding of the revision's whole public `approval` block, so approver, contributor
  logins and `automationAck` are bound too; `publicEvidence` is a copy of that block, so the repair of
  §6.1 can rebuild the public evidence exactly after an older writer strips it). `head` is the latest **authorized** current state per
  manifest — every publish, restore and delete through the backend updates it, with a `seq` that only
  grows (a delete records `revision: 0`). Phase 0 also confirms that a
  `secureJsonData` write of one key keeps the other keys (RFC 0005's `registryDrafts`).
- **Cross-replica lost updates of `registryApprovalWitness`** are RFC 0004 §6.7's race and fail
  closed: a stale witness save can drop another replica's newer `head` or `approved` entry, which makes
  that manifest's current revision read as `stale_replay` (a false alarm) or its rollback unavailable,
  never an approval that didn't happen. The next publish of that manifest repairs `head`. The
  `stale_replay` warning says "This may be a lost update between Grafana servers; republish to
  confirm." REG-FR-10's compare-and-swap store removes the race; a test interleaves publishes of two
  manifests on two backends and asserts the outcome is only ever stricter.
- **Effective policy** is `registryApprovalPolicy`'s state. A `registryPolicy` whose `policyEtag`
  differs from it, or a missing one, is a stale or replaced copy: the backend enforces the witness, logs
  `error` "Approval policy in settings doesn't match the stored rule; enforcing the stored rule", sets
  the policy gauge to `required_inferred`, and rewrites `registryPolicy` on the next registry write. The
  `jsonData` markers and revision evidence above remain as a second line when the witness itself is
  missing (for example on an install where phase 0 finds provisioning drops it).
- **No replay.** A current revision is authorized only if it equals the witness's `head` for that
  manifest (revision, `candidateSha256`, entry generation). Writing back an older, genuinely approved
  snapshot of `jsonData` — whose bytes, predecessor and audit line all match — therefore shows as
  `stale_replay`, Not approved, however old it is. Reconciliation (§6.7) also checks that the latest
  audit line per manifest matches `head`.
- **Restore** is checked against `approved` (§6.4), not against the colocated `candidateSha256`, so
  rewriting a history revision together with its evidence in `jsonData` doesn't make it restorable.
- **Inheritance** of authorship (§6.2) reads publisher and contributor hashes from `approved`, so
  published `jsonData` evidence needs no actor hashes (§6.5).
- **Boundary.** A settings administrator can still overwrite the witness (Grafana lets them write,
  though not read, secure fields); that stays inside the trust boundary (§1) and is visible as a
  `policy-change`-free change of state in the reconciliation (§6.7). Turning the rule off through
  `POST policy` is the only path the backend itself takes.
- **Budget.** `registryApprovalPolicy` is small (the baseline is ~150 bytes per manifest).
  `registryApprovalWitness` holds at most 11 entries per manifest of about 600 bytes with
  `publicEvidence`; 200 manifests stay under 1.3 MiB before encryption, separate from RFC 0005's
  envelope. Phase 0 measures Grafana's largest accepted secure value; if it is lower, `approved` keeps
  fewer entries per manifest (at least 2, so `history[0]` rollback always works) and the README states
  it. APR-NFR-01's test measures both values.

### 6.2 Contributors (draft-side data)

The draft (in `jsonData.registry` today, in RFC 0005's encrypted envelope once that lands) gains a
server-written field:

```json
"contributors": [
  {
    "actorHash": "ah1:3c9e…",
    "login": "ana",
    "loginSha256": "…",
    "emailSha256": "…",
    "kind": "user",
    "at": "…"
  }
]
```

- **Content-changing draft writes** add the caller: `draft` (create and edit), `draft-from-revision`
  (below), each sample of Add samples, and RFC 0005's "Use this version" for a conflict. Nothing
  else changes the set; `publish-preview` and `publish` don't. The set is cleared only by publish or
  discard. It is recorded whatever the policy, so turning the rule on mid-draft has full information.
- **Unknown is sticky (G3).** A draft whose `contributors` is missing, `null`, empty or undecodable is
  treated as containing `"unknown"`, and the next write stores `"unknown"` explicitly; only publish or
  discard removes it. This covers drafts saved before this RFC, drafts touched by an older replica that
  dropped the field, and drafts moved in by RFC 0005's migration or conflict paths. A draft with
  `"unknown"` can't be published under `required`, by anyone (`409` `contributors_unknown`: "Nobody can
  tell who wrote this draft, so it can't be published under the approval rule. Discard it, then
  recreate it — the person who recreates it becomes its author, and another publisher can publish
  it."). The UI never suggests that another publisher can clear it. Re-saving does **not** clear it: a
  re-save by Ben would otherwise make Ana, the real author, eligible.
- **Inherited authorship, decided on the server.** Provenance never comes from the client:
  - **`POST manifests/{name}/draft-from-revision`** `{v: 1, etag, revision}` (`drafts:write`,
    conflict-checked like `draft`) copies the stored revision into the draft on the server and adds
    that revision's publisher and contributors from the witness's `approved` list (§6.1a), or
    `"unknown"` when the revision isn't there or its entry is `complete: false`. The History tab's
    "Load into editor" calls it before any local edit.
  - **Byte matching on every draft write.** After normalisation (`validManifest`), if the saved
    content's manifest hash (§6.3) equals any revision in the entry's history or current (or any `approved` entry in
    the witness), the draft inherits that revision's authorship the same way. Pasting an old
    revision's text into an ordinary save therefore can't launder its author.
  - RFC 0005's "Use this version" adds `"unknown"`, since a conflict copy carries only an `updatedBy`
    login.
- **Bounds.** At most **16** distinct contributors are stored; logins are stored truncated to 64
  characters (comparisons use the full-value hashes, §6.4). Dropping an actor would make them eligible
  to publish their own work (T4), so overflow never drops anyone:
  - under `required`, a write by a 17th distinct actor is refused `409` `too_many_contributors` ("Too
    many people have edited this draft. Publish or discard it first."); discarding is still allowed,
    and reaching the cap logs `warn`;
  - under `off`, the save succeeds (the rule's off-policy behaviour stays unchanged) and the draft
    gains a sticky `"unknown"`, so it can't be published if the rule is turned on before it is
    published or discarded; a test covers overflow while off, then enabling.
- **Identity.** The actor comes from the verified ID token (RFC 0004 §6.3), never from the request
  body, `X-Grafana-User` or the plugin-context login. `kind` is `user` or `service-account` from the
  token's subject type. `login` is display-only.
- **Confidentiality.** Contributors reveal that a draft exists and who works on it, so they are draft
  data: once RFC 0005 lands, only draft readers see them. Enforcement (phase 2) needs RFC 0005's
  migration **completed for the org**: while an org is capacity-blocked or still has inline drafts in
  `jsonData` (RFC 0005 §6.7), `POST policy` refuses `required` with `409` `drafts_not_private`, and an
  already-enabled rule refuses draft publishes with the same code until migration completes. Phase 1
  recording before RFC 0005 puts actor hashes and logins in the org-readable draft, which is readable
  in full anyway (`updatedBy` already exposes the last login today); raw IDs are never stored.

### 6.3 Content digest

`contentDigest = "sha256:" + hex(SHA-256(JCS({"v": 1, "namespace": <org namespace>, "name": <manifest>,
"source": "draft" | "revision:<n>", "candidateSha256": <manifest hash of the candidate>,
"currentRevision": <n or 0>, "currentSha256": <manifest hash of the current revision, or "">})))`.

- **Manifest hash.** Every SHA-256 of a manifest in this RFC (`candidateSha256`, `currentSha256`,
  `baseline.sha256`, `head.candidateSha256`, byte matching) is the hex SHA-256 of the **RFC 8785 (JCS)
  encoding of the parsed manifest JSON**, never of the stored text. Grafana stores `jsonData` as JSON
  and may re-serialize it (key order, whitespace), and RFC 0005 moves drafts between a gzip envelope and
  `jsonData`; a raw-byte hash would then report `evidence_mismatch` or block a rollback with no content
  change. A test round-trips the settings document through Grafana's API with reordered keys and
  asserts every hash is stable. Numbers are hashed as JCS serializes them; manifests that rely on
  integer precision beyond IEEE-754 doubles are a known limit (#68).

- Computed from **stored** bytes inside the publish write, so it records exactly what went live over
  what; it goes into the revision's evidence and the audit line, where the reconciliation of §6.7 joins
  them.
- `candidateSha256` alone is also stored, so a later rollback can check that a history revision's bytes
  are still the approved ones (§6.4).
- RFC 0004's `summaryDigest` still binds the preview the publisher saw to the bytes committed; this
  digest is the durable evidence, not a second preview check.

### 6.4 Routes and checks (app backend, `pkg/app/app.go`)

| Endpoint                                | Change                                                                           | Route class                               |
| --------------------------------------- | -------------------------------------------------------------------------------- | ----------------------------------------- |
| `POST manifests/{name}/publish-preview` | response gains `approval` (§6.6)                                                 | `manifests:publish` (RFC 0004, unchanged) |
| `POST manifests/{name}/publish`         | body gains optional `automationAck: true`; rule enforced in the write            | `manifests:publish` (RFC 0004, unchanged) |
| `POST policy`                           | new: `{v: 1, approval, serviceAccountApprovers, policyEtag}`                     | `access.FullSetAndAppSettings` (new)      |
| `GET policy`                            | new: the policy and its effective state (`off`, `required`, `required_inferred`) | `access.AnySignedInUser`                  |

RFC 0004's route-table test is extended to pin the new class and to assert `POST policy` is its only
member.

**Publish of a draft under `required`.** After RFC 0004's checks (actions, `etag`, `summaryDigest`),
inside the same write, the backend refuses — nothing is written — if:

1. the caller's actor hash is among the contributors: `403` `publisher_is_contributor`;
2. the contributors include `"unknown"`: `409` `contributors_unknown`;
3. the caller is a service account and `serviceAccountApprovers` is `false`: `403`
   `publisher_not_eligible`;
4. any contributor is a service account and the caller is **not a user**: `403`
   `automation_needs_user_publisher` — automation-written content always needs a person, whatever
   `serviceAccountApprovers` says;
5. any contributor is a service account and the body lacks `automationAck: true`: `409`
   `automation_ack_required` (the UI then shows the confirmation of §8);
6. the org's drafts aren't private yet (RFC 0005 migration incomplete): `409` `drafts_not_private`;
7. **defence in depth (deny-only):** the SHA-256 of the caller's full login, or of their email, after
   Unicode NFC normalisation and lower-casing, equals a `loginSha256` or `emailSha256` recorded for any
   contributor: `403` `publisher_is_contributor`. Contributors store these hashes of the **full**
   values (the 64-character `login` is display-only), so a long login can't slip past by truncation. This can only refuse, never allow, so it can't
   weaken G2; it catches an author re-created under a new UID (T1b).

The caller's own permissions come from their own ID token (RFC 0004's checker), so no third party's
grants are ever looked up. The rule's checks use only data read inside the write; no authorization call
runs under the write lock beyond what RFC 0004 already does.

**Restore under `required`** (`{v: 2, etag, revision, summaryDigest}`, RFC 0004): allowed in one step
only if **all** hold, otherwise `409` `approval_required_for_restore` ("Load this revision into the
editor; another publisher must publish it."):

- `revision` is `history[0]` — the revision the current one replaced;
- it became non-current at most **30 days** ago (the current revision's `publishedAt`);
- the witness's `approved` list (§6.1a) holds that revision number for this manifest, and SHA-256 of
  its stored bytes equals the witness's `candidateSha256`. The colocated `jsonData` evidence isn't
  trusted for this, so rewriting a history revision together with its evidence fails here (T7b);
- the caller passes the same eligibility gate as a publish except the contributor checks: a service
  account restores only with `serviceAccountApprovers: true`, and never a revision whose witness
  entry has `automation: true` (any service-account contributor; a missing flag reads as `true`), so
  compacted history can't hide automation provenance.

Any eligible publisher may do it, contributor or not, because rollback speed matters in an incident
and the content was approved before. The new current revision records `{kind: "restore", restoredFrom: n,
satisfied: true, candidateSha256, contentDigest, originalApprovedBy}` and is audited as
`restore-approved`.

**Add samples under `required`.** Each sample is saved as a draft by the caller; the publish step is
skipped, and the result lists them as "Saved as drafts. Another publisher must publish them." Add
samples never publishes a draft it didn't just create, so one bulk confirmation can't stand in for a
review of someone else's draft.

**`off`.** Publish and restore behave as in RFC 0004; contributors are still recorded, and each revision
records `policy: "off"`.

### 6.5 Revision evidence (`Revision`, `pkg/registry/registry.go`)

```json
"approval": {
  "v": 1,
  "kind": "publish",
  "policy": "required",
  "satisfied": true,
  "approvedBy": { "login": "ben", "kind": "user" },
  "contributors": [{ "login": "ana", "kind": "user" }],
  "contributorCount": 1,
  "automationAck": false,
  "candidateSha256": "…",
  "contentDigest": "sha256:…"
}
```

- Under `required`, the publisher is the approver, so `approvedBy` is the publisher. `satisfied` is
  `true` only when the rule was `required` (set or inferred) and every check of §6.4 passed. Under
  `off`, `satisfied` is `false` and `approvedBy` is absent.
- Published evidence carries **logins only**, no actor hashes: `jsonData` is returned verbatim by
  Grafana's settings API, so nothing the app scrubs from its own responses can hide it. Identity
  comparisons use the witness (§6.1a).
- **Compact history.** The current revision keeps the full block (at most 5 contributors,
  `contributorCount` for the full count; the full set goes to the audit line). When a revision moves
  into `history`, its block shrinks to `{v, kind, policy, satisfied, approvedBy.login,
contributorCount, candidateSha256}` (about 200 bytes), so evidence adds about 450 KiB for 200
  manifests with full history rather than about 2.6 MiB. APR-NFR-01 measures this with the bundled
  samples; if REG-NFR-01's budget still can't be met, the supported capacity under the rule is stated
  lower in the README until REG-FR-10.
- `PublishedBy` (login) stays for compatibility.

### 6.6 What the UI receives

`publish-preview`'s response, and the draft read the UI already makes (the registry today; RFC 0005's
`GET manifests/{name}/draft` and `GET drafts` once it lands), gain a server-computed `approval` block:

```json
"approval": {
  "policy": "required",
  "state": "waiting",
  "contributors": [{ "login": "ana", "kind": "user" }],
  "contributorsKnown": true,
  "automation": false,
  "callerIsContributor": true,
  "canPublish": false,
  "reason": "publisher_is_contributor"
}
```

`state` is `waiting`, `unknown_contributors` or `off`. `canPublish` and `reason` come from the same
function the publish route uses; a test asserts both agree for every row of the §9 decision table. No
actor IDs or hashes appear anywhere in `jsonData` or in any app resource response (`GET policy`
included); drafts' contributor hashes leave the server only inside RFC 0005's encrypted envelope. A
test scans every app route's response and the settings document for `ah1:`, `user:` and
`service-account:` values.

### 6.7 Detecting changes outside the rule

Settings administrators can still write `jsonData.registry` directly. The app makes that visible:

- **Checked on a timer, not only on writes.** The registry service loads the registry only for writes
  today, and the UI reads settings straight from Grafana. Each app backend process therefore re-reads
  the registry with its service account every **60 s**, independent of request traffic, and on every
  write. `entire_registry_evidence_check_last_success_timestamp_seconds` and
  `entire_registry_evidence_check_failures_total` expose freshness; detection latency is at most two
  minutes after a direct write. Alerts aggregate with `max by (namespace)` over the last 2 minutes and
  require a fresh timestamp, so a replica that stopped refreshing can't hold a stale value.
- **Evidence is checked against the bytes, not trusted.** On each registry load the backend
  recomputes, for every current revision, SHA-256 of its stored bytes and compares it with the
  evidence's `candidateSha256`, and recomputes `contentDigest` from the stored current bytes and
  `history[0]` (the revision it replaced; none for a first publish) plus the entry name and namespace.
  Evidence that doesn't match is treated as absent (`reason="evidence_mismatch"`).
- **Classification**, in this order, under `required` (set or inferred): if the witness has a `head`
  for the manifest and the current revision isn't it → `stale_replay` — checked first, so writing back
  the first-enable snapshot after a later approved publish can't hide behind the baseline; then, no
  or any evidence, and revision number, manifest hash and entry generation all equal to the
  first-enable `baseline` with no `head` newer than it → **Before approval rule** (`before_rule`) —
  checked before `rule_off`, because phase 1 records `policy: "off"` on every publish before the rule
  is ever enabled; evidence `policy: "off"` on a revision newer than the
  baseline → **Published while the rule was off** (`rule_off`); matching `satisfied: true`
  evidence that the witness confirms — the current revision equals its `head`, and its `approved` list
  holds the revision with the same `candidateSha256` and `evidenceSha256` (so approver, contributors
  and `automationAck` shown in History are bound, not just the bytes) → approved; anything else →
  **Not approved**
  (`unapproved` or `evidence_mismatch`). Each registry load in each
  process recomputes
  `entire_registry_current_revisions_outside_rule{reason="unapproved"|"evidence_mismatch"|"stale_replay"|"before_rule"|"rule_off"}`
  (org namespace label only; aggregate with `max by (namespace)`, since every replica reports the same
  org) and logs one `warn` per entry per process per hour for `unapproved` and `evidence_mismatch`.
- Forged evidence written directly can hide this. Only a settings administrator can write it, and the
  backend's own audit lines can't be produced by a settings write: every `satisfied: true` revision has
  a matching `publish` or `restore-approved` audit line with the same manifest, revision number and
  `contentDigest`, and that digest must equal the one recomputed from the **stored** bytes (above), so
  swapping a current revision's bytes under old evidence can't reuse a legitimate audit line. The
  README gives
  the Loki reconciliation query and states that plugin logs must be shipped and retained for this
  evidence to hold.

### 6.8 Interaction with other RFCs

- **RFC 0004 (#69).** Uses its checker and verified actor, uncached write checks, `publish-preview` with
  candidate display, `summaryDigest` and publish-by-`etag`. Adds the route class
  `FullSetAndAppSettings`; adds no RBAC action (the closed set stays six). This RFC's phase 0 adds one
  question to RFC 0004's spike (§12).
- **RFC 0005 (#71).** `contributors` is draft data and moves with drafts into the encrypted envelope.
  RFC 0005's migration and re-import paths (its §6.7) must carry `contributors` unchanged; anything
  that can't is `"unknown"` by §6.2's rule, so a gap fails closed. Enforcement (phase 2 here) needs RFC
  0005 phase 1, so contributor data is confidential when the rule is on (§12).
- **RFC 0001 (#61).** Its destination-change confirmation for connection editors is orthogonal: a
  publish needs both.

## 7. Security considerations

**Assets:** what goes live in published manifests (egress of connection credentials, queries against
production databases); the integrity of approval evidence; who works on unpublished drafts.
**Actors:** authors and publishers (RFC 0004 roles), settings administrators (`plugins:write`), service
accounts and whoever controls their input, viewers.

| #   | Threat                                                                                                                   | Mitigation                                                                                                                                                                                                                        | Requirement           |
| --- | ------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- |
| T1  | An author renames their login, or two users share a name                                                                 | Identity is the token's immutable UID (phase 0 gate) via actor hash; logins are display-only.                                                                                                                                     | APR-SEC-01            |
| T1b | An author's account is deleted and re-created (new UID) to become eligible                                               | Deny-only check refuses a publisher whose current login or email matches a recorded contributor's.                                                                                                                                | APR-SEC-01            |
| T2  | An author publishes through a service account, or has a service account write the draft and then publishes it themselves | Service accounts aren't eligible publishers by default; a draft with a service-account contributor needs an explicit `automationAck` from the user, recorded and audited; README: whoever controls automation input is an author. | APR-FR-04, APR-SEC-04 |
| T3  | The draft or current revision changes between review and publish                                                         | RFC 0004's `summaryDigest` binds the previewed bytes; any change is `409` `preview_stale`. The new revision records `contentDigest`.                                                                                              | APR-FR-03             |
| T4  | Contributor loss makes an author eligible (truncation, older replica, migration, re-save of a legacy draft)              | Contributors are never dropped: a 17th distinct actor is refused; missing, empty or undecodable sets are a sticky `"unknown"` that only publish or discard clears; enabling needs every writer on a phase-1 build.                | APR-FR-02, APR-SEC-02 |
| T5  | An author loads an old revision they wrote into the editor and has it published as someone else's work                   | "Load into editor" inherits the revision's publisher and contributors, or `"unknown"` when incomplete.                                                                                                                            | APR-FR-02             |
| T6  | The policy disappears (provisioning reload, stale whole-settings write, older build) and the rule turns off unseen       | Separate `registryPolicy` key preserved by every build; a missing policy with `required` evidence is enforced as `required`, logged at `error` and exposed in a gauge; only `POST policy` turns it off.                           | APR-FR-01, APR-OBS-01 |
| T7  | One-step restore republishes old or unreviewed content (e.g. a revision whose vendor domain has since lapsed)            | Only `history[0]`, within 30 days, with `satisfied: true`; anything else needs a draft and another publisher.                                                                                                                     | APR-FR-05             |
| T7b | A history revision is rewritten directly while keeping `satisfied: true`, then restored by a publisher                   | Restore checks SHA-256 of the stored bytes against the recorded `candidateSha256`.                                                                                                                                                | APR-FR-05             |
| T8  | The rule is turned off to self-publish                                                                                   | Only settings administrators (who can bypass anyway) can turn it off; `policy-change` at `warn`, banner, revisions marked `policy: "off"` and counted as `rule_off`.                                                              | APR-FR-01, APR-FR-07  |
| T9  | A settings administrator writes a revision or forges evidence directly                                                   | Not preventable (trusted). Detected: unapproved current revisions flagged and counted; forged evidence has no matching backend audit line; reconciliation documented.                                                             | APR-FR-06, APR-OBS-01 |
| T10 | Contributor data reveals draft authors or user IDs to non-readers                                                        | Only actor hashes and logins are stored; enforcement ships with RFC 0005 (drafts confidential); responses never contain actor hashes.                                                                                             | APR-SEC-03            |
| T11 | Race between a draft save and a publish across replicas                                                                  | Publish checks `etag` and `summaryDigest` inside the write; the cross-replica window is RFC 0004 §6.7's (full-set rule until REG-FR-10); a lost contributor reads as `"unknown"` at worst.                                        | APR-SEC-02            |
| T12 | Registry and envelope growth from evidence                                                                               | ≤ 16 contributors per draft, logins ≤ 64 characters, ≤ 5 contributors per history revision; budget tests against REG-NFR-01 and RFC 0005's envelope limits.                                                                       | APR-NFR-01            |
| T13 | A contributor cap used to lock others out of a draft                                                                     | Discarding stays possible at the cap; reaching it logs `warn`; any non-contributing publisher can still publish the draft.                                                                                                        | APR-FR-02             |
| T14 | A stale whole-settings save from another replica writes an old `registryPolicy: off` back after the rule was enabled     | Authoritative state in the `secureJsonData` witness, which `jsonData` writes don't carry; mismatching `policyEtag` → witness enforced, `error` logged; policy writes share the registry's locked save path.                       | APR-FR-01             |
| T15 | An old revision's text is pasted into an ordinary draft save to drop its author                                          | Byte matching on every draft write inherits the matching revision's authorship; `draft-from-revision` does it server-side.                                                                                                        | APR-FR-02             |
| T16 | A direct write rewrites a grandfathered pre-rule revision, or deletes and recreates the entry                            | Baseline binds revision, stored-byte SHA-256 and entry generation; any mismatch is `evidence_mismatch`.                                                                                                                           | APR-FR-06             |
| T18 | An older, genuinely approved `jsonData` snapshot is written back to undo later releases                                  | The witness's monotonic `head` per manifest is the latest authorized state; anything else is `stale_replay`.                                                                                                                      | APR-FR-06             |
| T19 | Approval metadata (approver, contributors, `automationAck`) rewritten while bytes stay genuine                           | `evidenceSha256` in the witness binds the whole public evidence block; mismatch is `evidence_mismatch`.                                                                                                                           | APR-FR-06             |
| T20 | An author re-created with the same long login evades a truncated comparison                                              | Deny-only check compares hashes of the full normalised login and email.                                                                                                                                                           | APR-SEC-01            |
| T17 | Contributor data is published while an org's drafts are still in `jsonData` (RFC 0005 capacity-blocked)                  | `required` refused, and draft publishes refused, with `drafts_not_private` until the org's migration completes.                                                                                                                   | APR-SEC-03            |

Nothing here weakens an existing control: the `off` path is RFC 0004's behaviour plus recording, and
every new failure mode refuses the publish rather than allowing it.

## 8. UX

All components from `@grafana/ui`; copy in sentence case, no jargon ("review", "approve", not
"four eyes").

- **App configuration → Registry → "Approval rule"**, shown when `GET capabilities` (RFC 0004 §6.6)
  reports `plugins:write` on the app and the full registry set: a `RadioButtonGroup` (`Off` /
  `Required`) in a `Field` described "Only a publisher who didn't edit a draft can publish it", a
  `Checkbox` "Service accounts can publish under this rule" (disabled while Off), and an `Alert`
  (`info`): "People who can change this app's settings can bypass the rule. Changes made that way are
  flagged." Before RFC 0004 phase 4 the Alert adds: "Today everyone who can edit manifests can also
  change these settings." Turning it off opens a `ConfirmModal` ("Turn off the approval rule? Authors
  can then publish their own drafts."). A stored unknown value shows Required plus an `Alert`
  (`warning`); an inferred rule shows "The approval rule is on because its setting was lost. Save it to
  confirm."
- **Badges** (Manifests list, header): state words only — `Waiting for review`, `Not approved`,
  `Before approval rule`; the reason is visible text in the header (not only a tooltip) and a
  `Toggletip` in the list, which keyboard and screen-reader users can open.
- **Publish:** RFC 0004's review `Modal` (full diff and summary) gains an approval section. A
  contributor sees **Publish** disabled (`aria-disabled`, reason in text): "You edited this draft. A
  publisher who didn't edit it must publish it." A non-contributor sees "Publishing approves this
  change." For a draft written by a service account, a required `Checkbox`: "I reviewed this change
  and didn't write its source." Unknown contributors: an `Alert` (`warning`) with a **Discard draft**
  action.
- **History tab:** new columns "Written by" (first contributors and "+N") and "Approved by"; `Badge`s
  `Published while rule was off`, `Before approval rule`, `Rollback`.
- **Errors** map each refusal code to one string; a `409` `preview_stale` reloads the draft with "This
  draft changed. Review it again."

## 9. Observability, testing and docs

**Audit (AUD-FR-04 extended).** Publish lines add `approvalPolicy`, `approvedBy` (login and actor hash),
`contributors` (all actor hashes and kinds), `automationAck`, `candidateSha256` and `contentDigest`. New
actions: `policy-change` (`warn` when turning off; `source: api|provisioning`), `restore-approved`,
`publish-refused` (`info`, with the refusal code). Never manifest contents (AUD-NFR-02); never-published
names follow RFC 0005.

**Metrics** (app backend, org namespace label only):

- `entire_registry_publish_refusals_total{reason}` — the refusal codes of §6.4;
- `entire_registry_current_revisions_outside_rule{reason}` — gauge, recomputed on each registry load;
- `entire_registry_approval_policy{state="off"|"required"|"required_inferred"}` — gauge (1 for the
  active state), so operators can alert on `required_inferred`.

**Tests.**

- Go decision table (one function shared by publish and the UI block): contributor publishes; other
  user publishes; reviewer edited then publishes; unknown contributors (missing, `null`, empty,
  undecodable, legacy then another user's save, new-build save then old-build save then new-build
  save); 17th contributor; service-account contributor with and without `automationAck`; service
  account publisher with the flag off and on; login renamed (still a contributor); re-created user with
  the same login (refused); load into editor of an approved, an unapproved and an over-5-contributor
  revision; restore of `history[0]` within and after 30 days, of `history[1]`, of a revision whose
  bytes no longer match `candidateSha256`; unknown policy value; missing policy with and without
  `required` evidence.
- Go: a direct settings write that removes `registryPolicy` keeps the rule enforced, including before
  any approved publish (marker only) and after every evidence-carrying entry is deleted (registry
  `ruleMarker`); a phase-1 build with the rule on refuses publish with `approval_rule_needs_upgrade`;
  a current revision whose bytes were swapped under intact evidence is `evidence_mismatch`; off → publish
  → on keeps that revision `rule_off` and the baseline unchanged; a provisioning
  reload without the key; a pre-phase-1 write (simulated) leaves contributors `"unknown"`; enabling
  refused while `writerVersion` is old.
- Go (revision 4): policy/draft interleaving in one process loses neither; a stale `jsonData` write
  restoring `off` leaves the witness enforced; a history revision rewritten together with its
  `jsonData` evidence can't be restored; a service account publishing an automation-written draft with
  `automationAck` and `serviceAccountApprovers: true` is refused; a service-account restore with the
  flag off is refused; pasting a history revision's text into a draft inherits its authorship;
  `draft-from-revision` inherits or adds `"unknown"`; a baseline revision rewritten in place, or a
  deleted and recreated entry, is `evidence_mismatch`; a capacity-blocked RFC 0005 org refuses
  `required` and draft publishes; no `ah1:` value in `jsonData` or any response; the 60 s refresh
  flags a direct write without any request traffic.
- Go (revision 5): writing back an older approved snapshot after two later publishes, and after the
  30-day window, is `stale_replay`; rewriting only `approvedBy`, a contributor login or
  `automationAck` is `evidence_mismatch`; a re-created user with a 100-character login matching a
  contributor's is refused.
- Go (revision 7): an enable on one backend interleaved with a publish on another keeps the rule on
  (the publish never writes `registryApprovalPolicy`); two backends publishing different manifests
  with a lost witness update end stricter, never looser; writing back the first-enable snapshot after a
  later approved publish is `stale_replay`; after a simulated pre-phase-1 save strips evidence, the next
  write rebuilds it byte-identically from `publicEvidence` and classification is approved again; an
  automation-authored historical revision can't be restored by a service account with
  `serviceAccountApprovers: true`; a provisioned `required` with no witness bootstraps both secure keys,
  baseline and markers; a provisioned `off` against an existing `required` is stale and logged.
- Fuzz: decoding `registryPolicy`, the witness, `contributors` and `approval` evidence from arbitrary JSON never
  panics and never yields an eligible publisher.
- Budget: 200 manifests with full history and maximal evidence within REG-NFR-01; 100 drafts with 16
  contributors within RFC 0005's envelope limits.
- Jest: each UI state, the automation checkbox, accessible disabled reasons, Toggletip reachable by
  keyboard.
- e2e (`@grafana/plugin-e2e`, OSS, two admin users): rule on; A drafts, A's Publish disabled; B
  publishes; History shows B as approver and A as writer; Add samples leaves drafts.

**Docs.** README "Approval rule": what it guarantees before and after RFC 0004 phase 4; the settings
administrator boundary; one person with two accounts defeats any two-person rule (the IdP must prevent
it); whoever controls automation input is an author; provision the policy on provisioned installs;
break-glass procedure; the Loki reconciliation query and the need to ship plugin logs.

## 10. Alternatives

1. **A separate `approve` step that anyone (the author included) then publishes.** Lets the author
   time the release, but needs stored approvals with digests, expiry, revocation, and a check at publish
   time that the **approver** still holds `manifests:publish` — a permission lookup for a third party
   that RFC 0004's checker can't do without a new `iam` user-permission search grant on the app's
   service account. Revision 1 of this RFC proposed it; the security and design reviews (rows 4, 5, 22, 23) showed its cost. Rejected for now; publishing by the reviewer gives the same guarantee with the
   reviewer's own token.
2. **Approver ≠ last editor (`UpdatedBy`).** Earlier contributors become eligible to publish their own
   work after someone else touches it, and it compares logins (T1). Rejected.
3. **A new `manifests:approve` action.** Grows RFC 0004's closed action set; `manifests:publish` already
   means "may decide what goes live". Revisit with per-manifest ownership.
4. **Signed evidence (HMAC with a key in `secureJsonData`).** Settings administrators can overwrite
   `secureJsonData` and mint keys; key management without moving the trust boundary. Rejected; backend
   audit lines are the record a settings write can't produce.
5. **External GitOps review** (manifests provisioned from a reviewed repository, REG-FR-11).
   Complementary, not a replacement: it doesn't cover UI edits.
6. **Always on.** Breaks single-admin installs and existing automation. Rejected.

## 11. Pros and cons

**Pros:** closes the single-person release path for server-side egress; one rule, checked with the
publisher's own token, no third-party permission lookups; identities that can't be renamed; unknown
authorship blocks; small surface (two routes, one route class, no new action); evidence in History and
audit; can't silently turn itself off; off by default.

**Cons:** a process control among admins until RFC 0004 phase 4; one person with two accounts defeats
it; the author can't choose the release moment; legacy drafts must be recreated under the rule; small
teams pay friction when they turn it on.

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                  | Definition of done                                                                                                                                      |
| ----- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | Extend RFC 0004's spike: does the ID token's `sub` carry the immutable user and service-account UID (not the login), and does it survive a login rename? Does Grafana keep `secureJsonData` keys a settings write omits, keep other secure keys when one is written, and keep them across a provisioning reload (§6.1a)?               | Results recorded here. **Gate:** if `sub` isn't an immutable UID, or omitted secure keys aren't kept, phases 1–2 don't start and the RFC is revised.    |
| 1     | After RFC 0004 phase 1: record `contributors` (with `"unknown"` handling and inheritance), revision evidence under `off`, `writerVersion`, the fail-closed refusal (`approval_rule_needs_upgrade`) when the rule, its marker or `requiresCapability: 2` is seen, publish audit fields, History "Written by" and "Approved by" columns. | APR-FR-02, APR-FR-06 (recording), APR-SEC-01, APR-SEC-02 (recording), APR-NFR-01 done; decision-table and fuzz tests for recording green.               |
| 2     | In a release after phase 1, after RFC 0005 phase 1 (and, per org, its migration completed: `drafts_not_private` otherwise) and once every writer runs phase 1: witness, `registryPolicy` and `POST`/`GET policy`, inference, enforcement of publish, restore and Add samples, automation acknowledgement, UI, metrics, README.         | APR-FR-01, -03, -04, -05, -07, APR-SEC-03, -04, APR-UI-01, APR-OBS-01 done; full decision table, budget tests and OSS e2e green on the Grafana matrix.  |
| 3     | With RFC 0004 phase 4: boundary text in UI and README switches to "enforced for authors without settings access".                                                                                                                                                                                                                      | Enterprise e2e (RFC 0004 phase 3 workflow): an `Editor` with Manifest author can't publish own draft; an `Editor` with Manifest publisher publishes it. |

**Feature flag:** none; the rule itself is the switch and defaults to `off`. **Version skew:** phase 1
recording is additive and older readers ignore it; older writers drop `contributors`, which then reads
as `"unknown"` (fail closed), and `POST policy` refuses `required` until `writerVersion` shows every
writer is phase-1+. **Rollback:** downgrading below phase 2 stops enforcement while the policy stays
stored; the README tells operators to turn the rule off first so the change is audited.

## 13. Dependencies

- RFC 0004 (#69) phase 1 (verified actor, `publish-preview` with candidate and `summaryDigest`,
  publish-by-`etag`, capabilities) — hard dependency for phase 1; its phase 0 spike gains this RFC's
  phase 0 question.
- RFC 0005 (#71) phase 1 — hard dependency for phase 2; its migration and conflict paths must carry
  `contributors` (anything else reads as `"unknown"`).
- REG-FR-10 (compare-and-swap store) closes T11's cross-replica window, as for RFC 0004 §6.7.

## 14. Open questions and decisions

1. **Separate approve step?** Decided: **no** in this RFC — publishing by a non-contributor is the
   approval (alternative 1; stricter, and needs no third-party permission lookup).
2. **Legacy or unknown contributors.** Decided: **sticky `"unknown"`, cleared only by publish or
   discard**; re-saving never clears it (review log rows 1, 2).
3. **Restore.** Decided: one step only to `history[0]` within 30 days with intact approved bytes; any
   other restore goes through a draft (rows 8–10).
4. **Service accounts.** Decided: not eligible publishers by default; service-account contributions need
   an explicit acknowledgement (row 3).
5. **Approval for delete?** Out of scope (§4); a backlog line if reviewers want it.
6. **Approval comments?** Deferred to AUD-FR-05.
7. **What if the policy is lost?** Decided: inferred `required` from evidence, logged at `error`, gauge;
   only `POST policy` turns it off (rows 6, 7).

## 15. Review log

| #   | Reviewer                                                             | Finding                                                                                                                                                                                      | Resolution                                                                                                                                                                                                                                                                                                                                                                              |
| --- | -------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (H1)                                              | Re-saving a legacy draft records only the saver, making the real author eligible; same for "Load into editor" of an unapproved revision.                                                     | Sticky `"unknown"` sentinel cleared only by publish or discard; missing/empty/undecodable sets are unknown; "Load into editor" inherits authorship or `"unknown"` (§6.2, T4, T5).                                                                                                                                                                                                       |
| 2   | system-design-architect (2)                                          | Same legacy-draft bypass, also via old-replica saves dropping `contributors` during a rolling upgrade.                                                                                       | As row 1; enabling refused until `writerVersion` shows all writers are phase-1+ (§6.1); tests for both sequences (§9).                                                                                                                                                                                                                                                                  |
| 3   | security-architect (H2)                                              | A service account writes the draft, then the human who controls its input publishes as a "non-contributor".                                                                                  | Drafts with a service-account contributor need `automationAck` from the publishing user, recorded and audited; README: automation input owners are authors (§6.4, T2).                                                                                                                                                                                                                  |
| 4   | security-architect (H3)                                              | Re-checking a third-party approver's `manifests:publish` has no mechanism in RFC 0004 and would need a new `iam` grant.                                                                      | Separate approve step removed: the non-contributor publishes, checked with their own token (§6.4, alternative 1).                                                                                                                                                                                                                                                                       |
| 5   | system-design-architect (3)                                          | Same as row 4; deleted or disabled approvers undefined.                                                                                                                                      | As row 4: no stored approvals remain.                                                                                                                                                                                                                                                                                                                                                   |
| 6   | security-architect (H4)                                              | A missing `policy` reads as `off`; provisioning, stale writes and old builds silently disable the rule.                                                                                      | Own `jsonData.registryPolicy` key; a missing policy with `required` evidence is enforced as `required`, `error` log, policy gauge; only `POST policy` turns it off (§6.1, T6).                                                                                                                                                                                                          |
| 7   | system-design-architect (1)                                          | Policy inside `registry` is dropped by every old-build write; provisioning text contradictory.                                                                                               | As row 6; provisioning behaviour restated (§6.1).                                                                                                                                                                                                                                                                                                                                       |
| 8   | security-architect (M1)                                              | One-step restore of any approved revision can revive old risky content (lapsed vendor domain).                                                                                               | Only `history[0]` within 30 days (§6.4, T7).                                                                                                                                                                                                                                                                                                                                            |
| 9   | security-architect (M2)                                              | Restore records no evidence and trusts a stored `satisfied` flag over rewritten bytes; reconciliation fails for restores.                                                                    | `candidateSha256` stored and checked on restore; restore evidence `kind: "restore"`; `restore-approved` audit line joins the reconciliation (§6.3–6.5, §6.7, T7b).                                                                                                                                                                                                                      |
| 10  | system-design-architect (5)                                          | Restore contradicts G1 and its evidence is undefined.                                                                                                                                        | G1 states the bounded rollback exception; evidence as row 9.                                                                                                                                                                                                                                                                                                                            |
| 11  | security-architect (M3)                                              | `sub` may be a login or a reusable numeric ID; re-created users get a new ID.                                                                                                                | Phase 0 gate on an immutable UID; deny-only login/email match check (§6.4, T1b).                                                                                                                                                                                                                                                                                                        |
| 12  | security-architect (M4)                                              | Contributor data and actor IDs exposed in `jsonData` and write responses before RFC 0005.                                                                                                    | Only actor hashes stored; responses strip them, with a test; enforcement (phase 2) requires RFC 0005 phase 1 (§6.2, §6.6, §12, T10).                                                                                                                                                                                                                                                    |
| 13  | system-design-architect (7)                                          | Phase DoDs inconsistent (audit lines, contributors display, APR-SEC-03 before RFC 0005, RFC 0005 migration loses fields).                                                                    | Phases rewritten; "Written by" column added; APR-SEC-03 in phase 2 after RFC 0005; RFC 0005 must carry `contributors`, gaps read as unknown (§12, §13).                                                                                                                                                                                                                                 |
| 14  | system-design-architect (6)                                          | Pre-rule and directly written revisions indistinguishable; success metric contradicts §6.7.                                                                                                  | `baseline` stored when the rule is turned on; gauge `reason` label; §3 target is `reason="unapproved"` = 0 (§6.1, §6.7).                                                                                                                                                                                                                                                                |
| 15  | system-design-architect (4)                                          | Authors and the list can't see approval state; only `publish-preview` returns it.                                                                                                            | `approval` block also on the draft reads (registry today, RFC 0005 draft routes), same function as publish (§6.6).                                                                                                                                                                                                                                                                      |
| 16  | system-design-architect (8)                                          | `etag` vs `policyEtag`; `POST policy` doesn't fit RFC 0004's one-action route table; which writes add contributors is unclear.                                                               | `policyEtag` throughout; new route class `FullSetAndAppSettings` pinned by the route-table test; content-changing writes defined (§6.1, §6.2, §6.4).                                                                                                                                                                                                                                    |
| 17  | system-design-architect (9)                                          | Storage unbounded (approvals, login length); envelope budget not counted; the cap is a cheap lockout.                                                                                        | Approvals removed; ≤ 16 contributors, logins ≤ 64 characters; envelope budget test; discard allowed at the cap, `warn` logged (§6.2, T12, T13).                                                                                                                                                                                                                                         |
| 18  | system-design-architect (10)                                         | Add samples could publish another user's matching draft as part of a bulk confirmation.                                                                                                      | Under `required`, Add samples never publishes; it only saves drafts it created (§6.4).                                                                                                                                                                                                                                                                                                  |
| 19  | system-design-architect (11)                                         | `ConfirmModal` for a diff, unfocusable tooltip badges, long logins in badges, inconsistent copy, settings gating, checkbox state, `409`.                                                     | RFC 0004's review `Modal`; state-word badges with visible text and `Toggletip`; one copy string per state; gating on capabilities; checkbox disabled while Off; `409` copy (§8).                                                                                                                                                                                                        |
| 20  | system-design-architect (12)                                         | Gauge evaluation and cross-replica aggregation undefined; no policy metric; log shipping assumed; missing tests.                                                                             | Recomputed on each load, `max by (namespace)`; policy gauge; README states log shipping; tests added (§6.7, §9).                                                                                                                                                                                                                                                                        |
| 21  | security-architect (L1)                                              | Digest omits name and namespace; canonical encoding unnamed.                                                                                                                                 | Both added; RFC 8785 JCS (§6.3).                                                                                                                                                                                                                                                                                                                                                        |
| 22  | security-architect (L2)                                              | Stored approvals never expire.                                                                                                                                                               | Moot: no stored approvals (row 4).                                                                                                                                                                                                                                                                                                                                                      |
| 23  | security-architect (L3)                                              | Per-approver authorization calls would run under the global write lock.                                                                                                                      | Moot: no third-party checks; the rule uses data read inside the write (§6.4).                                                                                                                                                                                                                                                                                                           |
| 24  | Claude (fresh-eyes check)                                            | Revision 1 let service accounts publish without an approval when they weren't contributors, contradicting `serviceAccountApprovers`.                                                         | Service-account publishers are eligible only with `serviceAccountApprovers: true` (§6.1, §6.4).                                                                                                                                                                                                                                                                                         |
| 25  | Codex (4996127141, 4996128064)                                       | Security: a registry-wide `writerVersion` doesn't prove every replica is upgraded, and phase-1 replicas record but don't enforce, so requests reaching them can self-publish after enabling. | Phase 1 ships the refusal half: any build that sees the rule (policy, marker or `requiresCapability`) but can't enforce it refuses publish/restore with `503 approval_rule_needs_upgrade`; pre-phase-1 builds can't read data, so enabling also needs `writerVersion` plus the administrator's fleet confirmation, and anything they publish is flagged Not approved (§6.1, §6.7, §12). |
| 26  | Codex (4996127139, 4996128055)                                       | Security: before the first approved publish (or after deleting every evidence-carrying entry) nothing records that the rule was on, so losing `registryPolicy` turns it off silently.        | Activation marker written when enabling: registry-level `ruleMarker`, `approvalRule` on every entry and draft; inference also reads them; only `POST policy` off removes them (§6.1).                                                                                                                                                                                                   |
| 27  | Codex (4996127145, 4996128069)                                       | Security: swapping a current revision's bytes under intact evidence passes the load check and reconciles against a legitimate audit line.                                                    | Load-time check recomputes `candidateSha256` and `contentDigest` from stored bytes (`evidence_mismatch`); reconciliation joins name, revision and the recomputed digest (§6.7).                                                                                                                                                                                                         |
| 28  | Codex (4996128078)                                                   | Re-enabling after break glass moves the baseline and grandfathers revisions published while off or written directly.                                                                         | Baseline written on first enable only; evidence `policy: "off"` takes precedence over the baseline (§6.1, §6.7).                                                                                                                                                                                                                                                                        |
| 29  | Copilot (4996217082) + Codex (4996146170)                            | Security: revision-number baselines grandfather content rewritten in place or recreated after deletion.                                                                                      | Baseline binds revision, SHA-256 and entry generation, is copied to the witness and activation audit line, never recaptured (§6.1, §6.7, T16).                                                                                                                                                                                                                                          |
| 30  | Copilot (4996217099)                                                 | Security: losing `registryPolicy` right after enabling (empty registry, provisioning) has no independent witness.                                                                            | Encrypted witness in `secureJsonData` holds the authoritative state; `jsonData` markers stay as second line; phase 0 checks provisioning keeps it (§6.1a).                                                                                                                                                                                                                              |
| 31  | Copilot (4996217116)                                                 | Security: a stale whole-settings save from another replica reverts an enabled policy to `off` with no `policy-change`.                                                                       | Witness isn't carried by `jsonData` writes; mismatching `policyEtag` enforces the witness and logs `error` (§6.1a, T14).                                                                                                                                                                                                                                                                |
| 32  | Copilot (4996217144)                                                 | Policy writes must share the registry's locked load-modify-save path.                                                                                                                        | Specified, with an interleaving test (§6.1).                                                                                                                                                                                                                                                                                                                                            |
| 33  | Copilot (4996217154)                                                 | Security: mixed-version replicas can self-publish; legacy saves strip evidence from every entry.                                                                                             | Revision 3's refusal half and fleet confirmation (row 25), now also reading the witness; whole-registry evidence loss fails closed (§6.1).                                                                                                                                                                                                                                              |
| 34  | Copilot (4996217177)                                                 | Security: "Load into editor" provenance comes from the client.                                                                                                                               | Server-side `draft-from-revision` plus byte matching on every draft write (§6.2, T15).                                                                                                                                                                                                                                                                                                  |
| 35  | Copilot (4996217193)                                                 | Security: a service account can publish an automation-written draft with `automationAck` when `serviceAccountApprovers` is on.                                                               | Automation-written content always needs a user publisher (`automation_needs_user_publisher`) (§6.4).                                                                                                                                                                                                                                                                                    |
| 36  | Copilot (4996217217)                                                 | Security: history bytes and their colocated `candidateSha256` can be rewritten together, then restored.                                                                                      | Restore verifies against the witness's `approved` list, not `jsonData` evidence (§6.1a, §6.4, T7b).                                                                                                                                                                                                                                                                                     |
| 37  | Copilot (4996217238)                                                 | Security: restore skips the service-account eligibility gate.                                                                                                                                | Restore applies it; automation-written revisions need a user (§6.4).                                                                                                                                                                                                                                                                                                                    |
| 38  | Copilot (4996217258)                                                 | Security: current-revision bytes swapped under intact evidence.                                                                                                                              | Already fixed in revision 3 (row 27); evidence must also be confirmed by the witness (§6.7).                                                                                                                                                                                                                                                                                            |
| 39  | Copilot (4996217293)                                                 | Actor hashes in org-readable `jsonData` are returned by Grafana's settings API regardless of the app's scrubber.                                                                             | Published evidence and `changedBy` carry logins only; hashes live only in drafts (encrypted after RFC 0005) and the witness; test scans settings and every route (§6.5, §6.6).                                                                                                                                                                                                          |
| 40  | Copilot (4996217304)                                                 | Re-enabling resets the baseline and hides break-glass publishes.                                                                                                                             | Already fixed in revision 3 (row 28).                                                                                                                                                                                                                                                                                                                                                   |
| 41  | Copilot (4996217316)                                                 | Detection runs only on writes; replicas hold stale gauge values.                                                                                                                             | 60 s refresh per process independent of traffic, freshness and failure metrics, two-minute detection bound (§6.7).                                                                                                                                                                                                                                                                      |
| 42  | Copilot (4996217331)                                                 | Security: RFC 0005 phase 1 can leave capacity-blocked orgs with drafts in `jsonData`.                                                                                                        | `required` and draft publishes refused with `drafts_not_private` until the org's migration completes (§6.2, §12, T17).                                                                                                                                                                                                                                                                  |
| 43  | Copilot (4996217362)                                                 | Evidence would take about 2.6 MiB at 200 manifests with history, over budget.                                                                                                                | Compact history evidence (~200 bytes); measured budget test; capacity stated lower if still over (§6.5).                                                                                                                                                                                                                                                                                |
| 44  | Copilot (PR comment on 22d9cec, #1)                                  | Security: replaying an older genuinely approved snapshot reinstates an expired revision; reconciliation only finds a matching event.                                                         | Monotonic `head` per manifest in the witness; current must equal it, else `stale_replay`; reconciliation checks the latest event (§6.1a, §6.7, T18).                                                                                                                                                                                                                                    |
| 45  | Copilot (PR comment on 22d9cec, #2)                                  | Security: approver, contributors or `automationAck` can be rewritten while bytes stay genuine.                                                                                               | `evidenceSha256` over the whole public block in the witness (§6.1a, §6.7, T19).                                                                                                                                                                                                                                                                                                         |
| 46  | Copilot (PR comment on 22d9cec, #3)                                  | Truncated stored logins vs full-length comparison lets a long re-created login through.                                                                                                      | Contributors store hashes of the full normalised login and email; the deny-only check compares those (§6.2, §6.4, T20).                                                                                                                                                                                                                                                                 |
| 47  | Codex (4996251262)                                                   | Compacted history loses automation provenance, so the restore gate can't tell automation-written revisions.                                                                                  | Witness `approved` entries carry `automation` (missing means `true`); restore uses it (§6.1a, §6.4).                                                                                                                                                                                                                                                                                    |
| 48  | Codex (4996251269)                                                   | Security: provisioning `off` contradicts the witness's authority.                                                                                                                            | Provisioning can only tighten: it bootstraps `required` when no witness exists; `off` or any differing value is stale; only `POST policy` turns it off (§6.1).                                                                                                                                                                                                                          |
| 49  | Copilot (4996313868, review of 22d9cec)                              | Security: provisioned enable bypasses the activation path and mixed-version gate.                                                                                                            | Provisioned bootstrap runs the same initialization in the locked path; outdated writers raise `error` and `required_writers_outdated` while enforcement starts (§6.1).                                                                                                                                                                                                                  |
| 50  | Copilot (4996313882)                                                 | Security: pre-phase-1 writes erase evidence and markers registry-wide.                                                                                                                       | Witness untouched by those writes; rollback and classification read it; next phase-1+ write repairs public evidence (`evidence-repaired`); permanent loss limits documented (§6.1).                                                                                                                                                                                                     |
| 51  | Copilot (4996313897)                                                 | Security: raw-byte hashes break when Grafana re-serializes `jsonData` or RFC 0005 moves drafts.                                                                                              | Every manifest hash is SHA-256 of the JCS encoding of the parsed manifest; round-trip test (§6.3).                                                                                                                                                                                                                                                                                      |
| 52  | Copilot (4996313969)                                                 | `requiresCapability` blocks phase-1 publishing after an authorized disable.                                                                                                                  | Disable removes it with the markers and witness state; test (§6.1).                                                                                                                                                                                                                                                                                                                     |
| 53  | Copilot (4996313986)                                                 | The 17th-contributor refusal changes behaviour while the rule is off.                                                                                                                        | Off: save succeeds and the draft gains sticky `unknown`; required: refused (§6.2).                                                                                                                                                                                                                                                                                                      |
| 54  | Copilot (4996314002)                                                 | `contributors_unknown` copy suggests another publisher can clear it.                                                                                                                         | New copy explains discard-and-recreate; UI never suggests another publisher (§6.2).                                                                                                                                                                                                                                                                                                     |
| 55  | Copilot (4996314030)                                                 | `rule_off` precedence misclassifies pre-enable publishes recorded as `off` in phase 1.                                                                                                       | Byte-bound baseline checked first, `rule_off` only for revisions newer than it (§6.7).                                                                                                                                                                                                                                                                                                  |
| 56  | Copilot (4996313957)                                                 | Evidence would push a representative registry over 4 MiB.                                                                                                                                    | Already compacted in revision 4 (row 43); the measured budget test decides the stated capacity under the rule.                                                                                                                                                                                                                                                                          |
| 57  | Copilot (4996313822, 4996313847, 4996313916, 4996313935, 4996314012) | Review of 22d9cec repeating findings fixed later.                                                                                                                                            | Already fixed: rows 35, 29, 44, 45 and 39 respectively; forged `policy: "off"` evidence can't claim approval because approval needs a witness entry (row 45).                                                                                                                                                                                                                           |
| 58  | Codex (4996335430)                                                   | Security: publishes rewrite the same witness that holds the policy, so a stale publish on another replica can restore `off`.                                                                 | Policy state moved to its own secure key written only by `POST policy` and the provisioning bootstrap; publishes never send it; witness lost updates fail closed (false `stale_replay`, fewer rollbacks) until REG-FR-10 (§6.1a).                                                                                                                                                       |
| 59  | Codex (4996335434)                                                   | Writing back the first-enable snapshot after a later publish is grandfathered by the baseline before `stale_replay` is checked.                                                              | `head` is checked first; baseline only when no newer `head` exists (§6.7).                                                                                                                                                                                                                                                                                                              |
| 60  | Codex (4996335438)                                                   | The witness can't rebuild stripped public evidence (logins, `automationAck`).                                                                                                                | Witness entries keep `publicEvidence`, a copy of the public block; repair is byte-identical and tested; budget revised (§6.1a).                                                                                                                                                                                                                                                         |
| 61  | Copilot (PR comment on 1d2bc19)                                      | Acceptance cases for automation-authored historical restore, provisioned bootstrap and provisioned downgrade.                                                                                | Added to §9 and APR-FR-01/05.                                                                                                                                                                                                                                                                                                                                                           |
