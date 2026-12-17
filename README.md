# grafana-entire-app

POC of **composable datasources**. You describe any JSON HTTP API in a **manifest**, publish it
once to a versioned registry, and create as many **connections** (datasources) from it as you
need. Each connection has its own URL, credentials and permissions. You don't write or deploy a
plugin per API.

> **MVP scope.** This is deliberately minimal. There are no guardrails, no request validation, no
> pagination and no AI authoring. See [Next steps](#next-steps).

## Plugins

| Plugin | ID | Role |
| --- | --- | --- |
| App (root, `src/`) | `yesoreyeram-entire-app` | Manifest registry UI: write, publish and version manifests; create and upgrade connections |
| Datasource (nested, `src/datasource/`) | `yesoreyeram-entire-datasource` | A connection: one instance per API endpoint and credentials. Its Go backend runs the manifest. |

## Storage model

This follows the design doc's split between **definitions** (manifests) and **instances**
(connections), mapped to what a plugin can do today:

| What | Stored in | Notes |
| --- | --- | --- |
| Manifest registry | App plugin settings, `jsonData.registry` (org-wide) | Stand-in for a `DatasourceDefinition` App Platform kind. Versions are numbered and **immutable**: editing publishes `v(n+1)`. |
| Connection settings | The datasource's own `url` and `jsonData` (`manifestRef`, `authType`, `username`, `config`) | One manifest → many connections, for example prod and staging with different URLs and credentials |
| Connection secrets | The datasource's `secureJsonData` (`password`, `token`, `apiKey`, `config.<key>`) | Encrypted by Grafana; never sent back to the browser |
| Permissions | Standard datasource RBAC | Per connection |

**How a connection gets its manifest.** A connection stores only `manifestRef`. The datasource
backend reads that version from the app's settings through the Grafana API, using the managed
service account Grafana creates for the datasource plugin (`iam` in `src/datasource/plugin.json`).
It caches the result by `name@version`, which is safe because versions never change. The query
editor asks the backend for the same resolved manifest (`resources/manifest`), and the connection
settings page reads the registry directly. Moving a connection to a new version is an explicit
**Upgrade** that only changes `manifestRef`.

Managed service accounts need the `externalServiceAccounts` feature toggle and
`auth.managed_service_accounts_enabled = true`, and they only support single-org setups. The dev
`docker-compose.yaml` sets both.

```
Entire app ── Manifests page ──► registry (app jsonData)      httpbin@1, httpbin@2, jsonplaceholder@1
   │                                   │ create / upgrade connection
   ▼                                   ▼
Connections page             datasource "httpbin (prod)"     url, auth, secrets, manifestRef=httpbin@2
                             datasource "httpbin (staging)"  url, auth, secrets, manifestRef=httpbin@1
                                       │
Panel / alert / recorded query ──► Go backend: resolve manifestRef from the registry (cached)
                                                → render request → call API → JSON → data frame
```

## Try it

```bash
npm install
npm run build                 # or: npm run dev
mage -v build:linux           # or: go run github.com/magefile/mage -v build:linux
docker compose up             # Grafana on http://localhost:3000
```

Provisioning (`npm run provisioning` regenerates it from `src/samples/`) does three things:

- Enables the app and seeds the registry with **httpbin@1** and **jsonplaceholder@1**.
- Creates connections for each auth type against httpbin.org:

| Connection | Auth | Try the query |
| --- | --- | --- |
| `httpbin (basic auth)` | Basic, `user` / `passwd` | **Check basic auth** → `authenticated: true` |
| `httpbin (bearer token)` | Bearer, `demo-token-123` | **Check bearer token** → `authenticated: true` |
| `httpbin (API key)` | API key header `X-API-Key: demo-api-key` | **Request headers** → shows `X-Api-Key` |
| `JSONPlaceholder` | None | **Users**, **Posts by user**, **Todos** |

The app is `autoEnabled`, so it's on in every org even without provisioning. Grafana expands
`$VAR` in provisioning files, so the generator writes manifest placeholders as `$${...}`.

Grafana re-applies the app provisioning on every start, so registry changes made in the UI are
reset. Remove `provisioning/plugins/app.yaml` to keep them.

### In the UI

1. **Apps → Entire → Manifests.** Open `httpbin`, edit the JSON, then **Publish httpbin@2**. For a
   new manifest, choose **New manifest**, enter its **Name**, write the JSON and publish `name@1`.
2. Under **Connections** on that page, choose **Create connection from v2**. You land on its
   settings: set the URL (`https://httpbin.org`) and pick an auth type, then **Save & test**.
3. **Apps → Entire → Connections** shows every connection and its version, with **Upgrade** when a
   newer version exists. You can also switch the version in the connection's settings.
4. In a panel, pick the connection, choose a query, and fill in the generated parameters.

## Manifest reference

```jsonc
{
  // The name is entered in the Name field when the manifest is created (registry key).
  "description": "optional",

  // Extra connection fields, rendered in each connection's settings.
  // type: string | number | select | secret   (secret → secureJsonData["config.<key>"])
  "connection": {
    "fields": [{ "key": "tenant", "label": "Tenant", "type": "string", "default": "acme" }]
  },

  // Auth types a connection may choose ("none" is always offered).
  "auth": {
    "types": ["basic", "bearer", "apiKey"],
    "apiKey": { "in": "header", "name": "X-API-Key" }    // or { "in": "query", "name": "api_key" }
  },

  "health": { "path": "/health" },        // optional; used by "Save & test"

  "queries": [
    {
      "id": "orders",
      "label": "Orders",
      // Query builder inputs. type: string | number | select | multiselect
      "params": [
        { "key": "status", "type": "multiselect", "options": ["open", "paid"] },
        { "key": "customer", "type": "string", "placeholder": "any" }
      ],
      "request": {
        "method": "GET",
        "path": "/tenants/${config.tenant}/orders",
        "query": {
          "status": "${status}",           // multi-value → ?status=open&status=paid
          "customer": "${customer}",       // empty values are left out
          "from": "${__from}"              // ISO; also ${__to}, ${__from:ms}, ${__to:ms}
        },
        "headers": { "X-Tenant": "${config.tenant}" },
        "body": ""                         // optional JSON body template
      },
      // Optional. Without fields, columns are inferred from the first row.
      "frame": {
        "rows": "$.data",
        "fields": [
          { "name": "time", "path": "$.created_at", "type": "time" },
          { "name": "total", "path": "$.amount", "type": "number" }
        ]
      }
    }
  ]
}
```

**JSON paths:** `$`, `.key`, `['key']`, `[n]`, `[*]`.

**Secrets:** API keys, tokens, passwords and secret connection fields are replaced with `***` in the
query inspector.

## Layout

| Path | What |
| --- | --- |
| `src/pages/` | App pages: manifests list, manifest editor (publish, versions, connections), connections |
| `src/shared/registry.ts` | Registry and connection storage (app settings and datasource API) |
| `src/shared/manifest.ts` | Manifest types and helpers, shared by the app and the datasource |
| `src/datasource/` | Nested datasource: connection config (manifest version picker, generated fields and auth) and generated query builder |
| `src/samples/` | `httpbin` and `jsonplaceholder` manifests |
| `pkg/` | Go backend of the datasource: manifest parsing, request rendering, auth, JSON → frame |
| `scripts/provisioning.mjs` | Generates dev provisioning from the samples |

## Next steps

1. Replace the app-settings registry with a `DatasourceDefinition` App Platform kind (core app), so
   it works in multi-org setups and doesn't depend on a managed service account.
2. Guardrails, parameter validation, pagination, discovery-driven dropdowns.
3. AI-assisted authoring and a playground with request and response traces.
4. SQL and cloud-auth packs.

## Development notes

- Go 1.24 with `grafana-plugin-sdk-go` v0.284.0. The backend binary is built into
  `dist/datasource/` (the nested datasource), as the SDK's mage targets do for apps with nested
  backend datasources.
- `.config/` is managed by `@grafana/create-plugin`; it was regenerated for the app plugin ID. The
  root `webpack.config.ts` extends it to copy the nested datasource's logo.
- With `DEVELOPMENT=true`, the dev container's supervisord waits for `dist/gpx_entire*` at the dist
  root, but this layout builds the binary into `dist/datasource/`. Use the default
  (`DEVELOPMENT=false`) for now.
- Changes to either `plugin.json` need a Grafana restart.
