---
id: BUG-k4n9ws
title: Scripts follow the Code node, more mail character sets, and an import names results that differ
status: done
priority: high
labels:
    - nodes
    - tenants
    - n8n-import
created: "2026-12-26T16:00:00Z"
updated: "2026-12-26T17:00:00Z"
---

# Description

Denying Code (JavaScript) to a tenant took one node away, and a Sort, an imported Code node and a Code Tool went on running JavaScript. The rule now covers every built-in with a script field: the field asks for a code editor in its language, and that is what the rule reads.

# Acceptance Criteria
- [x] Without the Code node no built-in is activated or run with a script, and the rest of Sort works: `internal/node/scripts_test.go`
- [x] A workflow that was active before runs no script from a manual start, a webhook or a sub-workflow: `internal/engine/withheld_script_test.go`
- [x] The JavaScript engine refuses such a tenant itself: `nodes/withheld_script_test.go`
- [x] The report of an import says it: `withheld_script_import_test.go`
- [x] The Email Trigger reads cp932, cp936, cp949 and cp950, and keeps the text of a mail in ISO-2022-KR or HZ-GB-2312: `email_test.go`
- [x] An import names five results that differ from n8n's, only for settings that allow them: `different_results_test.go`

# Notes

- Go is a rule of its own: `kilasflow.code`. An allow list without `kilasflow.jsCode` is the same as denying it.
- Not reported by the import: `null` inside a text with an expression prints `null` here. It cannot be told from the template which value is null, and nearly every template would carry the line.
