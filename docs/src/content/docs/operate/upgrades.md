---
title: Backups and upgrades
description: Back up, hear of new versions, upgrade and go back, on SQLite and on PostgreSQL.
sidebar:
  order: 5
---

## Upgrading

1. Read what changed. [0.1.0 to 0.2.0](#upgrading-from-010-to-020) is below.
2. [Back up](#back-up).
3. Stop every KilasFlow process. Two versions must not share one database.
4. Start the new version. [Installation](/start/install/#upgrading) has the commands. The
   server changes the database itself before it accepts requests.
5. Check `/api/v1/ready`. It answers `200` when the server can take traffic.

If the new version does not start, read its log. A change to the database that fails is undone
and stops the server, so it never runs on a half-changed database. If the log names a data
table with a newer version than this build knows, start the newer build, or restore the backup.

An upgrade does not move data between SQLite and PostgreSQL. The new database starts empty.

### Going back

An older version cannot use a database that a newer one has changed, nor continue a run with
much data that paused under the newer one. So go back with a copy from before: stop the server,
[restore the backup](#restore) with the new version, and then start the old one.

On SQLite the server also makes that copy itself, before it changes the database. It is beside the
database, as `kilasflow.db.before-upgrade-38` with the number of the old schema, and the next
upgrade replaces it. Restore it like a backup:

```sh
docker compose stop
docker compose run --rm kilasflow -restore /app/data/kilasflow.db.before-upgrade-38 -replace
```

No copy is made when the disk has too little room, and the log says so. To save the room, set
`KILASFLOW_DATABASE_COPY_BEFORE_UPGRADE=false`.

## Knowing about a new version

The server looks for a newer version only when you ask. In the dashboard, open **Settings** and
press **Check for updates**, or run `kilasflow updates check`. It names the newest release, and
says whether the version you run has a published security fault and which version fixes it. It
installs nothing.

To have it look once a day, set `KILASFLOW_UPDATES_CHECK=true`. What it finds is in the log and on
the overview page, for the people of the server's own workspace and not for your customers.

It asks `api.github.com`, which sees the server's address and nothing else about it, not even the
version. With [`outbound.allowed_hosts`](/operate/configuration-reference/#outboundallowed_hosts)
set, add that host. A build of `main` is no release, so nothing can be said about its faults.

You can also watch the repository on GitHub: choose **Custom**, then **Releases** and **Security
alerts**.

## Back up

One command writes everything into one file, on SQLite and on PostgreSQL. The server can go on
running:

```sh
(umask 077 && docker compose run --rm -T kilasflow -backup - > kilasflow.tar.gz)
```

`umask 077` keeps the file from other users of the machine.

Without Docker, run `kilasflow -backup kilasflow.tar.gz` with the server's own settings. It asks
for the encryption key too, since a backup notes which key its credentials need. Given a folder, it makes a new file there with the date in its name. On Kubernetes, use `kubectl exec` and
`/app/kilasflow -backup -`.

- **In the file:** the database, the files of runs and data tables, the SQLite files of workflows,
  and the folders of the file, command and coding agent nodes.
- **Not in it:** the [encryption key](#keep-the-keys-with-the-backup), your `.env` and
  `config.yaml`, node packs, and the sign-ins of coding agents.

It holds the data of everybody on the server. So no API key gets it, only whoever may run commands
there. For a copy each night, put the command in `cron` and send the file to another machine.

On PostgreSQL, whoever changes the columns of a [data table](/guides/data-tables/) or deletes it
waits until the backup is done.

Check a backup now and then. This reads all of it, and says whether the key you have opens it:

```sh
docker compose run --rm -T kilasflow -check-backup - < kilasflow.tar.gz
```

0.1.0 has no such command. Set the new version in `KILASFLOW_IMAGE` and run it then: a backup
changes nothing in the database.

If KilasFlow runs on several machines without a shared `binary.root`, copy that folder on each of
them too.

## Restore

Restore only a backup you made yourself. Stop the server, and give it the keys that it had then:

```sh
docker compose stop kilasflow
docker compose run --rm -T kilasflow -restore - -replace < kilasflow.tar.gz
docker compose start kilasflow
```

`-replace` allows it to take the place of data that is there. Leave it out on a new server: then a
restore refuses one that holds data after all.

A backup also goes onto a new machine, and into a newer version than the one that made it. The
database must be of the same kind, and PostgreSQL needs
[pgvector](/start/install/#postgresql-requirements) if it was there.

Nothing is replaced before the whole file was read and found good. What the server had before is
kept: files with `before-restore` in their name, and on PostgreSQL a schema called
`before_restore_` and the date. Delete them when you no longer need them.

If a restore is ended in the middle of the exchange, the server doesn't start and says so. Run the
restore again.

With PostgreSQL in Compose, name both files in each command: `docker compose -f compose.yaml -f
compose.postgres.yaml`.

## Keep the keys with the backup

A backup does not hold the keys from the server's environment. Store them where you keep
secrets, and not beside the backup: together they give away every credential. If the first one is
lost, add `-lost-key` to the restore. Everything but the credentials comes back. Delete each of
those, make it again, and choose it in the steps that used it.

| Key | Without the same one after a restore |
| --- | --- |
| `KILASFLOW_ENCRYPTION_KEY` | No saved credential opens |
| `KILASFLOW_AUTH_SIGNING_KEY`, if you set it | Everybody signs in again |
| `KILASFLOW_EMBED_SIGNING_KEY` | Embed tokens already handed out are refused |
| `KILASFLOW_NOTIFICATIONS_SIGNING_KEY` | Receivers refuse the notifications' signatures |

A backup made before the server had an [owner](/operate/security/#who-can-use-the-server) brings
that state back. Create the owner again right after the restore.

## Upgrading from 0.1.0 to 0.2.0

The image is `ghcr.io/kilaslab/kilasflow:v0.2.0`, and the SDK is `@kilaslab/flow-sdk` 0.2.0. You
can pull them once `v0.2.0` is on the [tags
page](https://github.com/kilaslab/kilas-flow/tags). This section also applies to a build of
`main`.

Go through [what changed](#what-changed) before you start, above all "Running the server". The
[changelog](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md) has every entry in
full.

Plan for some downtime. With a large run history the first start takes longer, because it
builds indexes on it. On a slow disk that can be minutes, and the server answers nothing
meanwhile. If you start 0.1.0 on the upgraded database, it exits with this error:
`database is at schema version 79 but this build of kilasflow knows
migrations only up to 38`.

### A server that ran without a sign-in

0.1.0 asked for a sign-in only with `auth.enabled: true`. Without that, anyone who can reach
the port can change everything. 0.2.0 leaves it that way until you create the owner account, so
that nobody is locked out. The dashboard invites you to, and the log has a link:

```sh
docker compose logs kilasflow | grep 'setup#'
```

Open it and create the account. On another computer, put your server's address in place of
`localhost`. It takes effect at once:

- The dashboard and the API ask for a sign-in or a key. **Programs that call the API without a
  key stop working.** Make them one first, under **Settings**, **API keys**.
- **API keys that exist already keep full access**, also one that a stranger made while the
  server was open. Look through **Settings**, **API keys** right away, and remove those you don't
  know. Do the same with the endpoint keys and the active workflows.
- Webhooks, API endpoints, forms, chats and embed tokens work as before.
- Everything you built is in the owner's workspace.

If something in front of KilasFlow decides who gets in, set `KILASFLOW_AUTH_ENABLED=false`. The
invitation then goes away.

If you open the server by a name over plain HTTP, set `server.public_url` to that address. The log
warns about a name it doesn't know, which can be [another site's](/operate/security/#who-can-use-the-server).

The port stays published as it was. Set `KILASFLOW_HOST_ADDRESS=127.0.0.1` in `.env` if only that
computer, or a proxy on it, has to reach KilasFlow.

### A server that asked for a sign-in

It keeps asking, with the same accounts, passwords, sessions and keys, even if `auth.enabled:
true` got lost.

- A server also asks if it has accounts but you had removed the setting, or if an API key was
  ever used on it. `KILASFLOW_AUTH_ENABLED=false` keeps it open.
- If nobody remembers the password, `kilasflow -reset-password you@example.com` sets a new one.
  If there are keys but no accounts, `kilasflow -create-owner you@example.com` makes the first.
- If you have only an operator key that never called the API, keep
  `KILASFLOW_AUTH_ENABLED=true` for the first start of 0.2.0.

### Runs during the upgrade

Queued runs, waiting runs and schedules continue in 0.2.0. Runs in progress do not all survive:

- With one process, 0.1.0 cancels them when it stops.
- With separate workers, 0.2.0 can start such a run again from its first step, or from its last
  Wait. It then sends the same messages and HTTP calls again.

To avoid both, stop what brings in work and let the runs finish. With separate workers, stop the
API processes first. Stop the workers when this shows no `running` row (add your
`database.table_prefix` if you have one):

```sql
SELECT status, count(*) FROM executions
WHERE status IN ('queued', 'running', 'cancelling') GROUP BY status;
```

### What changed

**Look at these first**, in active workflows that send, pay or delete something

- [ ] **MySQL and MariaDB steps take a date's own day for a `DATE` column.** In Asia/Jakarta, `{{ $today }}`
  was stored as yesterday. Stop any correction, such as `.plus({ days: 1 })`, and check dates that a
  workflow wrote before. Conditions pick other rows now: a clean-up with `due < {{ $now }}` that runs at
  night deletes today's rows too. Write `due < {{ $today }}` to keep them.
- [ ] **Steps after a Merge that 0.1.0 skipped now run.** It skipped a Merge after an IF or a Switch, and all
  that follows, when the branch that was not taken had two or more steps. In a Loop Over Items a Merge ran
  for the first batch only. Look for such a Merge in active workflows that send, pay or delete
  something after it.
- [ ] **Google Sheets' Delete and Clear fail when an expression comes to nothing.** With
  `{{ $json.row_number }}` in *Start* and no row found, 0.1.0 deleted row 2, and an empty range cleared
  A:F. The run showed success. Compare such a sheet with an older version of it: **File > Version history**.
- [ ] **A delete or update refuses a pattern that an expression left empty.** Without a name,
  `%{{ $json.name }}%` was `%%`, and every row with a value was deleted or changed. This covers data
  tables, PostgreSQL, MySQL and Supabase.
- [ ] **A workflow may have 100 schedule intervals.** A live one with more goes on, but once it is off it
  can't be activated again. Use one cron expression for several times.
- [ ] **A Wait counts an amount that comes as text**, such as `"3"` from a form or a CSV file. It did not
  wait, and with *Limit wait time* it went on without the call or the approval. It fails when the amount
  is no number.
- [ ] **A row limit of 0 from an expression reads nothing**, in PostgreSQL, MySQL and Get of a data table.
  It read every row, or 50. In a saved workflow the step after a Select without a row still runs once: put an IF before
  a step that sends or pays. A limit that comes to nothing fails, so write `{{ $json.limit ?? 50 }}` if yours
  may be missing.
- [ ] **New Summarize steps add up numbers that are text**, such as `12500` from a CSV file, and *Min* and
  *Max* compare them as numbers and skip empty text. Next to a number, *Min* and *Max* leave other text out. They left numbers that are text out of a *Sum*, which gave 0. Steps saved before go on with that
  while *Results as before 0.2.0* is on in their **Settings**, and the run now names the values left out.
- [ ] **Remove Duplicates and Summarize fail on an expression where a field's name belongs.** With
  `{{ $json.id }}` in *Fields to compare*, or no field, Remove Duplicates kept one row and lost the others. Write
  `id`. It also fails when no row has the field.
- [ ] **A number comparison with a missing field is false**, as in n8n. If, Filter, Switch, the Model
  Selector and a trigger's *Only run when* counted the field as 0, so `missing < 5` was true. A counter
  that is not there on the first round needs `{{ $json.count ?? 0 }}` now. A field that is `null`
  still counts as 0.
- [ ] **Settings with an expression are worked out** in Limit, Loop Over Items, Merge, Summarize,
  Aggregate, Remove Duplicates, Compare Datasets, Split Out and Sort. They were ignored: a Limit with
  `{{ $json.max }}` in *Max items* kept one item, and more can reach the next steps now. Most of these
  steps use the first item's value.
- [ ] **The MCP servers, vector stores and rerankers of an agent or a chain read their expressions for each
  item.** They read them before the workflow had any data, so `docs-{{ $json.tenant }}` in *Collection*
  searched `docs-`. The agent fails now when such an expression, or a part of it, comes to nothing. One that needs no item,
  such as `{{ $vars.mcpUrl }}`, gives what it gave.
- [ ] **The MCP calls that an agent makes for one item share a session.** Each call had a session of its own.
- [ ] **A tool's description and a Code Tool's *JSON example* read their expressions for each item.** The
  model saw the expression's text as the description, and was asked for an object with `mode` and `value`.
- [ ] **A vector store that a data loader fills reads its fields for the item that went into the loader.**
  `docs-{{ $json.tenant }}` in *Collection* loaded everything into `docs-`. Load it again. The step fails
  now when the items name different stores or embeddings, or when such a field comes to nothing.

**Running the server**

- [ ] **Sign-in.** An open server [stays open](#a-server-that-ran-without-a-sign-in) until it has
  an owner. A server with accounts [always asks](#a-server-that-asked-for-a-sign-in). A session
  signing key and `auth.cookie_insecure` are no longer needed.
- [ ] **New servers ask for an owner.** A script that starts one and calls its API without a key
  needs `KILASFLOW_AUTH_ENABLED=false`, or `KILASFLOW_AUTH_ENABLED=true` with an operator key.
- [ ] **A first account made from the environment needs an email address and a password of 8
  characters.** With less in `KILASFLOW_AUTH_BOOTSTRAP_EMAIL` and `KILASFLOW_BOOTSTRAP_PASSWORD`,
  such as the name `admin`, a new server starts without an owner and says why in its log. Servers
  that have accounts are not affected.
- [ ] **Stopping takes longer.** Runs may finish for up to `server.shutdown_timeout` (15 s).
  Outside the new `compose.yaml`, set your [grace period](/operate/deployment/#stopping-a-process)
  at least 5 seconds above that. Runs that are not done by then are cancelled, unless they sent and changed nothing,
  and several hundred can be under way now. If your services answer slowly, raise `server.shutdown_timeout`.
- [ ] **`server.public_url` must start with `http://` or `https://`.** The server refuses to start
  on `flows.example.com`.
- [ ] **A SQLite path with a `#` is refused at start.** 0.1.0 used another file than you named. The
  message says which file to move.
- [ ] **`outbound.allowed_hosts` covers every request.** If you set it, add mail servers and token
  addresses such as `oauth2.googleapis.com`.
- [ ] **More internal addresses are refused.** If a workflow needs [one of
  them](/concepts/safety-boundaries/#outbound-http), name its `host:port` in
  `outbound.allowed_private_endpoints`.
- [ ] **Simple Memory is kept in the database**, up to 100,000 messages per tenant, and the oldest
  conversations go first. `ai.memory_store: memory` brings the old way back, and
  `ai.max_memory_messages_per_tenant` changes the limit.
- [ ] **A tenant can queue 10,000 runs.** Beyond that, webhook deliveries and MCP Server Trigger
  calls get `429`. Change `execution.max_queued_per_tenant`, or set `0` for no limit.
- [ ] **A script gets less memory in a container under 2 GiB**: half the container's limit, not
  1 GiB. If a Code node now stops with a memory error, raise `code.javascript_heap_ceiling_mb`,
  or give the container more.
- [ ] **PostgreSQL, MySQL and Redis nodes keep connections open**, up to 10 for each credential in
  each process, for a minute. Lower `sql.pool_connections` if the database has few to spare, or set `0`.
- [ ] **Large runs have a limit.** Their data shares a part of the server's memory. A run that needs
  more than all of it fails at that step, and the message names
  [`execution.run_memory_mb`](/operate/configuration-reference/#executionrun_memory_mb). Look at loops
  that collect much data: [how much fits](/operate/limits/#runs-with-much-data). On a small server a run
  that went through before can fail now, above all one with a Wait: such a run could end the server.
  Raise the setting, or give the container more memory.
- [ ] **More runs can wait for other services at once.** Runs with little data that wait for an HTTP
  Request step, an AI model or an app step no longer count for the 10 that work at once, so a slow service may get
  several hundred calls at a time. To limit them, set `execution.max_concurrent`. If your configuration
  file already has it, as the example file of 0.1.0 did, remove the line to let waiting runs go beside
  the others.
- [ ] **A container below 128 MiB runs 4 workflows at once**, not 10. Set `execution.max_concurrent` for
  another number. We recommend 256 MiB for everyday work, and 512 MiB for many large runs at once on
  SQLite: see [Small pods](/operate/deployment/#small-pods).
- [ ] **From 1 GiB up, the server uses spare memory to work faster**, up to a quarter of the container.
  Under load it can take twice what it took before. `GOGC=100` turns that off.
- [ ] **Denying Code (JavaScript) denies JavaScript everywhere.** If `nodes.deny` has
  `kilasflow.jsCode`, or `nodes.allow` lacks it, the Code Tool, imported Code nodes and a Sort by code
  are refused too. They ran in 0.1.0.
- [ ] **An address and its headers have room for 64 KiB**, no longer 1 MiB. A larger request gets `431`.
  Send long data in the body.
- [ ] **Expressions have limits.** One that holds more than 128 MiB of its own, or hands back more than
  256 MiB, now fails its node, and the message says why. A server under 2 GiB allows less. Set
  [`execution.expression_memory_mb`](/operate/configuration-reference/#executionexpression_memory_mb) if a
  workflow needs more. There are also bounds on length, nesting, steps and patterns: [all
  limits](/reference/expression-grammar/#limits).

**Credentials**

- [ ] **Moving a credential needs its secrets again.** An update that changes the server a secret
  goes to, or widens `allowedDomains`, answers `422` unless it sends or clears every secret.
  Connect Google and OAuth2 credentials again after such a change.
- [ ] **Names have at most 120 characters**, or creating and renaming answers `422`. Longer names
  that exist keep working.
- [ ] **HTTP Request accepts only the predefined credential type it names.** An imported n8n step
  with digest, OAuth1 or a type that KilasFlow cannot sign with is blocked. Choose a generic
  credential.
- [ ] **Hugging Face credentials reach only `huggingface.co` and `router.huggingface.co`.** Add the
  host of an endpoint of your own to **Allowed hosts**.
- [ ] **Google Sheets' Delete document needs you to connect again.** Everything else works with the
  old sign-in. The new one also asks for the scope `drive.file`.
- [ ] **A PostgreSQL credential with *SSL mode* `verify-ca` checks the host name too.** If a step can't
  connect any more, put the name that the certificate is for in *Host*.

**Triggers**

- [ ] **Polling triggers follow their Poll times.** Daily, weekly, monthly and custom ones polled
  every minute. Choose *Every minute* to keep that. *Every X* without a unit now means hours. A
  time that cannot run is refused at the next activation.
- [ ] **A Schedule trigger set to every 2 weeks or more leaves the weeks between out.** It started
  every week. It counts from the last week it ran in. If an IF step after it skips every other week,
  take that step out.
- [ ] **A Schedule trigger set to every 2 days or more counts from its last run.** It began again on the 1st of
  each month, so it ran on the 31st and on the 1st. The same goes for hours that don't fit into a day,
  such as 5, which began again at midnight, for minutes that don't fit into an hour, such as 45, which ran at
  :00 and :45, and for months that don't fit into a year. For the old days, use
  *Custom (cron)* with `0 9 */2 * *`.
- [ ] **A trigger ignores what you send yourself.** The Gmail, Slack and WhatsApp triggers started on
  it. To get it back, put `in:sent` or `in:drafts` in the Gmail Trigger's Search. On the Slack
  Trigger, turn on *Include the app's own messages*. On the WhatsApp Trigger, choose statuses under
  *Message status updates*.
- [ ] **The Gmail Trigger's filters apply to every poll.** They only applied to the first, so expect
  fewer runs. Spam and trash start one only with the option for them on.
- [ ] **The Gmail Trigger returns the whole message.** With Simplify off, that is Gmail's own format
  and not n8n's `text`, `html` and `from.value`.
- [ ] **The Google Drive Trigger's File events ignore folders.** Choose Folder created or Folder
  updated, and publish again.
- [ ] **A webhook no longer echoes its request when the last step puts nothing out.** This is for
  *When the last node finishes*. It answers `500 {"message":"No item to return was found"}`, or
  `[]` for *All entries*. If the sender retries on a `500`, set *Response data* to *No data*.
- [ ] **A webhook's *Response headers* go with every answer**, also that of the last step or of a Respond
  to Webhook node, whose own headers win. They used to go only with an immediate answer.
- [ ] **A trigger refuses access settings it cannot read.** *Authentication*, *IP allow-list* or
  *Allowed origins* as an expression used to count as not set. Such a workflow cannot be activated
  now, and one that is active answers `500`. Choose a fixed value.
- [ ] **A Respond to Webhook node fails when its *Status code* or *Redirect to* is an expression that
  finds nothing.** It answered `200`, or sent the caller nowhere. The caller gets a `500` now.
- [ ] **Some headers of a workflow's answer are left out**, such as `Strict-Transport-Security`. [Which
  ones](/concepts/webhooks/#one-header-several-times). Set them on your proxy.
- [ ] **A webhook that answers from its run runs at once**, not through the queue. If the server crashes, a run
  whose steps only read can be [missing from the history](/concepts/execution-model/#when-a-run-is-saved). A signed delivery, or one with an ID of its own,
  is queued first as before.
- [ ] **A workflow that ends on a data table answers with its rows**, and so does a chat. End it on
  an Edit Fields node to choose the answer.

**Steps**

- [ ] **A new step that finds nothing ends its branch**: HTTP Request with an empty list as its answer,
  a search in Gmail or Google Drive, and the *Select* of PostgreSQL and MySQL. They put out one item.
  Steps in saved workflows still do, until you switch *Results as before 0.2.0* off in their
  **Settings**. Saving from an open tab, the API or the CLI keeps that too: only
  `"resultsBefore020": false` switches it off. A workflow that your backend creates anew, or that you
  import, has new steps: turn on *Always output data* (`alwaysOutputData`) where the next step has to
  run.
- [ ] **Seven more steps give n8n's results.** Steps in saved workflows go on as before, until you switch
  *Results as before 0.2.0* off in their **Settings**. Workflows that you create anew over the API, or
  import, have new steps.

  | Step | Before | Now |
  | --- | --- | --- |
  | Sort, by a text | Capital letters first: `Zoe`, `adam` | Ignores case: `adam`, `Zoe` |
  | Merge, where both items have an object of the same name | Input 2's object replaces the other | Their fields are merged, and input 2 wins where both have one |
  | Merge, by fields, an item without a match | Keeps its place among the matches | Comes after them, until you switch *Matches first* off. With *Keep non-matches* it gets a field `_source` |
  | Sort, by a field that an item lacks, or that no item has | That item comes first. Nothing happens | That item comes last. The step stops |
  | Split Out, of an object | One item, the object | One item for each of its values |
  | Split Out, of a field that is `null` | No item | One item with the `null` |
  | Split Out, of texts or numbers in `order.lines` | They land in `lines` | They land in `order.lines` |
  | Summarize, the sum of `order.total` | `sum_total` | `sum_order_total`, and a space in a name is `_` too |
  | Summarize, *Count*, *Min* and *Max* of an empty text | It is a value | It is none |
  | HTML, *Extract*, where a selector matches several elements and *Return array* is off | The text of all of them | The text of the first |
  | Edit Fields, *Selected input fields* or *All input fields except*, with `address.city` | No field has that name | The field inside `address` |
  | Edit Fields, a field named `items[0].price` | A field with that name | The `price` of the first entry in the list `items` |
  | Google Drive, *Download*, of an item that has an `id` or a `name` of its own | The file's `id`, `name`, `mimeType` and `size` replace the item's | The item keeps its own |
- [ ] **A name such as `items[0].price` or `['No. HP']` is read** where a step asks for the name of a field,
  such as Aggregate, Sort and Remove Duplicates. Nothing was found there before.
- [ ] **Rename Keys works out an expression in *New key name*.** It was refused.
- [ ] **The error output keeps the first item's fields when a step fails as a whole**, as in n8n: Code in
  *Run Once for All Items*, Execute Command, Airtable, Google Sheets and Send Event. The item held only
  `error`. Steps in saved workflows go on as before, until you switch *Results as before 0.2.0* off.
- [ ] **A switch or a number written as text counts**, such as `"returnAll": "true"` or
  `"limit": "2"`, as an agent or the API can write one, and so does an expression that comes to such
  a text. Most steps ignored it without a word. New steps read it, and `workflow validate` warns of a
  text that is neither. Steps in saved workflows go on as before, until you switch
  *Results as before 0.2.0* off.
- [ ] **A Merge that is switched off passes its first input on.** It used to end its branch. Remove it
  if nothing after it should run.
- [ ] **Merge's *Enrich Input 2* keeps every item of input 2**, and adds the fields of the items that
  match. It kept the items of input 1.
- [ ] **Split Out splits every field you name**, not only the first. With several, an object stays under
  the name of its field.
- [ ] **Execute Once takes the first item of each input**, on a step with several, such as Merge. It took
  all of them.
- [ ] **Columns with a dot in their name are found**, such as `No. HP`. If you worked around that in Sort,
  Summarize, Aggregate and the like, read the whole name now, such as `sum_Qty.` where it was `sum_`.
- [ ] **Other settings take a number written as text too**: limits, timeouts, model settings and how much a
  memory keeps. `"5"` was read as 0 or left out. `"3,5"` and `"1.500"` are not taken, because they can
  mean two things.
- [ ] **Increment in a data table fails when its amount comes to nothing.** It added 1.
- [ ] **A sub-workflow ends at its own *Execution timeout*** when its caller waits for it, and the caller's
  step fails. The setting was ignored.
- [ ] **A trigger now fills the Vector Store that its data loader feeds.** Such a run calls the
  embeddings API, writes to the collection, and clears it first with **Clear store** on. Look
  at these workflows before you upgrade.
- [ ] **A Wait resumed by a call passes on the call as one item**: `{headers, params, query, body}`.
  Read `$json.body` after it.
- [ ] **A Wait that continues on an error pauses once for all items.** To wait for each, put it in a
  Loop Over Items with a batch size of 1.
- [ ] **HTTP Request fails when an answer is over `outbound.max_response_bytes`** (8 MiB). It used to
  pass on the start of it. Raise the setting if you expect more.
- [ ] **HTTP Request sends its Raw body, even an empty one, when Body type is Raw text.** It used to
  send the Body fields. Set Body type to JSON or a form to send those.
- [ ] **HTTP Request fails an item whose *Method* or *Query parameters (JSON)* is an expression that
  finds nothing.** It sent a `GET`, or the request without its query, such as a `DELETE` of everything.
- [ ] **A data table write fails if no field matches a column.** It used to write an empty row.
  Rename the fields, or map the columns yourself. Continue on fail goes on with the other items.
- [ ] **A write whose condition came to nothing fails**: an update or delete in a Data table or Supabase
  step, and a delete in PostgreSQL or MySQL, with `{{ $json.email }}` of an item that has none. It
  changed every row without a value, or with *not equal* every other row.
- [ ] **PostgreSQL and MySQL: Insert or update, and Update, fail without a value in the matching column.**
  They added a row on every run, or wrote over the one row with an empty text. A column that the
  database fills, such as a serial `id`, still gets a new row.
- [ ] **Insert or update by a serial `id` updates the row in new steps**, which added one on every run. In
  MySQL it also fails when no unique index covers the matching columns. Steps in saved workflows go on
  as before and name it on the run, until *Results as before 0.2.0* is off.
- [ ] **PostgreSQL and MySQL: Transaction saves all items or none, also when On error is set to continue.**
  The items around a failed one were saved. Choose *Single query* to keep that.
- [ ] **PostgreSQL and MySQL: Execute query says how many rows it changed**, in new steps. `rowsAffected`
  was 0 for every write without `RETURNING`. Steps in saved workflows still say 0 until *Results as
  before 0.2.0* is off.
- [ ] **With *Continue (regular output)*, a Switch sends an item it could not check to its fallback**, or
  leaves it out without one. It went to the first rule's output with only an `error`.
- [ ] **Google Sheets: Append or Update adds one row for two items with the same new key.** It added two.
  Use *Append* to get a row for each item.
- [ ] **Google Sheets: Get rows finds nothing when the value of a filter is a field that the item lacks.**
  It gave every row whose cell is empty. To look for empty cells, leave *Value* empty.
- [ ] **A Merge gets the items of every branch.** When two branches led into one step and that step into
  a Merge, a Compare Datasets or a store with two loaders, only the last branch's items arrived. What
  follows such a Merge, such as a mail or a payment, now runs for all of them.
- [ ] **Data table mapping ignores case, spaces, `_` and `-` in names.** `Full name` now fills
  `full_name`, and is refused if the value does not fit. To prevent that, set Mapping column mode to manual or remove the field.
- [ ] **Gmail uses Search and Filters together.** It ignored the filters beside a Search. Clear those
  you don't want.
- [ ] **Gmail, Slack and Outlook read a date without an offset in the workflow's time zone**, no longer
  in UTC. Add an offset or `Z` where you mean UTC.
- [ ] **WAHA's Get Messages filters work.** Those for "from me" and for the time were ignored, so every
  message came back.
- [ ] **Google Drive's Share and Delete permanently read Folder ID for a folder.** A step that has the
  folder in File ID stops. Move the ID.
- [ ] **An HTML step that reads markup writes `<br>`** and `<img …>`, where it wrote `<br/>` and
  `<img …/>`.
- [ ] **A new script takes fewer texts for a date.** In a Code (JavaScript) step, a Code Tool and a Sort
  by code, `new Date("0812-3456-7890")` was a day in the year 7890. It is an *Invalid Date* now, as in
  Node.js. Steps in saved workflows read dates as before, until you switch *Results as before 0.2.0* off.
- [ ] **Some regular expressions in Code steps give other results**, the ones Node.js gives:
  `'foo'.replace(/o*/g, 'x')` gave `xfx` in place of `xfxx`.
- [ ] **Google Drive uploads have the type of their file**, no longer always
  `application/octet-stream`.
- [ ] **A date in UTC ends in `Z`** as text, `2026-09-19T08:36:41.792Z`, where it ended in `+00:00`. Look at
  expressions that cut such a text at a fixed place or compare it with one you wrote. This is for workflows in UTC
  and dates with `.toUTC()`. If Remove Duplicates remembers earlier runs by a text that has such a date in it, or an
  object as JSON text, it lets those items through once more.
- [ ] **`unique()` and `removeDuplicates()` on a list leave out equal objects.** Two objects with the same fields
  were two entries.
- [ ] **`extractDomain()` of an address gives the domain**: `x.id` of `budi.santoso@x.id`, where it gave
  `budi.santoso`.
- [ ] **The text of Google's errors changed.** Look at workflows that continue on error and compare
  `$json.error` with `google api status 404` or the like. It is a sentence now, with the status in brackets:
  `Google Drive refused "download" on a file (404): …`.
- [ ] **A limit from an expression that gives 0 or no number stops the step** in Gmail, Slack, Google Drive and
  Google Calendar. It was left out, and the step read the usual number.
- [ ] **`JSON.stringify()` and an object in a text keep `&`, `<` and `>`** as they are. They came out as
  `\u0026`, `\u003c` and `\u003e`. Take out a replacement that put them right.
- [ ] **`return null` in a Code node gives no items.** It was an error.
- [ ] **Date & Time formats follow Luxon.** Look at **Format** in your Date & Time steps. For a step in
  Asia/Jakarta:

  | Token | 0.1.0 | 0.2.0 |
  | --- | --- | --- |
  | `Z` | `+0700` | `+7`. Write `ZZZ` to keep `+0700` |
  | `ZZZ` | `WIB` | `+0700` |
  | `ZZZZ` | `Asia/Jakarta` | `GMT+7`. Write `z` to keep the zone |
  | `X`, `x`, `z` | the letter | Unix seconds, Unix milliseconds, `Asia/Jakarta` |
  | `D`, `t`, `T`, `f`, `F`, repeated up to `DDDD` and three of the others | the letters | a whole date, a time, or both |
  | `L`, repeated up to `LLLLL`, and `MMMMM`, `ccccc`, `EEEEE` | the letters | the month, and the first letter of a month or weekday |
  | `G`, `GG`, `GGGGG`, `u`, `uu`, `uuu`, `kk`, `kkkk`, `qq`, `yyyyyy` | the letters | the era, the fraction of the second, the ISO week's year, the quarter, the year |

  Put a word in single quotes: `dd MMMM 'at' HH:mm`. The `T` between a day and an hour
  still needs none, as in `yyyy-MM-ddTHH:mm` and `yyyy-MM-ddThh:mm`. Any other `T` does.
- [ ] **A Date & Time step counts in its Timezone.** Extracting a part, adding, subtracting and
  comparing used the offset written in the date. In Asia/Jakarta, the day of
  `2026-03-01T20:00:00Z` is now 2 and was 1. Remove a correction you made for it.
- [ ] **A Date & Time step in UTC, its default, treats a date from an expression as it treats text.** It
  extracts, adds and compares in the date's own offset: at 00:30 on March 1 in Jakarta, the day of
  `{{ $now }}` is 1, not 28. Format and Round stay in UTC, so `{{ $today }}` can read as the day
  before. Set the step's Timezone to the workflow's.
- [ ] **Date & Time adds fractions and compares by the calendar.** 1.5 hours is an hour and a half, no
  longer one hour. January 31 to February 28 is 1 month, no longer 0.
- [ ] **New Date & Time steps give the time between two dates with its fraction**, as n8n does: 43.4375 days, no
  longer 43. Two units share it, as in 1 day and 3 hours, where each had it whole (1 day, 27 hours).
  Steps saved before go on with whole units while *Results as before 0.2.0* is on. An agent's Date & Time
  Tool has no such setting and gives the fraction.
- [ ] **New Date & Time steps write a date with its milliseconds**, `2026-02-01T00:30:00.000+07:00`, as an
  expression and n8n do. They left them out. Look at a step after it that cuts the text or compares it, or
  switch *Write milliseconds* off. Steps saved before go on without them.
- [ ] **A month after the 31st is the last day of a shorter month**, in a Date & Time step and in
  `.plus({ months: 1 })`. January 31 and a month was March 3 and is February 28. A year after
  February 29 is February 28.
- [ ] **A Send Email step imported from *Send and wait for response* is refused at activation.** It
  used to send without waiting. Import it again, and set `server.public_url`.
- [ ] **AI chains evaluate expressions in their System prompt template.** This affects Question and
  Answer Chain, Information Extractor, Text Classifier, Sentiment Analysis and Summarization Chain.
  In the first, `{context}` is replaced by the reference text, and the question is sent by itself.
  Read your templates again.
- [ ] **Look at session keys with a text in front**, such as `wa-{{ $json.phone }}` or
  `{{ 'wa-' + $json.phone }}`. Everyone without a phone shares one conversation there. New memory steps fail instead, and so do steps saved before once you
  switch off *Results as before 0.2.0* in their **Settings**. The same goes for keys in a Redis step,
  such as `cart:{{ $json.customer }}`, and for a file name such as `{{ $json.name }}.pdf` in
  Read/Write Files from Disk.
- [ ] **New Date & Time and Data table steps refuse an unclear *Amount***: in Date & Time one whose expression
  comes to nothing, which left the date as it was, and in an Increment the text `1.500`, which added 1.5.
  Steps saved before go on as they did, while *Results as before 0.2.0* is on.
- [ ] **`$itemIndex` in an agent's tool counts.** In an HTTP Request tool, a Code Tool, a Data table tool and
  an app step used as a tool it was 0 for every item, so `{{ $('Orders').all()[$itemIndex].json.id }}` read the
  first order each time. `$input` in a tool still holds one item: read it with `$input.item`. In a Code Tool
  `$('Orders').itemMatching(0)` is the order of the agent's first item now, and no longer that of the item it
  is answering. Write `$('Orders').item` for that one.
- [ ] **A Text Classifier with a Fallback category fails when its model can't be reached.** It sent every
  item to the fallback.
- [ ] **Vector stores and chat models work out the expressions in their fields.** With one in *Collection*,
  *Index* or *Table*, 0.1.0 loaded your documents into a collection named after the expression's text.
  Load them again. If the items of a run name different collections, put a Loop Over Items with a batch size of 1 before
  the store. An item that lacks a value in such a field or in *Metadata filter* fails. Pinecone keeps dates in metadata without quotation marks now: write old records again
  if you filter by date.
- [ ] **Documents and summaries are cut into other chunks**, which keep to their size. Stored documents
  stay as they are.
- [ ] **A streamed AI answer that stops without `[DONE]` or a `finish_reason` fails the step.** Check
  a model gateway of your own.
- [ ] **Embeddings Cohere needs a v3 model.** An n8n step with a v2 model, such as
  `embed-english-v2.0`, imports blocked. Choose a v3 model and embed your documents again.
- [ ] **A file that comes without a type gets [a real one](/guides/files/).** Files from Telegram,
  for example, were `application/octet-stream`. Look at conditions on `mimeType` or `mediaType`.
  An AI Agent or Basic LLM Chain now also sends such a photo to its model.
- [ ] **Extract From File keeps empty XLSX cells in their column.** They used to shift the row to the
  left, so remove any correction for that. A column without a header is called `__EMPTY`,
  `__EMPTY_1` and so on. The spaces around a cell's text stay.
- [ ] **New If, Filter, Switch and Model Selector steps read Unix seconds in a date condition**, such as Stripe's `1767225600`.
  A number was always milliseconds, and that one a day in January 1970. Steps saved before go on with that
  while *Results as before 0.2.0* is on in their **Settings**. A trigger's *Only run when* goes by *Expressions as
  before 0.2.0* in the workflow's settings.
- [ ] **In a new If, Filter, Switch or Model Selector step an empty field is no number.** For a blank
  cell or form field, *is empty* is now true in a number condition, and *is equal to 0* is false. It
  counted as 0. Steps saved before go on with that, by the same settings as above.
- [ ] **A new Crypto step's Hmac needs a secret.** An empty one fails the step. Steps saved before go on
  while *Results as before 0.2.0* is on in their **Settings**.
- [ ] **A new Extract From File step gives a date in an XLSX workbook as text**: `2026-02-01`, or
  `2026-02-01T13:45:00` with a time. It was the serial number, `46054`. Steps saved before go on with that while
  *Results as before 0.2.0* is on in their **Settings**. *RAW data* gives the number in both. Of two columns
  called `phone`, a new step calls the second `phone_1`. A saved one gives only the second, as `phone`.
- [ ] **Extract From File and HTML read the file you name.** If an item has several files and none in
  that field, the step fails and lists them. It read one of the others.
- [ ] **A new HTTP Request step keeps the item's fields and files when it downloads a file, and leaves out a
  body field whose expression finds nothing.** It put out the file alone, and it sent `null`, which some
  services take as "empty this field". A field that is `null` is still sent: `{{ $json.phone ?? null }}` always
  sends one. Steps in saved workflows go on as before, until you switch *Results as before 0.2.0* off.
- [ ] **A new Code (JavaScript) step gets the files of earlier steps**, as in `$('Download').first().binary`,
  and passes them on when it returns such an item. They were missing. Steps in saved workflows that read
  an earlier step go on without them, until you switch *Results as before 0.2.0* off in their **Settings**.
- [ ] **A new PostgreSQL or MySQL step gives JSON and array columns as objects and lists**, so that
  `{{ $json.meta.name }}` works. They were text. Steps in saved workflows still give text, until you switch
  *Results as before 0.2.0* off in their **Settings**. In a new step, take out a `JSON.parse` around such a
  column. A JSON column that holds only a text, such as `"new"`, gives `new`: write it back with
  `{{ JSON.stringify($json.status) }}`.
- [ ] **PostgreSQL and MySQL steps write columns that were added to the table later.** They left them out
  without saying so.
- [ ] **New PostgreSQL steps store `{{ new Date() }}` in a `DATE` column as the workflow's day.** It was the day
  in UTC. New MySQL steps write a column with a default, such as `CURRENT_TIMESTAMP`, where an old list
  of columns has it as read-only. Steps saved before go on as they did. An agent's PostgreSQL Tool
  has no such setting: it stores that day, and gives JSON and array columns as objects and lists, in saved workflows
  too.
- [ ] **PostgreSQL stores a date in a text column as ISO 8601**: `2026-02-01T00:30:00.000+07:00`. It was
  `2026-02-01 00:30:00 +0700 WIB`, so a query for such a text finds only new rows. A `time with time
  zone` column needs the time alone: `{{ $now.toFormat('HH:mm:ssZZ') }}`.
- [ ] **A Code step compares and reads addresses as Node.js does.** `0 < 50 < 10` is true. `URL` keeps
  its base path, port, query and `+`: remove code that made up for one of these.

**Expressions and checks**

- [ ] **A null inside a text writes nothing.** `Hello {{ $json.name }}!` was "Hello null!" and is "Hello !".
  Saved workflows still write `null`, until you switch *Expressions as before 0.2.0* off in the workflow's
  settings (`resultsBefore020` in `settings`). A [text that is JSON](/concepts/expressions/#missing-values) keeps it, as in `{"note": {{ $json.note }}}`.
- [ ] **`$itemIndex` and `$input` are right in a step that continues after an error.** With *On error* on a
  *Continue* there, `$itemIndex` was 0 for every item and `$input.all()` held one, so
  `{{ $('Orders').all()[$itemIndex].json.id }}` read the first order each time. Saved workflows go on so,
  until you switch the same setting off.
- [ ] **Dates compare.** `{{ $now > $today }}` was always false. Read again the conditions that
  compare dates.
- [ ] **Conditions read a date without an offset in the workflow's time zone**, no longer in UTC:
  "after `2026-02-01`" begins at midnight there. A stored time without a zone, such as a `timestamp`
  column, is still UTC.
- [ ] **"is equal to" on text finds a date in another form.** `{{ $today }}` is equal to
  `2026-02-01T00:00:00.000+07:00` and to the same moment in UTC. It never was, and "is not equal to" was
  always true. Two texts are still compared letter by letter.
- [ ] **New Data table steps and tools read a date without an offset in the workflow's time zone.**
  `2026-02-01` was midnight in UTC, 07:00 in Jakarta. Steps saved before go on with that while
  *Results as before 0.2.0* is on in their **Settings**. An import in the editor reads such a date in your
  browser's time zone, and over the API in UTC, or in the zone given in `timezone`.
- [ ] **A date in a text has no quotation marks around it**, in a text condition, an Edit Fields string,
  a query parameter and a CSV cell. "doesn't start with 2026" was always true. Remove a
  `.replace(/"/g, '')` made for that.
- [ ] **Text is read as a number the way JavaScript does it.** `'0x10' == 16` is true now. Text such
  as `1_000`, `inf` and `0x1p4` is no number any more: `'1_000' * 1` was 1000.
- [ ] **Date formats follow Luxon.** Look for `Z`, `ZZ`, `S` and `DD` in `toFormat()` and `format()`:
  `ZZ` is now `+07:00`, and `ZZZ` is `+0700`. Put words in single quotes, because more letters are
  [tokens](/reference/expression-grammar/#format-tokens) now. The changelog has [every expression that
  answers differently](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#dates-in-expressions).
- [ ] **Dates from `DateTime.fromISO()`, `fromFormat()`, `fromMillis()` and `fromSeconds()` are in the
  workflow's time zone.** So are those from `.toDateTime()` on a number, on a day without a time or with
  a format. They were in UTC, or in the offset of their text. If the workflow is not in UTC, remove a
  correction such as `.plus({hours: 7})`. Check dates you write to a column without an offset, such as
  PostgreSQL's `timestamp`, and to a data table: a day is midnight of the workflow's zone there now, so
  write it as text with `.toISODate()`. The [grammar](/reference/expression-grammar/#dates) says how to keep an offset.
- [ ] **A trigger's *Only run when* reads `$now` and `$today` in the workflow's time zone.** It read
  UTC. Remove a `.plus({hours: 7})` you added there to make up for that.
- [ ] **Whole numbers from a database are numbers.** They were text or nothing, so `{{ $json.id > 0 }}`
  was false and `{{ $json.qty + 1 }}` gave text. This also covers a data table's `id`.
- [ ] **`'false'.toBoolean()` is false**, and so are `'0'` and `'no'`. They were true.
- [ ] **`diff()` in days, weeks, months and years counts by the calendar**: January 15 to February 15 is 1
  month, no longer 1.03. `plus()` and `minus()` add parts of a day, a week, a month or a year.
- [ ] **An object leaves out members that are not there.** They were sent as `null`. Write
  `{{ { reason: $json.reason ?? null } }}` if the receiver needs it.
- [ ] **`$('X').item` fails for an item that did not come through X**, such as one from the other
  branch of an IF. Read X on the path the item took.
- [ ] **`$('X').item` is right after a step that gives any number of items for each item**, such as HTTP
  Request, a data table or SQL. It failed, or read another item.
- [ ] **A blank required field is refused** at validation, activation, publishing and a manual run.
  Blank text, an empty `{{ }}` and an empty list now count as missing. Active versions keep running
  until you activate or publish again. The message is `<field> is required`, no longer `requires
  parameter "<field>"`, and the code is still `config.required`.
- [ ] **`workflow validate` fails on broken expressions and unknown node names.** A CI step can now
  fail. The messages for these mistakes changed too.
- [ ] **The settings that say which runs to keep now work.** If your code sets
  `saveDataSuccessExecution`, `saveDataErrorExecution` or `saveManualExecutions`, a run they exclude
  is deleted five minutes after it ends.

**Command line and MCP**

- [ ] **The server answers [AI agents](/guides/connect-an-ai-agent/) at `/mcp`**, for keys with
  scopes only, which can do there what they can do through the API. If a proxy or firewall
  limits who reaches `/api`, do the same for `/mcp`, or set `KILASFLOW_MCP_ENABLED=false`.
- [ ] **`kilasflow api` asks for `--yes` on more operations**, and the MCP `api` tool for
  `confirm: true`. Among them are publishing, deleting rows, and writing schedules, tenants, users,
  keys, variables and embed sessions. Add it to your scripts.
- [ ] **`--skills-used` works only on commands that write.** On a read it is an unknown flag (exit 2).
- [ ] **MCP tool names use underscores.** `workflow_get-version` is now `workflow_get_version`, and
  `workflow_publish-events` is `workflow_publish_events`. Change your allow lists and prompts.
- [ ] **MCP has no `auth_login` any more.** Use `kilasflow auth login` in a terminal, or start the
  server with `KILASFLOW_TOKEN`. `auth_logout` and `skills_install` need `confirm: true`.
- [ ] **An MCP request without an id runs nothing** and gets `202`. Send an id with `tools/call`.

**API callers and embedding**

- [ ] **Embed sessions and keys for one workflow act on that workflow's runs only.** Retry, cancel and
  delete answer `404` for the runs of a sub-workflow. Lists of options for another workflow answer
  `403`, and an error workflow has to be one the session may use. Use the tenant's key for more.
- [ ] **API endpoints act on an `Idempotency-Key`.** This matters only if you built endpoints on `main`
  before 0.2.0. A caller that sends one constant key now gets `409` for its second request. Set
  *Idempotency key* to **Ignore** [to leave the header to the
  workflow](/concepts/api-endpoints/#idempotent-requests).
- [ ] **Scoped keys and embed sessions no longer see `resumeUrl` and `approvalUrl`.** Read them with
  the tenant's key.
- [ ] **A browser page on another site or port gets `403`** when it changes something with the
  dashboard's session, or on a server without a sign-in. Use an API key there.
- [ ] **A run's input must be a JSON object.** Text, a number or a list answers `422`.
- [ ] **A schedule's `cron` can begin with its time zone**: `TZ=Asia/Jakarta 0 9 * * *`. You can send it back
  as it is. Take the zone off before you split it.
- [ ] **One of several saves of the same version wins.** The others answer `409`. Two could be accepted,
  and only the last one stayed.
- [ ] **A resume link, an approval or a form answers `410` after its time limit**, no longer `409` or `404`.
- [ ] **Data table filters repeat.** `GET /datastores/{id}/rows` no longer splits at commas: send
  `columnName`, `condition` and `value` once for each filter.
- [ ] **Data tables are stricter.** A number column refuses `NaN` and infinity. A CSV import writes
  every row or none, and a `422` names the line.
- [ ] **`like` on a date of a data table in SQLite matches `2026-02-01 13:45:00.000`**, as in PostgreSQL. The
  text ended in `+00:00`.
- [ ] **The SDK has no breaking change.** `embedUrl` of a data table session is now
  `/embed/datastores/{id}`, where it was empty. `mountWorkflowEditor` and `mountExecutions` refuse
  data table and workspace sessions. Embed tokens made before the upgrade stay valid, so you can
  upgrade the server before your pages.

`@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte` are [new
components](/guides/embedding/) at 0.2.0. Each names the SDK versions it works with in
`peerDependencies`.

### Migrations

0.2.0 runs these when it first starts, on SQLite and on PostgreSQL. They add tables, columns and
indexes, drop a few indexes, and do not rewrite your data. `000043`, `000051`, `000058`,
`000060` and `000070` take longer with many runs. The server answers no request until they are done,
which can be minutes on a slow disk. If something restarts a server that does not answer, such as a
Kubernetes [startup probe](/operate/deployment/), give it more time for the first start.

| Migration | What it does |
| --- | --- |
| `000039_usage_ledger` | Adds `usage_days` and `usage_model_days`, for `GET /usage`. It counts runs that end after the upgrade. |
| `000040_workflow_metadata` | Adds `workflow_metadata`, your own labels on a workflow. |
| `000041_execution_test_runs` | Adds `test` to `execution_plans`, which marks a test run. |
| `000042_datastore_unique_columns` | Adds `is_unique` to `datastore_columns`. |
| `000043_execution_discard_after` | Adds `discard_after` to `executions`, with an index, for runs that a workflow does not keep. |
| `000044_api_endpoints` | Adds the API endpoint columns to `webhook_bindings` with a unique index, and `endpoint_handles`. |
| `000045_endpoint_keys` | Adds `endpoint_keys`, with a hash of each key that API endpoints accept. |
| `000046_chat_memory_messages` | Adds `chat_memory_messages`, for Simple Memory. |
| `000047_audit_actor_meta` | Adds `actor_meta` to `workflow_publish_events` and `credential_events`. |
| `000048_datastore_column_types` | Adds required, default, allowed values and reference to `datastore_columns`, with an index. |
| `000049_datastore_import_jobs` | Adds `datastore_import_jobs`, for imports that run in the background. |
| `000050_datastore_file_columns` | Adds `accept_types` to `datastore_columns`, for file columns. |
| `000051_queued_tenant_index` | Adds an index over queued runs in `executions`. |
| `000052_endpoint_requests` | Adds `endpoint_requests`, the request log of API endpoints. |
| `000053_dedupe_history` | Adds `dedupe_keys` and `dedupe_marks`, what Remove Duplicates let through before, as SHA-256 digests. |
| `000054_execution_custom_data` | Adds `execution_custom_data`, what an Execution Data node saves, with an index. |
| `000055_payload_compression` | Compresses the data of new runs with lz4 on PostgreSQL 14 or later, if it was built with lz4. Does nothing on SQLite. |
| `000056_tool_bindings` | Adds `tool_bindings`, the tools that workflows publish to your AI agent. |
| `000057_usage_day_shares` | Adds `usage_day_shares`, so that runs that end together don't wait for each other. Stays empty on SQLite. |
| `000058_sweep_indexes` | Adds an index to `execution_waits` and replaces the one on `discard_after` in `executions`. |
| `000059_installations` | Adds `installations`, which says whether the server [asks for a sign-in](#a-server-that-asked-for-a-sign-in). |
| `000060_run_history_indexes` | Drops three unused indexes of `executions` and `execution_node_runs`, and makes the one on `lease_expires_at` smaller. |
| `000061_endpoint_answers` | Adds `endpoint_answers`, what API endpoints answered requests with an `Idempotency-Key`. |
| `000063_endpoint_request_gaps` | Adds `endpoint_request_gaps`, how many requests are missing from the request log of API endpoints. |
| `000066_execution_custom_data_start_value` | Adds a column to `execution_custom_data`: the value a label had in the request that started the run. |
| `000076_installation_defaults` | Adds a column to `installations`: which of the server's defaults it started with. |
| `000067_trigger_problems` | Adds `problem`, `problem_since`, `connected_at` and `retry_soon` to `poll_cursors`, how each trigger that connects to a service is doing. |
| `000068_oauth_apps` | Adds `oauth_clients`, `oauth_requests`, `oauth_grants` and `oauth_tokens`, for [apps that sign in to `/mcp`](/guides/connect-an-ai-agent/#claude-chatgpt-and-openai-dots). They hold hashes, never a token. |
| `000069_execution_reclaimed_at` | Adds a column to `executions`: when a run that was cut off twice began its last attempt. |
| `000077_webhook_listens` | Adds `webhook_listens`, the [test requests](/concepts/webhooks/#try-it-with-a-real-request) that webhooks wait for, each kept for 15 minutes. |
| `000070_waits_to_settle` | Adds an index over the waits in `execution_waits` that are still open. |
| `000071_endpoint_hosts` | Adds `endpoint_hosts`, the [domain each workspace's API is served at](/concepts/api-endpoints/#a-host-for-your-api). |
| `000072_schedule_weeks` | Adds a column to `schedules`: how many weeks, days, months, hours or minutes lie between two runs, for an interval that cron has no words for. |
| `000073_defaults_version` | Adds a column to `workflow_versions`: which of the server's defaults a revision was saved with. |
| `000074_workflow_staging` | Adds columns to `workflows`, `webhook_bindings`, `endpoint_handles`, `endpoint_keys` and `execution_plans` for the [staging side of an API](/concepts/api-endpoints/#staging). Everything you have stays production. |
| `000075_endpoint_host_proof` | Adds when the workspace proved that domain. A domain set on a development build before this one is not served until you [make its DNS record](/concepts/api-endpoints/#a-host-for-your-api) and set it again. For the server's own workspace, setting `server.public_url` is enough. |
| `000078_waits_expiry_index` | Drops the index over all waits that `000070` replaced. |
| `000079_variable_staging_value` | Adds a column to `variables`: the value read [on staging](/concepts/api-endpoints/#staging). |
| `000080_vector_document_ids` | On PostgreSQL, makes a document's ID in the built-in Vector Store belong to its collection. Builds the key of the four `vector_documents_*` tables again: half a second for 220,000 documents. |
| `000081_dedupe_claims` | Adds a column to `dedupe_keys` and one to `dedupe_marks`: which run let a value through Remove Duplicates, so that it gets the item back if it starts again. |

On PostgreSQL nobody can write to a table while its index is built.

## Upgrading from before 0.1.0

- **Credentials.** Older builds cannot read what a newer one saves, so upgrade every process
  together. Then [reseal the stored
  credentials](/operate/key-rotation/#after-upgrading-from-before-010) once.
- **Webhook addresses.** A webhook that answered at `/webhook/<label>` gets a new address,
  `/webhook/<route>`. Read it with `GET /workflows/{id}/webhooks`. Activate Telegram and WAHA
  workflows again, so that the service learns it.
- **Google Connect.** A sign-in window that was open during the upgrade fails. Press **Connect**
  again.
