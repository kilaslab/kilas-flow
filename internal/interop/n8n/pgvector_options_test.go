package n8n_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pgvectorStoreFixture is one PGVector store in n8n's own shape, its
// parameters filled in by each test.
func pgvectorStoreFixture(parameters string) string {
	return `{
  "name": "PGVector options",
  "nodes": [
    {"id": "s", "name": "Store", "type": "@n8n/n8n-nodes-langchain.vectorStorePGVector", "typeVersion": 1.3, "position": [0, 0],
     "parameters": ` + parameters + `,
     "credentials": {"postgres": {"id": "pg", "name": "Postgres"}}}
  ],
  "connections": {}
}`
}

var pgvectorColumnParameters = []string{"idColumn", "embeddingColumn", "contentColumn", "metadataColumn"}

func importedStore(t *testing.T, parameters string) (workflow.Node, []n8n.Unsupported) {
	t.Helper()
	result := importFixture(t, pgvectorStoreFixture(parameters))
	store := nodeByName(result.Document, "Store")
	if store.Type != nodes.VectorStorePGVectorNodeType {
		t.Fatalf("store imported as %q, want %s", store.Type, nodes.VectorStorePGVectorNodeType)
	}
	// The credential is imported unbound and a lone store has no input; both
	// are reported on every fixture here and are not what these tests check.
	var issues []n8n.Unsupported
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Store" && issue.Field != "credentials" && issue.Field != "topology" {
			issues = append(issues, issue)
		}
	}
	return store, issues
}

// validateStore runs the node's own validation, with the local credential an
// operator attaches after import.
func validateStore(t *testing.T, store workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.VectorStorePGVectorNodeType, workflow.V(1))
	if !found {
		t.Fatal("the PGVector store is not registered")
	}
	store.Credentials = map[string]string{"postgres": "local-pg"}
	return definition.Validate(store)
}

func exportStore(t *testing.T, parameters map[string]any) (n8n.Node, []n8n.Lossy) {
	t.Helper()
	exported, err := n8n.Export(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_pgvector_options",
		Name:          "PGVector options",
		Nodes: []workflow.Node{{
			ID: "s", Name: "Store", Type: nodes.VectorStorePGVectorNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Credentials: map[string]string{"postgres": "pg"},
		}},
		Settings: map[string]any{},
	}, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var issues []n8n.Lossy
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Store" {
			issues = append(issues, issue)
		}
	}
	return exportedNode(t, exported.Document, "Store"), issues
}

func reimport(t *testing.T, node n8n.Node) workflow.Node {
	t.Helper()
	raw, err := json.Marshal(node.Parameters)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	store, _ := importedStore(t, string(raw))
	return store
}

func TestPGVectorColumnNamesImportOntoTheColumnParameters(t *testing.T) {
	t.Parallel()

	store, issues := importedStore(t, `{"mode": "load", "tableName": "kb", "prompt": "leave",
		"options": {
			"columnNames": {"values": {"idColumnName": "doc_id", "vectorColumnName": "vec", "contentColumnName": "body", "metadataColumnName": "meta"}},
			"distanceStrategy": "innerProduct",
			"collection": {"values": {"useCollection": false, "collectionName": "n8n"}}
		}}`)
	want := map[string]any{
		"idColumn": "doc_id", "embeddingColumn": "vec", "contentColumn": "body", "metadataColumn": "meta",
		"distanceStrategy": "innerProduct",
	}
	for key, value := range want {
		if store.Parameters[key] != value {
			t.Errorf("%s = %#v, want %#v lifted out of options", key, store.Parameters[key], value)
		}
	}
	// The lifted keys leave options; the one not honoured stays to go back.
	options, _ := store.Parameters["options"].(map[string]any)
	if _, left := options["columnNames"]; left {
		t.Errorf("options still carries columnNames: %#v", options)
	}
	if _, left := options["distanceStrategy"]; left {
		t.Errorf("options still carries distanceStrategy: %#v", options)
	}
	if _, kept := options["collection"]; !kept {
		t.Errorf("options = %#v, want the collection setting carried for the way back", options)
	}
	if len(issues) != 0 {
		t.Errorf("issues = %+v, want none: every option was honoured, and a collection left off is n8n's default", issues)
	}

	// A partial set lifts only what it names; the rest stays at the default
	// both sides share. An expression is carried as one.
	store, _ = importedStore(t, `{"mode": "insert", "options": {"columnNames": {"values": {"vectorColumnName": "={{ $json.column }}"}}}}`)
	if marker, _ := store.Parameters["embeddingColumn"].(map[string]any); marker["mode"] != "expression" || marker["value"] != "{{ $json.column }}" {
		t.Errorf("embeddingColumn = %#v, want the expression carried", store.Parameters["embeddingColumn"])
	}
	for _, key := range []string{"idColumn", "contentColumn", "metadataColumn", "distanceStrategy"} {
		if value, present := store.Parameters[key]; present {
			t.Errorf("%s = %#v, want it absent so the shared default applies", key, value)
		}
	}
	// The node it imports into can be saved: the name is checked once it
	// resolves, not as the expression it is now.
	if err := validateStore(t, store); err != nil {
		t.Errorf("a store with an expression column name is refused: %v", err)
	}
	store, _ = importedStore(t, `{"mode": "insert", "tableName": "={{ $json.table }}", "options": {"columnNames": {"values": {"idColumnName": "={{ $json.id }}", "contentColumnName": "body", "metadataColumnName": "={{ 'meta' }}"}}}}`)
	if err := validateStore(t, store); err != nil {
		t.Errorf("a store with an expression table and columns is refused: %v", err)
	}
	// A plain name is still checked when the node is saved.
	store, _ = importedStore(t, `{"mode": "insert", "options": {"columnNames": {"values": {"contentColumnName": "body; drop table kb"}}}}`)
	if err := validateStore(t, store); err == nil {
		t.Error("a plain column name that is not an identifier was accepted")
	}
}

// A native node's mode may be written in any case, and a native graph from
// before modes searches with operation: search. Each goes out in n8n's mode.
func TestNativePGVectorModesExportInN8NsMode(t *testing.T) {
	for _, mode := range []string{"Insert", " insert "} {
		exported, _ := exportStore(t, map[string]any{"mode": mode, "tableName": "kb", "distanceStrategy": "euclidean"})
		if exported.Parameters["mode"] != "insert" {
			t.Errorf("mode %q exports as %#v, want insert", mode, exported.Parameters["mode"])
		}
		if options, _ := exported.Parameters["options"].(map[string]any); options["distanceStrategy"] != nil {
			t.Errorf("mode %q exports a distance strategy n8n's insert mode has no field for: %#v", mode, options)
		}
	}
	exported, _ := exportStore(t, map[string]any{"operation": "search", "tableName": "kb", "query": "leave", "distanceStrategy": "innerProduct"})
	if exported.Parameters["mode"] != "load" || exported.Parameters["prompt"] != "leave" {
		t.Errorf("operation search exports as %#v, want load with the query as its prompt", exported.Parameters)
	}
	if _, kept := exported.Parameters["operation"]; kept {
		t.Errorf("operation is still written: %#v", exported.Parameters)
	}
	if options, _ := exported.Parameters["options"].(map[string]any); options["distanceStrategy"] != "innerProduct" {
		t.Errorf("options = %#v, want the strategy carried in load mode", exported.Parameters["options"])
	}
	exported, _ = exportStore(t, map[string]any{"operation": "insert", "tableName": "kb"})
	if exported.Parameters["mode"] != "insert" {
		t.Errorf("operation insert exports as %#v, want insert", exported.Parameters["mode"])
	}
}

func TestPGVectorWithNoOptionsKeepsTheDefaultColumnsAndCosine(t *testing.T) {
	t.Parallel()

	for _, parameters := range []string{`{"mode": "load"}`, `{"mode": "load", "options": {}}`} {
		store, issues := importedStore(t, parameters)
		for _, key := range append([]string{"distanceStrategy"}, pgvectorColumnParameters...) {
			if value, present := store.Parameters[key]; present {
				t.Errorf("%s: %s = %#v, want it absent", parameters, key, value)
			}
		}
		if len(issues) != 0 {
			t.Errorf("%s: issues = %+v, want none", parameters, issues)
		}
		if err := validateStore(t, store); err != nil {
			t.Errorf("%s: Validate() = %v, want the defaults accepted", parameters, err)
		}
	}

	// A native store with no columns and no strategy writes no options.
	exported, _ := exportStore(t, map[string]any{"mode": "getMany", "tableName": "kb"})
	if options, present := exported.Parameters["options"]; present {
		t.Errorf("options = %#v, want none for a store at the defaults", options)
	}
}

// TestPGVectorColumnNamesAndStrategyRoundTrip is the round trip the ticket
// asked for: n8n → here → n8n → here, with every value where n8n reads it on
// the way out and nothing n8n does not know left at the top level.
func TestPGVectorColumnNamesAndStrategyRoundTrip(t *testing.T) {
	t.Parallel()

	first, _ := importedStore(t, `{"mode": "retrieve-as-tool", "tableName": "kb", "toolName": "kb", "topK": 3,
		"options": {
			"columnNames": {"values": {"idColumnName": "doc_id", "vectorColumnName": "vec", "contentColumnName": "body", "metadataColumnName": "meta"}},
			"distanceStrategy": "euclidean"
		}}`)
	exported, _ := exportStore(t, first.Parameters)
	for _, key := range append([]string{"distanceStrategy"}, pgvectorColumnParameters...) {
		if value, present := exported.Parameters[key]; present {
			t.Errorf("export left top-level %s = %#v, which n8n does not know", key, value)
		}
	}
	options, _ := exported.Parameters["options"].(map[string]any)
	wantOptions := map[string]any{
		"columnNames": map[string]any{"values": map[string]any{
			"idColumnName": "doc_id", "vectorColumnName": "vec", "contentColumnName": "body", "metadataColumnName": "meta",
		}},
		"distanceStrategy": "euclidean",
	}
	if !reflect.DeepEqual(options, wantOptions) {
		t.Errorf("exported options = %#v, want %#v", options, wantOptions)
	}

	second := reimport(t, exported)
	for _, key := range append([]string{"distanceStrategy", "tableName", "mode"}, pgvectorColumnParameters...) {
		if !reflect.DeepEqual(second.Parameters[key], first.Parameters[key]) {
			t.Errorf("after the round trip %s = %#v, want %#v", key, second.Parameters[key], first.Parameters[key])
		}
	}
}

func TestPGVectorExportWritesEveryColumnWhenOneIsNamed(t *testing.T) {
	t.Parallel()

	// n8n fills a column its options leave out with its own default, which
	// is this node's too, but writing all four leaves nothing to chance.
	exported, _ := exportStore(t, map[string]any{
		"mode": "insert", "tableName": "kb", "embeddingColumn": "vec", "distanceStrategy": "innerProduct",
	})
	options, _ := exported.Parameters["options"].(map[string]any)
	columns, _ := options["columnNames"].(map[string]any)
	want := map[string]any{"values": map[string]any{
		"idColumnName": "id", "vectorColumnName": "vec", "contentColumnName": "text", "metadataColumnName": "metadata",
	}}
	if !reflect.DeepEqual(columns, want) {
		t.Errorf("columnNames = %#v, want %#v", columns, want)
	}
	// n8n's insert mode has no distance strategy among its options.
	if strategy, present := options["distanceStrategy"]; present {
		t.Errorf("insert exported distanceStrategy %#v, an option n8n's insert does not have", strategy)
	}

	// An expression goes back as n8n's `=` string.
	exported, _ = exportStore(t, map[string]any{
		"mode": "getMany", "contentColumn": map[string]any{"mode": "expression", "value": "{{ $json.column }}"},
	})
	options, _ = exported.Parameters["options"].(map[string]any)
	columns, _ = options["columnNames"].(map[string]any)
	values, _ := columns["values"].(map[string]any)
	if values["contentColumnName"] != "={{ $json.column }}" {
		t.Errorf("contentColumnName = %#v, want the expression in n8n's form", values["contentColumnName"])
	}
}

func TestPGVectorLoadImportsAsGetManyWithThePromptAsTheQuery(t *testing.T) {
	t.Parallel()

	store, _ := importedStore(t, `{"mode": "load", "tableName": "kb", "prompt": "how many leave days", "topK": 2}`)
	if store.Parameters["mode"] != nodes.VectorModeGetMany {
		t.Errorf("mode = %#v, want getMany", store.Parameters["mode"])
	}
	if store.Parameters["query"] != "how many leave days" {
		t.Errorf("query = %#v, want load's prompt", store.Parameters["query"])
	}
	if prompt, present := store.Parameters["prompt"]; present {
		t.Errorf("prompt = %#v, want it moved to query", prompt)
	}

	store, _ = importedStore(t, `{"mode": "load", "prompt": "={{ $json.question }}"}`)
	if marker, _ := store.Parameters["query"].(map[string]any); marker["mode"] != "expression" || marker["value"] != "{{ $json.question }}" {
		t.Errorf("query = %#v, want the prompt's expression", store.Parameters["query"])
	}

	// prompt is load's alone: in another mode it is not a query.
	store, _ = importedStore(t, `{"mode": "insert", "prompt": "stray"}`)
	if query, present := store.Parameters["query"]; present {
		t.Errorf("insert query = %#v, want none", query)
	}
}

func TestNativePGVectorGetManyExportsAsLoadWithItsQueryAsThePrompt(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"getMany", "get_many", "search"} {
		exported, _ := exportStore(t, map[string]any{"mode": mode, "tableName": "kb", "query": "leave", "topK": 2.0})
		if exported.Parameters["mode"] != "load" {
			t.Errorf("%s exported mode %#v, want n8n's load", mode, exported.Parameters["mode"])
		}
		if exported.Parameters["prompt"] != "leave" {
			t.Errorf("%s exported prompt %#v, want the query", mode, exported.Parameters["prompt"])
		}
		if query, present := exported.Parameters["query"]; present {
			t.Errorf("%s left top-level query %#v, which n8n does not know", mode, query)
		}
		back := reimport(t, exported)
		if back.Parameters["mode"] != nodes.VectorModeGetMany || back.Parameters["query"] != "leave" {
			t.Errorf("%s re-imported as %#v, want getMany with its query", mode, back.Parameters)
		}
	}
}

func TestPGVectorCollectionTableIsCarriedAndReportedAsNotHonoured(t *testing.T) {
	t.Parallel()

	collection := `{"values": {"useCollection": true, "collectionName": "handbook", "collectionTableName": "n8n_vector_collections"}}`
	store, issues := importedStore(t, `{"mode": "load", "options": {"collection": `+collection+`}}`)
	noted := false
	for _, issue := range issues {
		if issue.Field == "options.collection" && issue.Severity == n8n.SeverityLossy &&
			strings.Contains(issue.Reason, "does not honour") {
			noted = true
		}
	}
	if !noted {
		t.Errorf("issues = %+v, want a lossy note that the collection table is not honoured", issues)
	}
	// Not mapped onto the node's own collection, which filters on
	// metadata.collection, a value rows n8n wrote do not carry.
	if value, present := store.Parameters["collection"]; present {
		t.Errorf("collection = %#v, want n8n's collection table left out of the metadata filter", value)
	}

	// Carried back as written, so the store reads its collection again in n8n.
	exported, _ := exportStore(t, store.Parameters)
	options, _ := exported.Parameters["options"].(map[string]any)
	var want map[string]any
	if err := json.Unmarshal([]byte(collection), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(options["collection"], want) {
		t.Errorf("exported collection = %#v, want %#v", options["collection"], want)
	}

	// A collection setting that is off, or an expression that may be on.
	if _, issues := importedStore(t, `{"mode": "load", "options": {"collection": {"values": {"useCollection": false}}}}`); len(issues) != 0 {
		t.Errorf("useCollection false: issues = %+v, want none", issues)
	}
	if _, issues := importedStore(t, `{"mode": "load", "options": {"collection": {"values": {"useCollection": "={{ $json.on }}"}}}}`); len(issues) != 1 {
		t.Errorf("useCollection expression: issues = %+v, want the note", issues)
	}
}

func TestPGVectorUnknownDistanceStrategyIsCarriedAndRefusedByTheNode(t *testing.T) {
	t.Parallel()

	store, _ := importedStore(t, `{"mode": "load", "options": {"distanceStrategy": "manhattan"}}`)
	if store.Parameters["distanceStrategy"] != "manhattan" {
		t.Fatalf("distanceStrategy = %#v, want it carried as written", store.Parameters["distanceStrategy"])
	}
	if err := validateStore(t, store); err == nil || !strings.Contains(err.Error(), "manhattan") {
		t.Errorf("Validate() = %v, want the unknown strategy refused rather than run as cosine", err)
	}
}

// TestPGVectorOptionsMatchTheRecordedReference reads the column-name keys and
// the distance strategy values from the committed transcription of n8n's
// node, so a mapping written against a misremembered name fails here.
func TestPGVectorOptionsMatchTheRecordedReference(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("testdata", "n8n_cluster_nodes.json"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	var recorded struct {
		Nodes []struct {
			N8NName                string            `json:"n8nName"`
			ColumnNamesOption      map[string]string `json:"columnNamesOption"`
			DistanceStrategyValues []string          `json:"distanceStrategyValues"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	for _, entry := range recorded.Nodes {
		if entry.N8NName != "vectorStorePGVector" {
			continue
		}
		if len(entry.ColumnNamesOption) != 4 || len(entry.DistanceStrategyValues) != 3 {
			t.Fatalf("the transcription records %v and %v, want four columns and three strategies", entry.ColumnNamesOption, entry.DistanceStrategyValues)
		}
		values := map[string]any{}
		for key := range entry.ColumnNamesOption {
			values[key] = "custom_" + key
		}
		encoded, _ := json.Marshal(map[string]any{"mode": "load", "options": map[string]any{"columnNames": map[string]any{"values": values}}})
		store, _ := importedStore(t, string(encoded))
		lifted := map[string]bool{}
		for _, key := range pgvectorColumnParameters {
			if text, _ := store.Parameters[key].(string); strings.HasPrefix(text, "custom_") {
				lifted[text] = true
			}
		}
		if len(lifted) != 4 {
			t.Errorf("lifted %v from %v, want each recorded column on its own parameter", lifted, values)
		}
		// The recorded defaults are this node's defaults.
		definition, _ := registry(t).Get(nodes.VectorStorePGVectorNodeType, workflow.V(1))
		defaults := map[string]any{}
		for _, property := range definition.Parameters {
			defaults[property.Key] = property.Default
		}
		for n8nKey, kilasKey := range map[string]string{
			"idColumnName": "idColumn", "vectorColumnName": "embeddingColumn",
			"contentColumnName": "contentColumn", "metadataColumnName": "metadataColumn",
		} {
			if defaults[kilasKey] != entry.ColumnNamesOption[n8nKey] {
				t.Errorf("%s defaults to %#v here and %#v in n8n", kilasKey, defaults[kilasKey], entry.ColumnNamesOption[n8nKey])
			}
		}
		for _, strategy := range entry.DistanceStrategyValues {
			store, _ := importedStore(t, `{"mode": "load", "options": {"distanceStrategy": "`+strategy+`"}}`)
			if err := validateStore(t, store); err != nil {
				t.Errorf("n8n's %s does not validate: %v", strategy, err)
			}
		}
		return
	}
	t.Fatal("the transcription has no vectorStorePGVector entry")
}
