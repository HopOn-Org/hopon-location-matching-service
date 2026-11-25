package scheduler

import (
	"context"
	"log/slog"
	"time"

	"hopon-location-matching-service/internal/application/usecase"
)

type CleanupWorker struct {
	logger   *slog.Logger
	usecase  *usecase.CleanupStaleDrivers
	interval time.Duration
}

func NewCleanupWorker(
	logger *slog.Logger,
	uc *usecase.CleanupStaleDrivers,
	interval time.Duration,
) *CleanupWorker {
	return &CleanupWorker{
		logger:   logger,
		usecase:  uc,
		interval: interval,
	}
}

func (w *CleanupWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	var cursor uint64

	for {
		select {
		case <-ctx.Done():
			w.logger.Info("Cleanup worker stopped")
			return

		case <-ticker.C:
			cleanupCtx, cancel := context.WithTimeout(
				ctx,
				10*time.Second,
			)

			nextCursor, removed, err :=
				w.usecase.Execute(cleanupCtx, cursor)

			cancel()

			if err != nil {
				w.logger.Error(
					"Stale-driver cleanup failed",
					"error", err,
				)
				continue
			}

			cursor = nextCursor

			if removed > 0 {
				w.logger.Info(
					"Stale H3 memberships removed",
					"count", removed,
				)
			}
		}
	}
}
