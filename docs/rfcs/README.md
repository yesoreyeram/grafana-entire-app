# RFCs

Larger changes to the manifest format, the runtime or the security model start as an RFC: a
design document reviewed before any code is written.

Each RFC is a file `NNNN-<topic>.md` in this folder; its status (`Draft`, `Accepted`, `Dismissed`,
`Rejected`, `Superseded`) is in its header table. The next number is one more than the highest number
used by any file here **or** any open PR titled `RFC NNNN: …`, so concurrent drafts never collide.

## Process

1. **Draft.** Write `docs/rfcs/NNNN-<topic>.md` from the sections used by the existing RFCs
   (summary, motivation, goals and non-goals, use cases, proposal, security, UX, observability,
   testing, alternatives, pros and cons, rollout, open questions, review log). Add the proposed
   requirement IDs to `docs/requirements/` with status `Proposed (RFC NNNN)`.
2. **Review.** Open a separate pull request for the RFC alone, targeting `mvp`. The specialist
   personas in `.github/agents/` (system design, security, UX/UI, observability, testing and the
   others that apply) review it; their findings and how the RFC answers them go in the review log.
   After their findings are folded in, the `rfc-consistency-reviewer` persona does a fresh-eyes
   consistency pass before the PR is opened. When a design rests on Grafana platform behaviour that
   can't be verified from the docs at drafting time, the RFC states it as a phase 0 **gate** (checks
   with evidence) instead of assuming it.
3. **Merge.** The run that finds an RFC PR validated squash-merges it, pinned to the reviewed commit
   (owner decision, 2026-12-23). Validated means, on the PR's **current head**:
   - the specialist personas reviewed the design, `security-architect` always among them;
   - Codex reviewed it, with security named first in the request, and has no open finding. Its separate
     security review isn't required, because it has started on only one RFC PR (#79); it counts when it runs;
   - Copilot's latest review has no open finding;
   - every thread is answered with the fixing commit or a reason. A clean re-review of the head counts as
     the reviewer's agreement, for security threads too;
   - **no security finding is open, deferred or accepted as a residual risk.** Fix it, or cut that part
     from the RFC. A remaining limit that is not a finding is listed in the acceptance record;
   - CI is green and the branch has no conflicts.

   **Limits.** After one full review round on a revision, only security and correctness findings change
   the RFC; the rest become lines in the `RFC backlog` epic. If findings keep coming in one part of the
   design, cut that part into a later RFC.

   **On hold.** When Codex was asked to review the head and has posted nothing after 24 hours, convert the
   PR to a draft, say so in a comment and move on to other work. "No issues found" is a review. A draft
   returns to review when Codex answers or its RFC is next revised.

4. **Epic.** After the merge, the next run:
   - sets the RFC's status to `Accepted` in its header table;
   - adds an **Acceptance record** below the header table, with three parts: the **approvals** (each
     reviewer, the commit or revision reviewed, the outcome, and any exception), the **key decisions
     changed in review**, and what to **revisit during implementation** (open gates, stated residual
     risks, deferred parts, assumptions to recheck). The build keeps the last list current: an item is
     ticked off with its evidence or moved to a requirement;
   - opens an **epic issue** (labels `epic`, the area label and the priority) whose body has the
     detailed plan: phases, the checklist of requirement IDs per phase, dependencies, the feature
     flag, the test plan and the definition of done;
   - changes the requirements' status from `Proposed (RFC NNNN)` to `Todo`.
5. **Build.** The requirements are then worked on like any other, in priority order
   (`work-on-requirement` skill). Changes to an accepted design need an RFC amendment PR.

An RFC whose PR is still open is not work to start: its requirements stay `Proposed`.

## Dismissing an RFC

An RFC is **dismissed** (or rejected) when reviews reach no strong agreement, a security finding can't be
resolved, it conflicts with another RFC or a decision already taken, or its value doesn't justify its
cost. Its document is then set to `Dismissed` (or `Rejected`) with a **Decision** section giving every
reason and linking the review threads; its requirement rows are removed from `docs/requirements/` (the
RFC keeps them as history); and its PR may be merged by the scheduled RFC run, so the record lives in
the repository. It needs green CI, not a clean review.

## RFC pipeline

**No new RFC is drafted while any RFC PR is open and not on hold as a draft** (owner decision,
2026-12-23). Until then the scheduled run closes the open ones: it answers reviews, merges, cuts or
dismisses, and records each new idea as a **draft line item** in the `RFC backlog` epic issue (title,
expected value, area, the evidence that prompted it). After that it drafts at most one new RFC per run
and keeps at most **three** main RFC PRs open. Every new RFC states its expected value and checks that no
open or merged RFC, epic or requirement already covers it.

RFC runs change `mvp` only by merging RFC PRs and with the epic step above. Lessons for the personas and
skills go into the RFC PR that taught them, not into commits of their own.

Runs can overlap when one overruns the hour. Before resuming or revising an RFC branch, a run fetches
it and lists its PRs: if the branch got a push or its PR got an author comment in the last 45 minutes,
another run owns it and this run leaves it alone. A draft branch without a PR is finished (PR opened)
by the next run that finds it idle.

## Sub-RFCs

When part of an RFC can evolve independently (its own decision, phasing or reviewers), it is split into
a **sub-RFC**: its own file and PR titled `RFC NNNN: <title> (sub-RFC of MMMM)`, a `Parent` row in its
header table, and a link both ways. The parent keeps a short summary and defers to the sub-RFC. Sub-RFCs
follow the same review, merge and dismissal rules, but **don't count towards the cap**.
