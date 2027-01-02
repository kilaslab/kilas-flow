---
title: Connect your AI agent
description: Let an AI agent such as Claude, ChatGPT, Claude Code, Hermes or OpenClaw build KilasFlow workflows for the jobs it would otherwise repeat, with limits on what it may do.
---

An agent that posts at nine every morning usually spends a model call on it every morning. With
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

![The dialog that makes a key for an agent, with what the key may do and Create key marked](../../../assets/guides/agent-key-light.webp)

The button is there on a server that asks people to sign in. A script can make the same key
with [the API](/operate/tenants/#scoped-api-keys).

## 2. Give the agent the address

Set `KILASFLOW_KEY` to that key where the agent runs. Then add your server's address with
`/mcp` after it. Keep the single quotes: the agent saves the name and not the key.

**Claude Code**

```sh
claude mcp add --scope user --transport http kilasflow https://flows.example.com/mcp \
  --header 'Authorization: Bearer ${KILASFLOW_KEY}'
```

**OpenClaw**, with the key in `~/.openclaw/.env`

```sh
openclaw mcp add kilasflow --url https://flows.example.com/mcp \
  --transport streamable-http --header 'Authorization=Bearer ${KILASFLOW_KEY}' --no-probe
```

**Codex**

```sh
codex mcp add kilasflow --url https://flows.example.com/mcp \
  --bearer-token-env-var KILASFLOW_KEY
```

**Grok**

```sh
grok mcp add --transport http kilasflow https://flows.example.com/mcp \
  --header 'Authorization: Bearer ${KILASFLOW_KEY}'
```

**Hermes**, which asks for the key itself

```sh
hermes mcp add kilasflow --url https://flows.example.com/mcp --auth header
```

Another agent takes the same two things as a remote MCP server with the *streamable HTTP*
transport and an `Authorization: Bearer` header.

### Every command

The agent gets the tools a job needs, which keeps its list short. One that also looks after
your workflows can have every command its key may use: schedules, variables, earlier
versions, rows of data tables, the API's request log and more. Put `?tools=all` after the
address, as in `https://flows.example.com/mcp?tools=all`. It works with a key, not with an
app that signs in, and the key may do no more than before.

### Add the plugin

It teaches the agent which jobs to hand to KilasFlow and how to build them.

```sh
claude plugin install kilas-flow --marketplace kilaslab/kilas-flow
openclaw plugins install kilas-flow --marketplace kilaslab/kilas-flow
codex plugin marketplace add kilaslab/kilas-flow && codex plugin add kilas-flow@kilaslab
grok plugin install kilaslab/kilas-flow#integrations/agent-plugin --trust
```

In Hermes, install the skill:

```sh
hermes skills install kilaslab/kilas-flow/integrations/agent-plugin/skills/kilasflow-scheduled-workflows
```

In Claude Code the plugin also connects: skip the command above, type
`/plugin configure kilas-flow@kilaslab` and fill in the address and the key.

## 3. Ask for something

> Every day at 9 in Jakarta, get today's quote from our API and post it to our channel.
> Build it in KilasFlow and test it.

The agent looks up the nodes, saves the workflow, runs it and reads what each step did.
It then gives you a link to the workflow. Three things are yours to do there:

- **Add the credentials.** The agent can use the ones you have saved, but can't read or
  add any.
- **Switch it on.** Until then its schedule doesn't start it. To let the agent do this
  for the workflows it makes itself, tick **Switch on the workflows it makes itself** when
  you make its key. It may then also try them on
  [staging](/concepts/api-endpoints/#staging), promote them and go back. Yours stay out of
  its reach, and only you can let staging share a credential or data table that the
  workflow uses live.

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
once. So does disabling the account that allowed it, or changing its password. An app that you
connect again counts as a new one, and can't switch on what it made before.

If a proxy in front forwards only some paths, let `/oauth/` and `/.well-known/` through too.

KilasFlow limits how often a stranger may ask to connect. Behind a proxy it sees all of them
at one address, so one who asks without end can hold up others who aren't signed in yet. Let
the proxy count each address too. In nginx, with the `proxy_` lines of your `location /`:

```nginx title="nginx"
limit_req_zone $binary_remote_addr zone=connect:10m rate=10r/m;

server {
	location ~ ^/oauth/(authorize|register)$ {
		limit_req zone=connect burst=10 nodelay;
		limit_req_status 429;
		proxy_pass http://127.0.0.1:8080;
	}
}
```

## What the agent can and can't do

| It can | It can't |
| --- | --- |
| Read, make and change workflows in your workspace | Switch your workflows on or off, or delete one |
| Run a workflow and read the results | Read a saved credential, or save one |
| Use your saved credentials in a workflow | Use Execute Command or a coding agent node |
| Bring in an n8n workflow, and make a REST API of a data table | Make a key for that API, or a data table and its columns |
| Read your data tables, when you tick that for the key | Read them through an app that signed in |

What the agent reads goes to its model, and that includes the data in your runs, such as
customers' messages. A workflow it builds can send a credential to the hosts you allow
for it, and the agent sees what they answer.
The [privacy page](/privacy/) says where the plugin sends your data.

A run is real: a step that sends a message sends it. Untick **Run workflows** for the key,
or when an app asks, if you want to run things yourself. [All the scopes](/operate/tenants/#scoped-api-keys)
has the rest.

`/mcp` answers only a key with scopes or an app that signed in, and only on a server that asks
people to sign in.
`KILASFLOW_MCP_ENABLED=false` turns it off. If your proxy limits who can reach `/api`,
do the same for `/mcp`.

A coding agent that works in a repository can also use the command line and its skills.
See [Build with a coding agent](/guides/build-with-a-coding-agent/).
