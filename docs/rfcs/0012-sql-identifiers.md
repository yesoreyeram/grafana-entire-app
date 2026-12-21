# RFC 0012: SQL identifier parameters and a scoped schema browser

| Field          | Value                                                                                                                                                                                                                                                                                          |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 17)                                                                                                                                                                                                                                                                            |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                                                                                                                                                                              |
| Created        | 2026-12-21                                                                                                                                                                                                                                                                                     |
| Area           | sql, manifest, security, ui                                                                                                                                                                                                                                                                    |
| Requirements   | [sql-connector.md](../requirements/sql-connector.md) `SQL-IDN-01`…`SQL-IDN-14`, all `Proposed (RFC 0012)`; refines SQL-FR-04 and SQL-FR-08                                                                                                                                                     |
| Related        | SQL-FR-03, SQL-FR-05, SQL-FR-10, SQL-FR-11, SQL-NFR-01, SQL-NFR-02, SQL-NFR-03, SQL-NFR-04, SQL-NFR-05, SQL-NFR-06, SEC-FR-09, SEC-FR-11, SEC-NFR-05, MAN-NFR-02, MAN-FR-10, MAN-FR-14, AUD-FR-01, REL-FR-01, SCL-FR-01, OBS-NFR-01, UI-NFR-02; RFC 0003 (#66), RFC 0004 (#69), RFC 0011 (#80) |
| Decision owner | Repository owner                                                                                                                                                                                                                                                                               |

## 1. Summary

A sql manifest can bind **values** safely today (`${param}` always becomes a driver placeholder,
`pkg/sqltemplate/bind.go`), but it can't let a user pick **which table or column** a query reads: a
placeholder can't stand for a name, and a reference inside quotes is refused
(`compile.go:errQuotedReference`). Authors who need "pick a table" either publish one query per table
or give up. Grafana's own SQL datasources solve it with free-text SQL, which Entire deliberately does
not offer (SQL-FR-03).

This RFC adds:

1. A query-param type **`identifier`** whose value the compiler writes into the SQL as a **quoted,
   schema-qualified identifier in the dialect's syntax** (`"events"."orders"`, `` `events`.`orders` ``,
   `[events].[orders]`), never as text and never bound, and only after the value is **checked against a
   scope the manifest declares**: a static allow-list, or the live catalog restricted to allow-listed
   schemas. System schemas, quote characters and tables that make the database connect elsewhere are
   never in scope.
2. A **schema browser**: three read-only resource routes on the datasource (`sql/schemas`,
   `sql/tables`, `sql/columns`) that list the objects in the manifest's declared browse scope, with
   fixed per-dialect catalog statements, bounded rows, a short timeout and a per-instance cache. The
   query editor uses them to fill identifier pickers (`Combobox`), and the same catalog snapshot is
   what catalog-scoped identifiers are validated against.
3. **Pinned lexical session settings** on every driver (MySQL `sql_mode`, PostgreSQL
   `standard_conforming_strings`, SQL Server `QUOTED_IDENTIFIER`) and lexer fixes, so the compiler reads
   SQL exactly as the database does. This also closes an existing gap: the compiler treats MySQL `"…"` as
   an identifier while MySQL's default mode treats it as a string with backslash escapes.

Nothing in this RFC lets a user type SQL, and no value ever becomes unquoted SQL text.

**Delivery (revision 9):** phase 1 ships column identifiers with `allow` scopes on all four drivers,
the position rule and the lexer pinning. Table identifiers, catalog scopes and the schema browser
(items 1's table part and 2) are designed here but ship only after gate G3 shows, per driver, that the
eligibility check can be pinned to the object the statement reads, name resolution included (D16).

## 2. Glossary

- **Identifier param:** a query param with `type: "identifier"`.
- **Scope:** the set of names an identifier param accepts: `allow` (static list in the manifest) or
  `catalog` (every eligible object of the declared kind in the declared schemas that the connection's
  database user can see).
- **Catalog snapshot:** the result of the fixed catalog statements for one connection, driver and
  schema (tables) or table (columns), cached per instance (§6.5).
- **Eligible table:** a base table or view stored by the database itself; foreign, external and
  remote-engine tables are not eligible (§6.5).
- **System schema:** a schema holding the database's own metadata or users. Per-dialect deny lists,
  compared after Unicode case folding: PostgreSQL `information_schema` and every name starting with
  `pg_`; MySQL `mysql`, `sys`, `performance_schema`, `information_schema`; SQL Server `sys`,
  `INFORMATION_SCHEMA`, `guest`, every `db_*` role schema; ClickHouse `system`, `information_schema`,
  `INFORMATION_SCHEMA`. The lists are constants in `pkg/sqltemplate` with shared Go/TS fixtures.

## 3. Motivation

### 3.1 What happens today

- `sqltemplate.Compile` turns every `${name}` into a placeholder (`bind.go:reference`); a template that
  needs a table name can only hard-code it. The `tables` query of
  `src/samples/postgres-sample.manifest.json` can list tables, but no query can then read one the user
  picked.
- Macro columns are fixed text matched by a regex (`macros.go:18-19`); a user can't choose the time
  column either.
- SQL-FR-04 ("identifiers only from a param of type `identifier` validated against an allow-list or the
  live schema") and SQL-FR-08 ("schema browser via resource calls") are `Todo` with no design. The only
  resource route is `GET manifest` (`pkg/plugin/datasource.go:362-385`).
- The compiler's lexer doesn't match every database's: MySQL `"…"` is lexed as an identifier without
  backslash escapes (`compile.go` `step`, `quoted('"', false)`), ClickHouse backslash escapes inside
  backtick identifiers aren't recognised, and no driver pins the session settings that decide quoting
  (`mysqlReadOnlySession`, `postgresSessionDefaults`). Today a mismatch can only misnumber placeholders in
  a template a registry editor wrote; once catalog names become SQL text it would matter more.
- The tempting shortcuts are all unsafe: string-replacing a value into the SQL (injection), dialect
  escaping without a scope (reads any table the database user can, including `pg_catalog` or
  `mysql.user` where granted), or a free-text SQL editor (removes SQL-FR-03 altogether).

### 3.2 Expected value

- **Who benefits:** manifest authors (one query instead of N), dashboard builders (a table or column
  picker, dashboard variables that switch tables), and security reviewers (one audited mechanism
  instead of copy-pasted queries, and a lexer that matches the databases).
- **How we'd know:** the sample manifests drop their per-table copies; the e2e test switches a panel's
  table through a dashboard variable; the real-database round-trip test (§9) passes for hostile names.
- **Cost:** a compiler extension, a validator rule set (Go and TS), three resource routes, one editor
  control, session settings per driver. `golang.org/x/text` (NFC checks) moves from an indirect to a
  direct dependency; `golang.org/x/sync` (single-flight) is already direct.

## 4. Goals and non-goals

**Goals**

1. Identifier params for tables, views and columns on all four drivers.
2. Values are accepted only from a declared scope, checked server-side on every run, and emitted as
   dialect-quoted, schema-qualified identifiers built from canonical names.
3. A schema browser limited to the manifest's declared browse scope, never system schemas, usable by
   the query editor and by nobody who can't already query the connection.
4. A compiler lexer that matches each database's lexer under pinned session settings.
5. Identical validation in Go and TypeScript (MAN-NFR-02) and identical compile output fixtures.

**Non-goals**

- Free-text SQL or a SQL code editor (SQL-FR-03 stays absolute).
- Identifiers in connection fields (`${config.table}`): a datasource writer could then widen what every
  dashboard reads; revisit with RFC 0004's roles.
- Identifier references inside macros (`$__timeFilter(${col})`) in phase 1 (D6).
- Several tables in one param (`multi` with `kind: "table"` would compile to a cross join, D9).
- **Table identifiers, catalog scopes and the schema browser on any driver until gate G3** (revisions
  6 and 9, D16): the eligibility check must be pinned to the object the statement reads, **name
  resolution included**. On MySQL/MariaDB, SQL Server and ClickHouse no read-only mechanism pins the
  relation; on PostgreSQL the `ACCESS SHARE` lock pins the relation but not the schema name (a schema
  owner can rename the checked schema away and another into its place, reproduced by Copilot on
  PostgreSQL 16). §6.4 step 5 and §6.5–§6.6 stay as the design phase 2 will build **once G3 shows** a
  mechanism that pins both; until then this RFC ships column identifiers with `allow` scopes on all
  four drivers, the position rule and the lexer pinning.
- Identifier references in any statement other than a single `SELECT`/`WITH` query (D17).
- Function names, operators, `ORDER BY` direction keywords: only object names.
- Names containing `.`, `,`, quote or bracket characters, backslashes or control characters (§6.2).
- PostgreSQL materialized views (not in `information_schema.tables`; use an `allow` scope or a view).
- Dependent dropdowns between params (MAN-FR-14) beyond "columns of the chosen table" (§6.6).

## 5. Use cases

1. **Table picker.** A manifest for an event store declares `table` with `kind: "table"` and
   `scope: {catalog: {schemas: ["events"]}}`. The editor lists `events.*` tables; the panel query is
   `SELECT count(*) FROM ${table} WHERE $__timeFilter(ts)` and compiles to `FROM "events"."page_views"`.
2. **Column chooser.** `metric` is a column identifier with `allow: ["cpu", "mem", "disk"]`;
   `SELECT ts AS time, ${metric} AS value FROM host_stats …`.
3. **Several columns.** `cols` is a multi-value column identifier; `SELECT ${cols} FROM …` compiles to
   `"a", "b"` (at most 64 values).
4. **Columns of the chosen table.** `col` is a column identifier with `catalog: {table: "table"}`; the
   editor lists the columns of whatever `table` is set to.
5. **Dashboard variable.** A `$table` variable feeds the param; the backend checks the interpolated
   value against the scope like any other value.
6. **Alerting.** An alert rule runs the same query; validation and quoting are server-side, so the rule
   behaves exactly like the panel.

## 6. Proposal

### 6.1 Manifest shape

```json
{
  "key": "table",
  "label": "Table",
  "type": "identifier",
  "identifier": {
    "kind": "table",
    "scope": { "catalog": { "schemas": ["events", "billing"] } }
  },
  "default": "events.page_views",
  "required": true
}
```

- `identifier.kind`: `table` (eligible tables and views) or `column`. Required.
- **Tables** are always emitted schema-qualified (`schema.table`), and every table value, `allow` entry
  and picker option **is** `schema.table` (revision 12: no default-schema resolution, so the editor and
  the backend always name the same table). Unqualified table names are
  never sent: PostgreSQL resolves them through `search_path` with `pg_catalog` searched first, and SQL
  Server falls back to `dbo`, so the object checked and the object read could differ.
- **Columns** are a single part (`column`), emitted unqualified, and the template may not qualify them
  either (`t.${col}` is refused, revision 12, §6.3). A multi-part column value could be read as a table in a `FROM` clause
  (`finance.payroll`), so it is refused (revision 3).
- **Use-site position** is checked by the compiler, not trusted to the author (§6.3): a table reference
  may appear only as a `FROM`/`JOIN` item, a column reference never there, and neither may be followed
  by `(` (a quoted name followed by `(` calls a function) or `.`.
- `identifier.multi`: columns only; a list of 1–64 values, emitted comma-separated. Default `false`;
  refused on tables (`identifier_multi_table`).
- `identifier.scope`: exactly one of
  - `allow`: 1–1 000 names in the forms above (tables in an `allow` scope are still checked for
    eligibility against the catalog, §6.4); or
  - `catalog: {schemas: [...]}` (tables): 1–32 schema names (ClickHouse: databases; SQL Server: schemas
    of the connection's database); or
  - `catalog: {table: "<param key>"}` (columns): the columns of the table chosen in that param, which
    must be a **single-valued, required table identifier param of the same query**. Its scope may be
    `allow` or `catalog`, and the table's schemas must be in `browse.schemas` (revision 6): listing
    columns is a catalog disclosure, so it needs the explicit metadata grant, and the editor loads the
    options through `sql/columns`, which answers only inside `browse`.
- Identifier params must be `required` or have a `default` (`identifier_optional`): an unset identifier
  can't be bound as `NULL` (`FROM NULL` is not SQL) and must not silently fall back.
- `options` is refused on identifier params (`identifier_options`): the scope is the list.
- `default`, when set, must be in an `allow` scope; with a catalog scope it is checked at run time like
  any value.
- `type: "identifier"` is refused in http manifests and in connection fields (`identifier_not_allowed`; a missing or unknown `kind` is `identifier_kind`).
- Every name in `allow`, `schemas` and `browse` passes §6.2's rule for the manifest's driver, and a
  system schema (case-folded) is refused (`identifier_system_schema`).
- The manifest declares what the **schema browser** may reveal as `browse: {schemas: [...]}` at top
  level (1–32 names, optional). `browse` is an **explicit metadata grant** by the author, independent of
  query scopes (revision 3): it is needed only by catalog scopes (their schemas must be in it,
  `identifier_scope_outside_browse`) and is never implied by an `allow` scope, so a manifest with only
  allow-lists exposes no catalog listing at all. Adding or widening `browse` is security-relevant in
  the publish review (§6.8).

`pkg/manifest/manifest.go` gets `Identifier *IdentifierSpec` on `Input` and `Browse *Browse` on
`Manifest`; both copies of `manifest.schema.json` and `src/shared/manifest.ts` change in step, with
shared fixtures.

### 6.2 Name rule, lexical settings and quoting

**Name rule** (publish and run time, Go and TS from the same fixtures; the backend decides when the
browser's `normalize()` disagrees, since Unicode versions differ):

- Each part is valid UTF-8 in **NFC**, at most the driver's limit: PostgreSQL 63 bytes (it silently
  truncates longer names, so two names could reach one table), MySQL 64 characters, SQL Server 128
  characters, ClickHouse 128 bytes. MySQL names must also stay in the Basic Multilingual Plane (no
  supplementary characters such as U+1F600, which MySQL identifiers can't hold); ClickHouse names may not
  contain `?` (revision 16: clickhouse-go 2.53 already leaves `?` inside quoted identifiers alone,
  `bind.go:338`, but refusing it costs nothing).
- Refused characters: every code point in the Unicode categories `Cc` (controls), `Cf` (format: all
  bidi controls including U+061C, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069, and invisible ones
  such as U+200B–U+200D, U+2060, U+FEFF), `Zl`, `Zp`, `Co` and `Cn` (unassigned, so the Unicode version
  of the pinned Go/TS tables decides; revision 10); and `.`, `,`, `"`, `` ` ``, `'`, `[`, `]`, `\`, `$`,
  `{`, `}` (`$` and braces because `applyTemplateVariables` would interpolate `$name` and `${name}` in a
  selected literal; revision 10); no leading or trailing whitespace; no empty part. Values that differ from their NFC form are refused, not
  normalised. `,` is refused because `applyTemplateVariables` formats variables as CSV
  (`src/datasource/datasource.ts:38-41`).
- SQL Server: a part may not start with `#` (`#t` and `##t` are temporary tables in `tempdb`, where the
  schema qualifier is ignored) or `@` (revision 4, `identifier_invalid`).
- Scope comparison is byte-exact against the canonical name (the `allow` entry or the catalog row), and
  the **canonical name** is what's emitted, never the caller's spelling.

**Lexical session settings** (SQL-IDN-13), applied with the existing read-only hooks before every
statement, catalog reads included:

| Driver     | Pinned                                                                                                                                                                                                                                                                                                                                                                                                                                            | Lexer change                                                                                                                                                                                                                                                                                                                                                                     |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| mysql      | `sql_mode` read on the connection, with `ANSI_QUOTES`, `NO_BACKSLASH_ESCAPES` **and every composite mode that implies one** (`ANSI`, and MariaDB's `ORACLE`, `DB2`, `POSTGRESQL`, `MSSQL`, `MAXDB`) removed, their other implied flags kept, set, then **`@@SESSION.sql_mode` re-read and refused** (`sql_mode_unpinned`) if either flag is still effective (revision 10)                                                                         | `"…"` is refused in templates (below); `--` starts a comment only when followed by whitespace or a control character (revision 10); macro column arguments may not use `"…"` (`$__timeFilter("ts")` would compare a string, revision 12); executable comments refuse identifier references                                                                                       |
| postgres   | `standard_conforming_strings=on` as a startup runtime parameter **and** `SET standard_conforming_strings = on` by a new `prepareSession` hook on the same connection before every statement (revision 10); a template may not contain a backslash inside a plain `'…'` literal (`postgres_backslash_literal`, revision 16: a server running with the setting off would read `'a\nb'` differently once it's pinned); `E'…'` strings are unaffected | references after a `U&` prefix are refused (`U&${col} UESCAPE '!'` would re-read the quoted name, revision 16)                                                                                                                                                                                                                                                                   |
| mssql      | `SET QUOTED_IDENTIFIER ON` by a new `prepareSession` hook on the same connection before every statement (revision 10)                                                                                                                                                                                                                                                                                                                             | nested block comments (`nestedComments` on, revision 12)                                                                                                                                                                                                                                                                                                                         |
| clickhouse | none (fixed by the server)                                                                                                                                                                                                                                                                                                                                                                                                                        | backslash escapes inside backtick and `"` identifiers; `# ` and `#!` start line comments (revision 10); nested block comments and heredocs (`$$…$$`, `$tag$…$tag$`) are lexed, and a reference inside a heredoc is refused like one inside quotes (revision 16; clickhouse-go 2.53 skips heredocs when binding, `bind.go:330`, so a placeholder there would misbind, not escape) |

**MySQL double-quoted text** (revision 10). Under `ANSI_QUOTES`, `"total"` is a column; without it, a
string. Pinning the mode would silently change what an existing template returns, so a MySQL
template may not contain `"…"` at all (`mysql_double_quote`): the validators refuse it at publish, and
a stored manifest that has it is refused at run time with a message to use `'…'` for text and
backticks for names. For the same reason a MySQL template may not contain a **backslash inside a
`'…'` literal** (`mysql_backslash_literal`, revision 13): removing `NO_BACKSLASH_ESCAPES` would turn
`'a\tb'` from a backslash and `t` into a tab. Wrong dashboard data is never the outcome; the query fails until the author
fixes the template.

**Quoting** (`Dialect.QuoteIdent`, new in `pkg/sqltemplate/dialect.go`): PostgreSQL `"part"`, MySQL and
ClickHouse `` `part` ``, SQL Server `[part]`, joined with `.`. Since the name rule refuses every quote,
bracket and backslash character, no escaping is needed; `QuoteIdent` still refuses (panics in tests,
errors at run time) any part containing one, as a second layer.

### 6.3 Compiler

**Position rule** (revision 6, positive recognition; SQL-IDN-03). The compiler already lexes
literals, quoted identifiers and comments. For a template with identifier references it also tracks,
per parenthesis depth, a **context** and the previous significant token, and accepts a reference only
in a position it positively recognises; anything unrecognised or ambiguous is refused
(`identifier_position`), never guessed:

- **Statement:** the template must be one `SELECT` or `WITH … SELECT` query. Any of `INSERT`,
  `UPDATE`, `DELETE`, `MERGE`, `OUTPUT`, `RETURNING`, `INTO`, `EXEC`, `EXECUTE`, `CALL`, `DO`, `SET`,
  `COPY`, `GRANT`, `CREATE`, `ALTER`, `DROP`, `TRUNCATE`, `TABLE` (PostgreSQL's `TABLE name` is `SELECT * FROM name`, revision 7), `LATERAL` or a `;` outside literals and comments, at any
  depth, makes every identifier reference in the template refused (D17). So does, in a MySQL template,
  an executable comment (`/*!…*/`, MariaDB `/*M!…*/`), whose content MySQL runs as SQL while the
  compiler skips it (revision 12: `SELECT 1 /*!50000 FROM */ ${col}`). So `DELETE ${col} OUTPUT
DELETED.x` can't treat a column value as a target, even where the database user could delete.
- **Contexts:** `select-list`, `from` (which includes join conditions, `ON` and `USING`, revision 5),
  `expression` (`WHERE`, `HAVING`, `GROUP BY`, `ORDER BY`, `QUALIFY`), and `other`. A `(` opens a new depth whose context is `subquery` if its first token is
  `SELECT`/`WITH` (then contexts restart), `expression` if the enclosing context is `select-list` or
  `expression`, and `other` otherwise, so a parenthesis inside a `FROM` clause (`FROM (${col})`, a
  parenthesised join) is `other` and refuses every reference.
- **Tables** are accepted only in context `from`, at the depth of its `FROM` keyword, directly after
  `FROM`, `JOIN` (any form) or a `,` of that clause, with a next significant token from an explicit
  **follow set** (revision 12): `AS` followed by an alias; an alias, meaning a plain or quoted identifier
  that isn't a reserved word of the shared list; a join keyword (`JOIN`, `INNER`, `LEFT`, `RIGHT`,
  `FULL`, `CROSS`, `NATURAL`); `ON`, `USING`, `WHERE`, `GROUP`, `HAVING`, `WINDOW`, `QUALIFY`, `ORDER`,
  `LIMIT`; a set operator (`UNION`, `INTERSECT`, `EXCEPT`); `,`; `)` closing a subquery; or the end;
  never `(` or `.`. Shared positive fixtures cover `FROM ${table} LEFT JOIN …`,
  `FROM ${table} UNION ALL SELECT …` and `FROM ${table} AS t`.
- **Columns** are accepted only in `select-list` and `expression` contexts and never in `from`; the
  `from` context lasts from `FROM` to `WHERE`/`GROUP BY`/`HAVING`/`WINDOW`/`QUALIFY`/`ORDER BY`/
  `LIMIT`/a set operator/the closing parenthesis of its depth, so join conditions (`ON …`) are inside it
  and refuse columns (revision 5: a comma after `ON` starts a new table item). The next significant
  token may not be `(` or `.`, and a column reference may **not be qualified** at all (revision 12:
  PostgreSQL field notation `t.calc` calls a function `calc(t)` when `t` has no such column, so
  `t.${col}` could call a function). Authors who need to qualify select from a subquery that names the
  columns. A column reference is also refused as the operand of `IN`, `NOT IN`, `GLOBAL IN` and
  `GLOBAL NOT IN` (revision 12: ClickHouse reads a bare identifier there as a table).
- **Column neighbourhoods are an allow-list** (revision 14). Review rounds kept finding keyword
  positions where a bare name stops being a column (`IN x`, `NEXT VALUE FOR x` on SQL Server, which
  consumes sequence values outside the rolled-back transaction, field notation, `TABLE x`). Instead of
  listing such positions, a column reference is accepted **only** when both neighbours, the previous
  and next significant tokens at the same depth, form one of these pairs:
  - **select item:** previous `SELECT`, `DISTINCT` or a `,` of the select list; next `,`, `AS`
    followed by an alias, `FROM`, or the end of the select list;
  - **grouping or ordering item:** previous `BY` (of `GROUP BY`/`ORDER BY`) or a `,` of that list; next
    `,`, `ASC`, `DESC`, `NULLS`, a clause keyword (`HAVING`, `ORDER`, `LIMIT`, `OFFSET`, `WINDOW`,
    `QUALIFY`), a set operator, `)` closing the enclosing subquery, or the end;
  - **comparison operand** in `WHERE`/`HAVING`/`QUALIFY`: one side is a comparison operator (`=`, `<>`,
    `!=`, `<`, `>`, `<=`, `>=`) and the other is `WHERE`, `HAVING`, `QUALIFY`, `AND`, `OR`, `NOT`, a `(`
    whose context is `expression`, a matching `)`, a clause keyword, or the end; `IS [NOT] NULL` after
    it is allowed.

  Everything else, including function arguments, `IN`/`BETWEEN`/`LIKE` operands, `CASE` branches,
  arithmetic and any vendor keyword before or after, is refused with `identifier_position`. A **`multi`**
  column reference is accepted only as a select item or a grouping/ordering item, never as a comparison
  operand, since it expands to a comma-separated list (revision 15). The
  enumerated refusals above stay as named regression cases.

The rule runs at publish (SQL-FR-11's compile step, built here for identifier references if SQL-FR-11
hasn't landed) and again at every run, from the same code. Regression fixtures include
`FROM ${col}`, `FROM (${col})`, `FROM (a JOIN ${col} …)`, `${col}(1)`, `${table}.x`, `x.${table}`,
`JOIN ${col}`, a column in a `FROM` comma list, `FROM a JOIN b ON true, ${col} p`,
`JOIN b ON a.x = ${col}`, `DELETE ${col} OUTPUT DELETED.x`, `SELECT …; SELECT ${col}`, and a quoted
function name (`"pg_read_file"(…)`), `SELECT EXISTS (TABLE ${col})`; real-database negative tests run SQL Server `DELETE … OUTPUT` and
MySQL `FROM (${col})`; revision 12 adds `t.${col}` against a PostgreSQL computed field, MySQL
`/*!50000 FROM */ ${col}`, ClickHouse `x IN ${col}`, and SQL Server nested comments
(`/* a /* b */ c */`), each against the real database.

`sqltemplate.Input.Lookup` keeps its signature; a new `Input.Identifier func(name string)
(IdentValue, bool)` returns the canonical, validated parts for identifier params. In `reference()`:

1. If `Identifier(name)` reports the name, the compiler writes `QuoteIdent(parts)` (comma-joined for
   `multi` columns) into the output and binds **nothing**.
2. Otherwise the existing bind path runs, unchanged.

References inside quotes stay refused, so `'${table}'` can't turn a name into text. Identifier
references in macro arguments are refused with a message (D6). `executedQueryString` (`sqlMeta`) shows
the quoted canonical names, and the **whole compiled SQL goes through the connection's redactor**
(short-secret handling included) before it is returned as metadata, because a scope-checked name could
still contain a secret (revision 10).

**No adjacency** (revision 10): the characters immediately before and after an identifier reference
must not be a quote, backtick, bracket, identifier character or `.` (no `.` on either side, since columns are never qualified), so `"x"${col}`, `${col}"y"`, `master.${table}` and
`${col}()` can't merge with or qualify the emitted name or call it. Qualified `multi` column references (`l.${cols}`, revision 11) are refused like every qualified
column reference.

`compileSQL` (`pkg/plugin/sql.go`) builds the `Identifier` callback from `v.sqlValue`'s declared-param
map: only declared identifier params qualify (SEC-FR-11 already refuses `config.*` and `__*` keys, and
connection fields can't be identifiers).

### 6.4 Run-time scope check

Before compiling, `checkIdentifiers(qt, v, catalog)` checks table params first, then column params
(a column param whose table param fails reports the table's error, not its own):

1. **Shape:** a string for single params; a list of 1–64 strings for `multi` columns. A list on a
   single param (a multi-value or "All" variable), or a single value containing `,` (how
   `applyTemplateVariables` renders a multi-value variable in a scalar param), is `identifier_type`,
   checked before the name rule (revision 10).
2. **Name rule** (§6.2), else `identifier_invalid`.
3. **Scope:**
   - `allow`: exact membership; for tables, also eligibility (step 4).
   - `catalog` tables: the schema part must be in `schemas`, and the table in that schema's snapshot.
   - `catalog` columns: the column must be in the snapshot of the (already validated) table.
4. **Freshness:** a hit is accepted from a snapshot up to **5 minutes** old (a table dropped since then
   still fails at the database); a snapshot older than the 60 s TTL is refreshed in the background. A
   **miss** forces one refresh, at most **once per key every 15 s**; misses inside that window are
   refused from the negative cache with `identifier_out_of_scope` and counted with `reason="catalog_refresh_throttled"`.
   So random values cost at most one catalog read per key per 15 s, and a table created a moment ago
   works after at most 15 s.
5. **Eligibility at use, pinned** (revisions 3–7): on PostgreSQL every table reference, both scopes,
   is compiled as **`ONLY "schema"."table"`**, so the scan never includes inheritance children or
   partitions, and **partitioned tables (relkind `p`) and every table with inheritance children are ineligible**
   (revision 12: `ONLY` would silently drop the children's rows, which for inheritance-based storage
   changes dashboard and alert results without an error) (revision 7: `ATTACH PARTITION`
   takes only `SHARE UPDATE EXCLUSIVE` on the parent, which no lock a read-only transaction may take
   conflicts with, so the descendant tree can't be pinned; `ONLY` makes it irrelevant for every other
   table). The query's read-only transaction then takes **`LOCK TABLE ONLY <schema>.<table> IN ACCESS
SHARE MODE`** (it conflicts with the `ACCESS EXCLUSIVE` lock that `DROP`, `ALTER … RENAME` and
   `ALTER … SET SCHEMA` need, and is held until the rollback), runs `tableInfo(schema, table)` (relkind, children
   and the schema **as the database resolved it** through `to_regclass`), then the statement. The
   object checked is the object read, and nothing attached to it is read. The lock, `to_regclass` and
   the statement all use the same `QuoteIdent` form of the canonical parts (`"Events"."Orders"`), never
   raw or unquoted text, so mixed-case names can't make them name different relations (revision 12). A missing or ineligible
   table, or a resolved system schema, is `identifier_out_of_scope` and the statement isn't sent. Lock
   waits are bounded by the statement timeout (`lock_timeout` set to it). On MySQL/MariaDB, SQL Server
   and ClickHouse (which has no transactions, `pkg/sqlrun/sqlrun.go:98-103`) no read-only mechanism
   pins the object, so table identifiers are out of scope there until gate G3 shows one (D16);
   partitioned PostgreSQL tables likewise wait for gate G4 (D19).
6. Any failure refuses the query with status 400 before the statement runs. Failures are downstream
   errors (REL-FR-01): the query is wrong, not the plugin.

**Fail closed:** if a catalog-scoped check needs a read and the catalog can't be read (timeout,
permission, governor refusal, oversize), the query is refused with `catalog_unavailable` or
`catalog_too_large` (502/400, downstream), never run unchecked. `allow`-scoped params don't need a
snapshot; their tables still get the per-query eligibility check (step 5).

**Draft runs** use the draft manifest's scopes. Drafts are not a scope boundary: registry editors, the
only people who can run drafts (SEC-FR-09), can already run any template there.

### 6.5 Catalog reads and cache

- A new `sqlrun.DB.Catalog(ctx, stmt, maxRows)` runs catalog statements through the same read-only
  session and transaction as `Query` (`pkg/sqlrun/query.go:readOnly`), but with **its own row cap**
  (not the connection's `Limits.RowLimit`, which can be 1) and **its own 10 s deadline that includes waiting
  for a pooled connection**. The plugin uses it through a `CatalogReader` interface, so tests use a
  counting fake.
- At most **one catalog read per instance at a time** (a semaphore acquired before RFC 0011's governor
  slot when that lands), so catalog reads use at most one of the pool's 10 connections
  (`sqlrun.MaxOpenConns`) and can't starve panels.
- **Aggregate budget** (revision 3): snapshot reads (refreshes, forced misses and browser calls) take a
  token from a **per-destination** budget (the registry below, revision 16) of **at most 20 reads in any rolling 60 s window**, at most 5 of them
  back to back (revision 12: a rolling-window ceiling, so the burst can't exceed 20 a minute); at most **4 waiters** queue
  for the semaphore, and further requests are refused at once; the 10 s deadline covers the bucket, the
  queue and the semaphore. A refused read answers `catalog_unavailable` and counts
  `reason="catalog_budget_exhausted"`. Cycling through thousands of valid tables therefore costs at
  most 20 snapshot reads a minute per instance; the per-query `tableInfo` check runs on the query's own
  connection inside its slot, not in this budget.
- Fixed statements per dialect in `pkg/sqlrun/catalog.go`, **one schema per statement**, the schema
  bound as a parameter, `LIMIT 5001` (`TOP 5001` on SQL Server; 5 000 tables per schema; 2 001 for 2 000 columns per table).
  Only eligible tables:
  - PostgreSQL: `information_schema.tables` with `table_type IN ('BASE TABLE', 'VIEW')` (excludes
    foreign tables), not a partitioned table and without inheritance children (relkind `p`, `pg_inherits`, the same rule as §6.4 step 5, so the
    browser never offers what the check refuses; revision 9), **and no foreign descendant** (revision 5): a parent whose inheritance or
    partition tree contains a foreign table at any depth (a recursive walk of `pg_inherits` for
    relkind `f`) is ineligible, because a scan of the parent includes its descendants and would contact
    the foreign server; columns from `information_schema.columns`.
  - MySQL and MariaDB: `INFORMATION_SCHEMA.TABLES` with `TABLE_TYPE = 'VIEW'` or a **local-engine
    allow-list** (`InnoDB`, `MyISAM`, `Aria`, `MEMORY`, `ROCKSDB`), so `FEDERATED`, `FEDERATEDX`,
    `SPIDER`, `CONNECT` and any engine added later are excluded (revision 3).
  - SQL Server: `sys.tables` with `is_external = 0` plus `sys.views`, joined to `sys.schemas`
    (metadata visibility limits rows to objects the user has a permission on).
  - ClickHouse: `system.tables` filtered by `database` with an engine allow-list (`*MergeTree`, `Log`,
    `TinyLog`, `StripeLog`, `Memory`, `View`, `MaterializedView`); `URL`, `S3`, `MySQL`, `PostgreSQL`,
    `JDBC`, `Distributed`, `Kafka` and other remote engines are excluded, because reading them makes the
    database connect elsewhere, around the host policy (SQL-NFR-06).
- More rows than the cap refuses catalog scopes for that schema (`catalog_too_large`, advising an
  `allow` scope or narrower schemas) rather than truncating, which would refuse valid names at random.
- Names failing §6.2's rule are left out of the snapshot (and counted), so neither the browser nor the
  check ever offers or accepts them.
- **Browser rows are re-checked** (revision 12): every returned row's schema must equal a `browse`
  entry **byte for byte** and pass the case-folded system deny list, and SQL Server objects with
  `is_ms_shipped = 1` are dropped, before anything is cached or served, so an accent-insensitive
  collation can't let `ḋb_owner` stand in for `db_owner`. Column statements, **on both the snapshot and the allow-list path**, join the same eligibility
  filter on the current object, so a table replaced by an ineligible one after its table snapshot
  lists no columns.
- The same filters, as a one-table statement (`tableInfo`), back the per-query eligibility check
  (§6.4 step 5).
- **Admission state outside the instance** (revision 10): the snapshot-read budget, the per-key
  throttle and negative cache live in a per-destination registry (driver, host, port, database), not in
  the instance or the LRU. The budget is shared per destination, but **negative decisions and the
  per-key throttle are keyed by visibility context too** (destination plus database user, revision 13),
  because what a catalog shows depends on the user: a less-privileged connection's miss must not
  suppress a refresh for a more-privileged one. Living outside the instance means settings saves, re-created connections and more connections on the same
  database don't reset or multiply them (RFC 0011 §6.1's rule); a full registry fails closed. Table
  snapshots and column snapshots use **separate** LRUs, so column-key churn (more than 64 distinct
  tables) can't evict the table snapshots panels hit.
- **Cache:** per datasource instance, keyed by `(driver, schema)` for tables and `(driver, schema,
table)` for columns, because contents depend on the connection, not the manifest revision (a publish
  doesn't re-read the catalog; scopes are applied when checking). 60 s TTL, 5 min hit grace, LRUs of 64
  entries and **4 MiB each** (table and column caches separately), single-flight per key (`golang.org/x/sync/singleflight`, as SCL-FR-01 does for
  the registry). A settings change disposes the instance and its cache (`lifecycle.go`). Replicas
  cache separately and can disagree for up to one TTL; that's acceptable because each replica checks
  against its own snapshot before sending.

### 6.6 Schema browser routes

Added to `callResource` (`pkg/plugin/datasource.go:362`), sql manifests only (http: 404):

| Route                              | Returns                                                                                                                                                         |
| ---------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET sql/schemas`                  | the `browse.schemas` that exist and the user can see                                                                                                            |
| `GET sql/tables?schema=s`          | `[{schema, name, value, type: "table"\|"view"}]` of the eligible tables of `s`; `value` is the canonical `schema.table` the param takes                         |
| `GET sql/columns?schema=s&table=t` | `[{name, type}]` of `s.t`; `type` is the database type name **redacted, then cut** to 64 bytes (a ClickHouse `Enum8('…')` type can carry any text, revision 16) |

- `sql/columns` answers only for a table present in the tables snapshot of `s`, or one in an `allow`
  scope of the manifest after a one-table eligibility lookup (so a schema too large to snapshot still
  gets column pickers for its allow-listed tables; revision 10), so arbitrary table names can't make
  the plugin read the catalog or evict cache entries.
- Names that contain any of the connection's secrets (the redactor's matcher and short-secret policy)
  are **omitted** from every route and snapshot, never masked, since a masked name couldn't be
  selected (revision 10).
- `?draft=true` follows the `GET manifest` rule: registry editors only (`resourceDraftAccess`).
- A `schema` outside `browse.schemas`, a system schema, or a table not in the snapshot is 404 (not 403,
  so the response doesn't say what exists).
- Responses are JSON with `Cache-Control: no-store`, at most 512 KiB; a larger answer is
  `catalog_too_large` (an error, never a truncated list).
- For a column param, the editor interpolates the table param's value with `getTemplateSrv().replace`
  (variables) before calling `sql/columns`.

**Who can call them** (revision 10). The routes **always** check the caller's `datasources:query`
permission on this datasource through Grafana's authorization API with the caller's token (RFC 0004's
helper), and **fail closed**, whatever Grafana version runs. Gate G1 still records whether Grafana
itself refuses such calls on every resource path (`/api/datasources/uid/:uid/resources/*`, the legacy
`/api/datasources/:id/resources/*`, the `/apis/…` endpoints), as defence in depth, but no code path
depends on it, so an untested future version can't inherit a missing check.

**What the browser discloses** (revision 3). The browser lists every eligible table the database user
can see in `browse.schemas`, which can be more than a query's scopes accept (a schema browsed for one
catalog-scoped param also shows tables nothing else queries). That is deliberate and explicit:
`browse` is a metadata grant the author states and the publish review shows as security-relevant; an
allow-list never creates one. Tests assert that a manifest without `browse` answers 404 on every route,
and that one with `browse` lists exactly the eligible visible tables of those schemas.

### 6.7 Editor

- `ParamField` (`src/datasource/components/ParamField.tsx`) renders identifier params with `Combobox`
  (single) or `MultiCombobox` (`multi` columns), never the deprecated `Select`. Options come from the
  `allow` list or, for catalog scopes, from the routes (one request per scoped schema, merged, each
  option's value the route's schema-qualified `value` and its label `schema.table`, so equal table
  names in two schemas stay distinct; async options, loaded on open, debounced, with
  the loading state). Dashboard variables are **appended to the options** (as the existing select
  params do) and `createCustomValue` stays `false`, so free text can't be entered; the backend checks
  the interpolated value anyway.
- Errors from the routes show inline under the field, never as a toast, and don't block editing.
- `applyTemplateVariables` is unchanged; commas are refused in names (§6.2), so CSV formatting can't
  split or merge one. "All" on a multi-value column variable needs no custom `allValue`; on a single
  param it is `identifier_type`, and the editor says so.
- The manifest editor's JSON schema gains `identifier` and `browse` (MAN-FR-10).

### 6.8 Validators and `Compare`

- Go (`pkg/manifest/input_rules.go`, new `identifier_rules.go`) and TS (`src/shared/manifest.ts`) apply
  §6.1–§6.2 with the same messages (`messages.go`).
- SQL-FR-11 (compile at publish), when built, compiles identifier references with a placeholder name
  that satisfies the rule.
- `Compare` (`pkg/manifest/compare.go`): `ChangeSummary` gains an optional
  `SecurityRelevant []string` (JSON `securityRelevant`; absent in older audit records, read as empty; TS mirror and the publish
  dialog updated; AUD-FR-01's stored summaries keep their shape otherwise). `compareQuery`, which
  compares only `Type` today, learns identifier specs: removing an allowed name or schema, changing
  `kind`, `multi` or the column's table param is **breaking**; adding names or schemas to a scope or
  `browse` are **security-relevant**; **any** scope-mode change (`allow` ↔ `catalog`) is both
  security-relevant and breaking (revision 12).

## 7. Security considerations

| #   | Threat                                                                                                                                                                                                                                       | Mitigation                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | Requirement            |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------- |
| T1  | SQL injection through an identifier value                                                                                                                                                                                                    | Scope membership first; name rule refuses every quote, bracket, backslash, comma, dot, control, bidi and zero-width character; quoting refuses them again                                                                                                                                                                                                                                                                                                                  | SQL-IDN-02, SQL-IDN-03 |
| T2  | The compiler's lexer and the database disagree (MySQL `"…"` and `ANSI_QUOTES`, `NO_BACKSLASH_ESCAPES`, `standard_conforming_strings`, `QUOTED_IDENTIFIER`, ClickHouse backslashes)                                                           | Session settings pinned per driver before every statement; lexer fixed for MySQL and ClickHouse; real-database round-trip test                                                                                                                                                                                                                                                                                                                                             | SQL-IDN-13             |
| T3  | An unqualified name resolves to a system object (`pg_catalog` searched first, SQL Server `dbo` fallback)                                                                                                                                     | Tables always emitted schema-qualified with canonical names; table values are always `schema.table` (revision 12)                                                                                                                                                                                                                                                                                                                                                          | SQL-IDN-01, SQL-IDN-04 |
| T4  | Reading system catalogs (`pg_authid`, `mysql.user`, `sys.sql_logins`) through case or prefix variants                                                                                                                                        | Per-dialect deny lists, Unicode case-folded, `pg_` prefix; refused at publish, at run time and in the browser                                                                                                                                                                                                                                                                                                                                                              | SQL-IDN-01, SQL-IDN-04 |
| T5  | Cross-database reads with three-part names (SQL Server `master.dbo.x`)                                                                                                                                                                       | Columns single-part, tables exactly two parts                                                                                                                                                                                                                                                                                                                                                                                                                              | SQL-IDN-01             |
| T5a | A column value used as a table (`FROM ${col}`) or a name used as a function (`${col}(…)`, `"pg_read_file"(…)`)                                                                                                                               | Compiler position rule at publish and run time; columns single-part                                                                                                                                                                                                                                                                                                                                                                                                        | SQL-IDN-03             |
| T6  | Tables that make the database connect elsewhere (fdw, `FEDERATED`/`FEDERATEDX`/`SPIDER`, external, ClickHouse `URL`/`S3`/`Distributed`) bypass the host policy, including through a static allow-list or a cached hit after drop-and-replace | Local-engine and type allow-lists per driver; eligibility re-checked per query on the query's connection for both scopes                                                                                                                                                                                                                                                                                                                                                   | SQL-IDN-14             |
| T7  | A Viewer picks a table the author didn't intend                                                                                                                                                                                              | Only declared scopes inside `browse.schemas`, and only what the DB user can see; read-only session unchanged                                                                                                                                                                                                                                                                                                                                                               | SQL-IDN-04             |
| T8  | Unicode tricks: homoglyphs, NFD vs NFC, bidi overrides                                                                                                                                                                                       | NFC required (no silent normalisation), bidi and zero-width refused; byte-exact comparison with canonical names                                                                                                                                                                                                                                                                                                                                                            | SQL-IDN-02             |
| T9  | Value turned into text by quoting (`'${t}'`) or into a function call                                                                                                                                                                         | References inside quotes stay refused; a quoted identifier can't call a function; no identifier references in macros                                                                                                                                                                                                                                                                                                                                                       | SQL-IDN-03             |
| T10 | Catalog enumeration by someone without query access, or beyond what the author meant                                                                                                                                                         | Routes always check query permission with the caller's token through the authorization API (fail closed), on every Grafana version; G1 is defence in depth only; 404 outside `browse`; `browse` is an explicit, reviewed metadata grant never implied by allow-lists                                                                                                                                                                                                       | SQL-IDN-06, SQL-IDN-07 |
| T11 | Unchecked run when the catalog is down                                                                                                                                                                                                       | `catalog_unavailable` refuses; `allow` params need no snapshot (their tables still get the per-query eligibility check)                                                                                                                                                                                                                                                                                                                                                    | SQL-IDN-05             |
| T12 | Catalog reads as a DoS lever: random values, refresh storms, arbitrary `sql/columns` tables, huge catalogs                                                                                                                                   | One forced refresh per key and visibility context per 15 s with a negative cache; a **per-destination** budget of at most 20 snapshot reads in any rolling 60 s window with at most 4 waiters, outside the instance; `sql/columns` only for snapshot or allow-listed tables; one catalog read per instance at a time; per-schema `LIMIT`; 10 s deadline; separate table and column LRUs per instance, each at most 64 entries and 4 MiB; governor slot once RFC 0011 lands | SQL-IDN-05, SQL-IDN-07 |
| T13 | A 64-table cross join through a multi-value table param                                                                                                                                                                                      | `multi` refused on tables                                                                                                                                                                                                                                                                                                                                                                                                                                                  | SQL-IDN-01             |
| T14 | A draft with a wider scope                                                                                                                                                                                                                   | Only registry editors run drafts (SEC-FR-09); drafts are not a scope boundary, since editors can already run any template                                                                                                                                                                                                                                                                                                                                                  | SQL-IDN-06             |
| T15 | A publish silently widens what every dashboard can read                                                                                                                                                                                      | `Compare` lists added names and schemas as security-relevant in the publish review                                                                                                                                                                                                                                                                                                                                                                                         | SQL-IDN-10             |
| T16 | Identifier smuggled through `config.*` or `__*` params                                                                                                                                                                                       | Connection fields can't be identifiers; SEC-FR-11 refuses reserved keys; only declared params qualify                                                                                                                                                                                                                                                                                                                                                                      | SQL-IDN-01, SQL-IDN-03 |
| T17 | Names or values leak through logs, metrics, errors or `executedQueryString` shown to other viewers                                                                                                                                           | Errors name the rule and quote at most 64 bytes, **redacted before cutting** (the existing `redactThenCut` order, so a secret crossing the cut can't leave a prefix); compiled SQL redacted before it becomes metadata; browser omits secret-bearing names; metrics labelled by manifest and reason only (OBS-NFR-01); no names in logs                                                                                                                                    | SQL-IDN-09             |

Residual risks: on PostgreSQL the lock-then-check sequence pins the **named relation** against
`DROP`, rename and `SET SCHEMA` (all `ACCESS EXCLUSIVE`) (§6.4 step 5). It does **not** pin the
partition or inheritance tree: `ATTACH PARTITION` and `INHERIT` take only `SHARE UPDATE EXCLUSIVE` on
the parent, compatible with `ACCESS SHARE` (revision 7, reproduced by Copilot on PostgreSQL 16). That's
why table references compile to `ONLY` and partitioned tables are ineligible until gate G4, rather than
relying on the lock for descendants. Nor does it pin the **schema name**: `ALTER SCHEMA … RENAME` takes
no lock that conflicts with it, so a schema owner can swap schemas between the check and the statement
(revision 9, reproduced by Copilot on PostgreSQL 16). That's why table identifiers wait for gate G3 on
every driver (D16); column identifiers don't resolve schemas and aren't affected. Save & test still warns when `PUBLIC` or the connection's
user can `CREATE` in a scoped schema (PostgreSQL `has_schema_privilege`), as defence in depth. A catalog scope trusts the database's own privileges for which objects inside an
allowed schema are visible, so admins who share a database user across teams should keep a read-only
user per connection (SQL-NFR-01) or use `allow` scopes. A **view** in an allowed schema can itself read
a foreign or remote table; the eligibility filter sees only the view, so authors who allow schemas
containing such views accept what those views read (stated in the README).

## 8. UX

- Identifier fields look like the existing select fields (`InlineField` + `Combobox`), with the label,
  description and a `Table` or `Column` placeholder; multi-value columns use `MultiCombobox`.
- Empty catalog: "No tables in events, billing that this connection's database user can read".
- Out-of-scope or invalid value: "This table isn't one of the tables this query allows: \<value, at most
  64 bytes, redacted\>"; a list on a single param: "Table takes one value; the variable has several".
- Catalog too large: the manifest editor's Test tab says the schema has more than 5 000 tables (or the table more than 2 000 columns) and suggests an `allow` list.
- Light and dark themes at 1280 px (UI-NFR-02); keyboard reachable; no new custom components.

## 9. Observability, testing and docs

**Observability:** `entire_sql_identifier_refused_total{manifest, reason}` (reasons `identifier_type`,
`identifier_invalid`, `identifier_out_of_scope`, `catalog_unavailable`, `catalog_too_large`,
`catalog_refresh_throttled`, `catalog_budget_exhausted`, `identifier_position`); `entire_sql_catalog_reads_total{manifest, result}` and a duration
histogram; `entire_sql_catalog_names_dropped_total{manifest}`; a `catalog_read` span event. No names,
schemas or values as labels or log fields (OBS-NFR-01).

**Testing:**

- Go table tests and shared Go/TS fixtures (pinned Unicode data) for the manifest rules (§6.1) and the
  name rule (§6.2): NFD input, bidi controls, zero-width joiner, per-driver length limits (64-byte
  PostgreSQL name refused), every refused character, case-variant system schemas (`SYS`, `Pg_Catalog`,
  `INFORMATION_SCHEMA`), `pg_temp_3`, three-part names, `multi` tables, optional identifiers.
- Compile fixtures per dialect: qualified tables, single and multi columns, reserved-word names.
- Fuzz target `FuzzIdentifier`: any value the name rule accepts compiles to SQL whose re-lex yields
  exactly the expected quoted identifiers (SEC-NFR-05).
- **Real-database round trip** on the four CI databases (SQL-NFR-05): the fuzz corpus's accepted names
  are created as tables and columns and read back through the compiler, and compared with the
  database's own quoting (`quote_ident`, `QUOTENAME`, `SELECT 1 AS <ident>`); pinned-session tests
  start MySQL with `ANSI_QUOTES,NO_BACKSLASH_ESCAPES` and PostgreSQL with
  `standard_conforming_strings=off` and assert the session settings are reapplied.
- Revision 4: on SQL Server, `events.##shared` is refused at publish and run time and a real `##shared`
  table isn't reachable; on an accent-insensitive SQL Server database, `sýs.objects` is refused by the
  resolved-schema check; MariaDB `SPIDER` and `S3` tables are neither listed nor accepted.
- Revision 5: a PostgreSQL parent table with a foreign-table partition (and one nested two levels down)
  is neither listed nor accepted, and querying it reaches no foreign server.
- Revision 7: a second session attaches a foreign partition (or `INHERIT`s a foreign child) between
  `tableInfo` and the statement; the query reads no foreign server, and a partitioned parent is refused
  outright.
- Revision 17: two connections to one destination with different database users, where the
  less-privileged one misses a table the other can see, don't suppress the other's refresh; a stored
  MySQL manifest with `"…"` and one with a backslash in a `'…'` literal are each refused at run time
  under both a default and an `ANSI_QUOTES,NO_BACKSLASH_ESCAPES` session; the PostgreSQL equivalent
  (`postgres_backslash_literal`) under `standard_conforming_strings` on and off.
- Lexer tests: MySQL `"a\"${x}"` refused as a reference inside a string; ClickHouse backtick identifiers
  with backslashes.
- Runtime tests: out-of-scope value refused with zero statements executed (counting `CatalogReader`
  fake and test driver); catalog down → `catalog_unavailable`; a new table accepted after one refresh;
  1 000 distinct random values cause at most one read per 15 s (fake clock); a system-schema value from
  a hand-edited stored manifest refused; foreign and remote-engine tables absent from snapshots.
- `-race` tests for single-flight, the refresh throttle and the semaphore; a pool-saturation test (10
  busy panel queries) shows catalog-scoped hits still served from the grace window.
- Resource route tests: 404 outside `browse` and for unknown tables, draft refused for non-editors, size
  cap error, G1 per resource path.
- Jest/RTL: `ParamField` static and async options and variables; `applyTemplateVariables` with an
  identifier param; validators. e2e (`@grafana/plugin-e2e`): pick a table, run, switch it through a
  dashboard variable.

**Docs:** README manifest reference (`identifier`, `browse`, eligible tables, the view residual risk),
`docs/requirements/sql-connector.md` query-template section, sample manifests (each driver's sample
gets a table picker over its sample schema).

## 10. Alternatives

1. **Free-text SQL** like Grafana's SQL datasources: rejected, removes SQL-FR-03 and the manifest's
   role as the reviewed contract.
2. **Quoting without a scope:** rejected (T4, T7): any readable table, including catalogs.
3. **`select` params mapped to fixed SQL fragments:** safe for small lists, but each fragment is SQL
   text the compiler can't check, and it can't follow the live catalog. `allow` covers the same need
   with checked names.
4. **Validate against the catalog only, no `browse` list:** rejected; the author must state what a
   connection may reveal, and a DB user with wide grants would expose everything.
5. **Escaping instead of refusing quote characters:** rejected; escaping is only as good as the
   lexer agreement (T2), and refusing costs only exotic names.
6. **`github.com/grafana/sqlds` table/column resources** (SQL-NFR-04): unscoped; reusing its shape is
   fine, its behaviour is not.

## 11. Pros and cons

| Pros                                                                                    | Cons                                                                                                                       |
| --------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| Table and column pickers without free-text SQL                                          | Catalog scopes add a cached read before the first query per schema                                                         |
| One checked mechanism for every driver; fuzzed and round-tripped on real databases      | Names with quotes, dots, commas or backslashes can't be used                                                               |
| Fixes the existing MySQL/ClickHouse lexer gaps and pins session settings                | Pinning `sql_mode` changes session behaviour for MySQL servers that relied on `ANSI_QUOTES` (templates must use backticks) |
| Schema browser scoped by the manifest, eligibility filters and the DB user's privileges | Large catalogs must use `allow` lists; materialized views on PostgreSQL aren't listed                                      |
| Alerts and panels behave the same (server-side check)                                   | Two more manifest concepts (`identifier`, `browse`) to document and validate                                               |

## 12. Rollout

| Phase | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         | Requirements                                                                                                                                                                                                                                                |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | **Gate G1** (every datasource resource path refused by Grafana without `datasources:query`, 13.2 and latest; evidence in the epic), **G2** (`Combobox` and `MultiCombobox` async options in `@grafana/ui` 13.2.4) **G4** (a read-only way to pin a PostgreSQL partitioned table's partition set through the statement; until shown, partitioned tables are ineligible) and **G3** (per driver, a read-only mechanism that pins **both name resolution and relation identity** from the eligibility check through the statement's execution without reading the table's data, shown by two-session tests: drop-and-replace, rename, `SET SCHEMA`, schema rename and swap, attach; until shown, no table identifiers, catalog scopes or browser on that driver) | —                                                                                                                                                                                                                                                           |
| 1     | Session pinning and lexer fixes (independent of identifiers, ships first); `allow` scopes: manifest rules (Go and TS), name rule, quoting, compiler, run-time check, `Compare`, metrics, fuzz target, real-database round trip, `ParamField` static options, docs                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | SQL-IDN-01…03, SQL-IDN-04 (allow membership, shape, name rule), SQL-IDN-08 (static options), SQL-IDN-09 (refusal metric), SQL-IDN-10, SQL-IDN-11, SQL-IDN-13; **column identifiers only**: table identifiers need the eligibility check and ship in phase 2 |
| 2     | **Only after gate G3** (all drivers): table identifiers with the pinned eligibility check, catalog scopes and the schema browser: `Catalog` reader, statements and eligibility filters, cache, throttle, routes, editor async options, integration tests, table-picker samples                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | SQL-IDN-04 (catalog scopes, freshness, throttle, pinned eligibility), SQL-IDN-05…07, SQL-IDN-08 (async options), SQL-IDN-09 (catalog metrics), SQL-IDN-12 (table pickers), SQL-IDN-14                                                                       |
| 3     | Optional, separate decision: identifier references in macro column arguments                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  | —                                                                                                                                                                                                                                                           |

No feature toggle (pre-release plugin, as RFC 0008 (#74) §12 decides). **Rolling upgrades:** a replica running an
older build refuses a stored manifest with `type: "identifier"` (unknown type), so during a mixed-version
rollout those replicas fail its queries closed; accepted for a pre-release plugin and stated in the
release note. Phase 2 ships only with the unconditional caller-token authorization check of §6.6 in
place; G1 never replaces it (revision 16).

**Gated features fail closed until G3** (revision 16): until gate G3 passes **for a driver**, the
validators refuse, for manifests of that driver, `kind: "table"`, catalog scopes and `browse`
(`identifier_gated`, one shared message naming G3), and the runtime refuses a stored manifest that has
them, so a manifest published by a newer build never runs on a replica that lacks the gated code. G3 is
evaluated and enabled per driver; a stored-manifest regression covers each driver.

**Definition of done:** every SQL-IDN acceptance criterion passes in CI on the four databases; the fuzz
target and the round-trip test run in CI; `mise run security` clean; README and samples updated;
security-architect sign-off in the epic.

## 13. Dependencies

- SEC-FR-11 (#81, on `mvp`): reserved param keys refused; relied on by T16.
- SEC-FR-09: draft access rule reused by the routes.
- RFC 0011 (#80): catalog reads take a governor slot once it lands, after the per-instance semaphore;
  not blocking.
- RFC 0004 (#69): its authorization-API helper performs the routes' unconditional caller-token check;
  if it hasn't landed, phase 2 builds the same check for these routes (fail closed). G1 is only defence
  in depth.
- RFC 0003 (#66): variable queries may list identifier params' options later; no change needed here.

## 14. Decisions on open questions

Decided in this draft, stricter option on security (the owner may revisit):

- **D1** Out-of-scope or unknown values are refused, never dropped or replaced by the default.
- **D2** Catalog unavailable → refuse (`catalog_unavailable`), no unchecked run.
- **D3** NFC is required, not applied: non-NFC values are refused.
- **D4** Oversized catalogs are refused for catalog scopes, not truncated.
- **D5** The browser returns 404, not 403, outside `browse`, for system schemas and unknown tables.
- **D6** No identifier references in macro arguments in phase 1.
- **D7** Connection fields can't be identifiers (non-goal §4).
- **D8** Identifier params must be required or have a default.
- **D9** No `multi` for tables (cross joins).
- **D10** Quote, bracket, backslash and comma characters are refused in names rather than escaped.
- **D11** Tables are always emitted schema-qualified.
- **D12** Remote, foreign and external tables are never eligible, in either scope, checked per query.
- **D13** Columns are single-part, and identifier positions are enforced by the compiler.
- **D14** `browse` is an explicit metadata grant, never implied by an allow-list.
- **D15** Snapshot reads share a per-destination budget (at most 20 in any rolling 60 s, 4 waiters), kept outside the instance.
- **D16** Table identifiers, catalog scopes and the browser only where gate G3 shows the eligibility
  check pinned to the object read, name resolution included; on no driver yet (revision 9).
- **D17** Identifier references only in a single `SELECT`/`WITH` statement; any DML, DDL, `OUTPUT`,
  `RETURNING`, `EXEC` or `;` refuses them; positions are recognised positively, ambiguity is refused.
- **D18** Column catalog scopes need the table's schema in `browse`.
- **D19** PostgreSQL table identifiers compile to `ONLY "s"."t"`; partitioned tables are ineligible
  until gate G4 shows a way to pin partition membership from a read-only transaction; `TABLE` and
  `LATERAL` in a template refuse identifier references.

## 15. Review log

| #   | Reviewer                                                                                                                                                         | Finding                                                                                                                                                                                                                                                              | Resolution                                                                                                                                                                                                                                                                                                                                                            |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (high)                                                                                                                                        | Quoting relies on the compiler lexing SQL as the database does; MySQL `"…"`, `ANSI_QUOTES`, `NO_BACKSLASH_ESCAPES`, `standard_conforming_strings`, `QUOTED_IDENTIFIER` and ClickHouse backslashes aren't pinned or lexed; the self-lexing fuzz target can't see it   | Name rule refuses quote, bracket and backslash characters (D10); session settings pinned and lexer fixed (§6.2, SQL-IDN-13); real-database round trip (§9)                                                                                                                                                                                                            |
| 2   | security-architect (high), system-design (high)                                                                                                                  | Unqualified names resolve through `search_path` (`pg_catalog` first) or SQL Server's `dbo` fallback, so the checked object and the read object can differ                                                                                                            | Tables always emitted schema-qualified with canonical names; NULL default schema fails closed (§6.1, §6.4, D11)                                                                                                                                                                                                                                                       |
| 3   | security-architect (medium)                                                                                                                                      | System-schema refusal was byte-exact; databases compare case-insensitively; `pg_temp_N`; SQL Server three-part names cross databases                                                                                                                                 | Case-folded per-dialect deny lists with `pg_` prefix; canonical names emitted; at most two parts (§2, §6.1, T4, T5)                                                                                                                                                                                                                                                   |
| 4   | security-architect (medium), system-design (high)                                                                                                                | Random values force a catalog read each (single-flight merges only concurrent calls)                                                                                                                                                                                 | One forced refresh per key per 15 s, negative cache, `catalog_refresh_throttled` (§6.4)                                                                                                                                                                                                                                                                               |
| 5   | security-architect (medium)                                                                                                                                      | `sql/columns` with arbitrary tables; `multi` tables cross-join; `LIMIT` covered all schemas together; 512 KiB vs 5 000 names                                                                                                                                         | `sql/columns` only for snapshot tables; no `multi` tables (D9); one schema per statement; oversize is an error; 4 MiB cache budget (§6.5, §6.6)                                                                                                                                                                                                                       |
| 6   | security-architect (medium)                                                                                                                                      | Foreign, external and remote-engine tables make the database dial out, bypassing the host policy                                                                                                                                                                     | Eligibility filters per driver (§6.5, D12, SQL-IDN-14); views over them stated as residual risk (§7)                                                                                                                                                                                                                                                                  |
| 7   | security-architect (low)                                                                                                                                         | G1 must cover every resource path; T9 implied drafts are bounded by `browse`                                                                                                                                                                                         | G1 lists the uid, legacy id and `/apis` paths with a negative test each; drafts are not a scope boundary (§6.4, §6.6, T14)                                                                                                                                                                                                                                            |
| 8   | security-architect (low), system-design (high)                                                                                                                   | Commas break identifiers through CSV-formatted variables; a multi-value variable on a single param gave a misleading error                                                                                                                                           | `,` refused (§6.2); a list on a single param is `identifier_type` (§6.4, §6.7); Jest test for `applyTemplateVariables`                                                                                                                                                                                                                                                |
| 9   | security-architect (low), system-design (medium)                                                                                                                 | 128-byte limit doesn't match databases (PostgreSQL truncates at 63 bytes)                                                                                                                                                                                            | Per-driver limits (§6.2)                                                                                                                                                                                                                                                                                                                                              |
| 10  | security-architect (nit), system-design (low)                                                                                                                    | "No new dependency" isn't true (`golang.org/x/text` becomes direct); browser NFC can differ                                                                                                                                                                          | Stated (§3.2); backend decides; pinned fixtures (§6.2, §9)                                                                                                                                                                                                                                                                                                            |
| 11  | security-architect (nit), system-design (low)                                                                                                                    | Error text quoting the value conflicted with "no names in errors"                                                                                                                                                                                                    | At most 64 bytes through `redact` everywhere (§8, T17)                                                                                                                                                                                                                                                                                                                |
| 12  | system-design (high)                                                                                                                                             | `DB.Query` truncates at the connection's `rowLimit` and uses its timeout, so `catalog_too_large` can't be detected                                                                                                                                                   | `DB.Catalog(ctx, stmt, maxRows)` with its own cap and 10 s deadline; `CatalogReader` interface (§6.5)                                                                                                                                                                                                                                                                 |
| 13  | system-design (medium)                                                                                                                                           | Catalog refreshes compete with panels for the 10-connection pool and could fail panels with `catalog_unavailable`                                                                                                                                                    | 5-minute hit grace with background refresh; misses alone fail closed; one catalog read per instance (§6.4, §6.5)                                                                                                                                                                                                                                                      |
| 14  | system-design (medium)                                                                                                                                           | Column → table dependency underspecified (multi, order, schema, variables, which part is the schema)                                                                                                                                                                 | Table param must be single, required, same query; tables checked first; `allow` or catalog tables both work; editor interpolates `$table`; two-part column is `table.column` (§6.1, §6.4, §6.6)                                                                                                                                                                       |
| 15  | system-design (medium)                                                                                                                                           | `Compare` has no security-relevant category; `compareQuery` compares only `Type`                                                                                                                                                                                     | Optional `SecurityRelevant []string` in `ChangeSummary` (older audit records read as empty), TS mirror, publish dialog; `compareQuery` extended (§6.8)                                                                                                                                                                                                                |
| 16  | system-design (medium)                                                                                                                                           | Older replicas refuse `type: "identifier"` during a rolling upgrade                                                                                                                                                                                                  | Stated and accepted for the pre-release plugin, fails closed (§12)                                                                                                                                                                                                                                                                                                    |
| 17  | system-design (low)                                                                                                                                              | Cache keyed by revision splits entries and re-reads on every publish                                                                                                                                                                                                 | Keyed by `(driver, schema[, table])`; replica disagreement for one TTL stated (§6.5)                                                                                                                                                                                                                                                                                  |
| 18  | system-design (low, UX)                                                                                                                                          | `createCustomValue` is boolean; G2 must cover `MultiCombobox`; `required: false` meaningless with D8                                                                                                                                                                 | Variables appended to options, `createCustomValue={false}`; G2 covers both; identifiers must be required or defaulted (§6.1, §6.7, §12)                                                                                                                                                                                                                               |
| 19  | system-design (low)                                                                                                                                              | PostgreSQL `information_schema.tables` omits materialized views                                                                                                                                                                                                      | Non-goal, documented (§4)                                                                                                                                                                                                                                                                                                                                             |
| 20  | system-design (low, testing)                                                                                                                                     | Self-lexing fuzz misses shared misunderstandings; no race, throttle or saturation tests                                                                                                                                                                              | Real-database round trip, `-race`, fake-clock throttle and pool-saturation tests (§9)                                                                                                                                                                                                                                                                                 |
| 21  | rfc-consistency-reviewer                                                                                                                                         | Phase mapping (SQL-IDN-04, 09, 12), NULL-default-schema wording, throttled reason label, SQL Server `TOP`, `Limits.RowLimit`, `identifier_kind` naming, Related row, T12 governor tense, RFC 0008 link, Test tab count, `securityRelevant` naming, lexer test string | All fixed in revision 2 (§6.1, §6.4, §6.5, §6.8, §8, §12, T12, SQL-IDN-05, SQL-IDN-13)                                                                                                                                                                                                                                                                                |
| 22  | Copilot ([PR comment](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7906323700), high, security)                                        | Kind isn't enforced at the use site: a column `finance.payroll` in `FROM ${col}` reads a table; a quoted name followed by `(` calls a function                                                                                                                       | Compiler position rule at publish and run time (`identifier_position`); columns single-part; fixtures incl. quoted function names (§6.1, §6.3, T5a, D13)                                                                                                                                                                                                              |
| 23  | Copilot (high, security)                                                                                                                                         | Static table allow-lists skip eligibility, so an allowed foreign or remote table runs; phase 1 shipped it                                                                                                                                                            | Per-query `tableInfo` eligibility check for both scopes; table identifiers move to phase 2 with it (§6.4 step 5, §12, D12)                                                                                                                                                                                                                                            |
| 24  | Copilot (medium, security)                                                                                                                                       | MariaDB `FEDERATEDX` and `SPIDER` not excluded                                                                                                                                                                                                                       | Local-engine allow-list for MySQL/MariaDB (§6.5)                                                                                                                                                                                                                                                                                                                      |
| 25  | Copilot (medium, security)                                                                                                                                       | Drop-and-replace with a remote table under a cached name runs for up to 5 min                                                                                                                                                                                        | Eligibility re-checked per query on the same connection and transaction, independent of the cache; remaining two-statement window stated with a Save & test `CREATE` warning (§6.4, §7)                                                                                                                                                                               |
| 26  | Copilot (medium, security)                                                                                                                                       | `browse` was mandatory even for allow-lists and discloses more than the query scopes                                                                                                                                                                                 | `browse` optional and an explicit, reviewed metadata grant, never implied by allow-lists; disclosure tests (§6.1, §6.6, D14)                                                                                                                                                                                                                                          |
| 27  | Copilot (medium, security)                                                                                                                                       | Per-key throttle doesn't bound aggregate catalog work across 5 000 valid keys                                                                                                                                                                                        | Per-instance budget (20 snapshot reads a minute, burst 5, 4 waiters, deadline covers admission); `catalog_budget_exhausted`; sequential distinct-table test (§6.5, D15)                                                                                                                                                                                               |
| 28  | Codex (P1, [4998669264](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998669264), security)                                             | MySQL/MariaDB deny-list admits `SPIDER` and `S3`                                                                                                                                                                                                                     | Already fixed in e1f4f25 (row 24): positive local-engine allow-list; `S3` and `SPIDER` named in the eligibility tests                                                                                                                                                                                                                                                 |
| 29  | Codex (P1, [4998669253](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998669253), security)                                             | Allow-scoped tables skip eligibility                                                                                                                                                                                                                                 | Already fixed in e1f4f25 (row 23): per-query eligibility check for both scopes                                                                                                                                                                                                                                                                                        |
| 30  | Codex (P2, [4998669279](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998669279), security)                                             | SQL Server `#`/`##` temporary tables ignore the schema qualifier                                                                                                                                                                                                     | Parts starting with `#` or `@` refused on SQL Server; real-database test that `events.##shared` can't escape (§6.2, §9)                                                                                                                                                                                                                                               |
| 31  | Codex (P2, [4998669274](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998669274), security)                                             | Accent- or width-insensitive SQL Server collations make `sýs` resolve to `sys` past the case-folded deny list                                                                                                                                                        | `tableInfo` resolves the object through the database and checks the **resolved** schema and `is_ms_shipped`; accent-insensitive integration test (§6.4 step 5, §9)                                                                                                                                                                                                    |
| 32  | Codex (P1, [4998710717](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998710717), security)                                             | `FROM a JOIN b ON true, ${col} p` leaves the last clause at `ON`, so a column reference takes a table position                                                                                                                                                       | A `FROM` region flag kept through `JOIN`/`ON`/commas; column references refused anywhere in it; fixtures added (§6.3)                                                                                                                                                                                                                                                 |
| 33  | Codex (P1, [4998710728](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998710728), security)                                             | A local PostgreSQL parent with a foreign partition or inheritance child still contacts the foreign server                                                                                                                                                            | Parents with a foreign descendant at any depth are ineligible in the snapshot and the per-query check; integration test (§6.5, §9)                                                                                                                                                                                                                                    |
| 34  | Copilot ([re-review](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7906438488), high, security)                                         | `DELETE ${col} OUTPUT DELETED.x` on SQL Server treats a column as a table target                                                                                                                                                                                     | Identifier references only in a single `SELECT`/`WITH` statement; DML, DDL, `OUTPUT`, `RETURNING`, `EXEC`, `;` refuse them; positive position recognition; SQL Server negative test (§6.3, D17)                                                                                                                                                                       |
| 35  | Copilot (medium, security)                                                                                                                                       | Check and query as separate statements don't pin the object                                                                                                                                                                                                          | PostgreSQL: `ACCESS SHARE` lock before the check, held through the statement; other drivers: table identifiers deferred to gate G3; ClickHouse no-transaction wording fixed (§6.4 step 5, §7, D16)                                                                                                                                                                    |
| 36  | Copilot (medium, security)                                                                                                                                       | Parenthesised table factors (`FROM (${col})`) could be read as an expression depth                                                                                                                                                                                   | A `(` inside `FROM` opens an `other` context that refuses every reference; MySQL negative test (§6.3)                                                                                                                                                                                                                                                                 |
| 37  | Copilot (functional)                                                                                                                                             | Column catalog scope on an allow-scoped table without `browse` can't load options (404)                                                                                                                                                                              | Column catalog scopes require the table's schema in `browse` (§6.1, D18)                                                                                                                                                                                                                                                                                              |
| 38  | Codex (P1, [4998747464](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998747464), security)                                             | `SELECT EXISTS (TABLE ${col})` reads a table from an expression context                                                                                                                                                                                              | `TABLE` (and `LATERAL`) in a template refuse every identifier reference; fixture added (§6.3, D19)                                                                                                                                                                                                                                                                    |
| 39  | Codex (P1, [4998747459](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998747459), security)                                             | `ATTACH PARTITION` takes `SHARE UPDATE EXCLUSIVE`, compatible with `ACCESS SHARE`, so a foreign partition can be attached between check and query                                                                                                                    | PostgreSQL table identifiers compile to `ONLY "s"."t"` (no descendants scanned); partitioned tables ineligible until gate G4; two-session attach regression test (§6.4 step 5, §9, D19)                                                                                                                                                                               |
| 40  | Copilot ([re-review of e49ef23](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7906552102), high, security, reproduced on PostgreSQL 16) | `ACCESS SHARE` doesn't block `ATTACH PARTITION`; §7 claimed every descendant change needs `ACCESS EXCLUSIVE`                                                                                                                                                         | Same as row 39 (8acf23b: `ONLY`, partitioned tables ineligible until G4, two-session test); §7 corrected to say the lock pins only the named relation (revision 8)                                                                                                                                                                                                    |
| 41  | Copilot ([re-review of 3a62175](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7906669287), high, security, reproduced on PostgreSQL 16) | The relation lock doesn't pin the schema name: renaming the checked schema away and another into its place makes the SELECT read an unchecked table                                                                                                                  | No read-only pinning of name resolution is known on any driver, so table identifiers, catalog scopes and the browser wait for gate G3 on all drivers (now defined as pinning name resolution and relation identity, with the two-session schema-swap test); phase 1 is column identifiers with `allow` scopes, the position rule and lexer pinning (§4, §7, §12, D16) |
| 42  | Copilot (design)                                                                                                                                                 | Snapshots admit partitioned tables that the check refuses                                                                                                                                                                                                            | Snapshot filter excludes relkind `p` too (§6.5, SQL-IDN-14)                                                                                                                                                                                                                                                                                                           |
| 43  | Copilot (design)                                                                                                                                                 | Table options lose the schema with several catalog schemas                                                                                                                                                                                                           | `sql/tables` returns `schema` and the canonical `value`; the editor merges per-schema results with schema-qualified values and labels; editor test with equal names in two schemas (§6.6, §6.7, SQL-IDN-08)                                                                                                                                                           |
| 44  | Copilot (design)                                                                                                                                                 | Table-picker samples for every driver contradict G3                                                                                                                                                                                                                  | Phase 1 samples use column pickers; table-picker samples move with phase 2 after G3 (§12, SQL-IDN-12)                                                                                                                                                                                                                                                                 |
| 45  | Copilot (P1, security, [4998808184](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808184))                                           | Pinning `sql_mode` silently changes `"total"` from a column to a string                                                                                                                                                                                              | MySQL templates may not contain `"…"` (`mysql_double_quote`): refused at publish and at run time for stored manifests; never wrong data (§6.2)                                                                                                                                                                                                                        |
| 46  | Copilot (P1, security, [4998808319](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808319))                                           | `executedQueryString` could expose a secret inside a name                                                                                                                                                                                                            | Whole compiled SQL redacted before it becomes metadata (§6.3, T17)                                                                                                                                                                                                                                                                                                    |
| 47  | Copilot (P1, [4998808082](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808082))                                                     | PostgreSQL row was startup-only; PostgreSQL and SQL Server have no `prepareSession` hook                                                                                                                                                                             | New same-connection `prepareSession` hooks for PostgreSQL and SQL Server, before every statement; startup parameter kept too (§6.2)                                                                                                                                                                                                                                   |
| 48  | Copilot (P1, security, [4998808128](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808128))                                           | Composite modes (`ANSI`, MariaDB `ORACLE`…) re-enable `ANSI_QUOTES`                                                                                                                                                                                                  | Composites removed with their other flags kept; effective mode re-read and refused if unpinned; tests with `ANSI` and MariaDB modes (§6.2, SQL-IDN-13)                                                                                                                                                                                                                |
| 49  | Copilot (P1, security, [4998808258](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808258))                                           | `master.${table}`, adjacent quotes and `${col}()` qualify, merge or call the name                                                                                                                                                                                    | No-adjacency rule plus the position rule (revisions 3, 6) (§6.3)                                                                                                                                                                                                                                                                                                      |
| 50  | Copilot (P2, [4998808376](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808376))                                                     | `table.column` qualifier unchecked                                                                                                                                                                                                                                   | Obsolete since revision 3: columns are single-part                                                                                                                                                                                                                                                                                                                    |
| 51  | Copilot (P1, security, [4998808536](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808536))                                           | Parents with foreign descendants                                                                                                                                                                                                                                     | Fixed in revisions 5 and 7 (`ONLY`, relkind `p` ineligible)                                                                                                                                                                                                                                                                                                           |
| 52  | Copilot (P1, security, [4998808012](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808012))                                           | Accent-insensitive SQL Server aliases of `sys`                                                                                                                                                                                                                       | Fixed in revision 4 (database-resolved schema); tables now wait for G3                                                                                                                                                                                                                                                                                                |
| 53  | Copilot (P1, security, [4998808435](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808435))                                           | Drop-and-recreate during the cache grace                                                                                                                                                                                                                             | Fixed in revision 3 (per-query eligibility independent of the cache); tables now wait for G3                                                                                                                                                                                                                                                                          |
| 54  | Copilot (P1, security, [4998808492](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808492))                                           | `allow` tables skip eligibility                                                                                                                                                                                                                                      | Fixed in revision 3; tables now wait for G3                                                                                                                                                                                                                                                                                                                           |
| 55  | Copilot (P1, security, [4998808612](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808612))                                           | Catalog names containing a secret returned verbatim by the browser                                                                                                                                                                                                   | Omitted from routes and snapshots using the redactor's matcher and short-secret policy (§6.6)                                                                                                                                                                                                                                                                         |
| 56  | Copilot (P1, security, [4998808665](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808665))                                           | G1 passing on tested versions leaves future versions unchecked                                                                                                                                                                                                       | Routes always check the caller's permission with the authorization API, fail closed; G1 is defence in depth only (§6.6, SQL-IDN-06)                                                                                                                                                                                                                                   |
| 57  | Copilot (P1, security, [4998808572](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808572))                                           | MariaDB `SPIDER`/`S3`; `ENGINE NOT IN` drops views                                                                                                                                                                                                                   | Fixed in revision 3 (local-engine allow-list, views separately)                                                                                                                                                                                                                                                                                                       |
| 58  | Copilot (P1, security, [4998808768](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808768))                                           | Truncating before redacting can leave a secret prefix                                                                                                                                                                                                                | Redact, then cut (`redactThenCut`); test with a secret crossing the cut (§7 T17, SQL-IDN-09)                                                                                                                                                                                                                                                                          |
| 59  | Copilot (P2, [4998808940](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808940))                                                     | MySQL `--` needs whitespace after it                                                                                                                                                                                                                                 | Dialect comment rule and regression test (§6.2, SQL-IDN-13)                                                                                                                                                                                                                                                                                                           |
| 60  | Copilot (P2, security, [4998808887](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808887))                                           | Bidi and invisible characters outside the listed ranges                                                                                                                                                                                                              | Rule defined by Unicode categories `Cc`, `Cf`, `Zl`, `Zp`, `Co`, `Cn` with pinned tables (§6.2, SQL-IDN-02)                                                                                                                                                                                                                                                           |
| 61  | Copilot (P2, [4998809122](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998809122))                                                     | No column picker for allow-listed tables in schemas too large to snapshot                                                                                                                                                                                            | `sql/columns` admits allow-listed tables after a one-table eligibility lookup (§6.6, SQL-IDN-07)                                                                                                                                                                                                                                                                      |
| 62  | Copilot (P2, [4998809175](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998809175))                                                     | Names with `$` are interpolated by `applyTemplateVariables`                                                                                                                                                                                                          | `$`, `{`, `}` refused in names (§6.2)                                                                                                                                                                                                                                                                                                                                 |
| 63  | Copilot (P2, [4998808835](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808835))                                                     | `browse` forced for `allow` tables                                                                                                                                                                                                                                   | Fixed in revision 3 (`browse` optional, explicit grant)                                                                                                                                                                                                                                                                                                               |
| 64  | Copilot (P2, [4998808982](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998808982))                                                     | ClickHouse `# ` and `#!` comments                                                                                                                                                                                                                                    | Added to the ClickHouse lexer row and SQL-IDN-13 (§6.2)                                                                                                                                                                                                                                                                                                               |
| 65  | Copilot (P2, security, [4998809078](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998809078))                                           | Budget resets on settings save, multiplies across connections; column churn evicts table snapshots                                                                                                                                                                   | Admission state in a per-destination registry outside the instance; separate table and column LRUs; test with more than 64 tables (§6.5)                                                                                                                                                                                                                              |
| 66  | Copilot (P2, [4998809027](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998809027))                                                     | A CSV single value gets `identifier_invalid` instead of `identifier_type`                                                                                                                                                                                            | Comma-containing single values are `identifier_type`, checked before the name rule (§6.4)                                                                                                                                                                                                                                                                             |
| 67  | Copilot (P2, security, [4998809223](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998809223))                                           | `allow` → `catalog` isn't flagged                                                                                                                                                                                                                                    | Security-relevant; `catalog` → `allow` breaking; fixtures (§6.8, SQL-IDN-10)                                                                                                                                                                                                                                                                                          |
| 68  | Codex (P2, [4998850668](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4998850668))                                                       | `l.${cols}` expands to `l."a", "b"`, ambiguous in a join                                                                                                                                                                                                             | Qualified `multi` column references refused at publish and run time; two-column join fixture (§6.3)                                                                                                                                                                                                                                                                   |
| 69  | Copilot (P1, security, [4999059762](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059762))                                           | PostgreSQL field notation `t.calc` calls `calc(t)`                                                                                                                                                                                                                   | Column references may not be qualified at all; computed-field fixture against PostgreSQL (§6.3, D13)                                                                                                                                                                                                                                                                  |
| 70  | Copilot (consistency, [4999059668](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059668))                                            | `ON` listed as an expression context, contradicting row 32                                                                                                                                                                                                           | `ON`/`USING` stated as part of `from` (§6.3)                                                                                                                                                                                                                                                                                                                          |
| 71  | Copilot (P1, security, [4999059714](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059714))                                           | ClickHouse reads `x IN ${col}` as a table                                                                                                                                                                                                                            | Column references refused as the operand of `IN`/`NOT IN`/`GLOBAL IN`/`GLOBAL NOT IN`; ClickHouse fixture (§6.3)                                                                                                                                                                                                                                                      |
| 72  | Copilot (P1, security, [4999059588](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059588))                                           | SQL Server nests block comments; the compiler didn't                                                                                                                                                                                                                 | `nestedComments` on for SQL Server; database-backed fixture (§6.2, SQL-IDN-13)                                                                                                                                                                                                                                                                                        |
| 73  | Copilot (P1, security, [4999059629](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059629))                                           | MySQL executable comments `/*!…*/` hide `FROM`                                                                                                                                                                                                                       | Executable comments (and MariaDB `/*M!…*/`) refuse every identifier reference; MySQL fixture (§6.3, SQL-IDN-03)                                                                                                                                                                                                                                                       |
| 74  | Copilot (P1, security, [4999059934](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059934))                                           | SQL Server collation lets `ḋb_owner` match `db_owner` in browser statements                                                                                                                                                                                          | Returned schemas must equal a `browse` entry byte for byte and pass the deny list; `is_ms_shipped` dropped before caching (§6.5)                                                                                                                                                                                                                                      |
| 75  | Copilot (P2, [4999060055](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999060055))                                                     | MySQL macro columns still accept `"ts"`                                                                                                                                                                                                                              | Dialect-aware macro column check; MySQL `"…"` refused there too (§6.2, SQL-IDN-13)                                                                                                                                                                                                                                                                                    |
| 76  | Copilot (P2, security, [4999059516](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059516))                                           | Scope-mode changes in both directions                                                                                                                                                                                                                                | Any `allow` ↔ `catalog` change is security-relevant and breaking (§6.8, SQL-IDN-10)                                                                                                                                                                                                                                                                                   |
| 77  | Copilot (P1, security, [4999059892](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059892))                                           | Schema swap after the relation lock                                                                                                                                                                                                                                  | Already resolved in revision 9: table identifiers wait for gate G3 on every driver, with the two-session schema-swap test in SQL-IDN-04                                                                                                                                                                                                                               |
| 78  | Copilot (P2, security, [4999059987](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059987))                                           | A replaced table's columns listed from a cached table name                                                                                                                                                                                                           | Column statements join the eligibility filter on the current object (§6.5)                                                                                                                                                                                                                                                                                            |
| 79  | Copilot (P1, [4999059801](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059801))                                                     | `ONLY` silently drops inheritance children's rows                                                                                                                                                                                                                    | Tables with inheritance children are ineligible too (§6.4 step 5, §6.5, SQL-IDN-14)                                                                                                                                                                                                                                                                                   |
| 80  | Copilot (P2, security, [4999059849](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999059849))                                           | Lock and `to_regclass` could use different quoting than the statement                                                                                                                                                                                                | All three use the same `QuoteIdent` form; mixed-case fixture (§6.4 step 5)                                                                                                                                                                                                                                                                                            |
| 81  | Copilot (P2, [4999060179](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999060179))                                                     | Qualified multi-column references                                                                                                                                                                                                                                    | Already fixed in revision 11; now covered by the no-qualification rule                                                                                                                                                                                                                                                                                                |
| 82  | Copilot (P2, [4999060264](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999060264))                                                     | Partitioned parents in snapshots                                                                                                                                                                                                                                     | Already fixed in revision 9 (relkind `p` excluded); now also tables with children                                                                                                                                                                                                                                                                                     |
| 83  | Copilot (P2, [4999060117](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999060117))                                                     | Table follow set omits join prefixes and set operators                                                                                                                                                                                                               | Explicit follow set with aliases defined; positive fixtures (§6.3)                                                                                                                                                                                                                                                                                                    |
| 84  | Copilot (P2, [4999060302](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999060302))                                                     | Unqualified table values can't be resolved by the editor                                                                                                                                                                                                             | Table values are always `schema.table`; no default-schema resolution (§6.1, §6.4)                                                                                                                                                                                                                                                                                     |
| 85  | Copilot (P2, [4999060212](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999060212))                                                     | Bucket with burst allows 24 reads a minute                                                                                                                                                                                                                           | Rolling 60 s ceiling of 20 reads (§6.5, SQL-IDN-05)                                                                                                                                                                                                                                                                                                                   |
| 86  | Copilot ([PR comment](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7907348621), P2)                                                    | Per-destination negative cache ignores the database user's visibility                                                                                                                                                                                                | Negative cache and per-key throttle keyed by destination plus database user; budget stays per destination; two-connection test (§6.5)                                                                                                                                                                                                                                 |
| 87  | Copilot ([PR comment](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7907348621), P1)                                                    | Removing `NO_BACKSLASH_ESCAPES` changes `'a\\tb'` in existing templates                                                                                                                                                                                              | MySQL templates may not contain a backslash in a `'…'` literal (`mysql_backslash_literal`), refused at publish and run time; tests against both modes (§6.2, SQL-IDN-13)                                                                                                                                                                                              |
| 88  | Codex (P2, [4999113015](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999113015), security)                                             | `NEXT VALUE FOR ${col}` on SQL Server reads a sequence and consumes values outside the rolled-back transaction                                                                                                                                                       | Column references are now accepted only in an allow-list of neighbour pairs (select item, grouping/ordering item, comparison operand); everything else is refused, `NEXT VALUE FOR` included; fixtures (§6.3)                                                                                                                                                         |
| 89  | Codex (P2, [4999134184](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999134184))                                                       | A `multi` reference as a comparison operand expands to invalid SQL                                                                                                                                                                                                   | `multi` references only as select or grouping/ordering items; two-column fixture (§6.3)                                                                                                                                                                                                                                                                               |
| 90  | Copilot (P1, security, [4999279523](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279523))                                           | `t.${col}` can call a row-type function on PostgreSQL                                                                                                                                                                                                                | Already fixed in revision 12: column references are never qualified                                                                                                                                                                                                                                                                                                   |
| 91  | Copilot (consistency, security, [4999279918](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279918))                                  | Rollout still let G1 replace the authorization-API check                                                                                                                                                                                                             | Rollout, T10 and the RFC 0004 dependency say the caller-token check is unconditional; G1 is defence in depth (§12, §13, T10)                                                                                                                                                                                                                                          |
| 92  | Copilot (P1, security, [4999279573](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279573))                                           | `U&${col} UESCAPE '!'` re-reads the quoted name                                                                                                                                                                                                                      | References after `U&` refused (also outside the revision 14 neighbour allow-list); compiler and PostgreSQL fixtures (§6.2)                                                                                                                                                                                                                                            |
| 93  | Copilot (P2, [4999279710](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279710))                                                     | MySQL identifiers can't hold supplementary characters                                                                                                                                                                                                                | MySQL names restricted to the BMP; shared fixtures (§6.2, SQL-IDN-02)                                                                                                                                                                                                                                                                                                 |
| 94  | Copilot (P1, security, [4999279421](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279421))                                           | ClickHouse nests block comments too                                                                                                                                                                                                                                  | Nested comments lexed for ClickHouse as for SQL Server; database fixtures (§6.2, SQL-IDN-13)                                                                                                                                                                                                                                                                          |
| 95  | Copilot (P2, security, [4999279665](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279665))                                           | Snapshot path for columns didn't re-check eligibility                                                                                                                                                                                                                | Column statements on both paths join the eligibility filter on the current object (§6.5)                                                                                                                                                                                                                                                                              |
| 96  | Copilot (P1, security, [4999279619](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279619))                                           | Database type strings can carry a secret                                                                                                                                                                                                                             | Type strings redacted, then cut to 64 bytes; route regression (§6.6)                                                                                                                                                                                                                                                                                                  |
| 97  | Copilot (P2, [4999279746](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279746))                                                     | ClickHouse binder and `?` in quoted names                                                                                                                                                                                                                            | Verified against clickhouse-go 2.53 (`bind.go:338` leaves quoted identifiers alone); `?` refused in ClickHouse names anyway (§6.2)                                                                                                                                                                                                                                    |
| 98  | Copilot (P1, security, [4999279485](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279485))                                           | ClickHouse heredocs not lexed                                                                                                                                                                                                                                        | Heredocs lexed; references inside refused. clickhouse-go 2.53 skips heredocs when binding (`bind.go:330`), so today such a placeholder misbinds rather than escapes (§6.2, SQL-IDN-13)                                                                                                                                                                                |
| 99  | Copilot (P2, [4999279793](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279793))                                                     | Pinning PostgreSQL `standard_conforming_strings` changes backslash literals too                                                                                                                                                                                      | PostgreSQL templates may not contain a backslash in a plain `'…'` literal (`postgres_backslash_literal`); MySQL already in revision 13 (§6.2, SQL-IDN-13)                                                                                                                                                                                                             |
| 100 | Copilot (consistency, security, [4999279879](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279879))                                  | No fail-closed refusal of G3-gated features in phase 1                                                                                                                                                                                                               | `identifier_gated` at publish and run time until G3 passes per driver; stored-manifest regression (§12)                                                                                                                                                                                                                                                               |
| 101 | Copilot (consistency, [4999279837](https://github.com/yesoreyeram/grafana-entire-app/pull/82#discussion_r4999279837))                                            | Per-instance budget text in T12, D15 and SQL-IDN-05 contradicted the per-destination registry                                                                                                                                                                        | All say per destination; cache sizes are per cache (§6.5, T12, D15, SQL-IDN-05)                                                                                                                                                                                                                                                                                       |
| 102 | Copilot ([PR comment](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7907911377), P2)                                                    | Regression cases for rows 86–87 missing from §9 and the requirements                                                                                                                                                                                                 | Two-user negative-cache test and stored-manifest refusals under both session modes added (§9, SQL-IDN-05, SQL-IDN-13)                                                                                                                                                                                                                                                 |
| 103 | Copilot ([PR comment](https://github.com/yesoreyeram/grafana-entire-app/pull/82#issuecomment-7907911377), P2)                                                    | SQL-IDN-03 omitted the `multi` comparison restriction; SQL-IDN-05 kept default-schema handling                                                                                                                                                                       | SQL-IDN-03 adds the restriction and the two-column fixture; SQL-IDN-05's obsolete default-schema clause removed                                                                                                                                                                                                                                                       |
