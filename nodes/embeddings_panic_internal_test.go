package nodes

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A batch that panics does so on a goroutine of its own, where the node's guard
// cannot recover it. It is raised again on the node's.
func TestAPanicInOneBatchReachesTheNode(t *testing.T) {
	t.Parallel()
	defer func() {
		if value := recover(); value == nil || !strings.Contains(fmt.Sprint(value), "batch 3") {
			t.Errorf("recovered %v, want the batch's panic", value)
		}
	}()
	_, err := inParallel(context.Background(), 5, 2, func(_ context.Context, index int) (int, error) {
		if index == 3 {
			panic("batch 3")
		}
		return index, nil
	})
	t.Errorf("inParallel() error = %v, want the panic", err)
}
