package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// binaryController answers one execution and any earlier ones a test adds,
// or not found for any other id.
type binaryController struct {
	record  execution.Record
	earlier map[string]execution.Record
}

func (controller *binaryController) Wake() {}

func (controller *binaryController) Get(_ context.Context, _ repository.TenantScope, id string) (execution.Record, error) {
	if id == controller.record.ID {
		return controller.record, nil
	}
	if record, found := controller.earlier[id]; found {
		return record, nil
	}
	return execution.Record{}, repository.ErrNotFound
}

func (controller *binaryController) Cancel(context.Context, repository.TenantScope, string) (execution.Record, error) {
	return controller.record, nil
}

type binaryWorld struct {
	handler    *Executions
	store      *binary.FileStore
	record     *execution.Record
	controller *binaryController
}

// newBinaryWorld is one execution of workflow wf-1 in tenant t1 whose only
// node wrote no items yet. Each test stores its files and puts references on
// the node's output or input.
func newBinaryWorld(t *testing.T) *binaryWorld {
	t.Helper()
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	controller := &binaryController{record: execution.Record{
		ID: "exec-1", TenantID: "t1", WorkflowID: "wf-1", Status: execution.StatusSucceeded,
		NodeRuns: []execution.NodeRun{{NodeID: "make", Status: execution.StatusSucceeded}},
	}}
	return &binaryWorld{
		handler:    NewExecutions(controller, nil, nil, nil, nil).WithBinaries(store),
		store:      store,
		record:     &controller.record,
		controller: controller,
	}
}

// put stores contents in the execution's scope and returns the reference.
func (world *binaryWorld) put(t *testing.T, tenantID, name, mediaType, contents string) workflow.BinaryRef {
	t.Helper()
	reference, err := world.store.Put(binary.Scope{TenantID: tenantID, ExecutionID: world.record.ID}, name, mediaType, strings.NewReader(contents))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	return reference
}

func (world *binaryWorld) output(t *testing.T, references ...workflow.BinaryRef) {
	t.Helper()
	items := make([]workflow.Item, 0, len(references))
	for _, reference := range references {
		items = append(items, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}})
	}
	encoded, err := json.Marshal([][]workflow.Item{items})
	if err != nil {
		t.Fatalf("marshal output: %v", err)
	}
	world.record.NodeRuns[0].Output = encoded
}

// get calls the operation and plays its stream into a recorder.
func (world *binaryWorld) get(ctx context.Context, t *testing.T, input executionBinaryInput) (*httptest.ResponseRecorder, error) {
	t.Helper()
	response, err := world.handler.Binary(ctx, &input)
	if err != nil {
		return nil, err
	}
	recorder := httptest.NewRecorder()
	response.Body(humatest.NewContext(nil, httptest.NewRequest(http.MethodGet, "/", nil), recorder))
	return recorder, nil
}

func binaryStatus(err error) int {
	var model huma.StatusError
	if errors.As(err, &model) {
		return model.GetStatus()
	}
	return 0
}

// The reason the endpoint exists: the editor shows a stored text file, named,
// typed and fenced off from running anything.
func TestAStoredTextFileIsServedInlineWithItsNameAndNoWayToRun(t *testing.T) {
	world := newBinaryWorld(t)
	reference := world.put(t, "t1", "notes.txt", "text/plain; charset=latin1", "hello world")
	reference.FileName, reference.MediaType = "notes.txt", "text/plain; charset=latin1"
	world.output(t, reference)

	recorder, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID})
	if err != nil {
		t.Fatalf("Binary() error = %v", err)
	}
	if got := recorder.Body.String(); got != "hello world" {
		t.Errorf("body = %q, want the stored bytes", got)
	}
	want := map[string]string{
		"Content-Type":           "text/plain; charset=utf-8",
		"Content-Disposition":    `inline; filename=notes.txt`,
		"Content-Length":         "11",
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "private, no-store",
	}
	for header, value := range want {
		if got := recorder.Header().Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}
	if policy := recorder.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "sandbox") || !strings.Contains(policy, "default-src 'none'") {
		t.Errorf("Content-Security-Policy = %q, want a sandbox that allows nothing", policy)
	}

	// download=true asks for the save dialog whatever the type.
	recorder, err = world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID, Download: true})
	if err != nil {
		t.Fatalf("Binary(download) error = %v", err)
	}
	if got := recorder.Header().Get("Content-Disposition"); got != "attachment; filename=notes.txt" {
		t.Errorf("Content-Disposition = %q, want an attachment", got)
	}
}

// A file whose type could render as a page on this origin is never sent as
// that type: the item's type came from whoever made the file.
func TestAFileThatCouldRunIsOnlyEverAnOpaqueDownload(t *testing.T) {
	for _, declared := range []string{"text/html", "image/svg+xml", "application/xhtml+xml", "text/xml", "application/javascript", "", "not a type", "TEXT/HTML; charset=utf-8"} {
		t.Run(declared, func(t *testing.T) {
			world := newBinaryWorld(t)
			reference := world.put(t, "t1", "page.html", declared, "<script>alert(1)</script>")
			reference.FileName, reference.MediaType = "page.html", declared
			world.output(t, reference)
			recorder, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID})
			if err != nil {
				t.Fatalf("Binary() error = %v", err)
			}
			if got := recorder.Header().Get("Content-Type"); got != "application/octet-stream" {
				t.Errorf("Content-Type = %q, want application/octet-stream", got)
			}
			if got := recorder.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "attachment") {
				t.Errorf("Content-Disposition = %q, want an attachment", got)
			}
		})
	}
}

// Each type a browser shows as data keeps its own type, matched without
// regard to case or parameters.
func TestImagesPDFAndJSONKeepTheirType(t *testing.T) {
	cases := map[string]string{
		"image/png":                       "image/png",
		"IMAGE/JPEG":                      "image/jpeg",
		"application/pdf":                 "application/pdf",
		"application/json; charset=utf-8": "application/json",
		"text/csv":                        "text/plain; charset=utf-8",
	}
	for declared, sent := range cases {
		got, inline := binaryContentType(declared)
		if got != sent || !inline {
			t.Errorf("binaryContentType(%q) = (%q, %v), want (%q, true)", declared, got, inline, sent)
		}
	}
}

// Only a reference one of the execution's items carries is served, even if
// the store holds a file under that id in the same execution.
func TestAReferenceTheItemsDoNotCarryIsNotFound(t *testing.T) {
	world := newBinaryWorld(t)
	shown := world.put(t, "t1", "a.txt", "text/plain", "a")
	hidden := world.put(t, "t1", "b.txt", "text/plain", "b")
	world.output(t, shown)

	_, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: hidden.ID})
	if binaryStatus(err) != http.StatusNotFound {
		t.Errorf("unreferenced file: err = %v, want 404", err)
	}
	_, err = world.get(context.Background(), t, executionBinaryInput{ID: "exec-2", BinaryID: shown.ID})
	if binaryStatus(err) != http.StatusNotFound {
		t.Errorf("another execution: err = %v, want 404", err)
	}
}

// The store is read in the execution's own tenant: a file another tenant
// stored under the same execution id and reference id does not answer.
func TestTheFileIsReadInTheExecutionsOwnTenant(t *testing.T) {
	world := newBinaryWorld(t)
	foreign := world.put(t, "t2", "secret.txt", "text/plain", "other tenant")
	world.output(t, foreign)

	_, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: foreign.ID})
	if binaryStatus(err) != http.StatusNotFound {
		t.Errorf("err = %v, want 404 for a file stored under another tenant", err)
	}
}

// A file only an input names is still the execution's.
func TestAFileOnAnInputItemIsFound(t *testing.T) {
	world := newBinaryWorld(t)
	reference := world.put(t, "t1", "in.json", "application/json", `{"a":1}`)
	reference.FileName, reference.MediaType = "", "application/json"
	encoded, err := json.Marshal(map[string][]workflow.Item{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"file": reference}}}})
	if err != nil {
		t.Fatal(err)
	}
	world.record.NodeRuns[0].Input = encoded

	recorder, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID})
	if err != nil {
		t.Fatalf("Binary() error = %v", err)
	}
	if recorder.Body.String() != `{"a":1}` || recorder.Header().Get("Content-Type") != "application/json" {
		t.Errorf("got %q as %q, want the input's JSON file", recorder.Body, recorder.Header().Get("Content-Type"))
	}
	// A file with no name is still served; it just has none to suggest.
	if got := recorder.Header().Get("Content-Disposition"); got != "inline" {
		t.Errorf("Content-Disposition = %q, want a bare inline", got)
	}
}

// A file whose contents are gone (the execution's payloads were pruned) says
// so as a 404 rather than an empty 200.
func TestAFileWhoseContentsAreGoneIsNotFound(t *testing.T) {
	world := newBinaryWorld(t)
	reference := world.put(t, "t1", "gone.txt", "text/plain", "x")
	world.output(t, reference)
	if err := world.store.DeleteExecution(binary.Scope{TenantID: "t1", ExecutionID: "exec-1"}); err != nil {
		t.Fatal(err)
	}
	_, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID})
	if binaryStatus(err) != http.StatusNotFound {
		t.Errorf("err = %v, want 404", err)
	}
}

// A caller held to one workflow reads its files and no other workflow's, as
// it reads the execution itself.
func TestACallerHeldToAnotherWorkflowCannotReadTheFile(t *testing.T) {
	world := newBinaryWorld(t)
	reference := world.put(t, "t1", "a.txt", "text/plain", "a")
	world.output(t, reference)
	key := func(workflowID string) context.Context {
		return auth.WithPrincipal(context.Background(), auth.Principal{
			TenantID: "t1", KeyID: "k", Kind: auth.KindAPIKey, Scopes: []embed.Scope{embed.ScopeRead}, WorkflowID: workflowID,
		})
	}

	_, err := world.get(key("wf-other"), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID})
	if binaryStatus(err) != http.StatusNotFound {
		t.Errorf("other workflow: err = %v, want 404", err)
	}
	if _, err := world.get(key("wf-1"), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID}); err != nil {
		t.Errorf("own workflow: err = %v, want the file", err)
	}
}

// Without payload storage there is no file to serve.
func TestWithoutBinaryStorageTheOperationIsUnavailable(t *testing.T) {
	handler := NewExecutions(&binaryController{record: execution.Record{ID: "exec-1"}}, nil, nil, nil, nil)
	_, err := handler.Binary(context.Background(), &executionBinaryInput{ID: "exec-1", BinaryID: "b"})
	if binaryStatus(err) != http.StatusServiceUnavailable {
		t.Errorf("err = %v, want 503", err)
	}
}

// The suggested name is the file's own last segment, with nothing that could
// break the header or climb a directory.
func TestTheSuggestedNameIsReducedToOneSafeSegment(t *testing.T) {
	cases := map[string]string{
		"report.pdf":         "attachment; filename=report.pdf",
		"../../etc/passwd":   "attachment; filename=passwd",
		`C:\Users\a\b.txt`:   "attachment; filename=b.txt",
		"a\r\nX-Evil: 1.txt": `attachment; filename="aX-Evil: 1.txt"`,
		`say "hi".txt`:       `attachment; filename="say \"hi\".txt"`,
		"résumé.pdf":         "attachment; filename*=utf-8''r%C3%A9sum%C3%A9.pdf",
		"":                   "attachment",
		"dir/..":             "attachment",
	}
	for name, want := range cases {
		if got := binaryDisposition(name, false); got != want {
			t.Errorf("binaryDisposition(%q) = %q, want %q", name, got, want)
		}
	}
}

// The charset a text file declared is kept when it is one a browser decodes
// as text and nothing else; any other, or none, is sent as UTF-8.
func TestATextFileKeepsADeclaredCharsetFromTheList(t *testing.T) {
	cases := map[string]string{
		"text/plain; charset=ISO-8859-1":   "text/plain; charset=iso-8859-1",
		"text/plain; charset=windows-1252": "text/plain; charset=windows-1252",
		"text/csv; charset=utf-16le":       "text/plain; charset=utf-16le",
		"text/markdown":                    "text/plain; charset=utf-8",
		"text/plain; charset=latin1":       "text/plain; charset=utf-8",
		"text/plain; charset=utf-7":        "text/plain; charset=utf-8",
		"text/plain; charset=\"\"":         "text/plain; charset=utf-8",
		"application/json; charset=utf-16": "application/json",
	}
	for declared, want := range cases {
		if got, inline := binaryContentType(declared); got != want || !inline {
			t.Errorf("binaryContentType(%q) = %q, %v; want %q, inline", declared, got, inline, want)
		}
	}
}

// putIn stores contents under another execution's scope, the way the run that
// made a file stores it.
func (world *binaryWorld) putIn(t *testing.T, executionID, name, contents string) workflow.BinaryRef {
	t.Helper()
	reference, err := world.store.Put(binary.Scope{TenantID: "t1", ExecutionID: executionID}, name, "text/plain", strings.NewReader(contents))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	reference.FileName, reference.MediaType = name, "text/plain"
	return reference
}

// earlierRun is a run of the same workflow whose node output carries the
// references, reused (or not) from yet another run.
func (world *binaryWorld) earlierRun(t *testing.T, id, workflowID, reusedFrom string, references ...workflow.BinaryRef) {
	t.Helper()
	items := make([]workflow.Item, 0, len(references))
	for _, reference := range references {
		items = append(items, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}})
	}
	encoded, err := json.Marshal([][]workflow.Item{items})
	if err != nil {
		t.Fatal(err)
	}
	if world.controller.earlier == nil {
		world.controller.earlier = map[string]execution.Record{}
	}
	world.controller.earlier[id] = execution.Record{
		ID: id, TenantID: "t1", WorkflowID: workflowID, Status: execution.StatusSucceeded, ReusedExecutionID: reusedFrom,
		NodeRuns: []execution.NodeRun{{NodeID: "make", Status: execution.StatusSucceeded, Output: encoded}},
	}
}

// "Execute step" reuses the outputs of the run it builds on without running
// those nodes, so their files stay where that run stored them. They are still
// this execution's files to read, through the run it reused, however many
// partial runs deep.
func TestAFileAPartialRunReusedIsReadFromTheRunThatMadeIt(t *testing.T) {
	world := newBinaryWorld(t)
	reference := world.putIn(t, "exec-0", "made-earlier.txt", "from the first run")
	world.earlierRun(t, "exec-0", "wf-1", "", reference)
	world.earlierRun(t, "exec-mid", "wf-1", "exec-0", reference)
	world.record.ReusedExecutionID = "exec-mid"
	world.output(t, reference)

	recorder, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID})
	if err != nil {
		t.Fatalf("Binary() error = %v", err)
	}
	if got := recorder.Body.String(); got != "from the first run" {
		t.Errorf("body = %q, want the first run's bytes", got)
	}
}

// The walk back is held to what reading those runs directly would allow: the
// same workflow, a run that carries the reference itself, a run that still
// exists, and a bounded number of hops.
func TestTheWalkBackThroughReusedRunsStaysWithinTheWorkflow(t *testing.T) {
	t.Run("another workflow's run", func(t *testing.T) {
		world := newBinaryWorld(t)
		reference := world.putIn(t, "exec-0", "theirs.txt", "not yours")
		world.earlierRun(t, "exec-0", "wf-other", "", reference)
		world.record.ReusedExecutionID = "exec-0"
		world.output(t, reference)
		if _, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID}); binaryStatus(err) != http.StatusNotFound {
			t.Errorf("err = %v, want 404", err)
		}
	})
	t.Run("a run that does not carry the reference", func(t *testing.T) {
		world := newBinaryWorld(t)
		reference := world.putIn(t, "exec-0", "unrelated.txt", "x")
		world.earlierRun(t, "exec-0", "wf-1", "")
		world.record.ReusedExecutionID = "exec-0"
		world.output(t, reference)
		if _, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID}); binaryStatus(err) != http.StatusNotFound {
			t.Errorf("err = %v, want 404", err)
		}
	})
	t.Run("a run that is gone", func(t *testing.T) {
		world := newBinaryWorld(t)
		reference := world.putIn(t, "exec-0", "orphan.txt", "x")
		world.record.ReusedExecutionID = "exec-0"
		world.output(t, reference)
		if _, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID}); binaryStatus(err) != http.StatusNotFound {
			t.Errorf("err = %v, want 404", err)
		}
	})
	t.Run("a cycle ends", func(t *testing.T) {
		world := newBinaryWorld(t)
		reference := world.putIn(t, "exec-nowhere", "lost.txt", "x")
		world.earlierRun(t, "exec-a", "wf-1", "exec-b", reference)
		world.earlierRun(t, "exec-b", "wf-1", "exec-a", reference)
		world.record.ReusedExecutionID = "exec-a"
		world.output(t, reference)
		if _, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID}); binaryStatus(err) != http.StatusNotFound {
			t.Errorf("err = %v, want 404", err)
		}
	})
}

// failingStore holds nothing it can read: every Get fails for a reason other
// than a missing file.
type failingStore struct{ binary.Store }

func (failingStore) Get(binary.Scope, string) (io.ReadCloser, workflow.BinaryRef, error) {
	return nil, workflow.BinaryRef{}, errors.New("disk unreadable")
}

// A store that fails is the server's fault, not a missing file.
func TestAStoreFailureIsAServerError(t *testing.T) {
	world := newBinaryWorld(t)
	reference := world.put(t, "t1", "a.txt", "text/plain", "x")
	world.output(t, reference)
	world.handler.WithBinaries(failingStore{world.store})

	_, err := world.get(context.Background(), t, executionBinaryInput{ID: "exec-1", BinaryID: reference.ID})
	if binaryStatus(err) != http.StatusInternalServerError {
		t.Errorf("err = %v, want 500", err)
	}
}
