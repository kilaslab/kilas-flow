---
id: BUG-d4t8pr
title: A Code step takes phone numbers and codes for dates
status: done
priority: medium
labels:
    - code
created: "2027-01-01T15:10:00Z"
updated: "2027-01-01T16:30:00Z"
---

# Description

`Date.parse("0812-3456-7890")` gave the year 7890, `"INV-2026-0042"` the year 42, and `"Agustus 7, 1999"` the 1st of July. Code that asks `isNaN(Date.parse(text))` took them for dates.

# Acceptance Criteria
- [x] `TestDateParseLikeNode`: dates and non-dates as Node.js 22 reads them
- [x] Compared with Node.js on 340,000 made-up texts, twice. What still differs on purpose: a comma before the milliseconds, the names of Europe's zones and "GMT" right behind the time, which were read before
- [x] No text that was read as the right date is read otherwise
- [x] A step that was saved before reads dates as it did: `TestASavedScriptReadsDatesAsBefore`

`getHours()` and the like stay on the server's clock, as in n8n and as the docs say: code that accounts for it would give other results.

# Related Files
third_party/goja/date_parser_node.go
internal/workflow/old_results.go
