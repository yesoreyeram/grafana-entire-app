# Dependency audit exceptions

`pnpm audit --prod --audit-level high` runs in CI and blocks merges. An exception is allowed only
when the vulnerable code is not shipped in this plugin's bundle or is unreachable, and must be
listed here and in `package.json` → `pnpm.auditConfig.ignoreGhsas`. Review every exception
monthly and remove it as soon as a fixed version is available upstream.

None. The last one, GHSA-x8j4-g9rr-8j87 (ReDoS in `react-router` 6.x `matchPath`), was removed on
2026-12-21 by upgrading to `react-router-dom` 7 and overriding the `react-router` that
`@grafana/ui`'s `react-router-dom-v5-compat` resolves to 7.x (`package.json` → `pnpm.overrides`).
`src/packaging.test.ts` fails if a vulnerable `react-router` returns to the lockfile.

| Advisory | Package | Path | Why it is excepted | Added | Review by |
| -------- | ------- | ---- | ------------------ | ----- | --------- |
