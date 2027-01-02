---
title: Node pack format
description: Every field of a node pack’s pack.json, its limits, and what the errors mean.
sidebar:
  order: 3
---

A node pack is one directory with a JSON manifest. To build one step by step, read
[Nodes as a JSON pack](/guides/node-authoring/).

```text
<packs dir>/<name>/pack.json    the manifest
<packs dir>/<name>/pack.sha256  the SHA-256 of pack.json, written by nodepackgen pack
<packs dir>/<name>/<file>.wasm  the module, for a module pack only
```

A pack has exactly one of three blocks, which says what kind it is:

- `resources`: a node that calls your API
- `trigger`: a node that starts a workflow
- `module`: a node that runs a WebAssembly module

[Publishing and installation](/guides/build-nodes-for-your-api/#publishing-and-installation)
says how a pack gets onto a server.

## Manifest fields

An unknown field is an error.

| Field | Required | Meaning |
|---|---|---|
| `type` | yes | The node type, such as `pack.acme`. It can't start with `kilasflow.`. |
| `version` | yes | A positive number. A workflow that asks for a version you don't have gets the nearest lower one. |
| `displayName` | yes | The name in the node picker. |
| `category` | yes | The section of the picker. |
| `description` | no | The text in the picker. |
| `icon`, `iconColor` | no | `builtin:<name>`, or your own [artwork](#icons). |
| `subtitle` | no | The line under the node's name. It can only read `{{ $parameter.<key> }}`. |
| `documentationUrl` | no | A link shown in the editor. |
| `aliases` | no | Other words that find the node in the picker, in any language. At most 30, each up to 60 characters. |
| `credentialType` | no | The [credential type](/guides/build-nodes-for-your-api/#credentials-for-your-api) that signs the requests. |
| `credentialTypes` | no | [Credential types](#credential-types) that this pack adds. |
| `visibleTo` | no | The tenants that may use the node. See [Nodes for one tenant](/guides/tenant-scoped-nodes/). |
| `requestDefaults` | no | What every request shares. See [below](#requestdefaults). |
| `parameters` | no | The node's fields. See [Parameters](#parameters). |
| `resources` | one of the three | The operations. See [Resources and operations](#resources-and-operations). |
| `trigger` | one of the three | See [Triggers](#triggers). |
| `module` | one of the three | See [Module packs](#module-packs). |
| `sourcePackage`, `sourceNode` | no | The npm package and node of the n8n community node that this pack replaces. An imported workflow that uses that node gets this one. |
| `generator` | no | Where the pack came from: `tool`, `source`, `sourceTitle`, `sourceVersion`, `sourceDigest`. Don't copy it from a generated pack. |

### `requestDefaults`

| Key | Meaning |
|---|---|
| `baseURL` | Goes in front of each operation's `url`. An operation whose `url` is a full address ignores it. |
| `headers`, `qs`, `body`, `path` | Sent with every request. |
| `idempotencyHeader` | A header, such as `Idempotency-Key`, that [makes retries safe](/guides/node-authoring/#safe-retries). |

Values can be templates. They can read `$credentials`, but only fields that are not
secret.

## Resources and operations

A resource has `name`, `label`, `description` and `operations`. An operation has:

| Key | Meaning |
|---|---|
| `name` | What a workflow stores. Never change it. |
| `label` | What the picker shows, in your users' language. Without it, the picker shows `name`. |
| `description` | The text in the picker. |
| `method`, `url` | The request. `{name}` in the `url` is filled from a `path` entry of `sends`. |
| `sends` | Which parameter goes where. |
| `output`, `pagination` | What becomes of the answer. |
| `wait` | Makes the operation ask, then wait. |

`native` is refused in a pack that you install. Only packs inside the server have it.

### `sends`

Each entry puts one parameter into the request. A parameter that the author can't see for
this operation is not sent.

| Key | Meaning |
|---|---|
| `from` | The parameter to read. Required. |
| `type` | `body` (default), `query`, `path` or `binary`. `binary` reads the name of a file on the item and uploads it in a multipart form. |
| `property` | The key in the body or the query, the `{name}` in `url`, or the form field of the file. Required. |
| `propertyInDotNotation` | `true` by default, so `message.text` nests. `false` keeps the dot in the key. |
| `value` | A template that changes what is sent. The parameter is `$value`: `{{ $value.trim() }}`. |
| `dropWhenRefused` | Words of an error. When your API answers 400 with them, the request goes out once more without this value. For a `body` or `query` value with a `property` without dots. |

A `path` value fills one segment and is escaped, so a slash in it can't change the
address.

### `output` and `pagination`

An answer that is a list becomes one item for each element. Anything else becomes one
item. The body has to be JSON or empty.

`output.maxResults` is the most items the operation returns. `output.postReceive` lists
steps that run in order:

| `type` | `properties` | What it does |
|---|---|---|
| `rootProperty` | `{"property": "data.items"}` | Goes on with what is at that path. A missing path is an empty list. |
| `setKeyValue` | `{"id": "{{ $json.id }}"}` | Rewrites each element to these fields. `$json` is the element. |
| `limit` | `{"maxResults": 50}` | Keeps the first elements of each answer. |
| `binaryData` | `{"url": "…", "property": "data"}` | Downloads that address for each item, with the node's credential, and attaches the file. `property` is `data` if you leave it out. |

`pagination.type` is `offset`, the only kind. Its `properties`:

| Key | Meaning |
|---|---|
| `offsetParameter` | The name of the offset. Required. |
| `pageSize` | How many items to ask for. Required. |
| `limitParameter` | The name of the page size. |
| `type` | Where both go: `query` or `body`. |

The node stops at a page with fewer than `pageSize` items after `postReceive`, at
`maxResults`, or after 1000 pages.

### `wait`

An operation with `wait` sends its request and waits until your service answers. See
[An operation that waits](/guides/node-authoring/#an-operation-that-waits-for-the-answer).

| Key | Meaning |
|---|---|
| `resumeUrl` | The body field in which your service gets the address to answer to. |
| `seconds` | How long to wait, as a number or a `{{ $parameter.<key> }}` template. One day by default, seven at most. |

It needs a method with a body, and can't be used with `output` or `pagination`.

## Parameters

| Key | Meaning |
|---|---|
| `key` | The name in the workflow, once in a pack. `resource`, `operation` and `triggerFilter` are taken. `events` is taken in a trigger without a webhook. |
| `label`, `description` | What the editor shows. |
| `kind` | One of the [kinds](#kinds-and-typeoptions). |
| `required`, `default` | Whether the author has to fill it in, and its first value. |
| `options` | `value` and `label` pairs, for `options` and `multiOptions`. |
| `loadOptions` | Fills `options` or `multiOptions` from your service. See the [guide](/guides/node-authoring/#loading-options-from-the-customers-service). |
| `modes` | The ways to fill a `resourceLocator`. |
| `groups` | The rows of a `fixedCollection`. |
| `typeOptions` | See [below](#kinds-and-typeoptions). |
| `resources`, `operations` | Where the parameter is shown. Give both. Without them it is shown everywhere. |

**`loadOptions`** has `source` (`http`), `method`, `endpoint`, `baseUrlParameter` or
`baseUrlCredentialField`, `credentialType`, `credentialOptional`, `itemsPath`,
`valueField`, `labelTemplate` and `dependsOn`.

**A mode** has `name`, `label` and `kind` (`string` or `options`). It can have
`loadOptions`, `placeholder`, `hint`, `pattern` and `patternHint`.

**A group** has `key`, `label` and `fields`. A field has `key`, `label`, `description`,
`kind`, `required`, `default`, `options`, `loadOptions`, `typeOptions` and `visibleWhen`.
Its `kind` is `string`, `number`, `boolean`, `options`, `multiOptions`, `dateTime` or
`json`. `visibleWhen` is a list of `{"key", "equals"}` about other fields of the same row.
The `dependsOn` of a field's `loadOptions` names parameters of the node, not fields of the
row. A field with a list can share its key with another field only if both lists are the same.

### Kinds and `typeOptions`

The kinds are `string`, `number`, `boolean`, `options`, `multiOptions`, `collection`,
`fixedCollection`, `notice`, `json`, `dateTime`, `resourceLocator`, `resourceMapper`,
`keyValue`, `conditions` and `assignmentCollection`.

| `typeOptions` key | Meaning |
|---|---|
| `password` | Hides what is typed. |
| `rows` | The height of a text field. |
| `minValue`, `maxValue`, `numberPrecision` | Limits of a number. |
| `multipleValues`, `multipleValueButtonText` | The author can add rows, with this text on the button. |
| `repeatedNames` | A `keyValue` field takes the same name on several rows and stores a list of its values. |
| `fieldNames` | A `string` that holds names of fields, not their values: `"one"`, or `"list"` with commas between them. A field dragged into it goes in as its name. |
| `editor`, `editorLanguage` | `"code"` shows a `string` as a code editor. It needs a language: `javaScript`, `go`, `python` or `json`. Such a field never holds an expression. |
| `editor` | For a `string`, `"color"` adds a colour picker for text such as `#5865f2`, and `"jsonSchema"` shows a JSON Schema as a list of fields. |
| `jsonValue` | For a `fixedCollection` that your node also reads as one expression or as JSON text. The editor then offers Fixed and Expression for the whole field. |
| `operations` | The comparisons a `conditions` field offers, such as `["equals", "gt", "like"]`, in that order. |

## Triggers

| Key | Meaning |
|---|---|
| `events` | The event names. Each is an output, in this order. |
| `catchAll` | The last output, for any other event. |
| `eventPath` | Where the event's name is in the body. |
| `shape` | `bodyAsItem`: the item is the body. `n8nCore`: `body`, `headers`, `params`, `query`, `webhookUrl` and `executionMode`. `envelope` (default): `method`, `path`, `headers`, `query`, `body` and `contentType`. |
| `webhook` | `name`, `pathParameter` (the parameter with the author's label for the address), and `method`, or `methodParameter` if the author picks it. A webhook needs the parameter that `pathParameter` names. |
| `hmac` | How a request is signed. See [below](#hmac). |
| `lifecycle` | How to register the address in your service. See [below](#lifecycle). |
| `notice` | What the editor tells the author if the address still has to be pasted by hand. `{{ url }}` is the address. |
| `media` | Downloads a linked file when the event arrives: `enabledParameter` (a boolean, off by default), `urlPath`, `mimeTypePath`, `fileNamePath`, and `property`, the name it gets on the item. |
| `hostEvents` | Lets the trigger start from [host events](#hostevents). |
| `sourceNode` | The n8n trigger that this one replaces, with the pack's `sourcePackage`. |

Never rename or remove an event, because workflows are connected to it by name. The order
matters only if the pack has a `sourceNode`. An n8n workflow stores the number of an output,
so keep the order of the n8n trigger.

### `hmac`

| Field | Meaning |
|---|---|
| `header` | The header with the signature. It may hold several, separated by commas, and one has to match. |
| `algorithm` | `sha256` or `sha512`. |
| `encoding` | `hex` (default) or `base64`. |
| `prefix` | The text before the signature, such as `sha256=` or `v1,`. |
| `signingString` | What is signed. Empty means the raw body. It can use `{{ .body }}`, `{{ .timestamp }}` and `{{ .header.X-Request-Id }}`. |
| `timestampHeader` | The header with the time of signing. |
| `toleranceSeconds` | How far that time may be from now. Older requests are refused. |
| `preset` | `standardWebhooks` sets all of the above to what KilasFlow's own [notifications](/operate/notifications/) use, with 300 seconds. Beside it, give only the secret. |

For example, GitHub signs the body alone, and Slack signs `v0:{{ .timestamp }}:{{ .body }}`.

Despite its name, the preset can't check a service that follows the Standard Webhooks
specification. Such a service also signs the event's id, and the preset does not.

The secret comes from one of three places. Two of them together are refused.

| Field | The secret is | Without a secret |
|---|---|---|
| `secretParameter` | in a parameter that the author fills in. It is stored in the workflow, so exports show it. | Requests are not checked. |
| `secretCredential` | in a secret field of the node's credential: `{"type": "httpHeaderAuth", "field": "value"}`. `type` is the pack's `credentialType`. | Requests are not checked if the node has no credential. All are refused if it can't be read. |
| `secretCapture` | in your service's answer to `lifecycle.set`, under this [captured](#keep-values-from-the-answer) key. | All requests are refused while registration is on. With registration off, they are not checked. |

:::caution[A trigger without a secret accepts any request]
Prefer `secretCredential`. A server with `webhook.require_auth` refuses a trigger that
checks nothing.
:::

### `lifecycle`

`lifecycle` calls your service when a workflow is switched on or off, so nobody has to
paste an address.

| Key | Meaning |
|---|---|
| `id` | A name for this registration. |
| `enabledParameter` | The boolean parameter that turns it on. |
| `set` | The request that registers the address. |
| `check` | Asks whether it is registered. `successJsonPath` is the path in the answer that holds the address. |
| `remove` | Takes the registration down. |

`set`, `check` and `remove` each have `method`, `url`, `headers`, `body` and
`credentialType`. The server's outbound policy and the credential's domains apply. They
can use these templates:

| Template | Value |
|---|---|
| `{{ .PublicURL }}` | The trigger's address |
| `{{ .Route }}` | Its last part |
| `{{ .Parameter.<key> }}` | A parameter as text |
| `{{ .ParameterJSON.<key> }}` | Any parameter as JSON. Use it for a list or an object. |
| `{{ .Captured.<key> }}` | A value kept from the answer to `set` |
| `{{ .<field> }}` | A field of the credential, also a secret one |

Check the spelling, because a name the server does not know is sent as it stands.
Parameters and captured values are escaped as one part of the path, a query value or text
in a JSON string. In a JSON body outside quotes, use `ParameterJSON`:

```text
"events": {{ .ParameterJSON.subscribedEvents }}
→ "events": ["message.created","message.updated"]
```

A body that is not valid JSON after that is not sent. In a header or a form body the
value goes in unescaped, so keep captured values out of those.

#### Keep values from the answer

Your service may answer `set` with an id or a signing secret. `capture` keeps them, so
`check`, `remove` and `hmac` can use them:

```json
"hmac": {"header": "X-Acme-Signature", "algorithm": "sha512", "secretCapture": "secret"},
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
```

- Each entry of `capture` is a key and the path of a value in the answer. A key has
  letters, digits and underscores.
- The value has to be text, a number or a boolean, and not empty. If one is missing, the
  registration fails and nothing is kept. The server then calls `remove` if it can. If it
  can't, the error says that you may have to remove the registration by hand.
- Only `set` can capture, and only `check` and `remove` can read a captured value.
- The values are stored encrypted, so the server needs its encryption key. They are
  deleted after `remove`.

### `hostEvents`

`hostEvents` lets a trigger start from the events your backend
[publishes](/guides/trigger-workflows/#publish-a-host-event).

| Key | Meaning |
|---|---|
| `catalogue` | The events the editor offers, each with `type`, `title`, `schema` (of the payload) and `sample` (a whole event). |
| `label`, `description` | The name and text of the picker. Only without `webhook`. |

**Without `webhook`,** the trigger has a required `events` picker made from the catalogue,
and one output. `events`, `catchAll`, `eventPath`, `shape`, `hmac`, `lifecycle`, `media`
and `notice` are refused. See [a trigger for your own
product](/guides/node-authoring/#a-trigger-for-your-own-product).

**With `webhook`,** the trigger takes both. A published event leaves through the output of
its type, as a request would. The item is `{type, payload, occurredAt, eventId}`, with the
type also at `eventPath`, so `"eventPath": "type"` fits best. Each catalogue entry has to
name one of the trigger's `events`:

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

## Credential types

Each entry of `credentialTypes`:

| Key | Required | Meaning |
| --- | --- | --- |
| `id` | yes | The pack's type and one word, such as `pack.acme.api`. Letters and digits after the dot, 64 characters at most. |
| `displayName`, `description` | name only | The title and text of the form. |
| `fields` | yes | At least one. |
| `authenticate` | no | How the credential signs a request. Without it, it doesn't. |
| `test` | no | What the **Test** button calls: `method`, `url` (a `{{ key }}` template), `expectStatusBelow` (0 to 599) and `forbiddenNote`. |
| `defaultDomains` or `defaultDomainsFrom` | no | Where the credential may be sent if its owner sets nothing: a list of hosts, or the name of a field with a URL. |

**A field** has `key`, `label` and `kind` (`string`, `number`, `boolean` or `options`). It
can have `description`, `required`, `default` (as text), `options` and `typeOptions`.
`secret` keeps it out of every API answer. The editor shows every kind as a text field and
does not check a value against `options`.

**`authenticate`** has a `placement`: `header`, `query`, `basicAuth`, `bearer`, `path` or
`custom`. `basicAuth` takes the names of the `user` and `password` fields. The others take
`name` and `value`, which read fields as `{{ key }}`.

[Credential types from node packs](/concepts/credentials/#credential-types-from-node-packs)
has the rules, and what you may never change after a release.

## Module packs

A module pack runs your own code as [WebAssembly](/guides/wasm-module-pack/).

```json
{
  "type": "acme.enrich",
  "version": 1,
  "displayName": "Enrich",
  "category": "Transform",
  "parameters": [{ "key": "url", "label": "URL", "kind": "string", "required": true }],
  "module": {
    "file": "enrich.wasm",
    "sha256": "9f2c…",
    "abi": "v1",
    "mode": "item",
    "outputs": [{ "name": "main", "displayName": "Main" }],
    "capabilities": ["http"],
    "credentials": [{ "type": "httpHeaderAuth", "required": true }],
    "limits": { "timeoutSeconds": 30, "memoryPages": 512, "maxOutputBytes": 8388608, "maxHostCalls": 100 }
  }
}
```

| Field | Required | Meaning |
|---|---|---|
| `file` | yes | The module's file name, ending in `.wasm`, without a directory. |
| `sha256` | yes | The SHA-256 of that file, in lowercase hex. |
| `abi` | yes | `v1`, the `ABIVersion` of the SDK it was built with. |
| `mode` | no | `item` (default) calls the module once for each item. `batch` calls it once with all of them. |
| `outputs` | no | At most 16 outputs, with unique `lowerCamelCase` names. One output, `main`, by default. |
| `capabilities` | no | What the module may do: `http`, `binary.read`, `binary.write`. Without any, it can only change items. |
| `credentials` | no | The credential types it may sign requests with. Each has to sign HTTP requests, so a database credential is refused. `required: true` means that the node needs one. |
| `limits` | no | See below. |

| Limit of one run | Default | At most |
|---|---|---|
| `timeoutSeconds` | 30 | 600 |
| `memoryPages` (64 KiB each) | 512, or 32 MiB | 4096, or 256 MiB |
| `maxOutputBytes` | 8 MiB | 64 MiB |
| `maxHostCalls` | 100 | 10000 |

Give a module pack a whole `version`. One such as `4.2` loads, but fails when it runs. A
parameter of a module pack can't have `resources` or `operations`.

At startup the server checks the file against `sha256`, and refuses a module that needs a
capability its manifest does not ask for. Saving a workflow never runs the module.

`pkg/sdk` reads the input and writes the output for you. Without it, a module reads one
JSON document from stdin. It writes `{"items": [...]}`, or `{"outputs": [[...], [...]]}`
with a list for each output. To fail, it writes `{"error": "message"}` and exits with a
code other than 0.

## Icons

Use `builtin:<name>`, an icon that the editor already has. Your own artwork is refused if
it has a script, a `foreignObject`, an event handler, or a link to an external or
`javascript:` address.

## Errors

`nodepackgen validate` lists every problem, with the file and the place in it. The server
does not start with a broken pack, and names the pack and the reason. If only a `shape`, a
credential type or a `lifecycle` template points at nothing, it starts and says so in its
log. The common ones:

| The message says | What to do |
|---|---|
| `unknown field "properties": want one of type, version, …` | The fields of a node go in `parameters`. For another name, check that it is at the right depth. |
| `claims the reserved "kilasflow." namespace` | Choose another `type`. |
| `"resource" is reserved for the pack's own cascade` | Rename the parameter. `resource` and `operation` are taken. |
| `declares parameter "chatId" twice` | Keep one, and list all its operations. |
| `unknown shape "bodyasitem"` | Use one of the [`shape`](#triggers) values. |
| `credential type "acmeApi" has no field "baseURL"` | A `lifecycle` template reads a field that the credential does not have. Check its spelling. |
| `has unknown kind "fancy"` | Use one of the [kinds](#kinds-and-typeoptions). |
| `preSend hooks are JavaScript and are not supported` | Write a [module](/guides/wasm-module-pack/), or do without. |
| `postReceive action "" is not supported` | Use `rootProperty`, `setKeyValue`, `limit` or `binaryData`. |
| `subtitle may only read $parameter.<key>` | Take the other expression out. |
| `pack.json no longer matches its recorded digest` | You changed `pack.json`. Run `nodepackgen pack` again. |
| `a pack loaded from a directory cannot declare a native operation` | Remove the operation with `native`. |
