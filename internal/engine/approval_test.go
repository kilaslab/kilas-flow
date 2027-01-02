package engine_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
)

func TestSuspendErrorNeverCarriesTheToken(t *testing.T) {
	t.Parallel()

	suspend := &engine.SuspendError{Ticket: &engine.WaitTicket{Token: "the-token", NodeID: "Approve"}}
	if message := suspend.Error(); strings.Contains(message, "the-token") || !strings.Contains(message, "Approve") {
		t.Fatalf("the suspend signal says %q, want the node and never the token; executor errors land in records and logs", message)
	}
}
