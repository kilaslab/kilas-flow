---
title: Deleting a tenant
description: Remove a customer and all their data, and know what stays behind.
sidebar:
  order: 6
---

One call removes a customer and everything KilasFlow holds for them:

```bash
curl -X DELETE https://flows.example/api/v1/tenants/acme \
  -H "Authorization: Bearer $KILASFLOW_AUTH_OPERATOR_KEY"
```

:::danger[This cannot be undone]
Nothing is exported or kept. The only way back is a [backup](/operate/upgrades/) of the database
and the files from before the call. If you still have to bill the customer, read their
[usage](/operate/tenants/#what-a-tenant-used) first.
:::

Only the [operator key](/operate/tenants/#the-operator-credential) can do this. Everybody else
gets `403`.

## Check that it finished

**Send the same request again.** The customer is gone when the answer has `"tenantRemoved": false`
and every count is zero. Repeat until then. It is always safe to repeat.

- If a step fails, the answer is `500` and names the step. The steps after it did not run. The
  tenant stays locked out, so send the request again.
- If your client or proxy gives up waiting, the deletion goes on. The SDK waits 30 seconds by
  default. Send the request again.
- An unknown id answers `200` with zeros, not `404`.

## The steps, in order

Each step is finished before the next one starts. The names are the ones in the log and in an
error.

| Step | What it does | Tables it empties |
| --- | --- | --- |
| `lock-out` | Revokes the keys and disables the accounts, so nothing new comes in | none yet |
| `stop-triggers` | Asks services such as Telegram to forget the tenant's webhooks | none |
| `triggers` | Closes webhooks, schedules, polls, endpoints and tools | `poll_cursors`, `schedules`, `host_event_deliveries`, `host_event_subscriptions`, `tool_bindings`, `rate_limit_buckets`, `webhook_deliveries`, `webhook_routes`, `webhook_bindings`, `endpoint_handles`, `endpoint_hosts`, `endpoint_keys`, `endpoint_requests`, `endpoint_request_gaps` |
| `binaries` | Deletes the files of runs and data tables below `binary.root` | none |
| `files` | Deletes the tenant's folders below `files.root` and `commands.root`. Ends its [coding agents](/guides/coding-agent/) and deletes their folders and conversations. If the runner does not answer, the step fails. | none |
| `runs` | Deletes runs and their data | `execution_node_runs`, `execution_waits`, `execution_plans`, `execution_custom_data`, `executions`, `idempotency_keys` |
| `definitions` | Deletes workflows with their versions, credentials, variables, Simple Memory conversations, kept endpoint answers, notifications and usage | `secret_bindings`, `variables`, `credentials`, `credential_events`, `workflow_versions`, `workflow_publish_events`, `workflow_static_data`, `dedupe_keys`, `dedupe_marks`, `workflow_tags`, `workflow_metadata`, `chat_memory_messages`, `endpoint_answers`, `webhook_listens`, `workflows`, `outbound_events`, `usage_days`, `usage_day_shares`, `usage_model_days` |
| `sessions` | Forgets agent conversations in this process, with `ai.memory_store: memory`, and stops the Node.js process that ran the tenant's [community nodes](/guides/community-nodes/) | none |
| `datastores` | Drops the data tables | `datastore_import_jobs`, `datastore_columns`, `datastores` |
| `vectors` | Deletes vector documents | `vector_documents_384`, `vector_documents_768`, `vector_documents_1024`, `vector_documents_1536`, `vector_store_documents`, `vector_collections` |
| `identity` | Deletes the keys, the connected apps, the accounts and the tenant itself | `api_keys`, `oauth_tokens`, `oauth_grants`, `users`, `tenants` |

## The answer

```json
{
  "tenantId": "acme",
  "tenantRemoved": true,
  "removed": {
    "api_keys": 2,
    "chat_memory_messages": 14,
    "credential_events": 7,
    "credentials": 3,
    "datastore_columns": 4,
    "datastore_import_jobs": 1,
    "datastores": 1,
    "dedupe_keys": 40,
    "dedupe_marks": 1,
    "endpoint_answers": 1,
    "endpoint_handles": 1,
    "endpoint_hosts": 1,
    "endpoint_keys": 1,
    "endpoint_request_gaps": 0,
    "endpoint_requests": 1,
    "execution_custom_data": 2,
    "execution_node_runs": 12,
    "execution_plans": 1,
    "execution_waits": 1,
    "executions": 6,
    "host_event_deliveries": 1,
    "host_event_subscriptions": 1,
    "tool_bindings": 1,
    "idempotency_keys": 2,
    "oauth_grants": 1,
    "oauth_tokens": 2,
    "outbound_events": 3,
    "poll_cursors": 1,
    "rate_limit_buckets": 2,
    "schedules": 1,
    "secret_bindings": 1,
    "tenants": 1,
    "usage_day_shares": 0,
    "usage_days": 4,
    "usage_model_days": 1,
    "users": 3,
    "variables": 1,
    "vector_collections": 0,
    "vector_documents_1024": 0,
    "vector_documents_1536": 0,
    "vector_documents_384": 0,
    "vector_documents_768": 0,
    "vector_store_documents": 0,
    "webhook_bindings": 1,
    "webhook_deliveries": 9,
    "webhook_listens": 0,
    "webhook_routes": 1,
    "workflow_metadata": 2,
    "workflow_publish_events": 2,
    "workflow_static_data": 1,
    "workflow_tags": 3,
    "workflow_versions": 4,
    "workflows": 2
  },
  "datastoreTables": 1,
  "binaries": { "executions": 6, "files": 11, "bytes": 2473194 }
}
```

`removed` counts the rows in every table, also where there was nothing. `datastoreTables` counts
the data tables that were dropped, and `binaries` the files deleted from disk.

## What it does not remove

If you have to prove a deletion, handle these yourself:

| What stays | What to do |
| --- | --- |
| Backups, WAL archives and replicas from before the call | Delete them, or let them expire |
| Log lines, which name the tenant | Delete them where you collect logs |
| Embed sessions already handed out, valid for 15 minutes by default and 30 at most. They can still write rows. | Repeat the request after that time |
| A run that a worker is still finishing. It can write rows and files again. | Repeat until the counts are zero |
| Webhooks at a service that did not answer | Read the log, and remove them at the service |
| Conversations in another process, with `ai.memory_store: memory` | Restart that process |
| The Node.js process of the tenant's community nodes at another worker, until it has been idle for `sidecar.idle_timeout` | Wait, or restart that worker |
| Conversations in the customer's own PostgreSQL or Redis | Belongs to the customer |
| Files on another machine's disk, if `binary.root`, `files.root` or a coding agent's folder is not shared | Delete them on that machine |
| Folders below `codingagent.shared_workspace` | They are yours, so delete what you don't need |
