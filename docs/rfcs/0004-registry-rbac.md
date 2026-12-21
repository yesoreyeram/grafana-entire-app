# RFC 0004: Least-privilege registry roles — plugin RBAC actions for authoring, publishing and drafts

| Field          | Value                                                                                                                                          |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 16)                                                                                                                            |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                              |
| Created        | 2026-12-20                                                                                                                                     |
| Area           | security, registry, ui                                                                                                                         |
| Requirements   | [security.md](../requirements/security.md) `SEC-FR-11`…`SEC-FR-19`, [ui-ux.md](../requirements/ui-ux.md) `UI-FR-16`, all `Proposed (RFC 0004)` |
| Related        | REG-NFR-04, REG-NFR-06, SEC-FR-05, SEC-FR-09, UI-FR-11, UI-FR-12; RFC 0001 (#61) §6.5, RFC 0002 (#62) §4.4, RFC 0005 (#71) §6.1, §6.3          |
| Decision owner | Repository owner                                                                                                                               |

## 1. Summary

Today one coarse check decides everything about the manifest registry: the app backend lets a request
change the registry, and the datasource backend lets it run a draft, only when the signed-in user's
**org role is `Admin`** (`pkg/access/access.go`, `CanEditRegistry`). The UI shows write actions to
users who hold **`plugins:write`** on the app (`src/shared/permissions.ts`). The two disagree, neither
can express "may draft but not publish", and anyone who can author a manifest also holds
`plugins:write` — the permission that lets them write the app's settings **directly** through
Grafana's settings API, bypassing the backend's validation, `etag` check, author attribution and audit
line (REG-FR-08, AUD-FR-04).

This RFC gives the registry its **own RBAC actions**, declared as **plugin roles** in
`src/plugin.json` and checked on the server through Grafana's authorization API:

| Action                                     | Allows                                                                                                                                                                               |
| ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `yesoreyeram-entire-app.drafts:write`      | Create a manifest, save and discard drafts                                                                                                                                           |
| `yesoreyeram-entire-app.drafts:run`        | Run unpublished drafts (Test tab, draft queries and `manifest?draft=true` on the datasource)                                                                                         |
| `yesoreyeram-entire-app.manifests:publish` | Publish the **stored** draft, restore a published revision, add sample manifests                                                                                                     |
| `yesoreyeram-entire-app.manifests:delete`  | Delete a manifest; force-delete one that connections use                                                                                                                             |
| `yesoreyeram-entire-app.drafts:read`       | Service accounts only: read every stored draft for datasource draft runs (RFC 0005 (#71) §6.3); granted to no basic role and in no role below                                        |
| `yesoreyeram-entire-app.registry:read`     | Service accounts only: read published manifests through the app when no read-only permission returns `jsonData` (RFC 0005 (#71) §6.3); granted to no basic role and in no role below |

These six are the RFC's **closed action set**; nothing else is checked under the app's prefix.
`drafts:read` and `registry:read` are checked by RFC 0005 (#71) §6.3 on a verified **service-account**
identity only; no user role contains them, a user holding them (by explicit assignment) is refused like
any other user, and no route in §6.2 maps to them (§6.1). Three fixed roles bundle the four user actions — **Manifest author** (`drafts:write`, `drafts:run`), **Manifest
publisher** (author + `manifests:publish`) and **Registry admin** (all four) — and every role is
**granted to the `Admin` basic role by default**, so an install that does nothing keeps today's
behaviour exactly. Grafana Enterprise and Cloud can then assign the roles to editors or teams; once
phase 4 lifts the full-set rule below, an author no longer needs `plugins:write` and drafting can be
separated from publishing.

Until the registry store can detect concurrent writes across Grafana servers (REG-FR-10), **writing
still needs all three write actions** (§6.7), so in the first release only `drafts:run` can be delegated
on its own; separate author and publisher roles take effect once that store lands. A draft that would
send a connection's credentials somewhere new also needs edit rights on that connection (§6.8).

Every check **fails closed**: no ID token, an unreachable authorization API or an unknown answer is a
refusal, never a fallback to the org role.

Publishing changes shape to make the roles mean something: **publish promotes the stored draft** (named
by its `etag`) or a revision from history, instead of storing whatever manifest the request body
carries (`pkg/registry/service.go`, `Publish(raw)` today). Otherwise `manifests:publish` alone would be
a full write and "authors propose, publishers publish" would not hold (§6.2).

In this RFC drafts stay **readable by every user who can read the app's settings** (the browser loads
the whole `jsonData.registry`, `src/shared/registry.ts`); manifests and drafts hold no secrets
(AUTH-FR-03). **Who may read drafts is RFC 0005's (#71) decision, not this RFC's:** running a draft
discloses its requests, frames and errors, so RFC 0005 §6.3 counts holders of `drafts:run` (and of
`drafts:write`, `manifests:publish` and `manifests:delete`) as draft readers once drafts leave
`jsonData`. This RFC makes no claim that `drafts:run` grants running without reading.

## 2. Glossary

- **Action** — a Grafana RBAC permission string, here prefixed with the app's plugin ID.
- **Plugin role** — a role a plugin declares in `plugin.json` `roles`, with `grants` naming the basic
  roles (`Viewer`, `Editor`, `Admin`) that receive it by default.
- **ID token** — the signed JWT Grafana forwards to plugins in the `X-Grafana-Id` header, identifying the
  signed-in user; the plugin verifies it against Grafana's signing keys.
- **Enforcement client** — `authz.NewEnforcementClient` from `github.com/grafana/authlib/authz`, which
  asks Grafana whether the user in an ID token holds an action.
- **Direct settings write** — `POST /api/plugins/yesoreyeram-entire-app/settings` by a user, which
  replaces `jsonData.registry` without passing through the app backend.

## 3. Motivation

1. **Least privilege.** Authoring a manifest lets the Grafana server call a new host or database
   (subject to the host policy, SEC-FR-01). That power is today tied to the org-admin role, which also
   manages users, datasources and every plugin. Organisations that want a platform team to curate
   manifests must make that team org admins.
2. **The bypass population.** The UI gates authoring on `plugins:write`, so every author can also write
   the settings directly. Direct writes skip the backend's validation (the datasource re-parses at
   resolve time, so an invalid manifest fails queries rather than being refused), `etag` conflict
   detection, `publishedBy` attribution, the breaking-change confirmation and the audit line. Once
   phase 4 lifts the full-set rule (§6.7), authors don't need `plugins:write`; only org admins keep it.
   Until then every writer still holds it (SEC-FR-18), so the bypass population shrinks only in phase 4.
3. **The check and the UI disagree.** A custom role granting `plugins:write` to an editor shows write
   buttons that the backend then refuses with "You need permission … (plugins:write)", which is wrong
   (`pkg/app/app.go`, `write`). REG-NFR-06 records this gap; this RFC is its design.
4. **Separation of duties is a recurring dependency.** RFC 0001 (#61) §6.5 relies on independent
   credential owners and publishers "once REG-NFR-06 is done"; RFC 0002 (#62) defers custom RBAC on its
   `sql/parse` gate to REG-NFR-06. This RFC settles the registry side, with one boundary stated plainly: **`manifests:publish` is a
   credential-bearing privilege.** Manifests are live (REG-FR-02), so a published change runs with the
   credentials of every connection that follows the manifest, and a publisher is trusted with those
   credentials exactly as `plugins:write` holders are today; §6.8's `connection_owner_required` gates
   **draft** runs only and can't gate published runs without breaking live manifests. **No design here
   or in a related RFC gives an affected connection's owner a say in a published change:** RFC 0006
   (#72) requires a second publisher who didn't author the draft, and per-manifest ownership
   (`RFC backlog` #70) narrows which publishers may publish a manifest, but neither is the consent of
   the owners of the connections that follow it; two publishers can together approve a change that
   sends those connections' credentials somewhere new. Whoever an organisation makes a publisher must
   therefore be someone it trusts with the credentials of every connection that follows the manifests
   they can publish. The publisher roles' descriptions say so (§6.1), and the publish confirmation
   lists the connections that will run the change and highlights execution-relevant changes (§6.2).
   RFC 0002's gates check Grafana's
   core `datasources:*` actions, which a client searching by the app's prefix can't answer; they can
   reuse this RFC's core-action client (§6.3), but wiring them is out of scope here.

**Expected value.** Org admins and platform teams (who) can delegate draft runs now, and from phase 4
manifest authoring and publishing, without handing out org admin or (from phase 4) `plugins:write` (how), shrinking both the set of users who can steer
server-side requests and the set who can bypass audit. We'd know by: the backend and UI agreeing in
every role combination (tests in §9), an Enterprise e2e run where an `Editor` with **Manifest author**
can draft but not publish (phase 4), and zero direct settings writes needed by any documented workflow.

## 4. Goals and non-goals

**Goals**

- G1. Registry writes and draft access are checked against plugin actions on the server, per action.
- G2. Default behaviour is unchanged: org admins hold every action through role grants; viewers and
  editors hold none.
- G3. UI and server agree at page load: the UI shows an action exactly when the server would allow it;
  a grant changed mid-session is caught by the server and the UI asks for a reload. The one bounded
  exception is draft runs, whose datasource cache can disagree with the page for up to 30 s after a
  grant change (§6.3).
- G4. Fail closed on every error path, with a clear, value-free message.
- G5. The plugins' service accounts stay least-privilege; any added `iam` permission is justified.

**Non-goals**

- Restricting who can **read** manifests. Manifests hold no secrets; reads stay as REG-NFR-04 says.
- Per-manifest (object-scoped) permissions, e.g. a team owning some manifests. Actions here are
  unscoped. Scoping needs the App Platform store (REG-FR-10), where manifests become resources with
  their own scopes; recorded as a follow-up in §14.
- A two-person publish rule (approver ≠ author). Separate roles make it possible; enforcing it is a
  later RFC.
- Stopping org admins. Org admins hold `plugins:write` and can always write the settings directly;
  they remain trusted, as for every Grafana app. §6 documents this boundary rather than hiding it.
- Changing who can create, edit or query **connections**; that stays Grafana's datasource RBAC.

## 5. Use cases

1. **Platform team curates manifests.** An Enterprise admin assigns **Manifest publisher** to the
   `platform` team (basic role `Editor`). They draft, test and publish; they can't manage users or
   write plugin settings directly.
2. **Contributors propose, owners publish.** Application teams get **Manifest author**: they create
   manifests and test drafts against their own connections, and a publisher reviews and publishes.
   Use cases 1 and 2 take effect in **phase 4**; until then the full-set rule (§6.7) means writers hold
   Registry admin and `plugins:write` on the app, and only `drafts:run` can be delegated on its own.
3. **OSS install.** Nothing is assigned. Org admins see and do exactly what they do today; editors see
   read-only pages.
4. **Locked-down org (Enterprise/Cloud only; OSS can't change basic-role grants).** An admin removes the **Registry admin** grant from the `Admin` basic role and
   gives it only to a break-glass service account team, so even org admins don't delete manifests
   through the app (they still could through direct settings writes; §6, T6).

## 6. Proposal

### 6.1 Roles in `src/plugin.json`

```json
"roles": [
  {
    "role": {
      "name": "Manifest author",
      "description": "Create manifests, edit and test drafts. Cannot publish or delete.",
      "permissions": [
        { "action": "yesoreyeram-entire-app.drafts:write" },
        { "action": "yesoreyeram-entire-app.drafts:run" }
      ]
    },
    "grants": ["Admin"]
  },
  {
    "role": {
      "name": "Manifest publisher",
      "description": "Everything a Manifest author can do, plus publish and restore revisions. A publisher can make every connection that follows a manifest send its credentials to the hosts and databases the manifest names.",
      "permissions": [
        { "action": "yesoreyeram-entire-app.drafts:write" },
        { "action": "yesoreyeram-entire-app.drafts:run" },
        { "action": "yesoreyeram-entire-app.manifests:publish" }
      ]
    },
    "grants": ["Admin"]
  },
  {
    "role": {
      "name": "Registry admin",
      "description": "Every registry action, including deleting manifests that connections use. Can make every connection that follows a manifest send its credentials to the hosts and databases the manifest names.",
      "permissions": [
        { "action": "yesoreyeram-entire-app.drafts:write" },
        { "action": "yesoreyeram-entire-app.drafts:run" },
        { "action": "yesoreyeram-entire-app.manifests:publish" },
        { "action": "yesoreyeram-entire-app.manifests:delete" }
      ]
    },
    "grants": ["Admin"]
  }
]
```

- **Service-account roles.** The JSON above is what phase 1 ships (SEC-FR-15). Two more `roles`
  entries, each with **no `grants`**, are added later:
  - **Entire registry reader (service accounts)** with `registry:read`, in **phase 2** and only if phase 0
    found no read-only permission that returns the app's `jsonData`; the datasource's service account then
    gets `registry:read` through `src/datasource/plugin.json` `iam.permissions` for the published-read
    route of RFC 0005 §6.3 (§6.5, §12);
  - **Entire draft reader (service accounts)** with `drafts:read`, with RFC 0005's phase 1, in the
    same release as (fallback) or after (read-only permission found) the removal of the datasource's
    `plugins:write` (§6.5); the datasource's service account gets it the same way.

  No `grants` means **no basic role receives them by default**; on Enterprise and Cloud an admin can
  still assign them to a user or team explicitly. That gives a user nothing: the app answers these two
  actions only for a verified `X-Grafana-Id` whose subject is a **service account** matching
  `PluginContext.User` (RFC 0005 §6.3), so a user holding them gets the same `403` as one who doesn't.
  The packaging test pins both entries without `grants` and pins `registry:read` in the datasource's
  `iam` only in the fallback case. RFC 0005 also keeps §6.2's never-published placeholder entries out
  of `jsonData` (its §6.1).

- **Credential warning in the role descriptions.** Grafana shows a plugin role's `description` where
  administrators assign it, so the two roles holding `manifests:publish` carry the credential-bearing
  warning of §3 item 4 there; the packaging test pins that sentence in both descriptions.
- The plugin ID and type don't change; only `roles` is added. Pages keep no `action` gate (reads are
  open, §4).
- **Why `drafts:run` is its own action:** running a draft sends requests the publish review hasn't
  seen (SEC-FR-09). Today it is the same check as writing; keeping it separate lets an organisation
  give it out without write access later, but the shipped roles keep the two together.
- **Restore and samples:** see §6.2 — a server-side restore publishes a reviewed revision; the UI's
  "Load into editor" is a draft write; Add samples needs both actions.

### 6.2 Endpoint to action mapping (app backend, `pkg/app/app.go`)

| Endpoint                                | Body                                                                     | Action                                |
| --------------------------------------- | ------------------------------------------------------------------------ | ------------------------------------- |
| `GET capabilities`                      | none                                                                     | none (`access.AnySignedInUser`, §6.6) |
| `POST manifests/{name}/draft`           | `{manifest, etag}` (`etag: null` creates)                                | `drafts:write`                        |
| `POST manifests/{name}/discard-draft`   | `{etag}`                                                                 | `drafts:write`                        |
| `POST manifests/{name}/publish-preview` | `{v: 2, etag}` or `{v: 2, etag, revision}`                               | `manifests:publish` (non-mutating)    |
| `POST manifests/{name}/publish`         | `{v: 2, etag, summaryDigest}` or `{v: 2, etag, revision, summaryDigest}` | `manifests:publish`                   |
| `POST manifests/{name}/delete`          | `{etag, force}`                                                          | `manifests:delete`                    |
| `POST registry/migrate`                 | none (RFC 0005 option 2 only, below)                                     | `drafts:write`                        |

Until phase 4 every **write** route (not `publish-preview` or `capabilities`) also needs the full set
(§6.7). A client publishes with three calls: save (if it has unsaved changes), `publish-preview` of the
`etag` the save returned, then `publish` with that `etag` and the returned `summaryDigest` after the
user confirms the summary (§6.6).

**Publish promotes, it doesn't write.** `publish` no longer takes a manifest. With `{etag}` it
publishes the entry's **stored draft**; the `etag` (which changes on every write, REG-FR-07) proves the
publisher saw exactly that draft, and a changed draft is a `409`. With `{etag, revision}` it restores
that revision from `history` (it was published, so reviewed, before). `{etag}` on an entry without a
draft is a `400` `no_draft`; `{etag, revision}` needs only a valid history revision (no draft, no
`drafts:write`) and an unknown revision is a `400` `unknown_revision`. Creating a manifest is always a
`draft` write (`etag: null`, which `checkEtag` turns into a conflict if the entry exists — within one
process; across replicas see §6.7), so no action depends on reading the registry outside the write.

- **Draft lifecycle.** Promoting a draft clears it (it became current). A `{etag, revision}` restore
  **keeps** any pending draft: a publish-only caller can't discard someone else's work by restoring.
- **Re-validation inside the write.** The promoted draft or restored revision is re-validated with the
  current rules (`manifest.Parse`, the same validation a draft save runs) inside the write, because
  stored content may come from a direct settings write or an older build; an invalid one is a `400`
  `invalid` and nothing is published.
- **Discarding a never-published draft removes the entry.** `discard-draft` on an entry with no current
  revision and no history deletes the entry (`drafts:write` is enough: nothing was ever published, so
  no reviewed content is lost), unless connections reference the name (looked up as for delete), in
  which case the empty entry stays and the response lists them. An author can then recreate the name.
  The two outcomes are told apart in the audit line (AUD-FR-04): a removal is logged with the distinct
  action `remove-unpublished` (the name is gone from the registry), an emptied entry kept for
  connections with `discard-draft` and `entryKept=true` plus the connection count; a test asserts each
  outcome's audit fields.
- **Connection lists in responses are filtered.** Delete, forced delete and discard look connections up
  with the service account, which sees every connection. The complete list decides the in-use outcome
  and goes to the audit line, but the **response** (body and message) lists only connections the caller
  may read and otherwise says "and N connections you can't see"; names and UIDs of hidden connections
  never leave the server. The caller's readable connections come from **one** lookup per response:
  `GrantedScopes(datasources:read)` on the core-action client (§6.3) returns the caller's
  `datasources:read` scopes, matched locally against the listed UIDs (`datasources:*` and
  `datasources:uid:*` match all), not one check per connection. It runs after the outcome is decided,
  counts as one call against the per-user and process bounds, and **never changes the response status**:
  if it fails, times out or is over a bound, every connection is hidden ("N connections use this
  manifest") and a `warn` log records the class, so a committed delete or discard is never reported as
  a `503`.
- **Versioned publish body.** The new body carries `"v": 2` and never a `manifest` field. The new
  backend refuses a body without `v: 2` or with a `manifest` field with `400`
  `unsupported_publish_request` ("This page is out of date. Reload it to publish.") and publishes
  nothing, so an old editor open during an upgrade can't publish unreviewed text. An old backend given
  a new body fails to parse the (absent) manifest and publishes nothing; the editor shows the error.
  Both directions fail closed during a rolling upgrade.

- **Preview, then confirm, on the server** (today the summary is client-only, `src/pages/ManifestPage.tsx`).
  A non-mutating `POST manifests/{name}/publish-preview` (`manifests:publish`, body `{v: 2, etag,
revision?}`) returns the server-computed summary of **every** change (breaking and not, REG-FR-04) of
  the stored draft or revision against the current manifest, plus a `summaryDigest`: SHA-256 over the
  entry `etag`, the source (draft or revision number), the **exact stored bytes** of the content to be
  published and of the current manifest, and the summary. `publish` requires that `summaryDigest`; the
  server recomputes it from the stored entry inside the write and refuses a mismatch with `409`
  `preview_stale`, so a publish commits exactly the bytes the preview covered, breaking or not. A
  direct settings write that replaces the draft but keeps its `etag` (it bypasses the backend, §3)
  **after** the preview changes the bytes and so the digest; a test replaces the draft that way with
  content producing the same summary and asserts `preview_stale`. The old `confirmBreaking` flag is
  gone.
- **The preview shows the candidate, not only its summary.** A replacement **before** the preview would
  be bound by the digest without the publisher having seen it, so `publish-preview` also returns the
  **exact candidate** it hashed (the stored bytes) and the current manifest, and the confirmation shows
  the full diff of the two next to the summary; the digest binds what is displayed. The client also
  compares the candidate with what it expects, after the normalization a draft save applies
  (`validManifest`) and as canonical JSON: the draft it just saved (**Save and publish**), the stored
  draft it loaded (**Publish**), or the normalized bundled sample (**Add samples**). A mismatch never
  reaches the confirmation: the editor reloads the entry with "This draft changed since you opened it.
  Review it again before publishing.", and Add samples skips and lists that sample. Tests replace the
  draft with same-summary content **before** the preview for each of the three flows and assert nothing
  is published without the replaced content being shown.
- **The preview names who runs the change and what changes how it runs** (§3 item 4). `publish-preview`
  also returns:
  - `affectedConnections`: the connections that follow the manifest, looked up with the app's service
    account as for delete (`ConnectionsUsing`, `pkg/registry/grafana.go` on `mvp`) and **filtered the
    same way** (one `GrantedScopes(datasources:read)` lookup, local UID matching): readable connections
    by name, the rest only as "and N connections you can't see"; `total` is always the full count. If
    the scope lookup fails or is over a bound every connection is hidden and only the count is shown;
    if the listing itself fails the preview is a `503` `connections_unavailable` and nothing can be
    published from it (the publisher never confirms without knowing how many connections run it).
  - `executionChanges`: every changed **execution-relevant** path, the same set §6.8 compares (the
    whole manifest except the descriptive allow-list): `kind`, SQL `driver`, URL mode and base URL,
    auth types and placement, declared connection fields, limits, health request and each query's
    request or statement, params and frame mapping, as JSON pointers with old and new values
    (manifests hold no secrets, AUTH-FR-03).

  The confirmation shows, above the diff, "This change runs on N connections" with the readable names,
  and, when `executionChanges` is not empty, a warning `Alert` "This changes where or how connections
  send their credentials" listing the changed paths, with the base URL, auth, driver and `kind` changes
  first. `executionChanges` is computed from the two stored contents the `summaryDigest` already binds,
  so it can't differ at publish time; the connection list is a point-in-time view and isn't in the
  digest (a connection created later follows the live manifest whatever was previewed, as today).
  Tests: a base-URL change and a driver change are listed and highlighted; a descriptive-only change
  lists no execution change; a caller who can read one of two following connections sees one name and
  "and 1 connection you can't see"; a failed scope lookup shows only the count; a failed listing
  refuses the preview.

- **Add samples** becomes, per sample, a `draft` write, a `publish-preview` of the returned `etag` and a
  `publish` with its `summaryDigest`, so it needs both actions; a user with only one sees the button
  disabled (§8). **Confirmation policy:** the user confirms once, before anything is written, in a
  dialog listing the bundled samples to be added; each sample's preview must then be a new manifest
  (no current revision), its candidate must equal the normalized bundled sample (above), **and** its
  `affectedConnections.total` must be **0**, otherwise that sample is skipped and listed, so the one
  confirmation never covers a change to existing published content, content other than the listed
  samples, or a change that runs on a connection. A name with no entry or no current revision can
  still have following connections (a forced delete, or a discard that kept the empty entry, leaves
  them pointing at the name), and publishing would make them send their credentials to the bundled
  sample's hosts; such a sample is listed as "N connections still use this name. Publish it from the
  manifest page after reviewing them.", where the ordinary publish confirmation shows those
  connections (above). It is resumable without overwriting anyone's work: a
  sample whose entry doesn't exist is drafted and published; an entry with **no current revision** whose
  stored draft **equals the sample after the same normalization a draft save applies** (`validManifest`
  sets the registry name and re-encodes, so raw bytes always differ; both operands go through that
  normalization and are compared as canonical JSON) is published; any other existing entry is skipped
  and listed ("already exists" or "has a pending draft to review"). A failure stops the run and the
  summary lists what was done. A test fails a bundled sample between save and publish, retries, and
  asserts it is published without a second draft write; another force-deletes a sample that a
  connection follows, runs Add samples and asserts that sample is skipped and listed, nothing is
  published for it, and the connection sends nothing.
- **History "Restore" / "Load into editor"** in the UI keeps loading a revision into the editor (a
  draft write); the server-side `{etag, revision}` restore is for publishers and API clients.
- **Order of checks:** the route's action is checked **before** the body is read, so a refused request
  never parses a body; then decoding, the `etag` check and the write, as today.
- **Route table:** routes are declared as `[]route{pattern, action, handler}` and the mux is built only
  from that table; registering a route with an empty action panics at start-up, and a test walks the
  table (Go's `ServeMux` can't be enumerated). The only route without a registry action is the
  read-only `GET capabilities` (§6.6); it names the explicit constant `access.AnySignedInUser` (still
  requiring a verified ID token). RFC 0005 (#71) §6.5 adds one more exception class,
  `access.AppAccessNoInput`, for `POST registry/ensure-migrated` only: verified ID token matching the
  user and org, `plugins.app:access` (or the datasource service account with `drafts:read`), no body,
  boolean answer, and only the deterministic draft migration as the app's service account. The table
  test pins these two routes as the only ones without a registry action.
- **An `AppAccessNoInput` write can't bypass §6.7.** Its migration is a whole-settings `POST` like any
  other write, and its caller may hold no write action, so without more it would let anyone with app
  access cause the cross-replica lost update that the full-set rule (SEC-FR-18) keeps away from partial
  roles: a migration on replica B that read the settings before a publish on replica A can write the old
  state back. The class may therefore trigger a write only under one of:
  1. a compare-and-swap store (REG-FR-10), the write conditional on the version it read; or
  2. **no write from this class at all**: without compare-and-swap, an `AppAccessNoInput` call never
     writes the settings; it only reports `migrated`, `pending` or `blocked`. The migration itself runs
     only **inside a full-set writer's own write request** (same process lock, one whole-settings
     `POST` that carries both the migration and that writer's change), which is already in SEC-FR-18's
     class: its caller holds every write action and `plugins:write`, so a stale migration write can't
     give anyone more than they already have.

     **A migration-only trigger, so read-only orgs don't wait for an unrelated write.** An org whose
     users only read could otherwise keep legacy drafts in `jsonData` indefinitely. Option 2 therefore
     adds one **write route**, `POST registry/migrate` (no body, action `drafts:write` plus the full set
     and scoped `plugins:write` of §6.7, like every write; checked before anything is read), which
     runs only the deterministic migration inside its own locked write and answers `migrated` or
     `blocked`. It is a full-set writer's own write request, so it adds nothing to SEC-FR-18's class.
     **Pending state and operator workflow:** while `ensure-migrated` answers `pending`, (a) a page load
     by a user whose `capabilities.effective` allows writes calls `registry/migrate` automatically
     before reading the settings (the same single-flight, once-a-minute rule as RFC 0005 §6.7), so the
     first org-admin visit migrates; (b) every other user sees an `Alert` "Drafts in this org still use
     the old storage. An administrator needs to open Entire once to finish the upgrade." and reads as
     today (no wider exposure than before the upgrade); (c) `GET .../health` reports
     `draftsMigrated: false` and the metric `entire_drafts_migration_pending{org}` is 1, and the README
     upgrade note tells the operator to open Entire once as an org admin (or call `registry/migrate`
     with an admin's API token) after upgrading. The datasource never migrates on this path: its
     `ensure-migrated` call and the internal routes only report `pending`. Tests: a reader-first
     upgrade (a `Viewer` and then a dashboard query see `pending`, nothing is written, the banner shows;
     the next admin page load migrates), `registry/migrate` refused for a partial role and for a
     `Viewer`, and the health field and metric clearing after migration.

  An earlier revision proposed a **timed barrier** (writes refused until a marker exists, then a 30 s
  wait, with a 10 s client deadline on the migration `POST`). It is **removed** (review log row 91):
  elapsed time doesn't fence a replica that paused between its read and its `POST`, and a client-side
  deadline doesn't stop Grafana from committing a request already sent, so a late migration could still
  overwrite a publish or delete and let an app-access-only caller undo a privileged change.

  Direct settings writes by `plugins:write` holders remain outside this rule, as for every write (T6).
  Until RFC 0005 adopts option 1 or 2, `ensure-migrated` isn't registered (the route-table test pins
  that). Tests interleave `ensure-migrated` calls on one backend with a publish, a delete and a draft
  save on another (both orders, a replica paused between its migration read and its `POST`, and a
  `POST` the server commits after the client's deadline) and assert that no `AppAccessNoInput` call
  writes and that every committed write survives those calls. They don't assert that no write is lost
  between two **full-set** writers (a migration riding a full-set write included): before
  compare-and-swap that lost update is the accepted REG-FR-07 `Partial` behaviour among writers who
  could make each other's changes anyway (§6.7).

### 6.3 Server-side check (`pkg/access`)

`pkg/access` becomes an interface with one production implementation and a fake for tests
(TST-NFR-02):

```go
type Action string // one of the six constants of §1 (closed set); never built from request data

type Checker interface {
    // Allowed reports whether the request's user holds action. Any error
    // (no ID token, invalid token, identity mismatch, authz API failure or
    // timeout) is a refusal.
    Allowed(ctx context.Context, req Identity, action Action) (bool, error)
    // AllowedOn is the scoped form for Grafana core actions on one
    // resource: datasources:write on datasources:uid:<uid> (§6.8),
    // plugins:write on plugins:id:yesoreyeram-entire-app (§6.7) and
    // plugins.app:access on the same scope (ensure-migrated, §6.2). Scopes
    // come from PluginContext (draft execution) or are constants (the
    // app's own plugin ID), never from request data. A wildcard grant
    // (datasources:*) satisfies it. Same fail-closed rules and limits.
    AllowedOn(ctx context.Context, req Identity, action CoreAction, scope Scope) (bool, error)
    // GrantedScopes returns the caller's scopes for one core action
    // (datasources:read for response filtering, §6.2; datasources:write
    // for the UI's connection-edit hints, §6.6) in a single lookup. The
    // UIDs it is matched against come from the app service account's own
    // connection listing or the browser's, never decide a write, and an
    // error means "no scopes".
    GrantedScopes(ctx context.Context, req Identity, action CoreAction) ([]Scope, error)
}

type Identity struct {
    IDToken string        // X-Grafana-Id header only
    User    *backend.User // PluginContext.User
    OrgID   int64         // PluginContext.OrgID
}
```

- **Production checker:** `authz.NewEnforcementClient(authz.Config{APIURL, Token, JWKsURL}, authz.WithSearchByPrefix("yesoreyeram-entire-app"), …)`,
  with `Token` from `GrafanaConfigFromContext(ctx).PluginAppClientSecret()` and `JWKsURL` =
  `<appURL>/api/signing-keys/keys`, following Grafana's
  [Implement RBAC in app plugins](https://grafana.com/developers/plugin-tools/how-to-guides/app-plugins/implement-rbac-in-app-plugins)
  guide (Grafana ≥ 11.6; the plugin requires 13.2). That client only answers actions under the app's
  prefix, so each plugin also has a **core-action client** for `plugins:write` and `plugins.app:access`
  on `plugins:id:yesoreyeram-entire-app` (app, §6.7 and `ensure-migrated`), `datasources:read` and
  `datasources:write` scopes (app, §6.2 and §6.6) and `datasources:write` on `datasources:uid:<uid>`
  (datasource, §6.8): an enforcement client with no prefix filter that
  searches by the one core action asked, with the plugin's own service-account token and the same
  permission-search `iam` permission (§6.5); if authlib can't search by action, Grafana's
  permission-search API is called directly with that token. It follows the write path's policy below.
  Phase 0 **gates** phase 1 on verifying each of these with the service account of the plugin that
  makes the check, not only the datasource's: without a working core-action path even default admins'
  writes fail closed. Clients are **process-wide**, shared by plugin ID,
  app URL and a hash of the service-account token, not per instance: Grafana recreates the app instance
  when its settings (the registry) change, and datasource instances are per connection, so per-instance
  clients would rebuild after every write and split caches per connection. A changed URL or token gets
  a new shared client.
- **Two paths, two freshness policies.** `WithCache` applies to a whole client, a prefix search caches
  every action together, and authlib's search client also **coalesces** concurrent searches and defaults
  to a five-minute cache. So:
  - **Write and core-action path** (`drafts:write`, `manifests:publish`, `manifests:delete`, the scoped
    `plugins:write` prerequisite of §6.7 on every write, the `datasources:write` check of §6.8, the
    `datasources:read` and `datasources:write` scope lookups of §6.2 and §6.6, the `capabilities` route
    of §6.6, the service-account checks of `drafts:read` and `registry:read` (RFC 0005 §6.3), and the
    `plugins.app:access` check of `ensure-migrated`): **no allow cache and no coalescing**. The two
    service-account actions are under the app's prefix, so they go through a **second, uncached** prefix
    client, never the cached draft-run one. Each request starts its own
    permission lookup **after** it arrives, so a request that starts after a revocation can't reuse an
    answer computed before it. If authlib can't be configured that way (phase 0 checks), this path calls
    Grafana's permission API directly with the service-account token instead of through the search
    client.
  - **Draft-run path** (`drafts:run`): cached for at most **30 s measured from when the lookup started**
    (not when it completed), the same window as registry propagation (REG-NFR-02). Caches are per
    replica and nothing invalidates them across replicas; the bound is 30 s on each. The cache holds
    the lookup's answer, so a cached **absence** of `drafts:run` also lasts up to 30 s.
  - **Accepted inconsistency (G3).** `capabilities` is uncached and the draft-run path is not, so for up
    to 30 s after a grant change the Test tab's state can disagree with a draft run on some replica: a
    revoked user may still run a draft there, and a newly granted user may be refused. The UI handles
    both: a draft run refused with `forbidden` shows "You can't run drafts right now. If your
    permissions just changed, try again in 30 seconds." with a **Retry** button and keeps the Test tab
    as `capabilities` said, instead of disabling it for the session. Tests grant and revoke `drafts:run`
    with injected clocks on two datasource instances and assert each disagreement ends within 30 s of
    the change.
- **Identity binding.** The token's subject must be the same user as `PluginContext.User` (login or
  UID claim, whichever the spike shows Grafana puts in the token) and its namespace must be
  `PluginContext.OrgID`'s, and both must equal the **service account's org** (read once per shared
  client with the service-account token and kept with it), because writes land in that org's settings;
  any mismatch is refused. Phase 0 and the production-checker tests cover a validly signed token from
  another org. The audit line and `publishedBy` (from
  `PluginContext.User`) can then never name someone other than the user who was authorized.
- **ID token source:** the `X-Grafana-Id` header of the resource or query request only — never a
  request body or query string. No user or no token is refused. Requests from alert evaluation
  (`FromAlert` header) are refused for `drafts:run` before any authz call (SEC-FR-09).
- **Bounds and fairness:** the token is verified locally (JWKS signature, expiry, identity binding)
  **before** a call slot is taken, so unverified callers never take one. Each authz call has a **5 s**
  timeout; at most **16** calls are in flight per process (one limiter for the whole process) and at
  most **2** per verified user; on the draft-run path only, identical concurrent checks (same user,
  action, scope) are coalesced into one call; on the draft-run path only, a **denial** is cached for 5 s per verified org, user, action and scope (caching a refusal can only refuse
  more there, and that path already accepts a 30 s window); write, core-action and `capabilities` checks never cache a denial either, so a write can't be refused by a stale denial that `capabilities` on another replica has already lifted. A caller over the per-user bound **waits in order** (at most 4 waiting per user, within the 5 s timeout) and gets `429` `too_many_checks` only when that per-user queue is full, so normal overlap (two page loads, a page load and a write) never fails; waiting beyond the timeout or the
  process bound is `503` `authz_unavailable`. A flood of requests from one user therefore holds at most
  2 slots and 4 queue places whatever the path; on the draft-run path its repeated denials are also
  answered from the denial cache, and on the write path every further request is a `429` before any
  call.
- **Internal calls are admitted separately.** RFC 0005's internal routes (`internal/drafts`,
  `internal/manifests`, and `ensure-migrated` from the datasource) all arrive with **one** identity, the
  datasource's service account, on behalf of every end user, so the per-user bound of 2 would make a
  third concurrent draft run (or published read in the `registry:read` fallback) a `429`. The
  **internal pool** admits a caller only when both hold:
  1. **the identity is the datasource's managed service account.** The app learns that account's org
     and ID once per shared client, with its own service-account token, and compares the **locally
     verified** token's org and service-account ID with it (never a login at request time). Phase 0
     **gates** this: it records how the app identifies the account Grafana manages for
     `yesoreyeram-entire-datasource` (a claim in the verified token naming the owning plugin, or one
     lookup with the narrowest read permission, then added to §6.5); if neither works, phase 1 doesn't
     start and the RFC is revised. No other service account is ever admitted, whatever it holds;
  2. **the route is one whose own reader action that identity is asked for**: `internal/drafts` and the
     datasource's `ensure-migrated` with `drafts:read`, `internal/manifests` with `registry:read`. The
     per-request check of that action still runs (inside the internal slot, uncached, §6.3) and decides
     the answer; admission never replaces it.

  Because admission depends only on the verified identity and the route, there is no admission record
  to bootstrap or refresh: the first call after start-up, and every call after a quiet period, goes
  straight to the internal pool. Every other caller, including any other service account, an account
  holding only `registry:read` on `internal/drafts`, and a user token on an internal route, goes
  through the **end-user** bound of 2 like a user, so its flood holds at most 2 end-user slots and never
  an internal one. Admitted calls get at most **4** checks in flight per process (3 user-driven and 1
  reserved for background calls, below); calls over their share wait in order in their own queue (at
  most 12 user-driven and 4 background waiting) up to the 5 s timeout, then `503` `authz_unavailable`
  (never `429`). The
  global cap stays 16 and is split so neither side can starve the other: end-user checks together hold
  at most **12** slots, and 4 are reserved for the internal pool. Tests: draft runs by three users at
  once all succeed; a flood from many users leaves internal calls their 4 slots; an internal flood
  never exceeds 4 slots; a cold start and a call after 60 s idle under a saturated end-user pool are
  admitted at once; a second service account holding only `registry:read` (or holding `drafts:read`)
  flooding `internal/drafts` holds at most 2 end-user slots while the datasource's draft and published
  reads succeed.

- **Per caller through the internal fetch (datasource).** The internal pool trusts the datasource to
  bound each end user, so the datasource holds a **per-caller fetch slot** for every internal fetch it
  makes, until that fetch completes:
  - a **draft** request takes it from its own `drafts:run` decision (cached, coalesced or fresh);
  - a **published** cache miss in the `registry:read` fallback takes it **without** any end-user
    authorization lookup, keyed by the verified `PluginContext` org and user (published queries make no
    authz call, §6.4);
  - requests with **no user** (alert evaluation, recorded queries, background refreshes) share one
    `background` key;
  - at most **2** fetches in flight per key per process, with at most 4 waiting in order within the
    5 s timeout; beyond that a user request is `429` and a background one `503`, before any internal
    call. Concurrent misses for the same manifest already share one fetch (`singleflight` in
    `pkg/plugin/registry.go` on `mvp`) and one slot, and a stale cached copy is still served while
    the next read isn't due, so refusals hit only true cold misses.

  One user requesting many distinct cold manifests, or many draft runs, therefore holds at most 2
  internal slots.

- **Background capacity is reserved, not shared** (several users together could otherwise hold all 4
  internal slots and fill the internal queue ahead of an alert's cache miss). Two rules, one on each
  side:
  - **Datasource:** user-keyed fetches together hold at most **3** internal fetches in flight per
    datasource process; the `background` key has **1** slot of its own that no user fetch takes. Users
    waiting for the 3 shared slots are served **round-robin by key**, so one user's queue can't sit in
    front of another's; the per-key bound above still applies.
  - **App:** the internal pool's 4 slots are split the same way, **3** for user-driven internal calls
    and **1** reserved for calls the datasource marks `background` (a request header), each with its
    own wait queue (at most 12 user-driven and 4 background waiting, then `503`). The marker is honoured
    **only** on a call already admitted to the internal pool, i.e. from the verified managed service
    account (above), whose token no browser holds; on any other caller it is ignored, and it only ever
    selects the reserved slot, never skips a check (the route's reader action is still checked). With
    several Grafana servers, each app process reserves its own background slot, so the reservation
    holds whichever replica a datasource's call reaches.

  Alerts and other user-less requests therefore always have one internal slot per process that user
  traffic can't take, and can't take more than one themselves. Tests: a single-user draft flood and a
  single-user published-read flood over distinct cold manifests, each alongside another user's
  published cache miss and an alert query, which complete within their timeout; **floods from three
  users at once, and from two datasource processes against one app process**, alongside an alert cache
  miss that completes within its timeout; a `background` marker sent with a user's token or another
  service account's token is ignored (end-user bound).

- **Errors (app)**, all value-free and never containing a token:

  | Class                                                         | Status | Code                  | Message                                                                                             | Error source |
  | ------------------------------------------------------------- | ------ | --------------------- | --------------------------------------------------------------------------------------------------- | ------------ |
  | Verified user lacks the action                                | 403    | `forbidden`           | "You need permission to publish manifests (role: Manifest publisher or Registry admin)." per action | downstream   |
  | Token invalid, expired, or identity/org mismatch              | 403    | `identity_unverified` | "Your sign-in could not be verified for this request. Reload the page and sign in again."           | downstream   |
  | No `X-Grafana-Id` on a request with a user (misconfiguration) | 503    | `authz_unavailable`   | "Permissions could not be checked. Try again; the server log has details."                          | plugin       |
  | Authz API error, timeout, process or internal-pool bound      | 503    | `authz_unavailable`   | same                                                                                                | plugin       |
  | Per-user bound reached                                        | 429    | `too_many_checks`     | "Too many requests. Try again in a moment."                                                         | downstream   |

  Role names in messages are the **declared** plugin roles that contain the action (from `plugin.json`),
  never the user's own grants. `respondError` marks 4xx downstream and 5xx plugin (REL-FR-01).

- **No org-role fallback.** `CanEditRegistry`'s `Role == "Admin"` check is removed, not kept as a
  fallback: a fallback would make every authz outage silently re-grant org admins and hide
  misconfiguration. The default grants give admins the same result through RBAC.
- **Single org.** Managed service accounts are single-org, so — as for registry writes today — the
  checks work only in the service account's org; elsewhere they fail closed. Not a regression; stated
  in README.

### 6.4 Datasource backend (drafts)

`pkg/plugin/drafts.go` keeps its shape and asks the checker for `drafts:run` instead of
`access.CanUseDrafts`. The datasource is its own plugin with its own service account, evaluating the
**app's** actions; phase 0 confirms this works and that `X-Grafana-Id` arrives on `QueryDataRequest`
and `CallResourceRequest` headers. `drafts:run` also keeps gating the datasource's draft read `manifest?draft=true` (SEC-FR-09 is not weakened, even though drafts are readable through the app settings). `draftRefusedMessage` is rewritten to "Only users allowed to run drafts can use unpublished drafts. Run the published manifest instead." (downstream); authz failures
are plugin errors with a value-free message. Published queries make **no** end-user authz call, so
dashboards and alerts are unaffected; in the `registry:read` fallback (§6.5) only the datasource's
registry fetch on a cache miss (at most every 30 s) is a service-account call, admitted through the
internal pool (§6.3). The datasource change ships in **phase 1** with the app's, so an author who
can save drafts can also test them.

**A draft request never runs published content.** Today a draft request on an entry without a draft
silently resolves the current revision (`registryEntry.pick` in `pkg/plugin/registry.go` on `mvp`
falls through to `Current`). From phase 1 a draft request (`draft=true` query or
`manifest?draft=true`) whose entry has **no stored draft** is refused with `400` `no_draft` ("This
manifest has no draft to run. Run the published manifest instead.", downstream) and nothing is
resolved or sent. This matters beyond convenience: once RFC 0005 moves drafts out of `jsonData`, a
replica that still reads drafts through the settings (a release-A replica, §6.5) sees no inline draft
for **every** entry, and with the old fall-through would run the published revision on a draft
request, including on a draft-only connection whose credentials were entered for a different host.
Because the refusal ships in phase 1, every release that can meet RFC 0005's storage (release A and
later) has it. Tests: a draft request on an entry without a draft is `no_draft` on a normal and a
draft-only connection; a release-A datasource whose token regained `plugins:write` reading settings
with drafts moved out refuses every draft request and sends nothing.

### 6.5 Service account permissions (`iam`)

| Plugin     | Today                                                                | Proposed                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ---------- | -------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| App        | `plugins.app:access`, `plugins:write` (this app), `datasources:read` | unchanged, plus the permission the enforcement client needs to search users' permissions, at the narrowest scope that works                                                                                                                                                                                                                                                                                                                                                                                 |
| Datasource | `plugins.app:access`, `plugins:write` (this app)                     | phase 1: unchanged, plus the same permission-search permission as the app; phase 2: `plugins:write` **removed**, replaced by the least read-only permission that returns the app's `jsonData`; if none exists (fallback), phase 2 (release A) adds `yesoreyeram-entire-app.registry:read` and keeps `plugins:write`, and RFC 0005 phase 1 (release B) removes `plugins:write` and adds `yesoreyeram-entire-app.drafts:read` together (§6.5 below); with RFC 0005 phase 1 in either case: plus `drafts:read` |

- Grafana's guide uses `users.permissions:read` on `users:*`, which lets a holder of the token list every
  org user's permissions. The token never leaves the backend, but it sits in both plugin processes. The
  phase 0 spike **gates** phase 1: it records the narrowest working scope, and README and SEC-FR-16
  record the residual risk.
- The datasource's `plugins:write` on the app is **write access it never uses** (it only reads,
  `pkg/plugin/registry.go`); a compromised datasource process could rewrite every manifest. It is
  removed **unconditionally** (SEC-FR-16; phase 2, or in the fallback release B below), because RFC 0005 requires that removal before the
  datasource may read drafts. Phase 0 measures whether Grafana returns an app's `jsonData` to a token
  without `plugins:write`. If yes, phase 2 switches the datasource's settings read to that permission
  and removes `plugins:write` in one release: drafts are still inline in `jsonData` then, so both
  published and draft reads keep working. If not (the **fallback**), the removal is split into two
  releases so that no running datasource, old or new, ever loses its read path for published queries:
  1. **Release A (phase 2):** the app ships the published-read route `GET internal/manifests/{name}`
     (RFC 0005 §6.3, §6.5; `registry:read`, service accounts only, uncached, internal pool) and the
     **Entire registry reader (service accounts)** role; the datasource's `iam` gains `registry:read`
     and **keeps** `plugins:write`; the datasource reads published manifests through the route and
     drafts through the settings, as before. Holding both is no wider than today (`registry:read`
     reads only what `plugins:write` already reads).

     **Release A keeps the old published read as a compatibility path.** During A's rollout a
     release-A datasource's call can reach a pre-A app replica that has no `internal/manifests` route
     (`404`), and a pre-A replica restarting re-registers its exact `iam` set, removing
     `registry:read` from the shared account (`403 forbidden` on the route). For exactly those two
     answers, and only in release A, the datasource reads the published revision through the settings
     as before A, with the `plugins:write` that A still holds, and counts it in
     `entire_registry_read_path_total{path="settings_compat"}`. This is not an authorization fallback
     (T2): both paths are authorized for the same identity and return the same published content, and
     no draft is ever read this way. Every other refusal or error on the route (`503`,
     `identity_unverified`, a body that doesn't parse) fails as before, with the stale-copy rule of
     REG-NFR-03. **Release B removes the compatibility path** together with `plugins:write`, so it
     never exists where it could read more than the route. Tests: a release-A datasource against a
     pre-A app (route `404`) and against pre-A permissions (`registry:read` absent) serves published
     queries and alerts; a `503` from the route is not retried through the settings; release B has no
     settings read (a test fails if it is reachable).

  2. **Release B (RFC 0005 phase 1):** the datasource's `iam` loses `plugins:write` and gains
     `drafts:read` in the **same** release as RFC 0005's draft snapshot route, and the datasource reads
     drafts through that route. The token never holds `drafts:read` and `plugins:write` together.
     Release B requires release A to be **fully rolled out** first: a replica older than A still
     reads published manifests through the settings and would lose them, so the CHANGELOG marks
     release A as a **required upgrade stop** and the README upgrade note says not to skip it.

  **Mixed versions during a rolling upgrade.** The managed account's permissions are shared by every
  replica and change when the first server of the new version registers the plugin, while older
  replicas keep running until drained. Phase 0 **gates** the fallback on verifying that Grafana sets the
  account's permissions to exactly the registering version's `iam` set (not a union), so an old replica
  restarting mid-rollout restores its own set and never adds `drafts:read` next to `plugins:write`.
  During release A's rollout nothing is removed, so every replica keeps both reads. During release B's
  rollout a release-A replica still reads drafts through the settings and gets `403` once
  `plugins:write` is gone: its draft runs and `manifest?draft=true` **fail closed** with the
  datasource's retry message (§6.6) until it is drained, while its published reads keep working through
  `registry:read`, which both releases hold. Dashboards and alerts therefore never lose their read path;
  only draft runs on a not-yet-upgraded replica wait for the rollout.

  **A late release-A registration is reconciled, and never runs published content for a draft.** With
  exact-set registration, a release-A replica (re)starting after the last release-B registration puts
  back A's set: `plugins:write` returns and `drafts:read` goes. Two consequences, each handled:
  1. **No published content for a draft request.** That replica's settings read succeeds again but
     finds no inline draft (RFC 0005 moved them out); phase 1's `no_draft` rule (§6.4) refuses every
     draft request there, so nothing published runs in place of a draft, on a draft-only connection or
     any other.
  2. **Final permission reconciliation.** Draining A doesn't by itself re-register B, so the shared
     account could keep `plugins:write` and lack `drafts:read` after the rollout. Release B's app
     checks the datasource's managed account at start-up and every 5 minutes with its existing
     permission-search permission (§6.5 table): if the account holds `plugins:write` on the app or lacks
     `drafts:read`, it sets `entire_datasource_permissions_mismatch` to 1, `GET .../health` reports
     `datasourcePermissions: "mismatch"`, and the datasource's draft runs keep failing closed. The
     README upgrade note for release B ends with a **required final step**: after the last release-A
     replica is drained, restart (or reload the plugins on) one release-B server so its registration is
     last, and check that the health field reads `ok`. The release-B CHANGELOG repeats it. Tests: a
     release-A registration after release B's sets the metric and health field and draft runs fail
     closed; a release-B re-registration clears both.

  Tests: an integration test runs a
  release-A datasource against release-B permissions (published query succeeds, draft run refused with
  `forbidden` and no fallback to another path) and a release-B datasource against release-A permissions
  (draft run refused until `drafts:read` exists); e2e runs a published query and a draft query as admin
  immediately after each upgrade.

### 6.6 Frontend (`src/shared/permissions.ts`)

`ACTIONS.editRegistry` (`plugins:write`) is **deleted**: the frontend no longer asks `hasPermission`
for it. (Until phase 4 the server still requires `plugins:write` on the app for writes, §6.7; the UI
learns that from the server, below.) `Permissions` becomes:

```ts
interface Permissions {
  canWriteDrafts: boolean; // New manifest, Save/Discard draft, History "Restore"/"Load into editor"
  canRunDrafts: boolean; // Test tab on drafts (TestTab canTestDrafts)
  canPublish: boolean; // Publish; Add samples also needs canWriteDrafts
  canDelete: boolean; // Delete and "Delete anyway" (force)
  canCreateConnections: boolean; // unchanged: datasources:create
}
```

**Source: the server, not `hasPermission`.** Grafana's `hasPermission(action)` reads the boot-data
action map, which has no scopes, so it can't tell `plugins:write` on this app from a grant on another
plugin. The four registry flags therefore come from the app's read-only `GET capabilities` route
(§6.2), which answers for the caller with the **same** `Checker` as the write routes, uncached: one
prefix search for the registry actions, one `AllowedOn(plugins:write, plugins:id:yesoreyeram-entire-app)`
and one `GrantedScopes(datasources:write)` (three calls made **one after another**, so a `capabilities` request
holds one per-user slot at a time). A `429` or `503` from `capabilities` is transient: the UI keeps the
last answer (or, on first load, shows actions disabled with "Checking permissions…"), retries with
backoff, and never shows the "permissions changed" message for it. Tests: two page loads at once, and a
page load plus a write, all succeed. It returns:

```json
{
  "held": { "draftsWrite": true, "draftsRun": false, "publish": false, "delete": false, "appSettingsWrite": false },
  "effective": { "canWriteDrafts": false, "canRunDrafts": false, "canPublish": false, "canDelete": false },
  "partialRoleRule": true,
  "connectionEditScopes": ["datasources:uid:abc"]
}
```

- `held` is the **raw** presence of each of the caller's own actions (the four user actions and scoped
  `plugins:write` on this app); `effective` applies the full-set rule (§6.7) and is what enables a
  button. The UI hides write actions only when `held` has **no** registry action (§8) and otherwise
  shows the ones `effective` refuses as disabled, with the partial-role message when `partialRoleRule`
  is the reason, so a `drafts:write`-only user sees disabled buttons and why, not a read-only page. This
  reveals only the caller's own grants (T9). Tests: `drafts:write` only (disabled, partial-role reason),
  no action (hidden), the full set.
- `connectionEditScopes` is the caller's own `datasources:write` scopes; the UI matches them locally
  against the connections it already lists (`listConnections`, `/api/datasources`), with
  `datasources:*` and `datasources:uid:*` matching all. It feeds the Test tab's connection picker (§8)
  and the draft-definition mode below. It is a **hint, fail closed**: if the lookup fails, it is `null`
  and every connection counts as not editable (picker marked, draft-definition mode off with
  "Permissions could not be checked."); the server still decides every run (§6.8) and every connection
  write (Grafana). Test: a user who can edit one of two connections sees only that one as editable.

`canCreateConnections` stays on `hasPermission` (`datasources:create` is unscoped). If the
route fails, every write action is disabled with "Permissions could not be checked." and a **Retry**
button (fail closed). Until phase 4, `canWriteDrafts`, `canPublish` and `canDelete` are each true only
when the user holds **all three** write actions and `plugins:write` on the app (§6.7); otherwise write
buttons are disabled with the partial-role message, so a Manifest author, or a user holding the three
actions and `plugins:write` only on another plugin, never sees an enabled Save the server would
refuse. At page load the UI shows an action exactly when the server would allow it, and the server
never trusts the UI (G3).

**Grants changed during a session** can't be refreshed in place:

- a `403 forbidden` first re-fetches `capabilities` once; only if it agrees that the action is no longer
  held does the UI disable that action and show "Your permissions changed. Reload the page to update
  them." (writes never use a denial cache, §6.3, so this agrees except during a revocation in flight);
- until phase 4, a `403 partial_role_unsupported`, or a `403 forbidden` on any write route, also
  re-fetches `capabilities` once first; only if the refreshed `effective` flags no longer allow writes
  does the UI disable **every** registry write action (the full-set rule makes them stand or fall
  together) with the same reload message. If the refresh still allows the write (a grant restored in
  between) nothing is disabled and the page shows "The server refused this change. Try again." with a
  **Retry** button; if the refresh fails, the `capabilities` failure rule above applies (actions
  disabled with "Permissions could not be checked." and **Retry**, never the reload message);
- `connection_owner_required` applies to one connection and `identity_unverified` to the sign-in, so
  they show their own messages and disable nothing;
- a draft run refused with `forbidden` by the datasource may come from its 30 s cache (§6.3, accepted
  inconsistency), so it shows the retry message there and disables nothing.

Tests: the three write actions with `plugins:write` on another plugin only (all writes disabled, the
server refuses); revoking `manifests:delete` mid-session, then Save returning
`partial_role_unsupported`, disables Save, Publish and Delete; a write `forbidden` whose refreshed
`capabilities` allows writes again (grant restored) disables nothing.

**Publish publishes what was reviewed.** Today the editor publishes its unsaved text
(`src/shared/registry.ts` `publish(name, manifest, …)`). With publish-by-`etag`:

- **Publish** is enabled only when a stored draft exists **and** the editor has no unsaved changes; it
  calls `publish-preview` for the stored draft's `etag`, its confirmation shows that server-computed
  summary, and confirming sends `publish` with the same `etag` and the returned `summaryDigest`.
- A user with `drafts:write` and `manifests:publish` gets **Save and publish**, shown as one button only
  to users who hold both: **save → `publish-preview` of the `etag` the save returned → show the summary
  and wait for confirmation → `publish` with that `etag` and `summaryDigest`**. Cancelling leaves the
  saved draft; a `409 preview_stale` reloads the entry and asks again.
- A publish-only user with unsaved changes (e.g. after History "Load into editor") sees Publish
  disabled with "Save the draft first. Saving needs permission to draft manifests."; the UI never saves
  implicitly for them.
- A new manifest is published by saving it first (Create needs `drafts:write`).
- Tests: new manifest, dirty draft, history-loaded edit, publish-only and publish-and-draft users.

**Connections for draft definitions.** `ConfigEditor` builds its form from `entry.current`, so a
manifest that was never published can't be configured, and a draft that adds a required connection
field can't be tested. In phase 1 the editor offers a **draft definition** mode, only on a **new**
connection (including **Create a test connection for this draft**, below) or on a connection that is
already draft-only, when a draft exists, the user holds `drafts:run` and `datasources:create` for a new
connection or `datasources:write` on the existing one (from `connectionEditScopes` above, fail
closed): the form is built from the draft and the values are saved in the connection's settings as
usual. Whoever configures it is its owner; running drafts on it follows §6.8.

- **Every connection saved in draft-definition mode is draft-only**, whether its manifest was ever
  published or not, because its settings were entered for the draft (a new host, other auth) and the
  published revision may send them somewhere else. The editor stores `jsonData.draftOnly: true`, and
  the datasource enforces it before resolving anything: published queries (dashboards, Explore,
  alerts, recorded queries) are refused with `400` `draft_only_connection` ("This connection is for
  testing a draft. Run the draft from the manifest's Test tab, or use the connection with the
  published manifest."), `manifest` without `draft=true` likewise, and **Save & test** executes
  nothing: the health check returns `UNKNOWN` with "Saved. This connection tests a draft, so it isn't
  checked against the published manifest. Run the draft from the manifest's Test tab." A missing or
  non-boolean flag counts as not draft-only; only a `datasources:write` holder can change it, and they
  already control the connection.
- **Old builds can't run a draft-only connection** (a rolling upgrade, or a downgrade, puts a backend
  that ignores `draftOnly` next to an editor that sets it). A draft-only connection therefore stores
  its manifest name under a **new key**, `jsonData.draftManifest`, and leaves `jsonData.manifest`
  **empty**; the editor never writes both. A backend older than phase 1 reads only
  `jsonData.manifest`, finds no name and refuses every request ("this connection has no manifest",
  `NameFromSettings` in `pkg/plugin/registry.go` on `mvp`), so Save & test, published queries and
  alerts send nothing on it, during the rollout and after a downgrade. The phase-1 backend treats a
  connection with `draftManifest` set as draft-only whatever `draftOnly` says, and refuses a connection
  with both keys set (`400` `invalid_connection`). Tests: a phase-1 editor's draft-only connection
  against the pre-phase-1 backend (Save & test, a published query and an alert query send nothing to
  any host); the same after a simulated downgrade; both keys set is refused.
- **Explicit conversion.** A draft-only connection follows the published manifest only after its
  owner chooses **Use with the published manifest** in the editor, enabled only when the manifest has
  a published revision. The confirmation shows that revision's execution-relevant settings (base URL or
  driver, host and auth types, §6.8) next to the connection's values, and saving clears `draftOnly`,
  moves the name from `draftManifest` to `manifest`, and records the confirmed revision as
  `jsonData.minRevision`. Nothing converts a connection implicitly, publishing included: when its draft
  is published the connection stays draft-only until its owner converts it.
- **Conversion runs at least the revision its owner confirmed.** The datasource's registry cache is
  per process and survives a connection's reconfiguration (30 s fresh, up to 10 min stale on read
  failure, `cacheTTL` and `staleTTL` in `pkg/plugin/registry.go` on `mvp`), so it could still hold an
  older revision with another host. For a connection with `minRevision`, the datasource refuses to run
  any resolved revision below it: a cached copy below it forces a fresh read, and if that read fails or
  also returns an older revision the request is `503` `registry_unavailable` (plugin) and nothing is
  sent; the stale-copy rule never serves a copy below `minRevision`. Later revisions run as for every
  connection (publishing is credential-bearing, §3 item 4). Tests: with revision 1 (host A) warm in the
  cache, publish revision 2 (host B), convert confirming 2, query at once: nothing reaches A; the same
  with the registry read failing: `503` and nothing sent.
- **Live connections are never put in this mode.** On a connection that follows a published revision
  (not draft-only) the mode is not offered, because its settings are shared with live queries
  (switching auth from bearer to basic for a draft would break them); the editor offers **Create a test
  connection for this draft** instead, which opens a new, draft-only connection prefilled with the
  non-secret settings (secrets are entered again).

Draft execution stays behind the draft-run checks. Tests: a never-published manifest that needs URL,
auth and fields; an existing manifest whose draft adds a required field; a test connection for a
draft that **changes the host** of a published manifest, where Save & test, a published query and an
alert query send nothing to either host; conversion refused while unpublished and showing the
published host when allowed; publishing the draft leaves the connection draft-only; the mode absent on
a published connection; an auth or URL change for a draft never reaches the live connection's
settings.

### 6.7 Partial roles wait for a compare-and-swap store

Registry writes are serialised **per process** only: `Service.update` (`pkg/registry/service.go`) takes
a process-local mutex, reads the whole settings document, checks the entry's `etag` and saves the whole
document with an unconditional `POST` (`pkg/registry/grafana.go`, `SaveSettings`). On several replicas,
a draft save on replica A that read the registry before replica B published or deleted **another**
manifest can write the old state back. Today every writer is an org admin, so this is a lost update
(REG-FR-07 is `Partial` for that reason). Once a user may save drafts **without** publish or delete
rights, the same race lets them undo a publish or a delete — an authorization failure.

Grafana's plugin settings API offers no conditional write, so this RFC takes the strict option:

- **Writes need the full set until the store has compare-and-swap.** Until REG-FR-10 (an App Platform
  store with `resourceVersion` preconditions) is done, every registry write route requires the caller to
  hold **all three write actions** (`drafts:write`, `manifests:publish`, `manifests:delete`) **and
  `plugins:write` on the app** (scoped core check, §6.3), in addition to the route's own action. The
  race isn't limited to the registry: `SaveSettings` posts `enabled` and every other `jsonData` key, so
  a stale registry write can also restore app settings a plugin administrator changed; until writes are
  isolated, only someone who could make those settings changes anyway may write. A user without the full
  set gets `403` `partial_role_unsupported`: "Separate author and publisher roles need a registry store
  that detects concurrent writes across Grafana servers. Until then, writing manifests needs the
  Registry admin role and permission to change the app's settings." Default installs are unaffected
  (admins hold all of these); `drafts:run` alone is not a write and can be delegated now.
- **The UI derives the same condition** (§6.6): until phase 4 every write button needs the full set,
  and a user holding only some registry actions sees them disabled with the partial-role message.
- **Phase 4** lifts the rule once the registry writes through a store whose save fails when anything in
  it changed since the read, and the cross-replica race is covered by a two-backend integration test.
- The roles ship in phase 1 anyway, so assignments can be prepared; phase 4 lifts both the full-set rule
  and the `plugins:write` condition together, in the server and the UI.

### 6.8 Draft runs can't redirect or expose a connection

A draft run uses a connection's stored secrets however the **draft** says
(`pkg/plugin/urlbuild.go` `baseURL` takes a static URL from the manifest; `pkg/plugin/runtime.go`
`setAuth` attaches the connection's auth; `pkg/plugin/sql.go` `sqlValue` binds `${config.<secret>}`).
Today only org admins run drafts. A delegated author who can merely **query** a credential-bearing
connection could otherwise:

- point the draft at a host they control and receive the connection's token;
- keep the origin but call a path that echoes credentials (or a tenant path they control on the same
  origin), since response values aren't redacted (`toFrame`, AUTH-NFR-07 is open);
- change a SQL statement to `SELECT` a bound secret field, returned unredacted.

Comparing destinations or placements can't rule these out: any change to a request, statement, param,
frame mapping or execution setting can change what is sent or what comes back. And a connection with
no stored secret can still be privileged: a passwordless database or an HTTP service may trust
Grafana's network identity. Query access is not the right boundary for **any** connection, so the rule
is **byte-identity or owner authorization**:

- On a connection that is **not** draft-only, a draft query runs with `drafts:run` alone only if the draft's **execution-relevant manifest** and
  that **query** are **byte-identical** to the published revision's. The execution-relevant manifest is
  the whole manifest **except** the other queries and an explicit allow-list of descriptive **schema
  paths** (descriptions, labels and placeholders, below); so `kind`, SQL
  `driver`, URL mode and base URL, auth types and placement, declared fields, limits and every other
  field are compared. The query is the **whole query object** except the same descriptive allow-list:
  request or statement, params, defaults, frame mapping, SQL `format` and every other field. Such a
  run sends exactly what the published query sends, which the user can already run.
- **Anything else** — a changed or new query, any change to the execution-relevant manifest (a
  driver-only change included), or a manifest with no published revision — additionally requires
  `datasources:write` on **that connection** (`datasources:uid:<uid>`), checked on the write and
  core-action path (no cache, no coalescing). Without it the run is refused with `403`
  `connection_owner_required`: "This draft changes what the connection runs. Running it needs permission
  to edit the connection." This applies whether or not the connection holds secrets. There is no
  "run without credentials" fallback: a silently credential-less run would hide the change.
- **No byte-identity exemption on a draft-only connection.** The exemption rests on "the user can
  already run the published query on this connection", which is false for a draft-only connection
  (§6.6): its credentials were entered for the draft, possibly for another host, and published
  execution is refused until its owner converts it. If its stored draft were reset to the published
  definition, the exemption would let anyone with query access and `drafts:run` send those credentials
  to the published host without edit rights. So **every** draft run on a draft-only connection
  (`draftManifest` or `draftOnly` set) requires uncached `datasources:write` on that connection,
  whatever the comparison says. Test: a draft identical to the published revision, run on a draft-only
  connection by a user with query access and `drafts:run` only, is refused with
  `connection_owner_required` and sends nothing.
- **The allow-list is a list of exact schema paths, never key names.** Each entry is a full JSON
  pointer pattern into the manifest schema (`pkg/manifest/manifest.go` on `mvp`), e.g. `/description`,
  `/url/description`, `/url/placeholder`, `/connection/fields/*/label`,
  `/connection/fields/*/placeholder`, `/connection/fields/*/description`, `/queries/*/label` and
  `/queries/*/params/*/label|placeholder|description`, where `*` stands only for an array index at that
  one level. A key named `description`, `label` or `placeholder` anywhere else is compared like any
  other value; in particular every key and value of the request maps (`headers`, `query`), bodies and
  statements, and every non-listed param field, is always compared, whatever its name (`Request.Query`
  and `Request.Headers` are free-form `map[string]string` on `mvp`). The exempt paths are pinned by a
  table test against the schema. Tests change a `description` header and a `description` query
  parameter in a draft and assert `connection_owner_required`; changing `/queries/0/label` alone runs
  with `drafts:run`.
- A new descriptive path joins the allow-list only by an RFC amendment; unknown fields are compared.
- **One snapshot for check and run.** The datasource resolves the registry entry **once** per draft
  request and keeps an immutable snapshot of both the draft and the published revision (including the
  selected query); the comparison and the execution use that same snapshot, and nothing re-resolves the
  draft in between (today `grafanaRegistry.Resolve` fetches drafts afresh, `pkg/plugin/registry.go`). A
  test changes the stored draft between the check and execution and asserts the changed draft is not
  run.
- The check runs **before** any request is built or any secret is read into the request.
- In practice a delegated author tests changed queries against a connection they own (hold
  `datasources:write` on), such as a test connection; that is the intended workflow, and the Test tab
  says so (§8).
- This is phase 1, together with the datasource's `drafts:run` check: delegating `drafts:run` without it
  would widen today's exposure.

### 6.9 What changes elsewhere

- **Requirements:** REG-NFR-04's "only users with `plugins:write`" becomes "users holding the registry
  actions (RFC 0004)"; UI-FR-12 is superseded by UI-FR-16; REG-NFR-06 is **reworded** (it asked to honour custom `plugins:write` grants, which this RFC
  replaces) to "registry writes and draft runs honour the plugin's registry actions (RFC 0004)" and is
  then done by SEC-FR-11 and SEC-FR-14; SEC-FR-09 is revised from "registry editors" to "holders of
  `drafts:run`", keeping the alert and missing-user refusals and noting drafts are readable through the
  app settings. These rows change when the RFC is accepted.
- **README** "allows only org admins" and the `iam` lists (lines 52 and 59) are rewritten in phase 1.
- **Unchanged:** registry storage, the `etag` protocol, validation, the audit line's fields (actor is
  still the server-side user, AUD-NFR-01), the 30 s registry cache, and who can read manifests and
  connections. Writes are still saved by the app's service account.

## 7. Security considerations

| #   | Threat                                                                                                                                                                                                                                                           | Mitigation                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | Requirement         |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------- |
| T1  | **Forged or mismatched identity**: a crafted token, or a valid token for another user or org than `PluginContext`.                                                                                                                                               | Signature and expiry verified against Grafana's JWKS by authlib; only the `X-Grafana-Id` header is read; subject must match `PluginContext.User` and namespace `PluginContext.OrgID`, else refused.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | SEC-FR-12           |
| T2  | **Authz outage re-grants access** through a fallback.                                                                                                                                                                                                            | No fallback; every error, timeout or saturation is a refusal (`503`, value-free); tests inject each failure.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | SEC-FR-12           |
| T3  | **Stale grants** after a role is revoked.                                                                                                                                                                                                                        | Uncached, uncoalesced checks for writes, core actions and the service-account actions (`drafts:read`, `registry:read`, `plugins.app:access`); 30 s cache per replica for `drafts:run`, its UI disagreement bounded and handled (§6.3).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | SEC-FR-13           |
| T4  | **Route without a check** added later.                                                                                                                                                                                                                           | Routes registered only from a table with a non-empty action; start-up panic otherwise; test walks the table.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | SEC-FR-11           |
| T5  | **Draft runs from alerts or without a user** bypass review.                                                                                                                                                                                                      | `FromAlert` and missing user refused before the authz call (SEC-FR-09 unchanged).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            | SEC-FR-14           |
| T6  | **Direct settings writes** by `plugins:write` holders bypass validation and audit.                                                                                                                                                                               | From phase 4 authors no longer need `plugins:write` (until then every writer holds it, SEC-FR-18, so the bypass population is unchanged); docs tell admins not to grant it for authoring after phase 4; runtime re-validates on resolve (unchanged); a publish digest binds the exact stored bytes, so an `etag`-preserving direct write can't ride a publish. Org admins remain trusted (§4).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | SEC-FR-15, UI-FR-16 |
| T7  | **Publisher writes unreviewed content**: `manifests:publish` used as a write.                                                                                                                                                                                    | Publish promotes the stored draft at an `etag`, or a history revision; it takes no manifest; it needs the `summaryDigest` of a preview over the exact stored bytes; the preview lists the connections that will run the change (filtered by `datasources:read`) and highlights execution-relevant changes; Add samples' single confirmation never publishes a sample that a connection already follows; the role descriptions state that publishing is credential-bearing (§3 item 4).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | SEC-FR-11           |
| T8  | **Over-privileged service accounts**: the datasource can write the registry; new permission-search permission.                                                                                                                                                   | Datasource drops `plugins:write` whatever the spike finds: in phase 2 with a read-only permission, or in the fallback in RFC 0005 phase 1 together with `drafts:read`, after phase 2 moved published reads to the `registry:read` route; the token never holds `drafts:read` and `plugins:write` together, and mixed-version replicas keep published reads (release A's settings compatibility path for a pre-A app or registration, removed in release B), a late release-A registration is detected (metric, health) and fixed by a required final re-registration of release B (§6.5); service-account roles have no grants and answer only service-account subjects; narrowest permission-search scope is a phase 0 gate; residual risk in README.                                                                                                                                                                                                                                                                                                                                                                                                       | SEC-FR-16           |
| T9  | **Information disclosure** in refusals.                                                                                                                                                                                                                          | Messages name only the missing action and the built-in role granting it; the UI already exposes the user's own actions through `hasPermission`, so this reveals nothing new; never other users' permissions.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | SEC-FR-17           |
| T10 | **Token leakage** in logs, traces or errors.                                                                                                                                                                                                                     | ID and service-account tokens never logged or put in spans or errors; authz client spans record host and path only.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | SEC-FR-17           |
| T11 | **Resource exhaustion** through authz calls.                                                                                                                                                                                                                     | Token verified locally (signature, expiry, identity) before a slot is taken; 5 s timeout; 16 in flight per process: at most 2 per verified user with 4 waiting in order (`429` only when that queue is full) and 12 for all end users together; 4 reserved for the **datasource's managed service account** on its internal routes with each route's own reader action (no other service account, no admission record; wait in their share's queue, at most 12 user-driven and 4 background waiting, then `503`); the datasource holds per-user (and one background) fetch slots, 2 each, for draft and published internal fetches, user fetches together at most 3 per datasource process served round-robin by key, and 1 slot reserved for the background key; the app's internal pool likewise reserves 1 of its 4 slots, with its own queue, for calls the verified managed account marks `background`; denials cached 5 s per org, user, action and scope **on the draft-run path only**, where checks are also coalesced and cached; refused body is never parsed (check first). One end user holds at most 2 authz slots and 2 internal fetch slots. | SEC-FR-12           |
| T13 | **Cross-replica lost update undoes a publish or delete** by a user without those actions.                                                                                                                                                                        | Partial-role writes refused until a compare-and-swap store exists (REG-FR-10); phase 4 lifts it with a two-backend test. Without CAS an `AppAccessNoInput` call never writes; the migration runs inside a full-set writer's own write request, including the migration-only `registry/migrate` write route a full-set writer's page load calls (§6.2), with interleaving and reader-first upgrade tests.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | SEC-FR-18           |
| T14 | **Exfiltration through a draft**: an author redirects or reshapes a draft (new host, echoing path, `SELECT` of a secret, another driver) and runs it against a connection, with or without secrets; or credentials entered for a draft reach the published host. | Only draft queries byte-identical to the published query, with a byte-identical execution-relevant manifest, run with query access; descriptive exemptions are exact schema paths, never key names; anything else needs `datasources:write` on that connection, checked uncached before any request is built; connections configured for a draft are draft-only (no published query or health request) until their owner converts them, store the manifest under `draftManifest` so older builds find no manifest, and need `datasources:write` for **every** draft run (no byte-identity exemption); conversion records the confirmed revision as a minimum the cache can't undercut; a draft request on an entry without a draft is refused, never resolved to the published revision (§6.4, §6.6, §6.8).                                                                                                                                                                                                                                                                                                                                                  | SEC-FR-19           |
| T12 | **Lockout** (Enterprise/Cloud only: OSS can't change grants): every grant removed.                                                                                                                                                                               | Org admins re-grant roles in Grafana's role UI; documented. No plugin-side override (it would be T2).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | docs                |

**Stricter-option decisions taken:** no org-role fallback (T2); writes never cached (T3); unmapped
routes refused (T4); publish can't carry content (T7); the datasource loses write access it doesn't
need, before it may read drafts, whatever phase 0 finds, and the permission-search scope is a gate, not a hope (T8); partial roles
wait for a compare-and-swap store, and a migration is never written by a caller without write actions; it rides inside a full-set writer's own write request (T13); a draft can't move credentials without connection-edit rights, and connections configured for a draft stay draft-only until converted (T14); internal-pool admission is pinned to the datasource's managed identity, a phase 0 gate (T11); in the fallback the datasource's `plugins:write` is removed only with RFC 0005 phase 1, after a required upgrade stop that moves published reads, with a detected, required final re-registration (T8); draft-only connections never get the byte-identity exemption, are invisible to older builds and never run a revision below the one their owner confirmed, and a draft request never falls back to published content (T14); background work keeps a reserved internal slot on both sides (T11); Add samples skips any sample a connection already follows (T7).

## 8. UX

- **Unchanged for most users.** OSS admins see what they see today.
- **Hide or disable.** A user holding **no** registry action keeps today's read-only page with no write
  actions (UI-FR-11, `tests/readOnly.spec.ts`). A user holding **some** sees the others **disabled**, so
  they know the step exists and whom to ask.
- **Accessible disabled buttons.** A natively `disabled` button can't take focus, so its tooltip never
  reaches keyboard or screen-reader users. Unavailable actions use `aria-disabled="true"`, stay
  focusable, ignore clicks, and carry the reason through `aria-describedby`, also shown in a `Tooltip`.
- **Copy** (sentence case; works on OSS, where roles can't be assigned):
  - read-only banner: "You can view and test published manifests. Ask an administrator for permission
    to draft manifests.";
  - Publish tooltip: "You need permission to publish (Manifest publisher role)."; Delete: "You need
    permission to delete manifests (Registry admin role)."; Add samples: "You need permission to draft
    and publish manifests.";
  - server errors show in the page's existing `Alert` with the server's message, which carries the raw
    action ID (e.g. `yesoreyeram-entire-app.manifests:publish`); `authz_unavailable` shows with a
    **Retry** button.
- **Delete** lives in the History tab; its `ConfirmModal` "Delete anyway" (force) uses `canDelete`
  too, and a `403` inside the modal closes it and shows in the page `Alert`.
- **Test tab:** connections the user can't run a changed draft on are
  marked in the connection picker ("Needs edit permission for changed queries"), from `capabilities`
  `connectionEditScopes` (§6.6; every connection marked if that lookup failed), instead of failing
  only after **Run**; the server still decides.
- Components: `@grafana/ui` `Button`, `Tooltip`, `Alert`, `ConfirmModal`; no custom components.

## 9. Observability, testing and docs

**Observability**

- Counter `entire_authz_checks_total{plugin, action, outcome}` with `outcome` in
  `allowed | denied | error` (bounded labels, OBS-NFR-01); a rising `error` count means
  misconfiguration (no ID forwarding, missing service-account token).
- A `warn` log per `error` outcome with the error class (`no_id_token`, `invalid_token`,
  `identity_mismatch`, `authz_unreachable`, `authz_timeout`, `authz_saturated`), never a token; a
  `debug` line per denial with action and user login.

**Testing**

- **Go unit:** route × action × outcome (allowed, denied, error, timeout, saturation, no token,
  identity mismatch, alert header) with the fake `Checker`; refused requests never read the body; `403`
  marked downstream and `503` not; publish promotes the draft at the `etag` and refuses a changed
  draft, a missing draft and an unknown revision; `etag: null` drafts create atomically; the route
  table test. The production checker against an `httptest` Grafana serving JWKS and permission search:
  expired token, other-org token with a valid signature, other-user token, API `500`, slow API.
  Cache tests with an injected clock: a revoked write is refused on the very next call; draft runs
  within 30 s.
- **Jest/RTL:** `permissionsFrom` for every combination of the four actions; buttons hidden (no
  action), enabled, or `aria-disabled` with an accessible description; keyboard focus reaches a
  disabled Publish; after a `403` the action is disabled locally with the reload message; Retry on
  `authz_unavailable`; a flood of denied writes from one user while another user's write succeeds (Go);
  axe. The existing
  `permissions.test.ts`, `ManifestsPage.test.tsx` and `ManifestPage.permissions.test.tsx` move from
  `editRegistry` to the new flags in phase 1.
- **e2e (OSS, CI matrix):** admin sees and uses every action (`tests/app.spec.ts`), so a missing grant
  fails CI; an `Editor` fixture user next to the `Viewer` one is read-only; `tests/readOnly.spec.ts`
  copy updated. Any toggle phase 0 needs is added to `docker-compose.yaml`, which CI uses.
- **e2e (Enterprise, phase 3):** a separate workflow (`schedule` and `workflow_dispatch`, never a
  required check) that runs only when the `GRAFANA_ENTERPRISE_LICENSE` secret exists and skips at job
  level otherwise; a setup fixture assigns roles through `/api/access-control/users/:id/roles`. **Before
  phase 4** (SEC-FR-18 in force): an `Editor` with **Manifest author** is refused a draft save with
  `partial_role_unsupported`; an `Editor` granted only `drafts:run` (custom role) runs a draft with the
  byte-identical draft query and is refused (`connection_owner_required`)
  a changed one. **After phase 4:** the author saves a draft, runs it, and is refused publish by the
  server even when calling the endpoint directly.

**Docs:** README "Permissions" section (actions, roles, defaults, the direct-write boundary, single-org
limit, Enterprise/Cloud assignment, lockout recovery, residual service-account risk);
`docs/development.md` (testing roles locally); requirement rows.

## 10. Alternatives

1. **Honour `plugins:write` through the authz API (REG-NFR-06 as written).** Fixes the UI/server
   mismatch but keeps authoring tied to the permission that bypasses the backend (T6) and can't
   separate drafting from publishing. Rejected as the end state.
2. **Keep the org-role check and add an app setting listing "author" teams.** Reinvents RBAC in
   `jsonData`, which `plugins:write` holders can edit; no Grafana UI or audit for assignments. Rejected.
3. **Gate pages with `includes[].action`.** Useful only if reads were restricted, which is a non-goal.
   Deferred.
4. **Object-scoped actions now** (`manifests:publish` on `manifests:name:x`). Needs a scope resolver
   and storage that knows manifests as resources; deferred to REG-FR-10.
5. **Keep publish-with-body and require `drafts:write` on every publish.** Simpler, but then publish
   always includes write and no role can only publish reviewed drafts. Rejected (T7).
6. **The datasource asks the app backend for draft decisions**, so only the app's service account needs
   the permission-search permission. It would have to pass the user's ID token in a request body
   between plugins, which §6.3 forbids, and adds a hop to every draft run. Rejected; revisit if the
   phase 0 scope is broad.

## 11. Pros and cons

**Pros:** least privilege for the most powerful capability in the app; from phase 4 authoring no
longer needs `plugins:write`; publish becomes a real review step; fixes the UI/server mismatch; gives RFC 0001's
separation of duties a checkable model; zero change for default installs.

**Cons:** delegating authoring separately from publishing waits for REG-FR-10 (§6.7); an authz call per write, per uncached draft request and three per registry page load (`capabilities`); depends on Grafana's ID forwarding
and managed service accounts (the latter already required); custom assignment needs Enterprise or
Cloud, so OSS gains only the corrected check and the publish change; adds a permission-search
permission to both service accounts; the publish API changes shape (the editor is its only client).

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         | Definition of done                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| ----- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 0     | Spike on Grafana 13.2 and newest with `docker-compose.yaml`: `X-Grafana-Id` on app resource calls and datasource query and resource calls; which claim identifies the user; role `grants` effective on OSS; the datasource's service account can evaluate the app's actions; narrowest permission-search scope; that each plugin's core-action client works **with that plugin's own service account**: the app's evaluates `plugins:write` on the app and returns `datasources:read` scopes, the datasource's evaluates `datasources:write` on `datasources:uid:<uid>` (including wildcard grants); that `GET capabilities` agrees with the write routes for a user holding the three write actions and `plugins:write` only on another plugin; whether a read permission returns the app's `jsonData`; that the write and core-action path (§6.3) runs **uncached and uncoalesced** through authlib or, failing that, the direct permission API, including the service-account checks of `drafts:read`, `registry:read` and `plugins.app:access` (core-action client, the app's own service account); that a **validly signed token from another org** is refused by the identity binding; how the app identifies the datasource's **managed service account** (org and ID) for internal-pool admission (§6.3); whether Grafana sets a managed account's permissions to **exactly** the registering version's `iam` set on a rolling upgrade (§6.5); and that the app's permission-search permission at the phase 0 scope can read the datasource's managed account's permissions (release B's reconciliation check, §6.5). | Results table in this RFC; §14 decisions updated; no product code. **Gate:** if ID tokens aren't forwarded by default, no acceptable scope exists either core-action check (including `plugins.app:access`) fails with its plugin's own service account, or neither authlib nor the direct API meets the uncached, uncoalesced freshness policy, or the app can't identify the datasource's managed service account, phase 1 doesn't start and the RFC is revised; if permissions are merged rather than replaced, or the app can't read the datasource account's permissions, the fallback cutover (§6.5) doesn't start and the RFC is revised. |
| 1     | Roles in `plugin.json`; `pkg/access.Checker` with two clients; route table; publish promotes drafts with server-side breaking-change confirmation; datasource draft check with credential binding (§6.8); partial-role rule (§6.9); the permission-search `iam` permission at the phase 0 scope on both plugins; frontend `Permissions` per action with accessible disabled states; metrics and logs; README and requirement rows of §6.9.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | SEC-FR-11…15, SEC-FR-17…19, UI-FR-16 and the permission-search part of SEC-FR-16 done; OSS e2e (admin all including a draft run, editor and viewer read-only) green on the matrix; Go and Jest tests of §9.                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 2     | Datasource loses `plugins:write` on the app **unconditionally** (§6.5). **Read-only permission found:** it switches its settings read to that permission and `plugins:write` is removed in this phase; RFC 0005 phase 1 (`drafts:read`) follows. **Fallback (release A):** the app ships `GET internal/manifests/{name}` (`registry:read`, service accounts only, uncached, internal pool; RFC 0005 §6.3, §6.5), the **Entire registry reader (service accounts)** role (no grants) and the datasource `iam` grant, the datasource reads published manifests through it and still reads drafts through the settings, and `plugins:write` **stays**; it is removed in **release B = RFC 0005 phase 1**, in the same release as its draft snapshot route and `drafts:read`, after release A is fully rolled out (a required upgrade stop). Sequential phases apply only to the read-only permission path.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | Read-only path: SEC-FR-16 done, packaging test pins the datasource `iam` without `plugins:write`. Fallback: published reads through the route, packaging test pins `registry:read` next to `plugins:write`; SEC-FR-16 done with release B (RFC 0005 phase 1), whose packaging test pins `drafts:read` without `plugins:write`. Either way registry reads, published queries and draft runs green in e2e, and the mixed-version tests of §6.5 pass.                                                                                                                                                                                               |
| 3     | Optional Enterprise e2e workflow.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | Runs when the licence secret exists, skips cleanly otherwise.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 4     | After REG-FR-10: lift the partial-role rule (§6.7).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | SEC-FR-18 lifted; two-backend integration test shows a stale draft save can't undo a publish or delete on another replica.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |

**No feature flag:** the default grants make phase 1 behaviour-identical for default installs (apart
from the publish API, whose only client ships with it), and a flag back to the org-role check would be
the fallback T2 forbids. **Migration of existing grants:** adding plugin actions doesn't revoke custom roles that already grant
`plugins:write` on the app to non-admins for authoring (REG-NFR-06's workaround). Until phase 4 those
grants are still **required** for writing (§6.7), so phase 1 changes nothing for them; the README says
so and names the direct-settings bypass they carry. **With phase 4**, the README gets the operator
checklist: list custom roles and assignments holding `plugins:write` on
`plugins:id:yesoreyeram-entire-app` (Grafana's role API, Enterprise/Cloud), assign the matching Entire
role, then remove `plugins:write` from those authoring-only roles, keeping it for people who administer
the app. **Version skew:** the publish body is versioned (`v: 2`) and old bodies are
refused, so a page left open across an upgrade fails closed and asks for a reload (§6.2).
**Rollback:** downgrading leaves the roles registered (and assigned, on
Enterprise) but unused, and restores the org-role check; both directions keep default behaviour.
Draft-only connections keep their manifest under `draftManifest` with `manifest` empty (§6.6), so a
downgraded backend refuses them instead of running them against the published host; the README's
downgrade note says they stay unusable until the upgrade is redone or their owner deletes them.
Rolling back from release B to A needs the same final re-registration step as the forward rollout
(§6.5).

## 13. Dependencies

- Grafana ≥ 11.6 for the enforcement client (the plugin already requires 13.2).
- `externalServiceAccounts` (already required by the registry, `docker-compose.yaml`); single-org.
- ID forwarding to plugins (phase 0 gate).
- `github.com/grafana/authlib` as a new Go dependency (pinned, `govulncheck` clean, SEC-NFR-01).

## 14. Open questions and decisions

1. **Fallback when ID tokens are missing?** Decided: **none** (fail closed, T2). If phase 0 finds them
   missing by default, the RFC is revised rather than adding a fallback.
2. **Cache window?** Decided: 30 s per replica for `drafts:run`; writes uncached (T3).
3. **Is `drafts:run` in the Manifest author role?** Decided: yes, but query access to a connection is
   **not** enough to run a draft that changes where its credentials go: that needs `datasources:write` on
   the connection (§6.8, T14). A draft query byte-identical to the published one runs with query access.
4. **Separate role for restore?** Decided: no; a server-side restore is a publish of a reviewed
   revision, and the UI's "Load into editor" is a draft write.
5. **Publish with a body?** Decided: no; publish promotes the stored draft (T7, alternative 5).
6. **Should drafts become unreadable to non-authors?** Not in this RFC: drafts hold no secrets and
   reads stay open here (§4). RFC 0005 (#71) moves drafts out of `jsonData` and decides who reads them
   (holders of any of the four user actions, `drafts:run` included; the datasource through the
   service-account-only `drafts:read`); this RFC defers to it (§1).
7. **Per-manifest ownership** (object scopes) — follow-up after REG-FR-10, in the `RFC backlog` epic.
8. **Partial roles before REG-FR-10?** Decided: refused (§6.7, T13); the stricter option, since the
   alternative is an authorization bypass on multi-replica installs.
9. **Two-person publish rule** — follow-up RFC; publish-by-`etag` (T7) is its foundation.
10. **Draft migration in orgs nobody writes to?** Decided: no app-access-only write; a migration-only
    write route for full-set writers, called automatically by their page load, with a pending banner,
    health field, metric and an operator step (§6.2). Legacy drafts stay as readable as before the
    upgrade until then (no wider exposure).
11. **Mixed-version published reads in release A?** Decided: a compatibility settings read, release A
    only, for exactly a route `404` or a missing `registry:read`, removed in release B with
    `plugins:write` (§6.5). An extra upgrade stop (route first, consumer switch later) was the
    alternative; it wouldn't cover a pre-A replica's re-registration, and the compatibility path reads
    nothing `plugins:write` doesn't already read.
12. **Draft-only connections and older builds?** Decided: the stricter option, a renamed manifest key
    that older builds can't read (§6.6), rather than a deployment instruction to enable the mode only
    after every replica is upgraded, which wouldn't protect a downgrade.

## 15. Review log

| #   | Reviewer                                                  | Finding                                                                                                                                                                   | Resolution                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| --- | --------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | Security, System design (high)                            | Publish stores the request body, so `manifests:publish` is a full write and separation of duties isn't enforced                                                           | Publish promotes the stored draft at an `etag` or a history revision (§6.2, T7, decision 5)                                                                                                                                                                                                                                                                                                                                                                             |
| 2   | Security, System design (high)                            | "Publish creates needs `drafts:write`" reads the registry outside the write transaction (race across replicas)                                                            | Creation is always a `draft` write with `etag: null` (§6.2); atomic per process only — cross-replica, see row 23                                                                                                                                                                                                                                                                                                                                                        |
| 3   | Security, System design (high/medium)                     | `WithCache` is client-wide; "writes bypass the cache" not buildable; per-replica caches                                                                                   | Two clients, uncached for writes; per-replica bound stated (§6.3, T3)                                                                                                                                                                                                                                                                                                                                                                                                   |
| 4   | Security (high)                                           | Drafts are readable through app settings; "read drafts" claim false                                                                                                       | Claim removed; drafts stated as org-readable; decision 6 and backlog item (§1, §6.4, SEC-FR-14)                                                                                                                                                                                                                                                                                                                                                                         |
| 5   | UX/UI, System design (high)                               | UI folds `drafts:run` into `canWriteDrafts`, breaking G3                                                                                                                  | `canRunDrafts` wired to `TestTab` (§6.6, UI-FR-16)                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 6   | UX/UI (high)                                              | History "Restore" only loads into the editor; gating it on publish blocks authors                                                                                         | Gated on `canWriteDrafts`; server-side restore is a publish (§6.2, §6.6, decision 4)                                                                                                                                                                                                                                                                                                                                                                                    |
| 7   | UX/UI (high)                                              | Disabled buttons with tooltips are not accessible                                                                                                                         | `aria-disabled`, focusable, `aria-describedby` (§8, UI-FR-16)                                                                                                                                                                                                                                                                                                                                                                                                           |
| 8   | Security (medium)                                         | Authorized identity (token) and attributed identity (`PluginContext.User`) not bound                                                                                      | Subject and namespace must match `PluginContext` (§6.3, T1)                                                                                                                                                                                                                                                                                                                                                                                                             |
| 9   | Security (medium)                                         | `users.permissions:read` on `users:*` in both processes                                                                                                                   | Narrowest scope is a phase 0 gate; residual risk documented; alternative 6 considered (§6.5, T8)                                                                                                                                                                                                                                                                                                                                                                        |
| 10  | Security (medium)                                         | No timeout or concurrency bound on authz calls                                                                                                                            | 5 s timeout, 16 in flight, mapped to `503` (§6.3, T11)                                                                                                                                                                                                                                                                                                                                                                                                                  |
| 11  | Security (medium)                                         | `ServeMux` can't be enumerated                                                                                                                                            | Route table with start-up panic (§6.2, T4)                                                                                                                                                                                                                                                                                                                                                                                                                              |
| 12  | System design (medium)                                    | Phase 1/2 split leaves authors unable to test drafts                                                                                                                      | Datasource draft check moved to phase 1 (§6.4, §12)                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 13  | System design (medium)                                    | Datasource evaluates the app's actions; ID token on query headers unverified; error mapping                                                                               | Phase 0 checks; refusals downstream, failures plugin errors (§6.4, §12)                                                                                                                                                                                                                                                                                                                                                                                                 |
| 14  | System design (medium)                                    | REG-NFR-04 and UI-FR-12 drift                                                                                                                                             | Listed in §6.9; UI-FR-12 marked superseded on acceptance                                                                                                                                                                                                                                                                                                                                                                                                                |
| 15  | System design (medium)                                    | Separation of duties overstated                                                                                                                                           | Fixed by finding 1; RFC 0002 core-action gates declared out of scope (§3)                                                                                                                                                                                                                                                                                                                                                                                               |
| 16  | UX/UI (medium)                                            | Hide vs disable rule ambiguous against UI-FR-11                                                                                                                           | No action → hidden; some → others disabled (§8)                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 17  | UX/UI (medium)                                            | Copy unusable on OSS; role naming incomplete                                                                                                                              | New sentence-case copy naming permissions first (§8)                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 18  | Testing (medium)                                          | Breaking tests and e2e prerequisites missing                                                                                                                              | Migration listed; `editRegistry` deleted; Editor fixture; admin-all e2e; boot-data check in phase 0 (§6.6, §9, §12)                                                                                                                                                                                                                                                                                                                                                     |
| 19  | Testing (low)                                             | Enterprise job design                                                                                                                                                     | Separate scheduled workflow, skip guard, role assignment fixture, not required (§9)                                                                                                                                                                                                                                                                                                                                                                                     |
| 20  | Security, System design (low)                             | Lockout and UC4 are Enterprise/Cloud only; single-org limit; downstream wording; README lines; T9 rationale; check order; rollback                                        | All stated (§5, §6.3, §6.9, §7, §12)                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 21  | UX/UI (low)                                               | Force delete and `403` in the modal; refresh after `403`; Retry                                                                                                           | §6.6, §8, §9                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 22  | Consistency check                                         | `confirmBreaking` "as today" was false; draft message still says "read"; metric labels differ; SEC-FR-16 phase split; REG-NFR-06 also needs SEC-FR-14; log row cited §6.1 | Server-side confirmation added (§6.2, SEC-FR-11); message rewritten (§6.4); labels aligned; SEC-FR-16 split across phases 1 and 2 (§12); fixed (§6.9, registry.md); citation fixed                                                                                                                                                                                                                                                                                      |
| 23  | Codex (P1, security)                                      | Process-local lock and unconditional settings `POST` let a draft-only author on one replica undo a publish or delete made on another                                      | Partial-role writes refused until a compare-and-swap store exists (REG-FR-10); phase 4 lifts it (§6.7, T13, SEC-FR-18, decision 8). Thread left open for the reviewer or owner                                                                                                                                                                                                                                                                                          |
| 24  | Codex (P1, security)                                      | Query access lets an author run a draft that sends a connection's credentials to their own host                                                                           | Credential-binding check: a changed credential shape needs `datasources:write` on the connection (§6.8, T14, SEC-FR-19, decision 3). Thread left open for the reviewer or owner                                                                                                                                                                                                                                                                                         |
| 25  | Codex (P1, security)                                      | SQL drafts can select a bound secret connection field (`sqlValue`, unredacted frames) without changing destination or placement                                           | Secret-field queries must be byte-identical to the published query, else `datasources:write` on the connection; also covers HTTP echoes (§6.8, T14, SEC-FR-19). Thread left open for the reviewer or owner                                                                                                                                                                                                                                                              |
| 26  | Codex (P2)                                                | Phase 3 author e2e would fail while SEC-FR-18 refuses partial roles                                                                                                       | Phase 3 asserts the refusal and a `drafts:run`-only run before phase 4; the author save scenario moves after phase 4 (§9)                                                                                                                                                                                                                                                                                                                                               |
| 27  | Codex (P1, security)                                      | Same-origin path or frame-mapping changes still expose runtime-injected credentials (echo endpoints, tenant paths; `setAuth`, unredacted `toFrame`)                       | Replaced the shape rule with byte-identity: on a credential-bearing connection a draft query runs with `drafts:run` only if the connection-level definition and the query are byte-identical to the published revision; anything else needs `datasources:write` on the connection (§6.8, T14, SEC-FR-19); Test tab marks such connections (§8). Thread left open for the reviewer or owner                                                                              |
| 28  | Copilot (high, security)                                  | One caller can hold all 16 authz slots with denied requests                                                                                                               | Local verification before a slot; per-user bound of 2; coalescing; 5 s denial cache; `429` (§6.3, T11, SEC-FR-12). Thread left open                                                                                                                                                                                                                                                                                                                                     |
| 29  | Copilot (high, security)                                  | Token org is not compared with the service account's (registry) org                                                                                                       | Token namespace, `PluginContext.OrgID` and the service account's org must all match; cross-org tests (§6.3, T1, SEC-FR-12). Thread left open                                                                                                                                                                                                                                                                                                                            |
| 30  | Copilot (high, security)                                  | Cross-replica stale save; atomicity claims in §6.2 and row 2                                                                                                              | Already fixed by §6.7 (SEC-FR-18); §6.2 and row 2 now say "within one process". Thread left open                                                                                                                                                                                                                                                                                                                                                                        |
| 31  | Copilot (high, security)                                  | Draft execution sends credentials to an author's host, including legacy manifests                                                                                         | Already fixed by §6.8 byte-identity (applies to every manifest, legacy included). Thread left open                                                                                                                                                                                                                                                                                                                                                                      |
| 32  | Copilot (medium)                                          | Authors can't configure a connection for a never-published manifest                                                                                                       | ConfigEditor uses the draft when nothing is published; owner-configured, drafts-only until published (§6.6)                                                                                                                                                                                                                                                                                                                                                             |
| 33  | Copilot (medium)                                          | Discarding a never-published draft leaves an undeletable placeholder                                                                                                      | Discard removes a never-published entry unless connections reference it (§6.2)                                                                                                                                                                                                                                                                                                                                                                                          |
| 34  | Copilot (medium)                                          | Missing-draft error would reject a valid restore                                                                                                                          | `no_draft` only for `{etag}`; restore needs only a valid revision (§6.2)                                                                                                                                                                                                                                                                                                                                                                                                |
| 35  | Copilot (medium)                                          | Add samples can't resume after a failure between draft and publish                                                                                                        | Resumable rule that never overwrites a draft (§6.2)                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 36  | Copilot (medium, security)                                | Restore would clear someone's pending draft; stored content not re-validated                                                                                              | Restore keeps the draft; promoted and restored content re-validated in the write (§6.2)                                                                                                                                                                                                                                                                                                                                                                                 |
| 37  | Copilot (medium)                                          | Per-instance clients rebuild on every write and split per connection                                                                                                      | Process-wide clients and limiter (§6.3)                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 38  | Copilot (medium)                                          | Error mapping undefined per identity class; role naming                                                                                                                   | Error table with status, code, message and source; declared role names (§6.3, SEC-FR-12, SEC-FR-17)                                                                                                                                                                                                                                                                                                                                                                     |
| 39  | Copilot (medium)                                          | `hasPermission` can't refresh after a `403`                                                                                                                               | Disable locally and ask to reload; G3 qualified to page load (§6.6, §9)                                                                                                                                                                                                                                                                                                                                                                                                 |
| 40  | Copilot (medium, security)                                | Publish-by-`etag` vs the editor publishing unsaved text                                                                                                                   | Publish needs a stored draft and no unsaved changes; explicit Save and publish; no implicit save (§6.6)                                                                                                                                                                                                                                                                                                                                                                 |
| 41  | Copilot (medium, security)                                | Old/new editor and backend mismatch during upgrades                                                                                                                       | Versioned publish body (`v: 2`), old bodies refused; both directions fail closed (§6.2, §12)                                                                                                                                                                                                                                                                                                                                                                            |
| 42  | Copilot round 2 (high, security)                          | `kind` and SQL `driver` are outside the compared fragments; a driver-only change can send the password to another protocol/port                                           | Byte-identity now covers the whole manifest except other queries and an explicit descriptive allow-list; driver-only test (§6.8, SEC-FR-19). Thread left open                                                                                                                                                                                                                                                                                                           |
| 43  | Copilot round 2 (high, security)                          | Secret-less connections can still be privileged (network trust)                                                                                                           | Owner authorization for changed drafts on every connection, secrets or not; passwordless test (§6.8, SEC-FR-19). Thread left open                                                                                                                                                                                                                                                                                                                                       |
| 44  | Copilot round 2 (medium, security)                        | Coalesced or cached checks can outlive revocation; authlib coalesces and caches 5 min by default                                                                          | Write and core-action path: no allow cache, no coalescing, direct API if authlib can't be configured (phase 0); draft cache measured from lookup start; delayed pre-revocation lookup test (§6.3, SEC-FR-13). Thread left open                                                                                                                                                                                                                                          |
| 45  | Copilot round 3 (high, security)                          | Passwordless connections; driver-only change                                                                                                                              | Already fixed in bd283fc (rows 42–43). Threads left open                                                                                                                                                                                                                                                                                                                                                                                                                |
| 46  | Copilot round 3 (medium, security)                        | `Checker` can't express a scoped core check; phase 0 doesn't verify it                                                                                                    | `AllowedOn` with scope from `PluginContext`, wildcard grants honoured, same limits; phase 0 verifies `datasources:write` on a UID and `plugins:write` on the app (§6.3, §12). Thread left open                                                                                                                                                                                                                                                                          |
| 47  | Copilot round 3 (medium, security)                        | Existing custom `plugins:write` grants keep the direct-settings bypass                                                                                                    | Operator migration checklist in the phase 1 README (§12)                                                                                                                                                                                                                                                                                                                                                                                                                |
| 48  | Copilot round 3 (medium, security)                        | Stale writes can also restore unrelated app settings                                                                                                                      | Until phase 4, writes also need `plugins:write` on the app (§6.7, SEC-FR-18). Thread left open                                                                                                                                                                                                                                                                                                                                                                          |
| 49  | Copilot round 3 (medium)                                  | UI would enable Save for authors the server refuses                                                                                                                       | UI derives the full-set condition until phase 4 (§6.6, §6.7, UI-FR-16)                                                                                                                                                                                                                                                                                                                                                                                                  |
| 50  | Copilot round 4 (high, security)                          | Check and execution may use different draft snapshots (`Resolve` refetches drafts)                                                                                        | One immutable snapshot per draft request for comparison and execution; test that a draft changed in between isn't run (§6.8, SEC-FR-19). Thread left open                                                                                                                                                                                                                                                                                                               |
| 51  | Copilot round 4 (medium)                                  | Phase 1 migration would remove `plugins:write` still needed until phase 4                                                                                                 | Migration checklist moved to phase 4; phase 1 README states the grants stay and the bypass they carry (§12)                                                                                                                                                                                                                                                                                                                                                             |
| 52  | Copilot round 4 (low)                                     | UI-FR-16 says no action consults `plugins:write` while requiring it                                                                                                       | Qualified as after phase 4; acceptance aligned (UI-FR-16)                                                                                                                                                                                                                                                                                                                                                                                                               |
| 53  | Codex (P2)                                                | Denial cache keyed by user and action blocks an owned connection after a denial on another                                                                                | Keys include the resource scope (§6.3, SEC-FR-12)                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 54  | Copilot round 5 (low)                                     | SEC-FR-12 coalescing not limited to draft runs                                                                                                                            | Limited to the draft-run path, scoped denial cache kept (SEC-FR-12)                                                                                                                                                                                                                                                                                                                                                                                                     |
| 55  | Copilot round 5 (low)                                     | Every `403` would disable an action globally                                                                                                                              | Only `forbidden`; other codes show their own messages (§6.6, UI-FR-16)                                                                                                                                                                                                                                                                                                                                                                                                  |
| 56  | Copilot round 5 (low, security)                           | Delete/discard responses list connections the caller can't read                                                                                                           | Full list for decision and audit; responses filtered by `datasources:read` with a hidden count (§6.2). Thread left open                                                                                                                                                                                                                                                                                                                                                 |
| 57  | Copilot round 5 (low)                                     | Denial key lacks org                                                                                                                                                      | Key is org, user, action and scope (§6.3, SEC-FR-12)                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 58  | Copilot round 5                                           | SEC-FR-09 "unchanged" contradicts the new boundary                                                                                                                        | SEC-FR-09 revised on acceptance, refusals kept (§6.9)                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 59  | Copilot round 5 (security)                                | Non-breaking changes publish without a server-computed preview                                                                                                            | Non-mutating `publish-preview` with a `summaryDigest` that publish must match (`409 preview_stale`) (§6.2, SEC-FR-11). Thread left open                                                                                                                                                                                                                                                                                                                                 |
| 60  | Copilot round 5 (security)                                | SQL `format` outside the query comparison                                                                                                                                 | Whole query object compared except the descriptive allow-list; format-only test (§6.8, SEC-FR-19). Thread left open                                                                                                                                                                                                                                                                                                                                                     |
| 61  | Copilot round 5                                           | Existing manifest's draft adding a required field can't be configured                                                                                                     | Owner-authorized draft definition mode in the connection editor (§6.6, UI-FR-16)                                                                                                                                                                                                                                                                                                                                                                                        |
| 62  | Copilot round 5                                           | Save & test fails for unpublished connections                                                                                                                             | Non-executing `UNKNOWN` health result with guidance (§6.6)                                                                                                                                                                                                                                                                                                                                                                                                              |
| 63  | Copilot round 5                                           | REG-NFR-06's wording contradicts the design                                                                                                                               | Reworded on acceptance (§6.9)                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 64  | Copilot round 6                                           | Add samples' byte-identical retry comparison always fails: `SaveDraft` re-encodes through `validManifest` (name set, keys re-ordered)                                     | Both operands normalized as a draft save does and compared as canonical JSON; bundled-sample retry test (§6.2)                                                                                                                                                                                                                                                                                                                                                          |
| 65  | Copilot round 6 (security)                                | SEC-FR-13 and §6.3 omit the scoped `plugins:write` prerequisite from the uncached, uncoalesced path                                                                       | Listed on the write and core-action path with the §6.2 lookup and `capabilities`; SEC-FR-13 and its revocation tests include it (§6.3)                                                                                                                                                                                                                                                                                                                                  |
| 66  | Copilot round 6                                           | "Authoring never needs `plugins:write`" contradicts SEC-FR-18 until phase 4                                                                                               | Qualified as a phase 4 outcome in §1, §3, the expected value, use cases, §6.6, T6, pros and SEC-FR-15                                                                                                                                                                                                                                                                                                                                                                   |
| 67  | Copilot round 6 (also PR comment)                         | Endpoint table still shows `confirmBreaking`, lacks `v: 2`, `summaryDigest` and `publish-preview`                                                                         | Table rewritten with `publish-preview`, `v: 2` bodies and `summaryDigest`; three-call publish stated (§6.2)                                                                                                                                                                                                                                                                                                                                                             |
| 68  | Copilot round 6                                           | Per-connection `AllowedOn` for response filtering exhausts the per-user bound and could turn a committed write into `503`                                                 | One `ReadableScopes` lookup, local UID matching; on failure every connection hidden; response status never changed (§6.2, §6.3)                                                                                                                                                                                                                                                                                                                                         |
| 69  | Copilot round 6 (security)                                | `AllowedOn` scopes only from `PluginContext`, which has no connection UIDs for response filtering                                                                         | Scopes from `PluginContext` (draft execution) or constants; filtering UIDs from the app service account's own listing, never request data (§6.3)                                                                                                                                                                                                                                                                                                                        |
| 70  | Copilot round 6 (security)                                | The prefix-filtered client can't answer core actions; no defined client for scoped `plugins:write` and `datasources:read`                                                 | Per-plugin core-action client with its own service-account token (direct API fallback); phase 0 gates on both checks with each plugin's own account (§6.3, §12). Thread left open for the reviewer or owner                                                                                                                                                                                                                                                             |
| 71  | Copilot round 6 (security)                                | `hasPermission(action)` can't tell `plugins:write` on this app from another plugin's                                                                                      | Registry flags come from a server `GET capabilities` route using the same checker, fail closed; test for the other-plugin grant; phase 0 check (§6.2, §6.6, §12, UI-FR-16). Thread left open                                                                                                                                                                                                                                                                            |
| 72  | Copilot round 6                                           | `partial_role_unsupported` after a mid-session revocation leaves write buttons enabled                                                                                    | Until phase 4 it, or `forbidden` on any write, disables every registry write with the reload message; revocation test (§6.6, UI-FR-16)                                                                                                                                                                                                                                                                                                                                  |
| 73  | Copilot round 6                                           | Save and publish can't get the digest; Add samples lacks preview and confirmation policy                                                                                  | save → preview of the returned `etag` → confirm → publish with the digest; Add samples previews each sample, one up-front confirmation covering only new manifests (§6.2, §6.6)                                                                                                                                                                                                                                                                                         |
| 74  | Copilot round 6 PR comment (medium, security)             | Preview digest doesn't bind content: an `etag`-preserving direct settings write with the same summary changes what is published                                           | Digest covers the exact stored bytes of the published content and the current manifest; test for that replacement (§6.2, T6, T7, SEC-FR-11). Thread left open for the reviewer or owner                                                                                                                                                                                                                                                                                 |
| 75  | RFC 0005 cross-check                                      | RFC 0005 (#71) adds `drafts:read`, treats `drafts:run` (and `manifests:delete`) holders as draft readers and answers decision 6                                           | `drafts:read` in the closed action set as service-account-only, no grants (§1, §6.1, §6.3); §1 defers draft reading to RFC 0005; decision 6 points to RFC 0005                                                                                                                                                                                                                                                                                                          |
| 76  | RFC 0005 cross-check                                      | RFC 0005 (#71) revision 5 adds a no-grant `registry:read` service-account action and the `ensure-migrated` route exception                                                | `registry:read` in the closed action set (now six); `access.AppAccessNoInput` as the second pinned exception class (§1, §6.2)                                                                                                                                                                                                                                                                                                                                           |
| 77  | Copilot round 7 (high, security)                          | An `etag`-preserving replacement **before** the preview is bound by the digest without the publisher seeing it                                                            | Preview returns the exact candidate; confirmation shows the full diff; client compares the candidate with the saved or loaded draft or the normalized sample and reloads or skips on mismatch; before-preview tests for all three flows (§6.2, §6.6, SEC-FR-11). Thread left open for the reviewer or owner                                                                                                                                                             |
| 78  | Copilot round 7 (medium)                                  | Discard that removes a never-published entry and one that keeps it are audited alike                                                                                      | Removal audited as `remove-unpublished`, a kept entry as `discard-draft` with `entryKept=true`; tests for both (§6.2, SEC-FR-11)                                                                                                                                                                                                                                                                                                                                        |
| 79  | Copilot round 7 (medium)                                  | Full-set flags make a `drafts:write`-only user look like a user with no action                                                                                            | `capabilities` returns raw `held` actions and `effective` flags; hide only with no held action; test (§6.6, UI-FR-16)                                                                                                                                                                                                                                                                                                                                                   |
| 80  | Copilot round 7 (medium)                                  | No source for scoped connection-edit rights for the picker and draft-definition mode                                                                                      | `capabilities` returns the caller's `datasources:write` scopes (`GrantedScopes`), matched locally, fail closed (all not editable); server still decides; one-of-two test (§6.3, §6.6, §8, UI-FR-16)                                                                                                                                                                                                                                                                     |
| 81  | Copilot round 7 (low)                                     | The no-grant role still allows explicit assignment; fourth role unnamed and unphased                                                                                      | Two named service-account roles (`registry:read` phase 2 fallback, `drafts:read` with RFC 0005 phase 1), no `grants`; explicit assignment gives a user nothing (service-account subject required); packaging test (§1, §6.1, SEC-FR-15)                                                                                                                                                                                                                                 |
| 82  | Copilot round 7 (low)                                     | T11 omits local verification, the per-user bound and the denial cache                                                                                                     | T11 rewritten with every control, including the internal pool (§7)                                                                                                                                                                                                                                                                                                                                                                                                      |
| 83  | Copilot round 7 (low)                                     | Phase 0 omits the uncached, uncoalesced path and the cross-org token check                                                                                                | Both in phase 0 scope; gate if neither authlib nor the direct API meets the freshness policy (§12)                                                                                                                                                                                                                                                                                                                                                                      |
| 84  | Copilot round 7 (high, security)                          | `AppAccessNoInput` lets an app-access-only caller trigger a whole-settings migration write that can undo another replica's write                                          | **Superseded by row 91** (the timed barrier below is unsafe and removed; RFC 0005 must adopt compare-and-swap or a non-writing `AppAccessNoInput` call with the migration inside a full-set writer's request, rows 91 and 104). Original resolution: only under CAS or an exclusive migration barrier (writes refused until marker + 30 s settle, fresh re-read under lock, 10 s `POST` deadline); route not registered until RFC 0005 adopts it (§6.2, T13, SEC-FR-18) |
| 85  | Copilot round 7 (high, security)                          | Descriptive exemptions by key name could skip a `description` header or query key                                                                                         | Allow-list of exact schema paths from `pkg/manifest/manifest.go`; request maps always compared; header and query-key tests (§6.8, T14, SEC-FR-19). Thread left open for the reviewer or owner                                                                                                                                                                                                                                                                           |
| 86  | Copilot round 7 (medium, security)                        | `drafts:read`, `registry:read` and `plugins.app:access` missing from the freshness policy and phase 0                                                                     | On the uncached, uncoalesced path (second uncached prefix client; core-action client for `plugins.app:access`); phase 0 verifies them (§6.3, §12, SEC-FR-13). Thread left open for the reviewer or owner                                                                                                                                                                                                                                                                |
| 87  | Copilot round 7 (medium)                                  | The per-user bound of 2 is shared by every user behind the datasource service account                                                                                     | Separate internal pool of 4 for verified service-account callers on internal routes, 12 for end users, global 16 kept; three-user test (§6.3, §6.4, T11, SEC-FR-12)                                                                                                                                                                                                                                                                                                     |
| 88  | Copilot round 7 (medium)                                  | Fallback rollout keeps `plugins:write` though RFC 0005 needs it removed first                                                                                             | Phase 2 removes `plugins:write` unconditionally, shipping the `registry:read` route first when no read permission exists; RFC 0005 phase 1 after (§6.5, §12, T8, SEC-FR-16). RFC 0005 amendment needed (route ships in RFC 0004 phase 2)                                                                                                                                                                                                                                |
| 89  | Copilot round 7 (low)                                     | `registry:read` has no role registration or service-account grant                                                                                                         | Covered by row 81 and §6.5's table (§6.1, §6.5)                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 90  | Copilot round 7 PR comment (low)                          | Uncached `capabilities` can disagree with the cached draft-run decision after a grant change                                                                              | Bounded inconsistency stated in G3 and §6.3; draft-run `forbidden` shows a retry message and disables nothing; two-replica grant and revocation tests (§4, §6.3, §6.6, SEC-FR-13, UI-FR-16)                                                                                                                                                                                                                                                                             |
| 91  | Codex (P1, security) and Copilot round 8 (high, security) | The timed migration barrier doesn't fence a replica paused between its read and its `POST`, or a `POST` Grafana commits after the client deadline                         | Confirmed. Barrier removed (§6.2): without compare-and-swap an `AppAccessNoInput` call never writes; the migration runs only inside a full-set writer's own write request. Tests cover a paused replica and a late commit; SEC-FR-18 aligned. Threads left open for the reviewers                                                                                                                                                                                       |
| 92  | Copilot round 8 (high, security)                          | After phase 4 a publisher can expose a connection's credentials by publishing an execution-changing draft                                                                 | Decided: publishing is stated as a credential-bearing privilege (§3 item 4, role descriptions); connection-owner approval of published runs would break live manifests; four-eyes is RFC 0006 (#72), per-team ownership the backlog item in #70; the publish confirmation lists affected connections and execution-relevant changes. Thread left open for agreement                                                                                                     |
| 93  | Copilot round 8 (medium)                                  | A cached write denial can contradict `capabilities` and disable every write until reload                                                                                  | Confirmed. Denials are cached on the draft-run path only (§6.3); a write `forbidden` re-fetches `capabilities` before disabling anything (§6.6); SEC-FR-13 and UI-FR-16 aligned                                                                                                                                                                                                                                                                                         |
| 94  | Copilot round 8 (medium)                                  | One `capabilities` request can take both per-user slots, so overlap gets `429` and disables the UI                                                                        | Confirmed. `capabilities` makes its three checks sequentially; callers over the per-user bound wait (queue of 4) before `429`; the UI treats `429`/`503` on `capabilities` as transient; tests for two page loads and a page load plus a write                                                                                                                                                                                                                          |
| 95  | Copilot round 8 (medium, security)                        | Any service account can occupy the internal pool                                                                                                                          | Confirmed. Pool admission only for an exact service-account identity that passed `drafts:read`/`registry:read` on this process within 30 s; others use the end-user bound; flood test                                                                                                                                                                                                                                                                                   |
| 96  | Copilot round 8 (medium)                                  | A cached `drafts:run` allow doesn't bound one user's internal fetches or the queue                                                                                        | Confirmed. The datasource holds a per-end-user slot until the internal fetch completes; internal queue capped at 16; single-user flood test                                                                                                                                                                                                                                                                                                                             |
| 97  | Copilot round 8 (medium)                                  | In the fallback, phase 2 removes the draft-read path before RFC 0005 adds one                                                                                             | Confirmed. In the fallback case `plugins:write` is removed in the same release as RFC 0005 phase 1's draft route and `drafts:read`; phase 2 waits for it; e2e draft run after upgrade; SEC-FR-16 aligned                                                                                                                                                                                                                                                                |
| 98  | Copilot round 8 (medium)                                  | Draft-definition mode writes into a live connection's shared settings                                                                                                     | Confirmed. The mode is limited to new connections and never-published manifests; live connections get "Create a test connection for this draft"; tests                                                                                                                                                                                                                                                                                                                  |
| 99  | Copilot round 8 PR comment                                | Summary of rows 91–98                                                                                                                                                     | Covered by rows 91–98                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| 100 | Copilot round 9 (low)                                     | SEC-FR-12, T11 and the denial-flood conclusion drift from §6.3's admission, queue and draft-only denial cache                                                             | Confirmed. §6.3's flood conclusion corrected (a write flood holds 2 slots and 4 queue places, then `429`; only draft-run denials are cached); T11 and SEC-FR-12 rewritten with the per-user queue, managed-identity admission, per-caller fetch slots and draft-only denial cache                                                                                                                                                                                       |
| 101 | Copilot round 9 (low, security)                           | RFC 0006's second publisher and per-manifest ownership aren't connection-owner consent                                                                                    | Confirmed. §3 item 4 states that no design here or in a related RFC gives an affected connection's owner a say; publishers must be trusted with every following connection's credentials                                                                                                                                                                                                                                                                                |
| 102 | Copilot round 9 (low, security)                           | Role descriptions omit the promised credential-redirection warning                                                                                                        | Confirmed. Manifest publisher and Registry admin descriptions carry it; packaging test pins it (§6.1, SEC-FR-15)                                                                                                                                                                                                                                                                                                                                                        |
| 103 | Copilot round 9 (low, security)                           | §6.2's preview doesn't specify the affected connections or execution-relevant changes row 92 relies on                                                                    | Confirmed. `publish-preview` returns `affectedConnections` (filtered as for delete, hidden count, listing failure refuses the preview) and `executionChanges` (the §6.8 execution-relevant paths, bound by the digest's bytes); the confirmation shows both; tests (§6.2, SEC-FR-11)                                                                                                                                                                                    |
| 104 | Copilot round 9 (medium, security)                        | Without CAS, option 2 migrates only during an unrelated write, so read-only orgs keep legacy drafts readable indefinitely                                                 | Confirmed. Migration-only write route `POST registry/migrate` (full set and `plugins:write`), called automatically by a full-set writer's page load; pending banner for others, health field, metric and operator step; the datasource never migrates; reader-first upgrade test (§6.2, decision 10, SEC-FR-18). RFC 0005 §6.7 amendment needed (its page-load and datasource triggers may not write)                                                                   |
| 105 | Copilot round 9 (medium, security)                        | `registry:read` admits an account to the pool on every internal route; another account could hold all four slots                                                          | Confirmed. Admission pinned to the datasource's managed service account (phase 0 gate on identifying it) **and** to each route's own reader action; any other account uses the end-user bound; tests with a second account holding `registry:read` or `drafts:read` (§6.3, §12, T11, SEC-FR-12)                                                                                                                                                                         |
| 106 | Copilot round 9 (medium)                                  | The 30 s admission record has no bounded bootstrap or refresh, so a cold or expired record queues behind saturated end-user traffic                                       | Confirmed. The admission record is removed: admission depends only on the verified identity and route, so cold-start and idle calls go straight to the internal pool; tests under a saturated end-user pool (§6.3)                                                                                                                                                                                                                                                      |
| 107 | Copilot round 9 (medium, security)                        | Published cache misses in the `registry:read` fallback bypass the per-user fetch slot                                                                                     | Confirmed. The datasource holds a per-caller fetch slot (2 per user by verified `PluginContext` user, no authz lookup; one `background` key for alerts and user-less requests) for published as well as draft fetches; `singleflight` per manifest on `mvp` shares slots; published-read flood test (§6.3, T11, SEC-FR-12)                                                                                                                                              |
| 108 | Copilot round 9 (medium)                                  | Co-shipping the routes and the permission removal doesn't define a safe rolling cutover; old replicas lose their read path                                                | Confirmed. Fallback split into release A (phase 2: route, `registry:read`, `plugins:write` kept, published reads switched; a required upgrade stop) and release B (RFC 0005 phase 1: `plugins:write` removed with `drafts:read` and the draft route); old replicas keep published reads and fail closed on draft runs until drained; phase 0 gates on exact-set permission registration; mixed-version tests (§6.5, §12, T8, SEC-FR-16)                                 |
| 109 | Copilot round 9 (low)                                     | The write-`forbidden` branch disables every write without the refreshed `capabilities` confirming it (also UI-FR-16)                                                      | Confirmed. Every write `forbidden` or `partial_role_unsupported` re-fetches `capabilities`; all writes are disabled only if the refreshed `effective` flags refuse them, else a retry message; test for a restored grant (§6.6, UI-FR-16)                                                                                                                                                                                                                               |
| 110 | Copilot round 9 (high, security)                          | Test connections for an already-published manifest aren't draft-only, so Save & test sends draft credentials to the published host                                        | Confirmed (`checkHealth` on `mvp` runs the published health request with the connection's settings). Every connection saved in draft-definition mode is `draftOnly`: published queries, alerts and `manifest` refused, Save & test non-executing; explicit owner conversion showing the published destination; host-changing draft test (§6.6, T14, SEC-FR-19, UI-FR-16)                                                                                                |
| 111 | Copilot round 9 (low)                                     | Phase 2's row starts RFC 0005 phase 1 after phase 2, contradicting the co-shipped fallback                                                                                | Confirmed. Phase 2 row states both paths: read-only permission (removal in phase 2, sequential) and fallback (release A in phase 2, removal in release B = RFC 0005 phase 1) (§12). RFC 0005 §12 amendment needed (its phase 1 must ship steps 2 and 3 together in the fallback)                                                                                                                                                                                        |
| 112 | Copilot round 9 (low)                                     | Row 84 still directs RFC 0005 to the removed timed barrier; PR description stale                                                                                          | Confirmed. Row 84 marked superseded by row 91; PR description updated                                                                                                                                                                                                                                                                                                                                                                                                   |
| 113 | Copilot round 9 PR comment (low)                          | The interleaving test asserts "no committed write lost", which §6.7 doesn't guarantee between full-set writers before CAS                                                 | Confirmed. The assertion is narrowed to: no `AppAccessNoInput` call writes and every committed write survives those calls; full-set-writer lost updates stay REG-FR-07 `Partial` (§6.2, SEC-FR-18)                                                                                                                                                                                                                                                                      |
| 114 | Copilot round 10 (high, security)                         | Old replicas and downgrades ignore `draftOnly`, so a new draft-only connection's credentials can reach the published host                                                 | Confirmed (`NameFromSettings` on `mvp` refuses an empty name). A draft-only connection stores its manifest under `draftManifest` with `manifest` empty, so pre-phase-1 and downgraded backends find no manifest and send nothing; both keys set is refused; new-editor/old-backend and downgrade tests (§6.6, §12, decision 12, T14, SEC-FR-19)                                                                                                                         |
| 115 | Copilot round 10 (high, security)                         | Conversion confirms published host B but the cache can still run older host A with the connection's credentials                                                           | Confirmed (`cacheTTL` 30 s, `staleTTL` 10 min on `mvp`). Conversion records `minRevision`; the datasource never runs a resolved revision below it, forces a fresh read, and answers `503` rather than serving an older stale copy; warm-cache and failed-read tests (§6.6, T14, SEC-FR-19)                                                                                                                                                                              |
| 116 | Copilot round 10 (high, security)                         | The byte-identity exemption lets a query-only user run a draft-only connection's credentials against the published host                                                   | Confirmed. No exemption on draft-only connections: every draft run there needs uncached `datasources:write`; test with a draft identical to the published revision (§6.8, T14, SEC-FR-19)                                                                                                                                                                                                                                                                               |
| 117 | Copilot round 10 (high, security)                         | A release-A replica whose permissions were restored falls back to the published revision when drafts have moved out                                                       | Confirmed (`registryEntry.pick` on `mvp` falls through to `Current`). From phase 1 a draft request on an entry with no draft is `400 no_draft` and nothing is resolved, so every release that meets RFC 0005's storage refuses; tests on normal and draft-only connections and with restored release-A permissions (§6.4, §6.5, T14, SEC-FR-14, SEC-FR-19)                                                                                                              |
| 118 | Copilot round 10 (medium, security)                       | Add samples can publish a name that orphaned connections still follow without showing them                                                                                | Confirmed (forced delete on `mvp` removes the entry and leaves connections). Add samples skips and lists any sample whose preview has `affectedConnections.total` > 0, to be published from the manifest page; forced-delete test (§6.2, T7, SEC-FR-11)                                                                                                                                                                                                                 |
| 119 | Copilot round 10 (medium)                                 | Several users together can hold all internal slots and starve alert fetches                                                                                               | Confirmed. Datasource: user fetches at most 3 per process, round-robin by key, 1 slot reserved for `background`. App: internal pool split 3 user-driven + 1 background with separate queues; the marker is honoured only from the verified managed account; multi-user and two-process flood tests (§6.3, T11, SEC-FR-12)                                                                                                                                               |
| 120 | Copilot round 10 (medium)                                 | Release A's published reads fail against pre-A app replicas or a pre-A re-registration                                                                                    | Confirmed. Release A keeps a settings compatibility read for exactly a route `404` or missing `registry:read` (it still holds `plugins:write`), counted by a metric; removed in release B; mixed-version tests (§6.5, decision 11, T8, SEC-FR-16)                                                                                                                                                                                                                       |
| 121 | Copilot round 10 (medium)                                 | A late release-A registration restores `plugins:write` and removes `drafts:read` after release B                                                                          | Confirmed. Release B's app checks the datasource account every 5 min (metric `entire_datasource_permissions_mismatch`, health `datasourcePermissions`); draft runs fail closed meanwhile; required final re-registration step in README and CHANGELOG; phase 0 checks the app can read that account's permissions (§6.5, §12, T8, SEC-FR-16)                                                                                                                            |
| 122 | Copilot round 10 PR comment                               | Summary of rows 114–121                                                                                                                                                   | Covered by rows 114–121                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
