---
id: BUG-1j58gd
title: A number condition takes an empty field for 0
status: done
priority: medium
created: "2027-01-01T20:21:14Z"
updated: "2027-01-01T20:34:33Z"
---

# Description

A number condition read an empty text, which a blank cell or form field gives, as 0: *is empty* was
false for it and *is equal to 0* true, so the item took the wrong branch of an If, Filter, Switch or
Model Selector. n8n has read it as empty since If 2.3.

The import dropped the version of n8n's conditions, so an older one could not be told apart: in the
first If `"5"` is not 5, and before 2.2 the word "false" is true. A Switch rule without conditions got
nothing, where n8n sends it every item. The export of a Switch wrote no version, and n8n takes that
for its first.

# Acceptance Criteria

- [x] 836 condition and value pairs over If 1 to 2.3, Filter 1 to 2.3 and Switch 1 to 3.4 run in n8n 3.7.9 and here, and differ only where n8n stops the step
- [x] A step saved with 0.1.0 compares as it did
- [x] The export names the version that compares as the step does here

# Related Files
- internal/conditions/conditions.go
- internal/interop/n8n/parameters.go
- internal/workflow/old_results.go

## Work Evidence

Recorded from commits by `pine close --evidence --commit` on 2027-01-01.

- Commits (1):
  - `fe9dcd3b` — fix(conditions): an empty field is no number, and an imported condition compares as in its version
- Files changed:

```
fe9dcd3b6 fix(conditions): an empty field is no number, and an imported condition compares as in its version

 .pine/tickets/BUG-1j58gd.md                |  30 ++++++++
 CHANGELOG.md                               |  15 ++++
 docs/src/content/docs/concepts/webhooks.md |   3 +-
 docs/src/content/docs/operate/upgrades.md  |   5 ++
 internal/conditions/conditions.go          |  67 +++++++++++++++--
 internal/conditions/conditions_test.go     |  66 +++++++++++++---
 internal/conditions/parse.go               |   4 +
 internal/interop/n8n/model_selector.go     |   2 +-
 internal/interop/n8n/parameters.go         | 116 +++++++++++++++++++++--------
 internal/interop/n8n/same_result_test.go   |  86 +++++++++++++++++++--
 internal/triggerfilter/triggerfilter.go    |   2 +-
 internal/workflow/old_results.go           |  26 ++++---
 internal/workflow/old_texts_test.go        |   7 +-
 nodes/conditions.go                        |   6 +-
 nodes/conditions_seconds_test.go           |  28 +++++--
 nodes/core.go                              |   2 +-
 nodes/flow.go                              |   4 +-
 nodes/model_selector.go                    |   2 +-
 web/src/lib/i18n/node-copy/id.json         |   5 +-
 19 files changed, 390 insertions(+), 86 deletions(-)
```
