package scheduler

import (
	"context"
	"log/slog"
	"time"
)

type assignmentConfirmer interface {
	RetryConfirmations(context.Context, int) error
}
type AssignmentConfirmationWorker struct {
	offers   assignmentConfirmer
	logger   *slog.Logger
	interval time.Duration
}

func NewAssignmentConfirmationWorker(o assignmentConfirmer, l *slog.Logger, i time.Duration) *AssignmentConfirmationWorker {
	if l == nil {
		l = slog.Default()
	}
	if i <= 0 {
		i = 5 * time.Second
	}
	return &AssignmentConfirmationWorker{offers: o, logger: l, interval: i}
}
func (w *AssignmentConfirmationWorker) Run(ctx context.Context) {
	if w == nil || w.offers == nil || ctx.Err() != nil {
		return
	}
	w.runOnce(ctx)
	t := time.NewTicker(w.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.runOnce(ctx)
		}
	}
}
func (w *AssignmentConfirmationWorker) runOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	pass, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := w.offers.RetryConfirmations(pass, 50); err != nil {
		w.logger.Error("assignment confirmation retry failed", "error", err)
	}
}
