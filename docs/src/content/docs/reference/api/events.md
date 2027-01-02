---
title: Events
description: "The events of a run on its stream, and how to go on after a lost connection."
sidebar:
  order: 11
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

`GET /api/v1/executions/{id}/events` sends what happens in a run as server-sent events. [Get the results](/guides/get-notified/#the-event-stream-of-a-run) has a client.

| Event | Meaning |
| --- | --- |
| `execution.started` | The run started. With `data.recovered`, output you already have since the last wait comes again: a worker took the run over from one that stopped, or, with the status `queued`, the run waits in the queue until other large runs leave it memory. |
| `execution.completed` | The run succeeded. The stream closes. |
| `execution.failed` | The run failed. The stream closes. |
| `execution.cancelled` | The run was cancelled. The stream closes. |
| `node.started` | A node started. |
| `node.completed` | A node succeeded. |
| `node.failed` | A node failed. |
| `execution.waiting` | The run waits, for a time, a call or a person. |
| `webhook.response` | A Respond to Webhook node answered the caller. |
| `code.console` | A Code node printed. `data.lines` has the `level` (`log`, `info`, `warn`, `error` or `debug`), `text` and `at` of each line. `data.truncated` is true when lines were dropped. The node run keeps the same lines as `console`. |
| `ai.model.started` | An AI node called its model. `data` names the model and the iteration. |
| `ai.model.delta` | The model wrote more text, in `data.delta`. It comes about four times a second. |
| `ai.model.completed` | A model call ended. `data.usage` has the tokens, if the provider reports them. |
| `ai.model.failed` | A model call failed, and the run goes on: a fallback model answers, or a summary is skipped. `data.error` says why. |
| `ai.tool.started` | An agent called the tool in `data.tool`. `data.detail` has the arguments. |
| `ai.tool.completed` | A tool answered, in `data.detail`. |
| `ai.tool.failed` | A tool failed. `data.error` says why. The agent sees the error and may try again. |
| `ai.tool.waiting` | A tool call waits for a person. `ai.tool.completed` or `ai.tool.failed` follows later. |
| `ai.tool.progress` | An agent that runs as a tool started or ended a tool call of its own, in `nested`. |
| `ai.agent.completed` | An agent gave its final answer. |
| `ai.agent.failed` | An agent failed. |
| `execution.event` | An event newer than this list. Its `type` has the real name. |

New names can come with any minor release. Ignore the ones you do not know.

## Fields

Every event has the same fields. Secrets are removed from `data` before it is sent.

| Field | Type | Description |
| --- | --- | --- |
| `at` | string |  |
| `data` | any, optional | Redacted, type-specific detail. |
| `dataOmitted` | boolean, optional | The event had data that is not sent here. The run itself has it. |
| `environment` | string, optional | staging for a run on the workflow's staging side. Absent for production. |
| `executionId` | string |  |
| `id` | integer | Monotonic per execution; send back as Last-Event-ID to resume. |
| `nodeId` | string, optional |  |
| `runIndex` | integer, optional | On node.completed and node.failed: which run of the node this is, counting from zero. The tries of one run have the same. |
| `sequence` | integer, optional |  |
| `status` | string, optional |  |
| `type` | string |  |
| `workflowId` | string, optional |  |

## Reconnect

Send the last `id` you got as the `Last-Event-ID` header, or as `?from=` where you cannot set a header. The stream goes on from there with the events the server still has. A comment every 20 seconds keeps an idle connection open.

Stop reconnecting after an event that closes the stream. Events can be missed, and one with more than 1 KB of data can come without it, with `dataOmitted` set, so read the result from `GET /api/v1/executions/{id}`.
