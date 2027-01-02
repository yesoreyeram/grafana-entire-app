# grafana-entire-app

POC of **composable datasources**. You describe any JSON HTTP API in a **manifest**, publish it
once to a shared registry, and create as many **connections** (datasources) from it as you need.
Each connection has its own URL, credentials and permissions. You don't write or deploy a plugin
per API.

> **MVP scope.** No guardrails, pagination or AI authoring yet. Requirements live in
> [`docs/requirements/`](https://github.com/yesoreyeram/grafana-entire-app/tree/main/docs/requirements) and the work is tracked as epics in GitHub issues.

![Manifests](https://raw.githubusercontent.com/yesoreyeram/grafana-entire-app/main/docs/screenshots/01-manifests.png)

## Plugins

| Plugin                                 | ID                              | Role                                                                                            |
| -------------------------------------- | ------------------------------- | ----------------------------------------------------------------------------------------------- |
| App (root, `src/`)                     | `yesoreyeram-entire-app`        | **Manifests** and **Connections** pages: author, test and publish manifests; create connections |
| Datasource (nested, `src/datasource/`) | `yesoreyeram-entire-datasource` | A connection: one instance per endpoint and credentials. Its Go backend runs the manifest.      |

## Storage model

| What                | Stored in                                                                      | Notes                                                                                                                                                   |
| ------------------- | ------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Manifest registry   | App plugin settings, `jsonData.registry` (one per org)                         | Each entry: the **published** manifest, an optional **draft**, and the last 10 published revisions                                                      |
| Connection settings | Datasource `url` and `jsonData` (`manifest`, `authType`, `username`, `config`) | One manifest → many connections                                                                                                                         |
| Connection secrets  | Datasource `secureJsonData` (`password`, `token`, `apiKey`, `config.<key>`)    | Encrypted by Grafana; redacted (`***`) in the query inspector, errors, logs, spans and returned data; secrets under 3 characters withhold those details |
| Permissions         | Standard datasource RBAC                                                       | Per connection                                                                                                                                          |

**Live manifests.** A connection stores only the manifest **name** and always runs the currently
published manifest. There is no version pinning. Editing saves a **draft**, which you can run in
the **Test** tab without affecting connections; each run shows the table, the request that was sent
(credentials and secret values as `***`), the upstream status and the time spent upstream and in
total, also when the request fails. What the upstream returned before the frame mapping (its headers
and the start of the body) is only for users who can edit manifests, and is **not shown to anyone
yet**: see [Inspect access](https://github.com/yesoreyeram/grafana-entire-app/blob/main/docs/security/inspect-access.md).
**Publish** compares the draft with the published
manifest and asks for confirmation when a change would break existing panels or alerts (a removed
query, column or connection field) or is security-relevant, and says how many connections use the
manifest. Security-relevant changes send credentials to another base URL, put an API key or a secret
in the URL's query, or let requests run without a value that was required. Older revisions are kept
in **History** and can be restored; each revision lists who published it, when, and what it changed,
breaking and security-relevant changes first. The
server records that summary when it publishes, so it is the same whichever client published.
Leaving the editor with unsaved changes asks whether to save a draft, discard the changes or keep
editing.

A draft hasn't been through that review, so only users who can edit manifests (org admins) can
run it or read it through a connection. The backend refuses a draft query or `manifest?draft=true`
from anyone else, and from alert and recording rules, with `403`; everyone else's Test tab runs the
published manifest.

The datasource backend reads the registry through the Grafana API with the managed service
account Grafana creates for it (`iam` in `src/datasource/plugin.json`), and caches it for 30 s.

Registry writes (save draft, discard draft, publish, delete) go through the app's backend
(`POST /api/plugins/yesoreyeram-entire-app/resources/manifests/{name}/{draft|discard-draft|publish|delete}`),
not straight to the settings API. The backend allows only org admins (who hold `plugins:write` on
the app), validates the manifest with the same rules connections run it under, checks the entry
tag the editor read (a stale write gets `409`), records the signed-in user as author, looks up the
connections using a manifest before deleting it, and logs each write as a `Registry write` audit
line: action, namespace (org), manifest, user, whether the write created the manifest, the
published revision before and after (`fromRevision`, `toRevision`; `0` for none), and, for a
forced delete, the UIDs of the connections it left without a manifest (`orphanedConnections`). It saves with the app's own
managed service account (`iam` in `src/plugin.json`: `plugins:write` on this app, `datasources:read`).
Both plugins run the same executable, `gpx_entire`.

Every query result carries the manifest name and the published revision it ran
(`meta.custom.manifest` and `meta.custom.revision`; drafts have no revision), and the backend logs
one structured line per query through Grafana's plugin logger: `datasourceUid`, `refId`,
`manifest`, `revision`, `queryId`, `kind`, `draft`, `status`, `durationMs`, the upstream status,
size and time, `inspect` (the outcome, when the query asked for response details), and on failure
`errorSource`. Successful queries log at `debug`, failures caused by
the upstream, the query or the settings at `warn`, and runtime failures at `error`; connection
creation and shutdown log at `info`. Lines never include parameter values, URLs, bodies,
credentials or upstream error text. Set `[log] filters = plugin.yesoreyeram-entire-datasource:debug`
in `grafana.ini` to see successful queries.

The backend exports Prometheus metrics through Grafana at
`/api/plugins/yesoreyeram-entire-datasource/metrics` (admin only):

| Metric                                         | Type      | Labels                                              |
| ---------------------------------------------- | --------- | --------------------------------------------------- |
| `entire_requests_total`                        | counter   | `manifest`, `query`, `status_class`, `error_source` |
| `entire_request_duration_seconds`              | histogram | `manifest`, `query`                                 |
| `entire_response_bytes` (HTTP response bodies) | histogram | `manifest`, `query`                                 |
| `entire_registry_cache_hits_total`             | counter   |                                                     |
| `entire_registry_cache_misses_total`           | counter   |                                                     |
| `entire_registry_cache_errors_total`           | counter   |                                                     |
| `entire_host_policy_refusals_total`            | counter   | `rule`, `connector`                                 |
| `entire_inspect_total`                         | counter   | `outcome`                                           |
| `entire_preview_masked_total`                  | counter   | `site`, `kind`                                      |

Labels are bounded by the registry: a query id is used only when the manifest declares it (else
`unknown`), `status_class` is `2xx` to `5xx`, `error_source` is `none`, `downstream` or `plugin`,
`rule` and `connector` are the fixed sets of the [host policy](https://github.com/yesoreyeram/grafana-entire-app/blob/main/docs/security/host-policy.md#monitoring-refusals-sec-fr-08),
`outcome` is one of five [inspect outcomes](https://github.com/yesoreyeram/grafana-entire-app/blob/main/docs/security/inspect-access.md#monitoring),
`site` and `kind` say where a body preview hid something and why (same page),
and URLs, parameter values and connection ids are never labels. Draft runs from the Test tab are
counted only in `entire_inspect_total` and `entire_preview_masked_total`.

Every failed query, Save & test and resource call names its error source, as Grafana's plugin SLOs
expect: `plugin` when Entire itself failed (the registry can't be read, the connection was closed
under the query, a panic) and `downstream` for everything else (the upstream API or database, the
query, the manifest, the connection settings, the host policy, a cancelled or timed-out request).
A registry outage answers 503 so it reads as worth retrying.

Both service accounts need the `externalServiceAccounts` feature toggle and
`auth.managed_service_accounts_enabled = true` (single-org only). `docker-compose.yaml` sets both.

```
Entire app ── Manifests ──► registry (app jsonData)   httpbin {published, draft?, history}
   │                              │ create connection
   ▼                              ▼
Connections page       datasource "httpbin (prod)"     manifest=httpbin, auth, secrets
                                  │
Panel / alert ──► Go backend: resolve published manifest (30 s cache)
                              → render request → call API → JSON → data frame
```

## URL modes

The manifest's `url` decides whether a connection asks for a URL:

| `url.type`        | Connection sees                                | Use for                                        |
| ----------------- | ---------------------------------------------- | ---------------------------------------------- |
| `input` (default) | A URL field                                    | Self-hosted APIs                               |
| `static`          | Nothing; read-only "Calls" shows `url.value`   | Multi-tenant SaaS where only the token changes |
| `template`        | Only the connection fields used in `url.value` | e.g. `https://${config.stack}.grafana.net`     |

## Try it

```bash
mise install && mise run setup   # tools (Node, pnpm, Go, linters) and dependencies
mise run grafana                 # build and run Grafana on http://localhost:3000 (admin/admin)
# or: mise run build && mise run server   (docker compose)
mise run ci                      # all checks; see docs/development.md
```

Provisioning (`pnpm run provisioning` regenerates it from `src/samples/`) seeds the registry with
**httpbin** (static URL; none, basic, bearer and API-key auth), **jsonplaceholder** (input URL),
**grafana-stack** (template URL) and one sql sample per driver (**postgres-sample**,
**mysql-sample**, **mssql-sample**, **clickhouse-sample**), and creates connections:

| Connection               | Auth                             | Try the query                                  |
| ------------------------ | -------------------------------- | ---------------------------------------------- |
| `httpbin (basic auth)`   | Basic, `user` / `passwd`         | **Check basic auth** → `authenticated: true`   |
| `httpbin (bearer token)` | Bearer, `demo-token-123`         | **Check bearer token** → `authenticated: true` |
| `httpbin (API key)`      | Header `X-API-Key: demo-api-key` | **Request headers**                            |
| `JSONPlaceholder`        | None                             | **Users**, **Posts by user**, **Todos**        |

`JSONPlaceholder` follows the jsonplaceholder manifest but calls a local mock API with fixed data
(`tests/mockapi`), which `mise run grafana` and `docker-compose.yaml` start, so the e2e tests never
depend on a public API. Point a connection at `https://jsonplaceholder.typicode.com` for the real one.

The sql samples need no sample data: **Generated time series** builds three series over the
dashboard's time range (bound parameters, `$__timeGroup`, `format: time_series`), **Tables** lists
tables matching a `LIKE` pattern and **Sessions** counts the server's sessions. `mise run server`
also starts PostgreSQL, MySQL, SQL Server and ClickHouse from `docker-compose.yaml`, and the
connections `PostgreSQL (dev)`, `MySQL (dev)`, `SQL Server (dev)` and `ClickHouse (dev)` reach them
(without TLS; for production use `verify-full` and a read-only database user). Without Docker,
those four connections fail Save & test until their databases are reachable.

These are test values only. Grafana re-applies app provisioning on every start, which resets
registry changes made in the UI; remove `provisioning/plugins/app.yaml` to keep them.

`python3 scripts/screenshots.py http://localhost:3000` regenerates `docs/screenshots/`.

## Restricting the hosts connections call

Server admins restrict where connections may send requests in `grafana.ini`; loopback, link-local
and cloud metadata addresses are refused by default, and only `https` is sent unless
`allow_http = true`. See
[docs/security/host-policy.md](https://github.com/yesoreyeram/grafana-entire-app/blob/main/docs/security/host-policy.md).

```ini
[plugin.yesoreyeram-entire-datasource]
allowed_hosts = api.example.com, *.example.org, 10.20.0.0/16
denied_hosts = 10.0.0.0/8
allow_http = false
```

## Manifest reference

The format is defined by a JSON Schema, [`src/schemas/manifest.schema.json`](https://github.com/yesoreyeram/grafana-entire-app/blob/main/src/schemas/manifest.schema.json)
(also shipped in the plugin as `schemas/manifest.schema.json`). The definition editor uses it for
autocomplete (Ctrl+Space) and inline errors, and both validators check every manifest against it.
Point `$schema` at it to get the same help in other editors.

The editor and the backend validate in the same order and word every error the same way, so the
editor shows exactly what publishing would report:

1. the text is not empty, at most 256 KiB and valid JSON;
2. its shape matches the schema: a value of the wrong type or an unknown or misspelled property is
   reported first, with its JSON pointer (`/queries/0: unknown property "reqest"`);
3. the rules below (format version, query ids, kind, URL, requests, auth, inputs, references);
4. every other schema violation, such as a missing required property.

```jsonc
{
  // Format version. Manifests without one are read as version 1 HTTP manifests; a newer
  // version than the plugin knows is refused (upgrade the plugin).
  "schemaVersion": 1,
  // Runtime: http or sql. Required with schemaVersion. sql runs on PostgreSQL, MySQL, SQL Server and ClickHouse (see SQL manifests).
  "kind": "http",
  // The name is entered in the Name field when the manifest is created (registry key).
  "description": "optional",

  // Optional. type: input (default) | static | template
  "url": { "type": "template", "value": "https://${config.tenant}.example.com" },

  // Extra connection fields, rendered in each connection's settings.
  // type: string | number | select | secret   (secret → secureJsonData["config.<key>"])
  // required: queries and "Save & test" fail until the field has a value or a default.
  // A secret can't have a default; a select default must be one of its options; a number default
  // must be one number (10 or "10"), not other text, a boolean or a list (MAN-FR-22).
  // The backend refuses queries and "Save & test" while a number field's value isn't a JSON number
  // or a select field's value isn't one of its options (a manifest can drop an option in use).
  "connection": {
    "fields": [{ "key": "tenant", "label": "Tenant", "type": "string", "required": true }],
    // A secret must list where it may be sent; it can't be used anywhere else, and never in the URL
    // or path: { "key": "signingKey", "type": "secret", "placement": { "headers": ["X-Signing-Key"] } }
    // placement: headers and query (names), body (POST requests), sql (sql manifests, always bound).
  },

  // Auth types a connection may choose ("none" is always offered).
  "auth": {
    "types": ["basic", "bearer", "apiKey"],
    "apiKey": { "in": "header", "name": "X-API-Key" }, // or { "in": "query", "name": "api_key" }
  },

  "health": { "path": "/health" }, // optional; used by "Save & test"

  "queries": [
    {
      "id": "orders",
      "label": "Orders",
      // Query builder inputs. type: string | number | select | multiselect. Keys are unique.
      // required: the query editor flags it and the backend refuses the query while it is empty.
      // Every param also accepts a dashboard variable ($var). Declared options restrict select and
      // multiselect values to those options (or a variable); without options any value is allowed.
      // The backend checks values too, whoever sends the query: a number must be a JSON number
      // (12, -3.5, 1e3), even from a variable; a value from a dashboard variable skips the options
      // check, so options are an editor aid, not an allow-list for what reaches the API.
      // In a multiselect, an entry that is only a variable ($var, ${var}, [[var]]) adds one value
      // per selected option, commas included; text around a variable makes one value.
      "params": [
        { "key": "status", "type": "multiselect", "options": ["open", "paid"], "required": true },
        { "key": "customer", "type": "string", "placeholder": "any" },
      ],
      "request": {
        "method": "GET", // GET (default) or POST
        // Starts with /; no ?, # or ./.. segments. Values are encoded as one path segment each.
        "path": "/tenants/${config.tenant}/orders",
        "query": {
          "status": "${status}", // multi-value → ?status=open&status=paid
          "customer": "${customer}", // empty values are left out
          "from": "${__from}", // ISO; also ${__to}, ${__from:ms}, ${__to:ms}
        },
        // Host, Cookie, Content-Length, hop-by-hop and X-Grafana-* headers are rejected.
        // Authorization too, if auth.types has basic, bearer or an API key header of that name.
        "headers": { "X-Tenant": "${config.tenant}" },
        "body": "", // optional JSON body template; see Request bodies
      },
      // Optional. Without fields, columns are inferred from the first row.
      "frame": {
        "rows": "$.data",
        "fields": [
          { "name": "time", "path": "$.created_at", "type": "time" },
          // unit (s, ms, us, ns) reads epoch numbers in that unit instead of detecting it.
          { "name": "paid", "path": "$.paid_at_us", "type": "time", "unit": "us" },
          { "name": "total", "path": "$.amount", "type": "number" },
        ],
      },
    },
  ],
}
```

**SQL manifests** (`kind: sql`; PostgreSQL, MySQL/MariaDB, SQL Server/Azure SQL and ClickHouse) describe a database instead of an API. They
declare a `driver` and give each query a `sql` statement instead of a `request`; `url`, `auth`,
`health` and a query's `frame` belong to http manifests and are refused (a sql query's fields come
from its columns), as are `driver`, `sql` and `format` in an http manifest.

```jsonc
{
  "schemaVersion": 1,
  "kind": "sql",
  "driver": "postgres", // postgres | mysql | mssql | clickhouse
  "queries": [
    {
      "id": "cpu",
      "params": [{ "key": "host", "required": true }],
      // ${param}, ${config.key} and the time range become bound parameters ($1, ?, @p1), never SQL text.
      "sql": "SELECT time, value FROM cpu WHERE $__timeFilter(time) AND host = ${host}",
    },
    {
      "id": "cpu_by_host",
      // table (default) returns the rows; time_series sorts by time and makes one series per host.
      "format": "time_series",
      "sql": "SELECT $__timeGroup(time, 1m) AS time, host, avg(value) AS cpu FROM cpu WHERE $__timeFilter(time) GROUP BY 1, 2",
    },
  ],
}
```

**SQL connections** (SQL-FR-02) set the database server instead of a URL and auth type: **Host**
(a name or IP address, without scheme or port), **Port** (empty uses 5432, 3306, 1433 or 9000 for
postgres, mysql, mssql and clickhouse; ClickHouse with TLS uses its secure native port 9440), **Database** (required for postgres and mysql), **Username**
and **Password**. **TLS** verifies the server certificate and host name by default, against an
optional custom CA, with an optional client certificate and key; all three PEM blocks are stored
encrypted in `secureJsonData`. **Disable** sends everything, the password included, unencrypted and
is meant for local databases; there is no mode that encrypts without verifying. Use a database
user that can only read. **Save & test** validates these settings on the server, connects through
the host policy, runs `SELECT 1` and reports the server version. **Limits** set the statement timeout
(default 30 s, up to 120 s) and the row limit (default 100 000, up to 1 000 000; extra rows are
dropped with a warning).

Every sql query runs in a read-only transaction that is always rolled back. PostgreSQL sessions
also default to read-only and stop statements at the timeout server-side; MySQL sessions are set
read-only before every query, because MySQL commits DDL implicitly, and get the timeout as
`max_execution_time` (MariaDB: `max_statement_time`, detected once per connection), so the server
stops the statement instead of running on after its connection is closed. MySQL applies
`max_execution_time` to `SELECT` statements only, and a statement can still raise its own limit
(MySQL's `MAX_EXECUTION_TIME` hint, MariaDB's `SET STATEMENT … FOR`); for a hard cap, also set a
limit on the server (MySQL's global `max_execution_time`, MariaDB's `MAX_STATEMENT_TIME` on the
user). A server that has neither variable is refused. MySQL connections can't read files on the Grafana server
(`LOAD DATA LOCAL INFILE`), never send the password in clear text and run one statement per query;
`DECIMAL` columns become numbers. SQL Server has no read-only transactions: statements run in a
transaction that is always rolled back, which undoes their changes unless the statement commits it
itself, so on SQL Server a read-only user (for example only the `db_datareader` role) is what keeps
the database unchanged. SQL Server connections use SQL Server authentication over TCP (no Windows
authentication as the Grafana service, no SQL Browser lookups); TLS verifies the certificate
(there is no trust-server-certificate option), and a server the login redirects to (Azure SQL
gateways, availability groups) is checked against the host policy and verified by its own name.
`DECIMAL`, `MONEY` and `UNIQUEIDENTIFIER` columns become numbers and text. ClickHouse has no
transactions: connections use the native protocol (never HTTP), and every statement is sent with
`readonly=1`, which refuses writes, DDL, setting changes and table functions that reach other
systems (`url`, `file`, `remote`, `s3`), and with `max_execution_time`, so the server stops it at the
timeout. A ClickHouse user whose profile is already `readonly=1` gets neither setting (that profile
refuses all changes) and is stopped at the timeout by closing the connection. A profile with
`readonly=2` can't be raised to 1: its statements may change settings and use any table function
the user is granted, so give such a user only `SELECT` grants and a `max_execution_time` constraint
in its profile, or use a profile without `readonly`. `Decimal` columns become numbers, `Nullable`
columns nullable fields, and types frames can't hold (`UUID`, `IPv4`, `Int128`, `Array`, `Map`) text. Result columns become
frame fields typed from the database's column types. On SQL Server, `$__timeGroup` works for times after 2038 too
and returns `datetime2`. A query with `"format": "time_series"`
(SQL-FR-06) needs a time column and at least one numeric column: rows are sorted by the first time
column, and text and boolean columns become labels, so a long result (`time, host, cpu`) turns into
one `cpu` series per host, with null where a host has no row at a time. Without text columns the
fields stay as they are. A time series result is capped at 10 million cells. Changing a query's
format is a breaking change, because panels read its columns. The database address is checked against the
host policy like any URL, so a database on the Grafana host or a private network needs
`allowed_internal_networks` (see Host policy).

**Limits:** a manifest is at most 256 KiB (UTF-8) and has at most 200 queries.

**References:** a query's path, query values, header values and body may use `${param}` for that
query's own params, `${config.key}` for declared connection fields, and `${__from}`, `${__to}`,
`${__from:ms}`, `${__to:ms}`. `health` can use connection fields and the time range; a `template`
base URL only connection fields; a `static` URL none. A sql query's statement may use the same
references as an http query. Any other reference is a validation error. Param keys can't start with
`config.` or `__`: those name connection fields and the time range. A query request sets only the
params its query declares: a param under a reserved key is refused, and any other undeclared param
is ignored, so viewers can't change a connection field's value through a panel.

**Request bodies:** `body` is a JSON template and is sent as `application/json`. A reference inside
a JSON string is JSON-escaped (`{"q": "name:${name}"}`), and a reference used as a whole value is
sent as a JSON value (`{"limit": ${limit}, "tags": ${tags}}`): numbers for `number` inputs and
`${__from:ms}`, arrays for `multiselect` params, `null` when empty, strings otherwise. A value can
never close a string or add a field. A body that isn't JSON, or uses a reference anywhere else (as a
key, or next to other text outside a string), fails validation:
`query "search": body must be JSON with each ${...} inside a string or used as a whole value`.

**JSON paths:** `$`, `.key`, `['key']`, `[n]` (negative counts from the end), `.*` and `[*]`; an
empty path means `$`. `frame.rows` is evaluated against the response and each `frame.fields[].path`
against one row. Both are checked when the manifest is validated, so a path that doesn't start with
`$`, has an unclosed or empty `[]`, or uses recursive descent (`..`) fails at publish, for example
`query "users": frame.rows: path "data.users" must start with $`.

**Responses:** bodies are parsed as JSON whatever their content type, since many APIs label JSON as
`text/plain`. A body that isn't JSON fails the query with the status and content type, for example
`upstream returned HTTP 200 with text/html that isn't valid JSON (details hidden)`. Responses over
20 MiB fail with a size-limit error.

**Upstream errors:** error messages never quote what the upstream sent, because an answer can hold
credentials that Entire can't recognise. They give the status, content type and size, a well-known
error code when there is one, and say when a message was hidden, for example
`upstream returned HTTP 400 (application/json, 812 bytes) invalid_grant (message hidden)`. A request
that got no answer names only the kind of failure, for example `upstream request failed: timeout`. See
[inspect access](https://github.com/yesoreyeram/grafana-entire-app/blob/main/docs/security/inspect-access.md#error-messages).

**Connection limits:** each connection has a request timeout (default 30 s, up to 120 s) and a
response size limit (default and maximum 20 MiB), set under **Limits** in its settings. Out-of-range
values fail **Save & test** and every query. Requests use Grafana's HTTP client, so Grafana's proxy,
TLS settings, tracing and metrics apply; Grafana's generic basic auth, custom headers and header
forwarding are ignored, because credentials come only from the auth types the manifest allows.
Each connection keeps one HTTP client and, for sql manifests, one database pool. Saving its settings
replaces them, and the old ones are closed; when Grafana stops, every connection's pool and idle
HTTP connections are closed before the plugin exits.

**Time fields:** a `time` column accepts RFC 3339 text with any offset (also with a space instead of
`T`, without an offset, read as UTC, or a bare date), and epoch seconds or milliseconds as numbers or
numeric strings. Values below 10¹¹ are read as seconds, larger ones as milliseconds. A field that
declares `"unit"` (`s`, `ms`, `us` or `ns`) skips detection: its value is always that many units since
the epoch (a JSON number or numeric string, fractions allowed, nanoseconds exact), and text such as
RFC 3339 becomes an empty cell. Only `time` fields take a unit. Times are returned in UTC; anything
else, or a time outside years 1 to 9999, becomes an empty cell.

**Number fields:** JSON numbers keep every digit. A `number` column is a float64 while that is exact;
when its integers need more than 53 bits it becomes an int64 (or uint64) column, exact in alerts,
expressions and recorded queries, with an info notice that panels show those values rounded
(browsers read numbers as doubles). If no integer type fits (fractions mixed with large integers,
or integers beyond 64 bits) the values are rounded and a warning notice says how many. Declare IDs
as `string` to display every digit; inferred columns do this for integers above 2⁵³.

**Request safety:** values never change where a request goes. Path values are encoded as data
(`a/b` → `a%2Fb`), `.`/`..` and empty segments are rejected, and values used in a `template` base URL
can't contain `/ ? # @ \ %`, brackets or spaces. Only `http` and `https` base URLs are allowed.

**Secrets:** API keys, tokens, passwords and secret connection fields are replaced with `***` in the
query inspector, in error messages and in query results, however the API percent-encoded them. If a secret is made only of digits, numbers in a
result that contain it are null, with a warning on the panel. A connection can only use an auth type its manifest lists; the
backend refuses any other. A request that carries a credential (auth, a secret connection field or a TLS
client certificate) follows no redirect, not even on the same host: it fails with `redirect refused`, so
use the address the API redirects to in the URL or the manifest's path. Other requests follow at most 3
redirects. A secret connection field is sent only in the
positions its `placement` lists; a query of an older revision that puts it anywhere else fails with
`secret_position_refused` and sends nothing (republish the manifest with a `placement` to fix it). It is read only from
`secureJsonData`; if a readable copy sits in `jsonData.config` (the field became `secret` later, or
the value was written through the API), the connection editor removes it on the next save and asks
for the value again. A query's result never carries the upstream's raw headers or body, whoever runs it.
Where they are shown to users who can edit manifests, credentials the upstream issued are masked too:
only a few headers show a value, and values under names like `access_token` or `password` read `***`
([Inspect access](https://github.com/yesoreyeram/grafana-entire-app/blob/main/docs/security/inspect-access.md#what-editors-see)).

## Layout

| Path                       | What                                                                                                                    |
| -------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| `src/pages/`               | App pages: manifests grid, manifest editor (definition, preview, test, connections, history), connections               |
| `src/shared/registry.ts`   | Registry reads (app settings), registry writes (app backend) and connections (datasource API)                           |
| `src/shared/manifest.ts`   | Manifest types and helpers, shared by the app and the datasource                                                        |
| `src/datasource/`          | Nested datasource: connection config (manifest picker, URL mode, generated fields and auth) and generated query builder |
| `src/samples/`             | `httpbin`, `jsonplaceholder` and `grafana-stack` manifests; a sql sample per driver                                     |
| `docs/`                    | Requirements, security notes (host policy, inspect access) and screenshots                                              |
| `pkg/`                     | Go backend: `plugin` (datasource runtime), `app` + `registry` (registry writes), `router`, `manifest`, `netguard`       |
| `tests/mockapi/`           | Local mock API for e2e tests and development (`pkg/mockapi`)                                                            |
| `scripts/provisioning.mjs` | Generates dev provisioning from the samples                                                                             |

## Next steps

See the epics in GitHub issues and [`docs/requirements/`](https://github.com/yesoreyeram/grafana-entire-app/tree/main/docs/requirements).

## Development notes

- Go 1.27 with `grafana-plugin-sdk-go` v0.303. The backend binary is built into
  `dist/datasource/` (the nested datasource), as the SDK's mage targets do for apps with nested
  backend datasources.
- `.config/` is managed by `@grafana/create-plugin`; it was regenerated for the app plugin ID. The
  root `webpack.config.ts` extends it to copy the nested datasource's logo.
- With `DEVELOPMENT=true`, the dev container's supervisord waits for `dist/gpx_entire*` at the dist
  root, but this layout builds the binary into `dist/datasource/`. Use the default
  (`DEVELOPMENT=false`) for now.
- Changes to either `plugin.json` need a Grafana restart.
