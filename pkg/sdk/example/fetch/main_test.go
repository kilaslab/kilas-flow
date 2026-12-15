//go:build !wasip1

// The pack's logic, tested on the developer's machine with a fake host. SetHost
// exists only off the wasip1 target, so this file does too; the sandbox itself
// is the host's tests' business (internal/wasmpack builds and runs this module).
package main

import (
	"testing"

	sdk "github.com/kilaslab/kilas-flow/pkg/sdk"
)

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

func TestRunJoinsTheURLToTheCredentialsBaseURL(t *testing.T) {
	host := &fakeHost{baseURL: "https://api.example.com/"}
	sdk.SetHost(host)
	t.Cleanup(func() { sdk.SetHost(nil) })

	if _, err := run(sdk.Call{
		Parameters: map[string]any{"url": "/v1/me", "credential": "httpHeaderAuth"},
		Items:      []sdk.Item{{JSON: map[string]any{}}},
	}); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if got := host.sent[0].URL; got != "https://api.example.com/v1/me" {
		t.Errorf("URL = %q, want the path joined to the credential's baseUrl", got)
	}
}

func TestRunRefusesAMissingURL(t *testing.T) {
	sdk.SetHost(&fakeHost{})
	t.Cleanup(func() { sdk.SetHost(nil) })

	if _, err := run(sdk.Call{Parameters: map[string]any{"credential": "httpHeaderAuth"}}); err == nil {
		t.Fatal("run() without a url succeeded, want an error")
	}
}
