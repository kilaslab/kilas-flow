---
title: Nodes as a WebAssembly module
description: Write a node in Go when a JSON pack can’t express what it has to do.
---

A **module pack** is a node whose logic you write yourself and compile to
WebAssembly. Use one when a [JSON pack](/guides/node-authoring/) can't express
the call: you need to compute something between requests, sign them in your own
way, or reshape a response before it becomes items.

The module runs in a sandbox. It can reach the outside only through functions
the server gives it, and only those its `pack.json` asks for. The server checks
the module against that file when it starts.

Here you build one from source to a running node: the repository's example
`pkg/sdk/example/fetch`, which fetches a URL once per input item, signed with a
credential attached to the node. To build the pack you need only the Go toolchain
that the repository pins in `go.mod`, with no TinyGo and no WASI SDK. You build
the module once; the server never compiles a pack.

The rules for each manifest field are in the [module packs
reference](/reference/node-packs/#module-packs).

## 1. Write the module with `MainCall`

A pack imports the guest SDK, `github.com/kilaslab/kilas-flow/pkg/sdk` (not the
npm host SDK; [Community nodes](/guides/community-nodes/#two-sdks-different-audiences)
says why the two share a name). `sdk.MainCall` is the entry point for a node
with one output port: it reads the host's invocation envelope from stdin,
hands your function one `sdk.Call`, and writes the items you return.

<!-- snippet: source pkg/sdk/example/fetch/main.go -->
```go
package main

import (
	"errors"
	"fmt"
	"strings"

	sdk "github.com/kilaslab/kilas-flow/pkg/sdk"
)

// run fetches the configured URL once per input item.
func run(call sdk.Call) ([]sdk.Item, error) {
	url, _ := call.Parameters["url"].(string)
	if strings.TrimSpace(url) == "" {
		return nil, fmt.Errorf("the url parameter is required")
	}
	credential, _ := call.Parameters["credential"].(string)
	if strings.TrimSpace(credential) == "" {
		return nil, fmt.Errorf("the credential parameter is required")
	}

	// A non-secret field of the credential the node attached: the base URL its
	// API lives at. Reading a secret field is refused by design — the host
	// applies secrets to the request itself and never puts one in this
	// module's memory.
	base, err := sdk.CredentialField(credential, "baseUrl")
	switch {
	case err == nil:
		if base != "" {
			url = strings.TrimRight(base, "/") + "/" + strings.TrimLeft(url, "/")
		}
	case errors.Is(err, sdk.ErrNotFoundError):
		// The credential carries no base URL, so the url parameter is used as
		// the author wrote it.
	default:
		return nil, fmt.Errorf("reading the credential: %w", err)
	}

	out := make([]sdk.Item, 0, len(call.Items))
	for range call.Items {
		response, body, err := sdk.HTTP(sdk.HTTPRequest{
			Method:     "GET",
			URL:        url,
			Credential: credential,
			TimeoutMS:  10000,
		}, nil)
		if err != nil {
			return nil, fmt.Errorf("fetching %s: %w", url, err)
		}
		out = append(out, sdk.Item{JSON: map[string]any{
			"status":    response.Status,
			"body":      string(body),
			"truncated": response.Truncated,
		}})
	}
	return out, nil
}

func main() { sdk.MainCall(run) }
```

What each part relies on:

- **`call.Parameters`** are the node's parameters, already resolved by the
  host (expressions included) and validated against the manifest. The module
  never evaluates an expression itself.
- **`sdk.HTTP`** describes a request; the host sends it. The host checks the
  URL against the deployment's egress (SSRF) policy and the credential's
  allowed domains, bounds the wall clock (`TimeoutMS` can only tighten it) and
  the response size, and answers with the status, headers and body.
  `response.Truncated` says the body hit the deployment's cap.
- **`HTTPRequest.Credential`** names a credential *type*. The host resolves the
  credential of that type attached to the node and signs the request with it
  (here, with an `httpHeaderAuth` header). The secret never enters the module's
  memory.
- **`sdk.CredentialField`** reads a *non-secret* field of an attached
  credential (here an optional `baseUrl`). Asking for a secret field is
  refused with `denied`; a field the credential does not have answers
  `not_found`, which the example matches with `errors.Is(err,
  sdk.ErrNotFoundError)`. Every refusal is an `*sdk.HostError` carrying the
  host's own message, and matches `ErrDeniedError`, `ErrBlockedError`,
  `ErrTooLargeError` and the rest the same way.
- **Returning an error** fails that node run with your message; the rest of
  the execution and the server are untouched.

For more than one output port use `sdk.MainPorts`, which returns one item
slice per port in the order the manifest's `module.outputs` declares them.
Payloads use `sdk.ReadBinary` and `sdk.WriteBinary` under the `binary.read` and
`binary.write` capabilities. (`sdk.Main`, a bare items-in/items-out function,
is the older batch contract: it still runs, but it sees no parameters and can
call no capability.)

## 2. Declare it in `pack.json`

The manifest is what the operator reads and approves, and what the host
enforces: a module gets the host functions its manifest grants and nothing
else.

<!-- snippet: source pkg/sdk/example/fetch/pack.json -->
```json
{
  "type": "example.fetch",
  "version": 1,
  "displayName": "Fetch (example)",
  "description": "Fetches a URL once per input item through the host, authenticated with the attached HTTP Header Auth credential.",
  "category": "Developer",
  "parameters": [
    {
      "key": "url",
      "label": "URL",
      "description": "The URL to fetch. If the credential carries a baseUrl field, this is a path under it.",
      "kind": "string",
      "required": true
    },
    {
      "key": "credential",
      "label": "Credential type",
      "description": "Which attached credential the host applies to the request.",
      "kind": "options",
      "required": true,
      "default": "httpHeaderAuth",
      "options": [{ "value": "httpHeaderAuth", "label": "HTTP Header Auth" }]
    }
  ],
  "module": {
    "file": "fetch.wasm",
    "sha256": "0000000000000000000000000000000000000000000000000000000000000000",
    "abi": "v1",
    "mode": "item",
    "capabilities": ["http"],
    "credentials": [{ "type": "httpHeaderAuth", "required": true }],
    "limits": { "timeoutSeconds": 30, "maxHostCalls": 10 }
  }
}
```

- **`parameters`** are the node's fields in the editor, declared exactly as in
  a declarative pack. A module pack has no resource/operation cascade, so a
  parameter may not scope itself to one. A picker can
  [load its options](/guides/node-authoring/#loading-options-from-the-customers-service)
  from your API.
- **`module.capabilities`** grants host functions: `http` for `sdk.HTTP`,
  `binary.read` and `binary.write` for payloads. Left empty, the module can
  reshape items and nothing else.
- **`module.credentials`** lists the credential types the module may name in
  a request and read non-secret fields from (`sdk.CredentialField`). Each must
  exist in the build and sign an HTTP request; a database credential is
  refused, because a module's only way out is an authenticated request.
  `required: true` makes the workflow compiler refuse the node until one is
  attached.
- **`module.mode`** `item` calls the module once per input item, with the
  parameters resolved for that item; `batch` calls it once with every item.
- **`module.limits`** bounds one run (wall clock, memory pages, output bytes,
  host calls) at or below the deployment's ceilings. A field left out takes
  the shipped default.
- **`module.sha256`** pins the module's bytes. The committed template holds a
  placeholder of 64 zeros because the `.wasm` is built, not committed; the
  next step replaces it.

## 3. Build and seal it

A pack is one directory under the server's packs directory
(`packs.dir`, `KILASFLOW_PACKS_DIR`): the manifest, its `pack.sha256` checksum
sidecar, and the module beside them. From the repository root:

```sh
mkdir -p packs-local/fetch
GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -o packs-local/fetch/fetch.wasm ./pkg/sdk/example/fetch
cp pkg/sdk/example/fetch/pack.json packs-local/fetch/

# Pin the module: put its digest in module.sha256 (GNU sed; on macOS use sed -i '').
digest="$(sha256sum packs-local/fetch/fetch.wasm | cut -d' ' -f1)"
sed -i "s/0\{64\}/$digest/" packs-local/fetch/pack.json

# Write pack.sha256 over the sealed manifest, then check the directory as the loader will.
go run ./cmd/nodepackgen pack -dir packs-local/fetch
go run ./cmd/nodepackgen validate packs-local/fetch
```

Order matters: the module digest goes into the manifest first, and the
manifest's checksum is written last, because changing the manifest changes its
bytes. `nodepackgen validate` checks the manifest and the sidecar; the module's
digest and its imports are checked by the server when it loads the pack.
`internal/nodepack/example_fetch_test.go` runs these same steps against the
real loader in CI.

## 4. Install it

Build the server with its editor, which also takes Node.js and pnpm, point it at
the directory and start it:

```sh
make build-all
export KILASFLOW_ENCRYPTION_KEY="$(openssl rand -base64 32)"
KILASFLOW_PACKS_DIR=./packs-local ./bin/kilasflow
```

Keep the key: it encrypts the credentials you store, and a server started with
another one cannot read them.

A server that already has a packs directory takes the pack with `kilasflow pack
install --yes ./packs-local/fetch`, and serves it after a restart. The command
runs the checks below before it changes anything, and with `--dry-run` it only
runs them; see [the CLI
reference](/reference/cli/#kilasflow-pack-install-uninstall-and-list).

At boot the loader reads the manifest and checksum, checks the module against
`module.sha256`, compiles it, and audits its imports: every host function the
module reaches must be one its `capabilities` and `credentials` grant. A
module that imports `http_request` without `http` refuses the boot, naming the
pack and the missing capability, so a mismatch is an installation error and
never a workflow error. A pack that fails any check refuses the whole boot.

Once the server is up, **Fetch (example)** is in the editor's node picker under
Developer. Add it to a workflow, set **URL**, and attach an **HTTP Header Auth**
credential (for example `Authorization` / `Bearer …`): the run's items carry
the status and body of the response, and the request went out with the header
the host added. Scope the credential's allowed domains to the API it is for;
an empty list lets it go to any host the egress policy allows.

## 5. Test the logic with `SetHost`

The capability functions link off the `wasip1` target too. In a normal
`go test`, install a fake host with `sdk.SetHost` and call your run function
directly; the fake answers what the test needs and records what the module
asked for.

<!-- snippet: source pkg/sdk/example/fetch/main_test.go -->
```go
// fakeHost answers the two capability calls this pack makes, and records the
// request the pack asked the host to send.
type fakeHost struct {
	baseURL string // "" answers credential_field with not_found
	sent    []sdk.HTTPRequest
}

func (h *fakeHost) HTTP(request sdk.HTTPRequest, _ []byte) (sdk.HTTPResponse, []byte, *sdk.HostError) {
	h.sent = append(h.sent, request)
	return sdk.HTTPResponse{Status: 200, BodyLength: 2}, []byte("ok"), nil
}

func (h *fakeHost) CredentialField(credentialType, field string) (string, *sdk.HostError) {
	if h.baseURL == "" {
		return "", &sdk.HostError{Code: sdk.CodeNotFound, Message: "the " + credentialType + " credential has no " + field + " field"}
	}
	return h.baseURL, nil
}

func (h *fakeHost) ReadBinary(string) ([]byte, *sdk.HostError) {
	return nil, &sdk.HostError{Code: sdk.CodeDenied, Message: "not declared"}
}

func (h *fakeHost) WriteBinary(string, string, []byte) (sdk.BinaryRef, *sdk.HostError) {
	return sdk.BinaryRef{}, &sdk.HostError{Code: sdk.CodeDenied, Message: "not declared"}
}

func TestRunFetchesThroughTheHostWithTheCredential(t *testing.T) {
	host := &fakeHost{}
	sdk.SetHost(host)
	t.Cleanup(func() { sdk.SetHost(nil) })

	items, err := run(sdk.Call{
		Parameters: map[string]any{"url": "https://api.example.com/v1/me", "credential": "httpHeaderAuth"},
		Items:      []sdk.Item{{JSON: map[string]any{}}},
	})
	if err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if len(host.sent) != 1 {
		t.Fatalf("the pack sent %d requests, want 1", len(host.sent))
	}
	if got := host.sent[0]; got.URL != "https://api.example.com/v1/me" || got.Credential != "httpHeaderAuth" {
		t.Errorf("request = %+v, want the url parameter, authenticated with httpHeaderAuth", got)
	}
	if len(items) != 1 || items[0].JSON["status"] != 200 || items[0].JSON["body"] != "ok" {
		t.Errorf("items = %+v, want one item with the response", items)
	}
}
```

```sh
go test ./pkg/sdk/example/fetch
```

`SetHost` exists only in a non-`wasip1` build (the test file carries
`//go:build !wasip1`), so a module built for the sandbox always calls the real
host. A fake host proves your logic, not the sandbox, so run the built pack on a
server too before you publish it.

## Where to go next

- [Node pack format: module packs](/reference/node-packs/#module-packs): every
  `module` field and what the loader does with it.
- [Choose a path](/guides/build-nodes-for-your-api/): when a declarative pack
  is enough and when a module is worth it.
- [Test runs](/guides/test-runs/): the header every `http` host call carries,
  so your API can tell a test run from a real one.
