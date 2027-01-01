package handlers

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What the workflow uses in production is a person's to share, of every kind,
// also when it stands in for something else. What a person shared stays.
func TestAnAgentSharesNothingOfProductions(t *testing.T) {
	kinds := map[string]func(scope *workflow.StagingScope) *map[string]string{
		"credential":        func(scope *workflow.StagingScope) *map[string]string { return &scope.Credentials },
		"data table":        func(scope *workflow.StagingScope) *map[string]string { return &scope.DataTables },
		"workflow":          func(scope *workflow.StagingScope) *map[string]string { return &scope.Workflows },
		"vector collection": func(scope *workflow.StagingScope) *map[string]string { return &scope.Collections },
	}
	for name, field := range kinds {
		for _, try := range []struct {
			before, scope map[string]string
			refused       bool
		}{
			{nil, map[string]string{"a": "test"}, false},
			{nil, map[string]string{"a": "a"}, true},
			{nil, map[string]string{"a": "b", "b": "a"}, true},
			{map[string]string{"a": "a"}, map[string]string{"a": "a", "b": "test"}, false},
			{map[string]string{"a": "a"}, map[string]string{"a": "a", "b": "a"}, true},
		} {
			var before, scope workflow.StagingScope
			*field(&before), *field(&scope) = try.before, try.scope
			err := sharesProductions(before, scope)
			if refused := err != nil && strings.Contains(err.Error(), "the "+name+" "); refused != try.refused || (err != nil) != refused {
				t.Errorf("%s %v after %v: %v, want refused %v", name, try.scope, try.before, err, try.refused)
			}
		}
	}
	files := workflow.StagingScope{Allow: []string{"files"}}
	if err := sharesProductions(workflow.StagingScope{}, files); err == nil {
		t.Error("an agent lets staging use the server's files")
	}
	if err := sharesProductions(files, files); err != nil {
		t.Errorf("what a person allowed is refused: %v", err)
	}
}
