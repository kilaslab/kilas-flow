package engine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Steps that branch and meet again run once for each way to them, so sixty steps
// without any data make runs without an end. Each keeps a row, and all the rows
// together have to fit where the data of runs has to.
func TestRunsOfStepsWithoutDataAreCounted(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Ladder", Settings: map[string]any{},
		Nodes: []workflow.Node{{ID: "manual", Name: "manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}}}
	connect := func(from, to string) {
		document.Connections = append(document.Connections, workflow.Connection{ID: from + "-" + to, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: from, Port: "main"}, Target: workflow.Endpoint{NodeID: to, Port: "main"}})
	}
	for step := range 60 {
		id := fmt.Sprintf("s%d", step)
		document.Nodes = append(document.Nodes, workflow.Node{ID: id, Name: id, Type: "kilasflow.noOp", TypeVersion: workflow.V(1)})
		for _, before := range []int{step - 1, step - 2} {
			switch {
			case before >= 0:
				connect(fmt.Sprintf("s%d", before), id)
			case before == -1:
				connect("manual", id)
			}
		}
	}
	record := setup.runManual(t, setup.save(t, document), `{}`)
	if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), runmemory.Setting) {
		t.Fatalf("the run is %s with %s, want it failed for want of memory", record.Status, record.Error)
	}
	if rows := len(record.NodeRuns); rows > 64*megabyte/1024 {
		t.Errorf("%d runs of steps went into 64 MB", rows)
	}
	setup.idle(t)
}
