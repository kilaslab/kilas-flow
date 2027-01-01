---
id: BUG-shrhew
title: An n8n form's custom field names are lost on import in silence
status: done
priority: medium
created: "2027-01-01T17:51:59Z"
updated: "2027-01-01T17:52:00Z"
---

# Description
A field of an n8n form can have a Custom Field Name, and the answer is then stored under it. n8n documents this for Send Email 2.2 and Gmail 2.3, and its newer forms have the setting too.

1. A Send Email node (send and wait, custom form) at 2.2 lost the name on import, so the answer came under the label. Nothing said so. An export wrote the form at 2.1 without the name.
2. A Form Trigger and a Form node store an answer under the label here. The import left the name out and said nothing, so an expression that reads it gave nothing.

# Expected
1 keeps the name both ways. 2 is in the report, with the name and the label of each such field.

# Acceptance Criteria
- [x] `TestASendAndWaitIsNotExportedAtVersionOne` checks the name both ways, and failed before
- [x] `TestAFormsCustomFieldNamesAreNamed` has the trigger, the page and a form defined using JSON, and failed before

# Notes
A form that stores answers by Custom Field Name as n8n does would be a new setting of the form nodes. It is not part of this.

# Related Files
- internal/interop/n8n/tool_forms.go
- internal/interop/n8n/parameters.go
- internal/interop/n8n/n8n.go
- docs/src/content/docs/reference/n8n-nodes.md

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `25183b10` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `25183b10` — fix(interop): say where a form's custom field names went
