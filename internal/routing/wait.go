package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// askAndWait makes the request of an operation that declares a wait, with a
// resume URL in it, and suspends the run until the service answers there.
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
	step string,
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
		// A run waits in one place, for one answer at a time.
		return fmt.Errorf("node %q waits for one answer and was given %d items; put it in a Loop Over Items "+
			"with a batch size of 1 to ask for each in turn", ir.Name, count)
	}
	resumeURL, token, err := request.Execution.QuestionURL(step)
	if err != nil {
		return fmt.Errorf("node %q waits for an answer at a resume URL: %w", ir.Name, err)
	}
	if parsed, err := url.Parse(resumeURL); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("node %q: this server's resume URLs are not full http(s) URLs, so the service could not answer; "+
			"set the server's public URL (server.public_url, KILASFLOW_SERVER_PUBLIC_URL)", ir.Name)
	}
	limit, err := built.wait.limit(evaluate)
	if err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}

	attempt := cloneRequest(built.request)
	if attempt.Body == nil {
		attempt.Body = map[string]any{}
	}
	setPath(attempt.Body, built.wait.ResumeURL, resumeURL, true)
	// The key goes with the URL rather than the step alone. A run that starts
	// over after a crash asks with a new URL, and a service that took it for a
	// repeat would answer at the old one, where nobody waits any more.
	if step != "" {
		sum := sha256.Sum256([]byte(token))
		attempt.identify(hex.EncodeToString(sum[:16]))
	}
	response, err := executor.exchange(ctx, ir, executor.waitClient(), attempt, built.files, request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	// The status alone says whether the question was taken. Failing on a body
	// this node throws away would leave a question out with nobody waiting for
	// its answer, and a retry would ask it again.
	if response.StatusCode < 200 || response.StatusCode > 299 {
		contents, _, _ := executor.policy.ReadBody(response.Body)
		return refusedCall(ir, attempt, response.StatusCode, parameters, contents)
	}

	suspended := &engine.SuspendError{
		Mode:   engine.WaitModeCallback,
		Ticket: &engine.WaitTicket{Token: token, NodeID: ir.ID, Mode: engine.WaitModeCallback},
	}
	if limit > 0 {
		// Counted from now rather than from before the request, so a slow
		// service does not eat the time its user has.
		now := time.Now()
		if request.Now != nil {
			now = request.Now()
		}
		suspended.ExpiresAt = now.Add(limit)
	}
	return suspended
}

// waitClient is the node's client without redirects. Following one turns the
// POST into a GET of some other page, which answers 200 without having been
// asked anything.
func (executor *Executor) waitClient() *http.Client {
	client := *executor.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

// limit is how long the wait lasts. Zero, for a wait with no limit of its own,
// takes the engine's default.
func (wait *Wait) limit(evaluate func(any) (any, error)) (time.Duration, error) {
	if strings.TrimSpace(string(wait.Seconds)) == "" {
		return 0, nil
	}
	value, err := evaluate(string(wait.Seconds))
	if err != nil {
		return 0, fmt.Errorf("wait seconds: %w", err)
	}
	return waitLimit(stringOf(value))
}

// waitLimit reads a number of seconds a run may wait.
func waitLimit(text string) (time.Duration, error) {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(seconds) || seconds <= 0 {
		return 0, fmt.Errorf("the wait must be a number of seconds above zero, not %q", text)
	}
	if seconds > engine.MaxWaitTTL.Seconds() {
		return 0, fmt.Errorf("a wait of %.0f seconds is longer than this server's limit of %s", seconds, engine.MaxWaitTTL)
	}
	return time.Duration(seconds * float64(time.Second)), nil
}
