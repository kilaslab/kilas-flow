//go:build tla

package idleconn

import "context"

// Three runs share the one connection of a login, and one of them is cancelled
// while it waits. Patience can end at any moment here, so more than one may have a
// connection, and still every turn is handed on and the line goes away with the
// last run.
//
//tla:model
func aConnectionIsSharedInTurn() {
	gate, done := &Gate[string]{}, make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	for index := range 3 {
		go func() {
			own := context.Background()
			if index == 0 {
				own = ctx
			}
			gate.Enter(own, "login", 1)
			gate.mu.Lock()
			if gate.lines["login"].busy < 1 {
				panic("a run has a connection that nobody counted")
			}
			gate.mu.Unlock()
			gate.Leave("login")
			done <- struct{}{}
		}()
	}
	cancel()
	for range 3 {
		<-done
	}
	if len(gate.lines) != 0 {
		panic("a line is left that nobody stands in")
	}
}
