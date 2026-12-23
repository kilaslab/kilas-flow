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
   do that in RabbitMQ.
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
| JSON Parse Body | `content` is the parsed JSON. A message that is not JSON stays text. |
| Only Content | The item is the content alone. What is not a JSON object is put under `content`. |
| Messages Ahead | How many messages RabbitMQ hands over before the first is stored, 1 to 100 (10 unless you change it). It does not limit how many runs go at once: [that is a limit of the workspace](/operate/tenants/#tenant-settings). |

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

The trigger tries again by itself, after a second at first and then less and
less often, up to once a minute. The server's log says why, with the workflow and
the node: a refused login, a queue or a virtual host that does not exist, a host
that [the outbound policy](/concepts/safety-boundaries/) forbids.

- **You edit or delete the credential**: the trigger connects again with it
  within about five seconds. A secret that is [kept in a
  vault](/concepts/credentials/) and changes there is read at the next connection.
- **You publish another version**: the old one stops, and the new one consumes
  within about five seconds. **You deactivate the workflow**: messages wait in the
  queue from then on.
- **The workspace's queue is full**
  ([`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant)):
  the trigger waits up to a minute, gives its messages back, and connects again
  once there is room.
- **A message is larger than**
  [`outbound.max_response_bytes`](/operate/configuration-reference/#outboundmax_response_bytes):
  it stays in the queue, and nothing behind it runs, until you take it out or
  raise the limit. The log gives its size.

:::caution[Quorum queues drop a message after 20 returns]
A connection that ends returns the messages it held, and RabbitMQ 4 counts that
for a quorum queue. By default it drops a message that was returned more than 20
times, which a message that is too large reaches in under half an hour. Give
such a queue a dead-letter exchange, or a higher `x-delivery-limit`. Classic
queues have no such limit.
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
Further triggers wait until a place is free, and the log says so once.

The connection goes through the same guard as every other one: the outbound
policy checks the address that is dialled, and the credential's allowed domains
hold. In a deployment for other companies, list the brokers they may reach, or
leave the node out with
[`nodes.deny`](/operate/configuration-reference/#nodesdeny).
