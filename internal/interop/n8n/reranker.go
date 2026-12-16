package n8n

import (
	"fmt"
	"math"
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
