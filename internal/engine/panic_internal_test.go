package engine

import (
	"context"
	"log/slog"
	"testing"
)

// The sweep of waits runs on a timer's goroutine, where a panic would end the
// process. This service has no store, so asking it for the waits is one.
func TestAPanicInTheSweepOfWaitsIsKeptThere(t *testing.T) {
	(&Service{log: slog.New(slog.DiscardHandler)}).sweepWaits(context.Background())
}
