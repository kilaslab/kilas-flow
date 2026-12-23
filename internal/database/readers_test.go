package database_test

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

type note struct {
	ID   int64 `gorm:"primaryKey"`
	Text string
}

func openNotes(t *testing.T, dsn string) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: dsn}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Exec("CREATE TABLE notes (id INTEGER PRIMARY KEY, text TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func count(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var rows int64
	if err := db.Model(&note{}).Count(&rows).Error; err != nil {
		t.Error(err)
	}
	return rows
}

// The reason for connections of their own: a write that takes long, or waits
// for its disk, is no reason for a page not to load.
func TestSQLiteReadsWhileItWrites(t *testing.T) {
	db := openNotes(t, filepath.Join(t.TempDir(), "notes.db"))
	if err := db.Create(&note{Text: "one"}).Error; err != nil {
		t.Fatal(err)
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&note{Text: "two"}).Error; err != nil {
			return err
		}
		if inside := count(t, tx); inside != 2 {
			t.Errorf("the transaction sees %d rows, want its own write too", inside)
		}
		read := make(chan int64, 1)
		go func() { read <- count(t, db.DB) }()
		select {
		case outside := <-read:
			if outside != 1 {
				t.Errorf("a reader sees %d rows, want what is committed", outside)
			}
		case <-time.After(3 * time.Second):
			t.Error("a read waited for the write to end")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if after := count(t, db.DB); after != 2 {
		t.Errorf("after the commit %d rows are read, want 2", after)
	}
}

// Whoever writes reads it back, however many do so at once.
func TestASQLiteReadSeesTheWriteBeforeIt(t *testing.T) {
	db := openNotes(t, filepath.Join(t.TempDir(), "notes.db"))
	var group sync.WaitGroup
	for writer := range 8 {
		group.Go(func() {
			for turn := range 50 {
				mine := note{ID: int64(writer*1000 + turn + 1), Text: fmt.Sprint(turn)}
				if err := db.Create(&mine).Error; err != nil {
					t.Errorf("write: %v", err)
					return
				}
				if err := db.Model(&note{}).Where("id = ?", mine.ID).Update("text", "changed").Error; err != nil {
					t.Errorf("update: %v", err)
					return
				}
				var read note
				if err := db.First(&read, mine.ID).Error; err != nil || read.Text != "changed" {
					t.Errorf("read back %+v, %v", read, err)
					return
				}
			}
		})
	}
	group.Wait()
}

// What only looks like a query stays with the writer, and a read connection
// writes nothing whoever asks.
func TestOnlySelectsLeaveTheWriter(t *testing.T) {
	db := openNotes(t, filepath.Join(t.TempDir(), "notes.db"))
	var added note
	if err := db.Raw("INSERT INTO notes (text) VALUES ('raw') RETURNING id, text").Scan(&added).Error; err != nil || added.ID != 1 {
		t.Errorf("INSERT ... RETURNING = %+v, %v", added, err)
	}
	var changed []string
	if err := db.Raw("WITH one AS (SELECT 1 AS id) UPDATE notes SET text = 'with' WHERE id IN (SELECT id FROM one) RETURNING text").Scan(&changed).Error; err != nil || len(changed) != 1 {
		t.Errorf("WITH ... UPDATE = %v, %v", changed, err)
	}
	rows, err := db.Raw("  select text from notes").Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		t.Error("nothing was read")
	}
	var queryOnly int
	if err := db.Raw("SELECT query_only FROM pragma_query_only").Scan(&queryOnly).Error; err != nil || queryOnly != 1 {
		t.Errorf("query_only = %d, %v, want the read connections to refuse writes", queryOnly, err)
	}
}

func TestSQLiteInMemoryHasOneConnection(t *testing.T) {
	db := openNotes(t, ":memory:")
	if err := db.Create(&note{Text: "one"}).Error; err != nil {
		t.Fatal(err)
	}
	if rows := count(t, db.DB); rows != 1 {
		t.Errorf("%d rows, want 1", rows)
	}
}
