package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// strandedCatalog is a trigger, a one-input step, a two-input join, an agent
// that needs a model and takes tools, a model, a tool and a note: enough to
// state each graph rule a stranded node used to trip.
func strandedCatalog() catalog {
	main := func(name string) workflow.Port { return workflow.Port{Name: name, Kind: workflow.ConnectionMain} }
	return catalog{
		"t.start": {Type: "t.start", Version: workflow.V(1), Outputs: []workflow.Port{main("main")}},
		"t.step":  {Type: "t.step", Version: workflow.V(1), Inputs: []workflow.Port{main("main")}, Outputs: []workflow.Port{main("main")}},
		"t.join":  {Type: "t.join", Version: workflow.V(1), Inputs: []workflow.Port{main("input1"), main("input2")}, Outputs: []workflow.Port{main("main")}},
		"t.agent": {Type: "t.agent", Version: workflow.V(1),
			Inputs: []workflow.Port{
				main("main"),
				{Name: "model", Kind: workflow.ConnectionLanguageModel, Required: true, MaxConnections: 1},
				{Name: "tools", Kind: workflow.ConnectionTool},
			},
			Outputs: []workflow.Port{main("main")}},
		"t.model": {Type: "t.model", Version: workflow.V(1), Outputs: []workflow.Port{{Name: "model", Kind: workflow.ConnectionLanguageModel}}},
		"t.tool":  {Type: "t.tool", Version: workflow.V(1), Outputs: []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}}},
		"t.note":  {Type: "t.note", Version: workflow.V(1)},
	}
}

func strandedNode(id, nodeType string, disabled bool) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: nodeType, TypeVersion: workflow.V(1), Disabled: disabled}
}

func strandedEdge(id string, kind workflow.ConnectionKind, source, sourcePort, target, targetPort string) workflow.Connection {
	return workflow.Connection{ID: id, Kind: kind,
		Source: workflow.Endpoint{NodeID: source, Port: sourcePort}, Target: workflow.Endpoint{NodeID: target, Port: targetPort}}
}

func strandedDocument(nodes []workflow.Node, connections ...workflow.Connection) workflow.Document {
	live := []workflow.Node{strandedNode("start", "t.start", false), strandedNode("live", "t.step", false)}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_stranded", Name: "Stranded", Settings: map[string]any{},
		Nodes:       append(live, nodes...),
		Connections: append([]workflow.Connection{strandedEdge("live-edge", workflow.ConnectionMain, "start", "main", "live", "main")}, connections...),
	}
}

// compileMessages compiles and returns the refusal messages, or nil.
func compileMessages(t *testing.T, document workflow.Document) []string {
	t.Helper()
	_, err := workflow.Compile(document, strandedCatalog())
	if err == nil {
		return nil
	}
	var refused *workflow.ValidationErrors
	if !errors.As(err, &refused) {
		t.Fatalf("Compile() error = %v, want validation errors", err)
	}
	messages := make([]string, 0, len(refused.Issues))
	for _, issue := range refused.Issues {
		messages = append(messages, issue.Message)
	}
	return messages
}

func anyContains(messages []string, fragment string) bool {
	return slices.ContainsFunc(messages, func(message string) bool { return strings.Contains(message, fragment) })
}

// A switched-off chain beside the flow, with no trigger of its own, is what
// n8n saves and simply never runs; it compiles, and an annotation beside it
// changes nothing. The same chain switched on is still refused, so a native
// workflow with a forgotten wire is told about it as before.
func TestCompileAcceptsAStrandedDisabledChainAndRefusesAnEnabledOne(t *testing.T) {
	disabled := strandedDocument([]workflow.Node{
		strandedNode("orphan1", "t.step", true), strandedNode("orphan2", "t.step", true), strandedNode("note", "t.note", false),
	}, strandedEdge("o", workflow.ConnectionMain, "orphan1", "main", "orphan2", "main"))
	if messages := compileMessages(t, disabled); messages != nil {
		t.Fatalf("a stranded disabled chain was refused: %v", messages)
	}

	enabled := strandedDocument([]workflow.Node{
		strandedNode("orphan1", "t.step", true), strandedNode("orphan2", "t.step", false),
	}, strandedEdge("o", workflow.ConnectionMain, "orphan1", "main", "orphan2", "main"))
	messages := compileMessages(t, enabled)
	if !anyContains(messages, `"orphan2" is disconnected from the trigger`) {
		t.Errorf("an enabled node fed only by a stranded one compiled, or was refused for the wrong reason: %v", messages)
	}
	if anyContains(messages, `"orphan1"`) {
		t.Errorf("the disabled stranded node was still reported: %v", messages)
	}

	head := strandedDocument([]workflow.Node{strandedNode("orphan1", "t.step", false)})
	messages = compileMessages(t, head)
	if !anyContains(messages, `"orphan1" requires an incoming "main" connection`) || !anyContains(messages, `"orphan1" is disconnected`) {
		t.Errorf("an enabled stranded node was not refused on both counts: %v", messages)
	}
}

// A disabled node a trigger reaches still runs as a pass-through, so it keeps
// every rule a node that runs must meet: a join reached on one input is still
// told about its other one, switched off or not.
func TestCompileKeepsTheRulesForADisabledNodeATriggerReaches(t *testing.T) {
	document := strandedDocument([]workflow.Node{strandedNode("join", "t.join", true)},
		strandedEdge("j", workflow.ConnectionMain, "live", "main", "join", "input1"))
	messages := compileMessages(t, document)
	if !anyContains(messages, `"join" requires an incoming "input2" connection`) {
		t.Errorf("a reachable disabled join compiled without its second input: %v", messages)
	}

	passThrough := strandedDocument([]workflow.Node{strandedNode("off", "t.step", true), strandedNode("after", "t.step", false)},
		strandedEdge("a", workflow.ConnectionMain, "live", "main", "off", "main"),
		strandedEdge("b", workflow.ConnectionMain, "off", "main", "after", "main"))
	ir, err := workflow.Compile(passThrough, strandedCatalog())
	if err != nil {
		t.Fatalf("a reachable disabled pass-through was refused: %v", err)
	}
	if stranded := ir.Stranded(); len(stranded) != 0 {
		t.Errorf("Stranded() = %v, want none: every node here is reached", stranded)
	}
}

// A loop among switched-off nodes no trigger reaches is a loop no run takes;
// it compiles, and IllegalCycles, which an importer reports from, agrees. The
// same loop switched on is still a refused cycle.
func TestCompileAcceptsALoopAmongStrandedDisabledNodes(t *testing.T) {
	loop := func(disabled bool) workflow.Document {
		return strandedDocument([]workflow.Node{strandedNode("a", "t.step", disabled), strandedNode("b", "t.step", disabled)},
			strandedEdge("ab", workflow.ConnectionMain, "a", "main", "b", "main"),
			strandedEdge("ba", workflow.ConnectionMain, "b", "main", "a", "main"))
	}
	if messages := compileMessages(t, loop(true)); messages != nil {
		t.Errorf("a loop among stranded disabled nodes was refused: %v", messages)
	}
	if cycles := workflow.IllegalCycles(loop(true), strandedCatalog()); len(cycles) != 0 {
		t.Errorf("IllegalCycles() = %v, want none among stranded disabled nodes", cycles)
	}
	if messages := compileMessages(t, loop(false)); !anyContains(messages, "must not contain a cycle") {
		t.Errorf("an enabled loop compiled: %v", messages)
	}
	if cycles := workflow.IllegalCycles(loop(false), strandedCatalog()); len(cycles) != 1 {
		t.Errorf("IllegalCycles() = %v, want the enabled loop named", cycles)
	}
}

// A stranded agent comes with what is attached to it: its model and its
// tools are reached through it or not at all. Switched off, none of them is
// held to the agent rules — not the required model port, not the limit on it,
// not two tools claiming one name. A model the stranded agent shares with a
// live one is reached through the live one and stays part of the run.
func TestCompileAcceptsAStrandedDisabledAgentWithItsAttachments(t *testing.T) {
	tool := func(id string) workflow.Node {
		node := strandedNode(id, "t.tool", true)
		node.Parameters = map[string]any{"toolName": "search"}
		return node
	}
	document := strandedDocument([]workflow.Node{
		strandedNode("agent", "t.agent", true),
		strandedNode("model1", "t.model", true),
		strandedNode("model2", "t.model", true),
		tool("tool1"), tool("tool2"),
		strandedNode("bare-agent", "t.agent", true),
		strandedNode("live-agent", "t.agent", false),
		strandedNode("shared", "t.model", false),
	},
		strandedEdge("m1", workflow.ConnectionLanguageModel, "model1", "model", "agent", "model"),
		strandedEdge("m2", workflow.ConnectionLanguageModel, "model2", "model", "agent", "model"),
		strandedEdge("t1", workflow.ConnectionTool, "tool1", "tool", "agent", "tools"),
		strandedEdge("t2", workflow.ConnectionTool, "tool2", "tool", "agent", "tools"),
		strandedEdge("l", workflow.ConnectionMain, "live", "main", "live-agent", "main"),
		strandedEdge("s1", workflow.ConnectionLanguageModel, "shared", "model", "live-agent", "model"),
		strandedEdge("s2", workflow.ConnectionLanguageModel, "shared", "model", "bare-agent", "model"),
	)
	ir, err := workflow.Compile(document, strandedCatalog())
	if err != nil {
		t.Fatalf("a stranded disabled agent and its attachments were refused: %v", err)
	}
	got := ir.Stranded()
	for _, id := range []string{"agent", "model1", "model2", "tool1", "tool2", "bare-agent"} {
		if !got[id] {
			t.Errorf("Stranded() lacks %q: %v", id, got)
		}
	}
	if got["shared"] || got["live-agent"] {
		t.Errorf("Stranded() = %v, want the live agent and its model left out", got)
	}

	// Switched on, the agent's own rules apply again.
	for index := range document.Nodes {
		if document.Nodes[index].ID == "agent" {
			document.Nodes[index].Disabled = false
		}
	}
	messages := compileMessages(t, document)
	if !anyContains(messages, `"agent" is disconnected`) {
		t.Errorf("an enabled stranded agent compiled: %v", messages)
	}
}

// Reachability is only measured from a root. A graph with none is refused as
// it always was, and switching its nodes off does not hide that.
func TestCompileStillRefusesAGraphWithNoRoot(t *testing.T) {
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_rootless", Name: "No root", Settings: map[string]any{},
		Nodes: []workflow.Node{strandedNode("a", "t.step", true), strandedNode("b", "t.step", true)},
		Connections: []workflow.Connection{
			strandedEdge("ab", workflow.ConnectionMain, "a", "main", "b", "main"),
		},
	}
	messages := compileMessages(t, document)
	if !anyContains(messages, "at least one trigger root") || !anyContains(messages, `"a" requires an incoming "main" connection`) {
		t.Errorf("a rootless graph was not refused as before: %v", messages)
	}
}

// ReachOf is the same walk, asked of a document: an importer switches off
// what it lists as unreached.
func TestReachOfListsRootsReachedAndUnreached(t *testing.T) {
	document := strandedDocument([]workflow.Node{
		strandedNode("agent", "t.agent", false), strandedNode("model", "t.model", false),
		strandedNode("orphan", "t.step", false), strandedNode("note", "t.note", false),
		{ID: "ghost", Name: "ghost", Type: "t.unknown", TypeVersion: workflow.V(1)},
	},
		strandedEdge("a", workflow.ConnectionMain, "live", "main", "agent", "main"),
		strandedEdge("m", workflow.ConnectionLanguageModel, "model", "model", "agent", "model"))
	reach := workflow.ReachOf(document, strandedCatalog())
	if want := []string{"start"}; !slices.Equal(reach.Roots, want) {
		t.Errorf("Roots = %v, want %v", reach.Roots, want)
	}
	if want := []string{"start", "live", "agent", "model"}; !slices.Equal(reach.Reached, want) {
		t.Errorf("Reached = %v, want %v", reach.Reached, want)
	}
	if want := []string{"orphan"}; !slices.Equal(reach.Unreached, want) {
		t.Errorf("Unreached = %v, want %v (no note, no unresolved type)", reach.Unreached, want)
	}
}
