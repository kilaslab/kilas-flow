---
title: Nodes as a JSON pack
description: Describe your API’s operations in a JSON file and KilasFlow turns them into nodes. Nothing to compile.
---

You can turn your API into workflow nodes with one JSON file. It lists what your API can
do and what each request looks like, and the server sends the requests when a workflow
runs.

A JSON pack can't compute something between two requests, or sign a request in a way of
its own. For that, write a [module](/guides/wasm-module-pack/). [Choose a way to add
nodes](/guides/build-nodes-for-your-api/) compares all the ways.

You need `nodepackgen`. Build it from the repository with `go build ./cmd/nodepackgen`, or
run the one in the Docker image, `/app/nodepackgen`.

## Step 1: Make a pack

```sh
$ nodepackgen scaffold -dir ./packs/acme \
    -type pack.acme -display-name Acme \
    -credential-type httpHeaderAuth \
    -base-url https://api.acme.example
nodepackgen: scaffolded ./packs/acme/pack.json
$ ls ./packs/acme
pack.json  pack.sha256
```

Always give a credential type and the address of your API. The [generic
types](/guides/build-nodes-for-your-api/#credentials-for-your-api) cover most APIs. The
default, `exampleApi`, does not exist, so no workflow could use the node.

This is `pack.json`:

```json
{
  "type": "pack.acme",
  "version": 1,
  "displayName": "Acme",
  "description": "An example hand-written pack. Rename the resource and operation to match the API it calls.",
  "category": "Messaging",
  "icon": "builtin:send",
  "subtitle": "{{ $parameter.operation }}: {{ $parameter.resource }}",
  "credentialType": "httpHeaderAuth",
  "requestDefaults": {
    "baseURL": "https://api.acme.example"
  },
  "parameters": [
    {
      "key": "chatId",
      "label": "Chat ID",
      "description": "Where to send it. Sent as written.",
      "kind": "string",
      "required": true,
      "resources": ["message"],
      "operations": ["sendMessage"]
    },
    {
      "key": "text",
      "label": "Text",
      "description": "The message text.",
      "kind": "string",
      "resources": ["message"],
      "operations": ["sendMessage"]
    }
  ],
  "resources": [
    {
      "name": "message",
      "operations": [
        {
          "name": "sendMessage",
          "description": "Send a message.",
          "method": "POST",
          "url": "/sendMessage",
          "sends": [
            {"from": "chatId", "type": "body", "property": "chatId"},
            {"from": "text", "type": "body", "property": "text"}
          ]
        }
      ]
    }
  ],
  "generator": {
    "tool": "nodepackgen",
    "source": "scaffold"
  }
}
```

- **Resources and operations** become two pickers in the node, one after the other. A
  picker with a single choice, like both of this example's, isn't shown.
- **A parameter** is a field of the node. `resources` and `operations` say when it is
  shown.
- **`sends`** puts each parameter into the request.

## Step 2: Check it

```sh
$ nodepackgen validate ./packs/acme
nodepackgen: packs are valid
```

This lists every problem at once, with the same rules as the server. A `warning` does not
fail it: a credential type that this pack does not declare may come from another pack. Run
it after each edit. On the server's own machine, `kilasflow pack validate` [checks a pack
too](/reference/cli/#kilasflow-pack-validate).

## Step 3: Add an operation

Add a second operation beside `sendMessage`:

```json
{
  "name": "getStatus",
  "description": "Check whether the message was delivered.",
  "method": "GET",
  "url": "/status",
  "sends": [
    {"from": "chatId", "type": "query", "property": "chatId"}
  ]
}
```

It uses `chatId` too, so add it to that parameter's list:
`"operations": ["sendMessage", "getStatus"]`. Each parameter exists once, however many
operations use it.

A new parameter with a list of choices, for `sendMessage` only:

```json
{
  "key": "priority",
  "label": "Priority",
  "description": "Delivery priority.",
  "kind": "options",
  "default": "normal",
  "options": [
    {"value": "low", "label": "Low"},
    {"value": "normal", "label": "Normal"},
    {"value": "high", "label": "High"}
  ],
  "resources": ["message"],
  "operations": ["sendMessage"]
}
```

Send it with one more entry in the `sends` of `sendMessage`:
`{"from": "priority", "type": "body", "property": "priority"}`.

`sends` can also fill a `{name}` in the `url` (`path`) or upload a file (`binary`). The
[reference](/reference/node-packs/#sends) lists every field.

## Step 4: Set the credential

The pack names a credential type, and never holds a secret. The person who uses the node
picks a credential of that type, and the server signs each request with it.

A template can read `{{ $credentials.<field> }}`, but only a field that is not secret. The
generic types have no address field, so write your API's address into
`requestDefaults.baseURL`. If each customer has an address of their own, [declare your own
type](/guides/build-nodes-for-your-api/#declaring-your-own-credential-type) with one.

To send a header with every request, add it to the defaults:

```json
"requestDefaults": {
  "baseURL": "https://api.acme.example",
  "headers": {"X-Client": "kilasflow-pack"}
}
```

Now [install the pack](/guides/build-nodes-for-your-api/#publishing-and-installation).

## Step 5: Triggers

A trigger starts a workflow when your service calls it. It goes into a pack of its own:

```json
{
  "type": "pack.acmeTrigger",
  "version": 1,
  "displayName": "Acme Trigger",
  "description": "Starts a workflow when Acme delivers an event.",
  "category": "Triggers",
  "icon": "builtin:zap",
  "subtitle": "{{ $parameter.event }}",
  "credentialType": "httpHeaderAuth",
  "requestDefaults": {},
  "trigger": {
    "events": ["message.created", "message.updated"],
    "catchAll": "other",
    "eventPath": "event",
    "shape": "bodyAsItem",
    "webhook": {"name": "default", "pathParameter": "path", "method": "POST"},
    "hmac": {
      "header": "X-Acme-Signature",
      "algorithm": "sha512",
      "secretParameter": "hmacSecret"
    },
    "lifecycle": {
      "id": "acme.webhook",
      "enabledParameter": "autoRegister",
      "set": {
        "method": "PUT",
        "url": "https://api.acme.example/api/webhooks",
        "headers": {"Content-Type": "application/json"},
        "body": "{\"url\":\"{{ .PublicURL }}\"}",
        "credentialType": "httpHeaderAuth"
      }
    },
    "notice": "Acme is not configured to deliver here yet. Add {{ url }} to the Acme dashboard, or turn on auto-register and activate again."
  },
  "parameters": [
    {
      "key": "path",
      "label": "Path",
      "description": "A label for this endpoint.",
      "kind": "string",
      "required": true
    },
    {
      "key": "event",
      "label": "Event",
      "description": "The event to listen for.",
      "kind": "options",
      "options": [
        {"label": "Message created", "value": "message.created"},
        {"label": "Message updated", "value": "message.updated"}
      ]
    },
    {
      "key": "hmacSecret",
      "label": "Webhook HMAC secret",
      "description": "When set, every delivery must carry a matching X-Acme-Signature header (SHA-512 over the raw body) or it is refused before an execution exists.",
      "kind": "string",
      "typeOptions": {"password": true}
    },
    {
      "key": "autoRegister",
      "label": "Register this URL with Acme",
      "description": "PUT this workflow's URL into Acme on activation.",
      "kind": "boolean",
      "default": false
    }
  ],
  "generator": {
    "tool": "nodepackgen",
    "source": "scaffold"
  }
}
```

- **`events`** are the trigger's outputs, in this order. Anything else leaves through
  `catchAll`. Never rename an event, because workflows are connected to it by name.
- **`hmac`** checks the signature of each request before a run starts. Without a secret,
  nothing is checked. A secret in a parameter is stored in the workflow. To keep it in a
  credential, use [`secretCredential`](/reference/node-packs/#hmac).
- **`lifecycle`** registers the address in your service when the workflow is activated. It
  can also [check and remove it, and keep what your service
  answers](/reference/node-packs/#lifecycle).
- **`notice`** is shown when the author has to paste the address by hand.

Add a parameter with the key `deliveryIdHeader`, so that a [repeated
request](/guides/app-events/#retries-and-the-delivery-id-header) does not start a second
run. The author sets it to the header your service sends its own id in.

The server adds **Only run when** to every trigger, so you can't name a parameter
`triggerFilter`.

[Events from your app](/guides/app-events/) shows how to sign and send a request.

### A trigger for your own product

If your backend holds the customer's KilasFlow key, it can [publish
events](/guides/trigger-workflows/#publish-a-host-event), and no webhook is needed. Give
your users a trigger with your product's name and your list of events. Leave out `webhook`
and declare `hostEvents` alone:

```json
"trigger": {
  "hostEvents": {
    "label": "Events",
    "description": "What this workflow starts for.",
    "catalogue": [
      {
        "type": "message.received",
        "title": "Message received",
        "sample": {"type": "message.received", "payload": {"contactId": "c_812", "text": "Hi"}}
      },
      {"type": "contact.tagged", "title": "Contact tagged"}
    ]
  }
}
```

The author picks events by their `title`. The workflow starts for those, and gets the
event as `{type, payload, occurredAt, eventId}`. A trigger can also take [webhooks and
published events](/reference/node-packs/#hostevents).

## Loading options from the customer's service

A picker can show the customer's own channels, tags or team members. Give the parameter
`loadOptions`, and the server asks your API when somebody opens the picker:

```json
{
  "key": "channel",
  "label": "Channel",
  "kind": "options",
  "required": true,
  "loadOptions": {
    "source": "http",
    "method": "GET",
    "endpoint": "https://api.acme.example/api/channels",
    "credentialType": "httpHeaderAuth",
    "itemsPath": "data",
    "labelTemplate": "{{ name }} ({{ provider }})",
    "valueField": "id",
    "dependsOn": []
  }
}
```

| Key | Meaning |
| --- | --- |
| `endpoint` | A full address. It can use the parameters in `dependsOn` as `{{ key }}`. |
| `baseUrlCredentialField` | The credential field that has the address, not a secret one. `endpoint` is then a path such as `/api/channels`. |
| `baseUrlParameter` | The same, for a parameter of the node. |
| `credentialType` | The pack's own type. Leave it out for a public list. |
| `credentialOptional` | `true` loads the list unsigned if the node has no credential. |
| `itemsPath` | Where the list is in the answer, such as `data.items`. Empty if the answer is the list. |
| `valueField`, `labelTemplate` | What to store and what to show for each entry. |
| `dependsOn` | Parameters that load the list again when they change. |

This works on `options` and `multiOptions`. To let the author pick from a list or type an
id, use a `resourceLocator` with two modes:

```json
{
  "key": "agent",
  "label": "Agent",
  "kind": "resourceLocator",
  "required": true,
  "modes": [
    {"name": "id", "label": "By ID", "kind": "string", "pattern": "^a_[0-9]+$", "patternHint": "an agent id, a_<digits>"},
    {"name": "list", "label": "From list", "kind": "options", "placeholder": "Search agents…",
     "loadOptions": {"source": "http", "method": "GET", "endpoint": "https://api.acme.example/api/agents", "credentialType": "httpHeaderAuth", "itemsPath": "data", "valueField": "id", "labelTemplate": "{{ name }}"}}
  ]
}
```

If the list can't load, the picker shows why.

## Labels in your users' language

A resource and an operation can have a `label`. The picker shows the label, and the
workflow stores the `name`. Change a label whenever you like, but never a name:

```json
{"name": "sendMessage", "label": "Kirim pesan", "method": "POST", "url": "/sendMessage"}
```

## A parameter that is a table

For a list that the author fills in, such as the questions of a form, use a
`fixedCollection`:

```json
{
  "key": "form",
  "label": "Questions",
  "kind": "fixedCollection",
  "typeOptions": {"multipleValues": true},
  "groups": [
    {
      "key": "questions",
      "label": "Question",
      "fields": [
        {"key": "text", "label": "Text", "kind": "string", "required": true},
        {"key": "type", "label": "Type", "kind": "options", "default": "text",
         "options": [{"value": "text", "label": "Text"}, {"value": "choice", "label": "Choice"}]},
        {"key": "choices", "label": "Choices", "kind": "string",
         "visibleWhen": [{"key": "type", "equals": "choice"}]}
      ]
    }
  ],
  "resources": ["form"],
  "operations": ["create"]
}
```

A field can have `loadOptions` like a parameter, for a list such as your customer's
products. `visibleWhen` shows a field only for some rows. The value is
`{"questions": [{"text": "…", "type": "text"}]}`. If your API wants another shape, change it
in `sends`:

```json
{"from": "form", "type": "body", "property": "questions", "value": "{{ $value.questions.map(q => q.text) }}"}
```

## Read a list, page by page

An answer that is a list becomes one item for each element. Most APIs wrap their list, so
take it out with `rootProperty`. Add `pagination` if it comes in pages:

```json
{
  "name": "list",
  "method": "GET",
  "url": "/contacts",
  "output": {
    "postReceive": [
      {"type": "rootProperty", "properties": {"property": "data"}},
      {"type": "setKeyValue", "properties": {"id": "{{ $json.id }}", "name": "{{ $json.full_name }}"}}
    ],
    "maxResults": 500
  },
  "pagination": {
    "type": "offset",
    "properties": {"limitParameter": "limit", "offsetParameter": "offset", "pageSize": 100, "type": "query"}
  }
}
```

This takes the list out of `data` and keeps two fields of each element. It asks for
`limit=100` with `offset=0`, `100`, `200` and so on. It stops at the first page with fewer
than `pageSize` items, or at `maxResults`. There is no other kind of paging. The
[reference](/reference/node-packs/#output-and-pagination) has every step.

## Safe retries

An author can let a node retry when it fails, and the first request may have done its work
already. If your API takes idempotency keys, name the header:

```json
"requestDefaults": {
  "baseURL": "https://api.acme.example",
  "idempotencyHeader": "Idempotency-Key"
}
```

Every request except `GET` and `HEAD` then has a key, the same one on each attempt. A call
by an AI agent has none, because an agent may want to do the same thing twice.

## Error messages

When your API answers with an error, the node fails with your message at the end:

```text
node "Send": POST /sendMessage returned 422 (resource message, operation sendMessage): This contact has no phone number
```

The text comes from `description`, `error_description`, `message`, `detail` or `error` in
the JSON body, or in an object under `error`. The first one found is used. The run
history shows only that text, and the rest under Technical detail.

## An operation that waits for the answer

Sometimes the answer comes minutes later, because a person has to give it or a long job
has to finish. Give the operation a `wait`:

```json
{
  "name": "ask",
  "label": "Ask and wait",
  "method": "POST",
  "url": "/questions",
  "sends": [{"from": "question", "type": "body", "property": "question"}],
  "wait": {"resumeUrl": "resume_url", "seconds": "{{ $parameter.minutes * 60 }}"}
}
```

1. The request goes out with an address in the field that `resumeUrl` names. Dots nest,
   as in `callback.url`.
2. Your service answers with a `2xx` status, and the run sleeps. Any other status fails
   the node.
3. When the answer is there, your service posts a JSON object to that address. The object
   becomes the node's output: `{"answer": "yes"}` is `{{ $json.answer }}` in the next node.

The address needs no key and works once. It answers:

| Status | Meaning |
| --- | --- |
| `200` | The run goes on. |
| `400` | The body is not a JSON object. The run still waits. |
| `404` | Unknown address, or the run is not asleep yet. Try again shortly. |
| `409` | It was already answered, or the run was cancelled. |
| `410` | The time is over. |

`seconds` is the longest wait: one day by default, seven at most. After that the run
fails, so if your service has a limit of its own, send that outcome a little earlier.

Some limits:

- The server needs `server.public_url`.
- The node takes one item. For several, put it in a **Loop Over Items**.
- It can't run as a tool of an AI agent, or in a workflow that another one calls.
- A retry sends the same address and the same idempotency key again. If you still have the
  first request, answer the retry with it, so that nobody is asked twice.

## Test and share it

Your API can [tell a test run from a real one](/guides/test-runs/) by a header.

You may write a pack for a service that has an n8n node. Use the same names and fields,
but don't copy that node's code. `packs/telegram/pack.json` in the repository is a good
example to read. Don't copy its `sendAndWait` operation, which only a pack inside the
server can have.
