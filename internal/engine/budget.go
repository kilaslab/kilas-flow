package engine

import (
	"context"
	"slices"
	"sync"
	"time"
)

// withBudget is context.WithTimeout for a run, and limit for a part of it. The time does
// not go on while the run waits for its place after a service answered: it would have
// waited in the queue instead, had it kept the place, and there nothing counts.
func withBudget(parent context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	place, _ := parent.Value(runPlaceKey{}).(*runPlace)
	return place.limit(parent, most)
}

func (place *runPlace) limit(parent context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	if place == nil || place.slots.maxOut == 0 || parent.Err() != nil {
		return context.WithTimeout(parent, most)
	}
	budget := &runBudget{Context: parent, done: make(chan struct{}), until: time.Now().Add(most)}
	budget.mu.Lock()
	budget.timer = time.AfterFunc(most, func() { budget.end(context.DeadlineExceeded, true) })
	budget.mu.Unlock()
	leave := context.AfterFunc(parent, func() { budget.end(parent.Err(), false) })
	place.mu.Lock()
	place.budgets = append(place.budgets, budget)
	place.mu.Unlock()
	// Contexts made of one of the package's own cost less.
	ctx, cancel := context.WithCancel(budget)
	return ctx, func() {
		leave()
		cancel()
		budget.end(context.Canceled, false)
		place.mu.Lock()
		defer place.mu.Unlock()
		place.budgets = slices.DeleteFunc(place.budgets, func(other *runBudget) bool { return other == budget })
	}
}

// runBudget is a context whose time can stand still.
type runBudget struct {
	context.Context
	done  chan struct{}
	timer *time.Timer

	mu    sync.Mutex
	err   error
	until time.Time
	// still is since when the time stands still, if it does.
	still time.Time
	// after is what is to be done once the context is over.
	after []*func()
}

func (budget *runBudget) Done() <-chan struct{} { return budget.done }

func (budget *runBudget) Err() error {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	return budget.err
}

func (budget *runBudget) Deadline() (time.Time, bool) {
	budget.mu.Lock()
	until := budget.until
	budget.mu.Unlock()
	if sooner, ok := budget.Context.Deadline(); ok && sooner.Before(until) {
		return sooner, true
	}
	return until, true
}

// AfterFunc is what the context package looks for, so that it needs no goroutine to hear
// of the end.
func (budget *runBudget) AfterFunc(do func()) (stop func() bool) {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if budget.err != nil {
		go do()
		return func() bool { return false }
	}
	budget.after = append(budget.after, &do)
	return func() bool {
		budget.mu.Lock()
		defer budget.mu.Unlock()
		index := slices.Index(budget.after, &do)
		if index >= 0 {
			budget.after = slices.Delete(budget.after, index, index+1)
		}
		return index >= 0
	}
}

// end is called with why the context is over, and whether that is because of its timer,
// which may have gone off as the time was stopped.
func (budget *runBudget) end(why error, timer bool) {
	budget.mu.Lock()
	if budget.err != nil || timer && (!budget.still.IsZero() || time.Now().Before(budget.until)) {
		budget.mu.Unlock()
		return
	}
	budget.err = why
	after := budget.after
	budget.after = nil
	close(budget.done)
	budget.timer.Stop()
	budget.mu.Unlock()
	for _, do := range after {
		(*do)()
	}
}

// stand has the time stand still until goOn.
func (budget *runBudget) stand() {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if budget.err == nil && budget.still.IsZero() {
		budget.still = time.Now()
		budget.timer.Stop()
	}
}

func (budget *runBudget) goOn() {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if budget.err == nil && !budget.still.IsZero() {
		budget.until = budget.until.Add(time.Since(budget.still))
		budget.still = time.Time{}
		budget.timer.Reset(time.Until(budget.until))
	}
}
