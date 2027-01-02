package nodes_test

import (
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/nodes"
)

func in(database *pollDatabase, state string) func() bool {
	return func() bool {
		states := database.wasIn()
		return len(states) > 0 && states[len(states)-1] == state
	}
}

// A bot that is polled starts nothing when its token is refused, and nothing but the
// trigger's state says so.
func TestAPolledBotSaysHowItIsDoing(t *testing.T) {
	t.Parallel()
	var refusal atomic.Int32
	refusal.Store(http.StatusUnauthorized)
	policy, api := telegramAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if status := int(refusal.Load()); status != 0 && r.URL.Path != "/bot123:ABC/deleteWebhook" {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"ok":false,"description":"refused"}`))
			return
		}
		time.Sleep(time.Millisecond)
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	})
	database := newPollDatabase()
	pollers := nodes.NewTelegramPollers(t.Context(), policy, database).WithStore(database)
	trigger := telegramLifecycleContext(t, policy, api.URL, map[string]any{"delivery": "polling"})
	trigger.Binding.TenantID, trigger.Binding.WorkflowID = "tenant-a", "wf_1"
	trigger.Credentials = telegramCredential{baseURL: api.URL}
	database.publish(&trigger.Binding)
	if err := nodes.NewTelegramLifecycle(pollers).Create(t.Context(), trigger); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a refused token is not in the state", in(database, "login_refused"))
	refusal.Store(0)
	waitUntil(t, "a trigger that works again does not say so", in(database, "connected"))
	database.publish(nil)
	waitUntil(t, "the state outlived the trigger", in(database, "gone"))
	if want := []string{"starting", "login_refused", "connected", "gone"}; !slices.Equal(database.wasIn(), want) {
		t.Errorf("states = %v, want %v", database.wasIn(), want)
	}
}

// Two programs that ask for one bot end each other's calls, and each has some that
// are answered. The state does not go back and forth with them.
func TestABotThatTwoProgramsPollSaysSo(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	var shared atomic.Bool
	shared.Store(true)
	policy, api := telegramAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		if count := calls.Add(1); shared.Load() && count%2 == 0 {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Conflict: terminated by other getUpdates request"}`))
			return
		}
		time.Sleep(time.Millisecond)
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	})
	database := newPollDatabase()
	pollers := nodes.NewTelegramPollers(t.Context(), policy, database).WithStore(database).AloneForTest(5 * time.Second)
	trigger := telegramLifecycleContext(t, policy, api.URL, map[string]any{"delivery": "polling"})
	trigger.Binding.TenantID, trigger.Binding.WorkflowID = "tenant-a", "wf_1"
	trigger.Credentials = telegramCredential{baseURL: api.URL}
	database.publish(&trigger.Binding)
	if err := nodes.NewTelegramLifecycle(pollers).Create(t.Context(), trigger); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a shared bot is not in the state", in(database, "in_use"))
	before := len(database.wasIn())
	begun := calls.Load()
	waitUntil(t, "the trigger asks no more", func() bool { return calls.Load() >= begun+2 })
	if states := database.wasIn(); len(states) != before {
		t.Errorf("states = %v, want it to stay in_use", states)
	}
	shared.Store(false)
	waitUntil(t, "a bot that is its own again does not say so", in(database, "connected"))
}
