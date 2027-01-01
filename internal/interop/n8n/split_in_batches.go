package n8n

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// --- Split In Batches v1 and v2 ------------------------------------------------
//
// n8n's Split In Batches before version 3 has one output, which emits the next
// batch each time the node runs. A body that leads back into the node runs
// once per batch, and when the items run out the node emits nothing and that
// branch of the run ends. The native loop does the same on its `loop` output
// (legacyOutputPort wires the single output there) and then emits what the
// body produced on `done`; with nothing on `done`, as nothing can be in a
// v1/v2 workflow, the two runs are the same.
//
// Most of them leave the loop through an If that tests
// $node["Split In Batches"].context["noItemsLeft"], whose true branch gets what the
// body made of the last batch. The native loop has the same context, so that If is
// imported as it is.
//
// What its author often did next has no counterpart: a Code node that gathers every
// batch with $items('Step', 0, run), one run after another until that throws. Only the
// latest run of a step is kept here, so the first read throws and the code goes on with
// nothing. Such a loop is blocked, with what to rebuild.

// readsARun finds code that names the run of another step: the third argument of
// $items(), or the second of .all(), .first() and .last().
var readsARun = func() *regexp.Regexp {
	const name = "(?:\"[^\"]*\"|'[^']*'|`[^`]*`|[^(),\\]]+)"
	return regexp.MustCompile(`\$items\s*\(\s*` + name + `\s*,[^(),]*,\s*([^)\s]+)|` +
		`\$(?:\(\s*` + name + `\s*\)|node\s*\[\s*` + name + `\s*\])\s*\.\s*(?:all|first|last)\s*\([^(),]*,\s*([^)\s]+)`)
}()

// splitInBatchesRunIssues reports each v1/v2 Split In Batches of a workflow that leaves
// its loop on noItemsLeft and gathers the batches run by run. The latest run is kept,
// which -1 and, most often, $runIndex name.
func splitInBatchesRunIssues(source *Document) []Unsupported {
	var loops []Node
	for _, node := range source.Nodes {
		if node.Type == "n8n-nodes-base.splitInBatches" && node.TypeVersion < 3 {
			loops = append(loops, node)
		}
	}
	if len(loops) == 0 {
		return nil
	}
	var readers []string
	leaves := false
	for _, node := range source.Nodes {
		walkParameterText(node.Parameters, func(text string) {
			leaves = leaves || strings.Contains(text, "noItemsLeft")
			for _, read := range readsARun.FindAllStringSubmatch(text, -1) {
				if run := read[1] + read[2]; run != "-1" && run != "$runIndex" {
					readers = appendOnce(readers, node.Name)
				}
			}
		})
	}
	if !leaves || len(readers) == 0 {
		return nil
	}
	sort.Strings(readers)
	issues := make([]Unsupported, 0, len(loops))
	for _, loop := range loops {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, NodeName: loop.Name, Field: "typeVersion",
			Reason: fmt.Sprintf("the code of %s asks for a step's earlier runs by number, as n8n workflows do to gather what every "+
				"batch gave, and KilasFlow keeps a step's latest run only. This loop's `done` output gives what came back from "+
				"every batch: delete the test of noItemsLeft, lead the last step back to the loop, and connect `done` to what "+
				"follows instead of that code",
				quotedList(readers)),
		})
	}
	return issues
}

// walkParameterText calls visit with every string in a parameter tree.
func walkParameterText(value any, visit func(string)) {
	switch typed := value.(type) {
	case string:
		visit(typed)
	case map[string]any:
		for _, child := range typed {
			walkParameterText(child, visit)
		}
	case []any:
		for _, child := range typed {
			walkParameterText(child, visit)
		}
	}
}

func appendOnce(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

// quotedList names nodes for a reason: "A", "A and B", "A, B and C".
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for index, name := range names {
		quoted[index] = fmt.Sprintf("%q", name)
	}
	if len(quoted) == 1 {
		return quoted[0]
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " and " + quoted[len(quoted)-1]
}
