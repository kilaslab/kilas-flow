package nodes_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

type countedRun struct{ waits, all, got atomic.Int64 }

func (run *countedRun) Waits(int64) func() {
	run.waits.Add(1)
	run.all.Add(1)
	return func() { run.waits.Add(-1) }
}

func (run *countedRun) Got(bytes int64) { run.got.Add(bytes) }

func (*countedRun) Limit(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, most)
}

func (*countedRun) Kept() {}

// The HTTP Request step says that its run only waits, for each of its items.
func TestAnHTTPRequestSaysThatItsRunWaits(t *testing.T) {
	run := &countedRun{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if run.waits.Load() != 1 {
			t.Error("a request is under way and its run does not wait")
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(awaiting.With(t.Context(), run), httpNode(map[string]any{"method": "GET", "url": server.URL}),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}, {JSON: map[string]any{}}}}, engine.Request{}); err != nil {
		t.Fatal(err)
	}
	if run.all.Load() != 2 || run.waits.Load() != 0 || run.got.Load() != 22 {
		t.Errorf("%d requests waited, %d still do, and %d bytes came", run.all.Load(), run.waits.Load(), run.got.Load())
	}
}

// A file on its way to the disk is not held by the run, however many a step loads.
func TestARunHoldsNoFileThatWasStored(t *testing.T) {
	run := &countedRun{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 3<<20))
	}))
	defer server.Close()
	store, _ := downloads(t)
	output, err := nodes.NewHTTPExecutor(localPolicy()).Execute(awaiting.With(t.Context(), run),
		httpNode(map[string]any{"method": "GET", "url": server.URL, "responseFormat": "file"}),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}, {JSON: map[string]any{}}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatal(err)
	}
	if output[0][0].Binary["data"].Size != 3<<20 || run.got.Load() != 0 {
		t.Errorf("the run holds %d bytes of %v", run.got.Load(), output)
	}
}

// Reading a spreadsheet only waits for Google. A run that writes one has it for itself,
// and keeps its place: others that have theirs may wait for the spreadsheet.
func TestARunThatHoldsASpreadsheetKeepsItsPlace(t *testing.T) {
	for operation, parameters := range map[string]map[string]any{
		"read":   sheetsParams("read", nil),
		"append": sheetsParams("append", map[string]any{"columns": columnsParam("autoMapInputData", nil)}),
	} {
		t.Run(operation, func(t *testing.T) {
			setup, run := newSheetsSetup(t), &countedRun{}
			setup.fake.addTab(0, "Sheet1", 5, sheetsRow("name"), sheetsRow("Ann"))
			if _, err := setup.executor.Execute(awaiting.With(t.Context(), run), setup.ir(parameters),
				workflow.NodeInput{"main": sheetItems(map[string]any{"name": "Bo"})}, setup.request); err != nil {
				t.Fatal(err)
			}
			if waited := run.all.Load() > 0; waited != (operation == "read") || run.waits.Load() != 0 {
				t.Errorf("%d requests waited without a place, %d still do", run.all.Load(), run.waits.Load())
			}
		})
	}
}

// A mail server is a service too, unless the mail is so large that it counts.
func TestSendEmailWaitsForTheMailServerWithoutItsPlace(t *testing.T) {
	for text, waits := range map[string]int64{"hello": 1, strings.Repeat("large ", 300_000): 0} {
		server, run := startFakeMailSMTP(t), &countedRun{}
		credential := server.hostPort()
		credential["secure"] = "false"
		if _, err := nodes.NewEmailSendExecutor(localPolicy()).Execute(awaiting.With(t.Context(), run),
			emailSendNodeIR(t, map[string]any{"fromEmail": "a@example.test", "toEmail": "b@example.test", "subject": "s", "text": text}),
			workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: smtpCredential(credential)}); err != nil {
			t.Fatal(err)
		}
		if len(server.delivered()) != 1 || run.all.Load() != waits || run.waits.Load() != 0 {
			t.Errorf("a mail of %d bytes: %d delivered, %d waits, %d still wait", len(text), len(server.delivered()), run.all.Load(), run.waits.Load())
		}
	}
}
