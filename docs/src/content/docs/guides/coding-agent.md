---
title: Coding Agent (Claude Code and OpenCode)
description: Give Claude Code or OpenCode a task in a folder from a workflow, on the server's own machine or in a container beside it, and what keeps it there.
---

The **Coding Agent** node (`kilasflow.codingAgent`) starts
[Claude Code](https://code.claude.com/docs/) or
[OpenCode](https://opencode.ai/) without a screen, gives it a task and a folder,
and goes on with its answer, the files it changed and what it cost.

It takes what the AI Agent node takes: a [memory](#memory), the workflow's own
[tools](#tools), an [output parser](#an-answer-in-a-shape), and besides those
[skills](#skills). It runs on an API key, or on
[your own subscription](#your-own-subscription).

It gives a program that acts on what it reads a place on a machine, so it is off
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

This builds an image with the KilasFlow binary, git, Python 3, Node.js and both agents, and starts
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
| **Sign In With** | An API key, or the [subscription](#your-own-subscription) signed in to on the server. |
| **Credential** | The API key: Anthropic for Claude Code; Anthropic, OpenAI (or anything that speaks its chat completions) or OpenRouter for OpenCode. |
| **Model** | A model of that provider's. OpenCode needs one. |
| **Folder** | Where it works, inside the workspace's own directory. Made when missing and kept between runs. |
| **Permission** | See below. It cannot be an expression, so an item cannot raise it. |
| **Continue Session** | The `sessionId` of an earlier run, to go on with that conversation. A connected memory does this for you. |
| **Options** | Standing instructions, a public repository to clone into an empty folder, a JSON Schema for the answer, and limits: 20 turns, $1 and 10 minutes unless you say otherwise. |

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
none. `structured` is there when you gave a schema, and `notes` when there is
something to know about how the run was set up. What the agent did, step by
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

### From a chat

Start the workflow with **When chat message received** instead of a Manual
Trigger, set **Prompt** to the expression `{{ $json.chatInput }}`, and connect a
Simple Memory, which takes the conversation from the trigger by itself. Each
message is then one task, the agent goes on where it was, and its `text` is the
reply in the editor's **Chat** panel.
[`coding-agent-chat.json`](https://github.com/kilaslab/kilas-flow/blob/main/examples/workflows/coding-agent-chat.json)
is that workflow:

```sh
kilasflow workflow create --file examples/workflows/coding-agent-chat.json
```

A public chat waits ten minutes for its answer, so keep the node's time limit
under that. Before you make such a chat public, remember that whoever opens it
gives an agent on your machine its orders and spends your key. Ask for a sign-in
on the trigger and keep the permission narrow. The visitor is sent the whole item
of the last node, the cost, the session and the file names included, so end the
workflow on a Set node that makes `output` from `{{ $json.text }}` and has **Input
Fields to Include** at **No Input Fields**.

## Memory

Connect a memory node (Simple Memory, Postgres or Redis Chat Memory) and runs
with the same session key are one conversation, as they are for the AI Agent. Set
the key to whatever names the conversation, such as `{{ $json.sessionId }}` from
a chat.

The memory holds what was asked and answered. The agent's own session holds far
more, what it read and did, so the node goes on with that session as long as it
is still what the memory says. When it is not, because the memory was cleared or
written by another node, or the session has expired, the agent starts a new one
and is told what the memory holds. A run that fails is not remembered.

Keys are kept apart by tenant and by workflow, and a session belongs to one agent
and one folder. The memory's limit on messages bounds what a new session is told,
and not what a session that goes on has in mind.

## Tools

Connect any tool that fits the AI Agent: HTTP Request, Workflow, Data Table, Code,
MCP Client, Vector Store, AI Agent Tool and the app nodes. The one that does not
is **Human Review**: a Coding Agent cannot stop halfway to wait for a person.
Both agents can call them, at every
permission, so a tool that sends mail does so also for an agent that may only
read files.

For the length of the run the agent finds the tools on an MCP server of
KilasFlow's own, which lists the connected ones and nothing else. A call runs in
the KilasFlow server, with the credential and the
[outbound rules](/concepts/safety-boundaries/#outbound-http) it would have under
the AI Agent. The agent is told what the tool answered and never holds the
credential. With a runner, calls travel back over the connection the run was
asked on, so the runner needs no way in to the server. Each call is in the node's
AI log. MCP servers a folder configures are still ignored.

It works the other way round too: give an AI Agent a Workflow Tool that points at
a workflow with a Coding Agent in it, and it hands over the coding. A Coding Agent
can call another one this way, in a folder of its own. Two that call each other
into the folder the other is working in wait for one another until their time is
up.

## An answer in a shape

Connect a **Structured Output Parser**, or write a JSON Schema into **Options →
Output Schema**; a connected parser wins. The answer is checked against it and
returned as `structured`. One that does not fit is sent back to the agent with
what was wrong, twice or as often as the parser says, out of what is left of the
run's turns and cost. The agent can change nothing while it corrects itself. If it
still does not fit, the node fails and says where.

## Skills

A [skill](https://agentskills.io/) is a folder with a `SKILL.md`: a name, a
description the agent chooses it by, and instructions it loads only when it needs
them. Connect one **Agent Skill** node for each. It is

- **written here**, the whole `SKILL.md` in the node, or
- in a **git repository**: a public `https` address, the skill's folder, and the
  commit. A commit and not a branch, so nobody can change what your agent is told
  by pushing. Its other files come along, up to 1000 files and 20 MiB.

The agent gets the connected skills and no others, neither the folder's nor its
own. Of a skill's front matter only the name and description are kept: one cannot
give itself tools, hooks or commands that run as it loads.

A skill's scripts are run by the agent in its own shell, inside the same walls as
any other command. So:

- **The permission has to allow the command.** *Edit files and run any command*
  does; with listed commands, list the interpreter, such as `python3 *`. Below
  that the agent can read a script and not run it, and the node says so in its
  `notes` and its console.
- **The interpreter has to be there.** The runner image has Python 3 and Node.js.
  On your own machine it is whatever is installed under `/usr`.
- **So do its packages.** With the network closed, as it is by default, `pip
  install` fails. Install what a skill needs on the machine, or in an image of
  your own `FROM kilasflow-agent-runner:local`.

Read a skill before you connect it. It is instructions to a program that acts.

## Your own subscription

For a server that is yours alone, an agent can run on the subscription you
already have: **Claude** for Claude Code, **ChatGPT** or **GitHub Copilot** for
OpenCode. You sign in once, with the agent's own program, on the machine that
runs it. KilasFlow has no sign-in page and no field for a token. It does not store
the sign-in in its database, and does not pass those model calls through its
proxy: the agent's program calls its maker itself, as it does in your terminal.

Name the one workspace that may use it. `default` is the one a new server has:

```yaml
# config.yaml
codingagent:
  mode: host
  subscription_tenant: default
```

Then sign in, as the user the server runs as, to a folder set aside for it
(`codingagent.login_root`, `./data/agents/login` by default) and not to your own
`~/.claude`:

```sh
# Claude Code
CLAUDE_CONFIG_DIR=./data/agents/login/claude claude auth login
# OpenCode: choose OpenAI (ChatGPT) or GitHub Copilot
XDG_DATA_HOME=./data/agents/login opencode auth login
```

`claude setup-token` prints a token that lasts a year. To use that instead, put it
in the server's environment as `CLAUDE_CODE_OAUTH_TOKEN`, not in `config.yaml`.

With the [runner container](#in-a-container), set the workspace in `.env` and sign
in inside the container:

```sh
echo "KILASFLOW_CODINGAGENT_SUBSCRIPTION_TENANT=default" >> .env
docker compose -f compose.yaml -f compose.agent-runner.yaml up -d
docker compose -f compose.yaml -f compose.agent-runner.yaml exec -it agent-runner \
  env CLAUDE_CONFIG_DIR=/data/login/claude claude auth login
docker compose -f compose.yaml -f compose.agent-runner.yaml exec -it agent-runner \
  env HOME=/tmp XDG_DATA_HOME=/data/login opencode auth login
```

or put `CLAUDE_CODE_OAUTH_TOKEN` in `.env`, which reaches the runner alone.

On the node, set **Sign In With** to *Subscription on the server*. The server's
log says at its start which subscriptions it found, or the runner's does.

What to know before you do:

- **It is for one person.** Other tenants are refused, and so is the named
  workspace once a second person can sign in to it. Anthropic does not let a
  product offer its Claude.ai sign-in to others, and
  [its terms](https://code.claude.com/docs/en/legal-and-compliance) have each
  person use their own. On a server for customers or colleagues, use API keys.
- **The agent can reach its own sign-in.** An API key stays in KilasFlow's proxy;
  a subscription cannot, since the program needs it to call its maker. A command
  the agent runs could read it. That is why a run on a subscription stops at
  *Edit files* unless you raise `codingagent.subscription_max_permission`, needs
  `codingagent.confine`, and can reach its maker's addresses only. KilasFlow takes
  the token out of answers and logs where it finds it whole.
- **OpenCode refuses a folder with a link that leads out of it** on a
  subscription, since it would follow one to the sign-in.
- **Claude in OpenCode** is not offered. Anthropic does not allow its subscription
  there.
- **Limits are your plan's.** Cost is then an estimate of what the same work would
  have cost on an API key.

Claude Code is Anthropic's software under its commercial terms; OpenCode is MIT
licensed. KilasFlow is affiliated with neither.

## What keeps an agent in its place

- **Its folder.** The kernel ([landlock](https://docs.kernel.org/userspace-api/landlock.html))
  confines the agent and everything it starts to the folder, a home and scratch
  directory of the run's own, and the system's programs. KilasFlow's data,
  settings and other tenants' folders are not readable, also to an agent with
  every command.
- **The server beside it.** An agent runs as the server's user, and still cannot
  change the mode, the owner or the times of a file outside its folders, nor
  signal another process or change its limits.
- **No secrets.** The agent never has the API key, nor a tool's credential. It gets a token for a proxy
  on the loopback interface, which adds the key, passes on model calls alone and
  ends with the run. The server's environment is not passed on. (A run on
  [your own subscription](#your-own-subscription) is the exception, for its own
  sign-in.)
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
- **What a file is called, how large it is and when it changed** can be asked of
  any path that the server's user can reach, though not what is in it.
- **Extended attributes and access lists** cannot be set by an agent, also not in
  its own folder. It has no `/dev/shm` and opens no terminal of its own, and in a
  container without user namespaces no System V shared memory, which PostgreSQL
  needs to start.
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

Runs have been tested with both real programs against a scripted model, and a
subscription against a stand-in for its maker's servers. Pushing
to git, private repositories and Windows are not supported: have the agent leave
its work in the folder, and push it with a step you wrote.
