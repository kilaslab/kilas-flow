---
title: Import from n8n
description: Move an n8n workflow into KilasFlow, read the import report and fix what it lists.
---

KilasFlow reads the file that n8n exports and makes a workflow of its own from it. With
each import you get a **report** of what changed or was left out. Most of the work is
going through that report.

## What an import does

- **Nodes KilasFlow has** arrive with their settings, expressions, notes, retries and
  error handling. [n8n nodes](/reference/n8n-nodes/) lists every type, and what differs.
- **Nodes it doesn't have** become placeholders. A placeholder keeps the whole original
  node. You can save and edit the workflow, but you can't activate or run it until you
  [replace the placeholder](#replace-a-placeholder).
- **Credentials stay behind**, because n8n leaves the secrets out of a workflow's export.
  [One command](#bring-the-credentials) brings them, or you create each one again.
- **Webhook and chat addresses change.** You give the new ones to whoever calls them.
- **Tags, pinned data, the time zone, the execution timeout, the error workflow** and the
  settings for which runs are saved come along. From a file over 1 MiB the pinned data stays
  behind, and the report says so.

## Move a whole n8n

Import everything at once, and the calls between your workflows stay connected.

1. **Export.** On the n8n server, run `n8n export:workflow --all --output=export.json`. In
   Docker, put `docker exec -u node <container>` before it and copy the file out. Files that
   you exported one by one work too.
2. **Look first.** Press **Import n8n** in the dashboard and choose the file, or several.
   The dialog lists every workflow with what stands in its way. Nothing is saved yet.
3. **Bring the credentials**, [with one command](#bring-the-credentials) or by hand. The list
   names each credential your workflows use, with its type here. One with the same name as in
   n8n is attached for you. The same goes for data tables: create one with the same name, and
   add its rows from n8n's CSV.
4. **Import.** Every workflow becomes a draft. One that can't be read is listed with the
   reason, and the others are imported all the same.
5. **Switch over one by one.** An import activates nothing. Fix what the report calls
   `blocking`, give out the [new webhook address](#6-change-the-webhook-addresses), switch
   the workflow off in n8n and activate it here. A workflow that calls another can only be
   activated after it. Select several in the list and press **Activate**, and KilasFlow works
   out the order.

What the import connects by itself:

- **Calls to other workflows**, whichever comes first in the file, also when two call each
  other. If the called workflow isn't in the file, the report says so.
- **The error workflow** that a workflow's settings name. A workflow that was its own error
  workflow in n8n loses it: move its Error Trigger to a workflow of its own.

Workflows that are archived in n8n are left out unless you ask for them. One import takes
1,000 workflows and 16 MB.

From a terminal it is [two commands](/reference/cli/#import-and-export-n8n-workflows), and an
agent has the `workflow_import_all` tool.


### Bring the credentials

n8n can write its credentials to a file, with every secret in plain text. Do this where nobody
else can read it, with the [CLI signed in](/reference/cli/) to your KilasFlow:

```sh
(umask 077; n8n export:credentials --all --decrypted --output=credentials.json)
kilasflow credential import-n8n --file credentials.json --preview
kilasflow credential import-n8n --file credentials.json --yes
rm credentials.json
```

`--preview` lists each credential by name and type and stores nothing. The secrets go straight
into KilasFlow's encrypted storage, and no output repeats one. Then import the workflows with
`--connect-by-name`, or in the dashboard, and the nodes find their credentials.

- **Google, Microsoft, Slack, Reddit and other sign-ins stay connected** if an account was
  connected in n8n. Press **Connect** on the others. For that, add KilasFlow's callback address to
  your app at the provider first.
- **Let one server use a sign-in.** Microsoft, Slack and others replace its token at each renewal,
  so switch the workflows off in n8n before they run here.
- **Fill in Allowed hosts** on header, bearer and basic credentials that list none. Until then they
  may go to any host, and an AI agent's key with scopes can't run a workflow that uses them.
- **Groq, DeepSeek and xAI keys** become a bearer token that may go to that service alone.
- **A type KilasFlow doesn't have** is listed as `skipped`. Store its key as a header or bearer
  credential and use an HTTP Request.
- **Settings without a place here**, such as an SSH tunnel, are named under the credential.
- **Run the command again** whenever you like: a credential with the same name and type is left
  as it is.

## Import a workflow

### 1. Export from n8n

Export the workflow from n8n as a file. For a file with several workflows in it, see
[above](#move-a-whole-n8n).

Two nodes may not have the same name. n8n's file connects nodes by name, so KilasFlow
refuses it with a `422`. Rename one of the nodes in n8n and export again.

### 2. Import the file

Press **Import n8n** in the dashboard, then choose a file, enter a URL or paste the
export. The dialog shows what would change. Press **Import workflow** to save it.

![The Workflows page, with Import n8n marked beside New workflow](../../../assets/guides/import-button-light.webp)

![The import dialog: 1, Choose file. 2, the field for a pasted export](../../../assets/guides/import-dialog-light.webp)

If the workflow calls other workflows, [import those first](#5-connect-sub-workflows).

You can also copy nodes on an n8n canvas and paste them on a KilasFlow canvas. Their
report opens from the status line, under **View paste report**. A paste leaves out pinned
data, tags and workflow settings.

### 3. Read the report

Open **Import report** in the editor's toolbar.

![The editor’s toolbar, with the Import report button and its number of entries marked](../../../assets/guides/import-report-button-light.webp)

Each entry names a node, says what
happened and has one of three severities:

| Severity | Meaning | What to do |
| --- | --- | --- |
| `blocking` | The workflow can't run as it was imported. | Fix it before you activate. |
| `lossy` | It came along, but works differently. | Decide if the difference matters to the next steps. |
| `dropped` | It didn't come along. | Decide if you need it. |

Go through every `blocking` entry. Activation checks the workflow and doesn't read the
report, so it can succeed with work left to do. An HTTP Request without its credential
activates, and so does a Data table node that still names n8n's table.

The report misses a few differences. [n8n nodes](/reference/n8n-nodes/) marks them as
*not in the report*, so look up the nodes you use there. These can touch any workflow:

- **Your own network is closed.** A step can't reach a database or a service on the same
  Docker network or LAN until whoever runs the server
  [allows that host and port](/concepts/safety-boundaries/#outbound-http).
- **A run ends after two minutes** if its workflow has no **Execution timeout** of its own.
  Waiting does not count. n8n sets no limit by default.
- **A wait ends.** A Form page, and a Wait for a webhook or a form, fail the run after 24
  hours, unless the Wait has a limit of its own. No wait lasts longer than 7 days, and a
  workflow that another one waits for can't wait.
- **A Wait until a date uses UTC** unless **Timezone** is set on the node. The workflow's
  own time zone does not count there. A Date & Time step you add yourself is the same. An
  imported one has the zone it needs [written on it](/reference/n8n-nodes/#date--time).
- **A vector store's Get many** gives one item with a list of matches. n8n gives an item
  for each match, and so does Pinecone here.

### 4. Attach credentials

An entry about a missing credential names its type and the name it had in n8n. Press
**Attach credential** on the entry, then pick one of yours or create it there. Your choice
goes on every node the entry names. Save the workflow to keep it.

![The import report with two blocking entries, and Attach credential marked on the one about Telegram](../../../assets/guides/import-report-light.webp)

If KilasFlow has no such type, the entry says so and names what you can use.

### 5. Connect sub-workflows

n8n names a called workflow by an ID that means nothing here. Such a call is `blocking`
until you say which KilasFlow workflow it means.

Import the called workflows first. When you then import the caller, the dialog lists each
n8n ID under **Called workflows**. Pick the workflow that replaces it. You can also pick
it later, in the node. Activate the called workflows too, or the call fails.

A sub-workflow that was written into the node as JSON, or read from a file or a URL,
stays blocked. Save it as a workflow of its own and pick that.

The error workflow is listed there too.

If you [import all of them together](#move-a-whole-n8n), this step does itself.

### 6. Change the webhook addresses

Each webhook trigger gets an address of its own, such as:

```
https://your-host/webhook/9f2c1ae0b41d6c8e5a7f30b2d4e19c86
```

Give the new address to every service that calls the workflow. It exists from the import
on, answers while the workflow is active and never changes.

The path in the node is only a label, taken from the node's name when n8n's file has
none. Two active workflows in one workspace can't have the same label, so rename one if
you import a template twice. If you move several clients, give each a [tenant](/operate/tenants/)
of its own.

### 7. Activate and try it

Activate the workflow. If a node still can't run, KilasFlow refuses and names it. Then run
the workflow once by hand and compare the result with n8n's before you send it real
traffic.

## Replace a placeholder

Select the placeholder. It shows the original type and settings, why it can't run and,
where there is one, the node to use instead. Press **Replace node** and pick. The new node
takes over the name, the note and the connections. You fill in its settings again.

![The settings of a placeholder, with Replace node marked](../../../assets/guides/import-replace-light.webp)

For a service KilasFlow has no node for, an [HTTP Request](/reference/n8n-nodes/#http-request)
to the same API usually does the work. An operator can also install the n8n package of a
[community node](/guides/community-nodes/#install-an-npm-package). After that,
import the workflow again.

## What does not come along

### The Code node

JavaScript runs as it was written, without changes to the source. The import blocks code
that uses something the runtime doesn't have, and names the line.
[JavaScript code](/guides/code-javascript/#what-is-refused-and-when) lists what is
refused and what differs.

Python runs only if you [switch it on](/guides/code-python/), which is an experiment. The
import then names each package the code would miss. Otherwise the node keeps your source, and
the workflow can't be activated until you rewrite it in JavaScript or use native nodes such as
Filter, Set and Aggregate. The old Function and Function Item nodes always need that.

### Loops

These loops run:

- a loop that closes on a Loop Over Items node;
- a loop with a Wait on it, at most 100 rounds in one run;
- a loop through an If or another branch whose other output leaves the loop, at most 100
  rounds.

A Merge on the second or third kind stops it from running. The report has one `blocking`
entry for each loop that can't run, with the names of its nodes. Rebuild it around Loop
Over Items, or put a Wait on it.

### Nodes no trigger reaches

n8n never runs a node that no trigger leads to. KilasFlow refuses one, so the import
switches it off and reports it as `lossy`. To use the node, connect it and switch it on.
What was wrong with its own setup then counts again.

A node that nothing feeds and that KilasFlow doesn't have stays on, because it may be a
trigger. The same goes for a workflow in which the trigger leads nowhere. Both are
`blocking`.

### Workflow settings

| From n8n | Here |
| --- | --- |
| Execution order | Always `v1`. Another value is reported, but a file that names none is not. |
| No timeout (`-1`) | The server's own limit applies. |
| Caller policy and other settings | Not carried. |
| Static data | Not carried. The workflow starts with none. |
| Pinned files | Only the JSON of a pinned item comes along. The report names each node that had one. |
| Tags | At most 20, of 24 characters each. |
| Retries | At most 8 tries, and 300,000 ms between them. Higher values are lowered without an entry in the report. |

### Expressions

`{{ … }}` works as in n8n, and the import translates the `=` that marks an expression.
Four kinds stop working:

- An expression in a field that takes only a fixed value here, such as the name of
  the field a Sort sorts by. The report names it. Set a fixed value.
- An expression with a loop or an assignment is refused, and so is a regular expression that
  looks ahead or behind or matches a group again. Move it to a Code node.
- A function that is not in the [list](/reference/expression-grammar/#functions), such as
  `localeCompare()`, is refused. So is `$evaluateExpression()`. The report names each one.
- `$('Name').item` fails when KilasFlow can't tell which item belongs to which, for
  example after a node that merged unrelated items.

The values behind `$vars` and `$env` stay in n8n, and the report doesn't say so. Create the
[variables](/reference/expression-grammar/#variables) again. `$env` reads only what the
operator [allows](/concepts/expressions/#environment-variables).

## Import over the API

```bash
curl -sS -X POST https://your-host/api/v1/workflows/import \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H 'Content-Type: application/json' \
  -d "$(jq -n --slurpfile wf ./my-workflow.json \
        '{format:"n8n", workflow:$wf[0], name:"My workflow (imported)"}')"
```

A file that can't be read gives a `422` with the reason. Anything else gives a `201`, also
when the report has `blocking` entries:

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
      "reason": "this node used wahaApi \"WAHA account\" in n8n. …"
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

`unsupported` is the report. An entry can also have `replacement` and `replacementType`,
the node to use instead, and `credentialTypes`, the types that fit a missing credential.
Put your host before the `url` of a webhook.

- **Sub-workflows.** Add `workflowIds` to the body, a map from n8n's IDs to yours:
  `{"aBc123XyZ": "wf_01J…"}`. It takes at most 200. An ID of yours that doesn't exist
  gives a `422`, and nothing is saved.
- **A preview.** `POST /api/v1/workflows/convert` takes the same `format`, `workflow` and
  `workflowIds`, and saves nothing. Its `workflowReferences` lists the n8n workflow IDs
  that the file calls.
- **A whole export.** `POST /api/v1/workflows/import-all` takes `files`, each with its
  `name` and `content`, and answers `200` with one report for all. Read `failed` and
  `blocked`: a workflow that can't be imported doesn't stop the others. `preview: true` saves
  nothing. Give the answer's `workflowIds` to the next import to go on where it ended.
- **The report again.** `GET /api/v1/workflows/{id}/diagnostics` gives the report that was
  saved with the import.
- **From a terminal.** `kilasflow workflow import --file my-workflow.json` does the same.
  See the [CLI](/reference/cli/).

## Going back to n8n

```bash
curl -sS -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  "https://your-host/api/v1/workflows/$ID/export?format=n8n" | jq '.workflow'
```

Beside `workflow`, the answer has a report under `lossy`, with the same severities. It
also has `supportedMappings`, the n8n types that your server can import and export.

- Credentials don't go along. Attach them again in n8n.
- A placeholder goes back as the node it came from, with all its settings.
- A node that n8n doesn't have keeps its KilasFlow type. n8n shows it as unknown and
  refuses to run the workflow until you replace it.
- A setting that n8n's node doesn't have stays behind, such as a trigger's **Only run
  when**. The report names it if you changed it.
- An imported node goes back at the version it came from, if n8n has that version.
- Notes, error handling, tags and pinned data go back too.
