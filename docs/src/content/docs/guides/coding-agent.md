---
title: Coding Agent (Claude Code and OpenCode)
description: Give Claude Code or OpenCode a task in a folder from a workflow, on the server's machine or in a container beside it.
---

The **Coding Agent** node (`kilasflow.codingAgent`) gives [Claude
Code](https://code.claude.com/docs/) or [OpenCode](https://opencode.ai/) a task and a
folder. It goes on with the agent's answer, the files it changed and what it cost.

The node is off, and not in the node picker, until the server's operator switches it on.

:::caution[Before you switch it on]
An agent does what it reads. Text in an item, a web page or a file of the folder can
tell it to do something else, and no setting changes that. The settings only [limit what
it can do](#what-keeps-an-agent-in-its-place) then. Switch it on for people you trust to
write workflows, preferably on a machine or in a container set aside for it.
:::

## Switch it on

Agents run in one of two places. KilasFlow ships neither agent. You or the container's
build install it from its maker, under its maker's terms.

### In a container

This is the way for the published image. From a checkout, beside the server's own
Compose file:

```sh
echo "KILASFLOW_CODINGAGENT_RUNNER_TOKEN=$(openssl rand -hex 32)" >> .env
docker compose -f compose.yaml -f compose.agent-runner.yaml up -d --build
```

The `agent-runner` container has git, Python 3, Node.js and both agents. It has no
published port, no database, no encryption key and no Docker socket. To add your
project's tools, build an image `FROM kilasflow-agent-runner:local` and install them
under `/usr`.

To run it on another machine, [install the agents](#on-this-machine) there. Then start
the KilasFlow binary with the same token and `codingagent` settings of its own:

```sh
KILASFLOW_CODINGAGENT_RUNNER_TOKEN=… KILASFLOW_CODINGAGENT_RUNNER_LISTEN=0.0.0.0:8090 kilasflow agent-runner
```

On the server, set `codingagent.mode: runner` and `codingagent.runner_url`. The two
speak plain HTTP and send an API key, so an address outside a private network has to be
`https`. Put a proxy with a certificate in front.

### On this machine

For a server you run from the binary, on Linux 6.2 or newer:

```sh
npm install -g @anthropic-ai/claude-code   # and / or opencode-ai
```

```yaml
# config.yaml
codingagent:
  mode: host
```

Restart the server. Its log says which agents it found. A machine that cannot confine an
agent refuses to start, and says why.

Use a machine that holds little else. The server's user must not be root, must not be
able to reach a Docker socket, and must not have any other way to root's rights.

### Settings

| Setting | Default | What it does |
| --- | --- | --- |
| `codingagent.max_permission` | `edit` | The most a node may allow its agent. Raise it to `commands` or `full` for agents that run tests. A node that asks for more is refused when it is saved, and one that is active already fails its runs. |
| `codingagent.tenants` | the default tenant | Which tenants may use the node. `["*"]` is all of them. |
| `codingagent.max_turns`, `max_budget_usd`, `timeout` | 50, $5, 15 minutes | Limits for one run. A node can ask for less. |
| `codingagent.max_concurrent` | 2 | Agents at once. The others wait, on their workflow's time. |
| `codingagent.network` | `false` | Lets an agent's commands reach the internet, under the `outbound` rules. |

With a runner, set the limits on both ends. The [configuration
reference](/operate/configuration-reference/#codingagent) has the rest.

## Use it

| Field | What it takes |
| --- | --- |
| **Agent** | Claude Code or OpenCode |
| **Prompt** | The task. The node runs once for each item. |
| **Sign in with** | An API key, or the [subscription](#your-own-subscription) on the server |
| **Credential** | Anthropic for Claude Code. Anthropic, OpenAI (or anything that speaks its chat completions) or OpenRouter for OpenCode. |
| **Model** | A model of that provider. OpenCode needs one. |
| **Folder** | Where it works, inside the workspace's own directory. It is made when missing and kept between runs. |
| **Permission** | See the next table. It cannot be an expression. |
| **Continue session** | The `sessionId` of an earlier run, to go on with it. A connected memory does this for you. |
| **Options** | Standing instructions, a public repository to clone into an empty folder, a JSON Schema for the answer, and limits: 20 turns, $1 and 10 minutes unless you change them |

| Permission | The agent may |
| --- | --- |
| Read files | Read and search the folder |
| Edit files | Also create, change and delete files in it |
| Edit files and run listed commands | Also run the commands you list, one to a line. `npm test` allows exactly that, and `go test *` any arguments. Claude Code also runs harmless ones such as `ls` and `mkdir`. |
| Edit files and run any command | Also run anything |

A listed test or build command runs code that the agent can edit. So allowing one allows
any program.

For each item, the node returns:

```json
{
  "agent": "claudeCode",
  "text": "The discount was taken off before the quantity. I moved it, and the 14 tests pass.",
  "structured": null,
  "sessionId": "cas_5d0c…",
  "model": "claude-sonnet-5-6",
  "turns": 4,
  "usage": { "inputTokens": 5210, "outputTokens": 640, "cacheReadTokens": 18230, "cacheWriteTokens": 0 },
  "costUsd": 0.0312,
  "durationMs": 48210,
  "changedFiles": [{ "path": "src/cart.js", "change": "modified" }]
}
```

`costUsd` is an estimate at list prices, or `null`. `structured` is there when you gave
a schema, and `notes` when something about the setup matters. The **Console** tab shows
what the agent did, live and afterwards.

- **Check what matters yourself**, for example with tests in a node of their own. A
  hostile file can shape the agent's text.
- **Raise the workflow's time limit** for longer work. It is two minutes unless its
  settings or `execution.default_timeout` say more, and it ends the agent.
- **`CLAUDE.md` and `AGENTS.md` are not read by themselves**, nor are the folder's
  hooks, plugins, skills and MCP servers. To use such a file, write *Read CLAUDE.md
  first* in the prompt.
- **A folder with an `opencode.json` or `.opencode`** is refused for OpenCode below the
  last permission.
- **Git push, private repositories and Windows** are not supported. Let the agent leave
  its work in the folder, and push it with a step of your own.
- **No real model has been tested yet.** Both programs were tested with a scripted one.

### Examples

[`coding-agent-review.json`](https://github.com/kilaslab/kilas-flow/blob/main/examples/workflows/coding-agent-review.json)
clones a public repository, has the agent review it read-only, and turns its findings
into items. Create it, choose your key on the node and run it:

```sh
kilasflow workflow create --file examples/workflows/coding-agent-review.json
kilasflow node describe kilasflow.codingAgent   # every field, for an agent that writes workflows
```

[`coding-agent-chat.json`](https://github.com/kilaslab/kilas-flow/blob/main/examples/workflows/coding-agent-chat.json)
works from a chat. Each message is a task, and the agent goes on where it was. It has
**When chat message received**, the **Prompt** `{{ $json.chatInput }}`, and a Simple
Memory.

:::caution[Before you make such a chat public]
Whoever opens it gives an agent on your machine its orders and spends your key. Ask for
a sign-in on the trigger and keep the permission narrow. The visitor is sent the whole
last item, with the cost, the session and the file names. So end the workflow on a Set
node that makes `output` from `{{ $json.text }}`, with **Input fields to include** at
**No input fields**.
:::

A public chat waits ten minutes for its answer, so keep the node's time limit under
that.

## Memory

Connect Simple Memory, or Postgres or Redis Chat Memory. Runs with the same session key
are then one conversation, as for the AI Agent. The agent goes on with its own session,
which holds what it read and did. If the memory was cleared or the session has expired,
it starts a new one from what the memory holds. A run that fails is not remembered.

A session belongs to one workflow, one agent and one folder.

## Tools

Connect any tool that fits the AI Agent, except **Human Review**. The agent can call
them at every permission, so a tool that sends mail does so also for an agent that may
only read files.

A call runs in the KilasFlow server, with the tool's own credential, which the agent
never sees. Each call is in the node's AI log.

An AI Agent can hand over coding too, with a Workflow Tool that points at a workflow
with a Coding Agent in it.

## An answer in a shape

Connect a **Structured Output Parser**, or write a JSON Schema into **Options → Output
schema**. The answer comes as `structured`. If it does not fit, the agent gets it back
with what was wrong, twice unless the parser says otherwise. Then the node fails.

## Skills

A [skill](https://agentskills.io/) is a folder with a `SKILL.md`, whose instructions the
agent loads when it needs them. Connect one **Agent Skill** node for each. Write the
`SKILL.md` in the node, or name a public `https` git repository, the folder and a
commit. Up to 1000 files and 20 MiB come along.

Read a skill before you connect it: it tells a program what to do. The agent gets only
the connected skills, and of their front matter only the name and description count.

To run a skill's scripts:

- **Allow the command.** With listed commands, list the interpreter, such as
  `python3 *`.
- **Have the interpreter.** The runner has Python 3 and Node.js. On your own machine it
  has to be under `/usr`.
- **Install its packages** on the machine or in your own runner image. `pip install`
  fails with the network closed, which is the default.

## Your own subscription

On a server that is yours alone, an agent can use the subscription you have: **Claude**
for Claude Code, **ChatGPT** or **GitHub Copilot** for OpenCode. You sign in once, with
the agent's own program, on the machine that runs it. KilasFlow does not store the
sign-in in its database.

Name the one workspace that may use it. A new server's is `default`:

```yaml
# config.yaml
codingagent:
  mode: host
  subscription_tenant: default
```

Then sign in as the user the server runs as, to the folder `codingagent.login_root` and
not to your own `~/.claude`:

```sh
# Claude Code
CLAUDE_CONFIG_DIR=./data/agents/login/claude claude auth login
# OpenCode: choose OpenAI (ChatGPT) or GitHub Copilot
XDG_DATA_HOME=./data/agents/login opencode auth login
```

`claude setup-token` prints a token that lasts a year. To use it instead, put it in the
server's environment as `CLAUDE_CODE_OAUTH_TOKEN`, not in `config.yaml`.

With the [runner container](#in-a-container), sign in inside the container, or put
`CLAUDE_CODE_OAUTH_TOKEN` in `.env`:

```sh
echo "KILASFLOW_CODINGAGENT_SUBSCRIPTION_TENANT=default" >> .env
docker compose -f compose.yaml -f compose.agent-runner.yaml up -d
docker compose -f compose.yaml -f compose.agent-runner.yaml exec -it agent-runner \
  env CLAUDE_CONFIG_DIR=/data/login/claude claude auth login
docker compose -f compose.yaml -f compose.agent-runner.yaml exec -it agent-runner \
  env HOME=/tmp XDG_DATA_HOME=/data/login opencode auth login
```

On the node, set **Sign in with** to *Subscription on the server*. The log says at the
start which subscriptions it found.

- **It is for one person.** It is refused once a second person can sign in to that
  workspace, and in every other one. [Anthropic's
  terms](https://code.claude.com/docs/en/legal-and-compliance) have each person use
  their own. For customers or colleagues, use API keys.
- **The agent can reach its own sign-in**, and a command it runs could read it. So a run
  stops at *Edit files* unless you raise `codingagent.subscription_max_permission`. It
  also needs `codingagent.confine`, and reaches only its maker's addresses.
- **On a Mac or on Windows**, whose kernels cannot confine an agent, a laptop that is
  yours alone can still use it: set `codingagent.confine: false` and
  `codingagent.subscription_unconfined: true`. The agent is then not kept to its folder,
  and the server warns at every start.
- **OpenCode refuses a folder with a link that leads out of it**, and cannot use a
  Claude subscription, which Anthropic does not allow.
- **Limits are your plan's.** `costUsd` is then only an estimate.

## What keeps an agent in its place

- **Its folder.** The kernel
  ([landlock](https://docs.kernel.org/userspace-api/landlock.html)) keeps the agent and
  everything it starts to the folder, a home and scratch directory of its own, and the
  system's programs. It cannot read KilasFlow's data or settings, or another tenant's
  folder. It cannot signal another process.
- **No secrets.** The agent never has the API key. A proxy adds it, passes on model
  calls only, and ends with the run. A [subscription](#your-own-subscription) is the
  exception.
- **The network.** Its commands reach nothing unless `codingagent.network` is on, and
  then only what the [outbound rules](/concepts/safety-boundaries/#outbound-http) allow.
- **Time and cost.** The limits end the agent and everything it started, and so do a
  cancel and a server that stops.
- **Who.** An embed session and a scoped API key can neither place the node nor run a
  workflow that has it.
- **No repeat.** If the server dies during a run, the run is refused when it is picked
  up again. A sub-workflow is not recognised, and can run twice.

### What does not

- **`codingagent.confine: false`** takes all of this away. An agent with commands can
  then do what the server's user can.
- **Docker's own seccomp profile** gives the agent no network of its own. Its commands
  can then open a TCP connection to any address, on the one random port of the run's
  proxy. Whoever controls the prompt and a server that listens on every port can carry
  the folder's contents out. A firewall around the container closes this.
- **Linux before 6.7**, in such a container, cannot limit TCP at all.
- **What it says over `https`** is its own. The outbound rules check which address a
  command connects to, and cannot see the `Host` header or anything else inside. An
  internal service on port 443 that you opened to workflows must guard itself.
- **Names, sizes and dates** of any file the server's user can reach are visible to the
  agent, but not what is in them.
- **Disk and memory** have no limit of their own. Put the workspace on a volume with a
  quota, and give the container a memory limit, as the Compose file does.
- **What it writes** can run later. A changed `package.json` or git hook runs when *you*
  next use the folder outside KilasFlow, so look at `changedFiles` first. It names a
  repository's own settings and hooks, but nothing in `node_modules`, `.venv` or
  `__pycache__`.

An agent cannot open a terminal, has no `/dev/shm`, and cannot set extended attributes.
In a container without user namespaces it has no System V shared memory, which
PostgreSQL needs to start.

## Folders and sessions

Folders are in `codingagent.workspace_root/<tenant>/` and stay until somebody deletes
them. Conversations are deleted after a week without use
(`codingagent.session_retention`). [Deleting a tenant](/operate/tenant-deletion/)
deletes both.

With separate `api` and `worker` processes in mode `host`, put
`codingagent.workspace_root` and `codingagent.state_root` on storage that they share, or
use a runner.
