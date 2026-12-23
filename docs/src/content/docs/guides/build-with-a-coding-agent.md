---
title: Build workflows with a coding agent
description: Let Claude Code, Cursor, Codex, OpenCode or another MCP client create, run and debug KilasFlow workflows, with a key that limits what it may do.
---

A coding agent can do what you do in the editor: look up a node, write a workflow,
run it, read what each step did and correct it. You find the result in the editor
like any other workflow, with each save in its history.

This is about an agent that builds workflows from outside. To start Claude Code or
OpenCode as a step *inside* a workflow, use the [Coding Agent
node](/guides/coding-agent/).

The `kilasflow` binary that runs the server also holds what the agent needs: a
**command line** that answers in JSON, an **MCP server** with the same commands as
tools, and **skills**, the instructions an agent loads for a job such as writing an
expression or reading a failed run.

## Set it up

### 1. Put the binary where the agent works

That need not be where the server runs. In a checkout, with Go installed:

```sh
go build -o kilasflow ./cmd/kilasflow
sudo mv kilasflow /usr/local/bin/
```

### 2. Give it a key

Skip this while sign-in is off: the server then takes every call, and scopes don't
apply. The commands look for it at `http://127.0.0.1:8080`, or where `KILASFLOW_URL`
says.

With sign-in on, make a key under **Settings**, **API keys**. It can do everything in
your workspace, so use it once, to make a smaller one for the agent:

```sh
export KILASFLOW_URL=http://localhost:8080
kilasflow auth login --url "$KILASFLOW_URL" --token -   # paste the key, Enter, Ctrl-D
kilasflow api-key create --label "coding agent" --yes --quiet \
  --scope workflow:read --scope workflow:write --scope workflow:run \
  | kilasflow auth login --url "$KILASFLOW_URL" --token -
kilasflow auth whoami   # the label and the three scopes
```

Then revoke the first key in **Settings**. The address and the agent's key are now in
`~/.config/kilasflow/config.toml`, readable only by you, so no client configuration
needs them. [Other ways to pass them](/reference/cli/#configuration-and-token-handling)
exist. Add `--scope datastore:read` or `datastore:write` for data tables, or
`--workflow <id>` to confine the key to one workflow.

### 3. Install the skills

In your project, and again after each upgrade:

```sh
kilasflow skills install                   # .agents/skills: Codex, Cursor, OpenCode
kilasflow skills install --target claude   # .claude/skills: Claude Code
```

[`kilasflow skills`](/reference/cli/#kilasflow-skills) has the other targets. An agent
with a terminal can start now. The next step is for clients that work with tools.

### 4. Connect the MCP server

Over **stdio**, the client starts the server itself. Put this in `.mcp.json` in the
project for Claude Code, or in `.cursor/mcp.json` for Cursor. Any other client needs
the same command and arguments in its own format.

```json
{
  "mcpServers": {
    "kilasflow": { "command": "kilasflow", "args": ["mcp", "serve"] }
  }
}
```

Over **HTTP**, you start the server, and clients connect with a token of its own:

```sh
export KILASFLOW_MCP_TOKEN="$(openssl rand -hex 32)"
kilasflow mcp serve --http 8765   # runs until you stop it
```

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

This is Claude Code's format, which reads the token from the environment you start it
in. Whoever holds the token acts with the agent's key. The server listens on this
machine only, and its tools take no file paths: [Over
HTTP](/reference/cli/#over-http---http) says how to change both.

## Try it

> Build a KilasFlow workflow that takes a POST with a quantity and a price and answers
> with the total. Test it with 3 and 4, and check the output of each node.

The agent looks around (`kilasflow context`), reads what a node takes (`node
describe`), checks its draft (`workflow validate`) and saves it (`workflow create`). It
runs the test order (`run --wait`) and reads each node's input, output and error (`exec
get`). If the total is wrong, it tries an expression on that run (`debug eval`), saves
the correction (`workflow update`) and runs again. The tools have the same names with
underscores, such as `workflow_create`.

Ask for the output, not only the status: a path that does not exist gives an empty
total in a run that **succeeded**. Then look the workflow over in the editor, and switch
it on there. The key you made cannot.

## What holds it back

- **`--yes` and `confirm: true`.** Commands that publish, delete, import or store a
  secret stop with `confirmation_required` until they are called with `--yes`, or with
  `confirm: true` as a tool. The skills tell the agent to pass it only when you ask for
  that step. It is a brake, not a lock. [Every guarded
  command](/reference/cli/#guardrails).
- **The key's scopes are the lock.** A key with scopes cannot activate, publish, import
  or delete workflows, save credentials or make keys, whatever the agent passes: it gets
  `scope_denied`. It can attach the credentials you saved, and never sees what is in
  them. One that could be sent to any host, such as a bearer token, it can attach only
  after you fill in its **Allowed hosts**. See [all the
  scopes](/operate/tenants/#scoped-api-keys).
- **Runs are real.** With `workflow:run`, a node that sends a message sends it. Leave
  that scope out to run things yourself, or give the agent a server of its own.

## Use the same tools from a workflow

An AI Agent *in* KilasFlow can have them too, for example to report on failed runs.
Start `mcp serve --http` on KilasFlow's machine and connect an **MCP Client Tool** to the
agent. Set **Server URL** to `http://127.0.0.1:8765/mcp`, attach an **HTTP Bearer Auth**
credential with the token, and name only what it needs in **Tools to expose**, such as
`exec_list,exec_get`. KilasFlow refuses to call its own machine until you start it with
`KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=127.0.0.1:8765`.

For the other direction, workflows that an agent calls, see [Tools for your AI
agent](/guides/agent-tools/) and the [MCP Server
Trigger](/concepts/webhooks/#mcp-server-trigger).
