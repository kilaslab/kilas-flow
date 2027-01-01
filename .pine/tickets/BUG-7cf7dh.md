---
id: BUG-7cf7dh
title: 'Four AI node bugs from the agent QA: whole-number example, chain without a prompt, classifier discard, extractor fills absent fields'
status: testing
priority: medium
created: "2027-01-01T14:03:38Z"
updated: "2027-01-01T14:25:00Z"
---

# Description

A QA pass of the AI nodes on a live server (DeepSeek via panggil.net) found four bugs that give a customer-service flow wrong answers while the run succeeds.

1. Structured Output Parser from an example: a whole number (`{"total":10000}`) was inferred as `integer`, so the model dropped the decimal point: 12500.50 came back as 1250050. Cause: `inferJSONSchema` in `internal/ai/outputschema.go`.
2. Basic LLM Chain: an item without text in its input field (missing, or a number) plus a system message called the model with the system turn alone; the run succeeded with an unrelated answer. Cause: `chainMessagesForItem` in `nodes/ai.go` read only strings and counted a system row as a prompt.
3. Text Classifier: the option value `discard` (n8n's default, Discard Item) meant "pick the closest category", so off-topic text went down a real branch, in imported n8n workflows too.
4. Information Extractor: every attribute was required and non-null, so a number the text did not state came back as 0 and a boolean as false. n8n's per-attribute Required flag was dropped on import.

# Expected

1. A whole-number example means any number.
2. The chain fails, naming the field; a number or object in the field is sent as text.
3. `discard` drops a text that fits none of the categories; the old behaviour stays available as `closest`.
4. An attribute is optional unless Required is on; an optional one is null when the text does not state it. Import and export carry Required.

# Acceptance Criteria
- [x] Failing tests first, then passing: `TestParseOutputSchemaRejectsBadShapes`, `TestChainRejectsAnEmptyPrompt`, `TestChainSendsANumberFieldAsText`, `TestTextClassifierDiscardsATextThatFitsNoCategory`, `TestInformationExtractorStatesTheSchemaAndParsesTheAnswer`, `TestInformationExtractorValidationNamesTheRow`
- [x] n8n import/export: closest reported lossy on export; Required carried both ways (`classifier_other_import_test.go`, `extractor_schema_test.go`)
- [x] Live re-run of the QA repro workflows: 12500.5 kept; missing field fails naming chatInput; number sent as "12345"; 4 on-topic messages routed, 2 off-topic dropped; absent total and refund are null
- [x] Editor shows the Required toggle per attribute
- [x] Docs regenerated, n8n-nodes reference and CHANGELOG updated

# Related Files
- internal/ai/outputschema.go
- nodes/ai.go
- nodes/ai_chains.go
- internal/interop/n8n/parameters.go
- internal/interop/n8n/extractor_schema.go

# Notes
- `internal/engine` `TestSmallRunsGoBeforeOlderLargeOnes` fails with and without this change (checked with git stash); unrelated.
