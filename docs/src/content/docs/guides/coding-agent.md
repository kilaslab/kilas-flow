---
title: Coding Agent (Claude Code and OpenCode)
description: Give Claude Code or OpenCode a task in a folder from a workflow, on the server's own machine or in a container beside it, and what keeps it there.
---

The **Coding Agent** node (`kilasflow.codingAgent`) starts
[Claude Code](https://code.claude.com/docs/) or
[OpenCode](https://opencode.ai/) without a screen, gives it a task and a folder,
and goes on with its answer, the files it changed and what it cost.

It is the one node that runs somebody else's program on a machine, so it is off
until the server's operator switches it on, and it is not in the node picker
before then.

:::caution[Before you switch it on]
An agent does what it reads. Text in an item, a web page or a file of the folder
can tell it to do something else, and no setting changes that. What this page
describes bounds what it *can* do then. Switch it on for people you trust to
write workflows, preferably on a machine or in a container set aside for it.
:::

## Switch it on

| | `host` | `runner` |
| --- | --- | --- |
| Where agents run | on KilasFlow's own machine, as its user | in another container, or on another machine |
| Good for | a VM of your own, one team | everything else, and the only way with the published image |
| Set up | install the agents, one setting | one more container and a shared secret |

KilasFlow ships neither agent. Each is installed from its maker, under its
maker's terms.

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

Restart the server. Its log says which agents it found and what confines them.
A machine that cannot confine an agent refuses to start with a message saying so.

Give this to a machine that holds little else. The server's user must not be able
to reach a Docker socket, and must not be root's equal in any other way.

### In a container

From a checkout, beside the server's own Compose file:

```sh
echo "KILASFLOW_CODINGAGENT_RUNNER_TOKEN=$(openssl rand -hex 32)" >> .env
docker compose -f compose.yaml -f compose.agent-runner.yaml up -d --build
```

This builds an image with the KilasFlow binary, git and both agents, and starts
it as `kilasflow agent-runner`. It has no published port, no database, no
encryption key and no Docker socket. To give agents your project's toolchain,
build an image `FROM kilasflow-agent-runner:local` and install it under `/usr`.

On another machine, run the binary itself there, with `codingagent` settings of
its own and the same token in its environment:

```sh
KILASFLOW_CODINGAGENT_RUNNER_TOKEN=… KILASFLOW_CODINGAGENT_RUNNER_LISTEN=0.0.0.0:8090 kilasflow agent-runner
```

and on the server set `codingagent.mode: runner` and `codingagent.runner_url`.
The two speak plain HTTP, and a run carries an API key, so an address outside a
private network has to be `https`: put a proxy with a certificate in front.

### The settings that matter most

| Setting | Default | |
| --- | --- | --- |
| `codingagent.max_permission` | `edit` | The most a node may allow its agent. Raise it to `commands` or `full` for agents that run tests. |
| `codingagent.tenants` | the default tenant | Which tenants may use the node; `["*"]` is all of them. |
| `codingagent.max_turns`, `max_budget_usd`, `timeout` | 50, $5, 15 minutes | Ceilings for one run. A node can ask for less. |
| `codingagent.max_concurrent` | 2 | Agents at once. The others wait, on their workflow's time. |
| `codingagent.network` | `false` | Lets the commands an agent runs reach the internet, under the `outbound` rules. |

With a runner, both ends hold a run to their own settings, so set the ceilings on
both. The rest are in the
[configuration reference](/operate/configuration-reference/#codingagent).

## Use it

| Field | |
| --- | --- |
| **Agent** | Claude Code or OpenCode. |
| **Prompt** | The task. An expression works, and the node runs once for each item. |
| **Credential** | An API key: Anthropic for Claude Code; Anthropic, OpenAI (or anything that speaks its chat completions) or OpenRouter for OpenCode. |
| **Model** | A model of that provider's. OpenCode needs one. |
| **Folder** | Where it works, inside the workspace's own directory. Made when missing and kept between runs. |
| **Permission** | See below. It cannot be an expression, so an item cannot raise it. |
| **Continue Session** | The `sessionId` of an earlier run, to go on with that conversation. |
| **Options** | Standing instructions, a public repository to clone into an empty folder, a JSON Schema for the answer (Claude Code), and limits: 20 turns, $1 and 10 minutes unless you say otherwise. |

| Permission | The agent may |
| --- | --- |
| Read files | read and search the folder |
| Edit files | also create, change and delete files in it |
| Edit files and run listed commands | also run the commands you list, one to a line. `npm test` allows exactly that; `go test *` allows any arguments |
| Edit files and run any command | also run anything |

A listed test or build command runs code that the agent can edit, so allowing
one is allowing any program, inside the same walls. Claude Code also takes its
own harmless commands, such as `ls` and `mkdir` in the folder, as allowed at
that level.

The node returns, for each item:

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

`costUsd` is the agent's own estimate at list prices, and `null` where it knows
none. `structured` is there when you gave a schema. What the agent did, step by
step, is in the node's **Console** tab, live and afterwards. All of it is the
agent's word: a hostile file can shape the text, so check what matters another
way, such as running the tests in a node of their own.

A workflow has a time limit of its own, two minutes unless its settings or
`execution.default_timeout` say more. Raise it for work that takes longer, or it
ends the agent first.

Neither agent reads the folder's `CLAUDE.md` or `AGENTS.md` by itself here, nor
its hooks, plugins, skills and MCP servers, since whoever writes to the folder
would be giving orders. To have it follow such a file, say so in the prompt:
*Read CLAUDE.md first.* OpenCode runs plugins that a folder configures whatever
it is told, so a folder with an `opencode.json` or `.opencode` is refused below
the last permission.

### An example

[`examples/workflows/coding-agent-review.json`](https://github.com/kilaslab/kilas-flow/blob/main/examples/workflows/coding-agent-review.json)
clones a public repository once, has the agent review it read only, and turns its
findings into items. Create it with the CLI, or over MCP, then open it, choose
your key on the node and run it:

```sh
kilasflow workflow create --file examples/workflows/coding-agent-review.json
kilasflow node describe kilasflow.codingAgent   # every field, for an agent that writes workflows
```

## Why an API key and not a subscription

Anthropic does not let other products offer a Claude.ai sign-in or its limits,
so the node takes an API key and nothing else. Use your own, or let each
customer bring theirs. Claude Code is Anthropic's software under
[its commercial terms](https://code.claude.com/docs/en/legal-and-compliance);
OpenCode is MIT licensed. KilasFlow is affiliated with neither.

## What keeps an agent in its place

- **Its folder.** The kernel ([landlock](https://docs.kernel.org/userspace-api/landlock.html))
  confines the agent and everything it starts to the folder, a home and scratch
  directory of the run's own, and the system's programs. KilasFlow's data,
  settings and other tenants' folders are not readable, also to an agent with
  every command.
- **No secrets.** The agent never has the API key. It gets a token for a proxy
  on the loopback interface, which adds the key, passes on model calls alone and
  ends with the run. The server's environment is not passed on.
- **The network.** Only TCP sockets can be opened, and on a machine that gives a
  process a network of its own nothing is there but the run's proxies. Other
  addresses, private ones above all, go through the
  [outbound rules](/concepts/safety-boundaries/#outbound-http).
- **Its time.** A time limit, a cancel, a stopping server or a dying one ends the
  agent and everything it started, whatever process group or session it moved to.
- **Its cost.** Turns, model calls and estimated cost have ceilings.
- **Who.** An embed session and a scoped API key can neither place the node nor
  run a workflow that has it.

A run that the server died in is refused when the execution is picked up again,
and items that were finished keep their result, so nothing is done or paid for
twice unseen. (A sub-workflow is a new execution, and is not recognised.)

### What does not

- **`codingagent.confine: false`** takes all of this away: an agent with commands
  can then do what the server's user can.
- **In a container** started with Docker's own seccomp profile, a process cannot
  be given a network of its own. The agent's commands can then still open a TCP
  connection to any address on the one port number of the run's own proxy, which
  is random for each run. Whoever controls both the prompt and a server that
  listens on every port can carry the folder's contents out that way. A firewall
  around the container closes it.
- **On Linux before 6.7** a runner in such a container cannot limit TCP at all.
- **Disk and memory** are bounded by the machine: put the workspace on a volume
  with a quota, and give the container a memory limit, as the Compose file does.
- **What it writes.** A changed `package.json` or git hook runs when *you* next
  use the folder outside KilasFlow. Look at `changedFiles` first.

## Keeping house

Folders are in `codingagent.workspace_root/<tenant>/` and stay until somebody
deletes them. Conversations are deleted after a week without use
(`codingagent.session_retention`). Deleting a tenant ends its runs and deletes
both; see [tenant deletion](/operate/tenant-deletion/).

With separate `api` and `worker` processes in mode `host`, agents run on the
workers, so the two directories have to be shared storage between them, or use a
runner.

## Not yet

Runs have been tested with both real programs against a scripted model. Pushing
to git, private repositories and Windows are not supported: have the agent leave
its work in the folder, and push it with a step you wrote.
