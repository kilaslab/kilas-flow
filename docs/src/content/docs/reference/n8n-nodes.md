---
title: n8n nodes
description: Every n8n node that KilasFlow imports, what it becomes, and where it works differently.
---

Look up the nodes of a workflow before you [import it from n8n](/guides/n8n-migration/).
The tables name every n8n type that imports. Any other type becomes a
[placeholder](/guides/n8n-migration/#replace-a-placeholder).

The import report names most settings that changed or were left out, and each credential
to attach. The notes below hold what you have to plan for. *Not in the report* marks a
difference that the report leaves out. The ones that can touch any workflow are [in the
guide](/guides/n8n-migration/#3-read-the-report).

A number after a type is the n8n version that imports. *Import only* means that an
export writes another n8n type. Your own server has the live list in
`supportedMappings`, in the answer of every
[export](/guides/n8n-migration/#going-back-to-n8n).

## Triggers

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.manualTrigger` | `kilasflow.manual` |
| `n8n-nodes-base.webhook` | `kilasflow.webhook` |
| `n8n-nodes-base.scheduleTrigger` | `kilasflow.schedule` |
| `n8n-nodes-base.cron` (legacy, import only) | `kilasflow.schedule` |
| `n8n-nodes-base.interval` (legacy, import only) | `kilasflow.schedule` |
| `n8n-nodes-base.executeWorkflowTrigger` | `kilasflow.executeWorkflowTrigger` |
| `n8n-nodes-base.errorTrigger` | `kilasflow.errorTrigger` |
| `n8n-nodes-base.formTrigger` | `kilasflow.formTrigger` |
| `@n8n/n8n-nodes-base.formTrigger` (import only) | `kilasflow.formTrigger` |
| `@n8n/n8n-nodes-langchain.chatTrigger` (1 to 1.5) | `kilasflow.chatTrigger` |
| `@n8n/n8n-nodes-langchain.chat` (1 to 1.3) | `kilasflow.respondToChat` |
| `@n8n/n8n-nodes-langchain.mcpTrigger` | `kilasflow.mcpTrigger` |
| `n8n-nodes-base.telegramTrigger` | `kilasflow.telegramTrigger` |
| `n8n-nodes-base.slackTrigger` | `kilasflow.slackTrigger` |
| `n8n-nodes-base.whatsAppTrigger` | `kilasflow.whatsAppTrigger` |
| `@devlikeapro/n8n-nodes-waha.wahaTrigger` | `pack.wahaTrigger` |
| `n8n-nodes-waha.wahaTrigger` (import only) | `pack.wahaTrigger` |
| `n8n-nodes-base.emailReadImap` | `kilasflow.emailReadImap` |
| `n8n-nodes-base.gmailTrigger` | `kilasflow.gmailTrigger` |
| `n8n-nodes-base.googleCalendarTrigger` | `kilasflow.googleCalendarTrigger` |
| `n8n-nodes-base.googleDriveTrigger` | `kilasflow.googleDriveTrigger` |
| `n8n-nodes-base.googleSheetsTrigger` (1) | `kilasflow.googleSheetsTrigger` |
| `n8n-nodes-base.rssFeedReadTrigger` (1) | `kilasflow.rssFeedReadTrigger` |
| `n8n-nodes-base.rabbitmqTrigger` | `kilasflow.rabbitmqTrigger` |
| `n8n-nodes-base.kafkaTrigger` (1 to 2) | `kilasflow.kafkaTrigger` |

### Webhook and Form Trigger

- A Webhook that answers with the last node's file is `blocking`. Use a [Respond to
  Webhook](#respond-to-webhook) with **Binary file**.
- A Form Trigger that redirects the visitor is `blocking`. End the workflow with a Form
  page that redirects.
- Not in the report: one request may hold 1 MiB
  ([`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes)), a form's
  files included. A request with files to a Webhook may hold 32 MiB (`webhook.max_upload_bytes`).

Forms have [more differences](#form).

### Chat Trigger

- The chat's address is new. Change it on every page that embeds the chat and in every
  link you shared.
- n8n's user sign-in becomes `kilasflowUserAuth`. It lets in every signed-in member of
  the workspace, without n8n's check that they may run the workflow.
- An expression in a chat setting is `blocking`. Put a fixed value there.

[Chat Trigger](/concepts/chat-trigger/#moving-from-n8n) lists the smaller differences.

### Respond to Chat

- It waits only for a free-text answer. An approval or a form is `blocking`.
- A wait ends after 7 days at most. Without a limit, the run fails after 24 hours.
- n8n's version of this node as an agent's tool (`@n8n/n8n-nodes-langchain.chatTool`)
  becomes a placeholder. Have the agent put the message in its answer.

### MCP Server Trigger

- It speaks Streamable HTTP at its own URL. A client that used n8n's older `/sse`
  address needs the new one.
- Not in the report: when a tool fails, the client reads `The tool failed.` and the ID
  of the execution. n8n sends the error's text.

### Slack Trigger

Not in the report:

- Paste the webhook address into the Slack app's Event Subscriptions page. Put the app's
  Signing Secret in the `slackApi` credential, or the trigger refuses every request.
- What the Slack app itself posts does not start the workflow. In n8n
  it does. Turn on **Include the app's own messages** to have it back.

### WhatsApp Trigger

Enter the webhook address and the verify token in the Meta app yourself, because
KilasFlow does not register them. The credential holds that token and the App Secret.

### Gmail Trigger

Not in the report, and the same in the Gmail node:

- With **Simplify** on, the `labelIds` stay beside `labels`, which has their names.
- With **Simplify** off, the item is Gmail's own message. The parsed parts are beside
  it, such as `from.value`, `textAsHtml` and `headers`.
- n8n's names, such as `From`, `labels` and `from.value`, come with **Message fields** on **With
  details**. An import is set to it. A node from before keeps what it gave.

### Email Trigger (IMAP)

Attachments are not stored, and custom search rules are not carried. Filter after the
trigger.

### RabbitMQ Trigger

- It takes a message off the queue once its run is stored. Set to delete messages when the
  run ends or later in the workflow, it becomes a placeholder.
- A limit on parallel messages, binary content and binding the queue to an exchange make
  it a placeholder too.

### Kafka Trigger

- It commits an offset once the message's run is stored, and never waits for the run to end.
  Set to commit for certain outcomes only, it becomes a placeholder.
- The consumer group goes on where n8n left it. Switch the workflow off in n8n first, or
  both share the messages.
- A schema registry or an expression makes it a placeholder. So does an option other than
  Read Messages From Beginning, JSON Parse Message, Only Message and Return Headers, unless
  its value is a default.

## Core and flow control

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
| `n8n-nodes-base.respondToWebhook` | `kilasflow.respondToWebhook` |
| `n8n-nodes-base.dateTime` | `kilasflow.dateTime` |
| `n8n-nodes-base.executeWorkflow` | `kilasflow.executeWorkflow` |
| `n8n-nodes-base.stopAndError` | `kilasflow.stopAndError` |
| `n8n-nodes-base.stickyNote` | `kilasflow.stickyNote` |
| `n8n-nodes-base.executionData` (1, 1.1) | `kilasflow.executionData` |
| `n8n-nodes-base.n8n` (1) | `kilasflow.kilasflow` |

### Merge

- The SQL Query mode is `blocking`.
- Combining by position with *Include Any Unpaired Items* and *Always Add Input Number* is
  `lossy`: the fields of an unpaired item get no number here.
- A match on fields with a number on every clashing name takes two inputs, no more.
- Version 1's *Merge By Index* with a left join is `lossy`.

Not in the report: objects that both items have are merged, as in n8n, and a list of the
later item replaces the other.

### Split Out

Not in the report: an object is split into its values in the order of their names. n8n has
them in the order they were written.

### Switch

Expression mode becomes one rule for each output: output 0 takes the items for which the
expression gives 0. It is `blocking` when the number of outputs is an expression too.

### Wait

A Wait for a webhook call keeps its HTTP method. Without one it is a GET, n8n's default, where
a new Wait here takes a POST. A `HEAD` is `lossy` and becomes a GET. So are its authentication
and its response. Programs that preview links end a GET wait too, so for a person's answer use
a form or [a message that waits for a response](/guides/ask-a-person/). A Wait imported before
0.2.0 goes on with a POST until you set its *HTTP method*.

### Loop Over Items

- Versions 1 and 2 have one output. It becomes `loop`, and an If on `noItemsLeft` that leaves the loop
  works as in n8n.
- Such a loop is `blocking` when code gathers its batches with an earlier run of a step, as in
  `$items('Step', 0, run)`: only the latest run is kept. Connect `done`, which gives the output of all
  batches, in place of that code.
- `$('Step').item` of a later step in the loop reads the round before, where one item came back into the
  loop, and is an error where more did. In n8n it gives nothing. `.first()`, `.last()` and `.all()` read
  the same in both.
- A loop that ended starts again by itself when new items come in. In n8n it needs *Reset* for that.

### Form

- A Custom HTML field shows its text only, and custom CSS is dropped.
- What the item says of a file is `fileName`, `mimeType`, `fileSize` and `binaryKey`,
  where n8n has `filename`, `mimetype` and `size`. The binary fields have n8n's names.
- An answer is stored under its field's label. n8n uses the **Custom Field Name** of a
  newer form (from 2.4). The report names each such field. Change the expressions that
  read it.
- An ending that returns a file is `blocking`. Show a completion screen.
- The time limit of a Form page is `lossy`. Use a Wait with a form and a limit.

Not in the report:

- A redirect at the end needs a full `http` or `https` address. A relative path is
  refused.
- On a Form page and a Wait with a form, a hidden field keeps the value the run gave it.
  What the browser sends for it is ignored.

### Respond to Webhook

- The JWT mode is `blocking`. Sign the token with a [JWT
  node](/guides/sign-up-and-log-in/#log-in) first, and respond with text.
- A response header listed twice is `lossy`, here and on a Webhook. n8n sends only the last
  one, and KilasFlow sends both. Remove the one the caller should not get.

Not in the report:

- **Binary file** needs file storage
  ([`binary.root`](/operate/configuration-reference/#binaryroot)). API and worker
  processes that run apart have to share it.
- **Binary file** fails when the item has several files and none of them is called
  `data`. Name the one to send. A file from pinned data fails too.

### Execution Data

Not in the report: an eleventh key, or a key with characters n8n doesn't allow, fails
the node. n8n drops or shortens it. `$execution.customData` can't be read back inside
the run.

### n8n

n8n's own node, which calls n8n's API, becomes the **KilasFlow** node. It acts on the
workspace that holds the workflow and needs no credential.

- It lists, reads, activates and deactivates workflows. It lists, reads and deletes
  executions. A run that has not finished can't be deleted.
- Creating, changing and deleting workflows become placeholders. Use the
  [API](/reference/api/). So do the Audit, Credential, Project and User resources.
- It returns KilasFlow's own workflow and execution objects. Check the expressions that
  read them.

Not in the report:

- An embed session, or an agent token for one workflow, can't save or run a workflow
  that holds this node. An agent token for the whole workspace can only read with it. To
  give an embedded workflow this power, put the node in a workflow of yours and grant
  that one as a sub-workflow.

## Data shaping

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.aggregate` | `kilasflow.aggregate` |
| `n8n-nodes-base.splitOut` | `kilasflow.splitOut` |
| `n8n-nodes-base.sort` | `kilasflow.sort` |
| `n8n-nodes-base.summarize` | `kilasflow.summarize` |
| `n8n-nodes-base.removeDuplicates` | `kilasflow.removeDuplicates` |
| `n8n-nodes-base.renameKeys` | `kilasflow.renameKeys` |
| `n8n-nodes-base.compareDatasets` | `kilasflow.compareDatasets` |
| `n8n-nodes-base.itemLists` (legacy, import only) | By operation: `kilasflow.aggregate`, `kilasflow.splitOut`, `kilasflow.sort`, `kilasflow.limit`, `kilasflow.removeDuplicates` or `kilasflow.summarize` |

### Sort

An import sets **Order of texts** to ignore case, with items without the field last, as in n8n.
One difference is left: in a field that has numbers and texts such as `"10"` and `"2"`, the
texts sort as numbers here.

A comparator you wrote in **Code** runs as it is, with two differences. Neither is in
the report:

- It must return a number. Anything else fails the node. Write
  `return a.json.x - b.json.x`, not `return a.json.x > b.json.x`.
- A change it makes to `a` or `b` is not kept. It decides the order and nothing else.

### Date & Time

- The difference between dates in several units, and the result without the input fields,
  come in as n8n has them.
- Version 1 formats with Moment. Its tokens become Luxon's: `YYYY-MM-DD[T]HH:mm` is
  `yyyy-MM-dd'T'HH:mm` here. Luxon has nothing for `Do`, `dd` or a small `am`, so the
  report says what they write instead.
- An input format stays behind. The node reads `01/02/2026` as the first of February.
- Version 1 reads a date in one zone and writes it in another. Here a step has one
  **Timezone**.
- A step without a zone gets the workflow's in **Timezone**. If the workflow names none,
  the field reads the server's with `{{ $now.zoneName }}`. A calculation of version 1 gets
  UTC, which n8n always writes there.
- *Format a Date* in version 2 gets UTC, unless *Use Workflow Timezone* is on or the date is
  `$now`, `$today` or another `DateTime`. n8n keeps the offset of a date that has one, and
  this node does not. The report says so.
- On the way back, n8n's node names a zone for the current date only. The report says so
  when another step's zone is not the workflow's.

### Remove Duplicates

Not in the report: what n8n remembered from earlier executions stays in n8n. The first
run lets every item through once.

### Split Out

An object splits into its values, in the order of their names. n8n takes them in the order
they were added.

### Summarize

The fields of the result keep n8n's names, such as `sum_order_total` for `order.total`. Columns
that join texts with different separators get the first one, and the report says so.

### Rename Keys

Renames by regular expression become **Patterns**. A pattern that looks ahead or back, such
as `a(?=b)`, is `blocking`: the step stops until you write it another way.

### Compare Datasets

A fuzzy comparison, a mix of versions for each field, or keeping every match makes the
node a placeholder.

## Files and formats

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
| `n8n-nodes-base.spreadsheetFile` (legacy) | Reading: `kilasflow.extractFromFile`. Writing: `kilasflow.convertToFile` |
| `n8n-nodes-base.moveBinaryData` (legacy) | To JSON: `kilasflow.extractFromFile`. To a file: `kilasflow.convertToFile` |
| `n8n-nodes-base.readWriteFile` (1, 1.1) | `kilasflow.readWriteFile` |
| `n8n-nodes-base.executeCommand` | `kilasflow.executeCommand` |

A node of this group that uses an option or a format KilasFlow doesn't have becomes a
placeholder, and the reason names it.

### Convert to File

- It writes CSV, XLSX, JSON, text, and a file from base64. HTML, iCalendar, ODS, RTF,
  the old XLS format and encodings other than UTF-8 become placeholders.
- Not in the report: the columns of a CSV or XLSX file come out in alphabetical order. Name
  them in the option **Columns** to set the order.

### Extract From File

- It reads CSV, XLSX, ODS, JSON, text, XML as text, and the text of a PDF. The old XLS
  format, HTML, iCalendar and RTF are `blocking`. Save an XLS file as XLSX or CSV first.
- Not in the report: every cell is text unless **RAW data** is on, and an empty cell is
  `""`. An ODS cell gives the value it stores, such as `1234.5`, not the text it shows.

### Spreadsheet File

- A read that detects the format takes CSV and XLSX files. Any other file fails its
  item.
- Writing XLS, n8n's default, becomes a placeholder. Use Convert to File with XLSX.

### Move Binary Data

- The native nodes keep the source on the item. n8n's node removed it.
- Not in the report: an item without the file fails the node. n8n's node dropped the
  item.

### Crypto

Signing works with RSA or elliptic-curve PEM keys over SHA1, SHA256, SHA384 or SHA512.
Another algorithm makes the node a placeholder, and so does a hash or HMAC of a file: the
node here reads text. The secret or private key that n8n keeps in a credential (version 2)
goes on the node.

### Compression

Not in the report: an archive holds at most 1,000 files and 128 MiB unpacked, and each
file at most 64 MiB.

### XML

Not in the report: elements are written in alphabetical order.

### Edit Image

- The shear and transparent operations, composite operators other than Over, and WebP
  output become placeholders.
- Text is drawn in one typeface, Go Regular. It has Latin, Greek and Cyrillic letters.

Not in the report:

- A file over 32 MiB, or a picture over 40 million pixels, is refused.
- An animated GIF keeps its first frame only.
- A WebP picture needs another output format in the options, or the node fails.

### Read/Write Files from Disk

- The node is off until the operator sets
  [`files.root`](/operate/configuration-reference/#filesroot).
- Every path is inside the workspace's own folder. `/data/report.csv` means
  `<files.root>/<tenant id>/data/report.csv`, so put the files there. A path that leads
  out of the folder, or starts with a drive letter, is refused.
- `fileSize` is a number of bytes. n8n gives text such as `1.2 kB`.
- A selector with `{a,b}` is `blocking`. Use one selector for each pattern.
- Not in the report: one read returns at most 1,000 files and 256 MiB for each item. One
  file may be as large as `binary.max_bytes`.

### Execute Command

The command runs on KilasFlow's server, so its programs and files have to be there. The
Docker image that we publish has no shell and no programs. The
[guide](/guides/execute-command/) says how to add them and who may use the node.

### Not offered

`n8n-nodes-base.writeBinaryFile`, `n8n-nodes-base.localFileTrigger`,
`n8n-nodes-base.ssh` and `n8n-nodes-base.ftp` become placeholders, because they reach
past one workspace's files. Use Google Drive for files, a Webhook or the Google Drive
Trigger to notice new ones, and an HTTP Request for another machine.

If a command only started Claude Code or OpenCode, use the [Coding
Agent](/guides/coding-agent/) node.

## Apps and data

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.httpRequest` | `kilasflow.httpRequest` |
| `n8n-nodes-base.postgres` | `kilasflow.postgres` |
| `n8n-nodes-base.mySql` | `kilasflow.mysql` |
| `n8n-nodes-base.redis` | `kilasflow.redis` |
| `n8n-nodes-base.supabase` (1) | `kilasflow.supabase` |
| `n8n-nodes-base.dataTable` | `kilasflow.datastore` |
| `n8n-nodes-base.airtable` | `kilasflow.airtable` |
| `n8n-nodes-base.notion` (2 to 2.2) | `kilasflow.notion` |
| `n8n-nodes-base.emailSend` (1, 2, 2.1) | `kilasflow.emailSend` |
| `n8n-nodes-base.gmail` | `kilasflow.gmail` |
| `n8n-nodes-base.googleSheets` | `kilasflow.googleSheets` |
| `n8n-nodes-base.googleDrive` | `kilasflow.googleDrive` |
| `n8n-nodes-base.googleDocs` | `kilasflow.googleDocs` |
| `n8n-nodes-base.googleCalendar` | `kilasflow.googleCalendar` |
| `n8n-nodes-base.googleTasks` | `kilasflow.googleTasks` |
| `n8n-nodes-base.googleAnalytics` (2) | `kilasflow.googleAnalytics` |
| `n8n-nodes-base.youTube` (1) | `kilasflow.youTube` |
| `n8n-nodes-base.microsoftOutlook` | `kilasflow.microsoftOutlook` |
| `n8n-nodes-base.microsoftExcel` | `kilasflow.microsoftExcel` |
| `n8n-nodes-base.telegram` | `pack.telegram` |
| `n8n-nodes-base.slack` (1 to 2.5) | `kilasflow.slack` |
| `n8n-nodes-base.discord` (2) | `kilasflow.discord` |
| `n8n-nodes-base.whatsApp` (1, 1.1) | `kilasflow.whatsApp` |
| `@devlikeapro/n8n-nodes-waha.WAHA` | `pack.waha` |
| `n8n-nodes-waha.WAHA` (import only) | `pack.waha` |
| `@aldinokemal2104/n8n-nodes-gowa.gowa` | `kilasflow.httpRequest` |
| `n8n-nodes-gowa.gowa` (import only) | `kilasflow.httpRequest` |
| `n8n-nodes-base.linkedIn` (1) | `kilasflow.linkedIn` |
| `n8n-nodes-base.facebookGraphApi` (1, 1.1) | `kilasflow.facebookGraphApi` |
| `n8n-nodes-base.reddit` (1) | `kilasflow.reddit` |
| `n8n-nodes-base.wordpress` (1) | `kilasflow.wordpress` |
| `n8n-nodes-base.github` (1, 1.1) | `kilasflow.github` |
| `n8n-nodes-base.apiTemplateIo` (1) | `kilasflow.apiTemplateIo` |
| `n8n-nodes-base.openWeatherMap` (1, 1.1) | `kilasflow.openWeatherMap` |
| `n8n-nodes-base.hackerNews` (1) | `kilasflow.hackerNews` |
| `n8n-nodes-base.rssFeedRead` (1 to 1.2) | `kilasflow.rssFeedRead` |

### Operations that become placeholders

The other operations of these apps import. An HTTP Request to the app's API can do most
of the missing ones.

| Node | Not here |
| --- | --- |
| Airtable | The Base resource, downloading attachments |
| APITemplate.io | Account: Get |
| Discord | Version 1. Message: Delete, Get, Get Many, React, Send and Wait. Files. The Channel and Member resources |
| Excel | Workbook: Delete. Sheet: Clear, Delete, Update, Append or Update. Table: Convert to Range, Delete |
| GitHub | Anything but issues, files, repositories, releases, reviews, users and organizations. The GitHub Trigger |
| Google Analytics | Universal Analytics, which Google has shut down |
| Google Docs | Updates that do more than insert, replace and delete text |
| Google Sheets | Version 3. Creating and deleting tabs or spreadsheets in versions 1 and 2 |
| Notion | Version 1. The User resource, downloading files, mentions and equations |
| Outlook | Calendars, contacts, events, Send and Wait. Draft: Get, Update, Delete. Folder: all but Get Many |
| Reddit | Image posts. Profile: Blocked Users, Friends, Saved |
| Redis | The Redis Trigger |
| Slack | Message: Delete, Get Permalink, Send and Wait. Files, reactions, stars, user groups. Channel: all but History and Replies |
| WhatsApp | Send and Wait, contacts, templates with buttons, currency or date variables |
| WordPress | The User resource |
| YouTube | Channel: Update, Upload Banner |

A setting that such a node doesn't have makes it a placeholder too. An unsupported
operation of Airtable or Google Sheets keeps the node, as `blocking`.

### Servers on a private network

Not in the report: KilasFlow refuses to connect to a private or loopback address, for a
database, a Redis, an Ollama or any API. The operator allows a server by its `host:port`
in
[`outbound.allowed_private_endpoints`](/operate/configuration-reference/#outboundallowed_private_endpoints).

### Long lists

Not in the report: **Return all** has a limit. Above it the node fails with an error,
except Google Drive and Gmail, which stop there without one. Narrow the filters, or
split the read.

| Node | Most results |
| --- | ---: |
| Gmail (this one is in the report) | 500 |
| Google Drive, and the KilasFlow node | 1,000 |
| GitHub, Google Tasks, Notion, Outlook, Reddit | 10,000 |
| Google Calendar | 50,000 |
| Airtable, Excel, Supabase, WordPress, Slack's history, replies and members | 100,000 |

### HTTP Request

- Sign in with a Basic, Header, Bearer, Query, Custom or OAuth2 credential, or with a
  service's own type that KilasFlow has. Digest and OAuth1 are `blocking`.
- [Pagination](/guides/lists-in-pages/) and batching are kept. Without a limit in n8n, the step
  gets at most 1,000 pages for each item, and fails if there are more. A tool has no batches.
- Certificates are always checked. A server with a private or self-signed one fails.

Not in the report:

- A request ends after 30 seconds, also when the node's timeout is longer. An answer over
  8 MiB fails the node. The operator raises
  [`outbound.timeout`](/operate/configuration-reference/#outboundtimeout) and
  [`outbound.max_response_bytes`](/operate/configuration-reference/#outboundmax_response_bytes).
- An object inside the JSON for the query fails the item. Lists work.
- As an agent's tool, it sends `null` for a body field whose expression finds nothing. In n8n,
  and as a step here, the field is left out.

### PostgreSQL and MySQL

- Query Replacement becomes **Query parameters**, split at every comma as n8n does it. A
  value with a comma in it was two values in n8n too. Write the values as a JSON array.
- A query with `{{ }}` in it is `blocking`, and so is one with several statements. Put the
  values in **Query parameters**, and give each statement a step of its own.
- A write that maps its columns automatically is `blocking` when the file doesn't list
  them. Attach the credential, open **Columns** and load them.

Not in the report:

- JSON and array columns are objects and lists, as in n8n. Arrays of `bigint` and `numeric`
  follow *Output large-format numbers as*, so they hold text by default. An array of an enum
  stays text, `{a,b}`: select it as `moods::text[]`. MariaDB has no JSON type, so such a column
  is text there.
- A `DATE` column gives text such as `2026-12-23T00:00:00Z`. PostgreSQL nodes in n8n
  below 2.7 give a JavaScript date.
- A `bytea` or `BLOB` value that is no text comes as hex: `\x89504e47` from PostgreSQL,
  `0x89504e47` from MySQL. To write it to another row, give PostgreSQL the value as it is.
  In MySQL, write `UNHEX(SUBSTR(?, 3))`. n8n gives the bytes as an object.
- Two options stay on the form and do nothing. `delayClosingIdleConnection` is the
  server's [`sql.pool_idle_time`](/operate/configuration-reference/#sqlpool_idle_time).
  `treatQueryParametersInSingleQuotesAsText` is not needed, because values never become
  part of the SQL text.

### Redis

Not in the report:

- **Keys** returns at most 10,000 names. If there are more, it adds the item
  `{"$truncated": true, "maxKeys": 10000}`.
- **Set** fails when the value doesn't fit the key type. A list or a set takes a JSON
  array. n8n stores such a value character by character.

### Supabase

- A node that used OAuth2 keeps its project. Attach a [connected
  account](/concepts/credentials/#supabase). Without a project reference it is `blocking`.
- An Update or Delete with an empty filter is refused, because it would change the whole
  table.

Not in the report:

- n8n adds a secret key to a project that has none. KilasFlow does not, so create one in
  Supabase.
- Each item is a request of its own, with parameters read for that item. n8n inserts all
  items in one request.
- An Update or Delete with two conditions on one column applies both. n8n uses the last.
- An Update or Delete refuses a filter string on a related table, such as `items.id=eq.5`.
- A number too long for JavaScript, such as a large `bigint` ID, comes out as text.
- A parameter in a filter string stands only for a value, as in `name=eq.$1`. In another
  place, such as `id=$1`, it is refused.
- Set **Order by** when you read more than 1,000 rows, or rows can repeat or go missing
  between pages.

### Data table

n8n's tables don't come along, so the node is `blocking`. Create the [data
table](/guides/data-tables/) and pick it in the node.

### Airtable

- It signs in with a personal access token. API keys and OAuth2 are `blocking`.
- Not in the report: an Update fails the item when no record matches. An empty value in
  a matching column matches nothing.

### Notion

- It signs in with the secret of an internal integration, not with OAuth2. Share each
  page and database with that integration in Notion, or Notion answers 404.

Not in the report:

- A database with several data sources fails. Put the ID of the data source in
  **Database**.
- With **Simplify** off you get the answer of Notion's API version 2026-03-11.
  `archived` is `in_trash` there, and a database's properties are on its data source.

### Send and Wait for Response

It works in Gmail, Send Email and Telegram as [described
here](/concepts/webhooks/#send-and-wait).

- Custom CSS is dropped. A custom form is `blocking` in Telegram, and so is **Approve
  Within Chat**. Anyone in the chat can press the buttons that replace it.

Not in the report:

- The server needs its public address
  ([`server.public_url`](/operate/configuration-reference/#serverpublic_url)), or
  nothing is sent.
- The button in the message opens a page with a second button. Only that one records the
  answer, so a mail scanner can't answer.
- Without a limit the run fails after 7 days. n8n waits forever. With a limit the run
  goes on, as in n8n.
- In the answer of a custom form, an empty number is `null`, where n8n gives `0`.
- On Telegram, `\n` and `<br>` typed in the message stay as they are. A message that
  Telegram can't read as Markdown goes out as plain text. If Telegram's answer gets
  lost, a retry asks the question twice.

### Telegram

- A message without **Parse Mode** is sent as Markdown, as in n8n. If Telegram can't
  read the text that way (a single `_` or `*`), the step fails: choose another mode.
- The line that n8n adds to messages is not sent.

### Google Sheets

- Versions 1 and 2 are rewritten for the row operations. Compare the first result with
  n8n's, because empty cells and rows can come out differently.
- Not in the report: items that name different documents or sheets each go to their own. n8n sends
  all of them to the first item's.
- Not in the report: several items that delete rows with `{{ $json.row_number }}` delete the rows they
  were read from. In n8n each deletion moves the rows below it.
- Not in the report: deleting a spreadsheet needs the `drive.file` permission. Connect
  an older credential again. Only the file's owner can delete it.
- Not in the report: on a sheet without a header row, the columns come out in alphabetical order.
  Write the header row first to choose the order.

### Google Calendar

Not in the report:

- **First occurrence** in Get many also lists a series that was created before **After**. n8n leaves
  it out.
- n8n's node up to version 1.2 adds `nextOccurrence` to a recurring event. Use **Return next
  occurrence** in Get, or **Next occurrence** in Get many.

### Google Drive

Not in the report: a workflow imported with an older version lists files where n8n uploads one or
makes a folder. Import it again, or set **Operation** by hand.

### Google service accounts

Google Drive, Docs, Sheets, Gmail and their triggers that signed in with a service account import
that way. Attach a [Google Service Account](/concepts/credentials/#google-service-accounts)
credential. For Gmail it has to name the user to act as.

n8n's Calendar and Tasks nodes don't have this sign-in, so an export leaves it out and says so.

### Google Docs

Not in the report: with OAuth2, Create can put a document only in a folder that this app made.
The credential asks Google for no more than `drive.file`.

### Google Tasks

Not in the report: **After task** on an update moves the task. In n8n it has no effect.

### YouTube

- An update of a video needs its category. Without one the node is `blocking`.
- Not in the report: an update of a video or a playlist changes only what you set. n8n's
  update can clear the description and the tags and reset other settings.
- Not in the report: an HTTP Request that reads captions or comments with this credential
  needs `youtube.force-ssl` added to the scope.

### Outlook and Excel

Both need an app registration of your own in Microsoft Entra. Give the credential its
client ID, secret and tenant, then press **Connect**. Excel works on the files of the
account you connect. These are not in the report:

- Outlook refuses a search that has a `"` in it.
- Outlook sends attachments up to 3 MB.
- Excel can't append to an empty sheet, unless you append raw rows.

### Slack

- On OAuth2 the node acts as the app's bot, not as the person who connected it. Invite
  the bot to each channel it reads or writes.
- Not in the report: a search needs a user's token, because Slack refuses a bot. On
  `slackApi`, use an `xoxp-` token with `search:read`. On `slackOAuth2Api`, keep
  `search:read` in **User scopes** and connect again.

### Discord

The webhook's URL belongs in a credential. Version 1 of n8n's node keeps it in the
workflow, so rebuild that node at version 2.

### WhatsApp

- **Download** gives a link that works for a few minutes, as in n8n. **Download media**
  gives the file itself.
- Not in the report: an upload is at most 25 MiB.
- Someone with a WhatsApp username may write without a phone number. Then
  `messages[0].from` and `contacts[0].wa_id` are missing, in n8n too. Answer with
  `{{ $json.messages[0].from ?? $json.messages[0].from_user_id }}`.

### WAHA and GOWA

- A WAHA node at a version your server doesn't have is `blocking`. Versions differ in
  their outputs, so KilasFlow doesn't pick another one.
- GOWA becomes an HTTP Request. It covers sending text, a link and presence, the app's
  status and login, and listing devices. Anything else, media included, is a
  placeholder. Change the URL from `http://127.0.0.1:3000` to your GOWA server and
  attach a credential.

### LinkedIn

There is no Connect button. Paste a member access token with the scopes `openid`,
`profile` and `w_member_social`, and `w_organization_social` to post as a page. It lasts
about 60 days. When LinkedIn answers 426, set **LinkedIn API version** to a newer month.

### Facebook Graph API

- It signs in with an access token. OAuth2 is `blocking`.
- With **On error** set to continue, the error is under `error`. Read `$json.error.code`
  and `$json.error.httpCode`, where n8n has `$json.code` and `$json.statusCode`.

Not in the report:

- The links in `paging.next` and `paging.previous` have no `access_token`. Add it, or
  use the cursors.
- A file is at most 25 MiB.
- Query Parameters JSON that an expression turns into something other than an object fails
  the item. n8n sends the request without it.

### WordPress

- It signs in with an application password. OAuth2 becomes a placeholder.

Not in the report:

- The site's URL must start with `https://`, except on the same machine. Its certificate is
  always checked, whatever the credential said in n8n.
- A create, update or delete fails if the site redirects it. Put the final address in
  the credential.

### Reddit

Create a **web app** at reddit.com/prefs/apps with the redirect address from the
credential form, then press **Connect**.

### GitHub

- It signs in with a personal access token. A node that used OAuth2 is `blocking` until
  you attach one.

Not in the report:

- A GitHub Enterprise server needs an `https://` address.
- A file in a commit is at most 25 MiB.
- Listing the files of an empty repository gives no items. In n8n it fails.

### APITemplate.io

Not in the report: the node calls version 2 of the API, because APITemplate.io no longer
supports version 1. It can't use a regional host such as `rest-de`.

### OpenWeatherMap

Not in the report: the node always calls `api.openweathermap.org`. Another address in
the n8n credential is not used.

## AI

### Agent and chain types

| n8n node type | KilasFlow node type |
| --- | --- |
| `@n8n/n8n-nodes-langchain.agent` | `kilasflow.agent` |
| `@n8n/n8n-nodes-langchain.agentTool` | `kilasflow.agentTool` |
| `@n8n/n8n-nodes-langchain.modelSelector` | `kilasflow.modelSelector` |
| `@n8n/n8n-nodes-langchain.chainLlm` | `kilasflow.chainLlm` |
| `@n8n/n8n-nodes-langchain.chainRetrievalQa` | `kilasflow.chainRetrievalQa` |
| `@n8n/n8n-nodes-langchain.chainSummarization` (1, 2, 2.1) | `kilasflow.chainSummarization` |
| `@n8n/n8n-nodes-langchain.informationExtractor` (1 to 1.2) | `kilasflow.informationExtractor` |
| `@n8n/n8n-nodes-langchain.textClassifier` (1, 1.1) | `kilasflow.textClassifier` |
| `@n8n/n8n-nodes-langchain.sentimentAnalysis` (1, 1.1) | `kilasflow.sentimentAnalysis` |
| `@n8n/n8n-nodes-langchain.openAi` (1 to 1.8, 2 to 2.3) | `kilasflow.openAi` |
| `@n8n/n8n-nodes-langchain.googleGemini` (1 to 1.2) | `kilasflow.googleGemini` |

### Model types

| n8n node type | KilasFlow node type |
| --- | --- |
| `@n8n/n8n-nodes-langchain.lmChatOpenAi` | `kilasflow.lmChatOpenAi` |
| `@n8n/n8n-nodes-langchain.lmChatOpenRouter` | `kilasflow.lmChatOpenRouter` |
| `@n8n/n8n-nodes-langchain.lmChatAnthropic` | `kilasflow.lmChatAnthropic` |
| `@n8n/n8n-nodes-langchain.lmChatAzureOpenAi` | `kilasflow.lmChatAzureOpenAi` |
| `@n8n/n8n-nodes-langchain.lmOpenHuggingFaceInference` | `kilasflow.lmOpenHuggingFaceInference` |
| `@n8n/n8n-nodes-langchain.lmChatGoogleGemini` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatMistralCloud` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatGroq` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatDeepSeek` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatXAiGrok` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmChatOllama` | `kilasflow.chatModel` |
| `@n8n/n8n-nodes-langchain.lmOllama` | `kilasflow.chatModel` |

### Memory and parser types

| n8n node type | KilasFlow node type |
| --- | --- |
| `@n8n/n8n-nodes-langchain.memoryBufferWindow` | `kilasflow.memoryBuffer` |
| `@n8n/n8n-nodes-langchain.memoryPostgresChat` | `kilasflow.memoryPostgresChat` |
| `@n8n/n8n-nodes-langchain.memoryRedisChat` | `kilasflow.memoryRedisChat` |
| `@n8n/n8n-nodes-langchain.memoryManager` | `kilasflow.memoryManager` |
| `@n8n/n8n-nodes-langchain.outputParserStructured` | `kilasflow.outputParser` |
| `@n8n/n8n-nodes-langchain.outputParserItemList` (import only) | `kilasflow.outputParser` |
| `@n8n/n8n-nodes-langchain.outputParserAutofixing` (import only) | The `kilasflow.outputParser` it wraps |

### Vector store types

| n8n node type | KilasFlow node type |
| --- | --- |
| `@n8n/n8n-nodes-langchain.vectorStoreInMemory` | `kilasflow.vectorStore` |
| `@n8n/n8n-nodes-langchain.vectorStorePGVector` | `kilasflow.vectorStorePGVector` |
| `@n8n/n8n-nodes-langchain.vectorStorePinecone` (1 to 1.3) | `kilasflow.vectorStorePinecone` |
| `@n8n/n8n-nodes-langchain.vectorStoreQdrant` | `kilasflow.vectorStoreQdrant` |
| `@n8n/n8n-nodes-langchain.vectorStoreSupabase` (1 to 1.3) | `kilasflow.vectorStoreSupabase` |
| `@n8n/n8n-nodes-langchain.toolVectorStore` | `kilasflow.vectorStoreTool` |
| `@n8n/n8n-nodes-langchain.retrieverVectorStore` (1) | `kilasflow.retrieverVectorStore` |
| `@n8n/n8n-nodes-langchain.rerankerCohere` | `kilasflow.rerankerCohere` |
| `@n8n/n8n-nodes-langchain.documentDefaultDataLoader` | `kilasflow.documentLoader` |
| `@n8n/n8n-nodes-langchain.textSplitterRecursiveCharacterTextSplitter` | `kilasflow.textSplitter` |
| `@n8n/n8n-nodes-langchain.textSplitterCharacterTextSplitter` | `kilasflow.characterTextSplitter` |
| `@n8n/n8n-nodes-langchain.textSplitterTokenSplitter` | `kilasflow.tokenTextSplitter` |
| `@n8n/n8n-nodes-langchain.embeddingsOpenAi` | `kilasflow.embeddings` |
| `@n8n/n8n-nodes-langchain.embeddingsOllama` (import only) | `kilasflow.embeddings` |
| `@n8n/n8n-nodes-langchain.embeddingsGoogleGemini` (import only) | `kilasflow.embeddings` |
| `@n8n/n8n-nodes-langchain.embeddingsAzureOpenAi` | `kilasflow.embeddingsAzureOpenAi` |
| `@n8n/n8n-nodes-langchain.embeddingsCohere` | `kilasflow.embeddingsCohere` |
| `@n8n/n8n-nodes-langchain.embeddingsMistralCloud` | `kilasflow.embeddingsMistralCloud` |
| `@n8n/n8n-nodes-langchain.embeddingsHuggingFaceInference` | `kilasflow.embeddingsHuggingFaceInference` |
| `@n8n/n8n-nodes-langchain.embeddingsAwsBedrock` | `kilasflow.embeddingsAwsBedrock` |
| `@n8n/n8n-nodes-langchain.embeddingsGoogleVertex` | `kilasflow.embeddingsGoogleVertex` |

### Tool types

| n8n node type | KilasFlow node type |
| --- | --- |
| `@n8n/n8n-nodes-langchain.toolHttpRequest` | `kilasflow.httpTool` |
| `n8n-nodes-base.httpRequestTool` | `kilasflow.httpTool` |
| `@n8n/n8n-nodes-langchain.toolWorkflow` | `kilasflow.workflowTool` |
| `@n8n/n8n-nodes-langchain.toolCode` | `kilasflow.codeTool` |
| `@n8n/n8n-nodes-langchain.toolCalculator` | `kilasflow.calculatorTool` |
| `@n8n/n8n-nodes-langchain.toolThink` | `kilasflow.thinkTool` |
| `@n8n/n8n-nodes-langchain.toolWikipedia` | `kilasflow.wikipediaTool` |
| `@n8n/n8n-nodes-langchain.toolSerpApi` | `kilasflow.serpApiTool` |
| `@n8n/n8n-nodes-langchain.mcpClientTool` | `kilasflow.mcpClientTool` |
| `n8n-nodes-mcp.mcpClientTool` (community package, import only) | `kilasflow.mcpClientTool` |
| `n8n-nodes-base.gmailTool` | `kilasflow.gmailTool` |
| `n8n-nodes-base.googleSheetsTool` | `kilasflow.googleSheetsTool` |
| `n8n-nodes-base.googleCalendarTool` | `kilasflow.googleCalendarTool` |
| `n8n-nodes-base.googleDocsTool` | `kilasflow.googleDocsTool` |
| `n8n-nodes-base.googleTasksTool` | `kilasflow.googleTasksTool` |
| `n8n-nodes-base.postgresTool` | `kilasflow.postgresTool` |
| `n8n-nodes-base.supabaseTool` | `kilasflow.supabaseTool` |
| `n8n-nodes-base.dataTableTool` | `kilasflow.datastoreTool` |
| `n8n-nodes-base.airtableTool` | `kilasflow.airtableTool` |
| `n8n-nodes-base.slackTool` | `kilasflow.slackTool` |
| `n8n-nodes-base.telegramTool` | `pack.telegramTool` |
| `n8n-nodes-base.dateTimeTool` | `kilasflow.dateTimeTool` |
| `n8n-nodes-base.rssFeedReadTool` | `kilasflow.rssFeedReadTool` |

### AI Agent

- The Conversational and OpenAI Functions agents of older n8n versions become the AI
  Agent. Their answers can read differently.
- The SQL, ReAct, and Plan and Execute agents become placeholders.
- Items run one after another, without n8n's batches.
- In an HTTP Request or Workflow tool, `{{ $json… }}` is the item the agent answers, as in
  n8n. The setting **$json in this tool is** says so. In a tool you add here, it is what
  the model filled in.
- In every tool, `$itemIndex` is the place of the item the agent answers, and
  `$('Name').item` is the item it came from. `$input` holds that one item alone, where n8n
  gives all of them.

### Human review

n8n's nodes that ask a person before a tool runs become **Human Review**
(`kilasflow.humanReview`), with the tools still behind them.

| n8n node type | Where it asks here |
| --- | --- |
| `n8n-nodes-base.telegramHitlTool`, `n8n-nodes-base.gmailHitlTool`, `@n8n/n8n-nodes-langchain.chatHitlTool` | In the same place |
| `n8n-nodes-base.slackHitlTool`, `n8n-nodes-base.discordHitlTool`, `n8n-nodes-base.microsoftTeamsHitlTool`, `n8n-nodes-base.microsoftOutlookHitlTool`, `n8n-nodes-base.googleChatHitlTool`, `n8n-nodes-base.whatsAppHitlTool`, `n8n-nodes-base.emailSendHitlTool` | On the run's review page, and nobody is notified |

- To send the question yourself, set **Ask** to *Through another workflow*.
- A question stays open for 7 days at most.
- If only named Telegram users could approve, the node is `blocking` until you enter a
  chat again. Whoever opens the link can answer, so choose a chat with only the
  approvers in it.
- Not in the report: there is always a Reject button, also where n8n offered only
  Approve.

### Chat memory

- **Simple Memory** (not in the report) starts empty. Conversations are then kept in
  KilasFlow's database, so they survive a restart. Above 100,000 messages in a workspace
  ([`ai.max_memory_messages_per_tenant`](/operate/configuration-reference/#aimax_memory_messages_per_tenant))
  the oldest conversations are forgotten.
- **Postgres and Redis Chat Memory** continue the conversations that n8n started, if you
  attach the same database and keep the table name.
- In Redis the session ID itself is the key. If anything else or another tenant uses
  that Redis, give each tenant a database of its own and put a prefix in **Session
  key**, such as `acme:chat:{{ $json.sessionId }}`.

### Chat models

- **Gemini, Mistral, Groq, DeepSeek and Grok** become the OpenAI-compatible Chat Model.
  Attach an `httpBearerAuth` credential with the provider's API key.
- **Ollama** needs no credential. The node points at `http://localhost:11434/v1`. Change
  it to your Ollama, and have the operator [allow the
  address](#servers-on-a-private-network).
- **OpenAI**'s own tools, such as web search, are dropped. Give the agent a tool for it.
- **Azure OpenAI** signs in with an API key only. Microsoft Entra ID is `blocking`.
- **Hugging Face** needs a chat model, an instruct one. n8n's default,
  `mistralai/Mistral-Nemo-Base-2407`, is not. For an endpoint of your own, add its host
  to the credential's allowed domains.

### OpenAI

- These import: messaging a model, reading and drawing images, and transcribing,
  translating and speaking audio.
- From version 2, a message goes out as a chat completion. The steps after it still read
  the answer under `output[0].content[0].text`. A message with a picture or a file in it, one
  of OpenAI's own tools, a stored prompt or a conversation that OpenAI keeps becomes a
  placeholder.
- The Assistant and Thread resources are `blocking`, because OpenAI shut that API down.
  Rebuild the step as an AI Agent.

Not in the report:

- When a tool fails, the model is told and goes on. In n8n the node fails.
- A run makes at most 100 model calls, also with **Max tool calls iterations** at 0.
  When it stops at its limit, `maxToolsIterationsReached` is set and `output` can be
  missing.

### Google Gemini

Messaging a model imports, and the steps after it still read the answer under
`content.parts[0].text`. Images, audio, video, documents and files become placeholders, and
so does a message with a built-in tool such as Google Search. Attach a `googleGeminiApi`
credential.

### Embeddings

- **Azure OpenAI** needs an API key, and **AWS Bedrock** an access key. Microsoft Entra
  ID and Assume Role are `blocking`.
- **Hugging Face** runs on Hugging Face's own inference or an endpoint of yours. A
  third-party provider is `blocking`.
- **Google Vertex** needs a service account and a project. Set the region too, because
  n8n keeps it in the credential.
- **Google Gemini** and **Ollama** use the Embeddings node, as their [chat
  models](#chat-models) do. For Gemini, attach a `googleGeminiApi` credential.

Not in the report:

- Cohere on Bedrock (512 tokens in v3) and Vertex (2,048 in `text-embedding-005`) cut a
  longer text without an error. Split documents first.
- Cohere embeds a search as `search_query` and stored text as `search_document`. n8n
  makes no difference between them.

### Vector stores

- Documents are not part of a workflow. The Simple Vector Store starts empty, so run the
  workflow that fills it. The others go on with the store you connect.
- The update mode becomes a placeholder in every store.
- **Simple Vector Store** (not in the report): documents are kept in the database. Every
  workflow in the workspace that names the same collection shares them.
- **PGVector**: n8n's separate collection table is not used. The node reads and writes
  the whole table, so give it one that holds only that collection.
- **Pinecone** returns at most 100 matches. Not in the report: a sparse index is
  refused, and one record's text and metadata may take 40 KB.
- **Supabase**: the table and its match function must exist, as n8n's setup guide makes
  them.

[Vector search](/guides/vector-search/) shows what a search gives.

### Default Data Loader

It reads the files that items carry, or their text. A file is stored as one text, which
the splitter cuts. n8n starts a new document at each page of a PDF, each row of a CSV and
each value of a JSON file. An EPUB file can't be read.

### Question and Answer Chain

It works with the Vector Store Retriever. n8n's other retrievers (Contextual
Compression, MultiQuery, Workflow) become placeholders.

Not in the report, about a System Prompt Template:

- `{{` and `}}` are sent as they are. n8n turns them into single braces.
- `{context}` is filled only where it stands in the template itself, not in text that an
  expression returns.

### Token Splitter

Tokens are estimated, so chunks break in other places than in n8n. Not in the report:
text in a script without spaces between words gives larger chunks.

### Summarization Chain

A prompt without `{text}`, or a Refine Prompt without `{existing_answer}`, is
`blocking`. These are not in the report:

- An EPUB file fails the node, and so does an item without text.
- An item that splits into more than 100 chunks fails. Raise **Max chunks**, up to
  1,000.
- With JSON input, the fields are read in the order of their names, not in the item's
  order.
- Default prompts are worded differently, so summaries read differently. Write your own
  to keep them the same.

### Sentiment Analysis

- The categories must be fixed text, all different, and at most 16.
- Not in the report: a blank System Prompt Template sends KilasFlow's default prompt.
  n8n sends an empty one.

### Information Extractor

A JSON example and a JSON schema cross as they are, with lists, objects and expressions in
them. These differ:

- **Required** of an attribute carries across. One imported from n8n is optional unless it was
  switched on there. One added here is required until you switch it off. An optional attribute
  is `null` in the output, or left out, when the text does not state it.
- Before version 1.2 the model could leave any field of an example out. Such an example
  becomes a JSON schema in which nothing is required.
- A schema with `$ref` in it is `blocking`. Write the shared part out where it is used.
- n8n's own built-in example or schema is not in the file, so it is `blocking`. Write
  yours.

### Text Classifier

With **Allow Multiple Classes To Be True** on, it becomes a placeholder. An item leaves
on one output here.

**Discard Item** and **Output on Extra 'Other' Branch** work as in n8n. KilasFlow also
has **Pick the closest category**. n8n has no such option, so on export that node
discards the item instead, and the report says so.

### App nodes as tools

You decide what kind of call a tool makes. The model only fills in values, through
`$fromAI` inside an expression.

- `$fromAI` or an expression in the resource, the operation, a column name or another
  choice of yours is `blocking`.
- The PostgreSQL tool never runs SQL that the model wrote. Put `$1` in the query and the
  value in **Query parameters**. Version 1 of the node is `blocking` as a tool.
- PostgreSQL, Google Sheets, Airtable and Supabase tools can't map columns
  automatically. Map each one.
- The Google Sheets tool can't clear a sheet, or create and delete sheets.
- Send and Wait can't be a tool. Use [Human
  Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs).
- An HTTP Request tool gives the model the whole answer. **Optimize Response** stays
  behind, and the report says so.
- Other apps have no tool here, Google Drive and GitHub among them. Put the node in a
  sub-workflow and give the agent a Workflow Tool.

Not in the report:

- `$input` holds only the item the agent is answering. In n8n it holds all of the
  agent's input.
- A field you leave empty, such as the recipient of a Gmail tool, is not filled from the
  agent's input.
- A Google Calendar tool that changes one occurrence refuses the ID of the whole series.
- The model's value can't name a key in the JSON of an HTTP Request tool. Outside
  quotes, only a number, `true` or `false` is accepted.
- A Slack tool that sends to a channel refuses a member, and the other way round. A search
  that you limited to channels refuses a query with `in:`.
- In a Supabase tool's filter string, `$1` must be a whole value or stand inside double
  quotes. An update or delete refuses a pattern of wildcards only.

### Community MCP client

- A server that n8n starts with a command (stdio), or reaches over SSE, is `blocking`.
  KilasFlow never starts a process for this node. Run the server over streamable HTTP
  and set **Server URL**.
- A streamable HTTP server needs its **Server URL** too, because n8n keeps it in the
  credential.
- Tool parameters with fixed values, and MCP prompts and resources, are `blocking`.

## Code

| n8n node type | KilasFlow node type |
| --- | --- |
| `n8n-nodes-base.code` (JavaScript) | `kilasflow.jsCode` |
| `n8n-nodes-base.code` (Python) | `kilasflow.pyCode` where [Python is on](/guides/code-python/), or else `kilasflow.foreignCode`, which does not run |
| `n8n-nodes-base.function` (legacy) | `kilasflow.foreignCode`, which does not run |
| `n8n-nodes-base.functionItem` (legacy) | `kilasflow.foreignCode`, which does not run |

[The Code node](/guides/n8n-migration/#the-code-node) says what to do with each.
