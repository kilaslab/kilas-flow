package repository

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// EndpointRequest is one request an API endpoint answered, as the endpoint
// request log keeps it.
//
// It says that a route was called and how that went, never what was sent: no
// body, header, query or path value is part of it. Pattern is the route's own
// (/v1/users/:id), so two callers asking for different ids are one route.
type EndpointRequest struct {
	ID                int64
	TenantID          string
	WorkflowID        string
	WorkflowVersionID string
	NodeID            string
	Method            string
	Pattern           string
	// Status is the HTTP status the caller got. 499 means the caller went away
	// before an answer was written, as nginx records it.
	Status     int
	DurationMS int64
	// KeyPrefix is the public prefix of the endpoint key the caller sent, when
	// the endpoint checks keys and the key was accepted.
	KeyPrefix string
	// ExecutionID is the run the request started, empty when it was answered
	// before one was queued (a refused key, a 400, a 429).
	ExecutionID string
	At          time.Time
}

// StatusClientClosed is the status recorded when the caller hung up before
// any answer was written.
const StatusClientClosed = 499

// EndpointRequestStats is what one route's requests in a window came to.
type EndpointRequestStats struct {
	Method       string
	Pattern      string
	WorkflowID   string
	NodeID       string
	Requests     int64
	ClientErrors int64
	ServerErrors int64
	// P50MS and P95MS are read from the newest requests when the window holds
	// more than the sample bound; Sampled on the result says when.
	P50MS  int64
	P95MS  int64
	LastAt time.Time
}

// EndpointRequestSummary is every route's stats over one window.
type EndpointRequestSummary struct {
	Since time.Time
	// Sampled is true when the latency figures were read from the newest
	// EndpointRequestSampleMax requests rather than all of them. The counts
	// are always exact.
	Sampled bool
	Items   []EndpointRequestStats
}

// EndpointRequestOutcome narrows a request listing to one kind of answer.
type EndpointRequestOutcome string

const (
	EndpointOutcomeAny         EndpointRequestOutcome = ""
	EndpointOutcomeSuccess     EndpointRequestOutcome = "success"
	EndpointOutcomeClientError EndpointRequestOutcome = "clientError"
	EndpointOutcomeServerError EndpointRequestOutcome = "serverError"
)

// EndpointRequestFilter selects requests to list, newest first.
type EndpointRequestFilter struct {
	Method  string
	Pattern string
	Outcome EndpointRequestOutcome
	// Before lists requests older than this id: pass the previous page's last.
	Before int64
	Limit  int
}

// Bounds on the log's reads.
const (
	// EndpointRequestPageMax is the most requests one listing returns.
	EndpointRequestPageMax = 100
	// EndpointRequestSampleMax bounds the durations read for percentiles, so a
	// busy week costs one bounded read rather than the whole log.
	EndpointRequestSampleMax = 20000
)

// EndpointRequestRepository is the endpoint request log.
type EndpointRequestRepository interface {
	RecordEndpointRequests(ctx context.Context, requests []EndpointRequest) error
	EndpointRequestStats(ctx context.Context, tenant TenantScope, since time.Time) (EndpointRequestSummary, error)
	EndpointRequests(ctx context.Context, tenant TenantScope, filter EndpointRequestFilter) ([]EndpointRequest, error)
	PruneEndpointRequests(ctx context.Context, before time.Time, batch int) (int64, error)
}

// GORMEndpointRequestStore keeps the log in the database.
type GORMEndpointRequestStore struct {
	db *gorm.DB
}

// NewEndpointRequestStore builds the store.
func NewEndpointRequestStore(db *gorm.DB) *GORMEndpointRequestStore {
	return &GORMEndpointRequestStore{db: db}
}

type endpointRequestModel struct {
	ID                int64     `gorm:"primaryKey;autoIncrement"`
	TenantID          string    `gorm:"not null;size:64;index:idx_endpoint_requests_tenant_time,priority:1"`
	WorkflowID        string    `gorm:"not null;size:64"`
	WorkflowVersionID string    `gorm:"not null;size:64;default:''"`
	NodeID            string    `gorm:"not null;size:64"`
	Method            string    `gorm:"not null;size:16"`
	Pattern           string    `gorm:"not null;size:255"`
	Status            int       `gorm:"not null"`
	DurationMS        int64     `gorm:"column:duration_ms;not null"`
	KeyPrefix         string    `gorm:"not null;size:32;default:''"`
	ExecutionID       string    `gorm:"not null;size:64;default:''"`
	At                time.Time `gorm:"column:requested_at;not null;index:idx_endpoint_requests_tenant_time,priority:2;index:idx_endpoint_requests_time"`
}

func (endpointRequestModel) TableName(namer schema.Namer) string {
	return namer.TableName("endpoint_requests")
}

// RecordEndpointRequests writes a batch of requests in one statement.
func (store *GORMEndpointRequestStore) RecordEndpointRequests(ctx context.Context, requests []EndpointRequest) error {
	if len(requests) == 0 {
		return nil
	}
	rows := make([]endpointRequestModel, 0, len(requests))
	for _, request := range requests {
		rows = append(rows, endpointRequestModel{
			// Every text value is clipped to its column: one row too long for
			// PostgreSQL would fail the whole batch, other workspaces' rows
			// included.
			TenantID: clipRunes(request.TenantID, 64), WorkflowID: clipRunes(request.WorkflowID, 64),
			WorkflowVersionID: clipRunes(request.WorkflowVersionID, 64), NodeID: clipRunes(request.NodeID, 64),
			Method: clipRunes(request.Method, 16), Pattern: clipRunes(request.Pattern, 255),
			Status: request.Status, DurationMS: max(request.DurationMS, 0), KeyPrefix: clipRunes(request.KeyPrefix, 32),
			ExecutionID: clipRunes(request.ExecutionID, 64), At: request.At.UTC(),
		})
	}
	if err := store.db.WithContext(ctx).CreateInBatches(rows, 200).Error; err != nil {
		return fmt.Errorf("record endpoint requests: %w", err)
	}
	return nil
}

type endpointRequestCount struct {
	Method       string
	Pattern      string
	Requests     int64
	ClientErrors int64
	ServerErrors int64
}

// EndpointRequestStats counts each route's requests since a time and reads
// their median and 95th percentile duration.
//
// A route is its method and pattern. When a route moved to another workflow
// inside the window, the row names the workflow that answered it last.
func (store *GORMEndpointRequestStore) EndpointRequestStats(ctx context.Context, tenant TenantScope, since time.Time) (EndpointRequestSummary, error) {
	since = since.UTC()
	summary := EndpointRequestSummary{Since: since, Items: []EndpointRequestStats{}}
	if err := tenant.validate(); err != nil {
		return summary, err
	}
	tenantID := tenant.ID

	var counts []endpointRequestCount
	err := store.db.WithContext(ctx).Model(&endpointRequestModel{}).
		Select("method, pattern, COUNT(*) AS requests, "+
			"SUM(CASE WHEN status >= 400 AND status < 500 THEN 1 ELSE 0 END) AS client_errors, "+
			"SUM(CASE WHEN status >= 500 THEN 1 ELSE 0 END) AS server_errors").
		Where("tenant_id = ? AND requested_at >= ?", tenantID, since).
		Group("method, pattern").
		Scan(&counts).Error
	if err != nil {
		return summary, fmt.Errorf("count endpoint requests: %w", err)
	}
	if len(counts) == 0 {
		return summary, nil
	}

	// The newest requests, enough for the percentiles and for each route's
	// last call and the workflow that answered it.
	var newest []endpointRequestModel
	err = store.db.WithContext(ctx).
		Select("id, method, pattern, workflow_id, node_id, duration_ms, requested_at").
		Where("tenant_id = ? AND requested_at >= ?", tenantID, since).
		Order("id DESC").Limit(EndpointRequestSampleMax + 1).
		Find(&newest).Error
	if err != nil {
		return summary, fmt.Errorf("read endpoint request durations: %w", err)
	}
	if len(newest) > EndpointRequestSampleMax {
		summary.Sampled = true
		newest = newest[:EndpointRequestSampleMax]
	}
	type routeKey struct{ method, pattern string }
	durations := map[routeKey][]int64{}
	latest := map[routeKey]endpointRequestModel{}
	for _, row := range newest {
		key := routeKey{row.Method, row.Pattern}
		durations[key] = append(durations[key], row.DurationMS)
		if _, seen := latest[key]; !seen {
			latest[key] = row
		}
	}

	for _, count := range counts {
		key := routeKey{count.Method, count.Pattern}
		stats := EndpointRequestStats{
			Method: count.Method, Pattern: count.Pattern,
			Requests: count.Requests, ClientErrors: count.ClientErrors, ServerErrors: count.ServerErrors,
		}
		if row, ok := latest[key]; ok {
			stats.WorkflowID, stats.NodeID, stats.LastAt = row.WorkflowID, row.NodeID, row.At.UTC()
		} else {
			// Every one of this route's requests is older than the sample: a
			// separate read finds its last one.
			var row endpointRequestModel
			err := store.db.WithContext(ctx).
				Select("workflow_id, node_id, requested_at, duration_ms").
				Where("tenant_id = ? AND method = ? AND pattern = ? AND requested_at >= ?", tenantID, count.Method, count.Pattern, since).
				Order("id DESC").Limit(1).Take(&row).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return summary, fmt.Errorf("read endpoint request: %w", err)
			}
			stats.WorkflowID, stats.NodeID, stats.LastAt = row.WorkflowID, row.NodeID, row.At.UTC()
			durations[key] = []int64{row.DurationMS}
		}
		stats.P50MS = percentile(durations[key], 50)
		stats.P95MS = percentile(durations[key], 95)
		summary.Items = append(summary.Items, stats)
	}
	sort.Slice(summary.Items, func(i, j int) bool {
		if summary.Items[i].Pattern != summary.Items[j].Pattern {
			return summary.Items[i].Pattern < summary.Items[j].Pattern
		}
		return summary.Items[i].Method < summary.Items[j].Method
	})
	return summary, nil
}

// percentile is the nearest-rank percentile of values: the smallest value at
// or below which p percent of them fall.
func percentile(values []int64, p float64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	return sorted[rank-1]
}

// EndpointRequests lists a tenant's requests newest first.
func (store *GORMEndpointRequestStore) EndpointRequests(ctx context.Context, tenant TenantScope, filter EndpointRequestFilter) ([]EndpointRequest, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	limit := filter.Limit
	// One more than a page is allowed, so a caller can read one extra row to
	// learn whether another page follows.
	if limit <= 0 || limit > EndpointRequestPageMax+1 {
		limit = EndpointRequestPageMax
	}
	query := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID)
	if filter.Method != "" {
		query = query.Where("method = ?", filter.Method)
	}
	if filter.Pattern != "" {
		query = query.Where("pattern = ?", filter.Pattern)
	}
	switch filter.Outcome {
	case EndpointOutcomeAny:
	case EndpointOutcomeSuccess:
		query = query.Where("status < 400")
	case EndpointOutcomeClientError:
		query = query.Where("status >= 400 AND status < 500")
	case EndpointOutcomeServerError:
		query = query.Where("status >= 500")
	default:
		return nil, fmt.Errorf("unknown outcome %q", filter.Outcome)
	}
	if filter.Before > 0 {
		query = query.Where("id < ?", filter.Before)
	}
	var rows []endpointRequestModel
	if err := query.Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list endpoint requests: %w", err)
	}
	out := make([]EndpointRequest, 0, len(rows))
	for _, row := range rows {
		out = append(out, EndpointRequest{
			ID: row.ID, TenantID: row.TenantID, WorkflowID: row.WorkflowID, WorkflowVersionID: row.WorkflowVersionID,
			NodeID: row.NodeID, Method: row.Method, Pattern: row.Pattern, Status: row.Status, DurationMS: row.DurationMS,
			KeyPrefix: row.KeyPrefix, ExecutionID: row.ExecutionID, At: row.At.UTC(),
		})
	}
	return out, nil
}

// PruneEndpointRequests deletes requests older than a time, at most batch at
// a time so one sweep never holds a long lock. It returns how many went.
func (store *GORMEndpointRequestStore) PruneEndpointRequests(ctx context.Context, before time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		ids := store.db.WithContext(ctx).Model(&endpointRequestModel{}).
			Select("id").Where("requested_at < ?", before.UTC()).Order("id").Limit(batch)
		result := store.db.WithContext(ctx).Where("id IN (?)", ids).Delete(&endpointRequestModel{})
		if result.Error != nil {
			return total, fmt.Errorf("prune endpoint requests: %w", result.Error)
		}
		total += result.RowsAffected
		if result.RowsAffected < int64(batch) {
			return total, nil
		}
	}
}

// clipRunes keeps at most limit runes of value, so a row never fails on a
// column's size.
func clipRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
