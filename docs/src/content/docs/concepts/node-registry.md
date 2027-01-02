---
title: The node registry
description: Which version of a node a workflow gets, where nodes come from, and how a node describes itself.
sidebar:
  order: 5
---

The **node registry** is the list of every node your server can run. The server builds it when
it starts, and a change to the packs directory needs a restart. You need this when you write a
node or a pack, or want to know which version of a node a workflow gets.

<!-- generated:catalogue-size -->
A default install serves 166 distinct node types across 175 type-and-version pairs: 162 types (169 pairs) compiled into the binary, counting the `kilasflow.unsupported` import placeholder for nodes KilasFlow does not implement, and 4 types (6 pairs) from the declarative packs it ships with.
<!-- /generated:catalogue-size -->

A pack loaded from `packs.dir` adds to that. [`GET
/api/v1/node-types`](/reference/api/nodes/) lists what your own server has, with one entry for
each type and version.

## Which version a workflow gets

A workflow names a type and a `typeVersion`. The server uses the highest version it has that is
not above the one the workflow asks for. Without a version it uses the highest.

Say an n8n workflow has a Set node at version 3.4, and your server has `kilasflow.set` only at
version 1:

1. The import keeps 3.4 in the workflow.
2. The node runs as version 1.
3. Once a server has version 3.4 of the node, the same workflow uses it, without an edit.

A workflow never gets a higher version than it asks for, because that version may read its
fields differently.

| Error | What it means |
| --- | --- |
| `node.unknown_type` | The server does not have this node. |
| `node.unknown_version` | It has the node, but every version is newer than the workflow asks for. |
| `node.not_available` | This tenant [may not use](/guides/tenant-scoped-nodes/) the node. |

`typeVersion` is a JSON number, and a decimal one: 4.2 equals 4.20 and is higher than 4.15.

## Where nodes come from

| `source` | What it is |
| --- | --- |
| `builtin` | Compiled into the server |
| `pack` | A [node pack](/reference/node-packs/), shipped with the server or loaded from `packs.dir` |
| `sidecar` | A community package in the [JavaScript sidecar](/operate/javascript-sidecar/), when `sidecar.enabled` is on |

The server ships two packs, Telegram and WAHA. Your own packs need no rebuild: [`kilasflow pack
install`](/reference/cli/#kilasflow-pack-install-uninstall-and-list) puts them in `packs.dir`.

The server refuses to start, and names the cause, when:

- two sources have the same type and version;
- a pack's type starts with `kilasflow.`, which is kept for built-in nodes;
- a pack's `pack.sha256` is missing or does not match `pack.json`;
- a trigger names a registration step that the server does not have;
- a `packs.visible_to` entry is malformed, or names a built-in node or one that does not exist. A
  wrong *tenant* ID is not caught, so read the scoped types in the log.

## What a node describes

A node's entry holds what the editor shows and what the server checks a workflow against:

| Part | What it holds |
| --- | --- |
| Identity | Type, version, name, description, category, icon and colour |
| Inputs and outputs | Each with a name and a kind |
| Parameters | The fields of the node's form |
| Credentials | The types the node takes |
| `unavailable` | Why this server cannot run the node, such as a missing Go toolchain |

Some nodes have inputs or outputs that depend on their settings. A Switch has one output for each
rule. The entry then lists what a new node has.

An input can also limit what connects to it. The server checks this before a workflow runs, so
an import cannot skip it:

| Key | Effect |
| --- | --- |
| `required` | Something must be connected, such as a model to an AI Agent. |
| `maxConnections` | How many connections fit. |
| `allowedNodeTypes` | Which nodes may connect. |

### Parameters

A parameter has one of fifteen kinds: `string`, `number`, `boolean`, `options`, `multiOptions`,
`collection`, `fixedCollection`, `notice`, `json`, `dateTime`, `keyValue`, `conditions`,
`assignmentCollection`, `resourceLocator` and `resourceMapper`. An unknown kind is refused.

- With `typeOptions.multipleValues`, the `default` describes **one element**. A default of `{}`
  gives an empty list whose new rows start as `{}`.
- A `resourceLocator` stores an object with an `__rl` key, as n8n does. None of its modes may be
  called `expression`.

A parameter can be hidden until another field has a certain value:

- `visibleWhen` shows it when every condition matches.
- `displayOptions` can show and hide, take several values for a field, and look at the node's
  version. `showAny` holds groups of conditions, of which one has to match in full. It replaces
  `visibleWhen` when both are set.

Conditions read the other field's default when nothing was typed. A hidden parameter is not
required. An entry of `options` takes `visibleWhen` too. That limits what the form offers, and a
stored value that is no longer offered still runs.

## Over the API

| Request | Answer |
| --- | --- |
| `GET /api/v1/node-types` | Every node this tenant may use |
| `GET /api/v1/node-types/{type}/icon` | The node's icon |
| `POST /api/v1/node-types/{type}/load-options` | The choices of a field that come from the customer's service |
| `POST /api/v1/node-types/{type}/load-schema` | The columns for a resource mapper |

[All nodes](/reference/node-catalogue/) shows the same list as a page.
