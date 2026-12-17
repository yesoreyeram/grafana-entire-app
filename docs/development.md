# Development workflow

## Build and check

```bash
npm ci
npm run typecheck && npm run lint && npm run test:ci
npm run build                                  # webpack via .config/
go vet ./pkg/... && go test -race ./pkg/...
mage -v build:linux                            # SDK mage targets
```

Go: 1.24 with `grafana-plugin-sdk-go` v0.284.0. If module downloads fail behind a proxy, use
`GOPROXY='https://proxy.golang.org|direct' GOTOOLCHAIN=local`.

## Run Grafana and refresh screenshots

```bash
npm run provisioning
scripts/local-grafana.sh                       # or: docker compose up
pip install playwright && python3 -m playwright install chromium   # once
python3 scripts/screenshots.py http://127.0.0.1:3000
```

Restart Grafana after any `plugin.json` change.

## Working on an item

1. Pick the highest-priority open issue under an epic (P0 first; HTTP before SQL).
2. Implement with tests. Keep functions small, names clear, errors wrapped with context.
3. Update the requirement's **Status** in `docs/requirements/` and reference its ID in the commit.
4. If UI changed, regenerate screenshots and update the PR description:
   `python3 scripts/pr_body.py $(git rev-parse HEAD) > /tmp/body.md` then
   `gh api -X PATCH repos/yesoreyeram/grafana-entire-app/pulls/2 -F body=@/tmp/body.md`.
5. Close or comment on the issue with what changed.

## Rules

- Don't modify `.config/`. Don't change plugin IDs or types.
- Secrets only in `secureJsonData`; never log or return them.
- `@grafana/ui` components first; theme tokens via `useStyles2`.
