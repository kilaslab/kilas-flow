//go:build tla

package engine

import (
	"context"
	"log/slog"
	"sync"
)

// Two runs tell the other processes something while the server stops: once wait is
// back, all that was told before it has been sent, and each only once.
//
//tla:model
func noticesAreSentBeforeTheEnd() {
	var mu sync.Mutex
	sent, done := 0, make(chan struct{})
	service := &Service{log: slog.New(slog.DiscardHandler), relaySend: func(_ string, payloads []string) error {
		mu.Lock()
		defer mu.Unlock()
		sent += len(payloads)
		return nil
	}}
	go func() {
		if service.relay.add([]string{"step"}, false) {
			service.relayEvents()
		}
		done <- struct{}{}
	}()
	if service.relay.add([]string{"end"}, true) {
		go func() {
			service.relayEvents()
			done <- struct{}{}
		}()
	} else {
		go func() { done <- struct{}{} }()
	}
	service.relay.wait(context.Background())
	mu.Lock()
	if sent < 1 {
		panic("the end of a run was not told")
	}
	mu.Unlock()
	<-done
	<-done
	if sent != 2 || service.relay.sending {
		panic("a notice is left")
	}
}
