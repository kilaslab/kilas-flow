package consumer

import (
	"context"
	"slices"
	"sync"
)

const (
	// DefaultBudget is what the messages may take that this process has read
	// and not stored yet, over all triggers.
	DefaultBudget = 256 << 20
	// budgetShare is the part of a budget one workspace may have at most.
	budgetShare = 4
)

// Budget bounds how many bytes a process holds at once, and how many of them
// one workspace. It is asked before the bytes are read, by the size the broker
// announces, and answers in the order it was asked: whoever waits for a large
// message is not passed by a stream of small ones. A workspace that waits for
// its own share holds up nobody else.
//
// Bytes are held until their message is stored or given back to the broker, so
// a consumer must not ask while it keeps others from being stored, and has to
// give up a wait that lasts: see Acquire.
//
// A nil Budget has no end.
type Budget struct {
	total, share int64

	mu      sync.Mutex
	used    int64
	tenants map[string]int64
	waiting []*budgetWaiter
}

type budgetWaiter struct {
	tenantID string
	bytes    int64
	granted  bool
	ready    chan struct{}
}

// NewBudget makes one of so many bytes, at most a quarter of them for one
// workspace.
func NewBudget(total int64) *Budget {
	return &Budget{total: total, share: max(1, total/budgetShare), tenants: map[string]int64{}}
}

// Acquire waits until the workspace may hold so many more bytes, and returns
// what gives them back, which may be called more than once. It fails only when
// ctx ends first. More than the workspace's whole share counts as all of it, so
// that a message of any size gets its turn.
//
// The wait can be as long as other messages take to be stored. End ctx before
// the broker takes the silence for a lost connection.
func (budget *Budget) Acquire(ctx context.Context, tenantID string, bytes int64) (release func(), err error) {
	if budget == nil || bytes <= 0 {
		return func() {}, ctx.Err()
	}
	waiter := &budgetWaiter{tenantID: tenantID, bytes: min(bytes, budget.share), ready: make(chan struct{})}
	budget.mu.Lock()
	budget.waiting = append(budget.waiting, waiter)
	budget.grant()
	budget.mu.Unlock()
	select {
	case <-waiter.ready:
	case <-ctx.Done():
		budget.mu.Lock()
		defer budget.mu.Unlock()
		if waiter.granted {
			budget.put(waiter)
		} else {
			budget.waiting = slices.DeleteFunc(budget.waiting, func(other *budgetWaiter) bool { return other == waiter })
		}
		budget.grant()
		return nil, ctx.Err()
	}
	return sync.OnceFunc(func() {
		budget.mu.Lock()
		defer budget.mu.Unlock()
		budget.put(waiter)
		budget.grant()
	}), nil
}

// Held is how many bytes a workspace holds at the moment.
func (budget *Budget) Held(tenantID string) int64 {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	return budget.tenants[tenantID]
}

// put takes a waiter's bytes back. mu is held.
func (budget *Budget) put(waiter *budgetWaiter) {
	budget.used -= waiter.bytes
	if budget.tenants[waiter.tenantID] -= waiter.bytes; budget.tenants[waiter.tenantID] == 0 {
		delete(budget.tenants, waiter.tenantID)
	}
}

// grant gives everybody their bytes whose turn it is. mu is held.
func (budget *Budget) grant() {
	if len(budget.waiting) == 0 {
		return
	}
	// Workspaces whose share is used up. What they ask for later waits too.
	var full map[string]bool
	left := budget.waiting[:0]
	for index, waiter := range budget.waiting {
		if full[waiter.tenantID] || budget.tenants[waiter.tenantID]+waiter.bytes > budget.share {
			if full == nil {
				full = map[string]bool{}
			}
			full[waiter.tenantID] = true
			left = append(left, waiter)
			continue
		}
		if budget.used+waiter.bytes > budget.total {
			// The next one that anything is given back to.
			left = append(left, budget.waiting[index:]...)
			break
		}
		budget.used += waiter.bytes
		budget.tenants[waiter.tenantID] += waiter.bytes
		waiter.granted = true
		close(waiter.ready)
	}
	clear(budget.waiting[len(left):])
	budget.waiting = left
}
