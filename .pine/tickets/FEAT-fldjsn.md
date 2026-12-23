---
id: FEAT-fldjsn
title: Google Docs, Discord and the output parser are forms, not JSON
status: done
priority: medium
labels:
    - nodes
    - editor
created: "2026-12-23T16:12:00Z"
updated: "2026-12-23T17:20:00Z"
---

# Description

Three panels still asked for JSON written by hand: the actions and write control of
Google Docs, Discord's embeds and the schema of the Structured Output Parser.

# Acceptance Criteria
- [x] Google Docs' actions and write control, and Discord's embeds, are rows with named fields under n8n's own keys.
- [x] The output parser's schema is a list of fields (name, type, what it holds, required), nested ones too, with the schema itself and an example as the other ways.
- [x] A value stored as JSON text, or as an expression, opens and runs as before. One the form cannot show stays JSON, with a line that says so.
- [x] An edit keeps what the form does not show, such as an enum or a title.
- [x] An expression written in a row reaches n8n as one on export.
- [x] The three panels read in Indonesian.

# Decisions
- **The fields are a view of the JSON Schema**, not a second way to store it: an import, a workflow written through the API and the export to n8n need no conversion.
- **Rows show all of a value or none of it.** Rows over half of one would replace the rest at the first edit. This holds for every node with rows.

# Not done
- A list of embeds stored without its `values` shows as rows, and still sends nothing until it is edited, as before.
- A field's allowed words (`enum`) are named and kept, and changed in the JSON view.
