package nodes_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runcode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// batchShapedNodes are the native nodes whose answer depends on the whole batch
// they are handed, or that act once per batch. Each must be WholeBatch: under
// continue-on-fail the runner otherwise splits a node into one-item calls, and
// each of these then computes something plausible and wrong for every item.
var batchShapedNodes = map[string]string{
	nodes.AggregateNodeType:          "folds every item into one",
	nodes.SummarizeNodeType:          "groups and counts across items",
	nodes.LimitNodeType:              "keeps the first or last N of the batch",
	nodes.RemoveDuplicatesNodeType:   "compares items with each other",
	nodes.SortNodeType:               "orders the batch",
	nodes.JSCodeNodeType:             "the body sees $input.all()",
	nodes.PyCodeNodeType:             "the body sees _items",
	nodes.ForeignCodeNodeType:        "the body sees the whole batch",
	nodes.RespondNodeType:            "answers the caller once, with the first item or all of them",
	nodes.CodeNodeType:               "runs once for all items by default",
	nodes.ExecuteWorkflowNodeType:    "calls the workflow once with all items by default",
	nodes.GoogleSheetsNodeType:       "reads the sheet once and writes the batch in one request, and fails as one operation",
	nodes.AirtableNodeType:           "writes ten records to a request across items, and reports each item's outcome",
	nodes.ChainSummarizationNodeType: "answers once for the whole batch in version 1's together mode",
	nodes.HTMLNodeType:               "the table operation folds every item into one table",
	nodes.ConvertToFileNodeType:      "csv, xlsx and json write one file from every item",
	nodes.FormNodeType:               "shows one page for the whole batch, filled in once",
	nodes.MemoryManagerNodeType:      "reads or edits one conversation once per batch",
	nodes.ExecuteCommandNodeType:     "runs one command for the batch by default",
	nodes.RespondToChatNodeType:      "sends one chat message per batch, from the first item",
	nodes.WaitNodeType:               "waits once for the whole batch",
	nodes.SendEventNodeType:          "sends the batch's events together, and reports each item's outcome",
}

// perItemNodes are the native nodes an item is the unit of work for: one item
// in, its own result out, so a tolerated failure is resolved item by item.
var perItemNodes = map[string]bool{
	"kilasflow.calculator": true, nodes.DatastoreNodeType: true, nodes.DateTimeNodeType: true,
	nodes.EmbeddingsNodeType: true, nodes.ExtractFromFileNodeType: true,
	nodes.FilterNodeType: true, nodes.GmailNodeType: true, nodes.GoogleDriveNodeType: true, "kilasflow.httpRequest": true,
	"kilasflow.if": true, nodes.MySQLNodeType: true, nodes.NoOpNodeType: true, nodes.PostgresNodeType: true,
	"kilasflow.set": true, nodes.SplitOutNodeType: true, nodes.SQLiteNodeType: true, nodes.StopAndErrorNodeType: true,
	"kilasflow.switch": true, nodes.VectorStorePGVectorNodeType: true, nodes.VectorStorePineconeNodeType: true,
	nodes.VectorStoreQdrantNodeType: true, nodes.VectorStoreSupabaseNodeType: true,
	nodes.AgentNodeType: true, nodes.ChainNodeType: true, nodes.DocumentLoaderNodeType: true,
	nodes.OpenAIAppNodeType: true, nodes.GoogleGeminiAppNodeType: true,
	nodes.InformationExtractorNodeType: true, nodes.TextClassifierNodeType: true,
	nodes.ChainRetrievalQaNodeType: true, nodes.SentimentAnalysisNodeType: true,
	nodes.EmailSendNodeType: true, nodes.RssFeedReadNodeType: true, nodes.RenameKeysNodeType: true,
	nodes.CryptoNodeType: true, nodes.JWTNodeType: true, nodes.XMLNodeType: true, nodes.MarkdownNodeType: true, nodes.CompressionNodeType: true,
	nodes.EditImageNodeType:   true,
	nodes.CodingAgentNodeType: true,
	nodes.RedisNodeType:       true,
	nodes.SlackNodeType:       true, nodes.DiscordNodeType: true, nodes.WhatsAppNodeType: true,
	nodes.WordPressNodeType:        true,
	nodes.MicrosoftOutlookNodeType: true,
	nodes.MicrosoftExcelNodeType:   true,
	nodes.RedditNodeType:           true,
	nodes.NotionNodeType:           true,
	nodes.ReadWriteFileNodeType:    true,
	nodes.GitHubNodeType:           true,
	nodes.SupabaseNodeType:         true,
	nodes.FacebookGraphAPINodeType: true,
	nodes.OpenWeatherMapNodeType:   true,
	nodes.HackerNewsNodeType:       true,
	nodes.LinkedInNodeType:         true,
	nodes.GoogleCalendarNodeType:   true, nodes.GoogleDocsNodeType: true,
	nodes.GoogleAnalyticsNodeType: true,
	nodes.GoogleTasksNodeType:     true,
	nodes.YouTubeNodeType:         true, nodes.ExecutionDataNodeType: true,
	nodes.APITemplateIoNodeType: true,
	nodes.KilasFlowNodeType:     true,
}

// Every native node the runner could split into one-item calls is classified,
// and every batch-shaped one is WholeBatch.
//
// The classification is the test: a new node with one item input fails here
// until its author says which kind it is, so a batch node cannot forget the
// flag the way Aggregate, Summarize, Limit and Remove Duplicates did.
func TestEveryBatchShapedNodeIsWholeBatch(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	for _, definition := range registry.List() {
		if !splittable(definition) {
			continue
		}
		// Version 2 of the summarization chain writes one summary per item, so
		// an item is its unit of work; version 1's together mode is the
		// batch-shaped one.
		if definition.Type == nodes.ChainSummarizationNodeType && definition.Version == nodes.ChainSummarizationV2Version {
			if definition.WholeBatch {
				t.Errorf("%s v%s summarizes each item on its own and should not be WholeBatch", definition.Type, definition.Version)
			}
			continue
		}
		// Version 1 is batch-shaped in its together mode only: its each-item
		// mode answers per item, and split it lets one failed item fail alone.
		if definition.Type == nodes.ChainSummarizationNodeType {
			together := definition.WholeBatchFor != nil && definition.WholeBatchFor(map[string]any{}) &&
				definition.WholeBatchFor(map[string]any{"operationMode": nodes.SummaryModeNode})
			if definition.WholeBatch || !together || definition.WholeBatchFor(map[string]any{"operationMode": nodes.SummaryModePerItem}) {
				t.Errorf("%s v%s must be whole-batch in its together mode (the default) and not in its each-item mode", definition.Type, definition.Version)
			}
			continue
		}
		if reason, batch := batchShapedNodes[definition.Type]; batch {
			if !definition.WholeBatch {
				t.Errorf("%s v%s is not WholeBatch, but it %s: under continue-on-fail it would run one item at a time",
					definition.Type, definition.Version, reason)
			}
			continue
		}
		if !perItemNodes[definition.Type] {
			t.Errorf("%s v%s has one item input and is not classified: add it to batchShapedNodes (and set WholeBatch) "+
				"or to perItemNodes", definition.Type, definition.Version)
		}
	}
	for nodeType := range batchShapedNodes {
		if !registry.HasType(nodeType) {
			t.Errorf("batchShapedNodes names %s, which is not registered", nodeType)
		}
	}
}

// A whole-batch node with a per-item mode still continues past a failed item
// in that mode: it reports each item's outcome, as the JavaScript Code node
// does, and the runner routes the failed ones. Without tolerance it still
// stops at the first failure.
func TestPerItemModesOfWholeBatchNodesReportEachItem(t *testing.T) {
	items := workflow.NodeInput{"main": {
		{JSON: map[string]any{"n": float64(1)}},
		{JSON: map[string]any{"n": float64(2)}},
		{JSON: map[string]any{"n": float64(3)}},
	}}
	check := func(t *testing.T, label string, run func(engine.Request) (workflow.NodeOutput, error)) {
		t.Helper()
		_, err := run(engine.Request{TolerateItemFailures: true})
		var outcomes engine.ItemOutcomes
		if !errors.As(err, &outcomes) {
			t.Fatalf("%s: tolerated error = %v, want each item's outcome", label, err)
		}
		if len(outcomes) != 3 || outcomes[0].Err != nil || outcomes[1].Err == nil || outcomes[2].Err != nil {
			t.Fatalf("%s: outcomes = %+v, want the second item failed and the others through", label, outcomes)
		}
		if len(outcomes[2].Items) != 1 || outcomes[2].Items[0].JSON["n"] != float64(3) {
			t.Errorf("%s: third outcome = %+v, want the item after the failure run", label, outcomes[2].Items)
		}
		_, err = run(engine.Request{})
		if err == nil || errors.As(err, &outcomes) {
			t.Errorf("%s: untolerated error = %v, want the first failure alone", label, err)
		}
	}

	t.Run("execute workflow", func(t *testing.T) {
		executor := flowExecutor(t, nodes.ExecuteWorkflowExecutorID)
		ir := flowNode(t, nodes.ExecuteWorkflowNodeType, map[string]any{
			"workflowId": "wf_child", "itemsPerCall": "eachItem"})
		check(t, "execute workflow", func(request engine.Request) (workflow.NodeOutput, error) {
			request.Workflows = failOnTwo{}
			return executor.Execute(context.Background(), ir, items, request)
		})

		// A field that cannot be worked out on the first item fails that item, and is
		// named with its number. It failed all three before one of them was sent.
		ir.Parameters["inputFields"] = map[string]any{"n": map[string]any{"mode": "expression", "value": "{{ $json.n == 1 ? $json.n.toUpperCase() : 3 }}"}}
		_, err := executor.Execute(context.Background(), ir, items, engine.Request{TolerateItemFailures: true, Workflows: failOnTwo{}})
		var outcomes engine.ItemOutcomes
		if !errors.As(err, &outcomes) || outcomes[0].Err == nil || outcomes[1].Err != nil || outcomes[2].Err != nil {
			t.Fatalf("outcomes = %+v (%v), want the first item failed alone", outcomes, err)
		}
		if !strings.Contains(outcomes[0].Err.Error(), "item 1: ") {
			t.Errorf("error = %v, want the item named", outcomes[0].Err)
		}
		ir.Parameters["itemsPerCall"] = "allItems"
		ir.Parameters["inputFields"] = map[string]any{"n": map[string]any{"mode": "expression", "value": "{{ $json.n == 3 ? $json.n.toUpperCase() : 1 }}"}}
		if _, err := executor.Execute(context.Background(), ir, items, engine.Request{Workflows: failOnTwo{}}); err == nil || !strings.Contains(err.Error(), "item 3: input fields: ") {
			t.Errorf("error = %v, want the third item named", err)
		}
	})
	t.Run("go code", func(t *testing.T) {
		compiler := toolchainOrSkip(t)
		executor := nodes.NewCodeExecutor(compiler, runcode.NewMemoryCache(), runcode.DefaultLimits())
		ir := codeIR(t, map[string]any{"mode": nodes.CodeModeEachItem, "code": `
	if items[0].JSON["n"].(float64) == 2 {
		return nil, errors.New("two is refused")
	}
	return items, nil
`})
		check(t, "go code", func(request engine.Request) (workflow.NodeOutput, error) {
			return executor.Execute(context.Background(), ir, items, request)
		})
	})
}

// failOnTwo is a called workflow that refuses the item whose n is 2 and hands
// every other item back.
type failOnTwo struct{}

func (failOnTwo) InvokeWorkflow(_ context.Context, _ engine.ExecutionContext, call engine.WorkflowCall) (engine.WorkflowCallResult, error) {
	for _, item := range call.Items {
		if item.JSON["n"] == float64(2) {
			return engine.WorkflowCallResult{}, errors.New("two is refused")
		}
	}
	return engine.WorkflowCallResult{Items: call.Items}, nil
}

// splittable mirrors the runner's perItemTolerance: one item input and not a
// loop entry. Execute Once is a setting, not a property of the type.
func splittable(definition node.Definition) bool {
	if definition.LoopEntry || definition.Type == nodes.UnsupportedNodeType {
		return false
	}
	ports := 0
	for _, port := range definition.Inputs {
		if port.Kind == workflow.ConnectionMain {
			ports++
		}
	}
	return ports == 1
}
