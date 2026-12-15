---
id: FEAT-s9hn2f
title: 'Release v0.2: the image and the host SDK with the embedding work'
status: todo
priority: low
labels:
    - release
    - distribution
created: "2026-12-14T18:07:21Z"
updated: "2026-12-15T08:00:00Z"
---
# Description

v0.1.0 of the image and `@kilaslab/flow-sdk` 0.1.0 are out (tags `v0.1.0` and `sdk-v0.1.0`, built by .github/workflows/release.yml). Since then main has gained what a SaaS host needs to evaluate KilasFlow seriously: usage metering, per-tenant quotas, host metadata, run history inside the embed, and the SDK methods for all of them. None of it is installable by version yet.

Pushing the next tags is the owner's call (the version promise and the changelog), so this ticket holds the checklist and waits for that decision.

# Acceptance Criteria
- [ ] The owner picks the versions (proposed: `v0.2.0` and `sdk-v0.2.0`).
- [ ] CHANGELOG lists the host-facing additions and the migrations (000039, 000040).
- [ ] The release workflow runs from the tags; the docs' install page names the new version.

# Progress (2026-12-15)

Release prep, no versions picked and no tags pushed. `release.yml` gains
`flow-react` and `flow-vue` jobs that publish `@kilaslab/flow-react` and
`@kilaslab/flow-vue` from their own `flow-react-v*` / `flow-vue-v*` tags,
mirroring the `sdk` job (permissions, provenance, dist-tag, bootstrap token).
Before publishing, a wrapper job checks its SDK peer range admits the SDK of
its commit, that `sdk/CHANGELOG.md` has nothing under Unreleased, and that the
SDK version is on npm (`release.mjs sdk-published`), so pushing a wrapper tag
before `sdk-v*` finishes publishes nothing. The tags for v0.2.0 and the
pre-flight list are under "Releasing" in CONTRIBUTING.md; the wrapper-specific
owner setup (first-publish token, `npm trust` for both packages, tag ruleset)
is sdk/RELEASING.md section 7. Open: all three ACs are the owner's (versions,
changelog move, pushing the tags).
