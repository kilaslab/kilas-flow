---
name: kilasflow-triggers
description: Use when a workflow has to be started by something other than you — an inbound HTTP request, a hosted form, a cron schedule, a chat message in the editor, a manual run or another workflow — or when an activated workflow receives nothing. Triggers on "webhook", "trigger", "schedule", "form", "chat", "activation".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow run
  - kilasflow event publish
  - kilasflow event subscriptions
  - kilasflow tool list
  - kilasflow tool call
  - kilasflow schedule list
  - kilasflow schedule preview
  - kilasflow schedule create
  - kilasflow schedule update
  - kilasflow schedule delete
  - kilasflow workflow webhooks
  - kilasflow workflow triggers
  - kilasflow workflow listen
  - kilasflow workflow listen-status
  - kilasflow workflow listen-stop
  - kilasflow endpoint list
  - kilasflow endpoint requests
  - kilasflow workflow activate
  - kilasflow workflow deactivate
  - kilasflow workflow get
  - kilasflow workflow publish-events
  - kilasflow exec list
  - kilasflow exec get
  - kilasflow api
kilasflow_operations:
  - run-workflow
  - publish-event
  - list-event-subscriptions
  - list-schedules
  - preview-schedule
  - create-schedule
  - update-schedule
  - delete-schedule
  - get-workflow
  - list-workflow-publish-events
  - list-executions
  - get-execution
  - list-workflow-webhooks
  - list-workflow-triggers
  - listen-for-webhook-request
  - get-webhook-listen
  - stop-webhook-listen
  - list-endpoints
  - list-endpoint-requests
  - activate-workflow
  - deactivate-workflow
kilasflow_nodes:
  - kilasflow.manual
  - kilasflow.chatTrigger
  - kilasflow.webhook
  - kilasflow.apiEndpoint
  - kilasflow.formTrigger
  - kilasflow.schedule
  - kilasflow.executeWorkflowTrigger
  - kilasflow.executeWorkflow
  - kilasflow.respondToWebhook
  - kilasflow.sendEvent
  - kilasflow.errorTrigger
kilasflow_expression_roots: []
kilasflow_not_shipped: []
---

## Non-negotiables

1. Never activate to test. Activation mints and binds the workflow's public webhook routes, creates its schedule rows, compiles the latest revision and writes a publish audit row, all in one transaction. Run it with `kilasflow run <workflowId>` (`run-workflow`) instead, and activate only when the user asked for the endpoint.
2. A delivery runs the **active** revision; a manual run runs the **latest saved** one. `POST /workflows/{id}/run` queues the newest revision without activating anything, while a webhook, a schedule and a sub-workflow call all queue against the revision that was activated. "It saves but the webhook still runs the old graph" is not a bug: activate again.
3. Never guess an inbound URL. A route is 16 random bytes hex-encoded to 32 characters, minted per trigger node and reused forever, so the `path` parameter is a label rather than an address — it is deliberately not unique, and the node's own description says two workflows in different tenants may share one. Read the real address with the `list-workflow-webhooks` operation through `kilasflow api`.
4. A trigger that authenticates but has nothing to check against is refused at activation, and once active it refuses every caller. The four inbound modes are `none`, `basicAuth`, `headerAuth` and `jwtAuth`, each needing a credential of the matching type attached to the node. Leave it `none` only for an endpoint that is meant to be public, and know that a deployment can refuse those outright with `webhook.require_auth`.

## Strong defaults

- Start from the validated example: `kilasflow skills show kilasflow-triggers --reference EXAMPLE.md` is a Schedule trigger feeding an HTTP Request node, with the interval rows and the timezone setting spelled out.
- Kinds that start a run all leave the same execution record. Most are stored in the durable queue before they start. A webhook or API endpoint whose caller waits for the answer runs at once: its run is stored before the first node that may write, send or call something, and just after the answer, usually within 0.2 seconds, if none does (docs: concepts/execution-model):
  - `kilasflow.manual` — the editor or a manual run; the root a bare `kilasflow run` starts from.
  - `kilasflow.chatTrigger` — a message from the editor Chat panel (`action`, `sessionId`, `chatInput`). Execute never fires it with an empty item; on a chat-only graph it opens the panel instead. Made public (`public: true`) and active, it also answers visitors at the workflow's own `/webhook/<route>/chat`, as a hosted page or for a chat widget.
  - `kilasflow.webhook` — an inbound HTTP request on one of the methods the node declares (`httpMethod`, or `multipleMethods` with `httpMethods`).
  - `kilasflow.apiEndpoint`: a request to an address you design, such as `GET /v1/orders/:id`, served under `/endpoints/<handle>/`. It is the one for an HTTP API of the tenant's own: it checks the request against a JSON Schema, answers 405 for a wrong method, and can ask for an endpoint key, a JWT or an HMAC signature. A caller that sends an `Idempotency-Key` header may repeat a `POST`, `PUT`, `PATCH` or `DELETE`: the workflow runs once and the repeat gets the first answer. The option `idempotencyKey` is `accept` (default), `require` or `ignore`. End its branch with `kilasflow.respondToWebhook`. `kilasflow endpoint list` (`list-endpoints`) prints every active one with its address, `kilasflow endpoint requests` (`list-endpoint-requests`) what was asked and answered (docs: concepts/api-endpoints).
  - `kilasflow.formTrigger` — a hosted page at the workflow's own URL that is a GET, plus the POST its submission is. Each answer is under its field's `fieldLabel`. A field of `fieldType` `upload` puts its files in the item's binary properties, named by the label with `_` for other characters (`multipleFiles` takes several: `Photos_0`, `Photos_1`); `file` is the older kind, base64 text in the JSON.
  - `kilasflow.schedule` — cron, from the node's Trigger rules intervals or the legacy `cron` parameter.
  - `kilasflow.executeWorkflowTrigger` — where a workflow called by `kilasflow.executeWorkflow` begins.
- A trigger binds an endpoint only when it is enabled and resolves a non-empty path: extraction skips a disabled node, so switching one off is how a document stops serving a URL without deactivating the whole workflow.
  - `kilasflow.toolTrigger` — a call from the AI agent of the product KilasFlow is embedded in. The node declares a tool `name`, a `description` that says when to use it, and typed `inputs`; the workflow reads `$json.input.<name>` (what the agent filled in, already checked) and `$json.context` (what the product itself says about the call). Its answer is the body of the first Respond to Webhook node; without one the call succeeds with no result. An active workflow's tools are listed by `kilasflow tool list` (`list-tools`) and run by `kilasflow tool call <name> --input '<json>'` (`call-tool`).
- The kind is recorded on the run: `manual`, `webhook`, `schedule`, `poll`, `queue`, `hostEvent`, `tool` or `subworkflow`. A sub-workflow call, including an error workflow, is `subworkflow` and carries `parentExecutionId`.
- Check the state before believing anything: `kilasflow workflow get <workflowId>` (`get-workflow`) reports `active`, `latestVersion` and `activeVersion`. An inactive workflow has no endpoint and no schedule row, and every delivery to it is a 404.
- Start one yourself with `kilasflow run <workflowId>` (`run-workflow`): `--input` or `--input-file` for the item, `--trigger <nodeId>` to start from one trigger only, `--wait` to follow it and exit non-zero on a failed run (`--poll` sets the read-back interval; the global `--timeout` is the wait deadline, five minutes when you name none). A workflow that declares several triggers otherwise fires all of them with the same item.
- A trigger node it cannot start from is refused, not ignored: the answer is 422 with the node named, and `/triggerNodeId` as the path — a disabled node, a node this workflow does not have, or a node something feeds into.
- Schedules are rows that activation keeps in step with the document. Read them with `kilasflow schedule list` (`list-schedules`, `--limit` and `--cursor`) and look at `cron`, `active` and `nextRunAt`. A schedule finer than the 15-second tick fires once per tick, not more often.
- Say when a cron fires before you store one: `kilasflow schedule preview --cron "TZ=Asia/Jakarta 0 9 * * 1-5"` (`preview-schedule`) answers with the zone, the expression in plain words and the next run times, and saves nothing. An expression without a `TZ=` prefix is read in UTC.
- A schedule beside the workflow's own trigger is a guarded write: `kilasflow schedule create <workflowId> --cron "…" --yes` (`create-schedule`, `--node <nodeId>` to start from one trigger, `--active false` to store it paused), `kilasflow schedule update <scheduleId> --cron "…"` or `--active false --yes` (`update-schedule`; what you leave out stays as it is) and `kilasflow schedule delete <scheduleId> --yes` (`delete-schedule`). They need the user's explicit instruction. The rows a Schedule Trigger node owns are created and removed by activation, so change those in the document.
- Read an address before anything is active: `kilasflow workflow webhooks <workflowId>` (`list-workflow-webhooks`) mints the route on first read and answers the same one ever after, so it can be handed to a sender first.
- Build on what the sender really sends instead of a guess: `kilasflow workflow listen <workflowId> <nodeId>` (`listen-for-webhook-request`) lets a webhook trigger of a workflow that is not active take one request, for 5 minutes, without running anything. Give the sender the address it prints, read the request with `kilasflow workflow listen-status` (`get-webhook-listen`), and pass `data.request` to `kilasflow run --input`. `--wait` stays until it comes, `--restart` waits for another one, and `kilasflow workflow listen-stop` (`stop-webhook-listen`) ends it. The address is public while it waits. An active workflow answers 409.
- Read why a trigger that polls (Gmail, IMAP, RSS) or holds a connection open (RabbitMQ, Kafka, Telegram with Delivery set to polling) starts nothing: `kilasflow workflow triggers <workflowId>` (`list-workflow-triggers`) answers a `state` per trigger, and for `failing` a `problem` code such as `login_refused`, `unreachable`, `not_found` or `in_use` (another workflow or program takes the same bot's messages). `monthly_limit` hides nothing: what else is wrong with the trigger is in `ownProblem`. The full error is in the server's log only. The list is empty while the workflow is inactive.
- Make a manual run you may repeat safe with `--idempotency-key <key>` on `kilasflow run`: the same key with the same request answers with the first run. A webhook delivery is deduplicated separately, by the sender's delivery id.
- Start every workflow that listens for something that happened in your own system with one call: `kilasflow event publish <type> --payload '<json>'` (`publish-event`) runs the active revision of each workflow whose event trigger lists the type, and answers which ran. Add `--idempotency-key <key>` or `--event-id <id>` so a retry starts nothing twice. `kilasflow event subscriptions` (`list-event-subscriptions`) lists the types some active workflow listens for.
- The publish trail is a read: `kilasflow workflow publish-events <workflowId>` (`list-workflow-publish-events`) records `published`, `unpublished` and `restored` with the actor and the reason. Activation writes one; deactivation writes the version that stopped serving.
- Confirm a delivery became a run with `kilasflow exec list --workflow <workflowId> --trigger webhook` (`list-executions`, `--status` is repeatable) and read the record with `kilasflow exec get <executionId>` (`get-execution`).
- Turning a workflow on is a guarded verb: `kilasflow workflow activate <workflowId> --yes` (`activate-workflow`) publishes the endpoint and exits 3 with `confirmation_required` without `--yes`, which is passed only on the user's explicit instruction. `kilasflow workflow deactivate <workflowId> --yes` (`deactivate-workflow`, idempotent, retains the pinned revision) turns it off. Activation's answer carries `notices[]`, one per trigger that still needs you to paste a URL somewhere.
- A called workflow must be **active**: a sub-workflow execution is created already claimed and pinned to the called workflow's active revision, so a call to one that is deactivated fails the calling node. Activation refuses that document up front with a **422** (`config.invalid`, the same status as a compile refusal), not a 500: the sentence names the calling node and the child by name and id — `node "Run billing" (call) calls workflow "Billing" (wf_…), which is not active: activate that workflow first, then activate this one` — and `errors[0].value.nodeId` is the node to fix; the same text is `error.message` in the CLI envelope (exit 2) and in the MCP tool result. A target that does not exist is reported differently ("does not exist in this workspace"), because the two need different fixes. A child run is its own execution row with `parentExecutionId`.
- A failure can be wired rather than watched: `settings.errorWorkflow` names another workflow's ID, and the engine starts it from `kilasflow.errorTrigger` with the error, after the failed run is terminal and never on a cancellation.
- Answer the caller from inside the run with `kilasflow.respondToWebhook`: the node publishes its status, headers and body as an event, so the caller is answered at that moment while the rest of the graph keeps going.
- Push live updates to a web page with the same node and `respondWith: eventStream`: it keeps the caller connected to `channel`, and `kilasflow.sendEvent` in any workflow sends to that channel. Build the channel's name from what the workflow has verified, never from the request alone. Nothing is stored, so the page loads the current state each time its `EventSource` opens.

## Decision tree

```
a workflow did not start
|
+-- is it active?
|     -> kilasflow workflow get <workflowId>: active=false means no route and no schedule row
|        kilasflow workflow activate <workflowId> --yes   (ask the user first)
|        a 409 here is a binding conflict: the same method bound twice on one route,
|        which an import declaring a single method beside a method list can produce
|
+-- active, and the caller got 404
|     -> read the minted address: kilasflow workflow webhooks <workflowId>
|        an unknown route, an inactive workflow and a wrong method are all the same 404
|        on purpose
|
+-- the caller got 403
|     -> the deployment sets webhook.require_auth and this trigger authenticates nothing
|        set Authentication to Basic, Header or JWT auth, attach the credential, activate again
|
+-- the caller got 401, or 500, or 413
|     -> 401: this trigger's own check refused the delivery
|        500: its credential cannot verify anything — the endpoint's fault, not the caller's
|        413: the body was larger than webhook.max_body_bytes (1 MiB by default),
|        or a request with files larger than webhook.max_upload_bytes (32 MiB)
|
+-- the caller got 429
|     -> Retry-After says when to try again; nothing ran
|        code rate_limited: the tenant is past its webhook deliveries per minute
|        code monthly_execution_limit_reached, without Retry-After: the tenant has used its
|        runs for the month; kilasflow usage shows monthlyLimit, and only the operator raises it
|        otherwise: it already has execution.max_queued_per_tenant runs waiting
|
+-- the caller got 200 with "Workflow was started" and no run exists
|     -> kilasflow exec list --workflow <workflowId> --trigger webhook
|        a filtered delivery, an ignored bot and a duplicate all answer 200 too
|
+-- the schedule never fired
|     -> kilasflow usage: does monthlyLimit say reached? Then nothing starts by itself this month
|        kilasflow schedule list: is there a row, is it active, is nextRunAt what you meant?
|        the row exists only while the workflow is active; times are the workflow timezone
|
+-- the graph called another workflow and that call failed
|     -> the called workflow must be active; its run is a separate execution row
|        with parentExecutionId (list-executions on the called workflow id)
|
+-- it never ran at all and the save was refused
      -> a compile refusal, not a trigger problem: nothing was queued
```


## Anti-patterns

- "I'll activate it so I can send it a request" → activation is a publish: it mints the public route, binds it, compiles the revision and fires the schedules → run the graph with `kilasflow run <workflowId> --wait` and read `kilasflow exec get <executionId>`; activate when the endpoint is the point.
- "The URL is the path I configured" → the `path` is a label; the address is an opaque minted route → read it with the `list-workflow-webhooks` operation and hand the sender that.
- "The caller gets one 404, so the route is wrong" → every miss answers the same 404, including a wrong method and an inactive workflow → check `active` first, then the method, then the address.
- "The sender cannot send a header, so I'll leave authentication off" → a trigger whose mode is `none` is publicly callable, and a deployment with `webhook.require_auth` refuses it outright → set Basic, Header or JWT auth and attach the credential the mode names; a mode with no matching credential is refused at activation rather than at the caller's first delivery.
- "The request arrived, so the workflow ran" → a filtered delivery, an ignored bot and a repeated delivery are all acknowledged with 200 and queue nothing → confirm the run with `kilasflow exec list --workflow <workflowId> --trigger webhook`, and read the delivery table in references/WEBHOOK_DELIVERY.md.
- "I will just run it again" → a manual retry without a key is a second execution → pass `--idempotency-key` on `kilasflow run`, or make the workflow's own steps repeatable.
- "The schedule exists in the API, so it will fire" → a schedule row a trigger owns is created by activation and removed by deactivation, and a row created through the schedules API is never touched by either → activate for the trigger's own intervals, and keep hand-made rows to workflows with no schedule trigger.
- "The webhook ran my latest edit" → deliveries run the active revision, so an unsaved or unactivated edit is invisible to the caller → activate again, or test the latest revision with `kilasflow run`.
- "The triggered run fired every trigger" → a bare run starts every root in the document → name the one you meant with `--trigger <nodeId>`.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you are writing a document whose first node is a trigger and need the stored shape of a schedule's interval rows |
| WEBHOOK_DELIVERY.md | a caller's request reached a webhook route and you need to know what it was answered with, why it was not answered, or whether it ran the workflow once |
