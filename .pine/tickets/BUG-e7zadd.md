---
id: BUG-e7zadd
title: An export of Notion, Reddit, Excel and other nodes cannot be imported back
status: done
priority: medium
created: "2027-01-01T17:28:08Z"
updated: "2027-01-01T17:28:09Z"
---

# Description
The editor stores every default of a node's form, those of other operations too. The exporters of Notion, Reddit, Microsoft Excel and the KilasFlow node copied them all into the n8n file. The importer refuses a file with a setting that the operation does not take, so each such node came back as an unsupported placeholder that blocks the workflow.

Options set for one operation and left behind when another was chosen did the same for GitHub, WordPress, Markdown, Slack, YouTube, Google Calendar, Google Tasks and Outlook. Outlook's "Move to folder" and "Flag" on a message update were refused although the node runs them. The Google Calendar exporter also wrote into the document it was given.

# Expected
An export holds what the operation reads, as n8n's own files do, and every node comes back from it as the same node.

# Acceptance Criteria
- [x] `TestEveryNodeComesBackFromItsExport`: every type, each operation, the editor's defaults, each option set; it failed for 12 types before
- [x] The same test holds that an export leaves the document as it was
- [x] A setting left out because the operation does not read it is in the export report where the form shows it

# Related Files
- internal/interop/n8n/chatops.go
- internal/interop/n8n/unwritten_settings.go
- internal/interop/n8n/export_sweep_test.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `40e0ef32` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `40e0ef32` — fix(n8n): a node comes back from its own export
