package repository

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

// EndpointRequestGap is how many requests of a tenant were answered in one
// minute and are not in the log, because there was no room for them while the
// database did not keep up. At is the start of that minute.
type EndpointRequestGap struct {
	TenantID string
	At       time.Time
	Requests int64
}

// EndpointRequestSpan narrows the gaps read to a stretch of time: after From,
// up to and including To. A zero end is open.
type EndpointRequestSpan struct {
	From time.Time
	To   time.Time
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
	// Missing is how many requests of the window are in none of the counts,
	// because they could not be logged.
	Missing int64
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
	// Staging lists the requests staging endpoints answered, in place of the
	// ones to production.
	Staging bool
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

// requestsOf narrows the log to one side. The row of a request names the
// workflow side that answered it.
func requestsOf(staging bool) string {
	if staging {
		return runsOnStaging
	}
	return runsInProduction
}

// EndpointRequestRepository is the endpoint request log.
type EndpointRequestRepository interface {
	// RecordEndpointRequests writes all the requests or none, and may number them.
	RecordEndpointRequests(ctx context.Context, requests []EndpointRequest) error
	EndpointRequestStats(ctx context.Context, tenant TenantScope, since time.Time, staging bool) (EndpointRequestSummary, error)
	EndpointRequests(ctx context.Context, tenant TenantScope, filter EndpointRequestFilter) ([]EndpointRequest, error)
	EndpointRequestGaps(ctx context.Context, tenant TenantScope, span EndpointRequestSpan) ([]EndpointRequestGap, error)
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

// endpointRequestGapModel counts the requests of a tenant's minute that are not
// in the log.
type endpointRequestGapModel struct {
	TenantID string    `gorm:"primaryKey;size:64"`
	At       time.Time `gorm:"column:minute;primaryKey"`
	Requests int64     `gorm:"not null"`
}

func (endpointRequestGapModel) TableName(namer schema.Namer) string {
	return namer.TableName("endpoint_request_gaps")
}

// EndpointRequestsPerWrite is how many requests one write should take at most.
// On SQLite everything else that writes waits for it, some 30 milliseconds for
// as many as this.
func (store *GORMEndpointRequestStore) EndpointRequestsPerWrite() int {
	if store.db.Name() == "postgres" {
		return 2000
	}
	return 1000
}

// RecordEndpointRequests writes a batch of requests: all of them or none.
//
// PostgreSQL may store what this gave up on, even some time later: the statement
// was on its way when the caller stopped waiting. So there the requests are
// numbered first, in the slice given. Written again with their numbers, the ones
// that are stored stay as they are, and should the first statement come after
// that, it fails on a number that is taken. SQLite is in this process, and a
// write that failed there did not happen.
func (store *GORMEndpointRequestStore) RecordEndpointRequests(ctx context.Context, requests []EndpointRequest) error {
	if len(requests) == 0 {
		return nil
	}
	db := store.db.WithContext(ctx)
	postgres, again := db.Name() == "postgres", false
	if postgres {
		numbered, err := numberEndpointRequests(db, requests)
		if err != nil {
			return fmt.Errorf("record endpoint requests: %w", err)
		}
		again = numbered < len(requests)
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
		if postgres {
			rows[len(rows)-1].ID = request.ID
		}
	}
	if err := insertEndpointRequests(db, rows, again); err != nil {
		return fmt.Errorf("record endpoint requests: %w", err)
	}
	return nil
}

// numberEndpointRequests gives the requests that have none an id of their own,
// and says how many those were.
func numberEndpointRequests(db *gorm.DB, requests []EndpointRequest) (int, error) {
	bare := 0
	for _, request := range requests {
		if request.ID == 0 {
			bare++
		}
	}
	if bare == 0 {
		return bare, nil
	}
	table, err := quotedTable(db, &endpointRequestModel{})
	if err != nil {
		return 0, err
	}
	var ids []int64
	err = db.Raw("SELECT nextval(sequence) FROM CAST(pg_get_serial_sequence(?, 'id') AS regclass) AS sequence, generate_series(1, ?)", table, bare).Scan(&ids).Error
	if err != nil {
		return 0, err
	}
	if len(ids) != bare {
		return 0, fmt.Errorf("the database gave %d ids for %d requests", len(ids), bare)
	}
	for index := range requests {
		if requests[index].ID == 0 {
			requests[index].ID, ids = ids[0], ids[1:]
		}
	}
	return bare, nil
}

const endpointRequestColumnNames = "id, tenant_id, workflow_id, workflow_version_id, node_id, method, pattern, status, duration_ms, key_prefix, execution_id, requested_at"

// insertEndpointRequests stores rows. On PostgreSQL they go as arrays, in one
// statement that reads the same however many there are: it takes half the time of
// a row of parameters each. Looking whether a row is there takes as long as
// storing it, so that is only done for rows that were sent before.
func insertEndpointRequests(db *gorm.DB, rows []endpointRequestModel, again bool) error {
	if db.Name() == "postgres" {
		table, err := quotedTable(db, &endpointRequestModel{})
		if err != nil {
			return err
		}
		from, arguments := unnested([]nodeRunColumn{
			{"bigint", column(rows, func(row *endpointRequestModel) int64 { return row.ID })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.TenantID })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.WorkflowID })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.WorkflowVersionID })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.NodeID })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.Method })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.Pattern })},
			{"bigint", column(rows, func(row *endpointRequestModel) int64 { return int64(row.Status) })},
			{"bigint", column(rows, func(row *endpointRequestModel) int64 { return row.DurationMS })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.KeyPrefix })},
			{"varchar", column(rows, func(row *endpointRequestModel) string { return row.ExecutionID })},
			{"timestamptz", column(rows, func(row *endpointRequestModel) time.Time { return row.At })},
		})
		statement := "INSERT INTO " + table + " (" + endpointRequestColumnNames + ") SELECT * FROM " + from
		if again {
			statement += " ON CONFLICT (id) DO NOTHING"
		}
		// Past GORM, which would spread an array over one parameter per element.
		_, err = db.Statement.ConnPool.ExecContext(db.Statement.Context, statement, arguments...)
		return translated(db, err)
	}
	// On SQLite the inserting is the work, not the statement: one for all of
	// them, or one each, stored no more a second.
	return db.Transaction(func(tx *gorm.DB) error { return tx.CreateInBatches(rows, 200).Error })
}

// RecordEndpointRequestGaps adds to the count of requests that are not in the
// log: all of the counts or, when it fails, none, because the caller then adds
// them again. Several server processes add to one row.
func (store *GORMEndpointRequestStore) RecordEndpointRequestGaps(ctx context.Context, gaps []EndpointRequestGap) error {
	if len(gaps) == 0 {
		return nil
	}
	rows := make([]endpointRequestGapModel, 0, len(gaps))
	for _, gap := range gaps {
		rows = append(rows, endpointRequestGapModel{TenantID: clipRunes(gap.TenantID, 64), At: gap.At.UTC().Truncate(time.Minute), Requests: gap.Requests})
	}
	// In one order for every process, so two of them never wait for each other.
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].TenantID != rows[j].TenantID {
			return rows[i].TenantID < rows[j].TenantID
		}
		return rows[i].At.Before(rows[j].At)
	})
	db := store.db.WithContext(ctx)
	table, err := quotedTable(db, &endpointRequestGapModel{})
	if err != nil {
		return err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "minute"}},
			DoUpdates: clause.Assignments(map[string]any{"requests": gorm.Expr(table + ".requests + excluded.requests")}),
		}).CreateInBatches(rows, 200).Error
	})
	if err != nil {
		return fmt.Errorf("record endpoint request gaps: %w", err)
	}
	return nil
}

// EndpointRequestGaps lists the minutes of a span in which requests are missing
// from the log, newest first.
func (store *GORMEndpointRequestStore) EndpointRequestGaps(ctx context.Context, tenant TenantScope, span EndpointRequestSpan) ([]EndpointRequestGap, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	query := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID)
	if !span.From.IsZero() {
		query = query.Where("minute > ?", span.From.UTC())
	}
	if !span.To.IsZero() {
		query = query.Where("minute <= ?", span.To.UTC())
	}
	var rows []endpointRequestGapModel
	if err := query.Order("minute DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list endpoint request gaps: %w", err)
	}
	gaps := make([]EndpointRequestGap, 0, len(rows))
	for _, row := range rows {
		gaps = append(gaps, EndpointRequestGap{TenantID: row.TenantID, At: row.At.UTC(), Requests: row.Requests})
	}
	return gaps, nil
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
func (store *GORMEndpointRequestStore) EndpointRequestStats(ctx context.Context, tenant TenantScope, since time.Time, staging bool) (EndpointRequestSummary, error) {
	since = since.UTC()
	summary := EndpointRequestSummary{Since: since, Items: []EndpointRequestStats{}}
	if err := tenant.validate(); err != nil {
		return summary, err
	}
	tenantID, side := tenant.ID, requestsOf(staging)

	err := store.db.WithContext(ctx).Model(&endpointRequestGapModel{}).Select("COALESCE(SUM(requests), 0)").
		Where("tenant_id = ? AND minute >= ?", tenantID, since.Truncate(time.Minute)).Scan(&summary.Missing).Error
	if err != nil {
		return summary, fmt.Errorf("count missing endpoint requests: %w", err)
	}

	var counts []endpointRequestCount
	err = store.db.WithContext(ctx).Model(&endpointRequestModel{}).
		Select("method, pattern, COUNT(*) AS requests, "+
			"SUM(CASE WHEN status >= 400 AND status < 500 THEN 1 ELSE 0 END) AS client_errors, "+
			"SUM(CASE WHEN status >= 500 THEN 1 ELSE 0 END) AS server_errors").
		Where("tenant_id = ? AND requested_at >= ?", tenantID, since).Where(side).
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
		Where("tenant_id = ? AND requested_at >= ?", tenantID, since).Where(side).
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
				Where("tenant_id = ? AND method = ? AND pattern = ? AND requested_at >= ?", tenantID, count.Method, count.Pattern, since).Where(side).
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
	query := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).Where(requestsOf(filter.Staging))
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
// a time so one sweep never holds a long lock, and the gaps of that time. It
// returns how many requests went.
func (store *GORMEndpointRequestStore) PruneEndpointRequests(ctx context.Context, before time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	if err := store.db.WithContext(ctx).Where("minute < ?", before.UTC()).Delete(&endpointRequestGapModel{}).Error; err != nil {
		return 0, fmt.Errorf("prune endpoint request gaps: %w", err)
	}
	return sweepRows(ctx, store.db, batch, "old endpoint requests",
		func(tx *gorm.DB, limit int) (ids []int64, err error) {
			err = oldEndpointRequests(tx, before, limit).Pluck("id", &ids).Error
			return ids, err
		},
		func(tx *gorm.DB, ids []int64) *gorm.DB {
			return tx.Where("id IN ?", ids).Delete(&endpointRequestModel{})
		})
}

// oldEndpointRequests selects the oldest requests from before a time. Taken in the order
// of their numbers, SQLite would read the whole log to find them, also when there are none.
func oldEndpointRequests(tx *gorm.DB, before time.Time, limit int) *gorm.DB {
	return tx.Model(&endpointRequestModel{}).Where("requested_at < ?", before.UTC()).Order("requested_at").Limit(limit)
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
