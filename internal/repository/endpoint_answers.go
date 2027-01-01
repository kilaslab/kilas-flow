package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// endpointAnswerModel is one Idempotency-Key an API endpoint's caller sent,
// with the run it started and, once there is one, the answer the caller got.
//
// Body is what the workflow told its caller, unredacted: it may hold a token
// the run's record only shows as withheld. Nothing but the endpoint reads it.
type endpointAnswerModel struct {
	// KeyHash is a digest over the tenant, the endpoint, the caller and the
	// key, so two tenants never share a row.
	KeyHash     string `gorm:"primaryKey;not null;size:64"`
	TenantID    string `gorm:"not null;size:64;index:idx_endpoint_answers_tenant"`
	RequestHash string `gorm:"not null;size:64"`
	// CookiesHash is a digest over the request's cookies, on an endpoint that
	// does not know its callers.
	CookiesHash string `gorm:"not null;size:64"`
	// ExecutionID is the run, marked by PendingDelivery until it is stored.
	ExecutionID string `gorm:"not null;size:64"`
	// StatusCode is zero while no answer is kept.
	StatusCode int `gorm:"not null;default:0"`
	Headers    []byte
	Body       []byte
	CreatedAt  time.Time `gorm:"not null"`
	ExpiresAt  time.Time `gorm:"not null;index"`
}

func (endpointAnswerModel) TableName(namer schema.Namer) string {
	return namer.TableName("endpoint_answers")
}

// EndpointAnswer is what one key of an API endpoint holds.
type EndpointAnswer struct {
	// RequestHash is what a request with the same key is compared by, and
	// CookiesHash whether it may have the answer.
	RequestHash string
	CookiesHash string
	// ExecutionID is the run the key's first request started, and Pending says
	// that it is not stored yet.
	ExecutionID string
	Pending     bool
	// Status is zero while no answer is kept: the run has not answered, or its
	// answer was too large.
	Status  int
	Headers http.Header
	Body    []byte
}

// GORMEndpointAnswerStore keeps the answers of API endpoints by the key their
// request carried. It works like the delivery claims beside it (ClaimDelivery):
// a key is claimed for a run that does not exist yet, and QueueClaimed settles
// the claim in the transaction that stores the run.
type GORMEndpointAnswerStore struct {
	db *gorm.DB
}

// NewEndpointAnswerStore builds the store over an open database.
func NewEndpointAnswerStore(db *gorm.DB) *GORMEndpointAnswerStore {
	return &GORMEndpointAnswerStore{db: db}
}

// goingAnswerWindow is how much longer a key stands whose time is over while its
// run goes on, from when it is asked for or the sweep comes by.
const goingAnswerWindow = time.Hour

// going returns those of the runs executionIDs that have not ended. It reads
// them by their primary key, a batch at most, so that no plan has a reason to
// go through the runs.
func (store *GORMEndpointAnswerStore) going(ctx context.Context, executionIDs []string) ([]string, error) {
	var found []string
	err := store.db.WithContext(ctx).Model(&executionModel{}).
		Where("id IN ? AND status NOT IN ?", executionIDs, []string{
			string(execution.StatusSucceeded), string(execution.StatusFailed), string(execution.StatusCancelled),
		}).
		Pluck("id", &found).Error
	return found, err
}

// Find returns what key holds, or ErrNotFound when it is free: never used, or
// expired, whether or not the sweep has come by. A key does not expire while its
// run goes on, or a request sent again would start another beside it.
func (store *GORMEndpointAnswerStore) Find(ctx context.Context, tenantID, key string) (EndpointAnswer, error) {
	if tenantID == "" {
		return EndpointAnswer{}, ErrTenantRequired
	}
	var row endpointAnswerModel
	result := store.db.WithContext(ctx).
		Where("key_hash = ? AND tenant_id = ?", key, tenantID).
		Limit(1).Find(&row)
	if result.Error != nil {
		return EndpointAnswer{}, fmt.Errorf("read endpoint answer: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return EndpointAnswer{}, fmt.Errorf("%w: endpoint answer", ErrNotFound)
	}
	if now := time.Now().UTC(); !row.ExpiresAt.After(now) {
		going, err := store.going(ctx, []string{row.ExecutionID})
		if err != nil {
			return EndpointAnswer{}, fmt.Errorf("read the run of an expired endpoint answer: %w", err)
		}
		if len(going) == 0 {
			return EndpointAnswer{}, fmt.Errorf("%w: endpoint answer", ErrNotFound)
		}
		if err := store.extend(ctx, []string{key}, going, now); err != nil {
			return EndpointAnswer{}, err
		}
	}
	answer := EndpointAnswer{RequestHash: row.RequestHash, CookiesHash: row.CookiesHash, Status: row.StatusCode, Body: row.Body}
	answer.ExecutionID, answer.Pending = DeliveryExecution(row.ExecutionID)
	if len(row.Headers) > 0 {
		if err := json.Unmarshal(row.Headers, &answer.Headers); err != nil {
			return EndpointAnswer{}, fmt.Errorf("read endpoint answer: %w", err)
		}
	}
	return answer, nil
}

// extend has those of keys that expired by now, and whose run is one of going,
// stand for longer.
func (store *GORMEndpointAnswerStore) extend(ctx context.Context, keys, going []string, now time.Time) error {
	if err := store.db.WithContext(ctx).Model(&endpointAnswerModel{}).
		Where("key_hash IN ? AND execution_id IN ? AND expires_at <= ?", keys, going, now).
		Update("expires_at", now.Add(goingAnswerWindow)).Error; err != nil {
		return fmt.Errorf("extend endpoint answers: %w", err)
	}
	return nil
}

// Claim takes key for a request that will start the run executionID, and
// reports false when another request has it. An expired key is taken over, so
// Find has to have found it free: it is what knows whether its run goes on.
//
// The claim stands for lease, which has to outlast the time the run takes to be
// queued: QueueClaimed refuses a run whose claim is gone, so one that expired
// too early costs another try and never a second run.
func (store *GORMEndpointAnswerStore) Claim(ctx context.Context, tenantID, key, requestHash, cookiesHash, executionID string, lease time.Duration) (bool, error) {
	if tenantID == "" {
		return false, ErrTenantRequired
	}
	now := time.Now().UTC()
	if err := store.db.WithContext(ctx).
		Where("key_hash = ? AND tenant_id = ? AND expires_at <= ?", key, tenantID, now).
		Delete(&endpointAnswerModel{}).Error; err != nil {
		return false, fmt.Errorf("clear expired endpoint answer: %w", err)
	}
	created := store.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&endpointAnswerModel{
		KeyHash: key, TenantID: tenantID, RequestHash: requestHash, CookiesHash: cookiesHash, ExecutionID: PendingDelivery(executionID),
		CreatedAt: now, ExpiresAt: now.Add(lease),
	})
	if created.Error != nil {
		return false, fmt.Errorf("claim endpoint answer: %w", created.Error)
	}
	return created.RowsAffected == 1, nil
}

// Release gives up the claim of a run that was not queued. A claim that was
// settled, or is another request's by now, stays.
func (store *GORMEndpointAnswerStore) Release(ctx context.Context, tenantID, key, executionID string) error {
	if tenantID == "" {
		return ErrTenantRequired
	}
	return store.db.WithContext(ctx).
		Where("key_hash = ? AND tenant_id = ? AND execution_id = ?", key, tenantID, PendingDelivery(executionID)).
		Delete(&endpointAnswerModel{}).Error
}

// Keep stores what the run executionID answered, for window from now, and
// reports whether it did: an answer that is there already is not replaced, and
// a key that was purged or belongs to another run by now gets none.
func (store *GORMEndpointAnswerStore) Keep(ctx context.Context, tenantID, key, executionID string, status int, headers http.Header, body []byte, window time.Duration) (bool, error) {
	if tenantID == "" {
		return false, ErrTenantRequired
	}
	encoded, err := json.Marshal(headers)
	if err != nil {
		return false, fmt.Errorf("keep endpoint answer: %w", err)
	}
	kept := store.db.WithContext(ctx).Model(&endpointAnswerModel{}).
		Where("key_hash = ? AND tenant_id = ? AND execution_id = ? AND status_code = 0", key, tenantID, executionID).
		Updates(map[string]any{
			"status_code": status, "headers": encoded, "body": body, "expires_at": time.Now().UTC().Add(window),
		})
	if kept.Error != nil {
		return false, fmt.Errorf("keep endpoint answer: %w", kept.Error)
	}
	return kept.RowsAffected == 1, nil
}

// PruneExpired deletes the keys that expired before now, at most batch rows
// per statement, and returns how many went. The keys of runs that go on stay.
func (store *GORMEndpointAnswerStore) PruneExpired(ctx context.Context, now time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	cutoff := now.UTC()
	pace := newDataPace(store.db, batch)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		wanted := pace.batch
		var expired []struct{ KeyHash, ExecutionID string }
		if err := store.db.WithContext(ctx).Model(&endpointAnswerModel{}).
			Where("expires_at <= ?", cutoff).
			Order("expires_at ASC").
			Limit(wanted).
			Select("key_hash", "execution_id").
			Find(&expired).Error; err != nil {
			return total, fmt.Errorf("read expired endpoint answers: %w", err)
		}
		if len(expired) == 0 {
			return total, nil
		}
		keys, runs := make([]string, len(expired)), make([]string, len(expired))
		for index, row := range expired {
			keys[index], runs[index] = row.KeyHash, row.ExecutionID
		}
		going, err := store.going(ctx, runs)
		if err != nil {
			return total, fmt.Errorf("read the runs of expired endpoint answers: %w", err)
		}
		if len(going) > 0 {
			// They expire later now, so neither the delete below nor the next
			// batch meets them again.
			if err := store.extend(ctx, keys, going, cutoff); err != nil {
				return total, err
			}
		}
		began := time.Now()
		taken, err := readAhead(store.db.WithContext(ctx), answerData, keys)
		if err != nil {
			return total, fmt.Errorf("read expired endpoint answers: %w", err)
		}
		reading := time.Since(began)
		// The expiry is asked again: a key may have been taken anew.
		held, err := timed(store.db.WithContext(ctx), func(tx *gorm.DB) error {
			result := tx.Where("key_hash IN ? AND expires_at <= ?", keys[:taken], cutoff).Delete(&endpointAnswerModel{})
			total += result.RowsAffected
			return result.Error
		})
		if err != nil {
			return total, fmt.Errorf("delete expired endpoint answers: %w", err)
		}
		if taken == len(expired) && len(expired) < wanted {
			return total, nil
		}
		if err := rest(ctx, pace.after(taken, held, reading)); err != nil {
			return total, err
		}
	}
}
