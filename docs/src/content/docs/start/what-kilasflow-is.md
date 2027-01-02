---
title: Introduction
description: KilasFlow is a workflow engine you put inside your own product. What it does, and what it can't do yet.
---

KilasFlow runs workflows that people draw in an editor. A workflow starts from a
trigger, such as a schedule, a webhook or a chat message. The steps after it call
an API, read a database, ask a language model or wait for an answer. Each step is
a **node**.

You can put the editor inside your own app, so each of your customers builds
automations under your name and in your colours. Your own team can use the same
server through its dashboard or its API.

## Start here

1. [Install it](/start/install/) with Docker. This takes a few minutes.
2. [Build your first workflow](/start/first-workflow/), a small API that prices an
   order. This takes ten.
3. [Put the editor in an app](/guides/embed-quickstart/), for two customers.

## What you run

KilasFlow is one Go program with the API, the workers and the editor in it. It
keeps everything in one database, SQLite or PostgreSQL. The queue is in there too,
so you need no Redis and no message broker.

It has more than 150 [nodes](/reference/node-catalogue/). For anything else you can
call an HTTP API, write JavaScript or [add your own
nodes](/guides/build-nodes-for-your-api/). A workflow can also be an [AI
agent](/guides/ai-agents/), an [API endpoint](/concepts/api-endpoints/) or a [chat on
your site](/concepts/chat-trigger/).

KilasFlow [imports n8n workflows](/guides/n8n-migration/), and contains none of n8n's
code. Its licence is Apache-2.0: you may embed it, rename it and sell what you build.

A coding agent can read these pages as [`llms.txt`](/llms.txt).

## What it can't do yet

- **No single sign-on.** People sign in with an email and a password, programs with
  an API key.
- **Customers share one database.** Each customer is a [tenant](/operate/tenants/),
  and every query asks for one tenant's rows. If two customers need separate
  databases, run two servers.
- **A crash starts a run again.** If the server dies during a run, the run repeats
  from its first step, so a step that charged a card can charge it again. Where the
  service takes an idempotency key, send one, and it counts the call once. A run that
  was waiting continues where it stopped.
- **A run stops after two minutes** unless its workflow sets another limit. Waiting
  does not count.
- **One wait lasts seven days at most.** Without a deadline of its own, a wait for a
  call ends after 24 hours. A workflow that another one waits for cannot wait itself.
- **Results go to one address per tenant.** KilasFlow can [post an
  event](/guides/get-notified/) to your backend when a run ends.
- **Python is an experiment.** It is [off by default](/guides/code-python/) and has no
  packages from pip. While it is off, an imported Python step is kept, so you can rewrite it
  in JavaScript. Go steps need a Go toolchain, which the Docker image does not have.
- **Version 0.x.** A release can change how something works. The
  [changelog](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md) lists
  every change you could notice.
