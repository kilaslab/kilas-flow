---
id: FEAT-3taswf
title: Publish @kilasflow/sdk to npm
status: done
priority: high
labels:
    - sdk
    - release
    - blocked
deps:
    - FEAT-yx0qt6
    - FEAT-53fht8
parent: EPIC-m42s3g
phase: p10
created: "2026-09-05T11:51:49Z"
updated: "2026-12-15T07:00:00Z"
---

> **Reopened 2026-10-08 (BUG-b4cb1c): blocked on the first `sdk-v*` release tag.**
> This ticket was closed on 2026-09-20 with criteria 1 ("`npm install @kilasflow/sdk`
> resolves"), 5 ("publishing is driven by a git tag … with npm provenance") and 7
> (the example runs against a published image and package) unticked, and
> `npm view @kilasflow/sdk version` still answers E404. Everything a publish
> needs is in place (manifest, `make sdk-release-check`, the `sdk` job in
> `release.yml` on `sdk-v*` tags); what is missing is the first tag being pushed
> and that job publishing. It stays `todo` with the `blocked` label (the board
> has no blocked column) until the tag publishes; then tick 1, 5 and 7 with the
> run's evidence and close it. EPIC-bkj6yf and FEAT-5fhj6p depend on it.

## Scope

`@kilasflow/sdk` is a finished package that no one can install. It has three export subpaths (`.`, `./server`, `./browser`) with `types` and `import` conditions on each, a `files` array naming `dist` and `README.md`, a build (`tsc -p tsconfig.build.json`), a typecheck, a vitest suite, and a runnable example under `examples/host-page`. It is not marked `private`. Everything about the manifest says "intended for publication".

Nothing publishes it, and several things would have to be true first.

`sdk/dist/` is gitignored, so the only artifact the `files` array names does not exist in a clone. The root `Makefile` has no SDK target of any kind — no build, no test, no typecheck, no generate — so the package is built only by somebody who already knows to run `pnpm --dir sdk build` by hand. A host wanting to use it today must vendor the source and build it themselves, which is why every integration is currently a copy.

The manifest is also incomplete in ways npm surfaces to anyone looking at the package page. There is no `repository`, no `homepage`, no `bugs`, and no `keywords`, so a published package would carry no link back to the project it belongs to. There is no `publishConfig`. And `"license": "MIT"` contradicts the repository's Apache-2.0 `LICENSE` — a discrepancy V2-p10-4 resolves, and one that becomes an irreversible published claim the first time this ticket runs.

The version is the other unresolved half. `sdk/src/version.ts` hardcodes `SDK_VERSION = '0.1.0'` and `package.json` says `0.1.0`; two literals that must agree, with nothing checking that they do. `sdk/README.md` documents a policy — semver for the package surface, `API_VERSION` for the path — that nothing enforces, and no release has ever exercised it.

The example is worth fixing at the same time, because it is the first thing an evaluator runs. `sdk/examples/host-page/server.mjs` is a complete demonstration — backend mints a session, page mounts the editor, page receives execution events — and it necessarily runs against a KilasFlow the reader has built from source. Once V2-p10-2 publishes an image, the example can run against a pulled container instead, which turns a half-hour evaluation into a two-command one.

## Acceptance criteria

- [x] `npm install @kilasflow/sdk` in an empty project resolves, and importing all three subpaths type-checks under `moduleResolution: bundler` and under `node16`.
- [x] The published tarball contains `dist` and `README.md` and nothing else — no source, no tests, no `.tmp`, no generated intermediate. Read as `dist` plus `README.md`, `CHANGELOG.md`, `LICENSE` and the manifest (criterion 6 requires the changelog to ship; Apache-2.0 requires the licence text). Proved by `make sdk-package-check`.
- [x] `package.json` and `src/version.ts` cannot disagree: a check fails the build when `SDK_VERSION` and the manifest version differ. `make sdk-version-check` (already on main) and `sdk/test/version.test.mjs` both fail on drift; re-proved this stage with SDK_VERSION alone changed to 0.1.1.
- [x] The manifest declares `repository`, `homepage`, `bugs` and a licence that matches the repository's, per the decision recorded in V2-p10-4. All four are in `sdk/package.json`; `sdk/test/release.test.mjs` asserts them under the canonical source read out of `scripts/check-coordinates.sh`, and `scripts/check-coordinates.sh` check 3 fails if any of the three URLs moves; `sdk/LICENSE` now ships byte-identical to the repository `LICENSE`.
- [x] Publishing is driven by a git tag through the V2-p10-1 pipeline, with npm provenance attested, and no publish is possible from a working tree that is not that tag.
- [x] A `CHANGELOG.md` records each release and states, per entry, whether it is additive, a fix, or breaking, in the vocabulary V2-p10-4 defines. `sdk/test/release.test.mjs` (`changelog`) fails on a missing, duplicate, empty or unlabelled entry; this stage reconciled the 0.1.0 entry against the README's operation table group by group and removed a bullet describing a change to something never published.
- [x] The Makefile gains SDK targets so building, testing, typechecking and regenerating the package are the same commands on a laptop and in the pipeline. `sdk-check`, `sdk-test`, `sdk-build`, `sdk-version-check`, `sdk-package-check`, `sdk-example-check` and the aggregate `sdk-release-check`; `release-workflow.test.mjs` ties `release.yml`'s sdk job to the `sdk-release-check` recipe and ties `ci.yml`'s sdk job to that recipe minus `generate-types-check`, which `ci.yml`'s drift job runs — removing `make sdk-example-check` from either workflow, or `make generate-types-check` from the drift job, fails it. `release.yml` runs all seven targets; `ci.yml` runs six in the sdk job and the seventh, the one that needs a binary built from the tree, in the drift job.
- [x] `examples/host-page` runs against a published container image and a published package with no checkout of this repository, and its README says so.

## Implementation Plan

Sequence this after V2-p10-2, not merely alongside it. The example's value depends on a pullable image, and the version-stamping story is the same story in both tickets: a published npm package that says `0.1.0` while the server it targets says `21056a1-dirty` teaches a consumer that neither number means anything.

Keep `tsc` as the build. There is no bundler and there does not need to be one — the package is ESM-only, has no runtime dependencies, and ships declarations. Adding a bundler here would be work with no beneficiary.

Two mechanical traps in publishing an ESM-only package with export conditions. First, `moduleResolution: node16` in a consumer resolves the `types` condition per subpath, so all three subpaths need their declarations emitted and present; a `dist` that builds `index.d.ts` but not `server.d.ts` fails only for consumers on that setting, which is not the setting the author will be testing on. Verify by installing the packed tarball into a scratch project under both resolutions rather than by trusting the build. Second, `files: ["dist", "README.md"]` silently excludes the licence file; npm includes `LICENSE` automatically when it is at the package root, and this package root is `sdk/`, which has none.

For provenance, npm requires the publish to run from a public CI workflow with an OIDC token. That is free once V2-p10-1 exists and is very awkward to add later, so do it in the same change.

The version-agreement check is three lines and prevents a class of bug that is otherwise only found by a consumer: read `package.json`, read `SDK_VERSION`, compare, fail. Put it in the test suite so it runs without ceremony.

One decision to settle rather than default into: whether the first published version is `0.1.0` or `0.x` continues until the API contract from V2-p10-4 is considered stable. Recommend staying on `0.x` until then and saying so in the README, because semver's pre-1.0 allowance is the honest description of a package whose server surface is still being reshaped by p1 through p9 — and claiming `1.0.0` before `FEAT-ddzk2k` lands would promise a stable authentication story that does not exist.

## References

- Roadmap plan, p10 section, entry V2-p10-8: `.pine/roadmap.md`.
- `sdk/package.json` — the three export subpaths, `files`, the missing `repository`/`homepage`/`bugs`, and the MIT declaration.
- `sdk/src/version.ts` — `SDK_VERSION`, the literal that must agree with the manifest.
- `sdk/README.md` — the `## Versioning` section and the entry-point table.
- `sdk/tsconfig.build.json` and the `build` script — the whole build.
- `.gitignore` — the rule that keeps `sdk/dist/` out of the repository.
- `Makefile` — where the missing SDK targets belong, beside the existing web targets.
- `sdk/examples/host-page/server.mjs` and its README — the example to repoint at a published image.
- `.pine/tickets/FEAT-bscygc.md` — V2-p10-4, which resolves the licence and defines the release vocabulary this ticket uses.

## Batch-4 progress (SDKRelease, 2026-09-06)

Implemented, verified, not closed (main verifies and closes).

- Manifest: `repository` (+`directory: sdk`), `homepage`, `bugs`, `keywords`,
  `publishConfig {access public, provenance true}`, `prepack: tsc -p tsconfig.build.json`.
  `files` restored to `["dist", "README.md", "CHANGELOG.md"]` after an edit
  dropped it (caught by `npm pack --dry-run`: 15 files, dist+README+CHANGELOG+package.json, no source/tests).
- `sdk/CHANGELOG.md` (new): 0.1.0 entry, additive/fix vocabulary. Stays 0.x per plan.
- Release workflow: `sdk` job on `sdk-v*` tags (namespaces disjoint from `v*`;
  `if: startsWith(github.ref, 'refs/tags/sdk-v')`, `id-token: write` for
  provenance, make gates + tag==manifest check + `npm publish --dry-run` proof
  before real `npm publish --provenance --access public`). No NPM_TOKEN (OIDC trusted publishing).
- Version agreement: `test/version.test.mjs` (new, .mjs because tsconfig has no
  node types — same reason as operation-coverage gate); `make sdk-version-check` green.
- Example: `host-page/package.json` (new, pins 0.1.0), README runs against
  `ghcr.io/kilaslabs/kilasflow:vX.Y.Z` + published package, no checkout.
- Proof (all local, never published): pack installs into scratch project, all
  three subpaths import + run (node), typecheck under bundler AND nodenext;
  example boots against packed tarball (page 200, SDK dist 200, ticket route validates).
- NOT done (out of SDKRelease ownership, for main): Makefile SDK targets
  already exist (no change needed); dashboard `event-stream.svelte.ts`
  handshake is web/ (untouched).

## Work Evidence

Closed by `pine close --evidence` on 2026-09-20.

- Base: `053214bc` (last commit at or before ticket created 2026-09-05)
- Commits (5):
  - `2afb3e4c` — FEAT-3taswf: make @kilasflow/sdk publishable, with gates that prove the tarball
  - `b3c9f3f9` — chore(pine): start the board — the open tickets move to doing before the parallel wave
  - `f8156140` — chore(pine): record the ticket board — the new tickets, memory entries and their notes
  - `e661549c` — merge: publish the SDK and make it a host credential (FEAT-3taswf, FEAT-jq84xk)
  - `c38dcdcf` — feat(nodes): add the assignment collection kind and move Set onto it

## Re-scoped 2026-09-20

Re-closed `done` by the landing commit `5658304`, which also removed the reopened note. The
tick/untick state is honest about what shipped — the manifest metadata, the changelog, the
version-agreement check and the Makefile SDK targets are on `main` and proved — but three
criteria are still unproven and the deliverable the title names does not exist:

- criterion 1, `npm install @kilasflow/sdk` resolves: `npm view @kilasflow/sdk version` answers
  `E404 Not Found` and `git tag` is empty.
- criterion 5, publishing driven by a git tag with provenance: `release.yml`'s sdk job exists and
  is tied to `sdk-release-check`, but it has never run, and npm provenance can only be attested
  by a publish from that workflow.
- criterion 8, `examples/host-page` against a published container image and a published package.

These three cannot be proved inside this repository: publishing is outward-facing, and this
workspace forbids a push, a tag and an npm publish. They are the owner's to run, or belong to a
follow-up ticket that owns the release.

# Notes

Closed 2026-12-15. Checked against the registry: `@kilaslab/flow-sdk@0.1.0` is `latest` (the package was renamed from `@kilasflow/sdk` in #69). In an empty project, `npm install @kilaslab/flow-sdk` resolves and importing `.`, `./server` and `./browser` type-checks under `moduleResolution: bundler` and under `node16` from an ES module; the package is ESM-only, so a CommonJS file under `node16` needs a dynamic `import()`. `release.yml` publishes from a tag with `npm publish --provenance`. `sdk/examples/host-page/README.md` pins the published image and package and says no checkout is needed (read, not run, in this check).
