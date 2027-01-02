package nodes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// respondFixture runs the Respond to Webhook node and returns the response it
// published, decoded, or the error that failed the run.
func respondFixture(t *testing.T, parameters map[string]any, items []workflow.Item, store engine.BinaryStore) (map[string]any, error) {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Lookup(nodes.RespondNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Respond to Webhook node is not registered")
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup(definition.ExecutorID)
	var published []json.RawMessage
	request := engine.Request{Binaries: store, Events: func(event engine.NodeEvent) {
		if event.Name == engine.ResponseEventName {
			published = append(published, event.Detail)
		}
	}}
	output, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "respond", Name: "Respond", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
	}, workflow.NodeInput{"main": items}, request)
	if err != nil {
		return nil, err
	}
	if len(output) != 1 || len(output[0]) != len(items) {
		t.Fatalf("output = %#v, want the items passed through", output)
	}
	if len(published) != 1 {
		t.Fatalf("published %d responses, want one", len(published))
	}
	var detail map[string]any
	if err := json.Unmarshal(published[0], &detail); err != nil {
		t.Fatalf("response detail %s: %v", published[0], err)
	}
	return detail, nil
}

// storedFile puts a file in the store and returns the reference an item carries.
func storedFile(t *testing.T, store engine.BinaryStore, name, mediaType string, contents []byte) workflow.BinaryRef {
	t.Helper()
	reference, err := store.Put(name, mediaType, bytes.NewReader(contents))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	return reference
}

func TestRespondWithABinaryFilePublishesItsReferenceAndDescribesIt(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	payload := []byte{0x25, 'P', 'D', 'F', 0x00, 0xff, 0x10}
	reference := storedFile(t, store, "invoice.pdf", "application/pdf", payload)
	items := []workflow.Item{{JSON: map[string]any{"id": 1}, Binary: map[string]workflow.BinaryRef{"data": reference}}}

	detail, err := respondFixture(t, map[string]any{"respondWith": "binary"}, items, store)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	file, _ := detail["binary"].(map[string]any)
	if file["id"] != reference.ID {
		t.Fatalf("binary = %#v, want the item's reference %q", detail["binary"], reference.ID)
	}
	if size, _ := file["size"].(float64); int(size) != len(payload) {
		t.Errorf("size = %#v, want the stored %d bytes", file["size"], len(payload))
	}
	if detail["body"] != "" {
		t.Errorf("body = %#v, want no body: the bytes never enter the published response", detail["body"])
	}
	headers, _ := detail["headers"].(map[string]any)
	if headers["Content-Type"] != "application/pdf" {
		t.Errorf("Content-Type = %#v, want the file's type", headers["Content-Type"])
	}
	if headers["Content-Disposition"] != `attachment; filename=invoice.pdf` {
		t.Errorf("Content-Disposition = %#v, want the file's name", headers["Content-Disposition"])
	}
	if code, _ := detail["statusCode"].(float64); code != 200 {
		t.Errorf("statusCode = %#v, want 200", detail["statusCode"])
	}
}

func TestRespondWithABinaryFileKeepsTheAuthorsOwnHeaders(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	reference := storedFile(t, store, "report.csv", "text/csv", []byte("a,b\n1,2\n"))
	items := []workflow.Item{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}

	detail, err := respondFixture(t, map[string]any{
		"respondWith": "binary",
		// Lower-case names still count as the author's: headers are not case
		// sensitive, and a second Content-Type beside the author's would let
		// whichever is copied last win.
		"responseHeaders": map[string]any{"content-type": "text/plain; charset=utf-8", "content-disposition": "inline"},
	}, items, store)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	headers, _ := detail["headers"].(map[string]any)
	if len(headers) != 2 || headers["content-type"] != "text/plain; charset=utf-8" || headers["content-disposition"] != "inline" {
		t.Errorf("headers = %#v, want only the author's two", headers)
	}
}

func TestRespondWithABinaryFileChoosesWhichFile(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	invoice := storedFile(t, store, "invoice.pdf", "application/pdf", []byte("pdf"))
	photo := storedFile(t, store, "photo.png", "image/png", []byte("png"))
	unnamed := storedFile(t, store, "", "", []byte("raw"))

	for name, testCase := range map[string]struct {
		parameters map[string]any
		files      map[string]workflow.BinaryRef
		want       string
		wantError  string
	}{
		"automatic takes the only file, whatever its property": {
			parameters: map[string]any{"responseDataSource": "automatic"},
			files:      map[string]workflow.BinaryRef{"attachment_0": photo}, want: photo.ID,
		},
		"automatic prefers data among several": {
			parameters: map[string]any{},
			files:      map[string]workflow.BinaryRef{"data": invoice, "thumbnail": photo}, want: invoice.ID,
		},
		"automatic refuses to guess among several without data": {
			parameters: map[string]any{},
			files:      map[string]workflow.BinaryRef{"front": invoice, "back": photo},
			wantError:  "several files (back, front)",
		},
		"automatic with no file": {
			parameters: map[string]any{}, files: nil, wantError: "carries no file",
		},
		"set reads the named property": {
			parameters: map[string]any{"responseDataSource": "set", "inputFieldName": "thumbnail"},
			files:      map[string]workflow.BinaryRef{"data": invoice, "thumbnail": photo}, want: photo.ID,
		},
		"set resolves an expression per item": {
			parameters: map[string]any{"responseDataSource": "set", "inputFieldName": map[string]any{"mode": "expression", "value": "{{ $json.which }}"}},
			files:      map[string]workflow.BinaryRef{"data": invoice, "thumbnail": photo}, want: photo.ID,
		},
		"set by an expression that finds nothing is not the file under data": {
			parameters: map[string]any{"responseDataSource": "set", "inputFieldName": expr("{{ $json.missing }}")},
			files:      map[string]workflow.BinaryRef{"data": invoice},
			wantError:  "inputFieldName is an expression that came out empty",
		},
		"set with a missing property names what the item has": {
			parameters: map[string]any{"responseDataSource": "set", "inputFieldName": "receipt"},
			files:      map[string]workflow.BinaryRef{"data": invoice},
			wantError:  `no binary property "receipt"; it carries data`,
		},
		"a file with no name or type is sent as an anonymous download": {
			parameters: map[string]any{},
			files:      map[string]workflow.BinaryRef{"data": unnamed}, want: unnamed.ID,
		},
	} {
		t.Run(name, func(t *testing.T) {
			parameters := map[string]any{"respondWith": "binary"}
			for key, value := range testCase.parameters {
				parameters[key] = value
			}
			items := []workflow.Item{{JSON: map[string]any{"which": "thumbnail"}, Binary: testCase.files}}
			detail, err := respondFixture(t, parameters, items, store)
			if testCase.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantError) {
					t.Fatalf("Execute() error = %v, want one containing %q", err, testCase.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			file, _ := detail["binary"].(map[string]any)
			if file["id"] != testCase.want {
				t.Errorf("binary = %#v, want %q", detail["binary"], testCase.want)
			}
			if testCase.want == unnamed.ID {
				headers, _ := detail["headers"].(map[string]any)
				if headers["Content-Type"] != "application/octet-stream" {
					t.Errorf("Content-Type = %#v, want application/octet-stream", headers["Content-Type"])
				}
				if headers["Content-Disposition"] != "attachment" {
					t.Errorf("Content-Disposition = %#v, want a bare attachment without a name", headers["Content-Disposition"])
				}
			}
		})
	}
}

// Only the first item answers the caller, so a later item without a file
// does not fail a response it takes no part in.
func TestRespondWithABinaryFileReadsOnlyTheFirstItem(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	reference := storedFile(t, store, "a.txt", "text/plain", []byte("a"))
	items := []workflow.Item{
		{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}},
		{JSON: map[string]any{}},
	}
	detail, err := respondFixture(t, map[string]any{"respondWith": "binary"}, items, store)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if file, _ := detail["binary"].(map[string]any); file["id"] != reference.ID {
		t.Fatalf("binary = %#v, want the first item's file", detail["binary"])
	}
}

func TestRespondWithABinaryFileFailsWithoutStorage(t *testing.T) {
	t.Parallel()

	items := []workflow.Item{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{
		"data": {ID: "bin_1", FileName: "a.pdf", MediaType: "application/pdf", Size: 3},
	}}}
	_, err := respondFixture(t, map[string]any{"respondWith": "binary"}, items, nil)
	if !errors.Is(err, binary.ErrNotConfigured) {
		t.Fatalf("Execute() error = %v, want binary.ErrNotConfigured naming the setting", err)
	}
}

// A reference whose contents this run does not hold — pinned data, or a file
// another execution stored — fails the run with the reason, rather than
// reaching the caller as an unexplained 500.
func TestRespondWithABinaryFileFailsWhenTheRunDoesNotHoldIt(t *testing.T) {
	t.Parallel()

	items := []workflow.Item{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{
		"data": {ID: "bin_pinned", FileName: "a.pdf", MediaType: "application/pdf", Size: 3},
	}}}
	_, err := respondFixture(t, map[string]any{"respondWith": "binary"}, items, binaryStore(t))
	if err == nil || !strings.Contains(err.Error(), "not held by this run") {
		t.Fatalf("Execute() error = %v, want the missing contents named", err)
	}
}

func TestRespondToWebhookValidatesABinaryResponse(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.RespondNodeType, workflow.V(1))
	for name, testCase := range map[string]struct {
		parameters map[string]any
		wantError  string
	}{
		"automatic":                    {parameters: map[string]any{"respondWith": "binary"}},
		"named":                        {parameters: map[string]any{"respondWith": "binary", "responseDataSource": "set", "inputFieldName": "file"}},
		"named by expression":          {parameters: map[string]any{"respondWith": "binary", "responseDataSource": "set", "inputFieldName": map[string]any{"mode": "expression", "value": "{{ $json.f }}"}}},
		"named without a name":         {parameters: map[string]any{"respondWith": "binary", "responseDataSource": "set", "inputFieldName": " "}, wantError: "needs the property's name"},
		"an unknown source":            {parameters: map[string]any{"respondWith": "binary", "responseDataSource": "url"}, wantError: `responseDataSource "url"`},
		"a signed token stays refused": {parameters: map[string]any{"respondWith": "jwt"}, wantError: "JWT"},
	} {
		t.Run(name, func(t *testing.T) {
			err := definition.Validate(workflow.Node{ID: "r", Type: nodes.RespondNodeType, Parameters: testCase.parameters})
			if testCase.wantError == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), testCase.wantError) {
				t.Fatalf("Validate() error = %v, want one containing %q", err, testCase.wantError)
			}
		})
	}
}
