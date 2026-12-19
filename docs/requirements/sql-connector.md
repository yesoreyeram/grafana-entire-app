# SQL connector

Starts once the HTTP connector P0 items are done. A SQL manifest describes a database family;
connections supply host, database and credentials; queries are parameterized SQL templates.

## Drivers (first release)

Chosen for usage in Grafana deployments, maintained pure-Go drivers (no CGO) and licences that
allow distribution.

| Database                                                                         | Go driver                                | Why                                                 |
| -------------------------------------------------------------------------------- | ---------------------------------------- | --------------------------------------------------- |
| PostgreSQL (also TimescaleDB, CockroachDB, AlloyDB, Aurora PostgreSQL, Supabase) | `github.com/jackc/pgx/v5` (stdlib)       | Most used SQL source; many wire-compatible products |
| MySQL / MariaDB (also Aurora MySQL, PlanetScale, TiDB)                           | `github.com/go-sql-driver/mysql`         | Second most common; wire-compatible family          |
| Microsoft SQL Server / Azure SQL                                                 | `github.com/microsoft/go-mssqldb`        | Enterprise default                                  |
| ClickHouse                                                                       | `github.com/ClickHouse/clickhouse-go/v2` | Common for observability and analytics data         |

Later candidates: Snowflake, BigQuery, Databricks SQL, Oracle (`sijms/go-ora`), Trino. SQLite is
excluded: it reads files on the Grafana server.

## Functional requirements

| ID        | Requirement                                                                                                                                                                                                             | Priority | Status                                                                                 |
| --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | -------------------------------------------------------------------------------------- |
| SQL-FR-01 | Manifest `kind: sql` with `driver` (`postgres`, `mysql`, `mssql`, `clickhouse`).                                                                                                                                        | P0       | Done (#37)                                                                             |
| SQL-FR-02 | Connection fields: host, port, database, username, password (secret), TLS mode, CA/client cert (secret).                                                                                                                | P0       | Done (`pkg/sqlconn`, validated on Save & test; editor section, #38)                    |
| SQL-FR-03 | Query templates use **bound parameters** only (`${param}` becomes a driver placeholder); no string interpolation of values.                                                                                             | P0       | Partial (compiler in `pkg/sqltemplate`, #36; runs once the SQL runtime lands)          |
| SQL-FR-04 | Identifiers (table, column) can only come from a param of type `identifier` validated against an allow-list or the live schema.                                                                                         | P1       | Todo                                                                                   |
| SQL-FR-05 | Time macros: `$__timeFilter(col)`, `$__timeFrom()`, `$__timeTo()`, `$__timeGroup(col, interval)` per dialect.                                                                                                           | P0       | Partial (all four dialects in `pkg/sqltemplate`, #36; runs once the SQL runtime lands) |
| SQL-FR-06 | Results become frames with types from column metadata; wide/long time series conversion.                                                                                                                                | P0       | Todo                                                                                   |
| SQL-FR-07 | Health check runs `SELECT 1` and reports server version.                                                                                                                                                                | P0       | Todo                                                                                   |
| SQL-FR-08 | Schema browser for the query editor (schemas, tables, columns) via resource calls.                                                                                                                                      | P1       | Todo                                                                                   |
| SQL-FR-09 | Sample manifests for each driver, provisioned in dev with Docker databases.                                                                                                                                             | P0       | Todo                                                                                   |
| SQL-FR-10 | `executedQueryString` shows the compiled SQL with its placeholders and the bound values, with the values of secret connection fields redacted.                                                                          | P1       | Todo                                                                                   |
| SQL-FR-11 | A sql query's statement is compiled for its driver when the manifest is validated, so quoted references, typed driver placeholders and malformed macros fail at publish (both validators), not first when a query runs. | P1       | Todo                                                                                   |

## Manifest shape

A sql manifest (SQL-FR-01) declares `kind: sql` and a `driver`; each query has a `sql` statement
instead of a `request`. `url`, `auth` and `health` belong to http manifests and are refused, and an
http manifest can't declare `driver` or `sql`. Both validators apply these rules with the same
messages (MAN-NFR-02). The statement's `${…}` references follow the same scope as an http request.

## Query templates

A query's SQL is a template compiled per dialect by `pkg/sqltemplate` (SQL-FR-03, SQL-FR-05):

- `${param}`, `${config.key}`, `${__from}`, `${__to}`, `${__from:ms}` and `${__to:ms}` each become a
  driver placeholder (`$1` PostgreSQL, `?` MySQL and ClickHouse, `@p1` SQL Server) and their values
  are bound, never written into the SQL. A multi-value param becomes one placeholder per value, so
  `id IN (${ids})` works; an empty list binds a single `NULL`.
- References inside quotes (`'${x}'`) are rejected: write them without quotes. Driver placeholders
  typed into a template (`$1`, `?`, `@p1`) are rejected, because they would shift the numbering.
  Text inside string literals, quoted identifiers, dollar quotes and comments is left as it is.
- Macros: `$__timeFilter(col)` becomes `col BETWEEN <from> AND <to>` with both bounds bound;
  `$__timeFrom()` and `$__timeTo()` bind one bound; `$__timeGroup(col, 5m)` floors `col` to buckets
  of whole seconds (`ms`, `s`, `m`, `h`, `d`, `w`, or `$__interval`). A macro's column must be a
  plain or quoted, optionally qualified, column name.

## Connection settings

A sql connection (SQL-FR-02) stores `host`, `port`, `database`, `username` and `tlsMode` in
`jsonData`, and `password`, `tlsCACert`, `tlsClientCert` and `tlsClientKey` in `secureJsonData`.
`pkg/sqlconn` validates them for the manifest's driver and returns an `Endpoint` that drivers build
their configuration from, never from a DSN string a user typed:

- Host: a DNS name, IPv4 address or IPv6 address without brackets. URLs, `host:port`, host lists,
  credentials and whitespace are refused, so a value can't smuggle driver options.
- Port: 1–65535; empty uses the driver's standard port (5432, 3306, 1433, 9000).
- Database: required for postgres and mysql; mssql and clickhouse fall back to the user's default.
  Database and user names are at most 128 characters without control characters.
- TLS: `verify-full` (default) checks the certificate chain against the custom CA or the system
  roots and the host name, TLS 1.2 or later, with an optional client certificate and key (both or
  neither). `disable` is for local databases and refuses stored certificates. There is no
  encrypt-without-verify mode.

## Non-functional requirements

| ID         | Requirement                                                                                                                                                | Priority | Status |
| ---------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ------ |
| SQL-NFR-01 | Read-only: queries run in read-only transactions where supported; the docs tell admins to use a read-only database user.                                   | P0       | Todo   |
| SQL-NFR-02 | Statement timeout (default 30 s) and row limit (default 100 000), configurable per connection.                                                             | P0       | Todo   |
| SQL-NFR-03 | Connection pools per connection with max open/idle and lifetime limits; pools close when settings change.                                                  | P0       | Todo   |
| SQL-NFR-04 | Implementation uses `github.com/grafana/sqlds` where it fits, to match Grafana's SQL datasources.                                                          | P1       | Todo   |
| SQL-NFR-05 | Integration tests against each database in CI with containers.                                                                                             | P0       | Todo   |
| SQL-NFR-06 | SQL connections dial through the host policy (SEC-FR-01): the resolved database address is checked against the allow-list and deny-list before connecting. | P0       | Todo   |
