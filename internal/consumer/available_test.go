package consumer_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// ownLists are workspaces' own settings of which nodes they may use.
type ownLists struct {
	mu     sync.Mutex
	denied map[string][]string
}

func (lists *ownLists) TenantAvailability(tenantID string) (node.TenantAvailability, error) {
	lists.mu.Lock()
	defer lists.mu.Unlock()
	return node.TenantAvailability{Deny: lists.denied[tenantID]}, nil
}

func (lists *ownLists) deny(tenantID string, types ...string) {
	lists.mu.Lock()
	defer lists.mu.Unlock()
	lists.denied[tenantID] = types
}

// The run of a trigger its workspace may not use fails when a worker claims
// it, so its messages were taken off the queue for nothing.
func TestATriggerThatIsNotAvailableIsNotConsumedFor(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		lists := &ownLists{denied: map[string][]string{}}
		fixture.Catalogue.SetTenantAvailabilitySource(lists)
		broker := newMemoryBroker()
		other := repository.TenantScope{ID: "globex"}
		// More than one look takes, all older than the other workspace's.
		credential := fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID
		fixture.Publish(fixture.Tenant, "", trigger("in", "orders", credential))
		for number := range 120 {
			fixture.Publish(fixture.Tenant, "", trigger("in", "more"+strconv.Itoa(number), credential))
		}
		lists.deny(fixture.Tenant.ID, consumedType)
		fixture.Publish(other, "", trigger("in", "others", fixture.Credential(other, rabbitCredential("b")).ID))
		fixture.Start(broker.handlers(), func(options *consumer.Options) {
			options.Available, options.PerTenant = fixture.Catalogue.VisibleTo, 200
		})
		fixture.WaitFor("the workspace that may to consume", func() bool { return broker.consumers("others") == 1 })
		time.Sleep(200 * time.Millisecond)
		if got := broker.allConsumers(); got != 1 {
			t.Errorf("%d consumers, want none for the workspace that may not", got)
		}

		lists.deny(fixture.Tenant.ID)
		fixture.WaitFor("it to consume once it may", func() bool { return broker.consumers("orders") == 1 && broker.allConsumers() == 122 })
		lists.deny(fixture.Tenant.ID, consumedType)
		fixture.WaitFor("it to stop again", func() bool { return broker.allConsumers() == 1 })
		broker.publish("orders", consumer.Message{JSON: map[string]any{"content": "kept"}})
		time.Sleep(200 * time.Millisecond)
		if acked, runs := broker.acknowledged(), fixture.Runs(fixture.Tenant); len(acked) != 0 || len(runs) != 0 {
			t.Errorf("%v were acknowledged and %d runs stored for a workspace that may not", acked, len(runs))
		}
		if log := fixture.Log.String(); strings.Count(log, "not available to its workspace") != 121 {
			t.Errorf("%d triggers said why they stopped, want each once", strings.Count(log, "not available to its workspace"))
		}
	})
}
