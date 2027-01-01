---
title: AI agents
description: Build an agent with a model, tools and memory. Then add a fallback model, other agents, a person's approval, and limits on tokens and cost.
---

The **AI Agent** node gives a model a task and a set of tools, and lets it work until it
has an answer.

## Build your first agent

1. Add **When chat message received**. The agent reads its message, `chatInput`, unless
   you change its **Prompt**.
2. Add an **AI Agent** after it. Say in **System message** who it is and what it may do.
3. Connect a chat model to **Chat Model**. OpenAI, Anthropic, Azure OpenAI, OpenRouter
   and Hugging Face have a node each. **OpenAI-Compatible Chat Model** is for the rest:
   Gemini, Groq, DeepSeek, Mistral, or an Ollama server of your own.
4. Connect tools to **Tools**, to call an HTTP API, use a data table, run another
   workflow, use an MCP server or search [your documents](/guides/vector-search/).
   Gmail, Slack, Google Sheets, Telegram and more have a tool of their own. The model
   reads a tool's description to decide when to use it.
5. Connect **Simple Memory** to **Memory**, so the agent remembers the conversation.
   Postgres and Redis memories keep it in a database of yours.
6. Press **Open chat** under the canvas and talk to it. The logs beside it show every
   model call and tool call. Under the agent, they list what it used, in order. On the
   canvas only those are marked, and a tool the model did not call stays unmarked.

Only the model is required. An **Output Parser** makes the answer an object with the
fields you describe.

![An AI Agent after a chat trigger, with a plus under each input: 1, Chat Model. 2, Memory. 3, Tools](../../../assets/guides/agent-slots-light.webp)

![The finished agent, with a chat model, Simple Memory and an HTTP Request Tool connected below it](../../../assets/guides/agent-canvas-light.webp)

![The test chat: 1, the button that opens it, now Hide chat. 2, the message field. 3, the logs, with each model call and tool call](../../../assets/guides/agent-chat-light.webp)

## Options

These are off until you add them under **Options**.

![The settings of an AI Agent, with the list under Add option open](../../../assets/guides/agent-options-light.webp)

| Option | What it does |
| --- | --- |
| Tools at once | Runs up to this many tools of one step at the same time. Leave it off when one tool depends on another. |
| Plan first | The agent writes down its steps and keeps them up to date. The output has `plan`, with one `step` and `status` per line. |
| Force a tool call first | The model has to use a tool before it may answer. |
| Summarize long conversations | Past this many tokens, the same model replaces the older part of the conversation with a summary. |
| Search for tools above | With more tools than this, the model gets their names and searches for the ones it needs, instead of reading every description. |
| Tool call limit | After this many tool calls the agent has to answer with what it has. |
| Token limit | The agent stops after the step that reaches it. |
| Cost limit | The same, for money. It needs the price per million input and output tokens. |

- **Limits count for each item.** An agent that gets five items may spend a limit five
  times.
- **A run can go over a limit by one step**, because a step's tokens are known only
  afterwards. `stoppedBy` in the output is then `tokens` or `cost`. Tokens that a tool
  spends on a model count too.
- **A provider that reports no tokens** can't be held to either limit. With a price set,
  the output has `cost`.
- **Set the summary well below the model's context size**, so there is room for the
  answer. The memory keeps the original messages.

## Use a second model when the first one fails

Turn on **Use a fallback model** and connect another chat model to the new **Fallback
Model** input. When the first model still fails after its **Max retries**, the fallback
finishes that item. The output then has `usedFallbackModel: true`. The **Basic LLM
Chain** has the same switch.

![An AI Agent with two chat models: one on Chat Model, one on Fallback Model](../../../assets/guides/agent-fallback-light.webp)

## Choose the model for each item

Put a **Model Selector** between several chat models and the node that asks one. Add
rules, each with a model and its conditions, such as `{{ $json.chatInput.length }}`
above 500.

- The first rule that matches decides. A rule with no conditions always matches, so put
  one last. An item that matches no rule fails.
- Every connected model needs a working credential, also one that no item uses.

It works on every input that takes a chat model.

## Use a value of the item in a connected node

The nodes connected below an agent or a chain read their expressions for the item it is
working on. So each customer can have an MCP server, a collection or a conversation of
their own:

- **Server URL** of an MCP Client Tool: `{{ $json.mcpUrl }}`
- **Collection** of a Vector Store: `docs-{{ $('Webhook').item.json.body.tenant }}`
- **Tool description** of any tool: `Looks up the orders of {{ $json.customer.name }}`
- **Top K** of a Vector Store Tool or a Vector Store Retriever: `{{ $json.detailed ? 12 : 4 }}`

An item whose value is missing fails and names the field, instead of searching a place
that belongs to everyone or giving the agent every tool of a server. That goes for a part
of a name too, as in `{{ 'docs-' + $json.tenant }}`, and for a value in a **Metadata
filter**. Leave **Tool name** fixed: most tools do not read an expression there.

An agent opens one session with an MCP server for each item and closes it when the item is
done. All calls of the item share it, also those of an agent that is a tool. So a page or a
login that the server keeps open is never another item's.

An address from an expression may go only where a fixed one may: see
[`outbound.allowed_private_endpoints`](/operate/configuration-reference/#outboundallowed_private_endpoints)
and the allowed domains of the credential.

## Let one agent give work to another

An agent with forty tools gets confused. Give each kind of work to a specialist: an **AI
Agent Tool** node, connected to the **Tools** input of the agent that may call it. It
has its own model, memory, tools and output parser.

![An agent with two specialists connected to its Tools input](../../../assets/guides/agent-team-light.webp)

- The specialist sees only the task the other agent writes and its own system message,
  not the conversation. Say in **Tool description** what it can do and what it needs to
  know.
- Only its answer comes back. Its text is not streamed to the user.
- With **Tools at once**, several specialists work at the same time.
- Its tokens count towards the calling agent's `usage` and limits. A limit on the
  specialist stops only the specialist.
- The [Coding Agent](/guides/coding-agent/#tools), the OpenAI node and an [MCP Server
  Trigger](/concepts/webhooks/#mcp-server-trigger) can call a specialist too. One with a
  Human Review works only under an AI Agent.

## Ask a person before a tool runs

Put a **Human Review** node between the agent and the tools that need a yes. Connect the
tools to Human Review, and Human Review to the agent's **Tools** input. Other tools keep
running without asking.

![A Refund order tool connected to a Human Review node, and that node to the Tools input of the agent](../../../assets/guides/human-review-canvas-light.webp)

When the model wants a reviewed tool, the run waits. After a yes, the tool runs with
exactly the values the model asked for. After a no, the model reads that, with the
reason if there is one.

![A run that waits: it shows the tool and the values the model asked for, with Review marked](../../../assets/guides/human-review-waiting-light.webp)

![The review page, with the values and the buttons to approve or reject](../../../assets/guides/human-review-page-light.webp)

| Ask | Who is asked |
| --- | --- |
| On the run's review page | Whoever opens the run and presses **Review**. Nobody is notified. |
| In the chat | The person chatting, who answers yes or no in their next message. The chat trigger's response mode must be *Using Respond to Chat nodes*. |
| On Telegram | A chat or group, with an Approve and a Reject button that open the page. |
| By Gmail | One address, with the same two buttons. |
| Through another workflow | That workflow gets `message`, `tool`, `parameters`, `approveUrl`, `rejectUrl` and `reviewUrl`, and sends them any way it likes. |

Telegram, Gmail and another workflow need
[`server.public_url`](/operate/configuration-reference/#serverpublic_url).

- **The message** is yours to write. `$tool.name` is the tool, and `$tool.parameters`
  what the model wants to give it.
- **Only these tools** limits the asking to some of the connected tools. Each name has to
  be one of them, or the agent fails.
- **Wait for** is 24 hours unless you change it, and 7 days at most. When nobody
  answers, the tool does not run.
- **Whoever has the link can answer, once.** Send it only to people who may decide.
- **In the chat, the user confirms their own request.** Use another way when somebody
  else has to agree.
- **A crash can repeat an approved call.** If the server dies while the tool works, the
  tool runs again. A tool that moves money should send a key that the other side uses to
  refuse a repeat, such as `{{ $execution.id }}`.
- **It cannot be used where a run may not stop**: in a workflow that another one calls
  and waits for, or behind a fast endpoint.

## Coming from n8n

Agents, AI Agent Tools, Model Selectors and fallback models import and export both ways.
n8n's nodes that ask before a tool runs become Human Review. Those for Telegram, Gmail
and the chat keep asking there, and the others, such as Slack and Outlook, ask on the
run's review page. The options n8n does not have are left out of an export, which says
so.
