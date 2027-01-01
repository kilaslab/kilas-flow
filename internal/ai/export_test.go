package ai

import (
	"context"
	"time"
)

// SkipRetryWaitsForTest retries at once until the returned function restores
// the pacing. Only for a test that is not parallel.
func SkipRetryWaitsForTest() (restore func()) {
	wait := waitBeforeRetry
	waitBeforeRetry = func(context.Context, time.Duration) error { return nil }
	return func() { waitBeforeRetry = wait }
}
