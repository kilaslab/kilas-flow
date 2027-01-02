---
id: BUG-jx2g0k
title: runPerItem drops the output of items processed before one that suspends
status: done
priority: high
labels:
    - engine
    - data-loss
parent: EPIC-8rbys7
created: "2026-09-23T07:35:20Z"
updated: "2026-09-25T13:16:25Z"
---

# Description

Found by the 2026-09-23 stabilisation sprint review.

`runPerItem` runs a per-item node once per input item, assembling each item's output as it goes. When item k suspends (an approval Wait with `continueRegularOutput`, or a Wait with a per-item duration), the items after k are correctly rescheduled as a pending invocation for resume — but the outputs already assembled for items 0..k-1, including tolerated error items, are not carried anywhere. They are neither in the checkpoint's completed output nor in the pending invocation, so resume never delivers them.

# Steps to Reproduce

1. Build a per-item node fed 2+ items, where item 0 fails and is tolerated (`onError` continue) and item 1 suspends (an approval Wait, or a Wait with a per-item duration).
2. Run the workflow: item 0 completes as an error item, item 1 suspends and checkpoints.
3. Resume the execution.
4. Inspect what the downstream node receives.

# Expected

Downstream sees every item's outcome: item 0's tolerated error item and item 1's resumed output.

# Actual

Downstream sees only the resumed item. Item 0's error item is lost — it was assembled before the suspend but never checkpointed or replayed.

# Acceptance Criteria
- [x] Every item's outcome (including tolerated error items) processed before a suspending item reaches downstream after resume
- [x] A test covers a per-item node where an earlier item is tolerated and a later item suspends, asserting both outcomes arrive after resume

# Notes

The items after the suspending one are already handled correctly (rescheduled as a pending invocation before the checkpoint is taken, per the comment at runner.go ~1193-1196). The gap is specifically the items processed before the one that suspended.

## Fix (2026-09-25)

Squash-merged as fc68df7. A suspended per-item run is now literally one run: the checkpoint carries the invocation's input, the waiting position, the outcomes before it (tolerated errors included), the failure count and first message, and the captured response and console, as a version-2 checkpoint. Resume carries on from the waiting position (`resolveItems` / `perItemProgress` / `resumedProgress`), and the node completes once — one trace row, one run index, one downstream delivery, one return to an enclosing loop per batch, and `Result.Output` (the execution record's output, sub-workflow return values) holds every item. Version-1 checkpoints without a partial run resume as before; a version-1 checkpoint carrying one is refused. Tests: `per_item_suspend_test.go` (the ticket's case, succeeded items before the wait, repeated suspends, error ports, `Result.Output` directly, two bare waits, loop batches, loop semantics pinned, legacy checkpoint), `checkpoint_test.go`, and a restart test in `wait_service_test.go`.

Review: round 1 found the pre-existing `Result.Output` overwrite across the continuation (fixed by making the run one run); round 2 found that the intermediate round-1 checkpoint shape would be misread — it never shipped (squash merge), and the version-1-with-partial refusal makes that explicit.

# Related Files

internal/engine/runner.go runPerItem, ~1188-1199 (the suspend branch inside the per-item loop, which reschedules `items[position+1:]` but does not carry forward `assembled`)

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `1c605e06` (last commit at or before ticket created 2026-09-23)
- Commits (3):
  - `fc68df75` — BUG-jx2g0k: a per-item node's items are one run however many of them suspend, so downstream, the execution output and a loop see every item once
  - `b5ced6d4` — chore(pine): BUG-9296bf, BUG-x2sxzt and BUG-jx2g0k move to doing
  - `988e2488` — chore(pine): the follow-ups the stabilise sprint found
