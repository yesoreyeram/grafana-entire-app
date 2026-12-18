---
name: work-on-requirement
description: Pick the next requirement from docs/requirements and the GitHub epics, implement it to the repo's standards, and close the loop (status, issue, PR). Use when iterating on grafana-entire-app without a specific task.
---

# Work on the next requirement

1. Read `docs/requirements/README.md` (priorities and order) and list open issues:
   `gh api "repos/yesoreyeram/grafana-entire-app/issues?state=open&per_page=100"`. Epics have the `epic` label and checklists of IDs.
2. Pick the highest-priority unchecked ID you can finish in one session. Order: P0 for manifest, registry, http, auth, security, ui; then the SQL connector; then P1 everywhere.
3. Open a child issue (labels: area + priority, body links the epic) unless one exists.
4. Ask the matching agent persona in `.github/agents/` for the approach (e.g. security-architect for SEC-*).
5. Implement with tests. Keep code readable and injected dependencies testable.
6. Run the `verify-changes` skill; for UI changes also `run-e2e` and `refresh-screenshots`.
7. Update the ID's Status in the requirements doc; add new IDs for gaps you discovered (and to the epic checklist).
8. Commit referencing the IDs and issue (`HTTP-FR-03: reject non-GET/POST methods (#21)`), push, close the issue with a summary, tick the epic checklist.
