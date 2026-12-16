package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The placeholder carries what the import report said about it — why it
// cannot run and what to use instead — so the editor's panel shows the same
// thing without a second table. These pin what is stored, that the report
// still says it all, and that none of it leaks into an export to n8n.

const placeholderSentence = "It was imported as an unsupported placeholder"

func placeholderText(t *testing.T, node workflow.Node, key string) string {
	t.Helper()
	value, present := node.Parameters[key]
	if !present {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		t.Fatalf("parameter %q = %#v, want a string", key, value)
	}
	return text
}

func TestAPlaceholderKeepsItsReasonAndReplacement(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// nodeType is the source node's n8n type.
		nodeType    string
		typeVersion float64
		parameters  string
		// wantCause is a needle of the stored reason.
		wantCause string
		// wantType is the stored replacementType, empty for none.
		wantType string
		// wantHint is a needle of the stored replacement, empty for none.
		wantHint string
	}{
		{
			name: "a legacy node with a native successor", nodeType: "n8n-nodes-base.readBinaryFile", typeVersion: 1, parameters: `{}`,
			wantCause: `no equivalent of the n8n node "n8n-nodes-base.readBinaryFile"`,
			wantType:  "kilasflow.extractFromFile", wantHint: "Extract From File (kilasflow.extractFromFile)",
		},
		{
			name: "a node absent on purpose", nodeType: "n8n-nodes-base.executeCommand", typeVersion: 1, parameters: `{"command":"ls"}`,
			wantCause: "deliberately does not offer",
			wantType:  "kilasflow.httpRequest", wantHint: "HTTP Request node (kilasflow.httpRequest)",
		},
		{
			name: "a service with an API and no node", nodeType: "n8n-nodes-base.twilio", typeVersion: 1, parameters: `{"resource":"sms"}`,
			wantCause: `no equivalent of the n8n node "n8n-nodes-base.twilio"`,
			wantType:  "kilasflow.httpRequest", wantHint: "Twilio's REST API",
		},
		{
			name: "an agent-tool form whose step node imports", nodeType: "n8n-nodes-base.notionTool", typeVersion: 2.2, parameters: `{}`,
			wantCause: "but not its agent-tool form",
			wantType:  "kilasflow.workflowTool", wantHint: "kilasflow.notion node",
		},
		{
			// The community MCP client's step form: its agent-tool form imports
			// onto the MCP Client Tool, but a step that calls a server has no
			// counterpart here.
			name: "a community node with no counterpart", nodeType: "n8n-nodes-mcp.mcpClient", typeVersion: 1, parameters: `{}`,
			wantCause: "Install npm package n8n-nodes-mcp",
		},
		{
			name: "a gap with nothing to suggest", nodeType: "n8n-nodes-base.noSuchNode", typeVersion: 3, parameters: `{}`,
			wantCause: `no equivalent of the n8n node "n8n-nodes-base.noSuchNode"`,
		},
		{
			// A mapped node refused for one setting keeps the refusal as its
			// reason, with no sentence of advice: the refusal is the advice.
			// It suggests its own native node, set up again.
			name: "a mapped node refused for a setting", nodeType: "n8n-nodes-base.slack", typeVersion: 1, parameters: `{"channel":"C0123456789","as_user":true}`,
			wantCause: "this Slack node is version 1",
			wantType:  "kilasflow.slack",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(test.nodeType, test.typeVersion, test.parameters))
			node := nodeByName(result.Document, "Legacy")
			if node.Type != n8n.UnsupportedNodeType {
				t.Fatalf("imported as %q, want the unsupported placeholder", node.Type)
			}

			cause := placeholderText(t, node, "reason")
			if !strings.Contains(cause, test.wantCause) {
				t.Errorf("stored reason = %q, want it to contain %q", cause, test.wantCause)
			}
			if got := placeholderText(t, node, "replacementType"); got != test.wantType {
				t.Errorf("stored replacementType = %q, want %q", got, test.wantType)
			}
			hint := placeholderText(t, node, "replacement")
			if test.wantHint == "" {
				if _, present := node.Parameters["replacement"]; present {
					t.Errorf("stored replacement = %q, want none", hint)
				}
			} else if !strings.Contains(hint, test.wantHint) {
				t.Errorf("stored replacement = %q, want it to contain %q", hint, test.wantHint)
			}

			blocking := blockingFor(result, "Legacy")
			if len(blocking) != 1 {
				t.Fatalf("blocking issues = %#v, want exactly one", blocking)
			}
			issue := blocking[0]
			// The report says the same: the cause as its reason, and the
			// suggestion beside it rather than inside it.
			if !strings.HasPrefix(issue.Reason, cause) {
				t.Errorf("report reason = %q, want it to start with the stored cause %q", issue.Reason, cause)
			}
			if issue.Replacement != hint || issue.ReplacementType != test.wantType {
				t.Errorf("report replacement = %q (%q), want the stored %q (%q)", issue.Replacement, issue.ReplacementType, hint, test.wantType)
			}
			if hint != "" && strings.Contains(issue.Reason, hint) {
				t.Errorf("report reason = %q repeats the suggestion, which has a field of its own", issue.Reason)
			}
			// The panel says the consequence itself, and shows the suggestion
			// on its own, so neither is repeated in the stored cause.
			if strings.Contains(cause, placeholderSentence) {
				t.Errorf("stored reason = %q repeats the placeholder sentence", cause)
			}
			if hint != "" && strings.Contains(cause, hint) {
				t.Errorf("stored reason = %q repeats the suggestion", cause)
			}
		})
	}
}

// An export to n8n gives back the node n8n wrote, and nothing the importer
// added for the editor: a key the source did not have would be a parameter
// n8n's node does not know.
func TestAPlaceholderWithAReplacementExportsTheOriginalNodeUnchanged(t *testing.T) {
	t.Parallel()

	const source = `{
	  "name": "Round trip",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Twilio","type":"n8n-nodes-base.twilio","typeVersion":1,"position":[220,40],
	     "parameters":{"resource":"sms","operation":"send","from":"+15550000001","to":"+15550000002","message":"hi"},
	     "credentials":{"twilioApi":{"id":"7","name":"Twilio account"}},
	     "notes":"texts the on-call","notesInFlow":true,"retryOnFail":true,"maxTries":3,"onError":"continueRegularOutput"},
	    {"id":"c","name":"Shell","type":"n8n-nodes-base.executeCommand","typeVersion":1,"position":[440,40],"parameters":{"command":"echo hi"}}
	  ],
	  "connections": {
	    "Manual": {"main": [[{"node":"Twilio","type":"main","index":0}]]},
	    "Twilio": {"main": [[{"node":"Shell","type":"main","index":0}]]}
	  }
	}`
	result := importFixture(t, source)
	for _, name := range []string{"Twilio", "Shell"} {
		if node := nodeByName(result.Document, name); placeholderText(t, node, "replacementType") == "" {
			t.Fatalf("%s carries no replacement, so this test proves nothing", name)
		}
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var want struct {
		Nodes []map[string]any `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(source), &want); err != nil {
		t.Fatal(err)
	}
	for _, original := range want.Nodes[1:] {
		var got map[string]any
		for _, candidate := range exported.Document.Nodes {
			if candidate.Name == original["name"] {
				encoded, err := json.Marshal(candidate)
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !reflect.DeepEqual(got, original) {
			t.Errorf("exported %v\n got: %#v\nwant: %#v", original["name"], got, original)
		}
	}
	if len(exported.Document.Connections["Twilio"]["main"]) != 1 {
		t.Errorf("connections = %#v, want the wire from Twilio kept", exported.Document.Connections)
	}

	// And back again: a second import stores the same explanation, so a
	// workflow that went to n8n and returned loses nothing in the editor.
	encoded, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatal(err)
	}
	again := importFixture(t, string(encoded))
	for _, name := range []string{"Twilio", "Shell"} {
		first, second := nodeByName(result.Document, name), nodeByName(again.Document, name)
		for _, key := range []string{"reason", "replacement", "replacementType"} {
			if !reflect.DeepEqual(first.Parameters[key], second.Parameters[key]) {
				t.Errorf("%s %s after a round trip = %#v, want %#v", name, key, second.Parameters[key], first.Parameters[key])
			}
		}
	}
}

// A paste is the same import, so a pasted placeholder says the same.
func TestAPastedPlaceholderKeepsItsReplacement(t *testing.T) {
	t.Parallel()

	const fragment = `{"nodes":[{"id":"x","name":"Tweet","type":"n8n-nodes-base.twitter","typeVersion":2,"position":[0,0],"parameters":{"text":"hi"}}],"connections":{}}`
	result, err := n8n.ImportFragment([]byte(fragment), registry(t))
	if err != nil {
		t.Fatalf("ImportFragment() error = %v", err)
	}
	node := nodeByName(result.Document, "Tweet")
	if got := placeholderText(t, node, "replacementType"); got != "kilasflow.httpRequest" {
		t.Fatalf("pasted replacementType = %q, want kilasflow.httpRequest", got)
	}
	if !strings.Contains(placeholderText(t, node, "reason"), "n8n-nodes-base.twitter") {
		t.Fatalf("pasted reason = %q, want it to name the source type", placeholderText(t, node, "reason"))
	}
}

// A vector store's placeholder keeps the store's mode for its suggestion, so
// Replace builds the native store in the role the n8n store played (an agent's
// tool here) and its wires have ports to land on. Export still gives n8n back
// its own node, without the key.
func TestAVectorStorePlaceholderKeepsTheModeForItsSuggestion(t *testing.T) {
	t.Parallel()

	const source = `{
	  "name": "RAG",
	  "nodes": [
	    {"id":"a","name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Weaviate","type":"@n8n/n8n-nodes-langchain.vectorStoreWeaviate","typeVersion":1.1,"position":[0,200],
	     "parameters":{"mode":"retrieve-as-tool","toolName":"kb","weaviateCollection":{"__rl":true,"value":"Docs","mode":"list"}}},
	    {"id":"c","name":"Embeddings","type":"@n8n/n8n-nodes-langchain.embeddingsOpenAi","typeVersion":1.2,"position":[0,400],"parameters":{}}
	  ],
	  "connections": {
	    "Weaviate": {"ai_tool": [[{"node":"Agent","type":"ai_tool","index":0}]]},
	    "Embeddings": {"ai_embedding": [[{"node":"Weaviate","type":"ai_embedding","index":0}]]}
	  }
	}`
	result := importFixture(t, source)
	store := nodeByName(result.Document, "Weaviate")
	if store.Type != n8n.UnsupportedNodeType {
		t.Fatalf("imported as %q, want the placeholder", store.Type)
	}
	if got := placeholderText(t, store, "replacementType"); got != "kilasflow.vectorStoreQdrant" {
		t.Fatalf("replacementType = %q, want the Qdrant store", got)
	}
	if got, want := store.Parameters["replacementParameters"], map[string]any{"mode": "retrieve-as-tool"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("replacementParameters = %#v, want %#v", got, want)
	}
	// Both wires reached the placeholder, for Replace to move.
	wired := 0
	for _, connection := range result.Document.Connections {
		if connection.Source.NodeID == store.ID || connection.Target.NodeID == store.ID {
			wired++
		}
	}
	if wired != 2 {
		t.Fatalf("wires at the placeholder = %d, want the tool and the embeddings wire", wired)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name != "Weaviate" {
			continue
		}
		if _, leaked := candidate.Parameters["replacementParameters"]; leaked {
			t.Fatalf("exported parameters = %#v, want n8n's own", candidate.Parameters)
		}
		if candidate.Parameters["mode"] != "retrieve-as-tool" {
			t.Fatalf("exported mode = %#v, want the source's", candidate.Parameters["mode"])
		}
	}

	// A store whose suggestion carries nothing stores nothing.
	plain := nodeByName(importFixture(t, legacyNodeFixture("n8n-nodes-base.twilio", 1, `{}`)).Document, "Legacy")
	if _, present := plain.Parameters["replacementParameters"]; present {
		t.Fatalf("twilio placeholder stores replacementParameters %#v, want none", plain.Parameters["replacementParameters"])
	}
}
