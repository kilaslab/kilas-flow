# KilasFlow plugin for AI agents

KilasFlow is a workflow server you host yourself. This plugin teaches an AI agent which jobs
to hand to it: a job with the same steps each time is built once as a workflow, and your
server runs it on schedule, without a model call.

You need a KilasFlow server that asks people to sign in. The plugin does not install one.
See the [quick start](https://github.com/kilaslab/kilas-flow#quick-start).

## Install and connect

[Connect your AI agent](https://kilaslab.github.io/kilas-flow/guides/connect-an-ai-agent/) has
the commands for Claude Code, Hermes, OpenClaw, Codex and Grok, and shows how to make the key.
In Claude Code:

```text
/plugin install kilas-flow --marketplace kilaslab/kilas-flow
```

## Try it

- Every day at 9 in Jakarta, get today's quote from our API and post it to our channel. Build it in KilasFlow and test it.
- Copy each new form answer to our sheet, and tell me on Telegram when that fails.
- Why did last night's report workflow fail in KilasFlow?

## What it does and what it sends

- The plugin holds one skill, which is text for the agent, and its manifests. It has no
  scripts, downloads nothing and sends no usage data.
- The agent talks to one address: the server you enter. The key is one you make there, with
  only the rights you choose.
- What the agent reads goes to the company that runs its model. That includes the data in
  your workflow runs.
- A run is real: a step that sends a message sends it. The skill tells the agent to ask you
  first.

Kilaslab receives none of your data. See the [privacy page](https://kilaslab.github.io/kilas-flow/privacy/).

License: Apache-2.0
