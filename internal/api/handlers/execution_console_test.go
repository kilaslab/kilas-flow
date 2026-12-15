package handlers

import (
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// An execution's node runs expose what each node printed under `console`, so
// the execution detail page can show it, and leave the field out entirely for
// a node that printed nothing rather than claiming an empty console.
func TestTheNodeRunResourceExposesWhatTheNodePrinted(t *testing.T) {
	console := json.RawMessage(`{"lines":[{"level":"warn","text":"  careful\nnow","at":"2026-09-23T10:00:00Z"}],"truncated":true}`)
	resource := executionResource(execution.Record{
		ID: "exec-console", WorkflowID: "wf-1", WorkflowVersionID: "wfv-1",
		Status: execution.StatusSucceeded, Trigger: execution.TriggerManual,
		NodeRuns: []execution.NodeRun{
			{NodeID: "code", Attempt: 1, Sequence: 1, Status: execution.StatusSucceeded, Console: console, AILog: json.RawMessage(`{"entries":[` +
				`{"id":"a-1","kind":"model","name":"gpt-test","item":0,"iteration":2,"purpose":"repair","status":"completed","startedAt":"2026-12-03T10:00:00Z","durationMs":12,"messages":[{"role":"user","content":"hi","truncated":{"content":90000}}],"response":{"role":"assistant","content":"hello"},"usage":{"promptTokens":3,"completionTokens":2,"totalTokens":5},"finishReason":"stop"},` +
				`{"id":"a-2","parentId":"a-1","kind":"tool","name":"fetch","source":"Fetch","item":0,"status":"failed","startedAt":"2026-12-03T10:00:01Z","input":{"q":"x","password":"hunter2"},"error":"refused"}` +
				`],"droppedEntries":4}`)},
			{NodeID: "set", Attempt: 1, Sequence: 2, Status: execution.StatusSucceeded},
		},
	})
	encoded, err := json.Marshal(resource)
	if err != nil {
		t.Fatalf("marshal the execution resource: %v", err)
	}
	var body struct {
		NodeRuns []map[string]json.RawMessage `json:"nodeRuns"`
	}
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("decode %s: %v", encoded, err)
	}
	if len(body.NodeRuns) != 2 {
		t.Fatalf("node runs = %d, want 2", len(body.NodeRuns))
	}

	printed, ok := body.NodeRuns[0]["console"]
	if !ok {
		t.Fatalf("code run = %s, want a console field", encoded)
	}
	var detail struct {
		Lines []struct {
			Level string `json:"level"`
			Text  string `json:"text"`
			At    string `json:"at"`
		} `json:"lines"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal(printed, &detail); err != nil {
		t.Fatalf("console %s is not a console detail: %v", printed, err)
	}
	if len(detail.Lines) != 1 || detail.Lines[0].Level != "warn" || detail.Lines[0].Text != "  careful\nnow" || detail.Lines[0].At == "" {
		t.Errorf("console lines = %+v, want the one warn line with its whitespace and time", detail.Lines)
	}
	if !detail.Truncated {
		t.Error("console.truncated = false, want true")
	}

	if silent, ok := body.NodeRuns[1]["console"]; ok {
		t.Errorf("set run console = %s, want the field absent: it printed nothing", silent)
	}

	// The same run's call log is served under `aiLog`, typed, and redacted on
	// the way out like the rest of the run.
	var log AICallLog
	if err := json.Unmarshal(body.NodeRuns[0]["aiLog"], &log); err != nil {
		t.Fatalf("aiLog %s is not a call log: %v", body.NodeRuns[0]["aiLog"], err)
	}
	if len(log.Entries) != 2 || log.DroppedEntries != 4 {
		t.Fatalf("aiLog = %+v, want both calls and the dropped count", log)
	}
	model, tool := log.Entries[0], log.Entries[1]
	if model.Kind != "model" || model.Name != "gpt-test" || model.DurationMs == nil || *model.DurationMs != 12 || model.FinishReason != "stop" ||
		model.Usage == nil || model.Usage.TotalTokens != 5 || model.Response == nil || model.Response.Content != "hello" ||
		len(model.Messages) != 1 || model.Messages[0].Truncated["content"] != 90000 {
		t.Errorf("model call = %+v, want its messages, truncation marker, response, usage, finish reason and duration", model)
	}
	// Why the call was made is what tells it from another call to the same
	// model for the same item.
	if model.Purpose != "repair" || model.Iteration != 2 || tool.Purpose != "" {
		t.Errorf("model call purpose = %q on attempt %d, tool purpose = %q; want repair on 2 and none on the tool", model.Purpose, model.Iteration, tool.Purpose)
	}
	if tool.ParentID != "a-1" || tool.Source != "Fetch" || tool.Status != "failed" || tool.Error != "refused" {
		t.Errorf("tool call = %+v, want it under the model call with its error", tool)
	}
	if string(tool.Input) != `{"password":"[redacted]","q":"x"}` {
		t.Errorf("tool input = %s, want the value under a credential key withheld", tool.Input)
	}
	if silent, ok := body.NodeRuns[1]["aiLog"]; ok {
		t.Errorf("set run aiLog = %s, want the field absent: it called no model", silent)
	}
}
