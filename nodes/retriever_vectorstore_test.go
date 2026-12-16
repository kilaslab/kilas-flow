package nodes_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestVectorStoreRetrieverDefinitionDeclaresItsSlots(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Get(nodes.RetrieverVectorStoreNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Vector Store Retriever is not registered")
	}
	if len(definition.Inputs) != 1 {
		t.Fatalf("inputs = %+v, want exactly the vectorStore slot", definition.Inputs)
	}
	store := definition.Inputs[0]
	if store.Name != "vectorStore" || store.Kind != workflow.ConnectionVectorStore || !store.Required || store.MaxConnections != 1 {
		t.Errorf("input = %+v, want one required ai_vectorStore connection named vectorStore", store)
	}
	if len(definition.Outputs) != 1 || definition.Outputs[0].Name != "retriever" || definition.Outputs[0].Kind != workflow.ConnectionRetriever {
		t.Errorf("outputs = %+v, want one ai_retriever port named retriever", definition.Outputs)
	}
	if definition.IconLight == nil {
		t.Error("the retriever ships no artwork of its own")
	}

	if err := definition.Validate(workflow.Node{Parameters: map[string]any{}}); err != nil {
		t.Errorf("Validate(no topK) = %v, want nil: topK defaults", err)
	}
	for _, topK := range []any{float64(0), float64(-3), 1.5, float64(nodes.MaxVectorTopK + 1), "four"} {
		if err := definition.Validate(workflow.Node{Parameters: map[string]any{"topK": topK}}); err == nil || !strings.Contains(err.Error(), "topK") {
			t.Errorf("Validate(topK %v) = %v, want a refusal naming topK rather than a silent clamp", topK, err)
		}
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"topK": float64(nodes.MaxVectorTopK)}}); err != nil {
		t.Errorf("Validate(topK at the ceiling) = %v, want nil", err)
	}
}

func TestChainRetrievalQaDeclaresAnOptionalRetrieverPort(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Get(nodes.ChainRetrievalQaNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Question and Answer Chain is not registered")
	}
	retriever, declared := portByName(definition.Inputs, "retriever")
	if !declared || retriever.Kind != workflow.ConnectionRetriever || retriever.Required || retriever.MaxConnections != 1 {
		t.Fatalf("retriever input = %+v (declared %v), want one optional ai_retriever slot", retriever, declared)
	}
}

func TestVectorStoreRetrieverEmitsTheStoreAndItsLimit(t *testing.T) {
	t.Parallel()

	store := answerToolStoreItem("https://api.openai.com/v1")
	run := func(parameters map[string]any, input workflow.NodeInput) (map[string]any, error) {
		output, err := nodes.ExecuteRetrieverVectorStoreForTest(context.Background(), workflow.IRNode{
			ID: "r", Name: "Vector Store Retriever", Type: nodes.RetrieverVectorStoreNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters,
		}, input, engine.Request{})
		if err != nil {
			return nil, err
		}
		if len(output) != 1 || len(output[0]) != 1 {
			t.Fatalf("output = %#v, want one descriptor on the retriever port", output)
		}
		descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
		return descriptor, nil
	}

	descriptor, err := run(map[string]any{"topK": float64(7)}, workflow.NodeInput{"vectorStore": {store}})
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	if descriptor["kind"] != "vectorStoreRetriever" || descriptor["topK"] != 7 || descriptor["nodeName"] != "Vector Store Retriever" {
		t.Errorf("descriptor = %#v, want the retriever kind, its name and topK 7", descriptor)
	}
	if carried, _ := descriptor["store"].(map[string]any); carried["kind"] != "vectorStoreSource" || carried["collection"] != "hr" {
		t.Errorf("store = %#v, want the retrieve descriptor carried whole", carried)
	}

	descriptor, err = run(nil, workflow.NodeInput{"vectorStore": {store}})
	if err != nil {
		t.Fatalf("Execute(no topK) = %v", err)
	}
	if descriptor["topK"] != nodes.DefaultVectorTopK {
		t.Errorf("topK = %#v, want the default %d", descriptor["topK"], nodes.DefaultVectorTopK)
	}

	asTool := toolItem(map[string]any{"kind": "vectorStore", "name": "search", "nodeName": "Store as tool"})
	for name, tc := range map[string]struct {
		parameters map[string]any
		input      workflow.NodeInput
		want       string
	}{
		"no store":            {nil, workflow.NodeInput{}, "vectorStore port"},
		"two stores":          {nil, workflow.NodeInput{"vectorStore": {store, store}}, "accepts one"},
		"a tool, not a store": {nil, workflow.NodeInput{"vectorStore": {asTool}}, "Retrieve mode"},
		"a limit out of bounds": {map[string]any{"topK": float64(nodes.MaxVectorTopK + 1)},
			workflow.NodeInput{"vectorStore": {store}}, "topK"},
	} {
		if _, err := run(tc.parameters, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Execute = %v, want a refusal mentioning %q", name, err, tc.want)
		}
	}
}

// retrieverStore is a vector store that records each search and answers with
// fixed matches, or fails.
type retrieverStore struct {
	mu       sync.Mutex
	matches  []nodes.VectorMatch
	err      error
	searches []retrieverSearch
}

type retrieverSearch struct {
	tenant, collection string
	topK               int
}

func (store *retrieverStore) CheckAvailable(context.Context) error { return nil }
func (store *retrieverStore) EnsureCollection(context.Context, string, string, int, string, string) (nodes.VectorCollection, error) {
	return nodes.VectorCollection{}, nil
}
func (store *retrieverStore) Insert(context.Context, string, string, []nodes.VectorDocument) error {
	return nil
}
func (store *retrieverStore) Search(_ context.Context, tenant, collection string, _ []float64, topK int, _ map[string]any) ([]nodes.VectorMatch, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.searches = append(store.searches, retrieverSearch{tenant: tenant, collection: collection, topK: topK})
	return store.matches, store.err
}
func (store *retrieverStore) Delete(context.Context, string, string, []string) (int64, error) {
	return 0, nil
}

func (store *retrieverStore) recorded() []retrieverSearch {
	store.mu.Lock()
	defer store.mu.Unlock()
	return append([]retrieverSearch(nil), store.searches...)
}

// runQAWithRetriever runs the Question and Answer Chain through its registered
// executor with a retriever over store on its retriever port, the model and
// the embeddings both served by provider.
func runQAWithRetriever(t *testing.T, provider *answerToolProvider, store nodes.VectorStore, topK float64, parameters map[string]any, items ...workflow.Item) (workflow.NodeOutput, error) {
	t.Helper()
	retriever, err := nodes.ExecuteRetrieverVectorStoreForTest(context.Background(), workflow.IRNode{
		ID: "retriever", Name: "Policies Retriever", Type: nodes.RetrieverVectorStoreNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"topK": topK},
	}, workflow.NodeInput{"vectorStore": {answerToolStoreItem(provider.server.URL)}}, engine.Request{})
	if err != nil {
		t.Fatalf("retriever Execute = %v", err)
	}
	return runQAWithRetrieverItem(t, provider, store, retriever[0][0], parameters, items...)
}

func runQAWithRetrieverItem(t *testing.T, provider *answerToolProvider, store nodes.VectorStore, retriever workflow.Item, parameters map[string]any, items ...workflow.Item) (workflow.NodeOutput, error) {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, answerToolPolicy(t, provider.server.URL), sqlGuard(), ai.NewLoopRuntime(), nil, nil, nodes.WithVectorStore(store)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	definition, found := aiRegistry(t).Lookup(nodes.ChainRetrievalQaNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Question and Answer Chain is not registered")
	}
	executor, found := executors.Lookup(definition.ExecutorID)
	if !found {
		t.Fatalf("executor %q is not registered", definition.ExecutorID)
	}
	return executor.Execute(context.Background(), workflow.IRNode{
		ID: "chain", Name: "Question and Answer Chain", Type: nodes.ChainRetrievalQaNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
	}, workflow.NodeInput{
		"main":      items,
		"model":     {modelItem(provider.server.URL)},
		"retriever": {retriever},
	}, engine.Request{Credentials: answerToolCredentials(), Execution: agentExecution()})
}

// TestChainRetrievalQaAnswersEachQuestionFromItsRetrievedDocuments: the
// question is an expression resolved per item, each item's question is
// embedded and searched with the retriever's topK in the execution's tenant,
// and the documents found — not the item's own context field — are the
// reference text the model reads.
func TestChainRetrievalQaAnswersEachQuestionFromItsRetrievedDocuments(t *testing.T) {
	t.Parallel()

	provider := newAnswerToolProvider(t, []string{
		assistantAnswer("Twenty days a year."),
		assistantAnswer("Ask your manager."),
	})
	store := &retrieverStore{matches: []nodes.VectorMatch{
		{ID: "doc-1", Content: "Paid leave is 20 days per calendar year.", Distance: 0.1},
		{ID: "doc-2", Content: "   ", Distance: 0.15},
		{ID: "doc-3", Content: "Leave requests go to your manager.", Distance: 0.2},
	}}
	output, err := runQAWithRetriever(t, provider, store, 3, map[string]any{
		"prompt": map[string]any{"mode": "expression", "value": "{{ $json.question }}"},
	},
		workflow.Item{JSON: map[string]any{"question": "How many days of leave do I get?", "context": "IGNORED ITEM CONTEXT"}},
		workflow.Item{JSON: map[string]any{"question": "Who approves leave?"}},
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 2 {
		t.Fatalf("output = %#v, want one answer per item", output)
	}
	if output[0][0].JSON["text"] != "Twenty days a year." || output[0][1].JSON["text"] != "Ask your manager." {
		t.Errorf("answers = %#v / %#v, want each item's own answer under text", output[0][0].JSON, output[0][1].JSON)
	}

	searches := store.recorded()
	if len(searches) != 2 {
		t.Fatalf("searches = %+v, want one per item", searches)
	}
	for _, search := range searches {
		if search.tenant != "tenant-1" || search.collection != "hr" || search.topK != 3 {
			t.Errorf("search = %+v, want the execution's tenant, the store's collection and the retriever's topK", search)
		}
	}
	embeddings := provider.recordedEmbeddings()
	if len(embeddings) != 2 || !strings.Contains(embeddings[0], "How many days of leave do I get?") || !strings.Contains(embeddings[1], "Who approves leave?") {
		t.Errorf("embedding requests = %v, want each item's resolved question embedded", embeddings)
	}

	chats := provider.recordedChats()
	if len(chats) != 2 {
		t.Fatalf("chat calls = %d, want one per item", len(chats))
	}
	messages, _ := answerToolChatMessages(t, chats[0])
	if len(messages) != 2 || messages[0]["role"] != "system" {
		t.Fatalf("messages = %#v, want the system turn then the prompt", messages)
	}
	prompt, _ := messages[1]["content"].(string)
	for _, want := range []string{"Reference text:", "[1] Paid leave is 20 days per calendar year.", "[2] Leave requests go to your manager.", "Question: How many days of leave do I get?"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q: %q", want, prompt)
		}
	}
	if strings.Contains(prompt, "IGNORED ITEM CONTEXT") {
		t.Errorf("prompt = %q, want the item's context field unread while a retriever is attached", prompt)
	}
}

// TestChainRetrievalQaSaysWhenNothingWasRetrieved: an empty search still asks
// the model, so the answer comes in the question's own language, with the
// prompt stating that no document matched rather than leaving the model to
// answer from its own knowledge.
func TestChainRetrievalQaSaysWhenNothingWasRetrieved(t *testing.T) {
	t.Parallel()

	provider := newAnswerToolProvider(t, []string{assistantAnswer("Saya tidak tahu.")})
	output, err := runQAWithRetriever(t, provider, &retrieverStore{}, 4, map[string]any{"prompt": "Berapa hari cuti saya?"},
		workflow.Item{JSON: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["text"] != "Saya tidak tahu." {
		t.Errorf("output = %#v, want the model's answer", output[0][0].JSON)
	}
	chats := provider.recordedChats()
	if len(chats) != 1 {
		t.Fatalf("chat calls = %d, want one", len(chats))
	}
	messages, _ := answerToolChatMessages(t, chats[0])
	prompt, _ := messages[1]["content"].(string)
	if !strings.Contains(prompt, "No stored document matched this question.") || !strings.Contains(prompt, "Question: Berapa hari cuti saya?") {
		t.Errorf("prompt = %q, want the empty retrieval stated beside the question", prompt)
	}
}

// TestChainRetrievalQaFailsOnAStoreErrorBeforeAnyModelCall: a search that
// fails fails the item, named, and no model call is spent on it.
func TestChainRetrievalQaFailsOnAStoreErrorBeforeAnyModelCall(t *testing.T) {
	t.Parallel()

	provider := newAnswerToolProvider(t, []string{assistantAnswer("never read")})
	_, err := runQAWithRetriever(t, provider, &retrieverStore{err: errors.New("collection hr is offline")}, 4,
		map[string]any{"prompt": "Anything?"}, workflow.Item{JSON: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "collection hr is offline") || !strings.Contains(err.Error(), "Question and Answer Chain") {
		t.Fatalf("Execute() = %v, want the store's error, naming the chain", err)
	}
	if chats := provider.recordedChats(); len(chats) != 0 {
		t.Errorf("chat calls = %d, want none after a failed search", len(chats))
	}
}

// TestChainRetrievalQaRefusesWhatIsNotARetriever: a descriptor that reached
// the retriever port without passing through the retriever (pinned data, an
// import) is checked again, before any search or model call.
func TestChainRetrievalQaRefusesWhatIsNotARetriever(t *testing.T) {
	t.Parallel()

	provider := newAnswerToolProvider(t, nil)
	storeDescriptor, _ := answerToolStoreItem(provider.server.URL).JSON["$ai"].(map[string]any)
	for name, tc := range map[string]struct {
		descriptor map[string]any
		want       string
	}{
		"a store, not a retriever": {storeDescriptor, "accepts only a Vector Store Retriever"},
		"a retriever with no store": {map[string]any{"kind": "vectorStoreRetriever", "nodeName": "R", "topK": float64(4)},
			"no vector store in Retrieve mode"},
		"a retriever with a bad limit": {map[string]any{"kind": "vectorStoreRetriever", "nodeName": "R", "topK": float64(0), "store": storeDescriptor},
			"topK"},
	} {
		store := &retrieverStore{}
		_, err := runQAWithRetrieverItem(t, provider, store, workflow.Item{JSON: map[string]any{"$ai": tc.descriptor}},
			map[string]any{"prompt": "Anything?"}, workflow.Item{JSON: map[string]any{}})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Execute() = %v, want a refusal mentioning %q", name, err, tc.want)
		}
		if searches := store.recorded(); len(searches) != 0 {
			t.Errorf("%s: searches = %+v, want none", name, searches)
		}
	}
	if chats := provider.recordedChats(); len(chats) != 0 {
		t.Errorf("chat calls = %d, want none", len(chats))
	}
}

// qaRetrieverDocument is Manual → Question and Answer Chain, with the chain's
// chat model and a Vector Store Retriever over a retrieve-mode store (with its
// embeddings): n8n's question-and-answer template shape.
func qaRetrieverDocument(providerURL string) workflow.Document {
	edge := func(id string, kind workflow.ConnectionKind, source, sourcePort, target, targetPort string) workflow.Connection {
		return workflow.Connection{
			ID: id, Kind: kind,
			Source: workflow.Endpoint{NodeID: source, Port: sourcePort},
			Target: workflow.Endpoint{NodeID: target, Port: targetPort},
		}
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_qa_retriever",
		Name:          "QA over a store",
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{
				ID: "chain", Name: "Question and Answer Chain", Type: nodes.ChainRetrievalQaNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"prompt": "How many days of leave do I get?"},
			},
			{
				ID: "model", Name: "Chat Model", Type: nodes.ChatModelNodeType, TypeVersion: workflow.V(1),
				Parameters:  map[string]any{"model": "gpt-test", "baseUrl": providerURL, "stream": false},
				Credentials: map[string]string{"httpBearerAuth": "cred-key"},
			},
			{
				ID: "retriever", Name: "Vector Store Retriever", Type: nodes.RetrieverVectorStoreNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"topK": float64(2)},
			},
			{
				ID: "store", Name: "Policies Store", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "retrieve", "collection": "hr"},
			},
			{
				ID: "embeddings", Name: "Embeddings", Type: nodes.EmbeddingsNodeType, TypeVersion: workflow.V(1),
				Parameters:  map[string]any{"mode": "cluster", "model": "text-embedding-3-small", "baseUrl": providerURL},
				Credentials: map[string]string{"httpBearerAuth": "cred-key"},
			},
		},
		Connections: []workflow.Connection{
			edge("c-main", workflow.ConnectionMain, "trigger", "main", "chain", "main"),
			edge("c-model", workflow.ConnectionLanguageModel, "model", "model", "chain", "model"),
			edge("c-retriever", workflow.ConnectionRetriever, "retriever", "retriever", "chain", "retriever"),
			edge("c-store", workflow.ConnectionVectorStore, "store", "vectorStore", "retriever", "vectorStore"),
			edge("c-embeddings", workflow.ConnectionEmbedding, "embeddings", "embedding", "store", "embedding"),
		},
		Settings: map[string]any{},
	}
}

// TestChainRetrievalQaRunsOverAStoreThroughTheEngine compiles and runs the
// whole cluster: the store and the retriever are scheduled before the chain,
// and the chain answers from what the store holds.
func TestChainRetrievalQaRunsOverAStoreThroughTheEngine(t *testing.T) {
	t.Parallel()

	provider := newAnswerToolProvider(t, []string{assistantAnswer("You get 20 days of paid leave.")})
	ir, err := workflow.Compile(qaRetrieverDocument(provider.server.URL), answerToolRegistry(t))
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	store := &retrieverStore{matches: []nodes.VectorMatch{{ID: "doc-1", Content: "Paid leave is 20 days per calendar year."}}}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, answerToolPolicy(t, provider.server.URL), sqlGuard(), ai.NewLoopRuntime(), nil, nil, nodes.WithVectorStore(store)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input:       workflow.Item{JSON: map[string]any{}},
		Credentials: answerToolCredentials(),
		Execution:   engine.ExecutionContext{ID: "exec-qa", TenantID: "tenant-qa", WorkflowID: "wf_qa_retriever"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	chainOutput := result.Output["chain"]
	if len(chainOutput) == 0 || len(chainOutput[0]) != 1 || chainOutput[0][0].JSON["text"] != "You get 20 days of paid leave." {
		t.Fatalf("chain output = %#v, want the answer", chainOutput)
	}
	searches := store.recorded()
	if len(searches) != 1 || searches[0] != (retrieverSearch{tenant: "tenant-qa", collection: "hr", topK: 2}) {
		t.Errorf("searches = %+v, want one in the run's tenant with the retriever's topK", searches)
	}
	chats := provider.recordedChats()
	if len(chats) != 1 || !strings.Contains(chats[0], "Paid leave is 20 days per calendar year.") {
		t.Errorf("chat calls = %v, want one carrying the retrieved document", chats)
	}
}

// TestChainRetrievalQaCompileRefusesAMisfitRetrieverCluster: the retriever
// needs its store, the store must be in retrieve mode to be one, and the
// chain still needs its model.
func TestChainRetrievalQaCompileRefusesAMisfitRetrieverCluster(t *testing.T) {
	t.Parallel()

	registry := answerToolRegistry(t)
	without := func(document workflow.Document, connectionID string) workflow.Document {
		kept := make([]workflow.Connection, 0, len(document.Connections))
		for _, connection := range document.Connections {
			if connection.ID != connectionID {
				kept = append(kept, connection)
			}
		}
		document.Connections = kept
		return document
	}

	if _, err := workflow.Compile(qaRetrieverDocument("https://api.openai.com/v1"), registry); err != nil {
		t.Fatalf("Compile(the whole cluster) = %v, want it to compile", err)
	}
	if _, err := workflow.Compile(without(qaRetrieverDocument("https://api.openai.com/v1"), "c-store"), registry); !answerToolCompileCode(err, workflow.ErrorPortRequired) {
		t.Errorf("Compile(a retriever with no store) = %v, want %s", err, workflow.ErrorPortRequired)
	}
	if _, err := workflow.Compile(without(qaRetrieverDocument("https://api.openai.com/v1"), "c-model"), registry); !answerToolCompileCode(err, workflow.ErrorPortRequired) {
		t.Errorf("Compile(a chain with no model) = %v, want %s", err, workflow.ErrorPortRequired)
	}

	asTool := qaRetrieverDocument("https://api.openai.com/v1")
	for index := range asTool.Nodes {
		if asTool.Nodes[index].ID == "store" {
			asTool.Nodes[index].Parameters["mode"] = "retrieve-as-tool"
		}
	}
	_, err := workflow.Compile(asTool, registry)
	if !answerToolCompileCode(err, workflow.ErrorIncompatiblePort) && !answerToolCompileCode(err, workflow.ErrorUnknownPort) {
		t.Errorf("Compile(a retrieve-as-tool store under the retriever) = %v, want a port refusal", err)
	}

	// A chain with no retriever compiles: the context field stays its source.
	noRetriever := without(qaRetrieverDocument("https://api.openai.com/v1"), "c-retriever")
	kept := noRetriever.Nodes[:0]
	for _, candidate := range noRetriever.Nodes {
		if candidate.ID != "retriever" && candidate.ID != "store" && candidate.ID != "embeddings" {
			kept = append(kept, candidate)
		}
	}
	noRetriever.Nodes = kept
	noRetriever.Connections = without(without(noRetriever, "c-store"), "c-embeddings").Connections
	if _, err := workflow.Compile(noRetriever, registry); err != nil {
		t.Errorf("Compile(a chain with no retriever) = %v, want it to compile", err)
	}
}

// TestChainRetrievalQaPlacesRetrievedDocumentsInTheContextSlot: with a
// retriever attached, a template's {context} receives the numbered documents
// found for the item's question, the user turn is the question alone, and an
// empty search fills the slot with nothing.
func TestChainRetrievalQaPlacesRetrievedDocumentsInTheContextSlot(t *testing.T) {
	t.Parallel()

	provider := newAnswerToolProvider(t, []string{assistantAnswer("Twenty days.")})
	store := &retrieverStore{matches: []nodes.VectorMatch{
		{ID: "doc-1", Content: "Paid leave is 20 days per calendar year.", Distance: 0.1},
		{ID: "doc-2", Content: "Leave requests go to your manager.", Distance: 0.2},
	}}
	_, err := runQAWithRetriever(t, provider, store, 2, map[string]any{
		"prompt":  "How many days of leave?",
		"options": map[string]any{"systemPromptTemplate": "Use only this.\nContext: {context}"},
	}, workflow.Item{JSON: map[string]any{"context": "IGNORED ITEM CONTEXT"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	chats := provider.recordedChats()
	if len(chats) != 1 {
		t.Fatalf("chat calls = %d, want one", len(chats))
	}
	messages, _ := answerToolChatMessages(t, chats[0])
	system, _ := messages[0]["content"].(string)
	user, _ := messages[1]["content"].(string)
	want := "Use only this.\nContext: [1] Paid leave is 20 days per calendar year.\n\n[2] Leave requests go to your manager."
	if system != want {
		t.Errorf("system = %q, want %q", system, want)
	}
	if user != "How many days of leave?" {
		t.Errorf("user = %q, want the question alone", user)
	}

	empty := newAnswerToolProvider(t, []string{assistantAnswer("I don't know.")})
	_, err = runQAWithRetriever(t, empty, &retrieverStore{}, 2, map[string]any{
		"prompt":  "How many days of leave?",
		"options": map[string]any{"systemPromptTemplate": "Context: {context}|"},
	}, workflow.Item{JSON: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	messages, _ = answerToolChatMessages(t, empty.recordedChats()[0])
	if system, _ := messages[0]["content"].(string); system != "Context: |" {
		t.Errorf("system = %q, want an empty slot for an empty search", system)
	}
}
