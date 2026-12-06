package scheduler

import (
	"context"
	"hopon-location-matching-service/internal/domain"
	"log/slog"
	"time"
)

type reservationRecovery interface {
	Execute(context.Context) (domain.ReservationRecoveryStats, error)
}

type ReservationRecoveryWorker struct {
	recover  reservationRecovery
	logger   *slog.Logger
	interval time.Duration
}

func NewReservationRecoveryWorker(recoverUsecase reservationRecovery, logger *slog.Logger, interval time.Duration) *ReservationRecoveryWorker {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ReservationRecoveryWorker{recover: recoverUsecase, logger: logger, interval: interval}
}

func (w *ReservationRecoveryWorker) Run(ctx context.Context) {
	if w == nil || w.recover == nil || ctx.Err() != nil {
		return
	}
	w.runOnce(ctx)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runOnce(ctx)
		}
	}
}

func (w *ReservationRecoveryWorker) runOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	stats, err := w.recover.Execute(runCtx)
	if err != nil {
		w.logger.Error("reservation recovery failed", "error", err, "checked", stats.Checked, "released", stats.Released, "orphaned", stats.Orphaned, "skipped", stats.Skipped)
		return
	}

	if stats.Checked > 0 {
		w.logger.Info("reservation recovery completed", "checked", stats.Checked, "released", stats.Released, "orphaned", stats.Orphaned, "skipped", stats.Skipped)
	}
}
