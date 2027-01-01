---
id: TEST-w3ekly
title: The weekly checks are red though nothing is broken
status: done
priority: medium
labels:
    - ci
created: "2027-01-01T08:30:00Z"
updated: "2027-01-01T09:00:00Z"
---

# Description

The weekly runs of Dec 28 and Dec 30 failed for three reasons outside the product: one of the most-viewed templates was withdrawn and two were changed, and the live Telegram proof waited for the words of a model that had answered within a second. With the race detector a few tests of how much memory something takes fail too, since it takes several times as much itself.

# Acceptance Criteria
- [x] Both template corpora are pinned anew by their own workflows
- [x] The live proof asks for streamed words only of a run long enough to be shown while it runs
- [x] The tests of sizes are skipped with the race detector

# Related Files
internal/interop/n8n/templates/MANIFEST.json
internal/jsrun/corpus/MANIFEST.json
e2e/fixtures/epic-proofs.ts
