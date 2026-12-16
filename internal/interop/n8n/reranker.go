package n8n

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's Cohere reranker (FEAT-gt1dor) lands on the native node of the same
// name, whose parameters are n8n's: the model under modelName and topN. A
// store's useReranker and the ai_reranker wire between them carry as they
// are, so the store reranks with it here as it did in n8n.

// rerankerCohereKeys are the parameters the native node reads.
var rerankerCohereKeys = map[string]bool{"modelName": true, "topN": true}

// rerankerCohereToKilas carries the model and topN. A model left out is
// n8n's default, written explicitly so the export names what ran; a topN
// that is not a whole number from 1 to the store's bound is reported and
// left at the default rather than rounded or clamped.
func rerankerCohereToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	var issues []Unsupported
	if model := node.Parameters["modelName"]; model != nil && strings.TrimSpace(locatorName(model)) != "" {
		parameters["modelName"] = fromN8NValue(locatorName(model))
	} else {
		parameters["modelName"] = nodes.DefaultCohereRerankModel
	}
	if raw, present := node.Parameters["topN"]; present && raw != nil {
		switch value, isNumber := numberParameter(node.Parameters, "topN"); {
		case !isNumber:
			if text, isText := raw.(string); isText && strings.HasPrefix(text, "=") {
				parameters["topN"] = fromN8NValue(text)
				break
			}
			fallthrough
		case value != math.Trunc(value) || value < 1 || value > nodes.MaxVectorTopK:
			parameters["topN"] = float64(nodes.DefaultRerankerTopN)
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "topN",
				Reason: fmt.Sprintf("top N %v is not a whole number from 1 to %d, which this reranker needs; it keeps %d matches until you set one",
					raw, nodes.MaxVectorTopK, nodes.DefaultRerankerTopN),
			})
		default:
			parameters["topN"] = value
		}
	}
	for _, name := range sortedKeys(node.Parameters) {
		if rerankerCohereKeys[name] || isEmptyCollection(node.Parameters[name]) {
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: name,
			Reason: fmt.Sprintf("the %q setting has no counterpart on this server's Reranker Cohere node and was not carried", name),
		})
	}
	return parameters, issues
}

// rerankerCohereToN8N writes the same parameters back under n8n's names.
func rerankerCohereToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{"modelName": nodes.DefaultCohereRerankModel}
	if model, present := node.Parameters["modelName"]; present && model != nil && model != "" {
		parameters["modelName"] = toN8NValue(model)
	}
	if topN, present := node.Parameters["topN"]; present && topN != nil {
		parameters["topN"] = toN8NValue(topN)
	}
	return parameters, nil
}

// rerankerWireIssues settles the ai_reranker wires before anything reads the
// connections.
//
// n8n gives a store a Reranker input only while its useReranker is on, in a
// mode that searches. A wire left on a store with it off (or in Insert or
// Update mode) is one n8n ignores: the store never reranks. Carried, it would
// land on a port the store does not declare here, be held back, and leave the
// reranker stranded but still "reached" by the n8n workflow, which blocks the
// import as disconnected. So the wire is dropped from the source, as n8n
// treats it, and a lossy issue names it; with nothing else feeding it, the
// reranker is then switched off like any other node n8n never ran.
//
// A useReranker set by an expression is reported on its own: n8n decides it
// per run, but here it decides the store's ports, so it must be on or off.
// The wire is kept, since n8n may well have used it.
func rerankerWireIssues(source *Document) []Unsupported {
	parametersByName := make(map[string]map[string]any, len(source.Nodes))
	for _, node := range source.Nodes {
		parametersByName[node.Name] = node.Parameters
	}
	var issues []Unsupported
	for _, node := range source.Nodes {
		if text, isText := node.Parameters["useReranker"].(string); isText && strings.HasPrefix(strings.TrimSpace(text), "=") {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, NodeName: node.Name, Field: "useReranker",
				Reason: fmt.Sprintf("Rerank Results (useReranker) is the expression %q, which n8n evaluated each run; here it decides "+
					"whether the store has a Reranker input, so it must be on or off. Set it on or off before running", text),
			})
		}
	}
	sourceNames := make([]string, 0, len(source.Connections))
	for name := range source.Connections {
		sourceNames = append(sourceNames, name)
	}
	sort.Strings(sourceNames)
	for _, sourceName := range sourceNames {
		kinds := source.Connections[sourceName]
		outputs, wired := kinds[string(workflow.ConnectionReranker)]
		if !wired {
			continue
		}
		kept := make([][]Target, len(outputs))
		dropped := false
		for index, targets := range outputs {
			for _, target := range targets {
				parameters, known := parametersByName[target.Node]
				if !known || rerankerWireUsed(parameters) {
					kept[index] = append(kept[index], target)
					continue
				}
				dropped = true
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, NodeName: sourceName, Field: "connections",
					Reason: fmt.Sprintf("the reranker connection from %q to %q was dropped: Rerank Results (useReranker) is off on %q, "+
						"or it does not search, so n8n never reranked with it. Turn on Rerank Results on %q and connect the reranker again to use it",
						sourceName, target.Node, target.Node, target.Node),
				})
			}
		}
		if !dropped {
			continue
		}
		empty := true
		for _, targets := range kept {
			empty = empty && len(targets) == 0
		}
		if empty {
			delete(kinds, string(workflow.ConnectionReranker))
		} else {
			kinds[string(workflow.ConnectionReranker)] = kept
		}
		if len(kinds) == 0 {
			delete(source.Connections, sourceName)
		}
	}
	return issues
}

// rerankerWireUsed says whether n8n gives a store with these parameters a
// Reranker input: useReranker on, or an expression it decides at run time,
// in a mode other than Insert or Update.
func rerankerWireUsed(parameters map[string]any) bool {
	switch mode, _ := parameters["mode"].(string); mode {
	case "insert", "update":
		return false
	}
	switch value := parameters["useReranker"].(type) {
	case bool:
		return value
	case string:
		return strings.HasPrefix(strings.TrimSpace(value), "=")
	}
	return false
}
