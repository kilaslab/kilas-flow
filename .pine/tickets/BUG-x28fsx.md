---
id: BUG-x28fsx
title: 'Skills bundle content: 10 of 13 skills describe verbs as unshipped, no copy-paste JSON shapes, no AI/loop/binary coverage'
status: done
priority: high
labels:
    - skills
    - docs
    - agents
parent: EPIC-8rbys7
created: "2026-09-23T03:06:00Z"
updated: "2026-10-09T12:47:02Z"
---

# Description

The skills are the product's instructions to coding agents, and they are stale. They tell agents to work around verbs that now exist, never show the document shapes an agent has to write, and don't cover agent workflows at all. The FEAT-bb4s6e drift gates check structure, not claims.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: cli-skills; finding ids: CLI-3, CLI-5, CLI-17). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## CLI-3: The skills bundle says the guarded verbs, the skills verbs, `--skills-used`, `debug eval`, `exec retry`, `workflow validate`, `duplicate` and `run --revision` do not exist

*docs · high · agent-skills*

**n8n:** n8n's official skills describe the MCP tools that exist.

**Steps to reproduce:**

1. `kilasflow skills show using-kilasflow-skills` (and the others). 2. Compare the `## Not shipped yet` sections and `kilasflow_not_shipped` frontmatter with `kilasflow help`.

**Actual:**

10 of 13 skills carry claims that are now false. Examples:
- using-kilasflow-skills:34-36, 212-214: "No skills verbs … do not exist yet", "No guarded verbs … there is no --yes guard to lean on", "No --skills-used flag".
- kilasflow-workflow-lifecycle:37, 96-97 and non-negotiable 3: "no `workflow activate`, `workflow deactivate` or `workflow delete` … There is also no separate validate verb … `workflow duplicate` and `run --revision` do not exist either".
- kilasflow-triggers:35/113, credentials:28/36/95, datastore:37/45/108, embedding:35/101, operations:29-30/89-90: "No guarded write verbs … credential create, … datastore create … have no verbs yet". Datastore non-negotiable 2 says "the four read verbs are the whole datastore CLI".
- debugging:32-33/101-102, error-handling:25/85, expressions:32/94: "exec retry is not shipped", "debug eval is not shipped".
The router's own generated command table (lines 118-186) lists all of these verbs, so the router contradicts itself. `skills/index.json` exports the same false `notShipped[]`, and a harness reads that file without parsing markdown. Following the skills sends an agent to `kilasflow api activate-workflow`, `api create-credential` and `api delete-workflow`, which skip the `--yes` guard entirely (see CLI-4). No skill mentions a guarded verb or `confirm`.

**Expected:**

The skills describe the binary they ship in. A drift gate compares each `not_shipped` entry, and any verb path mentioned in prose, against `help --json`.

**Suggested fix:**

Rewrite the Not-shipped and non-negotiable sections around the guarded verbs (`--yes` / `confirm`), `skills *`, `--skills-used`, `debug eval`, `exec retry`, `workflow validate|duplicate`, `run --revision`. Add a skills-check rule that fails when a `not_shipped` entry names a verb present in the registry.

**Evidence:**

cs/show/*.md (output of `skills show` for every skill and reference), `grep -n "not shipped\|No guarded\|No activation verb" skills/*/SKILL.md`. The gate checks structure only: internal/skills/check.go:376-386 (`not-shipped-commands` only forbids fenced commands).

**Related:**

FEAT-bb4s6e (drift gates G1-G5, done), FEAT-x5qqpm, FEAT-c72set. Those tickets are done, but the drift they were meant to prevent is back.


## CLI-5: The skills never show the JSON shapes an agent must write, and `kilasflow api` can't print an operation's schema

*gap · medium · agent-skills / workflow-authoring*

**n8n:** The n8n skills pack shows full node JSON, and n8n's MCP has `get_node_types` with examples and `validate_workflow` fix hints.

**Steps to reproduce:**

1. Author a Webhook → Set → Respond document from kilasflow-workflow-lifecycle and PROPERTY_KINDS.md. 2. `workflow validate`. 3. Create an httpHeaderAuth credential from kilasflow-credentials. 4. Configure `kilasflow.datastore` insert.

**Actual:**

- The lifecycle skill says "every node carries … `position`", but not its shape. `[0,0]` → 422 `expected object … body.nodes[0].position`.
- PROPERTY_KINDS says assignment "Rows are `{name,type,value}`", but a bare array → `assignments must be a non-empty object`. The accepted shape is `{"assignments":{"assignments":[…]}}`.
- The resourceMapper's stored shape is not given anywhere. I guessed n8n's `{mappingMode:"defineBelow",value:{…}}` and it worked.
- The credential body `{name,type,fields}` is in no skill. `data` → 422.
- `kilasflow api <op> --help` shows only generic flags. There is no `--describe` or `--schema`, so a wrong body is found by trial.
4 of the 6 tasks hit a 422 before succeeding.

**Expected:**

Each skill carries one minimal, complete, validated example: a canonical document with two connected nodes and the stored shape of every property kind (assignmentCollection, resourceLocator, resourceMapper, keyValue, fixedCollection). The credential and datastore bodies are shown too. `kilasflow api <op> --describe` prints the method, path, parameters and body schema from /api/openapi.json.

**Suggested fix:**

Add `references/DOCUMENT_EXAMPLES.md` to workflow-lifecycle and node-configuration, generated and checked by `workflow validate` in the skills gate. Add `api --describe <op>`.

**Evidence:**

cs/a-wf.json (final shape), cs/cmdlog.txt 09:07:42 validate rc=2, the 422 bodies in the transcript, cs/show/kilasflow-node-configuration--PROPERTY_KINDS.md:105-112, cs/c-wf.json.

**Related:**

BUG-rs0xq1 (published JSON schema is incomplete, a different surface)


## CLI-17: No skill covers AI/agent workflows, loops, binary data or sub-workflows, and the skills cite source files an installed agent can't open

*gap · medium · agent-skills*

**n8n:** The official n8n pack ships agents, loops, binary-and-data, subworkflows, code-nodes, data-tables, error-handling and expressions skills.

**Steps to reproduce:**

`kilasflow skills list`. `grep -l "kilasflow.agent\|chatModel\|memoryBuffer" skills/*/SKILL.md` finds only the connection-kind spelling rule in workflow-lifecycle.

**Actual:**

17 of the 68 node types are AI (`agent`, `chatModel`, `lmChatOpenAi`, `memoryBuffer`, tools, `vectorStore*`, `embeddings`, `documentLoader`, `outputParser`, …). No skill explains how to wire `ai_languageModel`/`ai_tool`/`ai_memory` ports, choose a model credential, or build RAG. Loops (`kilasflow.loop`), binary (`extractFromFile`) and sub-workflow patterns are only touched in passing. The skills are also full of repository citations (`internal/engine/runner.go`, `nodes/http.go`) that don't exist where the bundle is installed from the binary.

**Expected:**

A `kilasflow-ai-agents` skill (ports, models, tools, memory, RAG, with one validated example), plus loops/binary and sub-workflow coverage. Citations go to docs URLs or `kilasflow skills show … --reference`, not to Go files.

**Suggested fix:**

Author the AI skill from the n8n-agents skill's outline, validated by the skills gate against `workflow validate`.

**Evidence:**

cs/show/, /private/tmp/…/scratchpad/node-types.json (category AI).

**Related:**

none


# Acceptance Criteria
- [x] Every `not_shipped`/"not yet" claim and every verb path mentioned in the prose is checked against `kilasflow help --json` by a drift gate in `go test ./...`
- [x] Each skill carries one minimal, complete, validated example (canonical document plus stored property shapes), validated in CI through `workflow validate` (all 15 skills carry `references/EXAMPLE.md`; `TestEverySkillCarriesAnExample`, `TestEverySkillPointsAtItsExample` and `TestEverySkillExampleValidates` in internal/skills run in `go test ./...` and in `make skills-check`; `TestNodeConfigurationExampleStoresEveryComplexKind` reads the stored property shapes against the live definitions)
- [x] `kilasflow api <op> --schema` (or similar) prints an operation's request schema
- [x] A `kilasflow-ai-agents` skill (ports, models, tools, memory, RAG) plus coverage of loops, binary data and sub-workflows; citations point to docs or `skills show --reference`, not repo source paths (`kilasflow-ai-agents` and `kilasflow-flow-patterns` are in the bundle and the router; the checker's `source-citations` rule fails on a repository path in any skill, and `TestSkillCitationsResolve` resolves every `(docs: <slug>)` and `--reference` citation; the bundle has zero findings)

# Implementation Plan

See each finding's suggested fix above.

# Notes

Related tickets: BUG-rs0xq1, FEAT-bb4s6e, FEAT-c72set, FEAT-x5qqpm

# Related Files

# Attachments

## Progress (2026-10-08)

Two of the stale `not_shipped` claims are corrected by hand. Criterion 1's drift gate is still to build.
- `debug eval` ships (`kilasflow debug eval --execution <id> --node <nodeId> [--run n] [--item n] '<expression>'`, BUG-j7qrp2). Its "not shipped" entry is removed from kilasflow-debugging and kilasflow-expressions, frontmatter and body both, and each skill now says what the verb does.
- `exec retry` ships but reruns the whole workflow. kilasflow-debugging and kilasflow-error-handling keep "no single-node retry verb" and now say that `exec retry` reruns the whole workflow with the same input and trigger.
- `skills/index.json` is regenerated. `go test ./internal/skills/`, `make generate-skills-index-check` and `make skills-check` pass.

Gate, partly (criterion 1): `TestNoSkillCallsAShippedVerbUnshipped` (internal/cli/skills_not_shipped_test.go) fails when any skill's `kilasflow_not_shipped` entry, or its '## Not shipped yet' section, calls a verb of the live command tree unshipped. Run against the skills from before this fix, it names all six stale claims. `TestEveryVerbASkillQuotesExists` checks every `kilasflow <verb>` that a skill's prose or reference files quote against the same tree. It passes today, and a planted `kilasflow exec rewind` made it fail.

`kilasflow api <op> --schema` (criterion 3) prints the operation's method, path template, parameters and JSON request-body schema, with every `$ref` resolved, from the served OpenAPI document. It calls nothing, so it needs no confirmation (`operationSchema` in internal/cli/openapi.go). `TestAPISchemaPrintsAnOperationsParametersAndBodyWithoutCallingIt` failed first. Against a live server, `api create-workflow --schema` resolves the nested node schema.

Still open: validated examples per skill (2) and the AI-agents skill (4).

List-form claims (2026-10-08, 23:56): `TestNoSkillListsAShippedVerbAsMissing` checks every verb path written before "have no verb(s)" in a `not_shipped` entry. It found that kilasflow-credentials, -embedding and -triggers (and earlier -datastore and -operations) denied the shipped credential, datastore and tenant-delete verbs. All five now name only what is absent: schedule writes, pack install and tenant create. The skills tests, the index check and `skills-check` pass.

Criterion 4 measured (2026-10-08, 23:58): the SKILL.md files still cite 230 repo source paths (`internal/…`, `nodes/…`, `cmd/…`, `web/src/…`), in kilasflow-expressions, kilasflow-datastore, kilasflow-operations' references and others. Each has to be swapped for a docs page or a `skills show --reference` file before the AI-agents skill is written.

## Progress (2026-10-09)

Criterion 1 had regressed: the 2026-10-08 gates only matched two exact wordings, and the bundle still denied shipped verbs. Criteria 2 and 4 are now met.

Criterion 1 (the regression). `internal/cli/skills_not_shipped_test.go` gained four gates, and each failed on the pre-fix bundle before any skill was edited:
- `TestNoNotShippedSentenceNegatesAShippedVerb` reads every sentence of a `kilasflow_not_shipped` entry and of the `## Not shipped yet` section and fails when a shipped multi-word verb path sits next to a negation (a one-word verb counts only in the denial forms "no X verb" and "X does not exist");
- `TestNoSkillDeniesAFlagTheBinaryRegisters` fails on "No --x flag" for a registered flag (it caught "No --skills-used flag") and on a verb's own flag next to a negation (`run --revision`);
- `TestNoSkillSendsAShippedVerbsOperationThroughTheEscapeHatch` fails when an operation id a verb drives (`activate-workflow`) is "reached through the escape hatch";
- `TestNoSkillDeniesAWholeVerbFamily` fails on "No skills verbs: list, show, install ...";
- `TestNoSkillProseDeniesAShippedVerb` walks the whole bundle's prose for "no <verb>" and "<verb> do not exist" and caught "There is no debug eval" in a non-negotiable.
`TestEveryVerbASkillQuotesExists` now understands three-word verbs (`datastore columns add`). The router's `kilasflow_not_shipped` is `[]` and its section is gone; the other skills' sections name only what is absent (no update/import/restore verb, no schedule-write, pack-install or tenant-create verb, no idempotency flag, no webhook discovery verb, no OCR). The guarded writes, `workflow validate|duplicate|activate|deactivate|delete`, `run --revision`, the `skills` verbs, `--skills-used` and `api <op> --schema` are described as the binary has them. The embed text that said a session can never activate was also wrong (`workflow:activate` allows it) and is corrected.

Criterion 2. Examples are fenced as `json kilasflow-workflow` or `json kilasflow-request <operation-id>` inside `references/EXAMPLE.md` (and a few other references: MODELS.md, RAG.md, BINARY_DATA.md, SUB_WORKFLOWS.md). `internal/skills/examples.go` extracts them and `CheckExampleShape` checks the shape (top-level members, no server-owned `id`, at least two nodes with a `{x, y}` position, at least one connection with kind and endpoints). `internal/skills/examples_test.go` boots an in-process API server (SQLite in a temp directory, the whole shipped catalogue registered, a credential store, a datastore engine) and drives `cli.Run`: a workflow through `workflow validate` (valid, no diagnostics, no warnings), a request body through `api <operation> --body @file --yes`. Planted failures prove the harness can fail: a model wired through a `main` connection is refused at `/connections/1/kind`, and a `create-credential` body with `data` instead of `fields` is refused. `TestImportExportExampleRoundTripsThroughN8n` creates the import-export example, exports it, requires `lossy[]` empty, imports it back and compares node types and names. Examples were also run against real servers (SQLite, and PostgreSQL with pgvector for the retrieval ingest graph, with a stub OpenAI-compatible endpoint for the agent and embeddings).

Criterion 4. New skills `kilasflow-ai-agents` (EXAMPLE.md chat agent, MODELS.md, RAG.md) and `kilasflow-flow-patterns` (EXAMPLE.md loop, BINARY_DATA.md, SUB_WORKFLOWS.md). The AI skill never lists tools: it gives the `node list --json | jq` filter on `outputs[].kind == "ai_tool"` (excluding the `Imported` placeholder). `RuleSourceCitations` refuses a tree path (`internal/`, `nodes/`, `cmd/`, `web/src/`, `sdk/`, `scripts/`, `e2e/`, `docs/src/`) or a bare `.go`/`.ts`/`.svelte` name outside a fence; it has a planted fixture (`testdata/planted/source-path-citation`) and a table test. About 450 citations were rewritten or removed across 27 files, one commit per skill; PROPERTY_KINDS.md's `## Source` section is gone. `TestSkillCitationsResolve` resolves `(docs: <slug>)` against `docs/src/content/docs` and `kilasflow skills show <skill> --reference X.md` against the skill's references. `TestTheRouterNamesEverySkill` fails when a skill is missing from the router's tree or table.

Deviations from the plan, and why:
- `workflow validate`'s diagnostics carry a `field` path and a `reason`, not the compiler's code, so the planted-agent test asserts the diagnostic on `/connections/1/kind` rather than the string `port.incompatible`; the AI skill states both the message and the code.
- `skills.Examples` returns `([]Example, error)` so a malformed fence is a failure, not a skipped example.
- After review: `TestEverySkillExampleWritesOnlyDeclaredKeys` fails when an example writes a parameter or setting its node does not declare (the compiler stores an undeclared key and ignores it, so a typo validates); it has one allow-list entry, embeddings `mode`, which the node reads for its ports. The source-citation rule flags a path under `nodes/`, `sdk/`, `scripts/`, `e2e/`, `packs/` or `migrations/` only when it names a file or a glob (so "the nodes/connections of a document" passes), keeps `internal/`, `cmd/`, `web/src/`, `sdk/src/` and `docs/src/` as citations whatever follows, and does not read `pkg.go.dev` as a file. The whole-bundle prose gate reads only "no <verb>" as a denial (`without`/`nor` stay in the not-shipped sentence gate). PROPERTY_KINDS.md and the channel list state no count, and `TestPropertyKindsReferenceListsEveryKindTheProductHas` and `TestConnectionChannelsReferenceListsEveryChannelTheProductHas` pin them to `property.KnownKinds()` and `workflow.ConnectionKinds()`.
- `nodes.VectorUnavailableReason` and the boot probe said both the embeddings and the vector store nodes need pgvector; only the vector store does (embeddings call an OpenAI-compatible HTTP API), so both messages now name the vector store alone and a test pins it.
- The G3 gate and the harness register the catalogue through `shippedcatalogue.Register` (internal/shippedcatalogue, from the docs-facts work). Before main carried it they used a local copy of `run()`'s registration calls; that copy is gone.
- The router's command-reference generator (`scripts/skills-command-reference`) parsed the router alone, so a router with a reference table could not be regenerated; it now reads `references/` beside the router (`skills.LoadReferences`), and its generated header no longer names a repo script.
- The empty-token credential the 2026-09-06 memory note describes for a local model is refused by the credential API today ("credential field token is required"); the AI skill says to store any non-empty placeholder.

Findings left for others:
- Activating a parent whose child workflow is inactive is refused, but the API answers a generic 500 "workflow operation failed"; only the server log says which child. The triggers skill claims the refusal names the node.
- The n8n export writes `settings.executionOrder`, which the importer reports back as a `dropped` `settings` issue, so an export is not quite a fixed point. The import-export example test allows exactly that entry.
- The credentials skill's "Writes are one call each through the escape hatch" bullet still describes `create-credential` and `delete-credential` through `kilasflow api`; Track D owns that sentence and should fold the guarded `credential create|update|delete` verbs (added just above it) into it.

## Work Evidence

Closed by `pine close --evidence` on 2026-10-09.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (45):
  - `98ea5939` — merge: every skill carries a validated example, two skills cover AI agents and flow patterns, and the skills cite docs instead of repository source (BUG-x28fsx)
  - `aef67f8d` — chore(pine): BUG-x28fsx records the review fixes
  - `8838c8b0` — BUG-x28fsx: the credentials skill has one bullet for writes: the guarded verbs, and the same operations through the escape hatch
  - `5247c463` — BUG-x28fsx: the skills stop counting kinds and channels, and tests pin the lists that remain to the product's
  - `7e39404d` — BUG-x28fsx: the whole-bundle prose gate reads only "no <verb>" as a denial, and the skills gate helpers carry a skillsGate prefix
  - `e813155a` — BUG-x28fsx: the source-citation rule stops flagging ordinary words and hostnames and starts flagging packs/ and migrations/ files
  - `287d3260` — BUG-x28fsx: a test fails when an example writes a parameter or setting its node does not declare
  - `e4b342a0` — BUG-x28fsx: the vector-store unavailable message names the vector store alone, and the AI skill says embeddings run on SQLite
  - `bfe9465b` — BUG-x28fsx: the credentials example says a type with no probe answers untestable
  - `d0bdd548` — BUG-x28fsx: the AI skill says model lists load through the escape hatch, and the lifecycle skill names the fields validate prints
  - `292efb1c` — chore(pine): BUG-x28fsx ticks criteria 2 and 4 with their evidence and records the example convention
  - `ebb2b350` — BUG-x28fsx: the changelog records the two skills, the validated examples, the citation rule and the skills text that stopped denying shipped verbs
  - `5858f6bc` — BUG-x28fsx: a skill that cites repository source fails the checker, and a citation that does not resolve fails a test
  - `fc077a15` — BUG-x28fsx: the operations skill's upgrade reference cites no repository source
  - `b4db8942` — BUG-x28fsx: the embedding skill and its references cite docs pages and the SDK package, not repository source
  - `bb0b9589` — BUG-x28fsx: the node-packs skill and its two references cite docs pages, not repository source
  - `4b21be0e` — BUG-x28fsx: the import-export skill and its mapping reference cite docs pages, not repository source
  - `89fcfc99` — BUG-x28fsx: the datastore skill and its filter reference cite no repository source
  - `c1172e53` — BUG-x28fsx: the credentials skill points to the live credential-type list instead of a count and cites no repository source
  - `4b886507` — BUG-x28fsx: the node-configuration skill cites docs pages, not repository source
  - `e5742b06` — BUG-x28fsx: the debugging skill and its trace reference cite no repository source
  - `f0ce065c` — BUG-x28fsx: the triggers skill and its webhook reference cite docs pages, not repository source
  - `7d1b41da` — BUG-x28fsx: the error-handling skill cites no repository source
  - `421c21cd` — BUG-x28fsx: the expressions skill cites docs pages and its own reference, not repository source
  - `5bddb2cd` — BUG-x28fsx: the lifecycle skill's references cite the docs and the validate verb, not repository source
  - `77f75f52` — BUG-x28fsx: the router's command-reference generator checks the router with its reference files, and stops citing a repo script
  - `35f7e634` — BUG-x28fsx: two new skills, kilasflow-ai-agents and kilasflow-flow-patterns, and a test that the router names every skill
  - `a2652a51` — BUG-x28fsx: every skill ships a validated example, and a test fails when one does not
  - `28c04751` — BUG-x28fsx: kilasflow-node-packs and kilasflow-embedding ship validated documents, and the embedding text stops saying a session can never activate
  - `850c9392` — BUG-x28fsx: kilasflow-import-export ships a document a test round-trips through the n8n export
  - `8ce1be7e` — BUG-x28fsx: kilasflow-datastore ships a validated create body and a workflow that fills and reads the table
  - `ef4cd38f` — BUG-x28fsx: kilasflow-debugging and kilasflow-credentials ship validated examples
  - `b733671c` — BUG-x28fsx: kilasflow-triggers and kilasflow-error-handling ship validated documents
  - `4b9d3b37` — BUG-x28fsx: kilasflow-expressions ships a validated document with the marker, a node lookup and a literal brace string
  - `eb934f06` — BUG-x28fsx: kilasflow-node-configuration ships a validated document that stores every complex property kind
  - `fecde310` — BUG-x28fsx: a skill's JSON example is compiled by workflow validate in go test, and the first one ships in the lifecycle skill
  - `024b68e5` — BUG-x28fsx: the not-shipped gate refuses a shipped verb, flag or operation in any wording, and the bundle stops denying them
  - `ce0645fb` — chore(pine): the 2026-10-09 parallel wave moves its tickets to doing
  - `3470d86f` — chore(pine): BUG-x28fsx records how many repo source paths the skills still cite
  - `b7b84f38` — BUG-x28fsx: a test catches a skill listing a shipped verb as missing, and three more skills stop denying the guarded write verbs
  - `d02c33c0` — BUG-x28fsx: kilasflow api <op> --schema prints what an operation takes, its body schema resolved, and calls nothing
  - `20786031` — BUG-x28fsx: a test fails when a skill quotes a kilasflow verb the binary does not have
  - `c4600f00` — BUG-x28fsx: a test fails when a skill calls a verb the binary ships 'not shipped'
  - `2345fbe3` — BUG-x28fsx: the debugging, expressions and error-handling skills no longer call debug eval or exec retry unshipped
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
