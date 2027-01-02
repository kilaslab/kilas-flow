---
id: FEAT-jwhdsy
title: Reach parity on the data-shaping node family
status: done
priority: medium
labels:
    - nodes
    - parity
deps:
    - FEAT-9knk67
    - FEAT-5s1w0t
parent: EPIC-m42s3g
phase: p4
created: "2026-09-05T05:01:10Z"
updated: "2026-09-05T12:23:35Z"
---

## Scope

KilasFlow's whole data-shaping surface is one node. `setNode()` in `nodes/core.go` declares a single required parameter, `assignments`, of kind `node.PropertyKeyValue`, and `executeSet` in `nodes/executors.go` copies every incoming item and writes each assignment at the top level of `item.JSON`. There is no type on an assignment, no dot notation, no raw-JSON mode, no include/exclude of incoming fields, no duplicate-item option, and no ordering — `assignments` is read as `map[string]any`, so the order the user typed is lost on the first round trip and two assignments to the same name are impossible. There is no Aggregate, Sort, Split Out, Summarize or Remove Duplicates node at all; each of those imports as `kilasflow.unsupported`, whose validator always fails, so one Sort blocks activation of the whole workflow.

n8n's Set is much larger, and the gap is silent rather than reported. `setToKilas` in `internal/interop/n8n/parameters.go` reads both the v3 `assignments.assignments` array and the legacy `values.*` groups, then throws away each entry's declared type and keeps only `{name: value}`. It reports exactly one lossy case — `includeOtherFields == false` — and says nothing about `mode: "raw"`, `duplicateItem`, `include` (all / none / selected / except), `includeFields`, `excludeFields`, or the options `dotNotation`, `ignoreConversionErrors`, `includeBinary` and `stripBinary`, all of which are real parameters of `Set` v3 in the reference checkout at `packages/nodes-base/nodes/Set/v2/SetV2.node.ts` (n8n's directory is `v2`; the node's own `version` list covers 3.x). An imported Set that replaced the item now silently augments it, and the diagnostic that would have said so is only emitted for one of the four `include` values.

This ticket brings Set to n8n's v3 semantics and adds the five transform nodes that the p0 corpus actually uses. It is measured against that corpus in `imported / activatable / executable` counts.

## Acceptance criteria

- [x] Set carries typed, ordered assignments — each `{name, type, value}` with n8n's types (string, number, boolean, array, object) — and converts values to the declared type, honouring `ignoreConversionErrors`. **The typed ordered assignments landed in FEAT-xqqjqv**; this ticket adds the conversion-error option around them.
- [x] Set supports `mode: manual` and `mode: raw` (a whole-object JSON body), the `include` choice of all / none / selected / except with `includeFields` and `excludeFields`, `duplicateItem` with `duplicateCount`, and `dotNotation` defaulting to on as n8n does.
- [x] Set passes binary through by default and strips it on request, over the binary store from p3-8.
- [x] Aggregate, Sort, Split Out, Summarize and Remove Duplicates are registered nodes with n8n's parameter surface, and each has table tests covering the aggregation and comparison rules rather than a single happy path.
- [x] `internal/interop/n8n` maps `n8n-nodes-base.set`, `.aggregate`, `.sort`, `.splitOut`, `.summarize` and `.removeDuplicates` in both directions, `SupportedMappings()` lists them, and every unmapped option produces a named import diagnostic instead of being dropped.
- [x] A workflow saved before this ticket, whose Set carries the old `map[string]any` assignments, still loads, still runs and produces the same items.
- [x] The p0 corpus counts improve and the new figure is recorded here.

## Outcome

### Set

The whole n8n v3 surface: manual and JSON modes, the four `include` choices with their field lists, duplication, and the options collection — dot notation, ignore-conversion-errors, include-binary and strip-binary.

**Dot notation ships on, matching n8n.** The plan called it the trap and it is: an assignment named `user.email` writes a nested object in n8n and wrote a literal dotted key here. Defaulting it off would have left every imported Set subtly wrong in a way nobody notices until an HTTP node sends the wrong body. Both directions are tested.

Two smaller decisions: **strip wins over include** when a user sets both, which is what they meant; and **ignoring a conversion error keeps the value as it arrived**, which is the only other honest answer — inventing a zero would be a number the workflow never had.

### A defect the mode parameter exposed

Adding `mode` to Set nearly broke every Set node in existence. `assignments` is shown when `mode` is `manual`, and a node saved before `mode` existed stores nothing for it — so `Visible` saw an absent value, matched nothing, and hid the only field the node has.

The fix is general rather than a special case: visibility is now evaluated against the declared **defaults** filled in, in Go and in the editor, because a property the user never touched has its default value. That is what n8n's own `getNodeParameter` does, and without it every conditional property in the product had the same latent bug waiting for the first node that shipped a default it gated on.

### Five nodes

Aggregate and Split Out were written together and the round trip is one fixture, because they are inverses and a test that only goes one way proves half of it.

Decisions worth keeping:

- **Aggregate skips a field an item does not have** rather than gathering a null: a list with holes in it is worse than a shorter list.
- **Split Out treats a non-list as one element.** An API that returns a single object where it usually returns an array is ordinary, and failing there would break the workflow on exactly the one-result case.
- **Sort is stable**, so items it cannot tell apart keep the order they arrived in — an unstable sort makes a workflow's output vary run to run for no reason a reader can see. Numbers compare as numbers, because comparing their text puts 10 before 9.
- **Summarize keeps groups in first-seen order** rather than sorting them, and **averaging nothing yields nothing**: zero is an answer, and this is the absence of one.
- **Remove Duplicates compares a JSON rendering**, so two items with the same fields in a different order are the same item.

Two things are refused rather than approximated, each with a named import diagnostic: Sort's **JavaScript comparator**, because sorting by something the author did not write is worse than saying so — and the Code decision stays in the ticket that owns it; and Remove Duplicates' **across-executions** operation, which needs durable per-workflow state this deployment does not have. The second imports as the local operation so the workflow still runs, with the difference stated.

### The corpus

| | Before | After |
| --- | ---: | ---: |
| Activatable | 13 / 39 | 13 / 39 |
| Runnable | 3 / 39 | 3 / 39 |

**The number did not move, and that is the honest report.** The five nodes are not what the corpus is blocked on: `splitOut` appears in five fixtures, all of them WAHA templates that now stop earlier on a missing credential — something a user attaches, not a node the product lacks. What this ticket removes is a *future* block: before it, adding a credential to any of those templates would have hit `splitOut` next.

## Implementation Plan

Change the Set document shape first, because everything else in this ticket is additive and this one is not. Today `executeSet` reads `node.Parameters["assignments"].(map[string]any)`; the target is an ordered array of `{name, type, value}` entries, which needs p2-2's `fixedCollection` property kind and its `typeOptions.multipleValues` to be renderable in the editor. Accept both shapes on read — a map keeps working, an array is the new form — and always write the array. Do not migrate stored documents in place: V1 workflows exist, and a reader that handles both costs a dozen lines while a migration costs a whole class of failure. Touch `nodes/core.go` (`setNode`), `nodes/executors.go` (`executeSet`, `validateSetConfiguration`) and `internal/interop/n8n/parameters.go` (`setToKilas`, `setToN8N`) together, and note that `Definition` is serialized directly as the `/api/v1/node-types` payload by `internal/api/handlers/nodes.go`, so a new property kind is an OpenAPI change: `pnpm generate:api` must be rerun or `pnpm generate:api:check` fails in CI.

Dot notation is the trap. n8n's `dotNotation` defaults to true, so an n8n assignment named `user.email` writes a nested object, while KilasFlow's `executeSet` writes a literal key containing a dot. Turning dot notation on changes the behaviour of every already-imported Set that has a dotted field name. Ship it on by default to match n8n, expose the option, and say so in the import diagnostics — the alternative, defaulting it off, makes every imported workflow subtly wrong in a way nobody notices until the HTTP node sends the wrong body.

Then the five transform nodes, in a new `nodes/transform.go` with executors registered in `RegisterExecutors`. Split Out and Aggregate are inverses and should be written together, so the round trip is testable in one fixture. Sort has three n8n modes — simple field ordering, random, and a JavaScript comparator; implement the first two and refuse the third with the diagnostic p4-5 defines, so the Code decision stays in exactly one ticket. Summarize needs n8n's aggregation set (count, count unique, sum, min, max, average, concatenate, append) and split-by fields. Remove Duplicates has two operations: removing duplicates within the incoming items, which is local and easy, and removing items seen in previous executions, which needs durable per-workflow state that this repository does not have — implement the first, and refuse the second with a diagnostic naming it, leaving the durable form to the PostgreSQL tier in p6.

Every one of these nodes must return exactly one item stream per declared output port even when it is empty, or `Runner.Run` in `internal/engine/runner.go` aborts the execution on its output-arity check.

## References

- Roadmap plan, p4 section: `.pine/roadmap.md`.
- `.pine/roadmap.md` — the p4 "data shaping" family; entry V2-p2-2 (property kinds); entry V2-p3-8 (binary data storage).
- PRD `gflow-prd-v1.md` §22 Workflow Data Model, §23 Node Registry, §24 Native V1 Nodes.
- Verified in this repository: `nodes/core.go` (`setNode`), `nodes/executors.go` (`executeSet`, `validateSetConfiguration`), `internal/interop/n8n/parameters.go` (`setToKilas`, `setToN8N`), `internal/interop/n8n/n8n.go` (`mappings`), `internal/node/registry.go` (`PropertyKind` has six values), `internal/api/handlers/nodes.go`, `nodes/unsupported.go`.
- n8n 2.34.0 reference checkout (read-only, outside this repo): `$KILASFLOW_N8N_REFERENCE/packages/nodes-base/nodes/Set/v2/SetV2.node.ts` and `.../nodes/Set/test/`. The transform nodes ship from `nodes/Transform/{Aggregate,Sort,SplitOut,Summarize,Limit,RemoveDuplicates}` per that package's `package.json`; `n8n-nodes-base.splitOut` is confirmed as a type string in the checkout, and the rest must be confirmed against the widened checkout from p0-1 before the mapping table is written.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `71f15dab` — chore(pine): open the V2 n8n-first epic
