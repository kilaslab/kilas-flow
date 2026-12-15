package workflow_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A version already let in (activated, or queued as a manual run) is
// recompiled on every run, so the rule that let it in has to be the rule it
// runs under: a blank field the gate did not refuse must not stop its runs.
func TestCompileAdmittedCountsOnlyAnAbsentRequiredParameterAsMissing(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)
	// The RSS reader has no validator of its own, so the required-field rule
	// is the only thing that can refuse its URL here.
	rss := func(parameters map[string]any) workflow.Node {
		return workflow.Node{ID: "feed", Name: "Feed", Type: "kilasflow.rssFeedRead", TypeVersion: workflow.V(1), Parameters: parameters}
	}
	blank := map[string]any{"url": "  "}
	absent := map[string]any{}

	for name, compile := range map[string]func(workflow.Document, workflow.Catalog) (workflow.IR, error){
		"CompileAdmitted":         workflow.CompileAdmitted,
		"CompileAdmittedUnpinned": workflow.CompileAdmittedUnpinned,
	} {
		t.Run(name, func(t *testing.T) {
			if issues := compileIssuesWith(t, compile, rss(blank), registry, nil); len(issues) != 0 {
				t.Errorf("blank url: issues = %#v, want none", issues)
			}
			issues := compileIssuesWith(t, compile, rss(absent), registry, nil)
			if len(issues) != 1 || issues[0].Code != workflow.ErrorRequiredConfig || issues[0].Path != "/nodes/1/parameters/url" {
				t.Errorf("absent url: issues = %#v, want config.required at /nodes/1/parameters/url", issues)
			}
		})
	}
	for name, compile := range map[string]func(workflow.Document, workflow.Catalog) (workflow.IR, error){
		"Compile":         workflow.Compile,
		"CompileUnpinned": workflow.CompileUnpinned,
	} {
		t.Run(name, func(t *testing.T) {
			issues := compileIssuesWith(t, compile, rss(blank), registry, nil)
			if len(issues) != 1 || issues[0].Code != workflow.ErrorRequiredConfig {
				t.Errorf("blank url: issues = %#v, want config.required", issues)
			}
		})
	}
}

// Under the admitted rule a blank field is the node validator's to judge, as
// it was before blanks counted as missing: HTTP Request's "url is required"
// is reported as it was then, as a configuration issue.
func TestCompileAdmittedLeavesABlankFieldToTheNodesValidator(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)

	issues := compileIssuesWith(t, workflow.CompileAdmitted, workflow.Node{
		ID: "http", Name: "HTTP Request", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"method": "GET", "url": ""},
	}, registry, nil)
	if len(issues) != 1 || issues[0].Code != workflow.ErrorInvalidConfig {
		t.Fatalf("issues = %#v, want the validator's one config.invalid", issues)
	}
	if want := `node "http" configuration is invalid: url is required`; issues[0].Message != want {
		t.Errorf("message = %q, want %q", issues[0].Message, want)
	}
}

// The admitted pair differ from each other the way Compile and
// CompileUnpinned do: only the pinned one lets a pin stand in for the node.
func TestCompileAdmittedHonoursPinsAndItsUnpinnedCounterpartDoesNot(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)
	feed := workflow.Node{ID: "feed", Name: "Feed", Type: "kilasflow.rssFeedRead", TypeVersion: workflow.V(1)}
	pins := []workflow.Item{{JSON: map[string]any{"title": "pinned"}}}

	if issues := compileIssuesWith(t, workflow.CompileAdmitted, feed, registry, pins); len(issues) != 0 {
		t.Errorf("CompileAdmitted: issues = %#v, want none for a pinned node", issues)
	}
	if issues := compileIssuesWith(t, workflow.CompileAdmittedUnpinned, feed, registry, pins); len(issues) != 1 {
		t.Errorf("CompileAdmittedUnpinned: issues = %#v, want the absent url", issues)
	}
}

// Fields whose blank value means something at run time are not required, so
// neither rule refuses them: the chains read the item's chatInput, an empty
// Host Event list listens for nothing, and a blank Postgres schema leaves the
// table name to the search_path.
func TestCompileDoesNotRefuseAFieldWhoseBlankValueRuns(t *testing.T) {
	t.Parallel()
	registry := registryCatalog(t)

	for _, testCase := range []struct {
		nodeType string
		version  workflow.TypeVersion
		key      string
		blank    any
		// What makes the field shown, where a fresh node hides it.
		shown map[string]any
	}{
		{"kilasflow.chainRetrievalQa", workflow.V(1), "prompt", "", nil},
		{"kilasflow.informationExtractor", workflow.V(1), "text", "  ", nil},
		{"kilasflow.textClassifier", workflow.V(1), "inputText", "", nil},
		{"kilasflow.sentimentAnalysis", workflow.V(1), "inputText", map[string]any{"mode": "expression", "value": "{{  }}"}, nil},
		{"kilasflow.hostEvent", workflow.V(1), "events", []any{}, nil},
		{"kilasflow.postgres", workflow.V(2), "schema", map[string]any{"__rl": true, "mode": "list", "value": ""}, map[string]any{"operation": "select"}},
		{"kilasflow.postgresTool", workflow.V(2), "schema", map[string]any{"__rl": true, "mode": "name", "value": ""}, map[string]any{"operation": "insert"}},
	} {
		t.Run(testCase.nodeType+"/"+testCase.key, func(t *testing.T) {
			definition, found := registry.Lookup(testCase.nodeType, testCase.version)
			if !found {
				t.Fatalf("%s@%s is not registered", testCase.nodeType, testCase.version)
			}
			for _, value := range []any{testCase.blank, nil} {
				parameters := map[string]any{}
				for key, shown := range testCase.shown {
					parameters[key] = shown
				}
				if value != nil {
					parameters[testCase.key] = value
				}
				for _, key := range definition.RequiredFor(parameters, testCase.version) {
					if key == testCase.key {
						t.Errorf("%s is required with %#v", testCase.key, parameters)
					}
				}
			}
		})
	}
}
