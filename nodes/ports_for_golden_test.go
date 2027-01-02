package nodes_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The editor cannot call node.Definition.PortsFor: it is a Go function, not
// data (`json:"-"`). web/src/lib/workflow-editor/ports.ts therefore mirrors the
// rules by hand, and a hand-written mirror drifts silently — the canvas drew
// every mode-dependent vector store and embeddings node with its static main
// ports until BUG-pc284d.
//
// testdata/ports_for.golden.json is what both sides are held to. This test
// recomputes it from the real registry and fails on any difference;
// ports.golden.test.ts feeds the same cases to resolvedPorts. A change to PortsFor fails here until
// the golden is regenerated (go test ./nodes -run TestPortsForGolden
// -update-ports-golden), and then fails the web suite until ports.ts follows.
var updatePortsGolden = flag.Bool("update-ports-golden", false, "rewrite nodes/testdata/ports_for.golden.json from the registry")

const portsGoldenPath = "testdata/ports_for.golden.json"

// portsGoldenMirroredByHand are the node types whose PortsFor ports.ts mirrors
// with tests of their own (ports.test.ts, 'resolvedPorts'). They are not in the
// golden because their labels are localised or their rule sets are parsed from
// free-form JSON. Listing a type here is a decision that ports.ts has a case for
// it.
var portsGoldenMirroredByHand = map[string]string{
	nodes.SwitchNodeType:    "switchOutputs in ports.ts",
	"kilasflow.merge":       "mergeInputs in ports.ts",
	nodes.DatastoreNodeType: "datastoreOutputs in ports.ts",
	// The classifier's categories, mirrored the way the Switch's rules are:
	// free-form rows the golden cannot enumerate, and the Other branch.
	nodes.TextClassifierNodeType: "classifierOutputs in ports.ts",
	// Only version 2 resolves its ports, and the golden resolves version 1, so
	// ports.ts mirrors it by version with tests of its own.
	nodes.ChainSummarizationNodeType: "summarizationInputs in ports.ts",
	// Only version 2 resolves its outputs (one per category), and the golden
	// resolves version 1, so ports.ts mirrors it by version with tests of its
	// own.
	nodes.SentimentAnalysisNodeType: "sentimentOutputs in ports.ts",
}

// portsGoldenNeighbours are node types the golden carries static ports for
// without resolving them: the nodes an n8n RAG template wires to a vector store
// or an embeddings node, so the web suite can place a store beside its real
// neighbours.
var portsGoldenNeighbours = []string{
	nodes.DocumentLoaderNodeType,
	nodes.TextSplitterNodeType,
	nodes.VectorStoreToolNodeType,
	"kilasflow.lmChatOpenAi",
	"kilasflow.manual",
}

type portsGolden struct {
	Comment     string                       `json:"comment"`
	Definitions map[string]portsGoldenStatic `json:"definitions"`
	Cases       []portsGoldenCase            `json:"cases"`
}

// portsGoldenStatic is what the node-types API serves for a type: the ports of
// an unconfigured node.
type portsGoldenStatic struct {
	Inputs  []workflow.Port `json:"inputs"`
	Outputs []workflow.Port `json:"outputs"`
}

// portsGoldenCase is one configuration and the ports Go resolves for it.
// Parameters is deliberately not omitempty: null, {} and a missing map are
// different documents on the wire.
type portsGoldenCase struct {
	Name       string          `json:"name"`
	NodeType   string          `json:"nodeType"`
	Parameters map[string]any  `json:"parameters"`
	Inputs     []workflow.Port `json:"inputs"`
	Outputs    []workflow.Port `json:"outputs"`
}

// portsGoldenStoreParameters are the configurations every vector store is
// resolved for. The values are what a JSON document delivers (numbers are float64), and
// the list spans every spelling vectorStoreModeOf accepts, the `operation`
// fallback, and the shapes it must not trip over.
type portsGoldenParameterCase struct {
	name       string
	parameters map[string]any
}

// portsGoldenKey is the identity of a configuration, so a derived case is not
// written twice beside a listed one.
func portsGoldenKey(t *testing.T, parameters map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(parameters)
	if err != nil {
		t.Fatalf("encoding %v: %v", parameters, err)
	}
	return string(encoded)
}

var portsGoldenStoreParameters = []portsGoldenParameterCase{
	{"no parameters", nil},
	{"empty parameters", map[string]any{}},
	{"operation insert", map[string]any{"operation": "insert"}},
	{"operation search", map[string]any{"operation": "search"}},
	{"operation delete", map[string]any{"operation": "delete"}},
	{"operation retrieve stays a search", map[string]any{"operation": "retrieve"}},
	{"operation getMany", map[string]any{"operation": "getMany"}},
	{"operation retrieve-as-tool", map[string]any{"operation": "retrieve-as-tool"}},
	{"operation unknown", map[string]any{"operation": "frobnicate"}},
	{"mode insert", map[string]any{"mode": "insert"}},
	{"mode Insert", map[string]any{"mode": "Insert"}},
	{"mode insert with a search operation", map[string]any{"mode": "insert", "operation": "search"}},
	{"mode getMany", map[string]any{"mode": "getMany"}},
	{"mode GETMANY", map[string]any{"mode": "GETMANY"}},
	{"mode get_many", map[string]any{"mode": "get_many"}},
	{"mode load", map[string]any{"mode": "load"}},
	{"mode search", map[string]any{"mode": "search"}},
	{"mode retrieve", map[string]any{"mode": "retrieve"}},
	{"mode Retrieve", map[string]any{"mode": "Retrieve"}},
	{"mode retrieve padded", map[string]any{"mode": "  retrieve  "}},
	{"mode retrieve over a search operation", map[string]any{"mode": "retrieve", "operation": "search"}},
	{"mode retrieve-as-tool", map[string]any{"mode": "retrieve-as-tool"}},
	{"mode retrieve_as_tool", map[string]any{"mode": "retrieve_as_tool"}},
	{"mode retrieveAsTool", map[string]any{"mode": "retrieveAsTool"}},
	{"mode delete", map[string]any{"mode": "delete"}},
	{"mode unknown", map[string]any{"mode": "frobnicate"}},
	// A mode key that holds nothing falls back to the operation, but the key
	// is still there, so the typed ports apply. ports.ts mirrors the key
	// check, not the value.
	{"empty mode over an insert operation", map[string]any{"mode": "", "operation": "insert"}},
	{"empty mode over a search operation", map[string]any{"mode": "", "operation": "search"}},
	{"blank mode over a delete operation", map[string]any{"mode": "   ", "operation": "delete"}},
	{"null mode over a search operation", map[string]any{"mode": nil, "operation": "search"}},
	{"null mode alone", map[string]any{"mode": nil}},
	{"numeric mode", map[string]any{"mode": float64(5)}},
	{"boolean mode", map[string]any{"mode": true}},
	{"object mode", map[string]any{"mode": map[string]any{"mode": "expression", "value": "={{ $json.m }}"}}},
	{"numeric operation", map[string]any{"operation": float64(3)}},
	// Rerank results adds an input to a store that searches, and to no other.
	{"insert with rerank on", map[string]any{"mode": "insert", "useReranker": true}},
	{"getMany with rerank on", map[string]any{"mode": "getMany", "useReranker": true}},
	{"operation search with rerank on", map[string]any{"operation": "search", "useReranker": true}},
	{"retrieve with rerank on", map[string]any{"mode": "retrieve", "useReranker": true}},
	{"retrieve-as-tool with rerank on", map[string]any{"mode": "retrieve-as-tool", "useReranker": true}},
	{"delete with rerank on", map[string]any{"mode": "delete", "useReranker": true}},
	{"getMany with rerank off", map[string]any{"mode": "getMany", "useReranker": false}},
	{"getMany with rerank as text", map[string]any{"mode": "getMany", "useReranker": "true"}},
	{"getMany with rerank as an expression", map[string]any{"mode": "getMany", "useReranker": map[string]any{"mode": "expression", "value": "{{ true }}"}}},
}

var portsGoldenEmbeddingsParameters = []portsGoldenParameterCase{
	{"no parameters", nil},
	{"empty parameters", map[string]any{}},
	{"model only", map[string]any{"model": "text-embedding-3-small"}},
	{"mode cluster", map[string]any{"mode": "cluster"}},
	{"mode Cluster", map[string]any{"mode": "Cluster"}},
	{"mode cluster padded", map[string]any{"mode": " cluster "}},
	{"mode sequential", map[string]any{"mode": "sequential"}},
	{"mode empty", map[string]any{"mode": ""}},
	{"mode null", map[string]any{"mode": nil}},
	{"mode unknown", map[string]any{"mode": "frobnicate"}},
	{"mode numeric", map[string]any{"mode": float64(1)}},
}

// portsGoldenChatParameters are the configurations the Chat Trigger is
// resolved for: options.loadPreviousSession set to memory gives it an input,
// options that are one expression an optional one, and every other shape a
// document may hold must leave it with none.
var portsGoldenChatParameters = []portsGoldenParameterCase{
	{"no parameters", nil},
	{"empty parameters", map[string]any{}},
	{"empty options", map[string]any{"options": map[string]any{}}},
	{"null options", map[string]any{"options": nil}},
	{"options as text", map[string]any{"options": "memory"}},
	{"options as an expression", map[string]any{"options": map[string]any{"mode": "expression", "value": "{{ $json.options }}"}}},
	{"load from memory", map[string]any{"options": map[string]any{"loadPreviousSession": "memory"}}},
	{"load from memory on a public hosted chat", map[string]any{
		"public": true, "mode": "hostedChat", "options": map[string]any{"loadPreviousSession": "memory"},
	}},
	{"load from memory on an embedded chat", map[string]any{
		"public": true, "mode": "webhook", "options": map[string]any{"loadPreviousSession": "memory"},
	}},
	{"load from memory on a private chat", map[string]any{"public": false, "options": map[string]any{"loadPreviousSession": "memory"}}},
	{"load off", map[string]any{"options": map[string]any{"loadPreviousSession": "notSupported"}}},
	{"load by a run", map[string]any{"options": map[string]any{"loadPreviousSession": "manually"}}},
	{"load Memory in another case", map[string]any{"options": map[string]any{"loadPreviousSession": "Memory"}}},
	{"load memory padded", map[string]any{"options": map[string]any{"loadPreviousSession": " memory "}}},
	{"load null", map[string]any{"options": map[string]any{"loadPreviousSession": nil}}},
	{"load numeric", map[string]any{"options": map[string]any{"loadPreviousSession": float64(1)}}},
	{"load as an expression", map[string]any{"options": map[string]any{
		"loadPreviousSession": map[string]any{"mode": "expression", "value": "{{ 'memory' }}"},
	}}},
	{"top-level load is not the option", map[string]any{"loadPreviousSession": "memory"}},
}

// portsGoldenOpenAIParameters are the configurations the OpenAI node is
// resolved for: only Message a Model takes a tools port, an unset operation is
// the one its resource runs, and a value held in an expression keeps the port
// because only the run can read it.
var portsGoldenOpenAIParameters = []portsGoldenParameterCase{
	{"no parameters", nil},
	{"empty parameters", map[string]any{}},
	{"text", map[string]any{"resource": "text"}},
	{"text message", map[string]any{"resource": "text", "operation": "message"}},
	{"empty resource and operation", map[string]any{"resource": "", "operation": ""}},
	{"null resource", map[string]any{"resource": nil, "operation": "message"}},
	{"image", map[string]any{"resource": "image"}},
	{"image analyze", map[string]any{"resource": "image", "operation": "analyze"}},
	{"image generate", map[string]any{"resource": "image", "operation": "generate"}},
	{"audio", map[string]any{"resource": "audio"}},
	{"audio transcribe", map[string]any{"resource": "audio", "operation": "transcribe"}},
	{"audio translate", map[string]any{"resource": "audio", "operation": "translate"}},
	{"audio generate", map[string]any{"resource": "audio", "operation": "generate"}},
	{"text with a media operation", map[string]any{"resource": "text", "operation": "analyze"}},
	{"message on another resource", map[string]any{"resource": "image", "operation": "message"}},
	{"Text in another case", map[string]any{"resource": "Text"}},
	{"text padded", map[string]any{"resource": " text "}},
	{"unknown resource", map[string]any{"resource": "assistant", "operation": "message"}},
	{"resource in an expression", map[string]any{"resource": map[string]any{"mode": "expression", "value": "{{ $json.r }}"}}},
	{"operation in an expression", map[string]any{"resource": "image", "operation": map[string]any{"mode": "expression", "value": "{{ $json.o }}"}}},
	{"numeric resource", map[string]any{"resource": float64(1)}},
	{"boolean operation", map[string]any{"operation": true}},
}

// portsGoldenRespondToChatParameters are the configurations Respond to Chat
// is resolved for: options.memoryConnection set to true adds the memory
// input beside its main one, and options or memoryConnection as one
// expression an optional one.
var portsGoldenRespondToChatParameters = []portsGoldenParameterCase{
	{"no parameters", nil},
	{"empty options", map[string]any{"options": map[string]any{}}},
	{"options as text", map[string]any{"options": "memoryConnection"}},
	{"options as an expression", map[string]any{"options": map[string]any{"mode": "expression", "value": "{{ $json.options }}"}}},
	{"memory as an expression", map[string]any{"options": map[string]any{"memoryConnection": map[string]any{"mode": "expression", "value": "{{ $json.remember }}"}}}},
	{"memory on", map[string]any{"options": map[string]any{"memoryConnection": true}}},
	{"memory on while waiting", map[string]any{"operation": "sendAndWait", "options": map[string]any{"memoryConnection": true}}},
	{"memory off", map[string]any{"options": map[string]any{"memoryConnection": false}}},
	{"memory as text", map[string]any{"options": map[string]any{"memoryConnection": "true"}}},
	{"top-level switch is not the option", map[string]any{"memoryConnection": true}},
}

// portsGoldenModelRootParameters are the configurations the AI Agent and the
// Basic LLM Chain are resolved for: the stored boolean true, and nothing else,
// adds the Fallback Model input.
var portsGoldenModelRootParameters = []portsGoldenParameterCase{
	{"no parameters", nil},
	{"empty parameters", map[string]any{}},
	{"fallback on", map[string]any{"needsFallback": true}},
	{"fallback off", map[string]any{"needsFallback": false}},
	{"fallback null", map[string]any{"needsFallback": nil}},
	{"fallback as text", map[string]any{"needsFallback": "true"}},
	{"fallback as a number", map[string]any{"needsFallback": float64(1)}},
	{"fallback as an expression", map[string]any{"needsFallback": map[string]any{"mode": "expression", "value": "{{ true }}"}}},
	{"fallback inside options is not the switch", map[string]any{"options": map[string]any{"needsFallback": true}}},
}

var portsGoldenModelSelectorParameters = []portsGoldenParameterCase{
	{"no parameters", nil},
	{"empty parameters", map[string]any{}},
	{"three models", map[string]any{"numberInputs": float64(3)}},
	{"the most models", map[string]any{"numberInputs": float64(10)}},
	{"more than the most", map[string]any{"numberInputs": float64(11)}},
	{"one model", map[string]any{"numberInputs": float64(1)}},
	{"a fraction", map[string]any{"numberInputs": 2.7}},
	{"null", map[string]any{"numberInputs": nil}},
	{"as text", map[string]any{"numberInputs": "4"}},
	{"as an expression", map[string]any{"numberInputs": map[string]any{"mode": "expression", "value": "{{ 4 }}"}}},
}

func portsGoldenRegistry(t *testing.T) *node.Registry {
	t.Helper()
	registry := aiRegistry(t)
	if err := nodes.RegisterVectorNodes(registry, ""); err != nil {
		t.Fatalf("RegisterVectorNodes() error = %v", err)
	}
	return registry
}

func buildPortsGolden(t *testing.T, registry *node.Registry) portsGolden {
	t.Helper()

	golden := portsGolden{
		Comment: "Generated by go test ./nodes -run TestPortsForGolden -update-ports-golden. " +
			"Read by web/src/lib/workflow-editor/ports.golden.test.ts. Do not edit by hand.",
		Definitions: map[string]portsGoldenStatic{},
	}
	resolve := func(nodeType string) node.Definition {
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		return definition
	}

	covered := []struct {
		nodeType string
		cases    []portsGoldenParameterCase
	}{
		{nodes.VectorStoreNodeType, portsGoldenStoreParameters},
		{nodes.VectorStorePGVectorNodeType, portsGoldenStoreParameters},
		{nodes.VectorStorePineconeNodeType, portsGoldenStoreParameters},
		{nodes.VectorStoreQdrantNodeType, portsGoldenStoreParameters},
		{nodes.VectorStoreSupabaseNodeType, portsGoldenStoreParameters},
		{nodes.EmbeddingsNodeType, portsGoldenEmbeddingsParameters},
		{nodes.ChatTriggerNodeType, portsGoldenChatParameters},
		{nodes.OpenAIAppNodeType, portsGoldenOpenAIParameters},
		{nodes.RespondToChatNodeType, portsGoldenRespondToChatParameters},
		{nodes.AgentNodeType, portsGoldenModelRootParameters},
		{nodes.AgentToolNodeType, portsGoldenModelRootParameters},
		{nodes.ChainNodeType, portsGoldenModelRootParameters},
		{nodes.ModelSelectorNodeType, portsGoldenModelSelectorParameters},
	}
	for _, entry := range covered {
		definition := resolve(entry.nodeType)
		if definition.PortsFor == nil {
			t.Fatalf("%s declares no PortsFor, so there is nothing to mirror", entry.nodeType)
		}
		golden.Definitions[entry.nodeType] = portsGoldenStatic{Inputs: definition.Inputs, Outputs: definition.Outputs}

		// The listed cases, then one per value the definition itself offers for a
		// parameter PortsFor reads. A mode or operation option added later has no
		// hand-written case, so without these it would resolve ports nobody pinned;
		// with them it changes the golden, and this test fails until the golden is
		// regenerated and the web suite has been shown the new case.
		cases := append([]portsGoldenParameterCase{}, entry.cases...)
		listed := map[string]bool{}
		for _, c := range cases {
			listed[portsGoldenKey(t, c.parameters)] = true
		}
		for _, key := range []string{"mode", "operation"} {
			for _, property := range definition.Parameters {
				if property.Key != key {
					continue
				}
				for _, option := range property.Options {
					parameters := map[string]any{key: option.Value}
					if listed[portsGoldenKey(t, parameters)] {
						continue
					}
					listed[portsGoldenKey(t, parameters)] = true
					cases = append(cases, portsGoldenParameterCase{name: "offered " + key + " " + option.Value, parameters: parameters})
				}
			}
		}
		for _, c := range cases {
			inputs, outputs := definition.PortsFor(c.parameters, workflow.V(1))
			golden.Cases = append(golden.Cases, portsGoldenCase{
				Name: c.name, NodeType: entry.nodeType, Parameters: c.parameters, Inputs: inputs, Outputs: outputs,
			})
		}
	}
	for _, nodeType := range portsGoldenNeighbours {
		definition := resolve(nodeType)
		golden.Definitions[nodeType] = portsGoldenStatic{Inputs: definition.Inputs, Outputs: definition.Outputs}
	}
	return golden
}

func encodePortsGolden(t *testing.T, golden portsGolden) []byte {
	t.Helper()
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(golden); err != nil {
		t.Fatalf("encoding the ports golden: %v", err)
	}
	return buffer.Bytes()
}

func TestPortsForGolden(t *testing.T) {
	registry := portsGoldenRegistry(t)
	want := encodePortsGolden(t, buildPortsGolden(t, registry))

	if *updatePortsGolden {
		if err := os.WriteFile(filepath.FromSlash(portsGoldenPath), want, 0o644); err != nil {
			t.Fatalf("writing %s: %v", portsGoldenPath, err)
		}
		return
	}
	got, err := os.ReadFile(filepath.FromSlash(portsGoldenPath))
	if err != nil {
		t.Fatalf("reading %s: %v — generate it with go test ./nodes -run TestPortsForGolden -update-ports-golden", portsGoldenPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s no longer matches what PortsFor resolves. Regenerate it with go test ./nodes -run TestPortsForGolden -update-ports-golden, then make web/src/lib/workflow-editor/ports.ts agree: the web suite reads this file", portsGoldenPath)
	}
}

// TestEveryPortsForNodeIsMirroredByTheEditor is the census that keeps the next
// mode-dependent node from being drawn static. A definition that resolves its
// ports from its parameters must either be in the golden or be named in
// portsGoldenMirroredByHand, which is a promise that ports.ts has a case for it.
func TestEveryPortsForNodeIsMirroredByTheEditor(t *testing.T) {
	registry := portsGoldenRegistry(t)
	golden := buildPortsGolden(t, registry)

	inGolden := map[string]bool{}
	for _, c := range golden.Cases {
		inGolden[c.NodeType] = true
	}

	var unmirrored []string
	seen := map[string]bool{}
	for _, definition := range registry.List() {
		if definition.PortsFor == nil || seen[definition.Type] {
			continue
		}
		seen[definition.Type] = true
		if inGolden[definition.Type] {
			continue
		}
		if _, byHand := portsGoldenMirroredByHand[definition.Type]; byHand {
			continue
		}
		unmirrored = append(unmirrored, definition.Type)
	}
	sort.Strings(unmirrored)
	if len(unmirrored) > 0 {
		t.Errorf("node types that resolve their ports from their parameters in Go, but have no case in the editor's resolvedPorts (the canvas would draw their static ports): %s. "+
			"Add the type to the golden's case lists (and a case to ports.ts), or to portsGoldenMirroredByHand if ports.ts already mirrors it with its own tests",
			strings.Join(unmirrored, ", "))
	}

	// And the opposite direction: an entry that no longer resolves anything is a
	// stale promise.
	// Any registered version counts: a type may resolve its ports only from a
	// later version on.
	resolves := map[string]bool{}
	for _, definition := range registry.List() {
		if definition.PortsFor != nil {
			resolves[definition.Type] = true
		}
	}
	for nodeType := range portsGoldenMirroredByHand {
		if !resolves[nodeType] {
			t.Errorf("portsGoldenMirroredByHand lists %s, which no longer resolves its ports from its parameters", nodeType)
		}
	}
}
