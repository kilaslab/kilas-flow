---
id: BUG-sh7e3d
title: Spreadsheet, Drive and file steps do what an imported or ordinary workflow asks of them
status: done
priority: high
labels:
    - nodes
    - n8n
    - google
created: "2027-01-01T05:47:00Z"
updated: "2027-01-01T06:40:00Z"
---

# Description

Found by running the settings of the most viewed n8n templates against stand-ins for Google's APIs,
with each request checked against Google's own description of them.

- Google Drive: n8n leaves its default operation out of the file. Imported uploads and new folders ran
  as a search, a search by name was refused by Google, and the options of Share, Download, Create from
  text, Search and Update were not read.
- Google Sheets and Microsoft Excel: the sheet was taken from the first item for all of them.
- Google Sheets: several deleted rows moved each other. A number shown as `12,000`, or a phone number
  whose `0` or `+` the sheet drops, matched no row, and each run added it again. A checkbox was not
  found by `TRUE`. A date was written with nanoseconds.
- Extract From File read a CSV file with semicolons as one column. Convert to File did not reach
  `data[0].b64_json` and refused an object as text.

# Acceptance Criteria
- [x] Each fault has a test that fails without its fix.
- [x] A workflow that gives the right result today keeps it.
- [x] The node pages are regenerated, and the docs say what changed.

## Left as it is
- Two items with the same new key in one Append or Update add two rows, as in n8n.
- Of two columns with the same heading the last one is kept.
- A date in a workbook comes as its serial number.
