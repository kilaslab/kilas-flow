---
title: Build workflows with a coding agent
description: Let Claude Code, Cursor, Codex, OpenCode or another MCP client create, run and debug KilasFlow workflows, with a key that limits what it may do.
---

A coding agent can write a workflow, run it, read what each step did and correct it. You
find the result in the editor, with each save in its history.

To start Claude Code or OpenCode as a step *inside* a workflow, use the [Coding Agent
node](/guides/coding-agent/).

The server also answers agents itself, with nothing to install: see [Connect your AI
agent](/guides/connect-an-ai-agent/). This page is for an agent that also works with
files and a terminal.

## Set it up

### 1. Put the binary where the agent works

The `kilasflow` binary has a command line that answers in JSON, an MCP server with the
same commands as tools, and skills that teach an agent how to use them. It need not be
where the server runs. In a checkout, with Go installed:

```sh
go build -o kilasflow ./cmd/kilasflow
sudo mv kilasflow /usr/local/bin/
```

### 2. Give it a key

Make a key under **Settings**, **API keys**. That key can do everything in your
workspace, so use it once, to make a smaller one for the agent:

```sh
export KILASFLOW_URL=http://localhost:8080
kilasflow auth login --url "$KILASFLOW_URL" --token -   # paste the key, Enter, Ctrl-D
kilasflow api-key create --label "coding agent" --yes --quiet \
  --scope workflow:read --scope workflow:write --scope workflow:run \
  | kilasflow auth login --url "$KILASFLOW_URL" --token -
kilasflow auth whoami   # the label and the three scopes
```

Then revoke the first key in **Settings**. The agent's key is now in
`~/.config/kilasflow/config.toml`, readable only by you. There are [other ways to pass
it](/reference/cli/#configuration-and-token-handling).

Add `--scope datastore:read` or `datastore:write` for data tables, or `--workflow <id>`
to limit the key to one workflow.

Skip this step on a server that asks nobody to sign in. It takes every call, so no scope
holds the agent back. The commands look for it at `http://127.0.0.1:8080`, or at
`KILASFLOW_URL`.

### 3. Install the skills

In your project, and again after each upgrade:

```sh
kilasflow skills install                   # .agents/skills: Codex, Cursor, OpenCode
kilasflow skills install --target claude   # .claude/skills: Claude Code
```

[`kilasflow skills`](/reference/cli/#kilasflow-skills) has the other targets. An agent
with a terminal can start now.

### 4. Connect the MCP server

This is for clients that work with tools. Put this in `.mcp.json` in the project for
Claude Code, or in `.cursor/mcp.json` for Cursor. Other clients need the same command
and arguments in their own format.

```json
{
  "mcpServers": {
    "kilasflow": { "command": "kilasflow", "args": ["mcp", "serve"] }
  }
}
```

To connect over HTTP instead, start the server with a token of its own:

```sh
export KILASFLOW_MCP_TOKEN="$(openssl rand -hex 32)"
kilasflow mcp serve --http 8765   # runs until you stop it
```

This is Claude Code's format. It reads the token from the environment you start it in:

```json
{
  "mcpServers": {
    "kilasflow": {
      "type": "http",
      "url": "http://127.0.0.1:8765/mcp",
      "headers": { "Authorization": "Bearer ${KILASFLOW_MCP_TOKEN}" }
    }
  }
}
```

Whoever holds the token acts with the agent's key. The server listens on this machine
only, and its tools take no file paths. [Over HTTP](/reference/cli/#over-http---http)
says how to change both.

## Try it

> Build a KilasFlow workflow that takes a POST with a quantity and a price and answers with the total. Test it with 3 and 4, and check the
> output of each node.

| What the agent does | Command |
| --- | --- |
| Looks around | `kilasflow context` |
| Reads what a node takes | `node describe` |
| Checks its draft, and saves it | `workflow validate`, `workflow create` |
| Runs it, and reads each node's input, output and error | `run --wait`, `exec get` |
| Tries an expression on that run, and saves the correction | `debug eval`, `workflow update` |

The tools have the same names with underscores, such as `workflow_create`.

For a common job, tell it to start from a [template](/templates/). Programs find them in
[templates.json](https://kilaslab.github.io/kilas-flow/templates.json).

Ask for the output, not only the status. A path that does not exist gives an empty total
in a run that **succeeded**. Then look the workflow over in the editor and switch it on
there. The agent can only do that with `workflow:activate` in its key, and only for
workflows it made.

## What holds it back

- **The key's scopes.** A key with scopes cannot publish, import or delete workflows, save
  credentials or make keys: it gets `scope_denied`. It can attach your saved credentials and never sees what is in them. One that could be sent to any host,
  such as a bearer token, needs its **Allowed hosts** filled in first. See [all the
  scopes](/operate/tenants/#scoped-api-keys).
- **`--yes` and `confirm: true`.** Commands that publish, delete, import or store a
  secret stop with `confirmation_required` without it. The skills tell the agent to pass
  it only when you ask for that step, but an agent can ignore that. See [every guarded
  command](/reference/cli/#guardrails).
- **Runs are real.** With `workflow:run`, a node that sends a message sends it. Leave
  that scope out to run things yourself, or give the agent a server of its own.

## Use the same tools from a workflow

An AI Agent in KilasFlow can have these tools too, for example to report on failed runs:

1. Run `mcp serve --http` on KilasFlow's machine.
2. Start KilasFlow with `KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=127.0.0.1:8765`,
   or it refuses to call its own machine.
3. Connect an **MCP Client Tool** to the agent. Set **Server URL** to
   `http://127.0.0.1:8765/mcp`, and attach an **HTTP Bearer Auth** credential with the
   token.
4. In **Tools to expose**, name only what it needs, such as `exec_list,exec_get`.

For workflows that an agent calls, see [Tools for your AI agent](/guides/agent-tools/).
