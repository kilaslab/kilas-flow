---
id: FEAT-r3v8ke
title: An expression shows its result before its step ran
status: done
priority: high
created: "2027-01-01T08:40:00Z"
updated: "2027-01-01T08:40:00Z"
---

# Description

"Result" under an expression said to run the workflow first when the step was
new, although the items it will receive are known (FEAT-n7q4wd).

`POST /executions/{id}/eval` takes `output`: the expression is evaluated as a
step connected to that output of `nodeId`, whose item is `$json` and which is
itself one of the earlier nodes. The step needs no run and need not be in the
revision. The editor uses it for a step with one recorded step before it; a
step fed by several still asks for a run, since no one of their runs holds its
input.

# Acceptance Criteria
- [x] The answers behind an output equal what a step there saw in a real run
- [x] An output that put out nothing is refused, not answered with an empty item
- [x] `kilasflow debug eval --output`, the MCP tool made of it, the skill and the docs say so
- [x] The editor shows the result under a new step's expression

# Related Files

- internal/engine/eval.go
- internal/api/handlers/execution_retry.go
- internal/cli/verbs_debug.go
- web/src/lib/workflow-editor/expression-preview.ts
