# Composite manifests

Several services (HTTP APIs and SQL databases) in one manifest and one connection, and pipeline
queries that combine their results in the backend. Design: [RFC 0001](../rfcs/0001-composite-manifests.md).

All requirements here are **Proposed** until RFC 0001 is accepted; they are not work to start.

## Functional requirements

| ID        | Requirement                                                                                                                                                                                     | Priority | Status              |
| --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ------------------- |
| CMP-FR-01 | `schemaVersion: 2` manifests declare `services` (2–8, keys `^[a-z][a-z0-9-]{0,31}$`), each with `kind`, `driver`, `url`, `auth`, `connection`, `health` and the rules of its kind.              | P1       | Proposed (RFC 0001) |
| CMP-FR-02 | v1 manifests are read as one service named `default` without rewriting storage; v1 connections keep their flat settings.                                                                        | P1       | Proposed (RFC 0001) |
| CMP-FR-03 | Connections store each service's settings under `jsonData.services.<key>` and secrets under `secureJsonData["services.<key>.<name>"]`; each service gets its own HTTP client or SQL pool.       | P1       | Proposed (RFC 0001) |
| CMP-FR-04 | Save & test checks every service concurrently and reports one result per service.                                                                                                               | P1       | Proposed (RFC 0001) |
| CMP-FR-05 | Leaf queries name their `service` (optional when there is one); `internal` queries are usable as steps and hidden from the query editor.                                                        | P1       | Proposed (RFC 0001) |
| CMP-FR-06 | Pipeline queries run a DAG of steps (≤ 10) over leaf queries, concurrently where independent, with `${steps.<id>.distinct.<field>}` and `${steps.<id>.first.<field>}` references bound as data. | P1       | Proposed (RFC 0001) |
| CMP-FR-07 | Combine operators `union`, `join` (inner, left, full), `lookup`, `select`, `limit` with normalised key comparison and deterministic output.                                                     | P1       | Proposed (RFC 0001) |
| CMP-FR-08 | Both validators check services, step references (acyclic, known queries and fields), combine operators, budgets and flows, with identical messages (MAN-NFR-02).                                | P1       | Proposed (RFC 0001) |
| CMP-FR-09 | Combine operators `filter`, `aggregate`, `sort`, `timeseries`.                                                                                                                                  | P1       | Proposed (RFC 0001) |
| CMP-FR-10 | Breaking-change detection covers services, kinds, drivers, required fields, steps used by pipelines, pipeline output fields and flows.                                                          | P1       | Proposed (RFC 0001) |
| CMP-FR-11 | Fan-out steps (`each`) with deduplication, `maxCalls` (default 20, max 100) and concurrency 4; `onError: skip` returns a warning frame notice.                                                  | P1       | Proposed (RFC 0001) |
| CMP-FR-12 | Time joins with a tolerance or bucket.                                                                                                                                                          | P2       | Proposed (RFC 0001) |
| CMP-FR-13 | Form-based pipeline builder that stays in sync with the JSON.                                                                                                                                   | P2       | Proposed (RFC 0001) |
| CMP-FR-14 | Per-service rate limits.                                                                                                                                                                        | P2       | Proposed (RFC 0001) |
| CMP-FR-15 | Services bound to existing connections, with per-user permission checks (RFC 0001 §9.2, needs a new RFC).                                                                                       | P2       | Proposed (RFC 0001) |
| CMP-UI-01 | Config editor: one section per service, missing settings expanded and marked, the list of hosts the connection reaches.                                                                         | P1       | Proposed (RFC 0001) |
| CMP-UI-02 | Preview tab: services, data-flow diagram, pipeline graph; Test tab: per-step trace with redacted request summaries.                                                                             | P1       | Proposed (RFC 0001) |
| CMP-UI-03 | Query editor marks pipeline queries as combined and lists the services they read; the query inspector shows the executed plan.                                                                  | P1       | Proposed (RFC 0001) |

## Security requirements

| ID         | Requirement                                                                                                                                       | Priority | Status              |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ------------------- |
| CMP-SEC-01 | Every cross-service value flow is declared in `flows`, validated, shown in the editor and the publish review, and recorded in the change summary. | P1       | Proposed (RFC 0001) |
| CMP-SEC-02 | Secrets are namespaced per service, applied only by that service's runtime, and redacted from every message of the connection.                    | P1       | Proposed (RFC 0001) |
| CMP-SEC-03 | Services that receive flows use `static` or `template` URLs unless the manifest opts in, with a warning.                                          | P1       | Proposed (RFC 0001) |
| CMP-SEC-04 | Step outputs can't change scheme, host or port; host policy applies per request.                                                                  | P1       | Proposed (RFC 0001) |
| CMP-SEC-05 | Step outputs reach SQL only as bound parameters, never as identifiers.                                                                            | P1       | Proposed (RFC 0001) |
| CMP-SEC-06 | Hard budgets: steps, calls, concurrency, rows per step, rows after joins, wall time; joins stop early.                                            | P1       | Proposed (RFC 0001) |
| CMP-SEC-07 | Docs and the config editor state that one composite connection is one permission unit.                                                            | P1       | Proposed (RFC 0001) |

## Non-functional requirements

| ID         | Requirement                                                                                      | Priority | Status              |
| ---------- | ------------------------------------------------------------------------------------------------ | -------- | ------------------- |
| CMP-NFR-01 | At most 8 services and 10 steps per pipeline; manifest size limit unchanged (MAN-NFR-01).        | P1       | Proposed (RFC 0001) |
| CMP-NFR-02 | Combine memory stays under 3× the summed step response sizes; benchmark for a 100 k × 10 k join. | P1       | Proposed (RFC 0001) |
| CMP-NFR-03 | Step concurrency is bounded per request and shares the HTTP-FR-07 limiter.                       | P1       | Proposed (RFC 0001) |
| CMP-OBS-01 | Pipeline and step logs, metrics with bounded labels, and spans per step and combine op.          | P1       | Proposed (RFC 0001) |
