# Reliability

## Functional requirements

| ID        | Requirement                                                                                  | Priority | Status     |
| --------- | -------------------------------------------------------------------------------------------- | -------- | ---------- |
| REL-FR-01 | Errors are classified: `downstream` (upstream API or user config) vs `plugin` (runtime bug). | P0       | Done (#56) |
| REL-FR-02 | Last-good registry cache on registry read failure (REG-NFR-03).                              | P0       | Done       |
| REL-FR-03 | Retries with backoff for idempotent requests (HTTP-NFR-04).                                  | P1       | Todo       |
| REL-FR-04 | Per-connection circuit breaker after repeated upstream failures, with half-open probes.      | P2       | Todo       |
| REL-FR-05 | Context cancellation honoured end to end (dashboard refresh cancels in-flight calls).        | P0       | Partial    |

## Non-functional requirements

| ID         | Requirement                                                                  | Priority | Status     |
| ---------- | ---------------------------------------------------------------------------- | -------- | ---------- |
| REL-NFR-01 | No panics escape; a panic in one query returns an error for that query only. | P0       | Done (#48) |
| REL-NFR-02 | Graceful shutdown closes HTTP clients and SQL pools.                         | P0       | Done (#49) |
| REL-NFR-03 | Backend works with multiple Grafana replicas (stateless apart from caches).  | P0       | Done       |
