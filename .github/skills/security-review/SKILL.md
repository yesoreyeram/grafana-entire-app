---
name: security-review
description: Review a change or the codebase for SSRF, secret leakage, injection, authorization and supply-chain issues and fix what is found. Use before merging changes to runtime, auth, registry or dependencies.
---

# Security review

1. Scope: `git diff origin/main...HEAD` or the files named.
2. Run `mise run security` and `golangci-lint run ./...` (includes gosec rules).
3. Walk the checklist in `.github/agents/security-architect.agent.md` (SSRF, secrets, injection, authorization, limits, supply chain).
4. For each finding: severity, file:line, how it is exploited, fix. Fix with a regression test (negative tests, fuzz targets for parsers).
5. Update `docs/requirements/security.md` statuses and add IDs for new controls.
6. Never paste real secrets into code, tests, logs, issues or PRs.
