---
title: Community nodes
description: Run nodes that other people wrote, as WebAssembly modules or in a JavaScript sidecar.
---

You can add nodes that somebody else wrote to your server. There are two kinds:

| | Node pack | npm package made for n8n |
| --- | --- | --- |
| What it is | A JSON file, or a WebAssembly module with one | JavaScript |
| Where it runs | In KilasFlow. A module runs in a sandbox. | In Node.js processes [beside KilasFlow](/operate/javascript-sidecar/) |
| What you add to the server | The pack | Node.js, the package and its dependencies |
| Turned on | Always | Only if you set `sidecar.enabled` |
| What it can reach | What its manifest asks for and the server allows | HTTP through the server. The rest is guarded, but is [no hard boundary](/operate/javascript-sidecar/#what-is-not-a-boundary). |

Prefer a pack when you have the choice. To write one, see [Choose a way to add
nodes](/guides/build-nodes-for-your-api/).

## Install a pack from somebody else

Run these on the server's machine. Look first, then install and restart every server
process:

```sh
kilasflow pack install ./enrich --sha256 "$PUBLISHED_DIGEST" --dry-run
kilasflow pack install ./enrich --sha256 "$PUBLISHED_DIGEST" --yes
```

The first command changes nothing. It lists the node, the hosts it calls, the credential
types it uses and what a module may do.

:::caution[Take the checksum from the author, not from the download]
A `pack.sha256` inside the download proves only that its files belong together. Get
`$PUBLISHED_DIGEST` from the author's own page.
:::

A module that may use `http` chooses its own addresses. Only the server's [outbound
policy](/concepts/safety-boundaries/) and the allowed domains of the credential limit it, so
set those domains.

A module that runs too long or uses too much memory fails its own step and nothing else.
Its manifest sets the [limits](/reference/node-packs/#module-packs).

`kilasflow pack uninstall` removes a pack. The [CLI
reference](/reference/cli/#kilasflow-pack-install-uninstall-and-list) describes all three
commands.

## Install an npm package

[JavaScript sidecar](/operate/javascript-sidecar/) has the steps, and what you accept by
turning it on. KilasFlow ships no Node.js and no packages, so both are yours to install and
update.
