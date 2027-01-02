package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/pysource"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// PyCodeNodeType is what n8n's Code node in Python becomes where Python runs.
const PyCodeNodeType = "kilasflow.pyCode"

// trialCatalog is a catalogue that knows of nodes that are being tried out
// (node.TenantView.Trial).
type trialCatalog interface {
	Trial(nodeType string) (offered, running bool)
}

// pythonMapping is the mapping of a Code node in Python: onto a Code (Python) node
// where this workspace's server runs it, and else onto the placeholder that keeps its
// source. entry stands for any other node.
func pythonMapping(entry mapping, node Node, catalog workflow.Catalog) mapping {
	if entry.n8nType != "n8n-nodes-base.code" || codeLanguageName(stringParameter(node.Parameters, "language")) != "Python" {
		return entry
	}
	trials, knows := catalog.(trialCatalog)
	if !knows {
		return entry
	}
	switch offered, running := trials.Trial(PyCodeNodeType); {
	case running:
		python, _ := byKilasType(PyCodeNodeType)
		python.toKilas = pythonCodeToKilas
		return python
	case offered:
		entry.toKilas = switchedOffPythonToKilas
	}
	return entry
}

// switchedOffPythonToKilas keeps the node as codeToKilas does, and tells the one who can
// do something about it that this server could run it.
func switchedOffPythonToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := codeToKilas(node)
	suggestion := fmt.Sprint(parameters["replacement"]) +
		" Or switch on Python, an experiment, with code.python_enabled in this server's settings, and import the workflow again."
	parameters["replacement"] = suggestion
	field := "pythonCode"
	if stringParameter(node.Parameters, field) == "" {
		field = "jsCode"
	}
	return parameters, []Unsupported{unsupportedScript(field, "is written in Python", suggestion)}
}

// pythonCodeToKilas copies a Python Code node under n8n's own names, its source byte for
// byte, and says what the code asks for that Python here does not have.
func pythonCodeToKilas(node Node) (map[string]any, []Unsupported) {
	source, _ := node.Parameters["pythonCode"].(string)
	if source == "" {
		// Where a node holds its source under the other name.
		source, _ = node.Parameters["jsCode"].(string)
	}
	parameters := map[string]any{
		"language":   node.Parameters["language"],
		"mode":       defaultString(stringParameter(node.Parameters, "mode"), nodes.CodeModeAllItems),
		"pythonCode": source,
	}
	if strings.TrimSpace(source) == "" {
		return parameters, []Unsupported{{Severity: SeverityBlocking, Field: "pythonCode", Reason: "this node has no code"}}
	}
	var issues []Unsupported
	for _, problem := range pysource.Problems(source) {
		if problem.Certain {
			issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "pythonCode", Reason: nodes.PythonRefusal(problem)})
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "pythonCode",
			Reason: fmt.Sprintf("this node's code %s (line %d). Code here gets its items, in _items or _item, and nothing else of n8n's", problem.What, problem.Line),
		})
	}
	return parameters, issues
}
