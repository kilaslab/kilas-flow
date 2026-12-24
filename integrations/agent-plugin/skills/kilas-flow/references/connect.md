# Connect KilasFlow

Two things are needed: the server's address and a key with scopes. The user makes the key
on the server, as https://kilaslab.github.io/kilas-flow/guides/connect-an-ai-agent/ shows,
and types it in themselves.

In every command below, `https://flows.example.com` is the user's own server, and `/mcp`
stays at the end.

## Claude Code

With the plugin, run `/plugin`, open `kilas-flow` and fill in the address and the key.
Without it:

```sh
claude mcp add --transport http kilasflow https://flows.example.com/mcp \
  --header "Authorization: Bearer $KILASFLOW_KEY"
```

## Hermes

Put `KILASFLOW_KEY=…` in `~/.hermes/.env`, and this in `~/.hermes/config.yaml`:

```yaml
mcp_servers:
  kilasflow:
    url: https://flows.example.com/mcp
    headers:
      Authorization: "Bearer ${KILASFLOW_KEY}"
```

## OpenClaw

```sh
openclaw mcp add kilasflow --url https://flows.example.com/mcp \
  --transport streamable-http --header 'Authorization=Bearer ${KILASFLOW_KEY}'
```

## Codex

Set `KILASFLOW_KEY` where Codex starts, and put this in `~/.codex/config.toml`:

```toml
[mcp_servers.kilasflow]
url = "https://flows.example.com/mcp"
bearer_token_env_var = "KILASFLOW_KEY"
```

## Grok

In a terminal:

```sh
grok mcp add --transport http kilasflow https://flows.example.com/mcp \
  --header "Authorization: Bearer $KILASFLOW_KEY"
```

In Grok Bot, add a custom connector with the address and the same header. The server has
to be reachable from the internet with HTTPS.

## Another agent

Add a remote MCP server with the *streamable HTTP* transport, the address above, and the
header `Authorization: Bearer <key>`.

Then start a new session, and call `context`.
