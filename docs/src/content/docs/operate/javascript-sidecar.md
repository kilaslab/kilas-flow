---
title: JavaScript sidecar
description: Run community nodes from npm in Node.js processes beside KilasFlow, and what that costs you.
sidebar:
  order: 6
---

The sidecar runs community nodes from npm that were made for n8n. They run in Node.js
processes beside KilasFlow.

Leave it off unless you need such a node. It adds Node.js and somebody else's code to your
server. Many services have a [node](/reference/node-catalogue/) already, and [a node
pack](/guides/build-nodes-for-your-api/) can call most APIs.

## Turn it on

1. Put Node 24 LTS on every machine that runs KilasFlow. In the Docker image there is none,
   so [build your own](#a-docker-image).
2. Install the packages: `npm install --prefix /opt/sidecar <package>`. If a package needs
   `n8n-workflow` or another peer dependency, install that too, under its own licence.
3. Set these, and restart every process:

| Setting | Value |
| --- | --- |
| `sidecar.enabled` | `true` |
| `sidecar.packages_dir` | Where the packages are, such as `/opt/sidecar` |
| `sidecar.packages` | The packages to load. No others are loaded. |
| `sidecar.node_path` | The path of `node`. Empty finds it on the `PATH`. |
| `sidecar.runtime_dir` | A directory the server can write to, `./data/sidecar` by default |

The [settings reference](/operate/configuration-reference/#sidecar) has the names for the
environment. Packages are read at startup, so restart after every change to them.

A node whose file can't be loaded is left out, with a warning in the log. The server does
not start if a package is missing, has a broken manifest or uses the network while it
loads.

### A Docker image

This image was built and started once by hand. It is not part of our tests:

```dockerfile
# Build the binary in the repository checkout:
#   CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o ctx/kilasflow ./cmd/kilasflow
FROM node:24-slim

# The operator's packages, in the layout npm produces.
COPY my-community-package /opt/sidecar/node_modules/my-community-package

COPY kilasflow /usr/local/bin/kilasflow

RUN mkdir -p /var/lib/kilasflow && chown node:node /var/lib/kilasflow

USER node

ENV KILASFLOW_SIDECAR_ENABLED=true \
    KILASFLOW_SIDECAR_NODE_PATH=/usr/local/bin/node \
    KILASFLOW_SIDECAR_PACKAGES_DIR=/opt/sidecar \
    KILASFLOW_SIDECAR_PACKAGES=my-community-package \
    KILASFLOW_SIDECAR_RUNTIME_DIR=/var/lib/kilasflow/sidecar \
    KILASFLOW_DATABASE_DSN=/var/lib/kilasflow/kilasflow.db \
    KILASFLOW_SERVER_HOST=0.0.0.0

EXPOSE 8080
ENTRYPOINT ["kilasflow"]
```

## Use a community node

The nodes are in the picker under **Community**. An imported n8n workflow does not find
them by itself, so choose the node again in the editor.

**Always set allowed domains on the credential.** The package decides which addresses it
calls. Without domains, it can send your credential to any host the server may reach.

Every field of a community credential is stored encrypted and never shown again, also a
field such as an address.

### What does not work

- triggers, webhooks and polling
- files: a step with an attachment on an item fails
- nodes without a main input and output, or with several versions in one wrapper
- fields of the kind `resourceLocator`, `resourceMapper` or `filter`
- `httpRequestWithAuthentication`, and credentials with an `authenticate` block
- lists that load from the service: type the id instead
- icons and subtitles

For each tenant, one step runs at a time.

## Limits

| Setting | Default | Limits |
| --- | --- | --- |
| `sidecar.timeout` | 30 seconds | One step |
| `sidecar.spawn_timeout` | 15 seconds | Starting a process, or waiting for a free one |
| `sidecar.idle_timeout` | 5 minutes | How long an unused process stays |
| `sidecar.max_heap_mb` | 256 | JavaScript memory |
| `sidecar.max_rss_mb` | 512 | All memory of a process |
| `sidecar.max_processes` | 16 | Processes at once, one for each tenant |
| `sidecar.max_output_bytes` | 4 MiB | The output of one step |

## Security

Each tenant has its own process. The process sees no environment variables except `LANG`
and `TZ`, and can read only the packages directory. It has to send HTTP through the server,
under the server's outbound policy and the credential's domains.

### What is not a boundary

:::caution[Install only packages you trust]
These guards stop mistakes. They do not stop malicious code.
:::

- A package can send signals to other processes of the same user, such as KilasFlow itself
  or another tenant's sidecar. Only a guard in JavaScript refuses this.
- All packages of a tenant share a process, so one can read another's credentials.
- Credentials stay in memory until `sidecar.idle_timeout`.
- A package that logs its credentials writes them to the server's log.
- If KilasFlow is killed, a busy Node.js process can stay until the container restarts.

For a hard boundary, set `sidecar.wrapper` to a program such as `setpriv` or a sandbox
launcher. It runs each process under another user or in a namespace. KilasFlow does not
check what it does.

## Errors

| Code | What to do |
| --- | --- |
| `no-sidecar` | The sidecar is off in this process. Turn it on, or remove the node. |
| `spawn-failed` | Read the log lines above the error. Check Node.js and the packages. |
| `sidecar-busy` | Raise `sidecar.max_processes`. |
| `sidecar-timeout` | Raise `sidecar.timeout`, or fix the package. |
| `sidecar-memory-limit` | Raise `sidecar.max_heap_mb` or `sidecar.max_rss_mb`, or fix the package. |
| `output-too-large` | Return less, or raise `sidecar.max_output_bytes`. |
| `frame-too-large` | One message was too large. Return less. |
| `sidecar-crash` | The process died. The message has its exit status. |
| `sidecar-cancelled` | The run was cancelled. |
| `network-refused` | The package opened a connection itself. It can't be used here. |
| `process-refused` | The package tried to signal another process. Don't use it. |
| `host-call-denied` | The package asked for something the sidecar does not offer. |
| `protocol-violation` | The process sent something the server did not expect. Read the log. |
| `tenant-required` | This is a bug in KilasFlow. Report it. |

A workflow whose community node is not installed can't be activated: its node type is
unknown.
