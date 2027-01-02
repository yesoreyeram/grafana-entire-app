# Development workflow

All tooling runs through [mise](https://mise.jdx.dev): it pins Node, pnpm, Go, golangci-lint, mage,
gosec and govulncheck (`mise.toml`), and CI calls the same tasks.

```bash
mise install && mise run setup     # tools and dependencies
mise tasks                         # list tasks
mise run ci                        # lint, typecheck, unit tests, security, build
```

| Task                       | What it runs                                                                                               |
| -------------------------- | ---------------------------------------------------------------------------------------------------------- |
| `lint`                     | ESLint (fails on any warning), Prettier check, `go vet`, golangci-lint (incl. gosec rules), `tsc --noEmit` |
| `fix`                      | ESLint/Prettier/golangci-lint auto-fixes                                                                   |
| `test`                     | Jest, `go test -race` with coverage                                                                        |
| `test:fuzz`                | Go fuzz targets (`FUZZTIME`, default 30s)                                                                  |
| `test:e2e`                 | Playwright with `@grafana/plugin-e2e` against `GRAFANA_URL`                                                |
| `security`                 | `pnpm audit` (high+), gosec, govulncheck                                                                   |
| `build`                    | webpack via `.config`, backend via SDK mage targets                                                        |
| `grafana` / `grafana:stop` | Local Grafana 13.4.0 without Docker on :3000 (admin/admin)                                                 |
| `server`                   | Grafana with docker compose                                                                                |
| `screenshots`              | Regenerate `docs/screenshots/`                                                                             |

Package manager: **pnpm** (`pnpm-lock.yaml`). Install scripts are disabled in `.npmrc`. Audit
exceptions need a justification in [`docs/security/audit-exceptions.md`](security/audit-exceptions.md).

Without mise, run the commands in `mise.toml` directly. Go is 1.27.5 with `grafana-plugin-sdk-go`
v0.303. Without mise, `GOTOOLCHAIN=go1.27.5` downloads the toolchain through the Go module proxy.
Set `PLAYWRIGHT_CHANNEL=chrome` to run e2e with an installed Google Chrome.

Unit tests inject their dependencies instead of changing package state (TST-NFR-02). A connection
takes its manifest source, host policy, DNS resolver, logger, metrics, clock and connection set from
`deps` (`pkg/plugin/deps.go`): tests build one with `testDeps(t)` (plain http to loopback allowed) and
`newTestDatasource`, and swap single fields, such as `withPolicy` or a fake resolver. The app takes its
registry and logger through `app.NewAppFactory`. `NewDatasource` and `NewApp` use the process defaults.

SQL integration tests (`pkg/sqlrun`, `pkg/plugin`) run when a test database is configured, and are
skipped otherwise. CI runs them against PostgreSQL, MySQL, SQL Server and ClickHouse service
containers; they include every sql sample manifest end to end (Save & test and each query with its
default params). The quickest local setup is the dev databases of `docker-compose.yaml`
(`docker compose up -d postgres mysql mssql clickhouse`, ports on 127.0.0.1, passwords in that file).
Otherwise start any PostgreSQL, MySQL (8.0 or later), SQL Server (2017 or later; for example
`docker run -e ACCEPT_EULA=Y -e MSSQL_SA_PASSWORD=... -p 1433:1433 mcr.microsoft.com/mssql/server:2022-latest`)
or ClickHouse (for example
`docker run -e CLICKHOUSE_USER=entire -e CLICKHOUSE_PASSWORD=... -p 9000:9000 clickhouse/clickhouse-server:25.8`,
or the single `clickhouse` binary with `clickhouse server`; the user needs a profile that allows
writes, so the tests show that Entire makes statements read-only) and set the variables of the ones
you have:

```bash
export ENTIRE_TEST_POSTGRES_HOST=127.0.0.1 ENTIRE_TEST_POSTGRES_PORT=5432 \
  ENTIRE_TEST_POSTGRES_USER=postgres ENTIRE_TEST_POSTGRES_PASSWORD=... ENTIRE_TEST_POSTGRES_DATABASE=postgres
export ENTIRE_TEST_MYSQL_HOST=127.0.0.1 ENTIRE_TEST_MYSQL_PORT=3306 \
  ENTIRE_TEST_MYSQL_USER=entire ENTIRE_TEST_MYSQL_PASSWORD=... ENTIRE_TEST_MYSQL_DATABASE=entire
export ENTIRE_TEST_MSSQL_HOST=127.0.0.1 ENTIRE_TEST_MSSQL_PORT=1433 \
  ENTIRE_TEST_MSSQL_USER=sa ENTIRE_TEST_MSSQL_PASSWORD=...
export ENTIRE_TEST_CLICKHOUSE_HOST=127.0.0.1 ENTIRE_TEST_CLICKHOUSE_PORT=9000 \
  ENTIRE_TEST_CLICKHOUSE_USER=entire ENTIRE_TEST_CLICKHOUSE_PASSWORD=...
mise run test:backend
```

### Mock API for e2e tests

The e2e data checks run against a local mock API (`pkg/mockapi`, command `tests/mockapi`), not a
public one (TST-FR-05). It serves the JSONPlaceholder endpoints the jsonplaceholder sample calls
(`/users`, `/users/{id}`, `/posts`, `/todos` with `userId`, `completed` and `_limit`) with fixed
data, over https with a self-signed certificate made at start, so the default host policy (https
only) applies. `/credential` answers with the SHA-256 digest of the bearer token a request carried, so
a test can tell which secret a connection sends without the secret showing up anywhere. The provisioned
`JSONPlaceholder` connection takes its URL from `$ENTIRE_MOCK_API_URL` and skips verifying that
certificate (development only).

- `mise run grafana` builds it and serves it on `127.0.0.2:8443` (`ENTIRE_MOCK_API_ADDR`); only that
  address is exempted from the loopback deny list, so `localhost` stays refused.
- `docker-compose.yaml` runs it as the `mockapi` service (`https://mockapi:8443`); Grafana starts
  once it is healthy.
- Run it alone with `go run ./tests/mockapi -addr 127.0.0.1:8443`.

`pkg/plugin` runs the jsonplaceholder sample against it, so a change to either that would break
the e2e data fails the unit tests first. The httpbin Test tab check still names `httpbin.org`; it
asserts only the redacted request, so it passes whether or not httpbin answers.

`tests/platformGates.spec.ts` checks what RFC 0008 and RFC 0009 assume about Grafana: how it stores and
replaces secrets and who may run a health check (TST-FR-07). If it fails on a new Grafana version, the
designs need revising, not the test.

`tests/layout.light.spec.ts` and `tests/layout.dark.spec.ts` open every page at 1280 px, the
narrowest supported width, in each theme and fail on horizontal scroll (UI-NFR-02). Add new pages
to `describeLayout` in `tests/layout.ts`.

### Manifest schema

`src/schemas/manifest.schema.json` is compiled to `src/shared/generated/validateManifest.js`, so the
browser generates no code and the app works under a CSP without `'unsafe-eval'` (SEC-NFR-06). After
changing the schema, run `pnpm run schema:compile` and copy it to `pkg/manifest/`; unit tests fail while
either copy is out of date.

## CI

`.github/workflows/ci.yml`: frontend, fuzz, backend (race, SQL integration tests against
PostgreSQL, MySQL, SQL Server and ClickHouse service containers), security (pnpm audit, govulncheck,
gosec SARIF), build/package/validate (every `@grafana/plugin-validator` analyzer on the packaged zip;
errors fail the job), and e2e across supported Grafana versions. `codeql.yml` scans
Go, TypeScript and workflows. `copilot-setup-steps.yml` prepares the Copilot coding agent.

## AI agents

- `.github/copilot-instructions.md`: repo-wide instructions.
- `.github/agents/*.agent.md`: system design, security, UX/UI, observability, infra, code quality,
  testing and docs specialists.
- `.github/skills/*/SKILL.md` (linked into `.claude/skills` and `.codex/skills`): verify-changes,
  run-e2e, refresh-screenshots, work-on-requirement, add-manifest-capability, add-sql-driver,
  security-review.

## Working on an item

Follow the `work-on-requirement` skill. In short: pick the highest-priority open requirement,
implement with tests, `mise run ci`, refresh screenshots for UI changes, update the requirement
status, commit with the requirement ID, push, update the PR and the issue.

## Rules

- Don't modify `.config/`. Don't change plugin IDs or types. Restart Grafana after `plugin.json` changes.
- Secrets only in `secureJsonData`; never log or return them.
- `@grafana/ui` components first; theme tokens via `useStyles2`.
