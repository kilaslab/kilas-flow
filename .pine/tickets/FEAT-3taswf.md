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
- Files changed (base → working tree):

```
 .agents/skills/pine/SKILL.md                       |    2 +-
 .editorconfig                                      |   33 +
 .env.example                                       |  186 +
 .github/ISSUE_TEMPLATE/bug_report.yml              |   89 +
 .github/ISSUE_TEMPLATE/config.yml                  |   11 +
 .github/ISSUE_TEMPLATE/feature_request.yml         |   57 +
 .github/PULL_REQUEST_TEMPLATE.md                   |   25 +
 .github/actions/js-toolchain/action.yml            |   58 +
 .github/dependabot.yml                             |   78 +
 .github/workflows/ci.yml                           |  518 ++
 .github/workflows/release.yml                      |  202 +
 .gitignore                                         |   16 +-
 .pine/CHECKPOINT.md                                |  148 +
 .pine/MEMORY.md                                    |   11 +
 .pine/learnings/LRN-jrxe9h.md                      |    9 +
 .pine/learnings/LRN-t016v0.md                      |    9 +
 .pine/memory/code-node.md                          |   74 +
 .pine/memory/docker.md                             |    9 +
 .pine/memory/e2e.md                                |    9 +
 .pine/memory/embedding.md                          |    8 +
 .pine/memory/licensing.md                          |    4 +-
 .pine/memory/live-databases.md                     |   40 +
 .pine/memory/persistence.md                        |   14 +
 .pine/memory/web-editor.md                         |   10 +
 .pine/roadmap.md                                   |  273 +-
 .pine/tickets/BUG-1tj5wy.md                        |  499 ++
 .pine/tickets/BUG-277a2m.md                        |  506 ++
 .pine/tickets/BUG-341sxn.md                        |  623 ++
 .pine/tickets/BUG-4053h6.md                        |  998 ++++
 .pine/tickets/BUG-57n76x.md                        |  576 ++
 .pine/tickets/BUG-5gws7n.md                        |   97 +
 .pine/tickets/BUG-66es9z.md                        |  248 +
 .pine/tickets/BUG-6as5y7.md                        |  690 +++
 .pine/tickets/BUG-6bqh51.md                        |  640 ++
 .pine/tickets/BUG-6jvcs5.md                        |  710 +++
 .pine/tickets/BUG-8dmp5y.md                        |  660 +++
 .pine/tickets/BUG-8h4yy1.md                        |  496 ++
 .pine/tickets/BUG-8sb0jw.md                        |  715 +++
 .pine/tickets/BUG-8t94wn.md                        |  628 ++
 .pine/tickets/BUG-9853ay.md                        |  556 ++
 .pine/tickets/BUG-9s3htg.md                        |  170 +
 .pine/tickets/BUG-9x3te4.md                        |   23 +
 .pine/tickets/BUG-a1648n.md                        |  110 +
 .pine/tickets/BUG-a9mp5a.md                        |  Bin 0 -> 38076 bytes
 .pine/tickets/BUG-aede06.md                        |  815 +++
 .pine/tickets/BUG-br7ggc.md                        |  189 +
 .pine/tickets/BUG-c241hm.md                        |  607 ++
 .pine/tickets/BUG-cq4yk3.md                        |  818 +++
 .pine/tickets/BUG-dndnhn.md                        |  497 ++
 .pine/tickets/BUG-esb9sh.md                        |  590 ++
 .pine/tickets/BUG-f9frth.md                        |  870 +++
 .pine/tickets/BUG-fng4m2.md                        |   88 +
 .pine/tickets/BUG-fv5fer.md                        |  657 +++
 .pine/tickets/BUG-fvdz46.md                        |  400 ++
 .pine/tickets/BUG-gaavr5.md                        |  813 +++
 .pine/tickets/BUG-hfhzq6.md                        |  501 ++
 .pine/tickets/BUG-hm76dq.md                        |  569 ++
 .pine/tickets/BUG-j7rtv3.md                        |  137 +
 .pine/tickets/BUG-kzkvv6.md                        |  548 ++
 .pine/tickets/BUG-mewhrd.md                        |  517 ++
 .pine/tickets/BUG-mz8xrb.md                        |  506 ++
 .pine/tickets/BUG-npfz43.md                        |  487 ++
 .pine/tickets/BUG-p3t7yq.md                        |   30 +
 .pine/tickets/BUG-pwckhd.md                        |  512 ++
 .pine/tickets/BUG-qmgz2f.md                        |  652 ++
 .pine/tickets/BUG-qq4xva.md                        |  506 ++
 .pine/tickets/BUG-rjd6fm.md                        |  721 +++
 .pine/tickets/BUG-rpkjpy.md                        |  136 +
 .pine/tickets/BUG-rrkjrd.md                        |  526 ++
 .pine/tickets/BUG-s0wy50.md                        |  507 ++
 .pine/tickets/BUG-t2wezf.md                        |  536 ++
 .pine/tickets/BUG-t9j2ek.md                        |  452 ++
 .pine/tickets/BUG-tcqkad.md                        |  660 +++
 .pine/tickets/BUG-th16c1.md                        |  218 +
 .pine/tickets/BUG-txc9xg.md                        |  520 ++
 .pine/tickets/BUG-v6tdjr.md                        |  349 ++
 .pine/tickets/BUG-vzzkg3.md                        |   54 +
 .pine/tickets/BUG-w8h3km.md                        |  123 +
 .pine/tickets/BUG-wdypd2.md                        |  680 +++
 .pine/tickets/BUG-wp2y0y.md                        |  495 ++
 .pine/tickets/BUG-xf1wqm.md                        |  493 ++
 .pine/tickets/BUG-xmcm8x.md                        |  152 +
 .pine/tickets/BUG-xmr673.md                        |   46 +
 .pine/tickets/BUG-y57cz4.md                        |  640 ++
 .pine/tickets/BUG-ysvmaa.md                        |  773 +++
 .pine/tickets/BUG-ze1nn8.md                        |  564 ++
 .pine/tickets/BUG-ztzxck.md                        |  507 ++
 .pine/tickets/EPIC-3844bz.md                       |   29 +
 .pine/tickets/EPIC-87t47t.md                       |   50 +
 .pine/tickets/EPIC-8n8aq8.md                       |   38 +
 .pine/tickets/EPIC-bkj6yf.md                       |   46 +
 .pine/tickets/EPIC-cfe7ny.md                       |   61 +
 .pine/tickets/EPIC-m0bne8.md                       |   57 +
 .pine/tickets/EPIC-m42s3g.md                       |   12 +-
 .pine/tickets/EPIC-qx56ay.md                       |   36 +
 .pine/tickets/EPIC-r0yg5q.md                       |   27 +
 .pine/tickets/FEAT-0556ck.md                       |  729 +++
 .pine/tickets/FEAT-0895qc.md                       |  761 +++
 .pine/tickets/FEAT-096vs9.md                       |  784 ++-
 .pine/tickets/FEAT-0f87fn.md                       |    2 +-
 .pine/tickets/FEAT-12s0e5.md                       |  494 +-
 .pine/tickets/FEAT-1500sp.md                       |  168 +-
 .pine/tickets/FEAT-15k49d.md                       |   36 +
 .pine/tickets/FEAT-1axhdn.md                       |   89 +-
 .pine/tickets/FEAT-1br8at.md                       |    2 +-
 .pine/tickets/FEAT-1c70nt.md                       |  125 +-
 .pine/tickets/FEAT-1jqjtd.md                       |  131 +
 .pine/tickets/FEAT-27km39.md                       |  730 +++
 .pine/tickets/FEAT-2f68r8.md                       |    2 +-
 .pine/tickets/FEAT-2mth85.md                       |   57 +
 .pine/tickets/FEAT-2phs15.md                       |  413 +-
 .pine/tickets/FEAT-347egc.md                       |  806 ++-
 .pine/tickets/FEAT-3taswf.md                       | 1301 ++++
 .pine/tickets/FEAT-3xqky1.md                       |  850 ++-
 .pine/tickets/FEAT-41m8dj.md                       |   55 +
 .pine/tickets/FEAT-45tfmh.md                       |  390 +-
 .pine/tickets/FEAT-48hreg.md                       |  857 ++-
 .pine/tickets/FEAT-4d0bje.md                       |  862 ++-
 .pine/tickets/FEAT-4jns31.md                       |   26 +
 .pine/tickets/FEAT-4ve1bq.md                       |   67 +
 .pine/tickets/FEAT-53fht8.md                       |  120 +
 .pine/tickets/FEAT-55v09k.md                       |    2 +-
 .pine/tickets/FEAT-56nep4.md                       |  625 ++
 .pine/tickets/FEAT-5fhj6p.md                       |  144 +
 .pine/tickets/FEAT-5fv8gf.md                       |  189 +-
 .pine/tickets/FEAT-5kfctc.md                       |  162 +-
 .pine/tickets/FEAT-5kv1jq.md                       |    3 +-
 .pine/tickets/FEAT-5mvech.md                       |  332 ++
 .pine/tickets/FEAT-5rvtzc.md                       |    2 +-
 .pine/tickets/FEAT-5s1w0t.md                       |    2 +-
 .pine/tickets/FEAT-5z37xh.md                       |  767 +++
 .pine/tickets/FEAT-68zzqs.md                       |  391 +-
 .pine/tickets/FEAT-6vfn3s.md                       |    2 +-
 .pine/tickets/FEAT-76p02z.md                       |   44 +
 .pine/tickets/FEAT-77rveq.md                       |   73 +
 .pine/tickets/FEAT-7cg0cd.md                       |  848 ++-
 .pine/tickets/FEAT-7fs90q.md                       |   61 +
 .pine/tickets/FEAT-7tgasa.md                       |  252 +
 .pine/tickets/FEAT-8apb8n.md                       |   37 +
 .pine/tickets/FEAT-8mymac.md                       |   85 +
 .pine/tickets/FEAT-8qyfh1.md                       |  455 +-
 .pine/tickets/FEAT-8r9n21.md                       |    2 +-
 .pine/tickets/FEAT-91as16.md                       |    3 +-
 .pine/tickets/FEAT-9555xz.md                       | 1123 +++-
 .pine/tickets/FEAT-96p7m3.md                       |  784 ++-
 .pine/tickets/FEAT-9dqn7d.md                       |  374 +-
 .pine/tickets/FEAT-9knk67.md                       |    2 +-
 .pine/tickets/FEAT-9pe65j.md                       |   37 +
 .pine/tickets/FEAT-a5fhjw.md                       |  401 ++
 .pine/tickets/FEAT-a6yg3n.md                       |    2 +-
 .pine/tickets/FEAT-a7p1b2.md                       |  136 +
 .pine/tickets/FEAT-a94c8y.md                       |  877 ++-
 .pine/tickets/FEAT-adyeh0.md                       |   53 +
 .pine/tickets/FEAT-adzn0a.md                       |    2 +-
 .pine/tickets/FEAT-afs850.md                       |    3 +-
 .pine/tickets/FEAT-agj52c.md                       |  919 ++-
 .pine/tickets/FEAT-ajw7wt.md                       |  122 +-
 .pine/tickets/FEAT-az620p.md                       |  450 +-
 .pine/tickets/FEAT-bb4s6e.md                       |   27 +
 .pine/tickets/FEAT-bp0ytb.md                       |    2 +-
 .pine/tickets/FEAT-bp59m4.md                       |   32 +
 .pine/tickets/FEAT-bscygc.md                       |  713 +++
 .pine/tickets/FEAT-c2a081.md                       |  842 ++-
 .pine/tickets/FEAT-c32499.md                       |   39 +
 .pine/tickets/FEAT-c71wy8.md                       |   46 +
 .pine/tickets/FEAT-c72set.md                       |   26 +
 .pine/tickets/FEAT-cgm1y3.md                       |  786 ++-
 .pine/tickets/FEAT-cjpbe6.md                       | 1000 +++-
 .pine/tickets/FEAT-cpdp8y.md                       |  924 +++
 .pine/tickets/FEAT-csqgg5.md                       |    5 +-
 .pine/tickets/FEAT-cwmw90.md                       |  530 ++
 .pine/tickets/FEAT-cwz4ac.md                       |  763 +++
 .pine/tickets/FEAT-cx3hq1.md                       |  712 +++
 .pine/tickets/FEAT-czbzs6.md                       |  717 +++
 .pine/tickets/FEAT-ddzk2k.md                       |   75 +-
 .pine/tickets/FEAT-de8d4c.md                       |  818 +++
 .pine/tickets/FEAT-ds4e0m.md                       |   54 +
 .pine/tickets/FEAT-ed6wdy.md                       |  804 +++
 .pine/tickets/FEAT-edxxj7.md                       |  642 ++
 .pine/tickets/FEAT-ej0468.md                       |  826 ++-
 .pine/tickets/FEAT-emf6k5.md                       |  573 ++
 .pine/tickets/FEAT-ew46cb.md                       |   26 +
 .pine/tickets/FEAT-fpqvwx.md                       |   57 +
 .pine/tickets/FEAT-frvez8.md                       |  841 +++
 .pine/tickets/FEAT-fw0m2q.md                       |    2 +-
 .pine/tickets/FEAT-g07pj8.md                       |   67 +
 .pine/tickets/FEAT-g6wrxm.md                       |  152 +-
 .pine/tickets/FEAT-gg85se.md                       |  702 +++
 .pine/tickets/FEAT-gjzgkd.md                       | 1036 +++-
 .pine/tickets/FEAT-gvn62x.md                       |  146 +-
 .pine/tickets/FEAT-gxppx1.md                       |  835 ++-
 .pine/tickets/FEAT-hj8pyx.md                       |   52 +
 .pine/tickets/FEAT-hv4q8e.md                       |    2 +-
 .pine/tickets/FEAT-j5s2n4.md                       |  639 ++
 .pine/tickets/FEAT-je4f4t.md                       |  788 ++-
 .pine/tickets/FEAT-jq84xk.md                       |  790 +++
 .pine/tickets/FEAT-jvembs.md                       |  813 +++
 .pine/tickets/FEAT-jwhdsy.md                       |  414 +-
 .pine/tickets/FEAT-k3fmj1.md                       |    3 +-
 .pine/tickets/FEAT-k3grr5.md                       |    2 +-
 .pine/tickets/FEAT-k65hqv.md                       |  846 ++-
 .pine/tickets/FEAT-k9dwgn.md                       |  989 +++-
 .pine/tickets/FEAT-knpfqf.md                       | 1014 +++-
 .pine/tickets/FEAT-kwxxd0.md                       |  141 +
 .pine/tickets/FEAT-m4d2y1.md                       |   30 +
 .pine/tickets/FEAT-m94hhx.md                       |  265 +
 .pine/tickets/FEAT-mbs0qq.md                       |   61 +
 .pine/tickets/FEAT-mha6a0.md                       |  259 +
 .pine/tickets/FEAT-mvegj5.md                       |   76 +-
 .pine/tickets/FEAT-n19dch.md                       |  919 ++-
 .pine/tickets/FEAT-n5fdz3.md                       |  409 +-
 .pine/tickets/FEAT-nbqye0.md                       |    2 +-
 .pine/tickets/FEAT-nc6z9r.md                       | 1014 ++++
 .pine/tickets/FEAT-nch9dg.md                       |  949 ++-
 .pine/tickets/FEAT-nqpvf6.md                       |  611 ++
 .pine/tickets/FEAT-nrfg6e.md                       |  856 ++-
 .pine/tickets/FEAT-nrfz6m.md                       |  151 +-
 .pine/tickets/FEAT-nxxbs5.md                       |  213 +
 .pine/tickets/FEAT-p77zr3.md                       |   67 +
 .pine/tickets/FEAT-pd3p6x.md                       |    2 +-
 .pine/tickets/FEAT-ptyh9w.md                       |  789 ++-
 .pine/tickets/FEAT-q81bq4.md                       |  447 +-
 .pine/tickets/FEAT-qcm5ec.md                       |    2 +-
 .pine/tickets/FEAT-qdedm0.md                       |   38 +
 .pine/tickets/FEAT-qe6wb8.md                       |    2 +-
 .pine/tickets/FEAT-qfr9xe.md                       |  113 +-
 .pine/tickets/FEAT-r6xhnp.md                       |  808 ++-
 .pine/tickets/FEAT-rj17xj.md                       | 1045 +++-
 .pine/tickets/FEAT-sar60r.md                       |    3 +-
 .pine/tickets/FEAT-sbnejr.md                       |  789 ++-
 .pine/tickets/FEAT-sdjdh2.md                       |   65 +-
 .pine/tickets/FEAT-sfy1tq.md                       |  139 +
 .pine/tickets/FEAT-snxxny.md                       |  361 +-
 .pine/tickets/FEAT-sp8cfm.md                       |    2 +-
 .pine/tickets/FEAT-ss44d9.md                       |  812 ++-
 .pine/tickets/FEAT-t26rt7.md                       | 1005 +++-
 .pine/tickets/FEAT-t5q318.md                       |    2 +-
 .pine/tickets/FEAT-v3gk2x.md                       |   35 +
 .pine/tickets/FEAT-v8k1tc.md                       |    2 +-
 .pine/tickets/FEAT-vvwpjw.md                       |  398 +-
 .pine/tickets/FEAT-vxbkhg.md                       |   42 +
 .pine/tickets/FEAT-vzp0kb.md                       |   37 +
 .pine/tickets/FEAT-w9kqeg.md                       |    2 +-
 .pine/tickets/FEAT-wdnc03.md                       |  120 +
 .pine/tickets/FEAT-whn5vb.md                       |    2 +-
 .pine/tickets/FEAT-wkmv5e.md                       |  823 ++-
 .pine/tickets/FEAT-x35nqx.md                       |   58 +
 .pine/tickets/FEAT-x5km1z.md                       |  590 ++
 .pine/tickets/FEAT-x5qqpm.md                       |   26 +
 .pine/tickets/FEAT-xeq6st.md                       |  850 ++-
 .pine/tickets/FEAT-xqqjqv.md                       |  281 +-
 .pine/tickets/FEAT-xr7ga9.md                       |  841 +++
 .pine/tickets/FEAT-xx6p22.md                       |   93 +-
 .pine/tickets/FEAT-ybm2pd.md                       |   68 +-
 .pine/tickets/FEAT-ykyfbd.md                       |  972 +++
 .pine/tickets/FEAT-yx0qt6.md                       |  749 +++
 .pine/tickets/FEAT-yxwyav.md                       |   26 +
 .pine/tickets/FEAT-yyjfjq.md                       |    3 +-
 .pine/tickets/FEAT-za118x.md                       |  711 +++
 .pine/tickets/FEAT-zmfsjd.md                       |  146 +
 .pine/tickets/FEAT-znm60y.md                       |    2 +-
 .pine/tickets/FEAT-ztxs5p.md                       |    2 +-
 AGENTS.md                                          |    2 +-
 CHANGELOG.md                                       |   87 +
 CODE_OF_CONDUCT.md                                 |  174 +
 CONTRIBUTING.md                                    |  145 +
 Dockerfile                                         |   67 +-
 Makefile                                           |  361 +-
 README.md                                          |  295 +-
 SECURITY.md                                        |  101 +
 cmd/kilasflow/embed_issuer.go                      |   18 +
 cmd/kilasflow/embed_issuer_test.go                 |  134 +
 cmd/kilasflow/main.go                              |  962 ++-
 cmd/kilasflow/main_test.go                         |  139 +-
 cmd/kilasflow/retention_test.go                    |   87 +
 cmd/kilasflow/role_test.go                         |   70 +
 cmd/kilasflow/secrets_boot_test.go                 |  102 +
 cmd/kilasflow/webhook_wiring_test.go               |  138 +
 cmd/nodepackgen/authorcmd.go                       |  134 +
 cmd/nodepackgen/generate.go                        |    8 +-
 cmd/nodepackgen/generate_test.go                   |   12 +-
 cmd/nodepackgen/main.go                            |   12 +-
 compose.build.yaml                                 |   35 +
 compose.postgres.yaml                              |   79 +
 compose.yaml                                       |  103 +
 config.example.yaml                                |  408 +-
 devbox.json                                        |    2 -
 docker-compose.yml                                 |   41 -
 docs/.gitignore                                    |    6 +
 docs/astro.config.mjs                              |  130 +
 docs/package.json                                  |   20 +
 docs/plugins/base-links.mjs                        |   57 +
 docs/pnpm-lock.yaml                                | 3807 ++++++++++++
 docs/src/components/ThemeProvider.astro            |   59 +
 docs/src/components/ThemeSelect.astro              |   79 +
 docs/src/content.config.ts                         |   11 +
 docs/src/content/docs/404.md                       |   21 +
 docs/src/content/docs/concepts/architecture.md     |  163 +
 docs/src/content/docs/concepts/credentials.md      |  232 +
 docs/src/content/docs/concepts/execution-model.md  |  454 ++
 docs/src/content/docs/concepts/expressions.md      |  241 +
 .../src/content/docs/concepts/items-and-lineage.md |  174 +
 docs/src/content/docs/concepts/node-registry.md    |  370 ++
 .../src/content/docs/concepts/safety-boundaries.md |  318 +
 .../content/docs/concepts/tenancy-and-embedding.md |  305 +
 docs/src/content/docs/concepts/webhooks.md         |  306 +
 docs/src/content/docs/contributing.md              |   89 +
 docs/src/content/docs/guides/community-nodes.md    |   94 +
 docs/src/content/docs/guides/embedding.md          |  397 ++
 docs/src/content/docs/guides/n8n-migration.md      |  707 +++
 docs/src/content/docs/guides/node-authoring.md     |  511 ++
 .../src/content/docs/guides/tenant-scoped-nodes.md |  183 +
 docs/src/content/docs/index.mdx                    |   59 +
 docs/src/content/docs/operate/benchmark.md         |   65 +
 .../docs/operate/configuration-reference.md        |  869 +++
 docs/src/content/docs/operate/configuration.md     |   71 +
 docs/src/content/docs/operate/deployment.md        |  185 +
 docs/src/content/docs/operate/security.md          |  147 +
 docs/src/content/docs/operate/upgrades.md          |   86 +
 docs/src/content/docs/reference/api-contract.md    |  314 +
 docs/src/content/docs/reference/api.md             |   43 +
 docs/src/content/docs/reference/api/auth.md        |  136 +
 docs/src/content/docs/reference/api/credentials.md |  175 +
 docs/src/content/docs/reference/api/datastores.md  |  392 ++
 docs/src/content/docs/reference/api/embed.md       |   29 +
 docs/src/content/docs/reference/api/errors.md      |   36 +
 docs/src/content/docs/reference/api/events.md      |   40 +
 docs/src/content/docs/reference/api/executions.md  |  102 +
 docs/src/content/docs/reference/api/interop.md     |   51 +
 docs/src/content/docs/reference/api/nodes.md       |  111 +
 docs/src/content/docs/reference/api/schedules.md   |   95 +
 docs/src/content/docs/reference/api/system.md      |   42 +
 docs/src/content/docs/reference/api/tenants.md     |  200 +
 docs/src/content/docs/reference/api/webhooks.md    |   36 +
 docs/src/content/docs/reference/api/workflows.md   |  339 ++
 .../content/docs/reference/expression-grammar.md   |  390 ++
 docs/src/content/docs/reference/node-packs.md      |  166 +
 docs/src/content/docs/start/first-workflow.md      |   40 +
 docs/src/content/docs/start/install.md             |  303 +
 docs/src/content/docs/start/what-kilasflow-is.md   |  122 +
 docs/src/styles/kilasflow.css                      |  138 +
 .../specs/2026-09-20-agent-surface-design.md       |  519 ++
 docs/tsconfig.json                                 |    5 +
 e2e/.gitignore                                     |    2 +
 e2e/benchmark/README.md                            |   82 +
 e2e/benchmark/SUMMARY.md                           |   44 +
 e2e/benchmark/bench-2026-09-06T07-47-10.json       |  216 +
 e2e/benchmark/bench-2026-09-06T08-07-31.json       |  831 +++
 e2e/benchmark/lib.mjs                              |  399 ++
 e2e/benchmark/n8n.mjs                              |  166 +
 e2e/benchmark/run.mjs                              |  271 +
 e2e/benchmark/summarise.mjs                        |  118 +
 e2e/benchmark/workflows.mjs                        |  320 +
 e2e/fixtures.ts                                    |   40 +
 e2e/fixtures/ai-gateway.ts                         |  126 +
 e2e/fixtures/datastore.ts                          |  546 ++
 e2e/fixtures/epic-external.ts                      |  290 +
 e2e/fixtures/epic-telegram.ts                      |  442 ++
 e2e/fixtures/gates.ts                              |   31 +
 e2e/fixtures/library-import-exports/ai-agent.json  |   60 +
 .../library-import-exports/data-shaping.json       |   49 +
 .../library-import-exports/flow-control.json       |   67 +
 e2e/fixtures/library-import-exports/http-stub.json |   46 +
 .../library-import-exports/scheduled-tick.json     |   38 +
 .../library-import-exports/unsupported-node.json   |   37 +
 .../library-import-exports/webhook-echo.json       |   50 +
 e2e/fixtures/library-import.ts                     |  181 +
 e2e/fixtures/live-backend.ts                       |  263 +
 e2e/fixtures/n8n-live.ts                           |  279 +
 e2e/fixtures/pack-acme-transcription.json          |   91 +
 e2e/fixtures/pack-convert-driver.go                |   58 +
 e2e/fixtures/pack-install.ts                       |  269 +
 e2e/fixtures/waha-migration.ts                     |  210 +
 e2e/global-setup.ts                                |   27 +
 e2e/helpers/seed.ts                                |  174 +
 e2e/helpers/server.ts                              |  142 +
 e2e/helpers/stub.ts                                |  106 +
 e2e/package.json                                   |   14 +
 e2e/playwright.config.ts                           |   36 +
 e2e/pnpm-lock.yaml                                 |   57 +
 e2e/scripts/skip-budget.mjs                        |  107 +
 e2e/skip-budget.json                               |   25 +
 e2e/tests/ai-agent-ollama.spec.ts                  |  574 ++
 e2e/tests/datastore-pg.spec.ts                     |  257 +
 e2e/tests/datastore.spec.ts                        |  376 ++
 e2e/tests/epic-acceptance.spec.ts                  |  769 +++
 e2e/tests/library-import.spec.ts                   |  359 ++
 e2e/tests/live-backend-api.spec.ts                 |  386 ++
 e2e/tests/live-backend-datastore.spec.ts           |  282 +
 e2e/tests/live-backend-http-auth.spec.ts           |   94 +
 e2e/tests/live-backend-queue.spec.ts               |  213 +
 e2e/tests/live-backend-webhook.spec.ts             |  401 ++
 e2e/tests/n8n-compare.spec.ts                      | 1032 ++++
 e2e/tests/node-coverage.spec.ts                    |  868 +++
 e2e/tests/pack-converted.spec.ts                   |  249 +
 e2e/tests/pack-editor.spec.ts                      |  239 +
 e2e/tests/pack-install.spec.ts                     |  173 +
 e2e/tests/pack-safety.spec.ts                      |  100 +
 e2e/tests/pack-trigger.spec.ts                     |  165 +
 e2e/tests/smoke.spec.ts                            |  108 +
 e2e/tests/waha-migration.spec.ts                   |  283 +
 executions-narrow.png                              |  Bin 0 -> 37917 bytes
 gflow-prd-v1.md                                    |   32 +
 go.mod                                             |   12 +-
 go.sum                                             |   39 +-
 internal/ai/agent.go                               |  230 +-
 internal/ai/agent_output_test.go                   |  185 +
 internal/ai/ai.go                                  |   97 +-
 internal/ai/ai_test.go                             |  300 +-
 internal/ai/fromai.go                              |  548 ++
 internal/ai/fromai_test.go                         |  139 +
 internal/ai/maf/doc.go                             |   15 +-
 internal/ai/maf/runtime.go                         |  144 +
 internal/ai/maf/runtime_test.go                    |  131 +
 internal/ai/memory.go                              |  185 +-
 internal/ai/openai.go                              |  236 +-
 internal/ai/openai_test.go                         |  303 +-
 internal/ai/outputschema.go                        |  430 ++
 internal/api/auth_test.go                          |  668 +++
 internal/api/cors_test.go                          |  136 +
 internal/api/credentials_pagination_test.go        |   76 +
 internal/api/credentials_test.go                   |  499 ++
 internal/api/csv_export_test.go                    |   66 +
 internal/api/datastores_csv_test.go                |  353 ++
 internal/api/datastores_test.go                    |  399 ++
 internal/api/embed_confinement_test.go             |  352 ++
 internal/api/embed_datastore_test.go               |  230 +
 internal/api/embed_defaults_test.go                |  150 +
 internal/api/embed_test.go                         |   94 +-
 internal/api/events_test.go                        |   97 +-
 internal/api/handlers/admin.go                     |  524 ++
 internal/api/handlers/admin_admin_test.go          |  579 ++
 internal/api/handlers/auth.go                      |  575 ++
 internal/api/handlers/auth_test.go                 |  422 ++
 internal/api/handlers/credentials.go               |  351 +-
 internal/api/handlers/datastores.go                |  664 +++
 internal/api/handlers/datastores_csv.go            |  573 ++
 internal/api/handlers/datastores_csv_test.go       |  147 +
 internal/api/handlers/embed.go                     |   82 +-
 internal/api/handlers/embedscope.go                |  126 +
 internal/api/handlers/executions.go                |  390 +-
 internal/api/handlers/interop.go                   |  148 +-
 internal/api/handlers/nodes.go                     |  322 +-
 internal/api/handlers/problem.go                   |  112 +
 internal/api/handlers/resume.go                    |  216 +
 internal/api/handlers/resume_test.go               |  232 +
 internal/api/handlers/schedules.go                 |   56 +-
 internal/api/handlers/tenants.go                   |   46 +
 internal/api/handlers/workflows.go                 |  475 +-
 internal/api/handlers/workflows_conflict_test.go   |  125 +
 internal/api/handlers/workflows_delete_test.go     |  111 +
 internal/api/import_diagnostics_test.go            |  142 +
 internal/api/list_pagination_test.go               |  221 +
 internal/api/middleware/auth.go                    |  243 +
 internal/api/middleware/auth_test.go               |  436 ++
 internal/api/middleware/clientip.go                |   50 +
 internal/api/middleware/cors.go                    |  142 +
 internal/api/middleware/cors_test.go               |  235 +
 internal/api/middleware/embed.go                   |   72 +-
 internal/api/middleware/embed_test.go              |  120 +
 internal/api/middleware/loginlimit.go              |  216 +
 internal/api/middleware/loginlimit_test.go         |  171 +
 internal/api/middleware/sessioncache.go            |  156 +
 internal/api/node_types_test.go                    |  465 +-
 internal/api/node_visibility_test.go               |  544 ++
 internal/api/openapi_security_test.go              |  196 +
 internal/api/routes.go                             |   56 +-
 internal/api/server.go                             |  212 +-
 internal/api/server_test.go                        |    4 +-
 internal/api/workflow_history_test.go              |  188 +
 internal/api/workflows_test.go                     |  323 +-
 internal/auth/auth.go                              |   73 +
 internal/auth/auth_test.go                         |  347 ++
 internal/auth/keys.go                              |  197 +
 internal/auth/session.go                           |  338 ++
 internal/auth/session_internal_test.go             |   49 +
 internal/binary/binary.go                          |   17 +-
 internal/binary/binary_test.go                     |    2 +-
 internal/conditions/conditions.go                  |  861 +++
 internal/conditions/conditions_test.go             |  426 ++
 internal/conditions/doc.go                         |   34 +
 internal/config/boot_strictness_test.go            |  323 +
 internal/config/config.go                          |  968 ++-
 internal/config/config_test.go                     |  407 ++
 internal/config/embed_branding_test.go             |  192 +
 internal/config/embed_validate.go                  |   34 +
 internal/config/packs_visibility.go                |   83 +
 internal/config/packs_visibility_test.go           |  168 +
 internal/config/secrets_test.go                    |   35 +
 internal/config/webhook_require_auth_test.go       |   50 +
 internal/credentials/builtin.go                    |  106 +-
 internal/credentials/credentials.go                |   15 +-
 internal/credentials/credentials_test.go           |   64 +-
 internal/credentials/external.go                   |  437 ++
 internal/credentials/external_test.go              |  359 ++
 internal/credentials/keysource.go                  |   82 +
 internal/credentials/redirect_test.go              |  141 +
 internal/credentials/registry.go                   |   97 +-
 internal/credentials/vault.go                      |  155 +
 internal/database/database.go                      |   73 +-
 internal/database/database_test.go                 |   93 +-
 internal/database/migrate.go                       |  730 +++
 internal/database/migrate_test.go                  |  957 +++
 internal/database/prefix_test.go                   |  371 ++
 internal/database/webhook_route_backfill_test.go   |  491 ++
 internal/datastore/catalogue.go                    |  263 +
 internal/datastore/catalogue_test.go               |  189 +
 internal/datastore/concurrency.go                  |  284 +
 internal/datastore/concurrency_test.go             |  289 +
 internal/datastore/config_bind_test.go             |   28 +
 internal/datastore/doc.go                          |   39 +
 internal/datastore/engine.go                       |  438 ++
 internal/datastore/engine_test.go                  |  628 ++
 internal/datastore/evolve_test.go                  |  156 +
 internal/datastore/filter.go                       |  370 ++
 internal/datastore/fleet.go                        |  170 +
 internal/datastore/fleet_test.go                   |  117 +
 internal/datastore/idents.go                       |  206 +
 internal/datastore/idents_test.go                  |  215 +
 internal/datastore/isolation.go                    |   74 +
 internal/datastore/isolation_test.go               |  207 +
 internal/datastore/limits.go                       |  192 +
 internal/datastore/limits_test.go                  |  295 +
 internal/datastore/migrate_test.go                 |  244 +
 internal/datastore/model.go                        |   51 +
 internal/datastore/rows.go                         |  832 +++
 internal/datastore/rows_test.go                    |  651 ++
 internal/datastore/trace.go                        |  118 +
 internal/datastore/trace_test.go                   |  183 +
 internal/datetime/datetime_test.go                 |  134 +
 internal/datetime/doc.go                           |   15 +
 internal/datetime/format.go                        |  195 +
 internal/datetime/parse.go                         |  108 +
 internal/embed/confinement.go                      |  156 +
 internal/embed/confinement_test.go                 |  142 +
 internal/embed/embed.go                            |  251 +-
 internal/embed/embed_branding_test.go              |  164 +
 internal/embed/embed_lifetime_test.go              |  146 +
 internal/embed/embed_test.go                       |  135 +-
 internal/engine/approval.go                        |  341 ++
 internal/engine/approval_test.go                   |  213 +
 internal/engine/authenticate.go                    |   64 +-
 internal/engine/authenticate_test.go               |  135 +
 internal/engine/checkpoint.go                      |  106 +
 internal/engine/error_workflow_test.go             |  230 +
 internal/engine/export_test.go                     |   20 +
 internal/engine/expression_context_test.go         |   71 +
 internal/engine/lease_test.go                      |  401 ++
 internal/engine/live_progress_test.go              |  187 +
 internal/engine/loopstate_test.go                  |  183 +
 internal/engine/multiproc.go                       |  285 +
 internal/engine/multiprocess_test.go               | 1069 ++++
 internal/engine/runner.go                          | 1822 ++++--
 internal/engine/runner_test.go                     | 1489 ++++-
 internal/engine/service.go                         | 1236 +++-
 internal/engine/service_test.go                    |  415 +-
 internal/engine/subworkflow_test.go                |  329 ++
 internal/engine/tenant_visibility_test.go          |  379 ++
 internal/engine/trace.go                           |   28 +
 internal/engine/trace_persist_test.go              |  159 +
 internal/engine/trace_test.go                      |  269 +
 internal/engine/wait_service.go                    |  774 +++
 internal/engine/wait_service_test.go               | 1187 ++++
 internal/engine/worker_test.go                     |   57 +-
 internal/events/events.go                          |    2 +-
 internal/events/events_test.go                     |    2 +-
 internal/execution/records.go                      |   32 +-
 internal/execution/redact.go                       |    8 +
 internal/execution/redact_datastore_test.go        |   75 +
 internal/execution/redact_test.go                  |    2 +-
 internal/expression/doc.go                         |  104 +-
 internal/expression/evaluator.go                   |  938 +++
 internal/expression/expression.go                  |  578 +-
 internal/expression/expression_test.go             |  123 +-
 internal/expression/functions.go                   |  219 -
 internal/expression/globals.go                     |  565 ++
 internal/expression/luxon.go                       |  320 +
 internal/expression/methods.go                     | 1217 ++++
 internal/expression/parity_test.go                 | 1041 ++++
 internal/expression/parser.go                      |  824 +++
 internal/expression/roots.go                       |  365 +-
 internal/guardrails/compile_scope_test.go          |  440 ++
 internal/guardrails/licence_boundary_test.go       |    4 +-
 internal/guardrails/shell_injection_test.go        |   70 +
 internal/interop/n8n/corpus/BASELINE.md            |   59 +-
 internal/interop/n8n/corpus/baseline.json          |  129 +-
 .../n8n/corpus/fixtures/control-datatable.json     |   95 +
 internal/interop/n8n/corpus/scoreboard_test.go     |  103 +-
 internal/interop/n8n/export_test.go                |   15 +
 internal/interop/n8n/gowa.go                       |  190 +
 internal/interop/n8n/gowa_test.go                  |   89 +
 internal/interop/n8n/importer_tail_test.go         | 1087 ++++
 internal/interop/n8n/n8n.go                        |  963 ++-
 internal/interop/n8n/n8n_test.go                   | 2640 ++++++++-
 internal/interop/n8n/parameters.go                 | 6217 ++++++++++++++++++--
 internal/interop/n8n/sqlfidelity_test.go           |  442 ++
 .../interop/n8n/testdata/n8n_cluster_nodes.json    |  110 +
 internal/interop/n8n/waitsubworkflow_test.go       |  460 ++
 internal/loadoptions/datastores.go                 |  124 +
 internal/loadoptions/datastores_test.go            |   74 +
 internal/loadoptions/loadoptions.go                |   78 +-
 internal/loadoptions/loadoptions_test.go           |  107 +-
 internal/loadoptions/redirect_test.go              |  117 +
 internal/loadoptions/schema.go                     |   68 +
 internal/loadoptions/sql.go                        |  287 +
 internal/loadoptions/sql_test.go                   |  362 ++
 internal/loadoptions/workflows.go                  |   64 +
 internal/node/registry.go                          |  178 +-
 internal/node/registry_bench_test.go               |  112 +
 internal/node/registry_test.go                     |  334 +-
 internal/node/visibility.go                        |  347 ++
 internal/node/visibility_test.go                   |  796 +++
 internal/nodepack/author.go                        |  159 +
 internal/nodepack/author_test.go                   |  307 +
 internal/nodepack/convert.go                       |  799 +++
 internal/nodepack/convert_test.go                  |  413 ++
 internal/nodepack/loaddir.go                       |  155 +
 internal/nodepack/loaddir_test.go                  |  336 ++
 internal/nodepack/nodepack.go                      |   46 +-
 internal/nodepack/startcase_test.go                |    2 +-
 internal/nodepack/trigger.go                       |   18 +-
 internal/nodepack/trigger_require_auth_test.go     |   43 +
 internal/nodepack/validate.go                      |  428 ++
 internal/nodepack/visibility_test.go               |  262 +
 internal/property/locator_test.go                  |  116 +
 internal/property/mapper.go                        |  322 +
 internal/property/mapper_test.go                   |  196 +
 internal/property/property.go                      |  303 +-
 internal/property/visibility_test.go               |   36 +-
 internal/repository/auth.go                        |  718 +++
 internal/repository/auth_admin_test.go             |  477 ++
 internal/repository/auth_test.go                   |  322 +
 internal/repository/claim_lease_test.go            |  266 +
 internal/repository/claim_wake_test.go             |  398 ++
 internal/repository/credentials.go                 |  303 +-
 internal/repository/credentials_external_test.go   |  246 +
 internal/repository/execution_retention.go         |  180 +
 internal/repository/execution_retention_test.go    |  395 ++
 internal/repository/executions.go                  |  753 ++-
 internal/repository/import_diagnostics.go          |   83 +
 internal/repository/import_diagnostics_test.go     |  199 +
 internal/repository/models.go                      |  307 +-
 internal/repository/models_test.go                 |  163 +-
 internal/repository/postgres_execution_test.go     |  213 +
 internal/repository/prefix_test.go                 |   80 +
 internal/repository/schedule_list_test.go          |  188 +
 internal/repository/schedules.go                   |  259 +-
 internal/repository/subworkflow_activation_test.go |  234 +
 internal/repository/table_names_test.go            |   51 +
 internal/repository/tenant_purge.go                |   57 +
 internal/repository/tenant_purge_test.go           |  118 +
 internal/repository/waits.go                       |  521 ++
 internal/repository/waits_test.go                  |  313 +
 internal/repository/wake.go                        |  199 +
 internal/repository/wake_internal_test.go          |   93 +
 internal/repository/webhooks.go                    |  224 +-
 internal/repository/webhooks_routes_test.go        |   46 +
 internal/repository/webhooks_test.go               |  464 ++
 internal/repository/workflow_history.go            |  454 ++
 internal/repository/workflow_history_test.go       |  613 ++
 internal/repository/workflow_list_test.go          |  196 +
 internal/repository/workflows.go                   |  415 +-
 internal/routing/executor.go                       |   12 +-
 internal/routing/request.go                        |   14 +-
 internal/routing/response.go                       |    4 +-
 internal/routing/routing.go                        |    2 +-
 internal/routing/routing_test.go                   |   10 +-
 internal/runcode/doc.go                            |   37 +-
 internal/runcode/runcode.go                        |   96 +-
 internal/runcode/runcode_test.go                   |  186 +-
 internal/safehttp/safehttp.go                      |  193 +-
 internal/safehttp/safehttp_test.go                 |  292 +-
 internal/scheduler/doc.go                          |   13 +-
 internal/scheduler/extract.go                      |  133 +
 internal/scheduler/item.go                         |   71 +
 internal/scheduler/rule.go                         |  321 +
 internal/scheduler/rule_test.go                    |  278 +
 internal/scheduler/scheduler.go                    |  141 +-
 internal/scheduler/scheduler_test.go               |  236 +-
 internal/sqlbuild/dialect.go                       |  256 +
 internal/sqlbuild/sqlbuild.go                      |  392 ++
 internal/sqlbuild/sqlbuild_test.go                 |  657 +++
 .../testdata/fuzz/FuzzIdentifier/074b649c870c7bf8  |    2 +
 .../testdata/fuzz/FuzzIdentifier/0ef06ad2d24324a6  |    2 +
 .../testdata/fuzz/FuzzIdentifier/10abc61b4419477c  |    2 +
 .../testdata/fuzz/FuzzIdentifier/1138f8b07d3718ed  |    2 +
 .../testdata/fuzz/FuzzIdentifier/11956af7e5f573cf  |    2 +
 .../testdata/fuzz/FuzzIdentifier/143ed5c16fb0545a  |    2 +
 .../testdata/fuzz/FuzzIdentifier/18f080b7181cbda6  |    2 +
 .../testdata/fuzz/FuzzIdentifier/1a1bc12d893c9520  |    2 +
 .../testdata/fuzz/FuzzIdentifier/1a4b8093f72994e4  |    2 +
 .../testdata/fuzz/FuzzIdentifier/1bb2624596902fcc  |    2 +
 .../testdata/fuzz/FuzzIdentifier/1d590be519b71d94  |    2 +
 .../testdata/fuzz/FuzzIdentifier/202cac18931087b8  |    2 +
 .../testdata/fuzz/FuzzIdentifier/25f9d5a362559265  |    2 +
 .../testdata/fuzz/FuzzIdentifier/28464299ac9ceaf3  |    2 +
 .../testdata/fuzz/FuzzIdentifier/2e18a0fadf8f8d1e  |    2 +
 .../testdata/fuzz/FuzzIdentifier/2e6e50da573e69b7  |    2 +
 .../testdata/fuzz/FuzzIdentifier/33e9c7c26e121287  |    2 +
 .../testdata/fuzz/FuzzIdentifier/348f655cbe635cf8  |    2 +
 .../testdata/fuzz/FuzzIdentifier/34b4da777d929731  |    2 +
 .../testdata/fuzz/FuzzIdentifier/34e7a76efc318e82  |    2 +
 .../testdata/fuzz/FuzzIdentifier/35351672b96f8693  |    2 +
 .../testdata/fuzz/FuzzIdentifier/3695e57e46ce93c1  |    2 +
 .../testdata/fuzz/FuzzIdentifier/37ee41c42fb1c3c8  |    2 +
 .../testdata/fuzz/FuzzIdentifier/3903663d1e91caeb  |    2 +
 .../testdata/fuzz/FuzzIdentifier/3c4eb8315991acf7  |    2 +
 .../testdata/fuzz/FuzzIdentifier/3d501ac59ad587c9  |    2 +
 .../testdata/fuzz/FuzzIdentifier/3db44c7ba19fdd16  |    2 +
 .../testdata/fuzz/FuzzIdentifier/436a22ea064a03b1  |    2 +
 .../testdata/fuzz/FuzzIdentifier/4415ff0d1b9299f1  |    2 +
 .../testdata/fuzz/FuzzIdentifier/445fca83849180f2  |    2 +
 .../testdata/fuzz/FuzzIdentifier/45a37a7d87af8888  |    2 +
 .../testdata/fuzz/FuzzIdentifier/46fa4fad84220ea4  |    2 +
 .../testdata/fuzz/FuzzIdentifier/471c839522bc6d06  |    2 +
 .../testdata/fuzz/FuzzIdentifier/4935e94ff365ef93  |    2 +
 .../testdata/fuzz/FuzzIdentifier/4ddf220b34d80659  |    2 +
 .../testdata/fuzz/FuzzIdentifier/4ee3ead78b5e68a2  |    2 +
 .../testdata/fuzz/FuzzIdentifier/5288346b2319478f  |    2 +
 .../testdata/fuzz/FuzzIdentifier/5438070243513251  |    2 +
 .../testdata/fuzz/FuzzIdentifier/54811be07baf792d  |    2 +
 .../testdata/fuzz/FuzzIdentifier/56065070b35266a8  |    2 +
 .../testdata/fuzz/FuzzIdentifier/58540c400d7a154c  |    2 +
 .../testdata/fuzz/FuzzIdentifier/5ac14d4f3feba852  |    2 +
 .../testdata/fuzz/FuzzIdentifier/5b47e5ee0596ab19  |    2 +
 .../testdata/fuzz/FuzzIdentifier/5b4f050cad7d6971  |    2 +
 .../testdata/fuzz/FuzzIdentifier/5d03424fa48149c5  |    2 +
 .../testdata/fuzz/FuzzIdentifier/5df9ba84197819df  |    2 +
 .../testdata/fuzz/FuzzIdentifier/60aff40e01913abe  |    2 +
 .../testdata/fuzz/FuzzIdentifier/66542488bb28dac3  |    2 +
 .../testdata/fuzz/FuzzIdentifier/66889c986f27ea1d  |    2 +
 .../testdata/fuzz/FuzzIdentifier/677dfe3de201697f  |    2 +
 .../testdata/fuzz/FuzzIdentifier/6a16db612d198990  |    2 +
 .../testdata/fuzz/FuzzIdentifier/6ad80d0a2c06ac54  |    2 +
 .../testdata/fuzz/FuzzIdentifier/6b16cbabe8e4a2e7  |    2 +
 .../testdata/fuzz/FuzzIdentifier/6c6dfd24f8c73c0b  |    2 +
 .../testdata/fuzz/FuzzIdentifier/76b6d045b42add72  |    2 +
 .../testdata/fuzz/FuzzIdentifier/77fa2102462675e0  |    2 +
 .../testdata/fuzz/FuzzIdentifier/7ad7e6cfe18eb7fe  |    2 +
 .../testdata/fuzz/FuzzIdentifier/7b4af4ca74813068  |    2 +
 .../testdata/fuzz/FuzzIdentifier/7daed2d2a835f0b7  |    2 +
 .../testdata/fuzz/FuzzIdentifier/7e151b9450d2b761  |    2 +
 .../testdata/fuzz/FuzzIdentifier/7e2babaa1ef35360  |    2 +
 .../testdata/fuzz/FuzzIdentifier/8059934d90bcf246  |    2 +
 .../testdata/fuzz/FuzzIdentifier/8378d0fed0b8996b  |    2 +
 .../testdata/fuzz/FuzzIdentifier/8ac7c327fd5b5cc3  |    2 +
 .../testdata/fuzz/FuzzIdentifier/8dd1afcdc5104588  |    2 +
 .../testdata/fuzz/FuzzIdentifier/8fff7f2dd3835c42  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9006884cc2246a54  |    2 +
 .../testdata/fuzz/FuzzIdentifier/90c2eff4ee6601b9  |    2 +
 .../testdata/fuzz/FuzzIdentifier/92bbc2ba64e693c5  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9512693f2cee29c1  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9633d0ce6f89b127  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9789b6bb44075878  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9a89fb10b388482a  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9c3612f616e75c30  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9c83e3607e077307  |    2 +
 .../testdata/fuzz/FuzzIdentifier/9f72fab7a7931bc4  |    2 +
 .../testdata/fuzz/FuzzIdentifier/a4ce8510de4da361  |    2 +
 .../testdata/fuzz/FuzzIdentifier/a5833806503a0d20  |    2 +
 .../testdata/fuzz/FuzzIdentifier/a595c2930c69a903  |    2 +
 .../testdata/fuzz/FuzzIdentifier/ab73d083e8e43971  |    2 +
 .../testdata/fuzz/FuzzIdentifier/ad4c4ad6237bb964  |    2 +
 .../testdata/fuzz/FuzzIdentifier/af9e1ebfb8d2795d  |    2 +
 .../testdata/fuzz/FuzzIdentifier/b128ad1323911a0d  |    2 +
 .../testdata/fuzz/FuzzIdentifier/b3feba13964d5945  |    2 +
 .../testdata/fuzz/FuzzIdentifier/b41d082073a2bebc  |    2 +
 .../testdata/fuzz/FuzzIdentifier/b48b96f658bda199  |    2 +
 .../testdata/fuzz/FuzzIdentifier/b6073b717a32efea  |    2 +
 .../testdata/fuzz/FuzzIdentifier/b70f41cf6885f569  |    2 +
 .../testdata/fuzz/FuzzIdentifier/b8dadd1180c17fc2  |    2 +
 .../testdata/fuzz/FuzzIdentifier/bc4962e0586168dd  |    2 +
 .../testdata/fuzz/FuzzIdentifier/bee82b5732ad61c2  |    2 +
 .../testdata/fuzz/FuzzIdentifier/c59644d3f3881a96  |    2 +
 .../testdata/fuzz/FuzzIdentifier/c61c2d3db1f59301  |    2 +
 .../testdata/fuzz/FuzzIdentifier/ca57023a06a80b6f  |    2 +
 .../testdata/fuzz/FuzzIdentifier/cb2b19dce8ab4792  |    2 +
 .../testdata/fuzz/FuzzIdentifier/cbb1fd2d98956b9f  |    2 +
 .../testdata/fuzz/FuzzIdentifier/cea400674b589d15  |    2 +
 .../testdata/fuzz/FuzzIdentifier/cef254100bb1d3ec  |    2 +
 .../testdata/fuzz/FuzzIdentifier/cf37f09b95c8bad1  |    2 +
 .../testdata/fuzz/FuzzIdentifier/d10d0ab0376ef2c6  |    2 +
 .../testdata/fuzz/FuzzIdentifier/d15249b25edd04e1  |    2 +
 .../testdata/fuzz/FuzzIdentifier/d1a9e9faf54d8eb4  |    2 +
 .../testdata/fuzz/FuzzIdentifier/d43cc2dfd7b882e3  |    2 +
 .../testdata/fuzz/FuzzIdentifier/dc8d3d87a20bf6bd  |    2 +
 .../testdata/fuzz/FuzzIdentifier/dcad439aaec6c2f6  |    2 +
 .../testdata/fuzz/FuzzIdentifier/dd271580db144444  |    2 +
 .../testdata/fuzz/FuzzIdentifier/e257a0a06a6d0ddd  |    2 +
 .../testdata/fuzz/FuzzIdentifier/e2927b2f113531c2  |    2 +
 .../testdata/fuzz/FuzzIdentifier/e2b8af39f88d630c  |    2 +
 .../testdata/fuzz/FuzzIdentifier/e43666abfc98f368  |    2 +
 .../testdata/fuzz/FuzzIdentifier/e55caa61264144d4  |    2 +
 .../testdata/fuzz/FuzzIdentifier/e758baca4af7c7b3  |    2 +
 .../testdata/fuzz/FuzzIdentifier/ec1cb26f1a43547c  |    2 +
 .../testdata/fuzz/FuzzIdentifier/ee4745c7324edeaf  |    2 +
 .../testdata/fuzz/FuzzIdentifier/f080234fd9c3be57  |    2 +
 .../testdata/fuzz/FuzzIdentifier/f34f2012d2974cb0  |    2 +
 .../testdata/fuzz/FuzzIdentifier/f3a15bf1ad31abb1  |    2 +
 .../testdata/fuzz/FuzzIdentifier/f5b1055fe63bbb4f  |    2 +
 .../testdata/fuzz/FuzzIdentifier/f6c3d89cb56eb2f0  |    2 +
 .../testdata/fuzz/FuzzIdentifier/f85456d0b9f26fbe  |    2 +
 .../testdata/fuzz/FuzzIdentifier/fd22c094ae02673c  |    2 +
 .../testdata/fuzz/FuzzIdentifier/fd474a797a00ff71  |    2 +
 .../testdata/fuzz/FuzzIdentifier/fe2500ec53808c61  |    2 +
 internal/sqlbuild/testdata/mysql/delete_drop.sql   |    1 +
 .../testdata/mysql/delete_drop_cascade.sql         |    1 +
 internal/sqlbuild/testdata/mysql/delete_rows.sql   |    2 +
 .../sqlbuild/testdata/mysql/delete_truncate.sql    |    1 +
 .../testdata/mysql/delete_truncate_restart.sql     |    1 +
 internal/sqlbuild/testdata/mysql/insert.sql        |    2 +
 .../testdata/mysql/insert_skip_conflict.sql        |    2 +
 internal/sqlbuild/testdata/mysql/select.sql        |    3 +
 internal/sqlbuild/testdata/mysql/select_all.sql    |    2 +
 internal/sqlbuild/testdata/mysql/select_ilike.sql  |    3 +
 internal/sqlbuild/testdata/mysql/select_null.sql   |    3 +
 .../sqlbuild/testdata/mysql/select_ordered.sql     |    2 +
 internal/sqlbuild/testdata/mysql/update.sql        |    2 +
 internal/sqlbuild/testdata/mysql/upsert.sql        |    2 +
 .../sqlbuild/testdata/mysql/upsert_nothing.sql     |    2 +
 .../sqlbuild/testdata/postgres/delete_drop.sql     |    1 +
 .../testdata/postgres/delete_drop_cascade.sql      |    1 +
 .../sqlbuild/testdata/postgres/delete_rows.sql     |    2 +
 .../sqlbuild/testdata/postgres/delete_truncate.sql |    1 +
 .../testdata/postgres/delete_truncate_restart.sql  |    1 +
 internal/sqlbuild/testdata/postgres/insert.sql     |    3 +
 .../testdata/postgres/insert_skip_conflict.sql     |    3 +
 internal/sqlbuild/testdata/postgres/select.sql     |    3 +
 internal/sqlbuild/testdata/postgres/select_all.sql |    2 +
 .../sqlbuild/testdata/postgres/select_ilike.sql    |    3 +
 .../sqlbuild/testdata/postgres/select_null.sql     |    3 +
 .../sqlbuild/testdata/postgres/select_ordered.sql  |    2 +
 internal/sqlbuild/testdata/postgres/update.sql     |    3 +
 internal/sqlbuild/testdata/postgres/upsert.sql     |    3 +
 .../sqlbuild/testdata/postgres/upsert_nothing.sql  |    3 +
 internal/sqlguard/admit.go                         |  245 +
 internal/sqlguard/attack_test.go                   |  344 ++
 internal/sqlguard/dialect.go                       |  260 +
 internal/sqlguard/doc.go                           |   53 +
 internal/sqlguard/sqlguard.go                      |  443 ++
 internal/sqlguard/sqlguard_test.go                 |  338 ++
 internal/sqlnode/export_test.go                    |   11 +
 internal/sqlnode/guard_test.go                     |  126 +
 internal/sqlnode/internal_test.go                  |  251 +
 internal/sqlnode/introspect.go                     |  240 +
 internal/sqlnode/policy_test.go                    |  243 +
 internal/sqlnode/sqlnode.go                        |  905 ++-
 internal/sqlnode/sqlnode_test.go                   |  108 +-
 internal/web/dist/index.html                       |    1 -
 internal/web/embed.go                              |  459 +-
 internal/web/embed_test.go                         |  335 +-
 internal/web/placeholder/index.html                |   17 +
 internal/webhook/export_test.go                    |    4 +-
 internal/webhook/form.go                           |  262 +
 internal/webhook/form_test.go                      |  169 +
 internal/webhook/jwt.go                            |  144 +
 internal/webhook/jwt_test.go                       |  212 +
 internal/webhook/lifecycle.go                      |    6 +-
 internal/webhook/lifecycle_test.go                 |   10 +-
 internal/webhook/request_lifecycle.go              |  431 +-
 internal/webhook/request_lifecycle_test.go         |  411 ++
 internal/webhook/require_auth.go                   |   74 +
 internal/webhook/require_auth_test.go              |  367 ++
 internal/webhook/route_label_test.go               |  172 +
 internal/webhook/shape.go                          |  328 +-
 internal/webhook/shape_test.go                     |  180 +-
 internal/webhook/webhook.go                        |  954 ++-
 internal/webhook/webhook_test.go                   | 1160 +++-
 internal/workflow/catalog_scope.go                 |   39 +
 internal/workflow/compiler.go                      |  272 +-
 internal/workflow/compiler_test.go                 |  215 +
 internal/workflow/compiler_visibility_test.go      |  280 +
 internal/workflow/document.go                      |    4 +
 internal/workflow/document_test.go                 |    8 +-
 internal/workflow/lifecycle.go                     |   51 +
 internal/workflow/typeversion_test.go              |    2 +-
 migrations/.gitkeep                                |    0
 migrations/embed.go                                |   27 +
 migrations/postgres/000001_baseline.down.sql       |   23 +
 migrations/postgres/000001_baseline.up.sql         |  192 +
 .../postgres/000002_workflow_history.down.sql      |   11 +
 migrations/postgres/000002_workflow_history.up.sql |   30 +
 migrations/postgres/000003_identity.down.sql       |   15 +
 migrations/postgres/000003_identity.up.sql         |   75 +
 .../postgres/000004_execution_indexes.down.sql     |    5 +
 .../postgres/000004_execution_indexes.up.sql       |   26 +
 migrations/postgres/000005_datastores.down.sql     |   10 +
 migrations/postgres/000005_datastores.up.sql       |   48 +
 migrations/postgres/000006_vector_store.down.sql   |   19 +
 migrations/postgres/000006_vector_store.up.sql     |  155 +
 .../postgres/000008_secret_bindings.down.sql       |    6 +
 migrations/postgres/000008_secret_bindings.up.sql  |   29 +
 .../postgres/000009_execution_waits.down.sql       |    6 +
 migrations/postgres/000009_execution_waits.up.sql  |   40 +
 .../000010_execution_reclaim_count.down.sql        |    7 +
 .../postgres/000010_execution_reclaim_count.up.sql |   17 +
 .../000011_webhook_path_label_index.down.sql       |   12 +
 .../000011_webhook_path_label_index.up.sql         |   22 +
 .../000012_workflow_import_diagnostics.down.sql    |    9 +
 .../000012_workflow_import_diagnostics.up.sql      |   29 +
 .../postgres/000013_node_run_response.down.sql     |    9 +
 .../postgres/000013_node_run_response.up.sql       |   28 +
 .../000014_webhook_route_backfill.down.sql         |   14 +
 .../postgres/000014_webhook_route_backfill.up.sql  |   62 +
 migrations/sqlite/000001_baseline.down.sql         |   22 +
 migrations/sqlite/000001_baseline.up.sql           |  185 +
 migrations/sqlite/000002_workflow_history.down.sql |   11 +
 migrations/sqlite/000002_workflow_history.up.sql   |   29 +
 migrations/sqlite/000003_identity.down.sql         |   14 +
 migrations/sqlite/000003_identity.up.sql           |   73 +
 .../sqlite/000004_execution_indexes.down.sql       |    5 +
 migrations/sqlite/000004_execution_indexes.up.sql  |   21 +
 migrations/sqlite/000005_datastores.down.sql       |   10 +
 migrations/sqlite/000005_datastores.up.sql         |   47 +
 migrations/sqlite/000006_vector_store.down.sql     |    6 +
 migrations/sqlite/000006_vector_store.up.sql       |   29 +
 migrations/sqlite/000008_secret_bindings.down.sql  |    6 +
 migrations/sqlite/000008_secret_bindings.up.sql    |   29 +
 migrations/sqlite/000009_execution_waits.down.sql  |    6 +
 migrations/sqlite/000009_execution_waits.up.sql    |   39 +
 .../sqlite/000010_execution_reclaim_count.down.sql |    7 +
 .../sqlite/000010_execution_reclaim_count.up.sql   |   17 +
 .../000011_webhook_path_label_index.down.sql       |   12 +
 .../sqlite/000011_webhook_path_label_index.up.sql  |   22 +
 .../000012_workflow_import_diagnostics.down.sql    |    9 +
 .../000012_workflow_import_diagnostics.up.sql      |   24 +
 .../sqlite/000013_node_run_response.down.sql       |    9 +
 migrations/sqlite/000013_node_run_response.up.sql  |   23 +
 .../sqlite/000014_webhook_route_backfill.down.sql  |   14 +
 .../sqlite/000014_webhook_route_backfill.up.sql    |   58 +
 nodes/ai.go                                        | 3269 +++++++++-
 nodes/ai_mcp_test.go                               |  502 ++
 nodes/ai_ollama_test.go                            |  413 ++
 nodes/ai_test.go                                   | 2241 ++++++-
 nodes/ai_tools_test.go                             |  519 ++
 nodes/annotation.go                                |    6 +-
 nodes/apostrophe_live_test.go                      |   43 +
 nodes/assignments.go                               |  179 +
 nodes/bindings_test.go                             |   17 +-
 nodes/code.go                                      |  122 +-
 nodes/code_test.go                                 |  101 +-
 nodes/conditions.go                                |  139 +
 nodes/core.go                                      |  190 +-
 nodes/database.go                                  |  327 +-
 nodes/database_test.go                             |  765 ++-
 nodes/datastore.go                                 | 1233 ++++
 nodes/datastore_test.go                            |  680 +++
 nodes/datastore_tool_test.go                       |  758 +++
 nodes/datetime.go                                  |  476 ++
 nodes/datetime_test.go                             |  404 ++
 nodes/embedscope.go                                |  217 +
 nodes/embedscope_test.go                           |  288 +
 nodes/error_workflow.go                            |  227 +
 nodes/error_workflow_test.go                       |  118 +
 nodes/executors.go                                 |  670 ++-
 nodes/executors_test.go                            |  341 +-
 nodes/flow.go                                      |  457 ++
 nodes/flow_test.go                                 |  464 ++
 nodes/http.go                                      |  379 +-
 nodes/http_test.go                                 |  347 +-
 nodes/jscode.go                                    |  172 +
 nodes/jscode_test.go                               |  100 +
 nodes/loop.go                                      |  166 +-
 nodes/mysql_v2.go                                  |  199 +
 nodes/mysql_v2_test.go                             |  181 +
 nodes/pgvector.go                                  | 1236 ++++
 nodes/pgvector_test.go                             |  493 ++
 nodes/postgres_v2.go                               |  633 ++
 nodes/postgres_v2_test.go                          |  231 +
 nodes/presentation_test.go                         |   39 +-
 nodes/routing.go                                   |    6 +-
 nodes/sql_options.go                               |  569 ++
 nodes/sql_options_live_test.go                     |  621 ++
 nodes/sql_options_test.go                          |  257 +
 nodes/sqlite_attach_test.go                        |  161 +
 nodes/subworkflow.go                               |  427 ++
 nodes/subworkflow_calls_test.go                    |   90 +
 nodes/telegram.go                                  |   20 +-
 nodes/telegram_download.go                         |   49 +-
 nodes/telegram_lifecycle.go                        |   13 +-
 nodes/telegram_test.go                             |   24 +-
 nodes/testdata/n8n_chat_model_options.json         |   38 +
 nodes/testdata/n8n_sql_options.json                |   17 +
 nodes/transform.go                                 |  767 +++
 nodes/transform_test.go                            |  315 +
 nodes/unsupported.go                               |   22 +-
 nodes/wait.go                                      |  383 ++
 nodes/webhook.go                                   |  727 ++-
 packs/gowa/GAPS.md                                 |   42 +
 packs/gowa/README.md                               |    7 +
 packs/telegram/telegram.go                         |    8 +-
 packs/telegram/telegram_test.go                    |   20 +-
 packs/waha/README.md                               |   22 +
 packs/waha/manifest-202409.json                    |   11 +-
 packs/waha/manifest-202502.json                    |   11 +-
 packs/waha/pack-trigger-202409.json                |   11 +-
 packs/waha/pack-trigger-202502.json                |   11 +-
 packs/waha/waha.go                                 |   93 +-
 packs/waha/waha_test.go                            |  416 +-
 packs/waha/webhook-lifecycle.json                  |   14 +
 pkg/sdk/.gitkeep                                   |    0
 pkg/sdk/doc.go                                     |   49 +
 pkg/sdk/example/echo/main.go                       |   35 +
 pkg/sdk/sdk.go                                     |   75 +
 pkg/sdk/sdk_test.go                                |   80 +
 pkg/sdk/wasm_exec_test.go                          |   86 +
 scripts/check-coordinates.sh                       |   87 +
 scripts/config-reference.go                        |  402 ++
 scripts/config-reference_test.go                   |   87 +
 scripts/docker-tags.sh                             |   84 +
 scripts/e2e-stub.mjs                               |   50 +
 scripts/generate-api-reference.mjs                 |  416 ++
 scripts/smoke-dev.sh                               |   27 +
 scripts/smoke-docker.sh                            |   13 +-
 scripts/smoke-postgres.sh                          |   43 +-
 sdk/CHANGELOG.md                                   |   22 +
 sdk/LICENSE                                        |  202 +
 sdk/README.md                                      |  274 +-
 sdk/RELEASING.md                                   |  188 +
 sdk/examples/host-page/README.md                   |   61 +-
 sdk/examples/host-page/index.html                  |   31 +-
 sdk/examples/host-page/package.json                |   13 +
 sdk/examples/host-page/server.mjs                  |   87 +-
 sdk/examples/reference-host/README.md              |  144 +
 sdk/examples/reference-host/package.json           |   13 +
 sdk/examples/reference-host/server.mjs             |  410 ++
 sdk/examples/reference-host/tenant.html            |  101 +
 sdk/package.json                                   |   29 +-
 sdk/pnpm-lock.yaml                                 |    3 +
 sdk/scripts/check-example.mjs                      |  320 +
 sdk/scripts/check-package.mjs                      |  315 +
 sdk/scripts/dump-openapi.mjs                       |   13 +
 sdk/scripts/lib/pack.mjs                           |   77 +
 sdk/scripts/lib/release.mjs                        |  266 +
 sdk/scripts/release.mjs                            |  149 +
 sdk/src/browser.ts                                 |  147 +-
 sdk/src/generated/models.ts                        | 3971 +++++++++++--
 sdk/src/http.ts                                    |   55 +-
 sdk/src/server.ts                                  |  856 ++-
 sdk/src/version.ts                                 |   15 +-
 sdk/test/browser.test.ts                           |  140 +
 sdk/test/datastore-live.test.mjs                   |  100 +
 sdk/test/operation-coverage.test.mjs               |  193 +
 sdk/test/operations.test.ts                        |  220 +
 sdk/test/release-workflow.test.mjs                 |  223 +
 sdk/test/release.test.mjs                          |  390 ++
 sdk/test/server.test.ts                            |  439 +-
 sdk/test/version.test.mjs                          |   40 +
 sidecar/doc.go                                     |   49 +
 sidecar/fixture/echo.js                            |   74 +
 sidecar/fixture_test.go                            |   98 +
 sidecar/protocol.go                                |   98 +
 sidecar/sidecar.go                                 |  494 ++
 sidecar/sidecar_test.go                            |  433 ++
 web/package.json                                   |    1 +
 web/pnpm-lock.yaml                                 |   15 +
 web/src/app.css                                    |   33 +-
 web/src/lib/api/generated/admin/admin.ts           |  957 +++
 web/src/lib/api/generated/auth/auth.ts             |  760 +++
 .../lib/api/generated/credentials/credentials.ts   |  135 +-
 .../datastore-columns/datastore-columns.ts         |  363 ++
 .../api/generated/datastore-rows/datastore-rows.ts |  902 +++
 web/src/lib/api/generated/datastores/datastores.ts |  659 +++
 web/src/lib/api/generated/embed/embed.ts           |    2 +-
 web/src/lib/api/generated/executions/executions.ts |    2 +-
 web/src/lib/api/generated/interop/interop.ts       |  115 +-
 web/src/lib/api/generated/models/aPIKeyResource.ts |   20 +
 web/src/lib/api/generated/models/assignment.ts     |   14 +
 web/src/lib/api/generated/models/cSVImportIssue.ts |   14 +
 .../lib/api/generated/models/cSVImportReport.ts    |   17 +
 .../generated/models/clearedDatastoreOutputBody.ts |   13 +
 .../api/generated/models/createAPIKeyInputBody.ts  |   17 +
 .../generated/models/createDatastoreInputBody.ts   |   23 +
 .../models/createStreamTicketInputBody.ts          |   17 +
 .../models/createTenantAPIKeyInputBody.ts          |   17 +
 .../api/generated/models/createTenantInputBody.ts  |   24 +
 .../generated/models/createTenantUserInputBody.ts  |   29 +
 .../api/generated/models/createdAPIKeyResource.ts  |   18 +
 .../api/generated/models/datastoreColumnInput.ts   |   22 +
 .../generated/models/datastoreColumnResource.ts    |   14 +
 .../generated/models/datastoreListOutputBody.ts    |   15 +
 .../lib/api/generated/models/datastoreResource.ts  |   17 +
 web/src/lib/api/generated/models/definition.ts     |    1 +
 .../api/generated/models/deleteRowsInputBody.ts    |   15 +
 .../api/generated/models/deleteRowsOutputBody.ts   |   16 +
 .../models/deleteRowsOutputBodyRowsItem.ts         |    9 +
 .../lib/api/generated/models/embedSessionBody.ts   |   11 +-
 .../api/generated/models/embedSessionResource.ts   |    1 +
 .../generated/models/executionNodeRunResource.ts   |    1 +
 .../generated/models/executionRequestResource.ts   |    1 +
 .../lib/api/generated/models/executionResource.ts  |    4 +
 .../lib/api/generated/models/executionSummary.ts   |    2 +
 .../api/generated/models/executionWaitingEvent.ts  |   24 +
 .../generated/models/exportDatastoreRowsParams.ts  |   14 +
 web/src/lib/api/generated/models/filter.ts         |   14 +
 .../lib/api/generated/models/filterCondition.ts    |   13 +
 .../lib/api/generated/models/getDatastoreRow200.ts |    9 +
 web/src/lib/api/generated/models/index.ts          |   68 +
 .../api/generated/models/insertDatastoreRow201.ts  |    9 +
 .../lib/api/generated/models/insertRowInputBody.ts |   15 +
 .../generated/models/insertRowInputBodyValues.ts   |   12 +
 .../api/generated/models/listAPIKeysOutputBody.ts  |   15 +
 .../lib/api/generated/models/listApiKeysParams.ts  |   20 +
 .../api/generated/models/listCredentialsParams.ts  |   20 +
 .../generated/models/listDatastoreRowsParams.ts    |   37 +
 .../api/generated/models/listDatastoresParams.ts   |   20 +
 .../api/generated/models/listSchedulesParams.ts    |   20 +
 .../generated/models/listTenantUsersOutputBody.ts  |   15 +
 .../api/generated/models/listTenantsOutputBody.ts  |   15 +
 .../generated/models/listWorkflowVersionsParams.ts |   20 +
 .../api/generated/models/listWorkflowsParams.ts    |   20 +
 .../api/generated/models/loadOptionsInputBody.ts   |    2 +
 .../lib/api/generated/models/loadSchemaResource.ts |   17 +
 web/src/lib/api/generated/models/loginInputBody.ts |   24 +
 web/src/lib/api/generated/models/mapperColumn.ts   |   21 +
 web/src/lib/api/generated/models/node.ts           |    1 +
 .../lib/api/generated/models/principalResource.ts  |   24 +
 .../lib/api/generated/models/propertyDefinition.ts |    8 +
 web/src/lib/api/generated/models/propertyMode.ts   |   19 +
 .../generated/models/publishVersionInputBody.ts    |   17 +
 .../models/renameDatastoreColumnInputBody.ts       |   17 +
 .../generated/models/renameDatastoreInputBody.ts   |   17 +
 .../generated/models/resourceMapperDeclaration.ts  |   15 +
 .../lib/api/generated/models/rowListOutputBody.ts  |   16 +
 .../generated/models/rowListOutputBodyItemsItem.ts |    9 +
 .../api/generated/models/runWorkflowInputBody.ts   |    2 +
 .../generated/models/setUserPasswordInputBody.ts   |   18 +
 .../models/streamExecutionEvents200Item.ts         |    9 +
 .../api/generated/models/streamTicketResource.ts   |   16 +
 web/src/lib/api/generated/models/tenantResource.ts |   17 +
 .../api/generated/models/testCredentialResource.ts |    3 +
 .../lib/api/generated/models/testPayloadBody.ts    |   22 +
 .../api/generated/models/testPayloadBodyFields.ts  |   12 +
 .../api/generated/models/updateRowsInputBody.ts    |   18 +
 .../generated/models/updateRowsInputBodyValues.ts  |   12 +
 .../api/generated/models/updateRowsOutputBody.ts   |   16 +
 .../models/updateRowsOutputBodyRowsItem.ts         |    9 +
 .../lib/api/generated/models/upsertRowInputBody.ts |   18 +
 .../generated/models/upsertRowInputBodyValues.ts   |   12 +
 .../api/generated/models/upsertRowOutputBody.ts    |   17 +
 .../models/upsertRowOutputBodyRowsItem.ts          |    9 +
 web/src/lib/api/generated/models/userResource.ts   |   18 +
 .../generated/models/workflowDiagnosticsParams.ts  |   14 +
 .../models/workflowDiagnosticsResource.ts          |   20 +
 .../api/generated/models/workflowDocumentInput.ts  |    2 +
 .../models/workflowPublishEventResource.ts         |   19 +
 .../models/workflowPublishEventResourceAction.ts   |   16 +
 .../models/workflowVersionListResource.ts          |   17 +
 .../models/workflowVersionSummaryResource.ts       |   23 +
 web/src/lib/api/generated/nodes/nodes.ts           |  109 +-
 web/src/lib/api/generated/schedules/schedules.ts   |   32 +-
 .../workflow-lifecycle/workflow-lifecycle.ts       |  316 +-
 web/src/lib/api/generated/workflows/workflows.ts   |  242 +-
 web/src/lib/api/http.test.ts                       |   79 +-
 web/src/lib/api/http.ts                            |   72 +
 .../lib/components/dashboard/dashboard-nav.svelte  |   27 +-
 .../lib/components/dashboard/list-states.svelte    |  136 +
 .../components/dashboard/synced-checkbox.svelte    |   44 +
 .../lib/components/ui/sheet/sheet-content.svelte   |   11 +-
 web/src/lib/components/ui/table/index.ts           |   28 +
 web/src/lib/components/ui/table/table-body.svelte  |   15 +
 .../lib/components/ui/table/table-caption.svelte   |   20 +
 web/src/lib/components/ui/table/table-cell.svelte  |   15 +
 .../lib/components/ui/table/table-footer.svelte    |   20 +
 web/src/lib/components/ui/table/table-head.svelte  |   15 +
 .../lib/components/ui/table/table-header.svelte    |   20 +
 web/src/lib/components/ui/table/table-row.svelte   |   15 +
 web/src/lib/components/ui/table/table.svelte       |   17 +
 .../workflow-editor/activation-notices.svelte      |  120 +
 .../workflow-editor/canvas-bridge.svelte           |   39 +
 .../components/workflow-editor/canvas-edge.svelte  |   81 +
 .../components/workflow-editor/canvas-node.svelte  |  396 +-
 .../workflow-editor/editor-controls.svelte         |   44 +
 .../workflow-editor/execution-canvas-node.svelte   |   49 +-
 .../components/workflow-editor/node-picker.svelte  |  148 +-
 .../workflow-editor/properties-panel.svelte        |  192 +-
 .../workflow-editor/property-field.svelte          |  935 ++-
 .../workflow-editor/version-panel.svelte           |  557 ++
 .../workflow-editor/workflow-editor.svelte         | 1075 +++-
 web/src/lib/dashboard/cursor-page.test.ts          |  154 +
 web/src/lib/dashboard/cursor-page.ts               |  121 +
 web/src/lib/dashboard/execution-list.test.ts       |  102 +
 web/src/lib/dashboard/execution-list.ts            |  106 +
 web/src/lib/dashboard/list-state.test.ts           |   65 +
 web/src/lib/dashboard/list-state.ts                |   69 +
 web/src/lib/dashboard/nav-sections.test.ts         |   39 +
 web/src/lib/dashboard/request-guard.test.ts        |   55 +
 web/src/lib/dashboard/request-guard.ts             |   44 +
 web/src/lib/dashboard/workflow-list.test.ts        |  101 +
 web/src/lib/dashboard/workflow-list.ts             |  122 +
 web/src/lib/datastore/columns.test.ts              |   97 +
 web/src/lib/datastore/columns.ts                   |   98 +
 web/src/lib/datastore/transfer.test.ts             |   67 +
 web/src/lib/datastore/transfer.ts                  |  102 +
 web/src/lib/embed/embed-editor.svelte              |  225 +-
 web/src/lib/embed/session.svelte.ts                |   95 +-
 web/src/lib/embed/session.test.ts                  |   99 +-
 web/src/lib/type-guards.ts                         |   13 +
 web/src/lib/workflow-editor/activation.test.ts     |  130 +
 web/src/lib/workflow-editor/activation.ts          |  108 +
 web/src/lib/workflow-editor/assignments.test.ts    |   82 +
 web/src/lib/workflow-editor/assignments.ts         |   89 +
 web/src/lib/workflow-editor/authoring.test.ts      |  118 +
 web/src/lib/workflow-editor/canvas-actions.ts      |   14 +
 web/src/lib/workflow-editor/catalog.test.ts        |   99 +
 web/src/lib/workflow-editor/catalog.ts             |   99 +
 web/src/lib/workflow-editor/clipboard.test.ts      |  203 +
 web/src/lib/workflow-editor/clipboard.ts           |  293 +
 web/src/lib/workflow-editor/collection.test.ts     |  131 +
 web/src/lib/workflow-editor/collection.ts          |  148 +
 web/src/lib/workflow-editor/conditions.test.ts     |  134 +
 web/src/lib/workflow-editor/conditions.ts          |  220 +
 web/src/lib/workflow-editor/credentials.test.ts    |   39 +
 web/src/lib/workflow-editor/credentials.ts         |   29 +-
 web/src/lib/workflow-editor/document.test.ts       |  172 +-
 web/src/lib/workflow-editor/document.ts            |  316 +-
 web/src/lib/workflow-editor/event-stream.svelte.ts |   29 +-
 web/src/lib/workflow-editor/event-stream.test.ts   |   21 +-
 web/src/lib/workflow-editor/execution.test.ts      |   16 +
 web/src/lib/workflow-editor/execution.ts           |    9 +-
 .../lib/workflow-editor/expression-assist.test.ts  |  103 +
 web/src/lib/workflow-editor/expression-assist.ts   |  141 +
 .../lib/workflow-editor/expression-grammar.test.ts |   49 +
 web/src/lib/workflow-editor/expression-grammar.ts  |   49 +
 .../lib/workflow-editor/fixed-collection.test.ts   |  131 +
 web/src/lib/workflow-editor/fixed-collection.ts    |   75 +
 web/src/lib/workflow-editor/history-diff.test.ts   |  273 +
 web/src/lib/workflow-editor/history-diff.ts        |  Bin 0 -> 10556 bytes
 web/src/lib/workflow-editor/history.test.ts        |   68 +
 web/src/lib/workflow-editor/history.ts             |   93 +
 .../lib/workflow-editor/import-diagnostics.test.ts |   41 +
 web/src/lib/workflow-editor/import-diagnostics.ts  |   92 +
 web/src/lib/workflow-editor/layout.test.ts         |  275 +
 web/src/lib/workflow-editor/layout.ts              |  319 +
 web/src/lib/workflow-editor/loader-cache.test.ts   |  116 +
 web/src/lib/workflow-editor/loader-cache.ts        |   97 +
 web/src/lib/workflow-editor/node-visual.test.ts    |   56 +-
 web/src/lib/workflow-editor/node-visual.ts         |   92 +-
 web/src/lib/workflow-editor/parameter.test.ts      |   21 +-
 web/src/lib/workflow-editor/parameter.ts           |   16 +
 web/src/lib/workflow-editor/ports.test.ts          |  243 +-
 web/src/lib/workflow-editor/ports.ts               |  125 +-
 .../lib/workflow-editor/resource-locator.test.ts   |  112 +
 web/src/lib/workflow-editor/resource-locator.ts    |  100 +
 .../lib/workflow-editor/resource-mapper.test.ts    |  121 +
 web/src/lib/workflow-editor/resource-mapper.ts     |  111 +
 web/src/lib/workflow-editor/run-trigger.test.ts    |   75 +
 web/src/lib/workflow-editor/run-trigger.ts         |   39 +
 web/src/lib/workflow-editor/shortcuts.test.ts      |  109 +
 web/src/lib/workflow-editor/shortcuts.ts           |  139 +
 web/src/lib/workflow-editor/sticky.test.ts         |   37 +
 web/src/lib/workflow-editor/sticky.ts              |   75 +
 web/src/lib/workflow-editor/validation.test.ts     |   41 +-
 web/src/lib/workflow-editor/validation.ts          |   38 +-
 .../lib/workflow-editor/version-history.test.ts    |  191 +
 web/src/lib/workflow-editor/version-history.ts     |  156 +
 web/src/lib/workflow-editor/visibility.ts          |   30 +-
 web/src/lib/workflow-editor/workflow-cache.test.ts |   46 +
 web/src/lib/workflow-editor/workflow-cache.ts      |   33 +
 web/src/routes/(dashboard)/+layout.svelte          |  100 +-
 .../routes/(dashboard)/app/workflows/+page.svelte  |  529 +-
 .../(dashboard)/app/workflows/[id]/+page.svelte    |  481 +-
 .../app/workflows/[id]/export-dialog.svelte        |  120 +
 .../app/workflows/diagnostics-section.svelte       |  120 +
 .../(dashboard)/app/workflows/import-dialog.svelte |  226 +
 .../app/workflows/import-report-drawer.svelte      |   60 +
 .../(dashboard)/app/workflows/import-report.svelte |  142 +
 .../routes/(dashboard)/credentials/+page.svelte    |  239 +-
 web/src/routes/(dashboard)/datastores/+page.svelte |  232 +
 .../(dashboard)/datastores/[id]/+page.svelte       |  959 +++
 web/src/routes/(dashboard)/executions/+page.svelte |  365 +-
 .../(dashboard)/executions/[id]/+page.svelte       |  224 +-
 web/src/routes/(dashboard)/schedules/+page.svelte  |  180 +-
 web/src/routes/(dashboard)/settings/+page.svelte   |  317 +-
 web/src/routes/+page.svelte                        |    8 +-
 web/src/routes/approve/[token]/+page.svelte        |  173 +
 web/src/routes/embed/[id]/+page.svelte             |   12 +-
 web/src/routes/login/+page.svelte                  |   75 +
 web/vite.config.ts                                 |    7 +-
 1279 files changed, 271994 insertions(+), 6466 deletions(-)
```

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
