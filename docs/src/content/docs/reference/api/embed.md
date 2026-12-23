---
title: Embed
description: "Create a session that opens the embedded editor on one workflow, one data table or one folder."
sidebar:
  order: 17
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Create an embed session

`POST /api/v1/embed-sessions` (`create-embed-session`)

Mints a short-lived token for one host origin, scoped to one workflow, one datastore, or one workspace folder (a host metadata key=value whose workflows it may list, read, create and duplicate). The host passes it to the iframe over postMessage, or uses it from its page.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/embed-sessions" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "workflowId": "WORKFLOW_ID",
  "scopes": [
    "workflow:read",
    "workflow:write"
  ],
  "origin": "https://app.example.com"
}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `actor` | object | The host user this session acts for. Signed into the token and recorded as an embed actor on the revisions, publish events, and manual runs the session causes. Host-asserted: KilasFlow does not verify it. Omit it for an unnamed session. |
| `actor.displayName` | string | The name KilasFlow shows for this user: at most 64 letters, digits, spaces, and simple punctuation, without leading or trailing spaces. |
| `actor.id` | string, required | The host's own stable identifier for its user: 1 to 128 letters, digits, and . _ - : @ \| + / =. Returned by the API to anyone who can read the workflow's history, so use an opaque identifier rather than an email address. Host-asserted, never verified. |
| `allow` | object | What the session's document may reference beyond what the workflow's published revision already uses. Workflow and workspace sessions only; a workspace session's creates are held to it. Each id is checked against this tenant at mint (an unknown or foreign id answers 404); "tenant" opens the whole kind and needs a tenant-wide key. Omit it to confine the session to the published revision alone. |
| `allow.credentials` | any | Credential ids the document may attach, or "tenant" for every credential in the tenant. The embedded credential picker lists exactly these plus the ones the published revision uses. |
| `allow.datastores` | any | Data table ids the document may address (by id, or by the table's name), or "tenant" for every data table in the tenant. No session may create, rename, list, clear or drop a table whatever this says. |
| `allow.nodeTypes` | array of string | The only node types the document may contain: exact types ("kilasflow.httpRequest") or a prefix ending in "\*" ("kilasflow.\*"). Omit it for the whole catalogue. The node picker lists only these, and a save, publish or run of a document with any other type answers 403. The types the published revision already uses are added, so the owner's document always saves back; a sticky note is always allowed. |
| `allow.workflows` | any | Workflow ids an Execute Sub-workflow or Workflow Tool node may call, or "tenant" for every workflow in the tenant. A called workflow runs with what its own document uses. |
| `branding` | object | Validated white-label values; never markup. |
| `branding.accent` | string |  |
| `branding.fontFamily` | string | default (the product font), system (the viewer's system UI font), or serif. Fonts are never loaded from elsewhere. One of `default`, `system` or `serif`. |
| `branding.hideRun` | boolean |  |
| `branding.hideSave` | boolean |  |
| `branding.logoUrl` | string |  |
| `branding.name` | string |  |
| `branding.radius` | integer | Corner radius of cards, nodes, menus and dialogs, in pixels from 0 to 16; controls and chips scale from it. Omit for the default (10). |
| `branding.theme` | string | light, dark, or system to follow the viewer's colour-scheme preference. Empty keeps the default, dark. One of `light`, `dark` or `system`. |
| `datastoreId` | string | Datastore this session may touch; exactly one of workflowId, datastoreId and workspace. |
| `origin` | string, required | Exact origin of the page that will frame the editor. |
| `scopes` | array of string, required | workflow:read, workflow:write, workflow:run, workflow:publish, workflow:activate, datastore:read, datastore:write. workflow:publish pins a revision as the version production traffic runs and workflow:activate turns the workflow on and off; neither is implied by write. |
| `testRuns` | boolean | Make every run this session queues, retries included, a test run: node pack requests carry X-KilasFlow-Execution-Test: true and the editor shows test mode on, with no way to turn it off. Workflow sessions only. Runs that triggers start are not affected. |
| `ttlSeconds` | integer | Session lifetime; capped by the server. |
| `workflowId` | string | Workflow this session may open; exactly one of workflowId, datastoreId and workspace. |
| `workspace` | object | Host metadata folder this session may list, read, create and duplicate workflows in; exactly one of workflowId, datastoreId and workspace. A workspace session carries workflow:read and workflow:write only, sees no host metadata, and cannot save, run, publish or activate a workflow: mint a workflow session for that. |
| `workspace.key` | string, required | Host metadata key the folder is filed under, with the same rules as a metadata key: 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -. |
| `workspace.value` | string, required | The value a workflow carries under the key to be in the folder, compared exactly. 1 to 512 bytes. |

**Answers** `201`:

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

Can be missing: `branding`, `datastoreId`, `testRuns`, `workspace`.

| Field | Description |
| --- | --- |
| `branding.fontFamily` | default (the product font), system (the viewer's system UI font), or serif. Fonts are never loaded from elsewhere. One of `default`, `system` or `serif`. |
| `branding.radius` | Corner radius of cards, nodes, menus and dialogs, in pixels from 0 to 16; controls and chips scale from it. Omit for the default (10). |
| `branding.theme` | light, dark, or system to follow the viewer's colour-scheme preference. Empty keeps the default, dark. One of `light`, `dark` or `system`. |
| `workspace.key` | Host metadata key the folder is filed under, with the same rules as a metadata key: 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -. |
| `workspace.value` | The value a workflow carries under the key to be in the folder, compared exactly. 1 to 512 bytes. |
