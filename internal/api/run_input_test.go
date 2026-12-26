package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A run starts from one item, and an item is a JSON object. Anything else is
// refused on the field that holds it, by both ways to start a manual run and
// before an idempotency key is spent on it. It used to be queued: the caller
// read 202, and the reason was only in the failed run.
func TestARunRefusesAnInputThatIsNoObject(t *testing.T) {
	db := sharedIdempotencyDB(t)
	handler := newIdempotentAPI(t, db, repository.DefaultTenantID, repository.NewExecutionStore(db.DB), nil)
	draft := validManualWorkflow("Runnable")
	run := runPath(createWorkflow(t, handler, draft).ID)

	for _, row := range []struct {
		input any
		kind  string
	}{
		{[]any{1}, "array"}, {[]any{map[string]any{"a": 1}}, "array"}, {"Ada", "string"}, {5, "number"}, {true, "boolean"},
	} {
		for name, answer := range map[string]*httptest.ResponseRecorder{
			"run":        postWithKey(t, handler, run, "", map[string]any{"input": row.input}),
			"a test run": postWithKey(t, handler, run, "", map[string]any{"input": row.input, "test": true}),
			"with a key": postWithKey(t, handler, run, "key-1", map[string]any{"input": row.input}),
			"run-draft":  postWithKey(t, handler, run+"-draft", "", map[string]any{"input": row.input, "document": workflowDraft(draft)}),
		} {
			var problem struct {
				Detail string `json:"detail"`
				Errors []struct{ Location string }
			}
			if err := json.Unmarshal(answer.Body.Bytes(), &problem); err != nil {
				t.Fatalf("%s with input %v answered %s", name, row.input, answer.Body)
			}
			if answer.Code != http.StatusUnprocessableEntity || len(problem.Errors) != 1 ||
				problem.Errors[0].Location != "body.input" || !strings.Contains(problem.Detail, "it is a JSON "+row.kind) {
				t.Errorf("%s with input %v = %d %s, want 422 on body.input naming the %s", name, row.input, answer.Code, answer.Body, row.kind)
			}
		}
	}
	for _, body := range []map[string]any{{}, {"input": nil}, {"input": map[string]any{}}, {"input": map[string]any{"a": []any{1}}}} {
		if answer := postWithKey(t, handler, run, "", body); answer.Code != http.StatusAccepted {
			t.Errorf("run with body %v = %d %s, want 202", body, answer.Code, answer.Body)
		}
	}
	if answer := postWithKey(t, handler, run, "key-1", map[string]any{"input": map[string]any{"a": 1}}); answer.Code != http.StatusAccepted {
		t.Errorf("the corrected request with the refused one's key = %d %s, want 202", answer.Code, answer.Body)
	}
}
