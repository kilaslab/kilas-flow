package repository_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func answerStore(t *testing.T, db *database.DB, tenants ...string) *repository.GORMEndpointAnswerStore {
	t.Helper()
	clean := func() {
		for _, tenant := range tenants {
			db.Exec("DELETE FROM endpoint_answers WHERE tenant_id = ?", tenant)
		}
	}
	clean()
	t.Cleanup(clean)
	return repository.NewEndpointAnswerStore(db.DB)
}

func answerKey(name string) string { return name + strings.Repeat("0", 64-len(name)) }

// A key is one request's from its claim on, an answer is written once and by
// its own run, and neither is another tenant's to see or to change.
func TestAnEndpointAnswerBelongsToItsRunAndTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		const mine, theirs = "drv-answers", "drv-answers-other"
		store := answerStore(t, db, mine, theirs)
		key, request := answerKey("a"), answerKey("r")

		if _, err := store.Find(ctx, mine, key); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("Find() of a new key = %v, want not found", err)
		}
		if claimed, err := store.Claim(ctx, mine, key, request, "", "exec_1", time.Minute); err != nil || !claimed {
			t.Fatalf("Claim() = %v, %v", claimed, err)
		}
		for name, tenant := range map[string]string{"again": mine, "by another tenant": theirs} {
			if claimed, err := store.Claim(ctx, tenant, key, request, "", "exec_2", time.Minute); err != nil || claimed {
				t.Errorf("Claim() %s = %v, %v, want it refused", name, claimed, err)
			}
		}
		held, err := store.Find(ctx, mine, key)
		if err != nil || !held.Pending || held.ExecutionID != "exec_1" || held.RequestHash != request || held.Status != 0 {
			t.Errorf("Find() of a claim = %+v, %v", held, err)
		}
		headers := http.Header{"Content-Type": {"application/json"}, "Set-Cookie": {"a=1", "b=2"}}
		keep := func(tenant, execution string, body string) bool {
			t.Helper()
			kept, err := store.Keep(ctx, tenant, key, execution, 201, headers, []byte(body), time.Hour)
			if err != nil {
				t.Fatalf("Keep() error = %v", err)
			}
			return kept
		}
		if keep(mine, "exec_1", "early") {
			t.Error("a run that is not stored yet has an answer")
		}
		if err := db.Exec("UPDATE endpoint_answers SET execution_id = 'exec_1' WHERE key_hash = ?", key).Error; err != nil {
			t.Fatal(err)
		}
		if keep(theirs, "exec_1", "theirs") || keep(mine, "exec_2", "another run's") {
			t.Error("somebody else's answer was kept")
		}
		if err := store.Release(ctx, mine, key, "exec_1"); err != nil {
			t.Fatal(err)
		}
		body := "\x00\xff{}"
		if !keep(mine, "exec_1", body) || keep(mine, "exec_1", "second") {
			t.Error("the answer was not kept once")
		}
		held, err = store.Find(ctx, mine, key)
		if err != nil || held.Pending || held.Status != 201 || string(held.Body) != body || !reflect.DeepEqual(held.Headers, headers) {
			t.Errorf("Find() = %+v, %v, want the answer as it was written", held, err)
		}
		if _, err := store.Find(ctx, theirs, key); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Find() by another tenant = %v, want not found", err)
		}
		for name, try := range map[string]func() error{
			"Find":    func() error { _, err := store.Find(ctx, "", key); return err },
			"Claim":   func() error { _, err := store.Claim(ctx, "", key, request, "", "exec_3", time.Minute); return err },
			"Release": func() error { return store.Release(ctx, "", key, "exec_1") },
			"Keep":    func() error { _, err := store.Keep(ctx, "", key, "exec_1", 200, nil, nil, time.Hour); return err },
		} {
			if err := try(); !errors.Is(err, repository.ErrTenantRequired) {
				t.Errorf("%s() without a tenant = %v", name, err)
			}
		}
	})
}

func TestAnEndpointAnswerIsClaimedOnceAndSweptWhenItsTimeIsOver(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		const tenant = "drv-answers"
		store := answerStore(t, db, tenant)
		var winners atomic.Int64
		var claims sync.WaitGroup
		for index := range 16 {
			claims.Go(func() {
				claimed, err := store.Claim(ctx, tenant, answerKey("race"), answerKey("r"), "", "exec_"+string(rune('a'+index)), time.Minute)
				if err != nil {
					t.Errorf("Claim() error = %v", err)
				}
				if claimed {
					winners.Add(1)
				}
			})
		}
		claims.Wait()
		if winners.Load() != 1 {
			t.Errorf("%d requests have the key, want 1", winners.Load())
		}
		for _, name := range []string{"x", "y", "z"} {
			if claimed, err := store.Claim(ctx, tenant, answerKey(name), answerKey("r"), "", "exec_"+name, -time.Second); err != nil || !claimed {
				t.Fatalf("Claim(%s) = %v, %v", name, claimed, err)
			}
		}
		if _, err := store.Find(ctx, tenant, answerKey("x")); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Find() of an expired key = %v, want not found", err)
		}
		if claimed, err := store.Claim(ctx, tenant, answerKey("x"), answerKey("r"), "", "exec_new", time.Minute); err != nil || !claimed {
			t.Errorf("Claim() of an expired key = %v, %v, want it", claimed, err)
		}
		if swept, err := store.PruneExpired(ctx, time.Now(), 1); err != nil || swept < 2 {
			t.Errorf("PruneExpired() = %d, %v, want the two that are over", swept, err)
		}
		for name, there := range map[string]bool{"race": true, "x": true, "y": false, "z": false} {
			var rows int64
			if err := db.Raw("SELECT COUNT(*) FROM endpoint_answers WHERE key_hash = ?", answerKey(name)).Scan(&rows).Error; err != nil || (rows == 1) != there {
				t.Errorf("after the sweep %s has %d rows (%v)", name, rows, err)
			}
		}
	})
}
