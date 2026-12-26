package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// onFirstWrite runs a function when the answer's first bytes are written.
type onFirstWrite struct {
	*httptest.ResponseRecorder
	run func()
}

func (writer *onFirstWrite) Write(chunk []byte) (int, error) {
	if run := writer.run; run != nil {
		writer.run = nil
		run()
	}
	return writer.ResponseRecorder.Write(chunk)
}

// An export that cannot read on breaks the transfer off. It used to end as if
// it were whole, so a backup could lack most of its rows and nobody knew.
func TestAnExportThatFailsHalfwayIsCutOff(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastoreWithColumns(t, handler, "Backup", [2]string{"n", "number"})
	for index := range 101 { // one more than a page
		insertRow(t, handler, created.ID, map[string]any{"n": index})
	}
	writer := &onFirstWrite{ResponseRecorder: httptest.NewRecorder(), run: func() {
		request := httptest.NewRequest(http.MethodDelete, "/api/v1/datastores/"+created.ID, nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNoContent {
			t.Errorf("delete the table = %d (body: %s)", recorder.Code, recorder.Body)
		}
	}}
	defer func() {
		if cut := recover(); cut != http.ErrAbortHandler {
			t.Errorf("the export ended with %v, want the connection cut", cut)
		}
	}()
	handler.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows/export", nil))
}

// A client that leaves is not a failed export: nothing is cut or logged as one.
func TestAnExportItsClientLeavesEndsQuietly(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastoreWithColumns(t, handler, "Backup", [2]string{"n", "number"})
	for index := range 101 {
		insertRow(t, handler, created.ID, map[string]any{"n": index})
	}
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	writer := &onFirstWrite{ResponseRecorder: httptest.NewRecorder(), run: leave}
	handler.ServeHTTP(writer, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows/export", nil))
}
