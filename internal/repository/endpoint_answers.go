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
	// RequestHash is what a request with the same key is compared by.
	RequestHash string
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

// Find returns what key holds, or ErrNotFound when it is free: never used, or
// expired, whether or not the sweep has come by.
func (store *GORMEndpointAnswerStore) Find(ctx context.Context, tenantID, key string) (EndpointAnswer, error) {
	if tenantID == "" {
		return EndpointAnswer{}, ErrTenantRequired
	}
	var row endpointAnswerModel
	result := store.db.WithContext(ctx).
		Where("key_hash = ? AND tenant_id = ? AND expires_at > ?", key, tenantID, time.Now().UTC()).
		Limit(1).Find(&row)
	if result.Error != nil {
		return EndpointAnswer{}, fmt.Errorf("read endpoint answer: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return EndpointAnswer{}, fmt.Errorf("%w: endpoint answer", ErrNotFound)
	}
	answer := EndpointAnswer{RequestHash: row.RequestHash, Status: row.StatusCode, Body: row.Body}
	answer.ExecutionID, answer.Pending = DeliveryExecution(row.ExecutionID)
	if len(row.Headers) > 0 {
		if err := json.Unmarshal(row.Headers, &answer.Headers); err != nil {
			return EndpointAnswer{}, fmt.Errorf("read endpoint answer: %w", err)
		}
	}
	return answer, nil
}

// Claim takes key for a request that will start the run executionID, and
// reports false when another request has it. The claim stands for lease, which
// has to outlast the time the run takes to be queued: QueueClaimed refuses a
// run whose claim is gone, so one that expired too early costs another try and
// never a second run.
func (store *GORMEndpointAnswerStore) Claim(ctx context.Context, tenantID, key, requestHash, executionID string, lease time.Duration) (bool, error) {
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
		KeyHash: key, TenantID: tenantID, RequestHash: requestHash, ExecutionID: PendingDelivery(executionID),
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
// per statement, and returns how many went.
func (store *GORMEndpointAnswerStore) PruneExpired(ctx context.Context, now time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	cutoff := now.UTC()
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var keys []string
		if err := store.db.WithContext(ctx).Model(&endpointAnswerModel{}).
			Where("expires_at <= ?", cutoff).
			Order("expires_at ASC").
			Limit(batch).
			Pluck("key_hash", &keys).Error; err != nil {
			return total, fmt.Errorf("read expired endpoint answers: %w", err)
		}
		if len(keys) == 0 {
			return total, nil
		}
		// The expiry is asked again: a key may have been taken anew.
		result := store.db.WithContext(ctx).
			Where("key_hash IN ? AND expires_at <= ?", keys, cutoff).
			Delete(&endpointAnswerModel{})
		if result.Error != nil {
			return total, fmt.Errorf("delete expired endpoint answers: %w", result.Error)
		}
		total += result.RowsAffected
		if len(keys) < batch {
			return total, nil
		}
	}
}
