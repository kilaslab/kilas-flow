package webhook_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// filePayload is deliberately not text: every byte value, so a body passed
// through a string, a JSON field or a charset conversion anywhere on the way
// comes back different.
func filePayload() []byte {
	payload := make([]byte, 0, 3*256)
	for repeat := 0; repeat < 3; repeat++ {
		for value := 0; value < 256; value++ {
			payload = append(payload, byte(value))
		}
	}
	return payload
}

// fileResponder is a workflow that downloads a file and answers the webhook
// caller with it: Webhook → HTTP Request (stores the file) → Respond.
func fileResponder(t *testing.T, path, upstream string, respond map[string]any) workflow.Document {
	t.Helper()
	return webhookDocument("File responder", map[string]any{
		"path": path, "httpMethod": http.MethodPost, "responseMode": "responseNode",
	}, workflow.Node{
		ID: "download", Name: "Download", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"method": "GET", "url": upstream + "/files/report.bin", "responseFormat": "file"},
	}, workflow.Node{
		ID: "respond", Name: "Respond to Webhook", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: respond,
	})
}

// upstreamFile serves the payload as a named PDF.
func upstreamFile(t *testing.T, payload []byte) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="quarterly report.pdf"`)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// drainFor runs queued executions alongside a held request.
func drainFor(h harness, window time.Duration) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(window)
		for time.Now().Before(deadline) {
			if worked, _ := h.runtime.RunOnce(context.Background()); !worked {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	return done
}

func harnessWithFiles(t *testing.T) (harness, binary.Store) {
	t.Helper()
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.Binaries = store })
	return h, store
}

func TestWebhookAnswersWithTheExactBytesOfARespondNodesFile(t *testing.T) {
	h, store := harnessWithFiles(t)
	h.handler.(*webhook.Handler).WithBinaries(store)
	payload := filePayload()
	active := h.activate(t, fileResponder(t, "file", upstreamFile(t, payload), map[string]any{
		"respondWith": "binary", "responseCode": float64(201),
		"responseHeaders": map[string]any{"X-Kilas": "yes"},
	}))

	done := drainFor(h, 2*time.Second)
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
	<-done

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want the node's 201 (body: %.200q)", recorder.Code, recorder.Body.String())
	}
	if !bytes.Equal(recorder.Body.Bytes(), payload) {
		t.Fatalf("body = %d bytes, want the stored file's exact %d bytes", recorder.Body.Len(), len(payload))
	}
	for name, want := range map[string]string{
		"Content-Type":        "application/pdf",
		"Content-Disposition": `attachment; filename="quarterly report.pdf"`,
		"Content-Length":      strconv.Itoa(len(payload)),
		"X-Kilas":             "yes",
		// The sandbox is on a file response too: the file is the tenant's.
		"X-Content-Type-Options": "nosniff",
	} {
		if got := recorder.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// A split api+worker deployment answers from the Respond node's durable run
// row, which carries the file's reference — never its bytes — and the API
// process reads the contents from the shared store.
func TestWebhookAnswersWithAFileFromTheDurableResponse(t *testing.T) {
	h, store := harnessWithFiles(t)
	payload := filePayload()
	active := h.activate(t, fileResponder(t, "file-durable", upstreamFile(t, payload), map[string]any{
		"respondWith": "binary", "responseDataSource": "set", "inputFieldName": "data",
		"responseHeaders": map[string]any{"content-type": "application/octet-stream"},
	}))

	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	boundary := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.Limits{
		MaxBodyBytes: 512, ResponseTimeout: 5 * time.Second,
	}).WithTriggers(triggers).WithBinaries(store)

	done := drainFor(h, 2*time.Second)
	recorder := httptest.NewRecorder()
	boundary.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
	<-done

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %.200q)", recorder.Code, recorder.Body.String())
	}
	if !bytes.Equal(recorder.Body.Bytes(), payload) {
		t.Fatalf("body = %d bytes, want the stored file's exact %d bytes", recorder.Body.Len(), len(payload))
	}
	// The author's own type wins over the file's.
	if got := recorder.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Errorf("Content-Type = %q, want the author's", got)
	}

	// The run row holds the reference alone.
	record, err := h.runtime.Get(context.Background(), h.tenant, h.lastExecution(t))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	for _, run := range record.NodeRuns {
		if run.NodeID == "respond" && bytes.Contains(run.Response, payload[:64]) {
			t.Fatalf("the Respond node's run row carries the file's bytes: %.200s", run.Response)
		}
	}
}

// A boundary without the store cannot read the file the worker stored, and
// says so with a generic 503 rather than an empty 200 the caller would take
// for the file.
func TestWebhookWithoutBinaryStorageRefusesAFileResponse(t *testing.T) {
	h, _ := harnessWithFiles(t)
	active := h.activate(t, fileResponder(t, "file-nostore", upstreamFile(t, filePayload()), map[string]any{
		"respondWith": "binary", "responseHeaders": map[string]any{"X-Kilas": "yes"},
	}))

	done := drainFor(h, 2*time.Second)
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
	<-done

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body: %s)", recorder.Code, recorder.Body)
	}
	// The caller is an outsider: the setting is the operator's business and
	// goes to the log, never into the answer.
	for _, leak := range []string{"binary.root", "KILASFLOW_BINARY_ROOT", "binary storage"} {
		if strings.Contains(recorder.Body.String(), leak) {
			t.Errorf("body = %s, want a generic answer without %q", recorder.Body, leak)
		}
	}
	if got := recorder.Header().Get("X-Kilas"); got != "" {
		t.Errorf("X-Kilas = %q, want none of the node's headers on the problem document", got)
	}
}

// An item without the named file fails the run at the Respond node, and the
// caller gets the generic failure rather than an empty success.
func TestWebhookWhoseRespondNodeHasNoFileFailsTheRun(t *testing.T) {
	h, store := harnessWithFiles(t)
	h.handler.(*webhook.Handler).WithBinaries(store)
	active := h.activate(t, webhookDocument("No file", map[string]any{
		"path": "file-missing", "httpMethod": http.MethodPost, "responseMode": "responseNode",
	}, workflow.Node{
		ID: "respond", Name: "Respond to Webhook", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"respondWith": "binary", "responseDataSource": "set", "inputFieldName": "invoice"},
	}))

	done := drainFor(h, 2*time.Second)
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
	<-done

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for a failed run (body: %s)", recorder.Code, recorder.Body)
	}
	record, err := h.runtime.Get(context.Background(), h.tenant, h.lastExecution(t))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != "failed" || !strings.Contains(string(record.Error), `no binary property \"invoice\"`) {
		t.Fatalf("execution = %s / %q, want a failure naming the missing property", record.Status, record.Error)
	}
}
