---
id: BUG-d4t3xl
title: Dates from Excel are dates, and a bot's answer arrives without its markup rather than not at all
status: done
priority: medium
labels:
    - nodes
created: "2027-01-01T13:00:00Z"
updated: "2027-01-01T13:00:00Z"
---

# Description

Extract From File gave a workbook's date as the number the file stores, 46054, and an import from n8n did too, where n8n gives the day. Telegram refuses a message whose Markdown does not parse, which a single _ in a model's answer does, and the person in the chat got nothing. A limit that an expression works out to 0 or a word listed a hundred Drive files or Slack messages. An agent's memory with an odd number of messages began with an answer, which some models refuse. A new HTTP Request did not follow a download link that redirects.

# Acceptance Criteria
- [x] *Dates*: new steps and imports give 2026-02-01, a saved step keeps the number: `TestExtractFromFileWritesAWorkbooksDatesAsText`, `TestAnImportedWorkbookReadGivesDatesAsText`
- [x] `dropWhenRefused` in a pack sends a request once more without the value that was refused: `TestAMessageWhoseMarkupDoesNotParseGoesOutAsPlainText`
- [x] Drive and Slack refuse such a limit as Gmail does: `TestAGoogleGetManyRefusesALimitThatIsNone`
- [x] The cut-off question takes its answer along: `TestAnOddNumberOfMessagesDoesNotOpenWithAnAnswer`
- [x] A new HTTP Request follows redirects, a saved one does what it did
