# Connect KilasFlow

Two things are needed: the server's address and a key with scopes. The user makes the key
on the server, as https://kilaslab.github.io/kilas-flow/guides/connect-an-ai-agent/ shows,
and types it in themselves.

In every command below, `https://flows.example.com` is the user's own server, and the
address ends in `/mcp`, without a slash after it.

Where a command has `${KILASFLOW_KEY}`, keep the single quotes. The agent then saves the
name and reads the key when it starts, so `KILASFLOW_KEY` has to be set there every time.

## Claude Code

With the plugin, type this in Claude Code and fill in the address, here without `/mcp`,
and the key:

```text
/plugin configure kilas-flow@kilaslab
```

Without the plugin:

```sh
claude mcp add --scope user --transport http kilasflow https://flows.example.com/mcp \
  --header 'Authorization: Bearer ${KILASFLOW_KEY}'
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

Put `KILASFLOW_KEY=…` in `~/.openclaw/.env`, then:

```sh
openclaw mcp add kilasflow --url https://flows.example.com/mcp \
  --transport streamable-http --header 'Authorization=Bearer ${KILASFLOW_KEY}' --no-probe
openclaw mcp probe kilasflow
```

`--no-probe` is needed because `add` checks the server before it fills in the key. The
second command checks it properly. Restart the Gateway if it was running.

## Codex

Set `KILASFLOW_KEY` where Codex starts, then:

```sh
codex mcp add kilasflow --url https://flows.example.com/mcp \
  --bearer-token-env-var KILASFLOW_KEY
```

Codex asks before `run`. `codex exec` can't ask, so it refuses that tool.

## Grok

Set `KILASFLOW_KEY` where Grok starts, then:

```sh
grok mcp add --transport http kilasflow https://flows.example.com/mcp \
  --header 'Authorization: Bearer ${KILASFLOW_KEY}'
grok mcp doctor kilasflow
```

With double quotes the key itself would land in `~/.grok/config.toml`, which other
accounts on the computer can read.

In Grok Bot, add a custom connector with the address and the same header. The server has
to be reachable from the internet with HTTPS.

## Another agent

Add a remote MCP server with the *streamable HTTP* transport, the address above, and the
header `Authorization: Bearer <key>`.

Then start a new session, and call `context`.
