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

`tests/layout.light.spec.ts` and `tests/layout.dark.spec.ts` open every page at 1280 px, the
narrowest supported width, in each theme and fail on horizontal scroll (UI-NFR-02). Add new pages
to `describeLayout` in `tests/layout.ts`.

## CI

`.github/workflows/ci.yml`: frontend, backend (race + fuzz, SQL integration tests against
PostgreSQL, MySQL, SQL Server and ClickHouse service containers), security (pnpm audit, govulncheck,
gosec SARIF), build/package/validate, and e2e across supported Grafana versions. `codeql.yml` scans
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
