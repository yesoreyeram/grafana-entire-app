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

| ID        | Requirement                                                                                                                     | Priority | Status |
| --------- | ------------------------------------------------------------------------------------------------------------------------------- | -------- | ------ |
| SQL-FR-01 | Manifest `kind: sql` with `driver` (`postgres`, `mysql`, `mssql`, `clickhouse`).                                                | P0       | Todo   |
| SQL-FR-02 | Connection fields: host, port, database, username, password (secret), TLS mode, CA/client cert (secret).                        | P0       | Todo   |
| SQL-FR-03 | Query templates use **bound parameters** only (`${param}` becomes a driver placeholder); no string interpolation of values.     | P0       | Todo   |
| SQL-FR-04 | Identifiers (table, column) can only come from a param of type `identifier` validated against an allow-list or the live schema. | P1       | Todo   |
| SQL-FR-05 | Time macros: `$__timeFilter(col)`, `$__timeFrom()`, `$__timeTo()`, `$__timeGroup(col, interval)` per dialect.                   | P0       | Todo   |
| SQL-FR-06 | Results become frames with types from column metadata; wide/long time series conversion.                                        | P0       | Todo   |
| SQL-FR-07 | Health check runs `SELECT 1` and reports server version.                                                                        | P0       | Todo   |
| SQL-FR-08 | Schema browser for the query editor (schemas, tables, columns) via resource calls.                                              | P1       | Todo   |
| SQL-FR-09 | Sample manifests for each driver, provisioned in dev with Docker databases.                                                     | P0       | Todo   |

## Non-functional requirements

| ID         | Requirement                                                                                                              | Priority | Status |
| ---------- | ------------------------------------------------------------------------------------------------------------------------ | -------- | ------ |
| SQL-NFR-01 | Read-only: queries run in read-only transactions where supported; the docs tell admins to use a read-only database user. | P0       | Todo   |
| SQL-NFR-02 | Statement timeout (default 30 s) and row limit (default 100 000), configurable per connection.                           | P0       | Todo   |
| SQL-NFR-03 | Connection pools per connection with max open/idle and lifetime limits; pools close when settings change.                | P0       | Todo   |
| SQL-NFR-04 | Implementation uses `github.com/grafana/sqlds` where it fits, to match Grafana's SQL datasources.                        | P1       | Todo   |
| SQL-NFR-05 | Integration tests against each database in CI with containers.                                                           | P0       | Todo   |
