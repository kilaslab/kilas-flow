package n8n

import (
	"fmt"
	"strconv"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// modelSelectorToKilas imports the rules. The parameter names are the same on
// both sides; the conditions and the way a value is written differ.
func modelSelectorToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{"numberInputs": float64(2)}
	if count, ok := numberParameter(node.Parameters, "numberInputs"); ok {
		converted["numberInputs"] = count
	}
	declared, _ := node.Parameters["rules"].(map[string]any)
	rows, _ := declared["rule"].([]any)
	issues := make([]Unsupported, 0)
	rules := make([]any, 0, len(rows))
	for index, row := range rows {
		rule, ok := row.(map[string]any)
		if !ok {
			continue
		}
		built := map[string]any{"modelIndex": "1"}
		switch chosen := fromN8NValue(rule["modelIndex"]).(type) {
		case nil:
		case float64:
			built["modelIndex"] = strconv.FormatFloat(chosen, 'f', -1, 64)
		case int:
			built["modelIndex"] = strconv.Itoa(chosen)
		default:
			built["modelIndex"] = chosen
		}
		if filter := rule["conditions"]; !emptyFilter(filter) {
			conditions, ruleIssues := filterToKilas(filter)
			for _, issue := range ruleIssues {
				issue.Field = fmt.Sprintf("rules[%d].%s", index, issue.Field)
				issues = append(issues, issue)
			}
			if conditions == nil {
				// Kept, it would match every item.
				continue
			}
			built["conditions"] = conditions
		}
		rules = append(rules, built)
	}
	if len(rules) == 0 {
		issues = append(issues, Unsupported{
			Field:  "rules",
			Reason: "this Model Selector has no readable rules; add one before running the workflow",
		})
	}
	converted["rules"] = map[string]any{"rule": rules}
	return converted, issues
}

// emptyFilter reports a rule that lists no conditions, which matches every
// item in n8n as it does here.
func emptyFilter(value any) bool {
	filter, ok := value.(map[string]any)
	if !ok {
		return value == nil
	}
	for _, group := range []string{"conditions", "string", "number", "boolean", "dateTime"} {
		if rows, listed := filter[group].([]any); listed && len(rows) > 0 {
			return false
		}
	}
	return true
}

func modelSelectorToN8N(node workflow.Node) (map[string]any, []Lossy) {
	declared, _ := node.Parameters["rules"].(map[string]any)
	rows, _ := declared["rule"].([]any)
	rules := make([]any, 0, len(rows))
	for _, row := range rows {
		rule, ok := row.(map[string]any)
		if !ok {
			continue
		}
		filter := filterToN8N(rule["conditions"], node.Settings)
		filter["options"] = mergeOptions(filter["options"], map[string]any{"caseSensitive": true, "version": 2})
		if filter["combinator"] == nil {
			filter["combinator"] = "and"
		}
		written := map[string]any{"modelIndex": float64(1), "conditions": filter}
		if chosen := rule["modelIndex"]; chosen != nil {
			written["modelIndex"] = toN8NValue(chosen)
			if text, isText := chosen.(string); isText {
				if index, err := strconv.Atoi(text); err == nil {
					written["modelIndex"] = float64(index)
				}
			}
		}
		rules = append(rules, written)
	}
	count := node.Parameters["numberInputs"]
	if count == nil {
		count = float64(2)
	}
	return map[string]any{"numberInputs": count, "rules": map[string]any{"rule": rules}}, nil
}
