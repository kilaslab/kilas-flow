//go:build tla

package events

import "time"

// tlaThen spares the check a look at the clock, which could say anything.
var tlaThen = time.Unix(1, 0)

// A node answers the caller of a webhook while the run's steps are announced.
//
//tla:model
func twoPublishAtOnce() {
	broker := NewBroker(BrokerOptions{SubscriberQueue: 2})
	broker.sweeping = true
	reader := broker.Subscribe("t", "e", 0)
	done := make(chan struct{})
	for range 2 {
		go func() {
			broker.Publish(Event{TenantID: "t", ExecutionID: "e", Type: NodeStarted, At: tlaThen})
			done <- struct{}{}
		}()
	}
	<-done
	<-done
	first, second := <-reader.Events(), <-reader.Events()
	if first.ID > second.ID {
		panic("events arrive in another order than their IDs")
	}
}

// A reader leaves while the last events come.
//
//tla:model
func aReaderLeaves() {
	broker := NewBroker(BrokerOptions{SubscriberQueue: 1})
	broker.sweeping = true
	reader := broker.Subscribe("t", "e", 0)
	done := make(chan struct{})
	go func() {
		for range 3 {
			broker.Publish(Event{TenantID: "t", ExecutionID: "e", Type: NodeStarted, At: tlaThen})
		}
		done <- struct{}{}
	}()
	<-reader.Events()
	reader.Close()
	<-done
	for range reader.Events() {
	}
}
