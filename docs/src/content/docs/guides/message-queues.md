---
title: Message queues
description: Start a workflow for each message in a RabbitMQ queue, when a message leaves the queue, and what happens when something fails in between.
---

A workflow can start for each message in a queue of a message broker you run. The
trigger does not look at intervals as [other
triggers](/concepts/webhooks/#triggers-that-look-for-something-new) do. It keeps
one connection open for as long as the workflow is active, and a message starts
its run at once.

## RabbitMQ Trigger

1. Add a [RabbitMQ credential](/reference/credential-types/#rabbitmq) with the
   server's host name, user, password and virtual host, and press Test. It speaks
   AMQP 0-9-1, on port 5672, or 5671 with SSL.
2. Add a **RabbitMQ Trigger**, choose the credential and write the name of the
   queue. The queue has to exist, unless you turn on **Create Queue If Missing**,
   which makes a durable one. The trigger does not bind a queue to an exchange:
   do that in RabbitMQ. It reads classic and quorum queues, not streams.
3. Activate the workflow. It consumes within about five seconds.

Each message starts one run, with this item:

```json
{
  "content": "{\"order\": 42}",
  "fields": { "exchange": "shop", "routingKey": "order.new", "redelivered": false, "consumerTag": "kilasflow", "deliveryTag": 1 },
  "properties": { "messageId": "7f1c", "contentType": "application/json", "headers": {}, "timestamp": 1790000000 }
}
```

`properties` holds what the publisher set. `timestamp` is in seconds, as
RabbitMQ has it. Times in headers are written as text, and header values that are
not text are base64.

| Option | What it does |
| --- | --- |
| JSON Parse Body | `content` is the parsed JSON. A message that is not JSON, or is nested more than 1,000 levels deep, stays text. |
| Only Content | The item is the content alone. What is not a JSON object is put under `content`. |
| Messages Ahead | How many messages RabbitMQ hands over before the first is stored, 1 to 100 (10 unless you change it). A new connection takes one at a time until it stored as many. It does not limit how many runs go at once: [that is a limit of the workspace](/operate/tenants/#tenant-settings). |

A message whose bytes are not UTF-8 text comes as base64, with
`contentIsBase64: true` beside it.

The list of runs shows these as started by **Poll**, as it does for every trigger
that fetches its items itself. Running the workflow by hand does not read the
queue: it starts with the input you give it.

## When a message leaves the queue

**A message is taken off the queue when its run is stored, not when the run ends.**
From then on the run is KilasFlow's to finish. If it fails, the message does not
come back: retry the run, or let an [error
workflow](/guides/get-notified/#an-error-workflow-that-calls-your-backend) deal
with it.

Until its run is stored, a message stays with RabbitMQ, so nothing is lost when
the server, the broker or the network fails. That makes delivery **at least
once**. A failure exactly between storing a run and telling RabbitMQ makes
RabbitMQ send that message again:

- **With a message ID**, set by its publisher, the message is recognised for 24
  hours and does not run twice.
- **Without one**, it runs again. Two messages that say the same can both be
  meant, so KilasFlow does not guess. A lost connection can repeat a few of them.

A message counts as the same if its ID, its content, its exchange and its routing
key are the same, and only if RabbitMQ marks it as sent before. So a publisher
that gives every message the same ID loses none in normal use. But give different
messages different IDs: if two that are equal in all four wait in the queue when a
connection ends, the second is taken for the first. Deactivating the workflow
forgets which messages were seen.

**Order.** Runs are stored in the order of the queue, one after the other. They
are executed side by side, so a later one can finish first. A message that is
sent again can come after ones that were behind it.

## When something is wrong

The trigger tries again by itself, and the server's log says why, with the
workflow and the node. How soon depends on what is wrong:

- **It may pass by itself**, such as a broker that is away or a lost connection:
  after a second at first, then less and less often, down to once a minute.
- **Somebody has to do something about it**: a refused login, a queue or a
  virtual host that does not exist, a certificate that is not trusted, a host that
  [the outbound policy](/concepts/safety-boundaries/) forbids, a message that is
  too large. It tries again after a minute, then less and less often, down to
  every half hour. An edited credential and a new version of the workflow are
  tried at once. After you create the queue or take the message out, deactivate
  the workflow and activate it again if you do not want to wait.

What else changes while it runs:

- **You edit or delete the credential**: the trigger connects again with it
  within about five seconds. A secret that is [kept in a
  vault](/concepts/credentials/) and changes there is read at the next try.
- **You publish another version**: the old one stops, and the new one consumes
  within about five seconds. **You deactivate the workflow**: messages wait in the
  queue from then on.
- **The workspace's queue is full**
  ([`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant)):
  the trigger waits up to a minute, gives its messages back, and connects again
  once there is room.
- **A message is larger than**
  [`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes),
  1 MiB unless you raise it: it stays in the queue, and nothing behind it runs,
  until you take it out or raise the limit. The log gives its size.
- **A message cannot be stored** for any other reason: it is tried again, and the
  ones behind it wait, since runs are stored in order.

:::caution[A quorum queue drops a message that keeps failing]
Each failure gives the message back, and RabbitMQ 4 counts that for a quorum
queue. **By default it deletes a message that was given back more than 20 times,
and says nothing**: a message that is too large is gone after about eight hours.
The ones behind it are not given back with it.

Give such a queue a [dead-letter
exchange](https://www.rabbitmq.com/docs/dlx), so that RabbitMQ moves the message
to another queue instead of deleting it. Classic queues have no such limit: there
the message stays at the head until you take it out.
:::

## Several servers, and limits

One process consumes for a trigger, however many you run. It is one that runs the
scheduler: `both` or `api` ([Roles](/operate/deployment/#roles)). The processes
share the triggers through leases in the database:

- **A process that is stopped** finishes storing the message it is at, leaves the
  broker and frees its leases. Another one takes over within about five seconds.
- **A process that dies** keeps its leases for 30 seconds. After that another one
  takes over, or the same server once it is started again.
- **A process that cannot reach the database** stops consuming 10 seconds before
  its leases run out.

A workspace may have 50 such triggers in active workflows
([`execution.max_consumers_per_tenant`](/operate/configuration-reference/#executionmax_consumers_per_tenant)),
and a process keeps 1,000 connections
([`execution.max_consumers`](/operate/configuration-reference/#executionmax_consumers)).
Further triggers wait until a place is free, and the log says so once. A process
that is full makes every later trigger wait, whichever workspace it belongs to:
raise `execution.max_consumers` before all workspaces together can reach it, or
run another process. A workspace's own places go to its oldest triggers.

Messages that were read and are not stored yet may take 256 MiB of a process's
memory, and a quarter of that for one workspace. Past it, messages wait at the
broker. A trigger that gets no room for 20 seconds gives its messages back and
connects again.

The connection goes through the same guard as every other one: the outbound
policy checks the address that is dialled, and the credential's allowed domains
hold. In a deployment for other companies, list the brokers they may reach, or
leave the node out with
[`nodes.deny`](/operate/configuration-reference/#nodesdeny). That stops triggers
that are active already: in the configuration from the next start, and in a
[tenant's settings](/guides/tenant-scoped-nodes/#in-a-tenants-settings) within
about ten seconds. Their messages stay in the queue. The workflows stay active,
and consume again if the node is allowed again; until then they count toward the
workspace's places.
