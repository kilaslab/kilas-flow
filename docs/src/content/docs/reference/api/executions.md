---
title: Executions
description: "List, read, follow, cancel, retry and delete executions, and download their files."
sidebar:
  order: 2
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List workflow executions

`GET /api/v1/executions` (`list-executions`)

Returns one page of execution history, newest first.

```sh
curl "$KILASFLOW_HOST/api/v1/executions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `workflowId` | query | string | Only list executions of this workflow. |
| `environment` | query | string | Only list executions of this side of the workflows. Omit for both. One of `production` or `staging`. |
| `status` | query | array of string | Only list executions in these statuses. |
| `trigger` | query | string | Only list executions started by this trigger. |
| `startedAfter` | query | string | Only list executions that started at or after this RFC 3339 time. |
| `startedBefore` | query | string | Only list executions that started before this RFC 3339 time. |
| `limit` | query | integer | Maximum executions to return (default 25). |
| `cursor` | query | string | Opaque cursor from a previous listing's nextCursor. |
| `customData` | query | array of string | Keep only executions whose custom data matches: key=value for that exact value, or a bare key for any value. Repeat the parameter to require several (all must match). Keys and values compare exactly, case included. |

**Answers** `200`:

```json
{
  "items": [
    {
      "actorId": "string",
      "actorKeyId": "string",
      "actorKind": "user",
      "actorLabel": "string",
      "customData": {},
      "durationMs": 0,
      "environment": "staging",
      "finishedAt": "2026-01-02T15:04:05Z",
      "id": "string",
      "parentExecutionId": "string",
      "retryOf": "string",
      "startedAt": "2026-01-02T15:04:05Z",
      "status": "string",
      "trigger": "string",
      "triggerNodeId": "string",
      "workflowId": "string",
      "workflowVersionId": "string"
    }
  ],
  "nextCursor": "string"
}
```

Can be missing: `nextCursor`.

| Field | Description |
| --- | --- |
| `nextCursor` | Pass back as ?cursor= to read the next page. |

**Embed sessions** need `workflow:read`, and reach only their own workflow. `workflowId` must name the session’s own workflow.

## Get a workflow execution

`GET /api/v1/executions/{id}` (`get-execution`)

Returns durable execution state and its ordered node-run trace.

```sh
curl "$KILASFLOW_HOST/api/v1/executions/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |
| `data` | query | boolean | false leaves out what the run and its steps took in and gave out, for a caller that waits for the run to end or wants its steps only. |
| `maxDataBytes` | query | integer | At most this much data in the answer. If the run has more, inputs, outputs and other data of its steps are left out, the largest first, until the rest fits. omitted then says what is missing and how large it is. Without it the answer has everything. |

**Answers** `200`:

```json
{
  "actorId": "string",
  "actorKeyId": "string",
  "actorKind": "user",
  "actorLabel": "string",
  "approvalUrl": "https://flows.example",
  "cancellationRequestedAt": "2026-01-02T15:04:05Z",
  "customData": {},
  "destinationMode": "inclusive",
  "destinationNodeId": "string",
  "draft": false,
  "environment": "staging",
  "error": null,
  "finishedAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "input": null,
  "nodeRuns": [
    {
      "aiLog": {
        "droppedEntries": 0,
        "entries": [
          {
            "durationMs": 0,
            "error": "string",
            "finishReason": "string",
            "id": "string",
            "input": null,
            "item": 0,
            "iteration": 0,
            "kind": "model",
            "messages": [
              {}
            ],
            "name": "string",
            "omittedMessages": 0,
            "output": "string",
            "parentId": "string",
            "previousMessages": 0,
            "purpose": "step",
            "response": {},
            "source": "string",
            "startedAt": "2026-01-02T15:04:05Z",
            "status": "running",
            "truncated": {},
            "usage": {}
          }
        ]
      },
      "attempt": 0,
      "console": null,
      "error": null,
      "finishedAt": "2026-01-02T15:04:05Z",
      "input": null,
      "nodeId": "string",
      "omitted": {
        "aiLog": 0,
        "console": 0,
        "input": 0,
        "output": 0,
        "response": 0
      },
      "output": null,
      "response": null,
      "runIndex": 0,
      "sequence": 0,
      "startedAt": "2026-01-02T15:04:05Z",
      "status": "string"
    }
  ],
  "omitted": {
    "input": 0,
    "output": 0
  },
  "output": null,
  "parentExecutionId": "string",
  "resumeAt": "2026-01-02T15:04:05Z",
  "resumeMethod": "POST",
  "resumeUrl": "https://flows.example",
  "retryOf": "string",
  "reusedExecutionId": "string",
  "startedAt": "2026-01-02T15:04:05Z",
  "status": "string",
  "test": false,
  "trigger": "string",
  "triggerNodeId": "string",
  "waitingChatMessage": "string",
  "waitingQuestion": "string",
  "workflowId": "string",
  "workflowVersionId": "string"
}
```

Can be missing: `actorId`, `actorKeyId`, `actorKind`, `actorLabel`, `approvalUrl`, `cancellationRequestedAt`, `customData`, `destinationMode`, `destinationNodeId`, `draft`, `environment`, `error`, `finishedAt`, `input`, `omitted`, `output`, `parentExecutionId`, `resumeAt`, `resumeMethod`, `resumeUrl`, `retryOf`, `reusedExecutionId`, `test`, `triggerNodeId`, `waitingChatMessage`, `waitingQuestion`.

| Field | Description |
| --- | --- |
| `actorId` | Who queued this run, for a manual run or a retry: the host's identifier for an embed session's user, host-asserted and not verified; for a run started in the background, the execution that started it. Absent for other trigger-started runs and runs queued before attribution. |
| `actorKeyId` | Who queued this run, for a manual run or a retry: the identifier of the API key. Absent for trigger-started runs and runs queued before attribution. |
| `actorKind` | Who queued this run: for a manual run or a retry, user for a signed-in person, key for an API key, embed for an embed session; workflow for a run another workflow started in the background. Absent for other trigger-started runs and runs queued before attribution. One of `user`, `key`, `embed` or `workflow`. |
| `actorLabel` | Who queued this run, for a manual run or a retry: the email address, API key name, or embed display name, where one is known; for a run started in the background, the name of the workflow that started it. Absent for other trigger-started runs and runs queued before attribution. |
| `approvalUrl` | The approval page, for a run waiting on an approval only. Absent for an embed session and a scoped API key. |
| `customData` | Key/value pairs saved on this run, such as a customer or order ID, by an Execution Data node or by the host that started it: at most 10, keys of up to 50 characters, values of up to 255. Absent when none was saved. |
| `destinationMode` | Whether a partial run executed its destination node (inclusive) or only the nodes before it (exclusive). One of `inclusive` or `exclusive`. |
| `destinationNodeId` | The node a partial manual run stopped at: only that node and what it needed ran. Absent for a run of the whole graph. |
| `draft` | True when the run executed an unsaved draft. workflowVersionId then names the revision that was the latest when it was queued; GET /executions/{id}/document returns the document that ran. |
| `environment` | staging for a run on the workflow's staging side. Absent for production. One of `staging`. |
| `omitted` | What was left out because of maxDataBytes, with the size of each in bytes. Absent when nothing was. |
| `parentExecutionId` | The execution that called this one, for a sub-workflow run. |
| `resumeAt` | When a waiting run resumes on its own: a timer wait, or a chat question whose wait has a limit. |
| `resumeMethod` | The HTTP method that resumeUrl takes; ANY is each of the others. Absent where resumeUrl is, and where it is a page for a person. One of `POST`, `GET`, `PUT`, `PATCH`, `DELETE` or `ANY`. |
| `resumeUrl` | The link a call resumes a waiting run with. Absent for an embed session and a scoped API key. |
| `retryOf` | The execution this one retries. The identifier is kept after that execution is deleted, so it may name a run that no longer exists. |
| `reusedExecutionId` | The earlier manual run whose node outputs a partial run was allowed to reuse. A node run with status reused was fed from it. |
| `test` | True for a test run: one queued with test, a retry of one, or a sub-workflow run one called. Node pack requests for it carried X-KilasFlow-Execution-Test: true. |
| `triggerNodeId` | The trigger node this run started from, when one workflow declares several. |
| `waitingChatMessage` | The question a Respond to Chat node asked, for a run waiting on the chat's reply only. |
| `waitingQuestion` | What a person is asked, for a run waiting on somebody's decision or reply: an agent's tool call that needs a yes, or a node that sent a message and waits for its answer. They answer on the page resumeUrl opens. |

**Embed sessions** need `workflow:read`. A run of another workflow answers `404`, unless the session’s workflow started it as a sub-workflow.

## Get the workflow document an execution ran

`GET /api/v1/executions/{id}/document` (`get-execution-document`)

Returns the document the execution ran: the revision workflowVersionId names, or, for a run of an unsaved draft (draft: true), the draft itself, which no revision holds.

```sh
curl "$KILASFLOW_HOST/api/v1/executions/{id}/document" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |

**Answers** `200`:

```json
{
  "document": {
    "connections": [
      {
        "id": "string",
        "kind": "string",
        "source": {
          "nodeId": "string",
          "port": "string"
        },
        "target": {
          "nodeId": "string",
          "port": "string"
        }
      }
    ],
    "id": "string",
    "name": "string",
    "nodes": [
      {
        "credentials": {},
        "disabled": false,
        "id": "string",
        "name": "string",
        "parameters": {},
        "position": {
          "x": 0,
          "y": 0
        },
        "settings": {},
        "type": "string",
        "typeVersion": 1
      }
    ],
    "pinData": {},
    "schemaVersion": 0,
    "settings": {},
    "staging": {
      "allow": [
        "string"
      ],
      "collections": {},
      "credentials": {},
      "dataTables": {},
      "revision": 0,
      "versionId": "string",
      "workflows": {}
    },
    "tags": [
      "string"
    ]
  },
  "draft": false
}
```

| Field | Description |
| --- | --- |
| `document` | The document the execution ran. |
| `draft` | True when the document is an unsaved draft the run was queued with, rather than a saved revision. |

**Embed sessions** need `workflow:read`. A run of another workflow answers `404`, unless the session’s workflow started it as a sub-workflow.

## Read a file an execution stored

`GET /api/v1/executions/{id}/binary/{binaryId}` (`get-execution-binary`)

Streams the contents of one binary reference found on an item of the execution's node runs, held to the same tenant and workflow ownership as reading the execution.

Raster images, PDF, plain text, CSV and JSON answer inline with their own type; every other type answers as application/octet-stream with an attachment disposition, and download=true asks for the attachment whatever the type. A reference the execution's items do not carry answers 404, and so does one whose contents the server no longer holds (or never held for this run: pinned data, a sub-workflow's file).

```sh
curl -o file "$KILASFLOW_HOST/api/v1/executions/{id}/binary/{binaryId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |
| `binaryId` | path | string, required | The id of a binary reference on one of the execution's items. |
| `download` | query | boolean | Answer as an attachment to save, whatever the file's type. |

**Answers** `200` with `application/octet-stream`. The file's bytes.

**Embed sessions** need `workflow:read`. A run of another workflow answers `404`, unless the session’s workflow started it as a sub-workflow.

## Cancel a workflow execution

`POST /api/v1/executions/{id}/cancel` (`cancel-execution`)

Requests cancellation of queued or running work.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/cancel" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |

**Answers** `202`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "destinationMode": "inclusive",
  "destinationNodeId": "string",
  "draft": false,
  "id": "string",
  "input": null,
  "reusedExecutionId": "string",
  "status": "string",
  "test": false,
  "trigger": "string",
  "triggerNodeId": "string",
  "workflowId": "string",
  "workflowVersionId": "string"
}
```

Can be missing: `destinationMode`, `destinationNodeId`, `draft`, `input`, `reusedExecutionId`, `test`, `triggerNodeId`.

| Field | Description |
| --- | --- |
| `destinationMode` | Whether a partial run executes its destination node (inclusive) or only the nodes before it (exclusive). One of `inclusive` or `exclusive`. |
| `destinationNodeId` | The node this partial run stops at. Absent for a run of the whole graph. |
| `draft` | True when the run executes an unsaved draft rather than the revision workflowVersionId names. |
| `reusedExecutionId` | The earlier manual run whose node outputs this partial run may reuse instead of executing those nodes again. Absent when there was none to build on. |
| `test` | True when the run was queued as a test run. |

**Embed sessions** need `workflow:run`. A run of another workflow answers `404`, also when the session’s workflow started it as a sub-workflow.

## Retry a finished execution

`POST /api/v1/executions/{id}/retry` (`retry-execution`)

Starts a new execution from a finished one's workflow, revision and input — the revision that ran, not the workflow's newest, unless useCurrentRevision asks for the newest — under the trigger the original ran under, so a retried webhook run is a webhook run again; a retried sub-workflow run has no caller, so it runs as a manual one.

The new execution names the one it retries in retryOf. A retry is held to everything a run is: the run scope, the caller's own workflow, the tenant's run rate limit, and the node catalogue as it stands now. An execution that is still queued or running is refused with 409, and so is one waiting on an approval: retrying it would run the same input beside itself. A retry that counts towards the month is refused like any such run: Refused with 429 and `monthly_execution_limit_reached` (with `limit`, `used` and `resetsAt` beside the code, and without a Retry-After) when the tenant has used its limits.maxExecutionsPerMonth; nothing is started then.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/retry" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"useCurrentRevision":true}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |

| Body field (the body is optional) | Type | Description |
| --- | --- | --- |
| `useCurrentRevision` | boolean | Run the workflow's newest revision instead of the one this execution ran: the retry to make after fixing the workflow. The original's trigger node must still exist there. |

**Answers** `201` with the same body as [Get a workflow execution](#get-a-workflow-execution).

**Embed sessions** need `workflow:run`. A run of another workflow answers `404`, also when the session’s workflow started it as a sub-workflow. What would run is checked against the session’s [confinement](/guides/embed-sessions/#confinement) first.

## Answer a run's chat question from the editor

`POST /api/v1/executions/{id}/chat-reply` (`reply-to-execution-chat`)

Answers the question a Respond to Chat node set to wait asked in a run the editor's test chat started, as the public chat's next message in the session would: the reply becomes the waiting node's output, with the text in chatInput, and the run is queued again.

Only a manual run queued from the chat (not a retry) is answered, and only in the session that started it: a signed-in member answers a member's run, and an embed session with workflow:run answers a run of its own workflow that a session with the same actor id started (403 otherwise, and for a session that names no actor). An API key answers none. A run that is not waiting on the chat, whose wait expired, or whose question another reply answered first is refused with 409; the wait is consumed in one step, so of two racing replies one resumes the run. Text only: a reply carries no files.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/chat-reply" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"sessionId":"session-1","chatInput":"Yes, go ahead"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `chatInput` | string, required | The reply, which becomes the waiting node's output as chatInput. |
| `sessionId` | string, required | The editor chat's session: the sessionId of the message that started the run. |

**Answers** `202` with the same body as [Cancel a workflow execution](#cancel-a-workflow-execution).

**Embed sessions** need `workflow:run`.

## Delete a finished execution

`DELETE /api/v1/executions/{id}` (`delete-execution`)

Permanently removes one execution with its node-run trace and the binary payloads it stored.

An execution that is still queued, running, being cancelled or waiting is refused with 409: cancel it first. Only the tenant's own authority may delete — an embed session and a scoped API key are refused. A retry of the deleted execution keeps naming it in retryOf.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/executions/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |

**Answers** `204` with no body.

## Evaluate an expression against an execution

`POST /api/v1/executions/{id}/eval` (`eval-expression`)

Evaluates one expression against the node outputs an execution's trace already stores, under the budget a node of that revision is given, and answers the value and its JSON shape.

Nothing is written and nothing runs: this reads what a field held while the workflow ran. With a nodeId the expression is evaluated as that node's parameters were, against one item of one of its runs (run and item pick them), so $json is the item the node received. The grammar is the one every workflow document is already evaluated with, and $env is the runtime's allowlist rather than the process environment.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/eval" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"expression":"{{ $json.total * 2 }}","nodeId":"start"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `expression` | string, required | The expression to evaluate. A template carrying {{ }} delimiters is evaluated exactly as a document parameter is; without them the whole text is taken as the expression body. |
| `item` | integer | Which item of that run's input is $json, counted from 0 as $itemIndex counts them. Defaults to 0. Needs nodeId. |
| `nodeId` | string | The node whose parameters the expression stands in for: $json is an item the node received, $input its run's input, and every earlier node is read as it stood when that run started. Omit it to read the run through $node alone. |
| `output` | integer | Evaluate as a step connected to this output of the node, counted from 0, instead of as the node itself: $json is an item that run put out there. The step needs no run of its own and need not be in the workflow yet. Needs nodeId. |
| `run` | integer | Which run of the node, counted from 0 as $runIndex counts them: a delivery the runner pruned is not a run. Defaults to the last run that received items. Needs nodeId. |

**Answers** `200`:

```json
{
  "type": "string",
  "value": null
}
```

| Field | Description |
| --- | --- |
| `type` | The JSON shape the value has. One of `string`, `number`, `boolean`, `array`, `object` or `null`. |
| `value` | The evaluated result. |

**Embed sessions** need `workflow:read`. A run of another workflow answers `404`, unless the session’s workflow started it as a sub-workflow.

## Stream execution events

`GET /api/v1/executions/{id}/events` (`stream-execution-events`)

Live standardized event feed for one execution. Replays retained events after Last-Event-ID, then streams until the execution reaches a terminal state. A run that has already finished answers 404 when its record is gone, and otherwise replays its outcome and closes.

```sh
curl -N "$KILASFLOW_HOST/api/v1/executions/{id}/events" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Execution identifier. |
| `Last-Event-ID` | header | string | Resume after this event ID. |
| `from` | query | integer | Resume after this event ID when a header cannot be set. |

**Answers** `200` with `text/event-stream`.

**Embed sessions** need `workflow:read`. A run of another workflow answers `404`, unless the session’s workflow started it as a sub-workflow.
