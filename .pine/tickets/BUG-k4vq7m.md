---
id: BUG-k4vq7m
title: AI steps from n8n answer, remember, store and search as they did
status: done
priority: high
labels:
    - nodes
    - interop
created: "2027-01-01T06:00:00Z"
updated: "2027-01-01T09:00:00Z"
---

# Description

A pass over the AI nodes that popular templates use, against stand-ins that refuse what OpenAI, Anthropic, Mistral and Gemini document as refused. Most of what was wrong came in with an import and said nothing: the step after an OpenAI node read `message.content` and got null, a tool read `{{ $json.phone }}` of the agent's item and sent "undefined", an early Workflow Tool sent its query where the sub-workflow did not look, and a conversation in n8n's Postgres table read as empty.

# Acceptance Criteria
- [x] A tool's fields read the item its agent answers, also with several items: `TestAToolKnowsWhichItemItsAgentAnswers`, `TestAnImportedToolReadsTheAgentsItem`, `TestAnEarlyWorkflowToolSendsItsQuery`
- [x] The answer of an imported OpenAI node is where n8n's is, and it reads a picture by its address: `TestOpenAIAppWritesItsAnswerWhereItIsReadToo`, `TestOpenAIAppReadsPicturesByTheirAddresses`
- [x] A structured answer can be a list, and an example's whole number takes a fraction: `TestAListIsAskedForAsAList`, `TestAnExamplesWholeNumberTakesAFraction`
- [x] Tool names and schemas are ones that providers take, and Mistral answers: `TestAToolsNameIsOneThatProvidersTake`, `TestAToolsSchemaIsOneThatProvidersTake`, `TestMistralIsNotAskedForItsTokenCount`
- [x] An answer that never began is an error, and a refusal is the answer: `TestAnAnswerThatNeverBeganIsAnError`, `TestARefusalIsTheAnswer`
- [x] An attribute of the Information Extractor can be optional: `TestInformationExtractorLetsAnOptionalAttributeBeMissing`
- [x] Postgres Chat Memory reads and writes n8n's rows: `TestPostgresChatMemoryOnLivePostgres`
- [x] Embeddings go to their credential's address, in the size the step names: `TestEmbeddingsGoToTheAddressOfTheirCredential`, `TestEmbeddingsAskForTheSizeTheNodeNames`
- [x] A data loader reads files: `TestADataLoaderReadsTheFilesOfItsItems`
- [x] A vector store gives an item for each document after an import: `TestGetManyGivesAnItemForEachDocument`
- [x] A model can be held to JSON, and OpenAI's own tools are named on import: `TestAModelSetToJSONIsAskedForIt`, `TestTheToolsOpenAIRunsAreNamedOnImport`
- [x] A model waits a minute and a media request five when the step names no timeout: `TestAModelWithNoTimeoutOutlastsTheDeploymentsOutboundTimeout`, `TestAMediaRequestMayTakeMinutes`
- [x] Saved workflows keep their meaning: what an import reads differently is a setting that only an import writes

# Related Files
nodes/ai.go, nodes/rag.go, nodes/pgvector.go, nodes/vectorstore_retrieve.go, nodes/chat_memory.go, nodes/openai_app.go, internal/ai, internal/interop/n8n
