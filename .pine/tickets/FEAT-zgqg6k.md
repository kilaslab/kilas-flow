---
id: FEAT-zgqg6k
title: 'Pack authoring with the image only: validate command, error with a path, all errors in one run'
status: todo
priority: medium
labels:
    - packs
    - docs
    - dogfood
parent: EPIC-vyjv20
phase: p2
created: "2026-12-07T07:57:17Z"
updated: "2026-12-07T07:57:17Z"
---

# Problem

A host developer cannot write and check a pack without the KilasFlow source tree and a Go toolchain. Found in the host dogfood of 2026-12-07, on a machine with Docker only:

1. `nodepackgen` is not in the image. The developer cannot validate a pack or make `pack.sha256`. The checksum was made with `sha256sum` by hand.
2. A pack error at boot names no location: `decode node pack: json: unknown field "type"`. The wrong key was `loadOptions.type` (the right key is `source`) in a 90-line file. A validator that names the JSON path exists (`internal/nodepack/validate.go`, used by `nodepackgen validate`), but the boot path does not use it and the image does not carry it (second check on 2026-12-07, read in code).
3. A wrong pack stops the whole server at boot. A developer who changes one pack must restart the container to see each next error.

The first-run problem (no way to start the server without Go and pnpm) is FEAT-na9vdc: a published image solves it.

# Acceptance Criteria

- [ ] The released image can validate a pack directory and write the checksum, for example `docker run … kilasflow pack validate /packs/acme`. No Go toolchain is necessary.
- [ ] A pack that fails at boot gets the same report as `nodepackgen validate`: the JSON path of the bad key and, for an unknown key, the keys that are permitted there.
- [ ] The validator reports all problems of a pack in one run, not the first only.
- [ ] `build-nodes-for-your-api.md` uses the image command, and CI runs the guide's commands.

# Related Files
- cmd/
- internal/nodepack/nodepack.go
- internal/nodepack/validate.go
- cmd/nodepackgen/
- Dockerfile
- docs/src/content/docs/guides/build-nodes-for-your-api.md
- docs/src/content/docs/reference/node-packs.md
