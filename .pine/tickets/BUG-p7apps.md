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
- [x] Notion: a date without an offset is on the workflow's clocks, long text with emojis is taken, and an import gives dates and people as n8n does: `TestNotionReadsDatesOnTheWorkflowsClocks`, `TestNotionCutsLongTextAsNotionCountsIt`, `TestNotionGivesPropertyValuesWithDetails`, `TestNotionImportKeepsHowN8NGivesDates`
- [x] Redis: a TTL that is no time is refused instead of storing a key for ever: `TestRedisRefusesATTLThatIsNoTime`
- [x] Send Email: only the body of the chosen format goes out, and an import takes the format of its version: `TestSendEmailSendsTheFormatItShows`, `TestSendEmailImportsTheFormatOfItsVersion`
- [x] LinkedIn: asks for version 202611, served until November 2027; 202604 would end in April
- [x] YouTube: an update of a video or playlist keeps the description and tags it does not set: `TestYouTubeVideoUpdateSendsOnlyThePartsItHasSomethingFor`, `TestYouTubePlaylistWritesSendTheSnippetAndStatusTheyHave`
- [x] RSS Read and its trigger: an entry's own title and link, podcasts' enclosure and itunes, dates in PST and RSS 1.0; an import gives the texts as n8n does, the snippet whole: `TestRSSReadReadsExtensionsBesideTheEntrysOwnElements`, `TestRSSReadReadsRSS1`
- [x] PostgreSQL and MySQL: an import says that a query with {{ }} or several statements does not run, binds a list of replacements as the values, and gives JSON and arrays as values: `TestAQueryWithBracesIsTheExpressionThatN8NRuns`, `TestAListOfReplacementsIsTheBoundValues`, `TestSQLRowsGiveJSONAndArraysAsTextOrValues`
- [x] YouTube: a playlist item is got and deleted, and playlists are listed, without a playlist's and a video's ID: `TestYouTubeAsksOnlyForTheIDsAnOperationReads`
