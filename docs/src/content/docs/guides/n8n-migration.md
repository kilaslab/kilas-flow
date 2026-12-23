---
title: Import from n8n
description: "What happens to an n8n workflow when you import it: what carries over, what doesn’t, and how to fix the rest."
---

You can give KilasFlow an n8n workflow export, and it turns it into a KilasFlow
workflow. Most common nodes come across. Some come across with a difference, and
some don't come across at all.

With each import you get a **report** that lists what changed or was left out.
Working through that list is the real job. Fix the items marked **blocking**
before you activate the workflow.

- **A node KilasFlow doesn't have** becomes a placeholder. It keeps the original
  node whole, so nothing is lost, but the workflow can't run until you replace
  it. The importer never swaps in a similar node by guessing.
- **Secrets never come across**, because n8n leaves them out of its export. You
  create each credential again and attach it to its node.

To import one now, go to [the migration, step by
step](#the-migration-step-by-step).

## The migration, step by step

### 1. Export from n8n

Use n8n's own workflow export. The importer reads the standard document: `name`,
`nodes`, `connections`, `tags`, plus `settings`, `pinData`, `meta` and
`staticData` (the tags and `pinData` are kept; see
[Document-level elements](#document-level-elements)). There is no KilasFlow-specific export
format and nothing to install on the n8n side.

:::caution[Two nodes with the same name cannot be imported]
n8n keys its connections by node **name**, not by id, so two nodes sharing a
name make the graph ambiguous. The importer refuses the whole file rather than
importing something that routes wrongly. Rename one of them in n8n and export
again.
:::

### 2. Import

```bash
curl -sS -X POST https://your-host/api/v1/workflows/import \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H 'Content-Type: application/json' \
  -d "$(jq -n --slurpfile wf ./my-workflow.json \
        '{format:"n8n", workflow:$wf[0], name:"My workflow (imported)"}')"
```

The workflow is saved through the ordinary draft path: the same validation, the
same revision history, no import-specific write route. A malformed file comes
back as `422` with the exact reason. Anything else comes back as `201` with a
`Location` header and this body:

```json
{
  "workflow": { "id": "wf_01J…", "name": "My workflow (imported)", "…": "…" },
  "unsupported": [
    {
      "severity": "blocking",
      "nodeName": "Send message",
      "nodeId": "n8n-node-0a1b2c3d",
      "type": "@devlikeapro/n8n-nodes-waha.WAHA",
      "typeVersion": 202502,
      "field": "credentials",
      "reason": "this node used wahaApi \"WAHA account\" in n8n. Credential identifiers belong to the instance they came from, so the node was imported unbound: create a KilasFlow \"WAHA\" credential (type wahaApi) and attach it before activating."
    },
    {
      "severity": "dropped",
      "field": "pinData",
      "nodeName": "Renamed in this workflow",
      "reason": "the workflow pins data for \"Renamed in this workflow\", which is not a node in this workflow; the pin was not carried"
    }
  ],
  "webhooks": [
    {
      "nodeId": "n8n-node-4e5f6a7b",
      "method": "POST",
      "path": "waha-trigger",
      "url": "/webhook/9f2c1ae0b41d6c8e5a7f30b2d4e19c86"
    }
  ]
}
```

The report is part of a **success** response, not an error. An import that
carried most of a workflow and named the rest is far more useful than one that
refused the whole file over a single node.

**Workflows that call other workflows.** An Execute Workflow node or an AI
workflow tool names its sub-workflow by its n8n workflow ID, which means
nothing on this server, so on its own each such call imports with a blocking
`workflowId` entry. To move a set of workflows together, import each
sub-workflow first, note the `workflow.id` it was given, and import the caller
with `workflowIds`, a map from n8n workflow IDs to those KilasFlow IDs:

```bash
curl -sS -X POST https://your-host/api/v1/workflows/import \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H 'Content-Type: application/json' \
  -d "$(jq -n --slurpfile wf ./caller.json \
        '{format:"n8n", workflow:$wf[0], workflowIds:{"aBc123XyZ":"wf_01J…"}}')"
```

A call that names a mapped ID, picked by ID, from n8n's list or as an n8n
workflow URL, imports calling the KilasFlow workflow, and its entry goes. An
ID the map leaves out keeps its entry, and `{{ $workflow.id }}` needs no map.
Every KilasFlow workflow in the map must exist in your workspace, or the
import answers `422` and saves nothing. A sub-workflow typed into the node as
JSON, or read from a file or a URL, still imports blocked: save it as a
workflow and point the node at it. `POST /api/v1/workflows/convert` takes the
same map, and its `workflowReferences` lists the n8n workflow IDs a document
calls, each with the nodes that call it and the KilasFlow workflow the map
sends it to, so you can see what to map before you import.

In the dashboard, **Import n8n** does this for you. Once you choose a file,
enter a URL or paste the export, the dialog previews it and, under **Called
workflows**, lists each n8n workflow ID it calls with the nodes that call it.
Pick the KilasFlow workflow that replaces each one (import the sub-workflows
first, so they are there to pick); the preview runs again with your map and
says whether each call is now mapped or still blocked by something else, and
**Import workflow** sends the map as `workflowIds`. An ID left on *Not mapped*
imports blocked as above. One import maps at most 200 IDs.

**Pasting instead of importing.** Nodes copied on an n8n canvas can be pasted
straight onto a KilasFlow canvas. The editor sends them to
`POST /api/v1/workflows/convert`, which runs the importer described here and
saves nothing, so a paste arrives exactly as an import would make it: mapped
node types, `=` values as expressions, placeholders for what has no
equivalent. The same report opens from the status line under "View paste
report". It leaves out n8n's instance metadata, because the workflow you paste
into keeps its own settings. The pasted nodes are part of your unsaved draft
until you save.

### 3. Read the diagnostics

Sort by severity and start at the top:

```bash
… | jq '.unsupported | group_by(.severity) | map({severity: .[0].severity, count: length})'
```

Each `blocking` entry names the node to open. Work through all of them, and don't
take a successful activation as proof that you did. Activation checks the
workflow as it now stands and never reads the report, so it can't see an entry
about something the import left out, or an ID that only fails when the node
runs. A Rename Keys node whose regular expressions were not carried, a Data
table node that still names n8n's table and an HTTP Request node with no
credential all activate.

A mapped node set to a resource or operation that KilasFlow doesn't have is
always blocking, and the workflow can't be activated until you replace it. It
never imports as another operation.

### 4. Recreate credentials

**Credentials are never carried, and this is deliberate.** An n8n credential
reference is `{id, name}` scoped to the instance it came from: the id names a
row in somebody else's database and means nothing here. Carrying it would leave
a node that looks configured and fails at run time, which is the worst of both
outcomes.

So the reference is dropped and the node arrives visibly unbound, but not
silently. The diagnostic names the credential **type** and the **name** the
workflow was authored against, so you know what to create:

> this node used postgres "Production DB", wahaApi "WAHA account" in n8n.
> Credential identifiers belong to the instance they came from, so the node was
> imported unbound: create a KilasFlow "PostgreSQL" credential (type postgres)
> and attach it; create a KilasFlow "WAHA" credential (type wahaApi) and attach
> it before activating.

A type n8n has and KilasFlow does not is named as such ("KilasFlow has no
`groqApi` credential type"), so you know to pick another way in rather
than look for it in the type list.

Create the equivalent credential in KilasFlow and attach it to the node. In
practice this is the single largest category of blocking diagnostics on a real
import, and there is no way around it: the secrets were never in the export
file in the first place.

The editor does this from the report itself. Open **Import report** in the
editor's toolbar (or the paste report, for nodes pasted from n8n): an entry
about a missing credential has **Attach credential**, which lists this
workspace's credentials of the type the importer named, and offers the same
**New … credential** form a node's own credential picker opens. The pick goes
on every node the entry names, exactly as picking it in each node's picker
would, and the entry then reads as resolved; save the workflow to keep it. The
API carries the same list as `credentialTypes` on the import issue, so a
client of its own can offer the same choice.

### 5. Re-point your webhooks

**Every webhook URL changes, and nothing outside KilasFlow will find out unless
you tell it.**

n8n mints its own route and stores it as an opaque `webhookId`, so an imported
trigger carries no path at all. A trigger with no path binds no route,
which means the workflow activates and receives nothing. The importer therefore
invents a label from the node's own name, slug-cased, and reports it as
`dropped` because a value you did not write should never appear in your workflow
silently. Rename the label freely; it is only a label.

The public URL is a separate thing: a route of sixteen random bytes, minted per
tenant, per workflow, per trigger node, and returned in the import response's
`webhooks` array. Prefix it with your host and that is the address to configure
in the sending system:

```
https://your-host/webhook/9f2c1ae0b41d6c8e5a7f30b2d4e19c86
```

Two properties of that route are worth understanding, because they explain why
the template's original path could not simply be reused:

**It is opaque, so it is not guessable.** A webhook endpoint is very often
unauthenticated, and an unguessable route is a real defence for one.

**It is per tenant and per workflow, so templates do not collide.** An n8n
template ships a hardcoded path. Importing the same template twice (for a
second client, say) would have both workflows claiming the same endpoint, and
the second activation would fail. Keeping the template's path as a display
label and routing on a minted route means both imports keep the path they came
with and neither collides. Within one tenant the old rule still holds: two
active workflows cannot claim the same label.

The route is minted the first time it is needed and reused forever after.
That is at import, which is why the URL is already in the import response.
Deactivating and reactivating a workflow does **not** change its URL, because a
route minted per activation would break every sender already configured against
it. The address does not *answer*, though, until the workflow is active: the
routable binding is created inside the activation transaction, so there is no
window in which a workflow is active but unroutable, or routable but inactive.

:::tip[Import each source instance into its own tenant]
Because webhook labels are unique per tenant and routes are globally unique and
opaque, an agency migrating several clients off separate n8n instances should
give each client its own KilasFlow tenant. The same template then imports
cleanly for every one of them, each with its own distinct URL, with no renaming
and no collisions. See [Embedding and multi-tenancy](/guides/embedding/).
:::

### 6. Activate and verify

Activation compiles the workflow. A placeholder, a setting its node refuses or a
missing required credential fails the compilation, which names the node. For an
unsupported placeholder it reports:

> this node was imported from n8n-nodes-base.twitter, which KilasFlow does not
> support. Replace it before activating or running this workflow

Once it activates, run it once by hand before pointing live traffic at it. The
diagnostics tell you what crossed and what did not. What they cannot tell you is
whether a `lossy` difference matters to the nodes downstream of it. A query
replacement re-bound as separate values is fine unless one of them contained a
comma, and an error workflow carried as the workflow id it named only resolves if
that workflow was imported here as well.

## Before you start: what carries

The advertised subset is a hand-written list rather than a pattern match,
because an interoperability claim is only meaningful if the exact set is
written down and testable. It is not one to one: two n8n type strings map onto
each WAHA node, for reasons given below, several chat model nodes become one
OpenAI-compatible model, the n8n Code node maps onto one of two KilasFlow nodes
depending on its language, and the Item Lists node maps per operation onto the
native node that does that work.

The tables below name every n8n type that imports. Where a row or its section
names versions, those are the ones read as described; a type with no version
beside it imports from whichever version it was saved at.

:::note[Get the list from your own instance rather than from this page]
Every export response carries the live list in its `supportedMappings` field,
and a test pins that list exactly, so the code cannot add or remove a pair
without something going red. If this page and your instance disagree, your
instance is right.

```bash
curl -s -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  "https://your-host/api/v1/workflows/$ID/export?format=n8n" \
  | jq -r '.supportedMappings[]'
```
:::

### Triggers

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.manualTrigger` | `kilasflow.manual` |
| `n8n-nodes-base.webhook` | `kilasflow.webhook` |
| `n8n-nodes-base.scheduleTrigger` | `kilasflow.schedule` |
| `n8n-nodes-base.cron` (legacy) | `kilasflow.schedule` |
| `n8n-nodes-base.interval` (legacy) | `kilasflow.schedule` |
| `n8n-nodes-base.executeWorkflowTrigger` | `kilasflow.executeWorkflowTrigger` |
| `n8n-nodes-base.telegramTrigger` | `kilasflow.telegramTrigger` |
| `n8n-nodes-base.slackTrigger` | `kilasflow.slackTrigger` |
| `n8n-nodes-base.whatsAppTrigger` | `kilasflow.whatsAppTrigger` |
| `n8n-nodes-base.googleCalendarTrigger` | `kilasflow.googleCalendarTrigger` |
| `@n8n/n8n-nodes-langchain.mcpTrigger` | `kilasflow.mcpTrigger` |
| `@n8n/n8n-nodes-langchain.chatTrigger` | `kilasflow.chatTrigger` |
| `@n8n/n8n-nodes-langchain.chat` (Respond to Chat, not a trigger; listed beside its chat) | `kilasflow.respondToChat` |
| `@devlikeapro/n8n-nodes-waha.wahaTrigger` | `pack.wahaTrigger` |
| `n8n-nodes-waha.wahaTrigger` | `pack.wahaTrigger` |
| `n8n-nodes-base.formTrigger` | `kilasflow.formTrigger` |
| `@n8n/n8n-nodes-base.formTrigger` (import only) | `kilasflow.formTrigger` |
| `n8n-nodes-base.errorTrigger` | `kilasflow.errorTrigger` |
| `n8n-nodes-base.emailReadImap` | `kilasflow.emailReadImap` |
| `n8n-nodes-base.rssFeedReadTrigger` (1) | `kilasflow.rssFeedReadTrigger` |
| `n8n-nodes-base.rabbitmqTrigger` | `kilasflow.rabbitmqTrigger` |
| `n8n-nodes-base.gmailTrigger` | `kilasflow.gmailTrigger` |
| `n8n-nodes-base.googleDriveTrigger` | `kilasflow.googleDriveTrigger` |
| `n8n-nodes-base.googleSheetsTrigger` (1) | `kilasflow.googleSheetsTrigger` |
| `n8n-nodes-base.kafkaTrigger` (1 to 2) | `kilasflow.kafkaTrigger` |

An MCP Server Trigger keeps its path, its authentication (none, bearer or
header) and its attached tools, and exports back at n8n version 2. Its credential
is re-bound like any other. Before version 2 n8n's trigger served the legacy SSE
transport at `<path>/sse`; this server speaks Streamable HTTP only, at the
trigger's own URL, and an import from those versions says so. A tool that
fails tells the MCP client `The tool failed.` and the execution's id, where
n8n's sends the failure's own text; the text is on the execution. See
[MCP Server Trigger](/concepts/webhooks/#mcp-server-trigger).

A Chat Trigger carries its chat, whichever of n8n's versions (1 to 1.5) it was
written at: public or not, hosted page or embedded widget, authentication,
opening messages and every option, under n8n's own keys. Where the export left
a setting out because it held n8n's default, the import writes the value the
chat ran with, including the response mode: streaming for a chat offered in
n8n's Chat Hub, at every version, answering when the last node finishes
otherwise. A hosted page left at n8n's opening greeting opens with KilasFlow's
default one, since the page shows none without it. What changes on the way is
named in the report:

- `n8nUserAuth` becomes `kilasflowUserAuth`, which admits people signed in to
  the workflow's workspace and embed sessions allowed to run it. n8n's
  execute-permission check (`requireExecuteAccess`) and identity source
  (`trustedSource`) have no counterpart, so any signed-in member of the
  workspace can chat. A signed-in member is on the trigger item as
  `user: {id, email}` here, whatever `includeUserInOutput` said (n8n's default
  was off before version 1.5), and without the `firstName` and `lastName` n8n
  adds; an embed session's message carries no `user`.
- Basic auth keeps its mode; the `httpBasicAuth` credential is re-bound like
  any other. So is the credential of a chat whose `authentication` is an
  expression, since the expression may pick basic auth.
- A private chat's authentication is not carried, because n8n never asks a
  private chat's visitors to sign in. An `httpBasicAuth` credential is left
  behind with nothing to attach wherever n8n did not use it: on a private chat,
  and on a public chat whose authentication is `none` or `n8nUserAuth`.
- A memory wired into the trigger stays wired when the chat is public and shows
  earlier messages from memory, and when the `options` are one expression,
  since whether the chat reads it is then unknown. Anywhere else n8n gave the
  trigger no Memory input, so the edge did nothing there and is not carried,
  and a private chat's `loadPreviousSession: memory` is not carried either.
- `responseNodes` is kept, and the chat's Respond to Chat nodes
  (`@n8n/n8n-nodes-langchain.chat`, versions 1 to 1.3) import onto
  `kilasflow.respondToChat` under n8n's keys: `message`, its expressions
  included, and `options.memoryConnection` with the Memory edge it gives the
  node. Whether a node waits is written as `operation`, read from the key its
  version read: version 1 reads `waitUserReply`, which n8n leaves out of the
  export when it holds its default, true, so such a node waits
  (`sendAndWait`); 1.1 onwards read `operation`, `send` when left out. The key
  the version ignored is not carried. A node with no `message` is reported as
  blocking, as is `options` (or `options.memoryConnection`) given as one
  expression: whether the node has a Memory input is then unknown, so a
  wired memory is kept and the node is refused until the option is set. The
  report names what differs:
  - `options.limitWaitTime` is carried, and at the limit the run goes on with
    the node's items, as in n8n. A wait here lasts 7 days at most, so a longer
    interval is set to 7 days and reported. A time written with no offset, which
    n8n reads in the workflow's timezone, is read as UTC here and reported, and so
    is a time more than 7 days after the import: until it is 7 days away, a run
    fails at the node before it asks. An interval of 0, and a specified time left
    empty, unreadable or already past, are reported as blocking. A wait
    with no limit is reported too: here it lasts 24 hours, and the run then
    fails. Only a free-text reply is waited for: a `responseType` of
    `approval` or a form is carried, reported as blocking, and refused when
    the workflow is saved.
  - n8n's node also added the visitor's reply to the memory as their turn;
    here only the message sent is added.
  - Version 1.1 put the reply under `data` (`$json.data.chatInput`); here it is
    at the top of the item, as from 1.2. Version 1.3 passes on the chat's
    message after sending rather than the node's items; here the items pass
    on, as in 1.0 to 1.2. Both are reported only where a step reads the
    node's output.
  - `options.autoSaveHighlightedData` is not carried, and a memory wired to a
    node whose message does not go to memory did nothing in n8n and is not
    carried either.
- Respond to Chat as an agent's tool (`@n8n/n8n-nodes-langchain.chatTool`)
  has no counterpart: it imports as the placeholder, with a sentence on having
  the agent put the message in its answer instead.
- An expression in a chat setting, or in place of the whole `options`, is
  carried and reported as blocking, because the chat reads its settings before
  any run exists to evaluate one. A value the chat does not accept, such as a
  `public` of `"true"` or a response mode n8n's chat does not have, is carried
  and reported as blocking the same way. A `public` that is an expression keeps
  the settings n8n reads only for a public chat, its memory edge included, and
  a hosted page gets the default greeting a public one would. `options` that
  are one expression show in the editor as unreadable: clear the trigger's
  Options field and add each option again as a fixed value.
- n8n Chat Hub's settings (`availableInChat`, `agentName`, `agentDescription`,
  `agentIcon`, `suggestedPrompts`, in one note) and
  `options.autoSaveHighlightedData` are not carried. A message's files are
  named `data0`, `data1`, … here, whatever `options.binaryPropertyName` named
  them in n8n, an expression included.
- A hosted page whose title, subtitle, placeholder, welcome button or opening
  messages were left at n8n's default shows KilasFlow's own default wording.

The chat's address is a route KilasFlow mints on activation, so a public chat's
address does not carry: every page that embeds the chat and every link shared
to it must be updated to the new one. Export writes the settings back under
n8n's keys, at the version the chat came from, or for a chat written here at the
oldest version with its response mode (1.2 for a public stream, 1.3 for a
private one or for `responseNodes`). A private chat is written without its
authentication, the hosted page's options, `allowedOrigins`,
`loadPreviousSession`, a Respond to Webhook answer and a memory wired into the
trigger, which no version of n8n's private chat has; each is named in the
export report. Its `lastNode` response mode is n8n's private default and is
not written. A chat whose `public` is an expression is written with everything,
as one that may be public. A Respond to Chat node goes back at the version it
came from, at 1 only while it keeps that version's `waitUserReply` alone, and at
1.2 when written here or imported from 1, since 1.2's reply and passed-on items
are what this server's node does (and, for a free-text reply, 1.0's); a waiting
node goes back with its `options.limitWaitTime`; one with none is written with
no time limit, n8n's default, and the export report says so, as it does for a node kept at 1.1 that waits or at 1.3 that only sends. See
[Chat Trigger](/concepts/chat-trigger/#moving-from-n8n).

The legacy Cron and Interval triggers map onto Schedule Trigger, which is what
n8n replaced them with. A Cron node's trigger times translate one mode to one
rule interval, applying n8n's own defaults; a custom expression crosses as
itself, seconds field included. One difference is named on import: n8n offset
each non-custom time by a randomly chosen second, where the imported schedule
fires exactly on the calendar. Both import only: the trigger exports back as
a Schedule Trigger.

A polling trigger keeps its Poll Times, every mode and every rule of them, and
goes back with them. See [when a trigger
looks](/concepts/webhooks/#triggers-that-look-for-something-new).

The other triggers in the table carry their settings under n8n's names. What
differs:

- **Error Trigger** starts the workflow that another one names as its
  [error workflow](/guides/get-notified/#an-error-workflow-that-calls-your-backend).
  Import the error workflow too, and set the ID it got here on the workflows
  that name it.
- **Email Trigger (IMAP)** emits each mail once, tracked by its UID. Attachments
  are not stored: the *resolved* format becomes *simple* (headers, text and
  HTML), and Download Attachments is dropped. Custom search rules
  (`customEmailConfig`) are dropped too, so filter after the trigger.
- **RSS Feed Trigger** always checks the feed server's certificate, so
  `ignoreSSL` is dropped.
- **RabbitMQ Trigger** takes a message off the queue once its run is stored, and
  imports if it is set to delete messages *Immediately*, n8n's default. It stays
  an unsupported placeholder, with the reason, if it deletes them when the run
  ends or later in the workflow, limits how many run at once, reads the content as
  binary, or binds the queue to an exchange. The queue must exist, or turn on
  Create Queue If Missing. See [Message queues](/guides/message-queues/).
- **Google Sheets Trigger** keeps no earlier copy of a row. A trigger that asked
  for the old version of an updated row, or for both, emits the new one only.
- **Kafka Trigger** commits an offset once the message's run is stored, and
  never waits for the run to end, which most versions of n8n's do. The import
  says so. Read Messages From Beginning stays off unless the export names it,
  though n8n's form shows it as on: n8n leaves it off then too. A trigger that
  commits only for certain outcomes of a run, uses a schema registry, or sets
  another option than Read Messages From Beginning, JSON Parse Message, Only
  Message and Return Headers imports as a placeholder that names it. The consumer
  group goes on where it was: switch the workflow off in n8n first, or both share
  the messages. See [Message queues](/guides/message-queues/#kafka-trigger).

### Core and flow control

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.set` | `kilasflow.set` |
| `n8n-nodes-base.if` | `kilasflow.if` |
| `n8n-nodes-base.switch` | `kilasflow.switch` |
| `n8n-nodes-base.filter` | `kilasflow.filter` |
| `n8n-nodes-base.limit` | `kilasflow.limit` |
| `n8n-nodes-base.merge` | `kilasflow.merge` |
| `n8n-nodes-base.noOp` | `kilasflow.noOp` |
| `n8n-nodes-base.splitInBatches` | `kilasflow.loop` |
| `n8n-nodes-base.wait` | `kilasflow.wait` |
| `n8n-nodes-base.form` | `kilasflow.form` |
| `n8n-nodes-base.dateTime` | `kilasflow.dateTime` |
| `n8n-nodes-base.executeWorkflow` | `kilasflow.executeWorkflow` |
| `n8n-nodes-base.stopAndError` | `kilasflow.stopAndError` |
| `n8n-nodes-base.stickyNote` | `kilasflow.stickyNote` |
| `n8n-nodes-base.executionData` | `kilasflow.executionData` |
| `n8n-nodes-base.n8n` | `kilasflow.kilasflow` |

A Merge that appends (n8n's default mode) and declares more inputs than are
connected imports with the unconnected inputs removed and the connected ones
renumbered in their original order, with one `lossy` note naming them: an
empty input adds nothing to an append, and KilasFlow requires every declared
input to be connected. In any other mode an input's number matters (the branch
to keep, a join's sides), so an unconnected input there is still reported.
SQL Query and version 1's Pass-through and Wait modes are **blocking**. A join
that matches two differently named fields matches on the first name in both
inputs, with a `lossy` note: rename one of the fields before the Merge.

A Switch in Expression mode arrives with no rules and has to be rebuilt with
them; the workflow doesn't activate until it is.

An Execute Workflow node arrives **blocking** until its workflow is
[mapped or picked](#2-import). Its input fields carry, and so does the choice to
run once for each item. With *Wait For Sub-Workflow Completion* off it imports as
*Start it in the background and continue at once* (see
[Sub-workflows](/concepts/execution-model/#sub-workflows)).

A Stop and Error node carries its message. One that throws an error **object**
imports **blocking** on its message and without the object: write a message, or
put the JSON in Error Object.

Split In Batches (Loop Over Items) imports onto the loop node at every
version. Version 3 already has the loop's two outputs, `done` and `loop`.
Versions 1 and 2 have one output that hands out the next batch each time the
node runs; it is wired to `loop`, so a body that leads back into the node runs
once per batch, and the run of that branch ends after the last batch, as in
n8n. `batchSize` carries. A version 1 or 2 loop whose context another node
reads (`noItemsLeft`, `currentRunIndex` or `maxRunIndex`, usually an If that
leaves the loop once `noItemsLeft` is true) is **blocking**, with the readers
named: the loop keeps no such context, and its `done` output carries every
batch's body output, where n8n's If handed its true branch the last batch's
only, so no rewiring would run the same. Connect `done` to what the If's true
branch reached, delete the If, and check the nodes after it.

### Execution Data

n8n's Execution Data node ("save custom execution data", versions 1 and 1.1)
imports onto `kilasflow.executionData` with its `dataToSave` rows as they are,
expressions included, and exports back as n8n's node at the version it was
authored at (1 for a node authored here). Its one operation, `save`, is what
the KilasFlow node does, so the node has no operation field; a node naming any
other operation imports as an unsupported placeholder. The saved pairs show on
the run and filter the executions list and `GET /executions?customData=key=value`,
as [the execution model](/concepts/execution-model/#custom-execution-data)
describes. The limits are n8n's (10 pairs, 50-character keys of letters, digits
and `_`, 255-character values), with two differences: an eleventh key or a key
an expression resolves to something invalid fails the node, where n8n dropped
or cut it silently, and `$execution.customData` cannot be read back inside the
run.

### KilasFlow (n8n's "n8n" node)

n8n's n8n node (version 1, its only version) calls an n8n instance's public
API with an `n8nApi` credential. It imports onto `kilasflow.kilasflow`, which
does the same work on **the workspace the workflow is imported into** (the
tenant it belongs to), through the server's own stores and activation path. It
makes no HTTP request and takes no credential, so the `n8nApi` credential is
left behind with a `lossy` note rather than a blocking one, and each request
option a user set (timeout, proxy, batching) is reported as `dropped`.

| Runs | Refused at import (placeholder, `blocking`) |
| --- | --- |
| Workflow: Get Many (filters: active or inactive, every one of a comma-separated list of tags, a name the workflow's contains, ignoring case), Get, Activate, Deactivate. Execution: Get Many (filters: workflow, status), Get, Delete. Include Execution Details on an execution read. | Workflow Create, Update, Delete and Get Version. The Audit, Credential, Project and User resources. A workflow listing filtered by project. Activate with a chosen version, name or description. A resource or operation chosen by expression. A parameter the node does not read. A version other than 1. |

The parameter names are n8n's, with two changes: the execution option n8n
stores as `activeWorkflows` (labelled Include Execution Details) is
`includeData`, and an execution listing's workflow filter is a plain workflow
ID. A workflow listing with no Return All imports with Return All on, as n8n
lists every workflow by default; this node's own default is a limit of 100.
Return All stops at 1,000 matches and fails the node beyond that, so narrow the
filters or set a limit; a Limit is at most 250, as in n8n.

A workflow named by its n8n ID (in the Workflow field, or an execution
listing's workflow filter) imports **blocking**, as a sub-workflow call does:
that ID names a workflow on the n8n instance. Map it when importing
(`workflowIds`, which lists these references beside the sub-workflow calls) or
set the KilasFlow workflow afterwards. `={{ $workflow.id }}`, the workflow
itself, carries across as it is.

The output is this server's own objects, which the import notes as `lossy`: a
workflow's tags are names, its nodes and connections are a KilasFlow document,
and an execution's `status` reads `succeeded`, `failed`, `waiting`, `running`,
`queued` or `cancelled` where n8n's read `success` or `error`, with the run's
input, output and node runs under `data` when Include Execution Details is on.
Check the expressions that read it.

What the node will not do, and why:

- **No workflow create, update or delete.** A run has no caller behind it, so
  a document a workflow wrote would skip the checks the API makes of whoever
  saves one (an embed session's or an agent token's confinement), and deleting
  a workflow is the tenant-wide key's alone. Create and change workflows
  through the API or by importing them.
- **Another workspace is unreachable.** The runtime binds the node to the
  run's own tenant before the node sees it; an ID from another tenant reads as
  one that does not exist.
- **Activation is the API's.** Activate and Deactivate run the same checks and
  trigger registration as `POST /workflows/{id}/activate` and `/deactivate`,
  and the workflow's publish history names the run that did it. A run that
  deactivates its own workflow finishes: it keeps the revision it started
  with, and only new runs stop.
- **Delete is the API's.** Only a finished execution (succeeded, failed or
  cancelled) is deleted, with its stored files; the run's own execution, and
  any run waiting on it, is still running and is refused.
- **Confined callers.** An embed session, and an agent token bound to one
  workflow, cannot save or run a workflow that holds the node at all, not
  even one the owner published, because it reaches every workflow of the
  workspace. A tenant-wide agent token may use it to read, but not to
  activate, deactivate or delete, or with an operation chosen by expression.
  To give an embedded workflow this power, put the node in a workflow of your
  own and grant that workflow to the session as a sub-workflow.

### Respond to Webhook

Every `respondWith` mode imports except `jwt`, which is blocking: sign the token
with a [JWT node](/guides/sign-up-and-log-in/#log-in) before this one and
respond with text. **Binary File** (`respondWith: binary`) answers the caller with a
file from the first item. `responseDataSource: automatic`, n8n's default, sends
the item's only file, or the one under `data` when it carries several, and
fails the run rather than guess when none of them is `data`; `set` sends the
binary property named by `inputFieldName` (default `data`). The file's type and
name become `Content-Type` and `Content-Disposition: attachment` unless the
node's own headers set them; a file without a name is still sent as an
attachment. The bytes are streamed from the binary store, so binary storage
(`binary.root`) has to be configured, on storage shared by the API and worker
processes when they run apart; without it the run fails with an error naming
the setting. A file the run did not store itself, such as
one from pinned data, fails the run too.

### Forms

A Form Trigger followed by n8n's Form node ("Next Form Page" and "Form
Ending") imports as one multi-page form: the trigger serves the first page,
each Form page suspends the run until its page is submitted, and the ending is
the last screen. One browser walks every page of one execution, and the
submissions are each page's output, as in n8n. The Form node exports back at
typeVersion 1. What differs:

- **Custom HTML is shown as text.** A field of type Custom HTML keeps its
  content, but the page shows its text only: tags are removed, the contents of
  `script` and `style` elements are dropped, and what is left is escaped. A
  hosted form is served from this instance's own origin, so author markup on it
  would be stored cross-site scripting; sanitising markup is a moving target,
  and plain text is not. The import names this as lossy on the field.
- **Custom CSS is dropped.** Hosted pages are styled by the server alone, under
  a policy that loads nothing but their own stylesheet. The import names it.
- **A file field takes one file of any type.** n8n's `acceptFileTypes` and
  `multipleFiles` are not carried, and the import names each one it drops, as
  it does any other field setting it does not read; check an upload's type in
  the workflow. The whole submission is bounded by `webhook.max_body_bytes`.
- **An ending that returns a file is refused.** `respondWith: returnBinary`
  is blocking on import; show a completion screen instead.
- **A redirect ending follows only an absolute http or https address.**
  Anything else (a relative path, `javascript:`) is refused when the node is
  saved, or shows the completion screen if an expression resolves to it.
- **Hidden fields and multi-select dropdowns carry.** A hidden field's
  `fieldName` becomes its label here and goes back as `fieldName` on export.
  On a Form page or a form Wait the submission carries the value the run
  rendered, not whatever the browser posted back, so a person cannot change it.

A Wait set to resume on a form now renders the fields it declares at
`$execution.resumeFormUrl`, and the submission becomes its output items. A
Form Trigger followed by such a Wait sends the person on to it, as n8n's does. A form
Wait that declares no fields still resumes on the approval page, and the
import says so.

### Data shaping

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.aggregate` | `kilasflow.aggregate` |
| `n8n-nodes-base.splitOut` | `kilasflow.splitOut` |
| `n8n-nodes-base.sort` | `kilasflow.sort` |
| `n8n-nodes-base.summarize` | `kilasflow.summarize` |
| `n8n-nodes-base.removeDuplicates` | `kilasflow.removeDuplicates` |
| `n8n-nodes-base.renameKeys` | `kilasflow.renameKeys` |
| `n8n-nodes-base.compareDatasets` | `kilasflow.compareDatasets` |
| `n8n-nodes-base.itemLists` (legacy) | per operation: `kilasflow.aggregate`, `kilasflow.splitOut`, `kilasflow.sort`, `kilasflow.limit`, `kilasflow.removeDuplicates`, `kilasflow.summarize` |

The Item Lists node's selector decides: its concatenate operation (spelled
`aggregateItems` in v1 and `concatenateItems` from v3) is Aggregate, split out
is Split Out, and sort, limit, remove duplicates and summarize are themselves.
An operation with no mapping (the old append family) imports as a placeholder
that names the closest native node as its suggested replacement. The node imports only: it exports
as the standalone node it became.

Remove Duplicates carries all three of its operations. **Remove Items
Processed in Previous Executions** keeps its history in the server's database,
per workflow, so it holds across runs and across replicas: when two runs of the
workflow see the same value at once, exactly one of them lets it through. Each
value is stored as a SHA-256 digest, never as itself. Its three logics carry
(new value, number higher than any before, later date), and so do its
**Scope** (this node's own history, or one the workflow's nodes share) and
**History Size** (default 10,000; the oldest values are forgotten first). The
history the n8n instance had is not carried, so the first run after import lets
everything through once. Manual runs from the editor read and write the same
history as production runs, as in n8n; **Clear Deduplication History** empties
it. Deleting the workflow deletes its history.

Rename Keys carries its `currentKey` and `newKey` rows as written, with dot
notation reaching nested fields. Its regular-expression replacement list is not
carried, and the import says so as a blocking issue rather than dropping it
quietly. Compare Datasets takes its two inputs in n8n's order and declares its
four outputs in n8n's order too (In A only, Same, Different, In B only), so every
wire lands on the output of the same name; items are paired one to one, in order,
and the Different output reports `keys`, `same` and `different` for each pair.
The options it does not implement (a mix of versions per field, fuzzy
comparison, and keeping every match instead of the first) send the node to the
placeholder with the reason, because importing them as a node that ignores them
would sort items onto the wrong output.

### Files and formats

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.convertToFile` | `kilasflow.convertToFile` |
| `n8n-nodes-base.extractFromFile` | `kilasflow.extractFromFile` |
| `n8n-nodes-base.crypto` | `kilasflow.crypto` |
| `n8n-nodes-base.xml` | `kilasflow.xml` |
| `n8n-nodes-base.markdown` | `kilasflow.markdown` |
| `n8n-nodes-base.html` | `kilasflow.html` |
| `n8n-nodes-base.compression` | `kilasflow.compression` |
| `n8n-nodes-base.editImage` | `kilasflow.editImage` |
| `n8n-nodes-base.spreadsheetFile` (legacy) | per operation: `kilasflow.extractFromFile` (reading) or `kilasflow.convertToFile` (writing) |
| `n8n-nodes-base.moveBinaryData` (legacy) | per mode: `kilasflow.extractFromFile` (binary to JSON) or `kilasflow.convertToFile` (JSON to binary) |

These nodes run inside the engine with no outbound traffic, and each keeps n8n's
own parameter names, so an import copies the parameters and an export writes
them back. They share one rule: an option or a format the native node does not
implement sends the node to the placeholder with the option named, never to a
node that quietly ignores it. A node that leaves every setting at its default
imports as that default.

- **Convert to File** writes CSV, XLSX, JSON (all items in one file, or one file
  per item), a text file, and a file decoded from a base64 string, into the
  binary field you name. XLSX is written without a spreadsheet library, so it is
  a plain one-sheet workbook with no styling. HTML, iCalendar, ODS, RTF, the
  legacy XLS format and encodings other than UTF-8 import as placeholders. An
  item does not keep the order its fields were written in, so a CSV or XLSX
  lists its columns alphabetically.
- **Crypto** hashes (MD5, SHA1, SHA256, SHA384, SHA512, SHA3), signs HMACs, signs
  with an RSA or elliptic-curve PEM key (RSA-SHA1, RSA-SHA256, RSA-SHA384 and
  RSA-SHA512), and generates a UUID or a random string. Any other signing
  algorithm imports as a placeholder.
- **XML** converts in both directions with the common converter options: the
  attribute and character keys, explicit array and root, merged or ignored
  attributes, trimming and normalising, tag lower-casing and whitespace-only
  text. Elements are written in alphabetical order for the same reason columns
  are. An option outside that list imports as a placeholder.
- **Markdown** renders Markdown to HTML and converts HTML back. n8n's own
  converter defaults differ from the native ones (tables, strikethrough, task
  lists and auto links off; setext headings, `*` bullets and `_` emphasis), so
  the import writes them out and the converted text stays what the workflow
  produced. Code blocks are written fenced where n8n indents them, which the
  import reports as a lossy difference. Emoji, underline and the other options
  KilasFlow lacks send the node to the placeholder.
- **HTML** extracts by CSS selector (text, inner HTML, an attribute or a form
  control's value, with skip selectors and array results), writes an HTML table
  from the items, and renders a template whose expressions fill in per item.
- **Compression** zips the listed binary fields into one archive or gzips each,
  and unpacks ZIP and gzip into numbered binary fields. The two formats are told
  apart by their first bytes, and archives are bounded in file count and size.
- **Extract From File** reads CSV, XLSX and ODS (the first sheet, one item per
  row, every cell as text, an ODS cell as the value it stores rather than the
  text it shows: `1234.5`, not `1.234,50 €`), JSON, text and a PDF's text
  layer. n8n's **Extract From XML** imports as the text read, since n8n moved
  the file's text into a field and left parsing it to an XML node after it.
  n8n's text, JSON and XML reads write to `data` unless told otherwise, and
  the import writes that down where n8n left it out. An Excel 97-2003 workbook
  (`xls`, the binary format) is **blocking**: no reader for it ships, so save
  the file as XLSX, ODS or CSV where it is made. A CSV, XLSX or ODS read's
  `encoding` carries when it is UTF-8 and `readAsString` carries when it is on,
  since the native readers read UTF-8 and return text; the HTML, iCalendar and
  RTF reads import blocked.
  **RAW data** (`rawData`) on carries: with it, an XLSX or ODS read returns each
  cell's stored value typed, as n8n's RAW Data does: numbers (a percentage as
  its fraction) as numbers, booleans as `true`/`false`, a date as its
  spreadsheet serial number (`46205` for 2 July 2026) and an ODS time as a
  fraction of a day; a CSV file's text is read as it is, with or without it.
  It goes back out among n8n's options.
- **Spreadsheet File** (legacy) imports for CSV, XLSX and reading ODS, because
  the native nodes read and write those. A read that detects the format (n8n's
  default, so also a node with no `fileFormat` at all) imports onto Extract
  From File's **detect per file** operation (`auto`). It decides each item's
  reader from the file's media type and the extension on its name: `.csv` and
  `.txt` read as CSV, `.tsv` as tab-separated CSV, `.xlsx` as a workbook. A
  file that says neither (a generic media type and no such extension), whose
  media type and name disagree, or that is another format n8n also read
  (`.xls`, `.ods`, HTML, RTF) fails its item with the reason named, rather than
  being guessed. The `delimiter` option carries onto Extract From File's
  `delimiter` (one character, or `\t` for a tab); a delimiter on an XLSX read
  has no effect and is reported as not carried. On a detecting read the
  delimiter splits every file read as CSV, a `.tsv` file included, where n8n
  applied it only to a file labelled `text/csv` and found the separator itself
  for other text files; the import and the export both say so. A read that
  names another format, writing XLS (n8n's writing default) or another format,
  and options the native nodes lack (`range`, `sheetName`,
  `fromLine`, `headerRow` off and the like) import as a placeholder that says
  why; the same options, or a delimiter that is not one character, block an
  imported n8n Extract From File. `includeEmptyCells` on carries, and so does
  `rawData` on, onto Extract From File's own **RAW data**, which reads a
  workbook's cells typed as n8n's reader did (without it every cell comes back
  as text). Otherwise every cell
  comes back as text, and an empty cell as `""` where n8n left the field out
  unless `includeEmptyCells` was on. A detect-per-file read exports back as the
  legacy node reading with autodetect, since n8n's Extract From File has no
  such choice.

- **Edit Image** resizes (all six of n8n's resize options), crops, rotates,
  blurs, adds a border, writes text, draws shapes, lays a second picture over the first
  (composite, with the Over operator), makes a blank picture, reports a
  picture's format and size, and runs several of those in order (multi step).
  It is written in Go with no ImageMagick or GraphicsMagick on the host. It
  reads PNG, JPEG, GIF (the first frame), BMP, TIFF and WebP, and writes all of
  them except WebP, so a WebP picture needs an output format chosen.
  - **Draw** fills a circle (around the start position, out to the end
    position), strokes a one-pixel line, or fills a rectangle between two
    corners with its corners rounded by `cornerRadius`, smoothed and blended
    over the picture as n8n's canvas draws, on the node or as a step. The
    colour reads as n8n's (`#ff000000`, the default, is solid red: the last
    pair is the transparency). It imports and exports back unchanged.
  - **Not supported:** the shear and transparent operations, composite
    operators other than Over, and WebP output. A node that uses one imports as
    a placeholder with the operation named, and the native node fails with the
    same name rather than passing the picture through.
  - **Text** is drawn in Go Regular, the typeface KilasFlow ships, which covers
    Latin, Greek and Cyrillic. n8n drew in a font from its own host, so letter
    shapes and widths differ, and a font the node named is not carried. The
    import reports this as a lossy difference.
  - **Get Information** reports `format`, `Geometry` and `size.width` /
    `size.height`, not the full report n8n's image library wrote.
  - **Colours** are hex. In an eight-digit colour the last two digits are how
    transparent it is, `00` solid and `ff` invisible, which is how n8n's own
    defaults read (`#ffffff00` is the solid white of a new picture).
  - **Limits:** a picture file over 32 MiB, or a picture or result over 40
    million pixels, is refused. The size is read from the file's header before
    anything is decoded.
- **Move Binary Data** (legacy) imports where a native node does the same job:
  - *Binary to JSON* with **Set All Data** on, which is the legacy default,
    becomes Extract From File's JSON operation with **Replace item data**
    (`replaceJson`) on: the JSON object in the file becomes the item's whole
    data. The legacy node accepted any JSON; an item's data is an object here,
    so a file that holds an array, a string, a number, `true`, `false` or
    `null` fails the node and says which. The import reports that as lossy.
  - *Binary to JSON* into one field (**Set All Data** off) becomes Extract From
    File, reading the file as text, or as JSON with **JSON Parse** on.
  - *JSON to binary* becomes Convert to File: the whole item as a JSON file, one
    text field written as it is (**Use Raw Data** on), or one base64 field
    decoded.
  - The legacy node removed what it moved unless **Keep Source** was on, and the
    native nodes keep it. The import reports that, and the other differences
    that leave the moved data right (a text file is labelled `text/plain`, a
    byte order mark is not stripped when reading into one field), as lossy.
  - These import as placeholders, each with the reason: one field written
    without **Use Raw Data** (the legacy node wrote it as JSON text, so a
    string landed in the file inside quotes), **Keep As Base64**, encodings
    other than UTF-8, a nested destination key, and a key or a switch set by
    an expression.
  - An item with no file in the source field fails the native node, where the
    legacy node dropped the item without a word.

Extract From File's **Replace item data** is off unless you turn it on, so a
workflow saved before it existed runs as it did.

### Read/Write Files from Disk

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.readWriteFile` (1, 1.1) | `kilasflow.readWriteFile` |

The node reads files into binary data and writes an item's binary data to a
file, under n8n's parameter names: `operation`, `fileSelector`, `fileName`,
`dataPropertyName`, and the options `fileName`, `fileExtension`, `mimeType`,
`dataPropertyName` and `literalBrackets` (read) and `append` (write).

It is off unless the server's operator sets
[`files.root`](/operate/configuration-reference/#filesroot)
(`KILASFLOW_FILES_ROOT`); a run that reaches it on a server without one fails
with a message naming that setting. The import never blocks on it, since it is
the server's setting rather than the workflow's, but every imported node
carries a note saying so.

Where it is on, each tenant has its own folder, `<files.root>/<tenant id>/`,
and every path is read inside it:

- **A leading `/` means the tenant's folder**, not the machine's root. A
  template's `/data/report.csv` is
  `<files.root>/<tenant>/data/report.csv`, so files a workflow expects
  to find have to be placed there. A backslash reads as a separator; a drive
  letter (`C:\...`) is refused.
- A `..` that climbs out of the folder, and a symbolic link that leads out of
  it (into another tenant's folder included), are refused; the check is done
  by the operating system's walk (Go's `os.Root`, opened on the tenant's
  folder), not by inspecting the text. A tenant folder that is itself a link
  is refused.
- The selector takes a path or a pattern: `*` and `?` within one folder, and
  `**` for any number of folders. As in n8n, `[ ]` and `( )` are the
  characters themselves unless the option **Treat Brackets and Parentheses as
  Literal** (`literalBrackets`) is off, when `[abc]` and `[!abc]` are
  character classes. `{a,b}` alternatives, and `(a|b)` groups with that option
  off, are not expanded: an import with one in a fixed selector is blocked on
  `fileSelector`. A selector has at most 32 folder levels and a walk goes at
  most 32 folders deep. Matches come back sorted by path, one item each.
- A selector that matches nothing fails the item with **No file(s) found**, as
  n8n's version 1.1 does. Version 1 returned no items instead; an import of a
  version 1 node turns on the option **Allow No Match** (`allowNoMatch`),
  which does that, and an export of a node with it on says that n8n's 1.1
  fails instead.
- A read returns at most 1,000 files and 256 MiB per input item, and each
  file, read or written (appends included), is at most `binary.max_bytes`.
  Larger is refused rather than cut short. Appends to one file are serialised,
  so two at once cannot pass the bound together. The node needs binary storage
  (`binary.root`).
- A read item's JSON is `fileName`, `directory` (from the tenant's folder, with
  a leading `/`), `fileExtension`, `mimeType`, `fileType` (`text`, `json`,
  `image`, `audio`, `video`, `pdf` or `html`, absent for other types, as in
  n8n) and `fileSize`. `fileSize` is a number of bytes, where n8n writes a
  rounded human-readable size such as `1.2 kB`: an expression that reads it as
  text needs changing. A write returns its input item with `fileName` set to
  the path written. Missing folders are created; files are written with mode
  0600.
- There is no disk quota: an operator who turns the node on should set one on
  the volume. Deleting a tenant removes its folder under `files.root`.
  `files.root` may not be, contain or sit inside another data folder of the
  server (`binary.root`, `sql.sqlite_root`, the database's folder,
  `code.cache_dir`, the sidecar's folders, `packs.dir`); the server refuses to
  start with one that does.

An option of the other operation, which n8n's shared options collection can
hold without reading it, is dropped and reported. An option the node does not
have, or an operation other than read or write, imports as the placeholder.

### Execute Command

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.executeCommand` | [`kilasflow.executeCommand`](/guides/execute-command/) |

Its command and Execute Once carry over. The command runs where KilasFlow runs and starts in
the workspace's files folder, so the programs it calls and the paths it names
have to be there; the published image has neither a shell nor programs, and
`Dockerfile.commands` builds one that does. A command that holds an expression is
imported as written and reported, because the shell reads whatever the expression
turns into.

The node is in the server's own workspace. In a workspace made for a customer the
import says that it cannot run there, until the operator grants the node.

### Nodes that are absent on purpose

Some n8n nodes are not gaps. Write Binary File, Local File
Trigger, SSH and FTP all work on the machine that hosts the engine, and
KilasFlow runs workflows from many tenants in one engine, so none of them is
offered. Each imports as a placeholder whose reason says that the absence is
deliberate, with a suggested replacement that names what to use instead: the
Google Drive node for files, the
HTTP Request node for a service or an API on another machine, a Webhook or
Google Drive Trigger in place of watching a folder, and a Data table for
records that need to persist. (Read/Write Files from Disk is the exception,
above: confined to a folder per tenant, and off unless the operator turns it
on. Execute Command is the other: in the server's own workspace alone, unless the
operator grants it to another.)

Where Execute Command only started Claude Code, OpenCode or another coding
agent, the [Coding Agent node](/guides/coding-agent/) does that work without a
command line, confined to a folder and off unless the operator turns it on.

### Integrations

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.httpRequest` | `kilasflow.httpRequest` |
| `n8n-nodes-base.respondToWebhook` | `kilasflow.respondToWebhook` |
| `n8n-nodes-base.postgres` | `kilasflow.postgres` |
| `n8n-nodes-base.mySql` | `kilasflow.mysql` |
| `n8n-nodes-base.dataTable` | `kilasflow.datastore` |
| `n8n-nodes-base.redis` | `kilasflow.redis` |
| `n8n-nodes-base.openWeatherMap` | `kilasflow.openWeatherMap` |
| `n8n-nodes-base.hackerNews` | `kilasflow.hackerNews` |
| `n8n-nodes-base.telegram` | `pack.telegram` |
| `n8n-nodes-base.slack` | `kilasflow.slack` |
| `n8n-nodes-base.discord` | `kilasflow.discord` |
| `n8n-nodes-base.whatsApp` | `kilasflow.whatsApp` |
| `n8n-nodes-base.airtable` | `kilasflow.airtable` |
| `n8n-nodes-base.wordpress` | `kilasflow.wordpress` |
| `n8n-nodes-base.microsoftOutlook` | `kilasflow.microsoftOutlook` |
| `n8n-nodes-base.microsoftExcel` | `kilasflow.microsoftExcel` |
| `n8n-nodes-base.googleSheets` | `kilasflow.googleSheets` |
| `n8n-nodes-base.notion` | `kilasflow.notion` |
| `n8n-nodes-base.reddit` | `kilasflow.reddit` |
| `n8n-nodes-base.apiTemplateIo` | `kilasflow.apiTemplateIo` (images and PDFs) |
| `n8n-nodes-base.github` | `kilasflow.github` |
| `n8n-nodes-base.supabase` | `kilasflow.supabase` |
| `@devlikeapro/n8n-nodes-waha.WAHA` | `pack.waha` |
| `n8n-nodes-waha.WAHA` | `pack.waha` |
| `@aldinokemal2104/n8n-nodes-gowa.gowa` | `kilasflow.httpRequest` |
| `n8n-nodes-gowa.gowa` | `kilasflow.httpRequest` |
| `n8n-nodes-base.emailSend` (1, 2, 2.1) | `kilasflow.emailSend` |
| `n8n-nodes-base.rssFeedRead` (1 to 1.2) | `kilasflow.rssFeedRead` |
| `n8n-nodes-base.linkedIn` (1) | `kilasflow.linkedIn` |
| `n8n-nodes-base.facebookGraphApi` | `kilasflow.facebookGraphApi` |
| `n8n-nodes-base.googleCalendar` | `kilasflow.googleCalendar` |
| `n8n-nodes-base.googleDocs` | `kilasflow.googleDocs` |
| `n8n-nodes-base.googleAnalytics` (version 2, GA4 reports) | `kilasflow.googleAnalytics` |
| `n8n-nodes-base.googleTasks` | `kilasflow.googleTasks` |
| `n8n-nodes-base.youTube` | `kilasflow.youTube` |
| `n8n-nodes-base.gmail` | `kilasflow.gmail` (messages, threads, drafts, labels) |
| `n8n-nodes-base.googleDrive` | `kilasflow.googleDrive` (files, folders, shared drives) |

**Data table** carries its resource, operation, columns, conditions and limit.
The table does not come with it: n8n's reference names a table on the n8n
instance, and the import creates none. Such a node is **blocking** on
`dataTableId`. Create the [data table](/guides/data-tables/) and pick it in the
node. The Options collection is dropped. An agent's `dataTableTool` reads,
inserts, updates, upserts and deletes rows; one that manages tables or branches
on whether a row exists is **blocking** and arrives as a read.

**Send Email** carries its addresses, body, attachments and options, and asks for
an `smtp` credential. The attribution line is not added.

Its Send and Wait for Response imports as [the same operation
here](/concepts/webhooks/#send-and-wait), with the response type, buttons,
custom form and wait limit, and goes back the same way. `responseFormCustomCss`
is dropped, because the page is KilasFlow's own. A custom form answers with each
field under its label.

**RSS Read** carries its URL and options, except `ignoreSSL`: certificates are
always checked.

**GOWA** (the go-whatsapp-web-multidevice community package) imports as an HTTP
Request to GOWA's REST API. It covers sending text, a link, presence and chat
presence, the app's status, info, login, logout and reconnect, and listing
devices. Any other operation, media included, imports as a placeholder. Point the
URL, `http://127.0.0.1:3000` after the import, at your GOWA server and attach a
credential. It exports as an HTTP Request node.

Google Calendar and Google Docs import with their parameters as n8n wrote them.
Calendar events are created, read, listed (with `timeMin`, `timeMax`, a search
query, single events and ordering), updated and deleted, and a calendar's
availability is checked; recurrence, attendees and a Google Meet link carry.
A start or end without an offset is read in the workflow's time zone. The
Calendar Trigger polls for events created, updated, cancelled, started or
ended. Google Docs creates a document, reads one (simplified to its text when
asked) and updates one by inserting text or a page break, replacing all
matches, or deleting a range. A Docs node signed in with a service account, an
update action or option the node does not apply, and the `fields` option of a
Calendar listing (dropped, and said) are the exceptions: the first two import
as a placeholder that names them. The credentials to create are
`googleCalendarOAuth2Api` and `googleDocsOAuth2Api`. The AI tool variants
(`googleCalendarTool`, `googleDocsTool`) import onto the two nodes' tool forms;
see the AI section below.

A Get Many from Calendar 1.3 or later that leaves After and Before at n8n's
defaults imports with them written down (`{{ $now }}` and a week from now, with
recurring events expanded), so it lists the same week it did in n8n; a native
Get Many with no window exports with explicit empty bounds and First
Occurrence, said in the export report. An all-day event's End is the day after
its last day, as in n8n. The trigger reports a new recurring series once (only
Event Started and Event Ended read each occurrence), reads an all-day event in
the calendar's own time zone. If it looks so rarely that Google no longer has the
changes since its last look, it reads the calendar itself, up to 50,000 events,
and reports what was created or updated since then, and the cancelled events that
Google still returns. Google Docs' Create answers `id`
and `name` as n8n's does, and a simplified Update answers the first action's
reply (such as `occurrencesChanged`). Docs' "delete a content range" action has
no n8n equivalent and is named in the export report. The Docs credential asks
only for `drive.file` access, so Create can put a document only in a folder
this app made.

**Google Analytics** (version 2) reads a Google Analytics 4 report with
n8n's own parameter names: the property (by ID, or an analytics.google.com
address with `/p<ID>/` in it), Date Range, Metrics and Dimensions (the listed
ones, any other by its API name, and derived metrics with an expression),
Return All or Limit (50 when left out), Simplify Output and every Additional
Field (currency, dimension and metric filters, metric aggregation, Keep Empty
Rows, order by, property quota) cross as written. The node calls the
Analytics Data API's `runReport`. Date Range presets count days in the
workflow's time zone: Last 7 Days runs from seven days ago through today, as
in n8n, and a calendar week runs Monday to Sunday. A custom
start after its end stops the run before anything is sent. Return All reads
pages of 100,000 rows until Google's row count, and stops with an error on a
page that brings no rows. Simplify Output gives one item per row, keyed by
dimension and metric name with Google's text values; off, the whole answer is
one item. n8n names the credential `googleAnalyticsOAuth2`; create a
`googleAnalyticsOAuth2Api` credential (read-only Analytics scope) and attach
it. Universal Analytics, which Google stopped serving in July 2024, is not
read: a version 1 node, a version 2 node set to a Universal Analytics property,
and the User Activity resource import as placeholders that say so, as does a
Date Range or Additional Field the node does not apply.

Google Tasks imports with its parameters as n8n wrote them: the task list under
`task` (a plain ID or a list-picker value, `@default` for the account's own
list) and the task under `taskId`. Tasks are created (with notes, a due date,
a status, a completion time, a parent and the sibling they follow), read,
listed (every page under Return All, otherwise up to Limit, default 20, with
n8n's due, completion and change windows and its show completed, hidden and
deleted switches), updated and deleted (answering `{"success": true}`). A due
date keeps the day it was written on, since Google stores the date alone. An
update's After Task (`previous`) moves the task among its siblings, which
Google's update call does not do. A field outside an operation's own set, such
as a parent on an update, imports as a placeholder that names it. The
credential to create is `googleTasksOAuth2Api` (scope `tasks`). The AI tool
variant (`googleTasksTool`) imports onto the node's tool form: the operation
and which fields Additional Fields and Update Fields send are the author's,
and the model fills the task list, the task and each field's value.

**YouTube** (version 1) imports with n8n's own parameter names, so a node runs
as written: the resource, operation, Fields (`part`), filters, options and
update fields cross unchanged, expressions included, and the defaults n8n
leaves out of an export (Channel, the resource's default operation, all
fields, a limit of 25 when Return All is off, and the binary field `data` for
an upload) are written down. It signs in with a `youTubeOAuth2Api` credential,
the same type name as n8n's, with the scope `youtube`, which covers every
call the node makes. An HTTP Request node that calls captions or comment
threads with this credential needs `youtube.force-ssl` added to its scope.

| Runs | Imports as a placeholder |
| --- | --- |
| Channel: Get, Get Many. Playlist: Create, Get, Get Many, Update, Delete. Playlist Item: Add, Get, Get Many, Delete. Video: Get, Get Many (search), Update, Upload, Rate, Delete. Video Category: Get Many. One item out per channel, playlist, playlist item, video or category. | Channel Update and Upload Banner. A resource the node does not know. A filter, option or update field the node does not apply to that operation, named in the reason. |

- **A video update with no category blocks.** YouTube will not take a video's
  title without its category, so the node imports with a blocking diagnostic
  on `categoryId` and no category is made up.
- **Only what an update holds is sent.** A video or playlist update with no
  status setting sends no `status` part, and one with no recording date sends
  no `recordingDetails`, so YouTube keeps what it had. n8n sends both parts
  empty, which can reset them.
- **A video's status settings survive an update that names only some.**
  YouTube resets every status field a `status` part leaves out, so a private
  video updated with only Embeddable or License would turn public. When a
  video update sets any status field, the node first reads the video's status
  and sends its current privacy, license, embedding, statistics, made-for-kids
  and scheduled publish time beside the change (a publish time is dropped when
  the update makes the video other than private).
- **Switches n8n never sent stay unsent.** n8n's video update sends Embeddable,
  Public Stats Viewable and Self-Declared Made For Kids only when they are on;
  one saved as off is left out on import rather than switching the video's
  setting off.
- **Playlist Create sends what it is given.** The description goes in the
  snippet and the privacy setting in `status`, where YouTube reads them.
- **Get Many pages.** A limit above 50 (YouTube's most per request) and Return
  All follow `nextPageToken`. A video search with no filters lists the
  account's own videos (`forMine`); Video Syndicated is sent only when on, and
  Related To Video with For Developer fails the item, as YouTube refuses the
  pair.
- **Rate and Delete send the ID in the query,** where YouTube reads it.
- **Upload reads the item's binary field from the run's binary store** and
  sends it with YouTube's resumable upload in 4 MiB pieces, resending what
  YouTube did not keep. After a server error (500, 502, 503 or 504) or a
  dropped connection it asks the upload session how much it has and goes on
  from there, waiting 1 second before the first ask and doubling up to 30
  seconds; six failed asks in a row stop the upload, and so do five pieces in
  a row that YouTube keeps none of. A run with no binary store, or an item without the
  field, fails the item with its name. A file the binary store holds without
  its size is read into memory to learn it, up to 32 MiB; a larger one fails
  the item before anything is sent. The output is the video, with `uploadId`
  set to its ID.
- **A content owner on a video update exports with a note,** since n8n's node
  does not offer one.
- **An HTTP Request node with the predefined `youTubeOAuth2Api` credential**
  imports as other HTTP Request nodes with an n8n credential do: attach a
  `youTubeOAuth2Api` credential and it signs the request.

**Gmail carries every resource of n8n's version 2.** Messages
get, list, send, send and wait, reply, add and remove labels, mark read or unread and delete;
threads get, list, reply, add and remove labels, trash, untrash and delete;
drafts and labels create, get, list and delete. The options keep n8n's names:
`attachmentsUi` attaches the item's binary properties, `ccList`, `bccList`,
`senderName`, `replyTo` and `replyToSenderOnly` shape the mail, and
`downloadAttachments` with `dataPropertyAttachmentsPrefixName` (default
`attachment_`) stores each attachment of a read message as binary
`attachment_0`, `attachment_1` and so on. A reply goes to the sender and, unless
`replyToSenderOnly`, to the other recipients except your own address, in the
original's thread. One Get Many returns at most 500 results, Return All
included. KilasFlow appends no attribution line, so a send or reply exports with
`appendAttribution: false`. An option the node does not read (a draft's
`format`, for one) is reported as **dropped**.

Send and Wait (`sendAndWait`) imports with n8n's names: `sendTo`, `subject`,
`message`, `responseType` (`approval`, `freeText` or `customForm`), `approvalOptions.values`
(`approvalType`, `approveLabel`, `disapproveLabel` and the button styles) and
the options `limitWaitTime`, `appendAttribution`, `messageButtonLabel`,
`responseFormTitle`, `responseFormDescription` and `responseFormButtonLabel`.
It answers with n8n's `{data: {approved}}`, `{data: {text}}` or, for a custom
form, `{data: {<field>: value, …}}` (each with `respondedAt`), and passes the input items on when its limit passes. Three
differences: an approval link opens a page whose button records the decision,
rather than recording it on the click itself, so a mail scanner cannot answer
for the recipient; `responseFormCustomCss` is dropped, because the page is
KilasFlow's own; and with no `limitWaitTime`, n8n waits for ever, while
KilasFlow waits at most seven days and then fails the run with
`wait.expired` (set a limit to pass the items on instead). The node also needs
the server's public URL set, so the mailed links name a server.

A custom form (`responseType: customForm`) keeps its definition: `defineForm`
`fields` carries the `formFields.values` rows as a Form page's are (label,
type, required, placeholder, options, multiple choice, hidden value, HTML shown
as text), and `defineForm` `json` carries `jsonOutput` as written. The mail
links to the form page, and the answer holds every field of the form under its
label (from Gmail 2.3, under its custom field name when it has one), `null`
for a field left empty, a number field as a number, checkboxes and a
multiple-choice dropdown as a list. Two differences from n8n's answer: a file
field arrives in the JSON as `{fileName, mimeType, fileSize, data}` with the
bytes base64-encoded in `data`, where n8n puts the file in the item's binary
data; and an empty number field is `null`, where n8n gives `0`. A number field
posted as `NaN` or an infinity keeps the posted text. Before Gmail 2.3 n8n keys
a JSON-defined form's answer by label, so a literal `jsonOutput` row's
`fieldName` is dropped on import (reported as **lossy**; a hidden field keeps
its name), and a form whose fields carry custom names, defined either way,
exports at 2.3. Gmail 2.3's custom form has no multiple-choice switch on a
dropdown, so exporting one at 2.3 is reported as **lossy**; use Checkboxes. A
field type the hosted form cannot show, or a form with no fields (an empty
JSON array included), imports as **blocking**, naming the field; a JSON row's
settings the hosted form does not read (`acceptFileTypes`, `multipleFiles`,
`formatDate`, …) are reported as **dropped**, as on a fields row. A Send and
Wait on the Gmail tool imports as **blocking**. See
[Send and wait](/concepts/webhooks/#send-and-wait).

**Telegram's Send and Wait for Response** (`operation: sendAndWait`) imports onto the Telegram pack with n8n's names: `chatId`,
`message`, `responseType` (`approval` or `freeText`), `approvalOptions.values`
(`approvalType`, `approveLabel`, `disapproveLabel`) and the options
`limitWaitTime`, `appendAttribution`, `messageButtonLabel`, `responseFormTitle`,
`responseFormDescription` and `responseFormButtonLabel`, and exports back the
same. It sends n8n's message (the text in Markdown, then one row of link
buttons), answers with `{data: {approved}}` or `{data: {text}}` (each with
`respondedAt`), and differs from n8n as Gmail's does: the button opens a page
whose own button records the answer, `responseFormCustomCss` is dropped, an
unlimited wait lasts at most seven days, and the server needs its public URL
set. The node's `webhookId` is reported as dropped: the answer comes to the
run's own wait. A custom form, **Approve Within Chat** (`chatApproval: true`)
and a Send and Wait on the Telegram tool import as **blocking**. Approve
Within Chat keeps `chatApproval` and its approver list (`approverIds`) on the
imported node, so the node is refused until you switch Approve Within Chat
off: the link buttons that replace it can be pressed by anyone in the chat,
not only the approvers n8n's node named. Its after-decision settings are not
carried. See [Send and wait](/concepts/webhooks/#send-and-wait).

Three things to know about the message itself. It goes as written: a literal
`\n` or `<br>` in the text is not turned into a line break, so write real
line breaks. A message Telegram cannot parse as Markdown (an unpaired `_`,
`*`, backtick or `[`, as in `order_123`, an email address or a URL) is
refused by Telegram, and the node then sends it once more as plain text (the
attribution line unformatted) rather than failing. And the send is not
idempotent: if Telegram delivered the message but its answer did not arrive
in time, the node fails, and a retry (Retry On Fail, or re-running the
execution) posts the question a second time, each copy with its own buttons to
the same wait.

The Gmail Trigger starts each run with the whole message, fetched as the Get
operation fetches it: simplified (id, threadId, labels, headers, subject, text
and html) by default, and Gmail's own message, with its payload and every part,
when `simple` is off. n8n's raw mode parses the MIME source instead, so a
workflow that reads n8n's parsed fields (`from.value`, `textAsHtml`) reads
Gmail's `payload` here. `options.downloadAttachments` stores each attachment as
binary `attachment_0`, `attachment_1` and so on (or under
`dataPropertyAttachmentsPrefixName`) when the run starts.

**Google Drive works in shared drives.** Every Drive call says it supports
shared drives, and every listing includes their items. A search whose
`filter.driveId` (or the node's `driveId`) names a shared drive searches that
drive alone (`corpora=drive`); otherwise `corpora`, when set, is passed as
written. A create, upload or copy into a shared drive whose folder is `root`
lands in the drive's root. n8n's Delete File and Delete Folder (which names its
folder in `folderNoRootId`) are **Move to Trash** here, and delete for good only
with `options.deletePermanently` on, as in n8n. **Delete Permanently**, an
operation of its own, always skips the trash. A file, folder or drive
can be named by its id or its link, also when either comes from the data. n8n's
Shared Drive resource runs create, get, list, update and deleteDrive. The Drive Trigger reads `triggerOn` and runs every n8n
event: file and folder created or updated in a folder or anywhere in a drive
(`driveToWatch` for a shared drive), a specific file updated, and
`watchFolderUpdated`, the watched folder itself changing. `options.fileType`
narrows the file events to one MIME type. A File Updated trigger no longer
fires for folders, which have their own events.

**The HTTP Request node's output is n8n's, not a KilasFlow envelope.** This is
the one mapping where the *shape* a migrated workflow reads changed, so it is the
first thing to check when an expression downstream of an HTTP node resolves to
nothing. n8n's default output is the parsed body itself: an object body becomes
the item, a top-level array becomes one item per element, a body that is neither
lands under `data`, and an empty body yields `{}`. So `$json.<field>` keeps
meaning what it meant in n8n. KilasFlow used to wrap every response in
`{body, headers, statusCode, truncated}`, which the executor's own note counts as
199 nodes across the template corpus reading a field that was not there.

`fullResponse` asks for the envelope instead, and then it is n8n's own:
`{body, headers, statusCode, statusMessage}` with lower-case header names. A
response stored as a file puts only the binary reference in the item (under the
`outputPropertyName` parameter, default `data`), with that envelope beside it when
`fullResponse` was asked for too; a response large enough to be truncated is
refused rather than stored half.

Two other defaults are n8n's and did not used to be. **Redirects are not
followed unless you ask**: the 302 itself is handed to the workflow, where
KilasFlow used to follow it unconditionally, so a workflow that meant to inspect a
redirect never saw one. Nothing about the egress policy changes with it: the
redirect target is checked on the same terms as the first request. And
**`bodyFields` is a structured map**, n8n's "Using Fields Below", encoded *after*
the per-item expression pass, so `{{ $json.id }}` reaches the wire as the value
rather than as the template that produced it; it is sent as JSON for
`bodyType: json` and form-encoded for `form`, and a raw body carries
`rawContentType` (default `text/plain; charset=utf-8`). An interpolated value in
the URL's query string is percent-encoded after resolution as well, so a space or
an `&` inside `{{ $json.query }}` no longer truncates the request line.

**Its authentication modes import as they ran.** `authentication` crosses as
written. The panel here asks for it once, under **Authentication**: n8n's two
settings for a generic credential are one choice, and a predefined one is *A
service's own credential*.

- **Generic Credential Type** keeps `genericAuthType`, and every type n8n
  offers there that KilasFlow has (`httpBasicAuth`, `httpHeaderAuth`,
  `httpBearerAuth`, `httpQueryAuth`, `httpCustomAuth` and the generic OAuth2
  `oAuth2Api`) runs once you attach a credential of that type. A node from
  before typeVersion 3, which named its credential in `authentication` itself
  (`headerAuth`, `oAuth2`, …), is rewritten to the same generic type.
  `httpDigestAuth` and `oAuth1Api` have no KilasFlow type, so a node using them
  is blocked with that reason.
- **Predefined Credential Type** keeps `nodeCredentialType` (`openAiApi`,
  `googleSheetsOAuth2Api`, `slackApi`, `githubApi`, `notionApi`, `todoistApi`,
  `googlePalmApi`, `supabaseApi`, `virusTotalApi`, `zendeskApi`,
  `cloudflareApi`, `googleOAuth2Api`, `googleAdsOAuth2Api`, `wooCommerceApi`,
  a pack's type) and signs with a credential of exactly that
  type, placed the way the type places it and held to its allowed hosts. A type KilasFlow does not register, or one that cannot sign
  a request (a database, mail or trigger-only type), blocks the node and says
  so: switch it to a generic credential that carries the same secret.
- **None** sends no credential, whatever is attached.

Only the credential the selected mode reads is asked for. n8n keeps a
credential chosen under an earlier setting in the node's credentials map, for
example a `googlePalmApi` beside the `anthropicApi` the node names, and never
uses it; the report lists such a type as dropped, not used by the node, and
asks for nothing for it. A node set to **None** asks for no credential, and one
whose mode or type is an expression keeps every listed type, since which one
it reads is not known until it runs. The client certificate credential
`httpSslAuth` counts as used only when the node provides certificates.

The report names the KilasFlow type to create for each, for example
`create a KilasFlow "OpenAI" credential (type openAiApi) and attach it`. An
`oAuth2Api` credential uses n8n's fields; for authorization code and PKCE you
press **Connect** on it once, after registering the redirect URL its form shows
with your provider, and for client credentials the server fetches and renews
the token itself (see [Generic OAuth2](/concepts/credentials/#generic-oauth2)).

**Multipart bodies import too.** `contentType: multipart-form-data` becomes
`bodyType: multipart`, and its `bodyParameters` become `formParts` in order: a
`formData` row is a text field, a `formBinaryData` row a file read from the
item's binary property `inputDataFieldName` (default `data`). The file is
streamed from binary storage with its stored name and media type, so it is
bounded by the binary store's size limit, not held in memory, and the request
carries a `Content-Length`. A part that names a binary property the item does
not carry fails the item before anything is sent. A Whisper transcription or a
document upload therefore imports runnable.

**A binary body imports too.** `contentType: binaryData` becomes
`bodyType: binary`, and `inputDataFieldName` (default `data`) names the item's
binary property sent as the whole body. The file is streamed from binary storage
with a `Content-Length`, and its stored media type is the `Content-Type` unless a
header you set says otherwise. The item fails, naming the property, when it does
not carry that property, when the server has no binary storage, or when the file
is larger than `binary.max_bytes`. Export writes `binaryData` back.

**"Using JSON" query and headers import from an expression.** `specifyQuery: json`
and `specifyHeaders: json` keep n8n's names (`jsonQuery`, `jsonHeaders`). Fixed
JSON of plain values still becomes key/value rows. An expression that
returns the object (`={{ { "q": $json.term } }}`), or JSON text with templates
inside, is carried as written and resolved for each item, and so is fixed JSON
holding a list. A list in the query is written the way n8n's "Array Format in
Query Parameters" option (`queryParameterArrays`) says, which imports and exports
under that name: indices (`ids[0]=1&ids[1]=2`) when it is not set, as n8n sends
it, or brackets (`ids[]=1&ids[]=2`) or repeat (`ids=1&ids=2`). A nested object
has no query form, so the item fails and says which parameter. A header's value
must be text, a number or true/false. Text that is not JSON, or JSON that is not
an object, fails the item by name. The JSON body (`specifyBody: json`) already
crossed the same way.

The HTTP Request Tool reads them the same way, and a `$fromAI` value stays a
value. When it is written into JSON text (`{"q": "{{ $fromAI('q') }}"}` in the
query, the headers or a JSON body), the model's value is escaped into the string
the template put it in, so a quote, a backslash or a newline is part of the value
and can never add a query parameter or a header. A number or boolean argument written where a
number goes takes only a number or true/false. A template that would let the
model's value name a key, or whose JSON is only valid once the value fills it (a
`$fromAI` call outside any string), is refused when the tool is called, naming the
field; so is one that computes something other than text from the value (its
length, arithmetic), since where that lands cannot be checked.

**`allowUnauthorizedCerts` no longer blocks.** This server never skips TLS
verification, so the option is not carried: the import notes that the request
goes out verified and that an endpoint with a self-signed or private certificate
fails until its certificate is trusted. A public endpoint runs as before. Export
writes nothing for it.

**Redis** imports with n8n's own operations and parameter names, so the node's
parameters cross as written, and it attaches a `redis` credential whose fields
are n8n's too (host, port, database number, user, password, SSL). It runs every
operation n8n's node has: Delete, Get, Increment, Info, Keys, List Length, Pop,
Publish, Push and Set, with the string, hash, list and sets key types. An
operation outside that list fails with its name. Redis Trigger is not mapped and
imports as a placeholder.

- **The host is guarded like a database host.** The node resolves the
  credential's host itself and refuses a loopback, private or link-local address
  before it connects, on every connection. To reach a Redis you run beside the
  instance, name its exact `host:port` in `outbound.allowed_private_endpoints`.
- **Keys is bounded.** The node walks the keyspace with `SCAN` instead of
  sending `KEYS`, returns at most 10,000 key names in name order, and adds an
  item of `{"$truncated": true, "maxKeys": 10000}` when the pattern matched
  more. With Get Values on, the values it gathers into the one item are bounded
  by `outbound.max_response_bytes`, and a larger match fails with that reason. A
  single reply larger than that bound fails too, so a very large list or hash is
  refused instead of read whole.
- **Each command has a deadline**: `outbound.timeout`, or 30 seconds when that is
  unset. A command that times out ends the node; it does not reconnect.
- **Set on a list rewrites by position**, as n8n's does: element N of the value
  replaces element N of the list, and Redis refuses a position the list does not
  have. Use Push to create or grow a list. A list or a set takes a JSON array; a
  hash takes a JSON object, or field and value pairs separated by spaces when
  Value Is JSON is off. A value that does not fit its key type fails with the
  reason, where n8n would store it character by character.
- **Set with Expire on a string is one command**, so the key never exists
  without its time to live. For a hash, a list or a set the expiry follows the
  write.
- **Get returns null** for a key that does not exist and for a key of a type the
  node does not read, such as a sorted set or a stream.
- **Info** drops the section headings and keeps a value after its first colon
  whole. A plain decimal becomes a number and a version such as `7.2.4` stays
  text.

**OpenWeatherMap** imports from versions 1 and 1.1 with n8n's parameter names
and n8n's defaults, so a node that sets only a city, as most templates do, reads
the current weather in metric units by city name here too, and goes back out
with the same parameters at the version it came from. It runs both operations,
Current Weather and 5 Day Forecast, in metric, imperial or standard
(Scientific) units, for a place named by city name, city ID, coordinates or zip
code, with an optional language. Each input item gives one output item holding
the API's JSON answer as it came; a forecast stays one item with its `list`. It
signs in with an **OpenWeatherMap** credential (`openWeatherMapApi`, field
`accessToken`), whose key is sent as the `appid` query parameter and is held to
`api.openweathermap.org`.

- **The address is fixed.** The node always calls
  `api.openweathermap.org/data/2.5`. n8n uses a base URL set on the credential,
  such as an AI gateway, on both versions of its node; the credential here has
  no such field, so a node whose n8n credential named another address reaches
  OpenWeatherMap directly.
- **A place that is not one fails before the call.** An empty city name or zip
  code, a coordinate that is not a number or is out of range, and a city ID that
  is not a positive whole number fail the item with the reason; n8n would send
  them and get a 400 back. So does a place or language that an expression
  turned into a list or an object rather than one value.
- **A refusal fails the item** with the status and OpenWeatherMap's own message,
  such as `404 … city not found`, and never with the key. Under Continue on
  fail the item becomes an error item and the others are read.
- **An expression for the operation is worked out per item.** n8n reads the
  operation once, from the first item; the import notes the difference.
- **A parameter the node does not know** is dropped and named, and an operation,
  format or location selection outside the lists above imports as blocking.

The OpenWeatherMap Tool form for an AI Agent is not mapped and imports as a
placeholder.

**Hacker News** imports from version 1 with n8n's parameter names and
defaults, and goes back out as it came. It needs no credential: it reads the
public Hacker News search API at `hn.algolia.com/api/v1`. A node that names no
resource reads an article, as in n8n; the import writes the resource and the
operation down so the editor shows the fields they read, and the export leaves
them out again where they are n8n's defaults.

- **All (Get Many)** searches every item. The Keyword is the search's text and
  the Tags (`story`, `comment`, `poll`, `show_hn`, `ask_hn`, `front_page`)
  narrow it to items of any one of the kinds picked. Each result is one output
  item. Without Return All it reads one page of Limit results (100 when unset;
  the API returns at most 1,000 to one search). With Return All it reads 100
  to a request, page after page, until the last page the API reports, and
  stops after 50 pages in any case; the API itself stops paging after its
  first thousand results.
- **Article (Get)** reads one item by its numeric ID. Its comment tree,
  `children`, is left out unless Include Comments is on.
- **User (Get)** reads one user's profile by name.
- **Each input item runs on its own values**, so an ID or keyword from an
  expression reads per item. An empty ID or name, an ID that is not a number,
  a limit that is not a whole number from 1 and an unknown tag fail the item
  before any request.
- **A refusal fails the item** with the status and the API's own message, such
  as `404 … Not Found`. Under Continue on fail the item becomes an error item
  and the others are read.
- **A parameter the resource does not read** is dropped and named, and a
  resource, operation or tag outside the lists above imports as blocking.

The Hacker News Tool form for an AI Agent is not mapped and imports as a
placeholder.

**LinkedIn** (version 1) imports with n8n's own parameter names and defaults,
and goes back out as it came. It creates a post as a person or as an
organization, with text alone (`NONE`), a link to an article (`ARTICLE`:
Original URL, title, description and an optional thumbnail uploaded from the
item) or one image from the item's binary field (`IMAGE`, with an optional
title), through LinkedIn's versioned Posts and Images APIs. Each item gives one
output item, `{"urn": "urn:li:share:…"}`, the new post's URN as n8n gives it.
It signs in with a **LinkedIn OAuth2** credential (`linkedInOAuth2Api`, field
`accessToken`), held to `*.linkedin.com` and `*.licdn.com`.

- **The token is pasted, not connected.** n8n runs LinkedIn's sign-in flow to
  fill its credential; here you paste a member access token for your LinkedIn
  app (for example from the OAuth token tool in LinkedIn's developer portal)
  granted `openid`, `profile` and `w_member_social`, plus
  `w_organization_social` to post as a page you administer. LinkedIn's member
  tokens last about 60 days and must then be pasted again; there is no Connect
  button for LinkedIn yet. Both of n8n's authentication choices, Standard and
  Community Management (a token issued to that app), import onto this one
  credential, and every imported LinkedIn node carries a note saying so, with
  the scopes the node as written needs.
- **The person may be left empty.** n8n requires the person; an empty one here
  posts as the member the token belongs to, read from LinkedIn's userinfo
  (which needs `openid` and `profile`). A person may be the member ID or a
  `urn:li:person:` URN, and an organization its number or a
  `urn:li:organization:` URN.
- **The image upload goes only to LinkedIn.** The token is sent to the upload
  address LinkedIn hands out only when it is `https` on `linkedin.com` or
  `licdn.com`; any other address fails the item before a byte is sent, and no
  post is made. A file above 32 MiB is refused.
- **The text is escaped as n8n escapes it.** The characters LinkedIn's post
  markup reserves (`| { } @ [ ] ( ) < > \ * _ ~`) show as typed; a `#` that
  opens a word (`#launch`) still starts a hashtag, and any other `#` (`C#`,
  `# `) is escaped so it shows as typed.
- **API version.** Requests carry `LinkedIn-Version: 202604` and
  `X-Restli-Protocol-Version: 2.0.0`. LinkedIn retires a version about a year
  on and then answers 426; the node's **LinkedIn API Version** setting moves it
  to a newer one. The setting is not exported to n8n.
- **A refusal fails the item** with LinkedIn's status, code and message and a
  hint (an expired token, a missing scope, a retired version), never the
  token. Redirects are not followed, so a post is never repeated as a read.
- **What is refused.** Another resource, operation, media category or
  authentication, and an additional field the node does not send, import as
  the blocking placeholder. An article with no Original URL, an organization
  post naming no organization, and a visibility other than `PUBLIC` or
  `CONNECTIONS` import as the node and block activation until fixed. The API
  version must be `YYYYMM` with a month from 01 to 12. An organization's post is always
  public, as in n8n; a member's visibility set on one is noted.

**Slack, Discord and WhatsApp Business Cloud** import with n8n's own parameter
names, so a node these cover runs as it was written: the channel and user
locators, the options collections and the expressions inside them cross
unchanged. Each node runs part of what n8n's does, and the rest is never run
as something else. A resource, an operation or an option outside the lists
below makes the node import as a placeholder whose reason names it, and a
workflow written by hand that asks for one fails on that node with its name.

| Node | Runs | Imports as a placeholder |
| --- | --- | --- |
| Slack (versions 1 to 2.5) | Message: Send (`post`) to a channel or a user, as text, blocks or attachments, with thread reply, markdown, link and unfurl switches, a custom bot name and a custom bot photo. Message: Update. Message: Search, with sort, Return All, a limit and Search in Channel. Channel: History and Replies, with Return All, a limit and the Oldest, Latest and Inclusive filters. User: Get, Get Many, Get Status and Get Profile (with Include Labels). Access token or OAuth2 sign-in. Version 1's Send, Update, History, Replies, Get and Get Status, rewritten onto version 2's names. | Message: Delete, Get Permalink, Send and Wait. Every other Channel operation. User: Update Profile, and a member read by username. The File, Reaction, Star and User Group resources. Any other option, such as an ephemeral message. In version 1: posting as the user (`as_user`), the block builder, blocks and attachments together, `parse` other than none, and any other operation or setting. |
| Discord (version 2) | Message: Send as a bot, to a channel or as a direct message to a user, with embeds, text-to-speech, flags and a reply reference. Send through a webhook, with a custom name and avatar. | Version 1. OAuth2 sign-in. Message: Delete, Get, Get Many, React, Send and Wait. The Channel and Member resources. A message with attached files. |
| WhatsApp Business Cloud (versions 1 and 1.1) | Message: Send, as text, an image, video, audio or document by link, by media ID or from the item's binary data (uploaded first), or a location. Message: Send Template, with text variables in the body and header and an image link in the header. Media: Upload, Download (`mediaUrlGet`, which returns the media URL), Delete. | Send and Wait. A contacts message. A template with a button component, or with a currency or date and time variable. |

- **Slack reports a refused call with status 200.** The node reads Slack's `ok`
  field and fails with Slack's reason, for example `channel_not_found` or the
  scope the token is missing. It does not pass the refusal on as a result.
- **No attribution line is added.** n8n appends a line crediting the workflow to
  a Slack message unless that option is off. This server sends the message as
  written, and the import says so once per node.
- **A Discord webhook's URL lives in a credential.** Version 1 of n8n's node
  keeps it in the workflow, which is why that version is not imported. The
  node posts only to a webhook address on `discord.com` or `discordapp.com`,
  over HTTPS, whatever the credential holds.
- **Each token is held to its vendor's host**: `slack.com`, `discord.com` and
  `graph.facebook.com`, and for WhatsApp also `lookaside.fbsbx.com`, the host
  Meta serves media from. The nodes call those addresses and no parameter can
  change the host. The WhatsApp node calls Graph API version `v21.0`.
- **WhatsApp media.** n8n's Download (`mediaUrlGet`) returns Meta's answer for
  the media ID: a download URL valid for a few minutes, the MIME type, SHA-256
  and size, and the file stays behind it. An imported flow that fetches that
  URL with an HTTP Request signed with the `whatsAppApi` credential works as
  in n8n. The node also has its own **Download Media** (`mediaDownload`),
  which fetches the file itself, with the same token, into the binary field
  Property Name names; it only fetches over HTTPS from `lookaside.fbsbx.com`,
  whatever the URL Meta returned says. Exported to n8n it becomes Download,
  and the export says the file is not fetched there. An upload, from Upload
  or from a Send with Binary Data, is at most 25 MiB.
- **WhatsApp rate limits.** A `429` is sent again after Meta's `Retry-After`
  (at most a minute) up to three times; a refusal names Meta's message, type,
  code, subcode and trace ID, and an error item carries `code` as Meta's
  number. n8n's Request Options (batching, timeout, proxy, ignoring
  certificate errors) are not carried; the import names any that was set.
- **History is bounded.** Return All stops with an error after 500 pages of 200
  messages, and the same holds for a thread's replies and the member list.
  Narrow a longer history with Oldest and Latest. Search stops at Slack's own
  bound of 100 pages of 100 matches.
- **Slack version 1 is rewritten onto version 2.** Its `channel` text becomes
  the channel locator holding the same text, its attachments list or its
  `attachmentsJson` and `blocksJson` pick the message type, and its other
  options take version 2's names: `thread_ts` with `reply_broadcast` becomes
  Reply to a Message, `icon_emoji` or `icon_url` the custom bot photo, and
  `username` the custom bot name. The node imports at version 2 and exports
  there. A version 1 setting with no version 2 equivalent makes the node a
  placeholder that names it.
- **Slack OAuth2 acts as the bot.** An n8n Slack node on OAuth2 imports onto
  `slackOAuth2Api`, which Connect signs in with Slack's OAuth v2. n8n's
  credential sent the token of the person who connected it; this one sends the
  app's bot token, so a message shows the bot as its author and History and
  Replies read only the channels the bot is in. The import says so on each
  node that posts or reads a channel.
- **Search needs a user token.** Slack's `search.messages` refuses a bot token
  with `not_allowed_token_type`, and the node's error says what to do: on
  `slackOAuth2Api`, keep `search:read` in **User scopes** and connect again; on
  `slackApi`, paste a user token (`xoxp-`) with `search:read`. Slack's newer
  `assistant.search.context` is not used.
- **A limit n8n left at its default is said once.** n8n leaves a limit at its
  default out of the file. For Replies, Get Many and Search the import notes
  that this node then returns up to 100; set the limit if the workflow needs
  another number.
- **Slack's rate limit is waited out.** A `429` with a `Retry-After` of 60
  seconds or less is retried after that wait, three times at most; a longer
  wait fails the node with the wait Slack named.

**The Facebook Graph API node** imports from n8n's versions 1 and 1.1 under its
own parameter names: Host URL, HTTP Request Method, Graph API Version, Node,
Edge, Send Binary File with its Input Binary Field, and the Fields, Query
Parameters and Query Parameters JSON options. It signs in with a **Facebook
Graph API** credential (`facebookGraphApi`, field `accessToken`), sent as the
`access_token` query parameter and held to `graph.facebook.com` and
`graph-video.facebook.com`. A query parameter named `access_token` in the step
replaces the credential's token for that request, which is how a page token
read earlier in the workflow is used.

- **One request per item**, and the item is Graph's JSON answer, error objects
  in a 2xx answer included (a batch answer reports each call's error that
  way). An answer that is not an object, such as `true`, arrives as
  `{"data": ...}`. The token never reaches the item: Graph writes it into a
  list's `paging.next` and `paging.previous` links, and the node takes the
  `access_token` parameter out of them, keeping the cursors, and replaces it
  with `**hidden**` anywhere else it appears.
- **The path is built from its parts.** The version comes first when it is set,
  then the node split at `/` with each part escaped, then the edge as one
  segment, so an edge holding `/` is sent as `%2F`. A `.` or `..` part is
  refused rather than sent. An empty Node calls the API's root
  (`https://graph.facebook.com/`, or `/v22.0/` with a version), which is what a
  batch request posts to. With no version, Meta answers with the app's default
  API version.
- **A `%` in the node or edge is read as the source version read it.** Version
  1.1 of n8n's node sends it as it is (`100%` goes as `100%25`), and so does a
  node made here; version 1 reads `%XX` as an escape first (`a%2Fb` stays one
  segment). The importer records which on the node, and the export writes the
  version whose reading the node has, so a node goes back to n8n behaving as it
  does here.
- **Query parameters are applied in order**: the fields joined with commas (for
  GET only, as n8n shows them only for GET), then the Query Parameters list,
  then the Query Parameters JSON, each replacing a name set before it. Query
  Parameters JSON that does not parse, or that is a list, a text or a number
  rather than an object, fails the item. n8n sends the request without JSON
  that does not parse, and spreads a list or a text into parameters named by
  position, `0=…&1=…`.
- **A file goes up as multipart form data** with POST, under the field `file`, or
  the one named before a colon (`source:data`), with the binary's file name and
  content type. It is streamed from the binary store, and one request carries at
  most 25 MiB, which the default 30-second outbound timeout can carry; a larger
  video belongs in Meta's resumable upload, which n8n's node does not send
  either.
- **A Graph error fails the item** with Graph's message, type, code, subcode and
  trace ID. The token is never in the error.
- **Continue on fail puts them in a different place.** n8n's node continues
  with an item holding `statusCode` and Graph's error fields (`message`,
  `type`, `code`, `error_subcode`, `fbtrace_id`) at the top of its JSON. Here
  they are under the item's `error` object, beside the message and the node,
  with the status as `httpCode` written as text (`"400"`) and `code` and
  `error_subcode` as Graph's numbers. A flow that branches on `{{ $json.code }}`
  or `{{ $json.statusCode }}` after this node reads `{{ $json.error.code }}`
  and `{{ $json.error.httpCode }}` instead; the importer flags every such node.

What imports as an issue to resolve, rather than silently:

| From n8n | Import |
| --- | --- |
| OAuth2 (`facebookGraphApiOAuth2Api`) | Blocking: attach an access token credential instead. |
| `allowUnauthorizedCerts` on, or set by an expression | Blocking: certificates are always verified. |
| A host other than the two Graph hosts, a method other than GET, POST or DELETE, or a version that is not like `v22.0` | Blocking. |
| Query Parameters JSON that does not parse or is not an object | Blocking. |
| Continue on fail, or On Error set to continue | Lossy: the error fields are under `error`, the status as text. |
| Send Binary File with GET or DELETE | Lossy: the request goes without the file. |
| The Fields option with POST or DELETE | Dropped: n8n sends it for GET only. |
| An option n8n's node does not read | Dropped. |

**The Slack Trigger** receives Slack's Events API. Activate the workflow, paste
its webhook URL into the Slack app's Event Subscriptions page, and put the app's
Signing Secret in the `slackApi` credential. Every request is checked against
that secret before anything reads it: the signature is an HMAC-SHA256 over the
version, the timestamp and the exact bytes of the body, a timestamp more than
five minutes old or ahead is refused as a replay, and a trigger whose credential
has no signing secret refuses every request. Slack's `url_verification`
challenge is answered, but only when it is signed. The item is the event
itself, so `$json.text` and `$json.channel` read as they do in n8n. Trigger On,
Watch Whole Workspace, the channel and the users to ignore are applied; an
event outside them is acknowledged and not run. So is what this Slack app itself posts,
shares or reacts to, and a change to one of its messages, because a workflow that answers in the channel it
watches would answer itself without end. n8n starts on it. Turn on **Include the
App's Own Messages** where you want that. Downloading files and resolving
IDs to names are not done, and the import names each.

**The WhatsApp Trigger** receives a WhatsApp Business Account's webhook. Its
`whatsAppTriggerApi` credential holds the Meta app's App Secret and a verify
token you choose. Meta's callback check, a `GET` carrying `hub.mode`,
`hub.verify_token` and `hub.challenge`, is answered with the challenge only when
the token matches. Every delivery must carry `X-Hub-Signature-256`, an
HMAC-SHA256 of the exact body under the App Secret, and one without it, or with
another signature, is refused and starts nothing. n8n subscribes the app to the
callback when the workflow is activated; this server does not, so you enter the
webhook URL and the verify token in the Meta app's WhatsApp configuration
yourself, which the import says. Each selected change in a delivery becomes one
item: the change's value with its `field` beside it. What became of a message you
sent (sent, delivered, read) comes from Meta with the `messages` field too, and
starts the workflow only when **Message Status Updates** names that status. The
import carries the option. Without it n8n starts on every status, and the import
says so.

**Airtable** imports with the parameter names of n8n's version 2 node (2, 2.1
and 2.2), so the base and table locators, the columns mapper and the options
cross as they were written. It runs the six record operations: Create, Create or
Update (`upsert`), Update, Delete (`deleteRecord`), Get and Search. It signs in
with an **Airtable Personal Access Token** credential (`airtableTokenApi`, field
`accessToken`), which is held to `api.airtable.com`; create the token with the
`data.records:read` and `data.records:write` scopes, and `schema.bases:read` for
the base, table and column pickers.

- **Records come out one per item.** Create, Update and Create or Update give
  Airtable's own record, `{id, createdTime, fields}`, so a field reads as
  `$json.fields.Name`; Delete gives `{id, deleted}`. Get and Search have an
  **Output Layout**: *Fields Under fields* is that same shape, and *Fields
  Beside id* puts the fields next to `id` and `createdTime`, so a field reads as
  `$json.Name`. n8n flattened before version 2.2 and nests from 2.2, so a node
  imported at 2 or 2.1 arrives set to *Fields Beside id* and the expressions
  after it keep reading; so does one whose operation is an expression, since
  it may read. On export the layout chooses the version written: 2.1 for
  beside, 2.2 for under.
- **Writes go ten records to a request**, Airtable's limit, across the node's
  items, and each output record is paired with the item that wrote it. When
  Airtable refuses a request for a value in it, the records are sent again one
  at a time, so only the item at fault fails: under Continue on fail it becomes
  that item's error item, with `httpCode` and Airtable's error type and message,
  and the rest are written. Without it, the node stops at that item and sends
  nothing after it. A 404 for a table or base Airtable cannot find fails the
  whole request, with no record-by-record retry; only a request that addresses
  records by ID is split on a 404, to find the missing record.
- **Automatic mapping sends every key of the item**, less Ignore Fields From
  Input, as n8n does: an `id` key is sent as a field (a table may have one),
  except when `id` is the matching column. Add `id` to Ignore Fields From Input
  when the items come from an Airtable read.
- **Update and Create or Update find records by the matching columns.** `id`
  addresses a record directly, and any other matching column beside it is
  written as a value. Any other column makes Update read the table once, with
  the matching columns of every item, and match each item against it as text (a
  number matches its text, a list matches a value it holds); Update All Matches
  writes every match, and an item that matches nothing fails. An empty value
  matches no record, so a blank in the input never updates every blank row.
  Create or Update on other columns is Airtable's own merge (`performUpsert`, at
  most three columns); when a value matches more than one record, the node
  updates the first, or all with Update All Matches. On a computed column (a
  formula or an auto number), which no write may carry, the node matches the
  table itself, updates what matches and creates what does not. Create or Update
  by `id` creates the record when the ID is empty, is not a record ID, or names
  no record Airtable has; a value Airtable refuses fails the item.
- **Search reads a hundred records a page**, following Airtable's offset, and
  stops at the limit when Return All is off. It runs once per item, as n8n's
  2.1 and 2.2 do; a node imported at 2.0, which searched once, arrives with
  Execute Once set. One run reads at most 100,000 records, across its searches
  and the table read for matching; past that it fails and says so, so narrow
  the read with a formula, a view or a limit.
- **Requests to a base are paced** at least 200 ms apart, Airtable's five a
  second per base, across every Airtable node and run in the KilasFlow process;
  other processes and other clients of the same base are not counted. A 429 is
  retried three times, after the `Retry-After` Airtable sends (at most 60
  seconds) or after 2, 10 and 30 seconds, and every request to the base waits
  with it. A request still rate limited after that fails, and the run sends
  nothing more to the base: under Continue on fail the remaining items fail at
  once with the rate limit instead of each waiting it out again.
- **Manual columns take their column's type.** Text set for a number, checkbox,
  list or object column is sent as that type when it reads as one plainly; a
  value that resolves to nothing is left out, and an empty value clears a
  number, checkbox, list or object column. Typecast hands the rest to Airtable.

What imports as an issue to resolve, rather than silently:

| From n8n | Import |
| --- | --- |
| Version 1 (`append`, `update`, `list`, `read`, `delete`) | Rewritten onto the version 2 names, nested records. *All fields* becomes automatic mapping and a field list becomes manual columns reading the item's field of that name. Version 1's `list` arrives with Execute Once set, as it searched once. |
| Version 1 `update` sending all fields, with an ID other than the item's own `id` | Blocking: automatic mapping takes the record ID from the item's `id` field. |
| Version 1 `bulkSize` | Dropped: the node always sends ten. |
| An API key (`airtableApi`, version 1's default) | Blocking: Airtable retired API keys. Create a personal access token. |
| OAuth2 (`airtableOAuth2Api`) | Blocking: attach a personal access token credential instead. |
| The Base resource (list bases, get a schema) | Blocking. |
| Downloading attachments (`downloadFields`, `downloadAttachments`) | Blocking: each attachment's `url` is in the record, for an HTTP Request node to fetch. |

The Airtable Tool form for an AI Agent (`n8n-nodes-base.airtableTool`) imports
onto the node's tool form, `kilasflow.airtableTool`; see the AI section below.
The Airtable Trigger is not mapped and imports as a placeholder.

**WordPress** (version 1) imports with n8n's own parameter names, so a post or
page node runs as written: the title, the Additional Fields and Update Fields,
the options and the expressions inside them cross unchanged, and the defaults
n8n leaves out of an export (a post, Create, and a limit of 5 when Return All
is off) are written down. It calls the site's REST API at
`<Site URL>/wp-json/wp/v2/`, so a site installed in a subdirectory works, and
signs in with a `wordpressApi` credential: the site URL, a username and an
application password (made under Users, Profile, Application Passwords in the
site's admin), sent as HTTP basic auth and held to the site URL's host.

| Runs | Imports as a placeholder |
| --- | --- |
| Post and Page: Create, Get, Get Many (Return All, or a limit, with n8n's filters), Update and Delete (to the trash, or for good with Force). One item out per post or page. | OAuth2 sign-in. The User resource. A field or option the node does not send. A node that switches certificate checks off or may (`allowUnauthorizedCerts` as `true`, `"true"` or an expression). The agent-tool form, `n8n-nodes-base.wordpressTool`, which has no native counterpart yet. |

- **A create with no title blocks.** WordPress needs one and n8n would not run
  it either, so the node imports with a blocking diagnostic on `title` and no
  title is made up.
- **Only fields that hold something are sent**, as n8n's node does: an empty
  content, a `false` Sticky or an empty category list is left out
  rather than sent as a change. The Template collection is the exception, as
  it is in n8n: once it is there it is sent, and an empty template puts the
  theme's default back.
- **Get Many asks for no more than it needs.** A limit above 100 (WordPress's
  most per request) pages through, and Return All reads 100 at a time until the
  site's `X-WP-TotalPages`. n8n's node asks for the limit in one request, which
  WordPress refuses above 100.
- **IDs are numbers.** A post, page, author, parent, media, category or tag ID
  that is not a whole number of at least 1 fails that item with its name; an
  author, parent or media ID left at the number 0 counts as not set and is not
  sent, as n8n leaves it out. A menu order is a position, not an ID, and may
  be zero or below.
- **Categories, tags and authors are typed as IDs.** There are no pickers that
  list the site's: each is a text field that takes the IDs separated by
  commas (`3, 9`), or an expression that gives a list or such text. n8n saves
  a picked list as `[3, 9]`; it imports as `3, 9` and exports back as the
  list.
- **A write is not sent on through a redirect.** Go, like most HTTP clients,
  repeats a create, update or delete answered with a 301 or 302 as a read,
  which would report the change as made when nothing changed. So a write
  that WordPress answers with a redirect fails the item, naming the status
  and where the site pointed, and, when that is the REST API, the site URL to
  set on the credential. Reads still follow redirects on the site's own host.
- **Certificates are always checked.** n8n's credential can skip the site's
  certificate check; this server's has no such field, so give the site a valid
  certificate.
- **The site URL must be `https://`.** Basic auth puts the application
  password on every request, so over `http://` it would cross the network
  unencrypted. The node refuses an `http://` site URL unless the site is on
  this machine (`localhost`, a `.localhost` name or a loopback address).
- **A post delete exports with a note.** n8n's node runs it, but n8n's editor
  lists Delete for pages only, so the export says the operation will not show
  among a post's operations there.


**Microsoft Outlook** imports onto a node that reads mail through Microsoft
Graph under version 2's parameter names, so a version 2 or 2.1 node runs as
written: the message, draft and folder IDs (typed, picked from n8n's list,
or given as an Outlook web link), the recipients, the Additional Fields and Update Fields,
the Filters and Search of Get Many, the options and the expressions inside them
cross unchanged, and an export writes them back as they came, at version 2.1
for a node that came in at version 1. It signs in with a
`microsoftOutlookOAuth2Api` credential: press **Connect** after giving your own
Microsoft Entra app registration's client ID and secret, and the tenant to
sign in under (`common` unless you set one; the app's redirect URI is the one
the credential form shows). The token is sent only to `graph.microsoft.com`.
The node acts on the signed-in mailbox, or on the shared mailbox named on the
credential.

| Runs | Imports as a placeholder |
| --- | --- |
| Message: Get, Get Many, Update (read, categories, importance, recipients, subject, body), Move, Delete, Reply (to all or the sender, sent or kept as a draft, with attachments) and Send (with attachments up to 3 MB, custom headers, and Save to Sent Items). Draft: Create and Send. Folder: Get Many. Folder Message: Get Many. Download Attachments puts each file attachment in the item's binary data, one at a time up to `binary.max_bytes`, and names an attached Outlook item or link, which is not a file, under `skippedAttachments`. | Signing in with the Microsoft OAuth2 (Graph) credential or a service principal, and so the Mailbox picker. The Calendar, Contact, Event and Message Attachment resources. Send and Wait for Response. Draft Get, Update and Delete. Folder Create, Get, Update and Delete. Get MIME Content and Include Child Folders. A field or filter the node does not send, and a body (Body Content or its type) on a reply to everyone, whose text is its message. |

- **Version 1 is rewritten where it reads the same.** Its Send, Update, Move,
  Delete, Draft Create, Folder and Folder Message Get Many and Reply All
  import as version 2: Fields becomes the Fields output, Filter becomes a
  custom filter, a prefix for attachments switches Download Attachments on, a
  reply's comment becomes its message and Send off keeps it as a draft, and a
  draft's message ID becomes its draft ID. A version 1 reply to the sender
  only, which sends its comment together with a rewritten message, Get MIME
  Content, attachments, the folder operations beside Get Many, attachment
  download on a single Get (which in n8n stops after the first item) and a
  field list given as an expression import as the placeholder.
- **Get Many pages to the limit.** It asks for up to 100 messages at a time and
  follows Graph's next link until the limit, or until everything with Return
  All, for at most 100 pages. A next link that leaves Microsoft Graph is not
  followed.
- **A custom filter is grouped.** Joined to the other filters it is put in
  parentheses, so an `or` in it cannot loosen them.
- **Update checks every field before it moves the message**, so a field it
  refuses leaves the message where it was.
- **Search refuses a double quote.** Graph's `$search` takes the search as one
  quoted phrase, so a search holding `"` fails the item rather than changing
  the query.
- **A write is not sent on through a redirect**, and a refusal names Graph's
  status, error code and message, with the token scrubbed.

**Microsoft Excel 365** imports onto a node that works on workbooks in the
signed-in account's OneDrive through Microsoft Graph, under version 2's
parameter names, so a version 2 to 2.3 node runs as written: the workbook,
sheet and table IDs, the range, key row and data start row, the columns to
send, the options and the expressions inside them cross unchanged, and an
export writes them back at version 2.3. It signs in with a
`microsoftExcelOAuth2Api` credential: press **Connect** after giving your own
Microsoft Entra app registration's client ID and secret and the tenant, as
for Outlook. Connect asks for `Files.ReadWrite`, and the token is sent only to
`graph.microsoft.com`.

| Runs | Imports as a placeholder |
| --- | --- |
| Workbook: Get Many (the drive's `.xlsx` files), Add Sheet. Sheet: Get Many, Get Rows (a range or the used range, with a key row and a data start row, or raw), Append (mapped from the item's fields, from the columns you define, or raw rows). Table: Append (at an index if one is set), Get Rows (with a column filter), Get Columns, Lookup (the first match or all matches). | A sign-in other than the Excel OAuth2 credential. Workbook Delete, Sheet Clear, Delete, Update and Append or Update, Table Convert to Range and Delete. A field or option the node does not send. A version 1 node that picks its resource or operation with an expression. |

- **Version 1 is rewritten where it reads the same.** Get Content becomes Get
  Rows with its range, key row and data start row, and Add Row becomes Table
  Append mapped from the item's fields. A version 1 Get Content whose data
  start row is not below its key row imports with a note, since version 2
  reads it differently.
- **Append is one request for all the items.** A sheet append writes the rows
  below the used range, under the header row's column names, and refuses an
  empty sheet unless the rows are raw; a table append adds the rows at the end
  or at the index you set. Each output item is paired to the item it came from.
- **Get Rows pages to the limit.** It asks for up to 100 rows at a time, for at
  most 1000 pages.
- **A range is checked before it is sent.** It must be a cell, a block such as
  `A1:C9` or whole rows such as `2:9`, within Excel's last column (`XFD`) and
  row.

**Google Sheets** (version 4 and later) imports with n8n's own parameter names.
On the Sheet resource it reads, appends, updates (or appends or updates),
deletes and clears rows, adds a tab (**Create**: title, hidden, right to left,
the tab's ID, its position and its color) and deletes one (**Delete**, n8n's
`remove`). On the Document resource it creates a spreadsheet (**Create**:
title, its first tabs and the `locale` and `autoRecalc` options) and deletes
one (n8n's `deleteSpreadsheet`), which returns `{"success": true}`. A tab that
n8n's Create names none for is written down as `n8n-sheet`, n8n's default.

- **Deleting a spreadsheet goes through Google Drive.** The Sheets API has no
  delete, so the node asks Drive to delete the file, which needs the
  `drive.file` scope: a Google Sheets OAuth2 credential connected before this
  scope was added has to be connected again, and only the file's owner can
  delete it. A service account asks for that scope for the delete alone.
- **A column whose text has `{{ }}` but is not set to be an expression** is written
  into the cell as that text, as in n8n. The report names it, since a value was
  probably meant.
- **An AI Agent's Google Sheets tool does not create or delete spreadsheets or
  tabs**, so a `googleSheetsTool` that does is **blocking**.
- **Version 1 and 2 nodes** are rewritten onto version 4's parameters for the
  row operations; their tab create and remove, and their spreadsheet resource,
  are **blocking**, and so is a node with no spreadsheet chosen. A version 3
  node is **blocking** too.

**Notion** (versions 2 to 2.2) imports with n8n's own parameter names, so a
database page, page, database or block node runs as written: the IDs and links
in **By URL**, **By ID** or picked from the list, the property rows, block
rows, manual conditions, JSON filter, sorts and options, and the expressions
inside them cross unchanged, and an export writes them back at version 2.2.
The hidden type n8n stores on each property and condition row says only what
its `Name|type` key says, so it is left behind and n8n fills it in again. It
signs in with the `notionApi` credential: an internal integration's secret,
sent as a bearer token to `api.notion.com` only. Share each page or database
the workflow reads or writes with the integration in Notion (**⋯ →
Connections**); Notion answers 404 for anything else.

| Runs | Imports as a placeholder |
| --- | --- |
| Database Page: Create (the title, property rows and text blocks), Get, Get Many (no filter, a manual filter matching any or all conditions, or a JSON filter; property and timestamp sorts), Update (property rows and the icon). Page: Create (under a parent page, with text blocks), Get, Archive (moves it to the trash), Search (by title, keeping pages or databases, sorted by last edit). Database: Get, Get Many, Search. Block: Append (paragraphs, headings, bulleted and numbered list items, to-dos, toggles and quotes), Get Many (optionally with nested blocks). | Version 1. An OAuth2 sign-in. The User resource, and an operation not in that list. A property it does not write (formula, rollup, created or edited time or user, unique ID), a mention or equation in rich text, a block type it does not write, a condition its property type does not take, a JSON filter Notion would refuse, Download Files on, or any parameter, row field or option the node does not read. |

- **A database is read through its data source.** The node speaks Notion API
  version 2026-03-11, where a database holds one or more data sources and the
  data source holds the properties and pages. A database ID or link, as n8n
  saved it, is resolved to its data source once per run; the ID of a data
  source works too. A database with several data sources fails the item and
  names them, so the workflow can be pointed at one.
- **Simplify outputs plain values.** A page comes out as its `id`, `name` and
  `url` and one `property_<name>` per property, the name in snake case: text
  as text, select and status as the option name, multi-select, people,
  relations and files as lists of names, IDs and links, a date as its start
  or, for a range, its start and end, formulas and rollups as their value.
  Off, the node outputs Notion's whole answer. Notion's answers at 2026-03-11
  differ from n8n's older version where Notion changed them: `archived` is
  `in_trash`, and a database's properties are on its data source.
- **Get Many pages to the limit.** It asks for up to 100 results at a time,
  following Notion's cursor, and stops at the limit, or with Return All at
  10,000 results, past which it fails rather than read on.
- **Nested blocks come after their parent.** With Also Fetch Nested Blocks on,
  each block's children follow it, depth first, in one flat list, each with
  its parent's ID in `parent_id` as n8n outputs them (the asked-for block's
  own children carry its ID), and the limit counts them all. A child page's
  content is not read, as in n8n. Unlike n8n, nesting is followed down to 10
  levels; a block deeper than that keeps `has_children` and is not read. The
  import notes this.
- **Simplify Output on blocks.** From version 2.1 n8n simplifies listed
  blocks unless Simplify Output is off, and the import writes that setting
  down: the native node's is off by default, and version 2, which has no such
  setting, stays off. Simplified, a block carries `root_id` (the block asked
  for), loses `created_time`, `last_edited_time` and `created_by`, and has its
  text as `content`: a child page's or database's title, or its text joined.
  As in n8n, a child page or database and a block in Notion's old `text`
  field lose their type object. Notion now answers with `rich_text`, which
  n8n leaves alone; here such a block also gets `content` and keeps its type
  object, so an expression written against n8n's output still works. A node
  imported at 2 and then set to simplify is exported at 2.1.
- **A rate limit is waited out.** A 429 is retried after the `Retry-After`
  Notion sends (at most a minute) up to four times, and a refusal names
  Notion's status, code and message.
- **Filters are checked before they are sent.** A manual condition must name
  its property as `Name|type` and use a condition that type takes; a JSON
  filter must be an object of property or timestamp conditions, with `and`
  and `or` lists of 1 to 100 entries at most two deep.

**Reddit** (version 1, its only version) imports with n8n's own parameter
names, so a node runs as written: the subreddit, title, text, URL, IDs,
keyword, limit, filters and the expressions inside them cross unchanged, and
the defaults n8n leaves out of an export (the Post resource, each resource's
first operation, a text post, a search inside the subreddit, a subreddit's
About, the profile's Identity and a user's About) are written down. It signs
in with a `redditOAuth2Api` credential: create a **web app** at
reddit.com/prefs/apps with this instance's redirect URL, give its client ID
and secret, and press **Connect**. Requests go only to `oauth.reddit.com`,
through the outbound guard, with a User-Agent that names KilasFlow.

| Runs | Imports as a placeholder |
| --- | --- |
| Post: Create (text or link, with Resubmit), Delete, Get, Get Many (a subreddit's own listing, or Hot, New, Rising or Top), Search (in a subreddit or all of Reddit, with a sort). Post Comment: Create, Get Many (a post's top-level comments), Reply, Delete. Profile: Get (Identity, Karma, Preferences, Trophies). Subreddit: Get (About, Rules), Get Many (trending, by keyword, or popular). User: Get (About, Overview, Submitted, Comments, Gilded). | An image post. The profile's Blocked Users, Friends and Saved. A resource, operation, parameter or option the node does not read. A version other than 1. |

- **Get Many pages with Reddit's `after` cursor.** It asks for up to 100
  entries at a time, no more than is left of the limit, and stops when Reddit
  hands out no cursor, or the same one twice. Return All stops with an error
  after 100 pages rather than reading without end; set a limit.
- **A rate limit is waited out.** A `429` is sent again after the reset
  Reddit's `X-Ratelimit-Reset` header names (or `Retry-After`, or 2, 5 and
  10 seconds), at most three times and never longer than a minute each; a
  page that spends the allowance makes the next request wait for the reset.
- **A refusal carries Reddit's words.** A submission Reddit refuses with a
  `200` and an errors list, such as a subreddit that does not exist, fails
  the item with Reddit's code and message; other refusals name the status
  and Reddit's message, scrubbed of the token.
- **Names and IDs are checked before they are sent.** A subreddit, username,
  post ID or comment ID that is not one (with or without its `r/`, `u/`,
  `t3_` or `t1_` prefix) fails the item without a request.
- **Output.** Create returns what Reddit made (its ID, fullname and URL);
  Delete returns `{"success": true}`; a listing outputs one item for each
  entry's data; trending subreddits output one item for each name.

**APITemplate.io** (version 1, its only version) imports with n8n's own
parameter names: the template ID, the overrides or properties given row by row
or as JSON (`jsonParameters`, `overridesJson`, `propertiesJson`), Download with
its output field and file name, and the expressions inside them cross
unchanged. It signs in with an `apiTemplateIoApi` credential, the account's API
key, sent as the `X-API-KEY` header to `rest.apitemplate.io` over `https` only.
n8n's node calls APITemplate.io's version 1 API, which APITemplate.io no longer
supports; this one calls version 2 (`/v2/create-image`, `/v2/create-pdf`), which
takes the same bodies.

| Runs | Imports as a placeholder |
| --- | --- |
| Image: Create (overrides, an empty list when none are given). PDF: Create (properties, at least one). Download of the file the answer links to into a binary field. | Account: Get. A resource, operation, parameter or option the node does not read. A version other than 1. |

- **Download goes without the key.** The file is fetched from the
  `download_url` in APITemplate.io's answer through the outbound guard, which
  refuses a private address, and with no credential: the key is only ever sent
  to the API. Its name is Options > File Name, or the link's last segment.
- **A rate limit is waited out.** A `429` is sent again after its
  `Retry-After` (or 2, 5 and 10 seconds), at most three times and never longer
  than 30 seconds each.
- **A refusal carries APITemplate.io's words.** A non-2xx answer, or a `200`
  whose `status` is `error`, fails the item with APITemplate.io's message,
  scrubbed of the key.
- **The template ID is typed.** n8n lists the account's templates in a
  dropdown; here the field takes the ID from APITemplate.io's Manage
  Templates page, and an imported ID carries as it was.
- **Regional hosts are not offered.** The node calls the default
  `rest.apitemplate.io`; an account that must use a regional host
  (`rest-de`, `rest-us` and the like) is not served yet.

**GitHub** (versions 1 and 1.1) imports with n8n's own parameter names, so an
issue, file, release or review node runs as written: the fields, the
Additional Fields, Edit Fields and filters, and the expressions inside them
cross unchanged, and the defaults n8n leaves out of an export (Access Token,
the Issue resource, each resource's first operation, and a limit of 50 when
Return All is off) are written down. It signs in with the `githubApi`
credential: a personal access token (classic or fine-grained) sent to the
credential's **GitHub server**, `https://api.github.com` unless you run GitHub
Enterprise Server, where it is `https://<host>/api/v3`. The token is held to
that host.

| Runs | Imports as a placeholder |
| --- | --- |
| Issue: Create, Create Comment, Edit, Get, Lock. File: Create, Edit, Delete (each a commit, on a branch if one is set, with an author and a committer), Get (into a binary field, or GitHub's answer with the content in base64), List. Repository: Get, Get License, Get Profile, List Popular Paths, List Referrers, Get Issues and Get Pull Requests (with n8n's filters). Release: Create, Delete, Get, Get Many, Update. Review: Create, Get, Get Many, Update. User: Get Repositories, Invite (to an organization). Organization: Get Repositories. | A resource or an operation not in that list. A field in Additional Parameters, Additional Fields, Edit Fields or the filters that the node does not send. A sign-in other than a token or OAuth2. The agent-tool form, `n8n-nodes-base.githubTool`, and the GitHub Trigger, which have no native counterpart yet. |

- **OAuth2 imports set to Access Token, blocking.** GitHub's REST API answers
  a token as it answers OAuth2, so the node imports runnable once a
  `githubApi` credential is attached; the blocking diagnostic on
  `authentication` says so. The export writes Access Token.
- **What an operation needs blocks until it is set.** An owner, a
  repository, a title for a new issue, a file path and commit message for a
  commit, a tag for a release and so on: a node without one imports with a
  blocking diagnostic naming the field, and nothing is made up.
- **The owner and the repository are a name or a link.** Version 1 keeps
  them as text, version 1.1 as a picker; both import as the name, which the
  node reads, and a link in any form GitHub shows (`https://github.com/octo/hello`,
  with `.git`, a `/tree/...` path or an Enterprise host) works in either mode.
  There is no picker that lists your repositories, so n8n's list mode imports
  as the name it picked and exports in name mode. The export is at version
  1.1, whose locators n8n reads.
- **Labels and assignees are lists.** n8n saves them as rows,
  `[{"label": "bug"}]`; they import as a list of text and export back as the
  rows.
- **Listings ask for no more than they need.** A limit is sent as GitHub's
  `per_page` (100 at most, paging on above that), and Return All follows
  GitHub's `Link` header up to 10,000 results, failing with a message that
  says to narrow the listing beyond that rather than stopping short in silence.
- **The token goes to the GitHub server only.** A next-page link or a
  redirect to another host is not followed, and a create, edit or delete
  that GitHub answers with a 301 or 302 fails the item rather than being
  repeated as a read. A 307 or 308, which GitHub answers a write to a renamed
  repository with, is followed on the same server.
- **The server must be `https://`.** It may be `http://` only on this machine.
- **Refusals say what to do.** A used-up rate limit names the time it resets,
  a token without a permission names the one GitHub asks for, an edit or a
  delete of a file that is not there says to use Create, a create over an
  existing file says to use Edit, and an edit that another push made stale
  (409) says to run the node again.
- **A file over 1 MB is read in full.** GitHub leaves such a file's content
  out of its answer; the node reads it through the raw media type into the
  binary field. A commit's content is at most 25 MiB.
- **An empty repository lists nothing.** Listing the files of a repository
  with no commits gives no items instead of failing, and Create makes its
  first file.

**Supabase** (version 1) imports with n8n's own parameter names, so a row
node runs as written: the table, the conditions, the filter string and its
parameters, the columns to send, and the expressions inside them cross
unchanged, and the defaults n8n leaves out of an export (Secret Key, the Row
resource, Create, Define Below, Build Manually with Any Filter, and a limit
of 50 when Return All is off) are written down. It talks to your project's
REST API (PostgREST, under `/rest/v1`) with the `supabaseApi` credential the
Supabase Vector Store uses: the project URL and a secret or service role key,
sent as `apikey` (and, for a legacy JWT key, also as a bearer token) and held
to the project's host.

| Runs | Imports as a placeholder |
| --- | --- |
| Row: Create, Get, Get Many, Update, Delete. Filters built from conditions (Equals, Not Equals, Greater/Less Than (or Equal), LIKE, ILIKE, Is, Full-Text with any of the four search functions), matching any or all of them, or written as a string with `$1`, `$2` parameters; Get Many with no filter too. Rows sent by auto-mapping the item (less the inputs to ignore) or column by column. A custom schema. | A resource, an operation, a filter mode, a match type, a condition, a search function or a way to send a row not in that list, or a key in a condition or column row the node does not read. A sign-in other than a secret key or OAuth2. |

- **OAuth2 imports set to Secret Key, blocking.** The REST API answers a key
  as it answers OAuth2, so the node imports runnable once a `supabaseApi`
  credential is attached; the blocking diagnostic on `authentication` names
  the project's URL from its project reference. The export writes Secret Key.
- **What an operation needs blocks until it is set.** A table, Get's select
  conditions, the filter of an Update or a Delete, a condition's column and
  comparison, a full-text condition's search function and a column's name:
  a node without one imports with a blocking diagnostic naming the field.
  An Update or Delete whose filter chooses no row by any column is refused
  when it runs too, as it would change every row of the table, and so is
  one whose filter string has a dotted key such as `items.id=eq.5`: PostgREST
  applies an embedded resource's filter to the embedded rows only, so it
  would not narrow the rows written.
- **Values arrive as written.** A condition's column and value are quoted
  for PostgREST when they hold a comma, a dot, a colon, parentheses, a
  quote, a backslash or a brace, are empty or have space at an end, and
  every query part is percent-encoded, so `Smith, J. (Jr)` or `Zoë` matches
  itself. A `$1` in a filter string is put in as a value, and only where a
  value goes: after a top-level operator (`name=eq.$1`), after a
  condition's operator inside a logic tree, or in an `in` list; a parameter
  anywhere else (`id=$1`, `or=($1)`) is refused, so it cannot choose the
  operator or the filter. Inside a logic tree's parentheses it is quoted
  when it holds a reserved character or a space, and an `&` or `=` in it
  cannot add a filter. Write a filter string as text, not pre-encoded. Is takes `null`,
  `not_null`, `true`, `false` or `unknown`.
- **Conditions are one logic tree.** Any Filter sends `or=(...)` and All
  Filters `and=(...)` for every operation, where n8n sends an Update's or a
  Delete's all-filters as one query parameter per column; the rows matched
  are the same, and a column given twice is kept twice instead of the last
  one winning.
- **One request per item.** A Create sends each item's row on its own
  request instead of n8n's one batch for all items, so each output row stays
  paired with its input; the table name, like every parameter, is read for
  each item rather than from the first.
- **Get Many reads past a short page.** Pages of up to a thousand rows are
  read by offset until one comes back empty, so a project whose max-rows
  setting answers fewer is read in full, at the cost of one request more at
  the end. Return All fails past 100,000 rows rather than stopping short in
  silence, and after a thousand requests, which a project answering fewer
  than a hundred rows a request reaches first; that error names the page
  size, and raising the project's max-rows setting or setting a limit gets
  past it. Set Order By when reading more than a page, or rows can repeat or
  go missing between pages.
- **Numbers keep every digit.** A number from the table comes out as a
  number when a float64 holds it exactly as written, and as its text
  otherwise: an integer past 2^53 (a large `bigint` id) or a `numeric` value
  whose digits a float64 would round, such as `123.4500000000000000001`. A
  column can so hold both types across rows; compare such values as text.
- **Refusals say what to do.** An unknown table names the table and says a
  table outside `public` needs Use Custom Schema; a schema the API does not
  expose says to expose it; a refused key or a row-level security refusal
  says which; any other error gives PostgREST's code, message, details and
  hint, with the operation and the table.
- **No redirect is followed,** so the key goes to the project's host alone.
- **No pickers.** There is no list of tables or columns to choose from; type
  the table's and the columns' names as PostgreSQL has them, capitals
  included.

### AI

| n8n node type | KilasFlow node type |
| --- | --- |
| `@n8n/n8n-nodes-langchain.agent` | `kilasflow.agent` |
| `@n8n/n8n-nodes-langchain.agentTool` | `kilasflow.agentTool` |
| `@n8n/n8n-nodes-langchain.modelSelector` | `kilasflow.modelSelector` |
| `@n8n/n8n-nodes-langchain.chainLlm` | `kilasflow.chainLlm` |
| `@n8n/n8n-nodes-langchain.chainSummarization` (1, 2, 2.1) | `kilasflow.chainSummarization` |
| `@n8n/n8n-nodes-langchain.informationExtractor` (1 to 1.2) | `kilasflow.informationExtractor` |
| `@n8n/n8n-nodes-langchain.textClassifier` (1, 1.1) | `kilasflow.textClassifier` |
| `@n8n/n8n-nodes-langchain.sentimentAnalysis` (1, 1.1) | `kilasflow.sentimentAnalysis` |
| `@n8n/n8n-nodes-langchain.openAi` (1 to 1.8, 2 to 2.3) | `kilasflow.openAi` |
| `@n8n/n8n-nodes-langchain.googleGemini` (1 to 1.2) | `kilasflow.googleGemini` |
| `@n8n/n8n-nodes-langchain.lmChatOpenAi` | `kilasflow.lmChatOpenAi` |
| `@n8n/n8n-nodes-langchain.lmChatOpenRouter` | `kilasflow.lmChatOpenRouter` |
| `@n8n/n8n-nodes-langchain.lmChatAnthropic` | `kilasflow.lmChatAnthropic` |
| `@n8n/n8n-nodes-langchain.lmChatAzureOpenAi` | `kilasflow.lmChatAzureOpenAi` |
| `@n8n/n8n-nodes-langchain.lmOpenHuggingFaceInference` | `kilasflow.lmOpenHuggingFaceInference` (chat completions) |
| `@n8n/n8n-nodes-langchain.lmChatGoogleGemini` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatMistralCloud` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatGroq` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatDeepSeek` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatXAiGrok` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatOllama` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmOllama` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.outputParserStructured` | `kilasflow.outputParser` |
| `@n8n/n8n-nodes-langchain.outputParserItemList` | `kilasflow.outputParser` (import only) |
| `@n8n/n8n-nodes-langchain.outputParserAutofixing` | merged into the `kilasflow.outputParser` it wraps (import only) |
| `@n8n/n8n-nodes-langchain.memoryBufferWindow` | `kilasflow.memoryBuffer` |
| `@n8n/n8n-nodes-langchain.memoryPostgresChat` | `kilasflow.memoryPostgresChat` |
| `@n8n/n8n-nodes-langchain.memoryRedisChat` | `kilasflow.memoryRedisChat` |
| `@n8n/n8n-nodes-langchain.memoryManager` | `kilasflow.memoryManager` |
| `@n8n/n8n-nodes-langchain.toolHttpRequest` | `kilasflow.httpTool` |
| `n8n-nodes-base.httpRequestTool` | `kilasflow.httpTool` |
| `@n8n/n8n-nodes-langchain.toolWorkflow` | `kilasflow.workflowTool` |
| `@n8n/n8n-nodes-langchain.toolCalculator` | `kilasflow.calculatorTool` |
| `@n8n/n8n-nodes-langchain.toolThink` | `kilasflow.thinkTool` |
| `@n8n/n8n-nodes-langchain.toolWikipedia` | `kilasflow.wikipediaTool` |
| `@n8n/n8n-nodes-langchain.toolSerpApi` | `kilasflow.serpApiTool` |
| `n8n-nodes-base.gmailTool` | `kilasflow.gmailTool` |
| `n8n-nodes-base.postgresTool` | `kilasflow.postgresTool` |
| `n8n-nodes-base.googleSheetsTool` | `kilasflow.googleSheetsTool` |
| `n8n-nodes-base.googleCalendarTool` | `kilasflow.googleCalendarTool` |
| `n8n-nodes-base.googleDocsTool` | `kilasflow.googleDocsTool` |
| `n8n-nodes-base.googleTasksTool` | `kilasflow.googleTasksTool` |
| `n8n-nodes-base.airtableTool` | `kilasflow.airtableTool` |
| `n8n-nodes-base.dateTimeTool` | `kilasflow.dateTimeTool` |
| `n8n-nodes-base.slackTool` | `kilasflow.slackTool` |
| `n8n-nodes-base.supabaseTool` | `kilasflow.supabaseTool` |
| `n8n-nodes-base.dataTableTool` | `kilasflow.datastoreTool` |
| `n8n-nodes-base.rssFeedReadTool` | `kilasflow.rssFeedReadTool` |
| `n8n-nodes-base.telegramTool` | `pack.telegramTool` |
| `@n8n/n8n-nodes-langchain.mcpClientTool` | `kilasflow.mcpClientTool` |
| `n8n-nodes-mcp.mcpClientTool` (community package) | `kilasflow.mcpClientTool` (import only; see below) |
| `@n8n/n8n-nodes-langchain.vectorStorePGVector` | `kilasflow.vectorStorePGVector` (modes insert, load, retrieve, retrieve-as-tool) |
| `@n8n/n8n-nodes-langchain.vectorStorePinecone` | `kilasflow.vectorStorePinecone` (modes insert, load, retrieve, retrieve-as-tool; update is refused) |
| `@n8n/n8n-nodes-langchain.vectorStoreSupabase` | `kilasflow.vectorStoreSupabase` (modes insert, load, retrieve, retrieve-as-tool) |
| `@n8n/n8n-nodes-langchain.vectorStoreQdrant` | `kilasflow.vectorStoreQdrant` (modes insert, load, retrieve, retrieve-as-tool) |
| `@n8n/n8n-nodes-langchain.vectorStoreInMemory` | `kilasflow.vectorStore` (modes insert, load, retrieve, retrieve-as-tool) |
| `@n8n/n8n-nodes-langchain.embeddingsOpenAi` | `kilasflow.embeddings` |
| `@n8n/n8n-nodes-langchain.embeddingsOllama` | `kilasflow.embeddings` (import only) |
| `@n8n/n8n-nodes-langchain.documentDefaultDataLoader` | `kilasflow.documentLoader` |
| `@n8n/n8n-nodes-langchain.textSplitterRecursiveCharacterTextSplitter` | `kilasflow.textSplitter` |
| `@n8n/n8n-nodes-langchain.textSplitterCharacterTextSplitter` | `kilasflow.characterTextSplitter` |
| `@n8n/n8n-nodes-langchain.textSplitterTokenSplitter` | `kilasflow.tokenTextSplitter` (tokens estimated) |
| `@n8n/n8n-nodes-langchain.embeddingsGoogleGemini` | `kilasflow.embeddings` (import only) |
| `@n8n/n8n-nodes-langchain.embeddingsAzureOpenAi` | `kilasflow.embeddingsAzureOpenAi` |
| `@n8n/n8n-nodes-langchain.embeddingsCohere` | `kilasflow.embeddingsCohere` |
| `@n8n/n8n-nodes-langchain.embeddingsMistralCloud` | `kilasflow.embeddingsMistralCloud` |
| `@n8n/n8n-nodes-langchain.embeddingsHuggingFaceInference` | `kilasflow.embeddingsHuggingFaceInference` (Hugging Face's own inference only) |
| `@n8n/n8n-nodes-langchain.embeddingsAwsBedrock` | `kilasflow.embeddingsAwsBedrock` (Titan and Cohere models, with an access key) |
| `@n8n/n8n-nodes-langchain.embeddingsGoogleVertex` | `kilasflow.embeddingsGoogleVertex` (with a service account) |
| `@n8n/n8n-nodes-langchain.rerankerCohere` | `kilasflow.rerankerCohere` (on a store's reranker port) |
| `@n8n/n8n-nodes-langchain.toolVectorStore` | `kilasflow.vectorStoreTool` |
| `@n8n/n8n-nodes-langchain.retrieverVectorStore` | `kilasflow.retrieverVectorStore` (version 1, into a Question and Answer Chain) |
| `@n8n/n8n-nodes-langchain.chainRetrievalQa` | `kilasflow.chainRetrievalQa` |
| `@n8n/n8n-nodes-langchain.toolCode` | `kilasflow.codeTool` |

**Agents** from before n8n had one agent only: the Conversational and OpenAI
Functions agents import as the AI Agent, with a `lossy` note, because the wording
of the answers and when a tool is called may differ. The SQL, ReAct and Plan and
Execute agents work in another way and import as placeholders.

An agent's or a chain's **fallback model** crosses both ways, and so does the
agent's option that forces a tool call on the first step. A fallback model that
is still connected but switched off is left out, as n8n does not use it either.
Batching is dropped: items run one after another.

n8n's nodes that ask a person before an agent's tool runs (their type ends in
`HitlTool`) import as **Human Review** (`kilasflow.humanReview`), with
the tools still behind them:

| n8n | Human Review asks |
| --- | --- |
| `n8n-nodes-base.telegramHitlTool`, `n8n-nodes-base.gmailHitlTool`, `@n8n/n8n-nodes-langchain.chatHitlTool` | In the same place. They export as the same n8n node. |
| `n8n-nodes-base.slackHitlTool`, `n8n-nodes-base.discordHitlTool`, `n8n-nodes-base.microsoftTeamsHitlTool`, `n8n-nodes-base.microsoftOutlookHitlTool`, `n8n-nodes-base.googleChatHitlTool`, `n8n-nodes-base.whatsAppHitlTool`, `n8n-nodes-base.emailSendHitlTool` | On the run's review page, and nobody is notified. Reported. To send the question yourself, set **Ask** to *Through another workflow*. |

- There is always a Reject button, also where n8n offered only Approve.
- n8n waits without a limit unless one is set. Here a question stays open for 7
  days at most, and the import reports it when that changes something.
- A Telegram review that only named users could approve in n8n blocks activation
  until you fill in the chat again, because here whoever opens the link can
  answer.
- Human Review on the review page or through another workflow has no n8n node.
  It is exported under its own type and reported, like any node n8n lacks.

An AI cluster's typed edges (`ai_languageModel`, `ai_memory`, `ai_tool`,
`ai_embedding`, `ai_document`, `ai_vectorStore`, `ai_reranker`, `ai_retriever`) need no translation. n8n keys a
connection by its source node, and for a typed channel the source is the sub-node
and the target is the node it configures, which is the direction KilasFlow
already uses.

**Chat memory.** Simple Memory (n8n's Window Buffer Memory) imports onto
`kilasflow.memoryBuffer`. n8n keeps it in the process and documents it as
unsuitable for queue mode; here it is kept in the server's own database by
default (`ai.memory_store: database`), so a conversation survives a restart and
every worker process sees the same history. n8n's `contextWindowLength` counts
interactions, a question and its answer, and imports as twice as many
messages. The conversations themselves do not move: n8n's are in its process.
n8n bounds its buffer by the process's memory; here each tenant keeps at most
`ai.max_memory_messages_per_tenant` messages (100,000 by default), and past it
the tenant's least recently written conversations are forgotten first.

Postgres Chat Memory and Redis Chat Memory import with their parameters as
they are, and the conversations do move, because both sides read and write the
same LangChain history. Postgres Chat Memory uses the `postgres` credential and
the table n8n uses, `n8n_chat_histories` unless the node names another (a node
you add in the editor names `kilasflow_chat_histories`; give it n8n's table to
go on with conversations n8n kept): `id`
serial, `session_id` varchar(255), `message` jsonb, one row per message, created
the first time the node is used if it does not exist. Redis Chat Memory uses the
`redis` credential and keeps a list under the session id itself, newest message
first, with `sessionTTL` refreshed on every write. The key is the session key
exactly, with no prefix, as in n8n: in a Redis that holds anything else, or that
several tenants reach, give each tenant its own credential and database and
write a prefix into a "Define below" Session Key (`acme:chat:{{ $json.sessionId }}`). "Connected Chat Trigger Node"
keys the conversation by the chat's `sessionId` exactly, with no node-name
suffix, so a workflow pointed at the store n8n used continues the conversations
n8n started. Both reach the customer's server through the same outbound policy
as the Postgres and Redis nodes, so a private address has to be allowed there.
Neither trims stored history: the window is applied when the agent reads it, as
in n8n.

The Chat Memory Manager imports with n8n's parameters: load, insert (append or
override) and delete (the last N messages, or all), with the simplified
`{human, ai}` output and grouped messages on by default. Like n8n's, it runs
once per batch against the first item, so a manager after a trigger that emitted
ten items edits one conversation once.

A PGVector store saved with no `mode` is in n8n's default mode, retrieve, and
imports that way: it takes only its embeddings and hands itself to a Vector Store
Tool over `ai_vectorStore`. A store with no table name reads n8n's default table,
`n8n_vectors`. The Vector Store Tool answers the agent's question with its own
chat model from the documents it retrieves; at n8n version 1 its tool name is the
`name` parameter, and from 1.1 it is the node's name.

**Question and Answer Chain with a Vector Store Retriever.** n8n's
retrieval-QA templates wire a store in retrieve mode into a Vector Store
Retriever (`ai_vectorStore`) and the retriever into the Question and Answer
Chain (`ai_retriever`). All three import as they are, with the store's
embeddings and the chain's chat model, and the chain runs against the store:
for every item it searches the store with the item's question, takes the Top K
closest documents (4 by default, at most 100) and answers from them. The
retriever searches through the store's own guards, so the tenant, the outbound
policy and a reranker on the store apply as they do for the Vector Store Tool. A
Top K that is not a whole number from 1 to 100 imports as the default with a
**lossy** diagnostic. When nothing in the store matches, the model is still
asked, with a note that no document matched, so the answer comes in the
question's language. A store that fails the search fails the node before any
model call. The retriever exports back as `retrieverVectorStore` version 1.

Without a retriever, the chain reads its reference text from each item's
context field (`context` by default, set under Options), as before. With one
attached, the retrieved documents are the reference text and that field is not
read, which is what n8n's chain does. A System Prompt Template that writes
`{context}` gets the documents (or the context field) there, numbered, and the
question is then the user turn on its own, as in n8n; `{input}` in it is the
question, and a template imported from a chain before version 1.5 has its
`{question}` renamed to `{input}`, as n8n renames it when it runs one. Only
placeholders written in the template's own text are filled: a `{context}`
that an expression in the template returns, or that the documents or the
question contain, stays as text, so data can never move the documents or send
them twice. Other braces are sent as written; n8n's `{{` and `}}` escapes for a
literal brace are not undone. A template without `{context}` is sent as
written and the documents travel in the question's turn, as they do with the
chain's own default prompt.
n8n's other retrievers (Contextual Compression, MultiQuery, Workflow Retriever)
import as blocking placeholders that stay wired to the chain. A retriever edge
into a node with no retriever port, such as an AI Agent, and a store in a mode
other than retrieve under a retriever, are held back with an issue rather than
drawn.

The store's options carry over as follows. **Column names**
(`options.columnNames`: id, vector, content and metadata) become the node's
ID, Embedding, Content and Metadata column parameters; a column the options
leave out keeps the default both sides share (`id`, `embedding`, `text`,
`metadata`). **Distance strategy** (`options.distanceStrategy`) becomes the
node's Distance strategy and decides how load, retrieve and retrieve-as-tool
rank rows: cosine orders by pgvector's `<=>`, inner product by `<#>` and
Euclidean by `<->`, with cosine when none is set. Each match's `distance` is
that operator's value, lower is closer (for inner product it is the negative
inner product, as pgvector computes it). A value other than those three is
refused when the node is validated, rather than run as cosine. load imports as
Get Many with its prompt as the query. On export the columns and the strategy
go back under `options`, Get Many goes out as `load` with its query as the
prompt, and none of the node's own parameter names is left at the top level.
**Collection** (`options.collection`, n8n's separate collection table joined on
`collection_id`) is carried for the way back but not honoured: a store that
uses one reads and writes the whole table, every collection's rows together,
and the import says so as a **lossy** diagnostic. Point such a store at a table
that holds only that collection's rows. The node's own Collection parameter is
a different filter, on a `metadata.collection` value, which rows n8n wrote do
not carry.

**Pinecone** stores import from every version n8n publishes (1, 1.1, 1.2 and
1.3) onto `kilasflow.vectorStorePinecone`,
which talks to Pinecone's REST API with a **Pinecone** credential (`pineconeApi`,
field `apiKey`, the id n8n uses). The node looks the index up on
`api.pinecone.io` and then reads and writes at the index's own host, which must be
an `https` host under `pinecone.io`; an index whose description names any other
host is refused before the key is sent there. Serverless dense indexes are
supported; a sparse index is refused. Modes map as for PGVector: no `mode` is
retrieve, `load` is Get Many with its prompt as the query, and retrieve-as-tool
keeps its tool name and description. Up to version 1.2 the tool name is the
`toolName` parameter; from 1.3 n8n calls the tool by the node's own name, and
so does the imported store, which then has no tool name set. The **namespace**, **clearNamespace** and
**embedding batch size** options become parameters. clearNamespace deletes every
record in the namespace before the new documents are written, only when the
author turned it on; set with no namespace, n8n skips it, so it is not carried
and the import says so. The metadata filter is read as n8n reads it: the
`options.metadata` rows when there is at least one, otherwise
`options.searchFilterJson`. A JSON filter set beside rows, which n8n ignores,
is **dropped** and named. A filter row written as an expression, or a filter
that is not a JSON object, is **blocking**. Each record's metadata, the
document's text included, must fit Pinecone's 40 KB per record; an insert with
a larger one fails before anything is written or a namespace cleared. Inserts go to Pinecone at most 100 vectors and under 2 MB a
request, and the document's text is kept in the `text` metadata key, as
LangChain writes it, so an index n8n filled reads the same. Get Many returns one
item per match (`document.pageContent`, `document.metadata`, `score`), as n8n
does, plus a top-level `id`, the Pinecone record's id, which n8n's items do not
have. A limit is at most 100 matches; a larger one is replaced and
reported. The reranker (`useReranker`) carries, as described under
**Rerankers** below. `options.textField` and any other
option without a counterpart are **dropped** and named, and **update** mode
imports as an unsupported placeholder, since the node has no update by id.
Export writes version 1.3, or 1.1 or 1.2 for a store imported at that
version, with the tool name as `toolName` only where that version reads it; at
1.3 a tool name other than the node's name is named, so rename the node to
keep it. A filter that says more than "key equals value" is named rather than
written, as n8n's rows cannot say it.

A Qdrant Vector Store imports onto the Qdrant store, which talks to your Qdrant
server over its REST API. The collection keeps the resource locator n8n saved,
and the content and metadata payload keys, the collection config and the search
filter (Qdrant filter JSON) come across as they are; a store saved with no
`mode` is in retrieve mode, as with PGVector, and n8n's `load` is Get Many.
Insert creates the collection when it is absent, sized to the embeddings'
dimension with cosine distance unless the collection config says otherwise. The
store asks for a `qdrantApi` credential, the URL and optional API key n8n keeps,
which arrives unbound like every credential: create one and attach it. The key
goes only to the URL's host, and a Qdrant on the same host or a private network
is refused until the operator lists its `host:port` in
`outbound.allowed_private_endpoints`. A store in update mode imports as an
unsupported placeholder; a reranker carries, as described under **Rerankers**
below. On export the store goes back as n8n's Qdrant Vector Store at version 1.3.

A Supabase Vector Store imports from versions 1 to 1.3 onto
`kilasflow.vectorStoreSupabase`, which talks to your project's REST API: it
inserts rows with `POST /rest/v1/{table}` and searches by calling the match
function with `POST /rest/v1/rpc/{queryName}`. The table name keeps n8n's
resource locator; **Query Name** (`match_documents` by default) and the
**Metadata Filter** values come across from Options, the filter as one JSON
object the function receives as `filter`. Limit and Include Metadata keep their
meaning, and a store saved with no `mode` imports in n8n's default mode,
retrieve. The table and the function must already exist, laid out as n8n's
setup guide has them; the node never creates them, and a table or function name
that is not a plain identifier is refused before any call. The **Supabase**
credential (`supabaseApi`: Host and Service Role Secret) is not in the workflow
file, so create one and attach it; the key is sent as `apikey`, and a legacy
`service_role` JWT also as a bearer token, only ever to that host. Some things
differ:

- **Update mode** has no counterpart and imports as an unsupported placeholder.
- **The embedding batch size** is ignored: documents go to Supabase in batches
  of 500 rows. The reranker carries, as described under **Rerankers** below.
- **Load (Get Many)** returns one item holding a `matches` list, each match with
  its `id`, `text`, `metadata`, `similarity` and `distance`, where n8n returns
  one item per document.
- **On export** the store goes back at version 1.3 (or the version it came from)
  with its table as a resource locator and the filter as Metadata Filter values;
  a filter value that is not text is written as JSON text, and a filter written
  as an expression is dropped and named.

**Rerankers.** n8n's Reranker Cohere imports onto `kilasflow.rerankerCohere`
with its `modelName` (`rerank-v3.5` when the node names none) and `topN` (3
when it names none; a value that is not a whole number from 1 to 100 is
replaced by 3 and reported as **lossy**). It asks for the `cohereApi`
credential the Cohere embeddings node uses, and calls `/v2/rerank` at the
credential's address, `https://api.cohere.com` unless it names another. Every
store (Simple, PGVector, Pinecone, Qdrant and Supabase) carries `useReranker`
and the `ai_reranker` edge, and reranks in load (Get Many), retrieve-as-tool
and retrieve (through the Vector Store Tool), as n8n does: the store's limit is
how many candidates it fetches, Cohere reranks their text (`pageContent`), and
the top N are kept, most relevant first. Each kept match carries Cohere's
score as `relevanceScore`, beside the store's own `score`, `similarity` or
`distance`, which it keeps as they were; Pinecone's Get Many, which returns one
item per match, puts it at the top level of each item. A store with
`useReranker` on and no reranker wired to it imports with a **blocking**
diagnostic naming its Reranker port. A reranker still wired to a store with
`useReranker` off (or in insert mode) is one n8n ignores: the edge is dropped
with a **lossy** diagnostic naming it, and the reranker, fed by nothing, is
switched off like any node n8n never ran. A `useReranker` set by an expression
is reported as **blocking**: here it decides whether the store has a Reranker
input, so set it on or off. `modelName` and `topN` may be expressions; they
resolve when the reranker runs. Both export back unchanged.

A Simple Vector Store imports onto the server's own vector store, which runs on
the default SQLite install. Its memory key becomes the collection, read from
either the plain string or the resource locator newer versions save, and a store
that names none uses n8n's default key, `vector_store_key`. Clear Store is
honoured. Where n8n keeps these documents in memory, KilasFlow keeps them in the
database, per tenant, so they survive a restart and every workflow of a tenant
that names the same key shares them. A store in update mode imports as an
unsupported placeholder, because nothing here replaces one document by id. On
export the store goes back as a Simple Vector Store at version 1.1.

The three text splitters hand the Default Data Loader their own strategy. The
Character Text Splitter splits on its separator (empty splits between
characters) and joins the pieces into chunks of at most Chunk Size characters,
repeating whole trailing pieces up to Chunk Overlap; a single piece longer than
a chunk stays whole, as in n8n. **The Token Splitter estimates tokens rather
than counting them.** n8n counts with OpenAI's `cl100k_base` encoding, whose
merge table KilasFlow does not ship. The estimate splits text the way such a
tokenizer does before it merges, and counts a word with its leading space, up to
three digits, a run of punctuation or a run of whitespace as one token, and a
piece longer than 8 characters as one token per 4 characters. Chunks come out
about the size n8n's do for English prose, but they break in different places,
and text in a script written without spaces gets larger chunks. The import
says so as a **lossy** diagnostic on every Token Splitter.

**Summarization Chain.** `@n8n/n8n-nodes-langchain.chainSummarization`
imports onto version 2 of `kilasflow.chainSummarization`, whatever n8n version
it was saved at, and writes one summary per item as n8n's does:

- **Input.** "Use Node Input (JSON)" summarizes every text value of the item,
  each a document of its own, read in key order (n8n reads them in the order the
  item's JSON lists them). "Use Document Loader" reads the documents the Default
  Data Loader hands over: the items move onto the loader on import, as they do
  for an insert-mode vector store, and each item the loader read gets its own
  summary. An item whose documents are all blank fails the node, as an item
  with no text does in JSON mode; no items at all (nothing reached the loader)
  writes no summaries. n8n's version 1 always read a loader and lands on this mode.
  "Use Node Input (Binary)" summarizes the file each item carries, from the
  binary property Options names (`data` by default, as in n8n; left at
  `data`, an item with no file there is read from its only file): a PDF's
  text layer, and plain text, CSV, Markdown, HTML, XML, YAML and JSON files
  as they are. A Word document, an EPUB, or a file with no text (a scanned
  PDF, an empty file) fails the node with a message saying so, and the
  item's JSON is never summarized in its place; n8n reads Word and EPUB files
  here, so extract their text first.
- **Chunking.** Simple splits with the node's own Characters Per Chunk and
  Overlap (1000 and 200 by default) at paragraphs, then lines, then words;
  Advanced uses the Text Splitter on the chain's splitter port, and with none
  connected leaves each text whole, as n8n does.
- **Methods and prompts.** Map Reduce, Refine and Stuff run as in n8n, with the
  prompts carried across: Individual Summary Prompt (`combineMapPrompt`), Final
  Prompt to Combine and Stuff's Prompt (both n8n's `prompt`), Initial Prompt
  (`refineQuestionPrompt`) and the Refine Prompt. `{text}` and
  `{existing_answer}` are filled as LangChain fills them, and `{{` is a literal
  brace. Map Reduce combines the chunks in one call when the combine prompt fits
  3000 estimated tokens, and otherwise summarizes each chunk first, as n8n's
  chain does. Where the summaries still do not fit, it collapses them: it packs
  consecutive summaries into groups that each fit and combines every group in
  one call with the Final Prompt to Combine, for at most three rounds, then
  combines what is left. n8n instead summarizes every summary again on its own,
  up to ten times, which need not leave fewer of them. When no grouping would
  leave fewer summaries (each too long to share a prompt), the combine is sent
  as it is. One item therefore costs fewer than four model calls per chunk. The default prompts are this
  server's own wording, so a node that kept n8n's defaults sends different
  words. A prompt missing `{text}` (or a Refine Prompt missing
  `{existing_answer}`) imports as **blocking**, since it would never show the
  model the text; a prompt the method never reads is reported as dropped.
- **Output.** The summary lands under `response` for a version 2 node and
  under `output` for 2.1, which batches its items unless its batch size is 1;
  the node's Output Field records which, and export writes the version that
  matches. Under that field the summary is written twice, as `text` and as
  `output_text`, whatever the method: in n8n, Stuff and Map Reduce answer
  `text` and Refine answers `output_text`, so `{{ $json.response.text }}` and
  `{{ $json.output.output_text }}` both keep working. The batch pause (`delayBetweenBatches`) is dropped,
  since items are summarized one after another.
- **A bound.** One item may split into at most Max Chunks chunks (100 by
  default, at most 1000); an item that splits into more fails before any model
  call. n8n has no such bound, and export reports it.

Version 1 of `kilasflow.chainSummarization`, which summarizes every item's text
in one call, stays as it was for workflows built with it.

**Sentiment Analysis.** `@n8n/n8n-nodes-langchain.sentimentAnalysis` imports
onto version 2 of `kilasflow.sentimentAnalysis`, from n8n's 1 and 1.1 alike, and
routes each item as n8n's does:

- **Outputs.** Options > Sentiment Categories is a comma-separated list
  ("Positive, Neutral, Negative" when the option is absent), and each category
  is one output, in order, so a template that wires a node to each output
  imports with every wire on its own category. The list must be fixed text of
  distinct, non-blank names (case does not tell two apart), at most 16: an
  expression, a blank entry in the middle of the list, a repeat or a longer
  list imports as **blocking**, since no output could be built for it.
- **A trailing comma.** n8n gives "Positive, Neutral, Negative," a fourth
  output named by nothing. When no wire leaves the blank outputs at the end of
  the list, they are dropped and the import says so as **lossy**: the model is
  then held to the named categories, where in n8n an empty answer went out on
  that unwired output and stopped. Under On Error > Continue (using error
  output), n8n's error output sits past the blank ones and lands on this
  server's error output. A wire on a blank output keeps the list blocking.
- **The answer.** The model is held to one of the categories, and the item goes
  out on that category's output with its own fields and a `sentimentAnalysis`
  object, so `{{ $json.sentimentAnalysis.category }}` reads as in n8n. Include
  Detailed Results adds `strength` and `confidence`, each from 0 to 1.
- **Failures.** Under On Error > Continue, an item the model call failed for
  goes out on the first output as an error item, as in n8n; under Continue
  (using error output) it goes to the error output with its own fields.
- **Options.** The System Prompt Template carries, with `{categories}` filled
  with the list; left blank, this server sends its default one, where n8n
  sends an empty system turn. Enable Auto-Fixing carries. n8n reads it as off
  when the option is absent, and this server's field defaults to on, so each
  side writes it explicitly: an n8n node without it imports with Enable
  Auto-Fixing off, and an exported node without it goes out with it on. Off, an
  answer outside the categories fails the item, as in n8n. Batching is
  reported as dropped when it is set: items are analysed one after another,
  each still on its own output.
- **Export.** The analyser goes out at n8n's version 1, which reads all four
  options and runs the items in order, as this server does; 1.1 would batch
  them five at a time in parallel.

Version 1 of `kilasflow.sentimentAnalysis`, with one output and its answer under
`output.sentiment`, stays as it was for workflows built with it. Exporting one
writes n8n's analyser with that one wire on its first category, and says so as
a **lossy** diagnostic.

Embeddings Ollama imports onto the Embeddings node, pointed at
`http://localhost:11434/v1`, Ollama's OpenAI-compatible API on its default port.
The address in n8n lives in the credential, which does not import, so change the
base URL if Ollama runs elsewhere. No credential is needed: Ollama authenticates
nobody, and the Embeddings node, like the OpenAI-compatible chat model, runs
without one. n8n's `ollamaApi` credential holds only that address, so on any
Ollama node it is reported as a note rather than a blocking credential issue.
An Ollama on the same host or a private network also has to be allowed by the
outbound policy.

Embeddings Google Gemini imports onto the Embeddings node too, pointed at
Gemini's OpenAI-compatible API,
`https://generativelanguage.googleapis.com/v1beta/openai`, with the model's
`models/` prefix removed. n8n keeps the key in a `googlePalmApi` credential;
here the same key is a `googleGeminiApi` credential, which the import says to
attach.

Embeddings Azure OpenAI, Cohere, Mistral Cloud and Hugging Face Inference import
onto native nodes of the same names, each calling its provider's own embeddings
API, and export back unchanged. Their parameters and credentials keep n8n's
names: `model` (the deployment name on Azure) or `modelName`, and the
`azureOpenAiApi`, `cohereApi`, `mistralCloudApi` and `huggingFaceApi`
credentials. A node that names no model gets n8n's default written out, with a
note, because vectors from another model would not match the ones a store
already holds; Azure has no default and its deployment is required. The options
that carry are Azure's `batchSize`, `stripNewLines`, `timeout` (seconds; -1 is 60
seconds here) and `dimensions`, Mistral's `batchSize` and `stripNewLines`, and
Hugging Face's `endpointUrl` and `provider`; any other option is named as
dropped. Cohere embeds stored text as `search_document` and a search as
`search_query`, which n8n's node does not distinguish. Two things import as
blocking: an Azure node that signed in with Microsoft Entra ID (only the API key
is implemented), and a Hugging Face node whose `provider` is a third-party
inference provider (only Hugging Face's own `hf-inference`, or `auto`, which
means it, serves feature extraction here). A Hugging Face model that answers one
vector per token rather than one per text fails when it runs, naming a
sentence-embedding model to choose instead.

Embeddings AWS Bedrock and Embeddings Google Vertex import the same way, onto
nodes that sign with a cloud account instead of an API key.

- **AWS Bedrock** keeps `model` and the options `additionalModelRequestFields`,
  `maxRetries` and `timeout` (milliseconds), with an `aws` credential. Titan
  takes one text a request, so up to five requests run at once; Cohere's models
  take 96 texts a request. Cohere's v3 models cut a text over their own limit
  (512 tokens) without an error, so split long documents first, or add
  `{"truncate": "NONE"}` to the request fields to have such a text refused. A `model` of any other family is refused, and the ARN
  of a provisioned model or an application inference profile is read as Titan,
  as n8n reads it. The import blocks a node with no model, and one that signed in
  with AWS (Assume Role): only an access key is implemented.
- **Google Vertex** keeps `projectId`, `modelName` and `location`, with a
  `googleApi` credential. n8n reads an empty region from the credential, which an
  export does not hold, so the import adds a note to set it, on the credential or
  on the node; left empty it is `us-central1`, where n8n's credential now starts
  on `global`. Stored text is embedded as `RETRIEVAL_DOCUMENT` and a search as
  `RETRIEVAL_QUERY`. A text over a model's own limit (2,048 tokens for
  `text-embedding-005`) is cut there by Google without an error, so split long
  documents first. `gemini-embedding-2` models are refused: Vertex AI serves them
  through another method. The import blocks a node with no project, and one that
  signed in with n8n's `googleVertexAiApi` credential.

Both send a throttled request (429) or a server error again, twice unless the
Bedrock node's `maxRetries` says otherwise (10 at most), waiting as the provider
asks. The same holds for the token Google Vertex signs in with.

The Anthropic Chat Model imports onto a native node that speaks Anthropic's
Messages API, tool use and thinking included, with an `anthropicApi` credential.
Its model (a resource locator from n8n version 1.3, a bare name below it) and
its options keep n8n's names: `maxTokensToSample`, `temperature`, `topK`,
`topP`, `thinking` and `thinkingBudget`. A thinking budget of 0, or none, asks
for adaptive thinking, which the newest Claude models require. It exports at
version 1.3.

The Azure OpenAI Chat Model imports with its deployment name as the model and
the OpenAI node's options. The resource name, API version and optional endpoint
are fields of the `azureOpenAiApi` credential, as in n8n. Only API-key sign-in
is implemented: a node that signed in with Microsoft Entra ID imports with a
blocking issue saying to attach an API-key credential.

The Gemini, Mistral Cloud, Groq, DeepSeek, xAI Grok and Ollama chat models import
onto the OpenAI-compatible Chat Model (`kilasflow.chatModel`), with the base URL
set to the provider's OpenAI-compatible API. Attach an `httpBearerAuth`
credential holding the provider's API key: it is the only type the node takes.
Ollama needs none, and arrives at `http://localhost:11434/v1`. A node that names
no model gets n8n's default written out, with a note to check it. Temperature,
Top P, the two penalties, the token limit, timeout and retries carry; any other
option, `topK` for one, is dropped.
The model goes back to n8n as its provider's node while its base URL is
unchanged.

The Hugging Face Inference Model imports onto a native node of the same name
with the `huggingFaceApi` credential (the one Embeddings Hugging Face Inference
uses) and n8n's `model` and options. n8n sent its prompt to Hugging Face's
text-generation task, which no inference provider serves any more; this node
sends it to the router's OpenAI-compatible chat completions at
`https://router.huggingface.co/v1`, so it works under an AI Agent and the chains
like any other model, streams, and retries a `429`. The import says so on every
node, because the model has to be a chat (instruct) model some provider serves:
n8n's default, `mistralai/Mistral-Nemo-Base-2407`, written out when a node names
none, is a base model, and is likely to need replacing. `maxTokens`,
`temperature`, `topP`, `frequencyPenalty` and `presencePenalty` carry; `topK`
is dropped, since chat completions takes none. A custom `endpointUrl` carries
and is called as an OpenAI-compatible server (`/v1` is added when missing),
which a dedicated Inference Endpoint is; its host has to be added to the
credential's Allowed domains first, since anyone can run one.

n8n's OpenAI node (`@n8n/n8n-nodes-langchain.openAi`) imports for the
operations KilasFlow's OpenAI node runs: messaging a model, reading or drawing
an image, and transcribing, translating or speaking audio. Messaging a model
imports from the operation `message`, the default up to version 1.8. From version
2 the default is `response`, which calls OpenAI's Responses API and imports as a
placeholder: add an OpenAI node, or a Basic LLM Chain or AI Agent with an OpenAI
Chat Model, and copy the prompt over. Its **Assistant** and
**Thread** resources call OpenAI's Assistants API, which OpenAI shut down on
August 26, 2026, so they fail in n8n too; the import blocks them and says to
rebuild the step as an AI Agent with an OpenAI Chat Model, the assistant's
instructions as the agent's system message, its file search as a vector store
tool and its conversation as a chat memory.

Tools wired to the OpenAI node's **Message a Model** step import with their
edges and run: the node offers them to the model and runs each one it asks
for, through the same tool loop as the AI Agent, until the model answers
without one. **Max Tool Calls Iterations** (`maxToolsIterations`) imports as
set and counts model calls as n8n does, 15 when unset; on the last call it
allows, the step answers with that call's own text, as n8n's does, and marks
the item `maxToolsIterationsReached`. Two differences: a tool that fails is
answered to the model to recover from rather than failing the node, as in an
AI Agent; and 0, which n8n reads as no bound, stops at 100 model calls here
(and at the deployment's model time limit), as does any value above 100. An
n8n OpenAI node before version 1.5 had no bound at all, whatever its options
held, so one with a tool wired to it imports with `maxToolsIterations` 0 and a
note. The reverse holds on export: a node set to 0 here, capped at 100 calls,
goes out as 0, which n8n runs with no bound. With **Output Content as JSON**
(`jsonOutput`) on, a run stopped at the bound answers with the last call's own
text, which is often empty because the model asked for a tool instead, so
the item may have no parsed `output`; check `maxToolsIterationsReached` before
reading it. A tool
wired to a media operation (an image or audio step) has no port to land on, in
n8n or here, and is reported as held back; so is one wired to a node whose
**Hide Tools** (`hideTools`) is `hide`, since n8n draws no Tools input on it
and sends the model no tools. From version 1.2 n8n sets that parameter itself
on a model that takes no function definitions (a `gpt-3.5-turbo-instruct`,
`dall-e-3` or `tts-1`, for instance), so a node on such a model with no
`hideTools` of its own holds its tools back the same way. That tool, which n8n never ran, imports switched
off.

n8n's **Google Gemini** node (`@n8n/n8n-nodes-langchain.googleGemini`) imports for
messaging a model. Its image, audio, video, document and file resources, and a
message with a built-in tool such as Google Search on, import as placeholders.
Attach a `googleGeminiApi` credential: it is the only type the node takes.

**The extractor and the classifier.** An Information Extractor carries its text
and its attribute list. A `date` attribute becomes a string and an optional
attribute becomes required, each with a `lossy` note. One that took its schema
from a JSON example or a JSON schema arrives with no attributes and nothing in
the report, and activation then asks for one: add the attributes by hand. A Text
Classifier carries its categories and its Other branch. With *Allow Multiple
Classes To Be True* on it imports as a placeholder, because each item leaves on
one output here.

**Output parsers.** A Structured Output Parser carries its JSON example or its
schema, and Auto-Fix becomes two retries; a prompt of its own for the retry is
dropped. An Auto-fixing Output Parser disappears into the parser it wraps, which
does its own repairs with the chain's model, so its separate model is left out. An
Item List Output Parser asks the model for a JSON list: its separator and its
number of items do not carry.

**Tools with little to carry.** The Calculator, Think, Wikipedia (the English
edition) and SerpAPI tools keep their description and take their name from the
node. SerpAPI asks for a `serpApi` credential. A Call n8n Workflow Tool keeps its
name, description and mapped inputs, and is **blocking** until its workflow is
[mapped or picked](#2-import); inputs from version 1's Fields list are dropped, so
declare them again.

**A node's agent-tool form imports as the same node's tool.** n8n offers a node
to an agent as its own type with `Tool` appended, at the node's own versions,
with the node's parameters plus a tool description. KilasFlow's tool forms are
the same: the node's parameters and credentials, run by the node's own
executor when the model calls the tool. So the import reads the node with its
usual translation, takes the tool's name from the node's name (as n8n does),
and carries `toolDescription`. When n8n was left to generate the description
from the operation, one is written and reported as `lossy`. The model's
`$fromAI` values reach the node as values: a value containing `{{ }}` is sent
as those characters. A tool form takes `$fromAI` inside an expression only,
which is how n8n writes it; one in plain text, in any spelling, is refused.
What kind of call the tool makes (its resource, its operation, and for
PostgreSQL its query, delete command and options) stays the author's, so a
`$fromAI`, an expression or `{{ }}` text there is refused. Inside a tool form,
`$json` is the item the agent is answering, as it is for an n8n sub-node, and
`$('Node')` reads earlier nodes through that item's lineage. `$input` differs:
n8n gives a sub-node its root node's whole input, and KilasFlow's tool form
holds only the item being answered. A field the node would otherwise fill from
its input item (a Gmail tool's recipient, for one) is not filled from the
agent's input: set it in the tool. For the same reason a PostgreSQL tool cannot
map its columns automatically, which would write the agent's input as the row;
a `postgresTool` that does is a **blocking** diagnostic, and the columns have to
be mapped one by one. The Google Sheets tool follows the same rule, and it also
does not offer the clear operation to a model: a `googleSheetsTool` that clears,
or maps its columns automatically, is a **blocking** diagnostic. The Google
Calendar tool keeps its resource, its operation and, on an update, whether it
changes one occurrence or the whole series the author's, and so is the shape of
the call: Additional Fields, Update Fields and Options are objects the author
writes (not one expression), as are Reminders and Conference Data, and so are
whether attendees are added or replaced and Send Updates. So are whether and
how the event repeats (RRULE and the repeat fields), its visibility and what its
guests may do, so the model cannot start a series or turn one event into one;
and on an update, the Attendees field, which replaces the guest list, is the
author's too: the model adds guests through Attendees (add or replace) left at
add. The calendar, the event, its times, title, description, place and the
addresses invited and the window a read covers may all come from `$fromAI`. Because the model picks the
event, a tool call that changes one occurrence (an update of an occurrence, or
a delete) reads the event first and refuses a recurring series' own ID. The
Google Docs tool keeps the shape of each edit the author's: an action's kind
and object, where it goes, whether a replacement matches case, the text a
replace-all looks for and the span a delete removes. The model fills only the
document, an insert's text, a replacement's new text and the index it inserts
at. A `$fromAI` or an expression where the author's choice belongs is a
**blocking** diagnostic on that field, one per field, and the Calendar and Docs
tools refuse at import whatever their nodes refuse, with the same reason. A
`googleDocsTool` at version 1, which n8n never published, is a **blocking**
diagnostic on its version, and so is a `postgresTool` at version 1: n8n offers
its PostgreSQL node as a tool only from version 2.
The Airtable tool keeps the base, the table, the sign-in and the output layout
the author's, and on a write the columns too: a create, update or upsert must
map its columns by hand (automatic mapping would let the model write any
field), and the model fills a column's value through `$fromAI`, not its name.
Typecast, Update All Matches and Ignore Fields From Input stay the author's.
The model may fill the record ID, a search's formula, sort, view, fields,
Return All and limit. A `$fromAI` or an expression where the author's choice
belongs is a **blocking** diagnostic on that field, as for the other tool
forms, and the node checks the same again each time the agent calls it.
The Date & Time tool (version 2, n8n's only tool version) keeps its operation
the author's; the model may fill the dates, the amount and unit, the format and
the zone. As a step the node writes its answer onto the item it was given; as a
tool it answers with the result alone, under its output field, as n8n's tool
does. An operation the node does not run, or one an expression or `$fromAI`
chooses, is a **blocking** diagnostic rather than the step node's fallback to
the current date. The Slack tool (versions 2 to 2.5) keeps the resource, the
operation, the sign-in, whether a message goes to a channel or a user (Send
Message To) and the message type the author's, and so are a custom bot name and
bot photo, so the model cannot post under another name; Options are an object
the author writes. The model may fill the channel or member, the text, blocks
or attachments, the thread to reply in, a search's query and how many to read.
A channel the model names may not be a member (an ID starting `U` or `W`, or
an `@name`), nor a member a channel (an ID starting `C`, `G` or `D`, or a
`#name`), and a search the author confined to channels refuses a query with
`in:` or `-in:`.
The Supabase tool keeps the table, the schema, the sign-in, the filter mode and
match type, each condition's column, comparison and search function, a string
filter's text, a read's order and each column a write sends the author's; the
model fills a condition's value, a column's value, a string filter's `$1`, `$2`
parameters and the limit. A parameter goes in as a value, so it cannot add a
filter: inside a logic tree or a list it must be the whole value, or sit in a
value written in double quotes (`or=(name.ilike."*$1*")`), where it is escaped.
An Update or a Delete run as a tool refuses a like or ilike pattern made only
of wildcards. A create or update that maps its columns automatically is a
**blocking** diagnostic, as for the PostgreSQL tool. Slack and Supabase refuse at import
whatever their nodes refuse, with the same reason, and check the call again each
time the agent makes it.
A tool whose base node is mapped but that has no tool form here yet (Google
Drive's, for one) imports as a placeholder that says so.

**The community MCP client (`n8n-nodes-mcp`) imports onto the MCP Client
Tool.** Its agent-tool node, `n8n-nodes-mcp.mcpClientTool`, imports onto
`kilasflow.mcpClientTool`, which offers each tool the server lists to the agent
under the tool's own name; it is import only, and exports as n8n's own MCP
Client Tool. Templates usually pair two of these nodes on one agent and one
server: one left at **List Tools**, and one at **Execute Tool** whose tool name
and parameters the model fills. Such a pair imports as one tool: the Execute
Tool node exposes every tool the server lists, and the List Tools node imports
switched off, with a note, since the agent would otherwise see every tool twice.
An Execute Tool with a fixed tool name exposes only that tool, with its
arguments left to the model. What imports as an issue to resolve:

| From the community node | Import |
| --- | --- |
| A command-line (stdio) server, `connectionType` `cmd` or an `mcpClientApi` credential | Blocking. KilasFlow never starts a process for a workflow: a server that runs commands on the host is not safe to offer every tenant of an embedded product. Serve the MCP server over streamable HTTP, or behind a gateway that does, and set the Server URL. |
| An SSE server (`sse`, `mcpClientSseApi`) | Blocking on the Server URL: the address is in the n8n credential, which does not travel, and the client speaks the streamable HTTP transport, so point it at the server's streamable HTTP endpoint. |
| An HTTP streamable server (`http`, `mcpClientHttpApi`) | Blocking on the Server URL only: the address is in the n8n credential. Set it, and attach a bearer, header or basic credential if the server needs one. |
| List Tools alone, with no Execute Tool for the same server on the agent | Blocking on Tools to expose: n8n's listing only lists, so exposing every tool would give the model more than the author did. |
| Execute Tool with fixed parameters, or a tool name from an expression other than `$fromAI` | Blocking on that field: the model fills a tool's arguments here. |
| The prompt and resource operations | Blocking. |

**A Code Tool imports with its code as written.** Its name, description,
JavaScript and input-schema fields are copied, and the code runs on the same
runtime as a Code (JavaScript) node, as described in
[the Code Tool](/guides/code-javascript/#the-code-tool). n8n leaves the default
body out of an export, so a Code Tool without `jsCode` imports with n8n's
default body. JavaScript the runtime refuses, an input schema that is not an
object, and a Python Code Tool are **blocking** diagnostics; the Python is kept
on the node, so it exports back as it came, but it does not run.

**The PostgreSQL tool never runs SQL the model wrote.** n8n splices an
expression in the query into the statement text, so a `postgresTool` whose
query calls `$fromAI` is a **blocking** diagnostic. Put `$1`, `$2` placeholders
in the query and the values in Query Parameters (n8n's query replacements, one
bound value per `{{ }}` segment), or use the select, insert, update or delete
operation, whose values are bound. A table or schema name the model chooses is
allowed, because every identifier is quoted when the statement is built.

### Code

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.code` (JavaScript) | `kilasflow.jsCode` |
| `n8n-nodes-base.code` (Python) | `kilasflow.foreignCode` |
| `n8n-nodes-base.function` (legacy) | `kilasflow.foreignCode` |
| `n8n-nodes-base.functionItem` (legacy) | `kilasflow.foreignCode` |

The language decides. A JavaScript Code node (`language: "javaScript"`, or no
`language` at all, which is what n8n's first Code node version wrote) imports
as Code (JavaScript) and runs. A Python one imports as the Code placeholder and
does not. Both export back as n8n's Code node. The legacy Function and Function
Item nodes land on the same placeholder: their JavaScript is real JavaScript,
but written against that node's own sandbox (`$items`, `$node`,
`getWorkflowStaticData`), which the Code node here does not provide, so the
body is kept and refused with a suggested replacement rather than run as
something its author never wrote. A Function placeholder exports back as the
Function node it came from. This node has its own section:
see [The Code node](#the-code-node) below.

### Three things about this table worth knowing

**The two unscoped WAHA entries are import-only.** The published package is
`@devlikeapro/n8n-nodes-waha` and an older one was unscoped, so a workflow
authored against either has to find the same node. Export always writes the
scoped form. The capitalisation is not a typo either: the package ships `WAHA`
in capitals for the action node and `wahaTrigger` in camel case for the trigger,
and these strings are matched byte for byte.

**A mapped node keeps its own `typeVersion`.** KilasFlow's node versions mirror
n8n's, so an imported node lands on the parameter shape it was authored against
rather than being rewritten to a single number. For the WAHA nodes, whose two
sides genuinely share a version numbering, a version this installation does not
have registered is a **blocking** diagnostic rather than a silent resolve-down:
a workflow authored at WAHA 202409 that quietly landed on 202502 would be wired
against a different event order.

**Community node types resolve onto installed nodes.** A type from a community
package (`@apify/n8n-nodes-apify.apify`, `n8n-nodes-waha.WAHA`'s neighbours,
any `<npm package>.<node>`) is not in the advertised list, because the list is
written down in this repository and the packages are on npm. This
installation may run the node already, through the Node sidecar or through a pack
that declares its source package. Then the import resolves onto it, version-checked,
with the node's parameters carried as themselves, and an export writes the
community type back. When nothing here runs it, the placeholder's reason names
the package: install that npm package in the sidecar and import again.

## What does not carry

### Unsupported nodes

A node type outside the list becomes `kilasflow.unsupported`. This is designed
behaviour and not a failure mode, so it is worth being precise about what
happens:

- The placeholder keeps the original `type`, the original `typeVersion`, and a
  capsule holding the **whole** source node: its parameters, its credentials
  reference, its notes, its retry policy, its `webhookId`.
- It renders on the canvas where the original node was, so the graph keeps its
  shape and you can see exactly where the gap is.
- Its validator always fails. The compiler is what gates activation and
  running, so the draft **saves and opens and can be edited, and can never be
  activated or run** until the node is replaced.
- Exporting it back to n8n returns the original node whole. A round trip
  through KilasFlow does not cost you the node.
- It also records why it cannot run (`reason`) and, where a KilasFlow node does
  the same work, what to use instead (`replacement`, with the node type in
  `replacementType`). These are the same words the import report gives: both
  come from one table in the importer, and they never reach the exported n8n
  node. A placeholder for a vector store also keeps the store's mode
  (`replacementParameters`), so the store that replaces it plays the same role.
- The `reason` and `replacement` text is a snapshot of what the importer said
  on the day of the import, in English. A later release may word it
  differently, suggest another node, or import the node outright; the
  placeholder keeps the old words until you import the workflow again.
  `replacementType` is the stable part: the editor looks it up in the
  catalogue it has now, and offers nothing first if that node is gone.
- A mapped node the importer refuses for one setting (a Slack node at version
  1 that posts as the user, say) suggests its own KilasFlow node, with no sentence: the reason names
  the setting, and you set the node up again with what it supports.

In the editor, selecting the placeholder shows a read-only summary: the original
type and version, the reason, the suggested replacement and the original
settings. **Replace node** opens the node picker with the suggested node at the
top under *Suggested*; typing a search shows every node as usual. The new node
takes the placeholder's place, name and note, keeps each connection it has a
matching port for, and starts with fresh settings, except the stored mode of a
vector store: replaced by any KilasFlow vector store that runs that mode, a
Weaviate store that was an agent's tool comes back as a tool, with its agent and
embeddings wires. One Undo brings the
placeholder back. A read-only or preview editor shows the summary without the
button. A placeholder imported by an older release has no stored reason or
suggestion; import the workflow again to get them.

The placeholder is registered at four arities (one, two, four and eight ports),
and the import picks the smallest one that covers the edges the source workflow
actually drew. It has to work this way because the node registry is keyed by
type and version and is immutable for the life of the process, so one definition
cannot have a variable port count, and a node's real arity is only knowable from
the connections around it. A placeholder standing in for a five-output Switch
gets the eight-port member, and all five branches survive.

### Python Code nodes

KilasFlow runs no Python, and it does not translate it: translating one language
into another is a compiler project with no correct stopping point, where a
one-line comprehension translates cleanly and the next body translates into code
that runs and computes something else. Silently different is the outcome this
codebase refuses everywhere.

So a Python Code node becomes `kilasflow.foreignCode`, a distinct type rather
than the generic placeholder, because the two are different problems. An
unsupported node type is something the product has not built; a Python Code node
is something it deliberately does not run, the source is right there, and what
you need is to be told which node now does the same job. The node keeps your
source verbatim in `pythonCode` and refuses to compile. The blocking diagnostic
says so in one sentence (*this node's code is written in Python, which this
server does not run*), followed by a likely replacement based on what the body
does: a `.reduce(` gets pointed at Aggregate or Summarize, a `.sort(` at Sort, a
`fetch(` at HTTP Request, and anything unrecognised gets the general list.

You have two ways forward. Use the native nodes (Filter, Switch, Set, Sort,
Aggregate, Split Out, Summarize, Remove Duplicates), or rewrite the body for one
of the Code nodes that run: [Code (JavaScript)](/guides/code-javascript/), or
KilasFlow's Go Code node (`kilasflow.code`), which compiles Go to WebAssembly
and runs it under a time and memory limit.

A JavaScript Code node can block an import too, when its body uses something
the JavaScript runtime cannot run faithfully. That is the same sentence with a
different subject (*this node's code uses an async generator (line 12), which
this server does not run*), and [the Code (JavaScript) page](/guides/code-javascript/#what-is-refused-and-when)
lists every such construct.

### Loops that do not go through Loop Over Items

n8n runs a workflow whose nodes route back to an earlier node. A common case is
a poll that waits, asks a service again and checks the answer. Another is a
branch that returns to the If that decided it: retry a model until its answer
passes, fetch the next page while there is one. KilasFlow runs three kinds of
loop:

- one whose back edge closes onto a Loop Over Items (`splitInBatches`, imported
  as `kilasflow.loop`) node, which bounds how many times it goes round;
- one that passes through a Wait, so every pass pauses. The poll above imports
  and runs as it did in n8n, unless a Merge sits on the loop. One execution may
  go round such a loop at most 100 times, and the run fails with a message on
  the next pass ([why](/concepts/execution-model/));
- one that goes back through a branch whose other output leaves the loop: an
  If whose true branch goes on to the rest of the workflow, or is left
  unconnected, while false asks again. It runs as in n8n, unless a Merge sits
  on it, and each of its nodes may run at most 100 times in one execution.

Any other loop is refused by run and activate with `workflow.invalid_topology`:
one where every branch leads back in, which only a node that returns nothing
could end.

The import reports each such loop as `blocking`, with `field` set to
`connections`. The issue is attached to the node where the flow enters the
loop, and the reason names the whole loop in order:

> these nodes connect in a loop: "Get Task" → "Is Ready" → "Retry" →
> "Get Task". …

The check is the compiler's own rule, run on the document the import saves. The
report cannot name a loop that run would accept, or miss one that run would
refuse. The compiler reports only one loop, and only once nothing else in the
workflow is wrong. The import reports one entry for each separate loop, beside
whatever else it found. To fix one, remove the edge that closes it, rebuild
the loop around Loop Over Items, put a Wait on it, or send it back through an If
whose other output leaves the loop.

### Nodes no trigger reaches

n8n saves a workflow with nodes that no trigger leads to: a leftover branch,
an example placed beside the real flow, an agent with its model and tools that
nothing feeds, a chain whose trigger was deleted. n8n runs such a workflow and
never runs those nodes. KilasFlow refuses an *enabled* node no trigger reaches,
because in a workflow built here it is usually a missing connection. So the
import switches each such node off and reports it as `lossy`, with `field` set
to `disabled`:

> This node is not connected to any trigger, so n8n never ran it. It was
> imported switched off, …

A switched-off node never runs, so the blocking issues about its own setup (a
credential to attach, a node type with no equivalent) are reported as `lossy`
instead, and the workflow can be activated. To use such a node, connect it to
the flow and switch it on: its issues apply again from then on. A node n8n had
already switched off keeps that flag and gets no note; one with no equivalent
here is reported as `lossy` and doesn't stop the activation. The import changes
nothing when no trigger reaches any node besides itself, for example a
sub-workflow whose Execute Workflow Trigger is missing, or a trigger standing
alone beside the chain meant to follow it. There the unconnected part is the
workflow itself, so it stays `blocking` and asks you to connect it. A node that
n8n reached through a connection the import could not carry is not switched
off either; it stays `blocking`. Nor is a node with no equivalent that nothing
feeds, or anything after it: it may be a trigger the import could not carry,
such as a GitHub Trigger, so its flow stays on and its issue stays `blocking`.
Export writes a switched-off node with `disabled: true`, so the export is not
the n8n original: n8n shows those nodes switched off where the original had
them on, and runs the same, because it never ran them. A node with no
equivalent goes back exactly as n8n wrote it.

### Document-level elements

Four things on the n8n document are read and then not carried, or carried only
in part. Each is reported as a **dropped** diagnostic:

| Field | Why it is not carried |
| --- | --- |
| `settings` | Everything except the timezone, the workflow's own `executionTimeout` and `errorWorkflow`, the four execution-saving settings (`saveDataErrorExecution`, `saveDataSuccessExecution`, `saveManualExecutions`, `saveExecutionProgress`), and the execution order (KilasFlow always runs `v1`, which every export writes and which imports without an issue; any other value is reported as lossy, and a file that names none stays silent). The caller policy and the other globals have no KilasFlow equivalent yet. The saving settings are carried as n8n writes them and honoured as n8n honours them ([which runs are kept](/concepts/execution-model/#which-runs-are-kept)); n8n's `"DEFAULT"` is left out, since an absent key means the same, and a value n8n would not write is reported as lossy. The other carried keys matter: a scheduled workflow whose zone was dropped runs at the wrong hour every day, the timeout is the workflow's run budget, and an error workflow is started from its own error trigger when a run of this one fails. A zone this server cannot resolve is reported as lossy rather than silently falling back to UTC; so are n8n's `-1` "no timeout" (this server always applies the instance's budget) and an `errorWorkflow` id, because n8n's ids survive the trip only if that workflow was imported too. |
| `pinData` | **Kept.** A pin naming a node of the workflow is carried onto the document's `pinData`, and a manual run feeds the pinned items as that node's output instead of executing it. A webhook, schedule, event or sub-workflow run ignores pins and executes the node, as n8n's production executions do. The editor's `P` pins a node's last output and unpins it, and "Edit pinned data" changes the items as JSON. Only the `json` payload of each pinned item crosses; n8n also pins binary attachments, which a document has no shape for. A pin naming a node the workflow does not have is reported dropped rather than parked. A *paste* drops pins and says so, because a paste lands under renamed nodes. |
| `meta` | n8n instance metadata describing where the workflow came from. It has no meaning in another installation. |
| `staticData` | n8n's per-workflow scratch space that its nodes persist between runs. KilasFlow keeps its own for each workflow (see [Helpers and static data](/guides/code-javascript/#helpers-and-static-data)), but the values n8n had are not carried: the imported workflow starts from empty static data. |

**Tags are carried.** A workflow's `tags` become the workflow's tags here: they
show as chips in the workflow list, filter it (`?tag=` on the API, `--tag` on
`kilasflow workflow list`) and go back out on export. n8n identifies a tag by
its name, so the importer reads the `name` of each entry and ignores the `id`
and timestamps, which belong to the instance the file came from. A workflow
keeps at most 20 tags of at most 24 characters each, with no comma, no leading
or trailing space and no control character, and two tags that differ only in
case are one tag. A tag the importer cannot keep never refuses the file; it is
named in the report instead: **dropped** for a bare string (in a file that is
an instance-local id, not a name), an entry with no name, a name that breaks
those rules, a repeat, or anything past the twentieth tag, and **lossy** for a
name that arrived with spaces around it and was trimmed. Pasting nodes with
the convert tool says nothing about tags, because the workflow they land in
keeps its own.

### Node-level elements

Per node, on a **mapped** node only (an unsupported node keeps all of this in
its capsule), one element is reported as **dropped**:

- `webhookId`, n8n's per-node webhook identity, which is meaningless in another
  installation; KilasFlow assigns its own binding on activation. On a public
  chat it is `lossy` instead, because the chat's address changes with it.

Everything else n8n writes on a node crosses, and is honoured rather than merely
stored: `notes` and `notesInFlow` keep the node's note, `disabled` lands on the
imported node and goes back out on export,
`onError` carries the mode verbatim (with the legacy `continueOnFail` boolean
kept beside it), an edge leaving n8n's error slot resolves to the node's own
`error` port, `alwaysOutputData` emits the empty item n8n emits when the node
ran and returned nothing (a node that received no items still does not run),
`executeOnce` runs the node once for the whole batch, and `retryOnFail`, `maxTries`,
`waitBetweenTries` land on the node's canonical settings. `maxTries` is clamped
to 8 and `waitBetweenTries` to 300,000 ms. They are clamped rather than refused,
so a workflow with a larger retry budget still imports and one typo cannot become
thousands of calls.

n8n never checks its workflow JSON against a schema, so exports turn up with a
number written as a string: `"typeVersion": "3.4"`. The importer reads these
fields as n8n's engine does. `typeVersion`, `maxTries`, `waitBetweenTries`,
`position` and a connection's `index` accept a number or a string that holds
one. The flags (`disabled`, `retryOnFail`, `executeOnce`, `alwaysOutputData`,
`continueOnFail`) are on only when they are literally `true`, so a string
`"true"` leaves the flag off here as it does in n8n. A value that is not a
number at all does not refuse the file. The node imports as though the field
were absent, and the report names the field and quotes the value: `lossy` for
`typeVersion`, because the node still lands on a version, and `dropped` for the
others. A connection `index` that is not a whole number is the one exception,
because guessing it would wire the workflow differently. It refuses the file,
and the `422` names the connection.

## The diagnostic vocabulary

Every import returns a list under `unsupported`, and every export returns one
under `lossy`. Both use the same three severities, and the difference between
them is the difference between "fix this before you activate" and "we noticed
and moved on".

| Severity | Meaning | What to do |
| --- | --- | --- |
| `blocking` | The workflow cannot run as imported. | Fix it before you activate. Activation refuses most of these, [but not all](#3-read-the-diagnostics). This is an unsupported node type, a Python Code node or JavaScript that uses something the runtime refuses, a credential that must be re-bound, an unavailable `typeVersion`, a [loop KilasFlow does not run](#loops-that-do-not-go-through-loop-over-items), or a parameter the mapped node genuinely cannot express. |
| `lossy` | The element was carried, but differently. | Read it and decide. Whether the difference matters is a judgement only you can make: a query replacement split into three bound values is fine if the values had no commas in them and wrong if they did. |
| `dropped` | The element was not carried at all. | Decide whether you need it. Nothing about it survived, and calling it lossy would imply a setting was applied in some reduced form when it was ignored entirely. A dropped `webhookId` means this installation minted its own binding for the node. |

Each issue names the node (`nodeName`, `nodeId`), the original n8n `type` and
`typeVersion`, and where there is one, the specific `field`, such as `pinData`,
`options.queryReplacement` or `retryOnFail`. The `reason` is a full sentence
written for a person. An unsupported node's issue also carries the suggested
`replacement` and its `replacementType` where there is one, in fields of their
own: the reason is the diagnosis, and advice such as "use the HTTP Request node
with an OAuth2 credential" is not a missing credential.

The `dropped` severity is also the project's own progress signal. The
error-handling set was dropped for exactly as long as the runner did not honour
it, and the importer stopped reporting it in the same change that taught the
runner the modes. That is why those diagnostics disappear on their own rather
than being curated away.

## Expressions

The dialects differ in exactly one way that matters, and the importer translates
it in both directions.

n8n marks an expression by prefixing the string with `=`. KilasFlow marks one
with an explicit object. The interpolation syntax inside, `{{ … }}`, is the
same.

In n8n:

```json
{ "parameters": { "url": "=https://api.example.com/users/{{ $json.userId }}" } }
```

The same thing in KilasFlow:

```json
{
  "parameters": {
    "url": {
      "mode": "expression",
      "value": "https://api.example.com/users/{{ $json.userId }}"
    }
  }
}
```

The explicit marker exists to remove an ambiguity. In n8n a fixed string that
genuinely begins with `=` is unrepresentable; here, a fixed string containing
`{{ }}` is still just data, and only a value carrying the marker is evaluated.

The grammar is JavaScript expression syntax over a closed surface. Roots, field
and index reads, calls, operators, the ternary, optional chaining, template
literals, array and object literals and arrow functions all parse; what does not
exist is a host. `require('fs')` is not blocked by a denylist. It cannot be
written, because there is no `require` in the surface and no way to reach a
module, a file or a process from a parameter. Statement-level code is refused
too: a parameter is an expression, not a program. Practically, the n8n
expressions that survive an import are the ones that read data and transform
it:

```
{{ $json.email.trim().toLowerCase() }}
{{ $node["Fetch user"].json.name }}
{{ $now.plusDays(7).format('yyyy-MM-dd') }}
```

Two differences to look for in your own workflows. **A statement will not
parse**: an n8n expression that assigns, declares a variable or spans several
statements has to become a node or a Code node, even though its operators and
arrow functions would have parsed. And **`$('Name').item` fails
loudly rather than guessing**: when the paired-item lineage genuinely cannot be
established, after a node that changed the item count or merged unrelated
streams, it reports the reason instead of falling back to the first item, which
is an answer that is correct only when every node processed exactly one item.

## The Code node

An n8n Code node written in JavaScript imports as **Code (JavaScript)**
(`kilasflow.jsCode`) and runs. It is not translated and needs no Node.js:
the body runs as written on an ECMAScript engine linked into the KilasFlow
binary, in a worker process the server starts from its own executable. What the
code sees, the helpers and static data it has, what is refused, how it differs
from n8n and the limits that bound it are on the
[Code (JavaScript)](/guides/code-javascript/) page. Three things are specific to
importing one.

**The source crosses byte for byte.** `mode` and `jsCode` are copied as n8n
wrote them (line endings, tabs, trailing spaces and non-ASCII included), and a
`{{ }}` inside the code is code, never an expression. Exporting the node gives
the same source back.

**What the runtime cannot run faithfully blocks the import.** A body that uses
an async generator, `import`, an unsupported regular-expression flag, a module
the runtime does not ship or `this.getCredentials` imports with a **blocking**
diagnostic naming the construct and its line, in the sentence a Python Code
node gets. The full list is under
[what is refused, and when](/guides/code-javascript/#what-is-refused-and-when).

**Earlier imports run without importing again.** Workflows imported before
JavaScript ran kept their Code nodes as the `kilasflow.foreignCode`
placeholder; a JavaScript body there now runs exactly as a Code (JavaScript)
node does.

### The Sort node's comparator

n8n's Sort node has a third type, **Code**, whose `code` is the body of a
comparator. It imports as the Sort node with that type and runs on the same
runtime as the Code node, in the same workers and under the same limits; the
source crosses byte for byte, and what the runtime cannot run is refused at
import as it is in a Code node. The body sees `a` and `b`, two whole items, and
`items`, the whole list; like n8n's, it is a plain function, so `await` is a
syntax error. Items the comparator calls equal keep the order they arrived in.

Two things differ from n8n, both so that a sort never comes out differently
with nothing to say so:

- **The comparator must return a number.** n8n turns a boolean, a string or
  nothing into some number and sorts by it, but where that comparison is not
  consistent the order depends on V8's own sorting algorithm, which this
  engine does not share. So a comparator that returns anything else, or `NaN`,
  fails with a named error saying what it returned, for which two items, and
  on which line when it has one `return` and that return gave the value.
  `return a.json.x > b.json.x` is the
  usual culprit; `return a.json.x - b.json.x` is what it means.
- **The comparator decides the order and nothing else.** The node moves its
  own items into that order, files and lineage included; a change the
  comparator makes to `a` or `b` is not kept, where n8n would keep it.

A comparator with no `return` of its own is refused when the workflow is
saved, as n8n refuses it before it runs. A Sort whose comparator was never
edited arrives with no `code` at all, because n8n leaves a default out of its
export; it runs a comparator that behaves as n8n's default does, sorting by
`myField`, and exports back without one.

Python is the one Code-node language that does not run; see
[Python Code nodes](#python-code-nodes).

## The database nodes

The PostgreSQL and MySQL nodes carry n8n's whole operation set (`executeQuery`,
`insert`, `update`, `upsert`, `select`, `deleteTable`), and three specifics are
worth knowing before you import one.

**`deleteCommand` is always written explicitly, in both directions, because the
two systems default it differently.** n8n's default is `truncate`; this node's is
`delete`. A node whose author never opened that dropdown carries no key at all,
so letting the absence cross the boundary would mean each side read its own
default and an "empty this table" would silently become a row delete. The
importer therefore writes `truncate` when n8n stored nothing, and the exporter
writes `delete` when KilasFlow stored nothing. A default never crosses.

**Query replacements are split on every comma, because that is what n8n does.**
n8n stores bound values as one comma-separated string with no escape, and splits
on the comma at run time. That means a value containing a comma was already
two values over there, and there is nothing in the stored document that could
say otherwise. The importer reproduces n8n's own splitting exactly, including
its quirk of dropping an empty entry from `a,,b` while keeping a whitespace-only
one from `a, ,b`, and reports the resulting count as **lossy** rather than
guessing:

> n8n's query replacements were split on the comma into 3 bound values, which is
> what n8n itself does with them — its format has no escape, so a value
> containing a comma was already two values there and is two here

Check that number against what your query expects. Going forward, set the node's
own **Query Parameters** field to a JSON array, which has no such ambiguity.

**Three options are kept on the form and not acted on.** They are named rather
than silently ignored, and a test fails if a fourth is ever added without either
an implementation or an entry on this list:

| Option | Why it does nothing |
| --- | --- |
| `delayClosingIdleConnection` | How long an idle connection stays open is a server setting, `sql.pool_idle_time`. |
| `queryReplacement` | n8n stores bound values here as a comma-separated string; this node binds a JSON array in its own Query Parameters field, and the importer translates one into the other rather than keeping both. |
| `treatQueryParametersInSingleQuotesAsText` | It governs n8n's own textual substitution, which this node does not do: every value is bound. |

Any *other* option a newer n8n writes is filtered out on import and reported as
dropped, naming the keys. That filtering is not fussiness: the node's own
validator refuses a key this server does not know, so passing an unknown option
straight through would turn an import into a workflow that cannot even be saved.

## Going back to n8n

Export is the same operation in reverse:

```bash
curl -sS -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  "https://your-host/api/v1/workflows/$ID/export?format=n8n" | jq '.workflow'
```

The response carries the n8n document, a `lossy` list in the same three
severities, and the `supportedMappings` list.

**An unsupported placeholder goes back as the node it came from**, whole: its
parameters, credentials, notes and retry policy, all from the capsule. The node
came from n8n and belongs there.

**A KilasFlow node with no n8n equivalent is exported under its own type.** n8n
will not recognise it, will show it as unrecognised, and will refuse to run the
workflow. That is the honest outcome and it is a deliberate change from omitting
the node: omitting it took every edge that touched it too, so a linear workflow
came out as two disconnected halves and looked complete while running only the
first part. Keeping the node keeps the graph's shape, and the one node that
cannot work says so where it is.

**An imported node goes back at the version it arrived at**, not at a fixed pin,
provided n8n publishes that version. A node imported at PostgreSQL 2.4 and
rewritten to the 2.7 pin on the way out would go back with different `DATE`
handling than it arrived with. Below 2.7 n8n hands `DATE` columns back as
JavaScript `Date` objects where this server returns RFC 3339 strings, so that is
a behaviour change with nothing in the diff to show for it. A node sitting at
exactly the version this server registers was authored here rather than
imported, and does get the pin. Where n8n does not publish the version at all,
the export falls back to the pin, because n8n's type lookup is an exact match
with no resolve-down and a version it does not have makes it refuse to open the
file.

Two things export does **not** carry, and it is worth knowing before you treat
a round trip as lossless:

- **Credential references.** They are KilasFlow identifiers and mean nothing in
  an n8n instance, so they are reported as lost rather than emitted as broken
  references. Reattach credentials in n8n.
- **Workflow settings this server invented.** The exported `settings` carry the
  execution order, the timezone, the workflow's own `executionTimeout`, its
  `errorWorkflow` and the four execution-saving settings, all n8n's own; any
  other key is left out, because n8n would ignore it.

A node's note, its error handling (`onError`, `continueOnFail`, `retryOnFail`,
`maxTries`, `waitBetweenTries`, `alwaysOutputData`, `executeOnce`), its
switched-off flag and the workflow's pinned data do go back.

So do tags. They are written in document order as `{"name": "…"}` objects
with no `id`: ids belong to one n8n instance, and when n8n imports a file it
matches each tag to an existing one by name and creates the ones it does not
have. The key is left out when the workflow has no tags.

## How far the importer actually gets

Everything above describes the mechanism. This section is the measurement.

### The instrument

A regression corpus of **40 workflows** is scored on every change that has the
corpus at hand. Thirty-eight come from n8n's own node test fixtures and from the
WAHA templates repository. They are real workflows written by other people, not
examples written to pass. The other two are controls of our own. Each is scored
into three cumulative tiers:

| Tier | What it means |
| --- | --- |
| **imported** | `Import` returned no error: the file was read and a document was produced. |
| **activatable** | `Compile` returned no error: the workflow would activate. |
| **runnable** | The workflow ran to completion with every outbound call refused by policy. |

A fourth state matters for reading the score honestly. A fixture recorded as
**blocked** compiled, began running, and was stopped by the offline policy
refusing an outbound HTTP or database call. That is a limit of the instrument,
because the harness refuses every outbound call by design, and not a defect in the
workflow. Only a fixture that is neither runnable nor blocked actually failed to
execute.

### The score

**Measured 27 November 2026, over the 40 fixtures of the regression corpus.**
That corpus is the importer's test set, not a sample of what people import. It
includes n8n's own test scaffolding and workflows chosen to exercise specific
nodes. Do not read the share below as the share of public templates that import
and run as they are: workflows people publish lean harder on nodes KilasFlow
does not implement; the [template scoreboard](#public-templates) measures those.

| Tier | Count | Share |
| --- | ---: | ---: |
| imported | 40 | 100% |
| activatable | 15 | 38% |
| runnable | 15 | 38% |
| _stopped only by the offline policy_ | 0 | 0% |

**Every one of the 15 activatable fixtures ran to completion.** Nothing that
compiled then failed on its own terms.

### What the other 25 fail on

The 25 fixtures that do not reach `activatable` fall into two classes, and
neither is about import fidelity:

- **Twelve stop at a node that exists only inside n8n's test harness**
  (`n8n-nodes-testing.testData`). These are n8n's own unit-test scaffolding
  rather than workflows anybody runs, and the node will never be mapped. They
  are in the corpus because they exercise the If and Set nodes thoroughly, which
  is what they are useful for.
- **Thirteen stop at a credential that does not exist**: ten WAHA, three
  PostgreSQL. This is the expected and correct outcome for a workflow imported
  into an instance where nobody has created a credential yet, and it is the same
  thing you will see on your first import. It is not a fidelity failure.

Set against the node census across the same corpus, the eight most common types
by a wide margin are all mapped: No Op, Set, Sticky Note, HTTP Request, If,
Manual Trigger, WAHA and Postgres, together well over three hundred instances.
The ninth is `n8n-nodes-testing.testData`, which is the test scaffolding above.

### Public templates

A second scoreboard imports the 500 most-viewed templates on n8n.io, as ranked
on 15 December 2026, and counts the ones with nothing left to replace:

| Tier | Templates | Share |
| --- | ---: | ---: |
| imported | 499 | 99.8% |
| ready (only credentials to attach) | 365 | 73.0% |
| of which clean (nothing to attach either) | 71 | 14.2% |

The one file that is refused is not valid n8n JSON. The other 134 each hold a
node or a setting to replace by hand, most often a sub-workflow call to map, an
OpenAI step that calls the Assistants API, or an X node. Ready is about the
import: nobody ran these templates against the real services.
[COVERAGE.md](https://github.com/kilaslab/kilas-flow/blob/main/internal/interop/n8n/templates/COVERAGE.md)
lists the node types that block the most.

### Two cautions about the regression corpus

**It is a floor, not a ceiling, and it has a date on it.** The baseline was
last regenerated on 27 November 2026 and the importer has changed since. Take 38%
activatable as the number that was true on that date and not as a claim about
today, and re-run it yourself rather than trusting this page:

```bash
KILASFLOW_N8N_REFERENCE=/path/to/n8n make corpus
go test ./internal/interop/n8n/corpus -update-baseline
```

**It is not a comparison.** 38% activatable does not mean two thirds of *your*
workflows will fail. All 25 failures are a credential nobody
created or n8n's own test scaffolding. What the number is good for is the thing
a number is normally bad for: it is a measurement this project publishes about
itself, including the parts that look bad, so that you have some reason to
believe the mapping tables above.

:::note[Why you cannot see the fixtures]
The corpus is measured, never committed. n8n's fixtures are under
`LicenseRef-n8n-sustainable-use`, and the WAHA templates repository carries no
licence file at all (the GitHub API reports `license: null`), which is stricter
than a restrictive licence rather than looser. Both are fetched into a
gitignored directory, pinned by upstream commit and verified per file by
digest. Only the aggregate scores in this section are published. A clean clone
has no corpus, and the corpus-dependent tests skip with the command that fixes
it.

The same boundary explains the whole approach: no n8n source is used, no n8n
package appears in any manifest, and the format is reimplemented from its
observable behaviour rather than adapted. A test in `internal/guardrails`
enforces that on every run rather than trusting anyone to remember it.
:::

## Current limits worth planning around

- **A Python Code node does not run**, and a JavaScript one runs on an
  interpreter rather than V8, with the differences listed on
  [the Code (JavaScript) page](/guides/code-javascript/#differences-from-n8n).
- **The node subset is a list**, not every n8n node:
  `internal/interop/n8n/n8n.go` is the list of record, and the tables above
  name every type on it. Anything outside it imports as a
  placeholder that blocks activation. If your workflows lean on integrations
  that are not in those tables, import them and read your diagnostics rather than
  guessing: each one will import, open, and not run
  until you replace that node. In most cases an HTTP Request node against the same
  API does it, since that is what the missing node would have been doing.
- **Two losses are not in the report yet.** An Information Extractor whose schema
  comes from a JSON example arrives without a schema: add the attributes again. A
  Postgres or MySQL node at version 1 that inserts arrives without its columns:
  set the values to send before you activate.
- **n8n's caller policy and the other global settings have no equivalent.**
  `settings` is read for the timezone, the workflow's own `executionTimeout` and
  `errorWorkflow` and the four execution-saving settings, all of them carried and
  honoured. It is also read for the
  execution order: KilasFlow always runs the `v1` order, so a file that says
  `v1` (every KilasFlow export does) imports without an issue and `v0` is
  reported as lossy; a file with no execution order at all stays silent. The rest is reported as dropped rather than quietly
  applied.

For what exists more broadly and what does not, start with
[what KilasFlow is](/start/what-kilasflow-is/). For the node types available to
replace an unsupported one with, see the
[node catalogue](/reference/node-catalogue/).
