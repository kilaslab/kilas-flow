---
name: kilasflow-workflow-lifecycle
description: Use when creating, editing, publishing, activating, versioning or restoring a workflow, or when a workflow will not save, run or behave as expected. Triggers on "workflow", "publish", "activate", "version", "restore", "save".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow workflow list
  - kilasflow workflow get
  - kilasflow workflow create
  - kilasflow workflow update
  - kilasflow workflow rename-node
  - kilasflow workflow tidy
  - kilasflow workflow diff
  - kilasflow workflow restore
  - kilasflow workflow publish
  - kilasflow workflow validate
  - kilasflow workflow duplicate
  - kilasflow workflow activate
  - kilasflow workflow deactivate
  - kilasflow workflow delete
  - kilasflow workflow versions
  - kilasflow workflow get-version
  - kilasflow workflow export
  - kilasflow workflow diagnostics
  - kilasflow workflow run-draft
  - kilasflow workflow contract
  - kilasflow workflow set-metadata
  - kilasflow workflow publish-events
  - kilasflow workflow staging get
  - kilasflow workflow staging set
  - kilasflow workflow staging promote
  - kilasflow workflow staging stop
  - kilasflow workflow rollback
  - kilasflow variable update
  - kilasflow run
  - kilasflow exec list
  - kilasflow exec get
  - kilasflow context
  - kilasflow api
kilasflow_operations:
  - list-workflows
  - get-workflow
  - create-workflow
  - update-workflow
  - import-workflow
  - export-workflow
  - workflow-diagnostics
  - list-workflow-versions
  - get-workflow-version
  - restore-workflow-version
  - publish-workflow-version
  - list-workflow-publish-events
  - activate-workflow
  - deactivate-workflow
  - run-workflow
  - run-workflow-draft
  - get-workflow-contract
  - set-workflow-metadata
  - get-workflow-staging
  - stage-workflow
  - promote-workflow-staging
  - unstage-workflow
  - rollback-workflow
  - update-variable
kilasflow_nodes: []
kilasflow_expression_roots: []
kilasflow_not_shipped: []
---

## Non-negotiables

1. Read before editing. `kilasflow workflow get <workflowId>` (`get-workflow`) is the only thing that says what is stored. An update written from memory of what you sent is an update against a document that does not exist.
2. Validate before you save, then verify after. `kilasflow workflow validate --file wf.json` (`validate-workflow-document`) runs the compiler over a draft and saves nothing; a 2xx from create or update is not verification either, so re-read with `kilasflow workflow get <workflowId>` and check that the connections and parameters you meant to save came back.
3. Never activate to test. `kilasflow workflow activate <workflowId>` (`activate-workflow`) publishes a public endpoint, so it is a guarded verb: it refuses without `--yes` (exit 3, `confirmation_required`), and `--yes` is passed only on the user's explicit instruction. Roll back with `kilasflow workflow deactivate <workflowId> --yes` (`deactivate-workflow`). `kilasflow workflow delete <workflowId> --yes` (`delete-workflow`) is guarded the same way and keeps the audit trail.
4. Never guess a node parameter. If a parameter's name or options are not in front of you, read them from the server (the node-configuration skill) rather than recalling them.

## Strong defaults

- Begin a session with `kilasflow context`: server, identity, workflows, datastores and node types in one read-only call.
- Find a workflow with `kilasflow workflow list` (`list-workflows`, `--limit` and `--cursor`); the listing is summaries, so the document still comes from `get-workflow`.
- Author the canonical document the server stores: `schemaVersion: 1` with `name`, `nodes`, `connections` and `settings`. Every node carries `id`, `name`, `type`, `typeVersion` and `position`; every connection carries `id`, `kind`, `source` and `target`, each endpoint naming `nodeId` and `port`.
- Spell a connection kind the way the document does: `main`, or `ai_` prefixed and lowerCamel after the prefix — `ai_languageModel`, never `ai_language_model`.
- Start from the validated example: `kilasflow skills show kilasflow-workflow-lifecycle --reference EXAMPLE.md` is a webhook, a Set node and a Respond node that `workflow validate` accepts.
- Check a draft with `kilasflow workflow validate --file <path>|-` (`validate-workflow-document`): it answers `valid` and a list of `diagnostics`, each with a `severity`, the `field` path, the `nodeId` where one applies and a `reason`, and writes nothing. Create with `kilasflow workflow create --file <path>|-` (`create-workflow`). The body must not choose the workflow id: the server assigns it on create, and update takes it from the path.
- Save an edit with `kilasflow workflow update <workflowId> --file wf.json` (`update-workflow`). The file is what `kilasflow workflow get <workflowId> --json` printed, with your change made under `latestVersion.document`: the CLI unwraps it and holds the save to the revision you read, so a workflow somebody saved in the meantime answers `409` instead of losing their edit. It appends a revision and leaves what an active workflow runs alone.
- Rename a node with `kilasflow workflow rename-node <workflowId> <node> <newName>`, never by hand in the document: expressions and scripts read a node by its name, and it rewrites them all. After you add or move steps, `kilasflow workflow tidy <workflowId>` lays them out so a person can read the canvas.
- Before you activate somebody else's change, read `kilasflow workflow diff <workflowId>`: what differs between the live revision and the latest. `--from` and `--to` take any two revision ids.
- A person may have the workflow open. The editor saves a draft by itself while they type, so the latest revision can be half an edit. Put live what you tested with `kilasflow workflow activate <workflowId> --base-version <versionId> --yes` (`activate-workflow`): it answers `409` when somebody saved since.
- Go back with `kilasflow workflow restore <workflowId> <versionId>` (`restore-workflow-version`), which appends a new revision carrying the old document. To change what production runs instead, `kilasflow workflow publish <workflowId> <versionId> --yes` (`publish-workflow-version`) pins that revision; it is guarded, and `--reason` is kept in the audit trail.
- Try a new version of an API over HTTP before its callers get it: `kilasflow workflow staging set <workflowId> --credential <live>=<test> --data-table <live>=<test> --yes` (`stage-workflow`) serves the latest revision at an address of its own. Read `needs` and `baseUrl` with `kilasflow workflow staging get <workflowId>` (`get-workflow-staging`) first. A need without a stand-in is refused and named: ask the user which one to use, and never pass the live id twice unless they say staging may share it. Its `notices` name the variables staging reads as production does: give one a test value with `kilasflow variable update <variableId> --staging-value <value> --yes` (`update-variable`). An endpoint that asks for a key takes one of its own there: `kilasflow endpoint keys create --environment staging`. Its runs are in `kilasflow exec list --environment staging`. Then `kilasflow workflow staging promote <workflowId> --revision <staged.id> --yes` (`promote-workflow-staging`) publishes exactly that revision and switches the workflow on if it was off, and `kilasflow workflow rollback <workflowId> --revision <previous.id> --yes` (`rollback-workflow`) returns production to the one before. Always pass `--revision`: without it, a rollback sent again after a timeout goes back one further. `kilasflow workflow staging stop <workflowId> --yes` (`unstage-workflow`) closes the address. All four are guarded. A key with `workflow:activate` may do them for the workflows it made; a `403` that says only a person may share something means just that: ask for a stand-in.
- Try an edit before you save it: `kilasflow workflow run-draft <workflowId> --file <path> --wait` (`run-workflow-draft`) runs the document as this workflow and creates no revision. `--destination-node <nodeId>` stops at one node.
- Read what a workflow promises its callers with `kilasflow workflow contract <workflowId>` (`get-workflow-contract`), before you wire it into another one. `kilasflow workflow set-metadata <workflowId> --metadata '<json object>'` (`set-workflow-metadata`) replaces the host's own labels whole and touches no revision.
- Copy a workflow with `kilasflow workflow duplicate <workflowId> --name <name>` (`duplicate-workflow`), and run a pinned revision rather than the latest saved one with `kilasflow run <workflowId> --revision <versionId>`.
- Anything without a verb is one call away. `kilasflow api <operation-id>` (`api`) reaches every operation the running server serves, with `--path name=value` for placeholders, `--body @file.json` for a body, `--list` to enumerate the surface and `--schema` to print an operation's request schema without calling it.
- Read the history with `kilasflow workflow versions <workflowId>` (`list-workflow-versions`) and one revision with `kilasflow workflow get-version <workflowId> <versionId>` (`get-workflow-version`). A revision is immutable and carries the document that ran.
- Publish audit and diagnostics are reads: `kilasflow workflow publish-events <workflowId>` (`list-workflow-publish-events`) records published, unpublished and restored acts, and `kilasflow workflow diagnostics <workflowId>` (`workflow-diagnostics`) returns the import report stored with a revision.
- Export with `kilasflow workflow export <workflowId> --format n8n` (`export-workflow`), which reports what could not be carried; import with `kilasflow workflow import --file wf.json --yes` (`import-workflow`, guarded: an import creates a workflow the instance then serves).
- To watch what a workflow did after running it: `kilasflow run <workflowId> --wait` (`run-workflow`, `--input` for manual input), then `kilasflow exec list --workflow <workflowId>` (`list-executions`) to find the run and `kilasflow exec get <executionId>` (`get-execution`) for its trace.
- A retry is safe only when it carries a key. The server honours `Idempotency-Key` on `run-workflow` and on a datastore row write: a repeat with the same key and the same request is answered with the first request's outcome, marked `Idempotent-Replayed: true`, and repeats no side effect. A retry-safe run is `kilasflow run <workflowId> --idempotency-key <key>`; the same key with a different request is refused `409`. Without a key, a retry is a second execution.

## Decision tree

```
what are you doing?
|
+-- creating
|     -> kilasflow workflow validate --file wf.json, then kilasflow workflow create --file wf.json
|        then kilasflow workflow get <workflowId> and check the graph came back
|
+-- editing
|     -> kilasflow workflow get <workflowId> --json > wf.json, change latestVersion.document in it
|        then kilasflow workflow update <workflowId> --file wf.json
|        the revision you read goes along with the file (or pass --base-version <versionId>):
|        a base version that is no longer the latest is refused 409: re-read, re-apply, save again
|
+-- publishing / activating
|     -> kilasflow workflow activate <workflowId> --yes   (only when the user asked)
|        it publishes a public endpoint AND compiles the latest revision,
|        so a graph that cannot compile is refused here
|
+-- changing a live API
|     -> kilasflow workflow staging get <workflowId>, and ask the user for each need without a stand-in
|        then kilasflow workflow staging set <workflowId> --credential <live>=<test> --yes
|        call baseUrl, then promote only when the user says so; if it went wrong, rollback
|
+-- running it yourself
|     -> kilasflow run <workflowId> --wait
|        then kilasflow exec get <executionId> and kilasflow exec trace <executionId>
|
+-- refused with "workflow draft is invalid"
|     -> a structural fault in the document: see references/VALIDATION_CHECKLIST.md
|
+-- saves but will not activate or run
      -> a compile fault: the codes in references/VALIDATION_CHECKLIST.md say which
```

## Anti-patterns

- "I edited from memory" → the save dropped the connections you forgot → `kilasflow workflow get <workflowId>` first, change the document you read back.
- "I'll activate it so I can test it" → activation publishes a public endpoint and compiles the whole graph → run it with `kilasflow run <workflowId> --wait` and read `kilasflow exec trace <executionId>` instead; activate only when the user asked for it.
- "The run failed, so the workflow is broken" → usually one node's input or credential is wrong, not the graph → `kilasflow exec get <executionId>`, then `kilasflow exec trace <executionId>`, and read which node failed first (the debugging skill).
- "The save returned 2xx, so the workflow is fine" → a save checks structure, and the compile that finds an unknown node type or a full port runs in `workflow validate`, at activation and at a run → validate the draft before saving, and read the diagnostics' codes.
- "I'll guess the parameter name" → the server refuses unknown configuration or ignores a parameter the node does not declare → describe the node type first.
- "My save failed with 409" → someone else's save moved the latest revision → re-read the workflow, re-apply your change to the new revision, save again.
- "I renamed the node, so the graph is cleaner" → a rename breaks every expression that names it → see references/NAMING_AND_DESCRIPTIONS.md before renaming.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you are writing a first document and want one the compiler already accepts, with the field shapes spelled out |
| VALIDATION_CHECKLIST.md | a create, update, activation or run was refused and you need to know what the refusal means and how to fix it |
| NAMING_AND_DESCRIPTIONS.md | you are naming node instances, node types or descriptions, or renaming a node another node's expression references |
