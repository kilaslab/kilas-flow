package nodes_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// qaTurns returns the system and user turns of the n-th model call a chain
// run received.
func qaTurns(t *testing.T, run *chainRun, call int) (string, string) {
	t.Helper()
	if len(*run.bodies) <= call {
		t.Fatalf("model calls = %d, want at least %d", len(*run.bodies), call+1)
	}
	messages := promptContents(t, (*run.bodies)[call])
	if len(messages) != 2 || messages[0]["role"] != "system" || messages[1]["role"] != "user" {
		t.Fatalf("messages = %#v, want a system turn then a user turn", messages)
	}
	system, _ := messages[0]["content"].(string)
	user, _ := messages[1]["content"].(string)
	return system, user
}

func qaTemplateOptions(template any) map[string]any {
	return map[string]any{"options": map[string]any{"systemPromptTemplate": template}}
}

// TestChainRetrievalQaFillsTheContextSlotOfACustomTemplate: a template that
// writes {context} gets the item's reference text there and {input} the
// question, and the user turn is then the question alone, as n8n sends it.
func TestChainRetrievalQaFillsTheContextSlotOfACustomTemplate(t *testing.T) {
	t.Parallel()

	run := startChainRun(t, "Settings, then Reports.")
	parameters := qaTemplateOptions("You answer HR questions.\nContext: {context}\nThe question was: {input}")
	parameters["prompt"] = "How do I export a report?"
	_, err := runChainKind(t, nodes.ChainRetrievalQaNodeType, parameters, run.provider.URL, workflow.Item{JSON: map[string]any{
		"context": []any{"Settings has an Exports tab.", "Reports can be exported as CSV."},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	system, user := qaTurns(t, run, 0)
	want := "You answer HR questions.\nContext: Settings has an Exports tab.\n\nReports can be exported as CSV.\nThe question was: How do I export a report?"
	if system != want {
		t.Errorf("system = %q, want %q", system, want)
	}
	if user != "How do I export a report?" {
		t.Errorf("user = %q, want the question alone", user)
	}
}

// TestChainRetrievalQaKeepsTheReferenceTextBesideTheQuestionWithoutASlot: a
// custom template that never writes {context} still gets the reference text,
// in the user turn as before, and the template is sent as written.
func TestChainRetrievalQaKeepsTheReferenceTextBesideTheQuestionWithoutASlot(t *testing.T) {
	t.Parallel()

	run := startChainRun(t, "CSV.")
	parameters := qaTemplateOptions("Answer in one word.")
	parameters["prompt"] = "Which format?"
	_, err := runChainKind(t, nodes.ChainRetrievalQaNodeType, parameters, run.provider.URL, workflow.Item{JSON: map[string]any{
		"context": "Reports can be exported as CSV.",
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	system, user := qaTurns(t, run, 0)
	if system != "Answer in one word." {
		t.Errorf("system = %q, want the template as written", system)
	}
	if user != "Reference text:\nReports can be exported as CSV.\n\nQuestion: Which format?" {
		t.Errorf("user = %q, want the reference text beside the question", user)
	}
}

// TestChainRetrievalQaResolvesAnExpressionTemplatePerItem: the template is an
// expression evaluated against each item, and the slots it writes in its own
// text are filled after the expressions are.
func TestChainRetrievalQaResolvesAnExpressionTemplatePerItem(t *testing.T) {
	t.Parallel()

	run := startChainRun(t, "ok")
	parameters := qaTemplateOptions(map[string]any{
		"mode": "expression", "value": "Answer in {{ $json.language }}.\n---\n{context}",
	})
	parameters["prompt"] = map[string]any{"mode": "expression", "value": "{{ $json.q }}"}
	_, err := runChainKind(t, nodes.ChainRetrievalQaNodeType, parameters, run.provider.URL,
		workflow.Item{JSON: map[string]any{"language": "Indonesian", "q": "Berapa?", "context": "Dua puluh."}},
		workflow.Item{JSON: map[string]any{"language": "English", "q": "How many?", "context": "Twenty."}},
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	for call, want := range []struct{ system, user string }{
		{"Answer in Indonesian.\n---\nDua puluh.", "Berapa?"},
		{"Answer in English.\n---\nTwenty.", "How many?"},
	} {
		system, user := qaTurns(t, run, call)
		if system != want.system || user != want.user {
			t.Errorf("call %d = (%q, %q), want (%q, %q)", call, system, user, want.system, want.user)
		}
	}
}

// TestChainRetrievalQaFillsOnlyTheSlotsTheAuthorWrote: a {context} that
// arrives inside an expression's result, inside the documents themselves or
// inside the question is that text, not a slot. The documents land once,
// where the author put them, and nothing they or the item carry is scanned
// again.
func TestChainRetrievalQaFillsOnlyTheSlotsTheAuthorWrote(t *testing.T) {
	t.Parallel()

	run := startChainRun(t, "ok")
	parameters := qaTemplateOptions(map[string]any{
		"mode": "expression", "value": "Docs: {context}\nNote: {{ $json.note }}",
	})
	parameters["prompt"] = map[string]any{"mode": "expression", "value": "{{ $json.q }}"}
	_, err := runChainKind(t, nodes.ChainRetrievalQaNodeType, parameters, run.provider.URL, workflow.Item{JSON: map[string]any{
		"note":    "also see {context} and {input}",
		"q":       "what is {context}?",
		"context": "DOC says {input} and {context}",
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	system, user := qaTurns(t, run, 0)
	want := "Docs: DOC says {input} and {context}\nNote: also see {context} and {input}"
	if system != want {
		t.Errorf("system = %q, want %q", system, want)
	}
	if strings.Count(system, "DOC says") != 1 {
		t.Errorf("system = %q, want the documents exactly once", system)
	}
	if user != "what is {context}?" {
		t.Errorf("user = %q, want the question verbatim", user)
	}

	// A template whose only {context} comes from an expression's result does
	// not place the documents: they stay beside the question.
	run = startChainRun(t, "ok")
	parameters = qaTemplateOptions(map[string]any{"mode": "expression", "value": "{{ $json.prompt }}"})
	parameters["prompt"] = "Q?"
	_, err = runChainKind(t, nodes.ChainRetrievalQaNodeType, parameters, run.provider.URL, workflow.Item{JSON: map[string]any{
		"prompt": "Use {context}.", "context": "DOC",
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	system, user = qaTurns(t, run, 0)
	if system != "Use {context}." || user != "Reference text:\nDOC\n\nQuestion: Q?" {
		t.Errorf("turns = (%q, %q), want the result as text and the documents beside the question", system, user)
	}
}

// TestChainRetrievalQaDefaultTemplateIsUnchanged: with no template the chain
// sends its own system turn and the reference text beside the question.
func TestChainRetrievalQaDefaultTemplateIsUnchanged(t *testing.T) {
	t.Parallel()

	run := startChainRun(t, "ok")
	_, err := runChainKind(t, nodes.ChainRetrievalQaNodeType, map[string]any{
		"prompt": "Q?", "options": map[string]any{"systemPromptTemplate": "   "},
	}, run.provider.URL, workflow.Item{JSON: map[string]any{"context": "DOC"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	system, user := qaTurns(t, run, 0)
	if !strings.Contains(system, "reference text") || strings.Contains(system, "{context}") {
		t.Errorf("system = %q, want the chain's own default", system)
	}
	if user != "Reference text:\nDOC\n\nQuestion: Q?" {
		t.Errorf("user = %q, want the reference text beside the question", user)
	}
}
