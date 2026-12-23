---
title: Embed
description: "Mint an embed session: one workflow, one datastore or one workspace folder, a scope list, one origin. Generated from the live OpenAPI document."
sidebar:
  order: 17
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

Mint an embed session: one workflow, one datastore or one workspace folder, a scope list, one origin.

## Create an embed session (`create-embed-session`)

`POST /api/v1/embed-sessions`

Mints a short-lived token for one host origin, scoped to one workflow, one datastore, or one workspace folder (a host metadata key=value whose workflows it may list, read, create and duplicate). The host passes it to the iframe over postMessage, or uses it from its page.

Request body: `application/json` — `EmbedSessionBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `actor` | no | `Actor` | The host user this session acts for. Signed into the token and recorded as an embed actor on the revisions, publish events, and manual runs the session causes. Host-asserted: KilasFlow does not verify it. Omit it for an unnamed session. |
| `actor.displayName` | no | `string` | The name KilasFlow shows for this user: at most 64 letters, digits, spaces, and simple punctuation, without leading or trailing spaces. |
| `actor.id` | yes | `string` | The host's own stable identifier for its user: 1 to 128 letters, digits, and . _ - : @ \| + / =. Returned by the API to anyone who can read the workflow's history, so use an opaque identifier rather than an email address. Host-asserted, never verified. |
| `allow` | no | `EmbedAllow` | What the session's document may reference beyond what the workflow's published revision already uses. Workflow and workspace sessions only; a workspace session's creates are held to it. Each id is checked against this tenant at mint (an unknown or foreign id answers 404); "tenant" opens the whole kind and needs a tenant-wide key. Omit it to confine the session to the published revision alone. |
| `allow.credentials` | no |  | Credential ids the document may attach, or "tenant" for every credential in the tenant. The embedded credential picker lists exactly these plus the ones the published revision uses. |
| `allow.datastores` | no |  | Data table ids the document may address (by id, or by the table's name), or "tenant" for every data table in the tenant. No session may create, rename, list, clear or drop a table whatever this says. |
| `allow.nodeTypes` | no | `array or null` | The only node types the document may contain: exact types ("kilasflow.httpRequest") or a prefix ending in "*" ("kilasflow.*"). Omit it for the whole catalogue. The node picker lists only these, and a save, publish or run of a document with any other type answers 403. The types the published revision already uses are added, so the owner's document always saves back; a sticky note is always allowed. |
| `allow.workflows` | no |  | Workflow ids an Execute Sub-workflow or Workflow Tool node may call, or "tenant" for every workflow in the tenant. A called workflow runs with what its own document uses. |
| `branding` | no | `Branding` | Validated white-label values; never markup |
| `branding.accent` | no | `string` | — |
| `branding.fontFamily` | no | `string` | default (the product font), system (the viewer's system UI font), or serif. Fonts are never loaded from elsewhere. |
| `branding.hideRun` | no | `boolean` | — |
| `branding.hideSave` | no | `boolean` | — |
| `branding.logoUrl` | no | `string` | — |
| `branding.name` | no | `string` | — |
| `branding.radius` | no | `integer` | Corner radius of cards, nodes, menus and dialogs, in pixels from 0 to 16; controls and chips scale from it. Omit for the default (10). |
| `branding.theme` | no | `string` | light, dark, or system to follow the viewer's colour-scheme preference. Empty keeps the default, dark. |
| `datastoreId` | no | `string` | Datastore this session may touch; exactly one of workflowId, datastoreId and workspace |
| `origin` | yes | `string` | Exact origin of the page that will frame the editor |
| `scopes` | yes | `array or null` | workflow:read, workflow:write, workflow:run, workflow:publish, workflow:activate, datastore:read, datastore:write. workflow:publish pins a revision as the version production traffic runs and workflow:activate turns the workflow on and off; neither is implied by write. |
| `testRuns` | no | `boolean` | Make every run this session queues, retries included, a test run: node pack requests carry X-KilasFlow-Execution-Test: true and the editor shows test mode on, with no way to turn it off. Workflow sessions only. Runs that triggers start are not affected. |
| `ttlSeconds` | no | `integer` | Session lifetime; capped by the server |
| `workflowId` | no | `string` | Workflow this session may open; exactly one of workflowId, datastoreId and workspace |
| `workspace` | no | `EmbedWorkspace` | Host metadata folder this session may list, read, create and duplicate workflows in; exactly one of workflowId, datastoreId and workspace. A workspace session carries workflow:read and workflow:write only, sees no host metadata, and cannot save, run, publish or activate a workflow: mint a workflow session for that. |
| `workspace.key` | yes | `string` | Host metadata key the folder is filed under, with the same rules as a metadata key: 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -. |
| `workspace.value` | yes | `string` | The value a workflow carries under the key to be in the folder, compared exactly. 1 to 512 bytes. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `EmbedSessionResource` |
| `default` | Error | `application/problem+json` |

Fields of the `EmbedSessionResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `branding` | no | `Branding` | — |
| `branding.accent` | no | `string` | — |
| `branding.fontFamily` | no | `string` | default (the product font), system (the viewer's system UI font), or serif. Fonts are never loaded from elsewhere. |
| `branding.hideRun` | no | `boolean` | — |
| `branding.hideSave` | no | `boolean` | — |
| `branding.logoUrl` | no | `string` | — |
| `branding.name` | no | `string` | — |
| `branding.radius` | no | `integer` | Corner radius of cards, nodes, menus and dialogs, in pixels from 0 to 16; controls and chips scale from it. Omit for the default (10). |
| `branding.theme` | no | `string` | light, dark, or system to follow the viewer's colour-scheme preference. Empty keeps the default, dark. |
| `datastoreId` | no | `string` | — |
| `embedUrl` | yes | `string` | — |
| `expiresAt` | yes | `string` | — |
| `origin` | yes | `string` | — |
| `scopes` | yes | `array or null` | — |
| `testRuns` | no | `boolean` | — |
| `token` | yes | `string` | — |
| `workspace` | no | `EmbedWorkspace` | — |
| `workspace.key` | yes | `string` | Host metadata key the folder is filed under, with the same rules as a metadata key: 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -. |
| `workspace.value` | yes | `string` | The value a workflow carries under the key to be in the folder, compared exactly. 1 to 512 bytes. |

Request (minimal — required fields only):

```json
{
  "origin": "string",
  "scopes": [
    "string"
  ]
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "branding": {
    "accent": "string",
    "fontFamily": "default",
    "hideRun": false,
    "hideSave": false,
    "logoUrl": "https://flows.example",
    "name": "string",
    "radius": 0,
    "theme": "light"
  },
  "datastoreId": "string",
  "embedUrl": "https://flows.example",
  "expiresAt": "2026-01-02T15:04:05Z",
  "origin": "string",
  "scopes": [
    "string"
  ],
  "testRuns": false,
  "token": "string",
  "workspace": {
    "key": "string",
    "value": "string"
  }
}
```

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/embed-sessions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"origin":"string","scopes":["string"]}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const session = await client.createEmbedSession({
  workflowId,
  scopes: ["workflow:read", "workflow:write"],
  origin: "https://app.example.com",
});
```

```go title="Go"
payload, _ := json.Marshal(map[string]any{"workflowId": workflowId, "scopes": []string{"workflow:read", "workflow:write"}, "origin": "https://app.example.com"})
resp, err := http.Post(baseURL+"/api/v1/embed-sessions", "application/json", bytes.NewReader(payload))
```

:::

Embed: Deny — `403` “This embed session cannot use this endpoint.”
