package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// partialFor builds the runner's plan for a partial manual run: the
// destination the execution names, and the outputs of the earlier run it
// builds on that still hold.
//
// Nil for an ordinary run. An earlier run that cannot be read (retention
// removed it, or its revision is gone) is not an error: there is then nothing
// to reuse, and the nodes the destination needs simply run.
func (service *Service) partialFor(ctx context.Context, record execution.Record, document workflow.Document) (*Partial, error) {
	if record.DestinationNodeID == "" {
		return nil, nil
	}
	partial := &Partial{
		DestinationNodeID: record.DestinationNodeID,
		Exclusive:         record.DestinationMode == execution.DestinationExclusive,
	}
	if record.ReusedExecutionID == "" {
		return partial, nil
	}
	tenant := repository.TenantScope{ID: record.TenantID}
	previous, err := service.executions.Get(ctx, tenant, record.ReusedExecutionID)
	if errors.Is(err, repository.ErrNotFound) {
		return partial, nil
	}
	if err != nil {
		return nil, err
	}
	// The earlier run must be this workflow's, started the way this one is.
	// A run from another trigger produced its outputs from another start, and
	// feeding them here would be data from a run that was not asked for.
	if previous.WorkflowID != record.WorkflowID || previous.TriggerNodeID != record.TriggerNodeID {
		return partial, nil
	}
	ran, err := service.executions.RanDocument(ctx, tenant, previous)
	if errors.Is(err, repository.ErrNotFound) {
		return partial, nil
	}
	if err != nil {
		return nil, err
	}
	partial.Reused = reusableOutputs(document, ran, previous.NodeRuns, noInput(record.Input) || bytes.Equal(record.Input, previous.Input))
	return partial, nil
}

// noInput reports a run queued without an input of its own. Such a run asks
// for the step, not for a new start, so what the trigger produced last time
// still holds for it: "Execute step" after a chat message or a test webhook
// call works on that message, as it does in n8n's editor. A run that names an
// input is a new start, and its trigger runs unless the input is the same.
func noInput(input json.RawMessage) bool {
	trimmed := bytes.TrimSpace(input)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}"))
}

// reusableOutputs decides which node outputs of an earlier run still hold for
// the document about to run, by node ID.
//
// A node's earlier output holds when the node ran exactly once and succeeded
// there (or was itself reused there), and nothing that could have changed that
// output has changed since: the node, the connections into it, and every node
// above it, compared between the document that ran and this one. A change
// anywhere above a node makes it and everything below it run again, which is
// the rule n8n's editor applies when it marks a node's data stale. A pinned
// node cuts the comparison: what is above it cannot reach past its pin.
//
// Some outputs are never reused, because the stored trace is not what the
// node emitted: a datastore node's rows are stored as counts, a value under a
// credential-shaped key is stored redacted, and a binary attachment belongs
// to the execution that made it. A pinned node is left to its pin, and a
// disabled one passes its input through and has to see it. A start node is
// reused only when sameStart says this run begins as the earlier one did: it
// names no input of its own, or names the same one.
func reusableOutputs(current, previous workflow.Document, runs []execution.NodeRun, sameStart bool) map[string]workflow.NodeOutput {
	before := documentShape(previous)
	now := documentShape(current)

	// Whether a node and everything above it is as it was. Cyclic graphs are
	// handled by assuming a node being visited is unchanged: a loop of
	// unchanged nodes is unchanged.
	steady := make(map[string]bool, len(current.Nodes))
	visiting := make(map[string]bool, len(current.Nodes))
	var unchanged func(nodeID string) bool
	unchanged = func(nodeID string) bool {
		if known, done := steady[nodeID]; done {
			return known
		}
		if visiting[nodeID] {
			return true
		}
		visiting[nodeID] = true
		result := now.nodes[nodeID] != "" && now.nodes[nodeID] == before.nodes[nodeID] &&
			now.pins[nodeID] == before.pins[nodeID] && now.incoming[nodeID] == before.incoming[nodeID]
		// A node pinned the same way in both documents emits its pin whatever
		// feeds it, so the walk stops there.
		if result && now.pins[nodeID] == "" {
			for _, source := range now.sources[nodeID] {
				if !unchanged(source) {
					result = false
					break
				}
			}
		}
		visiting[nodeID] = false
		steady[nodeID] = result
		return result
	}

	rows := make(map[string][]execution.NodeRun, len(runs))
	for _, run := range runs {
		rows[run.NodeID] = append(rows[run.NodeID], run)
	}
	reused := make(map[string]workflow.NodeOutput)
	for _, node := range current.Nodes {
		row, single := rows[node.ID], len(rows[node.ID]) == 1
		if !single || (row[0].Status != execution.StatusSucceeded && row[0].Status != execution.StatusReused) {
			continue
		}
		if node.Disabled || now.pins[node.ID] != "" || node.Type == datastore.NodeType {
			continue
		}
		if len(now.sources[node.ID]) == 0 && !sameStart {
			continue
		}
		if !unchanged(node.ID) {
			continue
		}
		output, faithful := storedOutput(row[0].Output)
		if !faithful {
			continue
		}
		reused[node.ID] = output
	}
	return reused
}

// shape is what reusableOutputs compares of a document: each node as the
// runner sees it, the connections into it, and its pin.
type shape struct {
	// nodes is each node's definition as canonical JSON, without its position:
	// moving a node on the canvas changes nothing it emits.
	nodes map[string]string
	// incoming is each node's incoming connections as one sorted string, and
	// sources the nodes they come from.
	incoming map[string]string
	sources  map[string][]string
	// pins is each pinned node's items as canonical JSON, empty when unpinned.
	pins map[string]string
}

func documentShape(document workflow.Document) shape {
	described := shape{
		nodes:    make(map[string]string, len(document.Nodes)),
		incoming: make(map[string]string, len(document.Nodes)),
		sources:  make(map[string][]string, len(document.Nodes)),
		pins:     make(map[string]string, len(document.PinData)),
	}
	for _, node := range document.Nodes {
		if items, pinned := document.PinData[node.Name]; pinned && items != nil {
			encoded, _ := json.Marshal(items)
			described.pins[node.ID] = string(encoded)
		}
		node.Position = workflow.Position{}
		encoded, _ := json.Marshal(node)
		described.nodes[node.ID] = string(encoded)
	}
	wires := make(map[string][]string, len(document.Nodes))
	for _, connection := range document.Connections {
		target := connection.Target.NodeID
		wire, _ := json.Marshal([]any{connection.Kind, connection.Source.NodeID, connection.Source.Port, connection.Target.Port})
		wires[target] = append(wires[target], string(wire))
		described.sources[target] = append(described.sources[target], connection.Source.NodeID)
	}
	for target, list := range wires {
		sort.Strings(list)
		encoded, _ := json.Marshal(list)
		described.incoming[target] = string(encoded)
	}
	return described
}

// storedOutput decodes one trace row's output, and reports whether it is
// what the node emitted: no redaction marker anywhere in it, and no binary
// attachment, which the earlier execution owns.
func storedOutput(raw json.RawMessage) (workflow.NodeOutput, bool) {
	if len(raw) == 0 || bytes.Contains(raw, []byte(execution.RedactedValue)) {
		return nil, false
	}
	var output workflow.NodeOutput
	if err := json.Unmarshal(raw, &output); err != nil || output == nil {
		return nil, false
	}
	for _, items := range output {
		for _, item := range items {
			if len(item.Binary) > 0 {
				return nil, false
			}
		}
	}
	return output, true
}
