package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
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
	previous, done, err := service.GetDecoded(ctx, tenant, record.ReusedExecutionID)
	if errors.Is(err, repository.ErrNotFound) {
		return partial, nil
	}
	if err != nil {
		return nil, err
	}
	defer done()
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
	partial.Reused = reusableOutputs(document, ran, previous.NodeRuns, execution.NoInput(record.Input) || bytes.Equal(record.Input, previous.Input))
	return partial, nil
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
// to the execution that made it. A loop runs again, because its rows do not hold what
// it remembers (LoopContext). A pinned node is left to its pin, and a
// disabled one passes its input through and has to see it. A start node, and
// what comes after it, is reused only when sameStart says this run begins as
// the earlier one did: it names no input of its own, or names the same one.
func reusableOutputs(current, previous workflow.Document, runs []execution.NodeRun, sameStart bool) map[string]workflow.NodeOutput {
	before := documentShape(previous)
	now := documentShape(current)

	// What is no longer as it was, and everything below it. Walked down from what
	// changed, so a loop is reached whichever of its nodes comes first.
	below := make(map[string][]string, len(current.Nodes))
	for target, sources := range now.sources {
		for _, source := range sources {
			below[source] = append(below[source], target)
		}
	}
	changed := make(map[string]bool, len(current.Nodes))
	var change func(nodeID string)
	change = func(nodeID string) {
		if changed[nodeID] {
			return
		}
		changed[nodeID] = true
		for _, target := range below[nodeID] {
			// A pinned node emits its pin whatever feeds it, so the walk stops there.
			if now.pins[target] == "" {
				change(target)
			}
		}
	}
	for nodeID, node := range now.nodes {
		if node != before.nodes[nodeID] || now.pins[nodeID] != before.pins[nodeID] || now.incoming[nodeID] != before.incoming[nodeID] ||
			// A start that gets another input is another start.
			(now.starts[nodeID] && !sameStart && now.pins[nodeID] == "") {
			change(nodeID)
		}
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
		if node.Disabled || now.pins[node.ID] != "" || node.Type == datastore.NodeType || node.Type == loopNodeType {
			continue
		}
		if len(now.sources[node.ID]) == 0 && !sameStart {
			continue
		}
		if changed[node.ID] {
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
	// starts are the nodes that hand on items and take none: the triggers, and
	// not the models and tools beside an agent.
	starts map[string]bool
	// pins is each pinned node's items as canonical JSON, empty when unpinned.
	pins map[string]string
}

func documentShape(document workflow.Document) shape {
	described := shape{
		nodes:    make(map[string]string, len(document.Nodes)),
		incoming: make(map[string]string, len(document.Nodes)),
		sources:  make(map[string][]string, len(document.Nodes)),
		starts:   make(map[string]bool, 1),
		pins:     make(map[string]string, len(document.PinData)),
	}
	for _, node := range document.Nodes {
		if items, pinned := document.PinData[node.Name]; pinned && items != nil {
			encoded, _ := json.Marshal(items)
			described.pins[node.ID] = string(encoded)
		}
		node.Position = workflow.Position{}
		// A stored draft says that a step gives the new results, and a saved
		// workflow leaves it out.
		if _, said := node.Settings[workflow.OldResultsSetting]; said && !workflow.KeepsOldResults(node.Settings) {
			node.Settings = maps.Clone(node.Settings)
			delete(node.Settings, workflow.OldResultsSetting)
		}
		encoded, _ := json.Marshal(node)
		described.nodes[node.ID] = string(encoded)
	}
	wires := make(map[string][]string, len(document.Nodes))
	for _, connection := range document.Connections {
		target := connection.Target.NodeID
		wire, _ := json.Marshal([]any{connection.Kind, connection.Source.NodeID, connection.Source.Port, connection.Target.Port})
		wires[target] = append(wires[target], string(wire))
		described.sources[target] = append(described.sources[target], connection.Source.NodeID)
		if connection.Kind == workflow.ConnectionMain {
			described.starts[connection.Source.NodeID] = true
		}
	}
	for target := range described.sources {
		delete(described.starts, target)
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
	if err := decodeItems(raw, &output); err != nil || output == nil {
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

// withoutLoaders is a partial run that runs a data loader again when the store behind
// it, or what is connected to that store, has an expression. Those read the item that the
// loader was handed, which the run knows only of a loader that ran in it (HandedTo).
func (partial *Partial) withoutLoaders(ir workflow.IR) *Partial {
	if partial == nil || len(partial.Reused) == 0 {
		return partial
	}
	parameters := make(map[string]map[string]any, len(ir.Nodes))
	for _, node := range ir.Nodes {
		parameters[node.ID] = node.Parameters
	}
	// readsItem follows the sub-nodes of a store up, and not its items or documents.
	var readsItem func(nodeID string, seen map[string]bool) bool
	readsItem = func(nodeID string, seen map[string]bool) bool {
		if seen[nodeID] {
			return false
		}
		seen[nodeID] = true
		return writesTemplate(parameters[nodeID]) || slices.ContainsFunc(ir.Edges, func(edge workflow.IREdge) bool {
			return edge.Target.NodeID == nodeID && edge.Kind != workflow.ConnectionMain && edge.Kind != workflow.ConnectionDocument && readsItem(edge.Source.NodeID, seen)
		})
	}
	narrowed := *partial
	narrowed.Reused = maps.Clone(partial.Reused)
	for _, edge := range ir.Edges {
		if _, reused := narrowed.Reused[edge.Source.NodeID]; reused && edge.Kind == workflow.ConnectionDocument && readsItem(edge.Target.NodeID, map[string]bool{}) {
			delete(narrowed.Reused, edge.Source.NodeID)
		}
	}
	return &narrowed
}

// writesTemplate reports whether a parameter holds an expression. Some nodes read one
// that an import left as text, too.
func writesTemplate(value any) bool {
	switch typed := value.(type) {
	case string:
		return strings.Contains(typed, "{{")
	case map[string]any:
		if expression.IsExpression(typed) {
			return true
		}
		for _, nested := range typed {
			if writesTemplate(nested) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(typed, writesTemplate)
	}
	return false
}
