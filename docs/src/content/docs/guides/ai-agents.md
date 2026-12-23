---
title: AI agents
description: What the AI Agent node can do beyond answering with tools. Tools at the same time, a fallback model, limits on tokens and cost, a plan, long conversations and many tools.
---

The **AI Agent** node gives a model a task and a set of tools, and lets it work
until it has an answer. It needs a chat model. A memory, an output parser and
any number of tools are optional, and each is a node you connect to it.

This page is about the switches on the agent itself. All of them are off until
you turn them on, so an agent you already have keeps working the way it does.

## Use a second model when the first one fails

Turn on **Use a fallback model** and the agent gets a **Fallback Model** input.
Connect another chat model to it, from the same provider or a different one.

A model first tries again on its own, as many times as its **Max Retries** says.
Only when it still fails does the fallback take over, and it finishes the rest
of that item. The output says `usedFallbackModel: true`, and the run's logs show
the failed call beside the one that answered.

The **Basic LLM Chain** has the same switch.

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

## Coming from n8n

An n8n agent or chain with a fallback model imports with both models connected,
and goes back the same way. So does the option that forces a tool call on the
first step. The other options have no counterpart in n8n: an export leaves them
out and says so. See the [migration guide](/guides/n8n-migration/).
