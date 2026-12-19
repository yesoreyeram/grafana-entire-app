# Dependency audit exceptions

`pnpm audit --prod --audit-level high` runs in CI and blocks merges. An exception is allowed only
when the vulnerable code is not shipped in this plugin's bundle or is unreachable, and must be
listed here and in `package.json` → `pnpm.auditConfig.ignoreGhsas`. Review every exception
monthly and remove it as soon as a fixed version is available upstream.

| Advisory                                   | Package            | Path                                         | Why it is excepted                                                                                                                                               | Added      | Review by  |
| ------------------------------------------ | ------------------ | -------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------- | ---------- |
| GHSA-x8j4-g9rr-8j87 (ReDoS in `matchPath`) | `react-router` 6.x | `@grafana/ui` → `react-router-dom-v5-compat` | `@grafana/ui`, `react-router` and `react-router-dom` are externals provided by Grafana at runtime; this plugin does not bundle them. Fixed by upgrading Grafana. | 2026-12-18 | 2027-01-18 |
