package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// storedOnly is a runner with one stored run, which says what was read of it.
type storedOnly struct {
	record execution.Record
	pool   *runmemory.Pool
	asked  int64
	read   []string
	refuse error
}

func (*storedOnly) QueueWebhook(context.Context, repository.WebhookBinding, json.RawMessage) (execution.Record, error) {
	return execution.Record{}, errors.New("nothing is queued here")
}

func (runner *storedOnly) Get(context.Context, repository.TenantScope, string) (execution.Record, error) {
	runner.read = append(runner.read, "all")
	return runner.record, nil
}

func (runner *storedOnly) GetHead(context.Context, repository.TenantScope, string) (execution.Record, error) {
	head := runner.record
	head.Input, head.Output, head.NodeRuns = nil, nil, slices.Clone(head.NodeRuns)
	for index := range head.NodeRuns {
		head.NodeRuns[index].Input, head.NodeRuns[index].Output, head.NodeRuns[index].Response = nil, nil, nil
	}
	return head, nil
}

func (runner *storedOnly) DataSizes(context.Context, repository.TenantScope, string) (repository.DataSizes, error) {
	sizes := repository.DataSizes{Input: int64(len(runner.record.Input)), Output: int64(len(runner.record.Output))}
	for _, run := range runner.record.NodeRuns {
		sizes.NodeRuns = append(sizes.NodeRuns, repository.NodeRunSizes{
			ID: run.ID, Input: int64(len(run.Input)), Output: int64(len(run.Output)), Response: int64(len(run.Response)),
		})
	}
	return sizes, nil
}

func (runner *storedOnly) DataTotal(ctx context.Context, tenant repository.TenantScope, executionID string) (int64, error) {
	sizes, err := runner.DataSizes(ctx, tenant, executionID)
	return sizes.Total(), err
}

func (runner *storedOnly) LoadData(_ context.Context, _ repository.TenantScope, _, nodeRunID string, text repository.RunData, size int64) ([]byte, func(), error) {
	runner.read = append(runner.read, strings.TrimSpace(nodeRunID+" "+string(text)))
	data := []byte(runner.record.Output)
	for _, run := range runner.record.NodeRuns {
		if run.ID == nodeRunID {
			data = map[repository.RunData][]byte{repository.RunOutput: run.Output, repository.RunResponse: run.Response}[text]
		}
	}
	if int64(len(data)) != size {
		return nil, nil, errors.New("this text has another size")
	}
	return data, func() {}, nil
}

func (runner *storedOnly) RoomToAnswer(ctx context.Context, bytes int64, first bool) (context.Context, *runmemory.Account, error) {
	if runner.refuse != nil {
		return nil, nil, runner.refuse
	}
	if taken := runner.pool.Taken(); taken != 0 {
		return nil, nil, errors.New("whoever asks holds something already")
	}
	runner.asked = max(runner.asked, bytes)
	held := runner.pool.Reader()
	held.Hold(bytes)
	return ctx, held, nil
}

func (runner *storedOnly) HoldAnswerInMemory(bytes int64) *runmemory.Account {
	held := runner.pool.Reader()
	held.Hold(bytes)
	return held
}

// Of a run with much data only its answer is read, and it is the answer that the
// whole run would give, whoever asks.
func TestOnlyTheAnswerOfALargeRunIsRead(t *testing.T) {
	const mb = 1 << 20
	items := func(size int) string { return `[[{"json":{"text":"` + strings.Repeat("x", size) + `"}}]]` }
	step := func(id string, sequence int, output, response string) execution.NodeRun {
		run := execution.NodeRun{ID: id, NodeID: "node-" + id, Sequence: sequence, Status: execution.StatusSucceeded}
		if output != "" {
			run.Output = json.RawMessage(output)
		}
		if response != "" {
			run.Response = json.RawMessage(response)
		}
		return run
	}
	settings := func(size int) string {
		return `[[{"json":{"$ai":{"kind":"model","name":"` + strings.Repeat("m", size) + `"}}}]]`
	}
	trigger := step("trigger", 1, items(2*mb), "")
	answer := `{"statusCode":201,"headers":{"X-Kind":"node"},"body":"` + strings.Repeat("r", 3*mb) + `"}`
	failed := step("failed", 3, "", "")
	failed.Status = execution.StatusFailed
	for name, test := range map[string]struct {
		status execution.Status
		output string
		runs   []execution.NodeRun
		// node and last are what is read for an answer that a Respond node may
		// give, and for one that is the last node's.
		node, last []string
	}{
		"a Respond node": {
			runs: []execution.NodeRun{trigger, step("respond", 2, items(5*mb), answer), step("after", 3, items(5*mb), "")},
			node: []string{"respond response"}, last: []string{"after output"},
		},
		"the last node": {
			runs: []execution.NodeRun{trigger, step("early", 2, items(9*mb), ""), step("late", 3, items(2*mb), "")},
			node: []string{"late output"}, last: []string{"late output"},
		},
		"nodes after it that put out nothing": {
			runs: []execution.NodeRun{trigger, step("late", 2, items(2*mb), ""), step("empty", 3, `[[]]`, ""), step("none", 4, "", "")},
			node: []string{"empty output", "late output"}, last: []string{"empty output", "late output"},
		},
		"the settings of a model that ran last": {
			runs: []execution.NodeRun{trigger, step("late", 2, items(2*mb), ""), step("model", 3, settings(10), ""), step("large model", 4, settings(2*mb), "")},
			node: []string{"large model output", "model output", "late output"}, last: []string{"large model output", "model output", "late output"},
		},
		"a data table": {
			output: `{"node-table":` + items(2*mb) + `}`,
			runs:   []execution.NodeRun{trigger, step("table", 2, `{"datastore":{"ids":[1],"rows":1}}`, "")},
			node:   []string{"table output", "output"}, last: []string{"table output", "output"},
		},
		"nothing but the trigger": {runs: []execution.NodeRun{trigger}, node: []string{"trigger output"}, last: []string{"trigger output"}},
		"a run that failed":       {status: execution.StatusFailed, runs: []execution.NodeRun{trigger, step("late", 2, items(2*mb), ""), failed}},
		"a small run":             {runs: []execution.NodeRun{step("late", 2, items(10), "")}, node: []string{"all"}, last: []string{"all"}},
	} {
		t.Run(name, func(t *testing.T) {
			record := execution.Record{ID: "run", TenantID: "tenant", Status: execution.StatusSucceeded, Output: json.RawMessage(test.output), NodeRuns: test.runs}
			if test.status != "" {
				record.Status = test.status
			}
			for _, data := range []string{"firstEntryJson", "allEntries"} {
				binding := repository.WebhookBinding{NodeID: "node-trigger", TenantID: "tenant", Parameters: map[string]any{"responseMode": "lastNode", "responseData": data}}
				for way, write := range map[string]func(*Handler, http.ResponseWriter, execution.Record){
					"node": func(handler *Handler, w http.ResponseWriter, record execution.Record) {
						handler.respondFromExecution(w, httptest.NewRequest(http.MethodPost, "/", nil), binding, record)
					},
					"last": func(_ *Handler, w http.ResponseWriter, record execution.Record) { answerChatReply(w, binding, record) },
					"stream": func(_ *Handler, w http.ResponseWriter, record execution.Record) {
						streamAgain(w, binding, record)
					},
				} {
					runner := &storedOnly{record: record, pool: runmemory.New(64*mb, false)}
					handler := &Handler{runner: runner}
					from, wantRead := answerFrom{last: true, first: true}, test.last
					if way == "node" {
						from.responses, wantRead = true, test.node
					}
					finished, held, err := handler.finishedRun(t.Context(), repository.TenantScope{ID: "tenant"}, "run", from)
					if err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(runner.read, wantRead) {
						t.Errorf("%s: read %q, want %q", way, runner.read, wantRead)
					}
					whole, got := httptest.NewRecorder(), httptest.NewRecorder()
					write(handler, whole, record)
					answerHeld(got, held, func(w http.ResponseWriter) { write(handler, w, finished) })
					got.Header().Del("Content-Length") // Only a large answer names it.
					if got.Code != whole.Code || got.Body.String() != whole.Body.String() || !reflect.DeepEqual(got.Header(), whole.Header()) {
						t.Errorf("%s: the answer = %d %v %.100s with %d bytes, want %d %v %.100s with %d", way,
							got.Code, got.Header(), got.Body, got.Body.Len(), whole.Code, whole.Header(), whole.Body, whole.Body.Len())
					}
					if taken := runner.pool.Taken(); taken != 0 {
						t.Errorf("%s: %d bytes are still held", way, taken)
					}
				}
			}
		})
	}
}

// A run that cannot be read back for now has run all the same, and its caller is
// not told to send the request again.
func TestAnAnswerWithoutRoomIsNoReasonToRunAgain(t *testing.T) {
	for _, refuse := range []error{engine.ErrRunReadBusy, engine.ErrRunTooLarge} {
		runner := &storedOnly{refuse: refuse, record: execution.Record{Status: execution.StatusSucceeded, NodeRuns: []execution.NodeRun{
			{ID: "late", NodeID: "late", Status: execution.StatusSucceeded, Output: json.RawMessage(`[[{"json":{"t":"` + strings.Repeat("x", 2<<20) + `"}}]]`)},
		}}}
		_, held, err := (&Handler{runner: runner}).finishedRun(t.Context(), repository.TenantScope{ID: "tenant"}, "run", answerFrom{last: true, first: true})
		if !errors.Is(err, refuse) || held != nil {
			t.Fatalf("a refused read = %v, %v", held, err)
		}
		if status, detail := answerUnread(execution.StatusSucceeded, "exec_1", err); status != http.StatusInsufficientStorage || !strings.Contains(detail, "succeeded") || !strings.Contains(detail, "exec_1") {
			t.Errorf("the caller is told %d %q", status, detail)
		}
	}
	if status, _ := answerUnread(execution.StatusFailed, "exec_1", errors.New("another")); status != http.StatusInternalServerError {
		t.Errorf("another error = %d", status)
	}
}
