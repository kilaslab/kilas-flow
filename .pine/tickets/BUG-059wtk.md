---
id: BUG-059wtk
title: 'AI Agent: a spending limit whose expression comes to nothing is no limit'
status: done
priority: medium
created: "2027-01-01T17:34:30Z"
updated: "2027-01-01T17:34:31Z"
---

# Description

AI Agent options as expressions: *Token limit* `{{ $json.limit }}` with an item without `limit`, or with 0, a negative number or a text, switched the limit off without a word. The same for *Tool call limit*, *Cost limit*, *Tools at once*, *Summarize long conversations* and *Search for tools above*.

Cause: `agentControls` reads any such value as 0, which means "off"; `validateAgentOptions` skips expressions and nothing checked them in the run.

# Expected

The item fails before the model is asked, and the error names the item and the option.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestAgentOptionsAreChecked`

# Related Files
- nodes/agent_options.go
- nodes/agent_parts.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `68a16e0a` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `68a16e0a` — fix(nodes): an agent's limit that comes to nothing fails the item
- Files changed (base → working tree):

```
 internal/ai/outputschema.go        | 43 ++++++++++++++++++++++++++------------
 internal/interop/n8n/ai_exports.go |  6 +++---
 nodes/ai.go                        |  6 +++++-
 nodes/parameter_bounds_test.go     |  7 ++++---
 4 files changed, 42 insertions(+), 20 deletions(-)
```
