package workflow_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// BUG-gk7mf5: the n8n import reported nothing for a cycle that run and
// activate refuse. IllegalCycles is the compiler's own cycle rule, asked on its
// own, so an import report can name each cycle without a second, weaker copy
// of the rule that could disagree with the run.

func cycleCatalog() catalog {
	return catalog{
		"kilasflow.manual": {
			Type: "kilasflow.manual", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"kilasflow.loop": {
			Type: "kilasflow.loop", Version: workflow.V(1), LoopEntry: true,
			Inputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs: []workflow.Port{
				{Name: "done", Kind: workflow.ConnectionMain},
				{Name: "loop", Kind: workflow.ConnectionMain},
			},
		},
		"kilasflow.step": {
			Type: "kilasflow.step", Version: workflow.V(1),
			Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"kilasflow.pause": {
			Type: "kilasflow.pause", Version: workflow.V(1), ReentryPoint: true,
			Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"kilasflow.join": {
			Type: "kilasflow.join", Version: workflow.V(1),
			Inputs: []workflow.Port{
				{Name: "in1", Kind: workflow.ConnectionMain},
				{Name: "in2", Kind: workflow.ConnectionMain},
			},
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"kilasflow.branch": {
			Type: "kilasflow.branch", Version: workflow.V(1),
			Inputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs: []workflow.Port{
				{Name: "true", Kind: workflow.ConnectionMain},
				{Name: "false", Kind: workflow.ConnectionMain},
			},
		},
		"kilasflow.configured": {
			Type: "kilasflow.configured", Version: workflow.V(1),
			Inputs:             []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs:            []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			RequiredParameters: []string{"url"},
		},
	}
}

func chain(nodes []workflow.Node, pairs ...[2]string) workflow.Document {
	connections := make([]workflow.Connection, 0, len(pairs))
	for index, pair := range pairs {
		source := workflow.Endpoint{NodeID: pair[0], Port: "main"}
		if pair[0] == "loop" {
			source.Port = "loop"
		}
		connections = append(connections, workflow.Connection{
			ID: string(rune('a'+index)) + "-edge", Kind: workflow.ConnectionMain,
			Source: source, Target: workflow.Endpoint{NodeID: pair[1], Port: "main"},
		})
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_cycle", Name: "Cycle",
		Nodes: nodes, Connections: connections, Settings: map[string]any{},
	}
}

// joined adds connections into named target ports to a chain.
func joined(document workflow.Document, links ...[3]string) workflow.Document {
	for index, link := range links {
		document.Connections = append(document.Connections, workflow.Connection{
			ID: "join-" + string(rune('a'+index)), Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: link[0], Port: "main"},
			Target: workflow.Endpoint{NodeID: link[1], Port: link[2]},
		})
	}
	return document
}

func step(id string) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: "kilasflow.step", TypeVersion: workflow.V(1)}
}

func refusesACycle(err error) bool {
	var validationErrors *workflow.ValidationErrors
	if !errors.As(err, &validationErrors) {
		return false
	}
	for _, issue := range validationErrors.Issues {
		if issue.Code == workflow.ErrorInvalidTopology && issue.Path == "/connections" {
			return true
		}
	}
	return false
}

func TestIllegalCyclesNameTheCyclesCompileRefuses(t *testing.T) {
	manual := workflow.Node{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}
	loop := workflow.Node{ID: "loop", Name: "Loop", Type: "kilasflow.loop", TypeVersion: workflow.V(1)}
	pause := workflow.Node{ID: "pause", Name: "Pause", Type: "kilasflow.pause", TypeVersion: workflow.V(1)}

	for _, tc := range []struct {
		name     string
		document workflow.Document
		want     [][]string
	}{
		{
			// The shape of template 2536: a branch that routes back to the
			// node that decided it, through ordinary nodes.
			name: "a cycle through ordinary nodes",
			document: chain([]workflow.Node{manual, step("if"), step("wait"), step("code"), step("respond")},
				[2]string{"manual", "if"}, [2]string{"if", "wait"}, [2]string{"wait", "code"},
				[2]string{"code", "respond"}, [2]string{"respond", "if"}),
			want: [][]string{{"if", "wait", "code", "respond"}},
		},
		{
			name: "a back edge closing onto a loop",
			document: chain([]workflow.Node{manual, loop, step("body")},
				[2]string{"manual", "loop"}, [2]string{"loop", "body"}, [2]string{"body", "loop"}),
			want: nil,
		},
		{
			// Allowed onto the loop, and still refused between two nodes of its
			// body: the exception is for the edge that closes the loop, not for
			// everything inside it.
			name: "a cycle inside a loop's body",
			document: chain([]workflow.Node{manual, loop, step("a"), step("b")},
				[2]string{"manual", "loop"}, [2]string{"loop", "a"}, [2]string{"a", "b"},
				[2]string{"b", "a"}, [2]string{"b", "loop"}),
			want: [][]string{{"a", "b"}},
		},
		{
			// Template 3655 polls three services, each in a loop of its own.
			// Naming only the first would leave the author to find the others
			// one failed activation at a time.
			name: "two separate cycles",
			document: chain([]workflow.Node{manual, step("a"), step("b"), step("c"), step("d")},
				[2]string{"manual", "a"}, [2]string{"a", "b"}, [2]string{"b", "a"},
				[2]string{"b", "c"}, [2]string{"c", "d"}, [2]string{"d", "c"}),
			want: [][]string{{"a", "b"}, {"c", "d"}},
		},
		{
			// A poll: ask, and while not ready wait and ask again. The back
			// edge is drawn onto the check, and the loop still passes through
			// the pause, which is what makes it a poll and not a spin.
			name: "a poll that closes onto the check through a pause",
			document: chain([]workflow.Node{manual, step("check"), step("ready"), pause},
				[2]string{"manual", "check"}, [2]string{"check", "ready"},
				[2]string{"ready", "pause"}, [2]string{"pause", "check"}),
			want: nil,
		},
		{
			name: "a poll that closes onto the pause itself",
			document: chain([]workflow.Node{manual, pause, step("check"), step("ready")},
				[2]string{"manual", "pause"}, [2]string{"pause", "check"},
				[2]string{"check", "ready"}, [2]string{"ready", "pause"}),
			want: nil,
		},
		{
			// A pause elsewhere in the workflow does not excuse a loop it is
			// not part of.
			name: "a cycle beside a pause it does not pass through",
			document: chain([]workflow.Node{manual, pause, step("a"), step("b")},
				[2]string{"manual", "pause"}, [2]string{"pause", "a"},
				[2]string{"a", "b"}, [2]string{"b", "a"}),
			want: [][]string{{"a", "b"}},
		},
		{
			// Inside a poll, a second loop that skips the pause would spin
			// between two passes, so it is refused on its own.
			name: "a cycle inside a poll that skips the pause",
			document: chain([]workflow.Node{manual, pause, step("a"), step("b")},
				[2]string{"manual", "pause"}, [2]string{"pause", "a"}, [2]string{"a", "b"},
				[2]string{"b", "a"}, [2]string{"b", "pause"}),
			want: [][]string{{"a", "b"}},
		},
		{
			// The throttle pattern: a pause inside a batched loop is what it
			// always was, a loop that closes onto Loop Over Items.
			name: "a pause inside a loop's body",
			document: chain([]workflow.Node{manual, loop, pause, step("body")},
				[2]string{"manual", "loop"}, [2]string{"loop", "pause"},
				[2]string{"pause", "body"}, [2]string{"body", "loop"}),
			want: nil,
		},
		{
			// A Merge on a poll is started once every branch it joins has
			// run, which inside a loop happens once: the poll would stop at
			// it on its second pass and report success. So it stays refused.
			name: "a poll with a node that joins two inputs",
			document: joined(chain([]workflow.Node{manual, pause, step("check"), step("ready"),
				{ID: "join", Name: "join", Type: "kilasflow.join", TypeVersion: workflow.V(1)}},
				[2]string{"manual", "pause"}, [2]string{"pause", "check"},
				[2]string{"ready", "pause"}), [3]string{"check", "join", "in1"}, [3]string{"manual", "join", "in2"},
				[3]string{"join", "ready", "main"}),
			want: [][]string{{"pause", "check", "join", "ready"}},
		},
		{
			name: "no cycle",
			document: chain([]workflow.Node{manual, step("a"), step("b")},
				[2]string{"manual", "a"}, [2]string{"a", "b"}),
			want: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := workflow.IllegalCycles(tc.document, cycleCatalog())
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("IllegalCycles() = %v, want %v", got, tc.want)
			}
			// The whole point: the rule asked on its own agrees with Compile.
			_, err := workflow.Compile(tc.document, cycleCatalog())
			if refused := refusesACycle(err); refused != (len(got) > 0) {
				t.Errorf("Compile() refused a cycle = %t (error %v), but IllegalCycles() = %v", refused, err, got)
			}
		})
	}
}

// wired builds a document from connections that name their source port, for a
// node with more than one output: "branch.false" is the branch node's false
// output, a bare id its main output. A target "join:in1" names the input.
func wired(nodes []workflow.Node, links ...[2]string) workflow.Document {
	connections := make([]workflow.Connection, 0, len(links))
	for index, link := range links {
		source, port, found := strings.Cut(link[0], ".")
		if !found {
			port = "main"
		}
		target, input, found := strings.Cut(link[1], ":")
		if !found {
			input = "main"
		}
		connections = append(connections, workflow.Connection{
			ID: fmt.Sprintf("edge-%d", index), Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: port},
			Target: workflow.Endpoint{NodeID: target, Port: input},
		})
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_repeat", Name: "Repeat",
		Nodes: nodes, Connections: connections, Settings: map[string]any{},
	}
}

// A repeat: a loop with no Wait and no Loop Over Items that goes back through
// a branch. n8n runs it, and it ends when the branch sends the items out, so
// it is accepted when one of its outputs leaves the loop, and refused when no
// output does, which is a loop only an empty result could end.
func TestARepeatIsAcceptedWhenABranchCanLeaveIt(t *testing.T) {
	manual := workflow.Node{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}
	branch := func(id string) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: "kilasflow.branch", TypeVersion: workflow.V(1)}
	}
	pause := workflow.Node{ID: "pause", Name: "Pause", Type: "kilasflow.pause", TypeVersion: workflow.V(1)}
	join := workflow.Node{ID: "join", Name: "join", Type: "kilasflow.join", TypeVersion: workflow.V(1)}

	for _, tc := range []struct {
		name     string
		document workflow.Document
		want     [][]string
	}{
		{
			// Ask a model, check the answer, ask again until it passes.
			name: "a retry that leaves through the branch",
			document: wired([]workflow.Node{manual, step("ask"), branch("ok"), step("done")},
				[2]string{"manual", "ask"}, [2]string{"ask", "ok"},
				[2]string{"ok.true", "done"}, [2]string{"ok.false", "ask"}),
			want: nil,
		},
		{
			// Fetch a page, and while there is a next one fetch again; the
			// last page's items are dropped on the unconnected branch.
			name: "a loop whose way out is an unconnected branch",
			document: wired([]workflow.Node{manual, step("fetch"), branch("more"), step("next")},
				[2]string{"manual", "fetch"}, [2]string{"fetch", "more"},
				[2]string{"more.true", "next"}, [2]string{"next", "fetch"}),
			want: nil,
		},
		{
			name: "a branch that sends both outputs back into the loop",
			document: wired([]workflow.Node{manual, step("ask"), branch("ok"), step("fix")},
				[2]string{"manual", "ask"}, [2]string{"ask", "ok"},
				[2]string{"ok.true", "fix"}, [2]string{"fix", "ask"}, [2]string{"ok.false", "ask"}),
			want: [][]string{{"ask", "ok"}},
		},
		{
			// An output that fans out to the loop and somewhere else still
			// sends every item round again, so it is no way out.
			name: "a branch output that also leads back into the loop",
			document: wired([]workflow.Node{manual, step("ask"), branch("ok"), step("log")},
				[2]string{"manual", "ask"}, [2]string{"ask", "ok"},
				[2]string{"ok.true", "ask"}, [2]string{"ok.true", "log"}, [2]string{"ok.false", "ask"}),
			want: [][]string{{"ask", "ok"}},
		},
		{
			// A Merge in the loop runs once, so the loop would stop there on
			// its second pass and report success.
			name: "a repeat with a node that joins two inputs",
			document: wired([]workflow.Node{manual, step("ask"), branch("ok"), step("done"), join},
				[2]string{"manual", "ask"}, [2]string{"ask", "ok"}, [2]string{"ok.true", "done"},
				[2]string{"ok.false", "join:in1"}, [2]string{"manual", "join:in2"}, [2]string{"join", "ask"}),
			want: [][]string{{"ask", "ok", "join"}},
		},
		{
			// A Merge before the loop is no part of it.
			name: "a repeat after a node that joins two inputs",
			document: wired([]workflow.Node{manual, step("a"), join, step("ask"), branch("ok"), step("done")},
				[2]string{"manual", "join:in1"}, [2]string{"manual", "a"}, [2]string{"a", "join:in2"},
				[2]string{"join", "ask"}, [2]string{"ask", "ok"}, [2]string{"ok.true", "done"}, [2]string{"ok.false", "ask"}),
			want: nil,
		},
		{
			// A node's error output is no way out: the loop would leave only
			// when the node fails.
			name: "a loop whose only other output is an error output",
			document: func() workflow.Document {
				guarded := step("ask")
				guarded.Settings = map[string]any{"onError": "continueErrorOutput"}
				return wired([]workflow.Node{manual, guarded, step("fix")},
					[2]string{"manual", "ask"}, [2]string{"ask", "fix"}, [2]string{"fix", "ask"})
			}(),
			want: [][]string{{"ask", "fix"}},
		},
		{
			// A retry inside a poll that skips the pause: the poll is set
			// aside through its Wait, and what is left goes back through a
			// branch that can leave it.
			name: "a retry inside a poll",
			document: wired([]workflow.Node{manual, pause, step("ask"), branch("ok"), branch("again"), step("done")},
				[2]string{"manual", "pause"}, [2]string{"pause", "ask"}, [2]string{"ask", "ok"},
				[2]string{"ok.true", "done"}, [2]string{"ok.false", "again"},
				[2]string{"again.true", "ask"}, [2]string{"again.false", "pause"}),
			want: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := workflow.IllegalCycles(tc.document, cycleCatalog())
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("IllegalCycles() = %v, want %v", got, tc.want)
			}
			_, err := workflow.Compile(tc.document, cycleCatalog())
			if refused := refusesACycle(err); refused != (len(got) > 0) {
				t.Errorf("Compile() refused a cycle = %t (error %v), but IllegalCycles() = %v", refused, err, got)
			}
		})
	}
}

// Compile checks the cycle only once nothing else is wrong, so a workflow with
// a missing parameter and a cycle is refused for the parameter first — and
// then for the cycle once the parameter is filled in. Asked on its own, the
// rule names the cycle straight away.
func TestIllegalCyclesAreNotHiddenByAnotherProblem(t *testing.T) {
	manual := workflow.Node{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}
	fetch := workflow.Node{ID: "fetch", Name: "Fetch", Type: "kilasflow.configured", TypeVersion: workflow.V(1)}
	document := chain([]workflow.Node{manual, fetch, step("b")},
		[2]string{"manual", "fetch"}, [2]string{"fetch", "b"}, [2]string{"b", "fetch"})

	if got := workflow.IllegalCycles(document, cycleCatalog()); !reflect.DeepEqual(got, [][]string{{"fetch", "b"}}) {
		t.Errorf("IllegalCycles() = %v, want [[fetch b]]", got)
	}
	document.Nodes[1].Parameters = map[string]any{"url": "https://example.com"}
	if _, err := workflow.Compile(document, cycleCatalog()); !refusesACycle(err) {
		t.Errorf("Compile() error = %v, want the cycle refused once the parameter is set", err)
	}
}
