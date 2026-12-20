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

| ID        | Requirement                                                                                                                                                                                                                                                                                                                                                                                    | Priority | Status                                                                                                                                                                                 |
| --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| SQL-FR-01 | Manifest `kind: sql` with `driver` (`postgres`, `mysql`, `mssql`, `clickhouse`).                                                                                                                                                                                                                                                                                                               | P0       | Done (#37)                                                                                                                                                                             |
| SQL-FR-02 | Connection fields: host, port, database, username, password (secret), TLS mode, CA/client cert (secret).                                                                                                                                                                                                                                                                                       | P0       | Done (`pkg/sqlconn`, validated on Save & test; editor section, #38)                                                                                                                    |
| SQL-FR-03 | Query templates use **bound parameters** only (`${param}` becomes a driver placeholder); no string interpolation of values.                                                                                                                                                                                                                                                                    | P0       | Done (compiler `pkg/sqltemplate` #36; runtimes `pkg/sqlrun`: postgres #39, mysql #41, mssql #42, clickhouse #43)                                                                       |
| SQL-FR-04 | Identifiers (table, column) can only come from a param of type `identifier` validated against an allow-list or the live schema.                                                                                                                                                                                                                                                                | P1       | Todo                                                                                                                                                                                   |
| SQL-FR-05 | Time macros: `$__timeFilter(col)`, `$__timeFrom()`, `$__timeTo()`, `$__timeGroup(col, interval)` per dialect.                                                                                                                                                                                                                                                                                  | P0       | Done for all four drivers (#36, #39, #41, #42, #43)                                                                                                                                    |
| SQL-FR-06 | Results become frames with types from column metadata; wide/long time series conversion.                                                                                                                                                                                                                                                                                                       | P0       | Done (fields typed from column metadata via `sqlutil.FrameFromRows`, #39; `format: time_series` sorts by time and converts long to wide, #40)                                          |
| SQL-FR-07 | Health check runs `SELECT 1` and reports server version.                                                                                                                                                                                                                                                                                                                                       | P0       | Done for postgres (`SHOW server_version`, #39), mysql (`SELECT VERSION()`, #41), mssql (edition and product version, #42) and clickhouse (`version()`, #43)                            |
| SQL-FR-08 | Schema browser for the query editor (schemas, tables, columns) via resource calls.                                                                                                                                                                                                                                                                                                             | P1       | Todo                                                                                                                                                                                   |
| SQL-FR-09 | Sample manifests for each driver, provisioned in dev with Docker databases.                                                                                                                                                                                                                                                                                                                    | P0       | Done (`src/samples/<driver>-sample.manifest.json`: generated series, tables, sessions; dev databases in `docker-compose.yaml` with provisioned connections; run end to end in CI, #44) |
| SQL-FR-10 | `executedQueryString` shows the compiled SQL with its placeholders and the bound values, with the values of secret connection fields redacted.                                                                                                                                                                                                                                                 | P1       | Todo                                                                                                                                                                                   |
| SQL-FR-11 | A sql query's statement is compiled for its driver when the manifest is validated, so quoted references, typed driver placeholders and malformed macros fail at publish (both validators), not first when a query runs.                                                                                                                                                                        | P1       | Todo                                                                                                                                                                                   |
| SQL-FR-12 | A sql query is refused when it declares `frame`: its fields come from the column metadata, so a JSON mapping would be silently ignored.                                                                                                                                                                                                                                                        | P1       | Todo                                                                                                                                                                                   |
| SQL-FR-13 | `$__timeGroup` on SQL Server works for times after 2038 (bucket from a day offset plus seconds, not one `DATEADD` of int seconds since 1970).                                                                                                                                                                                                                                                  | P1       | Todo                                                                                                                                                                                   |
| SQL-FR-14 | ClickHouse connections with TLS default to the secure native port 9440 when the port is empty (9000 without TLS), in the backend and the editor placeholder.                                                                                                                                                                                                                                   | P1       | Todo                                                                                                                                                                                   |
| SQL-FR-15 | Connection strings in the formats of RFC 0002 §4.1 are parsed in the backend into the SQL-FR-02 fields; the password goes to `secureJsonData`; the string is never stored, logged or passed to a driver; the parse response returns the encoded password's position and encoding, never the password, and the browser's decoder yields the same credential as the Go parser (shared fixtures). | P1       | Proposed (RFC 0002)                                                                                                                                                                    |
| SQL-FR-16 | Per-driver key catalog: mapped, dropped with a visible warning, or refused (catalog keys by name, anything else by position); one host only; duplicate keys, sockets, instance names and IDN hosts refused.                                                                                                                                                                                    | P1       | Proposed (RFC 0002)                                                                                                                                                                    |
| SQL-FR-17 | TLS keys map only to the same or stricter mode (`verify-full`, with a warning when stricter); skip-verify is refused; a connection string never disables TLS; certificate and key paths are refused.                                                                                                                                                                                           | P1       | Proposed (RFC 0002)                                                                                                                                                                    |
| SQL-FR-18 | Config editor "Import from connection string": parse on paste, error list, password moved to the secure field and text cleared on success, preview, replace-password checkbox, apply to fields.                                                                                                                                                                                                | P1       | Proposed (RFC 0002)                                                                                                                                                                    |
| SQL-FR-19 | "Copy as connection string" built in the browser from `jsonData` with `password=***`; importing `***` keeps the stored password.                                                                                                                                                                                                                                                               | P2       | Proposed (RFC 0002)                                                                                                                                                                    |
| SQL-FR-20 | Provisioning accepts only `secureJsonData.connectionString`; `jsonData.connectionString` and conflicting explicit fields are errors; the parsed password is redacted.                                                                                                                                                                                                                          | P2       | Proposed (RFC 0002)                                                                                                                                                                    |
| SQL-FR-21 | The `sql/parse` resource reads no settings or secrets, does no network I/O or DNS, accepts ≤ 4 KiB, needs org role Editor or Admin and is rate-limited per user; parse outcomes are counted with bounded labels.                                                                                                                                                                               | P1       | Proposed (RFC 0002)                                                                                                                                                                    |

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

## Runtime

`pkg/sqlrun` runs a compiled statement for a connection (#39). PostgreSQL runs on pgx
(`jackc/pgx/v5` through `database/sql`), MySQL and MariaDB on `go-sql-driver/mysql` (MPL-2.0, #41),
SQL Server and Azure SQL on `microsoft/go-mssqldb` (BSD-3-Clause, #42), ClickHouse on
`ClickHouse/clickhouse-go/v2` (Apache-2.0, native protocol, #43). A driver a manifest names but the
build can't run is refused with a message naming the supported drivers.

- **Configuration** comes from the validated endpoint only. pgx's defaults from the Grafana server's
  `PG*` variables, service file and password file are replaced for host, port, database, user,
  password, TLS, fallbacks, connect hooks and session parameters.
- **Read-only:** every statement runs in a `READ ONLY` transaction that is rolled back afterwards;
  PostgreSQL sessions also start with `default_transaction_read_only = on`. A multi-statement string
  can't switch the mode back, because pgx sends statements with the extended protocol. MySQL
  commits DDL implicitly, so a read-only transaction alone doesn't stop `CREATE TABLE`: the session
  is set `READ ONLY` on the same connection before every transaction, which also undoes a query that
  switched it back. Multi-statement strings are refused by the driver.
- **SQL Server read-only:** SQL Server has no read-only transactions, so statements run in an
  ordinary transaction that is always rolled back; DDL is transactional there, so the rollback
  undoes `CREATE TABLE` and `SELECT … INTO` too. A batch that commits the transaction itself isn't
  undone, so a read-only database user (only `db_datareader`) is required (SQL-NFR-08 checks it).
  The driver resets each pooled session before reuse.
- **SQL Server driver settings:** the configuration is written out in full from the endpoint; the
  driver's defaults would trust any server certificate. TCP only and no instance name (no SQL
  Browser UDP lookups), SQL Server authentication with the required user name (never the Grafana
  service's Windows identity), no connection-string parameters. `verify-full` encrypts the session
  and verifies the certificate; a login redirected by an Azure SQL gateway or availability group
  dials through the host policy and verifies the new host's name. The dialer is a `HostDialer`, so
  the host policy resolves every name. `DECIMAL`, `NUMERIC`, `MONEY` and `SMALLMONEY` columns become
  float64 numbers and `UNIQUEIDENTIFIER` columns text. Timeouts cancel the statement on the server
  (TDS attention). `$__timeGroup` counts seconds from 1970 with `DATEADD`, whose int argument limits
  it to times before 2038 (SQL-FR-13).
- **ClickHouse read-only and limits:** ClickHouse has no transactions (the driver's are batch
  inserts whose rollback closes the connection), so statements run on the pooled connection itself.
  Before every statement the session's `readonly` level is read on the same connection: a profile
  that allows writes (0) gets `readonly=1` and `max_execution_time` sent with the statement, which
  refuses writes, DDL, setting changes (`SETTINGS readonly = 0`) and table functions that reach
  other systems (`url`, `file`, `remote`, `s3`), and stops the query on the server at the timeout; a
  `readonly=2` profile can't be raised and gets only `max_execution_time` (its statements may change
  settings and use granted table functions, so SQL-NFR-09 warns); a `readonly=1` profile accepts no
  setting and is stopped by the context deadline.
- **ClickHouse driver settings:** the native protocol only (HTTP would follow the Grafana server's
  proxy variables); configuration from the endpoint, never a DSN string. The driver skips its own
  TLS when given a dialer, so the host policy's dialer connects and Entire completes the TLS
  handshake with the endpoint's verifying configuration before any credentials are sent.
  `Decimal` columns become float64 numbers, `Nullable(T)` columns nullable fields (scanned through
  `sql.Null`, as sqlutil can't scan the driver's pointer types), and types frames can't hold
  (`UUID`, `IPv4`, `Int128`, `Array`, `Map`) text. `max_execution_time` errors (code 159) are
  timeouts (504).
- **MySQL driver settings:** configuration comes from the endpoint, never a DSN string.
  `LOAD DATA LOCAL INFILE` (reading files of the Grafana server), cleartext and pre-4.1 password
  methods, the plaintext fallback when TLS is set, and client-side interpolation of values are off; values are
  bound by the server. `DATETIME` and `TIMESTAMP` columns are read as UTC times, and `DECIMAL`
  columns as float64 numbers, as Grafana's MySQL datasource does. The driver's own log lines go to
  the plugin log at debug level.
- **Limits:** the connection's `timeout` bounds each statement through the context and, on
  PostgreSQL, `statement_timeout`; on MySQL the driver closes the connection at the deadline, which
  stops the statement (SQL-NFR-07 adds a server-side limit). Connecting is capped at 10 s.
  `rowLimit` keeps the first rows and adds a warning notice. A timeout returns status 504 with the limit in the message.
- **Pools:** one `*sql.DB` per connection, opened on first use, reopened when a new revision changes
  the driver, closed when Grafana disposes the instance after a settings change.
- **Host policy:** the driver dials through the same `netguard.Dialer` as http connections, so the
  allow-list, deny-list and built-in denials (loopback, link-local, metadata) apply to the resolved
  database address. A refusal is status 403.
- **Errors:** database and network errors are downstream errors (502), redacted like http errors.
- **Result format (SQL-FR-06):** a query's `format` is `table` (default) or `time_series`, as in
  Grafana's SQL datasources. `time_series` needs a time column and a value column; rows are sorted
  by the first time column (stable, so equal times keep their order) and a NULL time is refused.
  Text and boolean columns make the result long: it becomes a wide frame with one nullable field
  per value column and combination of those columns, which become labels; a missing point is null,
  not zero. A wide result keeps its fields. Conversion stops at 10 million cells, since many label
  values multiply a long result. Format errors are bad requests from downstream (the query, not the
  plugin). `format` belongs to sql queries; an http manifest that sets it is refused.
- **Query inspector:** `executedQueryString` is the compiled SQL with its placeholders; bound values
  are not shown (SQL-FR-10 adds them, redacted).

## Non-functional requirements

| ID         | Requirement                                                                                                                                                                                                                                                                         | Priority | Status                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| SQL-NFR-01 | Read-only: queries run in read-only transactions where supported; the docs tell admins to use a read-only database user.                                                                                                                                                            | P0       | Done for postgres (read-only transaction always rolled back, read-only session default; README tells admins to use a read-only user, #39), mysql (read-only session set before every transaction, #41), mssql (no read-only transactions: always rolled back, read-only user required, #42; SQL-NFR-08 checks it) and clickhouse (no transactions: `readonly=1` sent with every statement unless the profile is already read-only, #43; SQL-NFR-09 warns about `readonly=2` profiles) |
| SQL-NFR-02 | Statement timeout (default 30 s) and row limit (default 100 000), configurable per connection.                                                                                                                                                                                      | P0       | Done (`timeout` 1–120 s default 30, `rowLimit` 1–1 000 000 default 100 000; context deadline plus PostgreSQL `statement_timeout`; editor Limits section, #39)                                                                                                                                                                                                                                                                                                                         |
| SQL-NFR-03 | Connection pools per connection with max open/idle and lifetime limits; pools close when settings change.                                                                                                                                                                           | P0       | Done (one pool per connection: 10 open, 2 idle, 30 min lifetime, 5 min idle; closed on Dispose and on driver change, #39)                                                                                                                                                                                                                                                                                                                                                             |
| SQL-NFR-04 | Implementation uses `github.com/grafana/sqlds` where it fits, to match Grafana's SQL datasources.                                                                                                                                                                                   | P1       | Todo                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| SQL-NFR-05 | Integration tests against each database in CI with containers.                                                                                                                                                                                                                      | P0       | Done (PostgreSQL, MySQL 8.4, SQL Server 2022 and ClickHouse 25.8 service containers in CI, #39, #41, #42, #43)                                                                                                                                                                                                                                                                                                                                                                        |
| SQL-NFR-06 | SQL connections dial through the host policy (SEC-FR-01): the resolved database address is checked against the allow-list and deny-list before connecting.                                                                                                                          | P0       | Done (drivers dial through `netguard.Dialer`, which resolves and checks each address; pgx lookups pass the host through unresolved, #39)                                                                                                                                                                                                                                                                                                                                              |
| SQL-NFR-07 | MySQL and MariaDB statements are stopped server-side at the connection's timeout (`max_execution_time` on MySQL, `max_statement_time` on MariaDB), not only by closing the connection.                                                                                              | P1       | Todo                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| SQL-NFR-08 | On databases without read-only transactions (SQL Server), Save & test warns when the database user can write (INSERT, UPDATE, DELETE, ALTER or EXECUTE permission, or a writer role), since a statement that commits its own transaction is only stopped by the user's permissions. | P1       | Todo                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| SQL-NFR-09 | On ClickHouse, Save & test warns when the user's profile is `readonly=2` (statements may change settings, including `max_execution_time`, and use granted table functions such as `url`) and names the grants and profile constraint that close it.                                 | P1       | Todo                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| SQL-NFR-10 | Connection-string parsers have per-driver fixtures, fuzz targets, an unredacted round-trip property and differential tests against the drivers' parsers in an isolated environment (RFC 0002 §8).                                                                                   | P1       | Proposed (RFC 0002)                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| SQL-NFR-11 | No password from a connection string, or substring of it longer than 3 characters, appears in any error, warning, log line or metric, or in the parse response apart from the mapped fields; errors name only catalog keys or positions.                                            | P1       | Proposed (RFC 0002)                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
