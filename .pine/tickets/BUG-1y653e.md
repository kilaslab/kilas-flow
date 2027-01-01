---
id: BUG-1y653e
title: HTTP Request Tool stops at redirects; Calculator knows no functions
status: testing
priority: medium
created: "2027-01-01T11:36:13Z"
updated: "2027-01-01T11:40:00Z"
---

# Description

Found while testing an agent with RAG and public API tools (2027-01-01).

1. The HTTP Request Tool inherited the HTTP Request node's `followRedirects`
   default of false. A tool calling an API that had moved (api.frankfurter.app,
   restcountries) handed the model the 301 HTML page, and with `neverError` the
   call was marked completed. n8n's tool always follows redirects.
2. The Calculator evaluated only + - * / % ^, brackets, pi and e. A model that
   wrote `floor(35/20)` was refused with "unexpected", and its schema did not say
   what it supports.

Not a bug, checked: `GET /workflows/{id}/diagnostics` is the import report
only, so it is empty for a workflow that was not imported. `POST
/workflows/validate` does report a tool with no toolDescription.

# Expected

- A tool node that never set `followRedirects` follows redirects.
- The calculator evaluates the common mathjs functions and says which it knows.

# Actual

See the description.

# Acceptance Criteria
- [x] TestHTTPToolFollowsARedirectByDefault: a 301 reaches the model as the moved endpoint's answer.
- [x] TestCalculatorKnowsCommonFunctions: functions, argument counts, unknown names.
- [x] Nesting through function calls stays bounded.
- [x] Live: the Exchange rate tool with no followRedirects returns rates; the model called floor(137/20) and got 6.

# Related Files

- nodes/ai.go
- nodes/ai_tools_test.go
- nodes/calculator_depth_internal_test.go
- internal/interop/n8n/export_sweep_test.go
- docs/src/content/docs/reference/nodes/ (generated)
- CHANGELOG.md

# Attachments
