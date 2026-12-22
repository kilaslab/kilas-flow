---
title: Community nodes
description: Run nodes that other people wrote, as WebAssembly modules or in a JavaScript sidecar.
---

A community node is a node that somebody else wrote. KilasFlow can run two kinds:
a WebAssembly module, and an n8n community package from npm, which runs in
Node.js beside the server. An operator installs either one. The second kind is
off until the operator turns it on.

## Two SDKs, different audiences

Two unrelated things in this repository share the word SDK. They have
different audiences, different runtimes, and neither is a version of the
other:

| | Guest SDK | Host SDK |
|---|---|---|
| Import | `github.com/kilaslab/kilas-flow/pkg/sdk` (Go, the module path in `go.mod`) | `@kilaslab/flow-sdk` (npm, TypeScript; see [Using the host SDK](/guides/sdk/)) |
| Audience | Node **authors** shipping a pack | Developers **embedding** KilasFlow in a host app |
| Runs | Inside a WASM module the server loads from its packs directory, one call per item or batch | Outside the server, against its HTTP API |
| Ships in | The pack author's `.wasm` module | The host application's `node_modules` |

If you are writing a node, you want the left column. If you are driving
workflows from your own product, you want the right one.

Both halves of the WASM path ship: the guest SDK an author builds against,
and the host that loads, audits and runs the module.
[Build a WASM module pack](/guides/wasm-module-pack/) takes one from source to
a running node.

## Path one: WASM module packs

A module pack is a `wasip1` module plus a `pack.json` manifest. The author
imports `pkg/sdk`, writes a run function, and builds the module with the
standard Go toolchain; the operator installs the directory under `packs.dir`;
the server loads it at boot and runs it as a node like any other.

```go
func run(call sdk.Call) ([]sdk.Item, error) { /* call.Parameters, call.Items */ }

func main() { sdk.MainCall(run) }
```

```sh
GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -o fetch.wasm ./pkg/sdk/example/fetch
```

`MainCall` hands the function the node's resolved parameters and its items.
Through the capabilities its manifest declares, the module can make outbound
HTTP requests (`sdk.HTTP`), have the host sign them with a credential attached
to the node (`HTTPRequest.Credential`), read that credential's non-secret
fields (`sdk.CredentialField`) and read or write binary payloads. A module
that declares nothing can reshape items and nothing else.

What keeps that surface auditable is that the host, not the module, holds
every power:

- **Declared, then enforced at boot.** The loader checks the module against
  the digest the manifest pins, compiles it, and refuses the boot if the
  module imports a host function its `capabilities` and `credentials` do not
  grant. That is an installation error, never a workflow error.
- **The host makes the call.** Outbound HTTP goes through the deployment's
  egress (SSRF) policy and the credential's allowed domains; the credential is
  applied by the host, and a secret field never enters the module's memory.
- **Bounded runs.** Wall clock, memory pages, output bytes and host calls are
  capped per run from the manifest, up to the deployment's ceilings, and
  exceeding one fails that node run with a named error.

The tutorial is [Build a WASM module pack](/guides/wasm-module-pack/) (the
repository's `pkg/sdk/example/fetch`, an HTTP call through a credential, with
its tests); every manifest field is in
[the pack format reference](/reference/node-packs/#module-packs).

An operator installs a pack from a terminal on the server's machine, looks first,
and restarts every process:

```sh
kilasflow pack install ./enrich --sha256 "$PUBLISHED_DIGEST" --dry-run
kilasflow pack install ./enrich --sha256 "$PUBLISHED_DIGEST" --yes
```

The first command lists what the pack adds and may reach: its node type, the
hosts its manifest names, the credential types it uses and the module's
capabilities. A module with the `http` capability picks its own addresses, so
only the deployment's outbound policy and the credential's domains limit those.
Take the digest from the author's own page rather than from the download: a
`pack.sha256` that came with the files proves only that they belong together.
The command, its checks and `pack uninstall` are in
[the CLI reference](/reference/cli/#kilasflow-pack-install-uninstall-and-list).

A pack
written against the older batch contract (`sdk.Main`, items in and items out,
like `pkg/sdk/example/echo`) still installs and runs, but it sees no parameters
and can call no capability.

## Path two: the JavaScript sidecar

`sidecar/` in the repository is the host side of this boundary.
Programmatic community nodes are the ones with a real `execute()` that a
declarative pack cannot replicate. They run in Node.js processes outside the
server binary, and an operator turns that on with the `sidecar` configuration
section (disabled by default; see [the JavaScript
sidecar](/operate/javascript-sidecar/) for what to install). Host and sidecar
speak NDJSON over a Unix socket;
the child's stdout and stderr are diagnostics only and never parsed, so a
package that prints a startup banner cannot corrupt a message. The protocol is
clean-room: no community package, framework, or type definition crosses into
this repository.

Three rules govern the boundary, and each is implemented in the package:

- **One process per tenant.** `Pool` is keyed by tenant: a process started for
  tenant A is unreachable from a request for tenant B by construction. Decrypted
  secrets cross the socket into third-party JavaScript, and process isolation is
  the only isolation left once they do.
- **Deny by default.** A child frame the protocol does not expect is a host
  call, and no host call is served at this layer: the first one fails the run.
  Outbound HTTP from a community node must eventually be proxied back through
  the host's egress policy, and until that proxy exists the boundary refuses
  rather than silently widening.
- **Node failure, not engine failure.** A sidecar that crashes, hangs, or
  exceeds its memory, wall-clock, output, or frame limits fails that node run
  with a named diagnostic. The rest of the execution and the host process are
  intact.

The operator surface exists: a community package is loaded through its
`package.json` `n8n` manifest, and its nodes appear in the catalogue tagged
`sidecar` (distinct from `builtin` and `pack`). Their outbound HTTP goes
through the same egress policy a native node's does, including the credential's
allowed domains, the redirect chain and the response cap. It is off until the
`sidecar` section enables it, and it needs a Node binary the operator
supplies.

## Limits of each path

Each statement below was checked against this tree:

- **You build the module; the server does not.** There is no tooling that
  compiles a guest for you: build the `.wasm` with
  `GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build`, pin its digest in
  `module.sha256`, and seal the manifest with `nodepackgen pack`.
  `nodepackgen validate` checks the manifest and its checksum; the module's
  digest and imports are checked by `kilasflow pack install`, and by the server
  when it loads the pack.
- **The module's properties are the manifest's.** A module pack declares its
  parameters like any pack, but it cannot register load-options, dynamic
  property kinds or a custom editor surface the way a built-in node can: the
  node's shape is what its manifest says, and the module sees resolved
  parameters.
- **The ABI carries whole-numbered versions only.** A node type version such as
  `4.2` is legal in the format but not on the pack ABI, which carries an
  integer; a module pack at a fractional version is refused rather than
  truncated.
- **The sidecar is not in the default image.** The runtime image stays a
  single `CGO_ENABLED=0` Go binary on distroless. Enabling the sidecar means
  running an image with Node in it and installing the packages yourself; a
  deployment that does not enable it is unchanged.

## What the deployment looks like

The runtime image is a single `CGO_ENABLED=0` Go binary on distroless, and that
stays the default with either path. A module pack needs nothing added to it:
the module is WebAssembly its author already compiled, run by the runtime
linked into the binary. It is installed the same way a declarative pack
is: with `kilasflow pack install`, or as a directory placed under `packs.dir` with its `pack.json` and `pack.sha256`, plus
the `.wasm` file beside them. The sidecar path is wired and off by default, so
it changes nothing until an operator enables it.

With the sidecar on, a deployment is no longer a single binary: it needs a second
image or stage carrying Node 24 LTS and the operator's chosen packages. That is
why it is opt-in. The code is in `sidecar/` in the repository: protocol, per-tenant pool, limits, and the
`fixture/echo.js` node that proves the path headless.

## Licence position

The sidecar is operator-installed, never KilasFlow-distributed. KilasFlow
ships no Node.js runtime, no dependency tree, and no community package;
the operator installs Node and the packages they choose. (The Code node's
JavaScript runs on an engine linked into the binary, in worker processes the
server starts from its own executable, and never in the sidecar; see
[Code (JavaScript)](/guides/code-javascript/).) Nothing in the
protocol derives from Sustainable-Use-Licensed code, and the repository's
licence boundary (see `.pine/memory/licensing.md`) holds: no foreign source
in the tree, no foreign package in any manifest, no foreign bytes in any
shipped artifact.
