package webhook

import (
	"context"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

type awaitedRunner struct {
	Runner
	told []string
}

func (runner *awaitedRunner) Awaited(tenant, run, workflow string, most time.Duration) func() {
	runner.told = append(runner.told, fmt.Sprint(tenant, " ", run, " ", workflow, " ", most))
	return func() { runner.told = append(runner.told, "left") }
}

// Whoever waits for a queued run says so, and says when that is over.
func TestTheRunnerHearsOfARequestThatWaits(t *testing.T) {
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	binding, record := repository.WebhookBinding{TenantID: "tenant", WorkflowID: "workflow"}, execution.Record{ID: "run"}
	for name, waits := range map[string]func(*Handler){
		"request": func(handler *Handler) {
			handler.awaitResponse(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil).WithContext(gone), binding, record)
		},
		"MCP tool": func(handler *Handler) { _, _, _ = handler.awaitMCPAnswer(gone, binding, record) },
	} {
		runner := &awaitedRunner{}
		waits(&Handler{runner: runner, limits: DefaultLimits()})
		if !slices.Equal(runner.told, []string{"tenant run workflow 30s", "left"}) {
			t.Errorf("%s: the runner heard %q", name, runner.told)
		}
	}
}
