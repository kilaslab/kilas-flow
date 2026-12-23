---
title: Choose a way to add nodes
description: Turn your product’s API into workflow nodes. Five ways to do it, and the smallest one that works.
---

You can give your customers nodes that call your own product, such as "send a message" or
"create an order". Nodes come in **packs**. Most packs are one JSON file that describes
your API.

## Choosing a path

| Your case | Use | You write |
| --- | --- | --- |
| Your API has regular requests | [A JSON pack](/guides/node-authoring/) | one JSON file |
| It also has an OpenAPI 3 document | [A generated pack](/guides/openapi-pack/) | a small manifest |
| You need code between two requests, or your own way of signing them | [A WebAssembly module](/guides/wasm-module-pack/) | Go, or another language that compiles to `wasip1` |
| You want a node from npm that somebody made for n8n | [The JavaScript sidecar](/operate/javascript-sidecar/) | nothing, but the server needs Node.js |

Any pack can be [limited to some of your customers](/guides/tenant-scoped-nodes/).

## The smallest pack that runs

`nodepackgen` makes and checks packs. Build it from the repository with
`go build ./cmd/nodepackgen`, or run the one in the Docker image, `/app/nodepackgen`.

```sh
$ nodepackgen scaffold -dir ./packs/acme \
    -type pack.acme -display-name Acme \
    -credential-type httpHeaderAuth \
    -base-url https://api.acme.example
nodepackgen: scaffolded ./packs/acme/pack.json
$ nodepackgen validate ./packs/acme
nodepackgen: packs are valid
```

This makes a node with one operation that sends a message to your API. [Nodes as a JSON
pack](/guides/node-authoring/) starts from this file and explains it.

## Credentials for your API

A pack names a credential type, which says how a request is signed. Each customer then
stores their own secret under that type. A pack never contains one.

| Your API expects | Type | The credential holds |
| --- | --- | --- |
| A header, such as `X-Api-Key: …` | `httpHeaderAuth` | the header's name and value |
| `Authorization: Bearer …` | `httpBearerAuth` | the token |
| HTTP basic auth | `httpBasicAuth` | a user and a password |
| A query parameter, such as `?api_key=…` | `httpQueryAuth` | the parameter's name and value |
| Several headers and parameters | `httpCustomAuth` | a JSON template with all of them |

These types have no field for your API's address, so write it into the pack's
`requestDefaults.baseURL`.

### Declaring your own credential type

Declare a type of your own to show a form with your product's name, a **Test** button, or
an address for each customer:

```json
"credentialType": "pack.acme.api",
"credentialTypes": [{
  "id": "pack.acme.api", "displayName": "Acme API",
  "fields": [
    {"key": "baseUrl", "label": "Base URL", "kind": "string", "required": true, "default": "https://api.acme.example"},
    {"key": "apiKey", "label": "API key", "kind": "string", "required": true, "secret": true}
  ],
  "authenticate": {"placement": "header", "name": "X-Api-Key", "value": "{{ apiKey }}"},
  "test": {"method": "GET", "url": "{{ baseUrl }}/v1/me"},
  "defaultDomainsFrom": "baseUrl"
}]
```

- **`id`** is the pack's `type` and one more word. Never change it after a release, because
  stored credentials depend on it.
- **`baseUrl`** is not `secret`, so the pack can read it as
  `{{ $credentials.baseUrl }}`.
- **`defaultDomainsFrom`** limits the credential to that host. Without it, an embedded
  editor refuses the credential.

[Credential types from node packs](/concepts/credentials/#credential-types-from-node-packs)
has all the rules.

## Calling your API over a private network

The server refuses private and loopback addresses, so that nobody can reach your internal
network through a workflow. If your API is on such an address, allow that one host and
port:

```yaml
outbound:
  allowed_private_endpoints:
    - 'hostapi.internal:8443'
```

In the environment this is `KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS`. An entry without
a port stops the server from starting. A redirect to another private address is still
refused.

:::caution[Don't open the whole network]
`outbound.allow_private_networks` lets every workflow call any internal address. Use it
only if everybody who builds workflows may do that. See [Safety
boundaries](/concepts/safety-boundaries/).
:::

## Events from your app

A pack can also have a trigger, which starts workflows when something happens in your
product. If your backend holds the customer's KilasFlow key, use [a trigger for your own
product](/guides/node-authoring/#a-trigger-for-your-own-product). If not, send [signed
requests](/guides/app-events/).

## Publishing and installation

Whoever runs the server installs a pack on that machine and restarts. Nobody can upload
one over the API.

```sh
$ kilasflow pack install ./acme --server-config /etc/kilasflow/config.yaml --yes
$ systemctl restart kilasflow
```

The command shows what the pack may do and checks that the server would still start.
`--dry-run` only checks, and `--replace` upgrades a pack. The [CLI
reference](/reference/cli/#kilasflow-pack-install-uninstall-and-list) has the rest.

To install by hand, copy the pack into the directory that `packs.dir`
(`KILASFLOW_PACKS_DIR`) names, one subdirectory for each pack. Write its checksum and
restart:

```sh
$ cp -r acme/ /etc/kilasflow/packs/acme
$ nodepackgen pack -dir /etc/kilasflow/packs/acme
nodepackgen: wrote /etc/kilasflow/packs/acme/pack.sha256
$ systemctl restart kilasflow
```

Every server process needs the same packs and a restart. If a pack is broken or its
checksum doesn't match, the server does not start and says why.

### Upgrading a pack

- **Change `version`** if saved workflows would break, and install the new version
  beside the old one, in a directory of its own. Each workflow stays on its version until
  somebody changes it.
- **Run `nodepackgen pack` again** after every edit, because the checksum covers
  `pack.json`.

If you give your pack to others, publish its SHA-256 too, so they can check what they
[install](/guides/community-nodes/).
