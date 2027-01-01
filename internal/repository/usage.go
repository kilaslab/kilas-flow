package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// UsageDayLayout is how a usage row names its day: the UTC calendar date the
// execution became terminal on.
const UsageDayLayout = "2006-01-02"

// usageModelNameLimit is the longest model name the ledger keeps; the column
// is varchar(255) on PostgreSQL.
const usageModelNameLimit = 255

// usageDayModel is one tenant's executions on one UTC day with one trigger
// and one final status (migration 000039).
//
// Like workflow_tags it is not in Models(): the drift test compares Models()
// with the migration baseline, and this table is created by a later migration.
type usageDayModel struct {
	TenantID   string `gorm:"primaryKey;size:64"`
	Day        string `gorm:"primaryKey;size:10"`
	Trigger    string `gorm:"primaryKey;size:32"`
	Status     string `gorm:"primaryKey;size:32"`
	Executions int64  `gorm:"not null;default:0"`
	DurationMs int64  `gorm:"not null;default:0"`
	NodeRuns   int64  `gorm:"not null;default:0"`
}

func (usageDayModel) TableName(namer schema.Namer) string {
	return namer.TableName("usage_days")
}

// usageDayShareModel is a part of one usageDayModel row's counters, written
// there because the row itself was taken (migration 000057). What a day used is
// its row plus its shares.
type usageDayShareModel struct {
	TenantID   string `gorm:"primaryKey;size:64"`
	Day        string `gorm:"primaryKey;size:10"`
	Trigger    string `gorm:"primaryKey;size:32"`
	Status     string `gorm:"primaryKey;size:32"`
	Share      int    `gorm:"primaryKey;autoIncrement:false"`
	Executions int64  `gorm:"not null;default:0"`
	DurationMs int64  `gorm:"not null;default:0"`
	NodeRuns   int64  `gorm:"not null;default:0"`
}

func (usageDayShareModel) TableName(namer schema.Namer) string {
	return namer.TableName("usage_day_shares")
}

// usageModelDayModel is one tenant's calls to one model on one UTC day.
type usageModelDayModel struct {
	TenantID         string `gorm:"primaryKey;size:64"`
	Day              string `gorm:"primaryKey;size:10"`
	Model            string `gorm:"primaryKey;size:255"`
	Calls            int64  `gorm:"not null;default:0"`
	PromptTokens     int64  `gorm:"not null;default:0"`
	CompletionTokens int64  `gorm:"not null;default:0"`
	TotalTokens      int64  `gorm:"not null;default:0"`
}

func (usageModelDayModel) TableName(namer schema.Namer) string {
	return namer.TableName("usage_model_days")
}

// meteredCallLog is the part of a node run's AI call log the ledger reads.
// It is declared here rather than imported from internal/ai so the repository
// keeps no dependency on the AI runtime; the field names are the log's JSON
// contract (ai.CallLog, ai.CallEntry, ai.Usage).
type meteredCallLog struct {
	Entries []struct {
		Kind  string `json:"kind"`
		Name  string `json:"name"`
		Usage *struct {
			PromptTokens     int64 `json:"promptTokens"`
			CompletionTokens int64 `json:"completionTokens"`
			TotalTokens      int64 `json:"totalTokens"`
		} `json:"usage"`
	} `json:"entries"`
}

// recordUsage adds one execution that the same transaction just made terminal
// to the tenant's usage ledger.
//
// Every path that moves an execution into succeeded, failed or cancelled calls
// it inside its transaction and only when its own guarded update changed the
// row, so an execution is metered exactly once: a lost race changes nothing
// and meters nothing, and a crash before the commit leaves neither the status
// nor the usage behind.
//
// A model call counts once per entry in the node runs' call logs. A log that
// overflowed its entry cap (ai.MaxCallLogEntries) dropped the calls past it,
// so those calls are not metered; the cap is far above any real agent run.
func recordUsage(tx *gorm.DB, tenantID, executionID string) error {
	// In one statement: a database may be far away, and every run that ends asks this.
	var ended struct {
		Status, Trigger    string
		StartedAt          time.Time
		FinishedAt         *time.Time
		NodeRuns, CallLogs int64
	}
	traced := func(count string) *gorm.DB {
		return tx.Model(&executionNodeRunModel{}).Select(count).Where("tenant_id = ? AND execution_id = ?", tenantID, executionID)
	}
	if err := tx.Model(&executionModel{}).
		Select("status, trigger, started_at, finished_at, (?) AS node_runs, (?) AS call_logs", traced("COUNT(*)"), traced("COUNT(ai_log)")).
		Where("tenant_id = ? AND id = ?", tenantID, executionID).Take(&ended).Error; err != nil {
		return mapNotFound(err, "execution")
	}
	model := executionModel{ID: executionID, TenantID: tenantID, Status: ended.Status, Trigger: ended.Trigger, StartedAt: ended.StartedAt, FinishedAt: ended.FinishedAt}
	switch execution.Status(model.Status) {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
	default:
		return nil
	}

	var logs []json.RawMessage
	if ended.CallLogs > 0 {
		if err := tx.Model(&executionNodeRunModel{}).
			Where("tenant_id = ? AND execution_id = ? AND ai_log IS NOT NULL", tenantID, executionID).
			Pluck("ai_log", &logs).Error; err != nil {
			return fmt.Errorf("read call logs for usage: %w", err)
		}
	}
	// Written after everything has been read, because the rows written here stay
	// locked until this transaction commits, and other runs of the tenant add to
	// them too.
	day, byModel := usageOf(model, ended.NodeRuns, logs)
	if err := upsertUsageDay(tx, day); err != nil {
		return err
	}
	names := make([]string, 0, len(byModel))
	for name := range byModel {
		names = append(names, name)
	}
	// A stable order, so two settling executions of one tenant take the row
	// locks in the same order and cannot deadlock on PostgreSQL.
	sort.Strings(names)
	for _, name := range names {
		if err := upsertUsageModelDay(tx, *byModel[name]); err != nil {
			return err
		}
	}
	return nil
}

// usageOf is what one ended execution adds to the ledger: its row of the day,
// and one row for each model its node runs called.
func usageOf(model executionModel, nodeRuns int64, logs []json.RawMessage) (usageDayModel, map[string]*usageModelDayModel) {
	finished := time.Now().UTC()
	if model.FinishedAt != nil {
		finished = model.FinishedAt.UTC()
	}
	day := finished.Format(UsageDayLayout)
	duration := finished.Sub(model.StartedAt.UTC()).Milliseconds()
	if duration < 0 {
		duration = 0
	}
	byModel := map[string]*usageModelDayModel{}
	for _, raw := range logs {
		if len(raw) == 0 {
			continue
		}
		var log meteredCallLog
		// A log that does not parse is a trace problem, not a billing one:
		// it is skipped rather than failing the execution's terminal write.
		if err := json.Unmarshal(raw, &log); err != nil {
			continue
		}
		for _, entry := range log.Entries {
			if entry.Kind != "model" {
				continue
			}
			name := clampModelName(entry.Name)
			row := byModel[name]
			if row == nil {
				row = &usageModelDayModel{TenantID: model.TenantID, Day: day, Model: name}
				byModel[name] = row
			}
			row.Calls++
			if entry.Usage != nil {
				row.PromptTokens += entry.Usage.PromptTokens
				row.CompletionTokens += entry.Usage.CompletionTokens
				total := entry.Usage.TotalTokens
				if total == 0 {
					total = entry.Usage.PromptTokens + entry.Usage.CompletionTokens
				}
				row.TotalTokens += total
			}
		}
	}
	return usageDayModel{
		TenantID: model.TenantID, Day: day, Trigger: model.Trigger, Status: model.Status,
		Executions: 1, DurationMs: duration, NodeRuns: nodeRuns,
	}, byModel
}

// usageDayShares is how many shares a day's row can have, which is about how
// many runs of one tenant can end at the same moment without waiting for each
// other.
const usageDayShares = 32

// nextUsageShare deals the shares out in turn, so the runs this process ends
// together take different ones.
var nextUsageShare atomic.Uint32

// upsertUsageDay adds row to the ledger. The stored row stays locked until tx
// commits, and every run of the tenant adds to the same one, so on PostgreSQL a
// run that finds it taken does not wait: it adds itself to a share of it.
func upsertUsageDay(tx *gorm.DB, row usageDayModel) error {
	if isPostgres(tx) {
		added, taken, err := addToUsageDay(tx, row)
		switch {
		case err != nil:
			return fmt.Errorf("record execution usage: %w", err)
		case added:
			return nil
		case taken:
			share := usageDayShareModel{
				TenantID: row.TenantID, Day: row.Day, Trigger: row.Trigger, Status: row.Status,
				Share:      int(nextUsageShare.Add(1) % usageDayShares),
				Executions: row.Executions, DurationMs: row.DurationMs, NodeRuns: row.NodeRuns,
			}
			if err := upsertUsage(tx, "usage_day_shares", share, []string{"tenant_id", "day", "trigger", "status", "share"},
				[]string{"executions", "duration_ms", "node_runs"}); err != nil {
				return fmt.Errorf("record execution usage: %w", err)
			}
			return nil
		}
		// The day's first run makes its row, and the runs that end beside it
		// queue for it, that one time.
	}
	if err := upsertUsage(tx, "usage_days", row, []string{"tenant_id", "day", "trigger", "status"},
		[]string{"executions", "duration_ms", "node_runs"}); err != nil {
		return fmt.Errorf("record execution usage: %w", err)
	}
	return nil
}

// addToUsageDay adds row to the stored row unless another transaction holds it.
// taken reports that there is one, held.
func addToUsageDay(tx *gorm.DB, row usageDayModel) (added, taken bool, err error) {
	table := tx.Statement.Quote(tx.NamingStrategy.TableName("usage_days"))
	key := []any{row.TenantID, row.Day, row.Trigger, row.Status}
	result := tx.Exec(`WITH free AS (
	SELECT tenant_id, day, "trigger", status FROM `+table+`
	WHERE tenant_id = ? AND day = ? AND "trigger" = ? AND status = ? FOR UPDATE SKIP LOCKED
)
UPDATE `+table+` AS stored
SET executions = stored.executions + ?, duration_ms = stored.duration_ms + ?, node_runs = stored.node_runs + ?
FROM free
WHERE stored.tenant_id = free.tenant_id AND stored.day = free.day AND stored."trigger" = free."trigger" AND stored.status = free.status`,
		append(key, row.Executions, row.DurationMs, row.NodeRuns)...)
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error == nil, false, result.Error
	}
	var stored int64
	err = tx.Model(&usageDayModel{}).
		Where(`tenant_id = ? AND day = ? AND "trigger" = ? AND status = ?`, row.TenantID, row.Day, row.Trigger, row.Status).
		Count(&stored).Error
	return false, stored > 0, err
}

func upsertUsageModelDay(tx *gorm.DB, row usageModelDayModel) error {
	if err := upsertUsage(tx, "usage_model_days", row, []string{"tenant_id", "day", "model"},
		[]string{"calls", "prompt_tokens", "completion_tokens", "total_tokens"}); err != nil {
		return fmt.Errorf("record model usage: %w", err)
	}
	return nil
}

// clampModelName keeps a model name inside the column, cut on a rune
// boundary. A call with no name is filed under "unknown".
func clampModelName(name string) string {
	if name == "" {
		return "unknown"
	}
	if len(name) <= usageModelNameLimit {
		return name
	}
	cut := usageModelNameLimit
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	return name[:cut]
}

// upsertUsage inserts a ledger row or adds its counters to the stored one.
//
// The stored column is qualified with the table's name: ON CONFLICT DO UPDATE
// sees both the target row and excluded, and an unqualified column is
// ambiguous there on PostgreSQL (SQLSTATE 42702).
func upsertUsage[T any](tx *gorm.DB, base string, row T, keys, counters []string) error {
	table := tx.Statement.Quote(tx.NamingStrategy.TableName(base))
	conflict := make([]clause.Column, 0, len(keys))
	for _, key := range keys {
		conflict = append(conflict, clause.Column{Name: key})
	}
	assignments := make([]clause.Assignment, 0, len(counters))
	for _, counter := range counters {
		quoted := tx.Statement.Quote(counter)
		assignments = append(assignments, clause.Assignment{
			Column: clause.Column{Name: counter},
			Value:  gorm.Expr(table + "." + quoted + " + excluded." + quoted),
		})
	}
	return tx.Clauses(clause.OnConflict{Columns: conflict, DoUpdates: clause.Set(assignments)}).Create(&row).Error
}

// UsageRow is one tenant's executions in one period with one trigger and one
// final status.
type UsageRow struct {
	Period     string
	Trigger    execution.Trigger
	Status     execution.Status
	Executions int64
	DurationMs int64
	NodeRuns   int64
}

// UsageModelRow is one tenant's calls to one model in one period.
type UsageModelRow struct {
	Period           string
	Model            string
	Calls            int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
}

// UsageGranularity is how a usage read groups its days.
type UsageGranularity string

const (
	// UsageByDay keeps the ledger's own UTC days; a period is "2026-12-14".
	UsageByDay UsageGranularity = "day"
	// UsageByMonth sums the days of each UTC month; a period is "2026-12".
	UsageByMonth UsageGranularity = "month"
	// UsageTotal sums the whole range into one period, named "total".
	UsageTotal UsageGranularity = "total"
)

// UsageQuery is a usage read: the days from From to To, both inclusive, as
// UsageDayLayout dates.
type UsageQuery struct {
	From, To    string
	Granularity UsageGranularity
}

// Usage is what a usage read returns, ordered by period, then trigger and
// status, or model.
type Usage struct {
	Executions []UsageRow
	Models     []UsageModelRow
}

// UsageRepository reads a tenant's usage ledger.
type UsageRepository interface {
	Usage(ctx context.Context, tenant TenantScope, query UsageQuery) (Usage, error)
}

// GORMUsageStore is the GORM implementation of UsageRepository.
type GORMUsageStore struct {
	db *gorm.DB
}

var _ UsageRepository = (*GORMUsageStore)(nil)

// NewUsageStore constructs the usage ledger reader.
func NewUsageStore(db *gorm.DB) *GORMUsageStore {
	return &GORMUsageStore{db: db}
}

// Usage reads the tenant's ledger rows in the range and groups them by the
// query's granularity. The grouping happens here rather than in SQL so the
// two dialects need no date functions: the range is bounded by the caller and
// a tenant has at most a handful of rows per day.
func (store *GORMUsageStore) Usage(ctx context.Context, tenant TenantScope, query UsageQuery) (Usage, error) {
	if err := tenant.validate(); err != nil {
		return Usage{}, err
	}
	period, err := usagePeriod(query.Granularity)
	if err != nil {
		return Usage{}, err
	}
	db := store.db.WithContext(ctx)

	var days []usageDayModel
	if err := db.Where("tenant_id = ? AND day >= ? AND day <= ?", tenant.ID, query.From, query.To).
		Find(&days).Error; err != nil {
		return Usage{}, fmt.Errorf("read usage: %w", err)
	}
	var shares []usageDayModel
	if err := db.Model(&usageDayShareModel{}).
		Select(`tenant_id, day, "trigger", status, SUM(executions) AS executions, SUM(duration_ms) AS duration_ms, SUM(node_runs) AS node_runs`).
		Where("tenant_id = ? AND day >= ? AND day <= ?", tenant.ID, query.From, query.To).
		Group(`tenant_id, day, "trigger", status`).Scan(&shares).Error; err != nil {
		return Usage{}, fmt.Errorf("read usage: %w", err)
	}
	days = append(days, shares...)
	type executionKey struct{ period, trigger, status string }
	executions := map[executionKey]*UsageRow{}
	for _, day := range days {
		key := executionKey{period(day.Day), day.Trigger, day.Status}
		row := executions[key]
		if row == nil {
			row = &UsageRow{Period: key.period, Trigger: execution.Trigger(day.Trigger), Status: execution.Status(day.Status)}
			executions[key] = row
		}
		row.Executions += day.Executions
		row.DurationMs += day.DurationMs
		row.NodeRuns += day.NodeRuns
	}

	var calls []usageModelDayModel
	if err := db.Where("tenant_id = ? AND day >= ? AND day <= ?", tenant.ID, query.From, query.To).
		Find(&calls).Error; err != nil {
		return Usage{}, fmt.Errorf("read model usage: %w", err)
	}
	type modelKey struct{ period, model string }
	models := map[modelKey]*UsageModelRow{}
	for _, day := range calls {
		key := modelKey{period(day.Day), day.Model}
		row := models[key]
		if row == nil {
			row = &UsageModelRow{Period: key.period, Model: key.model}
			models[key] = row
		}
		row.Calls += day.Calls
		row.PromptTokens += day.PromptTokens
		row.CompletionTokens += day.CompletionTokens
		row.TotalTokens += day.TotalTokens
	}

	usage := Usage{Executions: make([]UsageRow, 0, len(executions)), Models: make([]UsageModelRow, 0, len(models))}
	for _, row := range executions {
		usage.Executions = append(usage.Executions, *row)
	}
	sort.Slice(usage.Executions, func(i, j int) bool {
		a, b := usage.Executions[i], usage.Executions[j]
		if a.Period != b.Period {
			return a.Period < b.Period
		}
		if a.Trigger != b.Trigger {
			return a.Trigger < b.Trigger
		}
		return a.Status < b.Status
	})
	for _, row := range models {
		usage.Models = append(usage.Models, *row)
	}
	sort.Slice(usage.Models, func(i, j int) bool {
		a, b := usage.Models[i], usage.Models[j]
		if a.Period != b.Period {
			return a.Period < b.Period
		}
		return a.Model < b.Model
	})
	return usage, nil
}

// usagePeriod maps a ledger day to the period it is reported under.
func usagePeriod(granularity UsageGranularity) (func(string) string, error) {
	switch granularity {
	case UsageByDay, "":
		return func(day string) string { return day }, nil
	case UsageByMonth:
		return func(day string) string {
			if len(day) >= 7 {
				return day[:7]
			}
			return day
		}, nil
	case UsageTotal:
		return func(string) string { return "total" }, nil
	default:
		return nil, fmt.Errorf("unknown usage granularity %q", granularity)
	}
}
