package webhook_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const shelfNodeType = "test.shelf"

// registerShelf adds a node with the ports of an insert-mode vector store: only
// documents go in, so nothing but a data loader can start it. It answers with
// the texts it was handed.
func registerShelf(t *testing.T, h harness) {
	t.Helper()
	if err := h.registry.Register(node.Definition{
		Type: shelfNodeType, Version: workflow.V(1), DisplayName: "Shelf", Category: "Test", Group: []node.NodeGroup{node.GroupTransform},
		Inputs:  []workflow.Port{{Name: "document", Kind: workflow.ConnectionDocument, Required: true}},
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}, ExecutorID: shelfNodeType,
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := h.executors.Register(shelfNodeType, engine.ExecutorFunc(func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		texts := make([]any, 0, len(input["document"]))
		for _, document := range input["document"] {
			texts = append(texts, document.JSON["text"])
		}
		return workflow.NodeOutput{{{JSON: map[string]any{"stored": texts}}}}, nil
	})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
}

// shelved is a data loader and the shelf it feeds, started by the node named.
func shelved(document workflow.Document, from string, after ...workflow.Node) workflow.Document {
	document.Nodes = append(document.Nodes,
		workflow.Node{ID: "loader", Name: "Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1)},
		workflow.Node{ID: "shelf", Name: "Shelf", Type: shelfNodeType, TypeVersion: workflow.V(1)})
	document.Nodes = append(document.Nodes, after...)
	connect := func(kind workflow.ConnectionKind, source, sourcePort, target, targetPort string) {
		document.Connections = append(document.Connections, workflow.Connection{ID: source + "-" + target, Kind: kind,
			Source: workflow.Endpoint{NodeID: source, Port: sourcePort}, Target: workflow.Endpoint{NodeID: target, Port: targetPort}})
	}
	connect(workflow.ConnectionMain, from, "main", "loader", "main")
	connect(workflow.ConnectionDocument, "loader", "document", "shelf", "document")
	previous := "shelf"
	for _, next := range after {
		connect(workflow.ConnectionMain, previous, "main", next.ID, "main")
		previous = next.ID
	}
	return document
}

func textNode() workflow.Node {
	return workflow.Node{ID: "text", Name: "Text", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"text": "opening hours"}}}
}

func succeededNodes(record execution.Record) []string {
	var ran []string
	for _, run := range record.NodeRuns {
		if run.Status == execution.StatusSucceeded {
			ran = append(ran, run.NodeID)
		}
	}
	return ran
}

// A trigger that starts a data loader starts the store the loader feeds, on
// every path a request can take, and what the store answers reaches the nodes
// after it. The run used to end at the loader and still read succeeded, having
// stored nothing.
func TestARequestReachesTheStoreItsDataLoaderFeeds(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		registerShelf(t, h)
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		router, base := h.endpointServer(t)
		for _, mode := range []string{"durable", "automatic", "fast"} {
			t.Run(mode, func(t *testing.T) {
				parameters := fastEndpoint("/"+mode, nil)
				withExecution(parameters, mode)
				document := endpointDocument(mode, parameters, textNode())
				active := h.activate(t, shelved(document, "text", respondNode(`{{ JSON.stringify($json.stored) }}`, 201)))
				before := h.queuedCount()
				response := call(router, base+"/v1/"+mode)
				if response.Code != http.StatusCreated || strings.TrimSpace(response.Body.String()) != `["opening hours"]` {
					t.Fatalf("answer = %d %s, want 201 with the stored text", response.Code, response.Body)
				}
				if queued := h.queuedCount() - before; (queued == 1) != (mode == "durable") {
					t.Errorf("%d runs were queued", queued)
				}
				ran := succeededNodes(h.stored(t, active.ID, 1)[0])
				for _, want := range []string{"loader", "shelf", "respond"} {
					if !slices.Contains(ran, want) {
						t.Errorf("nodes that ran = %v, want %s among them", ran, want)
					}
				}
			})
		}
	})
}

// The run is prepared again when it goes on after a pause, from the trigger its
// checkpoint names, so the loader's store has to be part of it there too.
func TestAStoreFedAfterAPauseIsReached(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		registerShelf(t, h)
		h, _ = fastHarness(t, h, engine.FastOptions{})
		wait := workflow.Node{ID: "wait", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"resume": "timeInterval", "amount": float64(0.2), "unit": "seconds"}}
		active := h.activate(t, shelved(webhookDocument("Pause", map[string]any{
			"path": "pause", "httpMethod": http.MethodPost, "responseMode": "immediate", "responseCode": float64(202),
		}, textNode(), wait), "wait"))
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
		if recorder.Code != http.StatusAccepted {
			t.Fatalf("delivery = %d %s", recorder.Code, recorder.Body)
		}
		record := h.stored(t, active.ID, 1)[0]
		var output map[string]any
		_ = json.Unmarshal(record.Output, &output)
		if record.Status != execution.StatusSucceeded || !slices.Contains(succeededNodes(record), "shelf") || !strings.Contains(fmt.Sprint(output), "opening hours") {
			t.Fatalf("run = %s, nodes %v, output %s", record.Status, succeededNodes(record), record.Output)
		}
	})
}
