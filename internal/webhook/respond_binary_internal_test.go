package webhook

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// secretPayload is what no failure may ever put in front of the caller or
// into the log.
var secretPayload = []byte("SYNTHETIC-PAYLOAD-0123456789-do-not-serve")

func loggedHandler(store binary.Store) (*Handler, *bytes.Buffer) {
	var logged bytes.Buffer
	handler := &Handler{logger: slog.New(slog.NewTextHandler(&logged, nil)), binaries: store}
	return handler, &logged
}

func fileAnswer(id string) nodeResponse {
	return nodeResponse{
		statusCode: http.StatusOK,
		headers:    map[string]string{"Content-Type": "application/pdf", "X-Kilas": "yes"},
		file:       &workflow.BinaryRef{ID: id, FileName: "report.pdf", MediaType: "application/pdf"},
	}
}

func assertGenericProblem(t *testing.T, recorder *httptest.ResponseRecorder, status int) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d (body: %s)", recorder.Code, status, recorder.Body)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q, want the problem document's, not the node's", got)
	}
	if got := recorder.Header().Get("X-Kilas"); got != "" {
		t.Errorf("X-Kilas = %q, want none of the node's headers on a refusal", got)
	}
	body := recorder.Body.String()
	if bytes.Contains(recorder.Body.Bytes(), secretPayload) {
		t.Fatalf("body carries the stored file's bytes: %s", body)
	}
	for _, leak := range []string{"binary.root", "KILASFLOW_BINARY_ROOT", "exec-", "tenant-"} {
		if strings.Contains(body, leak) {
			t.Errorf("body = %s, want nothing naming %q", body, leak)
		}
	}
}

// A response that names a file another execution stored is resolved within
// the execution the boundary answers for, never the one the file came from,
// so it is refused with the generic 500 and none of the bytes.
func TestFileAnswerNamingAnotherExecutionsFileIsRefused(t *testing.T) {
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	other, err := store.Put(binary.Scope{TenantID: "tenant-a", ExecutionID: "exec-other"}, "report.pdf", "application/pdf", bytes.NewReader(secretPayload))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	handler, logged := loggedHandler(store)

	for name, scope := range map[string]binary.Scope{
		"another execution of the same tenant": {TenantID: "tenant-a", ExecutionID: "exec-answering"},
		"another tenant's execution":           {TenantID: "tenant-b", ExecutionID: "exec-other"},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			writeResponse(recorder, handler.withFile(fileAnswer(other.ID), scope.TenantID, scope.ExecutionID))
			assertGenericProblem(t, recorder, http.StatusInternalServerError)
			if !strings.Contains(recorder.Body.String(), "could not be read") {
				t.Errorf("body = %s, want the generic read failure", recorder.Body)
			}
		})
	}
	if !strings.Contains(logged.String(), "execution=exec-answering") {
		t.Errorf("log = %s, want the answering execution named", logged)
	}
}

// failingStore fails every read with an error that names a server path.
type failingStore struct {
	binary.Store
	err error
}

func (store failingStore) Get(binary.Scope, string) (io.ReadCloser, workflow.BinaryRef, error) {
	return nil, workflow.BinaryRef{}, store.err
}

// A read the store fails answers the generic 500; the store's own error, path
// and all, goes to the log with the execution id.
func TestFileAnswerWhoseReadFailsAnswersTheGeneric500(t *testing.T) {
	handler, logged := loggedHandler(failingStore{err: errors.New("open /srv/kilasflow/binary/tenant-a/exec-1/abc: input/output error")})

	recorder := httptest.NewRecorder()
	writeResponse(recorder, handler.withFile(fileAnswer("abc"), "tenant-a", "exec-1"))

	assertGenericProblem(t, recorder, http.StatusInternalServerError)
	if strings.Contains(recorder.Body.String(), "/srv/kilasflow") || strings.Contains(recorder.Body.String(), "input/output") {
		t.Errorf("body = %s, want the store's error kept out of the answer", recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "The file the workflow answered with could not be read.") {
		t.Errorf("body = %s, want the generic read failure", recorder.Body)
	}
	if log := logged.String(); !strings.Contains(log, "execution=exec-1") || !strings.Contains(log, "input/output error") {
		t.Errorf("log = %s, want the execution and the store's error", log)
	}
}

// A process without binary storage — no store at all, or one that reports it
// is not configured, as an API process in a split deployment does when its
// root is unset — answers the same generic 503 and logs the setting.
func TestFileAnswerWithoutBinaryStorageAnswersAGeneric503(t *testing.T) {
	for name, store := range map[string]binary.Store{
		"no store":                 nil,
		"a store without a root":   failingStore{err: binary.ErrNotConfigured},
		"a wrapped not-configured": failingStore{err: errors.Join(errors.New("scoped read"), binary.ErrNotConfigured)},
	} {
		t.Run(name, func(t *testing.T) {
			handler, logged := loggedHandler(store)
			recorder := httptest.NewRecorder()
			writeResponse(recorder, handler.withFile(fileAnswer("abc"), "tenant-a", "exec-7"))

			assertGenericProblem(t, recorder, http.StatusServiceUnavailable)
			if body := recorder.Body.String(); strings.Contains(body, "binary.root") || strings.Contains(body, "KILASFLOW_BINARY_ROOT") {
				t.Errorf("body = %s, want the setting kept out of the answer", body)
			}
			if log := logged.String(); !strings.Contains(log, "KILASFLOW_BINARY_ROOT") || !strings.Contains(log, "execution=exec-7") {
				t.Errorf("log = %s, want the setting and the execution named server-side", log)
			}
		})
	}
}

// cutReader serves a few bytes and then fails, as a store on a network
// filesystem can mid-stream.
type cutReader struct{ served bool }

func (reader *cutReader) Read(buffer []byte) (int, error) {
	if reader.served {
		return 0, errors.New("read: connection reset by peer")
	}
	reader.served = true
	return copy(buffer, secretPayload[:8]), nil
}

func (*cutReader) Close() error { return nil }

type cutStore struct{ binary.Store }

func (cutStore) Get(binary.Scope, string) (io.ReadCloser, workflow.BinaryRef, error) {
	return &cutReader{}, workflow.BinaryRef{Size: int64(len(secretPayload))}, nil
}

// A stream cut off after the headers went out cannot change the answer, so
// the log is where it is recorded: with the execution id, never the bytes.
func TestFileAnswerCutOffWhileStreamingIsLogged(t *testing.T) {
	handler, logged := loggedHandler(cutStore{})
	recorder := httptest.NewRecorder()
	writeResponse(recorder, handler.withFile(fileAnswer("abc"), "tenant-a", "exec-9"))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want the node's 200 already sent", recorder.Code)
	}
	log := logged.String()
	if !strings.Contains(log, "execution=exec-9") || !strings.Contains(log, "connection reset by peer") {
		t.Errorf("log = %s, want the cut recorded with the execution", log)
	}
	if strings.Contains(log, string(secretPayload[:8])) {
		t.Errorf("log = %s, want none of the file's contents", log)
	}
}
