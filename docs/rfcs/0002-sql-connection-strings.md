# RFC 0002: SQL connection strings — paste a DSN, keep validated fields and separate secrets

| Field          | Value                                                                                   |
| -------------- | --------------------------------------------------------------------------------------- |
| Status         | Draft (in review)                                                                       |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                       |
| Created        | 2026-12-20                                                                              |
| Area           | sql, auth, security, ui                                                                 |
| Requirements   | [sql-connector.md](../requirements/sql-connector.md) `SQL-FR-15`…`SQL-FR-20` (proposed) |
| Decision owner | Repository owner                                                                        |

## 1. Summary

SQL connections today are configured field by field: host, port, database, username, password,
TLS mode, CA, client certificate and key (SQL-FR-02). Database users and DBAs usually hand over a
**connection string** instead (`postgres://…`, `user:pass@tcp(host)/db`, `Server=…;Database=…`,
`clickhouse://…`).

This RFC proposes that the connection editor (and provisioning) **accept a connection string as
input**, parse it **on the server** with a strict, per-driver allow-list, and store the result as
the **same validated fields** as today, with the **password and TLS material in
`secureJsonData`**, separately from the string. The raw string is **never stored, never passed to
a driver and never logged**. Every security property of the current design holds, because drivers
still build their configuration from the validated `Endpoint` (`pkg/sqlconn`) only.

## 2. Motivation

- **Speed and fewer mistakes:** copying five values from a DSN into five fields invites typos
  (port, database name, user); pasting one string doesn't.
- **Familiarity:** cloud consoles (RDS, Azure SQL, Cloud SQL, ClickHouse Cloud, Supabase, Neon)
  show a connection string first.
- **Provisioning:** teams migrating from other tools already have DSNs in their configuration.
- **Round trip:** DBAs and support need to see "what is this connection pointing at" in the
  format they know.

### Why not simply store the DSN?

`pkg/sqlconn` deliberately builds driver configuration from validated fields, "never from a DSN
string a user typed, so a field value can't add driver options". A raw DSN passed to a driver
can:

| Driver     | What a raw DSN could do                                                                                                                                                                                                                                                       |
| ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| PostgreSQL | `sslmode=disable` / `prefer`; multiple hosts with fallback; `host=/var/run/postgresql` (a Unix socket on the Grafana server); `passfile`, `service`, `sslrootcert=/path` (read files of the Grafana server); `options=-c default_transaction_read_only=off` (undo read-only). |
| MySQL      | `allowAllFiles=true` / `LOAD DATA LOCAL INFILE` (read server files); `allowCleartextPasswords`, `allowOldPasswords`; `tls=skip-verify`; `interpolateParams=true` (client-side value interpolation); `multiStatements=true`.                                                   |
| SQL Server | `TrustServerCertificate=true`; `encrypt=disable`; instance names (SQL Browser UDP lookups); Windows/integrated auth as the Grafana service identity; `ApplicationIntent`, `failoverpartner` (a second host).                                                                  |
| ClickHouse | `secure=false`, `skip_verify=true`; HTTP protocol (follows the Grafana server's proxy variables); `settings` like `readonly=0`.                                                                                                                                               |

So a DSN must be **parsed into fields**, not passed through.

### Goals

1. Accept connection strings for each supported driver in their common formats.
2. Parse on the **server**; store only validated fields; secrets in `secureJsonData`.
3. Map security options (TLS) **onto the existing TLS fields**, and refuse anything that would
   weaken them unless the same explicit choice the form already requires is made.
4. Refuse — never silently drop — options outside a per-driver allow-list, naming the key.
5. Offer a redacted "copy as connection string" view.
6. Same behaviour in the UI and in provisioning.

### Non-goals

- Passing arbitrary driver options through (the point of this RFC is that we don't).
- Multi-host / failover connections, Unix sockets, Windows integrated auth, Kerberos, cloud IAM
  tokens (AUTH-FR-09 covers cloud auth later; see §9).
- Changing how queries run.

## 3. Use cases

| #    | Who               | Scenario                                                                                                                 |
| ---- | ----------------- | ------------------------------------------------------------------------------------------------------------------------ |
| UC-1 | Connection admin  | Pastes `postgres://grafana_ro:s3cret@db.internal:5432/sales?sslmode=verify-full` from the RDS console.                   |
| UC-2 | Connection admin  | Pastes an Azure SQL ADO string `Server=tcp:x.database.windows.net,1433;Database=crm;User ID=ro;Password=…;Encrypt=True;` |
| UC-3 | Connection admin  | Pastes `ro:pw@tcp(mysql.internal:3306)/shop?tls=true&timeout=5s`.                                                        |
| UC-4 | Connection admin  | Pastes `clickhouse://ro:pw@ch.internal:9440/analytics?secure=true`.                                                      |
| UC-5 | Platform engineer | Provisions connections from YAML using `jsonData.connectionString` + `secureJsonData.password`.                          |
| UC-6 | Support / DBA     | Copies a redacted connection string of an existing connection to compare with the database config.                       |
| UC-7 | Connection admin  | Pastes a string with `sslmode=disable` for a local dev database and must confirm "disable TLS" like in the form.         |

## 4. Proposal

### 4.1 Parsing, on the server

- New package functions `sqlconn.ParseConnectionString(driver, s string) (Parsed, error)` with
  one parser per driver: `dsn_postgres.go`, `dsn_mysql.go`, `dsn_mssql.go`, `dsn_clickhouse.go`.
- Formats:

| Driver     | Accepted                                                                                                                                                |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| PostgreSQL | `postgres://` / `postgresql://` URLs; libpq `key=value` strings (quoted values, escapes)                                                                |
| MySQL      | go-sql-driver form `user:pass@tcp(host:port)/db?opts`; `mysql://user:pass@host:port/db?opts` URLs                                                       |
| SQL Server | `sqlserver://user:pass@host:port?database=db&…` URLs; ADO `Key=Value;` strings (`Server`, `Data Source`, `Address` aliases, `tcp:` prefix, `host,port`) |
| ClickHouse | `clickhouse://user:pass@host:port/db?opts` URLs (native protocol only)                                                                                  |

- Parsers are **our own small parsers**, not the drivers' DSN parsers, because the drivers'
  parsers apply defaults and environment (`PG*` variables, service files) and accept options we
  must refuse. Where a driver exposes a pure parser that applies no environment, the
  implementation may wrap it, as long as the allow-list is applied to its output.
- `Parsed` holds exactly the fields of SQL-FR-02 plus the allow-listed options:
  `Host, Port, Database, Username, Password, TLSMode, Options map[string]string, Warnings []string`.
- After parsing, the fields go through the **same validation** as today (`FromSettings`:
  host rules, port range, names, TLS rules, host policy at dial time), so there is still only one
  path to a driver.

### 4.2 Allow-list per driver

Each driver has three lists, kept in code and documented in `docs/requirements/sql-connector.md`:

- **Mapped**: options that become existing fields (`host`, `port`, `dbname`/`database`,
  `user`, `password`, TLS options → `tlsMode`).
- **Allowed**: options that are safe to keep and are stored in a new `jsonData.sqlOptions` map,
  each with a type and bounds, for example:
  - PostgreSQL: `application_name` (≤ 64 chars), `connect_timeout` (1–10 s, capped by the existing
    10 s limit);
  - MySQL: `timeout` (≤ 10 s), `charset` (from a list), `collation` (from a list);
  - SQL Server: `app name`, `connection timeout` (≤ 10 s);
  - ClickHouse: `dial_timeout` (≤ 10 s), `compress` (`lz4`/`zstd`/`none`).
    The runtime applies them explicitly; they never reach the driver as raw text.
- **Refused**: everything else, with a message naming the key and, for known dangerous keys, why
  (`"allowAllFiles" is not allowed: it lets the database read files of the Grafana server`).

Unknown keys are refused, not ignored (CMP-style "no silent drops"), so a user is never surprised
that an option they pasted had no effect.

### 4.3 TLS and other security options stay separate

- TLS options in the string map onto `tlsMode` (`verify-full` | `disable`) — never onto a raw
  option:
  - `sslmode=verify-full`, `encrypt=true` + `TrustServerCertificate=false`, `tls=true`,
    `secure=true` → `verify-full`.
  - `sslmode=require` / `verify-ca` / `prefer` / `allow`, `TrustServerCertificate=true`,
    `tls=skip-verify`, `tls=preferred`, `skip_verify=true` → **refused** with the message that
    Entire only supports verified TLS (there is no encrypt-without-verify mode, SQL-FR-02).
  - `sslmode=disable`, `encrypt=disable`/`false`, `tls=false`, `secure=false` →
    `disable`, **only** when the request also carries the explicit `allowInsecure` confirmation
    the form already asks for; otherwise refused with "confirm 'Disable TLS' to use this".
  - No TLS option → `verify-full` (today's default).
- **Certificates and keys are never read from paths** in the string (`sslrootcert`, `sslcert`,
  `sslkey`, `ssl-ca`, `certificate`): refused, with "paste the PEM into the TLS section". CA,
  client certificate and client key keep their own fields (CA and certificate in
  `secureJsonData` as today, key always in `secureJsonData`).
- **Password**: if present in the string it goes straight to `secureJsonData.password`. If the
  connection already has a stored password and the string carries a different one, the editor
  asks "Replace the stored password?" (default: keep). A string without a password keeps the
  stored one.
- **Read-only cannot be undone**: options that change session settings (`options=`, `-c`,
  `default_transaction_read_only`, ClickHouse `readonly`, MySQL `sql_mode` changes) are refused
  (SQL-NFR-01).
- **Single host only**: host lists, `failoverpartner`, `target_session_attrs`, Unix sockets
  (`host=/…`, `unix(`), named pipes, instance names (`host\instance`) are refused.
- **Auth methods**: only username + password (SQL-FR-02); `Integrated Security`, `Trusted_Connection`,
  `authenticator`, `krbsrvname`, `Authentication=Active…` are refused today and become mappings
  when AUTH-FR-09 adds those auth types.

### 4.4 Where the string goes, and where it doesn't

- **UI:** the config editor posts the string to a datasource resource call
  `POST /resources/sql/parse` (connection editor permission), which returns the parsed fields,
  the redacted string, warnings and errors (with the position of the offending key). The browser
  fills the fields from the response. The string is held only in component state, and the input is
  cleared after a successful parse. The password from the response is written into the
  secure password field and never echoed back.
  - Resource calls need a saved instance; for a new, unsaved connection the editor uses the app
    backend's equivalent endpoint (`/api/plugins/yesoreyeram-entire-app/resources/sql/parse`), which
    has no access to any connection's secrets. (Alternative: a shared TypeScript parser — rejected,
    §9.)
- **Provisioning:** `jsonData.connectionString` (without password) and
  `secureJsonData.connectionString` (with password) are accepted. On first load the backend
  parses it; the effective configuration is the parsed fields. Because the backend can't rewrite
  provisioned settings, the string stays in the provisioned file but the runtime only ever uses
  the parse result; a parse failure is reported by Save & test and every query, like any invalid
  setting today. Fields set explicitly next to the string win, with a warning on conflict.
- **Never:** stored by the UI, logged, returned unredacted, put in frame meta or error messages.
  Errors quote the **key**, never the value.

### 4.5 Copy as connection string

- A read-only, redacted rendering of the current fields in the driver's canonical format, with
  `password=***`, built in the backend (`sqlconn.Format(endpoint, redact=true)`), shown in a
  `ClipboardButton`. Useful for UC-6. It includes `sslmode=verify-full` etc. so it reflects the
  effective security.

### 4.6 Manifest control

A sql manifest may restrict how its connections are entered:

```json
"connection": { "input": "both" }   // "fields" | "string" | "both" (default "both")
```

and may **narrow** (never widen) the allowed options per driver:

```json
"connection": { "allowedOptions": ["application_name"] }
```

Platform teams can require fields only for sensitive databases.

## 5. Security considerations

| #   | Threat                                                                                             | Mitigation                                                                                                 | Req        |
| --- | -------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------- | ---------- |
| T1  | Option smuggling (a DSN adds driver options that weaken TLS, read files, undo read-only).          | Parse into fields; allow-list; refuse unknown keys; drivers configured from `Endpoint` only.               | SQL-FR-16  |
| T2  | TLS downgrade by pasting a console string with `sslmode=require` or `TrustServerCertificate=true`. | Map to `verify-full` or refuse; `disable` needs the explicit confirmation.                                 | SQL-FR-17  |
| T3  | Reading files of the Grafana server via cert/key paths, `passfile`, `service`, `allowAllFiles`.    | Refused; PEM only through the TLS fields.                                                                  | SQL-FR-17  |
| T4  | SSRF / internal reach via host lists, sockets, instance lookups.                                   | Single host only; host policy at dial time (SQL-NFR-06) unchanged.                                         | SQL-FR-16  |
| T5  | Secret leakage: the string carries the password.                                                   | Never stored or logged; parse endpoint redacts; password goes to `secureJsonData`; errors quote keys only. | SQL-FR-15  |
| T6  | Parser bugs (crafted strings, quoting, encoding).                                                  | Small dedicated parsers; fuzz tests (SEC-NFR-05); round-trip property tests (`Format(Parse(x))` stable).   | SQL-NFR-10 |
| T7  | Abuse of the parse endpoint (DoS, probing).                                                        | Input ≤ 4 KiB; requires datasource/app write permission; does no network I/O (parse only, no connect).     | SQL-FR-15  |
| T8  | Unicode/IDN tricks in host names.                                                                  | Same host validation as today; punycode shown in the parsed preview.                                       | SQL-FR-16  |

## 6. UX

- The SQL section of the connection editor gets a segmented control: **Fields** | **Connection
  string** (`RadioButtonGroup`, shown only when the manifest allows both).
- **Connection string** mode: one `TextArea` (monospace, `autoComplete="off"`,
  `spellCheck=false`), placeholder with the driver's format, a **Parse** button (also on blur).
- After parsing, a **preview** lists what was understood, using the existing field components in
  read-only form: Host, Port, Database, User, Password (`configured`), TLS (`Verify full`), and
  "Extra options: application_name=grafana". Errors show inline under the text area with the key
  highlighted (`"sslmode=require" is not supported: Entire verifies certificates. Use verify-full,
or confirm Disable TLS.`).
- **Apply** fills the fields and switches back to **Fields** mode so the user sees exactly what
  will be saved; nothing is saved until **Save & test**.
- TLS stays a separate section (mode, CA, client cert, client key) in both modes.
- **Copy as connection string** (redacted) sits next to the fields in Fields mode.
- Accessibility: labelled inputs, errors linked with `aria-describedby`, keyboard-only flow.

### Sample workflow

1. New connection → manifest `postgres-sample` → SQL section → **Connection string**.
2. Paste `postgres://grafana_ro:pw@db.internal:5432/sales?sslmode=require&application_name=grafana`.
3. Parse → error on `sslmode=require` with the explanation; user changes it to `verify-full`.
4. Parse → preview; Apply → fields filled, password stored as secret, string cleared.
5. Save & test → `Connected: PostgreSQL 16.4 (read-only session)`.

## 7. Observability and audit

- Parse requests log at debug: driver, outcome, count of refused keys, never values.
- Metric `entire_sql_dsn_parse_total{driver,outcome}` (bounded labels).
- No audit change: connection settings changes are audited by Grafana.

## 8. Testing

- Table-driven tests per driver: every accepted format, every mapped option, every refused key
  with its message; TLS mapping table; password handling.
- **Fuzz** each parser (SEC-NFR-05) and a round-trip property: for every accepted input,
  `Parse(Format(Parse(x)))` equals `Parse(x)`.
- Differential tests against the drivers' own parsers on the accepted subset (same host, port,
  database, user), so we never disagree with the driver on what a string means.
- Resource handler tests: size limit, permissions, redaction, no network I/O.
- Jest/RTL: mode switch, preview, error placement, password replace prompt, clearing the input.
- e2e: paste → apply → save & test against the dev PostgreSQL (SQL-FR-09 containers).

## 9. Alternatives considered

1. **Store the DSN and pass it to the driver.** Rejected: T1–T4.
2. **Parse in the browser (TypeScript).** Faster feedback and no resource call for unsaved
   connections, but two parsers to keep identical, and provisioning still needs Go. Rejected as the
   source of truth; a thin client-side hint (detect the format) is fine.
3. **Only document how to split a DSN.** Cheapest, but doesn't solve UC-1..UC-5.
4. **Accept driver options as a free-form key/value table.** Same risks as (1) without the
   convenience.

## 10. Pros and cons

**Pros:** faster, fewer typos, familiar; keeps the single validated path; makes security choices
visible (TLS mapping messages teach users); provisioning-friendly; redacted round trip.

**Cons:** four parsers to maintain against evolving driver formats; refusing common console
options (`sslmode=require`) may surprise users (mitigated by clear messages); a small new resource
endpoint; manifest gains two optional settings.

## 11. Rollout

| Phase | Scope                                                                                     | Requirements              |
| ----- | ----------------------------------------------------------------------------------------- | ------------------------- |
| 1     | Go parsers + allow-lists + TLS mapping + fuzz/differential tests; parse resource endpoint | SQL-FR-15..17, SQL-NFR-10 |
| 2     | Config editor mode, preview, apply, password prompt; redacted copy                        | SQL-FR-18, SQL-FR-19      |
| 3     | Provisioning `connectionString`; manifest `connection.input` / `allowedOptions`           | SQL-FR-20                 |

## 12. Open questions

1. Should `sslmode=require` map to `verify-full` with a warning instead of an error? (Proposal:
   error — silently upgrading could break connections to servers with self-signed certificates,
   and the user should add the CA instead.)
2. Should allowed options be stored at all in v1, or only the mapped fields? (Proposal: store the
   small allow-list; it covers real needs like `application_name`.)
3. Provisioning: keep the string in `secureJsonData` only (it may contain the password), or both?

## 13. Review log

Filled in by the review round.
