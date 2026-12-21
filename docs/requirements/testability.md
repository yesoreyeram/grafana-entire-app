# Testability and quality

## Functional requirements

| ID        | Requirement                                                                                                               | Priority | Status                                                                  |
| --------- | ------------------------------------------------------------------------------------------------------------------------- | -------- | ----------------------------------------------------------------------- |
| TST-FR-01 | Go unit tests for manifest parsing, templating, JSONPath, auth, URL modes and registry resolution.                        | P0       | Partial (manifest, settings, runtime, registry)                         |
| TST-FR-02 | Shared manifest fixtures validated by Go and Jest tests.                                                                  | P0       | Done (`pkg/manifest/testdata/validation.json`, `compare.json`; samples) |
| TST-FR-03 | Jest/RTL tests for registry helpers, `compareManifests`, config editor and query editor.                                  | P0       | Done (registry, `useRegistry`, config and query editors, params, #75)   |
| TST-FR-04 | `@grafana/plugin-e2e` tests for every page: list, create, test, publish with breaking change, connection config, Explore. | P0       | Partial (pages, config, query editor)                                   |
| TST-FR-05 | A local mock API server for tests, so CI doesn't depend on public APIs.                                                   | P0       | Done (`pkg/mockapi`, `tests/mockapi`, #57)                              |
| TST-FR-06 | SQL integration tests against containers (SQL-NFR-05).                                                                    | P0       | Done (CI service containers for all four drivers, SQL-NFR-05, #75)      |

## Non-functional requirements

| ID         | Requirement                                                                                   | Priority | Status                                |
| ---------- | --------------------------------------------------------------------------------------------- | -------- | ------------------------------------- |
| TST-NFR-01 | Go coverage ≥ 80 % for `pkg/`; frontend ≥ 70 % for `src/shared`.                              | P1       | Todo                                  |
| TST-NFR-02 | Dependencies are injected (clock, HTTP client, registry store) so units test without network. | P0       | Partial                               |
| TST-NFR-03 | Lint clean: `golangci-lint`, ESLint with 0 warnings, Prettier, `tsc --noEmit`.                | P0       | Done (ESLint `--max-warnings=0`, #55) |
