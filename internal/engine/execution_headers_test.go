package engine_test

import (
	"net/http"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
)

// TestExecutionHeadersOverrideWhatAPackSet pins the dry-run contract's one
// promise to a host: the test header says what the run is, whatever headers
// the pack itself tried to send.
func TestExecutionHeadersOverrideWhatAPackSet(t *testing.T) {
	t.Parallel()

	for _, test := range []bool{true, false} {
		header := http.Header{}
		header.Set(engine.HeaderExecutionTest, "false")
		header.Set(engine.HeaderExecutionID, "exec_forged")
		if test {
			header.Set(engine.HeaderExecutionTest, "false")
		} else {
			header.Set(engine.HeaderExecutionTest, "true")
		}
		engine.SetExecutionHeaders(header, engine.ExecutionContext{ID: "exec_1", Mode: "webhook", Test: test})

		want := "false"
		if test {
			want = "true"
		}
		if got := header.Get(engine.HeaderExecutionTest); got != want {
			t.Fatalf("test=%v: %s = %q, want %q", test, engine.HeaderExecutionTest, got, want)
		}
		if got := header.Get(engine.HeaderExecutionID); got != "exec_1" {
			t.Fatalf("%s = %q, want exec_1", engine.HeaderExecutionID, got)
		}
		if got := header.Get(engine.HeaderExecutionMode); got != "webhook" {
			t.Fatalf("%s = %q, want webhook", engine.HeaderExecutionMode, got)
		}
		if values := header.Values(engine.HeaderExecutionTest); len(values) != 1 {
			t.Fatalf("%s carries %d values, want 1", engine.HeaderExecutionTest, len(values))
		}
	}
}

// TestExecutionHeadersStayOffARequestWithNoExecution keeps a call made outside
// a run, such as a credential test, from claiming to be part of one.
func TestExecutionHeadersStayOffARequestWithNoExecution(t *testing.T) {
	t.Parallel()

	header := http.Header{}
	engine.SetExecutionHeaders(header, engine.ExecutionContext{})
	if len(header) != 0 {
		t.Fatalf("headers = %v, want none", header)
	}
}
