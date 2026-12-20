# RFC 0002: SQL connection strings — paste a connection string, keep validated fields and separate secrets

| Field          | Value                                                                                                                                |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| Status         | Draft (revision 4, after review)                                                                                                     |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                    |
| Created        | 2026-12-20                                                                                                                           |
| Area           | sql, auth, security, ui                                                                                                              |
| Requirements   | [sql-connector.md](../requirements/sql-connector.md) `SQL-FR-15`…`SQL-FR-21`, `SQL-NFR-10`, `SQL-NFR-11` (all `Proposed (RFC 0002)`) |
| Related        | RFC 0001 (composite manifests): §4.8                                                                                                 |
| Decision owner | Repository owner                                                                                                                     |

## 1. Summary

SQL connections are configured field by field today: host, port, database, username, password, TLS
mode, CA, client certificate and key (SQL-FR-02). Database consoles and DBAs usually hand over a
**connection string** instead (`postgres://…`, `user:pass@tcp(host)/db`, `Server=…;Database=…`,
`clickhouse://…`).

This RFC proposes an **Import from connection string** action in the connection editor, and a
provisioning key, that parse a connection string **in the backend** with a strict per-driver
catalog of keys and fill the **same validated fields** as today. The password goes to
`secureJsonData`, TLS stays in its own section, and the connection string itself is **never passed to a driver and never logged**. A string imported in the editor is **never stored**; a provisioned string is kept only where the admin put it, in `secureJsonData`, encrypted by Grafana (§4.6). Drivers keep building their configuration from the
validated `Endpoint` in `pkg/sqlconn` only, so every security property of the current design holds.

## 2. Motivation

- **Speed and fewer mistakes:** one paste instead of copying five values into five fields.
- **Familiarity:** cloud consoles (RDS, Azure SQL, Cloud SQL, ClickHouse Cloud, Supabase, Neon) show a
  connection string first.
- **Provisioning:** teams moving from other tools already keep connection strings in their
  configuration.
- **Round trip:** DBAs and support want to see "what does this connection point at" in the format they
  know.

### Why not store the connection string and pass it to the driver?

`pkg/sqlconn` builds driver configuration from validated fields so that a value can't add driver
options. A connection string passed to a driver could:

| Driver     | What a connection string passed through could do                                                                                                                                                                                                                                         |
| ---------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| PostgreSQL | turn TLS off or stop verifying (`sslmode=disable`, `prefer`); add fallback hosts; use a Unix socket on the Grafana server (`host=/var/run/postgresql`); read server files (`passfile`, `service`, `sslrootcert=/path`); undo read-only (`options=-c default_transaction_read_only=off`). |
| MySQL      | read server files (`allowAllFiles`, `LOAD DATA LOCAL INFILE`); allow cleartext or old passwords; skip verification (`tls=skip-verify`); interpolate values on the client (`interpolateParams`); allow several statements (`multiStatements`).                                            |
| SQL Server | trust any certificate (`TrustServerCertificate=true`); turn encryption off; look up instances over UDP; log in as the Grafana service's Windows identity; add a failover host; read certificate files (`certificate=/path`).                                                             |
| ClickHouse | turn TLS off or skip verification (`secure=false`, `skip_verify=true`); switch to HTTP, which follows the Grafana server's proxy variables; change `readonly`.                                                                                                                           |

So a connection string must be **parsed into fields**, never passed through.

### Goals

1. Accept exactly the formats in §4.1 for each supported driver.
2. Parse in the **backend**; fill only validated fields; the password goes to `secureJsonData`.
3. Map TLS options **onto the existing TLS mode**, only ever to the same or stricter security.
4. **Refuse** keys that would change security or behaviour: catalog keys by name, anything else by position; keys that Entire already handles are dropped with a visible warning; nothing is dropped silently.
5. A redacted **Copy as connection string**.
6. The same parser for the editor and provisioning.

### Non-goals

- Passing driver options through, or storing extra options (v1 stores only the SQL-FR-02 fields).
- Multi-host or failover connections, Unix sockets, named pipes, instance names, Windows integrated
  auth, Kerberos, cloud IAM tokens (cloud auth is AUTH-FR-09, later).
- Manifest-level control of the input method (dropped in review as not needed; §13).
- Changing how queries run.

## 3. Use cases

| #    | Who               | Scenario                                                                                                                                                                                                                                       |
| ---- | ----------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| UC-1 | Connection admin  | Pastes `postgres://grafana_ro:s3cret@db.internal:5432/sales?sslmode=require` from the RDS console.                                                                                                                                             |
| UC-2 | Connection admin  | Pastes the Azure portal string `Server=tcp:x.database.windows.net,1433;Initial Catalog=crm;Persist Security Info=False;User ID=ro;Password=…;MultipleActiveResultSets=False;Encrypt=True;TrustServerCertificate=False;Connection Timeout=30;`. |
| UC-3 | Connection admin  | Pastes `ro:pw@tcp(mysql.internal:3306)/shop?tls=true&timeout=5s`.                                                                                                                                                                              |
| UC-4 | Connection admin  | Pastes `clickhouse://ro:pw@ch.internal:9440/analytics?secure=true`.                                                                                                                                                                            |
| UC-5 | Platform engineer | Provisions connections from YAML with `secureJsonData.connectionString`.                                                                                                                                                                       |
| UC-6 | Support / DBA     | Copies a redacted connection string of an existing connection.                                                                                                                                                                                 |
| UC-7 | Connection admin  | Pastes a local dev string with `sslmode=disable`: told to choose Disable in the TLS section instead.                                                                                                                                           |

## 4. Proposal

### 4.1 Formats, parsed by our own parsers

`sqlconn.ParseConnectionString(driver, s string) (Parsed, error)`, one small parser per driver
(`dsn_postgres.go`, `dsn_mysql.go`, `dsn_mssql.go`, `dsn_clickhouse.go`). The drivers' own parsers are
**not** used at runtime: they read environment variables and files and accept options we refuse. They
are used only as a test oracle (§8).

| Driver     | Accepted formats                                                                                                                                                                                                                                                                                                                                                                     |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| PostgreSQL | `postgres://` and `postgresql://` URLs; libpq `key=value` strings with single-quoted values and `\` escapes.                                                                                                                                                                                                                                                                         |
| MySQL      | `user:pass@tcp(host:port)/db?opts` (the go-sql-driver form); `mysql://user:pass@host:port/db?opts` URLs.                                                                                                                                                                                                                                                                             |
| SQL Server | `sqlserver://user:pass@host:port?database=db&…` URLs; ADO.NET `Key=Value;` strings (`Server`, `Data Source`, `Address`, `Addr`, `Network Address`; `tcp:` prefix; `host,port`; values quoted with `"…"` or `'…'`, a doubled quote standing for one; braces are literal characters, as in SqlClient — `{…}` quoting is ODBC's and is not interpreted). The `odbc:` prefix is refused. |
| ClickHouse | `clickhouse://user:pass@host:port/db?opts` (native protocol). `http://` and `https://` are refused.                                                                                                                                                                                                                                                                                  |

Parsing rules for every format:

- URL userinfo and query values are decoded as each driver does: userinfo, paths and PostgreSQL query values are percent-decoded only (`+` is literal, as in pgx); SQL Server and ClickHouse query values are form-decoded (`+` is a space, as `url.Query` in go-mssqldb and clickhouse-go). Invalid escapes are an error, and every decoded value, the password included, must be **valid UTF-8** (`%FF` is refused by position), because the browser can't reproduce other bytes. MySQL's form splits user info at the **last** `@` so passwords may contain `@`.
- IPv6 hosts in brackets (`[::1]`); IDN hosts are refused with "enter the punycode form" (the host
  validator accepts ASCII names only).
- Key matching follows each driver: ADO.NET keys and SQL Server URL query keys are case-insensitive (go-mssqldb lowercases them, so `?Database=sales&Encrypt=True` is valid); libpq keys and PostgreSQL, MySQL and ClickHouse URL query keys are case-sensitive. Keys are **canonicalised** (case, then alias to field) before anything else, and **a field or input option supplied twice is an error**, whatever the spelling: `Server` and `Data Source`, `Database` and `database`, a URL authority and `?host=`, a URL path and `?dbname=`, userinfo and `?password=` or `?user=`, `Encrypt` twice. There is never a "last one wins"; fixtures cover each kind of collision. TLS is the exception to field-level canonicalisation: the TLS keys of a string are distinct **input options** (each at most once), validated one by one against §4.3's value table and then **combined** into one TLS mode, so the Azure pair `Encrypt=True;TrustServerCertificate=False` is valid (one fixture), while a combination containing any refused value (`Encrypt=True;TrustServerCertificate=True`) is refused.
- **Recognised but out of scope:** JDBC (`jdbc:…`), ODBC (`odbc:`, `Driver={…}`), shell commands (`psql …`, `mysql -h …`) and IAM or token forms (`Authentication=Active…`, AWS IAM tokens) are detected and refused with a value-free, actionable message ("JDBC URLs aren't supported; use the `postgres://` form"), never misparsed. Each gets fixtures; supporting one needs its own security review.
- Input is at most 4 KiB.

`Parsed` holds exactly the SQL-FR-02 fields that can come from a string — `Host`, `Port`, `Database`,
`Username`, `TLSMode` — each **optional, recording whether the string supplied it**, with no defaults applied; plus `PasswordSpan *{Start, End, Encoding}` (§4.4) and `Warnings []Warning{Kind, Text}`, where `Kind` is `configuration` or `input` (§8). Parsing validates **only the supplied fields**, with the rules of `FromSettings` (`checkHost`, port range, `checkName`), and translates their errors into **value-free messages** naming the field and position only (`host at character 3 is not a valid host name`): a misparsed string such as `host=db;password=rosebud user=ro` would otherwise quote the password inside the host error. Defaults (the port, from the effective TLS mode) and required-field rules (`checkDatabase`, `checkUsername`) apply to the **merged** settings: in the editor when Save & test runs `FromSettings` on the applied fields, in provisioning after merging explicit fields (§4.6). So a string without a user is accepted, and the user types it in the field.

**Credential fragments never reach a public field.** A mistyped separator can carry the password into a mapped field: libpq `user=ro;password=rosebud dbname=sales` gives the user `ro;password=rosebud`, which `checkName` accepts. So a supplied host, database or user containing `=`, `;`, `&`, a quote, a backslash or whitespace is refused by field and position (`user at character 6 contains a separator; check the quoting`); a real name with such a character is typed in its field instead. Two shapes are refused because they can't be told apart from a mistyped password:

- **Unquoted passwords followed by a public field** (`key=value` forms): an unquoted libpq or ADO.NET password followed, anywhere later in the string, by a host, port, database or user key is refused by position (`password at character 40 must be quoted when host, database or user keys follow it`), since `Password=abc;Database=secret` may be a password `abc;Database=secret` cut in two. A quoted password, or one after every public-field key (as in the Azure portal string, where only TLS and dropped keys follow), is unambiguous.
- **Ambiguous URL delimiters**: in every URL form a raw `@` outside the userinfo, or a database path holding `/`, `@`, `?` or `#`, is refused by position (`postgres://ro:5432/marble42@db.internal/sales` would otherwise give the database `marble42@db.internal/sales`); after percent-decoding, a username containing `:`, `@` or `/` and a database containing `/` or `@` are refused (`ro%3Acanary`). Bracketed IPv6 hosts are unaffected. Fixtures cover both examples.

The guarantee is therefore: no text of a correctly delimited password reaches a public field, and an ambiguously delimited string is refused rather than guessed. **A response with any error carries no fields**, so nothing from a rejected string can be applied. Fixtures cover this case for every format.

### 4.2 Key catalog per driver

Each driver has a catalog in code, rendered into `docs/requirements/sql-connector.md` by a test so the
docs never drift:

- **Mapped:** keys that become fields — host, port, database or dbname, user, password, and TLS keys
  (§4.3).
- **Mapped ADO.NET aliases** (case-insensitive): host `Server`, `Data Source`, `Address`, `Addr`, `Network Address`; database `Database`, `Initial Catalog`; user `User ID`, `UID`, `User`; password `Password`, `PWD`.
- **Dropped with a warning:** keys Entire already handles or overrides, so they would have no effect:
  `application_name` / `app name` (Entire sets its own, which DBAs use to find Grafana sessions),
  `connect_timeout` / `timeout` / `dial_timeout` / `connection timeout` / `connect timeout` (capped at 10 s by Entire),
  MySQL `charset` `utf8mb4` or `utf8`, `parseTime`, `loc=UTC`, ClickHouse `compress`, and the ADO.NET no-ops of portal strings when **false**: `Persist Security Info=False` (Entire never returns the password), `MultipleActiveResultSets=False`. Their `True` values are refused. The preview shows
  "Ignored: application_name (Entire sets its own)".
- **Refused:** every other key. A key in the catalog's refused list is named, with the reason for known dangerous keys
  (`allowAllFiles is not allowed: it lets the database read files of the Grafana server`). Other
  charsets are refused (multi-byte charsets reopen escaping attacks).

Anything that isn't a catalog key is refused by position only (`unknown key at character 42`), so a wrongly quoted password (`Password=ab;cd;`,
`password=a b`) never appears in a message.

### 4.3 TLS stays its own section and can only get stricter

| In the connection string                                                                                                                                    | Result                                                                                                                                                                                                                                                                                                                                                    |
| ----------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| No TLS key                                                                                                                                                  | `verify-full` (today's default), with a warning for **every driver**, since none of them defaults to verified TLS (pgx `prefer`, go-mssqldb encrypts only the login, no TLS for MySQL and ClickHouse): "TLS is on and verified; for a self-signed server add its CA, for a server without TLS choose Disable in the TLS section". One fixture per driver. |
| `sslmode=verify-full`; `encrypt=true` with `TrustServerCertificate=false` or absent; MySQL `tls=true`, `ssl-mode=VERIFY_IDENTITY`; ClickHouse `secure=true` | `verify-full`                                                                                                                                                                                                                                                                                                                                             |
| `sslmode=require`, `verify-ca`, `prefer`, `allow`; MySQL `tls=preferred`, `ssl-mode=REQUIRED`, `VERIFY_CA`, `PREFERRED`                                     | `verify-full` with a warning: "Entire verifies the certificate and host name. For a self-signed server, add its CA in the TLS section." Stricter, never weaker.                                                                                                                                                                                           |
| SQL Server `encrypt=strict` (TDS 8)                                                                                                                         | **Refused** until a strict mode exists in the TLS fields and the driver configuration: today's `verify-full` uses `EncryptionRequired` (`pkg/sqlrun/mssql.go`), which would silently lose the TDS 8 guarantee. "Strict (TDS 8) encryption isn't supported yet; remove it to connect with verified TLS."                                                   |
| `TrustServerCertificate=true`; MySQL `tls=skip-verify`; ClickHouse `skip_verify=true`                                                                       | **Refused**: "Entire only connects with a verified certificate. Remove this and add the server's CA in the TLS section."                                                                                                                                                                                                                                  |
| `sslmode=disable`; `encrypt=false` or `disable`; MySQL `tls=false`, `ssl-mode=DISABLED`; ClickHouse `secure=false`                                          | **Refused**: "To connect without TLS, choose Disable in the TLS section." A connection string never turns TLS off.                                                                                                                                                                                                                                        |
| Certificate or key paths (`sslrootcert`, `sslcert`, `sslkey`, `ssl-ca`, `certificate`, `servercertificate`)                                                 | **Refused**: "paste the PEM into the TLS section" (paths would read files of the Grafana server).                                                                                                                                                                                                                                                         |
| `hostnameincertificate` (a verification host-name override)                                                                                                 | **Refused**: "Entire verifies the certificate against the host you enter; connect by that name instead."                                                                                                                                                                                                                                                  |

**TLS key values.** Each TLS key accepts only the values below (matching each driver's parsing: libpq and pgx values exactly, SQL Server values case-insensitively, MySQL and ClickHouse booleans as `strconv.ParseBool` and go-sql-driver's `readBool`); **any other value is refused by key and position**, never treated as absent and never mapped to verified TLS by default:

| Key                                    | Same or stricter (→ `verify-full`)                                      | Refused                                                                                         |
| -------------------------------------- | ----------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| PostgreSQL `sslmode`                   | `verify-full`; with a warning `verify-ca`, `require`, `prefer`, `allow` | `disable`; anything else                                                                        |
| MySQL `tls`                            | `true`, `1`, `TRUE`, `True`; with a warning `preferred`                 | `false`, `0` and other false spellings, `skip-verify`, a named TLS configuration, anything else |
| MySQL `ssl-mode`                       | `VERIFY_IDENTITY`; with a warning `REQUIRED`, `VERIFY_CA`, `PREFERRED`  | `DISABLED`; anything else                                                                       |
| SQL Server `encrypt` (URL and ADO.NET) | `true`, `yes`, `1`, `mandatory`                                         | `false`, `no`, `0`, `optional`, `disable`, `strict`; anything else                              |
| SQL Server `TrustServerCertificate`    | false spellings (`false`, `no`, `0`) as a no-op                         | true spellings; anything else                                                                   |
| ClickHouse `secure`                    | true spellings (`true`, `1`, `t`, `T`, `TRUE`, `True`)                  | false spellings; anything else                                                                  |
| ClickHouse `skip_verify`               | false spellings as a no-op                                              | true spellings; anything else                                                                   |

Alias fixtures cover `encrypt=No`, `encrypt=yes`, `tls=0`, `tls=custom`, `secure=1` and `TrustServerCertificate=no`.

ClickHouse on port 9440 without `secure` is `verify-full`. A ClickHouse string without a port gets the port for its TLS mode (9440 verified, 9000 disabled), which needs **SQL-FR-14 as a phase-1 prerequisite**; an explicit port 9000 with verified TLS gets a warning ("9000 is usually ClickHouse's plaintext port"). CA, client
certificate and client key keep their own fields in `secureJsonData`, as today.

Other security rules:

- **Read-only can't be undone:** `options`, `-c`, `default_transaction_read_only`, ClickHouse
  `readonly`, MySQL `sql_mode` and any session setting are refused (SQL-NFR-01).
- **One host only:** host lists, `failoverpartner`, `target_session_attrs`, sockets (`host=/…`,
  `unix(`), named pipes and instance names (`host\instance`) are refused.
- **Username and password only:** `Integrated Security`, `Trusted_Connection`, `authenticator`,
  `krbsrvname`, `Authentication=Active…` are refused; they become mappings when AUTH-FR-09 adds those
  auth types.

### 4.4 The parse resource and the password

- Endpoint: the datasource resource `POST sql/parse`, with body `{driver, connectionString}`. The **driver comes from the request** and is checked against the four supported values (the editor sends the manifest's driver); wrong-driver messages are worded against it. The router (`pkg/router`) **serves this route before it creates or looks up the datasource instance**. Grafana still sends the datasource's settings, decrypted secrets included, in the plugin context of every resource call, as it does for any plugin; the guarantee is that the parse path **reads nothing from the plugin context but the user and org role, and creates no instance** (so no pool, no settings parsing, no logging of settings). A test drives the full router path with an instance factory that fails the test if called and a plugin context whose settings and secrets are canaries, which must not appear in the response, logs or metrics. The connection editor only exists once Grafana has created the datasource, so no app endpoint is needed.
- **It is safe for anyone who can call it.** Grafana authorises datasource resource calls by query
  access, and the plugin sees only the org role, so it can't enforce "connection editors only". The
  handler therefore: reads no connection settings or secrets; does no network I/O and no DNS (no
  host-policy oracle); accepts ≤ 4 KiB; requires a signed-in user with org role Editor or Admin and **fails closed** when the request carries no user (a best-effort gate, like REG-NFR-04; it grants nothing else, custom RBAC follows REG-NFR-06); and is rate-limited per user to 10 per minute **per backend replica**, with bounded state (at most 10 000 tracked users, least recently used evicted; at most 4 parses in flight per replica). Metric labels are validated against fixed enums before use.
- **Responses** are JSON and value-free: `200` with `{fields, warnings, passwordSpan}` when the string parses; `422` with `{errors}` (no fields, §4.1) for syntax, refused keys, refused TLS and invalid fields; `400` for a malformed body or an unsupported driver; `403` without a user or with role Viewer; `413` above 4 KiB; `429` with `Retry-After` when rate-limited. Checks run in that order of cost: role, size, rate limit, parse.
- **The password never comes back.** The response carries the parsed fields, warnings, errors and
  `passwordSpan {start, end, encoding}`: where the **raw, still-encoded** password text sits in the
  string the browser sent. `start` and `end` are UTF-16 code-unit offsets (JavaScript string indices,
  end exclusive) and `encoding` says how to decode the cut text into the credential:
  - `percent` (URL userinfo of every URL form, and PostgreSQL query values): percent-decoding only
    (`p%40ss` → `p@ss`, `p+ss` → `p+ss`); invalid escapes and non-UTF-8 results are parse errors, so the browser never sees them;
  - `form` (SQL Server and ClickHouse `?password=`): as `percent`, but `+` is a space (`p+ss` → `p ss`, `p%2Bss` → `p+ss`);
  - `libpq` (`key=value`): strip the surrounding single quotes if present, then remove a backslash before **any** following character, as pgx's `unescapeKeywordValue` does (`a\ b` → `a b`, `\'` → `'`, `\\` → `\`, `\x` → `x`); shared fixtures cover escaped spaces and ordinary characters;
  - `ado` (ADO.NET): if the value is quoted with `"…"` or `'…'`, strip the quotes and turn doubled quotes into one; otherwise take it as it is. Braces are literal, so `Password={secret};` imports `{secret}`;
  - `none` (go-sql-driver form, whose password is taken literally up to the last `@`).

  The browser cuts the span from its own copy, decodes it with the small decoder for that encoding
  (`src/shared/connstr.ts`), **stages** the result privately until Apply (§6; never written to the Password field before Apply and the replacement consent) and clears the text. The Go
  parser and the TypeScript decoder share the fixture file (§8), so a case such as
  `postgres://ro:p%40ss@db.internal/sales` must yield `p@ss` on both sides. The
  password crosses the wire once, in the request, which is never logged (router and handler tests
  assert it).

- Every message the handler returns or logs is redacted with the parsed password.

### 4.5 Copy as connection string

Built **in the browser** from the connection's effective, non-secret fields (host, port, database, user, TLS mode) in the driver's canonical format with `password=***` when a password is configured: stored (`secureJsonFields.password`, unless the user has pressed Reset in this session), pending (a value typed or applied into `secureJsonData.password` and not yet saved), or `passwordConfigured` from `sql/effective`; and **no password component** when none is, so a passwordless connection pastes back cleanly; and, for verified TLS, its keys (for example `sslmode=verify-full`). For a connection with TLS disabled, Copy **omits** TLS keys and says "TLS is disabled for this connection; choose Disable in the TLS section after importing", because importing a disabling key is refused (§4.3). For connections provisioned from a connection string, the effective fields come from `GET sql/effective` (§4.6), never from `jsonData`, which may be empty or stale; for users that route refuses, Copy is disabled with "Only org admins can view this provisioned connection". `ClipboardButton` needs a synchronous `getText`, which this allows. Copy round-trips only for connections whose fields are in the **importable subset** (§4.1: no separators, quotes, whitespace, `@` or `/` in names); for a valid connection outside it (a database `Sales Reporting`), Copy still copies, for reference, and says "This connection string can't be imported back: the database name contains a space", so it never promises a paste-back that Import refuses. Tests cover Copy before Save with a pending password, after Reset, and with a name outside the importable subset.
Read-only users can copy too. Importing a string whose password is exactly `***` keeps the stored password (subject to the retarget confirmation of §6), so a copied string can be pasted back safely; when no password is stored, `***` is refused ("enter the real password in the Password field"). A real password that is literally `***` is entered in the Password field, never through import.

### 4.6 Provisioning

- Only `secureJsonData.connectionString` is accepted (it may hold a password); Grafana keeps it encrypted, as it keeps every provisioned secret. A `jsonData.connectionString` is **refused**: the connection fails Save & test and every query with "connectionString must be in secureJsonData", naming the key only. Refusing **detects** the mistake but can't undo it: Grafana has already stored `jsonData`, readable by anyone with `datasources:read`. So the message also says to **remove the key from the provisioning file and rotate the database password**, the docs show the secure form first, and the provisioning sample includes a test that fails on a `jsonData.connectionString`.
- **Explicit fields vs the string:** a field the string **sets** and an explicit field with a different value is an error. A field the string **omits** may be set explicitly; in particular a string without a TLS key plus an explicit `tlsMode: disable` disables TLS, which is the provisioning equivalent of choosing Disable in the TLS section.
- **Credentials stay with their target.** When a string-provisioned connection has **any credential in effect** — a password in the string, a separate `secureJsonData.password`, or a client certificate and key — its host, port and user come from the string only: the string must contain a host and a user, an explicit `host`, `port` or `user` is an error ("a connection string with credentials sets host, port and user itself; remove the explicit port"), and a port the string omits is the driver's default for the effective TLS mode (SQL-FR-14), never an explicit value. So neither a provisioning file nor a later settings edit through the API can point any provisioned credential at another server or user. Fixtures cover a password in the string, a passwordless string with a separate password, a client certificate, and `postgres://ro:pw@db.internal/sales` (valid, default port).
- **String-provisioned settings are read-only in the editor** (the SQL section, Import and Reset of the password are disabled) until the provisioning file changes, even with `editable: true`: clearing the Password field could not remove a password embedded in the string, and the next load would restore it. There is no detach operation in v1.
- `GET sql/effective` returns the effective non-secret fields (host, port, database, user, TLS mode) and `passwordConfigured` (whether the merged settings hold a password, never the password) of a connection provisioned from a string, for the editor's preview and Copy. It reads the connection's settings, so it is **not** the stateless parse route, and it is **authorised separately**: the plugin can't check `datasources:read`, so it requires org role **Admin** (the role that edits datasource settings by default) and fails closed without a user; custom RBAC follows REG-NFR-06. Query-only callers get `403`, tested.
- **When it is parsed:** an instance knows only the manifest name; the driver is resolved on first use (`Datasource.sqlDB`, `pkg/plugin/sql.go`). So the string is parsed **after manifest resolution**, where `FromSettings` runs today, and **reparsed when the resolved driver changes** (a published manifest), as the pool is reopened then; the effective configuration is the parse result merged with explicit fields as above. **Parsing validates only the fields the string supplies; defaults and required-field rules (`checkDatabase`, `checkUsername`) run on the merged settings**, so `postgres://db.internal/sales` plus an explicit `username: ro` is valid. Provisioning tests cover first use and a published driver change.
- **Redaction:** the whole string joins the connection's redaction set (`secrets()`) when the instance loads, and the decoded password as soon as it is parsed, **before** any parse or configuration error can be returned or logged, per service in composite connections. Redaction must cover credentials of every length: the short-secret fix (AUTH-NFR-06, #63) is a phase-1 prerequisite (§11), with 1- and 2-byte password fixtures.
- Warnings are derived from the **effective** settings, not from the string alone: the "no TLS key" warning of §4.3 is not given when an explicit `tlsMode` sets the mode (an explicit `disable` gets the TLS section's usual disabled-TLS notice instead). Warnings are reported once per resolved configuration (driver and settings): in a "Connection string parsed" log line at warn level, keys only, and in the Save & test message, never per query. Parse failures are `downstream` errors.

### 4.7 Editor experience (summary; details in §6)

An **Import from connection string** action at the top of the SQL section, not a second mode: the
fields stay the single source of truth.

### 4.8 Composite connections (RFC 0001)

In a composite connection, Import lives inside each sql service's section and fills
`jsonData.services.<key>.*`, with the password in `secureJsonData["services.<key>.password"]`.
Provisioning uses `secureJsonData["services.<key>.connectionString"]`. **Every rule of §4.6 applies per service**: a plain `jsonData.services.<key>.connectionString` is refused with the same remove-and-rotate guidance, explicit `jsonData.services.<key>.*` fields conflict or bind exactly as top-level fields do, string-provisioned services are read-only in their own section, and redaction is per service. `GET sql/effective` returns its results **keyed by service** (`{services: {<key>: {fields, passwordConfigured}}}`; a single-service connection uses the key `default`), so each section's preview and Copy use that service's fields.

## 5. Security considerations

| #   | Threat                                                                                                                             | Mitigation                                                                                                                                                                                                                                                 | Req                   |
| --- | ---------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- |
| T1  | **Option smuggling**: a string adds driver options that weaken TLS, read files or undo read-only.                                  | Parsed into fields; per-driver catalog; refused keys named; drivers configured from `Endpoint` only.                                                                                                                                                       | SQL-FR-16             |
| T2  | **TLS downgrade** from a console string.                                                                                           | Mapping only to the same or stricter mode; skip-verify refused; disable only through the TLS section.                                                                                                                                                      | SQL-FR-17             |
| T3  | **Server file reads** through certificate paths, `passfile`, `service`, `allowAllFiles`.                                           | Refused; PEM only through the TLS fields.                                                                                                                                                                                                                  | SQL-FR-17             |
| T4  | **Internal reach** through host lists, sockets, instance lookups.                                                                  | One host only; host policy at dial time (SQL-NFR-06) unchanged.                                                                                                                                                                                            | SQL-FR-16             |
| T5  | **Password leakage**: in the response, in logs, in errors that quote misparsed text.                                               | `passwordSpan` instead of the password; request never logged; errors name catalog keys or positions only; credential fragments in public fields refused; error responses carry no fields; every non-empty credential redacted (AUTH-NFR-06); canary tests. | SQL-FR-15, SQL-NFR-11 |
| T6  | **Parser bugs** with crafted input, quoting, encoding.                                                                             | Small dedicated parsers; fuzzing; round-trip and differential tests (SQL-NFR-10).                                                                                                                                                                          | SQL-NFR-10            |
| T7  | **Endpoint abuse**: probing or load.                                                                                               | No settings, secrets, DNS or network I/O; ≤ 4 KiB; role gate; per-user rate limit.                                                                                                                                                                         | SQL-FR-21             |
| T8  | **IDN tricks** in host names.                                                                                                      | IDN refused; enter punycode; same host validation as today.                                                                                                                                                                                                | SQL-FR-16             |
| T9  | **Provisioned secrets in plain `jsonData`** (already stored by Grafana when Entire sees them).                                     | Detected and refused, with remove-and-rotate guidance; secure key only; provisioning sample test; parsed password redacted.                                                                                                                                | SQL-FR-20             |
| T10 | **A copied, redacted string pasted back sets the password to `***`**.                                                              | `***` means "keep the stored password".                                                                                                                                                                                                                    | SQL-FR-19             |
| T11 | **Shoulder surfing**: a pasted password visible on screen, in a screen share or a screenshot.                                      | Input masked by default; password staged privately, never shown (§6).                                                                                                                                                                                      | SQL-FR-18             |
| T12 | **Credentials follow a new target**: a stored, pending or provisioned password or client certificate sent to another host or user. | Confirmation (default: clear) for every carried-over credential in the editor (§6); a string-provisioned connection with any credential takes host, port and user from the string only; string-provisioned settings read-only (§4.6).                      | SQL-FR-18, SQL-FR-20  |
| T13 | **Disclosure through `sql/effective`** of a provisioned connection's host, database and user to query-only callers.                | Org role Admin required, fails closed; no secrets, only `passwordConfigured`; denial tests.                                                                                                                                                                | SQL-FR-20             |

## 6. UX

- The SQL section gets a secondary button **Import from connection string** at its top. It opens a `ControlledCollapse` with a full-width monospace input (label "Connection string", `spellCheck={false}`, `autoComplete="off"`), **masked by default** like a password, with a Show/Hide toggle for deliberate editing that also works after a parse error; a per-driver placeholder example, a format hint
  ("Looks like an ADO.NET string"), the description "You can leave the password out and type it in the
  Password field", and a **Parse** button (parsing also runs on paste).
- **On error** the text stays so the user can fix it. Errors are listed in an `Alert` under the text
  area, linked with `aria-describedby`, each key in `<code>`. TLS refusals offer an inline action:
  "Remove and verify instead". A string of another driver gets a specific message ("This looks like a
  MySQL connection string; this connection uses PostgreSQL").
- **Responses are bound to their input.** Each parse request carries a request id, and the editor keeps an immutable snapshot of the input, the driver and the service key it sent. A response is applied only if it matches the latest request for the same snapshot, driver and service; superseded responses are discarded, and any staged password is cleared when the input is edited, the panel is cancelled or another service's section is opened. Tests cover out-of-order responses and multi-service connections.
- **On success** the decoded password is **staged privately** in component state (never in the Password field yet) and the input is cleared immediately.
- **Credentials don't follow a new target silently.** Whenever the import changes the target (host or
  port) or the user, **every credential that would be in effect after Apply and that this string did not supply** needs explicit
  confirmation: persisted ones (`secureJsonFields`), pending unsaved ones (`secureJsonData` typed before the import), the stored password kept by `***` or by unchecking "Replace the stored password", and the client
  certificate and key, which `verifyFullConfig` (`pkg/sqlconn/tls.go`) offers to whatever server the
  connection dials. Apply asks, per credential, "Use the stored client certificate for db2.internal?" or "Use the stored password for db2.internal?". The default is no, which clears
  them (pending values discarded, persisted ones reset) so they must be entered again. Tests cover a changed host with a new password and a stored client
  certificate, `***`, a declined replacement and a pending unsaved password. A **preview** shows what was understood using read-only `Field`s: Host, Port, Database,
  User, Password ("from connection string"), TLS ("Verify full"), and any warnings ("Ignored:
  application_name"). When a password is configured (stored or pending) and the connection string supplies one other than `***`, a `Checkbox` "Replace the stored password" is shown, checked; unchecking it discards the pasted password on Apply. The editor never compares the two: it can't read the stored password, only `secureJsonFields.password`. A string without a password, or with `***`, keeps the stored one.
- **Apply** sets all five importable fields, so nothing of the previous target survives silently: each supplied value; for an omitted TLS key, **Verify full** (as the preview shows; a previous Disable is never kept — choose Disable again after Apply if the server has no TLS); for an omitted port, database or user, an **empty** field (the port then takes the driver's default for the TLS mode, shown as the placeholder and in the preview as "Port: default (5432)"). Apply writes the staged password into the secure Password field only when **no password is configured — neither stored nor pending —** or "Replace the stored password" is checked; writes the staged password into the secure Password field; then it closes the panel. **Cancel** (or closing the panel) discards the staged password. Nothing is saved before **Save & test**.
- **Copy as connection string** (`ClipboardButton`) sits under the fields.
- Read-only viewers don't see Import. A connection provisioned from a string shows an info `Alert`: "Provisioned from a
  connection string; change the provisioning file to edit it", the effective values from `sql/effective` (for admins), any conflicts, and a read-only SQL section (§4.6).
- Fits 1280 px; keyboard-only flow; axe clean (UI-NFR-03).

### Sample workflow

1. New connection → manifest `postgres-sample` → SQL section → **Import from connection string**.
2. Paste `postgres://grafana_ro:pw@db.internal:5432/sales?sslmode=require&application_name=x`.
3. Preview: Host `db.internal`, Port 5432, Database `sales`, User `grafana_ro`, Password from the
   connection string, TLS Verify full; warnings: "sslmode=require: Entire verifies the certificate…",
   "Ignored: application_name (Entire sets its own)".
4. Apply → Save & test → "Connected: PostgreSQL 16.4".

## 7. Observability

- `entire_sql_connection_string_parse_total{driver,outcome}` with `outcome` a closed enum, one value per response class of §4.4: `ok`,
  `syntax`, `refused_key`, `tls_refused`, `invalid_field`, `bad_request`, `unsupported_driver`, `forbidden`, `too_large`, `rate_limited`; `driver` is one of the four supported drivers or `other`, normalised before use; and
  `entire_sql_connection_string_refused_total{driver,key}` where `key` comes from a fixed list of
  security-relevant keys, anything else counted as `other`.
- Parse requests log at debug (driver, outcome, refused key count); refusals for security reasons log
  at info with the user's login and key names only. Never values.

## 8. Testing and documentation

- **Fixtures:** `pkg/sqlconn/testdata/connstr/<driver>.json` with cases
  `{input, want | error (exact), warnings, password}`, where `password` is the decoded credential, used by the table tests, the handler tests and the fuzz
  seed corpus. Each format of §4.1, each catalog key, each kind of duplicate and each TLS row of §4.3 has a case, plus an Azure portal string, credential fragments in public fields, `%FF` (refused) and password-decoding cases for every encoding (for example `Password={secret};` → `{secret}`, `Password="a""b";` → `a"b`, `p%40ss` → `p@ss`, `+` and `%2B` in userinfo and in a SQL Server query).
- **Round trip:** an internal, unredacted `format(fields, password)` (the password cut from the input at `passwordSpan` and decoded per its `encoding`) satisfies: parsing its output gives the same normalised fields and decoded password as parsing `x`, and only the **configuration warnings** of the original (warnings about the retained fields, such as verified TLS on port 9000, which `format` preserves); **input warnings** (an upgraded `sslmode`, an ignored key), which describe text `format` doesn't reproduce, must not reappear. Every warning is tagged as one kind or the other, and the fixtures check both kinds per input (spans are compared by the text they point at, not their positions), and `format` is idempotent. The redacted user-facing format is tested for
  `password=***`.
- **Differential tests** against the drivers' parsers, as an oracle only, on the subset both accept
  (host, port, database, user must agree):
  - pgx `pgconn.ParseConfig`: reads `PG*` variables, the password and service files, certificate files,
    and defaults to a Unix socket and the OS user. The test unsets every `PG*`, points `PGPASSFILE` and
    `PGSERVICEFILE` at missing temp paths, sets `HOME` to a temp dir (`t.Setenv`, not parallel), uses no
    certificate keys, and compares after pgx's documented defaults.
  - go-sql-driver `mysql.ParseDSN`: pure, but only the `user:pass@tcp()` form.
  - go-mssqldb `msdsn.Parse`: reads certificate files and `MSSQL_USE_EPA`; certificate keys excluded,
    `odbc:` refused by ours.
  - clickhouse-go `clickhouse.ParseDSN`: pure; only `clickhouse://`.
- **Fuzz** each parser (`FuzzParsePostgres`, `FuzzParseMySQL`, `FuzzParseMSSQL`, `FuzzParseClickHouse`,
  in `mise run test:fuzz`): never panics; with a random canary password (distinct from every public field value and from the fixed message texts), no error, warning, log line or metric contains the **whole canary, at every length from 1 byte** (short canaries are drawn from characters absent from the fixed texts), or a substring of it longer than 3 characters (mapped fields are excluded, as host, user and database may legitimately share text with it).
- **Handler:** each response status and outcome of §4.4 and §7, size limit, role gate, rate limit, redaction, and **no I/O**: a dialer and resolver that
  fail the test if called. A canary password is absent from logs, errors, metrics output and the
  response.
- **Provisioning:** `jsonData.connectionString` refused; conflicts are errors; a password-bearing string with an explicit host, port or user is an error; the string is parsed on first use and reparsed after a driver change; the parsed password, 1 and 2 bytes included, is redacted from errors; `sql/effective` refuses non-admins and requests without a user.
- **Jest/RTL:** import panel, parse on paste, error list, clearing after success, replace-password
  checkbox, retarget confirmations, copy text with and without a password, read-only and string-provisioned (read-only) states.
- **e2e:** paste a string without a TLS key → the TLS warning shows → apply → choose **Disable** in the TLS section (the dev PostgreSQL has no TLS; this is UC-7) → Save & test succeeds; pasting `sslmode=disable` shows its refusal and the "choose Disable" guidance; a refused key shows its error
  (`getByRole('textbox', { name: 'Connection string' })`).
- **Docs:** a per-driver table of mapped, ignored and refused keys generated from the catalog; a
  provisioning example; troubleshooting for `sslmode=require`, `TrustServerCertificate` and self-signed
  servers.
- **ADR** (on acceptance): "driver configuration only from validated fields, never from a connection
  string" — today a code comment only.

## 9. Alternatives considered

1. **Store the connection string and pass it to the driver.** Rejected: T1–T4.
2. **Parse in the browser (TypeScript) with shared fixtures.** Instant feedback and no resource call,
   but two parsers to keep identical and provisioning still needs Go. Rejected as the source of truth; a
   client-side format hint is fine.
3. **Only document how to split a connection string.** Doesn't solve UC-1 to UC-5.
4. **A free-form driver options table.** Same risks as (1).
5. **Allow a small set of extra options (`jsonData.sqlOptions`).** Considered in revision 1; dropped,
   because every candidate is already set or capped by Entire.

## 10. Pros and cons

**Pros:** faster, fewer typos, familiar; keeps the single validated path to the drivers; makes security
choices visible (the TLS messages teach users); provisioning-friendly; safe redacted round trip.

**Cons:** four parsers to keep current with driver formats; stricter TLS mapping may surprise users of
self-signed servers (clear messages, CA field); a small new endpoint; provisioning gains one key.

## 11. Rollout and definition of done

| Phase | Scope                                                                                                                                                                         | Requirements                              |
| ----- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------- |
| 1     | (SQL-FR-14 and AUTH-NFR-06, #63, first) Parsers, key catalogs, TLS mapping, fixtures, fuzz, round-trip and differential tests; parse resource served before instance creation | SQL-FR-15, -16, -17, -21, SQL-NFR-10, -11 |
| 2     | Import panel, preview, apply, replace-password checkbox; Copy as connection string                                                                                            | SQL-FR-18, SQL-FR-19                      |
| 3     | Provisioning with `secureJsonData.connectionString`; `sql/effective`; Copy and the read-only section for string-provisioned connections                                       | SQL-FR-19 (provisioned), SQL-FR-20        |

**Definition of done for every phase:** requirement rows `Done`; fixtures and fuzz targets in CI;
differential suite green; new code ≥ 80 % covered; Jest and e2e for UI phases; generated key table and
troubleshooting docs; CHANGELOG; screenshots refreshed for UI changes.

## 12. Decisions on the open questions

The questions were put to the owner, Codex and Copilot on PR #62; Copilot answered, and the owner asked
for decisions without waiting, taking the stricter option on security.

1. **Configurable rate limit?** No: a fixed 10 per minute per user, per backend replica, with bounded
   state (§4.4). Revisit only with evidence of legitimate throttling.
2. **Import on the Test tab?** No: it would blur registry editing with connection credentials.
3. **`prefer`, `allow`, MySQL `PREFERRED`:** accepted only as an explicit **upgrade** to verified TLS,
   with a prominent warning and no plaintext fallback (§4.3). Modes whose guarantee can't be represented,
   such as SQL Server `strict`, are refused.
4. **More formats?** JDBC, ODBC, shell-command and IAM-token forms are recognised and refused with
   actionable messages (§4.1); each needs its own security review before support.

Taken in revision 3 on the stricter side, **for the owner to confirm or relax**:

5. **Who may call `sql/effective`?** Org role Admin only, because the plugin can't check
   `datasources:read`; Editors with datasource access through custom roles wait for REG-NFR-06's authz
   check (§4.6).
6. **Editing a string-provisioned connection:** read-only until reprovisioned, with no detach operation
   in v1 (§4.6).
7. **Short secrets:** AUTH-NFR-06 (#63) blocks phase 1 instead of being tracked separately.

## 13. Review log

Revision 1 was reviewed by the specialist personas in `.github/agents/`. All verdicts were **approve
with changes**; the system-design review had one blocker. Revision 2 resolves every finding; revision 3
answers Copilot's reviews of 0c286e6 and 3213a91 (rows 47–65); revision 4 answers Copilot's review of 7038343 (rows 66–77).

| #   | Reviewer                     | Finding                                                                                                                                          | Resolution                                                                                                                                           |
| --- | ---------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | System design (blocker)      | The "allowInsecure confirmation" the RFC relied on doesn't exist                                                                                 | A connection string never disables TLS; Disable only in the TLS section (§4.3)                                                                       |
| 2   | Security, System design      | "Connection editor permission" can't be enforced on resource calls                                                                               | Endpoint designed to be safe for any caller: stateless, no I/O, size, role gate, rate limit (§4.4, SQL-FR-21)                                        |
| 3   | System design, UX            | The app endpoint for unsaved connections is unnecessary                                                                                          | Datasource resource only (§4.4)                                                                                                                      |
| 4   | Security                     | Returning the password; error messages leak misparsed password fragments                                                                         | `passwordSpan`; errors name catalog keys or positions only; redaction; fuzz property (§4.2, §4.4, SQL-NFR-11)                                        |
| 5   | Security, System design      | Provisioning `jsonData.connectionString` stores secrets in plain text; conflicts fail open                                                       | Secure key only; plain key refused; conflicts are errors; parsed password redacted (§4.6)                                                            |
| 6   | System design, Observability | `sqlOptions` adds surface; `application_name` already set by Entire                                                                              | No options stored; known keys dropped with a warning; others refused (§4.2)                                                                          |
| 7   | System design                | `sslmode=require` is the most common console default; refusing it fails the common paste                                                         | Mapped to `verify-full` with a warning: stricter, never weaker (§4.3)                                                                                |
| 8   | UX                           | Fields / string toggle implies a stored mode                                                                                                     | Import action; fields are the single source of truth (§6)                                                                                            |
| 9   | UX, Testing                  | When to clear the text; password visible in a text area                                                                                          | Keep text on error; move password and clear on success (§6)                                                                                          |
| 10  | UX                           | Errors should be actionable; wrong-driver strings                                                                                                | Error list with inline TLS action; driver detection message (§6)                                                                                     |
| 11  | Security, UX                 | Copy can be built in the browser; pasting `***` back                                                                                             | Browser-built copy; `***` keeps the stored password (§4.5)                                                                                           |
| 12  | System design, UX            | Manifest `connection.input` / `allowedOptions` are YAGNI                                                                                         | Dropped (§2 non-goals)                                                                                                                               |
| 13  | Testing                      | Differential tests need named functions and isolation                                                                                            | §8 per driver: functions, environment isolation, accepted subsets                                                                                    |
| 14  | Testing                      | Round-trip properties contradicted each other                                                                                                    | Unredacted internal `format`, idempotence (§8)                                                                                                       |
| 15  | Testing                      | Fixtures, TLS gaps (`VERIFY_IDENTITY`, `REQUIRED`, `encrypt=strict`, 9440), parser edge cases                                                    | Fixture files; §4.3 table; §4.1 parsing rules                                                                                                        |
| 16  | Security                     | `FromSettings` can't run at parse time                                                                                                           | Parse checks host, port and names only; full validation on Save & test (§4.1)                                                                        |
| 17  | Security                     | Charset and name rules                                                                                                                           | Only `utf8mb4`/`utf8` (dropped with a warning), others refused (§4.2)                                                                                |
| 18  | Observability                | Metric outcome enum; refused-key visibility; canary tests; warnings once per instance                                                            | §7, §8, §4.6                                                                                                                                         |
| 19  | Security, System design      | Consistency with RFC 0001                                                                                                                        | §4.8                                                                                                                                                 |
| 20  | System design                | Record the "validated fields only" decision                                                                                                      | ADR on acceptance (§8)                                                                                                                               |
| 21  | Codex (PR #62)               | ADO.NET quotes values with `"` or `'`; braces are ODBC's, so stripping them would import the wrong password                                      | Braces literal in the parser and decoder; quoting rules in §4.1 and §4.4; shared fixture `Password={secret};` → `{secret}`                           |
| 22  | Copilot                      | "Never stored" contradicts encrypted provisioning                                                                                                | Guarantee scoped: editor imports never stored; provisioned strings stay encrypted in `secureJsonData` (§1, §4.6, SQL-FR-15)                          |
| 23  | Copilot                      | Host and name validation errors could quote a misparsed password                                                                                 | Value-free messages by field and position; `checkDatabase`/`checkUsername` reused (§4.1)                                                             |
| 24  | Copilot                      | `encrypt=strict` mapped to a mode without TDS 8                                                                                                  | Refused until a strict mode exists (§4.3, SQL-FR-17)                                                                                                 |
| 25  | Copilot                      | ClickHouse import without a port defaults to plaintext 9000                                                                                      | Port follows TLS mode; SQL-FR-14 a phase-1 prerequisite; warning for 9000 with TLS (§4.3, §11)                                                       |
| 26  | Copilot (security)           | Router creates the instance (settings, secrets) before resource dispatch                                                                         | `sql/parse` served before instance creation, tested on the cold router path (§4.4, SQL-FR-21)                                                        |
| 27  | Copilot                      | Driver source undefined for a stateless parser                                                                                                   | Driver in the request, validated (§4.4)                                                                                                              |
| 28  | Copilot                      | Copy of a TLS-disabled connection can't be pasted back                                                                                           | Copy omits disabling keys and explains (§4.5)                                                                                                        |
| 29  | Copilot (security)           | Plain `jsonData.connectionString` is already stored when refused                                                                                 | Detection plus remove-and-rotate guidance; provisioning sample test (§4.6, T9, SQL-FR-20)                                                            |
| 30  | Copilot                      | Explicit `tlsMode: disable` conflicted with an omitted TLS key                                                                                   | Omitted keys may be set explicitly; only conflicting set values error (§4.6)                                                                         |
| 31  | Copilot                      | Effective fields of string-provisioned connections unavailable to the UI                                                                         | `GET sql/effective` for non-secret effective fields (§4.5, §4.6)                                                                                     |
| 32  | Copilot (security)           | Pasted password visible in a text area                                                                                                           | Masked input with Show/Hide (§6, T11)                                                                                                                |
| 33  | Copilot (security)           | Password written to the secure field before Apply bypasses the replace consent                                                                   | Password staged privately; committed only on Apply with consent; discarded on Cancel (§6, SQL-FR-18)                                                 |
| 34  | Copilot                      | Leak property too broad (public fields, fixed text)                                                                                              | Random canary distinct from public values and fixed texts (§8, SQL-NFR-11)                                                                           |
| 35  | Copilot                      | ADO quoting, span encoding, round trip, unknown-key naming                                                                                       | Already fixed in 0c286e6, d9b0ba8, a605d0f, a4063fc                                                                                                  |
| 36  | Copilot (security)           | Stale asynchronous parse responses could apply a password to another input or service                                                            | Responses bound to a snapshot, driver and service; superseded ones discarded; staged password cleared on edit, cancel or service switch (§6)         |
| 37  | Copilot (security)           | Import that changes host or user keeps the stored password and client certificate                                                                | Explicit confirmation, default clears them (§6)                                                                                                      |
| 38  | Copilot (security)           | Existing redaction skips secrets shorter than 3 bytes                                                                                            | Pre-existing code bug tracked separately as a P0 security issue; redaction set registered before any error (§4.6)                                    |
| 39  | Copilot                      | Rate limit scope and state; role gate without a user                                                                                             | Per replica, bounded LRU state, fails closed without a user (§4.4)                                                                                   |
| 40  | Copilot                      | Duplicate fields across aliases; JDBC/ODBC/shell/IAM forms                                                                                       | Semantic duplicates are errors; out-of-scope forms recognised and refused (§4.1)                                                                     |
| 41  | Copilot                      | `***` with no stored password; a real `***` password                                                                                             | Refused on import; enter through the Password field (§4.5)                                                                                           |
| 42  | Codex                        | Required fields validated before merging provisioning values                                                                                     | Parsing validates supplied fields; required fields checked on the merged settings (§4.6)                                                             |
| 43  | Copilot                      | Open questions                                                                                                                                   | Decided in §12, matching Copilot's recommendations                                                                                                   |
| 44  | Codex                        | libpq decoding didn't match pgx for escapes other than quotes and backslashes                                                                    | Backslash before any character removed, as pgx; fixtures (§4.4)                                                                                      |
| 45  | Codex (security)             | A changed host with a new password kept the stored client certificate                                                                            | Confirmation for every carried-over credential whenever the target or user changes, default clears (§6)                                              |
| 46  | Codex                        | Configuration warnings (port 9000 with TLS) legitimately reappear after a round trip                                                             | Warnings tagged configuration or input; round trip keeps configuration warnings only (§8)                                                            |
| 47  | Copilot (on 0c286e6)         | Staged password, parse route before the instance, libpq escapes, effective fields of string-provisioned connections, ClickHouse port without TLS | Already fixed in a557f59 and 2db2fac (rows 25, 26, 31, 33, 44); follow-ups in rows 50, 58, 62 and 63                                                 |
| 48  | Copilot                      | Duplicates through aliases and URL parts; SQL Server URL query keys are case-insensitive in go-mssqldb                                           | Keys canonicalised (case, alias) before the duplicate check; SQL Server URL keys case-insensitive; fixtures per collision (§4.1)                     |
| 49  | Copilot                      | Azure portal ADO.NET string refused (`Persist Security Info`, `MultipleActiveResultSets`)                                                        | Aliases listed; false no-ops dropped with a warning, true refused; Azure fixture; UC-2 (§4.2)                                                        |
| 50  | Copilot (security)           | Grafana sends decrypted settings with every resource call; parse statuses undefined                                                              | Guarantee scoped to reading nothing but user and role and creating no instance; value-free statuses (§4.4, SQL-FR-21)                                |
| 51  | Copilot                      | SQL Server and ClickHouse query passwords are form-decoded (`+` is a space)                                                                      | `form` encoding; `+` and `%2B` fixtures; PostgreSQL stays percent-only as pgx (§4.1, §4.4)                                                           |
| 52  | Copilot                      | `%FF` is a valid escape but not UTF-8; the browser can't reproduce it                                                                            | Decoded values must be valid UTF-8; `%FF` fixture (§4.1)                                                                                             |
| 53  | Copilot                      | An instance doesn't know its driver until first use                                                                                              | Parsed after manifest resolution, reparsed on a driver change; warnings once per resolved configuration (§4.6)                                       |
| 54  | Copilot                      | The editor can't compare a pasted password with the stored one                                                                                   | Replace checkbox whenever a password is configured and the string supplies one; no comparison (§6)                                                   |
| 55  | Copilot                      | Outcome enum misses role, driver and field failures; driver label unbounded                                                                      | One outcome per response class; driver normalised (§7)                                                                                               |
| 56  | Copilot                      | The dev PostgreSQL has no TLS, so the e2e flow can't connect                                                                                     | e2e chooses Disable after Apply, covering UC-7 (§8)                                                                                                  |
| 57  | Copilot (security)           | A mistyped separator puts the password into the username (`user=ro;password=…`)                                                                  | Public fields with separators, quotes or whitespace refused; error responses carry no fields; fixtures (§4.1, T5)                                    |
| 58  | Copilot (security)           | `sql/effective` had no authorization and no requirement                                                                                          | Org role Admin, fails closed, denial tests; SQL-FR-20, T13, phase 3; owner to confirm (§12.5)                                                        |
| 59  | Copilot (security)           | Pending values, `***` and a declined replacement carried credentials to a new target                                                             | Confirmation for every credential the string didn't supply (§6, T12, SQL-FR-18)                                                                      |
| 60  | Copilot (security)           | A provisioned string's password survives edits that retarget the connection                                                                      | Password-bearing strings must set host, port and user; string-provisioned settings read-only (§4.6, T12); owner to confirm (§12.6)                   |
| 61  | Copilot (security)           | Short-secret redaction is a dependency, not a follow-up; fuzz checked only substrings > 3                                                        | AUTH-NFR-06 (#63) a phase-1 prerequisite; 1- and 2-byte fixtures; whole canary at every length (§4.6, §8, §11, SQL-NFR-11)                           |
| 62  | Copilot                      | Copy and SQL-FR-19 used `jsonData`; passwordless Copy can't be pasted back; no `passwordConfigured`                                              | Effective fields, `passwordConfigured` from `sql/effective`; no password component when none is configured (§4.5, SQL-FR-19)                         |
| 63  | Copilot                      | `Parsed` can't tell supplied values from defaults; required checks contradicted §4.6                                                             | Fields optional with presence; supplied-only validation; defaults and required rules on merged settings; span and warning kinds aligned (§4.1)       |
| 64  | Copilot                      | Every driver's default is weaker than verified TLS, not only MySQL and ClickHouse                                                                | Warning for all four drivers; one fixture each (§4.3)                                                                                                |
| 65  | Copilot                      | `hostnameincertificate` is a verification override, not a path                                                                                   | Own refusal message (§4.3)                                                                                                                           |
| 66  | Copilot (on 7038343)         | Canonicalising every TLS key to `TLSMode` made the Azure pair `Encrypt=True;TrustServerCertificate=False` a duplicate                            | TLS keys are distinct input options, each at most once, validated then combined; Azure fixture (§4.1)                                                |
| 67  | Copilot (security)           | `Password=abc;Database=secret` is valid syntax but may be a password cut in two, putting `secret` in a public field                              | Unquoted libpq/ADO.NET password followed by a host, port, database or user key refused; guarantee stated for correctly delimited input (§4.1)        |
| 68  | Copilot (security)           | URL delimiters (`ro:5432/marble42@…`, `ro%3Acanary`) carry credential fragments into the database or user                                        | Raw `@` outside userinfo, `/ @ ? #` in the database path, decoded `: @ /` in the user refused by position; IPv6 unaffected; fixtures (§4.1)          |
| 69  | Copilot                      | Editor import without TLS or port kept a previous Disable or port; the no-TLS warning was wrong with explicit `tlsMode: disable`                 | Apply sets all five fields (omitted TLS → Verify full, omitted port/database/user → empty); provisioning warnings from effective settings (§4.6, §6) |
| 70  | Copilot (security)           | TLS aliases and unlisted values (`encrypt=No`, `tls=0`, a named MySQL TLS config) undefined                                                      | Per-key value table; every unlisted value refused by key and position; alias fixtures (§4.3)                                                         |
| 71  | Copilot (security)           | §4.4 wrote the decoded password straight into the secure field, contradicting the staging of §6                                                  | §4.4 now stages until Apply and consent                                                                                                              |
| 72  | Copilot                      | Copy ignored pending unsaved passwords and Reset                                                                                                 | `***` for stored (unless Reset), pending or `passwordConfigured`; tests before Save and after Reset (§4.5)                                           |
| 73  | Copilot                      | Copy of a valid connection outside the importable subset (a database with a space) can't be imported back                                        | Copy still copies, warns that it can't be imported back; round trip promised only for the importable subset (§4.5)                                   |
| 74  | Copilot (security)           | A passwordless provisioned string with a separate password or client certificate could be retargeted by explicit fields                          | Binding applies to every credential in effect: host, port and user from the string only; mixed-configuration fixtures (§4.6, T12)                    |
| 75  | Copilot                      | Whether a password-bearing provisioned string needs an explicit port was ambiguous                                                               | The string must have host and user; an omitted port is the TLS-mode default; explicit host/port/user is an error; SQL-FR-20 aligned (§4.6)           |
| 76  | Copilot                      | §4.8 didn't carry §4.6's provisioning rules per service or say which service `sql/effective` describes                                           | Every §4.6 rule per service; `sql/effective` keyed by service (§4.8)                                                                                 |
| 77  | Copilot (security)           | The Apply exception checked only stored passwords, so a pending password could be overwritten without consent                                    | Consent required when a password is stored or pending (§6, SQL-FR-18)                                                                                |
