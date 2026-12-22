package routing

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// askAndWait makes the request of an operation that declares a wait, with the
// run's resume URL in it, and suspends the run until the service answers there.
//
// Everything that can refuse is checked before the request goes: a service that
// was asked something whose answer can never arrive is worse than a node that
// failed. The response itself is not kept. The node's output is the answer, and
// a run holds nothing between the two.
func (executor *Executor) askAndWait(
	ctx context.Context,
	ir workflow.IRNode,
	built plan,
	request engine.Request,
	parameters map[string]any,
	count int,
	evaluate func(any) (any, error),
) error {
	if request.FromAIArguments != nil {
		// A tool call answers its agent now; parking the agent's whole run on
		// somebody's answer is not something a tool can do.
		return fmt.Errorf("node %q: an operation that waits for an answer cannot run as an agent's tool", ir.Name)
	}
	if request.Execution.CalledWorkflow() {
		return engine.SuspendInCalledWorkflowError(request.Execution.WorkflowID, ir.ID)
	}
	if count > 1 {
		// The run has one resume URL, so it can wait for one answer at a time.
		return fmt.Errorf("node %q waits for one answer and was given %d items; put it in a Loop Over Items "+
			"with a batch size of 1 to ask for each in turn", ir.Name, count)
	}
	resumeURL := strings.TrimSpace(request.Execution.ResumeURL)
	if resumeURL == "" {
		return fmt.Errorf("node %q waits for an answer at this run's resume URL, which only a stored execution has", ir.Name)
	}
	if parsed, err := url.Parse(resumeURL); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("node %q: the resume URL %q is not a full http(s) URL, so the service could not answer; "+
			"set the server's public URL (server.public_url, KILASFLOW_SERVER_PUBLIC_URL)", ir.Name, resumeURL)
	}
	now := time.Now()
	if request.Now != nil {
		now = request.Now()
	}
	expiresAt, err := built.wait.deadline(now, evaluate)
	if err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}

	attempt := cloneRequest(built.request)
	if attempt.Body == nil {
		attempt.Body = map[string]any{}
	}
	setPath(attempt.Body, built.wait.ResumeURL, resumeURL, true)
	if _, err := executor.call(ctx, ir, attempt, built.files, request, parameters); err != nil {
		return err
	}
	return &engine.SuspendError{Mode: engine.WaitModeCallback, ExpiresAt: expiresAt}
}

// deadline is when the wait gives up. Zero, for a wait with no limit of its
// own, takes the engine's default.
func (wait *Wait) deadline(now time.Time, evaluate func(any) (any, error)) (time.Time, error) {
	if strings.TrimSpace(wait.Seconds) == "" {
		return time.Time{}, nil
	}
	value, err := evaluate(wait.Seconds)
	if err != nil {
		return time.Time{}, fmt.Errorf("wait seconds: %w", err)
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(stringOf(value)), 64)
	if err != nil || math.IsNaN(seconds) || seconds <= 0 {
		return time.Time{}, fmt.Errorf("the wait must be a number of seconds above zero, not %q", stringOf(value))
	}
	if seconds > engine.MaxWaitTTL.Seconds() {
		return time.Time{}, fmt.Errorf("a wait of %.0f seconds is longer than this server's limit of %s", seconds, engine.MaxWaitTTL)
	}
	return now.Add(time.Duration(seconds * float64(time.Second))), nil
}
