---
name: kilasflow-import-export
description: Use when migrating n8n workflows into KilasFlow, exporting a workflow back to n8n JSON, or reading the unsupported and Lossy[] report a translation produced. Triggers on "n8n", "migration", "import", "export", "lossy", "diagnostics".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow workflow import
  - kilasflow workflow import-all
  - kilasflow workflow export
  - kilasflow workflow diagnostics
  - kilasflow workflow convert
  - kilasflow workflow versions
  - kilasflow workflow get
kilasflow_operations:
  - export-workflow
  - import-workflow
  - import-workflows
  - workflow-diagnostics
  - convert-workflow-fragment
  - get-workflow
  - list-workflow-versions
kilasflow_nodes:
  - kilasflow.unsupported
  - kilasflow.jsCode
  - kilasflow.pyCode
  - kilasflow.foreignCode
  - kilasflow.code
kilasflow_expression_roots:
  - $json
kilasflow_not_shipped: []
---

## Non-negotiables

1. Read the report before you trust the translation. An import answers with `unsupported[]` and a *blocking* issue means the workflow cannot run as imported; the same report is stored with the revision it created, so it is still there tomorrow.
2. Read the draft back. `kilasflow workflow get <workflowId>` (`get-workflow`) is what says what is stored; an import is a save through the ordinary draft path, with the same validation and the same revision history as any other save.
3. Never activate or run an imported workflow as a way of testing it. A node the importer could not map becomes `kilasflow.unsupported` and a Python n8n Code node becomes `kilasflow.foreignCode` unless the operator switched Python on; both refuse to compile, so the only thing a run proves is what the diagnostics already said.
4. Export sends the latest revision, not the draft you are editing. `kilasflow workflow export <workflowId> --format n8n` (`export-workflow`) converts the stored latest revision; an unsaved editor change is not in the file.

## Strong defaults

- Start from the validated example: `kilasflow skills show kilasflow-import-export --reference EXAMPLE.md` is a document built only from mapped node types, with what changes at the border spelled out. A test exports it, requires `lossy[]` to be empty and imports it again.
- Export with `kilasflow workflow export <workflowId> --format n8n` (`export-workflow`). The response carries `format`, the n8n `workflow` document, `lossy[]` and `supportedMappings[]`. When you need the file n8n itself imports, `--out <path>` writes the **bare** n8n document — no format, no lossy, no supportedMappings around it — with `lossy[]` in the CLI's envelope; `--out -` streams the document to stdout and puts the report on stderr; and `--all --out-dir <dir>` writes one bare document per workflow, named by workflow id. Any format other than `n8n` is a 422.
- Import with `kilasflow workflow import --file <workflow.json> --yes` (`import-workflow`, `POST /workflows/import`). The CLI wraps the file in `{"format": "n8n", "workflow": …}` itself, so the export goes in exactly as it came out of n8n, and so does a template as its site hands it out; `--dir <directory>` imports every `.json` in it in name order. A file that cannot be imported does not stop the others: the command then fails, `data.imported` has the workflows that were saved and `data.failed` each other file with its reason, so import only those again. The verb is guarded — `--yes` and a tenant-wide key. The answer is 201 with a `Location`, the saved workflow, `unsupported[]` and `webhooks[]` — the public addresses its triggers will answer on once activated.
- Move several workflows together, never one by one: `kilasflow workflow import-all --file <export.json> --preview` (`import-workflows`, `POST /workflows/import-all`) reads what `n8n export:workflow --all` wrote, or a `--dir` of files, and reports without saving; the same with `--yes` saves every workflow as a draft and connects the calls and error workflows between them. `workflows[]` comes in the order they need attention, `failed` ones carry a `reason`, `credentials[]` names what to create, and `workflowIds` from the answer, passed back as `--workflow n8nId=workflowId`, goes on where an import ended. `--connect-by-name` attaches the credentials and uses the data tables here that have n8n's names. Nothing is activated.
- See what an import would make of a document before importing it: `kilasflow workflow convert --file <workflow.json>` (`convert-workflow-fragment`) answers the nodes, the connections and the same report, and saves nothing.
- Read the stored report with `kilasflow workflow diagnostics <workflowId>` (`workflow-diagnostics`) and `--version-id` for an older revision; a revision id comes from `kilasflow workflow versions <workflowId>` (`list-workflow-versions`). The report is per revision, and an empty `source` is what separates "never imported" from "imported cleanly".
- Read `supportedMappings[]` from an export instead of recalling a table: it is the advertised subset, `n8n-nodes-base.x ↔ kilasflow.y`, written down and tested rather than derived.
- Read every issue by its severity: `blocking` (the workflow cannot run as imported), `lossy` (carried differently, the workflow still activates) and `dropped` (not carried at all). references/MAPPING_LIMITS.md says what each severity costs you.
- Assume a node type outside the mapping table is a placeholder, not an import failure: it imports as `kilasflow.unsupported` at one of four arities, keeps the whole source node in a capsule, renders where the original node was, and exports back as the node it came from. An issue may carry `replacementType`, the node to start from, and the placeholder's `replacementParameters` what could be carried into it. To replace it, write a node of that type with the same `id` and `name`, so its connections and the expressions that name it stay as they are.
- Expect a JavaScript Code node to run: it imports as `kilasflow.jsCode` (Code (JavaScript)) with `mode` and `jsCode` copied byte for byte, runs as written on an engine linked into the binary — never translated, no Node.js — and exports back unchanged. Only a construct the runtime cannot run faithfully blocks it, in one sentence: "this node's code … , which this server does not run".
- Ask the server whether Python runs: `kilasflow node describe kilasflow.pyCode`. Without `unavailable` it does, and a Python Code node imports as `kilasflow.pyCode`, with each package the code would miss as a blocking issue; with it, the reason names `code.python_enabled`, the operator's switch. No such node means this workspace never has Python. It is an experiment (`trial`): prefer `kilasflow.jsCode` for new code.
- Treat a Python Code node as work to do, not data lost, where Python does not run: it becomes `kilasflow.foreignCode`, keeps `pythonCode` verbatim, never translates, and names a replacement — the native nodes, `kilasflow.jsCode`, or `kilasflow.code`, the Go Code node.
- Read a JavaScript refusal as a line to rewrite, not a node to replace: it names the construct and its line, such as an async generator, `for await`, `import`, the regex flags `v` and `d`, `this.getCredentials`, a `this.helpers` function other than `httpRequest`, `getBinaryDataBuffer` and `prepareBinaryData`, or a `require()` of a module outside lodash, luxon, crypto, util, buffer and url.
- Expressions cross differently in one place: n8n marks an expression with a leading `=`, KilasFlow marks one with `{"mode":"expression","value":"…"}`, and the `{{ … }}` interpolation inside is the same, so `{{ $json.userId }}` survives the trip. An expression in a field the node here reads as written — a chat model's name, the field names of a Sort or a Remove Duplicates — does not work, and the report names the field and shows the expression: set a fixed value there.
- Fix a blocking issue at its node, then re-run the workflow, then export again: replace a placeholder, or set the `field` the issue names. Activation checks the graph and never reads the report, so a blocking setting can activate and do something else than its author asked.

## Decision tree

```
what are you doing?
|
+-- bringing an n8n workflow in
|     -> kilasflow workflow import --file workflow.json --yes
|        several, or a whole n8n: workflow import-all --file export.json --preview, then --yes
|        read unsupported[] in the response
|        then kilasflow workflow get <workflowId> and check the graph
|
+-- "what did the import drop, and is it still true?"
|     -> kilasflow workflow diagnostics <workflowId>
|        --version-id <versionId> for the revision the import created
|
+-- sending a workflow back to n8n
|     -> kilasflow workflow export <workflowId> --format n8n
|        read lossy[] before handing the file over
|
+-- the n8n JSON as a file n8n imports
|     -> kilasflow workflow export <workflowId> --out workflow.json
|        (--all --out-dir <dir> for every workflow, one file each)
|
+-- it will not activate or run
|     -> a blocking issue survived: replace every kilasflow.unsupported
|        placeholder and every Python kilasflow.foreignCode node, set the
|        fields the report names, and rewrite the lines a JavaScript
|        refusal names
|
+-- the export reports a lossy node
      -> references/MAPPING_LIMITS.md: severity, cause and what survives
```

## Anti-patterns

- "The POST returned 201, so the workflow is ready" → 201 means the draft saved, and the nodes named as blocking make it un-runnable → read `unsupported[]`, then the stored report with `kilasflow workflow diagnostics <workflowId>`.
- "The report is empty in the editor, so the import was clean" → the report belongs to a revision, and the newest revision of a workflow somebody has since edited carries none → read the revision the import created, by `--version-id` from `kilasflow workflow versions`.
- "The Code node will be translated" → it is carried verbatim and never translated: JavaScript runs as written, and Python cannot compile unless the operator switched it on → for Python, use the native node the diagnostic names or rewrite the body in `kilasflow.jsCode` or `kilasflow.code`.
- "It is JavaScript, so any npm package will load" → `require()` answers only lodash, luxon, crypto, util, buffer and url, and anything else is a blocking refusal at import → do that work with a native node, or with the shipped modules.
- "I'll just activate it and see" → an unsupported placeholder and a Python Code node that became one refuse compilation, and activation also publishes a public endpoint → fix the blocking issues first, then run the workflow and read its trace.
- "It exported, so n8n will run it" → a KilasFlow-only node goes out under its own type, which n8n refuses, and credential references are not exported at all → reattach credentials in n8n and replace the unrecognised nodes there.
- "The mapping table in the docs is the answer" → the subset is a claim the server can state for itself, and it changes as mappings land → read `supportedMappings[]` from the export in front of you.
- "Rounding to a pinned typeVersion is harmless" → the exporter writes the version whose parameter shape it translated, and a node authored at another version comes back with that difference → read the lossy entry, and check the node in n8n after the file lands.
- "I'll import the file twice to be sure" → the second import saves a second workflow, not a second revision of the first → import once and read diagnostics; the report is kept per revision, so nothing is lost by not repeating yourself.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you want a document known to export with nothing lossy, and what changes at the n8n border: the expression marker, node type names, connections and credentials |
| MAPPING_LIMITS.md | you are reading a lossy or unsupported report, or you need what an n8n construct maps to and what it costs |
