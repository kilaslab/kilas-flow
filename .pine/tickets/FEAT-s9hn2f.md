---
id: FEAT-s9hn2f
title: 'Release v0.2: the image and the host SDK with the embedding work'
status: todo
priority: low
labels:
    - release
    - distribution
created: "2026-12-14T18:07:21Z"
updated: "2026-12-22T05:30:00Z"
---
# Description

v0.1.0 of the image and `@kilaslab/flow-sdk` 0.1.0 are out (tags `v0.1.0` and `sdk-v0.1.0`, built by .github/workflows/release.yml). Since then main has gained what a SaaS host needs to evaluate KilasFlow seriously: usage metering, per-tenant quotas, host metadata, run history inside the embed, and the SDK methods for all of them. None of it is installable by version yet.

Pushing the next tags is the owner's call (the version promise and the changelog), so this ticket holds the checklist and waits for that decision.

# Acceptance Criteria
- [ ] The owner picks the versions (proposed: `v0.2.0` and `sdk-v0.2.0`).
- [x] CHANGELOG lists the host-facing additions and the migrations (000039, 000040).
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

# Progress (2026-12-15, upgrade notes)

The CHANGELOG's `[Unreleased]` now opens with `### Upgrading from 0.1.0`: the
migration range 000039 to 000052 and one line per change that asks something
of an operator or a host, linking a new "Upgrading from 0.1.0 to 0.2.0"
section of docs/src/content/docs/operate/upgrades.md, which lists every
migration with what it does, how boot applies them and how to roll back, a
breaking-change checklist with an action per line, the SDK and wrapper notes
and the four tags. The host-facing additions were already under Added
(usage metering with 000039, host metadata with 000040, run history, tenant
limits), so that criterion is ticked. #277 (stricter required-field checks)
is not on main yet and is left as a `TODO(#277)` comment in both files. Still
the owner's: picking the versions, moving `[Unreleased]` under `[0.2.0]`
(and the SDK changelogs under `## 0.2.0`), pushing the tags, and the install
page's version.

# Progress (2026-12-16)

Pre-flight done in one commit on `main` (chore/release-0.2.0): `@kilaslab/flow-sdk`, `@kilaslab/flow-react`, `@kilaslab/flow-vue` and the new `@kilaslab/flow-svelte` are `0.2.0` with SDK peer `^0.2.0`; the root CHANGELOG's `[Unreleased]` is `[0.2.0] - 2026-12-16`; the package changelogs have `## 0.2.0`; the install, embed-quickstart and deploy guides name `v0.2.0` (#289). Every release gate passes locally. Still the owner's: pushing the tags `v0.2.0`, `sdk-v0.2.0`, then `flow-react-v0.2.0`, `flow-vue-v0.2.0`, `flow-svelte-v0.2.0` (CONTRIBUTING "Releasing"), and the `NPM_TOKEN` bootstrap secret for the three wrappers' first publish.

# Progress (2026-12-22)

Waits for the owner to push the tags. Checked today: the only tags are `v0.1.0`
and `sdk-v0.1.0`, the registry has no `v0.2.0` image, npm has `@kilaslab/flow-sdk`
0.1.0 only, and the three wrappers are not on npm.

- The docs no longer have to change on release day. The install page builds the
  checkout first and shows how to run any release, so the last criterion's "the
  install page names the new version" is now only the optional bump of the example
  version listed under "Releasing" in CONTRIBUTING.md.
- The 16 December pre-flight has gone stale: `main` moved on. Before tagging,
  move `[Unreleased]` into `[0.2.0]` in the root CHANGELOG, and the
  `## Unreleased` bullets of the SDK and the three wrappers under their
  `## 0.2.0`. `release.mjs facts` passes for `sdk-v0.2.0` today and refuses all
  three wrapper tags, because `sdk/CHANGELOG.md` has 5 bullets under Unreleased.
