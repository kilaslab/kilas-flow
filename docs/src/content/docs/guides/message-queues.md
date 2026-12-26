---
title: Message queues
description: Start a workflow for each message in a RabbitMQ queue or a Kafka topic.
---

A workflow can start for each message in a [RabbitMQ](#rabbitmq) queue or a [Kafka](#kafka) topic. The
trigger keeps a connection open while the workflow is active, so a run starts as soon as a message arrives.

## Before you start

KilasFlow refuses to connect to private addresses, and a broker in Docker or on your own network has one.
**Test** then says `request target is not allowed`. Name the brokers in `.env`, as the credential will name
them, and start the server again:

```sh
KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=rabbit:5672,kafka:9092
```

This opens them to every workflow on the server. [Which setting to
use](/concepts/safety-boundaries/#which-setting-to-use) has the details.

## RabbitMQ

1. Add a [RabbitMQ credential](/reference/credential-types/#rabbitmq) with the host name, user, password
   and virtual host, and press **Test**. The port is 5672, or 5671 with SSL, unless you set another.
2. Add a [RabbitMQ Trigger](/reference/nodes/rabbitmq-trigger/) and type the name of the queue. If the queue
   doesn't exist, turn on **Create queue if missing**, which makes a durable one. The trigger binds no
   exchange, so do that in RabbitMQ.
3. If the messages are JSON, press **Add option**, choose **JSON parse body** and switch it on.
4. Save, then turn on the switch marked **Inactive**. The trigger reads the queue within about five seconds.
5. [Check that it works](#check-that-it-works).

Each message starts one run with this item, and the next node reads the order as
`{{ $json.content.order }}`:

```json
{
  "content": { "order": 42 },
  "fields": { "exchange": "shop", "routingKey": "order.new", "redelivered": false, "consumerTag": "kilasflow", "deliveryTag": 1 },
  "properties": { "messageId": "7f1c", "contentType": "application/json", "headers": {}, "timestamp": 1790000000 }
}
```

| Option | What it does |
| --- | --- |
| **JSON parse body** | `content` is the parsed JSON. With the option off, and for content that is not JSON, it is text. |
| **Only content** | The item is the content alone. Content that is not a JSON object goes under `content`. |
| **Messages ahead** | How many messages RabbitMQ sends before the first is stored: 1 to 100, 10 by default. It does not limit [how many runs go at once](/operate/tenants/#tenant-settings). |

Content that is not UTF-8 text comes as base64, with `contentIsBase64: true`. The trigger reads classic and
quorum queues, not streams.

:::caution[One message can hold up the rest]
The trigger gives back a message it can't store, for instance one that is too large, and tries again later.
The messages behind it wait. A classic queue keeps it until you take it out. A quorum queue in RabbitMQ 4
deletes it after 20 tries, which takes about eight hours.

To keep such a message, give the quorum queue a [dead-letter
exchange](https://www.rabbitmq.com/docs/dlx) that leads to a classic queue. To get past it sooner, lower the
queue's delivery limit: with 5, the wait is about half an hour.
:::

## Kafka

1. Add a [Kafka credential](/reference/credential-types/#kafka) with one or more brokers as `host:port`,
   separated by commas. Turn **SSL** off if your cluster has none. With it on, **Test** then fails with
   `the TLS handshake … failed`. If the cluster asks for a login, turn on **Authentication** and choose SCRAM
   or Plain. Press **Test**.
2. Add a [Kafka Trigger](/reference/nodes/kafka-trigger/) with the name of the topic and a **Group ID** that
   nothing else uses. The topic has to exist.
3. If the messages are JSON, press **Add option**, choose **JSON parse message** and switch it on.
4. Save, then turn on the switch marked **Inactive**. The trigger reads the topic within about five seconds.
5. [Check that it works](#check-that-it-works).

:::caution[Test can pass and the trigger still fail]
Kafka tells its clients which addresses to use, in `advertised.listeners`. KilasFlow has to reach every one
of them, and **Test** does not try them. A Kafka container with the default settings advertises
`localhost:9092`, which no other machine or container can reach. Set `advertised.listeners` to an address
that KilasFlow can reach, and allow each private one as [above](#before-you-start).
:::

:::caution[Plain needs SSL]
With Plain and without SSL, anyone on the network can read the password. SCRAM never sends it.
:::

Each message starts one run with this item, and the next node reads the order as
`{{ $json.message.order }}`:

```json
{
  "message": { "order": 42 },
  "topic": "orders",
  "key": "customer-7",
  "partition": 2,
  "offset": 1841,
  "timestamp": "2026-12-24T07:08:09.120Z"
}
```

| Option | What it does |
| --- | --- |
| **Read from beginning** | A new group starts at the oldest message. Off by default, which starts it at the next one. |
| **JSON parse message** | `message` is the parsed JSON. With the option off, and for a message that is not JSON, it is text. |
| **Only message** | The item is the message alone. A message that is not a JSON object goes under `message`. |
| **Return headers** | Adds `headers`. A header sent more than once is a list. |

A message without a value has `message: null`. Bytes that are not UTF-8 text come as base64, with
`messageIsBase64: true` or `keyIsBase64: true`, and `headersInBase64` names such headers. Schema registries
and topic patterns are not supported.

### The consumer group

- **Members of a group share the messages.** If two workflows must both get every message, give each its own
  Group ID.
- **A group that another program used** goes on where that program stopped. Stop the program first.
- **A workflow you switch off** goes on where it was when you activate it again. Kafka forgets the place of
  an unused group after seven days by default. With *Read from beginning* off, the messages in between are
  then skipped.

### Skip a message

The trigger stops at a message it can't read, and the topic's other partitions wait too. This is a message
over the size limit, a batch that needs too much memory, or a compressed message from before Kafka 0.11. The
server log names the partition and, in most cases, the offset to go on from. Deactivate the workflow, move
the group there, and activate the workflow again:

```sh
kafka-consumer-groups.sh --bootstrap-server kafka.example:9092 --group my-workflow \
  --topic orders:2 --reset-offsets --to-offset 1842 --execute
```

## Check that it works

Send one message, then open **Executions**. Its run is there within a few seconds. If there is none, open the
workflow: a notice above the canvas says what is wrong with the trigger. [When it does not
start](#when-it-does-not-start) says what to do.

- **After you change an active workflow**, press **Publish changes**. Until then the old version runs.
- **Execute doesn't read a message.** It runs at once, with an empty item. To build the next steps, [pin a
  message](/guides/test-and-debug/#pin-an-output) on the trigger.

## When a message counts as read

A message is read when its run is stored, not when the run ends. If the run fails, the message does not come
back. Retry the run, or handle the failure in an [error
workflow](/guides/get-notified/#an-error-workflow-that-calls-your-backend).

A message can arrive **more than once**, for instance after a lost connection. For 24 hours KilasFlow
recognises a repeat and does not run it again. Two cases are not covered:

- **RabbitMQ messages without a message ID** run again. Let the publisher set a different ID on each.
- **Deactivating the workflow** forgets what was seen.

Runs are queued in the order of the queue, or of the partition. They run side by side, and on a busy server
[small runs go before large ones](/operate/limits/#runs-with-much-data), so a later one can finish first.

## When it does not start

The workflow stays active, and the trigger tries again by itself. The editor shows [what is
wrong](/guides/test-and-debug/#a-trigger-that-starts-nothing). The server log has the error itself, with the
workflow and the node.

| Problem | What the trigger does |
| --- | --- |
| The broker is away, or the connection is lost | Tries again after a second, then less and less often, down to once a minute |
| A refused login, a missing queue or topic, an untrusted certificate, a forbidden host | Tries again after a minute, then down to every half hour. It tries a changed credential or workflow at once. |
| A message over [`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes), 1 MiB by default | Leaves it with the broker, and the ones behind it wait. Raise the limit, take it out of the queue, or [skip it](#skip-a-message) in Kafka. |
| A Kafka partition has no leader, because its broker is down | Reads the other partitions, and this one once it is back |
| The workspace's [queue of runs](/operate/configuration-reference/#executionmax_queued_per_tenant) is full | Waits, and leaves the messages with the broker |

- **After you create a missing queue or topic**, deactivate and activate the workflow to connect at once.
- **A log line with `request target is not allowed`** names an address that you have to [allow
  first](#before-you-start). For Kafka, that is every advertised one.

## Several servers and limits

One process reads for each trigger, with the [role](/operate/deployment/#roles) `both` or `api`. If you stop
it, another one takes over within about five seconds. If it dies, that takes about half a minute.

| Limit | Default | Setting |
| --- | ---: | --- |
| Active triggers in one workspace | 50 | [`execution.max_consumers_per_tenant`](/operate/configuration-reference/#executionmax_consumers_per_tenant) |
| Active triggers in one process | 1,000 | [`execution.max_consumers`](/operate/configuration-reference/#executionmax_consumers) |
| Messages in memory, not stored yet | 256 MiB in one process, a quarter of it for one workspace | fixed |

Triggers past a limit wait for a free place, and the log says so. To take these nodes away from tenants, use
[`nodes.deny`](/operate/configuration-reference/#nodesdeny). That also stops triggers that are already active.
