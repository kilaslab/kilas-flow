---
title: Nodes for one tenant
description: Offer a node to some customers and hide it from the others.
---

Every tenant sees every node, unless you limit it. A tenant that may not use a node does
not find it in the editor, and can't run a workflow that has it.

| You want to | Use |
| --- | --- |
| Give your own node to some customers only | [`visibleTo` in the pack](#limit-a-pack-in-its-manifest) |
| The same, without changing the pack | [`packs.visible_to` on the server](#limit-a-pack-on-the-server) |
| Hide a built-in node, such as Code or SQLite | [`nodes.deny` or `nodes.allow`](#allowing-or-denying-built-in-nodes) |
| Let a customer run commands on your server | [`nodes.grant`](#give-a-customer-execute-command) |

Each names a tenant by its id, which `POST /api/v1/tenants` returns. The owner of a new
server is in the tenant `default`.

## Limit a pack in its manifest

```json
{
  "type": "pack.acme.crm",
  "version": 1,
  "displayName": "Acme CRM",
  "category": "Acme",
  "visibleTo": ["acme"],
  "requestDefaults": { "baseURL": "https://api.acme.example" },
  "resources": [
    { "name": "contact", "operations": [{ "name": "list", "method": "GET", "url": "/contacts" }] }
  ]
}
```

The limit covers every version of the node. An empty list is refused, so leave the field
out to show the node to everybody. After you edit `pack.json`, run `nodepackgen pack -dir
./packs/acme` and restart.

## Limit a pack on the server

```yaml
packs:
  visible_to:
    - 'pack.acme.crm=acme'
```

Each entry is a node type and one tenant. In the environment, set
`KILASFLOW_PACKS_VISIBLE_TO` with commas between entries.

- Entries replace the pack's own `visibleTo`.
- It works for the packs that come with KilasFlow too.
- A trigger is a node of its own. WAHA needs `pack.waha=acme` and `pack.wahaTrigger=acme`.
- A node's form for AI agents, such as `pack.telegramTool`, always follows the node. Name
  the node, not the tool.

## Allowing or denying built-in nodes

`nodes.deny` hides built-in nodes. `nodes.allow` hides everything that is not on it:

```yaml
nodes:
  deny:
    - kilasflow.sqlite            # nobody may use SQLite
    - kilasflow.jsCode=acme       # acme may not use Code (JavaScript)
  allow:
    - kilasflow.httpRequest=trial # trial tenants may use HTTP Request only
    - kilasflow.set=trial
    - kilasflow.manual=trial
```

An entry without `=tenant` applies to everybody. In the environment these are
`KILASFLOW_NODES_DENY` and `KILASFLOW_NODES_ALLOW`.

- If any `allow` entry applies to a tenant, that tenant gets only the built-in nodes on
  its list. Without one, nothing is limited.
- `deny` wins over `allow`.
- The Error Trigger and the sub-workflow trigger (`kilasflow.errorTrigger` and
  `kilasflow.executeWorkflowTrigger`) are always there and can't be denied.
- A tool form follows its node: denying `kilasflow.gmail` hides `kilasflow.gmailTool`.

For customers you don't know, think about these nodes. **SQLite** opens files on your
server, and **PostgreSQL**, **MySQL** and **HTTP Request** connect to other machines.

### Code nodes

More than one node runs code. To take it all away, deny each of these:

| Type | What it runs |
| --- | --- |
| `kilasflow.jsCode` | JavaScript, in **Code (JavaScript)** |
| `kilasflow.codeTool` | JavaScript, in an agent's **Code Tool** |
| `kilasflow.foreignCode` | JavaScript, in an imported **Code (JavaScript or Python)** |
| `kilasflow.code` | Go, in **Code** |
| `kilasflow.sort` | A JavaScript comparator, if *Sort type* is **Code**. Denying it hides all of Sort. |

### For one tenant, without a restart

```bash
curl -X PATCH "$KILASFLOW_URL/api/v1/tenants/acme" \
  -H "Authorization: Bearer $OPERATOR_KEY" \
  -H "Content-Type: application/json" \
  -d '{"settings":{"nodes":{"deny":["kilasflow.sqlite","kilasflow.jsCode"]}}}'
```

`allow`, `deny` and `grant` are lists of node types. They are added to the server's lists,
so a tenant can't get back what `nodes.deny` hides. A list you send replaces the tenant's
old one, and `"nodes": null` removes all three. The change works within five seconds.

A wrong entry answers `422` with `tenant_settings_invalid`, and nothing changes. The error
names its place, such as `body.settings.nodes.deny[1]`.

### Give a customer Execute Command

[Execute Command](/guides/execute-command/) runs programs on your server. Only the server's
own workspace (`auth.bootstrap_tenant`) has it. An `allow` entry does not give it to anybody
else. To do that, name the tenant:

```yaml
nodes:
  grant:
    - kilasflow.executeCommand=acme
```

## What a tenant sees

The node is not in `GET /api/v1/node-types`. A workflow that has it can be saved as a draft.
Activating, publishing or running it is refused with `node.not_available`. The other codes
are `node.unknown_type`, when no such node exists, and `node.unknown_version`.

**Deactivate workflows before you take a node away.** An active one still accepts webhooks
and schedules, and each run then fails with that message. A run that is waiting fails when
it goes on.

## If something is wrong

Give every server process the same settings. A worker without them runs what the API
refuses.

The server does not start if an entry is written wrongly or names a node that does not
exist. It says which one, such as `nodes.deny[1]`. It does not check that a **tenant**
exists, so look for a typing mistake in the startup log:

```text
level=info msg="node type is scoped to tenants" type=pack.acme.crm tenants=[acme]
level=info msg="built-in node types are denied" entries="[kilasflow.jsCode=acme kilasflow.sqlite]"
```

To test a limit, use an API key of a tenant that should not see the node:

```sh
curl -s "$KILASFLOW_URL/api/v1/node-types" -H "Authorization: Bearer $TENANT_KEY" \
  | jq -r '.[].type' | grep -c '^pack\.acme\.crm$'   # 0
```

## What it does not do

- **It does not isolate the node.** A limited node runs in the same process as the others.
- **It does not hide credential types.** Every tenant sees the [types a pack
  declares](/guides/build-nodes-for-your-api/#declaring-your-own-credential-type), so keep a
  customer's name out of them.
