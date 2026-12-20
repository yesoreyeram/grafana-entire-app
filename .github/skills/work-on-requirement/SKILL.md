---
name: work-on-requirement
description: Pick the next requirement from docs/requirements and the GitHub epics, implement it to the repo's standards, and close the loop (status, issue, PR). Use when iterating on grafana-entire-app without a specific task.
---

# Work on the next requirement

1. Read `docs/requirements/README.md` (priorities and order) and list open issues:
   `gh api "repos/yesoreyeram/grafana-entire-app/issues?state=open&per_page=100"`. Epics have the `epic` label and checklists of IDs.
2. RFCs first (`docs/rfcs/README.md`): for every RFC merged into `mvp` whose status is still `Draft`, set it to `Accepted`, open its epic with the detailed plan (phases, requirement checklist per phase, dependencies, feature flag, test plan, definition of done) and move its requirements from `Proposed` to `Todo`. Never start work on `Proposed` requirements.
3. Pick the highest-priority unchecked ID you can finish in one session. Order: P0 for manifest, registry, http, auth, security, ui; then the SQL connector; then P1 everywhere.
4. Open a child issue (labels: area + priority, body links the epic) unless one exists.
5. Ask the matching agent persona in `.github/agents/` for the approach (e.g. security-architect for SEC-*).
6. Implement with tests. Keep code readable and injected dependencies testable.
7. Run the `verify-changes` skill; for UI changes also `run-e2e` and `refresh-screenshots`.
8. Update the ID's Status in the requirements doc; add new IDs for gaps you discovered (and to the epic checklist).
9. Commit referencing the IDs and issue (`HTTP-FR-03: reject non-GET/POST methods (#21)`), push, close the issue with a summary, tick the epic checklist.
