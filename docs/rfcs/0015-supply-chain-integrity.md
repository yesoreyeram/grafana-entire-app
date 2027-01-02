# RFC 0015: Supply-chain integrity for CI and releases (pinned actions and tools, a scoped signing token, provenance and SBOM)

| Field          | Value                                                                                                                      |
| -------------- | -------------------------------------------------------------------------------------------------------------------------- |
| Status         | Accepted (2026-12-23), merged in #97 as `7246b85`                                                                          |
| Approvals      | See [Acceptance record](#acceptance-record)                                                                                |
| Epic           | #100                                                                                                                       |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                          |
| Created        | 2026-12-23                                                                                                                 |
| Area           | security, ci                                                                                                               |
| Requirements   | [ci-release.md](../requirements/ci-release.md) `CI-SC-01`…`CI-SC-10`, all `Todo`; designs SEC-NFR-02, SEC-NFR-04, CI-FR-04 |
| Related        | CI-FR-01, CI-FR-03, CI-FR-04, CI-FR-07, CI-NFR-04, CI-NFR-05, SEC-NFR-02, SEC-NFR-04                                       |
| Decision owner | Repository owner; merging delegated on 2026-12-23                                                                          |

## Acceptance record

### Approvals

| Reviewer                                           | On                    | Outcome                                                                                                                                                                                                    |
| -------------------------------------------------- | --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Persona: security-architect                        | revision 1            | 9 findings folded in (rows 1–9)                                                                                                                                                                            |
| Personas: system-design-architect, infra-architect | revision 1            | Findings folded in (rows 10–17)                                                                                                                                                                            |
| Persona: rfc-consistency-reviewer                  | before the PR         | 13 findings fixed (row 18)                                                                                                                                                                                 |
| Codex                                              | `d012195`, 2026-12-23 | No findings                                                                                                                                                                                                |
| Copilot                                            | `d012195`, 2026-12-23 | No additional security or design findings                                                                                                                                                                  |
| CI                                                 | `d012195`             | Green                                                                                                                                                                                                      |
| Owner                                              | 2026-12-23            | Decisions Q1–Q6 and the §6.8 checklist: "Agree what ever recommended. Consider no compromise in security." Merge: delegated: "You can merge RFCs on your own like any other PR once the validations done." |

The separate Codex security review was requested but never started; the Codex review of the head covers it.

### Key decisions changed in review

- Attestation moved to its own job, so neither the build nor the signer can mint an OIDC identity (rows 22–24).
- The token-bearing step runs one exact `sign-plugin` command, not a repository task, with a fixed guard and no `continue-on-error` (rows 25, 47, 48).
- `node` and `pnpm` are pinned with checksums **before** signing is enabled, in phase 2 rather than 3 (row 30).
- Dispatch runs are accepted only on `-rc.N` tags and never sign a stable version (row 40).
- `publish` checks every file against the digests of the `sign` job (rows 44–46).

### Revisit during implementation

- Phase 0 gates **G1 to G6** are open; record the evidence in the epic before the phase that relies on them. The Grafana plugin docs could not be fetched while drafting (G2, G5).
- T9: a compromised build dependency can still ship under valid provenance. Reproducible builds are in the RFC backlog (#70).
- Q5: decide again after phase 3 whether zizmor `low` findings fail CI.
- Q2: replace the `cp-update` PAT with a GitHub App token.
- §6.8 needs repository settings (environments, rulesets, secrets, private reporting) that a pull request can't set.

## 1. Summary

Entire's runtime is hardened request by request (SSRF checks at dial time, bound SQL parameters,
redaction), but the pipeline that **builds and signs** the plugin is not held to the same standard.
Today:

- the Grafana **signing token** is exported to every step of the `build` job in `ci.yml`, which runs on
  every pull request from a branch of this repository, including `pnpm install` and the webpack and mage
  builds that execute third-party code;
- every workflow references actions by **mutable tags** (`actions/checkout@v7`, `jdx/mise-action@v3`,
  `grafana/plugin-actions/build-plugin@build-plugin/v2.0.0`), and the plugin validator runs as
  `docker run --pull=always grafana/plugin-validator-cli` (the mutable `latest`);
- `mise.toml` pins `node = "24"` (a floating major) and has no checksum lockfile;
- the release workflow gives `contents: write` to the job that builds, doesn't sign, and publishes no
  provenance or SBOM, so an operator can't tell a release built by `release.yml` from a zip someone
  uploaded by hand;
- there is no `SECURITY.md` (SEC-NFR-04).

This RFC proposes one coherent supply-chain baseline: **every third-party reference pinned to an
immutable digest and kept fresh by Dependabot with a cooldown, least-privilege workflow tokens, the
signing token reachable only from one step of a tag-triggered release job behind a protected
environment, build provenance and an SBOM attested for every release, workflow static analysis in CI,
and documented verification for operators.** It changes no runtime code, no plugin ID and nothing in
`.config/`.

## 2. Glossary

| Term                     | Meaning                                                                                                                                                                                                        |
| ------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Signing token            | The Grafana Cloud access policy token (`GRAFANA_ACCESS_POLICY_TOKEN`, scope `plugins:write`) that `sign-plugin` uses to sign `MANIFEST.txt`. Whoever holds it can sign any archive as this plugin's publisher. |
| Mutable reference        | A tag or branch (`@v7`, `:latest`) whose target the owner of the referenced repository or image can change after we review it.                                                                                 |
| SHA pin                  | A `uses: owner/repo@<40-hex commit>` reference with a trailing `# vX.Y.Z` comment, or an image `name@sha256:<digest>`.                                                                                         |
| Build provenance         | A signed SLSA provenance statement (GitHub artifact attestation, Sigstore-backed) binding an artifact digest to the repository, workflow file, ref and commit that built it.                                   |
| SBOM                     | A software bill of materials (CycloneDX JSON) listing the Go modules and npm packages shipped in the archive.                                                                                                  |
| `release` environment    | A GitHub deployment environment holding the signing token as an environment secret, with a required reviewer and a deployment-branch-and-tag rule that admits only `v*` tags.                                  |
| Workflow static analysis | `zizmor` (security audit of GitHub Actions: unpinned uses, excessive permissions, template injection, credential persistence, dangerous triggers) and `actionlint` (syntax and expression checks).             |

## 3. Motivation

### 3.1 What happens today

Evidence from `mvp` at `0bc9492`:

| #   | Where                                                | What                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| --- | ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| E1  | `.github/workflows/ci.yml:171` (job `build`, `env:`) | `GRAFANA_ACCESS_POLICY_TOKEN: ${{ secrets.GRAFANA_ACCESS_POLICY_TOKEN }}` is a **job-level** env var, so it is in the environment of `pnpm install`, `mise run build:frontend` (webpack, SWC, loaders and plugins from `node_modules`), and `mise run build:all` (mage, `go` toolchain downloads). (The validator container gets no `-e`, so it can't read the token; its risk is tampering, E3.) `ci.yml` runs on `pull_request` and on pushes to `main` and `mvp`; branches pushed to this repository (RFC and requirement branches written by scheduled agents, the Copilot coding agent, Dependabot after its own secrets are configured) receive repository secrets. `ignore-scripts=true` (`.npmrc`) stops install scripts, not build-time code. Line 183 then signs PR builds. |
| E2  | all 7 workflows, 33 `uses:` lines                    | Every action is referenced by a tag. A compromised or repointed tag runs attacker code with the job's token and secrets, as in the March 2025 `tj-actions/changed-files` incident (CVE-2025-30066), where retagged versions dumped CI secrets into public logs.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| E3  | `ci.yml:214`                                         | `docker run --pull=always grafana/plugin-validator-cli` runs whatever `latest` is at that minute, with the archive and source mounted, before the archive is signed and uploaded (E1).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| E4  | `mise.toml:7-14`                                     | `node = "24"` resolves to the newest 24.x at install time; no `mise.lock`, so tool downloads (node, go, pnpm, golangci-lint, gosec, govulncheck, mage) are not checked against recorded checksums. CI-NFR-04 makes mise the single entry point, so every CI job inherits this.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| E5  | `.github/workflows/release.yml`                      | `permissions: read-all` at top level, and one job with `contents: write` runs checkout, the full build and the upload; signing is commented out; no attestation, SBOM or checksum file; nothing stops a tag push by anyone with write access from publishing.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| E6  | `.github/workflows/cp-update.yml`                    | No `permissions:` block anywhere (the job gets the repository's default `GITHUB_TOKEN` permissions) and a long-lived PAT (`GH_PAT_TOKEN`) with `contents`, `pull requests` **and `workflows`** write, passed to a tag-pinned third-party action on a schedule. A PAT with `workflows: write` can rewrite every workflow in this RFC.                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| E7  | `.github/dependabot.yml`                             | npm updates have a 5-day `cooldown`; `github-actions` and `gomod` have none. `gomod` version updates are limited by `allow` to `grafana-plugin-sdk-go`, so every other Go module (database drivers, `x/net`, OpenTelemetry) is only updated when an advisory triggers a security update. No `docker` ecosystem.                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| E8  | repository root                                      | No `SECURITY.md` (SEC-NFR-04, P1 Todo); no documented way for an operator to verify a release.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| E9  | CI                                                   | Nothing checks workflows themselves: a new workflow with `pull_request_target`, an unpinned action, `${{ github.event.* }}` interpolated into `run:`, or missing `permissions` would pass review unnoticed. Also: `bundle-stats.yml:12-15` grants `pull-requests: write` at top level on `pull_request`, and `is-compatible.yml` has no top-level `permissions`.                                                                                                                                                                                                                                                                                                                                                                                                                      |

### 3.2 Why now

- Entire is a **backend plugin**: the signed archive contains a Go binary that Grafana executes with the
  server's privileges and that holds every connection's decrypted secrets. A compromised build is the
  single highest-impact failure the product can have, larger than any one runtime bug.
- The repository is worked on by **automated agents** (scheduled RFC and build runs, Copilot, Codex)
  that push branches to this repository, so "PR from a trusted branch" no longer means "reviewed by a
  person". E1 turns any build-time compromise on such a branch into a stolen signing token.
- CI-FR-04 (signed release with changelog) and SEC-NFR-02/04 are P1 and have no design; doing them
  without this baseline would wire the signing token into the weakest place.

### 3.3 Expected value

| Who                             | Benefit                                                                                                         | How we'd know                                                                                                     |
| ------------------------------- | --------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| Grafana operators installing it | Can verify that a zip was built by `release.yml` from a tagged commit of this repository, and what it contains. | `gh attestation verify` succeeds on every release asset (CI-SC-06); the SBOM is attached and attested (CI-SC-07). |
| The owner                       | The signing token can't leak from PR CI or a compromised dependency at build time.                              | The token appears in exactly one workflow step (CI-SC-03 lint); PR builds are unsigned.                           |
| Maintainers and agents          | Workflow mistakes are caught in review, not after an incident.                                                  | `mise run lint:workflows` fails CI on unpinned uses, excessive permissions or template injection (CI-SC-08).      |
| Security reporters              | A private channel and expectations.                                                                             | `SECURITY.md` exists and GitHub private vulnerability reporting is enabled (CI-SC-10).                            |

## 4. Goals and non-goals

**Goals**

1. The signing token is reachable only from the signing step of the release workflow, for `v*` tags, after
   a required reviewer approves the `release` environment (E1, E5).
2. Every third-party action and container image is referenced by an immutable digest, and Dependabot
   keeps those digests current behind a cooldown (E2, E3, E7).
3. Toolchain versions are exact and checksum-locked (E4).
4. Every workflow and job holds the least `GITHUB_TOKEN` permissions it needs; `contents: write` exists only in
   the release `publish` job (E5, E6).
5. Every release asset carries build provenance and a CycloneDX SBOM, both attested, and operators have
   documented verification steps (E5, E8).
6. Workflow static analysis runs in CI as a mise task (E9, CI-NFR-04).
7. `SECURITY.md` with a disclosure process (SEC-NFR-04).

**Non-goals**

- Bit-for-bit reproducible builds (Go and webpack outputs embed paths and timestamps). Tracked as a later
  idea; provenance gives the "which workflow built this" answer without it.
- Choosing the signature level (private, community, commercial): the owner decides when the plugin is
  submitted to the catalog; this RFC works with any level.
- Changing `.config/` (managed by `@grafana/create-plugin`), plugin IDs or plugin types.
- Runtime dependency policy (which Go modules may be added): code review and govulncheck already cover it.
- Repository settings an RFC can't change (branch rulesets, environment reviewers, private vulnerability
  reporting): the RFC lists them as an owner checklist in §6.8, and the CI lint verifies what it can see.

## 5. Use cases

1. **Release.** The owner pushes tag `v1.1.0`. `release.yml` builds unsigned artifacts in a read-only job,
   then a `sign` job in the `release` environment waits for the owner's approval, signs, an `attest` job attests, and they hand
   the archive to a `publish` job that alone holds `contents: write` and creates a draft GitHub release
   with the zip, `SHA256SUMS`, the SBOM and the changelog section.
2. **Operator verification.** An operator downloads `yesoreyeram-entire-app-1.1.0.zip` and runs
   `gh attestation verify yesoreyeram-entire-app-1.1.0.zip --repo yesoreyeram/grafana-entire-app
--signer-workflow yesoreyeram/grafana-entire-app/.github/workflows/release.yml
--source-ref refs/tags/v1.1.0`; Grafana then verifies the plugin signature itself on load.
3. **A PR from an agent branch.** The Copilot agent opens a PR whose build pulls a compromised devDependency.
   The build job has no signing token in its environment; the worst it can read is the read-only
   `GITHUB_TOKEN`.
4. **Action update.** Dependabot proposes `actions/checkout` `@<sha> # v7.1.0` five days after the release;
   `lint:workflows` passes; a maintainer merges.
5. **A new workflow** with `on: pull_request_target` and `run: echo ${{ github.event.pull_request.title }}`
   fails `lint:workflows` with zizmor's `dangerous-triggers` and `template-injection` findings.

## 6. Proposal

### 6.1 Signing only in the release workflow (CI-SC-03)

- `ci.yml` job `build` loses the `GRAFANA_ACCESS_POLICY_TOKEN` env var and the `Sign plugin` step. PR and
  branch builds are unsigned; the validator already reports "unsigned plugin" as a warning, not an error
  (`ci.yml:205-208`), and e2e runs Grafana with the plugin allowed unsigned (as it does today for fork PRs,
  which never receive secrets).
- The repository secret `GRAFANA_ACCESS_POLICY_TOKEN` is **deleted** and recreated as an **environment
  secret** of the `release` environment (owner checklist, §6.8). Repository secrets are visible to every
  workflow run on a same-repository branch; environment secrets only to jobs that declare the environment
  and pass its protection rules.
- In `release.yml`, the token is passed through `env:` of the **single** signing step, never at job or
  workflow level, and never to a step that runs anything but `sign-plugin` from the signing manifest
  below.
- The token gets the narrowest scope Grafana offers (`plugins:write` on the plugin's access policy) and an
  expiry of at most one year; the owner rotates it and records the date in `SECURITY.md`'s maintainer
  section (no value, only the date).
- **Signing manifest.** `.github/sign/package.json` and its lockfile pin `@grafana/sign-plugin` to an exact version (today it is
  `^4.0.0` in the root `package.json`), with `ignore-scripts=true` in `.github/sign/.npmrc`, so the `sign`
  job installs only that package's tree and an ordinary dependency PR can't change what runs next to the
  token. CODEOWNERS covers it through `/.github/`.

### 6.2 Release workflow (CI-SC-06, CI-SC-07, CI-FR-04)

`release.yml` becomes six jobs; the top level is `permissions: {}` (replacing today's `read-all`). Every
job sets `cache: false` on `jdx/mise-action` and uses no `actions/cache` or `setup-*` caching, so no cache
written by a PR or branch run can reach a release job (T13). Every step that isn't a pinned marketplace
action (checkout, artifact transfer, attestation, release upload) calls a mise task (CI-NFR-04).

| Job       | Trigger and environment                                           | `permissions`                            | Steps                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| --------- | ----------------------------------------------------------------- | ---------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `verify`  | `push` of `v*` tags, or `workflow_dispatch` (dry run)             | `contents: read`                         | Checkout with `fetch-depth: 0`; `mise run release:verify` first runs `git fetch --force origin "refs/tags/$TAG:refs/tags/$TAG"` (checkout doesn't keep the annotated tag object), then `mise run release:verify` fails unless the tag is annotated, its commit is an ancestor of `origin/main`, the tag equals `v` + `package.json` `version` or an `-rc.N` prerelease of it (`v1.0.0-rc.N`; any other suffix, such as `-beta.1`, is refused), and `CHANGELOG.md` has a `## X.Y.Z` heading for the version's base (`v1.0.0-rc.1` maps to `## 1.0.0`, whatever follows the version on that line); `mise run release:notes` writes that section to `notes.md`, uploaded as an artifact for `publish`, and records its SHA-256 as a job output. Tag and version reach the task through `env:`, never interpolated into `run:` (T11).                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `sbom`    | needs `verify`                                                    | `contents: read`                         | Fresh checkout; `mise run sbom` reads only `go.mod`/`go.sum` and `pnpm-lock.yaml`/`package.json` with generators pinned in `mise.toml`; **no install, no build** (§6.5). Uploads the SBOM and records its SHA-256 as a job output.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `build`   | needs `verify`                                                    | `contents: read`                         | `mise run setup`, `build:frontend`, `build:all`, `validate` (pinned validator, §6.4); `mise run package:dist` writes `dist.tar` (tar keeps the executable bit on `gpx_*`, which artifact upload drops) and its SHA-256 as a job output. **No secrets.**                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `sign`    | needs `build`, `sbom`; `environment: release` (required reviewer) | `contents: read`                         | Fresh checkout; mise-action with `install_args: node pnpm` only; `mise run sign:install` (`pnpm install --frozen-lockfile --dir .github/sign`) installs **only** the signing manifest (§6.1); install the signing tools, **then** download `dist.tar` and the SBOM into `$RUNNER_TEMP/in/`, outside the checkout, and `mise run release:check-inputs` checks both digests against the `build` and `sbom` outputs (the tasks were checked out before the download); `mise run release:unpack` lists the tar first and refuses absolute paths, `..`, symlinks, hard links, devices and any entry outside `dist/`, then extracts into an empty `$RUNNER_TEMP/dist/` (§6.2.1); the token-bearing step runs the pinned CLI **directly**, `.github/sign/node_modules/.bin/sign-plugin --distDir "$RUNNER_TEMP/dist"`, with the token in that step's `env` only: no mise task, script or other repository-defined command runs with the token; `mise run package` renames `dist` to `yesoreyeram-entire-app/`, zips, checks `test -x` on every `gpx_*`, writes `SHA256SUMS`; upload the signed zip, `SHA256SUMS` and SBOM (retention as below) and record their SHA-256 as job outputs. **No** `id-token` or `attestations` permission, so code in this job can't mint an OIDC identity or an attestation. |
| `attest`  | needs `sign`; `environment: release`                              | `id-token: write`, `attestations: write` | No checkout and no mise: download the signed files, check them against the `sign` digests with `sha256sum`, then attest build provenance for the zip and `SHA256SUMS` and the SBOM against the zip (§6.3). It runs only the pinned attestation actions and coreutils.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `publish` | needs `verify`, `sign`, `attest`                                  | `contents: write`                        | No checkout and no mise: download the zip, `SHA256SUMS`, SBOM and `notes.md` (from `verify`); check the zip, `SHA256SUMS` and SBOM against the `sign` job's digest outputs (the same values `attest` checked), and `notes.md` against the digest `verify` records as a job output, all read as `needs.<job>.outputs.*` from these **direct** dependencies (Actions exposes outputs only from jobs listed in `needs`); an empty or missing expected digest fails the job, not only against the downloaded `SHA256SUMS`, then `sha256sum -c SHA256SUMS` (coreutils, part of the CI-NFR-04 exception, §6.11); create a **draft** GitHub release with the runner's preinstalled GitHub CLI (`gh release create "$TAG" --draft --verify-tag --notes-file notes.md <files>`, `GH_TOKEN` = the job's `GITHUB_TOKEN`, `GH_REPO` = `${{ github.repository }}` since there is no checkout to infer it from, tag passed through `env:`; no `--clobber`, so if a release for the tag already exists the step fails without changing it, and a rerun needs the owner to delete the old draft first), named after the tag with `notes.md` as the release notes. Skipped for `workflow_dispatch` runs and for `-rc.N` prerelease tags. The owner publishes the draft.                                              |

The `sign` job executes no code built from the repository and no build tooling: it runs `sign-plugin`
from its own exact-version manifest and lockfile, `zip`, `sha256sum` and the attestation actions only.
Splitting `build` from `sign` means a compromised build dependency can alter the artifact (which provenance
then records faithfully as built from this commit, T9) but can't read the signing token or forge an
attestation for a different commit; the digest checks catch an artifact swapped **between** jobs, not
one poisoned **at build time** (the build reports its own digest, T9). Attestation runs in its own `attest`
job, so neither the build nor `sign-plugin` ever holds `id-token: write`.

Phase 0 gate G2 decides whether `grafana/plugin-actions/build-plugin` (pinned by SHA) can be used with its
`attestation` input instead of hand-written steps; the RFC requires the job split above either way, so if
the action can't run signing in a separate job, the release uses the hand-written steps.

**One commit per run.** Every job checks out `ref: ${{ github.sha }}` (never a branch or a tag name
resolved later), and `verify` requires `github.ref` to be `refs/tags/<tag>` and the tag's peeled commit to
equal `github.sha`. A `workflow_dispatch` run is therefore accepted only when dispatched **on the tag
itself** (Run workflow → the tag as the ref; there is no separate `tag` input), which also satisfies the
`release` environment's `v*` rule. Dispatch is accepted **only on `-rc.N` tags** (a dispatch on a stable
`vX.Y.Z` tag fails `verify`) and **always skips the token-bearing step**, whatever gate G5 says, so a
signed stable-version zip is only ever produced by the tag push that also publishes the draft.

**Artifact retention.** Every artifact `release.yml` uploads (`dist.tar`, the SBOM, `notes.md`, the signed
or unsigned zip and `SHA256SUMS`) sets `retention-days`: 1 for `-rc.N` tag pushes and dispatch runs, 7 for
stable tag pushes (the draft release then holds the published copies).

**Dry run.** The owner pushes an annotated `-rc.N` prerelease tag of the current version on `main`
(`v1.0.0-rc.1`), or dispatches the workflow on an existing one; `verify` through `attest` run (the reviewer
still approves) and `publish` is skipped for `-rc.N` tags and dispatch runs, so CI-SC-06 is tested without
publishing. Until gate G5 shows that signing an archive whose `plugin.json` still says `1.0.0` from an
`-rc.N` run has no lasting or conflicting effect in Grafana's signing service, a dry run **skips the
token-bearing step**: `sign` still installs, unpacks, packages and checksums, and `attest` attests the
unsigned zip, so provenance and the SBOM are tested while the production signer is first used on a real
release behind the same reviewer approval.

**Toolchain before signing.** Phase 2 enables the token-bearing step only after CI-SC-05 is done for the
tools the `sign` job runs: exact `node` and `pnpm` versions and their `mise.lock` checksums enforced
(today `node = "24"` floats and there is no lockfile), so the signer never runs on an unverified Node.

#### 6.2.2 Signing guard

The token-bearing step's `if:` is the single place that enforces "dispatch never signs" and "dry runs sign
only after G5":

```yaml
if: >-
  github.event_name == 'push' &&
  startsWith(github.ref, 'refs/tags/v') &&
  (!contains(github.ref_name, '-rc.') || vars.ENTIRE_SIGN_RC_TAGS == 'true')
```

`ENTIRE_SIGN_RC_TAGS` is a repository variable, unset by default, that the owner sets only after gate G5
records that signing `-rc.N` archives is safe. A `workflow_dispatch` run fails the first clause whatever
the variable says. `check-workflows.sh` rule 6 compares the step's `if:` with this text exactly, so a
missing or weakened guard fails CI.

#### 6.2.1 Unpacking the unsigned build

A compromised build dependency controls both `dist.tar` and the digest `build` reports, so the digest
check proves only that nothing changed **between** jobs. The `sign` job therefore treats `dist.tar` as
hostile input: the checkout, mise, the signing manifest's `node_modules` and the mise tasks are all in
place before the archive is downloaded; the archive is downloaded and unpacked only under
`$RUNNER_TEMP`, never inside the checkout; the entry list is validated before extraction (regular files
and directories under `dist/` only; no absolute paths, `..`, links or special files) and extraction uses
`tar --no-same-owner --no-same-permissions` with the executable bit restored only on `gpx_*`; and
`sign-plugin` is pointed at `$RUNNER_TEMP/dist` (`--distDir`). Nothing in the unpacked tree is executed.

### 6.3 Provenance (CI-SC-06)

- `actions/attest-build-provenance` (SHA-pinned) attests the signed zip and `SHA256SUMS`;
  `actions/attest-sbom` attests the SBOM against the zip's digest.
- Attestations are signed with the workflow's OIDC identity through GitHub's Sigstore instance, so the
  signer identity is `yesoreyeram/grafana-entire-app/.github/workflows/release.yml@refs/tags/vX.Y.Z` (a `workflow_dispatch` dry run carries its dispatch ref instead).
- `docs/security/verifying-releases.md` documents `gh attestation verify` with `--repo`,
  `--signer-workflow` and `--source-ref`, `sha256sum -c SHA256SUMS`, and that Grafana verifies the plugin
  signature (`MANIFEST.txt`) at load; README links it.

### 6.4 Pinned actions, images and tools (CI-SC-01, CI-SC-04, CI-SC-05)

- **Actions.** Every `uses:` in `.github/workflows/` is `owner/repo[/path]@<40-hex SHA> # vX.Y.Z`. That
  includes first-party `actions/*`, `github/codeql-action/*` and `grafana/plugin-actions/*` (the latter's
  monorepo tags are `<action>/vX.Y.Z`, so the comment keeps the full tag). Dependabot's `github-actions`
  ecosystem updates SHA pins and their version comments. Local actions (`./…`) are exempt. A SHA matching
  the pattern is not enough: zizmor's online `impostor-commit` and `ref-version-mismatch` audits (§6.7)
  check that the commit belongs to the named repository and that the comment's tag points at it.
- **Images.** The plugin validator moves to `.github/docker/plugin-validator/Dockerfile` containing only
  `FROM grafana/plugin-validator-cli:<tag>@sha256:<digest>`; `mise run validate` builds it with
  `docker build --pull=false` after `docker pull <name>@sha256:<digest>` and runs it **without**
  `--pull=always`. A Dependabot `docker` entry (`directory: '/.github/docker/plugin-validator'`) keeps the
  digest current, so the validator tracks the catalog's rules with a lag of at most about 12 days (weekly
  schedule plus the 5-day cooldown). Scope: images that run with the repository checkout, build outputs or
  any secret. The `backend` job's database service containers and the e2e Grafana images (a version
  matrix from `e2e-version`) run with neither and are exempt; the exemption is listed in
  `docs/security/audit-exceptions.md`.
- **Tools.** `mise.toml` pins exact versions (`node = "24.x.y"`) and the repository commits `mise.lock`
  with per-platform checksums (mise's lockfile; `[settings] lockfile = true`; `experimental = true` is
  already set). CI installs with the lockfile enforced, so a downloaded tool whose bytes don't match the
  recorded checksum fails the job. `go:` tools (mage, gosec, govulncheck) are built from source and are
  covered by `go.sum`/GOSUMDB, not by `mise.lock`. Gate G3 confirms the enforcing flag in the pinned mise
  version. Dependabot can't update `mise.toml`, so a monthly `mise run tools:outdated` (a scheduled
  read-only workflow that opens an issue) keeps the pins from going stale.
- **`jdx/mise-action`** is SHA-pinned and pinned to a mise version (`version:` input).

### 6.5 SBOM (CI-SC-07)

- One CycloneDX 1.6 JSON document per release, `yesoreyeram-entire-app-X.Y.Z.cdx.json`, produced by
  `cdxgen` (reads `go.mod`/`go.sum` and a pnpm lockfile) in the `sbom` job, from the source tree only.
  "Production" npm packages are `package.json` `dependencies`; Grafana-provided externals
  (`@grafana/ui`, `@grafana/data`, `@grafana/runtime`, `react`) are listed with `scope: excluded`, since
  Grafana, not the archive, ships them. If gate G4 shows `cdxgen` misreads the pnpm 10 lockfile,
  `cyclonedx-gomod` plus `cyclonedx-cli merge` with a pnpm-aware npm generator is used instead; either way
  the generators are pinned in `mise.toml`.
- Generating it in its own job, before and apart from the build, means a compromised build dependency
  can't write an SBOM that hides itself (T9, T14).
- The SBOM lists names, versions, licences and package URLs only. `mise run sbom:check` fails if the SBOM
  lacks `github.com/grafana/grafana-plugin-sdk-go` or the frontend's direct `dependencies`, or contains
  `GITHUB_`, `RUNNER_` or home-directory paths, so an empty or leaky SBOM can't ship.

### 6.6 Least-privilege workflow tokens and secrets (CI-SC-02)

- Every workflow file has a top-level `permissions:` that is `{}` or `contents: read`; any additional
  scope is declared on the job that needs it, with a comment naming the step that uses it. Today
  `bundle-stats.yml` grants `pull-requests: write` at top level on `pull_request`, `release.yml` uses
  `read-all`, and `is-compatible.yml` and `cp-update.yml` have no top-level block: phase 1 fixes all four
  (`bundle-stats` keeps `pull-requests: write` on its job only).
- **No repository-level secrets.** A same-repository PR runs its own edited workflows with every
  repository secret, and `lint:workflows` runs the PR's copy, so it catches mistakes, not attacks. Every
  secret therefore lives in an environment limited to protected refs: the signing token in `release`
  (`v*` tags), the `cp-update` credential in `maintenance` (`main` only, required reviewer).
- `cp-update.yml` gets `permissions: {}`, loses its `schedule` (manual `workflow_dispatch` only, from
  `main`) and declares `environment: maintenance`. Its PAT is replaced by a per-run GitHub App
  installation token (`actions/create-github-app-token`, pinned) whose private key is a `maintenance`
  secret; until the App exists, a fine-grained single-repo PAT with ≤ 90-day expiry in the same
  environment (Q2). That workflow's action rewrites `.config/` by design; it is the sanctioned path for
  `.config/` changes, and nothing here changes what it does.
- `persist-credentials: false` on every `actions/checkout` (zizmor's `artipacked` audit enforces it).
- No workflow uses `pull_request_target` or `workflow_run` with a checkout of PR code. If one is ever
  needed, it needs its own RFC.

### 6.7 Workflow static analysis (CI-SC-08)

- New mise task `lint:workflows` runs `actionlint` and `zizmor --min-severity medium` (both pinned in
  `mise.toml`) **online** with the job's read-only `GITHUB_TOKEN` (`GH_TOKEN`), so the `impostor-commit`,
  `ref-version-mismatch`, `ref-confusion` and `known-vulnerable-actions` audits run; zizmor's
  `unpinned-uses` policy is set to hash-pin everything (`.github/zizmor.yml`). A repository script,
  `scripts/check-workflows.sh`, adds the rules the tools don't cover:
  1. `GRAFANA_ACCESS_POLICY_TOKEN` appears only in `release.yml`, only under the `env:` of a step in the
     job with `environment: release`; no workflow uses `toJSON(secrets)`, `secrets: inherit`, a secret
     in `with:` of a non-allow-listed action, or `${{ secrets.* }}` inside `run:`; `environment: release`
     appears in no other workflow;
  2. no `docker run` with `--pull=always`, and every image run with the checkout is digest-pinned
     (§6.4 scope);
  3. every workflow has a top-level `permissions:` key;
  4. every job in `release.yml` has `cache: false` on mise-action and no `actions/cache` or `setup-*`
     cache input (T13);
  5. every `# zizmor: ignore[...]` suppression has a row in `docs/security/audit-exceptions.md`;
  6. the token-bearing step in `release.yml` carries exactly the signing guard of §6.2.2, character for
     character; its `run:` is exactly
     `.github/sign/node_modules/.bin/sign-plugin --distDir "$RUNNER_TEMP/dist"` and its `env:` holds only
     the token; no other step references the token; and no step or job in `sign` before or including it
     sets `continue-on-error` (so a failed digest check, unpack validation or install can't be skipped).
- The CI `frontend` job gains an explicit `- run: mise run lint:workflows` step (it runs `typecheck` and
  `lint:frontend` today, not `lint`); `lint` also depends on it for local `mise run ci`.

### 6.8 Repository settings (owner checklist, CI-SC-09)

These can't be set from a pull request; phase 1 lists them in the epic and `SECURITY.md`'s maintainer
section, and the owner ticks them with the `gh api` output as evidence:

1. Create environment `release`: required reviewer = owner; deployment rule = tags matching `v*` only;
   move `GRAFANA_ACCESS_POLICY_TOKEN` into it and delete the repository secret. Create `maintenance`
   (`main` only, required reviewer) for the `cp-update` credential. Evidence:
   `gh api repos/yesoreyeram/grafana-entire-app/environments/release` and `actions/secrets` (empty).
2. A tag ruleset for `v*`: only the owner may create, update or delete; no force-push; **no bypass for
   GitHub Actions or apps**. Evidence: `gh api repos/yesoreyeram/grafana-entire-app/rulesets`.
3. Branch ruleset on `main` (and `mvp` while it is the integration branch): required status checks include
   the `frontend` job; code-owner review for `CODEOWNERS` paths. `CODEOWNERS` (added by this RFC) names
   the owner for `/.github/`, `mise.toml`, `mise.lock`, `.npmrc`, `package.json`, `pnpm-lock.yaml`,
   `go.mod`, `go.sum`, `Magefile.go` and `scripts/check-workflows.sh`: these decide what the release and
   the lint execute.
4. Actions settings: "Require actions to be pinned to a full-length commit SHA" if available (gate G1);
   default `GITHUB_TOKEN` permission "read"; "Allow GitHub Actions to create and approve pull requests"
   off.
5. Enable private vulnerability reporting and Dependabot security updates.

### 6.9 Dependabot (CI-SC-04, SEC-NFR-02)

- `cooldown: { default-days: 5 }` for `github-actions`, `gomod` and the new `docker` entry, as npm has.
- `gomod`: drop the `allow` list and add groups, SDK first because the first matching group wins:
  `groups: { sdk: { patterns: ['github.com/grafana/grafana-plugin-sdk-go'] }, go-minor-patch: { patterns: ['*'], update-types: [minor, patch] } }`.
- `docker`: `directory: '/.github/docker/plugin-validator'`, weekly.
- Security updates are not subject to cooldown (Dependabot's default), so advisories still land at once.

### 6.10 `SECURITY.md` (CI-SC-10, SEC-NFR-04)

At the repository root: supported versions (latest minor), how to report (GitHub private vulnerability
reporting; no public issues), what to include, response targets (acknowledge within 5 working days, fix or
mitigation plan within 30 days for high and critical), coordinated disclosure, the scope (the plugin, its
release pipeline and the manifest runtime; not upstream APIs reached through user manifests), and a link
to `docs/security/verifying-releases.md`. The maintainer section lists the owner checklist of §6.8 and the
signing token's rotation date.

### 6.11 Interaction with other RFCs and requirements

- No open RFC changes workflows; RFC 0007 (#73) and later runtime RFCs inherit the baseline.
- CI-FR-07 (no `#nosec`) and CI-FR-03 (validator) are kept; the validator only changes how it is pinned.
- `copilot-setup-steps.yml` must keep working for the Copilot agent: it gains SHA pins only.
- CI-NFR-04 (CI only calls mise tasks) was marked `Done` although `ci.yml` runs `pnpm exec jest`, raw
  `gosec`, raw `docker run`, and `is-compatible.yml` runs `pnpm run build`; this RFC restates it with its
  exceptions and sets it to `Partial`. This RFC adds mise tasks
  `release:verify`, `release:notes`, `release:check-inputs`, `sbom`, `sbom:check`, `validate`, `package:dist`, `sign:install`,
  `sign` (local use only; CI signs with the direct CLI call of §6.2), `package`,
  `release:unpack`, `tools:outdated`, `test:scripts` and `lint:workflows`, moves the validator `docker run` into `validate`, and states the complete list of
  exceptions in `release.yml`: pinned marketplace actions (checkout, artifacts, attestation, release
  upload, mise-action); `sha256sum` and `gh release create` in the `attest` and `publish` jobs, which have no checkout and so run
  no repository code; and the direct `sign-plugin` call (§6.2). Everything else is a mise task.
  The other raw steps are left to CI-NFR-04's owner.

## 7. Security considerations

Threat model: the assets are the signing token, the release artifacts and the trust operators place in
them, and the repository's workflows. Attackers: a compromised upstream action, image, tool or package; a
malicious or compromised PR branch in this repository (human or agent); a stolen long-lived PAT.

| #   | Threat                                                                                                                                                                                                                                           | Mitigation                                                                                                                                                                                                                                                                                                                                                                 | Requirement        |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------ |
| T1  | Build-time code from `node_modules` or the Go toolchain on a PR branch reads `GRAFANA_ACCESS_POLICY_TOKEN` and exfiltrates it.                                                                                                                   | Token removed from `ci.yml`; environment secret of `release`, available only to the `sign` job for `v*` tags after reviewer approval; passed to one step's `env`.                                                                                                                                                                                                          | CI-SC-03, CI-SC-09 |
| T2  | A repointed action tag runs attacker code with job secrets and token.                                                                                                                                                                            | SHA pins for every `uses:`; Dependabot updates with a 5-day cooldown; lint fails on tag refs.                                                                                                                                                                                                                                                                              | CI-SC-01, CI-SC-04 |
| T3  | A repointed `latest` validator image reads the mounted source and archive or tampers with the job.                                                                                                                                               | Digest-pinned base in a Dockerfile, no `--pull=always`; the build job that runs it has no secrets.                                                                                                                                                                                                                                                                         | CI-SC-04           |
| T4  | A tampered tool download (node, go, linters) during `mise install`.                                                                                                                                                                              | Exact versions and `mise.lock` checksums, enforced in CI (gate G3); `go:` tools built from source are covered by `go.sum`/GOSUMDB.                                                                                                                                                                                                                                         | CI-SC-05           |
| T5  | Anyone with write access pushes a `v*` tag and publishes a release.                                                                                                                                                                              | Tag ruleset; `release` environment approval before signing; `verify` job requires an annotated tag on `main` matching `package.json`; `publish` only creates a **draft**.                                                                                                                                                                                                  | CI-SC-06, CI-SC-09 |
| T6  | A job with `contents: write` runs untrusted build code and pushes to the repository or edits releases.                                                                                                                                           | Only `publish` has `contents: write`, and it runs no repository code; top-level `permissions: {}`/`read` everywhere.                                                                                                                                                                                                                                                       | CI-SC-02           |
| T7  | A long-lived PAT with `workflows: write` (cp-update) is stolen and used to rewrite workflows, including release.                                                                                                                                 | No repository-level secrets: the credential lives in the `maintenance` environment (`main` only, reviewer); per-run GitHub App token or a 90-day fine-grained single-repo PAT; `permissions: {}`; workflow changes need code-owner review.                                                                                                                                 | CI-SC-02, CI-SC-09 |
| T8  | Operators can't distinguish a genuine release from a hand-uploaded zip.                                                                                                                                                                          | Provenance attestation bound to `release.yml` and the tag; `SHA256SUMS`; verification doc.                                                                                                                                                                                                                                                                                 | CI-SC-06           |
| T9  | A compromised build dependency alters the artifact and the release ships it with a valid signature and provenance.                                                                                                                               | Not prevented by provenance (it records what was built); mitigated by lockfiles, cooldowns, govulncheck/osv-scanner in the validator, digest checks between jobs, and the SBOM (generated apart from the build, §6.5), which lets operators and us find affected releases quickly. Residual risk stated, not accepted silently: reproducible builds are a later idea (§4). | CI-SC-07           |
| T10 | A new workflow introduces `pull_request_target`, template injection or persisted credentials.                                                                                                                                                    | `lint:workflows` (zizmor, actionlint, script) in the required `frontend` job; code-owner review of `.github/`.                                                                                                                                                                                                                                                             | CI-SC-08           |
| T11 | Script injection through the tag name or changelog text in the release job.                                                                                                                                                                      | Tag and version passed to scripts through `env:`, never interpolated into `run:`; zizmor `template-injection` audit.                                                                                                                                                                                                                                                       | CI-SC-08           |
| T12 | The SBOM leaks build-environment data.                                                                                                                                                                                                           | Generators emit package metadata only; `sbom:check` rejects documents containing `GITHUB_`, `RUNNER_`, or home-directory paths.                                                                                                                                                                                                                                            | CI-SC-07           |
| T13 | Cache poisoning: a cache written by a PR or `main` run (mise install directory, pnpm store) is restored in a release job, so a poisoned `node` runs `sign-plugin` with the token. `mise.lock` checksums are checked at download, not on restore. | `cache: false` on mise-action and no `actions/cache`/`setup-*` caching in every `release.yml` job; `check-workflows.sh` rule 4; zizmor `cache-poisoning` audit.                                                                                                                                                                                                            | CI-SC-08, CI-SC-06 |
| T14 | A compromised build dependency writes an SBOM that hides itself, and `sign` attests it.                                                                                                                                                          | SBOM generated in its own `sbom` job from lockfiles only, no install or build; `sign` checks its digest.                                                                                                                                                                                                                                                                   | CI-SC-07           |
| T15 | A PR pins an action to a commit from a fork's network (impostor commit) or a SHA that doesn't match its version comment.                                                                                                                         | zizmor online audits `impostor-commit` and `ref-version-mismatch` with the read-only token.                                                                                                                                                                                                                                                                                | CI-SC-01, CI-SC-08 |
| T16 | A same-repository PR edits a workflow to read any repository secret (App key, PAT).                                                                                                                                                              | No repository-level secrets; environments restricted to `main` or `v*` with reviewers; CODEOWNERS on `.github/`, lockfiles and build files.                                                                                                                                                                                                                                | CI-SC-02, CI-SC-09 |
| T17 | The `sign` job unpacks an attacker-built `dist.tar` (its digest is attacker-chosen too) that overwrites the signing tools, mise tasks or checkout before the token-bearing step.                                                                 | Tools installed first; unpack only under `$RUNNER_TEMP`, outside the checkout; entry list validated (no absolute paths, `..`, links or special files; `dist/` only); nothing unpacked is executed (§6.2.1).                                                                                                                                                                | CI-SC-06           |
| T18 | A dispatch run verifies one tag while the build checks out another commit.                                                                                                                                                                       | Dispatch only on the tag ref; peeled tag commit must equal `github.sha`; every checkout uses `github.sha`.                                                                                                                                                                                                                                                                 | CI-SC-06           |

Nothing here weakens an existing control: `ignore-scripts`, frozen lockfiles, CodeQL, gosec, govulncheck,
`pnpm audit` and the validator all stay, and fork PRs still get no secrets.

## 8. UX

No product UI changes. Contributor-facing copy:

- `lint:workflows` failures print the file, line, rule and a one-line fix ("pin `actions/checkout@v7` to a
  commit SHA: `actions/checkout@<sha> # v7.x.y`").
- `docs/development.md` gains a "Changing workflows" section (pin by SHA, permissions per job, no secrets
  outside `release.yml`, run `mise run lint:workflows`).
- `docs/security/verifying-releases.md` uses copy-paste commands with the real repository and workflow
  names.

## 9. Observability

- The release run summary (`$GITHUB_STEP_SUMMARY`) lists the zip digest, the attestation URLs and the SBOM
  component count.
- No plugin metrics change. CI duration is tracked against CI-NFR-02: gate G6 records the PR pipeline's p50/p95 baseline, and phase 1 and phase 3 are done only when the p50 is at most the baseline plus 30 s (`lint:workflows` is on the `frontend` job, which is on the build's critical path). Reaching CI-NFR-02's 15-minute target itself stays with that requirement; this RFC must not move CI away from it. The release workflow is outside that budget.

## 10. Testing and docs

- `scripts/check-workflows.sh` has a test fixture directory (`scripts/testdata/workflows/`) with one bad
  workflow per rule of §6.7 (rule 1 variants: token in `ci.yml`, at job level, via `toJSON(secrets)`,
  `secrets: inherit` or `run:` interpolation, `environment: release` elsewhere; `--pull=always`; missing
  `permissions`; a release job with caching; a suppression without an exceptions row) and a good one;
  zizmor's own fixtures cover tag-pinned and impostor `uses`; `mise run test:scripts` checks each bad fixture fails with its rule and the good one passes.
- A dry run with an `-rc.N` prerelease tag of the current version exercises `verify`, `sbom`, `build`,
  `sign` (packaging; the token-bearing step only once gate G5 allows it) and `attest` before phase 2 is
  marked done; the run's attestation is verified with `gh attestation verify` and the SBOM with
  `sbom:check`. Until G5 passes, the production signing path is first proven on the first real release
  (definition of done, §13); its artifacts are kept 1 day for `-rc.N` runs.
- Docs: `SECURITY.md`, `docs/security/verifying-releases.md`, `docs/development.md` section, README link,
  `CHANGELOG.md` entry.

## 11. Alternatives

| Alternative                                                     | Why not                                                                                                                                               |
| --------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| Keep signing in `ci.yml` but only on `push` to `main`           | Still exposes the token to the full build on every merge, and merges include agent-authored changes; environment protection is the stronger boundary. |
| Pin only third-party actions, trust `actions/*` and `grafana/*` | Tag pinning of first-party actions has the same mutability; GitHub's own SHA-pin policy makes no exception; consistency makes the lint simple.        |
| Renovate instead of Dependabot                                  | Dependabot already runs here and supports SHA pins, cooldowns and groups; switching adds a new app with write access.                                 |
| Sign with GPG / cosign keys of our own                          | Grafana verifies only its own signature format; Sigstore-backed GitHub attestations add provenance without a key to manage.                           |
| OpenSSF Scorecard workflow                                      | Useful as a score, but it needs `id-token: write` and publishes results; zizmor covers the workflow checks we need. Backlog idea after phase 3.       |

## 12. Pros and cons

**Pros:** removes the single most valuable secret from PR CI; immutable references end the tag-repointing
class of attacks; operators get verifiable releases; the CI lint keeps the baseline from regressing;
closes SEC-NFR-02, SEC-NFR-04 and designs CI-FR-04.

**Cons:** SHA pins are less readable (mitigated by version comments) and produce more Dependabot PRs
(mitigated by groups and cooldowns); releases need a manual approval step; new tools (zizmor, actionlint,
`cdxgen` or the G4 fallback generators) to maintain; repository settings depend on the owner.

## 13. Rollout

| Phase | Content                                                                                                                                                                                                                                                                                                                               | Done when                                                                                                                                                                                                                                         |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0     | Gates G1–G6 (below), each with evidence in the epic.                                                                                                                                                                                                                                                                                  | Each gate has a recorded result; any "no" updates this RFC by amendment before phase 1.                                                                                                                                                           |
| 1     | **Token out of PR CI** (CI-SC-03 for `ci.yml`), SHA pins and digest-pinned validator (CI-SC-01, CI-SC-04), Dependabot changes, top-level permissions in all four workflows named in §6.6 (CI-SC-02), `cp-update` schedule removed and its credential moved to `maintenance`, `SECURITY.md` (CI-SC-10), owner checklist items 1, 4, 5. | `ci.yml` has no signing token or sign step; the repository secret is deleted; lint script passes on all workflows. The PR pipeline's p50 (G6 population) is at most the baseline plus 30 s.                                                       |
| 2     | Release workflow split, environment, provenance, SBOM, verification doc (CI-SC-06, CI-SC-07, CI-FR-04), owner checklist item 2; **prerequisite:** CI-SC-05 for `node` and `pnpm` (exact pins and enforced `mise.lock` checksums) before the token-bearing step is enabled.                                                            | A dry run with `v1.0.0-rc.1` attests a zip and SBOM that verify with `gh attestation verify`. Gate G5's result is recorded, and the token-bearing step is either exercised by the dry run (G5 allows it) or scheduled for the first real release. |
| 3     | `mise.lock` and exact versions for the remaining tools (CI-SC-05), `lint:workflows` with zizmor and actionlint required on `main` (CI-SC-08), CODEOWNERS, owner checklist item 3, cp-update token (Q2).                                                                                                                               | `mise run ci` passes from a clean checkout with the lockfile enforced; the bad-workflow fixtures fail as expected. The PR pipeline's p50 (G6 population) is at most the baseline plus 30 s.                                                       |

Phase 1 is deliberately small and first: E1 is the live exposure.

**Gates (phase 0).** Grafana's plugin-tools documentation could not be fetched while this draft was
written, so platform behaviour is a gate, not an assumption:

- **G1.** Whether GitHub's "require actions pinned to a full-length commit SHA" policy is available for
  this repository's plan; if not, CI-SC-08's script is the only enforcement (it is required either way).
- **G2.** Whether `grafana/plugin-actions/build-plugin` (current version) supports attestation and signing
  in a job separate from the build, which permissions it needs, and what it uploads; and that Grafana's
  docs (`publish-a-plugin` / sign-a-plugin and build automation pages, via
  `https://grafana.com/developers/plugin-tools/llms.txt`) still recommend `GRAFANA_ACCESS_POLICY_TOKEN`
  with `sign-plugin`. Evidence: the action's README at the pinned SHA.
- **G3.** The mise version and setting that enforce `mise.lock` checksums in CI, and that `jdx/mise-action`
  honours it.
- **G5.** Whether signing an archive from an `-rc.N` run (same `plugin.json` version as the coming
  release) is safe to repeat and doesn't conflict with signing the real release later; evidence from
  Grafana's signing docs or support. Until then dry runs skip the token-bearing step (§6.2).
- **G6.** A baseline of the PR pipeline's p50 and p95 wall-clock duration (first job start to last job
  end) over the last 20 successful `pull_request` runs of `ci.yml` on PRs targeting the integration
  branch, recorded in the epic; the same population is measured after phases 1 and 3.
- **G4.** Whether the pinned `cdxgen` reads the pnpm 10 lockfile and the Go module graph correctly
  (compare with `pnpm list --prod` and `go list -m all`); otherwise the fallback of §6.5.

**Definition of done:** every CI-SC requirement `Done` with its acceptance test; the owner checklist ticked
in the epic; one real release (not only the dry run) verified by an operator-style check from a clean
machine; `docs/requirements/security.md` SEC-NFR-02 and SEC-NFR-04 set to `Done`.

## 14. Dependencies

- Owner actions for the repository settings in §6.8 (environment, rulesets, secrets, private reporting).
- A GitHub App (optional, Q2) for `cp-update.yml`.
- No dependency on any open RFC.

## 15. Decisions on the open questions

| #   | Question                                         | Decision (stricter option on security)                                                                                                                                                                                                              |
| --- | ------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Q1  | Sign PR builds so e2e tests the signed artifact? | **No.** Signing proves nothing about a PR build and exposes the token. e2e already runs unsigned for fork PRs. Signing is tested by the release dry run once gate G5 allows it, otherwise first on the first real release behind reviewer approval. |
| Q2  | Keep the `GH_PAT_TOKEN` PAT for `cp-update.yml`? | **Replace** with a per-run GitHub App token; until the App exists, a fine-grained single-repo PAT with ≤ 90-day expiry, and the workflow stays `workflow_dispatch`-only (schedule removed) so it never runs unattended with that credential.        |
| Q3  | Publish releases automatically after signing?    | **No.** `publish` creates a draft; the owner publishes. A tag alone never makes a public release.                                                                                                                                                   |
| Q4  | Pin first-party `actions/*` too?                 | **Yes**, every `uses:` (§11).                                                                                                                                                                                                                       |
| Q5  | Fail CI on zizmor `low` findings?                | **No**, `medium` and above fail; `low` and informational are printed. Revisit after phase 3.                                                                                                                                                        |
| Q6  | Let the scheduled agents run releases?           | **No.** Agents never create `v*` tags or approve the `release` environment (added to the agents' standards).                                                                                                                                        |

## 16. Review log

| #   | Reviewer                                                                                                                               | Finding                                                                                                                                                                                                                                                                    | Resolution                                                                                                                                                                                                                                                                          |
| --- | -------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | security-architect (high)                                                                                                              | Cache poisoning: mise-action caches can carry a poisoned `node` from a branch run into the release `sign` job; checksums aren't rechecked on restore                                                                                                                       | T13; `cache: false` and no caches in every release job; script rule 4 with fixture (§6.2, §6.7, CI-SC-08)                                                                                                                                                                           |
| 2   | security-architect (high); system-design/infra (medium)                                                                                | `--offline` zizmor disables `impostor-commit`/`ref-version-mismatch`; a fork-network SHA passes the regex                                                                                                                                                                  | zizmor online with the read-only token; hash-pin policy; T15 (§6.4, §6.7, CI-SC-01)                                                                                                                                                                                                 |
| 3   | security-architect (high)                                                                                                              | Other repository secrets (App key, PAT) still reach same-repo PRs; CODEOWNERS too narrow; Q2 schedule removal only in §15                                                                                                                                                  | No repository-level secrets, `maintenance` environment; CODEOWNERS on lockfiles and build files; schedule removal in §6.6 and CI-SC-02; T16                                                                                                                                         |
| 4   | security-architect (medium)                                                                                                            | SBOM generated in the untrusted build job can hide a compromised dependency                                                                                                                                                                                                | Separate `sbom` job from lockfiles only, digest-checked in `sign`; T14 (§6.5)                                                                                                                                                                                                       |
| 5   | security-architect (medium)                                                                                                            | `sign` installs the whole devDependency tree; `@grafana/sign-plugin` is `^4.0.0`                                                                                                                                                                                           | `.github/sign/` exact-version manifest and lockfile, installed alone (§6.1, CI-SC-03)                                                                                                                                                                                               |
| 6   | security-architect (medium)                                                                                                            | Token lint bypassable via `toJSON(secrets)`, `secrets: inherit`, `with:`, `run:` interpolation, `environment: release` elsewhere                                                                                                                                           | Script rule 1 and fixtures extended (§6.7, CI-SC-03)                                                                                                                                                                                                                                |
| 7   | security-architect (low); system-design/infra (medium)                                                                                 | Evidence missed `bundle-stats.yml` top-level `pull-requests: write`, `release.yml` `read-all`, `is-compatible.yml` without top-level permissions                                                                                                                           | Added to E5/E9, §6.6 and phase 1                                                                                                                                                                                                                                                    |
| 8   | security-architect (low)                                                                                                               | Validator container doesn't receive the token; "a week behind" is ~12 days; `docker build` not provably on the pinned digest                                                                                                                                               | E1/E3 corrected; ~12 days; pull by digest and `--pull=false` (§6.4)                                                                                                                                                                                                                 |
| 9   | security-architect (low)                                                                                                               | Artifacts not verified between jobs                                                                                                                                                                                                                                        | Digest outputs from `build`/`sbom` checked in `sign`; `sha256sum -c` in `publish` (§6.2)                                                                                                                                                                                            |
| 10  | system-design/infra (high)                                                                                                             | Artifact upload drops the executable bit; `sign` must rename `dist` before zipping                                                                                                                                                                                         | `dist.tar` between jobs; `package` renames and checks `test -x gpx_*` (§6.2, CI-SC-06)                                                                                                                                                                                              |
| 11  | system-design/infra (high)                                                                                                             | The `frontend` job doesn't run `mise run lint`                                                                                                                                                                                                                             | Explicit `lint:workflows` step; acceptance checks the job log (§6.7, CI-SC-08)                                                                                                                                                                                                      |
| 12  | system-design/infra (high)                                                                                                             | Raw steps break CI-NFR-04, which is already not true                                                                                                                                                                                                                       | New mise tasks for every release step; marketplace actions named as the exception; existing gaps noted (§6.11)                                                                                                                                                                      |
| 13  | system-design/infra (high)                                                                                                             | Dry run conflicts with `verify`; checkout drops the annotated tag and can't prove ancestry                                                                                                                                                                                 | `-rc.N` prereleases accepted; `workflow_dispatch` dry run skips `publish`; `fetch-depth: 0` and explicit tag fetch (§6.2)                                                                                                                                                           |
| 14  | system-design/infra (high)                                                                                                             | `cyclonedx-npm` can't read pnpm; `syft` on a bundle finds nothing; `@grafana/ui` is an external                                                                                                                                                                            | `cdxgen` from lockfiles; production = `dependencies`; Grafana externals marked excluded; G4 reworded (§6.5)                                                                                                                                                                         |
| 15  | system-design/infra (medium)                                                                                                           | Invalid Dependabot `groups` syntax; docker directory; mise pins never refreshed                                                                                                                                                                                            | Exact YAML with SDK group first; validator directory; monthly `tools:outdated` issue (§6.4, §6.9)                                                                                                                                                                                   |
| 16  | system-design/infra (medium)                                                                                                           | "Images used by CI" includes service containers and the e2e matrix                                                                                                                                                                                                         | Scope narrowed to images run with the checkout, outputs or secrets; exemptions listed (§6.4, CI-SC-04)                                                                                                                                                                              |
| 17  | system-design/infra (low)                                                                                                              | 15-minute budget can't be shown; `go:` tools not in `mise.lock`; `cp-update` rewrites `.config/` by design; CI-SC-09 evidence not repeatable                                                                                                                               | p50 before/after in the epic; GOSUMDB covers `go:` tools (T4); `.config/` note (§6.6); `gh api` evidence (§6.8)                                                                                                                                                                     |
| 18  | rfc-consistency-reviewer                                                                                                               | 13 leftovers: phase 2 dry-run text, "offline", cyclonedx, raw steps in `sign`/`publish`, task list, fixture list, goal 4 write scopes, T12 extra clause, rc tag pushes triggering `publish`, dispatch signer ref, CI-SC-05/CI-SC-10 wording, SEC-NFR-02 and CI-FR-04 links | All fixed in revision 3 (`publish` skips `-rc.N` tags and dispatch runs)                                                                                                                                                                                                            |
| 19  | Codex (P1, [5030435657](https://github.com/yesoreyeram/grafana-entire-app/pull/97#discussion_r5030435657))                             | The digest of `dist.tar` is attacker-chosen; unpacking it unbounded could overwrite signing tools before the token step                                                                                                                                                    | §6.2.1: tools first, unpack under `$RUNNER_TEMP` after entry validation, nothing executed; T17 — revision 4                                                                                                                                                                         |
| 20  | Codex (P2, [5030435667](https://github.com/yesoreyeram/grafana-entire-app/pull/97#discussion_r5030435667))                             | Dispatch `tag` input independent of the run's commit; dispatch from `main` fails the `v*` environment rule                                                                                                                                                                 | Dispatch only on the tag ref, peeled commit = `github.sha`, every checkout at `github.sha`, no `tag` input; T18 — revision 4                                                                                                                                                        |
| 21  | Codex (P2, [5030435680](https://github.com/yesoreyeram/grafana-entire-app/pull/97#discussion_r5030435680))                             | `publish` calls a mise task without checkout or mise                                                                                                                                                                                                                       | `publish` has no checkout and runs `sha256sum -c` as a coreutils step under the stated CI-NFR-04 exception; `release:check-sums` removed — revision 4                                                                                                                               |
| 22  | Copilot (security, HIGH, PR comment [7987301114](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7987301114))   | `id-token: write` and `attestations: write` were job-wide in the same job as the signing token                                                                                                                                                                             | Separate `attest` job with only those permissions, no checkout, running only pinned attestation actions and coreutils; `sign` is `contents: read` (§6.2) — revision 5                                                                                                               |
| 23  | Copilot (security, HIGH, same comment)                                                                                                 | `build` reports its own digest, so the check detects transfer swaps only, not build-time poisoning                                                                                                                                                                         | Stated in §6.2 and CI-SC-06; build-time poisoning remains T9's residual risk, mitigated by lockfiles, cooldowns, the separate SBOM job, and the reproducible-builds backlog item (#70) — revision 5                                                                                 |
| 24  | Copilot (MEDIUM, same comment)                                                                                                         | A dispatch from `main` can't pass the `v*` environment rule                                                                                                                                                                                                                | Already fixed in revision 4 (row 20): dispatch only on the tag ref, with no `tag` input                                                                                                                                                                                             |
| 25  | Copilot (security, MEDIUM, PR comment [7987429766](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7987429766)) | The token-bearing step ran `mise run sign`, a repository-defined task that can run any command with the token                                                                                                                                                              | That step calls `.github/sign/node_modules/.bin/sign-plugin` directly; no mise task or script runs with the token; CI-SC-03 acceptance checks the step's exact command (§6.2) — revision 6                                                                                          |
| 26  | Copilot (MEDIUM, same comment)                                                                                                         | `publish` has no checkout but must write release notes from the changelog                                                                                                                                                                                                  | `verify` runs `release:notes` and uploads `notes.md`; `publish` downloads it (§6.2) — revision 6                                                                                                                                                                                    |
| 27  | Copilot (LOW, same comment)                                                                                                            | Prerelease-to-changelog mapping undefined                                                                                                                                                                                                                                  | `-rc.N` maps to the base version's `## X.Y.Z` heading; CI-SC-06 acceptance tests `v1.0.0-rc.1` against `## 1.0.0 (Unreleased)` — revision 6                                                                                                                                         |
| 28  | Copilot (LOW, same comment)                                                                                                            | CI-SC-06's verify command omitted `--source-ref`                                                                                                                                                                                                                           | Added `--source-ref refs/tags/v1.0.0-rc.1` — revision 6                                                                                                                                                                                                                             |
| 29  | Copilot (LOW, same comment)                                                                                                            | CI-NFR-04 marked `Done` although raw CI commands remain                                                                                                                                                                                                                    | CI-NFR-04 restated with the exceptions (pinned marketplace actions, coreutils in jobs without a checkout, the direct signing CLI) and set to `Partial` naming the remaining raw steps (§6.11) — revision 6                                                                          |
| 30  | Copilot (security, HIGH, PR comment [7987538580](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7987538580))   | The signer runs on Node via mise, but exact pins and `mise.lock` came in phase 3, after signing in phase 2                                                                                                                                                                 | CI-SC-05 for `node` and `pnpm` is a phase 2 prerequisite; the token-bearing step isn't enabled before it (§6.2, §13) — revision 7                                                                                                                                                   |
| 31  | Copilot (MEDIUM, same comment)                                                                                                         | `verify` accepted any prerelease while `publish` skipped only `-rc.N`                                                                                                                                                                                                      | `verify` accepts only `-rc.N` prereleases; others such as `-beta.1` are refused — revision 7                                                                                                                                                                                        |
| 32  | Copilot (security, MEDIUM, same comment)                                                                                               | Signing an RC archive with the stable `plugin.json` version may have lasting effects in Grafana's signing service                                                                                                                                                          | Gate G5; until it confirms that this is safe, dry runs skip the token-bearing step and attest the unsigned zip — revision 7                                                                                                                                                         |
| 33  | Copilot (MEDIUM, same comment)                                                                                                         | Raw `sha256sum` in `sign` and `git fetch` in `verify` fall outside the stated exception; §6.11 still said CI-NFR-04 was `Done`                                                                                                                                             | `release:check-inputs` and `release:verify` tasks; complete exceptions list for `release.yml`; §6.11 wording updated — revision 7                                                                                                                                                   |
| 34  | Copilot (LOW, same comment)                                                                                                            | "Lint adds under 30 s" doesn't establish the 15-minute budget                                                                                                                                                                                                              | Gate G6 baseline; phases 1 and 3 done only when the p50 is at most the baseline plus 30 s; the 15-minute target itself stays with CI-NFR-02 (§9) — revision 7                                                                                                                       |
| 35  | Copilot (MEDIUM, PR comment [7987655511](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7987655511))           | §10, Q1 and the phase 2 gate claimed the dry run tests signing, which G5 may forbid                                                                                                                                                                                        | §10, Q1 and phase 2 now say what the dry run exercises; phase 2 records G5's result, and the signer is otherwise first proven on the first real release — revision 8                                                                                                                |
| 36  | Copilot (security, MEDIUM, same comment)                                                                                               | A signed RC zip could stay downloadable as a workflow artifact                                                                                                                                                                                                             | `-rc.N` and dispatch artifacts are kept 1 day (7 otherwise) and never attached to a release — revision 8                                                                                                                                                                            |
| 37  | Copilot (MEDIUM, same comment)                                                                                                         | The CI budget gate was missing from the phase criteria, and G6's population was unclear                                                                                                                                                                                    | Phases 1 and 3 "Done when" include p50 ≤ baseline + 30 s; G6 measures the last 20 successful `pull_request` runs of `ci.yml` — revision 8                                                                                                                                           |
| 38  | Copilot (LOW, same comment)                                                                                                            | The draft release mechanism wasn't named                                                                                                                                                                                                                                   | `gh release create --draft --verify-tag` from the runner's preinstalled CLI, named in the CI-NFR-04 exceptions — revision 8                                                                                                                                                         |
| 39  | Codex (P2, [5030604536](https://github.com/yesoreyeram/grafana-entire-app/pull/97#discussion_r5030604536))                             | `gh release create` without a checkout can't infer the repository                                                                                                                                                                                                          | `GH_REPO: ${{ github.repository }}` set on the step (§6.2) — revision 9                                                                                                                                                                                                             |
| 40  | Copilot (security, MEDIUM, PR comment [7987770975](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7987770975)) | Once G5 passes, a dispatch on a stable tag could sign a stable-version zip that `publish` then skips                                                                                                                                                                       | Dispatch accepted only on `-rc.N` tags and always skips the token-bearing step; CI-SC-06 acceptance includes a stable-tag dispatch failing `verify` (§6.2) — revision 10                                                                                                            |
| 41  | Copilot (MEDIUM, same comment)                                                                                                         | `gh release create` lacked repository context; rerun behaviour undefined                                                                                                                                                                                                   | `GH_REPO` was already set in revision 9 (row 39); rerun: no `--clobber`, an existing release makes the step fail unchanged — revision 10                                                                                                                                            |
| 42  | Copilot (LOW, same comment)                                                                                                            | CI-NFR-04 row didn't list `gh release create`                                                                                                                                                                                                                              | Added to the row's exceptions — revision 10                                                                                                                                                                                                                                         |
| 43  | Copilot (LOW, same comment)                                                                                                            | Retention set only for `sign`'s artifacts; dispatch not covered by acceptance                                                                                                                                                                                              | Every artifact of `release.yml` has retention (1 day for `-rc.N` and dispatch, 7 for stable); CI-SC-06 covers dispatch — revision 10                                                                                                                                                |
| 44  | Copilot (security, MEDIUM, PR comment [7987889216](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7987889216)) | `publish` checked the zip only against the `SHA256SUMS` downloaded with it, so a swap after `attest` would go unnoticed                                                                                                                                                    | `publish` checks every download against the `sign` job's digest outputs, as `attest` does; CI-SC-06 acceptance: a zip changed between `attest` and `publish` fails (§6.2) — revision 11                                                                                             |
| 45  | Codex (P2, [5030696856](https://github.com/yesoreyeram/grafana-entire-app/pull/97#discussion_r5030696856))                             | `notes.md` had no digest in the `sign` outputs, so `publish` couldn't check it                                                                                                                                                                                             | `verify` records the notes digest as a job output; `publish` checks the three signed files against `sign` and the notes against `verify` (§6.2) — revision 12                                                                                                                       |
| 46  | Copilot (MEDIUM, PR comment [7987974718](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7987974718))           | `publish` needed only `attest`, so it couldn't read the `sign` (or `verify`) outputs                                                                                                                                                                                       | `publish` needs `verify`, `sign` and `attest` directly; a missing or empty expected digest fails closed (§6.2) — revision 13                                                                                                                                                        |
| 47  | Copilot (security, MEDIUM, PR comment [7988115658](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7988115658)) | The "dispatch never signs" and G5 rules had no specified step condition or lint test                                                                                                                                                                                       | §6.2.2 signing guard (`push` of a `v*` tag, and `-rc.` only when the owner sets `ENTIRE_SIGN_RC_TAGS` after G5); `check-workflows.sh` rule 6 requires that exact `if:`; fixtures with the guard missing, weakened, or reachable by dispatch fail (CI-SC-03, CI-SC-08) — revision 14 |
| 48  | Copilot (security, MEDIUM, PR comment [7988233189](https://github.com/yesoreyeram/grafana-entire-app/pull/97#issuecomment-7988233189)) | Rule 6 checked the guard but not the token step's command; `continue-on-error` could skip prerequisite checks                                                                                                                                                              | Rule 6 also requires the exact signer `run:`, an `env:` holding only the token, and no `continue-on-error` in `sign`; fixtures for each (§6.7, CI-SC-03) — revision 15                                                                                                              |
