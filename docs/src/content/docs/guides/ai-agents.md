---
title: AI agents
description: Build an agent with a model, tools and memory, then go further. Tools at the same time, agents that call other agents, a model chosen by rules, a fallback model, a person's approval, limits on tokens and cost, a plan, long conversations and many tools.
---

The **AI Agent** node gives a model a task and a set of tools, and lets it work
until it has an answer.

## Build your first agent

1. Add **When chat message received**. Its messages arrive as `chatInput`, which
   is what the agent reads unless you change its **Prompt**.
2. Add an **AI Agent** after it, and say in **System message** who it is and what
   it may do.
3. Connect a chat model to its **Chat Model** input. OpenAI, Anthropic, Azure
   OpenAI, OpenRouter and Hugging Face have a node each. **OpenAI-Compatible Chat
   Model** is for the rest: Gemini, Groq, DeepSeek, Mistral, or an Ollama server
   of your own. This is the only connection it needs.
4. Connect tools to **Tools**. It can call an HTTP API, read and write a
   data table, run another workflow, use an MCP server and search [your
   documents](/guides/vector-search/). Gmail, Slack, Google Sheets, Telegram and
   more have a tool of their own. A tool's description is how the model decides when to use
   it.
5. Connect **Simple Memory** to **Memory** so it remembers the conversation.
   Postgres and Redis memories do the same in a database of yours.
6. Open the test chat under the canvas and talk to it. The logs beside it show
   every model call and tool call.

An **Output Parser** makes the answer an object with the fields you describe,
for a step that needs data instead of prose.

The rest of this page is about the switches on the agent itself. All of them are
off until you turn them on.

## Use a second model when the first one fails

Turn on **Use a fallback model** and the agent gets a **Fallback Model** input.
Connect another chat model to it, from the same provider or a different one.

A model first tries again on its own, as many times as its **Max retries** says.
Only when it still fails does the fallback take over, and it finishes the rest
of that item. The output says `usedFallbackModel: true`, and the run's logs show
the failed call beside the one that answered.

The **Basic LLM Chain** has the same switch.

## Choose the model for each item

The **Model Selector** node sits between several chat models and the node that
asks one. Connect a model to each of its inputs and its own **Model** output to
the agent, then add rules, each naming a model and the conditions for it.

- Rules are read from the top, and the first one that matches decides.
- A rule with no conditions always matches. Put one last for everything the
  others leave over. An item that matches no rule fails, before any model is
  asked.
- `$json` in a rule is the item the agent is working on, so
  `{{ $json.chatInput.length }}` above 500 can go to a stronger model than a
  short question.
- Every connected model needs a working credential, also one that no item has
  chosen yet: a mistake shows on the first run.

It works wherever a chat model does: on the chains, the classifier and the other
AI nodes, on the **Fallback Model** input, and for an AI Agent Tool, where
`$json` is the calling agent's item. The run's logs name the model that answered.

## Options

Add these under **Options**.

| Option | What it does |
| --- | --- |
| Tools at once | Runs the tools the model asks for in one step at the same time, up to this many. Leave it off when one tool depends on what another has just changed. |
| Plan first | The agent writes down its steps for a longer task and keeps them up to date. The plan is in the output as `plan`, one `step` and `status` per line. |
| Force a tool call first | The model has to use a tool before it may answer. |
| Summarize long conversations | Past this many tokens, the older part of the conversation is replaced by a summary that the same model writes. |
| Search for tools above | With more tools than this, the model searches for the tools it needs instead of reading every description on every step. |
| Tool call limit | After this many tool calls the agent has to answer with what it has. |
| Token limit | The agent stops after the step that reaches it. |
| Cost limit | The same, for money. It needs the price per million input and output tokens. |

### Limits

The limits count per item, not per run. An agent that gets five items may spend
the limit five times.

A step's tokens are known only once the model has answered, so a run can go over
a token or cost limit by one step. It then stops: `output` says so in a
sentence, and `stoppedBy` is `tokens` or `cost`. An answer that arrives in the
same step is kept. Tokens that a tool spends on a model of its own count too.

With a price set, the output also has `cost`. It is worked out from the two
prices you typed and the token counts the provider reports. A provider that
reports none can't be held to either limit.

### Long conversations

The request the agent is working on is never summarized, and neither are its
instructions or its newest tool results. What the summary replaces is the older
conversation from the memory and the earlier tool results. The memory node keeps
the original messages. If the summary fails, the agent goes on with the whole
conversation.

Set the number well below the size of the model's context, so there is room for
the next answer.

### Many tools

An agent with a hundred tools sends a hundred descriptions with every step. With
**Search for tools above** it sends the names and one search tool. What the
model finds is loaded for the rest of that item.

A model that calls a tool it has not loaded is shown the tool's inputs first,
and the call does not run until it asks again.

## Let one agent give work to another

One agent with forty tools and a page of instructions gets confused. Split it: an
agent that talks to the user, and specialists it can give a task to. Each
specialist is an **AI Agent Tool** node, connected to the **Tools** input of the
agent that may call it. It has a model, a memory, tools and an output parser of
its own, on inputs of its own.

- **The task** is written by the agent that calls it. The specialist sees only
  that task and its own system message, not the conversation, so describe in
  **Tool description** what it can do and what it needs to know.
- **The answer** is all that comes back. A specialist may read twenty pages; the
  agent that asked reads one paragraph.
- **The model** can differ. A small, cheap model often does for a specialist,
  with the larger one deciding what to ask.
- With **Tools at once** on the calling agent, several specialists work at the
  same time.
- A specialist can have specialists too, and a **Human Review** in front of its
  tools works as it does for any agent: the whole run waits, and goes on where
  it was.

- Only the agent that talks to the user streams its text. A specialist's words
  stay inside the run.
- Other nodes with a **Tools** input can call a specialist too: the
  [Coding Agent](/guides/coding-agent/#tools), the OpenAI node, and an
  [MCP Server Trigger](/concepts/webhooks/#mcp-server-trigger), which offers the
  specialist to an MCP client. None of them can wait for a person, so a
  specialist with a **Human Review** works only under an AI Agent.

The run's logs show a specialist's calls inside the tool call that started them.
Its tokens count towards the calling agent's `usage` and limits, and a limit set
on the specialist itself stops only the specialist.

## Ask a person before a tool runs

Put a **Human Review** node between the agent and the tools that need a yes:
connect the tools to Human Review, and Human Review to the agent's **Tools**
input. Tools you connect to the agent directly keep running without asking.

When the model wants one of the reviewed tools, the run stops and somebody is
asked. The tool runs only after they approve, with exactly the values the model
asked for. If they reject it, the tool does not run. The model reads that, with
the reason if they gave one, and can try something else.

A waiting run holds no worker, and a restart of the server loses nothing. The
run's page shows the question and a **Review** button.

| Ask | Who is asked |
| --- | --- |
| On the run's review page | Whoever opens the page. Nobody is notified, so somebody has to look at the run. |
| In the chat | The person chatting, who answers yes or no in their next message. |
| On Telegram | A chat or group, with an Approve and a Reject button that open the page. |
| By Gmail | One address, with the same two buttons. |
| Through another workflow | That workflow gets `message`, `tool`, `parameters`, `approveUrl`, `rejectUrl` and `reviewUrl`, and sends them any way it likes. |

- **The message** is yours to write. `$tool.name` is the tool and
  `$tool.parameters` is what the model wants to give it.
- **Only these tools** limits the asking to some of the connected tools. A name
  that matches none of them is an error, so a typo cannot let a tool through.
- **Wait for** is 24 hours unless you change it, and 7 days at most. When nobody
  answers, the tool does not run and the model is told so.
- **The link is the permission.** Whoever has it can answer, once. Send it only
  to people who may decide.
- **In the chat is a confirmation, not a permission.** It asks the person who is
  chatting whether they meant it. Use another channel when somebody else has to
  agree. It needs a chat trigger whose response mode is *Using Respond to Chat
  nodes*.
- **A yes is for one call, but a crash can repeat it.** When the server dies
  while an approved tool is at work, the run goes on from the answer and the
  tool runs again, as any step does. A tool that moves money should send a key
  the other side uses to refuse a repeat, such as `{{ $execution.id }}`.
- An agent with a review cannot run where a run may not stop: in a workflow that
  another workflow calls and waits for, or behind a fast endpoint. It says so
  before it asks the model anything.

Asking on Telegram, by mail or through another workflow needs the server's
public address (`server.public_url`), or the links would lead nowhere.

## Coming from n8n

n8n's AI Agent Tool imports as AI Agent Tool and goes back the same way. So does
its Model Selector.

n8n's nodes that ask a person before a tool runs import as Human Review. The
ones for Telegram, Gmail and the chat keep asking there and go back the same
way. The others, Slack and Outlook among them, ask on the run's review page, and
the import says so.

An n8n agent or chain with a fallback model imports with both models connected,
and goes back the same way. So does the option that forces a tool call on the
first step. The other options have no counterpart in n8n: an export leaves them
out and says so. See the [migration guide](/guides/n8n-migration/).
