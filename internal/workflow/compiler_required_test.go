package workflow_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// compileIssues compiles a manual trigger wired to one node and returns the
// issues about that node.
func compileIssues(t *testing.T, target workflow.Node, catalogue workflow.Catalog) []workflow.ValidationError {
	t.Helper()
	return compileIssuesWith(t, workflow.Compile, target, catalogue, nil)
}

// compileIssuesWith is compileIssues through one of the compile entry points,
// with the target's pinned items when pinned is not nil.
func compileIssuesWith(t *testing.T, compile func(workflow.Document, workflow.Catalog) (workflow.IR, error), target workflow.Node, catalogue workflow.Catalog, pinned []workflow.Item) []workflow.ValidationError {
	t.Helper()
	var pinData map[string][]workflow.Item
	if pinned != nil {
		pinData = map[string][]workflow.Item{target.Name: pinned}
	}
	_, err := compile(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_required",
		Name:          "Required fields",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			target,
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: target.ID, Port: "main"},
		}},
		Settings: map[string]any{},
		PinData:  pinData,
	}, catalogue)
	if err == nil {
		return nil
	}
	var validation *workflow.ValidationErrors
	if !errors.As(err, &validation) {
		t.Fatalf("Compile() error = %v, want ValidationErrors", err)
	}
	var about []workflow.ValidationError
	for _, issue := range validation.Issues {
		if issue.NodeID == target.ID {
			about = append(about, issue)
		}
	}
	return about
}

func registryCatalog(t *testing.T) *node.Registry {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	return registry
}

func TestCompileRefusesABlankRequiredParameterOnceByItsPath(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)

	// Absent and blank are the same fact, and the node's own validator says
	// it too ("url is required"): one issue, on the field.
	for name, parameters := range map[string]map[string]any{
		"absent": {"method": "GET"},
		"blank":  {"method": "GET", "url": "   "},
	} {
		t.Run(name, func(t *testing.T) {
			issues := compileIssues(t, workflow.Node{ID: "http", Name: "HTTP Request", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1), Parameters: parameters}, registry)
			if len(issues) != 1 {
				t.Fatalf("issues = %#v, want exactly one", issues)
			}
			issue := issues[0]
			if issue.Code != workflow.ErrorRequiredConfig || issue.Path != "/nodes/1/parameters/url" {
				t.Errorf("issue = %#v, want config.required at /nodes/1/parameters/url", issue)
			}
			if want := `node "http": url is required`; issue.Message != want {
				t.Errorf("message = %q, want %q", issue.Message, want)
			}
		})
	}
}

func TestCompileKeepsTheValidatorsReasonWhenItRestatesAMissingField(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)

	issues := compileIssues(t, workflow.Node{ID: "tool", Name: "HTTP Tool", Type: "kilasflow.httpTool", TypeVersion: workflow.V(1), Parameters: map[string]any{"method": "GET", "url": "https://example.com"}}, registry)
	var required []workflow.ValidationError
	for _, issue := range issues {
		switch issue.Code {
		case workflow.ErrorRequiredConfig:
			required = append(required, issue)
		case workflow.ErrorInvalidConfig:
			t.Errorf("a validator issue beside the field's own: %#v", issue)
		}
	}
	if len(required) != 1 {
		t.Fatalf("required issues = %#v, want one for toolDescription", required)
	}
	if got, want := required[0].Message, `node "tool": toolDescription is required so the model knows when to call it`; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
	if got, want := required[0].Path, "/nodes/1/parameters/toolDescription"; got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
}

func TestCompileAcceptsFilledRequiredParametersOfEveryShape(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)

	for name, url := range map[string]any{
		"text":       "https://example.com",
		"expression": map[string]any{"mode": "expression", "value": "{{ $json.url }}"},
	} {
		t.Run(name, func(t *testing.T) {
			if issues := compileIssues(t, workflow.Node{ID: "http", Name: "HTTP Request", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1), Parameters: map[string]any{"method": "GET", "url": url}}, registry); len(issues) != 0 {
				t.Errorf("issues = %#v, want none", issues)
			}
		})
	}
}

// requiredStub is a catalogue entry with one required parameter and a
// validator that says whatever the test needs it to.
func requiredStub(validate func(workflow.Node) error) workflow.Catalog {
	return catalog{
		"kilasflow.manual": {Type: "kilasflow.manual", Version: workflow.V(1), Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}},
		"test.target": {
			Type: "test.target", Version: workflow.V(1),
			Inputs:             []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			RequiredParameters: []string{"url"},
			ParameterMissing:   func(_ string, value any) bool { return value == nil || value == "" },
			Validate:           validate,
		},
	}
}

func TestCompileFoldsOnlyAValidatorSentenceThatRestatesTheMissingField(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name     string
		invalid  error
		messages []string
	}{
		{name: "the bare restatement", invalid: fmt.Errorf("url is required"), messages: []string{`node "target": url is required`}},
		{name: "a restatement with a reason", invalid: fmt.Errorf("url is required: name the endpoint"), messages: []string{`node "target": url is required: name the endpoint`}},
		{name: "no validator issue", invalid: nil, messages: []string{`node "target": url is required`}},
		{
			name: "another field's requirement", invalid: fmt.Errorf("urlPrefix is required"),
			messages: []string{`node "target" configuration is invalid: urlPrefix is required`, `node "target": url is required`},
		},
		{
			name: "a different sentence about the field", invalid: fmt.Errorf("url (the endpoint) is required"),
			messages: []string{`node "target" configuration is invalid: url (the endpoint) is required`, `node "target": url is required`},
		},
		{
			name: "a joined error", invalid: errors.Join(fmt.Errorf("url is required"), fmt.Errorf("method is unknown")),
			messages: []string{"node \"target\" configuration is invalid: url is required\nmethod is unknown", `node "target": url is required`},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Issues come back in path order: the node's own before its fields'.
			issues := compileIssues(t, workflow.Node{ID: "target", Name: "Target", Type: "test.target", TypeVersion: workflow.V(1), Parameters: map[string]any{"url": ""}}, requiredStub(func(workflow.Node) error { return testCase.invalid }))
			var messages []string
			for _, issue := range issues {
				messages = append(messages, issue.Message)
			}
			if fmt.Sprint(messages) != fmt.Sprint(testCase.messages) {
				t.Errorf("messages = %q, want %q", messages, testCase.messages)
			}
		})
	}
}

func TestCompileWithoutAMissingRuleAsksOnlyForAbsentParameters(t *testing.T) {
	t.Parallel()
	stub := requiredStub(nil).(catalog)
	target := stub["test.target"]
	target.ParameterMissing = nil
	stub["test.target"] = target

	if issues := compileIssues(t, workflow.Node{ID: "target", Name: "Target", Type: "test.target", TypeVersion: workflow.V(1), Parameters: map[string]any{"url": ""}}, stub); len(issues) != 0 {
		t.Errorf("issues = %#v, want none: a catalogue with no rule counts only absence", issues)
	}
	if issues := compileIssues(t, workflow.Node{ID: "target", Name: "Target", Type: "test.target", TypeVersion: workflow.V(1)}, stub); len(issues) != 1 {
		t.Errorf("issues = %#v, want one for the absent url", issues)
	}
}

func TestCompileAsksForADataTableOnlyWhereTheOperationActsOnOne(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)
	blankLocator := map[string]any{"__rl": true, "mode": "list", "value": ""}

	for operation, wantRequired := range map[string]bool{"create": false, "list": false, "insert": true} {
		t.Run(operation, func(t *testing.T) {
			parameters := map[string]any{"operation": operation, "dataTableId": blankLocator, "name": "Metrics"}
			issues := compileIssues(t, workflow.Node{ID: "table", Name: "Data table", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1), Parameters: parameters}, registry)
			required := false
			for _, issue := range issues {
				if issue.Path == "/nodes/1/parameters/dataTableId" {
					required = true
				}
			}
			if required != wantRequired {
				t.Errorf("dataTableId required = %v, want %v (issues %#v)", required, wantRequired, issues)
			}
		})
	}
}
