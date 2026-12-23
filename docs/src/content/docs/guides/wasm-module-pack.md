---
title: Nodes as a WebAssembly module
description: Write a node in Go when a JSON pack can’t express what it has to do.
---

Write a module when a [JSON pack](/guides/node-authoring/) can't do the job: you compute
something between two requests, sign them in your own way, or reshape an answer. You write
Go and compile it to WebAssembly. The module runs in a sandbox, and can only do what its
`pack.json` asks for.

This guide builds the repository's example `pkg/sdk/example/fetch`, which fetches an
address for each item. You need the Go version from the repository's `go.mod`, and nothing
else.

## 1. Write the module

The Go package `github.com/kilaslab/kilas-flow/pkg/sdk` is for writing nodes. It is not the
npm package `@kilaslab/flow-sdk`, which [calls the server's API](/guides/sdk/).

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

- **`sdk.MainCall`** runs your function and returns its items. For more than one output,
  use `sdk.MainPorts`, which returns a list for each.
- **`call.Parameters`** has the node's fields, with expressions already worked out.
- **`sdk.HTTP`** asks the server to send a request. The server's outbound policy and the
  credential's domains apply. `TimeoutMS` can only shorten the time limit.
  `response.Truncated` says that the answer was too large and was cut.
- **`Credential`** names a credential type. The server signs the request with the
  credential on the node, and the module never sees the secret.
- **`sdk.CredentialField`** reads a field that is not secret. A secret field answers
  `denied`, and a missing one `not_found`. Compare errors with `errors.Is` and
  `sdk.ErrDeniedError`, `ErrNotFoundError`, `ErrBlockedError` or `ErrTooLargeError`.
- **`sdk.ReadBinary`** and **`sdk.WriteBinary`** read and write files.
- **An error** that you return fails the node, with your message.

An older module that uses `sdk.Main` still runs, but it gets no parameters and can't call
the server.

## 2. Declare it in `pack.json`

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

The zeros in `sha256` are a placeholder. The next step replaces them.

- **`capabilities`** lists what the module may do: `http`, `binary.read` and
  `binary.write`. Without any, it can only change items.
- **`credentials`** lists the types it may sign with. `required: true` means that the node
  needs one.
- **`mode`** is `item` to run the module once for each item, or `batch` to run it once with
  all of them.
- **`limits`** bounds one run.

[Module packs](/reference/node-packs/#module-packs) has every field, with the defaults and
the highest limits. A parameter can also [load its choices from your
API](/guides/node-authoring/#loading-options-from-the-customers-service).

## 3. Build and seal it

From the repository's root:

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

Keep this order. The module's checksum goes into `pack.json`, and `nodepackgen pack` then
writes the checksum of `pack.json`. Repeat all of it after each change.

`nodepackgen validate` does not look inside the module. The server does that when it loads
the pack.

## 4. Install it

To try it on your own machine, start a server from the repository. This also takes Node.js
and pnpm:

```sh
make build-all
export KILASFLOW_ENCRYPTION_KEY="$(openssl rand -base64 32)"
KILASFLOW_PACKS_DIR=./packs-local ./bin/kilasflow
```

Keep the key. Without it, nobody can read the credentials you store on this server.

For a server you already have, run `kilasflow pack install --yes ./packs-local/fetch` there
and restart. `--dry-run` only checks. See [Publishing and
installation](/guides/build-nodes-for-your-api/#publishing-and-installation).

If the module needs a capability that `pack.json` doesn't list, the server does not start,
and names the pack and the capability.

Now find **Fetch (example)** under Developer in the node picker. Set **URL** and attach an
**HTTP Header Auth** credential, for example `Authorization` with `Bearer …`. Set the
credential's allowed domains to your API. An empty list lets it go to any host the server
may call.

## 5. Test the logic with `SetHost`

In a normal `go test`, `sdk.SetHost` puts a fake server behind the module, so you can call
your function directly:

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

The test file needs `//go:build !wasip1`, because `SetHost` does not exist in a module. This
tests your logic and not the sandbox, so run the built pack on a server too.
