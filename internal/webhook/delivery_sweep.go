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
	sweepExpired(ctx, "webhook delivery claim", pruner.PruneExpiredDeliveries, interval, logger, now)
}

// ListenPruner deletes the windows in which a trigger waited for one request,
// once they are over, a batch at a time, and says how many went.
type ListenPruner interface {
	PruneWebhookListens(ctx context.Context, now time.Time, batch int) (int64, error)
}

// SweepListens is SweepDeliveries for those windows, which hold the request they
// got.
func SweepListens(ctx context.Context, pruner ListenPruner, interval time.Duration, logger *slog.Logger, now func() time.Time) {
	sweepExpired(ctx, "webhook listen", pruner.PruneWebhookListens, interval, logger, now)
}

// EndpointAnswerPruner deletes the answers kept for retries that expired
// before a time, a batch at a time, and says how many went.
type EndpointAnswerPruner interface {
	PruneExpired(ctx context.Context, now time.Time, batch int) (int64, error)
}

// SweepEndpointAnswers is SweepDeliveries for the answers of API endpoints. An
// expired one is no longer given to anybody; what the sweep frees is the space.
func SweepEndpointAnswers(ctx context.Context, pruner EndpointAnswerPruner, interval time.Duration, logger *slog.Logger, now func() time.Time) {
	sweepExpired(ctx, "endpoint answer", pruner.PruneExpired, interval, logger, now)
}

func sweepExpired(ctx context.Context, what string, prune func(context.Context, time.Time, int) (int64, error), interval time.Duration, logger *slog.Logger, now func() time.Time) {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if deleted, err := prune(ctx, now(), 1000); err != nil {
			if ctx.Err() == nil {
				logger.Warn(what+" sweep failed", "error", err)
			}
		} else if deleted > 0 {
			logger.Info(what+"s swept", "deleted", deleted)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
