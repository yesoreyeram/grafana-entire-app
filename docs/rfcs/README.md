# RFCs

Larger changes to the manifest format, the runtime or the security model start as an RFC: a
design document reviewed before any code is written.

Each RFC is a file `NNNN-<topic>.md` in this folder; its status (`Draft`, `Accepted`,
`Rejected`, `Superseded`) is in its header table.

## Process

1. **Draft.** Write `docs/rfcs/NNNN-<topic>.md` from the sections used by the existing RFCs
   (summary, motivation, goals and non-goals, use cases, proposal, security, UX, observability,
   testing, alternatives, pros and cons, rollout, open questions, review log). Add the proposed
   requirement IDs to `docs/requirements/` with status `Proposed (RFC NNNN)`.
2. **Review.** Open a separate pull request for the RFC alone, targeting `mvp`. The specialist
   personas in `.github/agents/` (system design, security, UX/UI, observability, testing and the
   others that apply) review it; their findings and how the RFC answers them go in the review log.
3. **Approval.** The repository owner approves and merges the RFC PR. Only the owner merges RFCs.
4. **Epic.** After the merge, the next run:
   - sets the RFC's status to `Accepted` in its header table;
   - opens an **epic issue** (labels `epic`, the area label and the priority) whose body has the
     detailed plan: phases, the checklist of requirement IDs per phase, dependencies, the feature
     flag, the test plan and the definition of done;
   - changes the requirements' status from `Proposed (RFC NNNN)` to `Todo`.
5. **Build.** The requirements are then worked on like any other, in priority order
   (`work-on-requirement` skill). Changes to an accepted design need an RFC amendment PR.

An RFC whose PR is still open is not work to start: its requirements stay `Proposed`.
