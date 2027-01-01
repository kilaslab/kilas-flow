---
id: BUG-k7w3nx
title: An imported n8n workflow gives the results it gave there
status: done
priority: medium
labels:
    - nodes
    - interop
created: "2027-01-01T14:20:00Z"
updated: "2027-01-01T14:20:00Z"
---

# Description

Popular workflows and some 300 small ones ran on n8n and here, step by step, against the same stand-in services. Where the results differed, the cause is fixed here. A saved step keeps what it does: where n8n's way is another one, it is a setting that an import writes, and a new step too where it is the better one.

# Acceptance Criteria
- [x] The observed answers of Sort, Split Out, Aggregate, Summarize, Merge, Date & Time and HTML run as a test: `internal/interop/n8n/testdata/data_shaping_answers.json`
- [x] Expressions have n8n's functions for text, lists, objects, numbers and dates, `$jmespath`, `$average`, `$not` and `$prevNode`, and answer as n8n does
- [x] The Information Extractor takes a JSON example or a JSON schema
- [x] Extract From File gives plain base64 text: `TestExtractFromFileWritesAFileAsBase64Text`, `TestAnImportedFileToBase64StepGivesTheText`
- [x] A download keeps its item, and an address needs no https://: `TestHTTPRequestKeepsTheItemBesideItsFile`, `TestHTTPRequestTakesAnAddressAsItIsTyped`
- [x] OpenAI steps with an empty message, or with what n8n leaves out of its file, run: `TestAnImportedOpenAIStepRunsWithWhatN8NLeavesOut`
