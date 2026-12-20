# Query variables

Entire connections populate dashboard Query variables, with a custom editor, preview and
multi-property options. Design: [RFC 0003](../rfcs/0003-query-variables.md).

All requirements here are **Proposed** until RFC 0003 is accepted.

## Functional requirements

| ID        | Requirement                                                                                                                                                                                        | Acceptance                                                                                  | Priority | Status              |
| --------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------- | -------- | ------------------- |
| VAR-FR-01 | The datasource provides `CustomVariableSupport`: a variable query names a leaf query and its params, and runs through `/api/ds/query` like a panel query.                                          | Jest test of the variable support; e2e `variableEditPage` shows previews from the mock API. | P1       | Proposed (RFC 0003) |
| VAR-FR-02 | The backend `variable` block reshapes the query's frame: `__text`, `__value`, then property fields; empty texts dropped; duplicate values keep the first row.                                      | Go table tests per rule.                                                                    | P1       | Proposed (RFC 0003) |
| VAR-FR-03 | Property names match `^[A-Za-z_][A-Za-z0-9_]{0,63}$`; other names are converted with a notice listing renames.                                                                                     | Go tests and a fuzz target for the conversion.                                              | P1       | Proposed (RFC 0003) |
| VAR-FR-04 | Variable editor: query Combobox, params with dashboard variables, Text/Value mapping from the preview's fields, debounced cancellable preview of the first 20 options with properties and notices. | Jest/RTL tests; e2e chained variable.                                                       | P1       | Proposed (RFC 0003) |
| VAR-FR-05 | Properties: all remaining fields by default, or a chosen list; usable as `${var.property}` on Grafana versions with multi-property variables; ignored elsewhere.                                   | e2e on Grafana 13.4 with `${env.aws_id}` in a panel.                                        | P1       | Proposed (RFC 0003) |
| VAR-FR-06 | Manifest leaf queries may declare `variable` hints (text, value, properties); both validators check them against declared fields.                                                                  | Validator fixtures in Go and TS (MAN-NFR-02).                                               | P1       | Proposed (RFC 0003) |

## Security requirements

| ID         | Requirement                                                                                                                        | Acceptance                                                       | Priority | Status              |
| ---------- | ---------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------- | -------- | ------------------- |
| VAR-SEC-01 | Variable queries take the panel-query path with every protection, never run drafts, and refuse `internal` queries for query users. | Handler tests: draft and internal refused; host policy applies.  | P1       | Proposed (RFC 0003) |
| VAR-SEC-02 | Option text, values and properties are redacted with the connection's secrets and rendered as text in the editor preview.          | Go redaction test; Jest test with markup in values.              | P1       | Proposed (RFC 0003) |
| VAR-SEC-03 | Resolved variable values reach the backend as user input: encoded in HTTP requests, bound in SQL, never identifiers.               | Existing URL-builder and SQL compile tests with variable values. | P1       | Proposed (RFC 0003) |

## Non-functional requirements

| ID         | Requirement                                                                                                                   | Acceptance                         | Priority | Status              |
| ---------- | ----------------------------------------------------------------------------------------------------------------------------- | ---------------------------------- | -------- | ------------------- |
| VAR-NFR-01 | At most 10 000 options, 20 properties and 1 024 characters per text, value or property, with a warning notice when truncated. | Go tests at and over each limit.   | P1       | Proposed (RFC 0003) |
| VAR-NFR-02 | Variable queries are logged and counted like panel queries, with `kind=variable` and the option count in the log line only.   | Injected-logger and metrics tests. | P1       | Proposed (RFC 0003) |
