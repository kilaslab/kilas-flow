package n8n_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The editor draws an edge only when both of its handles exist, and it derives
// the handles from the ports the node's configuration resolves
// (web/src/lib/workflow-editor/ports.ts, mirroring node.Definition.PortsFor).
// An imported RAG workflow is the case that goes wrong first: its stores,
// loaders and embeddings nodes all resolve their ports from a mode, and an
// edge the importer attached to a port the canvas did not draw simply vanished
// (BUG-pc284d).
//
// This test writes what the importer produces for the RAG fixtures, with the
// static ports of every definition they use, into
// testdata/imported_ports.golden.json. ports.imported.test.ts projects each
// document the way the editor does and asserts every edge lands on a handle the
// canvas draws.
//
// Only the fields that decide ports are written (see importedPortsDocument): a
// whole imported document also carries every parameter the importer fills in,
// and a node gaining a default there (a Gmail node gained "resource") would
// fail this test for a reason that has nothing to do with the canvas. Regenerate
// with:
//
//	go test ./internal/interop/n8n -run TestImportedPortsGolden -update-imported-ports-golden
var updateImportedPortsGolden = flag.Bool("update-imported-ports-golden", false, "rewrite testdata/imported_ports.golden.json from the importer")

const importedPortsGoldenPath = "testdata/imported_ports.golden.json"

type importedPortsGolden struct {
	Comment     string                  `json:"comment"`
	Definitions []importedPortsStatic   `json:"definitions"`
	Workflows   []importedPortsWorkflow `json:"workflows"`
}

type importedPortsStatic struct {
	Type    string               `json:"type"`
	Version workflow.TypeVersion `json:"version"`
	Inputs  []workflow.Port      `json:"inputs"`
	Outputs []workflow.Port      `json:"outputs"`
}

type importedPortsWorkflow struct {
	Name     string                `json:"name"`
	Document importedPortsDocument `json:"document"`
}

// importedPortsDocument is the part of an imported document that decides which
// handles the canvas draws and which edges land on them: the nodes' identity,
// the configuration their ports are resolved from, and the connections.
type importedPortsDocument struct {
	Nodes       []importedPortsNode   `json:"nodes"`
	Connections []workflow.Connection `json:"connections"`
}

type importedPortsNode struct {
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Type        string               `json:"type"`
	TypeVersion workflow.TypeVersion `json:"typeVersion"`
	Parameters  map[string]any       `json:"parameters,omitempty"`
	Settings    map[string]any       `json:"settings,omitempty"`
}

// importedPortsParameters are the parameters a PortsFor reads: a vector store's
// or embeddings node's mode and operation, a Merge's input count.
var importedPortsParameters = []string{"mode", "operation", "numberInputs"}

// importedPortsSettings are the node settings that add a port: On Error.
var importedPortsSettings = []string{"onError"}

func portRelevant(values map[string]any, keys []string) map[string]any {
	kept := map[string]any{}
	for _, key := range keys {
		if value, present := values[key]; present {
			kept[key] = value
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func importedPortsDocumentOf(document workflow.Document) importedPortsDocument {
	nodes := make([]importedPortsNode, 0, len(document.Nodes))
	for _, imported := range document.Nodes {
		nodes = append(nodes, importedPortsNode{
			ID: imported.ID, Name: imported.Name, Type: imported.Type, TypeVersion: imported.TypeVersion,
			Parameters: portRelevant(imported.Parameters, importedPortsParameters),
			Settings:   portRelevant(imported.Settings, importedPortsSettings),
		})
	}
	return importedPortsDocument{Nodes: nodes, Connections: document.Connections}
}

func importedPortsFixtures(t *testing.T) []struct{ name, source string } {
	t.Helper()
	read := func(file string) string {
		raw, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatalf("ReadFile(%s) error = %v", file, err)
		}
		return string(raw)
	}
	return []struct{ name, source string }{
		{"n8n_rag_16706.json", read("n8n_rag_16706.json")},
		{"n8n_rag_3647.json", read("n8n_rag_3647.json")},
		{"n8n_rag_4799.json", read("n8n_rag_4799.json")},
		{"n8n_rag_5908.json", read("n8n_rag_5908.json")},
		{"insert store: items arrive on the loader", insertStoreFixture},
		{"retrieve store under a Vector Store Tool", vectorStoreToolWorkflow("1", `{"name": "hr_employee_policies", "description": "data for HR"}`)},
		{"retrieve store under a Vector Store Retriever", qaRetrieverWorkflow(qaRetrieverStores[1].node, `{"topK": 6}`)},
	}
}

func buildImportedPortsGolden(t *testing.T) importedPortsGolden {
	t.Helper()

	catalogue := registry(t)
	golden := importedPortsGolden{
		Comment: "Generated by go test ./internal/interop/n8n -run TestImportedPortsGolden -update-imported-ports-golden. " +
			"Read by web/src/lib/workflow-editor/ports.imported.test.ts. Do not edit by hand.",
	}
	used := map[string]node.Definition{}
	for _, fixture := range importedPortsFixtures(t) {
		result := importFixture(t, fixture.source)
		document := result.Document
		golden.Workflows = append(golden.Workflows, importedPortsWorkflow{Name: fixture.name, Document: importedPortsDocumentOf(document)})
		for _, imported := range document.Nodes {
			definition, found := catalogue.Resolve(imported.Type, imported.TypeVersion)
			if !found {
				t.Fatalf("%s: node %q of type %s has no definition", fixture.name, imported.Name, imported.Type)
			}
			used[definition.Type+"@"+definition.Version.String()] = definition
		}
	}
	keys := make([]string, 0, len(used))
	for key := range used {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		definition := used[key]
		golden.Definitions = append(golden.Definitions, importedPortsStatic{
			Type: definition.Type, Version: definition.Version, Inputs: definition.Inputs, Outputs: definition.Outputs,
		})
	}
	return golden
}

func TestImportedPortsGolden(t *testing.T) {
	golden := buildImportedPortsGolden(t)
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(golden); err != nil {
		t.Fatalf("encoding the imported ports golden: %v", err)
	}
	want := buffer.Bytes()

	if *updateImportedPortsGolden {
		if err := os.WriteFile(filepath.FromSlash(importedPortsGoldenPath), want, 0o644); err != nil {
			t.Fatalf("writing %s: %v", importedPortsGoldenPath, err)
		}
		return
	}
	got, err := os.ReadFile(filepath.FromSlash(importedPortsGoldenPath))
	if err != nil {
		t.Fatalf("reading %s: %v — generate it with go test ./internal/interop/n8n -run TestImportedPortsGolden -update-imported-ports-golden", importedPortsGoldenPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s no longer matches what the importer produces. Regenerate it with go test ./internal/interop/n8n -run TestImportedPortsGolden -update-imported-ports-golden and check that web/src/lib/workflow-editor/ports.imported.test.ts still passes", importedPortsGoldenPath)
	}
}
