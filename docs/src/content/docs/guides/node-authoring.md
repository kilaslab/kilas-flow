---
title: Nodes as a JSON pack
description: Describe your API’s operations in a JSON file and KilasFlow turns them into nodes. Nothing to compile.
---

A node pack is a JSON file that turns your API into workflow nodes. You list
what your API can do and what each request looks like, and the server does the
rest when a workflow runs. There is no Go to write, no SDK to import and nothing
to compile.

You work in three steps: **scaffold** a pack, **validate** it, **pack** it. Two
tools do that:

- **`nodepackgen`** writes, checks and seals packs, and can generate one from an
  OpenAPI document. Build it from the repository with
  `go build ./cmd/nodepackgen`, or run it out of the container image, at
  `/app/nodepackgen`.
- **`kilasflow pack validate`** checks a pack directory or manifest file exactly
  the way the server will read it. Run it on the server's own host before a
  restart ([CLI reference](/reference/cli/#kilasflow-pack-validate)).

A good example to read is `packs/telegram/pack.json`, but don't copy it whole.
Its `sendAndWait` operation is marked `native`, which only a pack built into the
server may declare, and `kilasflow pack validate` refuses it. Leave out that
operation and its parameters (`message`, `responseType`, `approvalOptions`,
`options`, `chatApproval`). The `packs/waha/` packs are generated, so don't copy
their `generator` block into a pack you write by hand.

## What packs cannot do

Read this before designing anything. A pack covers an API that is regular:
resources, operations, request shapes derivable from parameters. It does not
cover an integration needing computation between calls, conditional pagination,
or a bespoke signing scheme. If that is your API, a declarative pack is the
wrong tool.

Concretely, the routing interpreter refuses two things **at registration**,
deliberately, rather than ignoring them:

- `preSend` hooks. They are JavaScript closures and have no data
  representation, so there is nothing a JSON pack could carry.
- Function-form `postReceive`. Same reason: a function is code, and a pack
  that could carry code could not keep the egress policy.

An author arriving from n8n who designs around `execute()`, `preSend` or a
function `postReceive` will discover the rejection as a refused pack. Design
with what the interpreter implements instead: `requestDefaults`,
`routing.request` (method, URL, headers, query, body), `routing.send` with
`body`/`query`/`path`/`binary` placements, and post-receive `rootProperty`,
`setKeyValue`, `limit` and `binaryData`. The supported post-receive actions
are exactly `rootProperty`, `setKeyValue`, `limit` and `binaryData`. Anything
else is refused with a diagnostic naming the operation.

## Step 1: scaffold

`nodepackgen scaffold` writes a minimal working pack directory: one resource,
one operation, one credential reference, shaped after the Telegram pack. Left
at its defaults it names a credential type called `exampleApi`, which is not
in the catalogue and which the scaffold does not declare. So
pass the two flags that make it real: the credential type your API
authenticates with and its base URL. [Build nodes for your
API](/guides/build-nodes-for-your-api/) covers choosing the type; the
generic ones (`httpHeaderAuth`, `httpBearerAuth`, `httpBasicAuth`,
`httpQueryAuth`, `httpCustomAuth`) cover most APIs.

```sh
$ nodepackgen scaffold -dir ./packs/acme \
    -type pack.acme -display-name Acme \
    -credential-type httpHeaderAuth \
    -base-url https://api.acme.example
nodepackgen: scaffolded ./packs/acme/pack.json
$ ls ./packs/acme
pack.json  pack.sha256
```

The directory holds the manifest `pack.json` plus the `pack.sha256` checksum
sidecar the loader verifies (more on that under
[Install](#install-where-the-pack-directory-is)). The scaffolded manifest, in
full:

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

Three things to notice. The `resource`/`operation` picker cascade is generated
automatically: an internal options loader narrows the operations to the
selected resource, so you never declare the cascade itself. Each parameter
says which resources and operations show it, with one parameter per key, because
the registry refuses duplicate keys. And the pack names a credential *type* by
string (`httpHeaderAuth` here); it never carries a credential.

## Step 2: validate

`nodepackgen validate` reports every problem in a file at once, each with the
file and JSON path it came from, rather than aborting on the first unknown
field. It runs the same rules the server enforces at registration, so what the
validator accepts is what the server accepts:

```sh
$ nodepackgen validate ./packs/acme
nodepackgen: packs are valid
```

Run it after every edit. A clean run is the definition of "this pack loads".

## Step 3: grow to two operations

Add a second operation to the `message` resource and scope the parameters to
the operations that need them. `chatId` is now shown for both operations;
`text` stays on `sendMessage` only. A static `options` parameter adds a
priority picker. The manifest, in full:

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
      "operations": ["sendMessage", "getStatus"]
    },
    {
      "key": "text",
      "label": "Text",
      "description": "The message text.",
      "kind": "string",
      "resources": ["message"],
      "operations": ["sendMessage"]
    },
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
        },
        {
          "name": "getStatus",
          "description": "Check whether the message was delivered.",
          "method": "GET",
          "url": "/status",
          "sends": [
            {"from": "chatId", "type": "query", "property": "chatId"}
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

Note the option entries use `value`/`label`. `name` is not a field here and
`validate` will tell you so. Note also that `sends` placements differ per
operation: `body` for the POST, `query` for the GET. `path` fills `{name}`
placeholders in the URL with one escaped segment each. It is deliberately not a
template, so a value containing a slash can never silently change which
endpoint is called.

```sh
$ nodepackgen validate ./packs/acme
nodepackgen: packs are valid
```

## Step 4: credentials

Credentials are where a pack meets a decision it cannot make alone: **which
credential type does your API authenticate with?** Either name a built-in
type, or declare your own in the manifest's `credentialTypes` block (see
[Declaring your own credential
type](/guides/build-nodes-for-your-api/#declaring-your-own-credential-type)
and [Credential types](/reference/node-packs/#credential-types)). For most APIs
a built-in generic HTTP type is enough, and `httpHeaderAuth` (a fixed header
whose name is a field) is the one to reach for first:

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
    "baseURL": "https://api.acme.example",
    "headers": {
      "X-Client": "kilasflow-pack"
    }
  },
  "parameters": [
    {
      "key": "chatId",
      "label": "Chat ID",
      "description": "Where to send it. Sent as written.",
      "kind": "string",
      "required": true,
      "resources": ["message"],
      "operations": ["sendMessage", "getStatus"]
    },
    {
      "key": "text",
      "label": "Text",
      "description": "The message text.",
      "kind": "string",
      "resources": ["message"],
      "operations": ["sendMessage"]
    },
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
        },
        {
          "name": "getStatus",
          "description": "Check whether the message was delivered.",
          "method": "GET",
          "url": "/status",
          "sends": [
            {"from": "chatId", "type": "query", "property": "chatId"}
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

Two credential rules matter here. First, `$credentials` in a routing template
resolves to **non-secret fields only**, and the generic HTTP types carry none,
so the base URL is a literal in `requestDefaults`, exactly as above. A type
whose address is part of the credential changes that: `wahaApi`'s `baseUrl`
is deliberately not secret, which is why the WAHA pack templates
`{{ $credentials.baseUrl }}` and works. Second, the secret itself never
passes through a template: `httpHeaderAuth`'s declarative authentication
attaches the header to every outbound request, which is the whole reason the
pack does not mention it. The operator binds a real credential of the type
after installation. The pack never sees credential values.

[Credentials for your API](/guides/build-nodes-for-your-api/#credentials-for-your-api)
has the full decision: which generic type, where a base URL may live, and how a
pack declares a type of its own.

## Loading options from the customer's service

A static `options` list cannot offer the customer's own channels, agents, tags
or team members: those live behind their API, and no binary can know them. A
parameter can declare a `loadOptions` block instead, and the editor fills the
picker at edit time. The request the server makes is the same governed one
every other outbound call is:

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

- `endpoint` may carry `{{ key }}` placeholders naming the parameters in
  `dependsOn`; every substituted value is URL-escaped, never concatenated, and
  a change to a listed parameter refetches the list. `baseUrlParameter` names
  the parameter holding the service's own base URL, prepended without being
  escaped. When the address is part of the credential, name the credential's
  field instead: `"baseUrlCredentialField": "baseUrl"`. It has to be a readable
  field, not a secret one. After either of the two, `endpoint` is a path that
  starts with a slash, such as `/api/channels`. With neither, it is a full URL.
- `credentialType` must be the pack's own `credentialType`: the request is
  signed with the credential the node attached, under the egress policy and
  the credential's allowed domains. Omit it for an unsigned public list, or add
  `"credentialOptional": true` to load unsigned when the node has no credential.
- `itemsPath` walks the response to the list (dot-separated, empty means the
  response is the list), `valueField` reads each option's value, and
  `labelTemplate` renders its label from the item's fields.
- `loadOptions` is allowed on `options` and `multiOptions` parameters. A
  `resourceLocator` declares modes instead, and carries the loader on its list
  mode (a typed "by ID" mode has no list to load):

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

A load failure shows inline in the picker, as the reason the server reports
(a missing credential, a host the policy refuses, a service answering 4xx)
rather than as an empty list. Internal loaders (`source: "internal"`) are the
server's own and cannot be named by a pack.

## Words your users read

A resource and an operation take a `label` beside their `name`. The picker shows
the label, and the workflow stores the name. So the label can be in your users'
language and can change later, and the name never should:

```json
{"name": "sendMessage", "label": "Kirim pesan", "method": "POST", "url": "/sendMessage"}
```

## A parameter that is a table

For a list the author fills in, such as the questions of a form or the lines of an
order, use a `fixedCollection` and describe one row in `groups`:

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

`multipleValues` lets the author add rows, and `visibleWhen` shows a field by
another field of the same row. The value is
`{"questions": [{"text": "…", "type": "text"}]}`. When your API wants another
shape, rewrite it in the operation's `sends`, where `$value` is the parameter:

```json
{"from": "form", "type": "body", "property": "questions", "value": "{{ $value.questions.map(q => q.text) }}"}
```

## Read a list, page by page

A response that is a list becomes one item per element, and anything else becomes
one item. Most APIs wrap the list, so take it out in `output`, and add
`pagination` when it comes in pages:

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

The steps in `postReceive` run in order: here the list is taken out of `data`,
then each element is rewritten to two fields. The node asks for `limit=100` with
`offset=0`, `100`, `200` and so on, and stops at the first page with fewer than
`pageSize` items or at `maxResults`. Offset paging is the only kind. The
[reference](/reference/node-packs/#output-and-pagination) has every action.

## Retries that don't repeat the work

An author can set a node to retry when it fails, and a request whose answer was
lost may already have done its work. If your API knows idempotency keys, name the
header once for the whole pack:

```json
"requestDefaults": {
  "baseURL": "https://api.acme.example",
  "idempotencyHeader": "Idempotency-Key"
}
```

Every request but a `GET` or `HEAD` then carries a key that stands for this step
of this run, the same on each attempt, so your API can answer a repeat with the
first outcome. A call by an AI agent carries none, because an agent may mean to do
the same thing twice.

## Say what went wrong

When your API answers with an error status, the node fails and its message ends
with your own words, so write them for the person who built the workflow:

```text
node "Send": POST /sendMessage returned 422 (resource message, operation sendMessage): This contact has no phone number
```

The text is the first of `description`, `error_description`, `message`, `detail`
and `error` in the JSON body, or in an object under `error`.

## An operation that waits for the answer

Some requests are questions. The service accepts the request now and the answer
comes minutes later, because a person has to give it or a long job has to finish:
ask a customer something in chat, request a signature, start a render. Give the
operation a `wait` and the author gets one node for it:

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

1. The request goes out with a resume URL in the body property that `resumeUrl`
   names. Dots reach into nested objects (`callback.url`). Each question gets a
   URL of its own, so it is not `$execution.resumeUrl`.
2. When the service answers with a 2xx status, the run is stored and sleeps. It
   holds no worker and survives a restart. The body of that answer is ignored. Any
   other status fails the node, a redirect included.
3. The service posts a JSON object to that URL, once, and the object is the
   node's output: `{"answer": "yes"}` is `{{ $json.answer }}` in the next node.

The URL needs no key: it is unguessable, belongs to this one run and works once.
It answers `200` when the run goes on, `400` when the body is no JSON object (the
wait stays open), `404` for an unknown URL, `409` when it was already answered and
`410` after the limit, each with a `code` such as `wait.answered`. A service fast
enough to answer before the run has gone to sleep gets a `404` and should try
again shortly.

A node set to retry on failure sends the same URL again, and the same key when the
pack names an `idempotencyHeader`, so a service that kept the first request can
answer the repeat with it instead of asking twice.

`seconds` is the longest wait, one day when absent and seven at most. A run nobody
answers in time fails, so a service with a limit of its own should answer with
that outcome a little earlier and let the workflow decide.

The node waits for one answer, so given several items it refuses: put it in a Loop
Over Items to ask for each in turn. (Set to continue on an error, a node is run
once per item, and then it asks in turn by itself.) It refuses, before asking anything, to run as an AI
agent's tool or inside a called workflow, where a run cannot sleep, and on a
server without a public URL (`server.public_url`).

## Step 5: triggers

A trigger pack declares events instead of resources: one output per event, in
the order listed. The order is the contract, because workflow connections
address outputs by index. It carries no routing description; a trigger makes
no outbound request itself. HMAC verification, media download and lifecycle
registration ride along in the `trigger` block:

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

The pieces: `webhook` binds the inbound endpoint; each delivery fans out to
the one port matching its event, and anything unrecognised goes to the
`catchAll` output rather than being dropped. `hmac` verifies a signature over
the raw body before an execution exists (the algorithms are `sha256` and
`sha512`), with the secret from a node parameter (`secretParameter`), from a
value the registration captured (`secretCapture`, covered below), or from a
field of the credential the node carries (`secretCredential`, covered below).
`lifecycle.set` sends the minted webhook URL to the remote service with the
method the pack declares (`PUT` in this example, `POST` in the one below) on
activation when the `autoRegister` parameter is on; `check` and `remove`
are optional requests that ask whether it is registered and take the
registration down, and `set` can `capture` values from the answer for them to
use, as the section after this one describes. `media`, not shown
here, downloads linked media into the binary store once, at the trigger, so
the run owns it instead of referencing a URL that expires. And `notice` covers
the activation-notice case: when the URL still has to be pasted into the
remote service by hand, the editor shows this text with `{{ url }}` filled in.

Every trigger in a pack also gets **Only run when**, conditions that drop an event
before a run is queued. You don't declare it, and a parameter of your own cannot
be called `triggerFilter`.

`kilasflow pack validate` checks a trigger pack the way the server would load
it, including the trigger rules: the event list and catch-all, the webhook
declaration, the `hmac` scheme (algorithm, encoding, the `signingString`
template, the preset's exclusivity), and the lifecycle. It refuses a lifecycle
`check` or `remove` that declares `capture` or reads a `{{ .Captured.<key> }}`
that `set` does not capture; an `hmac.secretCapture` that names no captured
key; and any two of `secretParameter`, `secretCapture` and `secretCredential`
together. Both trigger examples in this guide
pass it with no issues, as does the shipped WAHA trigger pack. What it cannot
check is the run-time side: that the credential named by `credentialType` is
bound on the node, or that the remote service accepts the request. And one
run-time behaviour it cannot see: a `deliveryIdHeader` parameter only dedupes
when the workflow document sets it on the node, because a pack's parameter
default fills the editor form, not the stored binding. The sender's half of the
contract (what to sign, what to send, what a replay is answered with) is
[App events as triggers](/guides/app-events/).

### Keeping what the service answers

The `acmeTrigger` example above registers the webhook and forgets the answer.
A service that registers a webhook often answers with something the pack needs
later: the id of the subscription it created, so a later call can delete it, or
the secret it will sign every delivery with. The lifecycle keeps those with
`capture`, reads them back with `{{ .Captured.<key> }}`, and can verify
deliveries with a captured secret through `hmac.secretCapture`. Here is a
complete trigger pack that uses all three, plus `{{ .ParameterJSON.<key> }}` to
send a multi-select of events:

```json
{
  "type": "pack.acmeSubscriptionTrigger",
  "version": 1,
  "displayName": "Acme Subscription Trigger",
  "description": "Subscribes to Acme events and verifies the secret Acme generates.",
  "category": "Triggers",
  "icon": "builtin:zap",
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
      "secretCapture": "secret"
    },
    "lifecycle": {
      "id": "acme.subscription",
      "enabledParameter": "autoRegister",
      "check": {
        "method": "GET",
        "url": "https://api.acme.example/api/subscriptions/{{ .Captured.id }}",
        "credentialType": "httpHeaderAuth"
      },
      "set": {
        "method": "POST",
        "url": "https://api.acme.example/api/subscriptions",
        "headers": {"Content-Type": "application/json"},
        "body": "{\"url\":\"{{ .PublicURL }}\",\"events\":{{ .ParameterJSON.subscribedEvents }}}",
        "credentialType": "httpHeaderAuth",
        "capture": {"id": "data.id", "secret": "data.secret"}
      },
      "remove": {
        "method": "DELETE",
        "url": "https://api.acme.example/api/subscriptions/{{ .Captured.id }}",
        "credentialType": "httpHeaderAuth"
      }
    }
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
      "key": "subscribedEvents",
      "label": "Events to subscribe to",
      "description": "The Acme events this URL is registered for.",
      "kind": "multiOptions",
      "default": [],
      "options": [
        {"label": "Message created", "value": "message.created"},
        {"label": "Message updated", "value": "message.updated"}
      ]
    },
    {
      "key": "autoRegister",
      "label": "Register this URL with Acme",
      "description": "Create a subscription in Acme on activation and remove it on deactivation.",
      "kind": "boolean",
      "default": false
    }
  ]
}
```

#### `capture`: keep values from the registration answer

`capture` belongs to `lifecycle.set`, the call that registers the webhook. It
is a map from a key you choose to a dotted path into the JSON response, so
`"capture": {"id": "data.id", "secret": "data.secret"}` keeps `data.id` as `id`
and `data.secret` as `secret`. The values are kept against the node's route,
sealed with the credential encryption key, and cleared again once `remove` has
succeeded.

- Only `set` may declare `capture`. A `check` or `remove` that does is refused
  when the pack loads, because they are addressed by what `set` kept.
- A key is letters, digits and underscores, so a template can name it. A path
  is dotted object keys with no empty segment.
- The value at each path must be non-empty text, a number or a boolean. A
  number keeps the digits the service sent. A missing path, an empty string, an
  object or a list fails the whole registration, and nothing is kept.
- If the service accepted the registration but its answer could not be kept,
  the server calls `remove` straight away when what was captured is enough to
  address it. Otherwise the error says the registration may need removing by
  hand.
- A server without the credential encryption key refuses a `set` that
  captures, before it sends anything, because there is nowhere to keep the
  values.

#### `{{ .Captured.<key> }}`: read them back

`check` and `remove` read a kept value as `{{ .Captured.<key> }}` in their URL,
headers or body, as `{{ .Captured.id }}` does in the pack above. `set` runs
before anything is captured, so it cannot read one: the pack is refused if it
tries. Every key a `check` or `remove` reads must be one `set` captures.

A captured value comes from a remote service, so it is escaped for where it
lands: as one path segment, as a query value after a `?`, or inside a JSON
string. Anywhere else it is substituted as it is: a header value is only
checked for a line break (one stops the request), and a body that is not JSON,
such as a form body, receives the raw text, so keep captured values out of
those. A captured value before the URL's path starts, or one that would make a
path segment `.` or `..`, is refused, and in a JSON body outside a string it
must itself be valid JSON, such as a bare number. When a
route has no kept value for a key a `check` or `remove` reads, the server does
not send the placeholder as literal text: `check` reports the webhook as not
registered, so `set` runs, and `remove` is skipped.

#### `{{ .ParameterJSON.<key> }}`: lists and objects

`{{ .Parameter.<key> }}` is a parameter as text, which works for a string, a
number or a boolean: a URL segment, or the inside of a JSON string.
A `multiOptions` selection or a `collection` has no text form a service would
read. `{{ .ParameterJSON.<key> }}` is every parameter encoded as JSON, lists
and objects included. In a body that starts with `{` or `[`, the placeholder
outside a string is the JSON value itself:

```text
"events": {{ .ParameterJSON.subscribedEvents }}
→ "events": ["message.created","message.updated"]
```

Use it over a plain string placeholder whenever the value is a list or an
object, or when the service needs the JSON type kept. Outside a string,
`{{ .Parameter.<key> }}` is accepted only if the value is itself one valid JSON
value, which includes `null`, objects and arrays typed into a text parameter,
not only numbers and booleans; any other text there is refused with a message that says
to quote it or use `ParameterJSON`, because a bare `sales` would make the body
invalid. Inside a string, `ParameterJSON` is the JSON text as a string, which
is still only a string. The rendered body must be valid JSON, or nothing is
sent.

#### `secretCapture`: verify with a secret the service generated

`hmac.secretParameter` reads the signing secret from a node parameter the
customer typed in. A service that generates the secret at registration time
says so in its answer instead. Capture it and name that key as
`hmac.secretCapture`, as the pack above does with `"secretCapture": "secret"`.

- At most one of `secretParameter`, `secretCapture` and `secretCredential` may
  be set. A pack that names two is refused, because a delivery is verified
  with one secret; with none, deliveries are not verified.
- `secretCapture` must name a key that `lifecycle.set` captures. A pack with no
  lifecycle, or whose `set` does not capture that key, is refused when it
  loads: it would look verified and never be.
- Deliveries are verified with the captured value only. A parameter that
  happens to share the key's name is never used as a fallback.
- While the node's `enabledParameter` is on and nothing is captured yet, every
  delivery is refused. That covers the window before the registration has
  answered, and the window after a `remove` has cleared the secret while the
  workflow is still active. With the registration off, nothing is ever
  captured, which is the same as no secret configured: deliveries are not
  verified, as with an empty `secretParameter`.

#### `secretCredential`: keep the secret out of the workflow document

A `secretParameter` is stored in the workflow document, which is the one place
a secret does not belong: documents are exported, imported, diffed and read.
When the service's signing secret is something your customer already keeps in
a credential, or should, read it from there instead:

```json
"hmac": {
  "header": "X-Acme-Signature",
  "algorithm": "sha256",
  "secretCredential": {"type": "httpHeaderAuth", "field": "value"}
}
```

- `type` must be the pack's own `credentialType`, so the credential the node
  attaches is the one the delivery verifies with. A pack that names another
  type is refused when it loads.
- The field is read per delivery, so a credential rotated on the tenant's side
  is the secret the sender now signs with, without reactivating anything.
- A node that carries no credential of that type is treated like an empty
  `secretParameter`: deliveries are not verified. A credential that *is*
  carried but cannot be read, or has no such field, refuses every delivery:
  the node said it verifies, and this delivery is not one it can.

#### The scheme: algorithm, encoding, prefix, signing string, timestamp

Services disagree about everything except the HMAC. The `hmac` block spells
the scheme your service signs with:

| Field | Values | What it is |
| --- | --- | --- |
| `algorithm` | `sha256`, `sha512` | the digest |
| `encoding` | `hex` (default), `base64` | how the sender writes the digest |
| `prefix` | any text, e.g. `sha256=` or `v1,` | what stands between the version marker and the digest |
| `signingString` | a template | what is signed; empty is the raw body |
| `timestampHeader` | a header name | where the signing timestamp comes from |
| `toleranceSeconds` | a positive number | how old that timestamp may be |

`signingString` is templated like the lifecycle's requests, over three things:
the raw body (`{{ .body }}`), the timestamp header's value
(`{{ .timestamp }}`, which requires naming a `timestampHeader`), and any
request header (`{{ .header.X-Request-Id }}`). GitHub's scheme is the body
alone; a `timestamp.body` string covers Stripe-style and Standard Webhooks
schemes; Slack's is `v0:{{ .timestamp }}:{{ .body }}` with the literal `v0:`
written out.

A header may carry several signatures, comma-separated, during a secret
rotation; any one of them matching is a pass. A `toleranceSeconds` turns the
timestamp into a replay guard: a delivery older (or further ahead) than the
tolerance is refused before an execution exists, together with a missing,
malformed or wrong signature.

#### `preset`: `standardWebhooks`

A service that follows [standardwebhooks.com](https://standardwebhooks.com)
is one word instead of six:

```json
"hmac": {"preset": "standardWebhooks", "secretCredential": {"type": "httpHeaderAuth", "field": "value"}}
```

The preset is the whole scheme (`webhook-signature`, sha256, base64, the
`v1,` prefix, `{{ .timestamp }}.{{ .body }}`, `webhook-timestamp`, a
300-second tolerance), so naming any scheme field beside it is refused, and
only the secret is yours to choose.

### A trigger for your own product

A product that embeds KilasFlow usually wants one trigger that carries its own
name: the author picks "Message received" or "Order paid" and the workflow starts
when that happens. Leave out `webhook` and declare `hostEvents` alone:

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

The node gets a required multi-select named `events`, offering each entry of the
`catalogue` by its `title`, and one output. An active workflow starts for the
types its author picked, and the item is the event document, `{type, payload,
occurredAt, eventId}`, as from the built-in Host Event trigger. `label` and
`description` name the picker, in whatever language your users read.

A trigger without a webhook has no deliveries, so `events`, `catchAll`,
`eventPath`, `shape`, `hmac`, `lifecycle`, `media` and `notice` are refused
beside it, and a parameter of the pack's own cannot be called `events`.

### Host events on a webhook trigger

A pack written for the host's own product, the usual author of a host-event
pack, can opt its trigger's events into host-event delivery. The host then
publishes an event through `POST /api/v1/events` instead of delivering a
webhook, and every active workflow carrying the trigger runs from the port
matching the event, exactly the port a delivery routes to:

```json
"trigger": {
  "events": ["message.received", "contact.tagged"],
  "catchAll": "other",
  "eventPath": "type",
  "shape": "bodyAsItem",
  "webhook": {"name": "default", "pathParameter": "path", "method": "POST"},
  "hostEvents": {
    "catalogue": [
      {
        "type": "message.received",
        "title": "Message received",
        "schema": {"type": "object", "properties": {"contactId": {"type": "string"}}},
        "sample": {"type": "message.received", "payload": {"contactId": "c_812", "channel": "email"}}
      },
      {
        "type": "contact.tagged",
        "title": "Contact tagged",
        "sample": {"type": "contact.tagged", "payload": {"contactId": "c_812", "tag": "vip"}}
      }
    ]
  }
}
```

The block is the opt-in and the catalogue in one place. Presence alone opts
in: the trigger's `events` (its ports) become the host event types, and a
published event's item is `{type, payload, occurredAt, eventId}`, with the
type also placed at the trigger's `eventPath` so the same ports a webhook
delivery reaches work without a second routing rule. `eventPath: "type"` is
therefore the natural spelling for a host-event pack; a pack that also
receives webhooks keeps whatever path its sender uses and the publish step
copies the type there.

The `catalogue` is the editor-facing half: each entry describes one of the
trigger's own events (an entry naming an event the trigger does not list is
refused at load), with the JSON schema of its payload and a full sample event.
The editor offers the event types from the catalogue (the built-in Host Event
trigger's picker loads the aggregated list from every pack that declares one),
and a sample is what a workflow author tests against. An opt-in with no
catalogue runs; it only has nothing to offer a picker.

## Icons

`builtin:<name>` names a glyph the editor already imports and costs no bytes, so
prefer it. Anything else ships artwork that is validated at registration, and
the rules are refusals, not advice. A pack is refused for an icon that
contains a script element, contains a `foreignObject`, contains an event
handler attribute, or references an external or `javascript:` URL. The reason is
that the editor renders inside a customer's page, and a hostile icon is
cross-tenant stored XSS.

## Install: where the pack directory is

An operator installs a pack by placing files in a configured directory, by hand
or with [`kilasflow pack
install`](/reference/cli/#kilasflow-pack-install-uninstall-and-list), and
restarting. There is no rebuild, no fork and no Go toolchain. Each immediate
subdirectory of the packs directory is one pack:

```sh
$ nodepackgen pack -dir ./packs/acme
nodepackgen: wrote ./packs/acme/pack.sha256
$ cat ./packs/acme/pack.sha256
c8478053baa406f3918d3ea9d0478212f8e8762dac153374d21e4e98a73a648a  pack.json
```

`nodepackgen pack` writes the checksum record the loader verifies, in
`sha256sum`-compatible shape, so an operator never computes a digest by hand.
The sidecar is a lockfile-style record of something a human approved: the
loader hashes `pack.json` and refuses a pack whose bytes no longer match, or
that has no sidecar at all. A pack that fails to load refuses the whole boot,
naming the pack and the reason. A pack that silently failed to register would
leave workflows referencing a node type that can never activate.

The server reads the directory named by `packs.dir`
(`KILASFLOW_PACKS_DIR`), at composition before the registry is shared. An
absent or empty directory is a normal, silent condition. Two things are
deliberately out of scope: hot reload, because the registry is read-only once the
server is serving, and remote installation, which would turn a startup path
into a network dependency and a supply-chain surface.

Every externally loaded definition is tagged `pack`, and a pack claiming the
`kilasflow.` prefix is refused with an error naming the pack and the reason:
that namespace is reserved for built-in nodes. The registry also resolves
versions downward: registering `202409` and `202502` and requesting `202410`
gets `202409`, which is what lets an imported workflow keep its original
version.

Upgrading follows the same steps: new `pack.json`, new `pack.sha256`,
restart. The version rule is what makes it safe: a workflow written
against version 1 stays on version 1 after you register version 2, so ship a
new version alongside rather than instead. The full sequence, including what
each step asks of the operator, is
[Publishing and installation](/guides/build-nodes-for-your-api/#publishing-and-installation).

To ship a pack to one customer rather than every tenant, scope its node type by
declaring `visibleTo` in the manifest or by giving the operator a
`packs.visible_to` override. See [Tenant-scoped
nodes](/guides/tenant-scoped-nodes/) for both, and for what a tenant that is not
on the list sees.

## Licence: yours to distribute, theirs to install

A pack you write is your JSON to distribute. What runs on a server is what
that server's operator placed in the packs directory and approved with a
checksum: operator-installed, never silently fetched. That is the same line
the project draws for executable sidecars: KilasFlow ships no third-party
code, and the operator installs what they chose to trust.

One boundary to keep while writing: reimplement the format, do not copy code.
Resource and operation strings, parameter shapes and routing metadata are
interoperability facts: they pass the "could you have derived it from observing
the wire format?" test. The TypeScript implementing them is not. Do not paste node
source into or alongside your pack.

## When packs are not enough

If your integration needs computation between calls, conditional pagination,
or a bespoke signing scheme, say so early and stop shaping it into a pack.
Write a [WebAssembly module](/guides/wasm-module-pack/) instead. The [node pack
format](/reference/node-packs/) reference lists every field and every refusal in
one place.
