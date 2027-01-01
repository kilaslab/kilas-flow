package nodes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// An AI model's API takes a picture as one base64 text, and the step only gave
// an object around it, so a workflow written for n8n sent "[object Object]".
func TestExtractFromFileWritesAFileAsBase64Text(t *testing.T) {
	store := binaryStore(t)
	ref, err := store.Put("a.png", "image/png", strings.NewReader("raw bytes"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(as any) any {
		t.Helper()
		parameters := map[string]any{"operation": "binaryToProperty", "destinationKey": "data"}
		if as != nil {
			parameters["base64As"] = as
		}
		out, err := nodes.ExecuteExtractFromFileForTest(context.Background(), workflow.IRNode{Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1), Parameters: parameters},
			workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": ref}}}}, engine.Request{Binaries: store})
		if err != nil {
			t.Fatal(err)
		}
		return out[0][0].JSON["data"]
	}
	if got := run("text"); got != "cmF3IGJ5dGVz" {
		t.Errorf("as text: %#v", got)
	}
	// A step saved before the setting existed keeps its object.
	for _, as := range []any{nil, "object"} {
		if got, _ := run(as).(map[string]any); got["dataBase64"] != "cmF3IGJ5dGVz" || got["mimeType"] != "image/png" {
			t.Errorf("base64As %v: %#v", as, got)
		}
	}
}
