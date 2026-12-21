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
3. **Approval.** The repository owner approves and merges the RFC PR. Only the owner merges RFCs, and
   only when the PR has **no outstanding review**:
   - every review thread (personas, Codex, Copilot, people) is answered and resolved, and every
     requested review has been delivered;
   - **security findings take precedence and block the merge** until there is agreement: either the
     RFC is changed to fix the finding, or the reviewer and the owner agree in the thread that it is not
     an issue. A security finding is never closed by deferring it or accepting the risk;
   - CI is green on the PR's head.

   The PR description keeps a review checklist that says what is still outstanding.

4. **Epic.** After the merge, the next run:
   - sets the RFC's status to `Accepted` in its header table;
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
the repository. Only RFCs with status `Dismissed` or `Rejected` may be merged that way; **accepted RFCs
are merged by the owner only**.

## RFC pipeline

A scheduled run drafts at most **one** new RFC per run (a feature, design improvement, UX refresh,
security hardening, tooling or developer-experience upgrade, testing improvement, or anything else that
adds value), and keeps **at most 20 main RFC PRs open**: when 20 are open, the run works on the open ones
(answering reviews, revising, dismissing) instead of drafting, and records each new idea as a **draft
line item** in the `RFC backlog` epic issue (title, expected value, area, the evidence that prompted it)
so a later run can turn it into an RFC when a slot frees up, oldest and most valuable first. Every new RFC states its expected value
and checks that no open or merged RFC, epic or requirement already covers it.

Runs can overlap when one overruns the hour. Before resuming or revising an RFC branch, a run fetches
it and lists its PRs: if the branch got a push or its PR got an author comment in the last 45 minutes,
another run owns it and this run leaves it alone. A draft branch without a PR is finished (PR opened)
by the next run that finds it idle.

## Sub-RFCs

When part of an RFC can evolve independently (its own decision, phasing or reviewers), it is split into
a **sub-RFC**: its own file and PR titled `RFC NNNN: <title> (sub-RFC of MMMM)`, a `Parent` row in its
header table, and a link both ways. The parent keeps a short summary and defers to the sub-RFC. Sub-RFCs
follow the same review, merge and dismissal rules, but **don't count towards the 20-RFC cap**.
