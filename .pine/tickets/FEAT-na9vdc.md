---
id: FEAT-na9vdc
title: 'Push the first release tags: v0.1.0 image and sdk-v0.1.0 on npm'
status: doing
priority: critical
labels:
    - release
    - sdk
    - mitrachat
parent: EPIC-g2xm4b
phase: p0
created: "2026-12-06T16:14:20Z"
updated: "2026-12-07T08:08:43Z"
---

# Description

No version of KilasFlow is tagged (`git tag` is empty). There is no published image and `npm view @kilaslab/flow-sdk` answers E404. The release pipeline exists: `release.yml` publishes the image on a `v*` tag and the SDK on an `sdk-v*` tag. FEAT-3taswf is blocked only on the first tag.

Push `v0.1.0` and `sdk-v0.1.0`. Pushing a tag publishes to public registries and cannot be undone, so the owner gives the go-ahead for each tag.

# Acceptance Criteria

- [ ] The owner approved the two tags.
- [ ] `v0.1.0` is pushed and the image pulls from the registry on amd64 and arm64.
- [ ] `sdk-v0.1.0` is pushed and `npm install @kilaslab/flow-sdk` resolves in an empty project.
- [ ] FEAT-3taswf criteria 1, 5 and 7 are ticked with the run evidence. FEAT-3taswf closes after this ticket.
- [ ] The README status note no longer says that no image or package is published.

# Related Files
- .github/workflows/release.yml
- sdk/package.json
- README.md

# Dogfood 2026-12-07 (EPIC-vyjv20)

Confirmed by use: on a machine with Docker and no Go or pnpm (kilas-dev), `make build-all` fails and the only way to a running server is `make docker`, a build from source. A host developer has no source tree. This ticket is phase p0: every MitraChat-side step in MitraChat `EPIC-r9sdq1` waits for the image and the npm package. The go-ahead for the two tags is still the owner's.

# Release state (2026-12-07, after the owner's go-ahead for the two tags)

- `v0.1.0`: annotated tag on `bcf01113` (main, `ci.yml` green on that commit), pushed. Release run `47777053235`: "Publish image" succeeded (build, sign, smoke of the published image inside the run).
- Second check from kilas-dev: `docker pull ghcr.io/kilaslab/kilasflow:v0.1.0` with no login answers `unauthorized`. The package is not public yet. The owner must set the package visibility to public (GitHub, organisation `kilaslab`, Packages, `kilasflow`, Package settings); the agent token has no package scope. Until then the pull criterion is not met, and amd64 and arm64 were not checked from outside the run.
- `sdk-v0.1.0`: NOT pushed. The repository has 0 Actions secrets, so `NPM_TOKEN` is absent (organisation secrets could not be read), and `npm view @kilaslab/flow-sdk` still answers E404. The publish job would fail. The owner must do `sdk/RELEASING.md` section 2, steps (a) to (c): own the npm scope `@kilasflow`, make the granular token, store it as `NPM_TOKEN`. Then push the tag.
- Known problems that ship in `v0.1.0`: BUG-mhqdqs, FEAT-7qyqv4 (owner accepted; fix in `v0.1.1`).
- Not done yet: the post-release change (root `CHANGELOG.md` heading for 0.1.0, `README.md` lines 69 and 118, `SECURITY.md` lines 5 and 6, and the list in `sdk/RELEASING.md` section 5). Do it after the package is public and the SDK is on npm.

## Update 2026-12-07 15:20 WIB

- The owner chose the npm name `@kilaslab/flow-sdk` (not `@kilasflow/sdk`). Rename in PR #69 (51 files); open tickets, the roadmap and Pine memory use the new name. Done tickets keep the old name as history.
- The owner stored `NPM_TOKEN` as a repository secret (seen in `gh secret list` at 08:19 UTC).
- Plan (owner's choice): PR #69, CI green, merge, then `sdk-v0.1.0` on the merge commit.

## SDK released (2026-12-07 15:46 WIB)

- PR #69 merged as `ba87aef4`; `ci.yml` on main green (10 of 10 jobs).
- `sdk-v0.1.0`: annotated tag on `ba87aef4`, pushed. Release run `47782500171`: "Publish SDK" succeeded, provenance in the Sigstore log (index 4286054445).
- The registry served the package about 5 minutes after the publish ("being processed").
- Second check from kilas-dev, clean npm cache, empty project: `npm view` gives `@kilaslab/flow-sdk` 0.1.0, `latest`, Apache-2.0; `npm install` works; the root, `/server` and `/browser` subpaths import; `SDK_VERSION` is 0.1.0; `npm audit signatures` reports one verified attestation.
- Criterion 3 is met. Criterion 2 is not: the image still answers `unauthorized` to an anonymous pull (owner must set the package public).
- npm warned in the publish log that tokens that bypass 2FA are being restricted for direct publishing. Do `sdk/RELEASING.md` section 2, steps (d) and (e) (trusted publisher, then delete `NPM_TOKEN`) before the next release.
- Next: the post-release change in `sdk/RELEASING.md` section 5, plus `README.md` lines 69 and 118. Do the image statements after the image is public.

## Image public (2026-12-07 16:00 WIB)

- The owner set the `kilasflow` package public.
- Second check from kilas-dev with no registry login: `docker pull ghcr.io/kilaslab/kilasflow:v0.1.0` works; `-version` prints `v0.1.0`; the manifest list has `linux/amd64` and `linux/arm64`; `v0.1` and `latest` have the same digest (`sha256:0784578c…`). `make smoke-docker-published VERSION=v0.1.0` passed. arm64 was not run, only listed.
- Criteria 1 to 3 are met. Criterion 4 (FEAT-3taswf evidence) and criterion 5 (README) remain: the post-release docs are PR #70.

## Post-release docs (2026-12-07 16:12 WIB)

PR #70 merged. Not checked yet: CI on main for the merge commit. Next session: check it, then close this ticket and FEAT-3taswf with evidence. Owner to do: npm trusted publisher, then delete `NPM_TOKEN`; review the supported-versions policy in `SECURITY.md`. Next work not chosen yet (p1 options: BUG-mhqdqs, FEAT-7qyqv4, FEAT-2yrjm2, FEAT-vyh8r4 with FEAT-9t0bgz).
