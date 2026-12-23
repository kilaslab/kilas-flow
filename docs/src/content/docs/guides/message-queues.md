---
title: Message queues
description: Start a workflow for each message in a RabbitMQ queue.
---

A workflow can start for each message in a [RabbitMQ](#rabbitmq) queue. The trigger keeps a connection open
while the workflow is active, so a run starts as soon as a message arrives.

## RabbitMQ

1. Add a **RabbitMQ** credential with the host name, user, password and virtual host, and press **Test**. The
   port is 5672, or 5671 with SSL, unless you set another.
2. Add a **RabbitMQ Trigger** and type the name of the queue. If the queue doesn't exist, turn on **Create
   Queue If Missing**, which makes a durable one. The trigger binds no exchange, so do that in RabbitMQ.
3. Under *Options*, turn on **JSON Parse Body** if the messages are JSON.
4. Activate the workflow. It reads the queue within about five seconds.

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
| **JSON Parse Body** | `content` is the parsed JSON. With the option off, and for content that is not JSON, it is text. |
| **Only Content** | The item is the content alone. Content that is not a JSON object goes under `content`. |
| **Messages Ahead** | How many messages RabbitMQ sends before the first is stored: 1 to 100, 10 by default. It does not limit [how many runs go at once](/operate/tenants/#tenant-settings). |

Content that is not UTF-8 text comes as base64, with `contentIsBase64: true`. The trigger reads classic and
quorum queues, not streams. A run by hand does not read the queue. It starts with the input you give it.

:::caution[A quorum queue can delete a message]
RabbitMQ 4 deletes a message that was given back more than 20 times. The trigger gives back a message it
can't store, for instance one that is too large. Give the queue a [dead-letter
exchange](https://www.rabbitmq.com/docs/dlx) to keep such messages. In a classic queue the message stays
first, and the ones behind it wait.
:::

## When a message counts as read

A message is read when its run is stored, not when the run ends. If the run fails, the message does not come
back. Retry the run, or handle the failure in an [error
workflow](/guides/get-notified/#an-error-workflow-that-calls-your-backend).

A message can arrive **more than once**, for instance after a lost connection. For 24 hours KilasFlow
recognises a repeat and does not run it again. Two cases are not covered:

- **Messages without a message ID** run again. Let the publisher set a different ID on each.
- **Deactivating the workflow** forgets what was seen.

Runs are queued in the order of the messages. They run side by side, so a later one can finish first.

## When it does not start

The workflow stays active, and the trigger tries again by itself. The server log says why, with the workflow
and the node.

| Problem | What the trigger does |
| --- | --- |
| The broker is away, or the connection is lost | Tries again after a second, then less and less often, down to once a minute |
| A refused login, a missing queue, an untrusted certificate, a forbidden host | Tries again after a minute, then down to every half hour. It tries a changed credential or workflow at once. |
| A message over [`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes), 1 MiB by default | Leaves it with the broker, and the ones behind it wait. Take it out or raise the limit. |
| The workspace's [queue of runs](/operate/configuration-reference/#executionmax_queued_per_tenant) is full | Waits, and leaves the messages with the broker |

- **After you create a missing queue**, deactivate and activate the workflow to connect at once.
- **A broker on a private network** needs
  [`outbound.allowed_private_endpoints`](/concepts/safety-boundaries/#which-setting-to-use).

## Several servers and limits

One process reads for each trigger, with the [role](/operate/deployment/#roles) `both` or `api`. If you stop
it, another one takes over within about five seconds. If it dies, that takes about half a minute.

| Limit | Default | Setting |
| --- | ---: | --- |
| Active triggers in one workspace | 50 | `execution.max_consumers_per_tenant` |
| Active triggers in one process | 1,000 | `execution.max_consumers` |
| Messages in memory, not stored yet | 256 MiB in one process, a quarter of it for one workspace | fixed |

The newest triggers past a limit wait for a free place, and the log says so. To take the node away from
tenants, use [`nodes.deny`](/operate/configuration-reference/#nodesdeny). That also stops triggers that are
already active.
