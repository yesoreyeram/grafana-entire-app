# Requirements

Functional (FR) and non-functional (NFR) requirements for Entire, split by area. Each
requirement has a stable ID, a priority and a status. GitHub epics link back to these IDs, and
pull requests reference the IDs they implement.

**Goal.** Grafana users can build, test, publish and maintain their own datasources entirely inside
Grafana, on a governed backend runtime that gives them alerting, recorded queries, RBAC and
auditing like any built-in datasource.

| Area                         | Document                                   | Epic label           |
| ---------------------------- | ------------------------------------------ | -------------------- |
| Manifest format              | [manifest.md](manifest.md)                 | `area/manifest`      |
| Registry and storage         | [registry.md](registry.md)                 | `area/registry`      |
| Registry store (RFC 0007)    | [registry-store.md](registry-store.md)     | `area/registry`      |
| HTTP connector runtime       | [http-connector.md](http-connector.md)     | `area/http`          |
| Authentication and secrets   | [auth-and-secrets.md](auth-and-secrets.md) | `area/auth`          |
| SQL connector                | [sql-connector.md](sql-connector.md)       | `area/sql`           |
| App UI and UX                | [ui-ux.md](ui-ux.md)                       | `area/ui`            |
| Security                     | [security.md](security.md)                 | `area/security`      |
| Observability                | [observability.md](observability.md)       | `area/observability` |
| Auditability                 | [auditability.md](auditability.md)         | `area/audit`         |
| Publish approvals (RFC 0006) | [approvals.md](approvals.md)               | `area/audit`         |
| Reliability                  | [reliability.md](reliability.md)           | `area/reliability`   |
| Scalability and performance  | [scalability.md](scalability.md)           | `area/scalability`   |
| Testability and quality      | [testability.md](testability.md)           | `area/testing`       |
| Build, CI and release        | [ci-release.md](ci-release.md)             | `area/ci`            |
| Query variables              | [variables.md](variables.md)               | `area/variables`     |

## Conventions

- **Priority:** `P0` blocks a production release, `P1` expected for GA, `P2` later.
- **Status:** `Done`, `Partial`, `Todo`; `Proposed (RFC NNNN)` while the RFC in
  [docs/rfcs](../rfcs/README.md) that introduces the requirement is not yet accepted.
- **Order of work:** finish P0 for HTTP (manifest, registry, http, auth, security, ui), then start
  the SQL connector, then the remaining P1 items across areas.
- **Principles:** security first; clean, readable code; `@grafana/ui` components first, custom
  components only where Grafana has none; every behaviour change ships with tests.
