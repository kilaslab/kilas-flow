package webhook

import (
	"context"
	"log/slog"
	"time"
)

// DeliveryPruner deletes delivery claims that expired before a time, a batch
// at a time, and says how many went.
type DeliveryPruner interface {
	PruneExpiredDeliveries(ctx context.Context, now time.Time, batch int) (int64, error)
}

// SweepDeliveries clears expired delivery claims at once and then every
// interval until ctx ends. A claim is otherwise cleared only when its own
// identifier arrives again, and most never do: every signed request to an API
// endpoint and every retried webhook leaves one behind.
func SweepDeliveries(ctx context.Context, pruner DeliveryPruner, interval time.Duration, logger *slog.Logger, now func() time.Time) {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if deleted, err := pruner.PruneExpiredDeliveries(ctx, now(), 1000); err != nil {
			if ctx.Err() == nil {
				logger.Warn("webhook delivery claim sweep failed", "error", err)
			}
		} else if deleted > 0 {
			logger.Info("webhook delivery claims swept", "deleted", deleted)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
