package nodes_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// systemTurn returns the system turn of the n-th model call a chain run got.
func systemTurn(t *testing.T, run *chainRun, call int) string {
	t.Helper()
	if len(*run.bodies) <= call {
		t.Fatalf("model calls = %d, want at least %d", len(*run.bodies), call+1)
	}
	messages := promptContents(t, (*run.bodies)[call])
	if len(messages) == 0 || messages[0]["role"] != "system" {
		t.Fatalf("messages = %#v, want a system turn first", messages)
	}
	system, _ := messages[0]["content"].(string)
	return system
}

// perItemSystemPrompt is a System Prompt Template written as an expression
// that reads the item, so each item's call must carry its own evaluation.
func perItemSystemPrompt(parameters map[string]any) map[string]any {
	parameters["options"] = map[string]any{"systemPromptTemplate": map[string]any{
		"mode": "expression", "value": "Reply in {{ $json.language }}.",
	}}
	return parameters
}

var twoLanguages = []workflow.Item{
	{JSON: map[string]any{"text": "Budi is 34.", "language": "Indonesian"}},
	{JSON: map[string]any{"text": "Anna is 29.", "language": "German"}},
}

func wantSystemTurns(t *testing.T, run *chainRun, want ...string) {
	t.Helper()
	if len(*run.bodies) != len(want) {
		t.Fatalf("model calls = %d, want %d", len(*run.bodies), len(want))
	}
	for call, system := range want {
		if got := systemTurn(t, run, call); got != system {
			t.Errorf("call %d system = %q, want %q", call, got, system)
		}
	}
}

// TestChainsEvaluateAnExpressionSystemPromptPerItem: an expression System
// Prompt Template reaches the model as its value for each item, never as the
// stored expression, in the extractor, the classifier and sentiment analysis.
func TestChainsEvaluateAnExpressionSystemPromptPerItem(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		nodeType   string
		answer     string
		parameters map[string]any
	}{
		{"information extractor", nodes.InformationExtractorNodeType, `{"age":34}`, map[string]any{
			"text":       map[string]any{"mode": "expression", "value": "{{ $json.text }}"},
			"attributes": map[string]any{"values": []any{map[string]any{"name": "age", "type": "number"}}},
		}},
		{"text classifier", nodes.TextClassifierNodeType, `{"classification":"billing"}`, classifierParameters(map[string]any{
			"inputText": map[string]any{"mode": "expression", "value": "{{ $json.text }}"},
		})},
		{"sentiment analysis", nodes.SentimentAnalysisNodeType, `{"sentiment":"neutral","score":0.5}`, map[string]any{
			"inputText": map[string]any{"mode": "expression", "value": "{{ $json.text }}"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run := startChainRun(t, tc.answer)
			if _, err := runChainKind(t, tc.nodeType, perItemSystemPrompt(tc.parameters), run.provider.URL, twoLanguages...); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			wantSystemTurns(t, run, "Reply in Indonesian.", "Reply in German.")
		})
	}
}

// TestSummarizationEvaluatesAnExpressionSystemPrompt: per item, each call
// gets its own item's evaluation; summarizing everything together is one
// call, which takes the first item's, as n8n evaluates it against item 0.
func TestSummarizationEvaluatesAnExpressionSystemPrompt(t *testing.T) {
	t.Parallel()

	perItem := startChainRun(t, "Short.")
	if _, err := runChainKind(t, nodes.ChainSummarizationNodeType, perItemSystemPrompt(map[string]any{
		"operationMode":   nodes.SummaryModePerItem,
		"textToSummarize": map[string]any{"mode": "expression", "value": "{{ $json.text }}"},
	}), perItem.provider.URL, twoLanguages...); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantSystemTurns(t, perItem, "Reply in Indonesian.", "Reply in German.")

	together := startChainRun(t, "Two people.")
	if _, err := runChainKind(t, nodes.ChainSummarizationNodeType, perItemSystemPrompt(map[string]any{
		"operationMode":   nodes.SummaryModeNode,
		"textToSummarize": map[string]any{"mode": "expression", "value": "{{ $json.text }}"},
	}), together.provider.URL, twoLanguages...); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantSystemTurns(t, together, "Reply in Indonesian.")
}

// TestChainsKeepAPlainSystemPromptAndTheDefault: a template written as plain
// text is sent as written, and an absent one leaves the chain's default.
func TestChainsKeepAPlainSystemPromptAndTheDefault(t *testing.T) {
	t.Parallel()

	plain := startChainRun(t, `{"sentiment":"positive","score":1}`)
	if _, err := runChainKind(t, nodes.SentimentAnalysisNodeType, map[string]any{
		"inputText": "Great.",
		"options":   map[string]any{"systemPromptTemplate": "Be terse."},
	}, plain.provider.URL, workflow.Item{JSON: map[string]any{}}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantSystemTurns(t, plain, "Be terse.")

	fallback := startChainRun(t, `{"sentiment":"positive","score":1}`)
	if _, err := runChainKind(t, nodes.SentimentAnalysisNodeType, map[string]any{
		"inputText": "Great.",
	}, fallback.provider.URL, workflow.Item{JSON: map[string]any{}}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := systemTurn(t, fallback, 0); got == "" || got == "Be terse." {
		t.Errorf("default system = %q, want the chain's own default", got)
	}
}
