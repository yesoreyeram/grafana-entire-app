# Observability

Operators and manifest authors must be able to see what the runtime does, using Grafana's own
plugin logging, metrics and tracing.

## Functional requirements

| ID        | Requirement                                                                                                                                                                                                                                                                         | Priority | Status                                                                                                     |
| --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ---------------------------------------------------------------------------------------------------------- |
| OBS-FR-01 | Structured logs via the SDK logger with `manifest`, `revision`, `queryId`, `datasourceUid`, `status`, `durationMs`; never secrets or bodies.                                                                                                                                        | P0       | Done (#50)                                                                                                 |
| OBS-FR-02 | Prometheus metrics: `entire_requests_total{manifest,query,status_class,error_source}`, `entire_request_duration_seconds` (histogram), `entire_response_bytes`, `entire_registry_cache_{hits,misses,errors}_total`, `entire_host_policy_refusals_total{rule,connector}` (SEC-FR-08). | P0       | Done (#51)                                                                                                 |
| OBS-FR-03 | OpenTelemetry spans for query, registry resolve, upstream call and frame build, using the SDK tracer.                                                                                                                                                                               | P1       | Todo                                                                                                       |
| OBS-FR-04 | Per-query frame notices for partial results (row limits, truncated pages).                                                                                                                                                                                                          | P1       | Todo                                                                                                       |
| OBS-FR-05 | Test tab shows rendered request (redacted), status, headers, timing and size; response headers and body only to users who can edit manifests ([RFC 0014](../rfcs/0014-inspect-access.md)).                                                                                          | P0       | Partial (#53, #108: request, status, timing and size; response headers and body are off until SEC-INSP-11) |
| OBS-FR-06 | A bundled dashboard for runtime health, provisioned with the app.                                                                                                                                                                                                                   | P2       | Todo                                                                                                       |
| OBS-FR-07 | Registry outages are measurable: `entire_registry_stale_served_total` counts resolves answered with the last good copy (REG-NFR-03).                                                                                                                                                | P1       | Todo                                                                                                       |

## Non-functional requirements

| ID         | Requirement                                                                               | Priority | Status     |
| ---------- | ----------------------------------------------------------------------------------------- | -------- | ---------- |
| OBS-NFR-01 | Metric label cardinality bounded: manifest and query ids only, no URLs or param values.   | P0       | Done (#51) |
| OBS-NFR-02 | Logging at `debug` for request detail, `info` for lifecycle, `warn`/`error` for failures. | P0       | Done (#50) |
