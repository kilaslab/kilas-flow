//go:build tla

package runmemory

import (
	"context"
)

const tlaMB = 1 << 20

func tlaPool() *Pool {
	return New(32*tlaMB, true)
}

func tlaEmpty(pool *Pool) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.data != 0 || pool.saving != 0 || pool.read != 0 || pool.aside != 0 || len(pool.large) != 0 || len(pool.asking) != 0 || len(pool.savers) != 0 {
		panic("memory is held by nobody")
	}
}

func tlaRun(pool *Pool, done chan struct{}, first, second int64) {
	account := pool.Account()
	ctx := context.Background()
	if account.Take(ctx, Ask{Data: first}) == nil {
		_ = account.Take(ctx, Ask{Data: second})
	}
	account.Close()
	done <- struct{}{}
}

// Two runs grow until only one of them can go on.
//
//tla:model
func twoRunsGrow() {
	pool, done := tlaPool(), make(chan struct{})
	go tlaRun(pool, done, 12*tlaMB, 10*tlaMB)
	go tlaRun(pool, done, 12*tlaMB, 10*tlaMB)
	<-done
	<-done
	tlaEmpty(pool)
}

// A run saves while another one asks.
//
//tla:model
func saveBesideAsk() {
	pool, done := tlaPool(), make(chan struct{})
	go func() {
		account := pool.Account()
		if account.Take(context.Background(), Ask{Data: 14 * tlaMB, Save: 9 * tlaMB}) == nil {
			account.Save(9 * tlaMB)()
		}
		account.Close()
		done <- struct{}{}
	}()
	go tlaRun(pool, done, 12*tlaMB, 2*tlaMB)
	<-done
	<-done
	tlaEmpty(pool)
}

// Memory is taken and given back at the same time, around the point from which
// it is short.
//
//tla:model
func shortIsToldAsItIs() {
	var short shortage
	short.most.Store(100)
	short.taken.Store(90)
	done := make(chan struct{})
	go func() { short.take(20); done <- struct{}{} }()
	go func() { short.take(-20); done <- struct{}{} }()
	<-done
	<-done
	if short.is.Load() != (short.taken.Load() > 100) {
		panic("short says something else than what is taken")
	}
}
