---
id: BUG-j2q7hd
title: Code steps as people use them, found with 330 scripts beside Node.js
status: done
priority: medium
labels:
    - code
    - ai
    - n8n-import
created: "2026-12-26T20:05:00Z"
updated: "2026-12-26T20:05:00Z"
---

# Description

About 330 scripts and 700 single expressions ran in Code nodes, in the Sort node's Code type and in Code Tools, on goja and on the Node.js engine. Four differences were in `nodes/`.

# Acceptance Criteria
- [x] A failed `this.helpers.httpRequest` names the host and what went wrong, not the whole URL
- [x] A Code Tool, a Wikipedia tool and a SerpApi tool read a query that the model sent as a number or an object
- [x] A Code Tool's syntax error on line 1 names the author's column
- [x] An imported Function or Function Item node says how to move its code into a Code node

# Notes

- `nodes/jscode_helpers.go`: the transport error goes through `safehttp.RedactError`, as at every other call site. Test: `TestACodeNodesFailedRequestNamesOnlyTheHost`.
- `nodes/wikipedia_tool.go`: `wikipediaQueryFrom` took only a JSON string and gave an empty text for the rest, which the Code Tool passed on without an error. Test: `TestCodeToolReadsAQueryThatIsNoText`.
- `nodes/code_tool.go`: `inCodeTool` takes the wrapper's prelude off the column. Tests: `TestCodeToolRefusesPythonAndBrokenCode`, `TestCodeToolNamesTheColumnOfWhatTheEngineRefuses`.
- `nodes/jscode.go`: `FunctionNodeRefusal`. In a Function Item `item` was the item's fields. Copied as it is into a Code node, `item.x = 1; return item` runs and drops `x`. Test: `TestAFunctionNodesCodeRunsWhereItsRefusalSendsIt`.
