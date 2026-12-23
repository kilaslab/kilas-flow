package nodes_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A field that is only {{ $now }} is a date, not text. Written into a text
// field it used to be JSON, quotes included.
func TestSetWritesADateAsTextWithoutQuotes(t *testing.T) {
	t.Parallel()

	row := func(name, value string) map[string]any {
		return map[string]any{"name": name, "type": "string", "value": map[string]any{"mode": "expression", "value": value}}
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup("core.set")
	output, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"mode": "manual", "assignments": map[string]any{"assignments": []any{
			row("alone", "{{ $json.at.toDateTime() }}"), row("inside", "at {{ $json.at.toDateTime() }}"),
		}}},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{"at": "2026-12-23T15:05:00+07:00"}}}}, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	item := output[0][0].JSON
	if item["alone"] != "2026-12-23T15:05:00.000+07:00" || item["inside"] != "at "+item["alone"].(string) {
		t.Errorf("item = %#v, want the same date alone and inside text", item)
	}
}
