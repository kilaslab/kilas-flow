package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// differentResultIssues names the places where an imported node runs and gives
// another result than n8n's did, though every setting of it crossed: nothing else
// in the report, and nothing in a run, tells the reader.
//
// Each needs the right data to show (an empty list, a text with a capital letter),
// which an import cannot see. So a line is written only for the settings that
// allow the difference, never for a node on its own, and always in the same words,
// so that a report shows it once with every node it is about.
func differentResultIssues(nodes []workflow.Node, connections []workflow.Connection, sourceByID map[string]Node) []Unsupported {
	byID := make(map[string]workflow.Node, len(nodes))
	for _, candidate := range nodes {
		byID[candidate.ID] = candidate
	}
	next := map[string][]workflow.Node{}
	for _, connection := range connections {
		if target := byID[connection.Target.NodeID]; connection.Kind == workflow.ConnectionMain && !target.Disabled {
			next[connection.Source.NodeID] = append(next[connection.Source.NodeID], target)
		}
	}
	issues := make([]Unsupported, 0)
	for _, candidate := range nodes {
		source, found := sourceByID[candidate.ID]
		if !found || candidate.Disabled {
			continue
		}
		var field, reason string
		switch candidate.Type {
		case "kilasflow.httpRequest":
			field, reason = emptyListDifference(source, candidate, next[candidate.ID])
		case SortNodeType:
			field, reason = sortCaseDifference(candidate)
		case HTMLNodeType:
			field, reason = htmlMatchesDifference(source)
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

// emptyListDifference is about a request that reads something: an answer of [] is
// one empty item here and no item in n8n, which ends the branch. A step that
// looks at the item before anything happens is where a reader handles that, so a
// request that only leads to such steps is left out.
func emptyListDifference(source Node, request workflow.Node, next []workflow.Node) (field, reason string) {
	if source.TypeVersion < 3 || request.Settings["alwaysOutputData"] == true || request.Parameters["fullResponse"] == true {
		return "", ""
	}
	if method := textOf(request.Parameters["method"]); method != "" && !strings.EqualFold(method, "GET") {
		return "", ""
	}
	if format := textOf(request.Parameters["responseFormat"]); format == "text" || format == "file" {
		return "", ""
	}
	for _, step := range next {
		switch step.Type {
		case "kilasflow.if", FilterNodeType, SwitchNodeType, JSCodeNodeType, SplitOutNodeType:
			continue
		}
		return "", "when the answer is an empty list, the next step runs once here, with an empty item; in n8n it does not run. " +
			"If the service can answer with an empty list, put a Filter after this node that asks for a field every item has"
	}
	return "", ""
}

func sortCaseDifference(sorted workflow.Node) (field, reason string) {
	if textOf(sorted.Parameters["sortFieldsUI"]) == "" || textOf(sorted.Parameters["type"]) != "simple" {
		return "", ""
	}
	return "sortFieldsUi", "texts are sorted with capital letters first here (Zoe, adam), and n8n ignores case (adam, Zoe). " +
		"Numbers and dates sort alike. For n8n's order, sort by a field that holds the text in lower case"
}

// htmlMatchesDifference is about n8n's 1.2, which reads one element where its
// earlier versions, and this server, read the text of all that match.
func htmlMatchesDifference(source Node) (field, reason string) {
	if source.TypeVersion < 1.2 || stringParameter(source.Parameters, "operation") != "extractHtmlContent" {
		return "", ""
	}
	wrapper, _ := source.Parameters["extractionValues"].(map[string]any)
	rows, _ := wrapper["values"].([]any)
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		selector := textOf(row["cssSelector"])
		if returned := textOf(row["returnValue"]); returned != "" && returned != "text" || row["returnArray"] == true || selectsOneElement(selector) {
			continue
		}
		return "extractionValues", "where a selector matches several elements, the text of all of them is joined here, and n8n takes the first. " +
			"For the first alone, make the selector match one element, or turn on Return Array and use [0]"
	}
	return "", ""
}

// selectsOneElement reports a selector that names something a page has once.
func selectsOneElement(selector string) bool {
	parts := strings.Fields(selector)
	if len(parts) == 0 {
		return true
	}
	last := strings.ToLower(parts[len(parts)-1])
	return strings.Contains(last, "#") || strings.Contains(last, ":first") || last == "title" || last == "body" || last == "html" || last == "head"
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
