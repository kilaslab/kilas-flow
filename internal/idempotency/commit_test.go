package idempotency_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/atcommit"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
)

// workTable is what the work of these tests writes to, by its idempotent
// request's name.
func workTable(t *testing.T, db *database.DB) (store func(ctx context.Context, name string) error, count func(name string) int64) {
	t.Helper()
	if err := db.Exec("CREATE TABLE IF NOT EXISTS drv_idem_work (name varchar(64) NOT NULL)").Error; err != nil {
		t.Fatalf("create the work table: %v", err)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM drv_idem_work") })
	store = func(ctx context.Context, name string) error {
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("INSERT INTO drv_idem_work (name) VALUES (?)", name).Error; err != nil {
				return err
			}
			return atcommit.Run(ctx, tx, name)
		})
	}
	count = func(name string) int64 {
		t.Helper()
		var rows int64
		if err := db.Raw("SELECT count(*) FROM drv_idem_work WHERE name = ?", name).Scan(&rows).Error; err != nil {
			t.Fatalf("count the work: %v", err)
		}
		return rows
	}
	return store, count
}

func workRequest() idempotency.Request {
	request := runRequest(map[string]any{"input": "hello"})
	request.Outcome = func(made any) (idempotency.Response, bool) {
		name, ok := made.(string)
		return createdResponse(name), ok
	}
	return request
}

// A panic stands in for anything that ends the request after its work was
// stored: what the transaction recorded is what the retry gets.
func TestWorkThatWasStoredIsReplayedHoweverItsRequestEnded(t *testing.T) {
	openDrivers(t, func(t *testing.T, open func() *database.DB) {
		db := open()
		store, count := workTable(t, db)
		service := newService(t, db, idempotency.Options{})
		tenant, key := idemTenant("stored"), idemKey("stored")
		do := func(end func() error) (result idempotency.Result, err error) {
			defer func() {
				if recover() != nil {
					err = errors.New("the request panicked")
				}
			}()
			return service.Do(context.Background(), tenant, key, workRequest(), func(ctx context.Context) (idempotency.Response, error) {
				if err := store(ctx, key); err != nil {
					return idempotency.Response{}, err
				}
				return createdResponse(key), end()
			})
		}
		if _, err := do(func() error { panic("after the commit") }); err == nil {
			t.Fatal("Do() = nil error from a request that panicked")
		}
		result, err := do(func() error { return nil })
		if err != nil || !result.Replayed {
			t.Fatalf("Do(retry) = %+v, %v, want a replay", result, err)
		}
		var body map[string]string
		if decodeOutcome(t, result.Outcome, &body); body["id"] != key || result.Outcome.Status != 201 {
			t.Errorf("the replay = %d %v", result.Outcome.Status, body)
		}
		if ran := count(key); ran != 1 {
			t.Errorf("the work was stored %d times", ran)
		}
	})
}

// A request that stands still past its lease loses the key to a retry. Its
// work comes too late, and is undone.
func TestWorkWhoseClaimWasLostIsUndone(t *testing.T) {
	openDrivers(t, func(t *testing.T, open func() *database.DB) {
		db := open()
		store, count := workTable(t, db)
		clock := newTestClock(anchor())
		service := newService(t, db, idempotency.Options{Now: clock.Now})
		tenant, key := idemTenant("lost"), idemKey("lost")
		work := func(ctx context.Context) (idempotency.Response, error) {
			return createdResponse(key), store(ctx, key)
		}
		_, err := service.Do(context.Background(), tenant, key, workRequest(), func(ctx context.Context) (idempotency.Response, error) {
			clock.Advance(3 * time.Minute)
			if retry, err := service.Do(context.Background(), tenant, key, workRequest(), work); err != nil || retry.Replayed {
				t.Errorf("Do(retry after the lease) = %+v, %v, want it to run", retry, err)
			}
			return work(ctx)
		})
		var inFlight *idempotency.InFlightError
		if !errors.As(err, &inFlight) {
			t.Errorf("Do(the slow request) error = %v, want it told to retry", err)
		}
		if ran := count(key); ran != 1 {
			t.Errorf("the work was stored %d times", ran)
		}
		if result, err := service.Do(context.Background(), tenant, key, workRequest(), work); err != nil || !result.Replayed {
			t.Errorf("Do(once more) = %+v, %v, want the retry's answer", result, err)
		}
	})
}
