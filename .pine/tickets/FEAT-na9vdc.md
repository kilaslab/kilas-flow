---
id: FEAT-na9vdc
title: 'Push the first release tags: v0.1.0 image and sdk-v0.1.0 on npm'
status: todo
priority: critical
labels:
    - release
    - sdk
    - mitrachat
parent: EPIC-g2xm4b
phase: p0
created: "2026-12-06T16:14:20Z"
updated: "2026-12-07T07:57:33Z"
---

# Description

No version of KilasFlow is tagged (`git tag` is empty). There is no published image and `npm view @kilasflow/sdk` answers E404. The release pipeline exists: `release.yml` publishes the image on a `v*` tag and the SDK on an `sdk-v*` tag. FEAT-3taswf is blocked only on the first tag.

Push `v0.1.0` and `sdk-v0.1.0`. Pushing a tag publishes to public registries and cannot be undone, so the owner gives the go-ahead for each tag.

# Acceptance Criteria

- [ ] The owner approved the two tags.
- [ ] `v0.1.0` is pushed and the image pulls from the registry on amd64 and arm64.
- [ ] `sdk-v0.1.0` is pushed and `npm install @kilasflow/sdk` resolves in an empty project.
- [ ] FEAT-3taswf criteria 1, 5 and 7 are ticked with the run evidence. FEAT-3taswf closes after this ticket.
- [ ] The README status note no longer says that no image or package is published.

# Related Files
- .github/workflows/release.yml
- sdk/package.json
- README.md

# Dogfood 2026-12-07 (EPIC-vyjv20)

Confirmed by use: on a machine with Docker and no Go or pnpm (kilas-dev), `make build-all` fails and the only way to a running server is `make docker`, a build from source. A host developer has no source tree. This ticket is phase p0: every MitraChat-side step in MitraChat `EPIC-r9sdq1` waits for the image and the npm package. The go-ahead for the two tags is still the owner's.
