---
title: Introduction
description: KilasFlow is a workflow engine you put inside your own product. This page says what it does, how it is put together, and what it can't do yet.
---

A **workflow** is a set of connected steps, called nodes. The first one is a
trigger: a schedule, a webhook, a chat message, an event from your app. The rest
do the work: call an API, read a database, ask a language model, decide, repeat,
wait. You draw it in an editor, and KilasFlow runs it.

Two groups of people use it:

- **Your customers**, in your app. You embed the editor, and each customer
  builds their own automations in it, under your name and in your colours.
- **Your own team**, in KilasFlow's dashboard or through its API.

If you are new, read these in order:

1. [Installation](/start/install/): a few minutes, with Docker.
2. [Your first workflow](/start/first-workflow/): ten minutes. You build a
   small API that prices an order.
3. [Embed quickstart](/guides/embed-quickstart/): the editor inside an app of
   your own, for two customers.

## How it is put together

KilasFlow is one Go program. The API, the workers that run workflows, and the
editor are all in the same file, so there is one thing to deploy.

It stores everything in one database: SQLite by default, PostgreSQL when you
choose it. The queue is a table in that database, so there is no Redis and no
message broker to run. (Your workflows can also talk to MySQL and MariaDB, or
[start on the messages](/guides/message-queues/) of a RabbitMQ or Kafka you already have,
but KilasFlow does not keep its own data there.)

When a workflow starts, its run goes into the queue and a worker picks it up. By
default KilasFlow records what went into every step and what came out, and you
can open any run later to see both. If a run has to wait, for an hour or for
someone's answer, it is saved and gives its worker back.

## What is in it

More than 150 nodes: HTTP, SQL databases, files, Slack, Telegram, WhatsApp, Google
Sheets, AI models and more. [All nodes](/reference/node-catalogue/) describes
each of them. If one you need is missing, you can call any HTTP API, write
JavaScript, or [add your own nodes](/guides/build-nodes-for-your-api/).

Four things around the nodes are worth knowing early:

- [AI agents](/guides/ai-agents/) that use your workflows and other nodes as tools,
  and can ask a person before they act.
- [API endpoints](/concepts/api-endpoints/): a workflow answers a path of its own,
  with keys, request checks and an OpenAPI document.
- [Data tables](/guides/data-tables/): rows that your workflows and your backend
  share.
- [Chat](/concepts/chat-trigger/): a workflow behind a chat page or a widget on
  your site.

KilasFlow also reads and writes n8n's workflow files. It is not a copy of n8n and
contains none of its code: the part that reads and writes those files was written
from scratch. [Import from n8n](/guides/n8n-migration/) says what an import keeps.

The licence is Apache-2.0. You may embed KilasFlow, put your own name on it, and
sell what you build with it.

## What it can't do yet

**There is no single sign-on.** The first visit to a new server creates its owner
account, and from then on people sign in with an email and a password, and programs
use an API key. [Who can use the server](/operate/security/#who-can-use-the-server)
has the details.

**Your customers share one database.** Each customer is a
[tenant](/operate/tenants/). Every row names its tenant, and every query asks for
one tenant's rows, so one customer's request never finds another's. But they are
the same tables in the same database. If you need a hard wall between two
customers, run two installs. [What separates
tenants](/concepts/tenancy-and-embedding/) goes into detail.

**A run cut off by a crash starts again from its first step.** If the server
dies in the middle of a run, another worker picks the run up and repeats it. A
step that had already charged a card can charge it again, so where the service
accepts an idempotency key (a name for the call, so that it counts once), send
one. A run that was waiting is safe: it continues from where it stopped.

**A run stops after two minutes** unless its workflow sets another limit. Time
spent waiting does not count.

**One wait lasts seven days at most.** A step that waits for a call, and names
no deadline, gives up after 24 hours. A workflow cannot wait while another
workflow waits for its result; one started in the background can.

**Results go to one address per tenant.** KilasFlow can post an event to your
backend when a run ends, signed and retried, but to a single address for each
tenant, and only once you set it. [Get the results](/guides/get-notified/)
compares the ways.

**Python code does not run.** An imported Python step is kept and shown, so you
can rewrite it in JavaScript. A Go step needs a Go toolchain beside the server,
which the Docker image does not include.

**It is version 0.x.** A release can change how something works. The
[changelog](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md) names
every change that you could notice.

## Where to look next

- To see how runs, items and expressions work, start with [Triggers and
  webhooks](/concepts/webhooks/) and [How a run
  works](/concepts/execution-model/).
- To drive KilasFlow from your backend, read [Start a
  workflow](/guides/trigger-workflows/).
- To run it for real, read [Deployment](/operate/deployment/) and
  [Security](/operate/security/).
- A coding agent can read these pages as [`llms.txt`](/llms.txt), and use
  KilasFlow through its command line, or over MCP, the protocol agents use to find
  tools.
