package events_test

import (
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/events"
)

// A run's events come from more than one goroutine: the step that answers a
// webhook publishes beside the one that reports the steps. Whoever reads has to
// get them in the order of their IDs all the same, because a client that comes
// back asks for what follows the last ID it saw.
func TestEventsPublishedAtOnceArriveInTheOrderOfTheirIDs(t *testing.T) {
	const publishers, each = 4, 200
	for round := range 50 {
		broker := events.NewBroker(events.BrokerOptions{SubscriberQueue: publishers * each})
		reader := broker.Subscribe("tenant", "run", 0)
		begin := make(chan struct{})
		var published sync.WaitGroup
		for range publishers {
			published.Go(func() {
				<-begin
				for range each {
					broker.Publish(events.Event{TenantID: "tenant", ExecutionID: "run", Type: events.NodeStarted})
				}
			})
		}
		close(begin)
		for want := uint64(1); want <= publishers*each; want++ {
			if event := <-reader.Events(); event.ID != want {
				t.Fatalf("round %d: event %d arrived when %d was next", round, event.ID, want)
			}
		}
		published.Wait()
		reader.Close()
	}
}
