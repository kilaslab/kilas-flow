package staging

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

type fixedVariables []repository.Variable

func (fixed fixedVariables) ListVariables(context.Context, repository.TenantScope) ([]repository.Variable, error) {
	return fixed, nil
}

// Each way to write a variable is found, and only what is read and has no
// staging value is named.
func TestTheVariablesThatAreTheSameOnStaging(t *testing.T) {
	service := &Service{variables: fixedVariables{
		{Key: "API"}, {Key: "HOST"}, {Key: "PORT"}, {Key: "REGION"}, {Key: "TESTED", StagingValue: "x"}, {Key: "UNREAD"}, {Key: "SWITCHED_OFF"},
	}}
	document := workflow.Document{Nodes: []workflow.Node{
		{ID: "a", Parameters: map[string]any{"url": "{{ $vars.API }}/{{ $vars.TESTED }}", "options": map[string]any{"list": []any{`{{ $vars["HOST"] }}`, `{{ $vars['PORT'] }}`}}}},
		{ID: "b", Parameters: map[string]any{"jsCode": "return [{json: {r: $vars?.REGION, other: $varsity.UNREAD, text: 'UNREAD'}}]"}},
		{ID: "c", Disabled: true, Parameters: map[string]any{"url": "{{ $vars.SWITCHED_OFF }}"}},
	}}
	notices, err := service.sameVariables(t.Context(), repository.TenantScope{ID: "t"}, document)
	want := "staging reads the same value as production for $vars.API, $vars.HOST, $vars.PORT, $vars.REGION. Give a variable a staging value if it should read another."
	if err != nil || len(notices) != 1 || notices[0].Message != want {
		t.Errorf("notices = %+v, %v", notices, err)
	}
	if notices, err := service.sameVariables(t.Context(), repository.TenantScope{ID: "t"}, workflow.Document{Nodes: document.Nodes[2:]}); err != nil || len(notices) != 0 {
		t.Errorf("nothing is read: %+v, %v", notices, err)
	}
}
