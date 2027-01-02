package nodes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/pysource"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Python Code node. It is an experiment: off until the operator switches it on,
// and only in the server's own workspace (internal/node/home.go).
const (
	PyCodeNodeType    = "kilasflow.pyCode"
	PyCodeExecutorID  = "core.pyCode"
	PyCodeDisplayName = "Code (Python)"
)

// PythonDisabled is what a Python Code node says on a server whose operator did not
// switch Python on.
var PythonDisabled = jsrun.Refusal("is written in Python",
	"Python is an experiment that is off by default. Whoever runs this server can switch it on with code.python_enabled.")

// defaultPyCode is what a new Code (Python) node starts with.
const defaultPyCode = "# The items this node receives are in _items. Change them, or build new\n" +
	"# ones, and return the list to pass on.\n" +
	"for item in _items:\n" +
	"    item[\"json\"][\"checked\"] = True\n" +
	"return _items\n"

// pyCodeNode runs Python the way n8n's Code node does: the same modes, names and return
// shapes, and its parameters under n8n's own names.
func pyCodeNode() node.Definition {
	return node.Definition{
		Type:        PyCodeNodeType,
		Version:     workflow.V(1),
		DisplayName: PyCodeDisplayName,
		Description: "Runs Python you write on the incoming items, with Python's standard library and no packages from pip. An experiment: what it can do may still change.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:worm"},
		IconColor:   "#3b82f6",
		HomeOnly:    true,
		Trial:       true,
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: CodeModeAllItems,
				Options: []node.PropertyOption{
					{Label: "Run once for all items", Value: CodeModeAllItems},
					{Label: "Run once for each item", Value: CodeModeEachItem},
				},
				Description: "Once for all items runs the code one time with every item. Once for each item runs it again for each one.",
			},
			{
				Key: "pythonCode", Label: "Python", Kind: node.PropertyString, Required: true,
				Default:     defaultPyCode,
				TypeOptions: &node.TypeOptions{Rows: 16, Editor: node.EditorCode, EditorLanguage: node.EditorLanguagePython},
				Description: "The body of a function: what it returns becomes the node's items, and `return None` gives none. The items are in `_items`, or in `_item` when it runs once for each item; a field is `_item[\"json\"][\"name\"]`. Python's standard library is there, without packages from pip, network, files or threads. What it prints is in the node's console.",
			},
			{
				Key: "scriptTimeoutSeconds", Label: "Time limit (seconds)", Kind: node.PropertyNumber, Default: 10,
				Description: "Bounds the code's own running time. It can lower the server's limit, never raise it.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     PyCodeExecutorID,
		Validate:       validatePyCodeConfiguration,
		// As for the Code (JavaScript) node, and for its reasons.
		WholeBatch:     true,
		ErrorAsMessage: true,
	}
}

// PythonRefusal is the one sentence for Python code that asks for something this
// server's Python does not have: an import and the node's own check both say it.
func PythonRefusal(problem pysource.Problem) string {
	return fmt.Sprintf("this node's code %s (line %d). Python here has its standard library and no packages from pip.", problem.What, problem.Line)
}

// validatePyCodeConfiguration checks the code without running it. Whether it parses is
// for the interpreter to say, which only a worker has.
func validatePyCodeConfiguration(n workflow.Node) error {
	source := textParameter(n.Parameters, "pythonCode")
	if strings.TrimSpace(source) == "" {
		return errors.New("the code is empty")
	}
	if err := checkCodeMode(textParameter(n.Parameters, "mode")); err != nil {
		return err
	}
	if err := checkTimeoutSeconds(n.Parameters, "scriptTimeoutSeconds"); err != nil {
		return err
	}
	for _, problem := range pysource.Problems(source) {
		if problem.Certain {
			return errors.New(PythonRefusal(problem))
		}
	}
	return nil
}

func checkCodeMode(mode string) error {
	if mode != "" && mode != CodeModeAllItems && mode != CodeModeEachItem {
		return fmt.Errorf("mode %q is neither %s nor %s", mode, CodeModeAllItems, CodeModeEachItem)
	}
	return nil
}

// pythonIssues names each Python node of a document that an embed session brings: the
// experiment is the server owner's, and a visitor of theirs is not.
func pythonIssues(document workflow.Document) []string {
	var issues []string
	for _, n := range document.Nodes {
		if n.Type == PyCodeNodeType {
			issues = append(issues, fmt.Sprintf("node %s runs Python, which an embed session cannot use", embedNodeLabel(n)))
		}
	}
	return issues
}

// PyCodeExecutor runs Code (Python) nodes on the server's pool of Python workers.
type PyCodeExecutor struct {
	runner jsrun.Engine
	// catalog says whether the run's tenant may use the node. The compiler refuses the
	// node of any other first; a run that got past it is refused here.
	catalog workflow.Catalog
	// off is why there is no runner.
	off string
}

// Execute runs the node's code over its input.
func (executor *PyCodeExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	catalog, narrowed := workflow.CatalogFor(executor.catalog, request.Execution.TenantID).(workflow.RestrictedCatalog)
	if !narrowed || catalog.Restricted(PyCodeNodeType) {
		return nil, fmt.Errorf("node %q: Python is not available to this workspace", ir.Name)
	}
	if executor.runner == nil {
		off := executor.off
		if off == "" {
			off = PythonDisabled
		}
		return nil, fmt.Errorf("node %q: %s", ir.Name, off)
	}
	source := textParameter(ir.Parameters, "pythonCode")
	if strings.TrimSpace(source) == "" {
		return nil, fmt.Errorf("node %q: the code is empty", ir.Name)
	}
	mode := textParameter(ir.Parameters, "mode")
	if err := checkCodeMode(mode); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	result, err := executor.runner.Run(ctx, jsrun.Task{
		Source: source,
		Mode:   jsrun.Mode(mode),
		Items:  input["main"],
		// The pool keeps whichever is lower, this or the server's own.
		Limits:              jsrun.Limits{Timeout: time.Duration(timeoutParameter(ir.Parameters, "scriptTimeoutSeconds") * float64(time.Second))},
		ContinueOnItemError: request.TolerateItemFailures && mode == CodeModeEachItem,
		Tenant:              request.Execution.TenantID,
	})
	emitConsole(request, ir, result)
	return codeOutput(ir, jsrun.Mode(mode), result, err)
}
