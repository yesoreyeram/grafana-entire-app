---
name: add-sql-driver
description: Add a database driver to the SQL connector (PostgreSQL, MySQL, SQL Server, ClickHouse, later others) with safe defaults, macros, tests and samples.
---

# Add a SQL driver

Read `docs/requirements/sql-connector.md` and the security-architect agent first.

1. Use a maintained pure-Go `database/sql` driver (no CGO); add it with `go get` and check its licence.
2. Register the driver behind the SQL runtime interface: DSN building from connection fields (host, port, database, user, secret password, TLS), never from a raw user-supplied DSN string.
3. Safety: bound parameters only, read-only transaction where supported, statement timeout and row limit from connection settings, pool limits per connection.
4. Dialect: implement time macros (`$__timeFilter`, `$__timeFrom`, `$__timeTo`, `$__timeGroup`) and identifier quoting.
5. Health check `SELECT 1` plus server version.
6. Types: map column types to frame field types; test nullable columns and time zones.
7. Tests: unit tests for DSN and macros; integration tests against the database in a container in CI.
8. Sample manifest in `src/samples/`, provisioning, docs, requirement statuses.
