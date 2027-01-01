package engine

import (
	"context"
	"fmt"
	"time"
)

// runLimit is the time a run was given, and where that time came from, so a run
// that ran out of it can say which limit ended it and where to raise it. Every
// limit used to read as the client's "context deadline exceeded", which named
// neither the limit nor the setting behind it.
type runLimit struct {
	most time.Duration
	// byDefault is the deployment's execution.default_timeout, for a workflow
	// that names no time of its own.
	byDefault bool
	// capped is a workflow's own time cut down to the deployment's maximum.
	capped bool
}

type runLimitKey struct{}

func withRunLimit(ctx context.Context, limit runLimit) context.Context {
	return context.WithValue(ctx, runLimitKey{}, limit)
}

// limitError is a step's failure after a limit ended it. It wraps the failure,
// so errors.Is still finds context.DeadlineExceeded in it.
type limitError struct {
	limit string
	err   error
}

func (failure *limitError) Error() string {
	return failure.limit + ": " + failure.err.Error()
}

func (failure *limitError) Unwrap() error { return failure.err }

// stepTimedOut says that the step's own Timeout setting ended it.
func stepTimedOut(timeout time.Duration, err error) error {
	return &limitError{err: err, limit: fmt.Sprintf(
		"the step took longer than its Timeout of %s; raise Timeout in the step's settings", timeout)}
}

// runTimedOut says which run limit ended the step: the workflow's own, the
// deployment's maximum, or the deployment's default for a workflow without one.
func runTimedOut(ctx context.Context, err error) error {
	limit, found := ctx.Value(runLimitKey{}).(runLimit)
	if !found {
		return &limitError{err: err, limit: "the run took longer than its execution timeout"}
	}
	var message string
	switch {
	case limit.byDefault:
		message = fmt.Sprintf("the run took longer than the server's default of %s; set a longer Timeout in the workflow's settings", limit.most)
	case limit.capped:
		message = fmt.Sprintf("the run took longer than %s, the most this server allows (execution.max_timeout)", limit.most)
	default:
		message = fmt.Sprintf("the run took longer than the workflow's Timeout of %s; raise it in the workflow's settings", limit.most)
	}
	return &limitError{err: err, limit: message}
}
