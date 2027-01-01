package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// differentResultIssues names the places where an imported node runs and gives
// another result than n8n's did, though every setting of it crossed: nothing else
// in the report, and nothing in a run, tells the reader.
//
// Each needs the right data to show (a text with a capital letter, an empty list),
// which an import cannot see. So a line is written only for the settings that
// allow the difference, never for a node on its own, and always in the same words,
// so that a report shows it once with every node it is about.
func differentResultIssues(nodes []workflow.Node, sourceByID map[string]Node) []Unsupported {
	issues := make([]Unsupported, 0)
	for _, candidate := range nodes {
		source, found := sourceByID[candidate.ID]
		if !found || candidate.Disabled {
			continue
		}
		var field, reason string
		switch candidate.Type {
		case "kilasflow.if", FilterNodeType:
			field, reason = emptyTextDifference(source)
		case CompareDatasetsNodeType:
			// n8n up to 2.0 handed on the item of input B where the two differ. Later
			// ones, and this server, report both versions.
			if _, named := source.Parameters["resolve"]; !named && source.TypeVersion < 2.1 {
				field = "resolve"
				reason = "where two items differ, this version of the node hands on the one from input B in n8n, and here a list of what differs: " +
					"set When there are differences to Use Input B version"
			}
		}
		if reason != "" {
			issues = append(issues, Unsupported{Severity: SeverityLossy, NodeName: candidate.Name, NodeID: candidate.ID, Field: field, Reason: reason})
		}
	}
	return issues
}

// emptyTextDifference is about version 1's text conditions, which took a list
// with nothing in it for empty.
func emptyTextDifference(source Node) (field, reason string) {
	if source.TypeVersion >= 2 {
		return "", ""
	}
	conditions, _ := source.Parameters["conditions"].(map[string]any)
	rows, _ := conditions["string"].([]any)
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		operation := textOf(row["operation"])
		if operation != "isEmpty" && operation != "isNotEmpty" || !strings.HasPrefix(textOf(row["value1"]), "=") {
			continue
		}
		return "conditions.string", "a list with nothing in it is not an empty text here, and in n8n it is. " +
			"If the value can be a list, compare it as an Array instead"
	}
	return "", ""
}
