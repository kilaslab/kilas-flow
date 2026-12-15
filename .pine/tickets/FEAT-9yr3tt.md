---
id: FEAT-9yr3tt
title: exact $('X').item pairing through pass-through nodes (IF, Set, Filter, Merge, loops)
status: done
priority: medium
labels:
    - engine
    - expressions
    - lineage
parent: EPIC-8rbys7
created: "2026-09-23T07:35:21Z"
updated: "2026-12-15T00:00:00Z"
---

# Description

Found by the 2026-09-23 stabilisation sprint review. Follow-up to BUG-zf4pnj.

Since BUG-zf4pnj's review fix 3, `$('X').item` pairing works only through a lost stamp the source node wrote on its own item (the exact pointer). Everything else — in particular an item behind a routing or pass-through node such as IF, Set, Filter, Merge, or a loop — is refused rather than paired by position, because pairing by position was shown to silently misread another run's item in several shapes (a stamp shared across ports, a stamp shared across runs, a batch held behind a loop).

Refusing is correct given what the pointer currently carries, but it gives up answers that are actually knowable: a pass-through node's item has an exact, traceable origin, it just isn't recorded anywhere the pairing code can read.

# Acceptance Criteria
- [x] `$('X').item` resolves exactly (not by positional guess) for an item that reached the current node through one or more pass-through nodes (IF, Set, Filter, Merge, a loop) since `X` ran
- [x] The resolution never reads another run's or another port's item — the failure modes BUG-zf4pnj's review fixes 1-4 caught stay fixed
- [x] Executions suspended before this change (holding only positional pointers from earlier code) do not silently misread after upgrade — they refuse or pair correctly, never guess

# Implementation Plan

Record the delivering run and position offset on the pending invocation (`pendingInvocation` / `Checkpoint.Pending`), so a held branch or a per-item sub-list carries forward exactly which run and offset it was delivered from, rather than relying on a lost stamp the source node itself wrote. Pairing through a pass-through node then reads that recorded run/offset instead of falling back to a positional guess.

# Notes

Executions suspended across the upgrade may hold positional pointers written by earlier code (predating BUG-zf4pnj's review fix 3). Those must not be read as if they were the new run/offset record.

# Related Files

internal/engine/runner.go — `pointerInto`, `pairNodeItem`, `pendingInvocation`, `Checkpoint.Pending`
internal/expression/roots.go — `NodeItem` and lineage stamping
.pine/tickets/BUG-zf4pnj.md — the ticket that removed the positional fallback and left this as the follow-up (see "Review fix 3" and "the controller's follow-up ticket")

# Progress (2026-12-15)

Done on branch `feat/exact-item-lineage`. The plan's idea (record the delivering run and position) is kept, but it is recorded on each delivered item rather than on the pending invocation alone, so it survives every node that hands items on, and pending invocations and checkpoints carry it with their items.

**What is recorded.** `workflow.PairedItem` gained `From []ItemRef` (`json:"from,omitempty"`). An `ItemRef` is node id, port, output index, run and item index: the exact address of an item in `runState.runs`. The runner stamps it at delivery (`push` and `nodeInput`, via `deliveredItems`), the one moment the address is known exactly. Executors that hand items on (IF, Switch, Filter, Sort, Limit, Merge append / choose branch, Loop) already copy `Paired`, so an output item's `From` is the address of the input item it was. The runner's inference (`lineageOf`) and its per-item fan-out stamps (`stampPerItem`, `anchorFanOuts`) carry the parent's `From`, as do Split Out and Compare Datasets when they write a fresh stamp. Merge combine records every combined item's hop. Pinned data and reused partial-run output have their hops stripped (`withoutHops`) because their addresses name another execution.

**How pairing reads it.** `lineageView` (internal/engine/lineage.go) walks `From` back through the execution's runs to node X. One distinct item of X in X's kept run pairs exactly. An item from an earlier run of X refuses. Several distinct items of X (a Merge of two of them) refuse. A combined item where another parent's path dead-ends lost or untraced with X upstream refuses, and so does a path that ends lost before reaching X. Dead ends on paths that X does not feed (checked on the graph) are ignored. That is how a Merge item pairs with the parent on the path from X. A walk that decides nothing falls back to the legacy origin/pointer comparison, unchanged. Walks are bounded (`maxLineageWalk`) and each hop is an O(1) address read, so there is no per-item search of X's output. The Code node reaches it through `Request.PairedIndex`.

**Upgrade behaviour.** Absence of `from` decodes as nil, meaning "not recorded", which is distinguishable from a hop to run 0 / item 0. Items in a checkpoint or pending invocation written before this change therefore never enter the walk and pair exactly as before (legacy origin plus exact lost-stamp pointer, otherwise refusal). Items produced after resume record hops and pair exactly. `TestDollarItemRefusesAfterResumingACheckpointWithoutHops` decodes a checkpoint with `from` stripped and checks the refusal, and `TestAPairedItemWithoutHopsDecodesAsUnrecorded` checks the decoding.

**Left as is.** A read of an earlier run of X still refuses (only the latest run is exposed to `$('X')`). The debug evaluator does not have a lineage view and uses the origin comparison. A batch's `$('X').all()` wrapping in `expression.nodeWrapper` is O(items) per evaluation, which predates this change and is unchanged by it.

# Review (2026-12-15)

- Fixed: an item that came round X — down IF's other arm or Merge's other input, with X upstream of where it came from — fell through to the origin comparison and read X's item at the same position (after a Sort) or the one sharing a trigger item. The walk now refuses it when every path was followed to its end and X feeds the node the item came from (`lineageView.pair`, `TestDollarItemRefusesANodeTheItemCameRound`). A node on another branch keeps the origin comparison.
- Docs: the origin-comparison section said a shared origin refuses; it pairs by position, and now says so.
- Added tests: Switch sending one item to two outputs, Split Out and Compare Datasets after lost lineage (both branches were untested), and `BenchmarkDollarItemPairing` (ns per pairing flat from 5k to 10k items; linear in depth).
- Still open: the debug evaluator (`POST /executions/{id}/eval`) pairs by origin only, so its preview can disagree with a run; `pairNodeItems` pairs every earlier node eagerly per item (cost O(nodes x depth) per item); `expression.nodeWrapper` and `ExpressionContext`'s input conversion are O(items) per item, which dominates at 10k items and predates this change; every delivered and produced item now stores its hop, which grows stored execution data.
