---
id: BUG-341sxn
title: Rename the Go module path off the unclaimed kilaslabs namespace
status: done
priority: high
labels:
    - dx
    - security
    - deferred
created: "2026-09-20T00:39:41Z"
updated: "2026-09-20T04:35:52Z"
---

Source: FEAT-edxxj7 finding "All published coordinates point at an unowned GitHub namespace kilaslabs". The distribution
coordinates were moved to the real owner (`kilaslab`, see FEAT-edxxj7) but the Go module path cannot be moved in the
same wave.

Deferred by decision (Main, 2026-09-20): `module github.com/kilaslabs/kilas-flow` in go.mod appears in 233 .go files as
an import path. A rename is an atomic repo-wide sweep, and with ~10 sibling agents holding uncommitted Go edits a
half-applied sweep is a guaranteed build break — the same failure mode as the LoadOptions field deletion earlier in
this epic, where one commit removed a struct field other slices still referenced. It needs a quiet tree, one owner, and
no concurrent Go writers.

Impact while it is deferred: `go get github.com/kilaslabs/kilas-flow/pkg/sdk` for community node authors resolves only
through GitHub's rename redirect for the repository, and `github.com/kilaslabs` is an unclaimed account name, so whoever
registers it could serve that module path. docs/guides/community-nodes.md documents the import path, so the doc and
go.mod must be changed together.

Work:
1. Confirm `github.com/kilaslabs/kilas-flow` cannot be claimed by anyone else (claim the org, or accept the risk).
2. `gofmt`-safe sweep: go.mod, every import in .go files, docs/guides/community-nodes.md, docs/reference/* that quote
   the path, sdk/ if it references it, and any `-ldflags`/build metadata.
3. `go build ./... && go vet ./... && go test ./...` on a quiet tree, plus `make docs-build` for the links.
4. Add the module path to the coordinates guard added by FEAT-edxxj7 (scripts/check-coordinates.sh excludes it today).

Acceptance:
- `grep -rn "kilaslabs" --include="*.go" --include="go.mod" .` returns nothing.
- The tree builds, tests pass, docs links resolve.
- The coordinates guard covers the module path with no exclusion.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-20.

- Base: `7ac3c8d9` (last commit at or before ticket created 2026-09-20)
- Commits (3):
  - `e5e5f9f6` — BUG-341sxn: the Go module path names the account that owns the repository
  - `64639963` — chore(pine): close EPIC-cfe7ny with the final verification record
  - `31c424f8` — chore(pine): file editor-loop, conditions-coercion, paging and follow-up tickets

## Progress 2026-09-20 (the rename itself)

Executed on a quiet tree: no other agent was running and the only uncommitted
files were `.pine/` tickets and untracked e2e specs — the condition the deferral
asked for.

Work item 1 was answered rather than postponed: `github.com/kilaslabs` is still
unclaimed (`gh api /users/kilaslabs` → 404, checked 2026-09-20), so the module
path could not be made safe by ownership and was moved to the account that
actually holds the repository. No exclusion remains in the coordinates guard, so
reintroducing the old name fails `make coordinates-check` in CI.

Verified on the committed tree: `go build ./...`, `go vet ./...`, `gofmt -l`
clean, `go test ./internal/nodepack/ -race -count=2`, `make coordinates-check`,
and `make docs-build` (43 pages, every internal link valid). The full suite has
one unrelated red package, tracked as BUG-rpkjpy.
