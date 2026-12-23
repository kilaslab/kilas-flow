package n8n_test

// FEAT-gcq50s: n8n's Embeddings Azure OpenAI, Cohere, Mistral Cloud and
// Hugging Face Inference import onto the native nodes of the same names,
// export back unchanged, and import again to the same node.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

// storeWithEmbeddings is Manual → Simple Vector Store (insert) ← a Default
// Data Loader and one embeddings sub-node named Embeddings.
func storeWithEmbeddings(embeddingsNode string) string {
	return fmt.Sprintf(`{
  "name": "Embeddings provider",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "s", "name": "Insert Store", "type": "@n8n/n8n-nodes-langchain.vectorStoreInMemory", "typeVersion": 1.1, "position": [200, 0],
     "parameters": {"mode": "insert", "memoryKey": "handbook"}},
    {"id": "l", "name": "Default Data Loader", "type": "@n8n/n8n-nodes-langchain.documentDefaultDataLoader", "typeVersion": 1, "position": [200, 200], "parameters": {"options": {}}},
    %s
  ],
  "connections": {
    "Manual": {"main": [[{"node": "Insert Store", "type": "main", "index": 0}]]},
    "Default Data Loader": {"ai_document": [[{"node": "Insert Store", "type": "ai_document", "index": 0}]]},
    "Embeddings": {"ai_embedding": [[{"node": "Insert Store", "type": "ai_embedding", "index": 0}]]}
  }
}`, embeddingsNode)
}

// reimport exports a document and imports the n8n file it produced.
func reimportEmbeddings(t *testing.T, result n8n.ImportResult) (n8n.Node, n8n.ImportResult) {
	t.Helper()
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var back n8n.Node
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Embeddings" {
			back = candidate
		}
	}
	encoded, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("the export does not encode: %v", err)
	}
	return back, importFixture(t, string(encoded))
}

func TestTheEmbeddingsProvidersImportExportAndImportAgainUnchanged(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		n8nType, kilasType, credential string
		parameters                     string
		want                           map[string]any
	}{
		{
			"@n8n/n8n-nodes-langchain.embeddingsAzureOpenAi", nodes.AzureOpenAIEmbeddingsNodeType, "azureOpenAiApi",
			`{"model": "prod-embed-3-small", "options": {"batchSize": 256, "stripNewLines": false, "timeout": 30, "dimensions": 512}}`,
			map[string]any{"model": "prod-embed-3-small", "options": map[string]any{
				"batchSize": float64(256), "stripNewLines": false, "timeout": float64(30), "dimensions": float64(512)}},
		},
		{
			"@n8n/n8n-nodes-langchain.embeddingsCohere", nodes.CohereEmbeddingsNodeType, "cohereApi",
			`{"modelName": "embed-multilingual-v3.0"}`,
			map[string]any{"modelName": "embed-multilingual-v3.0"},
		},
		{
			"@n8n/n8n-nodes-langchain.embeddingsMistralCloud", nodes.MistralCloudEmbeddingsNodeType, "mistralCloudApi",
			`{"model": "mistral-embed", "options": {"batchSize": 64}}`,
			map[string]any{"model": "mistral-embed", "options": map[string]any{"batchSize": float64(64)}},
		},
		{
			"@n8n/n8n-nodes-langchain.embeddingsHuggingFaceInference", nodes.HuggingFaceEmbeddingsNodeType, "huggingFaceApi",
			`{"modelName": "BAAI/bge-small-en-v1.5", "options": {"endpointUrl": "https://abc.us-east-1.aws.endpoints.huggingface.cloud", "provider": "hf-inference"}}`,
			map[string]any{"modelName": "BAAI/bge-small-en-v1.5", "options": map[string]any{
				"endpointUrl": "https://abc.us-east-1.aws.endpoints.huggingface.cloud", "provider": "hf-inference"}},
		},
		{
			"@n8n/n8n-nodes-langchain.embeddingsAwsBedrock", nodes.AWSBedrockEmbeddingsNodeType, "aws",
			`{"model": "amazon.titan-embed-text-v2:0", "options": {"additionalModelRequestFields": "{\"dimensions\": 512}", "maxRetries": 4, "timeout": 30000}}`,
			map[string]any{"model": "amazon.titan-embed-text-v2:0", "options": map[string]any{
				"additionalModelRequestFields": `{"dimensions": 512}`, "maxRetries": float64(4), "timeout": float64(30000)}},
		},
		{
			"@n8n/n8n-nodes-langchain.embeddingsAwsBedrock", nodes.AWSBedrockEmbeddingsNodeType, "aws",
			`{"model": "={{ $json.model }}", "options": {}}`,
			map[string]any{"model": map[string]any{"mode": "expression", "value": "{{ $json.model }}"}},
		},
		{
			"@n8n/n8n-nodes-langchain.embeddingsGoogleVertex", nodes.GoogleVertexEmbeddingsNodeType, "googleApi",
			`{"projectId": {"__rl": true, "mode": "id", "value": "my-project-1"}, "modelName": "gemini-embedding-001", "location": "eu"}`,
			map[string]any{"projectId": "my-project-1", "modelName": "gemini-embedding-001", "location": "eu"},
		},
		{
			"@n8n/n8n-nodes-langchain.embeddingsGoogleVertex", nodes.GoogleVertexEmbeddingsNodeType, "googleApi",
			`{"projectId": {"__rl": true, "mode": "id", "value": "={{ $vars.project }}"}, "modelName": "text-embedding-005", "location": "global"}`,
			map[string]any{"projectId": map[string]any{"mode": "expression", "value": "{{ $vars.project }}"}, "modelName": "text-embedding-005", "location": "global"},
		},
	} {
		t.Run(test.n8nType, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, storeWithEmbeddings(fmt.Sprintf(`{"id": "e", "name": "Embeddings", "type": %q, "typeVersion": 1,
     "position": [400, 200], "parameters": %s, "credentials": {%q: {"id": "4", "name": "Provider key"}}}`,
				test.n8nType, test.parameters, test.credential)))
			embeddings := nodeByName(result.Document, "Embeddings")
			if embeddings.Type != test.kilasType {
				t.Fatalf("imported as %q, want %q", embeddings.Type, test.kilasType)
			}
			if !reflect.DeepEqual(embeddings.Parameters, test.want) {
				t.Errorf("parameters = %#v, want %#v", embeddings.Parameters, test.want)
			}
			// The credential is what is left to do, and it names the type of
			// the same name to attach; so is a setting an expression decides,
			// which an embeddings node does not evaluate.
			want := 1
			if strings.Contains(test.parameters, "={{") {
				want = 2
			}
			for _, issue := range blockingFor(result, "Embeddings") {
				computed := want == 2 && strings.Contains(issue.Reason, "without evaluating")
				if !computed && (issue.Field != "credentials" || !strings.Contains(issue.Reason, test.credential)) {
					t.Errorf("unexpected blocking issue %#v", issue)
				}
			}
			if len(blockingFor(result, "Embeddings")) != want {
				t.Errorf("blocking issues = %#v, want %d", blockingFor(result, "Embeddings"), want)
			}

			back, again := reimportEmbeddings(t, result)
			if back.Type != test.n8nType || back.TypeVersion != 1 {
				t.Errorf("exported as %s v%v, want %s v1", back.Type, back.TypeVersion, test.n8nType)
			}
			var wantN8N map[string]any
			if err := json.Unmarshal([]byte(test.parameters), &wantN8N); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(back.Parameters, wantN8N) {
				t.Errorf("exported parameters = %#v, want n8n's %#v", back.Parameters, wantN8N)
			}
			if node := nodeByName(again.Document, "Embeddings"); node.Type != test.kilasType || !reflect.DeepEqual(node.Parameters, test.want) {
				t.Errorf("imported again as %s %#v, want %s %#v", node.Type, node.Parameters, test.kilasType, test.want)
			}
		})
	}
}

func TestAnEmbeddingsProviderWithNoModelGetsN8nsDefaultWrittenOut(t *testing.T) {
	t.Parallel()
	for n8nType, want := range map[string]map[string]any{
		// n8n's own default, which Cohere has retired; the next test covers
		// the blocking issue that brings.
		"@n8n/n8n-nodes-langchain.embeddingsCohere":               {"modelName": "embed-english-v2.0"},
		"@n8n/n8n-nodes-langchain.embeddingsMistralCloud":         {"model": nodes.DefaultMistralCloudEmbeddingsModel},
		"@n8n/n8n-nodes-langchain.embeddingsHuggingFaceInference": {"modelName": nodes.DefaultHuggingFaceEmbeddingsModel},
	} {
		result := importFixture(t, storeWithEmbeddings(fmt.Sprintf(`{"id": "e", "name": "Embeddings", "type": %q, "typeVersion": 1,
     "position": [400, 200], "parameters": {"options": {}}}`, n8nType)))
		embeddings := nodeByName(result.Document, "Embeddings")
		if !reflect.DeepEqual(embeddings.Parameters, want) {
			t.Errorf("%s parameters = %#v, want %#v", n8nType, embeddings.Parameters, want)
		}
		noted := false
		for _, issue := range result.Unsupported {
			noted = noted || (issue.NodeName == "Embeddings" && issue.Severity == n8n.SeverityLossy && strings.Contains(issue.Reason, "default"))
		}
		if !noted {
			t.Errorf("%s: the default model was written with no note", n8nType)
		}
	}
	// Azure has no default: its model is the deployment's own name.
	result := importFixture(t, storeWithEmbeddings(`{"id": "e", "name": "Embeddings", "type": "@n8n/n8n-nodes-langchain.embeddingsAzureOpenAi",
     "typeVersion": 1, "position": [400, 200], "parameters": {"options": {}}}`))
	missing := false
	for _, issue := range blockingFor(result, "Embeddings") {
		missing = missing || (issue.Field == "model" && strings.Contains(issue.Reason, "deployment"))
	}
	if !missing {
		t.Errorf("issues = %#v, want the missing deployment blocking", result.Unsupported)
	}
}

func TestEmbeddingsProviderImportsNameWhatTheyCannotCarry(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, node, field string
		severity          n8n.IssueSeverity
	}{
		{"an option with no counterpart", `{"id": "e", "name": "Embeddings", "type": "@n8n/n8n-nodes-langchain.embeddingsMistralCloud",
     "typeVersion": 1, "position": [400, 200], "parameters": {"model": "mistral-embed", "options": {"maxRetries": 3}}}`,
			"options.maxRetries", n8n.SeverityDropped},
		{"Entra ID sign-in", `{"id": "e", "name": "Embeddings", "type": "@n8n/n8n-nodes-langchain.embeddingsAzureOpenAi",
     "typeVersion": 1, "position": [400, 200], "parameters": {"authentication": "azureEntraCognitiveServicesOAuth2Api", "model": "emb"}}`,
			"authentication", n8n.SeverityBlocking},
		{"another inference provider", `{"id": "e", "name": "Embeddings", "type": "@n8n/n8n-nodes-langchain.embeddingsHuggingFaceInference",
     "typeVersion": 1, "position": [400, 200], "parameters": {"modelName": "BAAI/bge-m3", "options": {"provider": "nebius"}}}`,
			"options.provider", n8n.SeverityBlocking},
	} {
		result := importFixture(t, storeWithEmbeddings(test.node))
		found := false
		for _, issue := range result.Unsupported {
			found = found || (issue.NodeName == "Embeddings" && issue.Field == test.field && issue.Severity == test.severity)
		}
		if !found {
			t.Errorf("%s: issues = %#v, want %s on %s", test.name, result.Unsupported, test.severity, test.field)
		}
		if _, carried := nodeByName(result.Document, "Embeddings").Parameters["authentication"]; carried {
			t.Errorf("%s: authentication was carried onto a node that has no such parameter", test.name)
		}
	}
}

// Cohere retired its v2 embed models on 2026-04-04, n8n's default among them,
// so a node on one imports blocked; a v3 model imports as it is.
func TestACohereEmbeddingsNodeOnARetiredModelImportsBlocked(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters string
		blocked    bool
	}{
		{`{"options": {}}`, true},
		{`{"modelName": "embed-english-v2.0"}`, true},
		{`{"modelName": "embed-english-light-v2.0"}`, true},
		{`{"modelName": " embed-multilingual-v2.0 "}`, true},
		{`{"modelName": "embed-english-v3.0"}`, false},
		{`{"modelName": "embed-multilingual-light-v3.0"}`, false},
	} {
		result := importFixture(t, storeWithEmbeddings(fmt.Sprintf(`{"id": "e", "name": "Embeddings", "type": "@n8n/n8n-nodes-langchain.embeddingsCohere", "typeVersion": 1,
     "position": [400, 200], "parameters": %s}`, test.parameters)))
		blocked := false
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Embeddings" && issue.Severity == n8n.SeverityBlocking && strings.Contains(issue.Reason, "retired") {
				blocked = true
			}
		}
		if blocked != test.blocked {
			t.Errorf("%s: blocked = %v, want %v (%+v)", test.parameters, blocked, test.blocked, result.Unsupported)
		}
	}
	if nodes.DefaultCohereEmbeddingsModel != "embed-english-v3.0" {
		t.Errorf("a new Cohere node defaults to %s, want a model Cohere still serves", nodes.DefaultCohereEmbeddingsModel)
	}
}

// What a cloud provider's n8n node leaves to its credential or to another
// sign-in is asked for, and n8n's own defaults are not reported as a loss.
func TestCloudEmbeddingsImportsAskForWhatTheFileDoesNotHold(t *testing.T) {
	t.Parallel()
	const bedrock, vertex = "@n8n/n8n-nodes-langchain.embeddingsAwsBedrock", "@n8n/n8n-nodes-langchain.embeddingsGoogleVertex"
	const project = `"projectId": {"__rl": true, "mode": "list", "value": "my-project-1", "cachedResultName": "Mine"}`
	for _, test := range []struct {
		n8nType, parameters string
		want                []string // field:severity, the credential aside
	}{
		{bedrock, `{"authentication": "iam", "model": "amazon.titan-embed-text-v1"}`, nil},
		{bedrock, `{"authentication": "assumeRole", "model": "amazon.titan-embed-text-v1"}`, []string{"authentication:blocking"}},
		{bedrock, `{"options": {}}`, []string{"model:blocking"}},
		{vertex, `{"authentication": "googleApi", ` + project + `, "modelName": "text-embedding-005", "location": "us"}`, nil},
		{bedrock, `{"model": "amazon.nova-2-multimodal-embeddings-v1:0"}`, []string{"model:blocking"}},
		{bedrock, `{"model": "arn:aws:bedrock:us-west-2:123456789012:provisioned-model/abc"}`, nil},
		{vertex, `{` + project + `, "modelName": "gemini-embedding-2-preview", "location": "us"}`, []string{"modelName:blocking"}},
		{vertex, `{` + project + `, "modelName": "text-embedding-005"}`, []string{"location:lossy"}},
		{vertex, `{` + project + `, "location": "us"}`, []string{"modelName:lossy"}},
		{vertex, `{"authentication": "googleVertexAiApi", "modelName": "text-embedding-005", "location": "us"}`, []string{"authentication:blocking", "projectId:blocking"}},
	} {
		result := importFixture(t, storeWithEmbeddings(fmt.Sprintf(`{"id": "e", "name": "Embeddings", "type": %q, "typeVersion": 1,
     "position": [400, 200], "parameters": %s}`, test.n8nType, test.parameters)))
		var got []string
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Embeddings" && issue.Field != "credentials" {
				got = append(got, issue.Field+":"+string(issue.Severity))
			}
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s %s: issues = %v, want %v", test.n8nType, test.parameters, got, test.want)
		}
		if _, carried := nodeByName(result.Document, "Embeddings").Parameters["authentication"]; carried {
			t.Errorf("%s: authentication was carried onto a node that has no such parameter", test.parameters)
		}
	}
}
