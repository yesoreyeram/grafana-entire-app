# RFC 0003: Query variables — a custom variable editor with preview, returning data frames with multiple properties

| Field          | Value                                                                                |
| -------------- | ------------------------------------------------------------------------------------ |
| Status         | Draft (revision 2, after persona review)                                             |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                    |
| Created        | 2026-12-20                                                                           |
| Area           | variables (new), ui, manifest, security                                              |
| Requirements   | [variables.md](../requirements/variables.md) (`VAR-*`, all `Proposed (RFC 0003)`)    |
| Related        | MAN-FR-14 (dependent dropdowns), RFC 0001 (`internal` queries, `columns`), SEC-FR-09 |
| Decision owner | Repository owner                                                                     |

## 1. Summary

Entire connections can't populate dashboard variables today: the datasource
(`src/datasource/datasource.ts`) has no `variables` support, so it offers nothing to a **Query**
variable. Users can reference existing variables in query params (UI-FR-09) but can't fill them from a
manifest.

This RFC adds **query variables**:

- a **custom variable editor** (Grafana `CustomVariableSupport`) where the user picks one of the
  manifest's queries, fills its params (dashboard variables allowed, for chained variables) and maps
  **Text**, **Value** and optional **Properties**;
- variable queries run through the **same backend path as panels** (`/api/ds/query`, `QueryData`), and
  the backend reshapes the result into one **data frame**: `__text`, `__value` and the chosen property
  fields, as PostgreSQL and Infinity do, so Grafana's **multi-property variables** work
  (`${env.aws_id}`);
- the backend **redacts** every option and property, applies **size budgets**, and drops upstream
  field metadata, because option values are stored in dashboard JSON and reused in later queries.

The plugin requires Grafana **13.2.0 or later** (`grafanaDependency` in `src/plugin.json`), and
multi-property variables are generally available since 13.1, so every supported Grafana has them; no
fallback is designed. If the dependency is ever lowered, a fallback and its test must come with it.

## 2. Background

- **Multi-property variables** (GA in Grafana 13.1): one option carries several properties, referenced
  as `${var.property}`
  ([what's new](https://grafana.com/whats-new/2026-06-23-mapping-one-variable-to-multiple-values-generally-available/)).
- **PostgreSQL**: a variable query returns any columns; Text Field / Value Field pick two (legacy:
  `__text` and `__value`), and "each column name becomes a property name"
  ([docs](https://grafana.com/docs/grafana/latest/datasources/postgres/template-variables/)).
- **Infinity**: columns `__text`/`__value` are used automatically, or a custom mapping; "each additional
  column in the result becomes a property"
  ([docs](https://grafana.com/docs/plugins/yesoreyeram-infinity-datasource/latest/variables/template-variables/)).
- Grafana's scenes `QueryVariable` parses a datasource's data frames into options and keeps extra
  fields as properties (scenes changelog: "QueryVariable: Ensure numeric value field is always added to
  MetricFindValue properties when parsing data frames"). Plugins provide their editor through
  `CustomVariableSupport`
  ([plugin-tools](https://grafana.com/developers/plugin-tools/how-to-guides/data-source-plugins/add-support-for-variables)).

**Phase 0 spike** (on 13.2 and on the newest release in the e2e matrix) confirms, before any code, and
records in this RFC: how scenes matches `__text`/`__value` and builds properties; whether core's
"Preview of values" shows properties; whether the editor receives a `range` prop; the `refId` scenes
gives custom variable queries; and whether `${var.prop}` resolves through `getTemplateSrv().replace`.

## 3. Goals and non-goals

**Goals:** any leaf query (http or sql) can populate a Query variable; a Grafana-consistent editor;
multi-property options; chained variables; the same security, limits, logs and metrics as panel queries.

**Non-goals:** ad-hoc filters and tag keys/values (later RFC); variables from pipeline queries before
RFC 0001 ships (they work automatically after); changing how variables are interpolated (UI-FR-09), apart
from the comma-splitting fix in §5.5.

## 4. Use cases

| #    | Use case                                                       | Result                                                                        |
| ---- | -------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| UC-1 | `$user` from the `users` query of the JSONPlaceholder manifest | text = name, value = id                                                       |
| UC-2 | `$user` with properties `username`, `email`                    | `${user}` = id, `${user:text}` = name, `${user.email}` usable in other panels |
| UC-3 | Chained: `$post` from `posts` with `userId = $user`            | Options refresh when `$user` changes                                          |
| UC-4 | `$env` from a SQL table with `aws_id`, `azure_id` properties   | As UC-2, over SQL                                                             |

## 5. Proposal

### 5.1 Variable query model

```ts
interface EntireVariableQuery {
  refId: string; // default 'EntireVariable'
  queryId: string; // a leaf query of the manifest
  params?: Record<string, string | string[]>; // may contain dashboard variables
  text?: string; // default: hint, else first string field
  value?: string; // default: hint, else the text field
  properties?: string[] | 'all'; // default: hint, else NONE
}
```

- **Properties are opt-in** (least privilege): by default only text and value are kept, because every
  property is stored in dashboard JSON and offered to every viewer as `${var.x}`. A manifest hint or an
  explicit list adds properties; `'all'` is stored only when the user picks "All", and the editor warns
  that every field of the upstream response will be stored in the dashboard.
- `query()` defaults `refId` and treats a string target (older JSON, provisioning) as an empty query.
- `onChange(query, definition)` sets a definition listing the property names, for example
  `users (text: name, value: id, properties: username, email)`, truncated to 120 characters.

### 5.2 Backend: one more shape of the same query

- `src/datasource/datasource.ts` sets `this.variables = new EntireVariableSupport(this)`, a
  `CustomVariableSupport` whose `query()` calls `datasource.query()` (so `applyTemplateVariables`,
  `filterQuery` and the backend path are the same as for panels) with the variable query.
- `pkg/plugin` adds an optional `variable` block to `queryModel`:
  `{"variable": {"text": "name", "value": "id", "properties": ["email"]}}`. The query runs exactly as a
  panel query (`runCancellable`, limits, host policy, SQL bound parameters, cancellation, logs, metrics),
  then `toVariableFrame` builds a **new** frame from it:
  1. **Server-side refusals** (before anything runs), each a 400 or 403, downstream: `variable` together
     with `draft` (for everyone); `variable` on a request from alerting or recording rules (`FromAlert`);
     a `format: time_series` sql query; an RFC 0001 `internal` query for query users (phase 1 depends on
     CMP-SEC-14's server check); an unknown text, value or property field (the message lists the
     available fields, redacted).
  2. **Row cap first:** at most **10 000** rows are read (more → truncated, notice), before any
     conversion.
  3. **Conversion to strings:** numbers with `strconv.FormatFloat(v, 'f', -1, 64)` (ints as integers;
     ids never become `1e+06`); times as RFC 3339 UTC; booleans `true`/`false`; a null value falls back
     to the text; a null property becomes an empty string; control characters and bidi overrides are
     stripped from `__text`.
  4. **Redaction:** `__text`, `__value` and every property go through the connection's `redact` (all
     secrets); a row whose `__value` changed by redaction is **dropped** (a secret must never become a
     stored variable value), and the notice counts dropped rows. `redact` matches exact, query-escaped and
     path-escaped forms; other encodings (for example a base64 basic-auth value) are a known limit tracked
     with AUTH-NFR-06 (#63).
  5. **Shape:** first field `__text`, second `__value`, then properties in the chosen order, all string
     fields with **empty field config** (no links, display names or units from upstream).
  6. **Rows:** rows with an empty `__text` are dropped; duplicate `__value` keeps the first row (as
     PostgreSQL), and the notice counts dropped duplicates (later rows' properties are lost).
  7. **Budgets:** at most **20 properties**; each text, value or property at most **1 024 characters**
     (runes, cut with a marker); and the whole frame at most **2 MiB** of serialized strings, checked while
     building (rows beyond it are dropped with a notice).
  8. **Property names** match `^[A-Za-z][A-Za-z0-9_]{0,63}$`: no leading `__` (Grafana's built-ins such
     as `__text`, `__all`, `__from`), not `text` or `value`. Other names are converted (invalid characters
     to `_`, a leading letter added), then de-duplicated with numeric suffixes (`a_b`, `a_b_2`); the
     notice lists renames.
- Notices are frame notices (warning severity) shown by the editor (§5.4).
- **Alerting:** `variable` is refused there; alert rules keep using panel queries.

### 5.3 Manifest hints (phase 2)

A leaf query may declare defaults for variable use:

```json
{ "id": "users", "variable": { "text": "name", "value": "id", "properties": ["username", "email"] } }
```

- Schema: `pkg/manifest/manifest.schema.json`, `src/shared/manifestSchema.ts`, both validators
  (MAN-NFR-02) and `compare.go`.
- Validators check property names everywhere, and that the hinted fields exist where fields are declared
  (`frame.fields` for http; for sql only once RFC 0001's `columns` exist, until then names only).
- A removed hinted field, or a change of a hint's text or value, is breaking (variables on dashboards
  would change meaning).

### 5.4 Editor (UX)

Built from `@grafana/ui`; layout consistent with the query editor (`InlineField labelWidth={12}` rows,
Combobox `width={40}`):

1. **Shared query picker:** the query Combobox, the params (`ParamField`, with dashboard variables for
   chained variables) and the "query removed from the manifest" alert move out of `QueryEditor.tsx` into
   a shared component used by both editors. `internal` queries are not offered (the server refuses them
   anyway).
2. **Mapping row:** "Text field" and "Value field" Comboboxes and a "Properties" `MultiCombobox` with
   `enableAllOption`. Options come first from the manifest's declared fields (`frame.fields`, later
   `columns`), merged with fields a run returned, and `createCustomValue` allows undeclared fields. While
   loading: `LoadingPlaceholder`; with no fields known: "Run the query to list its fields". A saved field
   that no longer exists is marked `invalid` inline. Choosing "All" shows the warning of §5.1.
3. **One preview, not two:** Grafana's variable edit page already runs the query on `onChange` and shows
   "Preview of values". The editor doesn't run its own automatic preview. It shows a compact **Fields and
   notices** summary from the last run (option count, renames, truncation, dropped rows, redacted rows).
   If the phase 0 spike shows core's preview doesn't display properties, a collapsed **Option properties**
   section adds a plain-text `InteractiveTable` (string cells, caption) of the first 20 options with their
   properties, filled only by an explicit **Show properties** button through `datasource.query()` with
   the editor's time range and cancellation (REL-FR-05). It adds nothing core already shows.
4. **States:** manifest load failure (reuse the query editor's `Alert`); query removed; zero options
   ("The query returned no options"); a run superseded by a param change keeps the previous summary,
   marked as stale.
5. **Accessibility:** stable ids (`entire-var-query`, `entire-var-text`, `entire-var-value`,
   `entire-var-properties`) matching `htmlFor`; `aria-live="polite"` for loading and errors; accessible
   names on buttons; keyboard-only flow; axe clean (UI-NFR-03); fits 1280 px (UI-NFR-07). Selectors join
   the central selectors file (UI-NFR-04). Editing a variable needs dashboard edit rights, so the app's
   read-only mode (UI-FR-11) doesn't apply.
6. Unresolved `${…}` left in params after interpolation (for example a property that doesn't exist) is
   reported as a warning in the summary and in the query editor, instead of being sent silently.

### 5.5 Variable values in panel queries (fixing comma-splitting)

`applyTemplateVariables` today calls `srv.replace(v, scopedVars, 'csv').split(',')` for array params, so
a value containing a comma splits into two values. Option values now come from upstream data, so this
would change what later queries select. The RFC changes it to collect values with a **formatter
function** (`srv.replace(v, scopedVars, (val) => { out.push(...[val].flat()); return ''; })`), with Jest
tests for values that contain commas (tracked as UI-FR-15, #64, so it can ship before this RFC).
Multi-value params are capped on the server at **1 000 values** (400 beyond), which bounds URL length and
SQL bind parameters. Resolved values stay user input: encoded in HTTP (SEC-FR-03), bound in SQL
(SQL-FR-03), never identifiers (SQL-FR-04).

## 6. Security considerations

| #   | Threat                                                                                                   | Mitigation                                                                                                                                                                                 | Req        |
| --- | -------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------- |
| T1  | Variable queries bypass panel-query protections.                                                         | Same `QueryData` path, host policy, limits, bound SQL, cancellation.                                                                                                                       | VAR-SEC-01 |
| T2  | Drafts, `internal` queries or alert contexts run as variables.                                           | Server refuses `variable`+`draft`, `variable` from alerting, `internal` for query users (§5.2); not an editor-only rule.                                                                   | VAR-SEC-01 |
| T3  | **A secret echoed by an upstream becomes a stored variable value** (dashboard JSON, snapshots, exports). | Every option and property redacted; rows whose value changed by redaction dropped; known encoding limits tracked (#63). Panel frames are not redacted today: tracked as AUTH-NFR-07 (#65). | VAR-SEC-02 |
| T4  | Markup, links or spoofed text in options.                                                                | Fresh fields with empty config; control and bidi characters stripped; plain-text preview; docs note Grafana's HTML sanitizer for Text panels.                                              | VAR-SEC-02 |
| T5  | Values with commas split into extra values; huge multi-value lists.                                      | Formatter-based collection (§5.5); 1 000 values per param on the server.                                                                                                                   | VAR-SEC-03 |
| T6  | Oversized option lists (memory, dashboard JSON, browser).                                                | 10 000 rows read, 20 properties, 1 024 runes per string, 2 MiB per frame.                                                                                                                  | VAR-NFR-01 |
| T7  | Property names shadow Grafana built-ins or collide.                                                      | Strict pattern, no `__` prefix, no `text`/`value`, de-duplication, fuzzed.                                                                                                                 | VAR-FR-03  |
| T8  | Over-sharing: every upstream field stored in dashboards.                                                 | Properties opt-in; "All" warns.                                                                                                                                                            | VAR-FR-05  |
| T9  | Entire option values used raw in other datasources (PromQL, `${var:raw}` in SQL, URLs).                  | Docs warning; optional hint `variable.valuePattern` (regex allow-list applied on the server; non-matching rows dropped with a notice).                                                     | VAR-FR-07  |
| T10 | Refresh amplification: a changed variable re-runs every dependent variable.                              | Same per-connection limits and metrics as panels; docs recommend "On dashboard load" for expensive queries; caching later (SCL-FR-04).                                                     | VAR-NFR-02 |

## 7. Observability

Variable queries are logged and counted like panel queries. The query log line gains `kind="variable"`
and the option count (never values); metric labels are unchanged. "Unknown field" errors are redacted.

## 8. Testing and docs

- **Go:** `toVariableFrame` table tests for every step of §5.2 (refusals; row cap at 10 000 and 10 001;
  conversions for int, float, large int, time, bool, null value and null property; redaction with an
  echo upstream and row drop; empty texts; duplicates; 20 and 21 properties; 1 024 and 1 025 runes with
  a multibyte case; the 2 MiB budget; renames and de-duplication), a fuzz target for property-name
  conversion (valid and unique), and the 1 000-value param cap.
- **Validators:** hint cases in `pkg/manifest/testdata/validation.json` (valid, unknown field, invalid
  property name, sql without `columns`) and `compare.json` (removed hinted field), in Go and TS.
- **Jest/RTL**, one acceptance per behaviour: picker and params; mapping defaults (from declared fields,
  hints, run results, custom values); summary and notices; the optional properties table (plain text,
  explicit run, fake timers, abort on supersede); `onChange` definition text; keyboard flow and axe; the
  comma-splitting fix.
- **e2e** (every Grafana version in the CI matrix, no version pinning): a provisioned "variables"
  dashboard (`provisioning/dashboards/`) on the JSONPlaceholder mock-API connection with `$user` (text
  `name`, value `id`, properties `username`, `email`) and `$post` chained on `userId`; `variableEditPage`
  with `toDisplayPreviews` for option texts; a panel asserting `${user.email}`. The mock API's `posts`
  filters by `userId` (added if missing). SQL stays in Go integration tests (TST-FR-06).
- **Docs:** a README "Variables" section (HTTP and SQL examples, properties, the over-sharing note, the
  cross-datasource warning); screenshots of the editor in light and dark themes.

## 9. Rollout

| Phase | Scope                                                                                                                                                                                | Requirements                        |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------- |
| 0     | Spike on 13.2 and the newest matrix version; results recorded here. Comma-splitting fix shipped separately.                                                                          | —                                   |
| 1     | Backend `variable` block with refusals, conversion, redaction, budgets, names; `CustomVariableSupport`; shared picker; mapping with text/value and explicit properties; summary; e2e | VAR-FR-01..05, VAR-SEC-_, VAR-NFR-_ |
| 2     | Manifest hints (schema, validators, compare) and `valuePattern`                                                                                                                      | VAR-FR-06..07                       |

**Definition of done per phase:** requirement rows Done with acceptance met; Go, Jest and e2e tests on
the whole matrix; validator fixtures; README section; screenshots refreshed.

## 10. Alternatives

1. **`metricFindQuery` only** (frontend `MetricFindValue[]`): text and value only, mapping in the
   browser. Rejected.
2. **`DataSourceVariableSupport`** (reuse the panel editor): no mapping. Rejected.
3. **Reshape in the browser**: duplicates limits, naming and redaction in TypeScript, and redaction
   needs the secrets, which the browser doesn't have. Rejected.
4. **Skip manifest hints in phase 1:** adopted (hints are phase 2).

## 11. Pros and cons

**Pros:** closes a basic datasource gap; multi-property variables like PostgreSQL and Infinity; one
backend path with server-side redaction and budgets; least-privilege properties.

**Cons:** depends on how scenes parses frames (spike); another editor to maintain; variables refreshes
still cost upstream calls.

## 12. Decisions on the open questions

1. **Configurable option limit?** No; fixed limits, reported in the editor's summary when they apply.
2. **Caching between refreshes?** No; SCL-FR-04 covers caching later.

## 13. Review log

| #   | Reviewer                          | Finding                                                                     | Resolution                                                                                         |
| --- | --------------------------------- | --------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| 1   | Security, System design (blocker) | Frame values aren't redacted today; option values are stored in dashboards  | Redaction in `toVariableFrame`, row drop, known limits, separate issue for panel frames (§5.2, T3) |
| 2   | Security, System design           | Limits allowed ~200 MB per variable                                         | 2 MiB frame budget; row cap before conversion; 1 000-value param cap (§5.2, §5.5)                  |
| 3   | System design, UX/testing         | Plugin requires Grafana ≥ 13.2; version fallbacks were moot                 | Removed; spike on 13.2 and newest (§1, §2)                                                         |
| 4   | Security                          | Draft, internal and alert refusals must be on the server                    | Server refusals (§5.2)                                                                             |
| 5   | Security                          | `properties: 'all'` by default over-shares                                  | Opt-in with warning (§5.1, T8)                                                                     |
| 6   | Security, System design           | Comma-splitting in `applyTemplateVariables` corrupts upstream values        | Formatter-based collection, separate issue (§5.5)                                                  |
| 7   | Security                          | Property names could shadow built-ins or collide                            | Stricter pattern, de-duplication, fuzz (§5.2)                                                      |
| 8   | Security                          | Upstream field config, markup, bidi text                                    | Fresh fields, stripping, plain-text preview (§5.2, §5.4)                                           |
| 9   | Security                          | Cross-datasource raw use; unresolved `${…}`                                 | T9 with `valuePattern`; warning for unresolved references                                          |
| 10  | System design                     | String conversion unspecified; refId; string targets; preview path          | §5.1, §5.2, §5.4                                                                                   |
| 11  | UX/testing                        | Two previews and double runs                                                | One automatic run (core); summary; optional explicit properties table (§5.4)                       |
| 12  | UX/testing                        | Mapping empty before a run; components; layout; states; accessibility       | §5.4                                                                                               |
| 13  | UX/testing                        | e2e pinned to one version and SQL data; untestable rows                     | Matrix-wide e2e on the mock API; requirements split with exact boundaries (§8)                     |
| 14  | System design                     | SQL hints can't be validated before RFC 0001 `columns`; schema touch points | Names only until then; schema files named; hints in phase 2 (§5.3)                                 |
