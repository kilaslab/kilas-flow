---
name: using-kilasflow-skills
description: Use when starting a KilasFlow session, and before any workflow, node, trigger, credential, datastore, run or debugging work, whenever a verb, an operation id or a skill has to be chosen. Triggers on "kilasflow", "workflow", "node", "run", "trigger", "credential", "datastore", "activate", "debug".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow context
  - kilasflow api
  - kilasflow node list
  - kilasflow node describe
  - kilasflow node options
  - kilasflow workflow list
  - kilasflow workflow get
  - kilasflow workflow create
  - kilasflow run
  - kilasflow exec get
  - kilasflow exec trace
  - kilasflow credential list
  - kilasflow datastore rows
kilasflow_operations:
  - get-workflow
  - run-workflow
  - get-execution
  - stream-execution-events
  - list-node-types
  - load-node-property-options
  - activate-workflow
  - delete-workflow
  - import-workflow
  - create-credential
  - upsert-datastore-row
kilasflow_nodes: []
kilasflow_expression_roots: []
kilasflow_not_shipped: []
---

## Non-negotiables

1. Invoke the matching skill before you act, not after something failed. The tree under "Decision tree" is the map: a workflow, node, trigger, credential, datastore, run or debugging task has a skill that already carries the surface, and loading it costs less than one wrong call.
2. Read the surface from the instance; never recall it. Node types, parameter names, credential types and expression roots change between versions, and they are served: `kilasflow node list` (`list-node-types`) and `kilasflow node describe <type>` (`list-node-types`) for a node, `kilasflow node options <type> --property <key>` (`load-node-property-options`) for what a field may hold, and `kilasflow api <operation-id>` (`api`) for anything else the running server serves. A remembered parameter name is a silent failure: the server ignores configuration a node does not declare.
3. Validate, then verify. A 2xx is not verification and draft validation is structural — it says nothing about a graph that runs. Save, re-read with `kilasflow workflow get <workflowId>` (`get-workflow`) and check the document that came back; run, then read the trace with `kilasflow exec get <executionId>` (`get-execution`) and `kilasflow exec trace <executionId>` (`stream-execution-events`).
4. Secrets never appear in a workflow document, a CLI argument or chat. A credential is referenced by id, its value is supplied once by whoever owns it, and it is never echoed into a transcript — the kilasflow-credentials skill carries the rule in full.
5. Guardrails, in order of how much they cost to get wrong. Activation publishes a public endpoint and deletion destroys a resource, and both are guarded verbs: `kilasflow workflow activate <workflowId>` (`activate-workflow`), `workflow deactivate`, `workflow delete`, the `credential`, `schedule`, `variable`, `tenant`, `api-key` and `endpoint keys` writes, a data table's schema changes, `datastore rows delete`, `datastore files clear` and `embed create-session` all refuse without `--yes`, exiting 3 with `confirmation_required`, and `kilasflow api <operation-id>` asks for the same confirmation when the operation is one of theirs. An import writes a workflow the instance then serves, so `workflow import` (and its `api import-workflow` escape hatch) asks for `--yes` like the rest. An embed session can activate only when it carries `workflow:activate`, and can never delete, import or manage datastores at any scope — that is the design, not a bug to work around (the kilasflow-embedding skill). Ask the user before any of them, and pass `--yes` only on an explicit instruction from the user, never because `--json`, `--quiet` or a non-TTY made it convenient.

## Strong defaults

- Start from the validated example: `kilasflow skills show using-kilasflow-skills --reference EXAMPLE.md` is a connected two-node document and the five commands that save, run and read it back; every other skill's example is a larger version of it.
- Look for a template before you draw a whole workflow. <https://kilaslab.github.io/kilas-flow/templates.json> lists ready-made ones with what each does, the services it needs and the address of its JSON. Fetch that JSON, change what the task needs, and create it like a document of your own.
- Open every session with `kilasflow context`. It is one read-only call carrying the server, the identity, the workflows, the datastores and the node-type count, and it is local, so it works before you know anything else.
- Reach the whole API through `kilasflow api <operation-id>` (`api`) whenever a verb does not exist: `--path name=value` fills a placeholder, `--body @file.json` sends a body, `--header name=value` sends a header, and `--list` prints the ids the running server actually serves. It refuses what a scoped token refuses — a naming bypass, not an authority bypass.
- Expression before Code node. A value read or transformed with `{{ }}` is visible in the document and in every trace; a Code node hides it. Invoke the kilasflow-expressions skill before writing one.
- Validate before you save. `kilasflow workflow validate --file wf.json` (`validate-workflow-document`) checks a draft the way the API would, compiles it, and saves nothing; fix every diagnostic it prints, then `kilasflow workflow create --file wf.json`.
- Say which skills informed a write. `--skills-used kilasflow-workflow-lifecycle,kilasflow-expressions` on a mutating verb records the names on the revision, publish event or credential audit row it leaves, so adoption is measurable from the history; reads do not take the flag, and a name the bundle does not ship comes back in `meta.warnings`. Name the skills you loaded in your report as well.
- Describe before configuring. `kilasflow node describe <type>` gives the definition the server will run, and `kilasflow node options <type> --property <key>` loads a field's values from the service that owns them; neither is guessable.
- A step you would build twice is a sub-workflow, and a workflow you would run by hand twice wants a trigger. Invoke the kilasflow-triggers skill.
- Make a retry safe before you retry. The server honours `Idempotency-Key` on `run-workflow` and on a datastore row write: the same key with the same request is answered with the first outcome, marked `Idempotent-Replayed: true`, and repeats no side effect; the same key with a different request is refused `409`. `--idempotency-key <key>` on `kilasflow run`, `kilasflow datastore rows insert` (`insert-datastore-row`) and `kilasflow datastore rows upsert` (`upsert-datastore-row`) carries it. Without a key, a retry is a second execution.
- Watch what a run did before reporting it: `kilasflow run <workflowId> --wait` (`run-workflow`) to its terminal status, then the trace, then `kilasflow exec list --workflow <workflowId>` (`list-executions`) when you need the history.
- Name a resource by the id its own listing returns. `kilasflow workflow list` (`list-workflows`), `kilasflow credential list` (`list-credentials`) and `kilasflow datastore rows <datastoreId>` (`list-datastore-rows`) page with `--limit` and `--cursor`; a name is not an id and a truncated listing is not an absence.

## Decision tree

```
what is in front of you?
|
+-- the start of a session
|     -> kilasflow context
|        then the skill that matches the task, from the table below
|
+-- a workflow to create, edit, publish, activate, version or restore
|     -> kilasflow-workflow-lifecycle
|
+-- a node to configure, or a parameter name you are not certain of
|     -> kilasflow-node-configuration (kilasflow node describe <type> first)
|
+-- a value to read or transform between nodes
|     -> kilasflow-expressions
|
+-- something other than you must start the workflow
|     -> kilasflow-triggers
|
+-- it failed, produced the wrong output, or never started
|     -> kilasflow-debugging
|
+-- a failure must be caught, retried, alerting or answered to a caller
|     -> kilasflow-error-handling
|
+-- an AI agent, a chat, an LLM chain or answers from documents (RAG)
|     -> kilasflow-ai-agents
|
+-- items to batch or loop, a file or binary payload, one workflow calling another
|     -> kilasflow-flow-patterns
|
+-- a secret, a token, an API key or a database connection
|     -> kilasflow-credentials
|
+-- rows, columns, filters or CSV
|     -> kilasflow-datastore
|
+-- n8n in, or n8n out
|     -> kilasflow-import-export
|
+-- a node type of your own
|     -> kilasflow-node-packs
|
+-- customers, tenants, iframes or branding
|     -> kilasflow-embedding
|
+-- the installation itself: roles, readiness, migrations, backups
|     -> kilasflow-operations
|
+-- no verb for what you need
      -> kilasflow api <operation-id>   (kilasflow api --list enumerates them)
```

### The skills

| Skill | Load when |
| --- | --- |
| `kilasflow-workflow-lifecycle` | creating, editing, publishing, activating, versioning or restoring a workflow; "workflow", "publish", "activate", "version", "restore", "save" |
| `kilasflow-expressions` | a node parameter reads or transforms data: `{{ }}`, `$json`, `$node`, `$now`, Luxon, an expression error |
| `kilasflow-node-configuration` | configuring a node, or a parameter name, option source, port or `typeVersion` is in question: "node describe", "node options", "parameter", "load options" |
| `kilasflow-triggers` | the workflow must be started by something else: "webhook", "trigger", "schedule", "form", "activation" |
| `kilasflow-debugging` | a run failed, produced the wrong output or never started: "failed", "error", "wrong output", "trace" |
| `kilasflow-error-handling` | a failure must be caught, retried, alerted on or answered to an HTTP caller: "retry", "timeout", "error workflow", "respond" |
| `kilasflow-ai-agents` | building an agent, chat, LLM chain or RAG workflow: "agent", "AI", "LLM", "chat model", "tool", "memory", "RAG", "embeddings", "vector store" |
| `kilasflow-flow-patterns` | items must be batched or looped, a file is read or produced, or one workflow calls another: "loop", "batch", "binary", "file", "PDF", "sub-workflow", "execute workflow" |
| `kilasflow-credentials` | a secret, token or key is involved: "credential", "secret", "token", "auth", "api key" |
| `kilasflow-datastore` | reading or writing a table: "datastore", "table", "columns", "rows", "filter", "CSV" |
| `kilasflow-import-export` | migrating from n8n or exporting back: "n8n", "migration", "import", "export", "lossy" |
| `kilasflow-node-packs` | authoring, validating or installing a node type: "pack", "pack.json", "WASM", "sidecar" |
| `kilasflow-embedding` | a host product integrates KilasFlow: "embed", "tenant", "iframe", "API key", "branding" |
| `kilasflow-operations` | operating the installation: "deploy", "upgrade", "migrate", "backup", "ready", "tenant" |

### The command surface

<!-- generated:command-reference -->
```text
# every verb this binary implements, and the operation it drives.
# generated from `kilasflow help --json`, and regenerated whenever the command tree changes.
kilasflow serve                         local                                  run the API, worker and scheduler (the default when no verb is given)
kilasflow version                       local                                  print this binary's version and, when a server is reachable, its version
kilasflow health                        get-health                             report that the process is up (does not check dependencies)
kilasflow ready                         get-ready                              report whether the instance can serve; exits 6 when it cannot
kilasflow updates                       get-updates                            show the newest version the server knows of and the published security faults of its own, without asking anybody
kilasflow updates check                 check-updates                          have the server ask GitHub for a newer version and for published security faults now; installs nothing
kilasflow help                          local                                  list the verbs this binary implements
kilasflow context                       local                                  read-only briefing for a first turn: server, identity, workflows, datastores, credentials, node types, skills
kilasflow api                           local                                  call any operation the running server serves, by operation id (--list to enumerate)
kilasflow auth login                    local                                  validate a token against the server and store it at 0600 in the configuration file
kilasflow auth logout                   local                                  remove the stored token, keeping the server URL
kilasflow auth whoami                   get-me                                 print the identity the configured credential resolves to
kilasflow workflow list                 list-workflows                         list workflows, newest first (--limit, --cursor, --tag, --name, --active, --metadata)
kilasflow workflow get                  get-workflow                           read one workflow by id
kilasflow workflow create               create-workflow                        create a workflow from a canonical document (--file <path>|-)
kilasflow workflow import               import-workflow [guarded]              import n8n workflow JSON as a draft (--file <path>|- with --name, or --dir <directory>; --workflow n8nId=workflowId) (guarded)
kilasflow workflow import-all           import-workflows [guarded]             import every workflow of an n8n export as drafts and connect their calls with each other (--file <path>|- or --dir <directory>; --preview saves nothing) (guarded)
kilasflow workflow validate             validate-workflow-document             check a draft document the way the API would, saving nothing (--file <path>|-)
kilasflow workflow duplicate            duplicate-workflow                     copy a workflow (--name <name> to rename the copy)
kilasflow workflow versions             list-workflow-versions                 list a workflow's revisions (--limit, --cursor)
kilasflow workflow get-version          get-workflow-version                   read one revision of a workflow, with its document
kilasflow workflow publish-events       list-workflow-publish-events           read a workflow's publish audit trail
kilasflow workflow export               export-workflow                        export a workflow as n8n JSON (--out <file> writes the bare n8n document; --all --out-dir <dir> writes every workflow to one)
kilasflow workflow diagnostics          workflow-diagnostics                   read the import report stored with a revision
kilasflow workflow activate             activate-workflow [guarded]            activate a workflow's latest revision, publishing its endpoint; --base-version refuses when somebody saved a newer one, and --all activates every inactive workflow (guarded)
kilasflow workflow deactivate           deactivate-workflow [guarded]          take a workflow's published endpoint offline; --all deactivates every active workflow (guarded)
kilasflow workflow delete               delete-workflow [guarded]              delete a workflow, retaining its audit trail (guarded)
kilasflow workflow update               update-workflow                        save an edited document as the workflow's new revision (--file <path>|-); what an active workflow runs does not change until it is published
kilasflow workflow restore              restore-workflow-version               append a new revision carrying an older revision's document (--reason)
kilasflow workflow publish              publish-workflow-version [guarded]     make one revision the version production traffic runs, activating the workflow if it was not (--reason, guarded)
kilasflow workflow webhooks             list-workflow-webhooks                 list the public address of every webhook trigger in the workflow; an address answers once the workflow is active
kilasflow workflow triggers             list-workflow-triggers                 list how the triggers that poll a service or hold a connection open are doing, and why one does not work
kilasflow workflow listen               listen-for-webhook-request             let a webhook trigger of a workflow that is not active take one real request, without running anything (--wait to stay until it comes, --seconds, --restart for another one)
kilasflow workflow listen-status        get-webhook-listen                     say whether the trigger still waits for its test request, and print the request once it came
kilasflow workflow listen-stop          stop-webhook-listen                    stop waiting for a test request, and delete the one that came
kilasflow workflow staging get          get-workflow-staging                   read what is on staging, its address, the revision in production, the one a rollback goes back to, and what staging still needs a counterpart for
kilasflow workflow staging set          stage-workflow [guarded]               serve a revision's API endpoints at the staging address, with the test credentials and tables chosen for it; production does not change (--revision, --credential, --data-table, --workflow, --collection, --allow, --reason, guarded)
kilasflow workflow staging stop         unstage-workflow [guarded]             take a workflow off staging; its choices are kept, and production does not change (guarded)
kilasflow workflow staging promote      promote-workflow-staging [guarded]     publish exactly the revision that is on staging, with production's own credentials and data, activating the workflow if it was not (--revision, --reason, guarded)
kilasflow workflow rollback             rollback-workflow [guarded]            publish the revision production ran before this one; again goes back one further (--revision, --reason, guarded)
kilasflow workflow rename-node          update-workflow                        rename a node, by its name or id, and every expression and script that reads it by name; saves a new revision
kilasflow workflow tidy                 update-workflow                        lay a workflow's nodes out from left to right, none on another; saves a new revision when one moved
kilasflow workflow diff                 get-workflow-version                   say what differs between two revisions: nodes, parameters, connections, settings (--from, --to); without them, what was saved since the revision that is live, or since the one before
kilasflow workflow run-draft            run-workflow-draft                     run a document as this workflow without saving it (--file <path>|-, --wait to watch it finish)
kilasflow workflow convert              convert-workflow-fragment              translate n8n nodes or a whole n8n export into canonical nodes and connections, saving nothing (--file <path>|-)
kilasflow workflow contract             get-workflow-contract                  read the input and output schemas a workflow declares to its callers
kilasflow workflow set-metadata         set-workflow-metadata                  replace a workflow's host metadata, the labels your own system keeps on it (--metadata)
kilasflow run                           run-workflow                           start a workflow run (--wait to watch it finish)
kilasflow exec list                     list-executions                        list executions, newest first (--workflow, --status, --trigger, --custom-data, --environment, --started-after, --started-before, --limit, --cursor)
kilasflow exec get                      get-execution                          read one execution, with its node-run trace (--no-data or --max-data for a run with much data)
kilasflow exec cancel                   cancel-execution                       request cancellation of a queued or running execution
kilasflow exec retry                    retry-execution                        start a fresh execution of the same workflow, input and trigger as one that finished (--current-revision runs the workflow's newest revision)
kilasflow exec delete                   delete-execution [guarded]             delete a finished execution with its trace and stored payloads (guarded)
kilasflow exec trace                    stream-execution-events                collect an execution's events into one envelope, stopping at its outcome
kilasflow exec tail                     stream-execution-events                stream an execution's events as they arrive (one object per line; the documented exception)
kilasflow exec document                 get-execution-document                 read the workflow document an execution ran, including an unsaved draft's
kilasflow exec binary                   get-execution-binary                   read a file one of the execution's items carries (--out <path> saves it)
kilasflow exec chat-reply               reply-to-execution-chat                answer the question a Respond to Chat node is waiting on in a run of the editor's chat (--session, --message)
kilasflow event publish                 publish-event                          publish an event, starting every active workflow that listens for its type (--payload)
kilasflow event subscriptions           list-event-subscriptions               list the event types at least one active workflow listens for
kilasflow tool list                     list-tools                             list the tools active workflows publish: their names, descriptions and input schemas
kilasflow tool call                     call-tool                              run the workflow that publishes a tool and print its answer (--input, --context)
kilasflow debug eval                    eval-expression                        evaluate an expression against an execution's stored trace, as a node's parameters saw it (--execution <id>, --node <nodeId>, --run <n>, --item <n>), or as a step after it would (--output <n>)
kilasflow node list                     list-node-types                        list the node catalogue the server will run
kilasflow node search                   list-node-types                        find node types by what they do (--category, --limit), best match first
kilasflow node describe                 list-node-types                        print one node type's definition from the catalogue (--version for one of its older versions)
kilasflow node options                  load-node-property-options             load a property's selectable values from the service that owns them (--property, --version, --mode, --credential, --param, --parameters)
kilasflow node schema                   load-node-property-schema              load the columns a resource mapper maps onto, with types and required flags (--property, --version, --mode, --credential, --param, --parameters)
kilasflow node icon                     get-node-icon                          read the artwork a node ships (--version, --theme, --out <path> saves it)
kilasflow node grammar                  get-expression-grammar                 list the roots and functions an expression in a node parameter may use
kilasflow credential list               list-credentials                       list stored credentials, without any secret value (--limit, --cursor)
kilasflow credential get                get-credential                         read one credential, without its secret value
kilasflow credential test               test-credential                        run the credential type's probe and report pass or fail
kilasflow credential create             create-credential [guarded]            store a credential from a JSON document (--file <path>|-, guarded)
kilasflow credential update             update-credential [guarded]            replace a stored credential from a JSON document (--file <path>|-, guarded)
kilasflow credential delete             delete-credential [guarded]            remove a stored credential; one a workflow attaches is refused unless --force (guarded)
kilasflow credential import-n8n         create-credential [guarded]            store the credentials of n8n export:credentials --all --decrypted (--file <path>|-; --preview stores nothing) (guarded)
kilasflow credential types              list-credential-types                  list the credential types the server knows, with the fields each takes
kilasflow credential test-payload       test-credential-payload                probe credential fields without saving them (--file <path>|-)
kilasflow datastore list                list-datastores                        list datastores (--limit, --cursor)
kilasflow datastore get                 get-datastore                          read one datastore and its columns
kilasflow datastore rows                list-datastore-rows                    read one page of a datastore's rows (--limit, --cursor, --where, --filter, --sort, --select)
kilasflow datastore export              export-datastore-rows                  export a datastore's rows as CSV (--out <path> writes a file, the default streams to stdout; --system-columns adds id, createdAt and updatedAt)
kilasflow datastore create              create-datastore [guarded]             create a data table (--columns for its columns, which can also be added afterwards) (guarded)
kilasflow datastore rename              rename-datastore [guarded]             rename a data table (<datastoreId> <newName>, guarded)
kilasflow datastore delete              delete-datastore [guarded]             delete a data table and every row it holds (guarded)
kilasflow datastore clear               clear-datastore [guarded]              delete every row of a data table, keeping its schema (guarded)
kilasflow datastore columns add         add-datastore-column [guarded]         append one column to a data table (<datastoreId> <name> --type <type>; --unique, --required, --default, --option, --references and --accept describe it, guarded)
kilasflow datastore columns rename      rename-datastore-column [guarded]      rename one column of a data table (<datastoreId> <name> <newName>, guarded)
kilasflow datastore columns drop        delete-datastore-column [guarded]      drop one column of a data table and the values in it (guarded)
kilasflow datastore rows get            get-datastore-row                      read one row by its id
kilasflow datastore rows count          count-datastore-rows                   count the rows that match, or every row without a condition (--where, --filter)
kilasflow datastore rows insert         insert-datastore-row                   write one row (--values, --idempotency-key)
kilasflow datastore rows update         update-datastore-rows                  set columns on every row that matches (--where or --filter, and --values)
kilasflow datastore rows upsert         upsert-datastore-row                   update the rows that match, or insert one when none does (--where or --filter, and --values)
kilasflow datastore rows increment      increment-datastore-rows               add to a number column on every row that matches, without losing a concurrent write (--where or --filter, --amount)
kilasflow datastore rows delete         delete-datastore-rows [guarded]        delete every row that matches (--where or --filter, guarded)
kilasflow datastore rows import         import-datastore-rows                  write a file of rows, all of them or none (--file <path>|-: CSV, a JSON array of rows, or one JSON row per line); --upsert-on updates the rows it already holds
kilasflow datastore rows import-status  get-datastore-import                   read a background import's state, its counts and the rows it refused
kilasflow datastore columns unique      set-datastore-column-unique [guarded]  make a column refuse repeated values, or allow them again (--unique true|false, guarded)
kilasflow datastore endpoint-workflow   get-datastore-endpoint-workflow        draft a workflow that serves a data table as a REST API, saving nothing (--resource, --operations)
kilasflow datastore files upload        upload-datastore-file                  store a file in one row's file column, replacing the one it held (--from <path>|-, --text or --base64)
kilasflow datastore files download      download-datastore-file                read the file one row's file column holds (--out <path> saves it)
kilasflow datastore files clear         clear-datastore-file [guarded]         empty one row's file column and delete the file (guarded)
kilasflow variable list                 list-variables                         list the variables workflows read as $vars.KEY, with their values
kilasflow variable create               create-variable [guarded]              add a variable (--value, --staging-value, guarded)
kilasflow variable update               update-variable [guarded]              change a variable's values or key; what is left out stays (--value, --staging-value, --key, guarded)
kilasflow variable delete               delete-variable [guarded]              remove a variable; a workflow that still reads it gets an empty value (guarded)
kilasflow schedule list                 list-schedules                         list cron schedules, each in plain words too (--limit, --cursor, --locale)
kilasflow schedule preview              preview-schedule                       read a cron expression in plain words with its next run times, storing nothing (--cron)
kilasflow schedule timezones            list-schedule-timezones                list the time zones a cron expression's TZ= prefix takes
kilasflow schedule create               create-schedule [guarded]              run a workflow on a cron expression (--cron, --node, --active, guarded)
kilasflow schedule update               update-schedule [guarded]              change when a schedule fires, or pause and resume it (--cron, --active, guarded)
kilasflow schedule delete               delete-schedule [guarded]              delete a schedule, so its workflow no longer runs on it (guarded)
kilasflow tenant list                   list-tenants                           list every tenant in this deployment (operator credential)
kilasflow tenant get                    get-tenant                             read one tenant (operator credential)
kilasflow tenant users                  list-tenant-users                      list a tenant's accounts, without any password hash (operator credential)
kilasflow tenant delete                 delete-tenant [guarded]                delete a tenant and everything it owns (operator credential, guarded)
kilasflow tenant create                 create-tenant [guarded]                add a tenant (--name, the id when left out) (operator credential, guarded)
kilasflow tenant update                 update-tenant [guarded]                merge a patch into a tenant's settings (--settings) (operator credential, guarded)
kilasflow tenant hosts list             list-endpoint-hosts                    list the host each workspace's API is served at (operator credential)
kilasflow tenant hosts remove           remove-endpoint-host [guarded]         take an API host from the workspace that has it (operator credential, guarded)
kilasflow tenant usage                  get-tenant-usage                       read what a tenant used over a range of UTC days (--from, --to, --granularity) (operator credential)
kilasflow tenant create-key             create-tenant-api-key [guarded]        mint a tenant-wide API key for a tenant and print it once (--label) (operator credential, guarded)
kilasflow tenant users create           create-tenant-user [guarded]           create a dashboard account that can sign in at once, from a document with email, name and password (--file <path>|-) (operator credential, guarded)
kilasflow tenant users disable          disable-tenant-user [guarded]          stop an account signing in, keeping what it authored (operator credential, guarded)
kilasflow tenant users enable           enable-tenant-user [guarded]           let a disabled account sign in again with its existing password (operator credential, guarded)
kilasflow tenant users set-password     set-tenant-user-password [guarded]     replace an account's password, from a document with password (--file <path>|-) (operator credential, guarded)
kilasflow api-key list                  list-api-keys                          list this tenant's API keys, newest first, without any secret (--limit, --cursor)
kilasflow api-key create                create-api-key [guarded]               mint an API key for this tenant and print it once (--label, --scope, --workflow, --expires-at) (guarded)
kilasflow api-key revoke                revoke-api-key [guarded]               stop an API key working, at once and for good (guarded)
kilasflow endpoint list                 list-endpoints                         list the API endpoints active workflows answer, and the address they are served at (--environment)
kilasflow endpoint openapi              get-endpoints-openapi                  read the OpenAPI document of the endpoints this workspace serves (--environment)
kilasflow endpoint requests             list-endpoint-requests                 list recent requests to the endpoints, newest first (--method, --pattern, --outcome, --environment, --before, --limit)
kilasflow endpoint stats                get-endpoint-stats                     count each endpoint's requests, errors and response times over a window (--window, --environment)
kilasflow endpoint host get             get-endpoint-host                      read the host the endpoints are served at, or the DNS record that proves another host before it is set (--host)
kilasflow endpoint host set             set-endpoint-host [guarded]            serve the endpoints at the root of a host of this workspace's own, proven with a DNS record, in place of the one it had (guarded)
kilasflow endpoint host clear           delete-endpoint-host [guarded]         stop serving the endpoints at the workspace's own host; the handle address keeps answering (guarded)
kilasflow endpoint keys list            list-endpoint-keys                     list the keys callers of the endpoints hold, without any secret
kilasflow endpoint keys create          create-endpoint-key [guarded]          mint a key for callers of the endpoints and print it once (--name, --endpoint, --rate-limit, --environment) (guarded)
kilasflow endpoint keys delete          delete-endpoint-key [guarded]          revoke an endpoint key; its callers are refused from the next request (guarded)
kilasflow overview                      get-overview                           read this workspace's counts and its last 24 hours of runs, with the newest failures
kilasflow usage                         get-usage                              read what this tenant used over a range of UTC days: runs, run time, model calls and tokens (--from, --to, --granularity)
kilasflow notification deliveries       list-notification-deliveries           list outbound notifications and whether they were delivered, newest first (--status, --limit)
kilasflow embed create-session          create-embed-session [guarded]         mint a short-lived session token for an embedded editor or data table and print it once (--file <path>|-) (guarded)
kilasflow pack validate                 local                                  check a pack directory or a pack.json the way the server would load it
kilasflow pack install                  local [guarded]                        install a pack directory into the packs directory of the server on this machine (--dry-run shows what it adds and may reach)
kilasflow pack uninstall                local [guarded]                        take an installed pack out of the packs directory of the server on this machine (--dry-run changes nothing)
kilasflow pack list                     local                                  list the packs installed in the packs directory of the server on this machine, and whether the server would load them
kilasflow skills list                   local                                  list the skills this binary ships, with the situation each one is for
kilasflow skills show                   local                                  print one skill's SKILL.md, or one of its reference files (--reference <file>)
kilasflow skills install                local                                  install the bundle into a harness directory (--target, --scope, --force, --dry-run)
kilasflow skills check                  local                                  compare an installed bundle with this binary's and exit non-zero on drift
kilasflow skills export                 local                                  write the bundle as the harness index (--format json) or a tarball (--format tar)
kilasflow mcp serve                     local                                  serve the Model Context Protocol on stdin and stdout, or over HTTP with --http, one tool per verb
```
<!-- /generated:command-reference -->

### Protocol, in order

```
1. kilasflow context                     what exists, before you plan
2. load the skill the tree above names   before you act on that surface
3. read what you are about to change     workflow get, node describe, datastore get
4. change it                             workflow create --file, or kilasflow api <operation-id>
5. verify it                             re-read what you saved and check it came back
6. run it                                kilasflow run <workflowId> --wait
7. explain it                            kilasflow exec get <executionId>, then exec trace
8. report it                             what changed, what it cost, what you could not verify
```

## Anti-patterns

- "The workflow is simple, I will just build it" → the document shape, the connection kinds and the save path are a surface you have not read → invoke kilasflow-workflow-lifecycle and start from `kilasflow workflow get <workflowId>` or a canonical document.
- "I know this node's parameters" → the catalogue changes per version and the server ignores what a node does not declare → `kilasflow node describe <type>` first, then configure.
- "I will activate it so I can test it" → activation publishes a public endpoint and compiles the graph → test with `kilasflow run <workflowId> --wait` and read the trace; activate only when the user asked for it.
- "I will keep the key in a Set node" → the secret is then in the document, in every revision of it and in every export → invoke kilasflow-credentials; credentials are referenced by id.
- "Validation passed, so it is fine" → validation is structural, so an unknown node type or a full port is only found when the graph compiles or runs → verify by re-reading the saved document, then by running it.
- "The error is obvious, I will patch it" → a symptom has more than one cause, and the patch hides the evidence → invoke kilasflow-debugging and read the trace first.
- "A Code node is faster here" → it hides the transformation from the document and from the trace → invoke kilasflow-expressions first.
- "I will retry the run, it is a read" → a run is a write, and a retry without a key is a second execution with the same effects as the first → make the step repeatable, or pass `--idempotency-key` on `kilasflow run`.
- "There is no verb for it, so it cannot be done" → the verbs are a convenience over the API, not the API → `kilasflow api --list` prints the operations the running server serves.
- "An embed session is broken because it cannot delete or import" → a session can never delete, import or manage datastores, at any scope, and activates only with `workflow:activate` → do those from the operator's own credential, and read references/SESSION_AUTHORITY.md in kilasflow-embedding.
- "The agent token has the scope, so the call will work" → an embed session is confined to the workflow and the resources of the revision it was minted from, and a scoped key is bounded by its own `scopes` → read the refusal: exit code 3 with `scope_denied` means drop the step, not retry it.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you have not yet picked a skill and want a small document to save, run and read back |
