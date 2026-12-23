# Registry and storage

Where manifests and connections live, how they are read and changed, and how connections follow
manifests.

## Current design

- Registry: the app's plugin settings, `jsonData.registry`, one per org.
- Entry: `{ name, etag, current: {revision, manifest, publishedAt, publishedBy}, draft?, history[≤10] }`.
- Writes go through the app backend's resource API (`POST .../resources/manifests/{name}/{action}`). The
  backend checks the caller is an org admin, validates the manifest (`manifest.Parse`), attributes the
  write to the signed-in user and saves with the app's managed service account.
- Every write sends the entry `etag` it read (or "must not exist" when creating); a write whose entry changed
  since is refused with a conflict and nothing is saved. Each write gives the entry a new `etag`. Writes are
  serialized within a backend process, so the check and the save are atomic on a single Grafana replica.
- Deleting a manifest that connections use is refused unless forced; the connections are looked up at
  delete time and listed, and a forced delete asks the user to type the manifest name.
- Connections: datasources storing the manifest **name**; they always run the published manifest.
- The datasource backend reads the registry with its managed service account and caches it for 30 s.
  If the registry can't be read, it serves the last good copy of a published manifest for up to
  10 min (retrying every 10 s) and logs a warning; drafts never come from a stale copy.

## Functional requirements

| ID        | Requirement                                                                                                                                                                                                                                                 | Priority | Status                                                                                        |
| --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | --------------------------------------------------------------------------------------------- |
| REG-FR-01 | Create, read, update and delete manifests; names are unique per org.                                                                                                                                                                                        | P0       | Done                                                                                          |
| REG-FR-02 | Edits save a draft; publishing replaces the current manifest and increments `revision`.                                                                                                                                                                     | P0       | Done                                                                                          |
| REG-FR-03 | Drafts can be run from the Test tab without affecting connections.                                                                                                                                                                                          | P0       | Done                                                                                          |
| REG-FR-04 | Publishing computes breaking changes against the current manifest and requires confirmation.                                                                                                                                                                | P0       | Done                                                                                          |
| REG-FR-05 | Keep the last 10 published revisions; restore or load any into the editor.                                                                                                                                                                                  | P0       | Done                                                                                          |
| REG-FR-06 | Deleting a manifest that connections use is blocked unless forced, and lists the connections.                                                                                                                                                               | P0       | Done (#29)                                                                                    |
| REG-FR-07 | Concurrent edits are detected (optimistic concurrency on a per-manifest `etag`); the later writer gets a conflict, not a silent overwrite.                                                                                                                  | P0       | Partial (server-side check, atomic per backend process, #32; across replicas needs REG-FR-10) |
| REG-FR-08 | Registry writes go through a backend resource API on the app, not direct settings writes from the browser, so validation and audit happen server-side.                                                                                                      | P0       | Done (#32)                                                                                    |
| REG-FR-09 | Import and export manifests as JSON files.                                                                                                                                                                                                                  | P1       | Todo                                                                                          |
| REG-FR-10 | Storage is behind a `Store` interface so it can move to an App Platform kind (`DatasourceDefinition`) without UI changes.                                                                                                                                   | P1       | Todo                                                                                          |
| REG-FR-11 | Provisioning can seed manifests without resetting UI changes on restart (merge, don't overwrite).                                                                                                                                                           | P1       | Todo                                                                                          |
| REG-FR-17 | `new` is refused as the name of a new manifest (editor and server), because `/manifests/new` is the create form and the manifest could never be opened.                                                                                                     | P0       | Done (#96)                                                                                    |
| REG-FR-18 | A new required param or connection field without a default, an optional one that becomes required, and a removed default of a required one count as breaking in both comparators, since saved queries and connections that omit it then fail; found in #96. | P0       | Done (#101)                                                                                   |
| REG-FR-19 | Registry writes keep the app's other plugin settings, such as `pinned`; today a write sends only `enabled` and `jsonData`; found in #96.                                                                                                                    | P1       | Todo                                                                                          |

## Non-functional requirements

| ID         | Requirement                                                                                                                                                                                                  | Priority | Status                                                                    |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------- | ------------------------------------------------------------------------- |
| REG-NFR-01 | Supports at least 200 manifests per org within the settings size budget (≤ 4 MiB); beyond that, the App Platform store is required.                                                                          | P1       | Todo (measure)                                                            |
| REG-NFR-02 | Published changes reach every backend replica within 30 s.                                                                                                                                                   | P0       | Done (TTL)                                                                |
| REG-NFR-03 | If the registry can't be read, the backend serves the last good copy for up to 10 min and logs a warning.                                                                                                    | P0       | Done                                                                      |
| REG-NFR-04 | Only users with `plugins:write` on the app can change the registry; everyone with datasource query access can read the manifest of a connection they use.                                                    | P0       | Done (server allows org admins only, #32; custom role grants: REG-NFR-06) |
| REG-NFR-06 | Registry writes and draft runs (SEC-FR-09) honor custom RBAC roles that grant `plugins:write` on the app to non-admins (the backend sees the org role, not RBAC permissions; check via Grafana's authz API). | P1       | Todo                                                                      |
| REG-NFR-05 | Concurrent cache misses for the same manifest share one registry read (single flight), so a cold cache or an outage doesn't multiply load on the Grafana API.                                                | P1       | Done (#46)                                                                |
| REG-NFR-10 | A manifest the registry no longer has is dropped from the runtime's cache, so a later registry outage can't bring a deleted manifest back as a "last good copy"; found in #96.                               | P1       | Todo                                                                      |
| REG-NFR-11 | A write that would grow the settings past what the registry can read back (8 MiB) is refused, so the registry can't lock itself; found in #96.                                                               | P1       | Todo                                                                      |

## Known limits

- Managed service accounts are single-org. Multi-org needs the App Platform store (REG-FR-10).
