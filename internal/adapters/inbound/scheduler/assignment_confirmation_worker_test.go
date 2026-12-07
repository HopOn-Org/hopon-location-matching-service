package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type confirmationProbe struct{ calls chan context.Context }

func (p *confirmationProbe) RetryConfirmations(ctx context.Context, limit int) error {
	if limit != 50 {
		return errors.New("unexpected batch size")
	}
	p.calls <- ctx
	return errors.New("temporary callback failure")
}
func TestAssignmentConfirmationWorkerStartupRetryAndStop(t *testing.T) {
	p := &confirmationProbe{calls: make(chan context.Context, 10)}
	w := NewAssignmentConfirmationWorker(p, slog.New(slog.NewTextHandler(io.Discard, nil)), 10*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	for i := 0; i < 2; i++ {
		select {
		case pass := <-p.calls:
			if _, ok := pass.Deadline(); !ok {
				t.Fatal("unbounded confirmation pass")
			}
		case <-time.After(time.Second):
			t.Fatal("startup/timer pass missing")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("confirmation worker did not stop")
	}
}
