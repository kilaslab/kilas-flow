---
id: FEAT-h7p3nq
title: A newcomer gets through their first form, table and chat without a dead end in the panel
status: done
priority: high
labels:
    - editor
    - nodes
    - i18n
created: "2026-12-23T07:00:00Z"
updated: "2026-12-23T07:00:00Z"
---

# Description

A first-time walk through the editor stopped at the node panels: a data table made halfway never showed in the picker, a form's answers were saved as an empty row, typed closing braces were doubled, and a chat made public showed no address. The Form trigger opened with its path and methods, and the picker knew no Indonesian words for what a node does.

# Acceptance Criteria
- [x] The server never remembers a list of its own records, the browser never keeps an empty one, and opening the list asks again
- [x] An empty table list says so and leads to making one, and no columns are asked for before a table is chosen
- [x] Automatic mapping of the Data table node ignores case, spaces, underscores and hyphens where one field fits one column; the panel names the columns that get nothing, and a run that matched none warns on the step
- [x] Braces the editor closed by itself are stepped over, and an extra pair is said in Set and condition rows
- [x] A chat shows its address as it is saved
- [x] The Form trigger starts with its title, description and one field, and its thank-you text is in view
- [x] A new Postgres Chat Memory names a table of its own; one without the value keeps reading the old table
- [x] A new Calculator tool runs as it is placed
- [x] The picker finds everyday words in Indonesian and English, and offers Simple Memory first

# Notes

A property may declare `initial` beside `default`: what the editor stores in a newly added node. `default` also says what a stored node without the value means, so it cannot change once workflows rely on it.

A run whose fields match no column warns instead of failing: a workflow may insert a row only for its timestamp, or update one only to move `updatedAt`, and has to keep running after an upgrade.
