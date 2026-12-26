---
title: Nodes from an OpenAPI document
description: Generate nodes from the OpenAPI document you already have, and see what could not be generated.
---

If your product has an OpenAPI 3 document, `nodepackgen` can make a [node
pack](/guides/node-authoring/) from it. You add a small manifest with what the document
can't say, such as the node's name and its credential type.

## Generate a pack

Build the tool from the repository with `go build ./cmd/nodepackgen`, or run the one in the
Docker image, `/app/nodepackgen`.

Save this document as `spec.json`:

```json
{
  "openapi": "3.1.0",
  "info": { "title": "Acme Notes", "version": "1.0.0" },
  "servers": [{ "url": "https://api.acme.example" }],
  "security": [{ "apiKeyAuth": [] }],
  "components": {
    "securitySchemes": {
      "apiKeyAuth": { "type": "http", "scheme": "bearer" }
    }
  },
  "paths": {
    "/notes": {
      "get": {
        "operationId": "listNotes", "summary": "List notes", "tags": ["notes"],
        "responses": { "200": { "description": "The notes" } }
      },
      "post": {
        "operationId": "createNote", "summary": "Create a note", "tags": ["notes"],
        "requestBody": { "required": true, "content": { "application/json": { "schema": {
          "type": "object",
          "properties": { "title": { "type": "string" }, "body": { "type": "string" } },
          "required": ["title"]
        } } } },
        "responses": { "201": { "description": "Created" } }
      }
    },
    "/notes/{id}": {
      "get": {
        "operationId": "getNote", "summary": "Read one note", "tags": ["notes"],
        "parameters": [{ "name": "id", "in": "path", "required": true, "schema": { "type": "string" } }],
        "responses": { "200": { "description": "The note" } }
      },
      "delete": {
        "operationId": "deleteNote", "summary": "Delete one note", "deprecated": true, "tags": ["notes"],
        "parameters": [{ "name": "id", "in": "path", "required": true, "schema": { "type": "string" } }],
        "responses": { "204": { "description": "Deleted" } }
      }
    }
  }
}
```

And this as `manifest.json`:

```json
{
  "type": "pack.acmeNotes",
  "version": 1,
  "displayName": "Acme Notes",
  "category": "Productivity",
  "security": { "apiKeyAuth": "httpBearerAuth" },
  "skipDeprecated": true
}
```

Then run:

```sh
$ nodepackgen -spec spec.json -manifest manifest.json -out pack.json -report REPORT.md
nodepackgen: 3 operations in 1 resources, 1 skipped, 0 notes
```

`pack.json` now has a node **Acme Notes** with the resource `Notes` and three operations:
`List Notes`, `Create Note` and `Get Note`. Each path, query and first-level body property
is a field. `id` and `title` are required, and `body` is not.

## Read the report

**Read the report before you ship the pack.** It lists everything that is missing from the
pack or was changed:

```markdown
# Node pack generation report

- Source: `spec.json`
- SHA-256: `f53adfcd91d7feca319b610544ddbc8fea60217469ac9e57b7b7469845878522`
- API: Acme Notes 1.0.0
- Operations generated: 3

…

## Operations left out (1)

- DELETE /notes/{id}: deprecated

## Degraded or merged (0)

None.
```

**Operations left out** are not in the pack at all. An operation is left out if it:

- has no tag or no `operationId`
- is deprecated, and you set `skipDeprecated`
- takes a body that is not `application/json`, or that names no properties
- takes a body with `oneOf` or `anyOf`
- has a `{name}` in its address that no path parameter describes, or a reference that the
  document can't resolve

**Degraded or merged** operations are in the pack, but differ from the document:

- Two operations declare one parameter as two kinds, or with other options. It becomes
  text.
- The operation has a header or cookie parameter. The pack has the operation without it.
- Your manifest gave a parameter another default.
- A parameter is called `resource`, `operation` or `triggerFilter`, which a node keeps for
  itself. The field is then called `resourceValue` and so on. The request keeps your name.

## The generation manifest

| Field | Required | Meaning |
| --- | --- | --- |
| `type` | yes | The node type, such as `pack.acmeNotes`. It can't start with `kilasflow.`. |
| `version` | yes | A whole number, such as `1` or `202502`. |
| `displayName`, `category` | yes | The name and section in the node picker. |
| `security` | if the document has security schemes | Which [credential type](/guides/build-nodes-for-your-api/#credentials-for-your-api) stands for each scheme. A missing one stops the generator. With several, only the first by name is used, and the report says so. |
| `baseUrl` | if the document has no `servers`, or a relative one such as `/api` | Your API's address. It replaces the first server of the document. It can be a template such as `{{ $credentials.baseUrl }}`. |
| `skipDeprecated` | no | Leaves deprecated operations out. |
| `parameterDefaults` | no | Defaults by parameter key. A parameter with one is no longer required. |
| `trigger` | no | Also makes a [trigger](#generate-a-trigger). |
| `description`, `icon`, `iconColor`, `subtitle`, `documentationUrl` | no | As in the [pack format](/reference/node-packs/#manifest-fields). |

A resource is named after the operation's first tag. An operation is named after its
`operationId`, without the part before the first `_`. So `NotesController_listNotes` with
the tag `notes` becomes `List Notes` in `Notes`. Workflows store these names, so a renamed
`operationId` breaks them.

## Generate a trigger

If your API also sends events, add a `trigger` block to the manifest. It is the whole
manifest of a [trigger pack](/guides/node-authoring/#step-5-triggers), plus `eventsFrom`:

```json
"trigger": {
  "eventsFrom": { "schema": "NoteEvent", "property": "event" },
  "type": "pack.acmeNotesTrigger",
  "version": 1,
  "displayName": "Acme Notes Trigger",
  "category": "Triggers",
  "credentialType": "httpBearerAuth",
  "trigger": {
    "events": [],
    "catchAll": "other",
    "eventPath": "event",
    "shape": "bodyAsItem",
    "webhook": { "name": "default", "pathParameter": "path", "method": "POST" }
  },
  "parameters": [
    { "key": "path", "label": "Path", "description": "A label for this endpoint.", "kind": "string", "required": true }
  ]
}
```

`eventsFrom` names a schema of your document and the property whose `enum` lists the
events. They become the trigger's outputs, in that order.

Give the second file a name with `-trigger-out`. Without it, the generator stops:

```sh
nodepackgen -spec spec.json -manifest manifest.json -out pack.json \
  -trigger-out pack-trigger.json -report REPORT.md
```

A trigger is a pack of its own, so put that file into another directory, as `pack.json`.
`packs/waha/manifest-202502.json` in the repository is a complete example.

## Install it

```sh
$ mkdir -p packs/acme-notes && cp pack.json packs/acme-notes/
$ nodepackgen pack -dir packs/acme-notes
nodepackgen: wrote packs/acme-notes/pack.sha256
$ nodepackgen validate packs/acme-notes
nodepackgen: packs are valid
```

Then [install it](/guides/build-nodes-for-your-api/#publishing-and-installation) like any
other pack.

## When your API changes

Generate the pack again. Don't edit a generated pack by hand: change the manifest or the
document. The same input always gives the same bytes, so commit `pack.json` and the report,
and review the difference.
