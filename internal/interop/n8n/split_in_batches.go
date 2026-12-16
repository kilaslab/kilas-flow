package n8n

import (
	"fmt"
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
// What a v1/v2 workflow cannot be carried with is a read of the node's own
// context: n8n's way to leave the loop is an If that tests
// $node["Split In Batches"].context["noItemsLeft"], whose true branch then
// receives the last batch's body output only, and currentRunIndex and
// maxRunIndex count the batches. The native loop keeps no such context, and
// its `done` output carries every batch's body output, not the last one, so
// no rewiring reproduces that branch. A loop whose context is read is
// therefore blocked with what to rebuild; one whose context nobody reads
// imports with nothing to fix.

// splitInBatchesContextKeys are the context entries n8n's v1/v2 node sets.
var splitInBatchesContextKeys = []string{"noItemsLeft", "currentRunIndex", "maxRunIndex"}

// splitInBatchesContextIssues reports each v1/v2 Split In Batches whose
// context another node's parameters read. A parameter names a node by its
// name; one that reads a context key and names no Split In Batches at all is
// taken to read every v1/v2 one, since an expression can name its node in
// ways this scan does not follow.
func splitInBatchesContextIssues(source *Document) []Unsupported {
	var loops []Node
	var everyLoop []string // every Split In Batches, v3 included, by name
	for _, node := range source.Nodes {
		if node.Type != "n8n-nodes-base.splitInBatches" {
			continue
		}
		everyLoop = append(everyLoop, node.Name)
		if node.TypeVersion < 3 {
			loops = append(loops, node)
		}
	}
	if len(loops) == 0 {
		return nil
	}
	readers := make(map[string][]string, len(loops))
	for _, node := range source.Nodes {
		walkParameterText(node.Parameters, func(text string) {
			readsKey := false
			for _, key := range splitInBatchesContextKeys {
				readsKey = readsKey || strings.Contains(text, key)
			}
			namesAny := false
			for _, name := range everyLoop {
				namesAny = namesAny || strings.Contains(text, name)
			}
			for _, loop := range loops {
				names := strings.Contains(text, loop.Name)
				if names && strings.Contains(text, "context") || readsKey && (names || !namesAny) {
					readers[loop.Name] = appendOnce(readers[loop.Name], node.Name)
				}
			}
		})
	}
	issues := make([]Unsupported, 0, len(readers))
	for _, loop := range loops {
		names := readers[loop.Name]
		if len(names) == 0 {
			continue
		}
		sort.Strings(names)
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, NodeName: loop.Name, Field: "typeVersion",
			Reason: fmt.Sprintf("this is an n8n Split In Batches v%g, and %s read its context (noItemsLeft, currentRunIndex or "+
				"maxRunIndex), which KilasFlow's loop does not keep. Its single batch output was wired to `loop`, and the loop "+
				"ends by itself: connect this node's `done` output to what the noItemsLeft test's true branch reached and "+
				"delete the test. Note that `done` carries every batch's body output, where n8n's true branch received the "+
				"last batch's only; check the nodes after it before activating",
				loop.TypeVersion, quotedList(names)),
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
