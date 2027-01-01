---
id: BUG-w4m8qz
title: The plain nodes of popular n8n templates read n8n's defaults and names
status: done
priority: high
labels:
    - nodes
    - interop
created: "2027-01-01T06:00:00Z"
updated: "2027-01-01T08:00:00Z"
---

# Description

The nodes nearly every template has (Edit Fields, If, Switch, Merge, loops, Split Out, HTTP Request, forms, Wait, data tables) were run as n8n exports them: old versions, and with every setting left out that stands at its default. What differed from n8n's documentation and its published node definitions is fixed.

# Acceptance Criteria
- [x] A data table's All conditions stays All, and its limit, order, names and dry run arrive, both ways: `TestDataTable…`
- [x] A condition on a number column finds the number typed as text
- [x] An old If, Filter or Set keeps the values it left at their default; old Split In Batches takes ten
- [x] Split Out beside other fields keeps an object under the list's name, and takes `$json.list`
- [x] Switch: the output of a rule as fallback, expression mode, and a rule that can't be read keeps its output
- [x] HTTP Request: body names that are paths, a query name used twice (`TestHTTPRowsAreSentAsN8NSendsThem`), JSON behind a byte order mark
- [x] Edit Fields reads JSON that is not quite JSON (`TestSetJSONBodyIsReadAsMeant`), and JSON as before
- [x] Form answers by field type, on for an imported form and off for a saved one
- [x] Merge version 1 pass-through; what a Wait, a Form page, Aggregate, Split Out, Remove Duplicates and a Webhook leave out is in the report

# Related Files
internal/interop/n8n/parameters.go, internal/interop/n8n/http_body_paths.go, nodes/flow.go, nodes/json_as_meant.go, nodes/form.go

# Left
- Aggregate has no merged lists, kept gaps, output names or chosen fields; the import says so.
- The Webhook's own option Raw body does nothing.
