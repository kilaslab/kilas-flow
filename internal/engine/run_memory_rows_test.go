package engine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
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

// What a run keeps of its steps from before a wait is less than a row. A run that waits
// after many of them goes on, and ends where the rows of all would not fit.
func TestStepsFromBeforeAWaitCountForLess(t *testing.T) {
	setup := newLimited(t, 46*megabyte)
	const rounds = 2000
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Loops", Settings: map[string]any{}}
	last, port := "", ""
	add := func(id, typeID string, parameters map[string]any) {
		document.Nodes = append(document.Nodes, workflow.Node{ID: id, Name: id, Type: typeID, TypeVersion: workflow.V(1), Parameters: parameters})
		if last != "" {
			document.Connections = append(document.Connections, workflow.Connection{ID: last + "-" + id, Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: last, Port: port}, Target: workflow.Endpoint{NodeID: id, Port: "main"}})
		}
		last, port = id, "main"
	}
	add("manual", "kilasflow.manual", nil)
	for _, name := range []string{"a", "b"} {
		add(name+"Rows", "kilasflow.jsCode", map[string]any{"jsCode": fmt.Sprintf("return Array.from({length:%d},()=>({json:{}}))", rounds)})
		loop := name + "Loop"
		add(loop, nodes.LoopNodeType, map[string]any{"batchSize": float64(1), "maxIterations": float64(10000)})
		port = "loop"
		for step := range 4 {
			add(fmt.Sprint(name, step), "kilasflow.noOp", nil)
		}
		document.Connections = append(document.Connections, workflow.Connection{ID: last + "-" + loop, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: last, Port: port}, Target: workflow.Endpoint{NodeID: loop, Port: "main"}})
		last, port = loop, "done"
		if name == "a" {
			add("hold", "test.hold", nil)
		}
	}
	add("end", "test.little", nil)
	setup.serve(t, runmemory.New(512*megabyte, false), "before")
	run := setup.queue(t, setup.save(t, document))
	if _, err := setup.service.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if record := setup.read(t, run); record.Status != execution.StatusWaiting {
		t.Fatalf("the run is %s with %s, want it waiting", record.Status, record.Error)
	}
	setup.serve(t, setup.pool, "after")
	record := setup.settle(t, run)
	if rows := len(record.NodeRuns); record.Status != execution.StatusSucceeded || rows < 2*rounds*5 {
		t.Fatalf("the run is %s with %s after %d steps, want it done", record.Status, record.Error, rows)
	}
	setup.idle(t)
}
