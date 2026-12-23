# RFC 0015: Supply-chain integrity for CI and releases (pinned actions and tools, a scoped signing token, provenance and SBOM)

| Field          | Value                                                                                                                                     |
| -------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| Status         | Draft (revision 1)                                                                                                                        |
| Author         | Entire maintainers (drafted by Claude for Sriram)                                                                                         |
| Created        | 2026-12-23                                                                                                                                |
| Area           | security, ci                                                                                                                              |
| Requirements   | [ci-release.md](../requirements/ci-release.md) `CI-SC-01`…`CI-SC-10`, all `Proposed (RFC 0015)`; designs SEC-NFR-02, SEC-NFR-04, CI-FR-04 |
| Related        | CI-FR-01, CI-FR-03, CI-FR-04, CI-FR-07, CI-NFR-04, CI-NFR-05, SEC-NFR-02, SEC-NFR-04                                                      |
| Decision owner | Repository owner                                                                                                                          |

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

| #   | Where                                                | What                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| --- | ---------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| E1  | `.github/workflows/ci.yml:171` (job `build`, `env:`) | `GRAFANA_ACCESS_POLICY_TOKEN: ${{ secrets.GRAFANA_ACCESS_POLICY_TOKEN }}` is a **job-level** env var, so it is in the environment of `pnpm install`, `mise run build:frontend` (webpack, SWC, loaders and plugins from `node_modules`), `mise run build:all` (mage, `go` toolchain downloads) and the validator container. `ci.yml` runs on `pull_request` and on pushes to `main` and `mvp`; branches pushed to this repository (RFC and requirement branches written by scheduled agents, the Copilot coding agent, Dependabot after its own secrets are configured) receive repository secrets. `ignore-scripts=true` (`.npmrc`) stops install scripts, not build-time code. Line 183 then signs PR builds. |
| E2  | all 7 workflows, 33 `uses:` lines                    | Every action is referenced by a tag. A compromised or repointed tag runs attacker code with the job's token and secrets, as in the March 2025 `tj-actions/changed-files` incident (CVE-2025-30066), where retagged versions dumped CI secrets into public logs.                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| E3  | `ci.yml:214`                                         | `docker run --pull=always grafana/plugin-validator-cli` runs whatever `latest` is at that minute, inside the job that holds the signing token (E1), with the archive and source mounted.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| E4  | `mise.toml:7-14`                                     | `node = "24"` resolves to the newest 24.x at install time; no `mise.lock`, so tool downloads (node, go, pnpm, golangci-lint, gosec, govulncheck, mage) are not checked against recorded checksums. CI-NFR-04 makes mise the single entry point, so every CI job inherits this.                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| E5  | `.github/workflows/release.yml`                      | One job with `contents: write` runs checkout, the full build and the upload; signing is commented out; no attestation, SBOM or checksum file; nothing stops a tag push by anyone with write access from publishing.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| E6  | `.github/workflows/cp-update.yml`                    | No `permissions:` block (the job gets the repository's default `GITHUB_TOKEN` permissions) and a long-lived PAT (`GH_PAT_TOKEN`) with `contents`, `pull requests` **and `workflows`** write, passed to a tag-pinned third-party action on a schedule. A PAT with `workflows: write` can rewrite every workflow in this RFC.                                                                                                                                                                                                                                                                                                                                                                                    |
| E7  | `.github/dependabot.yml`                             | npm updates have a 5-day `cooldown`; `github-actions` and `gomod` have none. `gomod` version updates are limited by `allow` to `grafana-plugin-sdk-go`, so every other Go module (database drivers, `x/net`, OpenTelemetry) is only updated when an advisory triggers a security update. No `docker` ecosystem.                                                                                                                                                                                                                                                                                                                                                                                                |
| E8  | repository root                                      | No `SECURITY.md` (SEC-NFR-04, P1 Todo); no documented way for an operator to verify a release.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| E9  | CI                                                   | Nothing checks workflows themselves: a new workflow with `pull_request_target`, an unpinned action, `${{ github.event.* }}` interpolated into `run:`, or missing `permissions` would pass review unnoticed.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |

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
4. Every workflow and job holds the least `GITHUB_TOKEN` permissions it needs; write scopes exist only in
   the release publish job (E5, E6).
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
   then a `sign` job in the `release` environment waits for the owner's approval, signs, attests and hands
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
  workflow level, and never to a step that runs code from `node_modules` other than `@grafana/sign-plugin`
  itself, which is pinned in `pnpm-lock.yaml` and already a devDependency.
- The token gets the narrowest scope Grafana offers (`plugins:write` on the plugin's access policy) and an
  expiry of at most one year; the owner rotates it and records the date in `SECURITY.md`'s maintainer
  section (no value, only the date).

### 6.2 Release workflow (CI-SC-06, CI-SC-07, CI-FR-04)

`release.yml` becomes four jobs; the top level is `permissions: {}`.

| Job       | Trigger and environment                                   | `permissions`                                              | Steps                                                                                                                                                                                                                                                                                                                                        |
| --------- | --------------------------------------------------------- | ---------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `verify`  | `push` of `v*` tags                                       | `contents: read`                                           | Check out with `persist-credentials: false`; fail unless the tag is annotated, points at a commit on `main`, and equals `v` + `package.json` `version`; fail unless `CHANGELOG.md` has a section for the version.                                                                                                                            |
| `build`   | needs `verify`                                            | `contents: read`                                           | `mise run setup`, `mise run build:frontend`, `mise run build:all`; run the pinned validator (§6.4); generate the SBOM (§6.5); upload `dist/` and the SBOM as a workflow artifact. **No secrets.**                                                                                                                                            |
| `sign`    | needs `build`; `environment: release` (required reviewer) | `contents: read`, `id-token: write`, `attestations: write` | Check out (`persist-credentials: false`); `pnpm install --frozen-lockfile` (install scripts stay disabled, so nothing in `node_modules` runs at install); download the build artifact; run only `pnpm exec sign-plugin` with the token in **that step's** `env`; zip; write `SHA256SUMS`; attest provenance for the zip and the SBOM (§6.3). |
| `publish` | needs `sign`                                              | `contents: write`                                          | Download the signed zip, `SHA256SUMS` and SBOM; create a **draft** GitHub release named after the tag with the changelog section as notes. The owner publishes the draft.                                                                                                                                                                    |

The `sign` job executes no code built from the repository and no build tooling: it runs `sign-plugin`
(pinned in `pnpm-lock.yaml`) and its own dependency tree, `zip`, `sha256sum` and the attestation actions
only. Splitting `build` from `sign` means a compromised build
dependency can alter the artifact (which provenance then records faithfully as built from this commit) but
can't read the signing token or forge an attestation for a different commit.

Phase 0 gate G2 decides whether `grafana/plugin-actions/build-plugin` (pinned by SHA) can be used with its
`attestation` input instead of hand-written steps; the RFC requires the job split above either way, so if
the action can't run signing in a separate job, the release uses the hand-written steps.

### 6.3 Provenance (CI-SC-06)

- `actions/attest-build-provenance` (SHA-pinned) attests the signed zip and `SHA256SUMS`;
  `actions/attest-sbom` attests the SBOM against the zip's digest.
- Attestations are signed with the workflow's OIDC identity through GitHub's Sigstore instance, so the
  signer identity is `yesoreyeram/grafana-entire-app/.github/workflows/release.yml@refs/tags/vX.Y.Z`.
- `docs/security/verifying-releases.md` documents `gh attestation verify` with `--repo`,
  `--signer-workflow` and `--source-ref`, `sha256sum -c SHA256SUMS`, and that Grafana verifies the plugin
  signature (`MANIFEST.txt`) at load; README links it.

### 6.4 Pinned actions, images and tools (CI-SC-01, CI-SC-04, CI-SC-05)

- **Actions.** Every `uses:` in `.github/workflows/` is `owner/repo[/path]@<40-hex SHA> # vX.Y.Z`. That
  includes first-party `actions/*`, `github/codeql-action/*` and `grafana/plugin-actions/*` (the latter's
  monorepo tags are `<action>/vX.Y.Z`, so the comment keeps the full tag). Dependabot's `github-actions`
  ecosystem updates SHA pins and their version comments. Local actions (`./…`) are exempt.
- **Images.** The plugin validator moves to `.github/docker/plugin-validator/Dockerfile` containing only
  `FROM grafana/plugin-validator-cli:<tag>@sha256:<digest>`; CI builds it with
  `docker build -q` (no network beyond the pinned base) and runs it **without** `--pull=always`. A
  Dependabot `docker` entry for that directory keeps the digest current, so the validator still tracks the
  catalog's rules, a week behind at most.
- **Tools.** `mise.toml` pins exact versions (`node = "24.x.y"`) and the repository commits `mise.lock`
  with per-platform checksums (mise's lockfile; `[settings] lockfile = true`). CI installs with the
  lockfile enforced, so a tool whose download doesn't match the recorded checksum fails the job. Gate G3
  confirms the flag that makes mise fail on a mismatch or a missing entry in the pinned mise version.
- **`jdx/mise-action`** is SHA-pinned and pinned to a mise version (`version:` input) with its
  `install_args`/checksum input where the action supports one (G3).

### 6.5 SBOM (CI-SC-07)

- One CycloneDX 1.6 JSON document per release, `yesoreyeram-entire-app-X.Y.Z.cdx.json`, merging the Go
  module graph of the backend binary (`cyclonedx-gomod app -main pkg -json`, run on the same module graph
  the mage build uses) and the **production** npm dependency tree that ends up in the frontend bundle
  (`@cyclonedx/cyclonedx-npm --omit dev` against `pnpm-lock.yaml`, or `syft` scanning `dist/` if gate G4
  shows the npm tool can't read a pnpm lockfile).
- Both generators are pinned in `mise.toml` (Go tools via `go:` entries like gosec today; the npm tool as
  a devDependency with `ignore-scripts=true` still in force) and run as `mise run sbom`.
- The SBOM never includes environment variables, paths of the build machine or secret values; it lists
  names, versions, licences and package URLs only. A test in `lint:workflows`' sibling task
  (`mise run sbom:check`) fails if the SBOM lacks `github.com/grafana/grafana-plugin-sdk-go` or
  `@grafana/ui`, so an empty SBOM can't ship.

### 6.6 Least-privilege workflow tokens (CI-SC-02)

- Every workflow file has a top-level `permissions:` that is `{}` or `contents: read`; any additional
  scope is declared on the job that needs it, with a comment naming the step that uses it.
- `cp-update.yml` gets `permissions: {}` (its action uses the PAT, not `GITHUB_TOKEN`). The PAT is
  replaced by a fine-grained token restricted to this repository with an expiry of at most 90 days, or
  preferably a GitHub App installation token minted per run (`actions/create-github-app-token`, pinned),
  so no long-lived credential with `workflows: write` exists (owner decision Q2; stricter option chosen).
- `persist-credentials: false` on every `actions/checkout` (already true in most jobs; CI-SC-08's zizmor
  `artipacked` audit enforces it).
- No workflow uses `pull_request_target` or `workflow_run` with a checkout of PR code. If one is ever
  needed, it needs its own RFC.

### 6.7 Workflow static analysis (CI-SC-08)

- New mise task `lint:workflows` runs `actionlint` and `zizmor --min-severity medium .github/workflows`
  (both pinned in `mise.toml`), plus a repository script `scripts/check-workflows.sh` for the rules the
  tools don't cover:
  1. `GRAFANA_ACCESS_POLICY_TOKEN` appears only in `release.yml`, only under the `env:` of a step in the
     job with `environment: release`;
  2. every `uses:` matches the SHA-pin pattern, with a version comment;
  3. no `docker run` with `--pull=always` or an image without `@sha256:`;
  4. every workflow has a top-level `permissions:` key.
- `lint` depends on `lint:workflows`, so `mise run ci` and the existing CI `frontend` job run it with no new
  job (keeps CI-NFR-02's 15-minute budget). zizmor runs offline (`--offline`), so it needs no token.
- zizmor findings that are accepted are suppressed with an inline `# zizmor: ignore[<rule>]` comment
  **and** a row in `docs/security/audit-exceptions.md` (the existing exceptions file) giving the reason;
  the script fails if a suppression has no row.

### 6.8 Repository settings (owner checklist, CI-SC-09)

These can't be set from a pull request; phase 1 lists them in the epic and `SECURITY.md`'s maintainer
section, and the owner ticks them:

1. Create environment `release`: required reviewer = owner; deployment rule = tags matching `v*` only;
   move `GRAFANA_ACCESS_POLICY_TOKEN` into it and delete the repository secret.
2. A tag ruleset for `v*`: only the owner (or a release team) may create, update or delete; no force-push.
3. Branch ruleset on `main` (and `mvp` while it is the integration branch): required status checks include
   `lint:workflows`; changes to `.github/workflows/**` require a code-owner review (`CODEOWNERS` entry
   `/.github/ @yesoreyeram`, added by this RFC).
4. Actions settings: "Require actions to be pinned to a full-length commit SHA" (GitHub's org/repo policy,
   if available on the plan, gate G1); default `GITHUB_TOKEN` permission "read"; "Allow GitHub Actions to
   create and approve pull requests" off.
5. Enable private vulnerability reporting and Dependabot security updates.

### 6.9 Dependabot (CI-SC-04, SEC-NFR-02)

- `cooldown: default-days: 5` for `github-actions`, `gomod` and the new `docker` entry, as npm has.
- `gomod`: drop the `allow` list; group minor and patch updates (`groups: go-minor-patch`) so all modules
  are updated weekly without a PR per module. `grafana-plugin-sdk-go` keeps its own group.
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

## 7. Security considerations

Threat model: the assets are the signing token, the release artifacts and the trust operators place in
them, and the repository's workflows. Attackers: a compromised upstream action, image, tool or package; a
malicious or compromised PR branch in this repository (human or agent); a stolen long-lived PAT.

| #   | Threat                                                                                                                         | Mitigation                                                                                                                                                                                                                                                                                              | Requirement        |
| --- | ------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------ |
| T1  | Build-time code from `node_modules` or the Go toolchain on a PR branch reads `GRAFANA_ACCESS_POLICY_TOKEN` and exfiltrates it. | Token removed from `ci.yml`; environment secret of `release`, available only to the `sign` job for `v*` tags after reviewer approval; passed to one step's `env`.                                                                                                                                       | CI-SC-03, CI-SC-09 |
| T2  | A repointed action tag runs attacker code with job secrets and token.                                                          | SHA pins for every `uses:`; Dependabot updates with a 5-day cooldown; lint fails on tag refs.                                                                                                                                                                                                           | CI-SC-01, CI-SC-04 |
| T3  | A repointed `latest` validator image reads the mounted source and archive or tampers with the job.                             | Digest-pinned base in a Dockerfile, no `--pull=always`; the build job that runs it has no secrets.                                                                                                                                                                                                      | CI-SC-04           |
| T4  | A tampered tool download (node, go, linters) during `mise install`.                                                            | Exact versions and `mise.lock` checksums, enforced in CI (gate G3).                                                                                                                                                                                                                                     | CI-SC-05           |
| T5  | Anyone with write access pushes a `v*` tag and publishes a release.                                                            | Tag ruleset; `release` environment approval before signing; `verify` job requires an annotated tag on `main` matching `package.json`; `publish` only creates a **draft**.                                                                                                                               | CI-SC-06, CI-SC-09 |
| T6  | A job with `contents: write` runs untrusted build code and pushes to the repository or edits releases.                         | Only `publish` has `contents: write`, and it runs no repository code; top-level `permissions: {}`/`read` everywhere.                                                                                                                                                                                    | CI-SC-02           |
| T7  | A long-lived PAT with `workflows: write` (cp-update) is stolen and used to rewrite workflows, including release.               | Per-run GitHub App token or a 90-day fine-grained single-repo PAT; `permissions: {}`; workflow changes need code-owner review.                                                                                                                                                                          | CI-SC-02, CI-SC-09 |
| T8  | Operators can't distinguish a genuine release from a hand-uploaded zip.                                                        | Provenance attestation bound to `release.yml` and the tag; `SHA256SUMS`; verification doc.                                                                                                                                                                                                              | CI-SC-06           |
| T9  | A compromised build dependency alters the artifact and the release ships it with a valid signature and provenance.             | Not prevented by provenance (it records what was built); mitigated by lockfiles, cooldowns, govulncheck/osv-scanner in the validator, and the SBOM, which lets operators and us find affected releases quickly. Residual risk stated, not accepted silently: reproducible builds are a later idea (§4). | CI-SC-07           |
| T10 | A new workflow introduces `pull_request_target`, template injection or persisted credentials.                                  | `lint:workflows` (zizmor, actionlint, script) in the required `frontend` job; code-owner review of `.github/`.                                                                                                                                                                                          | CI-SC-08           |
| T11 | Script injection through the tag name or changelog text in the release job.                                                    | Tag and version passed to scripts through `env:`, never interpolated into `run:`; zizmor `template-injection` audit.                                                                                                                                                                                    | CI-SC-08           |
| T12 | The SBOM leaks build-environment data.                                                                                         | Generators emit package metadata only; `sbom:check` rejects documents containing `GITHUB_`, `RUNNER_`, home paths or any value matching a configured secret name.                                                                                                                                       | CI-SC-07           |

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
- No plugin metrics change. CI duration is tracked against CI-NFR-02; `lint:workflows` must add under 30 s.

## 10. Testing and docs

- `scripts/check-workflows.sh` has a test fixture directory (`scripts/testdata/workflows/`) with one bad
  workflow per rule (token in `ci.yml`, tag-pinned `uses`, `--pull=always`, missing `permissions`) and a
  good one; `mise run test:scripts` checks each bad fixture fails with its rule and the good one passes.
- A dry-run release on a fork or a `v0.0.0-rc.N` tag exercises the four jobs end to end before phase 2 is
  marked done; the run's attestation is verified with `gh attestation verify` and the SBOM with
  `sbom:check`.
- Docs: `SECURITY.md`, `docs/security/verifying-releases.md`, `docs/development.md` section, README link,
  `CHANGELOG.md` entry.

## 11. Alternatives

| Alternative                                                     | Why not                                                                                                                                                 |
| --------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Keep signing in `ci.yml` but only on `push` to `main`           | Still exposes the token to the full build on every merge, and merges include agent-authored changes; environment protection is the stronger boundary.   |
| Pin only third-party actions, trust `actions/*` and `grafana/*` | Tag pinning of first-party actions has the same mutability; GitHub's own SHA-pin policy makes no exception; consistency makes the lint simple.          |
| Renovate instead of Dependabot                                  | Dependabot already runs here and supports SHA pins, cooldowns and groups; switching adds a new app with write access.                                   |
| Sign with GPG / cosign keys of our own                          | Grafana verifies only its own signature format; Sigstore-backed GitHub attestations add provenance without a key to manage.                             |
| OpenSSF Scorecard workflow                                      | Useful as a score, but it needs `id-token: write` and publishes results; zizmor covers the workflow checks we need offline. Backlog idea after phase 3. |

## 12. Pros and cons

**Pros:** removes the single most valuable secret from PR CI; immutable references end the tag-repointing
class of attacks; operators get verifiable releases; the CI lint keeps the baseline from regressing;
closes SEC-NFR-02, SEC-NFR-04 and designs CI-FR-04.

**Cons:** SHA pins are less readable (mitigated by version comments) and produce more Dependabot PRs
(mitigated by groups and cooldowns); releases need a manual approval step; new tools (zizmor, actionlint,
cyclonedx generators) to maintain; repository settings depend on the owner.

## 13. Rollout

| Phase | Content                                                                                                                                                                                                                   | Done when                                                                                                          |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| 0     | Gates G1–G4 (below), each with evidence in the epic.                                                                                                                                                                      | Each gate has a recorded result; any "no" updates this RFC by amendment before phase 1.                            |
| 1     | **Token out of PR CI** (CI-SC-03 for `ci.yml`), SHA pins and digest-pinned validator (CI-SC-01, CI-SC-04), Dependabot changes, top-level permissions (CI-SC-02), `SECURITY.md` (CI-SC-10), owner checklist items 1, 4, 5. | `ci.yml` has no signing token or sign step; the repository secret is deleted; lint script passes on all workflows. |
| 2     | Release workflow split, environment, provenance, SBOM, verification doc (CI-SC-06, CI-SC-07, CI-FR-04), owner checklist item 2.                                                                                           | A `v0.0.0-rc.1` dry run produces a draft release whose zip and SBOM verify with `gh attestation verify`.           |
| 3     | `mise.lock` and exact tool versions (CI-SC-05), `lint:workflows` with zizmor and actionlint required on `main` (CI-SC-08), CODEOWNERS, owner checklist item 3, cp-update token (Q2).                                      | `mise run ci` passes from a clean checkout with the lockfile enforced; the bad-workflow fixtures fail as expected. |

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
- **G4.** Whether `@cyclonedx/cyclonedx-npm` reads a pnpm 10 lockfile or `node_modules` layout; otherwise
  `syft` on `dist/` (pinned) is used.

**Definition of done:** every CI-SC requirement `Done` with its acceptance test; the owner checklist ticked
in the epic; one real release (not only the dry run) verified by an operator-style check from a clean
machine; `docs/requirements/security.md` SEC-NFR-02 and SEC-NFR-04 set to `Done`.

## 14. Dependencies

- Owner actions for the repository settings in §6.8 (environment, rulesets, secrets, private reporting).
- A GitHub App (optional, Q2) for `cp-update.yml`.
- No dependency on any open RFC.

## 15. Decisions on the open questions

| #   | Question                                         | Decision (stricter option on security)                                                                                                                                                                                                       |
| --- | ------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Q1  | Sign PR builds so e2e tests the signed artifact? | **No.** Signing proves nothing about a PR build and exposes the token. e2e already runs unsigned for fork PRs; the release dry run tests signing.                                                                                            |
| Q2  | Keep the `GH_PAT_TOKEN` PAT for `cp-update.yml`? | **Replace** with a per-run GitHub App token; until the App exists, a fine-grained single-repo PAT with ≤ 90-day expiry, and the workflow stays `workflow_dispatch`-only (schedule removed) so it never runs unattended with that credential. |
| Q3  | Publish releases automatically after signing?    | **No.** `publish` creates a draft; the owner publishes. A tag alone never makes a public release.                                                                                                                                            |
| Q4  | Pin first-party `actions/*` too?                 | **Yes**, every `uses:` (§11).                                                                                                                                                                                                                |
| Q5  | Fail CI on zizmor `low` findings?                | **No**, `medium` and above fail; `low` and informational are printed. Revisit after phase 3.                                                                                                                                                 |
| Q6  | Let the scheduled agents run releases?           | **No.** Agents never create `v*` tags or approve the `release` environment (added to the agents' standards).                                                                                                                                 |

## 16. Review log

| #   | Reviewer | Finding | Resolution |
| --- | -------- | ------- | ---------- |
