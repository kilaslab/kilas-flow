package engine

import (
	"encoding/json"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/execution"
)

// projectTrace maps a marshalled node output to its durable trace form.
//
// Only the datastore node type is projected, to row counts and row
// identifiers rather than cell contents: a cell named `api_key` or shaped
// `{"name": "cookie", "value": ...}` would otherwise meet execution.Redact
// at the node-run write and the live publish and be stored as "[redacted]".
// Projection happens before both, so redaction never sees a cell and the
// trace can hold neither a leaked value nor a redaction marker.
//
// The projection covers the node's own output only, never its input. An
// input echoes whatever the upstream nodes produced — including datastore
// cells another node read into `$json` — and summarising it would destroy
// the debuggability of every downstream node. A downstream trace that
// repeats a sensitive-named cell is still redacted there; that loss is
// accepted and documented, not travelled with provenance. The live rows
// themselves always reach the next node in memory, untouched by either
// boundary.
func projectTrace(nodeType string, output json.RawMessage) json.RawMessage {
	return datastore.ProjectTrace(nodeType, output)
}

// encodeTrace sets a stored row's input and output from what a node read and
// produced.
//
// The durable trace and the live event carry the projected output, while the
// next node already received the full one in memory. A data table's rows meet
// the projection before anything is redacted, so its output is encoded whole.
func encodeTrace(stored *execution.NodeRun, encoder *execution.ItemEncoder, nodeType string, run NodeRun) error {
	input, err := encoder.Input(run.Input)
	if err != nil {
		return fmt.Errorf("marshal node %q input: %w", run.NodeID, err)
	}
	var output execution.Redacted
	if nodeType != datastore.NodeType {
		if output, err = encoder.Output(run.Output); err != nil {
			return fmt.Errorf("marshal node %q output: %w", run.NodeID, err)
		}
	}
	stored.SetRedacted(input, output)
	if nodeType == datastore.NodeType {
		whole, err := json.Marshal(run.Output)
		if err != nil {
			return fmt.Errorf("marshal node %q output: %w", run.NodeID, err)
		}
		stored.Output = projectTrace(nodeType, whole)
	}
	return nil
}
