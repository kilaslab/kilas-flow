//go:build tla

package consumer

import "context"

// Three messages of two workspaces want more than there is, and one gives up.
//
//tla:model
func budgetGivesEachItsTurn() {
	budget := NewBudget(8) // 2 for one workspace
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	take := func(ctx context.Context, tenant string, bytes int64) {
		if release, err := budget.Acquire(ctx, tenant, bytes); err == nil {
			release()
			release()
		}
		done <- struct{}{}
	}
	go take(context.Background(), "a", 2)
	go take(ctx, "a", 1)
	go take(context.Background(), "a", 2)
	cancel()
	for range 3 {
		<-done
	}
	if budget.used != 0 || len(budget.tenants) != 0 || len(budget.waiting) != 0 {
		panic("bytes are held by nobody")
	}
}
