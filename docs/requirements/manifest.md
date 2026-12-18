# Manifest format

A manifest is a declarative JSON definition of an API: how to reach it, which auth it accepts,
which connection fields it needs, and which queries it offers. It contains no code.

## Functional requirements

| ID        | Requirement                                                                                                                                                                                     | Priority | Status                                                               |
| --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | -------------------------------------------------------------------- |
| MAN-FR-01 | A manifest has a unique, immutable `name` (`^[a-z0-9][a-z0-9-]{0,62}$`) set at creation.                                                                                                        | P0       | Done                                                                 |
| MAN-FR-02 | `url` supports `input` (connection enters it), `static` (fixed) and `template` (`${config.key}` parts).                                                                                         | P0       | Done                                                                 |
| MAN-FR-03 | `connection.fields` declare extra settings of type `string`, `number`, `select`, `secret`, with label, description, default and `required`.                                                     | P0       | Done                                                                 |
| MAN-FR-04 | `auth.types` lists allowed auth: `none`, `basic`, `bearer`, `apiKey` (header or query).                                                                                                         | P0       | Done                                                                 |
| MAN-FR-05 | `health` declares the request used by **Save & test**.                                                                                                                                          | P0       | Done                                                                 |
| MAN-FR-06 | Each query has `id`, `label`, `params`, `request` and optional `frame`. Query ids are unique.                                                                                                   | P0       | Done                                                                 |
| MAN-FR-07 | Params support `string`, `number`, `select`, `multiselect`, with defaults and `required`.                                                                                                       | P0       | Done                                                                 |
| MAN-FR-08 | Templates support `${param}`, `${config.key}`, `${__from}`, `${__to}`, `${__from:ms}`, `${__to:ms}`; a lone multi-value param becomes repeated query params.                                    | P0       | Done                                                                 |
| MAN-FR-09 | `frame.rows` (JSONPath) selects rows; `frame.fields` maps columns with type `string`, `number`, `boolean`, `time`; without fields, columns are inferred.                                        | P0       | Done                                                                 |
| MAN-FR-10 | A JSON Schema for manifests is published in the repo and used by both the editor (autocomplete, inline errors) and the backend validator.                                                       | P0       | Done                                                                 |
| MAN-FR-11 | Validation reports every error with a JSON pointer, not only the first.                                                                                                                         | P1       | Partial (schema errors: all, with pointers; rule errors: first only) |
| MAN-FR-12 | Templates may only reference declared params and connection fields; unknown references are validation errors.                                                                                   | P0       | Done                                                                 |
| MAN-FR-13 | Pagination: `cursor`, `page`/`offset` and `Link` header strategies with a page limit.                                                                                                           | P1       | Todo                                                                 |
| MAN-FR-14 | Query-param options can come from another query (dependent dropdowns).                                                                                                                          | P1       | Todo                                                                 |
| MAN-FR-15 | Manifests declare `kind: http` or `kind: sql`; the runtime is selected from it.                                                                                                                 | P0       | Done                                                                 |
| MAN-FR-16 | Manifests carry a `schemaVersion` so the format can evolve with migrations.                                                                                                                     | P0       | Done                                                                 |
| MAN-FR-17 | Request templates: `method` is `GET` (default) or `POST`; `path` starts with `/` and has no `?`, `#`, `\` or `.`/`..` segments; reserved headers (HTTP-FR-03, SEC-FR-04) are rejected.          | P0       | Done                                                                 |
| MAN-FR-18 | `auth` is validated: `types` only `none`, `basic`, `bearer`, `apiKey`; `apiKey.in` is `header` or `query`; an API key header name follows the header deny-list (SEC-FR-04).                     | P0       | Done                                                                 |
| MAN-FR-19 | Connection field and param values are checked against their type on the server: numbers parse, `select` values are one of the options when options are declared (dashboard variables excepted). | P1       | Todo                                                                 |
| MAN-FR-20 | The UI shows the kind of each manifest and marks manifests whose kind has no runtime in this build as not runnable (grid, connection picker, Test tab).                                         | P1       | Todo                                                                 |

## Non-functional requirements

| ID         | Requirement                                                                                         | Priority | Status                                                                            |
| ---------- | --------------------------------------------------------------------------------------------------- | -------- | --------------------------------------------------------------------------------- |
| MAN-NFR-01 | Manifest size is limited to 256 KiB and 200 queries.                                                | P0       | Done                                                                              |
| MAN-NFR-02 | Parsing and validation are deterministic and identical in Go and TypeScript (shared test fixtures). | P0       | Partial (shared fixtures for format, request, auth, input, references and schema) |
| MAN-NFR-03 | The format is documented with a reference and examples for each feature.                            | P1       | Partial (README)                                                                  |

## Acceptance

- Invalid manifests can't be published; the editor shows every error at its location.
- Fixtures in `pkg/manifest/testdata` pass in both the Go and TypeScript validators.
