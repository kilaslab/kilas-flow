---
title: Connect your AI agent
description: Let an AI agent such as Claude Code, Hermes or OpenClaw build KilasFlow workflows for the jobs it would otherwise repeat, with a key that limits what it may do.
---

An agent that posts at nine every morning spends a model call on it every morning. With
KilasFlow it builds the workflow once. The server then runs it on schedule, tries again
when a step fails, and keeps a history you can open.

Leave a job with the agent when it needs judgement each time, such as answering your
mail. If your agent has a scheduler of its own, a single command or reminder is fine
there too.

## 1. Make a key for the agent

Make a key under **Settings**, **API keys**. It can do everything in your workspace, so
use it once, to make a smaller one:

```sh
curl https://flows.example.com/api/v1/api-keys \
  -H "Authorization: Bearer $YOUR_KEY" -H "Content-Type: application/json" \
  -d '{"label": "My agent", "scopes": ["workflow:read", "workflow:write", "workflow:run"]}'
```

The answer's `token` is the agent's key, shown this once. Revoke the first key in
**Settings**.

## 2. Give the agent the address

It is your server's address with `/mcp` after it, and the key goes in the
`Authorization` header. For Claude Code:

```sh
claude mcp add --transport http kilasflow https://flows.example.com/mcp \
  --header "Authorization: Bearer $AGENT_KEY"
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
  for the workflows it makes itself, add `workflow:activate` to the scopes of its key.
  Yours stay out of its reach.

## What the agent can and can't do

| It can | It can't |
| --- | --- |
| Read, make and change workflows in your workspace | Switch your workflows on or off, or delete one |
| Run a workflow and read the results | Read a saved credential, or save one |
| Use your saved credentials in a workflow | Use Execute Command or a coding agent node |

What the agent reads goes to its model, and that includes the data in your runs, such as
customers' messages. A workflow it builds can send a credential to the hosts you allow
for it, and the agent sees what they answer.

A run is real: a step that sends a message sends it. Leave `workflow:run` out of the key
if you want to run things yourself. [All the scopes](/operate/tenants/#scoped-api-keys)
has the rest.

`/mcp` answers only a key with scopes, and only on a server that asks people to sign in.
`KILASFLOW_MCP_ENABLED=false` turns it off. If your proxy limits who can reach `/api`,
do the same for `/mcp`.

A coding agent that works in a repository can also use the command line and its skills.
See [Build with a coding agent](/guides/build-with-a-coding-agent/).
