---
id: BUG-n0t1pg
title: An operation asks only for the fields it reads
status: done
priority: high
labels:
    - nodes
    - frontend
created: "2027-01-01T11:10:00Z"
updated: "2027-01-01T11:10:00Z"
---

# Description

Notion's Create for a database page asked for a page as well, and Get for a database, so the workflow was refused until something was typed there. An import from n8n has neither. Slack and WhatsApp showed the fields of other choices, a new Drive search took its text for a search query, and a new Schedule had no rule.

# Acceptance Criteria
- [x] `displayOptions.showAny` shows a field for one of several combinations, the same on the server and in the editor: `internal/property/testdata/visibility.json`
- [x] Notion, Slack and WhatsApp show what each operation reads: `TestAnOperationShowsTheFieldsItReads`
- [x] A new Drive search looks for a name, and a new Schedule runs every day. Saved ones keep what they do
