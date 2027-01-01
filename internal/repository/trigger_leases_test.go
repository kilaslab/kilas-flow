package repository_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// One process of many on a PostgreSQL database has a trigger's lease. A SQLite file
// has one process, and no lease that it would wait for after a crash.
func TestATriggerIsLeasedToOneOwner(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, shared := t.Context(), db.DB.Name() == "postgres"
		store := repository.NewWorkflowStore(db.DB)
		prefix := fmt.Sprintf("lease-%d-", time.Now().UnixNano())
		trigger := func(name string) repository.WebhookBinding {
			return repository.WebhookBinding{TenantID: "drv-leases", Route: prefix + name}
		}
		lease := func(owner string, length time.Duration, names ...string) map[string]bool {
			t.Helper()
			var triggers []repository.WebhookBinding
			for _, name := range names {
				triggers = append(triggers, trigger(name))
			}
			held, err := store.LeaseTriggers(ctx, owner, triggers, length)
			if err != nil {
				t.Fatalf("LeaseTriggers() error = %v", err)
			}
			short := map[string]bool{}
			for _, name := range names {
				short[name] = held[prefix+name]
			}
			return short
		}
		t.Cleanup(func() {
			for _, owner := range []string{"first", "second"} {
				_ = store.ReleaseTriggers(context.Background(), owner, []string{prefix + "a", prefix + "b"})
			}
		})

		if held := lease("first", time.Minute, "a"); !held["a"] {
			t.Fatal("a free trigger was not leased")
		}
		if held := lease("second", time.Minute, "a", "b"); held["a"] == shared || !held["b"] {
			t.Errorf("the second owner has %v, want b, and a only with SQLite", held)
		}
		if held := lease("first", 20*time.Millisecond, "a", "b"); !held["a"] || held["b"] == shared {
			t.Errorf("the first owner has %v after renewing, want a, and b only with SQLite", held)
		}
		time.Sleep(40 * time.Millisecond)
		if held := lease("second", time.Minute, "a"); !held["a"] {
			t.Error("a lease that ran out was not taken over")
		}
		if held := lease("first", time.Minute, "a"); held["a"] == shared {
			t.Errorf("the first owner has %v, want none with PostgreSQL", held)
		}
		// Only the owner gives a lease back.
		if err := store.ReleaseTriggers(ctx, "first", []string{prefix + "a"}); err != nil {
			t.Fatal(err)
		}
		if held := lease("first", time.Minute, "a"); held["a"] == shared {
			t.Error("a lease was given back by somebody else")
		}
		if err := store.ReleaseTriggers(ctx, "second", []string{prefix + "a"}); err != nil {
			t.Fatal(err)
		}
		if held := lease("first", time.Minute, "a"); !held["a"] {
			t.Error("a lease that was given back was not free")
		}
		if _, err := store.LeaseTriggers(ctx, "first", []repository.WebhookBinding{{Route: prefix + "c"}}, time.Minute); err == nil {
			t.Error("a trigger of no tenant was leased")
		}
	})
}

// However many processes ask at once, each trigger has one owner, and many triggers
// in one question are in no process's way.
func TestProcessesThatLeaseAtOnceShareNoTrigger(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		if db.DB.Name() != "postgres" {
			t.Skip("a SQLite file has one process")
		}
		store := repository.NewWorkflowStore(db.DB)
		prefix := fmt.Sprintf("lease-%d-", time.Now().UnixNano())
		triggers := make([]repository.WebhookBinding, 1200)
		routes := make([]string, len(triggers))
		for index := range triggers {
			routes[index] = fmt.Sprint(prefix, index)
			triggers[index] = repository.WebhookBinding{TenantID: "drv-leases", Route: routes[index]}
		}
		owners := []string{"one", "two", "three", "four"}
		t.Cleanup(func() {
			for _, owner := range owners {
				if err := store.ReleaseTriggers(context.Background(), owner, routes); err != nil {
					t.Error(err)
				}
			}
		})
		var owned atomic.Int64
		var group sync.WaitGroup
		for _, owner := range owners {
			group.Go(func() {
				var held map[string]bool
				for range 5 {
					var err error
					if held, err = store.LeaseTriggers(t.Context(), owner, triggers, time.Minute); err != nil {
						t.Errorf("LeaseTriggers() error = %v", err)
					}
				}
				owned.Add(int64(len(held)))
			})
		}
		group.Wait()
		if got := owned.Load(); got != int64(len(triggers)) {
			t.Errorf("%d leases of %d triggers", got, len(triggers))
		}
	})
}
