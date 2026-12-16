package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// strandedLive is a manual trigger feeding a Set node: the flow that runs.
const strandedLive = `
    {"id":"t","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"s","name":"Edit","type":"n8n-nodes-base.set","typeVersion":3.4,"position":[220,0],
     "parameters":{"mode":"manual","assignments":{"assignments":[{"id":"1","name":"stage","value":"done","type":"string"}]}}}`

const strandedLiveEdge = `"Manual": {"main": [[{"node":"Edit","type":"main","index":0}]]}`

func strandedNotes(result n8n.ImportResult) map[string]n8n.ImportIssue {
	notes := map[string]n8n.ImportIssue{}
	for _, issue := range result.Unsupported {
		if issue.Field == "disabled" && strings.Contains(issue.Reason, "not connected to any trigger") {
			notes[issue.NodeName] = issue
		}
	}
	return notes
}

func blockingIssues(result n8n.ImportResult) []n8n.ImportIssue {
	var blocking []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			blocking = append(blocking, issue)
		}
	}
	return blocking
}

// compileImported compiles an import as it would be saved, with a stand-in
// for every credential still to attach, the way topologyIssues judges it.
func compileStranded(t *testing.T, result n8n.ImportResult) error {
	t.Helper()
	document := result.Document
	document.ID = "wf_stranded_import"
	_, err := workflow.Compile(document, registry(t))
	return err
}

// A chain beside the flow that no trigger reaches is what n8n saves and
// never runs. It imports switched off, each node with one plain note, nothing
// blocks, and the workflow compiles. The sticky note beside it is neither
// switched off nor noted.
func TestAStrandedChainImportsSwitchedOffWithANoteEach(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{
	  "name": "Leftovers",
	  "nodes": [`+strandedLive+`,
	    {"id":"x","name":"Old step","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[0,300]},
	    {"id":"y","name":"Older step","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[220,300]},
	    {"id":"n","name":"Sticky Note","type":"n8n-nodes-base.stickyNote","typeVersion":1,"position":[0,-160],
	     "parameters":{"content":"## Scratch","height":300,"width":420,"color":6}}
	  ],
	  "connections": {`+strandedLiveEdge+`,
	    "Old step": {"main": [[{"node":"Older step","type":"main","index":0}]]}}
	}`)

	for _, name := range []string{"Old step", "Older step"} {
		if !nodeByName(result.Document, name).Disabled {
			t.Errorf("%s imported switched on", name)
		}
	}
	for _, name := range []string{"Manual", "Edit", "Sticky Note"} {
		if nodeByName(result.Document, name).Disabled {
			t.Errorf("%s was switched off", name)
		}
	}
	notes := strandedNotes(result)
	if len(notes) != 2 || notes["Old step"].Severity != n8n.SeverityLossy || notes["Older step"].NodeID != "y" {
		t.Errorf("notes = %#v, want one lossy note on each stranded node", notes)
	}
	if note := notes["Old step"]; note.Type != "n8n-nodes-base.noOp" || !strings.Contains(note.Reason, "n8n never ran it") ||
		!strings.Contains(note.Reason, "imported switched off") {
		t.Errorf("note = %#v, want the n8n identity and the plain reason", note)
	}
	if blocking := blockingIssues(result); len(blocking) != 0 {
		t.Errorf("blocking = %#v, want none", blocking)
	}
	if err := compileStranded(t, result); err != nil {
		t.Errorf("Compile() error = %v, want the import to activate", err)
	}

	// Export carries the switch: n8n never ran these nodes, and a disabled
	// node is one n8n does not run either.
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		want := node.Name == "Old step" || node.Name == "Older step"
		if node.Disabled != want {
			t.Errorf("exported %s disabled = %v, want %v", node.Name, node.Disabled, want)
		}
	}
	again, err := n8n.Import([]byte(mustJSON(t, exported.Document)), registry(t))
	if err != nil {
		t.Fatalf("re-Import() error = %v", err)
	}
	if notes := strandedNotes(again); len(notes) != 0 {
		t.Errorf("a re-import noted %v again, want the n8n flag to cross as itself", notes)
	}
}

// A workflow whose every node a trigger reaches is left exactly as it was.
func TestAFullyConnectedImportSwitchesNothingOff(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{"name": "Whole", "nodes": [`+strandedLive+`],
	  "connections": {`+strandedLiveEdge+`}}`)
	for _, node := range result.Document.Nodes {
		if node.Disabled {
			t.Errorf("%s was switched off", node.Name)
		}
	}
	if notes := strandedNotes(result); len(notes) != 0 {
		t.Errorf("notes = %#v, want none", notes)
	}
}

// With no trigger reaching anything but itself, the "stranded" part is the
// flow: a sub-workflow whose Execute Workflow Trigger is missing, or a lone
// trigger beside the chain meant to follow it. Switching all of that off
// would leave nothing to run, so the import keeps today's blocking report.
func TestAnImportWithNothingAfterItsTriggerIsLeftAsItWas(t *testing.T) {
	t.Parallel()
	for name, fixture := range map[string]string{
		"no trigger": `{"name": "Headless", "nodes": [
		    {"id":"a","name":"Shape","type":"n8n-nodes-base.noOp","typeVersion":1},
		    {"id":"b","name":"Finish","type":"n8n-nodes-base.noOp","typeVersion":1}
		  ], "connections": {"Shape": {"main": [[{"node":"Finish","type":"main","index":0}]]}}}`,
		"a lone trigger": `{"name": "Unwired", "nodes": [
		    {"id":"t","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1},
		    {"id":"a","name":"Shape","type":"n8n-nodes-base.noOp","typeVersion":1},
		    {"id":"b","name":"Finish","type":"n8n-nodes-base.noOp","typeVersion":1}
		  ], "connections": {"Shape": {"main": [[{"node":"Finish","type":"main","index":0}]]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, fixture)
			for _, node := range result.Document.Nodes {
				if node.Disabled {
					t.Errorf("%s was switched off", node.Name)
				}
			}
			if notes := strandedNotes(result); len(notes) != 0 {
				t.Errorf("notes = %#v, want none", notes)
			}
			if len(blockingIssues(result)) == 0 {
				t.Error("nothing blocks, want the topology refusal kept")
			}
		})
	}
}

// A node n8n already had switched off keeps its own flag, stranded or not,
// and is not noted: nothing about it changed on the way in.
func TestANodeN8NHadSwitchedOffKeepsItsOwnFlag(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{
	  "name": "Already off",
	  "nodes": [`+strandedLive+`,
	    {"id":"x","name":"Parked","type":"n8n-nodes-base.noOp","typeVersion":1,"disabled":true},
	    {"id":"y","name":"Paused","type":"n8n-nodes-base.noOp","typeVersion":1,"disabled":true}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Edit","type":"main","index":0}]]},
	    "Edit": {"main": [[{"node":"Paused","type":"main","index":0}]]}}
	}`)
	if !nodeByName(result.Document, "Parked").Disabled || !nodeByName(result.Document, "Paused").Disabled {
		t.Error("a node n8n had switched off imported switched on")
	}
	if notes := strandedNotes(result); len(notes) != 0 {
		t.Errorf("notes = %#v, want none for nodes n8n had switched off", notes)
	}
	if err := compileStranded(t, result); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
}

// A node with no equivalent here becomes the placeholder, which blocks
// activation wherever it stands — except where no trigger reaches it: n8n
// never ran it, so it is switched off and its refusal no longer blocks. The
// same holds for a stranded agent and everything attached to it, whose
// unbound model credential would otherwise block. A placeholder is only
// stranded when n8n fed it items from something no trigger reaches: one fed
// by nothing may be a trigger the import could not carry (see
// TestAnUncarriedTriggerKeepsItsFlowAndKeepsBlocking).
func TestAStrandedPlaceholderAndAgentNoLongerBlock(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{
	  "name": "Leftover experiments",
	  "nodes": [`+strandedLive+`,
	    {"id":"o","name":"Old step","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[0,300]},
	    {"id":"u","name":"Mystery","type":"n8n-nodes-base.notARealNode","typeVersion":1,"position":[220,300]},
	    {"id":"a","name":"Assistant","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[0,500],
	     "parameters":{"promptType":"define","text":"hello"}},
	    {"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[0,700],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}},
	     "credentials":{"openAiApi":{"id":"7","name":"Team key"}}},
	    {"id":"c","name":"Calculator","type":"@n8n/n8n-nodes-langchain.toolCalculator","typeVersion":1,"position":[220,700]}
	  ],
	  "connections": {`+strandedLiveEdge+`,
	    "Old step": {"main": [[{"node":"Mystery","type":"main","index":0}]]},
	    "Mystery": {"main": [[{"node":"Assistant","type":"main","index":0}]]},
	    "Model": {"ai_languageModel": [[{"node":"Assistant","type":"ai_languageModel","index":0}]]},
	    "Calculator": {"ai_tool": [[{"node":"Assistant","type":"ai_tool","index":0}]]}}
	}`)
	if got := nodeByName(result.Document, "Mystery").Type; got != n8n.UnsupportedNodeType {
		t.Fatalf("Mystery type = %q, want the placeholder", got)
	}
	for _, name := range []string{"Old step", "Mystery", "Assistant", "Model", "Calculator"} {
		if !nodeByName(result.Document, name).Disabled {
			t.Errorf("%s imported switched on", name)
		}
	}
	if notes := strandedNotes(result); len(notes) != 5 {
		t.Errorf("notes = %#v, want one on each of the five", notes)
	}
	if blocking := blockingIssues(result); len(blocking) != 0 {
		t.Errorf("blocking = %#v, want the placeholder and the credential downgraded", blocking)
	}
	downgraded := map[string]bool{}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityLossy && (issue.NodeName == "Mystery" && issue.Field == "" || issue.NodeName == "Model" && issue.Field == "credentials") {
			downgraded[issue.NodeName] = true
		}
	}
	if !downgraded["Mystery"] || !downgraded["Model"] {
		t.Errorf("issues = %#v, want the placeholder's and the credential's issues kept as lossy", result.Unsupported)
	}
	if err := compileStranded(t, result); err != nil {
		t.Errorf("Compile() error = %v, want a stranded placeholder not to block", err)
	}
}

// A trigger the import cannot carry becomes the placeholder, which has an
// item input and so is no trigger here. n8n fired it and ran its flow, so
// neither it nor anything after it is switched off beside another trigger's
// flow, and its refusal keeps blocking: a type with no equivalent (GitHub
// Trigger), one refused for a setting (Google Calendar Trigger with "only
// busy"), and a placeholder nothing feeds, whose type might be a trigger.
func TestAnUncarriedTriggerKeepsItsFlowAndKeepsBlocking(t *testing.T) {
	t.Parallel()
	for name, trigger := range map[string]string{
		"github trigger": `{"id":"g","name":"Started","type":"n8n-nodes-base.githubTrigger","typeVersion":1,"position":[0,300],
		    "parameters":{"owner":"acme","repository":"site","events":["push"]}}`,
		"refused calendar trigger": `{"id":"g","name":"Started","type":"n8n-nodes-base.googleCalendarTrigger","typeVersion":1,"position":[0,300],
		    "parameters":{"triggerOn":"eventStarted","options":{"onlyBusy":true}}}`,
		"placeholder nothing feeds": `{"id":"g","name":"Started","type":"n8n-nodes-base.notARealNode","typeVersion":1,"position":[0,300]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, `{
			  "name": "Two triggers",
			  "nodes": [`+strandedLive+`, `+trigger+`,
			    {"id":"x","name":"After","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[220,300]}
			  ],
			  "connections": {`+strandedLiveEdge+`,
			    "Started": {"main": [[{"node":"After","type":"main","index":0}]]}}
			}`)
			if got := nodeByName(result.Document, "Started").Type; got != n8n.UnsupportedNodeType {
				t.Fatalf("Started type = %q, want the placeholder", got)
			}
			for _, node := range result.Document.Nodes {
				if node.Disabled {
					t.Errorf("%s was switched off", node.Name)
				}
			}
			if notes := strandedNotes(result); len(notes) != 0 {
				t.Errorf("notes = %#v, want none", notes)
			}
			blocked := false
			for _, issue := range blockingIssues(result) {
				if issue.NodeName == "Started" && issue.Field == "" {
					blocked = true
				}
			}
			if !blocked {
				t.Errorf("issues = %#v, want the placeholder's refusal still blocking", result.Unsupported)
			}
		})
	}
}

// A node is switched off only when n8n did not reach it either. An edge the
// import had to hold back can leave a node it fed unreached here although
// n8n ran it; switching that node off would activate a workflow doing less
// than it did in n8n, so it stays switched on and blocks.
func TestANodeOnlyAHeldBackEdgeReachedStaysOnAndBlocks(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{
	  "name": "Lost wire",
	  "nodes": [`+strandedLive+`,
	    {"id":"x","name":"Fed","type":"n8n-nodes-base.noOp","typeVersion":1}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Edit","type":"main","index":0}, {"node":"Fed","type":"main","index":3}]]}}
	}`)
	if nodeByName(result.Document, "Fed").Disabled {
		t.Error("a node n8n ran was switched off because its edge was held back")
	}
	blocked := false
	for _, issue := range blockingIssues(result) {
		if issue.NodeName == "Fed" && issue.Field == "topology" {
			blocked = true
		}
	}
	if !blocked {
		t.Errorf("issues = %#v, want Fed's disconnection still blocking", result.Unsupported)
	}
}

// A paste is wired into the workflow it lands in, so its nodes are never
// switched off for what the fragment alone does not reach.
func TestAPastedFragmentSwitchesNothingOff(t *testing.T) {
	t.Parallel()
	pasted, err := n8n.ImportFragment([]byte(`{"nodes": [`+strandedLive+`,
	    {"id":"x","name":"Loose","type":"n8n-nodes-base.noOp","typeVersion":1}
	  ], "connections": {`+strandedLiveEdge+`}}`), registry(t))
	if err != nil {
		t.Fatalf("ImportFragment() error = %v", err)
	}
	if nodeByName(pasted.Document, "Loose").Disabled {
		t.Error("a pasted node was switched off")
	}
	if notes := strandedNotes(pasted); len(notes) != 0 {
		t.Errorf("notes = %#v, want none on a paste", notes)
	}
}
