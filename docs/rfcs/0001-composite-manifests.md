# RFC 0001: Composite manifests — several services in one manifest, and queries that combine them

| Field          | Value                                                            |
| -------------- | ---------------------------------------------------------------- |
| Status         | Draft (in review)                                                |
| Author         | Entire maintainers (drafted by Claude for Sriram)                |
| Created        | 2026-12-20                                                       |
| Area           | manifest, registry, http, sql, ui, security                      |
| Requirements   | [composite.md](../requirements/composite.md) (`CMP-*`, proposed) |
| Supersedes     | —                                                                |
| Decision owner | Repository owner                                                 |

## 1. Summary

Today a manifest describes **one service**: either an HTTP API (`kind: http`) or a database
(`kind: sql`), and a connection (a Grafana datasource of type `yesoreyeram-entire-datasource`)
holds the settings and secrets of that one service.

This RFC proposes **composite manifests**: one manifest declares several named **services**
(for example two HTTP APIs and a PostgreSQL database that belong to the same product), one
connection holds the settings and secrets of all of them, and a new kind of query, a
**pipeline query**, runs steps against those services and **combines** their results
(union, join, lookup/enrich, aggregate) into one data frame, in the backend.

Because the combination happens in the backend datasource, a composite query is a normal Grafana
query: it works in panels, Explore, **alert rules and recorded queries**, it is governed by the
datasource's RBAC, and it is logged, traced, counted and audited like any other Entire query.

## 2. Motivation

Real "datasources" in companies are rarely one API. Typical shapes:

- A SaaS product whose **REST API** returns tickets, while the **billing API** returns the
  customer's plan, and an internal **PostgreSQL** table maps customer ids to account owners.
- A platform team that exposes **inventory in a CMDB** (HTTP) and **usage in ClickHouse** (SQL),
  and wants "cost per service owner" as one query.
- An API that needs a **lookup** first: list deployments from one endpoint, then fetch the status
  of each deployment from another (fan-out), then join with incident data from a third.

Today users solve this with:

| Workaround                                                  | Problem                                                                                                     |
| ----------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| Several connections + Grafana's **Mixed** datasource        | Users must know which connection serves which part; the result is several frames, not one.                  |
| **Transformations** (join by field, merge)                  | Run in the browser: not available to alert rules or recorded queries; every panel repeats the setup.        |
| **Server-side expressions** (math, reduce, SQL expressions) | Where available, they combine _frames_, but cannot feed one query's output into another query's parameters. |
| Writing a custom datasource plugin                          | The thing Entire exists to avoid.                                                                           |

Composite manifests let a manifest author encode the combination **once**, publish it, and give
every dashboard, alert and Explore user a single query such as "Tickets with plan and owner".

### Goals

1. One manifest can declare **2–8 services** of kinds `http` and `sql`, each with its own URL or
   database endpoint, auth, TLS and connection fields.
2. One connection stores the settings and secrets of every service; **Save & test** checks each.
3. **Pipeline queries** run steps against services, pass values from one step into another
   step's parameters (as bound values, never as code), and combine results with a small, closed
   set of operators.
4. Everything is **declarative**: no scripts, no user code, no expression language with loops.
5. **Backwards compatible**: every published `kind: http` / `kind: sql` manifest and every existing
   connection keeps working unchanged.
6. Same guarantees as today: host policy, bound SQL parameters, read-only SQL, redaction, limits,
   cancellation, error source classification, audit.

### Non-goals (for this RFC)

- Writes to any service (POST that changes state, SQL DML). Pipelines are read-only.
- A general-purpose query language (JOINs across arbitrary connections typed in a panel).
- Referencing **other existing connections** (datasource UIDs) from a composite connection.
  This is considered in §9.2 and deferred: it needs per-user permission checks on every bound
  datasource that the plugin cannot do safely today.
- Streaming / live queries.
- Cross-org composition.

## 3. Use cases

| #    | Use case                         | Services                                | Pipeline shape                                                             |
| ---- | -------------------------------- | --------------------------------------- | -------------------------------------------------------------------------- |
| UC-1 | Tickets with customer plan       | `support` (http), `billing` (http)      | list tickets → **lookup** plan by `customerId` (batched) → one table       |
| UC-2 | Cost per owner                   | `cmdb` (http), `usage` (sql/clickhouse) | two independent steps → **join** on `service` → **aggregate** sum by owner |
| UC-3 | Deployments health               | `deploy` (http), `status` (http)        | list deployments → **enrich** each with a status call (bounded fan-out)    |
| UC-4 | Multi-region API                 | `eu` (http), `us` (http)                | same query on both → **union** with a `region` column                      |
| UC-5 | Time series with annotations ids | `metrics` (sql/postgres), `meta` (http) | time series from SQL → join labels from HTTP on `host`                     |
| UC-6 | Alert on combined condition      | any of the above                        | a pipeline query used in an alert rule; the condition reads the result     |
| UC-7 | Dependent dropdowns (MAN-FR-14)  | `api` (http), `db` (sql)                | a variable query lists teams from SQL; a step uses it in an HTTP path      |

UC-6 is the key differentiator against transformations: it only works because the combination
runs in the backend.

## 4. Proposal

### 4.1 Manifest shape

A new top-level `services` map. Each service has the same blocks a single-service manifest has
today (`kind`, `driver`, `url`, `auth`, `connection`, `health`). Queries say which service they
run against, or declare a pipeline.

```jsonc
{
  "schemaVersion": 2,
  "name": "support-insights",
  "description": "Tickets with plan and account owner",
  "services": {
    "support": {
      "kind": "http",
      "label": "Support API",
      "url": { "type": "static", "value": "https://support.example.com/api" },
      "auth": { "types": ["bearer"] },
      "health": { "path": "/me" },
    },
    "billing": {
      "kind": "http",
      "label": "Billing API",
      "url": { "type": "input", "placeholder": "https://billing.internal" },
      "auth": { "types": ["apiKey"], "apiKey": { "in": "header", "name": "X-Api-Key" } },
      "connection": { "fields": [{ "key": "region", "type": "select", "options": ["eu", "us"] }] },
    },
    "crm": { "kind": "sql", "driver": "postgres", "label": "CRM database" },
  },
  "queries": [
    {
      "id": "tickets",
      "label": "Open tickets",
      "service": "support",
      "params": [{ "key": "status", "type": "select", "options": ["open", "pending"], "default": "open" }],
      "request": { "path": "/tickets", "query": { "status": "${status}" } },
      "frame": {
        "rows": "$.tickets",
        "fields": [
          { "name": "id", "path": "$.id", "type": "number" },
          { "name": "customerId", "path": "$.customer_id" },
          { "name": "subject", "path": "$.subject" },
          { "name": "created", "path": "$.created_at", "type": "time" },
        ],
      },
    },
    {
      "id": "plans",
      "service": "billing",
      "params": [{ "key": "ids", "type": "multiselect" }],
      "request": { "path": "/customers", "query": { "id": "${ids}" } },
      "frame": {
        "rows": "$.data",
        "fields": [
          { "name": "customerId", "path": "$.id" },
          { "name": "plan", "path": "$.plan" },
        ],
      },
    },
    {
      "id": "owners",
      "service": "crm",
      "params": [{ "key": "ids", "type": "multiselect" }],
      "sql": "SELECT customer_id AS \"customerId\", owner FROM accounts WHERE customer_id IN (${ids})",
    },
    {
      "id": "ticketsWithPlanAndOwner",
      "label": "Open tickets with plan and owner",
      "params": [{ "key": "status", "type": "select", "options": ["open", "pending"], "default": "open" }],
      "pipeline": {
        "steps": [
          { "id": "t", "query": "tickets", "params": { "status": "${status}" } },
          { "id": "p", "query": "plans", "params": { "ids": "${steps.t.distinct.customerId}" } },
          { "id": "o", "query": "owners", "params": { "ids": "${steps.t.distinct.customerId}" } },
        ],
        "combine": [
          { "op": "join", "left": "t", "right": "p", "on": [["customerId", "customerId"]], "how": "left" },
          { "op": "join", "right": "o", "on": [["customerId", "customerId"]], "how": "left" },
        ],
        "output": { "fields": ["id", "subject", "created", "plan", "owner"] },
      },
    },
  ],
}
```

Rules:

- **`services` keys** match `^[a-z][a-z0-9-]{0,31}$`, at most **8** services per manifest
  (CMP-NFR-01). They are immutable once published, like query ids: renaming one is a breaking
  change (connections store settings under the key).
- A **leaf query** (`request` or `sql`) names its `service`. A manifest with exactly one service
  may omit `service` on its queries.
- A **pipeline query** has `pipeline` and no `service`, `request`, `sql` or `frame`. Its steps
  reference other queries of the same manifest by id (leaf queries only; no pipelines inside
  pipelines in v1, so the graph is at most one level deep and trivially acyclic).
- Leaf queries can be **internal** (`"internal": true`): usable as steps, hidden from the query
  editor. This keeps the query picker focused on what dashboard users need.
- `schemaVersion: 2` introduces `services`. **Migration (MAN-FR-16):** a v1 manifest (top-level
  `kind`, `url`, `auth`, `connection`, `health`) is read as a v2 manifest with one service named
  `default`; it is never rewritten in storage unless it is edited and republished. The editor
  keeps showing v1 manifests in their v1 shape until the author adds a second service.

### 4.2 Connection settings

One datasource instance holds all services' settings, namespaced by service key:

```jsonc
// jsonData
{
  "manifest": "support-insights",
  "services": {
    "support": { "authType": "bearer" },
    "billing": { "url": "https://billing.internal", "authType": "apiKey", "config": { "region": "eu" } },
    "crm":     { "host": "crm-db.internal", "port": 5432, "database": "crm", "username": "grafana_ro", "tlsMode": "verify-full" }
  },
  "timeoutSeconds": 30
}
// secureJsonData (flat keys, Grafana encrypts each value)
{
  "services.support.token": "…",
  "services.billing.apiKey": "…",
  "services.crm.password": "…",
  "services.crm.tlsCACert": "…"
}
```

- **v1 connections keep their flat settings**: the `default` service reads today's keys
  (`url`, `authType`, `apiKey`, `password`, `host`, …). No data migration of connections.
- Secrets are never shared between services: a bearer token for `support` is never sent to
  `billing`, even if both are HTTP (CMP-SEC-02). Redaction covers the secrets of every service in
  every message of the connection (AUTH-NFR-01 extended).
- Grafana's per-datasource HTTP settings (proxy, TLS via `httpclient`, PDC/secure socks proxy)
  apply per service: each HTTP service gets its own `http.Client` built from its own TLS block,
  and each SQL service its own pool (SCL-FR-02 per service).

### 4.3 Pipeline semantics

A pipeline is a **DAG of steps** followed by a **linear list of combine operators**.

**Steps**

- `{ id, query, params, onError? }`. `params` values are templates over the pipeline's own
  params, connection fields of the step's service, the time range, and **step outputs**:
  - `${steps.<id>.distinct.<field>}` — distinct non-null values of a field, as a multi-value
    (bounded by `maxValues`, default 100; exceeding it fails the step with a clear error, or,
    with `"overflow": "batch"`, splits the step into batches; see fan-out).
  - `${steps.<id>.first.<field>}` — the first row's value (scalar).
- A step that references another step runs after it; independent steps run **concurrently**,
  bounded per request (CMP-NFR-03, shares the HTTP-FR-07 limiter).
- Step outputs flow into parameters **only as data**: into SQL as bound parameters (SQL-FR-03),
  into HTTP as encoded path segments, query values, header values or JSON body values with the
  same encoding as user params (SEC-FR-03). They can never change a service's scheme, host or
  port, and never select a different service.
- **Fan-out** (`"each": "<field>"` on a step) runs the step once per distinct value, for APIs
  that have no batch endpoint (UC-3). Bounded: `maxCalls` (default 20, hard limit 100),
  concurrency 4 per step, deduplicated values, results concatenated with the driving value kept
  as a column. Prefer batching (`distinct` into a multi-value param) whenever the API allows it;
  the editor says so.
- `onError`: `fail` (default; the pipeline fails with the step's error and source) or
  `skip` (the step is treated as returning zero rows; the result carries a frame notice
  "step p failed: …" at warning severity, OBS-FR-04).

**Combine operators** (closed set; each is a pure function over frames):

| Op               | Meaning                                                                                            | Notes                                                                                                               |
| ---------------- | -------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| `union`          | Rows of several steps stacked; columns aligned by name; optional `tag` column with the step id     | Type conflicts on a column fail validation when the types are declared, else at runtime with a clear message        |
| `join`           | Hash join on one or more key pairs; `how`: `inner`, `left`, `full`                                 | Keys compared after normalisation (§4.4); many-to-many bounded by `maxRows`; name clashes get the step id as prefix |
| `lookup`         | Left join that requires at most one match per key (dimension enrichment)                           | Duplicate keys on the right → error (or `first` when declared)                                                      |
| `filter`         | Keep rows where `field` `op` value; ops `=`, `!=`, `<`, `<=`, `>`, `>=`, `in`, `not in`, `is null` | Values are literals or params; no expressions                                                                       |
| `aggregate`      | Group by fields; `count`, `sum`, `avg`, `min`, `max`, `first`, `last`                              | Mirrors Grafana's group-by transformation semantics                                                                 |
| `select`         | Pick, rename and order output fields                                                               | `output.fields` is shorthand for a final `select`                                                                   |
| `sort` / `limit` | Order by fields; cap rows                                                                          | Applied last; `limit` defaults to the connection's row limit                                                        |
| `timeseries`     | Long → wide conversion, as sql `format: time_series` (SQL-FR-06)                                   | Lets a pipeline feed time series panels and alert rules                                                             |

The first combine operator starts from its `left` (or the first step when omitted); each next
operator applies to the running result. Without `combine`, a pipeline returns the **last** step's
frame (useful for pure lookup chains).

### 4.4 Types and keys

- Keys are compared by **normalised value**: numbers by numeric value (`1` = `1.0` = `"1"` only
  when the field is declared `number`), strings exactly (case-sensitive unless
  `"caseInsensitive": true` on the join), times by instant. Nulls never match (SQL semantics).
- Column types come from each step's frame (declared `frame.fields` types for HTTP, column
  metadata for SQL). The validator checks declared types of join keys are compatible; the runtime
  checks the rest.
- Time joins (UC-5) on exact instants are allowed; tolerance/bucketed time joins are a follow-up
  (CMP-FR-12, P2).

### 4.5 Execution model (backend)

```
QueryData ──▶ resolve manifest (registry cache) ──▶ plan (validate params, build DAG)
          ──▶ run steps (bounded concurrency, shared deadline, ctx cancellation REL-FR-05)
                 ├─ http step → existing HTTP runtime for that service (host policy, limits)
                 └─ sql step  → existing SQL runtime for that service (bound params, read-only)
          ──▶ combine (in-memory, bounded) ──▶ one data frame (+ notices, + executed plan in meta)
```

- **No new runtimes**: steps call the existing `http` and `sql` runtimes through a
  `serviceRuntime` interface (`Run(ctx, query, vars) (*data.Frame, exchange, error)`), so every
  existing protection applies per step, and tests can inject fakes (TST-NFR-02).
- **Budgets** (all per pipeline query, configurable lower per connection):
  - steps ≤ 10; calls including fan-out ≤ 100; concurrency ≤ 4;
  - rows per step ≤ the connection's row limit (default 100 000, SQL-NFR-02);
  - rows after any join ≤ `maxRows` (default 100 000) — the join stops early with an error,
    it never allocates the full cross product;
  - total wall time ≤ the connection timeout (HTTP-NFR-01); each step gets the remaining budget.
- **Memory**: hash join builds on the smaller side; frames are columnar; the bound is
  (sum of step frames) + (output) ≤ 3 × the sum of step response sizes (SCL-NFR-02).
- **Determinism**: given the same step results the combine output is identical (stable sort,
  insertion-ordered hash maps), which makes golden tests and alert evaluation stable.
- **Error source (REL-FR-01)**: a step's failure keeps its source; a combine failure caused by
  data shape (type clash, duplicate lookup keys, row limit) is `downstream`; an engine bug is
  `plugin`.
- **Caching**: none in v1 beyond today's registry cache; per-step response caching is SCL-FR-04.

### 4.6 Validation

Both validators (Go and TypeScript, MAN-NFR-02, identical messages) check:

- services: keys, count, kind-specific rules reused from today per service;
- queries: exactly one of `request`, `sql`, `pipeline`; `service` exists and kind matches
  (`request` ↔ http, `sql` ↔ sql);
- pipelines: step ids unique; `query` refers to a leaf query; step references only to earlier
  steps (DAG, no cycles); every `${steps.x.*}` reference names a step and a field the step's query
  declares (when declared); combine operators reference known steps and fields; budgets within hard
  limits; required params of each step's query satisfied;
- data-flow declarations (§5.2) are present for every cross-service flow.

### 4.7 Breaking change detection (REG-FR-04)

Added rules: removing or renaming a service; changing a service's kind or driver; adding a
required connection field to a service; removing a query used as a step by a published pipeline;
changing a pipeline's output fields (removed/renamed/retyped). Adding a service is **breaking**
for existing connections only when the new service has no usable defaults (connections must be
updated before queries that use it can run): the publish dialog lists affected connections.

## 5. Security considerations

The security model of Entire today: manifest authors (`plugins:write`, org admins) are trusted to
describe services; connection editors (datasource write) supply endpoints and secrets; query users
(datasource query) can only pick declared queries and fill params. Composite manifests keep these
roles and add the following.

### 5.1 Threats and mitigations

| #   | Threat                                                                                                                                           | Mitigation                                                                                                                                                                                                             | Req        |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------- |
| T1  | **Cross-service exfiltration**: data read from an internal database is sent as a parameter to an external HTTP service.                          | Flows between services must be **declared** in the manifest (`flows`, §5.2), are shown in the editor and the publish review, and are part of breaking-change detection; undeclared flows fail validation.              | CMP-SEC-01 |
| T2  | **Secret confusion**: a credential of service A sent to service B.                                                                               | Secrets are namespaced per service; each service has its own client; auth is applied by the service's runtime only; redirects to another host drop auth (SEC-FR-07).                                                   | CMP-SEC-02 |
| T3  | **Confused deputy via connection URL**: a connection editor points an `input`-URL service at an attacker host to receive another service's data. | Host policy (SEC-FR-01) per service; services that **receive** declared flows must use `static` or `template` URLs unless the manifest opts in with `"acceptsFlowsFromInputUrl": true`, shown as a warning.            | CMP-SEC-03 |
| T4  | **SSRF via step output**: a value read from one API used to build the path/host of another request.                                              | Step outputs are data only: they can't change scheme, host or port (SEC-FR-03); path segments are encoded; host policy is re-checked after DNS on every request.                                                       | CMP-SEC-04 |
| T5  | **SQL injection via step output** (an HTTP response feeding a SQL step).                                                                         | Step outputs bind as parameters only (SQL-FR-03); identifiers can't come from step outputs (SQL-FR-04 identifier params excluded from flows).                                                                          | CMP-SEC-05 |
| T6  | **Resource exhaustion**: fan-out, many-to-many joins, huge unions.                                                                               | Hard budgets (§4.5) enforced before and during execution; join stops early; fan-out deduplicated and capped; per-connection concurrency (SCL-FR-03).                                                                   | CMP-SEC-06 |
| T7  | **Amplification against an upstream** (one dashboard refresh → 100 calls).                                                                       | Fan-out cap, concurrency cap, cancellation (REL-FR-05), and the metric `entire_pipeline_calls_total` so admins see it; future per-service rate limit (CMP-FR-14, P2).                                                  | CMP-SEC-06 |
| T8  | **Broader blast radius of one connection**: query access to one datasource now reads several systems.                                            | Documented as the explicit trade-off: one connection = one RBAC unit. Admins who need separate permissions keep separate connections (or wait for §9.2). The config editor lists every service the connection reaches. | CMP-SEC-07 |
| T9  | **Leaking data in errors and inspectors** across services.                                                                                       | Every message redacted with the secrets of all services; Test tab trace shows per-step request summaries with the same redaction as today (UI-FR-06, OBS-FR-05).                                                       | CMP-SEC-02 |
| T10 | **Manifest tampering** to add a flow silently.                                                                                                   | Registry writes are server-validated and audited (REG-FR-08, AUD-*); the publish summary lists added/changed flows as a separate, highlighted section.                                                                 | CMP-SEC-01 |

### 5.2 Declared data flows

```jsonc
"flows": [
  { "from": "support", "to": "billing", "fields": ["customerId"], "reason": "Look up the plan of each ticket's customer" },
  { "from": "support", "to": "crm",     "fields": ["customerId"] }
]
```

- A step whose params reference `steps.x` where `x` ran on service A and the step runs on
  service B requires a flow `A → B` listing the referenced fields. Flows within one service need
  no declaration.
- The editor renders flows as a small diagram (service boxes, arrows labelled with fields) in the
  Preview tab; the publish dialog lists new or widened flows under "Data flow changes".
- Flows are **audit records**: AUD-FR-01 change summaries include them.

### 5.3 Secrets and least privilege

- Each SQL service still runs read-only transactions and should use a read-only database user;
  Save & test warns per service where a write check exists (SQL-NFR-08/09).
- Each service declares only the auth types it needs (MAN-FR-18 per service).
- No new permissions for the app or the datasource; no access to other datasources' secrets.

## 6. UX

### 6.1 Manifest editor

- **Definition tab**: JSON editor stays the source of truth; the schema adds `services`,
  `service`, `pipeline`, `flows` with autocomplete and inline errors at their JSON pointer.
- **Preview tab** (rendered from the manifest):
  - **Services** section: one card per service (kind/driver badge, URL mode, auth types, fields).
  - **Data flow** diagram: services as nodes, declared flows as labelled arrows.
  - **Pipelines**: per pipeline a step graph (steps → combine chain → output fields).
- **Test tab**: running a pipeline shows a **trace**: one row per step (service, query, status,
  rows, duration, redacted request summary, expandable sample rows), then each combine step with
  its row count, then the result table. This is the main debugging tool for authors.
- **Connections tab**: per connection, which services are configured and healthy.
- Form-based editor (UI-FR-05) gets a "Services" list and a "Pipeline builder" later (P2); the
  JSON editor is enough for v1 authors, who are admins.

### 6.2 Connection config editor

- One collapsible section per service, titled with the service label and kind badge
  (`Support API · HTTP`, `CRM database · PostgreSQL`), containing exactly today's fields for that
  kind (URL, auth, TLS, fields; or host, database, user, TLS).
- Sections with missing required settings are expanded and marked; others collapsed.
- **Save & test** runs every service's health check concurrently and shows one line per service
  (`✓ Support API: connected` / `✗ CRM database: password authentication failed`); the overall
  status is error if any service fails, with a summary "2 of 3 services connected".
- A short, always-visible list "This connection reaches: support.example.com, billing.internal,
  crm-db.internal:5432" (T8).

### 6.3 Query editor

- Unchanged interaction: pick a query, fill params. Pipeline queries are labelled with a small
  "Combined" badge and a tooltip listing the services they read. Internal queries are hidden.
- Explore / query inspector: `executedQueryString` shows the plan
  (`pipeline ticketsWithPlanAndOwner: t(support GET /tickets) → p(billing GET /customers) → …`),
  and frame meta carries per-step summaries.

### 6.4 Sample workflow (author)

1. Create manifest `support-insights` from the "Composite" template (two HTTP services and one
   SQL service pre-filled).
2. Define leaf queries per service; test each in the Test tab against a connection.
3. Add the pipeline query; the validator reports the missing `flows` entry; add it.
4. Test the pipeline; inspect the trace; adjust join keys.
5. Publish: the dialog shows "New services: billing, crm", "Data flow changes: support →
   billing (customerId)", and which connections must add settings for the new services.

### 6.5 Sample workflow (connection admin)

1. New connection → pick `support-insights` → three sections appear.
2. Fill URL/token for Support, API key for Billing, host/user/password for CRM.
3. Save & test → per-service results.

### 6.6 Sample workflow (dashboard user / alert author)

1. Panel → datasource "Support insights (prod)" → query "Open tickets with plan and owner".
2. Alert rule on the same query: `count where plan = 'enterprise'` > 10 via a reduce/threshold
   expression. It works because the pipeline runs in the backend.

## 7. Observability, audit, reliability

- **Logs** (OBS-FR-01): one line per pipeline query plus one debug line per step, with `step`,
  `service`, `queryId`, rows, duration, status; never values.
- **Metrics** (OBS-FR-02, bounded labels): `entire_pipeline_steps_total{manifest,query,step,status_class,error_source}`,
  `entire_pipeline_calls_total{manifest,query,step}` (fan-out visibility),
  `entire_pipeline_rows{manifest,query,stage}` histogram. Labels come from the published manifest
  only (OBS-NFR-01).
- **Traces** (OBS-FR-03): a span per pipeline, per step, per upstream call, and per combine op.
- **Audit** (AUD-*): flows and services in the change summary; the executed plan in frame meta.
- **Reliability**: cancellation stops all steps (REL-FR-05); a panic in a combine op answers an
  error for that query only (REL-NFR-01); retries per step follow HTTP-NFR-04.

## 8. Testing strategy

- Go: table-driven tests per combine operator (golden frames), property tests (join of A with an
  empty frame; union is associative on schemas), fuzz tests for the pipeline validator and the
  `${steps.*}` reference parser (SEC-NFR-05), race tests for concurrent steps, budget tests
  (fan-out caps, many-to-many stop), cancellation tests.
- Shared fixtures: composite manifests valid/invalid with identical messages in Go and TS
  (MAN-NFR-02).
- Jest/RTL: config editor sections and per-service Save & test results; Test tab trace.
- e2e (`@grafana/plugin-e2e`): a composite sample manifest over the local mock API (TST-FR-05,
  two mock services on different loopback ports) + the dev PostgreSQL; create connection, test,
  run in Explore, alert-rule preview.
- Benchmarks: join of 100 k × 10 k rows under the memory bound (SCL-NFR-02).

## 9. Alternatives considered

### 9.1 Keep single-service manifests; combine with Grafana features only

Mixed datasource + transformations or server-side expressions.

- **Pro:** no new code; uses platform features.
- **Con:** transformations don't run for alerts/recording rules; expressions can't pass values
  from one query into another's params (UC-1, UC-3, UC-7 impossible); every dashboard repeats
  the composition; no single governed definition.

Decision: keep recommending these for ad-hoc combinations; composite manifests are for
combinations an organisation wants to define once.

### 9.2 Composite connections that reference existing connections (by datasource UID)

A composite manifest declares "slots" (`billing: requires a connection of manifest billing-api`),
and a composite connection binds each slot to an existing connection.

- **Pro:** reuses credentials and settings; per-connection RBAC could stay meaningful.
- **Con:** the plugin process cannot read another datasource's decrypted secrets, so it would have
  to call Grafana's `/api/ds/query` with a service account, which **bypasses the querying user's
  permissions** (privilege escalation) unless every call checks the user's access to each bound
  datasource (needs ID-token forwarding and an authz check per request). Doubles latency and
  couples Entire to Grafana's query API.

Decision: **deferred** to a follow-up RFC once Grafana exposes a safe on-behalf-of query path for
plugins. The `services` shape is designed so a service can later be "bound" instead of "embedded"
without changing queries or pipelines.

### 9.3 A general query language (SQL over all services, e.g. an embedded engine)

- **Pro:** maximum flexibility; familiar to SQL users.
- **Con:** large dependency and attack surface, unbounded resource use, hard to validate
  statically, harder to explain in a UI, overlaps Grafana SQL expressions.

Decision: rejected for v1. The closed operator set covers the use cases, validates statically and
is easy to render. If needed later, a pipeline's final step could hand frames to Grafana SQL
expressions rather than embedding an engine.

### 9.4 Scriptable pipelines (JavaScript/Starlark)

Rejected: code execution in the backend, sandboxing cost, review burden; contradicts "manifests
contain no code".

## 10. Pros and cons of the proposal

**Pros**

- One governed definition for multi-system data; dashboards and alerts get one query.
- Works in alerting and recorded queries (backend execution).
- Reuses every existing runtime protection per step; no new connector kinds.
- Declarative, statically validated, renderable (diagrams, traces).
- Backwards compatible: v1 manifests and connections untouched.

**Cons / risks**

- One connection becomes a wider permission unit (T8).
- More complex manifests; authors must understand joins and keys (mitigated by the Test trace,
  templates and docs).
- Higher upstream load per query (fan-out); mitigated by budgets and metrics.
- Larger settings per connection (more secrets in one datasource).
- Validator and schema grow; Go/TS parity effort (MAN-NFR-02).
- Settings-budget pressure on the registry (bigger manifests; REG-NFR-01, REG-FR-10).

## 11. Rollout plan

| Phase | Scope                                                                                                                                 | Requirements                    |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------- |
| 0     | RFC accepted; requirements and epic created                                                                                           | this PR                         |
| 1     | Schema v2 with `services` + migration of v1; validators; config editor sections; per-service Save & test; leaf queries name `service` | CMP-FR-01..04, CMP-FR-10        |
| 2     | Pipeline engine: steps, `distinct` refs, `union`, `join`, `lookup`, `select`, `limit`; flows; budgets; Test trace                     | CMP-FR-05..08, CMP-SEC-01..06   |
| 3     | `aggregate`, `filter`, `sort`, `timeseries`, fan-out `each`, `onError: skip` notices, metrics and spans                               | CMP-FR-09, CMP-FR-11, CMP-OBS-* |
| 4     | Form-based pipeline builder, time-tolerance joins, per-service rate limits, bound services (§9.2)                                     | CMP-FR-12..15 (P2)              |

Feature flag: composite manifests can be published only when the app setting
`features.compositeManifests` is on (default off until phase 2 ships), so partially implemented
phases never reach users.

## 12. Open questions

1. Should `services` keys be allowed to change via an explicit "rename" migration that rewrites
   connection settings, or stay immutable? (Proposal: immutable in v1.)
2. Default `maxValues` for `distinct` (100) and fan-out `maxCalls` (20): right for typical APIs?
3. Should a pipeline be allowed to call another pipeline (nesting) in v2?
4. Should flows be required between two **SQL** services on the same database host?
   (Proposal: yes; same rules for all services, simplest to reason about.)
5. Do we expose step frames as extra frames (debug mode) to dashboards, or only in the Test tab?
   (Proposal: Test tab and query inspector only.)

## 13. Review log

Filled in by the review round (§ appended below).
