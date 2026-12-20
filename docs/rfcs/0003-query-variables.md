# RFC 0003: Query variables — a custom variable editor with preview, returning data frames with multiple properties

| Field          | Value                                                                                |
| -------------- | ------------------------------------------------------------------------------------ |
| Status         | Draft (revision 3, after Copilot and Codex review)                                   |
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
- the backend **drops any option that carries a connection secret**, applies **size budgets** before
  and after building the result, and drops upstream field metadata, because option values are stored in dashboard JSON and reused in later queries.

Option values come from upstream data and flow into later queries, so this RFC depends on three
fixes to existing gaps, which ship **before** phase 1 (§9):

- JSON request bodies escape interpolated values (SEC-FR-10, #67);
- integers in JSON responses keep their precision (HTTP-FR-13, #68);
- array params keep values that contain commas (UI-FR-15, #64).

It also depends on the redaction fixes for short secrets and sent credential forms (AUTH-NFR-06, #63).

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

**Phase 0 spike: a gate for acceptance, not a later step.** The points above come from documentation
and changelogs, not from tests against this plugin. Before this RFC is accepted, a spike runs on
13.2.0 and on the newest release in the e2e matrix, and its results are recorded in §2.1 with the
Grafana version for each. It must show:

1. how scenes matches `__text`/`__value` and builds properties from a frame;
2. how scenes stores property names, including hostile names (`constructor`, `toString`, names that
   differ only in case) — §5.2 step 8 is adjusted to what it shows;
3. whether core's "Preview of values" shows properties;
4. whether the editor receives a `range` prop, and the `refId` scenes gives custom variable queries;
5. whether `${var.prop}` resolves through `getTemplateSrv().replace`, for single-value and multi-value
   variables, with the formatter function of §5.5;
6. whether Grafana sends the `FromAlert` header for **alert rule and recording rule** evaluation.

If any result contradicts this RFC, the RFC is revised before acceptance. If Grafana gives no trusted
signal for recording rules, the refusal in §5.2 is narrowed to what is verified, and §5.2 relies on
`variable` frames holding only string fields, which a recording rule can't record.

### 2.1 Spike results

_To be filled in by the phase 0 spike before acceptance._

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
  text: string; // required; the editor pre-fills it (hint, else first declared string field)
  value: string; // required; the editor pre-fills it (hint, else the text field)
  properties?: string[]; // explicit list only; default NONE
}
```

- **Text and value are explicit.** The backend has no defaults: a `variable` block without `text` and
  `value` is a 400. The editor pre-fills both visibly, and saves what is shown, so the stored query
  always names the fields it reads.
- **Properties are opt-in and always an explicit list** (least privilege): by default none, because
  every property is stored in dashboard JSON and offered to every viewer as `${var.x}`. There is no
  stored "all": the editor's **Select all** expands to the field names known at that moment, with a
  warning that each will be stored in the dashboard. A field that appears upstream later is never
  added by itself.
- **Manifest hints never enable properties.** A hint's properties (phase 2, §5.3) appear only as a
  **Use suggested properties** button that lists them, warns, and adds them on click. A manifest
  change never changes a saved variable's list.
- `query()` defaults `refId` and treats a string target (older JSON, provisioning) as an empty query.
- `onChange(query, definition)` sets a definition listing the property names, for example
  `users (text: name, value: id, properties: username, email)`, truncated to 120 characters.

### 5.2 Backend: one more shape of the same query

- `src/datasource/datasource.ts` sets `this.variables = new EntireVariableSupport(this)`, a
  `CustomVariableSupport` whose `query()` calls `datasource.query()` (so `applyTemplateVariables`,
  `filterQuery` and the backend path are the same as for panels) with the variable query.
- `pkg/plugin` adds an optional `variable` block to `queryModel`:
  `{"variable": {"text": "name", "value": "id", "properties": ["email"]}}`. The query runs exactly as a
  panel query (`runCancellable`, host policy, SQL bound parameters, cancellation, logs, metrics), with
  **tighter input limits** (step 2), then `toVariableFrame` builds a **new** frame from it:
  1. **Server-side refusals** (before anything runs), each a 400 or 403, downstream: `variable` together
     with `draft` (for everyone); `variable` on a request from alerting or recording rules (`FromAlert`,
     scope confirmed by the phase 0 spike); a `format: time_series` sql query; an RFC 0001 `internal`
     query for query users (phase 1 depends on CMP-SEC-14's server check); a missing `text` or `value`;
     an unknown text, value or property field (the message lists the available fields, redacted).
  2. **Input limits before materialisation.** These bound peak work, not only the result:
     - HTTP: the body read is at most **4 MiB** (or the connection's response limit, if lower; over it,
       a 400 downstream error). Rows are cut to **10 001** before any column is built (the extra row only
       detects truncation). Only the mapped fields (text, value, properties) become columns.
     - SQL: the statement runs with a row limit of 10 001 instead of the connection's default
       (`models.DefaultRowLimit`, 100 000).
     - A single cell over 64 KiB drops its row (notice) before conversion. A SQL driver still reads
       that one cell into memory once; that cost is bounded by the 10 001-row scan.

     A result over 10 000 rows is cut to 10 000, with a notice.

  3. **Conversion to strings, exact:**
     - integers exactly: `int64` and `uint64` in base 10; HTTP JSON numbers as `json.Number` (HTTP-FR-13,
       #68), so IDs above 2^53 are never rounded;
     - a non-integer number as `strconv.FormatFloat(v, 'g', -1, 64)`;
     - a number that the source already decoded as `float64`, outside ±2^53 and integral, drops its
       row (notice), because it can't be shown to be exact;
     - times as RFC 3339 UTC; booleans `true`/`false`;
     - a null value falls back to the text; a null property becomes an empty string;
     - control characters and bidi overrides stripped from `__text`.
  4. **Redaction, as a drop rule.** A row is **dropped** (notice counts it, never names it) when
     `__text`, `__value` or any property:
     - **equals**, in full, any non-empty connection secret, of any length (password, token, API key,
       client key, secret config values), or a credential form the plugin sends: the Basic
       `Authorization` value with and without its prefix, the `Bearer` form and the API key as sent;
     - **contains** any of those of 3 bytes or more, raw, query-escaped or path-escaped.

     A secret of one or two bytes is matched only as a whole value. As a substring it cannot be told
     apart from ordinary text. This is the stated limit of the guarantee: _no stored option text,
     value or property equals a connection secret or credential the plugin sends, or contains one of 3
     bytes or more._ A value that is sensitive upstream but isn't a connection secret (say, another
     user's token in the response) can't be recognised by the plugin. That is why text and value are
     explicit choices and properties are opt-in (§5.1). The shared matcher comes from AUTH-NFR-06 (#63),
     a phase 1 prerequisite. Panel frames aren't redacted today (AUTH-NFR-07, #65).

  5. **Shape:** first field `__text`, second `__value`, then properties in the chosen order, all string
     fields with **empty field config** (no links, display names or units from upstream).
  6. **Rows:** rows with an empty `__text` are dropped; duplicate `__value` keeps the first row (as
     PostgreSQL), and the notice counts dropped duplicates (later rows' properties are lost).
  7. **Budgets, never changing an identity:**
     - at most **20 properties**;
     - `__text` at most **1 024 runes**, cut with a marker (display only);
     - `__value` and each property at most 1 024 runes. A longer one **drops the row** (notice), because
       a truncated value would send a different ID to later queries, or merge distinct rows;
     - the frame at most **2 MiB** of serialized strings, checked while building. Rows beyond it are
       dropped, with a notice.
  8. **Property names** match `^[A-Za-z][A-Za-z0-9_]{0,63}$` and are compared **case-insensitively**
     for every rule below.
     - **Reserved:** `text`, `value`, any leading `__` (Grafana's built-ins such as `__text`, `__all`,
       `__from`), and the names `Object.prototype` defines (`constructor`, `prototype`, `toString`,
       `toLocaleString`, `valueOf`, `hasOwnProperty`, `isPrototypeOf`, `propertyIsEnumerable`).
       The phase 0 spike may extend the list.
     - **Converted:** invalid characters become `_`, and a leading letter is added; a reserved name
       gets the suffix `_prop`.
     - **De-duplicated:** numeric suffixes (`a_b`, `a_b_2`), with the base cut so the **final** name is
       at most 64 characters; uniqueness is checked after suffixing.

     The notice lists renames. The frontend reads properties with `Object.hasOwn` and maps created with
     `Object.create(null)`, never through `in` or the prototype chain.
- Notices are frame notices (warning severity). The frame's `meta.custom` also carries the
  **source field names** (§5.4), never values: at most 100 names, each sanitised by step 8's
  conversion and redacted.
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
- Hints only pre-fill a **new** variable's text and value and offer suggested properties (§5.1); a
  saved variable never reads hints at run time, so a manifest change can't add stored fields.

### 5.4 Editor (UX)

Built from `@grafana/ui`; layout consistent with the query editor (`InlineField labelWidth={12}` rows,
Combobox `width={40}`):

1. **Shared query picker:** the query Combobox, the params (`ParamField`, with dashboard variables for
   chained variables) and the "query removed from the manifest" alert move out of `QueryEditor.tsx` into
   a shared component used by both editors. `internal` queries are not offered (the server refuses them
   anyway).
2. **Mapping row:** "Text field" and "Value field" Comboboxes (required, pre-filled as §5.1) and a
   "Properties" `MultiCombobox` with a **Select all** action that expands to an explicit list (§5.1).
   Options come from the manifest's declared fields (`frame.fields`, later `columns`), merged with the
   source field names of the editor's last **Check fields** run (item 3), and `createCustomValue`
   allows undeclared fields. While loading: `LoadingPlaceholder`; with no fields known: "Check fields to
   list them". A saved field that no longer exists is marked `invalid` inline.
3. **Data path for the editor.** Grafana's variable edit page runs the query on `onChange` and shows
   "Preview of values", but that result doesn't reach the plugin's editor, so the editor has its own
   explicit path:
   - a **Check fields** button runs the variable query once through `datasource.query()`, with the
     editor's time range;
   - the response's frame notices and `meta.custom` source field names (§5.2) fill the **Fields and
     notices** summary: option count, source fields, renames, truncation, and dropped rows by reason;
   - the run is held in the component's own state, keyed by a run id. A newer run, a change of query or
     params, or unmount cancels the older one (REL-FR-05), and a summary from an older query is marked
     **stale**. Two editors open at once share no state;
   - there is no automatic run, so a variable is never run twice per change.

   If the phase 0 spike shows core's preview doesn't display properties, the same response also fills a
   collapsed **Option properties** plain-text `InteractiveTable` (string cells, caption) of the first 20
   options. It adds nothing core already shows.

4. **States:** manifest load failure (reuse the query editor's `Alert`); query removed; zero options
   ("The query returned no options"); a cancelled or superseded run keeps the previous summary, marked
   as stale.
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
would change what later queries select. UI-FR-15 (#64) fixes it before phase 1, with this algorithm for
each element of an array param:

1. **Exactly one variable reference** (`$v`, `${v}`, `${v.prop}`, `${v:fmt}`, `[[v]]`, nothing else
   in the element): expanded with a formatter function that collects the variable's values as an
   array, so a multi-value variable yields one element per value, and a value with a comma stays one
   element.
2. **Anything else** (literal text, `prefix-$v`, several references): the element becomes **one**
   string, the full return value of `srv.replace(element, scopedVars)`. Nothing is dropped and nothing
   is split. A multi-value variable inside such an element is refused in the editor and on the server
   (400, "a multi-value variable must be a whole element"), because joining its values would hide them
   in one string.
3. **Literal elements** (no reference) are kept as they are.

A scalar param uses the same rules with a single element. Jest tests cover:

- a literal array entry;
- `prefix-$v` with single-value and multi-value variables;
- two references in one element;
- a value with a comma;
- `${v.prop}` with a single-value and a multi-value variable;
- an unknown variable.

**Server-side param budgets**, for every query (not only variables), checked before any URL or
statement is built, each a 400 downstream:

- at most **1 000 values** per multi-value param;
- at most **4 KiB** per value;
- at most **64 KiB** of param values per query;
- at most **2 000 SQL bind parameters** per statement, or the driver's own limit if lower (SQL Server
  allows 2 100).

Callers that bypass the editor hit the same limits.

Resolved values stay user input: encoded in HTTP paths and queries (SEC-FR-03), escaped by position in
JSON bodies (SEC-FR-10, #67), bound in SQL (SQL-FR-03), never identifiers (SQL-FR-04).

## 6. Security considerations

| #   | Threat                                                                                                   | Mitigation                                                                                                                                                                                                                                                                                                         | Req        |
| --- | -------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------- |
| T1  | Variable queries bypass panel-query protections.                                                         | Same `QueryData` path, host policy, bound SQL, cancellation; tighter input limits (§5.2 step 2).                                                                                                                                                                                                                   | VAR-SEC-01 |
| T2  | Drafts, `internal` queries or alert contexts run as variables.                                           | Server refuses `variable`+`draft`, `variable` from alerting, `internal` for query users (§5.2); not an editor-only rule. Recording-rule scope confirmed by the phase 0 spike (§2).                                                                                                                                 | VAR-SEC-01 |
| T3  | **A secret echoed by an upstream becomes a stored variable value** (dashboard JSON, snapshots, exports). | Drop rule over text, value and properties: whole-value match for every non-empty secret and sent credential form, substring match from 3 bytes (§5.2 step 4); stated limit of the guarantee; explicit text/value and opt-in properties for sensitive upstream data. Prerequisite #63; panel frames tracked as #65. | VAR-SEC-02 |
| T4  | Markup, links or spoofed text in options.                                                                | Fresh fields with empty config; control and bidi characters stripped; plain-text preview; docs note Grafana's HTML sanitizer for Text panels.                                                                                                                                                                      | VAR-SEC-02 |
| T5  | Values with commas split; literals lost; huge or many params.                                            | Algorithm of §5.5 (#64); server budgets per value, per param, per query and per statement.                                                                                                                                                                                                                         | VAR-SEC-03 |
| T6  | Oversized option lists (memory, dashboard JSON, browser).                                                | Input limits before materialisation (4 MiB body, 10 001 rows, mapped columns only, 64 KiB cells); output budgets of 20 properties, 1 024 runes, 2 MiB.                                                                                                                                                             | VAR-NFR-01 |
| T7  | Property names shadow Grafana built-ins, JavaScript prototype names, or collide.                         | Strict pattern, case-insensitive reserved list including `Object.prototype` names, final-length uniqueness, `Object.hasOwn` in the frontend; fuzzed; spike checks scenes (§5.2 step 8).                                                                                                                            | VAR-FR-03  |
| T8  | Over-sharing: upstream fields stored in dashboards.                                                      | Properties opt-in and always an explicit list; no stored "all"; hints only suggest; manifest changes never add fields (§5.1).                                                                                                                                                                                      | VAR-FR-05  |
| T9  | Entire option values used raw in other datasources (PromQL, `${var:raw}` in SQL, URLs).                  | Docs warning; optional hint `variable.valuePattern` (regex allow-list applied on the server; non-matching rows dropped with a notice).                                                                                                                                                                             | VAR-FR-07  |
| T10 | Refresh amplification: a changed variable re-runs every dependent variable.                              | Same per-connection limits and metrics as panels; docs recommend "On dashboard load" for expensive queries; caching later (SCL-FR-04).                                                                                                                                                                             | VAR-NFR-02 |
| T11 | **Chained values inject structure into JSON request bodies** (quotes, backslashes, newlines).            | Context-aware body rendering, and the body must parse as JSON (SEC-FR-10, #67), shipped before phase 1; e2e and Go tests with `${var.prop}` in a POST body.                                                                                                                                                        | VAR-SEC-03 |
| T12 | Rounded or truncated IDs select the wrong rows in later queries.                                         | Exact integer conversion (HTTP-FR-13, #68); unsafe float IDs and overlong values drop the row, never truncate (§5.2 steps 3, 7).                                                                                                                                                                                   | VAR-FR-02  |

## 7. Observability

Variable queries are logged and counted like panel queries. The query log line gains `kind="variable"`
and the option count (never values); metric labels are unchanged. "Unknown field" errors are redacted.

## 8. Testing and docs

- **Go:** `toVariableFrame` table tests for every step of §5.2:
  - refusals, including a missing `text` or `value`;
  - input limits, asserting peak work and not only the final frame: an HTTP body at 4 MiB and one byte
    over; rows at 10 000 and 10 001; a SQL statement run with the 10 001 row limit; only the mapped
    columns built from a 50-column response; a 64 KiB + 1 cell;
  - conversions: int64, uint64 max, `9007199254740993` from HTTP (`json.Number`) and from SQL, a
    float, an integral float above 2^53 (row dropped), time, bool, null value and null property;
  - the drop rule with an echo upstream: a secret in text, in value and in a property; one-byte and
    two-byte secrets as whole values; the Basic `Authorization` value with and without its prefix; a
    `Bearer` token; the API key; query- and path-escaped forms;
  - empty texts; duplicates; 20 and 21 properties; `__text` cut at 1 024 runes with a multibyte case;
    a `__value` or property of 1 025 runes (row dropped); the 2 MiB budget;
  - names: reserved names in any case (`Constructor`, `TOSTRING`, `Text`), case-only collisions,
    suffixing at 64 characters;
  - source field names in `meta.custom`: 100-name cap, sanitised, redacted.

  Plus:
  - fuzz targets for property-name conversion (valid, unique, never reserved, at most 64 characters)
    and for the drop rule (no output contains a secret);
  - server param budgets at and over each limit, including SQL Server's 2 100 binds;
  - JSON body rendering with `${var.prop}` values holding quotes, backslashes and newlines
    (SEC-FR-10).

- **Validators:** hint cases in `pkg/manifest/testdata/validation.json` (valid, unknown field, invalid
  or reserved property name, sql without `columns`) and `compare.json` (removed hinted field), in Go and
  TS.
- **Jest/RTL**, one acceptance per behaviour:
  - picker and params;
  - text and value pre-filled and saved;
  - **Select all** expands to an explicit list; **Use suggested properties** adds hints only on click;
  - **Check fields**: summary, notices and source fields;
  - a superseded run is cancelled and marked stale (fake timers);
  - two editors at once don't share state;
  - the optional properties table (plain text);
  - hostile property names read with `Object.hasOwn`;
  - `onChange` definition text;
  - keyboard flow and axe;
  - every case of the §5.5 algorithm.
- **e2e** (every Grafana version in the CI matrix, no version pinning): a provisioned "variables"
  dashboard (`provisioning/dashboards/`) on the JSONPlaceholder mock-API connection with:
  - `$user` (text `name`, value `id`, properties `username`, `email`), and `$post` chained on
    `userId`;
  - `variableEditPage` with `toDisplayPreviews` for option texts;
  - a panel asserting `${user.email}`;
  - a POST query whose body uses `${user.username}`, where the mock API echoes the body and the
    panel asserts it has exactly the template's keys.

  The mock API's `posts` filters by `userId` (added if missing). SQL stays in Go integration tests
  (TST-FR-06).

- **Spike regression:** the phase 0 findings (§2.1) become e2e or Jest tests on every matrix
  version, so a Grafana upgrade that changes frame parsing, property naming or `FromAlert` fails CI.
- **Docs:** a README "Variables" section (HTTP and SQL examples, properties, the over-sharing note, the
  cross-datasource warning); screenshots of the editor in light and dark themes.

## 9. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                      | Requirements                                  |
| ----- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------- |
| 0     | **Before acceptance:** spike on 13.2.0 and the newest matrix version, results in §2.1. **Before phase 1:** prerequisites shipped on their own: UI-FR-15 (#64), SEC-FR-10 (#67), HTTP-FR-13 (#68), AUTH-NFR-06 (#63).                                                       | —                                             |
| 1     | Backend `variable` block with refusals, input limits, conversion, drop rule, budgets, names, source field names; param budgets; `CustomVariableSupport`; shared picker; required text/value and explicit properties; Check fields and summary; spike regression tests; e2e | VAR-FR-01..05, VAR-SEC-01..03, VAR-NFR-01..02 |
| 2     | Manifest hints (schema, validators, compare; suggestions only) and `valuePattern`                                                                                                                                                                                          | VAR-FR-06..07                                 |

Phase 1 does not start while any phase 0 prerequisite is open.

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

**Cons:** depends on how scenes parses frames (spike, a gate for acceptance); four prerequisite fixes
before phase 1; another editor to maintain; the editor needs an explicit Check fields run; variable
refreshes still cost upstream calls.

## 12. Decisions on the open questions

1. **Configurable option limit?** No; fixed limits, reported in the editor's summary when they apply.
2. **Caching between refreshes?** No; SCL-FR-04 covers caching later.
3. **A stored `properties: 'all'`?** No; only explicit lists (§5.1), so a field can't reach dashboards
   without an editor choosing it.
4. **Truncate long values?** Only `__text`; values and properties drop the row instead (§5.2 step 7).

## 13. Review log

| #   | Reviewer                             | Finding                                                                                                                        | Resolution                                                                                                                                                                             |
| --- | ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | Security, System design (blocker)    | Frame values aren't redacted today; option values are stored in dashboards                                                     | Redaction in `toVariableFrame`, row drop, known limits, separate issue for panel frames (§5.2, T3)                                                                                     |
| 2   | Security, System design              | Limits allowed ~200 MB per variable                                                                                            | 2 MiB frame budget; row cap before conversion; 1 000-value param cap (§5.2, §5.5)                                                                                                      |
| 3   | System design, UX/testing            | Plugin requires Grafana ≥ 13.2; version fallbacks were moot                                                                    | Removed; spike on 13.2 and newest (§1, §2)                                                                                                                                             |
| 4   | Security                             | Draft, internal and alert refusals must be on the server                                                                       | Server refusals (§5.2)                                                                                                                                                                 |
| 5   | Security                             | `properties: 'all'` by default over-shares                                                                                     | Opt-in with warning (§5.1, T8)                                                                                                                                                         |
| 6   | Security, System design              | Comma-splitting in `applyTemplateVariables` corrupts upstream values                                                           | Formatter-based collection, separate issue (§5.5)                                                                                                                                      |
| 7   | Security                             | Property names could shadow built-ins or collide                                                                               | Stricter pattern, de-duplication, fuzz (§5.2)                                                                                                                                          |
| 8   | Security                             | Upstream field config, markup, bidi text                                                                                       | Fresh fields, stripping, plain-text preview (§5.2, §5.4)                                                                                                                               |
| 9   | Security                             | Cross-datasource raw use; unresolved `${…}`                                                                                    | T9 with `valuePattern`; warning for unresolved references                                                                                                                              |
| 10  | System design                        | String conversion unspecified; refId; string targets; preview path                                                             | §5.1, §5.2, §5.4                                                                                                                                                                       |
| 11  | UX/testing                           | Two previews and double runs                                                                                                   | One automatic run (core); summary; optional explicit properties table (§5.4)                                                                                                           |
| 12  | UX/testing                           | Mapping empty before a run; components; layout; states; accessibility                                                          | §5.4                                                                                                                                                                                   |
| 13  | UX/testing                           | e2e pinned to one version and SQL data; untestable rows                                                                        | Matrix-wide e2e on the mock API; requirements split with exact boundaries (§8)                                                                                                         |
| 14  | System design                        | SQL hints can't be validated before RFC 0001 `columns`; schema touch points                                                    | Names only until then; schema files named; hints in phase 2 (§5.3)                                                                                                                     |
| 15  | Copilot (security, high)             | Chained values can inject JSON body structure: `buildRequest` renders the body without escaping (verified, a gap on mvp today) | SEC-FR-10 (#67) is a phase 1 prerequisite; T11; body tests (§1, §5.5, §8)                                                                                                              |
| 16  | Copilot (security, high); Codex (P2) | `redact` skips secrets under 3 bytes and the Basic header form; the guarantee was absolute                                     | Drop rule with whole-value match for every non-empty secret and sent credential forms; stated limit; explicit text/value; #63 scope extended and made a prerequisite (§5.2 step 4, T3) |
| 17  | Copilot (security)                   | Caps applied after HTTP and SQL results are fully built                                                                        | Input limits before materialisation: 4 MiB body, 10 001 rows, mapped columns only, 64 KiB cells; SQL row limit (§5.2 step 2)                                                           |
| 18  | Copilot (security)                   | A count cap doesn't bound value size or total binds                                                                            | Server param budgets per value, param, query and statement, for every query (§5.5)                                                                                                     |
| 19  | Copilot (security)                   | Names like `constructor`, `toString`; case collisions; length after suffixing                                                  | Case-insensitive reserved list with `Object.prototype` names; final-length uniqueness; `Object.hasOwn`; spike check (§5.2 step 8)                                                      |
| 20  | Copilot (security)                   | Hints enabled properties without opt-in                                                                                        | Hints only suggest, on click; no stored "all"; manifest changes never add fields (§5.1, §5.3)                                                                                          |
| 21  | Copilot (design)                     | The formatter dropped literals and prefixes                                                                                    | Full algorithm for whole references, mixed elements and literals; multi-value in mixed elements refused (§5.5, #64)                                                                    |
| 22  | Copilot (design)                     | Field discovery and the summary had no data path                                                                               | Explicit Check fields run, `meta.custom` source field names, run-id state, cancellation, stale marking (§5.2, §5.4)                                                                    |
| 23  | Copilot (design)                     | Truncated values change identities; HTTP numbers lose precision above 2^53 (verified)                                          | Values and properties never truncated (row dropped); exact integers; HTTP-FR-13 (#68) prerequisite (§5.2 steps 3, 7, T12)                                                              |
| 24  | Copilot (design)                     | Scenes, preview, interpolation and `FromAlert` were assumptions                                                                | Phase 0 spike is an acceptance gate with recorded results, narrowed claims if needed, and regression tests (§2, §2.1, §8)                                                              |
