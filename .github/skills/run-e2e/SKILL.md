---
name: run-e2e
description: Start a local Grafana with this plugin and run the @grafana/plugin-e2e Playwright suite, or write a new e2e test. Use when UI flows change or e2e tests need adding or fixing.
---

# Run and write e2e tests

## Run

1. `mise run grafana` — builds, regenerates provisioning and starts Grafana 13.4.0 on :3000 without Docker (`scripts/local-grafana.sh`). Alternative: `mise run server` (docker compose).
2. Browser: `pnpm exec playwright install chromium`, or set `PLAYWRIGHT_CHANNEL=chrome` to use an installed Google Chrome.
3. `mise run test:e2e` (uses `GRAFANA_URL`, default `http://127.0.0.1:3000`).
4. `mise run grafana:stop` when done.

## Write

- Read `.config/AGENTS/e2e-testing.md` first.
- Import `test`/`expect` from `@grafana/plugin-e2e`. Use fixtures (`gotoDataSourceConfigPage`, `readProvisionedDataSource`, `panelEditPage`, `selectors`) and `getByGrafanaSelector`.
- Use provisioned data (`provisioning/datasources/datasources.yml`, uids `jsonplaceholder`, `httpbin-*`). Tests must not depend on each other.
- Selects need `inputId` so `getByRole('combobox', { name })` works.
- Never depend on public APIs. Data checks use the `JSONPlaceholder` connection, which calls the local mock API (`tests/mockapi`, fixed data; see docs/development.md). Extend `pkg/mockapi` when a test needs another endpoint.
