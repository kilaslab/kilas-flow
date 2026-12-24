---
title: Embed sessions
description: Decide what an embedded editor may do, which credentials it may use and how long it lasts.
---

An embed session is a short-lived token for the browser. Your backend asks for one with
the customer's API key, and says what the page may do with it:

```js
const session = await client.createEmbedSession({
  workflowId,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin: 'https://app.example.com'
});
```

To put the editor in a page with it, see [The embedded editor](/guides/embedding/).

## What you can set

The call is `POST /api/v1/embed-sessions`, and needs the tenant's own key. A scoped key
or another embed session cannot make one.

| Field | What it is |
| --- | --- |
| `workflowId`, `datastoreId` or `workspace` | Exactly one: a workflow, a [data table](#datastore-sessions) or a [folder of workflows](#workspace-sessions). |
| `scopes` | What the page may do. At least one [scope](#scopes). |
| `origin` | The address of your page, `scheme://host[:port]`. It must be on the server's [list](#origins-and-cors). |
| `ttlSeconds` | How long the session lasts. 15 minutes by default, [30 at most](#lifetime-and-refresh). |
| `branding` | Name, logo, colours and hidden buttons. See [Branding](/guides/white-label/). |
| `actor` | [Your user](#name-the-user), as `{ id, displayName }`. |
| `allow` | More [credentials, data tables and workflows](#confinement), or fewer node types. Not for a data table session. |
| `testRuns` | `true` makes every run the user starts a [test run](/guides/test-runs/). Workflow sessions only. |

The answer is `201` with `token`, `embedUrl`, `expiresAt`, `origin`, `scopes` and
`branding`, and `datastoreId`, `workspace` or `testRuns` if you set them. Give all of it to
your page.

## Scopes

| Scope | What it allows |
| --- | --- |
| `workflow:read` | Open the workflow, its revisions and its runs. |
| `workflow:write` | Save drafts and restore a revision. |
| `workflow:run` | Run the workflow, retry or cancel a run, and answer its chat. To run unsaved edits, the session needs `workflow:write` too. |
| `workflow:publish` | Put a chosen revision live. This switches the workflow on if it was off, but cannot switch it off. |
| `workflow:activate` | Put the latest saved revision live, and switch the workflow off. |
| `datastore:read` | Read the rows of one data table, export them, and download their files. |
| `datastore:write` | Add, change, delete and import rows, and upload files. |

Every workflow scope includes `workflow:read`, and `datastore:write` includes
`datastore:read`. Nothing else is included, so a user who can save cannot put anything
live unless you say so. A session has workflow scopes or datastore scopes, never both.

No session can import or delete a workflow, manage credentials, publish an event or read
another workflow. The [permit table](/reference/api/embed-permits/) has the answer for each
API operation.

If the workflow has an [API endpoint](/concepts/api-endpoints/), a session cannot put live
a path that takes another workflow's requests, such as `/users/me` beside `/users/:id`
(`409`). Nor can it use a path of parameters only, such as `/:a/:b` (`403`). Your own key
can do both.

## Name the user

Set `actor`, and the version history shows who saved, published or ran something, as "Ada
Lovelace (embedded)":

```js
const actor = { id: user.id, displayName: user.name };
```

- `id` has 1 to 128 letters, digits and `. _ - : @ | + / =`. Use an id that says nothing
  about the person, because anyone who can read the workflow's history can read it.
- `displayName` is optional, with at most 64 letters, digits, spaces and simple
  punctuation. Anything else answers `422`. Without it the history says "Embedded editor".
- **Give each user an `id` of their own, and keep it the same.** The user who started a chat
  in the editor is the only one who can answer [its
  questions](/concepts/chat-trigger/#in-the-embedded-editor). Two users with one `id` can
  answer each other's, and a session without an `actor` can answer none.

The API returns `actorKind` (`embed`), `actorLabel` and `actorId` on versions, publish
events and runs. KilasFlow does not check who the user is. It records what you say.

## Confinement

A user who can edit a workflow could otherwise pick any credential of the customer and send
it to a server of their own. So a session has a list of the credentials, data tables and
sub-workflows that its workflow may use. The editor's pickers show only these, and
KilasFlow checks the workflow on each save, publish, activation, restore, run and retry.

The list is made when you mint, from what the workflow uses at that moment. That is the
revision that is or was last live, or the latest draft if the workflow was never live. Its
error workflow counts too. An empty workflow has an empty list.

There are two ways to put something on it:

- **Put it in the workflow first.** Your backend creates the workflow with a node that uses
  the credential, and then mints.
- **Name it in `allow`.** The session gets what you name and what the workflow uses:

```js
const session = await client.createEmbedSession({
  workflowId,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin: 'https://app.example.com',
  allow: {
    credentials: [crmCredential.id],
    datastores: [contactsTable.id],
    workflows: 'tenant', // all of this customer's workflows
    nodeTypes: ['kilasflow.webhook', 'kilasflow.if', 'kilasflow.set', '@acme/*']
  }
});
```

- A list has at most 50 ids. An id that this customer does not have answers `404`.
- `'tenant'` allows everything of that kind, what you create later included. Only the
  tenant-wide key can use it.
- A sub-workflow runs with its own credentials and tables, so `workflows: 'tenant'` lets the
  user call on all of those.
- [Live updates](/guides/live-updates/) need `workflows: 'tenant'`, because all of this customer's
  workflows share the channels. Any other session is refused **Send Event** and the **Event stream**
  answer.
- Once a user puts a revision live that uses an allowed credential, later sessions of that
  workflow may use it without `allow`. In a workflow that was never live, a save is enough.
  If two users may use different things, give each a workflow of their own.

:::caution[Limit where a credential can be sent]
Set `allowedDomains` on each credential that a node sends. Without it, a session cannot
save or run a workflow that uses the credential in such a node. OpenAI, OpenRouter, Google,
Telegram and WAHA credentials have their domains already. [The rule in
full](/concepts/tenancy-and-embedding/#credentials-in-a-confined-callers-document).

Don't allow a connected [Supabase account](/concepts/credentials/#supabase) in a session, because it opens
all of the account's projects. Use a *Supabase* credential, which is one project's key.
:::

### Limiting which nodes the editor offers

`allow.nodeTypes` works the other way: the editor offers only the types you name, and
refuses a workflow with any other. Name exact types, or a prefix that ends in `*`, at most
100. The types that the live revision uses and the sticky note are always allowed. Without
`nodeTypes` the user gets the whole catalogue.

Use the same list in every session for a workflow. A node saved in a session with a longer
list can stay allowed in the next one.

### What no session can use

These are refused whatever you allow, even in a workflow you made yourself:

- The KilasFlow node, which reaches every workflow of the customer, and the [Coding
  Agent](/guides/coding-agent/) and [Execute Command](/guides/execute-command/), which start
  programs on the server. To offer what the KilasFlow node does, put it in a workflow of
  your own and allow that as a sub-workflow.
- An expression that picks the data table or the sub-workflow.
- The Data table node's operations that make, list, rename, clear or delete tables.

### When a save is refused

The answer is `403`, and names each node that is at fault:

```text
this embed session cannot use that workflow document: node "Collect" attaches credential cred_8f2c, which this embed session was not granted
```

Mint the next session with that id in `allow`, or put a revision live that uses it.

## Datastore sessions

A session with `datastoreId` opens one data table, as a
[grid](/guides/embedding/#show-a-data-table) or through the API. In the API a data table is
a *datastore*.

- With `datastore:read` it reads the table's definition and rows, exports CSV and downloads
  files.
- With `datastore:write` it also inserts, upserts, increments, updates and deletes rows,
  imports CSV, JSON or NDJSON, reads the import's result, and uploads or clears files.
- It cannot list, create, rename, clear or delete tables, or change their columns. Another
  table answers `404`.

## Workspace sessions

A workspace session lets the browser show the workflows of one folder, and add to it. A
folder is one [metadata](/guides/embedding/#put-your-own-labels-on-a-workflow) key with one
exact value:

```js
const session = await client.createEmbedSession({
  workspace: { key: 'folder', value: customer.folderId },
  scopes: ['workflow:read', 'workflow:write'],
  origin: 'https://app.example.com',
  allow: { nodeTypes: customerNodeTypes } // the same list as in the editor's sessions
});

// In the page:
const workflows = await fetch(`${baseUrl}/api/v1/workflows`, {
  headers: { 'X-KilasFlow-Embed': session.token }
}).then((response) => response.json());
```

| Operation | Scope |
| --- | --- |
| `GET /workflows` | `workflow:read` |
| `GET /workflows/{id}` | `workflow:read` |
| `POST /workflows` | `workflow:write` |
| `POST /workflows/{id}/duplicate` | `workflow:write` |

Everything else answers `403`, and a mint with any other scope answers `422`. A workflow
outside the folder answers `404`.

- **It has no editor.** `embedUrl` is empty. To open a workflow, mint a session with its
  `workflowId`.
- **KilasFlow files new workflows in the folder.** A create with `metadata` of its own
  answers `403`, and so does a `?metadata=` filter. `?tag=` works.
- **A copy keeps only the folder's label.** Your other metadata is not copied, and the
  browser never sees any.
- **A new workflow may use only what `allow` names.** Without `allow` that is no credential,
  no data table and no sub-workflow, but every node type.

## Lifetime and refresh

A session lasts 15 minutes. Ask for another time with `ttlSeconds`, up to 30 minutes. A
longer one is cut to 30 without an error, so read `expiresAt` in the answer. The operator
changes the default with `embed.session_ttl`, between 1 second and 30 minutes.

You cannot extend a session. Mint a new one, and check again that the user may open the
workflow. The [SDK](/guides/embedding/#mount-the-editor) tells your page 60
seconds before the end, and `setSession` swaps the new one in without a reload. If your
page calls the API itself, mint the next one shortly before `expiresAt`.

After that time, every request answers `401` with `The embed session is not valid.`

## Origins and CORS

The operator lists the sites that may use KilasFlow in the browser in
`KILASFLOW_EMBED_ALLOWED_ORIGINS`. Each entry is one exact origin, such as
`https://app.example.com`, with no wildcard. `http://localhost:3000` and
`http://127.0.0.1:3000` are two. With an empty list, embedding is off.

| What you see | Cause |
| --- | --- |
| The iframe stays blank | The page's origin is not on the list. |
| Minting answers `422`, `origin "…" is not in this deployment's embed allowlist` | The session's `origin` is not on the list. |
| A request answers `403`, `This embed session is not allowed from that origin.` | The page is not at the session's `origin`, or [the public URL](/guides/embedding/#operator-checklist) is not set. |
| A CORS error, and nothing in the server's log | The page calls the API and its origin is not on the list. A browser remembers the old answer for up to ten minutes. |
| `503` | The server has no `KILASFLOW_EMBED_SIGNING_KEY`. |

To call the API from your page, send the token as `X-KilasFlow-Embed: <token>` or
`Authorization: Bearer <token>`. Cookies are never accepted across origins. Your script can
read the response headers `X-Request-ID`, `X-Next-Cursor`, `Idempotent-Replayed` and
`Retry-After`.

`EventSource` cannot send a header, so your backend mints a [stream
ticket](/guides/sdk/#watching-a-run-stream-tickets) for it.

A program outside a browser can leave the `Origin` header off, and then only the token
protects the session. Treat a token as a secret until it ends.
