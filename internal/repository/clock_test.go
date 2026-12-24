package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func TestClockDifferenceOfAMachineWithItsOwnDatabase(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ahead, err := repository.ClockDifference(context.Background(), db.DB)
		if err != nil {
			t.Fatalf("ClockDifference() error = %v", err)
		}
		if ahead.Abs() > 2*time.Second {
			t.Errorf("ClockDifference() = %v, want next to nothing", ahead)
		}
	})
}
