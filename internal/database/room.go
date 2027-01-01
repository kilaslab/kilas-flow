package database

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// Room is how much more may be written, in bytes, and how large the disk is.
type Room struct {
	Free  int64
	Total int64
}

// UnusedPages is how much of a SQLite file holds nothing: it is filled again
// before the file grows, so it is room that the disk does not show.
func UnusedPages(ctx context.Context, db *gorm.DB) (int64, error) {
	var bytes int64
	if err := db.WithContext(ctx).
		Raw("SELECT freelist_count * page_size FROM pragma_freelist_count, pragma_page_size").Scan(&bytes).Error; err != nil {
		return 0, fmt.Errorf("read the unused space of the database: %w", err)
	}
	return bytes, nil
}
