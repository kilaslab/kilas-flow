---
title: Executions
description: "List, inspect, cancel, retry, delete, and follow executions on the event stream, and download the files their nodes produced. Generated from the live OpenAPI document."
sidebar:
  order: 2
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

List, inspect, cancel, retry, delete, and follow executions on the event stream, and download the files their nodes produced.

## List workflow executions (`list-executions`)

`GET /api/v1/executions`

Returns one page of execution history, newest first.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `workflowId` | query | no | string | Only list executions of this workflow |
| `status` | query | no | array or null | Only list executions in these statuses |
| `trigger` | query | no | string | Only list executions started by this trigger |
| `startedAfter` | query | no | string | Only list executions that started at or after this RFC 3339 time |
| `startedBefore` | query | no | string | Only list executions that started before this RFC 3339 time |
| `limit` | query | no | integer | Maximum executions to return (default 25) |
| `cursor` | query | no | string | Opaque cursor from a previous listing's nextCursor |
| `customData` | query | no | array or null | Keep only executions whose custom data, saved by an Execution Data node, matches: key=value for that exact value, or a bare key for any value. Repeat the parameter to require several (all must match). Keys and values compare exactly, case included. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ExecutionListResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionListResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `items` | yes | `array or null` | — |
| `nextCursor` | no | `string` | Pass back as ?cursor= to read the next page |

Response (skeleton — every field, placeholder values):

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

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/executions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
for await (const execution of client.iterateExecutions({ workflowId })) {
  console.log(execution.id, execution.status);
}
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/executions?workflowId=" + url.QueryEscape(workflowId) + "&limit=100")
```

:::

Embed: Allow with `workflow:read` (every other workflow scope carries it), on the session’s own workflow only — the gate refuses any other workflow id. The query must name the session’s own workflow in `workflowId`.

## Get a workflow execution (`get-execution`)

`GET /api/v1/executions/{id}`

Returns durable execution state and its ordered node-run trace.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ExecutionResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `actorId` | no | `string` | Who queued this run, for a manual run or a retry: the host's identifier for an embed session's user, host-asserted and not verified; for a run started in the background, the execution that started it. Absent for other trigger-started runs and runs queued before attribution. |
| `actorKeyId` | no | `string` | Who queued this run, for a manual run or a retry: the identifier of the API key. Absent for trigger-started runs and runs queued before attribution. |
| `actorKind` | no | `string` | Who queued this run: for a manual run or a retry, user for a signed-in person, key for an API key, embed for an embed session; workflow for a run another workflow started in the background. Absent for other trigger-started runs and runs queued before attribution. |
| `actorLabel` | no | `string` | Who queued this run, for a manual run or a retry: the email address, API key name, or embed display name, where one is known; for a run started in the background, the name of the workflow that started it. Absent for other trigger-started runs and runs queued before attribution. |
| `approvalUrl` | no | `string` | The approval page, for a run waiting on an approval only. Absent for an embed session and a scoped API key |
| `cancellationRequestedAt` | no | `string` | — |
| `customData` | no | `object` | Key/value pairs an Execution Data node saved on this run, such as a customer or order ID: at most 10, keys of up to 50 characters, values of up to 255. Absent when none was saved. |
| `destinationMode` | no | `string` | Whether a partial run executed its destination node (inclusive) or only the nodes before it (exclusive). |
| `destinationNodeId` | no | `string` | The node a partial manual run stopped at: only that node and what it needed ran. Absent for a run of the whole graph. |
| `draft` | no | `boolean` | True when the run executed an unsaved draft. workflowVersionId then names the revision that was the latest when it was queued; GET /executions/{id}/document returns the document that ran. |
| `error` | no |  | — |
| `finishedAt` | no | `string` | — |
| `id` | yes | `string` | — |
| `input` | no |  | — |
| `nodeRuns` | yes | `array or null` | — |
| `output` | no |  | — |
| `parentExecutionId` | no | `string` | The execution that called this one, for a sub-workflow run |
| `resumeAt` | no | `string` | When a waiting run resumes on its own: a timer wait, or a chat question whose wait has a limit |
| `resumeUrl` | no | `string` | The link a call resumes a waiting run with. Absent for an embed session and a scoped API key |
| `retryOf` | no | `string` | The execution this one retries. The identifier is kept after that execution is deleted, so it may name a run that no longer exists. |
| `reusedExecutionId` | no | `string` | The earlier manual run whose node outputs a partial run was allowed to reuse. A node run with status reused was fed from it. |
| `startedAt` | yes | `string` | — |
| `status` | yes | `string` | — |
| `test` | no | `boolean` | True for a test run: one queued with test, a retry of one, or a sub-workflow run one called. Node pack requests for it carried X-KilasFlow-Execution-Test: true. |
| `trigger` | yes | `string` | — |
| `triggerNodeId` | no | `string` | The trigger node this run started from, when one workflow declares several |
| `waitingChatMessage` | no | `string` | The question a Respond to Chat node asked, for a run waiting on the chat's reply only |
| `waitingQuestion` | no | `string` | What a person is asked, for a run waiting on somebody's decision or reply: an agent's tool call that needs a yes, or a node that sent a message and waits for its answer. They answer on the page resumeUrl opens |
| `workflowId` | yes | `string` | — |
| `workflowVersionId` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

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
  "error": null,
  "finishedAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "input": null,
  "nodeRuns": [
    {
      "aiLog": {
        "droppedEntries": 0,
        "entries": [
          {}
        ]
      },
      "attempt": 0,
      "console": null,
      "error": null,
      "finishedAt": "2026-01-02T15:04:05Z",
      "input": null,
      "nodeId": "string",
      "output": null,
      "response": null,
      "runIndex": 0,
      "sequence": 0,
      "startedAt": "2026-01-02T15:04:05Z",
      "status": "string"
    }
  ],
  "output": null,
  "parentExecutionId": "string",
  "resumeAt": "2026-01-02T15:04:05Z",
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

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/executions/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const execution = await client.getExecution(executionId);
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/executions/" + url.PathEscape(executionId))
```

:::

Embed: Allow with `workflow:read` (every other workflow scope carries it). Which workflow an execution belongs to is known only after loading it, so the handler checks it. An execution of another workflow answers `404`, not `403`; a sub-workflow run started from the session’s own workflow is readable.

## Get the workflow document an execution ran (`get-execution-document`)

`GET /api/v1/executions/{id}/document`

Returns the document the execution ran: the revision workflowVersionId names, or, for a run of an unsaved draft (draft: true), the draft itself, which no revision holds.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ExecutionDocumentResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionDocumentResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `document` | yes | `Document` | The document the execution ran |
| `document.connections` | yes | `array or null` | — |
| `document.id` | yes | `string` | — |
| `document.name` | yes | `string` | — |
| `document.nodes` | yes | `array or null` | — |
| `document.pinData` | no | `object` | — |
| `document.schemaVersion` | yes | `integer` | — |
| `document.settings` | yes | `object` | — |
| `document.tags` | no | `array or null` | — |
| `draft` | yes | `boolean` | True when the document is an unsaved draft the run was queued with, rather than a saved revision |

Response (skeleton — every field, placeholder values):

```json
{
  "document": {
    "connections": [
      {
        "id": "string",
        "kind": "string",
        "source": {},
        "target": {}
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
        "position": {},
        "settings": {},
        "type": "string",
        "typeVersion": 1
      }
    ],
    "pinData": {},
    "schemaVersion": 0,
    "settings": {},
    "tags": [
      "string"
    ]
  },
  "draft": false
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/executions/{id}/document" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it). Which workflow an execution belongs to is known only after loading it, so the handler checks it. An execution of another workflow answers `404`, not `403`; a sub-workflow run started from the session’s own workflow is readable.

## Read a file an execution stored (`get-execution-binary`)

`GET /api/v1/executions/{id}/binary/{binaryId}`

Streams the contents of one binary reference found on an item of the execution's node runs, held to the same tenant and workflow ownership as reading the execution. Raster images, PDF, plain text, CSV and JSON answer inline with their own type; every other type answers as application/octet-stream with an attachment disposition, and download=true asks for the attachment whatever the type. A reference the execution's items do not carry answers 404, and so does one whose contents the server no longer holds (or never held for this run: pinned data, a sub-workflow's file).

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |
| `binaryId` | path | yes | string | The id of a binary reference on one of the execution's items |
| `download` | query | no | boolean | Answer as an attachment to save, whatever the file's type |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | The file's bytes | `application/octet-stream` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/executions/{id}/binary/{binaryId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it). Which workflow an execution belongs to is known only after loading it, so the handler checks it. An execution of another workflow answers `404`, not `403`; a sub-workflow run started from the session’s own workflow is readable.

## Cancel a workflow execution (`cancel-execution`)

`POST /api/v1/executions/{id}/cancel`

Requests cancellation of queued or running work.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `202` | Accepted | `application/json` — `ExecutionRequestResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionRequestResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `createdAt` | yes | `string` | — |
| `destinationMode` | no | `string` | Whether a partial run executes its destination node (inclusive) or only the nodes before it (exclusive). |
| `destinationNodeId` | no | `string` | The node this partial run stops at. Absent for a run of the whole graph. |
| `draft` | no | `boolean` | True when the run executes an unsaved draft rather than the revision workflowVersionId names. |
| `id` | yes | `string` | — |
| `input` | no |  | — |
| `reusedExecutionId` | no | `string` | The earlier manual run whose node outputs this partial run may reuse instead of executing those nodes again. Absent when there was none to build on. |
| `status` | yes | `string` | — |
| `test` | no | `boolean` | True when the run was queued as a test run. |
| `trigger` | yes | `string` | — |
| `triggerNodeId` | no | `string` | — |
| `workflowId` | yes | `string` | — |
| `workflowVersionId` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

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

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/cancel" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
await client.cancelExecution(executionId);
```

```go title="Go"
req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/executions/"+url.PathEscape(executionId)+"/cancel", nil)
resp, err := http.DefaultClient.Do(req)
```

:::

Embed: Allow with `workflow:run`. Only a run of the session’s own workflow can be cancelled. Another workflow’s run, including a sub-workflow run the session started, answers `404`, not `403`.

## Retry a finished execution (`retry-execution`)

`POST /api/v1/executions/{id}/retry`

Starts a new execution from a finished one's workflow, revision and input — the revision that ran, not the workflow's newest, unless useCurrentRevision asks for the newest — under the trigger the original ran under, so a retried webhook run is a webhook run again; a retried sub-workflow run has no caller, so it runs as a manual one. The new execution names the one it retries in retryOf. A retry is held to everything a run is: the run scope, the caller's own workflow, the tenant's run rate limit, and the node catalogue as it stands now. An execution that is still queued or running is refused with 409, and so is one waiting on an approval: retrying it would run the same input beside itself.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |

Request body: `application/json` — `RetryExecutionInputBody`

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `useCurrentRevision` | no | `boolean` | Run the workflow's newest revision instead of the one this execution ran: the retry to make after fixing the workflow. The original's trigger node must still exist there. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `ExecutionResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `actorId` | no | `string` | Who queued this run, for a manual run or a retry: the host's identifier for an embed session's user, host-asserted and not verified; for a run started in the background, the execution that started it. Absent for other trigger-started runs and runs queued before attribution. |
| `actorKeyId` | no | `string` | Who queued this run, for a manual run or a retry: the identifier of the API key. Absent for trigger-started runs and runs queued before attribution. |
| `actorKind` | no | `string` | Who queued this run: for a manual run or a retry, user for a signed-in person, key for an API key, embed for an embed session; workflow for a run another workflow started in the background. Absent for other trigger-started runs and runs queued before attribution. |
| `actorLabel` | no | `string` | Who queued this run, for a manual run or a retry: the email address, API key name, or embed display name, where one is known; for a run started in the background, the name of the workflow that started it. Absent for other trigger-started runs and runs queued before attribution. |
| `approvalUrl` | no | `string` | The approval page, for a run waiting on an approval only. Absent for an embed session and a scoped API key |
| `cancellationRequestedAt` | no | `string` | — |
| `customData` | no | `object` | Key/value pairs an Execution Data node saved on this run, such as a customer or order ID: at most 10, keys of up to 50 characters, values of up to 255. Absent when none was saved. |
| `destinationMode` | no | `string` | Whether a partial run executed its destination node (inclusive) or only the nodes before it (exclusive). |
| `destinationNodeId` | no | `string` | The node a partial manual run stopped at: only that node and what it needed ran. Absent for a run of the whole graph. |
| `draft` | no | `boolean` | True when the run executed an unsaved draft. workflowVersionId then names the revision that was the latest when it was queued; GET /executions/{id}/document returns the document that ran. |
| `error` | no |  | — |
| `finishedAt` | no | `string` | — |
| `id` | yes | `string` | — |
| `input` | no |  | — |
| `nodeRuns` | yes | `array or null` | — |
| `output` | no |  | — |
| `parentExecutionId` | no | `string` | The execution that called this one, for a sub-workflow run |
| `resumeAt` | no | `string` | When a waiting run resumes on its own: a timer wait, or a chat question whose wait has a limit |
| `resumeUrl` | no | `string` | The link a call resumes a waiting run with. Absent for an embed session and a scoped API key |
| `retryOf` | no | `string` | The execution this one retries. The identifier is kept after that execution is deleted, so it may name a run that no longer exists. |
| `reusedExecutionId` | no | `string` | The earlier manual run whose node outputs a partial run was allowed to reuse. A node run with status reused was fed from it. |
| `startedAt` | yes | `string` | — |
| `status` | yes | `string` | — |
| `test` | no | `boolean` | True for a test run: one queued with test, a retry of one, or a sub-workflow run one called. Node pack requests for it carried X-KilasFlow-Execution-Test: true. |
| `trigger` | yes | `string` | — |
| `triggerNodeId` | no | `string` | The trigger node this run started from, when one workflow declares several |
| `waitingChatMessage` | no | `string` | The question a Respond to Chat node asked, for a run waiting on the chat's reply only |
| `waitingQuestion` | no | `string` | What a person is asked, for a run waiting on somebody's decision or reply: an agent's tool call that needs a yes, or a node that sent a message and waits for its answer. They answer on the page resumeUrl opens |
| `workflowId` | yes | `string` | — |
| `workflowVersionId` | yes | `string` | — |

Request (minimal — required fields only):

```json
{}
```

Response (skeleton — every field, placeholder values):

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
  "error": null,
  "finishedAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "input": null,
  "nodeRuns": [
    {
      "aiLog": {
        "droppedEntries": 0,
        "entries": [
          {}
        ]
      },
      "attempt": 0,
      "console": null,
      "error": null,
      "finishedAt": "2026-01-02T15:04:05Z",
      "input": null,
      "nodeId": "string",
      "output": null,
      "response": null,
      "runIndex": 0,
      "sequence": 0,
      "startedAt": "2026-01-02T15:04:05Z",
      "status": "string"
    }
  ],
  "output": null,
  "parentExecutionId": "string",
  "resumeAt": "2026-01-02T15:04:05Z",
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

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/retry" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const retry = await client.retryExecution(executionId, { useCurrentRevision: true });
console.log(retry.id, retry.retryOf);
```

```go title="Go"
resp, err := http.Post(baseURL+"/api/v1/executions/"+url.PathEscape(executionId)+"/retry", "application/json", strings.NewReader(`{"useCurrentRevision":true}`))
```

:::

Embed: Allow with `workflow:run`. Only a run of the session’s own workflow can be retried: a sub-workflow run it started is readable but answers `404` here, because its retry would start the other workflow. The document that would run is checked against the session’s confinement first; see [Embed sessions](/guides/embed-sessions/#confinement).

## Answer a run's chat question from the editor (`reply-to-execution-chat`)

`POST /api/v1/executions/{id}/chat-reply`

Answers the question a Respond to Chat node set to wait asked in a run the editor's test chat started, as the public chat's next message in the session would: the reply becomes the waiting node's output, with the text in chatInput, and the run is queued again. Only a manual run queued from the chat (not a retry) is answered, and only in the session that started it: a signed-in member answers a member's run, and an embed session with workflow:run answers a run of its own workflow that a session with the same actor id started (403 otherwise, and for a session that names no actor). An API key answers none. A run that is not waiting on the chat, whose wait expired, or whose question another reply answered first is refused with 409; the wait is consumed in one step, so of two racing replies one resumes the run. Text only: a reply carries no files.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |

Request body: `application/json` — `ChatReplyInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `chatInput` | yes | `string` | The reply, which becomes the waiting node's output as chatInput |
| `sessionId` | yes | `string` | The editor chat's session: the sessionId of the message that started the run |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `202` | Accepted | `application/json` — `ExecutionRequestResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ExecutionRequestResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `createdAt` | yes | `string` | — |
| `destinationMode` | no | `string` | Whether a partial run executes its destination node (inclusive) or only the nodes before it (exclusive). |
| `destinationNodeId` | no | `string` | The node this partial run stops at. Absent for a run of the whole graph. |
| `draft` | no | `boolean` | True when the run executes an unsaved draft rather than the revision workflowVersionId names. |
| `id` | yes | `string` | — |
| `input` | no |  | — |
| `reusedExecutionId` | no | `string` | The earlier manual run whose node outputs this partial run may reuse instead of executing those nodes again. Absent when there was none to build on. |
| `status` | yes | `string` | — |
| `test` | no | `boolean` | True when the run was queued as a test run. |
| `trigger` | yes | `string` | — |
| `triggerNodeId` | no | `string` | — |
| `workflowId` | yes | `string` | — |
| `workflowVersionId` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
  "chatInput": "string",
  "sessionId": "string"
}
```

Response (skeleton — every field, placeholder values):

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

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/chat-reply" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"chatInput":"string","sessionId":"string"}'
```

Embed: Allow with `workflow:run`.

## Delete a finished execution (`delete-execution`)

`DELETE /api/v1/executions/{id}`

Permanently removes one execution with its node-run trace and the binary payloads it stored. An execution that is still queued, running, being cancelled or waiting is refused with 409: cancel it first. Only the tenant's own authority may delete — an embed session and a scoped API key are refused. A retry of the deleted execution keeps naming it in retryOf.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `204` | No Content |  |
| `default` | Error | `application/problem+json` |

:::code

```sh title="curl"
curl -X DELETE "$KILASFLOW_HOST/api/v1/executions/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
await client.deleteExecution(executionId);
```

```go title="Go"
req, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/v1/executions/"+url.PathEscape(executionId), nil)
resp, err := http.DefaultClient.Do(req)
```

:::

Embed: Deny — `403` “This embed session cannot delete an execution.” Run history is the tenant’s record of what a session did, so no scope lets a session delete an execution.

## Evaluate an expression against an execution (`eval-expression`)

`POST /api/v1/executions/{id}/eval`

Evaluates one expression against the node outputs an execution's trace already stores, under the budget a node of that revision is given, and answers the value and its JSON shape. Nothing is written and nothing runs: this reads what a field held while the workflow ran. With a nodeId the expression is evaluated as that node's parameters were, against one item of one of its runs (run and item pick them), so $json is the item the node received. The grammar is the one every workflow document is already evaluated with, and $env is the runtime's allowlist rather than the process environment.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |

Request body: `application/json` — `EvalExpressionInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `expression` | yes | `string` | The expression to evaluate. A template carrying {{ }} delimiters is evaluated exactly as a document parameter is; without them the whole text is taken as the expression body. |
| `item` | no | `integer` | Which item of that run's input is $json, counted from 0 as $itemIndex counts them. Defaults to 0. Needs nodeId. |
| `nodeId` | no | `string` | The node whose parameters the expression stands in for: $json is an item the node received, $input its run's input, and every earlier node is read as it stood when that run started. Omit it to read the run through $node alone. |
| `run` | no | `integer` | Which run of the node, counted from 0 as $runIndex counts them: a delivery the runner pruned is not a run. Defaults to the last run that received items. Needs nodeId. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `EvalExpressionResource` |
| `default` | Error | `application/problem+json` |

Fields of the `EvalExpressionResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | `string` | The JSON shape the value has |
| `value` | yes |  | The evaluated result |

Request (minimal — required fields only):

```json
{
  "expression": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "type": "string",
  "value": null
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/executions/{id}/eval" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"expression":"string"}'
```

Embed: Allow with `workflow:read` (every other workflow scope carries it). Which workflow an execution belongs to is known only after loading it, so the handler checks it. An execution of another workflow answers `404`, not `403`; a sub-workflow run started from the session’s own workflow is readable.

## Stream execution events (`stream-execution-events`)

`GET /api/v1/executions/{id}/events`

Live standardized event feed for one execution. Replays retained events after Last-Event-ID, then streams until the execution reaches a terminal state. A run that has already finished answers 404 when its record is gone, and otherwise replays its outcome and closes.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Execution identifier |
| `Last-Event-ID` | header | no | string | Resume after this event ID |
| `from` | query | no | integer | Resume after this event ID when a header cannot be set |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `text/event-stream` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/executions/{id}/events" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it). Which workflow an execution belongs to is known only after loading it, so the handler checks it. An execution of another workflow answers `404`, not `403`; a sub-workflow run started from the session’s own workflow is readable.
