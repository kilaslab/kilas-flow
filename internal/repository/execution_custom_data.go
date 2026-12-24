package repository

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// executionCustomDataModel is one key of a run's custom data (migration
// 000054): what the workflow saved about its own run with an Execution Data
// node, or what the host said about it when it started it.
//
// Like execution_plans it is not in Models(): the drift test compares Models()
// with the migration baseline, and this table is created by a later migration.
// There is no foreign key; every path that deletes executions deletes these
// rows with them (deleteExecutionRows and PurgeTenant).
type executionCustomDataModel struct {
	ExecutionID string `gorm:"primaryKey;size:64"`
	DataKey     string `gorm:"primaryKey;size:50"`
	TenantID    string `gorm:"not null;size:64"`
	DataValue   string `gorm:"not null;size:255"`
	// StartValue is the value the run was started with under this key
	// (migration 000066), null for a key only the workflow saved. It outlives a
	// node that saves another value under the key, so a retry starts with what
	// the host said and not with what the run it retries found out.
	StartValue *string `gorm:"size:255"`
}

func (executionCustomDataModel) TableName(namer schema.Namer) string {
	return namer.TableName("execution_custom_data")
}

// CustomDataMatch is one condition of the execution list's custom data filter:
// the execution carries Key with exactly Value, or, when AnyValue is set,
// carries Key at all. Keys and values compare exactly, case included.
type CustomDataMatch struct {
	Key      string
	Value    string
	AnyValue bool
}

// MaxCustomDataMatches bounds how many custom data conditions one listing may
// carry: one per key an execution can hold.
const MaxCustomDataMatches = execution.MaxCustomDataEntries

// errInvalidCustomDataMatch marks a filter condition that could never match a
// stored row. The handler refuses such a query first; this is the store's own
// guard, so a caller that skipped the handler gets an error rather than a
// silently empty page.
var errInvalidCustomDataMatch = errors.New("custom data filter is invalid")

type startCustomDataKey struct{}

// WithStartCustomData tags a context with the custom data of the runs queued
// under it: what a host that publishes an event or calls a tool knows about the
// run and the workflow does not say, such as the customer it is about.
//
// A context value for the reason the actor is one (WithActor): it belongs to
// the request, and an event queues one run per workflow that listens. The
// values are held to the rules MergeCustomData states.
func WithStartCustomData(ctx context.Context, values map[string]string) context.Context {
	if len(values) == 0 {
		return ctx
	}
	return context.WithValue(ctx, startCustomDataKey{}, values)
}

// createStartCustomData writes what the context says about the run executionID,
// in the transaction that queues it, and returns it as stored.
func createStartCustomData(ctx context.Context, tx *gorm.DB, tenantID, executionID string) (map[string]string, error) {
	values, _ := ctx.Value(startCustomDataKey{}).(map[string]string)
	if len(values) == 0 {
		return nil, nil
	}
	prepared, err := preparedCustomData(values)
	if err != nil {
		return nil, err
	}
	return prepared, createStartRows(tx, tenantID, executionID, prepared)
}

// copyStartCustomData gives a retry what the run it retries was started with.
func copyStartCustomData(tx *gorm.DB, tenantID, fromExecutionID, executionID string) (map[string]string, error) {
	var rows []executionCustomDataModel
	if err := tx.Where("tenant_id = ? AND execution_id = ? AND start_value IS NOT NULL", tenantID, fromExecutionID).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read the custom data of the retried execution: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.DataKey] = *row.StartValue
	}
	return values, createStartRows(tx, tenantID, executionID, values)
}

func createStartRows(tx *gorm.DB, tenantID, executionID string, values map[string]string) error {
	rows := customDataRows(tenantID, executionID, values)
	for index := range rows {
		value := rows[index].DataValue
		rows[index].StartValue = &value
	}
	if err := tx.Create(&rows).Error; err != nil {
		return fmt.Errorf("write execution custom data: %w", err)
	}
	return nil
}

// MergeCustomData saves values as the custom data of one execution of the
// tenant, beside what the execution already carries: a key it already has
// takes the new value, a new key is added. It answers the execution's whole
// custom data afterwards.
//
// Each value is cut to execution.MaxCustomDataValueLength characters, as n8n
// cuts it, and a value under a key the redaction boundary treats as a
// credential (`token`, `password`, `apiKey`, ...) is stored as
// execution.RedactedValue, exactly as it would be in a node's output. A key
// that is not valid is refused, and so is a write that would leave the
// execution with more than execution.MaxCustomDataEntries keys
// (execution.ErrCustomDataLimit): nothing of it is saved.
//
// The execution's row is locked for the write, so two writers cannot each
// find room for a tenth key. An id that is not this tenant's reads as
// ErrNotFound.
func (store *GORMExecutionStore) MergeCustomData(ctx context.Context, tenant TenantScope, executionID string, values map[string]string) (map[string]string, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	if executionID == "" {
		return nil, fmt.Errorf("%w: execution", ErrNotFound)
	}
	prepared, err := preparedCustomData(values)
	if err != nil {
		return nil, err
	}
	var merged map[string]string
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var owner executionModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			Where("tenant_id = ? AND id = ?", tenant.ID, executionID).
			First(&owner).Error; err != nil {
			return mapNotFound(err, "execution")
		}
		loaded, err := loadExecutionCustomData(tx, tenant.ID, []string{executionID})
		if err != nil {
			return err
		}
		merged = loaded[executionID]
		if merged == nil {
			merged = map[string]string{}
		}
		if err := mergePreparedCustomData(merged, prepared); err != nil {
			return err
		}
		if len(prepared) == 0 {
			return nil
		}
		rows := customDataRows(tenant.ID, executionID, prepared)
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "execution_id"}, {Name: "data_key"}},
			DoUpdates: clause.AssignmentColumns([]string{"data_value"}),
		}).Create(&rows).Error; err != nil {
			return fmt.Errorf("write execution custom data: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return merged, nil
}

// MergeCustomDataInto is MergeCustomData for a run that is not stored yet:
// held is what the run carries so far, and takes the values under the same
// rules. A write that is refused changes nothing of it.
func MergeCustomDataInto(held, values map[string]string) error {
	prepared, err := preparedCustomData(values)
	if err != nil {
		return err
	}
	return mergePreparedCustomData(held, prepared)
}

func mergePreparedCustomData(held, prepared map[string]string) error {
	added := make([]string, 0, len(prepared))
	for _, key := range execution.SortedCustomDataKeys(prepared) {
		if _, found := held[key]; !found {
			added = append(added, key)
		}
	}
	if len(held)+len(added) > execution.MaxCustomDataEntries {
		return fmt.Errorf("%w: the execution already carries %d of %d keys, and %s would add %d more",
			execution.ErrCustomDataLimit, len(held), execution.MaxCustomDataEntries,
			quotedKeys(added), len(added))
	}
	maps.Copy(held, prepared)
	return nil
}

func customDataRows(tenantID, executionID string, values map[string]string) []executionCustomDataModel {
	rows := make([]executionCustomDataModel, 0, len(values))
	for _, key := range execution.SortedCustomDataKeys(values) {
		rows = append(rows, executionCustomDataModel{
			ExecutionID: executionID, DataKey: key, TenantID: tenantID, DataValue: values[key],
		})
	}
	return rows
}

// preparedCustomData checks every key, cuts every value to its limit and
// redacts the values a credential-shaped key holds.
func preparedCustomData(values map[string]string) (map[string]string, error) {
	if len(values) > execution.MaxCustomDataEntries {
		return nil, fmt.Errorf("%w: %d keys in one write, at most %d", execution.ErrCustomDataLimit, len(values), execution.MaxCustomDataEntries)
	}
	asAny := make(map[string]any, len(values))
	for key, value := range values {
		if problem := execution.CustomDataKeyProblem(key); problem != "" {
			return nil, errors.New(problem)
		}
		// PostgreSQL's text holds every character but this one.
		asAny[key] = execution.TruncateCustomDataValue(strings.ReplaceAll(value, "\x00", ""))
	}
	prepared := make(map[string]string, len(values))
	for key, value := range execution.RedactMap(asAny) {
		text, _ := value.(string)
		prepared[key] = text
	}
	return prepared, nil
}

func quotedKeys(keys []string) string {
	quoted := make([]string, 0, len(keys))
	for _, key := range keys {
		quoted = append(quoted, fmt.Sprintf("%q", key))
	}
	return strings.Join(quoted, ", ")
}

// loadExecutionCustomData returns the custom data of the given executions,
// keyed by execution ID. An execution with none has no entry.
func loadExecutionCustomData(db *gorm.DB, tenantID string, executionIDs []string) (map[string]map[string]string, error) {
	data := map[string]map[string]string{}
	if len(executionIDs) == 0 {
		return data, nil
	}
	var rows []executionCustomDataModel
	if err := db.Where("tenant_id = ? AND execution_id IN ?", tenantID, executionIDs).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list execution custom data: %w", err)
	}
	for _, row := range rows {
		entries := data[row.ExecutionID]
		if entries == nil {
			entries = map[string]string{}
			data[row.ExecutionID] = entries
		}
		entries[row.DataKey] = row.DataValue
	}
	return data, nil
}

// whereCustomDataMatches narrows an execution query to the rows satisfying
// every match. Each condition is its own IN subquery over the custom data
// table, built from the model so the table prefix applies and bound as
// parameters, never spliced into the SQL. Each is answered by the
// (tenant_id, data_key, data_value, execution_id) index on both dialects, and
// each names the tenant itself, so a condition can only ever match the
// caller's own executions even before the outer query's tenant predicate.
func whereCustomDataMatches(db, query *gorm.DB, tenantID string, matches []CustomDataMatch) (*gorm.DB, error) {
	if len(matches) > MaxCustomDataMatches {
		return nil, fmt.Errorf("%w: %d conditions, at most %d", errInvalidCustomDataMatch, len(matches), MaxCustomDataMatches)
	}
	for _, match := range matches {
		if !execution.ValidCustomDataKey(match.Key) {
			return nil, fmt.Errorf("%w: key %q", errInvalidCustomDataMatch, match.Key)
		}
		subquery := db.Model(&executionCustomDataModel{}).Select("execution_id").
			Where("tenant_id = ? AND data_key = ?", tenantID, match.Key)
		if !match.AnyValue {
			subquery = subquery.Where("data_value = ?", match.Value)
		}
		query = query.Where("id IN (?)", subquery)
	}
	return query, nil
}

// deleteExecutionCustomData removes the custom data of the given executions,
// inside the transaction that deletes them.
func deleteExecutionCustomData(tx *gorm.DB, executionIDs []string) error {
	if err := tx.Where("execution_id IN ?", executionIDs).Delete(&executionCustomDataModel{}).Error; err != nil {
		return fmt.Errorf("delete execution custom data: %w", err)
	}
	return nil
}

// IsInvalidCustomDataMatch reports whether err is a listing refused for a
// custom data condition that could never match.
func IsInvalidCustomDataMatch(err error) bool {
	return errors.Is(err, errInvalidCustomDataMatch)
}
