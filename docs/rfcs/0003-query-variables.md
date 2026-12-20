# RFC 0003: Query variables — a custom variable editor with preview, returning data frames with multiple properties

| Field          | Value                                                                              |
| -------------- | ---------------------------------------------------------------------------------- |
| Status         | Draft                                                                              |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                  |
| Created        | 2026-12-20                                                                         |
| Area           | variables (new), ui, manifest, security                                            |
| Requirements   | [variables.md](../requirements/variables.md) (`VAR-*`, all `Proposed (RFC 0003)`)  |
| Related        | MAN-FR-14 (dependent dropdowns), RFC 0001 (`internal` queries, services), RFC 0002 |
| Decision owner | Repository owner                                                                   |

## 1. Summary

Entire connections can't drive dashboard variables today: the datasource (`src/datasource/datasource.ts`)
has no `variables` support, so a **Query** variable on an Entire connection falls back to Grafana's
plain text editor and gets nothing useful back. Users can reference existing variables in query params
(UI-FR-09), but can't populate them from a manifest.

This RFC adds **query variables**:

- a **custom variable editor** (Grafana `CustomVariableSupport`) where the user picks one of the
  manifest's queries, fills its params (dashboard variables allowed, for chained variables), and maps
  **Text** and **Value** fields, with a **preview** of the options and their properties;
- variable queries run through the **same backend path as panels** (`/api/ds/query`, `QueryData`), so
  every runtime protection applies, and return **data frames** shaped like PostgreSQL's and Infinity's
  variable results: `__text`, `__value`, and **every other selected field as a property**, so Grafana
  13.1+ **multi-property variables** work (`${env.aws_id}`), and older Grafana gets plain text/value
  options;
- manifest authors can declare **variable hints** per query (default text and value fields, which
  fields are exposed as properties).

## 2. Background (Grafana today)

- Grafana 12.4 introduced, and 13.1 made generally available, **multi-property variables**: one option
  carries several properties, referenced as `${var.property}`
  ([what's new, GA](https://grafana.com/whats-new/2026-06-23-mapping-one-variable-to-multiple-values-generally-available/)).
  12.4 needed the `multiPropsVariables` feature toggle.
- **PostgreSQL**: a variable query may return any columns; the editor's Text Field / Value Field pick
  two of them (legacy: columns named `__text` and `__value`), and "each column name becomes a property
  name" ([PostgreSQL template variables](https://grafana.com/docs/grafana/latest/datasources/postgres/template-variables/)).
- **Infinity**: a variable runs a normal Infinity query; columns `__text`/`__value` are used
  automatically, or a custom Text/Value mapping; "each additional column in the result becomes a
  property" ([Infinity template variables](https://grafana.com/docs/plugins/yesoreyeram-infinity-datasource/latest/variables/template-variables/)).
- Grafana's scenes `QueryVariable` parses the data frames a datasource returns into options and keeps
  extra fields as properties (scenes changelog: "QueryVariable: Ensure numeric value field is always
  added to MetricFindValue properties when parsing data frames"). Plugins provide their editor through
  `CustomVariableSupport` ([plugin-tools: add support for variables](https://grafana.com/developers/plugin-tools/how-to-guides/data-source-plugins/add-support-for-variables)).

Exactly which frame shape scenes expects in each supported Grafana version is **verified first**
(phase 0 spike, §9), not assumed.

## 3. Goals and non-goals

**Goals**

1. Any leaf query of a manifest (http or sql) can populate a Query variable on an Entire connection.
2. A Grafana-consistent editor: query picker, params, Text/Value/property mapping, live preview.
3. Multi-property variables on Grafana versions that support them; plain options elsewhere.
4. Chained variables: params may reference other dashboard variables.
5. Same security, limits, logging and metrics as panel queries.

**Non-goals**

- Ad-hoc filters and tag keys/values (a later RFC).
- Variable queries for pipeline queries of RFC 0001 before that RFC ships (they work automatically once
  pipelines exist, since a pipeline query is a query).
- Changing how variables are interpolated in panel queries (UI-FR-09 stays).

## 4. Use cases

| #    | Use case                                                     | Result                                                                      |
| ---- | ------------------------------------------------------------ | --------------------------------------------------------------------------- |
| UC-1 | `$team` from the `teams` query of an HTTP manifest           | Options with text = team name, value = team id                              |
| UC-2 | `$env` with properties `aws_id`, `azure_id` from a SQL table | `${env}` = id, `${env:text}` = name, `${env.aws_id}` usable in other panels |
| UC-3 | Chained: `$service` depends on `$team`                       | The `services` query's `team` param is `$team`; options refresh on change   |
| UC-4 | Same variable on Grafana 12.3 (no multi-props)               | Plain text/value options; properties ignored, no error                      |

## 5. Proposal

### 5.1 Variable query model

```ts
interface EntireVariableQuery {
  refId: string;
  queryId: string; // a leaf query of the connection's manifest
  params?: Record<string, string | string[]>; // may contain dashboard variables
  text?: string; // field used as option text; default: manifest hint, else first string field
  value?: string; // field used as option value; default: hint, else text field
  properties?: string[] | 'all'; // fields kept as properties; default: hint, else 'all'
}
```

The editor's `onChange(query, definition)` sets a readable definition such as
`teams (text: name, value: id, 3 properties)`, shown in the variable list.

### 5.2 Backend: one more shape of the same query

- `src/datasource/datasource.ts` sets `this.variables = new EntireVariableSupport(this)`, a
  `CustomVariableSupport` whose `query()` sends a normal `DataQueryRequest` with the variable query to
  `/api/ds/query` (through `DataSourceWithBackend.query`), after `applyTemplateVariables` resolves params
  as for panels.
- `pkg/plugin` adds an optional `variable` block to `queryModel`
  (`{"variable": {"text": "name", "value": "id", "properties": ["aws_id"]}}`). The query runs exactly as
  a panel query (same `runCancellable`, limits, host policy, SQL bound parameters, redaction, logging,
  metrics), then `toVariableFrame` reshapes its frame:
  - one frame; first field `__text` (the text field, as string), second `__value` (the value field, as
    string), then the property fields in manifest/declared order, renamed to safe property names;
  - rows with an empty or null text are dropped; duplicate values keep the first row (as PostgreSQL);
  - property names must match `^[A-Za-z_][A-Za-z0-9_]{0,63}$` (they appear in `${var.name}`); other
    names are converted (non-matching characters to `_`) with a frame notice listing renames;
  - limits: at most **10 000 options** and **20 properties**, each text/value/property at most 1 024
    characters; beyond that the frame is truncated with a warning notice (variables with more options are
    unusable in a dropdown anyway).
- An unknown text/value/property field is a **user error** (400, downstream) naming the field and the
  available fields.
- `format: time_series` sql queries are refused as variable queries (one table frame is needed).
- Grafana versions without multi-property support simply use `__text`/`__value` (UC-4).

### 5.3 Manifest hints

A leaf query may declare defaults for variable use:

```json
{ "id": "environments", "variable": { "text": "name", "value": "id", "properties": ["aws_id", "azure_id"] } }
```

Both validators check that the hint names declared fields (`frame.fields` for http, `columns` for sql
when declared, RFC 0001) and that property names are valid. Hints are not breaking-change sensitive
beyond today's rules for removed fields (REG-FR-04 already covers removed `frame.fields`); a removed
hinted field is listed as breaking.

### 5.4 Editor (UX)

Built from `@grafana/ui` only (Combobox, Field, InlineField, Collapse, Table or InteractiveTable,
Alert):

1. **Query**: Combobox of the manifest's leaf queries (grouped like the query editor; RFC 0001 `internal`
   queries excluded for query users).
2. **Params**: the existing `ParamField` components (UI-FR-09), with dashboard variables offered, so
   chained variables work (UC-3).
3. **Mapping**: Text, Value (Combobox of the fields the preview returned, prefilled from the hint), and
   Properties (multi-select of the remaining fields, "All" by default), with a note that properties need
   Grafana 13.1+ (or 12.4 with `multiPropsVariables`).
4. **Preview**: runs the variable query on **Run preview** and on blur (debounced, cancellable,
   REL-FR-05) and shows a table of the first 20 options: Text, Value and one column per property, plus
   the total count and any notices (truncated, renamed properties, dropped empty rows). Errors show as an
   `Alert` with the backend's message. Grafana's own "Preview of values" below the editor shows the final
   options.
5. Accessible labels, keyboard flow, fits 1280 px (UI-NFR-03, UI-NFR-07).

### 5.5 Variables in panel queries

`applyTemplateVariables` already resolves `$var`, `${var:csv}` etc. through `getTemplateSrv().replace`;
`${var.property}` resolves the same way on Grafana versions that support it. Resolved values reach the
backend as plain strings and are treated as user input: encoded in HTTP requests (SEC-FR-03) and bound in
SQL (SQL-FR-03).

## 6. Security considerations

| #   | Threat                                                                              | Mitigation                                                                                                                                 | Req        |
| --- | ----------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ | ---------- |
| T1  | Variable queries bypass protections of panel queries.                               | They are panel queries with a reshaping step: same `QueryData` path, host policy, limits, bound SQL, redaction, cancellation.              | VAR-SEC-01 |
| T2  | A variable runs an unpublished draft or an RFC 0001 `internal` query.               | No `draft` in variable queries (SEC-FR-09); `internal` queries refused for query users (CMP-SEC-14).                                       | VAR-SEC-01 |
| T3  | Option text or properties carry markup or secrets into the dashboard.               | Grafana renders option text as text; values are redacted with the connection's secrets like any frame; the editor preview renders as text. | VAR-SEC-02 |
| T4  | Variable values injected into later queries (chained variables, `${var.prop}`).     | Values are user input: encoded in HTTP (SEC-FR-03), bound in SQL (SQL-FR-03), never identifiers (SQL-FR-04).                               | VAR-SEC-03 |
| T5  | Huge option lists exhaust memory or the browser.                                    | 10 000 options, 20 properties, 1 024 characters per value; response and row limits still apply first.                                      | VAR-NFR-01 |
| T6  | Property names collide with Grafana syntax or inject template syntax.               | Strict name pattern; renames with a notice; no `$`, `{`, `}` or `.` in names.                                                              | VAR-FR-03  |
| T7  | Dashboard refreshes amplify upstream load (variables refresh on time-range change). | Same per-connection limits and metrics as panels; docs recommend "On dashboard load" refresh for expensive queries.                        | VAR-NFR-02 |

## 7. Observability

Variable queries are logged and counted like panel queries, with `kind="variable"` added to the query
log line (not to metric labels, to keep cardinality unchanged) and their option count in the log line.

## 8. Testing and docs

- Go: table tests for `toVariableFrame` (field picks, defaults, empty/duplicate rows, renames, limits,
  types), errors for unknown fields, sql `time_series` refusal, cancellation; fuzz the property-name
  conversion.
- Both validators: hint fixtures (MAN-NFR-02).
- Jest/RTL: editor (query picker, params with variables, mapping prefilled from hints, preview table,
  errors, `onChange` definition).
- e2e (`@grafana/plugin-e2e` `variableEditPage`): a Query variable on the mock API connection,
  `toDisplayPreviews([...])`; a multi-property variable used as `${env.aws_id}` in a panel on Grafana
  13.4; a chained variable.
- Docs: a "Variables" section in the README with examples for HTTP and SQL manifests, multi-property
  usage and version notes.

## 9. Rollout

| Phase | Scope                                                                                                                         | Requirements                         |
| ----- | ----------------------------------------------------------------------------------------------------------------------------- | ------------------------------------ |
| 0     | Spike: confirm the frame shape scenes parses into options and properties on Grafana 12.4, 13.1 and 13.4; record it in the RFC | —                                    |
| 1     | Backend `variable` block and `toVariableFrame`; `CustomVariableSupport` with query, params, Text/Value mapping and preview    | VAR-FR-01..04, VAR-SEC-*, VAR-NFR-01 |
| 2     | Properties and manifest hints; multi-property e2e                                                                             | VAR-FR-05..06                        |

**Definition of done per phase:** requirement rows Done with acceptance met; Go, Jest and e2e tests;
validator fixtures for hints; README section; screenshots refreshed.

## 10. Alternatives

1. **`metricFindQuery` only** (frontend `MetricFindValue[]`): simplest, but text/value only, no
   properties, and the mapping logic would live in the browser. Rejected.
2. **`DataSourceVariableSupport`** (reuse the panel query editor): no Text/Value mapping or preview.
   Rejected.
3. **Reshape frames in the browser**: possible, but duplicates limits and naming rules in TypeScript and
   leaves backend-only consumers without them. Rejected in favour of the backend `variable` block.

## 11. Pros and cons

**Pros:** closes a basic datasource gap; multi-property variables like PostgreSQL and Infinity; one
backend path, so security and limits are inherited; manifest hints make variables one click for users.

**Cons:** depends on scenes' frame parsing, which differs across Grafana versions (phase 0 spike);
another editor to maintain; large option lists still cost upstream calls on refresh.

## 12. Open questions

1. Should the option limit be configurable per connection? (Proposal: no; 10 000 fixed.)
2. Should variable queries be cached between refreshes? (Proposal: no; SCL-FR-04 covers caching later.)

## 13. Review log

Filled in by the review round.
