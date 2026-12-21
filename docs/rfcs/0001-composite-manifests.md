# RFC 0001: Composite manifests — several services in one manifest, and pipeline queries that combine them

| Field          | Value                                                                                |
| -------------- | ------------------------------------------------------------------------------------ |
| Status         | Draft (revision 7, after review)                                                     |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                    |
| Created        | 2026-12-20                                                                           |
| Area           | manifest, registry, http, sql, ui, security, observability                           |
| Requirements   | [composite.md](../requirements/composite.md) (`CMP-*`, all `Proposed (RFC 0001)`)    |
| Depends on     | SEC-FR-09 (#60), HTTP-FR-07, SCL-FR-03, OBS-FR-03, REL-FR-03 / HTTP-NFR-04 (see §12) |
| Decision owner | Repository owner                                                                     |

## 1. Summary

Today a manifest describes **one service**, either an HTTP API (`kind: http`) or a database
(`kind: sql`), and a connection (a datasource of type `yesoreyeram-entire-datasource`) holds that
one service's settings and secrets.

This RFC proposes **composite manifests**:

- one manifest declares several named **services** (for example two HTTP APIs and a PostgreSQL
  database that belong to the same product);
- one connection holds the settings and secrets of all of them, each service isolated from the
  others;
- a new kind of query, the **pipeline query**, runs **steps** against those services, passes values
  from one step into the next as bound data, and **combines** the results (lookup, union, join,
  select, limit) into one data frame, **in the backend**.

Because the combination runs in the backend datasource, a pipeline query is an ordinary Grafana
query: it works in panels, Explore, **alert rules and recorded queries**, is governed by the
datasource's permissions, and is logged, traced, counted and audited like any Entire query.

## 2. Glossary

| Term               | Meaning                                                                                                       |
| ------------------ | ------------------------------------------------------------------------------------------------------------- |
| **Manifest**       | The published, declarative definition in the registry.                                                        |
| **Service**        | One upstream a manifest talks to: an HTTP API or a SQL database, with its own endpoint, auth, TLS and fields. |
| **Connection**     | One Grafana datasource instance of Entire; stores settings and secrets for every service of its manifest.     |
| **Leaf query**     | A query with a `request` (http service) or `sql` (sql service): what every query is today.                    |
| **Pipeline query** | A query with a `pipeline`: steps plus combine operators. Shown to users like any other query.                 |
| **Step**           | One run of a leaf query inside a pipeline (or several runs, with fan-out).                                    |
| **Combine op**     | One operator of the closed set (§5.4) applied to step results.                                                |
| **Flow**           | A declared movement of values from one service's step output into another service's request.                  |
| **Budget**         | A hard limit on a pipeline's steps, calls, bytes, rows or time.                                               |

## 3. Motivation

Real "datasources" in companies are rarely one API. For example:

- a SaaS **support API** returns tickets, a **billing API** returns each customer's plan, and an
  internal **PostgreSQL** table maps customers to account owners;
- a platform team keeps **inventory in a CMDB** (HTTP) and **usage in ClickHouse** (SQL), and wants
  "cost per owner" as one query;
- one endpoint lists deployments, another returns each deployment's status.

| Today's workaround                                          | Why it falls short                                                                                                                                            |
| ----------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Several connections + Grafana's **Mixed** datasource        | Users must know which connection serves which part; they get several frames, not one.                                                                         |
| **Transformations** (join by field, merge)                  | Run in the browser: not available to alert rules or recorded queries; every panel repeats the setup.                                                          |
| **Server-side expressions** (math, reduce, SQL expressions) | Combine frames of independent queries in the backend, but can't feed one query's output into another's parameters, and every panel or rule repeats the setup. |
| A custom datasource plugin                                  | What Entire exists to avoid.                                                                                                                                  |

Composite manifests let an author define the combination **once**, review and publish it, and give
dashboards, alerts and Explore a single query such as "Open tickets with plan and owner".

### Goals

1. A manifest can declare **1–8 services** of kind `http` or `sql`, each with its own endpoint,
   auth, TLS and connection fields.
2. One connection stores every service's settings and secrets, isolated per service; **Save & test**
   checks each.
3. **Pipeline queries** chain steps, pass values between them as bound data only, and combine the
   results with a small closed set of operators.
4. Fully **declarative**: no scripts, no expression language, no user code.
5. **Backwards compatible**: published v1 manifests and existing connections keep working, unchanged,
   with no data migration.
6. Every existing guarantee holds per step: host policy, bound SQL parameters, read-only SQL,
   redaction, limits, cancellation, error-source classification, audit.

### Non-goals

- Writes to any service (state-changing HTTP calls, SQL DML). Pipelines are meant to read only: for
  PostgreSQL, MySQL and ClickHouse the plugin enforces it (read-only transactions or read-only session
  settings, `pkg/sqlrun/sqlrun.go`); on **SQL Server**, which has no read-only transactions, statements
  run in a transaction that is always rolled back, but a batch that commits it itself is stopped only
  by a read-only database user, which the plugin can't verify (§6.4); for HTTP it can't be,
  because the plugin can't know what an endpoint does with a GET or POST. §5.3 restricts which HTTP
  methods a step may use, and §6.4 says the rest rests on the upstream and its credentials.
- A general query language over services.
- Referencing **other existing connections** by datasource UID (§10.2, deferred to a later RFC).
- Streaming or live queries; cross-org composition.
- Full outer joins, `aggregate`, `filter` and `sort` in the first release: Grafana SQL expressions
  over a pipeline query's result cover them until there is evidence of demand (§11, phase 4).

## 4. Use cases

| #    | Use case                   | Services                                | Pipeline shape                                                                  | Phase |
| ---- | -------------------------- | --------------------------------------- | ------------------------------------------------------------------------------- | ----- |
| UC-1 | Tickets with customer plan | `support` (http), `billing` (http)      | list tickets → **lookup** plan by `customerId` (one batched call) → one table   | 2     |
| UC-2 | Cost per owner             | `cmdb` (http), `usage` (sql/clickhouse) | two independent steps → **join** on `service` → aggregate with a SQL expression | 2     |
| UC-3 | Deployment health          | `deploy` (http), `status` (http)        | list deployments → **fan-out** one status call each (bounded) → lookup          | 3     |
| UC-4 | Multi-region API           | `eu` (http), `us` (http)                | same leaf query on both → **union** with a `region` tag column                  | 2     |
| UC-5 | Series with labels         | `metrics` (sql/postgres), `meta` (http) | series rows from SQL → lookup labels from HTTP on `host` → **timeseries**       | 3     |
| UC-6 | Alert on combined data     | any of the above                        | a pipeline query in an alert rule; runs in the backend                          | 2     |

Dependent dropdowns across services (formerly UC-7) need only `service` on a variable query; they
move to MAN-FR-14.

## 5. Proposal

### 5.1 Manifest shape and normalisation

`schemaVersion: 2` adds `services`. A v2 manifest has **either** the v1 top-level single-service
block (`kind`, `driver`, `url`, `auth`, `connection`, `health`) **or** `services`, never both.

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
      "hosts": ["https://billing.internal", "https://*.billing.internal"],
      "auth": { "types": ["apiKey"], "apiKey": { "in": "header", "name": "X-Api-Key" } },
    },
    "crm": { "kind": "sql", "driver": "postgres", "label": "CRM database", "hosts": ["crm-db.internal:5432"] },
  },
  "flows": [
    { "from": "support", "to": "billing", "fields": ["customerId"], "reason": "Plan of each ticket's customer" },
    { "from": "support", "to": "crm", "fields": ["customerId"], "reason": "Owner of each ticket's customer" },
  ],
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
      "internal": true,
      "params": [{ "key": "ids", "type": "multiselect", "required": true }],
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
      "internal": true,
      "params": [{ "key": "ids", "type": "multiselect", "required": true }],
      "sql": "SELECT customer_id::text AS \"customerId\", owner FROM accounts WHERE customer_id::text IN (${ids})",
      "columns": [
        { "name": "customerId", "type": "string" },
        { "name": "owner", "type": "string" },
      ],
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
          {
            "op": "lookup",
            "left": "t",
            "right": "p",
            "on": [{ "left": "customerId", "right": "customerId", "cast": "string" }],
          },
          { "op": "lookup", "right": "o", "on": [{ "left": "customerId", "right": "customerId", "cast": "string" }] },
          { "op": "select", "fields": ["id", "subject", "created", "plan", "owner"] },
        ],
      },
    },
  ],
}
```

Rules:

- **Service keys** match `^[a-z][a-z0-9-]{0,31}$`; at most **8** services. The key `default` is
  **reserved**: it names the single service of a v1-shaped manifest and is the only key that reads a
  connection's flat v1 settings.
- **Normalisation (both validators, MAN-NFR-02):** decoding turns either shape into one internal view,
  `services` with an accessor `Service(key)`. A v1-shaped manifest (v1, or v2 without `services`)
  becomes `services.default`. Storage is never rewritten; the editor shows and saves the shape the
  author wrote. `Compare` (breaking changes) compares normalised views, so converting a v1 manifest to
  `services` with its service under `default` reports no change to that service; the pins a conversion
  adds are judged as in §5.7.
- **Leaf queries** name their `service`; with one service it may be omitted. `request` requires an
  http service, `sql` a sql service. `internal: true` makes a leaf query **pipeline-only, enforced on the server**: a query that names an internal leaf directly is refused (403) for query users; only pipelines run it, and registry editors may run it from the Test tab (CMP-SEC-14). Hiding it in the query editor is a convenience, not the control.
- **SQL leaf queries used in flows or combine ops declare `columns`** (name and type). They are the
  query's contract: the validator checks references against them statically, and the runtime refuses
  results whose columns don't match (SQL-FR-12 still refuses `frame` on sql queries; `columns` is
  metadata, not a mapping). HTTP leaf queries used as steps declare `frame.fields` for the same reason
  (a step skipped for an empty driving set still has a schema); standalone http queries may still infer
  fields.
- **Pipeline queries** have `pipeline` and none of `service`, `request`, `sql`, `frame`. Steps refer to
  leaf queries of the same manifest. Pipelines can't call pipelines (v1), so the step graph is one
  level deep.
- **Pins (`hosts`, `networks`)**: `hosts` is a per-service allow-list of **origins**: scheme, host
  pattern and port (`https://billing.internal`, `https://*.billing.internal:8443`; the port defaults to
  the scheme's, `http` only where the admin's host policy allows it; for sql services, host pattern and
  port). A connection editor can therefore move a service neither to another host nor to another
  listener or scheme on a pinned host. Optional `networks` (CIDRs) constrain the addresses a pinned
  name may resolve to, checked at dial time after DNS, so a pinned name whose DNS answer points into a
  disallowed private range is refused. Both are enforced in addition to the admin's host policy
  (SEC-FR-01). In a manifest with `services`, every service that **holds secrets** (an auth type other than `none`, a `secret` connection field, a TLS client certificate and key, or any sql service) or **receives a flow** must be **pinned**: a `static` URL or `hosts`. There is no opt-out. A `static` URL pins its own origin: every request and redirect hop of that service goes only there (or to its `hosts` origins, if it has both). sql services pin with `hosts`, since they have no URL. **Minimum pin scope**, checked by both validators and again by the runtime: no bare `*`; a wildcard is a whole leftmost label with at least one label below a public suffix (`*.billing.internal` and `*.example.com` are accepted, `*.com`, `*.co.uk` and `*.internal` are refused; public suffix list with its default rule); **Entry syntax:** a `hosts` entry is either an **origin string** whose host is a name, a wildcard name or a single IP literal (`https://10.1.2.3:8443`, `https://[2001:db8::1]`; sql: `10.1.2.3:5432`), or a **CIDR object** `{ "cidr": "10.1.0.0/16", "scheme": "https", "port": 8443 }` (sql: `{ "cidr": "10.1.0.0/16", "port": 5432 }`; `scheme` and `port` default as for origin strings). A CIDR is never written inside a URL, where `/16` would read as a path: an origin string with a path, a `/` prefix, userinfo, a query or a fragment is a validation error. Go, TypeScript and the runtime share the parser through `destination.json` fixtures. IP literals and CIDR objects have a **prefix length of at least 16** (IPv4) or **at least 48** (IPv6): `{ "cidr": "10.1.0.0/16" }` and `{ "cidr": "10.1.2.0/24" }` are accepted, `10.0.0.0/8`, `0.0.0.0/0` and `::/0` are refused (a bare IP counts as `/32` or `/128`). `networks` only narrows, so it has no minimum. Only services without secrets and without inbound flows may stay unpinned (§6.2 T3–T4, §6.5). v1-shaped manifests keep today's behaviour.

### 5.2 Connection settings

```jsonc
// jsonData
{
  "manifest": "support-insights",
  "services": {
    "support": { "authType": "bearer" },
    "billing": { "url": "https://billing.internal", "authType": "apiKey" },
    "crm": { "host": "crm-db.internal", "port": 5432, "database": "crm", "username": "grafana_ro", "tlsMode": "verify-full" }
  },
  "timeout": 30
}
// secureJsonData: flat keys, each value encrypted by Grafana
{
  "services.support.token": "…",
  "services.billing.apiKey": "…",
  "services.crm.password": "…",
  "services.crm.tlsCACert": "…"
}
```

- **Lookup rule:** a service reads `jsonData.services[key]` and `secureJsonData["services.<key>.*"]`;
  for key `default` only, it falls back to today's flat keys and to the connection's top-level URL
  (`DataSourceInstanceSettings.URL`, where input-mode endpoints live today). Existing connections need
  no migration. The fallback is **per secret name and one-way**, recorded as durable state: the list
  `jsonData.services.default.migratedSecrets` names every secret that has moved. A name is added the
  first time `services.default.<name>` is saved, and never removed by a reset, so a reset namespaced
  secret (absent) is no longer confused with a never-migrated one. The runtime never reads a flat key
  whose name is listed, whatever `secureJsonFields` says, and the config editor also clears the flat key
  (`secureJsonFields[<name>] = false` with an empty value) in the same save. **API and provisioning
  saves** follow the same contract: the list is part of `jsonData`, the provisioned sample shows it, and
  Save & test warns when a flat secret is still stored next to a listed name ("legacy token still stored;
  remove it"). A client that replaces `jsonData` without the list re-enables its own legacy secret; that
  is a connection editor acting on their own credential, not a privilege boundary, and the warning makes
  it visible. So rotating a legacy token into `services.default.token` and later resetting it, from the
  UI, the API or a provisioning file, leaves no token, never the old one.
- **Per-service clients:** each http service gets its own `http.Client` built from **its own**
  namespaced TLS settings (CA, client certificate and key, server name); each sql service its own
  pool. The SDK's `HTTPClientOptions` reads only flat keys, so it is used for the `default` service
  only; other services build `httpclient.Options` from their namespaced fields. Flat TLS keys belong to the `default` service and keep working for it, so a converted v1 manifest (§7.4) changes nothing for existing connections (for example a provisioned `tlsSkipVerify`). They never apply to any other service, and a connection whose manifest has no `default` service refuses them (Save & test names the keys) rather than ignoring them.
- **Connection-wide settings:** timeout (today's `jsonData.timeout` in seconds, `pkg/models/settings.go`;
  no new key), row limit and response limit are per connection.
- **Secure socks proxy (PDC):** a connection-wide setting that applies to its **http services only**;
  sql services dial directly through the host-policy dialer, as today (SQL over PDC is a follow-up with
  its own tunnel design and tests). Through PDC, the proxy resolves names, so only the hostname check
  (§6.5 step 2) can run: a pinned http service on a PDC connection must pin by **hostname** (exact or
  wildcard) **without `networks`**; IP or CIDR entries in `hosts`, and any `networks`, can't be enforced
  there, so Save & test and every query **fail closed** for that service ("address pins can't be enforced
  through a proxy; pin by host name"). The same rule applies to every proxy an admin configures
  (`HTTPS_PROXY`, `HTTP_PROXY`). The editor says which services PDC applies to.
- **Pools:** with more than two sql services, each pool defaults to `maxOpenConns: 2` to bound
  connections per database across replicas.
- **Orphaned secrets:** secrets under service keys that the manifest doesn't declare are ignored by
  the runtime and listed in the config editor with a "Remove" action.
- **Retired service keys (defence in depth):** the registry keeps, per manifest, a durable list of
  **retired service keys**, never evicted with history and kept as a **tombstone** when the manifest is
  deleted (forced deletes included), so recreating the name inherits it. A manifest or **draft** with
  `services` that re-adds a retired key, or changes the kind or driver of an existing key, is
  **refused** when it is saved, published and resolved at runtime. **v1-shaped manifests are exempt**:
  their driver change stays today's confirmable breaking change (`pkg/manifest/compare.go`), as the
  compatibility goal promises, and a connection whose `default` service stores a binding still fails
  closed at runtime until a connection editor reconfirms (the binding's driver no longer matches). Registry editors can rewrite app settings, tombstones
  included, so this list is not the control and the RFC makes no promise that rests on it.
  **Retention:** because the lists share the registry's size budget (REG-NFR-01), they are bounded: an
  entry is only the key, kind and driver (≤ 64 bytes); each manifest keeps at most **64** retired keys and
  the registry at most **1 000** manifest tombstones, the oldest evicted first, each eviction written to
  the audit log. Eviction is safe because the binding, not the list, decides whether a credential is sent:
  a key re-added after its entry was evicted still matches no binding and fails closed. The registry-size
  tests (§12) include full lists; a churn test retires 100 keys and deletes 1 100 manifests and asserts
  the bounds.
- **Credentials are bound to their service in the connection.** The registry lists above live in app
  settings that registry editors can write directly, so they are defence in depth, not the control. Next
  to each service's secrets the connection stores a **binding**: manifest name, service key, kind,
  driver, approved destination (§6.5), the **approved auth placements** as values (auth types, which
  secret field goes to which declared position, and the header placements of secret connection fields),
  their **auth digest** (a SHA-256 over them, for a fast comparison) and, for flow receivers, the
  **approved inbound flows** with each flow's approved **source definition** (§6.3). No name or id kept in
  the registry is trusted as a service's identity, because registry editors can write all of it.
  **Binding compatibility** is one predicate, used for every request, draft and recreated service: the
  resolved service is compatible with its binding when its manifest name, service key, kind and driver are
  equal; its resolved origin is equal; its pinned origins and `networks` are equal to or a subset of the
  approved sets; its auth digest is equal; and every inbound flow a step uses is in the approved flows
  with at most the approved fields and an equal source digest (§6.3). Anything else, and only that, fails
  closed until a connection editor reconfirms; narrowing (fewer pins, added `networks`, fewer flow fields,
  a removed flow) stays compatible. Only a connection editor writes it, when saving that service's
  secrets or confirming it; saving other settings keeps it. The runtime sends a service's credentials only
  when the resolved service, published or draft, matches its binding, and otherwise refuses ("reconfigure
  Billing API on this connection"). Switching a connection to another manifest, re-adding a removed key,
  recreating a deleted manifest or re-kinding a key therefore never hands a stored secret to a
  destination or position its owner didn't approve (CMP-SEC-09, CMP-SEC-13). A service recreated after
  tombstones were removed is judged by the same predicate: it receives the credential only at the
  confirmed origin, within the confirmed pins and at the confirmed positions; anything the predicate
  rejects fails closed until a connection editor reconfirms. Narrowing cases (a pin removed, `networks`
  added) are in CMP-SEC-09 and CMP-SEC-13.
- **Flow receivers are bound to a destination too.** The binding of every service that receives a flow,
  anonymous ones included, holds its approved destination (resolved origin, pins, `networks`), and the
  planner sends flow values to it only when the predicate above holds. A registry editor who repoints an
  anonymous receiver (a new static URL, a widened pin, a template that renders another host) while
  keeping its approved flows gets "Data flow support → billing isn't approved for this destination" (403,
  downstream) until a connection editor confirms, direct registry writes included (CMP-SEC-01).
- **Where the binding lives:** `jsonData.services.<key>.binding`
  (`{ manifest, service, kind, driver, destination, auth, authDigest, inboundFlows }`, no secret values), writable only with
  `datasources:write`, which registry editors without it can't use. **Provisioned connections** declare
  the same object in their provisioning file; a server admin writing the file is the connection editor
  for it. Startup provisioning writes what the file says, so a provisioned composite connection whose
  file lacks a binding stays blocked (Save & test names the missing binding and shows the object to
  add); it never inherits one confirmed in the UI and lost on restart. The provisioned sample (§9)
  ships with its binding.
- **A binding, once written, is enforced whatever the manifest's shape.** The v1 compatibility
  exception (no binding needed) applies only to connections that have never stored one. A revision or
  draft that turns a converted manifest back into the v1 shape still resolves to `default`, and the
  runtime checks `default`'s binding as before, so reverting the shape can't skip destination
  confirmation.
- **Protected connections.** A connection that stores a binding for any service is **protected**, and
  every composite protection follows the connection, not the manifest's shape: frame-value redaction,
  secret-placement enforcement (§6.5), the 8-character secret minimum and the
  proxy rule (§6.5 step 5) apply to every query on it, even when a revision or draft is v1-shaped. The
  binding is written only by connection editors, so a registry editor can't turn the protections off by
  reverting the shape. Wherever this RFC says "manifests with `services`" for one of these protections,
  it means "manifests with `services`, and protected connections". Tested with canary secrets: a
  converted, bound connection whose manifest reverts to v1 shape still redacts an echoed credential and
  still refuses a secret field placed in a path.

### 5.3 Pipeline steps

- A step is `{ id, query, params, each?, eachAs?, maxCalls?, maxValues?, onError?, onErrorInAlerts?, onTruncate?, timeout? }`.
  **Step ids** match `^[a-z][a-zA-Z0-9_]{0,31}$` (no dots, so `steps.<id>.<kind>.<field>` splits
  unambiguously); field names used in references may not contain `.`. **Reserved template roots:**
  `each` and `steps` can't be param keys of a pipeline or of a leaf query used as a step, and a
  connection field can't be named `steps`, so `${each}` and `${steps.…}` never collide with a param. `params` are templates over the
  pipeline's params, the **step's own service's** connection fields, the time range, and step outputs:
  - `${steps.<id>.distinct.<field>}`: the distinct non-null values of a field, as a multi-value, at
    most `maxValues` (default 100, hard limit 1 000); more fails the step with a budget error.
  - `${steps.<id>.first.<field>}`: the first row's value. A leaf query may declare
    `"orderBy": ["created"]`, naming declared fields, to state that its rows come sorted (for sql, the
    author's `ORDER BY`; for http, the API's documented order). It is metadata, not a sort the plugin
    applies. Both validators warn on every `first` whose source query has no `orderBy`, for http and
    sql alike, so the warning depends only on the manifest.
- **Empty driving input:** the **empty string** counts as no value: `distinct` sets and `each` sets
  leave out null and `""`, and a `first` value that is null or `""` is empty. When a referenced `distinct`
  set is empty, a `first` source has zero rows or an empty value, or an `each` set is empty, the dependent
  step **does not run** and yields zero rows with the declared schema (no `?id=` request, and no omitted
  filter, that an API or database might read as "all"). **Filters can't disappear in rendering:** today's
  renderer drops an empty query value (`addQueryValue` in `pkg/plugin/runtime.go` skips `""`), so after
  rendering the planner checks every query value, path segment, body value and SQL parameter that a step
  reference fills: if any of them rendered empty or was dropped, the step fails ("step p's filter ids
  rendered empty", 400, downstream) and makes no call. Tests cover http and sql steps, a `distinct` set
  of only `""`, a `first` value `""`, and an optional receiving param.
- **Fan-out (phase 3):** `each: "<step>.<field>"` runs the step once per distinct value of that field.
  In the step's `params`, `${each}` is the current value, typed as the field; a step with `each` must
  use it, and it is valid nowhere else. UC-3: `{ "id": "s", "query": "status", "each": "d.id", "params":
{ "id": "${each}" } }` over a leaf query with `"request": { "path": "/status/${id}" }`. At most
  `maxCalls` calls (default 20, never more than what remains of the pipeline's calls budget): a larger
  driving set fails the step with `budget=calls` **before any call**, never by dropping values. Fan-out
  calls share the pipeline's single concurrency cap of 4 in-flight calls (§5.5) with every other step,
  so two fan-out steps never run 8 calls at once. The editor recommends batching through a multi-value param whenever the API allows it.
- **Fan-out driving column:** the step's output gets the driving value as its **first column**, named
  after the driving field (`id` for `each: "d.id"`) or `eachAs` when set, typed as that field is
  declared in the source step's schema. A name that collides with a declared field of the step's query
  is a validation error asking for `eachAs`. The column is part of the step's static schema, so it is
  there with zero rows when the driving set is empty, and UC-3 joins on it:
  `{ "op": "lookup", "left": "d", "right": "s", "on": [{ "left": "id", "right": "id", "cast": "string" }] }`.
- **HTTP methods in steps:** the manifest allows GET and POST (`pkg/manifest/request_rules.go`), and
  POST is often a search API but may change state. A leaf query used as a step with `method: POST`
  must declare `"safe": true`, the author's statement that the call doesn't change state, shown in the
  Preview and the publish review; fan-out (`each`) steps must use GET. This narrows what pipelines,
  alerts and fan-out can send; it can't prove an endpoint is read-only (§6.4).
- **Data only:** step outputs reach SQL only as bound parameters (never identifiers), and HTTP only as
  encoded path segments, query values or JSON body values. **JSON bodies: one renderer for every query.**
  On `mvp`, SEC-FR-10 (#67) already renders every JSON request body by position
  (`manifest.RenderJSONBody` in `pkg/manifest/jsonbody.go`, `renderBody` in `pkg/plugin/runtime.go`), and
  this RFC adopts its rules unchanged, for every manifest shape, every connection, standalone leaves and
  pipeline steps alike (so a single-service or v1-shaped v2 pipeline on an unprotected connection is
  covered too): a placeholder **inside a JSON string** (`{"q": "id:${id}"}`, keys included) is inserted as
  JSON-string-escaped text (a multi-value as today's comma-separated text); a placeholder that is a
  **whole value** (`{"ids": ${ids}}`) is serialised as JSON; a placeholder right after a backslash, or a
  template that isn't valid JSON with each whole-value placeholder read as `null`, is a validation error in
  both validators (`ErrBodyTemplate`, checked again at run time for manifests written straight into app
  settings); the rendered body must parse. A value can therefore never close a string or add a member.
  Composite manifests add only the **types of step values** at whole-value positions: a step output keeps
  its declared type, so a number is written from its exact source text (`json.Number`), a time as an
  RFC 3339 string, a boolean as a boolean, a multi-value (`distinct`) as a JSON array of those, null as
  `null`. Authors who want a typed array write `{"ids": ${ids}}`; `{"ids": "${ids}"}` stays one string, as
  on `mvp`. Step values, like params, never change scheme, host or port, never
  fill auth positions, and are refused in headers when they contain control characters. A value that
  contains any service's secret or derived form (the redaction set, T11) is never passed on: the
  pipeline fails ("a value from step t contains a credential", 400, downstream), so an upstream that
  echoes its credential into a flow field can't hand it to another service.
- **How values are matched against secrets** (flow values here, frame values in §6.5): case-sensitive
  substring match against every secret and derived form, of **every form** of the value: the raw source
  text as it arrived (the JSON token, or the driver's text for SQL values), the **decoded** string (JSON
  escapes such as `\u0065` resolved, so `"abcd\u0065fgh"` is matched as `abcdefgh`), and for numbers the
  **canonical decimal text** of the exact value (`json.Number` parsed as an exact rational, written without
  exponent or trailing zeros, so `1.2345678e7` and `12345678.0` are matched as `12345678`). A numeric API
  key `12345678` mapped to a number is therefore caught however the upstream writes it. **Bounded work:**
  before any rational is built, the token is scanned and the length of its canonical text computed from
  the digit count and the exponent (parsed with an overflow check): when it would exceed **128
  characters**, the number is not expanded and **fails closed**, since it can't be checked: a flow value
  fails the pipeline ("a number from step t is too long to check", 400, downstream), and a frame cell
  becomes null with a notice. This applies to standalone leaves from phase 1, outside any pipeline memory
  budget. Tests: `1e100000`, `1e-100000`, an exponent that overflows int64, and a 200-digit integer all
  fail closed in bounded time and memory; `1.2345678e7` is still matched. A substring rule makes false positives possible, and they are kept on purpose: a
  credential appearing inside data is treated as an echo. To keep them rare and to close the opposite
  leak, manifests with `services` **refuse secrets shorter than 8 characters** from **phase 1**, together
  with frame-value redaction (CMP-SEC-02), so no connection is ever accepted and then broken by a later
  phase (Save & test and every query: "Billing API's API key is too short to protect; use at least 8 characters"), the stricter
  option of AUTH-NFR-06 (#63). A false positive fails the pipeline (400, downstream): the query returns
  an error, never no data, and an alert rule on it goes to the state its **execution-error policy**
  chooses (§5.8). Tests: a value `acme-key-42` with secret `acme-key` fails; a value that merely shares a
  prefix with an 8-character secret passes; a numeric echo is caught, written plainly, as `1.2345678e7`
  and as `12345678.0`; a JSON-escaped echo (`"acme\u002dkey"`) is caught.
- **Draft runs** apply to every step: a draft pipeline runs draft leaf queries.
- **Leaf results in pipelines** must be exactly one table-shaped frame; `format: time_series` leaf
  queries are refused as steps (only the final `timeseries` op produces wide series).
- **Truncation fails:** a step that hits a row or response limit fails the pipeline (a silently
  truncated join gives wrong results, and wrong alert results), unless the step declares `"onTruncate": "keep"`, which adds a warning notice. In **alert and recording rule** evaluation truncation always fails; there is no override, because a missing row can resolve an alert.
- **`onError`:** `fail` (default) or `skip` (zero rows with the declared schema, a warning notice
  naming the step and service, `custom.partial: true`). In **alert and recording rule** evaluation
  (`FromAlert`), `skip` becomes `fail` unless the step declares `"onErrorInAlerts": "skip"`; the
  validator warns about `skip`, because alert authors can't see the manifest.

### 5.4 Combine operators

A closed set of pure functions over frames, applied in order to the running result (starting from the
first op's `left`, or the first step). Without `combine` a pipeline returns its last step's frame.

| Op                                           | Meaning                                                                                       | Phase |
| -------------------------------------------- | --------------------------------------------------------------------------------------------- | ----- |
| `lookup`                                     | Left join that allows at most one right row per key; duplicate right keys fail.               | 2     |
| `join`                                       | Hash join, `how`: `inner` or `left`; many-to-many allowed within the row budget.              | 2     |
| `union`                                      | Stack rows of several steps; columns aligned by name; optional `tag` column with the step id. | 2     |
| `select`                                     | Pick, rename and order fields.                                                                | 2     |
| `limit`                                      | Keep the first N rows (default: the connection's row limit).                                  | 2     |
| `timeseries`                                 | Long → wide conversion with labels, as sql `format: time_series` (SQL-FR-06); always last.    | 3     |
| `join` `full`, `filter`, `aggregate`, `sort` | Deferred; use a Grafana SQL expression over the pipeline query meanwhile.                     | 4     |

**Arguments** (both validators check them; unknown properties are errors):

| Op               | Shape                                                                       | Defaults and rules                                                                                                                                                                                                            |
| ---------------- | --------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `lookup`, `join` | `{ op, left?, right, on: [{ left, right, cast, caseInsensitive? }], how? }` | `left` defaults to the running result and is allowed only on the first op; `how` (`join` only): `inner` (default) or `left`; `on` has 1–4 pairs.                                                                              |
| `union`          | `{ op, inputs: [stepId, …], tag? }`                                         | As the first op, `inputs` has ≥ 2 steps; later, the running result comes first, then `inputs` in order. `tag` names a string column holding each row's step id (the running result's rows get the first op's `left`, or `$`). |
| `select`         | `{ op, fields: ["id", { "name": "plan", "as": "customerPlan" }, …] }`       | Output has exactly these fields in this order; `as` renames; an unknown or duplicated output name is an error.                                                                                                                |
| `limit`          | `{ op, n? }`                                                                | `n` from 1 to the connection's row limit; default the connection's row limit.                                                                                                                                                 |
| `timeseries`     | `{ op, time, values?: [..], labels?: [..] }`                                | `time` names a time field; `values` default to every numeric field; `labels` default to every string field; always last.                                                                                                      |

**Semantics** (each row of these tables is a golden test):

| Topic           | Rule                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| --------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Key cast        | Each key pair declares `cast`: `string`, `number` or `time`. HTTP fields are often strings and SQL columns int64, so the cast is explicit, never guessed.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `string` cast   | Numbers format as shortest decimal (`123`, `1.5`); times as RFC 3339 UTC with ms; booleans `true`/`false`; comparison exact, `caseInsensitive: true` folds Unicode case.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `number` cast   | int64 compared exactly; float64 compared by value; int64 beyond ±2^53 compared as int64 when both sides are int64, else refused (precision); NaN never matches; strings parse or the row fails the cast (error, with the count of failing rows). HTTP step results and flow values are decoded precision-preserving (`json.Number`), so a large integer from an API stays exact; a number that can't be held exactly is refused, never rounded (golden HTTP → SQL case `9007199254740993`). SQL steps likewise: MySQL, SQL Server and ClickHouse convert DECIMAL to float64 today (`decimalToFloat` in `pkg/sqlrun`); in pipeline steps DECIMAL columns are read from the driver's exact text and converted to the declared `columns` type (`string` keeps the text; `number` becomes int64 when integral and within range, float64 only when exact, otherwise the step fails), never through float64 first (golden DECIMAL(20,0) join with `12345678901234567891`). |
| `time` cast     | Normalised to UTC, truncated to milliseconds.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| Nulls           | Null keys never match (SQL semantics).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| Name collisions | Names in the running result never change. A non-key field of the right step whose name already exists in the running result is renamed to `<right step id>.<field>`; the key column appears once, under the left name. Names are computed statically from declared fields, so validation knows what `select` may use. If any output names are still duplicated (for example the running result already has `p.plan`), the op fails with an error naming them; golden cases for chained lookups and pre-prefixed fields.                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| Union types     | Widening: int64 + float64 → float64 only when every int64 value is within ±2^53; otherwise an error naming the column (no silent precision loss, golden case `9007199254740993`); any type + null → nullable; string with number, time or bool → error naming the column and steps. Missing columns become null.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| Order           | Output order is the left input's order, then right rows in input order (stable). Determinism: identical step results give byte-identical frames regardless of which step finished first.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| Frame meta      | `executedQueryString` is the redacted plan (≤ 4 KiB); `custom.steps[]` per step: id, service, outcome, rows, durationMs, calls; notices concatenated (≤ 20).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |

### 5.5 Execution model

```
QueryData ─▶ resolve manifest (registry cache) ─▶ plan: validate params, check flows, build DAG
          ─▶ run steps: concurrent where independent, bounded, shared deadline, cancellation causes
                 ├─ http step ─▶ serviceRuntime(http) for that service: host policy, hosts, limits
                 └─ sql step  ─▶ serviceRuntime(sql)  for that service: bound params, read-only
          ─▶ combine (in memory, bounded) ─▶ one frame + notices + plan in meta
```

- **Refactor first (phase 1, no behaviour change):** extract today's inline HTTP path
  (`Datasource.query`) and SQL path (`sqlQuery`) into `serviceRuntime.Run(ctx, query, vars, draft)
(stepResult{Frame, Exchange}, error)` where the error carries its source, and keep per-service state
  (`settings`, client or pool, secrets) in a map keyed by service. Single-service queries then run
  through the same interface, and tests inject fake runtimes (TST-NFR-02).
- **Flow enforcement at runtime:** the planner refuses any step whose references aren't covered by a
  declared flow, even if the manifest reached the registry without the app's validation (the
  registry lives in app settings, which `plugins:write` holders can write directly). A declared flow is
  not proof of review: a registry editor can write a new flow and a pipeline that uses it straight into
  app settings. So the planner also requires each flow a step uses to be in the **receiving service's
  binding** (`inboundFlows`, §5.2, §6.3), which only a connection editor writes, **with the same source
  digest** (§6.3): a flow that is new, widened (an added field) or whose source definition changed (the
  source query, its field mappings or any upstream step) relative to the binding is refused ("Data flow
  support → billing (customerId) isn't approved on this connection", 403, downstream) until a connection
  editor confirms it, and so is a flow whose receiver's destination no longer matches its binding (§5.2).
- **Budgets** per pipeline query. A step sets `maxCalls` and `maxValues`; a pipeline sets `"budgets":
{ "calls", "values", "upstreamMiB", "stepRows", "opRows", "memoryMiB" }`; a connection sets the same
  keys in `jsonData.pipelineBudgets`. All are positive integers and optional. **Precedence:** the
  connection's value, or the table's default when the connection leaves it unset, is the **ceiling**;
  the pipeline and the step can only lower it, and an unset pipeline or step level adds no constraint:
  `effective = min(hard limit, connection ?? default, pipeline ?? ∞, step ?? ∞)`. So a pipeline asking for
  60 calls gets 30 on a connection that sets nothing, and 60 only when a connection editor has raised the
  connection's `calls` to at least 60; a manifest can never raise a budget above what the connection
  allows. A step's `maxCalls` defaults to 20 (fan-out) and is then capped the same way, by what remains of
  the pipeline's calls. A value above the hard limit is a validation error (manifest) or a Save & test
  error (connection). Precedence cases (each level set or unset, a pipeline above the connection's value)
  are golden tests (CMP-FR-08, CMP-FR-11). Steps and concurrency are fixed; time is set by step `timeout` only. Rows per step are
  also capped by the connection's row limit, which is the `limit` op's default.

| Budget                                                                        | Default                                   | Hard limit                              |
| ----------------------------------------------------------------------------- | ----------------------------------------- | --------------------------------------- |
| Steps                                                                         | 10                                        | 10                                      |
| Calls (every upstream request or SQL statement, fan-out and retries included) | 30                                        | 100                                     |
| Concurrency (in-flight upstream calls of the pipeline, fan-out included)      | 4                                         | 4                                       |
| `distinct` values                                                             | 100                                       | 1 000                                   |
| Upstream bytes (all steps)                                                    | 64 MiB                                    | 64 MiB                                  |
| Rows per step                                                                 | min(50 000, the connection's row limit)   | min(50 000, the connection's row limit) |
| Rows after each combine op                                                    | 100 000                                   | 100 000                                 |
| Estimated working set                                                         | 128 MiB                                   | 256 MiB                                 |
| Wall time                                                                     | min(connection timeout, request deadline) | —                                       |

The working set is estimated incrementally and includes **every intermediate allocation**: raw response bodies (counted as they are read, before decoding), decoded JSON (estimated at a bound measured by benchmark, checked **before** decoding each body), frames and join tables. A frame field counts its **allocated capacity** × element size, plus, for pointer vectors (today's builder makes `[]*string`, `[]*float64`, `[]*time.Time`, `pkg/plugin/runtime.go`), each non-null cell's pointed-to value rounded up to Go's allocation size class (a `*string` cell is an 8-byte pointer, a 16-byte string header and its bytes, each in its own size class), plus a measured per-allocation overhead; crossing it fails with `budget=memory`. Bodies are read only while the budget allows, so concurrent steps can't overshoot it together. Object-heavy responses and **short-string-heavy frames** (100 000 rows × 10 one-character string fields, where headers dominate) are part of the CMP-NFR-02 tests, each checked against measured heap. A join stops as soon as its
output would exceed the row budget; it never builds the full product.

- **SQL steps are counted as bytes arrive.** A SQL driver can allocate a large cell or a decompressed
  block before a completed row reaches the pipeline (today's reader passes only a timeout and a row
  limit, `pkg/sqlrun/sqlrun.go`). SQL services already dial through the plugin's host-policy dialer
  (SQL-NFR-06), so in pipeline steps that dialer wraps the connection in a **counting reader** that
  charges every byte read (below TLS) to the pipeline's upstream-bytes budget and, multiplied by the
  driver's measured allocation factor, to the working set, and fails the read (closing the connection,
  `budget=bytes` or `budget=memory`) **before** the driver receives data past the budget. Protocol
  compression, which would let a small read expand, is **turned off** for pipeline steps (MySQL
  `compress=false`, ClickHouse `compress=none`; PostgreSQL and SQL Server don't compress); where a driver
  offers a packet or block limit it is set to the remaining budget (MySQL `maxAllowedPacket`, ClickHouse
  `max_block_size`). Scanned cells are then counted row by row as for HTTP. CMP-NFR-02 adds an oversized
  cell (a 200 MiB text value) and a wide row per driver in the CI databases, each failing with the budget
  error while measured heap stays within the budget.
- **One process-wide memory pool.** The per-pipeline budget bounds one query; concurrent pipelines
  reserve their working set from a **shared pool** per plugin process, default **1 GiB**, set by the
  server admin (`pipeline_memory_mib` in the plugin's `grafana.ini` section, read once per process). Every
  increment of the estimate reserves from the pool before allocating and is released when the query
  ends; when the pool can't cover an increment, the query fails at once with `budget=process_memory`
  (503, plugin), never waiting, so total pipeline memory stays within the pool however many pipelines
  run. Tests: 20 concurrent pipelines of 128 MiB each on a 512 MiB pool: the pool's high-water mark
  never exceeds 512 MiB, failures carry `budget=process_memory`, and every reservation is released
  (`-race`, goleak).

**Concurrency** is one semaphore per pipeline query: every upstream HTTP request and SQL statement,
fan-out calls and retries included, takes a slot, so at most 4 calls are in flight whatever the number of
steps. Each call also counts against the per-connection limiter (SCL-FR-03), so many pipelines can't
multiply load. Tests count in-flight calls at the mock API (`/__stats`) with two fan-out steps.

- **Calls per minute (CMP-FR-14, phase 2):** ships with pipelines, before pipeline queries can be
  published or evaluated by alert rules (flag `pipelines`), so repeated rule evaluation is rate-bounded
  from the first release; a per-connection rate budget on pipeline upstream calls,
  fan-out and retries included. Default **600 calls per minute**, hard limit **6 000**, set lower or
  higher (up to the hard limit) only by a connection editor in `jsonData.pipelineBudgets.callsPerMinute`.
  Enforced as a token bucket per connection **per replica** (capacity = the budget, refilled at budget/60
  per second): replicas share no state, so a cluster of N replicas allows up to N × the budget, which the
  docs state and the bundled dashboard shows. A step reserves its calls before starting (a fan-out step
  all of its driving values), so a step never starts and then stops halfway; when the bucket can't cover
  it, the pipeline fails with `budget=rate` (429, downstream) and makes no call. Tests: a fake clock
  checks refill and the reservation, and concurrent pipelines on one connection never exceed the
  bucket together (`-race`).

- **Time:** a step may declare `timeout` (≤ the remaining budget). A step isn't started when less than
  500 ms of the budget remains: it fails with "budget exhausted before step p" (504, downstream).
  Timeout messages name the budget that fired, not the connection timeout.
- **Cancellation (REL-FR-05):** steps run in an errgroup with `context.WithCancelCause`; causes are
  `callerCancelled` (answer 499, as today), `siblingFailed` (other steps reported as `aborted`, not as
  failures) and `budgetExhausted` (504). `skip` steps never cancel siblings. Fan-out cancels remaining
  calls.
- **Retries (when HTTP-NFR-04 lands):** count against `calls` and the deadline; at most 10 % of a
  pipeline's calls may be retries; fan-out calls retry only on 429/503 with `Retry-After`. **Reservation
  and refund:** a step's reservation (calls budget and rate bucket alike) is its calls plus its **retry
  allowance**, `ceil(10 % × its calls)` capped by what remains of the pipeline's retry share, all taken
  before the step starts; retries of every call of the step, fan-out included, draw only from that
  allowance, under the pipeline's concurrency semaphore. When the allowance is used up, a failing call is
  not retried and returns its own error (the step's `onError` applies); it never reserves more mid-step
  and never fails with `budget=rate` halfway. When the step ends (success, failure or cancellation),
  unused calls and retries are refunded to the pipeline's calls budget and to the bucket, never above the
  bucket's capacity. Tests with a fake clock and the mock API's `/fail` and `/__stats`: a fan-out of 20
  calls with 2 retries reserved, 5 failing calls (2 retried, 3 returning their error), concurrent with a
  second pipeline on the same connection; the bucket and calls budget are never exceeded, and unused
  reservations are refunded (`-race`).
- **Error source and status (REL-FR-01):** `plugin` if any non-skipped step or the engine failed with
  a plugin error, else `downstream`. Status, mutually exclusive and tested one by one: caller cancel → 499; plugin error → 503; `budget=time` → 504 (downstream); `budget=rate` → 429 (downstream); `budget=process_memory` (the shared pool, §5.5) → 503 (plugin); every other budget (`steps`, `calls`, `values`, `bytes`, `rows`, `join_rows`, `memory`) → 400 (downstream), the message naming the budget; data shape (cast failure, duplicate lookup key, union type clash, duplicate output names, a step filter rendered empty, a credential or a number too long to check in a flow value) → 400 (downstream); any other failure → the status and error source the first failed step's leaf query returns on its own today (an upstream HTTP or database error, a host-policy or pin refusal, 403). The message names the first **failed** (not aborted) step in plan order and lists the other failed and aborted steps by id. With fail-fast cancellation, which independent steps fail can depend on timing; the rule makes the message deterministic for a given set of failures, and tests cover both completion orders.
- **No caching** beyond today's registry cache; per-step caching is SCL-FR-04.

### 5.6 Validation

Both validators, identical messages, every error with its JSON pointer (MAN-FR-11):

- shape: v1 block xor `services`; keys, count, reserved `default`; per-service kind rules reused;
- queries: at most one of `request`, `sql`, `pipeline`; an http query without any of them keeps today's meaning (GET of the base URL, `HTTPRequest()`), a sql query needs `sql`; `service` exists and matches the kind;
  leaf queries used as steps declare their schema (`columns` for sql, `frame.fields` for http);
- pipelines: unique step ids; steps refer to leaf queries; references only to earlier steps (acyclic);
  each `${steps.x.*}` and `each` names a step and a field its query declares (`frame.fields` or
  `columns`); required params of each step's query are provided; combine ops refer to known steps and
  fields; budgets within hard limits; `timeseries` only last;
- flows: every cross-service reference (`distinct`, `first`, `each`) is covered by a flow whose
  `fields` include the field; every service that holds secrets or receives a flow is pinned (`static` URL or `hosts`), within the minimum pin scope (§5.1);
- warnings (shown, not blocking): `skip` steps, `first` without ordering.

### 5.7 Breaking changes (REG-FR-04)

Refused (manifests with `services` only): re-adding a retired service key, or changing a key's kind or
driver (§5.2). In a v1-shaped manifest a driver change stays breaking, as today.

Breaking: removing a service; adding a required connection field to a service; making a public leaf
query `internal` (panels and rules that call it get 403, CMP-SEC-14); removing a leaf query used as a
step, or changing its **contract** (adding a required param, removing or retyping a param a step
passes, removing or retyping a declared field or column a pipeline uses); removing, renaming or
retyping a pipeline's output field; a **credential destination change** (a changed static URL, URL mode
or URL template, or widened `hosts` or `networks`), shown highlighted with the connections that must
confirm before their credentials are sent again (CMP-SEC-13); an **auth-definition change** of a
service that holds secrets (an auth type added or removed, a secret moved to another declared position,
a secret field's header placement changed), because it changes the service's auth digest and every bound
connection stops sending that credential until a connection editor confirms the new placement (§6.5),
shown highlighted with the bound connections it affects; and, from phase 2 (CMP-FR-10), a **new or widened
flow** into a service, a **flow-source change** (any change to the source definition a flow's approval
covers: the source leaf query's `request`, `sql`, `frame`, `columns` or `params`, the mapping of a
flowing field, or any step upstream of the flow and its query), and a **destination change of a flow
receiver**, anonymous ones included, for the same reason: every bound connection stops sending that
flow's values until a connection editor confirms (§6.3). Converting a manifest whose connections
hold secrets is one: each such connection confirms once (§6.5). Changing only the implementation
(request path or query, SQL text, frame paths) of a leaf query that feeds **no** flow is not breaking.

**Narrowing a destination** (removing `hosts` entries, adding `networks`, or adding the first pin, as
Convert to multi-service does): `Compare`, which sees manifests only (Go and TS fixtures), reports it as
narrowing; the server's publish check then looks up the manifest's connections (as REG-FR-06 does) and
marks it **breaking** when any connection's endpoint falls outside, naming those connections, and
otherwise lists it. **Conversion is classified on its own:** when any of the manifest's connections
holds secrets for the converted service and has no binding yet, the publish is **breaking** even if
every endpoint is inside the pins, because those connections stop sending credentials (and their alerts
fail) until a connection admin confirms; the dialog names them. The dialog also warns that connections
holding a secret **shorter than 8 characters** will fail once converted (§5.3) and need the secret
rotated: the app can't read other connections' secrets, so it can't say which ones; each such connection
shows the "too short" error in Save & test and in the confirmation, before anything is sent.

Also listed in the publish dialog and the audit record (§6.3), each with its classification:

- **Services** (phase 1, not breaking): added services (queries that use them fail on connections
  without their settings, with "configure Billing API on this connection") and the hosts reached.
- **Data flow changes** (phase 2, **breaking** as above), highlighted: added or widened flows, flow-source
  changes and flow-receiver destination changes, each naming the bound connections that must confirm,
  because an alias, a path or a param can change what a flow carries. Removed or narrowed flows are
  listed and not breaking. The listing is the reviewer's view; the classification comes from the
  breaking rules above, so `composite_compare.json` and the publish check share one rule.

### 5.8 Feature flag

`features.compositeManifests` in the app settings: `off` (default), `services`, `pipelines`. It gates **publishing** only, checked by the server-side publish (not only the UI): with the flag `off`, no new `schemaVersion: 2` manifest of **either** shape can be published, and the editor's templates stay at version 1; with `services`, `schemaVersion: 2` manifests may be published only when no query has a `pipeline`, in **either** shape (a v1-shaped v2 manifest with a pipeline query is refused too), so a phase-1 replica never meets a pipeline it can't run; `pipelines` allows both. Server-side publish tests cover every flag value with both shapes, with and without a pipeline query. The runtime always executes
what is published, so turning the flag off never breaks a published manifest. Replicas must be upgraded before the flag is turned on, because an older replica refuses
`schemaVersion: 2` (documented in the upgrade notes).

**Emergency disable.** Because the flag is publish-only, a faulty published pipeline is stopped with a
separate runtime switch: the app setting `disabledQueries` lists objects `{ "manifest": "a/b", "query":
"c" }` (omitting `query` disables the whole manifest; legacy manifest names and query ids may contain `/`,
so a `manifest/query` string would be ambiguous) that the backend refuses to run, matched exactly on both
values, with "disabled by an administrator" (503, plugin), within the
registry's 30 s refresh. The list has its own freshness limit, separate from the registry's 10-minute
stale copy (REG-NFR-03): when it hasn't been read for 60 s, every **pipeline query** and every query of a manifest with `services` fails
closed ("can't confirm this query is enabled", 503, plugin), so a single-service v2 pipeline is covered too; v1-shaped leaf queries keep today's stale
behaviour (§14, question 6). A disabled query returns an **error**, never no data. What an alert rule
then shows is decided by the rule's **execution-error policy** (`execErrState`): `Error` (Grafana's
default) or `Alerting` keep the rule from resolving, but a rule configured with `OK` resolves on an
error. The docs and the disable action therefore say so and recommend `Error` or `Alerting` for rules
on Entire queries. An integration test evaluates a real rule with
the default policy against a disabled query and asserts the Error state. Rolling back is restoring the previous revision (REG-FR-05), which also
re-triggers destination confirmation if it changes a destination. **Limitation:** a revision that
needs a service key retired since (§5.2) can't be restored, because re-adding a retired key is refused.
The recovery is: disable the faulty queries (`disabledQueries`) at once, then publish a revision that
adds the service back under a **new** key and points the queries at it; connection admins configure
the new service (its secrets are entered again, since none carry over). The restore action says so
when it refuses.

## 6. Security considerations

Roles stay as today: **manifest authors** (`plugins:write`, org admins) describe services and flows;
**connection editors** (`datasources:write`) supply endpoints and secrets; **query users**
(`datasources:query`) pick declared queries and fill params. Composite manifests add the threats below.

### 6.1 Prerequisite: drafts are for registry editors only

Any user who can query a connection can today send `"draft": true` and run the unpublished draft
(SEC-FR-09, #60). With composite manifests a draft could add services, flows and fan-out that the publish
review never saw. **SEC-FR-09 must ship before phase 1**: drafts run only for registry editors, never without a
user, never from alerting.

### 6.2 Threats and mitigations

| #   | Threat                                                                                                                               | Mitigation                                                                                                                                                                                                                                                                                                                                          | Req                    |
| --- | ------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------- |
| T1  | **Cross-service exfiltration**: internal data sent to another service.                                                               | Declared flows (§6.3), validated statically and enforced by the planner at runtime only when approved in the receiving service's binding by a connection editor, with the approved source definition and receiver destination; shown in the Preview and publish review; recorded in the audit summary (advisory: direct registry writes skip both). | CMP-SEC-01             |
| T2  | **Secret confusion**: service A's credential sent to service B.                                                                      | Secrets namespaced per service; auth applied by the service's own runtime; cross-host redirects drop auth (SEC-FR-07); templates may only use their own service's connection fields.                                                                                                                                                                | CMP-SEC-02, CMP-SEC-10 |
| T3  | **Receiver repointed** by a connection editor (`input` URL, `template` URL from `${config.*}`, or any SQL host) to an attacker host. | Every service that holds secrets or receives flows must be pinned (`static` URL or `hosts`), enforced before sending and at dial time after DNS, for http and sql alike; no opt-out.                                                                                                                                                                | CMP-SEC-03             |
| T4  | **Secrets follow a changed endpoint**: an editor changes a service's URL or host and keeps its stored secret.                        | Per-service `hosts` is the enforceable control; the config editor offers to clear a secret when its endpoint changes (an aid, not a control). Documented: write access to a composite connection can send **every** service's secret elsewhere unless each service has a static URL or `hosts`.                                                     | CMP-SEC-03, CMP-SEC-07 |
| T5  | **SSRF via step output**.                                                                                                            | Step outputs can't change scheme, host or port (SEC-FR-03); host policy and `hosts` checked after DNS on every request and redirect.                                                                                                                                                                                                                | CMP-SEC-04             |
| T6  | **SQL injection via step output**.                                                                                                   | Bound parameters only (SQL-FR-03); never identifiers (SQL-FR-04).                                                                                                                                                                                                                                                                                   | CMP-SEC-05             |
| T7  | **Header injection via step output**.                                                                                                | Values with control characters are refused in headers; step outputs never fill auth positions (AUTH-NFR-03).                                                                                                                                                                                                                                        | CMP-SEC-10             |
| T8  | **Resource exhaustion** (fan-out, many-to-many joins, big unions).                                                                   | Budgets (§5.5) checked before and during execution; incremental memory estimate; joins stop early; per-connection limiter.                                                                                                                                                                                                                          | CMP-SEC-06             |
| T9  | **Upstream amplification**, worst unattended in alert rules evaluated every interval.                                                | Calls budget, concurrency, cancellation, retry budget; `entire_pipeline_calls_total`; per-connection calls-per-minute budget (600 per minute by default, per replica, §5.5; CMP-FR-14, P1, phase 2 with pipelines).                                                                                                                                 | CMP-SEC-06, CMP-FR-14  |
| T10 | **Wider blast radius**: query access to one connection reads several systems.                                                        | Explicit trade-off: one connection = one permission unit. The config editor lists every host the connection reaches; docs say so. Separate permissions need separate connections (or §10.2 later).                                                                                                                                                  | CMP-SEC-07             |
| T11 | **Leaks across services** in errors, inspector and logs.                                                                             | One redaction set built from every service's secrets **and their derived forms** (base64 basic-auth value, tokens); per-step summaries redacted as today; a test puts service A's secret into service B's error.                                                                                                                                    | CMP-SEC-02             |
| T12 | **A flow carries other data than its name says** (`SELECT password_hash AS "customerId"`).                                           | Each approved flow is bound to its source definition's digest (source query, field mappings, upstream steps): any change, direct registry writes included, stops the flow until a connection editor reconfirms (§6.3); also listed under Data flow changes and in the audit record (§5.7).                                                          | CMP-SEC-01             |
| T13 | **Orphaned or resurrected secrets**.                                                                                                 | Secrets of undeclared services are ignored; re-adding a retired key, or changing a key's kind or driver, is refused (tombstones survive deletion); the connection's per-service binding keeps a stored secret from any service it wasn't entered for (§5.2).                                                                                        | CMP-SEC-09             |
| T14 | **Fail-open alerts**: a skipped enrichment step makes a condition false.                                                             | `skip` becomes `fail` in alert evaluation unless the step opts in (§5.3); partial results are marked and counted.                                                                                                                                                                                                                                   | CMP-REL-03             |
| T15 | **Recording rules copy joined data** into a TSDB with other access rules.                                                            | Documented: a recording rule over a pipeline query is a data sink; the docs ask authors to consider it.                                                                                                                                                                                                                                             | CMP-SEC-07             |
| T16 | **Unreviewed drafts** (§6.1).                                                                                                        | SEC-FR-09.                                                                                                                                                                                                                                                                                                                                          | CMP-SEC-08             |

### 6.3 Declared flows

- A step on service B that references output of a step on service A (through `distinct`, `first` or
  `each`) requires a flow `A → B` listing each referenced field. Flows inside one service need none.
- The Preview tab lists flows as a table; the publish dialog lists new or widened flows, and changes to
  flow sources, in a warning `Alert` titled **Data flow changes**.
- The audit line of a publish (AUD-FR-04) records `servicesAdded`, `servicesRemoved`, `hostsReached`
  and `destinationsChanged` (phase 1), and `flowsAdded`, `flowsWidened`, `flowsRemoved` and
  `flowSourcesChanged` (phase 2) as structured fields.
- **Review and audit are advisory; approval is the control.** The publish dialog and the audit line run
  on the app's publish path. A `plugins:write` holder can write a new flow and a pipeline that uses it
  straight into app settings, skipping both, so neither governs a transfer. What does: each flow
  receiver's binding in the connection (§5.2) holds its **approved inbound flows**, written only by a
  connection editor, and the planner refuses a step whose flow is missing from it, wider than it, or fed
  by a source definition it doesn't approve (§5.5).
- **Approval covers what a flow carries, not only its field names (T12).** Renaming a column is enough
  to change a flow's content (`SELECT customer_id AS "customerId"` → `SELECT password_hash AS
"customerId"`), so each approved flow is stored as `{ from, fields, reason, sources: [{ digest,
definition }] }`. A **source definition** is everything that decides the values a step reference
  receives: the reference itself (`distinct`, `first` or `each`, and the field); the source step (its
  query id, `params` templates and `each`) and, transitively, every step upstream of it; each of those
  steps' leaf query definitions in full (`service`, `request` or `sql`, `frame` including every field's
  `path`, `columns`, `params`, `orderBy`, `safe`); and the source services' kind, driver and resolved
  destination. It is canonicalised (Go and TS share the canonical form through `flow_source.json`
  fixtures: sorted keys, JSON whitespace removed, SQL and path text kept byte for byte) and hashed with
  SHA-256 into the **source digest**. The binding keeps the canonical definition next to the digest so
  the confirmation can show approved and proposed side by side. One flow may have several approved
  sources (two pipelines using it); a pipeline whose source digest isn't among them is refused. So a new
  flow, a widened flow, **any change to a flow's source definition**, and a change of the receiver's
  destination (§5.2) are all breaking (§5.7): every connection confirms them once in the config editor
  (§7.2), which shows the source query, its field mappings, the upstream steps and the reason, approved
  and proposed side by side. Removing or narrowing a flow, or removing a pipeline, needs no
  confirmation. Every flow receiver, with or without secrets, has a binding for this. Tests write each
  change straight into app settings (the `password_hash AS "customerId"` alias, a changed frame `path`,
  a changed upstream step's params, a different upstream query, a repointed anonymous receiver) and
  assert that the receiving fake upstream records no request until a connection editor confirms
  (CMP-SEC-01). The confirmation can't judge what a source query means, only show it: approving it is
  the connection editor's decision (§14, question 11).

### 6.4 Least privilege

Each sql service keeps read-only transactions and needs a read-only user; Save & test warns per
service as today on SQL Server (SQL-NFR-08) and ClickHouse (SQL-NFR-09). **SQL Server limitation:**
`rollbackOnly` (`pkg/sqlrun/sqlrun.go`) rolls back the statement's transaction, but a batch that
issues its own `COMMIT` keeps its writes when the user can write; only a read-only login prevents
that. The RFC therefore does not claim SQL Server pipelines are write-proof: docs and the per-service
Save & test warning say the guarantee depends on the credential. Each service declares only the
auth types it needs. HTTP services have no equivalent of a read-only transaction: whether a GET or a
`safe` POST changes state depends on the upstream (§5.3). Least privilege therefore means read-only API
credentials for every http service used by pipelines and alerts; the config editor and docs say so. No new permissions for the app or the datasource; no access to other datasources.
Nothing relies on `PluginContext.User` during alert evaluation.

### 6.5 SSRF and credential boundaries at a glance

**Who controls which boundary.** Each layer can only narrow what the layer above allows.

| Layer          | Who                                                  | Controls                                                                                           | Where it is stored                                                       | Can't do                                                         |
| -------------- | ---------------------------------------------------- | -------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------ | ---------------------------------------------------------------- |
| 1. Host policy | Grafana **server admin**                             | Allowed and denied hosts and CIDRs, internal-network exemptions, plain http (SEC-FR-01, SEC-FR-02) | `grafana.ini` / `GF_PLUGIN_*`, read once per process                     | —                                                                |
| 2. Manifest    | **Registry editor** (org admin), reviewed at publish | Services, their URL mode, `hosts` pins, auth types and where auth goes, flows                      | App settings (registry), audited (AUD-*)                                 | Widen layer 1                                                    |
| 3. Connection  | **Connection editor** (`datasources:write`)          | Each service's endpoint within its `hosts` pin, each service's secrets                             | Datasource `jsonData`; secrets in `secureJsonData`, encrypted by Grafana | Widen layers 1–2; read secrets back (Grafana never returns them) |
| 4. Query       | **Query user** (`datasources:query`)                 | Which declared query, its params                                                                   | The query                                                                | Change any endpoint, see any secret, run drafts (SEC-FR-09)      |

**How SSRF is stopped at runtime**, for every request of every step, http and sql alike:

1. **Build:** scheme, host and port come only from the service's configured endpoint. Params,
   connection fields and step outputs are encoded as data into path segments, query values or JSON
   body values; they can't change scheme, host or port (SEC-FR-03, CMP-SEC-04). Paths can't contain
   `..`, `?`, `#` or `\` (MAN-FR-17).
2. **Before sending:** the request's hostname and scheme are checked against the **effective
   policy** = admin host policy ∩ the service's `hosts` (CMP-SEC-11). Refused requests fail with 403
   naming the host and rule.
3. **When dialing:** the plugin resolves the name itself and connects only to an address the
   effective policy allows, after the built-in deny list (loopback, link-local and cloud metadata,
   unspecified, multicast; IPv4-mapped and NAT64 forms unwrapped). The checked address is the address
   connected to, so DNS rebinding can't get through. SQL services dial through the same dialer
   (SQL-NFR-06), including SQL Server and Azure gateway redirects, which are followed only to the approved
   destination (below).
4. **Redirects:** at most 3; each hop is a new request and goes through steps 2–3 again; https can't
   downgrade to http; a redirect to another origin drops auth headers and any header carrying a
   secret, and is refused if its URL carries a secret (SEC-FR-07, AUTH-NFR-02). Every hop is also checked against the service's pin (its `hosts`, or its static URL's origin), and a request that carries **flow values** never follows a redirect to another origin (a 307/308 would replay its body there), even to a host the pin allows.
5. **Through a proxy** (an admin's `HTTPS_PROXY` or `HTTP_PROXY`, or PDC for http services), the proxy resolves the name, so only step 2 applies. A service whose pin needs address checks (IP or CIDR entries, or `networks`) fails closed behind a proxy (§5.2); hostname pins are enforced. The **admin's** address rules (denied CIDRs, the built-in metadata and loopback deny list) can't be checked by the plugin either, because a pinned name may resolve, at the proxy, to a denied address. So in manifests with `services` (and on protected connections, §5.2), **every** proxied http service, anonymous ones included, is sent through a proxy only when the server admin states that the proxy enforces an equivalent address policy (`proxy_enforces_address_policy = true` in the plugin's `grafana.ini` section, read once per process); otherwise it **fails closed** ("this proxy can't be checked against the host policy", 403, plugin). An anonymous service with no inbound flows is included because the proxy may resolve its name to an admin-denied address the plugin's early lookup didn't see; tested with an anonymous service behind each proxy kind. Before using the proxy the plugin also resolves the name itself and refuses denied answers, as a best-effort early refusal, not the control. v1-shaped manifests keep today's behaviour.

**How credentials are isolated.**

- **At rest:** Grafana encrypts `secureJsonData`; each secret is stored under its service's key
  (`services.<key>.<name>`). Grafana never returns secrets to the browser, and Entire's resources never
  return them either.
- **In the process:** each service's decrypted secrets live only in that service's state
  (`serviceState`), next to its own client or pool. A service's runtime receives **only its own**
  state; template rendering for a step sees only its own service's connection fields (CMP-SEC-10), so
  code can't hand service A's credential to service B by construction, not by convention (CMP-SEC-12).
  That guarantee covers the code paths; a credential an upstream echoes into its data is caught by the
  flow-value check (§5.3) and by frame redaction (below).
- **Placement:** auth is applied by the service's runtime after the URL is built, only in the positions
  the manifest declares (header, basic auth, API-key header or query param). Secret connection fields may appear only in **request headers** that the field declares
  (`"placement": {"headers": ["X-Tenant-Key"]}`), never in the path, the query string or the body; auth
  values only where the manifest's `auth` block puts them. This is AUTH-NFR-03, made a **phase-1
  prerequisite** and enforced for every leaf query of a manifest with `services` and every query on a
  protected connection (§5.2), so reverting a bound connection's manifest to the v1 shape doesn't
  re-allow a secret in a path; other v1-shaped manifests keep today's behaviour with a validator
  warning. Negative tests cover path, header, query and body.
  Step outputs never fill auth positions. **Step `params` may not reference secret connection fields**
  at all: a value from `${config.apiSecret}` in a param would reach the leaf's path, query or body
  through `${x}` and bypass the header-only rule. The validator rejects such a reference in any step's
  `params`, and runtime planning refuses it again before rendering (for manifests written straight into
  app settings); secret fields reach a request only through the leaf's own declared header placement
  (CMP-SEC-10).
- **Binding to a host:** a secret is sent only to its service's own origin; cross-origin redirects drop
  it (step 4). Because a connection editor can repoint an endpoint and keep its stored secret, the
  enforceable binding is the manifest's `hosts` pin (or a `static` URL): a repointed endpoint outside
  the pin fails at steps 2–3 **before any credential is sent**. In composite manifests every service that holds secrets must be pinned, so every credential is bound to hosts the registry editor chose. Only v1-shaped manifests, kept as they are for compatibility, trust write access to the connection with its secrets, as every Grafana datasource does; the config editor and docs say so (CMP-SEC-07).
- **In output:** every error, log line, span attribute, frame meta and inspector view is redacted with
  the secrets of **all** services and their derived forms (CMP-SEC-02); connection-scoped log lines go
  through a redacting logger (AUTH-NFR-05, a phase-1 prerequisite), so a new log call can't leak one.
  For manifests with `services`, and on every protected connection whatever the manifest's shape (§5.2), **frame values** are redacted too (matched on their source text, §5.3, so numbers are covered; a non-string cell that matches becomes null): a value in any returned frame
  (leaf, step or combined result, Test tab and drafts included) that contains a secret or derived form
  becomes `[redacted]`, with a notice, so an echo endpoint (httpbin's `/headers`) can't show a registry
  editor a connection's credential. **Names are checked too:** frame names, field names (including
  names inferred from response object keys for standalone http leaves, `inferFields` in
  `pkg/plugin/runtime.go`), display names and labels that come from upstream data are matched the same
  way; a matching name is replaced by `redacted_<n>` (unique within the frame) and a label value by
  `[redacted]`, with a notice, so `{"abcdefgh":"ok"}` can't show credential `abcdefgh` as a column
  header. **Body previews and error snippets** (the inspector's response preview, upstream error bodies
  quoted in messages) get the same decoded-string and exact-number checks as frame values, applied to the
  whole text **before truncation**, so neither `acme\u002dkey-42` nor a secret cut at the truncation point
  slips through; a preview that is JSON but can't be decoded within its size limit, or that holds a
  number too long to check (§5.3), is suppressed ("preview hidden: can't be checked for credentials").
  A credential an upstream returns transformed (hashed, reversed)
  can't be detected; which upstreams to trust is what the pin decides. v1-shaped manifests on
  unprotected connections keep today's behaviour (§14, question 7). Pipeline steps record HTTP span URLs and URL-bearing error messages with
  scheme, host and path template only (`/status/{id}?ids=…`), never the param or step-output values that
  filled them.
- **Who may run what:** drafts run only for registry editors (SEC-FR-09); alert evaluation never relies
  on a user. Destination confirmation (next point) is an explicit **approval step** by someone with
  `datasources:write`, not separation of duties: with Grafana's default roles an org admin is both
  registry editor and connection editor and can confirm their own change. Independent credential owners
  need custom roles with non-overlapping permissions (`plugins:write` without `datasources:write`),
  which the registry honours once REG-NFR-06 is done.
- **Destination changes need confirmation (CMP-SEC-13).** For each service that holds secrets, the
  connection's binding (§5.2) holds the **approved destination** as values, not a hash: the **resolved
  origin** the service uses on this connection (the static URL's, the rendered template URL's or the
  input URL's origin, or the SQL host and port) and the normalised sets of its pinned origins and
  `networks`, and its **approved auth placements** (§5.2). If a published revision **or a draft** changes
  the auth placements (the auth digest no longer matches), the runtime refuses that service's credentials
  in the same way, and the confirmation shows the approved and the proposed placements side by side. If a
  published revision **or a draft** changes the resolved origin (a new static URL, or a
  template that renders another host, even inside an unchanged wildcard pin) or widens the pins or
  `networks` (a new origin, scheme or port), the runtime **refuses to send that service's credentials**
  until a connection editor confirms the new destination for that connection ("Billing API's destination
  changed in revision 7; a connection admin must confirm", §7.2); draft runs never send credentials to an
  unconfirmed destination. The check runs in the backend on every request, so it also holds for
  manifests written straight into app settings. A narrower destination (same resolved origin, subsets of
  the approved sets) needs no confirmation. Go and TS share the normalisation (case, default ports,
  IDNA, canonical CIDRs) through `destination.json` fixtures. "Holds secrets" includes TLS client
  certificates, so an mTLS-only service (auth `none`) must be pinned and confirmed too; Save & test
  refuses an unpinned one.
  **Existing connections** have no stored approval, and nothing in the registry can stand in for one:
  registry editors can write app settings directly, so a stored history could be forged, backdated or
  rolled back to approve an attacker's origin. The approval therefore comes only from the connection.
  v1-shaped manifests keep today's behaviour; the first time a connection's secret-holding service runs
  under a manifest with `services` (after Convert to multi-service or a manifest switch), a connection
  editor confirms its destination once (no secret is re-entered), and until then its credentials aren't
  sent. Tested with canary secrets: a malicious draft, a widened pin, a template change inside a wildcard
  pin, a subset narrowing, and a converted legacy connection before and after confirmation.
- **Client certificates stay with their origin.** A service with a TLS client certificate never follows
  a cross-origin redirect. Its certificate is only in a TLS configuration bound to one checked target: a
  transport per pinned origin, with `ServerName` set from it, and a round tripper that refuses any request
  whose origin isn't its transport's. There is no shared `GetClientCertificate` callback (Go's
  `CertificateRequestInfo` doesn't carry the server name). Through a proxy (PDC, `HTTPS_PROXY`) the TLS
  session inside the tunnel uses the same per-origin configuration. SQL driver redirects (SQL Server
  routing, Azure gateways) are covered by the next point. Tested with two HTTPS servers where the
  second asks for a client certificate, direct and through a proxy.
- **SQL routing stays on the approved destination.** For every sql service that holds secrets, a
  driver redirect is followed only to the approved host and port in the connection's binding, or to a
  routing target a connection editor approved in the same binding (`destination.routingTargets`, each
  inside the pin); a target that is merely inside a wildcard pin is refused before the login packet or
  client certificate is sent ("SQL Server routed this connection to X; a connection admin must approve
  it"). Tested with a fake TDS server that redirects inside and outside the approved targets.

## 7. UX

Built from `@grafana/ui` components only; no custom graph renderer.

### 7.1 Manifest editor

- **Definition tab:** the JSON editor stays the source of truth; the shared schema (Go and TS) covers
  every property this RFC adds, with autocomplete and errors at their pointer: `services` (with `hosts`,
  `networks`), `service`, `internal`, `safe`, `orderBy`, `columns`, secret-field `placement`, `flows`,
  `pipeline` (steps with `each`, `eachAs`, `maxCalls`, `maxValues`, `onError`, `onErrorInAlerts`,
  `onTruncate`, `timeout`; `combine`; `budgets`). Since undeclared properties are rejected, each has a
  valid and an invalid case in the Go and TS fixtures (§9). A **Convert to multi-service** action rewrites a v1-shaped manifest to `services` with the existing
  service under the locked key `default` (label editable) and sets `"service": "default"` on every leaf
  query, which a second service makes required. Because services that hold secrets must be
  pinned, conversion **proposes pins** from the endpoints of the manifest's existing connections (shown
  to the registry editor, who can edit them) and lists any connection whose endpoint the chosen pins
  exclude. Excluded connections are breaking (§5.7); connections whose `default` service holds secrets
  confirm its destination once before their credentials are sent (§6.5); the publish dialog lists both. Hidden for read-only users (UI-FR-11).
- **Preview tab:**
  - **Services:** one `Card` per service: label, kind and driver `Badge`, URL mode, `hosts`, auth types,
    fields.
  - **Data flows:** a table (From → To with `Icon name="arrow-right"`, fields, reason). Text, so it is
    accessible and fits 1280 px.
  - **Pipelines:** an ordered list of `Card`s: steps (service, query, "uses customerId from t"), then
    the combine chain, then output fields.
  - Services without pipelines: an `EmptyState` linking to the docs and the composite template.
- **Test tab:** a pipeline run shows a **trace** as an `InteractiveTable` with expandable rows: one row
  per step (id, service `Badge`, query, status `Badge`, rows, ms, calls) and one per combine op (op, rows
  in → out). An expanded row shows today's `RequestDetails` and the first 10 rows; a failed step's row
  opens automatically with an `Alert`. The result table follows. While running: "Running 3 steps…" with
  Cancel (no fake per-step progress). The query `Combobox` groups Combined, Queries and Internal.
- **Connections tab / Connections page:** a **Services** column ("2 of 3 configured", warning `Badge`)
  replaces Calls and Auth for composite manifests; the manifests grid shows "3 services" with a tooltip.

### 7.2 Connection config editor

- One `ControlledCollapse` per service. Header: label, kind `Badge`, status `Badge` ("Connected",
  "Failed", "Not configured"; text and icon, never colour only), host truncated with a tooltip
  (UI-NFR-07). Body: today's HTTP or SQL field set, unchanged, with ids and test ids namespaced per
  service.
- Sections with missing required settings, or failing their last test, open automatically; a service
  added by a new manifest revision opens with a **New** `Badge`.
- **Save & test this service** button per section: it saves the connection first (settings, secrets
  and, when the editor confirms it, the service's binding), then calls a resource that tests that one
  service with the saved settings, because resource calls only see persisted settings and secrets are
  never sent in a resource body. Its result shows as an `Alert` inside the section. A service whose
  destination isn't confirmed shows the confirmation instead of testing.
- **Save & test** runs every service's health check concurrently (≤ 10 s each, inside Grafana's health
  timeout). Grafana renders only a message and details, so the message is "2 of 3 services connected",
  `details` lists one line per service, and `JSONDetails` carries
  `[{service, kind, status: ok|failed|not_configured, errorSource, durationMs}]` for automation.
- Above the sections: an info `Alert` "This connection reaches: support.example.com, billing.internal,
  crm-db.internal:5432", with hosts as wrapping text. In a section that receives a flow, a warning
  `Alert`: "Data from Support API (customerId) is sent to this service."
- **Binding changed:** in a section whose binding doesn't match (CMP-SEC-13), a warning `Alert` shows
  what changed, approved and proposed side by side: the destination (resolved origin, pins, `networks`),
  the auth placements (auth types, which secret goes to which header, query param or basic auth) and the
  inbound flows (source service, fields, reason, and each source definition: the source query, its
  field mappings and the upstream steps, as a text diff), each changed part highlighted, with a **Confirm
  service** button for users with `datasources:write`; confirming saves the binding (§5.2) and the next
  query sends credentials and flow values again. Others see "a connection admin must confirm". An
  auth-only or flow-only change uses the same flow. Destination and auth confirmation ship in phase 1
  (CMP-UI-01); the inbound-flow part ships with pipelines in phase 2 (CMP-UI-02).
- **Orphaned settings:** "Settings for services this manifest no longer has" with Remove.
- **Draft services:** registry editors can show a draft revision's services in the config editor, to
  configure and test a new service before it is published.

### 7.3 Query editor and panels

- Pipeline queries appear in a separate **Combined** group in the query `Combobox`, with the option
  description "Combines Support API, Billing API". Internal queries are hidden.
- A step failure in a panel names the step, the service label and, for unconfigured services, "ask a
  connection admin to configure Billing API" (with a settings link for users who can edit).
- Partial results (`skip`) show Grafana's warning notice on the panel.

### 7.4 Sample workflows

**Author:** create `support-insights` from the Composite template → write and test each leaf query
→ add the pipeline; the validator asks for the missing flow and `columns` → add them → test; read the
trace → publish: the dialog lists the new services, the flows under Data flow changes, and the
connections that must configure the new services.

**Connection admin:** new connection → choose `support-insights` → three sections → fill each → Save &
test this service per section → Save & test: "3 of 3 services connected".

**Dashboard user / alert author:** panel → query "Open tickets with plan and owner". Alert rule on the
same query with a reduce/threshold expression: it works because the pipeline runs in the backend; a
failing billing API makes the query return an error, never no data, and with the recommended
execution-error policy (`Error`, Grafana's default, or `Alerting`) the rule doesn't silently resolve
(§5.8).

**Migrating a single-service manifest:** Definition → Convert to multi-service → review the proposed
pins → add `billing` → publish: the dialog lists connections outside the pins and those whose `default`
service must confirm its destination once, and warns that secrets under 8 characters must be rotated; v1 execution is unchanged until this publish. Existing
connections show Billing API as New and "Not configured", and a connection admin confirms the default
service's destination.

## 8. Observability, audit, reliability

- **Existing metrics** (`entire_requests_total`, `entire_request_duration_seconds`,
  `entire_response_bytes`) keep one observation per Grafana query: a pipeline counts once, so the SLO
  numerator stays correct. No new labels on them.
- **New per-service family** (v1 connections report `service="default"`):
  `entire_service_requests_total{manifest,service,status_class,error_source}`,
  `entire_service_request_duration_seconds{manifest,service}`,
  `entire_service_response_bytes{manifest,service}`, `entire_service_retries_total{manifest,service}`.
- **Pipeline metrics** (fixed enums, counters only, no per-step histograms):
  `entire_pipeline_steps_total{manifest,service,outcome=ok|failed|skipped|aborted}` (no `query` or `step` label),
  `entire_pipeline_calls_total{manifest,service}`,
  `entire_pipeline_budget_exceeded_total{manifest,query,budget=steps|calls|rate|values|bytes|rows|join_rows|time|memory|process_memory}`,
  `entire_pipeline_partial_total{manifest,query}`, `entire_pipeline_flow_values_total{manifest,from,to}`,
  and the histogram `entire_pipeline_rows{manifest,stage=input|output}` (no `query` label). Labels come from the published manifest only (OBS-NFR-01). **Series budget:** the new families may add at most **3 000 series per manifest** at the format maxima (8 services, 200 queries, 56 service pairs), counting every label combination and histogram bucket (about 2 300 by the label sets above); a test computes the exact maximum from the label sets and asserts it. The budget is on **live** series: when a registry refresh sees that a published revision dropped a service, query or service pair, the plugin deletes that manifest's series for the removed label values (`DeletePartialMatch`), and deletes all of a manifest's series when the manifest is deleted, so publishing with fresh keys can't accumulate series across revisions. **Deletion and late observations are coordinated:** a query that started under an old revision can finish after the refresh deleted its labels, and `WithLabelValues` would recreate them (today's `pkg/plugin/metrics.go` observes this way). So every observation of these families goes through one per-manifest series registry: the refresh marks removed label values as retired and deletes their series under the registry's lock, and an observation checks, under the same lock, that its label values are still live in the current revision before calling `WithLabelValues`; an observation for retired values is dropped (counted in the label-free `entire_metrics_dropped_total`). **Phasing:** the per-service family ships in phase 1, so its live-series cleanup (removed services and manifests) and its share of the series budget ship and are tested in phase 1 (CMP-OBS-02); the pipeline families' cleanup and the full budget test come with them in phase 2 (CMP-OBS-03). Tests: a delayed old-revision completion after the refresh recreates no series, for the service family (phase 1) and the pipeline families (phase 2).
- **Logs:** one summary line per pipeline query (`stepsTotal`, `stepsFailed`, `stepsSkipped`,
  `calls`, `rowsOut`, `budgetHit`, `errorSource`, level per OBS-NFR-02) and one debug line per step
  (`step`, `service`, `serviceKind`, `calls`, `rows`, `durationMs`); no line per fan-out call; never
  values. Failed steps log at warn (downstream) or error (plugin).
- **Spans** (OBS-FR-03 is a prerequisite): `entire.query` → `entire.pipeline.step` (step, service,
  fanoutCalls) → existing `HTTP Outgoing Request` or new `entire.sql.query`; and
  `entire.pipeline.combine` (op, index, rowsIn, rowsOut). Attributes never carry values: a step's
  `HTTP Outgoing Request` span records its URL in the templated form of §6.5, unlike today's span,
  which records the expanded URL with only secrets redacted.
- **Frame meta size:** outside drafts, `custom.steps` holds only id, service, outcome, rows, durationMs
  and calls; body previews appear only in draft runs; fan-out keeps the first 3 summaries and
  `callsOmitted`.
- **Health details:** `JSONDetails` per service (§7.2).
- **Bundled dashboard (OBS-FR-06):** pipeline success ratio excluding downstream errors, per-service
  availability and p95 latency, calls per query (amplification), budget hits by type, partial results,
  rows in vs out.
- **Audit:** §6.3.

## 9. Testing and documentation

**Fixtures (Go and TypeScript, MAN-NFR-02):** `pkg/manifest/testdata/composite_validation.json` (valid
and invalid manifests → exact messages and pointers, in a defined order), `composite_compare.json`
(breaking and listed changes), `migration.json` (v1 → normalised view, identical in both). The
validation fixtures have a valid and an invalid case for every property the RFC adds (`networks`,
`internal`, `safe`, `orderBy`, secret-field `placement`, pipeline `budgets`, step `eachAs`, and the rest
listed in §7.1), so the shared schema can't drift from the validators.

**Combine engine (Go):** golden frames for every row of the semantics table; properties that hold:
union row count is the sum of its inputs and its column set the union of names; inner join with an empty
side is empty; left join with an empty right keeps the left rows with null right columns; `lookup`
equals a left join when right keys are unique; an inner join with its sides swapped yields the same set of
matched (left row, right row) pairs (the output frames differ in key name and column order, so they
aren't compared);
the output is byte-identical when a fake runtime finishes steps in random order with random delays
(`-race`).

**Fuzz targets** (in `mise run test:fuzz`): `FuzzParseV2`, `FuzzStepRef`, `FuzzKeyCast`, `FuzzCombine`
(random frames and op lists never panic, respect budgets, are deterministic).

**Runtime (Go):** fake `serviceRuntime`s inject latency, failures and panics; an injected clock checks
step deadlines and the 500 ms rule; cancellation causes with goleak; mixed plugin/downstream failure
tables; alert-context `skip` → `fail`; metrics through an isolated `prometheus.NewRegistry` with
`testutil.CollectAndCompare`; spans with `tracetest.SpanRecorder`; logs with canary strings that must not
appear; redaction across services.

**Benchmarks:** a fixed 100 k × 10 k join with `ReportAllocs`; CI fails above a bytes/op and allocs/op
ceiling, and the memory estimate is checked against measured heap within 25 %, for the join, an
object-heavy response and a short-string-heavy frame (pointer-vector cells, §5.5).

**Mock API (TST-FR-05):** a second listener on its own loopback address (`mockapi-b`) so host policy and
T2 see a different host; joinable endpoints (`/customers?id=`, `/status/{id}`); `/slow?ms=` that honours
cancellation; `/fail?status=`; a cross-host redirect; `/__stats` with total and in-flight calls to
assert budgets. `tests/mockapi` flags and docker-compose follow.

**e2e (`@grafana/plugin-e2e`):** a provisioned composite sample manifest (flag on) over both mock
services and the dev PostgreSQL; Explore shows one column from each service; the config editor shows one
of three services failing; the alert rule preview evaluates a pipeline query. Cancellation stays a Go
test.

**Docs:** a composite reference page; one cookbook example per use case; "v1 → v2: no action needed"
upgrade note (replicas first, then the flag); a security page on flows, `hosts` and T10; README and
CHANGELOG.

**ADRs** (written when the RFC is accepted, `docs/adr/`): manifest normalisation and settings
namespacing with the reserved `default` key; a closed operator set with no expression language; one
connection = one permission unit; bound services deferred.

## 10. Alternatives considered

### 10.1 Single-service manifests plus Grafana features

Mixed datasource with transformations or SQL expressions. No new code, but transformations don't run for
alerts or recording rules, expressions can't feed one query's output into another's params (UC-1, UC-3
impossible), and every dashboard repeats the setup. **Kept as the recommendation for ad-hoc
combinations, and as the escape hatch for operators deferred to phase 4.**

### 10.2 Composite connections that bind existing connections

A composite manifest declares slots; a composite connection binds each slot to an existing connection.
It would reuse credentials and keep per-connection permissions, but the plugin can't read another
datasource's secrets: it would have to call `/api/ds/query` as a service account, which **bypasses the
querying user's permissions** unless every call checks the user's access to every bound datasource (ID
token forwarding plus an authz check per request). **Deferred** to a later RFC; the `services` shape lets
a service become "bound" later without changing queries or pipelines.

### 10.3 A general query language (an embedded SQL engine over all services)

Maximum flexibility, but a large attack surface, unbounded resource use, hard static validation, and an
overlap with Grafana SQL expressions. **Rejected.**

### 10.4 Scriptable pipelines (JavaScript, Starlark)

Code execution in the backend; contradicts "manifests contain no code". **Rejected.**

## 11. Rollout and definition of done

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | Requirements                                                                                                                                                                                        |
| ----- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | RFC accepted; ADRs; epic with this plan; prerequisites SEC-FR-09, AUTH-NFR-05 and AUTH-NFR-03 done                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | —                                                                                                                                                                                                   |
| 1     | `serviceRuntime` refactor (no behaviour change); schema v2 + normalisation + reserved `default`; per-service settings, clients, TLS, secrets, redaction; per-service Save & test; **host pins (`static` or origin `hosts`, optional `networks`) validated and enforced for every service that holds secrets, per-service credential binding, retired-key tombstones, destination confirmation, origin-bound client certificates, frame-value redaction with the 8-character secret minimum and server-side `internal` enforcement, before any multi-service manifest can be published**; service changes in the publish dialog and audit line; emergency disable; config editor sections; Convert to multi-service; per-service metrics with their live-series cleanup and budget; flag `services` | CMP-FR-01..05, CMP-FR-15..16, CMP-FR-18..19, CMP-SEC-13..16, CMP-SEC-02, CMP-SEC-03, CMP-SEC-07..09, CMP-SEC-11..12, CMP-UI-01, CMP-UI-04, CMP-OBS-02 (service family), CMP-OBS-03 (service family) |
| 2     | Pipelines: steps, `distinct`/`first`, empty driving sets, `lookup`, `join` inner/left, `union`, `select`, `limit`; flows with `hosts`; budgets, the shared memory pool and the calls-per-minute budget (before any pipeline can run in an alert rule); cancellation causes; error aggregation; Test trace; Preview; publish review; pipeline metrics, logs, spans; flag `pipelines` (HTTP-FR-07, SCL-FR-03, OBS-FR-03 and AUTH-NFR-03 done first)                                                                                                                                                                                                                                                                                                                                                  | CMP-FR-06..08, CMP-FR-10, CMP-FR-14, CMP-SEC-01, CMP-SEC-04..06, CMP-SEC-10, CMP-REL-01..02, CMP-NFR-01..06, CMP-UI-02..03, CMP-OBS-01..04                                                          |
| 3     | Fan-out `each`, `onError: skip` with alert override, `timeseries`, retry budget with its reservation and refund (after HTTP-NFR-04), bundled dashboard panels                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      | CMP-FR-09, CMP-FR-11, CMP-REL-03..04                                                                                                                                                                |
| 4     | On evidence of demand: `join full`, `filter`, `aggregate`, `sort`; time-tolerance joins; form-based pipeline builder; bound services (new RFC)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | CMP-FR-12, CMP-FR-13, CMP-FR-17                                                                                                                                                                     |

**Definition of done for every phase:** its requirement rows are `Done` with their acceptance criteria
met; Go and TS fixtures pass; new code ≥ 80 % covered; fuzz targets in `test:fuzz`; a provisioned
sample manifest exercises the phase with the flag on; an e2e spec covers its UI; reference docs and the
CHANGELOG are updated; screenshots refreshed for UI changes.

## 12. Dependencies

| Requirement             | Why                                                                                                                                                                                                                                                                                                                | Needed by |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------- |
| SEC-FR-09 (#60)         | Drafts must not bypass the publish review                                                                                                                                                                                                                                                                          | Phase 1   |
| HTTP-FR-07              | Per-request concurrency limiter shared by steps                                                                                                                                                                                                                                                                    | Phase 2   |
| SCL-FR-03               | Per-connection concurrency limit                                                                                                                                                                                                                                                                                   | Phase 2   |
| OBS-FR-03               | Span structure the pipeline spans hang from                                                                                                                                                                                                                                                                        | Phase 2   |
| REL-FR-03 / HTTP-NFR-04 | Retries the retry budget governs                                                                                                                                                                                                                                                                                   | Phase 3   |
| AUTH-NFR-05             | Connection-scoped logs redact every service's secrets                                                                                                                                                                                                                                                              | Phase 1   |
| AUTH-NFR-03             | Secrets only in declared positions; enforced for composite leaf queries                                                                                                                                                                                                                                            | Phase 1   |
| REG-FR-10 / REG-NFR-01  | Registry size: an entry keeps current, draft and 10 revisions, so a 256 KiB manifest grows to ~3 MiB and a 4 MiB budget holds about one; full-history composite entries are measured, the publish refuses a write past the budget (never an unreadable registry), and large composites need the App Platform store | Phase 1   |

## 13. Pros and cons

**Pros:** one governed, reviewed definition for multi-system data; works in alerting and recording
rules; every existing runtime protection applies per step; declarative and statically validated, so it
can be rendered as tables, cards and traces; backwards compatible.

**Cons and risks:** one connection becomes a wider permission unit (T10, documented); manifests get more
complex (mitigated by the trace, templates, cookbook); more upstream load per query (budgets, metrics);
more secrets per connection; larger validators and fixtures to keep in parity; registry size pressure.

## 14. Decisions on the open questions

The questions were put to the repository owner and to the Codex reviewer on PR #61; Codex's reviews
raised no objection, and the owner asked for decisions to be taken without waiting. Where security was
involved, the stricter option was taken.

1. **Pin every service that holds secrets?** Yes, in manifests with `services`: every service that
   holds secrets or receives a flow must use a `static` URL or `hosts`, with no opt-out (§5.1,
   CMP-SEC-03). v1-shaped manifests are unchanged.
2. **Renaming service keys?** No; keys are immutable in v1: add a new service and remove the old one.
3. **Budget defaults** (`maxValues` 100, `maxCalls` 20 per step and 30 per pipeline, 64 MiB upstream
   bytes, 128 MiB working set): kept for v1; revisited with the bundled dashboard's budget-hit panel.
4. **Pipelines calling pipelines?** Not before phase 4.
5. **Step frames for dashboards in a debug mode?** No; the Test tab and the query inspector only.

Raised by Copilot's third review; the stricter option is in the RFC, and each **needs the owner's
confirmation**:

6. **Emergency disable during a registry outage?** Queries of manifests with `services` fail closed
   when the disable list is more than 60 s old (§5.8), trading availability during a Grafana API outage
   for a disable that can't be outrun. The alternative is to accept the 10-minute stale window.
7. **Frame-value redaction for v1-shaped manifests?** Only manifests with `services` redact secrets in
   frame values (§6.5). Doing it for v1 too closes the same echo path for existing connections but
   changes today's results (the httpbin sample's "shows the API key" query); a separate requirement if
   wanted.
8. **Baseline for existing connections.** A one-time confirmation per converted connection (§6.5),
   because registry-writable history can be forged. It stops the connection's credentials, and alerts on
   it, until a connection admin confirms. The alternative is a destination history signed with a key
   only the server admin configures (`grafana.ini`), which registry editors can't forge; it avoids the
   confirmation at the cost of a new admin setting.

Raised by Copilot's fourth review; the stricter option is in the RFC and **needs the owner's
confirmation**:

9. **Proxies and the admin's address rules.** Composite services that hold secrets or receive flows
   go through a proxy (PDC, `HTTPS_PROXY`) only when the server admin sets
   `proxy_enforces_address_policy = true` (§6.5 step 5); otherwise they fail closed. The alternative is
   to trust admin-configured proxies implicitly, as v1 does. Since revision 6 (row 131) it covers
   **every** proxied http service of a manifest with `services` or a protected connection, anonymous ones
   included.
10. **Short secrets.** Manifests with `services` refuse secrets under 8 characters from phase 1 (§5.3), so the
    substring check can neither miss them nor match ordinary data too often. The alternative is exact
    matching only, which misses an echo embedded in a longer value.

Raised by Copilot's sixth review; the stricter option is in the RFC and **needs the owner's
confirmation**:

11. **Flows approved per connection.** A new or widened flow is refused until a connection editor
    confirms it in the receiving service's binding (§6.3), because registry editors can write flows past
    the publish review. Since revision 7 (rows 133 and 149) the approval also covers the flow's **source
    definition** (source query, field mappings, upstream steps) and the receiver's **destination**,
    anonymous receivers included: any change to either stops the flow until reconfirmed, direct registry
    writes included. It makes every flow change, and every change to a flow source's query, breaking and
    stops affected pipelines and alerts until confirmed. The alternative is to approve field names only
    and accept that a registry editor can change what a flow carries, or where it goes, without the
    connection's owner; under `docs/rfcs/README.md` that alternative needs the reviewer's and the owner's
    agreement in the thread, so the RFC doesn't take it.
12. **JSON body injection in v1-shaped manifests?** Decided: **already fixed on `mvp`**. SEC-FR-10
    (#67, `pkg/manifest/jsonbody.go`, `renderBody` in `pkg/plugin/runtime.go`) renders every JSON
    request body by position: a reference inside a JSON string is JSON-string escaped, a whole value is
    serialised as JSON, and the result must parse. Since revision 7 (row 134) the RFC adopts exactly these
    rules for every query, composite or not, standalone or step, and drops its earlier
    "whole-string-only" rule and its v1 exception; composites only add typed step values (§5.3).

## 15. Review log

Revision 1 was reviewed by the specialist personas in `.github/agents/`. All five verdicts were
**approve with changes**; the system-design review asked to rework compatibility, runtime and budgets
first. Revision 2 resolves every finding as below. Revision 3 (rows 65–90) answers Copilot's third
review (46 comments); fixes are in e0d85bb unless the row says otherwise. Rows marked **owner** took the
stricter option and are listed in §14 for confirmation. Revision 4 (rows 91–108) answers Copilot's
fourth review (18 comments), revision 5 (rows 109–112) its fifth, and revision 6 (rows 113–131) its
sixth: 15 new comments, three earlier threads it raised again, and the CMP-FR-14 limits from its summary
comment. Revision 7 (rows 133–155) answers Copilot's seventh review of 26e987c (its summary comment, with one
high security finding and two design findings, and 14 inline comments), Codex's review of 26e987c, and
six fifth-round threads that had no reply.

| #   | Reviewer                               | Finding                                                                                                                                                                        | Resolution                                                                                                                                                                                                                                                                                                                                   |
| --- | -------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | Security (blocker)                     | Any query user can run unpublished drafts (`draft` flag), bypassing the flow review                                                                                            | §6.1; SEC-FR-09 opened as #60 (P0, existing bug) and made a phase-1 prerequisite; CMP-SEC-08                                                                                                                                                                                                                                                 |
| 2   | Security                               | `template` URLs and SQL hosts are connection-controlled, so "static or template receivers" limited nothing                                                                     | Per-service `hosts` enforced at dial time for http and sql receivers (§5.1, T3, CMP-SEC-03)                                                                                                                                                                                                                                                  |
| 3   | Security                               | Repointing an endpoint keeps its secret; composites hold more secrets                                                                                                          | T4, CMP-SEC-07 wording; orphaned and resurrected secrets T13, CMP-SEC-09                                                                                                                                                                                                                                                                     |
| 4   | Security, System design (blocker)      | SDK `HTTPClientOptions` reads only flat keys: services would inherit `default`'s TLS                                                                                           | §5.2: per-service clients from namespaced fields; flat TLS keys apply to `default` only and are refused when there is no `default` service; PDC connection-wide (CMP-FR-16)                                                                                                                                                                  |
| 5   | Security                               | Flow field names don't constrain content; `each` not counted; registry writable outside the app                                                                                | T12; `each`/`first` are flows; runtime flow enforcement (§5.5, CMP-SEC-01)                                                                                                                                                                                                                                                                   |
| 6   | Security                               | Header injection; cross-service template references                                                                                                                            | CMP-SEC-10                                                                                                                                                                                                                                                                                                                                   |
| 7   | Security, Observability                | Alerts fail open with `skip`; unattended amplification; recording rules as sinks                                                                                               | §5.3 alert override (CMP-REL-03); T9 calls-per-minute (CMP-FR-14 to P1); T15                                                                                                                                                                                                                                                                 |
| 8   | Security                               | Redaction misses derived forms                                                                                                                                                 | T11, CMP-SEC-02                                                                                                                                                                                                                                                                                                                              |
| 9   | System design (blocker)                | v1→v2 migration underspecified; older replicas; `Compare` reports `default` removed                                                                                            | §5.1 normalisation, reserved `default`, compare on normalised views; §5.8 publish-only flag, replicas first (CMP-FR-02, CMP-FR-15)                                                                                                                                                                                                           |
| 10  | System design (blocker)                | `serviceRuntime` and per-service state don't exist                                                                                                                             | §5.5 phase-1 refactor with no behaviour change                                                                                                                                                                                                                                                                                               |
| 11  | System design (blocker), Observability | Budgets don't bound memory; HTTP-FR-07 doesn't exist yet                                                                                                                       | Absolute budgets table, incremental working-set estimate, truncation fails; dependencies §12 (CMP-NFR-02, -04, -05)                                                                                                                                                                                                                          |
| 12  | System design                          | Adding a service shouldn't be breaking; can't configure drafts                                                                                                                 | §5.7 not breaking; CMP-UI-04 draft services in the config editor                                                                                                                                                                                                                                                                             |
| 13  | System design, Testing                 | Empty driving set, key casts, collisions, union widening, time keys, `first`, frame shape, meta merge                                                                          | §5.3, §5.4 semantics table (CMP-FR-18..21 folded into CMP-FR-06/07 acceptance)                                                                                                                                                                                                                                                               |
| 14  | System design                          | Scope: SQL expressions already cover aggregate/filter/sort                                                                                                                     | Phase 2 narrowed; phase 4 on evidence; UC-7 moved to MAN-FR-14                                                                                                                                                                                                                                                                               |
| 15  | System design                          | Flag seen late and must not break published manifests                                                                                                                          | §5.8: gates publishing only, server-side                                                                                                                                                                                                                                                                                                     |
| 16  | System design                          | Decisions belong in ADRs                                                                                                                                                       | §9 ADR list, written on acceptance                                                                                                                                                                                                                                                                                                           |
| 17  | System design                          | DB connection load; health timeouts; registry budget                                                                                                                           | Pool default 2 for > 2 sql services; 10 s per-service health; §12 registry note                                                                                                                                                                                                                                                              |
| 18  | Observability                          | `step` label cardinality; existing metrics semantics                                                                                                                           | §8: existing metrics once per query; per-service family; counters only per step; series-count test (CMP-OBS-02, -03)                                                                                                                                                                                                                         |
| 19  | Observability                          | Error source and status of mixed failures                                                                                                                                      | §5.5 aggregation rules (CMP-REL-01)                                                                                                                                                                                                                                                                                                          |
| 20  | Observability                          | Sibling abort vs user cancel; timeout messages                                                                                                                                 | Cancellation causes (CMP-REL-02)                                                                                                                                                                                                                                                                                                             |
| 21  | Observability                          | One step can use the whole budget                                                                                                                                              | Step `timeout`, 500 ms rule, budget = min(timeout, deadline) (CMP-NFR-04)                                                                                                                                                                                                                                                                    |
| 22  | Observability                          | Retries × fan-out                                                                                                                                                              | Retry budget (CMP-REL-04)                                                                                                                                                                                                                                                                                                                    |
| 23  | Observability                          | Frame meta size with fan-out                                                                                                                                                   | §8 meta caps (CMP-OBS-04)                                                                                                                                                                                                                                                                                                                    |
| 24  | Observability                          | Logs, spans, health details, audit fields, dashboard                                                                                                                           | §8, §6.3, §7.2                                                                                                                                                                                                                                                                                                                               |
| 25  | UX                                     | Save & test can't render per-service lines                                                                                                                                     | Message + details + JSONDetails; per-section status and Test button (§7.2)                                                                                                                                                                                                                                                                   |
| 26  | UX                                     | Component choices; reach list; flow warning for admins                                                                                                                         | `ControlledCollapse`, `Badge`s, info and warning `Alert`s (§7.2)                                                                                                                                                                                                                                                                             |
| 27  | UX                                     | Journeys: manifest adds a service; v1 → composite; failures for dashboard users                                                                                                | §7.1–§7.4: Services column, New badge, Convert action, panel messages                                                                                                                                                                                                                                                                        |
| 28  | UX                                     | Trace and diagram need concrete, accessible components                                                                                                                         | `InteractiveTable` trace; flows table; pipeline `Card` list (§7.1)                                                                                                                                                                                                                                                                           |
| 29  | UX                                     | Combobox options can't hold badges; read-only users; empty states                                                                                                              | Option description and groups; UI-FR-11 rules; `EmptyState`s                                                                                                                                                                                                                                                                                 |
| 30  | Testing                                | Requirements lack acceptance criteria; rows bundle behaviours                                                                                                                  | composite.md rewritten with an Acceptance column, rows split                                                                                                                                                                                                                                                                                 |
| 31  | Testing                                | Union associativity is not a real property                                                                                                                                     | §9 properties that hold                                                                                                                                                                                                                                                                                                                      |
| 32  | Testing                                | Static field checks impossible for SQL steps                                                                                                                                   | `columns` on sql leaf queries used by pipelines (§5.1)                                                                                                                                                                                                                                                                                       |
| 33  | Testing                                | Fixture files, mock API changes, fuzz targets, e2e scope, DoD, docs, glossary                                                                                                  | §9, §11 DoD, §2 glossary                                                                                                                                                                                                                                                                                                                     |
| 34  | Testing                                | Inconsistencies (2–8 services, phase placement, undefined "usable defaults")                                                                                                   | 1–8; phases re-cut; "usable defaults" removed (adding a service is not breaking)                                                                                                                                                                                                                                                             |
| 35  | Owner (PR #61), Codex                  | How are SSRF and credential boundaries enforced, and who controls them?                                                                                                        | §6.5 consolidated; CMP-SEC-11 (effective host policy), CMP-SEC-12 (per-service state); AUTH-NFR-05 and AUTH-NFR-03 as prerequisites                                                                                                                                                                                                          |
| 36  | Open question 1                        | Pin only flow receivers, or every service with secrets?                                                                                                                        | Every service with secrets or inbound flows is pinned, no opt-out (§5.1, §14, CMP-SEC-03)                                                                                                                                                                                                                                                    |
| 37  | Codex (PR #61, security)               | Phase 1 allowed publishing services with secrets before pins were enforced (phase 2)                                                                                           | Pin validation and enforcement (CMP-SEC-03, CMP-SEC-11) moved to phase 1; the flag `services` can't be turned on before they ship (§11)                                                                                                                                                                                                      |
| 38  | Codex, Copilot (security)              | PDC and proxies bypass address checks; SQL isn't routed through PDC                                                                                                            | PDC applies to http services only; IP/CIDR pins fail closed behind PDC or `HTTPS_PROXY`; hostname pins enforced (§5.2, §6.5, CMP-FR-16)                                                                                                                                                                                                      |
| 39  | Copilot (security)                     | A cross-origin 307/308 replays flow values in the body                                                                                                                         | Every redirect hop checked against the pin; flow-bearing requests never follow cross-origin redirects (§6.5, CMP-SEC-03)                                                                                                                                                                                                                     |
| 40  | Copilot (security)                     | Re-added keys or kind changes expose stale secrets; history eviction hides re-additions                                                                                        | Durable retired-key list; re-adding or re-kinding a key is refused (§5.2, §5.7, CMP-SEC-09)                                                                                                                                                                                                                                                  |
| 41  | Copilot (security)                     | Empty `first`/`each` could broaden a request to "all"                                                                                                                          | No-call rule extended to `first` and `each`, http and sql tests (§5.3, CMP-FR-06)                                                                                                                                                                                                                                                            |
| 42  | Copilot (security)                     | `onTruncate: keep` can resolve alerts                                                                                                                                          | Truncation always fails in rule evaluation (§5.3)                                                                                                                                                                                                                                                                                            |
| 43  | Copilot (security)                     | Memory estimate ignores raw bodies and decoded JSON                                                                                                                            | All intermediate allocations counted before decoding (§5.5, CMP-NFR-02)                                                                                                                                                                                                                                                                      |
| 44  | Copilot                                | Service breaking changes needed in phase 1                                                                                                                                     | New CMP-FR-18 (phase 1); CMP-FR-10 keeps pipelines and flows                                                                                                                                                                                                                                                                                 |
| 45  | Copilot                                | CMP-SEC-08 acceptance needed pipelines in phase 1                                                                                                                              | Phase-1 acceptance on leaf queries; pipeline draft case in CMP-FR-06                                                                                                                                                                                                                                                                         |
| 46  | Copilot                                | No numeric series budget; query/step labels multiply                                                                                                                           | ≤ 3 000 new series per manifest; no `step` or per-query histogram labels (§8, CMP-OBS-03)                                                                                                                                                                                                                                                    |
| 47  | Copilot                                | Renamed columns can still collide                                                                                                                                              | Remaining duplicates are an error, golden case (§5.4)                                                                                                                                                                                                                                                                                        |
| 48  | Copilot                                | int64 → float64 union widening loses precision                                                                                                                                 | Widening only within ±2^53, else error (§5.4)                                                                                                                                                                                                                                                                                                |
| 49  | Copilot                                | Rows-per-step cap contradicted the connection limit                                                                                                                            | min(50 000, connection row limit) everywhere                                                                                                                                                                                                                                                                                                 |
| 50  | Copilot                                | First failed step not deterministic with fail-fast                                                                                                                             | First failed (not aborted) step in plan order; both completion orders tested (§5.5)                                                                                                                                                                                                                                                          |
| 51  | Copilot                                | v1 http queries without `request` would be rejected                                                                                                                            | Implicit GET of the base URL kept (§5.6)                                                                                                                                                                                                                                                                                                     |
| 52  | Copilot                                | v1-shaped v2 manifests bypass the flag                                                                                                                                         | Flag gates every new v2 publication; templates stay v1 (§5.8, CMP-FR-15)                                                                                                                                                                                                                                                                     |
| 53  | Copilot                                | Flat TLS for `default`; rollout table alignment                                                                                                                                | Already fixed in 4d9e24d and 47dec83                                                                                                                                                                                                                                                                                                         |
| 54  | Copilot (security, high)               | Drafts and changed pins can redirect stored credentials; registry editors aren't the credential owners                                                                         | Destination confirmation by a connection editor, enforced at runtime, drafts included (§6.5, CMP-SEC-13)                                                                                                                                                                                                                                     |
| 55  | Copilot (security, high)               | Host-only pins don't bind scheme, port or DNS answers                                                                                                                          | Origin pins (scheme, host, port) and optional `networks` (§5.1, CMP-SEC-03/11)                                                                                                                                                                                                                                                               |
| 56  | Copilot (security, high)               | Client certificates offered on cross-origin redirects                                                                                                                          | No cross-origin redirects for mTLS services; certificate offered only to pinned server names; SQL redirects too (§6.5, CMP-SEC-15)                                                                                                                                                                                                           |
| 57  | Copilot (security)                     | Secret placement deferred to phase 2                                                                                                                                           | AUTH-NFR-03 a phase-1 prerequisite with exact allowed positions (§6.5)                                                                                                                                                                                                                                                                       |
| 58  | Copilot (security)                     | `internal` was UI-only                                                                                                                                                         | Enforced on the server (§5.1, CMP-SEC-14)                                                                                                                                                                                                                                                                                                    |
| 59  | Copilot                                | No way to stop a faulty published pipeline                                                                                                                                     | Runtime `disabledQueries` switch; alerts go to error state (§5.8, CMP-FR-19)                                                                                                                                                                                                                                                                 |
| 60  | Copilot                                | Budget status mapping not exclusive                                                                                                                                            | Explicit mapping per budget (§5.5)                                                                                                                                                                                                                                                                                                           |
| 61  | Codex                                  | Conversion can't satisfy mandatory pins                                                                                                                                        | Conversion proposes pins from existing connections and lists excluded ones as breaking (§7.1)                                                                                                                                                                                                                                                |
| 62  | Copilot                                | §14 decisions                                                                                                                                                                  | Agreed with all five, conditions folded in above                                                                                                                                                                                                                                                                                             |
| 63  | Codex                                  | Existing connections had no approved-destination baseline                                                                                                                      | Durable destination log; baseline from the connection's last update time (§6.5, CMP-SEC-13)                                                                                                                                                                                                                                                  |
| 64  | Codex                                  | mTLS-only services escaped the pin and approval predicates                                                                                                                     | TLS client credentials count as secrets (§5.1, §6.5)                                                                                                                                                                                                                                                                                         |
| 65  | Copilot (security)                     | Catch-all pins (`0.0.0.0/0`, `*.com`) opt out of the credential pin                                                                                                            | Minimum pin scope in both validators and the runtime; sql services pin with `hosts` (§5.1, CMP-SEC-03)                                                                                                                                                                                                                                       |
| 66  | Copilot (security)                     | A static URL wasn't applied to redirect hops                                                                                                                                   | A static URL is an implicit origin pin on every request and hop (§5.1, §6.5)                                                                                                                                                                                                                                                                 |
| 67  | Copilot (security)                     | Address pins can't be enforced through a proxy: CIDR pins behind PDC, hostname pins with `networks`                                                                            | CIDR part already fixed in 3fa9482; now any address restriction, `networks` included, fails closed behind PDC, `HTTPS_PROXY` or `HTTP_PROXY` (§5.2, §6.5, CMP-FR-16, CMP-SEC-11)                                                                                                                                                             |
| 68  | Copilot (security)                     | Stale secrets reach a new service after a manifest switch, a re-added or re-kinded key, a draft, or a forced delete and recreate                                               | Per-service binding stored in the connection is the control; retired keys checked at save, publish and runtime, with tombstones (§5.2, CMP-SEC-09)                                                                                                                                                                                           |
| 69  | Copilot (security, high)               | Destination log is forgeable in registry-writable settings, auto-approves through `Updated` or seeding, grows without bound; the fingerprint misses a template's resolved host | Log removed; approval only from the connection, as the resolved origin plus normalised pins and `networks`; converted connections confirm once (§6.5, CMP-SEC-13); **owner**: §14 q. 8                                                                                                                                                       |
| 70  | Copilot                                | No confirmation action or test                                                                                                                                                 | Confirm destination in the config editor, `destination.json` fixtures, UI test (§7.2, CMP-UI-01)                                                                                                                                                                                                                                             |
| 71  | Copilot (security)                     | With default roles the publisher can confirm their own change                                                                                                                  | Described as an approval step, not separation of duties; custom roles and REG-NFR-06 (§6.5)                                                                                                                                                                                                                                                  |
| 72  | Copilot (security)                     | `GetClientCertificate` can't see the server name                                                                                                                               | Per-origin TLS transports, direct and proxied (§6.5, CMP-SEC-15)                                                                                                                                                                                                                                                                             |
| 73  | Copilot (security)                     | Upstreams can echo credentials into flow values or returned frames (httpbin `/headers`)                                                                                        | Values with secrets are never passed between steps; frame values redacted for manifests with `services` (§5.3, §6.5, CMP-FR-06, CMP-SEC-02); **owner**: v1, §14 q. 7                                                                                                                                                                         |
| 74  | Copilot (security)                     | Outgoing HTTP spans record flow values in URLs                                                                                                                                 | Templated span URLs and errors for steps (§6.5, §8, CMP-OBS-04)                                                                                                                                                                                                                                                                              |
| 75  | Copilot                                | Emergency disable is outrun by the 10-minute stale registry                                                                                                                    | 60 s freshness limit, composites fail closed (§5.8, CMP-FR-19); **owner**: §14 q. 6                                                                                                                                                                                                                                                          |
| 76  | Copilot                                | HTTP flow sources and step wiring, destination changes and phase-1 service changes missing from the publish review                                                             | §5.7 rewritten: Services (phase 1), credential destination changes (breaking), Data flow changes; audit fields (§6.3, CMP-FR-10, CMP-FR-18)                                                                                                                                                                                                  |
| 77  | Copilot                                | Changing a step's leaf was both breaking and listed; public → `internal` not breaking                                                                                          | Contract changes breaking, implementation changes not; `internal` transition breaking (§5.7)                                                                                                                                                                                                                                                 |
| 78  | Copilot                                | Conversion: added pins vs "no change", `Compare` vs connections, leaves without `service`                                                                                      | Connection-aware narrowing check at publish; Convert sets `service: default`; §5.1, §7.1, §7.4 aligned                                                                                                                                                                                                                                       |
| 79  | Copilot                                | Input-mode endpoints live in the top-level URL                                                                                                                                 | `default` falls back to it (§5.2, CMP-FR-03)                                                                                                                                                                                                                                                                                                 |
| 80  | Copilot                                | Fan-out had no per-call binding; a set over `maxCalls` undefined                                                                                                               | `${each}`; a larger set fails with `budget=calls` before any call (§5.3, CMP-FR-11)                                                                                                                                                                                                                                                          |
| 81  | Copilot                                | Budget fields undefined                                                                                                                                                        | `maxValues`, pipeline `budgets`, connection `pipelineBudgets`, minimum wins (§5.5, CMP-FR-08)                                                                                                                                                                                                                                                |
| 82  | Copilot                                | float64 decoding rounds large IDs before the cast                                                                                                                              | Precision-preserving decoding for steps (§5.4, CMP-FR-07)                                                                                                                                                                                                                                                                                    |
| 83  | Copilot                                | Collision names after chained ops                                                                                                                                              | Running-result names fixed; only the right step's fields renamed (§5.4)                                                                                                                                                                                                                                                                      |
| 84  | Copilot                                | Inferred HTTP schemas leave skipped steps schemaless                                                                                                                           | http steps declare `frame.fields` (§5.1, §5.6, CMP-FR-08)                                                                                                                                                                                                                                                                                    |
| 85  | Copilot                                | Status of ordinary downstream failures                                                                                                                                         | First failed step's leaf status (§5.5, CMP-REL-01)                                                                                                                                                                                                                                                                                           |
| 86  | Copilot                                | Inner join isn't commutative on output frames                                                                                                                                  | Property on matched row pairs (§9)                                                                                                                                                                                                                                                                                                           |
| 87  | Copilot                                | Registry size ignored history                                                                                                                                                  | ~3 MiB per full entry; refuse writes past the budget; phase 1 (§12)                                                                                                                                                                                                                                                                          |
| 88  | Copilot                                | Phase-1 acceptance needed phase-2/3 features; CMP-FR-06 lacked the rule-truncation exception                                                                                   | Flow, `each`, `skip` and fan-out clauses moved to their phases; exception added (composite.md)                                                                                                                                                                                                                                               |
| 89  | Copilot                                | Example pins were bare hosts                                                                                                                                                   | Origins in the example (§5.1)                                                                                                                                                                                                                                                                                                                |
| 90  | Copilot                                | `internal` UI-only; mTLS not a secret; mTLS on redirects; SQL over PDC; `onTruncate` in rules; memory estimate; implicit GET                                                   | Already fixed: b22496d, db48fc6, b22496d, 3fa9482, 3fa9482, 3fa9482, 3fa9482                                                                                                                                                                                                                                                                 |
| 91  | Copilot (security)                     | HTTP steps may POST, so "pipelines read only" is not guaranteed for HTTP                                                                                                       | Non-goal and §6.4 state the boundary; POST steps need `safe: true`, fan-out GET only; read-only API credentials recommended (§3, §5.3, §6.4, CMP-FR-06)                                                                                                                                                                                      |
| 92  | Copilot (security)                     | Resetting `services.default.token` resurfaces the legacy flat token                                                                                                            | Fallback is per secret name and one-way; saving or resetting the namespaced key clears the flat key (§5.2, CMP-FR-03)                                                                                                                                                                                                                        |
| 93  | Copilot (security)                     | Provisioned connections can't get a binding; restart overwrites a UI-confirmed one                                                                                             | Binding at `jsonData.services.<key>.binding`, provisionable; a file without it stays blocked; restart test (§5.2, CMP-SEC-13)                                                                                                                                                                                                                |
| 94  | Copilot                                | `${each}`, `${steps.…}` and dotted step ids collide with params                                                                                                                | Step-id pattern without dots; `each` and `steps` reserved (§5.3, CMP-FR-08)                                                                                                                                                                                                                                                                  |
| 95  | Copilot                                | "Documented as ordered" is not machine-checkable                                                                                                                               | Leaf `orderBy` metadata; `first` without it always warns, http and sql (§5.3, CMP-FR-08)                                                                                                                                                                                                                                                     |
| 96  | Copilot                                | Fan-out driving column has no name or schema                                                                                                                                   | First column named after the driving field or `eachAs`, typed from the source schema, present when empty; UC-3 lookup example (§5.3, CMP-FR-11)                                                                                                                                                                                              |
| 97  | Copilot (security)                     | Substring matching fails ordinary values (`acme` in `acme-42`)                                                                                                                 | Trade-off stated: substring kept, false positives fail closed (alerts to error); secrets under 8 characters refused for composites; **owner**: §14 q. 10 (§5.3, CMP-FR-06, CMP-SEC-02)                                                                                                                                                       |
| 98  | Copilot                                | Combine-op argument shapes undefined                                                                                                                                           | Arguments table for every op (§5.4, CMP-FR-07, CMP-FR-08)                                                                                                                                                                                                                                                                                    |
| 99  | Copilot                                | SQL DECIMAL rounded through `decimalToFloat` before the cast                                                                                                                   | Verified in `pkg/sqlrun`; pipeline steps decode DECIMAL from exact text into the declared type; golden DECIMAL join (§5.4, CMP-FR-07)                                                                                                                                                                                                        |
| 100 | Copilot                                | Conversion with secret-holding connections is breaking, but narrowing said "listed"                                                                                            | Conversion classified on its own: breaking whenever an unbound secret-holding connection exists (§5.7, CMP-FR-18)                                                                                                                                                                                                                            |
| 101 | Copilot                                | 60 s freshness guard missed single-service v2 pipelines                                                                                                                        | Guard applies to every pipeline query and every query of a manifest with `services` (§5.8, CMP-FR-19)                                                                                                                                                                                                                                        |
| 102 | Copilot                                | Restoring a revision can't bring back a retired key                                                                                                                            | Limitation documented with the disable-then-new-key recovery (§5.8)                                                                                                                                                                                                                                                                          |
| 103 | Copilot (security)                     | Proxies resolve pinned names to denied addresses; admin rules unenforced                                                                                                       | Composite secret or flow services use a proxy only when the admin states it enforces an equivalent policy, else fail closed; best-effort pre-resolution; **owner**: §14 q. 9 (§6.5, CMP-SEC-11)                                                                                                                                              |
| 104 | Copilot (security)                     | Numeric credentials escape string-only redaction                                                                                                                               | Values matched on their source text before conversion; non-string cells become null with a notice (§5.3, §6.5, CMP-SEC-02)                                                                                                                                                                                                                   |
| 105 | Copilot (security)                     | Reverting to the v1 shape skips destination confirmation                                                                                                                       | A stored binding is enforced whatever the shape (§5.2, CMP-SEC-13)                                                                                                                                                                                                                                                                           |
| 106 | Copilot (security)                     | SQL redirect inside a wildcard pin reaches an unapproved host                                                                                                                  | Routing only to the approved host or editor-approved `routingTargets`, for every secret-holding sql service (§6.5, CMP-SEC-15)                                                                                                                                                                                                               |
| 107 | Copilot                                | Test this service can't see unsaved settings                                                                                                                                   | Save & test this service: saves first, tests persisted settings, no secrets in resource bodies (§7.2, §7.4, CMP-UI-01)                                                                                                                                                                                                                       |
| 108 | Copilot                                | Series accumulate across revisions with fresh keys                                                                                                                             | Live-series budget; removed label values deleted on refresh and on manifest delete (§8, CMP-OBS-03)                                                                                                                                                                                                                                          |
| 109 | Copilot (security)                     | 8-character minimum came only in phase 2 while frame redaction ships in phase 1                                                                                                | Minimum moved to phase 1 with frame redaction (§5.3, §11, CMP-SEC-02); CMP-FR-06 refers to it                                                                                                                                                                                                                                                |
| 110 | Copilot                                | SQL Server can't be kept read-only by the plugin                                                                                                                               | Non-goals and §6.4 state the credential-dependent limitation, citing `rollbackOnly` in `pkg/sqlrun/sqlrun.go`                                                                                                                                                                                                                                |
| 111 | Copilot (security)                     | Identical recreation after tombstone removal reuses credentials                                                                                                                | Registry-held identity no longer trusted; binding adds an auth digest, so only the exact confirmed destination and positions receive the credential, anything else fails closed; tombstones are defence in depth (§5.2, CMP-SEC-09, CMP-SEC-13)                                                                                              |
| 112 | Copilot (security)                     | Secret fields in step params bypass header-only placement                                                                                                                      | Secret-field references refused in step `params` by the validator and again at runtime planning; negative case in CMP-SEC-10 (§6.5)                                                                                                                                                                                                          |
| 113 | Copilot (security, high)               | A bound connection reverted to a v1-shaped manifest loses frame redaction and placement enforcement                                                                            | Protections follow the connection: a stored binding makes it protected, and redaction, placement, JSON bodies, the 8-character minimum and the proxy rule apply whatever the shape; downgrade canary tests (§5.2, §6.5, CMP-SEC-02, CMP-SEC-13)                                                                                              |
| 114 | Copilot                                | "At most /16 or /48" reads as a maximum prefix length                                                                                                                          | Stated as a minimum prefix length (≥ 16 IPv4, ≥ 48 IPv6) with accepted and refused examples; `/24` accepted case (§5.1, CMP-SEC-03)                                                                                                                                                                                                          |
| 115 | Copilot (security)                     | A reset namespaced secret looks never-migrated; API and provisioning resets revive the flat key                                                                                | Durable `migratedSecrets` list in `jsonData`, never shrunk by a reset; runtime ignores listed flat keys; API/provisioning contract and Save & test warning; reset tests from UI, API and file (§5.2, CMP-FR-03)                                                                                                                              |
| 116 | Copilot (security)                     | Plain-text body substitution (`pkg/plugin/runtime.go`) lets a value inject JSON members                                                                                        | Verified. JSON-aware bodies for composites and protected connections from phase 1: placeholders only as whole string values, typed encoding, arrays for multi-values, re-parse; new CMP-SEC-16, hostile cases in CMP-SEC-04; **owner**: v1, §14 q. 12 (§5.3)                                                                                 |
| 117 | Copilot (security)                     | Registry editors can write a flow and its pipeline past the publish review and audit                                                                                           | Review and audit called advisory; flows approved per connection in the receiving service's binding (`inboundFlows`), refused by the planner until confirmed; new or widened flows breaking; **owner**: §14 q. 11 (§5.2, §5.5, §6.3, CMP-SEC-01)                                                                                              |
| 118 | Copilot                                | Memory estimate omits per-cell pointer, header and allocation overhead of `[]*string` frames                                                                                   | Verified in `pkg/plugin/runtime.go`. Estimate counts capacity, pointed-to values by size class and measured overhead; short-string-heavy benchmark against measured heap (§5.5, §9, CMP-NFR-02)                                                                                                                                              |
| 119 | Copilot (security)                     | An auth-digest mismatch has no confirmation flow and hides what changed                                                                                                        | Binding stores approved auth placements as values; the config editor shows approved vs proposed auth, destination and flows with one Confirm service action (§5.2, §6.5, §7.2, CMP-UI-01)                                                                                                                                                    |
| 120 | Copilot                                | Auth-definition changes silently stop bound connections                                                                                                                        | Classified as breaking, naming the bound connections; Go/TS compare and publish cases (§5.7, CMP-FR-18)                                                                                                                                                                                                                                      |
| 121 | Copilot                                | CMP-SEC-12's phase-1 acceptance rendered a pipeline step                                                                                                                       | Phase-1 acceptance uses leaf and health templates on two services; the step case moved to CMP-SEC-10                                                                                                                                                                                                                                         |
| 122 | Copilot                                | Budget inheritance and who may raise a default were unclear                                                                                                                    | Connection value (or default) is the ceiling; unset pipeline or step levels add nothing; manifests can only lower; precedence golden cases (§5.5, CMP-FR-08, CMP-FR-11)                                                                                                                                                                      |
| 123 | Copilot                                | Fan-out could run 4 calls per step on top of 4 concurrent steps                                                                                                                | One semaphore per pipeline caps all in-flight HTTP and SQL calls, fan-out and retries included, at 4; tested at the mock API (§5.3, §5.5, CMP-NFR-03)                                                                                                                                                                                        |
| 124 | Copilot                                | Kind/driver refusal also hit v1-shaped manifests (`pkg/manifest/compare.go`)                                                                                                   | Verified. Refusal scoped to manifests with `services`; v1 driver change stays breaking; bound connections still fail closed until reconfirmed (§5.2, §5.7, CMP-SEC-09, CMP-FR-18)                                                                                                                                                            |
| 125 | Copilot                                | Conversion breaks connections with secrets under 8 characters without warning                                                                                                  | Conversion dialog and migration journey warn that short secrets need rotation; Save & test and confirmation show the error (§5.7, §7.4, CMP-FR-18)                                                                                                                                                                                           |
| 126 | Copilot                                | A datasource error doesn't guarantee the alert Error state (`execErrState: OK`)                                                                                                | Wording changed to "returns an error"; the rule's execution-error policy decides; `Error` or `Alerting` recommended; real rule evaluation test (§5.3, §5.8, §7.4, CMP-FR-06, CMP-FR-19)                                                                                                                                                      |
| 127 | Copilot                                | Schema inventory omitted new properties                                                                                                                                        | §7.1 lists every new property; a valid and an invalid fixture case per property in Go and TS (§9)                                                                                                                                                                                                                                            |
| 128 | Copilot (security, high)               | JSON escapes and exponent notation hide credential echoes from the raw-token match                                                                                             | Raw text, decoded string and canonical exact decimal all matched; escaped and exponent cases in CMP-FR-06 and CMP-SEC-02 (§5.3)                                                                                                                                                                                                              |
| 129 | Copilot                                | Flag `services` vs `pipelines` undefined; a pipeline could be published under `services`                                                                                       | `services` refuses any manifest with a pipeline query in either shape; server-side tests per flag and shape (§5.8, CMP-FR-15)                                                                                                                                                                                                                |
| 130 | Copilot                                | CMP-FR-14 lacked default, hard limit, window and replica scope                                                                                                                 | 600 per minute default, 6 000 hard, connection-editor setting, token bucket per connection per replica (documented N × budget), reservation before a step, `budget=rate` 429; fake-clock and concurrent tests (§5.5, §8, CMP-FR-14)                                                                                                          |
| 131 | Copilot (security, high)               | Anonymous proxied services bypass the admin address policy                                                                                                                     | Every proxied http service of a composite or protected connection needs `proxy_enforces_address_policy`, anonymous included; anonymous-service test; **owner**: §14 q. 9 (§6.5, CMP-FR-16, CMP-SEC-11)                                                                                                                                       |
| 132 | RFC run cross-check                    | §14 q.12 said v1 JSON bodies still use text substitution                                                                                                                       | Not true on `mvp`: SEC-FR-10 (#67) renders bodies by position; q.12 decided as already fixed                                                                                                                                                                                                                                                 |
| 133 | Copilot (security, high)               | Flow approval bypassed by changing the source query and keeping the approved field name (`password_hash AS "customerId"`)                                                      | Approval bound to a **source digest** over the source query, field mappings and every upstream step; any change, direct registry writes included, refused until reconfirmed; confirmation shows a diff; flow-source changes breaking; direct-write tests; **owner**: §14 q. 11 (§5.5, §5.7, §6.3, T1, T12, CMP-SEC-01, CMP-FR-10, CMP-UI-02) |
| 134 | Copilot                                | §5.3's whole-string-only JSON rule contradicts reusing `mvp`'s position renderer                                                                                               | Verified on `mvp` (`pkg/manifest/jsonbody.go`). RFC adopts SEC-FR-10's rules unchanged for every query; composites only add typed step values at whole-value positions (`{"ids": ${ids}}`); v1 exception removed (§5.3, §14 q. 12, CMP-SEC-04, CMP-SEC-16)                                                                                   |
| 135 | Codex (P2), Copilot (security)         | Single-service and v1-shaped v2 pipelines on unprotected connections kept text substitution                                                                                    | Fixed by row 134: one renderer for every body, standalone or step, every shape and connection; cases in CMP-SEC-04 and CMP-SEC-16 (§5.3)                                                                                                                                                                                                     |
| 136 | Copilot                                | Retry reservation and refund undefined for the rate bucket                                                                                                                     | Step reserves calls plus a retry allowance; retries draw only from it; exhausted allowance returns the call's error; unused reservations refunded, capped at capacity; fake-clock fan-out test (§5.5, CMP-REL-04)                                                                                                                            |
| 137 | Copilot                                | Phase-1 CMP-UI-01 and CMP-FR-18 required flow confirmation and flow breaking rules that ship in phase 2                                                                        | Flow confirmation moved to CMP-UI-02 and flow rules to CMP-FR-10; phase 1 keeps destination and auth (§7.2)                                                                                                                                                                                                                                  |
| 138 | Copilot                                | Per-service metrics ship in phase 1 but their series cleanup was phase 2                                                                                                       | Service-family cleanup and budget in phase 1 (CMP-OBS-02, CMP-OBS-03 service part); pipeline families in phase 2 (§8, §11)                                                                                                                                                                                                                   |
| 139 | Copilot (security)                     | CIDR entries had no unambiguous syntax inside origins                                                                                                                          | Origin strings carry names, wildcards or one IP literal; CIDRs are objects `{ cidr, scheme?, port? }`; shared `destination.json` cases (§5.1, CMP-SEC-03)                                                                                                                                                                                    |
| 140 | Copilot                                | Provisioning example used `timeoutSeconds`; the key is `jsonData.timeout`                                                                                                      | Verified in `pkg/models/settings.go`; example and text use `timeout` (§5.2)                                                                                                                                                                                                                                                                  |
| 141 | Copilot                                | Retired keys and tombstones grow without bound in the registry budget                                                                                                          | 64 retired keys per manifest, 1 000 tombstones, oldest evicted with an audit entry; safe because bindings decide; churn and size tests (§5.2, CMP-SEC-09)                                                                                                                                                                                    |
| 142 | Copilot                                | "Any difference fails closed" contradicted narrowing                                                                                                                           | One binding-compatibility predicate (equal identity, origin, auth digest; equal or narrower pins, `networks` and flows) for requests, drafts and recreated services; narrowing tests (§5.2, CMP-SEC-09, CMP-SEC-13)                                                                                                                          |
| 143 | Copilot (security)                     | Exact-decimal expansion of `1e100000` allocates without bound, also on standalone leaves                                                                                       | Length computed before any rational is built; over 128 characters fails closed (flow value fails, cell null, preview hidden); positive, negative and overflowing exponents tested (§5.3, CMP-FR-06, CMP-SEC-02)                                                                                                                              |
| 144 | Copilot                                | Per-pipeline memory budget doesn't bound concurrent pipelines                                                                                                                  | Process-wide pool (1 GiB default, `pipeline_memory_mib`), reserved before allocating, `budget=process_memory` 503 when exhausted; concurrency test (§5.5, CMP-NFR-02)                                                                                                                                                                        |
| 145 | Copilot                                | §5.7 called added or widened flows "not breaking"                                                                                                                              | Listing separated from classification; flow changes breaking, one rule for `Compare` and publish (§5.7, CMP-FR-10)                                                                                                                                                                                                                           |
| 146 | Copilot                                | `manifest/query` is ambiguous when names contain `/`                                                                                                                           | `disabledQueries` holds `{ manifest, query? }` objects matched exactly (§5.8, CMP-FR-19)                                                                                                                                                                                                                                                     |
| 147 | Copilot                                | Alert evaluation of pipelines (phase 2) had no rate bound until phase 3                                                                                                        | CMP-FR-14 moved to phase 2 with pipelines (§5.5, §11, T9)                                                                                                                                                                                                                                                                                    |
| 148 | Copilot (security)                     | Body previews and error snippets used raw-text redaction only                                                                                                                  | Decoded and exact-number checks before truncation; uncheckable previews suppressed; escaped, numeric and straddling canaries (§6.5, CMP-SEC-02)                                                                                                                                                                                              |
| 149 | Copilot (security)                     | A registry editor can repoint an anonymous flow receiver and keep its approved flows                                                                                           | Every flow receiver's binding holds its approved destination; flow values sent only when it matches; direct-write retarget test; **owner**: §14 q. 11 (§5.2, §5.5, §6.3, CMP-SEC-01)                                                                                                                                                         |
| 150 | Copilot (security, round 5)            | `""` driving values run the step, and an optional param then drops the filter (`addQueryValue`)                                                                                | Verified in `pkg/plugin/runtime.go`. `""` counts as no value; a step-filled filter that renders empty or is dropped fails the step without a call; optional-param test (§5.3, CMP-FR-06)                                                                                                                                                     |
| 151 | Copilot (round 5)                      | SQL drivers allocate cells and decompressed blocks before pipeline accounting                                                                                                  | Counting reader at the host-policy dialer charges bytes as they arrive; compression off; driver packet and block limits; oversized-cell tests per driver (§5.5, CMP-NFR-02)                                                                                                                                                                  |
| 152 | Copilot (security, round 5)            | Inferred field names expose a credential as a column header                                                                                                                    | Upstream-derived frame names, field names and labels redacted (`redacted_<n>`); inferred-schema echo case (§6.5, CMP-SEC-02)                                                                                                                                                                                                                 |
| 153 | Copilot (security, round 5)            | A v1-shaped draft of a converted `default` service disabled frame redaction                                                                                                    | Already fixed in fb33251 (row 113): a stored binding makes the connection protected, so redaction applies whatever the shape; downgrade canary in CMP-SEC-02                                                                                                                                                                                 |
| 154 | Copilot (round 5)                      | An old-revision query recreates deleted series through `WithLabelValues`                                                                                                       | Verified in `pkg/plugin/metrics.go`. One per-manifest series registry coordinates retirement and observation under one lock; late observations dropped; delayed-completion tests (§8, CMP-OBS-02, CMP-OBS-03)                                                                                                                                |
| 155 | Copilot (round 5)                      | Merge checklist named owner questions 6–8 only                                                                                                                                 | Already current: the PR checklist lists questions 6–12 since fb33251; it now names revision 7 and the reworded q. 11                                                                                                                                                                                                                         |
