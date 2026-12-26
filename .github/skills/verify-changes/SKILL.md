---
name: verify-changes
description: Run every check this repo's CI runs (lint, typecheck, unit, race and fuzz tests, security scans, build) and fix failures before committing. Use before any commit or push in grafana-entire-app.
---

# Verify changes

1. Install once: `mise install && mise run setup`. Without mise, use the commands in `mise.toml` directly (pnpm, go, golangci-lint, gosec, govulncheck, mage).
2. Run `mise run ci`. It runs, in order of dependency:
   - `lint` → `pnpm run lint`, `pnpm run format:check`, `go vet ./...`, `golangci-lint run ./...`, `pnpm run typecheck`
   - `test` → `pnpm run test:ci`, `go test -race -count=1 ./pkg/...`
   - `security` → `pnpm run audit`, `gosec -quiet ./pkg/...`, `govulncheck ./...`
   - `build` → webpack (via `.config`) and `mage -v build:linux`
3. For parser or template changes also run `mise run test:fuzz`.
4. Fix the cause of every failure. Do not disable lint rules, skip tests or add audit exceptions to get green. An audit exception needs a justification and review date in `docs/security/audit-exceptions.md` and must be approved by a maintainer.
5. `mise run fix` applies safe auto-fixes (ESLint, Prettier, golangci-lint).
6. If `vuln.go.dev` or other hosts are unreachable in your environment, say so in your report; CI runs those checks.
