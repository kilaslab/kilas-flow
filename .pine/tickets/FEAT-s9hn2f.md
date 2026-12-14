---
id: FEAT-s9hn2f
title: 'First tagged release: v0.2 of the binary, the container image and the SDK'
status: todo
priority: low
labels:
    - release
    - distribution
created: "2026-12-14T18:07:21Z"
updated: "2026-12-14T18:07:21Z"
---
# Description

The repository has never cut a release, so a SaaS team evaluating KilasFlow has to build from source and cannot pin a version. Everything needed for a first release is in main: the single binary, the cross-built image job, the host SDK, the documentation site.

Tagging, GitHub Releases and publishing to npm and a container registry are the owner's call (accounts, names and the version promise), so this ticket holds the checklist and waits for that decision.

# Acceptance Criteria
- [ ] The owner picks the version, the npm scope and the image registry.
- [ ] A release workflow builds the binaries and the image from a tag and attaches checksums.
- [ ] `@kilaslab/flow-sdk` is published with provenance from CI, not from a laptop.
- [ ] The docs' install page names the released version.
