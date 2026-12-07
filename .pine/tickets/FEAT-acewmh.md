---
id: FEAT-acewmh
title: 'Data tables as a MitraChat menu: prove the datastore API and SDK for a host-built page'
status: todo
priority: medium
labels:
    - datastore
    - saas
    - mitrachat
parent: EPIC-g2xm4b
phase: p2
created: "2026-12-07T04:12:06Z"
updated: "2026-12-07T07:57:34Z"
---

# Description

PO decision on 2026-12-07 (design round four, FEAT-35bf3e): KilasFlow data tables show in MitraChat as a native menu "Data tables", built by MitraChat on the datastore API. It is not an iframe. Workflows (`kilasflow.datastore`) and agent tools read and write the same tables.

This ticket proves that the API and the host SDK are enough for that page, and records each gap.

Figma: file `cGvFQIjf6D3BDigBZCkYbg`, page "Storyboard workflows (KilasFlow)", scenarios D and X.

# Acceptance Criteria

- [ ] With a tenant key, a host backend can list tables with row counts, create a table with typed columns, read rows with search and paging, add, edit and delete a row, import a CSV and export a CSV. Each is one SDK call.
- [ ] The API can answer "which workflows use this table" for the list and the detail page, or a ticket exists for it.
- [ ] The column types that the page offers are the types that the API has. FEAT-z90r5a is updated with the types that MitraChat needs (Text, Number, Yes / no, Date).
- [ ] A reference page in `sdk/examples` shows the list and the grid on the API.
- [ ] Each gap has a ticket under EPIC-g2xm4b.

# Related Files
- sdk/src/server.ts
- docs/src/content/docs/guides/embedding.md
