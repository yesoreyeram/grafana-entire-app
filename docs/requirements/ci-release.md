# Build, CI and release

## Functional requirements

| ID       | Requirement                                                                                           | Priority | Status                                                                                                                                                               |
| -------- | ----------------------------------------------------------------------------------------------------- | -------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| CI-FR-01 | GitHub Actions on PRs: typecheck, lint, Jest, Go test with race detector, webpack build, mage build.  | P0       | Done                                                                                                                                                                 |
| CI-FR-02 | e2e with `@grafana/plugin-e2e` against the supported Grafana versions (≥ 13.2).                       | P0       | Done                                                                                                                                                                 |
| CI-FR-03 | `@grafana/plugin-validator` runs on the packaged zip.                                                 | P0       | Done (every package analyzer and, with `-sourceCodeUri`, the source analyzers: osv-scanner, gosec, code rules, #58; react-router 7 removed the last audit exception) |
| CI-FR-04 | Release workflow builds all platforms, signs and publishes a GitHub release with changelog.           | P1       | Todo                                                                                                                                                                 |
| CI-FR-05 | Screenshots regenerated in CI and attached to the PR when UI files change.                            | P2       | Todo                                                                                                                                                                 |
| CI-FR-06 | `plugin.json` lists catalog screenshots shipped in the archive, kept in sync with `docs/screenshots`. | P1       | Todo                                                                                                                                                                 |

## Non-functional requirements

| ID        | Requirement                                                                                  | Priority | Status |
| --------- | -------------------------------------------------------------------------------------------- | -------- | ------ |
| CI-NFR-04 | One task runner (`mise.toml`) pins tools and defines every task; CI only calls mise tasks.   | P0       | Done   |
| CI-NFR-05 | pnpm is the package manager with a frozen lockfile; install scripts are disabled (`.npmrc`). | P0       | Done   |
| CI-NFR-01 | Builds use the `.config/` webpack setup and the SDK mage targets only.                       | P0       | Done   |
| CI-NFR-02 | PR pipeline finishes in under 15 min.                                                        | P1       | Todo   |
| CI-NFR-03 | Conventional commit messages and a `CHANGELOG.md`.                                           | P1       | Todo   |
