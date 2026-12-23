---
name: answer-rfc-review
description: Answer new review findings (personas, Copilot, Codex, people) on an open RFC pull request in grafana-entire-app: verify, fix the RFC, log, reply, request a re-review. Use in the scheduled RFC run for every RFC PR with activity newer than its last commit.
---

# Answer an RFC review

1. **Ownership.** `git fetch origin`; if the RFC branch got a push, or its PR a comment by the owner's account, in the last 45 minutes, another run owns it: leave it (docs/rfcs/README.md).
2. **Collect** with REST only (`gh api`; GraphQL and `gh pr` are blocked): `pulls/N/reviews`, `pulls/N/comments` (inline, page with `per_page=100&page=K`), `issues/N/comments`. Keep items newer than the last commit **and** older threads that still have no reply — summaries often repeat unanswered threads.
3. **Verify against `mvp`, not the branch's base.** RFC branches fall behind the integration branch. Before accepting a finding about current behaviour, check it on `origin/mvp` (`git show origin/mvp:<file>`, `git log origin/mvp -- <file>`) and the requirement status in `docs/requirements/`. Example: RFC 0001 round 6 claimed v1 JSON bodies used text substitution; SEC-FR-10 (#67) had already fixed that on `mvp`.
4. **Fix** real findings in the RFC; decide open questions yourself, stricter option on security; keep requirement rows in `docs/requirements/` in step. Rejected findings get a reason.
5. **Log** each finding in the RFC's review log (reviewer, finding, resolution) and bump the revision in the header table.
6. **Format and commit**: `pnpm exec prettier --write <files>`; commit with the session's attribution lines; push to the RFC branch only.
7. **Reply** on each inline thread (`pulls/N/comments/<id>/replies`) naming the commit. Resolve a thread once its fix is on the head and the reviewer's re-review of that head is clean. Then one PR comment asking `@copilot` to re-review the head, review comments only, no commits, and `@codex review` with security first. End every comment with the Claude Code footer.
8. **Merge or hold**: follow the Merge step of docs/rfcs/README.md. Decide open questions yourself, stricter option on security, and never wait for the owner.
9. **Cross-RFC effects**: when a fix changes another open RFC's contract, amend that RFC too (its own review log row, "RFC NNNN cross-check").

Several RFC PRs can be answered in parallel by sub-agents, one per PR, each in its own git worktree. Sub-agents of one run share the scratchpad: name every scratch file after the PR (`body-72.md`, never `body.md`), and re-read a PR's description right before PATCHing it, or one PR's body can overwrite another's.

**Convergence.** Each answered round, count the new findings and how many came from the previous round's
fixes, and record the trend in the report (for example `15 → 2 → 12 → 8`). When four rounds in a row
don't shrink and the new findings cluster in one part of the design, recommend narrowing that part or
splitting it into a sub-RFC, and do it; repeated non-convergence with no agreement is
grounds for dismissal (docs/rfcs/README.md).

**Line reviews of older commits.** Copilot's line review often targets a commit several revisions old.
Before fixing, grep the review log for the finding; answer "already fixed in <commit> (row N)" when it is,
and still log a row so the thread maps to a resolution.
