package engine

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

type resultsKey struct{}

// withResults is the count of what a run's expressions make. A sub-workflow is
// run inside a node of its caller and shares the caller's.
func withResults(ctx context.Context) (context.Context, *expression.Results) {
	if results, ok := ctx.Value(resultsKey{}).(*expression.Results); ok {
		return ctx, results
	}
	results := &expression.Results{}
	return context.WithValue(ctx, resultsKey{}, results), results
}
