# Scalability and performance

## Functional requirements

| ID        | Requirement                                                                       | Priority | Status                     |
| --------- | --------------------------------------------------------------------------------- | -------- | -------------------------- |
| SCL-FR-01 | Registry cached per instance (30 s TTL) with single-flight on misses.             | P0       | Partial (no single-flight) |
| SCL-FR-02 | Instance manager reuses one HTTP client or SQL pool per connection.               | P0       | Todo                       |
| SCL-FR-03 | Bounded concurrency per query request and per connection.                         | P1       | Todo                       |
| SCL-FR-04 | Optional response caching per query with TTL set by the manifest.                 | P2       | Todo                       |
| SCL-FR-05 | Migration path to the App Platform store beyond settings size limits (REG-FR-10). | P1       | Todo                       |

## Non-functional requirements

| ID         | Requirement                                                                                | Priority | Status         |
| ---------- | ------------------------------------------------------------------------------------------ | -------- | -------------- |
| SCL-NFR-01 | 200 manifests and 1 000 connections per org without UI slowdown (list pages under 500 ms). | P1       | Todo (measure) |
| SCL-NFR-02 | Frame building streams rows; memory stays under 3× the response size.                      | P1       | Todo           |
| SCL-NFR-03 | Load test (k6) for 100 concurrent queries per connection in CI nightly.                    | P2       | Todo           |
