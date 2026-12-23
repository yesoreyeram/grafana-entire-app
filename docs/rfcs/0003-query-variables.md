# RFC 0003: Query variables — a custom variable editor with preview, returning data frames with multiple properties

| Field          | Value                                                                                |
| -------------- | ------------------------------------------------------------------------------------ |
| Status         | Accepted (2026-12-23), merged in #66 as `134c0ec`                                    |
| Approvals      | See [Acceptance record](#acceptance-record)                                          |
| Epic           | #98                                                                                  |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                    |
| Created        | 2026-12-20                                                                           |
| Area           | variables (new), ui, manifest, security                                              |
| Requirements   | [variables.md](../requirements/variables.md) (`VAR-*`, all `Todo`)                   |
| Related        | MAN-FR-14 (dependent dropdowns), RFC 0001 (`internal` queries, `columns`), SEC-FR-09 |
| Decision owner | Repository owner; merging delegated on 2026-12-23                                    |

## Acceptance record

### Approvals

| Reviewer                                          | On                    | Outcome                                                                                  |
| ------------------------------------------------- | --------------------- | ---------------------------------------------------------------------------------------- |
| Personas: security, system design, UX/UI, testing | revision 1            | Findings resolved in revision 2                                                          |
| Codex                                             | `956ab34`             | No findings                                                                              |
| Copilot                                           | `956ab34`, 2026-12-21 | No new findings                                                                          |
| CI                                                | `956ab34`             | Green                                                                                    |
| Owner                                             | 2026-12-23            | Delegated: "You can merge RFCs on your own like any other PR once the validations done." |

The separate Codex security review was requested but never started; the Codex review of the head covers it.

### Key decisions changed in review

- Panel frames and variable options no longer rely on the shared redactor alone: a row whose text, value or property matches a secret is **dropped**, checked before and after normalisation (rows 1, 14–43).
- Variable queries are **refused** on connections with a secret under 3 bytes, instead of accepting the gap (row 47).
- ClickHouse: only `readonly=0` profiles are eligible, because an inline `SETTINGS` clause can lift the limits on the others (row 55).
- Pipeline queries can't populate variables; the claim that they work automatically was removed (row 65).
- Run status shared with the editor carries a fixed error class, never message text (row 62).

### Revisit during implementation

- A driver reads one SQL cell or one ClickHouse block completely before the plugin can measure it, so memory for it is bounded only by the database (§5.2 step 2). Recheck when a driver allows a hard limit.
- Every reference to RFC 0001 (`internal` queries, `columns`, pipeline variables) waits: RFC 0001 is dismissed. Phase 1 must not depend on them.
- Option caching stays out of scope until SCL-FR-04 (RFC 0013) is settled.
- The spike covered Grafana 13.2.0 and 13.4.0; rerun its regression tests when the minimum version changes.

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
  the backend reshapes the result into one **data frame** in the shape Grafana's scenes actually reads
  (verified in §2.1): string fields named `text` and `value`, then the chosen property fields with
  lowercase names, so Grafana's **multi-property variables** work (`${env.aws_id}`);
- the backend **drops any option that carries a connection secret**, applies **size budgets** while it
  reads the result, and drops upstream field metadata, because option values are offered to every
  viewer, kept in the dashboard's current selection, and reused in later queries.

Option values come from upstream data and flow into later queries, so this RFC depends on four
fixes to existing gaps, each shipped on `mvp` **before** phase 1 (§9):

- JSON request bodies escape interpolated values (SEC-FR-10, #67): **done** on `mvp`;
- the redaction fixes for short secrets and sent credential forms (AUTH-NFR-06, #63): **done** on
  `mvp` (`pkg/plugin/redact.go`);
- integers in JSON responses keep their precision (HTTP-FR-13, #68): open;
- array params keep values that contain commas (UI-FR-15, #64): open.

The plugin requires Grafana **13.2.0 or later** (`grafanaDependency` in `src/plugin.json`), and
multi-property variables are generally available since 13.1, so every supported Grafana has them; no
fallback is designed. If the dependency is ever lowered, a fallback and its test must come with it.

## 2. Background

- **Multi-property variables** (GA in Grafana 13.1): one option carries several properties, referenced
  as `${var.property}`
  ([what's new](https://grafana.com/whats-new/2026-06-23-mapping-one-variable-to-multiple-values-generally-available/)).
- **PostgreSQL** and **Infinity** map `__text`/`__value` (or chosen fields) themselves and let extra
  columns become properties
  ([PostgreSQL](https://grafana.com/docs/grafana/latest/datasources/postgres/template-variables/),
  [Infinity](https://grafana.com/docs/plugins/yesoreyeram-infinity-datasource/latest/variables/template-variables/)).
  That is each plugin's own conversion: the spike (§2.1, result 1) shows scenes itself reads fields
  named `text` and `value`, not `__text`/`__value`.
- Grafana's scenes `QueryVariable` parses a datasource's data frames into options and keeps extra
  fields as properties. Plugins provide their editor through `CustomVariableSupport`
  ([plugin-tools](https://grafana.com/developers/plugin-tools/how-to-guides/data-source-plugins/add-support-for-variables)).

**Phase 0 spike: a gate for acceptance.** It ran on 13.2.0 and 13.4.0 (the newest release in the e2e
matrix) and answered six questions: how scenes builds options and properties from a frame; how it
stores property names, hostile ones included; whether core's preview shows properties; the editor's
props and the `refId` sent; how `${var.prop}` and formatter functions behave; and whether `FromAlert`
is sent for alert and recording rules. Revision 4 applies every result; §2.1 records them and §8 turns
them into regression tests.

### 2.1 Spike results

Run on 2026-12-20 against local Grafana **13.2.0** (`f681b1359f`) and **13.4.0** (`e360c799ed`), with
a throwaway prototype (a `CustomVariableSupport` whose `query()` calls `datasource.query()`, and a
backend that returns fixed frames); the prototype was not merged. Both versions gave the same result
for every question. The evidence files (Playwright outputs, screenshots, header logs with tokens
removed) stayed in the spike's workspace and are named below by file only; §8's spike regression
tests reproduce each result in CI. Option and property data were read from the dashboard's scene state
(`window.__grafanaSceneContext`); interpolation was run through `getTemplateSrv().replace` in the
page.

1. **Options from a frame.** Scenes does **not** recognise `__text` and `__value`. It lowercases each
   field's display name, takes the field named `value` (string or number) as the value and `text`
   (string) as the text. With neither, the first string or number field is both. `__text` and
   `__value` only become ordinary properties: a frame `__text`, `__value` gave options with value
   `Alice`, not `1`. Every string and number field becomes a property, `text` and `value`
   included. The name is the **display name**: a field `Value` in a frame named `I` became property
   `i`, and `displayNameFromDS` renamed a property. Number properties stay JS numbers:
   9007199254740993 became 9007199254740992. Evidence: `p3-13.2.0.out`, `p3-13.4.0.out` (shapes A–I),
   matching scenes' `toMetricFindValues` (saved as `toMetricFindValues.ts`).
2. **Property names.** Names are stored **lowercased**. `email` and `Email` collide and the later
   field wins (`${u.email}` gave `CAROL@X`); `${u.Email}` is always empty. A field `Value` overwrote
   the property `value` (`${u.value}` gave `V-c` while `${u}` gave `3,x`). A `__proto__` field was
   dropped silently. `constructor`, `toString` and `prototype` were stored, but scenes looks up
   `${var.path}` through a plain-object cache, so `${u.constructor}` gave `[object Object]`,
   `${u.toString}` gave `[object Undefined]`, `${u.hasOwnProperty}` and `${u.valueOf}` threw, and
   `${u.__proto__}` threw and broke the Text panel ("An unexpected error happened"). This happens
   whether or not the property exists; the plugin can't fix it, only avoid such names. `prototype`
   resolved normally (`proto-c`). For a multi-value variable, `${m.constructor}` passed whole
   property objects to the formatter. Evidence: `p2-13.4.0.out` (first run, `__text`/`__value`
   frame), `p2J-13.2.0.out`, `p2J-13.4.0.out`, `dashboard-13.4.0.png`.
3. **Preview of values.** Core's preview shows properties: a table with one column per property
   (lowercased names, `text` and `value` included) and one row per option. Evidence:
   `p5-13.2.0-preview.out`, `p5-13.4.0-preview.out`, `var-pane-after-13.2.0.png`,
   `var-pane-after-13.4.0.png`.
4. **Editor props and `refId`.** The editor receives `data`, `datasource`, `history`, `onBlur`,
   `onChange`, `onRunQuery`, `query` and `range`; `range` is the dashboard's time range. `data` was
   always `{state: Done, series: []}`, also after **Run query**, so the preview's result doesn't reach
   the editor. `onChange` (with and without a definition) ran no query; **Run query** and **Apply**
   each ran one. Scenes passes the stored query as it is: with `refId: 'EntireVariable'` that refId
   is sent; with no `refId` the target has none, the server names it `A`, the response doesn't match
   and the variable gets **0 options** with no error. A string query arrives as a string.
   `request.app` is `dashboard`. Evidence: `p5-13.2.0.out`, `p5-13.4.0.out`, `p6-13.2.0.out`,
   `p6-13.4.0.out`.
5. **`${var.prop}` through `getTemplateSrv().replace`.** Single-value: `${u.email}` gave `CAROL@X`;
   an unknown property gave an empty string. Multi-value: `${m.aws_id}` gave `{aws-a,aws-c,comma}`
   and `${m.aws_id:csv}` gave `aws-a,aws-c,comma`, so a comma inside a value can't be told apart
   (§5.5). A formatter function receives two arguments, `(value, variable)`: a string for a
   single-value variable, an array for a multi-value one, also for `${m.prop}` (one entry per
   selected option, `null` for an unknown property) and inside `prefix-${m.aws_id}`. Evidence:
   `__fcalls` in `p2J-13.2.0.out` and `p2J-13.4.0.out`.
6. **`FromAlert`.** Present (`FromAlert: true`) on scheduled **alert rule** evaluation
   (`X-Rule-Type: alerting`) and **recording rule** evaluation (`X-Rule-Type: recording`), and on
   the rule preview (`POST /api/v1/eval`). Absent on dashboard and variable queries. Recording rules
   needed no feature toggle on either version; the query ran, and the rule failed later only because
   no remote-write target was configured. The header is **not** trusted: `POST /api/ds/query` with a
   client-set `FromAlert: true` reached the plugin with it. Forging it can only get one's own query
   refused, so it is safe as a refusal signal, not as proof of alerting. Evidence:
   `fromalert-13.2.0.txt`, `fromalert-13.4.0.txt`.

Also seen (13.4.0 only, through the scene serializer, not a saved dashboard): the save model keeps
`options: []` and `current` (text and value) for a query variable, also with refresh "never". Property
values are not written to the dashboard JSON; property names in the query are. The RFC doesn't rely on
this: least privilege still applies, because every viewer can reference and preview every property,
and `current` holds the selected text and value.

## 3. Goals and non-goals

**Goals:** any leaf query (http or sql) can populate a Query variable; a Grafana-consistent editor;
multi-property options; chained variables; the same security, limits, logs and metrics as panel queries.

**Non-goals:** ad-hoc filters and tag keys/values (later RFC); **variables from pipeline queries**
(RFC 0001); changing how variables are interpolated (UI-FR-09), apart from the comma-splitting fix in
§5.5.

Pipeline variables are **not** automatic. RFC 0001 §6.5 already replaces secret-bearing string cells
with `[redacted]` and other such cells with null before the frame leaves the pipeline, so §5.2 step 4
would no longer see the original secret: the option would get `[redacted]` or the text fallback as its
value. Until a follow-up RFC defines the integration, the server **refuses** `variable` on a pipeline
query (400, "pipeline queries can't populate variables yet"), and the editor doesn't offer them. That
follow-up must pass a per-cell **redacted** flag from the pipeline to the variable reader (never in the
frame), drop any row whose text, value or property cell was redacted, and add a pipeline-variable echo
test.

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
  refId: string; // always set: 'EntireVariable' (required, §2.1 result 4)
  queryId: string; // a leaf query of the manifest
  params?: Record<string, string | string[]>; // may contain dashboard variables
  text: string; // source field identifier, required; the editor pre-fills it
  value: string; // source field identifier, required; the editor pre-fills it
  properties?: Array<{ source: string; name: string }>; // explicit list only; default NONE
}
```

- **Source identifiers and output names are separate.** `text`, `value` and each property's `source`
  name an exact source field, as the backend reports it (§5.2 discovery): a declared field name, an
  inferred HTTP key, or a SQL column name, unchanged (`aws-id`, `User Name`). A property's `name` is
  the output property name, which must match §5.2 step 8. The backend resolves sources exactly and
  never through the sanitised name, so a discovered field is always selectable and two source fields
  can't collapse into one.
- **Text and value are explicit.** The backend has no defaults: a variable request without `text` and
  `value` is a 400. The editor pre-fills both visibly (hint, else the first declared or discovered
  string field) and saves what is shown.
- **Properties are opt-in and always an explicit list** (least privilege): by default none, because
  every property is offered to every viewer as `${var.x}` and in the preview. There is no stored
  "all": the editor's **Select all** expands to the fields known at that moment, with a warning. A field
  that appears upstream later is never added by itself.
- **Manifest hints never enable properties.** A hint's properties (phase 2, §5.3) appear only as a
  **Use suggested properties** button that lists them, warns, and adds them on click. A manifest
  change never changes a saved variable's list.
- **Composite manifests (RFC 0001).** `queryId` names a leaf query, and in a manifest with `services`
  each leaf query names its own `service`, so the variable model needs no `service` field: the dependent
  dropdowns across services that RFC 0001 moves to MAN-FR-14 use this model unchanged. Pipeline queries
  arrive with RFC 0001 and use the same model (§3); `internal` leaves are refused (§5.2 step 1).
- `query()` always sets `refId` (a missing one makes the variable silently empty, §2.1 result 4), and
  treats a string target (older JSON, provisioning) as an empty query.
- **Wire format.** `EntireVariableSupport.query()` always sends the mappings to the backend as a
  nested block, never as top-level fields, so a variable request can't fall back to the panel path:

  ```json
  {
    "refId": "EntireVariable",
    "queryId": "users",
    "params": {},
    "variable": {
      "mode": "options",
      "text": "name",
      "value": "id",
      "properties": [{ "source": "email", "name": "email" }]
    }
  }
  ```

  The explicit **Check fields** run sends `"variable": {"mode": "fields"}` (§5.2). A Jest test asserts
  the serialised request for both modes.

- `onChange(query, definition)` sets a definition listing the property names, for example
  `users (text: name, value: id, properties: username, email)`, truncated to 120 characters.

### 5.2 Backend: one more shape of the same query

- `src/datasource/datasource.ts` sets `this.variables = new EntireVariableSupport(this)`, a
  `CustomVariableSupport` whose `query()` calls `datasource.query()` (so `applyTemplateVariables`,
  `filterQuery` and the backend path are the same as for panels) with the wire format of §5.1.
- `pkg/plugin` adds an optional `variable` block to `queryModel`. The query runs as a panel query does
  (`runCancellable`, host policy, SQL bound parameters, cancellation, logs, metrics), but through a
  **streaming variable reader** with tighter limits instead of the panel frame builder. Two modes:
  - `options` builds the variable frame (steps 1–8);
  - `fields` is **discovery**: the same refusals (step 1), input limits (step 2) and secret checks for
    names (step 4), but it returns **no row values**, only the source field catalogue below. It needs no
    mappings, so a new variable can list its fields before any are chosen.
  1. **Refusals before anything runs**, each a 400 or 403, downstream:
     - `variable` together with `draft` (for everyone, including users RFC 0004 grants `drafts:run`,
       and for RFC 0005's private drafts: a variable's options are offered to every viewer, so they
       always come from the published manifest);
     - `variable` on a request with the `FromAlert` header. The spike (§2.1 result 6) confirms Grafana
       sends it for alert rules, recording rules and the rule preview. A client can also set it, which
       only gets its own query refused, so the header is used **only to refuse**, never to grant;
     - a `format: time_series` sql query;
     - an RFC 0001 `internal` query for query users (phase 1 depends on CMP-SEC-14's server check);
     - in `options` mode, a missing `text` or `value`, an output name that fails step 8, or a duplicate
       output name;
     - in `options` mode, a mapping to a field that isn't in the query's **declared** fields, when it
       declares them (`frame.fields`, later RFC 0001 `columns`).

     **After execution**, when fields aren't declared (inferred HTTP keys, undeclared SQL columns), a
     mapping to a field the result doesn't have is a 400 with the catalogue in the error's metadata. The
     upstream has then been called once. That is the same cost as the panel query, and it is
     documented.

  2. **Input limits while reading.** The reader keeps only the mapped columns (or, in `fields` mode,
     only names) and counts every byte it keeps:
     - HTTP: the body read is at most **4 MiB** (or the connection's response limit, if lower; over it,
       a 400 downstream error). JSON is decoded with `json.Number` (HTTP-FR-13, #68). Rows are cut to
       10 001 before any value is converted, and only mapped keys are read from each row.
     - SQL: rows are read **one at a time** from `*sql.Rows` (not `sqlutil.FrameFromRows`, which builds
       the whole frame first), with a row limit of the **lower** of 10 001 and the connection's own
       limit (SQL-NFR-02 allows limits down to one row). Unmapped columns are scanned into a discarding
       destination, so they are never kept.
     - Every kept cell is at most **64 KiB**; a longer cell drops its row (notice).
     - The total kept bytes, across all rows and columns, are at most **2 MiB**; reading stops when the
       budget is reached (notice).

     - **Driver buffering**, per driver:
       - PostgreSQL (pgx), MySQL and SQL Server drivers decode one row at a time from the network
         buffer, so the driver holds about one row;
       - the ClickHouse driver (`clickhouse-go/v2`) reads whole result **blocks** and decodes every column
         of a block before `Scan`, unmapped ones included. Variable queries send the statement settings
         `max_block_size=1024` and `preferred_block_size_bytes=1048576` (both **targets** the server
         aims for, not hard caps), `max_result_rows` (the row limit + 1), `max_result_bytes=8388608` and
         `result_overflow_mode='throw'`, beside the read-only settings ClickHouse statements already
         carry. With `throw`, a result past either limit fails the query on the server (shown as "the
         result is too large for a variable; select fewer columns or rows") instead of ending early
         like `break`, so a partial option list is never reported as complete. The reader's own row
         limit still detects ordinary truncation (step 7). The limits must also be impossible to override from the
         statement, so eligibility depends on the session's `readonly` level, read on the statement's own
         connection as today (`pkg/sqlrun/clickhouse.go`):
         - `readonly=0`: the plugin sends `readonly=1` with the limits in the same request, as ClickHouse
           statements already do. At `readonly=1` the statement can't change any setting, so a manifest's
           `SETTINGS max_result_bytes=0` or `result_overflow_mode='break'` fails;
         - `readonly=1`: the plugin can't send the limits, so variable queries are refused;
         - `readonly=2`: the plugin can send the limits, but the statement could override them with its
           own `SETTINGS` clause, and the level can't be raised to 1, so variable queries are **refused**
           too.

         Both refusals are a 400 ("this ClickHouse user's profile doesn't let the plugin enforce the
         limits variable queries need; use a profile with readonly=0 so the plugin can apply
         readonly=1"). Panel queries are unaffected. A ClickHouse integration test runs a statement with
         an inline `SETTINGS` override at each level.

     So peak memory is the 2 MiB kept, plus the row being read (PostgreSQL, MySQL, SQL Server) or the
     block being read (ClickHouse). The **stated residual**, with no hard bound the plugin can enforce:
     a driver reads a cell, or a ClickHouse block, completely before the plugin can measure it. A
     ClickHouse block normally stays near the 1 024-row and 1 MiB targets, and `max_result_bytes` is
     checked after each block, so one block can exceed both. Its size is then bounded only by the
     server (its `max_memory_usage` for the query, or PostgreSQL's 1 GB field limit), as for panel
     queries today. Mitigations, stated in the docs: least-privilege database users and narrow views;
     ClickHouse profiles with `max_memory_usage` set; selecting only the mapped columns in the query.
     The Go tests show the `throw` failure and the setting values sent; the single-block residual is
     documented, not claimed bounded.

     A result over the row limit is cut, with a notice.

  3. **Conversion to strings, exact:**
     - integers exactly: `int64` and `uint64` in base 10; HTTP JSON numbers from `json.Number`, so IDs
       above 2^53 are never rounded (§2.1 result 1 shows scenes rounds number fields, so every field
       is sent as a string);
     - a non-integer number as `strconv.FormatFloat(v, 'g', -1, 64)`;
     - a number that the source already decoded as `float64`, integral, with an absolute value of at least 2^53, drops its
       row (notice), because it can't be shown to be exact; the boundary itself is included, since
       `9007199254740993` rounds to exactly 2^53;
     - times as RFC 3339 UTC; booleans `true`/`false`;
     - a null value falls back to the text; a null property becomes an empty string.
  4. **Secret drop rule, on the converted strings and before any normalisation.** A row is **dropped**
     (the notice counts it, never names it) when its text, value or any property:
     - **equals**, in full, any non-empty connection secret, of any length, or a credential form the
       plugin sends: the Basic `Authorization` value with and without its prefix, the `Bearer` form and
       the API key as sent. Each of these is compared in the four forms the shared matcher on `mvp`
       uses (`redactValues` in `pkg/plugin/redact.go`): raw, query-escaped, path-escaped and
       JSON-string-escaped, so a secret echoed in escaped form (`p/w1` as `p%2Fw1`, `p"w1` as
       `p\"w1` inside a string that holds an echoed body) is caught. Secrets under 3 bytes never
       reach this rule: their connection's variable queries are refused (below);
     - **contains** any of those of 3 bytes or more, in the same four forms.

     **Names too:** a source field name or output name that matches the same rule is left out of the
     catalogue, can't be mapped (400), and never appears in a notice or error.

     The limit of the guarantee: _no option text, value or property, and no field name the plugin
     returns, equals a connection secret or credential the plugin sends in any of the four forms, or
     contains one of them._ **Short secrets fail closed:** a secret of one or two bytes can't be told
     apart from ordinary text as a substring, so instead of accepting that residual, a variable query on
     a connection that holds any non-empty secret shorter than 3 bytes is **refused** (400, "this
     connection has a secret too short to protect in variable values; use a longer one"). Panel queries
     are unaffected; AUTH-NFR-06 (#63) covers their error messages. A value that is sensitive upstream
     but isn't a connection secret (say, another user's token in the response) can't be recognised; that
     is why text and value are explicit and properties opt-in (§5.1). The secret list, the Basic
     credential form and the short-secret test come from AUTH-NFR-06 (#63, done on `mvp`:
     `secrets()`, `sentCredentials()`, `hasShortSecret()`); the variable reader adds the whole-value
     and drop logic on top and never relaxes them. Panel frames aren't redacted today (AUTH-NFR-07,
     #65).

     **Which secrets, consistent with the other RFCs.** "Connection secret" means the connection's whole
     redaction set (`secrets()` and `sentCredentials()` in `pkg/plugin/redact.go` on `mvp`), not only
     the queried service's:
     - with RFC 0002, the full connection string and its parsed password, which it adds to that set;
     - with RFC 0001 (composite manifests), every service's secrets **and their derived forms** (its
       T11 set), so service B's credential echoed by service A is caught. Composite connections also
       refuse secrets under 8 characters for every query (RFC 0001 §5.3); that stricter rule applies
       first, and this RFC's 3-byte refusal remains for single-service connections;
     - a secret connection field bound into SQL (RFC 0004 T14) is in the set like any other.

     The rule only ever drops more; no other RFC's matching is relaxed by it.

  5. **Display normalisation, then a second check:** control characters and bidi overrides are
     stripped from the text only, and the **emitted** text is checked again with the step 4 rule. Step 4
     on the original string catches a multi-line secret (a PEM block, say) before its line breaks are
     removed; the second check catches a match that normalisation creates, such as `demo-credential` echoed as `demo-\u0001credential`. A row failing either
     check is dropped.
  6. **Shape** (the contract verified in §2.1 result 1): an **unnamed** frame; first field **`text`**,
     second **`value`**, then properties under their output names in the chosen order. Every field is a
     **string** field with **empty field config**: no display name, links or units, because scenes takes
     the property name from the display name. Grafana uses the field named `value` as the option value
     and `text` as the text, and turns every field into a property, so `${var.text}` and `${var.value}`
     also resolve, to the option's own text and value.
  7. **Rows and budgets, never changing an identity:**
     - at most **10 000 options** are emitted: the reader's extra row (step 2) only detects truncation,
       and the frame is cut to 10 000 rows after the rules below, with a notice;
     - rows with an empty text are dropped;
     - a duplicate value keeps the first row (as PostgreSQL), and the notice counts the dropped rows;
     - at most **20 properties** (more is a 400);
     - the text at most **1 024 runes**, cut with a marker (display only);
     - the value and each property at most 1 024 runes; a longer one **drops the row** (notice), because
       a truncated value would send a different ID to later queries, or merge distinct rows;
     - **final check:** after every transformation (normalisation and truncation), each emitted string
       (text, value, properties) passes the step 4 rule once more, and the row is dropped if any fails.
       What leaves the plugin is always exactly the string checked last.
  8. **Output property names** must match `^[a-z][a-z0-9_]{0,63}$`. Scenes lowercases names (§2.1
     result 2), so an uppercase name could never be referenced, and names differing only in case would
     overwrite each other.
     - **Reserved:** `text` and `value` (a property with either name overwrites the option's own in
       `${v.value}` and the preview); any name starting `__` (Grafana's built-ins such as `__text`,
       `__all`, `__from`, and `__proto__`, which scenes drops); and, lowercased, the names
       `Object.prototype` defines, because scenes resolves `${v.name}` through a plain object and they
       break interpolation even when no such property exists (§2.1 result 2): `constructor`,
       `tostring`, `tolocalestring`, `valueof`, `hasownproperty`, `isprototypeof`,
       `propertyisenumerable`, and the legacy accessors `__definegetter__`, `__definesetter__`,
       `__lookupgetter__`, `__lookupsetter__` (already covered by `__`).
     - **Suggested names:** discovery suggests an output name for each source field by a deterministic,
       length-aware allocation:
       1. lowercase; characters outside `[a-z0-9_]` become `_`; a leading non-letter gets the prefix `f`;
       2. a reserved result gets the suffix `_prop`;
       3. the base is cut so that base plus any suffix fits in 64 characters;
       4. a name already used (reserved or allocated earlier, in source order) gets `_2`, `_3`, … and
          is cut again, so the final name is always valid and unique.

       The editor saves the suggested name with the source and lets the user change it. The backend
       never renames silently: in `options` mode it validates the given names (step 1).

- **Source field catalogue** (`meta.custom.fields` in both modes; the only output of `fields` mode): at
  most **100** entries `{source, suggestedName, type}` in source order, with a notice when more exist.
  `source` is the exact source identifier, at most 256 bytes; longer names are listed as unmappable.
  A name that appears more than once in the result (SQL allows `SELECT 1 AS id, 2 AS id`) is listed once
  as **ambiguous** and can't be mapped: a mapping to it is a 400 ("use distinct column aliases"), in both
  modes, so a mapping never picks one of two columns by position. Names
  that fail step 4 are left out. Zero-row results still list declared fields and SQL columns (column
  metadata is known without rows); inferred HTTP keys come from the rows read, so a zero-row HTTP
  result with no declared fields lists none, and says so.
- Notices are frame notices (warning severity) and carry counts and output names, never values or
  secret-bearing names.
- **Alerting:** `variable` is refused there; alert rules keep using panel queries.

### 5.3 Manifest hints (phase 2)

A leaf query may declare defaults for variable use:

```json
{
  "id": "users",
  "variable": {
    "text": "name",
    "value": "id",
    "properties": [
      { "source": "username", "name": "username" },
      { "source": "email", "name": "email" }
    ]
  }
}
```

- Touch points: the canonical schema `src/schemas/manifest.schema.json` and its generated Go copy
  `pkg/manifest/manifest.schema.json` (regenerated, never hand-edited); the Go and TypeScript manifest
  types; both validators (MAN-NFR-02); both breaking-change checks (`compare.go` and
  `compareManifests`); `pkg/manifest/testdata/validation.json` and `compare.json`; the Definition tab's
  cheat sheet; the samples; the manifest reference in the README; and the manifest requirements.
- A hint's properties use the same `{source, name}` shape and name rules as §5.1 and §5.2 step 8.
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
   "Properties" list where each row is a source field and its output name (pre-filled with the
   suggested name, editable, validated inline against §5.2 step 8). **Select all** expands to an
   explicit list (§5.1). Options come from the manifest's declared fields, merged with the catalogue of
   the editor's last **Check fields** run (item 3); `createCustomValue` allows an exact source name the
   catalogue doesn't list. While loading: `LoadingPlaceholder`; with no fields known: "Check fields to
   list them". A saved field that no longer exists is marked `invalid` inline.
3. **Data path for the editor.** The spike (§2.1 result 4) shows Grafana runs the variable only on
   **Run query** and **Apply**, not on `onChange`, and the editor's `data` prop stays empty. So the editor
   has its own explicit path:
   - a **Check fields** button sends one `fields`-mode request (§5.1 wire format) through
     `datasource.query()`, with the editor's `range` prop. It returns names, never row values, and needs
     no mappings, so it works for a new variable;
   - the catalogue fills the mapping options, and the response's notices fill the **Fields and notices**
     summary: source fields, unmappable or omitted names (counted), truncation;
   - the run is held in the component's own state, keyed by a run id. A newer run, a change of query or
     params, or unmount cancels the older one (REL-FR-05), and a summary from an older query is marked
     **stale**. Two editors open at once share no **Check fields** state (the **Last run** channel
     below is the only shared state, and it carries no values);
   - nothing runs automatically.

   Options and their properties are shown by core's **Preview of values**, which displays a column per
   property (§2.1 result 3), so the editor has no preview table of its own.

   **Result of the options run.** Core runs the options query on **Run query** and **Apply** but never
   passes its result to the editor (`data` stays empty, §2.1 result 4), and a `fields`-mode run can't
   stand in for it: it reads no option rows, and a second run could see different data. So the
   datasource's `variables.query()` taps the options run's own response on its way back to scenes and
   publishes a **run summary** on a module-level channel (one per browser tab) keyed by datasource uid,
   the canonical JSON of the query (`refId`, query id, params, mappings) and the run's **execution
   context**. Each summary also carries a **generation**:
   - the context is a SHA-256 digest of the request's time range and the **resolved** param values
     (after `applyTemplateVariables`, so chained `$user` and `scopedVars` are included). Only the digest
     is kept, never the resolved values. Because the digest is part of the key, runs in different
     contexts (another time range, another `$user`) keep separate summaries and never evict or
     overwrite each other's entry;
   - the generation comes from one counter per channel, taken when the run **starts**. The channel
     records, per key, the **latest started** generation, including runs that later fail, are cancelled
     or are refused before sending. A completion whose generation is lower than that is ignored, so a
     slower older run can't overwrite a newer summary even when the newer run was cancelled (start 1,
     start 2, cancel 2, finish 1 publishes nothing);
   - **every run ends in exactly one state** for its key: **done** (option count and notices), **failed**
     (a fixed, value-free **error class** only: `refused`, `invalid-mapping`, `upstream`, `limit`,
     `timeout`, `interpolation`, never the message text, because upstream and transport errors can
     echo URLs or SQL with chained option values that connection-secret redaction doesn't remove; the
     full error still reaches scenes unchanged), or **cancelled** (nothing published). While a run is in
     flight the editor shows "Running…" over the previous summary, which stays marked **stale**; a
     cancelled or superseded run leaves that stale summary in place; a failed run replaces it, so an
     error is never hidden behind an older success;
   - **refusals before sending** (§5.4 item 6, §5.5: a missing reference, multi-value in mixed text, a
     selection over the limit) take a generation and publish **failed** with class `interpolation` or
     `limit`. When the context digest can't be computed (a missing reference), the key uses the fixed
     context `unresolved`, and the editor, which hits the same missing reference, looks there, so an
     earlier success never stays displayed as current;
   - the summary holds only the option count, the response's notices (counts and output names, never
     values, §5.2) and the error class, so the channel carries no option text, value, property or
     error message;
   - only the latest summary per key is kept, at most 20 keys (least recently used dropped), in memory;
     nothing is persisted;
   - the editor subscribes for its datasource and current query, recomputes the context digest from its
     `range` prop and the current variable values, and shows the summary for that exact key under **Last
     run**: "N options", the notices, the error, or the zero-options state (item 4). With no summary for
     its own context, it shows the newest summary for the same query and datasource, marked **stale**
     ("from another time range or variable value"). A change of query, params or mappings, or of the
     editor's time range or any resolved variable value, marks it **stale** until the next **Run query**
     or **Apply**;
   - **several editors** (two variables with the same query, or the same variable edited after a
     dashboard reload in the same tab) see the same summary only when datasource, query and context are
     all equal, which is the same result by definition; different queries or contexts never share one.
     Editors in different tabs or browsers share nothing: each tab has its own channel;
   - the response passed to scenes is unchanged. The spike regression tests (§8) pin that **Run query**
     and **Apply** go through `variables.query()` on every matrix version.

4. **States:** manifest load failure (reuse the query editor's `Alert`); query removed; zero options
   ("The query returned no options", from the **Last run** summary of item 3, never from a `fields` run); a cancelled or superseded run keeps the previous summary, marked
   as stale; a failed run shows its error (item 3); **more than 1 000 options** shows "Selecting All
   (without a custom all value) or more than 1 000 values can't be passed to an Entire query param; set
   a custom all value to pass All as one value" (§5.5 selection limit). A variable with a custom all
   value passes All as one element (§5.5 item 1), so the notice names only the individual-selection case
   for it.
5. **Accessibility:** per-editor ids built from a React `useId()` prefix (`${id}-query`,
   `${id}-text`, `${id}-value`, `${id}-properties`), stable for the editor's life and unique when two
   editors are mounted, matching `htmlFor`; tests select by role and label, not by id; `aria-live="polite"` for loading and errors; accessible
   names on buttons; keyboard-only flow; axe clean (UI-NFR-03); fits 1280 px (UI-NFR-07). Selectors join
   the central selectors file (UI-NFR-04). Editing a variable needs dashboard edit rights, so the app's
   read-only mode (UI-FR-11) doesn't apply.
6. **Missing references are errors, not warnings.** Grafana turns an unknown property into an empty
   string (§2.1 result 5), so leftover `${…}` can't be detected after interpolation. Instead,
   `applyTemplateVariables` checks each reference **before** interpolating, resolving names in Grafana's
   own order: first the request's `scopedVars` (repeats, `$__interval`, `$__rate_interval` and the
   like), then the dashboard's variables, then Grafana's built-ins (any name starting `__`, such as
   `$__from`, `$__to`, `$__dashboard`, `$__user`, which Grafana resolves itself and are never reported).
   A name found in none of them is missing. For `${v.prop}`, every selected option of the resolved
   variable (or the `scopedVars` entry) must have an own property `prop` (checked with `Object.hasOwn`). A valid empty value passes; a missing variable or property
   fails the query with a named error ("`$user` has no property `mail`") and nothing is sent. The phase 1
   spike regression test pins how the current options expose properties on every matrix version.

### 5.5 Variable values in panel queries (fixing comma-splitting)

`applyTemplateVariables` today calls `srv.replace(v, scopedVars, 'csv').split(',')` for array params, so
a value containing a comma splits into two values; the spike confirms Grafana's own `csv` output can't
be told apart (§2.1 result 5). Option values now come from upstream data, so this would change what
later queries select. UI-FR-15 (#64) fixes it before phase 1. The spike also confirms that a formatter
function receives `(value, variable)`, with an array for a multi-value variable, also for `${m.prop}`
and inside mixed text. For each element of a param:

1. **Exactly one variable reference with no format** (`$v`, `${v}`, `${v.prop}`, `[[v]]`, nothing else
   in the element): expanded with a formatter function that collects the values as an array. In an
   array param, a multi-value variable yields one element per value, and a value with a comma stays one
   element. In a **scalar** param, a single value is used as is and a multi-value variable is refused
   (the param can't hold several values).

   **Custom All value.** When **All** is selected and the variable has a custom all value (say `*`),
   scenes returns that string directly and never calls the formatter, so the callback collects nothing.
   The rule is: a whole reference whose callback collected nothing, but whose `replace` call returned a
   non-empty string, yields that returned string as **one** element, in array and scalar params alike.
   So the custom all value is passed through, never dropped. Without a custom all value, All is
   expanded value by value and is subject to the selection limit above.

2. **Anything else** (literal text, `prefix-$v`, several references, or an explicit format such as
   `${v:csv}`): the element becomes **one** string, the full return value of
   `srv.replace(element, scopedVars)`. Nothing is dropped and nothing is split. An explicit format is
   the author's choice of how to join values. A multi-value variable inside mixed text without an
   explicit format is refused ("a multi-value variable must be a whole element, or use an explicit
   format such as `${v:csv}`"), because joining its values silently would hide them in one string.
3. **Literal elements** (no reference) are kept as they are. A reference to a missing variable or
   property fails the query before anything is sent (§5.4 item 6).

**Where this is enforced.** These refusals happen in `applyTemplateVariables`, the only place that
still sees the expression and the scoped variables; it returns a query error and sends nothing. The
backend receives concrete values only, so it can't and doesn't tell a literal from an interpolated
value. A caller that skips the frontend sends concrete values of its own choosing, which is what any
query user can already do, and the server budgets below apply to it.

Jest tests cover:

- a literal array entry;
- `prefix-$v` with single-value and multi-value variables, with and without `:csv`;
- two references in one element;
- a value with a comma;
- `${v.prop}` with a single-value and a multi-value variable, in array and scalar params;
- a multi-value variable in a scalar param;
- **All** with a custom all value `*`, in a scalar and an array param (one element `*`), and **All**
  without one (expanded per value);
- an unknown variable and an unknown property (query fails, nothing sent), and a valid empty property
  value (sent);
- `scopedVars` entries (a repeated panel's variable, `$__interval`) and built-ins (`$__from`,
  `$__dashboard`) that are never reported as missing;
- the selection limit (below): a multi-value selection of 1 000 values (sent) and 1 001 values, and
  **All** on a 1 001-option variable (refused before sending, named error, nothing cut).

**Server-side param budgets**, for every query (not only variables), checked before any URL or
statement is built, each a 400 downstream:

- at most **1 000 values** per multi-value param;
- at most **4 KiB** per value;
- at most **64 KiB** of param values per query;
- at most **2 000 SQL bind parameters** per statement, or the driver's own limit if lower (SQL Server
  allows 2 100).

Callers that skip the frontend hit the same limits.

**Selection limit.** A variable may emit up to 10 000 options (§5.2 step 7), but an Entire param takes at
most 1 000 values, so a multi-value selection (or **All** without a custom all value) can hold more values
than a chained Entire query accepts. The server budget is kept as it is (it bounds what any caller can
send); the gap is made explicit instead of failing late or silently:

- `applyTemplateVariables` counts the values a whole reference expands to (rule 1) and the bytes of the
  resolved params, and refuses the query before sending when a budget above would be exceeded, with a
  named error ("`$user` has 1 204 selected values; an Entire param takes at most 1 000. Select fewer, or
  set a custom all value"). Values are never cut to fit, because a partial list would silently change
  what the query selects;
- the server's 400 carries the same wording for callers that skip the frontend;
- the editor's **Last run** shows the selection-limit notice when a run returns more than 1 000 options
  (§5.4 item 4); the docs recommend a custom all value (for example `*`, handled by the manifest query)
  for large lists;
- other datasources referencing an Entire variable are not affected: the limit applies only to Entire
  query params.

Resolved values stay user input: encoded in HTTP paths and queries (SEC-FR-03), escaped by position in
JSON bodies (SEC-FR-10, #67), bound in SQL (SQL-FR-03), never identifiers (SQL-FR-04).

## 6. Security considerations

| #   | Threat                                                                                                                                            | Mitigation                                                                                                                                                                                                                                                                                                                                                                                                 | Req        |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------- |
| T1  | Variable queries bypass panel-query protections.                                                                                                  | Same `QueryData` path, host policy, bound SQL, cancellation; tighter input limits (§5.2 step 2).                                                                                                                                                                                                                                                                                                           | VAR-SEC-01 |
| T2  | Drafts, `internal` queries or alert contexts run as variables.                                                                                    | Server refuses `variable`+`draft`, `variable` with `FromAlert` (verified for alert and recording rules, §2.1; used only to refuse), `internal` for query users (§5.2); not an editor-only rule.                                                                                                                                                                                                            | VAR-SEC-01 |
| T3  | **A secret echoed by an upstream becomes a variable value or field name** (current selection, preview, later queries).                            | Drop rule on the converted strings before normalisation: whole-value match for every non-empty secret and sent credential form in raw, query-, path- and JSON-string-escaped forms, substring match from 3 bytes; the same rule for source and output names, notices and errors (§5.2 step 4); stated limit; explicit text/value and opt-in properties. Builds on #63 (done); panel frames tracked as #65. | VAR-SEC-02 |
| T4  | Markup, links or spoofed text in options.                                                                                                         | Fresh string fields with empty config; control and bidi characters stripped from text after the drop rule; docs note Grafana's HTML sanitizer for Text panels.                                                                                                                                                                                                                                             | VAR-SEC-02 |
| T5  | Values with commas split; literals lost; multi-value hidden in mixed text; huge or many params.                                                   | Algorithm of §5.5 (#64), enforced in `applyTemplateVariables`; server budgets per value, per param, per query and per statement.                                                                                                                                                                                                                                                                           | VAR-SEC-03 |
| T6  | Oversized option lists (memory, browser).                                                                                                         | Streaming reader: 4 MiB HTTP body, row limit of the lower of 10 001 and the connection's, mapped columns only, 64 KiB cells, 2 MiB kept in total; stated residual for one SQL cell read by the driver (§5.2 step 2).                                                                                                                                                                                       | VAR-NFR-01 |
| T7  | Property names shadow Grafana built-ins, break scenes' interpolation through `Object.prototype` names, or collide by case (all verified in §2.1). | Lowercase-only pattern; reserved `text`, `value`, `__*` and `Object.prototype` names; length-aware unique allocation; server validation of saved names; fuzzed; spike regression tests (§5.2 step 8).                                                                                                                                                                                                      | VAR-FR-03  |
| T8  | Over-sharing: upstream fields offered to every viewer.                                                                                            | Properties opt-in and always an explicit list; no stored "all"; hints only suggest; manifest changes never add fields; discovery returns names, never values (§5.1, §5.2).                                                                                                                                                                                                                                 | VAR-FR-05  |
| T9  | Entire option values used raw in other datasources (PromQL, `${var:raw}` in SQL, URLs).                                                           | Docs warning; optional hint `variable.valuePattern` (regex allow-list applied on the server; non-matching rows dropped with a notice).                                                                                                                                                                                                                                                                     | VAR-FR-07  |
| T10 | Refresh amplification: a changed variable re-runs every dependent variable.                                                                       | Same per-connection limits and metrics as panels; docs recommend "On dashboard load" for expensive queries; caching later (SCL-FR-04).                                                                                                                                                                                                                                                                     | VAR-NFR-02 |
| T11 | **Chained values inject structure into JSON request bodies** (quotes, backslashes, newlines).                                                     | Context-aware body rendering, and the body must parse as JSON (SEC-FR-10, #67), shipped before phase 1; e2e and Go tests with `${var.prop}` in a POST body.                                                                                                                                                                                                                                                | VAR-SEC-03 |
| T12 | Rounded or truncated IDs select the wrong rows in later queries.                                                                                  | Exact integer conversion (HTTP-FR-13, #68); unsafe float IDs and overlong values drop the row, never truncate (§5.2 steps 3, 7).                                                                                                                                                                                                                                                                           | VAR-FR-02  |

## 7. Observability

Variable queries are logged and counted like panel queries. The query log line keeps `kind` (the
manifest kind, `http` or `sql`) and adds `variable="options"` or `variable="fields"` and the option or
field count, never values or names; metric labels are unchanged. "Unknown field" errors follow §5.2
step 4.

## 8. Testing and docs

- **Go:** table tests for the variable reader and `toVariableFrame`, one per rule of §5.2:
  - refusals: draft, `FromAlert` (including a client-set header), time series, internal, missing
    `text` or `value`, invalid or duplicate output names, an undeclared field before execution, and an
    unknown field after execution (with the upstream called once);
  - `fields` mode: no row values in the response; works without mappings; declared HTTP fields, inferred
    HTTP keys, SQL columns, a zero-row SQL result (columns listed) and a zero-row HTTP result; 100 and 101
    fields; a 257-byte name; exact sources such as `aws-id` and `User Name` mapped and resolved;
    duplicate SQL column names listed as ambiguous and refused as a mapping in both modes;
  - a connection with a one- or two-byte secret: every variable request refused, panel queries
    unaffected;
  - ClickHouse: the statement settings sent with variable queries, `readonly=1` and `readonly=2`
    profiles refused, an inline `SETTINGS max_result_bytes=0` failing at `readonly=0` (elevated), a
    wide result whose unmapped columns exceed the kept budget, and a result past `max_result_bytes`
    failing with the "too large" error rather than returning a partial list;
  - input limits, asserting peak work: an HTTP body at 4 MiB and one byte over; rows at the limit and
    one over, with the connection's limit lower and higher than 10 001; a 50-column SQL result keeping
    only the mapped columns; many near-limit cells reaching the 2 MiB kept budget; one 64 KiB + 1 cell;
  - conversions: int64, uint64 max, `9007199254740993` from HTTP (`json.Number`) and from SQL, a
    float, integral floats at `2^53 − 1` (kept), at `±2^53` and beyond (row dropped), time, bool, null value and null property;
  - the drop rule with an echo upstream: a secret in text, in value and in a property; escaped whole values (`%2F`-style and JSON-string-escaped forms of a secret); a multi-line secret in the text; a control character inside a longer secret (`demo-\u0001credential`); the final
    check after truncation;
    the Basic `Authorization` value with and without its prefix; a `Bearer` token; the API key; a
    secret as a JSON key (left out of the catalogue, refused as a mapping, absent from notices);
  - shape: unnamed frame, fields `text`, `value`, then properties, all strings, empty config;
  - empty texts; duplicates; 20 and 21 properties; the text cut at 1 024 runes with a multibyte case; a
    value or property of 1 025 runes (row dropped);
  - names: allocation for uppercase, invalid characters, leading digits, every reserved name, a
    65-letter name, a 64-character name needing `_2`, and collisions with reserved and earlier names.

  Plus:
  - fuzz targets for name allocation (valid, unique, never reserved, at most 64 characters) and for the
    drop rule (no output value or name contains a secret);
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
  - the serialised request for `options` and `fields` modes (nested `variable` block, `refId` set);
  - **Check fields**: works for a new variable; summary, notices and catalogue; editable output names
    with inline validation;
  - a superseded run is cancelled and marked stale (fake timers);
  - **Last run** failure and order: start 1, start 2, cancel 2, finish 1 publishes nothing; a success
    followed by an interpolation refusal shows the refusal; an upstream error that echoes a chained
    value publishes only its class, and the channel holds no part of the message;
  - two editors mounted at once have unique ids, and axe passes with both;
  - **Last run** context and order: identical stored queries run with a different time range or a
    different chained `$user` value produce different digests and separate entries, neither evicting the
    other, and an editor without a summary for its own context shows the other one as stale; two runs
    completing in reverse order leave the newer summary; the channel never holds resolved values;
  - **Last run** states: a failed run replaces an older success with its error; a cancelled run
    publishes nothing and leaves the previous summary stale; "Running…" while in flight; more than
    1 000 options shows the selection-limit notice;
  - **Last run**: a tapped options response publishes count and notices (no values) under its datasource
    uid and query key; zero options, drop and truncation notices shown; a query change marks it stale; a
    different query never shows another's summary; the 20-key bound; the response reaching scenes is
    unchanged;
  - two editors at once don't share state;
  - `onChange` definition text;
  - keyboard flow and axe;
  - every case of the §5.5 algorithm, including the refusals raised in `applyTemplateVariables`.
- **e2e** (every Grafana version in the CI matrix, no version pinning): a provisioned "variables"
  dashboard (`provisioning/dashboards/`) on the JSONPlaceholder mock-API connection with:
  - `$user` (text `name`, value `id`, properties `username`, `email`), and `$post` chained on
    `userId`;
  - `variableEditPage` with `toDisplayPreviews` for option texts;
  - a panel asserting `${user.email}`;
  - a POST query whose body uses `${user.username}`, where the mock API echoes the body and the
    panel asserts it has exactly the template's keys.

  The JSONPlaceholder `users` query declares `id`, `name`, `email`, `city` and `company` today, so
  phase 1 adds `username` to its `frame.fields` in the sample and the provisioned manifest. The mock
  API's `posts` filters by `userId` (added if missing). SQL stays in Go integration tests (TST-FR-06).

- **Spike regression:** e2e tests on every matrix version reproduce §2.1: options take `value` and
  `text`; property names arrive lowercase; a reserved name is never emitted; the preview shows
  properties; a variable without `refId` would be empty (guarded by the default); and a Go handler test
  plus an alert-rule e2e check that `FromAlert` requests are refused. A Grafana upgrade that changes any
  of these fails CI.
- **Docs:** a README "Variables" section (HTTP and SQL examples, properties, the over-sharing note, the
  cross-datasource warning); screenshots of the editor in light and dark themes.

## 9. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                               | Requirements                                             |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------- |
| 0     | **Before acceptance (done):** spike on 13.2.0 and 13.4.0, results in §2.1. **Before phase 1:** prerequisites shipped on their own: SEC-FR-10 (#67, done), AUTH-NFR-06 (#63, done), HTTP-FR-13 (#68), UI-FR-15 (#64).                                                                                                | —                                                        |
| 1     | Backend `variable` block (`options` and `fields` modes) with refusals, streaming reader, conversion, drop rule, budgets, names; param budgets; `CustomVariableSupport`; shared picker; required text/value and explicit properties; Check fields and summary; `username` in the sample; spike regression tests; e2e | VAR-FR-01..05, VAR-FR-08, VAR-SEC-01..03, VAR-NFR-01..02 |
| 2     | Manifest hints (schema, validators, compare; suggestions only) and `valuePattern`                                                                                                                                                                                                                                   | VAR-FR-06..07                                            |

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

**Cons:** depends on how scenes parses frames (verified on 13.2.0 and 13.4.0, guarded by regression
tests); four prerequisite fixes before phase 1 (two already shipped on `mvp`); a streaming reader beside the panel frame builder;
another editor to maintain; the editor needs an explicit Check fields run; variable refreshes still cost
upstream calls; one SQL cell is still read whole by the driver.

## 12. Decisions on the open questions

1. **Configurable option limit?** No; fixed limits, reported in the editor's **Last run** summary (the
   options run's own notices, §5.4 item 3) when they apply.
2. **Caching between refreshes?** No; SCL-FR-04 covers caching later.
3. **A stored `properties: 'all'`?** No; only explicit lists (§5.1), so a field can't reach dashboards
   without an editor choosing it.
4. **Truncate long values?** Only the text; values and properties drop the row instead (§5.2 step 7).
5. **`__text`/`__value` or `text`/`value`?** `text`/`value`, the names scenes reads (§2.1 result 1).
6. **Rename property names on the server?** No; the editor saves an output name per source, and the
   server validates it (§5.2 step 8), so the stored query always names what the dashboard sees.

## 13. Review log

| #   | Reviewer                                   | Finding                                                                                                                                         | Resolution                                                                                                                                                                                                                                                                                                                                                                     |
| --- | ------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 1   | Security, System design (blocker)          | Frame values aren't redacted today; option values are stored in dashboards                                                                      | Redaction in `toVariableFrame`, row drop, known limits, separate issue for panel frames (§5.2, T3)                                                                                                                                                                                                                                                                             |
| 2   | Security, System design                    | Limits allowed ~200 MB per variable                                                                                                             | 2 MiB frame budget; row cap before conversion; 1 000-value param cap (§5.2, §5.5)                                                                                                                                                                                                                                                                                              |
| 3   | System design, UX/testing                  | Plugin requires Grafana ≥ 13.2; version fallbacks were moot                                                                                     | Removed; spike on 13.2 and newest (§1, §2)                                                                                                                                                                                                                                                                                                                                     |
| 4   | Security                                   | Draft, internal and alert refusals must be on the server                                                                                        | Server refusals (§5.2)                                                                                                                                                                                                                                                                                                                                                         |
| 5   | Security                                   | `properties: 'all'` by default over-shares                                                                                                      | Opt-in with warning (§5.1, T8)                                                                                                                                                                                                                                                                                                                                                 |
| 6   | Security, System design                    | Comma-splitting in `applyTemplateVariables` corrupts upstream values                                                                            | Formatter-based collection, separate issue (§5.5)                                                                                                                                                                                                                                                                                                                              |
| 7   | Security                                   | Property names could shadow built-ins or collide                                                                                                | Stricter pattern, de-duplication, fuzz (§5.2)                                                                                                                                                                                                                                                                                                                                  |
| 8   | Security                                   | Upstream field config, markup, bidi text                                                                                                        | Fresh fields, stripping, plain-text preview (§5.2, §5.4)                                                                                                                                                                                                                                                                                                                       |
| 9   | Security                                   | Cross-datasource raw use; unresolved `${…}`                                                                                                     | T9 with `valuePattern`; warning for unresolved references                                                                                                                                                                                                                                                                                                                      |
| 10  | System design                              | String conversion unspecified; refId; string targets; preview path                                                                              | §5.1, §5.2, §5.4                                                                                                                                                                                                                                                                                                                                                               |
| 11  | UX/testing                                 | Two previews and double runs                                                                                                                    | One automatic run (core); summary; optional explicit properties table (§5.4)                                                                                                                                                                                                                                                                                                   |
| 12  | UX/testing                                 | Mapping empty before a run; components; layout; states; accessibility                                                                           | §5.4                                                                                                                                                                                                                                                                                                                                                                           |
| 13  | UX/testing                                 | e2e pinned to one version and SQL data; untestable rows                                                                                         | Matrix-wide e2e on the mock API; requirements split with exact boundaries (§8)                                                                                                                                                                                                                                                                                                 |
| 14  | System design                              | SQL hints can't be validated before RFC 0001 `columns`; schema touch points                                                                     | Names only until then; schema files named; hints in phase 2 (§5.3)                                                                                                                                                                                                                                                                                                             |
| 15  | Copilot (security, high)                   | Chained values can inject JSON body structure: `buildRequest` renders the body without escaping (verified, a gap on mvp today)                  | SEC-FR-10 (#67) is a phase 1 prerequisite; T11; body tests (§1, §5.5, §8)                                                                                                                                                                                                                                                                                                      |
| 16  | Copilot (security, high); Codex (P2)       | `redact` skips secrets under 3 bytes and the Basic header form; the guarantee was absolute                                                      | Drop rule with whole-value match for every non-empty secret and sent credential forms; stated limit; explicit text/value; #63 scope extended and made a prerequisite (§5.2 step 4, T3)                                                                                                                                                                                         |
| 17  | Copilot (security)                         | Caps applied after HTTP and SQL results are fully built                                                                                         | Input limits before materialisation: 4 MiB body, 10 001 rows, mapped columns only, 64 KiB cells; SQL row limit (§5.2 step 2)                                                                                                                                                                                                                                                   |
| 18  | Copilot (security)                         | A count cap doesn't bound value size or total binds                                                                                             | Server param budgets per value, param, query and statement, for every query (§5.5)                                                                                                                                                                                                                                                                                             |
| 19  | Copilot (security)                         | Names like `constructor`, `toString`; case collisions; length after suffixing                                                                   | Case-insensitive reserved list with `Object.prototype` names; final-length uniqueness; `Object.hasOwn`; spike check (§5.2 step 8)                                                                                                                                                                                                                                              |
| 20  | Copilot (security)                         | Hints enabled properties without opt-in                                                                                                         | Hints only suggest, on click; no stored "all"; manifest changes never add fields (§5.1, §5.3)                                                                                                                                                                                                                                                                                  |
| 21  | Copilot (design)                           | The formatter dropped literals and prefixes                                                                                                     | Full algorithm for whole references, mixed elements and literals; multi-value in mixed elements refused (§5.5, #64)                                                                                                                                                                                                                                                            |
| 22  | Copilot (design)                           | Field discovery and the summary had no data path                                                                                                | Explicit Check fields run, `meta.custom` source field names, run-id state, cancellation, stale marking (§5.2, §5.4)                                                                                                                                                                                                                                                            |
| 23  | Copilot (design)                           | Truncated values change identities; HTTP numbers lose precision above 2^53 (verified)                                                           | Values and properties never truncated (row dropped); exact integers; HTTP-FR-13 (#68) prerequisite (§5.2 steps 3, 7, T12)                                                                                                                                                                                                                                                      |
| 24  | Copilot (design)                           | Scenes, preview, interpolation and `FromAlert` were assumptions                                                                                 | Phase 0 spike is an acceptance gate with recorded results, narrowed claims if needed, and regression tests (§2, §2.1, §8)                                                                                                                                                                                                                                                      |
| 25  | Phase 0 spike (13.2.0, 13.4.0)             | Scenes reads fields `text` and `value`, not `__text`/`__value`; uses display names, lowercased; rounds number fields                            | Frame contract: unnamed frame, `text`, `value`, string fields, empty config (§5.2 steps 3, 6)                                                                                                                                                                                                                                                                                  |
| 26  | Phase 0 spike                              | Case collisions; `Object.prototype` names break `${v.x}`; `__proto__` dropped; `text`/`value` properties overwrite                              | Lowercase-only names; reserved list extended (§5.2 step 8)                                                                                                                                                                                                                                                                                                                     |
| 27  | Phase 0 spike                              | No run on `onChange`; editor `data` empty; missing `refId` gives 0 options; preview shows properties                                            | Explicit Check fields; `refId` always set; no editor preview table (§5.1, §5.4)                                                                                                                                                                                                                                                                                                |
| 28  | Phase 0 spike; Copilot (security)          | `FromAlert` is sent for alert and recording rules, and can be set by a client                                                                   | Refusal kept, used only to refuse (§5.2 step 1, T2)                                                                                                                                                                                                                                                                                                                            |
| 29  | Codex (P2); Copilot                        | Stripping control characters before matching hides multi-line secrets                                                                           | Drop rule runs on converted strings before normalisation (§5.2 steps 4, 5)                                                                                                                                                                                                                                                                                                     |
| 30  | Copilot (security)                         | Short secrets echoed in encoded form escape the whole-value rule                                                                                | Whole-value match in raw, query- and path-escaped forms for every secret (§5.2 step 4)                                                                                                                                                                                                                                                                                         |
| 31  | Copilot (security)                         | Secret-bearing JSON keys could become property names or appear in notices                                                                       | Same rule for names, catalogue, notices and errors (§5.2 step 4)                                                                                                                                                                                                                                                                                                               |
| 32  | Copilot (security, high)                   | SQL path builds the whole frame; row count doesn't bound bytes                                                                                  | Streaming reader, mapped columns only, 2 MiB kept budget, 64 KiB cells; stated single-cell residual (§5.2 step 2)                                                                                                                                                                                                                                                              |
| 33  | Copilot                                    | The 10 001-row limit raised connections configured lower                                                                                        | Lower of 10 001 and the connection's limit (§5.2 step 2)                                                                                                                                                                                                                                                                                                                       |
| 34  | Codex (P2); Copilot                        | Sanitised names aren't valid source selectors and can collide                                                                                   | `{source, name}` pairs; exact source resolution; length-aware allocation (§5.1, §5.2 step 8)                                                                                                                                                                                                                                                                                   |
| 35  | Copilot                                    | Check fields can't bootstrap without mappings; unknown fields only known after execution                                                        | `fields` discovery mode with no row values; pre- and post-execution validation stated (§5.2)                                                                                                                                                                                                                                                                                   |
| 36  | Copilot                                    | Variable requests must serialise the backend block                                                                                              | Nested `variable` wire format with a serialisation test (§5.1)                                                                                                                                                                                                                                                                                                                 |
| 37  | Copilot                                    | The server can't tell mixed-text interpolation from literals                                                                                    | Refusals in `applyTemplateVariables`; server enforces budgets only; scalar params and explicit formats defined (§5.5)                                                                                                                                                                                                                                                          |
| 38  | Copilot                                    | `kind="variable"` would overwrite the manifest kind                                                                                             | Separate `variable` log field (§7)                                                                                                                                                                                                                                                                                                                                             |
| 39  | Copilot                                    | Schema touch points incomplete                                                                                                                  | Canonical schema, generated Go copy, both compare checks, docs and samples (§5.3)                                                                                                                                                                                                                                                                                              |
| 40  | Copilot                                    | The sample's `users` query doesn't declare `username`                                                                                           | Added to the sample and provisioned manifest in phase 1 (§8)                                                                                                                                                                                                                                                                                                                   |
| 41  | Copilot                                    | Property values aren't stored in dashboard JSON (spike)                                                                                         | Wording corrected; least privilege kept for viewers and preview (§1, §2.1, §5.1)                                                                                                                                                                                                                                                                                               |
| 42  | Codex (P2)                                 | Normalisation can create a short-secret match after step 4 (`ab\n` → `ab`)                                                                      | The emitted text is checked again after normalisation (§5.2 step 5)                                                                                                                                                                                                                                                                                                            |
| 43  | Copilot (high)                             | Normalisation can create a match for longer secrets too (`demo-\u0001credential`); truncation is a transformation                               | Final check on every emitted string after all transformations (§5.2 steps 5, 7)                                                                                                                                                                                                                                                                                                |
| 44  | Copilot                                    | Duplicate SQL column names make exact sources ambiguous                                                                                         | Listed as ambiguous, refused as mappings; distinct aliases required (§5.2 catalogue)                                                                                                                                                                                                                                                                                           |
| 45  | Copilot                                    | An unknown property interpolates to an empty string, so leftover `${…}` can't be detected                                                       | References checked before interpolation; missing variable or property fails the query (§5.4 item 6, §5.5)                                                                                                                                                                                                                                                                      |
| 46  | Copilot (high)                             | The ClickHouse driver buffers whole blocks with every column                                                                                    | `max_block_size`, `max_result_rows`, `max_result_bytes` with `break`; `readonly=1` profiles refused; residual stated per driver (§5.2 step 2)                                                                                                                                                                                                                                  |
| 47  | Copilot                                    | Embedded one- or two-byte secrets were an accepted residual                                                                                     | Fail closed: variable queries refused on connections with a secret under 3 bytes (§5.2 step 4)                                                                                                                                                                                                                                                                                 |
| 48  | Copilot (design)                           | The missing-reference check must resolve `scopedVars` and built-ins                                                                             | Resolution order scopedVars → dashboard variables → `__*` built-ins, with tests (§5.4 item 6)                                                                                                                                                                                                                                                                                  |
| 49  | Copilot (high)                             | `9007199254740993` rounds to exactly 2^53, so a strict "outside ±2^53" rule kept a wrong ID                                                     | Drop integral floats whose absolute value is at least 2^53; boundary tests at `2^53 − 1` and `±2^53` (§5.2 step 3)                                                                                                                                                                                                                                                             |
| 50  | Copilot                                    | The output rules never capped emitted options at 10 000                                                                                         | Explicit 10 000-option cap; the extra row only detects truncation (§5.2 step 7)                                                                                                                                                                                                                                                                                                |
| 51  | Copilot                                    | The hint example used plain strings for properties                                                                                              | Example uses `{source, name}` pairs (§5.3)                                                                                                                                                                                                                                                                                                                                     |
| 52  | Copilot                                    | The options run never reaches the editor's `data`, so zero-options, drop and truncation notices (§12.1) had no data path                        | `variables.query()` taps the options run's response and publishes count and notices (no values) per datasource and query; editor's **Last run** summary; spike regression pins the path (§5.4 items 3–4, §8, §12.1)                                                                                                                                                            |
| 53  | Copilot (high, design)                     | `max_block_size` is a target, not a cap; `max_result_bytes` is checked per block; `break` hides truncation                                      | `result_overflow_mode='throw'` (detectable failure), `preferred_block_size_bytes` target, row limit + 1; single-block residual stated with no claimed bound, and its mitigations (§5.2 step 2)                                                                                                                                                                                 |
| 54  | Copilot                                    | The run-summary key omitted the time range and resolved variables; an older run could overwrite a newer one                                     | Context digest (time range and resolved params, digest only) marks other contexts stale; start-time generation ignores superseded completions; Jest tests for both (§5.4 item 3, §8)                                                                                                                                                                                           |
| 55  | Copilot (high)                             | `readonly=2` profiles let the statement override the limits with inline `SETTINGS`                                                              | Only `readonly=0` sessions (raised to `readonly=1` with the limits) are eligible; `readonly=1` and `readonly=2` refused; inline-override integration test (§5.2 step 2, VAR-SEC-01)                                                                                                                                                                                            |
| 56  | Copilot (overview, 17:29Z)                 | Cross-document contracts: which secret set the drop rule uses with RFC 0001/0002/0004; `service` on variable queries; drafts with RFC 0004/0005 | Drop rule uses the connection's whole redaction set (RFC 0002 string and password, RFC 0001 per-service secrets and derived forms, 8-character composite minimum first); no `service` field needed; `variable`+`draft` refused also with `drafts:run` and private drafts (§5.1, §5.2 steps 1, 4)                                                                               |
| 57  | Copilot (overview, 17:29Z)                 | Execution state: a failed run had no **Last run** state, and an in-flight run none                                                              | Every run ends done, failed (error shown, replaces older success) or cancelled (nothing published, previous stale); "Running…" while in flight; Jest tests (§5.4 items 3–4, §8)                                                                                                                                                                                                |
| 58  | Copilot (overview, 17:29Z)                 | Selection limit: up to 10 000 options but 1 000 values per Entire param, so **All** or large selections fail late                               | Server budget kept (security); `applyTemplateVariables` refuses before sending with a named error, never cuts values; Last run notice above 1 000 options; docs recommend a custom all value; Jest tests (§5.5)                                                                                                                                                                |
| 59  | Copilot (overview, 17:29Z)                 | Multi-editor: "share no state" contradicted the shared channel; one entry per query let contexts evict each other                               | Check fields state per editor, Last run channel the only shared state (no values); context digest is part of the key; fallback to another context's summary shown stale; tabs share nothing (§5.4 item 3, §8)                                                                                                                                                                  |
| 60  | Copilot (overview, 17:29Z)                 | Its one listed open issue: `readonly=2` inline `SETTINGS` overrides                                                                             | No change: the review ran on 3e2475e, which already fixes it (row 55); the thread is answered and left for the reviewer or owner to resolve                                                                                                                                                                                                                                    |
| 61  | Copilot                                    | Cancelled newer runs let an older completion overwrite the summary                                                                              | Latest **started** generation per key, including cancelled and refused runs (§5.4 item 3)                                                                                                                                                                                                                                                                                      |
| 62  | Copilot (security)                         | Failed-run messages can echo chained option values into the shared channel                                                                      | Only a fixed, value-free error class is published; the full error still reaches scenes (§5.4 item 3)                                                                                                                                                                                                                                                                           |
| 63  | Copilot                                    | Frontend refusals sent nothing, so an earlier success stayed displayed                                                                          | Refusals publish `failed` with a class; `unresolved` context when the digest can't be computed (§5.4 item 3)                                                                                                                                                                                                                                                                   |
| 64  | Copilot                                    | Fixed DOM ids collide when two editors are mounted                                                                                              | `useId()` prefixes; two-editor axe test (§5.4 item 5)                                                                                                                                                                                                                                                                                                                          |
| 65  | Copilot (high)                             | RFC 0001 redacts pipeline output first, so the drop rule can't see the secret and `[redacted]` becomes an option value                          | Pipeline variables refused (400) and not offered until a follow-up passes per-cell redacted flags and drops those rows (§3)                                                                                                                                                                                                                                                    |
| 66  | Copilot (12:35Z, on 44c17ad)               | Applying hint properties when no selection is saved exposes newly hinted fields; default should be none                                         | No change: fixed in 462f8ee (row 20) and kept since: properties default to none, always an explicit list, hints only suggested on click, never read at run time (§5.1, §5.3)                                                                                                                                                                                                   |
| 67  | Copilot (12:35Z, on 44c17ad, security)     | JSON decoding and numeric frame fields round integer IDs above 2^53 on the HTTP path                                                            | No change: fixed in 462f8ee (row 23) and 02b7f95 (row 49): `json.Number` decoding (HTTP-FR-13, #68, open, phase 1 prerequisite), the reader converts to strings without a numeric frame, integral float64 at or beyond ±2^53 drops the row; HTTP-path test of `9007199254740993` (§5.2 steps 2–3, §8, VAR-FR-02)                                                               |
| 68  | Copilot (12:35Z, on 44c17ad, security)     | `redact` skips secrets under 3 bytes and the Basic credential; #63 covers errors, not frames                                                    | No change to the design: fixed in 462f8ee (row 16) and 2b65f51 (row 47): whole-value match for every secret and sent form, variable queries refused on connections with a secret under 3 bytes. #63 has since shipped on `mvp` (Basic credential, short-secret test); this revision points at it (§1, §5.2 step 4) and VAR-SEC-01's acceptance names one- and two-byte secrets |
| 69  | Copilot (12:35Z, on 44c17ad)               | Cutting values or properties changes identities and can merge rows after dedup                                                                  | No change: fixed in 462f8ee (row 23): only the text is cut; a longer value or property drops the row; VAR-NFR-01's acceptance now names the 1 024- and 1 025-rune cases (§5.2 step 7, §12.4)                                                                                                                                                                                   |
| 70  | Copilot (12:35Z, on 44c17ad)               | Name conversion can exceed 64 characters with suffixes and leaves `text`/`value` usable                                                         | No change: fixed in 462f8ee (row 19) and 1f62f35 (row 34): `_prop` suffix for reserved names, length-aware cut before suffixes, tests for a 65-letter name and a 64-character name needing `_2`, fuzz target (§5.2 step 8, §8, VAR-FR-03)                                                                                                                                      |
| 71  | Verification against `mvp` (this round)    | The shared matcher on `mvp` (#63) also matches the JSON-string-escaped form; the RFC named three forms and `secrets()` in `datasource.go`       | Drop rule uses all four forms of `redactValues` (raw, query, path, JSON-string); references point at `pkg/plugin/redact.go`; #63 and #67 marked done on `mvp` (§1, §5.2 step 4, T3, §8, §9, VAR-SEC-02)                                                                                                                                                                        |
| 72  | Copilot (overview on 9b01241, unpublished) | The PR description still says the frame uses `__text`/`__value`, contradicting §5.2 step 6                                                      | PR description corrected to `text`/`value` (and to drop-not-redact, text-only truncation); RFC unchanged                                                                                                                                                                                                                                                                       |
| 73  | Codex (P2)                                 | With a custom All value scenes bypasses the formatter, so whole references collected nothing                                                    | A whole reference that collected nothing but returned a non-empty string yields that string as one element; scalar and array tests (§5.5)                                                                                                                                                                                                                                      |
| 74  | Copilot                                    | The over-1 000 notice said All can't be passed, contradicting the custom All rule                                                               | Notice qualified to All without a custom all value, with the custom value as the fix (§5.4 item 4)                                                                                                                                                                                                                                                                             |
