# Auditability

Who changed which manifest, when, and what changed.

## Functional requirements

| ID        | Requirement                                                                                                                                                                                                      | Priority | Status                                           |
| --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ------------------------------------------------ |
| AUD-FR-01 | Every published revision records author, time and a change summary.                                                                                                                                              | P0       | Partial (author/time only)                       |
| AUD-FR-02 | Drafts record last editor and time.                                                                                                                                                                              | P0       | Done                                             |
| AUD-FR-03 | History shows a diff between any two revisions.                                                                                                                                                                  | P1       | Todo                                             |
| AUD-FR-04 | Registry changes (create, publish, restore, delete) emit a structured audit log line with actor, org, manifest, action, from/to revision; a forced delete also lists the connections it left without a manifest. | P0       | Partial (action, namespace, manifest, user, #32) |
| AUD-FR-05 | Publish can require an optional comment, shown in History.                                                                                                                                                       | P1       | Todo                                             |
| AUD-FR-06 | Query results carry `custom.manifest` and `custom.revision` for traceability.                                                                                                                                    | P0       | Done (#50)                                       |

## Non-functional requirements

| ID         | Requirement                                                                          | Priority | Status |
| ---------- | ------------------------------------------------------------------------------------ | -------- | ------ |
| AUD-NFR-01 | Actor identity comes from the server-side request (REG-FR-08), not from the browser. | P0       | Done   |
| AUD-NFR-02 | Audit records never include secret values.                                           | P0       | Done   |
