---
id: BUG-p7apps
title: App nodes as popular templates use them - Telegram, WhatsApp, Airtable, Notion, databases and others
status: done
priority: high
labels:
    - nodes
    - interop
created: "2027-01-01T06:00:00Z"
updated: "2027-01-01T06:00:00Z"
---

# Description

The app nodes of the 500 most viewed n8n templates, run with exactly the settings that those use, against stand-ins that answer as the services' own documentation says.

# Acceptance Criteria
- [x] Telegram: an import without an operation, a binary field or a parse mode does what it did in n8n; keyboards, topics, callback answers and albums come along: `TestTelegramImportFillsInWhatN8NLeavesOut`, `TestTelegramImportCarriesTopicsKeyboardsAndAlbums`
- [x] Telegram: Get file answers under `result` too, a cleared Binary property uploads nothing: `TestFileGetAnswersInBothShapesAndAClearedFieldUploadsNothing`
- [x] Telegram Trigger: polling goes on after a restart of the server: `TestAPollerGoesOnAfterARestart`
- [x] WhatsApp: someone without a phone number, which Meta allows since November 2026, can be answered: `TestWhatsAppWritesToAUserIDAsToANumber`
- [x] Airtable: a number for a text column, a linked record's ID and a file's address are written: `TestAirtableSendsARefusedValueInTheFormOfItsColumn`
