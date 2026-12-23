package repository

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

func TestAChangeToTheConfigurationIsNoticed(t *testing.T) {
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "changes.db")}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := WatchConfiguration(db.DB, func() { calls++ }); err != nil {
		t.Fatal(err)
	}
	variable := variableModel{ID: "var-1", TenantID: "tenant-a", Key: "REGION", Value: "jakarta"}
	for _, step := range []struct {
		name    string
		write   func(*gorm.DB) error
		noticed bool
	}{
		{"a create", func(db *gorm.DB) error { return db.Create(&variable).Error }, true},
		{"an update by column", func(db *gorm.DB) error {
			return db.Model(&variableModel{}).Where("id = ?", variable.ID).Update("updated_at", time.Now()).Error
		}, true},
		{"a raw update", func(db *gorm.DB) error {
			return db.Exec("UPDATE variables SET updated_at = ? WHERE id = ?", time.Now(), variable.ID).Error
		}, true},
		{"a write in a transaction", func(db *gorm.DB) error {
			return db.Transaction(func(tx *gorm.DB) error {
				return tx.Model(&variableModel{}).Where("id = ?", variable.ID).Update("updated_at", time.Now()).Error
			})
		}, true},
		{"a read", func(db *gorm.DB) error { return db.First(&variableModel{}, "id = ?", variable.ID).Error }, false},
		{"another table", func(db *gorm.DB) error { return db.Exec("DELETE FROM executions").Error }, false},
		{"a delete", func(db *gorm.DB) error { return db.Delete(&variableModel{}, "id = ?", variable.ID).Error }, true},
	} {
		before := calls
		if err := step.write(db.DB); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if noticed := calls > before; noticed != step.noticed {
			t.Errorf("%s: noticed = %v, want %v", step.name, noticed, step.noticed)
		}
	}
}
