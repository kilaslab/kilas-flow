---
id: FEAT-8qyfh1
title: Decide and deliver the Code node compatibility story
status: done
priority: medium
labels:
    - nodes
    - parity
deps:
    - FEAT-v8k1tc
parent: EPIC-m42s3g
phase: p4
created: "2026-09-05T05:03:55Z"
updated: "2026-09-05T13:53:51Z"
---

## Scope

KilasFlow's Code node runs Go. `codeNode()` in `nodes/code.go` registers `kilasflow.code` with a `code` parameter whose description is "The body of func run(items []Item) ([]Item, error)", plus `timeoutSeconds` and `memoryMB`; `internal/runcode/runcode.go` compiles that source with `GOOS=wasip1 GOARCH=wasm` through `exec.CommandContext(… "build" …)` and runs the module under wazero. n8n's Code node runs JavaScript. The importer has no entry for `n8n-nodes-base.code` in `mappings` (`internal/interop/n8n/n8n.go`), so every imported Code node becomes `kilasflow.unsupported`, whose validator always fails — one Code node makes the whole workflow unactivatable, and the Code node is among the most-used nodes in the corpus.

The owner has already settled the JS question at the roadmap level: the JS sidecar is deferred to p8-2, so emulating n8n's Code node is not on the table in this phase. What is undecided, and what this ticket must decide and then deliver, is what actually happens to an imported JavaScript Code node — refused with a first-class diagnostic, or translated onto the Go node. That decision must be made once, here, and every other p4 ticket that meets a JavaScript escape hatch (Sort's `code` comparator, for one) must call into this ticket's mechanism rather than inventing its own.

Refusing only works if the alternative exists, and today it does not reliably. `internal/runcode/doc.go` still carries the open question in its own words — "compiling Go requires the full toolchain (~270MB), which cannot ship inside the distroless single binary. Resolve before Milestone 5 -- likely a separate compiler service" — and `ErrCompilerUnavailable` surfaces to the user as "this deployment cannot compile Code nodes" at run time, after the workflow was activated. The Go node also drops binary data in both directions (`CodeExecutor.Execute` moves only `item.JSON` into `runcode.Item` and only `JSON` back out) and has no equivalent of n8n's `runOnceForEachItem`, so it always runs once over the whole batch.

## Acceptance criteria

- [x] The decision is written into the ticket body and into `.pine/memory/code-node.md` as a durable learning, stating what an imported JavaScript or Python Code node becomes and why, so no later ticket relitigates it.
- [x] An imported `n8n-nodes-base.code` becomes a dedicated node type — not the generic `kilasflow.unsupported` — that preserves `jsCode`, `pythonCode`, `mode` and `language`, shows the original source read-only in the editor, and fails compilation with a message naming the node and the alternative.
- [x] The import diagnostic distinguishes "this workflow is blocked only by Code nodes" from "this workflow has other unsupported nodes", and names each Code node individually.
- [x] One refusal mechanism serves every JavaScript escape hatch in p4, and the p4-2 Sort `code` comparator uses it.
- [x] The Go toolchain question in `internal/runcode/doc.go` is answered, the doc comment no longer describes it as open, and a deployment that cannot compile reports it through `/api/v1/node-types` so the editor can say so before the workflow is saved, not after it runs.
- [x] The Go Code node carries binary through in both directions over the store from p3-8, instead of silently dropping it. **It already did** — FEAT-v8k1tc's binary work covered it; this ticket pins it with a test that would catch it being dropped again.
- [x] The Go Code node supports running once per item as well as once per batch, matching n8n's `mode`.
- [x] The p0 corpus report separates workflows blocked only by a Code node from workflows blocked for other reasons, and the counts are recorded below.

## The decision

**An imported JavaScript or Python Code node is refused, never translated.**

It becomes `kilasflow.foreignCode`: a first-class placeholder that keeps the original `jsCode` / `pythonCode`, `language` and `mode`, shows the source in the editor, exports back to `n8n-nodes-base.code` unchanged, and refuses to compile with a message naming the native node that most likely replaces it.

Translating is a compiler project with no correct stopping point. A one-line `items.map(…)` translates cleanly; the next body — a closure over `$input`, a regex whose semantics differ, `JSON.parse` on something that is not JSON — translates into Go that compiles and computes something *different*. Silently different is the one outcome this codebase has consistently refused, from `kilasflow.unsupported` onward.

It is **blocking**, not pass-through. A Code node that quietly passed its items along would let the workflow activate, run, produce plausible output, and be missing whatever the code was there to do.

Recorded in `.pine/memory/code-node.md` so no later ticket reopens it.

## Outcome

### The refusal, made worth having

A distinct node type rather than the generic placeholder, because the two are different problems: an unsupported node type is something this product has not built, and a Code node is something it deliberately has not — the source is right there, the user wrote it, and what they need is to be told which native node now does the job.

Named `foreignCode` rather than `jsCode`, because n8n carries Python under the same node type and a placeholder labelled JavaScript holding Python would be a small lie in the one place the user is reading closely.

`SuggestReplacement` is **a curated table, not a translator**: it recognises `.filter(`, `.sort(`, `.reduce(`, `.flatMap(`, `new Set(`, `fetch(`, `new Date(`, `.slice(` and `.map(` and names the node that replaces each — Filter, Sort, Aggregate or Summarize, Split Out, Remove Duplicates, HTTP Request, Date & Time, Limit, Set. It suggests; it never rewrites. The same function produces the sentence on import and the sentence in the node's own validator, so a user who reads the diagnostic and then opens the node is not told two different things.

**One mechanism, one wording.** `unsupportedScript` is the single refusal every JavaScript escape hatch produces, and Sort's `code` comparator now goes through it rather than carrying its own sentence. Three wordings for one situation is how a user concludes the three are different problems, and a test asserts both hatches refuse in the same words.

### The toolchain question, answered

`internal/runcode/doc.go` had carried it open since Milestone 5 was planned. The answer is that **`runcode.Compiler` is the seam** and a deployment supplies whichever implementation it has: `ToolchainCompiler` where `go` is on the PATH, nothing at all in the distroless image, or a compiler service behind the same interface for a hosted install — where `Cache`, already keyed by source hash, means each distinct body is built once for the whole installation.

What is explicitly **not** the answer is bundling the toolchain into the runtime image: it triples the image, puts a compiler on every machine that runs a workflow, and buys nothing a cache in front of one compiler does not buy more cheaply.

The rule that follows is the important part: **a user must never discover at run time that their deployment cannot compile.** `Definition.Unavailable` is stamped onto the catalogue on the way out, from a function rather than a startup snapshot — a compiler that comes back or goes away is picked up without a restart, and a snapshot would go stale in exactly the direction that misleads.

### The Go node

Per-item mode using n8n's own names, so an import needs no translation. It costs **one build either way**: the artifact is keyed by source hash, so running once per item multiplies sandbox calls and not compilations.

Binary already survived the round trip — user code sees JSON only, and the reference is re-attached positionally afterwards — so this ticket's contribution there is the test that would catch it being dropped again, over both modes.

### The corpus

| | Count |
| --- | ---: |
| Blocked only by a Code node | **0** / 39 |
| `n8n-nodes-base.code` instances | 3 |

**Zero, and that is the finding.** Three Code nodes exist across the public corpus, and every workflow containing one is blocked by something else as well — a missing credential, in each case. So replacing those Code nodes would not activate a single additional workflow today, which is exactly what the separated count is for: without it, three Code nodes look like three workflows this decision is costing, and they are not.

Activatable and runnable are unchanged at 13/39 and 3/39.

## Implementation Plan

Take the refusal, not the translation. Translating JavaScript to Go is a compiler project with no correct stopping point: a Code node body that looks like a one-line `items.map(…)` will translate, and the next one — closures over `$input`, a regex with JavaScript semantics, `JSON.parse` on a string that is not JSON — will translate into Go that compiles and computes something different. Silently different is the one outcome this codebase has consistently refused, from `kilasflow.unsupported` onward. The refusal must be much better than today's generic placeholder, though: a distinct node type in a new `nodes/jscode.go` that keeps the original source visible, and a diagnostic that tells the user which native node now does the job — p4-1 and p4-2 add Filter, Switch, Aggregate, Sort, Split Out, Summarize and Remove Duplicates precisely because those replace most real Code nodes. A curated pattern table that recognises common bodies and *suggests* a replacement is worth building; an automatic rewrite is not.

Keep it blocking. The placeholder's `Validate` must fail, like `nodes/unsupported.go`'s does, because a Code node that quietly passes items through is worse than one that refuses. What changes is the reporting: the import result should say "this workflow is one Code node away from running" rather than burying it in a list.

The harder half is making the Go node a real alternative. Decide the compiler story explicitly. There are three shapes: bundle the toolchain in the runtime image, which contradicts the single-binary distribution the PRD builds on; ship an optional compiler sidecar image that the main binary talks to over the existing `runcode.Compiler` interface, which `ToolchainCompiler` already abstracts; or precompile at save time in CI-like environments and ship artifacts. Recommend the sidecar: `runcode.Compiler` is already the seam, `Cache` already keys artifacts by source hash, and `CodeExecutor.Status` already exists so the editor can show compilation state without running the workflow. Whatever is chosen, surface availability in the node-types payload so `internal/api/handlers/nodes.go` reports it and the editor greys the node out — a user must not discover at run time that their deployment cannot compile.

Then close the two Go-node gaps in `nodes/code.go`: carry `item.Binary` into and out of `runcode.Item` over p3-8's store, and add a `mode` parameter so the executor can loop per item. Note that per-item mode multiplies compilation cache hits, not compilations — the artifact is keyed by source hash, so this is cheap.

Finally, keep p8-5's three prerequisites in view but out of scope: a new wazero runtime is built per call with the compilation cache unused, and the guest has zero host functions, so HTTP, credentials and binary data are impossible from inside user code today. The binary work in this ticket is plumbing at the executor boundary, not host functions inside the sandbox.

## References

- Roadmap plan, p4 section: `.pine/roadmap.md`.
- `.pine/roadmap.md` — the p4 "code" family and the locked decision "JS sidecar: deferred to the long tail"; entry V2-p8-2 (JS sidecar for programmatic community nodes); entry V2-p8-5 (native community module SDK and its three prerequisites); entry V2-p3-8 (binary data storage).
- PRD `gflow-prd-v1.md` §30 Go Code Node, §31 Go Code Security, §32 Go Code V1 Restrictions.
- Verified in this repository: `nodes/code.go` (`codeNode`, `CodeExecutor.Execute`, `CodeExecutor.Status`, `CompilationStatus`), `internal/runcode/doc.go` (the open toolchain question, verbatim), `internal/runcode/runcode.go` (`ErrCompilerUnavailable`, `ToolchainCompiler`, the `GOOS=wasip1 GOARCH=wasm` build), `internal/interop/n8n/n8n.go` (`mappings` has no `code` entry), `nodes/unsupported.go` (`validateUnsupportedConfiguration` always fails), `internal/api/handlers/nodes.go`.
- n8n 2.34.0 reference checkout (read-only, outside this repo): the type string `n8n-nodes-base.code` is confirmed present, shipping from `packages/nodes-base/nodes/Code/`.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `71f15dab` — chore(pine): open the V2 n8n-first epic
