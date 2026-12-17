# grafana-entire-app

POC of **composable datasources**: build a Grafana datasource for any JSON HTTP API by writing a
**manifest** in the Grafana UI. You don't write or deploy a plugin. One generic backend plugin
(`yesoreyeram-entire-datasource`) runs any manifest. The config form and the query builder are
generated from the manifest.

> **MVP scope.** This is deliberately minimal. There are no guardrails, no request validation, no
> pagination, no versioning and no manifest registry. The manifest lives in each datasource
> instance's settings. See [Next steps](#next-steps).

## How it works

```
Manifest (JSON, authored in the config page)
  ├─ connection.fields ──► generated config form (stored in jsonData.config / secureJsonData)
  ├─ auth.types        ──► auth picker: none | basic | apiKey
  └─ queries[]         ──► generated query builder (one form per query, from its params)
                            │
Panel / alert / recorded query ──► Go backend: render request ─► call API ─► JSON → data frame
```

Everything runs in the **Go backend** through `QueryData`, so alerting, recorded queries and
public dashboards work like with any other backend datasource. Dashboard variables are resolved in
the frontend (`applyTemplateVariables`), so the backend always receives concrete values.

## Try it

```bash
npm install
npm run dev                  # frontend (watch)
mage -v build:linux          # backend; or: go run github.com/magefile/mage -v build:linux
docker compose up            # Grafana on http://localhost:3000
```

A datasource called **JSONPlaceholder (manifest)** is provisioned from
[`examples/jsonplaceholder.manifest.json`](examples/jsonplaceholder.manifest.json). Open a new
panel, pick it and choose **Users**, **Posts by user** or **Todos**.

To author your own: **Connections → Add new connection → Entire**. Paste a manifest or click
**Load sample manifest**, then fill in the generated **Connection** and **Authentication**
sections, then **Save & test**.

## Manifest reference

```jsonc
{
  "name": "my-api",
  "description": "optional",

  // Extra config fields, rendered in the config page.
  // type: string | number | select | secret   (secret → secureJsonData["config.<key>"])
  "connection": {
    "fields": [{ "key": "tenant", "label": "Tenant", "type": "string", "default": "acme" }]
  },

  // Auth types the instance may choose ("none" is always offered).
  "auth": {
    "types": ["basic", "apiKey"],
    "apiKey": { "in": "header", "name": "X-API-Key" }   // or { "in": "query", "name": "api_key" }
  },

  // Optional request used by "Save & test".
  "health": { "path": "/health" },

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
        "method": "GET",                                   // default GET
        "path": "/tenants/${config.tenant}/orders",
        "query": {
          "status": "${status}",          // multi-value → ?status=open&status=paid
          "customer": "${customer}",      // empty values are left out
          "from": "${__from}",            // ISO time; also ${__to}, ${__from:ms}, ${__to:ms}
          "_limit": "${config.pageSize}"
        },
        "headers": { "X-Tenant": "${config.tenant}" },
        "body": ""                        // optional JSON body template
      },
      // Optional. Without fields, columns are inferred from the first row.
      "frame": {
        "rows": "$.data",                 // JSON path to the rows; default "$"
        "fields": [
          { "name": "time", "path": "$.created_at", "type": "time" },
          { "name": "total", "path": "$.amount", "type": "number" },
          { "name": "status", "path": "$.status" }
        ]
      }
    }
  ]
}
```

**Placeholders:** `${param}` (query builder input), `${config.key}` (connection field, including
secrets), and `${__from}` / `${__to}` (ISO) or `${__from:ms}` / `${__to:ms}`.

**JSON paths:** `$`, `.key`, `['key']`, `[n]`, `[*]`.

**Auth:** `basic` sends HTTP basic auth with the username and password. `apiKey` sends the key
in the header or query parameter the manifest names. Secrets stay in `secureJsonData`.

## Layout

| Path | What |
| --- | --- |
| `pkg/manifest` | Manifest types, parsing, JSONPath subset |
| `pkg/plugin/runtime.go` | Template rendering, auth, HTTP call, JSON → frame |
| `pkg/plugin/datasource.go` | `QueryData`, `CheckHealth` |
| `src/components/ConfigEditor.tsx` | Manifest editor + generated connection and auth forms |
| `src/components/QueryEditor.tsx` | Generated query builder |
| `examples/` | Sample manifest |

## Next steps

These come from the design doc and are not in the MVP:

1. Store manifests as versioned, org-level resources instead of per-instance settings.
2. Guardrails: allowed hosts, methods and paths; blocked headers; time-range limits.
3. Parameter validation, pagination, discovery-driven dropdowns, `repeat` fan-out.
4. AI-assisted authoring and a playground with request/response tracing.
5. SQL and cloud-auth packs.

## Development notes

- Go 1.24 with `grafana-plugin-sdk-go` v0.284.0.
- `.config/` is managed by `@grafana/create-plugin`. Don't edit it.
