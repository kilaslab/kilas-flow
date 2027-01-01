package engine

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

type runLimitKey struct{}

// runLimit is how long a run may take, with what its author can do about it. A
// sub-workflow's run is within its own and the one of the run that called it.
type runLimit struct {
	// ctx ends when the time is over.
	ctx  context.Context
	most time.Duration
	// highest is set when the server allows no more than that.
	highest bool
	// calls is set within a sub-workflow, whose caller's limit this is.
	calls bool
	// steps is set for the steps of a transaction, which have a limit of their own.
	steps bool
	outer *runLimit
}

// withRunLimit is withBudget for a whole run: a step that is ended by it can tell.
func withRunLimit(parent context.Context, most time.Duration, highest bool) (context.Context, context.CancelFunc) {
	ctx, cancel := withBudget(parent, most)
	outer, _ := parent.Value(runLimitKey{}).(*runLimit)
	return context.WithValue(ctx, runLimitKey{}, &runLimit{ctx: ctx, most: most, highest: highest, outer: outer}), cancel
}

// calledWithin marks the limit that ctx has as the caller's, for a sub-workflow.
func calledWithin(ctx context.Context) context.Context {
	outer, _ := ctx.Value(runLimitKey{}).(*runLimit)
	if outer == nil || outer.calls {
		return ctx
	}
	callers := *outer
	callers.calls = true
	return context.WithValue(ctx, runLimitKey{}, &callers)
}

// withStepsLimit notes on ctx, which ends after most, that it is for the steps of a transaction.
func withStepsLimit(ctx context.Context, most time.Duration) context.Context {
	outer, _ := ctx.Value(runLimitKey{}).(*runLimit)
	return context.WithValue(ctx, runLimitKey{}, &runLimit{ctx: ctx, most: most, steps: true, outer: outer})
}

// timeLimitError is what ended because its time was over. It reads as a sentence
// that says what to change, and not as Go's "context deadline exceeded".
type timeLimitError struct {
	message string
	code    string
	cause   error
}

func (failure *timeLimitError) Error() string { return failure.message }

func (failure *timeLimitError) Unwrap() error { return failure.cause }

// ItemMessage has an item of a step that goes on after a failure say the same.
func (failure *timeLimitError) ItemMessage() string { return failure.message }

// overRunLimit is the error of a run whose time is over, and cause itself for one
// that ended for another reason.
func overRunLimit(ctx context.Context, cause error) error {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return cause
	}
	var over *runLimit
	// The caller's limit ends the sub-workflow's too, so the outermost one is the reason.
	for limit, _ := ctx.Value(runLimitKey{}).(*runLimit); limit != nil; limit = limit.outer {
		if errors.Is(limit.ctx.Err(), context.DeadlineExceeded) {
			over = limit
		}
	}
	if over == nil {
		return cause
	}
	who, where := "The run", "in Workflow settings"
	if over.calls {
		who, where = "The workflow that called this one", "in the Workflow settings of that one"
	}
	message := fmt.Sprintf("%s took longer than its limit of %s. Raise Execution timeout %s.", who, inWords(over.most), where)
	switch {
	case over.steps:
		message = fmt.Sprintf("The steps of the transaction took longer than its limit of %s.", inWords(over.most))
	case over.highest:
		message = fmt.Sprintf("%s took longer than %s, the most that this server allows. Whoever runs the server can raise execution.max_timeout.", who, inWords(over.most))
	}
	return &timeLimitError{message: message + besides(cause), code: "execution.timeout", cause: cause}
}

// overStepLimit is the error of a step that had its own Timeout.
func overStepLimit(most time.Duration, cause error) error {
	return &timeLimitError{
		message: fmt.Sprintf("The node took longer than its Timeout of %s. Raise Timeout in the node's Settings.", inWords(most)) + besides(cause),
		code:    "node.timeout", cause: cause,
	}
}

// besides is what the step said itself, unless that is only that its time was over.
func besides(cause error) string {
	if errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, expression.ErrStopped) ||
		strings.Contains(cause.Error(), context.DeadlineExceeded.Error()) {
		return ""
	}
	return " The node ended with: " + cause.Error()
}

// overTime reports whether err ended a run because its own time was over, and not
// that of a workflow it called.
func overTime(err error) bool {
	var over, called *timeLimitError
	if !errors.As(err, &over) || over.code != "execution.timeout" {
		return false
	}
	var child *SubworkflowError
	return !errors.As(err, &child) || !errors.As(child.Err, &called) || called != over
}

// inWords writes a time as a person would: "2 minutes", "1 hour 30 minutes".
func inWords(most time.Duration) string {
	if most < time.Second {
		return strconv.FormatFloat(most.Seconds(), 'f', -1, 64) + " seconds"
	}
	parts := make([]string, 0, 3)
	for _, unit := range []struct {
		name string
		size time.Duration
	}{{"hour", time.Hour}, {"minute", time.Minute}} {
		if count := most / unit.size; count > 0 {
			parts = append(parts, amount(strconv.FormatInt(int64(count), 10), unit.name))
			most %= unit.size
		}
	}
	if most > 0 {
		parts = append(parts, amount(strconv.FormatFloat(most.Seconds(), 'f', -1, 64), "second"))
	}
	return strings.Join(parts, " ")
}

func amount(count, unit string) string {
	if count == "1" {
		return count + " " + unit
	}
	return count + " " + unit + "s"
}

// isHighest reports whether a workflow can't ask for more time than most.
func (service *Service) isHighest(most time.Duration) bool {
	return service.maxTimeout > 0 && most >= service.maxTimeout
}
