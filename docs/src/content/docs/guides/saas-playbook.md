---
title: Integration playbook
description: The whole integration in order, from a customer's first tenant to production.
---

At the end of these steps each of your customers has workflows, credentials, runs and data
tables of their own, and edits the workflows inside your product. To see an embedded editor
running first, do the [Embed quickstart](/guides/embed-quickstart/).

Set up the server from the [operator checklist](/guides/embedding/#operator-checklist), and
[install the SDK](/guides/sdk/#install) in your backend. You will meet four secrets:

| Secret | Who has it | What it can do |
| --- | --- | --- |
| Operator key, `kfa1_…` | The job that signs up customers | Create and delete tenants. |
| Tenant key, `kfa1_…` | Your backend, one for each customer | Everything inside that tenant. |
| Embed session, `kfe1.…` | The browser, for 15 minutes | What you allow, on one workflow, data table or folder. |
| Webhook secret | Whoever calls the webhook | Start one workflow. |

KilasFlow does not know your users, and has no single sign-on. Your backend checks who the
user is before it asks for anything.

## 1. Create a tenant for each customer

Give each customer a [tenant](/operate/tenants/) of their own. This is hard to change later,
because everything you store carries its tenant. If two customers share one, its key reads
the workflows, runs and data of both, and only your own code keeps them apart.

Create the tenant and its first key with the operator key:

<!-- snippet: e2e provision -->
```sh
BASE=https://flows.example.com
OP="Authorization: Bearer $KILASFLOW_AUTH_OPERATOR_KEY"

# The tenant. The id is stable, appears in URLs and on every row, and must match
# ^[a-z0-9][a-z0-9_-]*$. A taken id answers 409.
curl -X POST "$BASE/api/v1/tenants" -H "$OP" -H 'content-type: application/json' \
  -d '{"id":"acme","name":"Acme"}'

# The tenant's first API key: the credential your backend will hold.
curl -X POST "$BASE/api/v1/tenants/acme/api-keys" -H "$OP" -H 'content-type: application/json' \
  -d '{"label":"acme backend"}'
# 201 {"id":"key_…","prefix":"c5d70e1c3ba1","label":"acme backend","token":"kfa1_…","createdAt":"…"}
```

Or with the SDK, in a client that has the operator key:

```ts
const tenant = await operator.createTenant({ id: 'acme', name: 'Acme' });
const key = await operator.createTenantApiKey(tenant.id, { label: 'acme backend' });
// key.token is shown only this once
```

Make the job safe to run twice. A `409` means that the tenant exists, and you need another
key only if you did not store the first. A tenant needs no user account, unless somebody
will sign in to its KilasFlow dashboard.

If your plans have [limits](/operate/tenants/#limits), set them here. Runs over
`maxConcurrentExecutions` wait in the queue, and `maxExecutionsPerMonth` is the number of
runs a month that the plan includes:

```ts
await operator.updateTenant('acme', {
  settings: { limits: { maxActiveWorkflows: 25, maxConcurrentExecutions: 4, maxExecutionsPerMonth: 5000 } }
});
```

## 2. Store the tenant key

You see the key once. Encrypt it and store it with the customer, together with its `id`,
which you need to revoke it, and its `prefix`, which is how you recognise it. Never send it to
a browser, put it in an address or log it.

Build one client for each tenant. Never change the key of a shared client, because a
request could then go out as the wrong customer:

```js
import { tenantClientFactory } from '@kilaslab/flow-sdk/server';

const forTenant = tenantClientFactory({ baseUrl: process.env.KILASFLOW_URL });
const client = forTenant(await secrets.tenantKey(organisationId));
```

To change a key, let the old one make the new one, and then revoke the old one. It answers
`401` from that moment:

<!-- snippet: e2e rotate -->
```sh
# 1. The current tenant key mints its successor. Omit `scopes` for a tenant-wide key.
curl -X POST "$BASE/api/v1/api-keys" -H "Authorization: Bearer $OLD_KEY" \
  -H 'content-type: application/json' -d '{"label":"acme backend 2"}'

# 2. Store the new token, and switch your backend to it.

# 3. Revoke the old key by its id, with the new key. It stops working at once.
curl -X DELETE "$BASE/api/v1/api-keys/$OLD_KEY_ID" -H "Authorization: Bearer $NEW_KEY"
```

If you lost the key, make another with the operator key, as in step 1. Use it to find the
lost one with `GET /api/v1/api-keys`, and revoke that.

## 3. Map your roles to scopes

KilasFlow has no roles for your users. You choose the [scopes](/guides/embed-sessions/#scopes)
of each session, for example:

| Your role | Scopes |
| --- | --- |
| Viewer | `workflow:read` |
| Editor | `workflow:read`, `workflow:write`, `workflow:run` |
| Admin | The editor's, `workflow:publish` and `workflow:activate` |
| Data user | `datastore:read`, `datastore:write`, in a session for one data table |

For a job of your own that needs less than the tenant key, make a [scoped
key](/operate/tenants/#scoped-api-keys).

## 4. List and create workflows

An editor session opens one workflow and cannot list the others. Your list and your **New
automation** button call your backend, which uses the tenant key:

```js
const client = forTenant(await secrets.tenantKey(user.organisationId));

const workflows = await client.listWorkflows();
// [{ id, name, active, latestRevision, updatedAt, tags }]

const created = await client.createWorkflow({
  schemaVersion: 1,
  name: 'Welcome flow',
  nodes: [],
  connections: [],
  settings: {}
});
```

`listWorkflows` returns [one page](/reference/api/pagination/). For a template, create the
workflow from a document of your own, or give an n8n document to `importWorkflow`.

To sort workflows into folders, [label them](/guides/embedding/#put-your-own-labels-on-a-workflow).
The browser can then list one folder itself, with a [workspace
session](/guides/embed-sessions/#workspace-sessions).

## 5. Open the editor

When a user opens a workflow, check that they may, and mint a session for it:

```js
const session = await client.createEmbedSession({
  workflowId,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin: 'https://app.example.com', // a constant in your code, never a request header
  branding: { name: 'Acme Flows', accent: '#0ea5e9' },
  actor: { id: user.id, displayName: user.name }
});
```

<!-- snippet: e2e embed-session -->
```sh
curl -X POST "$BASE/api/v1/embed-sessions" -H "Authorization: Bearer $TENANT_KEY" \
  -H 'content-type: application/json' \
  -d '{"workflowId":"wf_…","scopes":["workflow:read","workflow:write","workflow:run"],"origin":"https://app.example.com","actor":{"id":"user_17","displayName":"Ada"}}'
```

Then [mount the editor](/guides/embedding/#mount-the-editor) with it.

- **Credentials and data tables.** The user can pick only those that the workflow used when
  you minted, and those you name in [`allow`](/guides/embed-sessions/#confinement).
- **Trying things out.** If your product has a node pack that sends messages or moves money,
  add `testRuns: true`. Your API then sees `X-KilasFlow-Execution-Test: true` on [every run
  from the editor](/guides/test-runs/). Built-in nodes still do their real work.

## 6. Let customers go live

Saving never changes the version that is live. There are two ways to change it:

- **A button of your own.** It calls your backend, which can check the customer's plan first,
  and then puts one revision live:

  ```js
  await client.publishWorkflowVersion(workflowId, versionId, 'customer requested');
  ```

  This also switches the workflow on. `activateWorkflow(workflowId)` does the same with the
  latest saved revision, and `deactivateWorkflow(workflowId)` switches it off.
- **The editor's own switch.** Add `workflow:publish` and `workflow:activate` to the
  session. The editor sends your page `workflow-published` when
  the user publishes, but nothing for the on/off switch.

To show in your list that a live workflow has newer edits, read it with `getWorkflow` and
compare `activeVersion.id` with `latestVersion.id`. A workflow with a node that this tenant
may not use is refused with `node.not_available`.

## 7. Store credentials

Create the credentials that a workflow needs from your backend, so that the secret never
reaches the browser. KilasFlow encrypts them and never returns them:

<!-- snippet: e2e credential -->
```sh
curl -X POST "$BASE/api/v1/credentials" -H "Authorization: Bearer $TENANT_KEY" \
  -H 'content-type: application/json' \
  -d '{"name":"CRM token","type":"httpBearerAuth","fields":{"token":"…"},"allowedDomains":["api.crm.example.com"]}'
# 201 {"id":"cred_…","name":"CRM token","type":"httpBearerAuth","fields":{"token":"••••••••"},"allowedDomains":["api.crm.example.com"],…}
```

```ts
const credential = await client.createCredential({
  name: 'CRM token',
  type: 'httpBearerAuth',
  fields: { token },
  allowedDomains: ['api.crm.example.com']
});
```

Always set `allowedDomains`. It says where the secret may be sent, and without it an
embedded editor cannot use the credential in a node that sends requests. [Credential
types](/reference/credential-types/) lists the types and their fields.

## 8. Send your events

When something happens in your product, publish one event. Every active workflow of that
customer that listens for it starts:

```ts
const outcome = await client.publishEvent(
  { eventId: message.id, type: 'message.received', payload: message },
  { idempotencyKey: `message:${message.id}` }
);
// outcome.matched: [{ workflowId, executionId }]
// outcome.filtered: [{ workflowId, reason }]
```

Workflows listen with the **Host Event** trigger. [Start a
workflow](/guides/trigger-workflows/) has this and the other ways.

## 9. Make retries safe

If a request times out, your backend sends it again. This keeps it from happening twice:

| Call | What to send |
| --- | --- |
| Create a tenant | Nothing. `409` means that it exists. |
| Create a key | Nothing protects this one. Revoke the extra key. |
| Publish an event | `Idempotency-Key` and your own `eventId`. |
| Run a workflow, add or upsert a row | `Idempotency-Key`. |
| Call a webhook | The header that its `deliveryIdHeader` names. |
| Delete a tenant | Nothing. Send it again. |

Make one key for each operation and store it before the first try. See [Idempotent
requests](/guides/idempotency/).

## 10. Delete a tenant

:::danger[This cannot be undone]
It deletes the customer's workflows, runs, credentials, keys, data tables, files and usage.
Read [the usage](#11-watch-it-in-production) for your last bill first, and make a backup if
you may need the data.
:::

<!-- snippet: e2e delete-tenant -->
```sh
curl -X DELETE "$BASE/api/v1/tenants/acme" -H "$OP"
# 200 {"tenantId":"acme","tenantRemoved":true,"removed":{"api_keys":3,"credentials":1,…},"datastoreTables":0,"binaries":{…}}
```

Send it again to check. `tenantRemoved: false` with every count at zero means that nothing is
left. If a count is above zero, send it once more. Then delete the key from your own store.
[Deleting a tenant](/operate/tenant-deletion/) says what stays.

## 11. Watch it in production

| You want to know | Where to look |
| --- | --- |
| What happened in one run | `GET /api/v1/executions/{id}`, or [follow it live](/guides/get-notified/). |
| Which runs of a customer failed | `GET /api/v1/executions?status=failed` with that tenant's key, or [an event to your backend](/operate/notifications/). |
| What to bill | `client.getUsage()`, or `operator.getTenantUsage('acme')`: runs, run time, node runs, model calls and tokens for each day, this month by default. |
| What is left of a plan's runs | `monthlyLimit` in the same answer, for a tenant with [`maxExecutionsPerMonth`](/operate/tenants/#runs-per-month). |
| Any failure on the server | The log line `execution finished` at level `WARN`. |
| Load | The [metrics](/operate/metrics/): queue, busy workers and results. |
| Whether the server is up | `GET /api/v1/health` and `GET /api/v1/ready`. |

A customer who sends too much gets `429` with `Retry-After`, and one with no runs left for
the month gets it without. By default a tenant has 120
runs, 600 webhook calls and 600 events a minute, and you can [change
that](/operate/tenants/#tenant-settings) for one tenant.

## 12. Go-live checklist

- [ ] Everything in the [operator checklist](/guides/embedding/#operator-checklist) is set,
  with the origins of staging and production.
- [ ] KilasFlow has an address of its own, such as `flows.example.com`. It cannot run under a
  path of your site.
- [ ] The database is PostgreSQL, and allows [enough
  connections](/operate/deploy-for-saas/#roles-and-sizing).
- [ ] `KILASFLOW_ENCRYPTION_KEY` has a copy somewhere safe. Without it the stored credentials
  are lost.
- [ ] Every webhook asks for a credential. `webhook.require_auth` makes sure of it.
- [ ] Workflows can reach your own services. Private addresses are refused until you list them
  in [`outbound.allowed_private_endpoints`](/operate/configuration-reference/#outboundallowed_private_endpoints).
- [ ] The server and the SDK have the [same
  version](/operate/deploy-for-saas/#backups-and-upgrades).
- [ ] You have restored a [backup](/operate/upgrades/) once.
- [ ] You will hear about failed runs.
- [ ] You have read [Security](/operate/security/).

## Recipe: a workflow as a synchronous tool for your AI agent

Your own AI agent can call a workflow, wait for its answer and go on. If customers build
the tools themselves, use the [Tool Trigger](/guides/agent-tools/). This recipe is for a tool
that you build, called over plain HTTP.

The workflow has a Webhook node, the work, and a Respond to Webhook node. Here are the
first and the last:

<!-- snippet: e2e tool-webhook -->
```json
{
  "id": "hook",
  "name": "Tool call",
  "type": "kilasflow.webhook",
  "typeVersion": 1,
  "position": { "x": 0, "y": 0 },
  "parameters": {
    "path": "order-lookup",
    "httpMethod": "POST",
    "authentication": "headerAuth",
    "responseMode": "responseNode",
    "deliveryIdHeader": "X-Tool-Call-Id"
  },
  "credentials": { "httpHeaderAuth": "cred_…" }
}
```

<!-- snippet: e2e tool-respond -->
```json
{
  "id": "answer",
  "name": "Answer",
  "type": "kilasflow.respondToWebhook",
  "typeVersion": 1,
  "position": { "x": 240, "y": 0 },
  "parameters": {
    "respondWith": "json",
    "responseCode": 200,
    "responseBodyJSON": {
      "mode": "expression",
      "value": "{{ { orderId: $json.body.orderId, status: 'shipped' } }}"
    }
  }
}
```

`cred_…` is a [header credential](/guides/embedding/#create-a-workflow-with-a-protected-webhook)
with the name `X-Reference-Key`. Activate the workflow and read its address from
`GET /api/v1/workflows/{id}/webhooks`. Then your backend calls it:

```js
const response = await fetch(`${KILASFLOW_URL}${toolRoute}`, {
  method: 'POST',
  headers: {
    'Content-Type': 'application/json',
    'X-Reference-Key': toolSecret,   // the header credential
    'X-Tool-Call-Id': toolCallId     // the agent framework's own call id
  },
  body: JSON.stringify(toolArguments)
});
```

`{"orderId":"A-1001"}` gets `200 {"orderId":"A-1001","status":"shipped"}`. The other answers:

| Answer | What happened | What to do |
| --- | --- | --- |
| `200 {"duplicate":true,…}` | You sent this call id in the last five minutes. | Use the answer you stored. This one does not have it. |
| `401` | The header is wrong. | Correct the secret. |
| `404` | The workflow is off or deleted, or the address is wrong. | Check it. |
| `429` | The customer sent too much or, without `Retry-After`, has no runs left for the month. | Wait for `Retry-After` and try again. Without it, tell the model that the tool is not available. |
| `500 {"message":"Error in workflow"}` | The run failed. | Tell the model that the tool failed. |
| `503` with `Retry-After` | The server is stopping and ran nothing. | Wait and try again. |
| `503` without it | The server stopped during the run. | Look at the run before you try again. |
| `504` | No answer in time. **The run goes on.** | Tell the model that it timed out. |

- **Time.** A caller waits 30 seconds at most. The operator changes that for the whole server
  with `KILASFLOW_WEBHOOK_RESPONSE_TIMEOUT`. For longer work, [answer at once with the run's
  id](/guides/trigger-workflows/#what-the-caller-gets-back).
- **Retries.** A tool that only reads needs no `deliveryIdHeader`. For one that changes
  something, set it and store the first answer under the call id.
- **Wrong input.** Check it in the workflow with an IF node, and answer `422` from a second
  Respond to Webhook node.

### Reading a declared contract

A workflow that starts with **When Executed by Another Workflow** can declare its fields.
`GET /api/v1/workflows/{id}/contract` returns them as JSON Schema, for the live revision or
the latest draft:

<!-- snippet: e2e contract -->
```json
{
  "workflowId": "wf_…", "name": "Look up a contact", "active": true,
  "versionId": "wfv_…", "source": "active",
  "entry": { "nodeId": "entry", "nodeName": "When Executed by Another Workflow",
             "nodeType": "kilasflow.executeWorkflowTrigger" },
  "input":  { "declared": true, "schema": { "type": "object", "additionalProperties": true,
              "properties": { "email": { "type": "string" }, "limit": { "type": "number" } } } },
  "output": { "declared": false, "schema": { "type": "object" } }
}
```

To declare the output, put a JSON Schema in the document's `settings.outputSchema`.
