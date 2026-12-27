---
title: Privacy of the agent plugin
description: What the KilasFlow plugin for AI agents does with your data. Kilaslab receives none of it.
---

This page covers the [plugin for AI agents](/guides/connect-an-ai-agent/), made by Kilaslab.

**Kilaslab collects nothing.** The plugin is text and settings for your agent. It holds no
program and sends no usage data, and Kilaslab runs no service for it.

## Where your data goes

- **Your KilasFlow server.** The agent sends it your key and the workflows you ask for, and
  reads workflows and their runs. Whoever runs that server decides what it keeps and for how
  long. By default it keeps every run.
- **The company that runs your agent's model.** What the agent reads goes to its model. That
  can include personal data in your runs. That company's own privacy policy applies.
- **Services your workflows call.** A workflow sends what it was built to send.
- **GitHub**, or the catalogue you install from. Their own privacy policy applies.

## Your key

Your agent's program keeps the key, and Kilaslab never sees it. You can revoke it at any time
on your server, in **Settings**, under **API keys**.

## Remove your data

Remove the plugin from your agent, revoke the key, and delete the workflows and runs on your
server. Kilaslab has nothing to delete.

## Questions

[Open an issue](https://github.com/kilaslab/kilas-flow/issues), or
[write in private](https://github.com/kilaslab/kilas-flow/security/advisories/new). The plugin is
not made for people under 18. Changes to this page are in the history of the repository.
