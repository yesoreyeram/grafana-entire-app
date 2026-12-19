# Copilot instructions for grafana-entire-app

Entire is a Grafana app plugin (`yesoreyeram-entire-app`, `src/`) with a nested backend datasource (`yesoreyeram-entire-datasource`, `src/datasource/`, Go in `pkg/`). Users author **manifests** that describe an API, publish them to a registry in the app's settings, and create **connections** (datasources) that follow the published manifest.

Before changing code, read `.config/AGENTS/instructions.md`, `docs/development.md` and the relevant `docs/requirements/<area>.md`.

## Commands (mise)

- `mise run setup` · `mise run ci` (lint, typecheck, unit tests, security, build)
- `mise run test` · `mise run test:e2e` (needs `mise run grafana`) · `mise run fix`
- Package manager is **pnpm**; never commit `package-lock.json`.

## Rules

- Never modify `.config/`; never change plugin IDs or types; `plugin.json` changes need a Grafana restart.
- Secrets only in `secureJsonData`; never log, return or display them unredacted.
- `@grafana/ui` components and theme tokens first.
- Every behaviour change has tests; reference requirement IDs (e.g. `HTTP-FR-03`) in commits.

Specialised agents live in `.github/agents/`; reusable procedures live in `.github/skills/`.
