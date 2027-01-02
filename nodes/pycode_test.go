package nodes_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pythonStand stands for the pool of Python workers, which internal/jsworker tests.
type pythonStand struct {
	tasks  []jsrun.Task
	result jsrun.Result
	err    error
}

func (stand *pythonStand) Run(_ context.Context, task jsrun.Task) (jsrun.Result, error) {
	stand.tasks = append(stand.tasks, task)
	return stand.result, stand.err
}

func ownCatalog(t *testing.T) *node.Registry {
	t.Helper()
	registry := node.NewRegistry()
	if err := errors.Join(nodes.RegisterAll(registry), registry.SetHome("default")); err != nil {
		t.Fatal(err)
	}
	return registry
}

func pythonNode(parameters map[string]any) workflow.IRNode {
	return jsNode(nodes.PyCodeNodeType, parameters)
}

func asTenant(tenant string) engine.Request {
	return engine.Request{Execution: engine.ExecutionContext{TenantID: tenant}}
}

func TestThePythonNodeHandsItsCodeToTheWorkers(t *testing.T) {
	stand := &pythonStand{result: jsrun.Result{Items: []workflow.Item{{JSON: map[string]any{"sum": 6.0}}}}}
	executor := jsExecutor(t, nodes.PyCodeExecutorID, nodes.WithPython(stand), nodes.WithNodeCatalog(ownCatalog(t)))
	output, err := executor.Execute(t.Context(), pythonNode(map[string]any{
		"mode": nodes.CodeModeAllItems, "pythonCode": "return []", "scriptTimeoutSeconds": 2.5,
	}), threeItems(), asTenant("default"))
	if err != nil || len(output) != 1 || len(output[0]) != 1 || output[0][0].JSON["sum"] != 6.0 {
		t.Fatalf("Execute() = %#v, %v", output, err)
	}
	task := stand.tasks[0]
	if task.Source != "return []" || task.Mode != jsrun.ModeAllItems || len(task.Items) != 3 || task.Limits.Timeout != 2500*time.Millisecond || task.Tenant != "default" {
		t.Errorf("the workers got %+v", task)
	}
	// It may ask the server for nothing, so it is told of nothing either.
	if task.Roots.Helpers != nil || task.Roots.Env != nil {
		t.Errorf("the workers were handed more than the items: %+v", task.Roots)
	}
}

func TestPythonRunsForNoOtherWorkspace(t *testing.T) {
	registry := ownCatalog(t)
	for name, test := range map[string]struct {
		tenant  string
		options []nodes.ExecutorOption
	}{
		"another tenant": {"acme", []nodes.ExecutorOption{nodes.WithNodeCatalog(registry)}},
		"no tenant":      {"", []nodes.ExecutorOption{nodes.WithNodeCatalog(registry)}},
		"no catalogue":   {"default", nil},
	} {
		stand := &pythonStand{}
		executor := jsExecutor(t, nodes.PyCodeExecutorID, append(test.options, nodes.WithPython(stand))...)
		_, err := executor.Execute(t.Context(), pythonNode(map[string]any{"pythonCode": "return []"}), threeItems(), asTenant(test.tenant))
		if err == nil || !strings.Contains(err.Error(), "not available to this workspace") || len(stand.tasks) != 0 {
			t.Errorf("%s: error %v after %d runs", name, err, len(stand.tasks))
		}
	}
}

func TestPythonSaysWhyItDoesNotRun(t *testing.T) {
	registry := nodes.WithNodeCatalog(ownCatalog(t))
	for name, test := range map[string]struct {
		options []nodes.ExecutorOption
		want    string
	}{
		"never set up": {[]nodes.ExecutorOption{registry}, "code.python_enabled"},
		"off":          {[]nodes.ExecutorOption{registry, nodes.WithoutPython(nodes.PythonDisabled)}, "code.python_enabled"},
		"cannot":       {[]nodes.ExecutorOption{registry, nodes.WithoutPython("no landlock here")}, "no landlock here"},
	} {
		_, err := jsExecutor(t, nodes.PyCodeExecutorID, test.options...).Execute(t.Context(), pythonNode(map[string]any{"pythonCode": "return []"}), threeItems(), asTenant("default"))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error %v, want %q in it", name, err, test.want)
		}
	}
}

// Code that ran once over the whole batch and failed is one failure, as the JavaScript
// node's is.
func TestAPythonFailureOfTheWholeBatchIsOneFailure(t *testing.T) {
	stand := &pythonStand{err: &jsrun.ScriptError{Name: "ValueError", Message: "no", Line: 2, ItemIndex: -1}}
	executor := jsExecutor(t, nodes.PyCodeExecutorID, nodes.WithPython(stand), nodes.WithNodeCatalog(ownCatalog(t)))
	_, err := executor.Execute(t.Context(), pythonNode(map[string]any{"pythonCode": "raise ValueError('no')"}), threeItems(), asTenant("default"))
	var batch *engine.BatchFailure
	if !errors.As(err, &batch) || !strings.Contains(err.Error(), "ValueError") {
		t.Errorf("Execute() error = %#v", err)
	}
}

func TestThePythonNodeChecksItsSettings(t *testing.T) {
	definition, found := ownCatalog(t).Resolve(nodes.PyCodeNodeType, workflow.V(1))
	if !found || !definition.HomeOnly || !definition.Trial {
		t.Fatalf("definition = %+v, %v", definition, found)
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"fine":               {map[string]any{"pythonCode": "import json\nreturn _items"}, ""},
		"empty":              {map[string]any{"pythonCode": " \n"}, "empty"},
		"mode":               {map[string]any{"pythonCode": "return []", "mode": "sometimes"}, "sometimes"},
		"time":               {map[string]any{"pythonCode": "return []", "scriptTimeoutSeconds": -1.0}, "scriptTimeoutSeconds"},
		"a package":          {map[string]any{"pythonCode": "import json\nimport pandas as pd\nreturn []"}, "imports pandas, a package from outside Python's standard library (line 2)"},
		"a part left out":    {map[string]any{"pythonCode": "import ssl\nreturn []"}, "imports ssl"},
		"with an answer":     {map[string]any{"pythonCode": "try:\n    import numpy\nexcept ImportError:\n    numpy = None\nreturn []"}, ""},
		"perhaps a mistake":  {map[string]any{"pythonCode": "return [{'at': _now}]"}, ""},
		"the starting point": {map[string]any{}, "empty"},
	} {
		err := definition.Validate(workflow.Node{Parameters: test.parameters})
		if got := errorText(err); (test.want == "") != (got == "") || !strings.Contains(got, test.want) {
			t.Errorf("%s: %q, want %q in it", name, got, test.want)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestNoEmbedSessionHasPython(t *testing.T) {
	document := workflow.Document{Nodes: []workflow.Node{{ID: "py", Name: "Sum", Type: nodes.PyCodeNodeType, TypeVersion: workflow.V(1)}}}
	// Not even one that was given the type, as an owner's published workflow does.
	issues := nodes.EmbedScopeIssues(document, embed.Confinement{NodeTypes: []string{nodes.PyCodeNodeType}})
	if len(issues) != 1 || !strings.Contains(issues[0], "Python") {
		t.Errorf("issues = %q", issues)
	}
}
