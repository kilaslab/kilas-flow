package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// ClockDifference is how far this machine's clock is ahead of the database
// server's, which stands in for the clocks of the other workers: a lease is
// written by one and judged by another. A database file has no clock of its own
// and the answer is zero.
func ClockDifference(ctx context.Context, db *gorm.DB) (time.Duration, error) {
	if db.Name() != "postgres" {
		return 0, nil
	}
	var server time.Time
	before := time.Now()
	if err := db.WithContext(ctx).Raw("SELECT clock_timestamp()").Scan(&server).Error; err != nil {
		return 0, fmt.Errorf("read the database's clock: %w", err)
	}
	took := time.Since(before)
	// The answer is from somewhere between the question and now, so a slow one
	// is no difference.
	switch ahead := before.Sub(server); {
	case ahead > 0:
		return ahead, nil
	case ahead < -took:
		return ahead + took, nil
	default:
		return 0, nil
	}
}
