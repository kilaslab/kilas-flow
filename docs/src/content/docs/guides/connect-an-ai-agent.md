---
title: Connect your AI agent
description: Let an AI agent such as Claude, ChatGPT, Claude Code, Hermes or OpenClaw build KilasFlow workflows for the jobs it would otherwise repeat, with limits on what it may do.
---

An agent that posts at nine every morning spends a model call on it every morning. With
KilasFlow it builds the workflow once. The server then runs it on schedule, tries again
when a step fails, and keeps a history you can open.

Leave a job with the agent when it needs judgement each time, such as answering your
mail. If your agent has a scheduler of its own, a single command or reminder is fine
there too.

Claude, ChatGPT and OpenAI Dots take no key: [they sign in](#claude-chatgpt-and-openai-dots).

## 1. Make a key for the agent

In **Settings**, under **API keys**, press **Connect an AI agent**. Leave ticked what the
agent may do, and create the key. It is shown this once, with your server's address and the
command for Claude Code, Hermes, OpenClaw, Codex or Grok.

The button is there on a server that asks people to sign in. A script can make the same key
with [the API](/operate/tenants/#scoped-api-keys).

## 2. Give the agent the address

It is your server's address with `/mcp` after it, and the key goes in the
`Authorization` header. For Claude Code, put the key in `KILASFLOW_KEY` where it starts:

```sh
claude mcp add --scope user --transport http kilasflow https://flows.example.com/mcp \
  --header 'Authorization: Bearer ${KILASFLOW_KEY}'
```

Another agent takes the same two things as a remote MCP server with the *streamable
HTTP* transport.

## 3. Ask for something

> Every day at 9 in Jakarta, get today's quote from our API and post it to our channel.
> Build it in KilasFlow and test it.

The agent looks up the nodes, saves the workflow, runs it and reads what each step did.
It then gives you a link to the workflow. Two things are yours to do there:

- **Add the credentials.** The agent can use the ones you have saved, but can't read or
  add any.
- **Switch it on.** Until then its schedule doesn't start it. To let the agent do this
  for the workflows it makes itself, tick **Switch on the workflows it makes itself** when
  you make its key. Yours stay out of its reach.

## Claude, ChatGPT and OpenAI Dots

These connect by signing in. That is off until you turn it on, and your server needs an
`https` address the internet can reach:

```sh
KILASFLOW_SERVER_PUBLIC_URL=https://flows.example.com
KILASFLOW_MCP_OAUTH=true
```

1. In the app, add a custom connector or MCP server with the address
   `https://flows.example.com/mcp`.
2. The app opens your KilasFlow. Sign in if it asks you to.
3. Check the address on the page. It is where the app gets its access, and for Claude it is
   `claude.ai`. The name above it is only what the app calls itself.
4. Choose what the app may do, then **Allow**.

**Settings**, **Connected apps** lists what is connected, and **Disconnect** ends its access at
once. So does changing the password of the account that allowed it. An app that you connect
again counts as a new one, and can't switch on what it made before.

If a proxy in front forwards only some paths, let `/oauth/` and `/.well-known/` through too.

## What the agent can and can't do

| It can | It can't |
| --- | --- |
| Read, make and change workflows in your workspace | Switch your workflows on or off, or delete one |
| Run a workflow and read the results | Read a saved credential, or save one |
| Use your saved credentials in a workflow | Use Execute Command or a coding agent node |

What the agent reads goes to its model, and that includes the data in your runs, such as
customers' messages. A workflow it builds can send a credential to the hosts you allow
for it, and the agent sees what they answer.

A run is real: a step that sends a message sends it. Untick **Run workflows** for the key,
or when an app asks, if you want to run things yourself. [All the scopes](/operate/tenants/#scoped-api-keys)
has the rest.

`/mcp` answers only a key with scopes or an app that signed in, and only on a server that asks
people to sign in.
`KILASFLOW_MCP_ENABLED=false` turns it off. If your proxy limits who can reach `/api`,
do the same for `/mcp`.

A coding agent that works in a repository can also use the command line and its skills.
See [Build with a coding agent](/guides/build-with-a-coding-agent/).
