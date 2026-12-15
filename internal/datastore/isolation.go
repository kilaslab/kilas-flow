package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// PurgeResult names what purging one tenant removed: its datastores, the
// catalogue columns that described them and the physical tables dropped. It
// is evidence for a deletion request, which is honoured only when the caller
// can see that it was.
type PurgeResult struct {
	Datastores int
	Tables     []string
	Columns    int
	// ImportJobs counts the import job records removed with the tables.
	ImportJobs int
}

// PurgeTenant drops every physical table the tenant owns and removes its
// catalogue rows, in one transaction. Dropping and deleting together is what
// makes a deletion request real: stopping at DROP TABLE would leave the
// catalogue naming tables that no longer exist, and stopping at the
// catalogue would leave the cells on disk.
//
// The trace needs no scrubbing because it never holds cells: datastore node
// runs record counts and row identifiers (see trace.go), so no cell value
// survives in any node-run row after the tables are gone. Execution and
// node-run rows for the tenant live in the repository layer and are deleted
// there, not here — this purge owns the catalogue and the physical tables
// only.
//
// The catalogue read is part of that transaction, and the tables this call
// drops are exactly the tables it reads: the rows it deletes are the rows it
// read. A datastore created while the purge runs — there is always another
// connection, and a worker running a datastore node's create operation is not
// stopped by a deletion — therefore keeps its row, its columns and its table,
// and the next call converges on it. Reading outside the transaction could
// instead delete a row whose table the read never listed, and a table named by
// no row is a table no later purge can find.
//
// An empty tenant purges to zero rather than failing, so a retried deletion
// converges. An empty tenant id is refused outright: it matches nothing, and
// a purge that matches nothing by accident is one typo away from a purge
// that matches everything by accident.
func (e *Engine) PurgeTenant(ctx context.Context, tenantID string) (PurgeResult, error) {
	if tenantID == "" {
		return PurgeResult{}, errors.New("datastore: tenant id is required")
	}
	var result PurgeResult
	var purged []string
	err := e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		purged = nil
		// The catalogue read is inside the transaction, on tx, and everything
		// this call deletes is keyed on what that read returned. The pairing
		// is the invariant: the rows a purge deletes are the rows it read, so
		// a datastore created while it runs — a worker executing a datastore
		// node's create operation, a session inside the middleware's
		// revalidation window — keeps both its row and its table, and the
		// next call converges on it.
		//
		// Reading outside the transaction and deleting by tenant breaks that
		// in the one direction that cannot be repaired: the read is what
		// names the tables to drop, so a row that appears after it is deleted
		// without its table, that table is then named by nothing at all, and
		// no later purge can find it — while the deletion reports success
		// over cells that are still on disk. The read goes through tx rather
		// than the outer handle because SQLite's handle carries a single
		// connection and tx is holding it.
		var rows []datastoreModel
		if err := tx.Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
			return fmt.Errorf("datastore: list tenant datastores: %w", err)
		}
		ids := make([]string, 0, len(rows))
		tables := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
			tables = append(tables, PhysicalTableName(e.prefix, row.Surrogate))
		}
		if err := e.dropPurgedTables(tx, tenantID, rows, tables); err != nil {
			return err
		}
		// The columns of the datastores just read, by their ids, so the count
		// is exactly what this call removed. The list is bounded by the
		// per-tenant datastore limit Create enforces.
		own := tx.Where("tenant_id = ? AND datastore_id IN ?", tenantID, ids).
			Delete(&datastoreColumnModel{})
		if own.Error != nil {
			return fmt.Errorf("datastore: purge columns: %w", own.Error)
		}
		// Then the tenant's leftovers: a column row naming a datastore this
		// tenant does not own is invisible to every read (reads filter on the
		// tenant) and a delete keyed on the ids above would leave it behind
		// for ever. A column row naming a datastore this tenant does own and
		// this call did not read is a datastore created while the purge ran,
		// and it keeps its columns with its row and its table.
		leftover := tx.Where("tenant_id = ? AND datastore_id NOT IN (?)",
			tenantID, tx.Model(&datastoreModel{}).Select("id").Where("tenant_id = ?", tenantID),
		).Delete(&datastoreColumnModel{})
		if leftover.Error != nil {
			return fmt.Errorf("datastore: purge leftover columns: %w", leftover.Error)
		}
		// The catalogue rows go last, keyed on the same read: the cascade
		// from them would remove columns the count above has already taken.
		if err := tx.Where("tenant_id = ? AND id IN ?", tenantID, ids).
			Delete(&datastoreModel{}).Error; err != nil {
			return fmt.Errorf("datastore: purge datastores: %w", err)
		}
		// Import job records go by the same rule as the columns: every job
		// of a table the tenant no longer holds, which is each table just
		// deleted and any record left behind by an earlier failure, while
		// a table created during the purge keeps its jobs.
		jobs := tx.Where("tenant_id = ? AND datastore_id NOT IN (?)",
			tenantID, tx.Model(&datastoreModel{}).Select("id").Where("tenant_id = ?", tenantID),
		).Delete(&importJobModel{})
		if jobs.Error != nil {
			return fmt.Errorf("datastore: purge import jobs: %w", jobs.Error)
		}
		purged = ids
		result = PurgeResult{
			Datastores: len(rows),
			Tables:     tables,
			Columns:    int(own.RowsAffected + leftover.RowsAffected),
			ImportJobs: int(jobs.RowsAffected),
		}
		return nil
	})
	if err != nil {
		return PurgeResult{}, err
	}
	// After the commit, the file directories of exactly the tables this call
	// dropped: a table created while the purge ran keeps its files with its
	// row. The binary purge removes the tenant's whole directory too; this
	// covers an engine whose purge runs without it.
	for _, row := range purged {
		e.removeTableFiles(tenantID, row)
	}
	return result, nil
}

// dropPurgedTables drops the tables a purge read. Reference columns tie them
// together with foreign keys, and each driver refuses a lone DROP of a table
// another one still references, in its own way:
//
//   - PostgreSQL refuses to drop a referenced table at all, so the tables go
//     in one DROP statement, which may drop a table with the tables that
//     reference it. A table created while the purge ran and referencing one
//     of these still refuses the statement, and the purge fails rather than
//     strip that table's foreign key the way CASCADE would.
//   - SQLite drops a table by deleting its rows first, which runs every
//     foreign key action, so a required reference (NO ACTION) in a table
//     not yet dropped refuses. Every reference column of the purged tables
//     is emptied first, which no foreign key refuses, and then the tables
//     drop in any order.
//
// IF EXISTS because an interrupted purge leaves the catalogue naming a table
// that is already gone: a retry that failed on the table it removed itself
// would never converge.
func (e *Engine) dropPurgedTables(tx *gorm.DB, tenantID string, rows []datastoreModel, tables []string) error {
	if len(tables) == 0 {
		return nil
	}
	dialect := e.dialect()
	if dialect != "sqlite" {
		quoted := make([]string, len(tables))
		for i, table := range tables {
			quoted[i] = quoteIdent(dialect, table)
		}
		statement := "DROP TABLE IF EXISTS " + strings.Join(quoted, ", ")
		e.emit(statement)
		if err := tx.Exec(statement).Error; err != nil {
			return fmt.Errorf("datastore: drop tables for purge: %w", err)
		}
		return nil
	}
	tableOf := make(map[string]string, len(rows))
	ids := make([]string, 0, len(rows))
	for i, row := range rows {
		tableOf[row.ID] = tables[i]
		ids = append(ids, row.ID)
	}
	var refs []datastoreColumnModel
	if err := tx.Where("tenant_id = ? AND datastore_id IN ? AND type = ?", tenantID, ids, string(ColumnReference)).
		Find(&refs).Error; err != nil {
		return fmt.Errorf("datastore: list reference columns for purge: %w", err)
	}
	for _, ref := range refs {
		table := tableOf[ref.DatastoreID]
		if !tx.Migrator().HasTable(table) {
			// Already dropped by an interrupted purge.
			continue
		}
		statement := "UPDATE " + quoteIdent(dialect, table) + " SET " + quoteIdent(dialect, ref.Name) + " = NULL"
		e.emit(statement)
		if err := tx.Exec(statement).Error; err != nil {
			return fmt.Errorf("datastore: empty reference column %s for purge: %w", ref.Name, err)
		}
	}
	for _, table := range tables {
		statement := "DROP TABLE IF EXISTS " + quoteIdent(dialect, table)
		e.emit(statement)
		if err := tx.Exec(statement).Error; err != nil {
			return fmt.Errorf("datastore: drop table for purge: %w", err)
		}
	}
	return nil
}
