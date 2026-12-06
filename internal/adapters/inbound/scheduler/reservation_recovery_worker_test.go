package scheduler

import (
	"context"
	"errors"
	"hopon-location-matching-service/internal/domain"
	"io"
	"log/slog"
	"testing"
	"time"
)

type recoveryProbe struct {
	calls chan context.Context
	err   error
	block bool
}

func (p *recoveryProbe) Execute(ctx context.Context) (domain.ReservationRecoveryStats, error) {
	p.calls <- ctx
	if p.block {
		<-ctx.Done()
		return domain.ReservationRecoveryStats{}, ctx.Err()
	}
	return domain.ReservationRecoveryStats{}, p.err
}
func TestReservationRecoveryWorkerStartupAndCancellation(t *testing.T) {
	p := &recoveryProbe{calls: make(chan context.Context, 10), err: errors.New("temporary redis error")}
	w := NewReservationRecoveryWorker(p, slog.New(slog.NewTextHandler(io.Discard, nil)), 10*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	for i := 0; i < 2; i++ {
		select {
		case runCtx := <-p.calls:
			if _, ok := runCtx.Deadline(); !ok {
				t.Fatal("pass has no deadline")
			}
		case <-time.After(time.Second):
			t.Fatal("no startup/timer pass")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
	// An in-flight pass must also stop when the worker context is cancelled.
	p = &recoveryProbe{calls: make(chan context.Context, 1), block: true}
	w = NewReservationRecoveryWorker(p, nil, 0)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	done = make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	select {
	case <-p.calls:
	case <-time.After(time.Second):
		t.Fatal("no startup pass")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("in-flight recovery did not stop")
	}
}
